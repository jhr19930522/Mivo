package basisimport

import (
	"fmt"
	"sort"
	"strings"

	"github.com/xuri/excelize/v2"
)

// Default sniffing caps per ADR-0010.
const (
	DefaultMaxSampleRows = 30
	DefaultMaxSampleCols = 40
	DefaultMaxCellRunes  = 200
)

// SniffOptions controls workbook structural sampling and optional Line-1 de-identification.
type SniffOptions struct {
	// MaxSampleRows caps how many leading rows per sheet are included (default 30).
	MaxSampleRows int
	// MaxSampleCols caps how many leading columns per sheet are included (default 40).
	MaxSampleCols int
	// MaxCellRunes truncates individual sampled cell values to this rune length (default 200).
	MaxCellRunes int
	// DeidentifyFn optionally runs ADR-0009 Line-1 de-identification over each sheet's
	// sampled rows before the sketch is returned or sent to an external LLM.
	// droppedCols contains 0-based original column indices dropped by de-identification.
	DeidentifyFn func(sheetName string, rows [][]string) (cleaned [][]string, hits any, droppedCols []int)
}

// MergeRange describes a merged cell range in A1 notation (e.g. H2:L2) and its top-left value.
type MergeRange struct {
	StartCell string `json:"start_cell"`
	EndCell   string `json:"end_cell"`
	Value     string `json:"value,omitempty"`
}

// SheetSketch captures a single sheet's structural metadata and bounded sample rows.
type SheetSketch struct {
	Name           string       `json:"name"`
	TotalRows      int          `json:"total_rows"`
	TotalCols      int          `json:"total_cols"`
	Merges         []MergeRange `json:"merges,omitempty"`
	Rows           [][]string   `json:"rows"`
	DroppedCols    []int        `json:"dropped_cols,omitempty"`
	DeidentifyHits any          `json:"deidentify_hits,omitempty"`
}

// WorkbookSketch is the bounded structural preview sent to the Labeling Model to produce
// an ExtractionPlan (ADR-0010).
type WorkbookSketch struct {
	Sheets []SheetSketch `json:"sheets"`
}

