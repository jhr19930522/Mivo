package basisimport

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Supported extraction layout primitives and sheet roles (ADR-0010).
const (
	LayoutColumnBlockSegments = "column_block_segments"
	LayoutRowGroupSegments    = "row_group_segments"
	LayoutSingleSegment       = "single_segment"
	LayoutIndicatorReport     = "indicator_report"
	LayoutStandardOnly        = "standard_only"
	LayoutIgnore              = "ignore"
)

// Supported Reporting System codes matching reporting_system_versions.system_code.
const (
	SystemCodeEAST        = "east"
	SystemCodeOneTable    = "one_table"
	SystemCode1104        = "r1104"
	SystemCodeFinBaseData = "fin_base_data"
	SystemCodePBOCCentral = "pboc_central"
)

// Table name resolution sources.
const (
	TableNameFromSheetName = "sheet_name"
	TableNameFromCell      = "cell"
	TableNameFromCatalog   = "catalog"
)

// Validation safety bounds for LLM-generated extraction plans.
const (
	MaxPlanColIndex   = 500
	MaxPlanBlockWidth = 50
	maxExcelColIndex  = 16384
)

var validLayouts = map[string]struct{}{
	LayoutColumnBlockSegments: {},
	LayoutRowGroupSegments:    {},
	LayoutSingleSegment:       {},
	LayoutIndicatorReport:     {},
	LayoutStandardOnly:        {},
	LayoutIgnore:              {},
}

var validSystemCodes = map[string]struct{}{
	SystemCodeEAST:        {},
	SystemCodeOneTable:    {},
	SystemCode1104:        {},
	SystemCodeFinBaseData: {},
	SystemCodePBOCCentral: {},
}

var validTableNameFrom = map[string]struct{}{
	TableNameFromSheetName: {},
	TableNameFromCell:      {},
	TableNameFromCatalog:   {},
}

var validBlockColumnKeys = map[string]struct{}{
	"source_system":     {},
	"screen":            {},
	"screen_field":      {},
	"business_rule":     {},
	"remarks":           {},
	"mapping_method":    {},
	"expression":        {},
	"source_fields":     {},
	"satisfaction":      {},
	"satisfaction_note": {},
	"open_question":     {},
}

var validMappingColumnKeys = map[string]struct{}{
	"source_system":     {},
	"screen":            {},
	"screen_field":      {},
	"business_rule":     {},
	"mapping_method":    {},
	"expression":        {},
	"source_fields":     {},
	"remarks":           {},
	"satisfaction":      {},
	"satisfaction_note": {},
	"open_question":     {},
	"measure":           {},
	"dimension_filter":  {},
}

// ExtractionPlan is the bounded declarative JSON plan produced by the Labeling Model
// (or reused from a Format Profile) and executed deterministically by ExecutePlan.
type ExtractionPlan struct {
	SystemCode   string       `json:"system_code,omitempty"`
	VersionLabel string       `json:"version_label,omitempty"`
	Catalog      *CatalogPlan `json:"catalog,omitempty"`
	Sheets       []SheetPlan  `json:"sheets"`
}

// CatalogPlan describes an optional catalog/index sheet listing Reporting Tables.
type CatalogPlan struct {
	Sheet     string         `json:"sheet"`
	HeaderRow int            `json:"header_row"`
	FirstRow  int            `json:"first_row"`
	EndRow    int            `json:"end_row,omitempty"`
	Columns   CatalogColumns `json:"columns"`
}

// CatalogColumns maps catalog attributes to Excel column letters (e.g. "B", "C").
type CatalogColumns struct {
	TableName       string `json:"table_name,omitempty"`
	TableCode       string `json:"table_code,omitempty"`
	LoadType        string `json:"load_type,omitempty"`
	Frequency       string `json:"frequency,omitempty"`
	CollectionScope string `json:"collection_scope,omitempty"`
	SheetName       string `json:"sheet_name,omitempty"`
}

