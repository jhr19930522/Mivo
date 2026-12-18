/**
 * Pure parser for Regulatory Review Mode structured answers.
 *
 * Splits general review and reporting answers into typed sections and audits conclusion /
 * key-finding statements for missing `<kb .../>` or `.citation` citations.
 */

export type ReviewSectionKind =
  | 'intent'
  | 'regulations'
  | 'conflicts'
  | 'rules'
  | 'conclusion'
  | 'other'

export interface ReviewConclusionItem {
  id: string
  /** Original Markdown snippet for this conclusion statement/bullet. */
  markdown: string
  /** Plain text stripped of Markdown and citation markup. */
  plainText: string
  cited: boolean
  uncited: boolean
  isListItem: boolean
}

export interface ReviewSection {
  id: string
  kind: ReviewSectionKind
  title: string
  body: string
  filingRules?: Array<{ label: string; markdown: string }>
  items: ReviewConclusionItem[]
  uncitedCount: number
}

export interface ParsedReviewAnswer {
  isReviewStructured: boolean
  preamble: string
  sections: ReviewSection[]
  totalUncitedCount: number
}

const HEADING_RE = /^(#{2,3})\s+(.+?)\s*#*$/
const FENCE_RE = /^ {0,3}(`{3,}|~{3,})/
const LIST_ITEM_START_RE = /^([ \t]*(?:[-*+]|\d+[.)、]|[（(][一二三四五六七八九十\d]+[)）])\s+)/
const HORIZONTAL_RULE_RE = /^\s*(?:[-*_]\s*){3,}$/

const RAW_KB_TAG_RE = /<kb\b[^>]*\/?>/i
const RENDERED_CITATION_SPAN_RE = /<span\b[^>]*class="[^"]*\bcitation\b[^"]*"[^>]*>[\s\S]*?<\/span>/i
const INLINE_CITATION_RE = /<(?:kb|web)\b[^>]*\/?>|<span\b[^>]*class="[^"]*\bcitation\b[^"]*"[^>]*>[\s\S]*?<\/span>/gi
const SUPPORTING_BASIS_LEAD_RE =
  /^(?:[（(]\s*)?(?:(?:注|说明|提示)[：:]\s*)?(?:依据|根据|按照|按《|据《|参照|详见|参见|见《|具体依据|法规依据|监管依据|制度依据|原文依据|原文规定|条款依据|上述(?:结论|口径|判断|规定)|来源[：:]|出处[：:]|According to\b|Pursuant to\b|Based on\b|Per\s+|See\s+|Source\s*:|《[^》]{2,80}》.*?(?:规定|明确|要求|指出|填报说明|口径|第[一二三四五六七八九十百千\d]+[条章款项节]))/i

function normalizeHeadingTitle(raw: string): string {
  return String(raw || '')
    .replace(/\*\*|__|`/g, '')
    .replace(/^[\s【\[（(]*\d+[.、)）\]】\s]*/, '')
    .replace(/^[\s【\[（(]*[一二三四五六七八九十]+[、.．)）\]】\s]*/, '')
    .replace(/[【】\[\]]/g, '')
    .replace(/[:：\s]+$/g, '')
    .trim()
}

export function classifyReviewHeading(rawTitle: string): ReviewSectionKind {
  const title = normalizeHeadingTitle(rawTitle)
  if (!title) return 'other'

  if (/意图拆解|问题拆解|审查意图|intent\s*(?:breakdown|analysis|decomposition)|question\s*(?:breakdown|decomposition)/i.test(title)) {
    return 'intent'
  }
  if (/监管依据|适用法规|适用制度|相关法规|适用条款|依据条款|法规依据|applicable\s*(?:regulations?|clauses?|rules?)|relevant\s*(?:regulations?|clauses?)/i.test(title)) {
    return 'regulations'
  }
  if (/冲突排查|冲突分析|效力(?:与)?冲突|条款冲突|废止(?:与)?冲突|conflict\s*(?:check|analysis|detection|resolution)/i.test(title)) {
    return 'conflicts'
  }
  if (/填报细则|规则校验|合规校验|规则核查|条件校验|合规检查|rule\s*(?:check|verification|validation)|compliance\s*(?:check|verification)/i.test(title)) {
    return 'rules'
  }
  if (/^(?:审查|核查|最终|综合|合规|核心)?结论$|关键发现|审查意见|合规意见|conclusions?$|key\s*findings?|final\s*(?:verdict|assessment|conclusion)|summary\s*findings?/i.test(title)) {
    return 'conclusion'
  }
  return 'other'
}

export function hasCitationMarker(text: string): boolean {
  if (!text) return false
  return RAW_KB_TAG_RE.test(text) || RENDERED_CITATION_SPAN_RE.test(text)
}

