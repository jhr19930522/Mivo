// Package regulation implements Mivo's Regulatory Compliance domain services:
// Clause persistence on parse/re-parse, deterministic + optional LLM metadata
// extraction, daily Effectiveness Status transitions, Supersede Candidate
// detection and resolution, and authorized REST service methods.
package regulation

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// BuildDocumentTitle resolves the regulation document title used to anchor
// StrategyRegulation breadcrumbs, preferring knowledge.Title and falling back
// to FileName with its extension stripped.
func BuildDocumentTitle(title, fileName string) string {
	if trimmed := strings.TrimSpace(title); trimmed != "" {
		return trimmed
	}
	base := strings.TrimSpace(filepath.Base(strings.TrimSpace(fileName)))
	if base == "" || base == "." || base == "/" || base == `\` {
		return ""
	}
	if ext := filepath.Ext(base); ext != "" && len(ext) < len(base) {
		return strings.TrimSpace(strings.TrimSuffix(base, ext))
	}
	return base
}

// BuildClauses converts chunker.ExtractRegulationClauses output into
// persistable RegulationClause entities scoped to knowledge.
// Returns nil when knowledge is nil or chunks contain no regulation clauses.
func BuildClauses(knowledge *types.Knowledge, chunks []chunker.Chunk) []*types.RegulationClause {
	if knowledge == nil || strings.TrimSpace(knowledge.ID) == "" || len(chunks) == 0 {
		return nil
	}
	specs := chunker.ExtractRegulationClauses(chunks)
	if len(specs) == 0 {
		return nil
	}
	clauses := make([]*types.RegulationClause, 0, len(specs))
	for _, spec := range specs {
		clauses = append(clauses, &types.RegulationClause{
			TenantID:        knowledge.TenantID,
			KnowledgeBaseID: knowledge.KnowledgeBaseID,
			KnowledgeID:     knowledge.ID,
			ClauseKey:       spec.ClauseKey,
			Label:           spec.Label,
			Breadcrumb:      spec.Breadcrumb,
			Ordinal:         spec.Ordinal,
			ContentHash:     spec.ContentHash,
			ScenarioTags:    types.StringSliceJSON{},
			EnrichStatus:    types.RegulationClauseEnrichNone,
		})
	}
	return clauses
}

// SyncDocumentClauses extracts structural regulation Clauses from chunks and
// persists them via regRepo.UpsertClauses.
//
// It gracefully no-ops (returning 0, nil) when regRepo is nil, knowledge is
// nil/empty, or no regulation Clauses were extracted from chunks.
func SyncDocumentClauses(
	ctx context.Context,
	regRepo interfaces.RegulationRepository,
	knowledge *types.Knowledge,
	chunks []chunker.Chunk,
) (int, error) {
	if regRepo == nil || knowledge == nil || strings.TrimSpace(knowledge.ID) == "" {
		return 0, nil
	}
	clauses := BuildClauses(knowledge, chunks)
	if len(clauses) == 0 {
		return 0, nil
	}
	if err := regRepo.UpsertClauses(ctx, knowledge.ID, clauses); err != nil {
		return 0, err
	}
	return len(clauses), nil
}

// ParsedChunksToChunkerChunks projects persisted-pipeline ParsedChunks back
// into chunker.Chunks so SyncDocumentClauses can reuse ExtractRegulationClauses
// without duplicating chunker output across ProcessChunksOptions.
func ParsedChunksToChunkerChunks(chunks []types.ParsedChunk) []chunker.Chunk {
	if len(chunks) == 0 {
		return nil
	}
	out := make([]chunker.Chunk, 0, len(chunks))
	for _, c := range chunks {
		if strings.TrimSpace(c.ClauseKey) == "" {
			continue
		}
		out = append(out, chunker.Chunk{
			Content:       c.Content,
			ContextHeader: c.ContextHeader,
			ClauseKey:     c.ClauseKey,
			ClauseLabel:   c.ClauseLabel,
			Seq:           c.Seq,
			Start:         c.Start,
			End:           c.End,
		})
	}
	return out
}
