package access

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubSpaceRoles map[string]map[string]types.SpaceRole

func (s stubSpaceRoles) GetMemberRole(_ context.Context, spaceID, userID string) (types.SpaceRole, bool, error) {
	if users, ok := s[spaceID]; ok {
		if role, ok := users[userID]; ok {
			return role, true, nil
		}
	}
	return "", false, nil
}

func TestAuthorizeSpaceKBAccess_EnforcesThreeTierSpaceBoundaries(t *testing.T) {
	publicSpace := &types.KnowledgeBase{ID: "space-public", TenantID: 1, SpaceType: types.SpaceTypePublicPlaza, CreatorID: "admin"}
	engSpace := &types.KnowledgeBase{ID: "space-eng", TenantID: 1, SpaceType: types.SpaceTypeDepartmentProject, CreatorID: "admin"}
	financeSpace := &types.KnowledgeBase{ID: "space-finance", TenantID: 1, SpaceType: types.SpaceTypeDepartmentProject, CreatorID: "bob"}
	aliceVault := &types.KnowledgeBase{ID: "vault-alice", TenantID: 1, SpaceType: types.SpaceTypePersonalVault, CreatorID: "alice"}
	bobVault := &types.KnowledgeBase{ID: "vault-bob", TenantID: 1, SpaceType: types.SpaceTypePersonalVault, CreatorID: "bob"}

	roles := stubSpaceRoles{
		"space-eng":     {"alice": types.SpaceRoleViewer},
		"space-finance": {"bob": types.SpaceRoleSpaceAdmin},
	}

	aliceCtx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 1, UserID: "alice", Role: types.TenantRoleContributor,
	})

	t.Run("allows member readable spaces across all three tiers", func(t *testing.T) {
		err := AuthorizeSpaceKBAccess(aliceCtx, nil, roles, []*types.KnowledgeBase{
			publicSpace, engSpace, aliceVault,
		})
		require.NoError(t, err)
	})

	t.Run("denies another member personal vault even when mixed with readable space", func(t *testing.T) {
		err := AuthorizeSpaceKBAccess(aliceCtx, nil, roles, []*types.KnowledgeBase{
			publicSpace, bobVault,
		})
		require.Error(t, err)
	})

	t.Run("denies unjoined department space", func(t *testing.T) {
		err := AuthorizeSpaceKBAccess(aliceCtx, nil, roles, []*types.KnowledgeBase{
			publicSpace, financeSpace,
		})
		require.Error(t, err)
	})

	t.Run("denies personal vault for API keys", func(t *testing.T) {
		apiCtx := types.WithTenantAPIKeyScope(aliceCtx, types.TenantAPIKeyScope{
			KeyID: 1, FullAccess: true,
		})
		err := AuthorizeSpaceKBAccess(apiCtx, nil, roles, []*types.KnowledgeBase{aliceVault})
		require.Error(t, err)
	})

	t.Run("legacy AuthorizeKBAccess without spaceRoles still blocks foreign personal vault", func(t *testing.T) {
		err := AuthorizeKBAccess(aliceCtx, nil, []*types.KnowledgeBase{bobVault})
		assert.Error(t, err)
	})
}
