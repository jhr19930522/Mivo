import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../../test-utils/vueFixture'

const FAST_DEBOUNCE_MS = 80
const source = readFileSync(new URL('./useSearch.ts', import.meta.url), 'utf8')

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (error: Error) => void
  const promise = new Promise<T>((done, fail) => { resolve = done; reject = fail })
  return { promise, resolve, reject }
}

type Reply = { success: boolean; data?: unknown; total?: number }
type MetaReq = ReturnType<typeof deferred<Reply>> & { q: string; kbIds?: string[] }
type BodyReq = ReturnType<typeof deferred<Reply>> & { query: string; kbIds?: string[] }

async function setupWorkbench(t: TestContext, options: {
  scoped?: string[]
  pendingKbs?: boolean
} = {}) {
  const f = fixture(t)
  const scope = vue.ref(options.scoped ?? [])
  const kbs = deferred<void>()
  if (!options.pendingKbs) kbs.resolve()

  const metadataRequests: MetaReq[] = []
  const bodyRequests: BodyReq[] = []
  const messageRequests: Array<{ query: string }> = []
  const errors = t.mock.method(console, 'error', () => {})

  const resources = {
    ensureKnowledgeBases: t.mock.fn(() => kbs.promise),
    rawKnowledgeBases: [
      { id: 'space-public', name: 'Public Plaza', space_type: 'public_plaza' },
      { id: 'space-eng', name: 'Engineering Space', space_type: 'department_project' },
    ],
    ensureAgents: t.mock.fn(async () => {}),
    agents: [{ id: 'agent-1', name: 'Assistant', is_builtin: false }],
  }

  const mod = f.evaluate(source, {
    vue,
    '@/config/mivoMode': {
      isWorkbenchOnlyMode: () => true,
    },
    '@/api/knowledge-base': {
      fastMetadataSearch(params: { q: string; knowledge_base_ids?: string[] }) {
        const req: MetaReq = { ...deferred<Reply>(), q: params.q, kbIds: params.knowledge_base_ids }
        metadataRequests.push(req)
        return req.promise
      },
      knowledgeSemanticSearch(params: { query: string; knowledge_base_ids?: string[] }) {
        const req: BodyReq = { ...deferred<Reply>(), query: params.query, kbIds: params.knowledge_base_ids }
        bodyRequests.push(req)
        return req.promise
      },
    },
    '@/api/chat-history': {
      searchMessages(params: { query: string }) {
        messageRequests.push({ query: params.query })
        return Promise.resolve({ success: true, data: { items: [], total: 0 } })
      },
    },
    '@/stores/organization': { useOrganizationStore: () => ({ sharedKnowledgeBases: [], sharedAgents: [] }) },
    '@/stores/chatResources': { useChatResourcesStore: () => resources },
    '@/stores/menu': {
      useMenuStore: () => ({
        menuArr: [{ path: 'creatChat', children: [{ id: 's-1', title: '招聘对话' }] }],
      }),
    },
  })

  const mounted = f.mount({
    setup: () => mod.useCmdkSearch({
      lockedKbIds: () => scope.value,
      enabled: () => true,
      agentsEnabled: () => true,
    }),
  })
  await flush()

  return {
    ...mounted,
    scope,
    kbs,
    resources,
    errors,
    metadataRequests,
    bodyRequests,
    messageRequests,
    tick: async (ms: number) => { t.mock.timers.tick(ms); await flush() },
  }
}

test('debounces input at 80ms and dispatches fast metadata + hybrid body search concurrently without message search', async t => {
  const f = await setupWorkbench(t)
  f.vm.query = 'zp'
  await flush()

  // Must NOT fire before 80ms
  await f.tick(FAST_DEBOUNCE_MS - 1)
  assert.equal(f.metadataRequests.length, 0)
  assert.equal(f.bodyRequests.length, 0)

  // Fires at 80ms
  await f.tick(1)
  assert.equal(f.metadataRequests.length, 1)
  assert.equal(f.metadataRequests[0].q, 'zp')
  assert.equal(f.bodyRequests.length, 1)
  assert.equal(f.bodyRequests[0].query, 'zp')
  assert.equal(f.messageRequests.length, 0, 'workbench mode must never query chat history messages')
  assert.equal(f.resources.ensureAgents.mock.callCount(), 0, 'workbench mode must never preload agents')
  assert.deepEqual(Array.from(f.vm.sessionMatches), [])
  assert.deepEqual(Array.from(f.vm.agentMatches), [])
})

