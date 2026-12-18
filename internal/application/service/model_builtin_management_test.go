package service

import (
	"context"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func builtinModelContext(systemAdmin bool) context.Context {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	return context.WithValue(ctx, types.SystemAdminContextKey, systemAdmin)
}

func TestUpdateBuiltinModel_RequiresSystemAdmin(t *testing.T) {
	stored := &types.Model{
		ID: "builtin-chat", TenantID: 10000, IsBuiltin: true,
		ManagedBy: types.BuiltinModelManagedBy,
	}
	updated := false
	svc := NewModelService(&stubModelRepoForDelete{
		model: stored,
		update: func(*types.Model) error {
			updated = true
			return nil
		},
	}, nil, nil, nil, nil, nil)

	err := svc.UpdateModel(builtinModelContext(false), &types.Model{ID: stored.ID})
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, apperrors.ErrForbidden, appErr.Code)
	assert.False(t, updated)
}

func TestUpdateBuiltinModel_SystemAdminCreatesRuntimeOverride(t *testing.T) {
	stored := &types.Model{
		ID: "builtin-chat", TenantID: 10000, IsBuiltin: true,
		ManagedBy: types.BuiltinModelManagedBy,
	}
	var saved *types.Model
	svc := NewModelService(&stubModelRepoForDelete{
		model: stored,
		update: func(model *types.Model) error {
			copy := *model
			saved = &copy
			return nil
		},
	}, nil, nil, nil, nil, nil)

	input := &types.Model{ID: stored.ID, Name: "edited"}
	require.NoError(t, svc.UpdateModel(builtinModelContext(true), input))
	require.NotNil(t, saved)
	assert.Equal(t, uint64(10000), saved.TenantID)
	assert.True(t, saved.IsBuiltin)
	assert.Empty(t, saved.ManagedBy, "UI edit must stop later YAML reconciliation")
}

func TestUpdateBuiltinModelCredentials_SystemAdminOnly(t *testing.T) {
	newKey := "sk-new"

	t.Run("tenant admin denied", func(t *testing.T) {
		stored := &types.Model{ID: "builtin-chat", TenantID: 10000, IsBuiltin: true}
		svc := NewModelService(&stubModelRepoForDelete{model: stored}, nil, nil, nil, nil, nil)
		_, err := svc.UpdateModelCredentials(builtinModelContext(false), stored.ID, &newKey, nil)
		require.Error(t, err)
		appErr, ok := apperrors.IsAppError(err)
		require.True(t, ok)
		assert.Equal(t, apperrors.ErrForbidden, appErr.Code)
	})

	t.Run("system admin saves runtime override", func(t *testing.T) {
		stored := &types.Model{
			ID: "builtin-chat", TenantID: 10000, IsBuiltin: true,
			ManagedBy: types.BuiltinModelManagedBy,
		}
		var saved *types.Model
		svc := NewModelService(&stubModelRepoForDelete{
			model: stored,
			update: func(model *types.Model) error {
				copy := *model
				saved = &copy
				return nil
			},
		}, nil, nil, nil, nil, nil)

		updated, err := svc.UpdateModelCredentials(
			builtinModelContext(true), stored.ID, &newKey, nil,
		)
		require.NoError(t, err)
		assert.Equal(t, newKey, updated.Parameters.APIKey)
		require.NotNil(t, saved)
		assert.Empty(t, saved.ManagedBy)
	})
}

func TestCreateModel_SystemAdminMarksShared(t *testing.T) {
	var created []*types.Model
	repo := &stubCopyModelRepo{}
	svc := NewModelService(repo, nil, nil, nil, nil, nil)

	sysModel := &types.Model{ID: "m-sys", Name: "deepseek-chat", TenantID: 10000, Source: types.ModelSourceRemote}
	require.NoError(t, svc.CreateModel(builtinModelContext(true), sysModel))
	require.NotNil(t, repo.created)
	assert.True(t, repo.created.IsShared)
	created = append(created, repo.created)

	userModel := &types.Model{ID: "m-user", Name: "custom-chat", TenantID: 7, Source: types.ModelSourceRemote}
	require.NoError(t, svc.CreateModel(builtinModelContext(false), userModel))
	assert.False(t, repo.created.IsShared)
	assert.Len(t, created, 1)
}

