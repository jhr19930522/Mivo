package basisimport

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

func buildLargeSyntheticOneTableWorkbook(t *testing.T, dataSheetCount int) *excelize.File {
	t.Helper()
	f := excelize.NewFile()
	t.Cleanup(func() { _ = f.Close() })

	// 1. Metadata sheet: 版本记录
	require.NoError(t, f.SetSheetName("Sheet1", "版本记录"))
	require.NoError(t, f.SetCellValue("版本记录", "A1", "日期"))
	require.NoError(t, f.SetCellValue("版本记录", "B1", "版本"))
	require.NoError(t, f.SetCellValue("版本记录", "C1", "变更内容"))
	require.NoError(t, f.SetCellValue("版本记录", "A2", "2026-01-01"))
	require.NoError(t, f.SetCellValue("版本记录", "B2", "v1.0"))
	require.NoError(t, f.SetCellValue("版本记录", "C2", "初始化版本"))

	// 2. Metadata sheet: 需求分工表
	_, err := f.NewSheet("需求分工表")
	require.NoError(t, err)
	require.NoError(t, f.SetCellValue("需求分工表", "A1", "表名"))
	require.NoError(t, f.SetCellValue("需求分工表", "B1", "表编码"))
	require.NoError(t, f.SetCellValue("需求分工表", "C1", "加载方式"))

	// 3. Data sheets with varying segment counts (1..13) sharing the same wide EAST/一表通 layout.
	for i := 1; i <= dataSheetCount; i++ {
		sheetName := fmt.Sprintf("T_%d_业务明细表%d", i, i)
		_, err := f.NewSheet(sheetName)
		require.NoError(t, err)

		require.NoError(t, f.SetCellValue("需求分工表", fmt.Sprintf("A%d", i+1), sheetName))
		require.NoError(t, f.SetCellValue("需求分工表", fmt.Sprintf("B%d", i+1), fmt.Sprintf("T_%03d", i)))
		require.NoError(t, f.SetCellValue("需求分工表", fmt.Sprintf("C%d", i+1), "全量"))

		// Row 1 banner, Row 2 segment names, Row 3 scopes, Row 5 header, Row 6+ items.
		require.NoError(t, f.SetCellValue(sheetName, "A1", sheetName))
		require.NoError(t, f.SetCellValue(sheetName, "B3", fmt.Sprintf("采集范围_%d", i)))

		stdHeaders := []string{"序号", "报送项名称", "报送项编码", "数据格式", "监管定义", "填报规则", "码值说明"}
		for c, h := range stdHeaders {
			require.NoError(t, f.SetCellValue(sheetName, fmt.Sprintf("%s5", IndexToColLetter(c+1)), h))
		}

		// Vary segment counts: 1 segment, 2 segments, 3 segments, ..., up to 13 segments.
		segCount := 1 + (i % 5)
		if i == 2 {
			segCount = 13 // emulate 对公信贷分户账 with 13 segments
		}
		if i == dataSheetCount {
			// Last sheet is an empty template (no data rows below header) to verify safe reconciliation.
			segCount = 1
		}

		for s := 0; s < segCount; s++ {
			startCol := 8 + s*5 // H=8
			endCol := startCol + 4
			require.NoError(t, f.MergeCell(sheetName, fmt.Sprintf("%s2", IndexToColLetter(startCol)), fmt.Sprintf("%s2", IndexToColLetter(endCol))))
			require.NoError(t, f.SetCellValue(sheetName, fmt.Sprintf("%s2", IndexToColLetter(startCol)), fmt.Sprintf("业务口径段%d", s+1)))
			require.NoError(t, f.MergeCell(sheetName, fmt.Sprintf("%s3", IndexToColLetter(startCol)), fmt.Sprintf("%s3", IndexToColLetter(endCol))))
			require.NoError(t, f.SetCellValue(sheetName, fmt.Sprintf("%s3", IndexToColLetter(startCol)), fmt.Sprintf("范围%d", s+1)))

			segHeaders := []string{"源系统", "界面", "界面字段", "业务规则", "备注"}
			for off, sh := range segHeaders {
				require.NoError(t, f.SetCellValue(sheetName, fmt.Sprintf("%s5", IndexToColLetter(startCol+off)), sh))
			}
		}

		if i == dataSheetCount {
			continue // leave empty below row 5
		}

		for item := 1; item <= 4; item++ {
			r := 5 + item
			require.NoError(t, f.SetCellValue(sheetName, fmt.Sprintf("A%d", r), item))
			require.NoError(t, f.SetCellValue(sheetName, fmt.Sprintf("B%d", r), fmt.Sprintf("字段%d", item)))
			require.NoError(t, f.SetCellValue(sheetName, fmt.Sprintf("C%d", r), fmt.Sprintf("F_%02d", item)))
			require.NoError(t, f.SetCellValue(sheetName, fmt.Sprintf("D%d", r), "C32"))
			require.NoError(t, f.SetCellValue(sheetName, fmt.Sprintf("E%d", r), "监管标准定义"))
			require.NoError(t, f.SetCellValue(sheetName, fmt.Sprintf("F%d", r), "按制度填报"))
			for s := 0; s < segCount; s++ {
				startCol := 8 + s*5
				require.NoError(t, f.SetCellValue(sheetName, fmt.Sprintf("%s%d", IndexToColLetter(startCol), r), "核心系统"))
				require.NoError(t, f.SetCellValue(sheetName, fmt.Sprintf("%s%d", IndexToColLetter(startCol+3), r), fmt.Sprintf("规则_T%d_S%d_I%d", i, s+1, item)))
			}
		}
	}
	return f
}

