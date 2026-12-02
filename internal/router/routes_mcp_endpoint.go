package router

import (
	"net/http"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/mcpserver"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// MemberMCPServerPath is Mivo's unified Streamable HTTP / SSE MCP server route
// authenticated directly with a Member's personal API Key (ADR-0005).
const MemberMCPServerPath = "/mcp"

// RegisterMCPEndpointRoutes registers the management API for workspace MCP
// endpoints. Endpoints are tenant-wide integration surfaces like embed
// channels: reads for every member, mutations for admins, and API keys need
// the manage_channels capability.
func RegisterMCPEndpointRoutes(r *gin.RouterGroup, h *handler.MCPEndpointHandler, g *rbacGuards) {
	if h == nil {
		return
	}
	grp := g.apiKeyGroup(r.Group("/mcp-endpoints"), apiKeyManageChannels(apiKeyFullAccess()))
	grp.GET("", g.Viewer(), h.ListMCPEndpoints)
	grp.GET("/tools", g.Viewer(), h.ListToolCatalog)
	grp.POST("", g.Admin(), h.CreateMCPEndpoint)
	grp.GET("/:endpoint_id", g.Viewer(), h.GetMCPEndpoint)
	grp.PUT("/:endpoint_id", g.Admin(), h.UpdateMCPEndpoint)
	grp.DELETE("/:endpoint_id", g.Admin(), h.DeleteMCPEndpoint)
	grp.POST("/:endpoint_id/rotate-token", g.Admin(), h.RotateMCPEndpointToken)
}

// RegisterMCPServerRoutes mounts the public MCP server surface at
// /mcp/:endpoint_id. It carries its own bearer-token auth and is registered
// before the global Auth middleware, like the embed public routes.
func RegisterMCPServerRoutes(
	r *gin.Engine,
	srv *mcpserver.Server,
	endpointService interfaces.MCPEndpointService,
	tenantService interfaces.TenantService,
) {
	if srv == nil || endpointService == nil {
		return
	}
	h := gin.WrapH(srv.Handler())
	auth := middleware.MCPEndpointAuth(endpointService, tenantService)
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		r.Handle(method, handler.MCPEndpointPath+":endpoint_id", auth, h)
	}
}

// RegisterMemberMCPServerRoutes mounts Mivo's built-in Go MCP Streamable HTTP /
// SSE server at /mcp using Member API Key Bearer authentication (ADR-0005),
// requiring no per-workspace static mcp_endpoints setup. Must be registered
// before the global Auth middleware.
func RegisterMemberMCPServerRoutes(
	r *gin.Engine,
	srv *mcpserver.Server,
	memberAPIKeyService interfaces.MemberAPIKeyService,
	spaceMemberService interfaces.SpaceMemberService,
	userService interfaces.UserService,
	tenantService interfaces.TenantService,
	memberService interfaces.TenantMemberService,
	cfg *config.Config,
) {
	if srv == nil || memberAPIKeyService == nil {
		return
	}
	srv.WithMemberAPIKeyService(memberAPIKeyService)
	if spaceMemberService != nil {
		srv.WithSpaceMemberService(spaceMemberService)
	}
	h := gin.WrapH(srv.MemberHandler())
	auth := middleware.MemberAPIKeyMCPAuth(memberAPIKeyService, userService, tenantService, memberService, cfg)
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		r.Handle(method, MemberMCPServerPath, auth, h)
	}
}
