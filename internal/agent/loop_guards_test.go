package agent

import (
	"path/filepath"
	"testing"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoopGuardsConsecutiveEmptyRetrievalNudge(t *testing.T) {
	emptyRead := types.ToolCall{
		Name: agenttools.ToolReadDocument,
		Result: &types.ToolResult{
			Success: true,
			Data: map[string]interface{}{
				"query":          "客户地区代码 境外",
				"match_count":    0,
				"fetched_chunks": 0,
			},
		},
	}
	emptySearch := types.ToolCall{
		Name: agenttools.ToolSearchKnowledge,
		Result: &types.ToolResult{
			Success: true,
			Data:    map[string]interface{}{"count": 0},
		},
	}
	hitRead := types.ToolCall{
		Name: agenttools.ToolReadDocument,
		Result: &types.ToolResult{
			Success: true,
			Data: map[string]interface{}{
				"query":          "C0013",
				"match_count":    2,
				"fetched_chunks": 4,
			},
		},
	}

	g := &loopGuards{}
	n, nudge := g.recordRetrievalRound([]types.ToolCall{emptyRead})
	assert.Equal(t, 1, n)
	assert.False(t, nudge)

	n, nudge = g.recordRetrievalRound([]types.ToolCall{emptySearch})
	assert.Equal(t, 2, n)
	assert.False(t, nudge)

	// 3rd consecutive empty retrieval round emits a single nudge.
	n, nudge = g.recordRetrievalRound([]types.ToolCall{emptyRead})
	assert.Equal(t, 3, n)
	assert.True(t, nudge)

	// Stay quiet on the 4th in the same streak.
	n, nudge = g.recordRetrievalRound([]types.ToolCall{emptyRead})
	assert.Equal(t, 4, n)
	assert.False(t, nudge)

	// A hit resets the streak cleanly.
	n, nudge = g.recordRetrievalRound([]types.ToolCall{emptyRead, hitRead})
	assert.Equal(t, 0, n)
	assert.False(t, nudge)

	// New streak of 3 nudges again.
	for i := 1; i <= 2; i++ {
		_, nudge = g.recordRetrievalRound([]types.ToolCall{emptyRead})
		assert.False(t, nudge)
	}
	n, nudge = g.recordRetrievalRound([]types.ToolCall{emptyRead})
	assert.Equal(t, 3, n)
	assert.True(t, nudge)
}

func TestLoopGuardsBudgetWrapUpNudgeFiresOnce(t *testing.T) {
	g := &loopGuards{}
	// Unlimited loops never fire.
	_, nudge := g.shouldNudgeBudgetWrapUp(10, -1, true)
	assert.False(t, nudge)
	// Tiny loops (< 4) never fire.
	_, nudge = g.shouldNudgeBudgetWrapUp(1, 3, false)
	assert.False(t, nudge)

	// Bounded 12-round loop fires once after round 10 (2 rounds remaining).
	_, nudge = g.shouldNudgeBudgetWrapUp(9, 12, false)
	assert.False(t, nudge)

	rem, nudge := g.shouldNudgeBudgetWrapUp(10, 12, false)
	assert.True(t, nudge)
	assert.Equal(t, 2, rem)

	// Does not repeat on round 11.
	_, nudge = g.shouldNudgeBudgetWrapUp(11, 12, false)
	assert.False(t, nudge)
}

func TestBuiltinAgentConfigGuardsAgainstRunawayAndHallucination(t *testing.T) {
	require.NoError(t, types.LoadBuiltinAgentsConfig(filepath.Join("..", "..", "config")))

	smart := types.GetBuiltinAgent(types.BuiltinSmartReasoningID, 1)
	require.NotNil(t, smart)
	assert.Equal(t, 12, smart.Config.MaxIterations)
	assert.Equal(t, 64, smart.Config.EmbeddingTopK)
	assert.LessOrEqual(t, smart.Config.RerankThreshold, 0.05)

	quick := types.GetBuiltinAgent(types.BuiltinQuickAnswerID, 1)
	require.NotNil(t, quick)
	assert.Equal(t, 64, quick.Config.EmbeddingTopK)
	assert.LessOrEqual(t, quick.Config.RerankThreshold, 0.01)
	assert.Equal(t, "fixed", quick.Config.FallbackStrategy)
	assert.NotEmpty(t, quick.Config.FallbackResponse)
}
