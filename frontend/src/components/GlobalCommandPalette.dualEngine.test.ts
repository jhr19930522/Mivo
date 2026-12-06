import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import { computed, createRenderer, defineComponent, h, markRaw, nextTick, reactive, ref, toRefs } from 'vue'

const require = createRequire(import.meta.url)
const flush = async () => {
  await new Promise(resolve => setImmediate(resolve))
  await nextTick()
}

type Host = {
  tag: string
  props: Record<string, any>
  children: Host[]
  parent: Host | null
  text?: string
  addEventListener(): void
  querySelector(): null
}

async function mountWorkbenchPalette(options: { kbId?: string } = {}) {
  const route = reactive({ fullPath: options.kbId ? `/platform/knowledge-bases/${options.kbId}` : '/platform/knowledge-bases', params: { kbId: options.kbId || '' } })
  const pushed: unknown[] = []
  const events: any[] = []
  const chats: unknown[][] = []
  const recent: string[] = []
  const store = reactive({
    open: true,
    initialQuery: 'zp',
    recentQueries: [] as string[],
    closePalette() { this.open = false },
    openPalette(q = '') { this.initialQuery = q; this.open = true },
    pushRecent(q: string) { recent.push(q) },
    clearRecent() {},
  })

  const query = ref('zp')
  const metadataLoading = ref(false)
  const bodyLoading = ref(true)
  const loading = computed(() => metadataLoading.value || bodyLoading.value)
  const metadataHits = ref<any[]>([
    {
      id: 'doc-1',
      kbId: 'space-public',
      kbName: 'Public Plaza',
      spaceType: 'public_plaza',
      title: '招聘制度.pdf',
      fileName: '招聘制度.pdf',
      fileType: 'pdf',
      folderPath: '人事部/招聘',
      tags: [{ id: 'tag-1', name: '制度规范', color: '#0052d9' }],
    },
    {
      id: 'doc-2',
      kbId: 'space-eng',
      kbName: 'Engineering',
      spaceType: 'department_project',
      title: '招聘研发题库.docx',
      fileName: '招聘研发题库.docx',
      fileType: 'docx',
      folderPath: '研发/面试',
      tags: [],
    },
  ])
  const fileGroups = ref<any[]>([])
  const totalMetadata = computed(() => metadataHits.value.length)
  const totalChunks = computed(() => fileGroups.value.reduce((acc, g) => acc + g.chunks.length, 0))

  const search = {
    query,
    loading,
    metadataLoading,
    bodyLoading,
    hasSearched: ref(true),
    searchFailures: ref<string[]>([]),
    retrySearch() {},
    metadataHits,
    totalMetadata,
    fileGroups,
    messageGroups: ref([{ sessionId: 's1', sessionTitle: 'Leaked Chat', items: [{ request_id: 'r1', query_content: 'hi', score: 1 }] }]),
    kbMatches: ref([]),
    knowledgeBases: ref([{ id: 'space-public', name: 'Public Plaza' }, { id: 'space-eng', name: 'Engineering' }]),
    agentMatches: ref([{ id: 'a1', name: 'Leaked Agent', description: 'desc' }]),
    sessionMatches: ref([{ id: 's2', title: 'Leaked Session' }]),
    totalChunks,
    totalMessages: ref(1),
    clearResults() {},
  }

  let preview: any = null
  const Preview = defineComponent({
    props: { knowledgeId: String, locate: Object },
    setup(props) { preview = props; return () => h('preview') },
  })
  const ResultGroup = defineComponent({
    props: { label: String, count: Number },
    setup(props, { slots }) {
      return () => h('result-group', { label: props.label, count: props.count }, slots.default?.())
    },
  })
  const ResultItem = defineComponent({
    props: { index: Number, selected: Boolean, badge: String, title: String },
    emits: ['primary', 'hover'],
    setup(props, { emit, slots }) {
      return () => h('result-item', {
        index: props.index,
        selected: props.selected,
        badge: props.badge,
        title: props.title,
        onClick: () => emit('primary'),
      }, [slots.title?.(), slots.subtitle?.()])
    },
  })

  const router = { push: (target: unknown) => pushed.push(target), resolve: () => ({ href: '/knowledge' }) }
  const keyListeners: Array<(e: any) => void> = []
  const windowObj = {
    addEventListener(type: string, fn: any) { if (type === 'keydown') keyListeners.push(fn) },
    removeEventListener(type: string, fn: any) {
      if (type === 'keydown') {
        const idx = keyListeners.indexOf(fn)
        if (idx >= 0) keyListeners.splice(idx, 1)
      }
    },
    dispatchEvent: (event: any) => events.push(event),
  }
  class CustomEvent {
    type: string
    detail: unknown
    constructor(type: string, opts: { detail: unknown }) { this.type = type; this.detail = opts.detail }
  }

  function loadComponent(filename: string): any {
    const { descriptor } = parse(readFileSync(new URL(filename, import.meta.url), 'utf8'))
    const compiled = ts.transpileModule(compileScript(descriptor, {
      id: filename, inlineTemplate: true,
    }).content, {
      compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    }).outputText
    const exports: any = {}
    runInNewContext(compiled, {
      exports,
      console,
      window: windowObj,
      CustomEvent,
      require(name: string) {
        if (name === 'vue') return require('vue')
        if (name === 'vue-i18n') return { useI18n: () => ({ t: (k: string) => k }) }
        if (name === 'vue-router') return { useRouter: () => router, useRoute: () => route }
        if (name === 'pinia') return { storeToRefs: () => toRefs(store) }
        if (name === '@/config/mivoMode') return { isWorkbenchOnlyMode: () => true }
        if (name === '@/stores/commandPalette') return { useCommandPaletteStore: () => store }
        if (name === '@/stores/auth') return { useAuthStore: () => ({ hasRole: () => false }) }
        if (name === '@/stores/deploymentCapabilities') return { useDeploymentCapabilitiesStore: () => ({ isSupported: () => true }) }
        if (name === './GlobalCommandPalette/useSearch') return { useCmdkSearch: () => search }
        if (name === './GlobalCommandPalette/useHighlight') return { highlightText: (text: string) => text }
        if (name === './GlobalCommandPalette/useStartChat') return { useStartChat: () => ({ startChat: (...args: unknown[]) => chats.push(args) }) }
        if (name === './GlobalCommandPalette/commands') return { buildCommands: () => [], filterCommands: () => [] }
        if (name === './GlobalCommandPalette/ResultItem.vue') return ResultItem
        if (name === './GlobalCommandPalette/ResultGroup.vue') return ResultGroup
        if (name === './ChatReferenceSourceView.vue') return loadComponent('./ChatReferenceSourceView.vue')
        if (name === '@/stores/chatResources') return { useChatResourcesStore: () => ({ fetchKnowledgeBaseById: async () => ({ name: 'Public Plaza' }) }) }
        if (name === '@/components/document-preview.vue') return Preview
        if (name === '@/api/knowledge-base/index') return {
          getKnowledgeDetails: async () => ({ data: { type: 'file', source: 'upload', file_type: 'md', file_name: '招聘制度.md', file_path: 'hr' } }),
          getChunkByIdOnly: async (id: string) => ({ data: { knowledge_id: 'doc-1', chunk_type: 'text', content_revision: 0, content: `Chunk ${id}`, source_locators: null } }),
        }
        if (name === '@/api/regulation') return { getRegulationClause: async () => ({ data: null }) }
        if (name.startsWith('@/utils/')) return require(`../utils/${name.slice('@/utils/'.length)}.ts`)
        if (name.endsWith('.vue')) return { render: () => null }
        throw new Error(`Unexpected import: ${name}`)
      },
    })
    return exports
  }

  const node = (tag = '', text = ''): Host => markRaw({ tag, props: {}, children: [], parent: null, text, addEventListener() {}, querySelector: () => null })
  const renderer = createRenderer<Host, Host>({
    createElement: tag => node(tag),
    createText: text => node('#text', text),
    createComment: () => node('#comment'),
    insert(child, parent, anchor) {
      if (child.parent) child.parent.children.splice(child.parent.children.indexOf(child), 1)
      child.parent = parent
      const idx = anchor ? parent.children.indexOf(anchor) : -1
      if (idx < 0) parent.children.push(child)
      else parent.children.splice(idx, 0, child)
    },
    remove(child) {
      if (child.parent) child.parent.children.splice(child.parent.children.indexOf(child), 1)
      child.parent = null
    },
    setElementText(el, text) { el.text = text },
    setText(el, text) { el.text = text },
    patchProp(el, key, _old, value) { el.props[key] = value },
    parentNode: el => el.parent,
    nextSibling: el => el.parent?.children[el.parent.children.indexOf(el) + 1] || null,
  })

  const app = renderer.createApp(loadComponent('./GlobalCommandPalette.vue').default)
  app.component('t-dialog', defineComponent({
    props: { visible: Boolean },
    setup(props, { slots }) { return () => props.visible ? h('dialog', slots.default?.()) : null },
  }))
  app.component('t-drawer', defineComponent({
    emits: ['close'],
    setup(_props, { emit, slots }) { return () => h('drawer', [h('close-drawer', { onClick: () => emit('close') }), slots.default?.()]) },
  }))
  app.component('t-popup', defineComponent({ setup(_p, { slots }) { return () => h('popup', slots.default?.()) } }))
  for (const name of ['t-icon', 't-loading', 't-button']) {
    app.component(name, defineComponent({ setup(_p, { slots }) { return () => h(name, slots.default?.()) } }))
  }
  const root = node('root')
  app.mount(root)
  await flush()

  const descendants = (el: Host): Host[] => [el, ...el.children.flatMap(descendants)]
  const allText = (el: Host): string => descendants(el).map(n => n.text || '').join(' ')
  const press = async (key: string, cmd = false) => {
    const cmdk = descendants(root).find(el => el.props.class === 'cmdk')!
    cmdk.props.onKeydown({ key, metaKey: cmd, ctrlKey: false, isComposing: false, keyCode: 0, target: { closest: () => null }, preventDefault() {} })
    await flush()
  }

  return {
    root, store, route, query, metadataHits, fileGroups, metadataLoading, bodyLoading,
    pushed, events, chats, recent, keyListeners,
    descendants: () => descendants(root),
    allText: () => allText(root),
    press,
    pressGlobalEscape: async () => {
      for (const listener of [...keyListeners]) {
        listener({
          key: 'Escape',
          isComposing: false,
          preventDefault() {},
          stopImmediatePropagation() {},
        })
      }
      await flush()
    },
    preview: () => preview,
    hasDrawer: () => descendants(root).some(el => el.tag === 'drawer'),
    dispose: () => app.unmount(),
  }
}

