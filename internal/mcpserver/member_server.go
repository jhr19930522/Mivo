package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

const (
	memberServerName    = "mivo"
	memberServerVersion = "1.0.0"

	memberServerInstructions = "Mivo enterprise knowledge workbench (read-only Phase 1 MCP). " +
		"Start with list_spaces to see your authorized Spaces with External API Exposure enabled " +
		"(Personal Vaults are always excluded), then use search_knowledge for hybrid semantic and keyword retrieval, " +
		"grep_chunks for exact or regular-expression text matching, list_documents to browse Documents in a Space, " +
		"and read_document to read a Document's text Chunks in order."
)

func (s *Server) initMemberServer() {
	s.memberMCP = server.NewMCPServer(
		memberServerName,
		memberServerVersion,
		server.WithToolCapabilities(false),
		server.WithRecovery(),
		server.WithToolFilter(s.filterMemberTools),
		server.WithToolHandlerMiddleware(s.guardMemberTool),
		server.WithInstructions(memberServerInstructions),
	)
	s.memberMCP.AddTools(s.memberToolCatalog()...)
	s.memberHandler = server.NewStreamableHTTPServer(
		s.memberMCP,
		server.WithStateLess(true),
	)
}

func (s *Server) memberToolCatalog() []server.ServerTool {
	return []server.ServerTool{
		{Tool: memberListSpacesTool(), Handler: s.handleListSpaces},
		{Tool: memberSearchKnowledgeTool(), Handler: s.handleSearchKnowledge},
		{Tool: memberGrepChunksTool(), Handler: s.handleGrepChunks},
		{Tool: memberListDocumentsTool(), Handler: s.handleListDocuments},
		{Tool: memberReadDocumentTool(), Handler: s.handleReadDocument},
	}
}

func (s *Server) filterMemberTools(ctx context.Context, all []mcp.Tool) []mcp.Tool {
	if !types.IsMemberAPIKeyContext(ctx) {
		return nil
	}
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return nil
	}
	out := make([]mcp.Tool, 0, len(all))
	for _, t := range all {
		if types.IsMemberMCPPhase1Tool(t.Name) && ep.HasTool(t.Name) {
			out = append(out, t)
		}
	}
	return out
}

func (s *Server) guardMemberTool(next server.ToolHandlerFunc) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if !types.IsMemberAPIKeyContext(ctx) {
			return mcp.NewToolResultError("unauthorized"), nil
		}
		ep, err := endpointFromContext(ctx)
		if err != nil {
			return mcp.NewToolResultError("unauthorized"), nil
		}
		if !types.IsMemberMCPPhase1Tool(req.Params.Name) || !ep.HasTool(req.Params.Name) {
			return mcp.NewToolResultErrorf("tool %q is not enabled on Mivo's read-only MCP server", req.Params.Name), nil
		}
		if s.limiter != nil && !s.limiter.Allow(ctx, ep.ID, ep.RateLimitPerMinute) {
			return mcp.NewToolResultError("rate limit exceeded for this API key, retry shortly"), nil
		}
		result, err := next(ctx, req)
		if err != nil {
			return result, err
		}
		return s.rewriteResourceURLs(ctx, ep, result), nil
	}
}

func memberListSpacesTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolListSpaces,
		mcp.WithDescription("List the Mivo Spaces accessible to this Member API Key (live intersection of the "+
			"Member's readable Spaces, Spaces with External API Exposure enabled, and non-Personal-Vault Spaces). "+
			"Returns each Space's id, name, description, space_type, and retrieval capabilities. Call this first "+
			"to discover available Spaces."),
		readOnlyEndpointAnnotations(),
	)
}

func memberSearchKnowledgeTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolSearchKnowledge,
		mcp.WithDescription("Hybrid semantic and keyword search across authorized Mivo Spaces with External API "+
			"Exposure enabled (Personal Vaults are always excluded). Returns relevant Chunks with Document ids, "+
			"titles, filenames, source_locators, page_no, anchor, and excerpt metadata."),
		mcp.WithString("query", mcp.Required(), mcp.Description("A natural-language question, topic, or exact terms to search")),
		mcp.WithString("mode", mcp.Description("hybrid (default), semantic, or keyword"),
			mcp.Enum(tools.SearchModeHybrid, tools.SearchModeSemantic, tools.SearchModeKeyword)),
		mcp.WithNumber("limit", mcp.Description("Maximum Chunks to return, default 10, max 30")),
		mcp.WithArray("space_ids", mcp.WithStringItems(),
			mcp.Description("Optional Space ids or exact names to restrict the search; defaults to all exposed Spaces in scope")),
		mcp.WithArray("knowledge_base_ids", mcp.WithStringItems(),
			mcp.Description("Alias for space_ids")),
		mcp.WithArray("document_ids",
			mcp.MinItems(1), mcp.MaxItems(maxSearchKnowledgeDocuments), mcp.WithStringItems(mcp.MinLength(1)),
			mcp.Description("Optional list of 1 to 100 Document ids to restrict retrieval before ranking")),
		mcp.WithArray("knowledge_ids",
			mcp.MinItems(1), mcp.MaxItems(maxSearchKnowledgeDocuments), mcp.WithStringItems(mcp.MinLength(1)),
			mcp.Description("Alias for document_ids")),
		readOnlyEndpointAnnotations(),
	)
}

func memberGrepChunksTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolGrepChunks,
		mcp.WithDescription("Case-insensitive regular-expression search across Chunks inside authorized Mivo Spaces "+
			"with External API Exposure enabled (Personal Vaults are always excluded). Ideal for exact terms, "+
			"identifiers, error codes, or product names."),
		mcp.WithString("query", mcp.Required(), mcp.Description("Regular expression (POSIX, case-insensitive) to match "+
			"against Chunk text; invalid regex syntax is matched literally")),
		mcp.WithNumber("limit", mcp.Description("Maximum Chunks to return, default 10, max 30")),
		mcp.WithArray("space_ids", mcp.WithStringItems(),
			mcp.Description("Optional Space ids or exact names to restrict the search")),
		mcp.WithArray("knowledge_base_ids", mcp.WithStringItems(),
			mcp.Description("Alias for space_ids")),
		readOnlyEndpointAnnotations(),
	)
}

func memberListDocumentsTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolListDocuments,
		mcp.WithDescription("List Documents inside one authorized Mivo Space with External API Exposure enabled "+
			"(Personal Vaults are always excluded). Returns Document ids that read_document accepts."),
		mcp.WithString("space_id", mcp.Description("Space id or exact name (required unless knowledge_base_id is provided)")),
		mcp.WithString("knowledge_base_id", mcp.Description("Alias for space_id")),
		mcp.WithString("keyword", mcp.Description("Optional substring to filter Document titles")),
		mcp.WithNumber("page", mcp.Description("1-based page number, default 1")),
		mcp.WithNumber("page_size", mcp.Description("Documents per page, default 20, max 100")),
		readOnlyEndpointAnnotations(),
	)
}

func memberReadDocumentTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolReadDocument,
		mcp.WithDescription("Read a Document's metadata and ordered Chunks inside an authorized Mivo Space with "+
			"External API Exposure enabled (Personal Vaults are always excluded). Page with offset and limit, or "+
			"pass query to match whitespace-separated keywords."),
		mcp.WithString("document_id", mcp.Description("Document id from search_knowledge or list_documents (required unless knowledge_id is provided)")),
		mcp.WithString("knowledge_id", mcp.Description("Alias for document_id")),
		mcp.WithNumber("offset", mcp.Description("0-based position in Document reading order, default 0")),
		mcp.WithNumber("limit", mcp.Description("Chunks per page without query, default 20, max 100")),
		mcp.WithString("query", mcp.Description("Optional case-insensitive keywords split on whitespace")),
		readOnlyEndpointAnnotations(),
	)
}

type spaceSummary struct {
	ID                 string          `json:"id"`
	Name               string          `json:"name"`
	Description        string          `json:"description,omitempty"`
	SpaceType          types.SpaceType `json:"space_type"`
	ExternalAPIEnabled bool            `json:"external_api_enabled"`
	Type               string          `json:"type"`
	Capabilities       []string        `json:"capabilities"`
}

