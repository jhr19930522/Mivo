package agent

import (
	"context"
	"testing"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlanPrefetchQueries_ComparativeAndRegulatoryCodes(t *testing.T) {
	t.Run("comparative cross-system regulatory query fans out both sides", func(t *testing.T) {
		plan := planPrefetchQueries("金数非同业单位存款和A1411的单位存款范围一样吗", true)
		require.Len(t, plan.Searches, 3)
		assert.Equal(t, agenttools.SearchModeHybrid, plan.Searches[0].Mode)
		assert.Contains(t, plan.Searches[0].Query, "金融基础数据")
		assert.Contains(t, plan.Searches[1].Query, "金融基础数据")
		assert.Contains(t, plan.Searches[2].Query, "A1411")
		assert.Equal(t, []string{"A1411"}, plan.ExtractedCode)
		// Cross-system comparison must not filter structured basis to a single system.
		assert.Empty(t, plan.BasisSystem)
		assert.NotEmpty(t, plan.BasisQuery)
	})

	t.Run("non-comparative query with indicator code adds parallel keyword lookup", func(t *testing.T) {
		plan := planPrefetchQueries("一表通表7.7中33628指标怎么报送？", true)
		require.Len(t, plan.Searches, 2)
		assert.Equal(t, agenttools.SearchModeHybrid, plan.Searches[0].Mode)
		assert.Equal(t, agenttools.SearchModeKeyword, plan.Searches[1].Mode)
		assert.Contains(t, plan.Searches[1].Query, "33628")
		assert.Equal(t, string(types.SystemCodeOneTable), plan.BasisSystem)
	})

	t.Run("short greeting skips prefetch", func(t *testing.T) {
		plan := planPrefetchQueries("你好", true)
		assert.Empty(t, plan.Searches)
		assert.Empty(t, plan.BasisQuery)
	})
}

func TestAgentEnginePrefetchEnablesSingleCallCitedAnswer(t *testing.T) {
	model := &mockChat{
		responses: []mockResponse{
			{
				chunks: []types.StreamResponse{
					{
						ResponseType: types.ResponseTypeAnswer,
						Content:      "## 结论\n需依法报批<ref id=\"chunk://1\"/>。",
						Done:         true,
						FinishReason: "stop",
					},
				},
			},
		},
	}

	engine := newTestEngine(t, model, func(cfg *types.AgentConfig) {
		cfg.ReviewMode = true
		cfg.PrefetchEnabled = true
	})
	engine.knowledgeBasesInfo = []*KnowledgeBaseInfo{{ID: "kb-reg-1", Name: "监管制度库"}}
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.toolRegistry.RegisterTool(newStubRegulationSearchTool())

	state, err := engine.Execute(context.Background(), "sess-prefetch", "msg-prefetch", "外资银行设立分行有何要求？", []chat.Message{})
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	// Answered in a SINGLE LLM call using prefetched evidence!
	require.Len(t, model.calls, 1)

	// User turn sent to LLM must include prefetched evidence with chunk://1.
	lastMsg := model.calls[0][len(model.calls[0])-1]
	assert.Equal(t, "user", lastMsg.Role)
	assert.Contains(t, lastMsg.Content, "<prefetched_evidence>")
	assert.Contains(t, lastMsg.Content, `id="chunk://1"`)
	assert.Contains(t, lastMsg.Content, `clause_key="a20.k2"`)

	// Citation expanded to canonical <kb ... clause_key="a20.k2" clause_label="第二十条第二款" />.
	wantTag := `<kb doc="外资银行管理条例实施细则" chunk_id="chunk-reg-1" kb_id="kb-reg-1" clause_key="a20.k2" clause_label="第二十条第二款" />`
	assert.Contains(t, state.FinalAnswer, wantTag)
	require.Len(t, state.KnowledgeRefs, 1)
	assert.Equal(t, "chunk-reg-1", state.KnowledgeRefs[0].ID)
}

func TestCollectStepKnowledgeRefs_AppendsAndEmitsCumulativeRefs(t *testing.T) {
	bus := event.NewEventBus()
	var emitted []event.AgentReferencesData
	bus.On(event.EventAgentReferences, func(_ context.Context, evt event.Event) error {
		if data, ok := evt.Data.(event.AgentReferencesData); ok {
			emitted = append(emitted, data)
		}
		return nil
	})

	engine := &AgentEngine{eventBus: bus}
	state := &types.AgentState{
		KnowledgeRefs: []*types.SearchResult{
			{
				ID:             "chunk-prefetch",
				KnowledgeID:    "doc-1",
				KnowledgeTitle: "Prefetched Doc",
			},
		},
	}

	toolCalls := []types.ToolCall{
		{
			Name: agenttools.ToolSearchKnowledge,
			Result: &types.ToolResult{
				Success: true,
				Data: map[string]interface{}{
					"display_type": "search_results",
					"results": []map[string]interface{}{
						{
							// Existing chunk missing filename/locators should be enriched.
							"chunk_id":           "chunk-prefetch",
							"knowledge_id":       "doc-1",
							"knowledge_base_id":  "kb-1",
							"knowledge_title":    "Prefetched Doc",
							"knowledge_filename": "prefetched.pdf",
							"score":              0.91,
						},
						{
							"chunk_id":           "chunk-react-1",
							"knowledge_id":       "doc-2",
							"knowledge_base_id":  "kb-1",
							"knowledge_title":    "ReAct Doc",
							"knowledge_filename": "react.pdf",
							"clause_key":         "s2",
							"clause_label":       "二、存量同业存款",
							"content":            "react content",
							"chunk_index":        3,
							"score":              0.85,
						},
						{
							"faq_id":          "faq-react-1",
							"knowledge_id":    "doc-faq",
							"knowledge_base_id": "kb-faq",
							"knowledge_title": "FAQ Entry",
							"chunk_type":      "faq",
							"content":         "faq answer",
							"index":           1,
						},
					},
				},
			},
		},
		{
			Name: agenttools.ToolReadDocument,
			Result: &types.ToolResult{
				Success: true,
				Data: map[string]interface{}{
					"display_type":      "knowledge_chunks_list",
					"knowledge_id":      "doc-3",
					"knowledge_base_id": "kb-1",
					"knowledge_title":   "Read Doc",
					"document": map[string]interface{}{
						"knowledge_id": "doc-3",
						"file_name":    "A1411_2010.xls",
					},
					"chunks": []map[string]interface{}{
						{
							"chunk_id":    "chunk-read-1",
							"chunk_index": 0,
							"chunk_type":  "text",
							"content":     "cell data",
						},
					},
				},
			},
		},
		{
			Name: agenttools.ToolSearchKnowledge,
			Result: &types.ToolResult{
				Success: false,
				Data: map[string]interface{}{
					"display_type": "search_results",
					"results": []map[string]interface{}{
						{"chunk_id": "ignored-failed", "knowledge_id": "doc-x"},
					},
				},
			},
		},
	}

	engine.collectStepKnowledgeRefs(context.Background(), state, toolCalls, "sess-1")
	require.Len(t, state.KnowledgeRefs, 4)
	assert.Equal(t, "prefetched.pdf", state.KnowledgeRefs[0].KnowledgeFilename)
	assert.Equal(t, "chunk-react-1", state.KnowledgeRefs[1].ID)
	assert.Equal(t, "二、存量同业存款", state.KnowledgeRefs[1].ClauseLabel)
	assert.Equal(t, "faq-react-1", state.KnowledgeRefs[2].ID)
	assert.Equal(t, "chunk-read-1", state.KnowledgeRefs[3].ID)
	assert.Equal(t, "A1411_2010.xls", state.KnowledgeRefs[3].KnowledgeFilename)

	require.Len(t, emitted, 1)
	require.Len(t, emitted[0].References, 4)

	// Calling again with identical chunks should not emit a duplicate event.
	engine.collectStepKnowledgeRefs(context.Background(), state, toolCalls[:1], "sess-1")
	assert.Len(t, emitted, 1)
}
