package types

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// SpaceType classifies a Space into one of Mivo's three top-level tiers
// (see GLOSSARY.md and ADR-0002).
type SpaceType string

const (
	// SpaceTypePublicPlaza is a company-wide Space where every authenticated
	// Member holds the default Contributor Role.
	SpaceTypePublicPlaza SpaceType = "public_plaza"
	// SpaceTypeDepartmentProject is a shared Space scoped to an organizational
	// unit or project, governed by explicit Space Role assignments.
	SpaceTypeDepartmentProject SpaceType = "department_project"
	// SpaceTypePersonalVault is a private Space owned by a single Member and
	// inaccessible to anyone else unless explicitly copied out.
	SpaceTypePersonalVault SpaceType = "personal_vault"

	// DefaultSpaceType is applied when backfilling legacy KnowledgeBase rows
	// created prior to Mivo's three-tier Space taxonomy.
	DefaultSpaceType SpaceType = SpaceTypeDepartmentProject
)

// IsValid reports whether t is one of the three canonical Space types.
func (t SpaceType) IsValid() bool {
	switch t {
	case SpaceTypePublicPlaza, SpaceTypeDepartmentProject, SpaceTypePersonalVault:
		return true
	default:
		return false
	}
}

// Effective returns t when valid, or DefaultSpaceType for legacy empty rows.
func (t SpaceType) Effective() SpaceType {
	if t.IsValid() {
		return t
	}
	return DefaultSpaceType
}

// SpaceRole represents a Member's permission level inside a single Space
// (ADR-0002). Permissions are evaluated exclusively at the Space + Role
// boundary; Folders and Tags never override read access.
type SpaceRole string

const (
	// SpaceRoleSpaceAdmin manages Space settings, Member Roles, and all Documents.
	SpaceRoleSpaceAdmin SpaceRole = "space_admin"
	// SpaceRoleEditor reads, downloads, uploads, edits, and deletes any Document in the Space.
	SpaceRoleEditor SpaceRole = "editor"
	// SpaceRoleContributor reads, downloads, uploads, and edits/deletes only their own uploaded Documents.
	SpaceRoleContributor SpaceRole = "contributor"
	// SpaceRoleViewer reads, previews online, and downloads Documents in the Space.
	SpaceRoleViewer SpaceRole = "viewer"
)

var spaceRoleLevel = map[SpaceRole]int{
	SpaceRoleSpaceAdmin:  40,
	SpaceRoleEditor:      30,
	SpaceRoleContributor: 20,
	SpaceRoleViewer:      10,
}

// IsValid reports whether r is one of the four canonical Space Roles.
func (r SpaceRole) IsValid() bool {
	_, ok := spaceRoleLevel[r]
	return ok
}

// Level returns the numeric privilege rank of the Space Role (0 when unknown).
func (r SpaceRole) Level() int {
	return spaceRoleLevel[r]
}

// HasPermission reports whether r is at least as privileged as required.
func (r SpaceRole) HasPermission(required SpaceRole) bool {
	return r.Level() > 0 && r.Level() >= required.Level()
}

// CanRead reports whether r may read, preview, search, and download Documents in the Space.
func (r SpaceRole) CanRead() bool {
	return r.HasPermission(SpaceRoleViewer)
}

// CanUpload reports whether r may upload/create new Documents in the Space.
func (r SpaceRole) CanUpload() bool {
	return r.HasPermission(SpaceRoleContributor)
}

// CanEditAnyDocument reports whether r may edit or delete any Document in the Space regardless of uploader.
func (r SpaceRole) CanEditAnyDocument() bool {
	return r.HasPermission(SpaceRoleEditor)
}

// CanManageSpace reports whether r may manage Space settings, deletion, and Member Roles.
func (r SpaceRole) CanManageSpace() bool {
	return r.HasPermission(SpaceRoleSpaceAdmin)
}

// CanMutateDocument implements ADR-0002's fixed mutation ownership rule:
//   - Space Admin and Editor may mutate any Document in the Space.
//   - Contributor may mutate only Documents where docCreatorID == callerUserID (both non-empty).
//   - Viewer (or unknown role) may never mutate Documents.
func (r SpaceRole) CanMutateDocument(docCreatorID, callerUserID string) bool {
	if r.CanEditAnyDocument() {
		return true
	}
	if r == SpaceRoleContributor {
		return docCreatorID != "" && callerUserID != "" && docCreatorID == callerUserID
	}
	return false
}

