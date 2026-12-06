import assert from 'node:assert/strict'
import test from 'node:test'
import {
  EFFECTIVENESS_STATUS_ORDER,
  canResolveSupersedeCandidates,
  collectSpaceBusinessLines,
  createDefaultRegulationConfig,
  didEnableRegulationModeBackfill,
  filterDocumentsByRegulation,
  formatSimilarityPercent,
  getEffectivenessBadgeSpec,
  hasActiveRegulationFilter,
  isDuplicateCandidate,
  isSpaceRegulationModeEnabled,
  resolveSupersedeCandidatePair,
} from './regulationDisplay.ts'

test('getEffectivenessBadgeSpec maps all 4 canonical statuses and rejects unknown values', () => {
  assert.deepEqual(EFFECTIVENESS_STATUS_ORDER, [
    'effective',
    'partially_amended',
    'repealed',
    'not_yet_effective',
  ])
  assert.deepEqual(getEffectivenessBadgeSpec('effective'), {
    status: 'effective',
    tone: 'effective',
    labelKey: 'knowledgeBase.regulation.statusEffective',
  })
  assert.deepEqual(getEffectivenessBadgeSpec('partially_amended'), {
    status: 'partially_amended',
    tone: 'partially_amended',
    labelKey: 'knowledgeBase.regulation.statusPartiallyAmended',
  })
  assert.deepEqual(getEffectivenessBadgeSpec('repealed'), {
    status: 'repealed',
    tone: 'repealed',
    labelKey: 'knowledgeBase.regulation.statusRepealed',
  })
  assert.deepEqual(getEffectivenessBadgeSpec('not_yet_effective'), {
    status: 'not_yet_effective',
    tone: 'not_yet_effective',
    labelKey: 'knowledgeBase.regulation.statusNotYetEffective',
  })
  assert.equal(getEffectivenessBadgeSpec('unknown'), null)
  assert.equal(getEffectivenessBadgeSpec(null), null)
})

test('Space Regulation Mode config helpers track enabled state and backfill transitions', () => {
  assert.deepEqual(createDefaultRegulationConfig(), { enabled: false })
  assert.equal(isSpaceRegulationModeEnabled(null), false)
  assert.equal(isSpaceRegulationModeEnabled({}), false)
  assert.equal(isSpaceRegulationModeEnabled({ regulation_config: { enabled: false } }), false)
  assert.equal(isSpaceRegulationModeEnabled({ regulation_config: { enabled: true } }), true)

  assert.equal(didEnableRegulationModeBackfill(false, true), true)
  assert.equal(didEnableRegulationModeBackfill(true, true), false)
  assert.equal(didEnableRegulationModeBackfill(true, false), false)
  assert.equal(didEnableRegulationModeBackfill(false, false), false)
})

test('collectSpaceBusinessLines and filterDocumentsByRegulation filter by Effectiveness Status and business lines', () => {
  const docs = [
    { id: 'd1', effectiveness_status: 'effective', business_lines: ['零售金融', '授信审批'] },
    { id: 'd2', effectiveness_status: 'partially_amended', business_lines: ['风险管理'] },
    { id: 'd3', effectiveness_status: 'repealed', business_lines: ['零售金融'] },
    { id: 'd4', effectiveness_status: 'not_yet_effective', business_lines: [] },
  ]

  assert.deepEqual(collectSpaceBusinessLines(docs), ['风险管理', '零售金融', '授信审批'].sort((a, b) => a.localeCompare(b)))

  assert.equal(hasActiveRegulationFilter({ effectivenessStatus: '', businessLines: [] }), false)
  assert.equal(hasActiveRegulationFilter({ effectivenessStatus: 'effective' }), true)
  assert.equal(hasActiveRegulationFilter({ businessLines: ['零售金融'] }), true)

  assert.deepEqual(
    filterDocumentsByRegulation(docs, { effectivenessStatus: '', businessLines: [] }).map((d) => d.id),
    ['d1', 'd2', 'd3', 'd4'],
  )
  assert.deepEqual(
    filterDocumentsByRegulation(docs, { effectivenessStatus: 'repealed' }).map((d) => d.id),
    ['d3'],
  )
  assert.deepEqual(
    filterDocumentsByRegulation(docs, { businessLines: ['零售金融'] }).map((d) => d.id),
    ['d1', 'd3'],
  )
  assert.deepEqual(
    filterDocumentsByRegulation(docs, {
      effectivenessStatus: 'effective',
      businessLines: ['零售金融'],
    }).map((d) => d.id),
    ['d1'],
  )
})

