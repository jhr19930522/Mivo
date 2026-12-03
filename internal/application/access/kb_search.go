package access

import (
	"context"
	"errors"
	"fmt"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// AuthorizeKBAccess rejects multi-KB searches whose scope includes a KB
// that the original caller is not entitled to read. Exact upstream grants
// support shared KB/agent execution; other foreign KBs need an organization
// permission check for the caller via KBPermissions, applying the 3-D cap
// (share role + caller's tenant-org role + tenant Viewer cap) introduced
// in Plan 3 of #1303.
//
// Even without a SpaceRoleLookup wired, Personal Vaults are strictly restricted
// to their owning Member and never accessible via API keys or other Members.
func AuthorizeKBAccess(
	ctx context.Context,
	shares KBShareLookup,
	kbs []*types.KnowledgeBase,
) error {
	return AuthorizeSpaceKBAccess(ctx, shares, nil, kbs)
}

// AuthorizeSpaceKBAccess enforces Mivo's three-tier Space read boundaries
// (ADR-0002 / ADR-0003) on top of tenant/organization KB search authorization.
//
// Returning NotFound rather than Forbidden avoids leaking the existence
// of unauthorized Space IDs that the caller could not otherwise observe.
func AuthorizeSpaceKBAccess(
	ctx context.Context,
	shares KBShareLookup,
	spaceRoles SpaceRoleLookup,
	kbs []*types.KnowledgeBase,
) error {
	_, err := AuthorizeSpaceKBAccessWithContext(ctx, shares, spaceRoles, kbs)
	return err
}

// AuthorizeSpaceKBAccessWithContext enforces Mivo's three-tier Space read
// boundaries (ADR-0002 / ADR-0003 / ADR-0005) and attaches exact viewer
// kbGrants for every authorized KB onto the returned context so downstream
// cross-workspace chunk/document hydration honors the verified read grant.
func AuthorizeSpaceKBAccessWithContext(
	ctx context.Context,
	shares KBShareLookup,
	spaceRoles SpaceRoleLookup,
	kbs []*types.KnowledgeBase,
) (context.Context, error) {
	if len(kbs) == 0 {
		return ctx, nil
	}

	kbIDs := make([]string, 0, len(kbs))
	for _, kb := range kbs {
		kbIDs = append(kbIDs, kb.ID)
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kbIDs...); err != nil {
		return ctx, err
	}

	caller := types.CallerFromContext(ctx)
	requestTenantID := caller.TenantID
	permissions := NewKBPermissions(ctx, shares)

	isMemberAPIKey := types.IsMemberAPIKeyContext(ctx)
	grantedCtx := ctx

	for _, kb := range kbs {
		if kb == nil {
			continue
		}
		// Member API Keys (ADR-0005) can NEVER query Personal Vaults or Spaces
		// with External API Exposure disabled.
		if isMemberAPIKey && (!kb.ExternalAPIEnabled || kb.SpaceType == types.SpaceTypePersonalVault) {
			logger.WarnWithFields(ctx, logger.Fields{
				"caller_tenant_id":     requestTenantID,
				"caller_user_id":       caller.UserID,
				"kb_id":                kb.ID,
				"space_type":           string(kb.SpaceType),
				"external_api_enabled": kb.ExternalAPIEnabled,
				"reason":               "member api key blocked on unexposed or personal vault space",
			}, "search scope rejected: external api boundary")
			return ctx, apperrors.NewNotFoundError("knowledge base not found")
		}
		// Enforce Mivo three-tier Space boundaries whenever SpaceRoles is wired,
		// the caller uses a Member API Key, the target Space is a Personal Vault,
		// OR the target Space carries an explicit Mivo SpaceType inside the
		// caller's workspace (ensuring Department/Project Spaces fail closed when
		// SpaceRoles is nil instead of silently granting tenant-wide read access).
		if isMemberAPIKey ||
			kb.SpaceType == types.SpaceTypePersonalVault ||
			(kb.TenantID == requestTenantID && (spaceRoles != nil || kb.SpaceType.IsValid())) {
			if !isMemberAPIKey && HasKBGrant(ctx, kb.ID, kb.TenantID, types.OrgRoleViewer) && kb.SpaceType != types.SpaceTypePersonalVault {
				continue
			}
			grant, err := ResolveKB(ctx, KBRequest{
				Caller:     caller,
				SpaceRoles: spaceRoles,
			}, kb, types.OrgRoleViewer, shares, nil)
			if err != nil {
				if errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrUnauthorized) {
					logger.WarnWithFields(ctx, logger.Fields{
						"caller_tenant_id": requestTenantID,
						"caller_user_id":   caller.UserID,
						"kb_tenant_id":     kb.TenantID,
						"kb_id":            kb.ID,
						"space_type":       string(kb.SpaceType),
						"reason":           "member lacks read access to space",
					}, "search scope rejected: unauthorized space")
					return ctx, apperrors.NewNotFoundError("knowledge base not found")
				}
				logger.ErrorWithFields(ctx, err, map[string]interface{}{
					"caller_tenant_id": requestTenantID,
					"kb_id":            kb.ID,
					"reason":           "space permission lookup failed",
				})
				return ctx, apperrors.NewInternalServerError("failed to verify knowledge base access")
			}
			if grant != nil {
				grantedCtx = grant.WithGrant(grantedCtx)
			}
			continue
		}

		hasPermission, permErr := permissions.Check(kb.ID, kb.TenantID, types.OrgRoleViewer)
		if permErr != nil {
			logger.ErrorWithFields(ctx, permErr, map[string]interface{}{
				"caller_tenant_id": requestTenantID,
				"kb_tenant_id":     kb.TenantID,
				"kb_id":            kb.ID,
				"reason":           "shared-KB permission lookup failed",
			})
			return ctx, apperrors.NewInternalServerError("failed to verify knowledge base access")
		}
		if !hasPermission {
			logger.WarnWithFields(ctx, logger.Fields{
				"caller_tenant_id": requestTenantID,
				"kb_tenant_id":     kb.TenantID,
				"kb_id":            kb.ID,
				"reason":           "tenant lacks viewer permission for foreign-tenant KB",
			}, "search scope rejected: unauthorized foreign-tenant KB")
			return ctx, apperrors.NewNotFoundError("knowledge base not found")
		}
	}
	return grantedCtx, nil
}

