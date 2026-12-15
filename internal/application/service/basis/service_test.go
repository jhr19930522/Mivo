package basis

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/anonymize"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

type stubAnonymizeService struct {
	dl           *anonymize.Denylist
	byTenant     map[uint64]*anonymize.Denylist
	lastTenantID uint64
	err          error
}

func (s *stubAnonymizeService) Denylist(ctx context.Context) (*anonymize.Denylist, error) {
	if s.err != nil {
		return nil, s.err
	}
	if tid, ok := types.TenantIDFromContext(ctx); ok {
		s.lastTenantID = tid
		if s.byTenant != nil {
			if dl, found := s.byTenant[tid]; found {
				return dl, nil
			}
			return anonymize.NewDenylist(nil), nil
		}
	}
	return s.dl, nil
}

func (s *stubAnonymizeService) NewStreamFilter(context.Context) (*anonymize.StreamFilter, error) {
	return anonymize.NewStreamFilter(s.dl), s.err
}

func (s *stubAnonymizeService) ScrubText(_ context.Context, text string) string {
	if s.dl == nil {
		return text
	}
	return s.dl.Filter(text)
}

func (s *stubAnonymizeService) InvalidateTenant(uint64) {}

func seedStandardAndBankFixture(
	t *testing.T,
	repo interfaces.ReportingBasisRepository,
) (stdKB, bankKB string, ver *types.ReportingSystemVersion, tbl *types.ReportingTable, item1, item2 *types.ReportingItem) {
	t.Helper()
	ctx := context.Background()
	stdKB = uuid.NewString()
	bankKB = uuid.NewString()

	ver = &types.ReportingSystemVersion{
		TenantID:           1,
		KnowledgeBaseID:    stdKB,
		SystemCode:         types.SystemCodeEAST,
		VersionLabel:       "EAST5.0",
		SourceKnowledgeIDs: types.StringSliceJSON{"doc-std-east"},
	}
	require.NoError(t, repo.UpsertSystemVersion(ctx, ver))

	tbl = &types.ReportingTable{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		SystemVersionID: ver.ID,
		Code:            "DGXDFHZ",
		Name:            "对公信贷分户账",
		CollectionScope: "表内全部对公贷款与贸易融资",
		RegulatorNotes:  "按月全量报送",
		Frequency:       "月",
		LoadType:        "全量",
		Seq:             1,
		SourceAnchor:    &types.BasisSourceAnchor{KnowledgeID: "doc-std-east", Sheet: "目录", Row: 2},
	}
	require.NoError(t, repo.UpsertTable(ctx, tbl))

	item1 = &types.ReportingItem{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		Code:            "MXKMBH",
		Name:            "明细科目编号",
		NameEN:          "detail_subject_code",
		DataFormat:      "C..60",
		Definition:      "核算该笔信贷资产的明细会计科目编号",
		FillingRule:     "须与总账会计科目一致",
		CodeValues:      "见会计科目表",
		Seq:             1,
		SourceAnchor:    &types.BasisSourceAnchor{KnowledgeID: "doc-std-east", Sheet: "对公信贷分户账", Row: 6},
	}
	item2 = &types.ReportingItem{
		TenantID:        1,
		KnowledgeBaseID: stdKB,
		Code:            "DKYE",
		Name:            "贷款余额",
		NameEN:          "loan_balance",
		DataFormat:      "N(20,2)",
		Definition:      "报告期末贷款本金余额",
		FillingRule:     "以元为单位保留两位小数",
		IsFormula:       true,
		Formula:         "SUM(放款金额)-SUM(还款金额)",
		Seq:             2,
		SourceAnchor:    &types.BasisSourceAnchor{KnowledgeID: "doc-std-east", Sheet: "对公信贷分户账", Row: 7},
	}
	require.NoError(t, repo.UpsertItems(ctx, tbl.ID, []*types.ReportingItem{item1, item2}))
	return stdKB, bankKB, ver, tbl, item1, item2
}

