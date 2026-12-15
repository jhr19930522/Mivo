import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import * as vue from 'vue'
import zhCN from '../../../i18n/locales/zh-CN'
import * as kbPermission from '../../../utils/kbPermission.ts'
import * as stall from '../../../utils/knowledgeProcessingStall.ts'
import {
  allHostElements,
  fixture,
  flush,
  hostClassesOf,
  hostTextOf,
  mountSfcView,
} from '../../../test-utils/vueFixture.ts'
import type {
  BasisImportJob,
  BasisSegment,
  ItemMapping,
  ReportingItem,
} from '../../../api/basis'

const matrixUrl = new URL('./BasisMatrix.vue', import.meta.url)
const importWizardUrl = new URL('./ImportWizard.vue', import.meta.url)
const mappingDrawerUrl = new URL('./MappingDrawer.vue', import.meta.url)
const publishDialogUrl = new URL('./PublishDialog.vue', import.meta.url)
const segmentEditorUrl = new URL('./SegmentEditor.vue', import.meta.url)
const basisWorkspaceUrl = new URL('./BasisWorkspace.vue', import.meta.url)
const spaceBasisSettingsUrl = new URL('../settings/SpaceReportingBasisSettings.vue', import.meta.url)
const knowledgeBaseUrl = new URL('../KnowledgeBase.vue', import.meta.url)
const reportingBasisResultUrl = new URL(
  '../../chat/components/tool-results/ReportingBasisResult.vue',
  import.meta.url,
)
const dataAnalysisResultUrl = new URL(
  '../../chat/components/tool-results/DataAnalysisResult.vue',
  import.meta.url,
)

const TEST_MESSAGES = { 'zh-CN': zhCN }

const SAMPLE_ITEMS: ReportingItem[] = [
  {
    id: 'item-1',
    knowledge_base_id: 'kb-std',
    table_id: 'tbl-1',
    code: 'KHBH',
    name: '客户编号',
    data_format: 'C..32',
    definition: '客户唯一标识编码',
    filling_rule: '按核心系统客户号填报',
    code_values: '无',
    is_formula: false,
    seq: 1,
    source_anchor: { knowledge_id: 'doc-east5', sheet: '对公信贷分户账', row: 6 },
    pending_verification: false,
  },
  {
    id: 'item-2',
    knowledge_base_id: 'kb-std',
    table_id: 'tbl-1',
    code: 'DKYE',
    name: '贷款余额',
    data_format: 'N16,2',
    definition: '期末贷款本金余额',
    filling_rule: '保留两位小数',
    is_formula: true,
    formula: 'SUM(BJYE)',
    seq: 2,
    pending_verification: true,
  },
]

const SAMPLE_SEGMENTS: BasisSegment[] = [
  {
    id: 'seg-1',
    seq: 1,
    name: '对公贷款',
    collection_scope: '核心信贷对公贷款台账',
    source_systems: '核心系统',
  },
  {
    id: 'seg-2',
    seq: 2,
    name: '票据贴现',
    collection_scope: '票据系统贴现业务',
    source_systems: '票据系统',
  },
]

const SAMPLE_MAPPINGS: ItemMapping[] = [
  {
    id: 'map-1',
    segment_id: 'seg-1',
    reporting_item_id: 'item-1',
    source_system: '核心系统',
    screen_field: '客户号',
    mapping_method: 'direct',
    source_fields: [{ table: 'ods_loan', field: 'cust_id' }],
    satisfaction: 'full',
  },
  {
    id: 'map-2',
    segment_id: 'seg-2',
    reporting_item_id: 'item-1',
    source_system: '票据系统',
    screen_field: '贴现申请人客户号',
    mapping_method: 'derived',
    source_fields: [],
    satisfaction: 'partial',
    open_question: '转贴现买断是否需要填报原出票人？',
  },
]

