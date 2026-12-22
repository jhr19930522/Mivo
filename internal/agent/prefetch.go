package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"golang.org/x/sync/errgroup"
)

const (
	prefetchTimeout            = 12 * time.Second
	prefetchMaxSearchCalls     = 3
	prefetchMaxBasisTables     = 2
	prefetchMaxPromptChars     = 14000
	prefetchPrimarySearchLimit = 10
	prefetchSubSearchLimit     = 8
)

var (
	// Matches common Chinese regulatory report/indicator/dimension codes such as
	// A1411, A3302, G01, 12M41, 12M5M, 33628, CS04, B03, 表7.7, 表1.1.
	prefetchRegCodeRe = regexp.MustCompile(`(?i)(?:表\d+(?:\.\d+)?|\b(?:[A-Z]\d{2,4}[A-Z0-9]*|\d{5}|[A-Z]{2}\d{2}[A-Z0-9]?)\b)`)

	prefetchCompareSplitters = []string{"和", "与", "跟", "对比", "相比", "还是", " vs ", " VS "}

	prefetchQuestionFillers = []string{
		"请问一下", "请问", "帮我查一下", "帮我看一下", "帮我查", "帮我", "查一下",
		"范围一样吗", "是一回事吗", "一样吗", "有什么区别", "有何区别", "区别是什么", "差异是什么",
		"怎么报送", "如何报送", "应该怎么报", "应填入哪个报表项目", "填在哪里", "计入哪一栏",
		"需要报送吗", "是否报送", "要不要报", "报送吗", "算不算", "包不包括", "包括哪些",
		"那边", "这边", "里面", "里的", "中的", "的", "吗", "呢", "？", "?", "，", ",", "。", "：", ":", "“", "”", "\"",
	}

	prefetchShorthandReplacer = strings.NewReplacer(
		"金数", "金融基础数据",
		"大集中", "人行大集中",
	)
)

type prefetchSearchSpec struct {
	Label string
	Query string
	Mode  string
	Limit int
}

type prefetchPlan struct {
	Searches      []prefetchSearchSpec
	BasisQuery    string
	BasisSystem   string
	ExtractedCode []string
}

// planPrefetchQueries builds a fast, deterministic zero-LLM-cost retrieval plan
// for the user's question:
//  1. Primary hybrid search on the full query.
//  2. Comparative / multi-system fan-out (left & right sides) when comparing
//     two reporting systems or indicators (e.g. "金数非同业单位存款和A1411的单位存款范围一样吗").
//  3. Exact keyword search when regulatory table/indicator codes are present
//     (e.g. A1411, A3302, 33628, 12M41, G01, CS04, B03).
//  4. Structured reporting basis lookup when search_reporting_items is available.
func planPrefetchQueries(query string, hasReportingItems bool) prefetchPlan {
	trimmed := strings.TrimSpace(query)
	plan := prefetchPlan{}
	if len([]rune(trimmed)) < 4 {
		return plan
	}

	normalized := expandRegulatoryShorthands(trimmed)
	plan.Searches = append(plan.Searches, prefetchSearchSpec{
		Label: "primary_hybrid",
		Query: normalized,
		Mode:  agenttools.SearchModeHybrid,
		Limit: prefetchPrimarySearchLimit,
	})

	codes := extractRegulatoryCodes(trimmed)
	plan.ExtractedCode = codes

	// Fan out comparative queries into focused left/right sub-queries so a
	// single averaged embedding never drops half of a cross-system comparison.
	if sides := splitComparativeQuery(normalized); len(sides) == 2 {
		for idx, side := range sides {
			if len(plan.Searches) >= prefetchMaxSearchCalls {
				break
			}
			mode := agenttools.SearchModeHybrid
			if len(extractRegulatoryCodes(side)) > 0 && len([]rune(side)) <= 24 {
				mode = agenttools.SearchModeHybrid
			}
			plan.Searches = append(plan.Searches, prefetchSearchSpec{
				Label: fmt.Sprintf("compare_side_%d", idx+1),
				Query: side,
				Mode:  mode,
				Limit: prefetchSubSearchLimit,
			})
		}
	}

	// If exact report/indicator codes are present and budget remains, run an
	// exact keyword lookup in parallel so code definitions hit immediately.
	if len(codes) > 0 && len(plan.Searches) < prefetchMaxSearchCalls {
		kwQuery := strings.Join(codes, " ")
		if core := extractCoreBusinessTerm(trimmed); core != "" && len([]rune(core)) <= 24 {
			kwQuery = kwQuery + " " + core
		}
		plan.Searches = append(plan.Searches, prefetchSearchSpec{
			Label: "exact_code_keyword",
			Query: strings.TrimSpace(kwQuery),
			Mode:  agenttools.SearchModeKeyword,
			Limit: prefetchSubSearchLimit,
		})
	}

	if hasReportingItems {
		core := extractCoreBusinessTerm(trimmed)
		if core != "" {
			plan.BasisQuery = core
			plan.BasisSystem = detectSingleReportingSystem(trimmed)
		}
	}
	return plan
}

