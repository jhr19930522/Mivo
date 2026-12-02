package access

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

type stubSpaceRoleLookup struct {
	roles map[string]map[string]types.SpaceRole // spaceID -> userID -> role
}

func (s *stubSpaceRoleLookup) GetMemberRole(_ context.Context, spaceID, userID string) (types.SpaceRole, bool, error) {
	if s == nil {
		return "", false, nil
	}
	if byUser, ok := s.roles[spaceID]; ok {
		if role, exists := byUser[userID]; exists {
			return role, true, nil
		}
	}
	return "", false, nil
}

func TestResolveKB_PersonalVaultStrictIsolation(t *testing.T) {
	vault := &types.KnowledgeBase{
		ID:        "space-vault-alice",
		TenantID:  1,
		CreatorID: "alice",
		SpaceType: types.SpaceTypePersonalVault,
	}
	roles := &stubSpaceRoleLookup{
		roles: map[string]map[string]types.SpaceRole{
			vault.ID: {
				"alice": types.SpaceRoleSpaceAdmin,
				// Even if a rogue membership row existed for bob, Personal Vault must still deny bob.
				"bob": types.SpaceRoleSpaceAdmin,
			},
		},
	}

	// Owner Alice gets full space_admin access.
	grant, err := ResolveKB(
		context.Background(),
		KBRequest{
			Caller:     types.Caller{TenantID: 1, UserID: "alice", Role: types.TenantRoleContributor},
			SpaceRoles: roles,
		},
		vault,
		types.OrgRoleAdmin,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("expected owner to access personal vault, got err=%v", err)
	}
	if grant.SpaceRole != types.SpaceRoleSpaceAdmin {
		t.Fatalf("expected SpaceRole=space_admin, got %q", grant.SpaceRole)
	}

	// Same-tenant colleague Bob (even with TenantRoleOwner) MUST be denied read access.
	_, err = ResolveKB(
		context.Background(),
		KBRequest{
			Caller:     types.Caller{TenantID: 1, UserID: "bob", Role: types.TenantRoleOwner},
			SpaceRoles: roles,
		},
		vault,
		types.OrgRoleViewer,
		nil,
		nil,
	)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected same-tenant colleague to get ErrForbidden on personal vault, got %v", err)
	}

	// Even when SpaceRoles is nil, Personal Vault isolation MUST hold.
	_, err = ResolveKB(
		context.Background(),
		KBRequest{
			Caller: types.Caller{TenantID: 1, UserID: "bob", Role: types.TenantRoleOwner},
		},
		vault,
		types.OrgRoleViewer,
		nil,
		nil,
	)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected personal vault to deny colleague even with nil SpaceRoles, got %v", err)
	}
}

func TestResolveKB_PublicPlazaDefaultContributorAndOverrides(t *testing.T) {
	plaza := &types.KnowledgeBase{
		ID:        "space-plaza",
		TenantID:  1,
		SpaceType: types.SpaceTypePublicPlaza,
	}
	roles := &stubSpaceRoleLookup{
		roles: map[string]map[string]types.SpaceRole{
			plaza.ID: {
				"admin-user":  types.SpaceRoleSpaceAdmin,
				"viewer-user": types.SpaceRoleViewer,
			},
		},
	}

	// Any authenticated Member without explicit row gets Contributor role in Public Plaza.
	grant, err := ResolveKB(
		context.Background(),
		KBRequest{
			Caller:     types.Caller{TenantID: 1, UserID: "new-member", Role: types.TenantRoleViewer},
			SpaceRoles: roles,
		},
		plaza,
		types.OrgRoleEditor, // upload / document mutation gate
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("expected default contributor in Public Plaza, got err=%v", err)
	}
	if grant.SpaceRole != types.SpaceRoleContributor {
		t.Fatalf("expected SpaceRole=contributor, got %q", grant.SpaceRole)
	}

	// Default Contributor cannot perform Space Admin actions.
	_, err = ResolveKB(
		context.Background(),
		KBRequest{
			Caller:     types.Caller{TenantID: 1, UserID: "new-member", Role: types.TenantRoleContributor},
			SpaceRoles: roles,
		},
		plaza,
		types.OrgRoleAdmin,
		nil,
		nil,
	)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected default contributor in Public Plaza to be denied OrgRoleAdmin, got %v", err)
	}

	// Explicit Space Admin succeeds on OrgRoleAdmin.
	adminGrant, err := ResolveKB(
		context.Background(),
		KBRequest{
			Caller:     types.Caller{TenantID: 1, UserID: "admin-user", Role: types.TenantRoleContributor},
			SpaceRoles: roles,
		},
		plaza,
		types.OrgRoleAdmin,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("expected explicit space_admin in Public Plaza to succeed, got %v", err)
	}
	if adminGrant.SpaceRole != types.SpaceRoleSpaceAdmin {
		t.Fatalf("expected space_admin, got %q", adminGrant.SpaceRole)
	}

	// Explicit Viewer override can read, but cannot write.
	if _, err := ResolveKB(
		context.Background(),
		KBRequest{
			Caller:     types.Caller{TenantID: 1, UserID: "viewer-user", Role: types.TenantRoleContributor},
			SpaceRoles: roles,
		},
		plaza,
		types.OrgRoleViewer,
		nil,
		nil,
	); err != nil {
		t.Fatalf("expected viewer override to read Public Plaza, got %v", err)
	}
	if _, err := ResolveKB(
		context.Background(),
		KBRequest{
			Caller:     types.Caller{TenantID: 1, UserID: "viewer-user", Role: types.TenantRoleContributor},
			SpaceRoles: roles,
		},
		plaza,
		types.OrgRoleEditor,
		nil,
		nil,
	); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected viewer override to be denied write in Public Plaza, got %v", err)
	}

	// Workspace Owner & System Admin hold SpaceAdmin on an unowned default Public Plaza
	// so it is never orphaned, while regular Members stay Contributor.
	ownerGrant, err := ResolveKB(
		context.Background(),
		KBRequest{
			Caller:     types.Caller{TenantID: 1, UserID: "workspace-owner", Role: types.TenantRoleOwner},
			SpaceRoles: roles,
		},
		plaza,
		types.OrgRoleAdmin,
		nil,
		nil,
	)
	if err != nil || ownerGrant.SpaceRole != types.SpaceRoleSpaceAdmin {
		t.Fatalf("expected workspace owner to hold space_admin on default Public Plaza, got grant=%+v err=%v", ownerGrant, err)
	}

	sysCtx := context.WithValue(context.Background(), types.UserContextKey, &types.User{
		ID:                  "sys-admin",
		CanAccessAllTenants: true,
	})
	sysGrant, err := ResolveKB(
		sysCtx,
		KBRequest{
			Caller:     types.Caller{TenantID: 1, UserID: "sys-admin", Role: types.TenantRoleViewer},
			SpaceRoles: roles,
		},
		plaza,
		types.OrgRoleAdmin,
		nil,
		nil,
	)
	if err != nil || sysGrant.SpaceRole != types.SpaceRoleSpaceAdmin {
		t.Fatalf("expected System Admin to hold space_admin on default Public Plaza, got grant=%+v err=%v", sysGrant, err)
	}
}

