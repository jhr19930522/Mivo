package basisimport

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

const defaultRowGroupSectionPattern = `^第[0-9一二三四五六七八九十百零]+部分`

// ExecuteOptions controls optional text filtering and column dropping during
// deterministic extraction (ADR-0009 Line 1 / defense-in-depth).
type ExecuteOptions struct {
	// FilterText rewrites every extracted string (e.g. Denylist.Filter).
	FilterText func(string) string
	// DropHeaderFn returns true for column headers that must be discarded entirely
	// (e.g. person-name or contact columns).
	DropHeaderFn func(string) bool
}

// ImportResult is the deterministic output of ExecutePlan.
type ImportResult struct {
	SystemCode       string            `json:"system_code,omitempty"`
	VersionLabel     string            `json:"version_label,omitempty"`
	Tables           []ExtractedTable  `json:"tables"`
	UnmatchedColumns []UnmatchedColumn `json:"unmatched_columns,omitempty"`
	Warnings         []string          `json:"warnings,omitempty"`
	Summary          ImportSummary     `json:"summary"`
}

// ImportSummary reports aggregate counts for preview and review.
type ImportSummary struct {
	TableCount          int `json:"table_count"`
	ItemCount           int `json:"item_count"`
	SegmentCount        int `json:"segment_count"`
	MappingCount        int `json:"mapping_count"`
	CorrespondenceCount int `json:"correspondence_count"`
	UnmatchedColCount   int `json:"unmatched_col_count"`
}

// UnmatchedColumn identifies a non-empty, non-dropped column in an active sheet
// that was not mapped by the ExtractionPlan.
type UnmatchedColumn struct {
	Sheet     string `json:"sheet"`
	ColLetter string `json:"col_letter"`
	Header    string `json:"header"`
}

// ExtractedTable represents one extracted Reporting Table with its items,
// optional Bank Basis segments/mappings, and cross-system correspondences.
type ExtractedTable struct {
	Code            string                    `json:"code,omitempty"`
	Name            string                    `json:"name"`
	CollectionScope string                    `json:"collection_scope,omitempty"`
	RegulatorNotes  string                    `json:"regulator_notes,omitempty"`
	Frequency       string                    `json:"frequency,omitempty"`
	LoadType        string                    `json:"load_type,omitempty"`
	SourceSheet     string                    `json:"source_sheet"`
	SourceRow       int                       `json:"source_row"`
	Items           []ExtractedItem           `json:"items"`
	Segments        []ExtractedSegment        `json:"segments,omitempty"`
	Mappings        []ExtractedMapping        `json:"mappings,omitempty"`
	Correspondences []ExtractedCorrespondence `json:"correspondences,omitempty"`
}

// ExtractedItem represents one extracted Reporting Item anchored to its source sheet and row.
type ExtractedItem struct {
	Seq         int    `json:"seq"`
	Code        string `json:"code,omitempty"`
	Name        string `json:"name"`
	NameEN      string `json:"name_en,omitempty"`
	DataFormat  string `json:"data_format,omitempty"`
	Definition  string `json:"definition,omitempty"`
	FillingRule string `json:"filling_rule,omitempty"`
	CodeValues  string `json:"code_values,omitempty"`
	IsFormula   bool   `json:"is_formula,omitempty"`
	Formula     string `json:"formula,omitempty"`
	SourceSheet string `json:"source_sheet"`
	SourceRow   int    `json:"source_row"`
}

// ExtractedSegment represents one Basis Segment of a Bank Basis.
type ExtractedSegment struct {
	Seq             int    `json:"seq"`
	Name            string `json:"name"`
	SourceSystems   string `json:"source_systems,omitempty"`
	SourceScreens   string `json:"source_screens,omitempty"`
	CollectionScope string `json:"collection_scope,omitempty"`
	Filters         string `json:"filters,omitempty"`
	BusinessRules   string `json:"business_rules,omitempty"`
	Remarks         string `json:"remarks,omitempty"`
	TechMainTable   string `json:"tech_main_table,omitempty"`
	TechJoins       string `json:"tech_joins,omitempty"`
	TechConditions  string `json:"tech_conditions,omitempty"`
}

// ExtractedSourceField represents a structured reference to a bank source table/field.
type ExtractedSourceField struct {
	Table string `json:"table,omitempty"`
	Field string `json:"field"`
	Label string `json:"label,omitempty"`
}

// ExtractedMapping represents one Item Mapping (segment × item cell) with business
// and technical facets.
type ExtractedMapping struct {
	SegmentSeq       int                    `json:"segment_seq"`
	ItemSeq          int                    `json:"item_seq"`
	ItemCode         string                 `json:"item_code,omitempty"`
	ItemName         string                 `json:"item_name,omitempty"`
	SourceSystem     string                 `json:"source_system,omitempty"`
	Screen           string                 `json:"screen,omitempty"`
	ScreenField      string                 `json:"screen_field,omitempty"`
	BusinessRule     string                 `json:"business_rule,omitempty"`
	Remarks          string                 `json:"remarks,omitempty"`
	MappingMethod    string                 `json:"mapping_method,omitempty"`
	Expression       string                 `json:"expression,omitempty"`
	SourceFields     []ExtractedSourceField `json:"source_fields,omitempty"`
	Measure          string                 `json:"measure,omitempty"`
	DimensionFilter  string                 `json:"dimension_filter,omitempty"`
	Satisfaction     string                 `json:"satisfaction,omitempty"`
	SatisfactionNote string                 `json:"satisfaction_note,omitempty"`
	OpenQuestion     string                 `json:"open_question,omitempty"`
}

// ExtractedCorrespondence represents a cross-system Item Correspondence extracted
// from regulator/bank spreadsheets.
type ExtractedCorrespondence struct {
	ItemSeq        int    `json:"item_seq"`
	ItemCode       string `json:"item_code,omitempty"`
	ItemName       string `json:"item_name,omitempty"`
	TargetSystem   string `json:"target_system,omitempty"`
	TargetItemCode string `json:"target_item_code"`
	Relation       string `json:"relation"` // "identical" | "differs"
	DiffNote       string `json:"diff_note,omitempty"`
}

type catalogEntry struct {
	TableName       string
	TableCode       string
	LoadType        string
	Frequency       string
	CollectionScope string
	SheetName       string
}

type gridMerge struct {
	id       int
	startCol int
	startRow int
	endCol   int
	endRow   int
	value    string
}

// sheetGrid stores both raw and merge-propagated cell values for one worksheet (1-based API).
type sheetGrid struct {
	name       string
	cells      [][]string // [row0][col0], merge top-left value propagated across merge spans
	rawCells   [][]string // [row0][col0], unpropagated original values
	mergeAt    map[uint64]*gridMerge
	maxRows    int
	maxCols    int
	droppedCol map[int]bool // 1-based column indices dropped for anonymity
	filterFn   func(string) string
}

func cellCoordKey(row1, col1 int) uint64 {
	return (uint64(uint32(row1)) << 32) | uint64(uint32(col1))
}

