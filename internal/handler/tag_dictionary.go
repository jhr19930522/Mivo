package handler

import (
	"net/http"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// TagDictionaryHandler exposes global Tag Dictionary CRUD and global external
// AI Auto-Tagging LLM configuration endpoints.
type TagDictionaryHandler struct {
	svc interfaces.TagDictionaryService
}

// NewTagDictionaryHandler constructs a new TagDictionaryHandler.
func NewTagDictionaryHandler(svc interfaces.TagDictionaryService) *TagDictionaryHandler {
	return &TagDictionaryHandler{svc: svc}
}

// ListEntries returns all active global Tag Dictionary entries.
func (h *TagDictionaryHandler) ListEntries(c *gin.Context) {
	keyword := secutils.SanitizeForLog(c.Query("keyword"))
	category := secutils.SanitizeForLog(c.Query("category"))
	entries, err := h.svc.ListEntries(c.Request.Context(), keyword, category)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    entries,
	})
}

// CreateEntry creates a new standard Tag Dictionary entry (System Admin only).
func (h *TagDictionaryHandler) CreateEntry(c *gin.Context) {
	var req types.CreateTagDictionaryEntryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(apperrors.NewBadRequestError("Invalid request body").WithDetails(err.Error()))
		return
	}
	entry, err := h.svc.CreateEntry(c.Request.Context(), &req)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data":    entry,
	})
}

// UpdateEntry updates an existing Tag Dictionary entry (System Admin only).
func (h *TagDictionaryHandler) UpdateEntry(c *gin.Context) {
	id := secutils.SanitizeForLog(c.Param("id"))
	var req types.UpdateTagDictionaryEntryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(apperrors.NewBadRequestError("Invalid request body").WithDetails(err.Error()))
		return
	}
	entry, err := h.svc.UpdateEntry(c.Request.Context(), id, &req)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    entry,
	})
}

// DeleteEntry soft-deletes a Tag Dictionary entry (System Admin only).
func (h *TagDictionaryHandler) DeleteEntry(c *gin.Context) {
	id := secutils.SanitizeForLog(c.Param("id"))
	if err := h.svc.DeleteEntry(c.Request.Context(), id); err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
	})
}

// GetAutoTagLLMConfig returns the global external AI Auto-Tagging LLM configuration
// with the API key masked (System Admin only).
func (h *TagDictionaryHandler) GetAutoTagLLMConfig(c *gin.Context) {
	cfg, err := h.svc.GetAutoTagLLMConfig(c.Request.Context())
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    cfg,
	})
}

// UpdateAutoTagLLMConfig updates the single global external OpenAI-compatible
// LLM credential used for AI Auto-Tagging (System Admin only).
func (h *TagDictionaryHandler) UpdateAutoTagLLMConfig(c *gin.Context) {
	var req types.UpdateAutoTagLLMConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(apperrors.NewBadRequestError("Invalid request body").WithDetails(err.Error()))
		return
	}
	cfg, err := h.svc.UpdateAutoTagLLMConfig(c.Request.Context(), &req)
	if err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    cfg,
	})
}
