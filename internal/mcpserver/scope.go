package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/mark3labs/mcp-go/mcp"
)

// optionalKnowledgeBaseSelectors rejects malformed explicit scopes instead of
// silently widening them to the endpoint's default scope. Accepts both Mivo's
// space_ids parameter and the legacy knowledge_base_ids alias.
func optionalKnowledgeBaseSelectors(req mcp.CallToolRequest) ([]string, error) {
	args := req.GetArguments()
	_, hasSpaces := args["space_ids"]
	_, hasKBs := args["knowledge_base_ids"]
	if !hasSpaces && !hasKBs {
		return nil, nil
	}
	var selectors []string
	if hasSpaces {
		s, err := req.RequireStringSlice("space_ids")
		if err != nil {
			return nil, err
		}
		for _, selector := range s {
			if strings.TrimSpace(selector) == "" {
				return nil, fmt.Errorf("space_ids must not contain empty selectors")
			}
		}
		selectors = append(selectors, s...)
	}
	if hasKBs {
		k, err := req.RequireStringSlice("knowledge_base_ids")
		if err != nil {
			return nil, err
		}
		for _, selector := range k {
			if strings.TrimSpace(selector) == "" {
				return nil, fmt.Errorf("knowledge_base_ids must not contain empty selectors")
			}
		}
		selectors = append(selectors, k...)
	}
	return selectors, nil
}

// optionalDocumentSelectors parses document_ids and/or knowledge_ids when supplied.
// Returns (ids, supplied, err).
func optionalDocumentSelectors(req mcp.CallToolRequest) ([]string, bool, error) {
	args := req.GetArguments()
	_, hasDocs := args["document_ids"]
	_, hasKnowledge := args["knowledge_ids"]
	if !hasDocs && !hasKnowledge {
		return nil, false, nil
	}
	var ids []string
	if hasDocs {
		d, err := req.RequireStringSlice("document_ids")
		if err != nil {
			return nil, true, err
		}
		ids = append(ids, d...)
	}
	if hasKnowledge {
		k, err := req.RequireStringSlice("knowledge_ids")
		if err != nil {
			return nil, true, err
		}
		ids = append(ids, k...)
	}
	return ids, true, nil
}

// allowedKnowledgeBases returns every Space / knowledge base the caller may
// touch. For Member API Key calls (ADR-0005), it dynamically resolves the live
// intersection:
//
//	Member readable Spaces ∩ external_api_enabled = true ∩ space_type != 'personal_vault'
//
// and NEVER falls back to unrestricted workspace listing when that intersection
// is empty.
//
// For legacy workspace MCP endpoints (/mcp/:endpoint_id), each allowlist entry
// is re-authorized through access.ResolveKB; an unrestricted legacy endpoint
// sees the workspace's own knowledge bases.
func (s *Server) allowedKnowledgeBases(ctx context.Context, ep *types.MCPEndpoint) ([]*types.KnowledgeBase, error) {
	if scope, isMemberKey := types.MemberAPIKeyScopeFromContext(ctx); isMemberKey {
		if s.memberAPIKeyService == nil {
			return []*types.KnowledgeBase{}, nil
		}
		spaces, err := s.memberAPIKeyService.ResolveExternalExposedSpaces(ctx, scope.TenantID, scope.UserID)
		if err != nil {
			return nil, err
		}
		out := make([]*types.KnowledgeBase, 0, len(spaces))
		for _, kb := range spaces {
			if kb == nil || !kb.ExternalAPIEnabled || kb.SpaceType == types.SpaceTypePersonalVault {
				continue
			}
			out = append(out, kb)
		}
		return out, nil
	}
	if !ep.RestrictsKnowledgeBases() {
		return s.kbService.ListKnowledgeBases(ctx)
	}
	out := make([]*types.KnowledgeBase, 0, len(ep.KnowledgeBaseIDs))
	for _, id := range ep.KnowledgeBaseIDs {
		kb, err := s.authorizedKnowledgeBase(ctx, id, types.OrgRoleViewer)
		if err != nil {
			logger.Warnf(ctx, "[mcpserver] endpoint %s references unavailable knowledge base %s: %v",
				ep.ID, id, err)
			continue
		}
		out = append(out, kb)
	}
	return out, nil
}

