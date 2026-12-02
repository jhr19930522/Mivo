package access

import (
	"context"
	"errors"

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
	if len(kbs) == 0 {
		return nil
	}

	kbIDs := make([]string, 0, len(kbs))
	for _, kb := range kbs {
		kbIDs = append(kbIDs, kb.ID)
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kbIDs...); err != nil {
		return err
	}

	caller := types.CallerFromContext(ctx)
	requestTenantID := caller.TenantID
	permissions := NewKBPermissions(ctx, shares)

	isMemberAPIKey := types.IsMemberAPIKeyContext(ctx)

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
			return apperrors.NewNotFoundError("knowledge base not found")
		}
		// Enforce Mivo three-tier Space boundaries whenever SpaceRoles is wired,
		// the caller uses a Member API Key, OR the target Space is a Personal Vault.
		if isMemberAPIKey || kb.SpaceType == types.SpaceTypePersonalVault || (spaceRoles != nil && kb.TenantID == requestTenantID) {
			if !isMemberAPIKey && HasKBGrant(ctx, kb.ID, kb.TenantID, types.OrgRoleViewer) && kb.SpaceType != types.SpaceTypePersonalVault {
				continue
			}
			_, err := ResolveKB(ctx, KBRequest{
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
					return apperrors.NewNotFoundError("knowledge base not found")
				}
				logger.ErrorWithFields(ctx, err, map[string]interface{}{
					"caller_tenant_id": requestTenantID,
					"kb_id":            kb.ID,
					"reason":           "space permission lookup failed",
				})
				return apperrors.NewInternalServerError("failed to verify knowledge base access")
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
			return apperrors.NewInternalServerError("failed to verify knowledge base access")
		}
		if !hasPermission {
			logger.WarnWithFields(ctx, logger.Fields{
				"caller_tenant_id": requestTenantID,
				"kb_tenant_id":     kb.TenantID,
				"kb_id":            kb.ID,
				"reason":           "tenant lacks viewer permission for foreign-tenant KB",
			}, "search scope rejected: unauthorized foreign-tenant KB")
			return apperrors.NewNotFoundError("knowledge base not found")
		}
	}
	return nil
}
