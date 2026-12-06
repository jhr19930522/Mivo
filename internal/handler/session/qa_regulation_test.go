package session

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQARegulationFilterValidationAndPropagation(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("rejects malformed regulation_filter date before session lookup", func(t *testing.T) {
		sessions := &queryValidationSessionStub{}
		h := &Handler{sessionService: sessions}
		router := gin.New()
		router.Use(middleware.ErrorHandler())
		router.POST("/knowledge-chat/:session_id", h.KnowledgeQA)

		body, err := json.Marshal(CreateKnowledgeQARequest{
			Query:      "备付金比例要求",
			ReviewMode: true,
			RegulationFilter: &types.RegulationFilter{
				EffectiveFrom: "2024/01/01",
			},
		})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/knowledge-chat/session-1", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		require.Equal(t, http.StatusBadRequest, rec.Code, "body=%s", rec.Body.String())
		assert.Contains(t, rec.Body.String(), "effective_from")
		assert.Zero(t, sessions.lookupCalls)
	})

	t.Run("accepts valid regulation_filter and review_mode", func(t *testing.T) {
		sessions := &queryValidationSessionStub{}
		h := &Handler{sessionService: sessions}
		router := gin.New()
		router.Use(middleware.ErrorHandler())
		router.POST("/knowledge-chat/:session_id", h.KnowledgeQA)

		body, err := json.Marshal(CreateKnowledgeQARequest{
			Query:      "备付金比例要求",
			ReviewMode: true,
			RegulationFilter: &types.RegulationFilter{
				IncludeRepealed: true,
				DocNumbers:      []string{"银发〔2021〕1号"},
				EffectiveFrom:   "2021-01-01",
				BusinessLines:   []string{"支付结算"},
			},
		})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/knowledge-chat/session-1", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		assert.Equal(t, 1, sessions.lookupCalls)
	})

	t.Run("buildQARequest propagates regulation_filter and review_mode", func(t *testing.T) {
		filter := &types.RegulationFilter{
			IncludeNotYetEffective: true,
			BusinessLines:          []string{"零售"},
		}
		rc := &qaRequestContext{
			ctx:              context.Background(),
			sessionID:        "session-1",
			session:          &types.Session{ID: "session-1"},
			assistantMessage: &types.Message{ID: "msg-1"},
			regulationFilter: filter,
			reviewMode:       true,
		}
		qaReq := rc.buildQARequest()
		assert.True(t, qaReq.ReviewMode)
		assert.Equal(t, filter, qaReq.RegulationFilter)
	})
}

func TestKnowledgeSearchOptionsRegulationFilter(t *testing.T) {
	filter := &types.RegulationFilter{
		IncludeRepealed: true,
		DocNumbers:      []string{"G4F"},
		EffectiveFrom:   "2023-01-01",
		EffectiveTo:     "2026-12-31",
		BusinessLines:   []string{"风险管理"},
	}
	opts, err := knowledgeSearchOptions(&SearchKnowledgeRequest{
		RegulationFilter: filter,
	})
	require.NoError(t, err)
	assert.Equal(t, filter, opts.RegulationFilter)

	_, err = knowledgeSearchOptions(&SearchKnowledgeRequest{
		RegulationFilter: &types.RegulationFilter{EffectiveTo: "bad-date"},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "effective_to")
}
