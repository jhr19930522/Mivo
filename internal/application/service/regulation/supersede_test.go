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
}

func TestDocNumberStemMatch(t *testing.T) {
	assert.True(t, DocNumberStemMatch("银监发〔2006〕9号", "银监发[2006]第9号"))
	assert.True(t, DocNumberStemMatch("中国银保监会令2019年第6号", "中国银行保险监督管理委员会令〔2019〕第6号"))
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
	res1, err := ApplySupersedeResolution(ctx, regRepo, candRepeal.ID, types.SupersedeActionMarkRepealed, "editor-1")
	require.NoError(t, err)
	assert.Equal(t, types.SupersedeStateMarkedRepealed, res1.State)
	var d1 types.Knowledge
	require.NoError(t, db.First(&d1, "id = ?", oldDoc1.ID).Error)
	assert.Equal(t, types.EffectivenessRepealed, *d1.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessSourceManual, *d1.EffectivenessSource)

	// mark_partial on new_version
	res2, err := ApplySupersedeResolution(ctx, regRepo, candPartial.ID, types.SupersedeActionMarkPartial, "editor-1")
	require.NoError(t, err)
	assert.Equal(t, types.SupersedeStateMarkedPartial, res2.State)
	var d2 types.Knowledge
	require.NoError(t, db.First(&d2, "id = ?", oldDoc2.ID).Error)
	assert.Equal(t, types.EffectivenessPartiallyAmended, *d2.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessSourceManual, *d2.EffectivenessSource)

	// Reject mark_repealed / mark_partial on duplicate!
	_, err = ApplySupersedeResolution(ctx, regRepo, candDup.ID, types.SupersedeActionMarkRepealed, "editor-1")
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, 400, appErr.HTTPCode)

	_, err = ApplySupersedeResolution(ctx, regRepo, candDup.ID, types.SupersedeActionMarkPartial, "editor-1")
	require.Error(t, err)

	// dismiss on duplicate succeeds and leaves oldDoc3 unchanged.
	res3, err := ApplySupersedeResolution(ctx, regRepo, candDup.ID, types.SupersedeActionDismiss, "editor-1")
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
}