func TestReportingBasisService_QCRedactionAndTreeAndWorkflow(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := repository.NewReportingBasisRepository(db)
	dl := anonymize.NewDenylist([]string{"示例商业银行", "示例银行", "示例商行"})
	svc := NewReportingBasisService(repo, &stubAnonymizeService{dl: dl})
	ctx := context.Background()

	stdKB, bankKB, _, tbl, item1, item2 := seedStandardAndBankFixture(t, repo)

	// Author blank draft v1 -> add segment & mapping -> publish v1.
	draft1, err := svc.CreateDraft(ctx, 1, bankKB, tbl.ID, "", "alice")
	require.NoError(t, err)
	assert.Equal(t, 1, draft1.VersionNo)

	seg, err := svc.UpsertSegment(ctx, 1, bankKB, draft1.ID, &types.BasisSegment{
		Seq:             1,
		Name:            "票据贴现",
		SourceSystems:   "示例银行票据系统",
		CollectionScope: "示例商业银行承兑汇票贴现台账",
	})
	require.NoError(t, err)

	method := types.MappingMethodDirect
	sat := types.BasisSatisfactionFull
	_, err = svc.UpsertMapping(ctx, 1, bankKB, draft1.ID, &types.ItemMapping{
		SegmentID:       seg.ID,
		ReportingItemID: item1.ID,
		SourceSystem:    "示例银行核心系统",
		Screen:          "票据分户查询",
		ScreenField:     "科目号",
		BusinessRule:    "取示例商行票据贴现明细科目",
		MappingMethod:   &method,
		Satisfaction:    &sat,
	})
	require.NoError(t, err)

	v1, err := svc.PublishDraft(ctx, bankKB, draft1.ID, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), "初版", "editor")
	require.NoError(t, err)
	assert.Equal(t, types.BasisStatusPublished, v1.Status)

	// Published version rejects segment / mapping mutations with ErrBasisNotDraft.
	_, err = svc.UpsertSegment(ctx, 1, bankKB, v1.ID, &types.BasisSegment{ID: seg.ID, Name: "篡改"})
	assert.ErrorIs(t, err, repository.ErrBasisNotDraft)
	err = svc.DeleteSegment(ctx, bankKB, v1.ID, seg.ID)
	assert.ErrorIs(t, err, repository.ErrBasisNotDraft)
	_, err = svc.UpsertMapping(ctx, 1, bankKB, v1.ID, &types.ItemMapping{SegmentID: seg.ID, ReportingItemID: item1.ID})
	assert.ErrorIs(t, err, repository.ErrBasisNotDraft)

	// Cross-Space IDOR check: wrong kbID cannot mutate or publish.
	_, err = svc.UpsertSegment(ctx, 1, stdKB, v1.ID, &types.BasisSegment{Name: "cross"})
	assert.ErrorIs(t, err, repository.ErrBankBasisNotFound)

	// Tree on bank Space includes the standard table with BankBasisStatus + SegmentCount=1.
	tree, err := svc.GetTree(ctx, 1, bankKB)
	require.NoError(t, err)
	require.Len(t, tree, 1)
	require.Len(t, tree[0].Tables, 1)
	assert.Equal(t, tbl.ID, tree[0].Tables[0].Table.ID)
	assert.Empty(t, tree[0].Tables[0].Table.CollectionScope, "cross-Space tree projection must stay Q-C redacted")
	require.NotNil(t, tree[0].Tables[0].BankBasisStatus)
	assert.Equal(t, 1, tree[0].Tables[0].BankBasisStatus.PublishedCount)
	assert.Equal(t, 1, tree[0].Tables[0].SegmentCount)

	// Q-C check: canReadStandard=true exposes full Standard Basis fields.
	matFull, err := svc.GetTableMatrix(ctx, 1, bankKB, tbl.ID, nil, nil, true)
	require.NoError(t, err)
	assert.True(t, matFull.StandardReadable)
	assert.Equal(t, "表内全部对公贷款与贸易融资", matFull.Table.CollectionScope)
	require.Len(t, matFull.Items, 2)
	assert.Equal(t, "核算该笔信贷资产的明细会计科目编号", matFull.Items[0].Definition)
	assert.Equal(t, "须与总账会计科目一致", matFull.Items[0].FillingRule)
	assert.NotNil(t, matFull.Items[0].SourceAnchor)
	assert.Equal(t, item2.Formula, matFull.Items[1].Formula)

	// Q-C check: canReadStandard=false redacts Standard Basis narrative/anchor/formula fields
	// and Version.SourceKnowledgeIDs, keeping only id, code, name, name_en, data_format, seq.
	matRedacted, err := svc.GetTableMatrix(ctx, 1, bankKB, tbl.ID, nil, nil, false)
	require.NoError(t, err)
	assert.False(t, matRedacted.StandardReadable)
	require.NotNil(t, matRedacted.Version)
	assert.Empty(t, matRedacted.Version.SourceKnowledgeIDs, "unreadable Standard Space doc IDs must be redacted")
	assert.Equal(t, "DGXDFHZ", matRedacted.Table.Code)
	assert.Equal(t, "对公信贷分户账", matRedacted.Table.Name)
	assert.Empty(t, matRedacted.Table.CollectionScope)
	assert.Empty(t, matRedacted.Table.RegulatorNotes)
	assert.Nil(t, matRedacted.Table.SourceAnchor)
	require.Len(t, matRedacted.Items, 2)
	assert.Equal(t, "MXKMBH", matRedacted.Items[0].Code)
	assert.Equal(t, "明细科目编号", matRedacted.Items[0].Name)
	assert.Equal(t, "detail_subject_code", matRedacted.Items[0].NameEN)
	assert.Equal(t, "C..60", matRedacted.Items[0].DataFormat)
	assert.Empty(t, matRedacted.Items[0].Definition)
	assert.Empty(t, matRedacted.Items[0].FillingRule)
	assert.Empty(t, matRedacted.Items[0].CodeValues)
	assert.Nil(t, matRedacted.Items[0].SourceAnchor)
	assert.Empty(t, matRedacted.Items[1].Formula)
	assert.Empty(t, matRedacted.Correspondences)
	// Bank segments and mappings are still present.
	require.Len(t, matRedacted.Segments, 1)
	require.Len(t, matRedacted.Mappings, 1)

	// CreateDraft with empty sourceBankBasisID automatically deep-copies latest published v1 into v2 draft.
	draft2, err := svc.CreateDraft(ctx, 1, bankKB, tbl.ID, "", "bob")
	require.NoError(t, err)
	assert.Equal(t, 2, draft2.VersionNo)
	v2No := 2
	matV2, err := svc.GetTableMatrix(ctx, 1, bankKB, tbl.ID, nil, &v2No, true)
	require.NoError(t, err)
	require.Len(t, matV2.Segments, 1)
	require.Len(t, matV2.Mappings, 1)

	// ExportWideExcel strips all registered bank names & aliases (ADR-0009 Line 2).
	rawXLSX, filename, err := svc.ExportWideExcel(ctx, 1, bankKB, []string{tbl.ID}, nil, true)
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(filename, ".xlsx"))
	assert.NotContains(t, filename, "示例银行")

	wb, err := excelize.OpenReader(bytes.NewReader(rawXLSX))
	require.NoError(t, err)
	defer func() { _ = wb.Close() }()

	foundAnonymized := false
	for _, sheet := range wb.GetSheetList() {
		assert.NotContains(t, sheet, "示例银行")
		rows, rErr := wb.GetRows(sheet)
		require.NoError(t, rErr)
		for _, row := range rows {
			for _, cell := range row {
				assert.NotContains(t, cell, "示例商业银行")
				assert.NotContains(t, cell, "示例银行")
				assert.NotContains(t, cell, "示例商行")
				if strings.Contains(cell, anonymize.DefaultReplacement) {
					foundAnonymized = true
				}
			}
		}
	}
	assert.True(t, foundAnonymized, "expected bank names in exported workbook to be rewritten to %q", anonymize.DefaultReplacement)

	// ExportWideExcel fails closed when AnonymizeService errors.
	failSvc := NewReportingBasisService(repo, &stubAnonymizeService{err: errors.New("db unavailable")})
	_, _, err = failSvc.ExportWideExcel(ctx, 1, bankKB, []string{tbl.ID}, nil, true)
	require.Error(t, err)
}

