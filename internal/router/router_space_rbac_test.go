package router

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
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
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type spaceRBACNoopEnqueuer struct{}

func (spaceRBACNoopEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	return &asynq.TaskInfo{ID: "task-" + uuid.New().String(), Type: task.Type()}, nil
}

type spaceRBACKnowledgeService struct {
	interfaces.KnowledgeService
	docs map[string]*types.Knowledge
}

func (s *spaceRBACKnowledgeService) CreateKnowledgeFromManual(
	ctx context.Context, kbID string, payload *types.ManualKnowledgePayload, _ string,
) (*types.Knowledge, error) {
	uid, _ := types.UserIDFromContext(ctx)
	tid := types.MustTenantIDFromContext(ctx)
	doc := &types.Knowledge{
		ID:              "doc-" + uuid.New().String()[:8],
		TenantID:        tid,
		KnowledgeBaseID: kbID,
		CreatorID:       uid,
		Type:            types.KnowledgeTypeManual,
		Title:           payload.Title,
		FileName:        payload.Title + ".md",
		FileType:        types.KnowledgeTypeManual,
		FilePath:        "manual/" + payload.Title,
		ParseStatus:     types.ParseStatusCompleted,
		EnableStatus:    "enabled",
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}
	s.docs[doc.ID] = doc
	return doc, nil
}

func (s *spaceRBACKnowledgeService) GetKnowledgeByID(_ context.Context, id string) (*types.Knowledge, error) {
	doc, ok := s.docs[id]
	if !ok {
		return nil, apprepo.ErrKnowledgeNotFound
	}
	return doc, nil
}

func (s *spaceRBACKnowledgeService) GetKnowledgeByIDOnly(_ context.Context, id string) (*types.Knowledge, error) {
	doc, ok := s.docs[id]
	if !ok {
		return nil, apprepo.ErrKnowledgeNotFound
	}
	return doc, nil
}

func (s *spaceRBACKnowledgeService) GetKnowledgeBatch(_ context.Context, _ uint64, ids []string) ([]*types.Knowledge, error) {
	out := make([]*types.Knowledge, 0, len(ids))
	for _, id := range ids {
		if doc, ok := s.docs[id]; ok {
			out = append(out, doc)
		}
	}
	return out, nil
}

func (s *spaceRBACKnowledgeService) GetKnowledgeFile(_ context.Context, id string) (io.ReadCloser, string, error) {
	doc, ok := s.docs[id]
	if !ok {
		return nil, "", apprepo.ErrKnowledgeNotFound
	}
	name := doc.FileName
	if name == "" {
		name = doc.ID + ".txt"
	}
	return io.NopCloser(strings.NewReader("content-of-" + doc.ID)), name, nil
}

func (s *spaceRBACKnowledgeService) UpdateKnowledge(_ context.Context, updated *types.Knowledge) error {
	doc, ok := s.docs[updated.ID]
	if !ok {
		return apprepo.ErrKnowledgeNotFound
	}
	if updated.Title != "" {
		doc.Title = updated.Title
	}
	return nil
}

func (s *spaceRBACKnowledgeService) ReparseKnowledge(_ context.Context, id string, _ *types.KnowledgeProcessOverrides) (*types.Knowledge, error) {
	doc, ok := s.docs[id]
	if !ok {
		return nil, apprepo.ErrKnowledgeNotFound
	}
	return doc, nil
}

func (s *spaceRBACKnowledgeService) ListPagedKnowledgeByKnowledgeBaseID(
	_ context.Context, kbID string, page *types.Pagination, _ types.KnowledgeListFilter,
) (*types.PageResult, error) {
	var list []*types.Knowledge
	for _, doc := range s.docs {
		if doc.KnowledgeBaseID == kbID {
			list = append(list, doc)
		}
	}
	return types.NewPageResult(int64(len(list)), page, list), nil
}

type spaceRBACEnv struct {
	engine   *gin.Engine
	docs     map[string]*types.Knowledge
	kbRepo   interfaces.KnowledgeBaseRepository
	users    map[string]*types.User
	spaceSvc interfaces.SpaceMemberService
}

