import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import * as stall from '../../utils/knowledgeProcessingStall.ts'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

import {
  applyOptimisticDocumentTags,
  applyOptimisticFolderRename,
  applyOptimisticMoveToFolder,
  cloneFolderTree,
} from './optimisticMutations'

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const plain = <T>(v: T): T => JSON.parse(JSON.stringify(v))

const sampleTree = () => ({
  root_document_count: 1,
  total_document_count: 4,
  folders: [
    {
      path: 'eng',
      name: 'eng',
      document_count: 1,
      total_count: 3,
      children: [
        { path: 'eng/specs', name: 'specs', document_count: 2, total_count: 2, children: [] },
      ],
    },
  ],
})

test('applyOptimisticDocumentTags updates matching documents without mutating original snapshot', () => {
  const original = [
    { id: 'd1', file_name: 'A.pdf', tags: [{ id: 't1', name: 'Old' }] },
    { id: 'd2', file_name: 'B.pdf', tags: [] },
  ]
  const updated = applyOptimisticDocumentTags(original, ['d1'], [
    { id: 't1', name: 'Old' },
    { id: 't2', name: 'New' },
  ])
  assert.deepEqual(original[0].tags, [{ id: 't1', name: 'Old' }])
  assert.deepEqual(updated[0].tags, [
    { id: 't1', name: 'Old' },
    { id: 't2', name: 'New' },
  ])
  assert.deepEqual(updated[1].tags, [])
})

test('applyOptimisticMoveToFolder updates counts, creates new target folder, and filters browsing list', () => {
  const tree = sampleTree()
  const cards = [
    { id: 'd1', file_name: 'Spec1.pdf', folder_path: 'eng/specs' },
    { id: 'd2', file_name: 'Spec2.pdf', folder_path: 'eng/specs' },
  ]
  const res = applyOptimisticMoveToFolder({
    cards,
    total: 2,
    folderTree: tree,
    selectedFolderPath: 'eng/specs',
    isFiltering: false,
    ids: ['d1'],
    targetFolderPath: 'archive/2026',
  })

  // Snapshot untouched
  assert.equal(tree.folders[0].children![0].document_count, 2)
  assert.equal(cards.length, 2)

  // Optimistic result removes d1 from eng/specs and creates archive/2026
  assert.deepEqual(
    res.cards.map((c) => c.id),
    ['d2'],
  )
  assert.equal(res.total, 1)
  const archive = res.folderTree!.folders.find((f) => f.path === 'archive')
  assert.ok(archive, 'archive folder should be created optimistically')
  assert.equal(archive!.total_count, 1)
  assert.equal(archive!.children![0].path, 'archive/2026')
  assert.equal(archive!.children![0].document_count, 1)
  const eng = res.folderTree!.folders.find((f) => f.path === 'eng')!
  assert.equal(eng.total_count, 2)
  assert.equal(eng.children![0].document_count, 1)
})

test('applyOptimisticFolderRename rewrites tree paths, document folder_path, and selectedFolderPath', () => {
  const tree = sampleTree()
  const cards = [
    { id: 'd1', file_name: 'Spec1.pdf', folder_path: 'eng/specs' },
    { id: 'd2', file_name: 'Root.pdf', folder_path: '' },
  ]
  const res = applyOptimisticFolderRename({
    cards,
    folderTree: tree,
    selectedFolderPath: 'eng/specs',
    from: 'eng',
    to: 'engineering',
  })

  assert.equal(tree.folders[0].path, 'eng')
  assert.equal(res.selectedFolderPath, 'engineering/specs')
  assert.equal(res.cards[0].folder_path, 'engineering/specs')
  assert.equal(res.cards[1].folder_path, '')
  assert.equal(res.folderTree!.folders[0].path, 'engineering')
  assert.equal(res.folderTree!.folders[0].name, 'engineering')
  assert.equal(res.folderTree!.folders[0].children![0].path, 'engineering/specs')
  assert.notEqual(cloneFolderTree(tree), tree)
})

