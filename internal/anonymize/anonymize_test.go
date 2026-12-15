package anonymize

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDenylistNilAndEmpty(t *testing.T) {
	var nilDL *Denylist
	if !nilDL.IsEmpty() {
		t.Fatalf("nil denylist should be empty")
	}
	if nilDL.MaxRuneLen() != 0 {
		t.Fatalf("nil denylist MaxRuneLen = %d, want 0", nilDL.MaxRuneLen())
	}
	if got := nilDL.Filter("示例银行"); got != "示例银行" {
		t.Fatalf("nil denylist Filter = %q, want unchanged", got)
	}
	if hits := nilDL.FindHits("示例银行"); len(hits) != 0 {
		t.Fatalf("nil denylist FindHits = %v, want empty", hits)
	}
	if got := nilDL.Replacement(); got != DefaultReplacement {
		t.Fatalf("nil denylist Replacement = %q, want %q", got, DefaultReplacement)
	}

	emptyDL := NewDenylist([]string{"", "   ", "\t　\n"})
	if !emptyDL.IsEmpty() {
		t.Fatalf("whitespace-only denylist should be empty")
	}
	if got := emptyDL.Filter("示例银行"); got != "示例银行" {
		t.Fatalf("empty denylist Filter = %q, want unchanged", got)
	}

	// WithExtra on nil creates a functional Denylist.
	extraDL := nilDL.WithExtra([]string{"示例银行"})
	if extraDL.IsEmpty() {
		t.Fatalf("WithExtra on nil should not be empty")
	}
	if got := extraDL.Filter("来自示例银行的数据"); got != "来自某银行的数据" {
		t.Fatalf("WithExtra on nil Filter = %q, want %q", got, "来自某银行的数据")
	}
}

