package basisimport

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

const (
	catalogSheetName    = "目录"
	wideLeftColumnCount = 7
	wideSegmentWidth    = 5
)

// ExportTableData holds the canonical Reporting Table, Standard Basis items,
// Bank Basis segments, and Item Mappings to render into an EAST/One-Table wide workbook.
type ExportTableData struct {
	Code            string              `json:"code"`
	Name            string              `json:"name"`
	SystemCode      string              `json:"system_code,omitempty"`
	VersionLabel    string              `json:"version_label,omitempty"`
	BankVersionNo   int                 `json:"bank_version_no,omitempty"`
	EffectiveFrom   string              `json:"effective_from,omitempty"`
	CollectionScope string              `json:"collection_scope,omitempty"`
	RegulatorNotes  string              `json:"regulator_notes,omitempty"`
	Frequency       string              `json:"frequency,omitempty"`
	LoadType        string              `json:"load_type,omitempty"`
	Items           []ExportItemData    `json:"items"`
	Segments        []ExportSegmentData `json:"segments"`
	Mappings        []ExportMappingData `json:"mappings"`
}

// ExportItemData represents one Reporting Item row in the left standard columns (A-G).
type ExportItemData struct {
	ID          string `json:"id,omitempty"`
	Seq         int    `json:"seq"`
	Code        string `json:"code"`
	Name        string `json:"name"`
	DataFormat  string `json:"data_format"`
	Definition  string `json:"definition"`
	FillingRule string `json:"filling_rule"`
	CodeValues  string `json:"code_values"`
	Formula     string `json:"formula,omitempty"`
}

// ExportSegmentData represents one Basis Segment 5-column block starting at column H.
type ExportSegmentData struct {
	ID              string `json:"id,omitempty"`
	Seq             int    `json:"seq"`
	Name            string `json:"name"`
	CollectionScope string `json:"collection_scope,omitempty"`
	Filters         string `json:"filters,omitempty"`
	BusinessRules   string `json:"business_rules,omitempty"`
	Remarks         string `json:"remarks,omitempty"`
}

// ExportMappingData represents one (segment × item) cell block in the wide export.
// Mappings are matched by (SegmentID, ItemID), falling back to (SegmentSeq, ItemSeq)
// or (SegmentSeq, ItemCode).
type ExportMappingData struct {
	SegmentID        string `json:"segment_id,omitempty"`
	SegmentSeq       int    `json:"segment_seq,omitempty"`
	ItemID           string `json:"item_id,omitempty"`
	ItemSeq          int    `json:"item_seq,omitempty"`
	ItemCode         string `json:"item_code,omitempty"`
	SourceSystem     string `json:"source_system,omitempty"`
	Screen           string `json:"screen,omitempty"`
	ScreenField      string `json:"screen_field,omitempty"`
	BusinessRule     string `json:"business_rule,omitempty"`
	MappingMethod    string `json:"mapping_method,omitempty"`
	Expression       string `json:"expression,omitempty"`
	Measure          string `json:"measure,omitempty"`
	DimensionFilter  string `json:"dimension_filter,omitempty"`
	Remarks          string `json:"remarks,omitempty"`
	Satisfaction     string `json:"satisfaction,omitempty"`
	SatisfactionNote string `json:"satisfaction_note,omitempty"`
	OpenQuestion     string `json:"open_question,omitempty"`
}

