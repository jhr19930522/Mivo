import type {
  ClauseRef,
  GoldenItemInput,
  GoldenItemOrigin,
  ModelEvalReport,
  ModelVersion,
  ModelVersionState,
  TrainingSample,
  TriggerSynthesisRequest,
} from '../../../api/training'

export type TrainingConsoleTab = 'overview' | 'samples' | 'golden' | 'models'

export const SHA256_HEX_RE = /^[a-f0-9]{64}$/i
export const MODEL_VERSION_RE = /^[a-zA-Z0-9._-]{1,64}$/
export const MAX_CLIENT_SHA256_BYTES = 128 * 1024 * 1024

export function shouldAutoHashModelArchive(file: Pick<Blob, 'size'> | null | undefined): boolean {
  if (!file) return false
  return Number.isFinite(file.size) && file.size >= 0 && file.size <= MAX_CLIENT_SHA256_BYTES
}

export interface SynthesisFormValues {
  knowledgeBaseId: string
  knowledgeId: string
  maxClauses: string | number
}

export interface SynthesisValidationResult {
  valid: boolean
  errorKey?: string
  payload?: TriggerSynthesisRequest
}

export interface ClauseRefFormRow {
  knowledge_id: string
  clause_key: string
  title: string
}

export interface GoldenItemFormValues {
  query: string
  isTrap: boolean
  origin: GoldenItemOrigin
  expected: ClauseRefFormRow[]
  distractors: ClauseRefFormRow[]
}

export interface GoldenItemValidationResult {
  valid: boolean
  errorKey?: string
  payload?: GoldenItemInput
}

export interface ModelUploadFormValues {
  file: File | Blob | null
  version: string
  sha256: string
  exportId: string
}

export interface ModelUploadValidationResult {
  valid: boolean
  errorKey?: string
  payload?: {
    file: File | Blob
    version: string
    sha256: string
    export_id?: string
  }
}

export interface EvalMetricDelta {
  delta: number
  formatted: string
  direction: 'up' | 'down' | 'flat'
}

export function createEmptyClauseRefRow(): ClauseRefFormRow {
  return { knowledge_id: '', clause_key: '', title: '' }
}

export function toClauseRefRows(items: ClauseRef[] | null | undefined, ensureOne = false): ClauseRefFormRow[] {
  const rows = Array.isArray(items)
    ? items.map((item) => ({
        knowledge_id: String(item?.knowledge_id || ''),
        clause_key: String(item?.clause_key || ''),
        title: String(item?.title || ''),
      }))
    : []
  if (rows.length === 0 && ensureOne) {
    return [createEmptyClauseRefRow()]
  }
  return rows
}

export function validateSynthesisForm(values: SynthesisFormValues): SynthesisValidationResult {
  const payload: TriggerSynthesisRequest = {}
  const kbId = String(values.knowledgeBaseId || '').trim()
  const knowledgeId = String(values.knowledgeId || '').trim()
  if (kbId) payload.knowledge_base_id = kbId
  if (knowledgeId) payload.knowledge_id = knowledgeId

  const rawMax = String(values.maxClauses ?? '').trim()
  if (rawMax) {
    const parsed = Number(rawMax)
    if (!Number.isInteger(parsed) || parsed < 1 || parsed > 5000) {
      return { valid: false, errorKey: 'regulationTraining.errors.invalidMaxClauses' }
    }
    payload.max_clauses = parsed
  }

  return { valid: true, payload }
}

function normalizeClauseRows(
  rows: ClauseRefFormRow[],
): { valid: boolean; items: ClauseRef[] } {
  const items: ClauseRef[] = []
  for (const row of rows) {
    const knowledgeId = String(row?.knowledge_id || '').trim()
    const clauseKey = String(row?.clause_key || '').trim()
    const title = String(row?.title || '').trim()
    if (!knowledgeId && !clauseKey && !title) continue
    if (!knowledgeId || !clauseKey) {
      return { valid: false, items: [] }
    }
    items.push({
      knowledge_id: knowledgeId,
      clause_key: clauseKey,
      ...(title ? { title } : {}),
    })
  }
  return { valid: true, items }
}