test('workbench palette renders fast metadata hits above streaming body hits and removes all Chat/Session clutter', async t => {
  const f = await mountWorkbenchPalette()
  t.after(f.dispose)

  const groups = f.descendants().filter(el => el.tag === 'result-group')
  const labels = groups.map(g => g.props.label)

  // Metadata group rendered immediately, zero Chat/Message/Session/Agent groups
  assert.ok(labels.includes('commandPalette.group.metadata'), `expected metadata group, got ${labels}`)
  assert.ok(!labels.includes('commandPalette.group.messages'))
  assert.ok(!labels.includes('commandPalette.group.sessionsByTitle'))
  assert.ok(!labels.includes('commandPalette.group.agents'))

  // Streaming body indicator visible while bodyLoading is true
  assert.ok(f.allText().includes('commandPalette.streamingBody'))
  // Footer omits Cmd+Enter Start chat hint in workbench mode
  assert.ok(!f.allText().includes('commandPalette.hotkey.cmdEnter'))

  // Now body hits stream in below metadata hits
  f.bodyLoading.value = false
  f.fileGroups.value = [
    {
      knowledgeId: 'doc-1',
      kbId: 'space-public',
      title: '招聘制度.pdf',
      kbName: 'Public Plaza',
      chunks: [{ id: 'chunk-1', chunk_index: 0, knowledge_id: 'doc-1', knowledge_base_id: 'space-public', knowledge_title: '招聘制度.pdf', kb_name: 'Public Plaza', content: '招聘流程细则', match_type: 'vector', score: 0.92 }],
    },
  ]
  await flush()

  const updatedLabels = f.descendants().filter(el => el.tag === 'result-group').map(g => g.props.label)
  assert.deepEqual(updatedLabels, ['commandPalette.group.metadata', 'commandPalette.group.chunks'])
})

