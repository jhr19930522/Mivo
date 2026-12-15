package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type regulationRecordingKBService struct {
	interfaces.KnowledgeBaseService
	mu      sync.Mutex
	calls   []types.SearchParams
	results []*types.SearchResult
}

func (s *regulationRecordingKBService) GetKnowledgeBasesByIDsOnly(
	_ context.Context, ids []string,
) ([]*types.KnowledgeBase, error) {
	out := make([]*types.KnowledgeBase, 0, len(ids))
	for _, id := range ids {
		out = append(out, &types.KnowledgeBase{
			ID:               id,
			Type:             types.KnowledgeBaseTypeDocument,
			EmbeddingModelID: "emb-1",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
			ExtractConfig: &types.ExtractConfig{
				Nodes: []*types.GraphNode{{Name: "备付金"}},
			},
		})
	}
	return out, nil
}

func (s *regulationRecordingKBService) GetKnowledgeBaseByIDOnly(
	_ context.Context, id string,
) (*types.KnowledgeBase, error) {
	return &types.KnowledgeBase{
		ID:               id,
		Type:             types.KnowledgeBaseTypeDocument,
		EmbeddingModelID: "emb-1",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
		ExtractConfig: &types.ExtractConfig{
			Nodes: []*types.GraphNode{{Name: "备付金"}},
		},
	}, nil
}

func (s *regulationRecordingKBService) ResolveEmbeddingModelKeys(
	_ context.Context, kbs []*types.KnowledgeBase,
) map[string]string {
	keys := make(map[string]string, len(kbs))
	for _, kb := range kbs {
		keys[kb.ID] = "emb-key-1"
	}
	return keys
}

func (s *regulationRecordingKBService) GetQueryEmbedding(
	_ context.Context, _ string, _ string,
) ([]float32, error) {
	return []float32{0.1, 0.2}, nil
}

func (s *regulationRecordingKBService) HybridSearch(
	_ context.Context, _ string, params types.SearchParams,
) ([]*types.SearchResult, error) {
	s.mu.Lock()
	s.calls = append(s.calls, params)
	s.mu.Unlock()
	return s.results, nil
}

func TestSearchKnowledgeToolForwardsRegulationFilterAndPreservesClauseCitations(t *testing.T) {
	filter := &types.RegulationFilter{
		IncludeRepealed: true,
		DocNumbers:      []string{"银发〔2021〕1号"},
		EffectiveFrom:   "2021-01-01",
		EffectiveTo:     "2026-12-31",
		BusinessLines:   []string{"支付结算"},
	}

	kbSvc := &regulationRecordingKBService{
		results: []*types.SearchResult{
			{
				ID:              "chunk-reg-1",
				KnowledgeID:     "doc-reg-1",
				KnowledgeBaseID: "kb-1",
				KnowledgeTitle:  "外资银行管理条例实施细则",
				ChunkIndex:      4,
				ChunkType:       string(types.ChunkTypeText),
				Content:         "应当按规定报批。",
				Score:           0.92,
				ClauseKey:       "a20.k2",
				ClauseLabel:     "第二十条第二款",
			},
		},
	}

	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1},
		{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "kb-2", TenantID: 1, KnowledgeIDs: []string{"doc-2"}},
	}

	tool := NewSearchKnowledgeTool(kbSvc, nil, nil, targets, nil, nil).
		WithRegulationFilter(filter)

	// Mutating caller's slice after WithRegulationFilter must not affect tool state.
	filter.DocNumbers[0] = "mutated"

	args, err := json.Marshal(SearchKnowledgeInput{Query: "备付金比例要求", Mode: SearchModeHybrid})
	require.NoError(t, err)

	res, err := tool.Execute(context.Background(), args)
	require.NoError(t, err)
	require.True(t, res.Success)

	// Both full-KB combined search and per-knowledge target search must receive the cloned filter.
	require.Len(t, kbSvc.calls, 2)
	for _, call := range kbSvc.calls {
		require.NotNil(t, call.RegulationFilter)
		assert.True(t, call.RegulationFilter.IncludeRepealed)
		assert.Equal(t, []string{"银发〔2021〕1号"}, call.RegulationFilter.DocNumbers)
		assert.Equal(t, "2021-01-01", call.RegulationFilter.EffectiveFrom)
		assert.Equal(t, "2026-12-31", call.RegulationFilter.EffectiveTo)
		assert.Equal(t, []string{"支付结算"}, call.RegulationFilter.BusinessLines)
	}

	// XML output and structured Data carry clause_key and clause_label.
	assert.Contains(t, res.Output, `clause_key="a20.k2"`)
	assert.Contains(t, res.Output, `clause_label="第二十条第二款"`)

	rows, ok := res.Data["results"].([]map[string]interface{})
	require.True(t, ok)
	require.Len(t, rows, 1)
	assert.Equal(t, "a20.k2", rows[0]["clause_key"])
	assert.Equal(t, "第二十条第二款", rows[0]["clause_label"])

	// Passing the ToolResult through modelcontext exposes clause attrs to the model
	// and expands <ref id="chunk://1"/> into canonical <kb ... clause_key="..." clause_label="..." />.
	reg := modelcontext.NewRegistry(true)
	modelOut := reg.ModelToolResultForTool(ToolSearchKnowledge, res)
	assert.Contains(t, modelOut, `clause_key="a20.k2"`)
	assert.Contains(t, modelOut, `clause_label="第二十条第二款"`)

	wantTag := `<kb doc="外资银行管理条例实施细则" chunk_id="chunk-reg-1" kb_id="kb-1" clause_key="a20.k2" clause_label="第二十条第二款" />`
	assert.Equal(t, "符合要求"+wantTag+"。", reg.DecodeOutputText(`符合要求<ref id="chunk://1"/>。`))
}