func newSpaceRBACEnv(t *testing.T) *spaceRBACEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.User{}, &types.TenantMember{}, &types.KnowledgeBase{}, &types.SpaceMember{}))

	users := map[string]*types.User{
		"owner":          {ID: "owner", Username: "Owner", Email: "owner@mivo.test", TenantID: 1, IsActive: true},
		"sysadmin":       {ID: "sysadmin", Username: "SysAdmin", Email: "sysadmin@mivo.test", TenantID: 1, IsActive: true, IsSystemAdmin: true, CanAccessAllTenants: true},
		"alice":          {ID: "alice", Username: "Alice", Email: "alice@mivo.test", TenantID: 1, IsActive: true},
		"bob":            {ID: "bob", Username: "Bob", Email: "bob@mivo.test", TenantID: 1, IsActive: true},
		"editor":         {ID: "editor", Username: "Ed", Email: "editor@mivo.test", TenantID: 1, IsActive: true},
		"contrib":        {ID: "contrib", Username: "Con", Email: "contrib@mivo.test", TenantID: 1, IsActive: true},
		"viewer":         {ID: "viewer", Username: "Vic", Email: "viewer@mivo.test", TenantID: 1, IsActive: true},
		"eve":            {ID: "eve", Username: "Eve", Email: "eve@mivo.test", TenantID: 1, IsActive: true},
		"removed-member": {ID: "removed-member", Username: "Removed", Email: "removed-member@mivo.test", TenantID: 1, IsActive: true},
		"foreign-user":   {ID: "foreign-user", Username: "Foreign", Email: "foreign@other-tenant.test", TenantID: 2, IsActive: true},
	}
	for _, u := range users {
		require.NoError(t, db.Create(u).Error)
	}
	tenantMembers := []*types.TenantMember{
		{TenantID: 1, UserID: "owner", Role: types.TenantRoleOwner, Status: types.TenantMemberStatusActive},
		{TenantID: 1, UserID: "sysadmin", Role: types.TenantRoleViewer, Status: types.TenantMemberStatusActive},
		{TenantID: 1, UserID: "alice", Role: types.TenantRoleContributor, Status: types.TenantMemberStatusActive},
		{TenantID: 1, UserID: "bob", Role: types.TenantRoleContributor, Status: types.TenantMemberStatusActive},
		{TenantID: 1, UserID: "editor", Role: types.TenantRoleContributor, Status: types.TenantMemberStatusActive},
		{TenantID: 1, UserID: "contrib", Role: types.TenantRoleContributor, Status: types.TenantMemberStatusActive},
		{TenantID: 1, UserID: "viewer", Role: types.TenantRoleViewer, Status: types.TenantMemberStatusActive},
		{TenantID: 1, UserID: "eve", Role: types.TenantRoleViewer, Status: types.TenantMemberStatusActive},
		{TenantID: 1, UserID: "removed-member", Role: types.TenantRoleViewer, Status: types.TenantMemberStatusSuspended},
		{TenantID: 2, UserID: "foreign-user", Role: types.TenantRoleOwner, Status: types.TenantMemberStatusActive},
	}
	for _, tm := range tenantMembers {
		require.NoError(t, db.Create(tm).Error)
	}

	kbRepo := apprepo.NewKnowledgeBaseRepository(db)
	spaceMemberRepo := apprepo.NewSpaceMemberRepository(db)
	userRepo := apprepo.NewUserRepository(db)
	tenantMemberRepo := apprepo.NewTenantMemberRepository(db)
	spaceSvc := service.NewSpaceMemberService(spaceMemberRepo, kbRepo, userRepo, tenantMemberRepo)

	// Minimal KB service backed by real SQLite kbRepo + real spaceSvc.
	kgRepo := apprepo.NewKnowledgeRepository(db)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}))
	kbSvc := service.NewKnowledgeBaseService(
		kbRepo, kgRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)

	docs := make(map[string]*types.Knowledge)
	kgSvc := &spaceRBACKnowledgeService{docs: docs}

	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}

	kbHandler := handler.NewKnowledgeBaseHandler(cfg, kbSvc, kgSvc, nil, nil, spaceRBACNoopEnqueuer{}, nil, nil, nil, nil, nil, spaceSvc)
	kgHandler := handler.NewKnowledgeHandler(cfg, kgSvc, kbSvc, nil, nil, nil, nil, nil, spaceRBACNoopEnqueuer{}, nil, nil, spaceSvc)
	spaceMemberHandler := handler.NewSpaceMemberHandler(spaceSvc)

	guards := newRBACGuards(cfg, kbHandler, nil, kgHandler, nil, nil, kbSvc, kgSvc, nil, nil, nil, spaceSvc)

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	// Test auth seam: caller identity supplied via X-Test-User and X-Test-Tenant-Role headers.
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
		if u := users[uid]; u != nil {
			ctx = context.WithValue(ctx, types.UserContextKey, u)
			if u.IsSystemAdmin {
				ctx = context.WithValue(ctx, types.SystemAdminContextKey, true)
			}
		}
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
	}
}

