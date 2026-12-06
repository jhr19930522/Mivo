package chunker

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// assertRegulationOffsets verifies every chunk's Seq and Start/End rune offsets
// against the original input text. When hasJSNoise is false (and no synthetic
// table header was prepended), origRunes[Start:End] must equal Content verbatim.
// When hasJSNoise is true, Content must contain no javascript:void(0); artifacts
// while stripWebScrapeNoise(origRunes[Start:End]) must equal Content verbatim.
func assertRegulationOffsets(t *testing.T, chunks []Chunk, text string, hasJSNoise bool) {
	t.Helper()
	origRunes := []rune(text)
	for i, c := range chunks {
		if c.Seq != i {
			t.Errorf("chunk[%d]: Seq=%d, want %d", i, c.Seq, i)
		}
		if c.Start < 0 || c.End < c.Start || c.End > len(origRunes) {
			t.Errorf("chunk[%d] (%s): invalid rune bounds [%d,%d) for total %d",
				i, c.ClauseKey, c.Start, c.End, len(origRunes))
			continue
		}
		if strings.Contains(strings.ToLower(c.Content), "javascript:") {
			t.Errorf("chunk[%d] (%s): leaked javascript:void(0); into Content: %q", i, c.ClauseKey, c.Content)
		}
		origSlice := string(origRunes[c.Start:c.End])
		contentRunes := []rune(c.Content)
		spanLen := c.End - c.Start
		if hasJSNoise {
			if got, want := c.Content, stripWebScrapeNoise(origSlice); got != want {
				t.Errorf("chunk[%d] (%s): stripped orig slice mismatch:\n  got:  %q\n  want: %q", i, c.ClauseKey, got, want)
			}
		} else if len(contentRunes) == spanLen {
			if c.Content != origSlice {
				t.Errorf("chunk[%d] (%s): origRunes[%d:%d] != Content:\n  got:  %q\n  want: %q",
					i, c.ClauseKey, c.Start, c.End, c.Content, origSlice)
			}
		} else if len(contentRunes) > spanLen {
			// Synthetic Markdown table header prepended by SplitText headerTracker:
			// trailing spanLen runes must still match origRunes[Start:End].
			prefixLen := len(contentRunes) - spanLen
			if got := string(contentRunes[prefixLen:]); got != origSlice {
				t.Errorf("chunk[%d] (%s): content suffix after synthetic table header mismatches orig slice", i, c.ClauseKey)
			}
		} else {
			t.Errorf("chunk[%d] (%s): Content shorter than span [%d,%d) without JS noise", i, c.ClauseKey, c.Start, c.End)
		}
	}
}

