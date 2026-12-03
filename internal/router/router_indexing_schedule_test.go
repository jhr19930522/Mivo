package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/application/service/indexscheduler"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils/pinyin"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type recordingIndexingQueue struct {
	mu         sync.Mutex
	tasks      []*asynq.Task
	enqueueErr error
}

func (q *recordingIndexingQueue) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.enqueueErr != nil {
		return nil, q.enqueueErr
	}
	q.tasks = append(q.tasks, task)
	return &asynq.TaskInfo{ID: "task-" + uuid.NewString(), Queue: types.QueueDefault, Type: task.Type()}, nil
}

func (q *recordingIndexingQueue) reset() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.tasks = nil
}

func (q *recordingIndexingQueue) documentProcessPayloads(t *testing.T) []types.DocumentProcessPayload {
	t.Helper()
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]types.DocumentProcessPayload, 0)
	for _, task := range q.tasks {
		if task.Type() != types.TypeDocumentProcess {
			continue
		}
		var p types.DocumentProcessPayload
		require.NoError(t, json.Unmarshal(task.Payload(), &p))
		out = append(out, p)
	}
	return out
}

type indexingTestModelService struct {
	interfaces.ModelService
	models map[string]*types.Model
}

func (s *indexingTestModelService) GetModelByID(_ context.Context, id string) (*types.Model, error) {
	m, ok := s.models[id]
	if !ok {
		return nil, service.ErrModelNotFound
	}
	return m, nil
}

type indexingTestChunkRepo struct {
	interfaces.ChunkRepository
	counts map[string]int64
}

func (r *indexingTestChunkRepo) CountChunksByKnowledgeBaseID(_ context.Context, _ uint64, kbID string) (int64, error) {
	return r.counts[kbID], nil
}

func (r *indexingTestChunkRepo) ListImageInfoByKnowledgeIDs(context.Context, uint64, []string) ([]interfaces.ChunkImageInfo, error) {
	return nil, nil
}

func (r *indexingTestChunkRepo) DeleteChunksByKnowledgeID(context.Context, uint64, string) error {
	return nil
}

type indexingTestChunkService struct {
	interfaces.ChunkService
	repo interfaces.ChunkRepository
}

func (s *indexingTestChunkService) GetRepository() interfaces.ChunkRepository {
	return s.repo
}

type indexingTestGraphEngine struct {
	interfaces.RetrieveGraphRepository
}

func (indexingTestGraphEngine) DelGraph(context.Context, []types.NameSpace) error {
	return nil
}

type indexingTestEnv struct {
	engine       *gin.Engine
	db           *gorm.DB
	queue        *recordingIndexingQueue
	scheduler    *indexscheduler.Scheduler
	housekeeping *service.HousekeepingService
	kgSvc        interfaces.KnowledgeService
	kbSvc        interfaces.KnowledgeBaseService
	spaceSvc     interfaces.SpaceMemberService
	chunkRepo    *indexingTestChunkRepo
}

