import { findTableSource, tableFragmentPages } from './tableSource'
import { findSourceFragments, sourceOverlapLength } from './fragmentedSource'
import { findInText, findTextMatches, normalizeForMatch, parseSourceLocators, validSourceBox, type SourceLocateRequest } from './sourceLocator'

export type PdfTarget = {
  page: number
  quote?: string
  occurrence?: number
  bbox?: [number, number, number, number]
  granularity: 'text' | 'block' | 'page'
  /** True when the targeted PDF page has no selectable text layer (scanned/image-only page). */
  scanned?: boolean
}
export type PdfResolution = { targets: PdfTarget[]; reason?: 'ambiguous' | 'missing' | 'unavailable' | 'cancelled' | 'partial' }

export type ScannedPageNotice = {
  page: number
  excerpt: string
}

const SCANNED_EXCERPT_MAX = 220

/**
 * Build a non-intrusive page-top highlight notice for scanned/image-only PDF
 * pages (or page-level fallbacks lacking selectable text) so the reader jumps
 * to the exact page_no while showing the matched excerpt.
 */
export function buildScannedPageNotice(
  target: PdfTarget | null | undefined,
  request?: SourceLocateRequest | null,
  textLayerEmpty = false,
): ScannedPageNotice | null {
  if (!target || !target.page) return null
  const needsBanner =
    target.scanned === true ||
    textLayerEmpty ||
    target.granularity === 'page'
  if (!needsBanner) return null
  const raw =
    target.quote ||
    request?.sentence ||
    request?.quotes?.[0] ||
    request?.scope ||
    ''
  const normalized = String(raw).replace(/\s+/g, ' ').trim()
  const excerpt =
    normalized.length > SCANNED_EXCERPT_MAX
      ? `${normalized.slice(0, SCANNED_EXCERPT_MAX)}…`
      : normalized
  return { page: target.page, excerpt }
}

