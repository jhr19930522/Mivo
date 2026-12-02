package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	memberAPIKeyMaxNameLen          = 128
	memberAPIKeyPrefixDisplayLen    = 12
	memberAPIKeyLastUsedMinInterval = time.Minute
)

type memberAPIKeyService struct {
	repo               interfaces.MemberAPIKeyRepository
	kbRepo             interfaces.KnowledgeBaseRepository
	spaceMemberService interfaces.SpaceMemberService
}

// NewMemberAPIKeyService creates Mivo's Member API Key service governing
// personal API Key lifecycle, SHA-256 authentication, and live External API
// Space intersection pre-filtering (ADR-0005).
func NewMemberAPIKeyService(
	repo interfaces.MemberAPIKeyRepository,
	kbRepo interfaces.KnowledgeBaseRepository,
	spaceMemberService interfaces.SpaceMemberService,
) interfaces.MemberAPIKeyService {
	return &memberAPIKeyService{
		repo:               repo,
		kbRepo:             kbRepo,
		spaceMemberService: spaceMemberService,
	}
}

func (s *memberAPIKeyService) CreateMemberAPIKey(
	ctx context.Context, req interfaces.MemberAPIKeyCreateRequest,
) (*interfaces.MemberAPIKeyCreateResult, error) {
	if req.TenantID == 0 {
		return nil, apperrors.NewBadRequestError("workspace context is required")
	}
	userID := strings.TrimSpace(req.UserID)
	if userID == "" || types.IsSyntheticUserID(userID) {
		return nil, apperrors.NewUnauthorizedError("authenticated Member is required")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("API key name is required")
	}
	if len([]rune(name)) > memberAPIKeyMaxNameLen {
		return nil, apperrors.NewBadRequestError("API key name exceeds maximum length")
	}

	var expiresAt *time.Time
	if req.ExpiresAt != nil {
		utc := req.ExpiresAt.UTC()
		if !utc.After(time.Now().UTC()) {
			return nil, apperrors.NewBadRequestError("expires_at must be in the future")
		}
		expiresAt = &utc
	}

	token, err := generateMemberAPIKeyToken()
	if err != nil {
		return nil, err
	}
	prefix := token
	if len(prefix) > memberAPIKeyPrefixDisplayLen {
		prefix = prefix[:memberAPIKeyPrefixDisplayLen]
	}

	key := &types.MemberAPIKey{
		TenantID:  req.TenantID,
		UserID:    userID,
		Name:      name,
		KeyPrefix: prefix,
		KeyHash:   hashMemberAPIKey(token),
		ExpiresAt: expiresAt,
	}
	if err := s.repo.Create(ctx, key); err != nil {
		return nil, err
	}
	return &interfaces.MemberAPIKeyCreateResult{
		APIKey: key,
		Token:  token,
	}, nil
}

func (s *memberAPIKeyService) ListMemberAPIKeys(
	ctx context.Context, tenantID uint64, userID string,
) ([]*types.MemberAPIKey, error) {
	userID = strings.TrimSpace(userID)
	if tenantID == 0 || userID == "" {
		return []*types.MemberAPIKey{}, nil
	}
	return s.repo.ListByUser(ctx, tenantID, userID)
}

func (s *memberAPIKeyService) RevokeMemberAPIKey(
	ctx context.Context, tenantID uint64, userID string, keyID uint64,
) error {
	userID = strings.TrimSpace(userID)
	if tenantID == 0 || userID == "" || keyID == 0 {
		return apprepo.ErrMemberAPIKeyNotFound
	}
	return s.repo.Revoke(ctx, tenantID, userID, keyID)
}

func (s *memberAPIKeyService) AuthenticateMemberAPIKey(
	ctx context.Context, rawKey string,
) (*types.MemberAPIKey, error) {
	rawKey = strings.TrimSpace(rawKey)
	if rawKey == "" {
		return nil, apprepo.ErrMemberAPIKeyNotFound
	}
	key, err := s.repo.GetByHash(ctx, hashMemberAPIKey(rawKey))
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if !key.IsUsable(now) {
		return nil, apprepo.ErrMemberAPIKeyNotFound
	}
	// Update last_used_at synchronously when never set or past the throttle window
	// so first use is immediately observable while high-QPS traffic stays bounded.
	if key.LastUsedAt == nil || now.Sub(key.LastUsedAt.UTC()) >= memberAPIKeyLastUsedMinInterval {
		if updateErr := s.repo.UpdateLastUsed(ctx, key.ID, now); updateErr != nil {
			logger.Warnf(ctx, "failed to update member api key last_used_at (id=%d): %v", key.ID, updateErr)
		} else {
			key.LastUsedAt = &now
		}
	}
	return key, nil
}

// ResolveExternalExposedSpaces dynamically resolves the Member's live readable
// Spaces intersected with `external_api_enabled = true` and
// `space_type != 'personal_vault'` (ADR-0005).
func (s *memberAPIKeyService) ResolveExternalExposedSpaces(
	ctx context.Context, tenantID uint64, userID string,
) ([]*types.KnowledgeBase, error) {
	userID = strings.TrimSpace(userID)
	if s == nil || s.kbRepo == nil || tenantID == 0 || userID == "" || types.IsSyntheticUserID(userID) {
		return []*types.KnowledgeBase{}, nil
	}

	kbs, err := s.kbRepo.ListKnowledgeBasesByTenantID(ctx, tenantID)
	if err != nil {
		return nil, err
	}

	var roleMap map[string]types.SpaceRole
	if s.spaceMemberService != nil {
		roleMap, err = s.spaceMemberService.ListMemberRolesByUser(ctx, userID)
		if err != nil {
			return nil, err
		}
	}

	exposed := make([]*types.KnowledgeBase, 0, len(kbs))
	for _, kb := range kbs {
		if kb == nil || !kb.ExternalAPIEnabled || kb.SpaceType == types.SpaceTypePersonalVault {
			continue
		}
		switch kb.SpaceType {
		case types.SpaceTypePublicPlaza:
			role := types.SpaceRoleContributor
			if r, ok := roleMap[kb.ID]; ok && r.IsValid() {
				role = r
			} else if kb.CreatorID != "" && kb.CreatorID == userID {
				role = types.SpaceRoleSpaceAdmin
			}
			kb.MyRole = role
			kb.EnsureDefaults()
			exposed = append(exposed, kb)
		default:
			if r, ok := roleMap[kb.ID]; ok && r.IsValid() {
				kb.MyRole = r
				kb.EnsureDefaults()
				exposed = append(exposed, kb)
			} else if kb.CreatorID != "" && kb.CreatorID == userID {
				kb.MyRole = types.SpaceRoleSpaceAdmin
				kb.EnsureDefaults()
				exposed = append(exposed, kb)
			}
		}
	}
	return exposed, nil
}

// ResolveExternalExposedSpaceIDs returns the live Space IDs eligible under ADR-0005.
func (s *memberAPIKeyService) ResolveExternalExposedSpaceIDs(
	ctx context.Context, tenantID uint64, userID string,
) ([]string, error) {
	spaces, err := s.ResolveExternalExposedSpaces(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(spaces))
	for _, sp := range spaces {
		if sp != nil && sp.ID != "" {
			ids = append(ids, sp.ID)
		}
	}
	return ids, nil
}

func generateMemberAPIKeyToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", errors.New("failed to generate member API key token")
	}
	return types.MemberAPIKeyTokenPrefix + base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func hashMemberAPIKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