// ReadableKBListing lists Spaces/KBs readable by the authenticated caller in
// their active workspace.
type ReadableKBListing interface {
	ListKnowledgeBases(ctx context.Context) ([]*types.KnowledgeBase, error)
}

// SharedKBListing lists organization-shared KBs visible to the caller's tenant.
type SharedKBListing interface {
	ListSharedKnowledgeBases(ctx context.Context, tenantID uint64, role types.TenantRole) ([]*types.SharedKnowledgeBaseInfo, error)
}

// ReadableScopeOptions controls optional filtering applied by ResolveReadableSearchScopes.
type ReadableScopeOptions struct {
	// DocumentOnly restricts results to document-type Spaces (excluding FAQ KBs).
	DocumentOnly bool
	// RequestedKBSet, when non-nil, intersects results with the caller-requested IDs.
	RequestedKBSet map[string]bool
}

// ResolveReadableSearchScopes is the single shared readable-Space scope
// resolver used by both fast metadata search and hybrid body search. It merges
// the caller's own readable Spaces with non-Personal-Vault organization-shared
// Spaces, deduplicates them, and enforces Member API Key External API Exposure
// and Tenant API Key KB allow-list boundaries (ADR-0002 / ADR-0005).
func ResolveReadableSearchScopes(
	ctx context.Context,
	kbList ReadableKBListing,
	kbShares SharedKBListing,
	opts ReadableScopeOptions,
) ([]types.KnowledgeSearchScope, error) {
	if kbList == nil {
		return nil, nil
	}
	readableKBs, err := kbList.ListKnowledgeBases(ctx)
	if err != nil {
		return nil, err
	}

	isMemberAPIKey := types.IsMemberAPIKeyContext(ctx)
	seen := make(map[string]struct{}, len(readableKBs))
	scopes := make([]types.KnowledgeSearchScope, 0, len(readableKBs))

	addScope := func(tenantID uint64, kb *types.KnowledgeBase) {
		if kb == nil || kb.ID == "" {
			return
		}
		if opts.DocumentOnly && kb.Type != types.KnowledgeBaseTypeDocument {
			return
		}
		if opts.RequestedKBSet != nil && !opts.RequestedKBSet[kb.ID] {
			return
		}
		if types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb.ID) != nil {
			return
		}
		key := fmt.Sprintf("%d:%s", tenantID, kb.ID)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		scopes = append(scopes, types.KnowledgeSearchScope{
			TenantID: tenantID,
			KBID:     kb.ID,
		})
	}

	for _, kb := range readableKBs {
		if kb == nil {
			continue
		}
		addScope(kb.TenantID, kb)
	}

	if kbShares != nil {
		caller := types.CallerFromContext(ctx)
		if caller.UserID != "" && caller.TenantID != 0 {
			if sharedList, shareErr := kbShares.ListSharedKnowledgeBases(ctx, caller.TenantID, caller.Role); shareErr == nil {
				for _, info := range sharedList {
					if info == nil || info.KnowledgeBase == nil {
						continue
					}
					if info.KnowledgeBase.SpaceType == types.SpaceTypePersonalVault {
						continue
					}
					if isMemberAPIKey && !info.KnowledgeBase.ExternalAPIEnabled {
						continue
					}
					addScope(info.SourceTenantID, info.KnowledgeBase)
				}
			}
		}
	}

	return scopes, nil
}
