// Package chunker - regulation_splitter.go implements structure-aware chunking
// for Chinese financial regulatory documents (StrategyRegulation).
//
// Supported structural archetypes (selected automatically when Strategy == "regulation"):
//  1. Statute / Regulation (第X条): (编) > 章 > (节) > 第X条 > 款 > （一）项 > 1.目 + 附件N
//  2. 1104 / Reporting Filing Instructions (填报说明): (Report) > 第一/二/三/四部分 > [code...] indicators
//  3. Official Notice / Guideline Outline (一、二、三、): 一、 > （一） > 1. + 附件N
//
// If fewer than 3 structural markers match any archetype, the splitter returns
// nil so strategy.go falls through to the standard adaptive strategy chain.
package chunker

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func init() {
	splitByRegulation = splitByRegulationImpl
}

// RegulationClauseSpec describes a canonical structural Clause derived from
// regulation-chunked output, ready for persistence into regulation_clauses
// without re-parsing the source document.
type RegulationClauseSpec struct {
	ClauseKey   string
	Label       string
	Breadcrumb  string
	Ordinal     int
	ContentHash string
}

// ExtractRegulationClauses aggregates regulation-tagged Chunks into an ordered,
// deduplicated list of RegulationClauseSpec entries.
//
// Multiple Chunks sharing the same ClauseKey (for example, a long article split
// across chunks) are collapsed into one spec whose ContentHash is the SHA-256
// hex digest of their joined content in sequence order. Chunks with an empty
// ClauseKey are skipped.
func ExtractRegulationClauses(chunks []Chunk) []RegulationClauseSpec {
	if len(chunks) == 0 {
		return nil
	}

	type acc struct {
		key        string
		label      string
		breadcrumb string
		parts      []string
		lastEnd    int
		hasLast    bool
	}

	var order []string
	byKey := make(map[string]*acc)

	for _, c := range chunks {
		key := strings.TrimSpace(c.ClauseKey)
		if key == "" {
			continue
		}
		if len(key) > 128 {
			key = key[:128]
		}
		entry, exists := byKey[key]
		if !exists {
			entry = &acc{
				key:        key,
				label:      truncateRunes(strings.TrimSpace(c.ClauseLabel), 64),
				breadcrumb: firstLine(c.ContextHeader),
			}
			if entry.label == "" {
				entry.label = truncateRunes(key, 64)
			}
			byKey[key] = entry
			order = append(order, key)
		} else {
			if entry.label == "" && strings.TrimSpace(c.ClauseLabel) != "" {
				entry.label = truncateRunes(strings.TrimSpace(c.ClauseLabel), 64)
			}
			if entry.breadcrumb == "" && c.ContextHeader != "" {
				entry.breadcrumb = firstLine(c.ContextHeader)
			}
		}

		piece := c.Content
		// Avoid hashing overlapping prefixes twice when consecutive chunks of the
		// same clause overlap via ChunkOverlap and keep 1:1 source rune spans.
		if entry.hasLast && c.Start < entry.lastEnd && c.End-c.Start == runeLen(piece) {
			overlap := entry.lastEnd - c.Start
			runes := []rune(piece)
			if overlap > 0 && overlap < len(runes) {
				piece = string(runes[overlap:])
			} else if overlap >= len(runes) {
				piece = ""
			}
		}
		if trimmed := strings.TrimSpace(piece); trimmed != "" {
			entry.parts = append(entry.parts, trimmed)
		}
		if c.End > entry.lastEnd || !entry.hasLast {
			entry.lastEnd = c.End
			entry.hasLast = true
		}
	}

	if len(order) == 0 {
		return nil
	}

	specs := make([]RegulationClauseSpec, 0, len(order))
	for ordinal, key := range order {
		entry := byKey[key]
		joined := normalizeClauseTextForHash(strings.Join(entry.parts, "\n"))
		sum := sha256.Sum256([]byte(joined))
		specs = append(specs, RegulationClauseSpec{
			ClauseKey:   entry.key,
			Label:       entry.label,
			Breadcrumb:  entry.breadcrumb,
			Ordinal:     ordinal,
			ContentHash: hex.EncodeToString(sum[:]),
		})
	}
	return specs
}

// normalizeClauseTextForHash removes purely presentational Markdown formatting
// (strikethrough, bold/italic markers, heading hashes) and normalizes whitespace
// so identical clauses extracted from differently formatted files (e.g., a
// struck-through archived Word file vs. a clean revised Word/PDF file) produce
// identical ContentHash values.
func normalizeClauseTextForHash(s string) string {
	s = stripWebScrapeNoise(s)
	s = strings.ReplaceAll(s, "~~", "")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = reMultiSpace.ReplaceAllString(s, "")
	return s
}

// --- Numeral & noise helpers -------------------------------------------------

var (
	reWebScrapeNoise = regexp.MustCompile(`(?i)[ \t]*javascript\s*:\s*void\s*\(\s*0\s*\)\s*;?`)
	reMDHeadingLead  = regexp.MustCompile(`^#{1,6}[ \t]+`)
	reMDBoldPrefix   = regexp.MustCompile(`^(?:\*\*|__)([^*_]+?)(?:\*\*|__)`)
	reMultiSpace     = regexp.MustCompile(`[\s\p{Zs}]+`)
)

// stripWebScrapeNoise removes web-scrape artifacts such as "javascript:void(0);"
// without mutating line boundaries.
func stripWebScrapeNoise(s string) string {
	if !strings.Contains(strings.ToLower(s), "javascript:") {
		return s
	}
	return reWebScrapeNoise.ReplaceAllString(s, "")
}

// normalizeLineForMatch prepares a raw line for structural pattern matching
// without modifying the original source string or rune offsets.
func normalizeLineForMatch(raw string) string {
	s := stripWebScrapeNoise(raw)
	s = strings.TrimRight(s, "\r")
	s = trimAllSpace(s)
	if s == "" {
		return ""
	}
	s = reMDHeadingLead.ReplaceAllString(s, "")
	s = trimAllSpace(s)
	// Strip Markdown strikethrough ("~~...~~") emitted when archived/repealed
	// Word regulations have strikethrough formatting, e.g. "**~~第五条~~**~~...~~".
	if strings.Contains(s, "~~") {
		s = strings.ReplaceAll(s, "~~", "")
		s = trimAllSpace(s)
	}
	// Strip leading bold wrapper such as "**第一条** 内容" or "**第一章 总则**".
	if loc := reMDBoldPrefix.FindStringSubmatchIndex(s); loc != nil {
		s = s[loc[2]:loc[3]] + s[loc[1]:]
		s = trimAllSpace(s)
	}
	// Unescape common GFM bracket/dot escapes emitted by docx/pdf converters.
	if strings.ContainsRune(s, '\\') {
		s = strings.ReplaceAll(s, `\[`, `[`)
		s = strings.ReplaceAll(s, `\]`, `]`)
		s = strings.ReplaceAll(s, `\.`, `.`)
	}
	return s
}

func trimAllSpace(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || r == '\u3000' || r == '\u00a0' || r == '\ufeff'
	})
}

func collapseSpaces(s string) string {
	return trimAllSpace(reMultiSpace.ReplaceAllString(s, " "))
}

func removeAllSpaces(s string) string {
	return reMultiSpace.ReplaceAllString(s, "")
}

