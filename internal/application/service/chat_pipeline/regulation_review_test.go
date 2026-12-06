package chatpipeline

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingFilterKBService struct {
	interfaces.KnowledgeBaseService
	mu     sync.Mutex
	calls  []types.SearchParams
	result []*types.SearchResult
}

func (s *recordingFilterKBService) GetKnowledgeBasesByIDsOnly(_ context.Context, ids []string) ([]*types.KnowledgeBase, error) {
	out := make([]*types.KnowledgeBase, 0, len(ids))
	for _, id := range ids {
		out = append(out, &types.KnowledgeBase{ID: id, EmbeddingModelID: "emb-1"})
	}
	return out, nil
}

func (s *recordingFilterKBService) ResolveEmbeddingModelKeys(_ context.Context, kbs []*types.KnowledgeBase) map[string]string {
	keys := make(map[string]string, len(kbs))
	for _, kb := range kbs {
		keys[kb.ID] = "emb-key-1"
	}
	return keys
}

func (s *recordingFilterKBService) GetQueryEmbedding(_ context.Context, _ string, _ string) ([]float32, error) {
	return []float32{0.1, 0.2}, nil
}

func (s *recordingFilterKBService) HybridSearch(_ context.Context, _ string, params types.SearchParams) ([]*types.SearchResult, error) {
	s.mu.Lock()
	s.calls = append(s.calls, params)
	s.mu.Unlock()
	return s.result, nil
}

func TestPluginSearchForwardsRegulationFilterAcrossFullKBAndSingleTarget(t *testing.T) {
	filter := &types.RegulationFilter{
		IncludeRepealed: true,
		DocNumbers:      []string{"银发〔2021〕1号"},
		EffectiveFrom:   "2021-01-01",
		BusinessLines:   []string{"支付结算"},
	}

	kbSvc := &recordingFilterKBService{
		result: []*types.SearchResult{
			{ID: "chunk-1", KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1", Content: "条文内容", Score: 0.9},
		},
	}
	plugin := &PluginSearch{knowledgeBaseService: kbSvc}

	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query:            "备付金要求",
			EmbeddingTopK:    10,
			RegulationFilter: filter,
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1"},
				{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "kb-2", KnowledgeIDs: []string{"doc-2"}},
			},
		},
		PipelineState: types.PipelineState{
			RewriteQuery: "备付金要求",
		},
	}

	// Verify Clone preserves RegulationFilter and ReviewMode (used by PluginSearchParallel).
	cm.ReviewMode = true
	cloned := cm.Clone()
	require.NotNil(t, cloned.RegulationFilter)
	assert.Equal(t, filter, cloned.RegulationFilter)
	assert.True(t, cloned.ReviewMode)
	// Mutating clone's slice must not affect original.
	cloned.RegulationFilter.DocNumbers[0] = "mutated"
	assert.Equal(t, "银发〔2021〕1号", cm.RegulationFilter.DocNumbers[0])

	pluginErr := plugin.OnEvent(context.Background(), types.CHUNK_SEARCH, cm, func() *PluginError { return nil })
	require.Nil(t, pluginErr)
	require.Len(t, kbSvc.calls, 2)
	for _, call := range kbSvc.calls {
		require.NotNil(t, call.RegulationFilter)
		assert.Equal(t, filter, call.RegulationFilter)
	}
}

func TestPrepareMessagesWithModelContext_ReviewModeAndClauseCitations(t *testing.T) {
	rendered := `<context id="1" clause_key="a20.k2" clause_label="第二十条第二款">应当按规定报批。</context>`
	manage := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query:      "外资银行设立分行有何要求？",
			ReviewMode: true,
			SummaryConfig: types.SummaryConfig{
				Prompt: "基础系统提示词",
			},
		},
		PipelineState: types.PipelineState{
			RenderedContexts: rendered,
			UserContent:      "参考：\n" + rendered + "\n问题：外资银行设立分行有何要求？",
			MergeResult: []*types.SearchResult{
				{
					ID:              "chunk-reg-1",
					KnowledgeID:     "doc-reg-1",
					KnowledgeBaseID: "kb-reg-1",
					KnowledgeTitle:  "外资银行管理条例实施细则",
					ChunkIndex:      4,
					ChunkType:       "text",
					Content:         "应当按规定报批。",
					ClauseKey:       "a20.k2",
					ClauseLabel:     "第二十条第二款",
				},
			},
		},
	}

	messages, refs := prepareMessagesWithModelContext(context.Background(), manage)
	require.Len(t, messages, 2)

	// System prompt contains all 5 Review Mode section headings + citation rules.
	for _, heading := range regulation.ReviewModeSectionHeadings {
		assert.Contains(t, messages[0].Content, heading)
	}
	assert.Contains(t, messages[0].Content, `<ref id="chunk://N"/>`)

	// Rendered retrieval context exposes clause_key and clause_label to the Reasoning Model.
	assert.Contains(t, messages[1].Content, `clause_key="a20.k2"`)
	assert.Contains(t, messages[1].Content, `clause_label="第二十条第二款"`)

	// Expanding <ref id="chunk://1"/> yields canonical <kb ... clause_key="..." clause_label="..." />.
	wantTag := `<kb doc="外资银行管理条例实施细则" chunk_id="chunk-reg-1" kb_id="kb-reg-1" clause_key="a20.k2" clause_label="第二十条第二款" />`
	assert.Equal(t, "符合要求"+wantTag+"。", refs.DecodeOutputText(`符合要求<ref id="chunk://1"/>。`))

	stream := refs.StreamDecoder()
	streamed := stream.Feed(`符合要求<ref id="chunk:`) + stream.Feed(`//1"/>。`) + stream.Flush()
	assert.Equal(t, "符合要求"+wantTag+"。", streamed)
}

