import type { CreateCitationCorrectionRequest } from '../api/training'

export interface CitationCorrectionTarget {
  sessionId?: string
  messageId?: string
  query?: string
  wrongKnowledgeId: string
  wrongDocumentTitle?: string
  wrongClauseKey?: string
  wrongClauseLabel?: string
  chunkId?: string
  knowledgeBaseId?: string
}

export interface CitationCorrectionFormValues {
  query: string
  wrongKnowledgeId: string
  wrongClauseKey: string
  correctKnowledgeId: string
  correctClauseKey: string
  isTrapCandidate: boolean
}

export interface CitationCorrectionValidationResult {
  valid: boolean
  errorKey?: string
  payload?: CreateCitationCorrectionRequest
}

export interface ClausePreviewSnippet {
  title: string
  excerpt: string
}

export function resolveWrongClauseKey(target: CitationCorrectionTarget | null | undefined): string {
  if (!target) return ''
  return String(target.wrongClauseKey || target.chunkId || '').trim()
}

export function resolveWrongClauseDisplay(target: CitationCorrectionTarget | null | undefined): string {
  if (!target) return ''
  const label = String(target.wrongClauseLabel || '').trim()
  const clauseKey = String(target.wrongClauseKey || '').trim()
  const chunkId = String(target.chunkId || '').trim()
  if (label && clauseKey && label !== clauseKey) {
    return `${label} (${clauseKey})`
  }
  return label || clauseKey || chunkId
}

export function isChunkFallbackClause(target: CitationCorrectionTarget | null | undefined): boolean {
  if (!target) return false
  return !String(target.wrongClauseKey || '').trim() && Boolean(String(target.chunkId || '').trim())
}

export function buildInitialCorrectionForm(
  target: CitationCorrectionTarget | null | undefined,
): CitationCorrectionFormValues {
  return {
    query: String(target?.query || '').trim(),
    wrongKnowledgeId: String(target?.wrongKnowledgeId || '').trim(),
    wrongClauseKey: resolveWrongClauseKey(target),
    correctKnowledgeId: '',
    correctClauseKey: '',
    isTrapCandidate: false,
  }
}

export function validateCitationCorrectionForm(
  values: CitationCorrectionFormValues,
  context?: { sessionId?: string; messageId?: string },
): CitationCorrectionValidationResult {
  const query = String(values.query || '').trim()
  if (!query) {
    return { valid: false, errorKey: 'chat.citationCorrection.errors.queryRequired' }
  }

  const wrongKnowledgeId = String(values.wrongKnowledgeId || '').trim()
  if (!wrongKnowledgeId) {
    return { valid: false, errorKey: 'chat.citationCorrection.errors.wrongDocumentRequired' }
  }

  const wrongClauseKey = String(values.wrongClauseKey || '').trim()
  if (!wrongClauseKey) {
    return { valid: false, errorKey: 'chat.citationCorrection.errors.wrongClauseRequired' }
  }

  const correctKnowledgeId = String(values.correctKnowledgeId || '').trim()
  const correctClauseKey = String(values.correctClauseKey || '').trim()

  if ((correctKnowledgeId && !correctClauseKey) || (!correctKnowledgeId && correctClauseKey)) {
    return { valid: false, errorKey: 'chat.citationCorrection.errors.correctPairRequired' }
  }

  if (
    correctKnowledgeId &&
    correctClauseKey &&
    correctKnowledgeId === wrongKnowledgeId &&
    correctClauseKey === wrongClauseKey
  ) {
    return { valid: false, errorKey: 'chat.citationCorrection.errors.sameAsWrong' }
  }

  const payload: CreateCitationCorrectionRequest = {
    query,
    wrong_knowledge_id: wrongKnowledgeId,
    wrong_clause_key: wrongClauseKey,
    is_trap_candidate: Boolean(values.isTrapCandidate),
  }

  const sessionId = String(context?.sessionId || '').trim()
  if (sessionId) payload.session_id = sessionId

  const messageId = String(context?.messageId || '').trim()
  if (messageId) payload.message_id = messageId

  if (correctKnowledgeId && correctClauseKey) {
    payload.correct_knowledge_id = correctKnowledgeId
    payload.correct_clause_key = correctClauseKey
  }

  return { valid: true, payload }
}

export function isForbiddenCorrectionError(error: unknown): boolean {
  if (!error || typeof error !== 'object') return false
  const e = error as {
    $httpStatus?: unknown
    status?: unknown
    response?: { status?: unknown }
  }
  const status = e.$httpStatus ?? e.status ?? e.response?.status
  return Number(status) === 403
}

export function extractClausePreviewExcerpt(
  clause: {
    label?: string
    breadcrumb?: string
    clause_key?: string
    chunks?: Array<{ content?: string }>
  } | null | undefined,
  maxLen = 280,
): ClausePreviewSnippet | null {
  if (!clause) return null
  const title = String(clause.breadcrumb || clause.label || clause.clause_key || '').trim()
  const parts = Array.isArray(clause.chunks)
    ? clause.chunks.map((c) => String(c?.content || '').trim()).filter(Boolean)
    : []
  const rawText = parts.join('\n').replace(/\s+/g, ' ').trim()
  if (!title && !rawText) return null
  const excerpt = rawText.length > maxLen ? `${rawText.slice(0, maxLen)}…` : rawText
  return { title, excerpt }
}
