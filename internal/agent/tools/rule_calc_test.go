package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func execRuleCalcJSON(t *testing.T, tool *RuleCalcTool, rawArgs string) (map[string]any, *RuleCalcTool) {
	t.Helper()
	if tool == nil {
		tool = NewRuleCalcTool()
	}
	res, err := tool.Execute(context.Background(), json.RawMessage(rawArgs))
	require.NoError(t, err)
	require.NotNil(t, res)
	require.True(t, res.Success, "expected success, got error: %s", res.Error)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.Output), &out))
	return out, tool
}

func TestRuleCalcMetadataAndRegistryAvailability(t *testing.T) {
	tool := NewRuleCalcTool()
	assert.Equal(t, ToolRuleCalc, tool.Name())
	assert.LessOrEqual(t, len(tool.Name()), maxFunctionNameLength)
	assert.NotEmpty(t, tool.Description())
	assert.True(t, json.Valid(tool.Parameters()))

	var schema map[string]any
	require.NoError(t, json.Unmarshal(tool.Parameters(), &schema))
	assert.Equal(t, "object", schema["type"])
	props, ok := schema["properties"].(map[string]any)
	require.True(t, ok)
	for _, key := range []string{
		"operation", "numerator", "denominator", "threshold", "operator", "as_percentage", "precision",
		"base_date", "target_date", "as_of_date", "offset_days", "offset_months", "offset_years", "mode",
		"expression", "variables", "tolerance",
	} {
		assert.Contains(t, props, key, "schema missing property %s", key)
	}

	// Verify AvailableToolDefinitions, DefaultAllowedTools, ToolCapabilityRequirements, and modelcontext policy.
	var foundDef *AvailableTool
	for _, def := range AvailableToolDefinitions() {
		if def.Name == ToolRuleCalc {
			defCopy := def
			foundDef = &defCopy
			break
		}
	}
	require.NotNil(t, foundDef, "ToolRuleCalc must appear in AvailableToolDefinitions")
	assert.Equal(t, ToolGroupBase, foundDef.Group)
	assert.False(t, foundDef.Danger)
	assert.NotEmpty(t, foundDef.Label)
	assert.NotEmpty(t, foundDef.Description)

	assert.Contains(t, DefaultAllowedTools(), ToolRuleCalc)
	assert.Contains(t, EffectiveAllowedTools(nil), ToolRuleCalc)
	assert.False(t, ToolsConsumeFiles([]string{ToolRuleCalc}), "rule_calc does not depend on files")
	assert.True(t, modelcontext.HasToolPolicy(ToolRuleCalc), "rule_calc must declare a modelcontext policy")

	// End-to-end execution through ToolRegistry (exercises CastParams + ValidateParams).
	reg := NewToolRegistry()
	reg.RegisterTool(tool)
	assert.Contains(t, reg.ListTools(), ToolRuleCalc)

	// Pass raw JSON numbers for numerator/denominator/threshold to verify CastParams preserves exact literals.
	res, err := reg.ExecuteTool(context.Background(), ToolRuleCalc, json.RawMessage(`{
		"operation": "ratio_threshold",
		"numerator": 1125,
		"denominator": 10000,
		"threshold": 10.5,
		"operator": ">=",
		"as_percentage": true
	}`))
	require.NoError(t, err)
	require.NotNil(t, res)
	require.True(t, res.Success, "registry execution failed: %s", res.Error)
	assert.Equal(t, ToolRuleCalc, res.Data["display_type"])
	assert.Equal(t, true, res.Data["passed"])
	assert.Equal(t, "11.2500", res.Data["percentage"])
}