func TestPrepareMessagesWithModelContext_DefaultModeDoesNotInjectReviewPrompt(t *testing.T) {
	manage := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query:      "普通问答",
			ReviewMode: false,
			SummaryConfig: types.SummaryConfig{
				Prompt: "基础系统提示词",
			},
		},
		PipelineState: types.PipelineState{
			UserContent: "普通问答",
		},
	}

	messages, _ := prepareMessagesWithModelContext(context.Background(), manage)
	require.Len(t, messages, 2)
	for _, heading := range regulation.ReviewModeSectionHeadings {
		assert.NotContains(t, messages[0].Content, heading)
	}
}

func TestIntoChatMessageRendersOptionalClauseAttrs(t *testing.T) {
	next := func() *PluginError { return nil }
	plugin := &PluginIntoChatMessage{}

	t.Run("with clause metadata", func(t *testing.T) {
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				Query: "测试问题",
				SummaryConfig: types.SummaryConfig{
					ContextTemplate: "{{contexts}}\n{{query}}",
				},
			},
			PipelineState: types.PipelineState{
				MergeResult: []*types.SearchResult{
					{
						ID:          "c1",
						KnowledgeID: "d1",
						Content:     "第二十条正文",
						ClauseKey:   "a20",
						ClauseLabel: "第二十条",
					},
				},
			},
		}
		require.Nil(t, plugin.OnEvent(context.Background(), types.INTO_CHAT_MESSAGE, cm, next))
		assert.Contains(t, cm.RenderedContexts, `<context id="1" clause_key="a20" clause_label="第二十条">第二十条正文</context>`)
	})

	t.Run("without clause metadata keeps exact legacy tag", func(t *testing.T) {
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				Query: "测试问题",
				SummaryConfig: types.SummaryConfig{
					ContextTemplate: "{{contexts}}\n{{query}}",
				},
			},
			PipelineState: types.PipelineState{
				MergeResult: []*types.SearchResult{
					{
						ID:          "c1",
						KnowledgeID: "d1",
						Content:     "普通正文",
					},
				},
			},
		}
		require.Nil(t, plugin.OnEvent(context.Background(), types.INTO_CHAT_MESSAGE, cm, next))
		assert.Contains(t, cm.RenderedContexts, `<context id="1">普通正文</context>`)
	})
}

type stubClauseRepo struct {
	interfaces.RegulationRepository
	clauses map[string][]*types.RegulationClause
}

func (s *stubClauseRepo) ListClausesByKnowledge(_ context.Context, knowledgeID string) ([]*types.RegulationClause, error) {
	return s.clauses[knowledgeID], nil
}

type stubEntityGraphRepo struct {
	interfaces.RetrieveGraphRepository
	chunkIDs []string
}

func (s *stubEntityGraphRepo) SearchNode(_ context.Context, _ types.NameSpace, _ []string) (*types.GraphData, error) {
	return &types.GraphData{
		Node: []*types.GraphNode{{Name: "备付金", Chunks: s.chunkIDs}},
	}, nil
}

type stubEntityChunkRepo struct {
	interfaces.ChunkRepository
	chunks []*types.Chunk
}

