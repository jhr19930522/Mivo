import assert from 'node:assert/strict'
import test from 'node:test'
import {
  addBusinessLinesFromInput,
  applyRegulationMetadataUpdate,
  buildRegulationMetadataPatch,
  createRegulationMetadataDraft,
  hasRegulationMetadata,
  hasRegulationMetadataChanges,
  normalizeEffectiveDate,
  removeBusinessLine,
  resolveEffectivenessSourceLabelKey,
  resolveFieldProvenance,
  shouldShowRegulationPanel,
} from './regulationMetadataState.ts'

test('normalizeEffectiveDate extracts YYYY-MM-DD from RFC3339 timestamps and date strings', () => {
  assert.equal(normalizeEffectiveDate('2025-03-01T00:00:00Z'), '2025-03-01')
  assert.equal(normalizeEffectiveDate('2025-03-01T08:00:00+08:00'), '2025-03-01')
  assert.equal(normalizeEffectiveDate(' 2024-11-15 '), '2024-11-15')
  assert.equal(normalizeEffectiveDate(''), '')
  assert.equal(normalizeEffectiveDate(null), '')
  assert.equal(normalizeEffectiveDate(undefined), '')
  assert.equal(normalizeEffectiveDate('not-a-date'), '')
})

test('shouldShowRegulationPanel shows for Regulation Mode Spaces or Documents with existing regulatory metadata', () => {
  assert.equal(shouldShowRegulationPanel(true, {}), true)
  assert.equal(shouldShowRegulationPanel(false, {}), false)
  assert.equal(shouldShowRegulationPanel(false, { doc_number: '银发〔2024〕12号' }), true)
  assert.equal(shouldShowRegulationPanel(false, { effectiveness_status: 'effective' }), true)
  assert.equal(shouldShowRegulationPanel(false, { business_lines: ['零售金融'] }), true)
  assert.equal(hasRegulationMetadata({ doc_number: '   ', business_lines: [] }), false)
})

test('addBusinessLinesFromInput splits multi-delimiter entries, trims, and deduplicates', () => {
  assert.deepEqual(
    addBusinessLinesFromInput(['零售金融'], ' 授信审批，风险管理;零售金融\n合规管理 '),
    ['零售金融', '授信审批', '风险管理', '合规管理'],
  )
  assert.deepEqual(removeBusinessLine(['零售金融', '风险管理'], '零售金融'), ['风险管理'])
})

test('buildRegulationMetadataPatch builds minimal diff and sends null when effective_date is cleared', () => {
  const initial = createRegulationMetadataDraft({
    doc_number: '银发〔2024〕1号',
    issuing_authority: '中国人民银行',
    effective_date: '2024-06-01T00:00:00Z',
    effectiveness_status: 'effective',
    business_lines: ['零售金融'],
  })

  assert.equal(hasRegulationMetadataChanges(initial, { ...initial, business_lines: ['零售金融'] }), false)
  assert.deepEqual(buildRegulationMetadataPatch(initial, { ...initial, business_lines: ['零售金融'] }), {})

  const edited = {
    ...initial,
    doc_number: ' 银发〔2024〕2号 ',
    effective_date: '',
    effectiveness_status: 'partially_amended' as const,
    business_lines: ['零售金融', '风险管理'],
  }

  assert.equal(hasRegulationMetadataChanges(initial, edited), true)
  assert.deepEqual(buildRegulationMetadataPatch(initial, edited), {
    doc_number: '银发〔2024〕2号',
    effective_date: null,
    effectiveness_status: 'partially_amended',
    business_lines: ['零售金融', '风险管理'],
  })
})

test('resolveFieldProvenance and resolveEffectivenessSourceLabelKey resolve canonical provenance markers', () => {
  const source = { doc_number: 'ai' as const, issuing_authority: 'manual' as const }
  assert.equal(resolveFieldProvenance(source, 'doc_number'), 'ai')
  assert.equal(resolveFieldProvenance(source, 'issuing_authority'), 'manual')
  assert.equal(resolveFieldProvenance(source, 'effective_date'), null)

  assert.equal(resolveEffectivenessSourceLabelKey('default'), 'knowledgeBase.regulation.effectivenessSourceDefault')
  assert.equal(resolveEffectivenessSourceLabelKey('date_rule'), 'knowledgeBase.regulation.effectivenessSourceDateRule')
  assert.equal(resolveEffectivenessSourceLabelKey('manual'), 'knowledgeBase.regulation.effectivenessSourceManual')
  assert.equal(resolveEffectivenessSourceLabelKey(null), null)
})

test('applyRegulationMetadataUpdate merges optimistic manual provenance and server response fields', () => {
  const current = {
    doc_number: '银发〔2024〕1号',
    issuing_authority: '中国人民银行',
    effective_date: '2024-06-01',
    effectiveness_status: 'effective' as const,
    effectiveness_source: 'date_rule' as const,
    business_lines: ['零售金融'],
    regulation_meta_source: {
      doc_number: 'ai' as const,
      issuing_authority: 'ai' as const,
      effective_date: 'ai' as const,
    },
  }

  const next = applyRegulationMetadataUpdate(
    current,
    {
      effective_date: null,
      effectiveness_status: 'repealed',
      business_lines: ['风险管理'],
    },
    null,
  )

  assert.equal(next.doc_number, '银发〔2024〕1号')
  assert.equal(next.effective_date, null)
  assert.equal(next.effectiveness_status, 'repealed')
  assert.equal(next.effectiveness_source, 'manual')
  assert.deepEqual(next.business_lines, ['风险管理'])
  assert.equal(next.regulation_meta_source?.doc_number, 'ai')
  assert.equal(next.regulation_meta_source?.effective_date, 'manual')
  assert.equal(next.regulation_meta_source?.effectiveness_status, 'manual')
  assert.equal(next.regulation_meta_source?.business_lines, 'manual')
})