func loadSheetGrid(f *excelize.File, sheetName string, filterFn func(string) string) (*sheetGrid, error) {
	allRows, err := f.GetRows(sheetName)
	if err != nil {
		return nil, fmt.Errorf("read rows of sheet %q: %w", sheetName, err)
	}
	mergeCells, err := f.GetMergeCells(sheetName)
	if err != nil {
		return nil, fmt.Errorf("read merges of sheet %q: %w", sheetName, err)
	}

	maxRows := len(allRows)
	maxCols := 0
	for _, r := range allRows {
		if len(r) > maxCols {
			maxCols = len(r)
		}
	}

	merges := make([]gridMerge, 0, len(mergeCells))
	for i, mc := range mergeCells {
		sc, sr, err1 := ParseCellRef(mc.GetStartAxis())
		ec, er, err2 := ParseCellRef(mc.GetEndAxis())
		if err1 != nil || err2 != nil {
			continue
		}
		if er > maxRows {
			maxRows = er
		}
		if ec > maxCols {
			maxCols = ec
		}
		merges = append(merges, gridMerge{
			id:       i + 1,
			startCol: sc,
			startRow: sr,
			endCol:   ec,
			endRow:   er,
			value:    mc.GetCellValue(),
		})
	}

	raw := make([][]string, maxRows)
	cells := make([][]string, maxRows)
	for r := 0; r < maxRows; r++ {
		raw[r] = make([]string, maxCols)
		cells[r] = make([]string, maxCols)
		if r < len(allRows) {
			copy(raw[r], allRows[r])
			copy(cells[r], allRows[r])
		}
	}

	mergeAt := make(map[uint64]*gridMerge)
	for i := range merges {
		m := &merges[i]
		val := m.value
		if val == "" && m.startRow >= 1 && m.startRow <= maxRows && m.startCol >= 1 && m.startCol <= maxCols {
			val = raw[m.startRow-1][m.startCol-1]
		}
		if m.startRow >= 1 && m.startRow <= maxRows && m.startCol >= 1 && m.startCol <= maxCols && raw[m.startRow-1][m.startCol-1] == "" {
			raw[m.startRow-1][m.startCol-1] = val
		}
		for r := m.startRow; r <= m.endRow; r++ {
			for c := m.startCol; c <= m.endCol; c++ {
				if r >= 1 && r <= maxRows && c >= 1 && c <= maxCols {
					cells[r-1][c-1] = val
					mergeAt[cellCoordKey(r, c)] = m
				}
			}
		}
	}

	return &sheetGrid{
		name:       sheetName,
		cells:      cells,
		rawCells:   raw,
		mergeAt:    mergeAt,
		maxRows:    maxRows,
		maxCols:    maxCols,
		droppedCol: make(map[int]bool),
		filterFn:   filterFn,
	}, nil
}

func (g *sheetGrid) applyFilter(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if g.filterFn != nil {
		s = strings.TrimSpace(g.filterFn(s))
	}
	return s
}

func (g *sheetGrid) rawUnfiltered(row1, col1 int) string {
	if row1 < 1 || row1 > g.maxRows || col1 < 1 || col1 > g.maxCols {
		return ""
	}
	return strings.TrimSpace(g.cells[row1-1][col1-1])
}

func (g *sheetGrid) isHorizontalMerge(row1, col1 int) bool {
	if m, ok := g.mergeAt[cellCoordKey(row1, col1)]; ok {
		return m.endCol > m.startCol
	}
	return false
}

func (g *sheetGrid) detectDroppedCols(headerRow int, dropHeaderFn func(string) bool) {
	if dropHeaderFn == nil {
		return
	}
	for c := 1; c <= g.maxCols; c++ {
		if headerRow >= 1 && headerRow <= g.maxRows && !g.isHorizontalMerge(headerRow, c) {
			if h := g.rawUnfiltered(headerRow, c); h != "" && dropHeaderFn(h) {
				g.droppedCol[c] = true
				continue
			}
		}
		if headerRow > 1 && headerRow-1 <= g.maxRows && !g.isHorizontalMerge(headerRow-1, c) {
			if h := g.rawUnfiltered(headerRow-1, c); h != "" && dropHeaderFn(h) {
				g.droppedCol[c] = true
			}
		}
	}
}

func (g *sheetGrid) get(row1, col1 int) string {
	if row1 < 1 || row1 > g.maxRows || col1 < 1 || col1 > g.maxCols {
		return ""
	}
	if g.droppedCol[col1] {
		return ""
	}
	return g.applyFilter(g.cells[row1-1][col1-1])
}

func (g *sheetGrid) getColLetter(row1 int, colLetter string) string {
	if strings.TrimSpace(colLetter) == "" {
		return ""
	}
	c, err := ColLetterToIndex(colLetter)
	if err != nil {
		return ""
	}
	return g.get(row1, c)
}

func (g *sheetGrid) getRef(cellRef string) string {
	if strings.TrimSpace(cellRef) == "" {
		return ""
	}
	c, r, err := ParseCellRef(cellRef)
	if err != nil {
		return ""
	}
	return g.get(r, c)
}

// distinctRowValues collects non-empty filtered values on row1 starting at startCol1,
// emitting each horizontal merge span only once.
func (g *sheetGrid) distinctRowValues(row1, startCol1 int) []string {
	if row1 < 1 || row1 > g.maxRows {
		return nil
	}
	seenMerges := make(map[int]struct{})
	var out []string
	for c := startCol1; c <= g.maxCols; c++ {
		if g.droppedCol[c] {
			continue
		}
		if m, ok := g.mergeAt[cellCoordKey(row1, c)]; ok {
			if _, seen := seenMerges[m.id]; seen {
				continue
			}
			seenMerges[m.id] = struct{}{}
		}
		val := g.get(row1, c)
		if val != "" {
			out = append(out, val)
		}
	}
	return out
}

