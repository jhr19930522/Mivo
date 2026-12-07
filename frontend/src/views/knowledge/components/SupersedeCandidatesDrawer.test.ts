import assert from 'node:assert/strict'
import test from 'node:test'
import zhCN from '../../../i18n/locales/zh-CN'
import {
  allHostElements,
  flush,
  hostTextOf,
  mountSfcView,
} from '../../../test-utils/vueFixture.ts'
import type {
  ResolveSupersedeOptions,
  SupersedeCandidate,
  SupersedeResolveAction,
} from '../../../api/regulation'

const drawerUrl = new URL('./SupersedeCandidatesDrawer.vue', import.meta.url)

const SAMPLE_CANDIDATES: SupersedeCandidate[] = [
  {
    id: 'cand-new',
    knowledge_base_id: 'space-reg-1',
    new_knowledge_id: 'doc-2025',
    old_knowledge_id: 'doc-2021',
    new_title: '商业银行授信管理办法（2025年修订）',
    old_title: '商业银行授信管理办法（2021年版）',
    new_doc_number: '金发〔2025〕12号',
    old_doc_number: '银保监发〔2021〕3号',
    new_effective_date: '2025-05-01',
    old_effective_date: '2021-01-01',
    recommended_new_knowledge_id: 'doc-2025',
    recommendation_reason: 'effective_date',
    kind: 'new_version',
    title_similarity: 0.93,
    clause_overlap: 0.76,
    state: 'pending',
    created_at: '2026-01-10T09:00:00Z',
  },
  {
    id: 'cand-dup',
    knowledge_base_id: 'space-reg-1',
    new_knowledge_id: 'doc-dup-new',
    old_knowledge_id: 'doc-dup-old',
    new_title: '反洗钱内控规范（副本）',
    old_title: '反洗钱内控规范',
    new_effective_date: '2023-08-01',
    old_effective_date: '2023-08-01',
    kind: 'duplicate',
    title_similarity: 1,
    state: 'pending',
    created_at: '2026-01-11T09:00:00Z',
  },
]

function mountDrawer(
  props: Record<string, unknown>,
  options: {
    resolveMock?: (
      id: string,
      action: SupersedeResolveAction,
      opts?: ResolveSupersedeOptions,
    ) => Promise<any>
    toasts?: { success: string[]; error: string[] }
  } = {},
) {
  const toasts = options.toasts ?? { success: [], error: [] }
  return mountSfcView(drawerUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: { 'zh-CN': zhCN },
    stubComponents: ['t-drawer'],
    dependencies: {
      '@/api/regulation': {
        resolveSupersedeCandidate:
          options.resolveMock ?? (async () => ({ success: true, data: {} })),
      },
      'tdesign-vue-next': {
        MessagePlugin: {
          success: (msg: string) => toasts.success.push(msg),
          error: (msg: string) => toasts.error.push(msg),
        },
      },
    },
    props: {
      visible: true,
      candidates: SAMPLE_CANDIDATES,
      loading: false,
      canResolve: true,
      ...props,
    },
  })
}

test('SupersedeCandidatesDrawer distinguishes new_version vs duplicate, shows effective dates, and resolves via API for Editor+', async () => {
  const resolveCalls: Array<{
    id: string
    action: SupersedeResolveAction
    opts?: ResolveSupersedeOptions
  }> = []
  const resolvedEvents: any[] = []
  const openedDocs: string[] = []
  const toasts = { success: [] as string[], error: [] as string[] }

  const view = mountDrawer(
    {
      canResolve: true,
      onResolved: (payload: any) => resolvedEvents.push(payload),
      onOpenDocument: (id: string) => openedDocs.push(id),
    },
    {
      toasts,
      resolveMock: async (id, action, opts) => {
        resolveCalls.push({ id, action, opts })
        return { success: true, data: { id, state: 'marked_repealed' } }
      },
    },
  )

  try {
    const cards = allHostElements(view.root).filter((el) => el.props['data-candidate-id'])
    assert.equal(cards.length, 2)

    const newVerCard = cards.find((el) => el.props['data-candidate-id'] === 'cand-new')!
    assert.equal(newVerCard.props['data-candidate-kind'], 'new_version')
    const newVerText = hostTextOf(newVerCard)
    assert.match(newVerText, /疑似新版本替代/)
    assert.match(newVerText, /商业银行授信管理办法（2025年修订）/)
    assert.match(newVerText, /商业银行授信管理办法（2021年版）/)
    assert.match(newVerText, /2025-05-01/)
    assert.match(newVerText, /2021-01-01/)
    assert.match(newVerText, /金发〔2025〕12号/)
    assert.match(newVerText, /推荐（生效较晚）/)
    assert.match(newVerText, /93%/)
    assert.match(newVerText, /76%/)

    const recBadge = allHostElements(newVerCard).find((el) => el.props['data-recommended-doc'])!
    assert.equal(recBadge.props['data-recommended-doc'], 'doc-2025')

    const newVerActions = allHostElements(newVerCard)
      .map((el) => el.props['data-resolve-action'])
      .filter(Boolean)
    assert.deepEqual(newVerActions, ['mark_repealed', 'mark_partial', 'dismiss'])

    const dupCard = cards.find((el) => el.props['data-candidate-id'] === 'cand-dup')!
    assert.equal(dupCard.props['data-candidate-kind'], 'duplicate')
    assert.match(hostTextOf(dupCard), /完全重复提示/)
    const dupActions = allHostElements(dupCard)
      .map((el) => el.props['data-resolve-action'])
      .filter(Boolean)
    assert.deepEqual(dupActions, ['dismiss'], 'duplicate notice must only offer dismiss, never mark_repealed/mark_partial')
    const dupSwapBtn = allHostElements(dupCard).find((el) => el.props['data-action'] === 'swap')
    assert.equal(dupSwapBtn, undefined, 'duplicate notice must not render swap button')

    // Click Document link to open Document
    const openNewLink = allHostElements(newVerCard).find(
      (el) => el.props['data-open-doc'] === 'doc-2025',
    )!
    openNewLink.props.onClick()
    assert.deepEqual(openedDocs, ['doc-2025'])

    // Resolve new_version with mark_repealed passes explicit oldKnowledgeId
    const repealBtn = allHostElements(newVerCard).find(
      (el) => el.props['data-resolve-action'] === 'mark_repealed',
    )!
    await repealBtn.props.onClick()
    await flush()

    assert.deepEqual(JSON.parse(JSON.stringify(resolveCalls)), [
      { id: 'cand-new', action: 'mark_repealed', opts: { oldKnowledgeId: 'doc-2021' } },
    ])
    assert.equal(resolvedEvents.length, 1)
    assert.equal(resolvedEvents[0].action, 'mark_repealed')
    assert.equal(toasts.success.length, 1)
  } finally {
    view.unmount()
  }
})