func TestDeleteBuiltinAndSharedModels_SystemAdminAllowedOthersForbidden(t *testing.T) {
	t.Run("non-system-admin cannot delete builtin or shared model", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			model *types.Model
		}{
			{
				name:  "builtin",
				model: &types.Model{ID: "builtin-chat", TenantID: 10000, IsBuiltin: true},
			},
			{
				name:  "shared",
				model: &types.Model{ID: "shared-chat", TenantID: 10000, IsShared: true},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				deleted := false
				svc := NewModelService(
					&stubModelRepoForDelete{
						model:  tc.model,
						delete: func(string) error { deleted = true; return nil },
					},
					&stubKBRepoForModelDelete{},
					&stubAgentRepoForModelDelete{},
					nil, nil, nil,
				)
				err := svc.DeleteModel(builtinModelContext(false), tc.model.ID)
				require.Error(t, err)
				appErr, ok := apperrors.IsAppError(err)
				require.True(t, ok)
				assert.Equal(t, apperrors.ErrForbidden, appErr.Code)
				assert.False(t, deleted)
			})
		}
	})

	t.Run("system admin can delete yaml-managed builtin and shared models", func(t *testing.T) {
		stored := &types.Model{
			ID: "opencode-legacy", TenantID: 10000, IsBuiltin: true,
			ManagedBy: types.BuiltinModelManagedBy,
		}
		var clearedManagedBy string
		var deletedTenant uint64
		var deletedID string
		repo := &stubTenantAwareModelDeleteRepo{
			model: stored,
			onUpdate: func(m *types.Model) error {
				clearedManagedBy = m.ManagedBy
				return nil
			},
			onDelete: func(tenantID uint64, id string) error {
				deletedTenant = tenantID
				deletedID = id
				return nil
			},
		}
		svc := NewModelService(repo, &stubKBRepoForModelDelete{}, &stubAgentRepoForModelDelete{}, nil, nil, nil)

		require.NoError(t, svc.DeleteModel(builtinModelContext(true), stored.ID))
		assert.Empty(t, clearedManagedBy, "ManagedBy must be cleared so startup YAML sync will not resurrect deleted model")
		assert.Equal(t, uint64(10000), deletedTenant, "delete must target model's owning tenant")
		assert.Equal(t, stored.ID, deletedID)
	})
}

func TestCopySharedModel_RequiresSystemAdmin(t *testing.T) {
	source := &types.Model{
		ID:       "shared-src",
		TenantID: 10000,
		Name:     "deepseek-chat",
		Type:     types.ModelTypeKnowledgeQA,
		Source:   types.ModelSourceRemote,
		Status:   types.ModelStatusActive,
		IsShared: true,
		Parameters: types.ModelParameters{
			BaseURL: "https://api.example.com/v1",
			APIKey:  "sk-admin-secret",
		},
	}
	repo := &stubCopyModelRepo{source: source}
	svc := NewModelService(repo, &stubKBRepoForModelDelete{}, &stubAgentRepoForModelDelete{}, nil, nil, nil)

	_, err := svc.CopyModel(builtinModelContext(false), source.ID, "偷复制")
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, apperrors.ErrForbidden, appErr.Code)
	assert.Nil(t, repo.created)

	copied, err := svc.CopyModel(builtinModelContext(true), source.ID, "共享副本")
	require.NoError(t, err)
	assert.True(t, copied.IsShared)
}

type stubTenantAwareModelDeleteRepo struct {
	stubModelRepoForDelete
	model    *types.Model
	onUpdate func(*types.Model) error
	onDelete func(uint64, string) error
}

func (s *stubTenantAwareModelDeleteRepo) GetByID(_ context.Context, _ uint64, id string) (*types.Model, error) {
	if s.model != nil && s.model.ID == id {
		cp := *s.model
		return &cp, nil
	}
	return nil, nil
}

func (s *stubTenantAwareModelDeleteRepo) Update(_ context.Context, m *types.Model) error {
	if s.onUpdate != nil {
		return s.onUpdate(m)
	}
	return nil
}

func (s *stubTenantAwareModelDeleteRepo) Delete(_ context.Context, tenantID uint64, id string) error {
	if s.onDelete != nil {
		return s.onDelete(tenantID, id)
	}
	return nil
}
