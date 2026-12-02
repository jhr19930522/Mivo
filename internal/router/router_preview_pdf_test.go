package router

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/application/service/previewpdf"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// previewPDFTestKnowledgeService wraps spaceRBACKnowledgeService with
// KnowledgePreviewPDFProvider backed by previewpdf.OpenPreviewPDF.
type previewPDFTestKnowledgeService struct {
	*spaceRBACKnowledgeService
	blobs map[string][]byte
}

func (s *previewPDFTestKnowledgeService) GetKnowledgePreviewPDF(ctx context.Context, id string) (io.ReadCloser, string, error) {
	doc, ok := s.docs[id]
	if !ok {
		return nil, "", apprepo.ErrKnowledgeNotFound
	}
	return previewpdf.OpenPreviewPDF(ctx, doc, func(_ context.Context, path string) (io.ReadCloser, error) {
		data, exists := s.blobs[path]
		if !exists {
			return nil, previewpdf.ErrPreviewFailed
		}
		return io.NopCloser(bytes.NewReader(data)), nil
	})
}

func newPreviewPDFRBACEnv(t *testing.T) (*spaceRBACEnv, map[string][]byte) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.User{}, &types.KnowledgeBase{}, &types.SpaceMember{}, &types.Knowledge{}))

	users := map[string]*types.User{
		"alice":   {ID: "alice", Username: "Alice", Email: "alice@mivo.test", TenantID: 1, IsActive: true},
		"bob":     {ID: "bob", Username: "Bob", Email: "bob@mivo.test", TenantID: 1, IsActive: true},
		"editor":  {ID: "editor", Username: "Ed", Email: "editor@mivo.test", TenantID: 1, IsActive: true},
		"contrib": {ID: "contrib", Username: "Con", Email: "contrib@mivo.test", TenantID: 1, IsActive: true},
		"viewer":  {ID: "viewer", Username: "Vic", Email: "viewer@mivo.test", TenantID: 1, IsActive: true},
		"eve":     {ID: "eve", Username: "Eve", Email: "eve@mivo.test", TenantID: 1, IsActive: true},
	}
	for _, u := range users {
		require.NoError(t, db.Create(u).Error)
	}

	kbRepo := apprepo.NewKnowledgeBaseRepository(db)
	kgRepo := apprepo.NewKnowledgeRepository(db)
	spaceMemberRepo := apprepo.NewSpaceMemberRepository(db)
	userRepo := apprepo.NewUserRepository(db)
	spaceSvc := service.NewSpaceMemberService(spaceMemberRepo, kbRepo, userRepo, nil)
	kbSvc := service.NewKnowledgeBaseService(
		kbRepo, kgRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)

	docs := make(map[string]*types.Knowledge)
	blobs := make(map[string][]byte)
	kgSvc := &previewPDFTestKnowledgeService{
		spaceRBACKnowledgeService: &spaceRBACKnowledgeService{docs: docs},
		blobs:                     blobs,
	}

	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}
	kbHandler := handler.NewKnowledgeBaseHandler(cfg, kbSvc, kgSvc, nil, nil, spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, spaceSvc)
	kgHandler := handler.NewKnowledgeHandler(cfg, kgSvc, kbSvc, nil, nil, nil, nil, nil, spaceRBACNoopEnqueuer{}, nil, nil, spaceSvc)
	spaceMemberHandler := handler.NewSpaceMemberHandler(spaceSvc)
	guards := newRBACGuards(cfg, kbHandler, nil, kgHandler, nil, nil, kbSvc, kgSvc, nil, nil, nil, spaceSvc)

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		uid := c.GetHeader("X-Test-User")
		role := types.TenantRole(c.GetHeader("X-Test-Tenant-Role"))
		if role == "" {
			role = types.TenantRoleContributor
		}
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 1,
			UserID:   uid,
			Role:     role,
		})
		ctx = types.WithExecutionTenant(ctx, 1)
		ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: 1, Name: "Mivo Corp"})
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), uid)
		c.Next()
	})

	v1 := r.Group("/api/v1")
	RegisterKnowledgeBaseRoutes(v1, kbHandler, guards)
	RegisterSpaceMemberRoutes(v1, spaceMemberHandler, guards)
	RegisterKnowledgeRoutes(v1, kgHandler, guards)

	return &spaceRBACEnv{
		engine:   r,
		docs:     docs,
		kbRepo:   kbRepo,
		users:    users,
		spaceSvc: spaceSvc,
	}, blobs
}

