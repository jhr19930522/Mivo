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

func seedRegulationDoc(
	t *testing.T,
	db *gorm.DB,
	kbID string,
	title string,
	docNumber string,
	effectiveDate *time.Time,
	status *types.EffectivenessStatus,
	source *types.EffectivenessSource,
	businessLines []string,
) *types.Knowledge {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	doc := &types.Knowledge{
		ID:                  uuid.NewString(),
		TenantID:            1,
		KnowledgeBaseID:     kbID,
		CreatorID:           "alice",
		Type:                "file",
		Title:               title,
		FileName:            title + ".docx",
		FileType:            "docx",
		ParseStatus:         types.ParseStatusCompleted,
		EnableStatus:        "enabled",
		DocNumber:           docNumber,
		EffectiveDate:       effectiveDate,
		EffectivenessStatus: status,
		EffectivenessSource: source,
		BusinessLines:       types.StringSliceJSON(businessLines),
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	require.NoError(t, db.Create(doc).Error)
	return doc
}

func effStatusPtr(s types.EffectivenessStatus) *types.EffectivenessStatus { return &s }
func effSourcePtr(s types.EffectivenessSource) *types.EffectivenessSource { return &s }
func utcDatePtr(year int, month time.Month, day int) *time.Time {
	d := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	return &d
}
func float32Ptr(v float32) *float32 { return &v }

func TestRegulationRepositoryUpsertClauses(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewRegulationRepository(db)
	ctx := context.Background()

	kbID := uuid.NewString()
	docID := uuid.NewString()
	otherDocID := uuid.NewString()

	hash1 := strings.Repeat("1", 64)
	hash2 := strings.Repeat("2", 64)
	hash2v2 := strings.Repeat("9", 64)
	hash3 := strings.Repeat("3", 64)
	hash4 := strings.Repeat("4", 64)

	// Validation checks.
	assert.Error(t, repo.UpsertClauses(ctx, "", nil))
	assert.Error(t, repo.UpsertClauses(ctx, docID, []*types.RegulationClause{{ClauseKey: "   "}}))

	// 1. Initial upsert (including an enriched clause on a1 and a peer document clause).
	initial := []*types.RegulationClause{
		{
			TenantID:            1,
			KnowledgeBaseID:     kbID,
			ClauseKey:           "a2",
			Label:               "第二条",
			Breadcrumb:          "第一章 总则 > 第二条",
			Ordinal:             2,
			ContentHash:         hash2,
			ScenarioTags:        types.StringSliceJSON{"旧场景"},
			PlainInterpretation: "旧解读",
			EnrichStatus:        types.RegulationClauseEnrichCompleted,
		},
		{
			TenantID:            1,
			KnowledgeBaseID:     kbID,
			ClauseKey:           "a1",
			Label:               "第一条",
			Breadcrumb:          "第一章 总则 > 第一条",
			Ordinal:             1,
			ContentHash:         hash1,
			ScenarioTags:        types.StringSliceJSON{"准入"},
			PlainInterpretation: "第一条解读",
			EnrichStatus:        types.RegulationClauseEnrichCompleted,
		},
		{
			TenantID:        1,
			KnowledgeBaseID: kbID,
			ClauseKey:       "a3",
			Label:           "第三条",
			Breadcrumb:      "第一章 总则 > 第三条",
			Ordinal:         3,
			ContentHash:     hash3,
		},
	}
	require.NoError(t, repo.UpsertClauses(ctx, docID, initial))
	require.NoError(t, repo.UpsertClauses(ctx, otherDocID, []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: kbID, ClauseKey: "a1", Label: "第一条", Breadcrumb: "其他法规 > 第一条", Ordinal: 1, ContentHash: hash1},
	}))

	listed, err := repo.ListClausesByKnowledge(ctx, docID)
	require.NoError(t, err)
	require.Len(t, listed, 3)
	assert.Equal(t, []string{"a1", "a2", "a3"}, []string{listed[0].ClauseKey, listed[1].ClauseKey, listed[2].ClauseKey})

	idA1 := listed[0].ID
	idA2 := listed[1].ID
	idA3 := listed[2].ID
	require.NotEmpty(t, idA1)
	require.NotEmpty(t, idA2)
	require.NotEmpty(t, idA3)

	// 2. Re-parse:
	// - a1 unchanged hash: preserves ID AND existing enrichment.
	// - a2 changed hash: preserves ID, updates label/hash, clears stale enrichment.
	// - a3 omitted: soft-deleted.
	// - a4 inserted; duplicate a4 in input deduplicated cleanly.
	reparse := []*types.RegulationClause{
		{
			TenantID:        1,
			KnowledgeBaseID: kbID,
			ClauseKey:       "a1",
			Label:           "第一条",
			Breadcrumb:      "第一章 总则 > 第一条",
			Ordinal:         1,
			ContentHash:     hash1,
		},
		{
			TenantID:        1,
			KnowledgeBaseID: kbID,
			ClauseKey:       "a2",
			Label:           "第二条（修订）",
			Breadcrumb:      "第一章 总则 > 第二条（修订）",
			Ordinal:         2,
			ContentHash:     hash2v2,
		},
		{
			TenantID:        1,
			KnowledgeBaseID: kbID,
			ClauseKey:       "a4",
			Label:           "第四条（旧）",
			Breadcrumb:      "第一章 总则 > 第四条",
			Ordinal:         4,
			ContentHash:     hash4,
		},
		{
			TenantID:        1,
			KnowledgeBaseID: kbID,
			ClauseKey:       "a4",
			Label:           "第四条",
			Breadcrumb:      "第一章 总则 > 第四条",
			Ordinal:         3,
			ContentHash:     hash4,
		},
	}
	require.NoError(t, repo.UpsertClauses(ctx, docID, reparse))

	listed, err = repo.ListClausesByKnowledge(ctx, docID)
	require.NoError(t, err)
	require.Len(t, listed, 3)
	assert.Equal(t, []string{"a1", "a2", "a4"}, []string{listed[0].ClauseKey, listed[1].ClauseKey, listed[2].ClauseKey})

	// Stable IDs preserved across re-parse.
	assert.Equal(t, idA1, listed[0].ID)
	assert.Equal(t, types.StringSliceJSON{"准入"}, listed[0].ScenarioTags)
	assert.Equal(t, "第一条解读", listed[0].PlainInterpretation)
	assert.Equal(t, types.RegulationClauseEnrichCompleted, listed[0].EnrichStatus)

	assert.Equal(t, idA2, listed[1].ID)
	assert.Equal(t, "第二条（修订）", listed[1].Label)
	assert.Equal(t, hash2v2, listed[1].ContentHash)
	assert.Empty(t, listed[1].ScenarioTags)
	assert.Empty(t, listed[1].PlainInterpretation)
	assert.Equal(t, types.RegulationClauseEnrichNone, listed[1].EnrichStatus)

	assert.Equal(t, "第四条", listed[2].Label)

	// a3 is soft-deleted: active lookup returns ErrRegulationClauseNotFound (wrapping gorm.ErrRecordNotFound).
	_, err = repo.GetClauseByKey(ctx, docID, "a3")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrRegulationClauseNotFound))
	assert.True(t, errors.Is(err, gorm.ErrRecordNotFound))

	// Verify a3 row still exists unscoped with deleted_at set.
	var deletedA3 types.RegulationClause
	require.NoError(t, db.Unscoped().Where("id = ?", idA3).First(&deletedA3).Error)
	assert.True(t, deletedA3.DeletedAt.Valid)

	// Other document's clauses remain untouched.
	otherListed, err := repo.ListClausesByKnowledge(ctx, otherDocID)
	require.NoError(t, err)
	assert.Len(t, otherListed, 1)

	// 3. Re-parse where previously soft-deleted a3 reappears: must restore original ID without UNIQUE violation.
	require.NoError(t, repo.UpsertClauses(ctx, docID, []*types.RegulationClause{
		{
			TenantID:        1,
			KnowledgeBaseID: kbID,
			ClauseKey:       "a3",
			Label:           "第三条（恢复）",
			Breadcrumb:      "第一章 总则 > 第三条（恢复）",
			Ordinal:         1,
			ContentHash:     hash3,
		},
	}))
	restoredA3, err := repo.GetClauseByKey(ctx, docID, "a3")
	require.NoError(t, err)
	assert.Equal(t, idA3, restoredA3.ID)
	assert.Equal(t, "第三条（恢复）", restoredA3.Label)
	assert.False(t, restoredA3.DeletedAt.Valid)

	// 4. Empty re-parse soft-deletes all active clauses.
	require.NoError(t, repo.UpsertClauses(ctx, docID, nil))
	listed, err = repo.ListClausesByKnowledge(ctx, docID)
	require.NoError(t, err)
	assert.Empty(t, listed)
}