func TestDenylistLongestMatchAndAliases(t *testing.T) {
	dl := NewDenylist([]string{
		"示例银行",
		"示例农商",
		"示例农村商业银行",
		"示例商业银行",
		"ABC Bank",
		"abcbank",
		"ABC银行",
	})

	if dl.IsEmpty() {
		t.Fatalf("expected non-empty denylist")
	}
	if dl.MaxRuneLen() != 8 {
		t.Fatalf("MaxRuneLen = %d, want 8 (示例农村商业银行)", dl.MaxRuneLen())
	}

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "longest nested match wins",
			in:   "本口径来源于示例农村商业银行和示例商业银行，旧称示例银行、示例农商。",
			want: "本口径来源于某银行和某银行，旧称某银行、某银行。",
		},
		{
			name: "fullwidth ideographic space and ascii spaces inside bank name",
			in:   "  客户在 示　例 银 行 开立账户  ",
			want: "  客户在 某银行 开立账户  ",
		},
		{
			name: "fullwidth ASCII letters",
			in:   "系统由ＡＢＣ银行与ＡＢＣ　Ｂａｎｋ提供",
			want: "系统由某银行与某银行提供",
		},
		{
			name: "case insensitive ASCII aliases with varying spaces",
			in:   "Exported from abc   BANK and ABCBank_core (abcbank).",
			want: "Exported from 某银行 and 某银行_core (某银行).",
		},
		{
			name: "zero width characters inside bank name",
			in:   "来自示\u200B例\u200C商业\uFEFF银行",
			want: "来自某银行",
		},
		{
			name: "does not match across newlines",
			in:   "以下为示例\n银行应按月报送",
			want: "以下为示例\n银行应按月报送",
		},
		{
			name: "no match returns exact input",
			in:   "对公信贷分户账 余额　汇总",
			want: "对公信贷分户账 余额　汇总",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := dl.Filter(tc.in)
			if got != tc.want {
				t.Fatalf("Filter(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestDenylistFindHitsAndWithExtraImmutability(t *testing.T) {
	base := NewDenylist([]string{"示例银行", "示例商业银行"})
	text := "示例商业银行（简称示例银行）的示　例 银 行与示例银行及示例智贷系统"

	hits := base.FindHits(text)
	if len(hits) != 3 {
		t.Fatalf("FindHits len = %d, want 3; hits=%+v", len(hits), hits)
	}
	if hits[0] != (Hit{Original: "示例商业银行", MatchedTerm: "示例商业银行", Replacement: DefaultReplacement, Count: 1}) {
		t.Fatalf("hits[0] = %+v", hits[0])
	}
	if hits[1] != (Hit{Original: "示例银行", MatchedTerm: "示例银行", Replacement: DefaultReplacement, Count: 2}) {
		t.Fatalf("hits[1] = %+v", hits[1])
	}
	if hits[2] != (Hit{Original: "示　例 银 行", MatchedTerm: "示例银行", Replacement: DefaultReplacement, Count: 1}) {
		t.Fatalf("hits[2] = %+v", hits[2])
	}

	// WithExtra must not mutate base.
	extended := base.WithExtra([]string{"示例智贷系统"})
	if got := base.Filter("示例智贷系统"); got != "示例智贷系统" {
		t.Fatalf("base denylist was mutated: %q", got)
	}
	if got := extended.Filter("示例智贷系统"); got != DefaultReplacement {
		t.Fatalf("extended denylist Filter = %q, want %q", got, DefaultReplacement)
	}
}

func TestDenylistNFKCLigatureSafety(t *testing.T) {
	dl := NewDenylist([]string{"fi", "fibank"})
	if got := dl.Filter("A ﬁbank account and ﬁle"); got != "A 某银行 account and 某银行le" {
		t.Fatalf("Filter with ligature = %q", got)
	}
	// Single-rune match consuming half of an NFKC-expanded ligature must not panic or duplicate.
	dlShort := NewDenylist([]string{"f"})
	if got := dlShort.Filter("ﬁle"); got != "某银行le" {
		t.Fatalf("Filter with partial ligature = %q", got)
	}
}

func TestStreamFilterAllTwoAndThreeChunkRuneSplits(t *testing.T) {
	dl := NewDenylist([]string{
		"示例农村商业银行",
		"示例商业银行",
		"示例银行",
		"示例农商",
		"ABC Bank",
	})

	samples := []string{
		"欢迎使用示例商业银行手机银行，支持示例银行与示例农商！",
		"本行与示例农村商业银行及ＡＢＣ　Ｂａｎｋ对接",
		"前缀 示　例 银 行 后缀",
		"第一行示例银行\n第二行示例商业银行\n第三行无敏感词",
		"示例银行",
		"示例银行股份有限公司与示例农村商业银行",
	}

	for sIdx, sample := range samples {
		expected := dl.Filter(sample)
		runes := []rune(sample)
		n := len(runes)

		// Every possible 2-chunk split at rune boundaries.
		for i := 0; i <= n; i++ {
			sf := NewStreamFilter(dl)
			var out strings.Builder
			out.WriteString(sf.Push("s", string(runes[:i])))
			out.WriteString(sf.Push("s", string(runes[i:])))
			out.WriteString(sf.Flush("s"))
			if got := out.String(); got != expected {
				t.Fatalf("sample[%d] 2-split(%d): got %q, want %q", sIdx, i, got, expected)
			}
		}

		// Every possible 3-chunk split at rune boundaries.
		for i := 0; i <= n; i++ {
			for j := i; j <= n; j++ {
				sf := NewStreamFilter(dl)
				var out strings.Builder
				out.WriteString(sf.Push("s", string(runes[:i])))
				out.WriteString(sf.Push("s", string(runes[i:j])))
				out.WriteString(sf.Push("s", string(runes[j:])))
				out.WriteString(sf.Flush("s"))
				if got := out.String(); got != expected {
					t.Fatalf("sample[%d] 3-split(%d,%d): got %q, want %q", sIdx, i, j, got, expected)
				}
			}
		}
	}
}

func TestStreamFilterByteSplitsMidUTF8Rune(t *testing.T) {
	dl := NewDenylist([]string{"示例银行", "示例商业银行"})
	sample := "测试示　例商业银行与示例银行结束"
	expected := dl.Filter(sample)

	// Push 1 byte at a time (splitting every multi-byte UTF-8 rune!).
	sf := NewStreamFilter(dl)
	var out strings.Builder
	for i := 0; i < len(sample); i++ {
		out.WriteString(sf.Push("byte-stream", sample[i:i+1]))
	}
	out.WriteString(sf.Flush("byte-stream"))
	if got := out.String(); got != expected {
		t.Fatalf("1-byte streaming got %q, want %q", got, expected)
	}
}

func TestStreamFilterNeverLeaksPartialPrefixBeforeComplete(t *testing.T) {
	dl := NewDenylist([]string{"示例商业银行", "示例银行"})
	sf := NewStreamFilter(dl)

	// Push prefix of bank name; nothing containing "示例" may be emitted early.
	p1 := sf.Push("a", "说明：示")
	if strings.Contains(p1, "示") {
		t.Fatalf("leaked partial prefix on chunk 1: %q", p1)
	}
	p2 := sf.Push("a", "例商业")
	if strings.Contains(p2, "示") || strings.Contains(p2, "例") {
		t.Fatalf("leaked partial prefix on chunk 2: %q", p2)
	}
	p3 := sf.Push("a", "银行口径")
	p4 := sf.Flush("a")

	got := p1 + p2 + p3 + p4
	if got != "说明：某银行口径" {
		t.Fatalf("combined stream = %q, want %q", got, "说明：某银行口径")
	}
}

func TestStreamFilterNewlineImmediateFlush(t *testing.T) {
	dl := NewDenylist([]string{"示例农村商业银行"}) // maxLen = 8
	sf := NewStreamFilter(dl)

	// Only 4 runes before newline (< maxLen), yet newline guarantees no match crosses it.
	emitted := sf.Push("line", "短行内容\n")
	if emitted != "短行内容\n" {
		t.Fatalf("expected immediate flush up to newline, got %q", emitted)
	}
	if rem := sf.Flush("line"); rem != "" {
		t.Fatalf("expected empty remaining buffer, got %q", rem)
	}
}

func TestStreamFilterResetAndFlushAllAndConcurrency(t *testing.T) {
	dl := NewDenylist([]string{"示例商业银行", "示例银行"})
	sf := NewStreamFilter(dl)

	// Push partial fragment that stays in holdback.
	p1 := sf.Push("msg-1", "示例商")
	if p1 != "" {
		t.Fatalf("expected fragment held back, got %q", p1)
	}
	// Replace/reset clears holdback without leaking old fragment.
	sf.Reset("msg-1")
	p2 := sf.Push("msg-1", "业银行替换后的干净内容")
	p3 := sf.Flush("msg-1")
	if got := p2 + p3; got != "业银行替换后的干净内容" {
		t.Fatalf("after Reset got %q, want %q", got, "业银行替换后的干净内容")
	}

	// FlushAll across multiple independent stream IDs.
	_ = sf.Push("s1", "示例银行")
	_ = sf.Push("s2", "示例农")
	flushed := sf.FlushAll()
	if flushed["s1"] != DefaultReplacement {
		t.Fatalf("FlushAll[s1] = %q, want %q", flushed["s1"], DefaultReplacement)
	}
	if flushed["s2"] != "示例农" {
		t.Fatalf("FlushAll[s2] = %q, want %q", flushed["s2"], "示例农")
	}
	// Second FlushAll should be empty.
	if again := sf.FlushAll(); len(again) != 0 {
		t.Fatalf("second FlushAll = %v, want empty", again)
	}

	// FilterComplete helper.
	if got := sf.FilterComplete("来自示例商业银行"); got != "来自某银行" {
		t.Fatalf("FilterComplete = %q, want %q", got, "来自某银行")
	}

	// Nil / empty StreamFilter pass-through.
	var nilSF *StreamFilter
	if got := nilSF.Push("x", "示例银行"); got != "示例银行" {
		t.Fatalf("nil StreamFilter Push = %q", got)
	}
	if got := nilSF.Flush("x"); got != "" {
		t.Fatalf("nil StreamFilter Flush = %q", got)
	}

	// Concurrent safety across distinct stream IDs.
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			streamID := fmt.Sprintf("stream-%d", id)
			chunks := []string{"欢迎使用示", "例商业", "银行与示", "例银", "行系统"}
			var b strings.Builder
			for _, c := range chunks {
				b.WriteString(sf.Push(streamID, c))
			}
			b.WriteString(sf.Flush(streamID))
			if b.String() != "欢迎使用某银行与某银行系统" {
				t.Errorf("goroutine %d got %q", id, b.String())
			}
		}(g)
	}
	wg.Wait()
}