func createSpaceViaHTTP(t *testing.T, env *spaceRBACEnv, owner, name string, st types.SpaceType) string {
	t.Helper()
	rec := env.do(owner, types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":       name,
		"space_type": st,
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var payload struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	require.NotEmpty(t, payload.Data.ID)
	return payload.Data.ID
}

func TestPreviewPDFEndpointEnforcesSpaceReadACLs(t *testing.T) {
	env, blobs := newPreviewPDFRBACEnv(t)
	samplePDF := []byte("%PDF-1.4\n1 0 obj<<>>endobj\n%%EOF\n")

	// 1. Department/Project Space owned by Alice with Viewer/Contributor/Editor members.
	deptKBID := createSpaceViaHTTP(t, env, "alice", "Engineering Space", types.SpaceTypeDepartmentProject)
	for userID, role := range map[string]types.SpaceRole{
		"editor":  types.SpaceRoleEditor,
		"contrib": types.SpaceRoleContributor,
		"viewer":  types.SpaceRoleViewer,
	} {
		rec := env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases/"+deptKBID+"/members", map[string]any{
			"user_id": userID,
			"role":    role,
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}

	blobs["local://preview/dept-arch.pdf"] = samplePDF
	env.docs["doc-dept-docx"] = &types.Knowledge{
		ID:              "doc-dept-docx",
		TenantID:        1,
		KnowledgeBaseID: deptKBID,
		CreatorID:       "alice",
		Type:            "file",
		FileName:        "架构方案.docx",
		FileType:        "docx",
		FilePath:        "local://orig/dept-arch.docx",
		PreviewPDFPath:  "local://preview/dept-arch.pdf",
		PreviewStatus:   types.PreviewStatusReady,
	}

	// Authorized roles (Viewer, Contributor, Editor, Space Admin) all stream the cached PDF inline.
	for _, tc := range []struct {
		user string
		role types.TenantRole
	}{
		{"viewer", types.TenantRoleViewer},
		{"contrib", types.TenantRoleContributor},
		{"editor", types.TenantRoleContributor},
		{"alice", types.TenantRoleAdmin},
	} {
		rec := env.do(tc.user, tc.role, http.MethodGet, "/api/v1/knowledge/doc-dept-docx/preview-pdf", nil)
		require.Equal(t, http.StatusOK, rec.Code, "user=%s body=%s", tc.user, rec.Body.String())
		require.Equal(t, "application/pdf", rec.Header().Get("Content-Type"))
		require.True(t, strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline"),
			"Content-Disposition=%q", rec.Header().Get("Content-Disposition"))
		require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
		require.Equal(t, samplePDF, rec.Body.Bytes())
	}

	// Unauthorized Member (eve) in same tenant is denied with 403 Forbidden.
	rec := env.do("eve", types.TenantRoleContributor, http.MethodGet, "/api/v1/knowledge/doc-dept-docx/preview-pdf", nil)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), "%PDF-")

	// 2. Personal Vault owned by Alice: Alice reads, Bob (even TenantRoleOwner!) is denied with 403.
	vaultKBID := createSpaceViaHTTP(t, env, "alice", "Alice Personal Vault", types.SpaceTypePersonalVault)
	blobs["local://preview/secret.pdf"] = samplePDF
	env.docs["doc-vault-pptx"] = &types.Knowledge{
		ID:              "doc-vault-pptx",
		TenantID:        1,
		KnowledgeBaseID: vaultKBID,
		CreatorID:       "alice",
		Type:            "file",
		FileName:        "私密汇报.pptx",
		FileType:        "pptx",
		FilePath:        "local://orig/secret.pptx",
		PreviewPDFPath:  "local://preview/secret.pdf",
		PreviewStatus:   types.PreviewStatusReady,
	}

	rec = env.do("alice", types.TenantRoleContributor, http.MethodGet, "/api/v1/knowledge/doc-vault-pptx/preview-pdf", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, samplePDF, rec.Body.Bytes())

	rec = env.do("bob", types.TenantRoleOwner, http.MethodGet, "/api/v1/knowledge/doc-vault-pptx/preview-pdf", nil)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())

	// 3. Public Plaza: any authenticated Member can stream the cached PDF.
	plazaKBID := createSpaceViaHTTP(t, env, "alice", "Public Plaza", types.SpaceTypePublicPlaza)
	blobs["local://preview/handbook.pdf"] = samplePDF
	env.docs["doc-plaza-doc"] = &types.Knowledge{
		ID:              "doc-plaza-doc",
		TenantID:        1,
		KnowledgeBaseID: plazaKBID,
		CreatorID:       "alice",
		Type:            "file",
		FileName:        "员工手册.doc",
		FileType:        "doc",
		FilePath:        "local://orig/handbook.doc",
		PreviewPDFPath:  "local://preview/handbook.pdf",
		PreviewStatus:   types.PreviewStatusReady,
	}

	rec = env.do("bob", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/doc-plaza-doc/preview-pdf", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "application/pdf", rec.Header().Get("Content-Type"))
	require.Equal(t, samplePDF, rec.Body.Bytes())
}