func TestRegulationRepositoryListExcludedKnowledgeIDs(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewRegulationRepository(db)
	ctx := context.Background()

	kb1 := uuid.NewString()
	kb2 := uuid.NewString()

	_ = seedRegulationDoc(t, db, kb1, "有效法规", "银发〔2021〕1号", utcDatePtr(2021, 1, 1), effStatusPtr(types.EffectivenessEffective), effSourcePtr(types.EffectivenessSourceDefault), nil)
	_ = seedRegulationDoc(t, db, kb1, "部分修订法规", "银发〔2021〕2号", utcDatePtr(2021, 2, 1), effStatusPtr(types.EffectivenessPartiallyAmended), effSourcePtr(types.EffectivenessSourceManual), nil)
	docRepealed := seedRegulationDoc(t, db, kb1, "已废止法规", "银发〔2015〕3号", utcDatePtr(2015, 3, 1), effStatusPtr(types.EffectivenessRepealed), effSourcePtr(types.EffectivenessSourceManual), nil)
	docFuture := seedRegulationDoc(t, db, kb1, "尚未生效法规", "银发〔2030〕4号", utcDatePtr(2030, 1, 1), effStatusPtr(types.EffectivenessNotYetEffective), effSourcePtr(types.EffectivenessSourceDateRule), nil)
	_ = seedRegulationDoc(t, db, kb1, "无状态普通文档", "", nil, nil, nil, nil)

	// Soft-deleted repealed document must not appear.
	docDeleted := seedRegulationDoc(t, db, kb1, "已删除废止法规", "银发〔2010〕5号", utcDatePtr(2010, 1, 1), effStatusPtr(types.EffectivenessRepealed), effSourcePtr(types.EffectivenessSourceManual), nil)
	require.NoError(t, db.Delete(docDeleted).Error)

	// Repealed document in a different Space (kb2).
	docKB2Repealed := seedRegulationDoc(t, db, kb2, "另一空间废止法规", "银发〔2011〕6号", utcDatePtr(2011, 1, 1), effStatusPtr(types.EffectivenessRepealed), effSourcePtr(types.EffectivenessSourceManual), nil)

	// Empty kbIDs returns empty slice.
	ids, err := repo.ListExcludedKnowledgeIDs(ctx, nil, false, false)
	require.NoError(t, err)
	assert.Empty(t, ids)

	// Default (includeRepealed=false, includeNotYetEffective=false): excludes both repealed & not_yet_effective.
	ids, err = repo.ListExcludedKnowledgeIDs(ctx, []string{kb1}, false, false)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{docRepealed.ID, docFuture.ID}, ids)

	// Include repealed -> only not_yet_effective excluded.
	ids, err = repo.ListExcludedKnowledgeIDs(ctx, []string{kb1}, true, false)
	require.NoError(t, err)
	assert.Equal(t, []string{docFuture.ID}, ids)

	// Include not_yet_effective -> only repealed excluded.
	ids, err = repo.ListExcludedKnowledgeIDs(ctx, []string{kb1}, false, true)
	require.NoError(t, err)
	assert.Equal(t, []string{docRepealed.ID}, ids)

	// Include both -> nothing excluded.
	ids, err = repo.ListExcludedKnowledgeIDs(ctx, []string{kb1}, true, true)
	require.NoError(t, err)
	assert.Empty(t, ids)

	// Multi-KB scope spans both Spaces.
	ids, err = repo.ListExcludedKnowledgeIDs(ctx, []string{kb1, kb2}, false, false)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{docRepealed.ID, docFuture.ID, docKB2Repealed.ID}, ids)
}

