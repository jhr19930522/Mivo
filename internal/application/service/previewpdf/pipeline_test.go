package previewpdf

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

type stubPDFConverter struct {
	pdfBytes []byte
	pages    int
	err      error
	calls    int
}

func (s *stubPDFConverter) ConvertToPDF(_ context.Context, _ []byte, _, _ string) ([]byte, int, error) {
	s.calls++
	if s.err != nil {
		return nil, 0, s.err
	}
	return s.pdfBytes, s.pages, nil
}

type memFileService struct {
	files   map[string][]byte
	deleted []string
	saveErr error
	nextSeq int
}

func newMemFileService() *memFileService {
	return &memFileService{files: make(map[string][]byte)}
}

func (m *memFileService) SaveFile(context.Context, *multipart.FileHeader, uint64, string) (string, error) {
	return "", nil
}

func (m *memFileService) SaveBytes(_ context.Context, data []byte, _ uint64, fileName string, _ bool) (string, error) {
	if m.saveErr != nil {
		return "", m.saveErr
	}
	m.nextSeq++
	path := "local://preview/" + fileName
	if _, exists := m.files[path]; exists {
		path = "local://preview/v2-" + fileName
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	m.files[path] = cp
	return path, nil
}

func (m *memFileService) GetFile(_ context.Context, filePath string) (io.ReadCloser, error) {
	data, ok := m.files[filePath]
	if !ok {
		return nil, errors.New("not found: " + filePath)
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (m *memFileService) DeleteFile(_ context.Context, filePath string) error {
	m.deleted = append(m.deleted, filePath)
	delete(m.files, filePath)
	return nil
}

func (m *memFileService) CheckConnectivity(context.Context) error { return nil }
func (m *memFileService) GetFileURL(context.Context, string) (string, error) {
	return "", nil
}
func (m *memFileService) CopyFile(context.Context, string, uint64, string) (string, error) {
	return "", nil
}

type recordingUpdater struct {
	updates []map[string]interface{}
}

func (u *recordingUpdater) UpdateKnowledgeColumns(_ context.Context, _ string, values map[string]interface{}) error {
	cp := make(map[string]interface{}, len(values))
	for k, v := range values {
		cp[k] = v
	}
	u.updates = append(u.updates, cp)
	return nil
}

func TestEnsurePreviewPDFConvertsAndCachesOfficeDocuments(t *testing.T) {
	validPDF := []byte("%PDF-1.4\n1 0 obj<<>>endobj\n%%EOF\n")
	for _, tc := range []struct {
		fileName string
		fileType string
		wantPDF  string
	}{
		{"季度复盘.docx", "docx", "季度复盘.pdf"},
		{"legacy.doc", "doc", "legacy.pdf"},
		{"架构汇报.pptx", "pptx", "架构汇报.pdf"},
		{"slides.ppt", "ppt", "slides.pdf"},
	} {
		t.Run(tc.fileType, func(t *testing.T) {
			doc := &types.Knowledge{
				ID:            "doc-1",
				TenantID:      1,
				FileName:      tc.fileName,
				FileType:      tc.fileType,
				PreviewStatus: types.PreviewStatusPending,
			}
			conv := &stubPDFConverter{pdfBytes: validPDF, pages: 2}
			files := newMemFileService()
			updater := &recordingUpdater{}

			err := EnsurePreviewPDF(context.Background(), conv, files, updater, doc, []byte("office-bytes"), tc.fileName, tc.fileType)
			if err != nil {
				t.Fatalf("EnsurePreviewPDF failed: %v", err)
			}
			if conv.calls != 1 {
				t.Fatalf("converter calls = %d, want 1", conv.calls)
			}
			if doc.PreviewStatus != types.PreviewStatusReady {
				t.Fatalf("PreviewStatus = %q, want %q", doc.PreviewStatus, types.PreviewStatusReady)
			}
			if doc.PreviewPDFPath == "" {
				t.Fatal("PreviewPDFPath must be populated")
			}

			// OpenPreviewPDF streams the cached PDF bytes with .pdf filename.
			rc, filename, err := OpenPreviewPDF(context.Background(), doc, files.GetFile)
			if err != nil {
				t.Fatalf("OpenPreviewPDF failed: %v", err)
			}
			defer rc.Close()
			gotBytes, err := io.ReadAll(rc)
			if err != nil {
				t.Fatalf("ReadAll failed: %v", err)
			}
			if !bytes.Equal(gotBytes, validPDF) {
				t.Fatalf("streamed bytes = %q, want %q", gotBytes, validPDF)
			}
			if filename != tc.wantPDF {
				t.Fatalf("filename = %q, want %q", filename, tc.wantPDF)
			}

			// Calling EnsurePreviewPDF again on an already-ready document is idempotent.
			if err := EnsurePreviewPDF(context.Background(), conv, files, updater, doc, []byte("office-bytes"), tc.fileName, tc.fileType); err != nil {
				t.Fatalf("second EnsurePreviewPDF failed: %v", err)
			}
			if conv.calls != 1 {
				t.Fatalf("idempotent retry called converter %d times, want 1", conv.calls)
			}
		})
	}
}

func TestEnsurePreviewPDFMarksFailedWithoutBreakingNonOfficeFormats(t *testing.T) {
	// Non-office file is not converted and marked not_applicable.
	excelDoc := &types.Knowledge{ID: "doc-xls", TenantID: 1, FileName: "budget.xlsx", FileType: "xlsx"}
	conv := &stubPDFConverter{pdfBytes: []byte("%PDF-1.4\n")}
	files := newMemFileService()
	updater := &recordingUpdater{}

	if err := EnsurePreviewPDF(context.Background(), conv, files, updater, excelDoc, []byte("xlsx"), "budget.xlsx", "xlsx"); err != nil {
		t.Fatalf("non-office EnsurePreviewPDF error = %v", err)
	}
	if conv.calls != 0 {
		t.Fatalf("non-office called converter %d times", conv.calls)
	}
	if excelDoc.PreviewStatus != types.PreviewStatusNotApplicable {
		t.Fatalf("excel PreviewStatus = %q, want %q", excelDoc.PreviewStatus, types.PreviewStatusNotApplicable)
	}

	// Failing Office conversion persists failed status cleanly.
	doc := &types.Knowledge{ID: "doc-fail", TenantID: 1, FileName: "broken.docx", FileType: "docx", PreviewStatus: types.PreviewStatusPending}
	failConv := &stubPDFConverter{err: errors.New("soffice crashed")}
	err := EnsurePreviewPDF(context.Background(), failConv, files, updater, doc, []byte("bad"), "broken.docx", "docx")
	if err == nil || !strings.Contains(err.Error(), "soffice crashed") {
		t.Fatalf("err = %v, want soffice crashed", err)
	}
	if doc.PreviewStatus != types.PreviewStatusFailed {
		t.Fatalf("PreviewStatus = %q, want %q", doc.PreviewStatus, types.PreviewStatusFailed)
	}
	if doc.PreviewPDFPath != "" {
		t.Fatalf("PreviewPDFPath = %q, want empty", doc.PreviewPDFPath)
	}
}

func TestOpenPreviewPDFStatusSemanticsAndCleanup(t *testing.T) {
	files := newMemFileService()
	files.files["local://orig/native.pdf"] = []byte("%PDF-1.7\nnative\n")
	files.files["local://preview/old.pdf"] = []byte("%PDF-1.4\nold\n")

	// Native PDF streams directly from original file_path.
	nativePDF := &types.Knowledge{
		ID:       "doc-pdf",
		FileName: "manual.pdf",
		FileType: "pdf",
		FilePath: "local://orig/native.pdf",
	}
	rc, name, err := OpenPreviewPDF(context.Background(), nativePDF, files.GetFile)
	if err != nil {
		t.Fatalf("native PDF OpenPreviewPDF failed: %v", err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if name != "manual.pdf" || !bytes.HasPrefix(body, []byte("%PDF-1.7")) {
		t.Fatalf("native PDF mismatch: name=%q body=%q", name, body)
	}

	// Pending Office doc -> ErrPreviewPending.
	pendingDoc := &types.Knowledge{ID: "doc-p", FileName: "draft.docx", FileType: "docx", PreviewStatus: types.PreviewStatusPending}
	if _, _, err := OpenPreviewPDF(context.Background(), pendingDoc, files.GetFile); !errors.Is(err, ErrPreviewPending) {
		t.Fatalf("pending err = %v, want ErrPreviewPending", err)
	}

	// Failed Office doc -> ErrPreviewFailed.
	failedDoc := &types.Knowledge{ID: "doc-f", FileName: "bad.pptx", FileType: "pptx", PreviewStatus: types.PreviewStatusFailed}
	if _, _, err := OpenPreviewPDF(context.Background(), failedDoc, files.GetFile); !errors.Is(err, ErrPreviewFailed) {
		t.Fatalf("failed err = %v, want ErrPreviewFailed", err)
	}

	// Non-convertible Excel doc -> ErrPreviewNotApplicable.
	sheetDoc := &types.Knowledge{ID: "doc-x", FileName: "sheet.xlsx", FileType: "xlsx", PreviewStatus: types.PreviewStatusNotApplicable}
	if _, _, err := OpenPreviewPDF(context.Background(), sheetDoc, files.GetFile); !errors.Is(err, ErrPreviewNotApplicable) {
		t.Fatalf("excel err = %v, want ErrPreviewNotApplicable", err)
	}

	// CleanupPreviewPDF deletes cached preview PDF from storage.
	if err := CleanupPreviewPDF(context.Background(), files, "local://preview/old.pdf"); err != nil {
		t.Fatalf("CleanupPreviewPDF failed: %v", err)
	}
	if len(files.deleted) != 1 || files.deleted[0] != "local://preview/old.pdf" {
		t.Fatalf("deleted = %v, want [local://preview/old.pdf]", files.deleted)
	}
}
