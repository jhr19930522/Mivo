package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// ClauseRelationRepository persists directed Clause Relations for multi-hop
// regulatory graph expansion (GLOSSARY.md).
type ClauseRelationRepository interface {
	// ReplaceRelationsBySource atomically replaces active relations emitted by
	// extractor for srcKnowledgeID without disturbing other extractors or
	// resurrecting relations previously marked rejected.
	ReplaceRelationsBySource(
		ctx context.Context,
		srcKnowledgeID string,
		extractor types.ClauseRelationExtractor,
		relations []*types.ClauseRelation,
	) error

	// ListActiveRelationsFromSources returns active outgoing Clause Relations
	// whose (src_knowledge_id, src_clause_key) matches any entry in sources.
	ListActiveRelationsFromSources(ctx context.Context, sources []types.ClauseRef) ([]*types.ClauseRelation, error)

	// ListActiveRelationsByKnowledge returns active Clause Relations where
	// either src_knowledge_id or dst_knowledge_id matches knowledgeID.
	ListActiveRelationsByKnowledge(ctx context.Context, knowledgeID string) ([]*types.ClauseRelation, error)

	// UpdateRelationState transitions a Clause Relation between active and rejected.
	UpdateRelationState(ctx context.Context, id string, state types.ClauseRelationState) error
}

// TrainingRepository persists Citation Corrections, reranker Training Samples,
// local-only Golden Dataset items, Training Exports, and Model Versions
// (GLOSSARY.md, ADR-0007, ADR-0008).
type TrainingRepository interface {
	// Citation Corrections
	CreateCitationCorrection(ctx context.Context, correction *types.CitationCorrection) error
	ListCitationCorrections(ctx context.Context, tenantID uint64, trapOnly bool, limit, offset int) ([]*types.CitationCorrection, error)

	// Training Samples
	CreateTrainingSample(ctx context.Context, sample *types.TrainingSample) error
	UpdateTrainingSampleNegatives(ctx context.Context, id string, negatives types.TrainingNegativeList) error
	ListTrainingSamples(ctx context.Context, filter types.TrainingSampleFilter) ([]*types.TrainingSample, int64, error)
	UpdateTrainingSampleState(ctx context.Context, id string, state types.TrainingSampleState, actorID string) error
	GetTrainingSample(ctx context.Context, id string) (*types.TrainingSample, error)
	// ListActiveSamplesForExport returns ONLY active training_samples (never Golden Dataset rows).
	ListActiveSamplesForExport(ctx context.Context) ([]*types.TrainingSample, error)
	MarkSamplesExported(ctx context.Context, sampleIDs []string, exportID string) error
	TrainingSampleStats(ctx context.Context) (*types.TrainingSampleStats, error)

	// Golden Dataset (local evaluation only; never exported)
	CreateGoldenItem(ctx context.Context, item *types.GoldenItem) error
	GetGoldenItem(ctx context.Context, id string) (*types.GoldenItem, error)
	UpdateGoldenItem(ctx context.Context, item *types.GoldenItem) error
	SoftDeleteGoldenItem(ctx context.Context, id string) error
	ListGoldenItems(ctx context.Context, trapOnly bool) ([]*types.GoldenItem, error)

	// Training Exports
	CreateTrainingExport(ctx context.Context, export *types.TrainingExport) error
	GetTrainingExport(ctx context.Context, id string) (*types.TrainingExport, error)
	ListTrainingExports(ctx context.Context, limit int) ([]*types.TrainingExport, error)

	// Model Versions
	CreateModelVersion(ctx context.Context, mv *types.ModelVersion) error
	GetModelVersion(ctx context.Context, id string) (*types.ModelVersion, error)
	GetModelVersionByTag(ctx context.Context, version string) (*types.ModelVersion, error)
	GetActiveModelVersion(ctx context.Context, role types.ModelRole) (*types.ModelVersion, error)
	ListModelVersions(ctx context.Context, role types.ModelRole) ([]*types.ModelVersion, error)
	UpdateModelVersionEval(ctx context.Context, id string, state types.ModelVersionState, report *types.ModelEvalReport) error
	// ActivateModelVersion transactionally retires the currently active version for role
	// and activates id with activated_at set to now.
	ActivateModelVersion(ctx context.Context, role types.ModelRole, id string) error
}