/** Resolve evidence before touching the DOM. Never choose the first duplicate. */
export async function resolvePdfSource(
  request: SourceLocateRequest,
  pageCount: number,
  getText: (page: number) => Promise<string>,
  cancelled: () => boolean = () => false,
): Promise<PdfResolution> {
  if (request.unavailable) return { targets: [], reason: 'unavailable' }
  const locators = parseSourceLocators(request.locators).filter((l) => l.type === 'pdf' && l.page! <= pageCount)
  const invalidLocators = request.locators.filter((l) => l.type === 'pdf').length !== locators.length
  const targets: PdfTarget[] = []
  for (const loc of locators) {
    if (cancelled()) return { targets: [], reason: 'cancelled' }
    // Historical records with empty mapping may point to another page and are
    // revalidated against the entire source document below. Verified exact,
    // page-level, and fuzzy preview-PDF locators target their recorded page.
    const isPageAnchored = loc.mapping === 'exact' || loc.mapping === 'page' || loc.mapping === 'fuzzy'
    if (!isPageAnchored) continue
    const page = loc.page!
    const quote = loc.quote || ''
    const sentence = request.sentence && findInText(quote, request.sentence) ? request.sentence : ''
    if (loc.mapping === 'exact' && validSourceBox(loc.bbox)) {
      // Text refinement happens inside this known region. Scanned pages can
      // still use the parser's geometry without a PDF text layer.
      targets.push({ page, bbox: loc.bbox, quote: sentence || quote, granularity: 'block' })
      continue
    }
    const text = await getText(page)
    if (cancelled()) return { targets: [], reason: 'cancelled' }
    const hasTextLayer = normalizeForMatch(text).length > 0
    const scope = hasTextLayer && quote ? findInText(text, quote) : null
    if (scope) {
      const sub = sentence ? findInText(text.slice(scope.start, scope.end), sentence) : null
      const actual = sub ? text.slice(scope.start + sub.start, scope.start + sub.end) : text.slice(scope.start, scope.end)
      const at = sub ? scope.start + sub.start : scope.start
      const occurrence = findTextMatches(text, actual).findIndex((hit) => hit.start === at)
      targets.push({ page, quote: actual, occurrence, granularity: 'text' })
      continue
    }
    // Converted Word/PPT preview PDFs can exhibit minor layout or running-header
    // drift relative to parsed Markdown; narrow within the known page before
    // falling back to page-level highlighting.
    if (hasTextLayer) {
      const candidatePhrase = sentence || request.sentence || request.quotes[0] || ''
      const phraseHit =
        candidatePhrase && normalizeForMatch(candidatePhrase).length >= 2
          ? findInText(text, candidatePhrase)
          : null
      if (phraseHit) {
        const actual = text.slice(phraseHit.start, phraseHit.end)
        const occurrence = findTextMatches(text, actual).findIndex((hit) => hit.start === phraseHit.start)
        targets.push({ page, quote: actual, occurrence, granularity: 'text' })
        continue
      }
      const fragScope = quote || request.scope || ''
      if (fragScope && normalizeForMatch(fragScope).length >= 4) {
        const fragments = findSourceFragments([text], fragScope)
        if (fragments.length) {
          if (request.sentence) {
            fragments.sort(
              (a, b) => sourceOverlapLength(b.quote, request.sentence!) - sourceOverlapLength(a.quote, request.sentence!),
            )
          }
          const best = fragments[0]!
          const occurrence = findTextMatches(text, best.quote).findIndex((m) => m.start === best.start)
          targets.push({ page, quote: best.quote, occurrence, granularity: 'text' })
          continue
        }
      }
    }
    const fallbackExcerpt = sentence || request.sentence || quote || request.quotes[0] || request.scope || ''
    targets.push({
      page,
      quote: fallbackExcerpt || undefined,
      granularity: 'page',
      scanned: !hasTextLayer,
    })
  }
  if (targets.length === locators.length && targets.length && !invalidLocators && !locators.some((l) => l.partial)) return { targets }

  // Legacy records may contain a wrong page. Verify their full chunk against
  // the original, including every page and cross-page excerpts. A document
  // search must inspect all occurrences before declaring a unique match.
  const pages: string[] = []
  const starts: number[] = []
  let full = ''
  for (let page = 1; page <= pageCount; page++) {
    if (cancelled()) return { targets: [], reason: 'cancelled' }
    const text = await getText(page)
    starts.push(full.length)
    pages.push(text)
    full += text + '\n'
  }
  if (cancelled()) return { targets: [], reason: 'cancelled' }
  // The whole chunk disambiguates repeated sentences; do not replace a
  // missing full scope with an unrelated opening or a shorter fuzzy anchor.
  const candidates = request.scope ? [request.scope] : request.quotes.length ? request.quotes : locators.map((l) => l.quote || '')
  let ambiguous = false
  for (const quote of candidates) {
    if (normalizeForMatch(quote).length < 4) continue
    const matches = findTextMatches(full, quote)
    if (matches.length > 1) { ambiguous = true; continue }
    if (matches.length !== 1) continue
    let { start, end } = matches[0]!
    const sentence = request.sentence ? findInText(full.slice(start, end), request.sentence) : null
    if (sentence) { end = start + sentence.end; start += sentence.start }
    const resolved: PdfTarget[] = []
    for (let i = 0; i < pages.length; i++) {
      const lo = Math.max(start, starts[i]!), hi = Math.min(end, starts[i]! + pages[i]!.length)
      if (hi <= lo) continue
      const actual = full.slice(lo, hi)
      if (normalizeForMatch(actual).length < 2) continue
      const occurrence = findTextMatches(pages[i]!, actual).findIndex((m) => m.start === lo - starts[i]!)
      resolved.push({ page: i + 1, quote: actual, occurrence, granularity: 'text' })
    }
    if (resolved.length) return { targets: resolved }
  }
  if (!ambiguous && request.scope) {
    const table = findTableSource(pages, request.scope)
    // Individual fragments must respect the same grade/section constraint.
    // They can verify partial text when parser artifacts prevent full columns.
    const fragments = table.length ? table : findSourceFragments(tableFragmentPages(pages, request.scope), request.scope)
    if (request.sentence) fragments.sort((a, b) => sourceOverlapLength(b.quote, request.sentence!) - sourceOverlapLength(a.quote, request.sentence!))
    if (fragments.length) return { targets: fragments.map(hit => ({
      page: hit.page, quote: hit.quote, granularity: 'text' as const,
      occurrence: findTextMatches(pages[hit.page - 1]!, hit.quote).findIndex(m => m.start === hit.start),
    })), reason: 'partial' }
  }
  // Keep independently verified regions, but expose the incomplete result.
  return { targets, reason: ambiguous ? 'ambiguous' : 'missing' }
}

export type SourceRect = { left: number; top: number; width: number; height: number }

/** Merge adjacent glyph runs only; never bridge the gutter between columns. */
export function mergeSourceRects(rects: SourceRect[]): SourceRect[] {
  const lines: SourceRect[] = []
  for (const r of [...rects].sort((a, b) => a.top - b.top || a.left - b.left)) {
    if (r.width < 0.5 || r.height < 0.5) continue
    const line = lines.find((l) => {
      const overlap = Math.min(l.top + l.height, r.top + r.height) - Math.max(l.top, r.top)
      const gap = Math.max(r.left - l.left - l.width, l.left - r.left - r.width)
      return overlap > Math.min(l.height, r.height) * 0.5 && gap <= Math.min(l.height, r.height) * 0.5
    })
    if (line) {
      const right = Math.max(line.left + line.width, r.left + r.width)
      const bottom = Math.max(line.top + line.height, r.top + r.height)
      line.left = Math.min(line.left, r.left); line.top = Math.min(line.top, r.top)
      line.width = right - line.left; line.height = bottom - line.top
    } else lines.push({ left: r.left, top: r.top, width: r.width, height: r.height })
  }
  return lines
}