func TestQueryKnowledgeGraphToolForwardsRegulationFilterAndClauseMetadata(t *testing.T) {
	filter := &types.RegulationFilter{
		IncludeNotYetEffective: true,
		BusinessLines:          []string{"信贷"},
	}

	kbSvc := &regulationRecordingKBService{
		results: []*types.SearchResult{
			{
				ID:              "chunk-graph-1",
				KnowledgeID:     "doc-reg-1",
				KnowledgeBaseID: "kb-1",
				KnowledgeTitle:  "商业银行授信指引",
				ChunkIndex:      1,
				ChunkType:       string(types.ChunkTypeText),
				Content:         "第十条 授信集中度要求。",
				Score:           0.88,
				ClauseKey:       "a10",
				ClauseLabel:     "第十条",
			},
		},
	}

	tool := NewQueryKnowledgeGraphTool(kbSvc).WithRegulationFilter(filter)
	args, err := json.Marshal(QueryKnowledgeGraphInput{
		KnowledgeBaseIDs: []string{"kb-1"},
		Query:            "授信集中度",
	})
	require.NoError(t, err)

	res, err := tool.Execute(context.Background(), args)
	require.NoError(t, err)
	require.True(t, res.Success)

	require.Len(t, kbSvc.calls, 1)
	require.NotNil(t, kbSvc.calls[0].RegulationFilter)
	assert.True(t, kbSvc.calls[0].RegulationFilter.IncludeNotYetEffective)
	assert.Equal(t, []string{"信贷"}, kbSvc.calls[0].RegulationFilter.BusinessLines)

	rows, ok := res.Data["results"].([]map[string]interface{})
	require.True(t, ok)
	require.Len(t, rows, 1)
	assert.Equal(t, "a10", rows[0]["clause_key"])
	assert.Equal(t, "第十条", rows[0]["clause_label"])
}

type fakeClauseRelRepo struct {
	interfaces.ClauseRelationRepository
	relations []*types.ClauseRelation
}

func (r *fakeClauseRelRepo) ListActiveRelationsFromSources(
	_ context.Context, sources []types.ClauseRef,
) ([]*types.ClauseRelation, error) {
	refSet := make(map[string]bool, len(sources))
	for _, ref := range sources {
		refSet[ref.KnowledgeID+"#"+ref.ClauseKey] = true
	}
	var out []*types.ClauseRelation
	for _, rel := range r.relations {
		if rel == nil || !refSet[rel.SrcKnowledgeID+"#"+rel.SrcClauseKey] {
			continue
		}
		out = append(out, rel)
	}
	return out, nil
}

type fakeExpansionRegRepo struct {
	interfaces.RegulationRepository
	clauses map[string][]*types.RegulationClause // keyed by knowledgeID
	docs    map[string]*types.Knowledge
}

