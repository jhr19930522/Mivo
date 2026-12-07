package regulation

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeRegulationTitleAndSimilarity(t *testing.T) {
	a := NormalizeRegulationTitle("533-商业银行资本管理办法（试行）（银监会令2012年第1号）.pdf")
	b := NormalizeRegulationTitle("商业银行资本管理办法（2024版）（国家金融监督管理总局令2023年第4号）.docx")
	assert.Equal(t, "商业银行资本管理办法", a)
	assert.Equal(t, "商业银行资本管理办法", b)
	assert.InDelta(t, 1.0, TitleSimilarity(a, b), 1e-6)

	// Unrelated regulations should stay well below 0.6.
	unrelated := TitleSimilarity("商业银行资本管理办法", "非银行支付机构监督管理条例")
	assert.Less(t, unrelated, 0.3)

	// Similar revision titles should exceed 0.6.
	revised := TitleSimilarity(
		"关于规范金融机构资产管理业务的指导意见（银发〔2018〕106号）",
		"关于规范金融机构资产管理业务的指导意见（2024修订）",
	)
	assert.InDelta(t, 1.0, revised, 1e-6)
	// Full ministerial order with parenthesized year+number must not leave a dangling agency+令 prefix.
	orderParen := TitleSimilarity(
		"中国银保监会信访工作办法.docx",
		"中国银保监会信访工作办法   中国银行保险监督管理委员会令（2020年第2号）.docx",
	)
	assert.InDelta(t, 1.0, orderParen, 1e-6)

	trailingLing := TitleSimilarity(
		"个人定期存单质押贷款办法.docx",
		"个人定期存单质押贷款办法（中国银行业监督管理委员会2007年第4号令）.docx",
	)
	assert.InDelta(t, 1.0, trailingLing, 1e-6)
}

func TestDocNumberStemMatch(t *testing.T) {
	assert.True(t, DocNumberStemMatch("银监发〔2006〕9号", "银监发[2006]第9号"))
	assert.True(t, DocNumberStemMatch("银监发 〔2006〕 09 号", "银监发〔2006〕9号"))
	assert.True(t, DocNumberStemMatch("中国银保监会令2019年第6号", "中国银行保险监督管理委员会令〔2019〕第6号"))
	assert.True(t, DocNumberStemMatch("中国银行业监督管理委员会2006年第5号令", "中国银行业监督管理委员会令2006年第5号"))
	assert.True(t, DocNumberStemMatch("中国银行保险监督管理委员会令2020年第2号", "中国银行保险监督管理委员会令（2020年第2号"))
	assert.False(t, DocNumberStemMatch("银监发〔2006〕9号", "银监发〔2006〕10号"))
	assert.False(t, DocNumberStemMatch("", ""))
}

