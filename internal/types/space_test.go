package types

import (
	"context"
	"testing"
)

func TestSpaceTypeValidation(t *testing.T) {
	valid := []SpaceType{
		SpaceTypePublicPlaza,
		SpaceTypeDepartmentProject,
		SpaceTypePersonalVault,
	}
	for _, st := range valid {
		if !st.IsValid() {
			t.Errorf("expected SpaceType %q to be valid", st)
		}
	}

	invalid := []SpaceType{"", "global_space", "team_space", "private_library", "PUBLIC_PLAZA"}
	for _, st := range invalid {
		if st.IsValid() {
			t.Errorf("expected SpaceType %q to be invalid", st)
		}
	}
}

func TestSpaceRoleHierarchyAndDocumentMutation(t *testing.T) {
	roles := []SpaceRole{
		SpaceRoleViewer,
		SpaceRoleContributor,
		SpaceRoleEditor,
		SpaceRoleSpaceAdmin,
	}
	for i, r := range roles {
		if !r.IsValid() {
			t.Fatalf("expected SpaceRole %q to be valid", r)
		}
		if i > 0 && r.Level() <= roles[i-1].Level() {
			t.Fatalf("expected %q level (%d) > %q level (%d)", r, r.Level(), roles[i-1], roles[i-1].Level())
		}
	}
	if SpaceRole("owner").IsValid() || SpaceRole("admin").IsValid() || SpaceRole("").IsValid() {
		t.Fatal("unexpected non-space roles treated as valid")
	}

	// Document mutation ownership matrix (ADR-0002):
	// - Space Admin & Editor: any document (own, colleague, legacy empty creator)
	// - Contributor: only documents where docCreatorID == callerUserID (non-empty)
	// - Viewer: never
	cases := []struct {
		name      string
		role      SpaceRole
		docOwner  string
		callerID  string
		canMutate bool
	}{
		{"space_admin owns doc", SpaceRoleSpaceAdmin, "alice", "alice", true},
		{"space_admin colleague doc", SpaceRoleSpaceAdmin, "bob", "alice", true},
		{"space_admin legacy empty creator", SpaceRoleSpaceAdmin, "", "alice", true},
		{"editor owns doc", SpaceRoleEditor, "alice", "alice", true},
		{"editor colleague doc", SpaceRoleEditor, "bob", "alice", true},
		{"editor legacy empty creator", SpaceRoleEditor, "", "alice", true},
		{"contributor owns doc", SpaceRoleContributor, "alice", "alice", true},
		{"contributor colleague doc denied", SpaceRoleContributor, "bob", "alice", false},
		{"contributor legacy empty creator denied", SpaceRoleContributor, "", "alice", false},
		{"contributor empty caller denied", SpaceRoleContributor, "alice", "", false},
		{"viewer owns doc denied", SpaceRoleViewer, "alice", "alice", false},
		{"viewer colleague doc denied", SpaceRoleViewer, "bob", "alice", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.role.CanMutateDocument(tc.docOwner, tc.callerID); got != tc.canMutate {
				t.Fatalf("role=%s docOwner=%q caller=%q: CanMutateDocument=%v want %v",
					tc.role, tc.docOwner, tc.callerID, got, tc.canMutate)
			}
		})
	}
}

