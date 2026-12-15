package basisimport

import (
	"fmt"
	"sort"
	"strings"
)

// Defaults for compact LLM prompt rendering and multi-batch planning.
const (
	DefaultPromptMaxRowsPerSheet   = 14
	DefaultPromptMaxColsPerSheet   = 24
	DefaultPromptMaxCellRunes      = 80
	DefaultPromptMaxMergesPerSheet = 40
	DefaultPromptMaxSheetChars     = 6000
	DefaultMaxGroupsPerBatch       = 8
	DefaultMaxCharsPerBatch        = 36000
)

// PromptRenderOptions bounds how much of each representative sheet is serialized into
// the Labeling Model prompt so large multi-sheet workbooks stay well within context
// and completion token budgets.
type PromptRenderOptions struct {
	MaxRowsPerSheet   int
	MaxColsPerSheet   int
	MaxCellRunes      int
	MaxMergesPerSheet int
	MaxSheetChars     int
}

// SheetStructureGroup clusters workbook sheets that share the exact same structural
// header layout (including repeating multi-segment column blocks with varying block counts).
// Only Representative is sent to the Labeling Model; ExpandGroupedPlan clones the
// resulting SheetPlan deterministically across every sheet in Members.
type SheetStructureGroup struct {
	ID               string
	Signature        string
	Representative   SheetSketch
	Members          []string
	HeaderRowIndex   int
	RepeatStartCol   int // 0-based start column of detected repeating segment block, or -1
	RepeatBlockWidth int // width of detected repeating segment block, or 0
}

// standaloneMetadataKeywords marks non-data tabs (version logs, catalogs, issue trackers)
// that are kept in singleton groups so they are never conflated with data sheets.
var standaloneMetadataKeywords = []string{
	"目录", "索引", "版本", "修订", "修改记录", "变更记录", "更新记录",
	"需求分工", "分工表", "需求跟踪", "问题清单", "遗留问题", "填报说明",
	"使用说明", "说明页", "封面", "总览",
	"catalog", "index", "changelog", "history", "readme", "version", "issue",
}

