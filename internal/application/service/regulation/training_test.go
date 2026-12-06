package regulation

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
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type tarTestEntry struct {
	Name     string
	Body     []byte
	Typeflag byte
	Linkname string
}

func buildTarGzBytes(t *testing.T, entries []tarTestEntry) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for _, e := range entries {
		tf := e.Typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.Name,
			Mode:     0o644,
			Size:     int64(len(e.Body)),
			Typeflag: tf,
			Linkname: e.Linkname,
		}
		require.NoError(t, tw.WriteHeader(hdr))
		if tf == tar.TypeReg && len(e.Body) > 0 {
			_, err := tw.Write(e.Body)
			require.NoError(t, err)
		}
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gzw.Close())
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:])
}

func TestTrainingExport_ContractAndNeverExportsGoldenDataset(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	trainingRepo := repository.NewTrainingRepository(db)
	exportDir := t.TempDir()

	svc := NewTrainingServiceWithOptions(
		trainingRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		WithExportDir(exportDir),
	)

	// Seed 2 active samples (1 synthetic, 1 correction), 1 rejected sample, AND 2 Golden Dataset items.
	sActive1 := &types.TrainingSample{
		TenantID:            1,
		Query:               "风险参与是否计入表外信用风险加权资产？",
		PositiveKnowledgeID: "doc-1",
		PositiveClauseKey:   "a5",
		PositiveText:        "第五条 风险参与计入表外信用风险加权资产。",
		Negatives: types.TrainingNegativeList{
			{KnowledgeID: "doc-2", ClauseKey: "a12", Text: "第十二条 信贷资产转让应当遵循真实性原则。", Origin: "correction"},
		},
		Origin: types.TrainingSampleOriginCorrection,
		State:  types.TrainingSampleStateActive,
	}
	sActive2 := &types.TrainingSample{
		TenantID:            1,
		Query:               "核心一级资本最低比率是多少？",
		PositiveKnowledgeID: "doc-3",
		PositiveClauseKey:   "a1",
		PositiveText:        "第一条 核心一级资本充足率不得低于5%。",
		Negatives: types.TrainingNegativeList{
			{KnowledgeID: "doc-3", ClauseKey: "a2", Text: "第二条 储备资本要求为2.5%。", Origin: "mined"},
		},
		Origin: types.TrainingSampleOriginSynthetic,
		State:  types.TrainingSampleStateActive,
	}
	sRejected := &types.TrainingSample{
		TenantID:            1,
		Query:               "被剔除的无效训练样本",
		PositiveKnowledgeID: "doc-3",
		PositiveClauseKey:   "a3",
		PositiveText:        "第三条 不应导出。",
		Origin:              types.TrainingSampleOriginSynthetic,
		State:               types.TrainingSampleStateRejected,
	}
	for _, s := range []*types.TrainingSample{sActive1, sActive2, sRejected} {
		require.NoError(t, trainingRepo.CreateTrainingSample(context.Background(), s))
	}

	require.NoError(t, trainingRepo.CreateGoldenItem(context.Background(), &types.GoldenItem{
		TenantID:  1,
		Query:     "GOLDEN_SECRET_NEVER_EXPORT_TRAP_QUERY",
		Expected:  types.ClauseRefList{{KnowledgeID: "doc-1", ClauseKey: "a5"}},
		IsTrap:    true,
		CreatedBy: "sysadmin-1",
	}))

	ctx := callerCtx(1, "sysadmin-1", types.TenantRoleOwner)
	exp, err := svc.CreateExport(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, exp.SampleCount)
	assert.Equal(t, "sysadmin-1", exp.CreatedBy)

	// Verify archive resolves safely and matches trainer/dataset.py schema verbatim.
	gotExp, archivePath, err := svc.ResolveExportArchive(ctx, exp.ID)
	require.NoError(t, err)
	assert.Equal(t, exp.ID, gotExp.ID)

	zr, err := zip.OpenReader(archivePath)
	require.NoError(t, err)
	defer zr.Close()

	files := make(map[string][]byte)
	for _, f := range zr.File {
		rc, openErr := f.Open()
		require.NoError(t, openErr)
		data, readErr := io.ReadAll(rc)
		require.NoError(t, readErr)
		require.NoError(t, rc.Close())
		files[f.Name] = data
	}

	require.Contains(t, files, "manifest.json")
	require.Contains(t, files, "samples.jsonl")

	var manifest struct {
		ExportID      string `json:"export_id"`
		CreatedAt     string `json:"created_at"`
		SampleCount   int    `json:"sample_count"`
		BaseModel     string `json:"base_model"`
		SchemaVersion int    `json:"schema_version"`
		SHA256Samples string `json:"sha256_samples"`
	}
	require.NoError(t, json.Unmarshal(files["manifest.json"], &manifest))
	assert.Equal(t, exp.ID, manifest.ExportID)
	assert.Equal(t, 2, manifest.SampleCount)
	assert.Equal(t, DefaultRerankerBaseModel, manifest.BaseModel)
	assert.Equal(t, ExportBundleSchemaVersion, manifest.SchemaVersion)

	actualSum := sha256.Sum256(files["samples.jsonl"])
	assert.Equal(t, hex.EncodeToString(actualSum[:]), manifest.SHA256Samples)

	jsonlText := string(files["samples.jsonl"])
	assert.NotContains(t, jsonlText, "GOLDEN_SECRET_NEVER_EXPORT_TRAP_QUERY", "Golden Dataset must NEVER be exported")
	assert.NotContains(t, jsonlText, "被剔除的无效训练样本", "rejected samples must NEVER be exported")

	lines := strings.Split(strings.TrimSpace(jsonlText), "\n")
	require.Len(t, lines, 2)
	for _, line := range lines {
		var row exportSampleRow
		require.NoError(t, json.Unmarshal([]byte(line), &row))
		assert.NotEmpty(t, row.ID)
		assert.NotEmpty(t, row.Query)
		require.Len(t, row.Pos, 1)
		require.NotEmpty(t, row.Neg)
	}

	// Verify exported samples were stamped with last_export_id, rejected sample was not.
	r1, err := trainingRepo.GetTrainingSample(ctx, sActive1.ID)
	require.NoError(t, err)
	require.NotNil(t, r1.LastExportID)
	assert.Equal(t, exp.ID, *r1.LastExportID)

	rRej, err := trainingRepo.GetTrainingSample(ctx, sRejected.ID)
	require.NoError(t, err)
	assert.Nil(t, rRej.LastExportID)
}