// SniffWorkbook inspects each sheet of f and extracts bounded headers, merged cells,
// dimensions, and sample rows. When opts.DeidentifyFn is set, sampled cell values and
// merge values are de-identified before truncation while preserving original Excel
// column indices so column letters remain aligned with the source workbook.
func SniffWorkbook(f *excelize.File, opts SniffOptions) (*WorkbookSketch, error) {
	if f == nil {
		return nil, fmt.Errorf("sniff workbook: nil excelize file")
	}
	maxRows := opts.MaxSampleRows
	if maxRows <= 0 {
		maxRows = DefaultMaxSampleRows
	}
	maxCols := opts.MaxSampleCols
	if maxCols <= 0 {
		maxCols = DefaultMaxSampleCols
	}
	maxCellRunes := opts.MaxCellRunes
	if maxCellRunes <= 0 {
		maxCellRunes = DefaultMaxCellRunes
	}

	sheetNames := f.GetSheetList()
	sketch := &WorkbookSketch{
		Sheets: make([]SheetSketch, 0, len(sheetNames)),
	}

	for _, sheetName := range sheetNames {
		allRows, err := f.GetRows(sheetName)
		if err != nil {
			return nil, fmt.Errorf("read rows of sheet %q: %w", sheetName, err)
		}
		mergeCells, err := f.GetMergeCells(sheetName)
		if err != nil {
			return nil, fmt.Errorf("read merge cells of sheet %q: %w", sheetName, err)
		}

		totalRows := len(allRows)
		totalCols := 0
		for _, r := range allRows {
			if len(r) > totalCols {
				totalCols = len(r)
			}
		}
		type parsedMerge struct {
			startCell string
			endCell   string
			startCol  int
			startRow  int
			endCol    int
			endRow    int
			rawValue  string
		}
		parsedMerges := make([]parsedMerge, 0, len(mergeCells))
		for _, mc := range mergeCells {
			sc, sr, err1 := ParseCellRef(mc.GetStartAxis())
			ec, er, err2 := ParseCellRef(mc.GetEndAxis())
			if err1 != nil || err2 != nil {
				continue
			}
			if er > totalRows {
				totalRows = er
			}
			if ec > totalCols {
				totalCols = ec
			}
			parsedMerges = append(parsedMerges, parsedMerge{
				startCell: mc.GetStartAxis(),
				endCell:   mc.GetEndAxis(),
				startCol:  sc,
				startRow:  sr,
				endCol:    ec,
				endRow:    er,
				rawValue:  mc.GetCellValue(),
			})
		}

		sampleRowCount := totalRows
		if sampleRowCount > maxRows {
			sampleRowCount = maxRows
		}
		sampleColCount := totalCols
		if sampleColCount > maxCols {
			sampleColCount = maxCols
		}

		// Build rectangular sample matrix [sampleRowCount][sampleColCount] before de-identification
		// so we preserve original 0-based Excel column positions regardless of whether DeidentifyFn
		// removes dropped columns or blanks them in place.
		sampleRows := make([][]string, sampleRowCount)
		for r := 0; r < sampleRowCount; r++ {
			row := make([]string, sampleColCount)
			if r < len(allRows) {
				limit := len(allRows[r])
				if limit > sampleColCount {
					limit = sampleColCount
				}
				copy(row, allRows[r][:limit])
			}
			sampleRows[r] = row
		}
		// Ensure merge top-left values inside the sample window are present before de-identification.
		for _, pm := range parsedMerges {
			if pm.startRow >= 1 && pm.startRow <= sampleRowCount && pm.startCol >= 1 && pm.startCol <= sampleColCount {
				if sampleRows[pm.startRow-1][pm.startCol-1] == "" && pm.rawValue != "" {
					sampleRows[pm.startRow-1][pm.startCol-1] = pm.rawValue
				}
			}
		}

		var (
			hits       any
			droppedSet = make(map[int]struct{})
			dropped    []int
		)
		if opts.DeidentifyFn != nil && sampleRowCount > 0 && sampleColCount > 0 {
			cleaned, deidHits, droppedCols := opts.DeidentifyFn(sheetName, sampleRows)
			hits = deidHits
			droppedInWindow := 0
			for _, colIdx := range droppedCols {
				if colIdx < 0 {
					continue
				}
				if _, exists := droppedSet[colIdx]; !exists {
					droppedSet[colIdx] = struct{}{}
					dropped = append(dropped, colIdx)
					if colIdx < sampleColCount {
						droppedInWindow++
					}
				}
			}
			sort.Ints(dropped)
			sampleRows = reconcileDeidentifiedRows(cleaned, sampleRowCount, sampleColCount, droppedSet, droppedInWindow)
		}

		// Truncate cells to maxCellRunes AFTER de-identification so bank names are never
		// split by truncation before being replaced. Trim trailing empty cells per row.
		finalRows := make([][]string, len(sampleRows))
		for r, row := range sampleRows {
			lastNonEmpty := -1
			outRow := make([]string, len(row))
			for c, val := range row {
				if _, isDropped := droppedSet[c]; isDropped {
					outRow[c] = ""
					continue
				}
				val = trimRunes(val, maxCellRunes)
				outRow[c] = val
				if val != "" {
					lastNonEmpty = c
				}
			}
			if lastNonEmpty < 0 {
				finalRows[r] = []string{}
			} else {
				finalRows[r] = outRow[:lastNonEmpty+1]
			}
		}

		// Collect merges inside the sample window using ONLY de-identified, truncated values.
		var merges []MergeRange
		for _, pm := range parsedMerges {
			if pm.startRow > sampleRowCount || pm.startCol > sampleColCount {
				continue
			}
			if mergeFullyDropped(pm.startCol-1, pm.endCol-1, droppedSet) {
				continue
			}
			val := ""
			if pm.startRow-1 < len(finalRows) && pm.startCol-1 < len(finalRows[pm.startRow-1]) {
				val = finalRows[pm.startRow-1][pm.startCol-1]
			}
			merges = append(merges, MergeRange{
				StartCell: pm.startCell,
				EndCell:   pm.endCell,
				Value:     val,
			})
		}

		sketch.Sheets = append(sketch.Sheets, SheetSketch{
			Name:           sheetName,
			TotalRows:      totalRows,
			TotalCols:      totalCols,
			Merges:         merges,
			Rows:           finalRows,
			DroppedCols:    dropped,
			DeidentifyHits: hits,
		})
	}

	return sketch, nil
}