// SheetPlan binds a workbook sheet to one layout primitive and its parameters.
type SheetPlan struct {
	Sheet    string       `json:"sheet"`
	Layout   string       `json:"layout"`
	Table    TablePlan    `json:"table,omitempty"`
	Items    ItemPlan     `json:"items,omitempty"`
	Segments *SegmentPlan `json:"segments,omitempty"`
}

// TablePlan defines how Reporting Table metadata is resolved for a sheet.
type TablePlan struct {
	NameFrom  string `json:"name_from,omitempty"` // "sheet_name" | "cell" | "catalog"
	Name      string `json:"name,omitempty"`
	Code      string `json:"code,omitempty"`
	NameCell  string `json:"name_cell,omitempty"`
	CodeCell  string `json:"code_cell,omitempty"`
	ScopeCell string `json:"scope_cell,omitempty"`
	NotesCell string `json:"notes_cell,omitempty"`
	Frequency string `json:"frequency,omitempty"`
	LoadType  string `json:"load_type,omitempty"`
}

// ItemPlan specifies row boundaries and column letters for Reporting Items.
type ItemPlan struct {
	HeaderRow int         `json:"header_row"`
	FirstRow  int         `json:"first_row"`
	EndRow    int         `json:"end_row,omitempty"`
	Columns   ItemColumns `json:"columns"`
}

// ItemColumns maps Reporting Item and Item Correspondence attributes to Excel column letters.
type ItemColumns struct {
	Code                 string `json:"code,omitempty"`
	Name                 string `json:"name,omitempty"`
	NameEN               string `json:"name_en,omitempty"`
	Format               string `json:"format,omitempty"`
	Definition           string `json:"definition,omitempty"`
	FillingRule          string `json:"filling_rule,omitempty"`
	CodeValues           string `json:"code_values,omitempty"`
	Formula              string `json:"formula,omitempty"`
	TableName            string `json:"table_name,omitempty"`
	TableCode            string `json:"table_code,omitempty"`
	CollectionScope      string `json:"collection_scope,omitempty"`
	CorrespondenceCode   string `json:"correspondence_code,omitempty"`
	CorrespondenceSystem string `json:"correspondence_system,omitempty"`
	CorrespondenceDiff   string `json:"correspondence_diff,omitempty"`
}

// SegmentPlan holds layout-specific parameters for extracting Basis Segments and Item Mappings.
type SegmentPlan struct {
	// column_block_segments (wide EAST / One-Table sheets)
	NameRow          int            `json:"name_row,omitempty"`
	ScopeRow         int            `json:"scope_row,omitempty"`
	FilterRow        int            `json:"filter_row,omitempty"`
	BusinessRulesRow int            `json:"business_rules_row,omitempty"`
	RemarksRow       int            `json:"remarks_row,omitempty"`
	StartCol         string         `json:"start_col,omitempty"`
	BlockWidth       int            `json:"block_width,omitempty"`
	MaxBlocks        int            `json:"max_blocks,omitempty"`
	BlockColumns     map[string]int `json:"block_columns,omitempty"`

	// row_group_segments (vertical Financial Base Data "第N部分" sheets)
	SectionPattern       string            `json:"section_pattern,omitempty"`
	SectionCol           string            `json:"section_col,omitempty"`
	TechMainTableMarker  string            `json:"tech_main_table_marker,omitempty"`
	TechJoinsMarker      string            `json:"tech_joins_marker,omitempty"`
	TechConditionsMarker string            `json:"tech_conditions_marker,omitempty"`
	MappingColumns       map[string]string `json:"mapping_columns,omitempty"`

	// single_segment / indicator_report shared
	DefaultName string `json:"default_name,omitempty"`

	// indicator_report (summary/indicator reports such as PBOC / 1104)
	SourceSystemCol    string `json:"source_system_col,omitempty"`
	MeasureCol         string `json:"measure_col,omitempty"`
	DimensionFilterCol string `json:"dimension_filter_col,omitempty"`
	BusinessRuleCol    string `json:"business_rule_col,omitempty"`
	FormulaCol         string `json:"formula_col,omitempty"`
	RemarksCol         string `json:"remarks_col,omitempty"`
	SatisfactionCol    string `json:"satisfaction_col,omitempty"`
}