func normalizeFullWidthDigits(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if r >= '０' && r <= '９' {
			sb.WriteRune('0' + (r - '０'))
		} else {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// parseChineseNumeral parses Chinese numerals ("一".."九千九百九十九", including
// "零"/"〇" and positional forms like "一〇五") as well as ASCII and full-width
// Arabic digits. Whitespace inside OCR-broken numerals is tolerated.
func parseChineseNumeral(s string) (int, bool) {
	cleaned := normalizeFullWidthDigits(removeAllSpaces(s))
	if cleaned == "" {
		return 0, false
	}

	// Fast path: pure Arabic digits.
	allDigits := true
	for _, r := range cleaned {
		if r < '0' || r > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		if len(cleaned) > 6 {
			return 0, false
		}
		n, err := strconv.Atoi(cleaned)
		if err != nil {
			return 0, false
		}
		return n, true
	}

	runes := []rune(cleaned)
	hasUnit := false
	for _, r := range runes {
		if _, ok := chineseDigitValue(r); ok {
			continue
		}
		if _, ok := chineseUnitValue(r); ok {
			hasUnit = true
			continue
		}
		return 0, false
	}

	if !hasUnit {
		// Single digit ("一".."九", "零") or positional sequence ("一〇五").
		if len(runes) > 4 {
			return 0, false
		}
		val := 0
		for _, r := range runes {
			d, _ := chineseDigitValue(r)
			val = val*10 + d
		}
		return val, true
	}

	total := 0
	curDigit := -1
	lastUnit := 100000
	sawZero := false

	for _, r := range runes {
		if d, ok := chineseDigitValue(r); ok {
			if d == 0 {
				if curDigit != -1 {
					return 0, false
				}
				sawZero = true
			} else {
				if curDigit != -1 {
					return 0, false
				}
				curDigit = d
			}
			continue
		}
		u, _ := chineseUnitValue(r)
		if u >= lastUnit {
			return 0, false
		}
		d := curDigit
		if d == -1 {
			if u == 10 && total == 0 && !sawZero {
				d = 1 // "十", "十一"
			} else {
				return 0, false
			}
		}
		total += d * u
		curDigit = -1
		lastUnit = u
		sawZero = false
	}

	if curDigit != -1 {
		if !sawZero && lastUnit >= 100 && lastUnit <= 1000 {
			// Colloquial form such as "一百五" (= 150) or "一千二" (= 1200).
			total += curDigit * (lastUnit / 10)
		} else {
			total += curDigit
		}
	}
	return total, true
}

func chineseDigitValue(r rune) (int, bool) {
	switch r {
	case '零', '〇':
		return 0, true
	case '一':
		return 1, true
	case '二', '两', '兩':
		return 2, true
	case '三':
		return 3, true
	case '四':
		return 4, true
	case '五':
		return 5, true
	case '六':
		return 6, true
	case '七':
		return 7, true
	case '八':
		return 8, true
	case '九':
		return 9, true
	default:
		return 0, false
	}
}

func chineseUnitValue(r rune) (int, bool) {
	switch r {
	case '十':
		return 10, true
	case '百':
		return 100, true
	case '千':
		return 1000, true
	default:
		return 0, false
	}
}

// --- Line indexing & TOC detection -------------------------------------------

type regLine struct {
	raw       string
	norm      string
	runeStart int
	runeEnd   int
	inFence   bool
	isTable   bool
	isTOC     bool
}

func (l regLine) isBlank() bool {
	return l.norm == ""
}

func (l regLine) isStructuralCandidate() bool {
	return !l.isBlank() && !l.inFence && !l.isTable && !l.isTOC
}

func indexRegulationLines(text string) []regLine {
	rawLines := strings.Split(text, "\n")
	lines := make([]regLine, len(rawLines))
	var fence markdownFence
	pos := 0
	for i, raw := range rawLines {
		rLen := utf8.RuneCountInString(raw)
		inCode, _ := fence.consume(raw)
		norm := ""
		if !inCode {
			norm = normalizeLineForMatch(raw)
		}
		isTable := !inCode && strings.HasPrefix(norm, "|")
		lines[i] = regLine{
			raw:       raw,
			norm:      norm,
			runeStart: pos,
			runeEnd:   pos + rLen,
			inFence:   inCode,
			isTable:   isTable,
		}
		pos += rLen
		if i < len(rawLines)-1 {
			pos++ // newline character
		}
	}
	markTOCLines(lines)
	return lines
}

var (
	reTOCHeader    = regexp.MustCompile(`^目[\s\p{Zs}]*录[\s\p{Zs}:：]*$`)
	reTOCDotLeader = regexp.MustCompile(`[\.…·]{2,}[\s\p{Zs}]*[0-9０-９]{1,4}$`)
	reTOCTrailPage = regexp.MustCompile(`^(.+?)[0-9０-９]{1,4}$`)
)

// markTOCLines detects table-of-contents blocks ("目 录" / "目录" followed by
// page-numbered lines, or consecutive dot-leader lines) and marks them so TOC
// entries never generate fake clauses or inflate marker counts.
func markTOCLines(lines []regLine) {
	n := len(lines)
	for i := 0; i < n; i++ {
		if lines[i].inFence || lines[i].isTable || lines[i].isBlank() {
			continue
		}
		if !reTOCHeader.MatchString(lines[i].norm) {
			continue
		}

		entryCount := 0
		lastEntry := -1
		firstPrefix := ""
		j := i + 1
		for j < n {
			if lines[j].inFence || lines[j].isTable {
				break
			}
			if lines[j].isBlank() {
				j++
				continue
			}
			norm := lines[j].norm
			// If we hit a line that matches the first TOC entry without its
			// trailing page number, the actual document body has started.
			if firstPrefix != "" && sameTOCTitle(norm, firstPrefix) && !isTOCEntryLine(norm) {
				break
			}
			if isTOCEntryLine(norm) {
				if firstPrefix == "" {
					firstPrefix = stripTOCTrailingPage(norm)
				}
				entryCount++
				lastEntry = j
				j++
				continue
			}
			// Allow a single short unnumbered sub-heading inside a TOC only if
			// the next non-blank line is another TOC entry.
			if utf8.RuneCountInString(norm) <= 30 && !looksLikeBodyStart(norm) {
				nextNonBlank := nextNonBlankIndex(lines, j+1)
				if nextNonBlank >= 0 && isTOCEntryLine(lines[nextNonBlank].norm) {
					j++
					continue
				}
			}
			break
		}

		if entryCount >= 2 && lastEntry > i {
			for k := i; k <= lastEntry; k++ {
				lines[k].isTOC = true
			}
			i = lastEntry
		}
	}

	// Also catch headerless dot-leader TOC blocks (>= 3 consecutive entries).
	for i := 0; i < n; i++ {
		if lines[i].isTOC || lines[i].inFence || lines[i].isTable || lines[i].isBlank() {
			continue
		}
		if !isDotLeaderTOCEntry(lines[i].norm) {
			continue
		}
		start := i
		count := 0
		last := i
		for j := i; j < n; j++ {
			if lines[j].isBlank() {
				continue
			}
			if !lines[j].inFence && !lines[j].isTable && isDotLeaderTOCEntry(lines[j].norm) {
				count++
				last = j
				continue
			}
			break
		}
		if count >= 3 {
			for k := start; k <= last; k++ {
				lines[k].isTOC = true
			}
			i = last
		}
	}
}

func nextNonBlankIndex(lines []regLine, start int) int {
	for i := start; i < len(lines); i++ {
		if !lines[i].isBlank() {
			return i
		}
	}
	return -1
}

func isDotLeaderTOCEntry(norm string) bool {
	if utf8.RuneCountInString(norm) > 120 {
		return false
	}
	if strings.ContainsAny(norm, "。！？；=＝≥≤") {
		return false
	}
	return reTOCDotLeader.MatchString(norm)
}

func isTOCEntryLine(norm string) bool {
	if norm == "" || utf8.RuneCountInString(norm) > 120 {
		return false
	}
	if strings.ContainsAny(norm, "。！？；=＝≥≤") {
		return false
	}
	if reTOCDotLeader.MatchString(norm) {
		return true
	}
	m := reTOCTrailPage.FindStringSubmatch(norm)
	if m == nil {
		return false
	}
	prefix := m[1]
	if utf8.RuneCountInString(trimAllSpace(prefix)) < 2 {
		return false
	}
	// Reject numeric/version/code endings like "v1.2" or "2023-01".
	lastRune, _ := utf8.DecodeLastRuneInString(prefix)
	if lastRune == '.' || lastRune == '．' || lastRune == '-' || lastRune == '/' || lastRune == ':' || lastRune == '：' {
		return false
	}
	// Accept trailing page digits immediately after whitespace, CJK, or closing
	// title punctuation (e.g. "填报说明2", "资产及负债22", "（一）20").
	return unicode.IsSpace(lastRune) || lastRune == '\u3000' ||
		unicode.Is(unicode.Han, lastRune) ||
		lastRune == '》' || lastRune == '）' || lastRune == ')' || lastRune == '】' || lastRune == ']'
}

func stripTOCTrailingPage(norm string) string {
	s := reTOCDotLeader.ReplaceAllString(norm, "")
	if s == norm {
		if m := reTOCTrailPage.FindStringSubmatch(norm); m != nil {
			s = m[1]
		}
	}
	return collapseSpaces(s)
}

func sameTOCTitle(lineNorm, tocPrefix string) bool {
	return collapseSpaces(lineNorm) == tocPrefix
}

func looksLikeBodyStart(norm string) bool {
	if _, _, ok := matchFilingPart(norm); ok {
		return true
	}
	if _, _, _, ok := matchArticle(norm); ok {
		return true
	}
	if _, _, _, _, ok := matchFilingIndicator(norm, false); ok {
		return true
	}
	return false
}

// --- Structural pattern matchers ---------------------------------------------

var (
	rePartHeading    = regexp.MustCompile(`^第[\s\p{Zs}]*([一二三四五六七八九十百千零〇0-9０-９]+)[\s\p{Zs}]*编(?:[\s\p{Zs}:：、](.*))?$`)
	reChapterHeading = regexp.MustCompile(`^第[\s\p{Zs}]*([一二三四五六七八九十百千零〇0-9０-９]+)[\s\p{Zs}]*章(?:[\s\p{Zs}:：、](.*))?$`)
	reSectionHeading = regexp.MustCompile(`^第[\s\p{Zs}]*([一二三四五六七八九十百千零〇0-9０-９]+)[\s\p{Zs}]*[节節](?:[\s\p{Zs}:：、](.*))?$`)
	reArticleLine    = regexp.MustCompile(`^第[\s\p{Zs}]*([一二三四五六七八九十百千零〇0-9０-９]+)[\s\p{Zs}]*条(.*)$`)
	reItemChinese    = regexp.MustCompile(`^[（(][\s\p{Zs}]*([一二三四五六七八九十百千零〇]+)[\s\p{Zs}]*[）)](.*)$`)
	reItemArabic     = regexp.MustCompile(`^[（(][\s\p{Zs}]*([0-9０-９]{1,3})[\s\p{Zs}]*[）)](.*)$`)
	reSubItemArabic  = regexp.MustCompile(`^([0-9０-９]{1,3})[\.．、](.*)$`)
	reAttachmentNum  = regexp.MustCompile(`^附[\s\p{Zs}]*[件录表][\s\p{Zs}]*([0-9０-９一二三四五六七八九十百千零〇]+)(?:[\s\p{Zs}:：.．、\-—](.*))?$`)
	reAttachmentBare = regexp.MustCompile(`^附[\s\p{Zs}]*[件录表]$`)
	reQAHeading      = regexp.MustCompile(`^.{0,60}(?:答记者问|政策解读|修订说明|起草说明)$`)

	reFilingReport  = regexp.MustCompile(`^([A-Za-z][0-9]{1,2}[A-Za-z0-9_\-()（）]{0,14})[\s\p{Zs}]*《([^》]{2,80})》[\s\p{Zs}]*(?:填报说明)?$`)
	reFilingPart    = regexp.MustCompile(`^第[\s\p{Zs}]*([一二三四五六七八九十百千零〇0-9０-９]+)[\s\p{Zs}]*部分(?:[\s\p{Zs}:：、.．](.*))?$`)
	reFilingSubPart = regexp.MustCompile(`^\[第[IⅠIIⅡIIIⅢIVⅣVⅤVIⅥVIIⅦVIIIⅧIXⅨXⅩ一二三四五六七八九十、,，\s\p{Zs}]+部分\]$`)
	reBracketOuter  = regexp.MustCompile(`^\[([^\[\]]{1,140})\](.*)$`)
	reRangeBracket  = regexp.MustCompile(`^-\[([^\[\]]{1,140})\][\s\p{Zs}]*[:：]`)
	reLeadingQizhon = regexp.MustCompile(`^其中[\s\p{Zs}:：,，]*`)
	reIndicatorCode = regexp.MustCompile(`^([A-Za-z][0-9A-Za-z]*(?:\.[0-9A-Za-z]+)*|[0-9]+(?:\.[0-9A-Za-z]+)*)\.?`)

	reOutlineL1 = regexp.MustCompile(`^([一二三四五六七八九十百千零〇]+)、[\s\p{Zs}]*(.+)$`)
)

// articleRefPrefixes are words that follow "第X条" without a separator when the
// line is an amendment description or prose cross-reference rather than an
// article definition.
var articleRefPrefixes = []string{
	"修改", "增加", "删去", "删除", "改为", "中的", "所称",
	"规定", "第", "至", "和", "与", "、", "的", "或者", "及",
}

func matchPartHeading(norm string) (int, string, bool) {
	return matchDivisionHeading(norm, rePartHeading, "编")
}

func matchChapterHeading(norm string) (int, string, bool) {
	return matchDivisionHeading(norm, reChapterHeading, "章")
}

func matchSectionHeading(norm string) (int, string, bool) {
	return matchDivisionHeading(norm, reSectionHeading, "节")
}

func matchDivisionHeading(norm string, pat *regexp.Regexp, unit string) (int, string, bool) {
	if utf8.RuneCountInString(norm) > 60 || strings.ContainsRune(norm, '。') {
		return 0, "", false
	}
	m := pat.FindStringSubmatch(norm)
	if m == nil {
		return 0, "", false
	}
	n, ok := parseChineseNumeral(m[1])
	if !ok || n <= 0 {
		return 0, "", false
	}
	numText := removeAllSpaces(m[1])
	title := collapseSpaces(m[2])
	label := "第" + numText + unit
	if title != "" {
		label += " " + title
	}
	return n, label, true
}

func matchArticle(norm string) (num int, label string, body string, ok bool) {
	m := reArticleLine.FindStringSubmatch(norm)
	if m == nil {
		return 0, "", "", false
	}
	n, parsed := parseChineseNumeral(m[1])
	if !parsed || n <= 0 {
		return 0, "", "", false
	}
	rest := m[2]
	if rest != "" {
		first, _ := utf8.DecodeRuneInString(rest)
		hasSep := unicode.IsSpace(first) || first == '\u3000' || first == '\u00a0' ||
			first == '【' || first == '（' || first == '(' ||
			first == '：' || first == ':' || first == '、' || first == '.' || first == '．'
		if !hasSep {
			for _, bad := range articleRefPrefixes {
				if strings.HasPrefix(rest, bad) {
					return 0, "", "", false
				}
			}
		}
	}
	numText := normalizeFullWidthDigits(removeAllSpaces(m[1]))
	return n, "第" + numText + "条", trimAllSpace(rest), true
}

func matchItemChinese(norm string) (num int, rawNum string, body string, ok bool) {
	m := reItemChinese.FindStringSubmatch(norm)
	if m == nil {
		return 0, "", "", false
	}
	n, parsed := parseChineseNumeral(m[1])
	if !parsed || n <= 0 {
		return 0, "", "", false
	}
	return n, removeAllSpaces(m[1]), trimAllSpace(m[2]), true
}

func matchItemArabic(norm string) (num int, rawNum string, body string, ok bool) {
	m := reItemArabic.FindStringSubmatch(norm)
	if m == nil {
		return 0, "", "", false
	}
	n, parsed := parseChineseNumeral(m[1])
	if !parsed || n <= 0 {
		return 0, "", "", false
	}
	return n, normalizeFullWidthDigits(removeAllSpaces(m[1])), trimAllSpace(m[2]), true
}

func matchSubItem(norm string) (num int, body string, ok bool) {
	m := reSubItemArabic.FindStringSubmatch(norm)
	if m == nil {
		return 0, "", false
	}
	rest := m[2]
	// Reject decimal numbers like "1.5%" or multi-level numbers like "3.2.2".
	if rest != "" {
		r, _ := utf8.DecodeRuneInString(rest)
		if (r >= '0' && r <= '9') || (r >= '０' && r <= '９') {
			return 0, "", false
		}
	}
	body = trimAllSpace(rest)
	if body == "" {
		return 0, "", false
	}
	n, parsed := parseChineseNumeral(m[1])
	if !parsed || n <= 0 || n > 200 {
		return 0, "", false
	}
	return n, body, true
}

func matchAttachment(lines []regLine, idx int) (num int, label string, ok bool) {
	norm := lines[idx].norm
	if utf8.RuneCountInString(norm) > 80 || strings.ContainsRune(norm, '。') {
		return 0, "", false
	}
	if strings.HasSuffix(norm, "（略）") || strings.HasSuffix(norm, "(略)") {
		return 0, "", false
	}
	if m := reAttachmentNum.FindStringSubmatch(norm); m != nil {
		n, parsed := parseChineseNumeral(m[1])
		if !parsed || n <= 0 {
			return 0, "", false
		}
		title := collapseSpaces(m[2])
		lbl := fmt.Sprintf("附件%d", n)
		if title != "" {
			lbl += " " + title
		}
		return n, lbl, true
	}
	if reAttachmentBare.MatchString(norm) {
		// Recognize bare "附件" only when followed by substantial structure or a table.
		lookahead := 0
		for j := idx + 1; j < len(lines) && lookahead < 10; j++ {
			if lines[j].isBlank() {
				continue
			}
			lookahead++
			if lines[j].isTable {
				return 0, "附件", true
			}
			if lines[j].isStructuralCandidate() {
				if _, _, _, isArt := matchArticle(lines[j].norm); isArt {
					return 0, "附件", true
				}
				if _, _, _, isOut := matchOutlineL1(lines[j].norm); isOut {
					return 0, "附件", true
				}
				if _, _, _, _, isInd := matchFilingIndicator(lines[j].norm, false); isInd {
					return 0, "附件", true
				}
			}
		}
	}
	return 0, "", false
}

func matchQAHeading(norm string) (string, bool) {
	if utf8.RuneCountInString(norm) > 60 || strings.ContainsRune(norm, '。') {
		return "", false
	}
	if reQAHeading.MatchString(norm) {
		return collapseSpaces(norm), true
	}
	return "", false
}

func matchFilingReport(norm string) (code string, display string, ok bool) {
	if utf8.RuneCountInString(norm) > 100 || strings.ContainsRune(norm, '。') {
		return "", "", false
	}
	m := reFilingReport.FindStringSubmatch(norm)
	if m == nil {
		return "", "", false
	}
	code = sanitizeReportCode(m[1])
	if code == "" {
		return "", "", false
	}
	return code, collapseSpaces(norm), true
}

func sanitizeReportCode(raw string) string {
	raw = normalizeFullWidthDigits(raw)
	var sb strings.Builder
	for _, r := range raw {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-':
			sb.WriteRune(r)
		case r == '(' || r == ')' || r == '（' || r == '）':
			// Drop parens so "G4A-1(b)" becomes clean identifier "G4A-1b".
		}
	}
	return sb.String()
}

func matchFilingPart(norm string) (num int, label string, ok bool) {
	if utf8.RuneCountInString(norm) > 50 || strings.ContainsRune(norm, '。') {
		return 0, "", false
	}
	m := reFilingPart.FindStringSubmatch(norm)
	if m == nil {
		return 0, "", false
	}
	n, parsed := parseChineseNumeral(m[1])
	if !parsed || n <= 0 {
		return 0, "", false
	}
	numText := normalizeFullWidthDigits(removeAllSpaces(m[1]))
	title := collapseSpaces(m[2])
	lbl := "第" + numText + "部分"
	if title != "" {
		lbl += "：" + title
	}
	return n, lbl, true
}

func matchFilingIndicator(norm string, allowUncoded bool) (code string, label string, isCoded bool, body string, ok bool) {
	if reFilingSubPart.MatchString(norm) {
		return "", "", false, "", false
	}
	m := reBracketOuter.FindStringSubmatch(norm)
	if m == nil {
		return "", "", false, "", false
	}
	inner := collapseSpaces(m[1])
	rest := trimAllSpace(m[2])
	if inner == "" || strings.EqualFold(inner, "TABLE") {
		return "", "", false, "", false
	}

	// Reject validation formula lines such as "[4.1]=[4.1.1]+[4.1.2]" or "[4.1]≥[4.1.1]".
	if rest != "" {
		first, _ := utf8.DecodeRuneInString(rest)
		switch first {
		case '=', '＝', '≥', '≤', '>', '<', '＞', '＜', '+', '×', '÷':
			return "", "", false, "", false
		}
	}

	// Accept standalone "[header]", inline "[header]: body", or range "[a]-[b]: body".
	rangeEndCode := ""
	switch {
	case rest == "":
		body = ""
	case strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, "："):
		_, sz := utf8.DecodeRuneInString(rest)
		body = trimAllSpace(rest[sz:])
	case reRangeBracket.MatchString(rest):
		rm := reRangeBracket.FindStringSubmatchIndex(rest)
		rangeInner := collapseSpaces(rest[rm[2]:rm[3]])
		rangeEndCode = extractIndicatorCode(rangeInner)
		body = trimAllSpace(rest[rm[1]:])
	default:
		// Prose starting with "[1.xxx]与[2.xxx]..." is not an indicator block.
		return "", "", false, "", false
	}

	code = extractIndicatorCode(inner)
	if code != "" {
		if rangeEndCode != "" {
			code = code + "-" + rangeEndCode
		}
		return code, truncateRunes("["+inner+"]", 64), true, body, true
	}

	if allowUncoded && rest != "" && hasHanRune(inner) {
		return "", truncateRunes("["+inner+"]", 64), false, body, true
	}
	return "", "", false, "", false
}