export function validateGoldenItemForm(values: GoldenItemFormValues): GoldenItemValidationResult {
  const query = String(values.query || '').trim()
  if (!query) {
    return { valid: false, errorKey: 'regulationTraining.errors.goldenQueryRequired' }
  }

  const expectedResult = normalizeClauseRows(values.expected || [])
  if (!expectedResult.valid) {
    return { valid: false, errorKey: 'regulationTraining.errors.clauseRowIncomplete' }
  }
  if (expectedResult.items.length === 0) {
    return { valid: false, errorKey: 'regulationTraining.errors.goldenExpectedRequired' }
  }

  const distractorsResult = normalizeClauseRows(values.distractors || [])
  if (!distractorsResult.valid) {
    return { valid: false, errorKey: 'regulationTraining.errors.clauseRowIncomplete' }
  }

  return {
    valid: true,
    payload: {
      query,
      expected: expectedResult.items,
      distractors: distractorsResult.items,
      is_trap: Boolean(values.isTrap),
      origin: values.origin === 'correction' ? 'correction' : 'manual',
    },
  }
}

export function validateModelUploadForm(values: ModelUploadFormValues): ModelUploadValidationResult {
  if (!values.file) {
    return { valid: false, errorKey: 'regulationTraining.errors.modelFileRequired' }
  }
  const version = String(values.version || '').trim()
  if (!MODEL_VERSION_RE.test(version)) {
    return { valid: false, errorKey: 'regulationTraining.errors.invalidModelVersion' }
  }
  const sha256 = String(values.sha256 || '').trim().toLowerCase()
  if (!SHA256_HEX_RE.test(sha256)) {
    return { valid: false, errorKey: 'regulationTraining.errors.invalidSha256' }
  }
  const exportId = String(values.exportId || '').trim()
  return {
    valid: true,
    payload: {
      file: values.file,
      version,
      sha256,
      ...(exportId ? { export_id: exportId } : {}),
    },
  }
}

export function formatEvalMetric(value: number | null | undefined): string {
  if (typeof value !== 'number' || !Number.isFinite(value)) return '—'
  return value.toFixed(4)
}

export function computeEvalDelta(active: number, candidate: number): EvalMetricDelta {
  if (!Number.isFinite(active) || !Number.isFinite(candidate)) {
    return { delta: 0, formatted: '—', direction: 'flat' }
  }
  const delta = candidate - active
  if (Math.abs(delta) < 1e-9) {
    return { delta: 0, formatted: '0.0000', direction: 'flat' }
  }
  const sign = delta > 0 ? '+' : ''
  return {
    delta,
    formatted: `${sign}${delta.toFixed(4)}`,
    direction: delta > 0 ? 'up' : 'down',
  }
}

export function isTrapZeroRegression(report: ModelEvalReport | null | undefined): boolean {
  if (!report) return false
  return Number(report.trap_regressions || 0) === 0
}

export function canEvaluateModel(model: Pick<ModelVersion, 'state'>): boolean {
  return model.state === 'uploaded' || model.state === 'rejected'
}

export function canActivateModel(model: Pick<ModelVersion, 'state' | 'eval_report'>): boolean {
  return (
    model.state !== 'active' &&
    model.state !== 'evaluating' &&
    model.eval_report?.gate_passed === true
  )
}

export function canRollbackModel(model: Pick<ModelVersion, 'state'>): boolean {
  return model.state === 'retired'
}

export function modelStateTheme(
  state: ModelVersionState | string,
): 'success' | 'primary' | 'warning' | 'danger' | 'default' {
  switch (state) {
    case 'active':
      return 'success'
    case 'evaluating':
      return 'primary'
    case 'uploaded':
      return 'warning'
    case 'rejected':
      return 'danger'
    default:
      return 'default'
  }
}

export function formatSampleNegativesCount(sample: Pick<TrainingSample, 'negatives'>): number {
  return Array.isArray(sample.negatives) ? sample.negatives.length : 0
}

export function shortenSha256(sha: string | null | undefined): string {
  const clean = String(sha || '').trim()
  if (clean.length <= 16) return clean || '—'
  return `${clean.slice(0, 10)}…${clean.slice(-6)}`
}

export function formatDateTimeCompact(value: string | null | undefined): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return String(value)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}
