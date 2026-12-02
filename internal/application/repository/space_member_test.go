package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openSpaceMemberTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.SpaceMember{}))
	return db
}

func TestSpaceMemberRepositoryCRUDAndIdempotency(t *testing.T) {
	ctx := context.Background()
	db := openSpaceMemberTestDB(t)
	repo := NewSpaceMemberRepository(db)

	// Insert space_admin and viewer
	require.NoError(t, repo.Upsert(ctx, &types.SpaceMember{
		SpaceID: "space-1",
		UserID:  "alice",
		Role:    types.SpaceRoleSpaceAdmin,
	}))
	require.NoError(t, repo.Upsert(ctx, &types.SpaceMember{
		SpaceID: "space-1",
		UserID:  "bob",
		Role:    types.SpaceRoleViewer,
	}))

	// Verify GetBySpaceAndUser
	alice, err := repo.GetBySpaceAndUser(ctx, "space-1", "alice")
	require.NoError(t, err)
	require.Equal(t, types.SpaceRoleSpaceAdmin, alice.Role)

	// Missing member returns ErrSpaceMemberNotFound
	_, err = repo.GetBySpaceAndUser(ctx, "space-1", "charlie")
	require.True(t, errors.Is(err, ErrSpaceMemberNotFound))

	// EnsureRoleIfAbsent MUST NOT downgrade an existing space_admin to contributor
	existing, err := repo.EnsureRoleIfAbsent(ctx, "space-1", "alice", types.SpaceRoleContributor)
	require.NoError(t, err)
	require.Equal(t, types.SpaceRoleSpaceAdmin, existing.Role)

	// EnsureRoleIfAbsent creates missing member with requested role
	charlie, err := repo.EnsureRoleIfAbsent(ctx, "space-1", "charlie", types.SpaceRoleContributor)
	require.NoError(t, err)
	require.Equal(t, types.SpaceRoleContributor, charlie.Role)

	// Upsert updates role for existing member
	require.NoError(t, repo.Upsert(ctx, &types.SpaceMember{
		SpaceID: "space-1",
		UserID:  "bob",
		Role:    types.SpaceRoleEditor,
	}))
	bob, err := repo.GetBySpaceAndUser(ctx, "space-1", "bob")
	require.NoError(t, err)
	require.Equal(t, types.SpaceRoleEditor, bob.Role)

	// ListBySpace and CountBySpaceAndRole
	members, err := repo.ListBySpace(ctx, "space-1")
	require.NoError(t, err)
	require.Len(t, members, 3)

	adminCount, err := repo.CountBySpaceAndRole(ctx, "space-1", types.SpaceRoleSpaceAdmin)
	require.NoError(t, err)
	require.Equal(t, int64(1), adminCount)

	// Delete removes member; re-Upsert creates fresh active row
	require.NoError(t, repo.Delete(ctx, "space-1", "bob"))
	_, err = repo.GetBySpaceAndUser(ctx, "space-1", "bob")
	require.True(t, errors.Is(err, ErrSpaceMemberNotFound))

	require.NoError(t, repo.Upsert(ctx, &types.SpaceMember{
		SpaceID: "space-1",
		UserID:  "bob",
		Role:    types.SpaceRoleContributor,
	}))
	bobAfter, err := repo.GetBySpaceAndUser(ctx, "space-1", "bob")
	require.NoError(t, err)
	require.Equal(t, types.SpaceRoleContributor, bobAfter.Role)

	// ListByUser returns all Spaces the user belongs to
	require.NoError(t, repo.Upsert(ctx, &types.SpaceMember{
		SpaceID: "space-2",
		UserID:  "bob",
		Role:    types.SpaceRoleViewer,
	}))
	bobSpaces, err := repo.ListByUser(ctx, "bob")
	require.NoError(t, err)
	require.Len(t, bobSpaces, 2)
}