test('keyboard navigation preserves identity-based selection while body hits stream in and opens metadata/chunk hits without starting chat', async t => {
  const f = await mountWorkbenchPalette()
  t.after(f.dispose)

  // Move selection from doc-1 (index 0) to doc-2 (index 1) while body hits are still loading
  await f.press('ArrowDown')

  // Body hits stream in asynchronously below metadata hits
  f.bodyLoading.value = false
  f.fileGroups.value = [
    {
      knowledgeId: 'doc-1',
      kbId: 'space-public',
      title: '招聘制度.pdf',
      kbName: 'Public Plaza',
      chunks: [{ id: 'chunk-1', chunk_index: 0, knowledge_id: 'doc-1', knowledge_base_id: 'space-public', knowledge_title: '招聘制度.pdf', kb_name: 'Public Plaza', content: '招聘流程细则', match_type: 'vector', score: 0.92 }],
    },
  ]
  await flush()

  // Pressing Enter MUST activate doc-2 (selection did NOT jump!) and open it in the
  // in-place slide-over drawer WITHOUT calling router.push (preserving Space & scroll position).
  await f.press('Enter')
  assert.equal(f.store.open, false)
  assert.equal(f.pushed.length, 0, 'cross-Space metadata hit must NOT navigate away via router.push')
  assert.equal(f.hasDrawer(), true, 'cross-Space metadata hit must open in-place slide-over drawer')
  assert.equal(f.preview().knowledgeId, 'doc-2')

  // Pressing Esc closes the slide-over reader drawer cleanly without navigating away.
  await f.pressGlobalEscape()
  assert.equal(f.hasDrawer(), false, 'Esc must close the in-place metadata reader drawer cleanly')
  assert.equal(f.pushed.length, 0)

  // Reopen, navigate down twice to chunk-1 (index 2), and press Cmd+Enter -> opens source preview, NEVER starts chat!
  f.store.openPalette('zp')
  await flush()
  await f.press('ArrowDown')
  await f.press('ArrowDown')
  await f.press('Enter', true)
  assert.equal(f.chats.length, 0, 'Cmd+Enter in workbench mode must not launch chat')
  assert.equal(f.hasDrawer(), true)
  assert.equal(f.preview().knowledgeId, 'doc-1')

  // Reopen and press Escape -> closes palette
  f.store.openPalette('zp')
  await flush()
  await f.press('Escape')
  assert.equal(f.store.open, false)
})

