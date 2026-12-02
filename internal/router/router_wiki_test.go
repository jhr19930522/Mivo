package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type stubWikiKBLookup struct {
	kbs map[string]*types.KnowledgeBase
}

func (s *stubWikiKBLookup) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if kb, ok := s.kbs[id]; ok {
		return kb, nil
	}
	return nil, apprepo.ErrKnowledgeBaseNotFound
}

func newWikiRouteTestEngine(t *testing.T, callerTenantID uint64, kbLookup *stubWikiKBLookup) *gin.Engine {
	return newKBRouteTestEngine(t, callerTenantID, kbLookup, nil, func(r *gin.RouterGroup, guards *rbacGuards) {
		RegisterWikiPageRoutes(r, &handler.WikiPageHandler{}, guards)
	})
}

func newInitializationRouteTestEngine(t *testing.T, callerTenantID uint64, kbLookup *stubWikiKBLookup) *gin.Engine {
	return newKBRouteTestEngine(t, callerTenantID, kbLookup, nil, func(r *gin.RouterGroup, guards *rbacGuards) {
		RegisterInitializationRoutes(r, &handler.InitializationHandler{}, guards)
	})
}

func newKBRouteTestEngine(
	t *testing.T,
	callerTenantID uint64,
	kbLookup *stubWikiKBLookup,
	apiKeyScope *types.TenantAPIKeyScope,
	register func(r *gin.RouterGroup, guards *rbacGuards),
) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	enabled := true
	cfg := &config.Config{
		Tenant: &config.TenantConfig{EnableRBAC: &enabled},
	}
	guards := &rbacGuards{
		cfg:       cfg,
		kbService: kbLookup,
	}

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		ctx := c.Request.Context()
		ctx = context.WithValue(ctx, types.TenantIDContextKey, callerTenantID)
		role := types.TenantRoleViewer
		if apiKeyScope != nil {
			ctx = types.WithTenantAPIKeyScope(ctx, *apiKeyScope)
			if apiKeyScope.FullAccess {
				role = types.TenantRoleOwner
			}
		}
		ctx = context.WithValue(ctx, types.TenantRoleContextKey, role)
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), callerTenantID)
		c.Next()
	})

	register(r.Group("/api/v1"), guards)
	return r
}

func tenantKBLookupFixture() *stubWikiKBLookup {
	return &stubWikiKBLookup{
		kbs: map[string]*types.KnowledgeBase{
			"kb-allowed": {ID: "kb-allowed", TenantID: 1, Type: types.KnowledgeBaseTypeWiki},
			"kb-other":   {ID: "kb-other", TenantID: 1, Type: types.KnowledgeBaseTypeWiki},
		},
	}
}

func TestInitializationConfigRouteDenyCrossTenantKB(t *testing.T) {
	kbLookup := &stubWikiKBLookup{
		kbs: map[string]*types.KnowledgeBase{
			"kb-victim": {ID: "kb-victim", TenantID: 999},
		},
	}
	engine := newInitializationRouteTestEngine(t, 1, kbLookup)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/initialization/config/kb-victim", nil)
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
}

func TestWikiReadRoutesDenyCrossTenantKB(t *testing.T) {
	kbLookup := &stubWikiKBLookup{
		kbs: map[string]*types.KnowledgeBase{
			"kb-victim": {
				ID:       "kb-victim",
				TenantID: 999,
				Type:     types.KnowledgeBaseTypeWiki,
			},
		},
	}
	engine := newWikiRouteTestEngine(t, 1, kbLookup)

	paths := []string{
		"/api/v1/knowledgebase/kb-victim/wiki/pages",
		"/api/v1/knowledgebase/kb-victim/wiki/pages/secret-page",
		"/api/v1/knowledgebase/kb-victim/wiki/folders",
		"/api/v1/knowledgebase/kb-victim/wiki/index",
		"/api/v1/knowledgebase/kb-victim/wiki/graph",
		"/api/v1/knowledgebase/kb-victim/wiki/stats",
		"/api/v1/knowledgebase/kb-victim/wiki/search?q=test",
		"/api/v1/knowledgebase/kb-victim/wiki/lint",
		"/api/v1/knowledgebase/kb-victim/wiki/issues",
		"/api/v1/knowledgebase/kb-victim/wiki/revisions/secret-page",
	}

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, path, nil)
			engine.ServeHTTP(rec, req)
			require.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
		})
	}
}

