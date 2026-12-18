package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type fakeReportingBasisRepo struct {
	interfaces.ReportingBasisRepository

	listSystemTreeFn        func(ctx context.Context, kbIDs []string) ([]*types.ReportingSystemTreeNode, error)
	searchItemsFn           func(ctx context.Context, kbIDs []string, systemCode types.ReportingSystemCode, q string, limit int) ([]*types.ReportingItemSearchHit, error)
	getTableByNameOrCodeFn  func(ctx context.Context, kbIDs []string, systemCode types.ReportingSystemCode, nameOrCode string) (*types.ReportingTable, error)
	getTableWithItemsFn     func(ctx context.Context, tableID string) (*types.ReportingTableWithItems, error)
	getSystemVersionFn      func(ctx context.Context, id string) (*types.ReportingSystemVersion, error)
	listCorrespondencesFn   func(ctx context.Context, itemIDs []string) ([]*types.ReportingItemCorrespondence, error)
	resolveBankBasisAtFn    func(ctx context.Context, kbID, tableID string, period *time.Time) (*types.BankBasis, error)
	listBankBasisVersionsFn func(ctx context.Context, kbID, tableID string) ([]*types.BankBasis, error)
	getBankBasisMatrixFn    func(ctx context.Context, bankBasisID string) (*types.BankBasisMatrix, error)
}

func (f *fakeReportingBasisRepo) ListSystemTree(
	ctx context.Context,
	kbIDs []string,
) ([]*types.ReportingSystemTreeNode, error) {
	if f.listSystemTreeFn != nil {
		return f.listSystemTreeFn(ctx, kbIDs)
	}
	return []*types.ReportingSystemTreeNode{}, nil
}

func (f *fakeReportingBasisRepo) SearchItems(
	ctx context.Context,
	kbIDs []string,
	systemCode types.ReportingSystemCode,
	q string,
	limit int,
) ([]*types.ReportingItemSearchHit, error) {
	if f.searchItemsFn != nil {
		return f.searchItemsFn(ctx, kbIDs, systemCode, q, limit)
	}
	return []*types.ReportingItemSearchHit{}, nil
}

func (f *fakeReportingBasisRepo) GetTableByNameOrCode(
	ctx context.Context,
	kbIDs []string,
	systemCode types.ReportingSystemCode,
	nameOrCode string,
) (*types.ReportingTable, error) {
	if f.getTableByNameOrCodeFn != nil {
		return f.getTableByNameOrCodeFn(ctx, kbIDs, systemCode, nameOrCode)
	}
	return nil, repository.ErrReportingTableNotFound
}

func (f *fakeReportingBasisRepo) GetTableWithItems(
	ctx context.Context,
	tableID string,
) (*types.ReportingTableWithItems, error) {
	if f.getTableWithItemsFn != nil {
		return f.getTableWithItemsFn(ctx, tableID)
	}
	return nil, repository.ErrReportingTableNotFound
}

func (f *fakeReportingBasisRepo) GetSystemVersion(
	ctx context.Context,
	id string,
) (*types.ReportingSystemVersion, error) {
	if f.getSystemVersionFn != nil {
		return f.getSystemVersionFn(ctx, id)
	}
	return nil, repository.ErrReportingSystemVersionNotFound
}

func (f *fakeReportingBasisRepo) ListCorrespondencesForItems(
	ctx context.Context,
	itemIDs []string,
) ([]*types.ReportingItemCorrespondence, error) {
	if f.listCorrespondencesFn != nil {
		return f.listCorrespondencesFn(ctx, itemIDs)
	}
	return []*types.ReportingItemCorrespondence{}, nil
}

func (f *fakeReportingBasisRepo) ResolveBankBasisAt(
	ctx context.Context,
	kbID, tableID string,
	period *time.Time,
) (*types.BankBasis, error) {
	if f.resolveBankBasisAtFn != nil {
		return f.resolveBankBasisAtFn(ctx, kbID, tableID, period)
	}
	return nil, repository.ErrBankBasisNotFound
}

func (f *fakeReportingBasisRepo) ListBankBasisVersions(
	ctx context.Context,
	kbID, tableID string,
) ([]*types.BankBasis, error) {
	if f.listBankBasisVersionsFn != nil {
		return f.listBankBasisVersionsFn(ctx, kbID, tableID)
	}
	return []*types.BankBasis{}, nil
}

func (f *fakeReportingBasisRepo) GetBankBasisMatrix(
	ctx context.Context,
	bankBasisID string,
) (*types.BankBasisMatrix, error) {
	if f.getBankBasisMatrixFn != nil {
		return f.getBankBasisMatrixFn(ctx, bankBasisID)
	}
	return nil, repository.ErrBankBasisNotFound
}

