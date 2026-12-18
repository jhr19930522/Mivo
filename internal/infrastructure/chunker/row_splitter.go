// Package chunker - row_splitter.go implements single-row atomic chunking
// (StrategyRow) for tabular / record-oriented datasets such as penalty case
// spreadsheets, CSV exports, and Markdown tables.
//
// Each non-empty data row becomes an independent Chunk with no cross-row
// merging. Rows remain intact up to max(DefaultRowMaxChunkSize, cfg.ChunkSize)
// (capped by cfg.TokenLimit when configured). Only an unusually long single
// row is sub-split within its own boundaries, carrying its leading row
// identifier in ContextHeader on continuation sub-chunks.
package chunker

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	rowLeadPrefixMaxRunes = 120
	rowSplitSearchWindow  = 400
)

// gfmTableSeparatorPattern matches GFM Markdown table delimiter rows such as
// "| --- | :---: | ---: |" or "--- | ---".
var gfmTableSeparatorPattern = regexp.MustCompile(
	`^(?:\|(?:[ \t]*:?-{3,}:?[ \t]*\|)+|[ \t]*:?-{3,}:?[ \t]*(?:\|[ \t]*:?-{3,}:?[ \t]*)+)$`,
)

type rowLine struct {
	trimmed   string
	startRune int
	endRune   int
}

type rowHeadingEntry struct {
	level int
	text  string
}

func splitByRow(text string, cfg SplitterConfig) []Chunk {
	if text == "" {
		return nil
	}

	rowMax := max(DefaultRowMaxChunkSize, cfg.ChunkSize)
	budget := tokenRuneBudget(cfg)
	if budget > 0 && budget < rowMax {
		rowMax = budget
	}

	lines := scanRowLines(text)
	var (
		chunks               []Chunk
		headings             []rowHeadingEntry
		activeTableHeader    string
		activeTableCols      int
		pendingEmptyTableSep string
		fence                markdownFence
	)

	for i := 0; i < len(lines); {
		line := lines[i]
		if line.trimmed == "" {
			if fence.length == 0 {
				activeTableHeader = ""
				activeTableCols = 0
				pendingEmptyTableSep = ""
			}
			i++
			continue
		}

		if inCode, isDelimiter := fence.consume(line.trimmed); inCode {
			if isDelimiter {
				activeTableHeader = ""
				activeTableCols = 0
				pendingEmptyTableSep = ""
				i++
				continue
			}
			baseCtx := formatRowHeadings(headings)
			emitRowChunks(&chunks, line, baseCtx, rowMax, budget)
			i++
			continue
		}

		if m := MarkdownHeadingPattern.FindStringSubmatch(line.trimmed); m != nil {
			level := len(m[1])
			if level >= 1 && level <= 6 {
				activeTableHeader = ""
				activeTableCols = 0
				pendingEmptyTableSep = ""
				for len(headings) > 0 && headings[len(headings)-1].level >= level {
					headings = headings[:len(headings)-1]
				}
				headings = append(headings, rowHeadingEntry{level: level, text: line.trimmed})
				i++
				continue
			}
		}

		// Handle MarkItDown-style tables whose column-name row was empty pipes
		// (e.g. "| | |\n| --- | --- |\n| ColA | ColB |\n| valA | valB |").
		if pendingEmptyTableSep != "" {
			if isGFMTableDataLine(line.trimmed) && i+1 < len(lines) && isGFMTableDataLine(lines[i+1].trimmed) {
				activeTableHeader = line.trimmed + "\n" + pendingEmptyTableSep
				activeTableCols = gfmRowColumnCount(line.trimmed)
				pendingEmptyTableSep = ""
				i++
				continue
			}
			pendingEmptyTableSep = ""
		}

		// Detect GFM table header + delimiter pair. Neither line is emitted as
		// a data chunk; instead the header travels in ContextHeader of each row.
		if i+1 < len(lines) && isGFMTableDataLine(line.trimmed) && isGFMTableSeparatorLine(lines[i+1].trimmed) {
			if isPipeRowEmpty(line.trimmed) {
				pendingEmptyTableSep = lines[i+1].trimmed
				activeTableHeader = ""
				activeTableCols = 0
			} else {
				activeTableHeader = line.trimmed + "\n" + lines[i+1].trimmed
				activeTableCols = gfmRowColumnCount(line.trimmed)
				pendingEmptyTableSep = ""
			}
			i += 2
			continue
		}

		// Skip standalone Markdown table separator rows or horizontal dividers.
		if isGFMTableSeparatorLine(line.trimmed) || VisualSeparatorPattern.MatchString(line.trimmed) {
			activeTableHeader = ""
			activeTableCols = 0
			i++
			continue
		}

		if activeTableHeader != "" {
			if !isGFMTableDataLine(line.trimmed) {
				activeTableHeader = ""
				activeTableCols = 0
			} else if cols := gfmRowColumnCount(line.trimmed); activeTableCols > 0 && cols > 0 && cols != activeTableCols {
				activeTableHeader = ""
				activeTableCols = 0
			}
		}

		baseCtx := joinRowContext(formatRowHeadings(headings), activeTableHeader)
		emitRowChunks(&chunks, line, baseCtx, rowMax, budget)
		i++
	}

	return chunks
}

