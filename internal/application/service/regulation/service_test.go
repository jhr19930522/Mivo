package regulation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubKBService struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (s *stubKBService) GetKnowledgeBaseByIDOnly(_ context.Context, id string) (*types.KnowledgeBase, error) {
	kb, ok := s.kbs[id]
	if !ok {
		return nil, repository.ErrKnowledgeNotFound
	}
	return kb, nil
}

type stubSpaceRoles struct {
	interfaces.SpaceMemberService
	roles map[string]map[string]types.SpaceRole // spaceID -> userID -> role
}

func (s *stubSpaceRoles) GetMemberRole(_ context.Context, spaceID, userID string) (types.SpaceRole, bool, error) {
	if byUser, ok := s.roles[spaceID]; ok {
		if r, exists := byUser[userID]; exists {
			return r, true, nil
		}
	}
	return "", false, nil
}

func callerCtx(tenantID uint64, userID string, role types.TenantRole) context.Context {
	ctx := types.WithCaller(context.Background(), types.Caller{
		TenantID: tenantID,
		UserID:   userID,
		Role:     role,
	})
	return types.WithExecutionTenant(ctx, tenantID)
}

func TestRegulationService_MetadataPatchRBACAndProvenance(t *testing.T) {
	db := newTestRegulationDB(t)
	regRepo := repository.NewRegulationRepository(db)
	kgRepo := repository.NewKnowledgeRepository(db)
	chunkRepo := repository.NewChunkRepository(db)

	kb := &types.KnowledgeBase{
		ID:               "space-dept",
		TenantID:         1,
		Name:             "合规部空间",
		SpaceType:        types.SpaceTypeDepartmentProject,
		CreatorID:        "admin-1",
		RegulationConfig: &types.RegulationConfig{Enabled: true},
	}
	require.NoError(t, db.Create(kb).Error)

	docOwn := &types.Knowledge{
		ID:              "doc-own",
		TenantID:        1,
		KnowledgeBaseID: kb.ID,
		CreatorID:       "contrib-1",
		Title:           "支付结算办法",
	}
	docOther := &types.Knowledge{
		ID:              "doc-other",
		TenantID:        1,
		KnowledgeBaseID: kb.ID,
		CreatorID:       "editor-1",
		Title:           "资本管理办法",
	}
	require.NoError(t, db.Create(docOwn).Error)
	require.NoError(t, db.Create(docOther).Error)

	svc := NewService(
		regRepo,
		kgRepo,
		chunkRepo,
		&stubKBService{kbs: map[string]*types.KnowledgeBase{kb.ID: kb}},
		nil,
		nil,
		&stubSpaceRoles{roles: map[string]map[string]types.SpaceRole{
			kb.ID: {
				"admin-1":   types.SpaceRoleSpaceAdmin,
				"editor-1":  types.SpaceRoleEditor,
				"contrib-1": types.SpaceRoleContributor,
				"viewer-1":  types.SpaceRoleViewer,
			},
		}},
	)

	// 1. Viewer -> 403 Forbidden
	var patch types.RegulationMetadataUpdate
	require.NoError(t, json.Unmarshal([]byte(`{"doc_number":"银发〔2024〕1号"}`), &patch))
	_, err := svc.UpdateKnowledgeRegulationMetadata(callerCtx(1, "viewer-1", types.TenantRoleViewer), docOwn.ID, &patch)
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, 403, appErr.HTTPCode)

	// 2. Contributor editing SOMEONE ELSE's doc -> 403 Forbidden
	_, err = svc.UpdateKnowledgeRegulationMetadata(callerCtx(1, "contrib-1", types.TenantRoleContributor), docOther.ID, &patch)
	require.Error(t, err)
	appErr, ok = apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, 403, appErr.HTTPCode)

	// 3. Contributor editing OWN doc -> 200 OK + stamps manual
	var fullPatch types.RegulationMetadataUpdate
	require.NoError(t, json.Unmarshal([]byte(`{
		"doc_number": "金发〔2025〕20号",
		"issuing_authority": "国家金融监督管理总局",
		"effective_date": "2025-10-01",
		"effectiveness_status": "partially_amended",
		"business_lines": ["支付结算", "反洗钱"]
	}`), &fullPatch))
	updated, err := svc.UpdateKnowledgeRegulationMetadata(callerCtx(1, "contrib-1", types.TenantRoleContributor), docOwn.ID, &fullPatch)
	require.NoError(t, err)
	assert.Equal(t, "金发〔2025〕20号", updated.DocNumber)
	assert.Equal(t, "国家金融监督管理总局", updated.IssuingAuthority)
	require.NotNil(t, updated.EffectiveDate)
	assert.Equal(t, "2025-10-01", updated.EffectiveDate.Format("2006-01-02"))
	require.NotNil(t, updated.EffectivenessStatus)
	assert.Equal(t, types.EffectivenessPartiallyAmended, *updated.EffectivenessStatus)
	require.NotNil(t, updated.EffectivenessSource)
	assert.Equal(t, types.EffectivenessSourceManual, *updated.EffectivenessSource)
	assert.Equal(t, types.RegulationMetaSourceManual, updated.RegulationMetaSource["doc_number"])
	assert.Equal(t, types.RegulationMetaSourceManual, updated.RegulationMetaSource["effective_date"])
	assert.Equal(t, types.RegulationMetaSourceManual, updated.RegulationMetaSource["business_lines"])

	// 4. Clearing effective_date via JSON null
	var clearDatePatch types.RegulationMetadataUpdate
	require.NoError(t, json.Unmarshal([]byte(`{"effective_date": null}`), &clearDatePatch))
	cleared, err := svc.UpdateKnowledgeRegulationMetadata(callerCtx(1, "editor-1", types.TenantRoleContributor), docOwn.ID, &clearDatePatch)
	require.NoError(t, err)
	assert.Nil(t, cleared.EffectiveDate)

	// 5. Invalid ISO date rejected with 400
	var badDatePatch types.RegulationMetadataUpdate
	require.NoError(t, json.Unmarshal([]byte(`{"effective_date": "2025/10/01"}`), &badDatePatch))
	_, err = svc.UpdateKnowledgeRegulationMetadata(callerCtx(1, "editor-1", types.TenantRoleContributor), docOwn.ID, &badDatePatch)
	require.Error(t, err)
	appErr, ok = apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, 400, appErr.HTTPCode)
}