func TestResolveKB_DepartmentProjectSpaceEnforcesMembershipAndRoles(t *testing.T) {
	dept := &types.KnowledgeBase{
		ID:        "space-eng",
		TenantID:  1,
		CreatorID: "alice",
		SpaceType: types.SpaceTypeDepartmentProject,
	}
	roles := &stubSpaceRoleLookup{
		roles: map[string]map[string]types.SpaceRole{
			dept.ID: {
				"alice":       types.SpaceRoleSpaceAdmin,
				"editor":      types.SpaceRoleEditor,
				"contributor": types.SpaceRoleContributor,
				"viewer":      types.SpaceRoleViewer,
			},
		},
	}

	// Outsider in SAME tenant gets 403 even for read.
	if _, err := ResolveKB(
		context.Background(),
		KBRequest{
			Caller:     types.Caller{TenantID: 1, UserID: "outsider", Role: types.TenantRoleOwner},
			SpaceRoles: roles,
		},
		dept,
		types.OrgRoleViewer,
		nil,
		nil,
	); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected same-tenant non-member to be denied department space, got %v", err)
	}

	// Viewer can read, cannot write or admin.
	g, err := ResolveKB(context.Background(), KBRequest{
		Caller:     types.Caller{TenantID: 1, UserID: "viewer", Role: types.TenantRoleViewer},
		SpaceRoles: roles,
	}, dept, types.OrgRoleViewer, nil, nil)
	if err != nil || g.SpaceRole != types.SpaceRoleViewer {
		t.Fatalf("expected viewer read grant, got grant=%+v err=%v", g, err)
	}
	if _, err := ResolveKB(context.Background(), KBRequest{
		Caller:     types.Caller{TenantID: 1, UserID: "viewer", Role: types.TenantRoleViewer},
		SpaceRoles: roles,
	}, dept, types.OrgRoleEditor, nil, nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected viewer write denied, got %v", err)
	}

	// Editor can read & write, cannot admin Space.
	g, err = ResolveKB(context.Background(), KBRequest{
		Caller:     types.Caller{TenantID: 1, UserID: "editor", Role: types.TenantRoleContributor},
		SpaceRoles: roles,
	}, dept, types.OrgRoleEditor, nil, nil)
	if err != nil || g.SpaceRole != types.SpaceRoleEditor {
		t.Fatalf("expected editor write grant, got grant=%+v err=%v", g, err)
	}
	if _, err := ResolveKB(context.Background(), KBRequest{
		Caller:     types.Caller{TenantID: 1, UserID: "editor", Role: types.TenantRoleContributor},
		SpaceRoles: roles,
	}, dept, types.OrgRoleAdmin, nil, nil); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected editor Space Admin denied, got %v", err)
	}

	// Space Admin can manage Space.
	g, err = ResolveKB(context.Background(), KBRequest{
		Caller:     types.Caller{TenantID: 1, UserID: "alice", Role: types.TenantRoleContributor},
		SpaceRoles: roles,
	}, dept, types.OrgRoleAdmin, nil, nil)
	if err != nil || g.SpaceRole != types.SpaceRoleSpaceAdmin {
		t.Fatalf("expected space_admin grant, got grant=%+v err=%v", g, err)
	}
}