func (r *fakeExpansionRegRepo) ListExcludedKnowledgeIDs(
	_ context.Context, kbIDs []string, includeRepealed, includeNotYetEffective bool,
) ([]string, error) {
	kbSet := make(map[string]bool, len(kbIDs))
	for _, id := range kbIDs {
		kbSet[id] = true
	}
	var excluded []string
	for _, doc := range r.docs {
		if doc == nil || !kbSet[doc.KnowledgeBaseID] || doc.EffectivenessStatus == nil {
			continue
		}
		switch *doc.EffectivenessStatus {
		case types.EffectivenessRepealed:
			if !includeRepealed {
				excluded = append(excluded, doc.ID)
			}
		case types.EffectivenessNotYetEffective:
			if !includeNotYetEffective {
				excluded = append(excluded, doc.ID)
			}
		}
	}
	return excluded, nil
}

func (r *fakeExpansionRegRepo) GetClauseByKey(
	_ context.Context, knowledgeID, clauseKey string,
) (*types.RegulationClause, error) {
	for _, c := range r.clauses[knowledgeID] {
		if c != nil && c.ClauseKey == clauseKey {
			return c, nil
		}
	}
	return nil, fmt.Errorf("clause not found")
}

func (r *fakeExpansionRegRepo) ListClausesByKnowledge(
	_ context.Context, knowledgeID string,
) ([]*types.RegulationClause, error) {
	return r.clauses[knowledgeID], nil
}

type fakeExpansionKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	docs map[string]*types.Knowledge
}

func (r *fakeExpansionKnowledgeRepo) GetKnowledgeBatchByIDOnly(
	_ context.Context, ids []string,
) ([]*types.Knowledge, error) {
	out := make([]*types.Knowledge, 0, len(ids))
	for _, id := range ids {
		if d, ok := r.docs[id]; ok && d != nil {
			out = append(out, d)
		}
	}
	return out, nil
}

type fakeExpansionChunkRepo struct {
	interfaces.ChunkRepository
	byDoc map[string][]*types.Chunk
}

func (r *fakeExpansionChunkRepo) ListChunksByKnowledgeIDAndTypes(
	_ context.Context, _ uint64, knowledgeID string, _ []types.ChunkType,
) ([]*types.Chunk, error) {
	return r.byDoc[knowledgeID], nil
}

func (r *fakeExpansionChunkRepo) ListChunksByParentIDs(context.Context, uint64, []string) ([]*types.Chunk, error) {
	return nil, nil
}

type fakeExpansionChunkService struct {
	interfaces.ChunkService
	repo interfaces.ChunkRepository
}

func (s *fakeExpansionChunkService) GetRepository() interfaces.ChunkRepository { return s.repo }

