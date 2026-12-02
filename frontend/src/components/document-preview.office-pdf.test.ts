import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import { DOMParser } from '@xmldom/xmldom'
import ts from 'typescript'
import { createRenderer, h, ref } from 'vue'
import * as XLSX from 'xlsx'
import * as filePreview from '../utils/filePreview'
import { renderDocumentPreviewMarkdown } from '../utils/documentPreviewMarkdown'

const require = createRequire(import.meta.url)
const filename = fileURLToPath(new URL('./document-preview.vue', import.meta.url))
const rawSource = readFileSync(filename, 'utf8')
const { descriptor } = parse(rawSource, { filename })
const script = compileScript(descriptor, { id: 'preview-office-pdf-test' }).content
  .replace('__expose();', '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')
const compiled = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

const SAMPLE_PDF_BYTES = new TextEncoder().encode('%PDF-1.4\n1 0 obj<<>>endobj\n%%EOF\n')

type PreviewFixtureOptions = {
  knowledgeId?: string
  sourceBlob?: Blob
  fileName: string
  fileType: string
  sourceMode?: boolean
  previewStatus?: string
  canDownload?: boolean
  fetchKnowledgePreviewPdf?: (id: string) => Promise<any>
  previewKnowledgeFile?: (id: string) => Promise<Blob>
}

function mountPreview(opts: PreviewFixtureOptions) {
  const calls: string[] = []
  const exports: any = {}
  runInNewContext(compiled, {
    exports,
    require(name: string) {
      if (name === 'vue' || name === 'xlsx' || name === 'highlight.js') return require(name)
      if (name === '@/utils/filePreview') return filePreview
      if (name === '@/utils/documentPreviewMarkdown') return { renderDocumentPreviewMarkdown }
      if (name === '@/utils/markdownPreviewImages') {
        return {
          neutralizeRelativePreviewImages: (s: string) => s,
          PREVIEW_IMAGE_PAGE_SIZE: 50,
          rewriteKnowledgeMarkdownImages: async (md: string) => ({ markdown: md, objectUrls: [] }),
        }
      }
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
      if (name === '@/utils/security') {
        return {
          sanitizeHTML: (html: string) => html,
          sanitizeMarkdownHTML: (html: string) => html,
          hydrateProtectedFileImages: async () => {},
        }
      }
      if (name === '@/api/knowledge-base/index') {
        return {
          getKnowledgeDetails: async () => ({ data: {} }),
          listKnowledgeFiles: async () => ({ data: [], total: 0 }),
          previewKnowledgeFile: async (id: string) => {
            calls.push(`preview:${id}`)
            if (opts.previewKnowledgeFile) return opts.previewKnowledgeFile(id)
            return new Blob([SAMPLE_PDF_BYTES], { type: 'application/pdf' })
          },
          fetchKnowledgePreviewPdf: async (id: string) => {
            calls.push(`preview-pdf:${id}`)
            if (opts.fetchKnowledgePreviewPdf) return opts.fetchKnowledgePreviewPdf(id)
            return {
              status: 'ready',
              blob: new Blob([SAMPLE_PDF_BYTES], { type: 'application/pdf' }),
            }
          },
        }
      }
      return {}
    },
    Blob, TextDecoder, URL, console, setTimeout, clearTimeout,
    document: { addEventListener() {}, removeEventListener() {}, activeElement: {} },
    window: { addEventListener() {}, removeEventListener() {} },
  })

  const component = exports.default
  component.render = () => null
  const renderer = createRenderer<any, any>({
    createElement: () => ({}), createText: () => ({}), createComment: () => ({}),
    insert() {}, remove() {}, setElementText() {}, setText() {}, patchProp() {},
    parentNode: () => null, nextSibling: () => null,
  })
  const instance = ref<any>()
  const app = renderer.createApp({
    render: () => h(component, {
      ref: instance,
      knowledgeId: opts.knowledgeId,
      sourceBlob: opts.sourceBlob,
      fileName: opts.fileName,
      fileType: opts.fileType,
      sourceMode: opts.sourceMode ?? true,
      previewStatus: opts.previewStatus,
      canDownload: opts.canDownload ?? true,
      active: false,
    }),
  })
  app.mount({})
  return { vm: instance.value, calls, close: () => app.unmount() }
}

for (const ext of ['doc', 'docx', 'ppt', 'pptx']) {
  test(`knowledge ${ext} document routes through /preview-pdf into unified PDF.js viewer`, async () => {
    const f = mountPreview({
      knowledgeId: `doc-${ext}`,
      fileName: `中文示例.${ext}`,
      fileType: ext,
      sourceMode: true,
    })
    try {
      await f.vm.loadPreview()
      assert.deepEqual(f.calls, [`preview-pdf:doc-${ext}`])
      assert.equal(f.vm.error, '')
      assert.equal(f.vm.officePdfStatus, '')
      assert.equal(f.vm.previewType, 'pdf')
      assert.ok(f.vm.pdfData instanceof ArrayBuffer, 'converted Office doc must supply pdfData for PdfSourceViewer')
      assert.equal(new TextDecoder().decode(new Uint8Array(f.vm.pdfData)).startsWith('%PDF-'), true)
    } finally {
      f.close()
    }
  })
}

