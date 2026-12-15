package anonymize

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const defaultMaxHeaderScanRows = 10

// personOrContactCJKKeywords lists the Chinese header keywords that identify
// person-name or contact-information columns to drop during import (ADR-0009 Line 1).
var personOrContactCJKKeywords = []string{
	"修订人",
	"对接人",
	"提出人",
	"处理人",
	"验证人",
	"负责人",
	"联系人",
	"人员",
	"电话",
	"邮箱",
}

// baHeaderTokenRegex matches standalone or non-ASCII-letter-bounded "BA"
// (case-insensitive) so headers like "BA", "业务BA", "BA负责人", "IT/BA",
// "业务(BA)" match, while English words such as "balance", "base", "bank",
// "database", or "IBAN" do not.
var baHeaderTokenRegex = regexp.MustCompile(`(?i)(^|[^A-Za-z])ba([^A-Za-z]|$)`)

// commonHeaderHints help auto-detection prefer genuine table header rows over
// sparse title banners or data rows.
var commonHeaderHints = []string{
	"序号",
	"名称",
	"编码",
	"字段",
	"报送项",
	"数据格式",
	"业务规则",
	"源系统",
	"界面",
	"口径",
	"备注",
	"说明",
	"定义",
}

// DroppedColumn describes a sheet column removed during de-identification.
type DroppedColumn struct {
	ColIndex  int    `json:"col_index"`
	ColLetter string `json:"col_letter"`
	Header    string `json:"header"`
	Reason    string `json:"reason"`
}

// DeidentifyHit records a bank name, alias, or custom term replacement in a
// surviving cell during import de-identification.
type DeidentifyHit struct {
	Sheet       string `json:"sheet"`
	Row         int    `json:"row"`       // 1-based Excel row number
	Col         string `json:"col"`       // Excel column letter of the original column
	ColIndex    int    `json:"col_index"` // 0-based original column index
	Original    string `json:"original"`
	MatchedTerm string `json:"matched_term"`
	Replacement string `json:"replacement"`
	Count       int    `json:"count"`
}

// DeidentifyOptions controls sheet-level de-identification.
type DeidentifyOptions struct {
	SheetName         string
	HeaderRow         *int     // 0-based header row index; nil auto-detects within top rows
	MaxHeaderScanRows int      // caps rows inspected during auto-detection (default 10)
	CustomTerms       []string // importer-supplied extra terms to replace alongside Denylist
}

// DeidentifyResult holds cleaned sheet rows, dropped column metadata, column
// index mappings, and cell-level replacement hits for human preview review.
type DeidentifyResult struct {
	Sheet          string          `json:"sheet"`
	HeaderRow      int             `json:"header_row"` // 0-based detected/used header row (-1 if none)
	CleanedRows    [][]string      `json:"cleaned_rows"`
	DroppedColumns []DroppedColumn `json:"dropped_columns"`
	OrigToNewCol   map[int]int     `json:"orig_to_new_col"`
	NewToOrigCol   []int           `json:"new_to_orig_col"`
	Hits           []DeidentifyHit `json:"hits"`
}

// IsPersonOrContactHeader reports whether header names a person-name or
// contact-information column that must be dropped under ADR-0009 Line 1.
func IsPersonOrContactHeader(header string) bool {
	_, ok := matchPersonOrContactHeader(header)
	return ok
}

func matchPersonOrContactHeader(header string) (string, bool) {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return "", false
	}

	nfkc := norm.NFKC.String(trimmed)

	// Check token-aware BA BEFORE stripping spaces so spaces act as separators.
	if baHeaderTokenRegex.MatchString(nfkc) {
		return "BA", true
	}

	// Strip inline whitespace / zero-width chars so "对 接 人" or "电　话" matches.
	compact := stripAllWhitespace(nfkc)
	for _, kw := range personOrContactCJKKeywords {
		if strings.Contains(compact, kw) {
			return kw, true
		}
	}
	return "", false
}

