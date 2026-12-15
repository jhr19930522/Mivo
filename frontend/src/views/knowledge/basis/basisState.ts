import type {
  BasisSatisfaction,
  BasisSegment,
  DocumentBasisSummary,
  ItemMapping,
  MappingMethod,
  ReportingBasisRole,
  ReportingBasisTreeNode,
  ReportingBasisTreeTable,
  ReportingItem,
  ReportingSystemCode,
} from '../../../api/basis'

export const REPORTING_SYSTEM_CODES: readonly ReportingSystemCode[] = [
  'east',
  'one_table',
  'r1104',
  'fin_base_data',
  'pboc_central',
] as const

export const MAPPING_METHODS: readonly MappingMethod[] = [
  'direct',
  'derived',
  'fixed',
  'manual',
  'formula',
  'none',
] as const

export const BASIS_SATISFACTIONS: readonly BasisSatisfaction[] = [
  'full',
  'partial',
  'none',
  'pending',
] as const

const SYSTEM_CODE_META: Record<ReportingSystemCode, { fallback: string; labelKey: string }> = {
  east: { fallback: 'EAST', labelKey: 'basis.systems.east' },
  one_table: { fallback: '一表通', labelKey: 'basis.systems.one_table' },
  r1104: { fallback: '1104', labelKey: 'basis.systems.r1104' },
  fin_base_data: { fallback: '金融基础数据', labelKey: 'basis.systems.fin_base_data' },
  pboc_central: { fallback: '人行大集中', labelKey: 'basis.systems.pboc_central' },
}

const MAPPING_METHOD_META: Record<MappingMethod, { labelKey: string }> = {
  direct: { labelKey: 'basis.mappingMethod.direct' },
  derived: { labelKey: 'basis.mappingMethod.derived' },
  fixed: { labelKey: 'basis.mappingMethod.fixed' },
  manual: { labelKey: 'basis.mappingMethod.manual' },
  formula: { labelKey: 'basis.mappingMethod.formula' },
  none: { labelKey: 'basis.mappingMethod.none' },
}

const MAPPING_METHOD_UNSET_META = { labelKey: 'basis.mappingMethod.unset' } as const

function normalizeRole(role?: string | null): string {
  return typeof role === 'string' ? role.trim().toLowerCase() : ''
}

export function normalizeReportingBasisRole(role?: string | null): ReportingBasisRole | '' {
  const normalized = normalizeRole(role)
  if (normalized === 'standard' || normalized === 'bank') {
    return normalized
  }
  return ''
}

export function canViewBasis(role?: string | null, isSystemAdmin = false): boolean {
  if (isSystemAdmin) return true
  const r = normalizeRole(role)
  return r === 'viewer' || r === 'contributor' || r === 'editor' || r === 'space_admin'
}

export function canEditBasisDraft(role?: string | null, isSystemAdmin = false): boolean {
  if (isSystemAdmin) return true
  const r = normalizeRole(role)
  return r === 'contributor' || r === 'editor' || r === 'space_admin'
}

export function canPublishBasis(role?: string | null, isSystemAdmin = false): boolean {
  if (isSystemAdmin) return true
  const r = normalizeRole(role)
  return r === 'editor' || r === 'space_admin'
}

export function canManageSourceBank(role?: string | null, isSystemAdmin = false): boolean {
  if (isSystemAdmin) return true
  return normalizeRole(role) === 'space_admin'
}

export interface BasisMatrixRow {
  id: string
  item: ReportingItem
  cellsBySegmentId: Record<string, ItemMapping | undefined>
  mappedCount: number
  hasOpenQuestion: boolean
}

export interface BasisMatrixSummary {
  totalItems: number
  totalSegments: number
  totalCells: number
  mappedCells: number
  unmappedCells: number
  full: number
  partial: number
  none: number
  pending: number
  openQuestions: number
}

export interface BuiltBasisMatrix {
  rows: BasisMatrixRow[]
  mappingLookup: Map<string, Map<string, ItemMapping>>
  summary: BasisMatrixSummary
}

