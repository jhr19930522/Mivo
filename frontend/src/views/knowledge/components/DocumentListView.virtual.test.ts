import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import * as vue from 'vue'
import enUS from '../../../i18n/locales/en-US'
import { allHostElements, hostClassesOf, mountSfcView } from '../../../test-utils/vueFixture.ts'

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
