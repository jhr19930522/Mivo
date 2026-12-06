package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

const (
	ruleCalcOpRatioThreshold = "ratio_threshold"
	ruleCalcOpDateWindow     = "date_window"
	ruleCalcOpFormulaVerify  = "formula_verify"

	dateWindowModeDeadline           = "deadline"
	dateWindowModeDiff               = "diff"
	dateWindowModeQuarterEndDeadline = "quarter_end_deadline"

	defaultRatioPrecision   = 4
	defaultFormulaPrecision = 6
	maxDisplayPrecision     = 12
	maxRoundPrecision       = 12

	// Security & DoS bounds for exact rational arithmetic and expression parsing.
	maxNumberLiteralLen  = 128
	maxScientificExp     = 100
	maxRatBitLen         = 4096
	maxExpressionLength  = 2048
	maxASTNodes          = 512
	maxASTDepth          = 32
	maxVariablesCount    = 256
	maxVariableNameLen   = 128
	maxFuncArgs          = 64
	maxEvalSteps         = 2048
	maxDateOffsetYears   = 1000
	maxDateOffsetMonths  = 12000
	maxDateOffsetDays    = 365000
	minSupportedYear     = 1
	maxSupportedYear     = 9999
	dateLayoutISO        = "2006-01-02"
	shanghaiOffsetSecond = 8 * 3600
)

var (
	ratHundred = big.NewRat(100, 1)
	bigIntTwo  = big.NewInt(2)
	bigIntTen  = big.NewInt(10)
	// Fixed UTC+8 fallback when host/container lacks tzdata (e.g. minimal Windows/Alpine).
	shanghaiLocation = loadShanghaiLocation()
)

func loadShanghaiLocation() *time.Location {
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return loc
	}
	return time.FixedZone("Asia/Shanghai", shanghaiOffsetSecond)
}

