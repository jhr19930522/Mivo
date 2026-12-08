package service

import (
	"context"
	"testing"
	"time"

	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type captureOptionsChatModel struct {
	captureChatModel
	lastOpts *chat.ChatOptions
}

func (m *captureOptionsChatModel) ChatStream(
	ctx context.Context,
	messages []chat.Message,
	opts *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	if opts != nil {
		cp := *opts
		m.lastOpts = &cp
	}
	return m.captureChatModel.ChatStream(ctx, messages, opts)
}

func TestKnowledgeQACompletionTokenBudget(t *testing.T) {
	tests := []struct {
		name            string
		configDefault   int
		agentExplicit   int
		nilAgent        bool
		reviewMode      bool
		reasoningEffort string
		modelMaxOutput  int
		wantBudget      int
	}{
		{
			name:            "unset agent with review_mode and medium reasoning expands past 1024 summary cap",
			configDefault:   1024,
			agentExplicit:   0,
			reviewMode:      true,
			reasoningEffort: "medium",
			modelMaxOutput:  262144,
			wantBudget:      16384,
		},
		{
			name:           "unset agent with review_mode only expands to structured floor",
			configDefault:  1024,
			agentExplicit:  0,
			reviewMode:     true,
			modelMaxOutput: 262144,
			wantBudget:     16384,
		},
		{
			name:            "unset agent with reasoning_effort only expands to structured floor",
			configDefault:   1024,
			agentExplicit:   0,
			reasoningEffort: "low",
			modelMaxOutput:  262144,
			wantBudget:      16384,
		},
		{
			name:            "unset agent plain quick answer uses 4096 instead of 1024 summary cap",
			configDefault:   1024,
			agentExplicit:   0,
			reasoningEffort: "off",
			modelMaxOutput:  262144,
			wantBudget:      4096,
		},
		{
			name:            "expanded budget clamps to model max_output_tokens",
			configDefault:   1024,
			agentExplicit:   0,
			reviewMode:      true,
			reasoningEffort: "high",
			modelMaxOutput:  8192,
			wantBudget:      8192,
		},
		{
			name:           "operator config default above floor is preserved",
			configDefault:  20000,
			agentExplicit:  0,
			reviewMode:     true,
			modelMaxOutput: 262144,
			wantBudget:     20000,
		},
		{
			name:           "explicit agent override is honored",
			configDefault:  1024,
			agentExplicit:  1500,
			reviewMode:     true,
			modelMaxOutput: 262144,
			wantBudget:     1500,
		},
		{
			name:           "explicit agent override still clamps to model max_output_tokens",
			configDefault:  1024,
			agentExplicit:  12000,
			reviewMode:     false,
			modelMaxOutput: 4096,
			wantBudget:     4096,
		},
		{
			name:           "nil custom agent in review mode expands to structured floor",
			configDefault:  1024,
			nilAgent:       true,
			reviewMode:     true,
			modelMaxOutput: 0,
			wantBudget:     16384,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, svc, models := sharedChatFixture()
			capModel := &captureOptionsChatModel{}
			models.chatModel = capModel
			models.modelsByID["owner-model"].Parameters.MaxOutputTokens = tc.modelMaxOutput
			svc.cfg.Conversation.Summary.MaxCompletionTokens = tc.configDefault
			svc.eventManager = chatpipeline.NewEventManager()
			chatpipeline.NewPluginChatCompletionStream(svc.eventManager, models)

			var agent *types.CustomAgent
			if !tc.nilAgent {
				agent = &types.CustomAgent{
					ID:        types.BuiltinQuickAnswerID,
					TenantID:  2,
					IsBuiltin: true,
					Config: types.CustomAgentConfig{
						AgentMode:           types.AgentModeQuickAnswer,
						KBSelectionMode:     "all",
						MaxCompletionTokens: tc.agentExplicit,
						Temperature:         0.7,
					},
				}
			}

			bus := event.NewEventBus()
			done := make(chan event.AgentFinalAnswerData, 1)
			bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
				data := evt.Data.(event.AgentFinalAnswerData)
				if data.Done {
					done <- data
				}
				return nil
			})

			err := svc.KnowledgeQA(ctx, &types.QARequest{
				Session:          &types.Session{ID: "session-budget", TenantID: 2},
				TurnLeaseHeld:    true,
				KnowledgeBaseIDs: []string{"shared"},
				CustomAgent:      agent,
				ReviewMode:       tc.reviewMode,
				ReasoningEffort:  tc.reasoningEffort,
				Query:            "利率互换业务，是否算入衍生品中的掉期？",
			}, bus)
			require.NoError(t, err)

			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("answer stream did not finish")
			}

			require.NotNil(t, capModel.lastOpts, "expected ChatStream to receive options")
			require.Equal(t, tc.wantBudget, capModel.lastOpts.MaxCompletionTokens)
		})
	}
}
