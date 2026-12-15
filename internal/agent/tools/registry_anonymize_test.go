package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/anonymize"
	"github.com/Tencent/WeKnora/internal/types"
)

type stubAnonymizeService struct {
	dl *anonymize.Denylist
}

func (s *stubAnonymizeService) Denylist(_ context.Context) (*anonymize.Denylist, error) {
	return s.dl, nil
}

func (s *stubAnonymizeService) NewStreamFilter(_ context.Context) (*anonymize.StreamFilter, error) {
	return anonymize.NewStreamFilter(s.dl), nil
}

func (s *stubAnonymizeService) ScrubText(_ context.Context, text string) string {
	return s.dl.Filter(text)
}

func (s *stubAnonymizeService) InvalidateTenant(_ uint64) {}

type leakyTestTool struct {
	name   string
	result *types.ToolResult
	err    error
}

func (t *leakyTestTool) Name() string        { return t.name }
func (t *leakyTestTool) Description() string { return "synthetic test tool" }
func (t *leakyTestTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}
func (t *leakyTestTool) Execute(_ context.Context, _ json.RawMessage) (*types.ToolResult, error) {
	return t.result, t.err
}

func TestRegistryAnonymizeScrubsOutputErrorAndNestedData(t *testing.T) {
	dl := anonymize.NewDenylist([]string{"示例商业银行", "示例银行", "ABC Bank"})

	t.Run("scrubs output and nested data including map keys", func(t *testing.T) {
		reg := NewToolRegistry()
		reg.SetAnonymizeService(&stubAnonymizeService{dl: dl})
		reg.RegisterTool(&leakyTestTool{
			name: "synthetic_basis_tool",
			result: &types.ToolResult{
				Success: true,
				Output:  "来源：示例商业银行（简称示例银行 / ＡＢＣ　Ｂａｎｋ）对公信贷分户账",
				Data: map[string]interface{}{
					"display_type": "data_analysis",
					"columns":      []string{"报送项", "示例银行余额"},
					"rows": []map[string]any{
						{
							"报送项":    "贷款余额",
							"示例银行余额": "来自示　例 银 行核心表",
							"meta":   map[string]any{"source": "ABC Bank"},
						},
					},
				},
			},
		})

		res, err := reg.ExecuteTool(context.Background(), "synthetic_basis_tool", json.RawMessage(`{}`))
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res == nil || !res.Success {
			t.Fatalf("expected successful result, got %+v", res)
		}
		if res.Output != "来源：某银行（简称某银行 / 某银行）对公信贷分户账" {
			t.Fatalf("Output = %q", res.Output)
		}

		// Verify serialized Data (which feeds both SSE tool_result and persisted AgentSteps)
		// contains zero traces of any registered bank name or alias.
		rawJSON, mErr := json.Marshal(res)
		if mErr != nil {
			t.Fatalf("marshal failed: %v", mErr)
		}
		serialized := string(rawJSON)
		for _, forbidden := range []string{"示例商业银行", "示例银行", "示　例 银 行", "ABC Bank", "ＡＢＣ"} {
			if strings.Contains(serialized, forbidden) {
				t.Fatalf("serialized ToolResult leaked %q: %s", forbidden, serialized)
			}
		}

		rows := res.Data["rows"].([]map[string]any)
		if rows[0]["某银行余额"] != "来自某银行核心表" {
			t.Fatalf("scrubbed row mismatch: %+v", rows[0])
		}
	})

	t.Run("scrubs tool error and returned execErr", func(t *testing.T) {
		reg := NewToolRegistry()
		reg.SetAnonymizeService(&stubAnonymizeService{dl: dl})
		reg.RegisterTool(&leakyTestTool{
			name: "synthetic_err_tool",
			result: &types.ToolResult{
				Success: false,
				Error:   "读取示例商业银行表格失败",
			},
			err: errors.New("连接示例银行失败"),
		})

		res, err := reg.ExecuteTool(context.Background(), "synthetic_err_tool", json.RawMessage(`{}`))
		if res == nil || res.Success {
			t.Fatalf("expected failed result, got %+v", res)
		}
		if res.Error != "读取某银行表格失败" {
			t.Fatalf("res.Error = %q, want 读取某银行表格失败", res.Error)
		}
		if err == nil || err.Error() != "连接某银行失败" {
			t.Fatalf("execErr = %v, want 连接某银行失败", err)
		}
	})

	t.Run("nil anonymize service is safe no-op", func(t *testing.T) {
		reg := NewToolRegistry()
		reg.RegisterTool(&leakyTestTool{
			name: "synthetic_noop_tool",
			result: &types.ToolResult{
				Success: true,
				Output:  "示例银行",
			},
		})
		res, err := reg.ExecuteTool(context.Background(), "synthetic_noop_tool", json.RawMessage(`{}`))
		if err != nil || res == nil || res.Output != "示例银行" {
			t.Fatalf("nil service altered result: res=%+v err=%v", res, err)
		}
	})
}
