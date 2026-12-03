package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/mcpserver"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type memberMCPRouterKBService struct {
	interfaces.KnowledgeBaseService
	kbRepo interfaces.KnowledgeBaseRepository
	mu     sync.Mutex
	calls  []types.SearchParams
	rows   []*types.SearchResult
}

func (s *memberMCPRouterKBService) GetKnowledgeBaseByIDOnly(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, id)
	if err != nil {
		return nil, err
	}
	kb.IndexingStrategy.VectorEnabled = true
	kb.IndexingStrategy.KeywordEnabled = true
	return kb, nil
}

func (s *memberMCPRouterKBService) GetKnowledgeBasesByIDsOnly(ctx context.Context, ids []string) ([]*types.KnowledgeBase, error) {
	out := make([]*types.KnowledgeBase, 0, len(ids))
	for _, id := range ids {
		kb, err := s.GetKnowledgeBaseByIDOnly(ctx, id)
		if err != nil {
			continue
		}
		out = append(out, kb)
	}
	return out, nil
}

func (s *memberMCPRouterKBService) ResolveEmbeddingModelKeys(_ context.Context, kbs []*types.KnowledgeBase) map[string]string {
	keys := make(map[string]string, len(kbs))
	for _, kb := range kbs {
		if kb != nil {
			keys[kb.ID] = "bge-m3"
		}
	}
	return keys
}

func (s *memberMCPRouterKBService) GetQueryEmbedding(context.Context, string, string) ([]float32, error) {
	return []float32{0.5, 0.5}, nil
}

func (s *memberMCPRouterKBService) HybridSearch(_ context.Context, kbID string, params types.SearchParams) ([]*types.SearchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, params)
	var out []*types.SearchResult
	for _, row := range s.rows {
		inKB := row.KnowledgeBaseID == kbID
		if len(params.KnowledgeBaseIDs) > 0 {
			inKB = slices.Contains(params.KnowledgeBaseIDs, row.KnowledgeBaseID)
		}
		if inKB {
			out = append(out, row)
		}
	}
	return out, nil
}

func (s *memberMCPRouterKBService) resetCalls() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = nil
}

func (s *memberMCPRouterKBService) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

type memberMCPRouterKnowledgeService struct {
	interfaces.KnowledgeService
	kgRepo interfaces.KnowledgeRepository
}

func (s *memberMCPRouterKnowledgeService) GetKnowledgeByIDOnly(ctx context.Context, id string) (*types.Knowledge, error) {
	return s.kgRepo.GetKnowledgeByIDOnly(ctx, id)
}

func (s *memberMCPRouterKnowledgeService) ListPagedKnowledgeByKnowledgeBaseID(
	ctx context.Context, kbID string, page *types.Pagination, filter types.KnowledgeListFilter,
) (*types.PageResult, error) {
	tenantID := types.MustTenantIDFromContext(ctx)
	rows, total, err := s.kgRepo.ListPagedKnowledgeByKnowledgeBaseID(ctx, tenantID, kbID, page, filter)
	if err != nil {
		return nil, err
	}
	return &types.PageResult{
		Total:    total,
		Page:     page.Page,
		PageSize: page.PageSize,
		Data:     rows,
	}, nil
}

type memberMCPRouterChunkRepo struct {
	interfaces.ChunkRepository
	chunksByDoc map[string][]*types.Chunk
}

func (r *memberMCPRouterChunkRepo) ListPagedChunksByKnowledgeID(
	_ context.Context, _ uint64, knowledgeID string, page *types.Pagination, _ []types.ChunkType,
	_ []string, _ string, _ string, _ string, _ string, _ *bool,
) ([]*types.Chunk, int64, error) {
	rows := r.chunksByDoc[knowledgeID]
	start := min((page.Page-1)*page.PageSize, len(rows))
	end := min(start+page.PageSize, len(rows))
	return rows[start:end], int64(len(rows)), nil
}

func (r *memberMCPRouterChunkRepo) ListChunksByParentIDs(context.Context, uint64, []string) ([]*types.Chunk, error) {
	return nil, nil
}

type memberMCPRouterChunkService struct {
	interfaces.ChunkService
	repo *memberMCPRouterChunkRepo
}

func (s *memberMCPRouterChunkService) GetRepository() interfaces.ChunkRepository { return s.repo }

type memberMCPRouterUserService struct {
	interfaces.UserService
	users  map[string]*types.User
	tokens map[string]string
}

func (s *memberMCPRouterUserService) ValidateToken(_ context.Context, token string) (*types.User, uint64, error) {
	uid, ok := s.tokens[token]
	if !ok {
		return nil, 0, errors.New("invalid token")
	}
	u := s.users[uid]
	return u, u.TenantID, nil
}

func (s *memberMCPRouterUserService) GetUserByID(_ context.Context, id string) (*types.User, error) {
	u, ok := s.users[id]
	if !ok {
		return nil, errors.New("user not found")
	}
	return u, nil
}

type memberMCPRouterTenantMemberService struct {
	interfaces.TenantMemberService
	members map[string]*types.TenantMember
	byUser  map[string][]*types.TenantMember
}

func (s *memberMCPRouterTenantMemberService) GetMembership(_ context.Context, userID string, tenantID uint64) (*types.TenantMember, error) {
	if list, ok := s.byUser[userID]; ok {
		for _, m := range list {
			if m != nil && m.TenantID == tenantID {
				return m, nil
			}
		}
		return nil, errors.New("not a member")
	}
	m, ok := s.members[userID]
	if !ok || m.TenantID != tenantID {
		return nil, errors.New("not a member")
	}
	return m, nil
}

func (s *memberMCPRouterTenantMemberService) ListByUser(_ context.Context, userID string) ([]*types.TenantMember, error) {
	if list, ok := s.byUser[userID]; ok {
		return list, nil
	}
	if m, ok := s.members[userID]; ok && m != nil {
		return []*types.TenantMember{m}, nil
	}
	return []*types.TenantMember{}, nil
}