func TestWikiOperationLogRouteIsRemoved(t *testing.T) {
	engine := newWikiRouteTestEngine(t, 1, tenantKBLookupFixture())
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/knowledgebase/kb-allowed/wiki/log", nil)
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code, "body=%s", rec.Body.String())
}

func TestInitializationWriteRoutesDenyOutOfScopeAPIKeyKB(t *testing.T) {
	kbLookup := tenantKBLookupFixture()
	scope := &types.TenantAPIKeyScope{
		KnowledgeBaseIDs: types.StringArray{"kb-allowed"},
		Capabilities:     types.StringArray{string(types.APIKeyCapabilityManageKnowledgeBases)},
	}
	engine := newKBRouteTestEngine(t, 1, kbLookup, scope, func(r *gin.RouterGroup, guards *rbacGuards) {
		RegisterInitializationRoutes(r, &handler.InitializationHandler{}, guards)
	})

	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPut, "/api/v1/initialization/config/kb-other", `{}`},
		{http.MethodPost, "/api/v1/initialization/initialize/kb-other", `{}`},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			engine.ServeHTTP(rec, req)
			require.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
		})
	}
}

func TestWikiWriteRoutesDenyOutOfScopeAPIKeyKB(t *testing.T) {
	kbLookup := tenantKBLookupFixture()
	scope := &types.TenantAPIKeyScope{
		KnowledgeBaseIDs: types.StringArray{"kb-allowed"},
		Capabilities:     types.StringArray{string(types.APIKeyCapabilityIngest)},
	}
	engine := newKBRouteTestEngine(t, 1, kbLookup, scope, func(r *gin.RouterGroup, guards *rbacGuards) {
		RegisterWikiPageRoutes(r, &handler.WikiPageHandler{}, guards)
	})

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/knowledgebase/kb-other/wiki/pages"},
		{http.MethodPut, "/api/v1/knowledgebase/kb-other/wiki/pages/some-page"},
		{http.MethodDelete, "/api/v1/knowledgebase/kb-other/wiki/pages/some-page"},
		{http.MethodPost, "/api/v1/knowledgebase/kb-other/wiki/folders"},
		{http.MethodPost, "/api/v1/knowledgebase/kb-other/wiki/rebuild-links"},
		{http.MethodPost, "/api/v1/knowledgebase/kb-other/wiki/auto-fix"},
		{http.MethodPut, "/api/v1/knowledgebase/kb-other/wiki/issues/1/status"},
		{http.MethodPost, "/api/v1/knowledgebase/kb-other/wiki/revert"},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			engine.ServeHTTP(rec, req)
			require.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
		})
	}
}

type stubWikiSearchRepo struct {
	interfaces.WikiPageRepository
	pages []*types.WikiPage
}

func (s *stubWikiSearchRepo) SearchAcross(_ context.Context, kbIDs []string, _ string, _ int) ([]*types.WikiPage, error) {
	allowed := make(map[string]bool, len(kbIDs))
	for _, id := range kbIDs {
		allowed[id] = true
	}
	var out []*types.WikiPage
	for _, p := range s.pages {
		if allowed[p.KnowledgeBaseID] {
			out = append(out, p)
		}
	}
	return out, nil
}

