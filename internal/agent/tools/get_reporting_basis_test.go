package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/anonymize"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type fakeBasisKBService struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (f *fakeBasisKBService) GetKnowledgeBasesByIDsOnly(_ context.Context, ids []string) ([]*types.KnowledgeBase, error) {
	out := make([]*types.KnowledgeBase, 0, len(ids))
	for _, id := range ids {
		if kb, ok := f.kbs[id]; ok && kb != nil {
			out = append(out, kb)
		}
	}
	return out, nil
}

func newTestBasisFixture() (
	*types.ReportingSystemVersion,
	*types.ReportingTable,
	[]*types.ReportingItem,
	*types.BankBasis,
	*types.BankBasisMatrix,
	[]*types.ReportingItemCorrespondence,
) {
	eff := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	pubAt := time.Date(2025, 1, 5, 10, 0, 0, 0, time.UTC)
	methodDirect := types.MappingMethodDirect
	satFull := types.BasisSatisfactionFull
	ver := &types.ReportingSystemVersion{
		ID:                 "ver-east5",
		TenantID:           10,
		KnowledgeBaseID:    "kb-std",
		SystemCode:         types.SystemCodeEAST,
		VersionLabel:       "EAST5.0",
		EffectiveFrom:      &eff,
		SourceKnowledgeIDs: types.StringSliceJSON{"doc-east5-spec"},
	}
	tbl := &types.ReportingTable{
		ID:              "tbl-dgxd",
		TenantID:        10,
		KnowledgeBaseID: "kb-std",
		SystemVersionID: ver.ID,
		Code:            "DGXDFHZ",
		Name:            "对公信贷分户账",
		CollectionScope: "全行对公信贷业务分户明细",
		RegulatorNotes:  "需与总账核对一致",
		Frequency:       "月",
		LoadType:        "全量",
		SourceAnchor:    &types.BasisSourceAnchor{KnowledgeID: "doc-east5-spec", Sheet: "表目录", Row: 12},
	}
	items := []*types.ReportingItem{
		{
			ID:              "item-mxkmbh",
			TenantID:        10,
			KnowledgeBaseID: "kb-std",
			TableID:         tbl.ID,
			Code:            "MXKMBH",
			Name:            "明细科目编号",
			NameEN:          "DETAIL_ACCT_NO",
			DataFormat:      "C..30",
			Definition:      "金融机构核算该笔对公贷款对应的最末级明细会计科目编号",
			FillingRule:     "按财政部会计科目及行内最末级明细科目填写",
			CodeValues:      "见会计科目表",
			Seq:             1,
			SourceAnchor:    &types.BasisSourceAnchor{KnowledgeID: "doc-east5-spec", Sheet: "对公信贷分户账", Row: 18},
		},
		{
			ID:              "item-dkye",
			TenantID:        10,
			KnowledgeBaseID: "kb-std",
			TableID:         tbl.ID,
			Code:            "DKYE",
			Name:            "贷款余额",
			DataFormat:      "N(16,2)",
			Definition:      "报告期末贷款本金余额",
			Seq:             2,
		},
	}
	bb := &types.BankBasis{
		ID:               "bb-bank1-v1",
		TenantID:         10,
		KnowledgeBaseID:  "kb-bank-1",
		ReportingTableID: tbl.ID,
		VersionNo:        1,
		Status:           types.BasisStatusPublished,
		EffectiveFrom:    &eff,
		ChangeNote:       "2025年首版发布",
		PublishedAt:      &pubAt,
	}
	mat := &types.BankBasisMatrix{
		BankBasis: bb,
		Segments: []*types.BasisSegment{
			{
				ID:              "seg-pjtx",
				TenantID:        10,
				KnowledgeBaseID: "kb-bank-1",
				BankBasisID:     bb.ID,
				Seq:             1,
				Name:            "票据贴现",
				SourceSystems:   "票据业务系统",
				CollectionScope: "未到期银行承兑汇票及商业承兑汇票贴现",
				TechMainTable:   "ods_bill_discount",
				TechConditions:  "status = 'ACTIVE'",
			},
		},
		Mappings: []*types.ItemMapping{
			{
				ID:              "map-1",
				TenantID:        10,
				KnowledgeBaseID: "kb-bank-1",
				SegmentID:       "seg-pjtx",
				ReportingItemID: "item-mxkmbh",
				SourceSystem:    "票据业务系统",
				MappingMethod:   &methodDirect,
				Expression:      "ods_bill_discount.gl_sub_acct_no",
				SourceFields:    types.SourceFieldRefList{{Table: "ods_bill_discount", Field: "gl_sub_acct_no", Label: "核算明细科目"}},
				Satisfaction:    &satFull,
			},
			{
				ID:              "map-2",
				TenantID:        10,
				KnowledgeBaseID: "kb-bank-1",
				SegmentID:       "seg-pjtx",
				ReportingItemID: "item-dkye",
				MappingMethod:   &methodDirect,
				Expression:      "ods_bill_discount.bal_amt",
				Satisfaction:    &satFull,
			},
		},
	}
	corrs := []*types.ReportingItemCorrespondence{
		{
			ID:              "corr-1",
			TenantID:        10,
			KnowledgeBaseID: "kb-std",
			FromItemID:      "item-mxkmbh",
			ToItemID:        "item-ot-kmbh",
			FromVersionID:   "ver-east5",
			ToVersionID:     "ver-ot22",
			Relation:        types.CorrespondenceDiffers,
			DiffNote:        "一表通要求报送二级科目，EAST要求最末级明细科目",
			SourceNote:      "监管映射对照表2025",
		},
	}
	return ver, tbl, items, bb, mat, corrs
}