func extractIndicatorCode(inner string) string {
	s := reLeadingQizhon.ReplaceAllString(inner, "")
	s = normalizeFullWidthDigits(s)
	s = strings.ReplaceAll(s, "．", ".")
	m := reIndicatorCode.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	code := strings.TrimSuffix(m[1], ".")
	// Require either a dot/digit or non-empty descriptive text after a single
	// letter (e.g. "[Y.是否需要...]" has ".", "[Y.1...]" has ".1").
	if len(code) == 1 && ((code[0] >= 'A' && code[0] <= 'Z') || (code[0] >= 'a' && code[0] <= 'z')) {
		rest := strings.TrimPrefix(s, m[0])
		if !strings.HasPrefix(m[0], code+".") && trimAllSpace(rest) == "" {
			return ""
		}
	}
	return code
}

func matchOutlineL1(norm string) (num int, rawNum string, body string, ok bool) {
	m := reOutlineL1.FindStringSubmatch(norm)
	if m == nil {
		return 0, "", "", false
	}
	n, parsed := parseChineseNumeral(m[1])
	if !parsed || n <= 0 || n > 99 {
		return 0, "", "", false
	}
	return n, removeAllSpaces(m[1]), trimAllSpace(m[2]), true
}

func hasHanRune(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// --- Archetype detection -----------------------------------------------------

type regArchetype int

const (
	archetypeNone regArchetype = iota
	archetypeStatute
	archetypeFiling
	archetypeOutline
)

type archetypeStats struct {
	articles     int
	indicators   int
	filingParts  int
	reports      int
	outlineL1    int
	hasFilingKey bool
}

func detectRegulationArchetype(lines []regLine) (regArchetype, archetypeStats) {
	var mainSt, totalSt archetypeStats
	inAttachment := false
	inValidationPart := false

	for i, l := range lines {
		if !l.isStructuralCandidate() {
			continue
		}
		if _, _, ok := matchAttachment(lines, i); ok {
			inAttachment = true
			continue
		}
		if _, _, ok := matchFilingReport(l.norm); ok {
			totalSt.reports++
			if !inAttachment {
				mainSt.reports++
			}
			inValidationPart = false
			continue
		}
		if _, lbl, ok := matchFilingPart(l.norm); ok {
			totalSt.filingParts++
			if !inAttachment {
				mainSt.filingParts++
			}
			inValidationPart = strings.Contains(lbl, "核对关系")
			continue
		}
		if strings.Contains(l.norm, "填报说明") {
			totalSt.hasFilingKey = true
			if !inAttachment {
				mainSt.hasFilingKey = true
			}
		}
		if _, _, _, ok := matchArticle(l.norm); ok {
			totalSt.articles++
			if !inAttachment {
				mainSt.articles++
			}
		}
		if !inValidationPart {
			if _, _, coded, _, ok := matchFilingIndicator(l.norm, false); ok && coded {
				totalSt.indicators++
				if !inAttachment {
					mainSt.indicators++
				}
			}
		}
		if _, _, _, ok := matchOutlineL1(l.norm); ok {
			totalSt.outlineL1++
			if !inAttachment {
				mainSt.outlineL1++
			}
		}
	}

	// Prefer the main body's archetype (before any 附件N) so an official notice
	// ("一、二、三、") that attaches a statute ("附件2 第一条..第三条") is parsed
	// as an Outline notice with a statute attachment rather than swallowing the
	// notice body into preamble.
	if arch := chooseArchetype(mainSt); arch != archetypeNone {
		return arch, totalSt
	}
	return chooseArchetype(totalSt), totalSt
}

func chooseArchetype(st archetypeStats) regArchetype {
	// Priority 1: Statute (第X条)
	if st.articles >= 3 && st.articles >= st.indicators {
		return archetypeStatute
	}
	// Priority 2: 1104 / Reporting Filing Instructions (填报说明)
	if st.indicators >= 3 || (st.filingParts >= 2 && (st.indicators >= 1 || st.reports >= 1 || st.hasFilingKey)) {
		return archetypeFiling
	}
	// Priority 3: Official Notice / Guideline Outline (一、二、三、)
	if st.outlineL1 >= 3 {
		return archetypeOutline
	}
	return archetypeNone
}

// --- Structural AST ----------------------------------------------------------

type regNode struct {
	Kind       string
	ClauseKey  string
	Label      string
	Breadcrumb []string
	LeadIn     string
	LineStart  int // inclusive
	LineEnd    int // exclusive
	OwnEnd     int // exclusive end of own header/lead-in lines before first child
	HeaderEnd  int // exclusive end of pure title/header lines already captured in Breadcrumb
	RuneStart  int
	RuneEnd    int
	Children   []*regNode
}

func formatTitleSegment(docTitle string) string {
	t := collapseSpaces(docTitle)
	if t == "" {
		return ""
	}
	if strings.Contains(t, "《") {
		return t
	}
	return "《" + t + "》"
}

func buildBreadcrumb(docSeg string, parts ...string) []string {
	out := make([]string, 0, 1+len(parts))
	if docSeg != "" {
		out = append(out, docSeg)
	}
	for _, p := range parts {
		p = collapseSpaces(p)
		if p == "" {
			continue
		}
		if len(out) > 0 && out[len(out)-1] == p {
			continue
		}
		out = append(out, p)
	}
	return out
}

func formatBreadcrumb(segments []string, premise string) string {
	header := ""
	if len(segments) > 0 {
		header = "[" + strings.Join(segments, " > ") + "]"
	}
	premise = trimAllSpace(premise)
	if premise == "" {
		return header
	}
	if header == "" {
		return premise
	}
	return header + "\n" + premise
}

func extractPremise(text string) string {
	s := collapseSpaces(text)
	if s == "" {
		return ""
	}
	if !strings.HasSuffix(s, "：") && !strings.HasSuffix(s, ":") {
		return ""
	}
	// Keep concise: if a multi-sentence lead-in exceeds 160 runes, retain the
	// final sentence leading into the colon.
	if runeLen(s) > 160 {
		if idx := strings.LastIndex(s, "。"); idx >= 0 && idx+len("。") < len(s) {
			tail := trimAllSpace(s[idx+len("。"):])
			if tail != "" {
				s = tail
			}
		}
		if runeLen(s) > 160 {
			runes := []rune(s)
			s = string(runes[len(runes)-160:])
		}
	}
	return s
}

func makePreambleNodes(lines []regLine, docSeg string, endLine int) []*regNode {
	if endLine <= 0 {
		return nil
	}
	if endLine > len(lines) {
		endLine = len(lines)
	}
	var runs [][2]int
	runStart := -1
	runEnd := -1
	for i := 0; i < endLine; i++ {
		if lines[i].isTOC {
			if runStart >= 0 {
				runs = append(runs, [2]int{runStart, runEnd + 1})
				runStart, runEnd = -1, -1
			}
			continue
		}
		if lines[i].isBlank() {
			continue
		}
		if runStart < 0 {
			runStart = i
		}
		runEnd = i
	}
	if runStart >= 0 {
		runs = append(runs, [2]int{runStart, runEnd + 1})
	}
	if len(runs) == 0 {
		return nil
	}

	nodes := make([]*regNode, 0, len(runs))
	for _, r := range runs {
		first, last := trimLineBounds(lines, r[0], r[1])
		if first < 0 {
			continue
		}
		// Skip tiny 1-line cover titles immediately preceding a TOC when later
		// preamble/body content exists (already carried in DocumentTitle).
		if len(runs) > 1 && first == last && r[1] < endLine && lines[r[1]].isTOC &&
			utf8.RuneCountInString(lines[first].norm) < 50 {
			continue
		}
		nodes = append(nodes, &regNode{
			Kind:       "preamble",
			ClauseKey:  "preamble",
			Label:      "前言",
			Breadcrumb: buildBreadcrumb(docSeg, "前言"),
			LineStart:  first,
			LineEnd:    last + 1,
			OwnEnd:     last + 1,
			RuneStart:  lines[first].runeStart,
			RuneEnd:    lines[last].runeEnd,
		})
	}
	return nodes
}

// trimLineBounds returns the first and last non-blank, non-TOC line indices in
// [start, end), or (-1, -1) if none exist.
func trimLineBounds(lines []regLine, start, end int) (int, int) {
	if start < 0 {
		start = 0
	}
	if end > len(lines) {
		end = len(lines)
	}
	first := -1
	last := -1
	for i := start; i < end; i++ {
		if lines[i].isTOC || lines[i].isBlank() {
			continue
		}
		if first == -1 {
			first = i
		}
		last = i
	}
	return first, last
}

// finalizeNodeBounds recursively normalizes LineStart/LineEnd/OwnEnd/RuneStart/RuneEnd
// across the tree so every node maps cleanly to exact original rune offsets.
func finalizeNodeBounds(node *regNode, lines []regLine) {
	for _, ch := range node.Children {
		finalizeNodeBounds(ch, lines)
	}
	if len(node.Children) > 0 {
		node.OwnEnd = node.Children[0].LineStart
		first, last := trimLineBounds(lines, node.LineStart, node.LineEnd)
		if first >= 0 {
			node.LineStart = first
			node.LineEnd = last + 1
			node.RuneStart = lines[first].runeStart
			node.RuneEnd = lines[last].runeEnd
		}
		return
	}
	first, last := trimLineBounds(lines, node.LineStart, node.LineEnd)
	if first >= 0 {
		node.LineStart = first
		node.LineEnd = last + 1
		node.OwnEnd = last + 1
		node.RuneStart = lines[first].runeStart
		node.RuneEnd = lines[last].runeEnd
	}
}

// deduplicateNodeKeys guarantees distinct sibling/document AST nodes never
// collide on ClauseKey (e.g. regulatory typos where two indicators share 4.2.1),
// while preserving identical keys when one single node later splits into chunks.
func deduplicateNodeKeys(root *regNode) {
	seen := make(map[string]int)
	var walk func(n *regNode)
	walk = func(n *regNode) {
		if n.ClauseKey != "" {
			seen[n.ClauseKey]++
			if seen[n.ClauseKey] > 1 {
				n.ClauseKey = fmt.Sprintf("%s#%d", n.ClauseKey, seen[n.ClauseKey])
			}
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	walk(root)
}

// --- Parser 1: Statute / Regulation (第X条) -----------------------------------

func parseStatuteAST(lines []regLine, docSeg string) *regNode {
	root := &regNode{
		Kind:       "root",
		Breadcrumb: buildBreadcrumb(docSeg),
		LineStart:  0,
		LineEnd:    len(lines),
	}

	var (
		curPart    string
		curChapter string
		curSection string
		attPrefix  string
		attLabel   string
		attAutoNum int
		inQA       bool
		qaLabel    string

		curContainer *regNode = root
		curArticle   *regNode
		curPara      *regNode
		curItem      *regNode
		curSubItem   *regNode

		firstStructLine = -1
		paraCount       = 0
		sawItemInPara   = false
		termDefMode     = false
	)

	closeSubItem := func(endLine int) {
		if curSubItem != nil {
			curSubItem.LineEnd = endLine
			curSubItem = nil
		}
	}
	closeItem := func(endLine int) {
		closeSubItem(endLine)
		if curItem != nil {
			curItem.LineEnd = endLine
			curItem = nil
		}
	}
	closePara := func(endLine int) {
		closeItem(endLine)
		if curPara != nil {
			curPara.LineEnd = endLine
			curPara = nil
		}
		sawItemInPara = false
	}
	closeArticle := func(endLine int) {
		closePara(endLine)
		if curArticle != nil {
			curArticle.LineEnd = endLine
			curArticle = nil
		}
		paraCount = 0
		termDefMode = false
	}
	closeContainer := func(endLine int) {
		closeArticle(endLine)
		if curContainer != nil && curContainer != root {
			curContainer.LineEnd = endLine
		}
		curContainer = root
	}

	activeBreadcrumb := func(extra ...string) []string {
		segs := make([]string, 0, 6)
		if attLabel != "" {
			segs = append(segs, attLabel)
		} else if inQA && qaLabel != "" {
			segs = append(segs, qaLabel)
		}
		if curPart != "" {
			segs = append(segs, curPart)
		}
		if curChapter != "" {
			segs = append(segs, curChapter)
		}
		if curSection != "" {
			segs = append(segs, curSection)
		}
		segs = append(segs, extra...)
		return buildBreadcrumb(docSeg, segs...)
	}

	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if l.isTOC || l.isBlank() {
			continue
		}
		if l.inFence || l.isTable {
			// Code/table lines always stay attached to the active node.
			continue
		}

		// 1. Attachment boundary (附件N)
		if attNum, aLbl, ok := matchAttachment(lines, i); ok {
			if firstStructLine == -1 {
				firstStructLine = i
			}
			closeContainer(i)
			if attNum <= 0 {
				attAutoNum++
				attNum = attAutoNum
				aLbl = fmt.Sprintf("附件%d", attNum)
			} else if attNum > attAutoNum {
				attAutoNum = attNum
			}
			attPrefix = fmt.Sprintf("att%d", attNum)
			attLabel = truncateRunes(aLbl, 64)
			curPart, curChapter, curSection = "", "", ""
			inQA, qaLabel = false, ""

			// Check if next non-blank line is an attachment subtitle (short line, not a marker).
			ownEnd := i + 1
			if nextIdx := nextNonBlankIndex(lines, i+1); nextIdx >= 0 && !lines[nextIdx].isTable && !lines[nextIdx].inFence {
				nextNorm := lines[nextIdx].norm
				if utf8.RuneCountInString(nextNorm) <= 50 && !strings.ContainsRune(nextNorm, '。') &&
					!looksLikeAnyStatuteOrOutlineMarker(nextNorm) {
					if aLbl == fmt.Sprintf("附件%d", attNum) {
						attLabel = truncateRunes(aLbl+" "+collapseSpaces(nextNorm), 64)
					}
					ownEnd = nextIdx + 1
				}
			}

			attNode := &regNode{
				Kind:       "attachment",
				ClauseKey:  attPrefix,
				Label:      attLabel,
				Breadcrumb: buildBreadcrumb(docSeg, attLabel),
				LineStart:  i,
				LineEnd:    len(lines),
				OwnEnd:     ownEnd,
				HeaderEnd:  ownEnd,
			}
			root.Children = append(root.Children, attNode)
			curContainer = attNode
			continue
		}

		// 2. Trailing Q&A / explanatory press release after articles started (答记者问)
		if firstStructLine >= 0 && attPrefix == "" && !inQA {
			if qLbl, ok := matchQAHeading(l.norm); ok {
				closeContainer(i)
				inQA = true
				qaLabel = truncateRunes(qLbl, 64)
				curPart, curChapter, curSection = "", "", ""
				qaNode := &regNode{
					Kind:       "qa",
					ClauseKey:  "qa",
					Label:      qaLabel,
					Breadcrumb: buildBreadcrumb(docSeg, qaLabel),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
					HeaderEnd:  i + 1,
				}
				root.Children = append(root.Children, qaNode)
				curContainer = qaNode
				continue
			}
		}

		// 3. Part / Chapter / Section headings (breadcrumb ONLY, never in ClauseKey)
		if _, lbl, ok := matchPartHeading(l.norm); ok {
			if firstStructLine == -1 {
				firstStructLine = i
			}
			closeArticle(i)
			curPart, curChapter, curSection = lbl, "", ""
			continue
		}
		if _, lbl, ok := matchChapterHeading(l.norm); ok {
			if firstStructLine == -1 {
				firstStructLine = i
			}
			closeArticle(i)
			curChapter, curSection = lbl, ""
			continue
		}
		if _, lbl, ok := matchSectionHeading(l.norm); ok {
			if firstStructLine == -1 {
				firstStructLine = i
			}
			closeArticle(i)
			curSection = lbl
			continue
		}

		// 4. Inside Attachment or QA that uses Outline style ("一、二、三、") instead of 第X条
		if (attPrefix != "" || inQA) && curArticle == nil {
			if n, rawNum, body, ok := matchOutlineL1(l.norm); ok {
				closeArticle(i)
				basePrefix := attPrefix
				if inQA {
					basePrefix = "qa"
				}
				secKey := fmt.Sprintf("%s.s%d", basePrefix, n)
				secLbl := buildOutlineLabel(rawNum+"、", body)
				secNode := &regNode{
					Kind:       "section",
					ClauseKey:  secKey,
					Label:      secLbl,
					Breadcrumb: activeBreadcrumb(secLbl),
					LeadIn:     extractPremise(body),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
				}
				curContainer.Children = append(curContainer.Children, secNode)
				curArticle = secNode
				paraCount = 0
				continue
			}
		}

		// 5. Article (第X条)
		if artNum, artLbl, body, ok := matchArticle(l.norm); ok {
			if firstStructLine == -1 {
				firstStructLine = i
			}
			closeArticle(i)
			key := fmt.Sprintf("a%d", artNum)
			if attPrefix != "" {
				key = fmt.Sprintf("%s.a%d", attPrefix, artNum)
			}
			artNode := &regNode{
				Kind:       "article",
				ClauseKey:  key,
				Label:      artLbl,
				Breadcrumb: activeBreadcrumb(artLbl),
				LineStart:  i,
				LineEnd:    len(lines),
				OwnEnd:     i + 1,
			}
			curContainer.Children = append(curContainer.Children, artNode)
			curArticle = artNode
			paraCount = 0
			sawItemInPara = false
			termDefMode = false

			// Check for term-definition lead-in ("本办法下列用语的含义：" followed
			// by unnumbered paragraphs instead of "（一）" items).
			premise := extractPremise(body)
			if premise != "" && nextNonBlankIsUnnumberedDef(lines, i+1) {
				artNode.LeadIn = premise
				termDefMode = true
			} else {
				paraCount = 1
				kKey := key + ".k1"
				kLbl := artLbl + "第一款"
				pNode := &regNode{
					Kind:       "paragraph",
					ClauseKey:  kKey,
					Label:      kLbl,
					Breadcrumb: activeBreadcrumb(artLbl),
					LeadIn:     premise,
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
				}
				artNode.Children = append(artNode.Children, pNode)
				curPara = pNode
			}
			continue
		}

		// 6. Inside an Attachment/QA outline section ("sN")
		if curArticle != nil && curArticle.Kind == "section" {
			// Check if another "一、" outline starts.
			if n, rawNum, body, ok := matchOutlineL1(l.norm); ok {
				closeArticle(i)
				basePrefix := attPrefix
				if inQA {
					basePrefix = "qa"
				}
				secKey := fmt.Sprintf("%s.s%d", basePrefix, n)
				secLbl := buildOutlineLabel(rawNum+"、", body)
				secNode := &regNode{
					Kind:       "section",
					ClauseKey:  secKey,
					Label:      secLbl,
					Breadcrumb: activeBreadcrumb(secLbl),
					LeadIn:     extractPremise(body),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
				}
				curContainer.Children = append(curContainer.Children, secNode)
				curArticle = secNode
				continue
			}
			if n, rawNum, body, ok := matchItemChinese(l.norm); ok {
				closeItem(i)
				pKey := fmt.Sprintf("%s.p%d", curArticle.ClauseKey, n)
				pLbl := buildOutlineLabel("（"+rawNum+"）", body)
				itemNode := &regNode{
					Kind:       "subsection",
					ClauseKey:  pKey,
					Label:      pLbl,
					Breadcrumb: appendClone(curArticle.Breadcrumb, pLbl),
					LeadIn:     extractPremise(body),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
				}
				curArticle.Children = append(curArticle.Children, itemNode)
				curItem = itemNode
				continue
			}
			if n, body, ok := matchSubItem(l.norm); ok && curItem != nil {
				closeSubItem(i)
				mKey := fmt.Sprintf("%s.m%d", curItem.ClauseKey, n)
				mLbl := fmt.Sprintf("第%d目", n)
				subNode := &regNode{
					Kind:       "subitem",
					ClauseKey:  mKey,
					Label:      mLbl,
					Breadcrumb: appendClone(curItem.Breadcrumb, mLbl),
					LeadIn:     extractPremise(body),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
				}
				curItem.Children = append(curItem.Children, subNode)
				curSubItem = subNode
				continue
			}
			continue
		}

		// 7. Inside an Article (第X条): items (（一）项), sub-items (1.目), and paragraphs (款)
		if curArticle != nil && curArticle.Kind == "article" {
			// Item (（一）项)
			if itemNum, rawNum, body, ok := matchItemChinese(l.norm); ok {
				if curPara == nil {
					paraCount++
					kKey := fmt.Sprintf("%s.k%d", curArticle.ClauseKey, paraCount)
					kLbl := fmt.Sprintf("%s第%s款", curArticle.Label, toSimpleChinese(paraCount))
					pNode := &regNode{
						Kind:       "paragraph",
						ClauseKey:  kKey,
						Label:      kLbl,
						Breadcrumb: curArticle.Breadcrumb,
						LeadIn:     curArticle.LeadIn,
						LineStart:  i,
						LineEnd:    len(lines),
						OwnEnd:     i,
					}
					curArticle.Children = append(curArticle.Children, pNode)
					curPara = pNode
				}
				closeItem(i)
				sawItemInPara = true
				xKey := fmt.Sprintf("%s.x%d", curPara.ClauseKey, itemNum)
				xLbl := fmt.Sprintf("%s第（%s）项", curPara.Label, rawNum)
				itemNode := &regNode{
					Kind:       "item",
					ClauseKey:  xKey,
					Label:      truncateRunes(xLbl, 64),
					Breadcrumb: curPara.Breadcrumb,
					LeadIn:     extractPremise(body),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
				}
				curPara.Children = append(curPara.Children, itemNode)
				curItem = itemNode
				continue
			}

			// Sub-item (1.目 or （1）目) inside an item
			if curItem != nil {
				if subNum, body, ok := matchSubItem(l.norm); ok {
					closeSubItem(i)
					mKey := fmt.Sprintf("%s.m%d", curItem.ClauseKey, subNum)
					mLbl := fmt.Sprintf("%s第%d目", curItem.Label, subNum)
					subNode := &regNode{
						Kind:       "subitem",
						ClauseKey:  mKey,
						Label:      truncateRunes(mLbl, 64),
						Breadcrumb: curItem.Breadcrumb,
						LeadIn:     extractPremise(body),
						LineStart:  i,
						LineEnd:    len(lines),
						OwnEnd:     i + 1,
					}
					curItem.Children = append(curItem.Children, subNode)
					curSubItem = subNode
					continue
				}
				if subNum, _, body, ok := matchItemArabic(l.norm); ok {
					closeSubItem(i)
					mKey := fmt.Sprintf("%s.m%d", curItem.ClauseKey, subNum)
					mLbl := fmt.Sprintf("%s第%d目", curItem.Label, subNum)
					subNode := &regNode{
						Kind:       "subitem",
						ClauseKey:  mKey,
						Label:      truncateRunes(mLbl, 64),
						Breadcrumb: curItem.Breadcrumb,
						LeadIn:     extractPremise(body),
						LineStart:  i,
						LineEnd:    len(lines),
						OwnEnd:     i + 1,
					}
					curItem.Children = append(curItem.Children, subNode)
					curSubItem = subNode
					continue
				}
			}

			// Arabic item (1. / （1）) directly under a lead-in paragraph with no （一）
			if curPara != nil && curItem == nil && curPara.LeadIn != "" {
				if subNum, body, ok := matchSubItem(l.norm); ok {
					sawItemInPara = true
					xKey := fmt.Sprintf("%s.x%d", curPara.ClauseKey, subNum)
					xLbl := fmt.Sprintf("%s第%d项", curPara.Label, subNum)
					itemNode := &regNode{
						Kind:       "item",
						ClauseKey:  xKey,
						Label:      truncateRunes(xLbl, 64),
						Breadcrumb: curPara.Breadcrumb,
						LeadIn:     extractPremise(body),
						LineStart:  i,
						LineEnd:    len(lines),
						OwnEnd:     i + 1,
					}
					curPara.Children = append(curPara.Children, itemNode)
					curItem = itemNode
					continue
				}
				if subNum, rawNum, body, ok := matchItemArabic(l.norm); ok {
					sawItemInPara = true
					xKey := fmt.Sprintf("%s.x%d", curPara.ClauseKey, subNum)
					xLbl := fmt.Sprintf("%s第（%s）项", curPara.Label, rawNum)
					itemNode := &regNode{
						Kind:       "item",
						ClauseKey:  xKey,
						Label:      truncateRunes(xLbl, 64),
						Breadcrumb: curPara.Breadcrumb,
						LeadIn:     extractPremise(body),
						LineStart:  i,
						LineEnd:    len(lines),
						OwnEnd:     i + 1,
					}
					curPara.Children = append(curPara.Children, itemNode)
					curItem = itemNode
					continue
				}
			}

			// Term-definition article: each unnumbered line is a sibling definition paragraph.
			if termDefMode {
				closePara(i)
				paraCount++
				kKey := fmt.Sprintf("%s.k%d", curArticle.ClauseKey, paraCount)
				kLbl := fmt.Sprintf("%s第%s款", curArticle.Label, toSimpleChinese(paraCount))
				pNode := &regNode{
					Kind:       "paragraph",
					ClauseKey:  kKey,
					Label:      truncateRunes(kLbl, 64),
					Breadcrumb: curArticle.Breadcrumb,
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
				}
				curArticle.Children = append(curArticle.Children, pNode)
				curPara = pNode
				continue
			}

			// Natural paragraph (款) inside article:
			// A plain paragraph appearing AFTER items (e.g. "本条第（九）项仅适用于...")
			// or after a preceding paragraph starts the NEXT paragraph k2, k3, ...!
			if sawItemInPara || curPara != nil {
				closePara(i)
				paraCount++
				kKey := fmt.Sprintf("%s.k%d", curArticle.ClauseKey, paraCount)
				kLbl := fmt.Sprintf("%s第%s款", curArticle.Label, toSimpleChinese(paraCount))
				kBC := curArticle.Breadcrumb
				if paraCount > 1 {
					kBC = appendClone(curArticle.Breadcrumb, fmt.Sprintf("第%s款", toSimpleChinese(paraCount)))
				}
				pNode := &regNode{
					Kind:       "paragraph",
					ClauseKey:  kKey,
					Label:      truncateRunes(kLbl, 64),
					Breadcrumb: kBC,
					LeadIn:     extractPremise(l.norm),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
				}
				curArticle.Children = append(curArticle.Children, pNode)
				curPara = pNode
			}
		}
	}

	closeContainer(len(lines))

	// Prepend preamble before first structural element (if any).
	if firstStructLine > 0 {
		if pres := makePreambleNodes(lines, docSeg, firstStructLine); len(pres) > 0 {
			root.Children = append(pres, root.Children...)
		}
	}

	// Simplify single-paragraph articles without items so they act directly as
	// leaf articles ("a1" instead of wrapping an identical "a1.k1").
	simplifyStatuteArticles(root)
	finalizeNodeBounds(root, lines)
	deduplicateNodeKeys(root)
	return root
}

func simplifyStatuteArticles(node *regNode) {
	for _, ch := range node.Children {
		simplifyStatuteArticles(ch)
	}
	if node.Kind == "article" && len(node.Children) == 1 && len(node.Children[0].Children) == 0 && node.LeadIn == "" {
		node.Children = nil
	}
}

func nextNonBlankIsUnnumberedDef(lines []regLine, start int) bool {
	idx := nextNonBlankIndex(lines, start)
	if idx < 0 || lines[idx].isTOC || lines[idx].inFence || lines[idx].isTable {
		return false
	}
	norm := lines[idx].norm
	if _, _, _, ok := matchItemChinese(norm); ok {
		return false
	}
	if _, _, _, ok := matchItemArabic(norm); ok {
		return false
	}
	if _, _, ok := matchSubItem(norm); ok {
		return false
	}
	if _, _, _, ok := matchArticle(norm); ok {
		return false
	}
	if _, _, ok := matchChapterHeading(norm); ok {
		return false
	}
	if _, _, ok := matchPartHeading(norm); ok {
		return false
	}
	if _, _, ok := matchSectionHeading(norm); ok {
		return false
	}
	return true
}

func looksLikeAnyStatuteOrOutlineMarker(norm string) bool {
	if _, _, ok := matchPartHeading(norm); ok {
		return true
	}
	if _, _, ok := matchChapterHeading(norm); ok {
		return true
	}
	if _, _, ok := matchSectionHeading(norm); ok {
		return true
	}
	if _, _, _, ok := matchArticle(norm); ok {
		return true
	}
	if _, _, _, ok := matchOutlineL1(norm); ok {
		return true
	}
	if _, _, ok := matchFilingPart(norm); ok {
		return true
	}
	return false
}

// --- Parser 2: 1104 / Reporting Filing Instructions (填报说明) ----------------

func parseFilingAST(lines []regLine, docSeg string, st archetypeStats) *regNode {
	// Detect multi-report anthology (>= 2 distinct report headers).
	multiReport := st.reports >= 2

	root := &regNode{
		Kind:       "root",
		Breadcrumb: buildBreadcrumb(docSeg),
		LineStart:  0,
		LineEnd:    len(lines),
	}

	var (
		curReport        *regNode
		curReportCode    string
		curReportDisplay string
		curPart          *regNode
		curSubPartLabel  string
		curIndicator     *regNode
		inValidationPart bool
		firstStructLine  = -1
		namedCounter     = 0
		hasExplicitParts = st.filingParts > 0
	)

	closeIndicator := func(endLine int) {
		if curIndicator != nil {
			curIndicator.LineEnd = endLine
			curIndicator = nil
		}
	}
	closePart := func(endLine int) {
		closeIndicator(endLine)
		if curPart != nil {
			curPart.LineEnd = endLine
			curPart = nil
		}
		curSubPartLabel = ""
		inValidationPart = false
		namedCounter = 0
	}
	closeReport := func(endLine int) {
		closePart(endLine)
		if curReport != nil {
			curReport.LineEnd = endLine
			curReport = nil
		}
		curReportCode = ""
		curReportDisplay = ""
	}

	keyPrefix := func() string {
		if multiReport && curReportCode != "" {
			return curReportCode + "."
		}
		return ""
	}

	activeContainer := func() *regNode {
		if curPart != nil {
			return curPart
		}
		if curReport != nil {
			return curReport
		}
		return root
	}

	activeBreadcrumb := func(extra ...string) []string {
		segs := make([]string, 0, 5)
		if curReportDisplay != "" {
			segs = append(segs, curReportDisplay)
		}
		if curPart != nil {
			segs = append(segs, curPart.Label)
		}
		if curSubPartLabel != "" {
			segs = append(segs, curSubPartLabel)
		}
		segs = append(segs, extra...)
		return buildBreadcrumb(docSeg, segs...)
	}

	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if l.isTOC || l.isBlank() {
			continue
		}
		if l.inFence || l.isTable {
			continue
		}

		// 1. Report header (e.g. "G4F《资本底线计算表》填报说明" or "S3q_II《...》")
		if rCode, rDisplay, ok := matchFilingReport(l.norm); ok {
			if firstStructLine == -1 {
				firstStructLine = i
			}
			closeReport(i)
			curReportCode = rCode
			curReportDisplay = rDisplay
			ownEnd := i + 1
			// Fold standalone "填报说明" on the immediately following line.
			if nextIdx := nextNonBlankIndex(lines, i+1); nextIdx >= 0 && collapseSpaces(lines[nextIdx].norm) == "填报说明" {
				if !strings.Contains(curReportDisplay, "填报说明") {
					curReportDisplay += "填报说明"
				}
				ownEnd = nextIdx + 1
			}
			if multiReport {
				repNode := &regNode{
					Kind:       "report",
					ClauseKey:  rCode,
					Label:      truncateRunes(curReportDisplay, 64),
					Breadcrumb: buildBreadcrumb(docSeg, curReportDisplay),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     ownEnd,
					HeaderEnd:  ownEnd,
				}
				root.Children = append(root.Children, repNode)
				curReport = repNode
			}
			// Advance past folded "填报说明" line.
			if ownEnd > i+1 {
				i = ownEnd - 1
			}
			continue
		}

		// 2. Part heading ("第一部分：引言", "第二部分：一般说明", "第三部分：具体说明", "第四部分：核对关系")
		if pNum, pLbl, ok := matchFilingPart(l.norm); ok {
			if firstStructLine == -1 {
				firstStructLine = i
			}
			closePart(i)
			pKey := fmt.Sprintf("%spart%d", keyPrefix(), pNum)
			partNode := &regNode{
				Kind:       "part",
				ClauseKey:  pKey,
				Label:      truncateRunes(pLbl, 64),
				Breadcrumb: buildBreadcrumb(docSeg, curReportDisplay, pLbl),
				LineStart:  i,
				LineEnd:    len(lines),
				OwnEnd:     i + 1,
				HeaderEnd:  i + 1,
			}
			if curReport != nil {
				curReport.Children = append(curReport.Children, partNode)
			} else {
				root.Children = append(root.Children, partNode)
			}
			curPart = partNode
			inValidationPart = strings.Contains(pLbl, "核对关系")
			continue
		}

		// 2b. Alternative part heading ("一、引言", "四、核对关系") when doc doesn't use "第X部分"
		if !hasExplicitParts {
			if pNum, rawNum, body, ok := matchOutlineL1(l.norm); ok && utf8.RuneCountInString(l.norm) <= 40 && !strings.ContainsRune(l.norm, '。') {
				if firstStructLine == -1 {
					firstStructLine = i
				}
				closePart(i)
				pLbl := buildOutlineLabel(rawNum+"、", body)
				pKey := fmt.Sprintf("%spart%d", keyPrefix(), pNum)
				partNode := &regNode{
					Kind:       "part",
					ClauseKey:  pKey,
					Label:      truncateRunes(pLbl, 64),
					Breadcrumb: buildBreadcrumb(docSeg, curReportDisplay, pLbl),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
					HeaderEnd:  i + 1,
				}
				if curReport != nil {
					curReport.Children = append(curReport.Children, partNode)
				} else {
					root.Children = append(root.Children, partNode)
				}
				curPart = partNode
				inValidationPart = strings.Contains(pLbl, "核对关系")
				continue
			}
		}

		// 3. Sub-part banner inside a report ("[第I、II、IV、VI部分]", "[第III部分]")
		if reFilingSubPart.MatchString(l.norm) {
			closeIndicator(i)
			curSubPartLabel = strings.TrimSuffix(strings.TrimPrefix(l.norm, "["), "]")
			continue
		}

		// 4. Indicator block ("[1.1.1信用风险加权资产]：...", "[Y.1交易账户总头寸]：...", "[8．贴现及买断式转贴现]")
		if !inValidationPart {
			if code, iLbl, isCoded, _, ok := matchFilingIndicator(l.norm, true); ok {
				if firstStructLine == -1 {
					firstStructLine = i
				}
				closeIndicator(i)
				var iKey string
				if isCoded {
					iKey = fmt.Sprintf("%si%s", keyPrefix(), code)
				} else {
					namedCounter++
					iKey = fmt.Sprintf("%sn%d", keyPrefix(), namedCounter)
				}
				indNode := &regNode{
					Kind:       "indicator",
					ClauseKey:  iKey,
					Label:      iLbl,
					Breadcrumb: activeBreadcrumb(iLbl),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
				}
				parent := activeContainer()
				parent.Children = append(parent.Children, indNode)
				curIndicator = indNode
				continue
			}
		}
	}

	closeReport(len(lines))

	if firstStructLine > 0 {
		if pres := makePreambleNodes(lines, docSeg, firstStructLine); len(pres) > 0 {
			root.Children = append(pres, root.Children...)
		}
	}

	finalizeNodeBounds(root, lines)
	deduplicateNodeKeys(root)
	return root
}

// --- Parser 3: Official Notice / Guideline Outline (一、二、三、) ---------------

func parseOutlineAST(lines []regLine, docSeg string) *regNode {
	root := &regNode{
		Kind:       "root",
		Breadcrumb: buildBreadcrumb(docSeg),
		LineStart:  0,
		LineEnd:    len(lines),
	}

	var (
		attPrefix       string
		attLabel        string
		attAutoNum      int
		curContainer    *regNode = root
		curSection      *regNode // 一、 (sN)
		curSubSection   *regNode // （一） (sN.pM)
		curSubItem      *regNode // 1. (sN.pM.mQ)
		firstStructLine = -1
	)

	closeSubItem := func(endLine int) {
		if curSubItem != nil {
			curSubItem.LineEnd = endLine
			curSubItem = nil
		}
	}
	closeSubSection := func(endLine int) {
		closeSubItem(endLine)
		if curSubSection != nil {
			curSubSection.LineEnd = endLine
			curSubSection = nil
		}
	}
	closeSection := func(endLine int) {
		closeSubSection(endLine)
		if curSection != nil {
			curSection.LineEnd = endLine
			curSection = nil
		}
	}
	closeContainer := func(endLine int) {
		closeSection(endLine)
		if curContainer != nil && curContainer != root {
			curContainer.LineEnd = endLine
		}
		curContainer = root
	}

	keyPrefix := func() string {
		if attPrefix != "" {
			return attPrefix + "."
		}
		return ""
	}

	activeBreadcrumb := func(extra ...string) []string {
		segs := make([]string, 0, 5)
		if attLabel != "" {
			segs = append(segs, attLabel)
		}
		segs = append(segs, extra...)
		return buildBreadcrumb(docSeg, segs...)
	}

	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if l.isTOC || l.isBlank() {
			continue
		}
		if l.inFence || l.isTable {
			continue
		}

		// 1. Attachment boundary (附件N)
		if attNum, aLbl, ok := matchAttachment(lines, i); ok {
			if firstStructLine == -1 {
				firstStructLine = i
			}
			closeContainer(i)
			if attNum <= 0 {
				attAutoNum++
				attNum = attAutoNum
				aLbl = fmt.Sprintf("附件%d", attNum)
			} else if attNum > attAutoNum {
				attAutoNum = attNum
			}
			attPrefix = fmt.Sprintf("att%d", attNum)
			attLabel = truncateRunes(aLbl, 64)
			ownEnd := i + 1
			if nextIdx := nextNonBlankIndex(lines, i+1); nextIdx >= 0 && !lines[nextIdx].isTable && !lines[nextIdx].inFence {
				nextNorm := lines[nextIdx].norm
				if utf8.RuneCountInString(nextNorm) <= 50 && !strings.ContainsRune(nextNorm, '。') &&
					!looksLikeAnyStatuteOrOutlineMarker(nextNorm) {
					if aLbl == fmt.Sprintf("附件%d", attNum) {
						attLabel = truncateRunes(aLbl+" "+collapseSpaces(nextNorm), 64)
					}
					ownEnd = nextIdx + 1
				}
			}
			attNode := &regNode{
				Kind:       "attachment",
				ClauseKey:  attPrefix,
				Label:      attLabel,
				Breadcrumb: buildBreadcrumb(docSeg, attLabel),
				LineStart:  i,
				LineEnd:    len(lines),
				OwnEnd:     ownEnd,
				HeaderEnd:  ownEnd,
			}
			root.Children = append(root.Children, attNode)
			curContainer = attNode
			continue
		}

		// 1b. Statute articles inside an attachment of a notice (e.g. "附件1" containing "第一条")
		if attPrefix != "" {
			if artNum, artLbl, body, ok := matchArticle(l.norm); ok {
				closeSection(i)
				aKey := fmt.Sprintf("%sa%d", keyPrefix(), artNum)
				artNode := &regNode{
					Kind:       "article",
					ClauseKey:  aKey,
					Label:      artLbl,
					Breadcrumb: activeBreadcrumb(artLbl),
					LeadIn:     extractPremise(body),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
				}
				curContainer.Children = append(curContainer.Children, artNode)
				curSection = artNode
				continue
			}
		}

		// 2. Level 1: 一、二、三、 (sN)
		if n, rawNum, body, ok := matchOutlineL1(l.norm); ok {
			if firstStructLine == -1 {
				firstStructLine = i
			}
			closeSection(i)
			sKey := fmt.Sprintf("%ss%d", keyPrefix(), n)
			sLbl := buildOutlineLabel(rawNum+"、", body)
			secNode := &regNode{
				Kind:       "section",
				ClauseKey:  sKey,
				Label:      sLbl,
				Breadcrumb: activeBreadcrumb(sLbl),
				LeadIn:     extractPremise(body),
				LineStart:  i,
				LineEnd:    len(lines),
				OwnEnd:     i + 1,
			}
			curContainer.Children = append(curContainer.Children, secNode)
			curSection = secNode
			continue
		}

		// 3. Level 2: （一）（二） (sN.pM)
		if curSection != nil {
			if n, rawNum, body, ok := matchItemChinese(l.norm); ok {
				closeSubSection(i)
				pKey := fmt.Sprintf("%s.p%d", curSection.ClauseKey, n)
				if curSection.Kind == "article" {
					pKey = fmt.Sprintf("%s.k1.x%d", curSection.ClauseKey, n)
				}
				pLbl := buildOutlineLabel("（"+rawNum+"）", body)
				subNode := &regNode{
					Kind:       "subsection",
					ClauseKey:  pKey,
					Label:      pLbl,
					Breadcrumb: appendClone(curSection.Breadcrumb, pLbl),
					LeadIn:     extractPremise(body),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
				}
				curSection.Children = append(curSection.Children, subNode)
				curSubSection = subNode
				continue
			}

			// 4. Level 3: 1. / 1． / １． (sN.pM.mQ or sN.mQ)
			if n, body, ok := matchSubItem(l.norm); ok {
				closeSubItem(i)
				parent := curSection
				if curSubSection != nil {
					parent = curSubSection
				}
				mKey := fmt.Sprintf("%s.m%d", parent.ClauseKey, n)
				mLbl := buildOutlineLabel(fmt.Sprintf("%d.", n), body)
				mNode := &regNode{
					Kind:       "subitem",
					ClauseKey:  mKey,
					Label:      mLbl,
					Breadcrumb: appendClone(parent.Breadcrumb, mLbl),
					LeadIn:     extractPremise(body),
					LineStart:  i,
					LineEnd:    len(lines),
					OwnEnd:     i + 1,
				}
				parent.Children = append(parent.Children, mNode)
				curSubItem = mNode
				continue
			}
		}
	}

	closeContainer(len(lines))

	if firstStructLine > 0 {
		if pres := makePreambleNodes(lines, docSeg, firstStructLine); len(pres) > 0 {
			root.Children = append(pres, root.Children...)
		}
	}

	finalizeNodeBounds(root, lines)
	deduplicateNodeKeys(root)
	return root
}

