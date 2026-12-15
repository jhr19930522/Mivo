import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import zhCN from '../../i18n/locales/zh-CN'
import * as kbPermission from '../../utils/kbPermission.ts'
import * as stall from '../../utils/knowledgeProcessingStall.ts'
import { buildListKnowledgeFilesQuery } from '../../api/knowledge-base/knowledgeFileListQuery.ts'
import {
  allHostElements,
  fixture,
  flush,
  hostClassesOf,
  hostTextOf,
  loadSfcView,
  mountSfcView,
} from '../../test-utils/vueFixture.ts'

const badgeUrl = new URL('./components/EffectivenessBadge.vue', import.meta.url)
const cardViewUrl = new URL('./components/DocumentCardView.vue', import.meta.url)
const listViewUrl = new URL('./components/DocumentListView.vue', import.meta.url)
const advancedSettingsUrl = new URL('./settings/KBAdvancedSettings.vue', import.meta.url)

test('EffectivenessBadge renders distinct status classes and canonical labels for all 4 Effectiveness Status values', () => {
  const expected: Array<[string, string]> = [
    ['effective', '现行有效'],
    ['partially_amended', '部分修订'],
    ['repealed', '已废止'],
    ['not_yet_effective', '尚未生效'],
  ]
  for (const [status, label] of expected) {
    const view = mountSfcView(badgeUrl, {
      cache: false,
      locale: 'zh-CN',
      messages: { 'zh-CN': zhCN },
      props: { status },
    })
    try {
      const badge = allHostElements(view.root).find(
        (el) => el.props['data-effectiveness-status'] === status,
      )
      assert.ok(badge, `badge should render for ${status}`)
      assert.ok(hostClassesOf(badge!).includes(`effectiveness-badge--${status}`))
      assert.match(hostTextOf(badge!), new RegExp(label))
    } finally {
      view.unmount()
    }
  }
})

test('DocumentCardView and DocumentListView display EffectivenessBadge and doc_number when set', () => {
  const badgeComponent = loadSfcView(badgeUrl, { cache: false })
  const items = [
    {
      id: 'reg-1',
      file_name: '流动性风险管理办法',
      parse_status: 'completed',
      file_type: 'pdf',
      doc_number: '银保监令〔2024〕3号',
      effectiveness_status: 'effective',
    },
    {
      id: 'plain-1',
      file_name: '普通说明文档',
      parse_status: 'completed',
      file_type: 'pdf',
    },
  ]

  const baseProps = {
    items,
    kbId: 'space-reg',
    selectedIds: new Set<string>(),
    canEdit: false,
    canDownload: false,
    canMutateKnowledge: false,
    moveMenuMode: 'normal',
    moveTargetKbs: [],
    moveTargetsLoading: false,
    moveSelectedTargetName: '',
    moveMode: 'reuse_vectors',
    moveSubmitting: false,
  }

  const cardView = mountSfcView(cardViewUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: { 'zh-CN': zhCN },
    dependencies: { './EffectivenessBadge.vue': badgeComponent },
    props: { ...baseProps, batchMode: false, traceAvailableById: {} },
  })
  try {
    const badges = allHostElements(cardView.root).filter((el) => el.props['data-effectiveness-status'])
    assert.equal(badges.length, 1)
    assert.equal(badges[0].props['data-effectiveness-status'], 'effective')
    assert.match(hostTextOf(cardView.root), /银保监令〔2024〕3号/)
  } finally {
    cardView.unmount()
  }

  const listView = mountSfcView(listViewUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: { 'zh-CN': zhCN },
    dependencies: { './EffectivenessBadge.vue': badgeComponent },
    props: { ...baseProps, traceVisibleIds: {} },
  })
  try {
    const badges = allHostElements(listView.root).filter((el) => el.props['data-effectiveness-status'])
    assert.equal(badges.length, 1)
    assert.equal(badges[0].props['data-effectiveness-status'], 'effective')
    assert.match(hostTextOf(listView.root), /银保监令〔2024〕3号/)
  } finally {
    listView.unmount()
  }
})

