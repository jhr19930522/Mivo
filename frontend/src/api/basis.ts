import { del, get, post, postUpload, put } from '../utils/request'

export type ReportingSystemCode =
  | 'east'
  | 'one_table'
  | 'r1104'
  | 'fin_base_data'
  | 'pboc_central'

export type ReportingBasisRole = 'standard' | 'bank'

export interface ReportingBasisConfig {
  role: ReportingBasisRole | ''
}

export type BankBasisStatus = 'draft' | 'published'

export type MappingMethod =
  | 'direct'
  | 'derived'
  | 'fixed'
  | 'manual'
  | 'formula'
  | 'none'

export type BasisSatisfaction = 'full' | 'partial' | 'none' | 'pending'

export type ItemCorrespondenceRelation = 'identical' | 'differs'

export type BasisImportSource = 'upload' | 'knowledge'

export type BasisImportTarget = 'standard' | 'bank'

export type BasisImportJobStatus =
  | 'analyzing'
  | 'awaiting_review'
  | 'applying'
  | 'applied'
  | 'failed'

export interface BasisSourceAnchor {
  knowledge_id?: string
  sheet?: string
  row?: number
  clause_id?: string
  clause_key?: string
}

export interface SourceFieldRef {
  table?: string
  field?: string
  label?: string
}

export interface SpaceSourceBank {
  knowledge_base_id: string
  real_name: string
  aliases: string[]
}

export interface ReportingSystemVersion {
  id: string
  tenant_id?: number
  knowledge_base_id: string
  system_code: ReportingSystemCode
  version_label: string
  effective_from?: string | null
  effective_to?: string | null
  source_knowledge_ids: string[]
  pending_verification: boolean
  created_at?: string
  updated_at?: string
}

export interface ReportingTable {
  id: string
  tenant_id?: number
  knowledge_base_id: string
  system_version_id: string
  code?: string
  name: string
  collection_scope?: string
  regulator_notes?: string
  frequency?: string
  load_type?: string
  enabled_from?: string | null
  disabled_from?: string | null
  seq: number
  source_anchor?: BasisSourceAnchor | null
  created_at?: string
  updated_at?: string
}

export interface ReportingItem {
  id: string
  tenant_id?: number
  knowledge_base_id: string
  table_id: string
  code?: string
  name: string
  name_en?: string
  data_format?: string
  definition?: string
  filling_rule?: string
  code_values?: string
  is_formula: boolean
  formula?: string
  enabled_from?: string | null
  disabled_from?: string | null
  seq: number
  source_anchor?: BasisSourceAnchor | null
  pending_verification: boolean
  created_at?: string
  updated_at?: string
}

export interface ReportingItemCorrespondence {
  id: string
  tenant_id?: number
  knowledge_base_id: string
  from_item_id: string
  to_item_id: string
  from_version_id: string
  to_version_id: string
  relation: ItemCorrespondenceRelation
  diff_note?: string
  source_note?: string
  created_at?: string
  updated_at?: string
}

export interface BankBasis {
  id: string
  tenant_id?: number
  knowledge_base_id: string
  reporting_table_id: string
  version_no: number
  status: BankBasisStatus
  effective_from?: string | null
  effective_to?: string | null
  change_note?: string
  created_by?: string
  published_by?: string | null
  published_at?: string | null
  created_at?: string
  updated_at?: string
}

export interface BasisSegment {
  id: string
  tenant_id?: number
  knowledge_base_id?: string
  bank_basis_id?: string
  seq: number
  name: string
  source_systems?: string
  source_screens?: string
  collection_scope?: string
  filters?: string
  business_rules?: string
  remarks?: string
  tech_main_table?: string
  tech_joins?: string
  tech_conditions?: string
  created_at?: string
  updated_at?: string
}

export interface ItemMapping {
  id: string
  tenant_id?: number
  knowledge_base_id?: string
  segment_id: string
  reporting_item_id: string
  source_system?: string
  screen?: string
  screen_field?: string
  business_rule?: string
  remarks?: string
  mapping_method?: MappingMethod | null
  expression?: string
  source_fields: SourceFieldRef[]
  measure?: string
  dimension_filter?: string
  satisfaction?: BasisSatisfaction | null
  satisfaction_note?: string
  open_question?: string
  created_at?: string
  updated_at?: string
}

export interface BankBasisTableStatus {
  reporting_table_id: string
  latest_published?: BankBasis | null
  has_draft: boolean
  draft_id?: string
  draft_version_no?: number
  published_count: number
}

export interface ReportingBasisTreeTable {
  table: ReportingTable
  bank_basis_status?: BankBasisTableStatus | null
  segment_count?: number
}

