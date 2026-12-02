import assert from 'node:assert/strict'
import test from 'node:test'

import {
  groupSpacesByTier,
  inferSpaceType,
  pickDefaultSpaceId,
  type WorkbenchSpaceItem,
} from './workbenchSpaces'

test('inferSpaceType honors explicit Mivo space_type values and falls back cleanly for legacy records', () => {
  assert.equal(inferSpaceType({ id: 's1', name: 'Company Plaza', space_type: 'public_plaza' }), 'public_plaza')
  assert.equal(
    inferSpaceType({ id: 's2', name: 'Engineering', space_type: 'department_project' }),
    'department_project',
  )
  assert.equal(
    inferSpaceType({ id: 's3', name: 'My Vault', space_type: 'personal_vault' }),
    'personal_vault',
  )
  // Legacy records without space_type follow the single canonical fallback
  // ('department_project'), matching spaceGrouping.normalizeSpaceType and backend DefaultSpaceType.
  assert.equal(
    inferSpaceType({ id: 's4', name: 'Shared Team', isMine: false }, 'member-1'),
    'department_project',
  )
  assert.equal(
    inferSpaceType({ id: 's5', name: 'Legacy Own Space', isMine: true, creator_id: 'member-1' }, 'member-1'),
    'department_project',
  )
  assert.equal(
    inferSpaceType({ id: 's6', name: 'Colleague KB', isMine: true, creator_id: 'member-2' }, 'member-1'),
    'department_project',
  )
})

test('groupSpacesByTier orders Public Plaza, Department/Project Spaces, and Personal Vault and deduplicates by id', () => {
  const spaces: WorkbenchSpaceItem[] = [
    { id: 'vault-1', name: 'Personal Notes', space_type: 'personal_vault' },
    { id: 'dept-1', name: 'R&D', space_type: 'department_project' },
    { id: 'plaza-1', name: 'Public Plaza', space_type: 'public_plaza' },
    // Duplicate id from shared list should not create a second entry
    { id: 'dept-1', name: 'R&D (shared duplicate)', space_type: 'department_project', isMine: false },
    { id: 'dept-2', name: 'Product', space_type: 'department_project' },
  ]

  const groups = groupSpacesByTier(spaces, 'member-1')
  assert.deepEqual(
    groups.map((g) => g.key),
    ['public_plaza', 'department_project', 'personal_vault'],
  )
  assert.deepEqual(
    groups[0].spaces.map((s) => s.id),
    ['plaza-1'],
  )
  assert.deepEqual(
    groups[1].spaces.map((s) => s.id),
    ['dept-1', 'dept-2'],
  )
  assert.equal(groups[1].spaces[0].name, 'R&D')
  assert.deepEqual(
    groups[2].spaces.map((s) => s.id),
    ['vault-1'],
  )
})

test('pickDefaultSpaceId prefers valid last-visited Space, otherwise Public Plaza, then Department/Project, then Personal Vault', () => {
  const spaces: WorkbenchSpaceItem[] = [
    { id: 'vault-1', name: 'Personal Vault', space_type: 'personal_vault' },
    { id: 'dept-1', name: 'Engineering', space_type: 'department_project' },
    { id: 'plaza-1', name: 'Public Plaza', space_type: 'public_plaza' },
  ]

  assert.equal(pickDefaultSpaceId(spaces, 'dept-1'), 'dept-1')
  assert.equal(pickDefaultSpaceId(spaces, 'deleted-space'), 'plaza-1')
  assert.equal(pickDefaultSpaceId(spaces, null), 'plaza-1')
  assert.equal(
    pickDefaultSpaceId(
      [
        { id: 'vault-1', name: 'Personal Vault', space_type: 'personal_vault' },
        { id: 'dept-1', name: 'Engineering', space_type: 'department_project' },
      ],
      null,
    ),
    'dept-1',
  )
  assert.equal(pickDefaultSpaceId([], 'dept-1'), '')
})