// ExportTableDataFromExtracted converts an ExtractedTable produced by ExecutePlan into
// an ExportTableData ready for ExportEastWide.
func ExportTableDataFromExtracted(t ExtractedTable, systemCode, versionLabel string) ExportTableData {
	out := ExportTableData{
		Code:            t.Code,
		Name:            t.Name,
		SystemCode:      systemCode,
		VersionLabel:    versionLabel,
		CollectionScope: t.CollectionScope,
		RegulatorNotes:  t.RegulatorNotes,
		Frequency:       t.Frequency,
		LoadType:        t.LoadType,
		Items:           make([]ExportItemData, 0, len(t.Items)),
		Segments:        make([]ExportSegmentData, 0, len(t.Segments)),
		Mappings:        make([]ExportMappingData, 0, len(t.Mappings)),
	}
	for _, it := range t.Items {
		out.Items = append(out.Items, ExportItemData{
			Seq:         it.Seq,
			Code:        it.Code,
			Name:        it.Name,
			DataFormat:  it.DataFormat,
			Definition:  it.Definition,
			FillingRule: it.FillingRule,
			CodeValues:  it.CodeValues,
			Formula:     it.Formula,
		})
	}
	for _, seg := range t.Segments {
		out.Segments = append(out.Segments, ExportSegmentData{
			Seq:             seg.Seq,
			Name:            seg.Name,
			CollectionScope: seg.CollectionScope,
			Filters:         seg.Filters,
			BusinessRules:   seg.BusinessRules,
			Remarks:         seg.Remarks,
		})
	}
	for _, m := range t.Mappings {
		out.Mappings = append(out.Mappings, ExportMappingData{
			SegmentSeq:       m.SegmentSeq,
			ItemSeq:          m.ItemSeq,
			ItemCode:         m.ItemCode,
			SourceSystem:     m.SourceSystem,
			Screen:           m.Screen,
			ScreenField:      m.ScreenField,
			BusinessRule:     m.BusinessRule,
			MappingMethod:    m.MappingMethod,
			Expression:       m.Expression,
			Measure:          m.Measure,
			DimensionFilter:  m.DimensionFilter,
			Remarks:          m.Remarks,
			Satisfaction:     m.Satisfaction,
			SatisfactionNote: m.SatisfactionNote,
			OpenQuestion:     m.OpenQuestion,
		})
	}
	return out
}

// ExportEastWide renders canonical Reporting Basis tables into an EAST / One-Table wide
// Excel (.xlsx) workbook.
//
// Anonymity (ADR-0009): every single text cell and sheet name passes through filterText
// when non-nil, and no person/contact columns are ever emitted.
func ExportEastWide(tables []ExportTableData, filterText func(string) string) ([]byte, error) {
	safe := func(s string) string {
		s = strings.TrimSpace(s)
		if s == "" {
			return ""
		}
		if filterText != nil {
			s = strings.TrimSpace(filterText(s))
		}
		return s
	}

	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	if err := f.SetSheetName("Sheet1", catalogSheetName); err != nil {
		return nil, fmt.Errorf("rename catalog sheet: %w", err)
	}

	styles, err := createWideExportStyles(f)
	if err != nil {
		return nil, fmt.Errorf("create export styles: %w", err)
	}

	usedSheetNames := map[string]struct{}{
		catalogSheetName: {},
	}

	if err := renderCatalogSheet(f, tables, styles, safe); err != nil {
		return nil, fmt.Errorf("render catalog sheet: %w", err)
	}

	for i, tbl := range tables {
		rawName := safe(tbl.Name)
		if rawName == "" {
			rawName = safe(tbl.Code)
		}
		sheetName := UniqueExcelSheetName(rawName, i, usedSheetNames)
		if _, err := f.NewSheet(sheetName); err != nil {
			return nil, fmt.Errorf("create sheet %q: %w", sheetName, err)
		}
		if err := renderWideTableSheet(f, sheetName, &tbl, styles, safe); err != nil {
			return nil, fmt.Errorf("render table sheet %q: %w", sheetName, err)
		}
	}

	if idx, err := f.GetSheetIndex(catalogSheetName); err == nil && idx >= 0 {
		f.SetActiveSheet(idx)
	}

	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, fmt.Errorf("encode wide xlsx: %w", err)
	}
	return buf.Bytes(), nil
}

type wideExportStyles struct {
	titleBanner int
	catalogHdr  int
	stdGroupHdr int
	stdSubHdr   int
	stdScope    int
	segGroupHdr [2]int
	segScope    [2]int
	segSubHdr   [2]int
	dataCell    int
	dataCellCtr int
	numCell     int
}

