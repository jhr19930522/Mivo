package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	searchReportingItemsDefaultLimit = 10
	searchReportingItemsMaxLimit     = 20
)

var searchReportingItemsToolMeta = BaseTool{
	name: ToolSearchReportingItems,
	description: "Search candidate regulatory reporting items across authorized Reporting Basis Spaces by Chinese name, " +
		"item code, pinyin/initials, table name, or bank Basis Segment name.\n" +
		"Returns candidate reporting systems, versions, tables (with table_id), items (code and name), and matched segment names.\n" +
		"Follow up with get_reporting_basis(table_id=..., item_codes=[...]) to inspect full Standard Basis rules, Bank Basis mappings, source anchors, and cross-system correspondences.",
	schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "query": {
      "type": "string",
      "description": "Search keyword: Chinese item/table/segment name, field code, or pinyin/initials",
      "minLength": 1
    },
    "system": {
      "type": "string",
      "description": "Optional reporting system filter",
      "enum": ["east", "one_table", "r1104", "fin_base_data", "pboc_central"]
    },
    "limit": {
      "type": "integer",
      "description": "Maximum number of candidate items to return (default 10, max 20)",
      "minimum": 1,
      "maximum": 20
    }
  },
  "required": ["query"]
}`),
}

// SearchReportingItemsInput defines the arguments accepted by search_reporting_items.
type SearchReportingItemsInput struct {
	Query  string `json:"query"`
	System string `json:"system,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// SearchReportingItemsTool searches reporting items strictly within the Spaces
// authorized in SearchTargets (ADR-0011, ADR-0012).
type SearchReportingItemsTool struct {
	BaseTool
	repo          interfaces.ReportingBasisRepository
	searchTargets types.SearchTargets
}

// NewSearchReportingItemsTool constructs a search_reporting_items tool scoped to searchTargets.
func NewSearchReportingItemsTool(
	repo interfaces.ReportingBasisRepository,
	searchTargets types.SearchTargets,
) *SearchReportingItemsTool {
	return &SearchReportingItemsTool{
		BaseTool:      searchReportingItemsToolMeta,
		repo:          repo,
		searchTargets: searchTargets,
	}
}

