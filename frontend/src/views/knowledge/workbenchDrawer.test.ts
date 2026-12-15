import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import * as stall from '../../utils/knowledgeProcessingStall.ts'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

import {
  createWorkbenchDrawerScrollState,
  shouldCloseDrawerOnEscape,
} from './workbenchDrawer'

test('drawer scroll state captures exact scrollTop on open, preserves across doc switches, and restores on close', () => {
  const scrollState = createWorkbenchDrawerScrollState()
  const scrollEl = { scrollTop: 1480 }

  // Open Doc A while scrolled to 1480
  scrollState.captureBeforeOpen(false, scrollEl)
  assert.equal(scrollState.savedScrollTop(), 1480)

  // Center pane narrows while drawer is open and shifts scrollTop
  scrollEl.scrollTop = 1190

  // Clicking Doc B while drawer is already open keeps the original 1480 anchor
  scrollState.captureBeforeOpen(true, scrollEl)
  assert.equal(scrollState.savedScrollTop(), 1480)

  // Closing the drawer restores exact scrollTop (1480)
  const restored = scrollState.restoreAfterClose(scrollEl)
  assert.equal(restored, 1480)
  assert.equal(scrollEl.scrollTop, 1480)
  assert.equal(scrollState.savedScrollTop(), null)
})

test('shouldCloseDrawerOnEscape closes only on clean Escape when drawer is open and no overlay/input owns Escape', () => {
  assert.equal(
    shouldCloseDrawerOnEscape({ key: 'Escape' }, { drawerOpen: true, hasBlockingOverlay: false }),
    true,
  )
  assert.equal(
    shouldCloseDrawerOnEscape({ key: 'Escape' }, { drawerOpen: false, hasBlockingOverlay: false }),
    false,
  )
  assert.equal(
    shouldCloseDrawerOnEscape({ key: 'Enter' }, { drawerOpen: true, hasBlockingOverlay: false }),
    false,
  )
  assert.equal(
    shouldCloseDrawerOnEscape(
      { key: 'Escape', defaultPrevented: true },
      { drawerOpen: true, hasBlockingOverlay: false },
    ),
    false,
  )
  assert.equal(
    shouldCloseDrawerOnEscape(
      { key: 'Escape', isComposing: true },
      { drawerOpen: true, hasBlockingOverlay: false },
    ),
    false,
  )
  assert.equal(
    shouldCloseDrawerOnEscape(
      { key: 'Escape', keyCode: 229 },
      { drawerOpen: true, hasBlockingOverlay: false },
    ),
    false,
  )
  assert.equal(
    shouldCloseDrawerOnEscape({ key: 'Escape' }, { drawerOpen: true, hasBlockingOverlay: true }),
    false,
  )
  assert.equal(
    shouldCloseDrawerOnEscape(
      { key: 'Escape', target: { tagName: 'INPUT' } as any },
      { drawerOpen: true, hasBlockingOverlay: false },
    ),
    false,
  )
  assert.equal(
    shouldCloseDrawerOnEscape(
      { key: 'Escape', target: { tagName: 'TEXTAREA' } as any },
      { drawerOpen: true, hasBlockingOverlay: false },
    ),
    false,
  )
})