// SheetStructureGroups groups sheets in sketch by structural layout equivalence.
// Preserves deterministic workbook order for groups and members.
func SheetStructureGroups(sketch *WorkbookSketch) []SheetStructureGroup {
	if sketch == nil || len(sketch.Sheets) == 0 {
		return nil
	}

	type sheetProfile struct {
		idx            int
		sheet          SheetSketch
		standalone     bool
		headerIdx      int
		normHeader     []string // positional normalized headers (dropped cols = "")
		lastNonEmpty   int
		repeatStart    int
		repeatWidth    int
		repeatBlockKey string
		mergeRowMask   string
	}

	profiles := make([]sheetProfile, len(sketch.Sheets))
	// Collect repeating block patterns observed on multi-segment sheets so a sibling
	// sheet with only 1 segment block using the exact same left headers + 1 block copy
	// collapses into the same group.
	type repeatCandidate struct {
		headerIdx int
		leftKey   string
		startCol  int
		width     int
		block     []string
		blockKey  string
	}
	knownRepeats := make([]repeatCandidate, 0)
	seenRepeats := make(map[string]struct{})

	for i, s := range sketch.Sheets {
		p := sheetProfile{
			idx:         i,
			sheet:       s,
			standalone:  isStandaloneMetadataSheet(s.Name),
			headerIdx:   detectHeaderRowIndex(s.Rows),
			repeatStart: -1,
		}
		if p.headerIdx >= 0 && p.headerIdx < len(s.Rows) {
			p.normHeader, p.lastNonEmpty = normalizedHeaderRow(&s, p.headerIdx)
			if !p.standalone && p.lastNonEmpty >= 3 {
				if startCol, width, block := detectRepeatingHeaderBlock(p.normHeader, p.lastNonEmpty); width > 0 {
					p.repeatStart = startCol
					p.repeatWidth = width
					p.repeatBlockKey = strings.Join(block, "|")
					leftKey := joinPositionalHeader(p.normHeader, startCol)
					rk := fmt.Sprintf("%d|%s|%d|%d|%s", p.headerIdx, leftKey, startCol, width, p.repeatBlockKey)
					if _, exists := seenRepeats[rk]; !exists {
						seenRepeats[rk] = struct{}{}
						knownRepeats = append(knownRepeats, repeatCandidate{
							headerIdx: p.headerIdx,
							leftKey:   leftKey,
							startCol:  startCol,
							width:     width,
							block:     block,
							blockKey:  p.repeatBlockKey,
						})
					}
				}
			}
			p.mergeRowMask = headerMergeRowMask(&s, p.headerIdx)
		}
		profiles[i] = p
	}

	// Second pass: match single-segment sheets against known repeating block patterns
	// from multi-segment siblings in the same workbook.
	for i := range profiles {
		p := &profiles[i]
		if p.standalone || p.repeatWidth > 0 || p.headerIdx < 0 || len(p.normHeader) == 0 {
			continue
		}
		for _, cand := range knownRepeats {
			if cand.headerIdx != p.headerIdx {
				continue
			}
			if joinPositionalHeader(p.normHeader, cand.startCol) != cand.leftKey {
				continue
			}
			if matchesSingleBlockAt(p.normHeader, cand.startCol, cand.block) {
				p.repeatStart = cand.startCol
				p.repeatWidth = cand.width
				p.repeatBlockKey = cand.blockKey
				break
			}
		}
	}

	groupOrder := make([]string, 0, len(profiles))
	groupsBySig := make(map[string]*SheetStructureGroup, len(profiles))
	repScoreBySig := make(map[string]int, len(profiles))

	for i := range profiles {
		p := &profiles[i]
		var sig string
		switch {
		case p.standalone:
			sig = fmt.Sprintf("standalone:%d:%s", i, p.sheet.Name)
		case p.headerIdx < 0 || p.lastNonEmpty < 0:
			sig = "empty_sheet"
		case p.repeatWidth > 0:
			leftKey := joinPositionalHeader(p.normHeader, p.repeatStart)
			sig = fmt.Sprintf("repeat:h=%d;left=%s;start=%d;w=%d;blk=%s;m=%s",
				p.headerIdx, leftKey, p.repeatStart, p.repeatWidth, p.repeatBlockKey, p.mergeRowMask)
		default:
			fullKey := joinPositionalHeader(p.normHeader, p.lastNonEmpty+1)
			sig = fmt.Sprintf("fixed:h=%d;cols=%s;m=%s", p.headerIdx, fullKey, p.mergeRowMask)
		}

		score := representativeScore(&p.sheet, p.headerIdx, p.repeatStart, p.repeatWidth)
		g, exists := groupsBySig[sig]
		if !exists {
			g = &SheetStructureGroup{
				Signature:        sig,
				Representative:   p.sheet,
				Members:          []string{p.sheet.Name},
				HeaderRowIndex:   p.headerIdx,
				RepeatStartCol:   p.repeatStart,
				RepeatBlockWidth: p.repeatWidth,
			}
			groupsBySig[sig] = g
			repScoreBySig[sig] = score
			groupOrder = append(groupOrder, sig)
			continue
		}
		g.Members = append(g.Members, p.sheet.Name)
		if score > repScoreBySig[sig] {
			g.Representative = p.sheet
			repScoreBySig[sig] = score
		}
	}

	out := make([]SheetStructureGroup, 0, len(groupOrder))
	for idx, sig := range groupOrder {
		g := groupsBySig[sig]
		g.ID = fmt.Sprintf("G%d", idx+1)
		out = append(out, *g)
	}
	return out
}

func isStandaloneMetadataSheet(name string) bool {
	norm := normalizeFingerprintToken(name)
	if norm == "" {
		return false
	}
	for _, kw := range standaloneMetadataKeywords {
		if strings.Contains(norm, kw) {
			return true
		}
	}
	return false
}

func normalizedHeaderRow(s *SheetSketch, headerIdx int) ([]string, int) {
	if s == nil || headerIdx < 0 || headerIdx >= len(s.Rows) {
		return nil, -1
	}
	droppedSet := make(map[int]struct{}, len(s.DroppedCols))
	for _, c := range s.DroppedCols {
		droppedSet[c] = struct{}{}
	}
	row := s.Rows[headerIdx]
	out := make([]string, len(row))
	lastNonEmpty := -1
	for c, cell := range row {
		if _, isDropped := droppedSet[c]; isDropped {
			continue
		}
		norm := normalizeFingerprintToken(cell)
		out[c] = norm
		if norm != "" {
			lastNonEmpty = c
		}
	}
	return out, lastNonEmpty
}