// ExecutePlan executes a validated ExtractionPlan deterministically against f and
// produces a structured ImportResult.
func ExecutePlan(f *excelize.File, plan *ExtractionPlan, opts ExecuteOptions) (*ImportResult, error) {
	if f == nil {
		return nil, fmt.Errorf("execute plan: nil excelize file")
	}
	if err := ValidatePlan(plan, nil); err != nil {
		return nil, fmt.Errorf("invalid extraction plan: %w", err)
	}

	sheetExists := make(map[string]struct{})
	for _, s := range f.GetSheetList() {
		sheetExists[s] = struct{}{}
	}

	result := &ImportResult{
		SystemCode:   plan.SystemCode,
		VersionLabel: plan.VersionLabel,
		Tables:       make([]ExtractedTable, 0),
	}

	// Load optional catalog metadata first.
	catalogByKey := make(map[string]catalogEntry)
	if plan.Catalog != nil {
		if _, ok := sheetExists[plan.Catalog.Sheet]; !ok {
			return nil, fmt.Errorf("catalog sheet %q not found in workbook", plan.Catalog.Sheet)
		}
		catGrid, err := loadSheetGrid(f, plan.Catalog.Sheet, opts.FilterText)
		if err != nil {
			return nil, err
		}
		catGrid.detectDroppedCols(plan.Catalog.HeaderRow, opts.DropHeaderFn)
		extractCatalog(catGrid, plan.Catalog, catalogByKey)
	}

	for i := range plan.Sheets {
		sp := &plan.Sheets[i]
		if sp.Layout == LayoutIgnore {
			continue
		}
		if _, ok := sheetExists[sp.Sheet]; !ok {
			return nil, fmt.Errorf("sheet %q not found in workbook", sp.Sheet)
		}

		grid, err := loadSheetGrid(f, sp.Sheet, opts.FilterText)
		if err != nil {
			return nil, err
		}
		grid.detectDroppedCols(sp.Items.HeaderRow, opts.DropHeaderFn)

		usedCols := make(map[int]bool)
		markItemPlanUsedCols(&sp.Items, usedCols)

		var (
			tables   []ExtractedTable
			warnings []string
		)
		switch sp.Layout {
		case LayoutStandardOnly:
			tables, warnings = executeStandardOnly(grid, sp, catalogByKey)
		case LayoutColumnBlockSegments:
			tables, warnings = executeColumnBlockSegments(grid, sp, catalogByKey, usedCols)
		case LayoutRowGroupSegments:
			tables, warnings = executeRowGroupSegments(grid, sp, catalogByKey, usedCols)
		case LayoutSingleSegment:
			tables, warnings = executeSingleSegment(grid, sp, catalogByKey, usedCols)
		case LayoutIndicatorReport:
			tables, warnings = executeIndicatorReport(grid, sp, catalogByKey, usedCols)
		default:
			return nil, fmt.Errorf("sheet %q: unsupported layout %q", sp.Sheet, sp.Layout)
		}

		result.Tables = append(result.Tables, tables...)
		result.Warnings = append(result.Warnings, warnings...)
		result.UnmatchedColumns = append(result.UnmatchedColumns, collectUnmatchedColumns(grid, sp.Items.HeaderRow, usedCols)...)
	}

	result.Summary = computeImportSummary(result)
	return result, nil
}

func extractCatalog(grid *sheetGrid, cat *CatalogPlan, out map[string]catalogEntry) {
	endRow := grid.maxRows
	if cat.EndRow > 0 && cat.EndRow < endRow {
		endRow = cat.EndRow
	}
	for r := cat.FirstRow; r <= endRow; r++ {
		if r == cat.HeaderRow {
			continue
		}
		entry := catalogEntry{
			TableName:       grid.getColLetter(r, cat.Columns.TableName),
			TableCode:       grid.getColLetter(r, cat.Columns.TableCode),
			LoadType:        grid.getColLetter(r, cat.Columns.LoadType),
			Frequency:       grid.getColLetter(r, cat.Columns.Frequency),
			CollectionScope: grid.getColLetter(r, cat.Columns.CollectionScope),
			SheetName:       grid.getColLetter(r, cat.Columns.SheetName),
		}
		if entry.TableName == "" && entry.TableCode == "" && entry.SheetName == "" {
			continue
		}
		if entry.TableName != "" {
			out[normalizeMatchKey(entry.TableName)] = entry
		}
		if entry.TableCode != "" {
			out[normalizeMatchKey(entry.TableCode)] = entry
		}
		if entry.SheetName != "" {
			out[normalizeMatchKey(entry.SheetName)] = entry
		}
	}
}

func resolveCatalogEntry(catalog map[string]catalogEntry, candidates ...string) (catalogEntry, bool) {
	for _, c := range candidates {
		if key := normalizeMatchKey(c); key != "" {
			if e, ok := catalog[key]; ok {
				return e, true
			}
		}
	}
	return catalogEntry{}, false
}

func resolveTableMetadata(grid *sheetGrid, sp *SheetPlan, catalog map[string]catalogEntry) ExtractedTable {
	tp := sp.Table
	cat, hasCat := resolveCatalogEntry(catalog, sp.Sheet, tp.Name, tp.Code)

	name := ""
	switch tp.NameFrom {
	case TableNameFromCell:
		name = grid.getRef(tp.NameCell)
	case TableNameFromCatalog:
		if hasCat {
			name = cat.TableName
		}
	default:
		name = grid.applyFilter(tp.Name)
	}
	if name == "" && tp.Name != "" {
		name = grid.applyFilter(tp.Name)
	}
	if name == "" && hasCat && cat.TableName != "" {
		name = cat.TableName
	}
	if name == "" {
		name = grid.applyFilter(sp.Sheet)
	}

	code := grid.getRef(tp.CodeCell)
	if code == "" {
		code = grid.applyFilter(tp.Code)
	}
	if code == "" && hasCat {
		code = cat.TableCode
	}

	scope := grid.getRef(tp.ScopeCell)
	if scope == "" && hasCat {
		scope = cat.CollectionScope
	}

	notes := grid.getRef(tp.NotesCell)

	freq := grid.applyFilter(tp.Frequency)
	if freq == "" && hasCat {
		freq = cat.Frequency
	}
	loadType := grid.applyFilter(tp.LoadType)
	if loadType == "" && hasCat {
		loadType = cat.LoadType
	}

	sourceRow := sp.Items.FirstRow
	if tp.NameCell != "" {
		if _, r, err := ParseCellRef(tp.NameCell); err == nil {
			sourceRow = r
		}
	}

	return ExtractedTable{
		Code:            code,
		Name:            name,
		CollectionScope: scope,
		RegulatorNotes:  notes,
		Frequency:       freq,
		LoadType:        loadType,
		SourceSheet:     sp.Sheet,
		SourceRow:       sourceRow,
		Items:           make([]ExtractedItem, 0),
	}
}

func markColLetterUsed(col string, used map[int]bool) {
	if strings.TrimSpace(col) == "" {
		return
	}
	if idx, err := ColLetterToIndex(col); err == nil {
		used[idx] = true
	}
}

func markItemPlanUsedCols(ip *ItemPlan, used map[int]bool) {
	cols := ip.Columns
	for _, c := range []string{
		cols.Code, cols.Name, cols.NameEN, cols.Format,
		cols.Definition, cols.FillingRule, cols.CodeValues, cols.Formula,
		cols.TableName, cols.TableCode, cols.CollectionScope,
		cols.CorrespondenceCode, cols.CorrespondenceSystem, cols.CorrespondenceDiff,
	} {
		markColLetterUsed(c, used)
	}
}

