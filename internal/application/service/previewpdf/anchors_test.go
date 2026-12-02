package previewpdf

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/sourceloc"
	"github.com/Tencent/WeKnora/internal/types"
)

type stubPDFTextReader struct {
	readRes *types.ReadResult
	readErr error
	calls   int
	lastReq *types.ReadRequest
}

func (s *stubPDFTextReader) Read(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
	s.calls++
	s.lastReq = req
	if s.readErr != nil {
		return nil, s.readErr
	}
	return s.readRes, nil
}

func TestAttachPreviewPDFBlocksAlignsConvertedDocxAndLegacyDocToPageNo(t *testing.T) {
	validPDF := []byte("%PDF-1.4\n1 0 obj<<>>endobj\n%%EOF\n")
	pdfMD := "第一章 项目背景与目标\n\n第二章 系统部署与显存约束\n\n第三章 验收标准"
	p2 := len([]rune("第一章 项目背景与目标\n\n"))
	p3 := len([]rune("第一章 项目背景与目标\n\n第二章 系统部署与显存约束\n\n"))
	pdfReader := &stubPDFTextReader{
		readRes: &types.ReadResult{
			MarkdownContent: pdfMD,
			SourceBlocks: []types.SourceBlock{
				{Start: 0, End: p2, Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 1, Mapping: "exact"}},
				{Start: p2, End: p3, Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 2, Mapping: "exact"}},
				{Start: p3, End: len([]rune(pdfMD)), Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 3, Mapping: "exact"}},
			},
		},
	}

	for _, ext := range []string{"docx", "doc"} {
		t.Run(ext, func(t *testing.T) {
			files := newMemFileService()
			files.files["local://preview/report.pdf"] = validPDF
			doc := &types.Knowledge{
				ID:             "doc-word",
				TenantID:       1,
				FileName:       "report." + ext,
				FileType:       ext,
				FileHash:       "orig-office-sha256",
				PreviewStatus:  types.PreviewStatusReady,
				PreviewPDFPath: "local://preview/report.pdf",
			}
			officeResult := &types.ReadResult{
				MarkdownContent: "# 第一章 项目背景与目标\n\n第二章 系统部署与显存约束\n\n第三章 验收标准",
				// Even if docx structure blocks exist earlier, preview PDF alignment
				// must produce PDF page locators for unified PDF.js highlighting.
				SourceBlocks: []types.SourceBlock{
					{Start: 0, End: 10, Locator: types.SourceLocator{Type: types.SourceLocatorDocx, Block: 1, Mapping: "exact"}},
				},
			}

			AttachPreviewPDFBlocks(context.Background(), pdfReader, files, doc, ext, validPDF, officeResult)
			require.NotEmpty(t, officeResult.SourceBlocks)

			idx := sourceloc.NewIndex(officeResult.MarkdownContent, officeResult.SourceBlocks)
			require.NotNil(t, idx)
			start := len([]rune("# 第一章 项目背景与目标\n\n"))
			end := start + len([]rune("第二章 系统部署与显存约束"))
			locs := idx.Locators(start, end)
			require.Len(t, locs, 1)
			assert.Equal(t, types.SourceLocatorPDF, locs[0].Type)
			assert.Equal(t, 2, locs[0].Page)
			assert.Equal(t, "exact", locs[0].Mapping)
			assert.Equal(t, "orig-office-sha256", locs[0].SourceHash)
			assert.Contains(t, locs[0].Quote, "系统部署与显存约束")
		})
	}
}

func TestAttachPreviewPDFBlocksMapsPptxSlidesOneToOneWhenPDFReadFails(t *testing.T) {
	files := newMemFileService()
	doc := &types.Knowledge{
		ID:            "doc-ppt",
		FileName:      "deck.pptx",
		FileType:      "pptx",
		FileHash:      "pptx-sha256",
		PreviewStatus: types.PreviewStatusReady,
	}
	failingReader := &stubPDFTextReader{readErr: errors.New("pdf read unavailable")}
	pptResult := &types.ReadResult{
		MarkdownContent: "第一页封面\n\n第二页核心指标",
		SourceBlocks: []types.SourceBlock{
			{Start: 0, End: 5, Locator: types.SourceLocator{Type: types.SourceLocatorSlide, Slide: 1, Mapping: "exact"}},
			{Start: 7, End: 14, Locator: types.SourceLocator{Type: types.SourceLocatorSlide, Slide: 2, Mapping: "exact"}},
		},
	}

	AttachPreviewPDFBlocks(context.Background(), failingReader, files, doc, "pptx", []byte("%PDF-1.4\n"), pptResult)
	require.Len(t, pptResult.SourceBlocks, 2)
	assert.Equal(t, types.SourceLocatorPDF, pptResult.SourceBlocks[0].Locator.Type)
	assert.Equal(t, 1, pptResult.SourceBlocks[0].Locator.Page)
	assert.Equal(t, "exact", pptResult.SourceBlocks[0].Locator.Mapping)
	assert.Equal(t, "pptx-sha256", pptResult.SourceBlocks[0].Locator.SourceHash)
	assert.Equal(t, types.SourceLocatorPDF, pptResult.SourceBlocks[1].Locator.Type)
	assert.Equal(t, 2, pptResult.SourceBlocks[1].Locator.Page)
}

func TestAttachPreviewPDFBlocksSkipsNonOfficeDocuments(t *testing.T) {
	reader := &stubPDFTextReader{}
	files := newMemFileService()
	pdfDoc := &types.Knowledge{ID: "doc-pdf", FileName: "native.pdf", FileType: "pdf"}
	original := []types.SourceBlock{
		{Start: 0, End: 5, Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 5, Mapping: "exact"}},
	}
	res := &types.ReadResult{MarkdownContent: "hello", SourceBlocks: original}

	AttachPreviewPDFBlocks(context.Background(), reader, files, pdfDoc, "pdf", nil, res)
	assert.Equal(t, 0, reader.calls)
	assert.Equal(t, original, res.SourceBlocks)
}