func TestRegulationRepositoryFilterKnowledgeIDsByRegulationMeta(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewRegulationRepository(db)
	ctx := context.Background()

	kb1 := uuid.NewString()
	kb2 := uuid.NewString()

	docA := seedRegulationDoc(t, db, kb1, "备付金办法", "中国人民银行令〔2021〕第1号", utcDatePtr(2021, 3, 1), effStatusPtr(types.EffectivenessEffective), effSourcePtr(types.EffectivenessSourceDefault), []string{"支付结算", "零售"})
	docB := seedRegulationDoc(t, db, kb1, "外资银行实施细则", "中国银监会令2019年第6号", utcDatePtr(2019, 12, 25), effStatusPtr(types.EffectivenessEffective), effSourcePtr(types.EffectivenessSourceDefault), []string{"对公", "跨境"})
	docC := seedRegulationDoc(t, db, kb1, "1104报表说明", "G4F_2024%测试", utcDatePtr(2024, 1, 1), effStatusPtr(types.EffectivenessEffective), effSourcePtr(types.EffectivenessSourceDefault), []string{"小微零售", "财务会计"})
	docNoDate := seedRegulationDoc(t, db, kb1, "无生效日期指引", "银办发〔2022〕10号", nil, effStatusPtr(types.EffectivenessEffective), effSourcePtr(types.EffectivenessSourceDefault), []string{"信贷"})
	_ = seedRegulationDoc(t, db, kb2, "其他空间文档", "中国人民银行令〔2021〕第1号", utcDatePtr(2021, 3, 1), effStatusPtr(types.EffectivenessEffective), effSourcePtr(types.EffectivenessSourceDefault), []string{"零售"})

	// 1. DocNumbers OR + case-insensitive ASCII + literal wildcard escaping.
	ids, err := repo.FilterKnowledgeIDsByRegulationMeta(ctx, []string{kb1}, &types.RegulationFilter{
		DocNumbers: []string{"〔2021〕第1号", "g4f_2024%"},
	})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{docA.ID, docC.ID}, ids)

	// Wildcard '%' in query must NOT match arbitrary doc numbers.
	ids, err = repo.FilterKnowledgeIDsByRegulationMeta(ctx, []string{kb1}, &types.RegulationFilter{
		DocNumbers: []string{"%"},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{docC.ID}, ids)

	// 2. EffectiveDate inclusive bounds (excludes rows with NULL effective_date).
	ids, err = repo.FilterKnowledgeIDsByRegulationMeta(ctx, []string{kb1}, &types.RegulationFilter{
		EffectiveFrom: "2019-12-25",
		EffectiveTo:   "2021-03-01",
	})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{docA.ID, docB.ID}, ids)

	// Invalid date format returns an error.
	_, err = repo.FilterKnowledgeIDsByRegulationMeta(ctx, []string{kb1}, &types.RegulationFilter{
		EffectiveFrom: "2021/03/01",
	})
	assert.Error(t, err)

	// 3. BusinessLines exact JSON array element OR matching ("零售" must not match "小微零售").
	ids, err = repo.FilterKnowledgeIDsByRegulationMeta(ctx, []string{kb1}, &types.RegulationFilter{
		BusinessLines: []string{"零售", "信贷"},
	})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{docA.ID, docNoDate.ID}, ids)

	// 4. Combined multi-facet AND.
	ids, err = repo.FilterKnowledgeIDsByRegulationMeta(ctx, []string{kb1}, &types.RegulationFilter{
		DocNumbers:    []string{"银行"},
		EffectiveFrom: "2020-01-01",
		BusinessLines: []string{"零售"},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{docA.ID}, ids)

	// 5. Nil filter returns all active docs in kb1.
	ids, err = repo.FilterKnowledgeIDsByRegulationMeta(ctx, []string{kb1}, nil)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{docA.ID, docB.ID, docC.ID, docNoDate.ID}, ids)
}

