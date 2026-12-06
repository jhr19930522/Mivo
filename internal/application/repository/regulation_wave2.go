package repository

import (
	"context"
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
	// ErrClauseRelationNotFound indicates no ClauseRelation matched the lookup.
	ErrClauseRelationNotFound = fmt.Errorf("clause relation not found: %w", gorm.ErrRecordNotFound)
	// ErrTrainingSampleNotFound indicates no TrainingSample matched the lookup.
	ErrTrainingSampleNotFound = fmt.Errorf("training sample not found: %w", gorm.ErrRecordNotFound)
	// ErrGoldenItemNotFound indicates no active GoldenItem matched the lookup.
	ErrGoldenItemNotFound = fmt.Errorf("golden item not found: %w", gorm.ErrRecordNotFound)
	// ErrTrainingExportNotFound indicates no TrainingExport matched the lookup.
	ErrTrainingExportNotFound = fmt.Errorf("training export not found: %w", gorm.ErrRecordNotFound)
	// ErrModelVersionNotFound indicates no ModelVersion matched the lookup.
	ErrModelVersionNotFound = fmt.Errorf("model version not found: %w", gorm.ErrRecordNotFound)
)

const (
	clauseSourceBatchSize   = 100
	sampleExportUpdateBatch = 500
)

type clauseRelationRepository struct {
	db *gorm.DB
}

// NewClauseRelationRepository constructs a GORM-backed ClauseRelationRepository.
func NewClauseRelationRepository(db *gorm.DB) interfaces.ClauseRelationRepository {
	return &clauseRelationRepository{db: db}
}

type clauseRelationSig struct {
	srcClauseKey   string
	dstKnowledgeID string
	dstClauseKey   string
	dstExternalRef string
	relationType   types.ClauseRelationType
}

func makeClauseRelationSig(rel *types.ClauseRelation) clauseRelationSig {
	sig := clauseRelationSig{
		srcClauseKey: rel.SrcClauseKey,
		relationType: rel.RelationType,
	}
	if rel.DstKnowledgeID != nil {
		sig.dstKnowledgeID = *rel.DstKnowledgeID
	}
	if rel.DstClauseKey != nil {
		sig.dstClauseKey = *rel.DstClauseKey
	}
	if rel.DstExternalRef != nil {
		sig.dstExternalRef = *rel.DstExternalRef
	}
	return sig
}