func (e *spaceRBACEnv) do(userID string, tenantRole types.TenantRole, method, path string, body any) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("X-Test-User", userID)
	if tenantRole != "" {
		req.Header.Set("X-Test-Tenant-Role", string(tenantRole))
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func TestSpaceCreationRequiresValidSpaceType(t *testing.T) {
	env := newSpaceRBACEnv(t)

	// Missing space_type -> 400
	rec := env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name": "Missing Type Space",
	})
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	// Invalid space_type -> 400
	rec = env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":       "Bad Type Space",
		"space_type": "team_space",
	})
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	// Valid space types -> 201 with space_type & my_role = space_admin
	for _, st := range []types.SpaceType{
		types.SpaceTypePublicPlaza,
		types.SpaceTypeDepartmentProject,
		types.SpaceTypePersonalVault,
	} {
		rec = env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
			"name":       "Space " + string(st),
			"space_type": st,
		})
		require.Equal(t, http.StatusCreated, rec.Code, "space_type=%s body=%s", st, rec.Body.String())
		var payload struct {
			Data struct {
				ID        string          `json:"id"`
				SpaceType types.SpaceType `json:"space_type"`
				MyRole    types.SpaceRole `json:"my_role"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
		require.Equal(t, st, payload.Data.SpaceType)
		require.Equal(t, types.SpaceRoleSpaceAdmin, payload.Data.MyRole)
	}
}

func TestDefaultSpacesProvisioningAndPersonalVaultIsolation(t *testing.T) {
	env := newSpaceRBACEnv(t)

	// Alice lists Spaces -> automatically receives Public Plaza (contributor) + isolated Personal Vault (space_admin)
	recAlice := env.do("alice", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge-bases", nil)
	require.Equal(t, http.StatusOK, recAlice.Code, recAlice.Body.String())

	var listResp struct {
		Data []struct {
			ID        string          `json:"id"`
			SpaceType types.SpaceType `json:"space_type"`
			MyRole    types.SpaceRole `json:"my_role"`
			CreatorID string          `json:"creator_id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recAlice.Body.Bytes(), &listResp))
	require.Len(t, listResp.Data, 2)

	var plazaID, aliceVaultID string
	for _, s := range listResp.Data {
		switch s.SpaceType {
		case types.SpaceTypePublicPlaza:
			plazaID = s.ID
			require.Equal(t, types.SpaceRoleContributor, s.MyRole)
		case types.SpaceTypePersonalVault:
			aliceVaultID = s.ID
			require.Equal(t, types.SpaceRoleSpaceAdmin, s.MyRole)
			require.Equal(t, "alice", s.CreatorID)
		}
	}
	require.NotEmpty(t, plazaID)
	require.NotEmpty(t, aliceVaultID)

	// Alice uploads a private document to her Personal Vault
	recUpload := env.do("alice", types.TenantRoleViewer, http.MethodPost, "/api/v1/knowledge-bases/"+aliceVaultID+"/knowledge/manual", map[string]any{
		"title":   "Alice Secret Draft",
		"content": "top secret",
		"status":  "draft",
	})
	require.Equal(t, http.StatusOK, recUpload.Code, recUpload.Body.String())
	var docResp struct {
		Data struct {
			ID        string `json:"id"`
			CreatorID string `json:"creator_id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recUpload.Body.Bytes(), &docResp))
	aliceSecretDocID := docResp.Data.ID
	require.Equal(t, "alice", docResp.Data.CreatorID)

	// Bob (as workspace Owner) lists Spaces -> gets SpaceRoleSpaceAdmin on default
	// Public Plaza (never orphaned) + Bob's own Vault, NEVER Alice's Vault.
	recBob := env.do("bob", types.TenantRoleOwner, http.MethodGet, "/api/v1/knowledge-bases", nil)
	require.Equal(t, http.StatusOK, recBob.Code, recBob.Body.String())
	var bobList struct {
		Data []struct {
			ID        string          `json:"id"`
			SpaceType types.SpaceType `json:"space_type"`
			MyRole    types.SpaceRole `json:"my_role"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recBob.Body.Bytes(), &bobList))
	require.Len(t, bobList.Data, 2)
	for _, s := range bobList.Data {
		require.NotEqual(t, aliceVaultID, s.ID, "Bob must never see Alice's Personal Vault")
		if s.SpaceType == types.SpaceTypePublicPlaza {
			require.Equal(t, plazaID, s.ID, "Bob must share the same Public Plaza")
			require.Equal(t, types.SpaceRoleSpaceAdmin, s.MyRole)
		}
	}

	// Regular Member Eve lists Spaces -> gets Contributor on shared Public Plaza + Eve's own Vault, NEVER Alice's Vault.
	recEve := env.do("eve", types.TenantRoleContributor, http.MethodGet, "/api/v1/knowledge-bases", nil)
	require.Equal(t, http.StatusOK, recEve.Code, recEve.Body.String())
	var eveList struct {
		Data []struct {
			ID        string          `json:"id"`
			SpaceType types.SpaceType `json:"space_type"`
			MyRole    types.SpaceRole `json:"my_role"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recEve.Body.Bytes(), &eveList))
	require.Len(t, eveList.Data, 2)
	for _, s := range eveList.Data {
		require.NotEqual(t, aliceVaultID, s.ID, "Eve must never see Alice's Personal Vault")
		if s.SpaceType == types.SpaceTypePublicPlaza {
			require.Equal(t, plazaID, s.ID, "Eve must share the same Public Plaza")
			require.Equal(t, types.SpaceRoleContributor, s.MyRole)
		}
	}

	// Bob attempting direct access to Alice's Personal Vault or its Document -> 403 Forbidden everywhere
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/knowledge-bases/" + aliceVaultID, nil},
		{http.MethodGet, "/api/v1/knowledge-bases/" + aliceVaultID + "/knowledge", nil},
		{http.MethodGet, "/api/v1/knowledge/" + aliceSecretDocID, nil},
		{http.MethodGet, "/api/v1/knowledge/" + aliceSecretDocID + "/preview", nil},
		{http.MethodGet, "/api/v1/knowledge/" + aliceSecretDocID + "/download", nil},
		{http.MethodPost, "/api/v1/knowledge-bases/" + aliceVaultID + "/knowledge/batch-download", map[string]any{"ids": []string{aliceSecretDocID}}},
		{http.MethodPost, "/api/v1/knowledge-bases/" + aliceVaultID + "/knowledge/manual", map[string]any{"title": "Intrude", "content": "x"}},
		{http.MethodDelete, "/api/v1/knowledge/" + aliceSecretDocID, nil},
	} {
		rec := env.do("bob", types.TenantRoleOwner, tc.method, tc.path, tc.body)
		require.Equal(t, http.StatusForbidden, rec.Code, "%s %s body=%s", tc.method, tc.path, rec.Body.String())
	}

	// Alice trying to add Bob as a member of her Personal Vault -> 400 Bad Request
	recAddVault := env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases/"+aliceVaultID+"/members", map[string]any{
		"user_id": "bob",
		"role":    types.SpaceRoleViewer,
	})
	require.Equal(t, http.StatusBadRequest, recAddVault.Code, recAddVault.Body.String())
}

func TestFourTierSpaceRBACMatrixAcrossDepartmentAndPublicPlaza(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	env := newSpaceRBACEnv(t)

	// 1. Alice creates a Department/Project Space (Alice becomes Space Admin)
	createRec := env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":       "Engineering Space",
		"space_type": types.SpaceTypeDepartmentProject,
	})
	require.Equal(t, http.StatusCreated, createRec.Code, createRec.Body.String())
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &created))
	deptID := created.Data.ID

	// 2. Space Admin Alice assigns Editor, Contributor, and Viewer roles
	for _, assign := range []struct {
		userID string
		role   types.SpaceRole
	}{
		{"editor", types.SpaceRoleEditor},
		{"contrib", types.SpaceRoleContributor},
		{"viewer", types.SpaceRoleViewer},
	} {
		rec := env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases/"+deptID+"/members", map[string]any{
			"user_id": assign.userID,
			"role":    assign.role,
		})
		require.Equal(t, http.StatusOK, rec.Code, "assign %s=%s body=%s", assign.userID, assign.role, rec.Body.String())
	}

	// Non-Space-Admin members cannot manage roles -> 403
	for _, actor := range []string{"editor", "contrib", "viewer", "eve"} {
		rec := env.do(actor, types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge-bases/"+deptID+"/members", map[string]any{
			"user_id": "bob",
			"role":    types.SpaceRoleViewer,
		})
		require.Equal(t, http.StatusForbidden, rec.Code, "actor=%s must not manage roles body=%s", actor, rec.Body.String())
	}

	// Alice uploads a doc placed inside a nested Folder ("arch/rfc") to prove no per-Folder read override
	aliceDoc := &types.Knowledge{
		ID:              "doc-alice",
		TenantID:        1,
		KnowledgeBaseID: deptID,
		CreatorID:       "alice",
		Type:            types.KnowledgeTypeManual,
		Title:           "Architecture RFC",
		FileName:        "rfc.md",
		FolderPath:      "arch/rfc",
		FilePath:        "stored/rfc.md",
		ParseStatus:     types.ParseStatusCompleted,
	}
	env.docs[aliceDoc.ID] = aliceDoc

	// 3. Outsider Eve (same tenant, even TenantRoleOwner!) gets 403 on ALL routes
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/knowledge-bases/" + deptID, nil},
		{http.MethodGet, "/api/v1/knowledge-bases/" + deptID + "/members", nil},
		{http.MethodGet, "/api/v1/knowledge/" + aliceDoc.ID, nil},
		{http.MethodGet, "/api/v1/knowledge/" + aliceDoc.ID + "/preview", nil},
		{http.MethodGet, "/api/v1/knowledge/" + aliceDoc.ID + "/download", nil},
		{http.MethodPost, "/api/v1/knowledge-bases/" + deptID + "/knowledge/batch-download", map[string]any{"ids": []string{aliceDoc.ID}}},
		{http.MethodPost, "/api/v1/knowledge-bases/" + deptID + "/knowledge/manual", map[string]any{"title": "Sneak", "content": "x"}},
		{http.MethodPut, "/api/v1/knowledge/" + aliceDoc.ID, map[string]any{"title": "Hacked"}},
		{http.MethodDelete, "/api/v1/knowledge/" + aliceDoc.ID, nil},
	} {
		rec := env.do("eve", types.TenantRoleOwner, tc.method, tc.path, tc.body)
		require.Equal(t, http.StatusForbidden, rec.Code, "outsider eve %s %s body=%s", tc.method, tc.path, rec.Body.String())
	}

	// 4. Viewer: can read, preview, single-download, batch-download; 403 on upload/edit/delete
	require.Equal(t, http.StatusOK, env.do("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge-bases/"+deptID, nil).Code)
	require.Equal(t, http.StatusOK, env.do("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/"+aliceDoc.ID+"/preview", nil).Code)

	dlRec := env.do("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/"+aliceDoc.ID+"/download", nil)
	require.Equal(t, http.StatusOK, dlRec.Code, dlRec.Body.String())
	require.Equal(t, "content-of-doc-alice", dlRec.Body.String())

	bdlRec := env.do("viewer", types.TenantRoleViewer, http.MethodPost, "/api/v1/knowledge-bases/"+deptID+"/knowledge/batch-download", map[string]any{
		"ids": []string{aliceDoc.ID},
	})
	require.Equal(t, http.StatusOK, bdlRec.Code, bdlRec.Body.String())
	zr, err := zip.NewReader(bytes.NewReader(bdlRec.Body.Bytes()), int64(bdlRec.Body.Len()))
	require.NoError(t, err)
	require.Len(t, zr.File, 1)

	require.Equal(t, http.StatusForbidden, env.do("viewer", types.TenantRoleViewer, http.MethodPost, "/api/v1/knowledge-bases/"+deptID+"/knowledge/manual", map[string]any{"title": "No", "content": "x"}).Code)
	require.Equal(t, http.StatusForbidden, env.do("viewer", types.TenantRoleViewer, http.MethodPut, "/api/v1/knowledge/"+aliceDoc.ID, map[string]any{"title": "No"}).Code)
	require.Equal(t, http.StatusForbidden, env.do("viewer", types.TenantRoleViewer, http.MethodDelete, "/api/v1/knowledge/"+aliceDoc.ID, nil).Code)
	require.Equal(t, http.StatusForbidden, env.do("viewer", types.TenantRoleViewer, http.MethodPost, "/api/v1/knowledge/batch-delete", map[string]any{"kb_id": deptID, "ids": []string{aliceDoc.ID}}).Code)

	// 5. Contributor: can upload, edit/delete OWN doc; 403 on colleague's doc (single & batch) & Space settings
	contribUpload := env.do("contrib", types.TenantRoleViewer, http.MethodPost, "/api/v1/knowledge-bases/"+deptID+"/knowledge/manual", map[string]any{
		"title":   "Contrib Note",
		"content": "hello",
	})
	require.Equal(t, http.StatusOK, contribUpload.Code, contribUpload.Body.String())
	var cDocResp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(contribUpload.Body.Bytes(), &cDocResp))
	contribDocID := cDocResp.Data.ID

	// Contributor can edit & delete own doc
	require.Equal(t, http.StatusOK, env.do("contrib", types.TenantRoleViewer, http.MethodPut, "/api/v1/knowledge/"+contribDocID, map[string]any{"title": "Contrib Note v2"}).Code)
	require.Equal(t, http.StatusOK, env.do("contrib", types.TenantRoleViewer, http.MethodDelete, "/api/v1/knowledge/"+contribDocID, nil).Code)
	require.Equal(t, http.StatusOK, env.do("contrib", types.TenantRoleViewer, http.MethodPost, "/api/v1/knowledge/batch-delete", map[string]any{"kb_id": deptID, "ids": []string{contribDocID}}).Code)

	// Contributor CANNOT edit, reparse, delete, or batch-delete Alice's doc -> 403
	require.Equal(t, http.StatusForbidden, env.do("contrib", types.TenantRoleOwner, http.MethodPut, "/api/v1/knowledge/"+aliceDoc.ID, map[string]any{"title": "Nope"}).Code)
	require.Equal(t, http.StatusForbidden, env.do("contrib", types.TenantRoleOwner, http.MethodDelete, "/api/v1/knowledge/"+aliceDoc.ID, nil).Code)
	require.Equal(t, http.StatusForbidden, env.do("contrib", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge/"+aliceDoc.ID+"/reparse", nil).Code)
	require.Equal(t, http.StatusForbidden, env.do("contrib", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge/batch-delete", map[string]any{"kb_id": deptID, "ids": []string{contribDocID, aliceDoc.ID}}).Code)
	require.Equal(t, http.StatusForbidden, env.do("contrib", types.TenantRoleOwner, http.MethodPut, "/api/v1/knowledge-bases/"+deptID, map[string]any{"name": "Renamed"}).Code)

	// 6. Editor: can edit & delete colleague's doc (Alice's doc AND Contrib's doc), but CANNOT update/delete Space settings -> 403
	require.Equal(t, http.StatusOK, env.do("editor", types.TenantRoleViewer, http.MethodPut, "/api/v1/knowledge/"+aliceDoc.ID, map[string]any{"title": "Editor Updated RFC"}).Code)
	require.Equal(t, http.StatusOK, env.do("editor", types.TenantRoleViewer, http.MethodDelete, "/api/v1/knowledge/"+aliceDoc.ID, nil).Code)
	require.Equal(t, http.StatusOK, env.do("editor", types.TenantRoleViewer, http.MethodPost, "/api/v1/knowledge/batch-delete", map[string]any{"kb_id": deptID, "ids": []string{aliceDoc.ID, contribDocID}}).Code)
	require.Equal(t, http.StatusForbidden, env.do("editor", types.TenantRoleOwner, http.MethodPut, "/api/v1/knowledge-bases/"+deptID, map[string]any{"name": "Editor Rename"}).Code)

	// 7. Space Admin Alice: can update Space settings & update/remove member roles, cannot remove last Space Admin
	require.Equal(t, http.StatusOK, env.do("alice", types.TenantRoleContributor, http.MethodPut, "/api/v1/knowledge-bases/"+deptID, map[string]any{"name": "Engineering Space v2"}).Code)
	require.Equal(t, http.StatusOK, env.do("alice", types.TenantRoleContributor, http.MethodPut, "/api/v1/knowledge-bases/"+deptID+"/members/viewer", map[string]any{"role": types.SpaceRoleContributor}).Code)
	require.Equal(t, http.StatusBadRequest, env.do("alice", types.TenantRoleContributor, http.MethodDelete, "/api/v1/knowledge-bases/"+deptID+"/members/alice", nil).Code)
	require.Equal(t, http.StatusOK, env.do("alice", types.TenantRoleContributor, http.MethodDelete, "/api/v1/knowledge-bases/"+deptID+"/members/viewer", nil).Code)

	// Removed viewer is now denied read access -> 403
	require.Equal(t, http.StatusForbidden, env.do("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge-bases/"+deptID, nil).Code)
}

func TestPublicPlazaAutomaticContributorOwnershipGuard(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	env := newSpaceRBACEnv(t)

	// Trigger default Space provisioning for Alice and Bob via list.
	rec := env.do("alice", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge-bases", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	bobListRec := env.do("bob", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge-bases", nil)
	require.Equal(t, http.StatusOK, bobListRec.Code, bobListRec.Body.String())

	var listResp struct {
		Data []struct {
			ID        string          `json:"id"`
			SpaceType types.SpaceType `json:"space_type"`
			MyRole    types.SpaceRole `json:"my_role"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
	var plazaID string
	for _, s := range listResp.Data {
		if s.SpaceType == types.SpaceTypePublicPlaza {
			plazaID = s.ID
			require.Equal(t, types.SpaceRoleContributor, s.MyRole)
		}
	}
	require.NotEmpty(t, plazaID)

	// Both Alice and Bob upload documents to Public Plaza (even with TenantRoleViewer).
	upload := func(user, title string) string {
		r := env.do(user, types.TenantRoleViewer, http.MethodPost, "/api/v1/knowledge-bases/"+plazaID+"/knowledge/manual", map[string]any{
			"title":   title,
			"content": "body",
		})
		require.Equal(t, http.StatusOK, r.Code, "user=%s body=%s", user, r.Body.String())
		var out struct {
			Data struct {
				ID        string `json:"id"`
				CreatorID string `json:"creator_id"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &out))
		require.Equal(t, user, out.Data.CreatorID)
		return out.Data.ID
	}
	aliceDocID := upload("alice", "Alice Plaza Doc")
	bobDocID := upload("bob", "Bob Plaza Doc")

	// Bob can read, preview, download, and batch-download Alice's Public Plaza doc.
	require.Equal(t, http.StatusOK, env.do("bob", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/"+aliceDocID, nil).Code)
	require.Equal(t, http.StatusOK, env.do("bob", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/"+aliceDocID+"/preview", nil).Code)
	require.Equal(t, http.StatusOK, env.do("bob", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/"+aliceDocID+"/download", nil).Code)
	require.Equal(t, http.StatusOK, env.do("bob", types.TenantRoleViewer, http.MethodPost, "/api/v1/knowledge-bases/"+plazaID+"/knowledge/batch-download", map[string]any{"ids": []string{aliceDocID, bobDocID}}).Code)

	// Bob can edit and delete his OWN Public Plaza doc.
	require.Equal(t, http.StatusOK, env.do("bob", types.TenantRoleViewer, http.MethodPut, "/api/v1/knowledge/"+bobDocID, map[string]any{"title": "Bob Updated"}).Code)
	require.Equal(t, http.StatusOK, env.do("bob", types.TenantRoleViewer, http.MethodDelete, "/api/v1/knowledge/"+bobDocID, nil).Code)

	// Bob CANNOT edit, reparse, delete, or batch-delete Alice's Public Plaza doc -> 403 Forbidden.
	require.Equal(t, http.StatusForbidden, env.do("bob", types.TenantRoleOwner, http.MethodPut, "/api/v1/knowledge/"+aliceDocID, map[string]any{"title": "Hijack"}).Code)
	require.Equal(t, http.StatusForbidden, env.do("bob", types.TenantRoleOwner, http.MethodDelete, "/api/v1/knowledge/"+aliceDocID, nil).Code)
	require.Equal(t, http.StatusForbidden, env.do("bob", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge/"+aliceDocID+"/reparse", nil).Code)
	require.Equal(t, http.StatusForbidden, env.do("bob", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge/batch-delete", map[string]any{"kb_id": plazaID, "ids": []string{bobDocID, aliceDocID}}).Code)

	// Bob (Contributor in Public Plaza) cannot change Public Plaza settings or manage members -> 403.
	require.Equal(t, http.StatusForbidden, env.do("bob", types.TenantRoleOwner, http.MethodPut, "/api/v1/knowledge-bases/"+plazaID, map[string]any{"name": "Renamed Plaza"}).Code)
	require.Equal(t, http.StatusForbidden, env.do("bob", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge-bases/"+plazaID+"/members", map[string]any{"user_id": "eve", "role": types.SpaceRoleSpaceAdmin}).Code)
}

func TestDefaultPublicPlazaWorkspaceOwnerAndSystemAdminNotOrphaned(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	env := newSpaceRBACEnv(t)

	// 1. Regular Member (bob) triggers initial default Public Plaza creation first (CreatorID == "").
	//    Bob must be enrolled strictly as Contributor.
	bobList := env.do("bob", types.TenantRoleContributor, http.MethodGet, "/api/v1/knowledge-bases", nil)
	require.Equal(t, http.StatusOK, bobList.Code, bobList.Body.String())
	var bobSpaces struct {
		Data []struct {
			ID        string          `json:"id"`
			SpaceType types.SpaceType `json:"space_type"`
			MyRole    types.SpaceRole `json:"my_role"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(bobList.Body.Bytes(), &bobSpaces))
	var plazaID, bobVaultID string
	for _, s := range bobSpaces.Data {
		switch s.SpaceType {
		case types.SpaceTypePublicPlaza:
			plazaID = s.ID
			require.Equal(t, types.SpaceRoleContributor, s.MyRole)
		case types.SpaceTypePersonalVault:
			bobVaultID = s.ID
		}
	}
	require.NotEmpty(t, plazaID)
	require.NotEmpty(t, bobVaultID)

	// Bob also creates an unjoined Department/Project Space (owner is NOT a member).
	createDept := env.do("bob", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":       "Bob Secret Project",
		"space_type": types.SpaceTypeDepartmentProject,
	})
	require.Equal(t, http.StatusCreated, createDept.Code, createDept.Body.String())
	var deptResp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createDept.Body.Bytes(), &deptResp))
	deptID := deptResp.Data.ID

	// Regular Member (bob) gets 403 on Space Admin settings & member management on Public Plaza.
	require.Equal(t, http.StatusForbidden, env.do("bob", types.TenantRoleContributor, http.MethodPatch, "/api/v1/knowledge-bases/"+plazaID, map[string]any{
		"external_api_enabled": true,
	}).Code)
	require.Equal(t, http.StatusForbidden, env.do("bob", types.TenantRoleContributor, http.MethodPut, "/api/v1/knowledge-bases/"+plazaID, map[string]any{
		"name":                "Public Plaza",
		"auto_tag_enabled":    true,
		"index_schedule_mode": "cron",
		"index_cron_expr":     "0 2 * * *",
	}).Code)
	require.Equal(t, http.StatusForbidden, env.do("bob", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases/"+plazaID+"/members", map[string]any{
		"user_id": "eve",
		"role":    types.SpaceRoleEditor,
	}).Code)

	// 2. Workspace Owner ("owner") lists Spaces -> automatically enrolled as SpaceRoleSpaceAdmin on default Public Plaza!
	ownerList := env.do("owner", types.TenantRoleOwner, http.MethodGet, "/api/v1/knowledge-bases", nil)
	require.Equal(t, http.StatusOK, ownerList.Code, ownerList.Body.String())
	var ownerSpaces struct {
		Data []struct {
			ID        string          `json:"id"`
			SpaceType types.SpaceType `json:"space_type"`
			MyRole    types.SpaceRole `json:"my_role"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(ownerList.Body.Bytes(), &ownerSpaces))
	var ownerPlazaRole types.SpaceRole
	for _, s := range ownerSpaces.Data {
		if s.ID == plazaID {
			ownerPlazaRole = s.MyRole
		}
		require.NotEqual(t, bobVaultID, s.ID, "workspace owner must never see Bob's Personal Vault")
		require.NotEqual(t, deptID, s.ID, "workspace owner must never see unjoined Department/Project Space")
	}
	require.Equal(t, types.SpaceRoleSpaceAdmin, ownerPlazaRole, "workspace owner must hold space_admin on default Public Plaza")

	// Workspace Owner can toggle External API Exposure, AI Auto-Tagging, Cron scheduling, and Space Member Roles on default Public Plaza!
	recExt := env.do("owner", types.TenantRoleOwner, http.MethodPatch, "/api/v1/knowledge-bases/"+plazaID, map[string]any{
		"external_api_enabled": true,
	})
	require.Equal(t, http.StatusOK, recExt.Code, recExt.Body.String())

	recSettings := env.do("owner", types.TenantRoleOwner, http.MethodPut, "/api/v1/knowledge-bases/"+plazaID, map[string]any{
		"name":                 "Public Plaza",
		"description":          "Company-wide knowledge",
		"external_api_enabled": true,
		"auto_tag_enabled":     true,
		"index_schedule_mode":  "cron",
		"index_cron_expr":      "0 2 * * *",
	})
	require.Equal(t, http.StatusOK, recSettings.Code, recSettings.Body.String())

	recMember := env.do("owner", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge-bases/"+plazaID+"/members", map[string]any{
		"user_id": "eve",
		"role":    types.SpaceRoleEditor,
	})
	require.Equal(t, http.StatusOK, recMember.Code, recMember.Body.String())

	// Workspace Owner STILL gets 403 on Bob's Personal Vault and unjoined Department/Project Space!
	require.Equal(t, http.StatusForbidden, env.do("owner", types.TenantRoleOwner, http.MethodGet, "/api/v1/knowledge-bases/"+bobVaultID, nil).Code)
	require.Equal(t, http.StatusForbidden, env.do("owner", types.TenantRoleOwner, http.MethodGet, "/api/v1/knowledge-bases/"+deptID, nil).Code)

	// 3. System Admin ("sysadmin" with CanAccessAllTenants=true) also holds SpaceRoleSpaceAdmin on default Public Plaza
	//    while remaining strictly blocked from Bob's Personal Vault and unjoined Department/Project Space.
	sysList := env.do("sysadmin", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge-bases", nil)
	require.Equal(t, http.StatusOK, sysList.Code, sysList.Body.String())
	var sysSpaces struct {
		Data []struct {
			ID     string          `json:"id"`
			MyRole types.SpaceRole `json:"my_role"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(sysList.Body.Bytes(), &sysSpaces))
	var sysPlazaRole types.SpaceRole
	for _, s := range sysSpaces.Data {
		if s.ID == plazaID {
			sysPlazaRole = s.MyRole
		}
	}
	require.Equal(t, types.SpaceRoleSpaceAdmin, sysPlazaRole, "System Admin must hold space_admin on default Public Plaza")
	require.Equal(t, http.StatusOK, env.do("sysadmin", types.TenantRoleViewer, http.MethodPatch, "/api/v1/knowledge-bases/"+plazaID, map[string]any{
		"external_api_enabled": false,
	}).Code)
	require.Equal(t, http.StatusForbidden, env.do("sysadmin", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge-bases/"+bobVaultID, nil).Code)
	require.Equal(t, http.StatusForbidden, env.do("sysadmin", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge-bases/"+deptID, nil).Code)
}

func TestSpaceMemberUpsertRejectsForeignTenantUsersUniformly(t *testing.T) {
	env := newSpaceRBACEnv(t)

	// Alice creates a Department/Project Space in tenant 1.
	createRec := env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":       "Tenant 1 Engineering",
		"space_type": types.SpaceTypeDepartmentProject,
	})
	require.Equal(t, http.StatusCreated, createRec.Code, createRec.Body.String())
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &created))
	deptID := created.Data.ID

	// Attempting to add a foreign-tenant user by user_id or email must return 404
	// with the EXACT same error payload as a nonexistent user (preventing enumeration)
	// and must insert ZERO rows in space_members.
	foreignByID := env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases/"+deptID+"/members", map[string]any{
		"user_id": "foreign-user",
		"role":    types.SpaceRoleViewer,
	})
	missingByID := env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases/"+deptID+"/members", map[string]any{
		"user_id": "does-not-exist",
		"role":    types.SpaceRoleViewer,
	})
	require.Equal(t, http.StatusNotFound, foreignByID.Code, foreignByID.Body.String())
	require.Equal(t, http.StatusNotFound, missingByID.Code, missingByID.Body.String())
	require.JSONEq(t, missingByID.Body.String(), foreignByID.Body.String(), "foreign user_id response must match missing user response")

	foreignByEmail := env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases/"+deptID+"/members", map[string]any{
		"email": "foreign@other-tenant.test",
		"role":  types.SpaceRoleViewer,
	})
	missingByEmail := env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases/"+deptID+"/members", map[string]any{
		"email": "ghost@mivo.test",
		"role":  types.SpaceRoleViewer,
	})
	require.Equal(t, http.StatusNotFound, foreignByEmail.Code, foreignByEmail.Body.String())
	require.Equal(t, http.StatusNotFound, missingByEmail.Code, missingByEmail.Body.String())
	require.JSONEq(t, missingByEmail.Body.String(), foreignByEmail.Body.String(), "foreign email response must match missing email response")

	// Inactive/removed workspace member in tenant 1 is also rejected uniformly with 404.
	inactiveByEmail := env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases/"+deptID+"/members", map[string]any{
		"email": "removed-member@mivo.test",
		"role":  types.SpaceRoleViewer,
	})
	require.Equal(t, http.StatusNotFound, inactiveByEmail.Code, inactiveByEmail.Body.String())
	require.JSONEq(t, missingByEmail.Body.String(), inactiveByEmail.Body.String())

	// Confirm foreign-user was NOT inserted into space_members.
	_, found, err := env.spaceSvc.GetMemberRole(context.Background(), deptID, "foreign-user")
	require.NoError(t, err)
	require.False(t, found, "foreign-tenant user must not exist in space_members")

	// Positive control: active same-tenant member succeeds.
	okRec := env.do("alice", types.TenantRoleContributor, http.MethodPost, "/api/v1/knowledge-bases/"+deptID+"/members", map[string]any{
		"email": "bob@mivo.test",
		"role":  types.SpaceRoleEditor,
	})
	require.Equal(t, http.StatusOK, okRec.Code, okRec.Body.String())
}
