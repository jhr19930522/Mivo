package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/anonymize"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/application/service/basis"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

type stubPerSpaceRoleLookup struct {
	interfaces.SpaceMemberService
	// spaceID -> userID -> SpaceRole
	roles map[string]map[string]types.SpaceRole
}

func (s *stubPerSpaceRoleLookup) GetMemberRole(
	_ context.Context, spaceID, userID string,
) (types.SpaceRole, bool, error) {
	if m, ok := s.roles[spaceID]; ok {
		role, exists := m[userID]
		return role, exists, nil
	}
	return "", false, nil
}

type stubBasisKBService struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (s *stubBasisKBService) GetKnowledgeBaseByIDOnly(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if kb, ok := s.kbs[id]; ok {
		cp := *kb
		return &cp, nil
	}
	return nil, repository.ErrKnowledgeBaseNotFound
}

type stubBasisImportService struct {
	interfaces.BasisImportService
	jobs          map[string]*types.BasisImportJob
	lastUploadFn  string
	lastUploadLen int
	lastAppliedID string
}

func (s *stubBasisImportService) CreateImportFromUpload(
	_ context.Context, kbID, userID, fileName string, fileBytes []byte,
	target types.BasisImportTarget, _ types.ReportingSystemCode, _ string,
) (*types.BasisImportJob, error) {
	s.lastUploadFn = fileName
	s.lastUploadLen = len(fileBytes)
	job := &types.BasisImportJob{
		ID:              uuid.NewString(),
		TenantID:        1,
		KnowledgeBaseID: kbID,
		Source:          types.BasisImportSourceUpload,
		Target:          target,
		Status:          types.BasisImportStatusAwaitingReview,
		CreatedBy:       userID,
	}
	s.jobs[job.ID] = job
	return job, nil
}

func (s *stubBasisImportService) CreateImportFromKnowledge(
	_ context.Context, kbID, userID, knowledgeID string,
	target types.BasisImportTarget, _ types.ReportingSystemCode, _ string,
) (*types.BasisImportJob, error) {
	job := &types.BasisImportJob{
		ID:              uuid.NewString(),
		TenantID:        1,
		KnowledgeBaseID: kbID,
		Source:          types.BasisImportSourceKnowledge,
		KnowledgeID:     &knowledgeID,
		Target:          target,
		Status:          types.BasisImportStatusAwaitingReview,
		CreatedBy:       userID,
	}
	s.jobs[job.ID] = job
	return job, nil
}

func (s *stubBasisImportService) GetImportJob(_ context.Context, kbID, jobID string) (*types.BasisImportJob, error) {
	job, ok := s.jobs[jobID]
	if !ok || job.KnowledgeBaseID != kbID {
		return nil, repository.ErrBasisImportJobNotFound
	}
	return job, nil
}

func (s *stubBasisImportService) ListImportJobs(_ context.Context, kbID string, _ int) ([]*types.BasisImportJob, error) {
	out := []*types.BasisImportJob{}
	for _, j := range s.jobs {
		if j.KnowledgeBaseID == kbID {
			out = append(out, j)
		}
	}
	return out, nil
}

func (s *stubBasisImportService) UpdateImportPlan(
	_ context.Context, kbID, jobID string, _ *types.UpdateBasisImportPlanRequest,
) (*types.BasisImportJob, error) {
	job, ok := s.jobs[jobID]
	if !ok || job.KnowledgeBaseID != kbID {
		return nil, repository.ErrBasisImportJobNotFound
	}
	job.Status = types.BasisImportStatusAwaitingReview
	return job, nil
}

func (s *stubBasisImportService) ApplyImportJob(
	_ context.Context, kbID, jobID, _ string, _ *types.ApplyBasisImportRequest,
) (*types.BasisImportApplyResult, error) {
	job, ok := s.jobs[jobID]
	if !ok || job.KnowledgeBaseID != kbID {
		return nil, repository.ErrBasisImportJobNotFound
	}
	s.lastAppliedID = jobID
	job.Status = types.BasisImportStatusApplied
	return &types.BasisImportApplyResult{
		Target:        job.Target,
		TablesCount:   1,
		ItemsCount:    2,
		SegmentsCount: 1,
		MappingsCount: 1,
	}, nil
}

