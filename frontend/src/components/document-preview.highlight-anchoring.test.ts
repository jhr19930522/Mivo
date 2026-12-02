import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import { DOMParser } from '@xmldom/xmldom'
import ts from 'typescript'
import { createRenderer, h, nextTick, reactive, ref } from 'vue'
import * as XLSX from 'xlsx'
import { matchSpreadsheetSourceRows, spreadsheetScopeCovered } from '../utils/spreadsheetSource'
import { findInText, type SourceLocateRequest, type SourceLocator } from '../utils/sourceLocator'
import { rangeForLines } from '../utils/sourceLocatorDom'
import * as pdfSourceLocate from '../utils/pdfSourceLocate'

const require = createRequire(import.meta.url)

// Extract locateExcel + locateText + locateMarkdown from document-preview.vue
const previewSource = readFileSync(new URL('./document-preview.vue', import.meta.url), 'utf8')
const excelStart = previewSource.indexOf('function sheetRows(')
const excelEnd = previewSource.indexOf('\nfunction locateEpub(', excelStart)
const textStart = previewSource.indexOf('function locateText(')
const textEnd = previewSource.indexOf('\nfunction locateImage(', textStart)
assert.ok(excelStart >= 0 && excelEnd > excelStart && textStart >= 0 && textEnd > textStart)

const compiledLocate = ts.transpileModule(
  `${previewSource.slice(excelStart, excelEnd)}\n${previewSource.slice(textStart, textEnd)}`,
  { compilerOptions: { target: ts.ScriptTarget.ES2022 } },
).outputText

test('Excel search hit switches activeExcelSheet tab to matched sheet, scrolls, and highlights matched rows', () => {
  const book = XLSX.utils.book_new()
  XLSX.utils.book_append_sheet(
    book,
    XLSX.utils.aoa_to_sheet([
      ['部门', '状态'],
      ['市场部', '已完成'],
    ]),
    '概览',
  )
  XLSX.utils.book_append_sheet(
    book,
    XLSX.utils.aoa_to_sheet([
      ['项目', '预算'],
      ['觅知一期', '120万'],
      ['觅知二期', '200万'],
    ]),
    '研发预算',
  )
  const parsed = XLSX.read(XLSX.write(book, { type: 'buffer', bookType: 'xlsx' }), { type: 'buffer' })
  const tables = parsed.SheetNames.map((name, index) => {
    const html = XLSX.utils.sheet_to_html(parsed.Sheets[name]!, { id: `sheet-${index}` })
    const doc = new DOMParser().parseFromString(html, 'text/html')
    const cells: { id: string; closest: () => any }[] = []
    const rows = Array.from(doc.getElementsByTagName('tr')).flatMap((tr) => {
      const tds = Array.from(tr.getElementsByTagName('td'))
      const first = tds.find((td) => /-[A-Z]+(\d+)$/.test(td.getAttribute('id') || ''))
      if (!first) return []
      const row = {
        number: Number(/-[A-Z]+(\d+)$/.exec(first.getAttribute('id')!)![1]),
        querySelectorAll: () => tds,
      }
      cells.push(
        ...tds.map((td) => ({
          id: td.getAttribute('id')!,
          closest: () => row,
        })),
      )
      return [row]
    })
    return { rows, querySelectorAll: () => cells }
  })

  const box = {
    querySelector(selector: string) {
      const match = /^#(?:user-content-)?sheet-(\d+)$/.exec(selector)
      return match ? tables[Number(match[1])] : null
    },
  }
  const activeExcelSheet = ref(0)
  const marks: any[][] = []
  const revealed: any[] = []
  const ctx = runInNewContext(`${compiledLocate}\n({ locateExcel })`, {
    previewContent: { value: box },
    previewType: { value: 'excel' },
    previewExt: 'xlsx',
    excelSheetNames: parsed.SheetNames,
    activeExcelSheet,
    matchSpreadsheetSourceRows,
    spreadsheetScopeCovered,
    commitMarks: (_ranges: unknown[], els: any[]) => marks.push(els),
    reveal: (_box: unknown, target: any) => revealed.push(target),
    NOT_FOUND: { found: false, precise: false },
    locateQuote: () => ({ found: false, precise: false }),
    evidenceQuotes: (req: SourceLocateRequest) => (req.scope ? [req.scope] : req.quotes),
    shouldPrettyPrintJson: () => false,
    rangeForOffsets: () => null,
    rangeForLines,
    findInText,
    findMarkdownSourceRange: () => null,
  }) as { locateExcel(req: SourceLocateRequest): any }

  const locator: SourceLocator = {
    type: 'sheet',
    mapping: 'exact',
    sheet: '研发预算',
    row_start: 2,
    row_end: 3,
    quote: '| 觅知一期 | 120万 |\n| 觅知二期 | 200万 |',
  }
  const res = ctx.locateExcel({
    token: 1,
    locators: [locator],
    quotes: [],
    scope: `# 研发预算\n${locator.quote}`,
  })
  assert.equal(res.found, true)
  assert.equal(activeExcelSheet.value, 1, 'must switch active sheet tab to Sheet 2 (研发预算)')
  assert.deepEqual(Array.from(marks[0]), tables[1]!.rows.slice(1, 3))
  assert.equal(revealed[0], tables[1]!.rows[1])
})