func TestRegulationRepositoryUpdateKnowledgeRegulationMeta(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewRegulationRepository(db)
	ctx := context.Background()

	kbID := uuid.NewString()
	doc := seedRegulationDoc(t, db, kbID, "测试制度", "", nil, nil, nil, nil)
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", doc.ID).Update("pending_subtasks_count", 3).Error)

	// Update all 7 regulatory metadata columns.
	require.NoError(t, repo.UpdateKnowledgeRegulationMeta(ctx, doc.ID, map[string]any{
		"doc_number":           "银发〔2024〕88号",
		"issuing_authority":    "中国人民银行",
		"effective_date":       "2024-07-01",
		"effectiveness_status": types.EffectivenessEffective,
		"effectiveness_source": types.EffectivenessSourceManual,
		"business_lines":       []string{"零售", "信贷"},
		"regulation_meta_source": map[string]string{
			"doc_number":           types.RegulationMetaSourceManual,
			"effectiveness_status": types.RegulationMetaSourceManual,
		},
	}))

	var updated types.Knowledge
	require.NoError(t, db.First(&updated, "id = ?", doc.ID).Error)
	assert.Equal(t, "银发〔2024〕88号", updated.DocNumber)
	assert.Equal(t, "中国人民银行", updated.IssuingAuthority)
	require.NotNil(t, updated.EffectiveDate)
	assert.Equal(t, "2024-07-01", updated.EffectiveDate.UTC().Format("2006-01-02"))
	require.NotNil(t, updated.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessEffective, *updated.EffectivenessStatus)
	require.NotNil(t, updated.EffectivenessSource)
	assert.Equal(t, types.EffectivenessSourceManual, *updated.EffectivenessSource)
	assert.Equal(t, types.StringSliceJSON{"零售", "信贷"}, updated.BusinessLines)
	assert.Equal(t, types.StringMapJSON{
		"doc_number":           types.RegulationMetaSourceManual,
		"effectiveness_status": types.RegulationMetaSourceManual,
	}, updated.RegulationMetaSource)
	// Unrelated columns stay untouched.
	assert.Equal(t, 3, updated.PendingSubtasksCount)
	assert.Equal(t, "测试制度", updated.Title)

	// Clearing effective_date with nil sets SQL NULL.
	require.NoError(t, repo.UpdateKnowledgeRegulationMeta(ctx, doc.ID, map[string]any{
		"effective_date": nil,
	}))
	var cleared types.Knowledge
	require.NoError(t, db.First(&cleared, "id = ?", doc.ID).Error)
	assert.Nil(t, cleared.EffectiveDate)

	// Validation & error cases.
	assert.Error(t, repo.UpdateKnowledgeRegulationMeta(ctx, doc.ID, map[string]any{"title": "hacked"}))
	assert.Error(t, repo.UpdateKnowledgeRegulationMeta(ctx, doc.ID, map[string]any{"effectiveness_status": "bogus"}))
	assert.Error(t, repo.UpdateKnowledgeRegulationMeta(ctx, doc.ID, map[string]any{"effectiveness_source": "ai"}))
	assert.Error(t, repo.UpdateKnowledgeRegulationMeta(ctx, doc.ID, map[string]any{"effective_date": "not-a-date"}))
	assert.True(t, errors.Is(
		repo.UpdateKnowledgeRegulationMeta(ctx, uuid.NewString(), map[string]any{"doc_number": "X"}),
		ErrKnowledgeNotFound,
	))
}