func TestScrubValueAndScrubMap(t *testing.T) {
	dl := NewDenylist([]string{"示例商业银行", "示例银行", "ABC Bank"})

	type CustomStr string
	type Inner struct {
		Label  string
		Status CustomStr
		hidden string
	}
	type Payload struct {
		Title   string
		Tags    []string
		Rows    []map[string]any
		Nested  *Inner
		NilPtr  *Inner
		Fixed   [2]string
		Raw     json.RawMessage
		Created time.Time
		Count   int
		Fn      func()
		Ch      chan int
	}

	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	orig := Payload{
		Title: "示例商业银行对公口径",
		Tags:  []string{"示例银行", "EAST5.0"},
		Rows: []map[string]any{
			{
				"bank_col": "来自ＡＢＣ　Ｂａｎｋ的核心表",
				"示例银行余额":   12345.67,
				"nested":   []any{"示例银行", 42, map[string]string{"src": "示 例 银 行"}},
			},
		},
		Nested:  &Inner{Label: "示例银行段", Status: CustomStr("示例商业银行"), hidden: "keep-unexported"},
		NilPtr:  nil,
		Fixed:   [2]string{"示例银行A", "普通字段"},
		Raw:     json.RawMessage(`{"bank":"示例商业银行","items":["示例银行","普通"]}`),
		Created: now,
		Count:   7,
		Fn:      func() {},
		Ch:      make(chan int),
	}

	scrubbedAny := ScrubValue(dl, orig)
	scrubbed, ok := scrubbedAny.(Payload)
	if !ok {
		t.Fatalf("ScrubValue changed type: got %T", scrubbedAny)
	}

	if scrubbed.Title != "某银行对公口径" {
		t.Fatalf("Title = %q", scrubbed.Title)
	}
	if scrubbed.Tags[0] != "某银行" || scrubbed.Tags[1] != "EAST5.0" {
		t.Fatalf("Tags = %v", scrubbed.Tags)
	}
	if scrubbed.Rows[0]["bank_col"] != "来自某银行的核心表" {
		t.Fatalf("Rows[0][bank_col] = %v", scrubbed.Rows[0]["bank_col"])
	}
	if _, leakedKey := scrubbed.Rows[0]["示例银行余额"]; leakedKey {
		t.Fatalf("bank name leaked in map key")
	}
	if scrubbed.Rows[0]["某银行余额"] != 12345.67 {
		t.Fatalf("scrubbed map key value = %v", scrubbed.Rows[0]["某银行余额"])
	}
	nestedSlice := scrubbed.Rows[0]["nested"].([]any)
	if nestedSlice[0] != "某银行" || nestedSlice[1] != 42 {
		t.Fatalf("nestedSlice = %v", nestedSlice)
	}
	nestedMap := nestedSlice[2].(map[string]string)
	if nestedMap["src"] != "某银行" {
		t.Fatalf("nestedMap = %v", nestedMap)
	}
	if scrubbed.Nested == nil || scrubbed.Nested.Label != "某银行段" || scrubbed.Nested.Status != CustomStr("某银行") {
		t.Fatalf("Nested = %+v", scrubbed.Nested)
	}
	if scrubbed.Nested.hidden != "keep-unexported" {
		t.Fatalf("unexported field lost: %q", scrubbed.Nested.hidden)
	}
	if scrubbed.NilPtr != nil {
		t.Fatalf("NilPtr should remain nil")
	}
	if scrubbed.Fixed != [2]string{"某银行A", "普通字段"} {
		t.Fatalf("Fixed = %v", scrubbed.Fixed)
	}
	if strings.Contains(string(scrubbed.Raw), "示例") {
		t.Fatalf("RawMessage leaked bank name: %s", string(scrubbed.Raw))
	}
	if !scrubbed.Created.Equal(now) || scrubbed.Count != 7 {
		t.Fatalf("Created/Count altered: %v / %d", scrubbed.Created, scrubbed.Count)
	}

	// Verify original input was NOT mutated.
	if orig.Title != "示例商业银行对公口径" || orig.Tags[0] != "示例银行" || orig.Nested.Label != "示例银行段" {
		t.Fatalf("ScrubValue mutated original input: %+v", orig)
	}

	// Verify ScrubMap directly.
	origMap := map[string]any{"msg": "示例银行", "sub": map[string]any{"k": "ABC Bank"}}
	outMap := ScrubMap(dl, origMap)
	if outMap["msg"] != "某银行" || outMap["sub"].(map[string]any)["k"] != "某银行" {
		t.Fatalf("ScrubMap = %+v", outMap)
	}
	if origMap["msg"] != "示例银行" {
		t.Fatalf("ScrubMap mutated original map")
	}

	// Verify cyclic pointer / map / slice does not stack overflow.
	type Node struct {
		Name string
		Next *Node
	}
	cycleNode := &Node{Name: "示例银行节点"}
	cycleNode.Next = cycleNode
	scrubbedNode := ScrubValue(dl, cycleNode).(*Node)
	if scrubbedNode.Name != "某银行节点" || scrubbedNode.Next != scrubbedNode {
		t.Fatalf("cyclic node scrub failed: %+v", scrubbedNode)
	}

	cycleMap := map[string]any{"name": "示例银行"}
	cycleMap["self"] = cycleMap
	scrubbedCycleMap := ScrubMap(dl, cycleMap)
	if scrubbedCycleMap["name"] != "某银行" {
		t.Fatalf("cyclic map scrub failed: %+v", scrubbedCycleMap)
	}

	// Verify *string, typed struct slice/map, and []byte (preserved intact).
	strVal := "示例商业银行说明"
	scrubbedPtr := ScrubValue(dl, &strVal).(*string)
	if *scrubbedPtr != "某银行说明" || strVal != "示例商业银行说明" {
		t.Fatalf("*string scrub failed: got %q, orig %q", *scrubbedPtr, strVal)
	}
	typedMap := map[string]Inner{"示例银行": {Label: "示例银行标签", hidden: "h"}}
	scrubbedTypedMap := ScrubValue(dl, typedMap).(map[string]Inner)
	if scrubbedTypedMap["某银行"].Label != "某银行标签" || scrubbedTypedMap["某银行"].hidden != "h" {
		t.Fatalf("typedMap scrub failed: %+v", scrubbedTypedMap)
	}
	rawBytes := []byte("示例银行")
	if got := ScrubValue(dl, rawBytes).([]byte); string(got) != "示例银行" {
		t.Fatalf("binary []byte should remain untouched, got %q", string(got))
	}
}

