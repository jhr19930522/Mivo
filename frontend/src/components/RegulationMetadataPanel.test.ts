import assert from 'node:assert/strict'
import test from 'node:test'
import zhCN from '../i18n/locales/zh-CN'
import {
  allHostElements,
  flush,
  hostTextOf,
  loadSfcView,
  mountSfcView,
} from '../test-utils/vueFixture.ts'
import type { RegulationMetadataPatch } from '../api/regulation'

const panelUrl = new URL('./RegulationMetadataPanel.vue', import.meta.url)
const badgeUrl = new URL('../views/knowledge/components/EffectivenessBadge.vue', import.meta.url)

function mountPanel(
  props: Record<string, unknown>,
  options: {
    updateMock?: (id: string, patch: RegulationMetadataPatch) => Promise<any>
    toasts?: { success: string[]; error: string[] }
  } = {},
) {
  const toasts = options.toasts ?? { success: [], error: [] }
  const badgeComponent = loadSfcView(badgeUrl, { cache: false })
  return mountSfcView(panelUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: { 'zh-CN': zhCN },
    dependencies: {
      '@/views/knowledge/components/EffectivenessBadge.vue': badgeComponent,
      '@/api/regulation': {
        updateKnowledgeRegulationMetadata:
          options.updateMock ?? (async () => ({ success: true, data: {} })),
      },
      'tdesign-vue-next': {
        MessagePlugin: {
          success: (msg: string) => toasts.success.push(msg),
          error: (msg: string) => toasts.error.push(msg),
        },
      },
    },
    props,
  })
}

test('RegulationMetadataPanel renders read-only metadata, AI/Manual provenance, and Effectiveness Source for Viewers', () => {
  const view = mountPanel({
    knowledgeId: 'doc-1',
    canEdit: false,
    metadata: {
      doc_number: '银发〔2024〕12号',
      issuing_authority: '中国人民银行',
      effective_date: '2024-07-01T00:00:00Z',
      effectiveness_status: 'effective',
      effectiveness_source: 'date_rule',
      business_lines: ['零售金融', '风控合规'],
      regulation_meta_source: {
        doc_number: 'ai',
        issuing_authority: 'manual',
        effective_date: 'ai',
        business_lines: 'ai',
      },
    },
  })

  try {
    const elements = allHostElements(view.root)
    assert.equal(
      elements.find((el) => el.props['data-reg-action'] === 'start-edit'),
      undefined,
      'read-only users must not see the Edit action',
    )

    const fullText = hostTextOf(view.root)
    assert.match(fullText, /银发〔2024〕12号/)
    assert.match(fullText, /中国人民银行/)
    assert.match(fullText, /2024-07-01/)
    assert.match(fullText, /现行有效/)
    assert.match(fullText, /日期规则/)
    assert.match(fullText, /零售金融/)
    assert.match(fullText, /风控合规/)

    const docProv = elements.find((el) => el.props['data-field-provenance'] === 'doc_number:ai')
    const authProv = elements.find((el) => el.props['data-field-provenance'] === 'issuing_authority:manual')
    const effSource = elements.find((el) => el.props['data-effectiveness-source'] === 'date_rule')
    assert.ok(docProv, 'AI provenance badge should render on doc_number')
    assert.match(hostTextOf(docProv!), /AI 填写/)
    assert.ok(authProv, 'Manual provenance badge should render on issuing_authority')
    assert.match(hostTextOf(authProv!), /人工修改/)
    assert.ok(effSource, 'effectiveness_source badge should render')
  } finally {
    view.unmount()
  }
})

test('RegulationMetadataPanel inline editor clears effective_date as null, updates status & business lines, and saves via PATCH API', async () => {
  const calls: Array<{ id: string; patch: RegulationMetadataPatch }> = []
  const updates: any[] = []
  const toasts = { success: [] as string[], error: [] as string[] }

  const view = mountPanel(
    {
      knowledgeId: 'doc-42',
      canEdit: true,
      metadata: {
        doc_number: '银发〔2023〕8号',
        issuing_authority: '中国人民银行',
        effective_date: '2023-09-01',
        effectiveness_status: 'effective',
        effectiveness_source: 'default',
        business_lines: ['零售金融'],
        regulation_meta_source: { doc_number: 'ai' },
      },
      onUpdated: (payload: any) => updates.push(payload),
    },
    {
      toasts,
      updateMock: async (id, patch) => {
        calls.push({ id, patch })
        return {
          success: true,
          data: {
            doc_number: patch.doc_number ?? '银发〔2023〕8号',
            effective_date: patch.effective_date,
            effectiveness_status: patch.effectiveness_status ?? 'effective',
            effectiveness_source: 'manual',
            business_lines: patch.business_lines ?? ['零售金融'],
            regulation_meta_source: {
              doc_number: 'manual',
              effective_date: 'manual',
              effectiveness_status: 'manual',
              business_lines: 'manual',
            },
          },
        }
      },
    },
  )

  try {
    const startBtn = allHostElements(view.root).find(
      (el) => el.props['data-reg-action'] === 'start-edit',
    )
    assert.ok(startBtn, 'editable users should see the Edit button')
    startBtn!.props.onClick()
    await flush()

    const docInput = allHostElements(view.root).find((el) => el.props['data-reg-field'] === 'doc_number')!
    docInput.props.onInput({ target: { value: '银发〔2024〕99号' } })

    const clearDateBtn = allHostElements(view.root).find(
      (el) => el.props['data-reg-action'] === 'clear-effective-date',
    )!
    clearDateBtn.props.onClick()

    const statusSelect = allHostElements(view.root).find(
      (el) => el.props['data-reg-field'] === 'effectiveness_status',
    )!
    statusSelect.props.onChange({ target: { value: 'partially_amended' } })

    const lineInput = allHostElements(view.root).find(
      (el) => el.props['data-reg-field'] === 'business_line_input',
    )!
    lineInput.props.onInput({ target: { value: '授信审批, 风险管理' } })
    const addChipBtn = allHostElements(view.root).find(
      (el) => el.props['data-reg-action'] === 'add-business-line',
    )!
    addChipBtn.props.onClick()
    await flush()

    const removeOldLineBtn = allHostElements(view.root).find(
      (el) => el.props['data-reg-remove-line'] === '零售金融',
    )!
    removeOldLineBtn.props.onClick()
    await flush()

    const saveBtn = allHostElements(view.root).find((el) => el.props['data-reg-action'] === 'save')!
    assert.equal(saveBtn.props.disabled, false)
    await saveBtn.props.onClick()
    await flush()

    assert.equal(calls.length, 1)
    assert.equal(calls[0].id, 'doc-42')
    assert.deepEqual(calls[0].patch, {
      doc_number: '银发〔2024〕99号',
      effective_date: null,
      effectiveness_status: 'partially_amended',
      business_lines: ['授信审批', '风险管理'],
    })
    assert.equal(updates.length, 1)
    assert.equal(updates[0].effective_date, null)
    assert.equal(updates[0].effectiveness_status, 'partially_amended')
    assert.deepEqual(updates[0].business_lines, ['授信审批', '风险管理'])
    assert.equal(toasts.success.length, 1)
  } finally {
    view.unmount()
  }
})
