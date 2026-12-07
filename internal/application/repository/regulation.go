package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	// ErrRegulationClauseNotFound indicates no active RegulationClause matched the lookup.
	ErrRegulationClauseNotFound = fmt.Errorf("regulation clause not found: %w", gorm.ErrRecordNotFound)
	// ErrSupersedeCandidateNotFound indicates no SupersedeCandidate matched the lookup.
	ErrSupersedeCandidateNotFound = fmt.Errorf("supersede candidate not found: %w", gorm.ErrRecordNotFound)
	// ErrSupersedeCandidateAlreadyResolved indicates a resolved candidate cannot be flipped.
	ErrSupersedeCandidateAlreadyResolved = errors.New("supersede candidate is already resolved and cannot be swapped")
	// ErrSupersedeCandidateConflict indicates flipping would collide with an already-resolved reverse row.
	ErrSupersedeCandidateConflict = errors.New("reverse supersede candidate pair is already resolved")
	// ErrSupersedeCandidateMemberMismatch indicates requested IDs do not match the candidate pair.
	ErrSupersedeCandidateMemberMismatch = errors.New("requested documents do not match supersede candidate pair")
)

const regulationDateLayout = "2006-01-02"

type regulationRepository struct {
	db *gorm.DB
}

// NewRegulationRepository constructs a GORM-backed RegulationRepository.
func NewRegulationRepository(db *gorm.DB) interfaces.RegulationRepository {
	return &regulationRepository{db: db}
}

func isPostgresDB(db *gorm.DB) bool {
	return db != nil && db.Dialector != nil && db.Dialector.Name() == "postgres"
}

func (r *regulationRepository) isPostgres() bool {
	return isPostgresDB(r.db)
}

// applyBusinessLinesFilter narrows query to Knowledge rows whose business_lines
// JSON array contains ANY of the requested business lines (OR semantics).
// Uses PostgreSQL JSONB containment (@>) on Postgres and json_each() on SQLite.
func applyBusinessLinesFilter(query *gorm.DB, businessLines []string) *gorm.DB {
	cleaned := cleanNonEmptyStrings(businessLines)
	if len(cleaned) == 0 {
		return query
	}
	if isPostgresDB(query) {
		conds := make([]string, 0, len(cleaned))
		args := make([]any, 0, len(cleaned))
		for _, bl := range cleaned {
			encoded, _ := json.Marshal([]string{bl})
			conds = append(conds, "business_lines @> ?::jsonb")
			args = append(args, string(encoded))
		}
		return query.Where("("+strings.Join(conds, " OR ")+")", args...)
	}
	return query.Where(
		"knowledges.business_lines IS NOT NULL AND json_valid(CAST(knowledges.business_lines AS TEXT)) AND EXISTS (SELECT 1 FROM json_each(CAST(knowledges.business_lines AS TEXT)) WHERE json_each.value IN ?)",
		cleaned,
	)
}