func TestDetectSupersedeCandidates_SameSpaceDuplicateNewVersionAndIsolation(t *testing.T) {
	ctx := context.Background()
	db := newTestRegulationDB(t)
	regRepo := repository.NewRegulationRepository(db)
	kgRepo := repository.NewKnowledgeRepository(db)

	oldEff := time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC)
	newEff := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	effStatus := types.EffectivenessEffective
	effSrc := types.EffectivenessSourceDefault

	oldDoc := &types.Knowledge{
		ID:                  "doc-old",
		TenantID:            1,
		KnowledgeBaseID:     "space-a",
		Title:               "533-商业银行资本管理办法（2019修订）",
		FileHash:            "hash-old",
		ParseStatus:         types.ParseStatusCompleted,
		EffectiveDate:       &oldEff,
		EffectivenessStatus: &effStatus,
		EffectivenessSource: &effSrc,
		CreatedAt:           time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	newVersionDoc := &types.Knowledge{
		ID:                  "doc-new-ver",
		TenantID:            1,
		KnowledgeBaseID:     "space-a",
		Title:               "商业银行资本管理办法（2024版）",
		FileHash:            "hash-new-ver",
		ParseStatus:         types.ParseStatusCompleted,
		EffectiveDate:       &newEff,
		EffectivenessStatus: &effStatus,
		EffectivenessSource: &effSrc,
		CreatedAt:           time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC),
	}
	dupDoc := &types.Knowledge{
		ID:                  "doc-dup",
		TenantID:            1,
		KnowledgeBaseID:     "space-a",
		Title:               "商业银行资本管理办法（副本）",
		FileHash:            "hash-old", // Exact re-upload of oldDoc
		ParseStatus:         types.ParseStatusCompleted,
		EffectiveDate:       &oldEff,
		EffectivenessStatus: &effStatus,
		EffectivenessSource: &effSrc,
		CreatedAt:           time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC),
	}
	otherSpaceDoc := &types.Knowledge{
		ID:                  "doc-other-space",
		TenantID:            1,
		KnowledgeBaseID:     "space-b", // Different Space — MUST NEVER cross ACL boundary!
		Title:               "商业银行资本管理办法（2019修订）",
		FileHash:            "hash-old",
		ParseStatus:         types.ParseStatusCompleted,
		EffectiveDate:       &oldEff,
		EffectivenessStatus: &effStatus,
		EffectivenessSource: &effSrc,
		CreatedAt:           time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	for _, d := range []*types.Knowledge{oldDoc, newVersionDoc, otherSpaceDoc} {
		require.NoError(t, db.Create(d).Error)
	}

	// Clauses: 4 out of 6 shared hashes => Jaccard = 4 / 8 = 0.50 (in [0.30, 0.98))
	require.NoError(t, regRepo.UpsertClauses(ctx, oldDoc.ID, []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: "space-a", ClauseKey: "a1", Label: "第一条", Breadcrumb: "b1", Ordinal: 0, ContentHash: "h1"},
		{TenantID: 1, KnowledgeBaseID: "space-a", ClauseKey: "a2", Label: "第二条", Breadcrumb: "b2", Ordinal: 1, ContentHash: "h2"},
		{TenantID: 1, KnowledgeBaseID: "space-a", ClauseKey: "a3", Label: "第三条", Breadcrumb: "b3", Ordinal: 2, ContentHash: "h3"},
		{TenantID: 1, KnowledgeBaseID: "space-a", ClauseKey: "a4", Label: "第四条", Breadcrumb: "b4", Ordinal: 3, ContentHash: "h4"},
		{TenantID: 1, KnowledgeBaseID: "space-a", ClauseKey: "a5", Label: "第五条", Breadcrumb: "b5", Ordinal: 4, ContentHash: "h5-old"},
		{TenantID: 1, KnowledgeBaseID: "space-a", ClauseKey: "a6", Label: "第六条", Breadcrumb: "b6", Ordinal: 5, ContentHash: "h6-old"},
	}))
	require.NoError(t, regRepo.UpsertClauses(ctx, newVersionDoc.ID, []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: "space-a", ClauseKey: "a1", Label: "第一条", Breadcrumb: "b1", Ordinal: 0, ContentHash: "h1"},
		{TenantID: 1, KnowledgeBaseID: "space-a", ClauseKey: "a2", Label: "第二条", Breadcrumb: "b2", Ordinal: 1, ContentHash: "h2"},
		{TenantID: 1, KnowledgeBaseID: "space-a", ClauseKey: "a3", Label: "第三条", Breadcrumb: "b3", Ordinal: 2, ContentHash: "h3"},
		{TenantID: 1, KnowledgeBaseID: "space-a", ClauseKey: "a4", Label: "第四条", Breadcrumb: "b4", Ordinal: 3, ContentHash: "h4"},
		{TenantID: 1, KnowledgeBaseID: "space-a", ClauseKey: "a5", Label: "第五条", Breadcrumb: "b5", Ordinal: 4, ContentHash: "h5-new"},
		{TenantID: 1, KnowledgeBaseID: "space-a", ClauseKey: "a6", Label: "第六条", Breadcrumb: "b6", Ordinal: 5, ContentHash: "h6-new"},
	}))

	// 1. Detect new_version for newVersionDoc against space-a only (never crosses to space-b).
	cands, err := DetectSupersedeCandidates(ctx, regRepo, kgRepo, newVersionDoc)
	require.NoError(t, err)
	require.Len(t, cands, 1)
	assert.Equal(t, types.SupersedeKindNewVersion, cands[0].Kind)
	assert.Equal(t, types.SupersedeStatePending, cands[0].State)
	assert.Equal(t, oldDoc.ID, cands[0].OldKnowledgeID)
	assert.Equal(t, newVersionDoc.ID, cands[0].NewKnowledgeID)
	assert.NotEqual(t, otherSpaceDoc.ID, cands[0].OldKnowledgeID)
	require.NotNil(t, cands[0].ClauseOverlap)
	assert.InDelta(t, 0.5, float64(*cands[0].ClauseOverlap), 0.01)

	// 2. Now upload dupDoc (identical file_hash to oldDoc). Old doc status must NOT change.
	require.NoError(t, db.Create(dupDoc).Error)
	dupCands, err := DetectSupersedeCandidates(ctx, regRepo, kgRepo, dupDoc)
	require.NoError(t, err)
	var foundDup *types.SupersedeCandidate
	for _, c := range dupCands {
		if c.OldKnowledgeID == oldDoc.ID {
			foundDup = c
		}
		assert.NotEqual(t, otherSpaceDoc.ID, c.OldKnowledgeID, "must never pair across Spaces")
	}
	require.NotNil(t, foundDup)
	assert.Equal(t, types.SupersedeKindDuplicate, foundDup.Kind)
	assert.Equal(t, types.SupersedeStatePending, foundDup.State)

	var reloadedOld types.Knowledge
	require.NoError(t, db.First(&reloadedOld, "id = ?", oldDoc.ID).Error)
	require.NotNil(t, reloadedOld.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessEffective, *reloadedOld.EffectivenessStatus, "duplicate detection must never alter old doc effectiveness")
}

