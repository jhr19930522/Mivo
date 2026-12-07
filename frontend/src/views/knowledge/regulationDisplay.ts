import type {
  EffectivenessStatus,
  RegulationConfig,
  SupersedeCandidate,
} from '../../api/regulation'

export const EFFECTIVENESS_STATUS_ORDER: readonly EffectivenessStatus[] = [
  'effective',
  'partially_amended',
  'repealed',
  'not_yet_effective',
] as const

export interface EffectivenessBadgeSpec {
  status: EffectivenessStatus
  tone: 'effective' | 'partially_amended' | 'repealed' | 'not_yet_effective'
  labelKey: string
}

export interface RegulationDocumentFilterInput {
  effectivenessStatus?: EffectivenessStatus | ''
  businessLines?: string[]
}

export interface RegulationFilterableDocument {
  effectiveness_status?: EffectivenessStatus | string | null
  business_lines?: string[] | null
}

const VALID_EFFECTIVENESS_STATUSES = new Set<string>(EFFECTIVENESS_STATUS_ORDER)

export function isEffectivenessStatus(value: unknown): value is EffectivenessStatus {
  return typeof value === 'string' && VALID_EFFECTIVENESS_STATUSES.has(value)
}

export function createDefaultRegulationConfig(): RegulationConfig {
  return { enabled: false }
}

export function isSpaceRegulationModeEnabled(
  space?: { regulation_config?: RegulationConfig | null } | null,
): boolean {
  return Boolean(space?.regulation_config?.enabled)
}

export function didEnableRegulationModeBackfill(
  initialEnabled: boolean,
  submittedEnabled: boolean,
): boolean {
  return !initialEnabled && submittedEnabled
}

export function getEffectivenessBadgeSpec(status?: string | null): EffectivenessBadgeSpec | null {
  if (!isEffectivenessStatus(status)) return null
  switch (status) {
    case 'effective':
      return {
        status,
        tone: 'effective',
        labelKey: 'knowledgeBase.regulation.statusEffective',
      }
    case 'partially_amended':
      return {
        status,
        tone: 'partially_amended',
        labelKey: 'knowledgeBase.regulation.statusPartiallyAmended',
      }
    case 'repealed':
      return {
        status,
        tone: 'repealed',
        labelKey: 'knowledgeBase.regulation.statusRepealed',
      }
    case 'not_yet_effective':
      return {
        status,
        tone: 'not_yet_effective',
        labelKey: 'knowledgeBase.regulation.statusNotYetEffective',
      }
  }
}

export function normalizeBusinessLineList(lines?: readonly string[] | null): string[] {
  if (!Array.isArray(lines)) return []
  const seen = new Set<string>()
  const result: string[] = []
  for (const raw of lines) {
    const trimmed = typeof raw === 'string' ? raw.trim() : ''
    if (!trimmed || seen.has(trimmed)) continue
    seen.add(trimmed)
    result.push(trimmed)
  }
  return result
}

export function collectSpaceBusinessLines(
  items: readonly RegulationFilterableDocument[],
): string[] {
  const seen = new Set<string>()
  for (const item of items) {
    for (const line of normalizeBusinessLineList(item?.business_lines)) {
      seen.add(line)
    }
  }
  return Array.from(seen).sort((a, b) => a.localeCompare(b))
}

export function hasActiveRegulationFilter(filter: RegulationDocumentFilterInput): boolean {
  return Boolean(
    isEffectivenessStatus(filter.effectivenessStatus) ||
    normalizeBusinessLineList(filter.businessLines).length > 0,
  )
}

export function filterDocumentsByRegulation<T extends RegulationFilterableDocument>(
  items: readonly T[],
  filter: RegulationDocumentFilterInput,
): T[] {
  const targetStatus = isEffectivenessStatus(filter.effectivenessStatus)
    ? filter.effectivenessStatus
    : ''
  const targetLines = normalizeBusinessLineList(filter.businessLines)
  if (!targetStatus && targetLines.length === 0) {
    return [...items]
  }
  const targetLineSet = new Set(targetLines)
  return items.filter((item) => {
    if (targetStatus && item.effectiveness_status !== targetStatus) {
      return false
    }
    if (targetLineSet.size > 0) {
      const docLines = normalizeBusinessLineList(item.business_lines)
      if (!docLines.some((line) => targetLineSet.has(line))) {
        return false
      }
    }
    return true
  })
}

