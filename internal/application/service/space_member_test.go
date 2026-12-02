package service

import (
	"context"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openSpaceServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.User{}, &types.KnowledgeBase{}, &types.SpaceMember{}))
	return db
}

type testSpaceUserRepo struct {
	interfaces.UserRepository
	users map[string]*types.User
}

func (r *testSpaceUserRepo) GetUserByID(_ context.Context, id string) (*types.User, error) {
	u, ok := r.users[id]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	return u, nil
}

func (r *testSpaceUserRepo) GetUserByEmail(_ context.Context, email string) (*types.User, error) {
	for _, u := range r.users {
		if u.Email == email {
			return u, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *testSpaceUserRepo) GetUsersByIDs(_ context.Context, ids []string) (map[string]*types.User, error) {
	out := make(map[string]*types.User, len(ids))
	for _, id := range ids {
		if u, ok := r.users[id]; ok {
			out[id] = u
		}
	}
	return out, nil
}

func TestSpaceMemberService_EnsureMemberDefaultSpaces(t *testing.T) {
	ctx := context.Background()
	db := openSpaceServiceTestDB(t)
	kbRepo := apprepo.NewKnowledgeBaseRepository(db)
	memberRepo := apprepo.NewSpaceMemberRepository(db)
	userRepo := &testSpaceUserRepo{
		users: map[string]*types.User{
			"alice": {ID: "alice", Username: "Alice", Email: "alice@mivo.test", TenantID: 1, IsActive: true},
			"bob":   {ID: "bob", Username: "Bob", Email: "bob@mivo.test", TenantID: 1, IsActive: true},
		},
	}

	svc := NewSpaceMemberService(memberRepo, kbRepo, userRepo, nil)

	// Provision defaults for Alice and Bob in the same tenant (tenant 1).
	require.NoError(t, svc.EnsureMemberDefaultSpaces(ctx, "alice", 1))
	require.NoError(t, svc.EnsureMemberDefaultSpaces(ctx, "bob", 1))
	// Calling again is completely idempotent (no duplicate Spaces).
	require.NoError(t, svc.EnsureMemberDefaultSpaces(ctx, "alice", 1))

	kbs, err := kbRepo.ListKnowledgeBasesByTenantID(ctx, 1)
	require.NoError(t, err)
	require.Len(t, kbs, 3, "expected 1 shared Public Plaza + 2 isolated Personal Vaults")

	var plaza, aliceVault, bobVault *types.KnowledgeBase
	for _, kb := range kbs {
		switch kb.SpaceType {
		case types.SpaceTypePublicPlaza:
			plaza = kb
		case types.SpaceTypePersonalVault:
			if kb.CreatorID == "alice" {
				aliceVault = kb
			} else if kb.CreatorID == "bob" {
				bobVault = kb
			}
		}
	}
	require.NotNil(t, plaza, "Public Plaza must be provisioned")
	require.NotNil(t, aliceVault, "Alice Personal Vault must be provisioned")
	require.NotNil(t, bobVault, "Bob Personal Vault must be provisioned")
	require.NotEqual(t, aliceVault.ID, bobVault.ID)

	// Both Alice and Bob hold Contributor access in Public Plaza.
	alicePlazaRole, ok, err := svc.GetMemberRole(ctx, plaza.ID, "alice")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, types.SpaceRoleContributor, alicePlazaRole)

	bobPlazaRole, ok, err := svc.GetMemberRole(ctx, plaza.ID, "bob")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, types.SpaceRoleContributor, bobPlazaRole)

	// Alice owns her vault; Bob has NO effective access to Alice's vault.
	role, ok, err := svc.ResolveEffectiveRole(ctx, aliceVault, "alice")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, types.SpaceRoleSpaceAdmin, role)

	_, ok, err = svc.ResolveEffectiveRole(ctx, aliceVault, "bob")
	require.NoError(t, err)
	require.False(t, ok, "Bob must have zero access to Alice's Personal Vault")
}

func TestSpaceMemberService_DepartmentRoleManagementAndGuards(t *testing.T) {
	ctx := context.Background()
	db := openSpaceServiceTestDB(t)
	kbRepo := apprepo.NewKnowledgeBaseRepository(db)
	memberRepo := apprepo.NewSpaceMemberRepository(db)
	userRepo := &testSpaceUserRepo{
		users: map[string]*types.User{
			"alice":   {ID: "alice", Username: "Alice", Email: "alice@mivo.test", TenantID: 1, IsActive: true},
			"bob":     {ID: "bob", Username: "Bob", Email: "bob@mivo.test", TenantID: 1, IsActive: true},
			"charlie": {ID: "charlie", Username: "Charlie", Email: "charlie@mivo.test", TenantID: 1, IsActive: true},
		},
	}
	svc := NewSpaceMemberService(memberRepo, kbRepo, userRepo, nil)

	dept := &types.KnowledgeBase{
		ID:        "space-dept-1",
		Name:      "Engineering",
		Type:      types.KnowledgeBaseTypeDocument,
		SpaceType: types.SpaceTypeDepartmentProject,
		TenantID:  1,
		CreatorID: "alice",
	}
	require.NoError(t, kbRepo.CreateKnowledgeBase(ctx, dept))
	require.NoError(t, svc.EnsureCreatorSpaceAdmin(ctx, dept.ID, "alice"))

	// Assign Bob as editor by email and Charlie as viewer by user_id
	bobResp, err := svc.UpsertSpaceMemberByEmail(ctx, dept.ID, "bob@mivo.test", types.SpaceRoleEditor)
	require.NoError(t, err)
	require.Equal(t, "bob", bobResp.UserID)
	require.Equal(t, types.SpaceRoleEditor, bobResp.Role)

	charlieResp, err := svc.UpsertSpaceMember(ctx, dept.ID, "charlie", types.SpaceRoleViewer)
	require.NoError(t, err)
	require.Equal(t, types.SpaceRoleViewer, charlieResp.Role)

	// Invalid role rejected
	_, err = svc.UpsertSpaceMember(ctx, dept.ID, "charlie", types.SpaceRole("super_owner"))
	require.Error(t, err)

	// Cannot demote or remove the last Space Admin (Alice)
	_, err = svc.UpdateSpaceMemberRole(ctx, dept.ID, "alice", types.SpaceRoleEditor)
	require.Error(t, err)
	err = svc.RemoveSpaceMember(ctx, dept.ID, "alice")
	require.Error(t, err)

	// Promote Bob to Space Admin, then demoting Alice succeeds
	_, err = svc.UpdateSpaceMemberRole(ctx, dept.ID, "bob", types.SpaceRoleSpaceAdmin)
	require.NoError(t, err)
	_, err = svc.UpdateSpaceMemberRole(ctx, dept.ID, "alice", types.SpaceRoleContributor)
	require.NoError(t, err)

	// Remove Charlie succeeds
	require.NoError(t, svc.RemoveSpaceMember(ctx, dept.ID, "charlie"))
	members, err := svc.ListSpaceMembers(ctx, dept.ID)
	require.NoError(t, err)
	require.Len(t, members, 2)

	// Adding any member to a Personal Vault is rejected
	vault := &types.KnowledgeBase{
		ID:        "space-vault-alice",
		Name:      "Personal Vault",
		Type:      types.KnowledgeBaseTypeDocument,
		SpaceType: types.SpaceTypePersonalVault,
		TenantID:  1,
		CreatorID: "alice",
	}
	require.NoError(t, kbRepo.CreateKnowledgeBase(ctx, vault))
	_, err = svc.UpsertSpaceMember(ctx, vault.ID, "bob", types.SpaceRoleViewer)
	require.Error(t, err)
}