func newIndexingTestEnv(t *testing.T) *indexingTestEnv {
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
		&types.KnowledgeProcessingSpan{},
		&types.TaskPendingOp{},
	))

	users := map[string]*types.User{
		"admin":  {ID: "admin", Username: "SpaceAdmin", Email: "admin@mivo.test", TenantID: 1, IsActive: true},
		"editor": {ID: "editor", Username: "Editor", Email: "editor@mivo.test", TenantID: 1, IsActive: true},
		"viewer": {ID: "viewer", Username: "Viewer", Email: "viewer@mivo.test", TenantID: 1, IsActive: true},
	}
	for _, u := range users {
		require.NoError(t, db.Create(u).Error)
	}

	kbRepo := apprepo.NewKnowledgeBaseRepository(db)
	kgRepo := apprepo.NewKnowledgeRepository(db)
	spaceMemberRepo := apprepo.NewSpaceMemberRepository(db)
	userRepo := apprepo.NewUserRepository(db)
	spaceSvc := service.NewSpaceMemberService(spaceMemberRepo, kbRepo, userRepo, nil)

	modelSvc := &indexingTestModelService{
		models: map[string]*types.Model{
			"embed-1024-a": {
				ID:   "embed-1024-a",
				Name: "BAAI/bge-m3",
				Type: types.ModelTypeEmbedding,
				Parameters: types.ModelParameters{
					EmbeddingParameters: types.EmbeddingParameters{Dimension: 1024},
				},
			},
			"embed-1024-b": {
				ID:   "embed-1024-b",
				Name: "BAAI/bge-m3-alt",
				Type: types.ModelTypeEmbedding,
				Parameters: types.ModelParameters{
					EmbeddingParameters: types.EmbeddingParameters{Dimension: 1024},
				},
			},
			"embed-768": {
				ID:   "embed-768",
				Name: "nomic-embed-text",
				Type: types.ModelTypeEmbedding,
				Parameters: types.ModelParameters{
					EmbeddingParameters: types.EmbeddingParameters{Dimension: 768},
				},
			},
		},
	}

	queue := &recordingIndexingQueue{}
	chunkRepo := &indexingTestChunkRepo{counts: map[string]int64{}}
	fileSvc := file.NewLocalFileService(t.TempDir(), "")

	enabled := true
	cfg := &config.Config{
		Tenant: &config.TenantConfig{EnableRBAC: &enabled},
		KnowledgeBase: &config.KnowledgeBaseConfig{
			DocumentProcessTimeout: 1 * time.Hour,
		},
	}

	sched := indexscheduler.NewScheduler(db, cfg, queue, nil)
	housekeeping := service.NewHousekeepingService(db, cfg, nil, queue)

	kbSvc := service.NewKnowledgeBaseService(
		kbRepo, kgRepo, chunkRepo, nil, nil, modelSvc, nil, nil, nil, fileSvc, nil, nil,
		queue, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)
	if aware, ok := kbSvc.(interface {
		SetIndexScheduler(*indexscheduler.Scheduler)
	}); ok {
		aware.SetIndexScheduler(sched)
	}

	kgSvc, err := service.NewKnowledgeService(
		cfg, kgRepo, nil, kbSvc, nil, nil, &indexingTestChunkService{repo: chunkRepo}, chunkRepo, nil, nil, fileSvc, nil, nil,
		modelSvc, queue, nil, indexingTestGraphEngine{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)
	require.NoError(t, err)

	kbHandler := handler.NewKnowledgeBaseHandler(cfg, kbSvc, kgSvc, nil, nil, queue, nil, nil, fileSvc, nil, nil, spaceSvc)
	kgHandler := handler.NewKnowledgeHandler(cfg, kgSvc, kbSvc, nil, nil, nil, nil, nil, queue, nil, housekeeping, spaceSvc)
	initHandler := handler.NewInitializationHandler(cfg, nil, modelSvc, kbSvc, kbRepo, kgSvc, nil, nil, nil, nil)

	guards := newRBACGuards(cfg, kbHandler, nil, kgHandler, nil, nil, kbSvc, kgSvc, nil, nil, nil, spaceSvc)

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		uid := c.GetHeader("X-Test-User")
		role := types.TenantRole(c.GetHeader("X-Test-Tenant-Role"))
		if role == "" {
			role = types.TenantRoleViewer
		}
		u := users[uid]
		require.NotNil(t, u, "unknown test user %q", uid)
		tenant := &types.Tenant{ID: 1, Name: "Mivo Org", StorageQuota: 100 * 1024 * 1024}

		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.TenantInfoContextKey.String(), tenant)
		c.Set(types.UserIDContextKey.String(), u.ID)
		c.Set(types.UserContextKey.String(), u)
		c.Set(types.TenantRoleContextKey.String(), role)

		ctx := c.Request.Context()
		ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(1))
		ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)
		ctx = context.WithValue(ctx, types.UserIDContextKey, u.ID)
		ctx = context.WithValue(ctx, types.UserContextKey, u)
		ctx = context.WithValue(ctx, types.TenantRoleContextKey, role)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})

	v1 := r.Group("/api/v1")
	RegisterKnowledgeBaseRoutes(v1, kbHandler, guards)
	RegisterKnowledgeRoutes(v1, kgHandler, guards)
	v1.PUT("/initialization/config/:kbId", initHandler.UpdateKBConfig)

	return &indexingTestEnv{
		engine:       r,
		db:           db,
		queue:        queue,
		scheduler:    sched,
		housekeeping: housekeeping,
		kgSvc:        kgSvc,
		kbSvc:        kbSvc,
		spaceSvc:     spaceSvc,
		chunkRepo:    chunkRepo,
	}
}

