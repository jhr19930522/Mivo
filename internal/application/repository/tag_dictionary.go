package repository

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

type globalTagDictionaryRepository struct {
	db *gorm.DB
}

// NewGlobalTagDictionaryRepository constructs a GORM-backed GlobalTagDictionaryRepository.
func NewGlobalTagDictionaryRepository(db *gorm.DB) interfaces.GlobalTagDictionaryRepository {
	return &globalTagDictionaryRepository{db: db}
}

func (r *globalTagDictionaryRepository) Create(ctx context.Context, entry *types.GlobalTagDictionaryEntry) error {
	return r.db.WithContext(ctx).Create(entry).Error
}

func (r *globalTagDictionaryRepository) Update(ctx context.Context, entry *types.GlobalTagDictionaryEntry) error {
	return r.db.WithContext(ctx).Save(entry).Error
}

func (r *globalTagDictionaryRepository) Delete(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&types.GlobalTagDictionaryEntry{}).Error
}

func (r *globalTagDictionaryRepository) GetByID(ctx context.Context, id string) (*types.GlobalTagDictionaryEntry, error) {
	var entry types.GlobalTagDictionaryEntry
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&entry).Error; err != nil {
		return nil, err
	}
	return &entry, nil
}

func (r *globalTagDictionaryRepository) GetByName(ctx context.Context, name string) (*types.GlobalTagDictionaryEntry, error) {
	var entry types.GlobalTagDictionaryEntry
	normalized := strings.ToLower(strings.TrimSpace(name))
	if err := r.db.WithContext(ctx).
		Where("LOWER(name) = ?", normalized).
		First(&entry).Error; err != nil {
		return nil, err
	}
	return &entry, nil
}

func (r *globalTagDictionaryRepository) List(
	ctx context.Context,
	keyword string,
	category string,
) ([]*types.GlobalTagDictionaryEntry, error) {
	query := r.db.WithContext(ctx).Model(&types.GlobalTagDictionaryEntry{})

	if cat := strings.TrimSpace(category); cat != "" {
		query = query.Where("LOWER(category) = ?", strings.ToLower(cat))
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		escaped := strings.ToLower(escapeLikeKeyword(kw))
		pattern := "%" + escaped + "%"
		query = query.Where(
			"(LOWER(name) LIKE ? ESCAPE ? OR LOWER(category) LIKE ? ESCAPE ? OR LOWER(description) LIKE ? ESCAPE ?)",
			pattern, likeEscapeChar, pattern, likeEscapeChar, pattern, likeEscapeChar,
		)
	}

	var entries []*types.GlobalTagDictionaryEntry
	if err := query.
		Order("sort_order ASC, category ASC, LOWER(name) ASC, created_at DESC").
		Find(&entries).Error; err != nil {
		return nil, err
	}
	return entries, nil
}
