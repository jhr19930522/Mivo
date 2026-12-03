package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubMemberAPIKeyServiceForMCP struct {
	interfaces.MemberAPIKeyService
	mu            sync.RWMutex
	allSpaces     []*types.KnowledgeBase
	memberRole    map[string]map[string]types.SpaceRole // userID -> spaceID -> role
	activeTenants map[string][]uint64                   // optional userID -> active workspace tenant IDs
	// leakPersonalVaultForDefenseInDepthTest simulates a buggy upstream list returning a Personal Vault
	// to verify mcpserver enforces defense-in-depth exclusion.
	leakPersonalVaultForDefenseInDepthTest bool
}

func (s *stubMemberAPIKeyServiceForMCP) ResolveExternalExposedSpaces(
	_ context.Context, tenantID uint64, userID string,
) ([]*types.KnowledgeBase, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	allowedTenants := map[uint64]bool{tenantID: true}
	for _, tid := range s.activeTenants[userID] {
		allowedTenants[tid] = true
	}
	roles := s.memberRole[userID]
	out := make([]*types.KnowledgeBase, 0)
	for _, sp := range s.allSpaces {
		if sp == nil || !allowedTenants[sp.TenantID] {
			continue
		}
		if sp.SpaceType == types.SpaceTypePersonalVault {
			if s.leakPersonalVaultForDefenseInDepthTest && sp.CreatorID == userID {
				out = append(out, sp)
			}
			continue
		}
		if !sp.ExternalAPIEnabled {
			continue
		}
		if sp.SpaceType == types.SpaceTypePublicPlaza {
			out = append(out, sp)
			continue
		}
		if r, ok := roles[sp.ID]; ok && r.IsValid() {
			out = append(out, sp)
		} else if sp.CreatorID == userID {
			out = append(out, sp)
		}
	}
	return out, nil
}

func (s *stubMemberAPIKeyServiceForMCP) ResolveExternalExposedSpaceIDs(
	ctx context.Context, tenantID uint64, userID string,
) ([]string, error) {
	spaces, err := s.ResolveExternalExposedSpaces(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(spaces))
	for _, sp := range spaces {
		ids = append(ids, sp.ID)
	}
	return ids, nil
}

type stubSpaceMemberServiceForMCP struct {
	interfaces.SpaceMemberService
	memberRole map[string]map[string]types.SpaceRole
}

func (s *stubSpaceMemberServiceForMCP) GetMemberRole(_ context.Context, spaceID, userID string) (types.SpaceRole, bool, error) {
	r, ok := s.memberRole[userID][spaceID]
	return r, ok, nil
}

type memberMCPKnowledgeService struct {
	*stubKnowledgeService
}