func (e *indexingTestEnv) doJSON(userID string, role types.TenantRole, method, path string, body any) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User", userID)
	req.Header.Set("X-Test-Tenant-Role", string(role))
	w := httptest.NewRecorder()
	e.engine.ServeHTTP(w, req)
	return w
}

func (e *indexingTestEnv) uploadFile(t *testing.T, userID string, kbID, filename, content string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = part.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-bases/"+kbID+"/knowledge/file", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Test-User", userID)
	req.Header.Set("X-Test-Tenant-Role", string(types.TenantRoleOwner))
	w := httptest.NewRecorder()
	e.engine.ServeHTTP(w, req)
	return w
}

func TestIndexingLifecycle_ZeroSecondPendingRealtimeCronAndRetry(t *testing.T) {
	env := newIndexingTestEnv(t)
	ctx := context.Background()

	// 1. Create a realtime Space (default) with 1024-dim embedding model and NO summary/LLM model.
	w := env.doJSON("admin", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":               "Realtime Engineering Space",
		"space_type":         "department_project",
		"embedding_model_id": "embed-1024-a",
	})
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var rtResp struct {
		Data struct {
			ID                string `json:"id"`
			IndexScheduleMode string `json:"index_schedule_mode"`
			IndexCronExpr     string `json:"index_cron_expr"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &rtResp))
	rtSpaceID := rtResp.Data.ID
	assert.Equal(t, string(types.IndexScheduleModeRealtime), rtResp.Data.IndexScheduleMode)
	assert.Empty(t, rtResp.Data.IndexCronExpr)

	// Enroll editor & viewer in realtime Space
	_, err := env.spaceSvc.UpsertSpaceMember(ctx, rtSpaceID, "editor", types.SpaceRoleEditor)
	require.NoError(t, err)
	_, err = env.spaceSvc.UpsertSpaceMember(ctx, rtSpaceID, "viewer", types.SpaceRoleViewer)
	require.NoError(t, err)

	// 2. Upload a Document in realtime Space -> 0-second pending_index, immediately enqueued,
	//    visible in list, searchable by filename, and downloadable!
	fileBody := "# Mivo Phase 1 Design\nZero-second visibility content."
	w = env.uploadFile(t, "admin", rtSpaceID, "Mivo_Realtime_Spec.md", fileBody)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var uploadResp struct {
		Data types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &uploadResp))
	rtDocID := uploadResp.Data.ID
	assert.Equal(t, types.ParseStatusPendingIndex, uploadResp.Data.ParseStatus, "upload must land in pending_index at 0s")

	// Realtime Space dispatches indexing task immediately.
	enqueued := env.queue.documentProcessPayloads(t)
	require.Len(t, enqueued, 1)
	assert.Equal(t, rtDocID, enqueued[0].KnowledgeID)

	// Immediately visible in listing, filename search, and downloadable by Viewer at 0 seconds!
	w = env.doJSON("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge-bases/"+rtSpaceID+"/knowledge?page=1&page_size=20", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "Mivo_Realtime_Spec.md")
	assert.Contains(t, w.Body.String(), types.ParseStatusPendingIndex)

	w = env.doJSON("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/search?keyword=Realtime_Spec", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), rtDocID)

	w = env.doJSON("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/"+rtDocID+"/download", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, fileBody, w.Body.String())

	w = env.doJSON("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/"+rtDocID+"/preview", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, fileBody, w.Body.String())

	// 3. Create a cron Space: invalid cron rejected (400), valid cron accepted (201).
	w = env.doJSON("admin", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":                "Bad Cron Space",
		"space_type":          "department_project",
		"embedding_model_id":  "embed-1024-a",
		"index_schedule_mode": "cron",
		"index_cron_expr":     "not-a-cron",
	})
	require.Equal(t, http.StatusBadRequest, w.Code, "invalid cron expression must return 400")

	w = env.doJSON("admin", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":                "Nightly Archive Space",
		"space_type":          "department_project",
		"embedding_model_id":  "embed-1024-a",
		"index_schedule_mode": "cron",
		"index_cron_expr":     "0 2 * * *",
	})
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var cronResp struct {
		Data struct {
			ID                string `json:"id"`
			IndexScheduleMode string `json:"index_schedule_mode"`
			IndexCronExpr     string `json:"index_cron_expr"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &cronResp))
	cronSpaceID := cronResp.Data.ID
	assert.Equal(t, string(types.IndexScheduleModeCron), cronResp.Data.IndexScheduleMode)
	assert.Equal(t, "0 2 * * *", cronResp.Data.IndexCronExpr)

	// Non-Space-Admin (Editor) CANNOT modify indexing schedule -> 403 Forbidden.
	_, err = env.spaceSvc.UpsertSpaceMember(ctx, cronSpaceID, "editor", types.SpaceRoleEditor)
	require.NoError(t, err)
	w = env.doJSON("editor", types.TenantRoleOwner, http.MethodPut, "/api/v1/knowledge-bases/"+cronSpaceID, map[string]any{
		"name": "Nightly Archive Space",
		"config": map[string]any{
			"index_schedule_mode": "realtime",
		},
	})
	require.Equal(t, http.StatusForbidden, w.Code)

	// 4. Upload to cron Space -> 0-second pending_index, ZERO tasks dispatched immediately,
	//    still immediately searchable by filename and downloadable!
	env.queue.reset()
	cronBody := "# Bulk Archive\nDeferred to 02:00 Cron window."
	w = env.uploadFile(t, "admin", cronSpaceID, "Bulk_Cron_Report.md", cronBody)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var cronUploadResp struct {
		Data types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &cronUploadResp))
	cronDocID := cronUploadResp.Data.ID
	assert.Equal(t, types.ParseStatusPendingIndex, cronUploadResp.Data.ParseStatus)
	assert.Empty(t, env.queue.documentProcessPayloads(t), "cron Space upload must NOT dispatch immediately")

	w = env.doJSON("admin", types.TenantRoleOwner, http.MethodGet, "/api/v1/knowledge/search?keyword=Bulk_Cron", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), cronDocID)

	w = env.doJSON("admin", types.TenantRoleOwner, http.MethodGet, "/api/v1/knowledge/"+cronDocID+"/download", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, cronBody, w.Body.String())

	// 5. Housekeeping Sweep A must NOT clobber the waiting cron pending_index Document even after 5h!
	require.NoError(t, env.db.Exec(`UPDATE knowledges SET updated_at = ? WHERE id = ?`,
		time.Now().Add(-5*time.Hour), cronDocID).Error)
	env.housekeeping.RunSweep(ctx)

	var cronDoc types.Knowledge
	require.NoError(t, env.db.Where("id = ?", cronDocID).First(&cronDoc).Error)
	assert.Equal(t, types.ParseStatusPendingIndex, cronDoc.ParseStatus,
		"Housekeeping Sweep A must NOT stall-kill pending_index Documents in cron Spaces")

	// Cron scheduler dispatches during configured 02:00 window (not at 01:59).
	dispatched, err := env.scheduler.Tick(ctx, time.Date(2026, 12, 2, 1, 59, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, 0, dispatched)

	dispatched, err = env.scheduler.Tick(ctx, time.Date(2026, 12, 2, 2, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, 1, dispatched)
	cronDispatched := env.queue.documentProcessPayloads(t)
	require.Len(t, cronDispatched, 1)
	assert.Equal(t, cronDocID, cronDispatched[0].KnowledgeID)

	// Switching cron -> realtime via Space Admin PUT dispatches waiting pending_index Docs immediately.
	env.queue.reset()
	w = env.doJSON("admin", types.TenantRoleOwner, http.MethodPut, "/api/v1/knowledge-bases/"+cronSpaceID, map[string]any{
		"name": "Nightly Archive Space",
		"config": map[string]any{
			"index_schedule_mode": "realtime",
			"index_cron_expr":     "",
		},
	})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Len(t, env.queue.documentProcessPayloads(t), 1, "switching cron -> realtime must dispatch waiting pending_index docs")

	// 6. Parsing/OCR/embedding failure transitions file Document to failed_index with error message
	//    without blocking browsing, filename search, or download; write Member can one-click re-index.
	failCallback := newDeadLetterKnowledgeFailer(env.kgSvc, nil)
	failPayload, err := json.Marshal(deadLetterKnowledgePayload{
		TenantID:        1,
		KnowledgeBaseID: rtSpaceID,
		KnowledgeID:     rtDocID,
	})
	require.NoError(t, err)
	failCallback(ctx, asynq.NewTask(types.TypeDocumentProcess, failPayload), errors.New("DocReader OCR timeout"))

	var failedRow types.Knowledge
	require.NoError(t, env.db.Where("id = ?", rtDocID).First(&failedRow).Error)
	assert.Equal(t, types.ParseStatusFailedIndex, failedRow.ParseStatus)
	assert.Contains(t, failedRow.ErrorMessage, "DocReader OCR timeout")

	// Failed document stays visible, searchable by filename, and downloadable!
	w = env.doJSON("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/search?keyword=Realtime_Spec", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), rtDocID)

	w = env.doJSON("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/"+rtDocID+"/download", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, fileBody, w.Body.String())

	w = env.doJSON("viewer", types.TenantRoleViewer, http.MethodGet, "/api/v1/knowledge/"+rtDocID+"/preview", nil)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, fileBody, w.Body.String())

	// Background housekeeping automatically retries transient failed_index Documents once past cooldown.
	env.queue.reset()
	require.NoError(t, env.db.Exec(`UPDATE knowledges SET updated_at = ? WHERE id = ?`,
		time.Now().Add(-15*time.Minute), rtDocID).Error)
	env.housekeeping.RunSweep(ctx)
	var autoRetried types.Knowledge
	require.NoError(t, env.db.Where("id = ?", rtDocID).First(&autoRetried).Error)
	assert.Equal(t, types.ParseStatusPendingIndex, autoRetried.ParseStatus)
	assert.Empty(t, autoRetried.ErrorMessage)
	assert.Equal(t, 1, indexscheduler.AutoRetryCount(&autoRetried))
	require.Len(t, env.queue.documentProcessPayloads(t), 1)

	// Re-fail the doc to verify manual one-click re-index RBAC + reset of auto-retry budget.
	failCallback(ctx, asynq.NewTask(types.TypeDocumentProcess, failPayload), errors.New("DocReader OCR timeout"))
	require.NoError(t, env.db.Where("id = ?", rtDocID).First(&failedRow).Error)
	assert.Equal(t, types.ParseStatusFailedIndex, failedRow.ParseStatus)

	// Viewer CANNOT trigger re-index -> 403.
	w = env.doJSON("viewer", types.TenantRoleViewer, http.MethodPost, "/api/v1/knowledge/"+rtDocID+"/reparse", nil)
	require.Equal(t, http.StatusForbidden, w.Code)

	// Editor triggers one-click re-index -> resets to pending_index, clears error & retry count, dispatches task.
	env.queue.reset()
	w = env.doJSON("editor", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge/"+rtDocID+"/reparse", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var retriedRow types.Knowledge
	require.NoError(t, env.db.Where("id = ?", rtDocID).First(&retriedRow).Error)
	assert.Equal(t, types.ParseStatusPendingIndex, retriedRow.ParseStatus)
	assert.Empty(t, retriedRow.ErrorMessage)
	assert.Equal(t, 0, indexscheduler.AutoRetryCount(&retriedRow))
	require.Len(t, env.queue.documentProcessPayloads(t), 1)
	assert.Equal(t, rtDocID, env.queue.documentProcessPayloads(t)[0].KnowledgeID)

	// 7. Embedding model change guards:
	//    - Non-1024-dim model rejected on create (400).
	//    - Changing embedding model on non-empty Space rejected on BOTH PUT /knowledge-bases/:id
	//      and PUT /initialization/config/:kbId (400).
	//    - Saving /initialization/config/:kbId without llmModelId succeeds (Mivo no-LLM mode).
	w = env.doJSON("admin", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":               "Wrong Dim Space",
		"space_type":         "department_project",
		"embedding_model_id": "embed-768",
	})
	require.Equal(t, http.StatusBadRequest, w.Code, "768-dim model must be rejected to protect 1024-dim vector compatibility")

	w = env.doJSON("admin", types.TenantRoleOwner, http.MethodPut, "/api/v1/knowledge-bases/"+rtSpaceID, map[string]any{
		"name": "Realtime Engineering Space",
		"config": map[string]any{
			"embedding_model_id": "embed-1024-b",
		},
	})
	require.Equal(t, http.StatusBadRequest, w.Code, "non-empty Space must reject embedding model change via PUT /knowledge-bases/:id")
	assert.Contains(t, w.Body.String(), "空间中已有文档", "error message must use Mivo Space/Document terminology (GLOSSARY.md)")
	assert.NotContains(t, w.Body.String(), "知识库", "error message must avoid legacy 知识库 terminology")

	w = env.doJSON("admin", types.TenantRoleOwner, http.MethodPut, "/api/v1/initialization/config/"+rtSpaceID, map[string]any{
		"llmModelId":       "",
		"embeddingModelId": "embed-1024-b",
	})
	require.Equal(t, http.StatusBadRequest, w.Code, "non-empty Space must reject embedding model change via PUT /initialization/config/:kbId")

	w = env.doJSON("admin", types.TenantRoleOwner, http.MethodPut, "/api/v1/initialization/config/"+rtSpaceID, map[string]any{
		"llmModelId":       "",
		"embeddingModelId": "embed-1024-a",
	})
	require.Equal(t, http.StatusOK, w.Code, "Mivo Space without LLM model must save config cleanly when embedding model is unchanged: %s", w.Body.String())
}

