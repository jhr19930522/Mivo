package regulation

import "strings"

// Canonical section headings required in Regulatory Review Mode responses.
const (
	ReviewSectionIntent                = "## 意图拆解"
	ReviewSectionApplicableRegulations = "## 适用法规"
	ReviewSectionConflictCheck         = "## 冲突排查"
	ReviewSectionRuleVerification      = "## 规则校验"
	ReviewSectionConclusion            = "## 结论"
)

// ReviewModeSectionHeadings lists the required Review Mode Markdown section
// headings in canonical output order.
var ReviewModeSectionHeadings = []string{
	ReviewSectionIntent,
	ReviewSectionApplicableRegulations,
	ReviewSectionConflictCheck,
	ReviewSectionRuleVerification,
	ReviewSectionConclusion,
}

const reviewModePromptMarker = "## 法规审查模式输出要求（系统强制）"

const reviewModePromptBody = reviewModePromptMarker + `
当前处于法规审查模式。请作为审慎、严谨的金融监管合规推理助手，严格依据检索上下文按以下五个一级结构分节作答，并保持二级标题文本完全一致且按顺序输出：

## 意图拆解
- 拆解用户问题涉及的业务场景、适用主体、关键事实前提与核心合规关注点。

## 适用法规
- 列出检索上下文中直接适用的监管制度名称、文号（如有）、效力状态（如现行有效、部分修订等）及具体条款，并在列出条款后紧跟内联引用标签 <ref id="chunk://N"/>。

## 冲突排查
- 核查检索到的不同法规或条款之间是否存在口径差异、新旧制度衔接、上位法与下位法冲突、废止/修订或例外条款；如检索上下文未体现冲突，请明确说明「未发现条款冲突」。

## 规则校验
- 逐项将业务问题或待审查情形与适用条款的具体要件、指标阈值、时限及禁止性规定进行比对校验，并在每项校验依据后紧跟对应的 <ref id="chunk://N"/>。

## 结论
- 以清晰、可执行的条目给出最终合规审查结论与注意事项。
- **强制内联引用规则**：每一条关键法规结论后必须紧跟对应的内联引用 <ref id="chunk://N"/>，且该 chunk 原文必须直接支撑该条结论。
- **严禁编造引用**：若当前检索上下文中没有充分支撑某项判断的条款依据，**绝不要编造、猜测或借用无关的 <ref id="chunk://N"/>**，请直接不添加引用并明确说明「当前检索资料未覆盖该项依据，请人工核验原文」。
- **最小充分检索原则**：仅检索与用户提问直接相关的核心条款；一旦核心规则已有明确原文支撑，立即停止调用检索或阅读工具并输出完整答案，**不要**为了填满五个章节而扩散检索用户未提问的字段、报送频度/时限、主键校验或全量码值枚举；未涉及的维度请简述或注明「当前问题未涉及 / 检索资料未覆盖」。
- 不要直接输出 <kb .../> 标签；系统会在生成后自动将合法的 <ref id="chunk://N"/> 展开为标准条款引用。`

// ReviewModePrompt returns the structured Regulatory Review Mode instructions
// appended to the Reasoning Model's system prompt.
func ReviewModePrompt() string {
	return reviewModePromptBody
}

// AppendReviewModePrompt appends the Regulatory Review Mode prompt instructions
// to basePrompt. It is idempotent: calling it on a prompt that already contains
// the Review Mode block returns basePrompt unchanged.
func AppendReviewModePrompt(basePrompt string) string {
	if strings.Contains(basePrompt, reviewModePromptMarker) {
		return basePrompt
	}
	trimmed := strings.TrimRight(basePrompt, " \t\r\n")
	if trimmed == "" {
		return reviewModePromptBody
	}
	return trimmed + "\n\n" + reviewModePromptBody
}