test('Code/TXT search hit highlights matched line_start..line_end range inside drawer', () => {
  const lines = [
    'package space\n',
    'func CanDownload(role string) bool {\n',
    '  return role != ""\n',
    '}\n',
  ]
  const textNodes: any[] = []
  const doc = {
    createTreeWalker() {
      let i = 0
      return { nextNode: () => textNodes[i++] || null }
    },
    createRange() {
      return {
        startContainer: null as any,
        startOffset: 0,
        endContainer: null as any,
        endOffset: 0,
        setStart(n: any, o: number) { this.startContainer = n; this.startOffset = o },
        setEnd(n: any, o: number) { this.endContainer = n; this.endOffset = o },
        toString() {
          const s = textNodes.indexOf(this.startContainer)
          const e = textNodes.indexOf(this.endContainer)
          if (s < 0 || e < 0) return ''
          if (s === e) return this.startContainer.nodeValue.slice(this.startOffset, this.endOffset)
          let out = this.startContainer.nodeValue.slice(this.startOffset)
          for (let k = s + 1; k < e; k++) out += textNodes[k].nodeValue
          return out + this.endContainer.nodeValue.slice(0, this.endOffset)
        },
      }
    },
  }
  const codeEl: any = { tagName: 'CODE', parentElement: null, ownerDocument: doc }
  for (const ln of lines) {
    textNodes.push({ nodeType: 3, nodeValue: ln, parentElement: codeEl, ownerDocument: doc })
  }
  const box = { querySelector: (sel: string) => (sel === 'code' ? codeEl : null) }
  ;(globalThis as any).NodeFilter = { SHOW_TEXT: 4, FILTER_ACCEPT: 1, FILTER_REJECT: 2 }

  const highlightedRanges: any[] = []
  const revealed: any[] = []
  const ctx = runInNewContext(`${compiledLocate}\n({ locateText })`, {
    previewContent: { value: box },
    previewType: { value: 'text' },
    previewExt: 'go',
    excelSheetNames: [],
    activeExcelSheet: ref(0),
    matchSpreadsheetSourceRows,
    spreadsheetScopeCovered,
    commitMarks: (ranges: any[]) => highlightedRanges.push(...ranges),
    reveal: (_box: unknown, target: any) => revealed.push(target),
    NOT_FOUND: { found: false, precise: false },
    locateQuote: () => ({ found: false, precise: false }),
    evidenceQuotes: (req: SourceLocateRequest) => (req.scope ? [req.scope] : req.quotes),
    shouldPrettyPrintJson: () => false,
    rangeForOffsets: () => null,
    rangeForLines,
    findInText,
    findMarkdownSourceRange: () => null,
  }) as { locateText(req: SourceLocateRequest): any }

  const res = ctx.locateText({
    token: 1,
    locators: [
      {
        type: 'text',
        mapping: 'exact',
        line_start: 2,
        line_end: 3,
        quote: 'func CanDownload(role string) bool { return role != "" }',
      },
    ],
    quotes: [],
    scope: 'func CanDownload(role string) bool {\n  return role != ""\n}',
  })
  assert.equal(res.found, true)
  assert.equal(res.precise, true)
  assert.equal(highlightedRanges.length, 1)
  assert.equal(
    highlightedRanges[0].toString(),
    'func CanDownload(role string) bool {\n  return role != ""',
  )
  assert.equal(revealed.length, 1)
})

test('Markdown locate falls back cleanly to locator quote when raw markdown match misses', () => {
  const quoteFallbacks: string[][] = []
  const box = {}
  const ctx = runInNewContext(`${compiledLocate}\n({ locateMarkdown })`, {
    previewContent: { value: box },
    previewType: { value: 'markdown' },
    previewExt: 'md',
    excelSheetNames: [],
    activeExcelSheet: ref(0),
    matchSpreadsheetSourceRows,
    spreadsheetScopeCovered,
    commitMarks: () => {},
    reveal: () => {},
    NOT_FOUND: { found: false, precise: false },
    locateQuote: (_root: unknown, _box: unknown, quotes: string[]) => {
      quoteFallbacks.push(quotes)
      return { found: true, precise: true }
    },
    evidenceQuotes: (req: SourceLocateRequest) => (req.scope ? [req.scope] : req.quotes),
    shouldPrettyPrintJson: () => false,
    rangeForOffsets: () => null,
    rangeForLines,
    findInText,
    findMarkdownSourceRange: () => null,
  }) as { locateMarkdown(req: SourceLocateRequest): any }

  const res = ctx.locateMarkdown({
    token: 1,
    locators: [{ type: 'text', mapping: 'exact', line_start: 5, line_end: 6, quote: '觅知一期工作台说明' }],
    quotes: ['觅知一期工作台说明'],
    sourceMarkdown: '## 已修改标题\n\n觅知一期工作台说明',
  })
  assert.equal(res.found, true)
  assert.ok(quoteFallbacks.length === 1 && quoteFallbacks[0]!.includes('觅知一期工作台说明'))
})