export interface ReportingBasisTreeNode {
  version: ReportingSystemVersion
  tables: ReportingBasisTreeTable[]
}

export interface ReportingBasisTableMatrix {
  version?: ReportingSystemVersion | null
  table: ReportingTable
  standard_readable: boolean
  items: ReportingItem[]
  bank_basis?: BankBasis | null
  bank_basis_status?: BankBasisTableStatus | null
  segments: BasisSegment[]
  mappings: ItemMapping[]
  correspondences: ReportingItemCorrespondence[]
}

export interface DocumentBasisSummary {
  knowledge_id: string
  system_version_id?: string
  system_code?: ReportingSystemCode
  version_label?: string
  pending_verification?: boolean
  table_count: number
  item_count: number
}

export interface ReportingItemSearchHit {
  system_code: ReportingSystemCode
  system_version_id: string
  version_label: string
  table_id: string
  table_code?: string
  table_name: string
  item_id: string
  item_code?: string
  item_name: string
  knowledge_base_id: string
  matched_segment_names?: string[]
}

export interface BasisSegmentSearchHit {
  segment_id: string
  segment_name: string
  bank_basis_id: string
  bank_basis_version: number
  bank_basis_status: BankBasisStatus
  reporting_table_id: string
  table_code?: string
  table_name?: string
  knowledge_base_id: string
}

export interface ReportingBasisSearchResult {
  items: ReportingItemSearchHit[]
  segments: BasisSegmentSearchHit[]
}

export interface BasisImportSummary {
  table_count: number
  item_count: number
  segment_count: number
  mapping_count: number
  correspondence_count: number
  unmatched_col_count: number
}

export interface BasisUnmatchedColumn {
  sheet: string
  col_letter: string
  header: string
}

export interface BasisFieldTextDiff {
  field: 'data_format' | 'definition' | 'filling_rule' | 'code_values' | string
  standard_value: string
  extracted_value: string
}

export interface BasisStandardItemDiff {
  standard_item_id?: string
  item_code?: string
  item_name: string
  matched_by: 'code' | 'name' | string
  field_diffs: BasisFieldTextDiff[]
}

export interface BasisDeidentifyHit {
  sheet: string
  row: number
  col: string
  col_index: number
  original: string
  matched_term: string
  replacement: string
  count: number
}

export interface BasisDroppedColumn {
  col_index: number
  col_letter: string
  header: string
  reason: string
}

export interface BasisExtractedTablePreview {
  code?: string
  name: string
  collection_scope?: string
  regulator_notes?: string
  frequency?: string
  load_type?: string
  source_sheet: string
  source_row: number
  items?: Array<{ seq: number; code?: string; name: string }>
  segments?: Array<{ seq: number; name: string }>
  mappings?: Array<{ segment_seq: number; item_seq: number }>
  correspondences?: Array<{ item_seq: number; target_item_code: string; relation: string }>
}

export interface BasisImportPreview {
  summary: BasisImportSummary
  tables: BasisExtractedTablePreview[]
  unmatched_columns?: BasisUnmatchedColumn[]
  warnings?: string[]
  standard_diffs?: BasisStandardItemDiff[]
  deidentify_hits?: BasisDeidentifyHit[]
  dropped_columns?: BasisDroppedColumn[]
  fingerprint?: string
  matched_profile_id?: string
  matched_profile_name?: string
  custom_terms?: string[]
  system_code?: ReportingSystemCode
  version_label?: string
  file_name?: string
}

export interface BasisImportJob {
  id: string
  tenant_id?: number
  knowledge_base_id: string
  source: BasisImportSource
  knowledge_id?: string | null
  file_path?: string
  target: BasisImportTarget
  status: BasisImportJobStatus
  plan?: Record<string, unknown> | null
  preview?: BasisImportPreview | null
  deidentify_hits?: BasisDeidentifyHit[] | null
  profile_id?: string | null
  error?: string
  created_by?: string
  created_at?: string
  updated_at?: string
}

export interface CreateBasisKnowledgeImportRequest {
  knowledge_id: string
  target: BasisImportTarget
  system_code?: ReportingSystemCode | ''
  version_label?: string
}

export interface UpdateBasisImportPlanRequest {
  plan?: Record<string, unknown>
  custom_terms?: string[]
}

export interface ApplyBasisImportRequest {
  save_profile_name?: string
  effective_from?: string
  change_note?: string
  system_code?: ReportingSystemCode | ''
  version_label?: string
}

