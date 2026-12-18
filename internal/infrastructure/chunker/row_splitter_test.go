package chunker

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func assertChunkOffsetsExact(t *testing.T, text string, chunks []Chunk) {
	t.Helper()
	runes := []rune(text)
	for i, c := range chunks {
		if c.Seq != i {
			t.Errorf("chunk[%d].Seq = %d, want %d", i, c.Seq, i)
		}
		if c.Start < 0 || c.End < c.Start || c.End > len(runes) {
			t.Fatalf("chunk[%d] offsets [%d,%d) out of range [0,%d)", i, c.Start, c.End, len(runes))
		}
		if gotLen := utf8.RuneCountInString(c.Content); c.End-c.Start != gotLen {
			t.Errorf("chunk[%d] End-Start=%d != runeCount(Content)=%d", i, c.End-c.Start, gotLen)
		}
		if gotSlice := string(runes[c.Start:c.End]); gotSlice != c.Content {
			t.Errorf("chunk[%d] runes[%d:%d]=%q != Content=%q", i, c.Start, c.End, gotSlice, c.Content)
		}
	}
}

func TestSplitByRow_KeyValuePenaltyCasesStayAtomic(t *testing.T) {
	longFacts := strings.Repeat("违反外汇登记管理规定，未按规定办理内保外贷业务审核手续。", 42) // ~1176 runes
	row1 := "案例编号: 2024001,处罚日期: 2024-01-15,案例类别: 银行类,处罚对象: XX银行股份有限公司,违法事实（案由）: 未按规定履行客户身份识别义务,罚没金额(万元): 45.5"
	row2 := "案例编号: 2024002,处罚日期: 2024-02-20,案例类别: 外汇类,处罚对象: YY银行分行,违法事实（案由）: " + longFacts + ",罚没金额(万元): 120"
	row3 := "案例编号: 2024003,处罚日期: 2024-03-01,案例类别: 证券类,处罚对象: ZZ证券"
	text := row1 + "\n" + row2 + "\n\n" + row3 + "\n"

	// Prose ChunkSize=512 must NOT merge short rows or chop a ~1200-char row.
	chunks, diag := SplitWithDiagnostics(text, SplitterConfig{
		ChunkSize:    512,
		ChunkOverlap: 80,
		Strategy:     StrategyRow,
	})

	if diag.SelectedTier != TierRow {
		t.Fatalf("SelectedTier = %q, want %q (rejected=%+v)", diag.SelectedTier, TierRow, diag.Rejected)
	}
	if len(chunks) != 3 {
		t.Fatalf("got %d chunks, want 3 (1 per data row)", len(chunks))
	}
	assertChunkOffsetsExact(t, text, chunks)
	if chunks[0].Content != row1 {
		t.Errorf("chunk[0] = %q, want %q", chunks[0].Content, row1)
	}
	if chunks[1].Content != row2 {
		t.Errorf("chunk[1] length = %d, want intact %d", runeLen(chunks[1].Content), runeLen(row2))
	}
	if chunks[2].Content != row3 {
		t.Errorf("chunk[2] = %q, want %q", chunks[2].Content, row3)
	}
}

