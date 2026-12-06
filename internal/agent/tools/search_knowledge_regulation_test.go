package tools

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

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
