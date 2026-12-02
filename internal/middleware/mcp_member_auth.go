package middleware

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

const memberMCPAuthChallenge = `Bearer realm="mivo-mcp"`

// MemberAPIKeyMCPAuth authenticates requests on Mivo's built-in Member MCP
// server surface (/mcp) using a Member's personal API Key via
// `Authorization: Bearer <api-key>` without requiring per-workspace static
// mcp_endpoints configuration (ADR-0005).
//
// Authenticated requests carry the owning Member's identity, MemberAPIKeyScope,
// and an ephemeral read-only Phase 1 MCPEndpoint descriptor. Crucially,
// TenantAPIKeyScope is NOT attached so downstream Space authorization never
// bypasses per-Space Member Role checks. Live Space visibility is resolved on
// every MCP tool call against:
//
//	Member readable Spaces ∩ external_api_enabled = true ∩ space_type != 'personal_vault'
func MemberAPIKeyMCPAuth(
	memberAPIKeySvc interfaces.MemberAPIKeyService,
	userSvc interfaces.UserService,
	tenantSvc interfaces.TenantService,
	memberSvc interfaces.TenantMemberService,
	cfg *config.Config,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		token := extractMCPEndpointToken(c)
		if token == "" || memberAPIKeySvc == nil {
			c.Header("WWW-Authenticate", memberMCPAuthChallenge)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: missing bearer API key"})
			c.Abort()
			return
		}

		key, err := memberAPIKeySvc.AuthenticateMemberAPIKey(ctx, token)
		if err != nil || key == nil {
			c.Header("WWW-Authenticate", memberMCPAuthChallenge)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: invalid, revoked, or expired API key"})
			c.Abort()
			return
		}

		if userSvc == nil {
			c.Header("WWW-Authenticate", memberMCPAuthChallenge)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: member lookup unavailable"})
			c.Abort()
			return
		}
		user, err := userSvc.GetUserByID(ctx, key.UserID)
		if err != nil || user == nil || !user.IsActive {
			logger.Warnf(ctx, "[mcp-member] API key owner lookup failed: user=%s key_id=%d err=%v", key.UserID, key.ID, err)
			c.Header("WWW-Authenticate", memberMCPAuthChallenge)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: invalid API key owner"})
			c.Abort()
			return
		}

		var tenant *types.Tenant
		if tenantSvc != nil {
			tenant, err = tenantSvc.GetTenantByID(ctx, key.TenantID)
			if err != nil || tenant == nil {
				logger.Warnf(ctx, "[mcp-member] workspace lookup failed: tenant=%d key_id=%d err=%v", key.TenantID, key.ID, err)
				c.JSON(http.StatusInternalServerError, gin.H{"error": "workspace unavailable"})
				c.Abort()
				return
			}
			if strings.EqualFold(tenant.Status, "inactive") || strings.EqualFold(tenant.Status, "disabled") {
				c.JSON(http.StatusForbidden, gin.H{"error": "workspace inactive"})
				c.Abort()
				return
			}
		}

		if memberSvc != nil {
			if _, ok := resolveTenantRole(ctx, memberSvc, user, key.TenantID, false, cfg); !ok {
				logger.Warnf(ctx, "[mcp-member] API key owner %s has no active membership in workspace %d", user.ID, key.TenantID)
				c.JSON(http.StatusForbidden, gin.H{"error": "forbidden: not a member of the target workspace"})
				c.Abort()
				return
			}
		}

		ep := &types.MCPEndpoint{
			ID:                 fmt.Sprintf("member-key-%d", key.ID),
			TenantID:           key.TenantID,
			Name:               key.Name,
			Enabled:            true,
			Tools:              types.StringArray(types.MemberMCPPhase1Tools()),
			RateLimitPerMinute: types.DefaultMCPEndpointRateLimitPerMinute,
		}
		applyAuthSession(c, authSession{
			User:        user,
			Principal:   types.Principal{Type: types.PrincipalMemberAPIKey, ID: fmt.Sprintf("%s:%d", user.ID, key.ID)},
			TenantID:    key.TenantID,
			Tenant:      tenant,
			Role:        types.TenantRoleViewer,
			SystemAdmin: false,
			AuthSource:  types.AuthSourceMemberAPIKey,
			MemberAPIKeyScope: &types.MemberAPIKeyScope{
				KeyID:     key.ID,
				Name:      key.Name,
				UserID:    user.ID,
				TenantID:  key.TenantID,
				KeyPrefix: key.KeyPrefix,
			},
			Extra: map[types.ContextKey]any{
				types.MCPEndpointContextKey: ep,
			},
		})
		c.Next()
	}
}