func extractItemFromRow(grid *sheetGrid, ip *ItemPlan, row1 int, seq int) (ExtractedItem, *ExtractedCorrespondence, bool) {
	cols := ip.Columns
	// Skip full-width horizontal merged banner / footnote rows (e.g. "监管枚举值范围：..."
	// spanning A..G) where merge propagation would copy the same long note across code,
	// name, and format columns.
	if isMergedBannerItemRow(grid, row1, cols.Code, cols.Name) {
		return ExtractedItem{}, nil, false
	}

	code := grid.getColLetter(row1, cols.Code)
	name := grid.getColLetter(row1, cols.Name)
	if code == "" && name == "" {
		return ExtractedItem{}, nil, false
	}
	// Skip rows that literally repeat the sheet's column header row.
	if row1 != ip.HeaderRow && ip.HeaderRow >= 1 {
		hdrCode := grid.getColLetter(ip.HeaderRow, cols.Code)
		hdrName := grid.getColLetter(ip.HeaderRow, cols.Name)
		if (cols.Code == "" || (hdrCode != "" && code == hdrCode)) &&
			(cols.Name == "" || (hdrName != "" && name == hdrName)) {
			return ExtractedItem{}, nil, false
		}
	}

	formula := grid.getColLetter(row1, cols.Formula)
	item := ExtractedItem{
		Seq:         seq,
		Code:        code,
		Name:        name,
		NameEN:      grid.getColLetter(row1, cols.NameEN),
		DataFormat:  grid.getColLetter(row1, cols.Format),
		Definition:  grid.getColLetter(row1, cols.Definition),
		FillingRule: grid.getColLetter(row1, cols.FillingRule),
		CodeValues:  grid.getColLetter(row1, cols.CodeValues),
		IsFormula:   formula != "",
		Formula:     formula,
		SourceSheet: grid.name,
		SourceRow:   row1,
	}

	var corr *ExtractedCorrespondence
	if cols.CorrespondenceCode != "" {
		targetCode := grid.getColLetter(row1, cols.CorrespondenceCode)
		if targetCode != "" {
			diffNote := grid.getColLetter(row1, cols.CorrespondenceDiff)
			corr = &ExtractedCorrespondence{
				ItemSeq:        seq,
				ItemCode:       code,
				ItemName:       name,
				TargetSystem:   grid.getColLetter(row1, cols.CorrespondenceSystem),
				TargetItemCode: targetCode,
				Relation:       inferCorrespondenceRelation(diffNote),
				DiffNote:       diffNote,
			}
		}
	}
	return item, corr, true
}

// isMergedBannerItemRow reports whether row1 is a horizontal merged banner / footnote row
// spanning across item identifier columns rather than an actual ReportingItem row.
func isMergedBannerItemRow(grid *sheetGrid, row1 int, codeColLetter, nameColLetter string) bool {
	if grid == nil {
		return false
	}
	codeIdx, codeErr := ColLetterToIndex(codeColLetter)
	nameIdx, nameErr := ColLetterToIndex(nameColLetter)

	var codeMerge, nameMerge *gridMerge
	if codeErr == nil && codeIdx > 0 {
		codeMerge = grid.mergeAt[cellCoordKey(row1, codeIdx)]
	}
	if nameErr == nil && nameIdx > 0 {
		nameMerge = grid.mergeAt[cellCoordKey(row1, nameIdx)]
	}
	// When code and name are distinct columns yet belong to the exact same horizontal
	// merge span, the row is a merged note/section banner, never a ReportingItem.
	if codeMerge != nil && nameMerge != nil && codeIdx != nameIdx && codeMerge == nameMerge && codeMerge.endCol > codeMerge.startCol {
		return true
	}
	// A single identifier cell merged across >= 3 columns is also a wide section/footer banner.
	for _, m := range []*gridMerge{codeMerge, nameMerge} {
		if m != nil && m.endCol-m.startCol+1 >= 3 {
			return true
		}
	}
	return false
}

func inferCorrespondenceRelation(diffNote string) string {
	norm := normalizeMatchKey(diffNote)
	if norm == "" {
		return "identical"
	}
	switch norm {
	case "一致", "完全一致", "相同", "无差异", "无", "同", "identical", "same", "none", "-":
		return "identical"
	default:
		return "differs"
	}
}

func resolveEndRow(grid *sheetGrid, ip *ItemPlan) int {
	endRow := grid.maxRows
	if ip.EndRow > 0 && ip.EndRow < endRow {
		endRow = ip.EndRow
	}
	return endRow
}

// executeStandardOnly handles standard-only regulatory metadata sheets (single-table or
// multi-table flat sheets such as EAST 5.0 data structure / One-Table field list).
func executeStandardOnly(grid *sheetGrid, sp *SheetPlan, catalog map[string]catalogEntry) ([]ExtractedTable, []string) {
	endRow := resolveEndRow(grid, &sp.Items)
	cols := sp.Items.Columns

	// Multi-table flat sheet mode when table_name or table_code column is provided.
	if strings.TrimSpace(cols.TableName) != "" || strings.TrimSpace(cols.TableCode) != "" {
		var (
			tables   []ExtractedTable
			tableIdx = make(map[string]int)
		)
		for r := sp.Items.FirstRow; r <= endRow; r++ {
			if r == sp.Items.HeaderRow {
				continue
			}
			tName := grid.getColLetter(r, cols.TableName)
			tCode := grid.getColLetter(r, cols.TableCode)
			tScope := grid.getColLetter(r, cols.CollectionScope)

			item, corr, ok := extractItemFromRow(grid, &sp.Items, r, 0)
			if !ok {
				continue
			}
			if tName == "" && tCode == "" {
				tName = grid.applyFilter(sp.Sheet)
			}
			key := normalizeMatchKey(tCode) + "|" + normalizeMatchKey(tName)
			idx, exists := tableIdx[key]
			if !exists {
				cat, hasCat := resolveCatalogEntry(catalog, tCode, tName)
				tbl := ExtractedTable{
					Code:            tCode,
					Name:            tName,
					CollectionScope: tScope,
					SourceSheet:     sp.Sheet,
					SourceRow:       r,
					Items:           make([]ExtractedItem, 0),
				}
				if hasCat {
					if tbl.Name == "" {
						tbl.Name = cat.TableName
					}
					if tbl.Code == "" {
						tbl.Code = cat.TableCode
					}
					if tbl.CollectionScope == "" {
						tbl.CollectionScope = cat.CollectionScope
					}
					tbl.Frequency = cat.Frequency
					tbl.LoadType = cat.LoadType
				}
				if tbl.Name == "" {
					tbl.Name = tbl.Code
				}
				idx = len(tables)
				tableIdx[key] = idx
				tables = append(tables, tbl)
			}

			item.Seq = len(tables[idx].Items) + 1
			tables[idx].Items = append(tables[idx].Items, item)
			if corr != nil {
				corr.ItemSeq = item.Seq
				tables[idx].Correspondences = append(tables[idx].Correspondences, *corr)
			}
		}
		return tables, nil
	}

	// Single-table standard_only sheet.
	table := resolveTableMetadata(grid, sp, catalog)
	for r := sp.Items.FirstRow; r <= endRow; r++ {
		if r == sp.Items.HeaderRow {
			continue
		}
		item, corr, ok := extractItemFromRow(grid, &sp.Items, r, len(table.Items)+1)
		if !ok {
			continue
		}
		table.Items = append(table.Items, item)
		if corr != nil {
			table.Correspondences = append(table.Correspondences, *corr)
		}
	}
	return []ExtractedTable{table}, nil
}

