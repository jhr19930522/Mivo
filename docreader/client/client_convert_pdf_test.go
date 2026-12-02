package client

import (
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/Tencent/WeKnora/docreader/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type stubConvertPDFServer struct {
	pb.UnimplementedDocReaderServer
	calls atomic.Int32
	pdf   []byte
	pages int32
}

func (s *stubConvertPDFServer) ConvertToPDF(_ context.Context, req *pb.ConvertToPDFRequest) (*pb.ConvertToPDFResponse, error) {
	s.calls.Add(1)
	if req.GetFileName() == "" {
		return &pb.ConvertToPDFResponse{Error: "missing file_name"}, nil
	}
	return &pb.ConvertToPDFResponse{
		PdfContent: s.pdf,
		PageCount:  s.pages,
	}, nil
}

func TestClientConvertToPDFEnforcesFileSizeAndForwardsRequest(t *testing.T) {
	t.Setenv("MAX_FILE_SIZE_MB", "1")
	const limit = 1 << 20

	listener := bufconn.Listen(2 << 20)
	server := grpc.NewServer(
		grpc.MaxRecvMsgSize(limit+(1<<20)),
		grpc.MaxSendMsgSize(limit+(1<<20)),
	)
	remote := &stubConvertPDFServer{
		pdf:   []byte("%PDF-1.4\n%%EOF\n"),
		pages: 2,
	}
	pb.RegisterDocReaderServer(server, remote)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); _ = listener.Close() })

	opts, err := (&AuthConfig{}).BuildDialOptions(limit + (1 << 20))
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

	c := &Client{conn: conn, DocReaderClient: pb.NewDocReaderClient(conn)}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Oversize payload must fail locally before hitting the gRPC server.
	_, err = c.ConvertToPDF(ctx, &pb.ConvertToPDFRequest{
		FileContent: []byte(strings.Repeat("a", limit+1)),
		FileName:    "oversize.docx",
		FileType:    "docx",
	})
	if status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("oversize err = %v, want ResourceExhausted", err)
	}
	if remote.calls.Load() != 0 {
		t.Fatalf("oversize request reached remote server (%d calls)", remote.calls.Load())
	}

	// Valid payload returns converted PDF bytes and page count.
	resp, err := c.ConvertToPDF(ctx, &pb.ConvertToPDFRequest{
		FileContent: []byte("PK\x03\x04fake-docx"),
		FileName:    "中文方案.docx",
		FileType:    "docx",
		RequestId:   "req-1",
	})
	if err != nil {
		t.Fatalf("ConvertToPDF failed: %v", err)
	}
	if string(resp.GetPdfContent()) != string(remote.pdf) {
		t.Fatalf("PdfContent = %q, want %q", resp.GetPdfContent(), remote.pdf)
	}
	if resp.GetPageCount() != 2 {
		t.Fatalf("PageCount = %d, want 2", resp.GetPageCount())
	}
	if remote.calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", remote.calls.Load())
	}
}
