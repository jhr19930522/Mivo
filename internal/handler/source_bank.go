package handler

import (
	"context"
	stderrors "errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const maxSourceBankNameRunes = 255

// UpsertSourceBankRequest is the JSON payload for PUT /api/v1/knowledge-bases/:id/source-bank.
type UpsertSourceBankRequest struct {
	RealName string   `json:"real_name" binding:"required"`
	Aliases  []string `json:"aliases"`
}

// SourceBankResponse is the admin-only projection of a Space's confidential Source Bank (ADR-0009).
type SourceBankResponse struct {
	KnowledgeBaseID string   `json:"knowledge_base_id"`
	RealName        string   `json:"real_name"`
	Aliases         []string `json:"aliases"`
}

// SourceBankHandler exposes confidential Source Bank management endpoints
// restricted strictly to Space Admins of the target Space and System Admins (ADR-0009).
type SourceBankHandler struct {
	kbService        interfaces.KnowledgeBaseService
	spaceRoles       interfaces.SpaceMemberService
	basisRepo        interfaces.ReportingBasisRepository
	anonymizeService interfaces.AnonymizeService
}

// NewSourceBankHandler constructs a SourceBankHandler.
func NewSourceBankHandler(
	kbService interfaces.KnowledgeBaseService,
	spaceRoles interfaces.SpaceMemberService,
	basisRepo interfaces.ReportingBasisRepository,
	anonymizeService interfaces.AnonymizeService,
) *SourceBankHandler {
	return &SourceBankHandler{
		kbService:        kbService,
		spaceRoles:       spaceRoles,
		basisRepo:        basisRepo,
		anonymizeService: anonymizeService,
	}
}

// GetSourceBank godoc
// @Summary      获取空间来源银行信息
// @Description  获取银行口径空间的受保护来源银行名称与别名（仅限该空间管理员或系统管理员可见，不对普通成员与 API Key 开放）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id   path      string  true  "空间ID"
// @Success      200  {object}  map[string]interface{}  "来源银行信息"
// @Failure      400  {object}  errors.AppError         "请求参数错误"
// @Failure      403  {object}  errors.AppError         "无权限访问"
// @Failure      404  {object}  errors.AppError         "空间不存在"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/source-bank [get]
func (h *SourceBankHandler) GetSourceBank(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := strings.TrimSpace(c.Param("id"))
	if kbID == "" {
		_ = c.Error(errors.NewBadRequestError("space_id is required"))
		return
	}

	kb, err := h.authorizeSourceBankAdmin(ctx, kbID)
	if err != nil {
		writeSourceBankError(c, err)
		return
	}

	sb, err := h.basisRepo.GetSourceBank(ctx, kb.ID)
	if err != nil {
		if stderrors.Is(err, repository.ErrSpaceSourceBankNotFound) || stderrors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data": SourceBankResponse{
					KnowledgeBaseID: kb.ID,
					RealName:        "",
					Aliases:         []string{},
				},
			})
			return
		}
		writeSourceBankError(c, err)
		return
	}

	aliases := []string{}
	if sb != nil && len(sb.Aliases) > 0 {
		aliases = append(aliases, sb.Aliases...)
	}
	realName := ""
	if sb != nil {
		realName = sb.RealName
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": SourceBankResponse{
			KnowledgeBaseID: kb.ID,
			RealName:        realName,
			Aliases:         aliases,
		},
	})
}

// UpsertSourceBank godoc
// @Summary      设置空间来源银行信息
// @Description  登记或更新银行口径空间的来源银行真实名称与别名，并立即刷新租户匿名过滤词表（仅限该空间管理员或系统管理员）
// @Tags         口径库
// @Accept       json
// @Produce      json
// @Param        id       path      string                   true  "空间ID"
// @Param        request  body      UpsertSourceBankRequest  true  "来源银行信息"
// @Success      200      {object}  map[string]interface{}   "更新后的来源银行信息"
// @Failure      400      {object}  errors.AppError          "请求参数错误"
// @Failure      403      {object}  errors.AppError          "无权限操作"
// @Failure      404      {object}  errors.AppError          "空间不存在"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/source-bank [put]
func (h *SourceBankHandler) UpsertSourceBank(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := strings.TrimSpace(c.Param("id"))
	if kbID == "" {
		_ = c.Error(errors.NewBadRequestError("space_id is required"))
		return
	}

	kb, err := h.authorizeSourceBankAdmin(ctx, kbID)
	if err != nil {
		writeSourceBankError(c, err)
		return
	}

	var req UpsertSourceBankRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(errors.NewBadRequestError("invalid source bank payload").WithDetails(err.Error()))
		return
	}

	realName := strings.TrimSpace(req.RealName)
	if realName == "" {
		_ = c.Error(errors.NewBadRequestError("real_name is required"))
		return
	}
	if utf8.RuneCountInString(realName) > maxSourceBankNameRunes {
		_ = c.Error(errors.NewBadRequestError("real_name exceeds 255 characters"))
		return
	}

	aliases := sanitizeSourceBankAliases(req.Aliases, realName)

	sb := &types.SpaceSourceBank{
		KnowledgeBaseID: kb.ID,
		TenantID:        kb.TenantID,
		RealName:        realName,
		Aliases:         types.StringSliceJSON(aliases),
	}
	if err := h.basisRepo.UpsertSourceBank(ctx, sb); err != nil {
		writeSourceBankError(c, err)
		return
	}
	if h.anonymizeService != nil {
		h.anonymizeService.InvalidateTenant(kb.TenantID)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": SourceBankResponse{
			KnowledgeBaseID: kb.ID,
			RealName:        realName,
			Aliases:         aliases,
		},
	})
}