func TestImportModelVersion_SecurityValidationAndExtraction(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	trainingRepo := repository.NewTrainingRepository(db)
	modelsDir := t.TempDir()

	svc := NewTrainingServiceWithOptions(
		trainingRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		WithModelsDir(modelsDir),
		WithModelSizeLimits(1<<20, 4096), // small cap to test oversized archive guard
	)
	ctx := callerCtx(1, "sysadmin-1", types.TenantRoleOwner)

	validTar, validSHA := buildTarGzBytes(t, []tarTestEntry{
		{Name: "config.json", Body: []byte(`{"architectures":["XLMRobertaForSequenceClassification"]}`)},
		{Name: "tokenizer_config.json", Body: []byte(`{"model_max_length":512}`)},
		{Name: "model.safetensors", Body: []byte("fake-weights-bytes")},
	})

	// 1. Unsafe version tags rejected.
	for _, badVer := range []string{"../escape", ".hidden", "v1/v2", "v1..v2"} {
		_, err := svc.ImportModelVersion(ctx, badVer, validSHA, "", bytes.NewReader(validTar))
		require.Error(t, err, "version %q must be rejected", badVer)
	}

	// 2. SHA-256 mismatch rejected without extracting.
	_, err := svc.ImportModelVersion(ctx, "reranker-v1", strings.Repeat("0", 64), "", bytes.NewReader(validTar))
	require.Error(t, err)
	_, statErr := os.Stat(filepath.Join(modelsDir, "reranker-v1"))
	assert.True(t, os.IsNotExist(statErr))

	// 3. Tar-slip traversal rejected.
	slipTar, slipSHA := buildTarGzBytes(t, []tarTestEntry{
		{Name: "../escaped.txt", Body: []byte("boom")},
		{Name: "config.json", Body: []byte(`{}`)},
	})
	_, err = svc.ImportModelVersion(ctx, "reranker-slip", slipSHA, "", bytes.NewReader(slipTar))
	require.Error(t, err)

	// 4. Absolute path rejected.
	absTar, absSHA := buildTarGzBytes(t, []tarTestEntry{
		{Name: "/etc/passwd", Body: []byte("boom")},
		{Name: "config.json", Body: []byte(`{}`)},
	})
	_, err = svc.ImportModelVersion(ctx, "reranker-abs", absSHA, "", bytes.NewReader(absTar))
	require.Error(t, err)

	// 5. Symlink rejected.
	symTar, symSHA := buildTarGzBytes(t, []tarTestEntry{
		{Name: "evil-link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		{Name: "config.json", Body: []byte(`{}`)},
	})
	_, err = svc.ImportModelVersion(ctx, "reranker-sym", symSHA, "", bytes.NewReader(symTar))
	require.Error(t, err)

	// 6. Oversized extracted archive rejected (> 4096 bytes limit).
	bigTar, bigSHA := buildTarGzBytes(t, []tarTestEntry{
		{Name: "config.json", Body: []byte(`{}`)},
		{Name: "model.safetensors", Body: bytes.Repeat([]byte("A"), 5000)},
	})
	_, err = svc.ImportModelVersion(ctx, "reranker-big", bigSHA, "", bytes.NewReader(bigTar))
	require.Error(t, err)

	// 7. Missing config.json rejected.
	noCfgTar, noCfgSHA := buildTarGzBytes(t, []tarTestEntry{
		{Name: "model.safetensors", Body: []byte("weights")},
	})
	_, err = svc.ImportModelVersion(ctx, "reranker-nocfg", noCfgSHA, "", bytes.NewReader(noCfgTar))
	require.Error(t, err)

	// 8. Valid archive succeeds & extracts config.json + weights cleanly.
	mv, err := svc.ImportModelVersion(ctx, "reranker-v20261206", validSHA, "exp-1", bytes.NewReader(validTar))
	require.NoError(t, err)
	assert.Equal(t, "reranker-v20261206", mv.Version)
	assert.Equal(t, validSHA, mv.SHA256)
	assert.Equal(t, types.ModelVersionStateUploaded, mv.State)
	_, statErr = os.Stat(filepath.Join(modelsDir, "reranker-v20261206", "config.json"))
	require.NoError(t, statErr)

	// 9. Duplicate version tag rejected with 409 Conflict.
	_, err = svc.ImportModelVersion(ctx, "reranker-v20261206", validSHA, "", bytes.NewReader(validTar))
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, http.StatusConflict, appErr.HTTPCode)
}

