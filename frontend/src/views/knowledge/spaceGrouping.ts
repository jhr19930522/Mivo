import type { SpaceType } from '@/utils/kbPermission';

export type { SpaceType };

export interface SpaceTierItem {
  id: string;
  space_type?: string | null;
  is_pinned?: boolean;
  pinned_at?: string;
  [key: string]: unknown;
}

export interface SpaceTierGroup<T extends SpaceTierItem = SpaceTierItem> {
  spaceType: SpaceType;
  labelKey: string;
  icon: string;
  items: T[];
}

export const SPACE_TIER_ORDER: readonly SpaceType[] = [
  'public_plaza',
  'department_project',
  'personal_vault',
] as const;

export const SPACE_TIER_META: Record<SpaceType, { labelKey: string; icon: string }> = {
  public_plaza: {
    labelKey: 'space.tier.publicPlaza',
    icon: 'earth',
  },
  department_project: {
    labelKey: 'space.tier.departmentProject',
    icon: 'layers',
  },
  personal_vault: {
    labelKey: 'space.tier.personalVault',
    icon: 'lock-on',
  },
};

export function isSpaceType(value: unknown): value is SpaceType {
  return (
    value === 'public_plaza' ||
    value === 'department_project' ||
    value === 'personal_vault'
  );
}

export function normalizeSpaceType(raw: string | null | undefined): SpaceType {
  if (isSpaceType(raw)) {
    return raw;
  }
  return 'department_project';
}

function pinnedOrder(item: SpaceTierItem): number {
  if (!item.is_pinned) return 0;
  const parsed = item.pinned_at ? Date.parse(item.pinned_at) : 1;
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 1;
}

/**
 * Group Spaces cleanly under Mivo's three top-level tiers:
 *   1. Public Plaza
 *   2. Department/Project Spaces
 *   3. Personal Vault
 * Deduplicates by Space id (preserving first occurrence) and floats pinned
 * Spaces to the top within their tier without breaking tier boundaries.
 */
export function groupSpacesByTier<T extends SpaceTierItem>(
  spaces: readonly T[],
  options: { includeEmpty?: boolean } = {},
): SpaceTierGroup<T>[] {
  const buckets: Record<SpaceType, T[]> = {
    public_plaza: [],
    department_project: [],
    personal_vault: [],
  };
  const seen = new Set<string>();

  for (const space of spaces) {
    if (!space?.id || seen.has(space.id)) continue;
    seen.add(space.id);
    buckets[normalizeSpaceType(space.space_type)].push(space);
  }

  const groups: SpaceTierGroup<T>[] = [];
  for (const spaceType of SPACE_TIER_ORDER) {
    const items = buckets[spaceType];
    if (items.length === 0 && !options.includeEmpty) continue;
    const ordered = [...items].sort((a, b) => {
      const aPinned = a.is_pinned ? 1 : 0;
      const bPinned = b.is_pinned ? 1 : 0;
      if (aPinned !== bPinned) return bPinned - aPinned;
      if (aPinned && bPinned) return pinnedOrder(b) - pinnedOrder(a);
      return 0;
    });
    const meta = SPACE_TIER_META[spaceType];
    groups.push({
      spaceType,
      labelKey: meta.labelKey,
      icon: meta.icon,
      items: ordered,
    });
  }
  return groups;
}
