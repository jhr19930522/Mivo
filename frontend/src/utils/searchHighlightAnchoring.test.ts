import assert from 'node:assert/strict'
import test from 'node:test'
import { resolvePdfSource, buildScannedPageNotice } from './pdfSourceLocate'
import { rangeForLines } from './sourceLocatorDom'
import { matchSpreadsheetSourceRows } from './spreadsheetSource'

test('converted Word/PPT preview PDF resolves exact page_no and narrows yellow text-layer highlight despite minor layout drift', async () => {
  const pages = [
    '封面页：觅知一期技术架构方案',
    '页眉-机密\n第二章 统一预览管线\n本地缓存转换后的 PDF 文档供前端统一渲染与高亮锚定。\n第 2 页',
    '第三章 验收结论',
  ]

  // Even when the full chunk quote differs slightly from LibreOffice PDF text
  // (e.g., running header/footer interleaved) or carries mapping="page"/"fuzzy",
  // resolvePdfSource jumps directly to page 2 and highlights the matched phrase.
  for (const mapping of ['exact', 'page', 'fuzzy'] as const) {
    const res = await resolvePdfSource(
      {
        token: 1,
        locators: [
          {
            type: 'pdf',
            mapping,
            page: 2,
            quote: '第二章 统一预览管线\n未在PDF中出现的批注内容\n本地缓存转换后的 PDF 文档供前端统一渲染与高亮锚定。',
          },
        ],
        quotes: ['本地缓存转换后的 PDF 文档供前端统一渲染与高亮锚定。'],
        sentence: '本地缓存转换后的 PDF 文档供前端统一渲染与高亮锚定。',
      },
      pages.length,
      async (p) => pages[p - 1]!,
    )

    assert.equal(res.targets.length, 1, `mapping=${mapping} must resolve target`)
    assert.equal(res.targets[0]?.page, 2)
    assert.equal(res.targets[0]?.granularity, 'text')
    assert.match(res.targets[0]?.quote || '', /本地缓存转换后的 PDF 文档/)
    assert.notEqual(res.targets[0]?.scanned, true)
  }
})

test('scanned PDF page lacking a selectable text layer jumps to exact page_no and builds page-top excerpt notice', async () => {
  const pages = ['目录页正文', '', '   \n\t  ', '第四页正文']
  const excerpt = '扫描件第三页：合同签署日期为 2026 年 12 月 1 日，金额 50 万元。'
  const request = {
    token: 2,
    locators: [{ type: 'pdf', mapping: 'exact', page: 3, quote: excerpt }],
    quotes: [excerpt],
    sentence: '合同签署日期为 2026 年 12 月 1 日',
    scope: excerpt,
  }

  const res = await resolvePdfSource(request, pages.length, async (p) => pages[p - 1]!)
  assert.equal(res.targets.length, 1)
  assert.equal(res.targets[0]?.page, 3)
  assert.equal(res.targets[0]?.granularity, 'page')
  assert.equal(res.targets[0]?.scanned, true)
  assert.ok(res.targets[0]?.quote && res.targets[0]!.quote.includes('合同签署日期'))

  const notice = buildScannedPageNotice(res.targets[0]!, request)
  assert.ok(notice, 'scanned page without text layer must produce a page-top highlight notice')
  assert.equal(notice.page, 3)
  assert.match(notice.excerpt, /合同签署日期为 2026 年 12 月 1 日/)

  // Text-layer matches never trigger the scanned fallback banner.
  assert.equal(
    buildScannedPageNotice({ page: 1, granularity: 'text', quote: '目录页正文' }, request),
    null,
  )
})