func (r *regulationRepository) UpsertClauses(
	ctx context.Context,
	knowledgeID string,
	clauses []*types.RegulationClause,
) error {
	knowledgeID = strings.TrimSpace(knowledgeID)
	if knowledgeID == "" {
		return errors.New("knowledge_id is required")
	}

	// Deduplicate incoming clauses by clause_key (last-write wins) and validate.
	deduped := make([]*types.RegulationClause, 0, len(clauses))
	indexByKey := make(map[string]int, len(clauses))
	for _, c := range clauses {
		if c == nil {
			continue
		}
		key := strings.TrimSpace(c.ClauseKey)
		if key == "" {
			return errors.New("clause_key is required for every regulation clause")
		}
		c.ClauseKey = key
		c.KnowledgeID = knowledgeID
		if idx, dup := indexByKey[key]; dup {
			deduped[idx] = c
		} else {
			indexByKey[key] = len(deduped)
			deduped = append(deduped, c)
		}
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing []*types.RegulationClause
		if err := tx.Unscoped().
			Where("knowledge_id = ?", knowledgeID).
			Find(&existing).Error; err != nil {
			return err
		}

		existingByKey := make(map[string]*types.RegulationClause, len(existing))
		for _, row := range existing {
			existingByKey[row.ClauseKey] = row
		}

		now := time.Now().UTC()
		incomingKeys := make(map[string]bool, len(deduped))

		for _, c := range deduped {
			incomingKeys[c.ClauseKey] = true

			if prev, exists := existingByKey[c.ClauseKey]; exists {
				c.ID = prev.ID
				tenantID := c.TenantID
				if tenantID == 0 {
					tenantID = prev.TenantID
				}
				kbID := c.KnowledgeBaseID
				if kbID == "" {
					kbID = prev.KnowledgeBaseID
				}

				scenarioTags := c.ScenarioTags
				plainInterp := c.PlainInterpretation
				enrichStatus := c.EnrichStatus
				hasExplicitEnrich := len(scenarioTags) > 0 ||
					plainInterp != "" ||
					(enrichStatus != "" && enrichStatus != types.RegulationClauseEnrichNone)

				if !hasExplicitEnrich && prev.ContentHash == c.ContentHash {
					// Preserve prior enrichment across re-parse when clause content is unchanged.
					scenarioTags = prev.ScenarioTags
					plainInterp = prev.PlainInterpretation
					enrichStatus = prev.EnrichStatus
				}
				if scenarioTags == nil {
					scenarioTags = types.StringSliceJSON{}
				}
				if enrichStatus == "" {
					enrichStatus = types.RegulationClauseEnrichNone
				}

				updates := map[string]any{
					"tenant_id":            tenantID,
					"knowledge_base_id":    kbID,
					"label":                c.Label,
					"breadcrumb":           c.Breadcrumb,
					"ordinal":              c.Ordinal,
					"content_hash":         c.ContentHash,
					"scenario_tags":        scenarioTags,
					"plain_interpretation": plainInterp,
					"enrich_status":        enrichStatus,
					"updated_at":           now,
					"deleted_at":           nil,
				}
				if err := tx.Unscoped().
					Model(&types.RegulationClause{}).
					Where("id = ?", prev.ID).
					Updates(updates).Error; err != nil {
					return err
				}
				continue
			}

			if c.ID == "" {
				c.ID = uuid.NewString()
			}
			if c.EnrichStatus == "" {
				c.EnrichStatus = types.RegulationClauseEnrichNone
			}
			if c.ScenarioTags == nil {
				c.ScenarioTags = types.StringSliceJSON{}
			}
			if c.CreatedAt.IsZero() {
				c.CreatedAt = now
			}
			c.UpdatedAt = now
			if err := tx.Create(c).Error; err != nil {
				return err
			}
		}

		obsoleteIDs := make([]string, 0)
		for _, row := range existing {
			if !row.DeletedAt.Valid && !incomingKeys[row.ClauseKey] {
				obsoleteIDs = append(obsoleteIDs, row.ID)
			}
		}
		if len(obsoleteIDs) > 0 {
			if err := tx.Where("id IN ?", obsoleteIDs).Delete(&types.RegulationClause{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *regulationRepository) ListClausesByKnowledge(
	ctx context.Context,
	knowledgeID string,
) ([]*types.RegulationClause, error) {
	var clauses []*types.RegulationClause
	err := r.db.WithContext(ctx).
		Where("knowledge_id = ?", knowledgeID).
		Order("ordinal ASC, clause_key ASC").
		Find(&clauses).Error
	if err != nil {
		return nil, err
	}
	return clauses, nil
}

func (r *regulationRepository) GetClauseByKey(
	ctx context.Context,
	knowledgeID, clauseKey string,
) (*types.RegulationClause, error) {
	var clause types.RegulationClause
	err := r.db.WithContext(ctx).
		Where("knowledge_id = ? AND clause_key = ?", knowledgeID, clauseKey).
		First(&clause).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrRegulationClauseNotFound
	}
	if err != nil {
		return nil, err
	}
	return &clause, nil
}

func (r *regulationRepository) UpdateClauseEnrichment(
	ctx context.Context,
	knowledgeID, clauseKey string,
	scenarioTags []string,
	plainInterpretation, enrichStatus string,
) error {
	knowledgeID = strings.TrimSpace(knowledgeID)
	clauseKey = strings.TrimSpace(clauseKey)
	if knowledgeID == "" || clauseKey == "" {
		return errors.New("knowledge_id and clause_key are required")
	}
	enrichStatus = strings.TrimSpace(enrichStatus)
	if !types.IsValidRegulationClauseEnrichStatus(enrichStatus) {
		return fmt.Errorf("invalid clause enrich_status %q", enrichStatus)
	}

	cleanedTags := types.StringSliceJSON(cleanNonEmptyStrings(scenarioTags))
	res := r.db.WithContext(ctx).
		Model(&types.RegulationClause{}).
		Where("knowledge_id = ? AND clause_key = ?", knowledgeID, clauseKey).
		Updates(map[string]any{
			"scenario_tags":        cleanedTags,
			"plain_interpretation": strings.TrimSpace(plainInterpretation),
			"enrich_status":        enrichStatus,
			"updated_at":           time.Now().UTC(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrRegulationClauseNotFound
	}
	return nil
}

func (r *regulationRepository) ListUnenrichedClauses(
	ctx context.Context,
	knowledgeID string,
) ([]*types.RegulationClause, error) {
	knowledgeID = strings.TrimSpace(knowledgeID)
	if knowledgeID == "" {
		return nil, errors.New("knowledge_id is required")
	}
	var clauses []*types.RegulationClause
	err := r.db.WithContext(ctx).
		Where("knowledge_id = ? AND enrich_status <> ?", knowledgeID, types.RegulationClauseEnrichCompleted).
		Order("ordinal ASC, clause_key ASC").
		Find(&clauses).Error
	if err != nil {
		return nil, err
	}
	return clauses, nil
}

func (r *regulationRepository) ListExcludedKnowledgeIDs(
	ctx context.Context,
	kbIDs []string,
	includeRepealed, includeNotYetEffective bool,
) ([]string, error) {
	if len(kbIDs) == 0 {
		return []string{}, nil
	}

	excludedStatuses := make([]types.EffectivenessStatus, 0, 2)
	if !includeRepealed {
		excludedStatuses = append(excludedStatuses, types.EffectivenessRepealed)
	}
	if !includeNotYetEffective {
		excludedStatuses = append(excludedStatuses, types.EffectivenessNotYetEffective)
	}
	if len(excludedStatuses) == 0 {
		return []string{}, nil
	}

	var ids []string
	err := r.db.WithContext(ctx).
		Model(&types.Knowledge{}).
		Where("knowledge_base_id IN ? AND effectiveness_status IN ?", kbIDs, excludedStatuses).
		Order("id ASC").
		Pluck("id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *regulationRepository) FilterKnowledgeIDsByRegulationMeta(
	ctx context.Context,
	kbIDs []string,
	filter *types.RegulationFilter,
) ([]string, error) {
	if len(kbIDs) == 0 {
		return []string{}, nil
	}

	query := r.db.WithContext(ctx).
		Model(&types.Knowledge{}).
		Where("knowledge_base_id IN ?", kbIDs)

	if filter != nil {
		// 1. DocNumbers: case-insensitive substring OR match (pg_trgm on Postgres).
		docNumbers := cleanNonEmptyStrings(filter.DocNumbers)
		if len(docNumbers) > 0 {
			conds := make([]string, 0, len(docNumbers))
			args := make([]any, 0, len(docNumbers)*2)
			if r.isPostgres() {
				for _, dn := range docNumbers {
					conds = append(conds, "doc_number ILIKE ? ESCAPE ?")
					args = append(args, "%"+escapeLikeKeyword(dn)+"%", likeEscapeChar)
				}
			} else {
				for _, dn := range docNumbers {
					conds = append(conds, "LOWER(doc_number) LIKE ? ESCAPE ?")
					args = append(args, "%"+strings.ToLower(escapeLikeKeyword(dn))+"%", likeEscapeChar)
				}
			}
			query = query.Where("("+strings.Join(conds, " OR ")+")", args...)
		}

		// 2. EffectiveFrom / EffectiveTo inclusive calendar date bounds.
		if from := strings.TrimSpace(filter.EffectiveFrom); from != "" {
			if _, err := time.Parse(regulationDateLayout, from); err != nil {
				return nil, fmt.Errorf("invalid effective_from %q (expected YYYY-MM-DD): %w", from, err)
			}
			if r.isPostgres() {
				query = query.Where("effective_date IS NOT NULL AND effective_date >= ?", from)
			} else {
				query = query.Where("effective_date IS NOT NULL AND substr(CAST(effective_date AS TEXT), 1, 10) >= ?", from)
			}
		}
		if to := strings.TrimSpace(filter.EffectiveTo); to != "" {
			if _, err := time.Parse(regulationDateLayout, to); err != nil {
				return nil, fmt.Errorf("invalid effective_to %q (expected YYYY-MM-DD): %w", to, err)
			}
			if r.isPostgres() {
				query = query.Where("effective_date IS NOT NULL AND effective_date <= ?", to)
			} else {
				query = query.Where("effective_date IS NOT NULL AND substr(CAST(effective_date AS TEXT), 1, 10) <= ?", to)
			}
		}

		// 3. BusinessLines: JSON array contains ANY requested business line.
		query = applyBusinessLinesFilter(query, filter.BusinessLines)
	}

	var ids []string
	if err := query.Order("id ASC").Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *regulationRepository) UpdateKnowledgeRegulationMeta(
	ctx context.Context,
	knowledgeID string,
	fields map[string]any,
) error {
	knowledgeID = strings.TrimSpace(knowledgeID)
	if knowledgeID == "" {
		return errors.New("knowledge_id is required")
	}
	if len(fields) == 0 {
		return nil
	}

	updates := make(map[string]any, len(fields)+1)
	for key, val := range fields {
		normalized, err := normalizeRegulationMetaField(key, val)
		if err != nil {
			return err
		}
		updates[key] = normalized
	}
	updates["updated_at"] = time.Now().UTC()

	res := r.db.WithContext(ctx).
		Model(&types.Knowledge{}).
		Where("id = ?", knowledgeID).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrKnowledgeNotFound
	}
	return nil
}

func (r *regulationRepository) TransitionDueNotYetEffective(
	ctx context.Context,
	today time.Time,
) (int64, error) {
	todayStr := today.Format(regulationDateLayout)
	query := r.db.WithContext(ctx).
		Model(&types.Knowledge{}).
		Where("effectiveness_status = ?", types.EffectivenessNotYetEffective).
		Where("(effectiveness_source IS NULL OR effectiveness_source <> ?)", types.EffectivenessSourceManual)

	if r.isPostgres() {
		query = query.Where("effective_date IS NOT NULL AND effective_date <= ?", todayStr)
	} else {
		query = query.Where("effective_date IS NOT NULL AND substr(CAST(effective_date AS TEXT), 1, 10) <= ?", todayStr)
	}

	res := query.Updates(map[string]any{
		"effectiveness_status": types.EffectivenessEffective,
		"effectiveness_source": types.EffectivenessSourceDateRule,
		"updated_at":           time.Now().UTC(),
	})
	return res.RowsAffected, res.Error
}

func (r *regulationRepository) UpsertSupersedeCandidate(
	ctx context.Context,
	candidate *types.SupersedeCandidate,
) error {
	if candidate == nil {
		return errors.New("supersede candidate is required")
	}
	candidate.KnowledgeBaseID = strings.TrimSpace(candidate.KnowledgeBaseID)
	candidate.NewKnowledgeID = strings.TrimSpace(candidate.NewKnowledgeID)
	candidate.OldKnowledgeID = strings.TrimSpace(candidate.OldKnowledgeID)
	if candidate.KnowledgeBaseID == "" || candidate.NewKnowledgeID == "" || candidate.OldKnowledgeID == "" {
		return errors.New("knowledge_base_id, new_knowledge_id, and old_knowledge_id are required")
	}
	if candidate.NewKnowledgeID == candidate.OldKnowledgeID {
		return errors.New("new_knowledge_id and old_knowledge_id must be distinct")
	}
	if !candidate.Kind.IsValid() {
		return fmt.Errorf("invalid supersede kind %q", candidate.Kind)
	}
	if candidate.State == "" {
		candidate.State = types.SupersedeStatePending
	}
	if !candidate.State.IsValid() {
		return fmt.Errorf("invalid supersede state %q", candidate.State)
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing types.SupersedeCandidate
		err := tx.Where(
			"new_knowledge_id = ? AND old_knowledge_id = ?",
			candidate.NewKnowledgeID, candidate.OldKnowledgeID,
		).First(&existing).Error
		if err == nil {
			// Preserve existing ID, creation timestamp, and any prior human resolution.
			candidate.ID = existing.ID
			candidate.State = existing.State
			candidate.ResolvedBy = existing.ResolvedBy
			candidate.ResolvedAt = existing.ResolvedAt
			candidate.CreatedAt = existing.CreatedAt

			if updateErr := tx.Model(&types.SupersedeCandidate{}).
				Where("id = ?", existing.ID).
				Updates(map[string]any{
					"kind":             candidate.Kind,
					"title_similarity": candidate.TitleSimilarity,
					"clause_overlap":   candidate.ClauseOverlap,
				}).Error; updateErr != nil {
				return updateErr
			}
			// Prune any redundant reverse pending duplicate created before metadata completed.
			return tx.Where(
				"new_knowledge_id = ? AND old_knowledge_id = ? AND id <> ? AND state = ?",
				candidate.OldKnowledgeID, candidate.NewKnowledgeID, existing.ID, types.SupersedeStatePending,
			).Delete(&types.SupersedeCandidate{}).Error
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// Check whether the reverse orientation (old, new) already exists so bulk/out-of-order
		// metadata completion never leaves duplicate or reversed pairs behind.
		var reverse types.SupersedeCandidate
		revErr := tx.Where(
			"new_knowledge_id = ? AND old_knowledge_id = ?",
			candidate.OldKnowledgeID, candidate.NewKnowledgeID,
		).First(&reverse).Error
		if revErr == nil {
			// Preserve resolved human decisions verbatim without creating a mirrored pending row.
			if reverse.State != types.SupersedeStatePending {
				candidate.ID = reverse.ID
				candidate.NewKnowledgeID = reverse.NewKnowledgeID
				candidate.OldKnowledgeID = reverse.OldKnowledgeID
				candidate.Kind = reverse.Kind
				candidate.State = reverse.State
				candidate.ResolvedBy = reverse.ResolvedBy
				candidate.ResolvedAt = reverse.ResolvedAt
				candidate.CreatedAt = reverse.CreatedAt
				return nil
			}
			// Re-orient pending row in-place to the refined (new, old) ordering.
			candidate.ID = reverse.ID
			candidate.State = reverse.State
			candidate.ResolvedBy = reverse.ResolvedBy
			candidate.ResolvedAt = reverse.ResolvedAt
			candidate.CreatedAt = reverse.CreatedAt
			return tx.Model(&types.SupersedeCandidate{}).
				Where("id = ?", reverse.ID).
				Updates(map[string]any{
					"new_knowledge_id": candidate.NewKnowledgeID,
					"old_knowledge_id": candidate.OldKnowledgeID,
					"kind":             candidate.Kind,
					"title_similarity": candidate.TitleSimilarity,
					"clause_overlap":   candidate.ClauseOverlap,
				}).Error
		}
		if !errors.Is(revErr, gorm.ErrRecordNotFound) {
			return revErr
		}

		if candidate.ID == "" {
			candidate.ID = uuid.NewString()
		}
		if candidate.CreatedAt.IsZero() {
			candidate.CreatedAt = time.Now().UTC()
		}
		return tx.Create(candidate).Error
	})
}

func (r *regulationRepository) OrientSupersedeCandidate(
	ctx context.Context,
	id, newKnowledgeID, oldKnowledgeID string,
) (*types.SupersedeCandidate, error) {
	id = strings.TrimSpace(id)
	newKnowledgeID = strings.TrimSpace(newKnowledgeID)
	oldKnowledgeID = strings.TrimSpace(oldKnowledgeID)
	if id == "" || newKnowledgeID == "" || oldKnowledgeID == "" {
		return nil, errors.New("candidate id, new_knowledge_id, and old_knowledge_id are required")
	}

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cand types.SupersedeCandidate
		if err := tx.Where("id = ?", id).First(&cand).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrSupersedeCandidateNotFound
			}
			return err
		}

		sameOrder := cand.NewKnowledgeID == newKnowledgeID && cand.OldKnowledgeID == oldKnowledgeID
		swappedOrder := cand.NewKnowledgeID == oldKnowledgeID && cand.OldKnowledgeID == newKnowledgeID
		if !sameOrder && !swappedOrder {
			return ErrSupersedeCandidateMemberMismatch
		}

		if sameOrder {
			// Idempotent no-op; also clean up any stale reverse pending duplicate.
			return tx.Where(
				"new_knowledge_id = ? AND old_knowledge_id = ? AND id <> ? AND state = ?",
				oldKnowledgeID, newKnowledgeID, cand.ID, types.SupersedeStatePending,
			).Delete(&types.SupersedeCandidate{}).Error
		}

		if cand.State != types.SupersedeStatePending {
			return ErrSupersedeCandidateAlreadyResolved
		}

		var reverse types.SupersedeCandidate
		revErr := tx.Where(
			"new_knowledge_id = ? AND old_knowledge_id = ? AND id <> ?",
			newKnowledgeID, oldKnowledgeID, cand.ID,
		).First(&reverse).Error
		if revErr == nil {
			if reverse.State != types.SupersedeStatePending {
				return ErrSupersedeCandidateConflict
			}
			if delErr := tx.Where("id = ?", reverse.ID).Delete(&types.SupersedeCandidate{}).Error; delErr != nil {
				return delErr
			}
		} else if !errors.Is(revErr, gorm.ErrRecordNotFound) {
			return revErr
		}

		return tx.Model(&types.SupersedeCandidate{}).
			Where("id = ?", cand.ID).
			Updates(map[string]any{
				"new_knowledge_id": newKnowledgeID,
				"old_knowledge_id": oldKnowledgeID,
			}).Error
	})
	if err != nil {
		return nil, err
	}
	return r.GetSupersedeCandidate(ctx, id)
}

func (r *regulationRepository) ListSupersedeCandidatesByKB(
	ctx context.Context,
	kbID string,
	state types.SupersedeState,
) ([]*types.SupersedeCandidate, error) {
	query := r.db.WithContext(ctx).
		Where("knowledge_base_id = ?", kbID)
	if state != "" {
		query = query.Where("state = ?", state)
	}

	var candidates []*types.SupersedeCandidate
	if err := query.Order("created_at DESC, id ASC").Find(&candidates).Error; err != nil {
		return nil, err
	}
	if err := r.hydrateSupersedeDocuments(ctx, candidates); err != nil {
		return nil, err
	}
	return candidates, nil
}

func (r *regulationRepository) GetSupersedeCandidate(
	ctx context.Context,
	id string,
) (*types.SupersedeCandidate, error) {
	var candidate types.SupersedeCandidate
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&candidate).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrSupersedeCandidateNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := r.hydrateSupersedeDocuments(ctx, []*types.SupersedeCandidate{&candidate}); err != nil {
		return nil, err
	}
	return &candidate, nil
}

