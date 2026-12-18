import assert from 'node:assert/strict'
import test from 'node:test'
import {
  classifyReviewHeading,
  hasCitationMarker,
  isReviewModeAnswer,
  parseReviewAnswer,
  splitConclusionItems,
  splitConclusionParagraphSentences,
} from './reviewSections.ts'

test('reporting answers keep both filing rules together and audit the opening conclusion', () => {
  const parsed = parseReviewAnswer([
    '## 核心结论',
    '按适用的填报说明确定栏位。<kb chunk_id="c1"/>',
    '## 填报细则',
    '- **纳入范围**：按报告期认定。',
    '- **剔除例外**：检索资料未明确剔除例外。',
    '## 监管依据',
    '填报说明 <kb chunk_id="c1"/>',
  ].join('\n'))
  assert.deepEqual(parsed.sections.map(s => s.kind), ['conclusion', 'rules', 'regulations'])
  assert.equal(parsed.sections[0]?.items[0]?.cited, true)
  assert.match(parsed.sections[1]!.body, /纳入范围[\s\S]*剔除例外/)
  assert.deepEqual(parsed.sections[1]!.filingRules, [
    { label: '纳入范围', markdown: '按报告期认定。' },
    { label: '剔除例外', markdown: '检索资料未明确剔除例外。' },
  ])
  assert.match(parsed.sections[2]!.body, /chunk_id="c1"/)
})

test('classifyReviewHeading detects canonical Chinese, numbered, and English review headings', () => {
  assert.equal(classifyReviewHeading('意图拆解'), 'intent')
  assert.equal(classifyReviewHeading('1. 意图拆解'), 'intent')
  assert.equal(classifyReviewHeading('Intent Breakdown'), 'intent')

  assert.equal(classifyReviewHeading('适用法规'), 'regulations')
  assert.equal(classifyReviewHeading('二、适用制度与条款'), 'regulations')
  assert.equal(classifyReviewHeading('Applicable Regulations'), 'regulations')

  assert.equal(classifyReviewHeading('冲突排查'), 'conflicts')
  assert.equal(classifyReviewHeading('【冲突分析】'), 'conflicts')
  assert.equal(classifyReviewHeading('Conflict Check'), 'conflicts')

  assert.equal(classifyReviewHeading('规则校验'), 'rules')
  assert.equal(classifyReviewHeading('Compliance Check'), 'rules')

  assert.equal(classifyReviewHeading('结论'), 'conclusion')
  assert.equal(classifyReviewHeading('五、审查结论'), 'conclusion')
  assert.equal(classifyReviewHeading('Key Findings'), 'conclusion')
  assert.equal(classifyReviewHeading('Conclusion'), 'conclusion')

  assert.equal(classifyReviewHeading('背景介绍'), 'other')
})

test('parseReviewAnswer parses all five review sections and preserves nested H3 subheadings inside sections', () => {
  const markdown = [
    '## 意图拆解',
    '核查零售信贷业务单笔超限审批权限。',
    '',
    '## 适用法规',
    '### 1. 授信审批管理办法',
    '第二十条第二款规定单笔超限须报分管行长审批 <kb doc="授信审批管理办法" chunk_id="c1" clause_key="art_20_p2" clause_label="第二十条第二款"/>。',
    '',
    '## 冲突排查',
    '旧版 2020 年办法已废止，以 2024 年修订版为准。',
    '',
    '## 规则校验',
    '申请金额 600 万元 > 500 万元阈值，触发二级审批。',
    '',
    '## 结论',
    '- 单笔 600 万元须提交总行授信审批委员会复核 <kb doc="授信审批管理办法" chunk_id="c1" clause_key="art_20_p2" clause_label="第二十条第二款"/>。',
    '- 建议同步补充客户近三年现金流尽调报告。',
  ].join('\n')

  const parsed = parseReviewAnswer(markdown)
  assert.equal(parsed.isReviewStructured, true)
  assert.deepEqual(
    parsed.sections.map((s) => s.kind),
    ['intent', 'regulations', 'conflicts', 'rules', 'conclusion'],
  )
  assert.ok(parsed.sections[1]!.body.includes('### 1. 授信审批管理办法'))

  const conclusion = parsed.sections[4]!
  assert.equal(conclusion.items.length, 2)
  assert.equal(conclusion.items[0]!.cited, true)
  assert.equal(conclusion.items[0]!.uncited, false)
  assert.equal(conclusion.items[1]!.cited, false)
  assert.equal(conclusion.items[1]!.uncited, true)
  assert.equal(conclusion.uncitedCount, 1)
  assert.equal(parsed.totalUncitedCount, 1)
})