func createWideExportStyles(f *excelize.File) (*wideExportStyles, error) {
	thinBorder := []excelize.Border{
		{Type: "left", Color: "D0D7DE", Style: 1},
		{Type: "right", Color: "D0D7DE", Style: 1},
		{Type: "top", Color: "D0D7DE", Style: 1},
		{Type: "bottom", Color: "D0D7DE", Style: 1},
	}

	newStyle := func(st *excelize.Style) (int, error) {
		return f.NewStyle(st)
	}

	var (
		s   wideExportStyles
		err error
	)
	s.titleBanner, err = newStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 13, Color: "1F2937"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"F3F4F6"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center", WrapText: true},
		Border:    thinBorder,
	})
	if err != nil {
		return nil, err
	}
	s.catalogHdr, err = newStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 11, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"1E3A5F"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
		Border:    thinBorder,
	})
	if err != nil {
		return nil, err
	}
	s.stdGroupHdr, err = newStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 11, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"1E3A5F"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
		Border:    thinBorder,
	})
	if err != nil {
		return nil, err
	}
	s.stdScope, err = newStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 10, Color: "1F2937"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"EBF1F6"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center", WrapText: true},
		Border:    thinBorder,
	})
	if err != nil {
		return nil, err
	}
	s.stdSubHdr, err = newStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "1E3A5F"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"D9E5F2"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
		Border:    thinBorder,
	})
	if err != nil {
		return nil, err
	}

	// Alternating segment palette (teal vs indigo) so adjacent 5-column blocks are visually distinct.
	segPalettes := [2]struct {
		hdrBG   string
		scopeBG string
		subBG   string
		subFG   string
	}{
		{hdrBG: "0F766E", scopeBG: "E6F4F1", subBG: "CCF0EA", subFG: "115E59"},
		{hdrBG: "3730A3", scopeBG: "EEF2FF", subBG: "E0E7FF", subFG: "312E81"},
	}
	for i, p := range segPalettes {
		s.segGroupHdr[i], err = newStyle(&excelize.Style{
			Font:      &excelize.Font{Bold: true, Size: 11, Color: "FFFFFF"},
			Fill:      excelize.Fill{Type: "pattern", Color: []string{p.hdrBG}, Pattern: 1},
			Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
			Border:    thinBorder,
		})
		if err != nil {
			return nil, err
		}
		s.segScope[i], err = newStyle(&excelize.Style{
			Font:      &excelize.Font{Size: 10, Color: "1F2937"},
			Fill:      excelize.Fill{Type: "pattern", Color: []string{p.scopeBG}, Pattern: 1},
			Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center", WrapText: true},
			Border:    thinBorder,
		})
		if err != nil {
			return nil, err
		}
		s.segSubHdr[i], err = newStyle(&excelize.Style{
			Font:      &excelize.Font{Bold: true, Size: 10, Color: p.subFG},
			Fill:      excelize.Fill{Type: "pattern", Color: []string{p.subBG}, Pattern: 1},
			Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
			Border:    thinBorder,
		})
		if err != nil {
			return nil, err
		}
	}

	s.dataCell, err = newStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 10, Color: "111827"},
		Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "top", WrapText: true},
		Border:    thinBorder,
	})
	if err != nil {
		return nil, err
	}
	s.dataCellCtr, err = newStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 10, Color: "111827"},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "top", WrapText: true},
		Border:    thinBorder,
	})
	if err != nil {
		return nil, err
	}
	s.numCell, err = newStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 10, Color: "111827"},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "top"},
		Border:    thinBorder,
	})
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func renderCatalogSheet(
	f *excelize.File,
	tables []ExportTableData,
	styles *wideExportStyles,
	safe func(string) string,
) error {
	headers := []string{"序号", "报送表编码", "报送表名称", "加载方式", "报送频度", "口径段数", "报送项数"}
	colWidths := make([]float64, len(headers))

	for c, h := range headers {
		cell := fmt.Sprintf("%s1", IndexToColLetter(c+1))
		if err := f.SetCellValue(catalogSheetName, cell, h); err != nil {
			return err
		}
		if err := f.SetCellStyle(catalogSheetName, cell, cell, styles.catalogHdr); err != nil {
			return err
		}
		colWidths[c] = estimateDisplayWidth(h)
	}
	_ = f.SetRowHeight(catalogSheetName, 1, 24)

	for i, tbl := range tables {
		row := i + 2
		vals := []any{
			i + 1,
			safe(tbl.Code),
			safe(tbl.Name),
			safe(tbl.LoadType),
			safe(tbl.Frequency),
			len(tbl.Segments),
			len(tbl.Items),
		}
		for c, v := range vals {
			cell := fmt.Sprintf("%s%d", IndexToColLetter(c+1), row)
			if err := f.SetCellValue(catalogSheetName, cell, v); err != nil {
				return err
			}
			styleID := styles.dataCell
			if c == 0 || c == 3 || c == 4 || c == 5 || c == 6 {
				styleID = styles.numCell
			}
			if err := f.SetCellStyle(catalogSheetName, cell, cell, styleID); err != nil {
				return err
			}
			if w := estimateDisplayWidth(fmt.Sprint(v)); w > colWidths[c] {
				colWidths[c] = w
			}
		}
	}

	for c, w := range colWidths {
		colLetter := IndexToColLetter(c + 1)
		_ = f.SetColWidth(catalogSheetName, colLetter, colLetter, clampColWidth(w+4, 10, 42))
	}

	return f.SetPanes(catalogSheetName, &excelize.Panes{
		Freeze:      true,
		YSplit:      1,
		TopLeftCell: "A2",
		ActivePane:  "bottomLeft",
	})
}