func buildMultipartFileHeader(t *testing.T, filename, content string) *multipart.FileHeader {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = io.WriteString(part, content)
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	req := httptest.NewRequest(http.MethodPost, "/", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	require.NoError(t, req.ParseMultipartForm(1<<20))
	return req.MultipartForm.File["file"][0]
}

func TestReplaceKnowledgeFileRefreshesPinyinRespectsPendingIndexAndCronSchedule(t *testing.T) {
	env := newIndexingTestEnv(t)
	ctx := context.Background()

	// Create a realtime Space and a cron-scheduled Space.
	rtRec := env.doJSON("admin", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":                "Realtime Space",
		"space_type":          "department_project",
		"index_schedule_mode": "realtime",
	})
	require.Equal(t, http.StatusCreated, rtRec.Code, rtRec.Body.String())
	var rtResp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rtRec.Body.Bytes(), &rtResp))
	rtSpaceID := rtResp.Data.ID

	cronRec := env.doJSON("admin", types.TenantRoleOwner, http.MethodPost, "/api/v1/knowledge-bases", map[string]any{
		"name":                "Cron Space",
		"space_type":          "department_project",
		"index_schedule_mode": "cron",
		"index_cron_expr":     "0 2 * * *",
	})
	require.Equal(t, http.StatusCreated, cronRec.Code, cronRec.Body.String())
	var cronResp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(cronRec.Body.Bytes(), &cronResp))
	cronSpaceID := cronResp.Data.ID

	// Upload initial Chinese-named files to both Spaces.
	rtUpload := env.uploadFile(t, "admin", rtSpaceID, "旧制度.md", "# v1 realtime")
	require.Equal(t, http.StatusOK, rtUpload.Code, rtUpload.Body.String())
	var rtDocResp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rtUpload.Body.Bytes(), &rtDocResp))
	rtDocID := rtDocResp.Data.ID

	cronUpload := env.uploadFile(t, "admin", cronSpaceID, "旧规范.md", "# v1 cron")
	require.Equal(t, http.StatusOK, cronUpload.Code, cronUpload.Body.String())
	var cronDocResp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(cronUpload.Body.Bytes(), &cronDocResp))
	cronDocID := cronDocResp.Data.ID

	adminCtx := types.WithCaller(ctx, types.Caller{TenantID: 1, UserID: "admin", Role: types.TenantRoleOwner})
	adminCtx = types.WithExecutionTenant(adminCtx, 1)
	adminCtx = context.WithValue(adminCtx, types.TenantInfoContextKey, &types.Tenant{ID: 1, Name: "Mivo Org", StorageQuota: 100 * 1024 * 1024})
	rtKB, err := env.kbSvc.GetKnowledgeBaseByID(adminCtx, rtSpaceID)
	require.NoError(t, err)
	cronKB, err := env.kbSvc.GetKnowledgeBaseByID(adminCtx, cronSpaceID)
	require.NoError(t, err)
	rtWriteCtx, err := access.WithKBTaskWrite(adminCtx, rtKB, 1)
	require.NoError(t, err)
	cronWriteCtx, err := access.WithKBTaskWrite(adminCtx, cronKB, 1)
	require.NoError(t, err)

	// 1. Realtime replace refreshes pinyin/pinyin_initials, sets pending_index, and enqueues Asynq task.
	env.queue.reset()
	fhRT := buildMultipartFileHeader(t, "招聘手册.md", "# v2 realtime")
	_, err = env.kgSvc.ReplaceKnowledgeFile(rtWriteCtx, rtDocID, fhRT, "人事部/招聘手册.md", nil)
	require.NoError(t, err)

	var rtRow types.Knowledge
	require.NoError(t, env.db.Where("id = ?", rtDocID).First(&rtRow).Error)
	wantRTPinyin, wantRTInitials := pinyin.ForDocument("招聘手册.md", "招聘手册.md", "人事部")
	assert.Equal(t, types.ParseStatusPendingIndex, rtRow.ParseStatus)
	assert.Equal(t, wantRTPinyin, rtRow.Pinyin, "pinyin must be refreshed after ReplaceKnowledgeFile")
	assert.Equal(t, wantRTInitials, rtRow.PinyinInitials, "pinyin_initials must be refreshed after ReplaceKnowledgeFile")
	require.Len(t, env.queue.documentProcessPayloads(t), 1, "realtime space must enqueue parse task on replace")

	// 2. Rollback on enqueue failure restores previous filename AND previous pinyin/pinyin_initials.
	env.queue.reset()
	env.queue.enqueueErr = errors.New("redis unavailable")
	fhFail := buildMultipartFileHeader(t, "财务审计.md", "# v3 fail")
	_, err = env.kgSvc.ReplaceKnowledgeFile(rtWriteCtx, rtDocID, fhFail, "财务部/财务审计.md", nil)
	require.Error(t, err)
	env.queue.enqueueErr = nil

	var rolledBack types.Knowledge
	require.NoError(t, env.db.Where("id = ?", rtDocID).First(&rolledBack).Error)
	assert.Equal(t, "招聘手册.md", rolledBack.FileName)
	assert.Equal(t, wantRTPinyin, rolledBack.Pinyin, "rollback must restore previous pinyin")
	assert.Equal(t, wantRTInitials, rolledBack.PinyinInitials, "rollback must restore previous pinyin_initials")

	// 3. Cron-scheduled Space replace refreshes pinyin/pinyin_initials, sets pending_index,
	//    and enqueues ZERO immediate Asynq tasks (waiting for Cron window).
	env.queue.reset()
	fhCron := buildMultipartFileHeader(t, "研发规范.md", "# v2 cron")
	_, err = env.kgSvc.ReplaceKnowledgeFile(cronWriteCtx, cronDocID, fhCron, "研发部/研发规范.md", nil)
	require.NoError(t, err)

	var cronRow types.Knowledge
	require.NoError(t, env.db.Where("id = ?", cronDocID).First(&cronRow).Error)
	wantCronPinyin, wantCronInitials := pinyin.ForDocument("研发规范.md", "研发规范.md", "研发部")
	assert.Equal(t, types.ParseStatusPendingIndex, cronRow.ParseStatus)
	assert.Equal(t, wantCronPinyin, cronRow.Pinyin, "cron space replace must refresh pinyin")
	assert.Equal(t, wantCronInitials, cronRow.PinyinInitials, "cron space replace must refresh pinyin_initials")
	assert.Empty(t, env.queue.documentProcessPayloads(t), "cron-scheduled Space must NOT enqueue immediate Asynq task on ReplaceKnowledgeFile")
}