// detectRepeatingHeaderBlock finds the earliest column startCol and smallest block width W
// (2..12) whose positional header labels repeat immediately at startCol+W (at least 2 full
// blocks, with >= 2 non-empty labels in the block).
func detectRepeatingHeaderBlock(normHeader []string, lastNonEmpty int) (startCol int, width int, block []string) {
	limit := lastNonEmpty + 1
	if limit > len(normHeader) {
		limit = len(normHeader)
	}
	if limit < 4 {
		return -1, 0, nil
	}
	for start := 1; start < limit-3; start++ {
		if normHeader[start] == "" {
			continue
		}
		for w := 2; w <= 12; w++ {
			if start+2*w-1 > lastNonEmpty {
				break
			}
			// Require the block to contain at least 2 non-empty distinct header tokens.
			nonEmpty := 0
			distinct := make(map[string]struct{}, w)
			for off := 0; off < w; off++ {
				tok := normHeader[start+off]
				if tok != "" {
					nonEmpty++
					distinct[tok] = struct{}{}
				}
			}
			if nonEmpty < 2 || len(distinct) < 2 {
				continue
			}

			// Verify block 0 == block 1 at every offset (allowing numbered suffixes such as "源系统1"/"源系统2").
			matchesSecond := true
			for off := 0; off < w; off++ {
				if stripTrailingDigits(normHeader[start+off]) != stripTrailingDigits(normHeader[start+w+off]) {
					matchesSecond = false
					break
				}
			}
			if !matchesSecond {
				continue
			}

			// Verify every remaining non-empty cell to the right also follows this repeating block.
			allFollow := true
			for col := start + 2*w; col <= lastNonEmpty; col++ {
				expected := stripTrailingDigits(normHeader[start+((col-start)%w)])
				if normHeader[col] != "" && stripTrailingDigits(normHeader[col]) != expected {
					allFollow = false
					break
				}
			}
			if !allFollow {
				continue
			}

			blk := make([]string, w)
			for off := 0; off < w; off++ {
				blk[off] = stripTrailingDigits(normHeader[start+off])
			}
			return start, w, blk
		}
	}
	return -1, 0, nil
}

// matchesSingleBlockAt checks whether normHeader[startCol:] represents 1 copy (possibly
// with trailing blank optional columns omitted) of block.
func matchesSingleBlockAt(normHeader []string, startCol int, block []string) bool {
	if startCol < 0 || len(block) == 0 || startCol >= len(normHeader) {
		return false
	}
	w := len(block)
	matchedNonEmpty := 0
	for off := 0; off < w; off++ {
		col := startCol + off
		got := ""
		if col < len(normHeader) {
			got = normHeader[col]
		}
		if got == "" && block[off] == "" {
			continue
		}
		if got != "" && stripTrailingDigits(got) == block[off] {
			matchedNonEmpty++
			continue
		}
		// Allow trailing optional columns (after at least 2 matched columns) to be blank.
		if got == "" && matchedNonEmpty >= 2 {
			continue
		}
		return false
	}
	// Ensure no stray unexpected headers exist past the single block.
	for col := startCol + w; col < len(normHeader); col++ {
		if normHeader[col] != "" {
			return false
		}
	}
	return matchedNonEmpty >= 2
}

func stripTrailingDigits(s string) string {
	end := len(s)
	for end > 0 && s[end-1] >= '0' && s[end-1] <= '9' {
		end--
	}
	if end == 0 {
		return s
	}
	return strings.TrimRight(s[:end], "-_# ")
}

func joinPositionalHeader(normHeader []string, endExclusive int) string {
	if endExclusive <= 0 {
		return ""
	}
	if endExclusive > len(normHeader) {
		endExclusive = len(normHeader)
	}
	parts := make([]string, 0, endExclusive)
	for c := 0; c < endExclusive; c++ {
		if normHeader[c] != "" {
			parts = append(parts, fmt.Sprintf("%d:%s", c, normHeader[c]))
		}
	}
	return strings.Join(parts, "|")
}