test('BasisMatrix mounts virtualized rows, renders satisfaction & open question badges, emits cell/segment clicks, and shows Q-C redacted notice', () => {
  const cellClicks: any[] = []
  const editedSegments: BasisSegment[] = []

  const view = mountSfcView(matrixUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: TEST_MESSAGES,
    props: {
      items: SAMPLE_ITEMS,
      segments: SAMPLE_SEGMENTS,
      mappings: SAMPLE_MAPPINGS,
      standardReadable: false,
      editable: true,
      onSelectCell: (payload: any) => cellClicks.push(payload),
      onEditSegment: (seg: BasisSegment) => editedSegments.push(seg),
    },
  })

  try {
    const elements = allHostElements(view.root)
    assert.ok(
      elements.find((el) => el.props['data-testid'] === 'basis-matrix-redacted'),
      'Q-C redacted notice should render when standardReadable is false',
    )

    const summaryText = hostTextOf(
      elements.find((el) => el.props['data-testid'] === 'basis-matrix-summary')!,
    )
    assert.match(summaryText, /报送项 2/)
    assert.match(summaryText, /口径段 2/)
    assert.match(summaryText, /待确认问题 1/)

    const cells = elements.filter((el) => el.props['data-testid'] === 'basis-matrix-cell')
    assert.equal(cells.length, 4)

    const questionCell = cells.find(
      (el) => el.props['data-item-id'] === 'item-1' && el.props['data-segment-id'] === 'seg-2',
    )!
    assert.equal(questionCell.props['data-has-open-question'], 'true')
    assert.match(hostTextOf(questionCell), /加工派生/)
    assert.match(hostTextOf(questionCell), /票据系统/)

    questionCell.props.onClick()
    assert.equal(cellClicks.length, 1)
    assert.equal(cellClicks[0].item.id, 'item-1')
    assert.equal(cellClicks[0].segment.id, 'seg-2')
    assert.equal(cellClicks[0].mapping.id, 'map-2')

    const editSegBtn = elements.find((el) => el.props['data-edit-segment-id'] === 'seg-1')!
    editSegBtn.props.onClick({ stopPropagation() {} })
    assert.equal(editedSegments.length, 1)
    assert.equal(editedSegments[0].id, 'seg-1')
  } finally {
    view.unmount()
  }
})

