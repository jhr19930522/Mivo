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

type searchTestKnowledgeService struct {
	interfaces.KnowledgeService
	repo interfaces.KnowledgeRepository
}

func (s *searchTestKnowledgeService) FastMetadataSearch(
	ctx context.Context, scopes []types.KnowledgeSearchScope, keyword string, limit int, fileTypes []string,
) ([]*types.Knowledge, bool, error) {
	return s.repo.FastMetadataSearch(ctx, scopes, keyword, limit, fileTypes)
}

func (s *searchTestKnowledgeService) SearchKnowledgeForScopes(
	ctx context.Context, scopes []types.KnowledgeSearchScope, keyword string, offset, limit int, fileTypes []string,
) ([]*types.Knowledge, bool, int64, error) {
	return s.repo.SearchKnowledgeInScopes(ctx, scopes, keyword, offset, limit, fileTypes)
}

func (s *searchTestKnowledgeService) GetKnowledgeByID(ctx context.Context, id string) (*types.Knowledge, error) {
	tid := types.MustTenantIDFromContext(ctx)
	return s.repo.GetKnowledgeByID(ctx, tid, id)
}

func (s *searchTestKnowledgeService) GetKnowledgeByIDOnly(ctx context.Context, id string) (*types.Knowledge, error) {
	return s.repo.GetKnowledgeByIDOnly(ctx, id)
}

func (s *searchTestKnowledgeService) GetKnowledgeBatch(ctx context.Context, tenantID uint64, ids []string) ([]*types.Knowledge, error) {
	return s.repo.GetKnowledgeBatch(ctx, tenantID, ids)
}

func (s *searchTestKnowledgeService) UpdateKnowledge(ctx context.Context, updated *types.Knowledge) error {
	existing, err := s.repo.GetKnowledgeByIDOnly(ctx, updated.ID)
	if err != nil {
		return err
	}
	if updated.Title != "" {
		existing.Title = updated.Title
	}
	return s.repo.UpdateKnowledge(ctx, existing)
}

func (s *searchTestKnowledgeService) MoveKnowledgeToFolder(
	ctx context.Context, kbID string, ids []string, folderPath string,
) (int64, error) {
	tid := types.MustTenantIDFromContext(ctx)
	return s.repo.UpdateKnowledgeFolderPath(ctx, tid, kbID, ids, folderPath)
}

func (s *searchTestKnowledgeService) RenameKnowledgeFolder(
	ctx context.Context, kbID string, from string, to string,
) (int64, error) {
	tid := types.MustTenantIDFromContext(ctx)
	return s.repo.RenameKnowledgeFolderPath(ctx, tid, kbID, from, to)
}

type recordingBodySearchSessionService struct {
	interfaces.SessionService
	lastKBIDs        []string
	lastKnowledgeIDs []string
	callCount        int
	chunksByKB       map[string][]*types.SearchResult
}

func (s *recordingBodySearchSessionService) SearchKnowledge(
	_ context.Context,
	knowledgeBaseIDs []string,
	knowledgeIDs []string,
	_ []types.TagScope,
	_ string,
	_ *types.KnowledgeSearchOptions,
) (*types.RetrievalResult, error) {
	s.callCount++
	s.lastKBIDs = append([]string(nil), knowledgeBaseIDs...)
	s.lastKnowledgeIDs = append([]string(nil), knowledgeIDs...)

	var out []*types.SearchResult
	for _, kbID := range knowledgeBaseIDs {
		out = append(out, s.chunksByKB[kbID]...)
	}
	for _, docID := range knowledgeIDs {
		for _, list := range s.chunksByKB {
			for _, hit := range list {
				if hit.KnowledgeID == docID {
					out = append(out, hit)
				}
			}
		}
	}
	return &types.RetrievalResult{Results: out}, nil
}

type searchIsolationEnv struct {
	engine     *gin.Engine
	db         *gorm.DB
	kgRepo     interfaces.KnowledgeRepository
	sessionSvc *recordingBodySearchSessionService
}