func TestIsPersonOrContactHeader(t *testing.T) {
	shouldDrop := []string{
		"人员",
		"填报人员",
		"修订人",
		"对接人",
		"业务对接人",
		"对 接 人",
		"提出人",
		"处理人",
		"验证人",
		"负责人",
		"BA",
		"ba",
		"ＢＡ",
		"业务BA",
		"BA负责人",
		"IT/BA",
		"业务(BA)",
		"Tech BA",
		"BA_1",
		"电话",
		"联系电话",
		"电　话",
		"邮箱",
		"电子邮箱",
		"联系人",
		"联 系 人",
	}
	for _, h := range shouldDrop {
		if !IsPersonOrContactHeader(h) {
			t.Errorf("IsPersonOrContactHeader(%q) = false, want true", h)
		}
	}

	shouldKeep := []string{
		"",
		"   ",
		"balance",
		"Balance",
		"BALANCE",
		"base",
		"database",
		"bank",
		"IBAN",
		"Global",
		"基础数据",
		"基础数据(BASE)",
		"报送项名称",
		"报送项编码",
		"业务规则",
		"贷款余额",
		"源系统",
		"备注",
	}
	for _, h := range shouldKeep {
		if IsPersonOrContactHeader(h) {
			t.Errorf("IsPersonOrContactHeader(%q) = true, want false", h)
		}
	}
}