func TestGoldenGatekeeper_PassFailActivateAndRollback(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	trainingRepo := repository.NewTrainingRepository(db)
	regRepo := repository.NewRegulationRepository(db)
	kgRepo := repository.NewKnowledgeRepository(db)
	chunkRepo := repository.NewChunkRepository(db)

	require.NoError(t, db.Create(&types.Knowledge{ID: "doc-risk", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "风险参与指引"}).Error)
	require.NoError(t, db.Create(&types.Knowledge{ID: "doc-transfer", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "信贷转让办法"}).Error)
	require.NoError(t, chunkRepo.CreateChunks(context.Background(), []*types.Chunk{
		{ID: "c1", TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: "doc-risk", ClauseKey: "a5", Content: "[TRAP-EXPECTED] 第五条 风险参与计入表外信用风险加权资产。", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true},
		{ID: "c2", TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: "doc-transfer", ClauseKey: "a12", Content: "[TRAP-DISTRACTOR] 第十二条 信贷资产转让遵循真实性原则。", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true},
		{ID: "c3", TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: "doc-risk", ClauseKey: "a8", Content: "[NORM-EXPECTED] 第八条 核心一级资本充足率不低于5%。", ChunkIndex: 1, ChunkType: types.ChunkTypeText, IsEnabled: true},
		{ID: "c4", TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: "doc-transfer", ClauseKey: "a20", Content: "[NORM-DISTRACTOR] 第二十条 流动性比例不得低于25%。", ChunkIndex: 1, ChunkType: types.ChunkTypeText, IsEnabled: true},
	}))

	// Seed 1 trap Golden item + 1 normal Golden item.
	require.NoError(t, trainingRepo.CreateGoldenItem(context.Background(), &types.GoldenItem{
		TenantID:    1,
		Query:       "风险参与计入表外吗？",
		Expected:    types.ClauseRefList{{KnowledgeID: "doc-risk", ClauseKey: "a5"}},
		Distractors: types.ClauseRefList{{KnowledgeID: "doc-transfer", ClauseKey: "a12"}},
		IsTrap:      true,
		CreatedBy:   "sysadmin-1",
	}))
	require.NoError(t, trainingRepo.CreateGoldenItem(context.Background(), &types.GoldenItem{
		TenantID:    1,
		Query:       "核心一级资本最低标准？",
		Expected:    types.ClauseRefList{{KnowledgeID: "doc-risk", ClauseKey: "a8"}},
		Distractors: types.ClauseRefList{{KnowledgeID: "doc-transfer", ClauseKey: "a20"}},
		IsTrap:      false,
		CreatedBy:   "sysadmin-1",
	}))

	// Seed v1 (will pass & activate), v2 (will regress trap -> rejected), v3 (will pass & activate, retiring v1).
	mv1 := &types.ModelVersion{ModelRole: types.ModelRoleReranker, Version: "reranker-v1", SHA256: strings.Repeat("1", 64), State: types.ModelVersionStateUploaded, CreatedBy: "sysadmin-1"}
	mv2 := &types.ModelVersion{ModelRole: types.ModelRoleReranker, Version: "reranker-v2-bad-trap", SHA256: strings.Repeat("2", 64), State: types.ModelVersionStateUploaded, CreatedBy: "sysadmin-1"}
	mv3 := &types.ModelVersion{ModelRole: types.ModelRoleReranker, Version: "reranker-v3", SHA256: strings.Repeat("3", 64), State: types.ModelVersionStateUploaded, CreatedBy: "sysadmin-1"}
	for _, mv := range []*types.ModelVersion{mv1, mv2, mv3} {
		require.NoError(t, trainingRepo.CreateModelVersion(context.Background(), mv))
	}

	reranker := &stubRerankerClient{
		activeVer: "base",
		scoreBySlot: map[string]map[string]float64{
			"active": {
				"[TRAP-EXPECTED]":   0.92,
				"[TRAP-DISTRACTOR]": 0.60,
				"[NORM-EXPECTED]":   0.40, // ranked #2 on active (MRR=0.5)
				"[NORM-DISTRACTOR]": 0.80,
			},
			"candidate": {
				"[TRAP-EXPECTED]":   0.95, // still #1 -> 0 trap regressions
				"[TRAP-DISTRACTOR]": 0.30,
				"[NORM-EXPECTED]":   0.91, // improved to #1 (MRR=1.0)
				"[NORM-DISTRACTOR]": 0.25,
			},
		},
	}

	svc := NewTrainingServiceWithOptions(
		trainingRepo, regRepo, kgRepo, chunkRepo, nil, nil, nil, nil, nil, nil, nil, nil,
		WithRerankerClient(reranker),
		WithCandidateRetriever(nil),
	)
	ctx := callerCtx(1, "sysadmin-1", types.TenantRoleOwner)

	// 1. Cannot activate un-evaluated model -> 400.
	_, err := svc.ActivateModelVersion(ctx, mv1.ID)
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, http.StatusBadRequest, appErr.HTTPCode)

	// 2. Evaluate mv1 -> gate PASSES, candidate stays loaded (not unloaded).
	eval1, err := svc.EvaluateModelVersion(ctx, mv1.ID)
	require.NoError(t, err)
	require.NotNil(t, eval1.EvalReport)
	assert.True(t, eval1.EvalReport.GatePassed)
	assert.Equal(t, 0, eval1.EvalReport.TrapRegressions)
	assert.Equal(t, 1, eval1.EvalReport.TrapTotal)
	assert.InDelta(t, 0.75, eval1.EvalReport.ActiveMRR10, 1e-6)
	assert.InDelta(t, 1.00, eval1.EvalReport.CandidateMRR10, 1e-6)
	assert.Empty(t, reranker.unloaded)

	// 3. Activate mv1 -> promotes candidate -> active!
	act1, err := svc.ActivateModelVersion(ctx, mv1.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ModelVersionStateActive, act1.State)
	assert.NotNil(t, act1.ActivatedAt)
	assert.Equal(t, "reranker-v1", reranker.activeVer)
	assert.Equal(t, 1, reranker.promotedCnt)

	// 4. Configure candidate slot to regress on TRAP item -> gate MUST FAIL, unload candidate, set rejected!
	reranker.scoreBySlot["active"] = map[string]float64{
		"[TRAP-EXPECTED]":   0.95,
		"[TRAP-DISTRACTOR]": 0.30,
		"[NORM-EXPECTED]":   0.91,
		"[NORM-DISTRACTOR]": 0.25,
	}
	reranker.scoreBySlot["candidate"] = map[string]float64{
		"[TRAP-EXPECTED]":   0.40, // dropped to #2 -> trap regression!
		"[TRAP-DISTRACTOR]": 0.88,
		"[NORM-EXPECTED]":   0.99,
		"[NORM-DISTRACTOR]": 0.10,
	}
	eval2, err := svc.EvaluateModelVersion(ctx, mv2.ID)
	require.NoError(t, err)
	require.NotNil(t, eval2.EvalReport)
	assert.False(t, eval2.EvalReport.GatePassed)
	assert.Equal(t, 1, eval2.EvalReport.TrapRegressions)
	assert.NotEmpty(t, eval2.EvalReport.FailureReasons)
	assert.Equal(t, types.ModelVersionStateRejected, eval2.State)
	assert.Equal(t, []string{"candidate"}, reranker.unloaded)

	// Rejected version cannot be activated OR rolled back to!
	_, err = svc.ActivateModelVersion(ctx, mv2.ID)
	require.Error(t, err)
	_, err = svc.RollbackModelVersion(ctx, mv2.ID)
	require.Error(t, err)

	// 5. Evaluate & activate mv3 -> retires mv1!
	reranker.scoreBySlot["candidate"] = map[string]float64{
		"[TRAP-EXPECTED]":   0.98,
		"[TRAP-DISTRACTOR]": 0.20,
		"[NORM-EXPECTED]":   0.96,
		"[NORM-DISTRACTOR]": 0.15,
	}
	eval3, err := svc.EvaluateModelVersion(ctx, mv3.ID)
	require.NoError(t, err)
	require.True(t, eval3.EvalReport.GatePassed)

	act3, err := svc.ActivateModelVersion(ctx, mv3.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ModelVersionStateActive, act3.State)

	reloaded1, err := trainingRepo.GetModelVersion(ctx, mv1.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ModelVersionStateRetired, reloaded1.State)

	// 6. Rollback to retired mv1 -> calls Reload("reranker-v1") and activates mv1 (retiring mv3).
	rolled, err := svc.RollbackModelVersion(ctx, mv1.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ModelVersionStateActive, rolled.State)
	assert.Equal(t, "reranker-v1", reranker.activeVer)
	assert.Equal(t, []string{"reranker-v1"}, reranker.reloaded)

	reloaded3, err := trainingRepo.GetModelVersion(ctx, mv3.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ModelVersionStateRetired, reloaded3.State)
}