func renderWideTableSheet(
	f *excelize.File,
	sheetName string,
	tbl *ExportTableData,
	styles *wideExportStyles,
	safe func(string) string,
) error {
	totalCols := wideLeftColumnCount + len(tbl.Segments)*wideSegmentWidth
	colWidths := make([]float64, totalCols)

	// Row 1: Table title banner.
	titleParts := []string{}
	if name := safe(tbl.Name); name != "" {
		titleParts = append(titleParts, name)
	}
	if code := safe(tbl.Code); code != "" {
		titleParts = append(titleParts, fmt.Sprintf("(%s)", code))
	}
	if ver := safe(tbl.VersionLabel); ver != "" {
		titleParts = append(titleParts, ver)
	}
	if tbl.BankVersionNo > 0 {
		titleParts = append(titleParts, fmt.Sprintf("银行口径v%d", tbl.BankVersionNo))
	}
	if eff := safe(tbl.EffectiveFrom); eff != "" {
		titleParts = append(titleParts, fmt.Sprintf("生效日期:%s", eff))
	}
	title := strings.Join(titleParts, " ")
	lastColLetter := IndexToColLetter(totalCols)
	if err := f.SetCellValue(sheetName, "A1", title); err != nil {
		return err
	}
	if totalCols > 1 {
		if err := f.MergeCell(sheetName, "A1", fmt.Sprintf("%s1", lastColLetter)); err != nil {
			return err
		}
	}
	if err := f.SetCellStyle(sheetName, "A1", fmt.Sprintf("%s1", lastColLetter), styles.titleBanner); err != nil {
		return err
	}
	_ = f.SetRowHeight(sheetName, 1, 26)

	// Row 2 & Row 3: Left standard group header and table collection scope (A2:G2, A3:G3).
	if err := f.SetCellValue(sheetName, "A2", "监管标准口径"); err != nil {
		return err
	}
	if err := f.MergeCell(sheetName, "A2", "G2"); err != nil {
		return err
	}
	if err := f.SetCellStyle(sheetName, "A2", "G2", styles.stdGroupHdr); err != nil {
		return err
	}

	tableScopeText := formatScopeAndNotes(safe(tbl.CollectionScope), safe(tbl.RegulatorNotes))
	if err := f.SetCellValue(sheetName, "A3", tableScopeText); err != nil {
		return err
	}
	if err := f.MergeCell(sheetName, "A3", "G3"); err != nil {
		return err
	}
	if err := f.SetCellStyle(sheetName, "A3", "G3", styles.stdScope); err != nil {
		return err
	}

	// Row 4: Left standard column headers (A4:G4).
	leftHeaders := []string{"序号", "报送项名称", "报送项编码", "数据格式", "监管定义", "填报规则", "码值说明"}
	for c, h := range leftHeaders {
		cell := fmt.Sprintf("%s4", IndexToColLetter(c+1))
		if err := f.SetCellValue(sheetName, cell, h); err != nil {
			return err
		}
		if err := f.SetCellStyle(sheetName, cell, cell, styles.stdSubHdr); err != nil {
			return err
		}
		colWidths[c] = estimateDisplayWidth(h)
	}

	// Right columns (starting H): each Basis Segment occupies 5 columns.
	segSubHeaders := []string{"源系统", "界面/路径", "界面字段", "业务口径/映射规则", "备注/满足情况"}
	for si, seg := range tbl.Segments {
		startCol := wideLeftColumnCount + 1 + si*wideSegmentWidth
		endCol := startCol + wideSegmentWidth - 1
		startLetter := IndexToColLetter(startCol)
		endLetter := IndexToColLetter(endCol)
		paletteIdx := si % 2

		segTitle := safe(seg.Name)
		if segTitle == "" {
			segTitle = fmt.Sprintf("口径段%d", si+1)
		}
		hdrStart := fmt.Sprintf("%s2", startLetter)
		hdrEnd := fmt.Sprintf("%s2", endLetter)
		if err := f.SetCellValue(sheetName, hdrStart, segTitle); err != nil {
			return err
		}
		if err := f.MergeCell(sheetName, hdrStart, hdrEnd); err != nil {
			return err
		}
		if err := f.SetCellStyle(sheetName, hdrStart, hdrEnd, styles.segGroupHdr[paletteIdx]); err != nil {
			return err
		}

		segScopeText := formatSegmentScopeAndFilters(
			safe(seg.CollectionScope),
			safe(seg.Filters),
			safe(seg.BusinessRules),
		)
		scopeStart := fmt.Sprintf("%s3", startLetter)
		scopeEnd := fmt.Sprintf("%s3", endLetter)
		if err := f.SetCellValue(sheetName, scopeStart, segScopeText); err != nil {
			return err
		}
		if err := f.MergeCell(sheetName, scopeStart, scopeEnd); err != nil {
			return err
		}
		if err := f.SetCellStyle(sheetName, scopeStart, scopeEnd, styles.segScope[paletteIdx]); err != nil {
			return err
		}

		for offset, sh := range segSubHeaders {
			colIdx := startCol + offset
			cell := fmt.Sprintf("%s4", IndexToColLetter(colIdx))
			if err := f.SetCellValue(sheetName, cell, sh); err != nil {
				return err
			}
			if err := f.SetCellStyle(sheetName, cell, cell, styles.segSubHdr[paletteIdx]); err != nil {
				return err
			}
			colWidths[colIdx-1] = estimateDisplayWidth(sh)
		}
	}
	_ = f.SetRowHeight(sheetName, 2, 24)
	_ = f.SetRowHeight(sheetName, 3, 30)
	_ = f.SetRowHeight(sheetName, 4, 22)

	// Index mappings for O(1) lookup by (segment, item).
	mappingIndex := buildExportMappingIndex(tbl.Mappings)

	// Row 5+: Reporting Item rows and per-segment Item Mappings.
	for ii, item := range tbl.Items {
		row := ii + 5
		seqNum := item.Seq
		if seqNum <= 0 {
			seqNum = ii + 1
		}
		fillingRule := safe(item.FillingRule)
		if formula := safe(item.Formula); formula != "" {
			if fillingRule == "" {
				fillingRule = "公式：" + formula
			} else if !strings.Contains(fillingRule, formula) {
				fillingRule = fillingRule + "\n公式：" + formula
			}
		}

		leftVals := []any{
			seqNum,
			safe(item.Name),
			safe(item.Code),
			safe(item.DataFormat),
			safe(item.Definition),
			fillingRule,
			safe(item.CodeValues),
		}
		for c, v := range leftVals {
			cell := fmt.Sprintf("%s%d", IndexToColLetter(c+1), row)
			if err := f.SetCellValue(sheetName, cell, v); err != nil {
				return err
			}
			styleID := styles.dataCell
			if c == 0 {
				styleID = styles.numCell
			} else if c == 3 {
				styleID = styles.dataCellCtr
			}
			if err := f.SetCellStyle(sheetName, cell, cell, styleID); err != nil {
				return err
			}
			if w := estimateDisplayWidth(fmt.Sprint(v)); w > colWidths[c] {
				colWidths[c] = w
			}
		}

		for si, seg := range tbl.Segments {
			startCol := wideLeftColumnCount + 1 + si*wideSegmentWidth
			m, ok := mappingIndex.lookup(seg, si+1, item, seqNum)
			var segVals [wideSegmentWidth]string
			if ok {
				segVals[0] = safe(m.SourceSystem)
				segVals[1] = safe(m.Screen)
				segVals[2] = safe(m.ScreenField)
				segVals[3] = formatExportBusinessRule(m, safe)
				segVals[4] = formatExportRemarksAndSatisfaction(m, safe)
			}
			for offset, val := range segVals {
				colIdx := startCol + offset
				cell := fmt.Sprintf("%s%d", IndexToColLetter(colIdx), row)
				if val != "" {
					if err := f.SetCellValue(sheetName, cell, val); err != nil {
						return err
					}
				}
				if err := f.SetCellStyle(sheetName, cell, cell, styles.dataCell); err != nil {
					return err
				}
				if w := estimateDisplayWidth(val); w > colWidths[colIdx-1] {
					colWidths[colIdx-1] = w
				}
			}
		}
	}

	// Set auto-sized clamped column widths.
	for c, w := range colWidths {
		colLetter := IndexToColLetter(c + 1)
		minW, maxW := 12.0, 40.0
		if c == 0 {
			minW, maxW = 8.0, 12.0
		}
		_ = f.SetColWidth(sheetName, colLetter, colLetter, clampColWidth(w+4, minW, maxW))
	}

	// Freeze left standard columns (A-G) and top 4 header rows (1-4).
	return f.SetPanes(sheetName, &excelize.Panes{
		Freeze:      true,
		XSplit:      wideLeftColumnCount,
		YSplit:      4,
		TopLeftCell: "H5",
		ActivePane:  "bottomRight",
	})
}