// ColLetterToIndex converts an Excel column letter (e.g. "A", "Z", "AA") into a
// 1-based column index (A=1, B=2, ..., Z=26, AA=27).
func ColLetterToIndex(col string) (int, error) {
	col = strings.ToUpper(strings.TrimSpace(col))
	if col == "" {
		return 0, fmt.Errorf("empty column letter")
	}
	idx := 0
	for i := 0; i < len(col); i++ {
		ch := col[i]
		if ch < 'A' || ch > 'Z' {
			return 0, fmt.Errorf("invalid column letter %q", col)
		}
		idx = idx*26 + int(ch-'A'+1)
		if idx > maxExcelColIndex {
			return 0, fmt.Errorf("column %q exceeds Excel maximum", col)
		}
	}
	return idx, nil
}

// IndexToColLetter converts a 1-based column index (1="A", 26="Z", 27="AA") into
// its Excel column letter. Returns "" for idx <= 0.
func IndexToColLetter(idx int) string {
	if idx <= 0 {
		return ""
	}
	var buf [8]byte
	pos := len(buf)
	for idx > 0 {
		idx--
		pos--
		buf[pos] = byte('A' + (idx % 26))
		idx /= 26
	}
	return string(buf[pos:])
}

// ParseCellRef parses an A1-style cell reference (e.g. "B3", "AA12") into
// 1-based (col, row) coordinates.
func ParseCellRef(cell string) (col int, row int, err error) {
	cell = strings.ToUpper(strings.TrimSpace(cell))
	if cell == "" {
		return 0, 0, fmt.Errorf("empty cell reference")
	}
	// Strip optional Excel absolute markers like $B$3.
	cell = strings.ReplaceAll(cell, "$", "")
	split := 0
	for split < len(cell) && cell[split] >= 'A' && cell[split] <= 'Z' {
		split++
	}
	if split == 0 || split == len(cell) {
		return 0, 0, fmt.Errorf("invalid cell reference %q", cell)
	}
	colPart := cell[:split]
	rowPart := cell[split:]
	col, err = ColLetterToIndex(colPart)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid cell reference %q: %w", cell, err)
	}
	rowVal := 0
	for i := 0; i < len(rowPart); i++ {
		if !unicode.IsDigit(rune(rowPart[i])) {
			return 0, 0, fmt.Errorf("invalid cell reference %q", cell)
		}
		rowVal = rowVal*10 + int(rowPart[i]-'0')
		if rowVal > 1048576 {
			return 0, 0, fmt.Errorf("cell reference %q row exceeds Excel maximum", cell)
		}
	}
	if rowVal <= 0 {
		return 0, 0, fmt.Errorf("cell reference %q has non-positive row", cell)
	}
	return col, rowVal, nil
}

// ValidatePlan validates structural invariants and workbook bounds for an ExtractionPlan.
// When wb is non-nil, sheet existence and column/row bounds are checked against wb.
func ValidatePlan(plan *ExtractionPlan, wb *WorkbookSketch) error {
	if plan == nil {
		return fmt.Errorf("extraction plan is nil")
	}
	if plan.SystemCode != "" {
		if _, ok := validSystemCodes[plan.SystemCode]; !ok {
			return fmt.Errorf("unknown system_code %q", plan.SystemCode)
		}
	}
	if len(plan.Sheets) == 0 {
		return fmt.Errorf("extraction plan must declare at least one sheet")
	}

	var sheetsByName map[string]*SheetSketch
	if wb != nil {
		sheetsByName = make(map[string]*SheetSketch, len(wb.Sheets))
		for i := range wb.Sheets {
			sheetsByName[wb.Sheets[i].Name] = &wb.Sheets[i]
		}
	}

	if plan.Catalog != nil {
		if err := validateCatalogPlan(plan.Catalog, sheetsByName); err != nil {
			return err
		}
	}

	for i, sp := range plan.Sheets {
		if err := validateSheetPlan(i, &sp, sheetsByName); err != nil {
			return err
		}
	}
	return nil
}