func TestApplySupersedeResolution_RulesAndDuplicateGuard(t *testing.T) {
	ctx := context.Background()
	db := newTestRegulationDB(t)
	regRepo := repository.NewRegulationRepository(db)

	eff := types.EffectivenessEffective
	defSrc := types.EffectivenessSourceDefault
	oldDoc1 := &types.Knowledge{ID: "old-1", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "旧办法一", EffectivenessStatus: &eff, EffectivenessSource: &defSrc}
	oldDoc2 := &types.Knowledge{ID: "old-2", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "旧办法二", EffectivenessStatus: &eff, EffectivenessSource: &defSrc}
	oldDoc3 := &types.Knowledge{ID: "old-3", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "旧办法三", EffectivenessStatus: &eff, EffectivenessSource: &defSrc}
	newDoc := &types.Knowledge{ID: "new-1", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "新办法", EffectivenessStatus: &eff, EffectivenessSource: &defSrc}
	for _, d := range []*types.Knowledge{oldDoc1, oldDoc2, oldDoc3, newDoc} {
		require.NoError(t, db.Create(d).Error)
	}

	candRepeal := &types.SupersedeCandidate{TenantID: 1, KnowledgeBaseID: "kb-1", NewKnowledgeID: newDoc.ID, OldKnowledgeID: oldDoc1.ID, Kind: types.SupersedeKindNewVersion}
	candPartial := &types.SupersedeCandidate{TenantID: 1, KnowledgeBaseID: "kb-1", NewKnowledgeID: newDoc.ID, OldKnowledgeID: oldDoc2.ID, Kind: types.SupersedeKindNewVersion}
	candDup := &types.SupersedeCandidate{TenantID: 1, KnowledgeBaseID: "kb-1", NewKnowledgeID: newDoc.ID, OldKnowledgeID: oldDoc3.ID, Kind: types.SupersedeKindDuplicate}
	for _, c := range []*types.SupersedeCandidate{candRepeal, candPartial, candDup} {
		require.NoError(t, regRepo.UpsertSupersedeCandidate(ctx, c))
	}

	// mark_repealed on new_version
	res1, err := ApplySupersedeResolution(ctx, regRepo, candRepeal.ID, types.SupersedeActionMarkRepealed, "editor-1", "")
	require.NoError(t, err)
	assert.Equal(t, types.SupersedeStateMarkedRepealed, res1.State)
	var d1 types.Knowledge
	require.NoError(t, db.First(&d1, "id = ?", oldDoc1.ID).Error)
	assert.Equal(t, types.EffectivenessRepealed, *d1.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessSourceManual, *d1.EffectivenessSource)

	// mark_partial on new_version
	res2, err := ApplySupersedeResolution(ctx, regRepo, candPartial.ID, types.SupersedeActionMarkPartial, "editor-1", "")
	require.NoError(t, err)
	assert.Equal(t, types.SupersedeStateMarkedPartial, res2.State)
	var d2 types.Knowledge
	require.NoError(t, db.First(&d2, "id = ?", oldDoc2.ID).Error)
	assert.Equal(t, types.EffectivenessPartiallyAmended, *d2.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessSourceManual, *d2.EffectivenessSource)

	// Reject mark_repealed / mark_partial on duplicate!
	_, err = ApplySupersedeResolution(ctx, regRepo, candDup.ID, types.SupersedeActionMarkRepealed, "editor-1", "")
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, 400, appErr.HTTPCode)

	_, err = ApplySupersedeResolution(ctx, regRepo, candDup.ID, types.SupersedeActionMarkPartial, "editor-1", "")
	require.Error(t, err)

	// dismiss on duplicate succeeds and leaves oldDoc3 unchanged.
	res3, err := ApplySupersedeResolution(ctx, regRepo, candDup.ID, types.SupersedeActionDismiss, "editor-1", "")
	require.NoError(t, err)
	assert.Equal(t, types.SupersedeStateDismissed, res3.State)
	var d3 types.Knowledge
	require.NoError(t, db.First(&d3, "id = ?", oldDoc3.ID).Error)
	assert.Equal(t, types.EffectivenessEffective, *d3.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessSourceDefault, *d3.EffectivenessSource)
}

