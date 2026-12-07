package types

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWave2EnumsValidation(t *testing.T) {
	for _, rt := range []ClauseRelationType{
		ClauseRelationReferences,
		ClauseRelationAmends,
		ClauseRelationRepeals,
		ClauseRelationSupplements,
		ClauseRelationExceptionTo,
	} {
		assert.True(t, rt.IsValid(), "expected valid relation type %q", rt)
	}
	assert.False(t, ClauseRelationType("").IsValid())
	assert.False(t, ClauseRelationType("cites").IsValid())

	for _, ex := range []ClauseRelationExtractor{
		ClauseRelationExtractorRegex,
		ClauseRelationExtractorLLM,
		ClauseRelationExtractorManual,
	} {
		assert.True(t, ex.IsValid(), "expected valid extractor %q", ex)
	}
	assert.False(t, ClauseRelationExtractor("").IsValid())
	assert.False(t, ClauseRelationExtractor("rule").IsValid())

	assert.True(t, ClauseRelationStateActive.IsValid())
	assert.True(t, ClauseRelationStateRejected.IsValid())
	assert.False(t, ClauseRelationState("archived").IsValid())

	assert.True(t, TrainingSampleOriginSynthetic.IsValid())
	assert.True(t, TrainingSampleOriginCorrection.IsValid())
	assert.False(t, TrainingSampleOrigin("manual").IsValid())

	assert.True(t, TrainingSampleStateActive.IsValid())
	assert.True(t, TrainingSampleStateRejected.IsValid())
	assert.False(t, TrainingSampleState("pending").IsValid())

	assert.True(t, GoldenItemOriginManual.IsValid())
	assert.True(t, GoldenItemOriginCorrection.IsValid())
	assert.False(t, GoldenItemOrigin("synthetic").IsValid())

	assert.True(t, ModelRoleReranker.IsValid())
	assert.False(t, ModelRole("").IsValid())
	assert.False(t, ModelRole("embedder").IsValid())

	for _, st := range []ModelVersionState{
		ModelVersionStateUploaded,
		ModelVersionStateEvaluating,
		ModelVersionStateRejected,
		ModelVersionStateActive,
		ModelVersionStateRetired,
	} {
		assert.True(t, st.IsValid(), "expected valid model state %q", st)
	}
	assert.False(t, ModelVersionState("").IsValid())
	assert.False(t, ModelVersionState("promoted").IsValid())

	for _, es := range []string{
		RegulationClauseEnrichNone,
		RegulationClauseEnrichPending,
		RegulationClauseEnrichCompleted,
		RegulationClauseEnrichFailed,
	} {
		assert.True(t, IsValidRegulationClauseEnrichStatus(es))
	}
	assert.False(t, IsValidRegulationClauseEnrichStatus(""))
	assert.False(t, IsValidRegulationClauseEnrichStatus("running"))
}

func TestTrainingNegativeListJSONAndSQL(t *testing.T) {
	var nilList TrainingNegativeList
	v, err := nilList.Value()
	require.NoError(t, err)
	assert.Equal(t, "[]", v)

	b, err := json.Marshal(nilList)
	require.NoError(t, err)
	assert.Equal(t, "[]", string(b))

	items := TrainingNegativeList{
		{KnowledgeID: "doc-1", ClauseKey: "a12", Text: "信贷资产转让业务规范", Origin: "mined"},
		{KnowledgeID: "doc-2", ClauseKey: "a5", Text: "风险参与业务规范", Origin: "correction"},
	}
	v, err = items.Value()
	require.NoError(t, err)
	var scanned TrainingNegativeList
	require.NoError(t, scanned.Scan(v))
	assert.Equal(t, items, scanned)

	require.NoError(t, scanned.Scan([]byte("null")))
	assert.NotNil(t, scanned)
	assert.Empty(t, scanned)

	require.NoError(t, scanned.Scan(nil))
	assert.NotNil(t, scanned)
	assert.Empty(t, scanned)

	assert.Error(t, scanned.Scan(123))
}

func TestClauseRefListJSONAndSQL(t *testing.T) {
	var nilList ClauseRefList
	v, err := nilList.Value()
	require.NoError(t, err)
	assert.Equal(t, "[]", v)

	b, err := json.Marshal(nilList)
	require.NoError(t, err)
	assert.Equal(t, "[]", string(b))

	refs := ClauseRefList{
		{KnowledgeID: "doc-1", ClauseKey: "a20", Title: "第二十条"},
		{KnowledgeID: "doc-2", ClauseKey: "a3.k1"},
	}
	v, err = refs.Value()
	require.NoError(t, err)

	var scanned ClauseRefList
	require.NoError(t, scanned.Scan(v))
	assert.Equal(t, refs, scanned)

	require.NoError(t, scanned.Scan("null"))
	assert.NotNil(t, scanned)
	assert.Empty(t, scanned)

	require.NoError(t, scanned.Scan(nil))
	assert.NotNil(t, scanned)
	assert.Empty(t, scanned)

	assert.Error(t, scanned.Scan(true))
}