func TestGetReportingBasis_SingleBankSelfLabelAndFullStandardWithCorrespondences(t *testing.T) {
	ver, tbl, items, bb, mat, corrs := newTestBasisFixture()
	verOT := &types.ReportingSystemVersion{
		ID:           "ver-ot22",
		SystemCode:   types.SystemCodeOneTable,
		VersionLabel: "一表通2.2",
	}

	repo := &fakeReportingBasisRepo{
		getTableByNameOrCodeFn: func(_ context.Context, kbIDs []string, _ types.ReportingSystemCode, nameOrCode string) (*types.ReportingTable, error) {
			if nameOrCode != "对公信贷分户账" {
				t.Fatalf("unexpected table_name: %q", nameOrCode)
			}
			return tbl, nil
		},
		getTableWithItemsFn: func(_ context.Context, tableID string) (*types.ReportingTableWithItems, error) {
			return &types.ReportingTableWithItems{Version: ver, Table: tbl, Items: items}, nil
		},
		resolveBankBasisAtFn: func(_ context.Context, kbID, tableID string, period *time.Time) (*types.BankBasis, error) {
			if kbID != "kb-bank-1" || tableID != tbl.ID || period != nil {
				t.Fatalf("unexpected ResolveBankBasisAt args: kb=%q table=%q period=%v", kbID, tableID, period)
			}
			return bb, nil
		},
		getBankBasisMatrixFn: func(_ context.Context, bankBasisID string) (*types.BankBasisMatrix, error) {
			return mat, nil
		},
		listCorrespondencesFn: func(_ context.Context, itemIDs []string) ([]*types.ReportingItemCorrespondence, error) {
			if len(itemIDs) != 1 || itemIDs[0] != "item-mxkmbh" {
				t.Fatalf("expected filtered itemID [item-mxkmbh], got %v", itemIDs)
			}
			return corrs, nil
		},
		getSystemVersionFn: func(_ context.Context, id string) (*types.ReportingSystemVersion, error) {
			if id == "ver-ot22" {
				return verOT, nil
			}
			return ver, nil
		},
	}

	// KB Name uses a synthetic real-bank-style name to prove the tool NEVER emits kb.Name.
	kbSvc := &fakeBasisKBService{
		kbs: map[string]*types.KnowledgeBase{
			"kb-bank-1": {
				ID:                   "kb-bank-1",
				Name:                 "测试银行甲内部口径库",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
			"kb-std": {
				ID:                   "kb-std",
				Name:                 "监管标准口径库",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleStandard},
			},
		},
	}

	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-bank-1", TenantID: 10},
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-std", TenantID: 10},
	}

	tool := NewGetReportingBasisTool(repo, kbSvc, targets)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{
		"table_name": "对公信贷分户账",
		"item_codes": ["MXKMBH"],
		"include_correspondences": true
	}`))
	if err != nil {
		t.Fatalf("Execute returned unexpected error: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected Success=true, got error=%q", res.Error)
	}

	// Verify Data structure and ADR-0012 / ADR-0009 guarantees.
	if res.Data["display_type"] != "reporting_basis" {
		t.Fatalf("expected display_type=reporting_basis, got %v", res.Data["display_type"])
	}
	if res.Data["need_bank_choice"] != false {
		t.Fatalf("expected need_bank_choice=false, got %v", res.Data["need_bank_choice"])
	}
	if res.Data["bank_alias"] != anonymize.SelfBankLabel {
		t.Fatalf("expected single bank alias %q, got %v", anonymize.SelfBankLabel, res.Data["bank_alias"])
	}
	if res.Data["standard_basis_redacted"] != false || res.Data["standard_readable"] != true {
		t.Fatalf("expected standard_readable=true and standard_basis_redacted=false when Standard Space is in scope")
	}
	if res.Data["table_name"] != "对公信贷分户账" || res.Data["regulation_version"] != "EAST5.0" {
		t.Fatalf("expected top-level table_name and regulation_version for UI card parity, got %v / %v",
			res.Data["table_name"], res.Data["regulation_version"])
	}
	mappingsSlice, ok := res.Data["mappings"].([]map[string]interface{})
	if !ok || len(mappingsSlice) != 1 || mappingsSlice[0]["item_id"] != "item-mxkmbh" {
		t.Fatalf("expected mapping row with item_id=item-mxkmbh, got %+v", res.Data["mappings"])
	}
	corrsSlice, ok := res.Data["correspondences"].([]map[string]interface{})
	if !ok || len(corrsSlice) != 1 || corrsSlice[0]["to_system"] != "一表通" || corrsSlice[0]["to_version"] != "一表通2.2" {
		t.Fatalf("expected correspondence with to_system/to_version for UI card parity, got %+v", res.Data["correspondences"])
	}
	if res.Data["period_defaulted"] != true {
		t.Fatalf("expected period_defaulted=true when period omitted")
	}

	// Verify Output contains Standard Basis, Bank Basis, source anchor attribute, correspondence,
	// default-period notice, and ZERO real bank/KB names.
	for _, want := range []string{
		"EAST5.0",
		"对公信贷分户账",
		"本行",
		"未指定报送期",
		"票据贴现",
		"ods_bill_discount.gl_sub_acct_no",
		"金融机构核算该笔对公贷款对应的最末级明细会计科目编号",
		`knowledge_id="doc-east5-spec"`,
		"一表通2.2",
		"存在差异",
	} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("expected Output to contain %q, got:\n%s", want, res.Output)
		}
	}
	rawJSON, _ := json.Marshal(res.Data)
	if strings.Contains(res.Output, "测试银行甲") || strings.Contains(string(rawJSON), "测试银行甲") {
		t.Fatalf("bank KB Name leaked into tool output or data!")
	}
	if strings.Contains(res.Output, "贷款余额") {
		t.Fatalf("item_codes filter should have excluded 贷款余额, got:\n%s", res.Output)
	}
}

func TestGetReportingBasis_MultiBankReturnsNeedBankChoiceThenResolvesAlias(t *testing.T) {
	ver, tbl, items, bb, mat, _ := newTestBasisFixture()
	var queriedBankKB string

	repo := &fakeReportingBasisRepo{
		getTableWithItemsFn: func(_ context.Context, tableID string) (*types.ReportingTableWithItems, error) {
			return &types.ReportingTableWithItems{Version: ver, Table: tbl, Items: items}, nil
		},
		listBankBasisVersionsFn: func(_ context.Context, kbID, tableID string) ([]*types.BankBasis, error) {
			return []*types.BankBasis{bb}, nil
		},
		resolveBankBasisAtFn: func(_ context.Context, kbID, tableID string, _ *time.Time) (*types.BankBasis, error) {
			queriedBankKB = kbID
			return bb, nil
		},
		getBankBasisMatrixFn: func(_ context.Context, _ string) (*types.BankBasisMatrix, error) {
			return mat, nil
		},
	}

	kbSvc := &fakeBasisKBService{
		kbs: map[string]*types.KnowledgeBase{
			"kb-bank-2": {
				ID:                   "kb-bank-2",
				Name:                 "测试银行乙口径库",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
			"kb-bank-1": {
				ID:                   "kb-bank-1",
				Name:                 "测试银行甲口径库",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
		},
	}

	// Pass kb-bank-2 before kb-bank-1 to prove deterministic sorted alias assignment.
	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-bank-2", TenantID: 10},
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-bank-1", TenantID: 10},
	}

	tool := NewGetReportingBasisTool(repo, kbSvc, targets)

	// Step 1: Without bank_alias -> need_bank_choice=true with ["某银行A", "某银行B"].
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"table_id":"tbl-dgxd"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected Success=true for bank choice prompt")
	}
	if res.Data["display_type"] != "reporting_basis" || res.Data["need_bank_choice"] != true {
		t.Fatalf("expected need_bank_choice=true, got %+v", res.Data)
	}
	choices, _ := res.Data["bank_choices"].([]string)
	if len(choices) != 2 || choices[0] != "某银行A" || choices[1] != "某银行B" {
		t.Fatalf("expected bank_choices=[某银行A 某银行B], got %v", choices)
	}
	if !strings.Contains(res.Output, "ask_user") ||
		strings.Contains(res.Output, "测试银行甲") ||
		strings.Contains(res.Output, "测试银行乙") {
		t.Fatalf("need_bank_choice output should guide ask_user and never leak bank names, got:\n%s", res.Output)
	}

	// Step 2: Follow-up call with bank_alias="某银行A" -> resolves deterministically to kb-bank-1!
	res2, err := tool.Execute(context.Background(), json.RawMessage(`{"table_id":"tbl-dgxd","bank_alias":"某银行A"}`))
	if err != nil {
		t.Fatalf("unexpected error on disambiguated call: %v", err)
	}
	if !res2.Success {
		t.Fatalf("expected Success=true on disambiguated call, got error=%q", res2.Error)
	}
	if queriedBankKB != "kb-bank-1" {
		t.Fatalf("expected 某银行A to map deterministically to sorted first bank kb-bank-1, got %q", queriedBankKB)
	}
	if res2.Data["bank_alias"] != "某银行A" {
		t.Fatalf("expected bank_alias=某银行A, got %v", res2.Data["bank_alias"])
	}
}

func TestGetReportingBasis_QCFailClosedRedactsUnreadableStandardSpace(t *testing.T) {
	ver, tbl, items, bb, mat, corrs := newTestBasisFixture()

	repo := &fakeReportingBasisRepo{
		getTableWithItemsFn: func(_ context.Context, _ string) (*types.ReportingTableWithItems, error) {
			return &types.ReportingTableWithItems{Version: ver, Table: tbl, Items: items}, nil
		},
		listBankBasisVersionsFn: func(_ context.Context, kbID, tableID string) ([]*types.BankBasis, error) {
			if kbID == "kb-bank-1" && tableID == tbl.ID {
				return []*types.BankBasis{bb}, nil
			}
			return nil, nil
		},
		resolveBankBasisAtFn: func(_ context.Context, _, _ string, _ *time.Time) (*types.BankBasis, error) {
			return bb, nil
		},
		getBankBasisMatrixFn: func(_ context.Context, _ string) (*types.BankBasisMatrix, error) {
			return mat, nil
		},
		listCorrespondencesFn: func(_ context.Context, _ []string) ([]*types.ReportingItemCorrespondence, error) {
			return corrs, nil
		},
	}

	kbSvc := &fakeBasisKBService{
		kbs: map[string]*types.KnowledgeBase{
			"kb-bank-1": {
				ID:                   "kb-bank-1",
				Name:                 "测试银行甲",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
		},
	}

	// Only kb-bank-1 is in SearchTargets; caller does NOT have read access to kb-std.
	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-bank-1", TenantID: 10},
	}

	tool := NewGetReportingBasisTool(repo, kbSvc, targets).
		WithStandardAccessCheck(func(_ context.Context, standardKBID string) bool {
			return false
		})

	res, err := tool.Execute(context.Background(), json.RawMessage(`{
		"table_id": "tbl-dgxd",
		"item_codes": ["MXKMBH"],
		"include_correspondences": true
	}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected Success=true with Q-C redaction, got error=%q", res.Error)
	}
	if res.Data["standard_basis_redacted"] != true || res.Data["standard_readable"] != false {
		t.Fatalf("expected standard_basis_redacted=true and standard_readable=false")
	}

	// Bank Basis + item code/name MUST remain visible; Standard Basis definitions, source anchors,
	// source_knowledge_ids, and correspondences MUST be absent (fail-closed Q-C).
	if !strings.Contains(res.Output, "明细科目编号") || !strings.Contains(res.Output, "ods_bill_discount.gl_sub_acct_no") {
		t.Fatalf("expected item name and Bank Basis mapping to remain visible, got:\n%s", res.Output)
	}
	rawJSON, _ := json.Marshal(res.Data)
	for _, secret := range []string{
		"最末级明细会计科目编号",
		"按财政部会计科目",
		"doc-east5-spec",
		"一表通要求报送二级科目",
		"全行对公信贷业务分户明细",
	} {
		if strings.Contains(res.Output, secret) || strings.Contains(string(rawJSON), secret) {
			t.Fatalf("Q-C violation: unreadable Standard Basis field %q leaked into output/data", secret)
		}
	}
}