// authorizedKnowledgeBase loads a knowledge base by ID and resolves the
// caller's permission on it (ownership or organization share). The returned
// error is access.ErrForbidden / ErrNotFound for authorization failures.
func (s *Server) authorizedKnowledgeBase(
	ctx context.Context, kbID string, required types.OrgMemberRole,
) (*types.KnowledgeBase, error) {
	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, strings.TrimSpace(kbID))
	if err != nil || kb == nil {
		return nil, access.ErrNotFound
	}
	if _, err := s.resolveKB(ctx, kb, required); err != nil {
		return nil, err
	}
	return kb, nil
}

func (s *Server) resolveKB(
	ctx context.Context, kb *types.KnowledgeBase, required types.OrgMemberRole,
) (*access.KBAccess, error) {
	request := access.KBRequest{
		Caller:     types.CallerFromContext(ctx),
		SpaceRoles: s.spaceMemberService,
	}
	return access.ResolveKB(ctx, request, kb, required, s.kbShareService, nil)
}

// scopedKBContext authorizes one knowledge base at the required permission
// and returns the context every document-level call must run under: it
// carries the resolved grant (so access.RequireKBWrite sees an explicit
// authorization instead of an implicit "same tenant") and switches the
// execution tenant to the knowledge base owner, which is what makes shared
// knowledge bases work. Their documents are stored under the owner tenant,
// so listing, reading and writing them through the caller's tenant would
// either find nothing or create rows under the wrong tenant.
//
// TenantInfo is swapped to the owner as well so model and storage settings
// resolve against the workspace that holds the data, mirroring the service
// layer's withKBWriteTenantInfo.
func (s *Server) scopedKBContext(
	ctx context.Context, kb *types.KnowledgeBase, required types.OrgMemberRole,
) (context.Context, error) {
	_, scoped, err := s.authorizeKB(ctx, kb, required)
	if err != nil {
		if errors.Is(err, access.ErrForbidden) || errors.Is(err, access.ErrUnauthorized) {
			if required == types.OrgRoleViewer {
				return ctx, fmt.Errorf("this endpoint is not allowed to read knowledge base %q", kb.ID)
			}
			return ctx, fmt.Errorf("this endpoint is not allowed to write to knowledge base %q", kb.ID)
		}
		return ctx, err
	}
	return scoped, nil
}

// authorizeKB resolves the caller's grant on kb and returns it together with
// the owner-scoped context described on scopedKBContext.
func (s *Server) authorizeKB(
	ctx context.Context, kb *types.KnowledgeBase, required types.OrgMemberRole,
) (*access.KBAccess, context.Context, error) {
	grant, err := s.resolveKB(ctx, kb, required)
	if err != nil {
		return nil, ctx, err
	}
	scoped := grant.Context(ctx)
	caller := types.CallerFromContext(ctx)
	if kb.TenantID != caller.TenantID && s.tenantService != nil {
		owner, err := s.tenantService.GetTenantByID(ctx, kb.TenantID)
		if err != nil || owner == nil {
			return nil, ctx, fmt.Errorf("the workspace owning knowledge base %q is unavailable", kb.ID)
		}
		scoped = context.WithValue(scoped, types.TenantInfoContextKey, owner)
	}
	return grant, scoped, nil
}