func expandRegulatoryShorthands(q string) string {
	// Only expand when the full form isn't already present.
	out := q
	if strings.Contains(out, "金数") && !strings.Contains(out, "金融基础数据") {
		out = strings.ReplaceAll(out, "金数", "金融基础数据")
	}
	if strings.Contains(out, "大集中") && !strings.Contains(out, "人行大集中") {
		out = strings.ReplaceAll(out, "大集中", "人行大集中")
	}
	return out
}

func extractRegulatoryCodes(q string) []string {
	matches := prefetchRegCodeRe.FindAllString(q, 8)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		norm := strings.ToUpper(strings.TrimSpace(m))
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, strings.TrimSpace(m))
		if len(out) >= 4 {
			break
		}
	}
	return out
}

func splitComparativeQuery(q string) []string {
	// Require a comparison cue or explicit binary question to avoid splitting
	// ordinary sentences containing "和"/"与".
	hasCompareCue := strings.Contains(q, "一样") ||
		strings.Contains(q, "一回事") ||
		strings.Contains(q, "区别") ||
		strings.Contains(q, "差异") ||
		strings.Contains(q, "对比") ||
		strings.Contains(q, "相比") ||
		strings.Contains(q, "还是") ||
		strings.Contains(q, "等于") ||
		strings.Contains(strings.ToLower(q), " vs ")
	if !hasCompareCue {
		return nil
	}
	for _, sep := range []string{"还是", "对比", "相比", " vs ", " VS ", "等于", "和", "与", "跟"} {
		idx := strings.Index(q, sep)
		if idx <= 0 {
			continue
		}
		left := cleanSubQuery(q[:idx])
		right := cleanSubQuery(q[idx+len(sep):])
		if len([]rune(left)) >= 2 && len([]rune(right)) >= 2 {
			// For "1104报表中同业衍生品保证金应填入哪个报表项目，同业存放还是保证金存款？",
			// carry the leading system prefix (e.g. "1104") onto the right side if needed.
			if prefix := leadingSystemPrefix(left); prefix != "" && !strings.Contains(right, prefix) {
				right = prefix + " " + right
			}
			return []string{left, right}
		}
	}
	return nil
}

func leadingSystemPrefix(s string) string {
	for _, sys := range []string{"1104", "一表通", "EAST", "east", "A1411", "A3302", "金融基础数据", "人行大集中"} {
		if strings.Contains(s, sys) {
			return sys
		}
	}
	return ""
}

func cleanSubQuery(s string) string {
	out := strings.TrimSpace(s)
	// Strip trailing comparison/question tails.
	for _, tail := range []string{
		"范围一样吗", "是一回事吗", "一样吗", "有什么区别", "有何区别", "的区别", "的差异",
		"应填入哪个报表项目", "填在哪里", "怎么报送", "如何报送", "吗", "呢", "？", "?", "。",
	} {
		out = strings.TrimSuffix(out, tail)
	}
	// If there is a comma/pause right before the final binary choice, keep
	// the context + final clause compactly.
	out = strings.Trim(out, " ，,。；;：:？?\"'“”")
	if runes := []rune(out); len(runes) > 48 {
		out = string(runes[len(runes)-48:])
	}
	return strings.TrimSpace(out)
}