func trimOptionalStringPtr(s *string) *string {
	if s == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*s)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func (r *clauseRelationRepository) ReplaceRelationsBySource(
	ctx context.Context,
	srcKnowledgeID string,
	extractor types.ClauseRelationExtractor,
	relations []*types.ClauseRelation,
) error {
	srcKnowledgeID = strings.TrimSpace(srcKnowledgeID)
	if srcKnowledgeID == "" {
		return errors.New("src_knowledge_id is required")
	}
	if !extractor.IsValid() {
		return fmt.Errorf("invalid clause relation extractor %q", extractor)
	}

	// Validate, normalize, and deduplicate incoming edges before starting a transaction.
	prepared := make([]*types.ClauseRelation, 0, len(relations))
	seen := make(map[clauseRelationSig]struct{}, len(relations))
	for _, rel := range relations {
		if rel == nil {
			continue
		}
		srcKey := strings.TrimSpace(rel.SrcClauseKey)
		if srcKey == "" {
			return errors.New("src_clause_key is required for every clause relation")
		}
		if !rel.RelationType.IsValid() {
			return fmt.Errorf("invalid clause relation_type %q", rel.RelationType)
		}
		state := rel.State
		if state == "" {
			state = types.ClauseRelationStateActive
		}
		if !state.IsValid() {
			return fmt.Errorf("invalid clause relation state %q", state)
		}

		normalized := *rel
		normalized.SrcKnowledgeID = srcKnowledgeID
		normalized.SrcClauseKey = srcKey
		normalized.DstKnowledgeID = trimOptionalStringPtr(rel.DstKnowledgeID)
		normalized.DstClauseKey = trimOptionalStringPtr(rel.DstClauseKey)
		normalized.DstExternalRef = trimOptionalStringPtr(rel.DstExternalRef)
		normalized.Extractor = extractor
		normalized.State = state
		normalized.Evidence = strings.TrimSpace(rel.Evidence)

		sig := makeClauseRelationSig(&normalized)
		if _, dup := seen[sig]; dup {
			continue
		}
		seen[sig] = struct{}{}
		prepared = append(prepared, &normalized)
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Preserve any human-rejected edges for this (src_knowledge_id, extractor)
		// so re-extraction does not resurrect explicitly rejected links.
		var rejected []*types.ClauseRelation
		if err := tx.Where(
			"src_knowledge_id = ? AND extractor = ? AND state = ?",
			srcKnowledgeID, extractor, types.ClauseRelationStateRejected,
		).Find(&rejected).Error; err != nil {
			return err
		}
		rejectedSigs := make(map[clauseRelationSig]struct{}, len(rejected))
		for _, row := range rejected {
			rejectedSigs[makeClauseRelationSig(row)] = struct{}{}
		}

		if err := tx.Where(
			"src_knowledge_id = ? AND extractor = ? AND state = ?",
			srcKnowledgeID, extractor, types.ClauseRelationStateActive,
		).Delete(&types.ClauseRelation{}).Error; err != nil {
			return err
		}

		now := time.Now().UTC()
		toInsert := make([]*types.ClauseRelation, 0, len(prepared))
		for _, rel := range prepared {
			if _, isRejected := rejectedSigs[makeClauseRelationSig(rel)]; isRejected {
				continue
			}
			if rel.ID == "" {
				rel.ID = uuid.NewString()
			}
			if rel.CreatedAt.IsZero() {
				rel.CreatedAt = now
			}
			toInsert = append(toInsert, rel)
		}

		if len(toInsert) == 0 {
			return nil
		}
		return tx.Create(&toInsert).Error
	})
}

func (r *clauseRelationRepository) ListActiveRelationsFromSources(
	ctx context.Context,
	sources []types.ClauseRef,
) ([]*types.ClauseRelation, error) {
	type pair struct {
		knowledgeID string
		clauseKey   string
	}
	deduped := make([]pair, 0, len(sources))
	seen := make(map[pair]struct{}, len(sources))
	for _, src := range sources {
		kid := strings.TrimSpace(src.KnowledgeID)
		ck := strings.TrimSpace(src.ClauseKey)
		if kid == "" || ck == "" {
			continue
		}
		p := pair{knowledgeID: kid, clauseKey: ck}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		deduped = append(deduped, p)
	}
	if len(deduped) == 0 {
		return []*types.ClauseRelation{}, nil
	}

	result := make([]*types.ClauseRelation, 0)
	for start := 0; start < len(deduped); start += clauseSourceBatchSize {
		end := start + clauseSourceBatchSize
		if end > len(deduped) {
			end = len(deduped)
		}
		batch := deduped[start:end]

		conds := make([]string, 0, len(batch))
		args := make([]any, 0, len(batch)*2)
		for _, p := range batch {
			conds = append(conds, "(src_knowledge_id = ? AND src_clause_key = ?)")
			args = append(args, p.knowledgeID, p.clauseKey)
		}

		var rows []*types.ClauseRelation
		err := r.db.WithContext(ctx).
			Where("state = ?", types.ClauseRelationStateActive).
			Where("("+strings.Join(conds, " OR ")+")", args...).
			Order("src_knowledge_id ASC, src_clause_key ASC, COALESCE(confidence, -1) DESC, id ASC").
			Find(&rows).Error
		if err != nil {
			return nil, err
		}
		result = append(result, rows...)
	}
	return result, nil
}

