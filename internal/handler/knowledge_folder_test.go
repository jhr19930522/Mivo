package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type stubFolderKBService struct {
	interfaces.KnowledgeBaseService
	kb *types.KnowledgeBase
}

func (s *stubFolderKBService) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if id != "kb-1" {
		return nil, errors.New("kb not found")
	}
	if s.kb != nil {
		return s.kb, nil
	}
	return &types.KnowledgeBase{ID: "kb-1", TenantID: 1, Type: types.KnowledgeBaseTypeDocument}, nil
}

type stubFolderKGService struct {
	interfaces.KnowledgeService

	gotFilter     types.KnowledgeListFilter
	tree          *types.KnowledgeFolderTree
	treeErr       error
	folderDocs    []*types.Knowledge
	folderDocsErr error
	gotFolderPath string
}

func (s *stubFolderKGService) ListPagedKnowledgeByKnowledgeBaseID(
	_ context.Context,
	_ string,
	page *types.Pagination,
	filter types.KnowledgeListFilter,
) (*types.PageResult, error) {
	s.gotFilter = filter
	return types.NewPageResult(0, page, []*types.Knowledge{}), nil
}

func (s *stubFolderKGService) ListKnowledgeFolderTree(
	_ context.Context,
	_ string,
) (*types.KnowledgeFolderTree, error) {
	return s.tree, s.treeErr
}

func (s *stubFolderKGService) ListKnowledgeByFolderPath(
	_ context.Context,
	_ string,
	folderPath string,
) ([]*types.Knowledge, error) {
	s.gotFolderPath = folderPath
	return s.folderDocs, s.folderDocsErr
}

type stubFolderSpaceMemberService struct {
	interfaces.SpaceMemberService
	roles map[string]types.SpaceRole
}

func (s *stubFolderSpaceMemberService) GetMemberRole(
	_ context.Context,
	_ string,
	userID string,
) (types.SpaceRole, bool, error) {
	role, ok := s.roles[userID]
	return role, ok, nil
}

type recordingDeleteTaskEnqueuer struct {
	tasks []types.KnowledgeListDeletePayload
}

func (e *recordingDeleteTaskEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	var payload types.KnowledgeListDeletePayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return nil, err
	}
	e.tasks = append(e.tasks, payload)
	return &asynq.TaskInfo{ID: fmt.Sprintf("task-%d", len(e.tasks))}, nil
}

func newFolderRouter(kg interfaces.KnowledgeService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), "u-test")
		c.Next()
	})
	h := &KnowledgeHandler{kbService: &stubFolderKBService{}, kgService: kg}
	r.GET("/knowledge-bases/:id/knowledge", h.ListKnowledge)
	r.GET("/knowledge-bases/:id/knowledge/folders", h.ListKnowledgeFolders)
	return r
}

// The folder dimension is keyed off parameter presence, because an empty
// folder_path is a meaningful value (the knowledge base root) and must be
// distinguishable from "browse every folder".
func TestListKnowledge_FolderScopeFromQuery(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		wantPath  string
		wantScope types.KnowledgeFolderScope
	}{
		{"absent parameter keeps the flat listing", "", "", types.FolderScopeAny},
		{"empty parameter selects the root", "?folder_path=", "", types.FolderScopeExact},
		{"folder selects that folder only", "?folder_path=docs/spec", "docs/spec", types.FolderScopeExact},
		{"recursive selects the subtree", "?folder_path=docs&folder_recursive=true", "docs", types.FolderScopeSubtree},
		{"recursive false stays exact", "?folder_path=docs&folder_recursive=false", "docs", types.FolderScopeExact},
		{"path is normalized", "?folder_path=/docs//spec/", "docs/spec", types.FolderScopeExact},
		{"traversal cannot escape the root", "?folder_path=../../spec", "spec", types.FolderScopeExact},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kg := &stubFolderKGService{}
			router := newFolderRouter(kg)

			req := httptest.NewRequest(http.MethodGet, "/knowledge-bases/kb-1/knowledge"+tt.query, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
			}
			if kg.gotFilter.FolderPath != tt.wantPath {
				t.Fatalf("folder path = %q, want %q", kg.gotFilter.FolderPath, tt.wantPath)
			}
			if kg.gotFilter.FolderScope != tt.wantScope {
				t.Fatalf("folder scope = %q, want %q", kg.gotFilter.FolderScope, tt.wantScope)
			}
		})
	}
}