func extractCoreBusinessTerm(q string) string {
	cleaned := prefetchShorthandReplacer.Replace(strings.TrimSpace(q))
	for _, f := range prefetchQuestionFillers {
		cleaned = strings.ReplaceAll(cleaned, f, " ")
	}
	// Strip system names so structured item search hits the item/field name itself.
	for _, sys := range []string{"金融基础数据", "人行大集中", "一表通", "1104报表", "1104", "EAST", "east"} {
		cleaned = strings.ReplaceAll(cleaned, sys, " ")
	}
	fields := strings.Fields(cleaned)
	if len(fields) == 0 {
		return ""
	}
	// Prefer up to 3 most informative terms (<= 30 runes).
	out := strings.Join(fields[:min(len(fields), 3)], " ")
	if runes := []rune(out); len(runes) > 30 {
		out = string(runes[:30])
	}
	return strings.TrimSpace(out)
}

// detectSingleReportingSystem returns a system code only when the query clearly
// targets a single reporting system (avoiding false 0-hit filtering on
// cross-system comparisons).
func detectSingleReportingSystem(q string) string {
	lower := strings.ToLower(q)
	var hits []string
	if strings.Contains(q, "一表通") {
		hits = append(hits, string(types.SystemCodeOneTable))
	}
	if strings.Contains(lower, "east") {
		hits = append(hits, string(types.SystemCodeEAST))
	}
	if strings.Contains(q, "1104") || strings.Contains(strings.ToUpper(q), "G01") {
		hits = append(hits, string(types.SystemCode1104))
	}
	if strings.Contains(q, "金融基础数据") || strings.Contains(q, "金数") {
		hits = append(hits, string(types.SystemCodeFinBaseData))
	}
	if strings.Contains(q, "大集中") || strings.Contains(strings.ToUpper(q), "A1411") || strings.Contains(strings.ToUpper(q), "A3302") {
		hits = append(hits, string(types.SystemCodePBOCCentral))
	}
	if len(hits) == 1 {
		return hits[0]
	}
	return ""
}

