import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import * as kbPermission from '../../utils/kbPermission.ts'
import * as stall from '../../utils/knowledgeProcessingStall.ts'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

async function mountSpace(
  t: TestContext,
  options: {
    myRole: kbPermission.SpaceRole
    spaceType?: kbPermission.SpaceType
    userId?: string
    tenantRole?: string
  },
) {
  const f = fixture(t)
  const route = vue.reactive({ params: { kbId: 'space-1' }, query: {} })
  const userId = options.userId ?? 'user-current'
  const seededDocs = [
    { id: 'doc-own', creator_id: userId, parse_status: 'completed', type: 'file' },
    { id: 'doc-peer', creator_id: 'user-colleague', parse_status: 'completed', type: 'file' },
  ]
  const hook = {
    cardList: vue.ref([...seededDocs]),
    total: vue.ref(seededDocs.length),
    moreIndex: vue.ref(-1),
    details: vue.reactive({ id: 'doc-peer', creator_id: 'user-colleague' }),
    getKnowled: t.mock.fn(async () => {
      hook.cardList.value = [...seededDocs]
      hook.total.value = seededDocs.length
    }),
    getCardDetails: t.mock.fn(),
    getfDetails() {},
    onVisibleChange() {},
  }
  const tenantRole = options.tenantRole ?? 'viewer'
  const rank: Record<string, number> = { viewer: 10, contributor: 20, admin: 30, owner: 40 }
  const page = f.component(new URL('./KnowledgeBase.vue', import.meta.url), {
    'vue-router': { useRoute: () => route, useRouter: () => ({ replace() {} }) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {}, info() {}, warning() {} } },
    '@/hooks/useKnowledgeBase': () => hook,
    '@/stores/ui': { useUIStore: () => ({ clearSelectedTagIds() {}, openKBSettings() {} }) },
    '@/stores/organization': {
      useOrganizationStore: () => ({ sharedKnowledgeBases: [], getKBPermission: () => '' }),
    },
    '@/stores/auth': {
      useAuthStore: () => ({
        user: { id: userId },
        hasRole: (min: string) => (rank[tenantRole] ?? 0) >= (rank[min] ?? 99),
      }),
    },
    '@/stores/chatResources': {
      useChatResourcesStore: () => ({
        fetchKnowledgeBaseById: async () => ({
          id: 'space-1',
          type: 'document',
          space_type: options.spaceType ?? 'department_project',
          my_role: options.myRole,
        }),
        rawKnowledgeBases: [],
        async ensureKnowledgeBases() {},
      }),
    },
    '@/stores/editorResources': {
      useEditorResourcesStore: () => ({ parserEngines: [], async ensureParserEngines() {} }),
    },
    '@/stores/uploadConfirm': { useUploadConfirmStore: () => ({}) },
    '@/stores/uploadTasks': { useUploadTasksStore: () => ({}) },
    '@/hooks/useMarqueeSelect': { useMarqueeSelect: () => ({}) },
    '@/composables/useAssistantPageContext': { useAssistantPageContext() {} },
    '@/utils/kbPermission': kbPermission,
    '@/utils/knowledgeDeletion': { waitForKnowledgeDeletion: async () => 'completed' },
    '@/utils/knowledgeTrace': {},
    '@/utils/knowledgeProcessingStall': stall,
    '@/api/wiki': {},
    '@/api/regulation': {},
    '@/api/basis': {},
    '@/api/knowledge-base': {},
    '@/api/knowledge-base/index': {
      listKnowledgeFolders: async () => ({ data: { folders: [] } }),
      listKnowledgeTags: async () => ({ data: { data: [], total: 0 } }),
      batchReparseKnowledge: async () => ({ success: true }),
      batchQueryKnowledge: async () => ({ success: true, data: [] }),
    },
  })
  await flush()
  await flush()
  return { ...f, ...page, hook }
}

test('Viewer in a Space can download Documents but cannot upload, edit, or manage', async (t) => {
  const f = await mountSpace(t, { myRole: 'viewer', tenantRole: 'viewer' })
  assert.equal(f.vm.canDownloadKnowledge, true)
  assert.equal(f.vm.canUpload, false)
  assert.equal(f.vm.canEdit, false)
  assert.equal(f.vm.canDeleteFolder, false)
  assert.equal(f.vm.canManage, false)
  assert.equal(f.vm.canMutateDocument({ id: 'doc-own', creator_id: 'user-current' }), false)
  assert.equal(f.vm.canMutateDocument({ id: 'doc-peer', creator_id: 'user-colleague' }), false)
})

test('Contributor can upload and download, and can mutate only their own Documents', async (t) => {
  const f = await mountSpace(t, { myRole: 'contributor', spaceType: 'public_plaza', tenantRole: 'viewer' })
  assert.equal(f.vm.canDownloadKnowledge, true)
  assert.equal(f.vm.canUpload, true)
  assert.equal(f.vm.canEdit, false)
  assert.equal(f.vm.canDeleteFolder, true)
  assert.equal(f.vm.canManage, false)
  assert.equal(f.vm.canMutateDocument({ id: 'doc-own', creator_id: 'user-current' }), true)
  assert.equal(f.vm.canMutateDocument({ id: 'doc-peer', creator_id: 'user-colleague' }), false)

  f.vm.selectedIds = new Set(['doc-own'])
  assert.equal(f.vm.canMutateSelectedBatch, true)

  f.vm.selectedIds = new Set(['doc-own', 'doc-peer'])
  assert.equal(f.vm.canMutateSelectedBatch, false)
})

test('Editor can upload, download, and mutate any Document, but cannot manage Space settings', async (t) => {
  const f = await mountSpace(t, { myRole: 'editor', tenantRole: 'viewer' })
  assert.equal(f.vm.canDownloadKnowledge, true)
  assert.equal(f.vm.canUpload, true)
  assert.equal(f.vm.canEdit, true)
  assert.equal(f.vm.canDeleteFolder, true)
  assert.equal(f.vm.canManage, false)
  assert.equal(f.vm.canMutateDocument({ id: 'doc-peer', creator_id: 'user-colleague' }), true)
})

test('Space Admin has full upload, edit, download, and Space management access', async (t) => {
  const f = await mountSpace(t, { myRole: 'space_admin', tenantRole: 'viewer' })
  assert.equal(f.vm.canDownloadKnowledge, true)
  assert.equal(f.vm.canUpload, true)
  assert.equal(f.vm.canEdit, true)
  assert.equal(f.vm.canDeleteFolder, true)
  assert.equal(f.vm.canManage, true)
  assert.equal(f.vm.canMutateDocument({ id: 'doc-peer', creator_id: 'user-colleague' }), true)
})
