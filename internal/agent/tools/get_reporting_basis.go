package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/anonymize"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

const (
	reportingBasisDateLayout             = "2006-01-02"
	reportingBasisOutputMaxItems         = 20
	reportingBasisOutputMaxFilteredItems = 30
	reportingBasisOutputMaxMappings      = 100
)

var getReportingBasisToolMeta = BaseTool{
	name: ToolGetReportingBasis,
	description: "Retrieve the regulatory Standard Basis and versioned Bank Basis for a reporting table within authorized Spaces.\n" +
		"Returns Standard Basis definitions (when caller has read access to the Standard Basis Space), Bank Basis segments and field mappings for the requested reporting period (or current effective version), source document/clause anchors, and optional cross-system correspondences.\n" +
		"When multiple bank Spaces are in scope and bank_alias is not specified, returns need_bank_choice=true with anonymous bank aliases (某银行A/某银行B) so you can call ask_user first.",
	schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "table_id": {
      "type": "string",
      "description": "Reporting table ID (e.g. from search_reporting_items). Provide either table_id or table_name."
    },
    "table_name": {
      "type": "string",
      "description": "Reporting table name or code (e.g. '对公信贷分户账' or 'DGXDFHZ'). Used when table_id is omitted."
    },
    "system": {
      "type": "string",
      "description": "Optional reporting system filter when looking up by table_name",
      "enum": ["east", "one_table", "r1104", "fin_base_data", "pboc_central"]
    },
    "item_codes": {
      "type": "array",
      "items": { "type": "string" },
      "description": "Optional list of reporting item codes or names to filter returned items and mappings"
    },
    "period": {
      "type": "string",
      "description": "Optional reporting period date in YYYY-MM-DD format. Omit to resolve the currently effective Bank Basis version."
    },
    "include_correspondences": {
      "type": "boolean",
      "description": "Whether to include cross-system item correspondences (e.g. EAST <-> One-Table)"
    },
    "bank_alias": {
      "type": "string",
      "description": "Optional bank alias (e.g. '本行', '某银行A', '某银行B', or 'standard' for Standard Basis only) when multiple bank Spaces are in scope"
    }
  }
}`),
}

// GetReportingBasisInput defines the arguments accepted by get_reporting_basis.
type GetReportingBasisInput struct {
	TableID                string   `json:"table_id,omitempty"`
	TableName              string   `json:"table_name,omitempty"`
	System                 string   `json:"system,omitempty"`
	ItemCodes              []string `json:"item_codes,omitempty"`
	Period                 string   `json:"period,omitempty"`
	IncludeCorrespondences bool     `json:"include_correspondences,omitempty"`
	BankAlias              string   `json:"bank_alias,omitempty"`
}

// StandardBasisAccessCheck reports whether the current caller has Viewer+ read
// permission on standardKBID (Q-C fail-closed gate).
type StandardBasisAccessCheck func(ctx context.Context, standardKBID string) bool

// GetReportingBasisTool queries Standard Basis and versioned Bank Basis within
// authorized Spaces, injecting bank aliases exclusively via anonymize.AliasBook
// (ADR-0009, ADR-0011, ADR-0012).
type GetReportingBasisTool struct {
	BaseTool
	repo            interfaces.ReportingBasisRepository
	kbService       interfaces.KnowledgeBaseService
	searchTargets   types.SearchTargets
	aliasBook       *anonymize.AliasBook
	resolvedKBs     map[string]*types.KnowledgeBase
	canReadStandard StandardBasisAccessCheck
}

// NewGetReportingBasisTool constructs a get_reporting_basis tool scoped to searchTargets.
func NewGetReportingBasisTool(
	repo interfaces.ReportingBasisRepository,
	kbService interfaces.KnowledgeBaseService,
	searchTargets types.SearchTargets,
) *GetReportingBasisTool {
	return &GetReportingBasisTool{
		BaseTool:      getReportingBasisToolMeta,
		repo:          repo,
		kbService:     kbService,
		searchTargets: searchTargets,
	}
}

// WithAliasBook injects a request-scoped AliasBook shared across tools in the same run.
func (t *GetReportingBasisTool) WithAliasBook(book *anonymize.AliasBook) *GetReportingBasisTool {
	t.aliasBook = book
	return t
}

// WithResolvedKnowledgeBases supplies pre-fetched KB metadata (e.g. from agentKnowledgeBaseSnapshot)
// to avoid redundant metadata queries.
func (t *GetReportingBasisTool) WithResolvedKnowledgeBases(kbs map[string]*types.KnowledgeBase) *GetReportingBasisTool {
	if len(kbs) == 0 {
		return t
	}
	cp := make(map[string]*types.KnowledgeBase, len(kbs))
	for k, v := range kbs {
		cp[k] = v
	}
	t.resolvedKBs = cp
	return t
}

// WithStandardAccessCheck sets the Q-C fail-closed authorization check for
// Standard Basis Spaces that are not explicitly listed in SearchTargets.
func (t *GetReportingBasisTool) WithStandardAccessCheck(fn StandardBasisAccessCheck) *GetReportingBasisTool {
	t.canReadStandard = fn
	return t
}

// Execute resolves the target ReportingTable and BankBasis within SearchTargets.
func (t *GetReportingBasisTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	var input GetReportingBasisInput
	if err := json.Unmarshal(args, &input); err != nil {
		return &types.ToolResult{
			Success: false,
			Error:   fmt.Sprintf("Failed to parse arguments: %v", err),
		}, err
	}

	tableID := strings.TrimSpace(input.TableID)
	tableName := strings.TrimSpace(input.TableName)
	if tableID == "" && tableName == "" {
		return &types.ToolResult{
			Success: false,
			Error:   "either table_id or table_name is required",
		}, fmt.Errorf("either table_id or table_name is required")
	}

	var sysCode types.ReportingSystemCode
	if rawSys := strings.TrimSpace(input.System); rawSys != "" {
		sysCode = types.ReportingSystemCode(strings.ToLower(rawSys))
		if !sysCode.IsValid() {
			return &types.ToolResult{
				Success: false,
				Error:   fmt.Sprintf("invalid system %q: expected one of east, one_table, r1104, fin_base_data, pboc_central", rawSys),
			}, fmt.Errorf("invalid system %q", rawSys)
		}
	}

	var periodPtr *time.Time
	periodStr := strings.TrimSpace(input.Period)
	if periodStr != "" {
		parsed, err := time.Parse(reportingBasisDateLayout, periodStr)
		if err != nil {
			return &types.ToolResult{
				Success: false,
				Error:   fmt.Sprintf("invalid period %q: expected YYYY-MM-DD", periodStr),
			}, fmt.Errorf("invalid period %q", periodStr)
		}
		periodPtr = &parsed
	}

	if t.repo == nil {
		return &types.ToolResult{
			Success: false,
			Error:   "reporting basis repository is not configured",
		}, fmt.Errorf("reporting basis repository is not configured")
	}

	authorizedKBIDs := t.searchTargets.GetAllKnowledgeBaseIDs()
	if len(authorizedKBIDs) == 0 {
		return &types.ToolResult{
			Success: false,
			Error:   "no authorized knowledge bases in scope for reporting basis lookup",
		}, fmt.Errorf("no authorized knowledge bases in scope")
	}
	authorizedKBSet := make(map[string]bool, len(authorizedKBIDs))
	for _, id := range authorizedKBIDs {
		authorizedKBSet[id] = true
	}

	// Classify in-scope Spaces into bank vs non-bank using KB metadata.
	kbsByID := t.loadScopeKnowledgeBases(ctx, authorizedKBIDs)
	bankKBIDs := make([]string, 0)
	nonBankKBIDs := make([]string, 0, len(authorizedKBIDs))
	for _, id := range authorizedKBIDs {
		kb := kbsByID[id]
		if kb != nil && kb.ReportingBasisConfig.IsBank() {
			bankKBIDs = append(bankKBIDs, id)
		} else {
			nonBankKBIDs = append(nonBankKBIDs, id)
		}
	}
	sort.Strings(bankKBIDs)

	aliasBook := t.resolveAliasBook(bankKBIDs)

	// Multi-bank disambiguation (ADR-0009, ADR-0012).
	selectedBankKBID, selectedBankAlias, choiceResult := selectBankScope(
		bankKBIDs,
		aliasBook,
		strings.TrimSpace(input.BankAlias),
		tableID,
		tableName,
	)
	if choiceResult != nil {
		return choiceResult, nil
	}

	// Resolve target ReportingTable strictly within authorized Spaces.
	tblWithItems, err := t.resolveAuthorizedTable(
		ctx,
		tableID,
		tableName,
		sysCode,
		authorizedKBIDs,
		authorizedKBSet,
		nonBankKBIDs,
		selectedBankKBID,
	)
	if err != nil {
		return &types.ToolResult{
			Success: false,
			Error:   err.Error(),
		}, err
	}

	table := tblWithItems.Table
	version := tblWithItems.Version

	// Q-C fail-closed gate: full Standard Basis fields + source anchors + correspondences
	// are embedded ONLY if caller has read permission on the Standard Basis Space.
	canReadStandard := t.checkStandardSpaceReadable(ctx, table.KnowledgeBaseID, authorizedKBSet)

	// Resolve versioned Bank Basis for selected bank Space (published versions only).
	var bankBasis *types.BankBasis
	var segments []*types.BasisSegment
	var mappings []*types.ItemMapping
	var availableVersionSummary string
	var unpublishedDraftVersionNo int
	if selectedBankKBID != "" {
		bb, bbErr := t.repo.ResolveBankBasisAt(ctx, selectedBankKBID, table.ID, periodPtr)
		if bbErr != nil {
			if !errors.Is(bbErr, repository.ErrBankBasisNotFound) && !errors.Is(bbErr, gorm.ErrRecordNotFound) {
				return &types.ToolResult{
					Success: false,
					Error:   fmt.Sprintf("failed to resolve bank basis: %v", bbErr),
				}, bbErr
			}
			// Record available published versions or unpublished drafts so callers get actionable guidance
			// without ever treating unpublished drafts as published Bank Basis (ADR-0011).
			if versions, vErr := t.repo.ListBankBasisVersions(ctx, selectedBankKBID, table.ID); vErr == nil {
				availableVersionSummary = formatPublishedVersionsHint(versions)
				unpublishedDraftVersionNo = findLatestDraftVersionNo(versions)
			}
		} else if bb != nil {
			bankBasis = bb
			mat, matErr := t.repo.GetBankBasisMatrix(ctx, bb.ID)
			if matErr != nil {
				return &types.ToolResult{
					Success: false,
					Error:   fmt.Sprintf("failed to load bank basis matrix: %v", matErr),
				}, matErr
			}
			if mat != nil {
				segments = mat.Segments
				mappings = mat.Mappings
			}
		}
	}

	// Filter items & mappings when item_codes is specified.
	filteredItems, filteredMappings, itemFilterApplied := filterReportingItemsAndMappings(
		tblWithItems.Items,
		mappings,
		input.ItemCodes,
	)

	// Cross-system correspondences (gated on Q-C read permission).
	var correspondences []*types.ReportingItemCorrespondence
	versionsByID := map[string]*types.ReportingSystemVersion{}
	if version != nil && version.ID != "" {
		versionsByID[version.ID] = version
	}
	if input.IncludeCorrespondences && canReadStandard && len(filteredItems) > 0 {
		itemIDs := make([]string, 0, len(filteredItems))
		for _, it := range filteredItems {
			if it != nil && it.ID != "" {
				itemIDs = append(itemIDs, it.ID)
			}
		}
		corrs, corrErr := t.repo.ListCorrespondencesForItems(ctx, itemIDs)
		if corrErr != nil {
			return &types.ToolResult{
				Success: false,
				Error:   fmt.Sprintf("failed to load item correspondences: %v", corrErr),
			}, corrErr
		}
		for _, c := range corrs {
			if c == nil {
				continue
			}
			// Fail closed on correspondences owned by an unreadable Standard Space.
			if c.KnowledgeBaseID != table.KnowledgeBaseID &&
				!t.checkStandardSpaceReadable(ctx, c.KnowledgeBaseID, authorizedKBSet) {
				continue
			}
			correspondences = append(correspondences, c)
			for _, verID := range []string{c.FromVersionID, c.ToVersionID} {
				if verID == "" {
					continue
				}
				if _, ok := versionsByID[verID]; !ok {
					if v, vErr := t.repo.GetSystemVersion(ctx, verID); vErr == nil && v != nil {
						versionsByID[verID] = v
					} else {
						versionsByID[verID] = nil
					}
				}
			}
		}
	}

	effectivePeriodNote := buildEffectivePeriodNote(
		selectedBankAlias,
		periodStr,
		bankBasis,
		availableVersionSummary,
		unpublishedDraftVersionNo,
	)

	data := buildReportingBasisResultData(
		version,
		table,
		filteredItems,
		bankBasis,
		segments,
		filteredMappings,
		correspondences,
		versionsByID,
		selectedBankAlias,
		periodStr,
		periodPtr == nil && bankBasis != nil,
		effectivePeriodNote,
		canReadStandard,
	)

	output := formatReportingBasisOutput(
		version,
		table,
		tblWithItems.Items,
		filteredItems,
		itemFilterApplied,
		bankBasis,
		segments,
		filteredMappings,
		correspondences,
		versionsByID,
		selectedBankAlias,
		effectivePeriodNote,
		canReadStandard,
	)

	return &types.ToolResult{
		Success: true,
		Output:  output,
		Data:    data,
	}, nil
}

func (t *GetReportingBasisTool) loadScopeKnowledgeBases(
	ctx context.Context,
	kbIDs []string,
) map[string]*types.KnowledgeBase {
	res := make(map[string]*types.KnowledgeBase, len(kbIDs))
	missing := make([]string, 0)
	for _, id := range kbIDs {
		if t.resolvedKBs != nil {
			if kb, ok := t.resolvedKBs[id]; ok && kb != nil {
				res[id] = kb
				continue
			}
		}
		missing = append(missing, id)
	}
	if len(missing) > 0 && t.kbService != nil {
		if fetched, err := t.kbService.GetKnowledgeBasesByIDsOnly(ctx, missing); err == nil {
			for _, kb := range fetched {
				if kb != nil && kb.ID != "" {
					res[kb.ID] = kb
				}
			}
		}
	}
	return res
}

func (t *GetReportingBasisTool) resolveAliasBook(sortedBankKBIDs []string) *anonymize.AliasBook {
	if t.aliasBook != nil {
		for _, id := range sortedBankKBIDs {
			_ = t.aliasBook.Resolve(id)
		}
		return t.aliasBook
	}
	return anonymize.NewAliasBook(sortedBankKBIDs)
}

func selectBankScope(
	sortedBankKBIDs []string,
	aliasBook *anonymize.AliasBook,
	requestedAlias string,
	tableID string,
	tableName string,
) (selectedKBID string, selectedAlias string, choiceResult *types.ToolResult) {
	if strings.EqualFold(requestedAlias, "standard") || requestedAlias == "监管标准" || requestedAlias == "仅监管口径" {
		return "", "", nil
	}
	if len(sortedBankKBIDs) == 0 {
		return "", "", nil
	}
	if len(sortedBankKBIDs) == 1 {
		id := sortedBankKBIDs[0]
		alias := aliasBook.Resolve(id)
		if requestedAlias != "" && requestedAlias != alias && requestedAlias != anonymize.SelfBankLabel {
			choices := []string{alias}
			return "", "", buildNeedBankChoiceResult(
				choices,
				tableID,
				tableName,
				fmt.Sprintf("传入的银行代号 %q 与当前范围内的银行不匹配（当前可用：%s）。", requestedAlias, alias),
			)
		}
		return id, alias, nil
	}

	// Multiple bank Spaces in scope.
	choices := make([]string, 0, len(sortedBankKBIDs))
	aliasToKB := make(map[string]string, len(sortedBankKBIDs))
	for _, id := range sortedBankKBIDs {
		alias := aliasBook.Resolve(id)
		choices = append(choices, alias)
		aliasToKB[alias] = id
	}

	if requestedAlias == "" {
		return "", "", buildNeedBankChoiceResult(choices, tableID, tableName, "")
	}
	if matchedKB, ok := aliasToKB[requestedAlias]; ok {
		return matchedKB, requestedAlias, nil
	}
	return "", "", buildNeedBankChoiceResult(
		choices,
		tableID,
		tableName,
		fmt.Sprintf("传入的银行代号 %q 不在当前授权范围内。", requestedAlias),
	)
}

func buildNeedBankChoiceResult(
	bankChoices []string,
	tableID string,
	tableName string,
	prefixNote string,
) *types.ToolResult {
	var b strings.Builder
	if prefixNote != "" {
		b.WriteString(prefixNote)
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "当前检索范围包含多家银行口径库（%s），需要明确查询哪一家银行的报送口径。\n",
		strings.Join(bankChoices, "、"))
	fmt.Fprintf(&b, "请先调用 ask_user 工具请用户从以下银行代号中选择：%s（也可仅查询监管标准口径）。\n",
		strings.Join(bankChoices, "、"))
	b.WriteString("用户确认后，请携带对应的 bank_alias 参数重新调用 get_reporting_basis。注意：全程只能使用上述代号称呼银行，严禁猜测或输出真实银行名称。")

	data := map[string]interface{}{
		"display_type":     "reporting_basis",
		"need_bank_choice": true,
		"message":          fmt.Sprintf("当前范围内存在多家银行口径库（%s），请先确认要查询哪一家银行。", strings.Join(bankChoices, "、")),
		"bank_choices":     append([]string(nil), bankChoices...),
	}
	if tableID != "" {
		data["table_id"] = tableID
	}
	if tableName != "" {
		data["table_name"] = tableName
	}

	return &types.ToolResult{
		Success: true,
		Output:  b.String(),
		Data:    data,
	}
}

func (t *GetReportingBasisTool) resolveAuthorizedTable(
	ctx context.Context,
	tableID string,
	tableName string,
	sysCode types.ReportingSystemCode,
	authorizedKBIDs []string,
	authorizedKBSet map[string]bool,
	nonBankKBIDs []string,
	selectedBankKBID string,
) (*types.ReportingTableWithItems, error) {
	if tableID != "" {
		tblWithItems, err := t.repo.GetTableWithItems(ctx, tableID)
		if err != nil {
			if errors.Is(err, repository.ErrReportingTableNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("reporting table %q not found", tableID)
			}
			return nil, fmt.Errorf("failed to load reporting table: %w", err)
		}
		if tblWithItems == nil || tblWithItems.Table == nil {
			return nil, fmt.Errorf("reporting table %q not found", tableID)
		}
		if authorizedKBSet[tblWithItems.Table.KnowledgeBaseID] {
			return tblWithItems, nil
		}
		// Allow when the table is referenced by the selected bank Space's BankBasis,
		// enforcing tenant isolation (fail-closed against cross-tenant table IDs).
		if selectedBankKBID != "" {
			versions, vErr := t.repo.ListBankBasisVersions(ctx, selectedBankKBID, tblWithItems.Table.ID)
			if vErr != nil {
				return nil, fmt.Errorf("failed to verify table scope: %w", vErr)
			}
			if len(versions) > 0 {
				bankTenantID := t.searchTargets.GetTenantIDForKB(selectedBankKBID)
				tableTenantID := tblWithItems.Table.TenantID
				if bankTenantID == 0 || tableTenantID == 0 || bankTenantID == tableTenantID ||
					(t.canReadStandard != nil && t.canReadStandard(ctx, tblWithItems.Table.KnowledgeBaseID)) {
					return tblWithItems, nil
				}
			}
		}
		return nil, fmt.Errorf("reporting table %q is outside the authorized Space scope", tableID)
	}

	// Lookup by table_name / code within scoped KBs.
	lookupKBIDs := authorizedKBIDs
	if selectedBankKBID != "" {
		lookupKBIDs = make([]string, 0, len(nonBankKBIDs)+1)
		lookupKBIDs = append(lookupKBIDs, selectedBankKBID)
		lookupKBIDs = append(lookupKBIDs, nonBankKBIDs...)
	}
	tbl, err := t.repo.GetTableByNameOrCode(ctx, lookupKBIDs, sysCode, tableName)
	if err != nil {
		if errors.Is(err, repository.ErrReportingTableNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("reporting table %q not found in authorized Spaces", tableName)
		}
		return nil, fmt.Errorf("failed to find reporting table: %w", err)
	}
	if tbl == nil {
		return nil, fmt.Errorf("reporting table %q not found in authorized Spaces", tableName)
	}
	tblWithItems, err := t.repo.GetTableWithItems(ctx, tbl.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to load reporting table items: %w", err)
	}
	if tblWithItems == nil || tblWithItems.Table == nil {
		return nil, fmt.Errorf("reporting table %q not found", tableName)
	}
	return tblWithItems, nil
}

func (t *GetReportingBasisTool) checkStandardSpaceReadable(
	ctx context.Context,
	standardKBID string,
	authorizedKBSet map[string]bool,
) bool {
	standardKBID = strings.TrimSpace(standardKBID)
	if standardKBID == "" {
		return false
	}
	if authorizedKBSet[standardKBID] {
		return true
	}
	if t.canReadStandard != nil {
		return t.canReadStandard(ctx, standardKBID)
	}
	return false
}

func filterReportingItemsAndMappings(
	items []*types.ReportingItem,
	mappings []*types.ItemMapping,
	rawCodes []string,
) ([]*types.ReportingItem, []*types.ItemMapping, bool) {
	wanted := make(map[string]bool, len(rawCodes))
	for _, code := range rawCodes {
		c := strings.ToLower(strings.TrimSpace(code))
		if c != "" {
			wanted[c] = true
		}
	}
	if len(wanted) == 0 {
		return items, mappings, false
	}

	matchedItems := make([]*types.ReportingItem, 0)
	matchedItemIDs := make(map[string]bool)
	for _, it := range items {
		if it == nil {
			continue
		}
		if wanted[strings.ToLower(strings.TrimSpace(it.Code))] ||
			wanted[strings.ToLower(strings.TrimSpace(it.Name))] ||
			wanted[strings.ToLower(strings.TrimSpace(it.ID))] {
			matchedItems = append(matchedItems, it)
			matchedItemIDs[it.ID] = true
		}
	}

	matchedMappings := make([]*types.ItemMapping, 0)
	for _, m := range mappings {
		if m != nil && matchedItemIDs[m.ReportingItemID] {
			matchedMappings = append(matchedMappings, m)
		}
	}
	return matchedItems, matchedMappings, true
}

func formatBasisDatePtr(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(reportingBasisDateLayout)
}

func formatEffectiveRange(from, to *time.Time) string {
	fromStr := formatBasisDatePtr(from)
	toStr := formatBasisDatePtr(to)
	switch {
	case fromStr != "" && toStr != "":
		return fromStr + " ~ " + toStr
	case fromStr != "":
		return fromStr + " ~ 至今"
	case toStr != "":
		return "不限 ~ " + toStr
	default:
		return "未设置生效区间"
	}
}

func findLatestDraftVersionNo(versions []*types.BankBasis) int {
	latest := 0
	for _, v := range versions {
		if v == nil || v.Status != types.BasisStatusDraft {
			continue
		}
		if v.VersionNo > latest {
			latest = v.VersionNo
		}
	}
	return latest
}

func formatPublishedVersionsHint(versions []*types.BankBasis) string {
	parts := make([]string, 0)
	for _, v := range versions {
		if v == nil || v.Status != types.BasisStatusPublished {
			continue
		}
		parts = append(parts, fmt.Sprintf("v%d(%s)", v.VersionNo, formatEffectiveRange(v.EffectiveFrom, v.EffectiveTo)))
	}
	return strings.Join(parts, "、")
}

func buildEffectivePeriodNote(
	bankAlias string,
	requestedPeriod string,
	bankBasis *types.BankBasis,
	availableVersionsHint string,
	unpublishedDraftVersionNo int,
) string {
	if bankAlias == "" {
		return "当前仅查询监管标准口径（未包含银行口径库）。"
	}
	if bankBasis == nil {
		if requestedPeriod != "" {
			if availableVersionsHint != "" {
				return fmt.Sprintf("%s 在报送期 %s 无生效的已发布银行口径（已有已发布版本：%s）。",
					bankAlias, requestedPeriod, availableVersionsHint)
			}
			if unpublishedDraftVersionNo > 0 {
				return fmt.Sprintf("%s 在报送期 %s 无生效的已发布银行口径（检测到存在未发布的草稿 v%d，请在空间「报送口径」页确认并发布后方可引用）。",
					bankAlias, requestedPeriod, unpublishedDraftVersionNo)
			}
			return fmt.Sprintf("%s 在报送期 %s 无生效的已发布银行口径。", bankAlias, requestedPeriod)
		}
		if unpublishedDraftVersionNo > 0 {
			return fmt.Sprintf("%s 对该报送表暂无已发布银行口径版本（检测到存在未发布的草稿 v%d，请在空间「报送口径」页确认并发布后方可引用）。",
				bankAlias, unpublishedDraftVersionNo)
		}
		return fmt.Sprintf("%s 对该报送表暂无已发布银行口径版本。", bankAlias)
	}
	rangeLabel := formatEffectiveRange(bankBasis.EffectiveFrom, bankBasis.EffectiveTo)
	if requestedPeriod == "" {
		return fmt.Sprintf("未指定报送期，已自动采用 %s 当前生效版本 v%d（生效区间：%s）。",
			bankAlias, bankBasis.VersionNo, rangeLabel)
	}
	return fmt.Sprintf("按指定报送期 %s 匹配到 %s 银行口径版本 v%d（生效区间：%s）。",
		requestedPeriod, bankAlias, bankBasis.VersionNo, rangeLabel)
}

func formatVersionBadge(v *types.ReportingSystemVersion) string {
	if v == nil {
		return ""
	}
	sysLabel := reportingSystemDisplayName(v.SystemCode)
	if strings.TrimSpace(v.VersionLabel) != "" {
		return fmt.Sprintf("%s · %s", sysLabel, v.VersionLabel)
	}
	return sysLabel
}

func buildSourceAnchorPayload(target string, anchor *types.BasisSourceAnchor) map[string]interface{} {
	if anchor == nil || (anchor.KnowledgeID == "" && anchor.ClauseID == "" && anchor.Sheet == "" && anchor.Row == 0) {
		return nil
	}
	m := map[string]interface{}{
		"target": target,
	}
	if anchor.KnowledgeID != "" {
		m["knowledge_id"] = anchor.KnowledgeID
	}
	if anchor.Sheet != "" {
		m["sheet"] = anchor.Sheet
	}
	if anchor.Row > 0 {
		m["row"] = anchor.Row
	}
	if anchor.ClauseID != "" {
		m["clause_id"] = anchor.ClauseID
	}
	return m
}

func buildReportingBasisResultData(
	version *types.ReportingSystemVersion,
	table *types.ReportingTable,
	items []*types.ReportingItem,
	bankBasis *types.BankBasis,
	segments []*types.BasisSegment,
	mappings []*types.ItemMapping,
	correspondences []*types.ReportingItemCorrespondence,
	versionsByID map[string]*types.ReportingSystemVersion,
	bankAlias string,
	periodStr string,
	periodDefaulted bool,
	effectivePeriodNote string,
	canReadStandard bool,
) map[string]interface{} {
	var versionData map[string]interface{}
	var systemCodeStr, regulationVersionStr string
	if version != nil {
		systemCodeStr = string(version.SystemCode)
		regulationVersionStr = version.VersionLabel
		versionData = map[string]interface{}{
			"id":                   version.ID,
			"system_code":          systemCodeStr,
			"system_label":         reportingSystemDisplayName(version.SystemCode),
			"version_label":        version.VersionLabel,
			"effective_from":       formatBasisDatePtr(version.EffectiveFrom),
			"effective_to":         formatBasisDatePtr(version.EffectiveTo),
			"pending_verification": version.PendingVerification,
		}
		if canReadStandard && len(version.SourceKnowledgeIDs) > 0 {
			versionData["source_knowledge_ids"] = append([]string(nil), version.SourceKnowledgeIDs...)
		}
	}

	tableData := map[string]interface{}{
		"id":            table.ID,
		"code":          table.Code,
		"name":          table.Name,
		"frequency":     table.Frequency,
		"load_type":     table.LoadType,
		"enabled_from":  formatBasisDatePtr(table.EnabledFrom),
		"disabled_from": formatBasisDatePtr(table.DisabledFrom),
		"seq":           table.Seq,
	}
	anchors := make([]map[string]interface{}, 0)
	if canReadStandard {
		if table.CollectionScope != "" {
			tableData["collection_scope"] = table.CollectionScope
		}
		if table.RegulatorNotes != "" {
			tableData["regulator_notes"] = table.RegulatorNotes
		}
		if a := buildSourceAnchorPayload("table", table.SourceAnchor); a != nil {
			tableData["source_anchor"] = a
			anchors = append(anchors, a)
		}
	}

	itemByID := make(map[string]*types.ReportingItem, len(items))
	itemsData := make([]map[string]interface{}, 0, len(items))
	for _, it := range items {
		if it == nil {
			continue
		}
		itemByID[it.ID] = it
		row := map[string]interface{}{
			"id":          it.ID,
			"code":        it.Code,
			"name":        it.Name,
			"name_en":     it.NameEN,
			"data_format": it.DataFormat,
			"seq":         it.Seq,
		}
		if canReadStandard {
			row["definition"] = it.Definition
			row["filling_rule"] = it.FillingRule
			row["code_values"] = it.CodeValues
			row["is_formula"] = it.IsFormula
			row["formula"] = it.Formula
			row["pending_verification"] = it.PendingVerification
			if a := buildSourceAnchorPayload(firstNonEmptyStr(it.Code, it.Name), it.SourceAnchor); a != nil {
				row["source_anchor"] = a
				anchors = append(anchors, a)
			}
		}
		itemsData = append(itemsData, row)
	}

	var bankBasisData map[string]interface{}
	if bankBasis != nil {
		bankBasisData = map[string]interface{}{
			"id":             bankBasis.ID,
			"version_no":     bankBasis.VersionNo,
			"status":         string(bankBasis.Status),
			"effective_from": formatBasisDatePtr(bankBasis.EffectiveFrom),
			"effective_to":   formatBasisDatePtr(bankBasis.EffectiveTo),
			"change_note":    bankBasis.ChangeNote,
		}
		if bankBasis.PublishedAt != nil && !bankBasis.PublishedAt.IsZero() {
			bankBasisData["published_at"] = bankBasis.PublishedAt.UTC().Format(time.RFC3339)
		}
	}

	segByID := make(map[string]*types.BasisSegment, len(segments))
	segmentsData := make([]map[string]interface{}, 0, len(segments))
	for _, seg := range segments {
		if seg == nil {
			continue
		}
		segByID[seg.ID] = seg
		segmentsData = append(segmentsData, map[string]interface{}{
			"id":               seg.ID,
			"seq":              seg.Seq,
			"name":             seg.Name,
			"source_systems":   seg.SourceSystems,
			"source_screens":   seg.SourceScreens,
			"collection_scope": seg.CollectionScope,
			"filters":          seg.Filters,
			"business_rules":   seg.BusinessRules,
			"remarks":          seg.Remarks,
			"tech_main_table":  seg.TechMainTable,
			"tech_joins":       seg.TechJoins,
			"tech_conditions":  seg.TechConditions,
		})
	}

	mappingsData := make([]map[string]interface{}, 0, len(mappings))
	for _, m := range mappings {
		if m == nil {
			continue
		}
		row := map[string]interface{}{
			"id":                m.ID,
			"segment_id":        m.SegmentID,
			"item_id":           m.ReportingItemID,
			"reporting_item_id": m.ReportingItemID,
			"source_system":     m.SourceSystem,
			"screen":            m.Screen,
			"screen_field":      m.ScreenField,
			"business_rule":     m.BusinessRule,
			"remarks":           m.Remarks,
			"mapping_method":    mappingMethodStr(m.MappingMethod),
			"expression":        m.Expression,
			"source_fields":     m.SourceFields,
			"measure":           m.Measure,
			"dimension_filter":  m.DimensionFilter,
			"satisfaction":      satisfactionStr(m.Satisfaction),
			"satisfaction_note": m.SatisfactionNote,
			"open_question":     m.OpenQuestion,
		}
		if seg := segByID[m.SegmentID]; seg != nil {
			row["segment_name"] = seg.Name
		}
		if it := itemByID[m.ReportingItemID]; it != nil {
			row["item_code"] = it.Code
			row["item_name"] = it.Name
		}
		mappingsData = append(mappingsData, row)
	}

	corrsData := make([]map[string]interface{}, 0, len(correspondences))
	for _, c := range correspondences {
		if c == nil {
			continue
		}
		fromVer := versionsByID[c.FromVersionID]
		toVer := versionsByID[c.ToVersionID]
		row := map[string]interface{}{
			"id":                 c.ID,
			"from_item_id":       c.FromItemID,
			"to_item_id":         c.ToItemID,
			"from_version_id":    c.FromVersionID,
			"to_version_id":      c.ToVersionID,
			"from_version_label": formatVersionBadgeOrID(fromVer, c.FromVersionID),
			"to_version_label":   formatVersionBadgeOrID(toVer, c.ToVersionID),
			"relation":           string(c.Relation),
			"diff_note":          c.DiffNote,
			"source_note":        c.SourceNote,
		}
		if fromVer != nil {
			row["from_system"] = reportingSystemDisplayName(fromVer.SystemCode)
			row["from_version"] = fromVer.VersionLabel
		}
		if toVer != nil {
			row["to_system"] = reportingSystemDisplayName(toVer.SystemCode)
			row["to_version"] = toVer.VersionLabel
		}
		if it := itemByID[c.FromItemID]; it != nil {
			row["from_item_code"] = it.Code
			row["from_item_name"] = it.Name
		}
		if it := itemByID[c.ToItemID]; it != nil {
			row["to_item_code"] = it.Code
			row["to_item_name"] = it.Name
		}
		corrsData = append(corrsData, row)
	}

	resolvedPeriod := periodStr
	if resolvedPeriod == "" && bankBasis != nil {
		resolvedPeriod = formatBasisDatePtr(bankBasis.EffectiveFrom)
	}

	return map[string]interface{}{
		"display_type":            "reporting_basis",
		"need_bank_choice":        false,
		"bank_alias":              bankAlias,
		"period":                  periodStr,
		"resolved_period":         resolvedPeriod,
		"period_defaulted":        periodDefaulted,
		"effective_period_note":   effectivePeriodNote,
		"standard_readable":       canReadStandard,
		"standard_basis_redacted": !canReadStandard,
		"table_id":                table.ID,
		"table_code":              table.Code,
		"table_name":              table.Name,
		"system_code":             systemCodeStr,
		"regulation_version":      regulationVersionStr,
		"system_version":          versionData,
		"table":                   tableData,
		"bank_basis":              bankBasisData,
		"items":                   itemsData,
		"segments":                segmentsData,
		"mappings":                mappingsData,
		"correspondences":         corrsData,
		"source_anchors":          anchors,
	}
}

func formatVersionBadgeOrID(v *types.ReportingSystemVersion, fallbackID string) string {
	if v != nil {
		return formatVersionBadge(v)
	}
	return fallbackID
}

func formatReportingBasisOutput(
	version *types.ReportingSystemVersion,
	table *types.ReportingTable,
	allItems []*types.ReportingItem,
	items []*types.ReportingItem,
	itemFilterApplied bool,
	bankBasis *types.BankBasis,
	segments []*types.BasisSegment,
	mappings []*types.ItemMapping,
	correspondences []*types.ReportingItemCorrespondence,
	versionsByID map[string]*types.ReportingSystemVersion,
	bankAlias string,
	effectivePeriodNote string,
	canReadStandard bool,
) string {
	var b strings.Builder

	// Header: system version + table identity.
	if version != nil {
		fmt.Fprintf(&b, "【报送体系】%s", formatVersionBadge(version))
		if version.EffectiveFrom != nil || version.EffectiveTo != nil {
			fmt.Fprintf(&b, "（制度生效区间：%s）", formatEffectiveRange(version.EffectiveFrom, version.EffectiveTo))
		}
		if version.PendingVerification {
			b.WriteString(" [待核实]")
		}
		b.WriteString("\n")
	}

	tableLabel := table.Name
	if strings.TrimSpace(table.Code) != "" {
		tableLabel = fmt.Sprintf("%s (%s)", table.Name, table.Code)
	}
	fmt.Fprintf(&b, "【报送表】%s (table_id=%s)", tableLabel, table.ID)
	metaParts := make([]string, 0, 2)
	if table.Frequency != "" {
		metaParts = append(metaParts, "报送频度："+table.Frequency)
	}
	if table.LoadType != "" {
		metaParts = append(metaParts, "报送方式："+table.LoadType)
	}
	if len(metaParts) > 0 {
		fmt.Fprintf(&b, " | %s", strings.Join(metaParts, "，"))
	}
	b.WriteString("\n")

	if bankAlias != "" {
		fmt.Fprintf(&b, "【银行主体】%s\n", bankAlias)
	}
	if effectivePeriodNote != "" {
		fmt.Fprintf(&b, "【版本与报送期】%s\n", effectivePeriodNote)
	}
	if bankBasis != nil && strings.TrimSpace(bankBasis.ChangeNote) != "" {
		fmt.Fprintf(&b, "【修订说明】%s\n", bankBasis.ChangeNote)
	}

	if canReadStandard {
		if strings.TrimSpace(table.CollectionScope) != "" {
			fmt.Fprintf(&b, "【表级采集范围】%s\n", table.CollectionScope)
		}
		if strings.TrimSpace(table.RegulatorNotes) != "" {
			fmt.Fprintf(&b, "【监管注意事项】%s\n", table.RegulatorNotes)
		}
		if anchorText := formatSourceAnchorText(table.SourceAnchor); anchorText != "" {
			fmt.Fprintf(&b, "【表级原文锚点】%s\n", anchorText)
		}
	} else {
		b.WriteString("【权限提示】当前调用者对标准口径 Space 无读权限，监管口径定义、填报规则、码值、公式、原文锚点及跨体系对应已按最小权限脱敏，仅展示报送项编码与名称。\n")
	}

	// Bank Basis segments.
	if len(segments) > 0 {
		fmt.Fprintf(&b, "\n## %s 口径段定义（共 %d 段）\n", bankAlias, len(segments))
		for _, seg := range segments {
			if seg == nil {
				continue
			}
			fmt.Fprintf(&b, "- [%d] %s", seg.Seq, seg.Name)
			details := make([]string, 0, 8)
			if seg.SourceSystems != "" {
				details = append(details, "来源系统="+seg.SourceSystems)
			}
			if seg.SourceScreens != "" {
				details = append(details, "来源画面="+seg.SourceScreens)
			}
			if seg.CollectionScope != "" {
				details = append(details, "采集范围="+seg.CollectionScope)
			}
			if seg.Filters != "" {
				details = append(details, "过滤条件="+seg.Filters)
			}
			if seg.BusinessRules != "" {
				details = append(details, "业务规则="+seg.BusinessRules)
			}
			if seg.TechMainTable != "" {
				details = append(details, "主表="+seg.TechMainTable)
			}
			if seg.TechJoins != "" {
				details = append(details, "关联="+seg.TechJoins)
			}
			if seg.TechConditions != "" {
				details = append(details, "技术条件="+seg.TechConditions)
			}
			if seg.Remarks != "" {
				details = append(details, "备注="+seg.Remarks)
			}
			if len(details) > 0 {
				fmt.Fprintf(&b, "：%s", strings.Join(details, "；"))
			}
			b.WriteString("\n")
		}
	}

	// Build segment lookup & mappings grouped by item ID.
	segNameByID := make(map[string]string, len(segments))
	for _, seg := range segments {
		if seg != nil {
			segNameByID[seg.ID] = seg.Name
		}
	}
	mappingsByItem := make(map[string][]*types.ItemMapping)
	for _, m := range mappings {
		if m != nil {
			mappingsByItem[m.ReportingItemID] = append(mappingsByItem[m.ReportingItemID], m)
		}
	}

	// Items & mappings section.
	maxDetailedItems := reportingBasisOutputMaxItems
	if itemFilterApplied {
		maxDetailedItems = reportingBasisOutputMaxFilteredItems
	}
	if len(items) == 0 {
		if itemFilterApplied {
			fmt.Fprintf(&b, "\n未找到匹配指定 item_codes 的报送项（该表共有 %d 个报送项，可使用 search_reporting_items 查找准确编码或名称）。\n", len(allItems))
		} else {
			b.WriteString("\n该报送表暂无报送项记录。\n")
		}
	} else {
		fmt.Fprintf(&b, "\n## 报送项与口径映射（当前展示 %d 项，全表共 %d 项）\n", len(items), len(allItems))
		shownMappings := 0
		truncatedItems := 0
		truncatedMappings := false
		for i, it := range items {
			if it == nil {
				continue
			}
			if i >= maxDetailedItems {
				truncatedItems = len(items) - i
				break
			}
			itemHeader := it.Name
			if strings.TrimSpace(it.Code) != "" {
				itemHeader = fmt.Sprintf("%s [%s]", it.Name, it.Code)
			}
			fmt.Fprintf(&b, "\n### %d. %s", i+1, itemHeader)
			attrs := make([]string, 0, 2)
			if it.NameEN != "" {
				attrs = append(attrs, it.NameEN)
			}
			if it.DataFormat != "" {
				attrs = append(attrs, it.DataFormat)
			}
			if len(attrs) > 0 {
				fmt.Fprintf(&b, "（%s）", strings.Join(attrs, " / "))
			}
			if canReadStandard && it.PendingVerification {
				b.WriteString(" [待核实]")
			}
			b.WriteString("\n")

			if canReadStandard {
				if it.Definition != "" {
					fmt.Fprintf(&b, "- 监管定义：%s\n", it.Definition)
				}
				if it.FillingRule != "" {
					fmt.Fprintf(&b, "- 填报说明：%s\n", it.FillingRule)
				}
				if it.CodeValues != "" {
					fmt.Fprintf(&b, "- 码值说明：%s\n", it.CodeValues)
				}
				if it.IsFormula || it.Formula != "" {
					fmt.Fprintf(&b, "- 指标公式：%s\n", it.Formula)
				}
				if anchorText := formatSourceAnchorText(it.SourceAnchor); anchorText != "" {
					fmt.Fprintf(&b, "- 原文锚点：%s\n", anchorText)
				}
			}

			itemMappings := mappingsByItem[it.ID]
			for _, m := range itemMappings {
				if shownMappings >= reportingBasisOutputMaxMappings {
					truncatedMappings = true
					break
				}
				shownMappings++
				segName := segNameByID[m.SegmentID]
				if segName == "" {
					segName = m.SegmentID
				}
				fmt.Fprintf(&b, "- %s · 口径段[%s]：", bankAlias, segName)
				parts := formatMappingParts(m)
				if len(parts) == 0 {
					b.WriteString("（无映射明细）")
				} else {
					b.WriteString(strings.Join(parts, "；"))
				}
				b.WriteString("\n")
			}
		}

		if truncatedItems > 0 || truncatedMappings {
			fmt.Fprintf(&b, "\n（注：为控制上下文长度，已省略其余 %d 个报送项或超出 %d 条的字段映射；如需查看完整明细，请传入 item_codes 参数精准查询。）\n",
				truncatedItems, reportingBasisOutputMaxMappings)
		}
	}

	// Cross-system correspondences.
	if len(correspondences) > 0 {
		itemLabelByID := make(map[string]string, len(items))
		for _, it := range items {
			if it != nil {
				if it.Code != "" {
					itemLabelByID[it.ID] = fmt.Sprintf("%s[%s]", it.Name, it.Code)
				} else {
					itemLabelByID[it.ID] = it.Name
				}
			}
		}
		fmt.Fprintf(&b, "\n## 跨体系对应关系（共 %d 条）\n", len(correspondences))
		for _, c := range correspondences {
			if c == nil {
				continue
			}
			fromItem := firstNonEmptyStr(itemLabelByID[c.FromItemID], c.FromItemID)
			toItem := firstNonEmptyStr(itemLabelByID[c.ToItemID], c.ToItemID)
			fromVer := formatVersionBadgeOrID(versionsByID[c.FromVersionID], c.FromVersionID)
			toVer := formatVersionBadgeOrID(versionsByID[c.ToVersionID], c.ToVersionID)
			relLabel := "一致"
			if c.Relation == types.CorrespondenceDiffers {
				relLabel = "存在差异"
			}
			fmt.Fprintf(&b, "- (%s) %s <-> (%s) %s | 关系：%s",
				fromVer, fromItem, toVer, toItem, relLabel)
			if c.DiffNote != "" {
				fmt.Fprintf(&b, " | 差异说明：%s", c.DiffNote)
			}
			if c.SourceNote != "" {
				fmt.Fprintf(&b, " | 来源：%s", c.SourceNote)
			}
			b.WriteString("\n")
		}
	}

	return b.String()
}

func formatMappingParts(m *types.ItemMapping) []string {
	parts := make([]string, 0, 10)
	if method := mappingMethodStr(m.MappingMethod); method != "" {
		parts = append(parts, "映射方式="+method)
	}
	if m.Expression != "" {
		parts = append(parts, "取数表达式="+m.Expression)
	}
	if len(m.SourceFields) > 0 {
		refs := make([]string, 0, len(m.SourceFields))
		for _, sf := range m.SourceFields {
			ref := strings.TrimSpace(sf.Table)
			if sf.Field != "" {
				if ref != "" {
					ref += "." + sf.Field
				} else {
					ref = sf.Field
				}
			}
			if sf.Label != "" {
				ref += "(" + sf.Label + ")"
			}
			if ref != "" {
				refs = append(refs, ref)
			}
		}
		if len(refs) > 0 {
			parts = append(parts, "源字段="+strings.Join(refs, ", "))
		}
	}
	if m.SourceSystem != "" {
		parts = append(parts, "源系统="+m.SourceSystem)
	}
	if m.Screen != "" {
		parts = append(parts, "画面="+m.Screen)
	}
	if m.ScreenField != "" {
		parts = append(parts, "画面字段="+m.ScreenField)
	}
	if m.BusinessRule != "" {
		parts = append(parts, "业务规则="+m.BusinessRule)
	}
	if m.Measure != "" {
		parts = append(parts, "度量="+m.Measure)
	}
	if m.DimensionFilter != "" {
		parts = append(parts, "维度筛选="+m.DimensionFilter)
	}
	if satVal := satisfactionStr(m.Satisfaction); satVal != "" {
		sat := "满足情况=" + satVal
		if m.SatisfactionNote != "" {
			sat += "(" + m.SatisfactionNote + ")"
		}
		parts = append(parts, sat)
	}
	if m.OpenQuestion != "" {
		parts = append(parts, "待确认="+m.OpenQuestion)
	}
	if m.Remarks != "" {
		parts = append(parts, "备注="+m.Remarks)
	}
	return parts
}

func formatSourceAnchorText(anchor *types.BasisSourceAnchor) string {
	if anchor == nil {
		return ""
	}
	parts := make([]string, 0, 4)
	if anchor.KnowledgeID != "" {
		// Use knowledge_id="..." attribute syntax so modelcontext registers and
		// compacts the document reference to a doc://N handle for read_document.
		parts = append(parts, fmt.Sprintf(`knowledge_id="%s"`, anchor.KnowledgeID))
	}
	if anchor.Sheet != "" {
		parts = append(parts, "sheet="+anchor.Sheet)
	}
	if anchor.Row > 0 {
		parts = append(parts, fmt.Sprintf("row=%d", anchor.Row))
	}
	if anchor.ClauseID != "" {
		parts = append(parts, "clause_id="+anchor.ClauseID)
	}
	return strings.Join(parts, ", ")
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func mappingMethodStr(m *types.MappingMethod) string {
	if m == nil {
		return ""
	}
	return string(*m)
}

func satisfactionStr(s *types.BasisSatisfaction) string {
	if s == nil {
		return ""
	}
	return string(*s)
}