// headerMergeRowMask summarizes which 1-based rows above headerIdx carry horizontal merges,
// independent of how many segment blocks exist on that sheet.
func headerMergeRowMask(s *SheetSketch, headerIdx int) string {
	if s == nil || len(s.Merges) == 0 || headerIdx <= 0 {
		return ""
	}
	headerRow1 := headerIdx + 1
	rowSet := make(map[int]struct{})
	for _, m := range s.Merges {
		sc, sr, err1 := ParseCellRef(m.StartCell)
		ec, _, err2 := ParseCellRef(m.EndCell)
		if err1 != nil || err2 != nil {
			continue
		}
		if sr < headerRow1 && ec > sc {
			rowSet[sr] = struct{}{}
		}
	}
	if len(rowSet) == 0 {
		return ""
	}
	rows := make([]int, 0, len(rowSet))
	for r := range rowSet {
		rows = append(rows, r)
	}
	sort.Ints(rows)
	parts := make([]string, len(rows))
	for i, r := range rows {
		parts[i] = fmt.Sprintf("%d", r)
	}
	return strings.Join(parts, ",")
}

// representativeScore favors a sheet that clearly demonstrates 2–3 segment blocks (when
// repeating) and contains non-empty sample data rows below the header.
func representativeScore(s *SheetSketch, headerIdx, repeatStart, repeatWidth int) int {
	if s == nil {
		return -1
	}
	score := 0
	if headerIdx >= 0 && len(s.Rows) > headerIdx+1 {
		dataRows := 0
		for r := headerIdx + 1; r < len(s.Rows); r++ {
			for _, cell := range s.Rows[r] {
				if strings.TrimSpace(cell) != "" {
					dataRows++
					break
				}
			}
		}
		if dataRows > 10 {
			dataRows = 10
		}
		score += dataRows * 20
	}
	if repeatStart >= 0 && repeatWidth > 0 && s.TotalCols > repeatStart {
		blocks := (s.TotalCols - repeatStart + repeatWidth - 1) / repeatWidth
		switch {
		case blocks >= 2 && blocks <= 4:
			score += 300 // ideal: shows 2–4 blocks clearly inside compact prompt col window
		case blocks > 4:
			score += 200
		case blocks == 1:
			score += 50
		}
	} else {
		cols := s.TotalCols
		if cols > 30 {
			cols = 30
		}
		score += cols * 2
	}
	return score
}

// BatchSheetGroups splits structural groups into prompt-sized batches bounded by
// maxGroupsPerBatch and maxCharsPerBatch so no single Labeling Model call exceeds
// input context or output completion token limits.
func BatchSheetGroups(
	groups []SheetStructureGroup,
	maxGroupsPerBatch int,
	maxCharsPerBatch int,
	opts PromptRenderOptions,
) [][]SheetStructureGroup {
	if len(groups) == 0 {
		return nil
	}
	if maxGroupsPerBatch <= 0 {
		maxGroupsPerBatch = DefaultMaxGroupsPerBatch
	}
	if maxCharsPerBatch <= 0 {
		maxCharsPerBatch = DefaultMaxCharsPerBatch
	}

	var (
		batches  [][]SheetStructureGroup
		curBatch []SheetStructureGroup
		curChars int
	)
	for _, g := range groups {
		renderedLen := len(renderCompactSheetBlock(&g, opts))
		if len(curBatch) > 0 && (len(curBatch) >= maxGroupsPerBatch || curChars+renderedLen > maxCharsPerBatch) {
			batches = append(batches, curBatch)
			curBatch = nil
			curChars = 0
		}
		curBatch = append(curBatch, g)
		curChars += renderedLen
	}
	if len(curBatch) > 0 {
		batches = append(batches, curBatch)
	}
	return batches
}

// RenderGroupedSketchForPrompt renders a compact workbook overview plus XML-isolated
// <sheet> blocks for a batch of structural group representatives.
func RenderGroupedSketchForPrompt(
	batch []SheetStructureGroup,
	allSheetNames []string,
	opts PromptRenderOptions,
) string {
	var b strings.Builder
	if len(allSheetNames) > 0 {
		fmt.Fprintf(&b, "<workbook_sheets total=\"%d\">", len(allSheetNames))
		for i, name := range allSheetNames {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(escapeXMLText(name))
		}
		b.WriteString("</workbook_sheets>\n")
	}
	for i := range batch {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(renderCompactSheetBlock(&batch[i], opts))
	}
	return b.String()
}