func buildOutlineLabel(prefix, body string) string {
	b := collapseSpaces(body)
	if b == "" {
		return prefix
	}
	// If the line is a concise heading (no sentence punctuation), include it in
	// the label; otherwise keep a concise prefix+snippet or prefix.
	if !strings.ContainsAny(b, "。；！？") && runeLen(b) <= 24 {
		return truncateRunes(prefix+b, 64)
	}
	// If there is a short lead title before the first period/colon/comma.
	if idx := strings.IndexAny(b, "。；！？："); idx > 0 {
		head := b[:idx]
		if runeLen(head) <= 20 {
			return truncateRunes(prefix+head, 64)
		}
	}
	return truncateRunes(prefix+b, 28)
}

// --- Chunk emitter & LCA coalescing ------------------------------------------

type emittedChunk struct {
	chunk           Chunk
	containerKey    string // logical container for safe sibling coalescing (e.g. chapter/part/report)
	scopeKey        string // hard top-level scope that coalescing must never cross (e.g. report or attachment)
	breadcrumb      []string
	rangeStartKey   string // first merged clause key when Pass-2 forms a sibling range (e.g. "a1")
	rangeStartLabel string // first merged clause label when Pass-2 forms a sibling range (e.g. "第一条")
	rangeEndKey     string // last merged clause key when Pass-2 forms a sibling range (e.g. "a3")
	rangeEndLabel   string // last merged clause label when Pass-2 forms a sibling range (e.g. "第三条")
}

