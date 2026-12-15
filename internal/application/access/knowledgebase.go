// Package access resolves resource permissions independently of HTTP routing.
// Tenant roles, API-key capabilities, and resource ownership guards remain
// separate checks; a KB grant does not replace them.
package access

import (
	"context"
	"errors"
	"fmt"

	"github.com/Tencent/WeKnora/internal/types"
)

// Resource access errors retain distinct adapter response mappings.
var (
	ErrUnauthorized       = errors.New("kb_access: unauthorized")
	ErrNotFound           = errors.New("kb_access: not found")
	ErrForbidden          = errors.New("kb_access: forbidden")
	ErrInvalidAgentSource = errors.New("kb_access: invalid agent source")
)

// SpaceRoleLookup resolves a Member's explicit Space Role within a Space.
type SpaceRoleLookup interface {
	GetMemberRole(ctx context.Context, spaceID, userID string) (types.SpaceRole, bool, error)
}

// KBRequest keeps the authenticated caller separate from the resource tenant.
// AgentSourceTenantID is parsed only when the explicit-agent fallback is used.
type KBRequest struct {
	Caller              types.Caller
	AgentID             string
	AgentSourceTenantID string
	SpaceRoles          SpaceRoleLookup
}

// KBAccess binds a resolved resource permission to its original caller.
type KBAccess struct {
	KnowledgeBase     *types.KnowledgeBase
	Caller            types.Caller
	EffectiveTenantID uint64
	Permission        types.OrgMemberRole
	// SpaceRole carries the resolved Mivo Space Role (space_admin, editor,
	// contributor, or viewer) when evaluated against a Space.
	SpaceRole types.SpaceRole
	// A read resolution must not mint a write grant even for the KB owner.
	operationPermission types.OrgMemberRole
}

// Context scopes resource operations without changing the authenticated caller.
func (a *KBAccess) Context(ctx context.Context) context.Context {
	if a == nil || a.KnowledgeBase == nil {
		return ctx
	}
	scoped := a.WithGrant(ctx)
	if types.CallerFromContext(scoped) != a.Caller.Normalize() {
		return ctx
	}
	return types.WithExecutionTenant(scoped, a.EffectiveTenantID)
}

// WithGrant carries this authorization without changing execution scope.
func (a *KBAccess) WithGrant(ctx context.Context) context.Context {
	if a == nil || a.KnowledgeBase == nil {
		return ctx
	}
	caller := a.Caller.Normalize()
	if existing, ok := ctx.Value(types.CallerContextKey).(types.Caller); ok && existing != caller {
		return ctx // A grant cannot replace an already authenticated caller.
	}
	grants, _ := ctx.Value(types.KBGrantsContextKey).([]kbGrant)
	permission := a.Permission
	if a.operationPermission.IsValid() && permission.HasPermission(a.operationPermission) {
		permission = a.operationPermission
	}
	grants = append(
		append([]kbGrant(nil), grants...),
		kbGrant{caller: caller, kbID: a.KnowledgeBase.ID, tenantID: a.EffectiveTenantID, permission: permission},
	)
	return context.WithValue(types.WithCaller(ctx, caller), types.KBGrantsContextKey, grants)
}

// KBShareLookup resolves organization sharing with the caller role cap.
type KBShareLookup interface {
	CheckTenantKBPermission(context.Context, string, uint64, types.TenantRole) (types.OrgMemberRole, bool, error)
}

// SharedAgentLookup verifies access to a particular shared agent.
type SharedAgentLookup interface {
	GetSharedAgentForTenant(context.Context, uint64, types.TenantRole, string, ...uint64) (*types.CustomAgent, error)
}

// AgentShareLookup also supports read access through any reachable agent.
type AgentShareLookup interface {
	SharedAgentLookup
	TenantCanAccessKBViaSomeSharedAgent(context.Context, uint64, types.TenantRole, *types.KnowledgeBase) (bool, error)
}