// DeidentifySheet runs ADR-0009 Line 1 de-identification on a sheet with
// automatic header row detection.
func DeidentifySheet(sheetName string, rows [][]string, dl *Denylist, customTerms []string) *DeidentifyResult {
	return DeidentifySheetWithOptions(rows, dl, DeidentifyOptions{
		SheetName:   sheetName,
		CustomTerms: customTerms,
	})
}

// DeidentifySheetWithOptions runs ADR-0009 Line 1 de-identification on rows:
//  1. Identifies the column header row (explicit or auto-detected).
//  2. Drops every column whose header matches IsPersonOrContactHeader.
//  3. Replaces all denylist terms and opts.CustomTerms in every surviving cell.
//  4. Returns CleanedRows, DroppedColumns, original<->new column mappings, and Hits.
func DeidentifySheetWithOptions(rows [][]string, dl *Denylist, opts DeidentifyOptions) *DeidentifyResult {
	res := &DeidentifyResult{
		Sheet:          opts.SheetName,
		HeaderRow:      -1,
		CleanedRows:    make([][]string, 0, len(rows)),
		DroppedColumns: make([]DroppedColumn, 0),
		OrigToNewCol:   make(map[int]int),
		NewToOrigCol:   make([]int, 0),
		Hits:           make([]DeidentifyHit, 0),
	}
	if len(rows) == 0 {
		return res
	}

	maxCols := 0
	for _, row := range rows {
		if len(row) > maxCols {
			maxCols = len(row)
		}
	}

	headerRow := -1
	if opts.HeaderRow != nil {
		if *opts.HeaderRow >= 0 && *opts.HeaderRow < len(rows) {
			headerRow = *opts.HeaderRow
		}
	} else {
		maxScan := opts.MaxHeaderScanRows
		if maxScan <= 0 {
			maxScan = defaultMaxHeaderScanRows
		}
		headerRow = detectHeaderRow(rows, maxScan)
	}
	res.HeaderRow = headerRow

	droppedSet := make(map[int]struct{})
	if headerRow >= 0 && headerRow < len(rows) {
		for colIdx, cell := range rows[headerRow] {
			if kw, matched := matchPersonOrContactHeader(cell); matched {
				droppedSet[colIdx] = struct{}{}
				res.DroppedColumns = append(res.DroppedColumns, DroppedColumn{
					ColIndex:  colIdx,
					ColLetter: ColIndexToLetter(colIdx),
					Header:    strings.TrimSpace(cell),
					Reason:    "matched header keyword: " + kw,
				})
			}
		}
	}

	for origCol := 0; origCol < maxCols; origCol++ {
		if _, dropped := droppedSet[origCol]; dropped {
			continue
		}
		newCol := len(res.NewToOrigCol)
		res.OrigToNewCol[origCol] = newCol
		res.NewToOrigCol = append(res.NewToOrigCol, origCol)
	}

	effectiveDL := dl.WithExtra(opts.CustomTerms)

	for rowIdx, row := range rows {
		cleaned := make([]string, 0, len(row))
		for colIdx, cell := range row {
			if _, dropped := droppedSet[colIdx]; dropped {
				continue
			}
			if effectiveDL.IsEmpty() || cell == "" {
				cleaned = append(cleaned, cell)
				continue
			}
			filtered, hits := effectiveDL.FilterWithHits(cell)
			cleaned = append(cleaned, filtered)
			if len(hits) > 0 {
				colLetter := ColIndexToLetter(colIdx)
				for _, h := range hits {
					res.Hits = append(res.Hits, DeidentifyHit{
						Sheet:       opts.SheetName,
						Row:         rowIdx + 1,
						Col:         colLetter,
						ColIndex:    colIdx,
						Original:    h.Original,
						MatchedTerm: h.MatchedTerm,
						Replacement: h.Replacement,
						Count:       h.Count,
					})
				}
			}
		}
		res.CleanedRows = append(res.CleanedRows, cleaned)
	}

	return res
}