func splitByRegulationImpl(text string, cfg SplitterConfig, _ *DocProfile) []Chunk {
	if text == "" {
		return nil
	}
	lines := indexRegulationLines(text)
	archetype, st := detectRegulationArchetype(lines)
	if archetype == archetypeNone {
		return nil
	}

	docSeg := formatTitleSegment(cfg.DocumentTitle)
	var root *regNode
	switch archetype {
	case archetypeStatute:
		root = parseStatuteAST(lines, docSeg)
	case archetypeFiling:
		root = parseFilingAST(lines, docSeg, st)
	case archetypeOutline:
		root = parseOutlineAST(lines, docSeg)
	default:
		return nil
	}
	if root == nil || len(root.Children) == 0 {
		return nil
	}

	origRunes := []rune(text)
	budget := cfg.ChunkSize
	if budget <= 0 {
		budget = DefaultChunkSize
	}
	tokBudget := tokenRuneBudget(cfg)
	if tokBudget > 0 && tokBudget < budget {
		budget = tokBudget
	}

	e := &regEmitter{
		origRunes:   origRunes,
		lines:       lines,
		cfg:         cfg,
		budget:      budget,
		tokenBudget: tokBudget,
		archetype:   archetype,
	}
	e.emitContainerChildren(root, "")

	if len(e.out) == 0 {
		return nil
	}

	// Pass 1: Coalesce tiny sibling sub-indicators in 1104 filing docs under
	// their dot-hierarchy or part LCA so tiny 30-char rows don't fragment retrieval.
	if archetype == archetypeFiling {
		e.out = coalesceTinyFilingChunks(e.out, origRunes, lines, budget, tokBudget)
	}

	chunks := finalizeEmittedChunks(e.out)
	totalChars := len(origRunes)
	checkChunks := chunks
	if tokBudget > 0 {
		checkChunks = enforceChunkBudget(chunks, tokBudget)
	}

	// Pass 2: Safety coalescing only if ValidateChunks would reject due to tiny
	// chunks or large parent chunk sizes (e.g. SplitParentChild parentSize=4096).
	// First try same-container coalescing; only relax across chapters/parts within
	// the same top-level report/attachment scope if still rejected.
	if v := ValidateChunks(checkChunks, totalChars, cfg.ChunkSize); !v.OK &&
		(v.Reason == "too many tiny chunks" || v.Reason == "all chunks far below target size") {
		target := cfg.ChunkSize / 2
		if target < 128 {
			target = 128
		}
		if target > budget {
			target = budget
		}
		sameOut := coalesceForValidator(e.out, origRunes, lines, budget, tokBudget, target, false)
		sameChunks := finalizeEmittedChunks(sameOut)
		checkSame := sameChunks
		if tokBudget > 0 {
			checkSame = enforceChunkBudget(sameChunks, tokBudget)
		}
		if sv := ValidateChunks(checkSame, totalChars, cfg.ChunkSize); sv.OK {
			return sameChunks
		}
		crossOut := coalesceForValidator(sameOut, origRunes, lines, budget, tokBudget, target, true)
		return finalizeEmittedChunks(crossOut)
	}

	return chunks
}