func TestDeidentifySheetSimpleAndCustomTerms(t *testing.T) {
	dl := NewDenylist([]string{"示例商业银行", "示例银行", "示例农商"})
	rows := [][]string{
		{"序号", "报送项名称", "balance", "基础数据", "对接人", "修订人", "业务BA", "联系电话", "联系邮箱"},
		{"1", "贷款余额", "示例商业银行核心余额", "取自示例智贷系统", "张三", "李四", "王五", "13800138000", "zhangsan@example.com"},
		{"2", "机构名称", "示　例 银 行与示例农商", "普通字段", "赵六", "钱七", "周八", "13900139000", "zhaoliu@example.com"},
	}

	res := DeidentifySheet("对公信贷分户账", rows, dl, []string{"示例智贷系统"})
	if res.HeaderRow != 0 {
		t.Fatalf("HeaderRow = %d, want 0", res.HeaderRow)
	}

	// Expect 5 person/contact columns dropped: indices 4, 5, 6, 7, 8.
	if len(res.DroppedColumns) != 5 {
		t.Fatalf("DroppedColumns len = %d, want 5: %+v", len(res.DroppedColumns), res.DroppedColumns)
	}
	wantDroppedLetters := []string{"E", "F", "G", "H", "I"}
	for i, wantLetter := range wantDroppedLetters {
		if res.DroppedColumns[i].ColLetter != wantLetter {
			t.Fatalf("DroppedColumns[%d].ColLetter = %q, want %q", i, res.DroppedColumns[i].ColLetter, wantLetter)
		}
	}

	// Verify column mappings.
	if len(res.NewToOrigCol) != 4 {
		t.Fatalf("NewToOrigCol = %v, want 4 surviving cols", res.NewToOrigCol)
	}
	for origIdx := 0; origIdx < 4; origIdx++ {
		if got, ok := res.OrigToNewCol[origIdx]; !ok || got != origIdx {
			t.Fatalf("OrigToNewCol[%d] = (%d,%v), want (%d,true)", origIdx, got, ok, origIdx)
		}
	}
	for origIdx := 4; origIdx < 9; origIdx++ {
		if _, ok := res.OrigToNewCol[origIdx]; ok {
			t.Fatalf("dropped col %d should not appear in OrigToNewCol", origIdx)
		}
	}

	// Verify surviving headers kept ("balance", "基础数据") and person data completely gone.
	if len(res.CleanedRows) != 3 {
		t.Fatalf("CleanedRows len = %d, want 3", len(res.CleanedRows))
	}
	if strings.Join(res.CleanedRows[0], "|") != "序号|报送项名称|balance|基础数据" {
		t.Fatalf("cleaned header = %v", res.CleanedRows[0])
	}
	if res.CleanedRows[1][2] != "某银行核心余额" {
		t.Fatalf("row 1 col 2 = %q, want %q", res.CleanedRows[1][2], "某银行核心余额")
	}
	if res.CleanedRows[1][3] != "取自某银行" {
		t.Fatalf("row 1 col 3 = %q, want %q (customTerm)", res.CleanedRows[1][3], "取自某银行")
	}
	if res.CleanedRows[2][2] != "某银行与某银行" {
		t.Fatalf("row 2 col 2 = %q, want %q", res.CleanedRows[2][2], "某银行与某银行")
	}
	for rIdx, row := range res.CleanedRows {
		joined := strings.Join(row, " ")
		for _, forbidden := range []string{"张三", "13800138000", "zhangsan@example.com", "示例商业银行", "示例银行", "示例农商", "示例智贷系统"} {
			if strings.Contains(joined, forbidden) {
				t.Fatalf("row %d leaked %q: %v", rIdx, forbidden, row)
			}
		}
	}

	// Verify hits: row 2 col C (示例商业银行), row 2 col D (示例智贷系统), row 3 col C (示　例 银 行 & 示例农商).
	if len(res.Hits) != 4 {
		t.Fatalf("Hits len = %d, want 4: %+v", len(res.Hits), res.Hits)
	}
	if res.Hits[0].Sheet != "对公信贷分户账" || res.Hits[0].Row != 2 || res.Hits[0].Col != "C" || res.Hits[0].MatchedTerm != "示例商业银行" {
		t.Fatalf("Hits[0] = %+v", res.Hits[0])
	}
	if res.Hits[1].Row != 2 || res.Hits[1].Col != "D" || res.Hits[1].MatchedTerm != "示例智贷系统" {
		t.Fatalf("Hits[1] = %+v", res.Hits[1])
	}
	if res.Hits[2].Row != 3 || res.Hits[2].Col != "C" || res.Hits[2].Original != "示　例 银 行" || res.Hits[2].MatchedTerm != "示例银行" {
		t.Fatalf("Hits[2] = %+v", res.Hits[2])
	}
	if res.Hits[3].Row != 3 || res.Hits[3].Col != "C" || res.Hits[3].MatchedTerm != "示例农商" {
		t.Fatalf("Hits[3] = %+v", res.Hits[3])
	}
}