func validateCatalogPlan(cat *CatalogPlan, sheetsByName map[string]*SheetSketch) error {
	if strings.TrimSpace(cat.Sheet) == "" {
		return fmt.Errorf("catalog.sheet is required")
	}
	var sketch *SheetSketch
	if sheetsByName != nil {
		var ok bool
		sketch, ok = sheetsByName[cat.Sheet]
		if !ok {
			return fmt.Errorf("catalog.sheet %q not found in workbook", cat.Sheet)
		}
	}
	if err := validateRowIndex(cat.HeaderRow, sketch, "catalog.header_row"); err != nil {
		return err
	}
	if err := validateRowIndex(cat.FirstRow, sketch, "catalog.first_row"); err != nil {
		return err
	}
	if cat.EndRow != 0 {
		if cat.EndRow < cat.FirstRow {
			return fmt.Errorf("catalog.end_row (%d) must be >= first_row (%d)", cat.EndRow, cat.FirstRow)
		}
		if err := validateRowIndex(cat.EndRow, sketch, "catalog.end_row"); err != nil {
			return err
		}
	}
	cols := map[string]string{
		"catalog.columns.table_name":       cat.Columns.TableName,
		"catalog.columns.table_code":       cat.Columns.TableCode,
		"catalog.columns.load_type":        cat.Columns.LoadType,
		"catalog.columns.frequency":        cat.Columns.Frequency,
		"catalog.columns.collection_scope": cat.Columns.CollectionScope,
		"catalog.columns.sheet_name":       cat.Columns.SheetName,
	}
	hasAny := false
	for field, col := range cols {
		if strings.TrimSpace(col) == "" {
			continue
		}
		hasAny = true
		if _, err := validateColRef(col, sketch, field); err != nil {
			return err
		}
	}
	if !hasAny {
		return fmt.Errorf("catalog.columns must specify at least one column")
	}
	return nil
}

func validateSheetPlan(idx int, sp *SheetPlan, sheetsByName map[string]*SheetSketch) error {
	prefix := fmt.Sprintf("sheets[%d]", idx)
	if strings.TrimSpace(sp.Sheet) == "" {
		return fmt.Errorf("%s.sheet is required", prefix)
	}
	prefix = fmt.Sprintf("sheet %q", sp.Sheet)

	if _, ok := validLayouts[sp.Layout]; !ok {
		return fmt.Errorf("%s: unknown layout %q", prefix, sp.Layout)
	}

	var sketch *SheetSketch
	if sheetsByName != nil {
		var ok bool
		sketch, ok = sheetsByName[sp.Sheet]
		if !ok {
			return fmt.Errorf("%s: sheet not found in workbook", prefix)
		}
	}

	if sp.Layout == LayoutIgnore {
		return nil
	}

	if err := validateTablePlan(&sp.Table, sketch, prefix); err != nil {
		return err
	}
	if err := validateItemPlan(&sp.Items, sketch, prefix); err != nil {
		return err
	}
	return validateSegmentPlan(sp.Layout, sp.Segments, sketch, prefix)
}

func validateTablePlan(tp *TablePlan, sketch *SheetSketch, prefix string) error {
	if tp.NameFrom != "" {
		if _, ok := validTableNameFrom[tp.NameFrom]; !ok {
			return fmt.Errorf("%s: invalid table.name_from %q", prefix, tp.NameFrom)
		}
		if tp.NameFrom == TableNameFromCell && strings.TrimSpace(tp.NameCell) == "" {
			return fmt.Errorf("%s: table.name_cell is required when name_from is %q", prefix, TableNameFromCell)
		}
	}
	for field, ref := range map[string]string{
		"table.name_cell":  tp.NameCell,
		"table.code_cell":  tp.CodeCell,
		"table.scope_cell": tp.ScopeCell,
		"table.notes_cell": tp.NotesCell,
	} {
		if strings.TrimSpace(ref) == "" {
			continue
		}
		if err := validateCellRef(ref, sketch, prefix+"."+field); err != nil {
			return err
		}
	}
	return nil
}