func TestParseChineseNumeral(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"一", 1, true},
		{"二", 2, true},
		{"两", 2, true},
		{"九", 9, true},
		{"十", 10, true},
		{"十一", 11, true},
		{"十九", 19, true},
		{"二十", 20, true},
		{"二十三", 23, true},
		{"九十九", 99, true},
		{"一百", 100, true},
		{"一百零一", 101, true},
		{"一百〇一", 101, true},
		{"一百一十", 110, true},
		{"一百一十五", 115, true},
		{"一百五", 150, true},
		{"二百零九", 209, true},
		{"九百九十九", 999, true},
		{"一千二百六十", 1260, true},
		{"一〇五", 105, true},
		{"二 十", 20, true},
		{"一 百 零 一", 101, true},
		{"1", 1, true},
		{"20", 20, true},
		{"105", 105, true},
		{"２０", 20, true},
		{"零", 0, true},
		{"", 0, false},
		{"甲", 0, false},
		{"十十", 0, false},
		{"百", 0, false},
		{"百百", 0, false},
		{"一二三四五", 0, false},
	}

	for _, tc := range cases {
		got, ok := parseChineseNumeral(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("parseChineseNumeral(%q) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

// Excerpts modeled on real corpus: 外资银行管理条例实施细则（2015修订 vs 2019修订）.
const waizi2015Excerpt = `《中华人民共和国外资银行管理条例实施细则》已经中国银监会2015年第4次主席会议修订通过。现予公布，自2015年9月1日起施行。
　第一章　总则
第一条　根据《中华人民共和国银行业监督管理法》、《中华人民共和国商业银行法》和《中华人民共和国外资银行管理条例》（以下简称《条例》），制定本细则。javascript:void(0);
第二条　《条例》所称国务院银行业监督管理机构是指中国银监会，所称银行业监督管理机构是指中国银监会及其派出机构。javascript:void(0);
第二章　设立与登记
第三条　《条例》和本细则所称审慎性条件，至少包括下列内容：javascript:void(0);
（一）具有良好的行业声誉和社会形象；javascript:void(0);
（二）具有良好的持续经营业绩，资产质量良好；javascript:void(0);
（三）管理层具有良好的专业素质和管理能力；javascript:void(0);
（四）具有健全的风险管理体系，能够有效控制各类风险；javascript:void(0);
（五）具有健全的内部控制制度和有效的管理信息系统；javascript:void(0);
（六）按照审慎会计原则编制财务会计报告，且会计师事务所对财务会计报告持无保留意见；javascript:void(0);
（七）无重大违法违规记录和因内部管理问题导致的重大案件；javascript:void(0);
（八）具有有效的人力资源管理制度，拥有高素质的专业人才；javascript:void(0);
（九）具有对中国境内机构活动进行管理、支持的经验和能力；javascript:void(0);
（十）具备有效的资本约束与资本补充机制；javascript:void(0);
（十一）具有健全的公司治理结构；javascript:void(0);
（十二）法律、行政法规和中国银监会规定的其他审慎性条件。javascript:void(0);
本条第（九）项、第（十）项、第（十一）项仅适用于外商独资银行及其股东、中外合资银行及其股东以及外国银行。javascript:void(0);
第四条　《条例》第十一条所称主要股东，是指持有拟设中外合资银行资本总额或者股份总额50%以上，或者不持有资本总额或者股份总额50%以上但有下列情形之一的商业银行：javascript:void(0);
（一）持有拟设中外合资银行半数以上的表决权；javascript:void(0);
（二）有权控制拟设中外合资银行的财务和经营政策；javascript:void(0);
（三）有权任免拟设中外合资银行董事会或者类似权力机构的多数成员；javascript:void(0);
（四）在拟设中外合资银行董事会或者类似权力机构有半数以上投票权。javascript:void(0);
拟设中外合资银行的主要股东应当将拟设中外合资银行纳入其并表范围。javascript:void(0);
第五条　有下列情形之一的，不得作为拟设外商独资银行、中外合资银行的股东：javascript:void(0);
（一）公司治理结构与机制存在明显缺陷；javascript:void(0);
（二）股权关系复杂或者透明度低；javascript:void(0);
（三）关联企业众多，关联交易频繁或者异常；javascript:void(0);
（四）核心业务不突出或者经营范围涉及行业过多；javascript:void(0);
（五）现金流量波动受经济环境影响较大；javascript:void(0);
（六）资产负债率、财务杠杆率高于行业平均水平；javascript:void(0);
（七）代他人持有外商独资银行、中外合资银行股权；javascript:void(0);
（八）其他对拟设银行产生重大不利影响的情形。javascript:void(0);`

const waizi2019Excerpt = `现公布修订后的《中华人民共和国外资银行管理条例实施细则》，自公布之日起施行。
第一章  总则
第一条  根据《中华人民共和国银行业监督管理法》、《中华人民共和国商业银行法》和《中华人民共和国外资银行管理条例》（以下简称《条例》），制定本细则。
第二条  《条例》所称国务院银行业监督管理机构是指中国银行保险监督管理委员会（以下简称银保监会），所称银行业监督管理机构是指银保监会及其派出机构。
第二章  设立与登记
第三条  《条例》和本细则所称审慎性条件，至少包括下列内容：
（一）具有良好的行业声誉和社会形象；
（二）具有良好的持续经营业绩，资产质量良好；
（三）管理层具有良好的专业素质和管理能力；
（四）具有健全的风险管理体系，能够有效控制各类风险；
（五）具有健全的内部控制制度和有效的管理信息系统；
（六）按照审慎会计原则编制财务会计报告，且会计师事务所对财务会计报告持无保留意见；
（七）无重大违法违规记录和因内部管理问题导致的重大案件；
（八）具有有效的人力资源管理制度，拥有高素质的专业人才；
（九）具有对中国境内机构活动进行管理、支持的经验和能力；
（十）具备有效的资本约束与资本补充机制；
（十一）具有健全的公司治理结构；
（十二）法律、行政法规和银保监会规定的其他审慎性条件。
本条第（九）项、第（十）项、第（十一）项仅适用于外商独资银行及其股东、中外合资银行及其股东以及外国银行。
第四条  《条例》第十一条所称主要股东，是指持有拟设中外合资银行资本总额或者股份总额50％以上，或者不持有资本总额或者股份总额50％以上，但依据拟设中外合资银行章程，符合下列情形的商业银行：
（一）持有拟设中外合资银行半数以上的表决权；
（二）有权控制拟设中外合资银行的财务和经营政策；
（三）有权任免拟设中外合资银行董事会或者类似权力机构的多数成员；
（四）在拟设中外合资银行董事会或者类似权力机构有半数以上投票权。
拟设中外合资银行的主要股东应当将拟设中外合资银行纳入其并表范围。
第五条  有下列情形之一的，不得作为拟设外商独资银行、中外合资银行的股东：
（一）公司治理结构与机制存在明显缺陷；
（二）股权关系复杂或者透明度低；
（三）关联企业众多，关联交易频繁或者异常；
（四）核心业务不突出或者经营范围涉及行业过多；
（五）现金流量波动受经济环境影响较大；
（六）资产负债率、财务杠杆率高于行业平均水平；
（七）以不符合法律、行政法规及监管规定的资金入股；
（八）代他人持有外商独资银行、中外合资银行股权；
（九）其他对拟设银行产生重大不利影响的情形。`

func TestRegulationSplitter_Statute2015And2019KeyStabilityAndJSStrip(t *testing.T) {
	cfg := SplitterConfig{
		ChunkSize:     512,
		ChunkOverlap:  80,
		Strategy:      StrategyRegulation,
		DocumentTitle: "中华人民共和国外资银行管理条例实施细则",
	}

	chunks2015, diag2015 := SplitWithDiagnostics(waizi2015Excerpt, cfg)
	if diag2015.SelectedTier != TierRegulation {
		t.Fatalf("2015 SelectedTier = %s, want %s (rejected=%+v)", diag2015.SelectedTier, TierRegulation, diag2015.Rejected)
	}
	assertRegulationOffsets(t, chunks2015, waizi2015Excerpt, true)

	chunks2019, diag2019 := SplitWithDiagnostics(waizi2019Excerpt, cfg)
	if diag2019.SelectedTier != TierRegulation {
		t.Fatalf("2019 SelectedTier = %s, want %s (rejected=%+v)", diag2019.SelectedTier, TierRegulation, diag2019.Rejected)
	}
	assertRegulationOffsets(t, chunks2019, waizi2019Excerpt, false)

	// ClauseKeys must be identical across 2015 and 2019 revisions (chapters never
	// appear in ClauseKey; full-width spaces and javascript:void(0); do not affect keys).
	wantKeys := []string{"preamble", "a1", "a2", "a3", "a4", "a5"}
	for label, cs := range map[string][]Chunk{"2015": chunks2015, "2019": chunks2019} {
		gotKeys := make([]string, len(cs))
		for i, c := range cs {
			gotKeys[i] = c.ClauseKey
		}
		if strings.Join(gotKeys, ",") != strings.Join(wantKeys, ",") {
			t.Errorf("%s ClauseKeys = %v, want %v", label, gotKeys, wantKeys)
		}
	}

	// Verify ContextHeader carries DocumentTitle and normalized chapter breadcrumb.
	if got, want := chunks2015[1].ContextHeader, "[《中华人民共和国外资银行管理条例实施细则》 > 第一章 总则 > 第一条]"; got != want {
		t.Errorf("a1 ContextHeader = %q, want %q", got, want)
	}
	if got, want := chunks2015[3].ContextHeader, "[《中华人民共和国外资银行管理条例实施细则》 > 第二章 设立与登记 > 第三条]"; got != want {
		t.Errorf("a3 ContextHeader = %q, want %q", got, want)
	}
}

func TestRegulationSplitter_StatuteItemPremiseInjectionAndTrailingParagraphK2(t *testing.T) {
	// Use a tight ChunkSize (180 < 211-rune 第五条 and < 395-rune 第三条) so both
	// 第三条 (12 items + trailing k2 paragraph) and 第五条 (8 items) split across
	// multiple chunks.
	cfg := SplitterConfig{
		ChunkSize:     180,
		ChunkOverlap:  0,
		Strategy:      StrategyRegulation,
		DocumentTitle: "中华人民共和国外资银行管理条例实施细则",
	}

	chunks, diag := SplitWithDiagnostics(waizi2015Excerpt, cfg)
	if diag.SelectedTier != TierRegulation {
		t.Fatalf("SelectedTier = %s, want %s (rejected=%+v)", diag.SelectedTier, TierRegulation, diag.Rejected)
	}
	assertRegulationOffsets(t, chunks, waizi2015Excerpt, true)

	var (
		sawA3K1WithPremise bool
		sawA3K2            bool
		sawA5WithPremise   bool
	)
	for _, c := range chunks {
		if c.ClauseKey == "a3.k1" && strings.Contains(c.Content, "（八）") {
			if strings.Contains(c.ContextHeader, "审慎性条件，至少包括下列内容：") {
				sawA3K1WithPremise = true
			} else {
				t.Errorf("isolated item chunk of a3.k1 missing lead-in premise in ContextHeader: %q", c.ContextHeader)
			}
		}
		if c.ClauseKey == "a3.k2" {
			sawA3K2 = true
			if !strings.Contains(c.Content, "本条第（九）项、第（十）项、第（十一）项仅适用于") {
				t.Errorf("a3.k2 unexpected content: %q", c.Content)
			}
			// Paragraph k2 is NOT an item of k1, so k1's premise must NOT leak into k2.
			if strings.Contains(c.ContextHeader, "审慎性条件，至少包括下列内容：") {
				t.Errorf("k1 premise leaked into trailing paragraph a3.k2 ContextHeader: %q", c.ContextHeader)
			}
		}
		if strings.HasPrefix(c.ClauseKey, "a5.k1") && strings.Contains(c.Content, "（七）") && !strings.Contains(c.Content, "第五条") {
			if strings.Contains(c.ContextHeader, "有下列情形之一的，不得作为拟设外商独资银行、中外合资银行的股东：") {
				sawA5WithPremise = true
			} else {
				t.Errorf("isolated item chunk of a5 missing premise in ContextHeader: %q", c.ContextHeader)
			}
		}
	}
	if !sawA3K1WithPremise {
		t.Errorf("expected split item chunk for a3.k1 with premise injection; chunks=%+v", chunkSummary(chunks))
	}
	if !sawA3K2 {
		t.Errorf("expected trailing paragraph after items to get ClauseKey a3.k2; chunks=%+v", chunkSummary(chunks))
	}
	if !sawA5WithPremise {
		t.Errorf("expected split item chunk for a5.k1 with shareholder prohibition premise; chunks=%+v", chunkSummary(chunks))
	}
}

func TestRegulationSplitter_StatuteDeepHierarchyAndParagraphLCA(t *testing.T) {
	doc := `第一编 银行业审慎监管规则
第一章 公司治理
第一节 股东与关联方管理
第十九条 商业银行应当建立健全公司治理架构，明确股东大会、董事会、监事会和高级管理层的职责边界，完善内部制约机制，确保决策科学高效、执行到位有效。
第 二十 条  商业银行申请开办创新业务，应当满足审慎性要求，并建立健全与业务复杂程度相匹配的内部控制与风险监测机制。
商业银行在业务开展期间应当对重大风险事项履行报告义务，具体包括下列情形：
（一）重大信用风险事件触发应急预案；
（二）重大操作风险事件导致核心系统中断超过规定时限；
（三）涉及跨境资金及重大关联交易的专项报告事项，商业银行应当建立穿透监测机制并严格按照下列细目履行报告义务：
1.单笔或者累计跨境资金划转金额达到监管机构规定的重点监测标准，且涉及高风险司法管辖区或者复杂交易结构的，应当于交易发生后两个工作日内提交详细风险评估报告、合规审查意见及缓释措施说明；
2.主要股东及其关联方通过多层嵌套资产管理产品、表外担保或者收益互换等方式变相占用商业银行授信额度，达到资本净额一定比例的，应当立即向董事会风险管理委员会和属地监管机构书面报告；
（四）监管机构规定的其他应当及时报告的重大风险事项。
第二十一条 商业银行违反本办法规定的，由国家金融监督管理总局及其派出机构责令限期改正，并依法采取相应监管措施。`

	cfg := SplitterConfig{
		ChunkSize:     140,
		ChunkOverlap:  0,
		Strategy:      StrategyRegulation,
		DocumentTitle: "《商业银行公司治理监管办法》",
	}

	chunks, diag := SplitWithDiagnostics(doc, cfg)
	if diag.SelectedTier != TierRegulation {
		t.Fatalf("SelectedTier = %s, want %s (rejected=%+v)", diag.SelectedTier, TierRegulation, diag.Rejected)
	}
	assertRegulationOffsets(t, chunks, doc, false)

	keys := make(map[string]Chunk)
	for _, c := range chunks {
		keys[c.ClauseKey] = c
	}

	// Verify OCR-broken "第 二十 条" parsed as a20 with deep sub-item a20.k2.x3.m1 and m2.
	if c, ok := keys["a20.k2.x3.m1"]; !ok {
		t.Errorf("expected key a20.k2.x3.m1; got chunks: %s", chunkSummary(chunks))
	} else {
		// Breadcrumb must include Part > Chapter > Section > Article without
		// putting Part/Chapter/Section into ClauseKey.
		if !strings.Contains(c.ContextHeader, "第一编 银行业审慎监管规则 > 第一章 公司治理 > 第一节 股东与关联方管理 > 第二十条") {
			t.Errorf("a20.k2.x3.m1 breadcrumb missing part/chapter/section: %q", c.ContextHeader)
		}
		if !strings.Contains(c.ContextHeader, "严格按照下列细目履行报告义务：") {
			t.Errorf("a20.k2.x3.m1 missing item premise in ContextHeader: %q", c.ContextHeader)
		}
	}
	if _, ok := keys["a20.k2.x3.m2"]; !ok {
		t.Errorf("expected key a20.k2.x3.m2; got chunks: %s", chunkSummary(chunks))
	}

	// Also verify short sibling paragraphs inside an oversized article merge under LCA a20.
	shortSiblingDoc := `第一章 总则
第十九条 商业银行应当遵守审慎经营规则，建立全面风险管理体系，有效识别、计量、监测和控制各类风险。
第二十条 第一款短内容，明确内部审计部门独立向董事会报告工作。
第二款短内容，明确合规部门负责对新产品和新业务进行合规审查。
第三款长内容：` + strings.Repeat("商业银行应当按照监管规定持续完善风险计量模型，定期开展压力测试并留存完整的验证记录与审计轨迹。", 6) + `
第二十一条 本办法自发布之日起施行，原有相关规定与本办法不一致的，以本办法为准。`

	siblingChunks, siblingDiag := SplitWithDiagnostics(shortSiblingDoc, SplitterConfig{
		ChunkSize:    200,
		ChunkOverlap: 0,
		Strategy:     StrategyRegulation,
	})
	if siblingDiag.SelectedTier != TierRegulation {
		t.Fatalf("siblingDiag SelectedTier = %s, want regulation", siblingDiag.SelectedTier)
	}
	assertRegulationOffsets(t, siblingChunks, shortSiblingDoc, false)

	foundMergedA20 := false
	k3Count := 0
	for _, c := range siblingChunks {
		if c.ClauseKey == "a20" && strings.Contains(c.Content, "第一款短内容") && strings.Contains(c.Content, "第二款短内容") {
			foundMergedA20 = true
		}
		if c.ClauseKey == "a20.k3" {
			k3Count++
		}
	}
	if !foundMergedA20 {
		t.Errorf("expected short sibling paragraphs k1+k2 to merge under LCA a20; got %s", chunkSummary(siblingChunks))
	}
	if k3Count < 2 {
		t.Errorf("expected long paragraph k3 split across >=2 chunks sharing ClauseKey a20.k3; got %d (%s)", k3Count, chunkSummary(siblingChunks))
	}
}

func TestRegulationSplitter_TermDefinitionArticleAndTrailingQA(t *testing.T) {
	// Excerpt modeled on 《非银行支付机构客户备付金存管办法》.
	doc := `第一章  总则
第一条  为规范非银行支付机构客户备付金管理，保障当事人合法权益，促进支付行业健康有序发展，制定本办法。
第二条  本办法适用于客户备付金的存放、归集、使用、划转等存管活动。
第三条  本办法下列用语的含义：
客户备付金，是指非银行支付机构为办理客户委托的支付业务而实际收到的预收待付货币资金。
备付金集中存管账户，是指非银行支付机构在中国人民银行开立的专门存放客户备付金的账户。
特定业务待结算资金，是指非银行支付机构为客户办理跨境人民币支付、基金销售支付、跨境外汇支付等特定业务时，已从备付金集中存管账户付出或者尚未向备付金集中存管账户归集的待付资金。
特定业务银行，是指满足本办法第二十三条的规定，具备相关业务资质，为非银行支付机构提供特定业务待结算资金存管等服务的商业银行。
备付金主监督机构，是指符合本办法第二十一条的规定，负责对非银行支付机构所有客户备付金信息进行归集、核对并监督的清算机构。
中国人民银行分支机构，是指中国人民银行副省级城市中心支行以上分支机构。
第五十四条  本办法自2021年3月1日起施行，《支付机构客户备付金存管办法》同时废止。
中国人民银行有关部门负责人就《非银行支付机构客户备付金存管办法》有关问题答记者问
一、《非银行支付机构客户备付金存管办法》与原备付金办法有什么不同？
答：与原备付金办法相比，《办法》明确规定备付金全额集中交存至人民银行或符合规定的商业银行，并强化了清算机构监督职责。`

	cfg := SplitterConfig{
		ChunkSize:     260,
		ChunkOverlap:  0,
		Strategy:      StrategyRegulation,
		DocumentTitle: "非银行支付机构客户备付金存管办法",
	}

	chunks, diag := SplitWithDiagnostics(doc, cfg)
	if diag.SelectedTier != TierRegulation {
		t.Fatalf("SelectedTier = %s, want regulation (rejected=%+v)", diag.SelectedTier, diag.Rejected)
	}
	assertRegulationOffsets(t, chunks, doc, false)

	a3Chunks := 0
	a3SecondHasPremise := false
	for _, c := range chunks {
		if c.ClauseKey == "a3" {
			a3Chunks++
			if a3Chunks >= 2 && strings.Contains(c.ContextHeader, "本办法下列用语的含义：") {
				a3SecondHasPremise = true
			}
		}
		if c.ClauseKey == "a54" && strings.Contains(c.Content, "答记者问") {
			t.Errorf("trailing Q&A leaked into a54: %q", c.Content)
		}
	}
	if a3Chunks < 2 || !a3SecondHasPremise {
		t.Errorf("expected term-definition article a3 split across >=2 chunks with premise injection; got a3Chunks=%d premise=%v\n%s",
			a3Chunks, a3SecondHasPremise, chunkSummary(chunks))
	}
}

func TestRegulationSplitter_FilingSingleReportS3qII(t *testing.T) {
	// Excerpt modeled on S3q_II《金融资产管理公司（法人）资本充足率汇总表》填报说明.
	doc := `S3q_II《金融资产管理公司（法人）资本充足率汇总表》
填报说明
第一部分：引言
本报表依据《金融资产管理公司资本管理办法（试行）》制定。本报表集中反映填报机构法人口径的信用风险、市场风险和操作风险不同方法的暴露情况。
第二部分：一般说明
1．报表名称：金融资产管理公司（法人）资本充足率汇总表。
2．填报机构：金融资产管理公司。
3．报送口径、频度及时间：境内分支机构汇总数据（季报）为季后18日内。
4．数据单位：万元、百分比。
第三部分：具体说明
本表[1.核心一级资本净额]、[2.一级资本净额]和[3.资本净额]与《金融资产管理公司（法人）合格资本情况表》的相关项目保持一致。
[4.信用风险加权资产]：为[4.1表内风险加权资产]与[4.2表外风险加权资产]之和。
[4.1表内风险加权资产]：是指填报机构采用权重法计算的表内风险加权资产的总额。
[其中：4.1.1资产证券化表内风险暴露]：指填报机构因从事资产证券化业务而形成的表内风险暴露，包括但不限于资产支持证券、住房抵押贷款证券、信用增级、流动性便利、利率或货币互换、信用衍生工具和分档次抵补。
[Y.1交易账户总头寸]：指填报机构交易账户中的总头寸（多头头寸加上空头头寸的绝对值），包括为交易目的或对冲交易账户其它项目的风险而持有的金融工具和商品头寸。为交易目的而持有的头寸是指短期内有目的地持有以便出售，或从实际或预期的短期价格波动中获利，或锁定套利的头寸。
填报机构应制定清晰的非交易账户和交易账户划分标准，明确纳入交易账户的金融工具和商品头寸以及在两个账户间划转的条件，确保执行的一致性，并经高级管理层批准后持续执行。
交易账户中的金融工具和商品头寸原则上应满足以下条件：（一）在交易方面不受任何限制，可以随时平盘；（二）能够完全对冲以规避风险；（三）能够准确估值，通常按市场价格计价，当缺乏可参考的市场价格时，可以按模型定价。
[6.1.1最近第一年]:指报告期之前最近的第一个完整的自然年度。本项目在法人口径下应等于对应年份《G04利润表》中的相关收入加总合计数。
[6.1.2最近第二年]:指报告期之前最近的第二个完整的自然年度。
[6.1.3最近第三年]:指报告期之前最近的第三个完整的自然年度。
第四部分：核对关系
（1）表内核对关系
[4.]=[4.1]+[4.2]
[4.1]≥[4.1.1]
[Y.]=IF((Y.1>800000),IF(Y.1>(Y.2×5%),1,0),0)
（2）表间核对关系
[1.A]=S3q_I[8.1A]`

	cfg := SplitterConfig{
		ChunkSize:    220,
		ChunkOverlap: 0,
		Strategy:     StrategyRegulation,
	}
	chunks, diag := SplitWithDiagnostics(doc, cfg)
	if diag.SelectedTier != TierRegulation {
		t.Fatalf("SelectedTier = %s, want regulation (rejected=%+v)", diag.SelectedTier, diag.Rejected)
	}
	assertRegulationOffsets(t, chunks, doc, false)

	keyCounts := make(map[string]int)
	for _, c := range chunks {
		keyCounts[c.ClauseKey]++
	}

	for _, mustHave := range []string{"part1", "part2", "part3", "i4.1.1", "iY.1", "i6.1", "part4"} {
		if keyCounts[mustHave] == 0 {
			t.Errorf("missing expected ClauseKey %q; got %s", mustHave, chunkSummary(chunks))
		}
	}
	// Long indicator iY.1 should split into multiple chunks sharing ClauseKey "iY.1".
	if keyCounts["iY.1"] < 2 {
		t.Errorf("expected iY.1 to span >=2 chunks, got %d (%s)", keyCounts["iY.1"], chunkSummary(chunks))
	}
	// Validation formulas in 第四部分：核对关系 must NOT create fake indicator keys like "i1.A".
	if keyCounts["i1.A"] > 0 {
		t.Errorf("formula line [1.A]=S3q_I[8.1A] must not generate an indicator clause")
	}
}

func TestRegulationSplitter_FilingMultiReportAnthologyWithTOCSkipAndBlockHeaders(t *testing.T) {
	// Excerpt combining TOC skipping (with trailing page numbers), multi-report
	// anthology prefixes (G4F / G4E), duplicate-key disambiguation, and block-style
	// indicator headers ([8．贴现及买断式转贴现]).
	doc := `目 录
G4F《资本底线计算表》填报说明2
3.2.2 表内贷款资产及负债22
G4E《信用风险内部评级法汇总表》填报说明8

G4F《资本底线计算表》填报说明
第一部分：引言
本报表依据《商业银行资本管理办法》（以下简称《办法》）制定，集中反映按照资本计量其他方法计算的资本底线和按照资本计量高级方法计算的资本要求。
第三部分：具体说明
[1.1.1信用风险加权资产]：本项目反映填报机构按照《办法》规定的权重法计量的信用风险（包括交易对手信用风险）风险加权资产总额。
[8．贴现及买断式转贴现]
本项目反映填报机构对持票人持有的未到期商业汇票进行贴现以及通过买断式转贴现方式买入的票据融资余额，不包含回购式转贴现业务。

G4E《信用风险内部评级法汇总表》填报说明
第一部分：引言
本报表集中反映填报机构采用信用风险内部评级法计量的各类信用风险暴露及风险加权资产汇总情况，适用于经监管核准实施高级方法的商业银行。
第三部分：具体说明
[4.2.1合格交易者循环零售]：合格交易者循环零售风险暴露是指在过去三年内最近12个账款金额大于0的账单周期，均按照事先约定的还款规则全额偿还的信用卡零售循环风险暴露。
[4.2.1一般循环零售]：一般循环零售风险暴露是指合格交易者循环零售风险暴露之外的其他合格循环零售风险暴露，应当按照组合方式审慎计量风险参数。`

	cfg := SplitterConfig{
		ChunkSize:    240,
		ChunkOverlap: 0,
		Strategy:     StrategyRegulation,
	}
	chunks, diag := SplitWithDiagnostics(doc, cfg)
	if diag.SelectedTier != TierRegulation {
		t.Fatalf("SelectedTier = %s, want regulation (rejected=%+v)", diag.SelectedTier, diag.Rejected)
	}
	assertRegulationOffsets(t, chunks, doc, false)

	keys := make(map[string]Chunk)
	for _, c := range chunks {
		if strings.Contains(c.Content, "目 录") || strings.Contains(c.Content, "填报说明2") || strings.Contains(c.Content, "资产及负债22") {
			t.Errorf("TOC entry leaked into chunk %s: %q", c.ClauseKey, c.Content)
		}
		keys[c.ClauseKey] = c
	}

	for _, want := range []string{"G4F.part1", "G4F.i1.1.1", "G4F.i8", "G4E.part1", "G4E.i4.2.1", "G4E.i4.2.1#2"} {
		if _, ok := keys[want]; !ok {
			t.Errorf("missing expected multi-report key %q; got %s", want, chunkSummary(chunks))
		}
	}
	if !strings.Contains(keys["G4F.i8"].Content, "不包含回购式转贴现业务") {
		t.Errorf("block-style header [8．贴现及买断式转贴现] lost its body: %q", keys["G4F.i8"].Content)
	}
}

func TestRegulationSplitter_NoticeOutlineAndAttachmentWithTable(t *testing.T) {
	// Excerpt modeled on 银办发〔2018〕96号 + 附件1 table + 附件2 statute numbering restart.
	doc := `中国人民银行办公厅关于进一步完善跨境资金流动管理支持金融市场开放有关事宜的通知（银办发〔2018〕96号）
各分支机构、各商业银行：
为进一步完善跨境资金流动管理，推进金融市场开放，现就有关事项通知如下：
一、境外人民币业务清算行和境外人民币业务参加行可在现行政策框架之内开展同业拆借、跨境账户融资、银行间债券市场债券回购交易等业务，为离岸市场人民币业务发展提供流动性支持。
二、自本通知发布之日起，港澳人民币业务清算行存放中国人民银行深圳市中心支行和珠海市中心支行清算账户人民币存款的存款准备金率调整为零。
三、进一步完善沪深港通资金汇兑机制，便利境外投资者选择使用人民币或者外币进行投资：
（一）境外投资者可通过证券公司或经纪商在香港人民币业务清算行及经批准可进入境内银行间外汇市场进行交易的境外人民币业务参加行办理外汇资金兑换和外汇风险对冲业务，并纳入人民币购售业务管理，相关机构应当落实下列细化管理要求：
1.香港结算行应当建立健全客户身份识别与交易背景核查机制，对每笔跨境资金兑换与外汇风险对冲业务逐笔核验真实交易背景，完善反洗钱及反恐怖融资监测模型，留存相关交易凭证和资金流向记录至少五年以备核查。
2.香港结算行应当按月向中国人民银行及其分支机构报送人民币购售业务开展情况统计报表、头寸平盘明细以及异常跨境资金流动风险监测分析报告，遇有重大市场波动或异常大额资金进出时应当于当日履行专项报告义务。
（二）香港结算行为境外投资者办理人民币购售业务时，应确保与其相关的境外投资者在本机构的资金兑换和外汇风险对冲，是基于内地与香港股票市场交易互联互通机制下的真实合理需求。
四、本通知自发布之日起施行，此前相关规定与本通知不一致的，以本通知为准。
附件：
1.跨境人民币业务报送模板（略）

附件1
净稳定资金比例定量信息披露模板
| 项目序号 | 指标名称 | 折算率 |
| --- | --- | --- |
| 一、可用稳定资金 | 监管资本 | 100% |
| 二、所需稳定资金 | 合格优质流动性资产 | 5% |
注：上表所称无期限项目包括拥有永久期限的资本和活期存款。

附件2 配套实施细则
第一条 本细则用于规范跨境资金汇兑统计报送口径，确保数据真实准确完整。
第二条 境内托管银行应当按日向人民币跨境收付信息管理系统报送资金汇划明细数据。
第三条 违反本细则报送要求的，中国人民银行及其分支机构依法采取通报批评或约谈措施。`

	cfg := SplitterConfig{
		ChunkSize:     180,
		ChunkOverlap:  0,
		Strategy:      StrategyRegulation,
		DocumentTitle: "跨境资金流动管理通知",
	}

	chunks, diag := SplitWithDiagnostics(doc, cfg)
	if diag.SelectedTier != TierRegulation {
		t.Fatalf("SelectedTier = %s, want regulation (rejected=%+v)", diag.SelectedTier, diag.Rejected)
	}
	assertRegulationOffsets(t, chunks, doc, false)

	keys := make(map[string]Chunk)
	for _, c := range chunks {
		keys[c.ClauseKey] = c
	}

	for _, want := range []string{"preamble", "s1", "s2", "s3.p1.m1", "s3.p1.m2", "s3.p2", "s4", "att1", "att2.a1", "att2.a2", "att2.a3"} {
		if _, ok := keys[want]; !ok {
			t.Errorf("missing expected key %q; got %s", want, chunkSummary(chunks))
		}
	}

	// Verify table inside 附件1 stays intact and table row "| 一、可用稳定资金 |" did
	// NOT create a fake outline clause att1.s1.
	if _, bad := keys["att1.s1"]; bad {
		t.Errorf("Markdown table row inside 附件1 falsely parsed as att1.s1")
	}
	if !strings.Contains(keys["att1"].Content, "| 一、可用稳定资金 | 监管资本 | 100% |") {
		t.Errorf("att1 lost Markdown table content: %q", keys["att1"].Content)
	}
	// Verify premise injection on s3.p2.
	if !strings.Contains(keys["s3.p2"].ContextHeader, "进一步完善沪深港通资金汇兑机制") {
		t.Errorf("s3.p2 missing parent premise in ContextHeader: %q", keys["s3.p2"].ContextHeader)
	}
}

func TestRegulationSplitter_FallbackForUnstructuredAndFewMarkers(t *testing.T) {
	t.Run("plain prose falls back to standard chain", func(t *testing.T) {
		prose := strings.Repeat("这是一段普通的非监管说明文档，不包含条文编号或者报表指标结构，用于验证回退机制是否工作正常。", 20)
		cfg := SplitterConfig{
			ChunkSize:    200,
			ChunkOverlap: 20,
			Strategy:     StrategyRegulation,
		}
		chunks, diag := SplitWithDiagnostics(prose, cfg)
		if len(chunks) == 0 {
			t.Fatal("expected fallback chunks for unstructured prose")
		}
		if diag.SelectedTier == TierRegulation {
			t.Fatalf("unstructured prose must not select TierRegulation")
		}
		if len(diag.TierChain) < 2 || diag.TierChain[0] != TierRegulation {
			t.Errorf("expected TierRegulation first in chain, got %v", diag.TierChain)
		}
		for i, c := range chunks {
			if c.ClauseKey != "" || c.ClauseLabel != "" {
				t.Errorf("fallback chunk[%d] should have empty ClauseKey/Label, got %q/%q", i, c.ClauseKey, c.ClauseLabel)
			}
		}
		if specs := ExtractRegulationClauses(chunks); specs != nil {
			t.Errorf("ExtractRegulationClauses on fallback chunks = %+v, want nil", specs)
		}
	})

	t.Run("fewer than 3 outline markers falls back", func(t *testing.T) {
		doc := "一、第一点说明，介绍项目整体背景与业务目标。\n\n二、第二点说明，介绍系统实施里程碑与验收安排。" +
			strings.Repeat("补充普通段落内容。", 40)
		chunks, diag := SplitWithDiagnostics(doc, SplitterConfig{
			ChunkSize: 200,
			Strategy:  StrategyRegulation,
		})
		if len(chunks) == 0 {
			t.Fatal("expected fallback chunks")
		}
		if diag.SelectedTier == TierRegulation {
			t.Errorf("fewer than 3 outline markers must fall back, got TierRegulation")
		}
	})

	t.Run("auto strategy keeps existing behavior on statutes", func(t *testing.T) {
		_, diag := SplitWithDiagnostics(waizi2019Excerpt, SplitterConfig{
			ChunkSize: 300,
			Strategy:  StrategyAuto,
		})
		if diag.SelectedTier == TierRegulation {
			t.Errorf("StrategyAuto must NOT select TierRegulation")
		}
		for _, tier := range diag.TierChain {
			if tier == TierRegulation {
				t.Errorf("StrategyAuto TierChain must not include TierRegulation: %v", diag.TierChain)
			}
		}
	})
}

func TestRegulationSplitter_TokenLimitAndExtractRegulationClauses(t *testing.T) {
	const tokenLimit = 180
	budget := CharsForTokenLimit(tokenLimit, LangChinese)

	cfg := SplitterConfig{
		ChunkSize:     1000,
		ChunkOverlap:  0,
		TokenLimit:    tokenLimit,
		Languages:     []string{LangChinese},
		Strategy:      StrategyRegulation,
		DocumentTitle: "外资银行管理条例实施细则",
	}

	chunks, diag := SplitWithDiagnostics(waizi2019Excerpt, cfg)
	if diag.SelectedTier != TierRegulation {
		t.Fatalf("SelectedTier = %s, want regulation (rejected=%+v)", diag.SelectedTier, diag.Rejected)
	}
	assertChunkEmbeddingBudget(t, chunks, budget)
	assertRegulationOffsets(t, chunks, waizi2019Excerpt, false)

	specs := ExtractRegulationClauses(chunks)
	if len(specs) == 0 {
		t.Fatal("expected extracted RegulationClauseSpecs")
	}
	seen := make(map[string]bool)
	for i, sp := range specs {
		if sp.Ordinal != i {
			t.Errorf("spec[%d] Ordinal = %d, want %d", i, sp.Ordinal, i)
		}
		if seen[sp.ClauseKey] {
			t.Errorf("duplicate ClauseKey in ExtractRegulationClauses: %q", sp.ClauseKey)
		}
		seen[sp.ClauseKey] = true
		if len(sp.ContentHash) != 64 {
			t.Errorf("spec[%d] (%s) ContentHash len = %d, want 64", i, sp.ClauseKey, len(sp.ContentHash))
		}
		if utf8.RuneCountInString(sp.Label) == 0 || utf8.RuneCountInString(sp.Label) > 64 {
			t.Errorf("spec[%d] (%s) invalid Label len: %q", i, sp.ClauseKey, sp.Label)
		}
		if strings.ContainsRune(sp.Breadcrumb, '\n') {
			t.Errorf("spec[%d] (%s) Breadcrumb should be single-line structural path, got %q", i, sp.ClauseKey, sp.Breadcrumb)
		}
	}

	// Deterministic across repeated invocations.
	specsAgain := ExtractRegulationClauses(Split(waizi2019Excerpt, cfg))
	if len(specsAgain) != len(specs) {
		t.Fatalf("non-deterministic clause count: %d vs %d", len(specsAgain), len(specs))
	}
	for i := range specs {
		if specs[i] != specsAgain[i] {
			t.Errorf("non-deterministic spec[%d]: %+v vs %+v", i, specs[i], specsAgain[i])
		}
	}
}

func TestRegulationSplitter_SplitParentChildPreservesOffsetsAndKeys(t *testing.T) {
	base := SplitterConfig{
		ChunkSize:     512,
		ChunkOverlap:  40,
		Strategy:      StrategyRegulation,
		DocumentTitle: "外资银行管理条例实施细则",
	}
	parentCfg, childCfg := DeriveParentChildConfigs(base, 1200, 300)
	if parentCfg.DocumentTitle != base.DocumentTitle || childCfg.DocumentTitle != base.DocumentTitle {
		t.Fatalf("DocumentTitle not propagated by DeriveParentChildConfigs: parent=%q child=%q",
			parentCfg.DocumentTitle, childCfg.DocumentTitle)
	}

	res := SplitParentChild(waizi2019Excerpt, parentCfg, childCfg)
	if len(res.Children) == 0 {
		t.Fatal("expected child chunks")
	}
	totalRunes := utf8.RuneCountInString(waizi2019Excerpt)
	sawClauseKey := false
	for i, child := range res.Children {
		if child.Start < 0 || child.End <= child.Start || child.End > totalRunes {
			t.Errorf("child[%d]: invalid source offsets [%d,%d) for total %d", i, child.Start, child.End, totalRunes)
		}
		if child.ClauseKey != "" {
			sawClauseKey = true
		}
		// Breadcrumbs must not duplicate identical bracketed headers.
		lines := strings.Split(child.ContextHeader, "\n")
		if len(lines) >= 2 && lines[0] == lines[1] {
			t.Errorf("child[%d]: duplicated ContextHeader lines: %q", i, child.ContextHeader)
		}
	}
	if !sawClauseKey {
		t.Errorf("expected at least one child chunk with ClauseKey set")
	}
}

func TestRegulationSplitter_MarkdownWrappedAndAmendmentReferenceGuard(t *testing.T) {
	doc := `## 第一章 总则
**第一条** 为规范商业银行风险管理行为，提升审慎经营水平，根据国家有关法律法规制定本办法。
第二条 本办法适用于在中华人民共和国境内依法设立的商业银行及政策性银行。
第三条 第十二条修改为：“商业银行资本充足率不得低于监管最低要求。”上述修订说明作为正文段落，不得被误拆为第十二条。
第四条 商业银行违反本办法规定的，监管机构依法采取审慎监管措施。`

	chunks, diag := SplitWithDiagnostics(doc, SplitterConfig{
		ChunkSize:     512,
		Strategy:      StrategyRegulation,
		DocumentTitle: "风险管理办法",
	})
	if diag.SelectedTier != TierRegulation {
		t.Fatalf("SelectedTier = %s, want regulation (rejected=%+v)", diag.SelectedTier, diag.Rejected)
	}
	assertRegulationOffsets(t, chunks, doc, false)

	// Confirm amendment prose line inside 第三条 did NOT create a bogus a12 chunk.
	wantKeys := []string{"a1", "a2", "a3", "a4"}
	gotKeys := make([]string, len(chunks))
	for i, c := range chunks {
		gotKeys[i] = c.ClauseKey
	}
	if strings.Join(gotKeys, ",") != strings.Join(wantKeys, ",") {
		t.Errorf("ClauseKeys = %v, want %v", gotKeys, wantKeys)
	}
}

func TestLCAClauseKey(t *testing.T) {
	cases := []struct {
		a, b, parent, want string
	}{
		{"a20", "a20", "", "a20"},
		{"a20.k1", "a20.k2", "a20", "a20"},
		{"a20.k2.x1", "a20.k2.x3", "a20.k2", "a20.k2"},
		{"a20.k2.x3.m1", "a20.k2.x3.m2", "a20.k2.x3", "a20.k2.x3"},
		{"att1.a1", "att1.a2", "att1", "att1"},
		{"i6.1.2", "i6.1.3", "part3", "i6.1"},
		{"i4", "i4.1", "part3", "i4"},
		{"G4F.i1.1.1", "G4F.i1.1.2", "G4F.part3", "G4F.i1.1"},
		{"G4F.i1", "G4F.i2", "G4F.part3", "G4F.part3"},
		{"G4E.i4.2.1", "G4E.i4.2.1#2", "G4E.part3", "G4E.i4.2"},
		{"a1", "a2", "", ""},
	}
	for _, tc := range cases {
		if got := lcaClauseKey(tc.a, tc.b, tc.parent); got != tc.want {
			t.Errorf("lcaClauseKey(%q, %q, %q) = %q, want %q", tc.a, tc.b, tc.parent, got, tc.want)
		}
	}
}

func TestRegulationSplitter_Pass2TinyStatutePreservesRangeClauseKeysAndPreamble(t *testing.T) {
	t.Run("short-article statute triggers Pass-2 without wiping keys or swallowing preamble", func(t *testing.T) {
		doc := `银行业金融机构内部控制简明规定（试行），现予公布并自公布之日起施行。
第一章 总则
第一条 为规范内部控制管理，制定本规定。
第二条 本规定适用于境内银行业金融机构。
第三条 监管机构依法实施监督检查工作。
第二章 附则
第四条 金融机构应当建立合规问责机制。
第五条 本规定由金融监管部门负责解释。
第六条 本规定自印发之日起正式施行。`

		chunks, diag := SplitWithDiagnostics(doc, SplitterConfig{
			ChunkSize:     512,
			ChunkOverlap:  0,
			Strategy:      StrategyRegulation,
			DocumentTitle: "内部控制简明规定",
		})
		if diag.SelectedTier != TierRegulation {
			t.Fatalf("SelectedTier = %s, want regulation (rejected=%+v)", diag.SelectedTier, diag.Rejected)
		}
		assertRegulationOffsets(t, chunks, doc, false)

		if len(chunks) < 2 {
			t.Fatalf("expected preamble + merged body chunks, got %d: %s", len(chunks), chunkSummary(chunks))
		}
		if chunks[0].ClauseKey != "preamble" {
			t.Fatalf("expected chunks[0] to keep preamble separate, got %q (%q)", chunks[0].ClauseKey, chunks[0].Content)
		}
		if strings.Contains(chunks[0].Content, "第一条") {
			t.Errorf("preamble must not be coalesced with 第一条: %q", chunks[0].Content)
		}

		sawRangeKey := false
		for i, c := range chunks {
			if c.ClauseKey == "" || c.ClauseLabel == "" {
				t.Errorf("chunk[%d] has empty ClauseKey=%q or ClauseLabel=%q", i, c.ClauseKey, c.ClauseLabel)
			}
			if utf8.RuneCountInString(c.ClauseLabel) > 64 {
				t.Errorf("chunk[%d] ClauseLabel exceeds 64 runes: %q", i, c.ClauseLabel)
			}
			if strings.Count(c.ClauseKey, "-") > 1 {
				t.Errorf("chunk[%d] chained range key %q; expected single start-end range", i, c.ClauseKey)
			}
			if strings.Contains(c.ClauseKey, "-") {
				sawRangeKey = true
				if !strings.Contains(c.ClauseLabel, "—") {
					t.Errorf("chunk[%d] range key %q missing range dash in ClauseLabel %q", i, c.ClauseKey, c.ClauseLabel)
				}
			}
		}
		if !sawRangeKey {
			t.Errorf("expected Pass-2 coalescing to produce range ClauseKey (e.g. a1-a3); got %s", chunkSummary(chunks))
		}

		specs := ExtractRegulationClauses(chunks)
		if len(specs) != len(chunks) {
			t.Errorf("ExtractRegulationClauses dropped chunks: got %d specs for %d chunks (%s)",
				len(specs), len(chunks), chunkSummary(chunks))
		}
		// Verify every article from 第一条 through 第六条 is represented across chunks.
		allBody := ""
		for _, c := range chunks[1:] {
			allBody += c.Content + "\n"
		}
		for _, art := range []string{"第一条", "第二条", "第三条", "第四条", "第五条", "第六条"} {
			if !strings.Contains(allBody, art) {
				t.Errorf("merged chunks missing %s", art)
			}
		}
	})

	t.Run("short official notice triggers Pass-2 with range keys and separate preamble", func(t *testing.T) {
		doc := `关于加强数据报送质量管理的通知（银发〔2024〕10号），各机构请遵照执行。
一、明确数据报送牵头管理部门。
二、完善报送前校验核对机制。
三、严格落实按期报送时限要求。
四、强化异常数据问责整改力度。
五、本通知自发布之日起施行。`

		chunks, diag := SplitWithDiagnostics(doc, SplitterConfig{
			ChunkSize:     512,
			ChunkOverlap:  0,
			Strategy:      StrategyRegulation,
			DocumentTitle: "数据报送质量管理通知",
		})
		if diag.SelectedTier != TierRegulation {
			t.Fatalf("SelectedTier = %s, want regulation (rejected=%+v)", diag.SelectedTier, diag.Rejected)
		}
		assertRegulationOffsets(t, chunks, doc, false)

		if chunks[0].ClauseKey != "preamble" {
			t.Fatalf("expected chunks[0] == preamble, got %q", chunks[0].ClauseKey)
		}
		if strings.Contains(chunks[0].Content, "一、") {
			t.Errorf("preamble must not merge with s1: %q", chunks[0].Content)
		}
		for i, c := range chunks {
			if c.ClauseKey == "" || c.ClauseLabel == "" {
				t.Errorf("chunk[%d] has empty ClauseKey=%q or ClauseLabel=%q", i, c.ClauseKey, c.ClauseLabel)
			}
			if strings.Count(c.ClauseKey, "-") > 1 {
				t.Errorf("chunk[%d] chained range key %q", i, c.ClauseKey)
			}
		}
		specs := ExtractRegulationClauses(chunks)
		if len(specs) == 0 {
			t.Fatalf("ExtractRegulationClauses returned empty for Pass-2 coalesced notice")
		}
	})
}

func TestRegulationSplitter_SplitParentChildLargeParentPreservesAllClauseKeys(t *testing.T) {
	// Multi-chapter statute with large parentSize=4096 (forces Pass-2 "all chunks
	// far below target size" on parents, including across chapters) and childSize=256.
	doc := waizi2019Excerpt + `
第三章  监督与处罚
第六条  银保监会及其派出机构依法对外资银行实施持续非现场监管和现场检查，外资银行应当积极配合并如实提供相关资料。
第七条  外资银行违反本细则有关规定的，银保监会及其派出机构依照《中华人民共和国银行业监督管理法》有关规定采取审慎监管措施。`

	base := SplitterConfig{
		ChunkSize:     512,
		ChunkOverlap:  40,
		Strategy:      StrategyRegulation,
		DocumentTitle: "外资银行管理条例实施细则",
	}
	parentCfg, childCfg := DeriveParentChildConfigs(base, 4096, 256)

	res, diag := SplitParentChildWithDiagnostics(doc, parentCfg, childCfg)
	if diag == nil || diag.SelectedTier != TierRegulation {
		t.Fatalf("parent SelectedTier = %+v, want TierRegulation", diag)
	}
	if len(res.Parents) == 0 || len(res.Children) == 0 {
		t.Fatalf("expected non-empty parents (%d) and children (%d)", len(res.Parents), len(res.Children))
	}

	totalRunes := utf8.RuneCountInString(doc)
	for i, p := range res.Parents {
		if p.ClauseKey == "" || p.ClauseLabel == "" {
			t.Errorf("parent[%d] has empty ClauseKey=%q or ClauseLabel=%q", i, p.ClauseKey, p.ClauseLabel)
		}
		if strings.Count(p.ClauseKey, "-") > 1 {
			t.Errorf("parent[%d] chained range key %q", i, p.ClauseKey)
		}
	}

	childChunks := make([]Chunk, len(res.Children))
	for i, ch := range res.Children {
		childChunks[i] = ch.Chunk
		if ch.Start < 0 || ch.End <= ch.Start || ch.End > totalRunes {
			t.Errorf("child[%d]: invalid source offsets [%d,%d) for total %d", i, ch.Start, ch.End, totalRunes)
		}
		if ch.ClauseKey == "" || ch.ClauseLabel == "" {
			t.Errorf("child[%d] has empty ClauseKey=%q or ClauseLabel=%q (content=%q)", i, ch.ClauseKey, ch.ClauseLabel, ch.Content)
		}
		if strings.Count(ch.ClauseKey, "-") > 1 {
			t.Errorf("child[%d] chained range key %q", i, ch.ClauseKey)
		}
	}

	specs := ExtractRegulationClauses(childChunks)
	if len(specs) == 0 {
		t.Fatal("ExtractRegulationClauses returned empty on SplitParentChild children")
	}
	specKeys := make(map[string]bool, len(specs))
	for _, sp := range specs {
		specKeys[sp.ClauseKey] = true
	}
	for i, ch := range childChunks {
		if !specKeys[ch.ClauseKey] {
			t.Errorf("child[%d] key %q missing from ExtractRegulationClauses", i, ch.ClauseKey)
		}
	}
}

func TestRegulationSplitter_StrikethroughRepealedWordDoc(t *testing.T) {
	// Mirrors Docx2Parser output for struck-through archived Word statutes
	// (e.g. 2015 外资银行管理条例实施细则).
	doc := strings.Join([]string{
		"# 中华人民共和国外资银行管理条例实施细则（2015修订）",
		"~~第一章　总则~~",
		"**~~第一条~~**~~根据《中华人民共和国商业银行法》和《中华人民共和国外资银行管理条例》，制定本细则。~~javascript:void(0);",
		"**~~第二条~~**~~《条例》所称银行业监督管理机构是指中国银监会及其派出机构。~~javascript:void(0);",
		"**~~第三条~~**~~审慎性条件至少包括下列内容：~~javascript:void(0);",
		"~~（一）具有良好的行业声誉和社会形象；~~javascript:void(0);",
		"~~（二）具有良好的持续经营业绩，资产质量良好；~~javascript:void(0);",
		"~~本条第（二）项仅适用于外商独资银行。~~javascript:void(0);",
		"**~~第四条~~**~~拟设中外合资银行的主要股东应当将拟设中外合资银行纳入其并表范围。~~javascript:void(0);",
	}, "\n\n")

	cfg := SplitterConfig{
		ChunkSize:     300,
		ChunkOverlap:  40,
		Strategy:      StrategyRegulation,
		DocumentTitle: "中华人民共和国外资银行管理条例实施细则（2015修订）",
	}

	chunks, diag := SplitWithDiagnostics(doc, cfg)
	if diag == nil || diag.SelectedTier != TierRegulation {
		t.Fatalf("SelectedTier = %+v, want TierRegulation", diag)
	}
	if len(chunks) == 0 {
		t.Fatal("expected non-empty chunks for strikethrough statute")
	}
	assertRegulationOffsets(t, chunks, doc, true)

	specs := ExtractRegulationClauses(chunks)
	keys := make(map[string]bool, len(specs))
	for _, sp := range specs {
		keys[sp.ClauseKey] = true
	}
	for _, want := range []string{"a1", "a2", "a3", "a4"} {
		found := false
		for k := range keys {
			if k == want || strings.HasPrefix(k, want+".") || strings.Contains(k, want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected clause %q in extracted keys %v (chunks: %s)", want, keys, chunkSummary(chunks))
		}
	}
	for i, c := range chunks {
		if strings.Contains(strings.ToLower(c.Content), "javascript:void(0)") {
			t.Errorf("chunk[%d] still contains javascript:void(0) artifact", i)
		}
	}
}

func chunkSummary(chunks []Chunk) string {
	var sb strings.Builder
	for i, c := range chunks {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(c.ClauseKey)
		sb.WriteString("[")
		sb.WriteString(c.ClauseLabel)
		sb.WriteString("]")
	}
	return sb.String()
}
