package router

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	sessionhandler "github.com/Tencent/WeKnora/internal/handler/session"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type externalAPITestEnv struct {
	engine *gin.Engine
	db     *gorm.DB
}

func newExternalAPISwitchEnv(t *testing.T) *externalAPITestEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.User{},
		&types.KnowledgeBase{},
		&types.SpaceMember{},
		&types.Knowledge{},
	))

	users := []*types.User{
		{ID: "alice", Username: "Alice", Email: "alice@mivo.test", TenantID: 1, IsActive: true},
		{ID: "bob", Username: "Bob", Email: "bob@mivo.test", TenantID: 1, IsActive: true},
		{ID: "carol", Username: "Carol", Email: "carol@mivo.test", TenantID: 1, IsActive: true},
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

	now := time.Now()
	spaces := []*types.KnowledgeBase{
		{ID: "space-public", Name: "Public Plaza", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypePublicPlaza, TenantID: 1, CreatorID: "alice", CreatedAt: now, UpdatedAt: now},
		{ID: "space-eng", Name: "Engineering", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypeDepartmentProject, TenantID: 1, CreatorID: "alice", CreatedAt: now, UpdatedAt: now},
		{ID: "space-alice-vault", Name: "Alice Vault", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypePersonalVault, TenantID: 1, CreatorID: "alice", CreatedAt: now, UpdatedAt: now},
	}
	for _, sp := range spaces {
		require.NoError(t, db.Create(sp).Error)
	}
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{SpaceID: "space-public", UserID: "alice", Role: types.SpaceRoleSpaceAdmin}))
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{SpaceID: "space-eng", UserID: "alice", Role: types.SpaceRoleSpaceAdmin}))
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{SpaceID: "space-eng", UserID: "bob", Role: types.SpaceRoleEditor}))
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{SpaceID: "space-alice-vault", UserID: "alice", Role: types.SpaceRoleSpaceAdmin}))

	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}

	kbHandler := handler.NewKnowledgeBaseHandler(cfg, kbSvc, nil, nil, nil, spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, spaceSvc)
	guards := newRBACGuards(cfg, kbHandler, nil, nil, nil, nil, kbSvc, nil, nil, nil, nil, spaceSvc)

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		uid := c.GetHeader("X-Test-User")
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 1, UserID: uid, Role: types.TenantRoleContributor,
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

	return &externalAPITestEnv{engine: r, db: db}
}

