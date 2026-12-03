package access

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestResolveKB_FailsClosedWhenSpaceRolesNil enforces ADR-0002's fail-closed
// invariant: when SpaceRoles is nil, ResolveKB MUST NEVER fall back to
// SpaceRoleSpaceAdmin for a Department/Project Space or Personal Vault.
func TestResolveKB_FailsClosedWhenSpaceRolesNil(t *testing.T) {
	deptSpace := &types.KnowledgeBase{
		ID:                 "space-dept-1",
		TenantID:           1,
		CreatorID:          "alice",
		SpaceType:          types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: true,
	}
	personalVault := &types.KnowledgeBase{
		ID:                 "space-vault-alice",
		TenantID:           1,
		CreatorID:          "alice",
		SpaceType:          types.SpaceTypePersonalVault,
		ExternalAPIEnabled: false,
	}
	ownerlessVault := &types.KnowledgeBase{
		ID:        "space-vault-orphan",
		TenantID:  1,
		CreatorID: "",
		SpaceType: types.SpaceTypePersonalVault,
	}
	crossTenantDept := &types.KnowledgeBase{
		ID:                 "space-dept-tenant2",
		TenantID:           2,
		CreatorID:          "alice",
		SpaceType:          types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: true,
	}

	sysAdminCtx := func(userID string) context.Context {
		ctx := context.WithValue(context.Background(), types.UserContextKey, &types.User{
			ID:                  userID,
			IsSystemAdmin:       true,
			CanAccessAllTenants: true,
		})
		return context.WithValue(ctx, types.SystemAdminContextKey, true)
	}

	memberAPIKeyCtx := func(userID string, activeTenants ...uint64) context.Context {
		return types.WithMemberAPIKeyScope(context.Background(), types.MemberAPIKeyScope{
			KeyID:           42,
			Name:            "audit-key",
			UserID:          userID,
			TenantID:        1,
			KeyPrefix:       "mvk_audit123",
			ActiveTenantIDs: activeTenants,
		})
	}

	cases := []struct {
		name     string
		ctx      context.Context
		req      KBRequest
		kb       *types.KnowledgeBase
		required types.OrgMemberRole
	}{
		{
			name:     "department_project same-tenant non-member viewer fails closed",
			ctx:      context.Background(),
			req:      KBRequest{Caller: types.Caller{TenantID: 1, UserID: "bob", Role: types.TenantRoleViewer}},
			kb:       deptSpace,
			required: types.OrgRoleViewer,
		},
		{
			name:     "department_project same-tenant workspace owner fails closed",
			ctx:      context.Background(),
			req:      KBRequest{Caller: types.Caller{TenantID: 1, UserID: "bob", Role: types.TenantRoleOwner}},
			kb:       deptSpace,
			required: types.OrgRoleViewer,
		},
		{
			name:     "department_project same-tenant system admin fails closed",
			ctx:      sysAdminCtx("sys-admin"),
			req:      KBRequest{Caller: types.Caller{TenantID: 1, UserID: "sys-admin", Role: types.TenantRoleOwner}},
			kb:       deptSpace,
			required: types.OrgRoleViewer,
		},
		{
			name:     "department_project creator still fails closed when SpaceRoles is nil",
			ctx:      context.Background(),
			req:      KBRequest{Caller: types.Caller{TenantID: 1, UserID: "alice", Role: types.TenantRoleOwner}},
			kb:       deptSpace,
			required: types.OrgRoleViewer,
		},
		{
			name:     "department_project same-tenant Member API Key fails closed when SpaceRoles is nil",
			ctx:      memberAPIKeyCtx("alice", 1),
			req:      KBRequest{Caller: types.Caller{TenantID: 1, UserID: "alice", Role: types.TenantRoleViewer}},
			kb:       deptSpace,
			required: types.OrgRoleViewer,
		},
		{
			name:     "department_project cross-workspace Member API Key fails closed when SpaceRoles is nil",
			ctx:      memberAPIKeyCtx("alice", 1, 2),
			req:      KBRequest{Caller: types.Caller{TenantID: 1, UserID: "alice", Role: types.TenantRoleViewer}},
			kb:       crossTenantDept,
			required: types.OrgRoleViewer,
		},
		{
			name: "department_project empty UserID fails closed even with SpaceRoles wired",
			ctx:  context.Background(),
			req: KBRequest{
				Caller:     types.Caller{TenantID: 1, UserID: "", Role: types.TenantRoleOwner},
				SpaceRoles: stubSpaceRoles{"space-dept-1": {"alice": types.SpaceRoleSpaceAdmin}},
			},
			kb:       deptSpace,
			required: types.OrgRoleViewer,
		},
		{
			name: "department_project synthetic UserID fails closed even with SpaceRoles wired",
			ctx:  context.Background(),
			req: KBRequest{
				Caller:     types.Caller{TenantID: 1, UserID: "system-99", Role: types.TenantRoleOwner},
				SpaceRoles: stubSpaceRoles{"space-dept-1": {"system-99": types.SpaceRoleSpaceAdmin}},
			},
			kb:       deptSpace,
			required: types.OrgRoleViewer,
		},
		{
			name:     "personal_vault same-tenant non-member viewer fails closed when SpaceRoles is nil",
			ctx:      context.Background(),
			req:      KBRequest{Caller: types.Caller{TenantID: 1, UserID: "bob", Role: types.TenantRoleViewer}},
			kb:       personalVault,
			required: types.OrgRoleViewer,
		},
		{
			name:     "personal_vault same-tenant workspace owner fails closed when SpaceRoles is nil",
			ctx:      context.Background(),
			req:      KBRequest{Caller: types.Caller{TenantID: 1, UserID: "bob", Role: types.TenantRoleOwner}},
			kb:       personalVault,
			required: types.OrgRoleViewer,
		},
		{
			name:     "personal_vault same-tenant system admin fails closed when SpaceRoles is nil",
			ctx:      sysAdminCtx("sys-admin"),
			req:      KBRequest{Caller: types.Caller{TenantID: 1, UserID: "sys-admin", Role: types.TenantRoleOwner}},
			kb:       personalVault,
			required: types.OrgRoleViewer,
		},
		{
			name:     "personal_vault without creator_id fails closed when SpaceRoles is nil",
			ctx:      context.Background(),
			req:      KBRequest{Caller: types.Caller{TenantID: 1, UserID: "alice", Role: types.TenantRoleOwner}},
			kb:       ownerlessVault,
			required: types.OrgRoleViewer,
		},
		{
			name:     "personal_vault owner Member API Key fails closed",
			ctx:      memberAPIKeyCtx("alice", 1),
			req:      KBRequest{Caller: types.Caller{TenantID: 1, UserID: "alice", Role: types.TenantRoleViewer}},
			kb:       personalVault,
			required: types.OrgRoleViewer,
		},
		{
			name:     "personal_vault Tenant API Key fails closed",
			ctx:      types.WithTenantAPIKeyScope(context.Background(), types.TenantAPIKeyScope{KeyID: 1, FullAccess: true}),
			req:      KBRequest{Caller: types.Caller{TenantID: 1, UserID: "alice", Role: types.TenantRoleOwner}},
			kb:       personalVault,
			required: types.OrgRoleViewer,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			grant, err := ResolveKB(tc.ctx, tc.req, tc.kb, tc.required, nil, nil)
			require.True(t, errors.Is(err, ErrForbidden), "expected ErrForbidden, got err=%v grant=%+v", err, grant)
			assert.Nil(t, grant, "must never return a grant (especially not SpaceRoleSpaceAdmin) when failing closed")
		})
	}
}