func (s *memberMCPKnowledgeService) ListPagedKnowledgeByKnowledgeBaseID(
	_ context.Context, kbID string, page *types.Pagination, filter types.KnowledgeListFilter,
) (*types.PageResult, error) {
	var rows []*types.Knowledge
	for _, doc := range s.docs {
		if doc.KnowledgeBaseID != kbID {
			continue
		}
		if filter.Keyword != "" && !strings.Contains(strings.ToLower(doc.Title), strings.ToLower(filter.Keyword)) {
			continue
		}
		rows = append(rows, doc)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return &types.PageResult{
		Total:    int64(len(rows)),
		Page:     page.Page,
		PageSize: page.PageSize,
		Data:     rows,
	}, nil
}

type memberMCPChunkRepo struct {
	interfaces.ChunkRepository
	chunksByDoc map[string][]*types.Chunk
}

func (r *memberMCPChunkRepo) ListPagedChunksByKnowledgeID(
	_ context.Context, _ uint64, knowledgeID string, page *types.Pagination, _ []types.ChunkType,
	_ []string, _ string, _ string, _ string, _ string, _ *bool,
) ([]*types.Chunk, int64, error) {
	list := r.chunksByDoc[knowledgeID]
	start := min((page.Page-1)*page.PageSize, len(list))
	end := min(start+page.PageSize, len(list))
	return list[start:end], int64(len(list)), nil
}

func (r *memberMCPChunkRepo) ListChunksByParentIDs(context.Context, uint64, []string) ([]*types.Chunk, error) {
	return nil, nil
}

type memberMCPFixture struct {
	srv          *Server
	engine       *gin.Engine
	kbService    *documentSearchKBService
	memberKeySvc *stubMemberAPIKeyServiceForMCP
	spaces       map[string]*types.KnowledgeBase
}

func newMemberMCPFixture(t *testing.T, withScope bool) *memberMCPFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	now := time.Now().UTC()

	spacePublic := &types.KnowledgeBase{
		ID: "space-public", Name: "Public Plaza", Description: "Company-wide docs",
		Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypePublicPlaza,
		ExternalAPIEnabled: true, TenantID: 1, CreatorID: "admin",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
	}
	spaceEng := &types.KnowledgeBase{
		ID: "space-eng", Name: "Engineering", Description: "Backend architecture",
		Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: true, TenantID: 1, CreatorID: "alice",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
	}
	spaceSecret := &types.KnowledgeBase{
		ID: "space-secret", Name: "Unexposed R&D", Description: "Not externally exposed",
		Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: false, TenantID: 1, CreatorID: "alice",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
	}
	spaceHR := &types.KnowledgeBase{
		ID: "space-hr", Name: "HR Confidential", Description: "Alice is not a member",
		Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: true, TenantID: 1, CreatorID: "hr-admin",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
	}
	spaceVault := &types.KnowledgeBase{
		ID: "space-alice-vault", Name: "Alice Personal Vault", Description: "Private notes",
		Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypePersonalVault,
		ExternalAPIEnabled: false, TenantID: 1, CreatorID: "alice",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
	}

	spaces := map[string]*types.KnowledgeBase{
		spacePublic.ID: spacePublic,
		spaceEng.ID:    spaceEng,
		spaceSecret.ID: spaceSecret,
		spaceHR.ID:     spaceHR,
		spaceVault.ID:  spaceVault,
	}

	docs := map[string]*types.Knowledge{
		"doc-public": {
			ID: "doc-public", TenantID: 1, KnowledgeBaseID: spacePublic.ID,
			Title: "Employee Handbook", FileName: "handbook.pdf", FileType: "pdf",
			FolderPath: "/onboarding", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now,
		},
		"doc-eng": {
			ID: "doc-eng", TenantID: 1, KnowledgeBaseID: spaceEng.ID,
			Title: "RTX 5060 Deployment Guide", FileName: "rtx5060-guide.pdf", FileType: "pdf",
			FolderPath: "/infra", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now,
		},
		"doc-secret": {
			ID: "doc-secret", TenantID: 1, KnowledgeBaseID: spaceSecret.ID,
			Title: "Unexposed Patent Draft", FileName: "patent.docx", FileType: "docx",
			ParseStatus: "completed", CreatedAt: now, UpdatedAt: now,
		},
		"doc-hr": {
			ID: "doc-hr", TenantID: 1, KnowledgeBaseID: spaceHR.ID,
			Title: "Executive Compensation", FileName: "comp.xlsx", FileType: "xlsx",
			ParseStatus: "completed", CreatedAt: now, UpdatedAt: now,
		},
		"doc-vault": {
			ID: "doc-vault", TenantID: 1, KnowledgeBaseID: spaceVault.ID,
			Title: "Alice Private Diary", FileName: "diary.md", FileType: "md",
			ParseStatus: "completed", CreatedAt: now, UpdatedAt: now,
		},
	}

	kbService := &documentSearchKBService{
		stubKBService: &stubKBService{kbs: spaces},
		rows: []*types.SearchResult{
			{
				ID: "chunk-eng-1", KnowledgeID: "doc-eng", KnowledgeBaseID: spaceEng.ID,
				KnowledgeTitle: "RTX 5060 Deployment Guide", KnowledgeFilename: "rtx5060-guide.pdf",
				Content: "ERR_RTX_OOM_5060: cap BAAI/bge-m3 batch tokens on RTX 5060 8GB GPU.",
				Score:   0.96, ChunkType: string(types.ChunkTypeText),
				SourceLocators: types.SourceLocators{
					{Type: types.SourceLocatorPDF, Page: 7, Quote: "cap BAAI/bge-m3 batch tokens on RTX 5060 8GB GPU"},
				},
			},
			{
				ID: "chunk-public-1", KnowledgeID: "doc-public", KnowledgeBaseID: spacePublic.ID,
				KnowledgeTitle: "Employee Handbook", KnowledgeFilename: "handbook.pdf",
				Content: "Company holiday schedule and RTX workstation request policy.",
				Score:   0.88, ChunkType: string(types.ChunkTypeText),
				SourceLocators: types.SourceLocators{
					{Type: types.SourceLocatorPDF, Page: 2, Quote: "RTX workstation request policy"},
				},
			},
			{
				ID: "chunk-secret-1", KnowledgeID: "doc-secret", KnowledgeBaseID: spaceSecret.ID,
				KnowledgeTitle: "Unexposed Patent Draft", KnowledgeFilename: "patent.docx",
				Content: "SECRET_PATENT_TOKEN RTX 5060 secret formula",
				Score:   0.99, ChunkType: string(types.ChunkTypeText),
			},
			{
				ID: "chunk-hr-1", KnowledgeID: "doc-hr", KnowledgeBaseID: spaceHR.ID,
				KnowledgeTitle: "Executive Compensation", KnowledgeFilename: "comp.xlsx",
				Content: "HR_COMP_SECRET RTX 5060 bonus table",
				Score:   0.99, ChunkType: string(types.ChunkTypeText),
			},
			{
				ID: "chunk-vault-1", KnowledgeID: "doc-vault", KnowledgeBaseID: spaceVault.ID,
				KnowledgeTitle: "Alice Private Diary", KnowledgeFilename: "diary.md",
				Content: "VAULT_PRIVATE_NOTE RTX 5060 personal memo",
				Score:   0.99, ChunkType: string(types.ChunkTypeText),
			},
		},
	}

	chunkRepo := &memberMCPChunkRepo{
		chunksByDoc: map[string][]*types.Chunk{
			"doc-eng": {
				{ID: "chunk-eng-1", TenantID: 1, KnowledgeID: "doc-eng", KnowledgeBaseID: spaceEng.ID, ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true, Content: "ERR_RTX_OOM_5060: cap BAAI/bge-m3 batch tokens on RTX 5060 8GB GPU."},
			},
			"doc-vault": {
				{ID: "chunk-vault-1", TenantID: 1, KnowledgeID: "doc-vault", KnowledgeBaseID: spaceVault.ID, ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true, Content: "VAULT_PRIVATE_NOTE personal memo"},
			},
			"doc-secret": {
				{ID: "chunk-secret-1", TenantID: 1, KnowledgeID: "doc-secret", KnowledgeBaseID: spaceSecret.ID, ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true, Content: "SECRET_PATENT_TOKEN"},
			},
		},
	}

	memberRoles := map[string]map[string]types.SpaceRole{
		"alice": {
			spacePublic.ID: types.SpaceRoleContributor,
			spaceEng.ID:    types.SpaceRoleSpaceAdmin,
			spaceSecret.ID: types.SpaceRoleSpaceAdmin,
			spaceVault.ID:  types.SpaceRoleSpaceAdmin,
		},
	}

	memberKeySvc := &stubMemberAPIKeyServiceForMCP{
		allSpaces:  []*types.KnowledgeBase{spacePublic, spaceEng, spaceSecret, spaceHR, spaceVault},
		memberRole: memberRoles,
	}
	spaceMemberSvc := &stubSpaceMemberServiceForMCP{memberRole: memberRoles}

	srv := NewServer(
		kbService,
		&memberMCPKnowledgeService{stubKnowledgeService: &stubKnowledgeService{docs: docs}},
		&mcpReadChunkService{repo: nil},
		nil, nil, nil, nil, nil, nil, nil, nil,
		&config.Config{Conversation: &config.ConversationConfig{EmbeddingTopK: 10, VectorThreshold: 0.5, KeywordThreshold: 0.5}},
		nil, nil, nil, nil,
	).WithMemberAPIKeyService(memberKeySvc).WithSpaceMemberService(spaceMemberSvc)
	srv.chunkService = &memberMCPChunkService{repo: chunkRepo}

	r := gin.New()
	r.POST("/mcp", func(c *gin.Context) {
		if withScope {
			ep := &types.MCPEndpoint{
				ID:                 "member-key-7",
				TenantID:           1,
				Name:               "Alice Agent Key",
				Enabled:            true,
				Tools:              types.StringArray(types.MemberMCPPhase1Tools()),
				RateLimitPerMinute: 100,
			}
			ctx := c.Request.Context()
			ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(1))
			ctx = context.WithValue(ctx, types.UserIDContextKey, "alice")
			ctx = context.WithValue(ctx, types.MCPEndpointContextKey, ep)
			ctx = types.WithMemberAPIKeyScope(ctx, types.MemberAPIKeyScope{
				KeyID: 7, Name: "Alice Agent Key", UserID: "alice", TenantID: 1, KeyPrefix: "mvk_alice123",
			})
			ctx = types.WithCaller(ctx, types.Caller{TenantID: 1, UserID: "alice", Role: types.TenantRoleViewer})
			c.Request = c.Request.WithContext(ctx)
		}
		c.Next()
	}, gin.WrapH(srv.MemberHandler()))

	return &memberMCPFixture{
		srv:          srv,
		engine:       r,
		kbService:    kbService,
		memberKeySvc: memberKeySvc,
		spaces:       spaces,
	}
}

