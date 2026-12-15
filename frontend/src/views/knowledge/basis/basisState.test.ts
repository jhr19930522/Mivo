import assert from 'node:assert/strict'
import test from 'node:test'
import type {
  BasisSegment,
  ItemMapping,
  ReportingBasisTreeNode,
  ReportingItem,
} from '../../../api/basis'
import {
  buildBasisMatrixRows,
  canEditBasisDraft,
  canManageSourceBank,
  canPublishBasis,
  canViewBasis,
  filterBasisTree,
  formatBasisDate,
  formatBasisEffectiveRange,
  formatDocumentBasisBadge,
  mergeCustomDeidentifyTerms,
  normalizeReportingBasisRole,
  resolveMappingMethodLabelKey,
  resolveSatisfactionTone,
  validatePublishInput,
} from './basisState.ts'

test('RBAC helpers enforce Viewer / Contributor / Editor / Space Admin / System Admin boundaries', () => {
  assert.equal(canViewBasis('viewer'), true)
  assert.equal(canViewBasis('contributor'), true)
  assert.equal(canViewBasis('editor'), true)
  assert.equal(canViewBasis('space_admin'), true)
  assert.equal(canViewBasis(''), false)
  assert.equal(canViewBasis(null, true), true)

  assert.equal(canEditBasisDraft('viewer'), false)
  assert.equal(canEditBasisDraft('contributor'), true)
  assert.equal(canEditBasisDraft('editor'), true)
  assert.equal(canEditBasisDraft('space_admin'), true)
  assert.equal(canEditBasisDraft(undefined, true), true)

  assert.equal(canPublishBasis('viewer'), false)
  assert.equal(canPublishBasis('contributor'), false)
  assert.equal(canPublishBasis('editor'), true)
  assert.equal(canPublishBasis('space_admin'), true)
  assert.equal(canPublishBasis('viewer', true), true)

  assert.equal(canManageSourceBank('viewer', false), false)
  assert.equal(canManageSourceBank('contributor', false), false)
  assert.equal(canManageSourceBank('editor', false), false)
  assert.equal(canManageSourceBank('space_admin', false), true)
  assert.equal(canManageSourceBank('viewer', true), true)
  assert.equal(canManageSourceBank(null, true), true)
  assert.equal(canManageSourceBank(null, false), false)

  assert.equal(normalizeReportingBasisRole('standard'), 'standard')
  assert.equal(normalizeReportingBasisRole(' BANK '), 'bank')
  assert.equal(normalizeReportingBasisRole('other'), '')
})

test('buildBasisMatrixRows builds O(1) lookup map and accurate satisfaction/question counters', () => {
  const items: ReportingItem[] = [
    {
      id: 'item-1',
      knowledge_base_id: 'kb-std',
      table_id: 'tbl-1',
      code: 'KHBH',
      name: '客户编号',
      data_format: 'C..32',
      is_formula: false,
      seq: 1,
      pending_verification: false,
    },
    {
      id: 'item-2',
      knowledge_base_id: 'kb-std',
      table_id: 'tbl-1',
      code: 'DKYE',
      name: '贷款余额',
      data_format: 'N16,2',
      is_formula: false,
      seq: 2,
      pending_verification: false,
    },
  ]

  const segments: BasisSegment[] = [
    { id: 'seg-1', seq: 1, name: '对公贷款' },
    { id: 'seg-2', seq: 2, name: '票据贴现' },
  ]

  const mappings: ItemMapping[] = [
    {
      id: 'map-1',
      segment_id: 'seg-1',
      reporting_item_id: 'item-1',
      mapping_method: 'direct',
      source_fields: [{ table: 'ods_loan', field: 'cust_no' }],
      satisfaction: 'full',
    },
    {
      id: 'map-2',
      segment_id: 'seg-2',
      reporting_item_id: 'item-1',
      mapping_method: 'derived',
      source_fields: [],
      satisfaction: 'partial',
      open_question: '贴现直贴与转贴现是否共用客户编号？',
    },
    {
      id: 'map-3',
      segment_id: 'seg-1',
      reporting_item_id: 'item-2',
      mapping_method: 'none',
      source_fields: [],
      satisfaction: 'none',
    },
    // Orphan mapping referencing unknown segment must not inflate mappedCells.
    {
      id: 'map-orphan',
      segment_id: 'seg-deleted',
      reporting_item_id: 'item-2',
      mapping_method: 'fixed',
      source_fields: [],
      satisfaction: 'pending',
      open_question: 'should not count',
    },
  ]

  const built = buildBasisMatrixRows(items, segments, mappings)

  assert.equal(built.rows.length, 2)
  assert.equal(built.rows[0].id, 'item-1')
  assert.equal(built.rows[0].mappedCount, 2)
  assert.equal(built.rows[0].hasOpenQuestion, true)
  assert.equal(built.rows[0].cellsBySegmentId['seg-1']?.id, 'map-1')
  assert.equal(built.rows[0].cellsBySegmentId['seg-2']?.id, 'map-2')

  assert.equal(built.rows[1].id, 'item-2')
  assert.equal(built.rows[1].mappedCount, 1)
  assert.equal(built.rows[1].hasOpenQuestion, false)
  assert.equal(built.rows[1].cellsBySegmentId['seg-2'], undefined)

  assert.equal(built.mappingLookup.get('item-1')?.get('seg-2')?.id, 'map-2')

  assert.deepEqual(built.summary, {
    totalItems: 2,
    totalSegments: 2,
    totalCells: 4,
    mappedCells: 3,
    unmappedCells: 1,
    full: 1,
    partial: 1,
    none: 1,
    pending: 0,
    openQuestions: 1,
  })
})