// scanRowLines splits text into lines while tracking exact rune offsets into
// the original text so every emitted Chunk satisfies
// string([]rune(text)[c.Start:c.End]) == c.Content.
func scanRowLines(text string) []rowLine {
	var lines []rowLine
	bytePos := 0
	runePos := 0
	lineByteStart := 0
	lineRuneStart := 0

	flushLine := func(lineByteEnd, lineRuneEnd int) {
		raw := text[lineByteStart:lineByteEnd]
		trimmed, startRune, endRune := trimRowLineBounds(raw, lineRuneStart, lineRuneEnd)
		lines = append(lines, rowLine{
			trimmed:   trimmed,
			startRune: startRune,
			endRune:   endRune,
		})
	}

	for bytePos < len(text) {
		r, sz := utf8.DecodeRuneInString(text[bytePos:])
		if r == '\n' {
			flushLine(bytePos, runePos)
			bytePos += sz
			runePos++
			lineByteStart = bytePos
			lineRuneStart = runePos
			continue
		}
		if r == '\r' {
			flushLine(bytePos, runePos)
			bytePos += sz
			runePos++
			if bytePos < len(text) && text[bytePos] == '\n' {
				bytePos++
				runePos++
			}
			lineByteStart = bytePos
			lineRuneStart = runePos
			continue
		}
		bytePos += sz
		runePos++
	}
	if lineByteStart < len(text) || len(lines) == 0 {
		flushLine(bytePos, runePos)
	}
	return lines
}

func trimRowLineBounds(raw string, startRune, endRune int) (string, int, int) {
	leadingBytes := 0
	leadingRunes := 0
	for leadingBytes < len(raw) {
		r, sz := utf8.DecodeRuneInString(raw[leadingBytes:])
		if !unicode.IsSpace(r) {
			break
		}
		leadingBytes += sz
		leadingRunes++
	}
	if leadingBytes == len(raw) {
		return "", startRune + leadingRunes, startRune + leadingRunes
	}

	trailingBytes := len(raw)
	trailingRunes := 0
	for trailingBytes > leadingBytes {
		r, sz := utf8.DecodeLastRuneInString(raw[:trailingBytes])
		if !unicode.IsSpace(r) {
			break
		}
		trailingBytes -= sz
		trailingRunes++
	}
	return raw[leadingBytes:trailingBytes], startRune + leadingRunes, endRune - trailingRunes
}