func renderCompactSheetBlock(g *SheetStructureGroup, opts PromptRenderOptions) string {
	if g == nil {
		return ""
	}
	s := &g.Representative
	maxRows := opts.MaxRowsPerSheet
	if maxRows <= 0 {
		maxRows = DefaultPromptMaxRowsPerSheet
	}
	maxCols := opts.MaxColsPerSheet
	if maxCols <= 0 {
		maxCols = DefaultPromptMaxColsPerSheet
	}
	// If this group has a repeating block, guarantee at least 2 full blocks fit in maxCols
	// so the Labeling Model sees both block 1 and block 2 unambiguously.
	if g.RepeatStartCol >= 0 && g.RepeatBlockWidth > 0 {
		needed := g.RepeatStartCol + g.RepeatBlockWidth*2
		if needed > maxCols && needed <= DefaultMaxSampleCols {
			maxCols = needed
		}
	}
	// Guarantee at least 5 data rows below the detected header row when present.
	if g.HeaderRowIndex >= 0 && g.HeaderRowIndex+6 > maxRows {
		maxRows = g.HeaderRowIndex + 6
		if maxRows > DefaultMaxSampleRows {
			maxRows = DefaultMaxSampleRows
		}
	}
	maxCellRunes := opts.MaxCellRunes
	if maxCellRunes <= 0 {
		maxCellRunes = DefaultPromptMaxCellRunes
	}
	maxMerges := opts.MaxMergesPerSheet
	if maxMerges <= 0 {
		maxMerges = DefaultPromptMaxMergesPerSheet
	}
	maxSheetChars := opts.MaxSheetChars
	if maxSheetChars <= 0 {
		maxSheetChars = DefaultPromptMaxSheetChars
	}

	var b strings.Builder
	if len(g.Members) > 1 {
		fmt.Fprintf(&b, "<sheet name=\"%s\" total_rows=\"%d\" total_cols=\"%d\" group_members=\"%d\">\n",
			escapeXMLAttr(s.Name), s.TotalRows, s.TotalCols, len(g.Members))
	} else {
		fmt.Fprintf(&b, "<sheet name=\"%s\" total_rows=\"%d\" total_cols=\"%d\">\n",
			escapeXMLAttr(s.Name), s.TotalRows, s.TotalCols)
	}

	// Render merges within the compact row/col window.
	if len(s.Merges) > 0 {
		var mergeParts []string
		for _, m := range s.Merges {
			if len(mergeParts) >= maxMerges {
				break
			}
			sc, sr, err1 := ParseCellRef(m.StartCell)
			if err1 != nil || sr > maxRows || sc > maxCols {
				continue
			}
			val := trimRunes(normalizeSingleLine(m.Value), maxCellRunes)
			mergeParts = append(mergeParts, fmt.Sprintf("%s:%s=\"%s\"",
				escapeXMLText(m.StartCell),
				escapeXMLText(m.EndCell),
				escapeXMLText(val)))
		}
		if len(mergeParts) > 0 {
			b.WriteString("merges: ")
			b.WriteString(strings.Join(mergeParts, ", "))
			b.WriteByte('\n')
		}
	}

	droppedSet := make(map[int]struct{}, len(s.DroppedCols))
	for _, c := range s.DroppedCols {
		droppedSet[c] = struct{}{}
	}

	rowLimit := len(s.Rows)
	if rowLimit > maxRows {
		rowLimit = maxRows
	}
	for r := 0; r < rowLimit; r++ {
		row := s.Rows[r]
		colLimit := len(row)
		if colLimit > maxCols {
			colLimit = maxCols
		}
		var parts []string
		for c := 0; c < colLimit; c++ {
			if _, isDropped := droppedSet[c]; isDropped {
				continue
			}
			trimmed := trimRunes(normalizeSingleLine(row[c]), maxCellRunes)
			if trimmed == "" {
				continue
			}
			parts = append(parts, fmt.Sprintf("%s=\"%s\"", IndexToColLetter(c+1), escapeXMLText(trimmed)))
		}
		if len(parts) == 0 {
			continue
		}
		line := fmt.Sprintf("row %d: %s\n", r+1, strings.Join(parts, " | "))
		if b.Len()+len(line)+len("</sheet>") > maxSheetChars {
			break
		}
		b.WriteString(line)
	}
	b.WriteString("</sheet>")
	return b.String()
}