func TestReportingBasisService_CrossTenantIsolationAndExportDenylistTenantBinding(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	repo := repository.NewReportingBasisRepository(db)
	ctx := context.Background()

	// Seed a ReportingTable owned by tenant 10 with bank-specific text containing tenant 10's bank name.
	stdKB10 := uuid.NewString()
	bankKB10 := uuid.NewString()
	ver10 := &types.ReportingSystemVersion{
		TenantID:           10,
		KnowledgeBaseID:    stdKB10,
		SystemCode:         types.SystemCodeEAST,
		VersionLabel:       "EAST5.0",
		SourceKnowledgeIDs: types.StringSliceJSON{"doc-tenant10"},
	}
	require.NoError(t, repo.UpsertSystemVersion(ctx, ver10))
	tbl10 := &types.ReportingTable{
		TenantID:        10,
		KnowledgeBaseID: stdKB10,
		SystemVersionID: ver10.ID,
		Code:            "T10",
		Name:            "对公信贷分户账",
		Seq:             1,
	}
	require.NoError(t, repo.UpsertTable(ctx, tbl10))
	item10 := &types.ReportingItem{
		TenantID:        10,
		KnowledgeBaseID: stdKB10,
		Code:            "C10",
		Name:            "明细科目编号",
		Seq:             1,
	}
	require.NoError(t, repo.UpsertItems(ctx, tbl10.ID, []*types.ReportingItem{item10}))

	anonStub := &stubAnonymizeService{
		byTenant: map[uint64]*anonymize.Denylist{
			1:  anonymize.NewDenylist([]string{"租户一银行"}),
			10: anonymize.NewDenylist([]string{"示范十号银行"}),
		},
	}
	svc := NewReportingBasisService(repo, anonStub)

	// Cross-tenant table lookup & draft creation from tenant 1 must fail with ErrReportingTableNotFound.
	_, err := svc.GetTableMatrix(ctx, 1, uuid.NewString(), tbl10.ID, nil, nil, false)
	assert.ErrorIs(t, err, repository.ErrReportingTableNotFound)
	_, err = svc.CreateDraft(ctx, 1, uuid.NewString(), tbl10.ID, "", "attacker")
	assert.ErrorIs(t, err, repository.ErrReportingTableNotFound)

	// Create and publish a BankBasis in tenant 10 containing tenant 10's bank name.
	d10, err := svc.CreateDraft(ctx, 10, bankKB10, tbl10.ID, "", "admin10")
	require.NoError(t, err)
	seg10, err := svc.UpsertSegment(ctx, 10, bankKB10, d10.ID, &types.BasisSegment{
		Seq:             1,
		Name:            "贴现段",
		CollectionScope: "示范十号银行票据贴现",
	})
	require.NoError(t, err)
	_, err = svc.UpsertMapping(ctx, 10, bankKB10, d10.ID, &types.ItemMapping{
		SegmentID:       seg10.ID,
		ReportingItemID: item10.ID,
		BusinessRule:    "取示范十号银行贴现科目",
	})
	require.NoError(t, err)
	_, err = svc.PublishDraft(ctx, bankKB10, d10.ID, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), "v1", "admin10")
	require.NoError(t, err)

	// Cross-tenant System Admin (caller context tenant=1) exporting tenant 10's bank Space
	// MUST resolve tenant 10's denylist, not tenant 1's!
	sysAdminCtx := context.WithValue(ctx, types.TenantIDContextKey, uint64(1))
	rawXLSX, _, err := svc.ExportWideExcel(sysAdminCtx, 10, bankKB10, []string{tbl10.ID}, nil, true)
	require.NoError(t, err)
	assert.Equal(t, uint64(10), anonStub.lastTenantID, "export must resolve denylist for owning tenant 10")

	wb, err := excelize.OpenReader(bytes.NewReader(rawXLSX))
	require.NoError(t, err)
	defer func() { _ = wb.Close() }()
	for _, sheet := range wb.GetSheetList() {
		rows, rErr := wb.GetRows(sheet)
		require.NoError(t, rErr)
		for _, row := range rows {
			for _, cell := range row {
				assert.NotContains(t, cell, "示范十号银行", "cross-tenant export leaked tenant 10's bank name")
			}
		}
	}
}