func TestJSONObjectMapJSONAndSQL(t *testing.T) {
	var nilMap JSONObjectMap
	v, err := nilMap.Value()
	require.NoError(t, err)
	assert.Equal(t, "{}", v)

	b, err := json.Marshal(nilMap)
	require.NoError(t, err)
	assert.Equal(t, "{}", string(b))

	orig := JSONObjectMap{
		"export_id":      "exp-1",
		"sample_count":   float64(42),
		"schema_version": float64(1),
		"base_model":     "BAAI/bge-reranker-v2-m3",
	}
	v, err = orig.Value()
	require.NoError(t, err)

	var scanned JSONObjectMap
	require.NoError(t, scanned.Scan(v))
	assert.Equal(t, orig, scanned)

	require.NoError(t, scanned.Scan([]byte("null")))
	assert.NotNil(t, scanned)
	assert.Empty(t, scanned)

	require.NoError(t, scanned.Scan(nil))
	assert.NotNil(t, scanned)
	assert.Empty(t, scanned)

	assert.Error(t, scanned.Scan(99))
}

func TestModelEvalReportJSONAndSQL(t *testing.T) {
	evaluatedAt := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	report := ModelEvalReportJSON{
		ActiveVersion:    "base-v1",
		CandidateVersion: "reranker-v20261206-100000",
		ActiveMRR10:      0.72,
		CandidateMRR10:   0.85,
		ActiveRecall5:    0.80,
		CandidateRecall5: 0.92,
		TotalItems:       25,
		TrapTotal:        8,
		TrapRegressions:  0,
		GatePassed:       true,
		FailureReasons:   nil, // must serialize as [] not null
		ItemResults: []ModelEvalItemResult{
			{
				GoldenItemID:  "g-1",
				Query:         "风险参与是否计入信贷资产转让",
				IsTrap:        true,
				ActiveRank:    4,
				CandidateRank: 1,
				ActiveHit5:    true,
				CandidateHit5: true,
				Regressed:     false,
			},
		},
		EvaluatedAt: evaluatedAt,
	}

	val, err := report.Value()
	require.NoError(t, err)
	rawStr, ok := val.(string)
	require.True(t, ok)
	assert.Contains(t, rawStr, `"failure_reasons":[]`)
	assert.Contains(t, rawStr, `"gate_passed":true`)

	var scanned ModelEvalReport
	require.NoError(t, scanned.Scan(rawStr))
	assert.Equal(t, report.ActiveVersion, scanned.ActiveVersion)
	assert.Equal(t, report.CandidateVersion, scanned.CandidateVersion)
	assert.InDelta(t, 0.85, scanned.CandidateMRR10, 1e-9)
	assert.Equal(t, 0, scanned.TrapRegressions)
	assert.True(t, scanned.GatePassed)
	assert.NotNil(t, scanned.FailureReasons)
	assert.Empty(t, scanned.FailureReasons)
	require.Len(t, scanned.ItemResults, 1)
	assert.Equal(t, "g-1", scanned.ItemResults[0].GoldenItemID)
	assert.True(t, scanned.EvaluatedAt.Equal(evaluatedAt))

	require.NoError(t, scanned.Scan(nil))
	assert.NotNil(t, scanned.FailureReasons)
	assert.False(t, scanned.GatePassed)

	require.NoError(t, scanned.Scan("null"))
	assert.NotNil(t, scanned.FailureReasons)

	assert.Error(t, scanned.Scan(1234))
}

func TestRegulationTablePayloadJSONAndSQL(t *testing.T) {
	empty := RegulationTablePayload{}
	encoded, err := empty.Encode()
	require.NoError(t, err)
	assert.Contains(t, encoded, `"headers":[]`)
	assert.Contains(t, encoded, `"rows":[]`)

	payload := RegulationTablePayload{
		Caption:  "附件1：G4F 报表填报口径",
		Headers:  []string{"项次", "项目名称", "口径说明"},
		Rows:     [][]string{{"1.1", "核心一级资本净额", "按第10条计算"}},
		Markdown: "| 项次 | 项目名称 | 口径说明 |\n|---|---|---|\n| 1.1 | 核心一级资本净额 | 按第10条计算 |",
	}
	v, err := payload.Value()
	require.NoError(t, err)
	rawStr, ok := v.(string)
	require.True(t, ok)

	decoded, err := DecodeRegulationTablePayload(rawStr)
	require.NoError(t, err)
	assert.Equal(t, payload, *decoded)

	var nilScanned RegulationTablePayload
	require.NoError(t, nilScanned.Scan(nil))
	assert.NotNil(t, nilScanned.Headers)
	assert.NotNil(t, nilScanned.Rows)

	assert.Error(t, nilScanned.Scan(42))
}

func TestWave2TaskTypesAndConstants(t *testing.T) {
	assert.Equal(t, ChunkType("regulation_table"), ChunkTypeRegulationTable)
	assert.Equal(t, "regulation.teacher_model_id", SystemSettingKeyTeacherModel)

	for _, taskType := range []string{
		TypeRegulationEnrich,
		TypeRegulationRelations,
		TypeRegulationTables,
		TypeRegulationSynthesize,
		TypeRegulationMineNegatives,
	} {
		q, ok := QueueForTaskType(taskType)
		require.True(t, ok, "task type %q must have a declared queue", taskType)
		assert.Equal(t, QueueSummary, q)
	}
}