func TestRuleCalcRatioThreshold(t *testing.T) {
	t.Run("capital adequacy ratio pass with exact summary", func(t *testing.T) {
		out, _ := execRuleCalcJSON(t, nil, `{
			"operation": "ratio_threshold",
			"numerator": "1125",
			"denominator": "10000",
			"threshold": "10.5",
			"operator": ">=",
			"as_percentage": true
		}`)
		assert.Equal(t, "ratio_threshold", out["operation"])
		assert.Equal(t, "0.1125", out["ratio"])
		assert.Equal(t, "11.2500", out["percentage"])
		assert.Equal(t, "10.5000", out["threshold"])
		assert.Equal(t, ">=", out["operator"])
		assert.Equal(t, true, out["passed"])
		assert.Equal(t, "0.7500", out["margin"])
		assert.Equal(t, "计算结果 11.2500% >= 阈值 10.5000%，满足要求（余量 +0.7500%）", out["formatted_summary"])
	})

	t.Run("capital adequacy ratio shortfall fail", func(t *testing.T) {
		out, _ := execRuleCalcJSON(t, nil, `{
			"operation": "ratio_threshold",
			"numerator": 980,
			"denominator": 10000,
			"threshold": 10.5,
			"operator": ">=",
			"as_percentage": true
		}`)
		assert.Equal(t, false, out["passed"])
		assert.Equal(t, "9.8000", out["percentage"])
		assert.Equal(t, "-0.7000", out["margin"])
		assert.Contains(t, out["formatted_summary"], "不满足要求")
		assert.Contains(t, out["formatted_summary"], "-0.7000%")
	})

	t.Run("provision coverage ratio 150 percent exact boundary", func(t *testing.T) {
		out, _ := execRuleCalcJSON(t, nil, `{
			"operation": "ratio_threshold",
			"numerator": "150000000.00",
			"denominator": "100000000.00",
			"threshold": "150",
			"operator": ">=",
			"as_percentage": true,
			"precision": 2
		}`)
		assert.Equal(t, true, out["passed"])
		assert.Equal(t, "1.50", out["ratio"])
		assert.Equal(t, "150.00", out["percentage"])
		assert.Equal(t, "0.00", out["margin"])
		assert.Equal(t, "计算结果 150.00% >= 阈值 150.00%，满足要求（余量 0.00%）", out["formatted_summary"])
	})

	t.Run("exact rational comparison ignores display rounding drift", func(t *testing.T) {
		// 1049999 / 10000000 = 10.49999%, which rounds to 10.50% at precision=2,
		// yet exact rational value is strictly < 10.5%.
		out, _ := execRuleCalcJSON(t, nil, `{
			"operation": "ratio_threshold",
			"numerator": "1049999",
			"denominator": "10000000",
			"threshold": "10.5",
			"operator": ">=",
			"as_percentage": true,
			"precision": 2
		}`)
		assert.Equal(t, false, out["passed"])
		assert.Equal(t, "10.50", out["percentage"])
		assert.Equal(t, "0.00", out["margin"])
		assert.Contains(t, out["formatted_summary"], "不满足要求")
	})

	t.Run("exact decimal 0.3 ratio equality without float64 drift", func(t *testing.T) {
		out, _ := execRuleCalcJSON(t, nil, `{
			"operation": "ratio_threshold",
			"numerator": "0.3",
			"denominator": "1",
			"threshold": "0.30",
			"operator": "==",
			"as_percentage": false,
			"precision": 6
		}`)
		assert.Equal(t, true, out["passed"])
		assert.Equal(t, "0.300000", out["ratio"])
		assert.Equal(t, "30.000000", out["percentage"])
		assert.Equal(t, "0.000000", out["margin"])
	})

	t.Run("ceiling threshold headroom and breach", func(t *testing.T) {
		passOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "ratio_threshold",
			"numerator": "850",
			"denominator": "10000",
			"threshold": "10",
			"operator": "<=",
			"as_percentage": true
		}`)
		assert.Equal(t, true, passOut["passed"])
		assert.Equal(t, "1.5000", passOut["margin"])
		assert.Equal(t, "计算结果 8.5000% <= 阈值 10.0000%，满足要求（余量 +1.5000%）", passOut["formatted_summary"])

		failOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "ratio_threshold",
			"numerator": "1200",
			"denominator": "10000",
			"threshold": "10",
			"operator": "<=",
			"as_percentage": true
		}`)
		assert.Equal(t, false, failOut["passed"])
		assert.Equal(t, "-2.0000", failOut["margin"])
		assert.Equal(t, "计算结果 12.0000% <= 阈值 10.0000%，不满足要求（余量 -2.0000%）", failOut["formatted_summary"])
	})

	t.Run("all operators and explicit zero precision", func(t *testing.T) {
		cases := []struct {
			op     string
			passed bool
		}{
			{"<", false},
			{"<=", true},
			{">", false},
			{">=", true},
			{"==", true},
			{"!=", false},
		}
		for _, tc := range cases {
			out, _ := execRuleCalcJSON(t, nil, fmt.Sprintf(`{
				"operation": "ratio_threshold",
				"numerator": "2",
				"denominator": "1",
				"threshold": "2",
				"operator": %q,
				"precision": 0
			}`, tc.op))
			assert.Equal(t, tc.passed, out["passed"], "operator %s", tc.op)
			assert.Equal(t, "2", out["ratio"])
		}
	})

	t.Run("zero denominator and invalid inputs rejected cleanly", func(t *testing.T) {
		tool := NewRuleCalcTool()
		errorCases := []struct {
			name string
			args string
			want string
		}{
			{
				name: "zero denominator string",
				args: `{"operation":"ratio_threshold","numerator":"10","denominator":"0","threshold":"1","operator":">="}`,
				want: "denominator cannot be zero",
			},
			{
				name: "zero denominator decimal",
				args: `{"operation":"ratio_threshold","numerator":10,"denominator":0.000,"threshold":1,"operator":">="}`,
				want: "denominator cannot be zero",
			},
			{
				name: "percent sign in threshold",
				args: `{"operation":"ratio_threshold","numerator":"10","denominator":"100","threshold":"10.5%","operator":">=","as_percentage":true}`,
				want: "as_percentage=true",
			},
			{
				name: "invalid operator",
				args: `{"operation":"ratio_threshold","numerator":"10","denominator":"100","threshold":"0.1","operator":"="}`,
				want: "invalid operator",
			},
			{
				name: "precision above max",
				args: `{"operation":"ratio_threshold","numerator":"1","denominator":"3","threshold":"0.3","operator":">=","precision":13}`,
				want: "precision must be between 0 and 12",
			},
			{
				name: "huge exponent rejected",
				args: `{"operation":"ratio_threshold","numerator":"1e999999","denominator":"1","threshold":"1","operator":">="}`,
				want: "exponent out of allowed range",
			},
		}
		for _, tc := range errorCases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := tool.Execute(context.Background(), json.RawMessage(tc.args))
				require.NoError(t, err)
				require.NotNil(t, res)
				assert.False(t, res.Success)
				assert.Contains(t, res.Error, tc.want)
			})
		}
	})
}