func TestListKnowledgeFolders_ReturnsTree(t *testing.T) {
	kg := &stubFolderKGService{
		tree: types.BuildKnowledgeFolderTree([]*types.KnowledgeFolderCount{
			{FolderPath: "", Count: 1},
			{FolderPath: "docs/spec", Count: 2},
		}),
	}
	router := newFolderRouter(kg)

	req := httptest.NewRequest(http.MethodGet, "/knowledge-bases/kb-1/knowledge/folders", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}

	var body struct {
		Success bool                      `json:"success"`
		Data    types.KnowledgeFolderTree `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v; body=%s", err, w.Body.String())
	}
	if !body.Success {
		t.Fatalf("success = false; body=%s", w.Body.String())
	}
	if body.Data.RootDocumentCount != 1 || body.Data.TotalDocumentCount != 3 {
		t.Fatalf("counts = root %d total %d, want 1 / 3",
			body.Data.RootDocumentCount, body.Data.TotalDocumentCount)
	}
	if len(body.Data.Folders) != 1 || body.Data.Folders[0].Path != "docs" {
		t.Fatalf("folders = %+v, want a single \"docs\" root folder", body.Data.Folders)
	}
	if len(body.Data.Folders[0].Children) != 1 || body.Data.Folders[0].Children[0].Path != "docs/spec" {
		t.Fatalf("children = %+v, want \"docs/spec\"", body.Data.Folders[0].Children)
	}
}

func newFolderDeleteRouter(
	userID string,
	kg interfaces.KnowledgeService,
	spaceRoles map[string]types.SpaceRole,
	enqueuer interfaces.TaskEnqueuer,
) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), userID)
		c.Next()
	})
	h := &KnowledgeHandler{
		kbService: &stubFolderKBService{
			kb: &types.KnowledgeBase{
				ID:        "kb-1",
				TenantID:  1,
				Type:      types.KnowledgeBaseTypeDocument,
				SpaceType: types.SpaceTypeDepartmentProject,
			},
		},
		kgService:          kg,
		spaceMemberService: &stubFolderSpaceMemberService{roles: spaceRoles},
		asynqClient:        enqueuer,
	}
	r.DELETE("/knowledge-bases/:id/knowledge/folders", h.DeleteKnowledgeFolder)
	return r
}

func TestDeleteKnowledgeFolder_SpaceRBACMatrix(t *testing.T) {
	roles := map[string]types.SpaceRole{
		"u-admin":       types.SpaceRoleSpaceAdmin,
		"u-editor":      types.SpaceRoleEditor,
		"u-contributor": types.SpaceRoleContributor,
		"u-viewer":      types.SpaceRoleViewer,
	}

	mixedDocs := []*types.Knowledge{
		{ID: "doc-1", TenantID: 1, KnowledgeBaseID: "kb-1", CreatorID: "u-contributor", FolderPath: "docs"},
		{ID: "doc-2", TenantID: 1, KnowledgeBaseID: "kb-1", CreatorID: "u-other", FolderPath: "docs/sub"},
	}
	ownDocs := []*types.Knowledge{
		{ID: "doc-1", TenantID: 1, KnowledgeBaseID: "kb-1", CreatorID: "u-contributor", FolderPath: "mine"},
		{ID: "doc-2", TenantID: 1, KnowledgeBaseID: "kb-1", CreatorID: "u-contributor", FolderPath: "mine/sub"},
	}

	cases := []struct {
		name         string
		userID       string
		folderPath   string
		docs         []*types.Knowledge
		wantStatus   int
		wantEnqueued int
	}{
		{"space admin deletes mixed folder", "u-admin", "docs", mixedDocs, http.StatusOK, 2},
		{"editor deletes mixed folder", "u-editor", "docs", mixedDocs, http.StatusOK, 2},
		{"contributor deletes own-only folder", "u-contributor", "mine", ownDocs, http.StatusOK, 2},
		{"contributor blocked on mixed-ownership folder", "u-contributor", "docs", mixedDocs, http.StatusForbidden, 0},
		{"viewer blocked even on empty folder", "u-viewer", "docs", nil, http.StatusForbidden, 0},
		{"non-member blocked", "u-stranger", "docs", ownDocs, http.StatusForbidden, 0},
		{"empty root folder path rejected", "u-admin", "", mixedDocs, http.StatusBadRequest, 0},
		{"slash-only root path rejected", "u-admin", "///", mixedDocs, http.StatusBadRequest, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kg := &stubFolderKGService{folderDocs: tc.docs}
			enq := &recordingDeleteTaskEnqueuer{}
			router := newFolderDeleteRouter(tc.userID, kg, roles, enq)

			bodyBytes, _ := json.Marshal(map[string]string{"folder_path": tc.folderPath})
			req := httptest.NewRequest(http.MethodDelete, "/knowledge-bases/kb-1/knowledge/folders", bytes.NewReader(bodyBytes))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", w.Code, tc.wantStatus, w.Body.String())
			}
			gotCount := 0
			for _, task := range enq.tasks {
				gotCount += len(task.KnowledgeIDs)
			}
			if gotCount != tc.wantEnqueued {
				t.Fatalf("enqueued docs = %d, want %d", gotCount, tc.wantEnqueued)
			}
		})
	}
}

func TestDeleteKnowledgeFolder_QueryParamAndBatchChunking(t *testing.T) {
	roles := map[string]types.SpaceRole{"u-admin": types.SpaceRoleSpaceAdmin}
	docs := make([]*types.Knowledge, 450)
	for i := range docs {
		docs[i] = &types.Knowledge{
			ID:              fmt.Sprintf("doc-%03d", i),
			TenantID:        1,
			KnowledgeBaseID: "kb-1",
			CreatorID:       "u-other",
			FolderPath:      "bulk/sub",
		}
	}
	kg := &stubFolderKGService{folderDocs: docs}
	enq := &recordingDeleteTaskEnqueuer{}
	router := newFolderDeleteRouter("u-admin", kg, roles, enq)

	// Send folder_path via query string without body.
	req := httptest.NewRequest(http.MethodDelete, "/knowledge-bases/kb-1/knowledge/folders?folder_path=/bulk//", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if kg.gotFolderPath != "bulk" {
		t.Fatalf("normalized folder path = %q, want %q", kg.gotFolderPath, "bulk")
	}
	if len(enq.tasks) != 3 {
		t.Fatalf("enqueued batch count = %d, want 3 (200+200+50)", len(enq.tasks))
	}
	if len(enq.tasks[0].KnowledgeIDs) != 200 || len(enq.tasks[1].KnowledgeIDs) != 200 || len(enq.tasks[2].KnowledgeIDs) != 50 {
		t.Fatalf("batch sizes = [%d, %d, %d], want [200, 200, 50]",
			len(enq.tasks[0].KnowledgeIDs), len(enq.tasks[1].KnowledgeIDs), len(enq.tasks[2].KnowledgeIDs))
	}

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			TaskID       string   `json:"task_id"`
			TaskIDs      []string `json:"task_ids"`
			DeletedCount int      `json:"deleted_count"`
			FolderPath   string   `json:"folder_path"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.Success || resp.Data.DeletedCount != 450 || len(resp.Data.TaskIDs) != 3 || resp.Data.FolderPath != "bulk" {
		t.Fatalf("unexpected response: %+v", resp)
	}
}
