package handler

import (
	stderrors "errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// MemberAPIKeyHandler manages personal Member-issued API Keys under /api/v1/me/api-keys.
type MemberAPIKeyHandler struct {
	service    interfaces.MemberAPIKeyService
	tenantRepo interfaces.TenantRepository
}

// NewMemberAPIKeyHandler creates a new MemberAPIKeyHandler.
func NewMemberAPIKeyHandler(
	service interfaces.MemberAPIKeyService,
	tenantRepo interfaces.TenantRepository,
) *MemberAPIKeyHandler {
	return &MemberAPIKeyHandler{
		service:    service,
		tenantRepo: tenantRepo,
	}
}

type createMemberAPIKeyRequest struct {
	Name          string  `json:"name" binding:"required"`
	ExpiresAt     *string `json:"expires_at,omitempty"`
	ExpiresAtUnix *int64  `json:"expires_at_unix,omitempty"`
	ExpiresInDays *int    `json:"expires_in_days,omitempty"`
}

type memberAPIKeyResponse struct {
	ID         uint64                   `json:"id"`
	TenantID   uint64                   `json:"tenant_id"`
	UserID     string                   `json:"user_id"`
	Name       string                   `json:"name"`
	KeyPrefix  string                   `json:"key_prefix"`
	Status     types.MemberAPIKeyStatus `json:"status"`
	ExpiresAt  *time.Time               `json:"expires_at,omitempty"`
	RevokedAt  *time.Time               `json:"revoked_at,omitempty"`
	LastUsedAt *time.Time               `json:"last_used_at,omitempty"`
	CreatedAt  time.Time                `json:"created_at"`
	UpdatedAt  time.Time                `json:"updated_at"`
}

type memberAPIKeyCreateResponse struct {
	memberAPIKeyResponse
	Token string `json:"token"`
}

func memberAPIKeyToResponse(key *types.MemberAPIKey, now time.Time) memberAPIKeyResponse {
	if key == nil {
		return memberAPIKeyResponse{}
	}
	return memberAPIKeyResponse{
		ID:         key.ID,
		TenantID:   key.TenantID,
		UserID:     key.UserID,
		Name:       key.Name,
		KeyPrefix:  key.KeyPrefix,
		Status:     key.Status(now),
		ExpiresAt:  key.ExpiresAt,
		RevokedAt:  key.RevokedAt,
		LastUsedAt: key.LastUsedAt,
		CreatedAt:  key.CreatedAt,
		UpdatedAt:  key.UpdatedAt,
	}
}

func resolveMemberAPIKeyCaller(c *gin.Context) (uint64, string, error) {
	ctx := c.Request.Context()
	caller := types.CallerFromContext(ctx)
	if caller.TenantID == 0 || caller.UserID == "" || types.IsSyntheticUserID(caller.UserID) {
		return 0, "", apperrors.NewUnauthorizedError("Unauthorized")
	}
	return caller.TenantID, caller.UserID, nil
}

type memberAPIKeyAccessibleSpaceResponse struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	SpaceType   types.SpaceType `json:"space_type"`
	TenantID    uint64          `json:"tenant_id"`
	TenantName  string          `json:"tenant_name,omitempty"`
	MyRole      types.SpaceRole `json:"my_role,omitempty"`
}

// ListMyAccessibleSpaces previews the exact cross-workspace Spaces that the
// authenticated Member's API Keys can currently access via MCP / external REST
// retrieval (Member readable Spaces ∩ external_api_enabled = true ∩ non-Personal-Vault).
func (h *MemberAPIKeyHandler) ListMyAccessibleSpaces(c *gin.Context) {
	tenantID, userID, err := resolveMemberAPIKeyCaller(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	ctx := c.Request.Context()
	spaces, err := h.service.ResolveExternalExposedSpaces(ctx, tenantID, userID)
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError("Failed to resolve accessible spaces").WithDetails(err.Error()))
		return
	}

	tenantNames := make(map[uint64]string)
	resolveTenantName := func(tid uint64) string {
		if tid == 0 || h.tenantRepo == nil {
			return ""
		}
		if name, cached := tenantNames[tid]; cached {
			return name
		}
		t, tErr := h.tenantRepo.GetTenantByID(ctx, tid)
		name := ""
		if tErr == nil && t != nil {
			name = strings.TrimSpace(t.Name)
		}
		tenantNames[tid] = name
		return name
	}

	out := make([]memberAPIKeyAccessibleSpaceResponse, 0, len(spaces))
	for _, sp := range spaces {
		if sp == nil || sp.ID == "" {
			continue
		}
		out = append(out, memberAPIKeyAccessibleSpaceResponse{
			ID:          sp.ID,
			Name:        sp.Name,
			Description: sp.Description,
			SpaceType:   sp.SpaceType,
			TenantID:    sp.TenantID,
			TenantName:  resolveTenantName(sp.TenantID),
			MyRole:      sp.MyRole,
		})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": out})
}

