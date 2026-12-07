package repository

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func strPtr(s string) *string { return &s }

func TestRegulationRepositoryClauseEnrichmentHelpers(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewRegulationRepository(db)
	ctx := context.Background()

	kbID := uuid.NewString()
	docID := uuid.NewString()

	require.NoError(t, repo.UpsertClauses(ctx, docID, []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: kbID, ClauseKey: "a1", Label: "第一条", Breadcrumb: "第一章 > 第一条", Ordinal: 1, ContentHash: strings.Repeat("1", 64)},
		{TenantID: 1, KnowledgeBaseID: kbID, ClauseKey: "a2", Label: "第二条", Breadcrumb: "第一章 > 第二条", Ordinal: 2, ContentHash: strings.Repeat("2", 64)},
		{TenantID: 1, KnowledgeBaseID: kbID, ClauseKey: "a3", Label: "第三条", Breadcrumb: "第一章 > 第三条", Ordinal: 3, ContentHash: strings.Repeat("3", 64)},
	}))

	// Initially all 3 clauses are unenriched.
	unenriched, err := repo.ListUnenrichedClauses(ctx, docID)
	require.NoError(t, err)
	require.Len(t, unenriched, 3)

	// Mark a1 completed, a2 failed, leave a3 none.
	require.NoError(t, repo.UpdateClauseEnrichment(
		ctx, docID, "a1",
		[]string{" 资本充足率 ", "", "并表监管"},
		"  商业银行须满足核心一级资本最低要求。 ",
		types.RegulationClauseEnrichCompleted,
	))
	require.NoError(t, repo.UpdateClauseEnrichment(
		ctx, docID, "a2",
		nil,
		"",
		types.RegulationClauseEnrichFailed,
	))

	gotA1, err := repo.GetClauseByKey(ctx, docID, "a1")
	require.NoError(t, err)
	assert.Equal(t, types.StringSliceJSON{"资本充足率", "并表监管"}, gotA1.ScenarioTags)
	assert.Equal(t, "商业银行须满足核心一级资本最低要求。", gotA1.PlainInterpretation)
	assert.Equal(t, types.RegulationClauseEnrichCompleted, gotA1.EnrichStatus)

	unenriched, err = repo.ListUnenrichedClauses(ctx, docID)
	require.NoError(t, err)
	require.Len(t, unenriched, 2)
	assert.Equal(t, []string{"a2", "a3"}, []string{unenriched[0].ClauseKey, unenriched[1].ClauseKey})

	// Validation & not-found checks.
	assert.Error(t, repo.UpdateClauseEnrichment(ctx, "", "a1", nil, "", types.RegulationClauseEnrichCompleted))
	assert.Error(t, repo.UpdateClauseEnrichment(ctx, docID, "a1", nil, "", "invalid"))
	assert.True(t, errors.Is(
		repo.UpdateClauseEnrichment(ctx, docID, "a999", nil, "", types.RegulationClauseEnrichCompleted),
		ErrRegulationClauseNotFound,
	))
	_, err = repo.ListUnenrichedClauses(ctx, "   ")
	assert.Error(t, err)
}

