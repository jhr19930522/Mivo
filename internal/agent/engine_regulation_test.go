package agent

import (
	"context"
	"encoding/json"
	"testing"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/service/regulation"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubRegulationSearchTool struct {
	agenttools.BaseTool
}

func newStubRegulationSearchTool() *stubRegulationSearchTool {
	return &stubRegulationSearchTool{
		BaseTool: agenttools.NewBaseTool(
			agenttools.ToolSearchKnowledge,
			"search regulations",
			json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}`),
		),
	}
}

func (t *stubRegulationSearchTool) Execute(_ context.Context, _ json.RawMessage) (*types.ToolResult, error) {
	return &types.ToolResult{
		Success: true,
		Output:  `<search_results count="1" mode="hybrid"><chunk chunk_id="chunk-reg-1" clause_key="a20.k2" clause_label="第二十条第二款"><content>应当按规定报批。</content></chunk></search_results>`,
		Data: map[string]interface{}{
			"display_type": "search_results",
			"mode":         "hybrid",
			"count":        1,
			"results": []map[string]interface{}{
				{
					"result_index":      1,
					"chunk_id":          "chunk-reg-1",
					"chunk_index":       4,
					"chunk_type":        "text",
					"knowledge_id":      "doc-reg-1",
					"knowledge_base_id": "kb-reg-1",
					"knowledge_title":   "外资银行管理条例实施细则",
					"content":           "应当按规定报批。",
					"clause_key":        "a20.k2",
					"clause_label":      "第二十条第二款",
				},
			},
		},
	}, nil
}

func TestAgentEngineBuildSystemPromptReviewMode(t *testing.T) {
	t.Run("review mode enabled appends all 5 review headings and ref citation instructions", func(t *testing.T) {
		engine := newTestEngine(t, &mockChat{}, func(cfg *types.AgentConfig) {
			cfg.ReviewMode = true
		})

		prompt := engine.buildSystemPrompt(context.Background())
		for _, heading := range regulation.ReviewModeSectionHeadings {
			assert.Contains(t, prompt, heading)
		}
		assert.Contains(t, prompt, `<ref id="chunk://N"/>`)
	})

	t.Run("review mode disabled omits review prompt sections", func(t *testing.T) {
		engine := newTestEngine(t, &mockChat{})

		prompt := engine.buildSystemPrompt(context.Background())
		for _, heading := range regulation.ReviewModeSectionHeadings {
			assert.NotContains(t, prompt, heading)
		}
	})
}

func TestAgentEngineExecuteReviewModeExpandsClauseCitations(t *testing.T) {
	model := &mockChat{
		responses: []mockResponse{
			{
				chunks: []types.StreamResponse{
					{
						ResponseType: types.ResponseTypeToolCall,
						ToolCalls: []types.LLMToolCall{
							{
								ID:   "call-search-1",
								Type: "function",
								Function: types.FunctionCall{
									Name:      agenttools.ToolSearchKnowledge,
									Arguments: `{"query":"外资银行设立分行报批要求"}`,
								},
							},
						},
						Done:         true,
						FinishReason: "tool_calls",
					},
				},
			},
			{
				chunks: []types.StreamResponse{
					{
						ResponseType: types.ResponseTypeAnswer,
						Content: "## 意图拆解\n核验分行设立审批。\n\n## 适用法规\n外资银行管理条例实施细则第二十条第二款<ref id=\"chunk://1\"/>。\n\n" +
							"## 冲突排查\n未发现条款冲突。\n\n## 规则校验\n应当按规定报批<ref id=\"chunk://1\"/>。\n\n" +
							"## 结论\n需依法报批<ref id=\"chunk://1\"/>。",
						Done:         true,
						FinishReason: "stop",
					},
				},
			},
		},
	}

	engine := newTestEngine(t, model, func(cfg *types.AgentConfig) {
		cfg.ReviewMode = true
	})
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.toolRegistry.RegisterTool(newStubRegulationSearchTool())

	state, err := engine.Execute(context.Background(), "sess-reg", "msg-reg", "外资银行设立分行有何要求？", []chat.Message{})
	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Len(t, model.calls, 2)

	// First LLM call system prompt must include all 5 Review Mode headings.
	sysPrompt := model.calls[0][0].Content
	for _, heading := range regulation.ReviewModeSectionHeadings {
		assert.Contains(t, sysPrompt, heading)
	}

	// Second LLM call tool observation must expose clause_key and clause_label.
	var foundToolMsg bool
	for _, msg := range model.calls[1] {
		if msg.Role == "tool" {
			foundToolMsg = true
			assert.Contains(t, msg.Content, `clause_key="a20.k2"`)
			assert.Contains(t, msg.Content, `clause_label="第二十条第二款"`)
		}
	}
	require.True(t, foundToolMsg, "expected tool result message in second LLM round")

	// Final answer must expand <ref id="chunk://1"/> into canonical <kb ... clause_key="..." clause_label="..." />.
	wantTag := `<kb doc="外资银行管理条例实施细则" chunk_id="chunk-reg-1" kb_id="kb-reg-1" clause_key="a20.k2" clause_label="第二十条第二款" />`
	assert.Contains(t, state.FinalAnswer, wantTag)
	assert.NotContains(t, state.FinalAnswer, `<ref id="chunk://1"/>`)
}
