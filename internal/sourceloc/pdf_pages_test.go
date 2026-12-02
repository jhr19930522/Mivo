package sourceloc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestExtractPDFPageTextsReconstructsPerPageTextFromPDFBlocks(t *testing.T) {
	pdfMD := "封面标题\n副标题\n\n第二页第一段内容\n第二页第二段内容\n\n第三页总结报告"
	p2 := runeIndex(pdfMD, "第二页第一段内容")
	p2b := runeIndex(pdfMD, "第二页第二段内容")
	p3 := runeIndex(pdfMD, "第三页总结报告")
	blocks := []types.SourceBlock{
		{Start: 0, End: p2, Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 1, Mapping: "exact"}},
		{Start: p2, End: p2b, Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 2, Mapping: "exact"}},
		{Start: p2b, End: p3, Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 2, Mapping: "exact"}},
		{Start: p3, End: len([]rune(pdfMD)), Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 3, Mapping: "exact"}},
	}

	pages := ExtractPDFPageTexts(pdfMD, blocks)
	require.Len(t, pages, 3)
	assert.Equal(t, 1, pages[0].Page)
	assert.Contains(t, pages[0].Text, "封面标题")
	assert.Equal(t, 2, pages[1].Page)
	assert.Contains(t, pages[1].Text, "第二页第一段内容")
	assert.Contains(t, pages[1].Text, "第二页第二段内容")
	assert.Equal(t, 3, pages[2].Page)
	assert.Contains(t, pages[2].Text, "第三页总结报告")
}

func TestAlignMarkdownToPDFPagesMapsWordParagraphsAcrossLineWraps(t *testing.T) {
	// Word markdown uses markdown formatting (**bold**, headings) while LibreOffice
	// preview PDF wraps long Chinese lines across multiple visual lines.
	wordMD := "# 觅知一期技术架构方案\n\n" +
		"**核心目标**：实现企业级知识工作台的毫秒级拼音检索与正文混合检索。\n\n" +
		"第三章详细说明了统一 PDF 预览管线与搜索命中高亮锚定的设计细节。\n\n" +
		"附录：本地 RTX 5060 显存预算控制策略。"

	pages := []PDFPageText{
		{Page: 1, Text: "觅知一期技术架构方案\n核心目标：实现企业级知识工作台的毫秒级\n拼音检索与正文混合检索。"},
		{Page: 2, Text: "第三章详细说明了统一 PDF 预览管线与\n搜索命中高亮锚定的设计细节。"},
		{Page: 3, Text: "附录：本地 RTX 5060 显存预算控制策略。"},
	}

	blocks := AlignMarkdownToPDFPages(wordMD, pages)
	require.Len(t, blocks, 4)

	idx := NewIndex(wordMD, blocks)
	require.NotNil(t, idx)

	// Paragraph 1 & 2 land on page 1
	p2Start := runeIndex(wordMD, "**核心目标**")
	p2End := runeIndex(wordMD, "第三章详细说明")
	locsP1 := idx.Locators(p2Start, p2End)
	require.Len(t, locsP1, 1)
	assert.Equal(t, types.SourceLocatorPDF, locsP1[0].Type)
	assert.Equal(t, "exact", locsP1[0].Mapping)
	assert.Equal(t, 1, locsP1[0].Page)
	assert.Contains(t, locsP1[0].Quote, "核心目标")

	// Paragraph 3 lands on page 2
	p3Start := runeIndex(wordMD, "第三章详细说明")
	p3End := runeIndex(wordMD, "附录：")
	locsP2 := idx.Locators(p3Start, p3End)
	require.Len(t, locsP2, 1)
	assert.Equal(t, 2, locsP2[0].Page)
	assert.Equal(t, "exact", locsP2[0].Mapping)

	// Paragraph 4 lands on page 3
	p4Start := runeIndex(wordMD, "附录：")
	locsP3 := idx.Locators(p4Start, len([]rune(wordMD)))
	require.Len(t, locsP3, 1)
	assert.Equal(t, 3, locsP3[0].Page)
}

func TestAlignMarkdownToPDFPagesDisambiguatesRepeatedParagraphsInOrder(t *testing.T) {
	md := "第一页导言内容。\n\n保密条款：仅限内部使用。\n\n第二页主体设计方案。\n\n保密条款：仅限内部使用。\n\n第三页验收结论。"
	pages := []PDFPageText{
		{Page: 1, Text: "第一页导言内容。\n保密条款：仅限内部使用。"},
		{Page: 2, Text: "第二页主体设计方案。"},
		{Page: 3, Text: "保密条款：仅限内部使用。\n第三页验收结论。"},
	}

	blocks := AlignMarkdownToPDFPages(md, pages)
	require.Len(t, blocks, 5)
	assert.Equal(t, 1, blocks[0].Locator.Page)
	assert.Equal(t, 1, blocks[1].Locator.Page)
	assert.Equal(t, 2, blocks[2].Locator.Page)
	assert.Equal(t, 3, blocks[3].Locator.Page)
	assert.Equal(t, 3, blocks[4].Locator.Page)
}

func TestConvertSlideBlocksToPDFMapsSlidesOneToOne(t *testing.T) {
	slideBlocks := []types.SourceBlock{
		{Start: 0, End: 10, Locator: types.SourceLocator{Type: types.SourceLocatorSlide, Slide: 1, Mapping: "exact"}},
		{Start: 12, End: 25, Locator: types.SourceLocator{Type: types.SourceLocatorSlide, Slide: 4}},
	}
	pdfBlocks := ConvertSlideBlocksToPDF(slideBlocks)
	require.Len(t, pdfBlocks, 2)
	assert.Equal(t, types.SourceLocatorPDF, pdfBlocks[0].Locator.Type)
	assert.Equal(t, 1, pdfBlocks[0].Locator.Page)
	assert.Equal(t, 1, pdfBlocks[0].Locator.Slide)
	assert.Equal(t, "exact", pdfBlocks[0].Locator.Mapping)
	assert.Equal(t, types.SourceLocatorPDF, pdfBlocks[1].Locator.Type)
	assert.Equal(t, 4, pdfBlocks[1].Locator.Page)
	assert.Equal(t, "exact", pdfBlocks[1].Locator.Mapping)
}

func TestNormalizeVerifiedSourceBlocksFillsExactMappingForSheetLocators(t *testing.T) {
	blocks := []types.SourceBlock{
		{Start: 0, End: 10, Locator: types.SourceLocator{Type: types.SourceLocatorSheet, Sheet: "预算表", RowStart: 2, RowEnd: 2}},
		{Start: 10, End: 20, Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 3}},
	}
	NormalizeVerifiedSourceBlocks(blocks)
	assert.Equal(t, "exact", blocks[0].Locator.Mapping)
	assert.Equal(t, "", blocks[1].Locator.Mapping, "legacy PDF locators without mapping stay untouched")
}
