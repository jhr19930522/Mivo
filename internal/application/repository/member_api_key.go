package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

// ErrMemberAPIKeyNotFound indicates that no matching Member API Key exists (or
// that the key belongs to another Member / is already revoked).
var ErrMemberAPIKeyNotFound = errors.New("member api key not found")

type memberAPIKeyRepository struct {
	db *gorm.DB
}

// NewMemberAPIKeyRepository creates a GORM-backed MemberAPIKeyRepository.
func NewMemberAPIKeyRepository(db *gorm.DB) interfaces.MemberAPIKeyRepository {
	return &memberAPIKeyRepository{db: db}
}

func (r *memberAPIKeyRepository) Create(ctx context.Context, key *types.MemberAPIKey) error {
	return r.db.WithContext(ctx).Create(key).Error
}

func (r *memberAPIKeyRepository) GetByHash(ctx context.Context, keyHash string) (*types.MemberAPIKey, error) {
	var key types.MemberAPIKey
	err := r.db.WithContext(ctx).
		Where("key_hash = ?", keyHash).
		First(&key).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrMemberAPIKeyNotFound
	}
	if err != nil {
		return nil, err
	}
	return &key, nil
}

func (r *memberAPIKeyRepository) ListByUser(
	ctx context.Context, tenantID uint64, userID string,
) ([]*types.MemberAPIKey, error) {
	var keys []*types.MemberAPIKey
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND user_id = ?", tenantID, userID).
		Order("created_at DESC, id DESC").
		Find(&keys).Error
	return keys, err
}

func (r *memberAPIKeyRepository) Revoke(
	ctx context.Context, tenantID uint64, userID string, id uint64,
) error {
	now := time.Now().UTC()
	res := r.db.WithContext(ctx).
		Model(&types.MemberAPIKey{}).
		Where("id = ? AND tenant_id = ? AND user_id = ? AND revoked_at IS NULL", id, tenantID, userID).
		Update("revoked_at", &now)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrMemberAPIKeyNotFound
	}
	return nil
}

func (r *memberAPIKeyRepository) UpdateLastUsed(ctx context.Context, id uint64, at time.Time) error {
	utc := at.UTC()
	return r.db.WithContext(ctx).
		Model(&types.MemberAPIKey{}).
		Where("id = ? AND revoked_at IS NULL", id).
		Update("last_used_at", &utc).Error
}