func newSearchIsolationEnv(t *testing.T) *searchIsolationEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.User{},
		&types.KnowledgeBase{},
		&types.SpaceMember{},
		&types.Knowledge{},
		&types.KnowledgeTag{},
		&types.KnowledgeTagRelation{},
	))

	users := []*types.User{
		{ID: "alice", Username: "Alice", Email: "alice@mivo.test", TenantID: 1, IsActive: true},
		{ID: "bob", Username: "Bob", Email: "bob@mivo.test", TenantID: 1, IsActive: true},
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

	// Seed three-tier Spaces
	spaces := []*types.KnowledgeBase{
		{ID: "space-public", Name: "Public Plaza", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypePublicPlaza, TenantID: 1, CreatorID: "alice"},
		{ID: "space-eng", Name: "Engineering", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypeDepartmentProject, TenantID: 1, CreatorID: "alice"},
		{ID: "space-finance", Name: "Finance Secret", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypeDepartmentProject, TenantID: 1, CreatorID: "bob"},
		{ID: "space-alice-vault", Name: "Alice Vault", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypePersonalVault, TenantID: 1, CreatorID: "alice"},
		{ID: "space-bob-vault", Name: "Bob Vault", Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypePersonalVault, TenantID: 1, CreatorID: "bob"},
	}
	for _, sp := range spaces {
		require.NoError(t, db.Create(sp).Error)
	}
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{SpaceID: "space-eng", UserID: "alice", Role: types.SpaceRoleSpaceAdmin}))
	require.NoError(t, spaceMemberRepo.Upsert(context.Background(), &types.SpaceMember{SpaceID: "space-finance", UserID: "bob", Role: types.SpaceRoleSpaceAdmin}))

	// Seed Documents across Spaces
	now := time.Now()
	docs := []*types.Knowledge{
		{ID: "doc-public-zp", TenantID: 1, KnowledgeBaseID: "space-public", CreatorID: "alice", Type: "file", Title: "招聘制度.pdf", FileName: "招聘制度.pdf", FileType: "pdf", FolderPath: "人事部/招聘", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-eng-zp", TenantID: 1, KnowledgeBaseID: "space-eng", CreatorID: "alice", Type: "file", Title: "招聘研发题库.docx", FileName: "招聘研发题库.docx", FileType: "docx", FolderPath: "研发/面试", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-alice-vault", TenantID: 1, KnowledgeBaseID: "space-alice-vault", CreatorID: "alice", Type: "file", Title: "招聘个人草稿.md", FileName: "招聘个人草稿.md", FileType: "md", FolderPath: "", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-finance-secret", TenantID: 1, KnowledgeBaseID: "space-finance", CreatorID: "bob", Type: "file", Title: "招聘薪资机密.pdf", FileName: "招聘薪资机密.pdf", FileType: "pdf", FolderPath: "财务/薪资", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-bob-private", TenantID: 1, KnowledgeBaseID: "space-bob-vault", CreatorID: "bob", Type: "file", Title: "招聘面试私密笔记.pdf", FileName: "招聘面试私密笔记.pdf", FileType: "pdf", FolderPath: "私密", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
	}
	for _, d := range docs {
		require.NoError(t, kgRepo.CreateKnowledge(context.Background(), d))
	}

	require.NoError(t, db.Create(&types.KnowledgeTag{
		ID: "tag-hr", SeqID: 1, TenantID: 1, KnowledgeBaseID: "space-public", Name: "制度规范", Color: "#0052d9",
	}).Error)
	require.NoError(t, kgRepo.SetKnowledgeTags(context.Background(), "doc-public-zp", []string{"tag-hr"}))

	kgSvc := &searchTestKnowledgeService{repo: kgRepo}
	sessionSvc := &recordingBodySearchSessionService{
		chunksByKB: map[string][]*types.SearchResult{
			"space-public":      {{ID: "c-pub", KnowledgeID: "doc-public-zp", KnowledgeBaseID: "space-public", Content: "公共招聘制度正文"}},
			"space-eng":         {{ID: "c-eng", KnowledgeID: "doc-eng-zp", KnowledgeBaseID: "space-eng", Content: "研发面试题正文"}},
			"space-alice-vault": {{ID: "c-av", KnowledgeID: "doc-alice-vault", KnowledgeBaseID: "space-alice-vault", Content: "Alice私密正文"}},
			"space-finance":     {{ID: "c-fin", KnowledgeID: "doc-finance-secret", KnowledgeBaseID: "space-finance", Content: "财务机密薪资正文"}},
			"space-bob-vault":   {{ID: "c-bv", KnowledgeID: "doc-bob-private", KnowledgeBaseID: "space-bob-vault", Content: "Bob私密笔记正文"}},
		},
	}

	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}

	kbHandler := handler.NewKnowledgeBaseHandler(cfg, kbSvc, kgSvc, nil, nil, spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, spaceSvc)
	kgHandler := handler.NewKnowledgeHandler(cfg, kgSvc, kbSvc, nil, nil, nil, nil, nil, spaceRBACNoopEnqueuer{}, nil, nil, spaceSvc)
	sessHandler := sessionhandler.NewHandler(
		sessionSvc, nil, nil, nil, cfg, kbSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc, kgSvc,
	)

	guards := newRBACGuards(cfg, kbHandler, nil, kgHandler, nil, nil, kbSvc, kgSvc, nil, nil, nil, spaceSvc)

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
	RegisterKnowledgeRoutes(v1, kgHandler, guards)
	RegisterKnowledgeBaseRoutes(v1, kbHandler, guards)
	RegisterChatRoutes(v1, sessHandler, guards)

	return &searchIsolationEnv{engine: r, db: db, kgRepo: kgRepo, sessionSvc: sessionSvc}
}

