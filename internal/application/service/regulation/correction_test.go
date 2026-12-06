package regulation

import (
	"context"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/testutil/mivosqlite"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCitationCorrection_RBACAndAutoTrainingSample(t *testing.T) {
	db := mivosqlite.OpenInMemoryDB(t)
	trainingRepo := repository.NewTrainingRepository(db)
	regRepo := repository.NewRegulationRepository(db)
	kgRepo := repository.NewKnowledgeRepository(db)
	chunkRepo := repository.NewChunkRepository(db)
	kbRepo := repository.NewKnowledgeBaseRepository(db)

	spaceWrong := &types.KnowledgeBase{
		ID:               "space-wrong",
		TenantID:         1,
		Name:             "合规制度库",
		SpaceType:        types.SpaceTypeDepartmentProject,
		CreatorID:        "space-admin-1",
		RegulationConfig: &types.RegulationConfig{Enabled: true},
	}
	spaceCorrect := &types.KnowledgeBase{
		ID:               "space-correct",
		TenantID:         1,
		Name:             "信贷制度库",
		SpaceType:        types.SpaceTypeDepartmentProject,
		CreatorID:        "space-admin-2",
		RegulationConfig: &types.RegulationConfig{Enabled: true},
	}
	spaceSecret := &types.KnowledgeBase{
		ID:               "space-secret",
		TenantID:         1,
		Name:             "机密风控库",
		SpaceType:        types.SpaceTypeDepartmentProject,
		CreatorID:        "other-admin",
		RegulationConfig: &types.RegulationConfig{Enabled: true},
	}
	for _, kb := range []*types.KnowledgeBase{spaceWrong, spaceCorrect, spaceSecret} {
		require.NoError(t, db.Create(kb).Error)
	}

	docWrong := &types.Knowledge{
		ID:              "doc-wrong",
		TenantID:        1,
		KnowledgeBaseID: spaceWrong.ID,
		CreatorID:       "contrib-1", // Even though contrib-1 created it, citation correction requires Editor+!
		Title:           "信贷资产转让管理办法",
		ParseStatus:     types.ParseStatusCompleted,
	}
	docCorrect := &types.Knowledge{
		ID:              "doc-correct",
		TenantID:        1,
		KnowledgeBaseID: spaceCorrect.ID,
		CreatorID:       "space-admin-2",
		Title:           "风险参与业务指引",
		ParseStatus:     types.ParseStatusCompleted,
	}
	docSecret := &types.Knowledge{
		ID:              "doc-secret",
		TenantID:        1,
		KnowledgeBaseID: spaceSecret.ID,
		CreatorID:       "other-admin",
		Title:           "内部秘密风控办法",
		ParseStatus:     types.ParseStatusCompleted,
	}
	for _, d := range []*types.Knowledge{docWrong, docCorrect, docSecret} {
		require.NoError(t, db.Create(d).Error)
	}

	require.NoError(t, chunkRepo.CreateChunks(context.Background(), []*types.Chunk{
		{
			ID:              "chunk-wrong-a1",
			TenantID:        1,
			KnowledgeBaseID: spaceWrong.ID,
			KnowledgeID:     docWrong.ID,
			ClauseKey:       "a12",
			Content:         "第十二条 信贷资产转让应当遵循真实性、整体性原则。",
			ChunkIndex:      0,
			ChunkType:       types.ChunkTypeText,
			IsEnabled:       true,
		},
		{
			ID:              "chunk-correct-a5",
			TenantID:        1,
			KnowledgeBaseID: spaceCorrect.ID,
			KnowledgeID:     docCorrect.ID,
			ClauseKey:       "a5",
			Content:         "第五条 商业银行开展风险参与业务应计入表外信用风险加权资产。",
			ChunkIndex:      0,
			ChunkType:       types.ChunkTypeText,
			IsEnabled:       true,
		},
		{
			ID:              "chunk-secret-a1",
			TenantID:        1,
			KnowledgeBaseID: spaceSecret.ID,
			KnowledgeID:     docSecret.ID,
			ClauseKey:       "a1",
			Content:         "第一条 机密条款内容，无权读取者不可探测。",
			ChunkIndex:      0,
			ChunkType:       types.ChunkTypeText,
			IsEnabled:       true,
		},
	}))

	roles := &stubSpaceRoles{roles: map[string]map[string]types.SpaceRole{
		spaceWrong.ID: {
			"space-admin-1": types.SpaceRoleSpaceAdmin,
			"editor-1":      types.SpaceRoleEditor,
			"contrib-1":     types.SpaceRoleContributor,
			"viewer-1":      types.SpaceRoleViewer,
		},
		spaceCorrect.ID: {
			"space-admin-1": types.SpaceRoleViewer,
			"editor-1":      types.SpaceRoleViewer,
		},
		spaceSecret.ID: {
			"other-admin": types.SpaceRoleSpaceAdmin,
		},
	}}

	svc := NewTrainingServiceWithOptions(
		trainingRepo,
		regRepo,
		kgRepo,
		chunkRepo,
		kbRepo,
		&stubKBService{kbs: map[string]*types.KnowledgeBase{
			spaceWrong.ID:   spaceWrong,
			spaceCorrect.ID: spaceCorrect,
			spaceSecret.ID:  spaceSecret,
		}},
		nil,
		nil,
		roles,
		nil,
		nil,
		nil,
	)

	baseReq := &CreateCitationCorrectionRequest{
		SessionID:        "sess-1",
		MessageID:        "msg-1",
		Query:            "风险参与算不算表外信用风险资产？",
		WrongKnowledgeID: docWrong.ID,
		WrongClauseKey:   "a12",
	}

	// 1. Unauthenticated caller -> 401
	_, err := svc.CreateCitationCorrection(context.Background(), baseReq)
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, http.StatusUnauthorized, appErr.HTTPCode)

	// 2. Member API Key caller (even with Space Admin user ID!) -> 403
	apiKeyCtx := types.WithMemberAPIKeyScope(
		callerCtx(1, "space-admin-1", types.TenantRoleOwner),
		types.MemberAPIKeyScope{KeyID: 1, UserID: "space-admin-1", TenantID: 1},
	)
	_, err = svc.CreateCitationCorrection(apiKeyCtx, baseReq)
	require.Error(t, err)
	appErr, ok = apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, http.StatusForbidden, appErr.HTTPCode)

	// 3. Viewer, Contributor (even doc creator!), and Outsider -> 403 Forbidden
	for _, tc := range []struct {
		userID string
		role   types.TenantRole
	}{
		{"viewer-1", types.TenantRoleViewer},
		{"contrib-1", types.TenantRoleContributor},
		{"outsider-1", types.TenantRoleContributor},
	} {
		_, err = svc.CreateCitationCorrection(callerCtx(1, tc.userID, tc.role), baseReq)
		require.Error(t, err, "user %s must be denied", tc.userID)
		appErr, ok = apperrors.IsAppError(err)
		require.True(t, ok)
		assert.Equal(t, http.StatusForbidden, appErr.HTTPCode, "user %s must receive 403", tc.userID)
	}

	// 4. Cross-Space probing blocked: Editor on wrong Space has NO read access to spaceSecret -> 403
	_, err = svc.CreateCitationCorrection(callerCtx(1, "editor-1", types.TenantRoleContributor), &CreateCitationCorrectionRequest{
		Query:              baseReq.Query,
		WrongKnowledgeID:   docWrong.ID,
		WrongClauseKey:     "a12",
		CorrectKnowledgeID: docSecret.ID,
		CorrectClauseKey:   "a1",
	})
	require.Error(t, err)
	appErr, ok = apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, http.StatusForbidden, appErr.HTTPCode)

	// 5. Validation: half-filled correct_* rejected with 400
	_, err = svc.CreateCitationCorrection(callerCtx(1, "editor-1", types.TenantRoleContributor), &CreateCitationCorrectionRequest{
		Query:              baseReq.Query,
		WrongKnowledgeID:   docWrong.ID,
		WrongClauseKey:     "a12",
		CorrectKnowledgeID: docCorrect.ID,
	})
	require.Error(t, err)
	appErr, ok = apperrors.IsAppError(err)
	require.True(t, ok)
	assert.Equal(t, http.StatusBadRequest, appErr.HTTPCode)

	// 6. Mis-retrieval only (no correct_*) by Space Admin -> persists correction without training sample
	resWrongOnly, err := svc.CreateCitationCorrection(callerCtx(1, "space-admin-1", types.TenantRoleContributor), baseReq)
	require.NoError(t, err)
	require.NotNil(t, resWrongOnly.Correction)
	assert.Equal(t, "space-admin-1", resWrongOnly.Correction.CorrectedBy)
	assert.Empty(t, resWrongOnly.TrainingSampleID)

	// 7. Full correction by Editor (with Viewer access on correct Space) -> persists correction AND auto-creates active training sample
	resFull, err := svc.CreateCitationCorrection(callerCtx(1, "editor-1", types.TenantRoleContributor), &CreateCitationCorrectionRequest{
		SessionID:          "sess-1",
		MessageID:          "msg-2",
		Query:              baseReq.Query,
		WrongKnowledgeID:   docWrong.ID,
		WrongClauseKey:     "a12",
		CorrectKnowledgeID: docCorrect.ID,
		CorrectClauseKey:   "a5",
		IsTrapCandidate:    true,
	})
	require.NoError(t, err)
	require.NotNil(t, resFull.Correction)
	assert.True(t, resFull.Correction.IsTrapCandidate)
	assert.Equal(t, "editor-1", resFull.Correction.CorrectedBy)
	require.NotEmpty(t, resFull.TrainingSampleID)

	sample, err := trainingRepo.GetTrainingSample(context.Background(), resFull.TrainingSampleID)
	require.NoError(t, err)
	assert.Equal(t, types.TrainingSampleOriginCorrection, sample.Origin)
	assert.Equal(t, types.TrainingSampleStateActive, sample.State)
	require.NotNil(t, sample.CorrectionID)
	assert.Equal(t, resFull.Correction.ID, *sample.CorrectionID)
	assert.Equal(t, docCorrect.ID, sample.PositiveKnowledgeID)
	assert.Equal(t, "a5", sample.PositiveClauseKey)
	assert.Contains(t, sample.PositiveText, "表外信用风险加权资产")
	require.Len(t, sample.Negatives, 1)
	assert.Equal(t, docWrong.ID, sample.Negatives[0].KnowledgeID)
	assert.Equal(t, "a12", sample.Negatives[0].ClauseKey)
	assert.Equal(t, "correction", sample.Negatives[0].Origin)
	assert.Contains(t, sample.Negatives[0].Text, "信贷资产转让")
}