test('ImportWizard renders Step 3 preview with de-identification hits, dropped person columns, custom terms re-preview, Q28 diffs, and Apply', async () => {
  const planUpdates: Array<{ kbId: string; jobId: string; body: any }> = []
  const applyCalls: Array<{ kbId: string; jobId: string; body: any }> = []
  const appliedEvents: any[] = []
  const toasts = { success: [] as string[], error: [] as string[] }

  const previewJob: BasisImportJob = {
    id: 'job-1',
    knowledge_base_id: 'kb-bank-1',
    source: 'upload',
    target: 'bank',
    status: 'awaiting_review',
    plan: { system_code: 'east', version_label: 'EAST5.0', sheets: [] },
    preview: {
      summary: {
        table_count: 1,
        item_count: 18,
        segment_count: 3,
        mapping_count: 54,
        correspondence_count: 0,
        unmatched_col_count: 1,
      },
      tables: [
        {
          code: 'DGXDFHZ',
          name: '对公信贷分户账',
          source_sheet: '对公信贷分户账',
          source_row: 6,
          items: [{ seq: 1, code: 'KHBH', name: '客户编号' }],
          segments: [{ seq: 1, name: '对公贷款' }],
        },
      ],
      unmatched_columns: [{ sheet: '对公信贷分户账', col_letter: 'Z', header: '额外备注列' }],
      dropped_columns: [
        { col_index: 12, col_letter: 'M', header: '业务对接人', reason: 'matched header keyword: 对接人' },
      ],
      deidentify_hits: [
        {
          sheet: '对公信贷分户账',
          row: 6,
          col: 'H',
          col_index: 7,
          original: '示例银行核心系统',
          matched_term: '示例银行',
          replacement: '某银行',
          count: 1,
        },
      ],
      standard_diffs: [
        {
          item_code: 'KHBH',
          item_name: '客户编号',
          matched_by: 'code',
          field_diffs: [
            {
              field: 'definition',
              standard_value: '监管标准定义',
              extracted_value: '银行文档中的旧版定义',
            },
          ],
        },
      ],
      matched_profile_name: 'EAST宽表档案',
      custom_terms: ['示例核心'],
    },
  }

  const view = mountSfcView(importWizardUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: TEST_MESSAGES,
    stubComponents: ['t-drawer', 't-select', 't-option', 't-textarea'],
    dependencies: {
      '@/api/basis': {
        createBasisImportUpload: async () => ({ success: true, data: previewJob }),
        createBasisImportFromKnowledge: async () => ({ success: true, data: previewJob }),
        getBasisImportJob: async () => ({ success: true, data: previewJob }),
        updateBasisImportPlan: async (kbId: string, jobId: string, body: any) => {
          planUpdates.push({ kbId, jobId, body })
          return {
            success: true,
            data: {
              ...previewJob,
              preview: { ...previewJob.preview!, custom_terms: body.custom_terms },
            },
          }
        },
        applyBasisImportJob: async (kbId: string, jobId: string, body: any) => {
          applyCalls.push({ kbId, jobId, body })
          return {
            success: true,
            data: {
              target: 'bank',
              tables_count: 1,
              items_count: 18,
              segments_count: 3,
              mappings_count: 54,
            },
          }
        },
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
      kbId: 'kb-bank-1',
      defaultTarget: 'bank',
      initialJob: previewJob,
      onApplied: (res: any) => appliedEvents.push(res),
    },
  })

  try {
    const rootText = hostTextOf(view.root)
    assert.match(rootText, /EAST宽表档案/)
    assert.match(rootText, /对公信贷分户账/)
    assert.match(rootText, /业务对接人/)
    assert.match(rootText, /示例银行/)
    assert.match(rootText, /某银行/)
    assert.match(rootText, /银行文档中的旧版定义/)
    assert.match(rootText, /额外备注列/)

    const elements = allHostElements(view.root)
    assert.ok(elements.find((el) => el.props['data-testid'] === 'import-step-3'))
    assert.ok(elements.find((el) => el.props['data-testid'] === 'import-dropped-columns'))
    assert.ok(elements.find((el) => el.props['data-testid'] === 'import-deidentify-hits'))
    assert.ok(elements.find((el) => el.props['data-testid'] === 'import-standard-diffs'))

    // Add a custom de-identification term and trigger re-preview.
    const termInput = elements.find((el) => el.props['data-testid'] === 'custom-terms-input')!
    termInput.props['onUpdate:modelValue']?.('内部信贷平台, 票据中心')
    await flush()
    const addTermsBtn = allHostElements(view.root).find(
      (el) => el.props['data-testid'] === 'add-custom-terms-btn',
    )!
    addTermsBtn.props.onClick()
    await flush()

    const repreviewBtn = allHostElements(view.root).find(
      (el) => el.props['data-testid'] === 'repreview-btn',
    )!
    await repreviewBtn.props.onClick()
    await flush()

    assert.equal(planUpdates.length, 1)
    assert.equal(planUpdates[0].jobId, 'job-1')
    assert.deepEqual(JSON.parse(JSON.stringify(planUpdates[0].body.custom_terms)), [
      '示例核心',
      '内部信贷平台',
      '票据中心',
    ])

    // Trigger Confirm Apply.
    const applyBtn = allHostElements(view.root).find(
      (el) => el.props['data-testid'] === 'apply-import-btn',
    )!
    await applyBtn.props.onClick()
    await flush()

    assert.equal(applyCalls.length, 1)
    assert.equal(appliedEvents.length, 1)
    assert.equal(appliedEvents[0].segments_count, 3)
  } finally {
    view.unmount()
  }
})