async function setupWorkbench(t: TestContext) {
  const f = fixture(t)
  const route = vue.reactive({ params: { kbId: 'space-1' }, query: {} })
  const cards = vue.ref<any[]>([])
  const total = vue.ref(0)
  const details = vue.reactive({ id: 'doc-1', tags: [{ id: 't1', name: 'Draft' }] as any[] })
  const getKnowled = t.mock.fn(async () => {})
  const hook = {
    cardList: cards,
    total,
    moreIndex: vue.ref(-1),
    details,
    getKnowled,
    getCardDetails() {},
    getfDetails() {},
    onVisibleChange() {},
  }

  let tagDeferred: ReturnType<typeof deferred<any>> | null = null
  let moveDeferred: ReturnType<typeof deferred<any>> | null = null
  let renameDeferred: ReturnType<typeof deferred<any>> | null = null
  let deleteFolderDeferred: ReturnType<typeof deferred<any>> | null = null

  const updateKnowledgeTagBatch = t.mock.fn(() => {
    tagDeferred = deferred<any>()
    return tagDeferred.promise
  })
  const moveKnowledgeToFolder = t.mock.fn(() => {
    moveDeferred = deferred<any>()
    return moveDeferred.promise
  })
  const renameKnowledgeFolder = t.mock.fn(() => {
    renameDeferred = deferred<any>()
    return renameDeferred.promise
  })
  const deleteKnowledgeFolder = t.mock.fn(() => {
    deleteFolderDeferred = deferred<any>()
    return deleteFolderDeferred.promise
  })
  let currentServerTree = sampleTree()
  const listKnowledgeFolders = t.mock.fn(async () => ({ data: currentServerTree }))
  const listKnowledgeTags = t.mock.fn(async () => ({
    data: {
      data: [
        { id: 't1', name: 'Draft' },
        { id: 't2', name: 'Approved' },
      ],
      total: 2,
    },
  }))

  const toasts: Array<{ kind: string; message: string }> = []
  const MessagePlugin = {
    success: (message: string) => toasts.push({ kind: 'success', message }),
    error: (message: string) => toasts.push({ kind: 'error', message }),
    warning: (message: string) => toasts.push({ kind: 'warning', message }),
    info: (message: string) => toasts.push({ kind: 'info', message }),
  }

  const page = f.component(new URL('./KnowledgeBase.vue', import.meta.url), {
    'vue-router': { useRoute: () => route, useRouter: () => ({ replace() {}, push() {} }) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin },
    '@/hooks/useKnowledgeBase': () => hook,
    '@/stores/ui': { useUIStore: () => ({ clearSelectedTagIds() {}, toggleSelectedTagId() {} }) },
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
        fetchKnowledgeBaseById: async (id: string) => ({ id, name: 'Public Plaza', type: 'document' }),
        rawKnowledgeBases: [{ id: 'space-1', name: 'Public Plaza', type: 'document', space_type: 'public_plaza' }],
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
      listKnowledgeFolders,
      listKnowledgeTags,
      updateKnowledgeTagBatch,
      moveKnowledgeToFolder,
      renameKnowledgeFolder,
      deleteKnowledgeFolder,
      batchQueryKnowledge: async () => ({ success: true, data: [] }),
    },
  })
  await flush()

  // Seed loaded state inside eng/specs
  page.vm.selectedFolderPath = 'eng/specs'
  await flush()
  cards.value = [
    { id: 'doc-1', file_name: 'Spec1.pdf', folder_path: 'eng/specs', parse_status: 'completed', tags: [{ id: 't1', name: 'Draft' }] },
    { id: 'doc-2', file_name: 'Spec2.pdf', folder_path: 'eng/specs', parse_status: 'completed', tags: [] },
  ]
  total.value = 2
  page.vm.folderTree = sampleTree()
  await flush()
  getKnowled.mock.resetCalls()
  listKnowledgeFolders.mock.resetCalls()
  toasts.length = 0

  return {
    ...f,
    ...page,
    cards,
    total,
    details,
    toasts,
    getKnowled,
    listKnowledgeFolders,
    updateKnowledgeTagBatch,
    moveKnowledgeToFolder,
    renameKnowledgeFolder,
    deleteKnowledgeFolder,
    tagDeferred: () => tagDeferred!,
    moveDeferred: () => moveDeferred!,
    renameDeferred: () => renameDeferred!,
    deleteFolderDeferred: () => deleteFolderDeferred!,
    setServerTree: (tree: ReturnType<typeof sampleTree>) => { currentServerTree = tree },
  }
}

test('optimistic tag add/remove updates UI immediately and reverts with error toast on server rejection', async (t) => {
  const s = await setupWorkbench(t)

  const pending = s.vm.saveDocumentTagsOptimistic('doc-1', ['t2'], [{ id: 't2', name: 'Approved' }])
  // Immediately reflected BEFORE server settles
  assert.deepEqual(plain(s.cards.value[0].tags), [{ id: 't2', name: 'Approved' }])
  assert.deepEqual(plain(s.details.tags), [{ id: 't2', name: 'Approved' }])
  assert.equal(s.updateKnowledgeTagBatch.mock.callCount(), 1)

  // Server rejects -> exact rollback + error toast
  s.tagDeferred().reject(new Error('permission denied'))
  await pending
  await flush()

  assert.deepEqual(plain(s.cards.value[0].tags), [{ id: 't1', name: 'Draft' }])
  assert.deepEqual(plain(s.details.tags), [{ id: 't1', name: 'Draft' }])
  assert.deepEqual(s.toasts.at(-1), { kind: 'error', message: 'permission denied' })
})