func emitRowChunks(out *[]Chunk, line rowLine, baseCtx string, rowMax, budget int) {
	rowRunes := []rune(line.trimmed)
	if len(rowRunes) == 0 {
		return
	}

	firstLimit := rowMax
	if budget > 0 {
		if avail := budget - contextHeaderOverhead(baseCtx); avail > 0 && avail < firstLimit {
			firstLimit = avail
		}
	}
	if len(rowRunes) <= firstLimit {
		*out = append(*out, Chunk{
			Content:       line.trimmed,
			ContextHeader: baseCtx,
			Seq:           len(*out),
			Start:         line.startRune,
			End:           line.endRune,
		})
		return
	}

	leadPrefix := extractRowLeadPrefix(line.trimmed)
	contCtx := joinRowContext(baseCtx, leadPrefix)

	for offset, partIdx := 0, 0; offset < len(rowRunes); partIdx++ {
		ctxHeader := baseCtx
		if partIdx > 0 {
			ctxHeader = contCtx
		}

		limit := rowMax
		if budget > 0 {
			avail := budget - contextHeaderOverhead(ctxHeader)
			if avail < 64 && ctxHeader != baseCtx {
				ctxHeader = baseCtx
				avail = budget - contextHeaderOverhead(ctxHeader)
			}
			if avail < 64 && ctxHeader != "" {
				ctxHeader = ""
				avail = budget
			}
			if avail > 0 && avail < limit {
				limit = avail
			}
		}
		if limit < 1 {
			limit = 1
		}

		end := findRowSplitEnd(rowRunes, offset, limit)
		subStart, subEnd := trimRuneSliceBounds(rowRunes, offset, end)
		if subEnd > subStart {
			*out = append(*out, Chunk{
				Content:       string(rowRunes[subStart:subEnd]),
				ContextHeader: ctxHeader,
				Seq:           len(*out),
				Start:         line.startRune + subStart,
				End:           line.startRune + subEnd,
			})
		}
		if end <= offset {
			break
		}
		offset = end
	}
}

func contextHeaderOverhead(header string) int {
	if header == "" {
		return 0
	}
	return runeLen(header) + 2 // EmbeddingContent separates ContextHeader and Content with "\n\n".
}

func trimRuneSliceBounds(runes []rune, start, end int) (int, int) {
	for start < end && unicode.IsSpace(runes[start]) {
		start++
	}
	for end > start && unicode.IsSpace(runes[end-1]) {
		end--
	}
	return start, end
}

// findRowSplitEnd picks a clean break point inside a single oversized row.
// Priority order within the trailing search window:
//  1. Key-value field boundary ("," followed by "label:") or GFM pipe cell boundary ("|")
//  2. Sentence terminator (。！？；.!?; )
//  3. Clause punctuation (，,、)
//  4. Whitespace
//  5. Hard rune boundary at offset + limit
func findRowSplitEnd(runes []rune, offset, limit int) int {
	maxEnd := offset + limit
	if maxEnd >= len(runes) {
		return len(runes)
	}

	minBreak := maxEnd - rowSplitSearchWindow
	halfWindow := offset + limit/2
	if minBreak < halfWindow {
		minBreak = halfWindow
	}
	if minBreak <= offset {
		minBreak = offset + 1
	}

	bestPos := 0
	bestPrio := 99

	consider := func(pos, prio int) {
		if pos <= offset || pos > maxEnd {
			return
		}
		if prio < bestPrio || (prio == bestPrio && pos > bestPos) {
			bestPos = pos
			bestPrio = prio
		}
	}

	for i := maxEnd - 1; i >= minBreak; i-- {
		r := runes[i]
		switch r {
		case '|':
			consider(i+1, 1)
		case ',':
			if looksLikeKeyValueStart(runes, i+1) {
				consider(i+1, 1)
			} else {
				consider(i+1, 3)
			}
		case '。', '！', '？', '；':
			consider(i+1, 2)
		case '.', '!', '?', ';':
			if i+1 < len(runes) && unicode.IsSpace(runes[i+1]) {
				consider(i+1, 2)
			}
		case '，', '、':
			consider(i+1, 3)
		case ' ', '\t':
			consider(i+1, 4)
		}
	}

	if bestPos > offset {
		return bestPos
	}
	return maxEnd
}

// looksLikeKeyValueStart checks whether runes[idx:] begins with a short field
// label followed by ":" or "：" (e.g., "违法事实: ..." produced by ExcelParser
// or CSV row mode).
func looksLikeKeyValueStart(runes []rune, idx int) bool {
	for idx < len(runes) && unicode.IsSpace(runes[idx]) {
		idx++
	}
	if idx >= len(runes) {
		return false
	}
	const maxLabelLen = 32
	limit := idx + maxLabelLen
	if limit > len(runes) {
		limit = len(runes)
	}
	labelLen := 0
	for i := idx; i < limit; i++ {
		r := runes[i]
		if r == ':' || r == '：' {
			return labelLen > 0
		}
		if r == ',' || r == '，' || r == '。' || r == '\n' {
			return false
		}
		labelLen++
	}
	return false
}

