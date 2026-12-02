package middleware

import (
	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/config"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// RequireSpaceAccess enforces Mivo's four-tier Space Role RBAC strictly at the
// Space boundary (ADR-0002). Unlike legacy RequireKBAccess, it distinguishes all
// four Space Roles (space_admin > editor > contributor > viewer).
func RequireSpaceAccess(
	resolveKBID KBIDResolver,
	requiredRole types.SpaceRole,
	kbService KBLookup,
	kbShareService interfaces.KBShareService,
	agentShareService interfaces.AgentShareService,
	spaceRoles access.SpaceRoleLookup,
	cfg *config.Config,
) gin.HandlerFunc {
	warnOnNilConfig(cfg)
	return func(c *gin.Context) {
		kbID, err := resolveKBID(c)
		if err != nil {
			_ = c.Error(err)
			c.Abort()
			return
		}

		ctx := c.Request.Context()
		if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kbID); err != nil {
			_ = c.Error(err)
			c.Abort()
			return
		}

		grant, err := resolveKBAccessWithSpaceRoles(
			ctx, c, kbID, requiredRole.ToOrgMemberRole(), kbService, kbShareService, agentShareService, spaceRoles,
		)
		if err != nil {
			abortKBAccessError(c, err)
			return
		}
		if _, isAPIKey := types.TenantAPIKeyScopeFromContext(ctx); !isAPIKey {
			if !grant.SpaceRole.HasPermission(requiredRole) {
				_ = c.Error(apperrors.NewForbiddenError("Permission denied: insufficient space role"))
				c.Abort()
				return
			}
		}

		c.Set(KBAccessContextKey, grant)
		c.Request = c.Request.WithContext(grant.Context(ctx))
		c.Next()
	}
}

// RequireDocumentMutateAccess enforces ADR-0002's Document mutation rule on
// routes addressed by a Document ID param:
//   - Space Admin & Editor: may mutate any Document in the Space.
//   - Contributor: may mutate only Documents where knowledge.CreatorID == caller.UserID.
//   - Viewer & non-members: 403 Forbidden.
func RequireDocumentMutateAccess(
	param string,
	knowledgeService KnowledgeLookup,
	kbService KBLookup,
	kbShareService interfaces.KBShareService,
	agentShareService interfaces.AgentShareService,
	spaceRoles access.SpaceRoleLookup,
	cfg *config.Config,
) gin.HandlerFunc {
	warnOnNilConfig(cfg)
	return func(c *gin.Context) {
		docID := c.Param(param)
		if docID == "" {
			_ = c.Error(apperrors.NewBadRequestError("missing " + param + " in path"))
			c.Abort()
			return
		}
		ctx := c.Request.Context()
		knowledge, err := knowledgeService.GetKnowledgeByIDOnly(ctx, docID)
		if err != nil {
			if isResourceNotFound(err) {
				_ = c.Error(apperrors.NewNotFoundError("Knowledge not found"))
			} else {
				_ = c.Error(apperrors.NewServiceUnavailableError("cannot verify document access right now"))
			}
			c.Abort()
			return
		}
		if knowledge == nil {
			_ = c.Error(apperrors.NewNotFoundError("Knowledge not found"))
			c.Abort()
			return
		}

		kbID := knowledge.KnowledgeBaseID
		if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kbID); err != nil {
			_ = c.Error(err)
			c.Abort()
			return
		}

		grant, err := resolveKBAccessWithSpaceRoles(
			ctx, c, kbID, types.OrgRoleEditor, kbService, kbShareService, agentShareService, spaceRoles,
		)
		if err != nil {
			abortKBAccessError(c, err)
			return
		}
		if _, isAPIKey := types.TenantAPIKeyScopeFromContext(ctx); !isAPIKey {
			if !grant.SpaceRole.CanMutateDocument(knowledge.CreatorID, grant.Caller.UserID) {
				_ = c.Error(apperrors.NewForbiddenError("Permission denied: contributors can only modify or delete documents they uploaded"))
				c.Abort()
				return
			}
		}

		c.Set(KBAccessContextKey, grant)
		c.Request = c.Request.WithContext(grant.Context(ctx))
		c.Next()
	}
}