test('optimistic move Document to Folder updates list & tree immediately and reverts with error toast on failure', async (t) => {
  const s = await setupWorkbench(t)
  const beforeCards = plain(s.cards.value)
  const beforeTree = plain(s.vm.folderTree)

  const pending = s.vm.moveKnowledgeIntoFolder(['doc-1'], 'archive')
  // Immediately reflected BEFORE server settles
  assert.deepEqual(s.cards.value.map((c: any) => c.id), ['doc-2'])
  assert.equal(s.total.value, 1)
  assert.ok(s.vm.folderTree.folders.some((f: any) => f.path === 'archive'))
  assert.equal(s.moveKnowledgeToFolder.mock.callCount(), 1)

  // Server rejects -> exact rollback + error toast
  s.moveDeferred().reject(new Error('folder move rejected'))
  await pending
  await flush()

  assert.deepEqual(plain(s.cards.value), beforeCards)
  assert.equal(s.total.value, 2)
  assert.deepEqual(plain(s.vm.folderTree), beforeTree)
  assert.deepEqual(s.toasts.at(-1), { kind: 'error', message: 'folder move rejected' })
})

test('optimistic Folder rename updates tree & breadcrumb immediately without premature fetch and reverts on failure', async (t) => {
  const s = await setupWorkbench(t)
  const beforeCards = plain(s.cards.value)
  const beforeTree = plain(s.vm.folderTree)

  const pending = s.vm.handleFolderRename({ from: 'eng', to: 'engineering' })
  await flush()

  // Immediately reflected BEFORE server settles
  assert.equal(s.vm.selectedFolderPath, 'engineering/specs')
  assert.equal(s.vm.folderTree.folders[0].path, 'engineering')
  assert.equal(s.cards.value[0].folder_path, 'engineering/specs')
  assert.equal(s.getKnowled.mock.callCount(), 0, 'must not fetch the unrenamed folder before server confirms')
  assert.equal(s.renameKnowledgeFolder.mock.callCount(), 1)

  // Server rejects -> exact rollback + error toast
  s.renameDeferred().reject(new Error('rename rejected'))
  await pending
  await flush()

  assert.equal(s.vm.selectedFolderPath, 'eng/specs')
  assert.deepEqual(plain(s.vm.folderTree), beforeTree)
  assert.deepEqual(plain(s.cards.value), beforeCards)
  assert.deepEqual(s.toasts.at(-1), { kind: 'error', message: 'rename rejected' })
})

test('optimistic Folder rename commits cleanly and shows success toast when server accepts', async (t) => {
  const s = await setupWorkbench(t)

  const pending = s.vm.handleFolderRename({ from: 'eng', to: 'engineering' })
  await flush()
  assert.equal(s.vm.selectedFolderPath, 'engineering/specs')

  s.setServerTree({
    root_document_count: 1,
    total_document_count: 4,
    folders: [
      {
        path: 'engineering',
        name: 'engineering',
        document_count: 1,
        total_count: 3,
        children: [
          { path: 'engineering/specs', name: 'specs', document_count: 2, total_count: 2, children: [] },
        ],
      },
    ],
  })
  s.renameDeferred().resolve({ success: true, data: { moved_count: 3 } })
  await pending
  await flush()

  assert.equal(s.vm.selectedFolderPath, 'engineering/specs')
  assert.deepEqual(s.toasts.at(-1), { kind: 'success', message: 'knowledgeBase.folderTree.renameSuccess' })
})

test('optimistic tag update persists and shows success toast when server accepts', async (t) => {
  const s = await setupWorkbench(t)

  const pending = s.vm.saveDocumentTagsOptimistic('doc-1', ['t1', 't2'], [
    { id: 't1', name: 'Draft' },
    { id: 't2', name: 'Approved' },
  ])
  assert.deepEqual(plain(s.cards.value[0].tags), [
    { id: 't1', name: 'Draft' },
    { id: 't2', name: 'Approved' },
  ])

  s.tagDeferred().resolve({ success: true })
  await pending
  await flush()

  assert.deepEqual(plain(s.cards.value[0].tags), [
    { id: 't1', name: 'Draft' },
    { id: 't2', name: 'Approved' },
  ])
  assert.deepEqual(s.toasts.at(-1), { kind: 'success', message: 'knowledgeBase.tagUpdateSuccess' })
})