export interface BasisImportApplyResult {
  target: BasisImportTarget
  system_version_id?: string
  tables_count: number
  items_count: number
  segments_count: number
  mappings_count: number
  bank_basis_ids?: string[]
  profile_id?: string
  pending_verification?: boolean
}

export interface UpsertBasisSegmentPayload {
  id?: string
  seq?: number
  name: string
  source_systems?: string
  source_screens?: string
  collection_scope?: string
  filters?: string
  business_rules?: string
  remarks?: string
  tech_main_table?: string
  tech_joins?: string
  tech_conditions?: string
}

export interface UpsertItemMappingPayload {
  id?: string
  segment_id: string
  reporting_item_id: string
  source_system?: string
  screen?: string
  screen_field?: string
  business_rule?: string
  remarks?: string
  mapping_method?: MappingMethod | null
  expression?: string
  source_fields?: SourceFieldRef[]
  measure?: string
  dimension_filter?: string
  satisfaction?: BasisSatisfaction | null
  satisfaction_note?: string
  open_question?: string
}

export interface BasisApiResponse<T> {
  success: boolean
  data: T
}

function kbBasePath(kbId: string): string {
  return `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}`
}

export async function getBasisTree(kbId: string) {
  return get<BasisApiResponse<ReportingBasisTreeNode[]>>(`${kbBasePath(kbId)}/basis/tree`)
}

export async function getBasisTableMatrix(
  kbId: string,
  tableId: string,
  params?: { period?: string; version?: number },
) {
  const qs = new URLSearchParams()
  if (params?.period?.trim()) {
    qs.set('period', params.period.trim())
  }
  if (typeof params?.version === 'number' && Number.isFinite(params.version) && params.version > 0) {
    qs.set('version', String(params.version))
  }
  const query = qs.toString()
  return get<BasisApiResponse<ReportingBasisTableMatrix>>(
    `${kbBasePath(kbId)}/basis/tables/${encodeURIComponent(tableId)}${query ? `?${query}` : ''}`,
  )
}

export async function listBasisTableVersions(kbId: string, tableId: string) {
  return get<BasisApiResponse<BankBasis[]>>(
    `${kbBasePath(kbId)}/basis/tables/${encodeURIComponent(tableId)}/versions`,
  )
}

export async function createBasisDraft(
  kbId: string,
  tableId: string,
  body?: { source_bank_basis_id?: string },
) {
  return post<BasisApiResponse<BankBasis>>(
    `${kbBasePath(kbId)}/basis/tables/${encodeURIComponent(tableId)}/drafts`,
    body ?? {},
  )
}

export async function upsertBasisSegment(
  kbId: string,
  bbId: string,
  seg: UpsertBasisSegmentPayload,
  segId?: string,
) {
  const base = `${kbBasePath(kbId)}/basis/drafts/${encodeURIComponent(bbId)}/segments`
  const url = segId ? `${base}/${encodeURIComponent(segId)}` : base
  return put<BasisApiResponse<BasisSegment>>(url, seg)
}

export async function deleteBasisSegment(kbId: string, bbId: string, segId: string) {
  return del<BasisApiResponse<Record<string, unknown>>>(
    `${kbBasePath(kbId)}/basis/drafts/${encodeURIComponent(bbId)}/segments/${encodeURIComponent(segId)}`,
  )
}

export async function upsertBasisMapping(
  kbId: string,
  bbId: string,
  mapping: UpsertItemMappingPayload,
  mapId?: string,
) {
  const base = `${kbBasePath(kbId)}/basis/drafts/${encodeURIComponent(bbId)}/mappings`
  const url = mapId ? `${base}/${encodeURIComponent(mapId)}` : base
  return put<BasisApiResponse<ItemMapping>>(url, mapping)
}

export async function publishBasisDraft(
  kbId: string,
  bbId: string,
  body: { effective_from: string; change_note: string },
) {
  return post<BasisApiResponse<BankBasis>>(
    `${kbBasePath(kbId)}/basis/drafts/${encodeURIComponent(bbId)}/publish`,
    body,
  )
}

export async function createBasisImportUpload(
  kbId: string,
  formData: FormData,
  onUploadProgress?: (progressEvent: unknown) => void,
) {
  return postUpload(
    `${kbBasePath(kbId)}/basis/imports`,
    formData,
    onUploadProgress,
  ) as Promise<BasisApiResponse<BasisImportJob>>
}

const LONG_BASIS_OP_TIMEOUT_MS = 300_000

export async function createBasisImportFromKnowledge(
  kbId: string,
  body: CreateBasisKnowledgeImportRequest,
) {
  return post<BasisApiResponse<BasisImportJob>>(
    `${kbBasePath(kbId)}/basis/imports`,
    body,
    { timeout: LONG_BASIS_OP_TIMEOUT_MS },
  )
}