func (e *searchIsolationEnv) doJSON(t *testing.T, method, path, user string, body any) *httptest.ResponseRecorder {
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

func TestMivoSearch_FastMetadataSearchPinyinAndSpaceIsolation(t *testing.T) {
	env := newSearchIsolationEnv(t)

	// 1. Alice searches "zp" -> hits Public Plaza, Engineering, and Alice Vault; NEVER Finance Secret or Bob Vault
	rec := env.doJSON(t, http.MethodGet, "/api/v1/knowledge/fast-search?q=zp", "alice", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var resp struct {
		Success bool               `json:"success"`
		Data    []*types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.True(t, resp.Success)

	gotIDs := make([]string, 0, len(resp.Data))
	for _, d := range resp.Data {
		gotIDs = append(gotIDs, d.ID)
	}
	assert.ElementsMatch(t, []string{"doc-public-zp", "doc-eng-zp", "doc-alice-vault"}, gotIDs)
	assert.NotContains(t, gotIDs, "doc-finance-secret")
	assert.NotContains(t, gotIDs, "doc-bob-private")

	// Verify attached Tag returned on doc-public-zp
	for _, d := range resp.Data {
		if d.ID == "doc-public-zp" {
			require.Len(t, d.Tags, 1)
			assert.Equal(t, "制度规范", d.Tags[0].Name)
		}
	}

	// 2. Alice attempts to scope fast-search explicitly to Bob's Personal Vault or Finance Secret Space -> ZERO leak
	recDenied := env.doJSON(t, http.MethodGet, "/api/v1/knowledge/fast-search?q=zp&knowledge_base_ids=space-bob-vault,space-finance", "alice", nil)
	require.Equal(t, http.StatusOK, recDenied.Code)
	var deniedResp struct {
		Success bool               `json:"success"`
		Data    []*types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recDenied.Body.Bytes(), &deniedResp))
	assert.Empty(t, deniedResp.Data)

	// 3. Alice scopes to space-eng -> ONLY doc-eng-zp returned
	recScoped := env.doJSON(t, http.MethodGet, "/api/v1/knowledge/fast-search?q=zp&knowledge_base_ids=space-eng", "alice", nil)
	require.Equal(t, http.StatusOK, recScoped.Code)
	var scopedResp struct {
		Data []*types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recScoped.Body.Bytes(), &scopedResp))
	require.Len(t, scopedResp.Data, 1)
	assert.Equal(t, "doc-eng-zp", scopedResp.Data[0].ID)

	// 4. Bob searches "zp" -> gets Public Plaza, Finance Secret, Bob Vault; NEVER Engineering or Alice Vault
	recBob := env.doJSON(t, http.MethodGet, "/api/v1/knowledge/fast-search?q=zp", "bob", nil)
	require.Equal(t, http.StatusOK, recBob.Code)
	var bobResp struct {
		Data []*types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recBob.Body.Bytes(), &bobResp))
	bobIDs := make([]string, 0, len(bobResp.Data))
	for _, d := range bobResp.Data {
		bobIDs = append(bobIDs, d.ID)
	}
	assert.ElementsMatch(t, []string{"doc-public-zp", "doc-finance-secret", "doc-bob-private"}, bobIDs)
}

