import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildRegulationFilter,
  countActiveRegulationFilters,
  createDefaultRegulationFilter,
  createRegulationFilterDraft,
  parseFilterTokens,
} from './reviewFilter.ts'

test('default RegulationFilter keeps include_repealed and include_not_yet_effective OFF', () => {
  const def = createDefaultRegulationFilter()
  assert.deepEqual(def, {
    include_repealed: false,
    include_not_yet_effective: false,
  })
  assert.equal(countActiveRegulationFilters(def), 0)
})

test('parseFilterTokens splits Chinese and ASCII separators, trims, and deduplicates', () => {
  assert.deepEqual(
    parseFilterTokens(' 银保监发〔2023〕1号，银保监发〔2024〕2号; 银保监发〔2023〕1号\n人行发〔2022〕8号 '),
    ['银保监发〔2023〕1号', '银保监发〔2024〕2号', '人行发〔2022〕8号'],
  )
  assert.deepEqual(parseFilterTokens('  , ， ; '), [])
})

test('buildRegulationFilter omits empty optional arrays/dates and counts active criteria accurately', () => {
  const empty = buildRegulationFilter(createRegulationFilterDraft())
  assert.deepEqual(empty, {
    include_repealed: false,
    include_not_yet_effective: false,
  })
  assert.equal(countActiveRegulationFilters(empty), 0)

  const populated = buildRegulationFilter({
    includeRepealed: true,
    includeNotYetEffective: false,
    docNumbersText: '银保监发〔2023〕1号, 金规〔2024〕3号',
    effectiveFrom: '2023-01-01',
    effectiveTo: '2025-12-31',
    businessLinesText: '零售金融，授信审批',
  })
  assert.deepEqual(populated, {
    include_repealed: true,
    include_not_yet_effective: false,
    doc_numbers: ['银保监发〔2023〕1号', '金规〔2024〕3号'],
    effective_from: '2023-01-01',
    effective_to: '2025-12-31',
    business_lines: ['零售金融', '授信审批'],
  })
  assert.equal(countActiveRegulationFilters(populated), 4)
})
