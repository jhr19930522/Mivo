package types

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
)

// MemberAPIKeyTokenPrefix prefixes every Mivo Member-issued API Key token.
// Plaintext tokens are returned once on creation and never persisted.
const MemberAPIKeyTokenPrefix = "mvk_"

// MemberAPIKeyStatus classifies the current lifecycle state of a Member API Key.
type MemberAPIKeyStatus string

const (
	MemberAPIKeyStatusActive  MemberAPIKeyStatus = "active"
	MemberAPIKeyStatusExpired MemberAPIKeyStatus = "expired"
	MemberAPIKeyStatusRevoked MemberAPIKeyStatus = "revoked"
)

// MemberAPIKey is a personal, revocable credential owned by a Member (ADR-0005).
// External calls authenticated by a Member API Key are strictly read-only and
// dynamically pre-filtered to:
//
//	Member readable Spaces ∩ external_api_enabled = true ∩ space_type != 'personal_vault'
//
// Plaintext tokens are NEVER stored; only a short display prefix and a unique
// SHA-256 hash (`key_hash`) are persisted.
type MemberAPIKey struct {
	ID         uint64         `json:"id" gorm:"primaryKey;autoIncrement"`
	TenantID   uint64         `json:"tenant_id" gorm:"not null;index"`
	UserID     string         `json:"user_id" gorm:"type:varchar(36);not null;index"`
	Name       string         `json:"name" gorm:"type:varchar(128);not null"`
	KeyPrefix  string         `json:"key_prefix" gorm:"type:varchar(24);not null"`
	KeyHash    string         `json:"-" gorm:"type:varchar(64);not null;uniqueIndex"`
	ExpiresAt  *time.Time     `json:"expires_at,omitempty"`
	RevokedAt  *time.Time     `json:"revoked_at,omitempty" gorm:"index"`
	LastUsedAt *time.Time     `json:"last_used_at,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
	DeletedAt  gorm.DeletedAt `json:"-" gorm:"index"`
}

// TableName binds MemberAPIKey to the dedicated member_api_keys table.
func (MemberAPIKey) TableName() string {
	return "member_api_keys"
}

// Status computes the key's lifecycle status at the given reference time.
func (k *MemberAPIKey) Status(now time.Time) MemberAPIKeyStatus {
	if k == nil || k.RevokedAt != nil {
		return MemberAPIKeyStatusRevoked
	}
	if k.ExpiresAt != nil && !now.UTC().Before(k.ExpiresAt.UTC()) {
		return MemberAPIKeyStatusExpired
	}
	return MemberAPIKeyStatusActive
}

// IsUsable reports whether the key is active (neither revoked nor expired) at now.
func (k *MemberAPIKey) IsUsable(now time.Time) bool {
	return k != nil && k.Status(now) == MemberAPIKeyStatusActive
}

// MemberAPIKeyScope marks a request authenticated by a Member API Key (ADR-0005).
// Unlike TenantAPIKeyScope, it carries a real Member identity (UserID) and
// enforces read-only External API Exposure filtering on every Space/Document query.
// ActiveTenantIDs records all active workspace TenantIDs where the Member holds an
// active membership (always including TenantID), enabling cross-workspace exposed
// Space access without per-workspace API keys.
type MemberAPIKeyScope struct {
	KeyID           uint64
	Name            string
	UserID          string
	TenantID        uint64
	KeyPrefix       string
	ActiveTenantIDs []uint64
}

// Normalize trims whitespace from scope string fields and deduplicates ActiveTenantIDs.
func (s MemberAPIKeyScope) Normalize() MemberAPIKeyScope {
	var normalizedTenants []uint64
	if len(s.ActiveTenantIDs) > 0 {
		seen := make(map[uint64]struct{}, len(s.ActiveTenantIDs))
		normalizedTenants = make([]uint64, 0, len(s.ActiveTenantIDs))
		for _, tid := range s.ActiveTenantIDs {
			if tid == 0 {
				continue
			}
			if _, dup := seen[tid]; dup {
				continue
			}
			seen[tid] = struct{}{}
			normalizedTenants = append(normalizedTenants, tid)
		}
	}
	return MemberAPIKeyScope{
		KeyID:           s.KeyID,
		Name:            strings.TrimSpace(s.Name),
		UserID:          strings.TrimSpace(s.UserID),
		TenantID:        s.TenantID,
		KeyPrefix:       strings.TrimSpace(s.KeyPrefix),
		ActiveTenantIDs: normalizedTenants,
	}
}

// AllowsTenant reports whether tenantID belongs to the Member's active workspace set.
func (s MemberAPIKeyScope) AllowsTenant(tenantID uint64) bool {
	if tenantID == 0 {
		return false
	}
	if tenantID == s.TenantID {
		return true
	}
	for _, tid := range s.ActiveTenantIDs {
		if tid == tenantID {
			return true
		}
	}
	return false
}

// AllTenantIDs returns the deduplicated slice of active TenantIDs associated
// with this Member API Key (always placing s.TenantID first when non-zero).
func (s MemberAPIKeyScope) AllTenantIDs() []uint64 {
	seen := make(map[uint64]struct{}, len(s.ActiveTenantIDs)+1)
	out := make([]uint64, 0, len(s.ActiveTenantIDs)+1)
	if s.TenantID != 0 {
		seen[s.TenantID] = struct{}{}
		out = append(out, s.TenantID)
	}
	for _, tid := range s.ActiveTenantIDs {
		if tid == 0 {
			continue
		}
		if _, dup := seen[tid]; dup {
			continue
		}
		seen[tid] = struct{}{}
		out = append(out, tid)
	}
	return out
}

// WithMemberAPIKeyScope attaches a MemberAPIKeyScope onto ctx.
func WithMemberAPIKeyScope(ctx context.Context, scope MemberAPIKeyScope) context.Context {
	return context.WithValue(ctx, MemberAPIKeyScopeContextKey, scope.Normalize())
}

// WithMemberAPIKeyActiveTenants merges additional verified active workspace IDs
// into an existing MemberAPIKeyScope on ctx. No-op if ctx is not a Member API Key context.
func WithMemberAPIKeyActiveTenants(ctx context.Context, tenantIDs ...uint64) context.Context {
	scope, ok := MemberAPIKeyScopeFromContext(ctx)
	if !ok || len(tenantIDs) == 0 {
		return ctx
	}
	merged := make([]uint64, 0, len(scope.ActiveTenantIDs)+len(tenantIDs)+1)
	if scope.TenantID != 0 {
		merged = append(merged, scope.TenantID)
	}
	merged = append(merged, scope.ActiveTenantIDs...)
	merged = append(merged, tenantIDs...)
	scope.ActiveTenantIDs = merged
	return WithMemberAPIKeyScope(ctx, scope)
}

// MemberAPIKeyScopeFromContext extracts the MemberAPIKeyScope from ctx when present.
func MemberAPIKeyScopeFromContext(ctx context.Context) (MemberAPIKeyScope, bool) {
	if ctx == nil {
		return MemberAPIKeyScope{}, false
	}
	scope, ok := ctx.Value(MemberAPIKeyScopeContextKey).(MemberAPIKeyScope)
	if !ok {
		return MemberAPIKeyScope{}, false
	}
	return scope.Normalize(), true
}

// IsMemberAPIKeyContext reports whether ctx belongs to an external request
// authenticated by a Member API Key.
func IsMemberAPIKeyContext(ctx context.Context) bool {
	_, ok := MemberAPIKeyScopeFromContext(ctx)
	return ok
}
