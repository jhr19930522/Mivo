package repository

import (
	"context"
	"encoding/json"
	"sort"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dateUTC(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func datePtrUTC(year int, month time.Month, day int) *time.Time {
	d := dateUTC(year, month, day)
	return &d
}

func methodPtr(m types.MappingMethod) *types.MappingMethod {
	return &m
}

func satPtr(s types.BasisSatisfaction) *types.BasisSatisfaction {
	return &s
}

func TestReportingBasisKnowledgeBaseConfigAndIsolation(t *testing.T) {
	var nilKB *types.KnowledgeBase
	assert.False(t, nilKB.HasReportingBasis())
	assert.False(t, nilKB.IsStandardBasisSpace())
	assert.False(t, nilKB.IsBankBasisSpace())
	assert.Equal(t, types.ReportingBasisRole(""), nilKB.ReportingBasisRole())

	docKB := &types.KnowledgeBase{
		ID:                   uuid.NewString(),
		Name:                 "B-001 银行口径库",
		Type:                 types.KnowledgeBaseTypeDocument,
		ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
	}
	docKB.EnsureDefaults()
	assert.True(t, docKB.HasReportingBasis())
	assert.True(t, docKB.IsBankBasisSpace())
	assert.False(t, docKB.IsStandardBasisSpace())

	// ADR-0009: KnowledgeBase JSON must never contain source bank fields.
	raw, err := json.Marshal(docKB)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"reporting_basis_config":{"role":"bank"}`)
	assert.NotContains(t, string(raw), "source_bank")
	assert.NotContains(t, string(raw), "real_name")

	for _, nonDocType := range []string{types.KnowledgeBaseTypeFAQ, types.KnowledgeBaseTypeWiki} {
		kb := &types.KnowledgeBase{
			Type:                 nonDocType,
			ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleStandard},
		}
		kb.EnsureDefaults()
		assert.Nil(t, kb.ReportingBasisConfig, "non-document KB %s must clear ReportingBasisConfig", nonDocType)
		assert.False(t, kb.HasReportingBasis())
	}
}

func TestReportingBasisStandardTreeAndCorrespondences(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewReportingBasisRepository(db)
	ctx := context.Background()

	stdKB := uuid.NewString()
	verEAST := &types.ReportingSystemVersion{
		TenantID:           1,
		KnowledgeBaseID:    stdKB,
		SystemCode:         types.SystemCodeEAST,
		VersionLabel:       "EAST5.0",
		EffectiveFrom:      datePtrUTC(2022, 1, 1),
		SourceKnowledgeIDs: types.StringSliceJSON{"doc-east-1"},
	}
	require.NoError(t, repo.UpsertSystemVersion(ctx, verEAST))
	require.NotEmpty(t, verEAST.ID)

	// Upserting by natural key preserves ID and updates fields.
	verEASTUpdate := &types.ReportingSystemVersion{
		TenantID:           1,
		KnowledgeBaseID:    stdKB,
		SystemCode:         types.SystemCodeEAST,
		VersionLabel:       "EAST5.0",
		EffectiveFrom:      datePtrUTC(2022, 5, 1),
		SourceKnowledgeIDs: types.StringSliceJSON{"doc-east-1", "doc-east-2"},
	}
	require.NoError(t, repo.UpsertSystemVersion(ctx, verEASTUpdate))
	assert.Equal(t, verEAST.ID, verEASTUpdate.ID)

	verOT := &types.ReportingSystemVersion{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		SystemCode:      types.SystemCodeOneTable,
		VersionLabel:    "一表通2.2",
		EffectiveFrom:   datePtrUTC(2024, 1, 1),
	}
	require.NoError(t, repo.UpsertSystemVersion(ctx, verOT))

	tblEAST := &types.ReportingTable{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		SystemVersionID: verEAST.ID,
		Code:            "DGXDFHZ",
		Name:            "对公信贷分户账",
		Frequency:       "月",
		LoadType:        "全量",
		Seq:             1,
	}
	require.NoError(t, repo.UpsertTable(ctx, tblEAST))
	assert.NotEmpty(t, tblEAST.Pinyin)
	assert.NotEmpty(t, tblEAST.PinyinInitials)

	tblOT := &types.ReportingTable{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		SystemVersionID: verOT.ID,
		Code:            "YBT_DGXD",
		Name:            "对公信贷业务明细",
		Seq:             1,
	}
	require.NoError(t, repo.UpsertTable(ctx, tblOT))

	itemE1 := &types.ReportingItem{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		Code:            "MXKMBH",
		Name:            "明细科目编号",
		DataFormat:      "C..60",
		Seq:             1,
	}
	itemE2 := &types.ReportingItem{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		Code:            "DKYE",
		Name:            "贷款余额",
		DataFormat:      "N(20,2)",
		Seq:             2,
	}
	require.NoError(t, repo.UpsertItems(ctx, tblEAST.ID, []*types.ReportingItem{itemE1, itemE2}))

	itemO1 := &types.ReportingItem{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		Code:            "KJMXKMBH",
		Name:            "会计明细科目编号",
		Seq:             1,
	}
	require.NoError(t, repo.UpsertItems(ctx, tblOT.ID, []*types.ReportingItem{itemO1}))

	// ListSystemTree
	tree, err := repo.ListSystemTree(ctx, []string{stdKB})
	require.NoError(t, err)
	require.Len(t, tree, 2)
	assert.Equal(t, types.SystemCodeEAST, tree[0].Version.SystemCode)
	require.Len(t, tree[0].Tables, 1)
	assert.Equal(t, "对公信贷分户账", tree[0].Tables[0].Name)
	assert.Equal(t, types.SystemCodeOneTable, tree[1].Version.SystemCode)

	// ListSystemVersions filtered by systemCode
	eastOnly, err := repo.ListSystemVersions(ctx, []string{stdKB}, types.SystemCodeEAST)
	require.NoError(t, err)
	require.Len(t, eastOnly, 1)
	assert.Equal(t, verEAST.ID, eastOnly[0].ID)

	// GetTableByNameOrCode (exact code, exact name, substring)
	gotByCode, err := repo.GetTableByNameOrCode(ctx, []string{stdKB}, types.SystemCodeEAST, "dgxdfhz")
	require.NoError(t, err)
	assert.Equal(t, tblEAST.ID, gotByCode.ID)

	gotByName, err := repo.GetTableByNameOrCode(ctx, []string{stdKB}, "", "对公信贷分户账")
	require.NoError(t, err)
	assert.Equal(t, tblEAST.ID, gotByName.ID)

	gotBySubstr, err := repo.GetTableByNameOrCode(ctx, []string{stdKB}, types.SystemCodeOneTable, "业务明细")
	require.NoError(t, err)
	assert.Equal(t, tblOT.ID, gotBySubstr.ID)

	// GetTableWithItems
	withItems, err := repo.GetTableWithItems(ctx, tblEAST.ID)
	require.NoError(t, err)
	require.NotNil(t, withItems.Version)
	assert.Equal(t, "EAST5.0", withItems.Version.VersionLabel)
	require.Len(t, withItems.Items, 2)
	assert.Equal(t, "MXKMBH", withItems.Items[0].Code)
	assert.Equal(t, "DKYE", withItems.Items[1].Code)

	// Correspondences bound to versions on both sides
	corr := &types.ReportingItemCorrespondence{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		FromItemID:      itemO1.ID,
		ToItemID:        itemE1.ID,
		FromVersionID:   verOT.ID,
		ToVersionID:     verEAST.ID,
		Relation:        types.CorrespondenceDiffers,
		DiffNote:        "一表通需包含表外垫款科目",
		SourceNote:      "监管对照表v2.2",
	}
	require.NoError(t, repo.UpsertCorrespondences(ctx, []*types.ReportingItemCorrespondence{corr}))

	// Lookup works from either direction (from_item_id or to_item_id)
	foundFromTo, err := repo.ListCorrespondencesForItems(ctx, []string{itemE1.ID})
	require.NoError(t, err)
	require.Len(t, foundFromTo, 1)
	assert.Equal(t, types.CorrespondenceDiffers, foundFromTo[0].Relation)
	assert.Equal(t, verOT.ID, foundFromTo[0].FromVersionID)
	assert.Equal(t, verEAST.ID, foundFromTo[0].ToVersionID)
}

func TestReportingBasisResolveBankBasisAtBoundaries(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewReportingBasisRepository(db)
	ctx := context.Background()

	bankKB := uuid.NewString()
	tableID := uuid.NewString()

	// No published versions yet -> ErrBankBasisNotFound
	_, err := repo.ResolveBankBasisAt(ctx, bankKB, tableID, datePtrUTC(2024, 6, 30))
	assert.ErrorIs(t, err, ErrBankBasisNotFound)

	// Publish v1 effective from 2024-01-01
	d1, err := repo.CreateDraftFrom(ctx, 1, bankKB, tableID, "", "alice")
	require.NoError(t, err)
	v1, err := repo.Publish(ctx, d1.ID, dateUTC(2024, 1, 1), "v1 初版", "editor1")
	require.NoError(t, err)

	// Publish v2 effective from 2025-01-01 -> auto-closes v1 to 2024-12-31
	d2, err := repo.CreateDraftFrom(ctx, 1, bankKB, tableID, v1.ID, "alice")
	require.NoError(t, err)
	v2, err := repo.Publish(ctx, d2.ID, dateUTC(2025, 1, 1), "v2 调整", "editor1")
	require.NoError(t, err)

	// Also add an unpublished v3 draft — ResolveBankBasisAt must ignore drafts.
	_, err = repo.CreateDraftFrom(ctx, 1, bankKB, tableID, v2.ID, "bob")
	require.NoError(t, err)

	cases := []struct {
		name      string
		period    *time.Time
		wantID    string
		wantError error
	}{
		{name: "before first effective_from", period: datePtrUTC(2023, 12, 31), wantError: ErrBankBasisNotFound},
		{name: "exact start of v1", period: datePtrUTC(2024, 1, 1), wantID: v1.ID},
		{name: "middle of v1", period: datePtrUTC(2024, 6, 30), wantID: v1.ID},
		{name: "exact end of v1", period: datePtrUTC(2024, 12, 31), wantID: v1.ID},
		{name: "exact start of v2", period: datePtrUTC(2025, 1, 1), wantID: v2.ID},
		{name: "after open-ended v2", period: datePtrUTC(2030, 3, 31), wantID: v2.ID},
		{name: "nil period selects currently effective v2", period: nil, wantID: v2.ID},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, resolveErr := repo.ResolveBankBasisAt(ctx, bankKB, tableID, tc.period)
			if tc.wantError != nil {
				assert.ErrorIs(t, resolveErr, tc.wantError)
				return
			}
			require.NoError(t, resolveErr)
			assert.Equal(t, tc.wantID, got.ID)
		})
	}

	// Verify nil period prefers currently effective over a future-scheduled version,
	// and falls back to latest published when all versions are historical.
	t.Run("nil period with future scheduled version picks currently effective", func(t *testing.T) {
		tbl2 := uuid.NewString()
		today := normalizeDateUTC(time.Now().UTC())
		curEnd := today.AddDate(0, 1, 0)
		futStart := curEnd.AddDate(0, 0, 1)

		cur := &types.BankBasis{
			TenantID:         1,
			KnowledgeBaseID:  bankKB,
			ReportingTableID: tbl2,
			VersionNo:        1,
			Status:           types.BasisStatusPublished,
			EffectiveFrom:    datePtrUTC(2024, 1, 1),
			EffectiveTo:      &curEnd,
		}
		require.NoError(t, db.Create(cur).Error)
		fut := &types.BankBasis{
			TenantID:         1,
			KnowledgeBaseID:  bankKB,
			ReportingTableID: tbl2,
			VersionNo:        2,
			Status:           types.BasisStatusPublished,
			EffectiveFrom:    &futStart,
		}
		require.NoError(t, db.Create(fut).Error)

		got, err := repo.ResolveBankBasisAt(ctx, bankKB, tbl2, nil)
		require.NoError(t, err)
		assert.Equal(t, cur.ID, got.ID)
	})

	t.Run("nil period with only historical versions falls back to latest published", func(t *testing.T) {
		tbl3 := uuid.NewString()
		old1 := &types.BankBasis{
			TenantID:         1,
			KnowledgeBaseID:  bankKB,
			ReportingTableID: tbl3,
			VersionNo:        1,
			Status:           types.BasisStatusPublished,
			EffectiveFrom:    datePtrUTC(2020, 1, 1),
			EffectiveTo:      datePtrUTC(2020, 12, 31),
		}
		old2 := &types.BankBasis{
			TenantID:         1,
			KnowledgeBaseID:  bankKB,
			ReportingTableID: tbl3,
			VersionNo:        2,
			Status:           types.BasisStatusPublished,
			EffectiveFrom:    datePtrUTC(2021, 1, 1),
			EffectiveTo:      datePtrUTC(2021, 12, 31),
		}
		require.NoError(t, db.Create(old1).Error)
		require.NoError(t, db.Create(old2).Error)

		got, err := repo.ResolveBankBasisAt(ctx, bankKB, tbl3, nil)
		require.NoError(t, err)
		assert.Equal(t, old2.ID, got.ID)
	})
}

func TestReportingBasisPublishAutoCloseAndOverlapRejection(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewReportingBasisRepository(db)
	ctx := context.Background()

	bankKB := uuid.NewString()
	tableID := uuid.NewString()

	// Publish v1: [2024-01-01, open]
	d1, err := repo.CreateDraftFrom(ctx, 1, bankKB, tableID, "", "alice")
	require.NoError(t, err)
	v1, err := repo.Publish(ctx, d1.ID, dateUTC(2024, 1, 1), "初始发布", "editor-a")
	require.NoError(t, err)
	assert.Equal(t, types.BasisStatusPublished, v1.Status)
	require.NotNil(t, v1.PublishedBy)
	assert.Equal(t, "editor-a", *v1.PublishedBy)
	require.NotNil(t, v1.PublishedAt)
	assert.Nil(t, v1.EffectiveTo)

	// Re-publishing an already published version must fail with ErrBasisNotDraft.
	_, err = repo.Publish(ctx, v1.ID, dateUTC(2024, 2, 1), "again", "editor-a")
	assert.ErrorIs(t, err, ErrBasisNotDraft)

	// Draft v2: attempting to publish on the exact same start date (2024-01-01) or earlier (2023-06-01) must fail with ErrBasisPeriodOverlap.
	d2, err := repo.CreateDraftFrom(ctx, 1, bankKB, tableID, v1.ID, "alice")
	require.NoError(t, err)
	_, err = repo.Publish(ctx, d2.ID, dateUTC(2024, 1, 1), "same day", "editor-a")
	assert.ErrorIs(t, err, ErrBasisPeriodOverlap)
	_, err = repo.Publish(ctx, d2.ID, dateUTC(2023, 6, 1), "earlier day", "editor-a")
	assert.ErrorIs(t, err, ErrBasisPeriodOverlap)

	// Publish v2 at 2025-01-01 -> auto-closes v1.EffectiveTo to 2024-12-31.
	v2, err := repo.Publish(ctx, d2.ID, dateUTC(2025, 1, 1), "2025口径变更", "editor-b")
	require.NoError(t, err)
	assert.Equal(t, 2, v2.VersionNo)
	assert.Nil(t, v2.EffectiveTo)

	reloadedV1, err := repo.GetBankBasis(ctx, v1.ID)
	require.NoError(t, err)
	require.NotNil(t, reloadedV1.EffectiveTo)
	assert.Equal(t, dateUTC(2024, 12, 31), normalizeDateUTC(*reloadedV1.EffectiveTo))

	// Draft v3: overlapping closed v1 (2024-06-01 or 2024-12-31) must be rejected and leave v2 untouched.
	d3, err := repo.CreateDraftFrom(ctx, 1, bankKB, tableID, v2.ID, "alice")
	require.NoError(t, err)
	_, err = repo.Publish(ctx, d3.ID, dateUTC(2024, 6, 1), "overlap middle v1", "editor-b")
	assert.ErrorIs(t, err, ErrBasisPeriodOverlap)
	_, err = repo.Publish(ctx, d3.ID, dateUTC(2024, 12, 31), "overlap boundary v1", "editor-b")
	assert.ErrorIs(t, err, ErrBasisPeriodOverlap)

	reloadedV2, err := repo.GetBankBasis(ctx, v2.ID)
	require.NoError(t, err)
	assert.Nil(t, reloadedV2.EffectiveTo, "failed publish tx must not auto-close v2")
	reloadedD3, err := repo.GetBankBasis(ctx, d3.ID)
	require.NoError(t, err)
	assert.Equal(t, types.BasisStatusDraft, reloadedD3.Status)

	// Publishing v3 at 2026-01-01 succeeds and auto-closes v2 to 2025-12-31.
	v3, err := repo.Publish(ctx, d3.ID, dateUTC(2026, 1, 1), "2026口径变更", "editor-c")
	require.NoError(t, err)
	assert.Equal(t, 3, v3.VersionNo)

	reloadedV2, err = repo.GetBankBasis(ctx, v2.ID)
	require.NoError(t, err)
	require.NotNil(t, reloadedV2.EffectiveTo)
	assert.Equal(t, dateUTC(2025, 12, 31), normalizeDateUTC(*reloadedV2.EffectiveTo))
}

func TestReportingBasisDraftExclusivityImmutabilityAndDeepCopy(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewReportingBasisRepository(db)
	ctx := context.Background()

	bankKB := uuid.NewString()
	tableID := uuid.NewString()
	item1ID := uuid.NewString()
	item2ID := uuid.NewString()

	// Create blank v1 draft
	d1, err := repo.CreateDraftFrom(ctx, 1, bankKB, tableID, "", "alice")
	require.NoError(t, err)
	assert.Equal(t, 1, d1.VersionNo)
	assert.Equal(t, types.BasisStatusDraft, d1.Status)

	// Second concurrent draft for the same (kb, table) must fail with ErrBasisDraftAlreadyExists.
	_, err = repo.CreateDraftFrom(ctx, 1, bankKB, tableID, "", "bob")
	assert.ErrorIs(t, err, ErrBasisDraftAlreadyExists)

	// Add 2 segments and 2 mappings on draft v1.
	seg1 := &types.BasisSegment{
		BankBasisID:   d1.ID,
		Seq:           1,
		Name:          "普通对公贷款",
		SourceSystems: "核心信贷系统",
		TechMainTable: "ods_corp_loan",
	}
	seg2 := &types.BasisSegment{
		BankBasisID:   d1.ID,
		Seq:           2,
		Name:          "票据贴现",
		SourceSystems: "票据系统",
		TechMainTable: "ods_bill_discount",
	}
	require.NoError(t, repo.UpsertSegment(ctx, seg1))
	require.NoError(t, repo.UpsertSegment(ctx, seg2))

	map1 := &types.ItemMapping{
		SegmentID:       seg1.ID,
		ReportingItemID: item1ID,
		SourceSystem:    "核心系统",
		Screen:          "贷款分户查询",
		ScreenField:     "科目号",
		MappingMethod:   methodPtr(types.MappingMethodDirect),
		Expression:      "t.subject_code",
		SourceFields: types.SourceFieldRefList{
			{Table: "ods_corp_loan", Field: "subject_code", Label: "科目号"},
		},
		Satisfaction: satPtr(types.BasisSatisfactionFull),
	}
	map2 := &types.ItemMapping{
		SegmentID:       seg2.ID,
		ReportingItemID: item2ID,
		SourceSystem:    "票据系统",
		MappingMethod:   nil, // NULL must satisfy SQL CHECK constraint
		Satisfaction:    satPtr(types.BasisSatisfactionPartial),
		OpenQuestion:    "需确认贴现利息科目拆分",
	}
	require.NoError(t, repo.UpsertMapping(ctx, map1))
	require.NoError(t, repo.UpsertMapping(ctx, map2))

	// Check statuses while draft exists before any publish.
	statuses, err := repo.ListBankBasisStatusesByKB(ctx, bankKB)
	require.NoError(t, err)
	require.Contains(t, statuses, tableID)
	assert.True(t, statuses[tableID].HasDraft)
	assert.Equal(t, d1.ID, statuses[tableID].DraftID)
	assert.Nil(t, statuses[tableID].LatestPublished)

	// Publish v1.
	v1, err := repo.Publish(ctx, d1.ID, dateUTC(2025, 1, 1), "v1", "editor")
	require.NoError(t, err)

	// Any mutation against published v1 must be rejected with ErrBasisNotDraft.
	err = repo.UpsertSegment(ctx, &types.BasisSegment{
		ID:          seg1.ID,
		BankBasisID: v1.ID,
		Name:        "尝试篡改已发布段",
	})
	assert.ErrorIs(t, err, ErrBasisNotDraft)

	err = repo.DeleteSegment(ctx, v1.ID, seg1.ID)
	assert.ErrorIs(t, err, ErrBasisNotDraft)

	err = repo.UpsertMapping(ctx, &types.ItemMapping{
		SegmentID:       seg1.ID,
		ReportingItemID: item1ID,
		Expression:      "tampered",
	})
	assert.ErrorIs(t, err, ErrBasisNotDraft)

	// Deep-copy v1 into v2 draft.
	d2, err := repo.CreateDraftFrom(ctx, 1, bankKB, tableID, v1.ID, "bob")
	require.NoError(t, err)
	assert.Equal(t, 2, d2.VersionNo)
	assert.Equal(t, types.BasisStatusDraft, d2.Status)

	matV1, err := repo.GetBankBasisMatrix(ctx, v1.ID)
	require.NoError(t, err)
	matD2, err := repo.GetBankBasisMatrix(ctx, d2.ID)
	require.NoError(t, err)

	require.Len(t, matD2.Segments, 2)
	require.Len(t, matD2.Mappings, 2)
	assert.NotEqual(t, matV1.Segments[0].ID, matD2.Segments[0].ID, "deep-copied segment must have new ID")
	assert.Equal(t, matV1.Segments[0].Name, matD2.Segments[0].Name)
	assert.Equal(t, matV1.Segments[1].Name, matD2.Segments[1].Name)

	// Map cloned segment IDs -> verify cloned mappings copied SourceFields & pointers accurately.
	segIDSetD2 := map[string]bool{matD2.Segments[0].ID: true, matD2.Segments[1].ID: true}
	var clonedMap1 *types.ItemMapping
	for _, m := range matD2.Mappings {
		assert.True(t, segIDSetD2[m.SegmentID])
		assert.NotEqual(t, map1.ID, m.ID)
		if m.ReportingItemID == item1ID {
			clonedMap1 = m
		}
	}
	require.NotNil(t, clonedMap1)
	require.NotNil(t, clonedMap1.MappingMethod)
	assert.Equal(t, types.MappingMethodDirect, *clonedMap1.MappingMethod)
	require.Len(t, clonedMap1.SourceFields, 1)
	assert.Equal(t, "subject_code", clonedMap1.SourceFields[0].Field)

	// Editing and deleting on d2 draft must not disturb published v1.
	clonedMap1.Expression = "t.subject_code_v2"
	require.NoError(t, repo.UpsertMapping(ctx, clonedMap1))
	require.NoError(t, repo.DeleteSegment(ctx, d2.ID, matD2.Segments[1].ID))

	matD2After, err := repo.GetBankBasisMatrix(ctx, d2.ID)
	require.NoError(t, err)
	assert.Len(t, matD2After.Segments, 1)
	assert.Len(t, matD2After.Mappings, 1)
	assert.Equal(t, "t.subject_code_v2", matD2After.Mappings[0].Expression)

	matV1After, err := repo.GetBankBasisMatrix(ctx, v1.ID)
	require.NoError(t, err)
	assert.Len(t, matV1After.Segments, 2)
	assert.Len(t, matV1After.Mappings, 2)

	// ListBankBasisStatusesByKB now sees both LatestPublished (v1) and HasDraft (v2).
	statuses, err = repo.ListBankBasisStatusesByKB(ctx, bankKB)
	require.NoError(t, err)
	require.NotNil(t, statuses[tableID].LatestPublished)
	assert.Equal(t, v1.ID, statuses[tableID].LatestPublished.ID)
	assert.Equal(t, 1, statuses[tableID].PublishedCount)
	assert.True(t, statuses[tableID].HasDraft)
	assert.Equal(t, 2, statuses[tableID].DraftVersionNo)

	// ListBankBasisVersions ordered descending by version_no.
	allVersions, err := repo.ListBankBasisVersions(ctx, bankKB, tableID)
	require.NoError(t, err)
	require.Len(t, allVersions, 2)
	assert.Equal(t, 2, allVersions[0].VersionNo)
	assert.Equal(t, 1, allVersions[1].VersionNo)
}

func TestReportingBasisSearchItemsAndSegments(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewReportingBasisRepository(db)
	ctx := context.Background()

	stdKB := uuid.NewString()
	bankKB := uuid.NewString()
	otherKB := uuid.NewString()

	verEAST := &types.ReportingSystemVersion{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		SystemCode:      types.SystemCodeEAST,
		VersionLabel:    "EAST5.0",
	}
	require.NoError(t, repo.UpsertSystemVersion(ctx, verEAST))

	verOT := &types.ReportingSystemVersion{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		SystemCode:      types.SystemCodeOneTable,
		VersionLabel:    "一表通2.2",
	}
	require.NoError(t, repo.UpsertSystemVersion(ctx, verOT))

	tblEAST := &types.ReportingTable{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		SystemVersionID: verEAST.ID,
		Code:            "DGXDFHZ",
		Name:            "对公信贷分户账",
		Seq:             1,
	}
	require.NoError(t, repo.UpsertTable(ctx, tblEAST))

	tblOT := &types.ReportingTable{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		SystemVersionID: verOT.ID,
		Code:            "YBT01",
		Name:            "客户基本信息",
		Seq:             1,
	}
	require.NoError(t, repo.UpsertTable(ctx, tblOT))

	itemsEAST := []*types.ReportingItem{
		{TenantID: 1, KnowledgeBaseID: stdKB, Code: "MXKMBH", Name: "明细科目编号", Seq: 1},
		{TenantID: 1, KnowledgeBaseID: stdKB, Code: "MXKMMC", Name: "明细科目名称", Seq: 2},
		{TenantID: 1, KnowledgeBaseID: stdKB, Code: "DKYE", Name: "贷款余额", Seq: 3},
	}
	require.NoError(t, repo.UpsertItems(ctx, tblEAST.ID, itemsEAST))

	itemsOT := []*types.ReportingItem{
		{TenantID: 1, KnowledgeBaseID: stdKB, Code: "KHBH", Name: "客户编号", Seq: 1},
	}
	require.NoError(t, repo.UpsertItems(ctx, tblOT.ID, itemsOT))

	// Create BankBasis in bankKB referencing tblEAST with a "票据贴现" segment.
	draft, err := repo.CreateDraftFrom(ctx, 1, bankKB, tblEAST.ID, "", "alice")
	require.NoError(t, err)
	seg := &types.BasisSegment{
		BankBasisID:     draft.ID,
		Seq:             1,
		Name:            "票据贴现",
		SourceSystems:   "票据业务系统",
		CollectionScope: "银行承兑汇票贴现",
	}
	require.NoError(t, repo.UpsertSegment(ctx, seg))
	_, err = repo.Publish(ctx, draft.ID, dateUTC(2025, 1, 1), "v1", "editor")
	require.NoError(t, err)

	// 1. Chinese exact match ranks first
	hits, err := repo.SearchItems(ctx, []string{stdKB}, "", "明细科目编号", 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "MXKMBH", hits[0].ItemCode)
	assert.Equal(t, types.SystemCodeEAST, hits[0].SystemCode)

	// 2. Code match (case-insensitive)
	hits, err = repo.SearchItems(ctx, []string{stdKB}, "", "dkye", 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "贷款余额", hits[0].ItemName)

	// 3. Full pinyin match
	hits, err = repo.SearchItems(ctx, []string{stdKB}, "", "mingxikemubianhao", 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "明细科目编号", hits[0].ItemName)

	// 4. Pinyin initials match
	hits, err = repo.SearchItems(ctx, []string{stdKB}, "", "mxkmbh", 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "明细科目编号", hits[0].ItemName)

	// 5. System code filter
	hits, err = repo.SearchItems(ctx, []string{stdKB}, types.SystemCodeOneTable, "编号", 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "客户编号", hits[0].ItemName)

	// 6. Bank KB search matching segment name + item name returns MatchedSegmentNames
	hits, err = repo.SearchItems(ctx, []string{bankKB}, "", "票据贴现 明细科目编号", 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "明细科目编号", hits[0].ItemName)
	assert.Equal(t, []string{"票据贴现"}, hits[0].MatchedSegmentNames)

	// 7. Unauthorized KB returns zero hits
	hits, err = repo.SearchItems(ctx, []string{otherKB}, "", "明细科目", 10)
	require.NoError(t, err)
	assert.Empty(t, hits)

	// 8. SearchSegments matches segment name & source systems
	segHits, err := repo.SearchSegments(ctx, []string{bankKB}, "票据贴现", 10)
	require.NoError(t, err)
	require.Len(t, segHits, 1)
	assert.Equal(t, "票据贴现", segHits[0].SegmentName)
	assert.Equal(t, "对公信贷分户账", segHits[0].TableName)
	assert.Equal(t, types.BasisStatusPublished, segHits[0].BankBasisStatus)

	segHitsBySys, err := repo.SearchSegments(ctx, []string{bankKB}, "承兑汇票", 10)
	require.NoError(t, err)
	require.Len(t, segHitsBySys, 1)
	assert.Equal(t, seg.ID, segHitsBySys[0].SegmentID)
}

func TestReportingBasisSourceBankCRUDAndListAllBankNames(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewReportingBasisRepository(db)
	ctx := context.Background()

	kb1 := uuid.NewString()
	kb2 := uuid.NewString()
	kbOtherTenant := uuid.NewString()

	_, err := repo.GetSourceBank(ctx, kb1)
	assert.ErrorIs(t, err, ErrSpaceSourceBankNotFound)

	require.NoError(t, repo.UpsertSourceBank(ctx, &types.SpaceSourceBank{
		KnowledgeBaseID: kb1,
		TenantID:        1,
		RealName:        "示例银行",
		Aliases:         types.StringSliceJSON{"示例商行", "示例易贷", "示例商行"},
	}))

	got1, err := repo.GetSourceBank(ctx, kb1)
	require.NoError(t, err)
	assert.Equal(t, "示例银行", got1.RealName)
	assert.Equal(t, types.StringSliceJSON{"示例商行", "示例易贷"}, got1.Aliases)

	// Update existing source bank
	require.NoError(t, repo.UpsertSourceBank(ctx, &types.SpaceSourceBank{
		KnowledgeBaseID: kb1,
		TenantID:        1,
		RealName:        "示例商业银行",
		Aliases:         types.StringSliceJSON{"示例银行", "示例易贷"},
	}))

	require.NoError(t, repo.UpsertSourceBank(ctx, &types.SpaceSourceBank{
		KnowledgeBaseID: kb2,
		TenantID:        1,
		RealName:        "示范农商行",
		Aliases:         types.StringSliceJSON{"示范银行", "示例易贷"},
	}))

	// Different tenant must be isolated
	require.NoError(t, repo.UpsertSourceBank(ctx, &types.SpaceSourceBank{
		KnowledgeBaseID: kbOtherTenant,
		TenantID:        2,
		RealName:        "测试他租户银行",
		Aliases:         types.StringSliceJSON{"他租户行"},
	}))

	namesT1, err := repo.ListAllBankNames(ctx, 1)
	require.NoError(t, err)
	assert.True(t, sort.StringsAreSorted(namesT1))
	assert.ElementsMatch(t, []string{"示例商业银行", "示例易贷", "示例银行", "示范农商行", "示范银行"}, namesT1)

	namesT2, err := repo.ListAllBankNames(ctx, 2)
	require.NoError(t, err)
	assert.Equal(t, []string{"他租户行", "测试他租户银行"}, namesT2)
}

func TestReportingBasisTypesJSONHelpersAndEdgeCases(t *testing.T) {
	// ReportingBasisConfig Value/Scan
	cfgVal, err := types.ReportingBasisConfig{Role: types.BasisRoleStandard}.Value()
	require.NoError(t, err)
	assert.Equal(t, `{"role":"standard"}`, cfgVal)

	var scannedCfg types.ReportingBasisConfig
	require.NoError(t, scannedCfg.Scan(cfgVal))
	assert.True(t, scannedCfg.IsEnabled())
	assert.True(t, scannedCfg.IsStandard())
	assert.False(t, scannedCfg.IsBank())
	require.NoError(t, scannedCfg.Scan(nil))
	assert.False(t, scannedCfg.IsEnabled())
	require.NoError(t, scannedCfg.Scan("null"))
	assert.False(t, scannedCfg.IsEnabled())
	assert.Error(t, scannedCfg.Scan(123))

	// BasisSourceAnchor Value/Scan
	anchor := types.BasisSourceAnchor{KnowledgeID: "doc-1", Sheet: "目录", Row: 4, ClauseID: "c1", ClauseKey: "a1"}
	aVal, err := anchor.Value()
	require.NoError(t, err)
	var scannedAnchor types.BasisSourceAnchor
	require.NoError(t, scannedAnchor.Scan(aVal))
	assert.Equal(t, anchor, scannedAnchor)
	require.NoError(t, scannedAnchor.Scan(nil))
	assert.Equal(t, types.BasisSourceAnchor{}, scannedAnchor)
	assert.Error(t, scannedAnchor.Scan(42))

	// SourceFieldRefList non-null MarshalJSON & Value/Scan
	var nilRefs types.SourceFieldRefList
	rawNil, err := json.Marshal(nilRefs)
	require.NoError(t, err)
	assert.Equal(t, "[]", string(rawNil))
	vNil, err := nilRefs.Value()
	require.NoError(t, err)
	assert.Equal(t, "[]", vNil)

	refs := types.SourceFieldRefList{{Table: "ods_loan", Field: "amt", Label: "余额"}}
	vRefs, err := refs.Value()
	require.NoError(t, err)
	var scannedRefs types.SourceFieldRefList
	require.NoError(t, scannedRefs.Scan(vRefs))
	assert.Equal(t, refs, scannedRefs)
	require.NoError(t, scannedRefs.Scan("null"))
	assert.NotNil(t, scannedRefs)
	assert.Empty(t, scannedRefs)
	assert.Error(t, scannedRefs.Scan(true))

	// Enum validators
	for _, sc := range types.AllReportingSystemCodes {
		assert.True(t, sc.IsValid())
		assert.NotEmpty(t, sc.DisplayName())
	}
	assert.False(t, types.ReportingSystemCode("unknown").IsValid())
	assert.True(t, types.BasisRoleStandard.IsValid())
	assert.True(t, types.BasisRoleBank.IsValid())
	assert.False(t, types.ReportingBasisRole("other").IsValid())
	assert.True(t, types.BasisStatusDraft.IsValid())
	assert.True(t, types.BasisStatusPublished.IsValid())
	assert.False(t, types.BankBasisStatus("archived").IsValid())

	// Repository edge cases: gap between closed periods, soft-deleted draft version_no bump,
	// bankKB-scoped GetTableByNameOrCode, UpsertMapping empty-pointer normalization & invalid enum rejection.
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewReportingBasisRepository(db)
	ctx := context.Background()

	stdKB := uuid.NewString()
	bankKB := uuid.NewString()
	ver := &types.ReportingSystemVersion{
		TenantID: 1, KnowledgeBaseID: stdKB, SystemCode: types.SystemCodeEAST, VersionLabel: "EAST5.0",
	}
	require.NoError(t, repo.UpsertSystemVersion(ctx, ver))
	tbl := &types.ReportingTable{
		TenantID: 1, KnowledgeBaseID: stdKB, SystemVersionID: ver.ID, Code: "DGXD", Name: "对公信贷分户账",
	}
	require.NoError(t, repo.UpsertTable(ctx, tbl))

	// Closed gap test: [2024-01-01..2024-06-30] and [2024-08-01..2024-12-31]
	p1 := &types.BankBasis{
		TenantID: 1, KnowledgeBaseID: bankKB, ReportingTableID: tbl.ID,
		VersionNo: 1, Status: types.BasisStatusPublished,
		EffectiveFrom: datePtrUTC(2024, 1, 1), EffectiveTo: datePtrUTC(2024, 6, 30),
	}
	p2 := &types.BankBasis{
		TenantID: 1, KnowledgeBaseID: bankKB, ReportingTableID: tbl.ID,
		VersionNo: 2, Status: types.BasisStatusPublished,
		EffectiveFrom: datePtrUTC(2024, 8, 1), EffectiveTo: datePtrUTC(2024, 12, 31),
	}
	require.NoError(t, db.Create(p1).Error)
	require.NoError(t, db.Create(p2).Error)

	_, err = repo.ResolveBankBasisAt(ctx, bankKB, tbl.ID, datePtrUTC(2024, 7, 15))
	assert.ErrorIs(t, err, ErrBankBasisNotFound)

	// GetTableByNameOrCode succeeds when scoped only to bankKB (linked via bank_bases)
	foundTbl, err := repo.GetTableByNameOrCode(ctx, []string{bankKB}, types.SystemCodeEAST, "对公信贷分户账")
	require.NoError(t, err)
	assert.Equal(t, tbl.ID, foundTbl.ID)

	// Soft-deleted draft does not block creating a new draft or collide on version_no
	d3, err := repo.CreateDraftFrom(ctx, 1, bankKB, tbl.ID, "", "alice")
	require.NoError(t, err)
	assert.Equal(t, 3, d3.VersionNo)
	require.NoError(t, db.Delete(d3).Error)

	d4, err := repo.CreateDraftFrom(ctx, 1, bankKB, tbl.ID, "", "alice")
	require.NoError(t, err)
	assert.Equal(t, 4, d4.VersionNo)

	// UpsertMapping normalizes empty-string pointer to nil and rejects invalid enum
	seg := &types.BasisSegment{BankBasisID: d4.ID, Name: "一般贷款"}
	require.NoError(t, repo.UpsertSegment(ctx, seg))

	emptyMethod := types.MappingMethod("")
	emptySat := types.BasisSatisfaction("")
	m := &types.ItemMapping{
		SegmentID:       seg.ID,
		ReportingItemID: uuid.NewString(),
		MappingMethod:   &emptyMethod,
		Satisfaction:    &emptySat,
	}
	require.NoError(t, repo.UpsertMapping(ctx, m))
	assert.Nil(t, m.MappingMethod)
	assert.Nil(t, m.Satisfaction)

	badMethod := types.MappingMethod("bogus")
	err = repo.UpsertMapping(ctx, &types.ItemMapping{
		SegmentID:       seg.ID,
		ReportingItemID: uuid.NewString(),
		MappingMethod:   &badMethod,
	})
	assert.Error(t, err)
}

func TestReportingBasisDocumentSummariesQ46(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewReportingBasisRepository(db)
	ctx := context.Background()

	stdKB := uuid.NewString()
	docEAST := "doc-east-xlsx"
	docOT := "doc-onetable-xlsx"
	docUnanchored := "doc-finbase-xlsx"
	docOther := "doc-unrelated-pdf"

	// Version 1: EAST 5.0 with explicit per-table and per-item anchors
	vEAST := &types.ReportingSystemVersion{
		TenantID:           1,
		KnowledgeBaseID:    stdKB,
		SystemCode:         types.SystemCodeEAST,
		VersionLabel:       "EAST5.0",
		SourceKnowledgeIDs: types.StringSliceJSON{docEAST},
	}
	require.NoError(t, repo.UpsertSystemVersion(ctx, vEAST))

	t1 := &types.ReportingTable{
		TenantID: 1, KnowledgeBaseID: stdKB, SystemVersionID: vEAST.ID,
		Code: "T1", Name: "对公信贷分户账", Seq: 1,
		SourceAnchor: &types.BasisSourceAnchor{KnowledgeID: docEAST, Sheet: "目录", Row: 2},
	}
	t2 := &types.ReportingTable{
		TenantID: 1, KnowledgeBaseID: stdKB, SystemVersionID: vEAST.ID,
		Code: "T2", Name: "个人信贷分户账", Seq: 2,
		SourceAnchor: &types.BasisSourceAnchor{KnowledgeID: docEAST, Sheet: "目录", Row: 3},
	}
	require.NoError(t, repo.UpsertTable(ctx, t1))
	require.NoError(t, repo.UpsertTable(ctx, t2))

	require.NoError(t, repo.UpsertItems(ctx, t1.ID, []*types.ReportingItem{
		{TenantID: 1, KnowledgeBaseID: stdKB, Code: "C1", Name: "字段一", SourceAnchor: &types.BasisSourceAnchor{KnowledgeID: docEAST, Sheet: "T1", Row: 2}},
		{TenantID: 1, KnowledgeBaseID: stdKB, Code: "C2", Name: "字段二", SourceAnchor: &types.BasisSourceAnchor{KnowledgeID: docEAST, Sheet: "T1", Row: 3}},
	}))
	require.NoError(t, repo.UpsertItems(ctx, t2.ID, []*types.ReportingItem{
		{TenantID: 1, KnowledgeBaseID: stdKB, Code: "C3", Name: "字段三", SourceAnchor: &types.BasisSourceAnchor{KnowledgeID: docEAST, Sheet: "T2", Row: 2}},
	}))

	// Version 2: One-Table where only items carry source_anchor.knowledge_id (not in source_knowledge_ids)
	vOT := &types.ReportingSystemVersion{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		SystemCode:      types.SystemCodeOneTable,
		VersionLabel:    "一表通2.2",
	}
	require.NoError(t, repo.UpsertSystemVersion(ctx, vOT))
	tOT := &types.ReportingTable{
		TenantID: 1, KnowledgeBaseID: stdKB, SystemVersionID: vOT.ID,
		Code: "Y1", Name: "信贷明细", Seq: 1,
	}
	require.NoError(t, repo.UpsertTable(ctx, tOT))
	require.NoError(t, repo.UpsertItems(ctx, tOT.ID, []*types.ReportingItem{
		{TenantID: 1, KnowledgeBaseID: stdKB, Code: "Y1_1", Name: "客户号", SourceAnchor: &types.BasisSourceAnchor{KnowledgeID: docOT, Sheet: "Y1", Row: 5}},
	}))

	// Version 3: Linked via source_knowledge_ids only (tables/items unanchored)
	vFin := &types.ReportingSystemVersion{
		TenantID:            1,
		KnowledgeBaseID:     stdKB,
		SystemCode:          types.SystemCodeFinBaseData,
		VersionLabel:        "金数3.0",
		SourceKnowledgeIDs:  types.StringSliceJSON{docUnanchored},
		PendingVerification: true,
	}
	require.NoError(t, repo.UpsertSystemVersion(ctx, vFin))
	tFin := &types.ReportingTable{
		TenantID: 1, KnowledgeBaseID: stdKB, SystemVersionID: vFin.ID,
		Code: "F1", Name: "企业贷款基础信息", Seq: 1,
	}
	require.NoError(t, repo.UpsertTable(ctx, tFin))
	require.NoError(t, repo.UpsertItems(ctx, tFin.ID, []*types.ReportingItem{
		{TenantID: 1, KnowledgeBaseID: stdKB, Code: "F1_1", Name: "借据号"},
		{TenantID: 1, KnowledgeBaseID: stdKB, Code: "F1_2", Name: "发放日期"},
	}))

	summaries, err := repo.GetDocumentBasisSummaries(ctx, 1, stdKB, []string{docEAST, docOT, docUnanchored, docOther})
	require.NoError(t, err)
	require.Len(t, summaries, 3)
	assert.NotContains(t, summaries, docOther)

	sEAST := summaries[docEAST]
	require.NotNil(t, sEAST)
	assert.Equal(t, types.SystemCodeEAST, sEAST.SystemCode)
	assert.Equal(t, "EAST5.0", sEAST.VersionLabel)
	assert.Equal(t, 2, sEAST.TableCount)
	assert.Equal(t, 3, sEAST.ItemCount)

	sOT := summaries[docOT]
	require.NotNil(t, sOT)
	assert.Equal(t, types.SystemCodeOneTable, sOT.SystemCode)
	assert.Equal(t, "一表通2.2", sOT.VersionLabel)
	assert.Equal(t, 1, sOT.TableCount)
	assert.Equal(t, 1, sOT.ItemCount)

	sFin := summaries[docUnanchored]
	require.NotNil(t, sFin)
	assert.Equal(t, types.SystemCodeFinBaseData, sFin.SystemCode)
	assert.Equal(t, "金数3.0", sFin.VersionLabel)
	assert.True(t, sFin.PendingVerification)
	assert.Equal(t, 1, sFin.TableCount)
	assert.Equal(t, 2, sFin.ItemCount)
}

func TestReportingBasisFormatProfilesAndImportJobs(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewReportingBasisRepository(db)
	ctx := context.Background()

	kbID := uuid.NewString()
	fp := "sha256-east-wide-header-fingerprint"

	p1 := &types.BasisFormatProfile{
		TenantID:    1,
		Name:        "EAST 宽表方案A",
		Fingerprint: fp,
		Plan:        types.JSONObjectMap{"layout": "column_block_segments"},
		UseCount:    1,
	}
	p2 := &types.BasisFormatProfile{
		TenantID:    1,
		Name:        "EAST 宽表方案B",
		Fingerprint: fp,
		Plan:        types.JSONObjectMap{"layout": "column_block_segments", "block_width": float64(5)},
		UseCount:    3,
	}
	require.NoError(t, repo.UpsertFormatProfile(ctx, p1))
	require.NoError(t, repo.UpsertFormatProfile(ctx, p2))

	found, err := repo.FindFormatProfilesByFingerprint(ctx, 1, fp)
	require.NoError(t, err)
	require.Len(t, found, 2)
	assert.Equal(t, p2.ID, found[0].ID, "higher use_count must come first")

	require.NoError(t, repo.IncrementProfileUseCount(ctx, p1.ID))
	require.NoError(t, repo.IncrementProfileUseCount(ctx, p1.ID))
	require.NoError(t, repo.IncrementProfileUseCount(ctx, p1.ID))
	found, err = repo.FindFormatProfilesByFingerprint(ctx, 1, fp)
	require.NoError(t, err)
	assert.Equal(t, p1.ID, found[0].ID)
	assert.Equal(t, 4, found[0].UseCount)

	assert.ErrorIs(t, repo.IncrementProfileUseCount(ctx, "nonexistent"), ErrBasisFormatProfileNotFound)

	// ImportJob CRUD
	kid := "doc-upload-1"
	job := &types.BasisImportJob{
		TenantID:        1,
		KnowledgeBaseID: kbID,
		Source:          types.BasisImportSourceKnowledge,
		KnowledgeID:     &kid,
		Target:          types.BasisImportTargetBank,
		Status:          types.BasisImportStatusAnalyzing,
		CreatedBy:       "alice",
	}
	require.NoError(t, repo.CreateImportJob(ctx, job))
	require.NotEmpty(t, job.ID)

	planObj := types.JSONObjectMap{"sheets": []any{"对公信贷分户账"}}
	previewObj := types.JSONObjectMap{"tables": float64(1), "segments": float64(3)}
	job.Status = types.BasisImportStatusAwaitingReview
	job.Plan = &planObj
	job.Preview = &previewObj
	job.DeidentifyHits = types.JSON(`[{"sheet":"对公信贷分户账","cell":"H2","matched":"示例银行"}]`)
	job.ProfileID = &p1.ID
	require.NoError(t, repo.UpdateImportJob(ctx, job))

	gotJob, err := repo.GetImportJob(ctx, job.ID)
	require.NoError(t, err)
	assert.Equal(t, types.BasisImportStatusAwaitingReview, gotJob.Status)
	require.NotNil(t, gotJob.Plan)
	require.NotNil(t, gotJob.Preview)
	assert.Equal(t, float64(3), (*gotJob.Preview)["segments"])
	assert.Contains(t, string(gotJob.DeidentifyHits), "示例银行")
	require.NotNil(t, gotJob.ProfileID)
	assert.Equal(t, p1.ID, *gotJob.ProfileID)

	jobs, err := repo.ListImportJobs(ctx, kbID, 10)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	assert.Equal(t, job.ID, jobs[0].ID)

	_, err = repo.GetImportJob(ctx, "missing-job")
	assert.ErrorIs(t, err, ErrBasisImportJobNotFound)
}

func TestReportingBasisReplaceDraftSegmentsAndMappings(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewReportingBasisRepository(db)
	ctx := context.Background()

	stdKB, bankKB := uuid.NewString(), uuid.NewString()
	sv := &types.ReportingSystemVersion{TenantID: 1, KnowledgeBaseID: stdKB, SystemCode: types.SystemCodeOneTable, VersionLabel: "一表通2.0"}
	require.NoError(t, repo.UpsertSystemVersion(ctx, sv))
	tbl := &types.ReportingTable{TenantID: 1, KnowledgeBaseID: stdKB, SystemVersionID: sv.ID, Code: "T_1", Name: "机构表"}
	require.NoError(t, repo.UpsertTable(ctx, tbl))
	item1 := &types.ReportingItem{TenantID: 1, KnowledgeBaseID: stdKB, TableID: tbl.ID, Code: "C1", Name: "字段1", Seq: 1}
	item2 := &types.ReportingItem{TenantID: 1, KnowledgeBaseID: stdKB, TableID: tbl.ID, Code: "C2", Name: "字段2", Seq: 2}
	require.NoError(t, repo.UpsertItems(ctx, tbl.ID, []*types.ReportingItem{item1, item2}))

	draft, err := repo.CreateDraftFrom(ctx, 1, bankKB, tbl.ID, "", "alice")
	require.NoError(t, err)

	segA := &types.BasisSegment{ID: uuid.NewString(), BankBasisID: draft.ID, Seq: 1, Name: "旧段"}
	require.NoError(t, repo.ReplaceDraftSegmentsAndMappings(ctx, draft.ID, []*types.BasisSegment{segA}, []*types.ItemMapping{
		{SegmentID: segA.ID, ReportingItemID: item1.ID, BusinessRule: "旧规则"},
	}))

	// Replace atomically with 2 new segments + duplicate mapping key (last-write-wins).
	seg1 := &types.BasisSegment{ID: uuid.NewString(), BankBasisID: draft.ID, Seq: 1, Name: "新段1"}
	seg2 := &types.BasisSegment{ID: uuid.NewString(), BankBasisID: draft.ID, Seq: 2, Name: "新段2"}
	mDirect := types.MappingMethodDirect
	require.NoError(t, repo.ReplaceDraftSegmentsAndMappings(ctx, draft.ID, []*types.BasisSegment{seg1, seg2}, []*types.ItemMapping{
		{SegmentID: seg1.ID, ReportingItemID: item1.ID, BusinessRule: "初版规则"},
		{SegmentID: seg1.ID, ReportingItemID: item1.ID, BusinessRule: "最终规则", MappingMethod: &mDirect},
		{SegmentID: seg2.ID, ReportingItemID: item2.ID, BusinessRule: "段2规则"},
	}))

	matrix, err := repo.GetBankBasisMatrix(ctx, draft.ID)
	require.NoError(t, err)
	require.Len(t, matrix.Segments, 2)
	assert.Equal(t, "新段1", matrix.Segments[0].Name)
	require.Len(t, matrix.Mappings, 2)
	for _, m := range matrix.Mappings {
		if m.SegmentID == seg1.ID && m.ReportingItemID == item1.ID {
			assert.Equal(t, "最终规则", m.BusinessRule)
		}
	}

	// Published BankBasis rejects batch replacement with ErrBasisNotDraft.
	_, err = repo.Publish(ctx, draft.ID, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), "v1", "editor")
	require.NoError(t, err)
	err = repo.ReplaceDraftSegmentsAndMappings(ctx, draft.ID, []*types.BasisSegment{seg1}, nil)
	assert.ErrorIs(t, err, ErrBasisNotDraft)
}
