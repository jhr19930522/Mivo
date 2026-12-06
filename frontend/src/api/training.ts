import { del, get, getDown, patch, post, postUpload, put } from '../utils/request'

export type TrainingSampleOrigin = 'synthetic' | 'correction'
export type TrainingSampleState = 'active' | 'rejected'
export type GoldenItemOrigin = 'manual' | 'correction'
export type ModelRole = 'reranker'
export type ModelVersionState = 'uploaded' | 'evaluating' | 'rejected' | 'active' | 'retired'

export interface ClauseRef {
  knowledge_id: string
  clause_key: string
  title?: string
}

export interface TrainingNegative {
  knowledge_id: string
  clause_key: string
  text: string
  origin?: string
}

export interface CitationCorrection {
  id: string
  tenant_id?: number
  session_id?: string
  message_id?: string
  query: string
  wrong_knowledge_id?: string
  wrong_clause_key?: string
  correct_knowledge_id?: string
  correct_clause_key?: string
  is_trap_candidate: boolean
  corrected_by?: string
  created_at: string
}

export interface CreateCitationCorrectionRequest {
  session_id?: string
  message_id?: string
  query: string
  wrong_knowledge_id: string
  wrong_clause_key: string
  correct_knowledge_id?: string
  correct_clause_key?: string
  is_trap_candidate?: boolean
}

export interface CreateCitationCorrectionResult {
  correction: CitationCorrection
  training_sample_id?: string
}

export interface TrainingStats {
  total_samples: number
  active_samples: number
  rejected_samples: number
  synthetic_samples: number
  correction_samples: number
  golden_count: number
  trap_count: number
}

export interface TrainingConfig {
  teacher_model_id: string
  reranker_active_version: string
  reranker_candidate_version?: string | null
  stats: TrainingStats
}

export interface UpdateTrainingConfigRequest {
  teacher_model_id: string
}

export interface TriggerSynthesisRequest {
  knowledge_base_id?: string
  knowledge_id?: string
  max_clauses?: number
}

export interface TriggerSynthesisResult {
  queued_clauses: number
}

export interface TrainingSample {
  id: string
  tenant_id?: number
  query: string
  positive_knowledge_id: string
  positive_clause_key: string
  positive_text: string
  negatives: TrainingNegative[]
  origin: TrainingSampleOrigin
  correction_id?: string | null
  teacher_model_id?: string | null
  state: TrainingSampleState
  rejected_by?: string | null
  last_export_id?: string | null
  created_at: string
}

export interface ListTrainingSamplesParams {
  origin?: TrainingSampleOrigin | ''
  state?: TrainingSampleState | ''
  page?: number
  page_size?: number
}

export interface TrainingSampleListResponse {
  success: boolean
  data: TrainingSample[]
  total: number
}

export interface GoldenItem {
  id: string
  tenant_id?: number
  query: string
  expected: ClauseRef[]
  distractors: ClauseRef[]
  is_trap: boolean
  origin: GoldenItemOrigin
  created_by?: string
  created_at: string
}

export interface GoldenItemInput {
  query: string
  expected: ClauseRef[]
  distractors?: ClauseRef[]
  is_trap: boolean
  origin?: GoldenItemOrigin
}

export interface TrainingExport {
  id: string
  created_by?: string
  sample_count: number
  manifest?: Record<string, unknown>
  object_path?: string
  created_at: string
}

export interface ModelEvalItemResult {
  golden_item_id: string
  query: string
  is_trap: boolean
  active_rank: number
  candidate_rank: number
  active_hit5: boolean
  candidate_hit5: boolean
  regressed: boolean
  notes?: string
}

export interface ModelEvalReport {
  active_version: string
  candidate_version: string
  active_mrr10: number
  candidate_mrr10: number
  active_recall5: number
  candidate_recall5: number
  total_items: number
  trap_total: number
  trap_regressions: number
  gate_passed: boolean
  failure_reasons: string[]
  item_results?: ModelEvalItemResult[]
  evaluated_at: string
}

export interface ModelVersion {
  id: string
  model_role: ModelRole
  version: string
  sha256: string
  export_id?: string | null
  state: ModelVersionState
  eval_report?: ModelEvalReport | null
  activated_at?: string | null
  created_by?: string
  created_at: string
}

export interface UploadModelVersionPayload {
  file: File | Blob
  version: string
  sha256: string
  export_id?: string
}

export interface TrainingApiResponse<T> {
  success: boolean
  data: T
}

export async function createCitationCorrection(payload: CreateCitationCorrectionRequest) {
  return post<TrainingApiResponse<CreateCitationCorrectionResult>>(
    '/api/v1/citation-corrections',
    payload,
  )
}

