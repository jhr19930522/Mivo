package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	defaultPublicPlazaName   = "Public Plaza"
	defaultPersonalVaultName = "Personal Vault"
)

type spaceMemberService struct {
	repo             interfaces.SpaceMemberRepository
	kbRepo           interfaces.KnowledgeBaseRepository
	userRepo         interfaces.UserRepository
	tenantMemberRepo interfaces.TenantMemberRepository

	provisionMu sync.Mutex
}

// NewSpaceMemberService creates a new SpaceMemberService governing Mivo's
// three-tier Space provisioning and four-tier Space Role RBAC assignments.
func NewSpaceMemberService(
	repo interfaces.SpaceMemberRepository,
	kbRepo interfaces.KnowledgeBaseRepository,
	userRepo interfaces.UserRepository,
	tenantMemberRepo interfaces.TenantMemberRepository,
) interfaces.SpaceMemberService {
	return &spaceMemberService{
		repo:             repo,
		kbRepo:           kbRepo,
		userRepo:         userRepo,
		tenantMemberRepo: tenantMemberRepo,
	}
}

func (s *spaceMemberService) GetMemberRole(
	ctx context.Context, spaceID, userID string,
) (types.SpaceRole, bool, error) {
	if s == nil || s.repo == nil || spaceID == "" || userID == "" {
		return "", false, nil
	}
	member, err := s.repo.GetBySpaceAndUser(ctx, spaceID, userID)
	if err != nil {
		if errors.Is(err, apprepo.ErrSpaceMemberNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	return member.Role, true, nil
}

func (s *spaceMemberService) ResolveEffectiveRole(
	ctx context.Context, kb *types.KnowledgeBase, userID string,
) (types.SpaceRole, bool, error) {
	if kb == nil || userID == "" || types.IsSyntheticUserID(userID) {
		return "", false, nil
	}
	var explicitRole types.SpaceRole
	var hasExplicit bool
	if kb.SpaceType != types.SpaceTypePersonalVault {
		var err error
		explicitRole, hasExplicit, err = s.GetMemberRole(ctx, kb.ID, userID)
		if err != nil {
			return "", false, err
		}
	}
	privilegedPlazaAdmin := false
	if kb.SpaceType == types.SpaceTypePublicPlaza {
		caller := types.CallerFromContext(ctx)
		if caller.UserID == userID && types.IsPublicPlazaWorkspaceAdmin(ctx, caller) {
			privilegedPlazaAdmin = true
		} else if !types.IsMemberAPIKeyContext(ctx) {
			privilegedPlazaAdmin = s.isPublicPlazaAdminUser(ctx, userID, kb.TenantID)
		}
	}
	role, ok := types.ResolveSpaceMemberRole(kb, userID, explicitRole, hasExplicit, privilegedPlazaAdmin)
	return role, ok, nil
}

// isPublicPlazaAdminUser reports whether userID is a System Admin
// (IsSystemAdmin / CanAccessAllTenants) or holds workspace Owner/Admin role in
// tenantID. This applies ONLY to default Public Plaza governance and never
// bypasses Personal Vault or Department/Project Space isolation.
func (s *spaceMemberService) isPublicPlazaAdminUser(
	ctx context.Context, userID string, tenantID uint64,
) bool {
	if s == nil || userID == "" || types.IsSyntheticUserID(userID) {
		return false
	}
	if s.userRepo != nil {
		if u, err := s.userRepo.GetUserByID(ctx, userID); err == nil && u != nil && u.IsActive {
			if u.IsSystemAdmin || u.CanAccessAllTenants {
				return true
			}
		}
	}
	if s.tenantMemberRepo != nil && tenantID > 0 {
		if tm, err := s.tenantMemberRepo.Get(ctx, userID, tenantID); err == nil && tm != nil &&
			tm.Status == types.TenantMemberStatusActive &&
			(tm.Role == types.TenantRoleOwner || tm.Role == types.TenantRoleAdmin) {
			return true
		}
	}
	return false
}

func (s *spaceMemberService) EnsureMemberDefaultSpaces(
	ctx context.Context, userID string, tenantID uint64,
) error {
	if s == nil || s.repo == nil || s.kbRepo == nil {
		return nil
	}
	if userID == "" || types.IsSyntheticUserID(userID) || tenantID == 0 {
		return nil
	}

	s.provisionMu.Lock()
	defer s.provisionMu.Unlock()

	kbs, err := s.kbRepo.ListKnowledgeBasesByTenantID(ctx, tenantID)
	if err != nil {
		return err
	}

	var plaza *types.KnowledgeBase
	var vault *types.KnowledgeBase
	for _, kb := range kbs {
		if kb == nil {
			continue
		}
		if kb.SpaceType == types.SpaceTypePublicPlaza && plaza == nil {
			plaza = kb
		}
		if kb.SpaceType == types.SpaceTypePersonalVault && kb.CreatorID == userID && vault == nil {
			vault = kb
		}
	}

	now := time.Now()
	if plaza == nil {
		plaza = &types.KnowledgeBase{
			ID:        uuid.New().String(),
			Name:      defaultPublicPlazaName,
			Type:      types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypePublicPlaza,
			TenantID:  tenantID,
			CreatedAt: now,
			UpdatedAt: now,
		}
		plaza.EnsureDefaults()
		if err := s.kbRepo.CreateKnowledgeBase(ctx, plaza); err != nil {
			return err
		}
	}
	defaultPlazaRole := types.SpaceRoleContributor
	if s.isPublicPlazaAdminUser(ctx, userID, tenantID) ||
		(types.CallerFromContext(ctx).UserID == userID && types.IsPublicPlazaWorkspaceAdmin(ctx, types.CallerFromContext(ctx))) {
		defaultPlazaRole = types.SpaceRoleSpaceAdmin
	}
	if defaultPlazaRole == types.SpaceRoleSpaceAdmin {
		adminCount, countErr := s.repo.CountBySpaceAndRole(ctx, plaza.ID, types.SpaceRoleSpaceAdmin)
		if countErr != nil {
			return countErr
		}
		if adminCount == 0 {
			// Heal an orphaned Public Plaza that has zero Space Admins (e.g., if
			// an Owner was previously enrolled as Contributor).
			if err := s.repo.Upsert(ctx, &types.SpaceMember{
				SpaceID: plaza.ID,
				UserID:  userID,
				Role:    types.SpaceRoleSpaceAdmin,
			}); err != nil {
				return err
			}
		} else if _, err := s.repo.EnsureRoleIfAbsent(ctx, plaza.ID, userID, types.SpaceRoleSpaceAdmin); err != nil {
			return err
		}
	} else {
		if _, err := s.repo.EnsureRoleIfAbsent(ctx, plaza.ID, userID, types.SpaceRoleContributor); err != nil {
			return err
		}
	}

	if vault == nil {
		vault = &types.KnowledgeBase{
			ID:        uuid.New().String(),
			Name:      defaultPersonalVaultName,
			Type:      types.KnowledgeBaseTypeDocument,
			SpaceType: types.SpaceTypePersonalVault,
			TenantID:  tenantID,
			CreatorID: userID,
			CreatedAt: now,
			UpdatedAt: now,
		}
		vault.EnsureDefaults()
		if err := s.kbRepo.CreateKnowledgeBase(ctx, vault); err != nil {
			return err
		}
	}
	if _, err := s.repo.EnsureRoleIfAbsent(ctx, vault.ID, userID, types.SpaceRoleSpaceAdmin); err != nil {
		return err
	}

	return nil
}

func (s *spaceMemberService) EnsureCreatorSpaceAdmin(
	ctx context.Context, spaceID, userID string,
) error {
	if s == nil || s.repo == nil || spaceID == "" || userID == "" || types.IsSyntheticUserID(userID) {
		return nil
	}
	_, err := s.repo.EnsureRoleIfAbsent(ctx, spaceID, userID, types.SpaceRoleSpaceAdmin)
	return err
}

func (s *spaceMemberService) ListMemberRolesByUser(
	ctx context.Context, userID string,
) (map[string]types.SpaceRole, error) {
	out := make(map[string]types.SpaceRole)
	if s == nil || s.repo == nil || userID == "" {
		return out, nil
	}
	rows, err := s.repo.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row != nil && row.SpaceID != "" && row.Role.IsValid() {
			out[row.SpaceID] = row.Role
		}
	}
	return out, nil
}

func (s *spaceMemberService) ListSpaceMembers(
	ctx context.Context, spaceID string,
) ([]*types.SpaceMemberResponse, error) {
	if spaceID == "" {
		return nil, apperrors.NewBadRequestError("space_id is required")
	}
	if _, err := s.requireSpace(ctx, spaceID); err != nil {
		return nil, err
	}
	members, err := s.repo.ListBySpace(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(members))
	for _, m := range members {
		ids = append(ids, m.UserID)
	}
	var users map[string]*types.User
	if s.userRepo != nil && len(ids) > 0 {
		users, _ = s.userRepo.GetUsersByIDs(ctx, ids)
	}
	resp := make([]*types.SpaceMemberResponse, 0, len(members))
	for _, m := range members {
		entry := &types.SpaceMemberResponse{
			SpaceID:   m.SpaceID,
			UserID:    m.UserID,
			Role:      m.Role,
			CreatedAt: m.CreatedAt,
			UpdatedAt: m.UpdatedAt,
		}
		if u := users[m.UserID]; u != nil {
			entry.Email = u.Email
			entry.Username = u.Username
			entry.Avatar = u.Avatar
		}
		resp = append(resp, entry)
	}
	return resp, nil
}

func (s *spaceMemberService) UpsertSpaceMember(
	ctx context.Context, spaceID, userID string, role types.SpaceRole,
) (*types.SpaceMemberResponse, error) {
	if !role.IsValid() {
		return nil, apperrors.NewBadRequestError("invalid space role: must be space_admin, editor, contributor, or viewer")
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, apperrors.NewBadRequestError("user_id is required")
	}
	kb, err := s.requireSpace(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	if kb.SpaceType == types.SpaceTypePersonalVault {
		return nil, apperrors.NewBadRequestError("Personal Vault cannot have additional members")
	}
	var targetUser *types.User
	if s.userRepo != nil {
		u, uErr := s.userRepo.GetUserByID(ctx, userID)
		if uErr != nil {
			if errors.Is(uErr, apprepo.ErrUserNotFound) || errors.Is(uErr, gorm.ErrRecordNotFound) {
				return nil, apperrors.NewNotFoundError("member not found")
			}
			return nil, uErr
		}
		if u == nil || !u.IsActive {
			return nil, apperrors.NewNotFoundError("member not found")
		}
		targetUser = u
	}
	if err := s.requireActiveTenantMember(ctx, userID, kb.TenantID, targetUser); err != nil {
		return nil, err
	}

	// Guard against demoting the last Space Admin via upsert.
	if role != types.SpaceRoleSpaceAdmin {
		if existing, getErr := s.repo.GetBySpaceAndUser(ctx, spaceID, userID); getErr == nil && existing.Role == types.SpaceRoleSpaceAdmin {
			if err := s.ensureAnotherSpaceAdminRemains(ctx, spaceID); err != nil {
				return nil, err
			}
		}
	}

	row := &types.SpaceMember{
		SpaceID: spaceID,
		UserID:  userID,
		Role:    role,
	}
	if err := s.repo.Upsert(ctx, row); err != nil {
		return nil, err
	}
	return buildSpaceMemberResponse(row, targetUser), nil
}

func (s *spaceMemberService) UpsertSpaceMemberByEmail(
	ctx context.Context, spaceID, email string, role types.SpaceRole,
) (*types.SpaceMemberResponse, error) {
	if !role.IsValid() {
		return nil, apperrors.NewBadRequestError("invalid space role: must be space_admin, editor, contributor, or viewer")
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return nil, apperrors.NewBadRequestError("email or user_id is required")
	}
	if s.userRepo == nil {
		return nil, apperrors.NewInternalServerError("user lookup unavailable")
	}
	kb, err := s.requireSpace(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	if kb.SpaceType == types.SpaceTypePersonalVault {
		return nil, apperrors.NewBadRequestError("Personal Vault cannot have additional members")
	}
	user, err := s.userRepo.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, apprepo.ErrUserNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.NewNotFoundError("member not found")
		}
		return nil, err
	}
	if user == nil || !user.IsActive {
		return nil, apperrors.NewNotFoundError("member not found")
	}
	if err := s.requireActiveTenantMember(ctx, user.ID, kb.TenantID, user); err != nil {
		return nil, err
	}
	return s.UpsertSpaceMember(ctx, spaceID, user.ID, role)
}

// requireActiveTenantMember verifies that userID holds an active membership in
// tenantID before allowing Space Role assignment, returning a uniform
// "member not found" error so foreign-tenant accounts or emails cannot be
// enumerated or inserted into another tenant's Space (GLOSSARY.md, ADR-0002).
func (s *spaceMemberService) requireActiveTenantMember(
	ctx context.Context, userID string, tenantID uint64, user *types.User,
) error {
	if tenantID == 0 {
		return apperrors.NewNotFoundError("member not found")
	}
	if s.tenantMemberRepo != nil {
		tm, err := s.tenantMemberRepo.Get(ctx, userID, tenantID)
		if err != nil {
			return err
		}
		if tm == nil || tm.Status != types.TenantMemberStatusActive {
			return apperrors.NewNotFoundError("member not found")
		}
		return nil
	}
	if user != nil && user.TenantID != tenantID {
		return apperrors.NewNotFoundError("member not found")
	}
	return nil
}

func (s *spaceMemberService) UpdateSpaceMemberRole(
	ctx context.Context, spaceID, userID string, role types.SpaceRole,
) (*types.SpaceMemberResponse, error) {
	if !role.IsValid() {
		return nil, apperrors.NewBadRequestError("invalid space role: must be space_admin, editor, contributor, or viewer")
	}
	kb, err := s.requireSpace(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	if kb.SpaceType == types.SpaceTypePersonalVault {
		return nil, apperrors.NewBadRequestError("Personal Vault roles cannot be modified")
	}
	existing, err := s.repo.GetBySpaceAndUser(ctx, spaceID, userID)
	if err != nil {
		if errors.Is(err, apprepo.ErrSpaceMemberNotFound) {
			return nil, apperrors.NewNotFoundError("space member not found")
		}
		return nil, err
	}
	if existing.Role == types.SpaceRoleSpaceAdmin && role != types.SpaceRoleSpaceAdmin {
		if err := s.ensureAnotherSpaceAdminRemains(ctx, spaceID); err != nil {
			return nil, err
		}
	}
	if err := s.repo.UpdateRole(ctx, spaceID, userID, role); err != nil {
		return nil, err
	}
	existing.Role = role
	existing.UpdatedAt = time.Now()
	var targetUser *types.User
	if s.userRepo != nil {
		targetUser, _ = s.userRepo.GetUserByID(ctx, userID)
	}
	return buildSpaceMemberResponse(existing, targetUser), nil
}

func (s *spaceMemberService) RemoveSpaceMember(
	ctx context.Context, spaceID, userID string,
) error {
	kb, err := s.requireSpace(ctx, spaceID)
	if err != nil {
		return err
	}
	if kb.SpaceType == types.SpaceTypePersonalVault {
		return apperrors.NewBadRequestError("Personal Vault owner cannot be removed")
	}
	existing, err := s.repo.GetBySpaceAndUser(ctx, spaceID, userID)
	if err != nil {
		if errors.Is(err, apprepo.ErrSpaceMemberNotFound) {
			return apperrors.NewNotFoundError("space member not found")
		}
		return err
	}
	if existing.Role == types.SpaceRoleSpaceAdmin {
		if err := s.ensureAnotherSpaceAdminRemains(ctx, spaceID); err != nil {
			return err
		}
	}
	return s.repo.Delete(ctx, spaceID, userID)
}

func (s *spaceMemberService) requireSpace(ctx context.Context, spaceID string) (*types.KnowledgeBase, error) {
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, spaceID)
	if err != nil {
		if errors.Is(err, apprepo.ErrKnowledgeBaseNotFound) {
			return nil, apperrors.NewNotFoundError("space not found")
		}
		return nil, err
	}
	if kb == nil {
		return nil, apperrors.NewNotFoundError("space not found")
	}
	return kb, nil
}

func (s *spaceMemberService) ensureAnotherSpaceAdminRemains(ctx context.Context, spaceID string) error {
	count, err := s.repo.CountBySpaceAndRole(ctx, spaceID, types.SpaceRoleSpaceAdmin)
	if err != nil {
		return err
	}
	if count <= 1 {
		return apperrors.NewBadRequestError("cannot remove or demote the last Space Admin")
	}
	return nil
}

func buildSpaceMemberResponse(member *types.SpaceMember, user *types.User) *types.SpaceMemberResponse {
	resp := &types.SpaceMemberResponse{
		SpaceID:   member.SpaceID,
		UserID:    member.UserID,
		Role:      member.Role,
		CreatedAt: member.CreatedAt,
		UpdatedAt: member.UpdatedAt,
	}
	if user != nil {
		resp.Email = user.Email
		resp.Username = user.Username
		resp.Avatar = user.Avatar
	}
	return resp
}