test('MappingDrawer emits source anchor jump when standardReadable and displays Q-C notice when redacted', () => {
  const jumpedAnchors: any[] = []
  const view = mountSfcView(mappingDrawerUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: TEST_MESSAGES,
    stubComponents: ['t-drawer', 't-select', 't-option', 't-textarea'],
    props: {
      visible: true,
      item: SAMPLE_ITEMS[0],
      segment: SAMPLE_SEGMENTS[0],
      mapping: SAMPLE_MAPPINGS[0],
      standardReadable: true,
      editable: false,
      onJumpAnchor: (anchor: any) => jumpedAnchors.push(anchor),
    },
  })

  try {
    const anchorBtn = allHostElements(view.root).find(
      (el) => el.props['data-testid'] === 'mapping-source-anchor',
    )!
    assert.ok(anchorBtn)
    assert.match(hostTextOf(anchorBtn), /对公信贷分户账 第 6 行/)
    anchorBtn.props.onClick()
    assert.equal(jumpedAnchors.length, 1)
    assert.equal(jumpedAnchors[0].knowledge_id, 'doc-east5')
  } finally {
    view.unmount()
  }

  const redactedView = mountSfcView(mappingDrawerUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: TEST_MESSAGES,
    stubComponents: ['t-drawer', 't-select', 't-option', 't-textarea'],
    props: {
      visible: true,
      item: SAMPLE_ITEMS[0],
      segment: SAMPLE_SEGMENTS[0],
      mapping: SAMPLE_MAPPINGS[0],
      standardReadable: false,
      editable: false,
    },
  })

  try {
    assert.ok(
      allHostElements(redactedView.root).find(
        (el) => el.props['data-testid'] === 'mapping-drawer-redacted-notice',
      ),
    )
    assert.equal(
      allHostElements(redactedView.root).find(
        (el) => el.props['data-testid'] === 'mapping-source-anchor',
      ),
      undefined,
    )
  } finally {
    redactedView.unmount()
  }
})

test('PublishDialog validates required change_note before emitting confirm', async () => {
  const confirmed: any[] = []
  const view = mountSfcView(publishDialogUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: TEST_MESSAGES,
    stubComponents: ['t-dialog', 't-textarea'],
    props: {
      visible: true,
      tableName: '对公信贷分户账',
      draftVersionNo: 2,
      onConfirm: (payload: any) => confirmed.push(payload),
    },
  })

  try {
    const confirmBtn = allHostElements(view.root).find(
      (el) => el.props['data-testid'] === 'publish-confirm-btn',
    )!
    confirmBtn.props.onClick()
    await flush()
    assert.equal(confirmed.length, 0, 'empty change_note must block submit')
    assert.match(hostTextOf(view.root), /请填写修订说明/)
  } finally {
    view.unmount()
  }
})

test('ReportingBasisResult renders need_bank_choice prompt and full mappings with correspondences', () => {
  const choiceView = mountSfcView(reportingBasisResultUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: TEST_MESSAGES,
    props: {
      data: {
        display_type: 'reporting_basis',
        need_bank_choice: true,
        bank_choices: [{ alias: '某银行A' }, { alias: '某银行B' }],
      },
    },
  })
  try {
    const text = hostTextOf(choiceView.root)
    assert.match(text, /检测到多家银行口径空间/)
    assert.match(text, /某银行A/)
    assert.match(text, /某银行B/)
  } finally {
    choiceView.unmount()
  }

  const fullView = mountSfcView(reportingBasisResultUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: TEST_MESSAGES,
    props: {
      data: {
        display_type: 'reporting_basis',
        bank_alias: '本行',
        version: { version_label: 'EAST5.0', system_code: 'east' },
        table: { code: 'DGXDFHZ', name: '对公信贷分户账' },
        bank_basis: { version_no: 2, effective_from: '2026-01-01' },
        segments: [
          {
            id: 'seg-1',
            name: '票据贴现',
            mappings: [
              {
                item_code: 'MXKMBH',
                item_name: '明细科目编号',
                mapping_method: 'direct',
                source_system: '票据系统',
                expression: 'acct.sub_code',
                satisfaction: 'full',
              },
            ],
          },
        ],
        correspondences: [
          {
            from_item_code: 'MXKMBH',
            to_system: '一表通',
            to_version: '2.2',
            to_item_code: 'KM_CODE',
            relation: 'differs',
            diff_note: '一表通要求6位末级科目',
          },
        ],
        source_anchors: [{ knowledge_id: 'doc-1', sheet: '对公信贷分户账', row: 12 }],
      },
    },
  })
  try {
    const text = hostTextOf(fullView.root)
    assert.match(text, /对公信贷分户账/)
    assert.match(text, /本行/)
    assert.match(text, /EAST5\.0/)
    assert.match(text, /银行口径 v2/)
    assert.match(text, /明细科目编号/)
    assert.match(text, /一表通要求6位末级科目/)
    assert.match(text, /对公信贷分户账 第 12 行/)
  } finally {
    fullView.unmount()
  }
})