func validateItemPlan(ip *ItemPlan, sketch *SheetSketch, prefix string) error {
	if err := validateRowIndex(ip.HeaderRow, sketch, prefix+".items.header_row"); err != nil {
		return err
	}
	if err := validateRowIndex(ip.FirstRow, sketch, prefix+".items.first_row"); err != nil {
		return err
	}
	if ip.EndRow != 0 {
		if ip.EndRow < ip.FirstRow {
			return fmt.Errorf("%s: items.end_row (%d) must be >= first_row (%d)", prefix, ip.EndRow, ip.FirstRow)
		}
		if err := validateRowIndex(ip.EndRow, sketch, prefix+".items.end_row"); err != nil {
			return err
		}
	}
	if strings.TrimSpace(ip.Columns.Code) == "" && strings.TrimSpace(ip.Columns.Name) == "" {
		return fmt.Errorf("%s: items.columns must specify at least code or name", prefix)
	}
	colRefs := map[string]string{
		"code":                  ip.Columns.Code,
		"name":                  ip.Columns.Name,
		"name_en":               ip.Columns.NameEN,
		"format":                ip.Columns.Format,
		"definition":            ip.Columns.Definition,
		"filling_rule":          ip.Columns.FillingRule,
		"code_values":           ip.Columns.CodeValues,
		"formula":               ip.Columns.Formula,
		"table_name":            ip.Columns.TableName,
		"table_code":            ip.Columns.TableCode,
		"collection_scope":      ip.Columns.CollectionScope,
		"correspondence_code":   ip.Columns.CorrespondenceCode,
		"correspondence_system": ip.Columns.CorrespondenceSystem,
		"correspondence_diff":   ip.Columns.CorrespondenceDiff,
	}
	for field, col := range colRefs {
		if strings.TrimSpace(col) == "" {
			continue
		}
		if _, err := validateColRef(col, sketch, prefix+".items.columns."+field); err != nil {
			return err
		}
	}
	return nil
}

func validateSegmentPlan(layout string, seg *SegmentPlan, sketch *SheetSketch, prefix string) error {
	if layout == LayoutStandardOnly {
		return nil
	}
	if seg == nil {
		return fmt.Errorf("%s: segments configuration is required for layout %q", prefix, layout)
	}

	switch layout {
	case LayoutColumnBlockSegments:
		if err := validateRowIndex(seg.NameRow, sketch, prefix+".segments.name_row"); err != nil {
			return err
		}
		for field, r := range map[string]int{
			"scope_row":          seg.ScopeRow,
			"filter_row":         seg.FilterRow,
			"business_rules_row": seg.BusinessRulesRow,
			"remarks_row":        seg.RemarksRow,
		} {
			if r == 0 {
				continue
			}
			if err := validateRowIndex(r, sketch, prefix+".segments."+field); err != nil {
				return err
			}
		}
		startColIdx, err := validateColRef(seg.StartCol, sketch, prefix+".segments.start_col")
		if err != nil {
			return err
		}
		if seg.BlockWidth <= 0 || seg.BlockWidth > MaxPlanBlockWidth {
			return fmt.Errorf("%s: segments.block_width (%d) must be in 1..%d", prefix, seg.BlockWidth, MaxPlanBlockWidth)
		}
		if seg.MaxBlocks < 0 {
			return fmt.Errorf("%s: segments.max_blocks (%d) must be >= 0", prefix, seg.MaxBlocks)
		}
		if startColIdx+seg.BlockWidth-1 > MaxPlanColIndex {
			return fmt.Errorf("%s: first segment block exceeds max column index %d", prefix, MaxPlanColIndex)
		}
		if len(seg.BlockColumns) == 0 {
			return fmt.Errorf("%s: segments.block_columns must not be empty", prefix)
		}
		for k, offset := range seg.BlockColumns {
			if _, ok := validBlockColumnKeys[k]; !ok {
				return fmt.Errorf("%s: unknown block_columns key %q", prefix, k)
			}
			if offset < 0 || offset >= seg.BlockWidth {
				return fmt.Errorf("%s: block_columns[%q] offset %d out of range [0, %d)", prefix, k, offset, seg.BlockWidth)
			}
			if sketch != nil && sketch.TotalCols > 0 && startColIdx+offset > sketch.TotalCols {
				return fmt.Errorf("%s: block_columns[%q] (col %s) exceeds sheet column count %d",
					prefix, k, IndexToColLetter(startColIdx+offset), sketch.TotalCols)
			}
		}
		return nil

	case LayoutRowGroupSegments:
		if seg.SectionPattern != "" {
			if _, err := regexp.Compile(seg.SectionPattern); err != nil {
				return fmt.Errorf("%s: invalid segments.section_pattern %q: %w", prefix, seg.SectionPattern, err)
			}
		}
		if strings.TrimSpace(seg.SectionCol) != "" {
			if _, err := validateColRef(seg.SectionCol, sketch, prefix+".segments.section_col"); err != nil {
				return err
			}
		}
		return validateMappingColumns(seg.MappingColumns, sketch, prefix)

	case LayoutSingleSegment:
		return validateMappingColumns(seg.MappingColumns, sketch, prefix)

	case LayoutIndicatorReport:
		for field, col := range map[string]string{
			"source_system_col":    seg.SourceSystemCol,
			"measure_col":          seg.MeasureCol,
			"dimension_filter_col": seg.DimensionFilterCol,
			"business_rule_col":    seg.BusinessRuleCol,
			"formula_col":          seg.FormulaCol,
			"remarks_col":          seg.RemarksCol,
			"satisfaction_col":     seg.SatisfactionCol,
		} {
			if strings.TrimSpace(col) == "" {
				continue
			}
			if _, err := validateColRef(col, sketch, prefix+".segments."+field); err != nil {
				return err
			}
		}
		return validateMappingColumns(seg.MappingColumns, sketch, prefix)
	}
	return nil
}