async function setupKnowledgeBase(t: TestContext, kbOverrides: Record<string, unknown> = {}) {
  const f = fixture(t)
  const route = vue.reactive({ params: { kbId: 'space-1' }, query: {} })
  const pushed: unknown[] = []
  const replaced: unknown[] = []
  const initialDocs = [
    { id: 'doc-1', file_name: 'Spec.pdf', parse_status: 'completed', folder_path: '' },
    { id: 'doc-2', file_name: 'Guide.md', parse_status: 'completed', folder_path: '' },
  ]
  const hook = {
    cardList: vue.ref<any[]>([]),
    total: vue.ref(0),
    moreIndex: vue.ref(-1),
    details: vue.reactive({ id: '', tags: [] as any[] }),
    getKnowled: t.mock.fn(async () => {
      hook.cardList.value = initialDocs.map((d) => ({ ...d }))
      hook.total.value = initialDocs.length
    }),
    getCardDetails: t.mock.fn((item: any) => {
      hook.details.id = item.id
    }),
    getfDetails() {},
    onVisibleChange() {},
  }
  const page = f.component(new URL('./KnowledgeBase.vue', import.meta.url), {
    'vue-router': {
      useRoute: () => route,
      useRouter: () => ({
        push: (target: unknown) => pushed.push(target),
        replace: (target: unknown) => replaced.push(target),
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
          indexing_strategy: { wiki_enabled: true },
          ...kbOverrides,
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
    },
  })
  await flush()
  return { ...f, ...page, route, hook, pushed, replaced }
}

test('clicking a Document opens the docked reading drawer in place without navigating away, and Esc restores exact scrollTop', async (t) => {
  const f = await setupKnowledgeBase(t)
  const scrollContainer = { scrollTop: 1640, scrollHeight: 4000, clientHeight: 800 }
  f.vm.knowledgeScroll = scrollContainer

  // Clicking a Document opens the drawer in place without calling router.push
  f.vm.openKnowledgeItem(f.hook.cardList.value[0])
  await flush()
  assert.equal(f.vm.isCardDetails, true)
  assert.equal(f.hook.details.id, 'doc-1')
  assert.deepEqual(f.pushed, [])

  // Simulate center list narrowing shifting scrollTop while drawer is open
  scrollContainer.scrollTop = 1310

  // Dispatch Esc on window -> closes drawer and restores exact 1640 scrollTop
  let prevented = false
  const escEvent = Object.assign(new Event('keydown'), {
    key: 'Escape',
    isComposing: false,
    keyCode: 27,
    preventDefault() { prevented = true },
  })
  f.window.dispatchEvent(escEvent)
  await flush()
  t.mock.timers.tick(32)
  await flush()

  assert.equal(prevented, true)
  assert.equal(f.vm.isCardDetails, false)
  assert.equal(scrollContainer.scrollTop, 1640)
})

test('Esc does not close the reading drawer while a blocking overlay owns Escape', async (t) => {
  const f = await setupKnowledgeBase(t)
  const scrollContainer = { scrollTop: 900, scrollHeight: 3000, clientHeight: 800 }
  f.vm.knowledgeScroll = scrollContainer
  f.vm.openKnowledgeItem(f.hook.cardList.value[0])
  await flush()
  assert.equal(f.vm.isCardDetails, true)

  // Batch tag dialog open -> Esc yields
  f.vm.batchTagDialogVisible = true
  let prevented = false
  f.window.dispatchEvent(
    Object.assign(new Event('keydown'), {
      key: 'Escape',
      keyCode: 27,
      preventDefault() { prevented = true },
    }),
  )
  await flush()
  assert.equal(prevented, false)
  assert.equal(f.vm.isCardDetails, true)
})

test('landing on /platform/knowledge-bases without kbId auto-selects the default Space in workbench-only mode', async (t) => {
  const f = fixture(t)
  const route = vue.reactive({ params: {} as Record<string, string>, query: {} })
  const replaced: unknown[] = []
  const hook = {
    cardList: vue.ref<any[]>([]),
    total: vue.ref(0),
    moreIndex: vue.ref(-1),
    details: vue.reactive({ id: '' }),
    getKnowled: t.mock.fn(async () => {}),
    getCardDetails() {},
    getfDetails() {},
    onVisibleChange() {},
  }
  f.component(new URL('./KnowledgeBase.vue', import.meta.url), {
    'vue-router': {
      useRoute: () => route,
      useRouter: () => ({ replace: (target: unknown) => replaced.push(target), push() {} }),
    },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {}, info() {}, warning() {} } },
    '@/hooks/useKnowledgeBase': () => hook,
    '@/stores/ui': { useUIStore: () => ({ clearSelectedTagIds() {} }) },
    '@/stores/organization': {
      useOrganizationStore: () => ({
        sharedKnowledgeBases: [],
        async fetchSharedKnowledgeBases() {},
        getKBPermission: () => 'owner',
      }),
    },
    '@/stores/auth': { useAuthStore: () => ({ hasRole: () => true, user: { id: 'member-1' } }) },
    '@/stores/chatResources': {
      useChatResourcesStore: () => ({
        fetchKnowledgeBaseById: async (id: string) => ({ id, type: 'document' }),
        rawKnowledgeBases: [
          { id: 'vault-1', name: 'My Vault', type: 'document', space_type: 'personal_vault' },
          { id: 'plaza-1', name: 'Public Plaza', type: 'document', space_type: 'public_plaza' },
        ],
        async ensureKnowledgeBases() {},
      }),
    },
    '@/stores/editorResources': { useEditorResourcesStore: () => ({ parserEngines: [], async ensureParserEngines() {} }) },
    '@/stores/uploadConfirm': { useUploadConfirmStore: () => ({}) },
    '@/stores/uploadTasks': { useUploadTasksStore: () => ({}) },
    '@/hooks/useMarqueeSelect': { useMarqueeSelect: () => ({}) },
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
      listKnowledgeFolders: async () => ({ data: { folders: [] } }),
      listKnowledgeTags: async () => ({ data: { data: [], total: 0 } }),
      batchQueryKnowledge: async () => ({ success: true, data: [] }),
    },
  })
  await flush()
  assert.deepEqual(replaced, ['/platform/knowledge-bases/plaza-1'])
})

test('KnowledgeBase hides wiki and graph tabs in workbench-only mode and mounts three-column docked layout', async (t) => {
  const f = await setupKnowledgeBase(t)
  // Even with indexing_strategy.wiki_enabled = true, wiki and graph tabs are hidden
  const tabKeys = f.vm.kbViewTabs.map((tab: { key: string }) => tab.key)
  assert.equal(tabKeys.includes('wiki'), false)
  assert.equal(tabKeys.includes('graph'), false)
  assert.ok(tabKeys.includes('documents'))

  const kbSource = readFileSync(new URL('./KnowledgeBase.vue', import.meta.url), 'utf8')
  const docContentSource = readFileSync(new URL('../../components/doc-content.vue', import.meta.url), 'utf8')
  assert.match(kbSource, /<WorkbenchLeftPane\b/)
  assert.match(kbSource, /:docked="workbenchOnly"/)
  assert.match(docContentSource, /DocDrawerShell/)
})