function stripToPlainText(markdown: string): string {
  return String(markdown || '')
    .replace(INLINE_CITATION_RE, '')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/\*\*([^*]+)\*\*/g, '$1')
    .replace(/__([^_]+)__/g, '$1')
    .replace(/\*([^*]+)\*/g, '$1')
    .replace(/^>\s*/gm, '')
    .replace(LIST_ITEM_START_RE, '')
    .replace(/\s+/g, ' ')
    .trim()
}

function isSubstantiveStatement(plainText: string, rawMarkdown: string): boolean {
  if (!plainText) return false
  if (HORIZONTAL_RULE_RE.test(rawMarkdown)) return false
  // Pure sub-headings or short lead-in labels ending with a colon (e.g. "**审查结论：**")
  if (/^#{1,6}\s+/.test(rawMarkdown.trim())) return false
  if (/[:：]\s*$/.test(plainText) && plainText.length <= 24) return false
  // Require at least 2 meaningful letters/CJK characters/digits
  const meaningful = plainText.replace(/[\s\p{P}\p{S}]/gu, '')
  return meaningful.length >= 2
}

/**
 * Split a prose paragraph into individual sentences while keeping inline
 * citations (`<kb .../>`, `<span class="citation...">...</span>`) attached to
 * the sentence they immediately follow (whether placed before or after the
 * sentence-ending punctuation).
 */
export function splitConclusionParagraphSentences(paragraph: string): string[] {
  const trimmed = paragraph.trim()
  if (!trimmed) return []

  // Protect citation tags and inline code spans from accidental splits on `.` inside attributes/URLs.
  const protectedTokens: string[] = []
  const masked = trimmed.replace(
    /(<kb\b[^>]*\/?>|<web\b[^>]*\/?>|<span\b[^>]*class="[^"]*\bcitation\b[^"]*"[^>]*>[\s\S]*?<\/span>|`[^`\n]*`)/gi,
    (match) => {
      const idx = protectedTokens.length
      protectedTokens.push(match)
      return `\x00CIT${idx}\x00`
    },
  )

  const restore = (s: string) =>
    s.replace(/\x00CIT(\d+)\x00/g, (_m, idx) => protectedTokens[Number(idx)] || '')

  // Match sentence boundaries: CJK terminators (。！？) or ASCII terminators (.!?) followed by
  // optional closing punctuation and optional trailing citation tokens, before whitespace/EOL
  // (excluding decimals like 3.5 or numbered references like Art. 5).
  const sentences: string[] = []
  const boundaryRe = /(?:[。！？]|(?<!\d)(?<!\b(?:No|Art|Sec|Fig|Dr|Mr|Ms|Inc|Ltd|vs|etc))[.!?](?=\s|$|\x00CIT\d+\x00|[”’"」』)）]))[”’"」』)）]*(?:[ \t]*\x00CIT\d+\x00)*/gi

  let lastIndex = 0
  let match: RegExpExecArray | null
  while ((match = boundaryRe.exec(masked)) !== null) {
    const end = match.index + match[0].length
    // Avoid splitting inside ASCII decimals like `3.5` when lookbehind wasn't enough (e.g. `10.5%`)
    if (match[0].startsWith('.') && /^\d/.test(masked.slice(end))) {
      continue
    }
    const piece = restore(masked.slice(lastIndex, end)).trim()
    if (piece) sentences.push(piece)
    lastIndex = end
  }

  const tail = restore(masked.slice(lastIndex)).trim()
  if (tail) {
    // If the tail consists solely of citation tags, attach it to the previous sentence.
    if (sentences.length > 0 && !stripToPlainText(tail)) {
      sentences[sentences.length - 1] = `${sentences[sentences.length - 1]} ${tail}`
    } else {
      sentences.push(tail)
    }
  }

  return sentences.length > 0 ? sentences : [trimmed]
}

export function splitConclusionItems(body: string, sectionId = 'conclusion'): ReviewConclusionItem[] {
  const normalized = String(body || '').replace(/\r\n/g, '\n').trim()
  if (!normalized) return []

  type ConclusionBlockKind = 'paragraph' | 'list' | 'table' | 'code'
  interface ConclusionEntry {
    item: ReviewConclusionItem
    blockIndex: number
    blockKind: ConclusionBlockKind
    substantive: boolean
  }

  const lines = normalized.split('\n')
  const entries: ConclusionEntry[] = []
  let paragraphLines: string[] = []
  let listItemLines: string[] = []
  let inFence = false
  let fenceMarker = ''
  let codeLines: string[] = []
  let nextBlockIndex = 0

  const pushItem = (
    markdown: string,
    isListItem: boolean,
    blockIndex: number,
    blockKind: ConclusionBlockKind,
  ) => {
    const trimmed = markdown.trim()
    if (!trimmed) return
    const plainText = stripToPlainText(trimmed)
    const cited = hasCitationMarker(trimmed)
    const substantive = isSubstantiveStatement(plainText, trimmed)
    entries.push({
      item: {
        id: `${sectionId}-item-${entries.length}`,
        markdown: trimmed,
        plainText,
        cited,
        uncited: substantive && !cited,
        isListItem,
      },
      blockIndex,
      blockKind,
      substantive,
    })
  }

  const flushParagraph = () => {
    if (!paragraphLines.length) return
    const rawBlock = paragraphLines.join('\n').trim()
    paragraphLines = []
    if (!rawBlock) return
    const blockIndex = nextBlockIndex++
    // Keep Markdown tables intact as single blocks.
    if (/^\|.+\|/m.test(rawBlock) && /^\|[\s:-]+\|/m.test(rawBlock)) {
      pushItem(rawBlock, false, blockIndex, 'table')
      return
    }
    const sentences = splitConclusionParagraphSentences(rawBlock)
    for (const sentence of sentences) {
      pushItem(sentence, false, blockIndex, 'paragraph')
    }
  }

  const flushListItem = () => {
    if (!listItemLines.length) return
    const rawItem = listItemLines.join('\n').trim()
    listItemLines = []
    if (!rawItem) return
    const blockIndex = nextBlockIndex++
    pushItem(rawItem, true, blockIndex, 'list')
  }

  for (const line of lines) {
    const fenceMatch = line.match(FENCE_RE)
    if (fenceMatch) {
      if (!inFence) {
        flushParagraph()
        flushListItem()
        inFence = true
        fenceMarker = fenceMatch[1][0]!
        codeLines = [line]
      } else if (line.trim().startsWith(fenceMarker.repeat(3))) {
        codeLines.push(line)
        entries.push({
          item: {
            id: `${sectionId}-item-${entries.length}`,
            markdown: codeLines.join('\n'),
            plainText: '',
            cited: false,
            uncited: false,
            isListItem: false,
          },
          blockIndex: nextBlockIndex++,
          blockKind: 'code',
          substantive: false,
        })
        codeLines = []
        inFence = false
        fenceMarker = ''
      } else {
        codeLines.push(line)
      }
      continue
    }

    if (inFence) {
      codeLines.push(line)
      continue
    }

    if (!line.trim()) {
      flushParagraph()
      flushListItem()
      continue
    }

    if (LIST_ITEM_START_RE.test(line)) {
      flushParagraph()
      flushListItem()
      listItemLines.push(line)
      continue
    }

    if (listItemLines.length > 0 && (/^\s{2,}/.test(line) || !HEADING_RE.test(line))) {
      // Continuation line of an open list item if indented; otherwise close list item and start paragraph.
      if (/^\s{2,}/.test(line)) {
        listItemLines.push(line)
        continue
      }
      flushListItem()
    }

    paragraphLines.push(line)
  }

  if (codeLines.length) {
    entries.push({
      item: {
        id: `${sectionId}-item-${entries.length}`,
        markdown: codeLines.join('\n'),
        plainText: '',
        cited: false,
        uncited: false,
        isListItem: false,
      },
      blockIndex: nextBlockIndex++,
      blockKind: 'code',
      substantive: false,
    })
  }
  flushParagraph()
  flushListItem()

  // Reconcile citations placed right after a prose conclusion statement so we
  // do not false-positive when the supporting basis immediately follows, while
  // still flagging genuinely uncited claims and trailing unsupported sentences.
  for (let i = 0; i < entries.length; i++) {
    const entry = entries[i]!
    if (!entry.item.uncited || entry.blockKind !== 'paragraph') continue

    // 1. Same-paragraph trailing citation: e.g. "结论句。细化说明 <kb .../>。"
    //    Any sentence *after* the last citation in the paragraph stays uncited.
    let coveredBySameParagraphTail = false
    for (let j = i + 1; j < entries.length && entries[j]!.blockIndex === entry.blockIndex; j++) {
      if (entries[j]!.item.cited) {
        coveredBySameParagraphTail = true
        break
      }
    }
    if (coveredBySameParagraphTail) {
      entry.item.cited = true
      entry.item.uncited = false
      continue
    }

    // Find the first substantive entry after this paragraph block.
    let nextBlockPos = i + 1
    while (
      nextBlockPos < entries.length &&
      (entries[nextBlockPos]!.blockIndex === entry.blockIndex || !entries[nextBlockPos]!.substantive)
    ) {
      nextBlockPos++
    }
    if (nextBlockPos >= entries.length) continue
    const nextEntry = entries[nextBlockPos]!

    // 2. Immediately followed by a cited supporting-basis statement (e.g. "依据《...》第7条：... <kb/>").
    if (nextEntry.item.cited && SUPPORTING_BASIS_LEAD_RE.test(nextEntry.item.plainText)) {
      entry.item.cited = true
      entry.item.uncited = false
      continue
    }

    // 3. Colon lead-in sentence introducing a cited breakdown (list, table, or cited clause).
    if (/[:：]\s*$/.test(entry.item.plainText)) {
      let hasCitedFollowup = nextEntry.item.cited
      if (!hasCitedFollowup && nextEntry.blockKind === 'list') {
        for (let k = nextBlockPos; k < entries.length && entries[k]!.blockKind === 'list'; k++) {
          if (entries[k]!.item.cited) {
            hasCitedFollowup = true
            break
          }
        }
      }
      if (hasCitedFollowup) {
        entry.item.uncited = false
        continue
      }
    }

    // 4. Opening thesis paragraph immediately followed by a fully cited breakdown (table or bullet list).
    if (nextEntry.blockKind === 'table' && nextEntry.item.cited) {
      entry.item.cited = true
      entry.item.uncited = false
      continue
    }
    if (nextEntry.blockKind === 'list') {
      let citedCount = 0
      let uncitedCount = 0
      for (let k = nextBlockPos; k < entries.length && entries[k]!.blockKind === 'list'; k++) {
        if (!entries[k]!.substantive) continue
        if (entries[k]!.item.cited) citedCount++
        else uncitedCount++
      }
      if (citedCount > 0 && uncitedCount === 0) {
        entry.item.cited = true
        entry.item.uncited = false
      }
    }
  }

  return entries.map((e) => e.item)
}

// Keep unrecognized layouts intact so partial streams, tables and lists still render as Markdown.
function splitFilingRules(body: string) {
  if (body.split('\n').some(line => FENCE_RE.test(line))) return
  const labelPattern = /^(?:[-*+][ \t]+|###[ \t]+|\d+[.)、][ \t]*)?(?:\*\*)?(纳入范围|剔除例外)(?:\*\*[：:]?|[：:](?:\*\*)?|(?=[ \t]|$))[ \t]*/gm
  const labels = [...body.matchAll(labelPattern)]
  if (!labels.length || labels[0]!.index !== 0) return
  return labels.map((match, index) => ({
    label: match[1]!,
    markdown: body.slice(match.index! + match[0].length, labels[index + 1]?.index).trim(),
  }))
}

export function parseReviewAnswer(markdown: string): ParsedReviewAnswer {
  const text = String(markdown || '').replace(/\r\n/g, '\n')
  if (!text.trim()) {
    return { isReviewStructured: false, preamble: '', sections: [], totalUncitedCount: 0 }
  }

  const lines = text.split('\n')
  const preambleLines: string[] = []
  const rawSections: Array<{ kind: ReviewSectionKind; title: string; lines: string[] }> = []

  let inFence = false
  let fenceChar = ''

  for (const line of lines) {
    const fenceMatch = line.match(FENCE_RE)
    if (fenceMatch) {
      if (!inFence) {
        inFence = true
        fenceChar = fenceMatch[1][0]!
      } else if (line.trim().startsWith(fenceChar.repeat(3))) {
        inFence = false
        fenceChar = ''
      }
    }

    if (!inFence) {
      const headingMatch = line.match(HEADING_RE)
      if (headingMatch) {
        const level = headingMatch[1]!.length
        const headingTitle = headingMatch[2]!.trim()
        const kind = classifyReviewHeading(headingTitle)
        // H2 always starts a section; H3 starts a section only when it is a recognized review heading.
        if (level === 2 || kind !== 'other') {
          rawSections.push({ kind, title: headingTitle, lines: [] })
          continue
        }
      }
    }

    if (rawSections.length === 0) {
      preambleLines.push(line)
    } else {
      rawSections[rawSections.length - 1]!.lines.push(line)
    }
  }

  const recognizedCount = rawSections.filter((s) => s.kind !== 'other').length
  if (recognizedCount === 0) {
    return {
      isReviewStructured: false,
      preamble: text.trim(),
      sections: [],
      totalUncitedCount: 0,
    }
  }

  let totalUncitedCount = 0
  const sections: ReviewSection[] = rawSections.map((raw, idx) => {
    const id = `review-section-${raw.kind}-${idx}`
    const body = raw.lines.join('\n').trim()
    const items = raw.kind === 'conclusion' ? splitConclusionItems(body, id) : []
    const uncitedCount = items.filter((item) => item.uncited).length
    totalUncitedCount += uncitedCount
    return {
      id,
      kind: raw.kind,
      title: raw.title,
      body,
      filingRules: raw.kind === 'rules' && raw.title.includes('填报细则') ? splitFilingRules(body) : undefined,
      items,
      uncitedCount,
    }
  })

  return {
    isReviewStructured: true,
    preamble: preambleLines.join('\n').trim(),
    sections,
    totalUncitedCount,
  }
}

export function isReviewModeAnswer(markdown: string): boolean {
  return parseReviewAnswer(markdown).isReviewStructured
}