type regEmitter struct {
	origRunes   []rune
	lines       []regLine
	cfg         SplitterConfig
	budget      int
	tokenBudget int
	archetype   regArchetype
	out         []emittedChunk
}

// contentBudgetFor returns the max Content rune length allowed for a chunk with
// the given ContextHeader. When TokenLimit is configured, reserve the header
// plus "\n\n" separator up front so enforceChunkBudget does not slice off tiny
// tail fragments afterward.
func (e *regEmitter) contentBudgetFor(header string) int {
	return contentBudgetWithHeader(e.budget, e.tokenBudget, header)
}

func contentBudgetWithHeader(budget, tokenBudget int, header string) int {
	if tokenBudget <= 0 || header == "" {
		return budget
	}
	overhead := runeLen(header) + 2
	avail := tokenBudget - overhead
	if avail < 60 {
		// If header alone leaves too little room, keep a reasonable content floor
		// and let enforceChunkBudget decide whether to drop the header.
		if tokenBudget < 60 {
			return tokenBudget
		}
		return budget
	}
	if avail < budget {
		return avail
	}
	return budget
}

func topScopeKey(clauseKey string) string {
	if clauseKey == "" {
		return ""
	}
	base := stripKeyDisambiguator(clauseKey)
	dot := strings.IndexByte(base, '.')
	prefix := base
	if dot >= 0 {
		prefix = base[:dot]
	}
	// Attachments ("att1") and multi-report codes ("G4F", "G4E") are hard scopes
	// that validator coalescing must never merge across.
	if strings.HasPrefix(prefix, "att") || prefix == "qa" {
		return prefix
	}
	if dot >= 0 && len(prefix) >= 2 && ((prefix[0] >= 'A' && prefix[0] <= 'Z') || (prefix[0] >= 'a' && prefix[0] <= 'z')) &&
		prefix[0] != 'a' && prefix[0] != 's' && prefix[0] != 'i' && prefix[0] != 'p' {
		return prefix
	}
	return ""
}

