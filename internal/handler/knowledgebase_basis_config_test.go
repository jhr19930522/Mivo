package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubBasisSpaceMemberService struct {
	interfaces.SpaceMemberService
	roles map[string]types.SpaceRole
}

func (s *stubBasisSpaceMemberService) GetMemberRole(
	_ context.Context, _ string, userID string,
) (types.SpaceRole, bool, error) {
	role, ok := s.roles[userID]
	return role, ok, nil
}

func (s *stubBasisSpaceMemberService) EnsureCreatorSpaceAdmin(
	_ context.Context, _, _ string,
) error {
	return nil
}

type stubBasisAuditLogService struct {
	interfaces.AuditLogService
	entries []*types.AuditLog
}

func (s *stubBasisAuditLogService) Log(_ context.Context, entry *types.AuditLog) error {
	if entry != nil {
		cp := *entry
		s.entries = append(s.entries, &cp)
	}
	return nil
}

type basisKBTestEnv struct {
	handler   *KnowledgeBaseHandler
	kbSvc     interfaces.KnowledgeBaseService
	basisRepo interfaces.ReportingBasisRepository
	audit     *stubBasisAuditLogService
	roles     map[string]types.SpaceRole
}

func newBasisKBTestEnv(t *testing.T) *basisKBTestEnv {
	t.Helper()
	db := mivosqlite.OpenInMemoryDB(t)
	kbRepo := repository.NewKnowledgeBaseRepository(db)
	kgRepo := repository.NewKnowledgeRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	basisRepo := repository.NewReportingBasisRepository(db)
	roles := map[string]types.SpaceRole{
		"u-admin":       types.SpaceRoleSpaceAdmin,
		"u-editor":      types.SpaceRoleEditor,
		"u-contributor": types.SpaceRoleContributor,
		"u-viewer":      types.SpaceRoleViewer,
	}
	spaceMembers := &stubBasisSpaceMemberService{roles: roles}
	audit := &stubBasisAuditLogService{}
	kbSvc := service.NewKnowledgeBaseService(
		kbRepo,
		kgRepo, chunkRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		audit,
		nil, nil,
		spaceMembers,
	)
	h := &KnowledgeBaseHandler{
		service:            kbSvc,
		spaceMemberService: spaceMembers,
	}
	return &basisKBTestEnv{
		handler:   h,
		kbSvc:     kbSvc,
		basisRepo: basisRepo,
		audit:     audit,
		roles:     roles,
	}
}

func (e *basisKBTestEnv) routerForUser(userID string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		ctx := context.WithValue(c.Request.Context(), types.TenantIDContextKey, uint64(1))
		ctx = context.WithValue(ctx, types.UserIDContextKey, userID)
		ctx = context.WithValue(ctx, types.TenantRoleContextKey, types.TenantRoleViewer)
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), userID)
		c.Next()
	})
	r.POST("/knowledge-bases", e.handler.CreateKnowledgeBase)
	r.GET("/knowledge-bases/:id", e.handler.GetKnowledgeBase)
	r.PUT("/knowledge-bases/:id", e.handler.UpdateKnowledgeBase)
	r.PATCH("/knowledge-bases/:id", e.handler.PatchKnowledgeBase)
	return r
}