func TestWikiSearchAcrossEnforcesSpaceMembershipAndRejectsMemberAPIKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.User{}, &types.KnowledgeBase{}, &types.SpaceMember{}))

	kbRepo := apprepo.NewKnowledgeBaseRepository(db)
	spaceMemberRepo := apprepo.NewSpaceMemberRepository(db)
	userRepo := apprepo.NewUserRepository(db)
	spaceSvc := service.NewSpaceMemberService(spaceMemberRepo, kbRepo, userRepo, nil)
	kbSvc := service.NewKnowledgeBaseService(
		kbRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)

	now := time.Now()
	engWiki := &types.KnowledgeBase{
		ID:                 "space-eng-wiki",
		Name:               "Engineering Wiki",
		Type:               types.KnowledgeBaseTypeWiki,
		SpaceType:          types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: true,
		IndexingStrategy:   types.IndexingStrategy{WikiEnabled: true},
		TenantID:           1,
		CreatorID:          "alice",
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	require.NoError(t, db.Create(engWiki).Error)
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{
		SpaceID: engWiki.ID, UserID: "alice", Role: types.SpaceRoleSpaceAdmin,
	}))

	wikiRepo := &stubWikiSearchRepo{
		pages: []*types.WikiPage{
			{ID: "wp-1", TenantID: 1, KnowledgeBaseID: engWiki.ID, Slug: "secret-plan", Title: "Secret Architecture", Content: "Confidential roadmap"},
		},
	}
	wikiSvc := service.NewWikiPageService(wikiRepo, nil, kbSvc, nil, nil, nil, spaceSvc)
	wikiHandler := handler.NewWikiPageHandler(wikiSvc, kbSvc, nil, nil, nil)

	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}
	guards := newRBACGuards(cfg, nil, nil, nil, nil, nil, kbSvc, nil, nil, nil, nil, spaceSvc)

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		uid := c.GetHeader("X-Test-User")
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 1, UserID: uid, Role: types.TenantRoleContributor,
		})
		ctx = types.WithExecutionTenant(ctx, 1)
		if c.GetHeader("X-Member-API-Key") == "1" {
			ctx = types.WithMemberAPIKeyScope(ctx, types.MemberAPIKeyScope{
				KeyID: 1, TenantID: 1, UserID: uid, Name: "Agent",
			})
		}
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), uid)
		c.Next()
	})
	v1 := r.Group("/api/v1")
	v1.Use(guards.apiKeyAuthorizer.Middleware())
	RegisterWikiPageRoutes(v1, wikiHandler, guards)

	body := `{"knowledge_base_ids":["space-eng-wiki"],"query":"roadmap"}`

	// 1. Same-tenant non-member Bob via JWT MUST be denied (404 NotFound, zero wiki pages leaked).
	recBob := httptest.NewRecorder()
	reqBob := httptest.NewRequest(http.MethodPost, "/api/v1/wiki-search", strings.NewReader(body))
	reqBob.Header.Set("Content-Type", "application/json")
	reqBob.Header.Set("X-Test-User", "bob")
	r.ServeHTTP(recBob, reqBob)
	require.Equal(t, http.StatusNotFound, recBob.Code, "same-tenant non-member must not search unjoined Department/Project wiki: %s", recBob.Body.String())

	// 2. Joined Space member Alice via JWT succeeds (200 OK).
	recAlice := httptest.NewRecorder()
	reqAlice := httptest.NewRequest(http.MethodPost, "/api/v1/wiki-search", strings.NewReader(body))
	reqAlice.Header.Set("Content-Type", "application/json")
	reqAlice.Header.Set("X-Test-User", "alice")
	r.ServeHTTP(recAlice, reqAlice)
	require.Equal(t, http.StatusOK, recAlice.Code, recAlice.Body.String())
	var aliceResp struct {
		Data []*types.WikiPage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recAlice.Body.Bytes(), &aliceResp))
	require.Len(t, aliceResp.Data, 1)

	// 3. Even Space Admin Alice's Member API Key MUST be denied with 403 Forbidden on /wiki-search.
	recKey := httptest.NewRecorder()
	reqKey := httptest.NewRequest(http.MethodPost, "/api/v1/wiki-search", strings.NewReader(body))
	reqKey.Header.Set("Content-Type", "application/json")
	reqKey.Header.Set("X-Test-User", "alice")
	reqKey.Header.Set("X-Member-API-Key", "1")
	r.ServeHTTP(recKey, reqKey)
	require.Equal(t, http.StatusForbidden, recKey.Code, recKey.Body.String())
}