func (r *clauseRelationRepository) ListActiveRelationsByKnowledge(
	ctx context.Context,
	knowledgeID string,
) ([]*types.ClauseRelation, error) {
	knowledgeID = strings.TrimSpace(knowledgeID)
	if knowledgeID == "" {
		return []*types.ClauseRelation{}, nil
	}

	var rows []*types.ClauseRelation
	err := r.db.WithContext(ctx).
		Where("state = ? AND (src_knowledge_id = ? OR dst_knowledge_id = ?)",
			types.ClauseRelationStateActive, knowledgeID, knowledgeID).
		Order("src_knowledge_id ASC, src_clause_key ASC, COALESCE(confidence, -1) DESC, id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *clauseRelationRepository) UpdateRelationState(
	ctx context.Context,
	id string,
	state types.ClauseRelationState,
) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("clause relation id is required")
	}
	if !state.IsValid() {
		return fmt.Errorf("invalid clause relation state %q", state)
	}

	res := r.db.WithContext(ctx).
		Model(&types.ClauseRelation{}).
		Where("id = ?", id).
		Update("state", state)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrClauseRelationNotFound
	}
	return nil
}

type trainingRepository struct {
	db *gorm.DB
}

// NewTrainingRepository constructs a GORM-backed TrainingRepository.
func NewTrainingRepository(db *gorm.DB) interfaces.TrainingRepository {
	return &trainingRepository{db: db}
}

func (r *trainingRepository) CreateCitationCorrection(
	ctx context.Context,
	correction *types.CitationCorrection,
) error {
	if correction == nil {
		return errors.New("citation correction is required")
	}
	correction.Query = strings.TrimSpace(correction.Query)
	correction.CorrectedBy = strings.TrimSpace(correction.CorrectedBy)
	if correction.Query == "" {
		return errors.New("query is required")
	}
	if correction.CorrectedBy == "" {
		return errors.New("corrected_by is required")
	}
	correction.SessionID = trimOptionalStringPtr(correction.SessionID)
	correction.MessageID = trimOptionalStringPtr(correction.MessageID)
	correction.WrongKnowledgeID = trimOptionalStringPtr(correction.WrongKnowledgeID)
	correction.WrongClauseKey = trimOptionalStringPtr(correction.WrongClauseKey)
	correction.CorrectKnowledgeID = trimOptionalStringPtr(correction.CorrectKnowledgeID)
	correction.CorrectClauseKey = trimOptionalStringPtr(correction.CorrectClauseKey)

	if correction.ID == "" {
		correction.ID = uuid.NewString()
	}
	if correction.CreatedAt.IsZero() {
		correction.CreatedAt = time.Now().UTC()
	}
	return r.db.WithContext(ctx).Create(correction).Error
}

func (r *trainingRepository) ListCitationCorrections(
	ctx context.Context,
	tenantID uint64,
	trapOnly bool,
	limit, offset int,
) ([]*types.CitationCorrection, error) {
	query := r.db.WithContext(ctx).Model(&types.CitationCorrection{})
	if tenantID > 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}
	if trapOnly {
		query = query.Where("is_trap_candidate = ?", true)
	}
	query = query.Order("created_at DESC, id ASC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	if offset > 0 {
		query = query.Offset(offset)
	}

	var rows []*types.CitationCorrection
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *trainingRepository) CreateTrainingSample(
	ctx context.Context,
	sample *types.TrainingSample,
) error {
	if sample == nil {
		return errors.New("training sample is required")
	}
	sample.Query = strings.TrimSpace(sample.Query)
	sample.PositiveKnowledgeID = strings.TrimSpace(sample.PositiveKnowledgeID)
	sample.PositiveClauseKey = strings.TrimSpace(sample.PositiveClauseKey)
	sample.PositiveText = strings.TrimSpace(sample.PositiveText)
	if sample.Query == "" || sample.PositiveKnowledgeID == "" || sample.PositiveClauseKey == "" || sample.PositiveText == "" {
		return errors.New("query, positive_knowledge_id, positive_clause_key, and positive_text are required")
	}
	if !sample.Origin.IsValid() {
		return fmt.Errorf("invalid training sample origin %q", sample.Origin)
	}
	if sample.State == "" {
		sample.State = types.TrainingSampleStateActive
	}
	if !sample.State.IsValid() {
		return fmt.Errorf("invalid training sample state %q", sample.State)
	}
	if sample.Negatives == nil {
		sample.Negatives = types.TrainingNegativeList{}
	}
	sample.CorrectionID = trimOptionalStringPtr(sample.CorrectionID)
	sample.TeacherModelID = trimOptionalStringPtr(sample.TeacherModelID)
	sample.RejectedBy = trimOptionalStringPtr(sample.RejectedBy)
	sample.LastExportID = trimOptionalStringPtr(sample.LastExportID)
	if sample.ID == "" {
		sample.ID = uuid.NewString()
	}
	if sample.CreatedAt.IsZero() {
		sample.CreatedAt = time.Now().UTC()
	}
	return r.db.WithContext(ctx).Create(sample).Error
}