// ColIndexToLetter converts a 0-based column index to its Excel column letter
// (0 -> "A", 25 -> "Z", 26 -> "AA"). Returns "" for negative indices.
func ColIndexToLetter(idx int) string {
	if idx < 0 {
		return ""
	}
	var buf []byte
	n := idx + 1
	for n > 0 {
		n--
		buf = append(buf, byte('A'+n%26))
		n /= 26
	}
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 {
		buf[i], buf[j] = buf[j], buf[i]
	}
	return string(buf)
}

func stripAllWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsSpace(r) || isZeroWidth(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// detectHeaderRow selects the most likely 0-based column header row within the
// first maxScan rows of a sheet. It counts adjacent non-empty runs
// (trimmed != prevTrimmed) rather than globally distinct strings so that:
//   - propagated merged title/segment banners collapse to 1..K runs, while
//   - wide multi-segment sheets (e.g. 3..13 EAST segments repeating the same
//     column headers across blocks) retain full column coverage and full
//     header-keyword credit.
func detectHeaderRow(rows [][]string, maxScan int) int {
	limit := min(len(rows), maxScan)
	if limit == 0 {
		return -1
	}

	maxRuns := 0
	runCounts := make([]int, limit)
	for r := 0; r < limit; r++ {
		runs := 0
		prev := ""
		for _, cell := range rows[r] {
			trimmed := strings.TrimSpace(cell)
			if trimmed == "" {
				prev = ""
				continue
			}
			if trimmed != prev {
				runs++
				prev = trimmed
			}
		}
		runCounts[r] = runs
		if runs > maxRuns {
			maxRuns = runs
		}
	}
	if maxRuns == 0 {
		return -1
	}

	bestRow := -1
	bestScore := -1

	minCoverage := maxRuns / 2
	if maxRuns >= 2 && minCoverage < 2 {
		minCoverage = 2
	}

	for r := 0; r < limit; r++ {
		runs := runCounts[r]
		if runs == 0 {
			continue
		}
		if maxRuns >= 2 && runs < minCoverage {
			continue
		}

		headerLikeRuns := 0
		keywordHits := 0
		prev := ""
		for _, cell := range rows[r] {
			trimmed := strings.TrimSpace(cell)
			if trimmed == "" {
				prev = ""
				continue
			}
			if trimmed == prev {
				continue
			}
			prev = trimmed

			rLen := utf8.RuneCountInString(trimmed)
			if rLen <= 30 && !isNumericOrCodeOnly(trimmed) {
				headerLikeRuns++
			}
			if rLen <= 20 && !strings.ContainsAny(trimmed, ":：,，;；。") {
				if IsPersonOrContactHeader(trimmed) || containsCommonHeaderHint(trimmed) {
					keywordHits++
				}
			}
		}

		// Weigh adjacent short-text runs heavily so merged banners lose to
		// column headers, and do not cap keywordHits so wide repeating
		// multi-segment headers decisively beat data rows.
		score := headerLikeRuns*100 + keywordHits*25 - r*5
		if score > bestScore {
			bestScore = score
			bestRow = r
		}
	}

	if bestRow == -1 {
		for r := 0; r < limit; r++ {
			if runCounts[r] > 0 {
				return r
			}
		}
	}
	return bestRow
}

func isNumericOrCodeOnly(s string) bool {
	hasDigit := false
	for _, r := range s {
		if unicode.IsDigit(r) {
			hasDigit = true
			continue
		}
		if r == '.' || r == '-' || r == '/' || r == ':' || r == ',' || r == '%' || r == '+' || unicode.IsSpace(r) {
			continue
		}
		return false
	}
	return hasDigit
}

func containsCommonHeaderHint(s string) bool {
	compact := stripAllWhitespace(norm.NFKC.String(s))
	for _, hint := range commonHeaderHints {
		if strings.Contains(compact, hint) {
			return true
		}
	}
	return false
}
