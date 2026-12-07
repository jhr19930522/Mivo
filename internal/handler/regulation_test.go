package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubRegulationService struct {
	updateFn  func(ctx context.Context, knowledgeID string, patch *types.RegulationMetadataUpdate) (*types.Knowledge, error)
	listFn    func(ctx context.Context, kbID string, state types.SupersedeState) ([]*types.SupersedeCandidate, error)
	resolveFn func(ctx context.Context, candidateID string, action types.SupersedeAction, oldKnowledgeID string) (*types.SupersedeCandidate, error)
	clauseFn  func(ctx context.Context, knowledgeID, clauseKey string) (*types.RegulationClauseDetail, error)
}

func (s *stubRegulationService) UpdateKnowledgeRegulationMetadata(ctx context.Context, knowledgeID string, patch *types.RegulationMetadataUpdate) (*types.Knowledge, error) {
	return s.updateFn(ctx, knowledgeID, patch)
}

func (s *stubRegulationService) ListSupersedeCandidates(ctx context.Context, kbID string, state types.SupersedeState) ([]*types.SupersedeCandidate, error) {
	return s.listFn(ctx, kbID, state)
}

func (s *stubRegulationService) ResolveSupersedeCandidate(ctx context.Context, candidateID string, action types.SupersedeAction, oldKnowledgeID string) (*types.SupersedeCandidate, error) {
	return s.resolveFn(ctx, candidateID, action, oldKnowledgeID)
}

func (s *stubRegulationService) GetRegulationClause(ctx context.Context, knowledgeID, clauseKey string) (*types.RegulationClauseDetail, error) {
	return s.clauseFn(ctx, knowledgeID, clauseKey)
}

func newRegulationHandlerTestRouter(svc *stubRegulationService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	h := NewRegulationHandler(svc)
	v1 := r.Group("/api/v1")
	v1.PATCH("/knowledge/:id/regulation-metadata", h.UpdateKnowledgeRegulationMetadata)
	v1.GET("/knowledge-bases/:id/supersede-candidates", h.ListSupersedeCandidates)
	v1.POST("/supersede-candidates/:id/resolve", h.ResolveSupersedeCandidate)
	v1.GET("/knowledge/:id/clauses/:clause_key", h.GetRegulationClause)
	return r
}