func TestEvaluateModelVersion_RejectsActiveAndExcludesUnresolvedFromDenominator(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	trainingRepo := repository.NewTrainingRepository(db)
	regRepo := repository.NewRegulationRepository(db)
	kgRepo := repository.NewKnowledgeRepository(db)
	chunkRepo := repository.NewChunkRepository(db)

	require.NoError(t, db.Create(&types.Knowledge{ID: "doc-live", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "资本管理办法"}).Error)
	require.NoError(t, chunkRepo.CreateChunks(context.Background(), []*types.Chunk{
		{ID: "c-pos", TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: "doc-live", ClauseKey: "a1", Content: "[POS] 第一条 核心一级资本充足率不得低于5%。", ChunkIndex: 0, ChunkType: types.ChunkTypeText, IsEnabled: true},
		{ID: "c-neg", TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: "doc-live", ClauseKey: "a2", Content: "[NEG] 第二条 流动性比例不得低于25%。", ChunkIndex: 1, ChunkType: types.ChunkTypeText, IsEnabled: true},
	}))

	// Seed 1 resolvable Golden item + 1 unresolvable Golden item (missing doc/clause and no title fallback).
	require.NoError(t, trainingRepo.CreateGoldenItem(context.Background(), &types.GoldenItem{
		TenantID:    1,
		Query:       "核心一级资本最低标准？",
		Expected:    types.ClauseRefList{{KnowledgeID: "doc-live", ClauseKey: "a1"}},
		Distractors: types.ClauseRefList{{KnowledgeID: "doc-live", ClauseKey: "a2"}},
		IsTrap:      false,
		CreatedBy:   "sysadmin-1",
	}))
	require.NoError(t, trainingRepo.CreateGoldenItem(context.Background(), &types.GoldenItem{
		TenantID:  1,
		Query:     "已删除文档的孤立黄金集条目？",
		Expected:  types.ClauseRefList{{KnowledgeID: "doc-missing", ClauseKey: "a999"}},
		IsTrap:    false,
		CreatedBy: "sysadmin-1",
	}))

	mvActive := &types.ModelVersion{
		ModelRole: types.ModelRoleReranker,
		Version:   "reranker-active",
		SHA256:    strings.Repeat("a", 64),
		State:     types.ModelVersionStateActive,
		CreatedBy: "sysadmin-1",
	}
	mvCand := &types.ModelVersion{
		ModelRole: types.ModelRoleReranker,
		Version:   "reranker-cand",
		SHA256:    strings.Repeat("b", 64),
		State:     types.ModelVersionStateUploaded,
		CreatedBy: "sysadmin-1",
	}
	require.NoError(t, trainingRepo.CreateModelVersion(context.Background(), mvActive))
	require.NoError(t, trainingRepo.CreateModelVersion(context.Background(), mvCand))

	reranker := &stubRerankerClient{
		activeVer: "reranker-active",
		scoreBySlot: map[string]map[string]float64{
			"active":    {"[POS]": 0.40, "[NEG]": 0.80}, // rank 2 -> MRR@10 = 0.5, Recall@5 = 1.0
			"candidate": {"[POS]": 0.95, "[NEG]": 0.20}, // rank 1 -> MRR@10 = 1.0, Recall@5 = 1.0
		},
	}

	svc := NewTrainingServiceWithOptions(
		trainingRepo, regRepo, kgRepo, chunkRepo, nil, nil, nil, nil, nil, nil, nil, nil,
		WithRerankerClient(reranker),
		WithCandidateRetriever(nil),
	)
	ctx := callerCtx(1, "sysadmin-1", types.TenantRoleOwner)

	// 1. Re-evaluating an active model version MUST be rejected fail-closed with 400
	//    without mutating DB state or loading candidate into reranker.
	_, err := svc.EvaluateModelVersion(ctx, mvActive.ID)
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, http.StatusBadRequest, appErr.HTTPCode)
	assert.Empty(t, reranker.loaded, "must not load candidate when rejecting active version re-evaluation")

	reloadedActive, err := trainingRepo.GetModelVersion(ctx, mvActive.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ModelVersionStateActive, reloadedActive.State)

	// 2. Evaluating candidate with 1 resolvable + 1 unresolvable Golden item must divide
	//    MRR@10 and Recall@5 by evaluatedItems (1), NOT len(itemResults) (2).
	evaluated, err := svc.EvaluateModelVersion(ctx, mvCand.ID)
	require.NoError(t, err)
	require.NotNil(t, evaluated.EvalReport)
	assert.True(t, evaluated.EvalReport.GatePassed)
	assert.Equal(t, 2, evaluated.EvalReport.TotalItems)
	assert.InDelta(t, 0.5, evaluated.EvalReport.ActiveMRR10, 1e-6, "active MRR@10 must not be deflated by unresolved item")
	assert.InDelta(t, 1.0, evaluated.EvalReport.CandidateMRR10, 1e-6, "candidate MRR@10 must not be deflated by unresolved item")
	assert.InDelta(t, 1.0, evaluated.EvalReport.ActiveRecall5, 1e-6, "active Recall@5 must not be deflated by unresolved item")
	assert.InDelta(t, 1.0, evaluated.EvalReport.CandidateRecall5, 1e-6, "candidate Recall@5 must not be deflated by unresolved item")
}