// MergeBatchPlans combines ExtractionPlans produced across multiple LLM batches into
// a single ExtractionPlan, preserving the first non-empty SystemCode, VersionLabel,
// Catalog, and deduplicating Sheets by sheet name.
func MergeBatchPlans(plans []*ExtractionPlan) *ExtractionPlan {
	merged := &ExtractionPlan{}
	seenSheets := make(map[string]struct{})
	for _, p := range plans {
		if p == nil {
			continue
		}
		if merged.SystemCode == "" && strings.TrimSpace(p.SystemCode) != "" {
			merged.SystemCode = strings.TrimSpace(p.SystemCode)
		}
		if merged.VersionLabel == "" && strings.TrimSpace(p.VersionLabel) != "" {
			merged.VersionLabel = strings.TrimSpace(p.VersionLabel)
		}
		if merged.Catalog == nil && catalogHasColumns(p.Catalog) {
			catCopy := *p.Catalog
			merged.Catalog = &catCopy
		}
		for _, sp := range p.Sheets {
			name := strings.TrimSpace(sp.Sheet)
			if name == "" {
				continue
			}
			if _, dup := seenSheets[name]; dup {
				continue
			}
			seenSheets[name] = struct{}{}
			merged.Sheets = append(merged.Sheets, cloneSheetPlan(sp))
		}
	}
	return merged
}

func catalogHasColumns(cat *CatalogPlan) bool {
	if cat == nil || strings.TrimSpace(cat.Sheet) == "" {
		return false
	}
	return strings.TrimSpace(cat.Columns.TableName) != "" ||
		strings.TrimSpace(cat.Columns.TableCode) != "" ||
		strings.TrimSpace(cat.Columns.LoadType) != "" ||
		strings.TrimSpace(cat.Columns.Frequency) != "" ||
		strings.TrimSpace(cat.Columns.CollectionScope) != "" ||
		strings.TrimSpace(cat.Columns.SheetName) != ""
}

// ExpandGroupedPlan deterministically expands representative SheetPlans returned by the
// Labeling Model across all sibling sheets in each SheetStructureGroup, reconciling each
// sibling's sheet bounds so minor trailing-column or empty-sheet differences never abort
// validation.
func ExpandGroupedPlan(plan *ExtractionPlan, groups []SheetStructureGroup, sketch *WorkbookSketch) *ExtractionPlan {
	if plan == nil {
		return nil
	}
	expanded := &ExtractionPlan{
		SystemCode:   plan.SystemCode,
		VersionLabel: plan.VersionLabel,
	}
	if plan.Catalog != nil {
		catCopy := *plan.Catalog
		expanded.Catalog = &catCopy
	}

	planBySheet := make(map[string]SheetPlan, len(plan.Sheets))
	for _, sp := range plan.Sheets {
		if sp.Sheet != "" {
			planBySheet[sp.Sheet] = sp
		}
	}

	sketchBySheet := make(map[string]*SheetSketch)
	if sketch != nil {
		for i := range sketch.Sheets {
			sketchBySheet[sketch.Sheets[i].Name] = &sketch.Sheets[i]
		}
	}

	// Build member -> representative plan mapping.
	groupPlanByMember := make(map[string]SheetPlan)
	repNameByMember := make(map[string]string)
	for _, g := range groups {
		repPlan, hasRep := planBySheet[g.Representative.Name]
		if !hasRep {
			// Fallback: if LLM named another member of the group instead of Representative.
			for _, m := range g.Members {
				if mp, ok := planBySheet[m]; ok {
					repPlan = mp
					hasRep = true
					break
				}
			}
		}
		if !hasRep {
			continue
		}
		for _, m := range g.Members {
			groupPlanByMember[m] = repPlan
			repNameByMember[m] = repPlan.Sheet
		}
	}

	added := make(map[string]struct{}, len(sketchBySheet))
	emitSheet := func(sheetName string, explicit bool, sp SheetPlan, repName string) {
		if _, dup := added[sheetName]; dup {
			return
		}
		added[sheetName] = struct{}{}
		cloned := cloneSheetPlan(sp)
		cloned.Sheet = sheetName
		if !explicit && sheetName != repName {
			// Clear hardcoded representative table name/code so sibling resolves from
			// its own sheet_name / catalog / cell reference.
			if cloned.Table.NameFrom == "" || cloned.Table.NameFrom == TableNameFromSheetName || cloned.Table.NameFrom == TableNameFromCatalog {
				cloned.Table.Name = ""
				if cloned.Table.Code != "" {
					cloned.Table.Code = ""
				}
			}
			// Reconcile cloned sibling bounds (e.g. shorter trailing optional cols or empty sheet)
			// while keeping explicit LLM-returned sheets strict for ValidatePlan.
			if ms, ok := sketchBySheet[sheetName]; ok {
				reconcileSheetPlanToBounds(&cloned, ms)
			}
		}
		expanded.Sheets = append(expanded.Sheets, cloned)
	}

	// Preserve original workbook sheet ordering when sketch is available.
	if sketch != nil {
		for _, s := range sketch.Sheets {
			if sp, ok := planBySheet[s.Name]; ok {
				emitSheet(s.Name, true, sp, sp.Sheet)
				continue
			}
			if repPlan, ok := groupPlanByMember[s.Name]; ok {
				emitSheet(s.Name, false, repPlan, repNameByMember[s.Name])
			}
		}
	}

	// Include any explicit sheets not covered above (e.g. if sketch was nil).
	for _, sp := range plan.Sheets {
		emitSheet(sp.Sheet, true, sp, sp.Sheet)
	}

	return expanded
}