func summarizeSpace(kb *types.KnowledgeBase) spaceSummary {
	caps := []string{}
	if kb.IsVectorEnabled() {
		caps = append(caps, "semantic")
	}
	if kb.IsKeywordEnabled() {
		caps = append(caps, "keyword")
	}
	return spaceSummary{
		ID:                 kb.ID,
		Name:               kb.Name,
		Description:        kb.Description,
		SpaceType:          kb.SpaceType,
		ExternalAPIEnabled: kb.ExternalAPIEnabled,
		Type:               kb.Type,
		Capabilities:       caps,
	}
}

func (s *Server) handleListSpaces(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return mcp.NewToolResultError("unauthorized"), nil
	}
	spaces, err := s.allowedKnowledgeBases(ctx, ep)
	if err != nil {
		return mcp.NewToolResultErrorFromErr("failed to list spaces", err), nil
	}
	out := make([]spaceSummary, 0, len(spaces))
	for _, kb := range spaces {
		out = append(out, summarizeSpace(kb))
	}
	return jsonResult(map[string]any{
		"spaces": out,
		"total":  len(out),
	})
}

func resolveSpaceSelectorArg(req mcp.CallToolRequest) (string, error) {
	args := req.GetArguments()
	spaceVal, hasSpace := args["space_id"]
	kbVal, hasKB := args["knowledge_base_id"]

	var spaceID, kbID string
	if hasSpace {
		s, ok := spaceVal.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return "", fmt.Errorf("space_id must be a non-empty string")
		}
		spaceID = strings.TrimSpace(s)
	}
	if hasKB {
		k, ok := kbVal.(string)
		if !ok || strings.TrimSpace(k) == "" {
			return "", fmt.Errorf("knowledge_base_id must be a non-empty string")
		}
		kbID = strings.TrimSpace(k)
	}
	if spaceID != "" && kbID != "" && !strings.EqualFold(spaceID, kbID) {
		return "", fmt.Errorf("space_id and knowledge_base_id must refer to the same Space")
	}
	if spaceID != "" {
		return spaceID, nil
	}
	if kbID != "" {
		return kbID, nil
	}
	return "", fmt.Errorf("knowledge_base_id is required")
}

func resolveDocumentIDArg(req mcp.CallToolRequest) (string, error) {
	args := req.GetArguments()
	docVal, hasDoc := args["document_id"]
	kVal, hasK := args["knowledge_id"]

	var docID, kID string
	if hasDoc {
		d, ok := docVal.(string)
		if !ok || strings.TrimSpace(d) == "" {
			return "", fmt.Errorf("document_id must be a non-empty string")
		}
		docID = strings.TrimSpace(d)
	}
	if hasK {
		k, ok := kVal.(string)
		if !ok || strings.TrimSpace(k) == "" {
			return "", fmt.Errorf("knowledge_id must be a non-empty string")
		}
		kID = strings.TrimSpace(k)
	}
	if docID != "" && kID != "" && docID != kID {
		return "", fmt.Errorf("document_id and knowledge_id must match")
	}
	if docID != "" {
		return docID, nil
	}
	if kID != "" {
		return kID, nil
	}
	return "", fmt.Errorf("knowledge_id is required")
}

func emptyMemberSearchResult(query, mode string) (*mcp.CallToolResult, error) {
	if strings.TrimSpace(mode) == "" {
		mode = tools.SearchModeHybrid
	}
	return jsonResult(map[string]any{
		"query":              query,
		"mode":               mode,
		"space_ids":          []string{},
		"knowledge_base_ids": []string{},
		"results":            []any{},
		"count":              0,
		"display_type":       "search_results",
	})
}

func enrichMemberSearchToolResult(res *types.ToolResult, spaceIDs []string) {
	if res == nil || res.Data == nil {
		return
	}
	res.Data["space_ids"] = spaceIDs
	rows, ok := res.Data["results"].([]map[string]interface{})
	if !ok {
		return
	}
	for _, row := range rows {
		if kbID, ok := row["knowledge_base_id"].(string); ok && kbID != "" {
			row["space_id"] = kbID
		}
		if kID, ok := row["knowledge_id"].(string); ok && kID != "" {
			row["document_id"] = kID
		}
		if _, hasExcerpt := row["excerpt"]; !hasExcerpt {
			if snippet, ok := row["match_snippet"].(string); ok && strings.TrimSpace(snippet) != "" {
				row["excerpt"] = strings.TrimSpace(snippet)
			}
		}
	}
}