func TestSplitByRow_MarkdownTablePropagatesHeadingAndHeader(t *testing.T) {
	text := strings.Join([]string{
		"## 2024年处罚案例",
		"",
		"| 案例编号 | 处罚对象 | 违法事实 | 罚没金额 |",
		"| --- | --- | --- | ---: |",
		"| 2024001 | XX银行 | 未按规定报送大额交易报告 | 50万元 |",
		"| 2024002 | YY保险 | 编制虚假财务资料 | 30万元 |",
		"",
		"## 2025年处罚案例",
		"| 案例编号 | 处罚对象 |",
		"| --- | --- |",
		"| 2025001 | ZZ信托 |",
	}, "\n")

	chunks, diag := SplitWithDiagnostics(text, SplitterConfig{
		ChunkSize: 512,
		Strategy:  StrategyRow,
	})
	if diag.SelectedTier != TierRow {
		t.Fatalf("SelectedTier = %q, want %q", diag.SelectedTier, TierRow)
	}
	if len(chunks) != 3 {
		t.Fatalf("got %d chunks, want 3 data rows (headers skipped): %+v", len(chunks), chunks)
	}
	assertChunkOffsetsExact(t, text, chunks)

	wantCtx0 := "## 2024年处罚案例\n| 案例编号 | 处罚对象 | 违法事实 | 罚没金额 |\n| --- | --- | --- | ---: |"
	if chunks[0].ContextHeader != wantCtx0 || chunks[1].ContextHeader != wantCtx0 {
		t.Errorf("first table ContextHeader mismatch:\n got[0]=%q\n got[1]=%q\n want=%q",
			chunks[0].ContextHeader, chunks[1].ContextHeader, wantCtx0)
	}
	wantCtx2 := "## 2025年处罚案例\n| 案例编号 | 处罚对象 |\n| --- | --- |"
	if chunks[2].ContextHeader != wantCtx2 {
		t.Errorf("second table ContextHeader = %q, want %q", chunks[2].ContextHeader, wantCtx2)
	}
	if !strings.Contains(chunks[0].EmbeddingContent(), "| 案例编号 | 处罚对象 |") {
		t.Errorf("EmbeddingContent missing table header: %q", chunks[0].EmbeddingContent())
	}
}

func TestSplitByRow_MarkItDownEmptyHeaderPromotesFirstRow(t *testing.T) {
	text := strings.Join([]string{
		"| | |",
		"| --- | --- |",
		"| 案例编号 | 处罚对象 |",
		"| 001 | XX银行 |",
		"| 002 | YY银行 |",
	}, "\n")

	chunks := Split(text, SplitterConfig{Strategy: StrategyRow})
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2: %+v", len(chunks), chunks)
	}
	assertChunkOffsetsExact(t, text, chunks)
	if !strings.Contains(chunks[0].ContextHeader, "| 案例编号 | 处罚对象 |") {
		t.Errorf("expected promoted header in ContextHeader, got %q", chunks[0].ContextHeader)
	}
}

func TestSplitByRow_OversizedSingleRowSubSplitsWithoutCrossingRows(t *testing.T) {
	hugeFact := strings.Repeat("某金融机构在开展同业投资业务过程中未严格穿透核查底层资产合规性。", 160) // ~5120 runes
	row1 := "案例编号: 2024999,处罚日期: 2024-06-18,处罚对象: 超长案例银行,违法事实: " + hugeFact
	row2 := "案例编号: 2024998,处罚日期: 2024-06-19,处罚对象: 普通银行,违法事实: 简短案由"
	text := row1 + "\n" + row2 + "\n"

	chunks := Split(text, SplitterConfig{
		ChunkSize: 512,
		Strategy:  StrategyRow,
	})
	if len(chunks) < 3 {
		t.Fatalf("expected row1 to split into >=2 pieces plus row2, got %d chunks", len(chunks))
	}
	assertChunkOffsetsExact(t, text, chunks)

	last := chunks[len(chunks)-1]
	if last.Content != row2 {
		t.Errorf("last chunk must be intact row2 without bleeding from row1; got %q", last.Content)
	}
	if last.ContextHeader != "" {
		t.Errorf("row2 should not inherit row1 continuation header, got %q", last.ContextHeader)
	}

	// Sub-chunks of row1 must stay within DefaultRowMaxChunkSize and continuation
	// parts must carry row1's identifying lead prefix in ContextHeader.
	for i := 0; i < len(chunks)-1; i++ {
		if runeLen(chunks[i].Content) > DefaultRowMaxChunkSize {
			t.Errorf("row1 sub-chunk[%d] len=%d exceeds DefaultRowMaxChunkSize=%d",
				i, runeLen(chunks[i].Content), DefaultRowMaxChunkSize)
		}
		if strings.Contains(chunks[i].Content, "2024998") {
			t.Errorf("row1 sub-chunk[%d] crossed into row2", i)
		}
		if i > 0 && !strings.Contains(chunks[i].ContextHeader, "案例编号: 2024999") {
			t.Errorf("continuation sub-chunk[%d] missing lead prefix in ContextHeader: %q",
				i, chunks[i].ContextHeader)
		}
	}
}