func cloneSheetPlan(sp SheetPlan) SheetPlan {
	out := sp
	if sp.Segments != nil {
		segCopy := *sp.Segments
		if sp.Segments.BlockColumns != nil {
			segCopy.BlockColumns = make(map[string]int, len(sp.Segments.BlockColumns))
			for k, v := range sp.Segments.BlockColumns {
				segCopy.BlockColumns[k] = v
			}
		}
		if sp.Segments.MappingColumns != nil {
			segCopy.MappingColumns = make(map[string]string, len(sp.Segments.MappingColumns))
			for k, v := range sp.Segments.MappingColumns {
				segCopy.MappingColumns[k] = v
			}
		}
		out.Segments = &segCopy
	}
	return out
}

// reconcileSheetPlanToBounds trims optional out-of-bounds references on a cloned sibling
// sheet (for example when Excel omits trailing empty columns on a narrower sibling), or
// safely downgrades an empty sibling sheet to LayoutIgnore.
func reconcileSheetPlanToBounds(sp *SheetPlan, sketch *SheetSketch) {
	if sp == nil || sketch == nil || sp.Layout == LayoutIgnore {
		return
	}
	if sketch.TotalRows <= 0 || sketch.TotalCols <= 0 {
		sp.Layout = LayoutIgnore
		sp.Segments = nil
		return
	}
	if sp.Items.HeaderRow > sketch.TotalRows || sp.Items.FirstRow > sketch.TotalRows {
		sp.Layout = LayoutIgnore
		sp.Segments = nil
		return
	}
	if sp.Items.EndRow > sketch.TotalRows {
		sp.Items.EndRow = sketch.TotalRows
	}

	// Clear optional table cell refs that fall outside sibling dimensions.
	clearIfOutOfBoundsCell := func(ref *string) {
		if strings.TrimSpace(*ref) == "" {
			return
		}
		c, r, err := ParseCellRef(*ref)
		if err != nil || c > sketch.TotalCols || r > sketch.TotalRows {
			*ref = ""
		}
	}
	clearIfOutOfBoundsCell(&sp.Table.ScopeCell)
	clearIfOutOfBoundsCell(&sp.Table.NotesCell)
	clearIfOutOfBoundsCell(&sp.Table.CodeCell)
	if sp.Table.NameFrom == TableNameFromCell && strings.TrimSpace(sp.Table.NameCell) != "" {
		if c, r, err := ParseCellRef(sp.Table.NameCell); err != nil || c > sketch.TotalCols || r > sketch.TotalRows {
			sp.Table.NameFrom = TableNameFromSheetName
			sp.Table.NameCell = ""
		}
	}

	// Clear optional item column refs past sibling width.
	clearIfOutOfBoundsCol := func(col *string) {
		if strings.TrimSpace(*col) == "" {
			return
		}
		if idx, err := ColLetterToIndex(*col); err != nil || idx > sketch.TotalCols {
			*col = ""
		}
	}
	clearIfOutOfBoundsCol(&sp.Items.Columns.NameEN)
	clearIfOutOfBoundsCol(&sp.Items.Columns.Format)
	clearIfOutOfBoundsCol(&sp.Items.Columns.Definition)
	clearIfOutOfBoundsCol(&sp.Items.Columns.FillingRule)
	clearIfOutOfBoundsCol(&sp.Items.Columns.CodeValues)
	clearIfOutOfBoundsCol(&sp.Items.Columns.Formula)
	clearIfOutOfBoundsCol(&sp.Items.Columns.TableName)
	clearIfOutOfBoundsCol(&sp.Items.Columns.TableCode)
	clearIfOutOfBoundsCol(&sp.Items.Columns.CollectionScope)
	clearIfOutOfBoundsCol(&sp.Items.Columns.CorrespondenceCode)
	clearIfOutOfBoundsCol(&sp.Items.Columns.CorrespondenceSystem)
	clearIfOutOfBoundsCol(&sp.Items.Columns.CorrespondenceDiff)
	clearIfOutOfBoundsCol(&sp.Items.Columns.Code)
	clearIfOutOfBoundsCol(&sp.Items.Columns.Name)
	if strings.TrimSpace(sp.Items.Columns.Code) == "" && strings.TrimSpace(sp.Items.Columns.Name) == "" {
		sp.Layout = LayoutIgnore
		sp.Segments = nil
		return
	}

	if sp.Segments == nil {
		return
	}
	switch sp.Layout {
	case LayoutColumnBlockSegments:
		startIdx, err := ColLetterToIndex(sp.Segments.StartCol)
		if err != nil || startIdx > sketch.TotalCols || sp.Segments.NameRow > sketch.TotalRows {
			// Sibling has standard columns only (no populated bank segments yet): downgrade safely.
			sp.Layout = LayoutStandardOnly
			sp.Segments = nil
			return
		}
		if sp.Segments.ScopeRow > sketch.TotalRows {
			sp.Segments.ScopeRow = 0
		}
		if sp.Segments.FilterRow > sketch.TotalRows {
			sp.Segments.FilterRow = 0
		}
		if sp.Segments.BusinessRulesRow > sketch.TotalRows {
			sp.Segments.BusinessRulesRow = 0
		}
		if sp.Segments.RemarksRow > sketch.TotalRows {
			sp.Segments.RemarksRow = 0
		}
		for k, off := range sp.Segments.BlockColumns {
			if startIdx+off > sketch.TotalCols {
				delete(sp.Segments.BlockColumns, k)
			}
		}
		if len(sp.Segments.BlockColumns) == 0 {
			sp.Layout = LayoutStandardOnly
			sp.Segments = nil
		}
	case LayoutRowGroupSegments, LayoutSingleSegment:
		for k, col := range sp.Segments.MappingColumns {
			if strings.TrimSpace(col) == "" {
				continue
			}
			if idx, err := ColLetterToIndex(col); err != nil || idx > sketch.TotalCols {
				delete(sp.Segments.MappingColumns, k)
			}
		}
		if sp.Segments.SectionCol != "" {
			if idx, err := ColLetterToIndex(sp.Segments.SectionCol); err != nil || idx > sketch.TotalCols {
				sp.Segments.SectionCol = ""
			}
		}
	case LayoutIndicatorReport:
		clearIfOutOfBoundsCol(&sp.Segments.SourceSystemCol)
		clearIfOutOfBoundsCol(&sp.Segments.MeasureCol)
		clearIfOutOfBoundsCol(&sp.Segments.DimensionFilterCol)
		clearIfOutOfBoundsCol(&sp.Segments.BusinessRuleCol)
		clearIfOutOfBoundsCol(&sp.Segments.FormulaCol)
		clearIfOutOfBoundsCol(&sp.Segments.RemarksCol)
		clearIfOutOfBoundsCol(&sp.Segments.SatisfactionCol)
		for k, col := range sp.Segments.MappingColumns {
			if strings.TrimSpace(col) == "" {
				continue
			}
			if idx, err := ColLetterToIndex(col); err != nil || idx > sketch.TotalCols {
				delete(sp.Segments.MappingColumns, k)
			}
		}
	}
}
