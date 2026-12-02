package router

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type recordingTaskEnqueuer struct {
	mu    sync.Mutex
	tasks []*asynq.Task
}

func (q *recordingTaskEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.tasks = append(q.tasks, task)
	return &asynq.TaskInfo{ID: "task-" + uuid.New().String(), Type: task.Type()}, nil
}

func (q *recordingTaskEnqueuer) TasksByType(taskType string) []*asynq.Task {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]*asynq.Task, 0)
	for _, t := range q.tasks {
		if t.Type() == taskType {
			out = append(out, t)
		}
	}
	return out
}

func (q *recordingTaskEnqueuer) Reset() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.tasks = nil
}

type autoTagBackfillEnv struct {
	engine       *gin.Engine
	db           *gorm.DB
	queue        *recordingTaskEnqueuer
	kbRepo       interfaces.KnowledgeBaseRepository
	kgRepo       interfaces.KnowledgeRepository
	tagRepo      interfaces.KnowledgeTagRepository
	chunkRepo    interfaces.ChunkRepository
	dictRepo     interfaces.GlobalTagDictionaryRepository
	tagDictSvc   interfaces.TagDictionaryService
	spaceSvc     interfaces.SpaceMemberService
	kbSvc        interfaces.KnowledgeBaseService
	backfillTask interfaces.TaskHandler
	autoTagTask  interfaces.TaskHandler
}

func newAutoTagBackfillEnv(t *testing.T) *autoTagBackfillEnv {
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
		&types.KnowledgeTag{},
		&types.KnowledgeTagRelation{},
		&types.GlobalTagDictionaryEntry{},
		&types.SystemSetting{},
	))

	for _, u := range []*types.User{
		{ID: "sysadmin", Username: "Admin", Email: "admin@mivo.test", TenantID: 1, IsActive: true, IsSystemAdmin: true},
		{ID: "alice", Username: "Alice", Email: "alice@mivo.test", TenantID: 1, IsActive: true},
		{ID: "editor", Username: "Ed", Email: "editor@mivo.test", TenantID: 1, IsActive: true},
		{ID: "viewer", Username: "Vic", Email: "viewer@mivo.test", TenantID: 1, IsActive: true},
	} {
		require.NoError(t, db.Create(u).Error)
	}

	queue := &recordingTaskEnqueuer{}
	kbRepo := apprepo.NewKnowledgeBaseRepository(db)
	spaceMemberRepo := apprepo.NewSpaceMemberRepository(db)
	userRepo := apprepo.NewUserRepository(db)
	kgRepo := apprepo.NewKnowledgeRepository(db)
	tagRepo := apprepo.NewKnowledgeTagRepository(db)
	chunkRepo := apprepo.NewChunkRepository(db)
	dictRepo := apprepo.NewGlobalTagDictionaryRepository(db)
	settingRepo := apprepo.NewSystemSettingRepository(db)

	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}

	spaceSvc := service.NewSpaceMemberService(spaceMemberRepo, kbRepo, userRepo, nil)
	settingSvc := service.NewSystemSettingService(settingRepo, nil, nil, cfg)
	tagDictSvc := service.NewTagDictionaryService(dictRepo, settingSvc)

	kbSvc := service.NewKnowledgeBaseService(
		kbRepo, kgRepo, chunkRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		queue, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)
	tagSvc, err := service.NewKnowledgeTagService(kbSvc, tagRepo, kgRepo, chunkRepo, nil, nil, nil, queue, nil, nil, nil)
	require.NoError(t, err)
	kgSvc, err := service.NewKnowledgeService(
		cfg, kgRepo, nil, kbSvc, nil, nil, nil, chunkRepo, tagRepo, tagSvc,
		nil, nil, nil, nil, queue, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)
	require.NoError(t, err)

	backfillTask := service.NewSpaceAutoTagBackfillService(kbSvc, kgRepo, queue)
	autoTagTask := service.NewKnowledgeAutoTagService(kgRepo, tagRepo, kbSvc, chunkRepo, nil, nil, dictRepo, tagDictSvc)

	kbHandler := handler.NewKnowledgeBaseHandler(cfg, kbSvc, kgSvc, nil, nil, queue, nil, nil, nil, nil, nil, spaceSvc)
	kgHandler := handler.NewKnowledgeHandler(cfg, kgSvc, kbSvc, nil, nil, nil, nil, nil, queue, nil, nil, spaceSvc)
	tagHandler := handler.NewTagHandler(tagSvc, tagRepo, chunkRepo)
	spaceMemberHandler := handler.NewSpaceMemberHandler(spaceSvc)
	tagDictHandler := handler.NewTagDictionaryHandler(tagDictSvc)

	guards := newRBACGuards(cfg, kbHandler, nil, kgHandler, nil, nil, kbSvc, kgSvc, nil, nil, nil, spaceSvc)

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		uid := c.GetHeader("X-Test-User")
		role := types.TenantRole(c.GetHeader("X-Test-Tenant-Role"))
		if role == "" {
			role = types.TenantRoleContributor
		}
		isSysAdmin := c.GetHeader("X-Test-System-Admin") == "true"

		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 1,
			UserID:   uid,
			Role:     role,
		})
		ctx = types.WithExecutionTenant(ctx, 1)
		ctx = context.WithValue(ctx, types.TenantRoleContextKey, role)
		ctx = context.WithValue(ctx, types.SystemAdminContextKey, isSysAdmin)
		ctx = context.WithValue(ctx, types.UserIDContextKey, uid)
		ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: 1, Name: "Mivo Corp"})
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), uid)
		c.Set(types.SystemAdminContextKey.String(), isSysAdmin)
		c.Next()
	})

	v1 := r.Group("/api/v1")
	RegisterKnowledgeBaseRoutes(v1, kbHandler, guards)
	RegisterSpaceMemberRoutes(v1, spaceMemberHandler, guards)
	RegisterKnowledgeRoutes(v1, kgHandler, guards)
	RegisterKnowledgeTagRoutes(v1, tagHandler, guards)
	RegisterTagDictionaryRoutes(v1, tagDictHandler, guards)

	return &autoTagBackfillEnv{
		engine:       r,
		db:           db,
		queue:        queue,
		kbRepo:       kbRepo,
		kgRepo:       kgRepo,
		tagRepo:      tagRepo,
		chunkRepo:    chunkRepo,
		dictRepo:     dictRepo,
		tagDictSvc:   tagDictSvc,
		spaceSvc:     spaceSvc,
		kbSvc:        kbSvc,
		backfillTask: backfillTask,
		autoTagTask:  autoTagTask,
	}
}