test('KBAdvancedSettings gates Space Regulation Mode toggle to Space Admin only', async (t) => {
  await t.test('Space Admin toggles regulation_config.enabled', async (st) => {
    const f = fixture(st)
    const adminEmits: Array<{ enabled: boolean }> = []
    const adminView = f.component(
      advancedSettingsUrl,
      {
        '@/config/mivoMode': { isWorkbenchOnlyMode: () => true },
      },
      {
        regulationConfig: { enabled: false },
        canManage: true,
        'onUpdate:regulationConfig': (val: { enabled: boolean }) => adminEmits.push(val),
      },
    )
    await flush()
    adminView.vm.handleRegulationToggle(true)
    assert.equal(adminEmits.length, 1)
    assert.equal(adminEmits[0].enabled, true)
  })

  await t.test('non-Space-Admin cannot toggle regulation_config', async (st) => {
    const f = fixture(st)
    const viewerEmits: Array<{ enabled: boolean }> = []
    const nonAdminView = f.component(
      advancedSettingsUrl,
      {
        '@/config/mivoMode': { isWorkbenchOnlyMode: () => true },
      },
      {
        regulationConfig: { enabled: false },
        canManage: false,
        'onUpdate:regulationConfig': (val: { enabled: boolean }) => viewerEmits.push(val),
      },
    )
    await flush()
    nonAdminView.vm.handleRegulationToggle(true)
    assert.deepEqual(viewerEmits, [], 'non-Space-Admin toggle attempts must be ignored')
  })
})