func (r *trainingRepository) UpdateTrainingSampleNegatives(
	ctx context.Context,
	id string,
	negatives types.TrainingNegativeList,
) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("training sample id is required")
	}
	if negatives == nil {
		negatives = types.TrainingNegativeList{}
	}
	res := r.db.WithContext(ctx).
		Model(&types.TrainingSample{}).
		Where("id = ?", id).
		Update("negatives", negatives)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrTrainingSampleNotFound
	}
	return nil
}

func (r *trainingRepository) ListTrainingSamples(
	ctx context.Context,
	filter types.TrainingSampleFilter,
) ([]*types.TrainingSample, int64, error) {
	if filter.Origin != "" && !filter.Origin.IsValid() {
		return nil, 0, fmt.Errorf("invalid training sample origin %q", filter.Origin)
	}
	if filter.State != "" && !filter.State.IsValid() {
		return nil, 0, fmt.Errorf("invalid training sample state %q", filter.State)
	}

	query := r.db.WithContext(ctx).Model(&types.TrainingSample{})
	if filter.TenantID > 0 {
		query = query.Where("tenant_id = ?", filter.TenantID)
	}
	if filter.Origin != "" {
		query = query.Where("origin = ?", filter.Origin)
	}
	if filter.State != "" {
		query = query.Where("state = ?", filter.State)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	listQuery := query.Order("created_at DESC, id ASC")
	if filter.Limit > 0 {
		listQuery = listQuery.Limit(filter.Limit)
	}
	if filter.Offset > 0 {
		listQuery = listQuery.Offset(filter.Offset)
	}

	var samples []*types.TrainingSample
	if err := listQuery.Find(&samples).Error; err != nil {
		return nil, 0, err
	}
	return samples, total, nil
}

func (r *trainingRepository) UpdateTrainingSampleState(
	ctx context.Context,
	id string,
	state types.TrainingSampleState,
	actorID string,
) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("training sample id is required")
	}
	if !state.IsValid() {
		return fmt.Errorf("invalid training sample state %q", state)
	}

	updates := map[string]any{
		"state": state,
	}
	if state == types.TrainingSampleStateRejected {
		if trimmed := strings.TrimSpace(actorID); trimmed != "" {
			updates["rejected_by"] = trimmed
		} else {
			updates["rejected_by"] = nil
		}
	} else {
		updates["rejected_by"] = nil
	}

	res := r.db.WithContext(ctx).
		Model(&types.TrainingSample{}).
		Where("id = ?", id).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrTrainingSampleNotFound
	}
	return nil
}

func (r *trainingRepository) GetTrainingSample(
	ctx context.Context,
	id string,
) (*types.TrainingSample, error) {
	var sample types.TrainingSample
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&sample).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTrainingSampleNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sample, nil
}

