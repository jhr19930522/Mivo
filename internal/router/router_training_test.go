package router

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type inMemoryTransport struct {
	handler http.Handler
}

func (rt inMemoryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body == nil {
		req.Body = http.NoBody
	}
	rec := httptest.NewRecorder()
	rt.handler.ServeHTTP(rec, req)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

type mockRerankerServer struct {
	mu           sync.Mutex
	token        string
	activeVer    string
	candidateVer *string
	scoreBySlot  map[string]map[string]float64
	unloadCount  int
	promoteCount int
	reloadCount  int
}

func (m *mockRerankerServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()

	checkToken := func() bool {
		if r.Header.Get("X-Internal-Token") != m.token {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden"}`))
			return false
		}
		return true
	}

	raw, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/info":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model_id":              regulation.DefaultRerankerBaseModel,
			"active_version":        m.activeVer,
			"candidate_version":     m.candidateVer,
			"device":                "cpu",
			"max_batch_tokens":      2048,
			"max_client_batch_size": 32,
		})
	case r.Method == http.MethodPost && r.URL.Path == "/models/load":
		if !checkToken() {
			return
		}
		var req struct {
			Version string `json:"version"`
		}
		_ = json.Unmarshal(raw, &req)
		v := req.Version
		m.candidateVer = &v
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "loaded", "version": v})
	case r.Method == http.MethodPost && r.URL.Path == "/models/promote":
		if !checkToken() {
			return
		}
		if m.candidateVer == nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		m.promoteCount++
		m.activeVer = *m.candidateVer
		m.candidateVer = nil
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "promoted", "active_version": m.activeVer})
	case r.Method == http.MethodPost && r.URL.Path == "/models/unload":
		if !checkToken() {
			return
		}
		m.unloadCount++
		m.candidateVer = nil
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "unloaded"})
	case r.Method == http.MethodPost && r.URL.Path == "/reload":
		if !checkToken() {
			return
		}
		var req struct {
			Version string `json:"version"`
		}
		_ = json.Unmarshal(raw, &req)
		m.reloadCount++
		m.activeVer = req.Version
		m.candidateVer = nil
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "reloaded", "active_version": m.activeVer})
	case r.Method == http.MethodPost && r.URL.Path == "/rerank":
		slot := r.Header.Get("X-Model-Slot")
		if slot == "" {
			slot = "active"
		}
		if slot == "candidate" && m.candidateVer == nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		var req struct {
			Query string   `json:"query"`
			Texts []string `json:"texts"`
		}
		_ = json.Unmarshal(raw, &req)
		rules := m.scoreBySlot[slot]
		out := make([]regulation.RerankerScoreItem, 0, len(req.Texts))
		for idx, txt := range req.Texts {
			score := 0.1
			for substr, val := range rules {
				if strings.Contains(txt, substr) {
					score = val
					break
				}
			}
			out = append(out, regulation.RerankerScoreItem{Index: idx, Score: score})
		}
		for i := 0; i < len(out); i++ {
			for j := i + 1; j < len(out); j++ {
				if out[j].Score > out[i].Score {
					out[i], out[j] = out[j], out[i]
				}
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type trainingRouterEnv struct {
	engine       *gin.Engine
	db           *gorm.DB
	queue        *recordingTaskEnqueuer
	rerankerMock *mockRerankerServer
	trainingRepo interfaces.TrainingRepository
	regRepo      interfaces.RegulationRepository
	chunkRepo    interfaces.ChunkRepository
	taskHandler  interfaces.TaskHandler
}

func newTrainingRouterEnv(t *testing.T) *trainingRouterEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db := mivosqlite.OpenInMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&types.User{}, &types.SystemSetting{}))
	for _, u := range []*types.User{
		{ID: "sysadmin-1", Username: "SysAdmin", Email: "sysadmin@mivo.test", TenantID: 1, IsActive: true, IsSystemAdmin: true},
		{ID: "owner-1", Username: "Owner", Email: "owner@mivo.test", TenantID: 1, IsActive: true},
		{ID: "editor-1", Username: "Editor", Email: "editor@mivo.test", TenantID: 1, IsActive: true},
		{ID: "contrib-1", Username: "Contrib", Email: "contrib@mivo.test", TenantID: 1, IsActive: true},
		{ID: "viewer-1", Username: "Viewer", Email: "viewer@mivo.test", TenantID: 1, IsActive: true},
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
	trainingRepo := apprepo.NewTrainingRepository(db)
	settingRepo := apprepo.NewSystemSettingRepository(db)

	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}

	settingSvc := service.NewSystemSettingService(settingRepo, nil, nil, cfg)
	spaceSvc := service.NewSpaceMemberService(spaceMemberRepo, kbRepo, userRepo, nil)
	kbSvc := service.NewKnowledgeBaseService(
		kbRepo, kgRepo, chunkRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		queue, nil, nil, nil, nil, nil, nil, nil, nil, spaceSvc,
	)

	mockReranker := &mockRerankerServer{
		token:     "test-internal-token",
		activeVer: "base",
		scoreBySlot: map[string]map[string]float64{
			"active": {
				"[TRAP-POS]": 0.90,
				"[TRAP-NEG]": 0.40,
				"[NORM-POS]": 0.35,
				"[NORM-NEG]": 0.80,
			},
			"candidate": {
				"[TRAP-POS]": 0.95,
				"[TRAP-NEG]": 0.25,
				"[NORM-POS]": 0.92,
				"[NORM-NEG]": 0.20,
			},
		},
	}
	rerankerClient := regulation.NewRerankerAdminClient(
		"http://mivo-reranker.test",
		"test-internal-token",
		"",
		&http.Client{Transport: inMemoryTransport{handler: mockReranker}},
	)

	trainingSvc := regulation.NewTrainingServiceWithOptions(
		trainingRepo,
		regRepo,
		kgRepo,
		chunkRepo,
		kbRepo,
		kbSvc,
		nil,
		nil,
		spaceSvc,
		nil,
		settingSvc,
		queue,
		regulation.WithRerankerClient(rerankerClient),
		regulation.WithCandidateRetriever(nil),
		regulation.WithExportDir(t.TempDir()),
		regulation.WithModelsDir(t.TempDir()),
	)
	trainingHandler := handler.NewTrainingHandler(trainingSvc)
	trainingTaskHandler := service.NewKnowledgeTrainingService(trainingSvc)

	guards := newRBACGuards(cfg, nil, nil, nil, nil, nil, kbSvc, nil, nil, nil, nil, spaceSvc)

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		uid := c.GetHeader("X-Test-User")
		role := types.TenantRole(c.GetHeader("X-Test-Tenant-Role"))
		if role == "" {
			role = types.TenantRoleOwner
		}
		isSysAdmin := c.GetHeader("X-Test-System-Admin") == "true"

		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 1,
			UserID:   uid,
			Role:     role,
		})
		ctx = types.WithExecutionTenant(ctx, 1)
		ctx = context.WithValue(ctx, types.TenantRoleContextKey, role)
		ctx = context.WithValue(ctx, types.UserIDContextKey, uid)
		ctx = context.WithValue(ctx, types.SystemAdminContextKey, isSysAdmin)
		c.Request = c.Request.WithContext(ctx)
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), uid)
		c.Set(types.SystemAdminContextKey.String(), isSysAdmin)
		c.Next()
	})

	v1 := r.Group("/api/v1")
	RegisterTrainingRoutes(v1, trainingHandler, guards)

	return &trainingRouterEnv{
		engine:       r,
		db:           db,
		queue:        queue,
		rerankerMock: mockReranker,
		trainingRepo: trainingRepo,
		regRepo:      regRepo,
		chunkRepo:    chunkRepo,
		taskHandler:  trainingTaskHandler,
	}
}

