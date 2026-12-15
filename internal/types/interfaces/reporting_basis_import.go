package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

// BasisImportService orchestrates ADR-0010 AI-planned, deterministic Reporting Basis
// spreadsheet imports (upload or ingested Document -> sniff & Line-1 de-identify ->
// Format Profile / Labeling Model plan -> deterministic preview -> apply to DB).
type BasisImportService interface {
	// CreateImportFromUpload persists an uploaded spreadsheet, creates a BasisImportJob,
	// and enqueues (or runs inline when no task enqueuer is configured) basis:analyze.
	CreateImportFromUpload(
		ctx context.Context,
		kbID, userID, fileName string,
		fileBytes []byte,
		target types.BasisImportTarget,
		systemCode types.ReportingSystemCode,
		versionLabel string,
	) (*types.BasisImportJob, error)

	// CreateImportFromKnowledge creates a BasisImportJob targeting an already-ingested
	// Document in kbID and enqueues (or runs inline when no task enqueuer is configured)
	// basis:analyze.
	CreateImportFromKnowledge(
		ctx context.Context,
		kbID, userID, knowledgeID string,
		target types.BasisImportTarget,
		systemCode types.ReportingSystemCode,
		versionLabel string,
	) (*types.BasisImportJob, error)

	// GetImportJob returns a BasisImportJob scoped to kbID.
	GetImportJob(ctx context.Context, kbID, jobID string) (*types.BasisImportJob, error)

	// ListImportJobs lists recent BasisImportJobs for kbID ordered by created_at DESC.
	ListImportJobs(ctx context.Context, kbID string, limit int) ([]*types.BasisImportJob, error)

	// UpdateImportPlan validates an edited ExtractionPlan and/or updated custom
	// de-identification terms, re-runs deterministic extraction and Standard Basis diffing,
	// and transitions the job back to awaiting_review.
	UpdateImportPlan(
		ctx context.Context,
		kbID, jobID string,
		req *types.UpdateBasisImportPlanRequest,
	) (*types.BasisImportJob, error)

	// ApplyImportJob persists a reviewed BasisImportJob into Standard Basis tables or
	// draft Bank Basis versions, and saves/updates the matched Format Profile.
	ApplyImportJob(
		ctx context.Context,
		kbID, jobID, userID string,
		req *types.ApplyBasisImportRequest,
	) (*types.BasisImportApplyResult, error)

	// AnalyzeImportJob executes the sniff -> Line-1 de-identify -> Format Profile /
	// Labeling Model plan -> deterministic preview pipeline for jobID.
	AnalyzeImportJob(ctx context.Context, jobID string) error

	// HandleBasisAnalyzeTask is the Asynq task handler for types.TypeBasisAnalyze.
	HandleBasisAnalyzeTask(ctx context.Context, t *asynq.Task) error
}