func (r *regulationRepository) ResolveSupersedeCandidate(
	ctx context.Context,
	id string,
	state types.SupersedeState,
	resolvedBy string,
) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("supersede candidate id is required")
	}
	if !state.IsValid() || state == types.SupersedeStatePending {
		return fmt.Errorf("invalid resolved supersede state %q", state)
	}

	now := time.Now().UTC()
	var resolvedByPtr *string
	if trimmed := strings.TrimSpace(resolvedBy); trimmed != "" {
		resolvedByPtr = &trimmed
	}

	res := r.db.WithContext(ctx).
		Model(&types.SupersedeCandidate{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"state":       state,
			"resolved_by": resolvedByPtr,
			"resolved_at": &now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrSupersedeCandidateNotFound
	}
	return nil
}

func (r *regulationRepository) hydrateSupersedeDocuments(
	ctx context.Context,
	candidates []*types.SupersedeCandidate,
) error {
	if len(candidates) == 0 || !r.db.Migrator().HasTable(&types.Knowledge{}) {
		return nil
	}
	idSet := make(map[string]struct{}, len(candidates)*2)
	ids := make([]string, 0, len(candidates)*2)
	for _, c := range candidates {
		if c == nil {
			continue
		}
		for _, kid := range []string{c.NewKnowledgeID, c.OldKnowledgeID} {
			if kid == "" {
				continue
			}
			if _, seen := idSet[kid]; !seen {
				idSet[kid] = struct{}{}
				ids = append(ids, kid)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}

	var docs []types.Knowledge
	if err := r.db.WithContext(ctx).
		Unscoped().
		Model(&types.Knowledge{}).
		Select("id, title, file_name, doc_number, effective_date").
		Where("id IN ?", ids).
		Find(&docs).Error; err != nil {
		return err
	}

	type docSummary struct {
		title         string
		docNumber     string
		effectiveDate string
	}
	summaryByID := make(map[string]docSummary, len(docs))
	for _, doc := range docs {
		label := strings.TrimSpace(doc.Title)
		if label == "" {
			label = strings.TrimSpace(doc.FileName)
		}
		effDate := ""
		if doc.EffectiveDate != nil && !doc.EffectiveDate.IsZero() {
			effDate = doc.EffectiveDate.Format(regulationDateLayout)
		}
		summaryByID[doc.ID] = docSummary{
			title:         label,
			docNumber:     strings.TrimSpace(doc.DocNumber),
			effectiveDate: effDate,
		}
	}
	for _, c := range candidates {
		if c == nil {
			continue
		}
		if s, ok := summaryByID[c.NewKnowledgeID]; ok {
			c.NewTitle = s.title
			c.NewDocNumber = s.docNumber
			c.NewEffectiveDate = s.effectiveDate
		}
		if s, ok := summaryByID[c.OldKnowledgeID]; ok {
			c.OldTitle = s.title
			c.OldDocNumber = s.docNumber
			c.OldEffectiveDate = s.effectiveDate
		}
		c.RecommendedNewKnowledgeID = ""
		c.RecommendationReason = ""
		if c.Kind == types.SupersedeKindNewVersion && c.NewEffectiveDate != "" && c.OldEffectiveDate != "" {
			switch {
			case c.NewEffectiveDate > c.OldEffectiveDate:
				c.RecommendedNewKnowledgeID = c.NewKnowledgeID
				c.RecommendationReason = types.SupersedeRecommendationReasonEffectiveDate
			case c.OldEffectiveDate > c.NewEffectiveDate:
				c.RecommendedNewKnowledgeID = c.OldKnowledgeID
				c.RecommendationReason = types.SupersedeRecommendationReasonEffectiveDate
			}
		}
	}
	return nil
}

func cleanNonEmptyStrings(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func normalizeRegulationMetaField(key string, val any) (any, error) {
	switch key {
	case "doc_number", "issuing_authority":
		switch v := val.(type) {
		case nil:
			return nil, nil
		case string:
			return v, nil
		case *string:
			if v == nil {
				return nil, nil
			}
			return *v, nil
		default:
			return nil, fmt.Errorf("invalid type %T for %s", val, key)
		}

	case "effective_date":
		switch v := val.(type) {
		case nil:
			return nil, nil
		case string:
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				return nil, nil
			}
			parsed, err := time.Parse(regulationDateLayout, trimmed)
			if err != nil {
				return nil, fmt.Errorf("invalid effective_date %q (expected YYYY-MM-DD): %w", trimmed, err)
			}
			return time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, time.UTC), nil
		case *string:
			if v == nil || strings.TrimSpace(*v) == "" {
				return nil, nil
			}
			parsed, err := time.Parse(regulationDateLayout, strings.TrimSpace(*v))
			if err != nil {
				return nil, fmt.Errorf("invalid effective_date %q (expected YYYY-MM-DD): %w", *v, err)
			}
			return time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, time.UTC), nil
		case time.Time:
			if v.IsZero() {
				return nil, nil
			}
			return time.Date(v.Year(), v.Month(), v.Day(), 0, 0, 0, 0, time.UTC), nil
		case *time.Time:
			if v == nil || v.IsZero() {
				return nil, nil
			}
			return time.Date(v.Year(), v.Month(), v.Day(), 0, 0, 0, 0, time.UTC), nil
		default:
			return nil, fmt.Errorf("invalid type %T for effective_date", val)
		}

	case "effectiveness_status":
		var status types.EffectivenessStatus
		switch v := val.(type) {
		case nil:
			return nil, nil
		case types.EffectivenessStatus:
			status = v
		case *types.EffectivenessStatus:
			if v == nil {
				return nil, nil
			}
			status = *v
		case string:
			status = types.EffectivenessStatus(strings.TrimSpace(v))
		case *string:
			if v == nil {
				return nil, nil
			}
			status = types.EffectivenessStatus(strings.TrimSpace(*v))
		default:
			return nil, fmt.Errorf("invalid type %T for effectiveness_status", val)
		}
		if status == "" {
			return nil, nil
		}
		if !status.IsValid() {
			return nil, fmt.Errorf("invalid effectiveness_status %q", status)
		}
		return status, nil

	case "effectiveness_source":
		var src types.EffectivenessSource
		switch v := val.(type) {
		case nil:
			return nil, nil
		case types.EffectivenessSource:
			src = v
		case *types.EffectivenessSource:
			if v == nil {
				return nil, nil
			}
			src = *v
		case string:
			src = types.EffectivenessSource(strings.TrimSpace(v))
		case *string:
			if v == nil {
				return nil, nil
			}
			src = types.EffectivenessSource(strings.TrimSpace(*v))
		default:
			return nil, fmt.Errorf("invalid type %T for effectiveness_source", val)
		}
		if src == "" {
			return nil, nil
		}
		if !src.IsValid() {
			return nil, fmt.Errorf("invalid effectiveness_source %q", src)
		}
		return src, nil

	case "business_lines":
		switch v := val.(type) {
		case nil:
			return types.StringSliceJSON{}, nil
		case types.StringSliceJSON:
			if v == nil {
				return types.StringSliceJSON{}, nil
			}
			return v, nil
		case []string:
			return types.StringSliceJSON(v), nil
		case *[]string:
			if v == nil {
				return types.StringSliceJSON{}, nil
			}
			return types.StringSliceJSON(*v), nil
		default:
			return nil, fmt.Errorf("invalid type %T for business_lines", val)
		}

	case "regulation_meta_source":
		switch v := val.(type) {
		case nil:
			return types.StringMapJSON{}, nil
		case types.StringMapJSON:
			if v == nil {
				return types.StringMapJSON{}, nil
			}
			return v, nil
		case map[string]string:
			return types.StringMapJSON(v), nil
		case *map[string]string:
			if v == nil {
				return types.StringMapJSON{}, nil
			}
			return types.StringMapJSON(*v), nil
		default:
			return nil, fmt.Errorf("invalid type %T for regulation_meta_source", val)
		}

	default:
		return nil, fmt.Errorf("disallowed regulation metadata column %q", key)
	}
}