func (e *basisKBTestEnv) doJSON(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodeKBData(t *testing.T, body []byte) types.KnowledgeBase {
	t.Helper()
	var resp struct {
		Success bool                `json:"success"`
		Data    types.KnowledgeBase `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &resp), "body=%s", string(body))
	require.True(t, resp.Success, "body=%s", string(body))
	return resp.Data
}

func TestKnowledgeBaseReportingBasisConfigCreateUpdatePatch(t *testing.T) {
	env := newBasisKBTestEnv(t)
	adminRouter := env.routerForUser("u-admin")

	// 1. POST create with standard role
	w := env.doJSON(adminRouter, http.MethodPost, "/knowledge-bases", `{
		"name": "监管标准口径库",
		"space_type": "department_project",
		"reporting_basis_config": {"role": "standard"}
	}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	created := decodeKBData(t, w.Body.Bytes())
	require.NotNil(t, created.ReportingBasisConfig)
	assert.Equal(t, types.BasisRoleStandard, created.ReportingBasisConfig.Role)

	// 2. POST create with invalid role -> 400
	w = env.doJSON(adminRouter, http.MethodPost, "/knowledge-bases", `{
		"name": "无效角色空间",
		"space_type": "department_project",
		"reporting_basis_config": {"role": "regulator"}
	}`)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	// 3. POST create with empty role clears to nil
	w = env.doJSON(adminRouter, http.MethodPost, "/knowledge-bases", `{
		"name": "普通文档空间",
		"space_type": "department_project",
		"reporting_basis_config": {"role": ""}
	}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	plain := decodeKBData(t, w.Body.Bytes())
	assert.Nil(t, plain.ReportingBasisConfig)

	// 4. PUT top-level reporting_basis_config sets role to bank and records changed_fields
	env.audit.entries = nil
	w = env.doJSON(adminRouter, http.MethodPut, "/knowledge-bases/"+created.ID, `{
		"name": "B-001 口径库",
		"description": "项目口径",
		"reporting_basis_config": {"role": "bank"}
	}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	updated := decodeKBData(t, w.Body.Bytes())
	require.NotNil(t, updated.ReportingBasisConfig)
	assert.Equal(t, types.BasisRoleBank, updated.ReportingBasisConfig.Role)
	require.Len(t, env.audit.entries, 1)
	assert.Contains(t, string(env.audit.entries[0].Details), "reporting_basis_config")

	// 5. PUT omitting reporting_basis_config leaves existing role intact (no change)
	env.audit.entries = nil
	w = env.doJSON(adminRouter, http.MethodPut, "/knowledge-bases/"+created.ID, `{
		"name": "B-001 口径库",
		"description": "保留口径角色"
	}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	kept := decodeKBData(t, w.Body.Bytes())
	require.NotNil(t, kept.ReportingBasisConfig)
	assert.Equal(t, types.BasisRoleBank, kept.ReportingBasisConfig.Role)
	require.Len(t, env.audit.entries, 1)
	assert.NotContains(t, string(env.audit.entries[0].Details), "reporting_basis_config")

	// 6. PUT inside config switches role to standard
	w = env.doJSON(adminRouter, http.MethodPut, "/knowledge-bases/"+created.ID, `{
		"name": "B-001 口径库",
		"config": {"reporting_basis_config": {"role": "standard"}}
	}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	insideCfg := decodeKBData(t, w.Body.Bytes())
	require.NotNil(t, insideCfg.ReportingBasisConfig)
	assert.Equal(t, types.BasisRoleStandard, insideCfg.ReportingBasisConfig.Role)

	// 7. PUT with empty role clears reporting_basis_config
	w = env.doJSON(adminRouter, http.MethodPut, "/knowledge-bases/"+created.ID, `{
		"name": "B-001 口径库",
		"reporting_basis_config": {"role": ""}
	}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	cleared := decodeKBData(t, w.Body.Bytes())
	assert.Nil(t, cleared.ReportingBasisConfig)

	// 8. PUT invalid role (both top-level and inside config) -> 400
	w = env.doJSON(adminRouter, http.MethodPut, "/knowledge-bases/"+created.ID, `{
		"name": "B-001 口径库",
		"reporting_basis_config": {"role": "invalid"}
	}`)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	w = env.doJSON(adminRouter, http.MethodPut, "/knowledge-bases/"+created.ID, `{
		"name": "B-001 口径库",
		"config": {"reporting_basis_config": {"role": "invalid"}}
	}`)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	// 9. PATCH sets role to bank, omits on another patch (kept), clears via {"role":""} and via null
	w = env.doJSON(adminRouter, http.MethodPatch, "/knowledge-bases/"+created.ID, `{
		"reporting_basis_config": {"role": "bank"}
	}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	patchedBank := decodeKBData(t, w.Body.Bytes())
	require.NotNil(t, patchedBank.ReportingBasisConfig)
	assert.Equal(t, types.BasisRoleBank, patchedBank.ReportingBasisConfig.Role)

	w = env.doJSON(adminRouter, http.MethodPatch, "/knowledge-bases/"+created.ID, `{
		"description": "仅改描述"
	}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	patchedKeep := decodeKBData(t, w.Body.Bytes())
	require.NotNil(t, patchedKeep.ReportingBasisConfig)
	assert.Equal(t, types.BasisRoleBank, patchedKeep.ReportingBasisConfig.Role)

	w = env.doJSON(adminRouter, http.MethodPatch, "/knowledge-bases/"+created.ID, `{
		"reporting_basis_config": {"role": ""}
	}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	patchedClearEmpty := decodeKBData(t, w.Body.Bytes())
	assert.Nil(t, patchedClearEmpty.ReportingBasisConfig)

	w = env.doJSON(adminRouter, http.MethodPatch, "/knowledge-bases/"+created.ID, `{
		"reporting_basis_config": {"role": "standard"}
	}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	patchedStd := decodeKBData(t, w.Body.Bytes())
	assert.Equal(t, types.BasisRoleStandard, patchedStd.ReportingBasisRole())

	w = env.doJSON(adminRouter, http.MethodPatch, "/knowledge-bases/"+created.ID, `{
		"reporting_basis_config": null
	}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Nil(t, decodeKBData(t, w.Body.Bytes()).ReportingBasisConfig)

	// 10. PATCH invalid role -> 400
	w = env.doJSON(adminRouter, http.MethodPatch, "/knowledge-bases/"+created.ID, `{
		"reporting_basis_config": {"role": "enterprise"}
	}`)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
}

func TestKnowledgeBaseReportingBasisConfigRBACAndSourceBankIsolation(t *testing.T) {
	env := newBasisKBTestEnv(t)
	adminRouter := env.routerForUser("u-admin")

	// Create a bank-role Space and register a confidential SpaceSourceBank row (synthetic data only).
	w := env.doJSON(adminRouter, http.MethodPost, "/knowledge-bases", `{
		"name": "B-002 银行口径库",
		"space_type": "department_project",
		"reporting_basis_config": {"role": "bank"}
	}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	kb := decodeKBData(t, w.Body.Bytes())

	require.NoError(t, env.basisRepo.UpsertSourceBank(context.Background(), &types.SpaceSourceBank{
		KnowledgeBaseID: kb.ID,
		TenantID:        1,
		RealName:        "示例银行",
		Aliases:         types.StringSliceJSON{"示例商行", "示例易贷"},
	}))

	// Non-Space-Admin roles must get 403 Forbidden on both PUT and PATCH.
	for _, userID := range []string{"u-editor", "u-contributor", "u-viewer"} {
		r := env.routerForUser(userID)
		wPut := env.doJSON(r, http.MethodPut, "/knowledge-bases/"+kb.ID, `{
			"name": "B-002 银行口径库",
			"reporting_basis_config": {"role": "standard"}
		}`)
		assert.Equal(t, http.StatusForbidden, wPut.Code, "PUT for %s: %s", userID, wPut.Body.String())

		wPatch := env.doJSON(r, http.MethodPatch, "/knowledge-bases/"+kb.ID, `{
			"reporting_basis_config": {"role": "standard"}
		}`)
		assert.Equal(t, http.StatusForbidden, wPatch.Code, "PATCH for %s: %s", userID, wPatch.Body.String())
	}

	// ADR-0009: GET / PUT / PATCH KB responses must NEVER expose SpaceSourceBank fields or real bank names.
	assertNoSourceBankLeak := func(label string, raw string) {
		t.Helper()
		assert.NotContains(t, raw, "示例银行", "%s leaked real bank name", label)
		assert.NotContains(t, raw, "示例商行", "%s leaked bank alias", label)
		assert.NotContains(t, raw, "source_bank", "%s leaked source_bank key", label)
		assert.NotContains(t, raw, "real_name", "%s leaked real_name key", label)
	}

	// Viewer GET
	wGet := env.doJSON(env.routerForUser("u-viewer"), http.MethodGet, "/knowledge-bases/"+kb.ID, "")
	require.Equal(t, http.StatusOK, wGet.Code, wGet.Body.String())
	assertNoSourceBankLeak("GET (viewer)", wGet.Body.String())

	// Space Admin PUT
	wPut := env.doJSON(adminRouter, http.MethodPut, "/knowledge-bases/"+kb.ID, `{
		"name": "B-002 银行口径库",
		"reporting_basis_config": {"role": "bank"}
	}`)
	require.Equal(t, http.StatusOK, wPut.Code, wPut.Body.String())
	assertNoSourceBankLeak("PUT (admin)", wPut.Body.String())

	// Space Admin PATCH
	wPatch := env.doJSON(adminRouter, http.MethodPatch, "/knowledge-bases/"+kb.ID, `{
		"description": "更新描述"
	}`)
	require.Equal(t, http.StatusOK, wPatch.Code, wPatch.Body.String())
	assertNoSourceBankLeak("PATCH (admin)", wPatch.Body.String())
}

func TestKnowledgeBaseServiceRejectsInvalidReportingBasisRole(t *testing.T) {
	env := newBasisKBTestEnv(t)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "u-admin")

	_, err := env.kbSvc.CreateKnowledgeBase(ctx, &types.KnowledgeBase{
		Name:                 "非法角色测试",
		SpaceType:            types.SpaceTypeDepartmentProject,
		ReportingBasisConfig: &types.ReportingBasisConfig{Role: "invalid"},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "reporting_basis_config.role")

	kb, err := env.kbSvc.CreateKnowledgeBase(ctx, &types.KnowledgeBase{
		Name:                 "合法空间",
		SpaceType:            types.SpaceTypeDepartmentProject,
		ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleStandard},
	})
	require.NoError(t, err)
	require.NotNil(t, kb.ReportingBasisConfig)
	assert.Equal(t, types.BasisRoleStandard, kb.ReportingBasisConfig.Role)

	_, err = env.kbSvc.UpdateKnowledgeBase(ctx, kb.ID, kb.Name, kb.Description, &types.KnowledgeBaseConfig{
		ChunkingConfig:       kb.ChunkingConfig,
		ReportingBasisConfig: &types.ReportingBasisConfig{Role: "bad_role"},
	}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "reporting_basis_config.role")
}
