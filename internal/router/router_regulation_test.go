package router

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type regulationRouterEnv struct {
	engine          *gin.Engine
	db              *gorm.DB
	queue           *recordingTaskEnqueuer
	kbRepo          interfaces.KnowledgeBaseRepository
	kgRepo          interfaces.KnowledgeRepository
	chunkRepo       interfaces.ChunkRepository
	regRepo         interfaces.RegulationRepository
	spaceSvc        interfaces.SpaceMemberService
	kbSvc           interfaces.KnowledgeBaseService
	regTaskHandler  interfaces.TaskHandler
	postProcessTask interfaces.TaskHandler
}

func newRegulationRouterEnv(t *testing.T) *regulationRouterEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := "file:" + uuid.New().String() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	require.NoError(t, db.AutoMigrate(
		&types.User{},
		&types.KnowledgeBase{},
		&types.SpaceMember{},
		&types.Knowledge{},
		&types.Chunk{},
		&types.RegulationClause{},
		&types.SupersedeCandidate{},
	))

	for _, u := range []*types.User{
		{ID: "admin-1", Username: "Admin", Email: "admin@mivo.test", TenantID: 1, IsActive: true},
		{ID: "editor-1", Username: "Editor", Email: "editor@mivo.test", TenantID: 1, IsActive: true},
		{ID: "contrib-1", Username: "Contrib", Email: "contrib@mivo.test", TenantID: 1, IsActive: true},
		{ID: "viewer-1", Username: "Viewer", Email: "viewer@mivo.test", TenantID: 1, IsActive: true},
		{ID: "outsider-1", Username: "Outsider", Email: "outsider@mivo.test", TenantID: 1, IsActive: true},
	} {
		require.NoError(t, db.Create(u).Error)
	}

	queue := &recordingTaskEnqueuer{}
	kbRepo := apprepo.NewKnowledgeBaseRepository(db)
	spaceMemberRepo := apprepo.NewSpaceMemberRepository(db)
	userRepo := apprepo.NewUserRepository(db)
	kgRepo := apprepo.NewKnowledgeRepository(db)
	chunkRepo := apprepo.NewChunkRepository(db)
	regRepo := apprepo.NewRegulationRepository(db)

	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}

	spaceSvc := service.NewSpaceMemberService(spaceMemberRepo, kbRepo, userRepo, nil)
	kbSvc := service.NewKnowledgeBaseService(
		kbRepo, kgRepo, chunkRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		queue, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)
	kgSvc, err := service.NewKnowledgeService(
		cfg, kgRepo, nil, kbSvc, nil, nil, nil, chunkRepo, nil, nil,
		nil, nil, nil, nil, queue, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)
	require.NoError(t, err)
	if aware, ok := kgSvc.(interface {
		SetRegulationRepository(interfaces.RegulationRepository)
	}); ok {
		aware.SetRegulationRepository(regRepo)
	}

	regSvc := regulation.NewService(regRepo, kgRepo, chunkRepo, kbSvc, nil, nil, spaceSvc)
	regTaskHandler := service.NewKnowledgeRegulationService(kbSvc, kgSvc, kgRepo, chunkRepo, regRepo, nil, queue, nil)
	postProcessTask := service.NewKnowledgePostProcessService(kgRepo, kbSvc, nil, chunkRepo, queue, nil, nil, nil)

	kbHandler := handler.NewKnowledgeBaseHandler(cfg, kbSvc, kgSvc, nil, nil, queue, nil, nil, nil, nil, nil, spaceSvc)
	kgHandler := handler.NewKnowledgeHandler(cfg, kgSvc, kbSvc, nil, nil, nil, nil, nil, queue, nil, nil, spaceSvc)
	regHandler := handler.NewRegulationHandler(regSvc)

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
		ctx = context.WithValue(ctx, types.TenantRoleContextKey, role)
		ctx = context.WithValue(ctx, types.UserIDContextKey, uid)
		ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: 1, Name: "Mivo Bank"})
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), uid)
		c.Next()
	})

	v1 := r.Group("/api/v1")
	RegisterKnowledgeBaseRoutes(v1, kbHandler, guards)
	RegisterKnowledgeRoutes(v1, kgHandler, guards)
	RegisterRegulationRoutes(v1, regHandler, guards)

	return &regulationRouterEnv{
		engine:          r,
		db:              db,
		queue:           queue,
		kbRepo:          kbRepo,
		kgRepo:          kgRepo,
		chunkRepo:       chunkRepo,
		regRepo:         regRepo,
		spaceSvc:        spaceSvc,
		kbSvc:           kbSvc,
		regTaskHandler:  regTaskHandler,
		postProcessTask: postProcessTask,
	}
}

