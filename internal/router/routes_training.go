package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterTrainingRoutes mounts Mivo's Wave 2.6 Citation Correction and
// Wave 2.7/2.10 System Admin reranker training, Golden Dataset, export/import,
// gatekeeper evaluation, and hot-reload routes.
//
// Security boundaries:
//   - All routes are mounted directly on r (NEVER via g.apiKeyGroup), keeping
//     Member API Keys fail-closed denied (ADR-0005).
//   - POST /api/v1/citation-corrections requires an authenticated JWT Member
//     session (g.Viewer() floor) plus fail-closed Space Editor+ (and Viewer+ on
//     correct document's Space) enforced inside TrainingService via access.ResolveKB.
//   - All /api/v1/training/* endpoints are strictly gated behind g.SystemAdmin().
func RegisterTrainingRoutes(r *gin.RouterGroup, trainingHandler *handler.TrainingHandler, g *rbacGuards) {
	if trainingHandler == nil {
		return
	}

	// Wave 2.6 Citation Correction (JWT Member + Space Editor+ enforced in service).
	r.POST("/citation-corrections", g.Viewer(), trainingHandler.CreateCitationCorrection)

	// Wave 2.7 & 2.10 System Admin Training & Models Console.
	training := r.Group("/training", g.SystemAdmin())
	{
		training.GET("/config", trainingHandler.GetTrainingConfig)
		training.PUT("/config", trainingHandler.UpdateTrainingConfig)

		training.POST("/synthesize", trainingHandler.TriggerSynthesize)

		training.GET("/samples", trainingHandler.ListTrainingSamples)
		training.PATCH("/samples/:id", trainingHandler.UpdateTrainingSampleState)

		training.GET("/golden-items", trainingHandler.ListGoldenItems)
		training.POST("/golden-items", trainingHandler.CreateGoldenItem)
		training.PUT("/golden-items/:id", trainingHandler.UpdateGoldenItem)
		training.DELETE("/golden-items/:id", trainingHandler.DeleteGoldenItem)

		training.GET("/exports", trainingHandler.ListTrainingExports)
		training.POST("/exports", trainingHandler.CreateTrainingExport)
		training.GET("/exports/:id/download", trainingHandler.DownloadTrainingExport)

		training.GET("/models", trainingHandler.ListModelVersions)
		training.POST("/models", trainingHandler.ImportModelVersion)
		training.POST("/models/:id/evaluate", trainingHandler.EvaluateModelVersion)
		training.POST("/models/:id/activate", trainingHandler.ActivateModelVersion)
		training.POST("/models/:id/rollback", trainingHandler.RollbackModelVersion)
	}
}
