import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import * as vue from 'vue'
import * as vueI18n from 'vue-i18n'
import { createI18n } from 'vue-i18n'
import enUS from '../../../i18n/locales/en-US'
import * as files from '../../../utils/files.ts'
import * as processingStall from '../../../utils/knowledgeProcessingStall.ts'

const source = readFileSync(new URL('./DocumentListView.vue', import.meta.url), 'utf8')

test('DocumentListView renders rows through vue-virtual-scroller RecycleScroller with active row highlight', () => {
  assert.match(source, /import\s+\{\s*RecycleScroller\s*\}\s+from\s+['"]vue-virtual-scroller['"]/)
  assert.match(source, /<RecycleScroller\b/)
  assert.match(source, /key-field="id"/)

  type HostNode = {
    kind: 'element' | 'text' | 'comment'
    tag?: unknown
    text?: string
    props: Record<string, any>
    children: HostNode[]
    parent: HostNode | null
  }
  const el = (tag: unknown): HostNode => ({ kind: 'element', tag, text: '', props: {}, children: [], parent: null })
  const renderer = vue.createRenderer<HostNode, HostNode>({
    createElement: el,
    createText: (text) => ({ kind: 'text', text, props: {}, children: [], parent: null }),
    createComment: (text) => ({ kind: 'comment', text, props: {}, children: [], parent: null }),
    insert(child, parent, anchor) {
      child.parent = parent
      const idx = anchor ? parent.children.indexOf(anchor) : -1
      if (idx >= 0) parent.children.splice(idx, 0, child)
      else parent.children.push(child)
    },
    remove(child) {
      if (!child.parent) return
      const idx = child.parent.children.indexOf(child)
      if (idx >= 0) child.parent.children.splice(idx, 1)
    },
    setText(node, text) { node.text = text },
    setElementText(node, text) { node.children = [{ kind: 'text', text, props: {}, children: [], parent: node }] },
    patchProp(node, key, _prev, next) { node.props[key] = next },
    parentNode: (node) => node.parent,
    nextSibling: (node) => node.parent?.children[node.parent.children.indexOf(node) + 1] ?? null,
  })

  const captured: { props: Record<string, any> | null } = { props: null }
  const RecycleScrollerStub = vue.defineComponent({
    name: 'RecycleScroller',
    props: {
      items: { type: Array, required: true },
      itemSize: { type: Number, required: true },
      keyField: { type: String, default: 'id' },
      pageMode: { type: Boolean, default: false },
      buffer: { type: Number, default: 200 },
    },
    setup(props, { slots }) {
      captured.props = props
      return () =>
        vue.h(
          'div',
          { class: 'recycle-scroller-stub' },
          (props.items as any[]).map((item, index) => slots.default?.({ item, index, active: true })),
        )
    },
  })

  const noopComponent = vue.defineComponent({ name: 'Stub', setup: () => () => null })
  const { descriptor } = parse(source, { filename: 'DocumentListView.vue' })
  const script = compileScript(descriptor, { id: 'doc-list-virtual-test', inlineTemplate: true }).content
  const exports: any = {}
  runInNewContext(
    ts.transpileModule(script, {
      compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    }).outputText,
    {
      exports,
      console,
      Set,
      document: { querySelector: () => null },
      require(name: string) {
        if (name === 'vue') return vue
        if (name === 'vue-i18n') return vueI18n
        if (name === 'vue-virtual-scroller') return { RecycleScroller: RecycleScrollerStub }
        if (name === '@/utils/files') return files
        if (name === '@/utils/knowledgeProcessingStall') return processingStall
        if (name.endsWith('.vue')) return noopComponent
        throw new Error(`Unexpected dependency: ${name}`)
      },
    },
  )

  const opened: any[] = []
  const items = Array.from({ length: 120 }, (_, i) => ({
    id: `doc-${i}`,
    file_name: `Document ${i}.pdf`,
    parse_status: 'completed',
    file_type: 'pdf',
  }))

  const app = renderer.createApp(exports.default, {
    items,
    kbId: 'space-1',
    selectedIds: new Set<string>(),
    activeDocumentId: 'doc-42',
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
    onOpen: (item: any) => opened.push(item),
  })
  app.use(createI18n({ legacy: false, locale: 'en-US', messages: { 'en-US': enUS } }))
  for (const name of ['t-icon', 't-checkbox', 't-popup', 't-tag', 't-button', 't-radio', 't-loading', 't-tooltip']) {
    app.component(name, vue.defineComponent({ name, setup: (_, { slots }) => () => vue.h('span', slots.default?.()) }))
  }
  const root = el('root')
  app.mount(root)
  try {
    const scrollerProps = captured.props
    assert.ok(scrollerProps, 'RecycleScroller should mount')
    assert.equal(scrollerProps.items.length, 120)
    assert.equal(scrollerProps.keyField, 'id')
    assert.equal(scrollerProps.pageMode, true)
    assert.ok(scrollerProps.itemSize >= 64, 'itemSize should match row height')

    const walk = (n: HostNode): HostNode[] => [n, ...n.children.flatMap(walk)]
    const rows = walk(root).filter((n) => String(n.props.class ?? '').split(/\s+/).includes('doc-list-row'))
    assert.equal(rows.length, 120)

    const activeRow = rows.find((r) => r.props['data-select-id'] === 'doc-42')
    assert.ok(activeRow)
    assert.ok(String(activeRow!.props.class ?? '').split(/\s+/).includes('is-reading'))

    activeRow!.props.onClick()
    assert.equal(opened.length, 1)
    assert.equal(opened[0].id, 'doc-42')
  } finally {
    app.unmount()
  }
})