test('native PDF document with sourceMode routes into unified PDF.js viewer', async () => {
  const f = mountPreview({
    knowledgeId: 'doc-pdf',
    fileName: '架构白皮书.pdf',
    fileType: 'pdf',
    sourceMode: true,
  })
  try {
    await f.vm.loadPreview()
    assert.deepEqual(f.calls, ['preview:doc-pdf'])
    assert.equal(f.vm.previewType, 'pdf')
    assert.ok(f.vm.pdfData instanceof ArrayBuffer)
    assert.equal(f.vm.blobUrl, '')
  } finally {
    f.close()
  }
})

test('pending and failed Office PDF conversions surface clear non-blocking drawer status without error trap', async () => {
  for (const status of ['pending', 'failed'] as const) {
    const f = mountPreview({
      knowledgeId: `doc-${status}`,
      fileName: '汇报材料.pptx',
      fileType: 'pptx',
      previewStatus: status,
      fetchKnowledgePreviewPdf: async () => ({ status, message: `conversion ${status}` }),
    })
    try {
      await f.vm.loadPreview()
      assert.equal(f.vm.error, '')
      assert.equal(f.vm.officePdfStatus, status)
      assert.equal(f.vm.pdfData, null)
    } finally {
      f.close()
    }
  }
})

test('legacy .doc/.ppt opened from a raw sourceBlob without knowledgeId degrades to unsupported safely', async () => {
  const f = mountPreview({
    sourceBlob: new Blob([Uint8Array.from([0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1])]),
    fileName: 'legacy.doc',
    fileType: 'doc',
  })
  try {
    await f.vm.loadPreview()
    assert.equal(f.vm.previewType, 'unsupported')
    assert.equal(f.vm.error, '')
  } finally {
    f.close()
  }
})

test('multi-sheet Excel workbook renders lightweight read-only tables and tracks sheet list', async () => {
  const book = XLSX.utils.book_new()
  XLSX.utils.book_append_sheet(book, XLSX.utils.aoa_to_sheet([['项目', '预算'], ['觅知一期', '100']]), '概览')
  XLSX.utils.book_append_sheet(book, XLSX.utils.aoa_to_sheet([['部门', '人数'], ['研发', '24']]), '人员')
  const xlsxBytes = XLSX.write(book, { type: 'buffer', bookType: 'xlsx' })

  const f = mountPreview({
    sourceBlob: new Blob([xlsxBytes]),
    fileName: '2026预算.xlsx',
    fileType: 'xlsx',
  })
  try {
    await f.vm.loadPreview()
    assert.equal(f.vm.previewType, 'excel')
    assert.equal(f.vm.error, '')
    assert.deepEqual(Array.from(f.vm.excelSheetList), ['概览', '人员'])
    const doc = new DOMParser().parseFromString(`<div>${f.vm.excelHtml}</div>`, 'text/html')
    const tables = Array.from(doc.getElementsByTagName('table'))
    assert.equal(tables.length, 2)
    assert.equal(tables[0].getAttribute('id'), 'sheet-0')
    assert.equal(tables[1].getAttribute('id'), 'sheet-1')
    assert.match(f.vm.excelHtml, /觅知一期/)
    assert.match(f.vm.excelHtml, /研发/)
  } finally {
    f.close()
  }
})

test('Markdown and Code/TXT documents render natively with math and syntax highlighting', async () => {
  const md = mountPreview({
    sourceBlob: new Blob(['# 觅知文档\n\n行内公式 $E=mc^2$\n\n```ts\nconst x: number = 1\n```\n']),
    fileName: 'guide.md',
    fileType: 'md',
  })
  try {
    await md.vm.loadPreview()
    assert.equal(md.vm.previewType, 'markdown')
    assert.match(md.vm.markdownHtml, /katex/)
    assert.match(md.vm.markdownHtml, /const/)
  } finally {
    md.close()
  }

  const code = mountPreview({
    sourceBlob: new Blob(['export function greet(name: string) { return `Hello ${name}` }\n']),
    fileName: 'greet.ts',
    fileType: 'ts',
  })
  try {
    await code.vm.loadPreview()
    assert.equal(code.vm.previewType, 'text')
    assert.match(code.vm.highlightedCode, /hljs-keyword/)
  } finally {
    code.close()
  }
})

test('doc-content right-hand drawer enables unified PDF.js source-mode and wires previewStatus + download', () => {
  const docContentSource = readFileSync(new URL('./doc-content.vue', import.meta.url), 'utf8')
  const previewTagMatch = docContentSource.match(/<DocumentPreview[\s\S]*?\/>/)
  assert.ok(previewTagMatch, 'doc-content.vue must mount <DocumentPreview />')
  const tag = previewTagMatch[0]
  assert.match(tag, /source-mode|sourceMode/, 'doc-content.vue must enable source-mode for unified PDF.js rendering')
  assert.match(tag, /preview-status|previewStatus/, 'doc-content.vue must pass details.preview_status to DocumentPreview')
  assert.match(tag, /can-download|canDownload/, 'doc-content.vue must pass canDownloadKB for pending/failed download banner')
  assert.match(tag, /@download/, 'doc-content.vue must handle @download from DocumentPreview status banner')
})