// selectKnowledgeBases narrows the allowed set to the ones a caller named,
// accepting either IDs or exact (case-insensitive) names. With no selector
// every allowed knowledge base is returned.
func (s *Server) selectKnowledgeBases(
	ctx context.Context, ep *types.MCPEndpoint, requested []string,
) ([]*types.KnowledgeBase, error) {
	allowed, err := s.allowedKnowledgeBases(ctx, ep)
	if err != nil {
		return nil, err
	}
	cleaned := make([]string, 0, len(requested))
	for _, r := range requested {
		if r = strings.TrimSpace(r); r != "" {
			cleaned = append(cleaned, r)
		}
	}
	if types.IsMemberAPIKeyContext(ctx) {
		if len(cleaned) == 0 {
			return allowed, nil
		}
		out := make([]*types.KnowledgeBase, 0, len(cleaned))
		seen := map[string]struct{}{}
		for _, sel := range cleaned {
			kb := matchKnowledgeBase(allowed, sel)
			if kb == nil {
				return nil, fmt.Errorf("access denied: space %q is outside this API key's exposed Space scope; "+
					"call list_spaces to see available Spaces", sel)
			}
			if _, dup := seen[kb.ID]; dup {
				continue
			}
			seen[kb.ID] = struct{}{}
			out = append(out, kb)
		}
		return out, nil
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("no knowledge base is available on this endpoint")
	}
	if len(cleaned) == 0 {
		return allowed, nil
	}
	out := make([]*types.KnowledgeBase, 0, len(cleaned))
	seen := map[string]struct{}{}
	for _, sel := range cleaned {
		kb := matchKnowledgeBase(allowed, sel)
		if kb == nil {
			return nil, fmt.Errorf("knowledge base %q was not found or is outside this endpoint's scope; "+
				"call list_knowledge_bases to see what is available", sel)
		}
		if _, dup := seen[kb.ID]; dup {
			continue
		}
		seen[kb.ID] = struct{}{}
		out = append(out, kb)
	}
	return out, nil
}

func matchKnowledgeBase(kbs []*types.KnowledgeBase, selector string) *types.KnowledgeBase {
	for _, kb := range kbs {
		if kb.ID == selector {
			return kb
		}
	}
	for _, kb := range kbs {
		if strings.EqualFold(strings.TrimSpace(kb.Name), selector) {
			return kb
		}
	}
	return nil
}

// withResolvedMemberSpaceTenants merges the owning TenantIDs of Spaces already
// authorized via memberAPIKeyService.ResolveExternalExposedSpaces into the
// MemberAPIKeyScope on ctx. Production requests already populate ActiveTenantIDs
// in middleware, and this keeps direct unit tests and downstream ResolveKB /
// HybridSearch checks aligned with ResolveExternalExposedSpaces.
func withResolvedMemberSpaceTenants(ctx context.Context, kbs []*types.KnowledgeBase) context.Context {
	if !types.IsMemberAPIKeyContext(ctx) || len(kbs) == 0 {
		return ctx
	}
	tenantIDs := make([]uint64, 0, len(kbs))
	for _, kb := range kbs {
		if kb != nil && kb.TenantID != 0 {
			tenantIDs = append(tenantIDs, kb.TenantID)
		}
	}
	return types.WithMemberAPIKeyActiveTenants(ctx, tenantIDs...)
}

// searchTargetsFor builds whole-knowledge-base search targets. TenantID is
// carried per target because shared knowledge bases index under their owner.
func searchTargetsFor(kbs []*types.KnowledgeBase) types.SearchTargets {
	targets := make(types.SearchTargets, 0, len(kbs))
	for _, kb := range kbs {
		targets = append(targets, &types.SearchTarget{
			Type:            types.SearchTargetTypeKnowledgeBase,
			KnowledgeBaseID: kb.ID,
			TenantID:        kb.TenantID,
		})
	}
	return targets
}

// maxSearchKnowledgeDocuments bounds validation lookups and backend filter size.
const maxSearchKnowledgeDocuments = 100

