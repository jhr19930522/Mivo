package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupMemberAPIKeyTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.MemberAPIKey{}))
	return db
}

func TestMemberAPIKeyRepository_CRUDHashLookupAndOwnerScopedRevoke(t *testing.T) {
	db := setupMemberAPIKeyTestDB(t)
	repo := NewMemberAPIKeyRepository(db)
	ctx := context.Background()

	exp := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	aliceKey := &types.MemberAPIKey{
		TenantID:  1,
		UserID:    "alice",
		Name:      "Antigravity Agent",
		KeyPrefix: "mvk_abcd1234",
		KeyHash:   "a1b2c3d4e5f60000000000000000000000000000000000000000000000000001",
		ExpiresAt: &exp,
	}
	bobKey := &types.MemberAPIKey{
		TenantID:  1,
		UserID:    "bob",
		Name:      "Codex CLI",
		KeyPrefix: "mvk_wxyz9876",
		KeyHash:   "a1b2c3d4e5f60000000000000000000000000000000000000000000000000002",
	}

	require.NoError(t, repo.Create(ctx, aliceKey))
	require.NotZero(t, aliceKey.ID)
	require.NoError(t, repo.Create(ctx, bobKey))

	// Lookup by SHA-256 hash returns exact row
	found, err := repo.GetByHash(ctx, aliceKey.KeyHash)
	require.NoError(t, err)
	assert.Equal(t, aliceKey.ID, found.ID)
	assert.Equal(t, "alice", found.UserID)
	assert.Equal(t, "mvk_abcd1234", found.KeyPrefix)

	// Unknown hash returns ErrMemberAPIKeyNotFound
	_, err = repo.GetByHash(ctx, "nonexistent-hash")
	assert.ErrorIs(t, err, ErrMemberAPIKeyNotFound)

	// ListByUser isolates Alice's keys from Bob's keys
	aliceKeys, err := repo.ListByUser(ctx, 1, "alice")
	require.NoError(t, err)
	require.Len(t, aliceKeys, 1)
	assert.Equal(t, aliceKey.ID, aliceKeys[0].ID)

	// UpdateLastUsed stamps timestamp on active key
	usedAt := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, repo.UpdateLastUsed(ctx, aliceKey.ID, usedAt))
	reloaded, err := repo.GetByHash(ctx, aliceKey.KeyHash)
	require.NoError(t, err)
	require.NotNil(t, reloaded.LastUsedAt)
	assert.Equal(t, usedAt.Unix(), reloaded.LastUsedAt.UTC().Unix())

	// Bob CANNOT revoke Alice's key
	err = repo.Revoke(ctx, 1, "bob", aliceKey.ID)
	assert.ErrorIs(t, err, ErrMemberAPIKeyNotFound)

	// Alice revokes her own key
	require.NoError(t, repo.Revoke(ctx, 1, "alice", aliceKey.ID))
	revoked, err := repo.GetByHash(ctx, aliceKey.KeyHash)
	require.NoError(t, err)
	assert.NotNil(t, revoked.RevokedAt)

	// Revoking an already-revoked key returns ErrMemberAPIKeyNotFound
	err = repo.Revoke(ctx, 1, "alice", aliceKey.ID)
	assert.ErrorIs(t, err, ErrMemberAPIKeyNotFound)
}