func (e *trainingRouterEnv) doJSON(t *testing.T, userID string, sysAdmin bool, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(body))
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("X-Test-User", userID)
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

func buildValidWeightsUploadBody(t *testing.T, version string) (*bytes.Buffer, string, string) {
	t.Helper()
	var tarBuf bytes.Buffer
	gzw := gzip.NewWriter(&tarBuf)
	tw := tar.NewWriter(gzw)
	cfgBytes := []byte(`{"architectures":["XLMRobertaForSequenceClassification"]}`)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "config.json", Mode: 0o644, Size: int64(len(cfgBytes))}))
	_, err := tw.Write(cfgBytes)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gzw.Close())

	sum := sha256.Sum256(tarBuf.Bytes())
	shaHex := hex.EncodeToString(sum[:])

	var formBuf bytes.Buffer
	mw := multipart.NewWriter(&formBuf)
	require.NoError(t, mw.WriteField("version", version))
	require.NoError(t, mw.WriteField("sha256", shaHex))
	fw, err := mw.CreateFormFile("file", "weights.tar.gz")
	require.NoError(t, err)
	_, err = io.Copy(fw, bytes.NewReader(tarBuf.Bytes()))
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	return &formBuf, mw.FormDataContentType(), shaHex
}

func TestTrainingRoutes_SystemAdminRBACMatrix(t *testing.T) {
	env := newTrainingRouterEnv(t)

	// Every /api/v1/training/* route MUST deny non-SystemAdmin callers (even workspace Owner!) with 403.
	adminEndpoints := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/training/config", nil},
		{http.MethodPut, "/api/v1/training/config", map[string]any{"teacher_model_id": "m1"}},
		{http.MethodPost, "/api/v1/training/synthesize", map[string]any{}},
		{http.MethodGet, "/api/v1/training/samples", nil},
		{http.MethodPatch, "/api/v1/training/samples/s1", map[string]any{"state": "rejected"}},
		{http.MethodGet, "/api/v1/training/golden-items", nil},
		{http.MethodPost, "/api/v1/training/golden-items", map[string]any{"query": "q", "expected": []map[string]string{{"knowledge_id": "d", "clause_key": "a1"}}}},
		{http.MethodPut, "/api/v1/training/golden-items/g1", map[string]any{"query": "q", "expected": []map[string]string{{"knowledge_id": "d", "clause_key": "a1"}}}},
		{http.MethodDelete, "/api/v1/training/golden-items/g1", nil},
		{http.MethodGet, "/api/v1/training/exports", nil},
		{http.MethodPost, "/api/v1/training/exports", map[string]any{}},
		{http.MethodGet, "/api/v1/training/exports/e1/download", nil},
		{http.MethodGet, "/api/v1/training/models", nil},
		{http.MethodPost, "/api/v1/training/models", map[string]any{}},
		{http.MethodPost, "/api/v1/training/models/m1/evaluate", nil},
		{http.MethodPost, "/api/v1/training/models/m1/activate", nil},
		{http.MethodPost, "/api/v1/training/models/m1/rollback", nil},
	}

	for _, ep := range adminEndpoints {
		rec := env.doJSON(t, "owner-1", false, ep.method, ep.path, ep.body)
		assert.Equal(t, http.StatusForbidden, rec.Code, "%s %s must be forbidden for non-SystemAdmin", ep.method, ep.path)
	}
}