func TestClauseRelationRepository(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewClauseRelationRepository(db)
	ctx := context.Background()

	docA := uuid.NewString()
	docB := uuid.NewString()
	docC := uuid.NewString()

	// Validation errors.
	assert.Error(t, repo.ReplaceRelationsBySource(ctx, "", types.ClauseRelationExtractorRegex, nil))
	assert.Error(t, repo.ReplaceRelationsBySource(ctx, docA, types.ClauseRelationExtractor("bad"), nil))
	assert.Error(t, repo.ReplaceRelationsBySource(ctx, docA, types.ClauseRelationExtractorRegex, []*types.ClauseRelation{
		{TenantID: 1, SrcClauseKey: "", RelationType: types.ClauseRelationReferences},
	}))
	assert.Error(t, repo.ReplaceRelationsBySource(ctx, docA, types.ClauseRelationExtractorRegex, []*types.ClauseRelation{
		{TenantID: 1, SrcClauseKey: "a1", RelationType: types.ClauseRelationType("invalid")},
	}))

	// 1. Insert regex relations from docA (including duplicate edge that should be deduped).
	require.NoError(t, repo.ReplaceRelationsBySource(ctx, docA, types.ClauseRelationExtractorRegex, []*types.ClauseRelation{
		{
			TenantID:       1,
			SrcClauseKey:   "a1",
			DstKnowledgeID: strPtr(docB),
			DstClauseKey:   strPtr("a10"),
			RelationType:   types.ClauseRelationReferences,
			Confidence:     float32Ptr(0.90),
			Evidence:       "依照《外资银行实施细则》第十条",
		},
		{
			TenantID:       1,
			SrcClauseKey:   "a1",
			DstKnowledgeID: strPtr(docB),
			DstClauseKey:   strPtr("a10"),
			RelationType:   types.ClauseRelationReferences,
			Confidence:     float32Ptr(0.80),
			Evidence:       "duplicate match",
		},
		{
			TenantID:       1,
			SrcClauseKey:   "a2",
			DstExternalRef: strPtr("中华人民共和国商业银行法 第三十五条"),
			RelationType:   types.ClauseRelationExceptionTo,
			Confidence:     float32Ptr(0.75),
			Evidence:       "除《商业银行法》第三十五条另有规定外",
		},
		{
			TenantID:       1,
			SrcClauseKey:   "a3",
			DstKnowledgeID: strPtr(docA),
			DstClauseKey:   strPtr("a1"),
			RelationType:   types.ClauseRelationSupplements,
			Confidence:     float32Ptr(0.95),
			Evidence:       "补充第一条规定",
		},
	}))

	// Insert manual relation on docA and incoming relation from docC -> docA.
	require.NoError(t, repo.ReplaceRelationsBySource(ctx, docA, types.ClauseRelationExtractorManual, []*types.ClauseRelation{
		{
			TenantID:       1,
			SrcClauseKey:   "a1",
			DstKnowledgeID: strPtr(docC),
			DstClauseKey:   strPtr("a5"),
			RelationType:   types.ClauseRelationAmends,
			Confidence:     float32Ptr(1.0),
			Evidence:       "人工标注修订关系",
		},
	}))
	require.NoError(t, repo.ReplaceRelationsBySource(ctx, docC, types.ClauseRelationExtractorLLM, []*types.ClauseRelation{
		{
			TenantID:       1,
			SrcClauseKey:   "a9",
			DstKnowledgeID: strPtr(docA),
			DstClauseKey:   strPtr("a2"),
			RelationType:   types.ClauseRelationRepeals,
			Confidence:     float32Ptr(0.88),
			Evidence:       "废止原第二条",
		},
	}))

	// 2. ListActiveRelationsByKnowledge(docA): 3 regex + 1 manual outgoing (incl. 1 intra-doc) + 1 incoming from docC = 5 unique edges.
	byDocA, err := repo.ListActiveRelationsByKnowledge(ctx, docA)
	require.NoError(t, err)
	assert.Len(t, byDocA, 5)

	// ListActiveRelationsByKnowledge(docB): 1 incoming edge from docA.a1 -> docB.a10.
	byDocB, err := repo.ListActiveRelationsByKnowledge(ctx, docB)
	require.NoError(t, err)
	require.Len(t, byDocB, 1)
	assert.Equal(t, docA, byDocB[0].SrcKnowledgeID)
	assert.Equal(t, "a1", byDocB[0].SrcClauseKey)

	// 3. ListActiveRelationsFromSources composite exact match (must NOT match cross-product (docA, a9) or (docC, a1)).
	fromSources, err := repo.ListActiveRelationsFromSources(ctx, []types.ClauseRef{
		{KnowledgeID: docA, ClauseKey: "a1"},
		{KnowledgeID: docC, ClauseKey: "a9"},
		{KnowledgeID: docA, ClauseKey: "a1"}, // duplicate ignored
		{KnowledgeID: "", ClauseKey: "a2"},   // invalid ignored
	})
	require.NoError(t, err)
	// docA.a1 has 2 edges (manual->docC.a5 conf 1.0, regex->docB.a10 conf 0.9), docC.a9 has 1 edge -> total 3.
	require.Len(t, fromSources, 3)

	// Empty sources returns empty slice.
	emptySources, err := repo.ListActiveRelationsFromSources(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, emptySources)

	// 4. Reject a regex edge and verify re-running regex extractor preserves the rejection and manual edge.
	regexDocAToDocBID := byDocB[0].ID
	require.NoError(t, repo.UpdateRelationState(ctx, regexDocAToDocBID, types.ClauseRelationStateRejected))

	// Rejected edge is excluded from active queries.
	byDocBAfterReject, err := repo.ListActiveRelationsByKnowledge(ctx, docB)
	require.NoError(t, err)
	assert.Empty(t, byDocBAfterReject)

	// Re-run regex extraction containing the rejected edge + one brand new edge.
	require.NoError(t, repo.ReplaceRelationsBySource(ctx, docA, types.ClauseRelationExtractorRegex, []*types.ClauseRelation{
		{
			TenantID:       1,
			SrcClauseKey:   "a1",
			DstKnowledgeID: strPtr(docB),
			DstClauseKey:   strPtr("a10"),
			RelationType:   types.ClauseRelationReferences,
			Confidence:     float32Ptr(0.99),
		},
		{
			TenantID:       1,
			SrcClauseKey:   "a4",
			DstKnowledgeID: strPtr(docB),
			DstClauseKey:   strPtr("a20"),
			RelationType:   types.ClauseRelationReferences,
			Confidence:     float32Ptr(0.85),
		},
	}))

	// Rejected edge (a1 -> docB.a10) must NOT be resurrected; only a4 -> docB.a20 is active for docB.
	byDocBAfterReplace, err := repo.ListActiveRelationsByKnowledge(ctx, docB)
	require.NoError(t, err)
	require.Len(t, byDocBAfterReplace, 1)
	assert.Equal(t, "a4", byDocBAfterReplace[0].SrcClauseKey)

	// Manual edge on docA.a1 -> docC.a5 must remain untouched.
	docAA1Edges, err := repo.ListActiveRelationsFromSources(ctx, []types.ClauseRef{{KnowledgeID: docA, ClauseKey: "a1"}})
	require.NoError(t, err)
	require.Len(t, docAA1Edges, 1)
	assert.Equal(t, types.ClauseRelationExtractorManual, docAA1Edges[0].Extractor)

	// UpdateRelationState errors.
	assert.Error(t, repo.UpdateRelationState(ctx, "", types.ClauseRelationStateActive))
	assert.Error(t, repo.UpdateRelationState(ctx, regexDocAToDocBID, types.ClauseRelationState("bogus")))
	assert.True(t, errors.Is(
		repo.UpdateRelationState(ctx, uuid.NewString(), types.ClauseRelationStateRejected),
		ErrClauseRelationNotFound,
	))
}

