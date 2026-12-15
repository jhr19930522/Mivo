/**
 * Workbench Space helpers backed by the single canonical Space tier resolver
 * and grouper in `spaceGrouping.ts`:
 *   1. Public Plaza (`public_plaza`)
 *   2. Department/Project Space (`department_project`)
 *   3. Personal Vault (`personal_vault`)
 */

import type { RegulationConfig } from '../../api/regulation'
import type { ReportingBasisConfig } from '../../api/basis'
import {
  groupSpacesByTier as groupCanonicalSpacesByTier,
  isSpaceType,
  normalizeSpaceType,
  type SpaceTierItem,
  type SpaceType,
} from './spaceGrouping'

export { isSpaceType, normalizeSpaceType, type SpaceType }

export interface WorkbenchSpaceItem extends SpaceTierItem {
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
  regulation_config?: RegulationConfig
  reporting_basis_config?: ReportingBasisConfig | null
}

export interface SpaceGroup {
  key: SpaceType
  spaces: WorkbenchSpaceItem[]
}

export function inferSpaceType(
  space: WorkbenchSpaceItem,
  _currentUserId?: string,
): SpaceType {
  return normalizeSpaceType(space.space_type)
}

export function groupSpacesByTier(
  spaces: WorkbenchSpaceItem[],
  _currentUserId?: string,
  options?: { includeEmpty?: boolean },
): SpaceGroup[] {
  return groupCanonicalSpacesByTier(spaces, options).map((group) => ({
    key: group.spaceType,
    spaces: group.items,
  }))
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