type reportingBasisHandlerEnv struct {
	handler    *ReportingBasisHandler
	basisRepo  interfaces.ReportingBasisRepository
	importSvc  *stubBasisImportService
	stdKB      *types.KnowledgeBase
	bankKB     *types.KnowledgeBase
	table      *types.ReportingTable
	item1      *types.ReportingItem
	item2      *types.ReportingItem
	stdDocID   string
	spaceRoles *stubPerSpaceRoleLookup
}

func newReportingBasisHandlerEnv(t *testing.T) *reportingBasisHandlerEnv {
	t.Helper()
	db := mivosqlite.OpenInMemoryDB(t)
	basisRepo := repository.NewReportingBasisRepository(db)
	anonSvc := service.NewAnonymizeService(basisRepo)
	basisSvc := basis.NewReportingBasisService(basisRepo, anonSvc)
	importSvc := &stubBasisImportService{jobs: map[string]*types.BasisImportJob{}}

	stdKB := &types.KnowledgeBase{
		ID:                   "kb-standard",
		Name:                 "监管标准口径库",
		TenantID:             1,
		Type:                 types.KnowledgeBaseTypeDocument,
		SpaceType:            types.SpaceTypeDepartmentProject,
		ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleStandard},
	}
	bankKB := &types.KnowledgeBase{
		ID:                   "kb-bank-01",
		Name:                 "B-001 银行口径库",
		TenantID:             1,
		Type:                 types.KnowledgeBaseTypeDocument,
		SpaceType:            types.SpaceTypeDepartmentProject,
		ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
	}

	spaceRoles := &stubPerSpaceRoleLookup{
		roles: map[string]map[string]types.SpaceRole{
			bankKB.ID: {
				"u-admin":       types.SpaceRoleSpaceAdmin,
				"u-editor":      types.SpaceRoleEditor,
				"u-contributor": types.SpaceRoleContributor,
				"u-viewer":      types.SpaceRoleViewer,
				"u-bank-only":   types.SpaceRoleViewer,
			},
			stdKB.ID: {
				"u-admin":       types.SpaceRoleSpaceAdmin,
				"u-editor":      types.SpaceRoleEditor,
				"u-contributor": types.SpaceRoleContributor,
				"u-viewer":      types.SpaceRoleViewer,
				// Note: "u-bank-only" intentionally has NO access to stdKB (Q-C test)
			},
		},
	}

	kbSvc := &stubBasisKBService{
		kbs: map[string]*types.KnowledgeBase{
			stdKB.ID:  stdKB,
			bankKB.ID: bankKB,
		},
	}

	ctx := context.Background()
	stdDocID := "doc-east5-xlsx"
	ver := &types.ReportingSystemVersion{
		TenantID:           1,
		KnowledgeBaseID:    stdKB.ID,
		SystemCode:         types.SystemCodeEAST,
		VersionLabel:       "EAST5.0",
		SourceKnowledgeIDs: types.StringSliceJSON{stdDocID},
	}
	require.NoError(t, basisRepo.UpsertSystemVersion(ctx, ver))

	tbl := &types.ReportingTable{
		TenantID:        1,
		KnowledgeBaseID: stdKB.ID,
		SystemVersionID: ver.ID,
		Code:            "DGXDFHZ",
		Name:            "对公信贷分户账",
		CollectionScope: "表内全部对公信贷业务",
		RegulatorNotes:  "按月全量报送",
		Frequency:       "月",
		LoadType:        "全量",
		Seq:             1,
		SourceAnchor:    &types.BasisSourceAnchor{KnowledgeID: stdDocID, Sheet: "目录", Row: 2},
	}
	require.NoError(t, basisRepo.UpsertTable(ctx, tbl))

	item1 := &types.ReportingItem{
		TenantID:        1,
		KnowledgeBaseID: stdKB.ID,
		Code:            "MXKMBH",
		Name:            "明细科目编号",
		NameEN:          "detail_subject_code",
		DataFormat:      "C..60",
		Definition:      "核算信贷资产的明细会计科目编号",
		FillingRule:     "须与总账会计科目完全一致",
		CodeValues:      "详见会计科目表",
		Seq:             1,
		SourceAnchor:    &types.BasisSourceAnchor{KnowledgeID: stdDocID, Sheet: "对公信贷分户账", Row: 6},
	}
	item2 := &types.ReportingItem{
		TenantID:        1,
		KnowledgeBaseID: stdKB.ID,
		Code:            "DKYE",
		Name:            "贷款余额",
		DataFormat:      "N(20,2)",
		Definition:      "期末贷款本金余额",
		IsFormula:       true,
		Formula:         "SUM(放款)-SUM(还款)",
		Seq:             2,
		SourceAnchor:    &types.BasisSourceAnchor{KnowledgeID: stdDocID, Sheet: "对公信贷分户账", Row: 7},
	}
	require.NoError(t, basisRepo.UpsertItems(ctx, tbl.ID, []*types.ReportingItem{item1, item2}))

	// Register confidential Source Bank (synthetic only, ADR-0009)
	require.NoError(t, basisRepo.UpsertSourceBank(ctx, &types.SpaceSourceBank{
		KnowledgeBaseID: bankKB.ID,
		TenantID:        1,
		RealName:        "示例商业银行",
		Aliases:         types.StringSliceJSON{"示例银行", "示例商行"},
	}))

	h := NewReportingBasisHandler(kbSvc, nil, spaceRoles, basisSvc, importSvc)
	return &reportingBasisHandlerEnv{
		handler:    h,
		basisRepo:  basisRepo,
		importSvc:  importSvc,
		stdKB:      stdKB,
		bankKB:     bankKB,
		table:      tbl,
		item1:      item1,
		item2:      item2,
		stdDocID:   stdDocID,
		spaceRoles: spaceRoles,
	}
}