func TestDetectSupersedeCandidates_AgencyRenameSameTitleClauseKeyOverlap(t *testing.T) {
	ctx := context.Background()
	db := newTestRegulationDB(t)
	regRepo := repository.NewRegulationRepository(db)
	kRepo := repository.NewKnowledgeRepository(db)

	d2015 := time.Date(2015, 9, 1, 0, 0, 0, 0, time.UTC)
	d2019 := time.Date(2019, 12, 18, 0, 0, 0, 0, time.UTC)
	oldDoc := &types.Knowledge{
		ID: "doc-2015", TenantID: 1, KnowledgeBaseID: "kb-1",
		Title: "中华人民共和国外资银行管理条例实施细则（2015修订）（中国银监会令2015年第7号）.docx",
		Type:  "file", ParseStatus: "completed", EnableStatus: "enabled",
		EffectiveDate: &d2015, CreatedAt: d2015, UpdatedAt: d2015,
	}
	newDoc := &types.Knowledge{
		ID: "doc-2019", TenantID: 1, KnowledgeBaseID: "kb-1",
		Title: "中华人民共和国外资银行管理条例实施细则（2019修订）（中国银行保险监督管理委员会令2019年第6号）.docx",
		Type:  "file", ParseStatus: "completed", EnableStatus: "enabled",
		EffectiveDate: &d2019, CreatedAt: d2019, UpdatedAt: d2019,
	}
	require.NoError(t, db.Create(oldDoc).Error)
	require.NoError(t, db.Create(newDoc).Error)

	// Simulate an institutional-reform revision where every clause changed
	// agency wording (all content hashes differ) while article keys match.
	require.NoError(t, regRepo.UpsertClauses(ctx, oldDoc.ID, []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: oldDoc.ID, ClauseKey: "a1", Label: "第一条", Breadcrumb: "b1", Ordinal: 0, ContentHash: "old-h1"},
		{TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: oldDoc.ID, ClauseKey: "a2", Label: "第二条", Breadcrumb: "b2", Ordinal: 1, ContentHash: "old-h2"},
		{TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: oldDoc.ID, ClauseKey: "a3", Label: "第三条", Breadcrumb: "b3", Ordinal: 2, ContentHash: "old-h3"},
	}))
	require.NoError(t, regRepo.UpsertClauses(ctx, newDoc.ID, []*types.RegulationClause{
		{TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: newDoc.ID, ClauseKey: "a1", Label: "第一条", Breadcrumb: "b1", Ordinal: 0, ContentHash: "new-h1"},
		{TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: newDoc.ID, ClauseKey: "a2", Label: "第二条", Breadcrumb: "b2", Ordinal: 1, ContentHash: "new-h2"},
		{TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: newDoc.ID, ClauseKey: "a3", Label: "第三条", Breadcrumb: "b3", Ordinal: 2, ContentHash: "new-h3"},
	}))

	cands, err := DetectSupersedeCandidates(ctx, regRepo, kRepo, newDoc)
	require.NoError(t, err)
	require.Len(t, cands, 1)
	assert.Equal(t, types.SupersedeKindNewVersion, cands[0].Kind)
	assert.Equal(t, oldDoc.ID, cands[0].OldKnowledgeID)
	assert.Equal(t, newDoc.ID, cands[0].NewKnowledgeID)
	assert.Equal(t, "2019-12-18", cands[0].NewEffectiveDate)
	assert.Equal(t, "2015-09-01", cands[0].OldEffectiveDate)
	assert.Equal(t, newDoc.ID, cands[0].RecommendedNewKnowledgeID)
}