func TestTrainingRoutes_EndToEndWave2Lifecycle(t *testing.T) {
	env := newTrainingRouterEnv(t)

	// Seed Regulation Mode Space, Documents, Clauses, and Chunks.
	space := &types.KnowledgeBase{
		ID:               "space-reg-w2",
		TenantID:         1,
		Name:             "合规制度库",
		Type:             types.KnowledgeBaseTypeDocument,
		SpaceType:        types.SpaceTypeDepartmentProject,
		CreatorID:        "sysadmin-1",
		RegulationConfig: &types.RegulationConfig{Enabled: true},
	}
	space.EnsureDefaults()
	require.NoError(t, env.db.Create(space).Error)
	for _, m := range []types.SpaceMember{
		{SpaceID: space.ID, UserID: "sysadmin-1", Role: types.SpaceRoleSpaceAdmin},
		{SpaceID: space.ID, UserID: "editor-1", Role: types.SpaceRoleEditor},
		{SpaceID: space.ID, UserID: "contrib-1", Role: types.SpaceRoleContributor},
		{SpaceID: space.ID, UserID: "viewer-1", Role: types.SpaceRoleViewer},
	} {
		require.NoError(t, env.db.Create(&m).Error)
	}

	docRisk := &types.Knowledge{ID: "doc-risk", TenantID: 1, KnowledgeBaseID: space.ID, CreatorID: "contrib-1", Title: "风险参与指引", ParseStatus: types.ParseStatusCompleted}
	docXfer := &types.Knowledge{ID: "doc-xfer", TenantID: 1, KnowledgeBaseID: space.ID, CreatorID: "editor-1", Title: "信贷转让办法", ParseStatus: types.ParseStatusCompleted}
	require.NoError(t, env.db.Create(docRisk).Error)
	require.NoError(t, env.db.Create(docXfer).Error)

	require.NoError(t, env.regRepo.UpsertClauses(context.Background(), docRisk.ID, []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: space.ID, ClauseKey: "a5", Label: "第五条", Breadcrumb: "风险参与 > 第五条", Ordinal: 1, ContentHash: "h1"},
		{TenantID: 1, KnowledgeBaseID: space.ID, ClauseKey: "a8", Label: "第八条", Breadcrumb: "风险参与 > 第八条", Ordinal: 2, ContentHash: "h2"},
	}))
	require.NoError(t, env.chunkRepo.CreateChunks(context.Background(), []*types.Chunk{
		{ID: "c-risk-a5", TenantID: 1, KnowledgeBaseID: space.ID, KnowledgeID: docRisk.ID, ClauseKey: "a5", Content: "[TRAP-POS] 第五条 风险参与应计入表外信用风险加权资产。", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true},
		{ID: "c-xfer-a12", TenantID: 1, KnowledgeBaseID: space.ID, KnowledgeID: docXfer.ID, ClauseKey: "a12", Content: "[TRAP-NEG] 第十二条 信贷资产转让应当遵循真实性原则。", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true},
		{ID: "c-risk-a8", TenantID: 1, KnowledgeBaseID: space.ID, KnowledgeID: docRisk.ID, ClauseKey: "a8", Content: "[NORM-POS] 第八条 核心一级资本充足率不低于5%。", ChunkIndex: 1, ChunkType: types.ChunkTypeText, IsEnabled: true},
		{ID: "c-xfer-a20", TenantID: 1, KnowledgeBaseID: space.ID, KnowledgeID: docXfer.ID, ClauseKey: "a20", Content: "[NORM-NEG] 第二十条 流动性比例不得低于25%。", ChunkIndex: 1, ChunkType: types.ChunkTypeText, IsEnabled: true},
	}))

	// 1. Citation Correction RBAC: Viewer & Contributor denied 403; Editor succeeds 201 and creates active TrainingSample.
	corrReq := map[string]any{
		"session_id":           "s-1",
		"message_id":           "m-1",
		"query":                "风险参与怎么计量风险权重？",
		"wrong_knowledge_id":   docXfer.ID,
		"wrong_clause_key":     "a12",
		"correct_knowledge_id": docRisk.ID,
		"correct_clause_key":   "a5",
		"is_trap_candidate":    true,
	}
	assert.Equal(t, http.StatusForbidden, env.doJSON(t, "viewer-1", false, http.MethodPost, "/api/v1/citation-corrections", corrReq).Code)
	assert.Equal(t, http.StatusForbidden, env.doJSON(t, "contrib-1", false, http.MethodPost, "/api/v1/citation-corrections", corrReq).Code)

	rec := env.doJSON(t, "editor-1", false, http.MethodPost, "/api/v1/citation-corrections", corrReq)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var corrResp struct {
		Success bool                                      `json:"success"`
		Data    regulation.CreateCitationCorrectionResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &corrResp))
	require.True(t, corrResp.Success)
	require.NotEmpty(t, corrResp.Data.TrainingSampleID)

	// 2. Teacher Model Config & Synthesize trigger.
	rec = env.doJSON(t, "sysadmin-1", true, http.MethodPut, "/api/v1/training/config", map[string]any{
		"teacher_model_id": "teacher-qwen-max",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = env.doJSON(t, "sysadmin-1", true, http.MethodPost, "/api/v1/training/synthesize", map[string]any{
		"max_clauses": 5,
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var synResp struct {
		Success bool                               `json:"success"`
		Data    regulation.TriggerSynthesizeResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &synResp))
	assert.Equal(t, 2, synResp.Data.QueuedClauses)
	assert.Len(t, env.queue.TasksByType(types.TypeRegulationSynthesize), 1)

	// 3. Samples list & state toggle (reject -> restore).
	rec = env.doJSON(t, "sysadmin-1", true, http.MethodGet, "/api/v1/training/samples?origin=correction&state=active&page=1&page_size=20", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var sampleListResp struct {
		Success bool                   `json:"success"`
		Data    []types.TrainingSample `json:"data"`
		Total   int64                  `json:"total"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sampleListResp))
	assert.Equal(t, int64(1), sampleListResp.Total)

	rec = env.doJSON(t, "sysadmin-1", true, http.MethodPatch, "/api/v1/training/samples/"+corrResp.Data.TrainingSampleID, map[string]any{"state": "rejected"})
	require.Equal(t, http.StatusOK, rec.Code)
	rec = env.doJSON(t, "sysadmin-1", true, http.MethodPatch, "/api/v1/training/samples/"+corrResp.Data.TrainingSampleID, map[string]any{"state": "active"})
	require.Equal(t, http.StatusOK, rec.Code)

	// 4. Golden Dataset CRUD (1 trap item + 1 normal item).
	rec = env.doJSON(t, "sysadmin-1", true, http.MethodPost, "/api/v1/training/golden-items", map[string]any{
		"query":       "GOLDEN_ONLY_TRAP_QUERY",
		"expected":    []map[string]string{{"knowledge_id": docRisk.ID, "clause_key": "a5"}},
		"distractors": []map[string]string{{"knowledge_id": docXfer.ID, "clause_key": "a12"}},
		"is_trap":     true,
		"origin":      "correction",
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var trapResp struct {
		Success bool             `json:"success"`
		Data    types.GoldenItem `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &trapResp))

	rec = env.doJSON(t, "sysadmin-1", true, http.MethodPost, "/api/v1/training/golden-items", map[string]any{
		"query":       "核心一级资本充足率最低是多少？",
		"expected":    []map[string]string{{"knowledge_id": docRisk.ID, "clause_key": "a8"}},
		"distractors": []map[string]string{{"knowledge_id": docXfer.ID, "clause_key": "a20"}},
		"is_trap":     false,
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	// Filter trap_only=true returns only the trap item.
	rec = env.doJSON(t, "sysadmin-1", true, http.MethodGet, "/api/v1/training/golden-items?trap_only=true", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var goldenList struct {
		Success bool               `json:"success"`
		Data    []types.GoldenItem `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &goldenList))
	require.Len(t, goldenList.Data, 1)
	assert.Equal(t, trapResp.Data.ID, goldenList.Data[0].ID)

	// 5. Export zip excludes Golden Dataset and downloads cleanly.
	rec = env.doJSON(t, "sysadmin-1", true, http.MethodPost, "/api/v1/training/exports", map[string]any{})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var expResp struct {
		Success bool                 `json:"success"`
		Data    types.TrainingExport `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &expResp))
	assert.Equal(t, 1, expResp.Data.SampleCount)

	rec = env.doJSON(t, "sysadmin-1", true, http.MethodGet, "/api/v1/training/exports/"+expResp.Data.ID+"/download", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	require.NoError(t, err)
	for _, f := range zr.File {
		rc, openErr := f.Open()
		require.NoError(t, openErr)
		raw, _ := io.ReadAll(rc)
		_ = rc.Close()
		assert.NotContains(t, string(raw), "GOLDEN_ONLY_TRAP_QUERY")
	}

	// 6. Upload v1, evaluate (PASS), activate (Promote), upload v2-bad (FAIL trap -> rejected + unloaded),
	//    upload v3 (PASS + Activate -> retires v1), rollback to v1 (Reload).
	uploadModel := func(version string) types.ModelVersion {
		body, ct, _ := buildValidWeightsUploadBody(t, version)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/training/models", body)
		req.Header.Set("Content-Type", ct)
		req.Header.Set("X-Test-User", "sysadmin-1")
		req.Header.Set("X-Test-System-Admin", "true")
		r := httptest.NewRecorder()
		env.engine.ServeHTTP(r, req)
		require.Equal(t, http.StatusCreated, r.Code, r.Body.String())
		var mvResp struct {
			Success bool               `json:"success"`
			Data    types.ModelVersion `json:"data"`
		}
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &mvResp))
		return mvResp.Data
	}

	v1 := uploadModel("reranker-v1")
	// Activate before evaluation -> 400.
	assert.Equal(t, http.StatusBadRequest, env.doJSON(t, "sysadmin-1", true, http.MethodPost, "/api/v1/training/models/"+v1.ID+"/activate", nil).Code)

	// Evaluate v1 -> PASS.
	rec = env.doJSON(t, "sysadmin-1", true, http.MethodPost, "/api/v1/training/models/"+v1.ID+"/evaluate", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var evalResp struct {
		Success bool               `json:"success"`
		Data    types.ModelVersion `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &evalResp))
	require.NotNil(t, evalResp.Data.EvalReport)
	assert.True(t, evalResp.Data.EvalReport.GatePassed)
	assert.Equal(t, 0, evalResp.Data.EvalReport.TrapRegressions)

	// Activate v1 -> active!
	rec = env.doJSON(t, "sysadmin-1", true, http.MethodPost, "/api/v1/training/models/"+v1.ID+"/activate", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "reranker-v1", env.rerankerMock.activeVer)
	assert.Equal(t, 1, env.rerankerMock.promoteCount)

	// Upload v2-bad with trap regression -> rejected + candidate unloaded!
	v2Bad := uploadModel("reranker-v2-bad")
	env.rerankerMock.mu.Lock()
	env.rerankerMock.scoreBySlot["active"] = map[string]float64{"[TRAP-POS]": 0.95, "[TRAP-NEG]": 0.25, "[NORM-POS]": 0.92, "[NORM-NEG]": 0.20}
	env.rerankerMock.scoreBySlot["candidate"] = map[string]float64{"[TRAP-POS]": 0.30, "[TRAP-NEG]": 0.90, "[NORM-POS]": 0.98, "[NORM-NEG]": 0.10}
	env.rerankerMock.mu.Unlock()

	rec = env.doJSON(t, "sysadmin-1", true, http.MethodPost, "/api/v1/training/models/"+v2Bad.ID+"/evaluate", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &evalResp))
	assert.Equal(t, types.ModelVersionStateRejected, evalResp.Data.State)
	require.NotNil(t, evalResp.Data.EvalReport)
	assert.False(t, evalResp.Data.EvalReport.GatePassed)
	assert.Equal(t, 1, evalResp.Data.EvalReport.TrapRegressions)
	assert.Equal(t, 1, env.rerankerMock.unloadCount)
	assert.Equal(t, http.StatusBadRequest, env.doJSON(t, "sysadmin-1", true, http.MethodPost, "/api/v1/training/models/"+v2Bad.ID+"/activate", nil).Code)

	// Upload v3 (passes) -> activate (retires v1) -> rollback to v1!
	v3 := uploadModel("reranker-v3")
	env.rerankerMock.mu.Lock()
	env.rerankerMock.scoreBySlot["candidate"] = map[string]float64{"[TRAP-POS]": 0.98, "[TRAP-NEG]": 0.15, "[NORM-POS]": 0.96, "[NORM-NEG]": 0.12}
	env.rerankerMock.mu.Unlock()

	require.Equal(t, http.StatusOK, env.doJSON(t, "sysadmin-1", true, http.MethodPost, "/api/v1/training/models/"+v3.ID+"/evaluate", nil).Code)
	require.Equal(t, http.StatusOK, env.doJSON(t, "sysadmin-1", true, http.MethodPost, "/api/v1/training/models/"+v3.ID+"/activate", nil).Code)
	assert.Equal(t, "reranker-v3", env.rerankerMock.activeVer)

	rec = env.doJSON(t, "sysadmin-1", true, http.MethodPost, "/api/v1/training/models/"+v1.ID+"/rollback", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "reranker-v1", env.rerankerMock.activeVer)
	assert.Equal(t, 1, env.rerankerMock.reloadCount)

	// GET /config reflects live active version + stats.
	rec = env.doJSON(t, "sysadmin-1", true, http.MethodGet, "/api/v1/training/config", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var cfgResp struct {
		Success bool                              `json:"success"`
		Data    regulation.TrainingConfigResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cfgResp))
	assert.Equal(t, "teacher-qwen-max", cfgResp.Data.TeacherModelID)
	assert.Equal(t, "reranker-v1", cfgResp.Data.RerankerActiveVersion)
	require.NotNil(t, cfgResp.Data.Stats)
	assert.Equal(t, int64(2), cfgResp.Data.Stats.GoldenCount)
	assert.Equal(t, int64(1), cfgResp.Data.Stats.TrapCount)
}

type noopKnowledgeService struct{ interfaces.KnowledgeService }

func (noopKnowledgeService) GetRepository() interfaces.KnowledgeRepository { return nil }

type noopKBService struct {
	interfaces.KnowledgeBaseService
}
type noopTagService struct{ interfaces.KnowledgeTagService }
type noopDataSourceService struct{ interfaces.DataSourceService }
type noopTempDocService struct {
	interfaces.TemporaryDocumentService
}
type noopMemoryService struct{ interfaces.MemoryService }

func TestWave2TaskRegistration_SyncExecutorHasAllFiveWave2Types(t *testing.T) {
	exec := NewSyncTaskExecutor()
	regHandler := service.NewKnowledgeRegulationService(nil, nil, nil, nil, nil, nil, nil, nil)
	trainHandler := service.NewKnowledgeTrainingService(nil)

	RegisterSyncHandlers(SyncTaskParams{
		Executor:             exec,
		KnowledgeService:     noopKnowledgeService{},
		KnowledgeBaseService: noopKBService{},
		TagService:           noopTagService{},
		DataSourceService:    noopDataSourceService{},
		ChunkExtractor:       regHandler,
		DataTableSummary:     regHandler,
		ImageMultimodal:      regHandler,
		KnowledgePostProcess: regHandler,
		KnowledgeAutoTag:     regHandler,
		SpaceAutoTagBackfill: regHandler,
		KnowledgeRegulation:  regHandler,
		KnowledgeTraining:    trainHandler,
		KnowledgeBaseProfile: regHandler,
		WikiIngest:           regHandler,
		TemporaryDocument:    noopTempDocService{},
		MemoryService:        noopMemoryService{},
	})

	wave2Types := []string{
		types.TypeRegulationEnrich,
		types.TypeRegulationRelations,
		types.TypeRegulationTables,
		types.TypeRegulationSynthesize,
		types.TypeRegulationMineNegatives,
	}
	exec.mu.RLock()
	defer exec.mu.RUnlock()
	for _, tt := range wave2Types {
		_, registered := exec.handlers[tt]
		assert.True(t, registered, "Wave 2 task type %s must be registered on SyncTaskExecutor", tt)
	}
}

func TestKnowledgeTrainingTaskHandler_DispatchesMineNegatives(t *testing.T) {
	env := newTrainingRouterEnv(t)
	sample := &types.TrainingSample{
		TenantID:            1,
		Query:               "风险参与计入表外吗？",
		PositiveKnowledgeID: "doc-risk",
		PositiveClauseKey:   "a5",
		PositiveText:        "第五条 风险参与应计入表外信用风险加权资产。",
		Origin:              types.TrainingSampleOriginSynthetic,
		State:               types.TrainingSampleStateActive,
	}
	require.NoError(t, env.trainingRepo.CreateTrainingSample(context.Background(), sample))

	payload, err := json.Marshal(types.RegulationMineNegativesPayload{
		TenantID: 1,
		SampleID: sample.ID,
		TopK:     10,
	})
	require.NoError(t, err)
	require.NoError(t, env.taskHandler.Handle(context.Background(), asynq.NewTask(types.TypeRegulationMineNegatives, payload)))

	// Unexpected task type returns an error.
	assert.Error(t, env.taskHandler.Handle(context.Background(), asynq.NewTask("unknown:task", nil)))
}