func TestSplitByRow_RespectsExplicitTokenLimit(t *testing.T) {
	row1 := "案例编号: 2024001,处罚对象: XX银行,违法事实: " + strings.Repeat("未按规定履行客户身份识别义务。", 40)
	row2 := "案例编号: 2024002,处罚对象: YY银行,违法事实: 违规发放贷款。"
	text := row1 + "\n" + row2

	cfg := SplitterConfig{
		ChunkSize:  512,
		TokenLimit: 120,
		Strategy:   StrategyRow,
		Languages:  []string{LangChinese},
	}
	chunks := Split(text, cfg)
	budget := tokenRuneBudget(cfg)
	if len(chunks) < 3 {
		t.Fatalf("expected oversized row1 to split under TokenLimit=120 (budget=%d), got %d chunks", budget, len(chunks))
	}
	assertChunkOffsetsExact(t, text, chunks)
	for i, c := range chunks {
		if got := runeLen(c.EmbeddingContent()); got > budget {
			t.Errorf("chunk[%d] EmbeddingContent len=%d exceeds token budget=%d", i, got, budget)
		}
	}
	if chunks[len(chunks)-1].Content != row2 {
		t.Errorf("row2 should remain atomic, got %q", chunks[len(chunks)-1].Content)
	}
}

func TestSplitParentChild_RowStrategyRemainsFlatAtomic(t *testing.T) {
	var rows []string
	for i := 1; i <= 5; i++ {
		rows = append(rows, fmt.Sprintf("案例编号: 202400%d,处罚对象: 银行%d,违法事实: %s",
			i, i, strings.Repeat("违规经营", 150))) // ~620 runes each (> childSize 384)
	}
	text := strings.Join(rows, "\n")

	parentCfg, childCfg := DeriveParentChildConfigs(SplitterConfig{
		ChunkSize: 512,
		Strategy:  StrategyRow,
	}, 4096, 384)

	res, diag := SplitParentChildWithDiagnostics(text, parentCfg, childCfg)
	if diag.SelectedTier != TierRow {
		t.Fatalf("SelectedTier = %q, want %q", diag.SelectedTier, TierRow)
	}
	if len(res.Parents) != 0 {
		t.Errorf("expected 0 parent chunks in row strategy, got %d", len(res.Parents))
	}
	if len(res.Children) != 5 {
		t.Fatalf("expected 5 atomic row chunks, got %d", len(res.Children))
	}
	flat := make([]Chunk, len(res.Children))
	for i, ch := range res.Children {
		if ch.ParentIndex != -1 {
			t.Errorf("child[%d].ParentIndex = %d, want -1", i, ch.ParentIndex)
		}
		flat[i] = ch.Chunk
	}
	assertChunkOffsetsExact(t, text, flat)
}

func TestSplitByRow_SingleShortRowAndCRLF(t *testing.T) {
	text := "案例编号: 001,对象: 甲\r\n案例编号: 002,对象: 乙\r\n"
	chunks, diag := SplitWithDiagnostics(text, SplitterConfig{
		ChunkSize: 1000,
		Strategy:  StrategyRow,
	})
	if diag.SelectedTier != TierRow {
		t.Fatalf("SelectedTier = %q, want %q", diag.SelectedTier, TierRow)
	}
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2", len(chunks))
	}
	assertChunkOffsetsExact(t, text, chunks)
}

func TestAutoStrategyNeverSelectsRowTier(t *testing.T) {
	text := "案例编号: 1,处罚对象: 甲\n案例编号: 2,处罚对象: 乙\n案例编号: 3,处罚对象: 丙\n"
	_, diag := SplitWithDiagnostics(text, SplitterConfig{
		ChunkSize: 512,
		Strategy:  StrategyAuto,
	})
	if diag.SelectedTier == TierRow {
		t.Fatalf("StrategyAuto must never select TierRow")
	}
	for _, tier := range diag.TierChain {
		if tier == TierRow {
			t.Fatalf("StrategyAuto TierChain must not include TierRow: %+v", diag.TierChain)
		}
	}
}