func TestSheetStructureGroupsAndExpandOnLargeMultiSheetWorkbook(t *testing.T) {
	f := buildLargeSyntheticOneTableWorkbook(t, 78) // 80 total sheets (2 metadata + 78 data sheets, 1..13 segments)
	sketch, err := SniffWorkbook(f, SniffOptions{})
	require.NoError(t, err)
	require.Len(t, sketch.Sheets, 80)

	groups := SheetStructureGroups(sketch)
	// 2 standalone metadata sheets ("版本记录", "需求分工表") + 1 unified wide-table group for all 78 data sheets!
	require.LessOrEqual(t, len(groups), 4, "80-sheet workbook should collapse to <=4 structural groups, got %d", len(groups))

	var dataGroup *SheetStructureGroup
	for i := range groups {
		if len(groups[i].Members) > 10 {
			dataGroup = &groups[i]
			break
		}
	}
	require.NotNil(t, dataGroup, "expected a unified structural group covering the 78 wide data sheets")
	require.Equal(t, 78, len(dataGroup.Members))
	require.Equal(t, 5, dataGroup.RepeatBlockWidth)
	require.Equal(t, 7, dataGroup.RepeatStartCol) // 0-based col H = 7

	allNames := make([]string, len(sketch.Sheets))
	for i, s := range sketch.Sheets {
		allNames[i] = s.Name
	}
	batches := BatchSheetGroups(groups, DefaultMaxGroupsPerBatch, DefaultMaxCharsPerBatch, PromptRenderOptions{})
	require.Len(t, batches, 1, "all 3 groups must fit in a single compact LLM batch")

	prompt := RenderGroupedSketchForPrompt(batches[0], allNames, PromptRenderOptions{})
	require.Less(t, len(prompt), 20000, "compact grouped prompt for 80 sheets must stay well under 20KB, got %d chars", len(prompt))
	require.Contains(t, prompt, `<workbook_sheets total="80">`)
	require.Contains(t, prompt, `group_members="78"`)

	// Simulate Labeling Model returning plans ONLY for the 3 representative sheets.
	llmPlan := &ExtractionPlan{
		SystemCode:   SystemCodeOneTable,
		VersionLabel: "一表通2.2",
		Catalog: &CatalogPlan{
			Sheet:     "需求分工表",
			HeaderRow: 1,
			FirstRow:  2,
			Columns: CatalogColumns{
				TableName: "A",
				TableCode: "B",
				LoadType:  "C",
			},
		},
		Sheets: []SheetPlan{
			{Sheet: "版本记录", Layout: LayoutIgnore},
			{Sheet: "需求分工表", Layout: LayoutIgnore},
			{
				Sheet:  dataGroup.Representative.Name,
				Layout: LayoutColumnBlockSegments,
				Table:  TablePlan{NameFrom: TableNameFromSheetName, ScopeCell: "B3"},
				Items: ItemPlan{
					HeaderRow: 5,
					FirstRow:  6,
					Columns: ItemColumns{
						Name:        "B",
						Code:        "C",
						Format:      "D",
						Definition:  "E",
						FillingRule: "F",
						CodeValues:  "G",
					},
				},
				Segments: &SegmentPlan{
					NameRow:    2,
					ScopeRow:   3,
					StartCol:   "H",
					BlockWidth: 5,
					BlockColumns: map[string]int{
						"source_system": 0,
						"screen":        1,
						"screen_field":  2,
						"business_rule": 3,
						"remarks":       4,
					},
				},
			},
		},
	}

	expanded := ExpandGroupedPlan(llmPlan, groups, sketch)
	require.Len(t, expanded.Sheets, 80)
	require.NoError(t, ValidatePlan(expanded, sketch))

	// Empty trailing template sheet (sheet #78) must be downgraded safely to ignore.
	lastSheetPlan := expanded.Sheets[len(expanded.Sheets)-1]
	require.Equal(t, "T_78_业务明细表78", lastSheetPlan.Sheet)
	require.Equal(t, LayoutIgnore, lastSheetPlan.Layout)

	// Deterministic execution extracts all 77 populated tables (including the 13-segment table!).
	res, err := ExecutePlan(f, expanded, ExecuteOptions{})
	require.NoError(t, err)
	require.Equal(t, 77, len(res.Tables))
	var found13Seg bool
	for _, tbl := range res.Tables {
		if tbl.Name == "T_2_业务明细表2" {
			found13Seg = true
			require.Len(t, tbl.Segments, 13)
			require.Equal(t, "T_002", tbl.Code)
		}
	}
	require.True(t, found13Seg, "13-segment sheet T_2_业务明细表2 must extract all 13 segments")
}