export function buildBasisMatrixRows(
  items: readonly ReportingItem[] | null | undefined,
  segments: readonly BasisSegment[] | null | undefined,
  mappings: readonly ItemMapping[] | null | undefined,
): BuiltBasisMatrix {
  const safeItems = Array.isArray(items) ? items : []
  const safeSegments = Array.isArray(segments) ? segments : []
  const safeMappings = Array.isArray(mappings) ? mappings : []

  const segmentIdSet = new Set<string>(safeSegments.map((s) => s.id))
  const itemIdSet = new Set<string>(safeItems.map((it) => it.id))
  const mappingLookup = new Map<string, Map<string, ItemMapping>>()

  for (const mapping of safeMappings) {
    if (!mapping || !mapping.reporting_item_id || !mapping.segment_id) continue
    let bySeg = mappingLookup.get(mapping.reporting_item_id)
    if (!bySeg) {
      bySeg = new Map<string, ItemMapping>()
      mappingLookup.set(mapping.reporting_item_id, bySeg)
    }
    bySeg.set(mapping.segment_id, mapping)
  }

  let mappedCells = 0
  let full = 0
  let partial = 0
  let none = 0
  let pending = 0
  let openQuestions = 0

  const rows: BasisMatrixRow[] = safeItems.map((item) => {
    const bySeg = mappingLookup.get(item.id)
    const cellsBySegmentId: Record<string, ItemMapping | undefined> = {}
    let mappedCount = 0
    let hasOpenQuestion = false

    for (const seg of safeSegments) {
      const m = bySeg?.get(seg.id)
      if (!m) continue
      cellsBySegmentId[seg.id] = m
      mappedCount += 1
      mappedCells += 1
      switch (m.satisfaction) {
        case 'full':
          full += 1
          break
        case 'partial':
          partial += 1
          break
        case 'none':
          none += 1
          break
        case 'pending':
          pending += 1
          break
      }
      if (m.open_question && m.open_question.trim().length > 0) {
        hasOpenQuestion = true
        openQuestions += 1
      }
    }

    return {
      id: item.id,
      item,
      cellsBySegmentId,
      mappedCount,
      hasOpenQuestion,
    }
  })

  // Guard against mappings whose item or segment is absent from safeItems/safeSegments:
  // only matrix cells count toward mappedCells and satisfaction counters.
  void itemIdSet
  void segmentIdSet

  const totalCells = safeItems.length * safeSegments.length
  return {
    rows,
    mappingLookup,
    summary: {
      totalItems: safeItems.length,
      totalSegments: safeSegments.length,
      totalCells,
      mappedCells,
      unmappedCells: Math.max(0, totalCells - mappedCells),
      full,
      partial,
      none,
      pending,
      openQuestions,
    },
  }
}

export function getReportingSystemFallbackLabel(code?: ReportingSystemCode | string | null): string {
  if (!code) return ''
  return SYSTEM_CODE_META[code as ReportingSystemCode]?.fallback ?? String(code)
}

export function resolveSystemCodeLabelKey(code?: ReportingSystemCode | string | null): string {
  if (!code) return ''
  return SYSTEM_CODE_META[code as ReportingSystemCode]?.labelKey ?? ''
}

export function filterBasisTree(
  tree: readonly ReportingBasisTreeNode[] | null | undefined,
  keyword?: string | null,
): ReportingBasisTreeNode[] {
  const safeTree = Array.isArray(tree) ? tree : []
  const query = typeof keyword === 'string' ? keyword.trim().toLowerCase() : ''
  if (!query) {
    return safeTree.map((node) => ({
      version: node.version,
      tables: [...(node.tables ?? [])],
    }))
  }

  const out: ReportingBasisTreeNode[] = []
  for (const node of safeTree) {
    if (!node?.version) continue
    const systemFallback = getReportingSystemFallbackLabel(node.version.system_code).toLowerCase()
    const versionHaystack = [
      node.version.version_label,
      node.version.system_code,
      systemFallback,
    ]
      .filter(Boolean)
      .join(' ')
      .toLowerCase()

    const tables = node.tables ?? []
    if (versionHaystack.includes(query)) {
      out.push({
        version: node.version,
        tables: [...tables],
      })
      continue
    }

    const matchedTables = tables.filter((entry: ReportingBasisTreeTable) => {
      const tbl = entry?.table
      if (!tbl) return false
      const haystack = [
        tbl.name,
        tbl.code,
        tbl.collection_scope,
        tbl.load_type,
        tbl.frequency,
      ]
        .filter(Boolean)
        .join(' ')
        .toLowerCase()
      return haystack.includes(query)
    })

    if (matchedTables.length > 0) {
      out.push({
        version: node.version,
        tables: matchedTables,
      })
    }
  }
  return out
}

export interface FormattedDocumentBasisBadge {
  versionLabel: string
  tableCount: number
  itemCount: number
  pendingVerification: boolean
  text: string
}

export function formatDocumentBasisBadge(
  summary?: DocumentBasisSummary | null,
  units?: { tableUnit?: string; itemUnit?: string },
): FormattedDocumentBasisBadge | null {
  if (!summary) return null
  const tableCount = Number.isFinite(summary.table_count) ? Math.max(0, summary.table_count) : 0
  const itemCount = Number.isFinite(summary.item_count) ? Math.max(0, summary.item_count) : 0
  const versionLabel =
    summary.version_label?.trim() || getReportingSystemFallbackLabel(summary.system_code)

  if (!versionLabel && tableCount === 0 && itemCount === 0) {
    return null
  }

  const tableUnit = units?.tableUnit ?? '表'
  const itemUnit = units?.itemUnit ?? '项'
  const countsPart = `${tableCount} ${tableUnit} / ${itemCount} ${itemUnit}`
  const text = versionLabel ? `${versionLabel} · ${countsPart}` : countsPart

  return {
    versionLabel,
    tableCount,
    itemCount,
    pendingVerification: Boolean(summary.pending_verification),
    text,
  }
}