type exportMappingIndex struct {
	byID      map[string]ExportMappingData
	bySeq     map[string]ExportMappingData
	bySeqCode map[string]ExportMappingData
}

func buildExportMappingIndex(mappings []ExportMappingData) exportMappingIndex {
	idx := exportMappingIndex{
		byID:      make(map[string]ExportMappingData, len(mappings)),
		bySeq:     make(map[string]ExportMappingData, len(mappings)),
		bySeqCode: make(map[string]ExportMappingData, len(mappings)),
	}
	for _, m := range mappings {
		if m.SegmentID != "" && m.ItemID != "" {
			idx.byID[m.SegmentID+"\x00"+m.ItemID] = m
		}
		if m.SegmentSeq > 0 && m.ItemSeq > 0 {
			idx.bySeq[fmt.Sprintf("%d:%d", m.SegmentSeq, m.ItemSeq)] = m
		}
		if m.SegmentSeq > 0 && m.ItemCode != "" {
			idx.bySeqCode[fmt.Sprintf("%d:%s", m.SegmentSeq, normalizeMatchKey(m.ItemCode))] = m
		}
	}
	return idx
}

func (idx exportMappingIndex) lookup(
	seg ExportSegmentData,
	fallbackSegSeq int,
	item ExportItemData,
	fallbackItemSeq int,
) (ExportMappingData, bool) {
	if seg.ID != "" && item.ID != "" {
		if m, ok := idx.byID[seg.ID+"\x00"+item.ID]; ok {
			return m, true
		}
	}
	segSeq := seg.Seq
	if segSeq <= 0 {
		segSeq = fallbackSegSeq
	}
	itemSeq := item.Seq
	if itemSeq <= 0 {
		itemSeq = fallbackItemSeq
	}
	if m, ok := idx.bySeq[fmt.Sprintf("%d:%d", segSeq, itemSeq)]; ok {
		return m, true
	}
	if code := normalizeMatchKey(item.Code); code != "" {
		if m, ok := idx.bySeqCode[fmt.Sprintf("%d:%s", segSeq, code)]; ok {
			return m, true
		}
	}
	return ExportMappingData{}, false
}

