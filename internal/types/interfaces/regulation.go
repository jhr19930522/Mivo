package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// RegulationRepository persists regulatory Clauses, Document regulatory
// metadata, Effectiveness Status transitions, and Supersede Candidates.
type RegulationRepository interface {
	// UpsertClauses atomically reconciles the Clauses for knowledgeID inside a
	// transaction: existing (knowledge_id, clause_key) rows preserve their ID
	// (including restoring previously soft-deleted keys), new keys are inserted,
	// and active keys omitted from clauses are soft-deleted.
	UpsertClauses(ctx context.Context, knowledgeID string, clauses []*types.RegulationClause) error

	// ListClausesByKnowledge returns all active Clauses for knowledgeID ordered
	// by ordinal ascending.
	ListClausesByKnowledge(ctx context.Context, knowledgeID string) ([]*types.RegulationClause, error)

	// GetClauseByKey returns a single active Clause matching (knowledgeID, clauseKey).
	GetClauseByKey(ctx context.Context, knowledgeID, clauseKey string) (*types.RegulationClause, error)

	// UpdateClauseEnrichment updates scenario_tags, plain_interpretation, and
	// enrich_status on an active RegulationClause matched by (knowledgeID, clauseKey).
	UpdateClauseEnrichment(ctx context.Context, knowledgeID, clauseKey string, scenarioTags []string, plainInterpretation, enrichStatus string) error

	// ListUnenrichedClauses returns active Clauses for knowledgeID whose
	// enrich_status is not 'completed', ordered by ordinal ascending.
	ListUnenrichedClauses(ctx context.Context, knowledgeID string) ([]*types.RegulationClause, error)

	// ListExcludedKnowledgeIDs returns active Document IDs within kbIDs whose
	// Effectiveness Status should be excluded from retrieval. Documents with a
	// NULL Effectiveness Status are never excluded.
	ListExcludedKnowledgeIDs(ctx context.Context, kbIDs []string, includeRepealed, includeNotYetEffective bool) ([]string, error)

	// FilterKnowledgeIDsByRegulationMeta returns active Document IDs within kbIDs
	// satisfying the explicit metadata filters in filter (doc_numbers,
	// effective_from, effective_to, business_lines).
	FilterKnowledgeIDsByRegulationMeta(ctx context.Context, kbIDs []string, filter *types.RegulationFilter) ([]string, error)

	// UpdateKnowledgeRegulationMeta updates whitelisted regulatory metadata
	// columns on a Document row without touching unrelated columns.
	UpdateKnowledgeRegulationMeta(ctx context.Context, knowledgeID string, fields map[string]any) error

	// TransitionDueNotYetEffective promotes non-manual Documents with
	// effectiveness_status = 'not_yet_effective' and effective_date <= today to
	// 'effective' with effectiveness_source = 'date_rule'. Returns rows updated.
	TransitionDueNotYetEffective(ctx context.Context, today time.Time) (int64, error)

	// UpsertSupersedeCandidate inserts or updates a Supersede Candidate keyed by
	// the unordered pair {new_knowledge_id, old_knowledge_id}: preserves ID and
	// any prior human resolution on conflict, and flips a reversed pending row
	// in-place when newer effective_date metadata refines orientation.
	UpsertSupersedeCandidate(ctx context.Context, candidate *types.SupersedeCandidate) error

	// OrientSupersedeCandidate idempotently ensures candidate id stores
	// (newKnowledgeID, oldKnowledgeID), where both IDs must equal the candidate's
	// existing pair. Pending rows may flip in-place (pruning any redundant
	// reverse pending duplicate); already-resolved rows cannot be flipped.
	OrientSupersedeCandidate(ctx context.Context, id, newKnowledgeID, oldKnowledgeID string) (*types.SupersedeCandidate, error)

	// ListSupersedeCandidatesByKB lists Supersede Candidates in kbID. When state
	// is empty, candidates in all states are returned.
	ListSupersedeCandidatesByKB(ctx context.Context, kbID string, state types.SupersedeState) ([]*types.SupersedeCandidate, error)

	// GetSupersedeCandidate fetches a single Supersede Candidate by ID.
	GetSupersedeCandidate(ctx context.Context, id string) (*types.SupersedeCandidate, error)

	// ResolveSupersedeCandidate records a Member's resolution decision on a
	// Supersede Candidate.
	ResolveSupersedeCandidate(ctx context.Context, id string, state types.SupersedeState, resolvedBy string) error
}

// RegulationService exposes authorized regulatory compliance operations for
// REST handlers: metadata editing, Supersede Candidate listing & resolution,
// and Clause detail retrieval.
type RegulationService interface {
	UpdateKnowledgeRegulationMetadata(ctx context.Context, knowledgeID string, patch *types.RegulationMetadataUpdate) (*types.Knowledge, error)
	ListSupersedeCandidates(ctx context.Context, kbID string, state types.SupersedeState) ([]*types.SupersedeCandidate, error)
	ResolveSupersedeCandidate(ctx context.Context, candidateID string, action types.SupersedeAction, oldKnowledgeID string) (*types.SupersedeCandidate, error)
	GetRegulationClause(ctx context.Context, knowledgeID, clauseKey string) (*types.RegulationClauseDetail, error)
}
