import type { RegulationFilter } from '../../../api/regulation'

export interface RegulationFilterDraft {
  includeRepealed: boolean
  includeNotYetEffective: boolean
  docNumbersText: string
  effectiveFrom: string
  effectiveTo: string
  businessLinesText: string
}

export function createDefaultRegulationFilter(): RegulationFilter {
  return {
    include_repealed: false,
    include_not_yet_effective: false,
  }
}

export function createRegulationFilterDraft(filter?: RegulationFilter | null): RegulationFilterDraft {
  return {
    includeRepealed: Boolean(filter?.include_repealed),
    includeNotYetEffective: Boolean(filter?.include_not_yet_effective),
    docNumbersText: Array.isArray(filter?.doc_numbers) ? filter.doc_numbers.join(', ') : '',
    effectiveFrom: String(filter?.effective_from || '').trim(),
    effectiveTo: String(filter?.effective_to || '').trim(),
    businessLinesText: Array.isArray(filter?.business_lines) ? filter.business_lines.join(', ') : '',
  }
}

export function parseFilterTokens(raw: string): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const part of String(raw || '').split(/[,，;；\n]+/)) {
    const cleaned = part.trim()
    if (!cleaned || seen.has(cleaned)) continue
    seen.add(cleaned)
    out.push(cleaned)
  }
  return out
}

export function buildRegulationFilter(draft: RegulationFilterDraft): RegulationFilter {
  const docNumbers = parseFilterTokens(draft.docNumbersText)
  const businessLines = parseFilterTokens(draft.businessLinesText)
  const effectiveFrom = String(draft.effectiveFrom || '').trim()
  const effectiveTo = String(draft.effectiveTo || '').trim()

  const filter: RegulationFilter = {
    include_repealed: Boolean(draft.includeRepealed),
    include_not_yet_effective: Boolean(draft.includeNotYetEffective),
  }
  if (docNumbers.length) filter.doc_numbers = docNumbers
  if (effectiveFrom) filter.effective_from = effectiveFrom
  if (effectiveTo) filter.effective_to = effectiveTo
  if (businessLines.length) filter.business_lines = businessLines
  return filter
}

export function countActiveRegulationFilters(filter?: RegulationFilter | null): number {
  if (!filter) return 0
  let count = 0
  if (filter.include_repealed) count++
  if (filter.include_not_yet_effective) count++
  if (filter.doc_numbers?.length) count++
  if (filter.effective_from || filter.effective_to) count++
  if (filter.business_lines?.length) count++
  return count
}
