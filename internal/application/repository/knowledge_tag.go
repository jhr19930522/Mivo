package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SetKnowledgeTags reconciles the tags for a single knowledge entry.
// Kept existing relations retain their original provenance ("manual" or "ai")
// and timestamp; newly added relations are recorded as "manual".
func (r *knowledgeRepository) SetKnowledgeTags(
	ctx context.Context,
	knowledgeID string,
	tagIDs []string,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		seen := make(map[string]struct{}, len(tagIDs))
		unique := make([]string, 0, len(tagIDs))
		for _, tagID := range tagIDs {
			if tagID == "" {
				continue
			}
			if _, dup := seen[tagID]; dup {
				continue
			}
			seen[tagID] = struct{}{}
			unique = append(unique, tagID)
		}

		if len(unique) == 0 {
			return tx.Where("knowledge_id = ?", knowledgeID).
				Delete(&types.KnowledgeTagRelation{}).Error
		}

		var existing []types.KnowledgeTagRelation
		if err := tx.Where("knowledge_id = ?", knowledgeID).Find(&existing).Error; err != nil {
			return err
		}
		existingSet := make(map[string]struct{}, len(existing))
		for _, rel := range existing {
			existingSet[rel.TagID] = struct{}{}
		}

		// Delete only relations removed by the caller so kept AI tags preserve their source='ai'.
		if err := tx.Where("knowledge_id = ? AND tag_id NOT IN ?", knowledgeID, unique).
			Delete(&types.KnowledgeTagRelation{}).Error; err != nil {
			return err
		}

		now := time.Now()
		toInsert := make([]types.KnowledgeTagRelation, 0, len(unique))
		for _, tagID := range unique {
			if _, alreadyAttached := existingSet[tagID]; alreadyAttached {
				continue
			}
			toInsert = append(toInsert, types.KnowledgeTagRelation{
				KnowledgeID: knowledgeID,
				TagID:       tagID,
				Source:      types.TagSourceManual,
				CreatedAt:   now,
			})
		}
		if len(toInsert) == 0 {
			return nil
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&toInsert).Error
	})
}

// AddKnowledgeTagRelations incrementally adds validated AI-assigned relations
// and never removes or overwrites existing manual tags.
func (r *knowledgeRepository) AddKnowledgeTagRelations(
	ctx context.Context,
	tenantID uint64,
	kbID, knowledgeID string,
	tagIDs []string,
) error {
	return r.AddKnowledgeTagRelationsWithSource(ctx, tenantID, kbID, knowledgeID, tagIDs, types.TagSourceAI)
}

// AddKnowledgeTagRelationsWithSource incrementally adds validated relations with
// the given provenance ("manual" or "ai") via deduplicated union merge.
// The composite primary key plus DO NOTHING guarantees existing manual tags are
// never overwritten or deleted, and retries remain idempotent.
func (r *knowledgeRepository) AddKnowledgeTagRelationsWithSource(
	ctx context.Context,
	tenantID uint64,
	kbID, knowledgeID string,
	tagIDs []string,
	source string,
) error {
	if source == "" {
		source = types.TagSourceManual
	}
	if !types.IsValidTagSource(source) {
		return fmt.Errorf("invalid tag relation source %q", source)
	}
	seen := make(map[string]struct{}, len(tagIDs))
	unique := make([]string, 0, len(tagIDs))
	for _, id := range tagIDs {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return nil
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var knowledgeCount int64
		if err := tx.Model(&types.Knowledge{}).
			Where("id = ? AND tenant_id = ? AND knowledge_base_id = ? AND deleted_at IS NULL", knowledgeID, tenantID, kbID).
			Where("parse_status NOT IN ?", []string{
				types.ParseStatusCancelled,
				types.ParseStatusDeleting,
				types.ParseStatusFailed,
				types.ParseStatusFailedIndex,
			}).
			Count(&knowledgeCount).Error; err != nil {
			return err
		}
		if knowledgeCount != 1 {
			return fmt.Errorf("knowledge %s does not belong to tenant %d and knowledge base %s", knowledgeID, tenantID, kbID)
		}

		var tagCount int64
		if err := tx.Model(&types.KnowledgeTag{}).
			Where("tenant_id = ? AND knowledge_base_id = ? AND id IN ?", tenantID, kbID, unique).
			Count(&tagCount).Error; err != nil {
			return err
		}
		if tagCount != int64(len(unique)) {
			return fmt.Errorf("one or more tags do not belong to tenant %d and knowledge base %s", tenantID, kbID)
		}

		now := time.Now()
		relations := make([]types.KnowledgeTagRelation, 0, len(unique))
		for _, tagID := range unique {
			relations = append(relations, types.KnowledgeTagRelation{
				KnowledgeID: knowledgeID,
				TagID:       tagID,
				Source:      source,
				CreatedAt:   now,
			})
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&relations).Error
	})
}

// GetKnowledgeTags returns tags (with relation provenance) for multiple knowledge IDs.
// The result is a map from knowledge ID to its tag list.
func (r *knowledgeRepository) GetKnowledgeTags(
	ctx context.Context,
	knowledgeIDs []string,
) (map[string][]*types.KnowledgeTag, error) {
	result := make(map[string][]*types.KnowledgeTag)
	if len(knowledgeIDs) == 0 {
		return result, nil
	}

	// Query relations and join with knowledge_tags to get full tag info + provenance
	type relationWithTag struct {
		KnowledgeID string `gorm:"column:knowledge_id"`
		TagSource   string `gorm:"column:tag_source"`
		types.KnowledgeTag
	}
	var rows []relationWithTag
	if err := r.db.WithContext(ctx).
		Table("knowledge_tag_relations AS ktr").
		Select("ktr.knowledge_id, ktr.source AS tag_source, kt.id, kt.seq_id, kt.tenant_id, kt.knowledge_base_id, kt.name, kt.color, kt.sort_order, kt.created_at, kt.updated_at").
		Joins("JOIN knowledge_tags AS kt ON ktr.tag_id = kt.id").
		Where("ktr.knowledge_id IN (?)", knowledgeIDs).
		Find(&rows).Error; err != nil {
		return nil, err
	}

	for _, row := range rows {
		tag := row.KnowledgeTag
		if row.TagSource != "" {
			tag.Source = row.TagSource
		} else {
			tag.Source = types.TagSourceManual
		}
		result[row.KnowledgeID] = append(result[row.KnowledgeID], &tag)
	}
	return result, nil
}

// DeleteKnowledgeTagRelations deletes all tag relations for a knowledge entry.
func (r *knowledgeRepository) DeleteKnowledgeTagRelations(
	ctx context.Context,
	knowledgeID string,
) error {
	return r.db.WithContext(ctx).
		Where("knowledge_id = ?", knowledgeID).
		Delete(&types.KnowledgeTagRelation{}).Error
}