type memberMCPChunkService struct {
	interfaces.ChunkService
	repo *memberMCPChunkRepo
}

func (s *memberMCPChunkService) GetRepository() interfaces.ChunkRepository { return s.repo }

func memberRPC(t *testing.T, r *gin.Engine, method string, params any) map[string]any {
	t.Helper()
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
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	raw := w.Body.String()
	if strings.HasPrefix(strings.TrimSpace(raw), "event:") || strings.HasPrefix(strings.TrimSpace(raw), "data:") {
		for _, line := range strings.Split(raw, "\n") {
			if strings.HasPrefix(line, "data:") {
				raw = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				break
			}
		}
	}
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &out), "raw=%q", raw)
	return out
}

func TestMemberMCPToolsListExposesOnlyPhase1ReadOnlyTools(t *testing.T) {
	f := newMemberMCPFixture(t, true)

	initResp := memberRPC(t, f.engine, "initialize", map[string]any{
		"protocolVersion": "2025-11-25",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "antigravity", "version": "1.0"},
	})
	require.Nil(t, initResp["error"])
	serverInfo := initResp["result"].(map[string]any)["serverInfo"].(map[string]any)
	require.Equal(t, "mivo", serverInfo["name"])

	resp := memberRPC(t, f.engine, "tools/list", map[string]any{})
	require.Nil(t, resp["error"])
	result := resp["result"].(map[string]any)
	rawTools := result["tools"].([]any)

	names := make([]string, 0, len(rawTools))
	for _, item := range rawTools {
		tool := item.(map[string]any)
		names = append(names, tool["name"].(string))
		ann := tool["annotations"].(map[string]any)
		require.Equal(t, true, ann["readOnlyHint"], "tool %s must be readOnly", tool["name"])
		require.Equal(t, false, ann["destructiveHint"], "tool %s must not be destructive", tool["name"])
	}
	sort.Strings(names)
	require.Equal(t, []string{
		types.MCPEndpointToolGrepChunks,
		types.MCPEndpointToolListDocuments,
		types.MCPEndpointToolListSpaces,
		types.MCPEndpointToolReadDocument,
		types.MCPEndpointToolSearchKnowledge,
	}, names)

	// Without MemberAPIKeyScope, tools/list must expose 0 tools.
	unscoped := newMemberMCPFixture(t, false)
	emptyResp := memberRPC(t, unscoped.engine, "tools/list", map[string]any{})
	require.Empty(t, toolNames(t, emptyResp))
}