func (e *externalAPITestEnv) doUserJSON(t *testing.T, method, path, user string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(body))
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("X-Test-User", user)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func TestMivoExternalAPI_SpaceExposureSwitchAndPersonalVaultRejection(t *testing.T) {
	env := newExternalAPISwitchEnv(t)

	t.Run("new spaces default to external_api_enabled=false", func(t *testing.T) {
		rec := env.doUserJSON(t, http.MethodPost, "/api/v1/knowledge-bases", "alice", map[string]any{
			"name":       "Product Specs",
			"space_type": "department_project",
		})
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		var resp struct {
			Success bool `json:"success"`
			Data    struct {
				ID                 string `json:"id"`
				ExternalAPIEnabled bool   `json:"external_api_enabled"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		assert.False(t, resp.Data.ExternalAPIEnabled)
	})

	t.Run("creating personal vault with external_api_enabled=true is rejected", func(t *testing.T) {
		rec := env.doUserJSON(t, http.MethodPost, "/api/v1/knowledge-bases", "alice", map[string]any{
			"name":                 "Forbidden Vault",
			"space_type":           "personal_vault",
			"external_api_enabled": true,
		})
		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	})

	t.Run("Space Admin can toggle External API Exposure on Public Plaza and Department/Project Space via PUT and PATCH", func(t *testing.T) {
		// PUT on Department/Project Space -> ON
		recPut := env.doUserJSON(t, http.MethodPut, "/api/v1/knowledge-bases/space-eng", "alice", map[string]any{
			"name":                 "Engineering",
			"description":          "Eng docs",
			"external_api_enabled": true,
		})
		require.Equal(t, http.StatusOK, recPut.Code, recPut.Body.String())
		var putResp struct {
			Data struct {
				ExternalAPIEnabled bool `json:"external_api_enabled"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(recPut.Body.Bytes(), &putResp))
		assert.True(t, putResp.Data.ExternalAPIEnabled)

		// PATCH on Public Plaza -> ON
		recPatchOn := env.doUserJSON(t, http.MethodPatch, "/api/v1/knowledge-bases/space-public", "alice", map[string]any{
			"external_api_enabled": true,
		})
		require.Equal(t, http.StatusOK, recPatchOn.Code, recPatchOn.Body.String())
		var patchOnResp struct {
			Data struct {
				ExternalAPIEnabled bool `json:"external_api_enabled"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(recPatchOn.Body.Bytes(), &patchOnResp))
		assert.True(t, patchOnResp.Data.ExternalAPIEnabled)

		// PATCH on Department/Project Space -> OFF
		recPatchOff := env.doUserJSON(t, http.MethodPatch, "/api/v1/knowledge-bases/space-eng", "alice", map[string]any{
			"external_api_enabled": false,
		})
		require.Equal(t, http.StatusOK, recPatchOff.Code, recPatchOff.Body.String())
		var patchOffResp struct {
			Data struct {
				ExternalAPIEnabled bool `json:"external_api_enabled"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(recPatchOff.Body.Bytes(), &patchOffResp))
		assert.False(t, patchOffResp.Data.ExternalAPIEnabled)
	})

	t.Run("non-Space-Admin (Editor and non-member) cannot toggle External API Exposure", func(t *testing.T) {
		// Bob is Editor in space-eng -> 403
		recEditor := env.doUserJSON(t, http.MethodPatch, "/api/v1/knowledge-bases/space-eng", "bob", map[string]any{
			"external_api_enabled": true,
		})
		assert.Equal(t, http.StatusForbidden, recEditor.Code, recEditor.Body.String())

		// Carol is non-member in space-eng -> 403
		recOutsider := env.doUserJSON(t, http.MethodPut, "/api/v1/knowledge-bases/space-eng", "carol", map[string]any{
			"name":                 "Engineering",
			"external_api_enabled": true,
		})
		assert.Equal(t, http.StatusForbidden, recOutsider.Code, recOutsider.Body.String())

		// Bob is default Contributor in Public Plaza -> 403
		recPlazaContrib := env.doUserJSON(t, http.MethodPatch, "/api/v1/knowledge-bases/space-public", "bob", map[string]any{
			"external_api_enabled": false,
		})
		assert.Equal(t, http.StatusForbidden, recPlazaContrib.Code, recPlazaContrib.Body.String())
	})

	t.Run("enabling external_api_enabled=true on Personal Vault via PUT or PATCH is rejected", func(t *testing.T) {
		recPut := env.doUserJSON(t, http.MethodPut, "/api/v1/knowledge-bases/space-alice-vault", "alice", map[string]any{
			"name":                 "Alice Vault",
			"external_api_enabled": true,
		})
		assert.Equal(t, http.StatusBadRequest, recPut.Code, recPut.Body.String())

		recPutNested := env.doUserJSON(t, http.MethodPut, "/api/v1/knowledge-bases/space-alice-vault", "alice", map[string]any{
			"name": "Alice Vault",
			"config": map[string]any{
				"external_api_enabled": true,
			},
		})
		assert.Equal(t, http.StatusBadRequest, recPutNested.Code, recPutNested.Body.String())

		recPatch := env.doUserJSON(t, http.MethodPatch, "/api/v1/knowledge-bases/space-alice-vault", "alice", map[string]any{
			"external_api_enabled": true,
		})
		assert.Equal(t, http.StatusBadRequest, recPatch.Code, recPatch.Body.String())

		var vault types.KnowledgeBase
		require.NoError(t, env.db.First(&vault, "id = ?", "space-alice-vault").Error)
		assert.False(t, vault.ExternalAPIEnabled, "Personal Vault must remain external_api_enabled=false")
	})
}

type externalAPIAuthStubUserService struct {
	interfaces.UserService
	usersByID    map[string]*types.User
	usersByToken map[string]*types.User
}

func (s *externalAPIAuthStubUserService) ValidateToken(_ context.Context, token string) (*types.User, uint64, error) {
	if u, ok := s.usersByToken[token]; ok && u != nil {
		return u, u.TenantID, nil
	}
	return nil, 0, assert.AnError
}

func (s *externalAPIAuthStubUserService) GetUserByID(_ context.Context, id string) (*types.User, error) {
	if u, ok := s.usersByID[id]; ok && u != nil {
		return u, nil
	}
	return nil, assert.AnError
}

type externalAPIAuthStubTenantService struct {
	interfaces.TenantService
	tenants map[uint64]*types.Tenant
}

func (s *externalAPIAuthStubTenantService) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	if t, ok := s.tenants[id]; ok && t != nil {
		return t, nil
	}
	return nil, assert.AnError
}

type externalAPIAuthStubMemberService struct {
	interfaces.TenantMemberService
	roles       map[string]types.TenantRole
	memberships map[string][]*types.TenantMember
}

func (s *externalAPIAuthStubMemberService) GetMembership(_ context.Context, userID string, tenantID uint64) (*types.TenantMember, error) {
	if list, ok := s.memberships[userID]; ok {
		for _, m := range list {
			if m != nil && m.TenantID == tenantID {
				return m, nil
			}
		}
		return nil, assert.AnError
	}
	role, ok := s.roles[userID]
	if !ok {
		return nil, assert.AnError
	}
	return &types.TenantMember{
		UserID:   userID,
		TenantID: 1,
		Role:     role,
		Status:   types.TenantMemberStatusActive,
	}, nil
}

func (s *externalAPIAuthStubMemberService) ListByUser(_ context.Context, userID string) ([]*types.TenantMember, error) {
	if list, ok := s.memberships[userID]; ok {
		return list, nil
	}
	role, ok := s.roles[userID]
	if !ok {
		return []*types.TenantMember{}, nil
	}
	return []*types.TenantMember{{
		UserID:   userID,
		TenantID: 1,
		Role:     role,
		Status:   types.TenantMemberStatusActive,
	}}, nil
}

type externalAPIStubChunkService struct {
	interfaces.ChunkService
	chunksByKnowledge map[string][]*types.Chunk
}

func (s *externalAPIStubChunkService) ListPagedChunksByKnowledgeID(
	_ context.Context, knowledgeID string, _ *types.Pagination, _ []types.ChunkType,
) (*types.PageResult, error) {
	list := s.chunksByKnowledge[knowledgeID]
	return &types.PageResult{Total: int64(len(list)), Page: 1, PageSize: 20, Data: list}, nil
}

type externalAPIFullKnowledgeService struct {
	searchTestKnowledgeService
}

func (s *externalAPIFullKnowledgeService) ListPagedKnowledgeByKnowledgeBaseID(
	ctx context.Context, kbID string, page *types.Pagination, filter types.KnowledgeListFilter,
) (*types.PageResult, error) {
	tid := types.MustTenantIDFromContext(ctx)
	items, total, err := s.repo.ListPagedKnowledgeByKnowledgeBaseID(ctx, tid, kbID, page, filter)
	if err != nil {
		return nil, err
	}
	return &types.PageResult{Total: total, Page: page.Page, PageSize: page.PageSize, Data: items}, nil
}

func (s *externalAPIFullKnowledgeService) GetKnowledgeBatchWithSharedAccess(
	ctx context.Context, tenantID uint64, ids []string,
) ([]*types.Knowledge, error) {
	return s.repo.GetKnowledgeBatch(ctx, tenantID, ids)
}

type externalAPIFullEnv struct {
	engine          *gin.Engine
	db              *gorm.DB
	memberAPIKeySvc interfaces.MemberAPIKeyService
	sessionSvc      *recordingBodySearchSessionService
}

func newExternalAPIFullEnv(t *testing.T) *externalAPIFullEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.Tenant{},
		&types.TenantMember{},
		&types.User{},
		&types.KnowledgeBase{},
		&types.SpaceMember{},
		&types.Knowledge{},
		&types.KnowledgeTag{},
		&types.KnowledgeTagRelation{},
		&types.MemberAPIKey{},
	))
	require.NoError(t, db.Create(&types.Tenant{ID: 1, Name: "Mivo Corp", Status: "active"}).Error)

	alice := &types.User{ID: "alice", Username: "Alice", Email: "alice@mivo.test", TenantID: 1, IsActive: true}
	bob := &types.User{ID: "bob", Username: "Bob", Email: "bob@mivo.test", TenantID: 1, IsActive: true}
	carol := &types.User{ID: "carol", Username: "Carol", Email: "carol@mivo.test", TenantID: 1, IsActive: true}
	for _, u := range []*types.User{alice, bob, carol} {
		require.NoError(t, db.Create(u).Error)
	}

	kbRepo := apprepo.NewKnowledgeBaseRepository(db)
	kgRepo := apprepo.NewKnowledgeRepository(db)
	spaceMemberRepo := apprepo.NewSpaceMemberRepository(db)
	userRepo := apprepo.NewUserRepository(db)
	memberKeyRepo := apprepo.NewMemberAPIKeyRepository(db)
	tenantMemberRepo := apprepo.NewTenantMemberRepository(db)
	tenantRepo := apprepo.NewTenantRepository(db)

	spaceSvc := service.NewSpaceMemberService(spaceMemberRepo, kbRepo, userRepo, nil)
	memberKeySvc := service.NewMemberAPIKeyService(memberKeyRepo, kbRepo, spaceSvc, tenantMemberRepo, tenantRepo)
	kbSvc := service.NewKnowledgeBaseService(
		kbRepo, kgRepo, nil, nil, nil, nil, nil, nil, tenantRepo, nil, nil, nil,
		spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)
	if aware, ok := kbSvc.(interface {
		SetMemberAPIKeyService(interfaces.MemberAPIKeyService)
	}); ok {
		aware.SetMemberAPIKeyService(memberKeySvc)
	}

	now := time.Now()
	spaces := []*types.KnowledgeBase{
		{ID: "space-public", Name: "Public Plaza", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypePublicPlaza, ExternalAPIEnabled: true, TenantID: 1, CreatorID: "alice", CreatedAt: now, UpdatedAt: now},
		{ID: "space-eng-exposed", Name: "Engineering Exposed", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: true, TenantID: 1, CreatorID: "alice", CreatedAt: now, UpdatedAt: now},
		{ID: "space-eng-private", Name: "Engineering Private", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: false, TenantID: 1, CreatorID: "alice", CreatedAt: now, UpdatedAt: now},
		{ID: "space-finance-exposed", Name: "Finance Exposed", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: true, TenantID: 1, CreatorID: "bob", CreatedAt: now, UpdatedAt: now},
		{ID: "space-alice-vault", Name: "Alice Vault", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypePersonalVault, ExternalAPIEnabled: false, TenantID: 1, CreatorID: "alice", CreatedAt: now, UpdatedAt: now},
		{ID: "space-bob-vault", Name: "Bob Vault", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypePersonalVault, ExternalAPIEnabled: false, TenantID: 1, CreatorID: "bob", CreatedAt: now, UpdatedAt: now},
	}
	for _, sp := range spaces {
		require.NoError(t, db.Create(sp).Error)
	}
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{SpaceID: "space-public", UserID: "alice", Role: types.SpaceRoleSpaceAdmin}))
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{SpaceID: "space-eng-exposed", UserID: "alice", Role: types.SpaceRoleSpaceAdmin}))
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{SpaceID: "space-eng-private", UserID: "alice", Role: types.SpaceRoleSpaceAdmin}))
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{SpaceID: "space-finance-exposed", UserID: "bob", Role: types.SpaceRoleSpaceAdmin}))
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{SpaceID: "space-alice-vault", UserID: "alice", Role: types.SpaceRoleSpaceAdmin}))
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{SpaceID: "space-bob-vault", UserID: "bob", Role: types.SpaceRoleSpaceAdmin}))

	docs := []*types.Knowledge{
		{ID: "doc-public-zp", TenantID: 1, KnowledgeBaseID: "space-public", CreatorID: "alice", Type: "file", Title: "招聘制度.pdf", FileName: "招聘制度.pdf", FileType: "pdf", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-eng-exposed-zp", TenantID: 1, KnowledgeBaseID: "space-eng-exposed", CreatorID: "alice", Type: "file", Title: "招聘研发开放题库.pdf", FileName: "招聘研发开放题库.pdf", FileType: "pdf", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-eng-private-zp", TenantID: 1, KnowledgeBaseID: "space-eng-private", CreatorID: "alice", Type: "file", Title: "招聘研发未公开草稿.pdf", FileName: "招聘研发未公开草稿.pdf", FileType: "pdf", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-finance-exposed-zp", TenantID: 1, KnowledgeBaseID: "space-finance-exposed", CreatorID: "bob", Type: "file", Title: "招聘财务预算.pdf", FileName: "招聘财务预算.pdf", FileType: "pdf", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-alice-vault", TenantID: 1, KnowledgeBaseID: "space-alice-vault", CreatorID: "alice", Type: "file", Title: "招聘个人私密笔记.md", FileName: "招聘个人私密笔记.md", FileType: "md", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-bob-vault", TenantID: 1, KnowledgeBaseID: "space-bob-vault", CreatorID: "bob", Type: "file", Title: "招聘Bob私密笔记.md", FileName: "招聘Bob私密笔记.md", FileType: "md", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
	}
	for _, d := range docs {
		require.NoError(t, kgRepo.CreateKnowledge(context.Background(), d))
	}

	kgSvc := &externalAPIFullKnowledgeService{searchTestKnowledgeService: searchTestKnowledgeService{repo: kgRepo}}
	chunkSvc := &externalAPIStubChunkService{
		chunksByKnowledge: map[string][]*types.Chunk{
			"doc-public-zp":          {{ID: "ch-pub", KnowledgeID: "doc-public-zp", KnowledgeBaseID: "space-public", Content: "公共招聘制度"}},
			"doc-eng-exposed-zp":     {{ID: "ch-eng-exp", KnowledgeID: "doc-eng-exposed-zp", KnowledgeBaseID: "space-eng-exposed", Content: "开放研发题库"}},
			"doc-eng-private-zp":     {{ID: "ch-eng-prv", KnowledgeID: "doc-eng-private-zp", KnowledgeBaseID: "space-eng-private", Content: "未公开研发草稿"}},
			"doc-finance-exposed-zp": {{ID: "ch-fin-exp", KnowledgeID: "doc-finance-exposed-zp", KnowledgeBaseID: "space-finance-exposed", Content: "财务预算"}},
			"doc-alice-vault":        {{ID: "ch-av", KnowledgeID: "doc-alice-vault", KnowledgeBaseID: "space-alice-vault", Content: "Alice个人私密"}},
		},
	}
	sessionSvc := &recordingBodySearchSessionService{
		chunksByKB: map[string][]*types.SearchResult{
			"space-public":          {{ID: "c-pub", KnowledgeID: "doc-public-zp", KnowledgeBaseID: "space-public", Content: "公共招聘制度正文"}},
			"space-eng-exposed":     {{ID: "c-eng-exp", KnowledgeID: "doc-eng-exposed-zp", KnowledgeBaseID: "space-eng-exposed", Content: "开放研发题库正文"}},
			"space-eng-private":     {{ID: "c-eng-prv", KnowledgeID: "doc-eng-private-zp", KnowledgeBaseID: "space-eng-private", Content: "未公开研发草稿正文"}},
			"space-finance-exposed": {{ID: "c-fin-exp", KnowledgeID: "doc-finance-exposed-zp", KnowledgeBaseID: "space-finance-exposed", Content: "财务预算正文"}},
			"space-alice-vault":     {{ID: "c-av", KnowledgeID: "doc-alice-vault", KnowledgeBaseID: "space-alice-vault", Content: "Alice私密正文"}},
			"space-bob-vault":       {{ID: "c-bv", KnowledgeID: "doc-bob-vault", KnowledgeBaseID: "space-bob-vault", Content: "Bob私密正文"}},
		},
	}

	userSvc := &externalAPIAuthStubUserService{
		usersByID: map[string]*types.User{"alice": alice, "bob": bob, "carol": carol},
		usersByToken: map[string]*types.User{
			"jwt-alice": alice,
			"jwt-bob":   bob,
			"jwt-carol": carol,
		},
	}
	tenantSvc := &externalAPIAuthStubTenantService{
		tenants: map[uint64]*types.Tenant{1: {ID: 1, Name: "Mivo Corp"}},
	}
	memberSvc := &externalAPIAuthStubMemberService{
		roles: map[string]types.TenantRole{
			"alice": types.TenantRoleAdmin,
			"bob":   types.TenantRoleContributor,
			"carol": types.TenantRoleViewer,
		},
	}

	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}

	kbHandler := handler.NewKnowledgeBaseHandler(cfg, kbSvc, kgSvc, nil, nil, spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, spaceSvc)
	kgHandler := handler.NewKnowledgeHandler(cfg, kgSvc, kbSvc, nil, nil, nil, nil, nil, spaceRBACNoopEnqueuer{}, nil, nil, spaceSvc)
	chunkHandler := handler.NewChunkHandler(chunkSvc, kgSvc)
	spaceMemberHandler := handler.NewSpaceMemberHandler(spaceSvc)
	memberAPIKeyHandler := handler.NewMemberAPIKeyHandler(memberKeySvc, tenantRepo)
	sessHandler := sessionhandler.NewHandler(
		sessionSvc, nil, nil, nil, cfg, kbSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc, kgSvc,
	)

	guards := newRBACGuards(cfg, kbHandler, nil, kgHandler, chunkHandler, nil, kbSvc, kgSvc, chunkSvc, nil, nil, spaceSvc)

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(middleware.AuthWithMemberAPIKeys(tenantSvc, userSvc, memberSvc, nil, memberKeySvc, cfg))

	v1 := r.Group("/api/v1")
	v1.Use(guards.apiKeyAuthorizer.Middleware())
	RegisterKnowledgeBaseRoutes(v1, kbHandler, guards)
	RegisterSpaceMemberRoutes(v1, spaceMemberHandler, guards)
	RegisterKnowledgeRoutes(v1, kgHandler, guards)
	RegisterChunkRoutes(v1, chunkHandler, guards)
	RegisterChatRoutes(v1, sessHandler, guards)
	RegisterMemberAPIKeyRoutes(v1, memberAPIKeyHandler, guards)

	guards.assertAPIKeyPoliciesMatchRoutes(r)

	return &externalAPIFullEnv{
		engine:          r,
		db:              db,
		memberAPIKeySvc: memberKeySvc,
		sessionSvc:      sessionSvc,
	}
}