export async function getTrainingConfig() {
  return get<TrainingApiResponse<TrainingConfig>>('/api/v1/training/config')
}

export async function updateTrainingConfig(payload: UpdateTrainingConfigRequest) {
  return put<TrainingApiResponse<TrainingConfig>>('/api/v1/training/config', payload)
}

export async function triggerTrainingSynthesis(payload: TriggerSynthesisRequest = {}) {
  return post<TrainingApiResponse<TriggerSynthesisResult>>(
    '/api/v1/training/synthesize',
    payload,
  )
}

export async function listTrainingSamples(params: ListTrainingSamplesParams = {}) {
  const query = new URLSearchParams()
  if (params.origin) {
    query.set('origin', params.origin)
  }
  if (params.state) {
    query.set('state', params.state)
  }
  query.set('page', String(params.page ?? 1))
  query.set('page_size', String(params.page_size ?? 20))
  return get<TrainingSampleListResponse>(`/api/v1/training/samples?${query.toString()}`)
}

export async function updateTrainingSampleState(id: string, state: TrainingSampleState) {
  return patch<TrainingApiResponse<TrainingSample>>(
    `/api/v1/training/samples/${encodeURIComponent(id)}`,
    { state },
  )
}

export async function listGoldenItems(trapOnly = false) {
  const query = new URLSearchParams()
  query.set('trap_only', trapOnly ? 'true' : 'false')
  return get<TrainingApiResponse<GoldenItem[]>>(
    `/api/v1/training/golden-items?${query.toString()}`,
  )
}

export async function createGoldenItem(payload: GoldenItemInput) {
  return post<TrainingApiResponse<GoldenItem>>('/api/v1/training/golden-items', payload)
}

export async function updateGoldenItem(id: string, payload: GoldenItemInput) {
  return put<TrainingApiResponse<GoldenItem>>(
    `/api/v1/training/golden-items/${encodeURIComponent(id)}`,
    payload,
  )
}

export async function deleteGoldenItem(id: string) {
  return del<{ success: boolean }>(
    `/api/v1/training/golden-items/${encodeURIComponent(id)}`,
  )
}

export async function listTrainingExports() {
  return get<TrainingApiResponse<TrainingExport[]>>('/api/v1/training/exports')
}

const TRAINING_EXPORT_TIMEOUT_MS = 300_000
const MODEL_LIFECYCLE_TIMEOUT_MS = 600_000

export async function createTrainingExport() {
  return post<TrainingApiResponse<TrainingExport>>(
    '/api/v1/training/exports',
    {},
    { timeout: TRAINING_EXPORT_TIMEOUT_MS },
  )
}

export function getTrainingExportDownloadUrl(exportId: string, baseUrl = ''): string {
  const prefix = String(baseUrl || '').replace(/\/+$/, '')
  return `${prefix}/api/v1/training/exports/${encodeURIComponent(exportId)}/download`
}

export async function downloadTrainingExport(exportId: string): Promise<Blob> {
  return getDown(getTrainingExportDownloadUrl(exportId))
}

export async function listModelVersions() {
  return get<TrainingApiResponse<ModelVersion[]>>('/api/v1/training/models')
}

export async function uploadModelVersion(
  payload: UploadModelVersionPayload,
  onUploadProgress?: (progressEvent: unknown) => void,
) {
  const form = new FormData()
  form.append('file', payload.file)
  form.append('version', payload.version)
  form.append('sha256', payload.sha256)
  if (payload.export_id) {
    form.append('export_id', payload.export_id)
  }
  return postUpload(
    '/api/v1/training/models',
    form,
    onUploadProgress,
  ) as Promise<TrainingApiResponse<ModelVersion>>
}

export async function evaluateModelVersion(id: string) {
  return post<TrainingApiResponse<ModelVersion>>(
    `/api/v1/training/models/${encodeURIComponent(id)}/evaluate`,
    {},
    { timeout: MODEL_LIFECYCLE_TIMEOUT_MS },
  )
}

export async function activateModelVersion(id: string) {
  return post<TrainingApiResponse<ModelVersion>>(
    `/api/v1/training/models/${encodeURIComponent(id)}/activate`,
    {},
    { timeout: MODEL_LIFECYCLE_TIMEOUT_MS },
  )
}

export async function rollbackModelVersion(id: string) {
  return post<TrainingApiResponse<ModelVersion>>(
    `/api/v1/training/models/${encodeURIComponent(id)}/rollback`,
    {},
    { timeout: MODEL_LIFECYCLE_TIMEOUT_MS },
  )
}
