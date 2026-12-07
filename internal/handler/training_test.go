package handler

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
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubTrainingSettingSvc struct {
	interfaces.SystemSettingService
	vals map[string]string
}

func (s *stubTrainingSettingSvc) GetString(_ context.Context, key, _ string, def string) string {
	if s.vals != nil {
		if v, ok := s.vals[key]; ok {
			return v
		}
	}
	return def
}

func (s *stubTrainingSettingSvc) Update(_ context.Context, key string, rawValue any) (*types.SystemSetting, error) {
	if s.vals == nil {
		s.vals = make(map[string]string)
	}
	if str, ok := rawValue.(string); ok {
		s.vals[key] = str
	}
	return &types.SystemSetting{Key: key}, nil
}

type stubTrainingReranker struct {
	activeVer    string
	candidateVer *string
}

func (r *stubTrainingReranker) Info(_ context.Context) (*regulation.RerankerInfo, error) {
	return &regulation.RerankerInfo{
		ModelID:          regulation.DefaultRerankerBaseModel,
		ActiveVersion:    r.activeVer,
		CandidateVersion: r.candidateVer,
	}, nil
}
func (r *stubTrainingReranker) Load(_ context.Context, version, _ string) error {
	v := version
	r.candidateVer = &v
	return nil
}
func (r *stubTrainingReranker) Promote(_ context.Context) error {
	if r.candidateVer != nil {
		r.activeVer = *r.candidateVer
		r.candidateVer = nil
	}
	return nil
}
func (r *stubTrainingReranker) Unload(_ context.Context, _ string) error {
	r.candidateVer = nil
	return nil
}
func (r *stubTrainingReranker) Reload(_ context.Context, version string) error {
	r.activeVer = version
	r.candidateVer = nil
	return nil
}
func (r *stubTrainingReranker) RerankSlot(_ context.Context, _, _ string, texts []string) ([]regulation.RerankerScoreItem, error) {
	out := make([]regulation.RerankerScoreItem, 0, len(texts))
	for i := range texts {
		out = append(out, regulation.RerankerScoreItem{Index: i, Score: 1.0 - float64(i)*0.1})
	}
	return out, nil
}

func newTestTrainingHandlerEngine(t *testing.T) (*gin.Engine, interfaces.TrainingRepository) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db := mivosqlite.OpenInMemoryDB(t)
	trainingRepo := repository.NewTrainingRepository(db)
	regRepo := repository.NewRegulationRepository(db)
	kgRepo := repository.NewKnowledgeRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	kbRepo := repository.NewKnowledgeBaseRepository(db)

	settings := &stubTrainingSettingSvc{vals: map[string]string{}}
	reranker := &stubTrainingReranker{activeVer: "base"}

	svc := regulation.NewTrainingServiceWithOptions(
		trainingRepo, regRepo, kgRepo, chunkRepo, kbRepo,
		nil, nil, nil, nil, nil, settings, nil,
		regulation.WithRerankerClient(reranker),
		regulation.WithCandidateRetriever(nil),
		regulation.WithExportDir(t.TempDir()),
		regulation.WithModelsDir(t.TempDir()),
	)
	h := NewTrainingHandler(svc)

	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 1,
			UserID:   "sysadmin-1",
			Role:     types.TenantRoleOwner,
		})
		ctx = types.WithExecutionTenant(ctx, 1)
		ctx = context.WithValue(ctx, types.UserIDContextKey, "sysadmin-1")
		ctx = context.WithValue(ctx, types.SystemAdminContextKey, true)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})

	v1 := r.Group("/api/v1")
	v1.POST("/citation-corrections", h.CreateCitationCorrection)
	tr := v1.Group("/training")
	tr.GET("/config", h.GetTrainingConfig)
	tr.PUT("/config", h.UpdateTrainingConfig)
	tr.POST("/synthesize", h.TriggerSynthesize)
	tr.GET("/samples", h.ListTrainingSamples)
	tr.PATCH("/samples/:id", h.UpdateTrainingSampleState)
	tr.GET("/golden-items", h.ListGoldenItems)
	tr.POST("/golden-items", h.CreateGoldenItem)
	tr.PUT("/golden-items/:id", h.UpdateGoldenItem)
	tr.DELETE("/golden-items/:id", h.DeleteGoldenItem)
	tr.GET("/exports", h.ListTrainingExports)
	tr.POST("/exports", h.CreateTrainingExport)
	tr.GET("/exports/:id/download", h.DownloadTrainingExport)
	tr.GET("/models", h.ListModelVersions)
	tr.POST("/models", h.ImportModelVersion)
	tr.POST("/models/:id/evaluate", h.EvaluateModelVersion)
	tr.POST("/models/:id/activate", h.ActivateModelVersion)
	tr.POST("/models/:id/rollback", h.RollbackModelVersion)

	return r, trainingRepo
}