// Execute searches candidate reporting items strictly within authorized SearchTargets Spaces.
func (t *SearchReportingItemsTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	var input SearchReportingItemsInput
	if err := json.Unmarshal(args, &input); err != nil {
		return &types.ToolResult{
			Success: false,
			Error:   fmt.Sprintf("Failed to parse arguments: %v", err),
		}, err
	}

	query := strings.TrimSpace(input.Query)
	if query == "" {
		return &types.ToolResult{
			Success: false,
			Error:   "query is required",
		}, fmt.Errorf("query is required")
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

	limit := input.Limit
	if limit <= 0 {
		limit = searchReportingItemsDefaultLimit
	}
	if limit > searchReportingItemsMaxLimit {
		limit = searchReportingItemsMaxLimit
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
			Error:   "no authorized knowledge bases in scope for reporting basis search",
		}, fmt.Errorf("no authorized knowledge bases in scope")
	}

	hits, err := t.repo.SearchItems(ctx, authorizedKBIDs, sysCode, query, limit)
	if err != nil {
		return &types.ToolResult{
			Success: false,
			Error:   fmt.Sprintf("failed to search reporting items: %v", err),
		}, err
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}

	itemsData := make([]map[string]interface{}, 0, len(hits))
	for _, hit := range hits {
		if hit == nil {
			continue
		}
		entry := map[string]interface{}{
			"system_code":       string(hit.SystemCode),
			"system_label":      reportingSystemDisplayName(hit.SystemCode),
			"system_version_id": hit.SystemVersionID,
			"version_label":     hit.VersionLabel,
			"table_id":          hit.TableID,
			"table_code":        hit.TableCode,
			"table_name":        hit.TableName,
			"item_id":           hit.ItemID,
			"item_code":         hit.ItemCode,
			"item_name":         hit.ItemName,
		}
		if len(hit.MatchedSegmentNames) > 0 {
			entry["matched_segment_names"] = append([]string(nil), hit.MatchedSegmentNames...)
		}
		itemsData = append(itemsData, entry)
	}

	data := map[string]interface{}{
		"display_type": "reporting_items_search",
		"query":        query,
		"system":       string(sysCode),
		"count":        len(itemsData),
		"items":        itemsData,
	}

	if len(itemsData) == 0 {
		msg := fmt.Sprintf("未在当前授权口径库中找到与 %q 匹配的报送项。", query)
		if sysCode != "" {
			msg = fmt.Sprintf("未在当前授权口径库的 %s 体系中找到与 %q 匹配的报送项。", reportingSystemDisplayName(sysCode), query)
		}
		if nodes, treeErr := t.repo.ListSystemTree(ctx, authorizedKBIDs); treeErr == nil {
			if len(nodes) == 0 {
				msg += "当前授权空间尚未导入结构化报送口径表，请直接使用 search_knowledge / read_document 检索制度原文。"
			} else {
				available := make([]string, 0, len(nodes))
				for _, node := range nodes {
					if node == nil || node.Version == nil {
						continue
					}
					label := reportingSystemDisplayName(node.Version.SystemCode)
					if ver := strings.TrimSpace(node.Version.VersionLabel); ver != "" {
						label = fmt.Sprintf("%s（%s，共%d张表）", label, ver, len(node.Tables))
					}
					available = append(available, label)
				}
				if len(available) > 0 {
					msg += "当前结构化口径库仅包含：" + strings.Join(available, "、") + "；未导入体系的填报说明与指标定义请直接调用 search_knowledge / read_document 检索原文，勿重复按空体系查询。"
				}
			}
		}
		return &types.ToolResult{
			Success: true,
			Output:  msg,
			Data:    data,
		}, nil
	}

	var b strings.Builder
	if sysCode != "" {
		fmt.Fprintf(&b, "在授权口径库（体系：%s）中找到 %d 个候选报送项（关键词：%q）：\n",
			reportingSystemDisplayName(sysCode), len(itemsData), query)
	} else {
		fmt.Fprintf(&b, "在授权口径库中找到 %d 个候选报送项（关键词：%q）：\n", len(itemsData), query)
	}

	for i, hit := range hits {
		if hit == nil {
			continue
		}
		sysLabel := reportingSystemDisplayName(hit.SystemCode)
		versionPart := strings.TrimSpace(hit.VersionLabel)
		if versionPart == "" {
			versionPart = string(hit.SystemCode)
		}
		tableLabel := hit.TableName
		if strings.TrimSpace(hit.TableCode) != "" {
			tableLabel = fmt.Sprintf("%s (%s)", hit.TableName, hit.TableCode)
		}
		itemLabel := hit.ItemName
		if strings.TrimSpace(hit.ItemCode) != "" {
			itemLabel = fmt.Sprintf("%s [%s]", hit.ItemName, hit.ItemCode)
		}
		fmt.Fprintf(&b, "%d. [%s · %s] 报送表：%s (table_id=%s) | 报送项：%s",
			i+1, sysLabel, versionPart, tableLabel, hit.TableID, itemLabel)
		if len(hit.MatchedSegmentNames) > 0 {
			fmt.Fprintf(&b, " | 命中口径段：%s", strings.Join(hit.MatchedSegmentNames, "、"))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n提示：可调用 get_reporting_basis（传入 table_id 与可选 item_codes）查询完整监管口径、银行版本化口径段映射与跨体系对应。")

	return &types.ToolResult{
		Success: true,
		Output:  b.String(),
		Data:    data,
	}, nil
}

func reportingSystemDisplayName(code types.ReportingSystemCode) string {
	return code.DisplayName()
}
