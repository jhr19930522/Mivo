package middleware

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

const memberMCPAuthChallenge = `Bearer realm="mivo-mcp"`

type memberAPIKeyAuthOptions struct {
	logTag          string
	authChallenge   string
	validateTenantH bool
	missingTenantST int
}

// resolveMemberAPIKeySession is the single shared Member API Key verifier used
// by both REST (AuthWithMemberAPIKeys) and MCP (MemberAPIKeyMCPAuth) surfaces
// (ADR-0005). It consistently enforces:
//   - valid, non-revoked, non-expired Member API Key
//   - active owning Member account (user.IsActive)
//   - optional X-Tenant-ID match (REST cannot switch workspaces via header)
//   - existing and active target workspace (rejecting inactive/disabled with 403)
//   - active workspace membership via resolveTenantRole
//
// Returns the authenticated authSession and key on success, or writes the
// appropriate error response, aborts c, and returns ok=false.
func resolveMemberAPIKeySession(
	c *gin.Context,
	rawKey string,
	memberAPIKeySvc interfaces.MemberAPIKeyService,
	userSvc interfaces.UserService,
	tenantSvc interfaces.TenantService,
	memberSvc interfaces.TenantMemberService,
	cfg *config.Config,
	opts memberAPIKeyAuthOptions,
) (*types.MemberAPIKey, authSession, bool) {
	ctx := c.Request.Context()
	abortUnauthorized := func(msg string) {
		if opts.authChallenge != "" {
			c.Header("WWW-Authenticate", opts.authChallenge)
		}
		c.JSON(http.StatusUnauthorized, gin.H{"error": msg})
		c.Abort()
	}

	if strings.TrimSpace(rawKey) == "" || memberAPIKeySvc == nil {
		abortUnauthorized("Unauthorized: missing bearer API key")
		return nil, authSession{}, false
	}

	key, err := memberAPIKeySvc.AuthenticateMemberAPIKey(ctx, rawKey)
	if err != nil || key == nil {
		abortUnauthorized("Unauthorized: invalid, revoked, or expired API key")
		return nil, authSession{}, false
	}

	if userSvc == nil {
		abortUnauthorized("Unauthorized: member lookup unavailable")
		return nil, authSession{}, false
	}
	user, err := userSvc.GetUserByID(ctx, key.UserID)
	if err != nil || user == nil || !user.IsActive {
		logger.Warnf(ctx, "[%s] API key owner lookup failed: user=%s key_id=%d err=%v", opts.logTag, key.UserID, key.ID, err)
		abortUnauthorized("Unauthorized: invalid API key owner")
		return nil, authSession{}, false
	}

	if opts.validateTenantH {
		if tenantHeader := strings.TrimSpace(c.GetHeader("X-Tenant-ID")); tenantHeader != "" {
			requestedTenantID, parseErr := strconv.ParseUint(tenantHeader, 10, 64)
			if parseErr != nil || requestedTenantID == 0 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid X-Tenant-ID header"})
				c.Abort()
				return nil, authSession{}, false
			}
			if requestedTenantID != key.TenantID {
				c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden: member API key cannot switch workspaces"})
				c.Abort()
				return nil, authSession{}, false
			}
		}
	}

	var tenant *types.Tenant
	if tenantSvc != nil {
		tenant, err = tenantSvc.GetTenantByID(ctx, key.TenantID)
		if err != nil || tenant == nil {
			logger.Warnf(ctx, "[%s] workspace lookup failed: tenant=%d key_id=%d err=%v", opts.logTag, key.TenantID, key.ID, err)
			status := opts.missingTenantST
			if status == 0 {
				status = http.StatusUnauthorized
			}
			c.JSON(status, gin.H{"error": "workspace unavailable"})
			c.Abort()
			return nil, authSession{}, false
		}
		if strings.EqualFold(tenant.Status, "inactive") || strings.EqualFold(tenant.Status, "disabled") {
			c.JSON(http.StatusForbidden, gin.H{"error": "workspace inactive"})
			c.Abort()
			return nil, authSession{}, false
		}
	}

	if memberSvc != nil {
		if _, ok := resolveTenantRole(ctx, memberSvc, user, key.TenantID, false, cfg); !ok {
			logger.Warnf(ctx, "[%s] API key owner %s has no active membership in workspace %d", opts.logTag, user.ID, key.TenantID)
			c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden: not a member of the target workspace"})
			c.Abort()
			return nil, authSession{}, false
		}
	}

	activeTenantIDs := []uint64{key.TenantID}
	if memberSvc != nil {
		if memberships, listErr := memberSvc.ListByUser(ctx, user.ID); listErr == nil {
			seenTenants := map[uint64]struct{}{key.TenantID: {}}
			for _, m := range memberships {
				if m == nil || m.TenantID == 0 {
					continue
				}
				if _, dup := seenTenants[m.TenantID]; dup {
					continue
				}
				if m.Status != "" && !strings.EqualFold(string(m.Status), string(types.TenantMemberStatusActive)) {
					continue
				}
				if tenantSvc != nil {
					t, tErr := tenantSvc.GetTenantByID(ctx, m.TenantID)
					if tErr != nil || t == nil ||
						strings.EqualFold(t.Status, "inactive") ||
						strings.EqualFold(t.Status, "disabled") {
						continue
					}
				}
				seenTenants[m.TenantID] = struct{}{}
				activeTenantIDs = append(activeTenantIDs, m.TenantID)
			}
		}
	}

	session := authSession{
		User:        user,
		Principal:   types.Principal{Type: types.PrincipalMemberAPIKey, ID: fmt.Sprintf("%s:%d", user.ID, key.ID)},
		TenantID:    key.TenantID,
		Tenant:      tenant,
		Role:        types.TenantRoleViewer,
		SystemAdmin: false,
		AuthSource:  types.AuthSourceMemberAPIKey,
		MemberAPIKeyScope: &types.MemberAPIKeyScope{
			KeyID:           key.ID,
			Name:            key.Name,
			UserID:          user.ID,
			TenantID:        key.TenantID,
			KeyPrefix:       key.KeyPrefix,
			ActiveTenantIDs: activeTenantIDs,
		},
	}
	return key, session, true
}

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
		token := extractMCPEndpointToken(c)
		key, session, ok := resolveMemberAPIKeySession(
			c, token, memberAPIKeySvc, userSvc, tenantSvc, memberSvc, cfg,
			memberAPIKeyAuthOptions{
				logTag:          "mcp-member",
				authChallenge:   memberMCPAuthChallenge,
				validateTenantH: false,
				missingTenantST: http.StatusInternalServerError,
			},
		)
		if !ok {
			return
		}

		ep := &types.MCPEndpoint{
			ID:                 fmt.Sprintf("member-key-%d", key.ID),
			TenantID:           key.TenantID,
			Name:               key.Name,
			Enabled:            true,
			Tools:              types.StringArray(types.MemberMCPPhase1Tools()),
			RateLimitPerMinute: types.DefaultMCPEndpointRateLimitPerMinute,
		}
		session.Extra = map[types.ContextKey]any{
			types.MCPEndpointContextKey: ep,
		}
		applyAuthSession(c, session)
		c.Next()
	}
}