func (e *reportingBasisHandlerEnv) routerFor(userID string, asMemberAPIKey bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		ctx := context.WithValue(c.Request.Context(), types.TenantIDContextKey, uint64(1))
		ctx = context.WithValue(ctx, types.UserIDContextKey, userID)
		ctx = context.WithValue(ctx, types.TenantRoleContextKey, types.TenantRoleViewer)
		if asMemberAPIKey {
			ctx = types.WithMemberAPIKeyScope(ctx, types.MemberAPIKeyScope{KeyID: 1, UserID: userID})
		}
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), userID)
		c.Next()
	})

	g := r.Group("/api/v1/knowledge-bases/:id/basis")
	{
		g.GET("/tree", e.handler.GetTree)
		g.GET("/tables/:tableId", e.handler.GetTableMatrix)
		g.GET("/tables/:tableId/versions", e.handler.ListTableVersions)
		g.POST("/tables/:tableId/drafts", e.handler.CreateDraft)
		g.PUT("/drafts/:bbId/segments", e.handler.UpsertSegment)
		g.PUT("/drafts/:bbId/segments/:segId", e.handler.UpsertSegment)
		g.DELETE("/drafts/:bbId/segments/:segId", e.handler.DeleteSegment)
		g.PUT("/drafts/:bbId/mappings", e.handler.UpsertMapping)
		g.PUT("/drafts/:bbId/mappings/:mapId", e.handler.UpsertMapping)
		g.POST("/drafts/:bbId/publish", e.handler.PublishDraft)
		g.POST("/imports", e.handler.CreateImport)
		g.GET("/imports", e.handler.ListImports)
		g.GET("/imports/:jobId", e.handler.GetImportJob)
		g.POST("/imports/:jobId/plan", e.handler.UpdateImportPlan)
		g.POST("/imports/:jobId/apply", e.handler.ApplyImportJob)
		g.GET("/tables/:tableId/export", e.handler.ExportTableWide)
		g.GET("/export", e.handler.ExportTablesWide)
		g.GET("/search", e.handler.Search)
		g.GET("/document-summaries", e.handler.GetDocumentSummaries)
	}
	return r
}

