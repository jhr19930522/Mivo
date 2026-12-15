package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterReportingBasisRoutes mounts Mivo's Regulatory Reporting Basis REST
// endpoints under /api/v1/knowledge-bases/:id/basis/*. All routes stay
// JWT-session-only (registered directly on r, never on g.apiKeyGroup) so
// Member API Keys remain strictly limited to the external retrieval allowlist
// (ADR-0005). Per-endpoint Space Role permissions (Viewer / Contributor /
// Editor) and Q-C Standard Basis readability checks are enforced fail-closed
// inside ReportingBasisHandler.
func RegisterReportingBasisRoutes(
	r *gin.RouterGroup,
	basisHandler *handler.ReportingBasisHandler,
	g *rbacGuards,
) {
	if basisHandler == nil {
		return
	}

	basis := r.Group("/knowledge-bases/:id/basis", g.Viewer())
	{
		// Read & search endpoints (Viewer+)
		basis.GET("/tree", basisHandler.GetTree)
		basis.GET("/tables/:tableId", basisHandler.GetTableMatrix)
		basis.GET("/tables/:tableId/versions", basisHandler.ListTableVersions)
		basis.GET("/tables/:tableId/export", basisHandler.ExportTableWide)
		basis.GET("/export", basisHandler.ExportTablesWide)
		basis.GET("/search", basisHandler.Search)
		basis.GET("/document-summaries", basisHandler.GetDocumentSummaries)

		// Draft authoring endpoints (Contributor+)
		basis.POST("/tables/:tableId/drafts", basisHandler.CreateDraft)
		basis.PUT("/drafts/:bbId/segments", basisHandler.UpsertSegment)
		basis.PUT("/drafts/:bbId/segments/:segId", basisHandler.UpsertSegment)
		basis.DELETE("/drafts/:bbId/segments/:segId", basisHandler.DeleteSegment)
		basis.PUT("/drafts/:bbId/mappings", basisHandler.UpsertMapping)
		basis.PUT("/drafts/:bbId/mappings/:mapId", basisHandler.UpsertMapping)

		// Publish endpoint (Editor+)
		basis.POST("/drafts/:bbId/publish", basisHandler.PublishDraft)

		// Import wizard endpoints (Viewer+ read; Contributor+ create/plan/bank-apply; Editor+ standard-apply)
		basis.POST("/imports", basisHandler.CreateImport)
		basis.GET("/imports", basisHandler.ListImports)
		basis.GET("/imports/:jobId", basisHandler.GetImportJob)
		basis.POST("/imports/:jobId/plan", basisHandler.UpdateImportPlan)
		basis.POST("/imports/:jobId/apply", basisHandler.ApplyImportJob)
	}
}
