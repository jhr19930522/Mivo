import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { defineComponent, h } from 'vue'
import * as vueI18n from 'vue-i18n'
import {
  createHostElement,
  createHostRenderer,
  loadSfcView,
} from '../../../test-utils/vueFixture.ts'
import zhCNCommon from '../../../i18n/locales/zh-CN/common.ts'
import zhCNKnowledge from '../../../i18n/locales/zh-CN/knowledge.ts'

const messages = {
  'zh-CN': {
    ...zhCNCommon,
    ...zhCNKnowledge,
  },
}

function mountList(props: Record<string, unknown>) {
  let capturedItemSize = 0
  const scrollerStub = defineComponent({
    name: 'RecycleScroller',
    props: { items: Array, itemSize: Number },
    setup(p) {
      capturedItemSize = Number(p.itemSize || 0)
      return () => h('div')
    },
  })

  const component = loadSfcView(new URL('./DocumentListView.vue', import.meta.url), {
    cache: false,
    dependencies: {
      'vue-virtual-scroller': { RecycleScroller: scrollerStub },
    },
  })

  const renderer = createHostRenderer()
  const app = renderer.createApp(component, {
    kbId: 'kb-1',
    selectedIds: new Set(),
    canEdit: true,
    canDownload: true,
    canMutateKnowledge: true,
    traceVisibleIds: {},
    moveMenuMode: 'normal',
    moveTargetKbs: [],
    moveTargetsLoading: false,
    moveSelectedTargetName: '',
    moveMode: 'reuse_vectors',
    moveSubmitting: false,
    ...props,
  })
  app.use(vueI18n.createI18n({ legacy: false, locale: 'zh-CN', messages }))
  for (const name of ['t-icon', 't-checkbox', 't-popup', 't-tag', 't-button', 't-radio', 't-loading']) {
    app.component(name, defineComponent({ name, setup: () => () => h('span') }))
  }
  const root = createHostElement('root')
  app.mount(root)
  app.unmount()
  return capturedItemSize
}

test('DocumentListView bumps virtualRowHeight for regulatory metadata and docked narrow reading mode', () => {
  const plainItem = { id: '1', file_name: 'notes.pdf', parse_status: 'completed' }
  const regItem = {
    id: '2',
    file_name: '商业银行大额风险暴露管理办法.pdf',
    doc_number: '银保监会令2018年第1号',
    effectiveness_status: 'effective',
    parse_status: 'completed',
  }

  const plainWide = mountList({ items: [plainItem] })
  const regWide = mountList({ items: [regItem] })
  const plainNarrow = mountList({ items: [plainItem], activeDocumentId: '1' })
  const regNarrow = mountList({ items: [regItem], activeDocumentId: '2' })

  assert.equal(plainWide, 70)
  assert.ok(regWide > plainWide, `expected regWide (${regWide}) > plainWide (${plainWide})`)
  assert.ok(plainNarrow > plainWide, `expected plainNarrow (${plainNarrow}) > plainWide (${plainWide})`)
  assert.ok(regNarrow >= regWide + 24, `expected regNarrow (${regNarrow}) to reserve room for row-2 tag add button`)
})

test('DocumentListView keeps metadata line single-line truncated in narrow container query', () => {
  const sfc = readFileSync(new URL('./DocumentListView.vue', import.meta.url), 'utf8')
  const containerBlock = sfc.slice(sfc.indexOf('@container doc-card-area (max-width: 720px)'))
  assert.match(containerBlock, /\.row-file-meta\s*\{[^}]*flex-wrap:\s*nowrap/)
  assert.match(containerBlock, /\.row-file-meta\s*\{[^}]*white-space:\s*nowrap/)
  assert.match(containerBlock, /\.row-file-meta\s*\{[^}]*text-overflow:\s*ellipsis/)
})