// ResolveKB authorizes a server-loaded KB (or a document's persisted KB/tenant
// reference). Its tenant is authoritative; resolving the owner from a share
// record again would add a lookup and a second source of truth. It never treats
// an effective resource tenant as the caller.
// Share lookup errors do not grant access; an independent agent grant may still
// allow reading. An explicit agent selector never falls back to another agent.
func ResolveKB(ctx context.Context, request KBRequest, kb *types.KnowledgeBase, required types.OrgMemberRole,
	shares KBShareLookup, agents AgentShareLookup,
) (*KBAccess, error) {
	if request.Caller.TenantID == 0 {
		return nil, ErrUnauthorized
	}
	if kb == nil || kb.ID == "" {
		return nil, ErrNotFound
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb.ID); err != nil {
		return nil, err
	}
	request.Caller = request.Caller.Normalize()
	if caller, ok := ctx.Value(types.CallerContextKey).(types.Caller); ok && caller != request.Caller {
		return nil, ErrForbidden
	}
	grant := func(permission types.OrgMemberRole, spaceRole types.SpaceRole) (*KBAccess, error) {
		return &KBAccess{
			KnowledgeBase: kb, Caller: request.Caller,
			EffectiveTenantID: kb.TenantID, Permission: permission, SpaceRole: spaceRole,
			operationPermission: required,
		}, nil
	}

	_, isAPIKey := types.TenantAPIKeyScopeFromContext(ctx)
	memberScope, isMemberAPIKey := types.MemberAPIKeyScopeFromContext(ctx)

	// Member API Keys (ADR-0005) are strictly read-only and restricted to
	// non-Personal-Vault Spaces that are either shared with a Team the Member
	// belongs to or have External API Exposure explicitly enabled.
	if isMemberAPIKey {
		if required != types.OrgRoleViewer {
			return nil, ErrForbidden
		}
		if kb.SpaceType == types.SpaceTypePersonalVault {
			return nil, ErrForbidden
		}
		if !kb.ExternalAPIEnabled && !isMemberAPIKeyTeamShared(ctx, memberScope, kb.ID, shares) {
			return nil, ErrForbidden
		}
	}

	// Personal Vault is strictly owned by a single Member and unreadable by
	// anyone else (even within the same tenant or via API keys/shares).
	if kb.SpaceType == types.SpaceTypePersonalVault {
		if isAPIKey || isMemberAPIKey {
			return nil, ErrForbidden
		}
		if kb.CreatorID != "" && request.Caller.UserID != "" && kb.CreatorID == request.Caller.UserID &&
			kb.TenantID == request.Caller.TenantID {
			return grant(types.OrgRoleAdmin, types.SpaceRoleSpaceAdmin)
		}
		return nil, ErrForbidden
	}

	grantForCaller := func(permission types.OrgMemberRole, spaceRole types.SpaceRole) (*KBAccess, error) {
		if isMemberAPIKey {
			return grant(types.OrgRoleViewer, types.SpaceRoleViewer)
		}
		return grant(permission, spaceRole)
	}

	inCallerWorkspace := kb.TenantID == request.Caller.TenantID ||
		(isMemberAPIKey && memberScope.AllowsTenant(kb.TenantID))
	if inCallerWorkspace {
		if isAPIKey {
			return grant(types.OrgRoleAdmin, types.SpaceRoleSpaceAdmin)
		}

		// Evaluate Mivo Space Role via the single canonical Space-tier resolver
		// whenever the target is a Public Plaza or SpaceRoles is wired for a human Member.
		hasHumanCaller := request.Caller.UserID != "" && !types.IsSyntheticUserID(request.Caller.UserID)
		// Fail closed on Department/Project Spaces whenever SpaceRoles is not
		// wired or the caller lacks a concrete human Member identity; never
		// silently promote a same-tenant non-member to SpaceRoleSpaceAdmin.
		if kb.SpaceType == types.SpaceTypeDepartmentProject && (request.SpaceRoles == nil || !hasHumanCaller) {
			return nil, ErrForbidden
		}
		if kb.SpaceType == types.SpaceTypePublicPlaza || (request.SpaceRoles != nil && hasHumanCaller) {
			var explicitRole types.SpaceRole
			var hasExplicit bool
			if request.SpaceRoles != nil && hasHumanCaller {
				var err error
				explicitRole, hasExplicit, err = request.SpaceRoles.GetMemberRole(ctx, kb.ID, request.Caller.UserID)
				if err != nil {
					return nil, err
				}
			}
			var role types.SpaceRole
			var allowed bool
			if !hasHumanCaller && kb.SpaceType == types.SpaceTypePublicPlaza {
				role, allowed = types.SpaceRoleContributor, true
			} else {
				privilegedPlazaAdmin := types.IsPublicPlazaWorkspaceAdmin(ctx, request.Caller)
				role, allowed = types.ResolveSpaceMemberRole(
					kb, request.Caller.UserID, explicitRole, hasExplicit, privilegedPlazaAdmin,
				)
			}
			if !allowed {
				return nil, ErrForbidden
			}
			perm := role.ToOrgMemberRole()
			if !perm.HasPermission(required) {
				return nil, ErrForbidden
			}
			return grantForCaller(perm, role)
		}

		// Fail closed for Member API Key access to non-Public-Plaza Spaces
		// whenever SpaceRoles is not wired (same-workspace or cross-workspace).
		if isMemberAPIKey {
			return nil, ErrForbidden
		}

		return grantForCaller(types.OrgRoleAdmin, types.SpaceRoleSpaceAdmin)
	}
	if shares != nil {
		permissions := NewKBSharePermissions(ctx, shares, request.Caller.TenantID, request.Caller.Role)
		permission, shared, err := permissions.Permission(kb.ID)
		if err == nil && shared && permission.HasPermission(required) {
			return grantForCaller(permission, spaceRoleFromOrgRole(permission))
		}
	}
	if required != types.OrgRoleViewer || agents == nil {
		return nil, ErrForbidden
	}
	if request.AgentID != "" {
		source, err := types.ParseAgentSourceTenantID(request.AgentSourceTenantID)
		if err != nil {
			return nil, fmt.Errorf("%w: %s", ErrInvalidAgentSource, err)
		}
		agent, err := agents.GetSharedAgentForTenant(
			ctx,
			request.Caller.TenantID,
			request.Caller.Role,
			request.AgentID,
			source,
		)
		if err == nil && types.SharedAgentIncludesKB(agent, kb) {
			return grant(types.OrgRoleViewer, types.SpaceRoleViewer)
		}
	} else {
		allowed,
			err := agents.TenantCanAccessKBViaSomeSharedAgent(ctx,
			request.Caller.TenantID,
			request.Caller.Role,
			kb)
		if err == nil && allowed {
			return grant(types.OrgRoleViewer, types.SpaceRoleViewer)
		}
	}
	return nil, ErrForbidden
}

func isMemberAPIKeyTeamShared(
	ctx context.Context,
	scope types.MemberAPIKeyScope,
	kbID string,
	shares KBShareLookup,
) bool {
	if shares == nil || kbID == "" {
		return false
	}
	for _, tid := range scope.AllTenantIDs() {
		if _, shared, err := shares.CheckTenantKBPermission(ctx, kbID, tid, types.TenantRoleViewer); err == nil && shared {
			return true
		}
	}
	return false
}

func spaceRoleFromOrgRole(role types.OrgMemberRole) types.SpaceRole {
	switch role {
	case types.OrgRoleAdmin:
		return types.SpaceRoleSpaceAdmin
	case types.OrgRoleEditor:
		return types.SpaceRoleEditor
	case types.OrgRoleViewer:
		return types.SpaceRoleViewer
	default:
		return ""
	}
}