test('DataAnalysisResult renders complete paginated rows beyond 20-row LLM sample cap and toggles SQL', async () => {
  const rows = Array.from({ length: 25 }, (_, idx) => ({
    cust_id: `C${String(idx + 1).padStart(3, '0')}`,
    balance: (idx + 1) * 100,
  }))
  const view = mountSfcView(dataAnalysisResultUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: TEST_MESSAGES,
    props: {
      data: {
        display_type: 'data_analysis',
        columns: ['cust_id', 'balance'],
        rows,
        row_count: 25,
        query: 'SELECT cust_id, balance FROM dataset',
      },
    },
  })

  try {
    assert.match(hostTextOf(view.root), /共 25 行/)
    assert.match(hostTextOf(view.root), /C001/)
    assert.doesNotMatch(hostTextOf(view.root), /C025/)

    // Go to page 2 -> row 25 becomes visible.
    const nextBtn = allHostElements(view.root).find(
      (el) => el.props['data-testid'] === 'da-next-page',
    )!
    nextBtn.props.onClick()
    await flush()
    assert.match(hostTextOf(view.root), /C025/)

    // Toggle SQL display.
    const sqlBtn = allHostElements(view.root).find(
      (el) => el.props['data-testid'] === 'da-toggle-sql',
    )!
    sqlBtn.props.onClick()
    await flush()
    assert.ok(allHostElements(view.root).find((el) => el.props['data-testid'] === 'da-sql-block'))
    assert.match(hostTextOf(view.root), /SELECT cust_id, balance FROM dataset/)
  } finally {
    view.unmount()
  }

  // Silence unused helper warning if hostClassesOf isn't needed directly.
  assert.ok(typeof hostClassesOf === 'function')
})

test('SegmentEditor validates required name and emits save payload for existing segment', async () => {
  const saves: any[] = []
  const view = mountSfcView(segmentEditorUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: TEST_MESSAGES,
    stubComponents: ['t-drawer', 't-textarea'],
    props: {
      visible: true,
      segment: SAMPLE_SEGMENTS[0],
      onSave: (payload: any) => saves.push(payload),
    },
  })

  try {
    const saveBtn = allHostElements(view.root).find(
      (el) => el.props['data-testid'] === 'segment-save-btn',
    )!
    saveBtn.props.onClick()
    await flush()
    assert.equal(saves.length, 1)
    assert.equal(saves[0].segmentId, 'seg-1')
    assert.equal(saves[0].segment.name, '对公贷款')
  } finally {
    view.unmount()
  }
})