export function formatSimilarityPercent(score?: number | null): string | null {
  if (typeof score !== 'number' || !Number.isFinite(score)) return null
  const clamped = Math.max(0, Math.min(1, score))
  return `${Math.round(clamped * 100)}%`
}

export function isDuplicateCandidate(candidate: Pick<SupersedeCandidate, 'kind'>): boolean {
  return candidate.kind === 'duplicate'
}

export interface ResolvedSupersedePair {
  newKnowledgeId: string
  oldKnowledgeId: string
  newTitle: string
  oldTitle: string
  newDocNumber: string
  oldDocNumber: string
  newEffectiveDate: string
  oldEffectiveDate: string
  recommendedNewKnowledgeId: string | null
  isSwappedFromStored: boolean
  autoRecommendedSwapped: boolean
  matchesRecommendation: boolean | null
}

function normalizeCalendarDate(raw?: string | null): string {
  if (typeof raw !== 'string') return ''
  const match = raw.trim().match(/^(\d{4}-\d{2}-\d{2})/)
  return match ? match[1] : ''
}

/**
 * Resolves the displayed (new, old) pairing and effective-date recommendation for
 * a Supersede Candidate. When both Documents have distinct effective dates, the
 * strictly later effective date is recommended as the newer Document and used as
 * the default top slot on pending `new_version` candidates (even for legacy rows
 * saved before metadata extraction completed). An explicit user swap override
 * always takes precedence for display and resolution.
 */
export function resolveSupersedeCandidatePair(
  candidate: SupersedeCandidate,
  userSwappedOverride?: boolean,
): ResolvedSupersedePair {
  const storedNewDate = normalizeCalendarDate(candidate.new_effective_date)
  const storedOldDate = normalizeCalendarDate(candidate.old_effective_date)
  const storedNewTitle = candidate.new_title?.trim() || candidate.new_knowledge_id
  const storedOldTitle = candidate.old_title?.trim() || candidate.old_knowledge_id
  const storedNewDocNumber = candidate.new_doc_number?.trim() || ''
  const storedOldDocNumber = candidate.old_doc_number?.trim() || ''

  let recommendedNewKnowledgeId: string | null = null
  if (!isDuplicateCandidate(candidate)) {
    const serverRec = candidate.recommended_new_knowledge_id?.trim()
    if (serverRec === candidate.new_knowledge_id || serverRec === candidate.old_knowledge_id) {
      recommendedNewKnowledgeId = serverRec
    } else if (storedNewDate && storedOldDate && storedNewDate !== storedOldDate) {
      recommendedNewKnowledgeId =
        storedNewDate > storedOldDate ? candidate.new_knowledge_id : candidate.old_knowledge_id
    }
  }

  const defaultSwapped =
    !isDuplicateCandidate(candidate) &&
    candidate.state === 'pending' &&
    recommendedNewKnowledgeId === candidate.old_knowledge_id

  const isSwappedFromStored = isDuplicateCandidate(candidate)
    ? false
    : typeof userSwappedOverride === 'boolean'
      ? userSwappedOverride
      : defaultSwapped

  const newKnowledgeId = isSwappedFromStored
    ? candidate.old_knowledge_id
    : candidate.new_knowledge_id
  const oldKnowledgeId = isSwappedFromStored
    ? candidate.new_knowledge_id
    : candidate.old_knowledge_id

  return {
    newKnowledgeId,
    oldKnowledgeId,
    newTitle: isSwappedFromStored ? storedOldTitle : storedNewTitle,
    oldTitle: isSwappedFromStored ? storedNewTitle : storedOldTitle,
    newDocNumber: isSwappedFromStored ? storedOldDocNumber : storedNewDocNumber,
    oldDocNumber: isSwappedFromStored ? storedNewDocNumber : storedOldDocNumber,
    newEffectiveDate: isSwappedFromStored ? storedOldDate : storedNewDate,
    oldEffectiveDate: isSwappedFromStored ? storedNewDate : storedOldDate,
    recommendedNewKnowledgeId,
    isSwappedFromStored,
    autoRecommendedSwapped:
      isSwappedFromStored && defaultSwapped && typeof userSwappedOverride !== 'boolean',
    matchesRecommendation:
      recommendedNewKnowledgeId === null ? null : newKnowledgeId === recommendedNewKnowledgeId,
  }
}

export function canResolveSupersedeCandidates(
  role?: string | null,
  fallbackCanEdit = false,
): boolean {
  if (role === 'space_admin' || role === 'editor') return true
  if (role === 'contributor' || role === 'viewer') return false
  return Boolean(fallbackCanEdit)
}
