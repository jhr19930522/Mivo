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

type stubReadableKBListing struct {
	kbs []*types.KnowledgeBase
}

func (s stubReadableKBListing) ListKnowledgeBases(context.Context) ([]*types.KnowledgeBase, error) {
	return s.kbs, nil
}

type stubSharedKBListing struct {
	shared []*types.SharedKnowledgeBaseInfo
}

func (s stubSharedKBListing) ListSharedKnowledgeBases(context.Context, uint64, types.TenantRole) ([]*types.SharedKnowledgeBaseInfo, error) {
	return s.shared, nil
}

func TestResolveReadableSearchScopes(t *testing.T) {
	ownDoc := &types.KnowledgeBase{ID: "space-pub", TenantID: 1, Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypePublicPlaza, ExternalAPIEnabled: true}
	ownFAQ := &types.KnowledgeBase{ID: "faq-1", TenantID: 1, Type: types.KnowledgeBaseTypeFAQ, SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: true}
	sharedExposed := &types.SharedKnowledgeBaseInfo{
		SourceTenantID: 2,
		KnowledgeBase:  &types.KnowledgeBase{ID: "shared-exp", TenantID: 2, Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: true},
	}
	sharedPrivate := &types.SharedKnowledgeBaseInfo{
		SourceTenantID: 2,
		KnowledgeBase:  &types.KnowledgeBase{ID: "shared-priv", TenantID: 2, Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypeDepartmentProject, ExternalAPIEnabled: false},
	}
	sharedVault := &types.SharedKnowledgeBaseInfo{
		SourceTenantID: 2,
		KnowledgeBase:  &types.KnowledgeBase{ID: "shared-vault", TenantID: 2, Type: types.KnowledgeBaseTypeDocument, SpaceType: types.SpaceTypePersonalVault, ExternalAPIEnabled: true},
	}

	kbList := stubReadableKBListing{kbs: []*types.KnowledgeBase{ownDoc, ownFAQ}}
	kbShares := stubSharedKBListing{shared: []*types.SharedKnowledgeBaseInfo{sharedExposed, sharedPrivate, sharedVault}}

	jwtCtx := types.WithCaller(context.Background(), types.Caller{TenantID: 1, UserID: "alice", Role: types.TenantRoleContributor})

	// DocumentOnly excludes FAQ and always excludes shared Personal Vault.
	docScopes, err := ResolveReadableSearchScopes(jwtCtx, kbList, kbShares, ReadableScopeOptions{DocumentOnly: true})
	require.NoError(t, err)
	assert.Equal(t, []types.KnowledgeSearchScope{
		{TenantID: 1, KBID: "space-pub"},
		{TenantID: 2, KBID: "shared-exp"},
		{TenantID: 2, KBID: "shared-priv"},
	}, docScopes)

	// Member API Key automatically includes Team-shared non-Personal-Vault Spaces
	// (even when ExternalAPIEnabled is false) while still strictly excluding Personal Vaults.
	memberKeyCtx := types.WithMemberAPIKeyScope(jwtCtx, types.MemberAPIKeyScope{KeyID: 1, TenantID: 1, UserID: "alice"})
	keyScopes, err := ResolveReadableSearchScopes(memberKeyCtx, kbList, kbShares, ReadableScopeOptions{})
	require.NoError(t, err)
	assert.Equal(t, []types.KnowledgeSearchScope{
		{TenantID: 1, KBID: "space-pub"},
		{TenantID: 1, KBID: "faq-1"},
		{TenantID: 2, KBID: "shared-exp"},
		{TenantID: 2, KBID: "shared-priv"},
	}, keyScopes)

	// RequestedKBSet narrows to intersection.
	filtered, err := ResolveReadableSearchScopes(jwtCtx, kbList, kbShares, ReadableScopeOptions{
		DocumentOnly:   true,
		RequestedKBSet: map[string]bool{"shared-exp": true, "shared-vault": true},
	})
	require.NoError(t, err)
	assert.Equal(t, []types.KnowledgeSearchScope{{TenantID: 2, KBID: "shared-exp"}}, filtered)
}

type stubTeamShareLookup struct {
	shared map[string]types.OrgMemberRole // key: "kbID:tenantID"
}

func (s stubTeamShareLookup) CheckTenantKBPermission(
	_ context.Context, kbID string, callerTenantID uint64, _ types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	role, ok := s.shared[kbID+":"+string(rune('0'+callerTenantID))]
	return role, ok, nil
}

func TestAuthorizeSpaceKBAccess_MemberAPIKeyAllowsTeamSharedWithoutOptIn(t *testing.T) {
	teamSharedKB := &types.KnowledgeBase{
		ID:                 "kb-team-1",
		TenantID:           2,
		SpaceType:          types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: false,
	}
	unsharedPrivateKB := &types.KnowledgeBase{
		ID:                 "kb-own-private",
		TenantID:           1,
		SpaceType:          types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: false,
	}
	personalVaultKB := &types.KnowledgeBase{
		ID:                 "kb-vault",
		TenantID:           2,
		SpaceType:          types.SpaceTypePersonalVault,
		ExternalAPIEnabled: true,
	}

	shares := stubTeamShareLookup{
		shared: map[string]types.OrgMemberRole{
			"kb-team-1:1": types.OrgRoleViewer,
			"kb-vault:1":  types.OrgRoleViewer,
		},
	}
	roles := stubSpaceRoles{
		"kb-own-private": {"alice": types.SpaceRoleSpaceAdmin},
	}

	callerCtx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 1,
		UserID:   "alice",
		Role:     types.TenantRoleViewer,
	})
	memberKeyCtx := types.WithMemberAPIKeyScope(callerCtx, types.MemberAPIKeyScope{
		KeyID:    7,
		TenantID: 1,
		UserID:   "alice",
	})

	// Team-shared non-Personal-Vault Space is readable via Member API Key even with ExternalAPIEnabled=false.
	require.NoError(t, AuthorizeSpaceKBAccess(memberKeyCtx, shares, roles, []*types.KnowledgeBase{teamSharedKB}))

	// Unshared own Space with ExternalAPIEnabled=false stays denied.
	require.Error(t, AuthorizeSpaceKBAccess(memberKeyCtx, shares, roles, []*types.KnowledgeBase{unsharedPrivateKB}))

	// Personal Vault is ALWAYS denied even if erroneously listed in shares.
	require.Error(t, AuthorizeSpaceKBAccess(memberKeyCtx, shares, roles, []*types.KnowledgeBase{personalVaultKB}))
}
