package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/anonymize"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubMCPAnonymizeService struct {
	dl *anonymize.Denylist
}

func (s *stubMCPAnonymizeService) Denylist(_ context.Context) (*anonymize.Denylist, error) {
	return s.dl, nil
}

func (s *stubMCPAnonymizeService) NewStreamFilter(_ context.Context) (*anonymize.StreamFilter, error) {
	return anonymize.NewStreamFilter(s.dl), nil
}

func (s *stubMCPAnonymizeService) ScrubText(_ context.Context, text string) string {
	return s.dl.Filter(text)
}

func (s *stubMCPAnonymizeService) InvalidateTenant(_ uint64) {}

type leakyAskSessionService struct {
	imageAskSessionService
}

func (s *leakyAskSessionService) KnowledgeQA(ctx context.Context, _ *types.QARequest, bus *event.EventBus) error {
	return s.emitSplitAnswer(ctx, bus, false)
}

func (s *leakyAskSessionService) AgentQA(ctx context.Context, _ *types.QARequest, bus *event.EventBus) error {
	return s.emitSplitAnswer(ctx, bus, true)
}

func (s *leakyAskSessionService) emitSplitAnswer(ctx context.Context, bus *event.EventBus, emitComplete bool) error {
	if err := bus.EmitAndWait(ctx, event.Event{
		Type: event.EventAgentReferences,
		Data: event.AgentReferencesData{References: []*types.SearchResult{{
			ID:             "chunk-1",
			KnowledgeID:    "doc-1",
			KnowledgeTitle: "示例商业银行EAST口径.xlsx",
			Content:        "取自示例银行核心系统余额表",
		}}},
	}); err != nil {
		return err
	}
	for _, chunk := range []string{"根据示", "例商业", "银行口径，示", "例银行规则如下。"} {
		if err := bus.EmitAndWait(ctx, event.Event{
			ID:   "ans-1",
			Type: event.EventAgentFinalAnswer,
			Data: event.AgentFinalAnswerData{Content: chunk, Done: false},
		}); err != nil {
			return err
		}
	}
	if err := bus.EmitAndWait(ctx, event.Event{
		ID:   "ans-1",
		Type: event.EventAgentFinalAnswer,
		Data: event.AgentFinalAnswerData{Done: true},
	}); err != nil {
		return err
	}
	if emitComplete {
		return bus.EmitAndWait(ctx, event.Event{
			ID:   "comp-1",
			Type: event.EventAgentComplete,
			Data: event.AgentCompleteData{FinalAnswer: "根据示例商业银行口径，示例银行规则如下。"},
		})
	}
	return nil
}

func TestAskAnonymizesStreamedAnswerReferencesAndPersistedMessage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dl := anonymize.NewDenylist([]string{"示例商业银行", "示例银行"})

	for _, mode := range []struct {
		name string
		mode string
	}{
		{name: "knowledge", mode: "quick-answer"},
		{name: "agent", mode: "smart-reasoning"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			sessions := &leakyAskSessionService{}
			messages := &recordingAskMessageService{}
			agent := &types.CustomAgent{
				ID: "agent-1", TenantID: 1,
				Config: types.CustomAgentConfig{AgentMode: mode.mode},
			}
			kbs := &stubKBService{kbs: map[string]*types.KnowledgeBase{
				"kb-1": {ID: "kb-1", TenantID: 1},
			}}
			agents := &stubAgentService{agents: map[string]*types.CustomAgent{agent.ID: agent}}
			srv := NewServer(kbs, nil, nil, nil, sessions, messages, agents, nil,
				nil, nil, nil, nil, nil, nil, nil, nil).
				WithAnonymizeService(&stubMCPAnonymizeService{dl: dl})

			ep := &types.MCPEndpoint{
				ID: "ep-1", TenantID: 1, Enabled: true, RateLimitPerMinute: 100,
				DefaultAgentID: agent.ID, KnowledgeBaseIDs: types.StringArray{"kb-1"},
				Tools: types.StringArray{types.MCPEndpointToolAsk},
			}
			router := gin.New()
			router.POST("/mcp/:endpoint_id", func(c *gin.Context) {
				c.Request = c.Request.WithContext(mcpCallContext(1, ep))
				c.Next()
			}, gin.WrapH(srv.Handler()))

			response := rpc(t, router, "tools/call", map[string]any{
				"name": "ask", "arguments": map[string]any{"question": "贷款余额口径是什么"},
			})
			require.Nil(t, response["error"])

			rawResp, err := json.Marshal(response)
			require.NoError(t, err)
			require.NotContains(t, string(rawResp), "示例商业银行")
			require.NotContains(t, string(rawResp), "示例银行")

			result := response["result"].(map[string]any)
			structured := result["structuredContent"].(map[string]any)
			require.Equal(t, "根据某银行口径，某银行规则如下。", structured["answer"])

			require.NotNil(t, messages.updated)
			require.Equal(t, "根据某银行口径，某银行规则如下。", messages.updated.Content)
		})
	}
}