// executeColumnBlockSegments handles wide EAST / One-Table sheets with side-by-side
// fixed-width Basis Segment column blocks.
func executeColumnBlockSegments(
	grid *sheetGrid,
	sp *SheetPlan,
	catalog map[string]catalogEntry,
	usedCols map[int]bool,
) ([]ExtractedTable, []string) {
	table := resolveTableMetadata(grid, sp, catalog)
	endRow := resolveEndRow(grid, &sp.Items)
	var warnings []string

	// First pass: extract all Reporting Items with their source row numbers.
	type itemRow struct {
		item ExtractedItem
		row  int
	}
	var itemRows []itemRow
	for r := sp.Items.FirstRow; r <= endRow; r++ {
		if r == sp.Items.HeaderRow {
			continue
		}
		item, corr, ok := extractItemFromRow(grid, &sp.Items, r, len(table.Items)+1)
		if !ok {
			continue
		}
		table.Items = append(table.Items, item)
		itemRows = append(itemRows, itemRow{item: item, row: r})
		if corr != nil {
			table.Correspondences = append(table.Correspondences, *corr)
		}
	}

	segPlan := sp.Segments
	startCol, _ := ColLetterToIndex(segPlan.StartCol)
	blockWidth := segPlan.BlockWidth
	blockCount := 0

	for col := startCol; col <= grid.maxCols; col += blockWidth {
		if segPlan.MaxBlocks > 0 && blockCount >= segPlan.MaxBlocks {
			break
		}

		segName := firstNonEmptyInBlock(grid, segPlan.NameRow, col, blockWidth)
		segScope := firstNonEmptyInBlock(grid, segPlan.ScopeRow, col, blockWidth)
		segFilter := firstNonEmptyInBlock(grid, segPlan.FilterRow, col, blockWidth)
		segRules := firstNonEmptyInBlock(grid, segPlan.BusinessRulesRow, col, blockWidth)
		segRemarks := firstNonEmptyInBlock(grid, segPlan.RemarksRow, col, blockWidth)

		var (
			blockMappings []ExtractedMapping
			sysSeen       = make(map[string]struct{})
			sysList       []string
			scrSeen       = make(map[string]struct{})
			scrList       []string
		)
		segSeq := len(table.Segments) + 1

		for _, ir := range itemRows {
			m, warns, hasData := extractMappingFromOffsets(grid, ir.row, col, segPlan.BlockColumns, segSeq, ir.item)
			warnings = append(warnings, warns...)
			if !hasData {
				continue
			}
			blockMappings = append(blockMappings, m)
			if m.SourceSystem != "" {
				if _, ok := sysSeen[m.SourceSystem]; !ok {
					sysSeen[m.SourceSystem] = struct{}{}
					sysList = append(sysList, m.SourceSystem)
				}
			}
			if m.Screen != "" {
				if _, ok := scrSeen[m.Screen]; !ok {
					scrSeen[m.Screen] = struct{}{}
					scrList = append(scrList, m.Screen)
				}
			}
		}

		// Skip trailing completely empty blocks.
		if segName == "" && segScope == "" && segFilter == "" && segRules == "" && segRemarks == "" && len(blockMappings) == 0 {
			continue
		}

		for offset := 0; offset < blockWidth && col+offset <= grid.maxCols; offset++ {
			usedCols[col+offset] = true
		}

		if segName == "" {
			segName = fmt.Sprintf("口径段%d", segSeq)
		}
		table.Segments = append(table.Segments, ExtractedSegment{
			Seq:             segSeq,
			Name:            segName,
			SourceSystems:   strings.Join(sysList, "、"),
			SourceScreens:   strings.Join(scrList, "、"),
			CollectionScope: segScope,
			Filters:         segFilter,
			BusinessRules:   segRules,
			Remarks:         segRemarks,
		})
		table.Mappings = append(table.Mappings, blockMappings...)
		blockCount++
	}

	return []ExtractedTable{table}, warnings
}

func firstNonEmptyInBlock(grid *sheetGrid, row1, startCol, width int) string {
	if row1 <= 0 || row1 > grid.maxRows {
		return ""
	}
	for offset := 0; offset < width; offset++ {
		if v := grid.get(row1, startCol+offset); v != "" {
			return v
		}
	}
	return ""
}

// executeRowGroupSegments handles vertical Financial Base Data ("第N部分") sheets
// containing per-section technical main-table/join/condition blocks and item mappings.
func executeRowGroupSegments(
	grid *sheetGrid,
	sp *SheetPlan,
	catalog map[string]catalogEntry,
	usedCols map[int]bool,
) ([]ExtractedTable, []string) {
	table := resolveTableMetadata(grid, sp, catalog)
	endRow := resolveEndRow(grid, &sp.Items)
	segPlan := sp.Segments
	var warnings []string

	markColLetterUsed(segPlan.SectionCol, usedCols)
	for _, col := range segPlan.MappingColumns {
		markColLetterUsed(col, usedCols)
	}

	pattern := strings.TrimSpace(segPlan.SectionPattern)
	if pattern == "" {
		pattern = defaultRowGroupSectionPattern
	}
	sectionRe, err := regexp.Compile(pattern)
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("sheet %q: invalid section_pattern %q: %v", sp.Sheet, pattern, err))
		return []ExtractedTable{table}, warnings
	}

	sectionColIdx := 0
	if strings.TrimSpace(segPlan.SectionCol) != "" {
		sectionColIdx, _ = ColLetterToIndex(segPlan.SectionCol)
	}

	// Track deduplicated items across sections so section 1 and section 2 share the same
	// Reporting Item list (ADR-0011: one table, union of Basis Segments).
	itemIndexByKey := make(map[string]int)
	segSysSeen := make(map[int]map[string]struct{})
	segSysList := make(map[int][]string)
	segScrSeen := make(map[int]map[string]struct{})
	segScrList := make(map[int][]string)

	currentSegIdx := -1
	activeTechBlock := "" // "", "main_table", "joins", "conditions"

	headerCode := grid.getColLetter(sp.Items.HeaderRow, sp.Items.Columns.Code)
	headerName := grid.getColLetter(sp.Items.HeaderRow, sp.Items.Columns.Name)

	ensureSegment := func() int {
		if currentSegIdx >= 0 {
			return currentSegIdx
		}
		name := grid.applyFilter(segPlan.DefaultName)
		if name == "" {
			name = "默认口径段"
		}
		table.Segments = append(table.Segments, ExtractedSegment{
			Seq:  len(table.Segments) + 1,
			Name: name,
		})
		currentSegIdx = len(table.Segments) - 1
		return currentSegIdx
	}

	for r := 1; r <= endRow; r++ {
		// 1. Check section header row.
		if title, matched := matchSectionHeader(grid, r, sectionColIdx, sectionRe); matched {
			table.Segments = append(table.Segments, ExtractedSegment{
				Seq:  len(table.Segments) + 1,
				Name: title,
			})
			currentSegIdx = len(table.Segments) - 1
			activeTechBlock = ""
			continue
		}

		// 2. Check technical metadata marker row (main table / joins / conditions).
		if kind, val, matched := matchTechMarkerRow(grid, r, segPlan); matched {
			segIdx := ensureSegment()
			appendTechBlock(&table.Segments[segIdx], kind, val)
			activeTechBlock = kind
			continue
		}

		// 3. Check item header row (original or repeated per section).
		if r == sp.Items.HeaderRow || isRepeatedItemHeader(grid, r, &sp.Items, headerCode, headerName) {
			activeTechBlock = ""
			continue
		}

		// 4. Handle continuation lines for an active technical block (joins/conditions/main table).
		if activeTechBlock != "" && currentSegIdx >= 0 {
			if isTechContinuationRow(grid, r, sp) {
				vals := grid.distinctRowValues(r, 1)
				if len(vals) > 0 {
					appendTechBlock(&table.Segments[currentSegIdx], activeTechBlock, strings.Join(vals, " "))
				}
				continue
			}
			activeTechBlock = ""
		}

		// 5. Extract item + mapping row once at or past Items.FirstRow.
		if r < sp.Items.FirstRow {
			continue
		}
		item, corr, ok := extractItemFromRow(grid, &sp.Items, r, 0)
		if !ok {
			continue
		}
		segIdx := ensureSegment()
		segSeq := table.Segments[segIdx].Seq

		// Deduplicate Reporting Item across sections by code (fallback normalized name).
		itemKey := itemDedupKey(item.Code, item.Name)
		idx, exists := itemIndexByKey[itemKey]
		if !exists {
			item.Seq = len(table.Items) + 1
			idx = len(table.Items)
			itemIndexByKey[itemKey] = idx
			table.Items = append(table.Items, item)
			if corr != nil {
				corr.ItemSeq = item.Seq
				table.Correspondences = append(table.Correspondences, *corr)
			}
		} else {
			mergeMissingItemFields(&table.Items[idx], item)
		}

		canonItem := table.Items[idx]
		m, warns, hasData := extractMappingFromColMap(grid, r, segPlan.MappingColumns, segSeq, canonItem)
		warnings = append(warnings, warns...)
		if hasData {
			table.Mappings = append(table.Mappings, m)
			if m.SourceSystem != "" {
				if segSysSeen[segIdx] == nil {
					segSysSeen[segIdx] = make(map[string]struct{})
				}
				if _, seen := segSysSeen[segIdx][m.SourceSystem]; !seen {
					segSysSeen[segIdx][m.SourceSystem] = struct{}{}
					segSysList[segIdx] = append(segSysList[segIdx], m.SourceSystem)
				}
			}
			if m.Screen != "" {
				if segScrSeen[segIdx] == nil {
					segScrSeen[segIdx] = make(map[string]struct{})
				}
				if _, seen := segScrSeen[segIdx][m.Screen]; !seen {
					segScrSeen[segIdx][m.Screen] = struct{}{}
					segScrList[segIdx] = append(segScrList[segIdx], m.Screen)
				}
			}
		}
	}

	for segIdx := range table.Segments {
		if len(segSysList[segIdx]) > 0 {
			table.Segments[segIdx].SourceSystems = strings.Join(segSysList[segIdx], "、")
		}
		if len(segScrList[segIdx]) > 0 {
			table.Segments[segIdx].SourceScreens = strings.Join(segScrList[segIdx], "、")
		}
	}

	return []ExtractedTable{table}, warnings
}