func TestResolveSpaceMemberRole(t *testing.T) {
	plaza := &KnowledgeBase{ID: "plaza", TenantID: 1, SpaceType: SpaceTypePublicPlaza}
	dept := &KnowledgeBase{ID: "dept", TenantID: 1, CreatorID: "alice", SpaceType: SpaceTypeDepartmentProject}
	vault := &KnowledgeBase{ID: "vault", TenantID: 1, CreatorID: "alice", SpaceType: SpaceTypePersonalVault}

	// Personal Vault: strictly creator-only, never bypassed by privilegedPublicPlazaAdmin or explicit role.
	if role, ok := ResolveSpaceMemberRole(vault, "alice", "", false, false); !ok || role != SpaceRoleSpaceAdmin {
		t.Fatalf("vault creator: got (%q, %v), want (space_admin, true)", role, ok)
	}
	if role, ok := ResolveSpaceMemberRole(vault, "owner", SpaceRoleSpaceAdmin, true, true); ok || role != "" {
		t.Fatalf("vault non-owner must be denied even with explicit role/privileged flag: got (%q, %v)", role, ok)
	}

	// Public Plaza: explicit override wins; otherwise workspace Owner/System Admin gets space_admin; regular Member gets contributor.
	if role, ok := ResolveSpaceMemberRole(plaza, "member", "", false, false); !ok || role != SpaceRoleContributor {
		t.Fatalf("plaza regular member: got (%q, %v), want (contributor, true)", role, ok)
	}
	if role, ok := ResolveSpaceMemberRole(plaza, "owner", "", false, true); !ok || role != SpaceRoleSpaceAdmin {
		t.Fatalf("plaza workspace owner/sysadmin: got (%q, %v), want (space_admin, true)", role, ok)
	}
	if role, ok := ResolveSpaceMemberRole(plaza, "owner", SpaceRoleViewer, true, true); !ok || role != SpaceRoleViewer {
		t.Fatalf("plaza explicit viewer override must take precedence: got (%q, %v), want (viewer, true)", role, ok)
	}

	// Department/Project Space: never bypassed by privilegedPublicPlazaAdmin.
	if role, ok := ResolveSpaceMemberRole(dept, "outsider-owner", "", false, true); ok || role != "" {
		t.Fatalf("department space non-member must be denied even when privileged: got (%q, %v)", role, ok)
	}
	if role, ok := ResolveSpaceMemberRole(dept, "editor", SpaceRoleEditor, true, false); !ok || role != SpaceRoleEditor {
		t.Fatalf("department space explicit editor: got (%q, %v), want (editor, true)", role, ok)
	}
	if role, ok := ResolveSpaceMemberRole(dept, "alice", "", false, false); !ok || role != SpaceRoleSpaceAdmin {
		t.Fatalf("department space creator fallback: got (%q, %v), want (space_admin, true)", role, ok)
	}
}

func TestIsPublicPlazaWorkspaceAdmin(t *testing.T) {
	if !IsPublicPlazaWorkspaceAdmin(context.Background(), Caller{TenantID: 1, UserID: "u1", Role: TenantRoleOwner}) {
		t.Fatal("workspace owner must qualify as Public Plaza workspace admin")
	}
	if IsPublicPlazaWorkspaceAdmin(context.Background(), Caller{TenantID: 1, UserID: "u2", Role: TenantRoleContributor}) {
		t.Fatal("regular contributor must not qualify as Public Plaza workspace admin")
	}
	sysCtx := context.WithValue(context.Background(), SystemAdminContextKey, true)
	if !IsPublicPlazaWorkspaceAdmin(sysCtx, Caller{TenantID: 1, UserID: "u3", Role: TenantRoleViewer}) {
		t.Fatal("SystemAdmin context flag must qualify as Public Plaza workspace admin")
	}
	allTenantsCtx := context.WithValue(context.Background(), UserContextKey, &User{ID: "u4", CanAccessAllTenants: true})
	if !IsPublicPlazaWorkspaceAdmin(allTenantsCtx, Caller{TenantID: 1, UserID: "u4", Role: TenantRoleViewer}) {
		t.Fatal("CanAccessAllTenants user must qualify as Public Plaza workspace admin")
	}
	memberKeyCtx := WithMemberAPIKeyScope(sysCtx, MemberAPIKeyScope{KeyID: 1, UserID: "u3", TenantID: 1})
	if IsPublicPlazaWorkspaceAdmin(memberKeyCtx, Caller{TenantID: 1, UserID: "u3", Role: TenantRoleOwner}) {
		t.Fatal("Member API Key must never escalate to Public Plaza workspace admin")
	}
}