// runPrefetch executes fast parallel zero-round retrieval before LLM round 0
// when PrefetchEnabled is active and KB tools are registered. Results are
// registered into e.modelContext (so chunk://N handles expand seamlessly),
// appended to state.KnowledgeRefs, emitted to the References panel, and
// appended to the current user message as <prefetched_evidence>.
func (e *AgentEngine) runPrefetch(
	ctx context.Context,
	state *types.AgentState,
	query string,
	messages []chat.Message,
	sessionID string,
) []chat.Message {
	if e.config == nil || !e.config.PrefetchEnabled || e.toolRegistry == nil || len(messages) == 0 {
		return messages
	}
	if len(e.knowledgeBasesInfo) == 0 && len(e.selectedDocs) == 0 && len(e.config.SearchTargets) == 0 {
		return messages
	}
	searchTool, err := e.toolRegistry.GetTool(agenttools.ToolSearchKnowledge)
	if err != nil || searchTool == nil {
		return messages
	}
	basisSearchTool, _ := e.toolRegistry.GetTool(agenttools.ToolSearchReportingItems)
	basisGetTool, _ := e.toolRegistry.GetTool(agenttools.ToolGetReportingBasis)

	plan := planPrefetchQueries(query, basisSearchTool != nil)
	if len(plan.Searches) == 0 && plan.BasisQuery == "" {
		return messages
	}

	start := time.Now()
	prefetchCtx, cancel := context.WithTimeout(ctx, prefetchTimeout)
	defer cancel()

	type searchOutcome struct {
		spec   prefetchSearchSpec
		result *types.ToolResult
	}
	searchOutcomes := make([]searchOutcome, len(plan.Searches))
	var (
		basisItemsRes *types.ToolResult
		basisDetails  []*types.ToolResult
		mu            sync.Mutex
	)

	g, gCtx := errgroup.WithContext(prefetchCtx)
	for i, spec := range plan.Searches {
		i, spec := i, spec
		g.Go(func() error {
			argsMap := map[string]interface{}{
				"query": spec.Query,
				"mode":  spec.Mode,
				"limit": spec.Limit,
			}
			argsBytes, _ := json.Marshal(argsMap)
			res, execErr := searchTool.Execute(gCtx, argsBytes)
			if execErr == nil && res != nil && res.Success {
				searchOutcomes[i] = searchOutcome{spec: spec, result: res}
			}
			return nil
		})
	}

	if basisSearchTool != nil && plan.BasisQuery != "" {
		g.Go(func() error {
			argsMap := map[string]interface{}{
				"query": plan.BasisQuery,
				"limit": 10,
			}
			if plan.BasisSystem != "" {
				argsMap["system"] = plan.BasisSystem
			}
			argsBytes, _ := json.Marshal(argsMap)
			res, execErr := basisSearchTool.Execute(gCtx, argsBytes)
			if execErr != nil || res == nil || !res.Success {
				return nil
			}
			mu.Lock()
			basisItemsRes = res
			mu.Unlock()

			// Auto-expand top 1–2 matched reporting tables when structured items hit,
			// so the LLM gets full Standard/Bank Basis + correspondences on Round 0.
			if basisGetTool != nil {
				tableItems := extractPrefetchBasisTargets(res.Data, prefetchMaxBasisTables)
				for _, target := range tableItems {
					getArgs, _ := json.Marshal(map[string]interface{}{
						"table_id":                target.tableID,
						"item_codes":              target.itemCodes,
						"include_correspondences": true,
					})
					detailRes, detailErr := basisGetTool.Execute(gCtx, getArgs)
					if detailErr == nil && detailRes != nil && detailRes.Success {
						mu.Lock()
						basisDetails = append(basisDetails, detailRes)
						mu.Unlock()
					}
				}
			}
			return nil
		})
	}

	_ = g.Wait()

	// Collect deduplicated KnowledgeRefs and encode chunk://N handles via modelContext.
	var (
		sections    []string
		newRefs     []*types.SearchResult
		seenRefIDs  = make(map[string]bool)
		seenChunks  = make(map[string]bool)
		totalHits   = 0
		budgetChars = prefetchMaxPromptChars
	)
	for _, existing := range state.KnowledgeRefs {
		if existing != nil && existing.ID != "" {
			seenRefIDs[existing.ID] = true
		}
	}

	for _, out := range searchOutcomes {
		if out.result == nil || out.result.Data == nil {
			continue
		}
		rawResults, ok := out.result.Data["results"].([]map[string]interface{})
		if !ok || len(rawResults) == 0 {
			continue
		}
		// Filter out chunks already emitted by an earlier prefetch sub-query so
		// we never duplicate chunk bodies in the prompt.
		uniqueRaw := make([]map[string]interface{}, 0, len(rawResults))
		for _, r := range rawResults {
			cid, _ := r["chunk_id"].(string)
			if cid != "" {
				if seenChunks[cid] {
					continue
				}
				seenChunks[cid] = true
			}
			uniqueRaw = append(uniqueRaw, r)
			if sr := searchResultFromToolRow(r); sr != nil && !seenRefIDs[sr.ID] {
				seenRefIDs[sr.ID] = true
				newRefs = append(newRefs, sr)
			}
		}
		if len(uniqueRaw) == 0 {
			continue
		}
		filteredData := make(map[string]interface{}, len(out.result.Data))
		for k, v := range out.result.Data {
			filteredData[k] = v
		}
		filteredData["results"] = uniqueRaw
		filteredData["count"] = len(uniqueRaw)
		filteredRes := &types.ToolResult{
			Success: true,
			Output:  out.result.Output,
			Data:    filteredData,
		}
		encoded := strings.TrimSpace(e.modelContext.ModelToolResultForTool(agenttools.ToolSearchKnowledge, filteredRes))
		if encoded == "" {
			continue
		}
		totalHits += len(uniqueRaw)
		section := fmt.Sprintf("<prefetch_search label=%q mode=%q query=%q>\n%s\n</prefetch_search>",
			out.spec.Label, out.spec.Mode, out.spec.Query, truncateRunes(encoded, budgetChars))
		sections = append(sections, section)
		budgetChars -= len([]rune(section))
		if budgetChars < 1500 {
			break
		}
	}

	if basisItemsRes != nil && budgetChars >= 800 {
		if encoded := strings.TrimSpace(e.modelContext.ModelToolResultForTool(agenttools.ToolSearchReportingItems, basisItemsRes)); encoded != "" {
			sections = append(sections, fmt.Sprintf("<prefetch_reporting_items query=%q>\n%s\n</prefetch_reporting_items>",
				plan.BasisQuery, truncateRunes(encoded, min(budgetChars, 2500))))
			budgetChars -= 2500
		}
	}
	for _, detail := range basisDetails {
		if budgetChars < 800 {
			break
		}
		if encoded := strings.TrimSpace(e.modelContext.ModelToolResultForTool(agenttools.ToolGetReportingBasis, detail)); encoded != "" {
			sections = append(sections, fmt.Sprintf("<prefetch_reporting_basis>\n%s\n</prefetch_reporting_basis>",
				truncateRunes(encoded, min(budgetChars, 3500))))
			budgetChars -= 3500
		}
	}

	elapsedMs := time.Since(start).Milliseconds()
	logger.Infof(ctx, "[Agent][Prefetch] Completed in %dms: searches=%d, unique_chunks=%d, basis_details=%d",
		elapsedMs, len(plan.Searches), totalHits, len(basisDetails))

	if len(sections) == 0 {
		return messages
	}

	if len(newRefs) > 0 {
		state.KnowledgeRefs = append(state.KnowledgeRefs, newRefs...)
		if e.eventBus != nil {
			_ = e.eventBus.Emit(ctx, event.Event{
				ID:        generateEventID("prefetch-refs"),
				Type:      event.EventAgentReferences,
				SessionID: sessionID,
				Data: event.AgentReferencesData{
					References: newRefs,
				},
			})
		}
	}

	block := "\n\n<prefetched_evidence>\n" +
		"Pre-retrieved evidence for this turn (chunk://N and doc://N handles are registered and directly citable with <ref id=\"chunk://N\"/>). " +
		"If these passages already cover the required rules, comparison sides, and exceptions, answer directly now without repeating identical searches; " +
		"only invoke tools if a specific missing clause, code, or calculation still needs verification.\n" +
		strings.Join(sections, "\n") +
		"\n</prefetched_evidence>"

	lastIdx := len(messages) - 1
	if messages[lastIdx].Role == "user" {
		messages[lastIdx].Content += block
	}
	return messages
}