func matchSectionHeader(grid *sheetGrid, row1 int, sectionColIdx int, re *regexp.Regexp) (string, bool) {
	if sectionColIdx > 0 {
		val := grid.get(row1, sectionColIdx)
		if val != "" && re.MatchString(val) {
			return val, true
		}
		return "", false
	}
	limit := grid.maxCols
	if limit > 5 {
		limit = 5
	}
	for c := 1; c <= limit; c++ {
		val := grid.get(row1, c)
		if val != "" && re.MatchString(val) {
			return val, true
		}
	}
	return "", false
}

func matchTechMarkerRow(grid *sheetGrid, row1 int, segPlan *SegmentPlan) (kind string, value string, matched bool) {
	markers := []struct {
		kind   string
		marker string
	}{
		{"main_table", strings.TrimSpace(segPlan.TechMainTableMarker)},
		{"joins", strings.TrimSpace(segPlan.TechJoinsMarker)},
		{"conditions", strings.TrimSpace(segPlan.TechConditionsMarker)},
	}
	limit := grid.maxCols
	if limit > 5 {
		limit = 5
	}
	for _, mk := range markers {
		if mk.marker == "" {
			continue
		}
		lowerMarker := strings.ToLower(mk.marker)
		for c := 1; c <= limit; c++ {
			cell := grid.get(row1, c)
			if cell == "" {
				continue
			}
			lowerCell := strings.ToLower(cell)
			if !strings.Contains(lowerCell, lowerMarker) {
				continue
			}
			// Extract inline value after ":" / "：" in the same cell if present,
			// otherwise collect distinct values to the right of the marker cell.
			inlineVal := extractValueAfterMarker(cell, mk.marker)
			rightVals := grid.distinctRowValues(row1, c+1)
			// Avoid duplicating when marker cell is part of a horizontal merge extending right.
			if m, ok := grid.mergeAt[cellCoordKey(row1, c)]; ok && m.endCol > c {
				rightVals = grid.distinctRowValues(row1, m.endCol+1)
			}
			var parts []string
			if inlineVal != "" {
				parts = append(parts, inlineVal)
			}
			parts = append(parts, rightVals...)
			return mk.kind, strings.TrimSpace(strings.Join(parts, " ")), true
		}
	}
	return "", "", false
}

func extractValueAfterMarker(cell, marker string) string {
	idx := strings.Index(strings.ToLower(cell), strings.ToLower(marker))
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(cell[idx+len(marker):])
	rest = strings.TrimLeft(rest, ":： \t")
	return strings.TrimSpace(rest)
}

func appendTechBlock(seg *ExtractedSegment, kind, val string) {
	val = strings.TrimSpace(val)
	if val == "" {
		return
	}
	appendLine := func(dst *string) {
		if *dst == "" {
			*dst = val
		} else {
			*dst += "\n" + val
		}
	}
	switch kind {
	case "main_table":
		appendLine(&seg.TechMainTable)
	case "joins":
		appendLine(&seg.TechJoins)
	case "conditions":
		appendLine(&seg.TechConditions)
	}
}

func isRepeatedItemHeader(grid *sheetGrid, row1 int, ip *ItemPlan, hdrCode, hdrName string) bool {
	if hdrCode == "" && hdrName == "" {
		return false
	}
	code := grid.getColLetter(row1, ip.Columns.Code)
	name := grid.getColLetter(row1, ip.Columns.Name)
	codeMatches := ip.Columns.Code == "" || (hdrCode != "" && code == hdrCode)
	nameMatches := ip.Columns.Name == "" || (hdrName != "" && name == hdrName)
	return codeMatches && nameMatches && (code != "" || name != "")
}

func isTechContinuationRow(grid *sheetGrid, row1 int, sp *SheetPlan) bool {
	if row1 < sp.Items.FirstRow {
		return true
	}
	// If any mapping column has data on this row, it is an item mapping row, not a tech continuation.
	for _, col := range sp.Segments.MappingColumns {
		if grid.getColLetter(row1, col) != "" {
			return false
		}
	}
	// If the row has an item code (when code column is configured), treat it as an item row.
	if sp.Items.Columns.Code != "" && grid.getColLetter(row1, sp.Items.Columns.Code) != "" {
		// Unless the cell is a wide horizontal merge spanning across multiple columns.
		c, err := ColLetterToIndex(sp.Items.Columns.Code)
		if err != nil || !grid.isHorizontalMerge(row1, c) {
			return false
		}
	}
	return len(grid.distinctRowValues(row1, 1)) > 0
}

