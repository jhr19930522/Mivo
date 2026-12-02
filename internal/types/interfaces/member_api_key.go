package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// MemberAPIKeyCreateRequest describes the inputs to issue a personal Member API Key.
type MemberAPIKeyCreateRequest struct {
	TenantID  uint64
	UserID    string
	Name      string
	ExpiresAt *time.Time
}

// MemberAPIKeyCreateResult wraps the newly persisted MemberAPIKey metadata and
// the one-time plaintext Token returned solely at creation time.
type MemberAPIKeyCreateResult struct {
	APIKey *types.MemberAPIKey
	Token  string
}

// MemberAPIKeyRepository persists Member-owned API Keys in member_api_keys.
type MemberAPIKeyRepository interface {
	Create(ctx context.Context, key *types.MemberAPIKey) error
	GetByHash(ctx context.Context, keyHash string) (*types.MemberAPIKey, error)
	ListByUser(ctx context.Context, tenantID uint64, userID string) ([]*types.MemberAPIKey, error)
	Revoke(ctx context.Context, tenantID uint64, userID string, id uint64) error
	UpdateLastUsed(ctx context.Context, id uint64, at time.Time) error
}

// MemberAPIKeyService governs Member API Key lifecycle, authentication, and
// live External API Space intersection pre-filtering (ADR-0005).
//
// AuthenticateMemberAPIKey, ResolveExternalExposedSpaces, and
// ResolveExternalExposedSpaceIDs are designed for direct reuse by both HTTP
// REST retrieval endpoints (#9) and Mivo's built-in Go MCP Server (#10).
type MemberAPIKeyService interface {
	CreateMemberAPIKey(ctx context.Context, req MemberAPIKeyCreateRequest) (*MemberAPIKeyCreateResult, error)
	ListMemberAPIKeys(ctx context.Context, tenantID uint64, userID string) ([]*types.MemberAPIKey, error)
	RevokeMemberAPIKey(ctx context.Context, tenantID uint64, userID string, keyID uint64) error

	// AuthenticateMemberAPIKey verifies rawKey by SHA-256 hash lookup, rejects
	// revoked or expired keys, updates last_used_at, and returns key metadata.
	AuthenticateMemberAPIKey(ctx context.Context, rawKey string) (*types.MemberAPIKey, error)

	// ResolveExternalExposedSpaces dynamically resolves the Member's currently
	// queryable Spaces under ADR-0005:
	//   Member readable Spaces ∩ external_api_enabled = true ∩ space_type != 'personal_vault'
	ResolveExternalExposedSpaces(ctx context.Context, tenantID uint64, userID string) ([]*types.KnowledgeBase, error)

	// ResolveExternalExposedSpaceIDs returns the Space IDs from ResolveExternalExposedSpaces.
	ResolveExternalExposedSpaceIDs(ctx context.Context, tenantID uint64, userID string) ([]string, error)
}
