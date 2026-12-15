package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

func newListDocumentsFixture() *ListDocumentsTool {
	updated := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	docs := []*types.Knowledge{
		{
			ID: "doc-a", KnowledgeBaseID: "kb-1", Title: "Alpha Guide", FileType: "pdf",
			ParseStatus: "completed", UpdatedAt: updated, Description: "First",
		},
		{
			ID: "doc-b", KnowledgeBaseID: "kb-1", Title: "Beta Notes", FileType: "md",
			ParseStatus: "completed", UpdatedAt: updated,
		},
		{
			ID: "doc-c", KnowledgeBaseID: "kb-1", Title: "Alpha Errata", FileType: "txt",
			ParseStatus: "failed", UpdatedAt: updated,
		},
	}
	service := &readDocKnowledgeService{
		docs:  map[string]*types.Knowledge{"doc-a": docs[0], "doc-b": docs[1], "doc-c": docs[2]},
		pages: map[string]*types.PageResult{"kb-1": {Data: docs}},
	}
	return NewListDocumentsTool(service, types.SearchTargets{{
		Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 7,
	}})
}

func TestListDocumentsRequiresKnowledgeBaseInScope(t *testing.T) {
	tool := newListDocumentsFixture()
	res, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err == nil || res.Success {
		t.Fatalf("missing kb: res=%+v err=%v", res, err)
	}
	res, err = tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-9"}`))
	if err == nil || res.Success {
		t.Fatalf("out-of-scope kb: res=%+v err=%v", res, err)
	}
}

func TestListDocumentsRendersRowsForModelAndUI(t *testing.T) {
	tool := newListDocumentsFixture()
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-1","page_size":2}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	rows, _ := res.Data["documents"].([]map[string]interface{})
	if len(rows) != 2 || rows[0]["knowledge_id"] != "doc-a" || rows[0]["is_faq"] != false {
		t.Fatalf("rows = %+v", rows)
	}
	if res.Data["display_type"] != "document_info" || res.Data["total_docs"] != int64(3) || res.Data["page"] != 1 {
		t.Fatalf("data = %+v", res.Data)
	}
	if res.Data["next_page"] != 2 {
		t.Fatalf("3 documents at page_size 2 must advertise page 2: %+v", res.Data)
	}
	if !strings.Contains(res.Output, `<documents knowledge_base_id="kb-1" total="3" page="1" page_size="2">`) ||
		!strings.Contains(res.Output, `updated_at="2026-03-04"`) ||
		!strings.Contains(res.Output, ">First</document>") {
		t.Fatalf("output = %s", res.Output)
	}
}

func TestListDocumentsKeywordFilterAndEmptyStatement(t *testing.T) {
	tool := newListDocumentsFixture()
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-1","keyword":"alpha"}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	rows, _ := res.Data["documents"].([]map[string]interface{})
	if len(rows) != 2 || res.Data["keyword"] != "alpha" {
		t.Fatalf("keyword filter rows = %+v data=%+v", rows, res.Data)
	}
	res, err = tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-1","keyword":"zzz"}`))
	if err != nil || !res.Success || !strings.Contains(res.Output, `No documents matching "zzz"`) {
		t.Fatalf("empty keyword result: res=%+v err=%v", res, err)
	}
}

func TestListDocumentsPinnedDocumentsPageAndCountOnlyInScope(t *testing.T) {
	tool := newListDocumentsFixture()
	tool.searchTargets = types.SearchTargets{{
		Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "kb-1", TenantID: 7,
		KnowledgeIDs: []string{"doc-b", "doc-c"},
	}}
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-1","page_size":1}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	rows, _ := res.Data["documents"].([]map[string]interface{})
	if len(rows) != 1 || res.Data["total_docs"] != int64(2) || res.Data["next_page"] != 2 {
		t.Fatalf("pinned scope must be counted and paged by itself: rows=%+v data=%+v", rows, res.Data)
	}

	res, _ = tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-1","page_size":1,"page":2}`))
	second, _ := res.Data["documents"].([]map[string]interface{})
	if len(second) != 1 || second[0]["knowledge_id"] == rows[0]["knowledge_id"] {
		t.Fatalf("page 2 must hold the other pinned document: %+v", second)
	}
	if _, ok := res.Data["next_page"]; ok {
		t.Fatalf("no page after the last pinned document: %+v", res.Data)
	}

	res, _ = tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-1","keyword":"beta"}`))
	filtered, _ := res.Data["documents"].([]map[string]interface{})
	if len(filtered) != 1 || filtered[0]["knowledge_id"] != "doc-b" || res.Data["total_docs"] != int64(1) {
		t.Fatalf("keyword applies to pinned documents: %+v data=%+v", filtered, res.Data)
	}
}