func TestDetectSupersedeCandidates_ReverseUploadSelfHealsAfterMetadataAndSwappedResolve(t *testing.T) {
	ctx := context.Background()
	db := newTestRegulationDB(t)
	regRepo := repository.NewRegulationRepository(db)
	kRepo := repository.NewKnowledgeRepository(db)

	eff := types.EffectivenessEffective
	defSrc := types.EffectivenessSourceDefault
	// 2024 doc uploaded FIRST, without effective_date yet (simulating pending metadata extraction).
	doc2024 := &types.Knowledge{
		ID: "doc-2024", TenantID: 1, KnowledgeBaseID: "kb-rev",
		Title: "商业银行流动性风险管理办法（2024修订）", DocNumber: "金发〔2024〕10号",
		ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
		EffectivenessStatus: &eff, EffectivenessSource: &defSrc,
		CreatedAt: time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC),
	}
	// 2018 doc uploaded SECOND, metadata finishes FIRST with effective_date=2018-07-01.
	eff2018 := time.Date(2018, 7, 1, 0, 0, 0, 0, time.UTC)
	doc2018 := &types.Knowledge{
		ID: "doc-2018", TenantID: 1, KnowledgeBaseID: "kb-rev",
		Title: "商业银行流动性风险管理办法（2018版）", DocNumber: "银保监会令2018年第3号",
		ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
		EffectiveDate: &eff2018, EffectivenessStatus: &eff, EffectivenessSource: &defSrc,
		CreatedAt: time.Date(2026, 5, 1, 10, 5, 0, 0, time.UTC),
	}
	require.NoError(t, db.Create(doc2024).Error)
	require.NoError(t, db.Create(doc2018).Error)

	// Step 1: 2018 finishes before 2024 has effective_date -> temporary upload-order pair (2018, 2024).
	firstCands, err := DetectSupersedeCandidates(ctx, regRepo, kRepo, doc2018)
	require.NoError(t, err)
	require.Len(t, firstCands, 1)
	candID := firstCands[0].ID
	assert.Equal(t, doc2018.ID, firstCands[0].NewKnowledgeID)
	assert.Equal(t, doc2024.ID, firstCands[0].OldKnowledgeID)
	assert.Empty(t, firstCands[0].RecommendedNewKnowledgeID, "must not recommend when one effective_date is missing")

	// Step 2: 2024 completes metadata extraction with 2024-09-01; supersede detection runs and flips row in-place!
	eff2024 := time.Date(2024, 9, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, regRepo.UpdateKnowledgeRegulationMeta(ctx, doc2024.ID, map[string]any{"effective_date": eff2024}))
	doc2024.EffectiveDate = &eff2024

	// Even when triggered on the OLDER doc (doc2018), symmetric ordering selects doc2024 as newer!
	healed, err := DetectSupersedeCandidates(ctx, regRepo, kRepo, doc2018)
	require.NoError(t, err)
	require.Len(t, healed, 1)
	assert.Equal(t, candID, healed[0].ID, "should flip existing pending candidate in-place")
	assert.Equal(t, doc2024.ID, healed[0].NewKnowledgeID)
	assert.Equal(t, doc2018.ID, healed[0].OldKnowledgeID)
	assert.Equal(t, "2024-09-01", healed[0].NewEffectiveDate)
	assert.Equal(t, "2018-07-01", healed[0].OldEffectiveDate)
	assert.Equal(t, doc2024.ID, healed[0].RecommendedNewKnowledgeID)
	assert.Equal(t, types.SupersedeRecommendationReasonEffectiveDate, healed[0].RecommendationReason)

	pending, err := regRepo.ListSupersedeCandidatesByKB(ctx, "kb-rev", types.SupersedeStatePending)
	require.NoError(t, err)
	require.Len(t, pending, 1, "must never leave duplicate mirrored pending rows")

	// Step 3: Resolve rejects unrelated old_knowledge_id (400).
	_, err = ApplySupersedeResolution(ctx, regRepo, candID, types.SupersedeActionMarkRepealed, "editor-1", "unrelated-doc")
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, 400, appErr.HTTPCode)

	// Step 4: Operator manually swaps and marks doc2024 as partially_amended (overriding orientation).
	resolved, err := ApplySupersedeResolution(ctx, regRepo, candID, types.SupersedeActionMarkPartial, "editor-1", doc2024.ID)
	require.NoError(t, err)
	assert.Equal(t, types.SupersedeStateMarkedPartial, resolved.State)
	assert.Equal(t, doc2018.ID, resolved.NewKnowledgeID)
	assert.Equal(t, doc2024.ID, resolved.OldKnowledgeID)

	var reloaded2024, reloaded2018 types.Knowledge
	require.NoError(t, db.First(&reloaded2024, "id = ?", doc2024.ID).Error)
	require.NoError(t, db.First(&reloaded2018, "id = ?", doc2018.ID).Error)
	assert.Equal(t, types.EffectivenessPartiallyAmended, *reloaded2024.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessSourceManual, *reloaded2024.EffectivenessSource)
	assert.Equal(t, types.EffectivenessEffective, *reloaded2018.EffectivenessStatus)

	// Step 5: Re-running detection afterwards preserves the resolved pair and creates zero new pending rows.
	_, err = DetectSupersedeCandidates(ctx, regRepo, kRepo, doc2024)
	require.NoError(t, err)
	pendingAfter, err := regRepo.ListSupersedeCandidatesByKB(ctx, "kb-rev", types.SupersedeStatePending)
	require.NoError(t, err)
	assert.Empty(t, pendingAfter)
}