func validateMappingColumns(cols map[string]string, sketch *SheetSketch, prefix string) error {
	for k, col := range cols {
		if _, ok := validMappingColumnKeys[k]; !ok {
			return fmt.Errorf("%s: unknown mapping_columns key %q", prefix, k)
		}
		if strings.TrimSpace(col) == "" {
			continue
		}
		if _, err := validateColRef(col, sketch, prefix+".segments.mapping_columns."+k); err != nil {
			return err
		}
	}
	return nil
}

func validateRowIndex(row int, sketch *SheetSketch, field string) error {
	if row <= 0 {
		return fmt.Errorf("%s (%d) must be > 0", field, row)
	}
	if sketch != nil && sketch.TotalRows > 0 && row > sketch.TotalRows {
		return fmt.Errorf("%s (%d) exceeds sheet row count (%d)", field, row, sketch.TotalRows)
	}
	return nil
}

func validateColRef(col string, sketch *SheetSketch, field string) (int, error) {
	idx, err := ColLetterToIndex(col)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", field, err)
	}
	if idx > MaxPlanColIndex {
		return 0, fmt.Errorf("%s (%s, col %d) exceeds maximum allowed column %d", field, col, idx, MaxPlanColIndex)
	}
	if sketch != nil && idx > sketch.TotalCols {
		return 0, fmt.Errorf("%s (%s, col %d) exceeds sheet column count (%d)", field, col, idx, sketch.TotalCols)
	}
	return idx, nil
}

func validateCellRef(ref string, sketch *SheetSketch, field string) error {
	col, row, err := ParseCellRef(ref)
	if err != nil {
		return fmt.Errorf("%s: %w", field, err)
	}
	if col > MaxPlanColIndex {
		return fmt.Errorf("%s (%s) column %d exceeds maximum allowed column %d", field, ref, col, MaxPlanColIndex)
	}
	if sketch != nil {
		if col > sketch.TotalCols {
			return fmt.Errorf("%s (%s) column %d exceeds sheet column count (%d)", field, ref, col, sketch.TotalCols)
		}
		if sketch.TotalRows > 0 && row > sketch.TotalRows {
			return fmt.Errorf("%s (%s) row %d exceeds sheet row count (%d)", field, ref, row, sketch.TotalRows)
		}
	}
	return nil
}