func TestTrainingHandler_ValidationExportDownloadAndMultipartUpload(t *testing.T) {
	engine, trainingRepo := newTestTrainingHandlerEngine(t)

	// 1. Invalid query params rejected with 400.
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/training/samples?page=abc", nil))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/training/golden-items?trap_only=notabool", nil))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 2. PUT /training/config updates Teacher Model and GET reflects it.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/training/config", bytes.NewBufferString(`{"teacher_model_id":"teacher-v1"}`))
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var cfgResp struct {
		Success bool                              `json:"success"`
		Data    regulation.TrainingConfigResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cfgResp))
	assert.True(t, cfgResp.Success)
	assert.Equal(t, "teacher-v1", cfgResp.Data.TeacherModelID)
	assert.Equal(t, "base", cfgResp.Data.RerankerActiveVersion)

	// 3. POST /training/synthesize tolerates empty body without EOF 400.
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/training/synthesize", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// 4. Seed active sample, create export, and download valid zip binary.
	require.NoError(t, trainingRepo.CreateTrainingSample(context.Background(), &types.TrainingSample{
		TenantID:            1,
		Query:               "资本充足率最低标准？",
		PositiveKnowledgeID: "doc-1",
		PositiveClauseKey:   "a1",
		PositiveText:        "第一条 核心一级资本充足率不得低于5%。",
		Negatives: types.TrainingNegativeList{
			{KnowledgeID: "doc-2", ClauseKey: "a2", Text: "第二条 流动性比率要求。", Origin: "mined"},
		},
		Origin: types.TrainingSampleOriginSynthetic,
		State:  types.TrainingSampleStateActive,
	}))

	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/training/exports", bytes.NewBufferString(`{}`)))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	var expResp struct {
		Success bool                 `json:"success"`
		Data    types.TrainingExport `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &expResp))
	require.True(t, expResp.Success)
	assert.Equal(t, 1, expResp.Data.SampleCount)

	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/training/exports/"+expResp.Data.ID+"/download", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/zip", rec.Header().Get("Content-Type"))
	assert.Contains(t, rec.Header().Get("Content-Disposition"), expResp.Data.ID+".zip")
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))

	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	require.NoError(t, err)
	assert.Len(t, zr.File, 2)

	// 5. Multipart model upload without file -> 400; with valid weights.tar.gz -> 201.
	var badForm bytes.Buffer
	mwBad := multipart.NewWriter(&badForm)
	_ = mwBad.WriteField("version", "reranker-v1")
	_ = mwBad.Close()
	reqBad := httptest.NewRequest(http.MethodPost, "/api/v1/training/models", &badForm)
	reqBad.Header.Set("Content-Type", mwBad.FormDataContentType())
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, reqBad)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	var tarBuf bytes.Buffer
	gzw := gzip.NewWriter(&tarBuf)
	tw := tar.NewWriter(gzw)
	cfgBytes := []byte(`{"model_type":"xlm-roberta"}`)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "config.json", Mode: 0o644, Size: int64(len(cfgBytes))}))
	_, err = tw.Write(cfgBytes)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gzw.Close())
	sum := sha256.Sum256(tarBuf.Bytes())
	shaHex := hex.EncodeToString(sum[:])

	var formBuf bytes.Buffer
	mw := multipart.NewWriter(&formBuf)
	require.NoError(t, mw.WriteField("version", "reranker-v20261206"))
	require.NoError(t, mw.WriteField("sha256", shaHex))
	require.NoError(t, mw.WriteField("export_id", expResp.Data.ID))
	fw, err := mw.CreateFormFile("file", "weights.tar.gz")
	require.NoError(t, err)
	_, err = io.Copy(fw, bytes.NewReader(tarBuf.Bytes()))
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	reqUp := httptest.NewRequest(http.MethodPost, "/api/v1/training/models", &formBuf)
	reqUp.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, reqUp)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	var mvResp struct {
		Success bool               `json:"success"`
		Data    types.ModelVersion `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &mvResp))
	assert.True(t, mvResp.Success)
	assert.Equal(t, "reranker-v20261206", mvResp.Data.Version)
	assert.Equal(t, shaHex, mvResp.Data.SHA256)
	assert.Equal(t, types.ModelVersionStateUploaded, mvResp.Data.State)
}
