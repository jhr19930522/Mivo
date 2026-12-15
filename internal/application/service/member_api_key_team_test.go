package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type stubMemberKeyKBRepo struct {
	interfaces.KnowledgeBaseRepository
	byTenant map[uint64][]*types.KnowledgeBase
}

func (s *stubMemberKeyKBRepo) ListKnowledgeBasesByTenantID(_ context.Context, tenantID uint64) ([]*types.KnowledgeBase, error) {
	return s.byTenant[tenantID], nil
}

type stubMemberKeyKBShareService struct {
	interfaces.KBShareService
	sharedByTenant map[uint64][]*types.SharedKnowledgeBaseInfo
	checkShared    map[string]bool // key: "kbID:tenantID"
}

func (s *stubMemberKeyKBShareService) ListSharedKnowledgeBases(
	_ context.Context, tenantID uint64, _ types.TenantRole,
) ([]*types.SharedKnowledgeBaseInfo, error) {
	return s.sharedByTenant[tenantID], nil
}

func (s *stubMemberKeyKBShareService) CheckTenantKBPermission(
	_ context.Context, kbID string, callerTenantID uint64, _ types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	key := kbID + ":" + string(rune('0'+callerTenantID))
	if s.checkShared[key] {
		return types.OrgRoleViewer, true, nil
	}
	return "", false, nil
}

func TestMemberAPIKeyService_ResolveExternalExposedSpaces_IncludesTeamSharedWithoutWorkspaceSwitch(t *testing.T) {
	ownUnsharedPrivate := &types.KnowledgeBase{
		ID:                 "kb-own-private",
		TenantID:           1,
		CreatorID:          "alice",
		SpaceType:          types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: false,
	}
	ownTeamShared := &types.KnowledgeBase{
		ID:                 "kb-own-team-shared",
		TenantID:           1,
		CreatorID:          "alice",
		SpaceType:          types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: false,
	}
	ownPersonalVault := &types.KnowledgeBase{
		ID:                 "kb-own-vault",
		TenantID:           1,
		CreatorID:          "alice",
		SpaceType:          types.SpaceTypePersonalVault,
		ExternalAPIEnabled: false,
	}
	peerTeamShared := &types.KnowledgeBase{
		ID:                 "kb-peer-team-shared",
		TenantID:           2,
		CreatorID:          "bob",
		SpaceType:          types.SpaceTypeDepartmentProject,
		ExternalAPIEnabled: false,
	}
	peerPersonalVault := &types.KnowledgeBase{
		ID:                 "kb-peer-vault",
		TenantID:           2,
		CreatorID:          "bob",
		SpaceType:          types.SpaceTypePersonalVault,
		ExternalAPIEnabled: true,
	}

	svc := NewMemberAPIKeyService(
		nil,
		&stubMemberKeyKBRepo{
			byTenant: map[uint64][]*types.KnowledgeBase{
				1: {ownUnsharedPrivate, ownTeamShared, ownPersonalVault},
			},
		},
		nil,
		nil,
		nil,
	)
	svc.(*memberAPIKeyService).SetKBShareService(&stubMemberKeyKBShareService{
		checkShared: map[string]bool{
			"kb-own-team-shared:1": true,
		},
		sharedByTenant: map[uint64][]*types.SharedKnowledgeBaseInfo{
			1: {
				{SourceTenantID: 2, KnowledgeBase: peerTeamShared, Permission: types.OrgRoleEditor},
				{SourceTenantID: 2, KnowledgeBase: peerPersonalVault, Permission: types.OrgRoleViewer},
			},
		},
	})

	spaces, err := svc.ResolveExternalExposedSpaces(context.Background(), 1, "alice")
	require.NoError(t, err)

	gotIDs := make([]string, 0, len(spaces))
	for _, sp := range spaces {
		gotIDs = append(gotIDs, sp.ID)
	}
	require.ElementsMatch(t, []string{"kb-own-team-shared", "kb-peer-team-shared"}, gotIDs)
}