func (e *regulationRouterEnv) doJSON(t *testing.T, method, path, userID string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(body))
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User", userID)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func (e *regulationRouterEnv) seedRegulationSpace(t *testing.T, id string, regEnabled bool, scheduleMode types.IndexScheduleMode) *types.KnowledgeBase {
	t.Helper()
	kb := &types.KnowledgeBase{
		ID:                id,
		TenantID:          1,
		Name:              "合规制度库-" + id,
		Type:              types.KnowledgeBaseTypeDocument,
		SpaceType:         types.SpaceTypeDepartmentProject,
		CreatorID:         "admin-1",
		IndexScheduleMode: scheduleMode,
		IndexCronExpr:     "0 2 * * *",
		RegulationConfig:  &types.RegulationConfig{Enabled: regEnabled},
	}
	if scheduleMode != types.IndexScheduleModeCron {
		kb.IndexCronExpr = ""
	}
	kb.EnsureDefaults()
	require.NoError(t, e.db.Create(kb).Error)

	members := []types.SpaceMember{
		{SpaceID: kb.ID, UserID: "admin-1", Role: types.SpaceRoleSpaceAdmin},
		{SpaceID: kb.ID, UserID: "editor-1", Role: types.SpaceRoleEditor},
		{SpaceID: kb.ID, UserID: "contrib-1", Role: types.SpaceRoleContributor},
		{SpaceID: kb.ID, UserID: "viewer-1", Role: types.SpaceRoleViewer},
	}
	for i := range members {
		require.NoError(t, e.db.Create(&members[i]).Error)
	}
	return kb
}

