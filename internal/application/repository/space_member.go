package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

// ErrSpaceMemberNotFound is returned when no active space_members row matches.
var ErrSpaceMemberNotFound = errors.New("space member not found")

type spaceMemberRepository struct {
	db *gorm.DB
}

// NewSpaceMemberRepository constructs a GORM-backed SpaceMemberRepository.
func NewSpaceMemberRepository(db *gorm.DB) interfaces.SpaceMemberRepository {
	return &spaceMemberRepository{db: db}
}

func (r *spaceMemberRepository) Upsert(ctx context.Context, member *types.SpaceMember) error {
	if member == nil || member.SpaceID == "" || member.UserID == "" {
		return errors.New("space_id and user_id are required")
	}
	now := time.Now()
	var existing types.SpaceMember
	err := r.db.WithContext(ctx).
		Where("space_id = ? AND user_id = ?", member.SpaceID, member.UserID).
		First(&existing).Error
	if err == nil {
		existing.Role = member.Role
		existing.UpdatedAt = now
		if saveErr := r.db.WithContext(ctx).Save(&existing).Error; saveErr != nil {
			return saveErr
		}
		*member = existing
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if member.CreatedAt.IsZero() {
		member.CreatedAt = now
	}
	member.UpdatedAt = now
	return r.db.WithContext(ctx).Create(member).Error
}

func (r *spaceMemberRepository) EnsureRoleIfAbsent(
	ctx context.Context, spaceID, userID string, role types.SpaceRole,
) (*types.SpaceMember, error) {
	if spaceID == "" || userID == "" {
		return nil, errors.New("space_id and user_id are required")
	}
	var existing types.SpaceMember
	err := r.db.WithContext(ctx).
		Where("space_id = ? AND user_id = ?", spaceID, userID).
		First(&existing).Error
	if err == nil {
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	now := time.Now()
	row := &types.SpaceMember{
		SpaceID:   spaceID,
		UserID:    userID,
		Role:      role,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if createErr := r.db.WithContext(ctx).Create(row).Error; createErr != nil {
		// Handle concurrent insert race gracefully by re-reading.
		var raced types.SpaceMember
		if readErr := r.db.WithContext(ctx).
			Where("space_id = ? AND user_id = ?", spaceID, userID).
			First(&raced).Error; readErr == nil {
			return &raced, nil
		}
		return nil, createErr
	}
	return row, nil
}

func (r *spaceMemberRepository) GetBySpaceAndUser(
	ctx context.Context, spaceID, userID string,
) (*types.SpaceMember, error) {
	var member types.SpaceMember
	err := r.db.WithContext(ctx).
		Where("space_id = ? AND user_id = ?", spaceID, userID).
		First(&member).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSpaceMemberNotFound
		}
		return nil, err
	}
	return &member, nil
}

func (r *spaceMemberRepository) ListBySpace(ctx context.Context, spaceID string) ([]*types.SpaceMember, error) {
	var members []*types.SpaceMember
	if err := r.db.WithContext(ctx).
		Where("space_id = ?", spaceID).
		Order("created_at ASC, id ASC").
		Find(&members).Error; err != nil {
		return nil, err
	}
	return members, nil
}

func (r *spaceMemberRepository) ListByUser(ctx context.Context, userID string) ([]*types.SpaceMember, error) {
	var members []*types.SpaceMember
	if err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("created_at ASC, id ASC").
		Find(&members).Error; err != nil {
		return nil, err
	}
	return members, nil
}

func (r *spaceMemberRepository) UpdateRole(
	ctx context.Context, spaceID, userID string, role types.SpaceRole,
) error {
	res := r.db.WithContext(ctx).
		Model(&types.SpaceMember{}).
		Where("space_id = ? AND user_id = ?", spaceID, userID).
		Updates(map[string]interface{}{
			"role":       role,
			"updated_at": time.Now(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrSpaceMemberNotFound
	}
	return nil
}

func (r *spaceMemberRepository) Delete(ctx context.Context, spaceID, userID string) error {
	res := r.db.WithContext(ctx).
		Where("space_id = ? AND user_id = ?", spaceID, userID).
		Delete(&types.SpaceMember{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrSpaceMemberNotFound
	}
	return nil
}

func (r *spaceMemberRepository) CountBySpaceAndRole(
	ctx context.Context, spaceID string, role types.SpaceRole,
) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&types.SpaceMember{}).
		Where("space_id = ? AND role = ?", spaceID, role).
		Count(&count).Error
	return count, err
}