func doBasisJSON(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestReportingBasisHandler_RBACMatrixAnd409Conflicts(t *testing.T) {
	env := newReportingBasisHandlerEnv(t)

	adminR := env.routerFor("u-admin", false)
	editorR := env.routerFor("u-editor", false)
	contribR := env.routerFor("u-contributor", false)
	viewerR := env.routerFor("u-viewer", false)
	outsiderR := env.routerFor("u-outsider", false)
	apiKeyR := env.routerFor("u-admin", true)

	base := "/api/v1/knowledge-bases/" + env.bankKB.ID + "/basis"

	// 1. Member API Key & non-member are rejected (403) even on read endpoints.
	assert.Equal(t, http.StatusForbidden, doBasisJSON(apiKeyR, http.MethodGet, base+"/tree", "").Code)
	assert.Equal(t, http.StatusForbidden, doBasisJSON(outsiderR, http.MethodGet, base+"/tree", "").Code)

	// 2. Viewer+ can read tree, matrix, versions, search, document-summaries.
	for _, r := range []*gin.Engine{viewerR, contribR, editorR, adminR} {
		assert.Equal(t, http.StatusOK, doBasisJSON(r, http.MethodGet, base+"/tree", "").Code)
		assert.Equal(t, http.StatusOK, doBasisJSON(r, http.MethodGet, base+"/tables/"+env.table.ID, "").Code)
		assert.Equal(t, http.StatusOK, doBasisJSON(r, http.MethodGet, base+"/tables/"+env.table.ID+"/versions", "").Code)
		assert.Equal(t, http.StatusOK, doBasisJSON(r, http.MethodGet, base+"/search?q=明细科目", "").Code)
	}
	stdBase := "/api/v1/knowledge-bases/" + env.stdKB.ID + "/basis"
	wDocSum := doBasisJSON(viewerR, http.MethodGet, stdBase+"/document-summaries?knowledge_ids="+env.stdDocID, "")
	require.Equal(t, http.StatusOK, wDocSum.Code, wDocSum.Body.String())
	assert.Contains(t, wDocSum.Body.String(), "EAST5.0")

	// 3. CreateDraft: Viewer -> 403, Contributor -> 201, duplicate draft -> 409.
	assert.Equal(t, http.StatusForbidden, doBasisJSON(viewerR, http.MethodPost, base+"/tables/"+env.table.ID+"/drafts", `{}`).Code)

	wDraft := doBasisJSON(contribR, http.MethodPost, base+"/tables/"+env.table.ID+"/drafts", `{}`)
	require.Equal(t, http.StatusCreated, wDraft.Code, wDraft.Body.String())
	var draftResp struct {
		Success bool            `json:"success"`
		Data    types.BankBasis `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wDraft.Body.Bytes(), &draftResp))
	draftID := draftResp.Data.ID
	require.NotEmpty(t, draftID)

	// Second draft on same (kb, table) -> 409 Conflict
	assert.Equal(t, http.StatusConflict, doBasisJSON(editorR, http.MethodPost, base+"/tables/"+env.table.ID+"/drafts", `{}`).Code)

	// 4. UpsertSegment & UpsertMapping: Viewer -> 403, Contributor -> 200.
	segPayload := `{"seq":1,"name":"票据贴现","source_systems":"票据系统"}`
	assert.Equal(t, http.StatusForbidden, doBasisJSON(viewerR, http.MethodPut, base+"/drafts/"+draftID+"/segments", segPayload).Code)

	wSeg := doBasisJSON(contribR, http.MethodPut, base+"/drafts/"+draftID+"/segments", segPayload)
	require.Equal(t, http.StatusOK, wSeg.Code, wSeg.Body.String())
	var segResp struct {
		Data types.BasisSegment `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wSeg.Body.Bytes(), &segResp))
	segID := segResp.Data.ID
	require.NotEmpty(t, segID)

	mapPayload := `{"segment_id":"` + segID + `","reporting_item_id":"` + env.item1.ID + `","source_system":"核心系统","mapping_method":"direct","satisfaction":"full"}`
	assert.Equal(t, http.StatusForbidden, doBasisJSON(viewerR, http.MethodPut, base+"/drafts/"+draftID+"/mappings", mapPayload).Code)
	wMap := doBasisJSON(contribR, http.MethodPut, base+"/drafts/"+draftID+"/mappings", mapPayload)
	require.Equal(t, http.StatusOK, wMap.Code, wMap.Body.String())

	// 5. PublishDraft: Viewer -> 403, Contributor -> 403, Editor -> 200.
	pubPayload := `{"effective_from":"2025-01-01","change_note":"初版发布"}`
	assert.Equal(t, http.StatusForbidden, doBasisJSON(viewerR, http.MethodPost, base+"/drafts/"+draftID+"/publish", pubPayload).Code)
	assert.Equal(t, http.StatusForbidden, doBasisJSON(contribR, http.MethodPost, base+"/drafts/"+draftID+"/publish", pubPayload).Code)

	wPub := doBasisJSON(editorR, http.MethodPost, base+"/drafts/"+draftID+"/publish", pubPayload)
	require.Equal(t, http.StatusOK, wPub.Code, wPub.Body.String())

	// 6. Editing or deleting a published BankBasis returns HTTP 409 Conflict!
	assert.Equal(t, http.StatusConflict, doBasisJSON(adminR, http.MethodPut, base+"/drafts/"+draftID+"/segments/"+segID, segPayload).Code)
	assert.Equal(t, http.StatusConflict, doBasisJSON(adminR, http.MethodDelete, base+"/drafts/"+draftID+"/segments/"+segID, "").Code)
	assert.Equal(t, http.StatusConflict, doBasisJSON(adminR, http.MethodPut, base+"/drafts/"+draftID+"/mappings", mapPayload).Code)
	assert.Equal(t, http.StatusConflict, doBasisJSON(adminR, http.MethodPost, base+"/drafts/"+draftID+"/publish", pubPayload).Code)

	// 7. Create v2 draft and attempt overlapping publish -> 409 Conflict.
	wDraft2 := doBasisJSON(contribR, http.MethodPost, base+"/tables/"+env.table.ID+"/drafts", `{}`)
	require.Equal(t, http.StatusCreated, wDraft2.Code, wDraft2.Body.String())
	var draft2Resp struct {
		Data types.BankBasis `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wDraft2.Body.Bytes(), &draft2Resp))
	assert.Equal(t, http.StatusConflict, doBasisJSON(adminR, http.MethodPost, base+"/drafts/"+draft2Resp.Data.ID+"/publish", `{"effective_from":"2024-06-01","change_note":"overlap"}`).Code)

	// 8. Import endpoints RBAC: Viewer -> 403 on create/plan/apply, Contributor -> 201 create + 200 bank apply,
	//    but standard apply requires Editor+ (Contributor -> 403, Editor -> 200).
	assert.Equal(t, http.StatusForbidden, doBasisJSON(viewerR, http.MethodPost, base+"/imports", `{"knowledge_id":"doc-1","target":"bank"}`).Code)

	// Multipart upload import as Contributor
	var mpBuf bytes.Buffer
	mpWriter := multipart.NewWriter(&mpBuf)
	part, err := mpWriter.CreateFormFile("file", "sample.xlsx")
	require.NoError(t, err)
	_, err = part.Write([]byte("synthetic-xlsx-bytes"))
	require.NoError(t, err)
	require.NoError(t, mpWriter.WriteField("target", "bank"))
	require.NoError(t, mpWriter.Close())

	mpReq := httptest.NewRequest(http.MethodPost, base+"/imports", &mpBuf)
	mpReq.Header.Set("Content-Type", mpWriter.FormDataContentType())
	wMP := httptest.NewRecorder()
	contribR.ServeHTTP(wMP, mpReq)
	require.Equal(t, http.StatusCreated, wMP.Code, wMP.Body.String())
	assert.Equal(t, "sample.xlsx", env.importSvc.lastUploadFn)
	var bankJobResp struct {
		Data types.BasisImportJob `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wMP.Body.Bytes(), &bankJobResp))
	bankJobID := bankJobResp.Data.ID

	assert.Equal(t, http.StatusOK, doBasisJSON(viewerR, http.MethodGet, base+"/imports", "").Code)
	assert.Equal(t, http.StatusOK, doBasisJSON(viewerR, http.MethodGet, base+"/imports/"+bankJobID, "").Code)
	assert.Equal(t, http.StatusForbidden, doBasisJSON(viewerR, http.MethodPost, base+"/imports/"+bankJobID+"/plan", `{}`).Code)
	assert.Equal(t, http.StatusOK, doBasisJSON(contribR, http.MethodPost, base+"/imports/"+bankJobID+"/plan", `{"custom_terms":["示例系统"]}`).Code)
	assert.Equal(t, http.StatusForbidden, doBasisJSON(viewerR, http.MethodPost, base+"/imports/"+bankJobID+"/apply", `{}`).Code)
	assert.Equal(t, http.StatusOK, doBasisJSON(contribR, http.MethodPost, base+"/imports/"+bankJobID+"/apply", `{}`).Code)

	// Standard import apply: Contributor gets 403, Editor gets 200
	wStdJob := doBasisJSON(contribR, http.MethodPost, stdBase+"/imports", `{"knowledge_id":"doc-east5-xlsx","target":"standard"}`)
	require.Equal(t, http.StatusCreated, wStdJob.Code, wStdJob.Body.String())
	var stdJobResp struct {
		Data types.BasisImportJob `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wStdJob.Body.Bytes(), &stdJobResp))
	assert.Equal(t, http.StatusForbidden, doBasisJSON(contribR, http.MethodPost, stdBase+"/imports/"+stdJobResp.Data.ID+"/apply", `{}`).Code)
	assert.Equal(t, http.StatusOK, doBasisJSON(editorR, http.MethodPost, stdBase+"/imports/"+stdJobResp.Data.ID+"/apply", `{}`).Code)
}

func TestReportingBasisHandler_QCStandardSpaceRedaction(t *testing.T) {
	env := newReportingBasisHandlerEnv(t)

	// u-bank-only has Viewer on bankKB but NO access to stdKB (Q-C fail-closed).
	bankOnlyR := env.routerFor("u-bank-only", false)
	// u-viewer has Viewer on BOTH bankKB and stdKB.
	bothR := env.routerFor("u-viewer", false)

	path := "/api/v1/knowledge-bases/" + env.bankKB.ID + "/basis/tables/" + env.table.ID

	// Caller WITHOUT read permission on Standard Basis Space sees redacted standard basis.
	wDenied := doBasisJSON(bankOnlyR, http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, wDenied.Code, wDenied.Body.String())
	var deniedResp struct {
		Success bool                                 `json:"success"`
		Data    interfaces.ReportingBasisTableMatrix `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wDenied.Body.Bytes(), &deniedResp))
	assert.False(t, deniedResp.Data.StandardReadable)
	assert.Equal(t, "DGXDFHZ", deniedResp.Data.Table.Code)
	assert.Equal(t, "对公信贷分户账", deniedResp.Data.Table.Name)
	assert.Empty(t, deniedResp.Data.Table.CollectionScope)
	assert.Empty(t, deniedResp.Data.Table.RegulatorNotes)
	assert.Nil(t, deniedResp.Data.Table.SourceAnchor)
	require.Len(t, deniedResp.Data.Items, 2)
	assert.Equal(t, "MXKMBH", deniedResp.Data.Items[0].Code)
	assert.Equal(t, "明细科目编号", deniedResp.Data.Items[0].Name)
	assert.Empty(t, deniedResp.Data.Items[0].Definition)
	assert.Empty(t, deniedResp.Data.Items[0].FillingRule)
	assert.Empty(t, deniedResp.Data.Items[0].CodeValues)
	assert.Nil(t, deniedResp.Data.Items[0].SourceAnchor)

	// Caller WITH read permission on Standard Basis Space sees full Standard Basis.
	wAllowed := doBasisJSON(bothR, http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, wAllowed.Code, wAllowed.Body.String())
	var allowedResp struct {
		Success bool                                 `json:"success"`
		Data    interfaces.ReportingBasisTableMatrix `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wAllowed.Body.Bytes(), &allowedResp))
	assert.True(t, allowedResp.Data.StandardReadable)
	assert.Equal(t, "表内全部对公信贷业务", allowedResp.Data.Table.CollectionScope)
	require.Len(t, allowedResp.Data.Items, 2)
	assert.Equal(t, "核算信贷资产的明细会计科目编号", allowedResp.Data.Items[0].Definition)
	assert.Equal(t, "须与总账会计科目完全一致", allowedResp.Data.Items[0].FillingRule)
	assert.NotNil(t, allowedResp.Data.Items[0].SourceAnchor)
}

func TestReportingBasisHandler_WideExcelExportAnonymizesSourceBank(t *testing.T) {
	env := newReportingBasisHandlerEnv(t)
	editorR := env.routerFor("u-editor", false)
	viewerR := env.routerFor("u-viewer", false)

	base := "/api/v1/knowledge-bases/" + env.bankKB.ID + "/basis"

	// Create draft, add segment & mapping containing synthetic registered bank names, and publish.
	wDraft := doBasisJSON(editorR, http.MethodPost, base+"/tables/"+env.table.ID+"/drafts", `{}`)
	require.Equal(t, http.StatusCreated, wDraft.Code, wDraft.Body.String())
	var draftResp struct {
		Data types.BankBasis `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wDraft.Body.Bytes(), &draftResp))
	draftID := draftResp.Data.ID

	wSeg := doBasisJSON(editorR, http.MethodPut, base+"/drafts/"+draftID+"/segments", `{
		"seq": 1,
		"name": "示例银行贴现段",
		"collection_scope": "示例商业银行全部贴现台账",
		"filters": "示例商行剔除内部往来"
	}`)
	require.Equal(t, http.StatusOK, wSeg.Code, wSeg.Body.String())
	var segResp struct {
		Data types.BasisSegment `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wSeg.Body.Bytes(), &segResp))

	wMap := doBasisJSON(editorR, http.MethodPut, base+"/drafts/"+draftID+"/mappings", `{
		"segment_id": "`+segResp.Data.ID+`",
		"reporting_item_id": "`+env.item1.ID+`",
		"source_system": "示例银行票据系统",
		"screen": "台账明细",
		"screen_field": "科目号",
		"business_rule": "取示例商业银行贴现分户科目",
		"remarks": "示例商行核对通过",
		"mapping_method": "direct",
		"satisfaction": "full"
	}`)
	require.Equal(t, http.StatusOK, wMap.Code, wMap.Body.String())

	wPub := doBasisJSON(editorR, http.MethodPost, base+"/drafts/"+draftID+"/publish", `{
		"effective_from": "2025-01-01",
		"change_note": "发布测试"
	}`)
	require.Equal(t, http.StatusOK, wPub.Code, wPub.Body.String())

	// Single-table wide export
	wExp := doBasisJSON(viewerR, http.MethodGet, base+"/tables/"+env.table.ID+"/export?style=east_wide", "")
	require.Equal(t, http.StatusOK, wExp.Code, wExp.Body.String())
	assert.Equal(t, basisExcelContentType, wExp.Header().Get("Content-Type"))
	assert.Contains(t, wExp.Header().Get("Content-Disposition"), "attachment;")

	wb, err := excelize.OpenReader(bytes.NewReader(wExp.Body.Bytes()))
	require.NoError(t, err)
	defer func() { _ = wb.Close() }()

	foundReplacement := false
	for _, sheet := range wb.GetSheetList() {
		assert.NotContains(t, sheet, "示例商业银行")
		assert.NotContains(t, sheet, "示例银行")
		assert.NotContains(t, sheet, "示例商行")
		rows, rErr := wb.GetRows(sheet)
		require.NoError(t, rErr)
		for _, row := range rows {
			for _, cell := range row {
				assert.NotContains(t, cell, "示例商业银行", "exported xlsx leaked full bank name")
				assert.NotContains(t, cell, "示例银行", "exported xlsx leaked bank alias")
				assert.NotContains(t, cell, "示例商行", "exported xlsx leaked short bank alias")
				if strings.Contains(cell, anonymize.DefaultReplacement) {
					foundReplacement = true
				}
			}
		}
	}
	assert.True(t, foundReplacement, "expected anonymized replacement %q in exported xlsx", anonymize.DefaultReplacement)

	// Batch export + unsupported style -> 400
	wBatch := doBasisJSON(viewerR, http.MethodGet, base+"/export?table_ids="+env.table.ID+"&style=east_wide", "")
	require.Equal(t, http.StatusOK, wBatch.Code)
	assert.Equal(t, http.StatusBadRequest, doBasisJSON(viewerR, http.MethodGet, base+"/export?style=pdf", "").Code)
}

func TestWriteReportingBasisError_ImportSentinels(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{"missing labeling model (Q-A)", basis.ErrImportLabelingModelNotConfigured, http.StatusBadRequest},
		{"invalid import request", basis.ErrImportInvalidRequest, http.StatusBadRequest},
		{"invalid extraction plan", basis.ErrImportInvalidPlan, http.StatusBadRequest},
		{"job not ready", basis.ErrImportJobNotReady, http.StatusConflict},
		{"job not found", basis.ErrImportJobNotFound, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			r := gin.New()
			r.Use(middleware.ErrorHandler())
			r.GET("/probe", func(c *gin.Context) {
				writeReportingBasisError(c, tc.err)
			})
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/probe", nil))
			assert.Equal(t, tc.wantStatus, w.Code, w.Body.String())
		})
	}
}