func TestDetectSupersedeCandidates_SameDocNumberAutoDedupAndThreshold(t *testing.T) {
	ctx := context.Background()
	db := newTestRegulationDB(t)
	regRepo := repository.NewRegulationRepository(db)
	kRepo := repository.NewKnowledgeRepository(db)

	eff := types.EffectivenessEffective
	defSrc := types.EffectivenessSourceDefault
	dApprove := time.Date(2010, 7, 22, 0, 0, 0, 0, time.UTC)
	dPublish := time.Date(2011, 1, 13, 0, 0, 0, 0, time.UTC)

	// 3 copies of the same doc_number (including trailing 令 variant) with >90% title similarity:
	// copyBest has summary completed + later effective_date (2011-01-13) + larger file.
	copyFailedSummary := &types.Knowledge{
		ID: "copy-weak", TenantID: 1, KnowledgeBaseID: "kb-dedup",
		Title:     "商业银行信用卡业务监督管理办法 （中国银行业监督管理委员会令2011年第2号）.docx",
		DocNumber: "中国银行业监督管理委员会2011年第2号令",
		FileHash:  "h-weak", FileSize: 32000,
		ParseStatus: types.ParseStatusCompleted, SummaryStatus: types.SummaryStatusFailed,
		EnableStatus: "enabled", EffectiveDate: &dApprove,
		EffectivenessStatus: &eff, EffectivenessSource: &defSrc,
		CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	copyBest := &types.Knowledge{
		ID: "copy-best", TenantID: 1, KnowledgeBaseID: "kb-dedup",
		Title:     "商业银行信用卡业务监督管理办法.docx",
		DocNumber: "中国银行业监督管理委员会令2011年第2号",
		FileHash:  "h-best", FileSize: 34000,
		ParseStatus: types.ParseStatusCompleted, SummaryStatus: types.SummaryStatusCompleted,
		EnableStatus: "enabled", EffectiveDate: &dPublish,
		EffectivenessStatus: &eff, EffectivenessSource: &defSrc,
		CreatedAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
	}
	copyMid := &types.Knowledge{
		ID: "copy-mid", TenantID: 1, KnowledgeBaseID: "kb-dedup",
		Title:     "商业银行信用卡业务监督管理办法（中国银监会令〔2011〕2号）.docx",
		DocNumber: "中国银监会令〔2011〕2号",
		FileHash:  "h-mid", FileSize: 31000,
		ParseStatus: types.ParseStatusCompleted, SummaryStatus: types.SummaryStatusCompleted,
		EnableStatus: "enabled", EffectiveDate: &dApprove,
		EffectivenessStatus: &eff, EffectivenessSource: &defSrc,
		CreatedAt: time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC),
	}
	// Same doc_number with 60% <= titleSim <= 90%: classified as duplicate, NOT auto-disabled!
	pairLowA := &types.Knowledge{
		ID: "low-a", TenantID: 1, KnowledgeBaseID: "kb-dedup",
		Title:     "中国银行保险监督管理委员会关于印发商业银行银行账簿利率风险管理指引（修订）的通知.docx",
		DocNumber: "银保监发〔2018〕25号", FileHash: "h-la",
		ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
		EffectivenessStatus: &eff, EffectivenessSource: &defSrc,
	}
	pairLowB := &types.Knowledge{
		ID: "low-b", TenantID: 1, KnowledgeBaseID: "kb-dedup",
		Title:     "商业银行银行账簿利率风险管理指引（2018年5月30日修订）（银保监发〔2018〕25号）.docx",
		DocNumber: "银保监发〔2018〕25号", FileHash: "h-lb",
		ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
		EffectivenessStatus: &eff, EffectivenessSource: &defSrc,
	}
	for _, d := range []*types.Knowledge{copyFailedSummary, copyBest, copyMid, pairLowA, pairLowB} {
		require.NoError(t, db.Create(d).Error)
	}

	var disabledIDs []string
	disabler := func(ctx context.Context, dup, keeper *types.Knowledge) error {
		disabledIDs = append(disabledIDs, dup.ID)
		return kRepo.UpdateKnowledgeColumn(ctx, dup.ID, "enable_status", "disabled")
	}

	// Run on copyBest: should keep copyBest and auto-disable BOTH copyWeak and copyMid!
	cands, err := DetectSupersedeCandidatesWithOptions(ctx, regRepo, kRepo, copyBest, SupersedeDetectOptions{
		DisableDuplicate: disabler,
	})
	require.NoError(t, err)
	require.Len(t, cands, 2)
	assert.ElementsMatch(t, []string{"copy-weak", "copy-mid"}, disabledIDs)
	for _, c := range cands {
		assert.Equal(t, types.SupersedeKindDuplicate, c.Kind)
		assert.Equal(t, types.SupersedeStateDismissed, c.State)
		assert.Equal(t, copyBest.ID, c.NewKnowledgeID)
		require.NotNil(t, c.ResolvedBy)
		assert.Equal(t, SupersedeResolvedByAutoDedup, *c.ResolvedBy)
	}

	// Verify DB state: copyBest remains enabled; weak & mid are disabled; legal effectiveness_status untouched.
	var rBest, rWeak, rMid types.Knowledge
	require.NoError(t, db.First(&rBest, "id = ?", copyBest.ID).Error)
	require.NoError(t, db.First(&rWeak, "id = ?", copyFailedSummary.ID).Error)
	require.NoError(t, db.First(&rMid, "id = ?", copyMid.ID).Error)
	assert.Equal(t, "enabled", rBest.EnableStatus)
	assert.Equal(t, "disabled", rWeak.EnableStatus)
	assert.Equal(t, "disabled", rMid.EnableStatus)
	assert.Equal(t, types.EffectivenessEffective, *rWeak.EffectivenessStatus)

	// Re-running on pairLowA vs pairLowB (same doc_number, titleSim ~0.60 <= 0.90):
	// classified as duplicate, stays PENDING, and does NOT disable either doc.
	disabledIDs = nil
	lowCands, err := DetectSupersedeCandidatesWithOptions(ctx, regRepo, kRepo, pairLowA, SupersedeDetectOptions{
		DisableDuplicate: disabler,
	})
	require.NoError(t, err)
	require.Len(t, lowCands, 1)
	assert.Equal(t, types.SupersedeKindDuplicate, lowCands[0].Kind)
	assert.Equal(t, types.SupersedeStatePending, lowCands[0].State)
	assert.Empty(t, disabledIDs)
}
