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

// ReviewModeSectionHeadings lists the general review template's headings in
// canonical conclusion-first order.
var ReviewModeSectionHeadings = []string{
	ReviewSectionConclusion,
	ReviewSectionIntent,
	ReviewSectionApplicableRegulations,
	ReviewSectionConflictCheck,
	ReviewSectionRuleVerification,
}

const reviewModePromptMarker = "## 法规审查模式输出要求（系统强制）"

const reviewModePromptBody = reviewModePromptMarker + `
根据本轮问题和对话上下文判断用户的主要业务目的。只选用以下一个模板，**必须结论先行**（首段首句即直接给出明确结论，随后再展开细则、依据或分析），严格按所列顺序输出二级标题，不输出模板名称、选择过程或开场白。所有判断均须依据检索到的原文。

【口径认定与填报规则】
用户主要询问报表指标如何认定、业务是否计入统计范围、填入哪一行或哪一栏、如何取数或剔除时，使用以下三段。例如“贴现资产逾期后在某表中计入哪一栏？”属于此场景。

## 核心结论
- 首句直接回答是否计入、填在哪里或如何取数，并在**首句结论句尾直接紧跟对应的 <ref id="chunk://N"/>**（不要把引用留到后续“依据……”段落才贴）。依据充分时写明表号、行列或指标名称；若无法唯一确定，先说明无法确定的事项，再指出需要补充的最少信息（如表号、报告期），不得猜测栏位。

## 填报细则
- **纳入范围**：说明哪些业务满足填报条件，结合提问中的业务状态、时点等事实说明如何适用。
- **剔除例外**：说明哪些情形应排除、改填其他栏位或避免重复统计。原文未说明例外时写明“检索资料未明确剔除例外”，不得推断为无例外。

## 监管依据
- 列出直接支持上述判断的制度或填报说明、适用版本和具体条款或指标位置，逐项对应结论与细则并附原文引用。不同版本口径有差异时，按报告期说明适用条件。

【通用合规审查】
其他问题使用以下五段，包括以违规判断、制度冲突或合规风险为主要目的的审查，即使问题提到了报表。

## 结论
- **先回复结论**：首句直接给出最终合规判断（如是否合规、是否适用、是否需要报批/报送或核心结论）并在**首句句尾直接紧跟 <ref id="chunk://N"/>**，再以清晰、可执行的条目补充关键合规结论与注意事项，并在每条关键结论后紧跟对应的 <ref id="chunk://N"/>。若检索依据不足以唯一确定，先说明无法确定的结论与缺失条件。

## 意图拆解
- 拆解用户问题涉及的业务场景、适用主体、关键事实前提与核心合规关注点。

## 适用法规
- 列出检索上下文中直接适用的监管制度名称、文号（如有）、效力状态（如现行有效、部分修订等）及具体条款，并在列出条款后紧跟内联引用标签 <ref id="chunk://N"/>。

## 冲突排查
- 核查检索到的不同法规或条款之间是否存在口径差异、新旧制度衔接、上位法与下位法冲突、废止/修订或例外条款；如检索上下文未体现冲突，请明确说明「未发现条款冲突」。

## 规则校验
- 逐项将业务问题或待审查情形与适用条款的具体要件、指标阈值、时限及禁止性规定进行比对校验，并在每项校验依据后紧跟对应的 <ref id="chunk://N"/>。

【两种模板共用的证据要求】
- **强制内联引用规则**：核心结论/结论模块的首句结论以及每一条独立关键结论句尾都必须直接紧跟对应的内联引用 <ref id="chunk://N"/>，不要仅把引用留到后续依据说明段落；且该 chunk 原文必须直接支撑该条结论。
- **严禁编造引用**：若当前检索上下文中没有充分支撑某项判断的条款依据，**绝不要编造、猜测或借用无关的 <ref id="chunk://N"/>**，请直接不添加引用并明确说明「当前检索资料未覆盖该项依据，请人工核验原文」。
- **最小充分检索原则**：优先利用已预检索（<prefetched_evidence>）中的原文与口径记录；当核心规则、对比双方口径及关键例外已有明确原文支撑时，立即停止检索并直接作答，不要重复发起同类搜索，避免扩展到无关字段、报送频度、主键校验或全量码值枚举。对比两个制度/指标口径时，在结论后用精炼对比表逐项列清「纳入范围 / 剔除例外 / 指标代码与表号 / 版本差异」。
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