test('formatSimilarityPercent, isDuplicateCandidate, and canResolveSupersedeCandidates enforce Supersede Candidate rules', () => {
  assert.equal(formatSimilarityPercent(0.924), '92%')
  assert.equal(formatSimilarityPercent(1.2), '100%')
  assert.equal(formatSimilarityPercent(-0.1), '0%')
  assert.equal(formatSimilarityPercent(undefined), null)

  assert.equal(isDuplicateCandidate({ kind: 'duplicate' }), true)
  assert.equal(isDuplicateCandidate({ kind: 'new_version' }), false)

  assert.equal(canResolveSupersedeCandidates('space_admin', false), true)
  assert.equal(canResolveSupersedeCandidates('editor', false), true)
  assert.equal(canResolveSupersedeCandidates('contributor', true), false)
  assert.equal(canResolveSupersedeCandidates('viewer', true), false)
  assert.equal(canResolveSupersedeCandidates('', true), true)
  assert.equal(canResolveSupersedeCandidates('', false), false)
})

test('resolveSupersedeCandidatePair recommends later effective_date, auto-swaps reversed pending pairs, and respects user override', () => {
  const reversed = {
    id: 'cand-rev',
    knowledge_base_id: 'kb-1',
    new_knowledge_id: 'doc-2015',
    old_knowledge_id: 'doc-2024',
    new_title: '外资银行细则（2015）',
    old_title: '外资银行细则（2024）',
    new_effective_date: '2015-09-01',
    old_effective_date: '2024-01-01',
    kind: 'new_version' as const,
    state: 'pending' as const,
    created_at: '2026-01-01T00:00:00Z',
  }

  // Default flips reversed pending candidate so later effective_date is placed in the "new" slot.
  const autoPair = resolveSupersedeCandidatePair(reversed)
  assert.equal(autoPair.newKnowledgeId, 'doc-2024')
  assert.equal(autoPair.oldKnowledgeId, 'doc-2015')
  assert.equal(autoPair.newEffectiveDate, '2024-01-01')
  assert.equal(autoPair.oldEffectiveDate, '2015-09-01')
  assert.equal(autoPair.recommendedNewKnowledgeId, 'doc-2024')
  assert.equal(autoPair.isSwappedFromStored, true)
  assert.equal(autoPair.autoRecommendedSwapped, true)
  assert.equal(autoPair.matchesRecommendation, true)

  // Explicit user override back to stored order marks matchesRecommendation=false.
  const manualOverride = resolveSupersedeCandidatePair(reversed, false)
  assert.equal(manualOverride.newKnowledgeId, 'doc-2015')
  assert.equal(manualOverride.oldKnowledgeId, 'doc-2024')
  assert.equal(manualOverride.recommendedNewKnowledgeId, 'doc-2024')
  assert.equal(manualOverride.isSwappedFromStored, false)
  assert.equal(manualOverride.autoRecommendedSwapped, false)
  assert.equal(manualOverride.matchesRecommendation, false)

  // Missing one effective date omits recommendation.
  const missingDate = resolveSupersedeCandidatePair({
    ...reversed,
    old_effective_date: '',
  })
  assert.equal(missingDate.recommendedNewKnowledgeId, null)
  assert.equal(missingDate.isSwappedFromStored, false)
  assert.equal(missingDate.matchesRecommendation, null)

  // Duplicates never recommend or swap.
  const dup = resolveSupersedeCandidatePair(
    {
      ...reversed,
      kind: 'duplicate',
    },
    true,
  )
  assert.equal(dup.recommendedNewKnowledgeId, null)
  assert.equal(dup.isSwappedFromStored, false)
  assert.equal(dup.newKnowledgeId, 'doc-2015')
})