func TestListDocumentsTagScopeIsPushedIntoTheQuery(t *testing.T) {
	tool := newListDocumentsFixture()
	service := tool.knowledgeService.(*readDocKnowledgeService)
	service.tags = map[string][]*types.KnowledgeTag{
		"doc-a": {testKnowledgeTag("tag-x")},
		"doc-c": {testKnowledgeTag("tag-x")},
	}
	tool.searchTargets = types.SearchTargets{{
		Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 7, TagIDs: []string{"tag-x"},
	}}
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-1","page_size":1}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if res.Data["total_docs"] != int64(2) || res.Data["next_page"] != 2 {
		t.Fatalf("tag scope total must count tagged documents only: %+v", res.Data)
	}
	last := service.listFilters[len(service.listFilters)-1]
	if len(last.TagIDs) != 1 || last.TagIDs[0] != "tag-x" {
		t.Fatalf("tag scope must reach the database filter: %+v", last)
	}
}

func TestListDocumentsUnionOfPinnedDocumentsAndTags(t *testing.T) {
	tool := newListDocumentsFixture()
	service := tool.knowledgeService.(*readDocKnowledgeService)
	service.tags = map[string][]*types.KnowledgeTag{"doc-c": {testKnowledgeTag("tag-x")}}
	tool.searchTargets = types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "kb-1", TenantID: 7, KnowledgeIDs: []string{"doc-a"}},
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 7, TagIDs: []string{"tag-x"}},
	}
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-1"}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	rows, _ := res.Data["documents"].([]map[string]interface{})
	got := make([]string, 0, len(rows))
	for _, r := range rows {
		got = append(got, r["knowledge_id"].(string))
	}
	if strings.Join(got, ",") != "doc-a,doc-c" && strings.Join(got, ",") != "doc-c,doc-a" {
		t.Fatalf("union = %v", got)
	}
	if res.Data["total_docs"] != int64(2) {
		t.Fatalf("union total = %+v", res.Data)
	}
}

