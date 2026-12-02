import {
  parseSourceLocators,
  selectLocatorsForSentence,
  selectQuoteForSentence,
  sourceQuoteText,
  type SourceLocateRequest,
  type SourceLocator,
} from './sourceLocator'

/**
 * Primary anchor summary returned by hybrid body search endpoints alongside
 * `source_locators` (see internal/types/source_locator.go).
 */
export type SearchHitAnchor = {
  type?: string
  page_no?: number
  sheet?: string
  row_start?: number
  row_end?: number
  line_start?: number
  line_end?: number
  char_start?: number
  char_end?: number
  excerpt?: string
}

export type SearchHitLike = {
  id?: string
  knowledge_id?: string
  knowledge_base_id?: string
  knowledge_title?: string
  knowledge_filename?: string
  knowledge_source?: string
  chunk_type?: string
  content?: string
  matched_content?: string
  source_locators?: SourceLocator[]
  anchor?: SearchHitAnchor | null
}

export type BuildSearchHitLocateOptions = {
  query?: string
  token: number
  documentFileHash?: string
  isConvertedOfficePdf?: boolean
  edited?: boolean
}

/**
 * Normalize locators for Office Documents (.doc/.docx/.ppt/.pptx) rendered
 * through Mivo's unified PDF.js preview pipeline (ADR-0004): legacy slide
 * locators upgrade cleanly to 1:1 preview PDF page anchors.
 */
export function normalizeConvertedOfficeLocators(
  locators: SourceLocator[],
  isConvertedOfficePdf: boolean,
): SourceLocator[] {
  if (!isConvertedOfficePdf || !locators.length) return locators
  return locators.map((loc) => {
    if (loc.type === 'slide' && typeof loc.slide === 'number' && Number.isSafeInteger(loc.slide) && loc.slide >= 1) {
      return {
        ...loc,
        type: 'pdf',
        page: loc.page && loc.page >= 1 ? loc.page : loc.slide,
        mapping: loc.mapping || 'exact',
      }
    }
    return loc
  })
}

/**
 * Determine whether a chunk's locators are stale relative to the current
 * Document's file_hash. Converted Word/PPT preview PDFs must NOT be marked
 * stale on source_hash mismatch against the original .docx/.pptx hash.
 */
export function isLocatorStaleForDocument(
  locators: SourceLocator[],
  documentFileHash?: string,
  isConvertedOfficePdf = false,
): boolean {
  if (!documentFileHash || isConvertedOfficePdf) return false
  return locators.some(
    (loc) => Boolean(loc.source_hash) && loc.source_hash !== documentFileHash,
  )
}

function synthesizeLocatorFromAnchor(anchor?: SearchHitAnchor | null, fallbackQuote?: string): SourceLocator[] {
  if (!anchor) return []
  const quote = anchor.excerpt || fallbackQuote || ''
  if (typeof anchor.page_no === 'number' && Number.isSafeInteger(anchor.page_no) && anchor.page_no >= 1) {
    return [{ type: 'pdf', mapping: 'exact', page: anchor.page_no, quote: quote || undefined }]
  }
  if (
    anchor.type === 'sheet' ||
    (typeof anchor.row_start === 'number' && Number.isSafeInteger(anchor.row_start) && anchor.row_start >= 1)
  ) {
    const rowStart = anchor.row_start || 1
    const rowEnd = anchor.row_end && anchor.row_end >= rowStart ? anchor.row_end : rowStart
    return [
      {
        type: 'sheet',
        mapping: 'exact',
        sheet: anchor.sheet || undefined,
        row_start: rowStart,
        row_end: rowEnd,
        quote: quote || undefined,
      },
    ]
  }
  if (
    (typeof anchor.line_start === 'number' && Number.isSafeInteger(anchor.line_start) && anchor.line_start >= 1) ||
    (typeof anchor.char_end === 'number' && anchor.char_end > (anchor.char_start || 0))
  ) {
    return [
      {
        type: 'text',
        mapping: 'exact',
        start: anchor.char_start,
        end: anchor.char_end,
        line_start: anchor.line_start,
        line_end: anchor.line_end || anchor.line_start,
        quote: quote || undefined,
      },
    ]
  }
  return []
}

