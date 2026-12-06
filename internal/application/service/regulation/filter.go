package regulation

import (
	"context"
	"fmt"
	"strings"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const filterDateLayout = "2006-01-02"

// ValidateFilter checks that optional calendar date bounds in filter use the
// canonical YYYY-MM-DD layout. Nil or empty bounds are valid.
func ValidateFilter(filter *types.RegulationFilter) error {
	if filter == nil {
		return nil
	}
	if from := strings.TrimSpace(filter.EffectiveFrom); from != "" {
		if _, err := time.Parse(filterDateLayout, from); err != nil {
			return apperrors.NewBadRequestError(
				fmt.Sprintf("invalid regulation_filter.effective_from %q: expected YYYY-MM-DD", from),
			)
		}
	}
	if to := strings.TrimSpace(filter.EffectiveTo); to != "" {
		if _, err := time.Parse(filterDateLayout, to); err != nil {
			return apperrors.NewBadRequestError(
				fmt.Sprintf("invalid regulation_filter.effective_to %q: expected YYYY-MM-DD", to),
			)
		}
	}
	return nil
}

// ResolveSearchFilter applies regulatory Effectiveness Status hard exclusion
// and optional metadata narrowing (doc_numbers, effective_from, effective_to,
// business_lines) to params before embedding, fan-out, and ranking.
//
// Behaviour:
//   - Documents with NULL effectiveness_status are never excluded.
//   - By default (RegulationFilter == nil or IncludeRepealed/IncludeNotYetEffective
//     false), Repealed and Not Yet Effective Documents are fetched via regRepo
//     and merged into effective.ExcludeKnowledgeIDs (deduplicated).
//   - When RegulationFilter.HasExplicitFilters() is true, matching Document IDs
//     are resolved from regRepo and intersected with any caller-supplied
//     params.KnowledgeIDs without enforcing the 20-ID agent limit.
//   - If an explicit metadata filter matches 0 Documents, or its intersection
//     with KnowledgeIDs (or subtraction of excluded IDs from an explicit
//     KnowledgeIDs whitelist) is empty, emptyResult is true so callers must
//     short-circuit and return an empty result slice instead of searching
//     unfiltered.
//   - Nil regRepo is tolerated safely (returns params unchanged) so unit tests
//     that construct services without a regulation repository keep working.
func ResolveSearchFilter(
	ctx context.Context,
	regRepo interfaces.RegulationRepository,
	kbIDs []string,
	params types.SearchParams,
) (effective types.SearchParams, emptyResult bool, err error) {
	effective = params
	if err := ValidateFilter(params.RegulationFilter); err != nil {
		return params, false, err
	}
	if regRepo == nil || len(kbIDs) == 0 {
		return effective, false, nil
	}

	includeRepealed := params.RegulationFilter != nil && params.RegulationFilter.IncludeRepealed
	includeNotYetEffective := params.RegulationFilter != nil && params.RegulationFilter.IncludeNotYetEffective

	var excludedByStatus []string
	if !includeRepealed || !includeNotYetEffective {
		excludedByStatus, err = regRepo.ListExcludedKnowledgeIDs(
			ctx,
			kbIDs,
			includeRepealed,
			includeNotYetEffective,
		)
		if err != nil {
			return params, false, fmt.Errorf("list excluded regulation knowledge IDs: %w", err)
		}
	}

	effective.ExcludeKnowledgeIDs = mergeUniqueNonEmpty(params.ExcludeKnowledgeIDs, excludedByStatus)

	if params.RegulationFilter != nil && params.RegulationFilter.HasExplicitFilters() {
		matchedIDs, err := regRepo.FilterKnowledgeIDsByRegulationMeta(ctx, kbIDs, params.RegulationFilter)
		if err != nil {
			return params, false, fmt.Errorf("filter knowledge IDs by regulation metadata: %w", err)
		}
		matchedIDs = mergeUniqueNonEmpty(matchedIDs, nil)
		if len(matchedIDs) == 0 {
			return effective, true, nil
		}

		if len(params.KnowledgeIDs) > 0 {
			intersected := intersectUniqueNonEmpty(params.KnowledgeIDs, matchedIDs)
			if len(intersected) == 0 {
				return effective, true, nil
			}
			effective.KnowledgeIDs = intersected
		} else {
			effective.KnowledgeIDs = matchedIDs
		}
	} else if len(params.KnowledgeIDs) > 0 {
		effective.KnowledgeIDs = mergeUniqueNonEmpty(params.KnowledgeIDs, nil)
	}

	// When a concrete Document whitelist is active (either caller-provided or
	// produced by explicit metadata filtering), subtract excluded IDs upfront so
	// searches where every candidate is Repealed/Not Yet Effective short-circuit
	// cleanly before embedding or retriever fan-out.
	if len(effective.KnowledgeIDs) > 0 && len(effective.ExcludeKnowledgeIDs) > 0 {
		remaining := subtractStrings(effective.KnowledgeIDs, effective.ExcludeKnowledgeIDs)
		if len(remaining) == 0 {
			effective.KnowledgeIDs = nil
			return effective, true, nil
		}
		effective.KnowledgeIDs = remaining
	}

	return effective, false, nil
}

// KnowledgeMatchesFilter checks an already-loaded Knowledge row against the
// same default Effectiveness Status exclusion and optional explicit metadata
// narrowing rules used by ResolveSearchFilter.
func KnowledgeMatchesFilter(k *types.Knowledge, filter *types.RegulationFilter) bool {
	if k == nil {
		return false
	}

	includeRepealed := filter != nil && filter.IncludeRepealed
	includeNotYetEffective := filter != nil && filter.IncludeNotYetEffective
	if k.EffectivenessStatus != nil {
		switch *k.EffectivenessStatus {
		case types.EffectivenessRepealed:
			if !includeRepealed {
				return false
			}
		case types.EffectivenessNotYetEffective:
			if !includeNotYetEffective {
				return false
			}
		}
	}

	if filter == nil || !filter.HasExplicitFilters() {
		return true
	}

	docNumbers := cleanStrings(filter.DocNumbers)
	if len(docNumbers) > 0 {
		docNumLower := strings.ToLower(k.DocNumber)
		matched := false
		for _, dn := range docNumbers {
			if strings.Contains(docNumLower, strings.ToLower(dn)) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	if from := strings.TrimSpace(filter.EffectiveFrom); from != "" {
		if k.EffectiveDate == nil || k.EffectiveDate.UTC().Format(filterDateLayout) < from {
			return false
		}
	}
	if to := strings.TrimSpace(filter.EffectiveTo); to != "" {
		if k.EffectiveDate == nil || k.EffectiveDate.UTC().Format(filterDateLayout) > to {
			return false
		}
	}

	businessLines := cleanStrings(filter.BusinessLines)
	if len(businessLines) > 0 {
		lineSet := make(map[string]struct{}, len(k.BusinessLines))
		for _, bl := range k.BusinessLines {
			lineSet[bl] = struct{}{}
		}
		matched := false
		for _, want := range businessLines {
			if _, ok := lineSet[want]; ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	return true
}

// HydrateSearchResultClauseLabels batch-populates ClauseLabel on SearchResult
// entries (and any attached CitationSources) that carry a non-empty ClauseKey
// and an empty ClauseLabel. Queries regRepo at most once per unique KnowledgeID
// and degrades gracefully (logging a warning) on lookup errors.
func HydrateSearchResultClauseLabels(
	ctx context.Context,
	regRepo interfaces.RegulationRepository,
	results []*types.SearchResult,
) {
	if regRepo == nil || len(results) == 0 {
		return
	}

	var targets []*types.SearchResult
	docIDSet := make(map[string]struct{})
	docIDs := make([]string, 0)

	collect := func(r *types.SearchResult) {
		if r == nil || r.ClauseKey == "" || r.ClauseLabel != "" || r.KnowledgeID == "" {
			return
		}
		targets = append(targets, r)
		if _, seen := docIDSet[r.KnowledgeID]; !seen {
			docIDSet[r.KnowledgeID] = struct{}{}
			docIDs = append(docIDs, r.KnowledgeID)
		}
	}

	for _, r := range results {
		if r == nil {
			continue
		}
		collect(r)
		for _, src := range r.CitationSources {
			collect(src)
		}
	}

	if len(docIDs) == 0 {
		return
	}

	type clauseLookupKey struct {
		knowledgeID string
		clauseKey   string
	}
	labels := make(map[clauseLookupKey]string)
	for _, docID := range docIDs {
		clauses, err := regRepo.ListClausesByKnowledge(ctx, docID)
		if err != nil {
			logger.Warnf(ctx, "HydrateSearchResultClauseLabels: failed to list clauses for knowledge %s: %v", docID, err)
			continue
		}
		for _, c := range clauses {
			if c == nil || c.ClauseKey == "" || c.Label == "" {
				continue
			}
			labels[clauseLookupKey{knowledgeID: docID, clauseKey: c.ClauseKey}] = c.Label
		}
	}

	for _, r := range targets {
		if label, ok := labels[clauseLookupKey{knowledgeID: r.KnowledgeID, clauseKey: r.ClauseKey}]; ok {
			r.ClauseLabel = label
		}
	}
}

func cleanStrings(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func mergeUniqueNonEmpty(first, second []string) []string {
	total := len(first) + len(second)
	if total == 0 {
		return nil
	}
	seen := make(map[string]struct{}, total)
	out := make([]string, 0, total)
	for _, list := range [][]string{first, second} {
		for _, item := range list {
			id := strings.TrimSpace(item)
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func intersectUniqueNonEmpty(left, right []string) []string {
	if len(left) == 0 || len(right) == 0 {
		return nil
	}
	rightSet := make(map[string]struct{}, len(right))
	for _, item := range right {
		if id := strings.TrimSpace(item); id != "" {
			rightSet[id] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(left))
	out := make([]string, 0, len(left))
	for _, item := range left {
		id := strings.TrimSpace(item)
		if id == "" {
			continue
		}
		if _, inRight := rightSet[id]; !inRight {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func subtractStrings(items, exclude []string) []string {
	if len(items) == 0 {
		return nil
	}
	if len(exclude) == 0 {
		return items
	}
	excludeSet := make(map[string]struct{}, len(exclude))
	for _, id := range exclude {
		excludeSet[id] = struct{}{}
	}
	out := make([]string, 0, len(items))
	for _, id := range items {
		if _, excluded := excludeSet[id]; excluded {
			continue
		}
		out = append(out, id)
	}
	return out
}