test('BasisWorkspace loads system tree, selects first table, and exposes draft/publish controls by role', async () => {
  const treeCalls: string[] = []
  const matrixCalls: string[] = []
  const view = mountSfcView(basisWorkspaceUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: TEST_MESSAGES,
    stubComponents: ['t-select', 't-option'],
    dependencies: {
      '@/api/basis': {
        getBasisTree: async (kbId: string) => {
          treeCalls.push(kbId)
          return {
            success: true,
            data: [
              {
                version: {
                  id: 'ver-east',
                  knowledge_base_id: kbId,
                  system_code: 'east',
                  version_label: 'EAST5.0',
                  source_knowledge_ids: [],
                  pending_verification: false,
                },
                tables: [
                  {
                    table: {
                      id: 'tbl-1',
                      knowledge_base_id: kbId,
                      system_version_id: 'ver-east',
                      code: 'DGXDFHZ',
                      name: '对公信贷分户账',
                      seq: 1,
                    },
                    bank_basis_status: {
                      reporting_table_id: 'tbl-1',
                      has_draft: true,
                      draft_id: 'bb-draft-1',
                      draft_version_no: 2,
                      published_count: 1,
                    },
                    segment_count: 2,
                  },
                ],
              },
            ],
          }
        },
        getBasisTableMatrix: async (_kbId: string, tableId: string) => {
          matrixCalls.push(tableId)
          return {
            success: true,
            data: {
              version: {
                id: 'ver-east',
                knowledge_base_id: 'kb-bank-1',
                system_code: 'east',
                version_label: 'EAST5.0',
                source_knowledge_ids: [],
                pending_verification: false,
              },
              table: {
                id: 'tbl-1',
                knowledge_base_id: 'kb-bank-1',
                system_version_id: 'ver-east',
                code: 'DGXDFHZ',
                name: '对公信贷分户账',
                seq: 1,
              },
              standard_readable: true,
              items: SAMPLE_ITEMS,
              bank_basis: {
                id: 'bb-draft-1',
                knowledge_base_id: 'kb-bank-1',
                reporting_table_id: 'tbl-1',
                version_no: 2,
                status: 'draft',
              },
              bank_basis_status: {
                reporting_table_id: 'tbl-1',
                has_draft: true,
                draft_id: 'bb-draft-1',
                draft_version_no: 2,
                published_count: 1,
              },
              segments: SAMPLE_SEGMENTS,
              mappings: SAMPLE_MAPPINGS,
              correspondences: [],
            },
          }
        },
        listBasisTableVersions: async () => ({
          success: true,
          data: [
            {
              id: 'bb-draft-1',
              knowledge_base_id: 'kb-bank-1',
              reporting_table_id: 'tbl-1',
              version_no: 2,
              status: 'draft',
            },
          ],
        }),
        createBasisDraft: async () => ({ success: true, data: {} }),
        upsertBasisSegment: async () => ({ success: true, data: {} }),
        deleteBasisSegment: async () => ({ success: true, data: {} }),
        upsertBasisMapping: async () => ({ success: true, data: {} }),
        publishBasisDraft: async () => ({ success: true, data: {} }),
        exportBasisTableWide: async () => new Blob([]),
      },
      'tdesign-vue-next': {
        MessagePlugin: {
          success: () => {},
          error: () => {},
        },
      },
    },
    props: {
      kbId: 'kb-bank-1',
      basisRole: 'bank',
      userRole: 'editor',
    },
  })

  try {
    await flush()
    await flush()
    assert.deepEqual(treeCalls, ['kb-bank-1'])
    assert.deepEqual(matrixCalls, ['tbl-1'])
    const text = hostTextOf(view.root)
    assert.match(text, /EAST5\.0/)
    assert.match(text, /对公信贷分户账/)
    assert.match(text, /正在编辑草稿 v2/)
    assert.ok(
      allHostElements(view.root).find((el) => el.props['data-testid'] === 'basis-publish-btn'),
      'Editor in draft mode should see Publish button',
    )
  } finally {
    view.unmount()
  }
})