func (s *memberMCPRouterTenantMemberService) HasAnyMembers(_ context.Context, tenantID uint64) (bool, error) {
	for _, list := range s.byUser {
		for _, m := range list {
			if m != nil && m.TenantID == tenantID {
				return true, nil
			}
		}
	}
	for _, m := range s.members {
		if m.TenantID == tenantID {
			return true, nil
		}
	}
	return false, nil
}

type memberMCPRouterTestEnv struct {
	engine          *gin.Engine
	db              *gorm.DB
	memberAPIKeySvc interfaces.MemberAPIKeyService
	kbSearchSvc     *memberMCPRouterKBService
}

func newMemberMCPRouterTestEnv(t *testing.T) *memberMCPRouterTestEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	t.Setenv("LOCAL_STORAGE_BASE_DIR", t.TempDir())

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.Tenant{},
		&types.TenantMember{},
		&types.User{},
		&types.KnowledgeBase{},
		&types.SpaceMember{},
		&types.Knowledge{},
		&types.MemberAPIKey{},
	))
	require.NoError(t, db.Create(&types.Tenant{ID: 1, Name: "Mivo Corp", Status: "active"}).Error)

	users := map[string]*types.User{
		"alice": {ID: "alice", Username: "Alice", Email: "alice@mivo.test", TenantID: 1, IsActive: true},
		"bob":   {ID: "bob", Username: "Bob", Email: "bob@mivo.test", TenantID: 1, IsActive: true},
		"carol": {ID: "carol", Username: "Carol", Email: "carol@mivo.test", TenantID: 1, IsActive: true},
	}
	for _, u := range users {
		require.NoError(t, db.Create(u).Error)
	}

	now := time.Now().UTC()
	spaces := []*types.KnowledgeBase{
		{
			ID: "space-public", Name: "Public Plaza", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypePublicPlaza, ExternalAPIEnabled: true,
			TenantID: 1, CreatorID: "alice",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
			CreatedAt:        now, UpdatedAt: now,
		},
		{
			ID: "space-eng-exposed", Name: "Engineering Exposed", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: true,
			TenantID: 1, CreatorID: "alice",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
			CreatedAt:        now, UpdatedAt: now,
		},
		{
			ID: "space-eng-private", Name: "Engineering Private", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: false,
			TenantID: 1, CreatorID: "alice",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
			CreatedAt:        now, UpdatedAt: now,
		},
		{
			ID: "space-alice-vault", Name: "Alice Personal Vault", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypePersonalVault, ExternalAPIEnabled: false,
			TenantID: 1, CreatorID: "alice",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
			CreatedAt:        now, UpdatedAt: now,
		},
		{
			ID: "space-bob-vault", Name: "Bob Personal Vault", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypePersonalVault, ExternalAPIEnabled: false,
			TenantID: 1, CreatorID: "bob",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
			CreatedAt:        now, UpdatedAt: now,
		},
	}
	for _, sp := range spaces {
		require.NoError(t, db.Create(sp).Error)
	}

	spaceMemberRepo := apprepo.NewSpaceMemberRepository(db)
	for _, sm := range []*types.SpaceMember{
		{SpaceID: "space-public", UserID: "alice", Role: types.SpaceRoleSpaceAdmin},
		{SpaceID: "space-public", UserID: "bob", Role: types.SpaceRoleContributor},
		{SpaceID: "space-public", UserID: "carol", Role: types.SpaceRoleContributor},
		{SpaceID: "space-eng-exposed", UserID: "alice", Role: types.SpaceRoleSpaceAdmin},
		{SpaceID: "space-eng-exposed", UserID: "bob", Role: types.SpaceRoleViewer},
		{SpaceID: "space-eng-private", UserID: "alice", Role: types.SpaceRoleSpaceAdmin},
		{SpaceID: "space-alice-vault", UserID: "alice", Role: types.SpaceRoleSpaceAdmin},
		{SpaceID: "space-bob-vault", UserID: "bob", Role: types.SpaceRoleSpaceAdmin},
	} {
		require.NoError(t, spaceMemberRepo.Upsert(context.Background(), sm))
	}

	docs := []*types.Knowledge{
		{ID: "doc-public", TenantID: 1, KnowledgeBaseID: "space-public", Title: "Onboarding Guide", FileName: "onboarding.pdf", FileType: "pdf", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-eng-exposed", TenantID: 1, KnowledgeBaseID: "space-eng-exposed", Title: "GPU Architecture", FileName: "gpu-arch.pdf", FileType: "pdf", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-eng-private", TenantID: 1, KnowledgeBaseID: "space-eng-private", Title: "Unexposed Specs", FileName: "unexposed.pdf", FileType: "pdf", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-alice-vault", TenantID: 1, KnowledgeBaseID: "space-alice-vault", Title: "Alice Vault Secret", FileName: "secret.md", FileType: "md", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-bob-vault", TenantID: 1, KnowledgeBaseID: "space-bob-vault", Title: "Bob Vault Secret", FileName: "bob.md", FileType: "md", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now},
	}
	for _, doc := range docs {
		require.NoError(t, db.Create(doc).Error)
	}

	kbRepo := apprepo.NewKnowledgeBaseRepository(db)
	kgRepo := apprepo.NewKnowledgeRepository(db)
	userRepo := apprepo.NewUserRepository(db)
	memberKeyRepo := apprepo.NewMemberAPIKeyRepository(db)
	tenantMemberRepo := apprepo.NewTenantMemberRepository(db)
	tenantRepo := apprepo.NewTenantRepository(db)

	spaceSvc := service.NewSpaceMemberService(spaceMemberRepo, kbRepo, userRepo, nil)
	memberKeySvc := service.NewMemberAPIKeyService(memberKeyRepo, kbRepo, spaceSvc, tenantMemberRepo, tenantRepo)
	realKBSvc := service.NewKnowledgeBaseService(
		kbRepo, kgRepo, nil, nil, nil, nil, nil, nil, tenantRepo, nil, nil, nil,
		spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)
	if aware, ok := realKBSvc.(interface {
		SetMemberAPIKeyService(interfaces.MemberAPIKeyService)
	}); ok {
		aware.SetMemberAPIKeyService(memberKeySvc)
	}

	kbSearchSvc := &memberMCPRouterKBService{
		KnowledgeBaseService: realKBSvc,
		kbRepo:               kbRepo,
		rows: []*types.SearchResult{
			{
				ID: "chunk-eng-1", KnowledgeID: "doc-eng-exposed", KnowledgeBaseID: "space-eng-exposed",
				KnowledgeTitle: "GPU Architecture", KnowledgeFilename: "gpu-arch.pdf",
				Content: "MIVO_GPU_CAP: RTX 5060 runs BAAI/bge-m3 at 1024 dimensions.",
				Score:   0.95, ChunkType: string(types.ChunkTypeText),
				SourceLocators: types.SourceLocators{
					{Type: types.SourceLocatorPDF, Page: 4, Quote: "RTX 5060 runs BAAI/bge-m3 at 1024 dimensions"},
				},
			},
			{
				ID: "chunk-pub-1", KnowledgeID: "doc-public", KnowledgeBaseID: "space-public",
				KnowledgeTitle: "Onboarding Guide", KnowledgeFilename: "onboarding.pdf",
				Content: "Welcome to Mivo! BAAI/bge-m3 powers semantic retrieval.",
				Score:   0.85, ChunkType: string(types.ChunkTypeText),
				SourceLocators: types.SourceLocators{
					{Type: types.SourceLocatorPDF, Page: 1, Quote: "BAAI/bge-m3 powers semantic retrieval"},
				},
			},
			{
				ID: "chunk-priv-1", KnowledgeID: "doc-eng-private", KnowledgeBaseID: "space-eng-private",
				KnowledgeTitle: "Unexposed Specs", KnowledgeFilename: "unexposed.pdf",
				Content: "PRIVATE_UNEXPOSED BAAI/bge-m3 internal benchmark",
				Score:   0.99, ChunkType: string(types.ChunkTypeText),
			},
			{
				ID: "chunk-vault-1", KnowledgeID: "doc-alice-vault", KnowledgeBaseID: "space-alice-vault",
				KnowledgeTitle: "Alice Vault Secret", KnowledgeFilename: "secret.md",
				Content: "ALICE_VAULT_SECRET BAAI/bge-m3 private notes",
				Score:   0.99, ChunkType: string(types.ChunkTypeText),
			},
		},
	}

	chunkRepo := &memberMCPRouterChunkRepo{
		chunksByDoc: map[string][]*types.Chunk{
			"doc-eng-exposed": {
				{ID: "chunk-eng-1", TenantID: 1, KnowledgeID: "doc-eng-exposed", KnowledgeBaseID: "space-eng-exposed", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true, Content: "MIVO_GPU_CAP: RTX 5060 runs BAAI/bge-m3 at 1024 dimensions."},
			},
			"doc-public": {
				{ID: "chunk-pub-1", TenantID: 1, KnowledgeID: "doc-public", KnowledgeBaseID: "space-public", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true, Content: "Welcome to Mivo!"},
			},
			"doc-alice-vault": {
				{ID: "chunk-vault-1", TenantID: 1, KnowledgeID: "doc-alice-vault", KnowledgeBaseID: "space-alice-vault", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true, Content: "ALICE_VAULT_SECRET"},
			},
		},
	}

	enabled := true
	cfg := &config.Config{
		Tenant:       &config.TenantConfig{EnableRBAC: &enabled},
		Conversation: &config.ConversationConfig{EmbeddingTopK: 10, VectorThreshold: 0.5, KeywordThreshold: 0.5},
	}

	mcpSrv := mcpserver.NewServer(
		kbSearchSvc,
		&memberMCPRouterKnowledgeService{kgRepo: kgRepo},
		&memberMCPRouterChunkService{repo: chunkRepo},
		nil, nil, nil, nil, nil, &protocolTenantService{}, nil, nil, cfg, nil, nil, nil, nil,
	)

	userSvc := &memberMCPRouterUserService{
		users:  users,
		tokens: map[string]string{"jwt-alice": "alice", "jwt-bob": "bob", "jwt-carol": "carol"},
	}
	tenantMemberSvc := &memberMCPRouterTenantMemberService{
		members: map[string]*types.TenantMember{
			"alice": {TenantID: 1, UserID: "alice", Role: types.TenantRoleAdmin, Status: types.TenantMemberStatusActive},
			"bob":   {TenantID: 1, UserID: "bob", Role: types.TenantRoleContributor, Status: types.TenantMemberStatusActive},
			"carol": {TenantID: 1, UserID: "carol", Role: types.TenantRoleViewer, Status: types.TenantMemberStatusActive},
		},
	}

	kbHandler := handler.NewKnowledgeBaseHandler(cfg, realKBSvc, nil, nil, nil, spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, spaceSvc)
	spaceMemberHandler := handler.NewSpaceMemberHandler(spaceSvc)
	memberAPIKeyHandler := handler.NewMemberAPIKeyHandler(memberKeySvc, tenantRepo)

	r := NewRouter(RouterParams{
		Config:              cfg,
		SystemHandler:       &handler.SystemHandler{},
		UserService:         userSvc,
		TenantService:       &protocolTenantService{},
		TenantMemberService: tenantMemberSvc,
		KBService:           realKBSvc,
		KBHandler:           kbHandler,
		SpaceMemberService:  spaceSvc,
		SpaceMemberHandler:  spaceMemberHandler,
		MemberAPIKeyService: memberKeySvc,
		MemberAPIKeyHandler: memberAPIKeyHandler,
		MCPServer:           mcpSrv,
		// Deliberately nil MCPEndpointService: Member /mcp MUST work without per-workspace static mcp_endpoints!
		MCPEndpointService: nil,
	})

	return &memberMCPRouterTestEnv{
		engine:          r,
		db:              db,
		memberAPIKeySvc: memberKeySvc,
		kbSearchSvc:     kbSearchSvc,
	}
}