func TestBatchSheetGroupsAndMergeBatchPlans(t *testing.T) {
	// Build 20 distinct layouts so batching must split across multiple LLM calls.
	sketch := &WorkbookSketch{Sheets: make([]SheetSketch, 0, 20)}
	for i := 1; i <= 20; i++ {
		sketch.Sheets = append(sketch.Sheets, SheetSketch{
			Name:      fmt.Sprintf("UniqueSheet_%02d", i),
			TotalRows: 10,
			TotalCols: 4,
			Rows: [][]string{
				{fmt.Sprintf("独特编码_%d", i), "报送项名称", "口径说明", "备注"},
				{"C1", "项1", strings.Repeat("说明", 10), "无"},
			},
		})
	}
	groups := SheetStructureGroups(sketch)
	require.Len(t, groups, 20)

	batches := BatchSheetGroups(groups, 8, DefaultMaxCharsPerBatch, PromptRenderOptions{})
	require.Len(t, batches, 3)
	require.Len(t, batches[0], 8)
	require.Len(t, batches[1], 8)
	require.Len(t, batches[2], 4)

	var partPlans []*ExtractionPlan
	for bi, batch := range batches {
		p := &ExtractionPlan{
			SystemCode:   SystemCode1104,
			VersionLabel: "1104-2026",
		}
		if bi > 0 {
			p.SystemCode = "" // subsequent batches may omit system_code
		}
		for _, g := range batch {
			p.Sheets = append(p.Sheets, SheetPlan{
				Sheet:  g.Representative.Name,
				Layout: LayoutSingleSegment,
				Items: ItemPlan{
					HeaderRow: 1,
					FirstRow:  2,
					Columns:   ItemColumns{Code: "A", Name: "B"},
				},
				Segments: &SegmentPlan{
					DefaultName:    "默认",
					MappingColumns: map[string]string{"business_rule": "C"},
				},
			})
		}
		partPlans = append(partPlans, p)
	}

	merged := MergeBatchPlans(partPlans)
	require.Equal(t, SystemCode1104, merged.SystemCode)
	require.Equal(t, "1104-2026", merged.VersionLabel)
	require.Len(t, merged.Sheets, 20)

	expanded := ExpandGroupedPlan(merged, groups, sketch)
	require.Len(t, expanded.Sheets, 20)
	require.NoError(t, ValidatePlan(expanded, sketch))
}

func TestExecutePlanSkipsMergedFootnoteBannerRows(t *testing.T) {
	f := excelize.NewFile()
	t.Cleanup(func() { _ = f.Close() })
	sheet := "表7.7投资交易"
	require.NoError(t, f.SetSheetName("Sheet1", sheet))
	require.NoError(t, f.SetCellValue(sheet, "A1", "序号"))
	require.NoError(t, f.SetCellValue(sheet, "B1", "报送项名称"))
	require.NoError(t, f.SetCellValue(sheet, "C1", "报送项编码"))
	require.NoError(t, f.SetCellValue(sheet, "D1", "数据格式"))
	require.NoError(t, f.SetCellValue(sheet, "A2", 1))
	require.NoError(t, f.SetCellValue(sheet, "B2", "债券类型"))
	require.NoError(t, f.SetCellValue(sheet, "C2", "ZQLX"))
	require.NoError(t, f.SetCellValue(sheet, "D2", "C10"))

	// Full-width merged footnote row below items (like real 一表通 "监管枚举值范围：...").
	longNote := "监管枚举值范围：" + strings.Repeat("国债、地方政府债、政策性金融债、", 8)
	require.NoError(t, f.MergeCell(sheet, "A3", "D3"))
	require.NoError(t, f.SetCellValue(sheet, "A3", longNote))

	plan := &ExtractionPlan{
		SystemCode:   SystemCodeOneTable,
		VersionLabel: "一表通2.0",
		Sheets: []SheetPlan{
			{
				Sheet:  sheet,
				Layout: LayoutStandardOnly,
				Table:  TablePlan{NameFrom: TableNameFromSheetName},
				Items: ItemPlan{
					HeaderRow: 1,
					FirstRow:  2,
					Columns:   ItemColumns{Name: "B", Code: "C", Format: "D"},
				},
			},
		},
	}

	res, err := ExecutePlan(f, plan, ExecuteOptions{})
	require.NoError(t, err)
	require.Len(t, res.Tables, 1)
	require.Len(t, res.Tables[0].Items, 1, "merged footnote row must not become a ReportingItem")
	require.Equal(t, "ZQLX", res.Tables[0].Items[0].Code)
}
