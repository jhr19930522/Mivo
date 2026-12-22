import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import { createRenderer, defineComponent, h, nextTick, reactive } from 'vue'
import { resolveReferenceSource, type ReferenceSourceTarget } from '../utils/referenceSources.ts'

const require = createRequire(import.meta.url)
const { descriptor } = parse(readFileSync(new URL('./ChatReferenceSourceView.vue', import.meta.url), 'utf8'))
const compiled = ts.transpileModule(compileScript(descriptor, {
  id: 'reference-source-test', inlineTemplate: true,
}).content, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText
const flush = async () => { await new Promise(resolve => setImmediate(resolve)); await nextTick() }
const citedMarkdown = '| Model | Flagged as AI | Judged human |\n| --- | --- | --- |\n| v2 | 11 / 210 (5%) | 95% |\n\nFlagged less than half as often as the previous release.'
const refs = [{ id: 'chunk-1', knowledge_id: 'manual-doc', knowledge_title: 'Model card', knowledge_source: 'manual', chunk_type: 'text', content: citedMarkdown }]
const target = resolveReferenceSource(refs, { chunkId: 'chunk-1', anchorText: '本次版本被标记的次数不到上一版本的一半。', openSource: true })!

async function fixture(options: {
  details?: Record<string, unknown>
  chunk?: Record<string, unknown>
  chunkError?: Error
  clause?: Record<string, unknown>
  target?: ReferenceSourceTarget
  extraProps?: Record<string, unknown>
} = {}) {
  const props = reactive({
    target: options.target || target,
    active: true,
    ...(options.extraProps || {}),
  })
  const requests: string[] = [], events: string[] = []
  let preview: any, mounts = 0, correctionModalProps: any = null
  const exports: any = {}
  const Preview = defineComponent({
    props: { knowledgeId: String, fileType: String, fileName: String, locate: Object, sourceMode: Boolean, active: Boolean, toolbarTarget: Object, fillHeight: Boolean, previewStatus: String, canDownload: Boolean },
    setup(p) { preview = p; mounts++; return () => h('preview') },
  })
  const CorrectionModalStub = defineComponent({
    props: { visible: Boolean, target: Object },
    setup(p) { correctionModalProps = p; return () => h('correction-modal') },
  })
  runInNewContext(compiled, { exports, console, require(name: string) {
    if (name === 'vue') return require('vue')
    if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
    if (name === 'vue-router') return { useRouter: () => ({ resolve: () => ({ href: '/knowledge' }) }) }
    // The KB-name lookup rides the shared keyed cache; in the sandbox it
    // resolves instantly so the provenance line renders deterministically.
    if (name === '@/stores/chatResources') return {
      useChatResourcesStore: () => ({ fetchKnowledgeBaseById: async () => ({ name: '测试知识库' }) }),
    }
    if (name === '@/api/knowledge-base/index') return {
      getKnowledgeDetails: async (id: string) => {
        requests.push(`details:${id}`)
        return { data: { type: 'manual', source: 'manual', file_type: 'manual', file_name: 'Model card.md', file_path: '', ...options.details } }
      },
      getChunkByIdOnly: async (id: string) => {
        requests.push(`chunk:${id}`)
        if (options.chunkError) throw options.chunkError
        return { data: { knowledge_id: props.target.knowledgeId, chunk_type: 'text', content_revision: 0, content: id === 'chunk-2' ? 'The second cited paragraph.' : citedMarkdown, source_locators: null, ...options.chunk } }
      },
    }
    if (name === '@/api/regulation') return {
      getRegulationClause: async (knowledgeId: string, clauseKey: string) => {
        requests.push(`clause:${knowledgeId}:${clauseKey}`)
        return { data: options.clause ?? null }
      },
    }
    if (name === '@/components/document-preview.vue') return Preview
    if (name === '@/components/CitationCorrectionModal.vue') return CorrectionModalStub
    if (name.endsWith('.vue')) return { render: () => null }
    if (name.startsWith('@/utils/')) return require(`../utils/${name.slice('@/utils/'.length)}.ts`)
    throw new Error(`Unexpected import: ${name}`)
  } })
  type Host = { parent?: Host; children: Host[]; text?: string; props?: Record<string, any> }
  const node = (): Host => ({ children: [], props: {} })
  const renderer = createRenderer<Host, Host>({
    createElement: node, createText: (text: string) => ({ ...node(), text }), createComment: node,
    insert(child, parent) { child.parent = parent; parent.children.push(child) },
    remove(child) { const siblings = child.parent?.children; if (siblings) siblings.splice(siblings.indexOf(child), 1) },
    setElementText(el, text) { el.text = text }, setText(el, text) { el.text = text },
    patchProp(el, key, _prev, next) { if (el.props) el.props[key] = next },
    parentNode: el => el.parent || null, nextSibling: () => null,
  })
  const app = renderer.createApp({ setup: () => () => h(exports.default, { ...props, onUnavailable: () => events.push('unavailable') }) })
  app.component('t-button', defineComponent({
    props: { title: String },
    emits: ['click'],
    setup(p, { slots, emit }) {
      return () => h('button', { title: p.title, onClick: () => emit('click') }, slots.default?.())
    },
  }))
  for (const name of ['t-icon', 't-loading']) app.component(name, { render: () => null })
  const root = node()
  app.mount(root)
  await flush()
  return { props, requests, events, preview: () => preview, correctionModal: () => correctionModalProps, mounts: () => mounts, dispose: () => app.unmount(), root }
}

test('manual citation opens Markdown with raw chunk evidence even without source locators', async t => {
  const f = await fixture(); t.after(f.dispose)
  assert.deepEqual(f.events, [])
  const preview = f.preview()
  assert.ok(preview, 'manual entries must not fall back to the reference list')
  assert.equal(preview.knowledgeId, 'manual-doc', 'use the existing authenticated preview endpoint')
  assert.equal(preview.fileType, 'md', 'manual is a storage type, not a preview extension')
  assert.equal(preview.sourceMode, true)
  assert.equal(preview.locate.sourceMarkdown, citedMarkdown)
  assert.equal(preview.locate.sentence, target.anchorText)
  assert.equal(preview.locate.unavailable, false)
  assert.equal(preview.locate.locators.length, 0)
})

test('another citation in the same manual document updates location without remounting', async t => {
  const f = await fixture(); t.after(f.dispose)
  const firstToken = f.preview().locate.token
  f.props.target = { ...target, chunkId: 'chunk-2', anchorText: 'The second cited paragraph.' }
  await flush()
  assert.equal(f.mounts(), 1)
  assert.equal(f.requests.filter(r => r.startsWith('details:')).length, 1)
  assert.equal(f.preview().locate.sourceMarkdown, 'The second cited paragraph.')
  assert.ok(f.preview().locate.token > firstToken)
})

test('manual documents without a file name still open as Markdown', async t => {
  const f = await fixture({ details: { file_name: '' } }); t.after(f.dispose)
  assert.equal(f.preview().fileName, 'Model card')
  assert.equal(f.preview().fileType, 'md')
})

for (const chunk of [{ content_revision: 1 }, { knowledge_id: 'another-document' }]) {
  test(`manual citations reject stale or mismatched evidence: ${JSON.stringify(chunk)}`, async t => {
    const f = await fixture({ chunk }); t.after(f.dispose)
    assert.equal(f.preview().locate.unavailable, true)
    assert.equal(f.preview().locate.sourceMarkdown, undefined)
    assert.equal(f.preview().locate.quotes.length, 0)
  })
}

test('manual document cards and summaries open without inventing a passage', async t => {
  for (const options of [{ target: { ...target, chunkId: undefined } }, { chunk: { chunk_type: 'summary' } }]) {
    const f = await fixture(options); t.after(f.dispose)
    assert.ok(f.preview())
    assert.equal(f.preview().locate, null)
  }
})

test('FAQ still falls back to the source list even with manual source metadata', async t => {
  const f = await fixture({ details: { type: 'faq' } }); t.after(f.dispose)
  assert.equal(f.preview(), undefined)
  assert.deepEqual(f.events, ['unavailable'])
})

test('uploaded files keep their original preview format', async t => {
  const f = await fixture({ details: { type: 'file', source: 'upload', file_type: 'pdf', file_name: 'Report.pdf' }, target: { ...target, knowledgeSource: 'upload' } }); t.after(f.dispose)
  assert.equal(f.preview().fileType, 'pdf')
})

for (const ext of ['doc', 'docx', 'ppt', 'pptx']) {
  test(`Office .${ext} citation opens unified preview viewer and forwards previewStatus`, async t => {
    const f = await fixture({
      details: {
        type: 'file',
        source: 'upload',
        file_type: ext,
        file_name: `季度报告.${ext}`,
        preview_status: 'ready',
      },
      target: { ...target, knowledgeSource: 'upload' },
    })
    t.after(f.dispose)
    assert.deepEqual(f.events, [])
    assert.ok(f.preview(), `${ext} must open in DocumentPreview rather than unavailable`)
    assert.equal(f.preview().fileType, ext)
    assert.equal(f.preview().sourceMode, true)
    assert.equal(f.preview().previewStatus, 'ready')
    assert.equal(f.preview().canDownload, true)
  })
}

function nodeText(root: any): string {
  const walk = (n: any): string => (n.text || '') + (n.children || []).map(walk).join('')
  return walk(root)
}

test('citation header shows the source knowledge base name', async t => {
  // 多库/跨租户检索的溯源: 引用卡头部应显示被引文档所属知识库。
  const kbTarget = { ...target, knowledgeBaseId: 'kb-77' }
  const f = await fixture({ target: kbTarget }); t.after(f.dispose)
  await flush()
  assert.ok(nodeText(f.root).includes('测试知识库'), 'KB name line must render under the title')

  // 无 KB id 的引用(如手工知识)不应渲染空行
  const f2 = await fixture(); t.after(f2.dispose)
  await flush()
  assert.ok(!nodeText(f2.root).includes('测试知识库'), 'no KB id, no provenance line')
})

test('converted Word/PPT preview PDF locators are not marked stale on source_hash mismatch and slide locators map to pdf pages', async t => {
  const docxFixture = await fixture({
    details: {
      type: 'file',
      source: 'upload',
      file_type: 'docx',
      file_name: '架构方案.docx',
      file_hash: 'original-docx-sha256',
      preview_status: 'ready',
    },
    chunk: {
      content: '第三章 统一预览管线与高亮锚定。',
      source_locators: [
        {
          type: 'pdf',
          mapping: 'exact',
          page: 3,
          source_hash: 'preview-pdf-sha256',
          quote: '第三章 统一预览管线与高亮锚定。',
        },
      ],
    },
    target: { ...target, knowledgeSource: 'upload' },
  })
  t.after(docxFixture.dispose)
  assert.equal(docxFixture.preview().locate.unavailable, false)
  assert.equal(docxFixture.preview().locate.locators[0]?.type, 'pdf')
  assert.equal(docxFixture.preview().locate.locators[0]?.page, 3)

  const pptxFixture = await fixture({
    details: {
      type: 'file',
      source: 'upload',
      file_type: 'pptx',
      file_name: '季度汇报.pptx',
      file_hash: 'original-pptx-sha256',
      preview_status: 'ready',
    },
    chunk: {
      content: '第四页核心指标增长 42%。',
      source_locators: [
        {
          type: 'slide',
          mapping: 'exact',
          slide: 4,
          source_hash: 'other-hash',
          quote: '第四页核心指标增长 42%。',
        },
      ],
    },
    target: { ...target, knowledgeSource: 'upload' },
  })
  t.after(pptxFixture.dispose)
  assert.equal(pptxFixture.preview().locate.unavailable, false)
  assert.equal(pptxFixture.preview().locate.locators[0]?.type, 'pdf')
  assert.equal(pptxFixture.preview().locate.locators[0]?.page, 4)
})

test('missing or stale chunkId falls back to getRegulationClause for PDF bbox and Excel sheet row locating', async t => {
  const pdfFallback = await fixture({
    details: {
      type: 'file',
      source: 'upload',
      file_type: 'pdf',
      file_name: '管理办法.pdf',
      file_hash: 'reg-pdf-hash',
    },
    target: {
      knowledgeId: 'doc-reg-1',
      knowledgeBaseId: 'kb-reg',
      title: '管理办法',
      clauseKey: 'art_20_p2',
      clauseLabel: '第二十条第二款',
    },
    clause: {
      id: 'clause-1',
      knowledge_id: 'doc-reg-1',
      knowledge_base_id: 'kb-reg',
      clause_key: 'art_20_p2',
      label: '第二十条第二款',
      breadcrumb: '第三章 > 第二十条 > 第二款',
      ordinal: 20,
      chunks: [
        {
          id: 'fresh-chunk-1',
          content: '第二十条第二款 应当在十五个工作日内完成合规备案。',
          source_locators: [
            {
              type: 'pdf',
              mapping: 'exact',
              page: 7,
              bbox: [0.1, 0.2, 0.85, 0.32],
              source_hash: 'reg-pdf-hash',
              quote: '应当在十五个工作日内完成合规备案。',
            },
          ],
        },
      ],
    },
  })
  t.after(pdfFallback.dispose)
  assert.ok(pdfFallback.requests.includes('clause:doc-reg-1:art_20_p2'))
  assert.equal(pdfFallback.preview().locate.unavailable, false)
  assert.equal(pdfFallback.preview().locate.locators[0]?.type, 'pdf')
  assert.equal(pdfFallback.preview().locate.locators[0]?.page, 7)
  assert.deepEqual(pdfFallback.preview().locate.locators[0]?.bbox, [0.1, 0.2, 0.85, 0.32])
  assert.ok(nodeText(pdfFallback.root).includes('第三章 > 第二十条 > 第二款'))

  const staleExcelFallback = await fixture({
    details: {
      type: 'file',
      source: 'upload',
      file_type: 'xlsx',
      file_name: '风险限额清单.xlsx',
      file_hash: 'reg-xlsx-hash',
    },
    chunkError: Object.assign(new Error('not found'), { status: 404 }),
    target: {
      chunkId: 'stale-deleted-chunk',
      knowledgeId: 'doc-reg-2',
      knowledgeBaseId: 'kb-reg',
      title: '风险限额清单',
      clauseKey: 'att_1_row_12',
      clauseLabel: '附表一 第12行',
    },
    clause: {
      id: 'clause-2',
      knowledge_id: 'doc-reg-2',
      knowledge_base_id: 'kb-reg',
      clause_key: 'att_1_row_12',
      label: '附表一 第12行',
      breadcrumb: '附表一 > 第12行',
      ordinal: 12,
      chunks: [
        {
          id: 'fresh-xlsx-chunk',
          content: '单一客户授信集中度上限为 10%。',
          source_locators: [
            {
              type: 'sheet',
              mapping: 'exact',
              sheet: '限额表',
              row_start: 12,
              row_end: 12,
              source_hash: 'reg-xlsx-hash',
              quote: '单一客户授信集中度上限为 10%。',
            },
          ],
        },
      ],
    },
  })
  t.after(staleExcelFallback.dispose)
  assert.ok(staleExcelFallback.requests.includes('chunk:stale-deleted-chunk'))
  assert.ok(staleExcelFallback.requests.includes('clause:doc-reg-2:att_1_row_12'))
  assert.equal(staleExcelFallback.preview().locate.unavailable, false)
  assert.equal(staleExcelFallback.preview().locate.locators[0]?.type, 'sheet')
  assert.equal(staleExcelFallback.preview().locate.locators[0]?.sheet, '限额表')
  assert.equal(staleExcelFallback.preview().locate.locators[0]?.row_start, 12)
})

test('source header citation correction button opens modal with query, messageId, sessionId, and clause context', async t => {
  const f = await fixture({
    target: {
      chunkId: 'chunk-9',
      knowledgeId: 'doc-reg-9',
      knowledgeBaseId: 'kb-reg',
      title: '商业银行流动性风险管理办法',
      clauseKey: 'art_18',
      clauseLabel: '第十八条',
    },
    extraProps: {
      query: '流动性覆盖率最低监管标准是多少？',
      messageId: 'msg-42',
      sessionId: 'sess-99',
      allowCorrection: true,
    },
  })
  t.after(f.dispose)

  const findButton = (n: any): any => {
    if (n.props?.title === 'chat.citationCorrection.actionLabel') return n
    for (const c of n.children || []) {
      const hit = findButton(c)
      if (hit) return hit
    }
    return null
  }
  const btn = findButton(f.root)
  assert.ok(btn, 'citation correction button must render in source header toolbar')
  btn.props.onClick()
  await flush()

  const modal = f.correctionModal()
  assert.ok(modal)
  assert.equal(modal.visible, true)
  assert.equal(modal.target.query, '流动性覆盖率最低监管标准是多少？')
  assert.equal(modal.target.messageId, 'msg-42')
  assert.equal(modal.target.sessionId, 'sess-99')
  assert.equal(modal.target.wrongKnowledgeId, 'doc-reg-9')
  assert.equal(modal.target.wrongClauseKey, 'art_18')

  const fHidden = await fixture({
    extraProps: { allowCorrection: false },
  })
  t.after(fHidden.dispose)
  assert.equal(findButton(fHidden.root), null, 'allowCorrection=false hides citation correction button')
})

test('source view resolves knowledge_id from chunk when UUID target starts without knowledgeId', async t => {
  const f = await fixture({
    target: {
      chunkId: 'dacd2978-09f8-4d0f-a389-b4157d592da3',
      knowledgeId: '',
      knowledgeBaseId: 'kb-1',
      title: '关于同业业务基础数据报送问题的说明.pdf',
    },
    chunk: {
      knowledge_id: 'doc-resolved-77',
      knowledge_base_id: 'kb-1',
      chunk_type: 'text',
      content: '同业存放保证金统计口径',
    },
    details: {
      type: 'file',
      source: 'file',
      file_type: 'pdf',
      file_name: '关于同业业务基础数据报送问题的说明.pdf',
    },
  })
  t.after(f.dispose)

  assert.equal(f.events.includes('unavailable'), false)
  assert.ok(f.requests.includes('chunk:dacd2978-09f8-4d0f-a389-b4157d592da3'))
  assert.ok(f.requests.includes('details:doc-resolved-77'))
  assert.equal(f.preview()?.knowledgeId, 'doc-resolved-77')
})
