package previewpdf

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/sourceloc"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const defaultAnchorReadTimeout = 2 * time.Minute

// PDFPageReader is the narrow subset of interfaces.DocReader needed to read
// per-page text blocks from a converted Office preview PDF.
type PDFPageReader interface {
	Read(ctx context.Context, req *types.ReadRequest) (*types.ReadResult, error)
}

// EnsurePreviewPDFWithBytes runs EnsurePreviewPDF and also returns the preview
// PDF bytes (either freshly converted or loaded from cached storage) so the
// ingestion pipeline can align Word/PPT chunks onto exact 1-based PDF page_no
// anchors without a second LibreOffice conversion.
func EnsurePreviewPDFWithBytes(
	ctx context.Context,
	converter interfaces.PDFConverter,
	fileSvc interfaces.FileService,
	updater StatusUpdater,
	doc *types.Knowledge,
	content []byte,
	fileName string,
	fileType string,
) ([]byte, error) {
	if err := EnsurePreviewPDF(ctx, converter, fileSvc, updater, doc, content, fileName, fileType); err != nil {
		return nil, err
	}
	if doc == nil || doc.PreviewStatus != types.PreviewStatusReady || doc.PreviewPDFPath == "" || fileSvc == nil {
		return nil, nil
	}
	rc, err := fileSvc.GetFile(ctx, doc.PreviewPDFPath)
	if err != nil {
		return nil, nil
	}
	defer rc.Close()
	pdfBytes, err := io.ReadAll(rc)
	if err != nil {
		return nil, nil
	}
	return pdfBytes, nil
}

// AttachPreviewPDFBlocks aligns an Office Document's (.doc/.docx/.ppt/.pptx)
// parsed Markdown against its converted preview PDF's pages so every indexed
// Chunk carries accurate 1-based PDF page anchors (type="pdf", mapping="exact")
// for unified PDF.js search-hit highlighting (ADR-0004).
//
// All emitted locators stamp doc.FileHash (the original uploaded Document's
// hash, never a separate preview PDF hash) so frontend viewers never treat
// converted Office PDF locators as stale.
func AttachPreviewPDFBlocks(
	ctx context.Context,
	reader PDFPageReader,
	fileSvc interfaces.FileService,
	doc *types.Knowledge,
	fileType string,
	pdfBytes []byte,
	result *types.ReadResult,
) {
	if doc == nil || result == nil || result.MarkdownContent == "" {
		return
	}
	effectiveType := strings.TrimSpace(fileType)
	if effectiveType == "" {
		effectiveType = doc.FileType
	}
	if !types.NeedsPreviewPDF(effectiveType) {
		return
	}

	if len(pdfBytes) == 0 && doc.PreviewStatus == types.PreviewStatusReady && doc.PreviewPDFPath != "" && fileSvc != nil {
		if rc, err := fileSvc.GetFile(ctx, doc.PreviewPDFPath); err == nil {
			if data, readErr := io.ReadAll(rc); readErr == nil {
				pdfBytes = data
			}
			_ = rc.Close()
		}
	}

	var aligned []types.SourceBlock
	if reader != nil && len(pdfBytes) > 0 {
		readCtx := ctx
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			var cancel context.CancelFunc
			readCtx, cancel = context.WithTimeout(ctx, defaultAnchorReadTimeout)
			defer cancel()
		}
		pdfName := PreviewPDFFilename(doc.FileName, doc.ID)
		pdfResult, err := reader.Read(readCtx, &types.ReadRequest{
			FileContent: pdfBytes,
			FileName:    pdfName,
			FileType:    "pdf",
			Title:       doc.Title,
		})
		if err != nil {
			logger.Warnf(ctx, "[PreviewPDF] reading preview PDF for page anchors failed (doc=%s type=%s): %v",
				doc.ID, effectiveType, err)
		} else if pdfResult != nil && pdfResult.Error == "" {
			pages := sourceloc.ExtractPDFPageTexts(pdfResult.MarkdownContent, pdfResult.SourceBlocks)
			aligned = sourceloc.AlignMarkdownToPDFPages(result.MarkdownContent, pages)
		}
	}

	// PowerPoint exports 1 slide = 1 PDF page; fall back to deterministic slide->page
	// mapping when preview PDF text extraction is unavailable or slides are image-heavy.
	if len(aligned) == 0 {
		aligned = sourceloc.ConvertSlideBlocksToPDF(result.SourceBlocks)
	}
	if len(aligned) == 0 {
		return
	}

	for i := range aligned {
		aligned[i].Locator.SourceHash = doc.FileHash
	}
	result.SourceBlocks = aligned
	logger.Infof(ctx, "[PreviewPDF] attached %d preview-PDF page blocks for document %s (type=%s)",
		len(aligned), doc.ID, effectiveType)
}
