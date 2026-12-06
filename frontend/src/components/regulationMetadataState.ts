import type {
  EffectivenessSource,
  EffectivenessStatus,
  RegulationMetadataPatch,
  RegulationMetaSource,
} from '../api/regulation'
import {
  EFFECTIVENESS_STATUS_ORDER,
  isEffectivenessStatus,
  normalizeBusinessLineList,
} from '../views/knowledge/regulationDisplay'

export type RegulationFieldKey =
  | 'doc_number'
  | 'issuing_authority'
  | 'effective_date'
  | 'effectiveness_status'
  | 'business_lines'

export interface RegulationMetadataSnapshot {
  doc_number?: string
  issuing_authority?: string
  effective_date?: string | null
  effectiveness_status?: EffectivenessStatus | null
  effectiveness_source?: EffectivenessSource | null
  business_lines?: string[]
  regulation_meta_source?: RegulationMetaSource
}

export interface RegulationMetadataDraft {
  doc_number: string
  issuing_authority: string
  effective_date: string
  effectiveness_status: EffectivenessStatus | ''
  business_lines: string[]
}

export { EFFECTIVENESS_STATUS_ORDER }

export function normalizeEffectiveDate(value?: string | null): string {
  if (typeof value !== 'string') return ''
  const trimmed = value.trim()
  if (!trimmed) return ''
  const match = trimmed.match(/^(\d{4}-\d{2}-\d{2})/)
  return match ? match[1] : ''
}

export function normalizeBusinessLines(lines?: readonly string[] | null): string[] {
  return normalizeBusinessLineList(lines)
}

export function hasRegulationMetadata(meta?: RegulationMetadataSnapshot | null): boolean {
  if (!meta) return false
  if (typeof meta.doc_number === 'string' && meta.doc_number.trim() !== '') return true
  if (typeof meta.issuing_authority === 'string' && meta.issuing_authority.trim() !== '') return true
  if (normalizeEffectiveDate(meta.effective_date) !== '') return true
  if (isEffectivenessStatus(meta.effectiveness_status)) return true
  if (normalizeBusinessLines(meta.business_lines).length > 0) return true
  return false
}

export function shouldShowRegulationPanel(
  isRegulationSpace: boolean,
  meta?: RegulationMetadataSnapshot | null,
): boolean {
  return Boolean(isRegulationSpace) || hasRegulationMetadata(meta)
}

export function createRegulationMetadataDraft(
  meta?: RegulationMetadataSnapshot | null,
): RegulationMetadataDraft {
  return {
    doc_number: typeof meta?.doc_number === 'string' ? meta.doc_number.trim() : '',
    issuing_authority:
      typeof meta?.issuing_authority === 'string' ? meta.issuing_authority.trim() : '',
    effective_date: normalizeEffectiveDate(meta?.effective_date),
    effectiveness_status: isEffectivenessStatus(meta?.effectiveness_status)
      ? meta.effectiveness_status
      : '',
    business_lines: normalizeBusinessLines(meta?.business_lines),
  }
}

export function addBusinessLinesFromInput(
  currentLines: readonly string[],
  rawInput: string,
): string[] {
  const tokens = rawInput
    .split(/[\n,，;；]+/)
    .map((item) => item.trim())
    .filter(Boolean)
  if (tokens.length === 0) return normalizeBusinessLines(currentLines)
  return normalizeBusinessLines([...currentLines, ...tokens])
}

export function removeBusinessLine(
  currentLines: readonly string[],
  target: string,
): string[] {
  return currentLines.filter((item) => item !== target)
}

function stringArraysEqual(a: readonly string[], b: readonly string[]): boolean {
  if (a.length !== b.length) return false
  for (let i = 0; i < a.length; i += 1) {
    if (a[i] !== b[i]) return false
  }
  return true
}

export function buildRegulationMetadataPatch(
  initial: RegulationMetadataDraft,
  current: RegulationMetadataDraft,
): RegulationMetadataPatch {
  const patch: RegulationMetadataPatch = {}
  const nextDocNumber = current.doc_number.trim()
  const initDocNumber = initial.doc_number.trim()
  if (nextDocNumber !== initDocNumber) {
    patch.doc_number = nextDocNumber
  }

  const nextAuthority = current.issuing_authority.trim()
  const initAuthority = initial.issuing_authority.trim()
  if (nextAuthority !== initAuthority) {
    patch.issuing_authority = nextAuthority
  }

  const nextDate = normalizeEffectiveDate(current.effective_date)
  const initDate = normalizeEffectiveDate(initial.effective_date)
  if (nextDate !== initDate) {
    patch.effective_date = nextDate === '' ? null : nextDate
  }

  if (
    current.effectiveness_status !== initial.effectiveness_status &&
    isEffectivenessStatus(current.effectiveness_status)
  ) {
    patch.effectiveness_status = current.effectiveness_status
  }

  const nextLines = normalizeBusinessLines(current.business_lines)
  const initLines = normalizeBusinessLines(initial.business_lines)
  if (!stringArraysEqual(nextLines, initLines)) {
    patch.business_lines = nextLines
  }

  return patch
}

