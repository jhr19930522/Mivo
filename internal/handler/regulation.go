package handler

import (
	"net/http"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// RegulationHandler exposes Wave 1 Regulatory Compliance REST endpoints:
//   - PATCH /api/v1/knowledge/:id/regulation-metadata
//   - GET   /api/v1/knowledge-bases/:id/supersede-candidates
//   - POST  /api/v1/supersede-candidates/:id/resolve
//   - GET   /api/v1/knowledge/:id/clauses/:clause_key
type RegulationHandler struct {
	service interfaces.RegulationService
}

// NewRegulationHandler constructs a RegulationHandler.
func NewRegulationHandler(service interfaces.RegulationService) *RegulationHandler {
	return &RegulationHandler{service: service}
}

type resolveSupersedeCandidateRequest struct {
	Action         types.SupersedeAction `json:"action" binding:"required"`
	OldKnowledgeID string                `json:"old_knowledge_id,omitempty"`
}

// UpdateKnowledgeRegulationMetadata handles PATCH /api/v1/knowledge/:id/regulation-metadata.
func (h *RegulationHandler) UpdateKnowledgeRegulationMetadata(c *gin.Context) {
	knowledgeID := strings.TrimSpace(c.Param("id"))
	if knowledgeID == "" {
		_ = c.Error(apperrors.NewBadRequestError("knowledge_id is required"))
		return
	}
	var patch types.RegulationMetadataUpdate
	if err := c.ShouldBindJSON(&patch); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid regulation metadata payload").WithDetails(err.Error()))
		return
	}
	updated, err := h.service.UpdateKnowledgeRegulationMetadata(c.Request.Context(), knowledgeID, &patch)
	if err != nil {
		writeRegulationHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    updated,
	})
}

// ListSupersedeCandidates handles GET /api/v1/knowledge-bases/:id/supersede-candidates.
func (h *RegulationHandler) ListSupersedeCandidates(c *gin.Context) {
	kbID := strings.TrimSpace(c.Param("id"))
	if kbID == "" {
		_ = c.Error(apperrors.NewBadRequestError("space_id is required"))
		return
	}
	state := types.SupersedeState(strings.TrimSpace(c.Query("state")))
	items, err := h.service.ListSupersedeCandidates(c.Request.Context(), kbID, state)
	if err != nil {
		writeRegulationHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}

// ResolveSupersedeCandidate handles POST /api/v1/supersede-candidates/:id/resolve.
func (h *RegulationHandler) ResolveSupersedeCandidate(c *gin.Context) {
	candidateID := strings.TrimSpace(c.Param("id"))
	if candidateID == "" {
		_ = c.Error(apperrors.NewBadRequestError("candidate_id is required"))
		return
	}
	var req resolveSupersedeCandidateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid resolve payload").WithDetails(err.Error()))
		return
	}
	resolved, err := h.service.ResolveSupersedeCandidate(c.Request.Context(), candidateID, req.Action, req.OldKnowledgeID)
	if err != nil {
		writeRegulationHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    resolved,
	})
}

// GetRegulationClause handles GET /api/v1/knowledge/:id/clauses/:clause_key.
func (h *RegulationHandler) GetRegulationClause(c *gin.Context) {
	knowledgeID := strings.TrimSpace(c.Param("id"))
	clauseKey := strings.TrimSpace(c.Param("clause_key"))
	if knowledgeID == "" || clauseKey == "" {
		_ = c.Error(apperrors.NewBadRequestError("knowledge_id and clause_key are required"))
		return
	}
	detail, err := h.service.GetRegulationClause(c.Request.Context(), knowledgeID, clauseKey)
	if err != nil {
		writeRegulationHandlerError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    detail,
	})
}

func writeRegulationHandlerError(c *gin.Context, err error) {
	if appErr, ok := apperrors.IsAppError(err); ok {
		_ = c.Error(appErr)
		return
	}
	_ = c.Error(apperrors.NewInternalServerError(err.Error()))
}