func (e *memberMCPRouterTestEnv) doREST(t *testing.T, method, path, bearer string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(body))
	}
	req := httptest.NewRequest(method, path, &buf)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func (e *memberMCPRouterTestEnv) doMCP(t *testing.T, bearer, protocolVersion, method string, params map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	if protocolVersion == "2026-07-28" {
		if _, exists := params["_meta"]; !exists {
			params["_meta"] = map[string]any{
				"io.modelcontextprotocol/protocolVersion":    protocolVersion,
				"io.modelcontextprotocol/clientCapabilities": map[string]any{},
			}
		}
	}
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if protocolVersion != "" {
		req.Header.Set("MCP-Protocol-Version", protocolVersion)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if protocolVersion == "2026-07-28" {
		req.Header.Set("Mcp-Method", method)
		if name, ok := params["name"].(string); ok {
			req.Header.Set("Mcp-Name", name)
		}
	}
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func decodeMCPResponse(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	require.Contains(t, []int{http.StatusOK, http.StatusBadRequest}, w.Code, w.Body.String())
	raw := w.Body.String()
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "data:") {
			raw = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			break
		}
	}
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &out), "raw=%q", raw)
	return out
}

func TestMivoMemberMCP_RouteMountCORSAndAuthLifecycle(t *testing.T) {
	env := newMemberMCPRouterTestEnv(t)

	// 1. Unified /mcp routes are mounted on POST, GET, DELETE without static mcp_endpoints.
	routes := map[string]bool{}
	for _, rt := range env.engine.Routes() {
		routes[rt.Method+" "+rt.Path] = true
	}
	for _, m := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		assert.True(t, routes[m+" /mcp"], "expected %s /mcp to be registered", m)
	}

	// 2. CORS preflight on /mcp allows MCP headers and Authorization.
	preReq := httptest.NewRequest(http.MethodOptions, "/mcp", nil)
	preReq.Header.Set("Origin", "https://antigravity.local")
	preReq.Header.Set("Access-Control-Request-Method", "POST")
	preReq.Header.Set("Access-Control-Request-Headers", "authorization,content-type,mcp-protocol-version")
	preRec := httptest.NewRecorder()
	env.engine.ServeHTTP(preRec, preReq)
	assert.Equal(t, http.StatusNoContent, preRec.Code)

	// 3. Missing, invalid, or JWT bearer tokens are rejected with 401 Unauthorized.
	for _, badToken := range []string{"", "mvk_does_not_exist", "jwt-alice", "sk-tenant-key"} {
		rec := env.doMCP(t, badToken, "2025-11-25", "tools/list", map[string]any{})
		assert.Equal(t, http.StatusUnauthorized, rec.Code, "token %q must be rejected with 401", badToken)
	}

	// 4. Member issues a personal API Key via REST and immediately connects over /mcp (both protocol versions).
	createRec := env.doREST(t, http.MethodPost, "/api/v1/me/api-keys", "jwt-carol", map[string]any{"name": "Carol Codex"})
	require.Equal(t, http.StatusCreated, createRec.Code, createRec.Body.String())
	var created struct {
		Data struct {
			ID    uint64 `json:"id"`
			Token string `json:"token"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &created))
	require.NotEmpty(t, created.Data.Token)

	for _, version := range []string{"2025-11-25", "2026-07-28"} {
		t.Run("protocol-"+version, func(t *testing.T) {
			if version == "2026-07-28" {
				disc := decodeMCPResponse(t, env.doMCP(t, created.Data.Token, version, "server/discover", map[string]any{}))
				require.NotNil(t, disc["result"])
			} else {
				initResp := decodeMCPResponse(t, env.doMCP(t, created.Data.Token, version, "initialize", map[string]any{
					"protocolVersion": version,
					"capabilities":    map[string]any{},
					"clientInfo":      map[string]any{"name": "codex", "version": "1.0"},
				}))
				require.Nil(t, initResp["error"])
				require.Equal(t, "mivo", initResp["result"].(map[string]any)["serverInfo"].(map[string]any)["name"])
			}

			listed := decodeMCPResponse(t, env.doMCP(t, created.Data.Token, version, "tools/list", map[string]any{}))
			require.Nil(t, listed["error"])
			rawTools := listed["result"].(map[string]any)["tools"].([]any)
			names := make([]string, 0, len(rawTools))
			for _, item := range rawTools {
				names = append(names, item.(map[string]any)["name"].(string))
			}
			sort.Strings(names)
			require.Equal(t, []string{
				types.MCPEndpointToolGrepChunks,
				types.MCPEndpointToolListDocuments,
				types.MCPEndpointToolListSpaces,
				types.MCPEndpointToolReadDocument,
				types.MCPEndpointToolSearchKnowledge,
			}, names)

			// Hidden Chat, Wiki, and write/delete tools are strictly rejected.
			for _, hidden := range []string{
				types.MCPEndpointToolAsk,
				types.MCPEndpointToolWikiSearch,
				types.MCPEndpointToolWikiReadPage,
				types.MCPEndpointToolWikiIndex,
				types.MCPEndpointToolAddDocument,
				types.MCPEndpointToolUpdateDocument,
				types.MCPEndpointToolDeleteDocument,
			} {
				hiddenResp := decodeMCPResponse(t, env.doMCP(t, created.Data.Token, version, "tools/call", map[string]any{
					"name":      hidden,
					"arguments": map[string]any{"query": "test", "knowledge_id": "doc-public"},
				}))
				require.NotNil(t, hiddenResp["error"], "hidden tool %s must be rejected", hidden)
				require.Nil(t, hiddenResp["result"])
			}
		})
	}

	// 5. Revoking the Member API Key immediately yields 401 on /mcp.
	revRec := env.doREST(t, http.MethodDelete, "/api/v1/me/api-keys/"+jsonNumber(created.Data.ID), "jwt-carol", nil)
	require.Equal(t, http.StatusOK, revRec.Code, revRec.Body.String())
	assert.Equal(t, http.StatusUnauthorized, env.doMCP(t, created.Data.Token, "2025-11-25", "tools/list", map[string]any{}).Code)

	// 6. Expired Member API Key yields 401 on /mcp.
	expCreate, err := env.memberAPIKeySvc.CreateMemberAPIKey(context.Background(), interfaces.MemberAPIKeyCreateRequest{
		TenantID: 1, UserID: "carol", Name: "Expired Key",
	})
	require.NoError(t, err)
	past := time.Now().UTC().Add(-time.Minute)
	require.NoError(t, env.db.Model(&types.MemberAPIKey{}).Where("id = ?", expCreate.APIKey.ID).Update("expires_at", &past).Error)
	assert.Equal(t, http.StatusUnauthorized, env.doMCP(t, expCreate.Token, "2025-11-25", "tools/list", map[string]any{}).Code)
}

func TestMivoMemberMCP_StrictSpaceIsolationPersonalVaultExclusionAndImmediateToggle(t *testing.T) {
	env := newMemberMCPRouterTestEnv(t)

	aliceCreated, err := env.memberAPIKeySvc.CreateMemberAPIKey(context.Background(), interfaces.MemberAPIKeyCreateRequest{
		TenantID: 1, UserID: "alice", Name: "Alice WorkBuddy",
	})
	require.NoError(t, err)
	aliceKey := aliceCreated.Token

	carolCreated, err := env.memberAPIKeySvc.CreateMemberAPIKey(context.Background(), interfaces.MemberAPIKeyCreateRequest{
		TenantID: 1, UserID: "carol", Name: "Carol DeepSeek",
	})
	require.NoError(t, err)
	carolKey := carolCreated.Token

	// 1. Alice sees ONLY space-public and space-eng-exposed (NOT unexposed space-eng-private, NOT Alice/Bob Personal Vaults).
	aliceList := decodeMCPResponse(t, env.doMCP(t, aliceKey, "2025-11-25", "tools/call", map[string]any{
		"name": types.MCPEndpointToolListSpaces, "arguments": map[string]any{},
	}))
	aliceSpaces := aliceList["result"].(map[string]any)["structuredContent"].(map[string]any)["spaces"].([]any)
	aliceIDs := make([]string, 0, len(aliceSpaces))
	for _, s := range aliceSpaces {
		aliceIDs = append(aliceIDs, s.(map[string]any)["id"].(string))
	}
	assert.ElementsMatch(t, []string{"space-public", "space-eng-exposed"}, aliceIDs)

	// 2. Alice hybrid search returns page_no / anchor / excerpt / source_locators ONLY from exposed authorized Spaces.
	env.kbSearchSvc.resetCalls()
	aliceSearch := decodeMCPResponse(t, env.doMCP(t, aliceKey, "2025-11-25", "tools/call", map[string]any{
		"name":      types.MCPEndpointToolSearchKnowledge,
		"arguments": map[string]any{"query": "BAAI/bge-m3", "mode": "hybrid"},
	}))
	searchSC := aliceSearch["result"].(map[string]any)["structuredContent"].(map[string]any)
	rows := searchSC["results"].([]any)
	require.Len(t, rows, 2)
	top := rows[0].(map[string]any)
	assert.Equal(t, "doc-eng-exposed", top["document_id"])
	assert.Equal(t, "space-eng-exposed", top["space_id"])
	assert.EqualValues(t, 4, top["page_no"])
	assert.NotEmpty(t, top["excerpt"])
	assert.NotEmpty(t, top["source_locators"])
	anchor := top["anchor"].(map[string]any)
	assert.EqualValues(t, 4, anchor["page_no"])

	// 3. Alice cannot query her own Personal Vault, Bob's Personal Vault, or unexposed Space.
	env.kbSearchSvc.resetCalls()
	for _, forbidden := range []string{"space-alice-vault", "space-bob-vault", "space-eng-private"} {
		res := decodeMCPResponse(t, env.doMCP(t, aliceKey, "2025-11-25", "tools/call", map[string]any{
			"name":      types.MCPEndpointToolSearchKnowledge,
			"arguments": map[string]any{"query": "BAAI/bge-m3", "space_ids": []string{forbidden}},
		}))
		assert.Equal(t, true, res["result"].(map[string]any)["isError"], "space %s must be denied", forbidden)
	}
	assert.Zero(t, env.kbSearchSvc.callCount(), "denied Spaces must never invoke HybridSearch")

	vaultRead := decodeMCPResponse(t, env.doMCP(t, aliceKey, "2025-11-25", "tools/call", map[string]any{
		"name":      types.MCPEndpointToolReadDocument,
		"arguments": map[string]any{"document_id": "doc-alice-vault"},
	}))
	assert.Equal(t, true, vaultRead["result"].(map[string]any)["isError"])

	// 4. Carol (not a member of space-eng-exposed) sees ONLY space-public and is denied space-eng-exposed.
	carolList := decodeMCPResponse(t, env.doMCP(t, carolKey, "2025-11-25", "tools/call", map[string]any{
		"name": types.MCPEndpointToolListSpaces, "arguments": map[string]any{},
	}))
	carolSpaces := carolList["result"].(map[string]any)["structuredContent"].(map[string]any)["spaces"].([]any)
	require.Len(t, carolSpaces, 1)
	assert.Equal(t, "space-public", carolSpaces[0].(map[string]any)["id"])

	carolDenied := decodeMCPResponse(t, env.doMCP(t, carolKey, "2025-11-25", "tools/call", map[string]any{
		"name":      types.MCPEndpointToolReadDocument,
		"arguments": map[string]any{"document_id": "doc-eng-exposed"},
	}))
	assert.Equal(t, true, carolDenied["result"].(map[string]any)["isError"])

	// 5. Adding Carol to space-eng-exposed immediately grants her existing key MCP access; removing her revokes it.
	addRec := env.doREST(t, http.MethodPost, "/api/v1/knowledge-bases/space-eng-exposed/members", "jwt-alice", map[string]any{
		"user_id": "carol", "role": "viewer",
	})
	require.Equal(t, http.StatusOK, addRec.Code, addRec.Body.String())

	carolAllowed := decodeMCPResponse(t, env.doMCP(t, carolKey, "2025-11-25", "tools/call", map[string]any{
		"name":      types.MCPEndpointToolReadDocument,
		"arguments": map[string]any{"document_id": "doc-eng-exposed"},
	}))
	assert.NotEqual(t, true, carolAllowed["result"].(map[string]any)["isError"])

	rmRec := env.doREST(t, http.MethodDelete, "/api/v1/knowledge-bases/space-eng-exposed/members/carol", "jwt-alice", nil)
	require.Equal(t, http.StatusOK, rmRec.Code, rmRec.Body.String())

	carolRevoked := decodeMCPResponse(t, env.doMCP(t, carolKey, "2025-11-25", "tools/call", map[string]any{
		"name":      types.MCPEndpointToolReadDocument,
		"arguments": map[string]any{"document_id": "doc-eng-exposed"},
	}))
	assert.Equal(t, true, carolRevoked["result"].(map[string]any)["isError"])

	// 6. Flipping External API Exposure OFF on ALL Spaces immediately makes intersection empty (0 Spaces, 0 hits).
	require.Equal(t, http.StatusOK, env.doREST(t, http.MethodPatch, "/api/v1/knowledge-bases/space-eng-exposed", "jwt-alice", map[string]any{"external_api_enabled": false}).Code)
	require.Equal(t, http.StatusOK, env.doREST(t, http.MethodPatch, "/api/v1/knowledge-bases/space-public", "jwt-alice", map[string]any{"external_api_enabled": false}).Code)

	aliceEmptyList := decodeMCPResponse(t, env.doMCP(t, aliceKey, "2025-11-25", "tools/call", map[string]any{
		"name": types.MCPEndpointToolListSpaces, "arguments": map[string]any{},
	}))
	assert.EqualValues(t, 0, aliceEmptyList["result"].(map[string]any)["structuredContent"].(map[string]any)["total"])

	env.kbSearchSvc.resetCalls()
	aliceEmptySearch := decodeMCPResponse(t, env.doMCP(t, aliceKey, "2025-11-25", "tools/call", map[string]any{
		"name": types.MCPEndpointToolSearchKnowledge, "arguments": map[string]any{"query": "BAAI/bge-m3"},
	}))
	assert.EqualValues(t, 0, aliceEmptySearch["result"].(map[string]any)["structuredContent"].(map[string]any)["count"])
	assert.Zero(t, env.kbSearchSvc.callCount(), "empty exposed intersection must NEVER fall back to searching tenant Spaces")
}

func TestMivoMemberMCP_CrossWorkspaceKeyAccessAndPreviewEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("LOCAL_STORAGE_BASE_DIR", t.TempDir())

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.Tenant{},
		&types.TenantMember{},
		&types.User{},
		&types.KnowledgeBase{},
		&types.SpaceMember{},
		&types.Knowledge{},
		&types.MemberAPIKey{},
	))

	const personalTenant uint64 = 10002
	const teamTenant uint64 = 10000
	const disabledTenant uint64 = 10003

	for _, tenant := range []*types.Tenant{
		{ID: personalTenant, Name: "Dave Personal Workspace", Status: "active"},
		{ID: teamTenant, Name: "Acme Team Workspace", Status: "active"},
		{ID: disabledTenant, Name: "Archived Workspace", Status: "disabled"},
	} {
		require.NoError(t, db.Create(tenant).Error)
	}

	dave := &types.User{ID: "dave", Username: "Dave", Email: "dave@mivo.test", TenantID: personalTenant, IsActive: true}
	owner := &types.User{ID: "owner", Username: "Owner", Email: "owner@mivo.test", TenantID: teamTenant, IsActive: true}
	for _, u := range []*types.User{dave, owner} {
		require.NoError(t, db.Create(u).Error)
	}

	tenantMemberRepo := apprepo.NewTenantMemberRepository(db)
	for _, tm := range []*types.TenantMember{
		{TenantID: personalTenant, UserID: "dave", Role: types.TenantRoleOwner, Status: types.TenantMemberStatusActive},
		{TenantID: teamTenant, UserID: "dave", Role: types.TenantRoleContributor, Status: types.TenantMemberStatusActive},
		{TenantID: disabledTenant, UserID: "dave", Role: types.TenantRoleViewer, Status: types.TenantMemberStatusActive},
		{TenantID: teamTenant, UserID: "owner", Role: types.TenantRoleOwner, Status: types.TenantMemberStatusActive},
	} {
		require.NoError(t, tenantMemberRepo.Create(context.Background(), tm))
	}

	now := time.Now().UTC()
	spaces := []*types.KnowledgeBase{
		// Dave's personal workspace has only an unexposed Personal Vault.
		{
			ID: "dave-vault", Name: "Dave Vault", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypePersonalVault, ExternalAPIEnabled: false,
			TenantID: personalTenant, CreatorID: "dave",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
			CreatedAt:        now, UpdatedAt: now,
		},
		// Team workspace has exposed Public Plaza, exposed joined Dept Space, unexposed Dept Space, and non-member Dept Space.
		{
			ID: "team-plaza", Name: "Acme Public Plaza", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypePublicPlaza, ExternalAPIEnabled: true,
			TenantID: teamTenant, CreatorID: "owner",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
			CreatedAt:        now, UpdatedAt: now,
		},
		{
			ID: "team-eng", Name: "Acme Engineering", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: true,
			TenantID: teamTenant, CreatorID: "owner",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
			CreatedAt:        now, UpdatedAt: now,
		},
		{
			ID: "team-eng-unexposed", Name: "Acme Drafts", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: false,
			TenantID: teamTenant, CreatorID: "owner",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
			CreatedAt:        now, UpdatedAt: now,
		},
		{
			ID: "team-hr-nonmember", Name: "Acme HR", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: true,
			TenantID: teamTenant, CreatorID: "owner",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
			CreatedAt:        now, UpdatedAt: now,
		},
		// Disabled workspace Space must never appear.
		{
			ID: "disabled-plaza", Name: "Disabled Plaza", Type: types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypePublicPlaza, ExternalAPIEnabled: true,
			TenantID: disabledTenant, CreatorID: "owner",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
			CreatedAt:        now, UpdatedAt: now,
		},
	}
	for _, sp := range spaces {
		require.NoError(t, db.Create(sp).Error)
	}

	spaceMemberRepo := apprepo.NewSpaceMemberRepository(db)
	for _, sm := range []*types.SpaceMember{
		{SpaceID: "team-eng", UserID: "dave", Role: types.SpaceRoleViewer},
		{SpaceID: "team-eng-unexposed", UserID: "dave", Role: types.SpaceRoleViewer},
		{SpaceID: "team-hr-nonmember", UserID: "owner", Role: types.SpaceRoleSpaceAdmin},
	} {
		require.NoError(t, spaceMemberRepo.Upsert(context.Background(), sm))
	}

	docs := []*types.Knowledge{
		{ID: "doc-team-plaza", TenantID: teamTenant, KnowledgeBaseID: "team-plaza", Title: "Acme Guide", FileName: "guide.pdf", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-team-eng", TenantID: teamTenant, KnowledgeBaseID: "team-eng", Title: "Service Mesh", FileName: "mesh.pdf", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now},
		{ID: "doc-team-hr", TenantID: teamTenant, KnowledgeBaseID: "team-hr-nonmember", Title: "Salaries", FileName: "salaries.pdf", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now},
	}
	for _, d := range docs {
		require.NoError(t, db.Create(d).Error)
	}

	kbRepo := apprepo.NewKnowledgeBaseRepository(db)
	kgRepo := apprepo.NewKnowledgeRepository(db)
	userRepo := apprepo.NewUserRepository(db)
	memberKeyRepo := apprepo.NewMemberAPIKeyRepository(db)
	tenantRepo := apprepo.NewTenantRepository(db)

	spaceSvc := service.NewSpaceMemberService(spaceMemberRepo, kbRepo, userRepo, nil)
	memberKeySvc := service.NewMemberAPIKeyService(memberKeyRepo, kbRepo, spaceSvc, tenantMemberRepo, tenantRepo)
	realKBSvc := service.NewKnowledgeBaseService(
		kbRepo, kgRepo, nil, nil, nil, nil, nil, nil, tenantRepo, nil, nil, nil,
		spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)
	if aware, ok := realKBSvc.(interface {
		SetMemberAPIKeyService(interfaces.MemberAPIKeyService)
	}); ok {
		aware.SetMemberAPIKeyService(memberKeySvc)
	}

	kbSearchSvc := &memberMCPRouterKBService{
		KnowledgeBaseService: realKBSvc,
		kbRepo:               kbRepo,
		rows: []*types.SearchResult{
			{ID: "c-plaza", KnowledgeID: "doc-team-plaza", KnowledgeBaseID: "team-plaza", KnowledgeTitle: "Acme Guide", Content: "ACME_CROSS_WS plaza onboarding", Score: 0.9, ChunkType: string(types.ChunkTypeText)},
			{ID: "c-eng", KnowledgeID: "doc-team-eng", KnowledgeBaseID: "team-eng", KnowledgeTitle: "Service Mesh", Content: "ACME_CROSS_WS service mesh", Score: 0.95, ChunkType: string(types.ChunkTypeText)},
			{ID: "c-hr", KnowledgeID: "doc-team-hr", KnowledgeBaseID: "team-hr-nonmember", KnowledgeTitle: "Salaries", Content: "ACME_CROSS_WS salaries secret", Score: 0.99, ChunkType: string(types.ChunkTypeText)},
		},
	}
	chunkRepo := &memberMCPRouterChunkRepo{
		chunksByDoc: map[string][]*types.Chunk{
			"doc-team-eng": {{ID: "c-eng", TenantID: teamTenant, KnowledgeID: "doc-team-eng", KnowledgeBaseID: "team-eng", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true, Content: "ACME_CROSS_WS service mesh"}},
		},
	}

	enabled := true
	cfg := &config.Config{
		Tenant:       &config.TenantConfig{EnableRBAC: &enabled},
		Conversation: &config.ConversationConfig{EmbeddingTopK: 10, VectorThreshold: 0.5, KeywordThreshold: 0.5},
	}
	tenantSvc := service.NewTenantService(tenantRepo, nil, nil)
	tenantMemberSvc := service.NewTenantMemberService(tenantMemberRepo, nil, userRepo, nil)
	mcpSrv := mcpserver.NewServer(
		kbSearchSvc,
		&memberMCPRouterKnowledgeService{kgRepo: kgRepo},
		&memberMCPRouterChunkService{repo: chunkRepo},
		nil, nil, nil, nil, nil, tenantSvc, nil, nil, cfg, nil, nil, nil, nil,
	)

	userSvc := &memberMCPRouterUserService{
		users:  map[string]*types.User{"dave": dave, "owner": owner},
		tokens: map[string]string{"jwt-dave": "dave", "jwt-owner": "owner"},
	}

	r := NewRouter(RouterParams{
		Config:              cfg,
		SystemHandler:       &handler.SystemHandler{},
		UserService:         userSvc,
		TenantService:       tenantSvc,
		TenantMemberService: tenantMemberSvc,
		KBService:           realKBSvc,
		KBHandler:           handler.NewKnowledgeBaseHandler(cfg, realKBSvc, nil, nil, nil, spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, spaceSvc),
		SpaceMemberService:  spaceSvc,
		SpaceMemberHandler:  handler.NewSpaceMemberHandler(spaceSvc),
		MemberAPIKeyService: memberKeySvc,
		MemberAPIKeyHandler: handler.NewMemberAPIKeyHandler(memberKeySvc, tenantRepo),
		MCPServer:           mcpSrv,
	})

	env := &memberMCPRouterTestEnv{engine: r, db: db, memberAPIKeySvc: memberKeySvc, kbSearchSvc: kbSearchSvc}

	// 1. Dave mints a personal API Key while logged into his personal workspace (10002).
	createRec := env.doREST(t, http.MethodPost, "/api/v1/me/api-keys", "jwt-dave", map[string]any{"name": "Dave Personal Key"})
	require.Equal(t, http.StatusCreated, createRec.Code, createRec.Body.String())
	var created struct {
		Data struct {
			Token    string `json:"token"`
			TenantID uint64 `json:"tenant_id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &created))
	require.Equal(t, personalTenant, created.Data.TenantID)
	daveKey := created.Data.Token

	// 2. Preview endpoint GET /api/v1/me/api-keys/spaces shows team workspace's exposed Spaces with workspace name.
	previewRec := env.doREST(t, http.MethodGet, "/api/v1/me/api-keys/spaces", "jwt-dave", nil)
	require.Equal(t, http.StatusOK, previewRec.Code, previewRec.Body.String())
	var preview struct {
		Success bool `json:"success"`
		Data    []struct {
			ID         string `json:"id"`
			TenantID   uint64 `json:"tenant_id"`
			TenantName string `json:"tenant_name"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(previewRec.Body.Bytes(), &preview))
	require.True(t, preview.Success)
	previewIDs := make([]string, 0, len(preview.Data))
	for _, sp := range preview.Data {
		previewIDs = append(previewIDs, sp.ID)
		assert.Equal(t, teamTenant, sp.TenantID)
		assert.Equal(t, "Acme Team Workspace", sp.TenantName)
	}
	assert.ElementsMatch(t, []string{"team-plaza", "team-eng"}, previewIDs)

	// 3. MCP list_spaces using Dave's key (bound to 10002) resolves team workspace (10000) Spaces and zero leaks.
	listResp := decodeMCPResponse(t, env.doMCP(t, daveKey, "2025-11-25", "tools/call", map[string]any{
		"name": types.MCPEndpointToolListSpaces, "arguments": map[string]any{},
	}))
	listed := listResp["result"].(map[string]any)["structuredContent"].(map[string]any)["spaces"].([]any)
	mcpIDs := make([]string, 0, len(listed))
	for _, s := range listed {
		mcpIDs = append(mcpIDs, s.(map[string]any)["id"].(string))
	}
	assert.ElementsMatch(t, []string{"team-plaza", "team-eng"}, mcpIDs)

	// 4. MCP search_knowledge, list_documents, and read_document succeed across workspaces and block forbidden Spaces.
	searchResp := decodeMCPResponse(t, env.doMCP(t, daveKey, "2025-11-25", "tools/call", map[string]any{
		"name": types.MCPEndpointToolSearchKnowledge, "arguments": map[string]any{"query": "ACME_CROSS_WS"},
	}))
	rows := searchResp["result"].(map[string]any)["structuredContent"].(map[string]any)["results"].([]any)
	require.Len(t, rows, 2)
	gotDocs := []string{rows[0].(map[string]any)["document_id"].(string), rows[1].(map[string]any)["document_id"].(string)}
	assert.ElementsMatch(t, []string{"doc-team-plaza", "doc-team-eng"}, gotDocs)

	listDocsResp := decodeMCPResponse(t, env.doMCP(t, daveKey, "2025-11-25", "tools/call", map[string]any{
		"name": types.MCPEndpointToolListDocuments, "arguments": map[string]any{"space_id": "team-eng"},
	}))
	assert.NotEqual(t, true, listDocsResp["result"].(map[string]any)["isError"])

	readDocResp := decodeMCPResponse(t, env.doMCP(t, daveKey, "2025-11-25", "tools/call", map[string]any{
		"name": types.MCPEndpointToolReadDocument, "arguments": map[string]any{"document_id": "doc-team-eng"},
	}))
	assert.NotEqual(t, true, readDocResp["result"].(map[string]any)["isError"])

	for _, forbidden := range []string{"team-eng-unexposed", "team-hr-nonmember", "dave-vault", "disabled-plaza"} {
		denied := decodeMCPResponse(t, env.doMCP(t, daveKey, "2025-11-25", "tools/call", map[string]any{
			"name": types.MCPEndpointToolListDocuments, "arguments": map[string]any{"space_id": forbidden},
		}))
		assert.Equal(t, true, denied["result"].(map[string]any)["isError"], "space %s must be denied", forbidden)
	}
}