func itemDedupKey(code, name string) string {
	if k := normalizeMatchKey(code); k != "" {
		return "code:" + k
	}
	return "name:" + normalizeMatchKey(name)
}

func mergeMissingItemFields(dst *ExtractedItem, src ExtractedItem) {
	if dst.Code == "" {
		dst.Code = src.Code
	}
	if dst.Name == "" {
		dst.Name = src.Name
	}
	if dst.NameEN == "" {
		dst.NameEN = src.NameEN
	}
	if dst.DataFormat == "" {
		dst.DataFormat = src.DataFormat
	}
	if dst.Definition == "" {
		dst.Definition = src.Definition
	}
	if dst.FillingRule == "" {
		dst.FillingRule = src.FillingRule
	}
	if dst.CodeValues == "" {
		dst.CodeValues = src.CodeValues
	}
	if !dst.IsFormula && src.IsFormula {
		dst.IsFormula = true
		dst.Formula = src.Formula
	}
}

// executeSingleSegment handles tables backed by a single Basis Segment.
func executeSingleSegment(
	grid *sheetGrid,
	sp *SheetPlan,
	catalog map[string]catalogEntry,
	usedCols map[int]bool,
) ([]ExtractedTable, []string) {
	table := resolveTableMetadata(grid, sp, catalog)
	endRow := resolveEndRow(grid, &sp.Items)
	segPlan := sp.Segments
	var warnings []string

	for _, col := range segPlan.MappingColumns {
		markColLetterUsed(col, usedCols)
	}

	segName := grid.applyFilter(segPlan.DefaultName)
	if segName == "" {
		segName = table.Name
	}
	if segName == "" {
		segName = "默认口径"
	}

	var (
		sysSeen = make(map[string]struct{})
		sysList []string
		scrSeen = make(map[string]struct{})
		scrList []string
	)
	for r := sp.Items.FirstRow; r <= endRow; r++ {
		if r == sp.Items.HeaderRow {
			continue
		}
		item, corr, ok := extractItemFromRow(grid, &sp.Items, r, len(table.Items)+1)
		if !ok {
			continue
		}
		table.Items = append(table.Items, item)
		if corr != nil {
			table.Correspondences = append(table.Correspondences, *corr)
		}
		m, warns, hasData := extractMappingFromColMap(grid, r, segPlan.MappingColumns, 1, item)
		warnings = append(warnings, warns...)
		if hasData {
			table.Mappings = append(table.Mappings, m)
			if m.SourceSystem != "" {
				if _, seen := sysSeen[m.SourceSystem]; !seen {
					sysSeen[m.SourceSystem] = struct{}{}
					sysList = append(sysList, m.SourceSystem)
				}
			}
			if m.Screen != "" {
				if _, seen := scrSeen[m.Screen]; !seen {
					scrSeen[m.Screen] = struct{}{}
					scrList = append(scrList, m.Screen)
				}
			}
		}
	}

	table.Segments = append(table.Segments, ExtractedSegment{
		Seq:             1,
		Name:            segName,
		SourceSystems:   strings.Join(sysList, "、"),
		SourceScreens:   strings.Join(scrList, "、"),
		CollectionScope: table.CollectionScope,
	})
	return []ExtractedTable{table}, warnings
}

// executeIndicatorReport handles summary/indicator reports (PBOC / 1104) with
// measure, dimension filter, formula items, and source system metadata.
func executeIndicatorReport(
	grid *sheetGrid,
	sp *SheetPlan,
	catalog map[string]catalogEntry,
	usedCols map[int]bool,
) ([]ExtractedTable, []string) {
	table := resolveTableMetadata(grid, sp, catalog)
	endRow := resolveEndRow(grid, &sp.Items)
	segPlan := sp.Segments
	var warnings []string

	// Build unified mapping column map from explicit indicator columns + MappingColumns.
	colMap := make(map[string]string, len(segPlan.MappingColumns)+6)
	for k, v := range segPlan.MappingColumns {
		colMap[k] = v
	}
	setIfPresent := func(key, col string) {
		if strings.TrimSpace(col) != "" {
			colMap[key] = col
		}
	}
	setIfPresent("source_system", segPlan.SourceSystemCol)
	setIfPresent("measure", segPlan.MeasureCol)
	setIfPresent("dimension_filter", segPlan.DimensionFilterCol)
	setIfPresent("business_rule", segPlan.BusinessRuleCol)
	setIfPresent("remarks", segPlan.RemarksCol)
	setIfPresent("satisfaction", segPlan.SatisfactionCol)

	for _, col := range colMap {
		markColLetterUsed(col, usedCols)
	}
	markColLetterUsed(segPlan.FormulaCol, usedCols)

	segName := grid.applyFilter(segPlan.DefaultName)
	if segName == "" {
		segName = table.Name
	}
	if segName == "" {
		segName = "指标汇总口径"
	}

	var (
		sysSeen = make(map[string]struct{})
		sysList []string
	)
	for r := sp.Items.FirstRow; r <= endRow; r++ {
		if r == sp.Items.HeaderRow {
			continue
		}
		item, corr, ok := extractItemFromRow(grid, &sp.Items, r, len(table.Items)+1)
		if !ok {
			continue
		}
		if segPlan.FormulaCol != "" {
			if fText := grid.getColLetter(r, segPlan.FormulaCol); fText != "" && item.Formula == "" {
				item.Formula = fText
				item.IsFormula = true
			}
		}
		table.Items = append(table.Items, item)
		if corr != nil {
			table.Correspondences = append(table.Correspondences, *corr)
		}

		m, warns, hasData := extractMappingFromColMap(grid, r, colMap, 1, item)
		warnings = append(warnings, warns...)
		if item.IsFormula {
			if m.MappingMethod == "" {
				m.MappingMethod = "formula"
			}
			if m.Expression == "" {
				m.Expression = item.Formula
			}
			hasData = true
		}
		if hasData {
			table.Mappings = append(table.Mappings, m)
			if m.SourceSystem != "" {
				if _, seen := sysSeen[m.SourceSystem]; !seen {
					sysSeen[m.SourceSystem] = struct{}{}
					sysList = append(sysList, m.SourceSystem)
				}
			}
		}
	}

	table.Segments = append(table.Segments, ExtractedSegment{
		Seq:             1,
		Name:            segName,
		SourceSystems:   strings.Join(sysList, "、"),
		CollectionScope: table.CollectionScope,
	})
	return []ExtractedTable{table}, warnings
}

func extractMappingFromOffsets(
	grid *sheetGrid,
	row1 int,
	blockStartCol int,
	blockCols map[string]int,
	segSeq int,
	item ExtractedItem,
) (ExtractedMapping, []string, bool) {
	vals := make(map[string]string, len(blockCols))
	for k, off := range blockCols {
		if v := grid.get(row1, blockStartCol+off); v != "" {
			vals[k] = v
		}
	}
	return buildExtractedMapping(grid.name, row1, segSeq, item, vals)
}