func TestMemberMCPRejectsHiddenChatWikiAndWriteTools(t *testing.T) {
	f := newMemberMCPFixture(t, true)
	hiddenTools := []string{
		types.MCPEndpointToolAsk,
		types.MCPEndpointToolWikiSearch,
		types.MCPEndpointToolWikiReadPage,
		types.MCPEndpointToolWikiIndex,
		types.MCPEndpointToolAddDocument,
		types.MCPEndpointToolUpdateDocument,
		types.MCPEndpointToolDeleteDocument,
		types.MCPEndpointToolListKnowledgeBases,
	}
	for _, toolName := range hiddenTools {
		t.Run(toolName, func(t *testing.T) {
			resp := memberRPC(t, f.engine, "tools/call", map[string]any{
				"name":      toolName,
				"arguments": map[string]any{"query": "hello", "knowledge_id": "doc-eng"},
			})
			require.NotNil(t, resp["error"], "hidden tool %q must return JSON-RPC error, got %v", toolName, resp)
			require.Nil(t, resp["result"])
		})
	}
}

func TestMemberMCPEmptyExposedIntersectionNeverFallsBackToAllSpaces(t *testing.T) {
	f := newMemberMCPFixture(t, true)
	// Disable External API Exposure on every Space in the workspace.
	for _, sp := range f.spaces {
		sp.ExternalAPIEnabled = false
	}

	// 1. list_spaces returns 0 Spaces (NOT all tenant Spaces!).
	listed := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolListSpaces,
		"arguments": map[string]any{},
	})
	require.Nil(t, listed["error"])
	listRes := listed["result"].(map[string]any)
	require.NotEqual(t, true, listRes["isError"])
	listSC := listRes["structuredContent"].(map[string]any)
	require.EqualValues(t, 0, listSC["total"])
	require.Empty(t, listSC["spaces"].([]any))

	// 2. search_knowledge with no explicit space_ids returns 0 results and NEVER invokes HybridSearch.
	searched := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolSearchKnowledge,
		"arguments": map[string]any{"query": "RTX 5060"},
	})
	require.Nil(t, searched["error"])
	searchRes := searched["result"].(map[string]any)
	require.NotEqual(t, true, searchRes["isError"])
	searchSC := searchRes["structuredContent"].(map[string]any)
	require.EqualValues(t, 0, searchSC["count"])
	require.Empty(t, searchSC["results"].([]any))
	require.Empty(t, f.kbService.calls, "empty exposed intersection must NEVER query HybridSearch")

	// 3. grep_chunks with no explicit space_ids returns 0 results and NEVER invokes HybridSearch.
	grepped := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolGrepChunks,
		"arguments": map[string]any{"query": "ERR_RTX_OOM_5060"},
	})
	require.Nil(t, grepped["error"])
	grepRes := grepped["result"].(map[string]any)
	require.NotEqual(t, true, grepRes["isError"])
	grepSC := grepRes["structuredContent"].(map[string]any)
	require.EqualValues(t, 0, grepSC["count"])
	require.Empty(t, grepSC["results"].([]any))
	require.Empty(t, f.kbService.calls)

	// 4. Explicit targeting of unexposed Space or Personal Vault returns access denied (isError=true).
	for _, target := range []string{"space-eng", "space-public", "space-alice-vault"} {
		deniedSearch := memberRPC(t, f.engine, "tools/call", map[string]any{
			"name":      types.MCPEndpointToolSearchKnowledge,
			"arguments": map[string]any{"query": "RTX 5060", "space_ids": []string{target}},
		})
		require.Equal(t, true, deniedSearch["result"].(map[string]any)["isError"], "space %s must be denied", target)

		deniedList := memberRPC(t, f.engine, "tools/call", map[string]any{
			"name":      types.MCPEndpointToolListDocuments,
			"arguments": map[string]any{"space_id": target},
		})
		require.Equal(t, true, deniedList["result"].(map[string]any)["isError"], "list_documents on %s must be denied", target)
	}
	deniedRead := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolReadDocument,
		"arguments": map[string]any{"document_id": "doc-eng"},
	})
	require.Equal(t, true, deniedRead["result"].(map[string]any)["isError"])

	// Explicit document_ids targeting a vault/unexposed doc when intersection is empty must be denied.
	deniedDocSearch := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolSearchKnowledge,
		"arguments": map[string]any{"query": "RTX 5060", "document_ids": []string{"doc-vault"}},
	})
	require.Equal(t, true, deniedDocSearch["result"].(map[string]any)["isError"])
	require.Empty(t, f.kbService.calls)

	// Fail closed even if memberAPIKeyService is nil: must NEVER fall back to ListKnowledgeBases.
	f.srv.memberAPIKeyService = nil
	listedNilSvc := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolListSpaces,
		"arguments": map[string]any{},
	})
	require.EqualValues(t, 0, listedNilSvc["result"].(map[string]any)["structuredContent"].(map[string]any)["total"])
}