func TestDeidentifySheetAutoDetectsHeaderBelowMergedBanners(t *testing.T) {
	dl := NewDenylist([]string{"示例银行"})
	rows := [][]string{
		{"对公信贷分户账", "对公信贷分户账", "对公信贷分户账", "对公信贷分户账", "对公信贷分户账", "对公信贷分户账"},
		{"", "", "业务口径1：票据贴现", "业务口径1：票据贴现", "业务口径1：票据贴现", "业务口径1：票据贴现"},
		{"", "", "采集范围：全量", "采集范围：全量", "采集范围：全量", "采集范围：全量"},
		{"序号", "报送项名称", "源系统", "业务规则", "IT/BA", "验证人"},
		{"1", "明细科目编号", "核心", "若为空需联系业务负责人核实示例银行科目", "张三", "李四"},
	}

	res := DeidentifySheet("对公信贷分户账", rows, dl, nil)
	if res.HeaderRow != 3 {
		t.Fatalf("HeaderRow = %d, want 3", res.HeaderRow)
	}
	if len(res.DroppedColumns) != 2 {
		t.Fatalf("DroppedColumns = %+v, want 2 (IT/BA, 验证人)", res.DroppedColumns)
	}
	if res.DroppedColumns[0].Header != "IT/BA" || res.DroppedColumns[1].Header != "验证人" {
		t.Fatalf("unexpected dropped columns: %+v", res.DroppedColumns)
	}
	// Ensure "业务规则" column was NOT mistakenly dropped even though row 4 text mentions "负责人".
	if res.CleanedRows[3][3] != "业务规则" {
		t.Fatalf("业务规则 column missing: %v", res.CleanedRows[3])
	}
	if res.CleanedRows[4][3] != "若为空需联系业务负责人核实某银行科目" {
		t.Fatalf("row 4 col 3 = %q", res.CleanedRows[4][3])
	}
}

func TestDeidentifySheetExplicitHeaderRaggedAndMultilineHeaders(t *testing.T) {
	hr := 1
	rows := [][]string{
		{"说明行：示例银行口径表"},
		{"编码", "业务\n对接人", "业务\nBA", "口径说明"},
		{"A01", "张三", "李四", "来自示例定制核心"},
		{"A02", "王五"}, // ragged shorter row
	}

	// Nil denylist with customTerms still replaces customTerms and drops person columns.
	res := DeidentifySheetWithOptions(rows, nil, DeidentifyOptions{
		SheetName:   "指标表",
		HeaderRow:   &hr,
		CustomTerms: []string{"示例定制核心"},
	})
	if res.HeaderRow != 1 {
		t.Fatalf("HeaderRow = %d, want 1", res.HeaderRow)
	}
	if len(res.DroppedColumns) != 2 {
		t.Fatalf("DroppedColumns = %+v, want 2", res.DroppedColumns)
	}
	if len(res.CleanedRows[2]) != 2 || res.CleanedRows[2][1] != "来自某银行" {
		t.Fatalf("row 2 = %v", res.CleanedRows[2])
	}
	if len(res.CleanedRows[3]) != 1 || res.CleanedRows[3][0] != "A02" {
		t.Fatalf("ragged row 3 = %v", res.CleanedRows[3])
	}
	if len(res.Hits) != 1 || res.Hits[0].Col != "D" || res.Hits[0].Row != 3 {
		t.Fatalf("Hits = %+v", res.Hits)
	}

	// Empty sheet returns non-nil slices and HeaderRow == -1.
	empty := DeidentifySheet("空表", nil, nil, nil)
	if empty.HeaderRow != -1 || empty.CleanedRows == nil || empty.DroppedColumns == nil || empty.Hits == nil {
		t.Fatalf("unexpected empty result: %+v", empty)
	}
}