async function mountRegulationWorkbench(
  t: TestContext,
  options: {
    myRole: kbPermission.SpaceRole
    regulationEnabled: boolean
    listSupersedeImpl?: (kbId: string, state?: string) => Promise<any>
  },
) {
  const f = fixture(t)
  const route = vue.reactive({ params: { kbId: 'space-reg-1' }, query: {} })
  const seededDocs = [
    {
      id: 'doc-eff',
      creator_id: 'user-current',
      file_name: '有效制度',
      parse_status: 'completed',
      effectiveness_status: 'effective',
      business_lines: ['零售金融'],
    },
    {
      id: 'doc-rep',
      creator_id: 'user-colleague',
      file_name: '废止制度',
      parse_status: 'completed',
      effectiveness_status: 'repealed',
      business_lines: ['风险管理'],
    },
  ]
  const hook = {
    cardList: vue.ref([...seededDocs]),
    total: vue.ref(seededDocs.length),
    moreIndex: vue.ref(-1),
    details: vue.reactive({ id: 'doc-eff', creator_id: 'user-current' }),
    getKnowled: t.mock.fn(async () => {
      hook.cardList.value = [...seededDocs]
      hook.total.value = seededDocs.length
    }),
    getCardDetails: t.mock.fn(),
    getfDetails() {},
    onVisibleChange() {},
  }
  const listSupersedeMock = t.mock.fn(
    options.listSupersedeImpl ??
      (async () => ({
        success: true,
        data: [
          {
            id: 'cand-1',
            knowledge_base_id: 'space-reg-1',
            new_knowledge_id: 'doc-eff',
            old_knowledge_id: 'doc-rep',
            kind: 'new_version',
            state: 'pending',
            created_at: '2026-01-01T00:00:00Z',
          },
        ],
      })),
  )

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
        user: { id: 'user-current' },
        hasRole: () => false,
      }),
    },
    '@/stores/chatResources': {
      useChatResourcesStore: () => ({
        fetchKnowledgeBaseById: async () => ({
          id: 'space-reg-1',
          type: 'document',
          space_type: 'department_project',
          my_role: options.myRole,
          regulation_config: { enabled: options.regulationEnabled },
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
    '@/api/regulation': { listSupersedeCandidates: listSupersedeMock },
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
  return { ...f, ...page, hook, listSupersedeMock }
}

test('KnowledgeBase fetches pending Supersede Candidates in Regulation Mode, filters Documents, and enforces Editor+ resolution RBAC', async (t) => {
  await t.test('Editor fetches candidates, filters documents, and syncs live regulatory metadata', async (st) => {
    const editorView = await mountRegulationWorkbench(st, {
      myRole: 'editor',
      regulationEnabled: true,
    })
    assert.equal(editorView.vm.isRegulationMode, true)
    assert.equal(editorView.vm.pendingSupersedeCount, 1)
    assert.equal(editorView.vm.canResolveSupersede, true)
    assert.equal(editorView.listSupersedeMock.mock.callCount(), 1)
    assert.deepEqual([...editorView.listSupersedeMock.mock.calls[0].arguments], ['space-reg-1', 'pending'])

    editorView.vm.selectedEffectivenessStatus = 'repealed'
    await flush()
    assert.deepEqual(
      editorView.vm.displayedCardList.map((d: any) => d.id),
      ['doc-rep'],
    )

    editorView.vm.selectedEffectivenessStatus = ''
    editorView.vm.selectedBusinessLines = ['零售金融']
    await flush()
    assert.deepEqual(
      editorView.vm.displayedCardList.map((d: any) => d.id),
      ['doc-eff'],
    )

    // Live metadata sync from DocContent updates matching cardList row
    editorView.vm.syncDocumentRegulationMetadata({
      id: 'doc-eff',
      doc_number: '银发〔2026〕1号',
      effectiveness_status: 'partially_amended',
      business_lines: ['零售金融'],
    })
    const updatedRow = editorView.hook.cardList.value.find((d: any) => d.id === 'doc-eff') as any
    assert.equal(updatedRow.doc_number, '银发〔2026〕1号')
    assert.equal(updatedRow.effectiveness_status, 'partially_amended')
  })

  await t.test('Contributor views Supersede Candidates read-only', async (st) => {
    const contributorView = await mountRegulationWorkbench(st, {
      myRole: 'contributor',
      regulationEnabled: true,
    })
    assert.equal(contributorView.vm.canResolveSupersede, false)
    assert.equal(contributorView.vm.pendingSupersedeCount, 1)
  })

  await t.test('Fails silently when Supersede Candidates endpoint returns 404', async (st) => {
    const failSilentView = await mountRegulationWorkbench(st, {
      myRole: 'space_admin',
      regulationEnabled: true,
      listSupersedeImpl: async () => {
        throw new Error('404 Not Found')
      },
    })
    assert.equal(failSilentView.vm.pendingSupersedeCount, 0)
  })

  await t.test('Skips fetching Supersede Candidates when Regulation Mode is disabled', async (st) => {
    const nonRegView = await mountRegulationWorkbench(st, {
      myRole: 'space_admin',
      regulationEnabled: false,
    })
    assert.equal(nonRegView.vm.isRegulationMode, false)
    assert.equal(nonRegView.listSupersedeMock.mock.callCount(), 0)
  })
})

test('buildListKnowledgeFilesQuery forwards optional regulation filter query params only when set', () => {
  const withoutReg = new URLSearchParams(buildListKnowledgeFilesQuery({ page: 1, page_size: 20 }))
  assert.equal(withoutReg.has('effectiveness_status'), false)
  assert.equal(withoutReg.has('business_lines'), false)

  const withReg = new URLSearchParams(
    buildListKnowledgeFilesQuery({
      page: 1,
      page_size: 20,
      effectiveness_status: 'effective',
      business_lines: '零售金融,风险管理',
    }),
  )
  assert.equal(withReg.get('effectiveness_status'), 'effective')
  assert.equal(withReg.get('business_lines'), '零售金融,风险管理')
})

test('KnowledgeBase.vue keeps unscoped plain <style> free of nested Less syntax and wires Regulation Mode safely', () => {
  const kbSource = readFileSync(new URL('./KnowledgeBase.vue', import.meta.url), 'utf8')
  const plainStyleMatch = kbSource.match(/<style>\s*([\s\S]*?)<\/style>/)
  assert.ok(plainStyleMatch, 'expected unscoped plain-CSS <style> block')
  assert.doesNotMatch(plainStyleMatch![1], /&[:.]/, 'nested Less selectors must stay inside <style scoped lang="less">')
  assert.doesNotMatch(
    plainStyleMatch![1],
    /supersede-notice-banner|regulation-filter-bar|kb-regulation-mode-badge/,
    'new Regulation Mode styles must live inside <style scoped lang="less">',
  )

  const docContentSource = readFileSync(new URL('../../components/doc-content.vue', import.meta.url), 'utf8')
  assert.match(docContentSource, /<RegulationMetadataPanel\b/)
  assert.match(docContentSource, /typeof props\.canEditKB === 'boolean'/)
})
