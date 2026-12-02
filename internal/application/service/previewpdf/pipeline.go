package previewpdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

var (
	// ErrPreviewPending indicates an Office Document's preview PDF is still being generated.
	ErrPreviewPending = errors.New("preview PDF is being generated")
	// ErrPreviewFailed indicates preview PDF conversion failed or is unavailable.
	ErrPreviewFailed = errors.New("preview PDF conversion failed")
	// ErrPreviewNotApplicable indicates the Document type does not have a PDF preview representation.
	ErrPreviewNotApplicable = errors.New("preview PDF is not applicable for this document")
)

const defaultConvertTimeout = 3 * time.Minute

// StatusUpdater persists preview status and cached path updates on a Document row.
type StatusUpdater interface {
	UpdateKnowledgeColumns(ctx context.Context, id string, values map[string]interface{}) error
}

// PreviewPDFFilename derives a clean `.pdf` filename for streaming and storage.
func PreviewPDFFilename(fileName, fallbackID string) string {
	base := strings.TrimSpace(fileName)
	if base == "" {
		base = strings.TrimSpace(fallbackID)
	}
	if base == "" {
		return "preview.pdf"
	}
	ext := filepath.Ext(base)
	if ext != "" && len(ext) < len(base) {
		base = strings.TrimSuffix(base, ext)
	}
	return base + ".pdf"
}

// EnsurePreviewPDF converts an Office Document (.doc/.docx/.ppt/.pptx) into a
// cached preview PDF stored alongside the original file and records
// preview_pdf_path + preview_status on the Document row.
//
// Conversion failures mark preview_status="failed" and return an error so the
// caller can log a warning without failing Document indexing or blocking
// original file downloads (ADR-0004).
func EnsurePreviewPDF(
	ctx context.Context,
	converter interfaces.PDFConverter,
	fileSvc interfaces.FileService,
	updater StatusUpdater,
	doc *types.Knowledge,
	content []byte,
	fileName string,
	fileType string,
) error {
	if doc == nil {
		return nil
	}
	effectiveType := strings.TrimSpace(fileType)
	if effectiveType == "" {
		effectiveType = doc.FileType
	}
	if !types.NeedsPreviewPDF(effectiveType) {
		if doc.PreviewStatus != types.PreviewStatusNotApplicable {
			doc.PreviewStatus = types.PreviewStatusNotApplicable
			doc.PreviewPDFPath = ""
			if updater != nil && doc.ID != "" {
				_ = updater.UpdateKnowledgeColumns(ctx, doc.ID, map[string]interface{}{
					"preview_pdf_path": "",
					"preview_status":   types.PreviewStatusNotApplicable,
					"updated_at":       time.Now(),
				})
			}
		}
		return nil
	}

	// Idempotent across retries of later indexing stages: reuse existing cached PDF.
	if doc.PreviewStatus == types.PreviewStatusReady && doc.PreviewPDFPath != "" {
		return nil
	}

	oldPreviewPath := doc.PreviewPDFPath
	if doc.PreviewStatus != types.PreviewStatusPending {
		doc.PreviewStatus = types.PreviewStatusPending
		if updater != nil && doc.ID != "" {
			_ = updater.UpdateKnowledgeColumns(ctx, doc.ID, map[string]interface{}{
				"preview_status": types.PreviewStatusPending,
				"updated_at":     time.Now(),
			})
		}
	}

	markFailed := func(cause error) error {
		doc.PreviewStatus = types.PreviewStatusFailed
		doc.PreviewPDFPath = ""
		if updater != nil && doc.ID != "" {
			if updateErr := updater.UpdateKnowledgeColumns(ctx, doc.ID, map[string]interface{}{
				"preview_pdf_path": "",
				"preview_status":   types.PreviewStatusFailed,
				"updated_at":       time.Now(),
			}); updateErr != nil {
				logger.Warnf(ctx, "[PreviewPDF] failed to persist failed status for %s: %v", doc.ID, updateErr)
			}
		}
		return cause
	}

	if converter == nil {
		return markFailed(fmt.Errorf("preview PDF converter is not available"))
	}
	if fileSvc == nil {
		return markFailed(fmt.Errorf("file storage service is not available for preview PDF"))
	}
	if len(content) == 0 {
		return markFailed(fmt.Errorf("empty document content for preview PDF conversion"))
	}

	convCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		convCtx, cancel = context.WithTimeout(ctx, defaultConvertTimeout)
		defer cancel()
	}

	effectiveName := fileName
	if effectiveName == "" {
		effectiveName = doc.FileName
	}
	pdfBytes, pageCount, err := converter.ConvertToPDF(convCtx, content, effectiveName, effectiveType)
	if err != nil {
		return markFailed(err)
	}
	if len(pdfBytes) == 0 || !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		return markFailed(fmt.Errorf("preview PDF converter returned invalid PDF bytes"))
	}

	pdfName := PreviewPDFFilename(effectiveName, doc.ID)
	savedPath, err := fileSvc.SaveBytes(ctx, pdfBytes, doc.TenantID, pdfName, false)
	if err != nil {
		return markFailed(fmt.Errorf("save preview PDF: %w", err))
	}

	if updater != nil && doc.ID != "" {
		if err := updater.UpdateKnowledgeColumns(ctx, doc.ID, map[string]interface{}{
			"preview_pdf_path": savedPath,
			"preview_status":   types.PreviewStatusReady,
			"updated_at":       time.Now(),
		}); err != nil {
			_ = fileSvc.DeleteFile(context.WithoutCancel(ctx), savedPath)
			return markFailed(fmt.Errorf("persist preview PDF path: %w", err))
		}
	}

	doc.PreviewPDFPath = savedPath
	doc.PreviewStatus = types.PreviewStatusReady

	if oldPreviewPath != "" && oldPreviewPath != savedPath {
		if delErr := fileSvc.DeleteFile(context.WithoutCancel(ctx), oldPreviewPath); delErr != nil {
			logger.Warnf(ctx, "[PreviewPDF] failed to delete previous preview PDF %s: %v", oldPreviewPath, delErr)
		}
	}

	logger.Infof(ctx, "[PreviewPDF] cached preview PDF for document %s (type=%s bytes=%d pages=%d path=%s)",
		doc.ID, effectiveType, len(pdfBytes), pageCount, savedPath)
	return nil
}