func (r *trainingRepository) ListActiveSamplesForExport(
	ctx context.Context,
) ([]*types.TrainingSample, error) {
	var samples []*types.TrainingSample
	err := r.db.WithContext(ctx).
		Where("state = ?", types.TrainingSampleStateActive).
		Order("created_at ASC, id ASC").
		Find(&samples).Error
	if err != nil {
		return nil, err
	}
	return samples, nil
}

func (r *trainingRepository) MarkSamplesExported(
	ctx context.Context,
	sampleIDs []string,
	exportID string,
) error {
	exportID = strings.TrimSpace(exportID)
	if exportID == "" {
		return errors.New("export_id is required")
	}
	cleaned := cleanNonEmptyStrings(sampleIDs)
	if len(cleaned) == 0 {
		return nil
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for start := 0; start < len(cleaned); start += sampleExportUpdateBatch {
			end := start + sampleExportUpdateBatch
			if end > len(cleaned) {
				end = len(cleaned)
			}
			if err := tx.Model(&types.TrainingSample{}).
				Where("id IN ?", cleaned[start:end]).
				Update("last_export_id", exportID).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *trainingRepository) TrainingSampleStats(
	ctx context.Context,
) (*types.TrainingSampleStats, error) {
	stats := &types.TrainingSampleStats{}

	type sampleCountRow struct {
		Origin types.TrainingSampleOrigin `gorm:"column:origin"`
		State  types.TrainingSampleState  `gorm:"column:state"`
		Count  int64                      `gorm:"column:cnt"`
	}
	var sampleRows []sampleCountRow
	if err := r.db.WithContext(ctx).
		Model(&types.TrainingSample{}).
		Select("origin, state, COUNT(*) AS cnt").
		Group("origin, state").
		Scan(&sampleRows).Error; err != nil {
		return nil, err
	}
	for _, row := range sampleRows {
		stats.TotalSamples += row.Count
		switch row.State {
		case types.TrainingSampleStateActive:
			stats.ActiveSamples += row.Count
		case types.TrainingSampleStateRejected:
			stats.RejectedSamples += row.Count
		}
		switch row.Origin {
		case types.TrainingSampleOriginSynthetic:
			stats.SyntheticSamples += row.Count
		case types.TrainingSampleOriginCorrection:
			stats.CorrectionSamples += row.Count
		}
	}

	type goldenCountRow struct {
		IsTrap bool  `gorm:"column:is_trap"`
		Count  int64 `gorm:"column:cnt"`
	}
	var goldenRows []goldenCountRow
	if err := r.db.WithContext(ctx).
		Model(&types.GoldenItem{}).
		Select("is_trap, COUNT(*) AS cnt").
		Group("is_trap").
		Scan(&goldenRows).Error; err != nil {
		return nil, err
	}
	for _, row := range goldenRows {
		stats.GoldenCount += row.Count
		if row.IsTrap {
			stats.TrapCount += row.Count
		}
	}

	return stats, nil
}

func (r *trainingRepository) CreateGoldenItem(
	ctx context.Context,
	item *types.GoldenItem,
) error {
	if item == nil {
		return errors.New("golden item is required")
	}
	item.Query = strings.TrimSpace(item.Query)
	item.CreatedBy = strings.TrimSpace(item.CreatedBy)
	if item.Query == "" {
		return errors.New("query is required")
	}
	if item.CreatedBy == "" {
		return errors.New("created_by is required")
	}
	if item.Origin == "" {
		item.Origin = types.GoldenItemOriginManual
	}
	if !item.Origin.IsValid() {
		return fmt.Errorf("invalid golden item origin %q", item.Origin)
	}
	if item.Expected == nil {
		item.Expected = types.ClauseRefList{}
	}
	if item.Distractors == nil {
		item.Distractors = types.ClauseRefList{}
	}
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now().UTC()
	}
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *trainingRepository) GetGoldenItem(
	ctx context.Context,
	id string,
) (*types.GoldenItem, error) {
	var item types.GoldenItem
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrGoldenItemNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *trainingRepository) UpdateGoldenItem(
	ctx context.Context,
	item *types.GoldenItem,
) error {
	if item == nil {
		return errors.New("golden item is required")
	}
	item.ID = strings.TrimSpace(item.ID)
	item.Query = strings.TrimSpace(item.Query)
	if item.ID == "" {
		return errors.New("golden item id is required")
	}
	if item.Query == "" {
		return errors.New("query is required")
	}
	if item.Origin != "" && !item.Origin.IsValid() {
		return fmt.Errorf("invalid golden item origin %q", item.Origin)
	}
	expected := item.Expected
	if expected == nil {
		expected = types.ClauseRefList{}
	}
	distractors := item.Distractors
	if distractors == nil {
		distractors = types.ClauseRefList{}
	}

	updates := map[string]any{
		"query":       item.Query,
		"expected":    expected,
		"distractors": distractors,
		"is_trap":     item.IsTrap,
	}
	if item.Origin != "" {
		updates["origin"] = item.Origin
	}

	res := r.db.WithContext(ctx).
		Model(&types.GoldenItem{}).
		Where("id = ?", item.ID).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrGoldenItemNotFound
	}
	return nil
}