test('SpaceReportingBasisSettings gates Source Bank block strictly to Space Admin / System Admin and saves via API', async () => {
  const getCalls: string[] = []
  const putCalls: Array<{ kbId: string; body: any }> = []
  const roleUpdates: any[] = []

  // Non-admin must NEVER see Source Bank block or invoke getSourceBank.
  const viewerView = mountSfcView(spaceBasisSettingsUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: TEST_MESSAGES,
    stubComponents: ['t-radio-group', 't-radio-button'],
    dependencies: {
      '@/api/basis': {
        getSourceBank: async (kbId: string) => {
          getCalls.push(kbId)
          return { success: true, data: { knowledge_base_id: kbId, real_name: '示例银行', aliases: [] } }
        },
        putSourceBank: async (kbId: string, body: any) => {
          putCalls.push({ kbId, body })
          return { success: true, data: { knowledge_base_id: kbId, ...body } }
        },
      },
      'tdesign-vue-next': {
        MessagePlugin: { success: () => {}, error: () => {} },
      },
    },
    props: {
      kbId: 'kb-bank-1',
      isEditMode: true,
      reportingBasisConfig: { role: 'bank' },
      canManage: false,
      canManageSourceBank: false,
    },
  })
  try {
    await flush()
    assert.equal(getCalls.length, 0, 'non-admin must never fetch confidential source bank')
    assert.equal(
      allHostElements(viewerView.root).find(
        (el) => el.props['data-testid'] === 'space-source-bank-section',
      ),
      undefined,
    )
  } finally {
    viewerView.unmount()
  }

  // Space Admin sees Source Bank, loads existing values, adds alias, and saves.
  const adminView = mountSfcView(spaceBasisSettingsUrl, {
    cache: false,
    locale: 'zh-CN',
    messages: TEST_MESSAGES,
    stubComponents: ['t-radio-group', 't-radio-button'],
    dependencies: {
      '@/api/basis': {
        getSourceBank: async (kbId: string) => {
          getCalls.push(kbId)
          return {
            success: true,
            data: { knowledge_base_id: kbId, real_name: '示例商业银行', aliases: ['示例银行'] },
          }
        },
        putSourceBank: async (kbId: string, body: any) => {
          putCalls.push({ kbId, body })
          return { success: true, data: { knowledge_base_id: kbId, ...body } }
        },
      },
      'tdesign-vue-next': {
        MessagePlugin: { success: () => {}, error: () => {} },
      },
    },
    props: {
      kbId: 'kb-bank-1',
      isEditMode: true,
      reportingBasisConfig: { role: 'bank' },
      canManage: true,
      canManageSourceBank: true,
      'onUpdate:reportingBasisConfig': (val: any) => roleUpdates.push(val),
    },
  })
  try {
    await flush()
    await flush()
    assert.deepEqual(getCalls, ['kb-bank-1'])
    assert.ok(
      allHostElements(adminView.root).find(
        (el) => el.props['data-testid'] === 'space-source-bank-section',
      ),
    )
    assert.match(hostTextOf(adminView.root), /示例银行/)

    const aliasInput = allHostElements(adminView.root).find(
      (el) => el.props['data-testid'] === 'source-bank-alias-input',
    )!
    aliasInput.props['onUpdate:modelValue']?.('示例商行')
    await flush()
    const saveBtn = allHostElements(adminView.root).find(
      (el) => el.props['data-testid'] === 'source-bank-save-btn',
    )!
    await saveBtn.props.onClick()
    await flush()

    assert.equal(putCalls.length, 1)
    assert.equal(putCalls[0].kbId, 'kb-bank-1')
    assert.deepEqual(JSON.parse(JSON.stringify(putCalls[0].body)), {
      real_name: '示例商业银行',
      aliases: ['示例银行', '示例商行'],
    })
  } finally {
    adminView.unmount()
  }
})