func TestMemberMCPSearchGrepListReadAndDynamicRevocation(t *testing.T) {
	f := newMemberMCPFixture(t, true)
	// Even if a buggy caller leaked a Personal Vault, mcpserver MUST drop it as defense-in-depth.
	f.memberKeySvc.leakPersonalVaultForDefenseInDepthTest = true

	// 1. list_spaces returns strictly exposed authorized non-vault Spaces with space_type metadata.
	listed := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolListSpaces,
		"arguments": map[string]any{},
	})
	require.Nil(t, listed["error"])
	listSC := listed["result"].(map[string]any)["structuredContent"].(map[string]any)
	rawSpaces := listSC["spaces"].([]any)
	require.Len(t, rawSpaces, 2)
	gotSpaceTypes := map[string]string{}
	for _, item := range rawSpaces {
		m := item.(map[string]any)
		gotSpaceTypes[m["id"].(string)] = m["space_type"].(string)
		require.Equal(t, true, m["external_api_enabled"])
	}
	require.Equal(t, map[string]string{
		"space-public": string(types.SpaceTypePublicPlaza),
		"space-eng":    string(types.SpaceTypeDepartmentProject),
	}, gotSpaceTypes)

	// 2. search_knowledge returns hybrid hits with source_locators, anchor, page_no, excerpt, space_id,
	// and pre-filters strictly to authorized exposed Spaces.
	searched := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolSearchKnowledge,
		"arguments": map[string]any{"query": "RTX 5060", "mode": "hybrid"},
	})
	require.Nil(t, searched["error"])
	searchRes := searched["result"].(map[string]any)
	require.NotEqual(t, true, searchRes["isError"], "%+v", searchRes)
	searchSC := searchRes["structuredContent"].(map[string]any)
	results := searchSC["results"].([]any)
	require.Len(t, results, 2)

	first := results[0].(map[string]any)
	require.Equal(t, "doc-eng", first["knowledge_id"])
	require.Equal(t, "doc-eng", first["document_id"])
	require.Equal(t, "space-eng", first["space_id"])
	require.Equal(t, "rtx5060-guide.pdf", first["knowledge_filename"])
	require.EqualValues(t, 7, first["page_no"])
	require.NotEmpty(t, first["excerpt"])
	require.NotEmpty(t, first["source_locators"])
	anchor := first["anchor"].(map[string]any)
	require.EqualValues(t, 7, anchor["page_no"])
	require.Contains(t, anchor["excerpt"].(string), "RTX 5060")

	// Confirm HybridSearch was ONLY called with authorized exposed Spaces.
	require.NotEmpty(t, f.kbService.calls)
	for _, call := range f.kbService.calls {
		for _, kbID := range call.params.KnowledgeBaseIDs {
			require.Contains(t, []string{"space-public", "space-eng"}, kbID)
		}
	}

	// 3. Explicit unauthorized / unexposed / Personal Vault Space selectors are rejected.
	f.kbService.calls = nil
	for _, forbidden := range []string{"space-alice-vault", "space-secret", "space-hr"} {
		denied := memberRPC(t, f.engine, "tools/call", map[string]any{
			"name":      types.MCPEndpointToolSearchKnowledge,
			"arguments": map[string]any{"query": "RTX 5060", "space_ids": []string{forbidden}},
		})
		require.Equal(t, true, denied["result"].(map[string]any)["isError"], "space %s must be denied", forbidden)
	}
	require.Empty(t, f.kbService.calls, "denied Space selectors must never reach HybridSearch")

	// 4. grep_chunks works within authorized exposed Space and rejects forbidden Space.
	grepped := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolGrepChunks,
		"arguments": map[string]any{"query": "ERR_RTX_OOM_\\d+", "space_ids": []string{"space-eng"}},
	})
	grepRes := grepped["result"].(map[string]any)
	require.NotEqual(t, true, grepRes["isError"], "%+v", grepRes)
	grepRows := grepRes["structuredContent"].(map[string]any)["results"].([]any)
	require.Len(t, grepRows, 1)
	require.Equal(t, "doc-eng", grepRows[0].(map[string]any)["document_id"])

	deniedGrep := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolGrepChunks,
		"arguments": map[string]any{"query": "VAULT_PRIVATE_NOTE", "space_ids": []string{"space-alice-vault"}},
	})
	require.Equal(t, true, deniedGrep["result"].(map[string]any)["isError"])

	// 5. list_documents accepts space_id (and knowledge_base_id alias), rejects forbidden Spaces.
	docsResp := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolListDocuments,
		"arguments": map[string]any{"space_id": "space-eng"},
	})
	docsRes := docsResp["result"].(map[string]any)
	require.NotEqual(t, true, docsRes["isError"], "%+v", docsRes)
	docsSC := docsRes["structuredContent"].(map[string]any)
	require.Equal(t, "space-eng", docsSC["space_id"])
	require.Len(t, docsSC["documents"].([]any), 1)

	docsAliasResp := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolListDocuments,
		"arguments": map[string]any{"knowledge_base_id": "space-public"},
	})
	require.NotEqual(t, true, docsAliasResp["result"].(map[string]any)["isError"])

	for _, forbidden := range []string{"space-alice-vault", "space-secret", "space-hr"} {
		deniedDocs := memberRPC(t, f.engine, "tools/call", map[string]any{
			"name":      types.MCPEndpointToolListDocuments,
			"arguments": map[string]any{"space_id": forbidden},
		})
		require.Equal(t, true, deniedDocs["result"].(map[string]any)["isError"], "list_documents %s must be denied", forbidden)
	}

	// 6. read_document reads authorized exposed Document (document_id or knowledge_id) and denies forbidden Documents.
	readResp := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolReadDocument,
		"arguments": map[string]any{"document_id": "doc-eng"},
	})
	readRes := readResp["result"].(map[string]any)
	require.NotEqual(t, true, readRes["isError"], "%+v", readRes)
	readSC := readRes["structuredContent"].(map[string]any)
	require.Equal(t, "doc-eng", readSC["knowledge_id"])
	require.Equal(t, "space-eng", readSC["space"].(map[string]any)["id"])

	for _, forbiddenDoc := range []string{"doc-vault", "doc-secret", "doc-hr"} {
		deniedRead := memberRPC(t, f.engine, "tools/call", map[string]any{
			"name":      types.MCPEndpointToolReadDocument,
			"arguments": map[string]any{"document_id": forbiddenDoc},
		})
		require.Equal(t, true, deniedRead["result"].(map[string]any)["isError"], "read_document %s must be denied", forbiddenDoc)
	}

	// 7. Dynamic live revocation: flipping External API Exposure OFF on space-eng takes effect immediately!
	f.spaces["space-eng"].ExternalAPIEnabled = false

	listedAfter := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolListSpaces,
		"arguments": map[string]any{},
	})
	spacesAfter := listedAfter["result"].(map[string]any)["structuredContent"].(map[string]any)["spaces"].([]any)
	require.Len(t, spacesAfter, 1)
	require.Equal(t, "space-public", spacesAfter[0].(map[string]any)["id"])

	deniedReadAfter := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolReadDocument,
		"arguments": map[string]any{"document_id": "doc-eng"},
	})
	require.Equal(t, true, deniedReadAfter["result"].(map[string]any)["isError"])

	f.kbService.calls = nil
	searchedAfter := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolSearchKnowledge,
		"arguments": map[string]any{"query": "RTX 5060"},
	})
	resultsAfter := searchedAfter["result"].(map[string]any)["structuredContent"].(map[string]any)["results"].([]any)
	require.Len(t, resultsAfter, 1)
	require.Equal(t, "doc-public", resultsAfter[0].(map[string]any)["document_id"])

	// 8. Missing selector errors use Mivo domain terminology (GLOSSARY.md).
	missingSpace := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolListDocuments,
		"arguments": map[string]any{},
	})
	missingSpaceText := missingSpace["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	require.Equal(t, "space_id is required", missingSpaceText)

	missingDoc := memberRPC(t, f.engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolReadDocument,
		"arguments": map[string]any{},
	})
	missingDocText := missingDoc["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	require.Equal(t, "document_id is required", missingDocText)
}

