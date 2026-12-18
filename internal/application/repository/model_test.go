package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelRepository_SharedModelsVisibleAcrossTenantsAndHiddenAfterDelete(t *testing.T) {
	ctx := context.Background()
	db := mivosqlite.OpenInMemoryDB(t)
	repo := NewModelRepository(db)

	sharedAdminModel := &types.Model{
		ID:       "admin-deepseek",
		TenantID: 10000,
		Name:     "deepseek-chat",
		Type:     types.ModelTypeKnowledgeQA,
		Source:   types.ModelSourceRemote,
		IsShared: true,
		Status:   types.ModelStatusActive,
	}
	userPrivateModel := &types.Model{
		ID:       "user-private",
		TenantID: 10001,
		Name:     "private-llm",
		Type:     types.ModelTypeKnowledgeQA,
		Source:   types.ModelSourceRemote,
		IsShared: false,
		Status:   types.ModelStatusActive,
	}
	require.NoError(t, repo.Create(ctx, sharedAdminModel))
	require.NoError(t, repo.Create(ctx, userPrivateModel))

	// User in another tenant (10002) sees admin's shared model, not 10001's private model.
	listForOther, err := repo.List(ctx, 10002, "", "")
	require.NoError(t, err)
	require.Len(t, listForOther, 1)
	assert.Equal(t, sharedAdminModel.ID, listForOther[0].ID)

	gotShared, err := repo.GetByID(ctx, 10002, sharedAdminModel.ID)
	require.NoError(t, err)
	require.NotNil(t, gotShared)

	gotPrivate, err := repo.GetByID(ctx, 10002, userPrivateModel.ID)
	require.NoError(t, err)
	assert.Nil(t, gotPrivate)

	// After admin deletes shared model, other users can no longer list or resolve it.
	require.NoError(t, repo.Delete(ctx, sharedAdminModel.TenantID, sharedAdminModel.ID))

	listAfterDelete, err := repo.List(ctx, 10002, "", "")
	require.NoError(t, err)
	assert.Empty(t, listAfterDelete)

	gotAfterDelete, err := repo.GetByID(ctx, 10002, sharedAdminModel.ID)
	require.NoError(t, err)
	assert.Nil(t, gotAfterDelete)
}