func TestSearchReportingItems_ScopesStrictlyToSearchTargetsAndClampsLimit(t *testing.T) {
	var capturedKBIDs []string
	var capturedSystem types.ReportingSystemCode
	var capturedQuery string
	var capturedLimit int

	repo := &fakeReportingBasisRepo{
		searchItemsFn: func(
			_ context.Context,
			kbIDs []string,
			systemCode types.ReportingSystemCode,
			q string,
			limit int,
		) ([]*types.ReportingItemSearchHit, error) {
			capturedKBIDs = append([]string(nil), kbIDs...)
			capturedSystem = systemCode
			capturedQuery = q
			capturedLimit = limit
			return []*types.ReportingItemSearchHit{
				{
					SystemCode:          types.SystemCodeEAST,
					SystemVersionID:     "ver-east5",
					VersionLabel:        "EAST5.0",
					TableID:             "tbl-dgxd",
					TableCode:           "DGXDFHZ",
					TableName:           "对公信贷分户账",
					ItemID:              "item-mxkmbh",
					ItemCode:            "MXKMBH",
					ItemName:            "明细科目编号",
					KnowledgeBaseID:     "kb-std-1",
					MatchedSegmentNames: []string{"票据贴现"},
				},
			}, nil
		},
	}

	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-bank-1", TenantID: 10},
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-std-1", TenantID: 10},
	}

	tool := NewSearchReportingItemsTool(repo, targets)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"明细科目编号","system":"EAST","limit":50}`))
	if err != nil {
		t.Fatalf("Execute returned unexpected error: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected Success=true, got error=%q", res.Error)
	}

	if len(capturedKBIDs) != 2 || capturedKBIDs[0] != "kb-bank-1" || capturedKBIDs[1] != "kb-std-1" {
		t.Fatalf("expected SearchItems to receive exact SearchTargets KB IDs, got %v", capturedKBIDs)
	}
	if capturedSystem != types.SystemCodeEAST {
		t.Fatalf("expected normalized system east, got %q", capturedSystem)
	}
	if capturedQuery != "明细科目编号" {
		t.Fatalf("expected query 明细科目编号, got %q", capturedQuery)
	}
	if capturedLimit != searchReportingItemsMaxLimit {
		t.Fatalf("expected limit clamped to %d, got %d", searchReportingItemsMaxLimit, capturedLimit)
	}

	if !strings.Contains(res.Output, "EAST5.0") ||
		!strings.Contains(res.Output, "对公信贷分户账") ||
		!strings.Contains(res.Output, "明细科目编号") ||
		!strings.Contains(res.Output, "票据贴现") ||
		!strings.Contains(res.Output, "tbl-dgxd") {
		t.Fatalf("expected Output to include version, table, item, table_id, and matched segment, got:\n%s", res.Output)
	}
	if strings.Contains(res.Output, "kb-bank-1") || strings.Contains(res.Output, "kb-std-1") {
		t.Fatalf("Output must not expose raw KB IDs, got:\n%s", res.Output)
	}
	if res.Data["display_type"] != "reporting_items_search" {
		t.Fatalf("unexpected display_type: %v", res.Data["display_type"])
	}
	if res.Data["count"] != 1 {
		t.Fatalf("expected count=1, got %v", res.Data["count"])
	}
}

func TestSearchReportingItems_FailClosedWithoutSearchTargets(t *testing.T) {
	called := false
	repo := &fakeReportingBasisRepo{
		searchItemsFn: func(_ context.Context, _ []string, _ types.ReportingSystemCode, _ string, _ int) ([]*types.ReportingItemSearchHit, error) {
			called = true
			return nil, nil
		},
	}

	tool := NewSearchReportingItemsTool(repo, nil)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"明细科目编号"}`))
	if err == nil || res.Success {
		t.Fatalf("expected fail-closed error when SearchTargets is empty, got res=%+v err=%v", res, err)
	}
	if called {
		t.Fatalf("repo.SearchItems must not be called when SearchTargets is empty")
	}
}

func TestSearchReportingItems_RejectsInvalidSystemAndEmptyQuery(t *testing.T) {
	repo := &fakeReportingBasisRepo{}
	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1},
	}
	tool := NewSearchReportingItemsTool(repo, targets)

	if res, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"   "}`)); err == nil || res.Success {
		t.Fatalf("expected empty query to fail, got res=%+v err=%v", res, err)
	}
	if res, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"贷款","system":"invalid_sys"}`)); err == nil || res.Success {
		t.Fatalf("expected invalid system to fail, got res=%+v err=%v", res, err)
	}
}

func TestSearchReportingItems_EmptyResultsReturnsSuccessMessage(t *testing.T) {
	repo := &fakeReportingBasisRepo{
		searchItemsFn: func(_ context.Context, _ []string, _ types.ReportingSystemCode, _ string, _ int) ([]*types.ReportingItemSearchHit, error) {
			return []*types.ReportingItemSearchHit{}, nil
		},
	}
	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1},
	}
	tool := NewSearchReportingItemsTool(repo, targets)

	res, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"不存在字段","system":"one_table"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected Success=true for empty search result")
	}
	if res.Data["count"] != 0 {
		t.Fatalf("expected count=0, got %v", res.Data["count"])
	}
	if !strings.Contains(res.Output, "一表通") {
		t.Fatalf("expected Chinese system label in empty message, got %q", res.Output)
	}
}

func TestSearchReportingItems_EmptyResultsReportsAvailableSystemsHint(t *testing.T) {
	repo := &fakeReportingBasisRepo{
		searchItemsFn: func(_ context.Context, _ []string, _ types.ReportingSystemCode, _ string, _ int) ([]*types.ReportingItemSearchHit, error) {
			return []*types.ReportingItemSearchHit{}, nil
		},
		listSystemTreeFn: func(_ context.Context, _ []string) ([]*types.ReportingSystemTreeNode, error) {
			return []*types.ReportingSystemTreeNode{
				{
					Version: &types.ReportingSystemVersion{
						ID:           "ver-ot2",
						SystemCode:   types.SystemCodeOneTable,
						VersionLabel: "一表通2.0",
					},
					Tables: []*types.ReportingTable{
						{ID: "t1", Name: "表1"},
						{ID: "t2", Name: "表2"},
					},
				},
			}, nil
		},
	}
	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1},
	}
	tool := NewSearchReportingItemsTool(repo, targets)

	res, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"同业存放","system":"r1104"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected Success=true")
	}
	if !strings.Contains(res.Output, "一表通（一表通2.0，共2张表）") {
		t.Fatalf("expected available systems hint in output, got %q", res.Output)
	}
	if !strings.Contains(res.Output, "search_knowledge") {
		t.Fatalf("expected fallback guidance to search_knowledge, got %q", res.Output)
	}
}
