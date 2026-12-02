package types

import "testing"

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