func TestDeidentifySheetWideMultiSegmentEASTSheets(t *testing.T) {
	dl := NewDenylist([]string{"示例商业银行", "示例银行"})

	buildWideSheet := func(segmentCount int) [][]string {
		leftCols := []string{"序号", "报送项名称", "报送项编码", "数据格式", "监管定义", "填报规则", "balance"}
		segCols := []string{"源系统", "界面", "界面字段", "业务规则", "对接人", "业务BA"}
		totalCols := len(leftCols) + segmentCount*len(segCols)

		// Row 0: propagated merged title banner.
		row0 := make([]string, totalCols)
		for i := range row0 {
			row0[i] = "对公信贷分户账"
		}

		// Row 1: propagated merged segment name banners.
		row1 := make([]string, totalCols)
		// Row 2: propagated merged segment scope banners.
		row2 := make([]string, totalCols)
		// Row 3: repeating column headers across all segments.
		row3 := make([]string, totalCols)
		copy(row3, leftCols)

		for s := 0; s < segmentCount; s++ {
			base := len(leftCols) + s*len(segCols)
			segName := fmt.Sprintf("业务口径%d：分段%d", s+1, s+1)
			segScope := fmt.Sprintf("采集范围%d：全量", s+1)
			for k, h := range segCols {
				row1[base+k] = segName
				row2[base+k] = segScope
				row3[base+k] = h
			}
		}

		// Data rows with distinct short values in every single cell + synthetic person names.
		buildDataRow := func(rowNum int) []string {
			r := make([]string, totalCols)
			r[0] = fmt.Sprintf("%d", rowNum)
			r[1] = fmt.Sprintf("报送字段%d", rowNum)
			r[2] = fmt.Sprintf("CODE_%02d", rowNum)
			r[3] = "C(32)"
			r[4] = fmt.Sprintf("定义%d", rowNum)
			r[5] = fmt.Sprintf("规则%d", rowNum)
			r[6] = fmt.Sprintf("示例银行余额%d", rowNum)
			for s := 0; s < segmentCount; s++ {
				base := len(leftCols) + s*len(segCols)
				r[base+0] = fmt.Sprintf("核心系统%d_%d", rowNum, s)
				r[base+1] = fmt.Sprintf("界面%d_%d", rowNum, s)
				r[base+2] = fmt.Sprintf("FLD_%d_%d", rowNum, s)
				r[base+3] = fmt.Sprintf("示例商业银行口径%d_%d", rowNum, s)
				r[base+4] = fmt.Sprintf("张三%d_%d", rowNum, s)
				r[base+5] = fmt.Sprintf("李四%d_%d", rowNum, s)
			}
			return r
		}

		return [][]string{row0, row1, row2, row3, buildDataRow(1), buildDataRow(2)}
	}

	for _, segCount := range []int{3, 13} {
		t.Run(fmt.Sprintf("%d_segments", segCount), func(t *testing.T) {
			rows := buildWideSheet(segCount)
			res := DeidentifySheet("对公信贷分户账", rows, dl, nil)

			if res.HeaderRow != 3 {
				t.Fatalf("HeaderRow = %d, want 3", res.HeaderRow)
			}
			// Each segment has 2 person/contact columns ("对接人", "业务BA").
			wantDropped := segCount * 2
			if len(res.DroppedColumns) != wantDropped {
				t.Fatalf("DroppedColumns len = %d, want %d", len(res.DroppedColumns), wantDropped)
			}
			// Surviving columns = 7 left cols + segCount * 4 non-person cols.
			wantSurviving := 7 + segCount*4
			if len(res.NewToOrigCol) != wantSurviving {
				t.Fatalf("NewToOrigCol len = %d, want %d", len(res.NewToOrigCol), wantSurviving)
			}
			// Verify "balance" survived and zero person names or bank names remain.
			if res.CleanedRows[3][6] != "balance" {
				t.Fatalf("expected balance header at col 6, got %q", res.CleanedRows[3][6])
			}
			for rIdx, row := range res.CleanedRows {
				joined := strings.Join(row, " ")
				for _, forbidden := range []string{"张三", "李四", "示例商业银行", "示例银行", "对接人", "业务BA"} {
					if strings.Contains(joined, forbidden) {
						t.Fatalf("seg=%d row=%d leaked %q", segCount, rIdx, forbidden)
					}
				}
			}
		})
	}
}

