import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import * as stall from '../../utils/knowledgeProcessingStall.ts'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

async function setupInSpaceSearch(t: TestContext, bodyHits: any[]) {
  const f = fixture(t)
  const route = vue.reactive({ params: { kbId: 'space-1' }, query: {} })
  const pushed: unknown[] = []
  const searchCalls: Array<{ query: string; knowledge_base_ids?: string[] }> = []
  const initialDocs = [
    { id: 'doc-pdf', file_name: '架构白皮书.pdf', file_type: 'pdf', parse_status: 'completed', folder_path: '' },
    { id: 'doc-xlsx', file_name: '2026预算.xlsx', file_type: 'xlsx', parse_status: 'completed', folder_path: '' },
  ]
  const hook = {
    cardList: vue.ref<any[]>([]),
    total: vue.ref(0),
    moreIndex: vue.ref(-1),
    details: vue.reactive({ id: '', file_type: '', file_hash: '', title: '', tags: [] as any[] }),
    getKnowled: t.mock.fn(async () => {
      hook.cardList.value = initialDocs.map((d) => ({ ...d }))
      hook.total.value = initialDocs.length
    }),
    getCardDetails: t.mock.fn((item: any) => {
      hook.details.id = item.id
      hook.details.file_type = item.file_type || ''
      hook.details.title = item.file_name || item.title || ''
    }),
    getfDetails() {},
    onVisibleChange() {},
  }

  const page = f.component(new URL('./KnowledgeBase.vue', import.meta.url), {
    'vue-router': {
      useRoute: () => route,
      useRouter: () => ({
        push: (target: unknown) => pushed.push(target),
        replace() {},
      }),
    },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {}, info() {}, warning() {} } },
    '@/hooks/useKnowledgeBase': () => hook,
    '@/stores/ui': {
      useUIStore: () => ({
        showSettingsModal: false,
        showKBEditorModal: false,
        clearSelectedTagIds() {},
        toggleSelectedTagId() {},
        openCreateKB() {},
      }),
    },
    '@/stores/organization': {
      useOrganizationStore: () => ({ sharedKnowledgeBases: [], getKBPermission: () => 'owner' }),
    },
    '@/stores/auth': { useAuthStore: () => ({ hasRole: () => true, user: { id: 'member-1' } }) },
    '@/stores/chatResources': {
      useChatResourcesStore: () => ({
        fetchKnowledgeBaseById: async (id: string) => ({
          id,
          name: 'Public Plaza',
          type: 'document',
        }),
        rawKnowledgeBases: [{ id: 'space-1', name: 'Public Plaza', type: 'document', space_type: 'public_plaza' }],
        async ensureKnowledgeBases() {},
      }),
    },
    '@/stores/editorResources': {
      useEditorResourcesStore: () => ({ parserEngines: [], async ensureParserEngines() {} }),
    },
    '@/stores/uploadConfirm': { useUploadConfirmStore: () => ({}) },
    '@/stores/uploadTasks': { useUploadTasksStore: () => ({}) },
    '@/hooks/useMarqueeSelect': { useMarqueeSelect: () => ({ shouldSuppressClick: () => false }) },
    '@/composables/useAssistantPageContext': { useAssistantPageContext() {} },
    '@/utils/kbPermission': { permissionCanEditKB: () => true, permissionCanManageKB: () => true },
    '@/utils/knowledgeDeletion': {},
    '@/utils/knowledgeTrace': {},
    '@/utils/knowledgeProcessingStall': stall,
    '@/api/wiki': {},
    '@/api/regulation': {},
    '@/api/basis': {},
    '@/api/knowledge-base': {},
    '@/api/knowledge-base/index': {
      listKnowledgeFolders: async () => ({ data: { root_document_count: 2, total_document_count: 2, folders: [] } }),
      listKnowledgeTags: async () => ({ data: { data: [], total: 0 } }),
      batchQueryKnowledge: async () => ({ success: true, data: [] }),
      knowledgeSemanticSearch: async (payload: { query: string; knowledge_base_ids?: string[] }) => {
        searchCalls.push(payload)
        return { success: true, data: bodyHits }
      },
    },
  })
  await flush()
  return { ...f, ...page, hook, pushed, searchCalls }
}