// OpenPreviewPDF opens the cached preview PDF for a Word/PowerPoint Document,
// or streams the original file for a native PDF Document.
func OpenPreviewPDF(
	ctx context.Context,
	doc *types.Knowledge,
	openFile func(ctx context.Context, path string) (io.ReadCloser, error),
) (io.ReadCloser, string, error) {
	if doc == nil {
		return nil, "", ErrPreviewNotApplicable
	}
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(doc.FileType), "."))
	if ext == "pdf" {
		if doc.FilePath == "" {
			return nil, "", ErrPreviewFailed
		}
		rc, err := openFile(ctx, doc.FilePath)
		if err != nil {
			return nil, "", err
		}
		return rc, PreviewPDFFilename(doc.FileName, doc.ID), nil
	}

	if !types.NeedsPreviewPDF(ext) {
		return nil, "", ErrPreviewNotApplicable
	}

	switch doc.PreviewStatus {
	case types.PreviewStatusReady:
		if doc.PreviewPDFPath == "" {
			return nil, "", ErrPreviewFailed
		}
		rc, err := openFile(ctx, doc.PreviewPDFPath)
		if err != nil {
			return nil, "", err
		}
		return rc, PreviewPDFFilename(doc.FileName, doc.ID), nil
	case types.PreviewStatusPending:
		return nil, "", ErrPreviewPending
	case types.PreviewStatusFailed:
		return nil, "", ErrPreviewFailed
	case types.PreviewStatusNotApplicable:
		return nil, "", ErrPreviewNotApplicable
	default:
		// Legacy rows before migration 000141 have empty preview_status.
		if doc.ParseStatus == types.ParseStatusPending ||
			doc.ParseStatus == types.ParseStatusProcessing ||
			doc.ParseStatus == types.ParseStatusFinalizing {
			return nil, "", ErrPreviewPending
		}
		return nil, "", ErrPreviewFailed
	}
}

// CleanupPreviewPDF deletes a cached preview PDF from object storage if present.
func CleanupPreviewPDF(ctx context.Context, fileSvc interfaces.FileService, previewPDFPath string) error {
	if previewPDFPath == "" || fileSvc == nil {
		return nil
	}
	return fileSvc.DeleteFile(ctx, previewPDFPath)
}