type prefetchBasisTarget struct {
	tableID   string
	itemCodes []string
}

func extractPrefetchBasisTargets(data map[string]interface{}, maxTables int) []prefetchBasisTarget {
	if data == nil || maxTables <= 0 {
		return nil
	}
	items, ok := data["items"].([]map[string]interface{})
	if !ok || len(items) == 0 {
		return nil
	}
	order := make([]string, 0, maxTables)
	codesByTable := make(map[string][]string, maxTables)
	seenCode := make(map[string]map[string]bool, maxTables)
	for _, item := range items {
		tid, _ := item["table_id"].(string)
		tid = strings.TrimSpace(tid)
		if tid == "" {
			continue
		}
		if _, exists := codesByTable[tid]; !exists {
			if len(order) >= maxTables {
				continue
			}
			order = append(order, tid)
			codesByTable[tid] = nil
			seenCode[tid] = make(map[string]bool)
		}
		code, _ := item["item_code"].(string)
		if strings.TrimSpace(code) == "" {
			code, _ = item["item_name"].(string)
		}
		code = strings.TrimSpace(code)
		if code != "" && !seenCode[tid][code] && len(codesByTable[tid]) < 6 {
			seenCode[tid][code] = true
			codesByTable[tid] = append(codesByTable[tid], code)
		}
	}
	out := make([]prefetchBasisTarget, 0, len(order))
	for _, tid := range order {
		out = append(out, prefetchBasisTarget{tableID: tid, itemCodes: codesByTable[tid]})
	}
	return out
}

