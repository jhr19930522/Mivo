import { get, patch, post } from '../utils/request'

export type EffectivenessStatus =
  | 'effective'
  | 'partially_amended'
  | 'repealed'
  | 'not_yet_effective'

export type EffectivenessSource = 'default' | 'date_rule' | 'manual'

export type RegulationMetaSource = Record<string, 'ai' | 'manual'>

export type RegulationConfig = {
  enabled: boolean
}

export type RegulationFilter = {
  include_repealed?: boolean
  include_not_yet_effective?: boolean
  doc_numbers?: string[]
  effective_from?: string
  effective_to?: string
  business_lines?: string[]
}

export type RegulationMetadataPatch = {
  doc_number?: string
  issuing_authority?: string
  effective_date?: string | null
  effectiveness_status?: EffectivenessStatus
  business_lines?: string[]
}

export type RegulationClauseChunk = {
  id: string
  content: string
  context_header?: string
  source_locators?: unknown
}

export type RegulationClauseDetail = {
  id: string
  knowledge_id: string
  knowledge_base_id: string
  clause_key: string
  label: string
  breadcrumb: string
  ordinal: number
  chunks: RegulationClauseChunk[]
}

export type SupersedeCandidate = {
  id: string
  knowledge_base_id: string
  new_knowledge_id: string
  old_knowledge_id: string
  new_title?: string
  old_title?: string
  new_doc_number?: string
  old_doc_number?: string
  new_effective_date?: string
  old_effective_date?: string
  recommended_new_knowledge_id?: string
  recommendation_reason?: 'effective_date' | string
  kind: 'duplicate' | 'new_version'
  title_similarity?: number
  clause_overlap?: number
  state: 'pending' | 'marked_repealed' | 'marked_partial' | 'dismissed'
  created_at: string
}

export type SupersedeResolveAction = 'mark_repealed' | 'mark_partial' | 'dismiss'

export type ResolveSupersedeOptions = {
  oldKnowledgeId?: string
}

export interface RegulationApiResponse<T> {
  success: boolean
  data: T
}

export async function updateKnowledgeRegulationMetadata(
  knowledgeId: string,
  metadataPatch: RegulationMetadataPatch,
) {
  return patch<RegulationApiResponse<Record<string, unknown>>>(
    `/api/v1/knowledge/${encodeURIComponent(knowledgeId)}/regulation-metadata`,
    metadataPatch,
  )
}

export async function listSupersedeCandidates(kbId: string, state = 'pending') {
  const params = new URLSearchParams()
  if (state) {
    params.set('state', state)
  }
  const qs = params.toString()
  return get<RegulationApiResponse<SupersedeCandidate[]>>(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/supersede-candidates${qs ? `?${qs}` : ''}`,
  )
}

export async function resolveSupersedeCandidate(
  candidateId: string,
  action: SupersedeResolveAction,
  options?: ResolveSupersedeOptions,
) {
  const payload: { action: SupersedeResolveAction; old_knowledge_id?: string } = { action }
  const oldKnowledgeId = options?.oldKnowledgeId?.trim()
  if (oldKnowledgeId) {
    payload.old_knowledge_id = oldKnowledgeId
  }
  return post<RegulationApiResponse<SupersedeCandidate>>(
    `/api/v1/supersede-candidates/${encodeURIComponent(candidateId)}/resolve`,
    payload,
  )
}

export async function getRegulationClause(knowledgeId: string, clauseKey: string) {
  return get<RegulationApiResponse<RegulationClauseDetail>>(
    `/api/v1/knowledge/${encodeURIComponent(knowledgeId)}/clauses/${encodeURIComponent(clauseKey)}`,
  )
}