func (e *externalAPIFullEnv) doReq(t *testing.T, method, path string, headers map[string]string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(body))
	}
	req := httptest.NewRequest(method, path, &buf)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func (e *externalAPIFullEnv) bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func TestMivoExternalAPI_MemberAPIKeyLifecycleAndAuth(t *testing.T) {
	env := newExternalAPIFullEnv(t)

	// 1. Viewer Carol (NOT tenant owner!) can create a personal Member API Key
	createRec := env.doReq(t, http.MethodPost, "/api/v1/me/api-keys", env.bearer("jwt-carol"), map[string]any{
		"name": "Carol Antigravity",
	})
	require.Equal(t, http.StatusCreated, createRec.Code, createRec.Body.String())

	var createResp struct {
		Success bool `json:"success"`
		Data    struct {
			ID        uint64 `json:"id"`
			Name      string `json:"name"`
			KeyPrefix string `json:"key_prefix"`
			Status    string `json:"status"`
			Token     string `json:"token"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &createResp))
	assert.True(t, createResp.Success)
	assert.NotZero(t, createResp.Data.ID)
	assert.Equal(t, "Carol Antigravity", createResp.Data.Name)
	assert.Equal(t, "active", createResp.Data.Status)
	assert.True(t, len(createResp.Data.Token) > 20)
	assert.Contains(t, createResp.Data.Token, types.MemberAPIKeyTokenPrefix)
	assert.NotEmpty(t, createResp.Data.KeyPrefix)

	carolToken := createResp.Data.Token
	carolKeyID := createResp.Data.ID

	// 2. Listing returns metadata only (NEVER raw token or key_hash)
	listRec := env.doReq(t, http.MethodGet, "/api/v1/me/api-keys", env.bearer("jwt-carol"), nil)
	require.Equal(t, http.StatusOK, listRec.Code, listRec.Body.String())
	assert.NotContains(t, listRec.Body.String(), carolToken, "raw token must never appear in list response")
	assert.NotContains(t, listRec.Body.String(), "key_hash", "key_hash must never be serialized")

	// 3. Alice cannot revoke Carol's key (404)
	aliceRevokeRec := env.doReq(t, http.MethodDelete, "/api/v1/me/api-keys/1", env.bearer("jwt-alice"), nil)
	assert.Equal(t, http.StatusNotFound, aliceRevokeRec.Code, aliceRevokeRec.Body.String())

	// 4. Carol authenticates via Authorization: Bearer <member-api-key> AND X-API-Key: <member-api-key>
	bearerRec := env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases", env.bearer(carolToken), nil)
	require.Equal(t, http.StatusOK, bearerRec.Code, bearerRec.Body.String())

	xKeyRec := env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases", map[string]string{"X-API-Key": carolToken}, nil)
	require.Equal(t, http.StatusOK, xKeyRec.Code, xKeyRec.Body.String())

	// last_used_at is populated immediately after use
	listAfterUse := env.doReq(t, http.MethodGet, "/api/v1/me/api-keys", env.bearer("jwt-carol"), nil)
	require.Equal(t, http.StatusOK, listAfterUse.Code)
	var listResp struct {
		Data []struct {
			ID         uint64     `json:"id"`
			LastUsedAt *time.Time `json:"last_used_at"`
			Status     string     `json:"status"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(listAfterUse.Body.Bytes(), &listResp))
	require.Len(t, listResp.Data, 1)
	assert.NotNil(t, listResp.Data[0].LastUsedAt, "last_used_at must be updated on API Key use")

	// 5. Member API Key is strictly read-only: cannot manage keys or mutate spaces/docs/pins
	assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodPost, "/api/v1/me/api-keys", env.bearer(carolToken), map[string]any{"name": "Self Mint"}).Code)
	assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodPost, "/api/v1/knowledge-bases", env.bearer(carolToken), map[string]any{"name": "Hack", "space_type": "department_project"}).Code)
	assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodPut, "/api/v1/knowledge-bases/space-public", env.bearer(carolToken), map[string]any{"name": "Hack"}).Code)
	assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodDelete, "/api/v1/knowledge/doc-public-zp", env.bearer(carolToken), nil).Code)
	assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodPut, "/api/v1/knowledge-bases/space-public/pin", env.bearer(carolToken), nil).Code)

	// 6. Revoking key immediately yields 401 Unauthorized on next request
	revokeRec := env.doReq(t, http.MethodDelete, "/api/v1/me/api-keys/"+jsonNumber(carolKeyID), env.bearer("jwt-carol"), nil)
	require.Equal(t, http.StatusOK, revokeRec.Code, revokeRec.Body.String())

	afterRevokeBearer := env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases", env.bearer(carolToken), nil)
	assert.Equal(t, http.StatusUnauthorized, afterRevokeBearer.Code, afterRevokeBearer.Body.String())

	afterRevokeXKey := env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases", map[string]string{"X-API-Key": carolToken}, nil)
	assert.Equal(t, http.StatusUnauthorized, afterRevokeXKey.Code, afterRevokeXKey.Body.String())

	// 7. Expired key immediately yields 401 Unauthorized
	expCreate, err := env.memberAPIKeySvc.CreateMemberAPIKey(context.Background(), interfaces.MemberAPIKeyCreateRequest{
		TenantID: 1,
		UserID:   "carol",
		Name:     "Short-lived Key",
	})
	require.NoError(t, err)
	past := time.Now().UTC().Add(-time.Minute)
	require.NoError(t, env.db.Model(&types.MemberAPIKey{}).Where("id = ?", expCreate.APIKey.ID).Update("expires_at", &past).Error)

	expiredRec := env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases", env.bearer(expCreate.Token), nil)
	assert.Equal(t, http.StatusUnauthorized, expiredRec.Code, expiredRec.Body.String())
}