test('rangeForLines resolves exact DOM Range for 1-based line_start..line_end across syntax-highlighted code spans', () => {
  type FakeTextNode = {
    nodeType: number
    nodeValue: string
    parentElement: FakeElement | null
    ownerDocument: FakeDocument
  }
  type FakeElement = {
    tagName: string
    parentElement: FakeElement | null
    children: Array<FakeElement | FakeTextNode>
    ownerDocument: FakeDocument
  }
  type FakeRange = {
    startContainer: FakeTextNode | null
    startOffset: number
    endContainer: FakeTextNode | null
    endOffset: number
    setStart(node: FakeTextNode, offset: number): void
    setEnd(node: FakeTextNode, offset: number): void
    toString(): string
  }
  type FakeDocument = {
    createTreeWalker(root: FakeElement): { nextNode(): FakeTextNode | null }
    createRange(): FakeRange
  }

  const textNodes: FakeTextNode[] = []
  const doc: FakeDocument = {
    createTreeWalker() {
      let idx = 0
      return {
        nextNode() {
          return textNodes[idx++] || null
        },
      }
    },
    createRange() {
      const range: FakeRange = {
        startContainer: null,
        startOffset: 0,
        endContainer: null,
        endOffset: 0,
        setStart(node, offset) {
          this.startContainer = node
          this.startOffset = offset
        },
        setEnd(node, offset) {
          this.endContainer = node
          this.endOffset = offset
        },
        toString() {
          if (!this.startContainer || !this.endContainer) return ''
          const sIdx = textNodes.indexOf(this.startContainer)
          const eIdx = textNodes.indexOf(this.endContainer)
          if (sIdx < 0 || eIdx < 0) return ''
          if (sIdx === eIdx) return this.startContainer.nodeValue.slice(this.startOffset, this.endOffset)
          let out = this.startContainer.nodeValue.slice(this.startOffset)
          for (let i = sIdx + 1; i < eIdx; i++) out += textNodes[i]!.nodeValue
          out += this.endContainer.nodeValue.slice(0, this.endOffset)
          return out
        },
      }
      return range
    },
  }

  const root: FakeElement = { tagName: 'CODE', parentElement: null, children: [], ownerDocument: doc }
  const makeSpan = (text: string) => {
    const span: FakeElement = { tagName: 'SPAN', parentElement: root, children: [], ownerDocument: doc }
    const tn: FakeTextNode = { nodeType: 3, nodeValue: text, parentElement: span, ownerDocument: doc }
    span.children.push(tn)
    root.children.push(span)
    textNodes.push(tn)
  }

  // Simulate hljs token spans split across 5 lines of TypeScript code.
  makeSpan('export ')
  makeSpan('const VERSION = 1\n')
  makeSpan('export function ')
  makeSpan('authorizeSpace(role: string) {\n')
  makeSpan('  if (role === ')
  makeSpan("'space_admin'")
  makeSpan(') return true\n')
  makeSpan('  return false\n')
  makeSpan('}\n')

  ;(globalThis as any).NodeFilter = { SHOW_TEXT: 4, FILTER_ACCEPT: 1, FILTER_REJECT: 2 }
  const range = rangeForLines(root as unknown as Node, 2, 3)
  assert.ok(range, 'must produce a non-null Range for lines 2..3')
  assert.equal(
    range.toString(),
    "export function authorizeSpace(role: string) {\n  if (role === 'space_admin') return true",
  )

  // Out-of-bounds line range returns null safely.
  assert.equal(rangeForLines(root as unknown as Node, 99, 100), null)
})

test('matchSpreadsheetSourceRows verifies DocReader ExcelParser key-value row quotes while preserving numeric strictness', () => {
  const rows = [
    { number: 1, cells: ['项目', '预算', '负责人'] },
    { number: 2, cells: ['觅知一期', '120', '张三'] },
    { number: 3, cells: ['觅知二期', '12.5', '李四'] },
  ]

  const matched = matchSpreadsheetSourceRows(
    {
      type: 'sheet',
      mapping: 'exact',
      sheet: '研发预算',
      row_start: 2,
      row_end: 2,
      quote: 'A: 觅知一期,B: 120,C: 张三',
    },
    rows,
  )
  assert.deepEqual(matched, [rows[1]])

  // Changed numeric value (125 vs 12.5) must still be rejected.
  const rejected = matchSpreadsheetSourceRows(
    {
      type: 'sheet',
      mapping: 'exact',
      sheet: '研发预算',
      row_start: 3,
      row_end: 3,
      quote: 'A: 觅知二期,B: 125,C: 李四',
    },
    rows,
  )
  assert.deepEqual(rejected, [])
})
