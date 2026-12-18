package agent

import (
	"context"
	"testing"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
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