// extractRowLeadPrefix builds a compact row-identity string for continuation
// sub-chunks of an oversized single row so retrieval still links continuation
// chunks back to the row's leading key fields (e.g. case ID / date / entity).
func extractRowLeadPrefix(row string) string {
	if isGFMTableDataLine(row) {
		parts := splitTableCells(row)
		var cells []string
		for _, p := range parts {
			cell := strings.TrimSpace(p)
			if cell == "" {
				continue
			}
			cells = append(cells, truncateRowRunes(cell, 48))
			if len(cells) >= 2 {
				break
			}
		}
		if len(cells) == 0 {
			return ""
		}
		prefix := "| " + strings.Join(cells, " | ") + " |"
		if runeLen(prefix) <= rowLeadPrefixMaxRunes {
			return prefix
		}
		return truncateRowRunes(prefix, rowLeadPrefixMaxRunes)
	}

	// Key-value row ("列名1: 值1,列名2: 值2,...")
	if idx := strings.IndexAny(row, ":："); idx > 0 && idx <= 48 {
		fields := splitKeyValueRowFields(row, 3)
		if len(fields) > 0 {
			var selected []string
			total := 0
			for _, f := range fields {
				f = strings.TrimSpace(f)
				if f == "" {
					continue
				}
				fLen := runeLen(f)
				sepLen := 0
				if len(selected) > 0 {
					sepLen = 2 // ", "
				}
				if len(selected) > 0 && total+sepLen+fLen > rowLeadPrefixMaxRunes {
					break
				}
				if len(selected) == 0 && fLen > rowLeadPrefixMaxRunes {
					f = truncateRowRunes(f, rowLeadPrefixMaxRunes)
					fLen = runeLen(f)
				}
				selected = append(selected, f)
				total += sepLen + fLen
			}
			if len(selected) > 0 {
				return strings.Join(selected, ", ")
			}
		}
	}

	return truncateRowRunes(row, 80)
}

func splitKeyValueRowFields(row string, maxFields int) []string {
	runes := []rune(row)
	var fields []string
	start := 0
	for i := 0; i < len(runes) && len(fields) < maxFields; i++ {
		if runes[i] == ',' && looksLikeKeyValueStart(runes, i+1) {
			fields = append(fields, string(runes[start:i]))
			start = i + 1
		}
	}
	if len(fields) < maxFields && start < len(runes) {
		fields = append(fields, string(runes[start:]))
	}
	return fields
}

func truncateRowRunes(s string, maxRunes int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= maxRunes {
		return string(runes)
	}
	return strings.TrimSpace(string(runes[:maxRunes]))
}

func isGFMTableSeparatorLine(trimmed string) bool {
	return gfmTableSeparatorPattern.MatchString(trimmed)
}

func isGFMTableDataLine(trimmed string) bool {
	if !strings.Contains(trimmed, "|") {
		return false
	}
	if isGFMTableSeparatorLine(trimmed) {
		return false
	}
	return gfmRowColumnCount(trimmed) >= 1
}

func gfmRowColumnCount(trimmed string) int {
	if strings.HasPrefix(trimmed, "|") {
		return tableRowColumnCount(trimmed)
	}
	parts := splitTableCells(trimmed)
	if len(parts) < 2 {
		return 0
	}
	return len(parts)
}

func isPipeRowEmpty(trimmed string) bool {
	for _, r := range trimmed {
		if r != '|' && r != ' ' && r != '\t' {
			return false
		}
	}
	return true
}

func formatRowHeadings(headings []rowHeadingEntry) string {
	if len(headings) == 0 {
		return ""
	}
	parts := make([]string, len(headings))
	for i, h := range headings {
		parts[i] = h.text
	}
	return strings.Join(parts, "\n")
}

func joinRowContext(parts ...string) string {
	var nonEmpty []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			nonEmpty = append(nonEmpty, p)
		}
	}
	return strings.Join(nonEmpty, "\n")
}