func TestRegulationRepositoryTransitionDueNotYetEffective(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewRegulationRepository(db)
	ctx := context.Background()

	kbID := uuid.NewString()
	today := time.Date(2026, 6, 1, 15, 30, 0, 0, time.FixedZone("CST", 8*3600))

	dueToday := seedRegulationDoc(t, db, kbID, "今日生效", "文号1", utcDatePtr(2026, 6, 1), effStatusPtr(types.EffectivenessNotYetEffective), effSourcePtr(types.EffectivenessSourceDateRule), nil)
	duePastDefault := seedRegulationDoc(t, db, kbID, "昨日生效默认源", "文号2", utcDatePtr(2026, 5, 31), effStatusPtr(types.EffectivenessNotYetEffective), effSourcePtr(types.EffectivenessSourceDefault), nil)
	duePastNilSource := seedRegulationDoc(t, db, kbID, "昨日生效空源", "文号3", utcDatePtr(2026, 5, 30), effStatusPtr(types.EffectivenessNotYetEffective), nil, nil)
	manualOverride := seedRegulationDoc(t, db, kbID, "人工锁定尚未生效", "文号4", utcDatePtr(2026, 5, 1), effStatusPtr(types.EffectivenessNotYetEffective), effSourcePtr(types.EffectivenessSourceManual), nil)
	futureDoc := seedRegulationDoc(t, db, kbID, "明日生效", "文号5", utcDatePtr(2026, 6, 2), effStatusPtr(types.EffectivenessNotYetEffective), effSourcePtr(types.EffectivenessSourceDateRule), nil)
	noDateDoc := seedRegulationDoc(t, db, kbID, "无日期尚未生效", "文号6", nil, effStatusPtr(types.EffectivenessNotYetEffective), effSourcePtr(types.EffectivenessSourceDefault), nil)
	repealedDoc := seedRegulationDoc(t, db, kbID, "已废止", "文号7", utcDatePtr(2020, 1, 1), effStatusPtr(types.EffectivenessRepealed), effSourcePtr(types.EffectivenessSourceDateRule), nil)

	affected, err := repo.TransitionDueNotYetEffective(ctx, today)
	require.NoError(t, err)
	assert.Equal(t, int64(3), affected)

	checkStatus := func(id string, wantStatus types.EffectivenessStatus, wantSource *types.EffectivenessSource) {
		var row types.Knowledge
		require.NoError(t, db.First(&row, "id = ?", id).Error)
		require.NotNil(t, row.EffectivenessStatus)
		assert.Equal(t, wantStatus, *row.EffectivenessStatus)
		if wantSource == nil {
			assert.Nil(t, row.EffectivenessSource)
		} else {
			require.NotNil(t, row.EffectivenessSource)
			assert.Equal(t, *wantSource, *row.EffectivenessSource)
		}
	}

	checkStatus(dueToday.ID, types.EffectivenessEffective, effSourcePtr(types.EffectivenessSourceDateRule))
	checkStatus(duePastDefault.ID, types.EffectivenessEffective, effSourcePtr(types.EffectivenessSourceDateRule))
	checkStatus(duePastNilSource.ID, types.EffectivenessEffective, effSourcePtr(types.EffectivenessSourceDateRule))
	checkStatus(manualOverride.ID, types.EffectivenessNotYetEffective, effSourcePtr(types.EffectivenessSourceManual))
	checkStatus(futureDoc.ID, types.EffectivenessNotYetEffective, effSourcePtr(types.EffectivenessSourceDateRule))
	checkStatus(noDateDoc.ID, types.EffectivenessNotYetEffective, effSourcePtr(types.EffectivenessSourceDefault))
	checkStatus(repealedDoc.ID, types.EffectivenessRepealed, effSourcePtr(types.EffectivenessSourceDateRule))

	// Running again is idempotent (0 more rows transitioned).
	affectedAgain, err := repo.TransitionDueNotYetEffective(ctx, today)
	require.NoError(t, err)
	assert.Equal(t, int64(0), affectedAgain)
}