test('in-Space hybrid search hit opens right-hand drawer in place with yellow highlight locate payload, and Esc restores exact scroll position', async (t) => {
  const hits = [
    {
      id: 'chunk-pdf-5',
      knowledge_id: 'doc-pdf',
      knowledge_base_id: 'space-1',
      knowledge_title: '架构白皮书.pdf',
      knowledge_filename: '架构白皮书.pdf',
      content: '本地 RTX 5060 显存预算严格控制在 8 GB 以内。',
      matched_content: '显存预算严格控制在 8 GB 以内',
      score: 0.95,
      match_type: 'vector',
      source_locators: [
        {
          type: 'pdf',
          mapping: 'exact',
          page: 5,
          quote: '本地 RTX 5060 显存预算严格控制在 8 GB 以内。',
        },
      ],
      anchor: { type: 'pdf', page_no: 5, excerpt: '显存预算严格控制在 8 GB 以内' },
    },
    {
      id: 'chunk-xlsx-2',
      knowledge_id: 'doc-xlsx',
      knowledge_base_id: 'space-1',
      knowledge_title: '2026预算.xlsx',
      knowledge_filename: '2026预算.xlsx',
      content: '| 觅知一期 | 120万 |',
      score: 0.89,
      match_type: 'keyword',
      source_locators: [
        {
          type: 'sheet',
          mapping: 'exact',
          sheet: '研发预算',
          row_start: 4,
          row_end: 6,
          quote: '| 觅知一期 | 120万 |',
        },
      ],
      anchor: { type: 'sheet', sheet: '研发预算', row_start: 4, row_end: 6, excerpt: '| 觅知一期 | 120万 |' },
    },
  ]

  const f = await setupInSpaceSearch(t, hits)
  const scrollContainer = { scrollTop: 1820, scrollHeight: 5000, clientHeight: 800 }
  f.vm.knowledgeScroll = scrollContainer

  // Typing in the in-Space search box runs Space-scoped hybrid body search
  f.vm.docSearchKeyword = '显存预算'
  await flush()
  t.mock.timers.tick(350)
  await flush()

  assert.equal(f.searchCalls.length, 1)
  assert.equal(f.searchCalls[0]?.query, '显存预算')
  assert.deepEqual(Array.from(f.searchCalls[0]?.knowledge_base_ids || []), ['space-1'])
  assert.equal(f.vm.inSpaceBodyHits.length, 2)

  // Clicking PDF body hit opens right-hand drawer in place without router.push
  f.vm.openSearchHitInDrawer(f.vm.inSpaceBodyHits[0])
  await flush()
  assert.equal(f.vm.isCardDetails, true)
  assert.equal(f.hook.details.id, 'doc-pdf')
  assert.deepEqual(f.pushed, [])
  assert.ok(f.vm.activeDrawerLocate, 'must pass SourceLocateRequest to right-hand drawer')
  assert.equal(f.vm.activeDrawerLocate.locators[0]?.type, 'pdf')
  assert.equal(f.vm.activeDrawerLocate.locators[0]?.page, 5)
  assert.equal(f.vm.activeDrawerLocate.sentence, '显存预算严格控制在 8 GB 以内')
  const firstToken = f.vm.activeDrawerLocate.token

  // Simulate center list reflow while drawer is open
  scrollContainer.scrollTop = 1400

  // Clicking Excel body hit updates locate payload in place while keeping original 1820 scroll anchor
  f.vm.openSearchHitInDrawer(f.vm.inSpaceBodyHits[1])
  await flush()
  assert.equal(f.hook.details.id, 'doc-xlsx')
  assert.ok(f.vm.activeDrawerLocate.token > firstToken)
  assert.equal(f.vm.activeDrawerLocate.locators[0]?.type, 'sheet')
  assert.equal(f.vm.activeDrawerLocate.locators[0]?.sheet, '研发预算')
  assert.equal(f.vm.activeDrawerLocate.locators[0]?.row_start, 4)
  assert.equal(f.vm.activeDrawerLocate.locators[0]?.row_end, 6)

  // Pressing Esc closes drawer, clears active locate, and restores exact 1820 scrollTop
  let prevented = false
  f.window.dispatchEvent(
    Object.assign(new Event('keydown'), {
      key: 'Escape',
      isComposing: false,
      keyCode: 27,
      preventDefault() { prevented = true },
    }),
  )
  await flush()
  t.mock.timers.tick(32)
  await flush()

  assert.equal(prevented, true)
  assert.equal(f.vm.isCardDetails, false)
  assert.equal(f.vm.activeDrawerLocate, null)
  assert.equal(scrollContainer.scrollTop, 1820)
})

test('opening a regular document card clears any previous search-hit locate payload', async (t) => {
  const f = await setupInSpaceSearch(t, [])
  f.vm.openSearchHitInDrawer({
    id: 'chunk-1',
    knowledge_id: 'doc-pdf',
    content: '正文片段',
    source_locators: [{ type: 'pdf', mapping: 'exact', page: 2, quote: '正文片段' }],
  })
  await flush()
  assert.ok(f.vm.activeDrawerLocate)

  f.vm.openKnowledgeItem(f.hook.cardList.value[1])
  await flush()
  assert.equal(f.vm.activeDrawerLocate, null)
})

test('DocContent forwards :locate prop into DocumentPreview in source-mode and switches to preview view on locate', () => {
  const docContentSource = readFileSync(new URL('../../components/doc-content.vue', import.meta.url), 'utf8')
  assert.match(docContentSource, /defineProps\([\s\S]*"locate"/)
  const previewTagMatch = docContentSource.match(/<DocumentPreview[\s\S]*?\/>/)
  assert.ok(previewTagMatch)
  assert.match(previewTagMatch[0], /:locate="locate"/)
  assert.match(docContentSource, /watch\(\(\) => props\.locate\?\.token/)
})