// reconcileDeidentifiedRows aligns de-identified rows back onto original Excel column indices.
// If DeidentifyFn physically removed dropped columns (compacted width == sampleColCount - droppedInWindow),
// empty placeholders are reinserted at dropped indices; otherwise dropped indices are cleared in place.
func reconcileDeidentifiedRows(
	cleaned [][]string,
	sampleRowCount int,
	sampleColCount int,
	droppedSet map[int]struct{},
	droppedInWindow int,
) [][]string {
	if len(cleaned) == 0 {
		return make([][]string, sampleRowCount)
	}
	compacted := false
	if droppedInWindow > 0 {
		expectedCompacted := sampleColCount - droppedInWindow
		for _, row := range cleaned {
			if len(row) == expectedCompacted {
				compacted = true
				break
			}
			if len(row) == sampleColCount {
				compacted = false
				break
			}
		}
	}

	out := make([][]string, len(cleaned))
	for r, row := range cleaned {
		aligned := make([]string, sampleColCount)
		if compacted {
			src := 0
			for c := 0; c < sampleColCount; c++ {
				if _, isDropped := droppedSet[c]; isDropped {
					continue
				}
				if src < len(row) {
					aligned[c] = row[src]
					src++
				}
			}
		} else {
			limit := len(row)
			if limit > sampleColCount {
				limit = sampleColCount
			}
			for c := 0; c < limit; c++ {
				if _, isDropped := droppedSet[c]; isDropped {
					continue
				}
				aligned[c] = row[c]
			}
		}
		out[r] = aligned
	}
	return out
}

func mergeFullyDropped(startCol0, endCol0 int, droppedSet map[int]struct{}) bool {
	if len(droppedSet) == 0 {
		return false
	}
	for c := startCol0; c <= endCol0; c++ {
		if _, ok := droppedSet[c]; !ok {
			return false
		}
	}
	return true
}

// RenderSketchForPrompt renders a WorkbookSketch into XML-isolated <sheet> blocks
// suitable for passing to the Labeling Model while defending against prompt injection.
func RenderSketchForPrompt(sketch *WorkbookSketch) string {
	if sketch == nil || len(sketch.Sheets) == 0 {
		return ""
	}
	var b strings.Builder
	for i, s := range sketch.Sheets {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "<sheet name=\"%s\" total_rows=\"%d\" total_cols=\"%d\">\n",
			escapeXMLAttr(s.Name), s.TotalRows, s.TotalCols)

		if len(s.Merges) > 0 {
			b.WriteString("merges: ")
			for mi, m := range s.Merges {
				if mi > 0 {
					b.WriteString(", ")
				}
				fmt.Fprintf(&b, "%s:%s=\"%s\"",
					escapeXMLText(m.StartCell),
					escapeXMLText(m.EndCell),
					escapeXMLText(normalizeSingleLine(m.Value)))
			}
			b.WriteByte('\n')
		}

		droppedSet := make(map[int]struct{}, len(s.DroppedCols))
		for _, c := range s.DroppedCols {
			droppedSet[c] = struct{}{}
		}

		for r, row := range s.Rows {
			var parts []string
			for c, val := range row {
				if _, isDropped := droppedSet[c]; isDropped {
					continue
				}
				trimmed := normalizeSingleLine(val)
				if trimmed == "" {
					continue
				}
				parts = append(parts, fmt.Sprintf("%s=\"%s\"", IndexToColLetter(c+1), escapeXMLText(trimmed)))
			}
			if len(parts) == 0 {
				continue
			}
			fmt.Fprintf(&b, "row %d: %s\n", r+1, strings.Join(parts, " | "))
		}
		b.WriteString("</sheet>")
	}
	return b.String()
}

func normalizeSingleLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.TrimSpace(s)
}

func escapeXMLAttr(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"\"", "&quot;",
		"<", "&lt;",
		">", "&gt;",
	)
	return r.Replace(s)
}

func escapeXMLText(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
	)
	return r.Replace(s)
}