func formatScopeAndNotes(scope, notes string) string {
	var parts []string
	if scope != "" {
		parts = append(parts, "采集范围："+scope)
	}
	if notes != "" {
		parts = append(parts, "监管说明："+notes)
	}
	return strings.Join(parts, "；")
}

func formatSegmentScopeAndFilters(scope, filters, rules string) string {
	var parts []string
	if scope != "" {
		parts = append(parts, "采集范围："+scope)
	}
	if filters != "" {
		parts = append(parts, "过滤条件："+filters)
	}
	if rules != "" {
		parts = append(parts, "业务规则："+rules)
	}
	return strings.Join(parts, "；")
}

func formatExportBusinessRule(m ExportMappingData, safe func(string) string) string {
	var parts []string
	if rule := safe(m.BusinessRule); rule != "" {
		parts = append(parts, rule)
	}
	if expr := safe(m.Expression); expr != "" && !strings.Contains(strings.Join(parts, "\n"), expr) {
		parts = append(parts, "表达式："+expr)
	}
	if measure := safe(m.Measure); measure != "" {
		parts = append(parts, "统计值："+measure)
	}
	if dim := safe(m.DimensionFilter); dim != "" {
		parts = append(parts, "维度条件："+dim)
	}
	return strings.Join(parts, "\n")
}