func TestRegulationHandler_RequestValidationAndResponseShapes(t *testing.T) {
	var seenNullDate bool
	var seenOldKnowledgeID string
	svc := &stubRegulationService{
		updateFn: func(_ context.Context, id string, patch *types.RegulationMetadataUpdate) (*types.Knowledge, error) {
			seenNullDate = patch.EffectiveDateSet && patch.EffectiveDate == nil
			return &types.Knowledge{ID: id, DocNumber: "金发〔2025〕20号"}, nil
		},
		listFn: func(_ context.Context, kbID string, state types.SupersedeState) ([]*types.SupersedeCandidate, error) {
			assert.Equal(t, "kb-1", kbID)
			assert.Equal(t, types.SupersedeStatePending, state)
			return []*types.SupersedeCandidate{{
				ID:                        "cand-1",
				KnowledgeBaseID:           kbID,
				NewKnowledgeID:            "doc-new",
				OldKnowledgeID:            "doc-old",
				NewTitle:                  "新规",
				OldTitle:                  "旧规",
				NewEffectiveDate:          "2025-05-01",
				OldEffectiveDate:          "2021-01-01",
				RecommendedNewKnowledgeID: "doc-new",
				RecommendationReason:      types.SupersedeRecommendationReasonEffectiveDate,
				Kind:                      types.SupersedeKindNewVersion,
				State:                     types.SupersedeStatePending,
			}}, nil
		},
		resolveFn: func(_ context.Context, id string, action types.SupersedeAction, oldKnowledgeID string) (*types.SupersedeCandidate, error) {
			seenOldKnowledgeID = oldKnowledgeID
			if action == types.SupersedeActionMarkRepealed && id == "dup-1" {
				return nil, apperrors.NewBadRequestError("duplicate cannot mark repealed")
			}
			return &types.SupersedeCandidate{ID: id, State: types.SupersedeStateDismissed}, nil
		},
		clauseFn: func(_ context.Context, knowledgeID, clauseKey string) (*types.RegulationClauseDetail, error) {
			if clauseKey == "missing" {
				return nil, apperrors.NewNotFoundError("not found")
			}
			return &types.RegulationClauseDetail{
				ID:              "cl-1",
				KnowledgeID:     knowledgeID,
				KnowledgeBaseID: "kb-1",
				ClauseKey:       clauseKey,
				Label:           "第一条",
				Breadcrumb:      "[《办法》 > 第一章 > 第一条]",
				Ordinal:         1,
				Chunks: []types.RegulationClauseChunk{{
					ID:            "ch-1",
					Content:       "第一条 正文",
					ContextHeader: "[《办法》 > 第一章 > 第一条]",
				}},
			}, nil
		},
	}
	r := newRegulationHandlerTestRouter(svc)

	// 1. PATCH with JSON null effective_date sets EffectiveDateSet=true
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/knowledge/doc-1/regulation-metadata",
		bytes.NewBufferString(`{"effective_date":null}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, seenNullDate)

	// 2. PATCH with malformed JSON returns 400
	reqBad := httptest.NewRequest(http.MethodPatch, "/api/v1/knowledge/doc-1/regulation-metadata",
		bytes.NewBufferString(`{not-json`))
	reqBad.Header.Set("Content-Type", "application/json")
	recBad := httptest.NewRecorder()
	r.ServeHTTP(recBad, reqBad)
	assert.Equal(t, http.StatusBadRequest, recBad.Code)

	// 3. GET supersede candidates
	recList := httptest.NewRecorder()
	r.ServeHTTP(recList, httptest.NewRequest(http.MethodGet, "/api/v1/knowledge-bases/kb-1/supersede-candidates?state=pending", nil))
	require.Equal(t, http.StatusOK, recList.Code)
	var listResp struct {
		Success bool                       `json:"success"`
		Data    []types.SupersedeCandidate `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recList.Body.Bytes(), &listResp))
	assert.True(t, listResp.Success)
	require.Len(t, listResp.Data, 1)
	assert.Equal(t, "新规", listResp.Data[0].NewTitle)
	assert.Equal(t, "2025-05-01", listResp.Data[0].NewEffectiveDate)
	assert.Equal(t, "2021-01-01", listResp.Data[0].OldEffectiveDate)
	assert.Equal(t, "doc-new", listResp.Data[0].RecommendedNewKnowledgeID)

	// 4. POST resolve duplicate -> 400 propagated from AppError; missing action -> 400; old_knowledge_id forwarded
	reqDup := httptest.NewRequest(http.MethodPost, "/api/v1/supersede-candidates/dup-1/resolve",
		bytes.NewBufferString(`{"action":"mark_repealed"}`))
	reqDup.Header.Set("Content-Type", "application/json")
	recDup := httptest.NewRecorder()
	r.ServeHTTP(recDup, reqDup)
	assert.Equal(t, http.StatusBadRequest, recDup.Code)

	reqSwap := httptest.NewRequest(http.MethodPost, "/api/v1/supersede-candidates/cand-1/resolve",
		bytes.NewBufferString(`{"action":"mark_repealed","old_knowledge_id":"doc-new"}`))
	reqSwap.Header.Set("Content-Type", "application/json")
	recSwap := httptest.NewRecorder()
	r.ServeHTTP(recSwap, reqSwap)
	assert.Equal(t, http.StatusOK, recSwap.Code)
	assert.Equal(t, "doc-new", seenOldKnowledgeID)

	reqEmpty := httptest.NewRequest(http.MethodPost, "/api/v1/supersede-candidates/cand-1/resolve",
		bytes.NewBufferString(`{}`))
	reqEmpty.Header.Set("Content-Type", "application/json")
	recEmpty := httptest.NewRecorder()
	r.ServeHTTP(recEmpty, reqEmpty)
	assert.Equal(t, http.StatusBadRequest, recEmpty.Code)

	// 5. GET clause detail + 404
	recClause := httptest.NewRecorder()
	r.ServeHTTP(recClause, httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/doc-1/clauses/a1", nil))
	require.Equal(t, http.StatusOK, recClause.Code)

	recMissing := httptest.NewRecorder()
	r.ServeHTTP(recMissing, httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/doc-1/clauses/missing", nil))
	assert.Equal(t, http.StatusNotFound, recMissing.Code)
}
