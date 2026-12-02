import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  SPACE_TIER_ORDER,
  normalizeSpaceType,
  groupSpacesByTier,
} from './spaceGrouping.ts'

describe('spaceGrouping (three-tier Space taxonomy)', () => {
  it('orders tiers as Public Plaza, Department/Project Spaces, Personal Vault', () => {
    assert.deepEqual(SPACE_TIER_ORDER, [
      'public_plaza',
      'department_project',
      'personal_vault',
    ])
  })

  it('normalizes legacy empty space_type to department_project', () => {
    assert.equal(normalizeSpaceType('public_plaza'), 'public_plaza')
    assert.equal(normalizeSpaceType('department_project'), 'department_project')
    assert.equal(normalizeSpaceType('personal_vault'), 'personal_vault')
    assert.equal(normalizeSpaceType(undefined), 'department_project')
    assert.equal(normalizeSpaceType(''), 'department_project')
    assert.equal(normalizeSpaceType('unknown_legacy'), 'department_project')
  })

  it('groups spaces into three ordered tiers and preserves pinned-first within each tier', () => {
    const spaces = [
      { id: 'vault-1', name: 'Personal Vault', space_type: 'personal_vault' },
      { id: 'dept-1', name: 'Eng Docs', space_type: 'department_project', is_pinned: false },
      { id: 'dept-legacy', name: 'Legacy KB' },
      { id: 'dept-pinned', name: 'Pinned Project', space_type: 'department_project', is_pinned: true },
      { id: 'plaza-1', name: 'Public Plaza', space_type: 'public_plaza' },
    ]

    const groups = groupSpacesByTier(spaces)
    assert.equal(groups.length, 3)

    assert.equal(groups[0].spaceType, 'public_plaza')
    assert.deepEqual(groups[0].items.map((s) => s.id), ['plaza-1'])

    assert.equal(groups[1].spaceType, 'department_project')
    assert.deepEqual(groups[1].items.map((s) => s.id), ['dept-pinned', 'dept-1', 'dept-legacy'])

    assert.equal(groups[2].spaceType, 'personal_vault')
    assert.deepEqual(groups[2].items.map((s) => s.id), ['vault-1'])
  })

  it('omits empty tiers by default and includes all tiers when includeEmpty is true', () => {
    const onlyPlaza = [{ id: 'p1', name: 'Public Plaza', space_type: 'public_plaza' }]
    assert.equal(groupSpacesByTier(onlyPlaza).length, 1)
    assert.equal(groupSpacesByTier(onlyPlaza, { includeEmpty: true }).length, 3)
  })

  it('deduplicates spaces sharing the same id while preserving the first occurrence', () => {
    const spaces = [
      { id: 'dept-1', name: 'Engineering', space_type: 'department_project' },
      { id: 'dept-1', name: 'Engineering (duplicate)', space_type: 'department_project' },
    ]
    const groups = groupSpacesByTier(spaces)
    assert.equal(groups.length, 1)
    assert.deepEqual(groups[0].items.map((s) => s.name), ['Engineering'])
  })
})