test('optimistic batch tag update reverts cleanly with error toast on server rejection', async (t) => {
  const s = await setupWorkbench(t)
  const beforeCards = plain(s.cards.value)
  s.vm.selectedIds = new Set(['doc-1', 'doc-2'])
  s.vm.batchTagDialogVisible = true

  const pending = s.vm.onBatchTagConfirm(['t2'])
  // Immediately reflected before server settles
  assert.equal(s.vm.batchTagDialogVisible, false)
  assert.deepEqual(plain(s.cards.value[0].tags), [{ id: 't2', name: 'Approved' }])
  assert.deepEqual(plain(s.cards.value[1].tags), [{ id: 't2', name: 'Approved' }])

  s.tagDeferred().reject(new Error('batch tag rejected'))
  await pending
  await flush()

  assert.deepEqual(plain(s.cards.value), beforeCards)
  assert.deepEqual([...s.vm.selectedIds], ['doc-1', 'doc-2'])
  assert.deepEqual(s.toasts.at(-1), { kind: 'error', message: 'batch tag rejected' })
})

test('optimistic tag updates preserve AI provenance alongside newly added manual tags', () => {
  const original = [
    {
      id: 'd1',
      file_name: 'Spec.pdf',
      tags: [
        { id: 't-ai', name: 'Architecture', color: '#722ed1', source: 'ai' as const },
      ],
    },
  ]
  const updated = applyOptimisticDocumentTags(original, ['d1'], [
    { id: 't-ai', name: 'Architecture', color: '#722ed1', source: 'ai' },
    { id: 't-manual', name: 'Pinned', source: 'manual' },
  ])
  assert.deepEqual(updated[0].tags, [
    { id: 't-ai', name: 'Architecture', color: '#722ed1', source: 'ai' },
    { id: 't-manual', name: 'Pinned', source: 'manual' },
  ])
})

test('optimistic Folder delete removes subtree, moves selection to parent, and reverts cleanly on 403 rejection', async (t) => {
  const s = await setupWorkbench(t)
  const beforeCards = plain(s.cards.value)
  const beforeTree = plain(s.vm.folderTree)

  const pending = s.vm.handleFolderDelete({ path: 'eng/specs', name: 'specs', totalCount: 2 })
  await flush()

  // Immediately reflected before server settles
  assert.equal(s.vm.selectedFolderPath, 'eng')
  assert.equal(s.cards.value.length, 0)
  assert.equal(s.total.value, 0)
  assert.equal(s.vm.folderTree.total_document_count, 2)
  assert.equal(s.vm.folderTree.folders[0].total_count, 1)
  assert.equal(s.vm.folderTree.folders[0].children.length, 0)
  assert.equal(s.deleteKnowledgeFolder.mock.callCount(), 1)

  // Server rejects (e.g. Contributor 403) -> exact rollback + error toast
  s.deleteFolderDeferred().reject(new Error('Permission denied'))
  await pending
  await flush()

  assert.equal(s.vm.selectedFolderPath, 'eng/specs')
  assert.deepEqual(plain(s.cards.value), beforeCards)
  assert.equal(s.total.value, 2)
  assert.deepEqual(plain(s.vm.folderTree), beforeTree)
  assert.deepEqual(s.toasts.at(-1), { kind: 'error', message: 'Permission denied' })
})

test('optimistic Folder delete commits cleanly and waits until folder disappears from server tree', async (t) => {
  const s = await setupWorkbench(t)

  const pending = s.vm.handleFolderDelete({ path: 'eng/specs', name: 'specs', totalCount: 2 })
  await flush()
  assert.equal(s.vm.selectedFolderPath, 'eng')

  s.setServerTree({
    root_document_count: 1,
    total_document_count: 2,
    folders: [
      {
        path: 'eng',
        name: 'eng',
        document_count: 1,
        total_count: 1,
        children: [],
      },
    ],
  })
  s.deleteFolderDeferred().resolve({ success: true, data: { deleted_count: 2, folder_path: 'eng/specs', task_ids: ['t1'] } })
  await pending
  await flush()

  assert.equal(s.vm.selectedFolderPath, 'eng')
  assert.deepEqual(s.toasts.at(-1), { kind: 'success', message: 'knowledgeBase.folderTree.deleteSuccess' })
})