test('renders fast metadata hits immediately without waiting for slow hybrid body search', async t => {
  const f = await setupWorkbench(t)
  f.vm.query = 'zp'
  await flush()
  await f.tick(FAST_DEBOUNCE_MS)

  assert.equal(f.vm.metadataLoading, true)
  assert.equal(f.vm.bodyLoading, true)
  assert.equal(f.vm.loading, true)

  // Engine 1 (fast metadata search) resolves in <20ms while Engine 2 (hybrid body) is still pending
  f.metadataRequests[0].resolve({
    success: true,
    data: [
      {
        id: 'doc-zp',
        knowledge_base_id: 'space-public',
        knowledge_base_name: 'Public Plaza',
        space_type: 'public_plaza',
        title: '招聘制度.pdf',
        file_name: '招聘制度.pdf',
        file_type: 'pdf',
        folder_path: '人事部/招聘',
        tags: [{ id: 't-1', name: '制度规范', color: '#0052d9' }],
      },
    ],
    total: 1,
  })
  await flush()

  // Metadata hits MUST already be available while body search is still streaming!
  assert.equal(f.vm.metadataLoading, false)
  assert.equal(f.vm.bodyLoading, true)
  assert.equal(f.vm.loading, true)
  assert.equal(f.vm.metadataHits.length, 1)
  assert.equal(f.vm.metadataHits[0].title, '招聘制度.pdf')
  assert.equal(f.vm.metadataHits[0].folderPath, '人事部/招聘')
  assert.equal(f.vm.metadataHits[0].tags[0].name, '制度规范')
  assert.equal(f.vm.fileGroups.length, 0)

  // Now Engine 2 (hybrid body search) settles
  f.bodyRequests[0].resolve({
    success: true,
    data: [
      {
        id: 'chunk-1',
        chunk_index: 0,
        knowledge_id: 'doc-zp',
        knowledge_base_id: 'space-public',
        knowledge_title: '招聘制度.pdf',
        content: '所有岗位招聘均须遵循公开透明流程',
        match_type: 'vector',
        score: 0.91,
      },
    ],
  })
  await flush()

  assert.equal(f.vm.metadataLoading, false)
  assert.equal(f.vm.bodyLoading, false)
  assert.equal(f.vm.loading, false)
  assert.equal(f.vm.metadataHits.length, 1)
  assert.equal(f.vm.fileGroups.length, 1)
  assert.equal(f.vm.fileGroups[0].chunks[0].id, 'chunk-1')
})

test('fast metadata search dispatches immediately even while KB discovery for body search is still pending', async t => {
  const f = await setupWorkbench(t, { pendingKbs: true })
  f.vm.query = 'zp'
  await flush()
  await f.tick(FAST_DEBOUNCE_MS)

  // Fast metadata search does NOT wait on client-side KB preload
  assert.equal(f.metadataRequests.length, 1)
  assert.equal(f.bodyRequests.length, 0)

  f.metadataRequests[0].resolve({
    success: true,
    data: [{ id: 'doc-zp', knowledge_base_id: 'space-public', knowledge_base_name: 'Public Plaza', title: '招聘制度.pdf', file_name: '招聘制度.pdf', file_type: 'pdf' }],
    total: 1,
  })
  await flush()
  assert.equal(f.vm.metadataHits.length, 1)

  f.kbs.resolve()
  await flush()
  assert.equal(f.bodyRequests.length, 1)
})

test('isolates engine failures independently and supports scoped Space queries on both engines', async t => {
  const f = await setupWorkbench(t, { scoped: ['space-eng'] })
  f.vm.query = '架构'
  await flush()
  await f.tick(FAST_DEBOUNCE_MS)

  assert.deepEqual(Array.from(f.metadataRequests[0].kbIds!), ['space-eng'])
  assert.deepEqual(Array.from(f.bodyRequests[0].kbIds!), ['space-eng'])

  // Body engine fails, metadata engine succeeds
  f.metadataRequests[0].resolve({
    success: true,
    data: [{ id: 'doc-arch', knowledge_base_id: 'space-eng', knowledge_base_name: 'Engineering Space', title: 'Mivo架构设计.md', file_name: 'Mivo架构设计.md', file_type: 'md' }],
    total: 1,
  })
  f.bodyRequests[0].reject(new Error('reranker timeout'))
  await flush()

  assert.equal(f.vm.metadataHits.length, 1)
  assert.deepEqual(Array.from(f.vm.searchFailures), ['knowledge'])
  assert.equal(f.vm.loading, false)
})

test('preserves source_locators, anchor metadata, and filename on hybrid body search hits for drawer highlight anchoring', async t => {
  const f = await setupWorkbench(t)
  f.vm.query = '显存预算'
  await flush()
  await f.tick(FAST_DEBOUNCE_MS)

  f.metadataRequests[0].resolve({ success: true, data: [], total: 0 })
  f.bodyRequests[0].resolve({
    success: true,
    data: [
      {
        id: 'chunk-pdf-4',
        chunk_index: 3,
        knowledge_id: 'doc-gpu',
        knowledge_base_id: 'space-public',
        knowledge_title: '部署架构.pdf',
        knowledge_filename: '部署架构.pdf',
        knowledge_source: 'upload',
        chunk_type: 'text',
        content: '本地 RTX 5060 8 GB 显存仅驻留嵌入与重排模型。',
        matched_content: '8 GB 显存仅驻留嵌入与重排模型',
        match_type: 'vector',
        score: 0.94,
        source_locators: [
          { type: 'pdf', mapping: 'exact', page: 4, quote: '本地 RTX 5060 8 GB 显存仅驻留嵌入与重排模型。' },
        ],
        anchor: { type: 'pdf', page_no: 4, excerpt: '8 GB 显存仅驻留嵌入与重排模型' },
      },
    ],
  })
  await flush()

  assert.equal(f.vm.fileGroups.length, 1)
  assert.equal(f.vm.fileGroups[0].fileName, '部署架构.pdf')
  const hit = f.vm.fileGroups[0].chunks[0]
  assert.equal(hit.knowledge_filename, '部署架构.pdf')
  assert.equal(hit.source_locators?.[0]?.page, 4)
  assert.equal(hit.anchor?.page_no, 4)
})