func formatExportRemarksAndSatisfaction(m ExportMappingData, safe func(string) string) string {
	var parts []string
	if sat := formatSatisfactionLabel(m.Satisfaction); sat != "" {
		if note := safe(m.SatisfactionNote); note != "" {
			parts = append(parts, fmt.Sprintf("[%s] %s", sat, note))
		} else {
			parts = append(parts, fmt.Sprintf("[%s]", sat))
		}
	} else if note := safe(m.SatisfactionNote); note != "" {
		parts = append(parts, note)
	}
	if rem := safe(m.Remarks); rem != "" {
		parts = append(parts, rem)
	}
	if q := safe(m.OpenQuestion); q != "" {
		parts = append(parts, "待确认："+q)
	}
	return strings.Join(parts, "\n")
}

func formatSatisfactionLabel(sat string) string {
	switch strings.ToLower(strings.TrimSpace(sat)) {
	case "full":
		return "完全满足"
	case "partial":
		return "部分满足"
	case "none":
		return "不满足"
	case "pending":
		return "待确认"
	default:
		return ""
	}
}

func estimateDisplayWidth(s string) float64 {
	maxLine := 0.0
	for _, line := range strings.Split(s, "\n") {
		w := 0.0
		for _, r := range line {
			if utf8.RuneLen(r) > 1 {
				w += 2.0
			} else {
				w += 1.0
			}
		}
		if w > maxLine {
			maxLine = w
		}
	}
	return maxLine
}

func clampColWidth(w, minW, maxW float64) float64 {
	if w < minW {
		return minW
	}
	if w > maxW {
		return maxW
	}
	return w
}