export function hasRegulationMetadataChanges(
  initial: RegulationMetadataDraft,
  current: RegulationMetadataDraft,
): boolean {
  return Object.keys(buildRegulationMetadataPatch(initial, current)).length > 0
}

export function resolveFieldProvenance(
  metaSource: RegulationMetaSource | undefined | null,
  field: RegulationFieldKey,
): 'ai' | 'manual' | null {
  const raw = metaSource?.[field]
  if (raw === 'ai' || raw === 'manual') return raw
  return null
}

export function resolveEffectivenessSourceLabelKey(
  source?: EffectivenessSource | string | null,
): string | null {
  switch (source) {
    case 'default':
      return 'knowledgeBase.regulation.effectivenessSourceDefault'
    case 'date_rule':
      return 'knowledgeBase.regulation.effectivenessSourceDateRule'
    case 'manual':
      return 'knowledgeBase.regulation.effectivenessSourceManual'
    default:
      return null
  }
}

export function applyRegulationMetadataUpdate(
  current: RegulationMetadataSnapshot,
  patch: RegulationMetadataPatch,
  responseData?: Record<string, unknown> | null,
): RegulationMetadataSnapshot {
  const nextSource: RegulationMetaSource = { ...(current.regulation_meta_source || {}) }

  const next: RegulationMetadataSnapshot = {
    doc_number: current.doc_number || '',
    issuing_authority: current.issuing_authority || '',
    effective_date: current.effective_date ?? null,
    effectiveness_status: current.effectiveness_status ?? null,
    effectiveness_source: current.effectiveness_source ?? null,
    business_lines: normalizeBusinessLines(current.business_lines),
    regulation_meta_source: nextSource,
  }

  if ('doc_number' in patch) {
    next.doc_number = patch.doc_number ?? ''
    nextSource.doc_number = 'manual'
  }
  if ('issuing_authority' in patch) {
    next.issuing_authority = patch.issuing_authority ?? ''
    nextSource.issuing_authority = 'manual'
  }
  if ('effective_date' in patch) {
    next.effective_date = patch.effective_date ?? null
    nextSource.effective_date = 'manual'
  }
  if ('effectiveness_status' in patch && isEffectivenessStatus(patch.effectiveness_status)) {
    next.effectiveness_status = patch.effectiveness_status
    next.effectiveness_source = 'manual'
    nextSource.effectiveness_status = 'manual'
  }
  if ('business_lines' in patch) {
    next.business_lines = normalizeBusinessLines(patch.business_lines)
    nextSource.business_lines = 'manual'
  }

  if (responseData && typeof responseData === 'object') {
    if (typeof responseData.doc_number === 'string') {
      next.doc_number = responseData.doc_number
    }
    if (typeof responseData.issuing_authority === 'string') {
      next.issuing_authority = responseData.issuing_authority
    }
    if ('effective_date' in responseData) {
      next.effective_date =
        typeof responseData.effective_date === 'string' && responseData.effective_date
          ? responseData.effective_date
          : null
    }
    if ('effectiveness_status' in responseData) {
      next.effectiveness_status = isEffectivenessStatus(responseData.effectiveness_status)
        ? responseData.effectiveness_status
        : null
    }
    if (
      responseData.effectiveness_source === 'default' ||
      responseData.effectiveness_source === 'date_rule' ||
      responseData.effectiveness_source === 'manual'
    ) {
      next.effectiveness_source = responseData.effectiveness_source
    }
    if (Array.isArray(responseData.business_lines)) {
      next.business_lines = normalizeBusinessLines(responseData.business_lines as string[])
    }
    if (
      responseData.regulation_meta_source &&
      typeof responseData.regulation_meta_source === 'object' &&
      !Array.isArray(responseData.regulation_meta_source)
    ) {
      const merged: RegulationMetaSource = {}
      for (const [k, v] of Object.entries(responseData.regulation_meta_source as Record<string, unknown>)) {
        if (v === 'ai' || v === 'manual') merged[k] = v
      }
      next.regulation_meta_source = merged
    }
  }

  return next
}