test('SupersedeCandidatesDrawer auto-orders reversed candidate by later effective date and supports manual swap toggle', async () => {
  const resolveCalls: Array<{
    id: string
    action: SupersedeResolveAction
    opts?: ResolveSupersedeOptions
  }> = []
  const reversedCandidate: SupersedeCandidate = {
    id: 'cand-reversed',
    knowledge_base_id: 'space-reg-1',
    new_knowledge_id: 'doc-2015',
    old_knowledge_id: 'doc-2019',
    new_title: '外资银行管理条例实施细则（2015修订）',
    old_title: '外资银行管理条例实施细则（2019修订）',
    new_effective_date: '2015-09-01',
    old_effective_date: '2019-12-18',
    recommended_new_knowledge_id: 'doc-2019',
    recommendation_reason: 'effective_date',
    kind: 'new_version',
    title_similarity: 1,
    state: 'pending',
    created_at: '2026-01-12T09:00:00Z',
  }

  const view = mountDrawer(
    {
      canResolve: true,
      candidates: [reversedCandidate],
    },
    {
      resolveMock: async (id, action, opts) => {
        resolveCalls.push({ id, action, opts })
        return { success: true, data: { id, state: 'marked_partial', old_knowledge_id: opts?.oldKnowledgeId } }
      },
    },
  )

  try {
    const getCard = () =>
      allHostElements(view.root).find((el) => el.props['data-candidate-id'] === 'cand-reversed')!

    // Initially auto-swapped: later date doc-2019 sits in the "new" slot with auto-reorder info hint.
    assert.equal(getCard().props['data-swapped'], 'true')
    const newSlotBefore = allHostElements(getCard()).find((el) => el.props['data-doc-slot'] === 'new')!
    const oldSlotBefore = allHostElements(getCard()).find((el) => el.props['data-doc-slot'] === 'old')!
    assert.equal(newSlotBefore.props['data-doc-id'], 'doc-2019')
    assert.equal(oldSlotBefore.props['data-doc-id'], 'doc-2015')
    assert.ok(
      allHostElements(getCard()).find((el) => el.props['data-testid'] === 'supersede-auto-reordered-hint'),
    )

    // Click swap button -> puts doc-2015 in "new" slot, keeps recommended badge on doc-2019, shows warning.
    const swapBtn = allHostElements(getCard()).find((el) => el.props['data-action'] === 'swap')!
    swapBtn.props.onClick()
    await flush()

    assert.equal(getCard().props['data-swapped'], 'false')
    const newSlotAfter = allHostElements(getCard()).find((el) => el.props['data-doc-slot'] === 'new')!
    const oldSlotAfter = allHostElements(getCard()).find((el) => el.props['data-doc-slot'] === 'old')!
    assert.equal(newSlotAfter.props['data-doc-id'], 'doc-2015')
    assert.equal(oldSlotAfter.props['data-doc-id'], 'doc-2019')
    const recBadge = allHostElements(oldSlotAfter).find((el) => el.props['data-recommended-doc'])!
    assert.equal(recBadge.props['data-recommended-doc'], 'doc-2019')
    assert.ok(
      allHostElements(getCard()).find((el) => el.props['data-testid'] === 'supersede-swap-warning'),
    )

    // Resolving after manual swap passes the currently shown old doc (doc-2019).
    const partialBtn = allHostElements(getCard()).find(
      (el) => el.props['data-resolve-action'] === 'mark_partial',
    )!
    await partialBtn.props.onClick()
    await flush()

    assert.deepEqual(JSON.parse(JSON.stringify(resolveCalls)), [
      { id: 'cand-reversed', action: 'mark_partial', opts: { oldKnowledgeId: 'doc-2019' } },
    ])
  } finally {
    view.unmount()
  }
})

test('SupersedeCandidatesDrawer hides mutation and swap buttons for Viewer and Contributor', () => {
  const view = mountDrawer({ canResolve: false })
  try {
    const elements = allHostElements(view.root)
    const readOnlyNotice = elements.find(
      (el) => el.props['data-testid'] === 'supersede-readonly-notice',
    )
    assert.ok(readOnlyNotice, 'read-only notice should display when canResolve is false')

    const actionButtons = elements.filter((el) => el.props['data-resolve-action'])
    assert.equal(actionButtons.length, 0, 'non-Editor roles must not see resolve buttons')

    const swapButtons = elements.filter((el) => el.props['data-action'] === 'swap')
    assert.equal(swapButtons.length, 0, 'non-Editor roles must not see swap buttons')
  } finally {
    view.unmount()
  }
})