func (s *stubEntityChunkRepo) ListChunksByIDOnly(_ context.Context, ids []string) ([]*types.Chunk, error) {
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var out []*types.Chunk
	for _, c := range s.chunks {
		if want[c.ID] {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *stubEntityChunkRepo) ListChunksByParentIDsOnly(_ context.Context, _ []string) ([]*types.Chunk, error) {
	return nil, nil
}

type stubEntityKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	docs []*types.Knowledge
}

func (s *stubEntityKnowledgeRepo) GetKnowledgeBatchByIDOnly(_ context.Context, ids []string) ([]*types.Knowledge, error) {
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var out []*types.Knowledge
	for _, d := range s.docs {
		if want[d.ID] {
			out = append(out, d)
		}
	}
	return out, nil
}

func TestPluginSearchEntityRespectsEffectivenessFilterAndPopulatesClauseKey(t *testing.T) {
	eff := types.EffectivenessEffective
	rep := types.EffectivenessRepealed
	fut := types.EffectivenessNotYetEffective
	d2021 := time.Date(2021, 3, 1, 0, 0, 0, 0, time.UTC)

	chunkRepo := &stubEntityChunkRepo{
		chunks: []*types.Chunk{
			{ID: "c-eff", KnowledgeID: "doc-eff", KnowledgeBaseID: "kb-1", Content: "有效条文", IsEnabled: true, ClauseKey: "a10"},
			{ID: "c-rep", KnowledgeID: "doc-rep", KnowledgeBaseID: "kb-1", Content: "废止条文", IsEnabled: true, ClauseKey: "a11"},
			{ID: "c-fut", KnowledgeID: "doc-fut", KnowledgeBaseID: "kb-1", Content: "未生效条文", IsEnabled: true, ClauseKey: "a12"},
			{ID: "c-plain", KnowledgeID: "doc-plain", KnowledgeBaseID: "kb-1", Content: "普通文档", IsEnabled: true},
		},
	}
	kgRepo := &stubEntityKnowledgeRepo{
		docs: []*types.Knowledge{
			{ID: "doc-eff", KnowledgeBaseID: "kb-1", Title: "现行办法", EffectiveDate: &d2021, EffectivenessStatus: &eff},
			{ID: "doc-rep", KnowledgeBaseID: "kb-1", Title: "废止办法", EffectivenessStatus: &rep},
			{ID: "doc-fut", KnowledgeBaseID: "kb-1", Title: "未生效办法", EffectivenessStatus: &fut},
			{ID: "doc-plain", KnowledgeBaseID: "kb-1", Title: "普通说明"},
		},
	}
	plugin := &PluginSearchEntity{
		graphRepo:     &stubEntityGraphRepo{chunkIDs: []string{"c-eff", "c-rep", "c-fut", "c-plain"}},
		chunkRepo:     chunkRepo,
		knowledgeRepo: kgRepo,
	}

	// Default filter excludes repealed & not_yet_effective, keeps effective & NULL status.
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1"}},
		},
		PipelineState: types.PipelineState{
			Entity:      []string{"备付金"},
			EntityKBIDs: []string{"kb-1"},
		},
	}
	require.Nil(t, plugin.OnEvent(context.Background(), types.ENTITY_SEARCH, cm, func() *PluginError { return nil }))
	require.Len(t, cm.SearchResult, 2)
	byID := map[string]*types.SearchResult{}
	for _, r := range cm.SearchResult {
		byID[r.ID] = r
	}
	require.Contains(t, byID, "c-eff")
	require.Contains(t, byID, "c-plain")
	assert.Equal(t, "a10", byID["c-eff"].ClauseKey)

	// Opting into IncludeRepealed returns c-rep as well.
	cmOptIn := cm.Clone()
	cmOptIn.SearchResult = nil
	cmOptIn.RegulationFilter = &types.RegulationFilter{IncludeRepealed: true}
	require.Nil(t, plugin.OnEvent(context.Background(), types.ENTITY_SEARCH, cmOptIn, func() *PluginError { return nil }))
	require.Len(t, cmOptIn.SearchResult, 3)
}

func TestAttachCitationSourcesPreservesAndHydratesPerChunkClauseMetadata(t *testing.T) {
	chunkRepo := &stubEntityChunkRepo{
		chunks: []*types.Chunk{
			{ID: "c1", KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1", ChunkIndex: 1, ChunkType: types.ChunkTypeText, Content: "第二十条内容", IsEnabled: true, ClauseKey: "a20"},
			{ID: "c2", KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1", ChunkIndex: 2, ChunkType: types.ChunkTypeText, Content: "第二十一条内容", IsEnabled: true, ClauseKey: "a21"},
		},
	}
	regRepo := &stubClauseRepo{
		clauses: map[string][]*types.RegulationClause{
			"doc-1": {
				{KnowledgeID: "doc-1", ClauseKey: "a20", Label: "第二十条"},
				{KnowledgeID: "doc-1", ClauseKey: "a21", Label: "第二十一条"},
			},
		},
	}
	merge := &PluginMerge{
		chunkRepo:      chunkRepo,
		regulationRepo: regRepo,
	}

	merged := &types.SearchResult{
		ID:               "c1",
		KnowledgeID:      "doc-1",
		KnowledgeBaseID:  "kb-1",
		KnowledgeTitle:   "管理办法",
		Content:          "第二十条内容\n\n第二十一条内容",
		SubChunkID:       []string{"c2"},
		ContentRewritten: true,
		ClauseKey:        "a20",
		ClauseLabel:      "第二十条",
	}
	merge.attachCitationSources(context.Background(), []*types.SearchResult{merged})

	require.Len(t, merged.CitationSources, 2)
	assert.Equal(t, "a20", merged.CitationSources[0].ClauseKey)
	assert.Equal(t, "第二十条", merged.CitationSources[0].ClauseLabel)
	assert.Equal(t, "a21", merged.CitationSources[1].ClauseKey)
	assert.Equal(t, "第二十一条", merged.CitationSources[1].ClauseLabel)
}