export type SatisfactionTone = 'success' | 'warning' | 'danger' | 'neutral'

export interface SatisfactionToneSpec {
  status: BasisSatisfaction | 'unset'
  tone: SatisfactionTone
  labelKey: string
}

export function resolveSatisfactionTone(
  satisfaction?: BasisSatisfaction | string | null,
): SatisfactionToneSpec {
  switch (satisfaction) {
    case 'full':
      return { status: 'full', tone: 'success', labelKey: 'basis.satisfaction.full' }
    case 'partial':
      return { status: 'partial', tone: 'warning', labelKey: 'basis.satisfaction.partial' }
    case 'none':
      return { status: 'none', tone: 'danger', labelKey: 'basis.satisfaction.none' }
    case 'pending':
      return { status: 'pending', tone: 'neutral', labelKey: 'basis.satisfaction.pending' }
    default:
      return { status: 'unset', tone: 'neutral', labelKey: 'basis.satisfaction.unset' }
  }
}

export function resolveMappingMethodLabelKey(
  method?: MappingMethod | string | null,
): string {
  if (method && method in MAPPING_METHOD_META) {
    return MAPPING_METHOD_META[method as MappingMethod].labelKey
  }
  return MAPPING_METHOD_UNSET_META.labelKey
}

export type PublishValidationErrorCode =
  | 'effective_from_required'
  | 'effective_from_invalid'
  | 'change_note_required'

export interface PublishValidationResult {
  valid: boolean
  effectiveFrom: string
  changeNote: string
  errors: PublishValidationErrorCode[]
}

const ISO_DATE_RE = /^(\d{4})-(\d{2})-(\d{2})$/

export function isValidCalendarDate(raw: string): boolean {
  const match = raw.match(ISO_DATE_RE)
  if (!match) return false
  const year = Number(match[1])
  const month = Number(match[2])
  const day = Number(match[3])
  if (month < 1 || month > 12 || day < 1 || day > 31) return false
  const dt = new Date(Date.UTC(year, month - 1, day))
  return (
    dt.getUTCFullYear() === year &&
    dt.getUTCMonth() === month - 1 &&
    dt.getUTCDate() === day
  )
}

export function validatePublishInput(
  effectiveFrom?: string | null,
  changeNote?: string | null,
): PublishValidationResult {
  const trimmedDate = typeof effectiveFrom === 'string' ? effectiveFrom.trim() : ''
  const trimmedNote = typeof changeNote === 'string' ? changeNote.trim() : ''
  const errors: PublishValidationErrorCode[] = []

  if (!trimmedDate) {
    errors.push('effective_from_required')
  } else if (!isValidCalendarDate(trimmedDate)) {
    errors.push('effective_from_invalid')
  }

  if (!trimmedNote) {
    errors.push('change_note_required')
  }

  return {
    valid: errors.length === 0,
    effectiveFrom: trimmedDate,
    changeNote: trimmedNote,
    errors,
  }
}

const TERM_SPLIT_RE = /[\r\n,，;；、]+/

export function mergeCustomDeidentifyTerms(
  existing: readonly string[] | null | undefined,
  rawInput?: string | null,
): string[] {
  const result: string[] = []
  const seenLower = new Set<string>()

  const pushTerm = (candidate: string) => {
    const trimmed = candidate.trim()
    if (!trimmed) return
    const key = trimmed.toLowerCase()
    if (seenLower.has(key)) return
    seenLower.add(key)
    result.push(trimmed)
  }

  if (Array.isArray(existing)) {
    for (const item of existing) {
      if (typeof item === 'string') pushTerm(item)
    }
  }

  if (typeof rawInput === 'string' && rawInput.trim()) {
    for (const token of rawInput.split(TERM_SPLIT_RE)) {
      pushTerm(token)
    }
  }

  return result
}

export function formatBasisDate(raw?: string | null): string {
  if (typeof raw !== 'string') return ''
  const match = raw.trim().match(/^(\d{4}-\d{2}-\d{2})/)
  return match ? match[1] : ''
}

export function formatBasisEffectiveRange(
  from?: string | null,
  to?: string | null,
  presentLabel = '...',
): string {
  const start = formatBasisDate(from)
  const end = formatBasisDate(to)
  if (!start && !end) return ''
  if (start && end) return `${start} ~ ${end}`
  if (start) return `${start} ~ ${presentLabel}`
  return `~ ${end}`
}
