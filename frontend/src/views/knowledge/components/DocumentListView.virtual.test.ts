import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import * as vue from 'vue'
import { createI18n } from 'vue-i18n'
// @ts-expect-error tdesign-vue-next internal ESM path has no bundled .d.ts declaration
import TCheckbox from 'tdesign-vue-next/es/checkbox/checkbox.mjs'
import enUS from '../../../i18n/locales/en-US'
import { allHostElements, hostClassesOf, hostTextOf, loadSfcView, mountSfcView } from '../../../test-utils/vueFixture.ts'

const documentListUrl = new URL('./DocumentListView.vue', import.meta.url)
const source = readFileSync(documentListUrl, 'utf8')

test('DocumentListView renders rows through vue-virtual-scroller RecycleScroller with active row highlight', () => {
  assert.match(source, /import\s+\{\s*RecycleScroller\s*\}\s+from\s+['"]vue-virtual-scroller['"]/)
  assert.match(source, /<RecycleScroller\b/)
  assert.match(source, /key-field="id"/)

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

  const opened: any[] = []
  const items = Array.from({ length: 120 }, (_, i) => ({
    id: `doc-${i}`,
    file_name: `Document ${i}.pdf`,
    parse_status: 'completed',
    file_type: 'pdf',
  }))

  const view = mountSfcView(documentListUrl, {
    dependencies: {
      'vue-virtual-scroller': { RecycleScroller: RecycleScrollerStub },
    },
    cache: false,
    locale: 'en-US',
    messages: { 'en-US': enUS },
    props: {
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
    },
  })

  try {
    const scrollerProps = captured.props
    assert.ok(scrollerProps, 'RecycleScroller should mount')
    assert.equal(scrollerProps.items.length, 120)
    assert.equal(scrollerProps.keyField, 'id')
    assert.equal(scrollerProps.pageMode, true)
    assert.ok(scrollerProps.itemSize >= 64, 'itemSize should match row height')

    const rows = allHostElements(view.root).filter((n) => hostClassesOf(n).includes('doc-list-row'))
    assert.equal(rows.length, 120)

    const activeRow = rows.find((r) => r.props['data-select-id'] === 'doc-42')
    assert.ok(activeRow)
    assert.ok(hostClassesOf(activeRow!).includes('is-reading'))

    activeRow!.props.onClick()
    assert.equal(opened.length, 1)
    assert.equal(opened[0].id, 'doc-42')
  } finally {
    view.unmount()
  }
})

test('DocumentListView binds checkbox and action popup callbacks to the current document after RecycleScroller reuses pool slots', async () => {
  interface NodeStub {
    tag: string
    props: Record<string, any>
    children: NodeStub[]
    parent: NodeStub | null
    text?: string
  }
  const { render } = vue.createRenderer<NodeStub, NodeStub>({
    createElement: (tag) => ({ tag, props: {}, children: [], parent: null }),
    createText: (text) => ({ tag: '#text', props: {}, children: [], parent: null, text }),
    createComment: (text) => ({ tag: '#comment', props: {}, children: [], parent: null, text }),
    setText: (node, text) => { node.text = text },
    setElementText: (el, text) => { el.children = [{ tag: '#text', props: {}, children: [], parent: el, text }] },
    insert: (child, parent, anchor) => {
      const existing = parent.children.indexOf(child)
      if (existing >= 0) parent.children.splice(existing, 1)
      const anchorIdx = anchor ? parent.children.indexOf(anchor) : -1
      if (anchorIdx >= 0) parent.children.splice(anchorIdx, 0, child)
      else parent.children.push(child)
      child.parent = parent
    },
    remove: (child) => {
      const parent = child.parent
      if (!parent) return
      const idx = parent.children.indexOf(child)
      if (idx >= 0) parent.children.splice(idx, 1)
      child.parent = null
    },
    patchProp: (el, key, _prev, next) => { el.props[key] = next },
    parentNode: (node) => node.parent,
    nextSibling: (node) => {
      const parent = node.parent
      if (!parent) return null
      const idx = parent.children.indexOf(node)
      return idx >= 0 ? parent.children[idx + 1] ?? null : null
    },
  })

  const walk = (node: NodeStub, out: NodeStub[] = []): NodeStub[] => {
    out.push(node)
    for (const child of node.children) walk(child, out)
    return out
  }
  const classesOf = (node: NodeStub) => String(node.props.class || '').split(/\s+/).filter(Boolean)

  // Mirror vue-virtual-scroller RecycleScroller: ItemView is keyed by recycled pool slot nr.id, not item.id.
  const RecyclingScrollerStub = vue.defineComponent({
    name: 'RecycleScroller',
    props: ['items', 'itemSize', 'keyField', 'pageMode', 'buffer'],
    setup(props, { slots }) {
      const pool = vue.ref<Array<{ item: any; nr: { id: number; index: number; used: boolean; key: string } }>>([])
      vue.watch(
        () => props.items as any[] | undefined,
        (list = []) => {
          list.forEach((item, index) => {
            if (pool.value[index]) {
              pool.value[index].item = item
              pool.value[index].nr.key = item.id
            } else {
              pool.value.push({ item, nr: { id: index + 1, index, used: true, key: item.id } })
            }
          })
          pool.value.length = list.length
        },
        { immediate: true },
      )
      return () =>
        vue.h(
          'div',
          { class: 'recycle-scroller-stub' },
          pool.value.map((view) =>
            vue.h(
              'div',
              { key: view.nr.id, class: 'vue-recycle-scroller__item-view' },
              slots.default?.({ item: view.item, index: view.nr.index, active: view.nr.used }),
            ),
          ),
        )
    },
  })

  // Mirror tdesign-vue-next TPopup, whose useVModel captures props.onVisibleChange once in setup().
  const FrozenCallbackPopupStub = vue.defineComponent({
    name: 'TPopup',
    props: {
      visible: Boolean,
      onVisibleChange: Function,
    },
    setup(props, { slots }) {
      const initialOnVisibleChange = props.onVisibleChange
      return () =>
        vue.h(
          'div',
          {
            class: 'row-popup-stub',
            'data-visible': String(props.visible),
            onTriggerToggle: (next: boolean) => initialOnVisibleChange?.(next),
          },
          slots.default?.(),
        )
    },
  })

  const DocList = loadSfcView(documentListUrl, {
    dependencies: { 'vue-virtual-scroller': { RecycleScroller: RecyclingScrollerStub } },
    cache: false,
  })

  const selectedIds = vue.ref<Set<string>>(new Set())
  const probedIds: string[] = []
  const items = vue.ref([
    { id: 'g01-xls', file_name: 'G01 (231)', parse_status: 'cancelled', file_type: 'xls' },
    { id: 'g01-doc', file_name: 'G01 guide (231)', parse_status: 'cancelled', file_type: 'doc' },
  ])

  const Host = vue.defineComponent({
    setup() {
      return () =>
        vue.h(DocList, {
          items: items.value,
          kbId: 'space-1',
          selectedIds: selectedIds.value,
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
          onToggleRow: (id: string, checked: boolean) => {
            if (checked) selectedIds.value.add(id)
            else selectedIds.value.delete(id)
          },
          onProbeTrace: (item: any) => probedIds.push(item.id),
        })
    },
  })

  const passthrough = vue.defineComponent({ setup(_, { slots }) { return () => vue.h('div', slots.default?.()) } })
  const app = vue.createApp(Host)
  app.use(createI18n({ legacy: false, locale: 'en-US', messages: { 'en-US': enUS } }))
  app.component('TCheckbox', TCheckbox)
  app.component('TPopup', FrozenCallbackPopupStub)
  for (const name of ['TIcon', 'TTag', 'TRadio', 'TButton', 'TLoading']) {
    app.component(name, passthrough)
  }

  const root: NodeStub = { tag: 'root', props: {}, children: [], parent: null }
  const vnode = vue.h(Host)
  vnode.appContext = app._context
  render(vnode as any, root)
  await vue.nextTick()

  try {
    // Navigate to another folder whose rows reuse pool slot keys 1 and 2.
    selectedIds.value.clear()
    items.value = [
      { id: 'g01-iii-xls', file_name: 'G01_III (231)', parse_status: 'cancelled', file_type: 'xls' },
      { id: 'g01-iii-doc', file_name: 'G01_III guide (231)', parse_status: 'cancelled', file_type: 'doc' },
    ]
    await vue.nextTick()

    const checkboxInputs = () => walk(root).filter((n) => n.tag === 'input' && classesOf(n).includes('t-checkbox__former'))
    const checkboxLabels = () => walk(root).filter((n) => n.tag === 'label' && classesOf(n).includes('t-checkbox'))
    const rows = () => walk(root).filter((n) => classesOf(n).includes('doc-list-row'))

    checkboxInputs()[1].props.onChange({ target: { checked: true } })
    await vue.nextTick()
    await vue.nextTick()

    assert.deepEqual([...selectedIds.value], ['g01-iii-xls'])
    assert.ok(classesOf(rows()[0]).includes('selected'))
    assert.ok(classesOf(checkboxLabels()[1]).includes('t-is-checked'))
    assert.ok(classesOf(checkboxLabels()[0]).includes('t-is-indeterminate'))

    checkboxInputs()[1].props.onChange({ target: { checked: false } })
    await vue.nextTick()
    await vue.nextTick()
    assert.deepEqual([...selectedIds.value], [])
    assert.ok(!classesOf(checkboxLabels()[1]).includes('t-is-checked'))

    const popups = walk(root).filter((n) => classesOf(n).includes('row-popup-stub'))
    popups[0].props.onTriggerToggle(true)
    await vue.nextTick()
    assert.deepEqual(probedIds, ['g01-iii-xls'])
    assert.equal(popups[0].props['data-visible'], 'true')
  } finally {
    render(null, root)
  }
})

test('DocumentListView renders Q46 Standard Basis badge inline inside row-file-meta without changing virtualRowHeight', () => {
  const capturedSizes: number[] = []
  const RecycleScrollerSpy = vue.defineComponent({
    name: 'RecycleScroller',
    props: {
      items: { type: Array, required: true },
      itemSize: { type: Number, required: true },
      keyField: { type: String, default: 'id' },
      pageMode: { type: Boolean, default: false },
      buffer: { type: Number, default: 200 },
    },
    setup(props, { slots }) {
      capturedSizes.push(props.itemSize)
      return () =>
        vue.h(
          'div',
          { class: 'recycle-scroller-stub' },
          (props.items as any[]).map((item, index) => slots.default?.({ item, index, active: true })),
        )
    },
  })

  const items = [
    { id: 'doc-east', file_name: 'east5-数据结构.xlsx', parse_status: 'completed', file_type: 'xlsx' },
    { id: 'doc-plain', file_name: '普通通知.pdf', parse_status: 'completed', file_type: 'pdf' },
  ]
  const basisSummaries = {
    'doc-east': {
      knowledge_id: 'doc-east',
      system_version_id: 'ver-1',
      system_code: 'east',
      version_label: 'EAST5.0',
      table_count: 12,
      item_count: 180,
    },
  }
  const commonProps = {
    items,
    kbId: 'space-std',
    selectedIds: new Set<string>(),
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
  }
  const testMessages = {
    'en-US': {
      ...enUS,
      basis: {
        docBadge: {
          tableUnit: 'tables',
          itemUnit: 'items',
          generatedPrefix: 'Standard Basis: {summary}',
        },
      },
    },
  }

  const withoutBadge = mountSfcView(documentListUrl, {
    dependencies: { 'vue-virtual-scroller': { RecycleScroller: RecycleScrollerSpy } },
    cache: false,
    locale: 'en-US',
    messages: testMessages,
    props: commonProps,
  })
  withoutBadge.unmount()

  const basisClicks: any[] = []
  const docOpens: any[] = []
  const withBadge = mountSfcView(documentListUrl, {
    dependencies: { 'vue-virtual-scroller': { RecycleScroller: RecycleScrollerSpy } },
    cache: false,
    locale: 'en-US',
    messages: testMessages,
    props: {
      ...commonProps,
      basisSummaries,
      onOpen: (item: any) => docOpens.push(item),
      onOpenBasis: (item: any, summary: any) => basisClicks.push({ item, summary }),
    },
  })

  try {
    assert.equal(capturedSizes.length, 2)
    assert.equal(
      capturedSizes[1],
      capturedSizes[0],
      'Q46 basis badge must live inside existing row-file-meta line without changing virtualRowHeight',
    )

    const badges = allHostElements(withBadge.root).filter(
      (el) => el.props['data-testid'] === 'doc-basis-badge',
    )
    assert.equal(badges.length, 1)
    assert.equal(badges[0].props['data-basis-doc-id'], 'doc-east')
    assert.match(hostTextOf(badges[0]), /Standard Basis: EAST5\.0 · 12 tables \/ 180 items/)
    assert.ok(
      hostClassesOf(badges[0].parent!).includes('row-file-meta'),
      'Q46 basis badge must render directly inside .row-file-meta',
    )

    badges[0].props.onClick({ stopPropagation() {} })
    assert.equal(basisClicks.length, 1)
    assert.equal(basisClicks[0].item.id, 'doc-east')
    assert.equal(basisClicks[0].summary.table_count, 12)
    assert.equal(docOpens.length, 0)
  } finally {
    withBadge.unmount()
  }
})
