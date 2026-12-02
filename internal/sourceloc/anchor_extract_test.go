package sourceloc

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestTextBlocksPersistExactLineAndCharAnchors(t *testing.T) {
	content := "# 标题\n\n第一段第一行\n第一段第二行\n\n\n第二段"
	blocks := TextBlocks(content)
	require.Len(t, blocks, 3)

	assert.Equal(t, "exact", blocks[0].Locator.Mapping)
	assert.Equal(t, 1, blocks[0].Locator.LineStart)
	assert.Equal(t, 1, blocks[0].Locator.LineEnd)

	assert.Equal(t, 3, blocks[1].Locator.LineStart)
	assert.Equal(t, 4, blocks[1].Locator.LineEnd)

	assert.Equal(t, 7, blocks[2].Locator.LineStart)
	assert.Equal(t, 7, blocks[2].Locator.LineEnd)
}

func TestIndexLocatorsNarrowsLineAndCharAnchorsInsideCodeBlock(t *testing.T) {
	code := strings.Join([]string{
		"package auth",
		"import \"context\"",
		"func CheckSpaceRole(ctx context.Context) bool {",
		"\trole := ctx.Value(\"role\")",
		"\tif role == \"space_admin\" {",
		"\t\treturn true",
		"\t}",
		"\treturn false",
		"}",
	}, "\n")

	blocks := TextBlocks(code)
	require.Len(t, blocks, 1, "contiguous code without blank lines forms one text block")
	assert.Equal(t, 1, blocks[0].Locator.LineStart)
	assert.Equal(t, 9, blocks[0].Locator.LineEnd)

	idx := NewIndex(code, blocks)
	require.NotNil(t, idx)

	// Chunk 1: lines 1..4
	c1End := runeIndex(code, "\tif role")
	locs1 := idx.Locators(0, c1End)
	require.Len(t, locs1, 1)
	assert.Equal(t, types.SourceLocatorText, locs1[0].Type)
	assert.Equal(t, "exact", locs1[0].Mapping)
	assert.Equal(t, 1, locs1[0].LineStart)
	assert.Equal(t, 4, locs1[0].LineEnd)
	assert.Equal(t, 0, locs1[0].Start)
	assert.Equal(t, c1End, locs1[0].End)

	// Chunk 2: lines 5..9
	c2Start := c1End
	c2End := len([]rune(code))
	locs2 := idx.Locators(c2Start, c2End)
	require.Len(t, locs2, 1)
	assert.Equal(t, 5, locs2[0].LineStart)
	assert.Equal(t, 9, locs2[0].LineEnd)
	assert.Equal(t, c2Start, locs2[0].Start)
	assert.Equal(t, c2End, locs2[0].End)
	assert.Contains(t, locs2[0].Quote, "space_admin")

	// Folding adjacent text paragraphs preserves full min(line_start)..max(line_end).
	md := "第一行\n\n第三行\n第四行"
	mdIdx := NewIndex(md, TextBlocks(md))
	folded := mdIdx.Locators(0, len([]rune(md)))
	require.Len(t, folded, 1)
	assert.Equal(t, 1, folded[0].LineStart)
	assert.Equal(t, 4, folded[0].LineEnd)
}

func TestPassThroughTextBlocksSupportsMarkdownTxtAndCodeExtensions(t *testing.T) {
	sample := "line 1: alpha\nline 2: beta\n\nline 4: gamma"
	for _, ext := range []string{"md", "markdown", "txt", "text", "go", "py", "ts", "tsx", "js", "yaml", "yml", "sql", "sh", "rs", "java", "css", "html", "xml", "toml", "ini", "log"} {
		t.Run(ext, func(t *testing.T) {
			assert.True(t, SupportsPassThroughText(ext), "extension %s should support pass-through text anchors", ext)
			blocks := PassThroughTextBlocks(ext, []byte(sample), sample)
			require.Len(t, blocks, 2)
			assert.Equal(t, types.SourceLocatorText, blocks[0].Locator.Type)
			assert.Equal(t, "exact", blocks[0].Locator.Mapping)
			assert.Equal(t, 1, blocks[0].Locator.LineStart)
			assert.Equal(t, 2, blocks[0].Locator.LineEnd)
			assert.Equal(t, 4, blocks[1].Locator.LineStart)
			assert.Equal(t, 4, blocks[1].Locator.LineEnd)
		})
	}

	// CRLF raw source normalized to LF by parser still produces accurate line anchors.
	crlfRaw := []byte("line 1: alpha\r\nline 2: beta\r\n\r\nline 4: gamma")
	lfBlocks := PassThroughTextBlocks("ts", crlfRaw, sample)
	require.Len(t, lfBlocks, 2)
	assert.Equal(t, 1, lfBlocks[0].Locator.LineStart)
	assert.Equal(t, 2, lfBlocks[0].Locator.LineEnd)
	assert.Equal(t, 4, lfBlocks[1].Locator.LineStart)
	assert.Equal(t, 4, lfBlocks[1].Locator.LineEnd)

	// UTF-8 BOM shifts block offsets while keeping locator offsets relative to post-BOM text.
	withBOM := "\ufeff第一段\n\n第三行"
	bomBlocks := PassThroughTextBlocks("txt", []byte(withBOM), withBOM)
	require.Len(t, bomBlocks, 2)
	assert.Equal(t, 1, bomBlocks[0].Start)
	assert.Equal(t, 0, bomBlocks[0].Locator.Start)
	assert.Equal(t, 1, bomBlocks[0].Locator.LineStart)
	assert.Equal(t, 3, bomBlocks[1].Locator.LineStart)

	// Rewritten parser content or binary/office formats do not receive pass-through text blocks.
	assert.Nil(t, PassThroughTextBlocks("go", []byte(sample), "rewritten output"))
	assert.False(t, SupportsPassThroughText("pdf"))
	assert.False(t, SupportsPassThroughText("docx"))
	assert.Nil(t, PassThroughTextBlocks("pdf", []byte(sample), sample))
}
