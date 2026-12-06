import assert from 'node:assert/strict'
import test from 'node:test'
import zhCN from '../../../i18n/locales/zh-CN'
import {
  allHostElements,
  flush,
  hostTextOf,
  mountSfcView,
} from '../../../test-utils/vueFixture.ts'
import type { SupersedeCandidate, SupersedeResolveAction } from '../../../api/regulation'

const drawerUrl = new URL('./SupersedeCandidatesDrawer.vue', import.meta.url)

const SAMPLE_CANDIDATES: SupersedeCandidate[] = [
  {
    id: 'cand-new',
    knowledge_base_id: 'space-reg-1',
    new_knowledge_id: 'doc-2025',
    old_knowledge_id: 'doc-2021',
    new_title: '商业银行授信管理办法（2025年修订）',
    old_title: '商业银行授信管理办法（2021年版）',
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
    kind: 'duplicate',
    title_similarity: 1,
    state: 'pending',
    created_at: '2026-01-11T09:00:00Z',
  },
]

function mountDrawer(
  props: Record<string, unknown>,
  options: {
    resolveMock?: (id: string, action: SupersedeResolveAction) => Promise<any>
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

test('SupersedeCandidatesDrawer distinguishes new_version vs duplicate and resolves via API for Editor+', async () => {
  const resolveCalls: Array<{ id: string; action: SupersedeResolveAction }> = []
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
      resolveMock: async (id, action) => {
        resolveCalls.push({ id, action })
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
    assert.match(newVerText, /93%/)
    assert.match(newVerText, /76%/)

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

    // Click Document link to open Document
    const openNewLink = allHostElements(newVerCard).find(
      (el) => el.props['data-open-doc'] === 'doc-2025',
    )!
    openNewLink.props.onClick()
    assert.deepEqual(openedDocs, ['doc-2025'])

    // Resolve new_version with mark_repealed
    const repealBtn = allHostElements(newVerCard).find(
      (el) => el.props['data-resolve-action'] === 'mark_repealed',
    )!
    await repealBtn.props.onClick()
    await flush()

    assert.deepEqual(resolveCalls, [{ id: 'cand-new', action: 'mark_repealed' }])
    assert.equal(resolvedEvents.length, 1)
    assert.equal(resolvedEvents[0].action, 'mark_repealed')
    assert.equal(toasts.success.length, 1)
  } finally {
    view.unmount()
  }
})

test('SupersedeCandidatesDrawer hides mutation buttons and shows read-only notice for Viewer and Contributor', () => {
  const view = mountDrawer({ canResolve: false })
  try {
    const elements = allHostElements(view.root)
    const readOnlyNotice = elements.find(
      (el) => el.props['data-testid'] === 'supersede-readonly-notice',
    )
    assert.ok(readOnlyNotice, 'read-only notice should display when canResolve is false')

    const actionButtons = elements.filter((el) => el.props['data-resolve-action'])
    assert.equal(actionButtons.length, 0, 'non-Editor roles must not see resolve buttons')
  } finally {
    view.unmount()
  }
})
