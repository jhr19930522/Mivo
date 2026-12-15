package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterSourceBankRoutes mounts the confidential Source Bank endpoints
// (ADR-0009). Both routes stay JWT-session-only (registered directly on r,
// never on g.apiKeyGroup) so Member API Keys and tenant API keys cannot read
// or alter Source Bank identities. Space Admin / System Admin authorization is
// enforced fail-closed inside SourceBankHandler.
func RegisterSourceBankRoutes(r *gin.RouterGroup, sourceBankHandler *handler.SourceBankHandler, g *rbacGuards) {
	if sourceBankHandler == nil {
		return
	}

	r.GET(
		"/knowledge-bases/:id/source-bank",
		g.Viewer(),
		sourceBankHandler.GetSourceBank,
	)
	r.PUT(
		"/knowledge-bases/:id/source-bank",
		g.Viewer(),
		sourceBankHandler.UpsertSourceBank,
	)
}