func (e *regEmitter) cleanSlice(start, end int) string {
	if start < 0 {
		start = 0
	}
	if end > len(e.origRunes) {
		end = len(e.origRunes)
	}
	if end <= start {
		return ""
	}
	return stripWebScrapeNoise(string(e.origRunes[start:end]))
}

func (e *regEmitter) cleanLen(start, end int) int {
	return runeLen(e.cleanSlice(start, end))
}

func (e *regEmitter) containerTag(node *regNode) string {
	if node == nil {
		return ""
	}
	if node.ClauseKey != "" {
		return node.ClauseKey
	}
	if len(node.Breadcrumb) > 0 {
		return strings.Join(node.Breadcrumb, " > ")
	}
	return ""
}

func (e *regEmitter) emitContainerChildren(container *regNode, inheritedPremise string) {
	// Emit any substantive lead-in body of the container before its first child
	// (e.g. intro paragraph of "第三部分：具体说明" or "附件1" intro text).
	if len(container.Children) > 0 && container.Kind != "root" && container.OwnEnd > container.LineStart {
		first, last := trimLineBounds(e.lines, container.LineStart, container.OwnEnd)
		if first >= 0 {
			// Skip pure container headings (already reflected in child breadcrumbs)
			// unless there is substantive intro prose or a table after HeaderEnd.
			isPureHeading := container.HeaderEnd > 0 && last < container.HeaderEnd &&
				(container.Kind == "part" || container.Kind == "report" || container.Kind == "attachment" || container.Kind == "qa")
			if !isPureHeading {
				e.emitSpan(
					e.lines[first].runeStart,
					e.lines[last].runeEnd,
					container.ClauseKey,
					container.Label,
					container.Breadcrumb,
					inheritedPremise,
					e.containerTag(container),
				)
			}
		}
	}

	for _, ch := range container.Children {
		e.emitNode(ch, container, inheritedPremise)
	}
}

func (e *regEmitter) emitNode(node *regNode, parent *regNode, inheritedPremise string) {
	if node == nil || node.RuneEnd <= node.RuneStart {
		return
	}

	// Container nodes always descend into their children.
	switch node.Kind {
	case "root", "report":
		if len(node.Children) > 0 {
			e.emitContainerChildren(node, "")
			return
		}
	case "attachment", "qa", "part":
		if len(node.Children) > 0 {
			e.emitContainerChildren(node, "")
			return
		}
	}

	// Clause node (article, paragraph, item, subitem, indicator, section, subsection,
	// preamble, or leaf attachment/part/qa).
	cTag := e.containerTagForLeaf(node, parent)
	hdr := formatBreadcrumb(node.Breadcrumb, inheritedPremise)
	if e.cleanLen(node.RuneStart, node.RuneEnd) <= e.contentBudgetFor(hdr) {
		e.emitRawChunk(
			node.RuneStart,
			node.RuneEnd,
			node.ClauseKey,
			node.Label,
			node.Breadcrumb,
			inheritedPremise,
			cTag,
		)
		return
	}

	// Oversized clause WITH structural children: pack own lead-in + children
	// into budget-sized groups, injecting node.LeadIn into isolated item chunks.
	if len(node.Children) > 0 {
		e.emitOversizedParentClause(node, cTag, inheritedPremise)
		return
	}

	// Oversized LEAF clause: split with protected-span-aware SplitText so tables
	// and code blocks stay intact and table headers repeat across splits.
	e.emitSpan(
		node.RuneStart,
		node.RuneEnd,
		node.ClauseKey,
		node.Label,
		node.Breadcrumb,
		inheritedPremise,
		cTag,
	)
}

func (e *regEmitter) containerTagForLeaf(node, parent *regNode) string {
	// For statutes, group tag by chapter/section breadcrumb (excluding the article
	// itself) so Pass-2 coalescing never merges across chapter boundaries.
	if e.archetype == archetypeStatute && node.Kind == "article" {
		if len(node.Breadcrumb) > 1 {
			return strings.Join(node.Breadcrumb[:len(node.Breadcrumb)-1], " > ")
		}
		return ""
	}
	if parent != nil && parent.ClauseKey != "" {
		return parent.ClauseKey
	}
	if len(node.Breadcrumb) > 1 {
		return strings.Join(node.Breadcrumb[:len(node.Breadcrumb)-1], " > ")
	}
	return ""
}

func (e *regEmitter) emitOversizedParentClause(node *regNode, cTag string, inheritedPremise string) {
	// Determine effective premise for isolated child chunks.
	childPremise := inheritedPremise
	if node.LeadIn != "" {
		childPremise = node.LeadIn
	}

	// Check if node has own lead-in lines before Children[0].
	ownStart, ownEnd := -1, -1
	if node.OwnEnd > node.LineStart && node.OwnEnd <= node.Children[0].LineStart {
		if f, l := trimLineBounds(e.lines, node.LineStart, node.OwnEnd); f >= 0 {
			ownStart = e.lines[f].runeStart
			ownEnd = e.lines[l].runeEnd
		}
	}

	type groupState struct {
		hasOwn    bool
		runeStart int
		runeEnd   int
		children  []*regNode
	}

	var grp groupState
	flushGroup := func() {
		if grp.runeEnd <= grp.runeStart {
			return
		}
		var key, label string
		var bc []string
		premise := ""

		switch {
		case grp.hasOwn:
			// Group starts with the node's own lead-in line: no duplicate premise
			// needed in ContextHeader unless inherited from an outer parent.
			key = node.ClauseKey
			label = node.Label
			bc = node.Breadcrumb
			premise = inheritedPremise
		case len(grp.children) == 1:
			ch := grp.children[0]
			key = ch.ClauseKey
			label = ch.Label
			bc = ch.Breadcrumb
			if shouldInjectPremise(node, ch) {
				premise = childPremise
			} else {
				premise = inheritedPremise
			}
		default:
			key = lcaForNodes(grp.children, node.ClauseKey)
			label = node.Label
			bc = node.Breadcrumb
			if shouldInjectPremise(node, grp.children[0]) {
				premise = childPremise
			} else {
				premise = inheritedPremise
			}
		}

		e.emitRawChunk(grp.runeStart, grp.runeEnd, key, label, bc, premise, cTag)
		grp = groupState{}
	}

	if ownStart >= 0 {
		grp = groupState{
			hasOwn:    true,
			runeStart: ownStart,
			runeEnd:   ownEnd,
		}
	}

	for _, ch := range node.Children {
		if ch.RuneEnd <= ch.RuneStart {
			continue
		}
		chPremise := inheritedPremise
		if shouldInjectPremise(node, ch) {
			chPremise = childPremise
		}
		chBudget := e.contentBudgetFor(formatBreadcrumb(ch.Breadcrumb, chPremise))
		chLen := e.cleanLen(ch.RuneStart, ch.RuneEnd)

		// Single child exceeds budget by itself: flush prior group and recurse.
		if chLen > chBudget {
			if grp.runeEnd > grp.runeStart {
				flushGroup()
			}
			e.emitNode(ch, node, chPremise)
			continue
		}

		if grp.runeEnd > grp.runeStart {
			grpPremise := inheritedPremise
			if !grp.hasOwn && len(grp.children) > 0 && shouldInjectPremise(node, grp.children[0]) {
				grpPremise = childPremise
			}
			grpBudget := e.contentBudgetFor(formatBreadcrumb(node.Breadcrumb, grpPremise))
			// Check whether combining grp + ch stays within budget (and spans
			// only contiguous non-TOC text).
			canCombine := !hasTOCBetween(e.lines, grp.runeEnd, ch.RuneStart) &&
				e.cleanLen(grp.runeStart, ch.RuneEnd) <= grpBudget
			if canCombine {
				grp.runeEnd = ch.RuneEnd
				grp.children = append(grp.children, ch)
				continue
			}
			flushGroup()
		}

		grp = groupState{
			runeStart: ch.RuneStart,
			runeEnd:   ch.RuneEnd,
			children:  []*regNode{ch},
		}
	}
	flushGroup()
}

func shouldInjectPremise(parent, child *regNode) bool {
	if parent.LeadIn == "" {
		return false
	}
	switch child.Kind {
	case "item", "subitem", "subsection":
		return true
	case "paragraph":
		// Term-definition articles carry their lead-in ("本办法下列用语的含义：")
		// onto unnumbered definition paragraphs.
		return parent.Kind == "article" && parent.LeadIn != ""
	default:
		return false
	}
}

func (e *regEmitter) emitSpan(start, end int, key, label string, bc []string, premise, cTag string) {
	if end <= start {
		return
	}
	hdr := formatBreadcrumb(bc, premise)
	effBudget := e.contentBudgetFor(hdr)
	if e.cleanLen(start, end) <= effBudget {
		e.emitRawChunk(start, end, key, label, bc, premise, cTag)
		return
	}

	rawSub := string(e.origRunes[start:end])
	subCfg := SplitterConfig{
		ChunkSize:    effBudget,
		ChunkOverlap: e.cfg.ChunkOverlap,
		Separators:   regulationSeparators(e.cfg.Separators),
		TokenLimit:   e.cfg.TokenLimit,
		Languages:    e.cfg.Languages,
	}
	if subCfg.ChunkOverlap > subCfg.ChunkSize/2 {
		subCfg.ChunkOverlap = subCfg.ChunkSize / 2
	}

	subs := SplitText(rawSub, subCfg)
	for _, sub := range subs {
		content := stripWebScrapeNoise(sub.Content)
		if strings.TrimSpace(content) == "" {
			continue
		}
		absStart := start + sub.Start
		absEnd := start + sub.End
		if absStart < 0 {
			absStart = 0
		}
		if absEnd > len(e.origRunes) {
			absEnd = len(e.origRunes)
		}
		e.out = append(e.out, emittedChunk{
			chunk: Chunk{
				Content:       content,
				ContextHeader: hdr,
				ClauseKey:     key,
				ClauseLabel:   truncateRunes(label, 64),
				Start:         absStart,
				End:           absEnd,
			},
			containerKey: cTag,
			scopeKey:     topScopeKey(key),
			breadcrumb:   bc,
		})
	}
}

func (e *regEmitter) emitRawChunk(start, end int, key, label string, bc []string, premise, cTag string) {
	content := e.cleanSlice(start, end)
	if strings.TrimSpace(content) == "" {
		return
	}
	e.out = append(e.out, emittedChunk{
		chunk: Chunk{
			Content:       content,
			ContextHeader: formatBreadcrumb(bc, premise),
			ClauseKey:     key,
			ClauseLabel:   truncateRunes(label, 64),
			Start:         start,
			End:           end,
		},
		containerKey: cTag,
		scopeKey:     topScopeKey(key),
		breadcrumb:   bc,
	})
}

func regulationSeparators(base []string) []string {
	if len(base) > 0 {
		hasSemicolon := false
		for _, s := range base {
			if s == "；" {
				hasSemicolon = true
				break
			}
		}
		if hasSemicolon {
			return base
		}
		out := make([]string, len(base), len(base)+3)
		copy(out, base)
		return append(out, "；", "！", "？")
	}
	return []string{"\n\n", "\n", "。", "；", "！", "？"}
}

func hasTOCBetween(lines []regLine, runeA, runeB int) bool {
	if runeB <= runeA {
		return false
	}
	for _, l := range lines {
		if l.runeEnd <= runeA {
			continue
		}
		if l.runeStart >= runeB {
			break
		}
		if l.isTOC {
			return true
		}
	}
	return false
}

// --- LCA & tiny-chunk coalescing ---------------------------------------------

func lcaForNodes(nodes []*regNode, parentKey string) string {
	if len(nodes) == 0 {
		return parentKey
	}
	key := nodes[0].ClauseKey
	for i := 1; i < len(nodes); i++ {
		key = lcaClauseKey(key, nodes[i].ClauseKey, parentKey)
	}
	return key
}