func TestSearchKnowledgeToolExpandsRelatedClausesWithCapACLAndEffectiveness(t *testing.T) {
	strPtr := func(s string) *string { return &s }

	docs := map[string]*types.Knowledge{
		"doc-anchor": {
			ID: "doc-anchor", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "商业银行监管办法",
			ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
			EffectivenessStatus: effStatusPtr(types.EffectivenessEffective),
		},
		"doc-unauth": {
			ID: "doc-unauth", TenantID: 1, KnowledgeBaseID: "kb-secret", Title: "未授权空间制度",
			ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
			EffectivenessStatus: effStatusPtr(types.EffectivenessEffective),
		},
		"doc-repealed": {
			ID: "doc-repealed", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "已废止旧制度",
			ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
			EffectivenessStatus: effStatusPtr(types.EffectivenessRepealed),
		},
	}

	clauses := map[string][]*types.RegulationClause{
		"doc-anchor":   {},
		"doc-unauth":   {{KnowledgeID: "doc-unauth", KnowledgeBaseID: "kb-secret", TenantID: 1, ClauseKey: "a99", Label: "第九十九条"}},
		"doc-repealed": {{KnowledgeID: "doc-repealed", KnowledgeBaseID: "kb-1", TenantID: 1, ClauseKey: "a88", Label: "第八十八条"}},
	}
	chunksByDoc := map[string][]*types.Chunk{
		"doc-unauth": {
			{ID: "chunk-secret", TenantID: 1, KnowledgeID: "doc-unauth", KnowledgeBaseID: "kb-secret", ChunkIndex: 1, ChunkType: types.ChunkTypeText, IsEnabled: true, ClauseKey: "a99", Content: "机密条款内容"},
		},
		"doc-repealed": {
			{ID: "chunk-repealed", TenantID: 1, KnowledgeID: "doc-repealed", KnowledgeBaseID: "kb-1", ChunkIndex: 1, ChunkType: types.ChunkTypeText, IsEnabled: true, ClauseKey: "a88", Content: "旧办法条款内容"},
		},
	}

	// Create 7 authorized related clauses in doc-anchor (to verify hard cap of 5)
	// plus 1 unauthorized cross-Space edge and 1 repealed-doc edge.
	relations := []*types.ClauseRelation{
		{
			TenantID: 1, SrcKnowledgeID: "doc-anchor", SrcClauseKey: "a10",
			DstKnowledgeID: strPtr("doc-unauth"), DstClauseKey: strPtr("a99"),
			RelationType: types.ClauseRelationReferences, State: types.ClauseRelationStateActive,
		},
		{
			TenantID: 1, SrcKnowledgeID: "doc-anchor", SrcClauseKey: "a10",
			DstKnowledgeID: strPtr("doc-repealed"), DstClauseKey: strPtr("a88"),
			RelationType: types.ClauseRelationAmends, State: types.ClauseRelationStateActive,
		},
	}
	for i := 1; i <= 7; i++ {
		ck := fmt.Sprintf("a%d", 20+i)
		lbl := fmt.Sprintf("第二十%d条", i)
		clauses["doc-anchor"] = append(clauses["doc-anchor"], &types.RegulationClause{
			KnowledgeID: "doc-anchor", KnowledgeBaseID: "kb-1", TenantID: 1,
			ClauseKey: ck, Label: lbl,
		})
		chunksByDoc["doc-anchor"] = append(chunksByDoc["doc-anchor"], &types.Chunk{
			ID: fmt.Sprintf("chunk-rel-%d", i), TenantID: 1, KnowledgeID: "doc-anchor", KnowledgeBaseID: "kb-1",
			ChunkIndex: 10 + i, ChunkType: types.ChunkTypeText, IsEnabled: true,
			ClauseKey: ck, Content: fmt.Sprintf("关联条款 %s 正文。", lbl),
		})
		relations = append(relations, &types.ClauseRelation{
			TenantID: 1, SrcKnowledgeID: "doc-anchor", SrcClauseKey: "a10",
			DstKnowledgeID: strPtr("doc-anchor"), DstClauseKey: strPtr(ck),
			RelationType: types.ClauseRelationExceptionTo, State: types.ClauseRelationStateActive,
		})
	}

	kbSvc := &regulationRecordingKBService{
		results: []*types.SearchResult{
			{
				ID: "chunk-anchor", KnowledgeID: "doc-anchor", KnowledgeBaseID: "kb-1",
				KnowledgeTitle: "商业银行监管办法", ChunkIndex: 1, ChunkType: string(types.ChunkTypeText),
				Content: "第十条 资本充足率主条款。", Score: 0.95, ClauseKey: "a10", ClauseLabel: "第十条",
			},
		},
	}

	targets := types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1},
	}

	tool := NewSearchKnowledgeTool(
		kbSvc, nil, &fakeExpansionChunkService{repo: &fakeExpansionChunkRepo{byDoc: chunksByDoc}},
		targets, nil, nil,
	).WithClauseExpansion(
		&fakeClauseRelRepo{relations: relations},
		&fakeExpansionRegRepo{clauses: clauses, docs: docs},
		&fakeExpansionKnowledgeRepo{docs: docs},
	)

	args, err := json.Marshal(SearchKnowledgeInput{Query: "资本充足率要求", Mode: SearchModeHybrid})
	require.NoError(t, err)

	res, err := tool.Execute(context.Background(), args)
	require.NoError(t, err)
	require.True(t, res.Success)

	rows, ok := res.Data["results"].([]map[string]interface{})
	require.True(t, ok)
	// 1 anchor + at most 5 expanded related clauses = 6 total.
	require.Len(t, rows, 1+regulation.MaxExpandedRelatedClauses)
	assert.Equal(t, "chunk-anchor", rows[0]["chunk_id"])

	for _, row := range rows[1:] {
		assert.NotEqual(t, "doc-unauth", row["knowledge_id"], "unauthorized Space target must never be expanded")
		assert.NotEqual(t, "doc-repealed", row["knowledge_id"], "repealed document must never be expanded by default")
		assert.Equal(t, regulation.MetadataRelationContextValue, row["role"])
		assert.Equal(t, string(types.ClauseRelationExceptionTo), row["relation_type"])
		assert.NotEmpty(t, row["clause_label"])
	}
	assert.NotContains(t, res.Output, "机密条款内容")
	assert.NotContains(t, res.Output, "旧办法条款内容")
	assert.Contains(t, res.Output, `relation_type="exception_to"`)
}