// ToOrgMemberRole maps a SpaceRole onto WeKnora's 3-tier OrgMemberRole used by
// legacy KB access guards. Contributor maps to OrgRoleEditor at the KB gate so
// uploads pass, while Document-level mutations enforce CanMutateDocument.
func (r SpaceRole) ToOrgMemberRole() OrgMemberRole {
	switch r {
	case SpaceRoleSpaceAdmin:
		return OrgRoleAdmin
	case SpaceRoleEditor, SpaceRoleContributor:
		return OrgRoleEditor
	case SpaceRoleViewer:
		return OrgRoleViewer
	default:
		return ""
	}
}

// ResolveSpaceMemberRole is the single canonical Space-tier role resolver for
// Mivo's three-tier Space taxonomy (ADR-0002):
//
//   - Personal Vault: strictly creator-only (SpaceRoleSpaceAdmin for creator;
//     denied for everyone else regardless of explicit rows or workspace role).
//   - Public Plaza: valid explicit Space Role takes precedence; otherwise the
//     creator or a workspace Owner / System Admin (privilegedPublicPlazaAdmin)
//     receives SpaceRoleSpaceAdmin so default Public Plaza is never orphaned,
//     while all other authenticated Members receive SpaceRoleContributor.
//   - Department/Project Space (and legacy empty SpaceType): valid explicit
//     Space Role takes precedence; otherwise creator receives SpaceRoleSpaceAdmin;
//     non-members have no access (never bypassed by workspace role or System Admin).
func ResolveSpaceMemberRole(
	kb *KnowledgeBase,
	userID string,
	explicitRole SpaceRole,
	hasExplicitRole bool,
	privilegedPublicPlazaAdmin bool,
) (SpaceRole, bool) {
	if kb == nil || userID == "" || IsSyntheticUserID(userID) {
		return "", false
	}
	switch kb.SpaceType {
	case SpaceTypePersonalVault:
		if kb.CreatorID != "" && kb.CreatorID == userID {
			return SpaceRoleSpaceAdmin, true
		}
		return "", false
	case SpaceTypePublicPlaza:
		if hasExplicitRole && explicitRole.IsValid() {
			return explicitRole, true
		}
		if (kb.CreatorID != "" && kb.CreatorID == userID) || privilegedPublicPlazaAdmin {
			return SpaceRoleSpaceAdmin, true
		}
		return SpaceRoleContributor, true
	default:
		if hasExplicitRole && explicitRole.IsValid() {
			return explicitRole, true
		}
		if kb.CreatorID != "" && kb.CreatorID == userID {
			return SpaceRoleSpaceAdmin, true
		}
		return "", false
	}
}

// IsPublicPlazaWorkspaceAdmin reports whether the authenticated caller holds
// workspace Owner or System Admin privileges eligible to administer an unowned
// default Public Plaza. Member API Keys never escalate.
func IsPublicPlazaWorkspaceAdmin(ctx context.Context, caller Caller) bool {
	if IsMemberAPIKeyContext(ctx) {
		return false
	}
	if caller.Role == TenantRoleOwner || IsSystemAdminFromContext(ctx) {
		return true
	}
	if user, ok := ctx.Value(UserContextKey).(*User); ok && user != nil {
		return user.IsSystemAdmin || user.CanAccessAllTenants
	}
	return false
}

// SpaceMember records a Member's Role assignment within a specific Space
// (`knowledge_bases.id`).
type SpaceMember struct {
	ID        uint64         `json:"id"         gorm:"primaryKey;autoIncrement"`
	SpaceID   string         `json:"space_id"   gorm:"type:varchar(36);not null;index"`
	UserID    string         `json:"user_id"    gorm:"type:varchar(36);not null;index"`
	Role      SpaceRole      `json:"role"       gorm:"type:varchar(20);not null;default:'viewer'"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// TableName binds SpaceMember to the space_members table.
func (SpaceMember) TableName() string {
	return "space_members"
}

// SpaceMemberResponse is the public API projection of a Space Member joined
// with Member identity fields (email, username, avatar).
type SpaceMemberResponse struct {
	SpaceID   string    `json:"space_id"`
	UserID    string    `json:"user_id"`
	Email     string    `json:"email"`
	Username  string    `json:"username"`
	Avatar    string    `json:"avatar,omitempty"`
	Role      SpaceRole `json:"role"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