func (r *trainingRepository) SoftDeleteGoldenItem(
	ctx context.Context,
	id string,
) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("golden item id is required")
	}
	res := r.db.WithContext(ctx).Where("id = ?", id).Delete(&types.GoldenItem{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrGoldenItemNotFound
	}
	return nil
}

func (r *trainingRepository) ListGoldenItems(
	ctx context.Context,
	trapOnly bool,
) ([]*types.GoldenItem, error) {
	query := r.db.WithContext(ctx).Model(&types.GoldenItem{})
	if trapOnly {
		query = query.Where("is_trap = ?", true)
	}
	var items []*types.GoldenItem
	if err := query.Order("created_at DESC, id ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *trainingRepository) CreateTrainingExport(
	ctx context.Context,
	export *types.TrainingExport,
) error {
	if export == nil {
		return errors.New("training export is required")
	}
	export.CreatedBy = strings.TrimSpace(export.CreatedBy)
	export.ObjectPath = strings.TrimSpace(export.ObjectPath)
	if export.CreatedBy == "" || export.ObjectPath == "" {
		return errors.New("created_by and object_path are required")
	}
	if export.SampleCount < 0 {
		return errors.New("sample_count must be non-negative")
	}
	if export.Manifest == nil {
		export.Manifest = types.JSONObjectMap{}
	}
	if export.ID == "" {
		export.ID = uuid.NewString()
	}
	if export.CreatedAt.IsZero() {
		export.CreatedAt = time.Now().UTC()
	}
	return r.db.WithContext(ctx).Create(export).Error
}

func (r *trainingRepository) GetTrainingExport(
	ctx context.Context,
	id string,
) (*types.TrainingExport, error) {
	var exp types.TrainingExport
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&exp).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTrainingExportNotFound
	}
	if err != nil {
		return nil, err
	}
	return &exp, nil
}

func (r *trainingRepository) ListTrainingExports(
	ctx context.Context,
	limit int,
) ([]*types.TrainingExport, error) {
	query := r.db.WithContext(ctx).
		Model(&types.TrainingExport{}).
		Order("created_at DESC, id ASC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	var exports []*types.TrainingExport
	if err := query.Find(&exports).Error; err != nil {
		return nil, err
	}
	return exports, nil
}

func (r *trainingRepository) CreateModelVersion(
	ctx context.Context,
	mv *types.ModelVersion,
) error {
	if mv == nil {
		return errors.New("model version is required")
	}
	mv.Version = strings.TrimSpace(mv.Version)
	mv.SHA256 = strings.TrimSpace(mv.SHA256)
	mv.CreatedBy = strings.TrimSpace(mv.CreatedBy)
	if mv.Version == "" || mv.SHA256 == "" || mv.CreatedBy == "" {
		return errors.New("version, sha256, and created_by are required")
	}
	if mv.ModelRole == "" {
		mv.ModelRole = types.ModelRoleReranker
	}
	if !mv.ModelRole.IsValid() {
		return fmt.Errorf("invalid model_role %q", mv.ModelRole)
	}
	if mv.State == "" {
		mv.State = types.ModelVersionStateUploaded
	}
	if !mv.State.IsValid() {
		return fmt.Errorf("invalid model_version state %q", mv.State)
	}
	mv.ExportID = trimOptionalStringPtr(mv.ExportID)
	if mv.ID == "" {
		mv.ID = uuid.NewString()
	}
	if mv.CreatedAt.IsZero() {
		mv.CreatedAt = time.Now().UTC()
	}
	return r.db.WithContext(ctx).Create(mv).Error
}

func (r *trainingRepository) GetModelVersion(
	ctx context.Context,
	id string,
) (*types.ModelVersion, error) {
	var mv types.ModelVersion
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&mv).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrModelVersionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &mv, nil
}