func TestSpaceRegulationModeToggleAndBackfillEndToEnd(t *testing.T) {
	env := newRegulationRouterEnv(t)
	space := env.seedRegulationSpace(t, "space-reg-toggle", false, types.IndexScheduleModeCron)
	otherSpace := env.seedRegulationSpace(t, "space-other", true, types.IndexScheduleModeRealtime)

	// Non-Space-Admin (Editor / Contributor / Viewer) CANNOT toggle Regulation Mode.
	for _, userID := range []string{"editor-1", "contrib-1", "viewer-1", "outsider-1"} {
		rec := env.doJSON(t, http.MethodPatch, "/api/v1/knowledge-bases/"+space.ID, userID, map[string]any{
			"regulation_config": map[string]any{"enabled": true},
		})
		assert.Equal(t, http.StatusForbidden, rec.Code, "user %s must be denied toggling Regulation Mode", userID)
	}
	assert.Empty(t, env.queue.TasksByType(types.TypeRegulationBackfill))

	// Seed two completed Documents in space (old + new version) and one in otherSpace.
	docOld := &types.Knowledge{
		ID:              "doc-v1",
		TenantID:        1,
		KnowledgeBaseID: space.ID,
		CreatorID:       "editor-1",
		Type:            "file",
		Title:           "533-商业银行合规风险管理指引（2019修订）",
		FileName:        "533-银监发〔2006〕9号 商业银行合规风险管理指引（2019修订）.pdf",
		FilePath:        "local://v1.pdf",
		FileHash:        "hash-v1",
		ParseStatus:     types.ParseStatusCompleted,
		EnableStatus:    "enabled",
		CreatedAt:       time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	docNew := &types.Knowledge{
		ID:              "doc-v2",
		TenantID:        1,
		KnowledgeBaseID: space.ID,
		CreatorID:       "contrib-1",
		Type:            "file",
		Title:           "商业银行合规风险管理指引（2026版）",
		FileName:        "金发〔2025〕20号 商业银行合规风险管理指引（2026版）.pdf",
		FilePath:        "local://v2.pdf",
		FileHash:        "hash-v2",
		ParseStatus:     types.ParseStatusCompleted,
		EnableStatus:    "enabled",
		CreatedAt:       time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	docOtherSpace := &types.Knowledge{
		ID:              "doc-other",
		TenantID:        1,
		KnowledgeBaseID: otherSpace.ID,
		CreatorID:       "admin-1",
		Title:           "商业银行合规风险管理指引（2019修订）",
		FileHash:        "hash-v1",
		ParseStatus:     types.ParseStatusCompleted,
		EnableStatus:    "enabled",
		CreatedAt:       time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	for _, d := range []*types.Knowledge{docOld, docNew, docOtherSpace} {
		require.NoError(t, env.db.Create(d).Error)
	}

	v1Text := `中国银行业监督管理委员会
银监发〔2006〕9号

第一章 总则

第一条 为规范商业银行合规风险管理，维护商业银行安全稳健运行，保障存款人和其他客户合法权益，促进银行业健康有序发展，根据有关法律法规制定本指引。

第二条 本指引所称合规，是指使商业银行的经营活动与法律、规则和准则相一致，防止因违规经营遭受监管处罚、重大财务损失或声誉损失，确保各项业务符合监管要求。

第三条 商业银行应建立与其经营范围、组织结构和业务规模相适应的合规风险管理体系，明确董事会、监事会、高级管理层以及合规管理部门在合规风险管理中的职责边界与报告路线。

第四条 商业银行董事会应对商业银行经营活动的合规性负最终责任，定期审议批准商业银行的合规政策并监督合规政策的实施，听取高级管理层关于合规风险管理情况的专项报告。

第五条 商业银行高级管理层应贯彻执行合规政策，确保发现违规事件时及时采取适当的纠正措施，并追究违规责任人的相应责任，持续完善合规风险监测与评估机制。

第六条 本指引自2019年3月1日起施行。`

	v2Text := `国家金融监督管理总局
金发〔2025〕20号

第一章 总则

第一条 为规范商业银行合规风险管理，维护商业银行安全稳健运行，保障存款人和其他客户合法权益，促进银行业健康有序发展，根据有关法律法规制定本指引。

第二条 本指引所称合规，是指使商业银行的经营活动与法律、规则和准则相一致，防止因违规经营遭受监管处罚、重大财务损失或声誉损失，确保各项业务符合监管要求。

第三条 商业银行应建立与其经营范围、组织结构和业务规模相适应的合规风险管理体系，明确董事会、监事会、高级管理层以及合规管理部门在合规风险管理中的职责边界与报告路线。

第四条 商业银行董事会应对商业银行经营活动的合规性负最终责任，定期审议批准商业银行的合规政策并监督合规政策的实施，听取高级管理层关于合规风险管理情况的专项报告。

第五条 商业银行应设立首席合规官并纳入高级管理人员序列，统筹推动全行合规管理体系建设、重大合规风险审查及监管沟通报告机制。

第六条 本指引自2099年1月1日起施行。`

	// Use compact chunk size so each article forms its own RegulationClause without coalescing.
	require.NoError(t, env.db.Model(&types.KnowledgeBase{}).Where("id = ?", space.ID).
		Update("chunking_config", types.ChunkingConfig{ChunkSize: 120, ChunkOverlap: 0}).Error)

	require.NoError(t, env.chunkRepo.CreateChunks(context.Background(), []*types.Chunk{
		{ID: "c-v1-1", TenantID: 1, KnowledgeBaseID: space.ID, KnowledgeID: docOld.ID, Content: v1Text, ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true},
		{ID: "c-v2-1", TenantID: 1, KnowledgeBaseID: space.ID, KnowledgeID: docNew.ID, Content: v2Text, ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true},
	}))

	// Space Admin enables Regulation Mode (OFF -> ON): persists config and enqueues regulation:backfill.
	rec := env.doJSON(t, http.MethodPatch, "/api/v1/knowledge-bases/"+space.ID, "admin-1", map[string]any{
		"regulation_config": map[string]any{"enabled": true},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	backfillTasks := env.queue.TasksByType(types.TypeRegulationBackfill)
	require.Len(t, backfillTasks, 1)

	// Re-sending enabled=true while already enabled must NOT enqueue another backfill.
	rec2 := env.doJSON(t, http.MethodPatch, "/api/v1/knowledge-bases/"+space.ID, "admin-1", map[string]any{
		"regulation_config": map[string]any{"enabled": true},
	})
	require.Equal(t, http.StatusOK, rec2.Code)
	assert.Len(t, env.queue.TasksByType(types.TypeRegulationBackfill), 1)

	// Execute regulation:backfill task.
	require.NoError(t, env.regTaskHandler.Handle(context.Background(), backfillTasks[0]))

	// Cron mode respected: no immediate TypeDocumentProcess bypass, rows marked pending_index for Cron window!
	assert.Empty(t, env.queue.TasksByType(types.TypeDocumentProcess), "cron-mode space must not bypass Cron window")
	var reloadedOld, reloadedNew types.Knowledge
	require.NoError(t, env.db.First(&reloadedOld, "id = ?", docOld.ID).Error)
	require.NoError(t, env.db.First(&reloadedNew, "id = ?", docNew.ID).Error)
	assert.Equal(t, types.ParseStatusPendingIndex, reloadedOld.ParseStatus)
	assert.Equal(t, types.ParseStatusPendingIndex, reloadedNew.ParseStatus)

	// Clauses were immediately synced during backfill!
	clausesV1, err := env.regRepo.ListClausesByKnowledge(context.Background(), docOld.ID)
	require.NoError(t, err)
	assert.NotEmpty(t, clausesV1)
	clausesV2, err := env.regRepo.ListClausesByKnowledge(context.Background(), docNew.ID)
	require.NoError(t, err)
	assert.NotEmpty(t, clausesV2)

	// Backfill enqueues regulation:metadata FIRST and defers regulation:supersede
	// until metadata extraction completes so effective_date is populated before ordering.
	metaTasks := env.queue.TasksByType(types.TypeRegulationMetadata)
	require.Len(t, metaTasks, 2)
	require.Empty(t, env.queue.TasksByType(types.TypeRegulationSupersede),
		"regulation:supersede must wait for regulation:metadata completion")

	// Run metadata extraction (no LLM configured — deterministic extractor must succeed!).
	for _, mt := range metaTasks {
		require.NoError(t, env.regTaskHandler.Handle(context.Background(), mt))
	}
	supersedeTasks := env.queue.TasksByType(types.TypeRegulationSupersede)
	require.Len(t, supersedeTasks, 2, "handleMetadata must chain regulation:supersede after persisting metadata")
	require.NoError(t, env.db.First(&reloadedOld, "id = ?", docOld.ID).Error)
	require.NoError(t, env.db.First(&reloadedNew, "id = ?", docNew.ID).Error)
	assert.Equal(t, "银监发〔2006〕9号", reloadedOld.DocNumber)
	assert.Equal(t, "中国银监会", reloadedOld.IssuingAuthority)
	require.NotNil(t, reloadedOld.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessEffective, *reloadedOld.EffectivenessStatus)

	assert.Equal(t, "金发〔2025〕20号", reloadedNew.DocNumber)
	assert.Equal(t, "国家金融监督管理总局", reloadedNew.IssuingAuthority)
	require.NotNil(t, reloadedNew.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessNotYetEffective, *reloadedNew.EffectivenessStatus)
	require.NotNil(t, reloadedNew.EffectivenessSource)
	assert.Equal(t, types.EffectivenessSourceDateRule, *reloadedNew.EffectivenessSource)

	// Run supersede detection: new version should pair with docOld (same Space only!).
	for _, st := range supersedeTasks {
		require.NoError(t, env.regTaskHandler.Handle(context.Background(), st))
	}
	cands, err := env.regRepo.ListSupersedeCandidatesByKB(context.Background(), space.ID, types.SupersedeStatePending)
	require.NoError(t, err)
	require.Len(t, cands, 1)
	assert.Equal(t, docNew.ID, cands[0].NewKnowledgeID)
	assert.Equal(t, docOld.ID, cands[0].OldKnowledgeID)
	assert.Equal(t, types.SupersedeKindNewVersion, cands[0].Kind)
}

func TestKnowledgePostProcessEnqueuesNonBlockingRegulationSidecars(t *testing.T) {
	env := newRegulationRouterEnv(t)
	space := env.seedRegulationSpace(t, "space-pp", true, types.IndexScheduleModeRealtime)

	summaryDisabled := false
	doc := &types.Knowledge{
		ID:              "doc-pp-1",
		TenantID:        1,
		KnowledgeBaseID: space.ID,
		ParseStatus:     types.ParseStatusProcessing,
		EnableStatus:    "enabled",
	}
	require.NoError(t, doc.SetProcessOverrides(&types.KnowledgeProcessOverrides{SummaryEnabled: &summaryDisabled}))
	require.NoError(t, env.db.Create(doc).Error)
	require.NoError(t, env.chunkRepo.CreateChunks(context.Background(), []*types.Chunk{
		{ID: "chunk-pp-1", TenantID: 1, KnowledgeBaseID: space.ID, KnowledgeID: doc.ID, Content: "第一条 正文内容", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true},
	}))

	payload, err := json.Marshal(types.KnowledgePostProcessPayload{
		TenantID:        1,
		KnowledgeBaseID: space.ID,
		KnowledgeID:     doc.ID,
		Attempt:         1,
	})
	require.NoError(t, err)
	require.NoError(t, env.postProcessTask.Handle(context.Background(), asynq.NewTask(types.TypeKnowledgePostProcess, payload)))

	// Document reaches completed immediately (sidecar tasks own no pending_subtasks slot).
	var reloaded types.Knowledge
	require.NoError(t, env.db.First(&reloaded, "id = ?", doc.ID).Error)
	assert.Equal(t, types.ParseStatusCompleted, reloaded.ParseStatus)

	metaTasks := env.queue.TasksByType(types.TypeRegulationMetadata)
	require.Len(t, metaTasks, 1)
	assert.Empty(t, env.queue.TasksByType(types.TypeRegulationSupersede),
		"post-process must defer regulation:supersede until regulation:metadata completes")

	require.NoError(t, env.regTaskHandler.Handle(context.Background(), metaTasks[0]))
	assert.Len(t, env.queue.TasksByType(types.TypeRegulationSupersede), 1)
}

func TestWave1RegulationRESTEndpoints_RBACAndContractShapes(t *testing.T) {
	env := newRegulationRouterEnv(t)
	space := env.seedRegulationSpace(t, "space-api", true, types.IndexScheduleModeRealtime)

	eff := types.EffectivenessEffective
	defSrc := types.EffectivenessSourceDefault
	docContrib := &types.Knowledge{
		ID:                  "doc-contrib",
		TenantID:            1,
		KnowledgeBaseID:     space.ID,
		CreatorID:           "contrib-1",
		Title:               "反洗钱操作规程（2020）",
		ParseStatus:         types.ParseStatusCompleted,
		EffectivenessStatus: &eff,
		EffectivenessSource: &defSrc,
	}
	docEditor := &types.Knowledge{
		ID:                  "doc-editor",
		TenantID:            1,
		KnowledgeBaseID:     space.ID,
		CreatorID:           "editor-1",
		Title:               "反洗钱操作规程（2025修订）",
		ParseStatus:         types.ParseStatusCompleted,
		EffectivenessStatus: &eff,
		EffectivenessSource: &defSrc,
	}
	docDup := &types.Knowledge{
		ID:                  "doc-dup",
		TenantID:            1,
		KnowledgeBaseID:     space.ID,
		CreatorID:           "editor-1",
		Title:               "反洗钱操作规程（2025修订）副本",
		ParseStatus:         types.ParseStatusCompleted,
		EffectivenessStatus: &eff,
		EffectivenessSource: &defSrc,
	}
	require.NoError(t, env.db.Create(docContrib).Error)
	require.NoError(t, env.db.Create(docEditor).Error)
	require.NoError(t, env.db.Create(docDup).Error)

	require.NoError(t, env.regRepo.UpsertClauses(context.Background(), docEditor.ID, []*types.RegulationClause{
		{
			TenantID:        1,
			KnowledgeBaseID: space.ID,
			KnowledgeID:     docEditor.ID,
			ClauseKey:       "a20",
			Label:           "第二十条",
			Breadcrumb:      "[《反洗钱操作规程》 > 第三章 > 第二十条]",
			Ordinal:         19,
			ContentHash:     "hash-a20",
		},
	}))
	require.NoError(t, env.chunkRepo.CreateChunks(context.Background(), []*types.Chunk{
		{
			ID:              "chunk-a20-1",
			TenantID:        1,
			KnowledgeBaseID: space.ID,
			KnowledgeID:     docEditor.ID,
			Content:         "第二十条 金融机构应当开展客户尽职调查。",
			ContextHeader:   "[《反洗钱操作规程》 > 第三章 > 第二十条]",
			ChunkIndex:      5,
			ChunkType:       types.ChunkTypeText,
			IsEnabled:       true,
			ClauseKey:       "a20",
		},
	}))

	candVer := &types.SupersedeCandidate{
		TenantID:        1,
		KnowledgeBaseID: space.ID,
		NewKnowledgeID:  docEditor.ID,
		OldKnowledgeID:  docContrib.ID,
		Kind:            types.SupersedeKindNewVersion,
		State:           types.SupersedeStatePending,
	}
	candDup := &types.SupersedeCandidate{
		TenantID:        1,
		KnowledgeBaseID: space.ID,
		NewKnowledgeID:  docDup.ID,
		OldKnowledgeID:  docEditor.ID,
		Kind:            types.SupersedeKindDuplicate,
		State:           types.SupersedeStatePending,
	}
	require.NoError(t, env.regRepo.UpsertSupersedeCandidate(context.Background(), candVer))
	require.NoError(t, env.regRepo.UpsertSupersedeCandidate(context.Background(), candDup))

	// === 1. PATCH /api/v1/knowledge/:id/regulation-metadata ===
	patchBody := map[string]any{
		"doc_number":           "银发〔2025〕10号",
		"issuing_authority":    "中国人民银行",
		"effective_date":       "2025-07-01",
		"effectiveness_status": "partially_amended",
		"business_lines":       []string{"反洗钱"},
	}

	// Viewer -> 403
	assert.Equal(t, http.StatusForbidden,
		env.doJSON(t, http.MethodPatch, "/api/v1/knowledge/"+docContrib.ID+"/regulation-metadata", "viewer-1", patchBody).Code)
	// Outsider -> 403
	assert.Equal(t, http.StatusForbidden,
		env.doJSON(t, http.MethodPatch, "/api/v1/knowledge/"+docContrib.ID+"/regulation-metadata", "outsider-1", patchBody).Code)
	// Contributor on OTHER's doc -> 403
	assert.Equal(t, http.StatusForbidden,
		env.doJSON(t, http.MethodPatch, "/api/v1/knowledge/"+docEditor.ID+"/regulation-metadata", "contrib-1", patchBody).Code)
	// Contributor on OWN doc -> 200
	rec := env.doJSON(t, http.MethodPatch, "/api/v1/knowledge/"+docContrib.ID+"/regulation-metadata", "contrib-1", patchBody)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var patchResp struct {
		Success bool            `json:"success"`
		Data    types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &patchResp))
	assert.True(t, patchResp.Success)
	assert.Equal(t, "银发〔2025〕10号", patchResp.Data.DocNumber)
	require.NotNil(t, patchResp.Data.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessPartiallyAmended, *patchResp.Data.EffectivenessStatus)
	require.NotNil(t, patchResp.Data.EffectivenessSource)
	assert.Equal(t, types.EffectivenessSourceManual, *patchResp.Data.EffectivenessSource)
	assert.Equal(t, types.RegulationMetaSourceManual, patchResp.Data.RegulationMetaSource["doc_number"])

	// Editor on Contributor's doc: clear effective_date with JSON null -> 200
	recClear := env.doJSON(t, http.MethodPatch, "/api/v1/knowledge/"+docContrib.ID+"/regulation-metadata", "editor-1", map[string]any{
		"effective_date": nil,
	})
	require.Equal(t, http.StatusOK, recClear.Code, recClear.Body.String())
	var clearResp struct {
		Success bool            `json:"success"`
		Data    types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recClear.Body.Bytes(), &clearResp))
	assert.True(t, clearResp.Success)
	assert.Nil(t, clearResp.Data.EffectiveDate)

	// Invalid enum & date -> 400
	assert.Equal(t, http.StatusBadRequest,
		env.doJSON(t, http.MethodPatch, "/api/v1/knowledge/"+docContrib.ID+"/regulation-metadata", "admin-1", map[string]any{
			"effectiveness_status": "bogus_status",
		}).Code)
	assert.Equal(t, http.StatusBadRequest,
		env.doJSON(t, http.MethodPatch, "/api/v1/knowledge/"+docContrib.ID+"/regulation-metadata", "admin-1", map[string]any{
			"effective_date": "2025-13-45",
		}).Code)

	// === 2. GET /api/v1/knowledge-bases/:id/supersede-candidates?state=pending ===
	assert.Equal(t, http.StatusForbidden,
		env.doJSON(t, http.MethodGet, "/api/v1/knowledge-bases/"+space.ID+"/supersede-candidates?state=pending", "outsider-1", nil).Code)

	recList := env.doJSON(t, http.MethodGet, "/api/v1/knowledge-bases/"+space.ID+"/supersede-candidates?state=pending", "viewer-1", nil)
	require.Equal(t, http.StatusOK, recList.Code, recList.Body.String())
	var listResp struct {
		Success bool                       `json:"success"`
		Data    []types.SupersedeCandidate `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recList.Body.Bytes(), &listResp))
	assert.True(t, listResp.Success)
	require.Len(t, listResp.Data, 2)
	titlesByID := map[string][2]string{}
	for _, item := range listResp.Data {
		titlesByID[item.ID] = [2]string{item.NewTitle, item.OldTitle}
	}
	assert.Equal(t, [2]string{"反洗钱操作规程（2025修订）", "反洗钱操作规程（2020）"}, titlesByID[candVer.ID])

	// === 3. POST /api/v1/supersede-candidates/:id/resolve ===
	// Viewer & Contributor MUST be rejected with 403!
	assert.Equal(t, http.StatusForbidden,
		env.doJSON(t, http.MethodPost, "/api/v1/supersede-candidates/"+candVer.ID+"/resolve", "viewer-1", map[string]any{"action": "mark_repealed"}).Code)
	assert.Equal(t, http.StatusForbidden,
		env.doJSON(t, http.MethodPost, "/api/v1/supersede-candidates/"+candVer.ID+"/resolve", "contrib-1", map[string]any{"action": "mark_repealed"}).Code)
	assert.Equal(t, http.StatusForbidden,
		env.doJSON(t, http.MethodPost, "/api/v1/supersede-candidates/"+candVer.ID+"/resolve", "outsider-1", map[string]any{"action": "dismiss"}).Code)

	// Reject mark_repealed on duplicate candidate -> 400
	assert.Equal(t, http.StatusBadRequest,
		env.doJSON(t, http.MethodPost, "/api/v1/supersede-candidates/"+candDup.ID+"/resolve", "editor-1", map[string]any{"action": "mark_repealed"}).Code)
	// Dismiss duplicate candidate as Editor -> 200
	recDup := env.doJSON(t, http.MethodPost, "/api/v1/supersede-candidates/"+candDup.ID+"/resolve", "editor-1", map[string]any{"action": "dismiss"})
	require.Equal(t, http.StatusOK, recDup.Code, recDup.Body.String())

	// Editor resolves new_version candidate with mark_repealed -> 200 & old doc becomes repealed (manual)
	recRes := env.doJSON(t, http.MethodPost, "/api/v1/supersede-candidates/"+candVer.ID+"/resolve", "editor-1", map[string]any{"action": "mark_repealed"})
	require.Equal(t, http.StatusOK, recRes.Code, recRes.Body.String())
	var resResp struct {
		Success bool                     `json:"success"`
		Data    types.SupersedeCandidate `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recRes.Body.Bytes(), &resResp))
	assert.True(t, resResp.Success)
	assert.Equal(t, types.SupersedeStateMarkedRepealed, resResp.Data.State)

	var reloadedOld types.Knowledge
	require.NoError(t, env.db.First(&reloadedOld, "id = ?", docContrib.ID).Error)
	require.NotNil(t, reloadedOld.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessRepealed, *reloadedOld.EffectivenessStatus)
	require.NotNil(t, reloadedOld.EffectivenessSource)
	assert.Equal(t, types.EffectivenessSourceManual, *reloadedOld.EffectivenessSource)

	// === 4. GET /api/v1/knowledge/:id/clauses/:clause_key ===
	assert.Equal(t, http.StatusForbidden,
		env.doJSON(t, http.MethodGet, "/api/v1/knowledge/"+docEditor.ID+"/clauses/a20", "outsider-1", nil).Code)
	assert.Equal(t, http.StatusNotFound,
		env.doJSON(t, http.MethodGet, "/api/v1/knowledge/"+docEditor.ID+"/clauses/a999", "viewer-1", nil).Code)

	recClause := env.doJSON(t, http.MethodGet, "/api/v1/knowledge/"+docEditor.ID+"/clauses/a20", "viewer-1", nil)
	require.Equal(t, http.StatusOK, recClause.Code, recClause.Body.String())
	var clauseResp struct {
		Success bool                         `json:"success"`
		Data    types.RegulationClauseDetail `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recClause.Body.Bytes(), &clauseResp))
	assert.True(t, clauseResp.Success)
	assert.Equal(t, docEditor.ID, clauseResp.Data.KnowledgeID)
	assert.Equal(t, space.ID, clauseResp.Data.KnowledgeBaseID)
	assert.Equal(t, "a20", clauseResp.Data.ClauseKey)
	assert.Equal(t, "第二十条", clauseResp.Data.Label)
	assert.Equal(t, "[《反洗钱操作规程》 > 第三章 > 第二十条]", clauseResp.Data.Breadcrumb)
	assert.Equal(t, 19, clauseResp.Data.Ordinal)
	require.Len(t, clauseResp.Data.Chunks, 1)
	assert.Equal(t, "chunk-a20-1", clauseResp.Data.Chunks[0].ID)
	assert.Equal(t, "第二十条 金融机构应当开展客户尽职调查。", clauseResp.Data.Chunks[0].Content)
	assert.Equal(t, "[《反洗钱操作规程》 > 第三章 > 第二十条]", clauseResp.Data.Chunks[0].ContextHeader)
}

func TestListKnowledgeRegulationFiltersMultiPage(t *testing.T) {
	env := newRegulationRouterEnv(t)
	space := env.seedRegulationSpace(t, "kb-reg-list", true, types.IndexScheduleModeRealtime)

	eff := types.EffectivenessEffective
	rep := types.EffectivenessRepealed
	amended := types.EffectivenessPartiallyAmended
	baseTime := time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)

	seedDoc := func(id, title string, minute int, status *types.EffectivenessStatus, lines []string) {
		doc := &types.Knowledge{
			ID:                  id,
			TenantID:            1,
			KnowledgeBaseID:     space.ID,
			CreatorID:           "admin-1",
			Type:                "file",
			Title:               title,
			FileName:            title + ".pdf",
			FileType:            "pdf",
			ParseStatus:         types.ParseStatusCompleted,
			EnableStatus:        "enabled",
			EffectivenessStatus: status,
			BusinessLines:       types.StringSliceJSON(lines),
			CreatedAt:           baseTime.Add(time.Duration(minute) * time.Minute),
			UpdatedAt:           baseTime.Add(time.Duration(minute) * time.Minute),
		}
		require.NoError(t, env.db.Create(doc).Error)
	}

	seedDoc("reg-doc-1", "信贷制度1", 1, &eff, []string{"信贷"})
	seedDoc("reg-doc-2", "信贷制度2", 2, &eff, []string{"信贷", "公司业务"})
	seedDoc("reg-doc-3", "支付制度3", 3, &eff, []string{"支付结算"})
	seedDoc("reg-doc-4", "信贷废止制度4", 4, &rep, []string{"信贷"})
	seedDoc("reg-doc-5", "信贷修订制度5", 5, &amended, []string{"信贷"})

	// Invalid effectiveness_status -> 400 Bad Request
	recBad := env.doJSON(t, http.MethodGet,
		"/api/v1/knowledge-bases/"+space.ID+"/knowledge?effectiveness_status=invalid", "viewer-1", nil)
	require.Equal(t, http.StatusBadRequest, recBad.Code, recBad.Body.String())

	// Multi-page filtered listing: effectiveness_status=effective & business_lines=信贷,支付结算 (3 total, page_size=2)
	type pageListResp struct {
		Success  bool              `json:"success"`
		Total    int64             `json:"total"`
		Page     int               `json:"page"`
		PageSize int               `json:"page_size"`
		Data     []types.Knowledge `json:"data"`
	}

	q1 := url.Values{}
	q1.Set("page", "1")
	q1.Set("page_size", "2")
	q1.Set("sort_by", "created_at")
	q1.Set("sort_order", "asc")
	q1.Set("effectiveness_status", "effective")
	q1.Set("business_lines", "信贷,支付结算")

	rec1 := env.doJSON(t, http.MethodGet, "/api/v1/knowledge-bases/"+space.ID+"/knowledge?"+q1.Encode(), "viewer-1", nil)
	require.Equal(t, http.StatusOK, rec1.Code, rec1.Body.String())
	var resp1 pageListResp
	require.NoError(t, json.Unmarshal(rec1.Body.Bytes(), &resp1))
	assert.True(t, resp1.Success)
	assert.Equal(t, int64(3), resp1.Total)
	require.Len(t, resp1.Data, 2)
	assert.Equal(t, []string{"reg-doc-1", "reg-doc-2"}, []string{resp1.Data[0].ID, resp1.Data[1].ID})

	q1.Set("page", "2")
	rec2 := env.doJSON(t, http.MethodGet, "/api/v1/knowledge-bases/"+space.ID+"/knowledge?"+q1.Encode(), "viewer-1", nil)
	require.Equal(t, http.StatusOK, rec2.Code, rec2.Body.String())
	var resp2 pageListResp
	require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &resp2))
	assert.True(t, resp2.Success)
	assert.Equal(t, int64(3), resp2.Total)
	require.Len(t, resp2.Data, 1)
	assert.Equal(t, "reg-doc-3", resp2.Data[0].ID)
}