// ListMyAPIKeys returns metadata for the authenticated Member's own API Keys.
// Plaintext tokens and key hashes are never returned.
func (h *MemberAPIKeyHandler) ListMyAPIKeys(c *gin.Context) {
	tenantID, userID, err := resolveMemberAPIKeyCaller(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	keys, err := h.service.ListMemberAPIKeys(c.Request.Context(), tenantID, userID)
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError("Failed to list API keys").WithDetails(err.Error()))
		return
	}
	now := time.Now().UTC()
	out := make([]memberAPIKeyResponse, 0, len(keys))
	for _, key := range keys {
		out = append(out, memberAPIKeyToResponse(key, now))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": out})
}

// CreateMyAPIKey mints a personal Member API Key and returns the plaintext token ONCE.
func (h *MemberAPIKeyHandler) CreateMyAPIKey(c *gin.Context) {
	tenantID, userID, err := resolveMemberAPIKeyCaller(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	var req createMemberAPIKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("Invalid request data").WithDetails(err.Error()))
		return
	}
	expiresAt, parseErr := parseMemberAPIKeyExpiry(req)
	if parseErr != nil {
		_ = c.Error(parseErr)
		return
	}

	result, err := h.service.CreateMemberAPIKey(c.Request.Context(), interfaces.MemberAPIKeyCreateRequest{
		TenantID:  tenantID,
		UserID:    userID,
		Name:      req.Name,
		ExpiresAt: expiresAt,
	})
	if err != nil {
		if appErr, ok := apperrors.IsAppError(err); ok {
			_ = c.Error(appErr)
			return
		}
		_ = c.Error(apperrors.NewInternalServerError("Failed to create API key").WithDetails(err.Error()))
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data": memberAPIKeyCreateResponse{
			memberAPIKeyResponse: memberAPIKeyToResponse(result.APIKey, time.Now().UTC()),
			Token:                result.Token,
		},
	})
}

// RevokeMyAPIKey revokes one of the authenticated Member's own API Keys.
func (h *MemberAPIKeyHandler) RevokeMyAPIKey(c *gin.Context) {
	tenantID, userID, err := resolveMemberAPIKeyCaller(c)
	if err != nil {
		_ = c.Error(err)
		return
	}
	keyID, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || keyID == 0 {
		_ = c.Error(apperrors.NewBadRequestError("Invalid API key ID"))
		return
	}
	if err := h.service.RevokeMemberAPIKey(c.Request.Context(), tenantID, userID, keyID); err != nil {
		if stderrors.Is(err, repository.ErrMemberAPIKeyNotFound) {
			_ = c.Error(apperrors.NewNotFoundError("API key not found"))
			return
		}
		_ = c.Error(apperrors.NewInternalServerError("Failed to revoke API key").WithDetails(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func parseMemberAPIKeyExpiry(req createMemberAPIKeyRequest) (*time.Time, error) {
	now := time.Now().UTC()
	if req.ExpiresAt != nil && strings.TrimSpace(*req.ExpiresAt) != "" {
		raw := strings.TrimSpace(*req.ExpiresAt)
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			parsed, err = time.Parse("2006-01-02", raw)
			if err != nil {
				return nil, apperrors.NewBadRequestError("expires_at must be an RFC3339 timestamp or YYYY-MM-DD date")
			}
			parsed = parsed.UTC().Add(24*time.Hour - time.Second)
		}
		utc := parsed.UTC()
		if !utc.After(now) {
			return nil, apperrors.NewBadRequestError("expires_at must be in the future")
		}
		return &utc, nil
	}
	if req.ExpiresAtUnix != nil {
		utc := time.Unix(*req.ExpiresAtUnix, 0).UTC()
		if !utc.After(now) {
			return nil, apperrors.NewBadRequestError("expires_at_unix must be in the future")
		}
		return &utc, nil
	}
	if req.ExpiresInDays != nil {
		if *req.ExpiresInDays <= 0 || *req.ExpiresInDays > 3650 {
			return nil, apperrors.NewBadRequestError("expires_in_days must be between 1 and 3650")
		}
		utc := now.Add(time.Duration(*req.ExpiresInDays) * 24 * time.Hour)
		return &utc, nil
	}
	return nil, nil
}
