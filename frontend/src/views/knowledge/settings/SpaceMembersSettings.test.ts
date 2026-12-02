import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'

async function mountMembers(
  t: TestContext,
  props: { spaceId: string; spaceType?: string; canManage: boolean },
  initialMembers = [
    {
      space_id: props.spaceId,
      user_id: 'alice',
      email: 'alice@mivo.test',
      username: 'Alice',
      role: 'space_admin',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
    {
      space_id: props.spaceId,
      user_id: 'bob',
      email: 'bob@mivo.test',
      username: 'Bob',
      role: 'viewer',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
  ],
) {
  const f = fixture(t)
  const listSpaceMembers = t.mock.fn(async (_spaceId: string) => ({
    success: true,
    data: initialMembers.map((m) => ({ ...m })),
  }))
  const upsertSpaceMember = t.mock.fn(async (_spaceId: string, payload: any) => ({
    success: true,
    data: {
      space_id: props.spaceId,
      user_id: payload.user_id ?? 'new-user',
      email: payload.email ?? 'new@mivo.test',
      username: 'New Member',
      role: payload.role,
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    },
  }))
  const updateSpaceMemberRole = t.mock.fn(async (_spaceId: string, userId: string, role: string) => ({
    success: true,
    data: { space_id: props.spaceId, user_id: userId, role },
  }))
  const removeSpaceMember = t.mock.fn(async (_spaceId: string, _userId: string) => ({
    success: true,
  }))
  const messages: Array<{ kind: string; text: string }> = []

  const page = f.component(
    new URL('./SpaceMembersSettings.vue', import.meta.url),
    {
      'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
      'tdesign-vue-next': {
        MessagePlugin: {
          success: (text: string) => messages.push({ kind: 'success', text }),
          error: (text: string) => messages.push({ kind: 'error', text }),
        },
      },
      '@/api/space/members': {
        listSpaceMembers,
        upsertSpaceMember,
        updateSpaceMemberRole,
        removeSpaceMember,
      },
    },
    props,
  )
  await flush()
  await flush()
  return {
    ...f,
    ...page,
    listSpaceMembers,
    upsertSpaceMember,
    updateSpaceMemberRole,
    removeSpaceMember,
    messages,
  }
}

test('Space Admin can assign, update, and remove Member Roles in a Department/Project Space', async (t) => {
  const f = await mountMembers(t, {
    spaceId: 'space-eng',
    spaceType: 'department_project',
    canManage: true,
  })

  assert.equal(f.listSpaceMembers.mock.callCount(), 1)
  assert.equal(f.vm.members.length, 2)
  assert.deepEqual(
    Array.from(f.vm.roleOptions, (o: any) => o.value),
    ['space_admin', 'editor', 'contributor', 'viewer'],
  )

  // Assign member by email as Editor
  f.vm.memberIdentifier = 'charlie@mivo.test'
  f.vm.newMemberRole = 'editor'
  await f.vm.handleAddMember()
  assert.equal(f.upsertSpaceMember.mock.callCount(), 1)
  assert.equal(f.upsertSpaceMember.mock.calls[0].arguments[0], 'space-eng')
  assert.equal(f.upsertSpaceMember.mock.calls[0].arguments[1].email, 'charlie@mivo.test')
  assert.equal(f.upsertSpaceMember.mock.calls[0].arguments[1].role, 'editor')

  // Update Bob's role from viewer to contributor
  await f.vm.handleRoleChange(f.vm.members[1], 'contributor')
  assert.equal(f.updateSpaceMemberRole.mock.callCount(), 1)
  assert.equal(f.updateSpaceMemberRole.mock.calls[0].arguments[0], 'space-eng')
  assert.equal(f.updateSpaceMemberRole.mock.calls[0].arguments[1], 'bob')
  assert.equal(f.updateSpaceMemberRole.mock.calls[0].arguments[2], 'contributor')
  assert.equal(f.vm.members[1].role, 'contributor')

  // Remove Bob from the Space
  await f.vm.handleRemove(f.vm.members[1])
  assert.equal(f.removeSpaceMember.mock.callCount(), 1)
  assert.equal(f.removeSpaceMember.mock.calls[0].arguments[0], 'space-eng')
  assert.equal(f.removeSpaceMember.mock.calls[0].arguments[1], 'bob')
  assert.equal(f.vm.members.length, 1)
})

test('Non-Space-Admin cannot add, update, or remove Space members', async (t) => {
  const viewerView = await mountMembers(t, {
    spaceId: 'space-eng',
    spaceType: 'department_project',
    canManage: false,
  })
  viewerView.vm.memberIdentifier = 'eve@mivo.test'
  viewerView.vm.newMemberRole = 'viewer'
  await viewerView.vm.handleAddMember()
  await viewerView.vm.handleRoleChange(viewerView.vm.members[1], 'editor')
  await viewerView.vm.handleRemove(viewerView.vm.members[1])
  assert.equal(viewerView.upsertSpaceMember.mock.callCount(), 0)
  assert.equal(viewerView.updateSpaceMemberRole.mock.callCount(), 0)
  assert.equal(viewerView.removeSpaceMember.mock.callCount(), 0)
})

test('Personal Vault blocks adding additional members', async (t) => {
  const vaultView = await mountMembers(t, {
    spaceId: 'space-vault',
    spaceType: 'personal_vault',
    canManage: true,
  })
  assert.equal(vaultView.vm.isPersonalVault, true)
  vaultView.vm.memberIdentifier = 'bob@mivo.test'
  await vaultView.vm.handleAddMember()
  assert.equal(vaultView.upsertSpaceMember.mock.callCount(), 0)
})