test('filterBasisTree filters by table name/code and keeps full system version when version matches', () => {
  const tree: ReportingBasisTreeNode[] = [
    {
      version: {
        id: 'ver-east',
        knowledge_base_id: 'kb-1',
        system_code: 'east',
        version_label: 'EAST5.0',
        source_knowledge_ids: [],
        pending_verification: false,
      },
      tables: [
        {
          table: {
            id: 't-1',
            knowledge_base_id: 'kb-1',
            system_version_id: 'ver-east',
            code: 'DGXDFHZ',
            name: '对公信贷分户账',
            seq: 1,
          },
        },
        {
          table: {
            id: 't-2',
            knowledge_base_id: 'kb-1',
            system_version_id: 'ver-east',
            code: 'GRXDFHZ',
            name: '个人信贷分户账',
            seq: 2,
          },
        },
      ],
    },
    {
      version: {
        id: 'ver-ot',
        knowledge_base_id: 'kb-1',
        system_code: 'one_table',
        version_label: '一表通2.2',
        source_knowledge_ids: [],
        pending_verification: false,
      },
      tables: [
        {
          table: {
            id: 't-3',
            knowledge_base_id: 'kb-1',
            system_version_id: 'ver-ot',
            code: 'T_CUST',
            name: '客户基础信息表',
            seq: 1,
          },
        },
      ],
    },
  ]

  // Empty keyword preserves full tree.
  assert.equal(filterBasisTree(tree, '').length, 2)

  // Table name match narrows to matching table only.
  const byTable = filterBasisTree(tree, '对公信贷')
  assert.equal(byTable.length, 1)
  assert.equal(byTable[0].tables.length, 1)
  assert.equal(byTable[0].tables[0].table.id, 't-1')

  // Case-insensitive table code match.
  const byCode = filterBasisTree(tree, 't_cust')
  assert.equal(byCode.length, 1)
  assert.equal(byCode[0].version.id, 'ver-ot')

  // System version label match keeps all tables under that version.
  const byVersion = filterBasisTree(tree, 'east5')
  assert.equal(byVersion.length, 1)
  assert.equal(byVersion[0].tables.length, 2)

  // Non-matching query returns empty list.
  assert.deepEqual(filterBasisTree(tree, '不存在的表'), [])
})

test('formatDocumentBasisBadge formats Q46 badge text with defaults and custom localized units', () => {
  assert.equal(formatDocumentBasisBadge(null), null)
  assert.equal(
    formatDocumentBasisBadge({
      knowledge_id: 'doc-empty',
      table_count: 0,
      item_count: 0,
    }),
    null,
  )

  const zh = formatDocumentBasisBadge({
    knowledge_id: 'doc-1',
    system_code: 'east',
    version_label: 'EAST5.0',
    table_count: 12,
    item_count: 180,
  })
  assert.deepEqual(zh, {
    versionLabel: 'EAST5.0',
    tableCount: 12,
    itemCount: 180,
    pendingVerification: false,
    text: 'EAST5.0 · 12 表 / 180 项',
  })

  const en = formatDocumentBasisBadge(
    {
      knowledge_id: 'doc-2',
      system_code: 'pboc_central',
      pending_verification: true,
      table_count: 4,
      item_count: 65,
    },
    { tableUnit: 'tables', itemUnit: 'items' },
  )
  assert.equal(en?.versionLabel, '人行大集中')
  assert.equal(en?.pendingVerification, true)
  assert.equal(en?.text, '人行大集中 · 4 tables / 65 items')
})