func (h *SourceBankHandler) authorizeSourceBankAdmin(ctx context.Context, kbID string) (*types.KnowledgeBase, error) {
	if h == nil || h.kbService == nil || h.basisRepo == nil {
		return nil, errors.NewInternalServerError("source bank handler is not configured")
	}
	// ADR-0009 / ADR-0005: API keys (Member or tenant) must never read or mutate Source Bank.
	if types.IsMemberAPIKeyContext(ctx) {
		return nil, errors.NewForbiddenError("API keys cannot access source bank settings")
	}
	if _, isTenantAPIKey := types.TenantAPIKeyScopeFromContext(ctx); isTenantAPIKey {
		return nil, errors.NewForbiddenError("API keys cannot access source bank settings")
	}

	caller := types.CallerFromContext(ctx)
	if caller.TenantID == 0 {
		return nil, errors.NewUnauthorizedError("Unauthorized")
	}

	kb, err := h.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil {
		if stderrors.Is(err, gorm.ErrRecordNotFound) || stderrors.Is(err, access.ErrNotFound) {
			return nil, errors.NewNotFoundError("Space not found")
		}
		if appErr, ok := errors.IsAppError(err); ok {
			return nil, appErr
		}
		return nil, err
	}
	if kb == nil {
		return nil, errors.NewNotFoundError("Space not found")
	}

	// System Admins may inspect/configure Source Bank across Spaces (ADR-0009).
	if isSourceBankSystemAdmin(ctx) {
		return kb, nil
	}

	// Non-System-Admins must belong to the owning workspace AND hold Space Admin on this Space.
	if kb.TenantID != caller.TenantID {
		return nil, errors.NewForbiddenError("Permission denied")
	}

	var spaceRoles access.SpaceRoleLookup
	if h.spaceRoles != nil {
		spaceRoles = h.spaceRoles
	}
	grant, err := access.ResolveKB(ctx, access.KBRequest{
		Caller:     caller,
		SpaceRoles: spaceRoles,
	}, kb, types.OrgRoleAdmin, nil, nil)
	if err != nil {
		switch {
		case stderrors.Is(err, access.ErrUnauthorized):
			return nil, errors.NewUnauthorizedError("Unauthorized")
		case stderrors.Is(err, access.ErrNotFound):
			return nil, errors.NewNotFoundError("Space not found")
		case stderrors.Is(err, access.ErrForbidden):
			return nil, errors.NewForbiddenError("Only Space Admin or System Admin can access source bank")
		default:
			return nil, err
		}
	}
	if grant == nil || !grant.SpaceRole.CanManageSpace() {
		return nil, errors.NewForbiddenError("Only Space Admin or System Admin can access source bank")
	}
	return kb, nil
}

func isSourceBankSystemAdmin(ctx context.Context) bool {
	if types.IsMemberAPIKeyContext(ctx) {
		return false
	}
	if types.IsSystemAdminFromContext(ctx) {
		return true
	}
	if user, ok := ctx.Value(types.UserContextKey).(*types.User); ok && user != nil {
		return user.IsSystemAdmin || user.CanAccessAllTenants
	}
	return false
}

func sanitizeSourceBankAliases(raw []string, realName string) []string {
	out := make([]string, 0, len(raw))
	seen := map[string]struct{}{realName: {}}
	for _, a := range raw {
		trimmed := strings.TrimSpace(a)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func writeSourceBankError(c *gin.Context, err error) {
	if appErr, ok := errors.IsAppError(err); ok {
		_ = c.Error(appErr)
		return
	}
	_ = c.Error(errors.NewInternalServerError(err.Error()))
}