func TestTrainingRepositoryCorrectionsAndSamples(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewTrainingRepository(db)
	ctx := context.Background()

	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	doc1 := uuid.NewString()
	doc2 := uuid.NewString()

	// 1. Citation Corrections
	assert.Error(t, repo.CreateCitationCorrection(ctx, nil))
	assert.Error(t, repo.CreateCitationCorrection(ctx, &types.CitationCorrection{Query: "", CorrectedBy: "u1"}))
	assert.Error(t, repo.CreateCitationCorrection(ctx, &types.CitationCorrection{Query: "q", CorrectedBy: ""}))

	c1 := &types.CitationCorrection{
		TenantID:           1,
		SessionID:          strPtr("sess-1"),
		MessageID:          strPtr("msg-1"),
		Query:              "风险参与是否需要计提信贷资产转让风险权重",
		WrongKnowledgeID:   strPtr(doc1),
		WrongClauseKey:     strPtr("a5"),
		CorrectKnowledgeID: strPtr(doc2),
		CorrectClauseKey:   strPtr("a12"),
		IsTrapCandidate:    true,
		CorrectedBy:        "editor-1",
		CreatedAt:          t0,
	}
	c2 := &types.CitationCorrection{
		TenantID:         1,
		Query:            "同业存单发行期限上限",
		WrongKnowledgeID: strPtr(doc1),
		WrongClauseKey:   strPtr("a8"),
		IsTrapCandidate:  false,
		CorrectedBy:      "editor-2",
		CreatedAt:        t0.Add(time.Minute),
	}
	c3 := &types.CitationCorrection{
		TenantID:        2,
		Query:           "其他租户纠偏",
		IsTrapCandidate: true,
		CorrectedBy:     "editor-3",
		CreatedAt:       t0.Add(2 * time.Minute),
	}
	require.NoError(t, repo.CreateCitationCorrection(ctx, c1))
	require.NoError(t, repo.CreateCitationCorrection(ctx, c2))
	require.NoError(t, repo.CreateCitationCorrection(ctx, c3))

	tenant1All, err := repo.ListCitationCorrections(ctx, 1, false, 10, 0)
	require.NoError(t, err)
	require.Len(t, tenant1All, 2)
	assert.Equal(t, c2.ID, tenant1All[0].ID)
	assert.Equal(t, c1.ID, tenant1All[1].ID)

	tenant1Traps, err := repo.ListCitationCorrections(ctx, 1, true, 10, 0)
	require.NoError(t, err)
	require.Len(t, tenant1Traps, 1)
	assert.Equal(t, c1.ID, tenant1Traps[0].ID)

	allTraps, err := repo.ListCitationCorrections(ctx, 0, true, 1, 1)
	require.NoError(t, err)
	require.Len(t, allTraps, 1)
	assert.Equal(t, c1.ID, allTraps[0].ID)

	// 2. Training Samples
	assert.Error(t, repo.CreateTrainingSample(ctx, nil))
	assert.Error(t, repo.CreateTrainingSample(ctx, &types.TrainingSample{
		Query: "q", PositiveKnowledgeID: doc1, PositiveClauseKey: "a1", PositiveText: "t", Origin: "bogus",
	}))

	s1 := &types.TrainingSample{
		TenantID:            1,
		Query:               "商业银行资本充足率最低标准",
		PositiveKnowledgeID: doc1,
		PositiveClauseKey:   "a20",
		PositiveText:        "第二十条 商业银行资本充足率不得低于10.5%。",
		Origin:              types.TrainingSampleOriginSynthetic,
		TeacherModelID:      strPtr("deepseek-r1"),
		CreatedAt:           t0,
	}
	s2 := &types.TrainingSample{
		TenantID:            1,
		Query:               c1.Query,
		PositiveKnowledgeID: doc2,
		PositiveClauseKey:   "a12",
		PositiveText:        "第十二条 风险参与业务按照交易对手信用风险计提资本。",
		Negatives: types.TrainingNegativeList{
			{KnowledgeID: doc1, ClauseKey: "a5", Text: "第五条 信贷资产转让应当遵守洁净转让原则。", Origin: "correction"},
		},
		Origin:       types.TrainingSampleOriginCorrection,
		CorrectionID: &c1.ID,
		CreatedAt:    t0.Add(time.Minute),
	}
	s3 := &types.TrainingSample{
		TenantID:            1,
		Query:               "低质量合成样本",
		PositiveKnowledgeID: doc1,
		PositiveClauseKey:   "a30",
		PositiveText:        "第三十条 附则。",
		Origin:              types.TrainingSampleOriginSynthetic,
		TeacherModelID:      strPtr("deepseek-r1"),
		CreatedAt:           t0.Add(2 * time.Minute),
	}
	require.NoError(t, repo.CreateTrainingSample(ctx, s1))
	require.NoError(t, repo.CreateTrainingSample(ctx, s2))
	require.NoError(t, repo.CreateTrainingSample(ctx, s3))

	// Update hard negatives on s1.
	require.NoError(t, repo.UpdateTrainingSampleNegatives(ctx, s1.ID, types.TrainingNegativeList{
		{KnowledgeID: doc1, ClauseKey: "a21", Text: "第二十一条 杠杆率不得低于4%。", Origin: "mined"},
	}))
	gotS1, err := repo.GetTrainingSample(ctx, s1.ID)
	require.NoError(t, err)
	require.Len(t, gotS1.Negatives, 1)
	assert.Equal(t, "a21", gotS1.Negatives[0].ClauseKey)

	// Reject s3, verify rejected_by persisted, then restore and reject again.
	require.NoError(t, repo.UpdateTrainingSampleState(ctx, s3.ID, types.TrainingSampleStateRejected, "admin-1"))
	gotS3, err := repo.GetTrainingSample(ctx, s3.ID)
	require.NoError(t, err)
	assert.Equal(t, types.TrainingSampleStateRejected, gotS3.State)
	require.NotNil(t, gotS3.RejectedBy)
	assert.Equal(t, "admin-1", *gotS3.RejectedBy)

	require.NoError(t, repo.UpdateTrainingSampleState(ctx, s3.ID, types.TrainingSampleStateActive, "admin-1"))
	gotS3, err = repo.GetTrainingSample(ctx, s3.ID)
	require.NoError(t, err)
	assert.Equal(t, types.TrainingSampleStateActive, gotS3.State)
	assert.Nil(t, gotS3.RejectedBy)

	require.NoError(t, repo.UpdateTrainingSampleState(ctx, s3.ID, types.TrainingSampleStateRejected, "admin-1"))

	// ListTrainingSamples filtering & pagination.
	listed, total, err := repo.ListTrainingSamples(ctx, types.TrainingSampleFilter{
		Origin: types.TrainingSampleOriginSynthetic,
		Limit:  1,
		Offset: 0,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, listed, 1)
	assert.Equal(t, s3.ID, listed[0].ID)

	activeOnly, activeTotal, err := repo.ListTrainingSamples(ctx, types.TrainingSampleFilter{
		State: types.TrainingSampleStateActive,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), activeTotal)
	assert.Len(t, activeOnly, 2)

	// Seed a GoldenItem and confirm ListActiveSamplesForExport NEVER includes golden items or rejected samples.
	golden := &types.GoldenItem{
		TenantID:  1,
		Query:     "黄金集陷阱题（严禁导出）",
		Expected:  types.ClauseRefList{{KnowledgeID: doc2, ClauseKey: "a12"}},
		IsTrap:    true,
		Origin:    types.GoldenItemOriginManual,
		CreatedBy: "admin-1",
	}
	require.NoError(t, repo.CreateGoldenItem(ctx, golden))

	exportable, err := repo.ListActiveSamplesForExport(ctx)
	require.NoError(t, err)
	require.Len(t, exportable, 2)
	assert.Equal(t, []string{s1.ID, s2.ID}, []string{exportable[0].ID, exportable[1].ID})

	// Mark exported and verify last_export_id.
	expID := uuid.NewString()
	require.NoError(t, repo.MarkSamplesExported(ctx, []string{s1.ID, s2.ID}, expID))
	gotS2, err := repo.GetTrainingSample(ctx, s2.ID)
	require.NoError(t, err)
	require.NotNil(t, gotS2.LastExportID)
	assert.Equal(t, expID, *gotS2.LastExportID)

	// TrainingSampleStats counts across samples and golden items.
	stats, err := repo.TrainingSampleStats(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(3), stats.TotalSamples)
	assert.Equal(t, int64(2), stats.ActiveSamples)
	assert.Equal(t, int64(1), stats.RejectedSamples)
	assert.Equal(t, int64(2), stats.SyntheticSamples)
	assert.Equal(t, int64(1), stats.CorrectionSamples)
	assert.Equal(t, int64(1), stats.GoldenCount)
	assert.Equal(t, int64(1), stats.TrapCount)

	// Error paths (sentinel errors wrap gorm.ErrRecordNotFound).
	_, err = repo.GetTrainingSample(ctx, uuid.NewString())
	assert.True(t, errors.Is(err, ErrTrainingSampleNotFound))
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))
	assert.True(t, errors.Is(repo.UpdateTrainingSampleNegatives(ctx, uuid.NewString(), nil), ErrTrainingSampleNotFound))
	assert.True(t, errors.Is(repo.UpdateTrainingSampleState(ctx, uuid.NewString(), types.TrainingSampleStateRejected, "u"), ErrTrainingSampleNotFound))
	assert.Error(t, repo.MarkSamplesExported(ctx, []string{s1.ID}, ""))
}