func TestListDocumentsRegulationFilterExcludesAtQueryLevelWithoutPaginationHoles(t *testing.T) {
	updated := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	docs := []*types.Knowledge{
		{ID: "doc-eff-1", KnowledgeBaseID: "kb-1", Title: "现行办法一", EffectivenessStatus: effStatusPtr(types.EffectivenessEffective), BusinessLines: types.StringSliceJSON{"信贷"}, UpdatedAt: updated, CreatedAt: updated.Add(5 * time.Minute)},
		{ID: "doc-rep-1", KnowledgeBaseID: "kb-1", Title: "已废止办法", EffectivenessStatus: effStatusPtr(types.EffectivenessRepealed), BusinessLines: types.StringSliceJSON{"信贷"}, UpdatedAt: updated, CreatedAt: updated.Add(4 * time.Minute)},
		{ID: "doc-fut-1", KnowledgeBaseID: "kb-1", Title: "未生效办法", EffectivenessStatus: effStatusPtr(types.EffectivenessNotYetEffective), BusinessLines: types.StringSliceJSON{"支付结算"}, UpdatedAt: updated, CreatedAt: updated.Add(3 * time.Minute)},
		{ID: "doc-amd-1", KnowledgeBaseID: "kb-1", Title: "修订办法二", EffectivenessStatus: effStatusPtr(types.EffectivenessPartiallyAmended), BusinessLines: types.StringSliceJSON{"支付结算"}, UpdatedAt: updated, CreatedAt: updated.Add(2 * time.Minute)},
		{ID: "doc-null-1", KnowledgeBaseID: "kb-1", Title: "普通手册三", UpdatedAt: updated, CreatedAt: updated.Add(1 * time.Minute)},
	}
	service := &readDocKnowledgeService{
		docs: map[string]*types.Knowledge{
			"doc-eff-1":  docs[0],
			"doc-rep-1":  docs[1],
			"doc-fut-1":  docs[2],
			"doc-amd-1":  docs[3],
			"doc-null-1": docs[4],
		},
		pages: map[string]*types.PageResult{"kb-1": {Data: docs}},
	}
	targets := types.SearchTargets{{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 7}}

	t.Run("default exclusion keeps full contiguous pages and pushes filter to DB query", func(t *testing.T) {
		tool := NewListDocumentsTool(service, targets).WithRegulationFilter(nil)
		p1, err := tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-1","page":1,"page_size":2}`))
		if err != nil || !p1.Success {
			t.Fatalf("p1=%+v err=%v", p1, err)
		}
		if p1.Data["total_docs"] != int64(3) || p1.Data["next_page"] != 2 {
			t.Fatalf("expected total=3 next_page=2 (no holes), got %+v", p1.Data)
		}
		rows1 := p1.Data["documents"].([]map[string]interface{})
		if len(rows1) != 2 || rows1[0]["knowledge_id"] != "doc-eff-1" || rows1[1]["knowledge_id"] != "doc-amd-1" {
			t.Fatalf("page 1 must fill 2 valid docs without holes, got %+v", rows1)
		}
		lastFilter := service.listFilters[len(service.listFilters)-1]
		if lastFilter.RegulationFilter == nil {
			t.Fatal("expected RegulationFilter to be pushed down into KnowledgeListFilter")
		}

		p2, err := tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-1","page":2,"page_size":2}`))
		if err != nil || !p2.Success {
			t.Fatalf("p2=%+v err=%v", p2, err)
		}
		rows2 := p2.Data["documents"].([]map[string]interface{})
		if len(rows2) != 1 || rows2[0]["knowledge_id"] != "doc-null-1" {
			t.Fatalf("page 2 = %+v, want [doc-null-1]", rows2)
		}
		if _, hasNext := p2.Data["next_page"]; hasNext {
			t.Fatalf("unexpected next_page on last page: %+v", p2.Data)
		}
	})

	t.Run("opt-in include_repealed and explicit business_lines filter", func(t *testing.T) {
		tool := NewListDocumentsTool(service, targets).WithRegulationFilter(&types.RegulationFilter{
			IncludeRepealed: true,
			BusinessLines:   []string{"信贷"},
		})
		res, err := tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-1","page_size":10}`))
		if err != nil || !res.Success {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		if res.Data["total_docs"] != int64(2) {
			t.Fatalf("expected 2 credit docs (effective + opted-in repealed), got %+v", res.Data)
		}
	})

	t.Run("pinned explicit documents also exclude repealed before pagination", func(t *testing.T) {
		pinnedTargets := types.SearchTargets{{
			Type:            types.SearchTargetTypeKnowledge,
			KnowledgeBaseID: "kb-1",
			TenantID:        7,
			KnowledgeIDs:    []string{"doc-eff-1", "doc-rep-1", "doc-amd-1"},
		}}
		tool := NewListDocumentsTool(service, pinnedTargets).WithRegulationFilter(nil)
		res, err := tool.Execute(context.Background(), json.RawMessage(`{"knowledge_base_id":"kb-1","page":1,"page_size":2}`))
		if err != nil || !res.Success {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		if res.Data["total_docs"] != int64(2) {
			t.Fatalf("expected pinned total=2 (repealed excluded), got %+v", res.Data)
		}
		rows := res.Data["documents"].([]map[string]interface{})
		if len(rows) != 2 {
			t.Fatalf("expected 2 rows on page 1 without holes, got %+v", rows)
		}
	})
}
