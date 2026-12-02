/**
 * Decision table for Mivo's four-tier Space Role RBAC and legacy org-share
 * permission grants on Spaces (`knowledge_bases`).
 *
 * Mivo enforces permissions strictly at the Space + Role boundary (ADR-0002):
 *   - space_admin: manage Space settings, Member Roles, and all Documents
 *   - editor: read, download, upload, edit, and delete any Document
 *   - contributor: read, download, upload, and edit/delete only their own uploaded Documents
 *   - viewer: read, preview online, and download (single and batch) Documents
 */

export type SpaceRole = 'space_admin' | 'editor' | 'contributor' | 'viewer';
export type SpaceType = 'public_plaza' | 'department_project' | 'personal_vault';

const SPACE_ROLE_RANK: Record<SpaceRole, number> = {
  space_admin: 40,
  editor: 30,
  contributor: 20,
  viewer: 10,
};

export function isSpaceRole(value: string | null | undefined): value is SpaceRole {
  return !!value && Object.prototype.hasOwnProperty.call(SPACE_ROLE_RANK, value);
}

/** Read / preview access in a Space (Viewer+). */
export function spaceRoleCanRead(role: string | null | undefined): boolean {
  return isSpaceRole(role);
}

/** Single and batch Document download access (Viewer+ in Phase 1). */
export function spaceRoleCanDownload(role: string | null | undefined): boolean {
  return isSpaceRole(role);
}

/** Upload / create Document access (Contributor+). */
export function spaceRoleCanUpload(role: string | null | undefined): boolean {
  return isSpaceRole(role) && SPACE_ROLE_RANK[role] >= SPACE_ROLE_RANK.contributor;
}

/** Space-wide Document edit/delete & Folder/Tag management (Editor+). */
export function spaceRoleCanEditAnyDocument(role: string | null | undefined): boolean {
  return isSpaceRole(role) && SPACE_ROLE_RANK[role] >= SPACE_ROLE_RANK.editor;
}

/** Space settings, deletion, and Member Role management (Space Admin). */
export function spaceRoleCanManageSpace(role: string | null | undefined): boolean {
  return role === 'space_admin';
}

/**
 * ADR-0002 fixed mutation ownership rule:
 *   - Space Admin & Editor may mutate any Document in the Space.
 *   - Contributor may mutate only Documents they uploaded (`docCreatorId === currentUserId`).
 *   - Viewer may never mutate Documents.
 */
export function spaceRoleCanMutateDocument(
  role: string | null | undefined,
  docCreatorId: string | null | undefined,
  currentUserId: string | null | undefined,
): boolean {
  if (spaceRoleCanEditAnyDocument(role)) return true;
  if (role === 'contributor') {
    return Boolean(docCreatorId && currentUserId && docCreatorId === currentUserId);
  }
  return false;
}

/** Editor-level grant: Space-wide knowledge/chunk mutations. */
export function permissionCanEditKB(permission: string | null | undefined): boolean {
  return permission === 'space_admin' || permission === 'owner' || permission === 'admin' || permission === 'editor';
}

/** Admin-level grant: Space settings, member roles, and destructive Space operations. */
export function permissionCanManageKB(permission: string | null | undefined): boolean {
  return permission === 'space_admin' || permission === 'owner' || permission === 'admin';
}