func (e *autoTagBackfillEnv) do(userID string, sysAdmin bool, method, path string, body any) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("X-Test-User", userID)
	req.Header.Set("X-Test-Tenant-Role", string(types.TenantRoleContributor))
	if sysAdmin {
		req.Header.Set("X-Test-System-Admin", "true")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func TestSpaceAIAutoTaggingDefaultsOffOnPersonalVaultAndNewSpaces(t *testing.T) {
	env := newAutoTagBackfillEnv(t)

	// 1. Auto-provisioned Personal Vault & Public Plaza default to AI Auto-Tagging OFF.
	rec := env.do("alice", false, http.MethodGet, "/api/v1/knowledge-bases", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var listResp struct {
		Success bool                  `json:"success"`
		Data    []types.KnowledgeBase `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
	require.GreaterOrEqual(t, len(listResp.Data), 2)
	var sawVault, sawPlaza bool
	for _, kb := range listResp.Data {
		if kb.SpaceType == types.SpaceTypePersonalVault {
			sawVault = true
		}
		if kb.SpaceType == types.SpaceTypePublicPlaza {
			sawPlaza = true
		}
		require.NotNil(t, kb.AutoTagConfig)
		assert.False(t, kb.AutoTagConfig.Enabled, "AI Auto-Tagging must default OFF for %s", kb.SpaceType)
	}
	assert.True(t, sawVault, "Personal Vault should be auto-provisioned")
	assert.True(t, sawPlaza, "Public Plaza should be auto-provisioned")

	// 2. Newly created Department/Project Space defaults to AI Auto-Tagging OFF.
	rec = env.do("alice", false, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":       "Security Team",
		"space_type": types.SpaceTypeDepartmentProject,
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	var created struct {
		Data types.KnowledgeBase `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	require.NotNil(t, created.Data.AutoTagConfig)
	assert.False(t, created.Data.AutoTagConfig.Enabled)
	assert.Empty(t, env.queue.TasksByType(types.TypeSpaceAutoTagBackfill))

	// 3. Assign editor role to "editor" and prove non-SpaceAdmin CANNOT enable AI Auto-Tagging (403).
	rec = env.do("alice", false, http.MethodPost, "/api/v1/knowledge-bases/"+created.Data.ID+"/members", map[string]any{
		"user_id": "editor",
		"role":    types.SpaceRoleEditor,
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = env.do("editor", false, http.MethodPut, "/api/v1/knowledge-bases/"+created.Data.ID, map[string]any{
		"name": "Security Team",
		"config": map[string]any{
			"auto_tag_config": map[string]any{"enabled": true, "max_tags": 3},
		},
	})
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	assert.Empty(t, env.queue.TasksByType(types.TypeSpaceAutoTagBackfill))
}

func TestSpaceAdminToggleAIAutoTaggingEnqueuesBackfillOnlyOnOffToOn(t *testing.T) {
	env := newAutoTagBackfillEnv(t)

	rec := env.do("alice", false, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":       "Product Docs",
		"space_type": types.SpaceTypeDepartmentProject,
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created struct {
		Data types.KnowledgeBase `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	spaceID := created.Data.ID

	// Toggle OFF -> ON: enqueues exactly one space:auto_tag_backfill task.
	rec = env.do("alice", false, http.MethodPut, "/api/v1/knowledge-bases/"+spaceID, map[string]any{
		"name": "Product Docs",
		"config": map[string]any{
			"auto_tag_config": map[string]any{"enabled": true, "max_tags": 5},
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	backfills := env.queue.TasksByType(types.TypeSpaceAutoTagBackfill)
	require.Len(t, backfills, 1)
	var payload types.SpaceAutoTagBackfillPayload
	require.NoError(t, json.Unmarshal(backfills[0].Payload(), &payload))
	assert.Equal(t, uint64(1), payload.TenantID)
	assert.Equal(t, spaceID, payload.KnowledgeBaseID)

	// Save again while already ON (e.g. name change): must NOT re-enqueue backfill.
	rec = env.do("alice", false, http.MethodPut, "/api/v1/knowledge-bases/"+spaceID, map[string]any{
		"name": "Product Docs v2",
		"config": map[string]any{
			"auto_tag_config": map[string]any{"enabled": true, "max_tags": 5},
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Len(t, env.queue.TasksByType(types.TypeSpaceAutoTagBackfill), 1)

	// Toggle ON -> OFF: must NOT enqueue backfill.
	rec = env.do("alice", false, http.MethodPut, "/api/v1/knowledge-bases/"+spaceID, map[string]any{
		"name": "Product Docs v2",
		"config": map[string]any{
			"auto_tag_config": map[string]any{"enabled": false, "max_tags": 5},
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Len(t, env.queue.TasksByType(types.TypeSpaceAutoTagBackfill), 1)
}

func TestSpaceAutoTagBackfillEndToEndTruncationUnionMergeAndSearch(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("SSRF_WHITELIST", "127.0.0.1,localhost")
	utils.SetSSRFWhitelistFromRaw("127.0.0.1,localhost")
	t.Cleanup(func() { utils.SetSSRFWhitelistFromRaw("") })

	type capturedLLMCall struct {
		AuthHeader string
		Model      string
		Messages   []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}
	}
	var (
		mu       sync.Mutex
		llmCalls []capturedLLMCall
	)
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		var reqBody struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(bodyBytes, &reqBody)
		mu.Lock()
		llmCalls = append(llmCalls, capturedLLMCall{
			AuthHeader: r.Header.Get("Authorization"),
			Model:      reqBody.Model,
			Messages:   reqBody.Messages,
		})
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		// Return matches for dictionary ordinal 1 (Compliance) and 2 (Architecture).
		_, _ = w.Write([]byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"{\"matches\":[{\"index\":1,\"confidence\":0.96},{\"index\":2,\"confidence\":0.91}]}"}}]}`))
	}))
	defer mockOpenAI.Close()

	env := newAutoTagBackfillEnv(t)

	// 1. System Admin seeds global Tag Dictionary and configures global external LLM.
	for _, entry := range []map[string]any{
		{"name": "Compliance", "color": "#1677ff", "category": "Governance", "description": "Regulatory policies", "sort_order": 1},
		{"name": "Architecture", "color": "#722ed1", "category": "Engineering", "description": "System design docs", "sort_order": 2},
		{"name": "HRPolicy", "color": "#52c41a", "category": "People", "description": "Employee handbook", "sort_order": 3},
	} {
		rec := env.do("sysadmin", true, http.MethodPost, "/api/v1/system/admin/tag-dictionary", entry)
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	}

	rec := env.do("sysadmin", true, http.MethodPut, "/api/v1/system/admin/auto-tag-llm", map[string]any{
		"base_url":   mockOpenAI.URL + "/v1",
		"model_name": "gpt-4o-mini",
		"api_key":    "sk-global-autotag-secret",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// 2. Space Admin Alice creates a Department/Project Space (AI Auto-Tagging defaults OFF).
	rec = env.do("alice", false, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":       "Platform Architecture",
		"space_type": types.SpaceTypeDepartmentProject,
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var kbResp struct {
		Data types.KnowledgeBase `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &kbResp))
	spaceID := kbResp.Data.ID

	// 3. Seed Documents in the Space:
	//    - doc1 (completed): has 2 existing manual tags ("HumanCurated", "Compliance") and > 5,000-char body.
	//    - doc2 (finalizing): no tags yet.
	//    - doc3 (failed): must NOT be backfilled.
	//    - doc4 (pending): not yet parsed, must NOT be backfilled.
	doc1ID := "doc-completed-1"
	doc2ID := "doc-finalizing-2"
	doc3ID := "doc-failed-3"
	doc4ID := "doc-pending-4"
	now := time.Now()
	for _, doc := range []*types.Knowledge{
		{ID: doc1ID, TenantID: 1, KnowledgeBaseID: spaceID, CreatorID: "alice", Type: "file", Title: "Core Design Spec", FileName: "core-design.md", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
		{ID: doc2ID, TenantID: 1, KnowledgeBaseID: spaceID, CreatorID: "alice", Type: "file", Title: "API Gateway Notes", FileName: "gateway.md", ParseStatus: types.ParseStatusFinalizing, EnableStatus: "enabled", CreatedAt: now, UpdatedAt: now},
		{ID: doc3ID, TenantID: 1, KnowledgeBaseID: spaceID, CreatorID: "alice", Type: "file", Title: "Broken File", FileName: "broken.pdf", ParseStatus: types.ParseStatusFailed, EnableStatus: "disabled", CreatedAt: now, UpdatedAt: now},
		{ID: doc4ID, TenantID: 1, KnowledgeBaseID: spaceID, CreatorID: "alice", Type: "file", Title: "Queued File", FileName: "queued.pdf", ParseStatus: types.ParseStatusPending, EnableStatus: "disabled", CreatedAt: now, UpdatedAt: now},
	} {
		require.NoError(t, env.db.Create(doc).Error)
	}

	// Build a long document body (> 5,000 runes) with early headings, a late heading past 4,000 chars,
	// and a secret marker past 4,500 chars that MUST NOT be sent to the external LLM.
	longHead := "# Executive Summary\n\n" + strings.Repeat("Architecture overview paragraph. ", 120)
	longTail := "\n\n## Section 9: Late Appendix\n\nCONFIDENTIAL_TAIL_SECRET_XYZ_99999"
	require.NoError(t, env.db.Create(&types.Chunk{
		ID: uuid.New().String(), TenantID: 1, KnowledgeBaseID: spaceID, KnowledgeID: doc1ID,
		ChunkType: types.ChunkTypeText, Content: longHead, StartAt: 1,
	}).Error)
	require.NoError(t, env.db.Create(&types.Chunk{
		ID: uuid.New().String(), TenantID: 1, KnowledgeBaseID: spaceID, KnowledgeID: doc1ID,
		ChunkType: types.ChunkTypeText, Content: longTail, StartAt: 2,
	}).Error)
	require.NoError(t, env.db.Create(&types.Chunk{
		ID: uuid.New().String(), TenantID: 1, KnowledgeBaseID: spaceID, KnowledgeID: doc2ID,
		ChunkType: types.ChunkTypeText, Content: "# Gateway Topology\n\nMicroservice compliance routing.", StartAt: 1,
	}).Error)

	// Attach 2 manual tags to doc1 BEFORE enabling AI Auto-Tagging.
	manualOnlyTag := &types.KnowledgeTag{
		ID: uuid.New().String(), TenantID: 1, KnowledgeBaseID: spaceID, Name: "HumanCurated", Color: "#eb2f96",
	}
	manualOverlapTag := &types.KnowledgeTag{
		ID: uuid.New().String(), TenantID: 1, KnowledgeBaseID: spaceID, Name: "Compliance", Color: "#1677ff",
	}
	require.NoError(t, env.tagRepo.Create(context.Background(), manualOnlyTag))
	require.NoError(t, env.tagRepo.Create(context.Background(), manualOverlapTag))
	require.NoError(t, env.kgRepo.SetKnowledgeTags(context.Background(), doc1ID, []string{manualOnlyTag.ID, manualOverlapTag.ID}))

	// 4. Space Admin Alice enables AI Auto-Tagging -> enqueues space:auto_tag_backfill.
	rec = env.do("alice", false, http.MethodPut, "/api/v1/knowledge-bases/"+spaceID, map[string]any{
		"name": "Platform Architecture",
		"config": map[string]any{
			"auto_tag_config": map[string]any{"enabled": true, "max_tags": 3},
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	backfillTasks := env.queue.TasksByType(types.TypeSpaceAutoTagBackfill)
	require.Len(t, backfillTasks, 1)

	// 5. Execute the backfill worker -> fans out knowledge:auto_tag for doc1 and doc2 ONLY.
	require.NoError(t, env.backfillTask.Handle(context.Background(), backfillTasks[0]))
	autoTagTasks := env.queue.TasksByType(types.TypeKnowledgeAutoTag)
	require.Len(t, autoTagTasks, 2)

	backfilledDocIDs := make([]string, 0, len(autoTagTasks))
	for _, task := range autoTagTasks {
		var p types.KnowledgeAutoTagPayload
		require.NoError(t, json.Unmarshal(task.Payload(), &p))
		backfilledDocIDs = append(backfilledDocIDs, p.KnowledgeID)
		require.NoError(t, env.autoTagTask.Handle(context.Background(), task))
	}
	assert.ElementsMatch(t, []string{doc1ID, doc2ID}, backfilledDocIDs)

	// 6. Verify external LLM wire requests: auth header, Tag Dictionary candidates, outline + <= 2,000 rune excerpt.
	mu.Lock()
	calls := append([]capturedLLMCall(nil), llmCalls...)
	mu.Unlock()
	require.Len(t, calls, 2)

	var doc1Call *capturedLLMCall
	for i := range calls {
		assert.Equal(t, "Bearer sk-global-autotag-secret", calls[i].AuthHeader)
		assert.Equal(t, "gpt-4o-mini", calls[i].Model)
		if len(calls[i].Messages) >= 2 && strings.Contains(calls[i].Messages[1].Content, "core-design.md") {
			doc1Call = &calls[i]
		}
	}
	require.NotNil(t, doc1Call, "expected LLM call for doc1")
	userPrompt := doc1Call.Messages[1].Content
	assert.Contains(t, userPrompt, "Compliance")
	assert.Contains(t, userPrompt, "Architecture")
	assert.Contains(t, userPrompt, "HRPolicy")
	assert.Contains(t, userPrompt, "# Executive Summary", "outline must include early heading")
	assert.Contains(t, userPrompt, "## Section 9: Late Appendix", "outline must include late heading")
	assert.NotContains(t, userPrompt, "CONFIDENTIAL_TAIL_SECRET_XYZ_99999", "body beyond first ~2,000 chars must never be sent to external LLM")

	// Extract the excerpt section and prove it is <= 2,000 runes.
	excerptMarker := "Excerpt:\n"
	idx := strings.Index(userPrompt, excerptMarker)
	require.Greater(t, idx, 0, "prompt should contain Excerpt section")
	afterExcerpt := userPrompt[idx+len(excerptMarker):]
	endIdx := strings.Index(afterExcerpt, "\n</document>")
	require.Greater(t, endIdx, 0)
	excerptBody := afterExcerpt[:endIdx]
	assert.LessOrEqual(t, utf8.RuneCountInString(excerptBody), 2000, "document excerpt must be <= 2,000 runes")

	// 7. Verify non-destructive union merge on doc1:
	//    HumanCurated -> manual, Compliance -> manual (NOT overwritten!), Architecture -> ai.
	tagMap, err := env.kgRepo.GetKnowledgeTags(context.Background(), []string{doc1ID, doc2ID})
	require.NoError(t, err)
	require.Len(t, tagMap[doc1ID], 3)

	doc1Tags := make(map[string]string)
	var archTagID string
	for _, tg := range tagMap[doc1ID] {
		doc1Tags[tg.Name] = tg.Source
		if tg.Name == "Architecture" {
			archTagID = tg.ID
		}
	}
	assert.Equal(t, types.TagSourceManual, doc1Tags["HumanCurated"])
	assert.Equal(t, types.TagSourceManual, doc1Tags["Compliance"], "overlapping manual tag must keep manual provenance")
	assert.Equal(t, types.TagSourceAI, doc1Tags["Architecture"], "new dictionary tag must carry ai provenance")
	require.NotEmpty(t, archTagID)

	// doc2 received both Compliance (ai) and Architecture (ai).
	require.Len(t, tagMap[doc2ID], 2)
	for _, tg := range tagMap[doc2ID] {
		assert.Equal(t, types.TagSourceAI, tg.Source)
	}

	// 8. Verify immediate searchability & workbench tag filtering via real HTTP APIs!
	rec = env.do("alice", false, http.MethodGet, "/api/v1/knowledge/search?keyword=Architecture", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var searchResp struct {
		Success bool              `json:"success"`
		Data    []types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &searchResp))
	require.True(t, searchResp.Success)
	foundIDs := make([]string, 0, len(searchResp.Data))
	for _, d := range searchResp.Data {
		foundIDs = append(foundIDs, d.ID)
	}
	assert.ElementsMatch(t, []string{doc1ID, doc2ID}, foundIDs)

	// Filter Space document list by the newly materialized AI tag ID.
	rec = env.do("alice", false, http.MethodGet, "/api/v1/knowledge-bases/"+spaceID+"/knowledge?tag_ids="+archTagID, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var listDocsResp struct {
		Success bool              `json:"success"`
		Data    []types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listDocsResp))
	require.Len(t, listDocsResp.Data, 2)

	// List Space tags shows accurate counts for both manual and AI tags.
	rec = env.do("alice", false, http.MethodGet, "/api/v1/knowledge-bases/"+spaceID+"/tags", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var tagListResp struct {
		Success bool `json:"success"`
		Data    struct {
			Data []types.KnowledgeTagWithStats `json:"data"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &tagListResp))
	countsByName := make(map[string]int64)
	for _, item := range tagListResp.Data.Data {
		countsByName[item.Name] = item.KnowledgeCount
	}
	assert.Equal(t, int64(2), countsByName["Architecture"])
	assert.Equal(t, int64(2), countsByName["Compliance"])
	assert.Equal(t, int64(1), countsByName["HumanCurated"])
}