/**
 * Convert a hybrid body search hit (from global Cmd/Ctrl+K or in-Space search)
 * into a canonical SourceLocateRequest consumed by DocumentPreview / PdfSourceViewer.
 */
export function buildSearchHitLocateRequest(
  hit: SearchHitLike,
  options: BuildSearchHitLocateOptions,
): SourceLocateRequest {
  const rawContent = String(hit.content || '')
  const matched = String(hit.matched_content || '').trim()
  const anchorExcerpt = String(hit.anchor?.excerpt || '').trim()
  const query = String(options.query || '').trim()
  const isOfficePdf = Boolean(options.isConvertedOfficePdf)

  let locators = parseSourceLocators(hit.source_locators)
  if (!locators.length) {
    locators = synthesizeLocatorFromAnchor(hit.anchor, matched || rawContent)
  }
  locators = normalizeConvertedOfficeLocators(locators, isOfficePdf)

  const stale =
    Boolean(options.edited) ||
    isLocatorStaleForDocument(locators, options.documentFileHash, isOfficePdf)

  const sentence =
    (matched && matched !== rawContent ? matched : '') ||
    (anchorExcerpt && anchorExcerpt !== rawContent ? anchorExcerpt : '') ||
    query
  const selected = stale ? [] : selectLocatorsForSentence(locators, sentence)
  const quotes = stale
    ? []
    : rawContent
      ? selectQuoteForSentence(rawContent, sentence)
      : matched || anchorExcerpt
        ? [matched || anchorExcerpt]
        : []
  const scope = stale ? '' : sourceQuoteText(rawContent || matched || anchorExcerpt)

  return {
    locators: selected,
    quotes,
    token: options.token,
    sentence,
    scope,
    sourceMarkdown: stale ? undefined : rawContent || undefined,
    unavailable: stale,
  }
}

/**
 * Format a compact, user-facing location badge (e.g. "P.4", "Sheet1 · R5-7",
 * "L12-15") for a search hit using its anchor or source_locators.
 */
export function formatSearchHitAnchorLabel(
  hit: Pick<SearchHitLike, 'source_locators' | 'anchor'>,
  t: (key: string, params?: Record<string, unknown>) => string,
): string {
  const anchor = hit.anchor
  const firstLoc = Array.isArray(hit.source_locators) ? hit.source_locators[0] : undefined

  const pageNo =
    anchor?.page_no ||
    (firstLoc?.type === 'pdf' ? firstLoc.page : firstLoc?.type === 'slide' ? firstLoc.slide : undefined)
  if (typeof pageNo === 'number' && pageNo >= 1) {
    return t('searchAnchor.pageBadge', { page: pageNo })
  }

  const sheet = anchor?.sheet || (firstLoc?.type === 'sheet' ? firstLoc.sheet : undefined)
  const rowStart = anchor?.row_start || (firstLoc?.type === 'sheet' ? firstLoc.row_start : undefined)
  const rowEnd = anchor?.row_end || (firstLoc?.type === 'sheet' ? firstLoc.row_end : undefined)
  if (typeof rowStart === 'number' && rowStart >= 1) {
    const rows = rowEnd && rowEnd > rowStart ? `${rowStart}-${rowEnd}` : `${rowStart}`
    return sheet
      ? t('searchAnchor.sheetRowBadge', { sheet, rows })
      : t('searchAnchor.rowBadge', { rows })
  }

  const lineStart = anchor?.line_start || (firstLoc?.type === 'text' ? firstLoc.line_start : undefined)
  const lineEnd = anchor?.line_end || (firstLoc?.type === 'text' ? firstLoc.line_end : undefined)
  if (typeof lineStart === 'number' && lineStart >= 1) {
    const lines = lineEnd && lineEnd > lineStart ? `${lineStart}-${lineEnd}` : `${lineStart}`
    return t('searchAnchor.lineBadge', { lines })
  }

  return ''
}