test('splitConclusionParagraphSentences keeps trailing citations attached after period and flags uncited sentences', () => {
  const paragraph =
    '单笔超过 500 万元须报董事会审批。<kb doc="授权制度" chunk_id="c1" clause_label="第五条"/> 此外，该流程预计耗时约 3.5 个工作日。'
  const sentences = splitConclusionParagraphSentences(paragraph)
  assert.equal(sentences.length, 2)
  assert.equal(hasCitationMarker(sentences[0]!), true)
  assert.equal(hasCitationMarker(sentences[1]!), false)
  assert.ok(sentences[1]!.includes('3.5'), 'decimal numbers must not split sentences')

  const items = splitConclusionItems(paragraph, 'c')
  assert.equal(items.length, 2)
  assert.equal(items[0]!.uncited, false)
  assert.equal(items[1]!.uncited, true)
})

test('splitConclusionItems accepts rendered citation spans and ignores code fences and short lead-in labels', () => {
  const body = [
    '**综合结论：**',
    '',
    '1. 业务符合现行有效规定 <span class="citation citation-kb" data-chunk-id="c1">办法</span>。',
    '2. 需补充风控审批单。',
    '',
    '```json',
    '{ "status": "ok" }',
    '```',
  ].join('\n')

  const items = splitConclusionItems(body, 'concl')
  const uncited = items.filter((item) => item.uncited)
  assert.equal(uncited.length, 1)
  assert.ok(uncited[0]!.plainText.includes('需补充风控审批单'))
})

test('parseReviewAnswer ignores headings inside fenced code blocks and returns false for ordinary prose', () => {
  const plain = '这是一段普通回答。\n\n```markdown\n## 结论\n示例文本\n```'
  const parsed = parseReviewAnswer(plain)
  assert.equal(parsed.isReviewStructured, false)
  assert.equal(isReviewModeAnswer(plain), false)
  assert.equal(parsed.sections.length, 0)
})

test('splitConclusionItems treats opening thesis supported by immediately following cited basis paragraph as cited', () => {
  const parsed = parseReviewAnswer([
    '## 核心结论',
    '**是的，法人透支业务中实际透支的部分应在金融基础数据（金数）的单位贷款基础数据中报送**，具体计入“非同业单位贷款”；而账户中原有的存款余额部分仍在非同业单位存款中报送，两者需拆分、不得混报。',
    '',
    '依据《单位贷款（存量、发生、担保合同、担保物、单位贷款客户、单位贷款置换旧债）》填报说明第二章“单位贷款基础数据”第（7）条：法人透支账户指非同业单位存款账户开通透支功能，当企业有临时资金需求而存款账户余额不足时，可以使用透支额度对外支付的业务 <kb doc="单位贷款.pdf" chunk_id="c7"/>。',
    '## 填报细则',
    '- **纳入范围**：实际透支部分纳入单位贷款基础数据。',
    '- **剔除例外**：账户原有存款余额不纳入单位贷款。',
  ].join('\n'))

  const conclusion = parsed.sections[0]!
  assert.equal(conclusion.kind, 'conclusion')
  assert.equal(conclusion.items.length, 2)
  assert.equal(conclusion.items[0]!.uncited, false)
  assert.equal(conclusion.items[1]!.uncited, false)
  assert.equal(conclusion.uncitedCount, 0)
  assert.equal(parsed.totalUncitedCount, 0)
})

test('splitConclusionItems covers same-paragraph trailing citations and fully cited breakdown while keeping truly uncited claims flagged', () => {
  const sameParaTail = splitConclusionItems(
    '是的，该业务应纳入单位贷款报送。具体计入非同业单位贷款，存款余额仍计入存款 <kb doc="填报说明.pdf" chunk_id="c1"/>。',
    'tail',
  )
  assert.equal(sameParaTail.length, 2)
  assert.equal(sameParaTail.filter((i) => i.uncited).length, 0)

  const thesisPlusCitedList = splitConclusionItems(
    [
      '两个体系在同业存放与保证金口径认定上存在以下核心差异，需分别按各自制度填报：',
      '',
      '- **1104 G01**：按同业存放口径填报 <kb doc="1104.pdf" chunk_id="c1"/>。',
      '- **金融基础数据**：按对应存款指标拆分 <kb doc="金数.pdf" chunk_id="c2"/>。',
    ].join('\n'),
    'list',
  )
  assert.equal(thesisPlusCitedList.filter((i) => i.uncited).length, 0)

  const genuinelyUncited = splitConclusionItems(
    [
      '该笔业务应计入同业存放，且无需额外审批。',
      '',
      '另外，担保合同需在月底前单独补报 <kb doc="担保.pdf" chunk_id="c3"/>。',
    ].join('\n'),
    'real',
  )
  assert.equal(genuinelyUncited[0]!.uncited, true)
  assert.equal(genuinelyUncited[1]!.uncited, false)
})