export async function listBasisImports(kbId: string, limit?: number) {
  const qs = new URLSearchParams()
  if (typeof limit === 'number' && limit > 0) {
    qs.set('limit', String(limit))
  }
  const query = qs.toString()
  return get<BasisApiResponse<BasisImportJob[]>>(
    `${kbBasePath(kbId)}/basis/imports${query ? `?${query}` : ''}`,
  )
}

export async function getBasisImportJob(kbId: string, jobId: string) {
  return get<BasisApiResponse<BasisImportJob>>(
    `${kbBasePath(kbId)}/basis/imports/${encodeURIComponent(jobId)}`,
  )
}

export async function updateBasisImportPlan(
  kbId: string,
  jobId: string,
  body: UpdateBasisImportPlanRequest,
) {
  return post<BasisApiResponse<BasisImportJob>>(
    `${kbBasePath(kbId)}/basis/imports/${encodeURIComponent(jobId)}/plan`,
    body,
    { timeout: LONG_BASIS_OP_TIMEOUT_MS },
  )
}

export async function applyBasisImportJob(
  kbId: string,
  jobId: string,
  body: ApplyBasisImportRequest,
) {
  return post<BasisApiResponse<BasisImportApplyResult>>(
    `${kbBasePath(kbId)}/basis/imports/${encodeURIComponent(jobId)}/apply`,
    body,
    { timeout: LONG_BASIS_OP_TIMEOUT_MS },
  )
}

export async function exportBasisTableWide(
  kbId: string,
  tableId: string,
  params?: { period?: string; style?: string },
): Promise<Blob> {
  const qs = new URLSearchParams()
  qs.set('style', params?.style?.trim() || 'east_wide')
  if (params?.period?.trim()) {
    qs.set('period', params.period.trim())
  }
  return get<Blob>(
    `${kbBasePath(kbId)}/basis/tables/${encodeURIComponent(tableId)}/export?${qs.toString()}`,
    { responseType: 'blob', timeout: LONG_BASIS_OP_TIMEOUT_MS },
  ) as unknown as Promise<Blob>
}

export async function exportBasisTablesWide(
  kbId: string,
  tableIds: string[],
  params?: { period?: string; style?: string },
): Promise<Blob> {
  const qs = new URLSearchParams()
  qs.set('style', params?.style?.trim() || 'east_wide')
  const cleanedIds = tableIds.map((id) => id.trim()).filter(Boolean)
  if (cleanedIds.length > 0) {
    qs.set('table_ids', cleanedIds.join(','))
  }
  if (params?.period?.trim()) {
    qs.set('period', params.period.trim())
  }
  return get<Blob>(
    `${kbBasePath(kbId)}/basis/export?${qs.toString()}`,
    { responseType: 'blob', timeout: LONG_BASIS_OP_TIMEOUT_MS },
  ) as unknown as Promise<Blob>
}

export async function searchBasis(
  kbId: string,
  params: { q: string; system?: ReportingSystemCode | ''; limit?: number },
) {
  const qs = new URLSearchParams()
  qs.set('q', params.q)
  if (params.system) {
    qs.set('system', params.system)
  }
  if (typeof params.limit === 'number' && params.limit > 0) {
    qs.set('limit', String(params.limit))
  }
  return get<BasisApiResponse<ReportingBasisSearchResult>>(
    `${kbBasePath(kbId)}/basis/search?${qs.toString()}`,
  )
}

export async function getDocumentBasisSummaries(kbId: string, knowledgeIds: string[]) {
  const cleanedIds = knowledgeIds.map((id) => id.trim()).filter(Boolean)
  if (cleanedIds.length === 0) {
    return {
      success: true,
      data: {} as Record<string, DocumentBasisSummary>,
    }
  }
  const qs = new URLSearchParams()
  qs.set('knowledge_ids', cleanedIds.join(','))
  return get<BasisApiResponse<Record<string, DocumentBasisSummary>>>(
    `${kbBasePath(kbId)}/basis/document-summaries?${qs.toString()}`,
  )
}

export async function getSourceBank(kbId: string) {
  return get<BasisApiResponse<SpaceSourceBank>>(`${kbBasePath(kbId)}/source-bank`)
}

export async function putSourceBank(
  kbId: string,
  body: { real_name: string; aliases: string[] },
) {
  return put<BasisApiResponse<SpaceSourceBank>>(`${kbBasePath(kbId)}/source-bank`, body)
}