// lcaClauseKey computes the lowest common ancestor key for two ClauseKeys.
// Examples:
//   - ("a20.k1", "a20.k2", "a20") -> "a20"
//   - ("a20.k2.x1", "a20.k2.x3", "a20.k2") -> "a20.k2"
//   - ("i6.1.2", "i6.1.3", "part3") -> "i6.1"
//   - ("G4F.i1.1.1", "G4F.i1.1.2", "G4F.part3") -> "G4F.i1.1"
//   - ("G4F.i1", "G4F.i2", "G4F.part3") -> "G4F.part3"
//   - ("a1", "a2", "") -> ""
func lcaClauseKey(a, b, fallbackParent string) string {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == b {
		return a
	}
	if a == "" || b == "" {
		return fallbackParent
	}

	// Strip disambiguation suffix (#2) before comparing structural segments.
	aBase := stripKeyDisambiguator(a)
	bBase := stripKeyDisambiguator(b)
	if aBase == bBase {
		// e.g. G4E.i4.2.1 and G4E.i4.2.1#2 -> parent G4E.i4.2
		if idx := strings.LastIndexByte(aBase, '.'); idx > 0 {
			cand := aBase[:idx]
			if len(fallbackParent) > len(cand) && strings.HasPrefix(fallbackParent, cand+".") {
				return fallbackParent
			}
			return cand
		}
		return fallbackParent
	}

	pa := strings.Split(aBase, ".")
	pb := strings.Split(bBase, ".")
	limit := len(pa)
	if len(pb) < limit {
		limit = len(pb)
	}
	common := 0
	for i := 0; i < limit; i++ {
		if pa[i] != pb[i] {
			break
		}
		common = i + 1
	}
	if common == 0 {
		return fallbackParent
	}
	lca := strings.Join(pa[:common], ".")
	// If fallbackParent is strictly more specific than lca (e.g. G4F.i1 and
	// G4F.i2 share only report code "G4F", while both belong to "G4F.part3"),
	// prefer the more specific container key.
	if fallbackParent != "" && strings.HasPrefix(fallbackParent, lca+".") {
		return fallbackParent
	}
	return lca
}

func stripKeyDisambiguator(key string) string {
	if idx := strings.IndexByte(key, '#'); idx >= 0 {
		return key[:idx]
	}
	return key
}

func commonBreadcrumb(a, b []string) []string {
	limit := len(a)
	if len(b) < limit {
		limit = len(b)
	}
	n := 0
	for i := 0; i < limit; i++ {
		if a[i] != b[i] {
			break
		}
		n = i + 1
	}
	if n == 0 {
		return nil
	}
	out := make([]string, n)
	copy(out, a[:n])
	return out
}

// coalesceTinyFilingChunks merges tiny (<50-rune) adjacent sibling indicator
// chunks inside the same 1104 report/part under their LCA key so small
// definitions (e.g. [4.2] + [4.2.1], [6.1.2] + [6.1.3]) do not fragment
// retrieval or fail chunk-size validation.
//
// Forward-first: a tiny chunk merges forward into its following sibling first
// (so a short parent like [4.2] pairs with its child [4.2.1] -> i4.2 rather
// than being swallowed backward into [4.1.1]). Any trailing tiny chunk at the
// end of a container falls back to merging backward with its preceding sibling.
func coalesceTinyFilingChunks(in []emittedChunk, origRunes []rune, lines []regLine, budget, tokenBudget int) []emittedChunk {
	if len(in) <= 1 {
		return in
	}
	minTarget := budget / 3
	if minTarget > 120 {
		minTarget = 120
	}
	if minTarget < 60 {
		minTarget = 60
	}

	mergePair := func(a, b emittedChunk) (emittedChunk, bool) {
		if a.containerKey == "" || a.containerKey != b.containerKey || a.scopeKey != b.scopeKey {
			return emittedChunk{}, false
		}
		if a.chunk.End > b.chunk.Start || hasTOCBetween(lines, a.chunk.End, b.chunk.Start) {
			return emittedChunk{}, false
		}
		mergedContent := stripWebScrapeNoise(string(origRunes[a.chunk.Start:b.chunk.End]))
		sharedBC := commonBreadcrumb(a.breadcrumb, b.breadcrumb)
		hdr := formatBreadcrumb(sharedBC, "")
		if runeLen(mergedContent) > contentBudgetWithHeader(budget, tokenBudget, hdr) {
			return emittedChunk{}, false
		}
		lcaKey := lcaClauseKey(a.chunk.ClauseKey, b.chunk.ClauseKey, a.containerKey)
		label := a.chunk.ClauseLabel
		if lcaKey != a.chunk.ClauseKey {
			label = labelForMergedKey(lcaKey, sharedBC, a.chunk.ClauseLabel)
		}
		return emittedChunk{
			chunk: Chunk{
				Content:       mergedContent,
				ContextHeader: hdr,
				ClauseKey:     lcaKey,
				ClauseLabel:   truncateRunes(label, 64),
				Start:         a.chunk.Start,
				End:           b.chunk.End,
			},
			containerKey: a.containerKey,
			scopeKey:     a.scopeKey,
			breadcrumb:   sharedBC,
		}, true
	}

	// Pass 1a: forward-first merge when cur is tiny (< 50 runes, continuing up
	// to minTarget while accumulating tiny runs).
	out := make([]emittedChunk, 0, len(in))
	cur := in[0]
	curWasTiny := runeLen(cur.chunk.Content) < 50
	for i := 1; i < len(in); i++ {
		next := in[i]
		curLen := runeLen(cur.chunk.Content)
		if curLen < 50 || (curWasTiny && curLen < minTarget && runeLen(next.chunk.Content) < 50) {
			if merged, ok := mergePair(cur, next); ok {
				cur = merged
				curWasTiny = runeLen(cur.chunk.Content) < minTarget
				continue
			}
		}
		out = append(out, cur)
		cur = next
		curWasTiny = runeLen(cur.chunk.Content) < 50
	}
	out = append(out, cur)

	// Pass 1b: if any tiny chunk remains at the end of a container (couldn't
	// merge forward across a container boundary), merge it backward.
	final := make([]emittedChunk, 0, len(out))
	for _, item := range out {
		if len(final) > 0 && runeLen(item.chunk.Content) < 50 {
			if merged, ok := mergePair(final[len(final)-1], item); ok {
				final[len(final)-1] = merged
				continue
			}
		}
		final = append(final, item)
	}
	return final
}

// coalesceForValidator packs adjacent chunks within the same structural
// container (or across sibling chapters/parts within the same report/attachment
// scope when allowCrossContainer is true) so ValidateChunks accepts valid
// regulations cleanly without ever merging across distinct reports, attachments,
// or preamble/body boundaries.
//
// When merged sibling top-level clauses share no dotted clause-key ancestor
// (e.g. Statute articles a1+a2+a3 or Outline sections s1+s2+s3), a deterministic
// chapter-independent range key ("a1-a3" / "s1-s3") and concise label
// ("第一条—第三条") are synthesized so ClauseKey and ClauseLabel are never wiped.
func coalesceForValidator(in []emittedChunk, origRunes []rune, lines []regLine, budget, tokenBudget, target int, allowCrossContainer bool) []emittedChunk {
	if len(in) <= 1 {
		return in
	}
	out := make([]emittedChunk, 0, len(in))
	cur := in[0]
	for i := 1; i < len(in); i++ {
		next := in[i]
		curLen := runeLen(cur.chunk.Content)
		sameScope := cur.scopeKey == next.scopeKey
		sameContainer := cur.containerKey == next.containerKey
		crossesPreamble := (cur.chunk.ClauseKey == "preamble") != (next.chunk.ClauseKey == "preamble")
		contiguous := cur.chunk.End <= next.chunk.Start && !hasTOCBetween(lines, cur.chunk.End, next.chunk.Start)
		if !crossesPreamble && sameScope && contiguous && curLen < target && (sameContainer || allowCrossContainer) {
			mergedContent := stripWebScrapeNoise(string(origRunes[cur.chunk.Start:next.chunk.End]))
			sharedBC := commonBreadcrumb(cur.breadcrumb, next.breadcrumb)
			hdr := formatBreadcrumb(sharedBC, "")
			if runeLen(mergedContent) <= contentBudgetWithHeader(budget, tokenBudget, hdr) {
				fallbackParent := ""
				if sameContainer && isValidClauseKeyPrefix(cur.containerKey) {
					fallbackParent = cur.containerKey
				}

				startKey := cur.rangeStartKey
				if startKey == "" {
					startKey = cur.chunk.ClauseKey
				}
				startLabel := cur.rangeStartLabel
				if startLabel == "" {
					startLabel = cur.chunk.ClauseLabel
				}
				endKey := next.rangeEndKey
				if endKey == "" {
					endKey = next.chunk.ClauseKey
				}
				endLabel := next.rangeEndLabel
				if endLabel == "" {
					endLabel = next.chunk.ClauseLabel
				}

				var mergedKey, mergedLabel string
				var nextRangeStartKey, nextRangeStartLabel string
				var nextRangeEndKey, nextRangeEndLabel string
				if cur.rangeStartKey == "" && next.rangeStartKey == "" {
					mergedKey = lcaClauseKey(cur.chunk.ClauseKey, next.chunk.ClauseKey, fallbackParent)
				}
				if mergedKey != "" {
					mergedLabel = labelForMergedKey(mergedKey, sharedBC, cur.chunk.ClauseLabel)
				} else {
					mergedKey = formatRangeClauseKey(startKey, endKey)
					mergedLabel = formatRangeClauseLabel(startLabel, endLabel, mergedKey)
					nextRangeStartKey = startKey
					nextRangeStartLabel = startLabel
					nextRangeEndKey = endKey
					nextRangeEndLabel = endLabel
				}

				cur = emittedChunk{
					chunk: Chunk{
						Content:       mergedContent,
						ContextHeader: hdr,
						ClauseKey:     mergedKey,
						ClauseLabel:   truncateRunes(mergedLabel, 64),
						Start:         cur.chunk.Start,
						End:           next.chunk.End,
					},
					containerKey:    cur.containerKey,
					scopeKey:        cur.scopeKey,
					breadcrumb:      sharedBC,
					rangeStartKey:   nextRangeStartKey,
					rangeStartLabel: nextRangeStartLabel,
					rangeEndKey:     nextRangeEndKey,
					rangeEndLabel:   nextRangeEndLabel,
				}
				continue
			}
		}
		out = append(out, cur)
		cur = next
	}
	out = append(out, cur)
	return out
}

func formatRangeClauseKey(startKey, endKey string) string {
	startKey = strings.TrimSpace(startKey)
	endKey = strings.TrimSpace(endKey)
	if startKey == "" {
		return endKey
	}
	if endKey == "" || startKey == endKey {
		return startKey
	}
	res := startKey + "-" + endKey
	if len(res) > 128 {
		return res[:128]
	}
	return res
}

func formatRangeClauseLabel(startLabel, endLabel, fallbackKey string) string {
	startLabel = strings.TrimSpace(startLabel)
	endLabel = strings.TrimSpace(endLabel)
	if startLabel == "" && endLabel == "" {
		return truncateRunes(fallbackKey, 64)
	}
	if endLabel == "" || startLabel == endLabel {
		return truncateRunes(startLabel, 64)
	}
	if startLabel == "" {
		return truncateRunes(endLabel, 64)
	}
	combined := startLabel + "—" + endLabel
	if utf8.RuneCountInString(combined) <= 64 {
		return combined
	}
	// Keep both range endpoints visible within VARCHAR(64).
	return truncateRunes(startLabel, 31) + "—" + truncateRunes(endLabel, 31)
}

func isValidClauseKeyPrefix(s string) bool {
	if s == "" || strings.Contains(s, " > ") || strings.ContainsRune(s, ' ') {
		return false
	}
	return true
}

func labelForMergedKey(lcaKey string, bc []string, fallback string) string {
	if len(bc) > 0 {
		return bc[len(bc)-1]
	}
	if lcaKey != "" {
		return lcaKey
	}
	return fallback
}

func finalizeEmittedChunks(in []emittedChunk) []Chunk {
	out := make([]Chunk, 0, len(in))
	for _, e := range in {
		if strings.TrimSpace(e.chunk.Content) == "" {
			continue
		}
		c := e.chunk
		c.Seq = len(out)
		out = append(out, c)
	}
	return out
}

// --- Small utilities ---------------------------------------------------------

func firstLine(s string) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return strings.TrimSpace(s)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return string(runes[:1])
	}
	return string(runes[:maxRunes-1]) + "…"
}

func appendClone(base []string, extra ...string) []string {
	out := make([]string, len(base), len(base)+len(extra))
	copy(out, base)
	return append(out, extra...)
}

func toSimpleChinese(n int) string {
	digits := []string{"零", "一", "二", "三", "四", "五", "六", "七", "八", "九"}
	if n <= 0 {
		return strconv.Itoa(n)
	}
	if n < 10 {
		return digits[n]
	}
	if n == 10 {
		return "十"
	}
	if n < 20 {
		return "十" + digits[n%10]
	}
	if n < 100 {
		tens := digits[n/10] + "十"
		if n%10 == 0 {
			return tens
		}
		return tens + digits[n%10]
	}
	return strconv.Itoa(n)
}
