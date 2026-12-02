package handler

import (
	"net/http"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// SpaceMemberHandler exposes HTTP endpoints for Space-level Member Role
// management (space_admin, editor, contributor, viewer) per ADR-0002.
type SpaceMemberHandler struct {
	service interfaces.SpaceMemberService
}

// NewSpaceMemberHandler constructs a SpaceMemberHandler.
func NewSpaceMemberHandler(service interfaces.SpaceMemberService) *SpaceMemberHandler {
	return &SpaceMemberHandler{service: service}
}

type upsertSpaceMemberRequest struct {
	UserID string          `json:"user_id"`
	Email  string          `json:"email"`
	Role   types.SpaceRole `json:"role" binding:"required"`
}

type updateSpaceMemberRoleRequest struct {
	Role types.SpaceRole `json:"role" binding:"required"`
}

// ListSpaceMembers handles GET /api/v1/knowledge-bases/:id/members.
func (h *SpaceMemberHandler) ListSpaceMembers(c *gin.Context) {
	spaceID := strings.TrimSpace(c.Param("id"))
	if spaceID == "" {
		_ = c.Error(apperrors.NewBadRequestError("space_id is required"))
		return
	}
	members, err := h.service.ListSpaceMembers(c.Request.Context(), spaceID)
	if err != nil {
		if appErr, ok := apperrors.IsAppError(err); ok {
			_ = c.Error(appErr)
			return
		}
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    members,
	})
}

// UpsertSpaceMember handles POST /api/v1/knowledge-bases/:id/members.
func (h *SpaceMemberHandler) UpsertSpaceMember(c *gin.Context) {
	spaceID := strings.TrimSpace(c.Param("id"))
	if spaceID == "" {
		_ = c.Error(apperrors.NewBadRequestError("space_id is required"))
		return
	}
	var req upsertSpaceMemberRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid request parameters").WithDetails(err.Error()))
		return
	}
	req.UserID = strings.TrimSpace(req.UserID)
	req.Email = strings.TrimSpace(req.Email)
	if !req.Role.IsValid() {
		_ = c.Error(apperrors.NewBadRequestError("invalid space role: must be space_admin, editor, contributor, or viewer"))
		return
	}

	var (
		member *types.SpaceMemberResponse
		err    error
	)
	switch {
	case req.UserID != "":
		member, err = h.service.UpsertSpaceMember(c.Request.Context(), spaceID, req.UserID, req.Role)
	case req.Email != "":
		member, err = h.service.UpsertSpaceMemberByEmail(c.Request.Context(), spaceID, req.Email, req.Role)
	default:
		_ = c.Error(apperrors.NewBadRequestError("user_id or email is required"))
		return
	}
	if err != nil {
		if appErr, ok := apperrors.IsAppError(err); ok {
			_ = c.Error(appErr)
			return
		}
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    member,
	})
}

// UpdateSpaceMemberRole handles PUT /api/v1/knowledge-bases/:id/members/:user_id.
func (h *SpaceMemberHandler) UpdateSpaceMemberRole(c *gin.Context) {
	spaceID := strings.TrimSpace(c.Param("id"))
	userID := strings.TrimSpace(c.Param("user_id"))
	if spaceID == "" || userID == "" {
		_ = c.Error(apperrors.NewBadRequestError("space_id and user_id are required"))
		return
	}
	var req updateSpaceMemberRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid request parameters").WithDetails(err.Error()))
		return
	}
	if !req.Role.IsValid() {
		_ = c.Error(apperrors.NewBadRequestError("invalid space role: must be space_admin, editor, contributor, or viewer"))
		return
	}
	member, err := h.service.UpdateSpaceMemberRole(c.Request.Context(), spaceID, userID, req.Role)
	if err != nil {
		if appErr, ok := apperrors.IsAppError(err); ok {
			_ = c.Error(appErr)
			return
		}
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    member,
	})
}

// RemoveSpaceMember handles DELETE /api/v1/knowledge-bases/:id/members/:user_id.
func (h *SpaceMemberHandler) RemoveSpaceMember(c *gin.Context) {
	spaceID := strings.TrimSpace(c.Param("id"))
	userID := strings.TrimSpace(c.Param("user_id"))
	if spaceID == "" || userID == "" {
		_ = c.Error(apperrors.NewBadRequestError("space_id and user_id are required"))
		return
	}
	if err := h.service.RemoveSpaceMember(c.Request.Context(), spaceID, userID); err != nil {
		if appErr, ok := apperrors.IsAppError(err); ok {
			_ = c.Error(appErr)
			return
		}
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
	})
}
