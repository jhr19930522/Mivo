package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterRegulationRoutes mounts Mivo's Wave 1 Regulatory Compliance REST
// endpoints. All four routes stay JWT-session-only (registered directly on r,
// not via g.apiKeyGroup) so Member API Keys remain strictly limited to the
// Phase 1 read-only external retrieval allowlist (ADR-0005).
func RegisterRegulationRoutes(r *gin.RouterGroup, regulationHandler *handler.RegulationHandler, g *rbacGuards) {
	if regulationHandler == nil {
		return
	}

	// Document regulatory metadata PATCH: Space Admin / Editor any doc,
	// Contributor own doc only, Viewer 403.
	r.PATCH(
		"/knowledge/:id/regulation-metadata",
		g.withSpaceDocumentMutate(
			"id",
			regulationHandler.UpdateKnowledgeRegulationMetadata,
			g.OwnedKnowledgeKBOrAdmin(),
			g.KBAccessWriteFromKnowledgeIDParam("id"),
		)...,
	)

	// Clause detail lookup: Viewer+ on owning Space.
	r.GET(
		"/knowledge/:id/clauses/:clause_key",
		g.Viewer(),
		g.KBAccessReadFromKnowledgeIDParam("id"),
		regulationHandler.GetRegulationClause,
	)

	// Space Supersede Candidates listing: Viewer+ on target Space.
	r.GET(
		"/knowledge-bases/:id/supersede-candidates",
		g.Viewer(),
		g.KBAccessRead("id"),
		regulationHandler.ListSupersedeCandidates,
	)

	// Supersede Candidate resolution: Editor+ ONLY on candidate's Space
	// (enforced fail-closed inside RegulationService via access.ResolveKB +
	// SpaceRole.HasPermission(SpaceRoleEditor); Viewer and Contributor get 403).
	r.POST(
		"/supersede-candidates/:id/resolve",
		g.Viewer(),
		regulationHandler.ResolveSupersedeCandidate,
	)
}