func TestRegulationRepositorySupersedeCandidates(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewRegulationRepository(db)
	ctx := context.Background()

	kb1 := uuid.NewString()
	kb2 := uuid.NewString()
	oldDoc := seedRegulationDoc(t, db, kb1, "外资银行管理条例实施细则（2015修订）", "银监会令2015年第7号", utcDatePtr(2015, 9, 1), effStatusPtr(types.EffectivenessEffective), effSourcePtr(types.EffectivenessSourceDefault), nil)
	newDoc := seedRegulationDoc(t, db, kb1, "外资银行管理条例实施细则（2019修订）", "银保监会令2019年第6号", utcDatePtr(2019, 12, 25), effStatusPtr(types.EffectivenessEffective), effSourcePtr(types.EffectivenessSourceDefault), nil)
	dupDoc := seedRegulationDoc(t, db, kb1, "外资银行管理条例实施细则（2019修订）副本", "", nil, nil, nil, nil)
	otherKBNew := seedRegulationDoc(t, db, kb2, "其他空间新法规", "", nil, nil, nil, nil)
	otherKBOld := seedRegulationDoc(t, db, kb2, "其他空间旧法规", "", nil, nil, nil, nil)

	// Validation errors.
	assert.Error(t, repo.UpsertSupersedeCandidate(ctx, nil))
	assert.Error(t, repo.UpsertSupersedeCandidate(ctx, &types.SupersedeCandidate{
		KnowledgeBaseID: kb1, NewKnowledgeID: newDoc.ID, OldKnowledgeID: newDoc.ID, Kind: types.SupersedeKindNewVersion,
	}))
	assert.Error(t, repo.UpsertSupersedeCandidate(ctx, &types.SupersedeCandidate{
		KnowledgeBaseID: kb1, NewKnowledgeID: newDoc.ID, OldKnowledgeID: oldDoc.ID, Kind: "bogus",
	}))

	// 1. Insert first candidate and verify hydrated titles.
	c1 := &types.SupersedeCandidate{
		TenantID:        1,
		KnowledgeBaseID: kb1,
		NewKnowledgeID:  newDoc.ID,
		OldKnowledgeID:  oldDoc.ID,
		Kind:            types.SupersedeKindNewVersion,
		TitleSimilarity: float32Ptr(0.88),
		ClauseOverlap:   float32Ptr(0.62),
	}
	require.NoError(t, repo.UpsertSupersedeCandidate(ctx, c1))
	require.NotEmpty(t, c1.ID)
	originalID := c1.ID

	got, err := repo.GetSupersedeCandidate(ctx, c1.ID)
	require.NoError(t, err)
	assert.Equal(t, types.SupersedeStatePending, got.State)
	assert.Equal(t, newDoc.Title, got.NewTitle)
	assert.Equal(t, oldDoc.Title, got.OldTitle)
	assert.Equal(t, "银保监会令2019年第6号", got.NewDocNumber)
	assert.Equal(t, "银监会令2015年第7号", got.OldDocNumber)
	assert.Equal(t, "2019-12-25", got.NewEffectiveDate)
	assert.Equal(t, "2015-09-01", got.OldEffectiveDate)
	assert.Equal(t, newDoc.ID, got.RecommendedNewKnowledgeID)
	assert.Equal(t, types.SupersedeRecommendationReasonEffectiveDate, got.RecommendationReason)
	require.NotNil(t, got.TitleSimilarity)
	assert.InDelta(t, 0.88, float64(*got.TitleSimilarity), 1e-5)

	// 2. Re-upsert same pair preserves ID and updates scores.
	c1Updated := &types.SupersedeCandidate{
		TenantID:        1,
		KnowledgeBaseID: kb1,
		NewKnowledgeID:  newDoc.ID,
		OldKnowledgeID:  oldDoc.ID,
		Kind:            types.SupersedeKindNewVersion,
		TitleSimilarity: float32Ptr(0.95),
		ClauseOverlap:   float32Ptr(0.79),
	}
	require.NoError(t, repo.UpsertSupersedeCandidate(ctx, c1Updated))
	assert.Equal(t, originalID, c1Updated.ID)

	// Add second candidate in kb1 and one in kb2.
	c2 := &types.SupersedeCandidate{
		TenantID:        1,
		KnowledgeBaseID: kb1,
		NewKnowledgeID:  dupDoc.ID,
		OldKnowledgeID:  newDoc.ID,
		Kind:            types.SupersedeKindDuplicate,
		TitleSimilarity: float32Ptr(0.99),
	}
	require.NoError(t, repo.UpsertSupersedeCandidate(ctx, c2))
	require.NoError(t, repo.UpsertSupersedeCandidate(ctx, &types.SupersedeCandidate{
		TenantID:        1,
		KnowledgeBaseID: kb2,
		NewKnowledgeID:  otherKBNew.ID,
		OldKnowledgeID:  otherKBOld.ID,
		Kind:            types.SupersedeKindNewVersion,
	}))

	pendingKB1, err := repo.ListSupersedeCandidatesByKB(ctx, kb1, types.SupersedeStatePending)
	require.NoError(t, err)
	assert.Len(t, pendingKB1, 2)

	// 3. Resolve c1 as marked_repealed.
	assert.Error(t, repo.ResolveSupersedeCandidate(ctx, c1.ID, types.SupersedeStatePending, "admin"))
	assert.True(t, errors.Is(
		repo.ResolveSupersedeCandidate(ctx, uuid.NewString(), types.SupersedeStateDismissed, "admin"),
		ErrSupersedeCandidateNotFound,
	))

	require.NoError(t, repo.ResolveSupersedeCandidate(ctx, c1.ID, types.SupersedeStateMarkedRepealed, "user-admin"))
	resolved, err := repo.GetSupersedeCandidate(ctx, c1.ID)
	require.NoError(t, err)
	assert.Equal(t, types.SupersedeStateMarkedRepealed, resolved.State)
	require.NotNil(t, resolved.ResolvedBy)
	assert.Equal(t, "user-admin", *resolved.ResolvedBy)
	require.NotNil(t, resolved.ResolvedAt)

	// 4. Re-upserting a resolved pair must NOT overwrite human resolution state.
	require.NoError(t, repo.UpsertSupersedeCandidate(ctx, &types.SupersedeCandidate{
		TenantID:        1,
		KnowledgeBaseID: kb1,
		NewKnowledgeID:  newDoc.ID,
		OldKnowledgeID:  oldDoc.ID,
		Kind:            types.SupersedeKindNewVersion,
		TitleSimilarity: float32Ptr(0.96),
	}))
	afterReUpsert, err := repo.GetSupersedeCandidate(ctx, c1.ID)
	require.NoError(t, err)
	assert.Equal(t, types.SupersedeStateMarkedRepealed, afterReUpsert.State)
	require.NotNil(t, afterReUpsert.ResolvedBy)
	assert.Equal(t, "user-admin", *afterReUpsert.ResolvedBy)

	// 5. Filter by state vs all states.
	pendingKB1, err = repo.ListSupersedeCandidatesByKB(ctx, kb1, types.SupersedeStatePending)
	require.NoError(t, err)
	require.Len(t, pendingKB1, 1)
	assert.Equal(t, c2.ID, pendingKB1[0].ID)

	allKB1, err := repo.ListSupersedeCandidatesByKB(ctx, kb1, "")
	require.NoError(t, err)
	assert.Len(t, allKB1, 2)

	// 6. Reverse upsert against an already-resolved pair must NOT overwrite or insert a mirrored row.
	revResolved := &types.SupersedeCandidate{
		TenantID:        1,
		KnowledgeBaseID: kb1,
		NewKnowledgeID:  oldDoc.ID,
		OldKnowledgeID:  newDoc.ID,
		Kind:            types.SupersedeKindNewVersion,
		TitleSimilarity: float32Ptr(0.91),
	}
	require.NoError(t, repo.UpsertSupersedeCandidate(ctx, revResolved))
	assert.Equal(t, c1.ID, revResolved.ID)
	assert.Equal(t, newDoc.ID, revResolved.NewKnowledgeID)
	assert.Equal(t, oldDoc.ID, revResolved.OldKnowledgeID)
	assert.Equal(t, types.SupersedeStateMarkedRepealed, revResolved.State)
	allKB1, err = repo.ListSupersedeCandidatesByKB(ctx, kb1, "")
	require.NoError(t, err)
	assert.Len(t, allKB1, 2)

	// 7. Reverse upsert against a PENDING pair flips it in-place preserving ID.
	earlyDoc := seedRegulationDoc(t, db, kb1, "早期办法（2016）", "银监发〔2016〕1号", utcDatePtr(2016, 3, 1), effStatusPtr(types.EffectivenessEffective), effSourcePtr(types.EffectivenessSourceDefault), nil)
	lateDoc := seedRegulationDoc(t, db, kb1, "新版办法（2024）", "金发〔2024〕2号", utcDatePtr(2024, 6, 1), effStatusPtr(types.EffectivenessEffective), effSourcePtr(types.EffectivenessSourceDefault), nil)
	reversedPending := &types.SupersedeCandidate{
		TenantID:        1,
		KnowledgeBaseID: kb1,
		NewKnowledgeID:  earlyDoc.ID, // initially stored backwards
		OldKnowledgeID:  lateDoc.ID,
		Kind:            types.SupersedeKindNewVersion,
		TitleSimilarity: float32Ptr(0.90),
	}
	require.NoError(t, repo.UpsertSupersedeCandidate(ctx, reversedPending))
	flippedID := reversedPending.ID

	// Hydrated recommendation points to lateDoc even while DB stores earlyDoc as new.
	fetchedRev, err := repo.GetSupersedeCandidate(ctx, flippedID)
	require.NoError(t, err)
	assert.Equal(t, "2016-03-01", fetchedRev.NewEffectiveDate)
	assert.Equal(t, "2024-06-01", fetchedRev.OldEffectiveDate)
	assert.Equal(t, lateDoc.ID, fetchedRev.RecommendedNewKnowledgeID)
	assert.Equal(t, types.SupersedeRecommendationReasonEffectiveDate, fetchedRev.RecommendationReason)

	corrected := &types.SupersedeCandidate{
		TenantID:        1,
		KnowledgeBaseID: kb1,
		NewKnowledgeID:  lateDoc.ID,
		OldKnowledgeID:  earlyDoc.ID,
		Kind:            types.SupersedeKindNewVersion,
		TitleSimilarity: float32Ptr(0.94),
	}
	require.NoError(t, repo.UpsertSupersedeCandidate(ctx, corrected))
	assert.Equal(t, flippedID, corrected.ID)
	fetchedFixed, err := repo.GetSupersedeCandidate(ctx, flippedID)
	require.NoError(t, err)
	assert.Equal(t, lateDoc.ID, fetchedFixed.NewKnowledgeID)
	assert.Equal(t, earlyDoc.ID, fetchedFixed.OldKnowledgeID)
	assert.Equal(t, lateDoc.ID, fetchedFixed.RecommendedNewKnowledgeID)

	// 8. OrientSupersedeCandidate: rejects outsider IDs, rejects resolved rows, flips pending and prunes duplicate reverse rows.
	_, err = repo.OrientSupersedeCandidate(ctx, flippedID, lateDoc.ID, otherKBOld.ID)
	assert.ErrorIs(t, err, ErrSupersedeCandidateMemberMismatch)
	_, err = repo.OrientSupersedeCandidate(ctx, c1.ID, oldDoc.ID, newDoc.ID)
	assert.ErrorIs(t, err, ErrSupersedeCandidateAlreadyResolved)

	// Seed a legacy duplicate reversed pending row directly to ensure Orient prunes it without UNIQUE violation.
	legacyDup := &types.SupersedeCandidate{
		ID:              uuid.NewString(),
		TenantID:        1,
		KnowledgeBaseID: kb1,
		NewKnowledgeID:  earlyDoc.ID,
		OldKnowledgeID:  lateDoc.ID,
		Kind:            types.SupersedeKindNewVersion,
		State:           types.SupersedeStatePending,
		CreatedAt:       time.Now().UTC(),
	}
	require.NoError(t, db.Create(legacyDup).Error)
	oriented, err := repo.OrientSupersedeCandidate(ctx, flippedID, earlyDoc.ID, lateDoc.ID)
	require.NoError(t, err)
	assert.Equal(t, earlyDoc.ID, oriented.NewKnowledgeID)
	assert.Equal(t, lateDoc.ID, oriented.OldKnowledgeID)
	assert.Equal(t, lateDoc.ID, oriented.RecommendedNewKnowledgeID)
	_, err = repo.GetSupersedeCandidate(ctx, legacyDup.ID)
	assert.ErrorIs(t, err, ErrSupersedeCandidateNotFound)
	// Duplicate candidates leave recommendation empty.
	dupGot, err := repo.GetSupersedeCandidate(ctx, c2.ID)
	require.NoError(t, err)
	assert.Empty(t, dupGot.RecommendedNewKnowledgeID)
	assert.Empty(t, dupGot.RecommendationReason)
}
