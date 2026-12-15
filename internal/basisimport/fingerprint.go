package basisimport

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const fingerprintHeaderScanLimit = 10

// headerKeywords are common structural column header terms in regulatory reporting workbooks.
// Used only to locate header rows reliably so changing data rows below the header never
// invalidates a Format Profile fingerprint.
var headerKeywords = []string{
	"序号", "编号", "编码", "代码", "名称", "字段", "数据项", "报送项", "指标",
	"格式", "类型", "长度", "定义", "说明", "规则", "口径", "填报", "码值",
	"来源", "源系统", "系统", "界面", "路径", "映射", "表达式", "备注", "满足",
	"问题", "表名", "表号", "频度", "加载", "范围", "统计", "维度", "公式",
	"对应", "差异", "英文",
	"code", "name", "field", "format", "type", "definition", "rule",
	"source", "system", "screen", "mapping", "expression", "remark", "formula",
}

// ComputeFingerprint computes a deterministic 64-character lowercase SHA-256 hex digest
// over the normalized structural headers of a WorkbookSketch.
//
// Identical workbook header structures with different data rows yield the same fingerprint,
// while changes to header labels, column positions, or header merge block layout produce a
// different fingerprint.
func ComputeFingerprint(sketch *WorkbookSketch) string {
	if sketch == nil || len(sketch.Sheets) == 0 {
		sum := sha256.Sum256(nil)
		return hex.EncodeToString(sum[:])
	}

	sigs := make([]string, 0, len(sketch.Sheets))
	for i := range sketch.Sheets {
		sig := sheetHeaderSignature(&sketch.Sheets[i])
		if sig != "" {
			sigs = append(sigs, sig)
		}
	}
	sort.Strings(sigs)
	payload := strings.Join(sigs, "\n")
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func sheetHeaderSignature(s *SheetSketch) string {
	if s == nil || len(s.Rows) == 0 {
		return ""
	}
	headerIdx := detectHeaderRowIndex(s.Rows)
	if headerIdx < 0 || headerIdx >= len(s.Rows) {
		return ""
	}

	droppedSet := make(map[int]struct{}, len(s.DroppedCols))
	for _, c := range s.DroppedCols {
		droppedSet[c] = struct{}{}
	}

	row := s.Rows[headerIdx]
	cells := make([]string, 0, len(row))
	for c, raw := range row {
		if _, isDropped := droppedSet[c]; isDropped {
			continue
		}
		norm := normalizeFingerprintToken(raw)
		if norm == "" {
			continue
		}
		cells = append(cells, fmt.Sprintf("%d:%s", c, norm))
	}
	if len(cells) == 0 {
		return ""
	}

	// Capture structural merge geometry above the detected header row (coordinates only,
	// never bank-specific banner text) so changes to segment block width or multi-row
	// header spans yield a distinct fingerprint.
	headerRow1 := headerIdx + 1
	var mergeShapes []string
	for _, m := range s.Merges {
		sc, sr, err1 := ParseCellRef(m.StartCell)
		ec, er, err2 := ParseCellRef(m.EndCell)
		if err1 != nil || err2 != nil {
			continue
		}
		if sr < headerRow1 && ec > sc {
			mergeShapes = append(mergeShapes, fmt.Sprintf("%d:%d-%d:%d", sr, sc, er, ec))
		}
	}
	sort.Strings(mergeShapes)

	if len(mergeShapes) > 0 {
		return fmt.Sprintf("hdr=%s;merges=%s", strings.Join(cells, "|"), strings.Join(mergeShapes, ","))
	}
	return fmt.Sprintf("hdr=%s", strings.Join(cells, "|"))
}

// detectHeaderRowIndex selects the primary column-header row among the leading rows of a sheet.
func detectHeaderRowIndex(rows [][]string) int {
	limit := len(rows)
	if limit > fingerprintHeaderScanLimit {
		limit = fingerprintHeaderScanLimit
	}

	bestIdx := -1
	bestScore := -1
	bestDensity := -1

	for r := 0; r < limit; r++ {
		nonEmpty := 0
		numericCount := 0
		keywordHits := 0
		seenLabels := make(map[string]int)
		repeatBonus := 0

		for _, cell := range rows[r] {
			norm := normalizeFingerprintToken(cell)
			if norm == "" {
				continue
			}
			nonEmpty++
			if isPureNumericToken(norm) {
				numericCount++
				continue
			}
			if containsHeaderKeyword(norm) {
				keywordHits++
			}
			seenLabels[norm]++
			if seenLabels[norm] == 2 {
				repeatBonus += 2
			}
		}
		if nonEmpty == 0 {
			continue
		}

		// Penalize rows that look like data rows (starting with a numeric sequence or
		// containing mostly numeric values).
		score := keywordHits*10 + repeatBonus + nonEmpty - numericCount*6
		if len(rows[r]) > 0 && isPureNumericToken(normalizeFingerprintToken(rows[r][0])) {
			score -= 8
		}
		// Single-cell rows are typically sheet titles or section banners rather than column headers.
		if nonEmpty == 1 && keywordHits == 0 {
			score -= 5
		}

		if score > bestScore || (score == bestScore && nonEmpty > bestDensity) {
			bestScore = score
			bestDensity = nonEmpty
			bestIdx = r
		}
	}
	return bestIdx
}

func containsHeaderKeyword(norm string) bool {
	for _, kw := range headerKeywords {
		if strings.Contains(norm, kw) {
			return true
		}
	}
	return false
}

func isPureNumericToken(s string) bool {
	if s == "" {
		return false
	}
	cleaned := strings.ReplaceAll(s, ",", "")
	cleaned = strings.TrimSuffix(cleaned, "%")
	_, err := strconv.ParseFloat(cleaned, 64)
	return err == nil
}

// normalizeFingerprintToken lowercases, folds full-width ASCII/spaces to half-width,
// collapses whitespace runs (preserving a single space only between adjacent ASCII
// alphanumeric tokens so Chinese alignment spaces like "业 务 口 径" normalize cleanly),
// and trims edges.
func normalizeFingerprintToken(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	var prev rune
	pendingSpace := false

	for _, r := range s {
		// Full-width ASCII variants U+FF01..U+FF5E -> U+0021..U+007E.
		if r >= 0xFF01 && r <= 0xFF5E {
			r = r - 0xFEE0
		}
		if r == '\u3000' || unicode.IsSpace(r) {
			if prev != 0 {
				pendingSpace = true
			}
			continue
		}
		r = unicode.ToLower(r)
		if pendingSpace && isASCIIAlnum(prev) && isASCIIAlnum(r) {
			b.WriteByte(' ')
		}
		pendingSpace = false
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

func isASCIIAlnum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
}