func TestMemberMCPServer_CrossWorkspaceExposedSpacesAndZeroLeakage(t *testing.T) {
	now := time.Now().UTC()
	const personalTenantID uint64 = 10002
	const teamTenantID uint64 = 10000

	teamPublic := &types.KnowledgeBase{
		ID: "team-public", Name: "Company Plaza", Type: types.KnowledgeBaseTypeDocument,
		SpaceType: types.SpaceTypePublicPlaza, ExternalAPIEnabled: true,
		TenantID: teamTenantID, CreatorID: "owner-1",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
	}
	teamEngExposed := &types.KnowledgeBase{
		ID: "team-eng-exposed", Name: "Team Engineering", Type: types.KnowledgeBaseTypeDocument,
		SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: true,
		TenantID: teamTenantID, CreatorID: "owner-1",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
	}
	teamEngUnexposed := &types.KnowledgeBase{
		ID: "team-eng-unexposed", Name: "Team Drafts", Type: types.KnowledgeBaseTypeDocument,
		SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: false,
		TenantID: teamTenantID, CreatorID: "owner-1",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
	}
	teamNonMember := &types.KnowledgeBase{
		ID: "team-finance-nonmember", Name: "Team Finance", Type: types.KnowledgeBaseTypeDocument,
		SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: true,
		TenantID: teamTenantID, CreatorID: "owner-1",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
	}
	personalVault := &types.KnowledgeBase{
		ID: "alice-personal-vault", Name: "Alice Vault", Type: types.KnowledgeBaseTypeDocument,
		SpaceType: types.SpaceTypePersonalVault, ExternalAPIEnabled: false,
		TenantID: personalTenantID, CreatorID: "alice",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
	}

	allSpaces := []*types.KnowledgeBase{teamPublic, teamEngExposed, teamEngUnexposed, teamNonMember, personalVault}
	spacesMap := map[string]*types.KnowledgeBase{}
	for _, sp := range allSpaces {
		spacesMap[sp.ID] = sp
	}

	docs := map[string]*types.Knowledge{
		"doc-team-pub":       {ID: "doc-team-pub", TenantID: teamTenantID, KnowledgeBaseID: "team-public", Title: "Company Handbook", FileName: "handbook.pdf", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now},
		"doc-team-eng":       {ID: "doc-team-eng", TenantID: teamTenantID, KnowledgeBaseID: "team-eng-exposed", Title: "Cross-Workspace Spec", FileName: "spec.pdf", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now},
		"doc-team-unexposed": {ID: "doc-team-unexposed", TenantID: teamTenantID, KnowledgeBaseID: "team-eng-unexposed", Title: "Internal Draft", FileName: "draft.pdf", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now},
		"doc-team-finance":   {ID: "doc-team-finance", TenantID: teamTenantID, KnowledgeBaseID: "team-finance-nonmember", Title: "Payroll", FileName: "payroll.pdf", ParseStatus: "completed", CreatedAt: now, UpdatedAt: now},
	}

	kbSvc := &documentSearchKBService{
		stubKBService: &stubKBService{kbs: spacesMap},
		rows: []*types.SearchResult{
			{ID: "ch-team-pub", KnowledgeID: "doc-team-pub", KnowledgeBaseID: "team-public", KnowledgeTitle: "Company Handbook", Content: "CROSS_WORKSPACE_MATCH handbook policy", Score: 0.9, ChunkType: string(types.ChunkTypeText)},
			{ID: "ch-team-eng", KnowledgeID: "doc-team-eng", KnowledgeBaseID: "team-eng-exposed", KnowledgeTitle: "Cross-Workspace Spec", Content: "CROSS_WORKSPACE_MATCH architecture spec", Score: 0.95, ChunkType: string(types.ChunkTypeText)},
			{ID: "ch-team-unexp", KnowledgeID: "doc-team-unexposed", KnowledgeBaseID: "team-eng-unexposed", KnowledgeTitle: "Internal Draft", Content: "CROSS_WORKSPACE_MATCH unexposed draft", Score: 0.99, ChunkType: string(types.ChunkTypeText)},
			{ID: "ch-team-fin", KnowledgeID: "doc-team-finance", KnowledgeBaseID: "team-finance-nonmember", KnowledgeTitle: "Payroll", Content: "CROSS_WORKSPACE_MATCH finance secret", Score: 0.99, ChunkType: string(types.ChunkTypeText)},
		},
	}

	chunkRepo := &memberMCPChunkRepo{
		chunksByDoc: map[string][]*types.Chunk{
			"doc-team-pub": {{ID: "ch-team-pub", TenantID: teamTenantID, KnowledgeID: "doc-team-pub", KnowledgeBaseID: "team-public", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true, Content: "CROSS_WORKSPACE_MATCH handbook policy"}},
			"doc-team-eng": {{ID: "ch-team-eng", TenantID: teamTenantID, KnowledgeID: "doc-team-eng", KnowledgeBaseID: "team-eng-exposed", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true, Content: "CROSS_WORKSPACE_MATCH architecture spec"}},
		},
	}

	memberRoles := map[string]map[string]types.SpaceRole{
		"alice": {
			"team-eng-exposed":   types.SpaceRoleViewer,
			"team-eng-unexposed": types.SpaceRoleViewer,
		},
	}

	memberKeySvc := &stubMemberAPIKeyServiceForMCP{
		allSpaces:     allSpaces,
		memberRole:    memberRoles,
		activeTenants: map[string][]uint64{"alice": {personalTenantID, teamTenantID}},
	}
	spaceMemberSvc := &stubSpaceMemberServiceForMCP{memberRole: memberRoles}

	cfg := &config.Config{
		Conversation: &config.ConversationConfig{EmbeddingTopK: 10, VectorThreshold: 0.5, KeywordThreshold: 0.5},
	}
	srv := NewServer(
		kbSvc,
		&memberMCPKnowledgeService{stubKnowledgeService: &stubKnowledgeService{docs: docs}},
		&memberMCPChunkService{repo: chunkRepo},
		nil, nil, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil,
	).WithMemberAPIKeyService(memberKeySvc).WithSpaceMemberService(spaceMemberSvc)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/mcp", func(c *gin.Context) {
		ctx := c.Request.Context()
		ctx = context.WithValue(ctx, types.TenantIDContextKey, personalTenantID)
		ctx = context.WithValue(ctx, types.UserIDContextKey, "alice")
		ctx = types.WithCaller(ctx, types.Caller{TenantID: personalTenantID, UserID: "alice", Role: types.TenantRoleViewer})
		ctx = types.WithMemberAPIKeyScope(ctx, types.MemberAPIKeyScope{
			KeyID:           99,
			Name:            "Alice Personal Key",
			UserID:          "alice",
			TenantID:        personalTenantID,
			KeyPrefix:       "mvk_alice99",
			ActiveTenantIDs: []uint64{personalTenantID, teamTenantID},
		})
		ctx = context.WithValue(ctx, types.MCPEndpointContextKey, &types.MCPEndpoint{
			ID:                 "member-key:99",
			TenantID:           personalTenantID,
			Enabled:            true,
			Tools:              types.StringArray(types.MemberMCPPhase1Tools()),
			RateLimitPerMinute: 100,
		})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}, gin.WrapH(srv.MemberHandler()))

	// 1. list_spaces returns team workspace's exposed Public Plaza & joined Dept Space.
	listResp := memberRPC(t, engine, "tools/call", map[string]any{
		"name": types.MCPEndpointToolListSpaces, "arguments": map[string]any{},
	})
	listed := listResp["result"].(map[string]any)["structuredContent"].(map[string]any)["spaces"].([]any)
	gotIDs := make([]string, 0, len(listed))
	for _, s := range listed {
		gotIDs = append(gotIDs, s.(map[string]any)["id"].(string))
	}
	require.ElementsMatch(t, []string{"team-public", "team-eng-exposed"}, gotIDs)

	// 2. search_knowledge searches cross-workspace exposed Spaces with zero leakage.
	searchResp := memberRPC(t, engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolSearchKnowledge,
		"arguments": map[string]any{"query": "CROSS_WORKSPACE_MATCH"},
	})
	searchRes := searchResp["result"].(map[string]any)
	require.NotEqual(t, true, searchRes["isError"], "%+v", searchRes)
	rows := searchRes["structuredContent"].(map[string]any)["results"].([]any)
	require.Len(t, rows, 2)
	docIDs := []string{rows[0].(map[string]any)["document_id"].(string), rows[1].(map[string]any)["document_id"].(string)}
	require.ElementsMatch(t, []string{"doc-team-pub", "doc-team-eng"}, docIDs)

	// 3. list_documents & read_document succeed on cross-workspace Spaces and deny unexposed/non-member Spaces.
	listDocs := memberRPC(t, engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolListDocuments,
		"arguments": map[string]any{"space_id": "team-eng-exposed"},
	})
	require.NotEqual(t, true, listDocs["result"].(map[string]any)["isError"], "%+v", listDocs)

	readDoc := memberRPC(t, engine, "tools/call", map[string]any{
		"name":      types.MCPEndpointToolReadDocument,
		"arguments": map[string]any{"document_id": "doc-team-eng"},
	})
	require.NotEqual(t, true, readDoc["result"].(map[string]any)["isError"], "%+v", readDoc)
	require.Equal(t, "doc-team-eng", readDoc["result"].(map[string]any)["structuredContent"].(map[string]any)["knowledge_id"])

	for _, forbiddenSpace := range []string{"team-eng-unexposed", "team-finance-nonmember", "alice-personal-vault"} {
		denied := memberRPC(t, engine, "tools/call", map[string]any{
			"name":      types.MCPEndpointToolListDocuments,
			"arguments": map[string]any{"space_id": forbiddenSpace},
		})
		require.Equal(t, true, denied["result"].(map[string]any)["isError"], "space %s must be denied", forbiddenSpace)
	}
}