test('KnowledgeBase shows Basis tab only when reporting_basis_config.role is set, loads Q46 summaries for standard Spaces, and hides documents on basis tab', async (t) => {
  const summaryCalls: Array<{ kbId: string; ids: string[] }> = []
  const f = fixture(t)
  const route = vue.reactive({ params: { kbId: 'space-std-1' }, query: {} })
  const seededDocs = [
    { id: 'doc-east5', file_name: 'east5-数据结构.xlsx', parse_status: 'completed' },
  ]
  const hook = {
    cardList: vue.ref([...seededDocs]),
    total: vue.ref(seededDocs.length),
    moreIndex: vue.ref(-1),
    details: vue.reactive({ id: 'doc-east5' }),
    getKnowled: t.mock.fn(async () => {
      hook.cardList.value = [...seededDocs]
      hook.total.value = seededDocs.length
    }),
    getCardDetails: t.mock.fn(),
    getfDetails() {},
    onVisibleChange() {},
  }

  const page = f.component(knowledgeBaseUrl, {
    'vue-router': { useRoute: () => route, useRouter: () => ({ replace() {} }) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {}, info() {}, warning() {} } },
    '@/hooks/useKnowledgeBase': () => hook,
    '@/stores/ui': { useUIStore: () => ({ clearSelectedTagIds() {}, openKBSettings() {} }) },
    '@/stores/organization': {
      useOrganizationStore: () => ({ sharedKnowledgeBases: [], getKBPermission: () => '' }),
    },
    '@/stores/auth': {
      useAuthStore: () => ({ user: { id: 'u1' }, hasRole: () => false, isSystemAdmin: false }),
    },
    '@/stores/chatResources': {
      useChatResourcesStore: () => ({
        fetchKnowledgeBaseById: async () => ({
          id: 'space-std-1',
          type: 'document',
          space_type: 'department_project',
          my_role: 'editor',
          reporting_basis_config: { role: 'standard' },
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
    '@/utils/knowledgeDeletion': {},
    '@/utils/knowledgeTrace': {},
    '@/utils/knowledgeProcessingStall': stall,
    '@/api/wiki': {},
    '@/api/regulation': {},
    '@/api/basis': {
      getDocumentBasisSummaries: async (kbId: string, ids: string[]) => {
        summaryCalls.push({ kbId, ids })
        return {
          success: true,
          data: {
            'doc-east5': {
              knowledge_id: 'doc-east5',
              version_label: 'EAST5.0',
              table_count: 12,
              item_count: 180,
            },
          },
        }
      },
    },
    '@/api/knowledge-base': {},
    '@/api/knowledge-base/index': {
      listKnowledgeFolders: async () => ({ data: { folders: [] } }),
      listKnowledgeTags: async () => ({ data: { data: [], total: 0 } }),
      batchQueryKnowledge: async () => ({ success: true, data: [] }),
    },
  })

  await flush()
  await flush()

  const tabKeys = page.vm.kbViewTabs.map((tab: { key: string }) => tab.key)
  assert.ok(tabKeys.includes('basis'), 'Basis tab should appear when reporting_basis_config.role is standard')
  assert.equal(summaryCalls.length, 1)
  assert.deepEqual(JSON.parse(JSON.stringify(summaryCalls[0])), {
    kbId: 'space-std-1',
    ids: ['doc-east5'],
  })
  assert.equal(page.vm.documentBasisSummaries['doc-east5'].table_count, 12)

  // Clicking basis badge switches activeKbTab -> 'basis' and shownKbTab -> 'basis' (hiding documents pane).
  page.vm.openBasisFromDocument()
  await flush()
  assert.equal(page.vm.activeKbTab, 'basis')
  assert.equal(page.vm.shownKbTab, 'basis')

  // Verify template uses shownKbTab === 'documents' and keeps basis styles out of unscoped plain <style>.
  const kbSource = readFileSync(knowledgeBaseUrl, 'utf8')
  assert.match(kbSource, /<template v-if="shownKbTab === 'documents'">/)
  assert.match(kbSource, /<BasisWorkspace\b/)
  const plainStyleMatch = kbSource.match(/<style>\s*([\s\S]*?)<\/style>/)
  assert.ok(plainStyleMatch)
  assert.doesNotMatch(plainStyleMatch![1], /basis-main-area/)
})
