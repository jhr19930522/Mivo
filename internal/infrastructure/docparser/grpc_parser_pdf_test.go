package docparser

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	docclient "github.com/Tencent/WeKnora/docreader/client"
	pb "github.com/Tencent/WeKnora/docreader/proto"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type stubOfficePDFServer struct {
	pb.UnimplementedDocReaderServer
	resp *pb.ConvertToPDFResponse
	err  error
	got  *pb.ConvertToPDFRequest
}

func (s *stubOfficePDFServer) ConvertToPDF(_ context.Context, req *pb.ConvertToPDFRequest) (*pb.ConvertToPDFResponse, error) {
	s.got = req
	if s.err != nil {
		return nil, s.err
	}
	return s.resp, nil
}

func startBufconnGRPCDocumentReader(t *testing.T, srv pb.DocReaderServer) *GRPCDocumentReader {
	t.Helper()
	listener := bufconn.Listen(2 << 20)
	server := grpc.NewServer(
		grpc.MaxRecvMsgSize(getMaxMessageSize()),
		grpc.MaxSendMsgSize(getMaxMessageSize()),
	)
	pb.RegisterDocReaderServer(server, srv)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close() })

	opts, err := (&docclient.AuthConfig{}).BuildDialOptions(getMaxMessageSize())
	if err != nil {
		t.Fatal(err)
	}
	opts = append(opts, grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
		return listener.Dial()
	}))
	conn, err := grpc.NewClient("passthrough:///in-memory", opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &GRPCDocumentReader{conn: conn, client: pb.NewDocReaderClient(conn)}
}

func TestGRPCDocumentReaderImplementsPDFConverter(t *testing.T) {
	var _ interfaces.PDFConverter = (*GRPCDocumentReader)(nil)

	// Narrow optional interface guarantee: HTTPDocumentReader continues to
	// implement DocumentReader without having to implement PDFConverter.
	var httpReader interfaces.DocumentReader = &HTTPDocumentReader{}
	if _, ok := httpReader.(interfaces.PDFConverter); ok {
		t.Fatal("HTTPDocumentReader should not unexpectedly implement PDFConverter")
	}
}

func TestGRPCDocumentReaderConvertToPDF(t *testing.T) {
	t.Setenv("MAX_FILE_SIZE_MB", "1")
	validPDF := []byte("%PDF-1.7\n1 0 obj<<>>endobj\n%%EOF\n")

	t.Run("converts valid Office document to PDF bytes and page count", func(t *testing.T) {
		srv := &stubOfficePDFServer{
			resp: &pb.ConvertToPDFResponse{PdfContent: validPDF, PageCount: 4},
		}
		reader := startBufconnGRPCDocumentReader(t, srv)

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		pdf, pages, err := reader.ConvertToPDF(ctx, []byte("PK\x03\x04docx-body"), "季度计划.docx", "docx")
		if err != nil {
			t.Fatalf("ConvertToPDF failed: %v", err)
		}
		if string(pdf) != string(validPDF) {
			t.Fatalf("pdf = %q, want %q", pdf, validPDF)
		}
		if pages != 4 {
			t.Fatalf("pages = %d, want 4", pages)
		}
		if srv.got.GetFileName() != "季度计划.docx" || srv.got.GetFileType() != "docx" {
			t.Fatalf("unexpected request metadata: name=%q type=%q", srv.got.GetFileName(), srv.got.GetFileType())
		}
	})

	t.Run("rejects server error response", func(t *testing.T) {
		srv := &stubOfficePDFServer{
			resp: &pb.ConvertToPDFResponse{Error: "LibreOffice exited with code 1"},
		}
		reader := startBufconnGRPCDocumentReader(t, srv)
		_, _, err := reader.ConvertToPDF(context.Background(), []byte("PK\x03\x04"), "broken.pptx", "pptx")
		if err == nil || !strings.Contains(err.Error(), "LibreOffice exited with code 1") {
			t.Fatalf("err = %v, want LibreOffice error", err)
		}
	})

	t.Run("rejects non-PDF bytes from server", func(t *testing.T) {
		srv := &stubOfficePDFServer{
			resp: &pb.ConvertToPDFResponse{PdfContent: []byte("NOT-PDF"), PageCount: 1},
		}
		reader := startBufconnGRPCDocumentReader(t, srv)
		_, _, err := reader.ConvertToPDF(context.Background(), []byte("PK\x03\x04"), "corrupt.docx", "docx")
		if err == nil || !strings.Contains(err.Error(), "valid PDF") {
			t.Fatalf("err = %v, want valid PDF error", err)
		}
	})

	t.Run("rejects oversize file and disconnected reader", func(t *testing.T) {
		disconnected := &GRPCDocumentReader{}
		_, _, err := disconnected.ConvertToPDF(context.Background(), []byte("abc"), "a.docx", "docx")
		if status.Code(err) != codes.Unavailable {
			t.Fatalf("disconnected err = %v, want Unavailable", err)
		}

		srv := &stubOfficePDFServer{resp: &pb.ConvertToPDFResponse{PdfContent: validPDF, PageCount: 1}}
		reader := startBufconnGRPCDocumentReader(t, srv)
		_, _, err = reader.ConvertToPDF(context.Background(), make([]byte, (1<<20)+1), "big.docx", "docx")
		if status.Code(err) != codes.ResourceExhausted {
			t.Fatalf("oversize err = %v, want ResourceExhausted", err)
		}
	})
}
