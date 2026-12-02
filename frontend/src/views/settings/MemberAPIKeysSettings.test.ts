import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import type { CreateMemberAPIKeyResponse, MemberAPIKey } from '../../api/member-api-keys.ts'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

async function mountMemberAPIKeys(
  t: TestContext,
  initialKeys: MemberAPIKey[] = [
    {
      id: 1,
      tenant_id: 1,
      user_id: 'alice',
      name: 'Existing Agent Key',
      key_prefix: 'mvk_existing1',
      status: 'active',
      expires_at: '2027-01-01T00:00:00Z',
      revoked_at: null,
      last_used_at: '2026-12-01T12:00:00Z',
      created_at: '2026-11-01T08:00:00Z',
      updated_at: '2026-12-01T12:00:00Z',
    },
  ],
) {
  const f = fixture(t)
  let store: MemberAPIKey[] = initialKeys.map((k) => ({ ...k }))

  const listMemberAPIKeys = t.mock.fn(async (): Promise<MemberAPIKey[]> => store.map((k) => ({ ...k })))
  const createMemberAPIKey = t.mock.fn(
    async (payload: { name: string; expires_in_days?: number | null }): Promise<CreateMemberAPIKeyResponse> => {
      const created: CreateMemberAPIKeyResponse = {
        id: 2,
        tenant_id: 1,
        user_id: 'alice',
        name: payload.name,
        key_prefix: 'mvk_newtoken',
        status: 'active',
        expires_at: payload.expires_in_days ? '2027-03-01T00:00:00Z' : null,
        revoked_at: null,
        last_used_at: null,
        created_at: '2026-12-02T05:00:00Z',
        updated_at: '2026-12-02T05:00:00Z',
        token: 'mvk_newtoken_super_secret_plain_once',
      }
      const { token: _t, ...meta } = created
      store = [meta, ...store]
      return created
    },
  )
  const revokeMemberAPIKey = t.mock.fn(async (id: number) => {
    store = store.map((k) =>
      k.id === id ? { ...k, status: 'revoked' as const, revoked_at: '2026-12-02T06:00:00Z' } : k,
    )
  })
  const copyWithToast = t.mock.fn(async (_text: string, _okMsg: string, _failMsg: string) => true)
  const messages: Array<{ kind: string; text: string }> = []

  const page = f.component(
    new URL('./MemberAPIKeysSettings.vue', import.meta.url),
    {
      'vue-i18n': { useI18n: () => ({ t: (key: string) => key, locale: { value: 'en-US' } }) },
      'tdesign-vue-next': {
        MessagePlugin: {
          success: (text: string) => messages.push({ kind: 'success', text }),
          error: (text: string) => messages.push({ kind: 'error', text }),
          warning: (text: string) => messages.push({ kind: 'warning', text }),
        },
      },
      '@/api/member-api-keys': {
        listMemberAPIKeys,
        createMemberAPIKey,
        revokeMemberAPIKey,
      },
      '@/utils/clipboard': {
        copyWithToast,
      },
    },
  )

  await flush()
  await flush()
  return {
    ...f,
    ...page,
    listMemberAPIKeys,
    createMemberAPIKey,
    revokeMemberAPIKey,
    copyWithToast,
    messages,
  }
}

test('Member loads keys, creates a new API key showing plaintext token ONCE, copies it, and dismisses reveal', async (t) => {
  const view = await mountMemberAPIKeys(t)

  assert.equal(view.listMemberAPIKeys.mock.callCount(), 1)
  assert.equal(view.vm.keys.length, 1)
  assert.equal(view.vm.keys[0].key_prefix, 'mvk_existing1')
  assert.equal(view.vm.createdToken, '')

  // Reject empty name
  view.vm.form.name = '   '
  await view.vm.handleCreate()
  assert.equal(view.createMemberAPIKey.mock.callCount(), 0)

  // Create key with 90-day expiry
  view.vm.openCreateDialog()
  view.vm.form.name = 'Antigravity MCP'
  view.vm.form.expiryPreset = '90'
  await view.vm.handleCreate()
  await flush()

  assert.equal(view.createMemberAPIKey.mock.callCount(), 1)
  const createPayload = view.createMemberAPIKey.mock.calls[0].arguments[0]
  assert.equal(createPayload.name, 'Antigravity MCP')
  assert.equal(createPayload.expires_in_days, 90)
  assert.equal(view.vm.createdToken, 'mvk_newtoken_super_secret_plain_once')
  assert.equal(view.vm.keys.length, 2)
  assert.equal(view.vm.keys[0].name, 'Antigravity MCP')

  // Copy one-time token
  await view.vm.copyCreatedToken()
  assert.equal(view.copyWithToast.mock.callCount(), 1)
  assert.equal(view.copyWithToast.mock.calls[0].arguments[0], 'mvk_newtoken_super_secret_plain_once')

  // Dismiss one-time reveal clears plaintext token from memory
  view.vm.dismissCreatedToken()
  assert.equal(view.vm.createdToken, '')
})

test('Member can revoke their own active API key and status immediately reflects revoked', async (t) => {
  const view = await mountMemberAPIKeys(t)

  await view.vm.handleRevoke(view.vm.keys[0])
  await flush()

  assert.equal(view.revokeMemberAPIKey.mock.callCount(), 1)
  assert.equal(view.revokeMemberAPIKey.mock.calls[0].arguments[0], 1)
  assert.equal(view.vm.keys[0].status, 'revoked')
  assert.ok(view.vm.keys[0].revoked_at)
})