func TestRuleCalcDateWindow(t *testing.T) {
	t.Run("diff mode leap year vs non-leap year", func(t *testing.T) {
		leapOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "date_window",
			"mode": "diff",
			"base_date": "2024-02-28",
			"target_date": "2024-03-01"
		}`)
		assert.Equal(t, float64(2), leapOut["diff_days"])
		assert.Equal(t, float64(2), leapOut["abs_diff_days"])
		assert.Equal(t, true, leapOut["is_after"])
		assert.Equal(t, false, leapOut["is_before"])

		nonLeapOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "date_window",
			"mode": "diff",
			"base_date": "2025-02-28",
			"target_date": "2025-03-01"
		}`)
		assert.Equal(t, float64(1), nonLeapOut["diff_days"])

		beforeOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "date_window",
			"mode": "diff",
			"base_date": "2026-03-31",
			"target_date": "2026-03-20"
		}`)
		assert.Equal(t, float64(-11), beforeOut["diff_days"])
		assert.Equal(t, float64(11), beforeOut["abs_diff_days"])
		assert.Equal(t, false, beforeOut["is_after"])
		assert.Equal(t, true, beforeOut["is_before"])
	})

	t.Run("deadline month-end and leap-day clamping", func(t *testing.T) {
		// Non-leap year: Jan 31 + 1 month = Feb 28
		nonLeap, _ := execRuleCalcJSON(t, nil, `{
			"operation": "date_window",
			"mode": "deadline",
			"base_date": "2026-01-31",
			"offset_months": 1,
			"target_date": "2026-02-28"
		}`)
		assert.Equal(t, "2026-02-28", nonLeap["deadline"])
		assert.Equal(t, true, nonLeap["on_time"])
		assert.Equal(t, float64(0), nonLeap["days_remaining"])
		assert.Equal(t, float64(0), nonLeap["days_overdue"])

		// Leap year: Jan 31 + 1 month = Feb 29
		leap, _ := execRuleCalcJSON(t, nil, `{
			"operation": "date_window",
			"mode": "deadline",
			"base_date": "2024-01-31",
			"offset_months": 1,
			"target_date": "2024-02-29"
		}`)
		assert.Equal(t, "2024-02-29", leap["deadline"])
		assert.Equal(t, true, leap["on_time"])

		// Leap day + 1 year = Feb 28 next year
		leapYearPlusOne, _ := execRuleCalcJSON(t, nil, `{
			"operation": "date_window",
			"mode": "deadline",
			"base_date": "2024-02-29",
			"offset_years": 1,
			"target_date": "2025-03-02"
		}`)
		assert.Equal(t, "2025-02-28", leapYearPlusOne["deadline"])
		assert.Equal(t, false, leapYearPlusOne["on_time"])
		assert.Equal(t, float64(2), leapYearPlusOne["days_overdue"])

		// Negative month offset clamping: Mar 31 - 1 month = Feb 28
		negMonth, _ := execRuleCalcJSON(t, nil, `{
			"operation": "date_window",
			"mode": "deadline",
			"base_date": "2026-03-31",
			"offset_months": -1,
			"target_date": "2026-02-20"
		}`)
		assert.Equal(t, "2026-02-28", negMonth["deadline"])
		assert.Equal(t, true, negMonth["on_time"])
		assert.Equal(t, float64(8), negMonth["days_remaining"])
	})

	t.Run("1104 quarter_end_deadline 18 days on-time vs overdue", func(t *testing.T) {
		onTime, _ := execRuleCalcJSON(t, nil, `{
			"operation": "date_window",
			"mode": "quarter_end_deadline",
			"base_date": "2026-03-31",
			"offset_days": 18,
			"target_date": "2026-04-15"
		}`)
		assert.Equal(t, "2026-Q1", onTime["quarter"])
		assert.Equal(t, "2026-03-31", onTime["quarter_end"])
		assert.Equal(t, "2026-04-18", onTime["deadline"])
		assert.Equal(t, true, onTime["on_time"])
		assert.Equal(t, float64(3), onTime["days_remaining"])
		assert.Equal(t, float64(0), onTime["days_overdue"])
		assert.Contains(t, onTime["formatted_summary"], "按时完成")

		overdue, _ := execRuleCalcJSON(t, nil, `{
			"operation": "date_window",
			"mode": "quarter_end_deadline",
			"base_date": "2026-03-31",
			"offset_days": 18,
			"target_date": "2026-04-21"
		}`)
		assert.Equal(t, "2026-04-18", overdue["deadline"])
		assert.Equal(t, false, overdue["on_time"])
		assert.Equal(t, float64(0), overdue["days_remaining"])
		assert.Equal(t, float64(3), overdue["days_overdue"])
		assert.Contains(t, overdue["formatted_summary"], "已逾期 3 天")
	})

	t.Run("consolidated report quarter_end_deadline 40 days and mid-quarter base date", func(t *testing.T) {
		q1Consolidated, _ := execRuleCalcJSON(t, nil, `{
			"operation": "date_window",
			"mode": "quarter_end_deadline",
			"base_date": "2026-02-10",
			"offset_days": 40,
			"target_date": "2026-05-10"
		}`)
		assert.Equal(t, "2026-Q1", q1Consolidated["quarter"])
		assert.Equal(t, "2026-03-31", q1Consolidated["quarter_end"])
		assert.Equal(t, "2026-05-10", q1Consolidated["deadline"])
		assert.Equal(t, true, q1Consolidated["on_time"])
		assert.Equal(t, float64(0), q1Consolidated["days_remaining"])

		q4Consolidated, _ := execRuleCalcJSON(t, nil, `{
			"operation": "date_window",
			"mode": "quarter_end_deadline",
			"base_date": "2025-12-31",
			"offset_days": 40,
			"target_date": "2026-02-12"
		}`)
		assert.Equal(t, "2025-Q4", q4Consolidated["quarter"])
		assert.Equal(t, "2026-02-09", q4Consolidated["deadline"])
		assert.Equal(t, false, q4Consolidated["on_time"])
		assert.Equal(t, float64(3), q4Consolidated["days_overdue"])
	})

	t.Run("as_of_date and Asia/Shanghai default today clock", func(t *testing.T) {
		outAsOf, _ := execRuleCalcJSON(t, nil, `{
			"operation": "date_window",
			"mode": "quarter_end_deadline",
			"base_date": "2026-03-31",
			"offset_days": 18,
			"as_of_date": "2026-04-17"
		}`)
		assert.Equal(t, "2026-04-17", outAsOf["target_date"])
		assert.Equal(t, true, outAsOf["on_time"])
		assert.Equal(t, float64(1), outAsOf["days_remaining"])

		// 2026-04-18 17:00 UTC == 2026-04-19 01:00 Asia/Shanghai (1 day overdue).
		tool := NewRuleCalcTool()
		tool.nowFunc = func() time.Time {
			return time.Date(2026, 4, 18, 17, 0, 0, 0, time.UTC)
		}
		outClock, _ := execRuleCalcJSON(t, tool, `{
			"operation": "date_window",
			"mode": "quarter_end_deadline",
			"base_date": "2026-03-31",
			"offset_days": 18
		}`)
		assert.Equal(t, "2026-04-19", outClock["target_date"])
		assert.Equal(t, false, outClock["on_time"])
		assert.Equal(t, float64(1), outClock["days_overdue"])
	})

	t.Run("invalid dates rejected", func(t *testing.T) {
		tool := NewRuleCalcTool()
		for _, args := range []string{
			`{"operation":"date_window","mode":"diff","base_date":"2026-02-30","target_date":"2026-03-01"}`,
			`{"operation":"date_window","mode":"diff","base_date":"2026/03/31","target_date":"2026-04-01"}`,
			`{"operation":"date_window","mode":"unknown","base_date":"2026-03-31","target_date":"2026-04-01"}`,
		} {
			res, err := tool.Execute(context.Background(), json.RawMessage(args))
			require.NoError(t, err)
			assert.False(t, res.Success)
		}
	})
}

func TestRuleCalcFormulaVerify(t *testing.T) {
	t.Run("exact rational 0.1 + 0.2 == 0.3", func(t *testing.T) {
		out, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "0.1 + 0.2 == 0.3"
		}`)
		assert.Equal(t, true, out["passed"])
		assert.Equal(t, "0.3", out["lhs"])
		assert.Equal(t, "0.3", out["rhs"])
		assert.Equal(t, "0", out["difference"])
		assert.Equal(t, "0", out["tolerance"])
		assert.Empty(t, out["variables_used"])
	})

	t.Run("1104 bracketed codes with bracketed and bare variable keys", func(t *testing.T) {
		out, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "[4.1] + [4.2] == [4]",
			"variables": {
				"[4.1]": "60.25",
				"4.2": 39.75,
				"[4]": "100"
			}
		}`)
		assert.Equal(t, true, out["passed"])
		assert.Equal(t, "100", out["lhs"])
		assert.Equal(t, "100", out["rhs"])
		assert.Equal(t, "0", out["difference"])
		assert.ElementsMatch(t, []any{"[4]", "[4.1]", "[4.2]"}, out["variables_used"])
	})

	t.Run("1104 single equals and G01_1.1 identifier syntax", func(t *testing.T) {
		out, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "[G01_1.1] + [G01_1.2] = [G01_1]",
			"variables": {
				"[G01_1.1]": "123456.78",
				"[G01_1.2]": "76543.22",
				"[G01_1]": "200000"
			}
		}`)
		assert.Equal(t, true, out["passed"])
		assert.Equal(t, "200000", out["lhs"])
		assert.Equal(t, "200000", out["rhs"])
		assert.Equal(t, "0", out["difference"])
	})

	t.Run("built-in functions ROUND ABS SUM MIN MAX IF", func(t *testing.T) {
		// ROUND(1.005, 2) == 1.01 (classic IEEE-754 trap solved by big.Rat)
		roundOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "ROUND(1.005, 2) == 1.01 AND ROUND(-2.5, 0) == -3 AND ROUND(1234, -2) == 1200"
		}`)
		assert.Equal(t, true, roundOut["passed"])

		// SUM, ABS, MIN, MAX, standard identifiers
		aggOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "ABS(SUM(a, b, c) - total) <= MIN(max_diff, MAX(0.01, 0.005))",
			"variables": {
				"a": "10.1",
				"b": "20.2",
				"c": "30.3",
				"total": "60.61",
				"max_diff": "0.02"
			}
		}`)
		assert.Equal(t, true, aggOut["passed"])
		assert.Equal(t, "0.01", aggOut["lhs"])
		assert.Equal(t, "0.01", aggOut["rhs"])

		// IF short-circuit prevents division by zero when denominator == 0
		ifZeroOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "IF([den] == 0, 0, [num] / [den]) == 0",
			"variables": {"[num]": "100", "[den]": "0"}
		}`)
		assert.Equal(t, true, ifZeroOut["passed"])

		ifNonZeroOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "IF([den] == 0, 0, ROUND([num] / [den] * 100, 2)) >= 10.5",
			"variables": {"[num]": "1125", "[den]": "10000"}
		}`)
		assert.Equal(t, true, ifNonZeroOut["passed"])
		assert.Equal(t, "11.25", ifNonZeroOut["lhs"])
	})

	t.Run("logical operators AND OR NOT precedence and short-circuit", func(t *testing.T) {
		out, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "not (a <> b) and (true or false and false)",
			"variables": {"a": "5", "b": "5"}
		}`)
		assert.Equal(t, true, out["passed"])

		scOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "[den] != 0 AND [num] / [den] >= 0.08",
			"variables": {"[num]": "10", "[den]": "0"}
		}`)
		assert.Equal(t, false, scOut["passed"])
	})

	t.Run("pure numeric expression returns value", func(t *testing.T) {
		out, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "ROUND(([4.1] + [4.2]) / [5] * 100, 2)",
			"variables": {"[4.1]": "600", "[4.2]": "525", "[5]": "10000"}
		}`)
		assert.Nil(t, out["passed"])
		assert.Equal(t, "11.25", out["value"])
		assert.Contains(t, out["formatted_summary"], "11.25")
	})

	t.Run("reconciliation tolerance pass and fail", func(t *testing.T) {
		passOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "[4.1] + [4.2] == [4]",
			"variables": {"[4.1]": "33.33", "[4.2]": "66.66", "[4]": "100.00"},
			"tolerance": "0.01"
		}`)
		assert.Equal(t, true, passOut["passed"])
		assert.Equal(t, "99.99", passOut["lhs"])
		assert.Equal(t, "100", passOut["rhs"])
		assert.Equal(t, "-0.01", passOut["difference"])
		assert.Equal(t, "0.01", passOut["tolerance"])

		failOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "[4.1] + [4.2] == [4]",
			"variables": {"[4.1]": "33.33", "[4.2]": "66.65", "[4]": "100.00"},
			"tolerance": 0.01
		}`)
		assert.Equal(t, false, failOut["passed"])
		assert.Equal(t, "-0.02", failOut["difference"])

		// Strict '<' must remain false on equality even with tolerance > 0.
		strictOut, _ := execRuleCalcJSON(t, nil, `{
			"operation": "formula_verify",
			"expression": "10 < 10",
			"tolerance": "0.01"
		}`)
		assert.Equal(t, false, strictOut["passed"])
	})

	t.Run("errors malformed inputs and DoS guards", func(t *testing.T) {
		tool := NewRuleCalcTool()

		deepParens := strings.Repeat("(", maxASTDepth+5) + "1" + strings.Repeat(")", maxASTDepth+5)
		wideNodes := "1" + strings.Repeat("+1", maxASTNodes)
		oversized := strings.Repeat("1+", maxExpressionLength) + "1"
		blowupExpr := "x*x*x*x*x*x*x*x*x*x*x*x*x*x*x*x*x*x*x*x" // (1e100)^20 -> > 6000 bits

		tooManyVars := make(map[string]string, maxVariablesCount+1)
		for i := 0; i <= maxVariablesCount; i++ {
			tooManyVars[fmt.Sprintf("v%d", i)] = "1"
		}
		tooManyVarsBytes, err := json.Marshal(map[string]any{
			"operation":  "formula_verify",
			"expression": "v0 == 1",
			"variables":  tooManyVars,
		})
		require.NoError(t, err)

		cases := []struct {
			name string
			args string
			want string
		}{
			{
				name: "division by zero",
				args: `{"operation":"formula_verify","expression":"[a] / ([b] - [b])","variables":{"[a]":"10","[b]":"5"}}`,
				want: "division by zero",
			},
			{
				name: "unknown variable",
				args: `{"operation":"formula_verify","expression":"[4.1] + [missing] == 10","variables":{"[4.1]":"5"}}`,
				want: `unknown variable "[missing]"`,
			},
			{
				name: "unsupported function",
				args: `{"operation":"formula_verify","expression":"EVAL(1)"}`,
				want: `unsupported function "EVAL"`,
			},
			{
				name: "unclosed bracket variable",
				args: `{"operation":"formula_verify","expression":"[4.1 + 1 == 2"}`,
				want: "unterminated bracketed variable",
			},
			{
				name: "empty bracket variable",
				args: `{"operation":"formula_verify","expression":"[] == 1"}`,
				want: "empty bracketed variable",
			},
			{
				name: "chained comparison rejected",
				args: `{"operation":"formula_verify","expression":"1 == 1 == 1"}`,
				want: "unexpected token",
			},
			{
				name: "boolean in arithmetic rejected",
				args: `{"operation":"formula_verify","expression":"(1 == 1) + 2"}`,
				want: "requires a numeric value",
			},
			{
				name: "numeric in logical AND rejected",
				args: `{"operation":"formula_verify","expression":"1 AND 2"}`,
				want: "requires a boolean value",
			},
			{
				name: "negative tolerance rejected",
				args: `{"operation":"formula_verify","expression":"1 == 1","tolerance":"-0.01"}`,
				want: "tolerance must be non-negative",
			},
			{
				name: "non-integer ROUND precision",
				args: `{"operation":"formula_verify","expression":"ROUND(1.5, 0.5)"}`,
				want: "ROUND precision must be an integer",
			},
			{
				name: "oversized expression DoS guard",
				args: fmt.Sprintf(`{"operation":"formula_verify","expression":%q}`, oversized),
				want: "maximum length",
			},
			{
				name: "excessive nesting depth DoS guard",
				args: fmt.Sprintf(`{"operation":"formula_verify","expression":%q}`, deepParens),
				want: "maximum nesting depth",
			},
			{
				name: "excessive AST nodes DoS guard",
				args: fmt.Sprintf(`{"operation":"formula_verify","expression":%q}`, wideNodes),
				want: "maximum complexity limit",
			},
			{
				name: "excessive variables count DoS guard",
				args: string(tooManyVarsBytes),
				want: "variables count",
			},
			{
				name: "huge scientific exponent DoS guard",
				args: `{"operation":"formula_verify","expression":"1e999999 == 1"}`,
				want: "exponent out of allowed range",
			},
			{
				name: "rational bit-length blowup DoS guard",
				args: fmt.Sprintf(`{"operation":"formula_verify","expression":%q,"variables":{"x":"1e100"}}`, blowupExpr),
				want: "exceeded exact rational precision/size limit",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, execErr := tool.Execute(context.Background(), json.RawMessage(tc.args))
				require.NoError(t, execErr)
				require.NotNil(t, res)
				assert.False(t, res.Success, "expected failure for %s", tc.name)
				assert.Contains(t, res.Error, tc.want)
			})
		}
	})
}

func TestRuleCalcCancelledContextAndConcurrency(t *testing.T) {
	tool := NewRuleCalcTool()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := tool.Execute(ctx, json.RawMessage(`{"operation":"formula_verify","expression":"1 == 1"}`))
	require.ErrorIs(t, err, context.Canceled)
	require.NotNil(t, res)
	assert.False(t, res.Success)

	// Shared tool instance must be completely stateless and race-free under concurrent calls.
	payloads := []string{
		`{"operation":"ratio_threshold","numerator":"1125","denominator":"10000","threshold":"10.5","operator":">=","as_percentage":true}`,
		`{"operation":"date_window","mode":"quarter_end_deadline","base_date":"2026-03-31","offset_days":18,"target_date":"2026-04-15"}`,
		`{"operation":"formula_verify","expression":"[4.1] + [4.2] == [4]","variables":{"[4.1]":"0.1","[4.2]":"0.2","[4]":"0.3"}}`,
	}

	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		payload := payloads[i%len(payloads)]
		go func() {
			defer wg.Done()
			r, execErr := tool.Execute(context.Background(), json.RawMessage(payload))
			assert.NoError(t, execErr)
			if assert.NotNil(t, r) {
				assert.True(t, r.Success, "concurrent error: %s", r.Error)
			}
		}()
	}
	wg.Wait()
}