func searchResultFromToolRow(row map[string]interface{}) *types.SearchResult {
	if row == nil {
		return nil
	}
	chunkID := stringField(row, "chunk_id")
	if chunkID == "" {
		chunkID = stringField(row, "faq_id")
	}
	if chunkID == "" {
		return nil
	}
	kbID := stringField(row, "knowledge_base_id")
	if kbID == "" {
		kbID = stringField(row, "knowledge_base")
	}
	sr := &types.SearchResult{
		ID:                chunkID,
		KnowledgeID:       stringField(row, "knowledge_id"),
		KnowledgeBaseID:   kbID,
		KnowledgeTitle:    stringField(row, "knowledge_title"),
		KnowledgeFilename: stringField(row, "knowledge_filename"),
		Content:           stringField(row, "content"),
		ChunkType:         stringField(row, "chunk_type"),
		ClauseKey:         stringField(row, "clause_key"),
		ClauseLabel:       stringField(row, "clause_label"),
	}
	if mt, ok := row["match_type"].(types.MatchType); ok {
		sr.MatchType = mt
	} else if mtInt, ok := row["match_type"].(int); ok {
		sr.MatchType = types.MatchType(mtInt)
	}
	if idx, ok := intFieldAny(row, "chunk_index", "index"); ok {
		sr.ChunkIndex = idx
	}
	if score, ok := row["score"].(float64); ok {
		sr.Score = score
	}
	switch locs := row["source_locators"].(type) {
	case types.SourceLocators:
		sr.SourceLocators = locs
	case []types.SourceLocator:
		sr.SourceLocators = types.SourceLocators(locs)
	}
	return sr
}

func stringField(m map[string]interface{}, key string) string {
	v, _ := m[key].(string)
	return v
}

func intFieldAny(m map[string]interface{}, keys ...string) (int, bool) {
	for _, key := range keys {
		switch v := m[key].(type) {
		case int:
			return v, true
		case int64:
			return int(v), true
		case float64:
			return int(v), true
		}
	}
	return 0, false
}