func TestRegulationService_SupersedeResolveAndClauseDetail(t *testing.T) {
	db := newTestRegulationDB(t)
	regRepo := repository.NewRegulationRepository(db)
	kgRepo := repository.NewKnowledgeRepository(db)
	chunkRepo := repository.NewChunkRepository(db)

	kb := &types.KnowledgeBase{
		ID:               "space-reg",
		TenantID:         1,
		Name:             "监管制度库",
		SpaceType:        types.SpaceTypeDepartmentProject,
		CreatorID:        "admin-1",
		RegulationConfig: &types.RegulationConfig{Enabled: true},
	}
	require.NoError(t, db.Create(kb).Error)

	eff := types.EffectivenessEffective
	oldDoc := &types.Knowledge{ID: "doc-old", TenantID: 1, KnowledgeBaseID: kb.ID, Title: "旧制度", EffectivenessStatus: &eff}
	newDoc := &types.Knowledge{ID: "doc-new", TenantID: 1, KnowledgeBaseID: kb.ID, Title: "新制度", EffectivenessStatus: &eff}
	require.NoError(t, db.Create(oldDoc).Error)
	require.NoError(t, db.Create(newDoc).Error)

	cand := &types.SupersedeCandidate{
		TenantID:        1,
		KnowledgeBaseID: kb.ID,
		NewKnowledgeID:  newDoc.ID,
		OldKnowledgeID:  oldDoc.ID,
		Kind:            types.SupersedeKindNewVersion,
		CreatedAt:       time.Now().UTC(),
	}
	require.NoError(t, regRepo.UpsertSupersedeCandidate(context.Background(), cand))

	require.NoError(t, regRepo.UpsertClauses(context.Background(), newDoc.ID, []*types.RegulationClause{
		{
			TenantID:        1,
			KnowledgeBaseID: kb.ID,
			KnowledgeID:     newDoc.ID,
			ClauseKey:       "a10",
			Label:           "第十条",
			Breadcrumb:      "[《新制度》 > 第二章 > 第十条]",
			Ordinal:         3,
			ContentHash:     "hash-a10",
		},
	}))
	require.NoError(t, chunkRepo.CreateChunks(context.Background(), []*types.Chunk{
		{
			ID:              "chunk-a10-2",
			TenantID:        1,
			KnowledgeBaseID: kb.ID,
			KnowledgeID:     newDoc.ID,
			Content:         "第二段内容",
			ContextHeader:   "[《新制度》 > 第二章 > 第十条]",
			ChunkIndex:      2,
			ChunkType:       types.ChunkTypeText,
			IsEnabled:       true,
			ClauseKey:       "a10",
		},
		{
			ID:              "chunk-a10-1",
			TenantID:        1,
			KnowledgeBaseID: kb.ID,
			KnowledgeID:     newDoc.ID,
			Content:         "第一段内容",
			ContextHeader:   "[《新制度》 > 第二章 > 第十条]",
			ChunkIndex:      1,
			ChunkType:       types.ChunkTypeText,
			IsEnabled:       true,
			ClauseKey:       "a10",
		},
		{
			ID:              "chunk-other",
			TenantID:        1,
			KnowledgeBaseID: kb.ID,
			KnowledgeID:     newDoc.ID,
			Content:         "其他条款",
			ChunkIndex:      3,
			ChunkType:       types.ChunkTypeText,
			IsEnabled:       true,
			ClauseKey:       "a11",
		},
	}))

	svc := NewService(
		regRepo,
		kgRepo,
		chunkRepo,
		&stubKBService{kbs: map[string]*types.KnowledgeBase{kb.ID: kb}},
		nil,
		nil,
		&stubSpaceRoles{roles: map[string]map[string]types.SpaceRole{
			kb.ID: {
				"admin-1":   types.SpaceRoleSpaceAdmin,
				"editor-1":  types.SpaceRoleEditor,
				"contrib-1": types.SpaceRoleContributor,
				"viewer-1":  types.SpaceRoleViewer,
			},
		}},
	)

	// Viewer can list supersede candidates and fetch clause detail
	list, err := svc.ListSupersedeCandidates(callerCtx(1, "viewer-1", types.TenantRoleViewer), kb.ID, types.SupersedeStatePending)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "新制度", list[0].NewTitle)
	assert.Equal(t, "旧制度", list[0].OldTitle)

	detail, err := svc.GetRegulationClause(callerCtx(1, "viewer-1", types.TenantRoleViewer), newDoc.ID, "a10")
	require.NoError(t, err)
	assert.Equal(t, "a10", detail.ClauseKey)
	assert.Equal(t, "第十条", detail.Label)
	assert.Equal(t, "[《新制度》 > 第二章 > 第十条]", detail.Breadcrumb)
	require.Len(t, detail.Chunks, 2)
	assert.Equal(t, "chunk-a10-1", detail.Chunks[0].ID)
	assert.Equal(t, "chunk-a10-2", detail.Chunks[1].ID)

	// Non-member rejected with 403
	_, err = svc.GetRegulationClause(callerCtx(1, "outsider", types.TenantRoleContributor), newDoc.ID, "a10")
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, 403, appErr.HTTPCode)

	// Contributor CANNOT resolve supersede candidate -> 403 Forbidden!
	_, err = svc.ResolveSupersedeCandidate(callerCtx(1, "contrib-1", types.TenantRoleContributor), cand.ID, types.SupersedeActionMarkRepealed, "")
	require.Error(t, err)
	appErr, ok = apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, 403, appErr.HTTPCode)

	// Viewer CANNOT resolve supersede candidate -> 403 Forbidden!
	_, err = svc.ResolveSupersedeCandidate(callerCtx(1, "viewer-1", types.TenantRoleViewer), cand.ID, types.SupersedeActionDismiss, "")
	require.Error(t, err)
	appErr, ok = apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, 403, appErr.HTTPCode)

	// Updating effective_date via PATCH re-orients pending reversed candidate automatically!
	var patchOldDate, patchNewDate types.RegulationMetadataUpdate
	require.NoError(t, json.Unmarshal([]byte(`{"effective_date":"2026-01-01"}`), &patchOldDate))
	require.NoError(t, json.Unmarshal([]byte(`{"effective_date":"2020-01-01"}`), &patchNewDate))
	_, err = svc.UpdateKnowledgeRegulationMetadata(callerCtx(1, "editor-1", types.TenantRoleContributor), oldDoc.ID, &patchOldDate)
	require.NoError(t, err)
	_, err = svc.UpdateKnowledgeRegulationMetadata(callerCtx(1, "editor-1", types.TenantRoleContributor), newDoc.ID, &patchNewDate)
	require.NoError(t, err)
	reoriented, err := svc.ListSupersedeCandidates(callerCtx(1, "viewer-1", types.TenantRoleViewer), kb.ID, types.SupersedeStatePending)
	require.NoError(t, err)
	require.Len(t, reoriented, 1)
	assert.Equal(t, oldDoc.ID, reoriented[0].NewKnowledgeID, "later effective_date (2026) should be moved to new_knowledge_id")
	assert.Equal(t, newDoc.ID, reoriented[0].OldKnowledgeID)
	assert.Equal(t, oldDoc.ID, reoriented[0].RecommendedNewKnowledgeID)

	// Editor CAN resolve supersede candidate with explicit old_knowledge_id swap!
	resolved, err := svc.ResolveSupersedeCandidate(callerCtx(1, "editor-1", types.TenantRoleContributor), cand.ID, types.SupersedeActionMarkRepealed, oldDoc.ID)
	require.NoError(t, err)
	assert.Equal(t, types.SupersedeStateMarkedRepealed, resolved.State)
	assert.Equal(t, oldDoc.ID, resolved.OldKnowledgeID)
	assert.Equal(t, newDoc.ID, resolved.NewKnowledgeID)
}