func TestTrainingRepositoryGoldenItemsExportsAndModelVersions(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewTrainingRepository(db)
	ctx := context.Background()

	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	doc1 := uuid.NewString()

	// 1. Golden Items CRUD + soft delete + trap toggle (true -> false).
	g1 := &types.GoldenItem{
		TenantID:    1,
		Query:       "风险参与和信贷资产转让的区别",
		Expected:    types.ClauseRefList{{KnowledgeID: doc1, ClauseKey: "a12", Title: "第十二条"}},
		Distractors: types.ClauseRefList{{KnowledgeID: doc1, ClauseKey: "a5", Title: "第五条"}},
		IsTrap:      true,
		Origin:      types.GoldenItemOriginCorrection,
		CreatedBy:   "admin-1",
		CreatedAt:   t0,
	}
	g2 := &types.GoldenItem{
		TenantID:  1,
		Query:     "资本充足率计算口径",
		Expected:  types.ClauseRefList{{KnowledgeID: doc1, ClauseKey: "a20"}},
		IsTrap:    false,
		Origin:    types.GoldenItemOriginManual,
		CreatedBy: "admin-1",
		CreatedAt: t0.Add(time.Minute),
	}
	require.NoError(t, repo.CreateGoldenItem(ctx, g1))
	require.NoError(t, repo.CreateGoldenItem(ctx, g2))

	traps, err := repo.ListGoldenItems(ctx, true)
	require.NoError(t, err)
	require.Len(t, traps, 1)
	assert.Equal(t, g1.ID, traps[0].ID)

	// Toggle is_trap from true -> false and update query/distractors.
	g1.IsTrap = false
	g1.Query = "风险参与适用条款（已更新）"
	g1.Distractors = nil
	require.NoError(t, repo.UpdateGoldenItem(ctx, g1))

	gotG1, err := repo.GetGoldenItem(ctx, g1.ID)
	require.NoError(t, err)
	assert.False(t, gotG1.IsTrap)
	assert.Equal(t, "风险参与适用条款（已更新）", gotG1.Query)
	assert.NotNil(t, gotG1.Distractors)
	assert.Empty(t, gotG1.Distractors)

	traps, err = repo.ListGoldenItems(ctx, true)
	require.NoError(t, err)
	assert.Empty(t, traps)

	// Soft-delete g2 and ensure it disappears from active queries and stats.
	require.NoError(t, repo.SoftDeleteGoldenItem(ctx, g2.ID))
	_, err = repo.GetGoldenItem(ctx, g2.ID)
	assert.True(t, errors.Is(err, ErrGoldenItemNotFound))
	assert.True(t, errors.Is(repo.SoftDeleteGoldenItem(ctx, g2.ID), ErrGoldenItemNotFound))

	allGolden, err := repo.ListGoldenItems(ctx, false)
	require.NoError(t, err)
	require.Len(t, allGolden, 1)
	assert.Equal(t, g1.ID, allGolden[0].ID)

	stats, err := repo.TrainingSampleStats(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats.GoldenCount)
	assert.Equal(t, int64(0), stats.TrapCount)

	// 2. Training Exports
	exp1 := &types.TrainingExport{
		CreatedBy:   "admin-1",
		SampleCount: 120,
		Manifest: types.JSONObjectMap{
			"base_model":     "BAAI/bge-reranker-v2-m3",
			"schema_version": float64(1),
			"sha256_samples": strings.Repeat("d", 64),
		},
		ObjectPath: "exports/exp-1.zip",
		CreatedAt:  t0,
	}
	exp2 := &types.TrainingExport{
		CreatedBy:   "admin-1",
		SampleCount: 250,
		ObjectPath:  "exports/exp-2.zip",
		CreatedAt:   t0.Add(time.Hour),
	}
	require.NoError(t, repo.CreateTrainingExport(ctx, exp1))
	require.NoError(t, repo.CreateTrainingExport(ctx, exp2))

	gotExp, err := repo.GetTrainingExport(ctx, exp1.ID)
	require.NoError(t, err)
	assert.Equal(t, 120, gotExp.SampleCount)
	assert.Equal(t, "BAAI/bge-reranker-v2-m3", gotExp.Manifest["base_model"])

	latestExports, err := repo.ListTrainingExports(ctx, 1)
	require.NoError(t, err)
	require.Len(t, latestExports, 1)
	assert.Equal(t, exp2.ID, latestExports[0].ID)

	_, err = repo.GetTrainingExport(ctx, uuid.NewString())
	assert.True(t, errors.Is(err, ErrTrainingExportNotFound))

	// 3. Model Versions + Eval Report + Transactional Activation & Rollback
	_, err = repo.GetActiveModelVersion(ctx, types.ModelRoleReranker)
	assert.True(t, errors.Is(err, ErrModelVersionNotFound))

	mv1 := &types.ModelVersion{
		ModelRole: types.ModelRoleReranker,
		Version:   "reranker-v20261202-100000",
		SHA256:    strings.Repeat("a", 64),
		ExportID:  &exp1.ID,
		State:     types.ModelVersionStateUploaded,
		CreatedBy: "admin-1",
		CreatedAt: t0,
	}
	mv2 := &types.ModelVersion{
		ModelRole: types.ModelRoleReranker,
		Version:   "reranker-v20261202-110000",
		SHA256:    strings.Repeat("b", 64),
		ExportID:  &exp2.ID,
		State:     types.ModelVersionStateUploaded,
		CreatedBy: "admin-1",
		CreatedAt: t0.Add(time.Hour),
	}
	require.NoError(t, repo.CreateModelVersion(ctx, mv1))
	require.NoError(t, repo.CreateModelVersion(ctx, mv2))

	// Duplicate version tag violates UNIQUE constraint.
	assert.Error(t, repo.CreateModelVersion(ctx, &types.ModelVersion{
		ModelRole: types.ModelRoleReranker,
		Version:   mv1.Version,
		SHA256:    strings.Repeat("e", 64),
		CreatedBy: "admin-1",
	}))

	// Verify nil eval_report round-trips as nil.
	gotMV1, err := repo.GetModelVersionByTag(ctx, mv1.Version)
	require.NoError(t, err)
	assert.Equal(t, mv1.ID, gotMV1.ID)
	assert.Nil(t, gotMV1.EvalReport)

	// Record evaluation report on mv1.
	evalTime := t0.Add(10 * time.Minute)
	require.NoError(t, repo.UpdateModelVersionEval(ctx, mv1.ID, types.ModelVersionStateUploaded, &types.ModelEvalReport{
		ActiveVersion:    "base",
		CandidateVersion: mv1.Version,
		ActiveMRR10:      0.70,
		CandidateMRR10:   0.82,
		ActiveRecall5:    0.78,
		CandidateRecall5: 0.90,
		TotalItems:       20,
		TrapTotal:        5,
		TrapRegressions:  0,
		GatePassed:       true,
		EvaluatedAt:      evalTime,
	}))
	gotMV1, err = repo.GetModelVersion(ctx, mv1.ID)
	require.NoError(t, err)
	require.NotNil(t, gotMV1.EvalReport)
	assert.True(t, gotMV1.EvalReport.GatePassed)
	assert.InDelta(t, 0.82, gotMV1.EvalReport.CandidateMRR10, 1e-9)

	// Activate mv1.
	require.NoError(t, repo.ActivateModelVersion(ctx, types.ModelRoleReranker, mv1.ID))
	active, err := repo.GetActiveModelVersion(ctx, types.ModelRoleReranker)
	require.NoError(t, err)
	assert.Equal(t, mv1.ID, active.ID)
	assert.Equal(t, types.ModelVersionStateActive, active.State)
	require.NotNil(t, active.ActivatedAt)

	// Activating a non-existent version MUST fail without retiring mv1.
	err = repo.ActivateModelVersion(ctx, types.ModelRoleReranker, uuid.NewString())
	assert.True(t, errors.Is(err, ErrModelVersionNotFound))
	activeStillMV1, err := repo.GetActiveModelVersion(ctx, types.ModelRoleReranker)
	require.NoError(t, err)
	assert.Equal(t, mv1.ID, activeStillMV1.ID)

	// Activate mv2 -> mv1 automatically becomes retired, mv2 becomes active.
	require.NoError(t, repo.ActivateModelVersion(ctx, types.ModelRoleReranker, mv2.ID))
	active, err = repo.GetActiveModelVersion(ctx, types.ModelRoleReranker)
	require.NoError(t, err)
	assert.Equal(t, mv2.ID, active.ID)

	retiredMV1, err := repo.GetModelVersion(ctx, mv1.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ModelVersionStateRetired, retiredMV1.State)

	// Rollback to mv1 -> mv2 becomes retired, mv1 becomes active again.
	require.NoError(t, repo.ActivateModelVersion(ctx, types.ModelRoleReranker, mv1.ID))
	active, err = repo.GetActiveModelVersion(ctx, types.ModelRoleReranker)
	require.NoError(t, err)
	assert.Equal(t, mv1.ID, active.ID)

	retiredMV2, err := repo.GetModelVersion(ctx, mv2.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ModelVersionStateRetired, retiredMV2.State)

	// Clearing eval report with nil sets SQL NULL cleanly.
	require.NoError(t, repo.UpdateModelVersionEval(ctx, mv2.ID, types.ModelVersionStateEvaluating, nil))
	evalCleared, err := repo.GetModelVersion(ctx, mv2.ID)
	require.NoError(t, err)
	assert.Equal(t, types.ModelVersionStateEvaluating, evalCleared.State)
	assert.Nil(t, evalCleared.EvalReport)

	// ListModelVersions ordered newest-first.
	allMVs, err := repo.ListModelVersions(ctx, types.ModelRoleReranker)
	require.NoError(t, err)
	require.Len(t, allMVs, 2)
	assert.Equal(t, mv2.ID, allMVs[0].ID)
	assert.Equal(t, mv1.ID, allMVs[1].ID)

	// Invalid role checks.
	_, err = repo.GetActiveModelVersion(ctx, types.ModelRole("embedder"))
	assert.Error(t, err)
	_, err = repo.ListModelVersions(ctx, types.ModelRole("embedder"))
	assert.Error(t, err)
	assert.Error(t, repo.ActivateModelVersion(ctx, types.ModelRole("embedder"), mv1.ID))
	assert.True(t, errors.Is(
		repo.UpdateModelVersionEval(ctx, uuid.NewString(), types.ModelVersionStateRejected, nil),
		ErrModelVersionNotFound,
	))
}