func TestMivoExternalAPI_ScopedRESTRetrievalZeroLeakageAndImmediateEffect(t *testing.T) {
	env := newExternalAPIFullEnv(t)

	aliceCreated, err := env.memberAPIKeySvc.CreateMemberAPIKey(context.Background(), interfaces.MemberAPIKeyCreateRequest{
		TenantID: 1, UserID: "alice", Name: "Alice Agent Key",
	})
	require.NoError(t, err)
	aliceKey := aliceCreated.Token

	bobCreated, err := env.memberAPIKeySvc.CreateMemberAPIKey(context.Background(), interfaces.MemberAPIKeyCreateRequest{
		TenantID: 1, UserID: "bob", Name: "Bob Agent Key",
	})
	require.NoError(t, err)
	bobKey := bobCreated.Token

	t.Run("reusable service contract for Ticket #10 resolves exact live Space intersection", func(t *testing.T) {
		authKey, err := env.memberAPIKeySvc.AuthenticateMemberAPIKey(context.Background(), aliceKey)
		require.NoError(t, err)
		assert.Equal(t, "alice", authKey.UserID)

		aliceSpaceIDs, err := env.memberAPIKeySvc.ResolveExternalExposedSpaceIDs(context.Background(), 1, "alice")
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"space-public", "space-eng-exposed"}, aliceSpaceIDs)

		bobSpaceIDs, err := env.memberAPIKeySvc.ResolveExternalExposedSpaceIDs(context.Background(), 1, "bob")
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"space-public", "space-finance-exposed"}, bobSpaceIDs)
	})

	t.Run("space listing and space get expose only readable external_api_enabled non-vault spaces", func(t *testing.T) {
		rec := env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases", env.bearer(aliceKey), nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var listResp struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
		gotIDs := make([]string, 0, len(listResp.Data))
		for _, item := range listResp.Data {
			gotIDs = append(gotIDs, item.ID)
		}
		assert.ElementsMatch(t, []string{"space-public", "space-eng-exposed"}, gotIDs)

		// Positive GET
		assert.Equal(t, http.StatusOK, env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases/space-public", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusOK, env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases/space-eng-exposed", env.bearer(aliceKey), nil).Code)
		// Negative GET (unexposed, unauthorized dept space, own vault, foreign vault)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases/space-eng-private", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases/space-finance-exposed", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases/space-alice-vault", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases/space-bob-vault", env.bearer(aliceKey), nil).Code)
	})

	t.Run("fast metadata search and keyword search return zero leaks across unexposed, unauthorized, and vault spaces", func(t *testing.T) {
		rec := env.doReq(t, http.MethodGet, "/api/v1/knowledge/fast-search?q=zp", env.bearer(aliceKey), nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var fastResp struct {
			Data []*types.Knowledge `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &fastResp))
		ids := extractDocIDs(fastResp.Data)
		assert.ElementsMatch(t, []string{"doc-public-zp", "doc-eng-exposed-zp"}, ids)

		// Explicitly targeting unexposed, unauthorized, and Personal Vault spaces returns empty
		recTargeted := env.doReq(t, http.MethodGet,
			"/api/v1/knowledge/fast-search?q=zp&knowledge_base_ids=space-eng-private,space-finance-exposed,space-alice-vault,space-bob-vault",
			env.bearer(aliceKey), nil)
		require.Equal(t, http.StatusOK, recTargeted.Code, recTargeted.Body.String())
		var targetedResp struct {
			Data []*types.Knowledge `json:"data"`
		}
		require.NoError(t, json.Unmarshal(recTargeted.Body.Bytes(), &targetedResp))
		assert.Empty(t, targetedResp.Data)

		// GET /knowledge/search
		recKW := env.doReq(t, http.MethodGet, "/api/v1/knowledge/search?keyword=招聘", env.bearer(aliceKey), nil)
		require.Equal(t, http.StatusOK, recKW.Code, recKW.Body.String())
		var kwResp struct {
			Data []*types.Knowledge `json:"data"`
		}
		require.NoError(t, json.Unmarshal(recKW.Body.Bytes(), &kwResp))
		assert.ElementsMatch(t, []string{"doc-public-zp", "doc-eng-exposed-zp"}, extractDocIDs(kwResp.Data))
	})

	t.Run("hybrid body search pre-filters strictly to exposed readable non-vault spaces", func(t *testing.T) {
		// Unscoped POST /knowledge-search
		env.sessionSvc.callCount = 0
		rec := env.doReq(t, http.MethodPost, "/api/v1/knowledge-search", env.bearer(aliceKey), map[string]any{
			"query": "招聘",
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, 1, env.sessionSvc.callCount)
		assert.ElementsMatch(t, []string{"space-public", "space-eng-exposed"}, env.sessionSvc.lastKBIDs)

		// Mixed scopes strip unexposed, unauthorized, and vault spaces
		env.sessionSvc.callCount = 0
		recMixed := env.doReq(t, http.MethodPost, "/api/v1/knowledge-search", env.bearer(aliceKey), map[string]any{
			"query":              "招聘",
			"knowledge_base_ids": []string{"space-public", "space-eng-private", "space-finance-exposed", "space-alice-vault"},
		})
		require.Equal(t, http.StatusOK, recMixed.Code, recMixed.Body.String())
		assert.Equal(t, 1, env.sessionSvc.callCount)
		assert.Equal(t, []string{"space-public"}, env.sessionSvc.lastKBIDs)

		// Only forbidden/unexposed spaces -> empty response, ZERO retrieval invocation
		env.sessionSvc.callCount = 0
		recDenied := env.doReq(t, http.MethodPost, "/api/v1/knowledge-search", env.bearer(aliceKey), map[string]any{
			"query":              "招聘",
			"knowledge_base_ids": []string{"space-eng-private", "space-finance-exposed", "space-alice-vault"},
		})
		require.Equal(t, http.StatusOK, recDenied.Code, recDenied.Body.String())
		assert.Equal(t, 0, env.sessionSvc.callCount)

		// knowledge_ids targeting vault / unexposed / unauthorized docs are stripped
		env.sessionSvc.callCount = 0
		recDocIDs := env.doReq(t, http.MethodPost, "/api/v1/knowledge-search", env.bearer(aliceKey), map[string]any{
			"query":         "招聘",
			"knowledge_ids": []string{"doc-alice-vault", "doc-eng-private-zp", "doc-finance-exposed-zp", "doc-public-zp"},
		})
		require.Equal(t, http.StatusOK, recDocIDs.Code, recDocIDs.Body.String())
		assert.Equal(t, 1, env.sessionSvc.callCount)
		assert.Equal(t, []string{"doc-public-zp"}, env.sessionSvc.lastKnowledgeIDs)

		// Per-KB hybrid-search denies unexposed, unauthorized, and vault spaces
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodPost, "/api/v1/knowledge-bases/space-eng-private/hybrid-search", env.bearer(aliceKey), map[string]any{"query_text": "招聘"}).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodPost, "/api/v1/knowledge-bases/space-finance-exposed/hybrid-search", env.bearer(aliceKey), map[string]any{"query_text": "招聘"}).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodPost, "/api/v1/knowledge-bases/space-alice-vault/hybrid-search", env.bearer(aliceKey), map[string]any{"query_text": "招聘"}).Code)

		// Per-KB hybrid-search rejects multi-KB request smuggling an unexposed or vault space
		recSmuggleUnexposed := env.doReq(t, http.MethodPost, "/api/v1/knowledge-bases/space-public/hybrid-search", env.bearer(aliceKey), map[string]any{
			"query_text":         "招聘",
			"knowledge_base_ids": []string{"space-public", "space-eng-private"},
		})
		assert.Equal(t, http.StatusNotFound, recSmuggleUnexposed.Code, recSmuggleUnexposed.Body.String())

		recSmuggleVault := env.doReq(t, http.MethodPost, "/api/v1/knowledge-bases/space-public/hybrid-search", env.bearer(aliceKey), map[string]any{
			"query_text":         "招聘",
			"knowledge_base_ids": []string{"space-public", "space-alice-vault"},
		})
		assert.Equal(t, http.StatusNotFound, recSmuggleVault.Code, recSmuggleVault.Body.String())
	})

	t.Run("document list, document read, batch read, chunks, and download enforce zero leakage", func(t *testing.T) {
		// Document list
		assert.Equal(t, http.StatusOK, env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases/space-eng-exposed/knowledge", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases/space-eng-private/knowledge", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases/space-finance-exposed/knowledge", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases/space-alice-vault/knowledge", env.bearer(aliceKey), nil).Code)

		// Single document read
		assert.Equal(t, http.StatusOK, env.doReq(t, http.MethodGet, "/api/v1/knowledge/doc-eng-exposed-zp", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge/doc-eng-private-zp", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge/doc-finance-exposed-zp", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge/doc-alice-vault", env.bearer(aliceKey), nil).Code)

		// Batch document read filters out forbidden/unexposed/vault docs
		batchRec := env.doReq(t, http.MethodGet,
			"/api/v1/knowledge/batch?ids=doc-public-zp&ids=doc-eng-private-zp&ids=doc-finance-exposed-zp&ids=doc-alice-vault",
			env.bearer(aliceKey), nil)
		require.Equal(t, http.StatusOK, batchRec.Code, batchRec.Body.String())
		var batchResp struct {
			Data []*types.Knowledge `json:"data"`
		}
		require.NoError(t, json.Unmarshal(batchRec.Body.Bytes(), &batchResp))
		assert.Equal(t, []string{"doc-public-zp"}, extractDocIDs(batchResp.Data))

		// Chunks read
		assert.Equal(t, http.StatusOK, env.doReq(t, http.MethodGet, "/api/v1/chunks/doc-eng-exposed-zp", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/chunks/doc-eng-private-zp", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/chunks/doc-alice-vault", env.bearer(aliceKey), nil).Code)

		// Download denied for unexposed, unauthorized, and vault docs
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge/doc-eng-private-zp/download", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge/doc-finance-exposed-zp/download", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge/doc-alice-vault/download", env.bearer(aliceKey), nil).Code)
	})

	t.Run("flipping External API Exposure OFF takes effect immediately without reissuing keys", func(t *testing.T) {
		toggleOff := env.doReq(t, http.MethodPatch, "/api/v1/knowledge-bases/space-eng-exposed", env.bearer("jwt-alice"), map[string]any{
			"external_api_enabled": false,
		})
		require.Equal(t, http.StatusOK, toggleOff.Code, toggleOff.Body.String())

		// Alice's SAME key immediately loses access across ALL endpoints
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases/space-eng-exposed", env.bearer(aliceKey), nil).Code)
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge/doc-eng-exposed-zp", env.bearer(aliceKey), nil).Code)

		fastRec := env.doReq(t, http.MethodGet, "/api/v1/knowledge/fast-search?q=zp", env.bearer(aliceKey), nil)
		require.Equal(t, http.StatusOK, fastRec.Code)
		var fastResp struct {
			Data []*types.Knowledge `json:"data"`
		}
		require.NoError(t, json.Unmarshal(fastRec.Body.Bytes(), &fastResp))
		assert.Equal(t, []string{"doc-public-zp"}, extractDocIDs(fastResp.Data))

		// Restore external_api_enabled=true for membership test
		toggleOn := env.doReq(t, http.MethodPatch, "/api/v1/knowledge-bases/space-eng-exposed", env.bearer("jwt-alice"), map[string]any{
			"external_api_enabled": true,
		})
		require.Equal(t, http.StatusOK, toggleOn.Code)
	})

	t.Run("adding and removing Space membership takes effect immediately on existing Member API Key", func(t *testing.T) {
		// Initially Bob CANNOT read space-eng-exposed
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge/doc-eng-exposed-zp", env.bearer(bobKey), nil).Code)

		// Alice adds Bob as Viewer to space-eng-exposed
		addRec := env.doReq(t, http.MethodPost, "/api/v1/knowledge-bases/space-eng-exposed/members", env.bearer("jwt-alice"), map[string]any{
			"user_id": "bob",
			"role":    "viewer",
		})
		require.Equal(t, http.StatusOK, addRec.Code, addRec.Body.String())

		// Bob's SAME existing API Key IMMEDIATELY gains read access
		assert.Equal(t, http.StatusOK, env.doReq(t, http.MethodGet, "/api/v1/knowledge/doc-eng-exposed-zp", env.bearer(bobKey), nil).Code)

		// Alice removes Bob from space-eng-exposed
		rmRec := env.doReq(t, http.MethodDelete, "/api/v1/knowledge-bases/space-eng-exposed/members/bob", env.bearer("jwt-alice"), nil)
		require.Equal(t, http.StatusOK, rmRec.Code, rmRec.Body.String())

		// Bob's SAME existing API Key IMMEDIATELY loses access on the very next request
		assert.Equal(t, http.StatusForbidden, env.doReq(t, http.MethodGet, "/api/v1/knowledge/doc-eng-exposed-zp", env.bearer(bobKey), nil).Code)
		fastBob := env.doReq(t, http.MethodGet, "/api/v1/knowledge/fast-search?q=zp", env.bearer(bobKey), nil)
		require.Equal(t, http.StatusOK, fastBob.Code)
		var bobFastResp struct {
			Data []*types.Knowledge `json:"data"`
		}
		require.NoError(t, json.Unmarshal(fastBob.Body.Bytes(), &bobFastResp))
		assert.ElementsMatch(t, []string{"doc-public-zp", "doc-finance-exposed-zp"}, extractDocIDs(bobFastResp.Data))
	})

	t.Run("Member API Key resolves cross-workspace exposed Spaces across REST list, search, fast-search, and body search", func(t *testing.T) {
		const teamTenant uint64 = 10000
		require.NoError(t, env.db.Create(&types.Tenant{ID: teamTenant, Name: "Shared Team Workspace", Status: "active"}).Error)
		tenantMemberRepo := apprepo.NewTenantMemberRepository(env.db)
		require.NoError(t, tenantMemberRepo.Create(context.Background(), &types.TenantMember{
			TenantID: teamTenant, UserID: "carol", Role: types.TenantRoleContributor, Status: types.TenantMemberStatusActive,
		}))

		now := time.Now()
		require.NoError(t, env.db.Create(&types.KnowledgeBase{
			ID: "space-team-plaza", Name: "Team Plaza", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypePublicPlaza, ExternalAPIEnabled: true,
			TenantID: teamTenant, CreatorID: "alice", CreatedAt: now, UpdatedAt: now,
		}).Error)
		require.NoError(t, env.db.Create(&types.KnowledgeBase{
			ID: "space-team-unexposed", Name: "Team Hidden", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypePublicPlaza, ExternalAPIEnabled: false,
			TenantID: teamTenant, CreatorID: "alice", CreatedAt: now, UpdatedAt: now,
		}).Error)
		kgRepo := apprepo.NewKnowledgeRepository(env.db)
		require.NoError(t, kgRepo.CreateKnowledge(context.Background(), &types.Knowledge{
			ID: "doc-team-plaza-zp", TenantID: teamTenant, KnowledgeBaseID: "space-team-plaza",
			CreatorID: "alice", Type: "file", Title: "招聘跨团队手册.pdf", FileName: "招聘跨团队手册.pdf",
			FileType: "pdf", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
			CreatedAt: now, UpdatedAt: now,
		}))
		env.sessionSvc.chunksByKB["space-team-plaza"] = []*types.SearchResult{
			{ID: "c-team-plaza", KnowledgeID: "doc-team-plaza-zp", KnowledgeBaseID: "space-team-plaza", Content: "跨团队招聘手册正文"},
		}

		// Carol's API key (created in tenant 1) now sees space-public (tenant 1) + space-team-plaza (tenant 10000).
		carolCreated, err := env.memberAPIKeySvc.CreateMemberAPIKey(context.Background(), interfaces.MemberAPIKeyCreateRequest{
			TenantID: 1, UserID: "carol", Name: "Carol Cross WS",
		})
		require.NoError(t, err)
		carolKey := carolCreated.Token

		// 1. GET /api/v1/knowledge-bases
		recKBs := env.doReq(t, http.MethodGet, "/api/v1/knowledge-bases", env.bearer(carolKey), nil)
		require.Equal(t, http.StatusOK, recKBs.Code, recKBs.Body.String())
		var kbResp struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(recKBs.Body.Bytes(), &kbResp))
		kbIDs := make([]string, 0, len(kbResp.Data))
		for _, item := range kbResp.Data {
			kbIDs = append(kbIDs, item.ID)
		}
		assert.ElementsMatch(t, []string{"space-public", "space-team-plaza"}, kbIDs)

		// 2. GET /api/v1/knowledge/search
		recKW := env.doReq(t, http.MethodGet, "/api/v1/knowledge/search?keyword=招聘", env.bearer(carolKey), nil)
		require.Equal(t, http.StatusOK, recKW.Code, recKW.Body.String())
		var kwResp struct {
			Data []*types.Knowledge `json:"data"`
		}
		require.NoError(t, json.Unmarshal(recKW.Body.Bytes(), &kwResp))
		assert.ElementsMatch(t, []string{"doc-public-zp", "doc-team-plaza-zp"}, extractDocIDs(kwResp.Data))

		// 3. GET /api/v1/knowledge/fast-search
		recFast := env.doReq(t, http.MethodGet, "/api/v1/knowledge/fast-search?q=zp", env.bearer(carolKey), nil)
		require.Equal(t, http.StatusOK, recFast.Code, recFast.Body.String())
		var fastResp struct {
			Data []*types.Knowledge `json:"data"`
		}
		require.NoError(t, json.Unmarshal(recFast.Body.Bytes(), &fastResp))
		assert.ElementsMatch(t, []string{"doc-public-zp", "doc-team-plaza-zp"}, extractDocIDs(fastResp.Data))

		// 4. POST /api/v1/knowledge-search
		recBody := env.doReq(t, http.MethodPost, "/api/v1/knowledge-search", env.bearer(carolKey), map[string]any{"query": "招聘"})
		require.Equal(t, http.StatusOK, recBody.Code, recBody.Body.String())
		var bodyResp struct {
			Data []*types.SearchResult `json:"data"`
		}
		require.NoError(t, json.Unmarshal(recBody.Body.Bytes(), &bodyResp))
		bodyKBs := make([]string, 0, len(bodyResp.Data))
		for _, r := range bodyResp.Data {
			bodyKBs = append(bodyKBs, r.KnowledgeBaseID)
		}
		assert.ElementsMatch(t, []string{"space-public", "space-team-plaza"}, bodyKBs)
	})
}

func extractDocIDs(docs []*types.Knowledge) []string {
	ids := make([]string, 0, len(docs))
	for _, d := range docs {
		ids = append(ids, d.ID)
	}
	return ids
}

func jsonNumber(v uint64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
