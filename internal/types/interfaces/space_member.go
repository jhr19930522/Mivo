package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// SpaceMemberRepository persists Space-level Role assignments in space_members.
type SpaceMemberRepository interface {
	Upsert(ctx context.Context, member *types.SpaceMember) error
	EnsureRoleIfAbsent(ctx context.Context, spaceID, userID string, role types.SpaceRole) (*types.SpaceMember, error)
	GetBySpaceAndUser(ctx context.Context, spaceID, userID string) (*types.SpaceMember, error)
	ListBySpace(ctx context.Context, spaceID string) ([]*types.SpaceMember, error)
	ListByUser(ctx context.Context, userID string) ([]*types.SpaceMember, error)
	UpdateRole(ctx context.Context, spaceID, userID string, role types.SpaceRole) error
	Delete(ctx context.Context, spaceID, userID string) error
	CountBySpaceAndRole(ctx context.Context, spaceID string, role types.SpaceRole) (int64, error)
}

// SpaceMemberService governs Mivo's three-tier Space provisioning and four-tier
// Space Role RBAC assignments (ADR-0002).
type SpaceMemberService interface {
	// GetMemberRole implements access.SpaceRoleLookup so RBAC middleware and
	// access.ResolveKB can resolve a Member's explicit Space Role.
	GetMemberRole(ctx context.Context, spaceID, userID string) (types.SpaceRole, bool, error)

	// ResolveEffectiveRole resolves a Member's effective Space Role for a Space
	// according to its SpaceType (personal_vault / public_plaza / department_project).
	ResolveEffectiveRole(ctx context.Context, kb *types.KnowledgeBase, userID string) (types.SpaceRole, bool, error)

	// EnsureMemberDefaultSpaces idempotently guarantees that an authenticated
	// Member holds Contributor access to the Public Plaza and owns an isolated
	// Personal Vault in their active tenant.
	EnsureMemberDefaultSpaces(ctx context.Context, userID string, tenantID uint64) error

	// EnsureCreatorSpaceAdmin records the Space creator as Space Admin upon creation.
	EnsureCreatorSpaceAdmin(ctx context.Context, spaceID, userID string) error

	// ListMemberRolesByUser returns a map[spaceID]SpaceRole for all explicit
	// Space memberships held by userID.
	ListMemberRolesByUser(ctx context.Context, userID string) (map[string]types.SpaceRole, error)

	// ListSpaceMembers returns all Members of a Space enriched with identity fields.
	ListSpaceMembers(ctx context.Context, spaceID string) ([]*types.SpaceMemberResponse, error)

	// UpsertSpaceMember assigns or updates a Member's Space Role (Space Admin action).
	UpsertSpaceMember(ctx context.Context, spaceID, userID string, role types.SpaceRole) (*types.SpaceMemberResponse, error)

	// UpsertSpaceMemberByEmail resolves a Member by email and assigns their Space Role.
	UpsertSpaceMemberByEmail(ctx context.Context, spaceID, email string, role types.SpaceRole) (*types.SpaceMemberResponse, error)

	// UpdateSpaceMemberRole updates an existing Member's Space Role (guards against
	// demoting the last Space Admin).
	UpdateSpaceMemberRole(ctx context.Context, spaceID, userID string, role types.SpaceRole) (*types.SpaceMemberResponse, error)

	// RemoveSpaceMember removes a Member from a Space (guards against removing
	// the last Space Admin).
	RemoveSpaceMember(ctx context.Context, spaceID, userID string) error
}