var ruleCalcToolDef = BaseTool{
	name: ToolRuleCalc,
	description: `Deterministic pure-Go regulatory rule calculation tool (no Python sandbox required).
纯 Go 确定性监管规则计算工具（使用 math/big.Rat 精确有理数运算，无浮点误差，不依赖外部沙箱），支持三种操作：

1. **ratio_threshold（精确比率与监管阈值判定）**:
   - 计算 numerator / denominator，并精确比较监管阈值（支持资本充足率、拨备覆盖率、集中度等百分比或小数指标）。
   - 参数：numerator, denominator（非零）, threshold, operator (<, <=, >, >=, ==, !=), as_percentage (默认 false；为 true 时将比率乘以 100 后再与阈值比较), precision (默认 4，最大 12)。

2. **date_window（监管报送日期窗口与逾期判定）**:
   - 按真实日历精确计算自然日差、月末对齐截止期（如 1月31日+1个月=2月28/29日）以及 1104/EAST 季后报送窗口（如季后18日内、合并报表季后40日内）。
   - 参数：base_date (YYYY-MM-DD), mode ("deadline" | "diff" | "quarter_end_deadline"), 可选 target_date / as_of_date (YYYY-MM-DD，默认东八区当日), offset_years, offset_months, offset_days。

3. **formula_verify（1104/EAST 表格勾稽与规则公式核验）**:
   - 安全递归下降解析并精确核验监管公式，支持算术 (+ - * / ()), 比较 (== = != <> < <= > >=), 逻辑 (AND OR NOT), 常用函数 (ABS, ROUND, MIN, MAX, SUM, IF), 以及 [G01_1.1]/[4.1] 项次变量与普通标识符。
   - 参数：expression, variables (变量名到十进制数值或字符串的映射), 可选 tolerance (默认 "0"，如 "0.01" 表示 |LHS - RHS| <= 0.01), precision (可选)。`,
	schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "operation": {
      "type": "string",
      "enum": ["ratio_threshold", "date_window", "formula_verify"],
      "description": "Calculation operation / 计算模式: ratio_threshold, date_window, or formula_verify."
    },
    "numerator": {
      "type": "string",
      "description": "[ratio_threshold] Exact decimal numerator (number or string) / 分子（十进制数值或字符串）."
    },
    "denominator": {
      "type": "string",
      "description": "[ratio_threshold] Exact non-zero decimal denominator (number or string) / 非零分母（十进制数值或字符串）."
    },
    "threshold": {
      "type": "string",
      "description": "[ratio_threshold] Regulatory threshold to compare against / 监管阈值（as_percentage=true 时传百分数数值，如 \"10.5\" 表示 10.5%）."
    },
    "operator": {
      "type": "string",
      "enum": ["<", "<=", ">", ">=", "==", "!="],
      "description": "[ratio_threshold] Comparison operator / 比较运算符: <, <=, >, >=, ==, !=."
    },
    "as_percentage": {
      "type": "boolean",
      "description": "[ratio_threshold] If true, multiply ratio by 100 before comparing with threshold (default false) / 是否乘以 100 按百分比比较（默认 false）."
    },
    "precision": {
      "type": "integer",
      "minimum": 0,
      "maximum": 12,
      "description": "[ratio_threshold/formula_verify] Decimal display precision (default 4 for ratio_threshold, max 12) / 输出小数位数（默认 4，最大 12）."
    },
    "base_date": {
      "type": "string",
      "description": "[date_window] Base or reporting period date in YYYY-MM-DD format / 基准日期或报告期日期（YYYY-MM-DD）."
    },
    "target_date": {
      "type": "string",
      "description": "[date_window] Optional target/submission date (YYYY-MM-DD); defaults to as_of_date or today in Asia/Shanghai / 目标日期或实际报送日期（YYYY-MM-DD，可选）."
    },
    "as_of_date": {
      "type": "string",
      "description": "[date_window] Optional explicit 'today' date (YYYY-MM-DD) used when target_date is omitted / 可选基准当前日期（YYYY-MM-DD）."
    },
    "offset_days": {
      "type": "integer",
      "description": "[date_window] Calendar day offset (e.g. 18 for 1104 季后18日内, 40 for 合并报表季后40日内) / 天数偏移."
    },
    "offset_months": {
      "type": "integer",
      "description": "[date_window] Calendar month offset with end-of-month clamping / 月数偏移（月末自动对齐）."
    },
    "offset_years": {
      "type": "integer",
      "description": "[date_window] Calendar year offset with leap-day clamping / 年数偏移."
    },
    "mode": {
      "type": "string",
      "enum": ["deadline", "diff", "quarter_end_deadline"],
      "description": "[date_window] Date window mode / 日期计算模式: deadline, diff, or quarter_end_deadline."
    },
    "expression": {
      "type": "string",
      "description": "[formula_verify] Regulatory cross-check formula (supports + - * / (), == = != <> < <= > >=, AND OR NOT, ABS/ROUND/MIN/MAX/SUM/IF, and [G01_1.1] or identifier variables) / 监管勾稽或计算公式."
    },
    "variables": {
      "type": "object",
      "description": "[formula_verify] Map of variable names to exact decimal values (string or number) / 变量名到十进制数值的映射."
    },
    "tolerance": {
      "type": "string",
      "description": "[formula_verify] Optional non-negative tolerance for reconciliation checks (default \"0\", e.g. \"0.01\") / 可选非负容差（默认 \"0\"）."
    }
  },
  "required": ["operation"]
}`),
}

// RuleCalcTool performs deterministic pure-Go regulatory calculations using
// exact rational arithmetic (math/big.Rat) and calendar-accurate date math.
type RuleCalcTool struct {
	BaseTool
	nowFunc func() time.Time
}

// NewRuleCalcTool creates a new deterministic regulatory rule calculation tool.
func NewRuleCalcTool() *RuleCalcTool {
	return &RuleCalcTool{
		BaseTool: ruleCalcToolDef,
		nowFunc:  time.Now,
	}
}

// flexibleDecimal accepts both JSON strings and JSON numbers without routing
// numeric literals through float64, preserving exact decimal digits for big.Rat.
type flexibleDecimal struct {
	raw string
	set bool
}

func (d *flexibleDecimal) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		d.raw = ""
		d.set = false
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		d.raw = s
		d.set = true
		return nil
	}
	if trimmed[0] == '-' || (trimmed[0] >= '0' && trimmed[0] <= '9') {
		var num json.Number
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		if err := dec.Decode(&num); err != nil {
			return err
		}
		d.raw = num.String()
		d.set = true
		return nil
	}
	return fmt.Errorf("expected decimal string or number, got %s", string(trimmed))
}

type ruleCalcInput struct {
	Operation string `json:"operation"`

	// ratio_threshold parameters
	Numerator    flexibleDecimal `json:"numerator"`
	Denominator  flexibleDecimal `json:"denominator"`
	Threshold    flexibleDecimal `json:"threshold"`
	Operator     string          `json:"operator"`
	AsPercentage bool            `json:"as_percentage"`
	Precision    *int            `json:"precision"`

	// date_window parameters
	BaseDate     string `json:"base_date"`
	TargetDate   string `json:"target_date"`
	AsOfDate     string `json:"as_of_date"`
	OffsetDays   int    `json:"offset_days"`
	OffsetMonths int    `json:"offset_months"`
	OffsetYears  int    `json:"offset_years"`
	Mode         string `json:"mode"`

	// formula_verify parameters
	Expression string                     `json:"expression"`
	Variables  map[string]json.RawMessage `json:"variables"`
	Tolerance  flexibleDecimal            `json:"tolerance"`
}

// Execute dispatches one of the deterministic rule_calc operations.
func (t *RuleCalcTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return &types.ToolResult{Success: false, Error: err.Error()}, err
	}

	var input ruleCalcInput
	if err := json.Unmarshal(args, &input); err != nil {
		return ruleCalcErrorResult("", fmt.Sprintf("invalid rule_calc arguments: %v", err)), nil
	}

	op := strings.TrimSpace(input.Operation)
	switch op {
	case ruleCalcOpRatioThreshold:
		return t.execRatioThreshold(input)
	case ruleCalcOpDateWindow:
		return t.execDateWindow(input)
	case ruleCalcOpFormulaVerify:
		return t.execFormulaVerify(input)
	default:
		return ruleCalcErrorResult(op, fmt.Sprintf("unsupported operation %q: must be one of %s, %s, %s",
			op, ruleCalcOpRatioThreshold, ruleCalcOpDateWindow, ruleCalcOpFormulaVerify)), nil
	}
}

func ruleCalcErrorResult(op, msg string) *types.ToolResult {
	data := map[string]interface{}{
		"display_type": ToolRuleCalc,
		"error":        msg,
	}
	if op != "" {
		data["operation"] = op
	}
	return &types.ToolResult{
		Success: false,
		Error:   msg,
		Data:    data,
	}
}

func ruleCalcSuccessResult(payload map[string]interface{}) (*types.ToolResult, error) {
	encoded, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return ruleCalcErrorResult("", fmt.Sprintf("failed to serialize calculation result: %v", err)), nil
	}
	data := make(map[string]interface{}, len(payload)+1)
	for k, v := range payload {
		data[k] = v
	}
	data["display_type"] = ToolRuleCalc
	return &types.ToolResult{
		Success: true,
		Output:  string(encoded),
		Data:    data,
	}, nil
}

// ============================================================================
// Operation 1: ratio_threshold
// ============================================================================

func (t *RuleCalcTool) execRatioThreshold(input ruleCalcInput) (*types.ToolResult, error) {
	if !input.Numerator.set {
		return ruleCalcErrorResult(ruleCalcOpRatioThreshold, "numerator is required for ratio_threshold"), nil
	}
	if !input.Denominator.set {
		return ruleCalcErrorResult(ruleCalcOpRatioThreshold, "denominator is required for ratio_threshold"), nil
	}
	if !input.Threshold.set {
		return ruleCalcErrorResult(ruleCalcOpRatioThreshold, "threshold is required for ratio_threshold"), nil
	}

	op := strings.TrimSpace(input.Operator)
	if !isValidRatioOperator(op) {
		return ruleCalcErrorResult(ruleCalcOpRatioThreshold,
			fmt.Sprintf("invalid operator %q: must be one of <, <=, >, >=, ==, !=", op)), nil
	}

	precision := defaultRatioPrecision
	if input.Precision != nil {
		if *input.Precision < 0 || *input.Precision > maxDisplayPrecision {
			return ruleCalcErrorResult(ruleCalcOpRatioThreshold,
				fmt.Sprintf("precision must be between 0 and %d, got %d", maxDisplayPrecision, *input.Precision)), nil
		}
		precision = *input.Precision
	}

	num, err := parseExactRat(input.Numerator.raw)
	if err != nil {
		return ruleCalcErrorResult(ruleCalcOpRatioThreshold, fmt.Sprintf("invalid numerator: %v", err)), nil
	}
	den, err := parseExactRat(input.Denominator.raw)
	if err != nil {
		return ruleCalcErrorResult(ruleCalcOpRatioThreshold, fmt.Sprintf("invalid denominator: %v", err)), nil
	}
	if den.Sign() == 0 {
		return ruleCalcErrorResult(ruleCalcOpRatioThreshold, "denominator cannot be zero"), nil
	}
	threshold, err := parseExactRat(input.Threshold.raw)
	if err != nil {
		return ruleCalcErrorResult(ruleCalcOpRatioThreshold, fmt.Sprintf("invalid threshold: %v", err)), nil
	}

	ratio := new(big.Rat).Quo(num, den)
	if err := checkRatBounds(ratio); err != nil {
		return ruleCalcErrorResult(ruleCalcOpRatioThreshold, err.Error()), nil
	}
	percentage := new(big.Rat).Mul(ratio, ratHundred)
	if err := checkRatBounds(percentage); err != nil {
		return ruleCalcErrorResult(ruleCalcOpRatioThreshold, err.Error()), nil
	}

	compared := ratio
	unitSuffix := ""
	if input.AsPercentage {
		compared = percentage
		unitSuffix = "%"
	}

	cmp := compared.Cmp(threshold)
	var passed bool
	switch op {
	case "<":
		passed = cmp < 0
	case "<=":
		passed = cmp <= 0
	case ">":
		passed = cmp > 0
	case ">=":
		passed = cmp >= 0
	case "==":
		passed = cmp == 0
	case "!=":
		passed = cmp != 0
	}

	// Headroom margin: positive means compliant buffer above a floor (> / >=)
	// or below a ceiling (< / <=); negative means breach amount.
	var margin *big.Rat
	marginLabel := "余量"
	switch op {
	case "<", "<=":
		margin = new(big.Rat).Sub(threshold, compared)
	case "==", "!=":
		margin = new(big.Rat).Sub(compared, threshold)
		marginLabel = "差值"
	default:
		margin = new(big.Rat).Sub(compared, threshold)
	}
	if err := checkRatBounds(margin); err != nil {
		return ruleCalcErrorResult(ruleCalcOpRatioThreshold, err.Error()), nil
	}

	ratioStr := formatRatFixed(ratio, precision)
	pctStr := formatRatFixed(percentage, precision)
	thresholdStr := formatRatFixed(threshold, precision)
	marginStr := formatRatFixed(margin, precision)

	comparedStr := ratioStr
	if input.AsPercentage {
		comparedStr = pctStr
	}

	statusText := "不满足要求"
	if passed {
		statusText = "满足要求"
	}
	signedMargin := formatSignedFixed(margin, precision)
	summary := fmt.Sprintf("计算结果 %s%s %s 阈值 %s%s，%s（%s %s%s）",
		comparedStr, unitSuffix, op, thresholdStr, unitSuffix, statusText, marginLabel, signedMargin, unitSuffix)

	return ruleCalcSuccessResult(map[string]interface{}{
		"operation":         ruleCalcOpRatioThreshold,
		"ratio":             ratioStr,
		"percentage":        pctStr,
		"threshold":         thresholdStr,
		"operator":          op,
		"as_percentage":     input.AsPercentage,
		"precision":         precision,
		"passed":            passed,
		"margin":            marginStr,
		"formatted_summary": summary,
	})
}

func isValidRatioOperator(op string) bool {
	switch op {
	case "<", "<=", ">", ">=", "==", "!=":
		return true
	default:
		return false
	}
}

// ============================================================================
// Operation 2: date_window
// ============================================================================

func (t *RuleCalcTool) execDateWindow(input ruleCalcInput) (*types.ToolResult, error) {
	baseDate, err := parseISODate(input.BaseDate)
	if err != nil {
		return ruleCalcErrorResult(ruleCalcOpDateWindow, fmt.Sprintf("invalid base_date: %v", err)), nil
	}

	mode := strings.TrimSpace(input.Mode)
	if mode == "" {
		if input.OffsetYears != 0 || input.OffsetMonths != 0 || input.OffsetDays != 0 {
			mode = dateWindowModeDeadline
		} else {
			mode = dateWindowModeDiff
		}
	}

	var targetDate time.Time
	switch {
	case strings.TrimSpace(input.TargetDate) != "":
		targetDate, err = parseISODate(input.TargetDate)
		if err != nil {
			return ruleCalcErrorResult(ruleCalcOpDateWindow, fmt.Sprintf("invalid target_date: %v", err)), nil
		}
	case strings.TrimSpace(input.AsOfDate) != "":
		targetDate, err = parseISODate(input.AsOfDate)
		if err != nil {
			return ruleCalcErrorResult(ruleCalcOpDateWindow, fmt.Sprintf("invalid as_of_date: %v", err)), nil
		}
	default:
		now := t.now().In(shanghaiLocation)
		targetDate = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	}

	if err := validateDateOffsets(input.OffsetYears, input.OffsetMonths, input.OffsetDays); err != nil {
		return ruleCalcErrorResult(ruleCalcOpDateWindow, err.Error()), nil
	}

	baseStr := baseDate.Format(dateLayoutISO)
	targetStr := targetDate.Format(dateLayoutISO)

	switch mode {
	case dateWindowModeDiff:
		diffDays := calendarDaysBetween(baseDate, targetDate)
		absDiff := diffDays
		if absDiff < 0 {
			absDiff = -absDiff
		}
		isAfter := diffDays > 0
		isBefore := diffDays < 0
		isSame := diffDays == 0

		var summary string
		switch {
		case isAfter:
			summary = fmt.Sprintf("目标日期 %s 晚于基准日期 %s，间隔 %d 天", targetStr, baseStr, absDiff)
		case isBefore:
			summary = fmt.Sprintf("目标日期 %s 早于基准日期 %s，间隔 %d 天", targetStr, baseStr, absDiff)
		default:
			summary = fmt.Sprintf("目标日期 %s 与基准日期 %s 为同一天（间隔 0 天）", targetStr, baseStr)
		}

		return ruleCalcSuccessResult(map[string]interface{}{
			"operation":         ruleCalcOpDateWindow,
			"mode":              dateWindowModeDiff,
			"base_date":         baseStr,
			"target_date":       targetStr,
			"diff_days":         diffDays,
			"abs_diff_days":     absDiff,
			"is_after":          isAfter,
			"is_before":         isBefore,
			"is_same_day":       isSame,
			"formatted_summary": summary,
		})

	case dateWindowModeDeadline:
		deadline, err := addCalendarOffset(baseDate, input.OffsetYears, input.OffsetMonths, input.OffsetDays)
		if err != nil {
			return ruleCalcErrorResult(ruleCalcOpDateWindow, err.Error()), nil
		}
		return buildDeadlineResult(dateWindowModeDeadline, baseStr, "", "", targetDate, deadline,
			input.OffsetYears, input.OffsetMonths, input.OffsetDays)

	case dateWindowModeQuarterEndDeadline:
		qEnd, quarterLabel := quarterEndOf(baseDate)
		deadline, err := addCalendarOffset(qEnd, input.OffsetYears, input.OffsetMonths, input.OffsetDays)
		if err != nil {
			return ruleCalcErrorResult(ruleCalcOpDateWindow, err.Error()), nil
		}
		return buildDeadlineResult(dateWindowModeQuarterEndDeadline, baseStr, quarterLabel, qEnd.Format(dateLayoutISO),
			targetDate, deadline, input.OffsetYears, input.OffsetMonths, input.OffsetDays)

	default:
		return ruleCalcErrorResult(ruleCalcOpDateWindow,
			fmt.Sprintf("unsupported date_window mode %q: must be one of %s, %s, %s",
				mode, dateWindowModeDeadline, dateWindowModeDiff, dateWindowModeQuarterEndDeadline)), nil
	}
}

func (t *RuleCalcTool) now() time.Time {
	if t != nil && t.nowFunc != nil {
		return t.nowFunc()
	}
	return time.Now()
}

func buildDeadlineResult(
	mode, baseStr, quarterLabel, quarterEndStr string,
	targetDate, deadline time.Time,
	offsetYears, offsetMonths, offsetDays int,
) (*types.ToolResult, error) {
	deadlineStr := deadline.Format(dateLayoutISO)
	targetStr := targetDate.Format(dateLayoutISO)
	delta := calendarDaysBetween(targetDate, deadline) // deadline - target

	onTime := delta >= 0
	var daysRemaining, daysOverdue int64
	if onTime {
		daysRemaining = delta
	} else {
		daysOverdue = -delta
	}

	prefix := ""
	if quarterEndStr != "" {
		prefix = fmt.Sprintf("报告期 %s（季末 %s），", quarterLabel, quarterEndStr)
	}

	var summary string
	switch {
	case onTime && daysRemaining == 0:
		summary = fmt.Sprintf("%s截止日期 %s，目标日期 %s，按时完成（当日截止，剩余 0 天）", prefix, deadlineStr, targetStr)
	case onTime:
		summary = fmt.Sprintf("%s截止日期 %s，目标日期 %s，按时完成（距截止日剩余 %d 天）", prefix, deadlineStr, targetStr, daysRemaining)
	default:
		summary = fmt.Sprintf("%s截止日期 %s，目标日期 %s，已逾期 %d 天", prefix, deadlineStr, targetStr, daysOverdue)
	}

	payload := map[string]interface{}{
		"operation":         ruleCalcOpDateWindow,
		"mode":              mode,
		"base_date":         baseStr,
		"target_date":       targetStr,
		"offset_years":      offsetYears,
		"offset_months":     offsetMonths,
		"offset_days":       offsetDays,
		"deadline":          deadlineStr,
		"on_time":           onTime,
		"days_remaining":    daysRemaining,
		"days_overdue":      daysOverdue,
		"formatted_summary": summary,
	}
	if quarterEndStr != "" {
		payload["quarter"] = quarterLabel
		payload["quarter_end"] = quarterEndStr
	}
	return ruleCalcSuccessResult(payload)
}

func parseISODate(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if len(s) != len(dateLayoutISO) {
		return time.Time{}, fmt.Errorf("expected YYYY-MM-DD date, got %q", raw)
	}
	parsed, err := time.Parse(dateLayoutISO, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("expected valid YYYY-MM-DD date, got %q", raw)
	}
	if parsed.Year() < minSupportedYear || parsed.Year() > maxSupportedYear {
		return time.Time{}, fmt.Errorf("date year %d out of supported range [%d, %d]",
			parsed.Year(), minSupportedYear, maxSupportedYear)
	}
	return time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, time.UTC), nil
}

func validateDateOffsets(years, months, days int) error {
	if years < -maxDateOffsetYears || years > maxDateOffsetYears {
		return fmt.Errorf("offset_years %d out of allowed range [%d, %d]", years, -maxDateOffsetYears, maxDateOffsetYears)
	}
	if months < -maxDateOffsetMonths || months > maxDateOffsetMonths {
		return fmt.Errorf("offset_months %d out of allowed range [%d, %d]", months, -maxDateOffsetMonths, maxDateOffsetMonths)
	}
	if days < -maxDateOffsetDays || days > maxDateOffsetDays {
		return fmt.Errorf("offset_days %d out of allowed range [%d, %d]", days, -maxDateOffsetDays, maxDateOffsetDays)
	}
	return nil
}

// addCalendarOffset adds years and months with end-of-month clamping (e.g.
// 2026-01-31 + 1 month -> 2026-02-28; 2024-01-31 + 1 month -> 2024-02-29),
// and then adds calendar days.
func addCalendarOffset(base time.Time, years, months, days int) (time.Time, error) {
	totalMonths := base.Year()*12 + int(base.Month()-1) + years*12 + months
	targetYear := floorDiv(totalMonths, 12)
	targetMonth := time.Month(floorMod(totalMonths, 12) + 1)
	if targetYear < minSupportedYear || targetYear > maxSupportedYear {
		return time.Time{}, fmt.Errorf("resulting year %d out of supported range [%d, %d]",
			targetYear, minSupportedYear, maxSupportedYear)
	}

	maxDay := daysInMonth(targetYear, targetMonth)
	targetDay := base.Day()
	if targetDay > maxDay {
		targetDay = maxDay
	}

	clamped := time.Date(targetYear, targetMonth, targetDay, 0, 0, 0, 0, time.UTC)
	result := clamped.AddDate(0, 0, days)
	if result.Year() < minSupportedYear || result.Year() > maxSupportedYear {
		return time.Time{}, fmt.Errorf("resulting date year %d out of supported range [%d, %d]",
			result.Year(), minSupportedYear, maxSupportedYear)
	}
	return result, nil
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func quarterEndOf(d time.Time) (time.Time, string) {
	q := (int(d.Month())-1)/3 + 1
	endMonth := time.Month(q * 3)
	endDay := daysInMonth(d.Year(), endMonth)
	return time.Date(d.Year(), endMonth, endDay, 0, 0, 0, 0, time.UTC), fmt.Sprintf("%04d-Q%d", d.Year(), q)
}

func floorDiv(a, b int) int {
	q := a / b
	r := a % b
	if r != 0 && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

func floorMod(a, b int) int {
	r := a % b
	if r < 0 {
		r += b
	}
	return r
}

// calendarDaysBetween returns exact calendar days (b - a) using proleptic
// Gregorian civil-to-days integer arithmetic (immune to DST and Duration overflow).
func calendarDaysBetween(a, b time.Time) int64 {
	return civilToDays(b.Year(), b.Month(), b.Day()) - civilToDays(a.Year(), a.Month(), a.Day())
}

func civilToDays(year int, month time.Month, day int) int64 {
	y := int64(year)
	m := int64(month)
	d := int64(day)
	if m <= 2 {
		y--
	}
	era := y / 400
	if y < 0 {
		era = (y - 399) / 400
	}
	yoe := y - era*400
	mp := m
	if mp > 2 {
		mp -= 3
	} else {
		mp += 9
	}
	doy := (153*mp+2)/5 + d - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

// ============================================================================
// Operation 3: formula_verify
// ============================================================================

func (t *RuleCalcTool) execFormulaVerify(input ruleCalcInput) (*types.ToolResult, error) {
	exprStr := strings.TrimSpace(input.Expression)
	if exprStr == "" {
		return ruleCalcErrorResult(ruleCalcOpFormulaVerify, "expression is required for formula_verify"), nil
	}
	if len(exprStr) > maxExpressionLength || utf8.RuneCountInString(exprStr) > maxExpressionLength {
		return ruleCalcErrorResult(ruleCalcOpFormulaVerify,
			fmt.Sprintf("expression exceeds maximum length of %d characters", maxExpressionLength)), nil
	}

	displayPrec := defaultFormulaPrecision
	if input.Precision != nil {
		if *input.Precision < 0 || *input.Precision > maxDisplayPrecision {
			return ruleCalcErrorResult(ruleCalcOpFormulaVerify,
				fmt.Sprintf("precision must be between 0 and %d, got %d", maxDisplayPrecision, *input.Precision)), nil
		}
		displayPrec = *input.Precision
	}

	tol := new(big.Rat)
	if input.Tolerance.set && strings.TrimSpace(input.Tolerance.raw) != "" {
		parsedTol, err := parseExactRat(input.Tolerance.raw)
		if err != nil {
			return ruleCalcErrorResult(ruleCalcOpFormulaVerify, fmt.Sprintf("invalid tolerance: %v", err)), nil
		}
		if parsedTol.Sign() < 0 {
			return ruleCalcErrorResult(ruleCalcOpFormulaVerify, "tolerance must be non-negative"), nil
		}
		tol = parsedTol
	}

	if len(input.Variables) > maxVariablesCount {
		return ruleCalcErrorResult(ruleCalcOpFormulaVerify,
			fmt.Sprintf("variables count %d exceeds maximum of %d", len(input.Variables), maxVariablesCount)), nil
	}

	vars := make(map[string]*big.Rat, len(input.Variables))
	for k, rawVal := range input.Variables {
		name := strings.TrimSpace(k)
		if name == "" {
			return ruleCalcErrorResult(ruleCalcOpFormulaVerify, "variable name cannot be empty"), nil
		}
		if len(name) > maxVariableNameLen {
			return ruleCalcErrorResult(ruleCalcOpFormulaVerify,
				fmt.Sprintf("variable name %q exceeds maximum length of %d", name, maxVariableNameLen)), nil
		}
		var dec flexibleDecimal
		if err := json.Unmarshal(rawVal, &dec); err != nil || !dec.set {
			return ruleCalcErrorResult(ruleCalcOpFormulaVerify,
				fmt.Sprintf("variable %q must be a decimal number or numeric string", k)), nil
		}
		ratVal, err := parseExactRat(dec.raw)
		if err != nil {
			return ruleCalcErrorResult(ruleCalcOpFormulaVerify,
				fmt.Sprintf("invalid value for variable %q: %v", k, err)), nil
		}
		vars[name] = ratVal
	}

	tokens, err := lexFormula(exprStr)
	if err != nil {
		return ruleCalcErrorResult(ruleCalcOpFormulaVerify, fmt.Sprintf("formula syntax error: %v", err)), nil
	}

	parser := &formulaParser{tokens: tokens}
	ast, err := parser.parse()
	if err != nil {
		return ruleCalcErrorResult(ruleCalcOpFormulaVerify, fmt.Sprintf("formula parse error: %v", err)), nil
	}

	ev := &formulaEvaluator{
		vars:      vars,
		tolerance: tol,
		used:      make(map[string]struct{}),
	}

	var (
		lhsStr  string
		rhsStr  string
		diffStr string
		passed  *bool
		valStr  string
		summary string
	)
	tolStr := formatRatCompact(tol, displayPrec)

	if cmpNode, ok := ast.(*cmpExprNode); ok {
		lhsVal, err := ev.evalNumeric(cmpNode.left, "left side of comparison")
		if err != nil {
			return ruleCalcErrorResult(ruleCalcOpFormulaVerify, err.Error()), nil
		}
		rhsVal, err := ev.evalNumeric(cmpNode.right, "right side of comparison")
		if err != nil {
			return ruleCalcErrorResult(ruleCalcOpFormulaVerify, err.Error()), nil
		}
		diff := new(big.Rat).Sub(lhsVal, rhsVal)
		if err := checkRatBounds(diff); err != nil {
			return ruleCalcErrorResult(ruleCalcOpFormulaVerify, err.Error()), nil
		}
		okPassed := compareRatsWithTolerance(lhsVal, rhsVal, cmpNode.op, tol)
		passed = &okPassed
		lhsStr = formatRatCompact(lhsVal, displayPrec)
		rhsStr = formatRatCompact(rhsVal, displayPrec)
		diffStr = formatRatCompact(diff, displayPrec)
		if okPassed {
			summary = fmt.Sprintf("公式核验通过：%s（左侧 %s，右侧 %s，差值 %s，容差 %s）",
				exprStr, lhsStr, rhsStr, diffStr, tolStr)
		} else {
			summary = fmt.Sprintf("公式核验不通过：%s（左侧 %s，右侧 %s，差值 %s，容差 %s）",
				exprStr, lhsStr, rhsStr, diffStr, tolStr)
		}
	} else {
		val, err := ev.eval(ast)
		if err != nil {
			return ruleCalcErrorResult(ruleCalcOpFormulaVerify, err.Error()), nil
		}
		if val.isBool {
			b := val.boolVal
			passed = &b
			if b {
				summary = fmt.Sprintf("公式核验通过：%s", exprStr)
			} else {
				summary = fmt.Sprintf("公式核验不通过：%s", exprStr)
			}
		} else {
			valStr = formatRatCompact(val.ratVal, displayPrec)
			summary = fmt.Sprintf("公式计算结果：%s = %s", exprStr, valStr)
		}
	}

	varsUsed := make([]string, 0, len(ev.used))
	for name := range ev.used {
		varsUsed = append(varsUsed, name)
	}
	sort.Strings(varsUsed)

	payload := map[string]interface{}{
		"operation":         ruleCalcOpFormulaVerify,
		"expression":        exprStr,
		"lhs":               lhsStr,
		"rhs":               rhsStr,
		"difference":        diffStr,
		"tolerance":         tolStr,
		"passed":            passed,
		"value":             valStr,
		"variables_used":    varsUsed,
		"formatted_summary": summary,
	}
	return ruleCalcSuccessResult(payload)
}

// ============================================================================
// Safe Formula Lexer, Parser & Evaluator (no eval, no regex backtracking)
// ============================================================================

type formulaTokenKind int

const (
	tokEOF formulaTokenKind = iota
	tokNumber
	tokBool
	tokIdent
	tokBracketVar
	tokPlus
	tokMinus
	tokStar
	tokSlash
	tokLParen
	tokRParen
	tokComma
	tokEQ
	tokNEQ
	tokLT
	tokLTE
	tokGT
	tokGTE
	tokAnd
	tokOr
	tokNot
)

type formulaToken struct {
	kind formulaTokenKind
	text string
	pos  int
}

func lexFormula(src string) ([]formulaToken, error) {
	tokens := make([]formulaToken, 0, 32)
	i := 0
	n := len(src)

	for i < n {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}

		// Bracketed 1104/EAST item variable: [G01_1.1], [4.1], etc.
		if c == '[' {
			start := i
			i++
			for i < n && src[i] != ']' {
				if src[i] == '[' || src[i] < 0x20 {
					return nil, fmt.Errorf("invalid character in bracketed variable at position %d", i)
				}
				i++
			}
			if i >= n {
				return nil, fmt.Errorf("unterminated bracketed variable starting at position %d", start)
			}
			inner := strings.TrimSpace(src[start+1 : i])
			if inner == "" {
				return nil, fmt.Errorf("empty bracketed variable at position %d", start)
			}
			if len(inner)+2 > maxVariableNameLen {
				return nil, fmt.Errorf("bracketed variable at position %d exceeds maximum length", start)
			}
			i++ // consume ']'
			tokens = append(tokens, formulaToken{
				kind: tokBracketVar,
				text: "[" + inner + "]",
				pos:  start,
			})
			continue
		}

		// Number literal: digits, optional '.', optional scientific exponent.
		if (c >= '0' && c <= '9') || (c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
			start := i
			hasDot := false
			for i < n {
				ch := src[i]
				if ch >= '0' && ch <= '9' {
					i++
				} else if ch == '.' && !hasDot {
					hasDot = true
					i++
				} else {
					break
				}
			}
			if i < n && (src[i] == 'e' || src[i] == 'E') {
				expPos := i
				i++
				if i < n && (src[i] == '+' || src[i] == '-') {
					i++
				}
				digitStart := i
				for i < n && src[i] >= '0' && src[i] <= '9' {
					i++
				}
				if i == digitStart {
					return nil, fmt.Errorf("malformed scientific notation exponent at position %d", expPos)
				}
			}
			tokens = append(tokens, formulaToken{
				kind: tokNumber,
				text: src[start:i],
				pos:  start,
			})
			continue
		}

		// Two-character and single-character operators / punctuation.
		switch c {
		case '+':
			tokens = append(tokens, formulaToken{kind: tokPlus, text: "+", pos: i})
			i++
			continue
		case '-':
			tokens = append(tokens, formulaToken{kind: tokMinus, text: "-", pos: i})
			i++
			continue
		case '*':
			tokens = append(tokens, formulaToken{kind: tokStar, text: "*", pos: i})
			i++
			continue
		case '/':
			tokens = append(tokens, formulaToken{kind: tokSlash, text: "/", pos: i})
			i++
			continue
		case '(':
			tokens = append(tokens, formulaToken{kind: tokLParen, text: "(", pos: i})
			i++
			continue
		case ')':
			tokens = append(tokens, formulaToken{kind: tokRParen, text: ")", pos: i})
			i++
			continue
		case ',':
			tokens = append(tokens, formulaToken{kind: tokComma, text: ",", pos: i})
			i++
			continue
		case '=':
			if i+1 < n && src[i+1] == '=' {
				tokens = append(tokens, formulaToken{kind: tokEQ, text: "==", pos: i})
				i += 2
			} else {
				tokens = append(tokens, formulaToken{kind: tokEQ, text: "=", pos: i})
				i++
			}
			continue
		case '!':
			if i+1 < n && src[i+1] == '=' {
				tokens = append(tokens, formulaToken{kind: tokNEQ, text: "!=", pos: i})
				i += 2
				continue
			}
			return nil, fmt.Errorf("unexpected character '!' at position %d (use 'NOT' or '!=')", i)
		case '<':
			if i+1 < n && src[i+1] == '=' {
				tokens = append(tokens, formulaToken{kind: tokLTE, text: "<=", pos: i})
				i += 2
			} else if i+1 < n && src[i+1] == '>' {
				tokens = append(tokens, formulaToken{kind: tokNEQ, text: "<>", pos: i})
				i += 2
			} else {
				tokens = append(tokens, formulaToken{kind: tokLT, text: "<", pos: i})
				i++
			}
			continue
		case '>':
			if i+1 < n && src[i+1] == '=' {
				tokens = append(tokens, formulaToken{kind: tokGTE, text: ">=", pos: i})
				i += 2
			} else {
				tokens = append(tokens, formulaToken{kind: tokGT, text: ">", pos: i})
				i++
			}
			continue
		}

		// Identifier or keyword (ASCII or Unicode letters, '_', digits, internal '.').
		r, size := utf8.DecodeRuneInString(src[i:])
		if r == utf8.RuneError && size == 1 {
			return nil, fmt.Errorf("invalid UTF-8 byte at position %d", i)
		}
		if unicode.IsLetter(r) || r == '_' {
			start := i
			i += size
			for i < n {
				nr, nsize := utf8.DecodeRuneInString(src[i:])
				if nr == utf8.RuneError && nsize == 1 {
					return nil, fmt.Errorf("invalid UTF-8 byte at position %d", i)
				}
				if unicode.IsLetter(nr) || unicode.IsDigit(nr) || nr == '_' || nr == '.' {
					i += nsize
					continue
				}
				break
			}
			word := src[start:i]
			if len(word) > maxVariableNameLen {
				return nil, fmt.Errorf("identifier at position %d exceeds maximum length", start)
			}
			switch strings.ToUpper(word) {
			case "AND":
				tokens = append(tokens, formulaToken{kind: tokAnd, text: word, pos: start})
			case "OR":
				tokens = append(tokens, formulaToken{kind: tokOr, text: word, pos: start})
			case "NOT":
				tokens = append(tokens, formulaToken{kind: tokNot, text: word, pos: start})
			case "TRUE":
				tokens = append(tokens, formulaToken{kind: tokBool, text: "TRUE", pos: start})
			case "FALSE":
				tokens = append(tokens, formulaToken{kind: tokBool, text: "FALSE", pos: start})
			default:
				tokens = append(tokens, formulaToken{kind: tokIdent, text: word, pos: start})
			}
			continue
		}

		return nil, fmt.Errorf("unexpected character %q at position %d", r, i)
	}

	tokens = append(tokens, formulaToken{kind: tokEOF, pos: n})
	return tokens, nil
}

// AST node types.
type formulaNode interface {
	formulaNodeMarker()
}

type numberNode struct {
	val *big.Rat
}

func (*numberNode) formulaNodeMarker() {}

type boolNode struct {
	val bool
}

func (*boolNode) formulaNodeMarker() {}

type varNode struct {
	name      string // canonical display name (e.g. "[4.1]" or "G01_1")
	bracketed bool
}

func (*varNode) formulaNodeMarker() {}

type unaryExprNode struct {
	op   formulaTokenKind
	expr formulaNode
}

func (*unaryExprNode) formulaNodeMarker() {}

type binaryExprNode struct {
	op    formulaTokenKind
	left  formulaNode
	right formulaNode
}

func (*binaryExprNode) formulaNodeMarker() {}

type cmpExprNode struct {
	op    formulaTokenKind
	left  formulaNode
	right formulaNode
}

func (*cmpExprNode) formulaNodeMarker() {}

type callExprNode struct {
	name string // uppercased function name
	args []formulaNode
}

func (*callExprNode) formulaNodeMarker() {}

type formulaParser struct {
	tokens []formulaToken
	pos    int
	nodes  int
	depth  int
}

func (p *formulaParser) peek() formulaToken {
	if p.pos >= len(p.tokens) {
		return formulaToken{kind: tokEOF}
	}
	return p.tokens[p.pos]
}

func (p *formulaParser) next() formulaToken {
	tok := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return tok
}

func (p *formulaParser) addNode() error {
	p.nodes++
	if p.nodes > maxASTNodes {
		return fmt.Errorf("expression exceeds maximum complexity limit (%d AST nodes)", maxASTNodes)
	}
	return nil
}

func (p *formulaParser) enterDepth() error {
	p.depth++
	if p.depth > maxASTDepth {
		return fmt.Errorf("expression exceeds maximum nesting depth (%d)", maxASTDepth)
	}
	return nil
}

func (p *formulaParser) leaveDepth() {
	p.depth--
}

func (p *formulaParser) parse() (formulaNode, error) {
	node, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokEOF {
		return nil, fmt.Errorf("unexpected token %q at position %d", p.peek().text, p.peek().pos)
	}
	return node, nil
}

func (p *formulaParser) parseOr() (formulaNode, error) {
	if err := p.enterDepth(); err != nil {
		return nil, err
	}
	defer p.leaveDepth()

	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokOr {
		p.next()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		if err := p.addNode(); err != nil {
			return nil, err
		}
		left = &binaryExprNode{op: tokOr, left: left, right: right}
	}
	return left, nil
}

func (p *formulaParser) parseAnd() (formulaNode, error) {
	left, err := p.parseNot()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAnd {
		p.next()
		right, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		if err := p.addNode(); err != nil {
			return nil, err
		}
		left = &binaryExprNode{op: tokAnd, left: left, right: right}
	}
	return left, nil
}

func (p *formulaParser) parseNot() (formulaNode, error) {
	if p.peek().kind == tokNot {
		p.next()
		if err := p.enterDepth(); err != nil {
			return nil, err
		}
		expr, err := p.parseNot()
		p.leaveDepth()
		if err != nil {
			return nil, err
		}
		if err := p.addNode(); err != nil {
			return nil, err
		}
		return &unaryExprNode{op: tokNot, expr: expr}, nil
	}
	return p.parseCmp()
}

func (p *formulaParser) parseCmp() (formulaNode, error) {
	left, err := p.parseAdd()
	if err != nil {
		return nil, err
	}
	switch p.peek().kind {
	case tokEQ, tokNEQ, tokLT, tokLTE, tokGT, tokGTE:
		opTok := p.next()
		right, err := p.parseAdd()
		if err != nil {
			return nil, err
		}
		if err := p.addNode(); err != nil {
			return nil, err
		}
		return &cmpExprNode{op: opTok.kind, left: left, right: right}, nil
	default:
		return left, nil
	}
}

func (p *formulaParser) parseAdd() (formulaNode, error) {
	left, err := p.parseMul()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokPlus || p.peek().kind == tokMinus {
		opTok := p.next()
		right, err := p.parseMul()
		if err != nil {
			return nil, err
		}
		if err := p.addNode(); err != nil {
			return nil, err
		}
		left = &binaryExprNode{op: opTok.kind, left: left, right: right}
	}
	return left, nil
}

func (p *formulaParser) parseMul() (formulaNode, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokStar || p.peek().kind == tokSlash {
		opTok := p.next()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		if err := p.addNode(); err != nil {
			return nil, err
		}
		left = &binaryExprNode{op: opTok.kind, left: left, right: right}
	}
	return left, nil
}

func (p *formulaParser) parseUnary() (formulaNode, error) {
	if p.peek().kind == tokPlus || p.peek().kind == tokMinus {
		opTok := p.next()
		if err := p.enterDepth(); err != nil {
			return nil, err
		}
		expr, err := p.parseUnary()
		p.leaveDepth()
		if err != nil {
			return nil, err
		}
		if err := p.addNode(); err != nil {
			return nil, err
		}
		return &unaryExprNode{op: opTok.kind, expr: expr}, nil
	}
	return p.parsePrimary()
}

func (p *formulaParser) parsePrimary() (formulaNode, error) {
	tok := p.peek()
	switch tok.kind {
	case tokNumber:
		p.next()
		rat, err := parseExactRat(tok.text)
		if err != nil {
			return nil, fmt.Errorf("invalid number literal %q at position %d: %w", tok.text, tok.pos, err)
		}
		if err := p.addNode(); err != nil {
			return nil, err
		}
		return &numberNode{val: rat}, nil

	case tokBool:
		p.next()
		if err := p.addNode(); err != nil {
			return nil, err
		}
		return &boolNode{val: tok.text == "TRUE"}, nil

	case tokBracketVar:
		p.next()
		if err := p.addNode(); err != nil {
			return nil, err
		}
		return &varNode{name: tok.text, bracketed: true}, nil

	case tokIdent:
		p.next()
		if p.peek().kind == tokLParen {
			p.next() // consume '('
			args := make([]formulaNode, 0, 4)
			if p.peek().kind != tokRParen {
				for {
					if len(args) >= maxFuncArgs {
						return nil, fmt.Errorf("function %s exceeds maximum of %d arguments", tok.text, maxFuncArgs)
					}
					arg, err := p.parseOr()
					if err != nil {
						return nil, err
					}
					args = append(args, arg)
					if p.peek().kind == tokComma {
						p.next()
						continue
					}
					break
				}
			}
			if p.peek().kind != tokRParen {
				return nil, fmt.Errorf("expected ')' to close function %s at position %d", tok.text, p.peek().pos)
			}
			p.next() // consume ')'
			if err := p.addNode(); err != nil {
				return nil, err
			}
			return &callExprNode{name: strings.ToUpper(tok.text), args: args}, nil
		}
		if err := p.addNode(); err != nil {
			return nil, err
		}
		return &varNode{name: tok.text, bracketed: false}, nil

	case tokLParen:
		p.next()
		inner, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokRParen {
			return nil, fmt.Errorf("expected ')' at position %d", p.peek().pos)
		}
		p.next()
		return inner, nil

	case tokEOF:
		return nil, fmt.Errorf("unexpected end of expression at position %d", tok.pos)

	default:
		return nil, fmt.Errorf("unexpected token %q at position %d", tok.text, tok.pos)
	}
}

type evalValue struct {
	isBool  bool
	boolVal bool
	ratVal  *big.Rat
}

type formulaEvaluator struct {
	vars      map[string]*big.Rat
	tolerance *big.Rat
	used      map[string]struct{}
	steps     int
}

func (e *formulaEvaluator) tick() error {
	e.steps++
	if e.steps > maxEvalSteps {
		return fmt.Errorf("formula evaluation exceeded maximum step limit (%d)", maxEvalSteps)
	}
	return nil
}

func (e *formulaEvaluator) evalNumeric(node formulaNode, contextDesc string) (*big.Rat, error) {
	v, err := e.eval(node)
	if err != nil {
		return nil, err
	}
	if v.isBool {
		return nil, fmt.Errorf("%s requires a numeric value, got boolean", contextDesc)
	}
	return v.ratVal, nil
}

func (e *formulaEvaluator) evalBool(node formulaNode, contextDesc string) (bool, error) {
	v, err := e.eval(node)
	if err != nil {
		return false, err
	}
	if !v.isBool {
		return false, fmt.Errorf("%s requires a boolean value, got numeric", contextDesc)
	}
	return v.boolVal, nil
}

func (e *formulaEvaluator) lookupVar(v *varNode) (*big.Rat, error) {
	if val, ok := e.vars[v.name]; ok {
		e.used[v.name] = struct{}{}
		return new(big.Rat).Set(val), nil
	}
	if v.bracketed {
		unwrapped := strings.TrimSuffix(strings.TrimPrefix(v.name, "["), "]")
		if val, ok := e.vars[unwrapped]; ok {
			e.used[v.name] = struct{}{}
			return new(big.Rat).Set(val), nil
		}
	} else {
		wrapped := "[" + v.name + "]"
		if val, ok := e.vars[wrapped]; ok {
			e.used[v.name] = struct{}{}
			return new(big.Rat).Set(val), nil
		}
	}
	return nil, fmt.Errorf("unknown variable %q", v.name)
}

func (e *formulaEvaluator) eval(node formulaNode) (evalValue, error) {
	if err := e.tick(); err != nil {
		return evalValue{}, err
	}

	switch n := node.(type) {
	case *numberNode:
		return evalValue{ratVal: new(big.Rat).Set(n.val)}, nil

	case *boolNode:
		return evalValue{isBool: true, boolVal: n.val}, nil

	case *varNode:
		val, err := e.lookupVar(n)
		if err != nil {
			return evalValue{}, err
		}
		return evalValue{ratVal: val}, nil

	case *unaryExprNode:
		switch n.op {
		case tokNot:
			b, err := e.evalBool(n.expr, "logical operator 'NOT'")
			if err != nil {
				return evalValue{}, err
			}
			return evalValue{isBool: true, boolVal: !b}, nil
		case tokPlus:
			r, err := e.evalNumeric(n.expr, "unary '+'")
			if err != nil {
				return evalValue{}, err
			}
			return evalValue{ratVal: r}, nil
		case tokMinus:
			r, err := e.evalNumeric(n.expr, "unary '-'")
			if err != nil {
				return evalValue{}, err
			}
			return evalValue{ratVal: new(big.Rat).Neg(r)}, nil
		default:
			return evalValue{}, fmt.Errorf("unsupported unary operator")
		}

	case *binaryExprNode:
		switch n.op {
		case tokAnd:
			left, err := e.evalBool(n.left, "logical operator 'AND'")
			if err != nil {
				return evalValue{}, err
			}
			if !left {
				return evalValue{isBool: true, boolVal: false}, nil
			}
			right, err := e.evalBool(n.right, "logical operator 'AND'")
			if err != nil {
				return evalValue{}, err
			}
			return evalValue{isBool: true, boolVal: right}, nil

		case tokOr:
			left, err := e.evalBool(n.left, "logical operator 'OR'")
			if err != nil {
				return evalValue{}, err
			}
			if left {
				return evalValue{isBool: true, boolVal: true}, nil
			}
			right, err := e.evalBool(n.right, "logical operator 'OR'")
			if err != nil {
				return evalValue{}, err
			}
			return evalValue{isBool: true, boolVal: right}, nil

		case tokPlus, tokMinus, tokStar, tokSlash:
			left, err := e.evalNumeric(n.left, "arithmetic operator")
			if err != nil {
				return evalValue{}, err
			}
			right, err := e.evalNumeric(n.right, "arithmetic operator")
			if err != nil {
				return evalValue{}, err
			}
			out := new(big.Rat)
			switch n.op {
			case tokPlus:
				out.Add(left, right)
			case tokMinus:
				out.Sub(left, right)
			case tokStar:
				out.Mul(left, right)
			case tokSlash:
				if right.Sign() == 0 {
					return evalValue{}, errors.New("division by zero")
				}
				out.Quo(left, right)
			}
			if err := checkRatBounds(out); err != nil {
				return evalValue{}, err
			}
			return evalValue{ratVal: out}, nil
		default:
			return evalValue{}, fmt.Errorf("unsupported binary operator")
		}

	case *cmpExprNode:
		left, err := e.evalNumeric(n.left, "comparison operator")
		if err != nil {
			return evalValue{}, err
		}
		right, err := e.evalNumeric(n.right, "comparison operator")
		if err != nil {
			return evalValue{}, err
		}
		return evalValue{
			isBool:  true,
			boolVal: compareRatsWithTolerance(left, right, n.op, e.tolerance),
		}, nil

	case *callExprNode:
		return e.evalCall(n)

	default:
		return evalValue{}, errors.New("unsupported expression node")
	}
}

func (e *formulaEvaluator) evalCall(call *callExprNode) (evalValue, error) {
	switch call.name {
	case "ABS":
		if len(call.args) != 1 {
			return evalValue{}, fmt.Errorf("function ABS requires exactly 1 argument, got %d", len(call.args))
		}
		val, err := e.evalNumeric(call.args[0], "function ABS")
		if err != nil {
			return evalValue{}, err
		}
		return evalValue{ratVal: new(big.Rat).Abs(val)}, nil

	case "ROUND":
		if len(call.args) < 1 || len(call.args) > 2 {
			return evalValue{}, fmt.Errorf("function ROUND requires 1 or 2 arguments, got %d", len(call.args))
		}
		val, err := e.evalNumeric(call.args[0], "function ROUND")
		if err != nil {
			return evalValue{}, err
		}
		places := 0
		if len(call.args) == 2 {
			nRat, err := e.evalNumeric(call.args[1], "ROUND precision")
			if err != nil {
				return evalValue{}, err
			}
			if !nRat.IsInt() || !nRat.Num().IsInt64() {
				return evalValue{}, errors.New("ROUND precision must be an integer")
			}
			nInt := nRat.Num().Int64()
			if nInt < -maxRoundPrecision || nInt > maxRoundPrecision {
				return evalValue{}, fmt.Errorf("ROUND precision must be between %d and %d, got %d",
					-maxRoundPrecision, maxRoundPrecision, nInt)
			}
			places = int(nInt)
		}
		rounded := roundRatHalfAwayFromZero(val, places)
		if err := checkRatBounds(rounded); err != nil {
			return evalValue{}, err
		}
		return evalValue{ratVal: rounded}, nil

	case "MIN":
		if len(call.args) < 1 {
			return evalValue{}, errors.New("function MIN requires at least 1 argument")
		}
		best, err := e.evalNumeric(call.args[0], "function MIN")
		if err != nil {
			return evalValue{}, err
		}
		for _, arg := range call.args[1:] {
			v, err := e.evalNumeric(arg, "function MIN")
			if err != nil {
				return evalValue{}, err
			}
			if v.Cmp(best) < 0 {
				best = v
			}
		}
		return evalValue{ratVal: best}, nil

	case "MAX":
		if len(call.args) < 1 {
			return evalValue{}, errors.New("function MAX requires at least 1 argument")
		}
		best, err := e.evalNumeric(call.args[0], "function MAX")
		if err != nil {
			return evalValue{}, err
		}
		for _, arg := range call.args[1:] {
			v, err := e.evalNumeric(arg, "function MAX")
			if err != nil {
				return evalValue{}, err
			}
			if v.Cmp(best) > 0 {
				best = v
			}
		}
		return evalValue{ratVal: best}, nil

	case "SUM":
		if len(call.args) < 1 {
			return evalValue{}, errors.New("function SUM requires at least 1 argument")
		}
		sum := new(big.Rat)
		for _, arg := range call.args {
			v, err := e.evalNumeric(arg, "function SUM")
			if err != nil {
				return evalValue{}, err
			}
			sum.Add(sum, v)
			if err := checkRatBounds(sum); err != nil {
				return evalValue{}, err
			}
		}
		return evalValue{ratVal: sum}, nil

	case "IF":
		if len(call.args) != 3 {
			return evalValue{}, fmt.Errorf("function IF requires exactly 3 arguments, got %d", len(call.args))
		}
		cond, err := e.evalBool(call.args[0], "IF condition")
		if err != nil {
			return evalValue{}, err
		}
		if cond {
			return e.eval(call.args[1])
		}
		return e.eval(call.args[2])

	default:
		return evalValue{}, fmt.Errorf("unsupported function %q", call.name)
	}
}

func compareRatsWithTolerance(lhs, rhs *big.Rat, op formulaTokenKind, tol *big.Rat) bool {
	if tol == nil || tol.Sign() == 0 {
		cmp := lhs.Cmp(rhs)
		switch op {
		case tokEQ:
			return cmp == 0
		case tokNEQ:
			return cmp != 0
		case tokLT:
			return cmp < 0
		case tokLTE:
			return cmp <= 0
		case tokGT:
			return cmp > 0
		case tokGTE:
			return cmp >= 0
		default:
			return false
		}
	}

	diff := new(big.Rat).Sub(lhs, rhs)
	absDiff := new(big.Rat).Abs(diff)
	switch op {
	case tokEQ:
		return absDiff.Cmp(tol) <= 0
	case tokNEQ:
		return absDiff.Cmp(tol) > 0
	case tokLTE:
		// lhs <= rhs + tol  <=>  lhs - rhs <= tol
		return diff.Cmp(tol) <= 0
	case tokGTE:
		// lhs >= rhs - tol  <=>  rhs - lhs <= tol
		negDiff := new(big.Rat).Neg(diff)
		return negDiff.Cmp(tol) <= 0
	case tokLT:
		return diff.Sign() < 0
	case tokGT:
		return diff.Sign() > 0
	default:
		return false
	}
}

// ============================================================================
// Exact Rational Parsing, Bounds & Financial Half-Away-From-Zero Rounding
// ============================================================================

// parseExactRat parses a bounded decimal or scientific-notation string into an
// exact *big.Rat without float64 intermediate rounding or huge-exponent OOM risk.
func parseExactRat(raw string) (*big.Rat, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("empty numeric value")
	}
	if len(s) > maxNumberLiteralLen {
		return nil, fmt.Errorf("numeric value exceeds maximum length of %d characters", maxNumberLiteralLen)
	}
	if strings.Contains(s, "%") {
		return nil, fmt.Errorf("invalid numeric value %q (pass numeric value without '%%' and set as_percentage=true for percentage checks)", raw)
	}

	// Strict single-pass validation: [+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?
	idx := 0
	if s[idx] == '+' || s[idx] == '-' {
		idx++
	}
	intStart := idx
	for idx < len(s) && s[idx] >= '0' && s[idx] <= '9' {
		idx++
	}
	intDigits := idx - intStart

	fracDigits := 0
	if idx < len(s) && s[idx] == '.' {
		idx++
		fracStart := idx
		for idx < len(s) && s[idx] >= '0' && s[idx] <= '9' {
			idx++
		}
		fracDigits = idx - fracStart
	}
	if intDigits == 0 && fracDigits == 0 {
		return nil, fmt.Errorf("invalid decimal number %q", raw)
	}

	if idx < len(s) && (s[idx] == 'e' || s[idx] == 'E') {
		idx++
		expSignPos := idx
		if idx < len(s) && (s[idx] == '+' || s[idx] == '-') {
			idx++
		}
		expDigitsStart := idx
		for idx < len(s) && s[idx] >= '0' && s[idx] <= '9' {
			idx++
		}
		if idx == expDigitsStart {
			return nil, fmt.Errorf("invalid scientific exponent in %q", raw)
		}
		expVal, err := strconv.Atoi(s[expSignPos:idx])
		if err != nil || expVal < -maxScientificExp || expVal > maxScientificExp {
			return nil, fmt.Errorf("exponent out of allowed range [%d, %d] in %q",
				-maxScientificExp, maxScientificExp, raw)
		}
	}

	if idx != len(s) {
		return nil, fmt.Errorf("invalid decimal number %q", raw)
	}

	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, fmt.Errorf("failed to parse exact decimal %q", raw)
	}
	if err := checkRatBounds(r); err != nil {
		return nil, err
	}
	return r, nil
}

func checkRatBounds(r *big.Rat) error {
	if r == nil {
		return errors.New("nil rational value")
	}
	if r.Num().BitLen() > maxRatBitLen || r.Denom().BitLen() > maxRatBitLen {
		return errors.New("intermediate calculation exceeded exact rational precision/size limit")
	}
	return nil
}

func pow10(n int) *big.Int {
	if n <= 0 {
		return big.NewInt(1)
	}
	return new(big.Int).Exp(bigIntTen, big.NewInt(int64(n)), nil)
}

// roundScaledHalfAwayFromZero rounds rational num/den (den > 0) to the nearest
// integer using financial/Excel half-away-from-zero rounding (四舍五入).
func roundRatToIntHalfAwayFromZero(r *big.Rat) *big.Int {
	if r.Sign() == 0 {
		return big.NewInt(0)
	}
	neg := r.Sign() < 0
	absNum := new(big.Int).Abs(r.Num())
	den := r.Denom()

	q, rem := new(big.Int).QuoRem(absNum, den, new(big.Int))
	twiceRem := new(big.Int).Mul(rem, bigIntTwo)
	if twiceRem.Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if neg && q.Sign() > 0 {
		q.Neg(q)
	}
	return q
}

// roundRatHalfAwayFromZero rounds r to the requested decimal places using
// half-away-from-zero semantics (supports negative places like Excel ROUND(1234, -2)).
func roundRatHalfAwayFromZero(r *big.Rat, places int) *big.Rat {
	if places >= 0 {
		scale := pow10(places)
		scaled := new(big.Rat).Mul(r, new(big.Rat).SetInt(scale))
		q := roundRatToIntHalfAwayFromZero(scaled)
		return new(big.Rat).SetFrac(q, scale)
	}
	scale := pow10(-places)
	scaled := new(big.Rat).Quo(r, new(big.Rat).SetInt(scale))
	q := roundRatToIntHalfAwayFromZero(scaled)
	return new(big.Rat).SetInt(new(big.Int).Mul(q, scale))
}

// formatRatFixed formats r to exactly prec decimal places (prec >= 0) with
// half-away-from-zero rounding and never produces "-0.0000".
func formatRatFixed(r *big.Rat, prec int) string {
	scale := pow10(prec)
	scaled := new(big.Rat).Mul(r, new(big.Rat).SetInt(scale))
	q := roundRatToIntHalfAwayFromZero(scaled)

	if q.Sign() == 0 {
		if prec == 0 {
			return "0"
		}
		return "0." + strings.Repeat("0", prec)
	}

	neg := q.Sign() < 0
	digits := new(big.Int).Abs(q).String()
	if prec == 0 {
		if neg {
			return "-" + digits
		}
		return digits
	}

	if len(digits) <= prec {
		digits = strings.Repeat("0", prec-len(digits)+1) + digits
	}
	split := len(digits) - prec
	formatted := digits[:split] + "." + digits[split:]
	if neg {
		return "-" + formatted
	}
	return formatted
}

// formatSignedFixed formats r with an explicit leading "+" when the rounded
// output is strictly positive, "-" when negative, and no sign when zero.
func formatSignedFixed(r *big.Rat, prec int) string {
	formatted := formatRatFixed(r, prec)
	if strings.HasPrefix(formatted, "-") {
		return formatted
	}
	if isZeroFormattedDecimal(formatted) {
		return formatted
	}
	return "+" + formatted
}

func isZeroFormattedDecimal(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= '1' && s[i] <= '9' {
			return false
		}
	}
	return true
}

// formatRatCompact formats terminating decimals up to maxDisplayPrecision
// without trailing zeros (e.g. "0.3", "100"), and rounds non-terminating
// rationals (e.g. 1/3) to fallbackPrec places.
func formatRatCompact(r *big.Rat, fallbackPrec int) string {
	if r.Sign() == 0 {
		return "0"
	}
	// Check if denominator divides 10^maxDisplayPrecision (exact terminating decimal).
	if exact, ok := formatExactTerminatingDecimal(r, maxDisplayPrecision); ok {
		return exact
	}
	s := formatRatFixed(r, fallbackPrec)
	return trimTrailingDecimalZeros(s)
}

func formatExactTerminatingDecimal(r *big.Rat, maxFrac int) (string, bool) {
	if r.IsInt() {
		return r.Num().String(), true
	}
	// Copy denominator and factor out 2s and 5s.
	d := new(big.Int).Set(r.Denom())
	twos := 0
	fives := 0
	rem := new(big.Int)
	five := big.NewInt(5)
	for {
		q, rem2 := new(big.Int).QuoRem(d, bigIntTwo, rem)
		if rem2.Sign() != 0 {
			break
		}
		d = q
		twos++
		if twos > maxFrac {
			return "", false
		}
	}
	for {
		q, rem5 := new(big.Int).QuoRem(d, five, rem)
		if rem5.Sign() != 0 {
			break
		}
		d = q
		fives++
		if fives > maxFrac {
			return "", false
		}
	}
	if d.Cmp(big.NewInt(1)) != 0 {
		return "", false
	}
	fracDigits := twos
	if fives > fracDigits {
		fracDigits = fives
	}
	if fracDigits > maxFrac {
		return "", false
	}
	return trimTrailingDecimalZeros(formatRatFixed(r, fracDigits)), true
}

func trimTrailingDecimalZeros(s string) string {
	if !strings.Contains(s, ".") {
		return s
	}
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}