func TestPreviewPDFEndpointReportsPendingFailedAndNotApplicableStatuses(t *testing.T) {
	env, blobs := newPreviewPDFRBACEnv(t)
	plazaKBID := createSpaceViaHTTP(t, env, "alice", "Public Plaza", types.SpaceTypePublicPlaza)

	env.docs["doc-pending"] = &types.Knowledge{
		ID: "doc-pending", TenantID: 1, KnowledgeBaseID: plazaKBID,
		Type: "file", FileName: "draft.docx", FileType: "docx", PreviewStatus: types.PreviewStatusPending,
	}
	env.docs["doc-failed"] = &types.Knowledge{
		ID: "doc-failed", TenantID: 1, KnowledgeBaseID: plazaKBID,
		Type: "file", FileName: "broken.pptx", FileType: "pptx", PreviewStatus: types.PreviewStatusFailed,
	}
	env.docs["doc-excel"] = &types.Knowledge{
		ID: "doc-excel", TenantID: 1, KnowledgeBaseID: plazaKBID,
		Type: "file", FileName: "metrics.xlsx", FileType: "xlsx", PreviewStatus: types.PreviewStatusNotApplicable,
	}
	nativeBytes := []byte("%PDF-1.7\nnative-pdf\n")
	blobs["local://orig/native.pdf"] = nativeBytes
	env.docs["doc-native-pdf"] = &types.Knowledge{
		ID: "doc-native-pdf", TenantID: 1, KnowledgeBaseID: plazaKBID,
		Type: "file", FileName: "spec.pdf", FileType: "pdf", FilePath: "local://orig/native.pdf",
		PreviewStatus: types.PreviewStatusNotApplicable,
	}

	// Pending -> 202 Accepted with preview_status="pending"
	rec := env.do("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/doc-pending/preview-pdf", nil)
	require.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())
	var pendingBody map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &pendingBody))
	require.Equal(t, types.PreviewStatusPending, pendingBody["preview_status"])

	// Failed -> 422 Unprocessable Entity with preview_status="failed"
	rec = env.do("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/doc-failed/preview-pdf", nil)
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
	var failedBody map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &failedBody))
	require.Equal(t, types.PreviewStatusFailed, failedBody["preview_status"])

	// Not applicable -> 404 Not Found with preview_status="not_applicable"
	rec = env.do("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/doc-excel/preview-pdf", nil)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	var naBody map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &naBody))
	require.Equal(t, types.PreviewStatusNotApplicable, naBody["preview_status"])

	// Native PDF -> 200 OK with application/pdf
	rec = env.do("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/doc-native-pdf/preview-pdf", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "application/pdf", rec.Header().Get("Content-Type"))
	require.Equal(t, nativeBytes, rec.Body.Bytes())
}

func TestPreviewPDFRouteDeclaresRetrieveAPIKeyCapability(t *testing.T) {
	gin.SetMode(gin.TestMode)
	g := &rbacGuards{}
	v1 := gin.New().Group("/api/v1")

	RegisterKnowledgeRoutes(v1, &handler.KnowledgeHandler{}, g)

	policy := mustLookupAPIKeyPolicy(t, g, http.MethodGet, "/api/v1/knowledge/:id/preview-pdf")
	require.True(t, policy.RequireFullAccess)
	require.True(t, policyHasCapability(policy, types.APIKeyCapabilityRetrieve))
}