// TestAuthorizeKBAccess_FailsClosedWhenSpaceRolesNil verifies that multi-KB
// search authorization (AuthorizeKBAccess and AuthorizeSpaceKBAccess with nil
// SpaceRoles) rejects same-tenant non-members on Department/Project Spaces and
// Personal Vaults rather than falling through to tenant-wide read permission.
func TestAuthorizeKBAccess_FailsClosedWhenSpaceRolesNil(t *testing.T) {
	publicSpace := &types.KnowledgeBase{
		ID:                 "space-public",
		TenantID:           1,
		SpaceType:          types.SpaceTypePublicPlaza,
		ExternalAPIEnabled: true,
	}
	deptSpace := &types.KnowledgeBase{
		ID:                 "space-eng",
		TenantID:           1,
		CreatorID:          "alice",
		SpaceType:          types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: true,
	}
	aliceVault := &types.KnowledgeBase{
		ID:        "space-vault-alice",
		TenantID:  1,
		CreatorID: "alice",
		SpaceType: types.SpaceTypePersonalVault,
	}

	bobOwnerCtx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 1, UserID: "bob", Role: types.TenantRoleOwner,
	})
	bobViewerCtx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 1, UserID: "bob", Role: types.TenantRoleViewer,
	})
	sysAdminCtx := types.WithCaller(
		context.WithValue(
			context.WithValue(context.Background(), types.UserContextKey, &types.User{
				ID:                  "sys-admin",
				IsSystemAdmin:       true,
				CanAccessAllTenants: true,
			}),
			types.SystemAdminContextKey,
			true,
		),
		types.Caller{TenantID: 1, UserID: "sys-admin", Role: types.TenantRoleOwner},
	)
	memberKeyCtx := types.WithMemberAPIKeyScope(
		types.WithCaller(context.Background(), types.Caller{TenantID: 1, UserID: "bob", Role: types.TenantRoleViewer}),
		types.MemberAPIKeyScope{KeyID: 9, UserID: "bob", TenantID: 1, ActiveTenantIDs: []uint64{1}},
	)

	t.Run("same-tenant non-member viewer denied on department_project", func(t *testing.T) {
		require.Error(t, AuthorizeKBAccess(bobViewerCtx, nil, []*types.KnowledgeBase{deptSpace}))
		require.Error(t, AuthorizeSpaceKBAccess(bobViewerCtx, nil, nil, []*types.KnowledgeBase{deptSpace}))
	})

	t.Run("same-tenant workspace owner denied on department_project", func(t *testing.T) {
		require.Error(t, AuthorizeKBAccess(bobOwnerCtx, nil, []*types.KnowledgeBase{deptSpace}))
	})

	t.Run("same-tenant system admin denied on department_project", func(t *testing.T) {
		require.Error(t, AuthorizeKBAccess(sysAdminCtx, nil, []*types.KnowledgeBase{deptSpace}))
	})

	t.Run("mixed scope containing public_plaza and unverified department_project fails closed", func(t *testing.T) {
		require.Error(t, AuthorizeKBAccess(bobViewerCtx, nil, []*types.KnowledgeBase{publicSpace, deptSpace}))
	})

	t.Run("same-tenant non-member, owner, and system admin denied on personal_vault", func(t *testing.T) {
		require.Error(t, AuthorizeKBAccess(bobViewerCtx, nil, []*types.KnowledgeBase{aliceVault}))
		require.Error(t, AuthorizeKBAccess(bobOwnerCtx, nil, []*types.KnowledgeBase{aliceVault}))
		require.Error(t, AuthorizeKBAccess(sysAdminCtx, nil, []*types.KnowledgeBase{aliceVault}))
	})

	t.Run("Member API Key denied on exposed department_project when SpaceRoles is nil", func(t *testing.T) {
		require.Error(t, AuthorizeKBAccess(memberKeyCtx, nil, []*types.KnowledgeBase{deptSpace}))
	})

	t.Run("public_plaza remains readable without escalating regular member to space_admin", func(t *testing.T) {
		require.NoError(t, AuthorizeKBAccess(bobViewerCtx, nil, []*types.KnowledgeBase{publicSpace}))
		grant, err := ResolveKB(
			bobViewerCtx,
			KBRequest{Caller: types.CallerFromContext(bobViewerCtx)},
			publicSpace,
			types.OrgRoleViewer,
			nil,
			nil,
		)
		require.NoError(t, err)
		assert.Equal(t, types.SpaceRoleContributor, grant.SpaceRole)
	})
}