// documentSearchTargets narrows an already authorized KB selection to explicit
// documents. Never leave whole-KB targets for bases with no selected documents.
func (s *Server) documentSearchTargets(
	ctx context.Context, kbs []*types.KnowledgeBase, knowledgeIDs []string,
) (types.SearchTargets, error) {
	if len(knowledgeIDs) == 0 {
		return nil, fmt.Errorf("knowledge_ids must contain at least one document id; " +
			"omit it to search whole knowledge bases")
	}
	if len(knowledgeIDs) > maxSearchKnowledgeDocuments {
		return nil, fmt.Errorf("knowledge_ids must contain at most %d document ids", maxSearchKnowledgeDocuments)
	}
	targets := make(types.SearchTargets, 0)
	byKB := make(map[string]*types.SearchTarget)
	seen := make(map[string]bool, len(knowledgeIDs))
	for _, id := range knowledgeIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil, fmt.Errorf("knowledge_ids must not contain blank document ids")
		}
		if seen[id] {
			continue
		}
		k, kb, err := s.knowledgeInKnowledgeBases(ctx, kbs, id)
		if err != nil {
			return nil, err
		}
		target := byKB[kb.ID]
		if target == nil {
			target = &types.SearchTarget{
				Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: kb.ID, TenantID: kb.TenantID,
				DisableRecallThresholds: true,
			}
			byKB[kb.ID] = target
			targets = append(targets, target)
		}
		target.KnowledgeIDs = append(target.KnowledgeIDs, k.ID)
		seen[id] = true
	}
	return targets, nil
}

func knowledgeBaseIDs(kbs []*types.KnowledgeBase) []string {
	ids := make([]string, 0, len(kbs))
	for _, kb := range kbs {
		ids = append(ids, kb.ID)
	}
	return ids
}

// retrievableKnowledgeBases keeps knowledge bases that have a vector or
// keyword index, i.e. the ones the search tools can actually query.
func retrievableKnowledgeBases(kbs []*types.KnowledgeBase) []*types.KnowledgeBase {
	out := make([]*types.KnowledgeBase, 0, len(kbs))
	for _, kb := range kbs {
		if kb.IsVectorEnabled() || kb.IsKeywordEnabled() {
			out = append(out, kb)
		}
	}
	return out
}

// wikiKnowledgeBases keeps knowledge bases with a generated wiki.
func wikiKnowledgeBases(kbs []*types.KnowledgeBase) []*types.KnowledgeBase {
	out := make([]*types.KnowledgeBase, 0, len(kbs))
	for _, kb := range kbs {
		if kb.IsWikiEnabled() {
			out = append(out, kb)
		}
	}
	return out
}

func wikiScopesFor(kbs []*types.KnowledgeBase) []tools.WikiScope {
	return tools.NewWikiScopesFromKBIDs(knowledgeBaseIDs(kbs))
}

// knowledgeInScope loads a document and confirms it belongs to a knowledge
// base the endpoint may touch. The lookup is tenant-agnostic because a shared
// knowledge base's documents live under the owner tenant; the document must
// then match an allowed knowledge base and that knowledge base's tenant.
func (s *Server) knowledgeInScope(
	ctx context.Context, ep *types.MCPEndpoint, knowledgeID string,
) (*types.Knowledge, *types.KnowledgeBase, error) {
	allowed, err := s.allowedKnowledgeBases(ctx, ep)
	if err != nil {
		return nil, nil, err
	}
	return s.knowledgeInKnowledgeBases(ctx, allowed, knowledgeID)
}

// knowledgeInKnowledgeBases applies the same document/owner checks to either
// the full endpoint scope or a narrower, already authorized KB selection.
func (s *Server) knowledgeInKnowledgeBases(
	ctx context.Context, kbs []*types.KnowledgeBase, knowledgeID string,
) (*types.Knowledge, *types.KnowledgeBase, error) {
	knowledgeID = strings.TrimSpace(knowledgeID)
	if knowledgeID == "" {
		return nil, nil, fmt.Errorf("knowledge_id is required")
	}
	k, err := s.knowledgeService.GetKnowledgeByIDOnly(ctx, knowledgeID)
	if err != nil || k == nil {
		return nil, nil, fmt.Errorf("document %q was not found", knowledgeID)
	}
	var kb *types.KnowledgeBase
	for _, candidate := range kbs {
		if candidate.ID == k.KnowledgeBaseID {
			kb = candidate
			break
		}
	}
	if kb == nil || kb.TenantID != k.TenantID {
		return nil, nil, fmt.Errorf("document %q is outside this endpoint's scope or the selected knowledge bases",
			knowledgeID)
	}
	return k, kb, nil
}