func TestGetReportingBasis_RejectsOutOfScopeTableID(t *testing.T) {
	ver, tbl, items, _, _, _ := newTestBasisFixture()
	tbl.KnowledgeBaseID = "kb-other-std"

	repo := &fakeReportingBasisRepo{
		getTableWithItemsFn: func(_ context.Context, _ string) (*types.ReportingTableWithItems, error) {
			return &types.ReportingTableWithItems{Version: ver, Table: tbl, Items: items}, nil
		},
		listBankBasisVersionsFn: func(_ context.Context, _, _ string) ([]*types.BankBasis, error) {
			return []*types.BankBasis{}, nil
		},
	}
	kbSvc := &fakeBasisKBService{
		kbs: map[string]*types.KnowledgeBase{
			"kb-bank-1": {
				ID:                   "kb-bank-1",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
		},
	}
	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-bank-1", TenantID: 10},
	}

	tool := NewGetReportingBasisTool(repo, kbSvc, targets)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"table_id":"tbl-dgxd"}`))
	if err == nil || res.Success {
		t.Fatalf("expected out-of-scope table_id to be rejected fail-closed, got res=%+v err=%v", res, err)
	}
	if strings.Contains(res.Error, "对公信贷分户账") {
		t.Fatalf("error message must not leak unauthorized table name: %q", res.Error)
	}
}

func TestGetReportingBasis_RejectsInvalidPeriodFormat(t *testing.T) {
	repo := &fakeReportingBasisRepo{}
	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1},
	}
	tool := NewGetReportingBasisTool(repo, nil, targets)

	res, err := tool.Execute(context.Background(), json.RawMessage(`{"table_id":"tbl-1","period":"2025/01/01"}`))
	if err == nil || res.Success {
		t.Fatalf("expected invalid period format to fail, got res=%+v err=%v", res, err)
	}
}

func TestGetReportingBasis_DraftOnlyReportsUnpublishedDraftHint(t *testing.T) {
	ver, tbl, items, _, _, _ := newTestBasisFixture()
	draft := &types.BankBasis{
		ID:               "bb-draft-v1",
		TenantID:         10,
		KnowledgeBaseID:  "kb-bank-1",
		ReportingTableID: tbl.ID,
		VersionNo:        1,
		Status:           types.BasisStatusDraft,
	}
	repo := &fakeReportingBasisRepo{
		getTableWithItemsFn: func(_ context.Context, _ string) (*types.ReportingTableWithItems, error) {
			return &types.ReportingTableWithItems{Version: ver, Table: tbl, Items: items}, nil
		},
		resolveBankBasisAtFn: func(_ context.Context, _, _ string, _ *time.Time) (*types.BankBasis, error) {
			return nil, repository.ErrBankBasisNotFound
		},
		listBankBasisVersionsFn: func(_ context.Context, kbID, tableID string) ([]*types.BankBasis, error) {
			if kbID == "kb-bank-1" && tableID == tbl.ID {
				return []*types.BankBasis{draft}, nil
			}
			return nil, nil
		},
	}
	kbSvc := &fakeBasisKBService{
		kbs: map[string]*types.KnowledgeBase{
			"kb-bank-1": {
				ID:                   "kb-bank-1",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleBank},
			},
			"kb-std": {
				ID:                   "kb-std",
				ReportingBasisConfig: &types.ReportingBasisConfig{Role: types.BasisRoleStandard},
			},
		},
	}
	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-bank-1", TenantID: 10},
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-std", TenantID: 10},
	}

	tool := NewGetReportingBasisTool(repo, kbSvc, targets)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"table_id":"tbl-dgxd"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected Success=true, got error=%q", res.Error)
	}
	if bbMap, _ := res.Data["bank_basis"].(map[string]interface{}); len(bbMap) != 0 {
		t.Fatalf("unpublished draft must not be returned as published bank_basis: %+v", bbMap)
	}
	if !strings.Contains(res.Output, "未发布的草稿 v1") {
		t.Fatalf("expected output to mention unpublished draft v1, got:\n%s", res.Output)
	}
}