func TestColIndexToLetter(t *testing.T) {
	cases := []struct {
		idx  int
		want string
	}{
		{-1, ""},
		{0, "A"},
		{25, "Z"},
		{26, "AA"},
		{27, "AB"},
		{701, "ZZ"},
		{702, "AAA"},
	}
	for _, tc := range cases {
		if got := ColIndexToLetter(tc.idx); got != tc.want {
			t.Errorf("ColIndexToLetter(%d) = %q, want %q", tc.idx, got, tc.want)
		}
	}
}

func TestAliasBookSingleMultiPrimaryAndIsolation(t *testing.T) {
	// Single bank in scope -> 本行 (duplicates collapsed).
	single := NewAliasBook([]string{"kb-bank-1", "kb-bank-1", ""})
	if single.IsMultiBank() {
		t.Fatalf("single bank book should not be multi-bank")
	}
	if got := single.Resolve("kb-bank-1"); got != SelfBankLabel {
		t.Fatalf("single Resolve = %q, want %q", got, SelfBankLabel)
	}
	if got := single.Resolve("kb-bank-1"); got != SelfBankLabel {
		t.Fatalf("repeated Resolve = %q, want %q", got, SelfBankLabel)
	}
	// Additional out-of-scope bank resolved dynamically gets 某银行A.
	if got := single.Resolve("kb-bank-other"); got != "某银行A" {
		t.Fatalf("out-of-scope Resolve = %q, want 某银行A", got)
	}
	if !single.IsMultiBank() {
		t.Fatalf("book with 2 resolved banks should be multi-bank")
	}

	// Multiple banks in scope -> 某银行A, 某银行B, 某银行C.
	multi := NewAliasBook([]string{"kb-1", "kb-2", "kb-3"})
	if !multi.IsMultiBank() {
		t.Fatalf("multi bank book should be multi-bank")
	}
	if got := multi.Resolve("kb-1"); got != "某银行A" {
		t.Fatalf("kb-1 = %q, want 某银行A", got)
	}
	if got := multi.Resolve("kb-2"); got != "某银行B" {
		t.Fatalf("kb-2 = %q, want 某银行B", got)
	}
	if got := multi.Resolve("kb-3"); got != "某银行C" {
		t.Fatalf("kb-3 = %q, want 某银行C", got)
	}
	// Deterministic repeated calls.
	if got := multi.Resolve("kb-2"); got != "某银行B" {
		t.Fatalf("repeated kb-2 = %q, want 某银行B", got)
	}

	// OrderedEntries preserves deterministic assignment order.
	ordered := multi.OrderedEntries()
	if len(ordered) != 3 || ordered[0].Key != "kb-1" || ordered[0].Alias != "某银行A" || ordered[2].Alias != "某银行C" {
		t.Fatalf("OrderedEntries = %+v", ordered)
	}

	// Isolation across request instances (ADR-0009: never stable across requests).
	req2 := NewAliasBook([]string{"kb-2", "kb-1"})
	if req2.Resolve("kb-2") != "某银行A" || req2.Resolve("kb-1") != "某银行B" {
		t.Fatalf("req2 aliases not isolated from multi: %+v", req2.Entries())
	}
	req3 := NewAliasBook([]string{"kb-2"})
	if req3.Resolve("kb-2") != SelfBankLabel {
		t.Fatalf("req3 single-scope kb-2 = %q, want %q", req3.Resolve("kb-2"), SelfBankLabel)
	}

	// Primary + others.
	withPrimary := NewAliasBookWithPrimary("kb-main", []string{"kb-peer-1", "kb-main", "kb-peer-2"})
	if withPrimary.Resolve("kb-main") != SelfBankLabel ||
		withPrimary.Resolve("kb-peer-1") != "某银行A" ||
		withPrimary.Resolve("kb-peer-2") != "某银行B" {
		t.Fatalf("withPrimary entries = %+v", withPrimary.Entries())
	}

	// Nil receiver / blank ID fallback.
	var nilBook *AliasBook
	if got := nilBook.Resolve("kb-1"); got != GenericBankLabel {
		t.Fatalf("nil book Resolve = %q, want %q", got, GenericBankLabel)
	}
	if got := multi.Resolve("   "); got != GenericBankLabel {
		t.Fatalf("blank key Resolve = %q, want %q", got, GenericBankLabel)
	}

	// Concurrent Resolve calls on one request-scoped book.
	concBook := NewAliasBook([]string{"kb-1", "kb-2"})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if concBook.Resolve("kb-1") != "某银行A" {
				t.Errorf("concurrent kb-1 mismatch")
			}
			_ = concBook.Resolve(fmt.Sprintf("kb-dyn-%d", idx%4))
		}(i)
	}
	wg.Wait()
	if concBook.Len() != 6 {
		t.Fatalf("concBook.Len() = %d, want 6", concBook.Len())
	}
}