func extractMappingFromColMap(
	grid *sheetGrid,
	row1 int,
	colMap map[string]string,
	segSeq int,
	item ExtractedItem,
) (ExtractedMapping, []string, bool) {
	vals := make(map[string]string, len(colMap))
	for k, colLetter := range colMap {
		if v := grid.getColLetter(row1, colLetter); v != "" {
			vals[k] = v
		}
	}
	return buildExtractedMapping(grid.name, row1, segSeq, item, vals)
}

func buildExtractedMapping(
	sheet string,
	row1 int,
	segSeq int,
	item ExtractedItem,
	vals map[string]string,
) (ExtractedMapping, []string, bool) {
	m := ExtractedMapping{
		SegmentSeq:       segSeq,
		ItemSeq:          item.Seq,
		ItemCode:         item.Code,
		ItemName:         item.Name,
		SourceSystem:     vals["source_system"],
		Screen:           vals["screen"],
		ScreenField:      vals["screen_field"],
		BusinessRule:     vals["business_rule"],
		Remarks:          vals["remarks"],
		Expression:       vals["expression"],
		Measure:          vals["measure"],
		DimensionFilter:  vals["dimension_filter"],
		SatisfactionNote: vals["satisfaction_note"],
		OpenQuestion:     vals["open_question"],
	}
	var warnings []string

	if rawMethod := vals["mapping_method"]; rawMethod != "" {
		if norm, ok := normalizeMappingMethod(rawMethod); ok {
			m.MappingMethod = norm
		} else {
			warnings = append(warnings, fmt.Sprintf("sheet %q row %d: unrecognized mapping_method %q", sheet, row1, rawMethod))
			if m.BusinessRule == "" {
				m.BusinessRule = rawMethod
			}
		}
	}

	if rawSat := vals["satisfaction"]; rawSat != "" {
		if norm, ok := normalizeSatisfaction(rawSat); ok {
			m.Satisfaction = norm
		} else {
			warnings = append(warnings, fmt.Sprintf("sheet %q row %d: unrecognized satisfaction %q", sheet, row1, rawSat))
			if m.SatisfactionNote == "" {
				m.SatisfactionNote = rawSat
			}
		}
	}

	if rawFields := vals["source_fields"]; rawFields != "" {
		m.SourceFields = parseSourceFields(rawFields)
	}

	hasData := m.SourceSystem != "" ||
		m.Screen != "" ||
		m.ScreenField != "" ||
		m.BusinessRule != "" ||
		m.Remarks != "" ||
		m.MappingMethod != "" ||
		m.Expression != "" ||
		len(m.SourceFields) > 0 ||
		m.Measure != "" ||
		m.DimensionFilter != "" ||
		m.Satisfaction != "" ||
		m.SatisfactionNote != "" ||
		m.OpenQuestion != ""

	return m, warnings, hasData
}

func normalizeMappingMethod(raw string) (string, bool) {
	switch normalizeMatchKey(raw) {
	case "direct", "直接映射", "直取", "直接取数", "直接取":
		return "direct", true
	case "derived", "派生", "加工", "计算", "转换", "逻辑加工", "关联加工", "码值转换":
		return "derived", true
	case "fixed", "固定值", "常量", "固定", "写死":
		return "fixed", true
	case "manual", "手工", "手工补录", "人工填报", "手工填报":
		return "manual", true
	case "formula", "公式", "表内公式", "汇总公式":
		return "formula", true
	case "none", "无", "不报送", "无需填报", "空":
		return "none", true
	default:
		return "", false
	}
}

func normalizeSatisfaction(raw string) (string, bool) {
	switch normalizeMatchKey(raw) {
	case "full", "完全满足", "满足", "可满足", "已满足", "是", "y", "yes":
		return "full", true
	case "partial", "部分满足", "基本满足":
		return "partial", true
	case "none", "不满足", "无法满足", "缺失", "否", "n", "no":
		return "none", true
	case "pending", "待确认", "待核实", "待定", "需确认":
		return "pending", true
	default:
		return "", false
	}
}

// parseSourceFields splits text like "T_LOAN.LOAN_NO(借据号), T_CUST.CUST_ID" into
// structured ExtractedSourceField entries matching SourceFieldRef {table, field, label}.
func parseSourceFields(raw string) []ExtractedSourceField {
	splitter := func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；' || r == '\n' || r == '\r'
	}
	parts := strings.FieldsFunc(raw, splitter)
	out := make([]ExtractedSourceField, 0, len(parts))
	for _, p := range parts {
		token := strings.TrimSpace(p)
		if token == "" {
			continue
		}
		label := ""
		if open := strings.IndexAny(token, "(（"); open >= 0 {
			_, size := utf8.DecodeRuneInString(token[open:])
			rest := token[open+size:]
			if closeIdx := strings.IndexAny(rest, ")）"); closeIdx >= 0 {
				label = strings.TrimSpace(rest[:closeIdx])
				token = strings.TrimSpace(token[:open])
			}
		}
		if token == "" {
			continue
		}
		sf := ExtractedSourceField{Label: label}
		if dot := strings.LastIndex(token, "."); dot > 0 && dot < len(token)-1 {
			sf.Table = strings.TrimSpace(token[:dot])
			sf.Field = strings.TrimSpace(token[dot+1:])
		} else {
			sf.Field = token
		}
		out = append(out, sf)
	}
	return out
}

func collectUnmatchedColumns(grid *sheetGrid, headerRow int, usedCols map[int]bool) []UnmatchedColumn {
	var unmatched []UnmatchedColumn
	for c := 1; c <= grid.maxCols; c++ {
		if usedCols[c] || grid.droppedCol[c] {
			continue
		}
		hdr := ""
		if headerRow >= 1 && headerRow <= grid.maxRows && !grid.isHorizontalMerge(headerRow, c) {
			hdr = grid.get(headerRow, c)
		}
		if hdr == "" && headerRow > 1 && headerRow-1 <= grid.maxRows && !grid.isHorizontalMerge(headerRow-1, c) {
			hdr = grid.get(headerRow-1, c)
		}
		if hdr == "" {
			continue
		}
		unmatched = append(unmatched, UnmatchedColumn{
			Sheet:     grid.name,
			ColLetter: IndexToColLetter(c),
			Header:    hdr,
		})
	}
	return unmatched
}

func computeImportSummary(res *ImportResult) ImportSummary {
	sum := ImportSummary{
		TableCount:        len(res.Tables),
		UnmatchedColCount: len(res.UnmatchedColumns),
	}
	for _, t := range res.Tables {
		sum.ItemCount += len(t.Items)
		sum.SegmentCount += len(t.Segments)
		sum.MappingCount += len(t.Mappings)
		sum.CorrespondenceCount += len(t.Correspondences)
	}
	return sum
}

func normalizeMatchKey(s string) string {
	return normalizeFingerprintToken(s)
}