func toolDataRows(raw interface{}) []map[string]interface{} {
	switch typed := raw.(type) {
	case []map[string]interface{}:
		return typed
	case []interface{}:
		out := make([]map[string]interface{}, 0, len(typed))
		for _, item := range typed {
			if m, ok := item.(map[string]interface{}); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func searchResultsFromReadDocumentData(data map[string]interface{}) []*types.SearchResult {
	if data == nil {
		return nil
	}
	knowledgeID := stringField(data, "knowledge_id")
	kbID := stringField(data, "knowledge_base_id")
	title := stringField(data, "knowledge_title")
	fileName := ""
	if docMap, ok := data["document"].(map[string]interface{}); ok {
		if knowledgeID == "" {
			knowledgeID = stringField(docMap, "knowledge_id")
		}
		if title == "" {
			title = stringField(docMap, "title")
		}
		fileName = stringField(docMap, "file_name")
	}
	rows := toolDataRows(data["chunks"])
	if len(rows) == 0 {
		return nil
	}
	out := make([]*types.SearchResult, 0, len(rows))
	for _, row := range rows {
		sr := searchResultFromToolRow(row)
		if sr == nil {
			continue
		}
		if sr.KnowledgeID == "" {
			sr.KnowledgeID = knowledgeID
		}
		if sr.KnowledgeBaseID == "" {
			sr.KnowledgeBaseID = kbID
		}
		if sr.KnowledgeTitle == "" {
			sr.KnowledgeTitle = title
		}
		if sr.KnowledgeFilename == "" {
			sr.KnowledgeFilename = fileName
		}
		out = append(out, sr)
	}
	return out
}

func searchResultsFromToolCall(tc types.ToolCall) []*types.SearchResult {
	if tc.Result == nil || !tc.Result.Success || len(tc.Result.Data) == 0 {
		return nil
	}
	switch stringField(tc.Result.Data, "display_type") {
	case "search_results":
		rows := toolDataRows(tc.Result.Data["results"])
		out := make([]*types.SearchResult, 0, len(rows))
		for _, row := range rows {
			if sr := searchResultFromToolRow(row); sr != nil {
				out = append(out, sr)
			}
		}
		return out
	case "knowledge_chunks_list":
		return searchResultsFromReadDocumentData(tc.Result.Data)
	default:
		return nil
	}
}

func mergeKnowledgeRefMissingFields(dst, src *types.SearchResult) bool {
	if dst == nil || src == nil {
		return false
	}
	changed := false
	if dst.KnowledgeID == "" && src.KnowledgeID != "" {
		dst.KnowledgeID = src.KnowledgeID
		changed = true
	}
	if dst.KnowledgeBaseID == "" && src.KnowledgeBaseID != "" {
		dst.KnowledgeBaseID = src.KnowledgeBaseID
		changed = true
	}
	if dst.KnowledgeTitle == "" && src.KnowledgeTitle != "" {
		dst.KnowledgeTitle = src.KnowledgeTitle
		changed = true
	}
	if dst.KnowledgeFilename == "" && src.KnowledgeFilename != "" {
		dst.KnowledgeFilename = src.KnowledgeFilename
		changed = true
	}
	if dst.ChunkType == "" && src.ChunkType != "" {
		dst.ChunkType = src.ChunkType
		changed = true
	}
	if dst.MatchType == 0 && src.MatchType != 0 {
		dst.MatchType = src.MatchType
		changed = true
	}
	if dst.ClauseKey == "" && src.ClauseKey != "" {
		dst.ClauseKey = src.ClauseKey
		changed = true
	}
	if dst.ClauseLabel == "" && src.ClauseLabel != "" {
		dst.ClauseLabel = src.ClauseLabel
		changed = true
	}
	if len(dst.SourceLocators) == 0 && len(src.SourceLocators) > 0 {
		dst.SourceLocators = src.SourceLocators
		changed = true
	}
	if dst.Score == 0 && src.Score > 0 {
		dst.Score = src.Score
		changed = true
	}
	return changed
}

// collectStepKnowledgeRefs appends unique retrieval references returned by
// ReAct tool calls onto state.KnowledgeRefs and emits EventAgentReferences with
// the cumulative reference slice so both live UI popovers/drawers and persisted
// message references include chunks discovered after prefetch.
func (e *AgentEngine) collectStepKnowledgeRefs(
	ctx context.Context,
	state *types.AgentState,
	toolCalls []types.ToolCall,
	sessionID string,
) {
	if state == nil || len(toolCalls) == 0 {
		return
	}
	indexByID := make(map[string]int, len(state.KnowledgeRefs))
	for i, existing := range state.KnowledgeRefs {
		if existing != nil && existing.ID != "" {
			indexByID[existing.ID] = i
		}
	}
	changed := false
	for _, tc := range toolCalls {
		for _, sr := range searchResultsFromToolCall(tc) {
			if sr == nil || sr.ID == "" {
				continue
			}
			if idx, ok := indexByID[sr.ID]; ok {
				if mergeKnowledgeRefMissingFields(state.KnowledgeRefs[idx], sr) {
					changed = true
				}
				continue
			}
			indexByID[sr.ID] = len(state.KnowledgeRefs)
			state.KnowledgeRefs = append(state.KnowledgeRefs, sr)
			changed = true
		}
	}
	if !changed || e.eventBus == nil {
		return
	}
	_ = e.eventBus.Emit(ctx, event.Event{
		ID:        generateEventID("references"),
		Type:      event.EventAgentReferences,
		SessionID: sessionID,
		Data: event.AgentReferencesData{
			References: append([]*types.SearchResult(nil), state.KnowledgeRefs...),
		},
	})
}