test('resolveSatisfactionTone and resolveMappingMethodLabelKey map canonical enum values and fallbacks', () => {
  assert.deepEqual(resolveSatisfactionTone('full'), {
    status: 'full',
    tone: 'success',
    labelKey: 'basis.satisfaction.full',
  })
  assert.deepEqual(resolveSatisfactionTone('partial'), {
    status: 'partial',
    tone: 'warning',
    labelKey: 'basis.satisfaction.partial',
  })
  assert.deepEqual(resolveSatisfactionTone('none'), {
    status: 'none',
    tone: 'danger',
    labelKey: 'basis.satisfaction.none',
  })
  assert.deepEqual(resolveSatisfactionTone('pending'), {
    status: 'pending',
    tone: 'neutral',
    labelKey: 'basis.satisfaction.pending',
  })
  assert.deepEqual(resolveSatisfactionTone(null), {
    status: 'unset',
    tone: 'neutral',
    labelKey: 'basis.satisfaction.unset',
  })

  assert.equal(resolveMappingMethodLabelKey('direct'), 'basis.mappingMethod.direct')
  assert.equal(resolveMappingMethodLabelKey('derived'), 'basis.mappingMethod.derived')
  assert.equal(resolveMappingMethodLabelKey('fixed'), 'basis.mappingMethod.fixed')
  assert.equal(resolveMappingMethodLabelKey('manual'), 'basis.mappingMethod.manual')
  assert.equal(resolveMappingMethodLabelKey('formula'), 'basis.mappingMethod.formula')
  assert.equal(resolveMappingMethodLabelKey('none'), 'basis.mappingMethod.none')
  assert.equal(resolveMappingMethodLabelKey(undefined), 'basis.mappingMethod.unset')
})

test('validatePublishInput validates YYYY-MM-DD calendar dates and required change note', () => {
  const ok = validatePublishInput(' 2026-03-31 ', ' 新增票据贴现口径段 ')
  assert.deepEqual(ok, {
    valid: true,
    effectiveFrom: '2026-03-31',
    changeNote: '新增票据贴现口径段',
    errors: [],
  })

  const empty = validatePublishInput('', '   ')
  assert.equal(empty.valid, false)
  assert.deepEqual(empty.errors, ['effective_from_required', 'change_note_required'])

  const invalidDate = validatePublishInput('2026-02-30', '修正字段')
  assert.equal(invalidDate.valid, false)
  assert.deepEqual(invalidDate.errors, ['effective_from_invalid'])

  const badFormat = validatePublishInput('2026/03/31', '修正字段')
  assert.equal(badFormat.valid, false)
  assert.deepEqual(badFormat.errors, ['effective_from_invalid'])
})

test('mergeCustomDeidentifyTerms splits delimiters, trims, and deduplicates case-insensitively', () => {
  const merged = mergeCustomDeidentifyTerms(
    ['示例核心系统', 'FinCore'],
    'fincore, 示例信贷平台， 零售风控；\n  示例核心系统、票据中心 ',
  )
  assert.deepEqual(merged, [
    '示例核心系统',
    'FinCore',
    '示例信贷平台',
    '零售风控',
    '票据中心',
  ])

  assert.deepEqual(mergeCustomDeidentifyTerms(undefined, '  , ；\n '), [])
})

test('date helpers extract YYYY-MM-DD and format effective ranges cleanly', () => {
  assert.equal(formatBasisDate('2026-06-30T00:00:00Z'), '2026-06-30')
  assert.equal(formatBasisDate(null), '')
  assert.equal(formatBasisEffectiveRange('2025-01-01', '2025-12-31'), '2025-01-01 ~ 2025-12-31')
  assert.equal(formatBasisEffectiveRange('2026-01-01', null, '至今'), '2026-01-01 ~ 至今')
  assert.equal(formatBasisEffectiveRange(null, null), '')
})