func (r *trainingRepository) GetModelVersionByTag(
	ctx context.Context,
	version string,
) (*types.ModelVersion, error) {
	var mv types.ModelVersion
	err := r.db.WithContext(ctx).Where("version = ?", strings.TrimSpace(version)).First(&mv).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrModelVersionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &mv, nil
}

func (r *trainingRepository) GetActiveModelVersion(
	ctx context.Context,
	role types.ModelRole,
) (*types.ModelVersion, error) {
	if !role.IsValid() {
		return nil, fmt.Errorf("invalid model_role %q", role)
	}
	var mv types.ModelVersion
	err := r.db.WithContext(ctx).
		Where("model_role = ? AND state = ?", role, types.ModelVersionStateActive).
		Order("activated_at DESC, created_at DESC, id ASC").
		First(&mv).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrModelVersionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &mv, nil
}

func (r *trainingRepository) ListModelVersions(
	ctx context.Context,
	role types.ModelRole,
) ([]*types.ModelVersion, error) {
	query := r.db.WithContext(ctx).Model(&types.ModelVersion{})
	if role != "" {
		if !role.IsValid() {
			return nil, fmt.Errorf("invalid model_role %q", role)
		}
		query = query.Where("model_role = ?", role)
	}
	var versions []*types.ModelVersion
	if err := query.Order("created_at DESC, id ASC").Find(&versions).Error; err != nil {
		return nil, err
	}
	return versions, nil
}

func (r *trainingRepository) UpdateModelVersionEval(
	ctx context.Context,
	id string,
	state types.ModelVersionState,
	report *types.ModelEvalReport,
) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("model version id is required")
	}
	if !state.IsValid() {
		return fmt.Errorf("invalid model_version state %q", state)
	}

	updates := map[string]any{
		"state": state,
	}
	if report == nil {
		updates["eval_report"] = nil
	} else {
		updates["eval_report"] = *report
	}

	res := r.db.WithContext(ctx).
		Model(&types.ModelVersion{}).
		Where("id = ?", id).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrModelVersionNotFound
	}
	return nil
}

func (r *trainingRepository) ActivateModelVersion(
	ctx context.Context,
	role types.ModelRole,
	id string,
) error {
	if !role.IsValid() {
		return fmt.Errorf("invalid model_role %q", role)
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("model version id is required")
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var target types.ModelVersion
		if err := tx.Where("id = ? AND model_role = ?", id, role).First(&target).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrModelVersionNotFound
			}
			return err
		}

		if err := tx.Model(&types.ModelVersion{}).
			Where("model_role = ? AND state = ? AND id <> ?", role, types.ModelVersionStateActive, id).
			Update("state", types.ModelVersionStateRetired).Error; err != nil {
			return err
		}

		now := time.Now().UTC()
		return tx.Model(&types.ModelVersion{}).
			Where("id = ?", id).
			Updates(map[string]any{
				"state":        types.ModelVersionStateActive,
				"activated_at": &now,
			}).Error
	})
}