test('PdfSourceViewer jumps to exact page_no and displays non-intrusive page-top banner on scanned PDF page', async () => {
  const pdfViewerFile = fileURLToPath(new URL('./source-preview/PdfSourceViewer.vue', import.meta.url))
  const raw = readFileSync(pdfViewerFile, 'utf8')
  const { descriptor } = parse(raw, { filename: pdfViewerFile })
  const script = compileScript(descriptor, { id: 'pdf-viewer-scanned-test' }).content
    .replace('__expose({ relocate: () => applyLocate(props.locate) });', '')
    .replace('return __returned__', '__expose(__returned__); return __returned__')
    .replaceAll('import.meta.env.BASE_URL', "'/'")
  const compiled = ts.transpileModule(script, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText

  const fakePages = [
    { text: [{ str: '第一页文本', hasEOL: true }] },
    { text: [] }, // Scanned page 2: NO selectable text layer
    { text: [{ str: '第三页文本', hasEOL: true }] },
  ]
  const fakeDoc = {
    numPages: fakePages.length,
    async getPage(n: number) {
      return {
        getViewport: () => ({ width: 600, height: 800 }),
        getTextContent: async () => ({ items: fakePages[n - 1]!.text }),
        render: () => ({ promise: Promise.resolve(), cancel() {} }),
        streamTextContent: () => new ReadableStream(),
      }
    },
  }
  const exports: any = {}
  const emitted: any[] = []
  runInNewContext(compiled, {
    exports,
    require(name: string) {
      if (name === 'vue') return require('vue')
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
      if (name === '@/utils/pdfSourceLocate') return pdfSourceLocate
      if (name === '@/utils/sourceLocatorDom') return { findTextRanges: () => [] }
      if (name === './pdfjsLoader') {
        return {
          loadPdfJs: async () => ({
            getDocument: () => ({ promise: Promise.resolve(fakeDoc), destroy: async () => {} }),
            TextLayer: class { render() { return Promise.resolve() } cancel() {} },
          }),
        }
      }
      return {}
    },
    console,
    Uint8Array,
    ArrayBuffer,
    ReadableStream,
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} },
    document: { createElement: () => ({ style: { setProperty() {} }, querySelector: () => null, prepend() {}, after() {} }) },
    window: { devicePixelRatio: 1 },
  })

  const component = exports.default
  component.render = () => null
  const renderer = createRenderer<any, any>({
    createElement: () => ({}), createText: () => ({}), createComment: () => ({}),
    insert() {}, remove() {}, setElementText() {}, setText() {}, patchProp() {},
    parentNode: () => null, nextSibling: () => null,
  })
  const instance = ref<any>()
  const locateProp = ref<SourceLocateRequest | null>({
    token: 1,
    locators: [{ type: 'pdf', mapping: 'exact', page: 2, quote: '扫描件第 2 页：审批单号 MZ-2026-009' }],
    quotes: ['扫描件第 2 页：审批单号 MZ-2026-009'],
    sentence: '审批单号 MZ-2026-009',
  })
  const app = renderer.createApp({
    render: () =>
      h(component, {
        ref: instance,
        data: new Uint8Array([0x25, 0x50, 0x44, 0x46]).buffer,
        fileName: 'scanned-contract.pdf',
        locate: locateProp.value,
        onLocated: (r: any) => emitted.push(r),
      }),
  })
  app.mount({})
  await new Promise((r) => setTimeout(r, 20))
  await nextTick()

  try {
    assert.equal(instance.value.currentPage, 2, 'must jump directly to scanned page 2')
    assert.ok(instance.value.scannedNotice, 'must expose non-intrusive scannedNotice for page-top banner')
    assert.equal(instance.value.scannedNotice.page, 2)
    assert.match(instance.value.scannedNotice.excerpt, /审批单号 MZ-2026-009/)
    assert.equal(emitted.at(-1)?.found, true)
    assert.equal(emitted.at(-1)?.page, 2)
    assert.equal(emitted.at(-1)?.granularity, 'page')
    // Template must render the page-top banner
    assert.match(raw, /pdf-source-viewer__scanned-notice/, 'PdfSourceViewer template must render scanned page-top banner')
  } finally {
    app.unmount()
  }
})