test('selecting a metadata hit from the same Space or a different Space opens in-place reader drawer without losing current Space', async t => {
  const f = await mountWorkbenchPalette({ kbId: 'space-public' })
  t.after(f.dispose)

  // Same Space (space-public -> doc-1)
  await f.press('Enter')
  assert.equal(f.store.open, false)
  assert.equal(f.pushed.length, 0, 'same-Space metadata hit must not navigate')
  assert.equal(f.hasDrawer(), true)
  assert.equal(f.preview().knowledgeId, 'doc-1')
  assert.equal(f.route.params.kbId, 'space-public')

  await f.pressGlobalEscape()
  assert.equal(f.hasDrawer(), false)

  // Different Space (space-eng -> doc-2) while still on space-public
  f.store.openPalette('zp')
  await flush()
  await f.press('ArrowDown')
  await f.press('Enter')
  assert.equal(f.store.open, false)
  assert.equal(f.pushed.length, 0, 'cross-Space metadata hit must not navigate away from space-public')
  assert.equal(f.hasDrawer(), true)
  assert.equal(f.preview().knowledgeId, 'doc-2')
  assert.equal(f.route.params.kbId, 'space-public', 'active Space must remain unchanged')

  await f.pressGlobalEscape()
  assert.equal(f.hasDrawer(), false)
  assert.equal(f.route.params.kbId, 'space-public')
})
