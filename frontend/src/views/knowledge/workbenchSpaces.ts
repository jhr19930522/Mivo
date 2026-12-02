/**
 * Pure domain helpers for Mivo's three-tier Space switcher in the left
 * workbench pane:
 *   1. Public Plaza (`public_plaza`)
 *   2. Department/Project Space (`department_project`)
 *   3. Personal Vault (`personal_vault`)
 */

export type SpaceType = 'public_plaza' | 'department_project' | 'personal_vault'

export interface WorkbenchSpaceItem {
  id: string
  name: string
  type?: string
  space_type?: SpaceType | string
  isMine?: boolean
  creator_id?: string
  is_pinned?: boolean
  document_count?: number
  knowledge_count?: number
  permission?: string
}

export interface SpaceGroup {
  key: SpaceType
  spaces: WorkbenchSpaceItem[]
}

const SPACE_TIER_ORDER: SpaceType[] = [
  'public_plaza',
  'department_project',
  'personal_vault',
]

export function isSpaceType(value: unknown): value is SpaceType {
  return (
    value === 'public_plaza' ||
    value === 'department_project' ||
    value === 'personal_vault'
  )
}

export function inferSpaceType(
  space: WorkbenchSpaceItem,
  currentUserId?: string,
): SpaceType {
  if (isSpaceType(space.space_type)) {
    return space.space_type
  }
  if (space.isMine === false) {
    return 'department_project'
  }
  if (currentUserId && space.creator_id && space.creator_id === currentUserId) {
    return 'personal_vault'
  }
  return 'department_project'
}

export function groupSpacesByTier(
  spaces: WorkbenchSpaceItem[],
  currentUserId?: string,
  options?: { includeEmpty?: boolean },
): SpaceGroup[] {
  const buckets: Record<SpaceType, WorkbenchSpaceItem[]> = {
    public_plaza: [],
    department_project: [],
    personal_vault: [],
  }
  const seen = new Set<string>()
  for (const space of spaces) {
    if (!space?.id || seen.has(space.id)) continue
    seen.add(space.id)
    const tier = inferSpaceType(space, currentUserId)
    buckets[tier].push(space)
  }

  return SPACE_TIER_ORDER
    .map((key) => ({ key, spaces: buckets[key] }))
    .filter((group) => options?.includeEmpty || group.spaces.length > 0)
}

export function pickDefaultSpaceId(
  spaces: WorkbenchSpaceItem[],
  preferredId?: string | null,
  currentUserId?: string,
): string {
  if (!spaces.length) return ''
  if (preferredId && spaces.some((space) => space.id === preferredId)) {
    return preferredId
  }
  const groups = groupSpacesByTier(spaces, currentUserId)
  return groups[0]?.spaces[0]?.id ?? spaces[0].id
}
