package service

import (
	"context"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingAgentRegKBService struct {
	interfaces.KnowledgeBaseService
	mu     sync.Mutex
	calls  []types.SearchParams
	result []*types.SearchResult
}

func (s *recordingAgentRegKBService) GetKnowledgeBasesByIDsOnly(
	_ context.Context, ids []string,
) ([]*types.KnowledgeBase, error) {
	out := make([]*types.KnowledgeBase, 0, len(ids))
	for _, id := range ids {
		out = append(out, &types.KnowledgeBase{
			ID:               id,
			TenantID:         1,
			Type:             types.KnowledgeBaseTypeDocument,
			EmbeddingModelID: "emb-1",
			IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
		})
	}
	return out, nil
}

func (s *recordingAgentRegKBService) ResolveEmbeddingModelKeys(
	_ context.Context, kbs []*types.KnowledgeBase,
) map[string]string {
	keys := make(map[string]string, len(kbs))
	for _, kb := range kbs {
		keys[kb.ID] = "emb-key-1"
	}
	return keys
}

func (s *recordingAgentRegKBService) GetQueryEmbedding(
	_ context.Context, _ string, _ string,
) ([]float32, error) {
	return []float32{0.1, 0.2}, nil
}

func (s *recordingAgentRegKBService) HybridSearch(
	_ context.Context, _ string, params types.SearchParams,
) ([]*types.SearchResult, error) {
	s.mu.Lock()
	s.calls = append(s.calls, params)
	s.mu.Unlock()
	return s.result, nil
}

type reviewModeAgentChatModel struct {
	mu           sync.Mutex
	systemPrompt string
	calls        int
}

func (m *reviewModeAgentChatModel) Chat(context.Context, []chat.Message, *chat.ChatOptions) (*types.ChatResponse, error) {
	return &types.ChatResponse{Content: "ok"}, nil
}

func (m *reviewModeAgentChatModel) ChatStream(
	_ context.Context, messages []chat.Message, _ *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	if len(messages) > 0 && messages[0].Role == "system" && m.systemPrompt == "" {
		m.systemPrompt = messages[0].Content
	}
	ch := make(chan types.StreamResponse, 1)
	if m.calls == 1 {
		ch <- types.StreamResponse{
			ResponseType: types.ResponseTypeToolCall,
			ToolCalls: []types.LLMToolCall{
				{
					ID:   "call-1",
					Type: "function",
					Function: types.FunctionCall{
						Name:      tools.ToolSearchKnowledge,
						Arguments: `{"query":"备付金比例要求"}`,
					},
				},
			},
			Done:         true,
			FinishReason: "tool_calls",
		}
	} else {
		ch <- types.StreamResponse{
			ResponseType: types.ResponseTypeAnswer,
			Content:      "## 意图拆解\n核验要求。\n\n## 适用法规\n办法<ref id=\"chunk://1\"/>\n\n## 冲突排查\n未发现条款冲突。\n\n## 规则校验\n符合规定<ref id=\"chunk://1\"/>\n\n## 结论\n合规<ref id=\"chunk://1\"/>",
			Done:         true,
			FinishReason: "stop",
		}
	}
	close(ch)
	return ch, nil
}

func (*reviewModeAgentChatModel) GetModelName() string { return "review-model" }
func (*reviewModeAgentChatModel) GetModelID() string   { return "review-model" }

func TestBuildAgentConfigAndResumableRequestPropagateRegulationFields(t *testing.T) {
	filter := &types.RegulationFilter{
		IncludeRepealed:        true,
		IncludeNotYetEffective: false,
		DocNumbers:             []string{"银发〔2021〕1号"},
		EffectiveFrom:          "2021-01-01",
		BusinessLines:          []string{"支付结算"},
	}

	svc := &sessionService{
		cfg:                   &config.Config{},
		webSearchProviderRepo: &sharedAgentWebSearchRepo{},
	}
	req := &types.QARequest{
		Session: &types.Session{ID: "sess-1", TenantID: 1},
		CustomAgent: &types.CustomAgent{
			ID:       "agent-1",
			TenantID: 1,
			Config: types.CustomAgentConfig{
				AgentMode:       types.AgentModeSmartReasoning,
				KBSelectionMode: "none",
				AllowedTools:    []string{tools.ToolSearchKnowledge},
			},
		},
		RegulationFilter: filter,
		ReviewMode:       true,
	}

	agentCfg, err := svc.buildAgentConfig(context.Background(), req, &types.Tenant{ID: 1}, 1)
	require.NoError(t, err)
	assert.True(t, agentCfg.ReviewMode)
	require.NotNil(t, agentCfg.RegulationFilter)
	assert.Equal(t, filter, agentCfg.RegulationFilter)

	resumable := resumableAgentRequest(context.Background(), req)
	assert.True(t, resumable.ReviewMode)
	require.NotNil(t, resumable.RegulationFilter)
	assert.Equal(t, filter, resumable.RegulationFilter)

	// Defensive copy check: mutating req.RegulationFilter must not mutate built config or snapshot.
	filter.DocNumbers[0] = "mutated"
	assert.Equal(t, []string{"银发〔2021〕1号"}, agentCfg.RegulationFilter.DocNumbers)
	assert.Equal(t, []string{"银发〔2021〕1号"}, resumable.RegulationFilter.DocNumbers)
}

func TestCreateAgentEngineWiresReviewModeAndRegulationFilter(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	filter := &types.RegulationFilter{
		IncludeRepealed: true,
		DocNumbers:      []string{"银发〔2021〕1号"},
		BusinessLines:   []string{"支付结算"},
	}

	kbSvc := &recordingAgentRegKBService{
		result: []*types.SearchResult{
			{
				ID:              "chunk-reg-1",
				KnowledgeID:     "doc-reg-1",
				KnowledgeBaseID: "kb-1",
				KnowledgeTitle:  "备付金存管办法",
				ChunkIndex:      1,
				ChunkType:       string(types.ChunkTypeText),
				Content:         "第十条 备付金集中存管。",
				Score:           0.95,
				ClauseKey:       "a10",
				ClauseLabel:     "第十条",
			},
		},
	}
	chatModel := &reviewModeAgentChatModel{}
	agentSvc := &agentService{
		knowledgeBaseService: kbSvc,
		knowledgeService:     &fakeAgentKnowledgeService{},
	}

	cfg := &types.AgentConfig{
		MaxIterations:    4,
		AllowedTools:     []string{tools.ToolSearchKnowledge},
		KnowledgeBases:   []string{"kb-1"},
		SearchTargets:    types.SearchTargets{{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1}},
		RegulationFilter: filter,
		ReviewMode:       true,
	}

	engine, err := agentSvc.CreateAgentEngine(ctx, cfg, chatModel, nil, nil, "sess-1", "msg-1")
	require.NoError(t, err)

	state, err := engine.Execute(ctx, "sess-1", "msg-1", "备付金比例要求", nil)
	require.NoError(t, err)
	require.True(t, state.IsComplete)

	// 1. Agent system prompt received all 5 Review Mode section headings.
	for _, heading := range regulation.ReviewModeSectionHeadings {
		assert.Contains(t, chatModel.systemPrompt, heading)
	}

	// 2. search_knowledge forwarded RegulationFilter into HybridSearch.
	require.Len(t, kbSvc.calls, 1)
	require.NotNil(t, kbSvc.calls[0].RegulationFilter)
	assert.Equal(t, filter, kbSvc.calls[0].RegulationFilter)

	// 3. Final answer expanded <ref id="chunk://1"/> with clause_key and clause_label.
	wantTag := `<kb doc="备付金存管办法" chunk_id="chunk-reg-1" kb_id="kb-1" clause_key="a10" clause_label="第十条" />`
	assert.Contains(t, state.FinalAnswer, wantTag)
}