func TestMivoSearch_RenameAndFolderMoveRefreshPinyinViaHTTP(t *testing.T) {
	env := newSearchIsolationEnv(t)

	// Rename doc-eng-zp via PUT /api/v1/knowledge/:id
	recRename := env.doJSON(t, http.MethodPut, "/api/v1/knowledge/doc-eng-zp", "alice", map[string]any{
		"title": "安全审计白皮书",
	})
	require.Equal(t, http.StatusOK, recRename.Code, recRename.Body.String())

	// Fast search by new initials "aqsj" finds the renamed doc immediately
	recFind := env.doJSON(t, http.MethodGet, "/api/v1/knowledge/fast-search?q=aqsj", "alice", nil)
	require.Equal(t, http.StatusOK, recFind.Code)
	var findResp struct {
		Data []*types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recFind.Body.Bytes(), &findResp))
	require.Len(t, findResp.Data, 1)
	assert.Equal(t, "doc-eng-zp", findResp.Data[0].ID)

	// Move doc-eng-zp to a new Chinese folder via POST /api/v1/knowledge/folder
	recMove := env.doJSON(t, http.MethodPost, "/api/v1/knowledge/folder", "alice", map[string]any{
		"kb_id":         "space-eng",
		"knowledge_ids": []string{"doc-eng-zp"},
		"folder_path":   "合规律师/年度计划",
	})
	require.Equal(t, http.StatusOK, recMove.Code, recMove.Body.String())

	recFolder := env.doJSON(t, http.MethodGet, "/api/v1/knowledge/fast-search?q=hgls", "alice", nil)
	require.Equal(t, http.StatusOK, recFolder.Code)
	var folderResp struct {
		Data []*types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recFolder.Body.Bytes(), &folderResp))
	require.Len(t, folderResp.Data, 1)
	assert.Equal(t, "doc-eng-zp", folderResp.Data[0].ID)
}

func TestMivoSearch_CrossSpaceHybridBodySearchPreFiltersReadableSpaces(t *testing.T) {
	env := newSearchIsolationEnv(t)

	t.Run("strips unauthorized space IDs before invoking hybrid retrieval", func(t *testing.T) {
		env.sessionSvc.callCount = 0
		rec := env.doJSON(t, http.MethodPost, "/api/v1/knowledge-search", "alice", map[string]any{
			"query":              "招聘",
			"knowledge_base_ids": []string{"space-public", "space-finance", "space-bob-vault"},
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, 1, env.sessionSvc.callCount)
		assert.Equal(t, []string{"space-public"}, env.sessionSvc.lastKBIDs)

		var resp struct {
			Data []*types.SearchResult `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		require.Len(t, resp.Data, 1)
		assert.Equal(t, "c-pub", resp.Data[0].ID)
	})

	t.Run("requesting only unauthorized spaces returns empty results without querying retrieval", func(t *testing.T) {
		env.sessionSvc.callCount = 0
		rec := env.doJSON(t, http.MethodPost, "/api/v1/knowledge-search", "alice", map[string]any{
			"query":              "招聘",
			"knowledge_base_ids": []string{"space-finance", "space-bob-vault"},
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, 0, env.sessionSvc.callCount)

		var resp struct {
			Data []*types.SearchResult `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Empty(t, resp.Data)
	})

	t.Run("omitting knowledge_base_ids defaults strictly to authenticated member readable spaces", func(t *testing.T) {
		env.sessionSvc.callCount = 0
		rec := env.doJSON(t, http.MethodPost, "/api/v1/knowledge-search", "alice", map[string]any{
			"query": "招聘",
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, 1, env.sessionSvc.callCount)
		assert.ElementsMatch(t, []string{"space-public", "space-eng", "space-alice-vault"}, env.sessionSvc.lastKBIDs)
		assert.NotContains(t, env.sessionSvc.lastKBIDs, "space-finance")
		assert.NotContains(t, env.sessionSvc.lastKBIDs, "space-bob-vault")
	})

	t.Run("knowledge_ids belonging to unauthorized spaces are stripped before retrieval", func(t *testing.T) {
		env.sessionSvc.callCount = 0
		rec := env.doJSON(t, http.MethodPost, "/api/v1/knowledge-search", "alice", map[string]any{
			"query":         "招聘",
			"knowledge_ids": []string{"doc-bob-private", "doc-public-zp"},
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, 1, env.sessionSvc.callCount)
		assert.Equal(t, []string{"doc-public-zp"}, env.sessionSvc.lastKnowledgeIDs)
	})

	t.Run("per-KB hybrid-search rejects foreign personal vault in multi-KB params", func(t *testing.T) {
		rec := env.doJSON(t, http.MethodPost, "/api/v1/knowledge-bases/space-public/hybrid-search", "alice", map[string]any{
			"query_text":         "招聘",
			"knowledge_base_ids": []string{"space-public", "space-bob-vault"},
		})
		assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	})
}
