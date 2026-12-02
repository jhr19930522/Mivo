package router

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type downloadKnowledgeServiceStub struct {
	interfaces.KnowledgeService
	knowledge *types.Knowledge
}

func (s *downloadKnowledgeServiceStub) GetKnowledgeByIDOnly(_ context.Context, id string) (*types.Knowledge, error) {
	if s.knowledge != nil && s.knowledge.ID == id {
		return s.knowledge, nil
	}
	return nil, apprepo.ErrKnowledgeNotFound
}

func (s *downloadKnowledgeServiceStub) GetKnowledgeBatch(_ context.Context, _ uint64, ids []string) ([]*types.Knowledge, error) {
	if s.knowledge == nil {
		return nil, nil
	}
	for _, id := range ids {
		if id == s.knowledge.ID {
			return []*types.Knowledge{s.knowledge}, nil
		}
	}
	return nil, nil
}

func (s *downloadKnowledgeServiceStub) GetKnowledgeFile(_ context.Context, id string) (io.ReadCloser, string, error) {
	if s.knowledge != nil && s.knowledge.ID == id {
		return io.NopCloser(strings.NewReader("mivo-doc-content-" + id)), "spec.pdf", nil
	}
	return nil, "", apprepo.ErrKnowledgeNotFound
}

type downloadKBServiceStub struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (s *downloadKBServiceStub) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if kb, ok := s.kbs[id]; ok {
		return kb, nil
	}
	return nil, apprepo.ErrKnowledgeBaseNotFound
}

type downloadKBShareStub struct {
	interfaces.KBShareService
	permission types.OrgMemberRole
	source     uint64
}

func (s *downloadKBShareStub) CheckTenantKBPermission(
	_ context.Context,
	_ string,
	_ uint64,
	_ types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	return s.permission, true, nil
}

func (s *downloadKBShareStub) GetKBSourceTenant(_ context.Context, _ string) (uint64, error) {
	return s.source, nil
}

func newKnowledgeDownloadRouteTestEngine(
	t *testing.T,
	role types.TenantRole,
	userID string,
	knowledge *types.Knowledge,
	kb *types.KnowledgeBase,
	share interfaces.KBShareService,
) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}
	kgSvc := &downloadKnowledgeServiceStub{knowledge: knowledge}
	kbSvc := &downloadKBServiceStub{kbs: map[string]*types.KnowledgeBase{kb.ID: kb}}
	guards := &rbacGuards{
		cfg:              cfg,
		knowledgeService: kgSvc,
		kbService:        kbSvc,
		kbShareService:   share,
	}

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 1,
			UserID:   userID,
			Role:     role,
		})
		ctx = types.WithExecutionTenant(ctx, 1)
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), userID)
		c.Next()
	})
	h := handler.NewKnowledgeHandler(cfg, kgSvc, kbSvc, share, nil, nil, nil, nil, nil, nil, nil, nil)
	RegisterKnowledgeRoutes(r.Group("/api/v1"), h, guards)
	return r
}

func TestKnowledgeDownloadAllowsViewerInReadableSpace(t *testing.T) {
	engine := newKnowledgeDownloadRouteTestEngine(
		t,
		types.TenantRoleViewer,
		"viewer-1",
		&types.Knowledge{ID: "knowledge-own", KnowledgeBaseID: "kb-own", TenantID: 1, FilePath: "stored-a"},
		&types.KnowledgeBase{ID: "kb-own", TenantID: 1, SpaceType: types.SpaceTypePublicPlaza},
		nil,
	)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/knowledge-own/download", nil)
	engine.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())
	require.Equal(t, "mivo-doc-content-knowledge-own", rec.Body.String())
}

func TestKnowledgeDownloadAllowsReadOnlySharedKBViewer(t *testing.T) {
	engine := newKnowledgeDownloadRouteTestEngine(
		t,
		types.TenantRoleViewer,
		"viewer-1",
		&types.Knowledge{ID: "knowledge-shared", KnowledgeBaseID: "kb-shared", TenantID: 2, FilePath: "stored-b"},
		&types.KnowledgeBase{ID: "kb-shared", TenantID: 2, SpaceType: types.SpaceTypeDepartmentProject},
		&downloadKBShareStub{permission: types.OrgRoleViewer, source: 2},
	)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/knowledge-shared/download", nil)
	engine.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())
	require.Equal(t, "mivo-doc-content-knowledge-shared", rec.Body.String())
}

func TestKnowledgeDownloadRejectsUnauthorizedSpace(t *testing.T) {
	engine := newKnowledgeDownloadRouteTestEngine(
		t,
		types.TenantRoleViewer,
		"bob",
		&types.Knowledge{ID: "knowledge-private", KnowledgeBaseID: "kb-vault-alice", TenantID: 1, FilePath: "stored-c"},
		&types.KnowledgeBase{ID: "kb-vault-alice", TenantID: 1, CreatorID: "alice", SpaceType: types.SpaceTypePersonalVault},
		nil,
	)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/knowledge-private/download", nil)
	engine.ServeHTTP(rec, req)

	require.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
}

func TestBatchKnowledgeDownloadAllowsViewerInReadableSpace(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	engine := newKnowledgeDownloadRouteTestEngine(
		t,
		types.TenantRoleViewer,
		"viewer-1",
		&types.Knowledge{ID: "knowledge-own", KnowledgeBaseID: "kb-own", TenantID: 1, FilePath: "stored-a"},
		&types.KnowledgeBase{ID: "kb-own", TenantID: 1, SpaceType: types.SpaceTypePublicPlaza},
		nil,
	)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/knowledge-bases/kb-own/knowledge/batch-download",
		bytes.NewBufferString(`{"ids":["knowledge-own"]}`),
	)
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	require.NoError(t, err)
	require.Len(t, zr.File, 1)
}

func TestBatchKnowledgeDownloadAllowsReadOnlySharedKBViewer(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	engine := newKnowledgeDownloadRouteTestEngine(
		t,
		types.TenantRoleViewer,
		"viewer-1",
		&types.Knowledge{ID: "knowledge-shared", KnowledgeBaseID: "kb-shared", TenantID: 2, FilePath: "stored-b"},
		&types.KnowledgeBase{ID: "kb-shared", TenantID: 2, SpaceType: types.SpaceTypeDepartmentProject},
		&downloadKBShareStub{permission: types.OrgRoleViewer, source: 2},
	)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/knowledge-bases/kb-shared/knowledge/batch-download",
		bytes.NewBufferString(`{"ids":["knowledge-shared"]}`),
	)
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())
}

func TestBatchKnowledgeDownloadRejectsUnauthorizedSpace(t *testing.T) {
	engine := newKnowledgeDownloadRouteTestEngine(
		t,
		types.TenantRoleViewer,
		"bob",
		&types.Knowledge{ID: "knowledge-private", KnowledgeBaseID: "kb-vault-alice", TenantID: 1, FilePath: "stored-c"},
		&types.KnowledgeBase{ID: "kb-vault-alice", TenantID: 1, CreatorID: "alice", SpaceType: types.SpaceTypePersonalVault},
		nil,
	)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/knowledge-bases/kb-vault-alice/knowledge/batch-download",
		bytes.NewBufferString(`{"ids":["knowledge-private"]}`),
	)
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(rec, req)

	require.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
}
