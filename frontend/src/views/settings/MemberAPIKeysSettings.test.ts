import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import type {
  CreateMemberAPIKeyResponse,
  MemberAPIKey,
  MemberAPIKeyAccessibleSpace,
} from '../../api/member-api-keys.ts'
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
  initialSpaces: MemberAPIKeyAccessibleSpace[] = [
    {
      id: 'space-team-plaza',
      name: 'Company Public Plaza',
      space_type: 'public_plaza',
      tenant_id: 10000,
      tenant_name: 'Acme Team Workspace',
      my_role: 'contributor',
    },
  ],
) {
  const f = fixture(t)
  let store: MemberAPIKey[] = initialKeys.map((k) => ({ ...k }))
  let spaceStore: MemberAPIKeyAccessibleSpace[] = initialSpaces.map((s) => ({ ...s }))

  const listMemberAPIKeys = t.mock.fn(async (): Promise<MemberAPIKey[]> => store.map((k) => ({ ...k })))
  const listMemberAPIKeyAccessibleSpaces = t.mock.fn(
    async (): Promise<MemberAPIKeyAccessibleSpace[]> => spaceStore.map((s) => ({ ...s })),
  )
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
        listMemberAPIKeyAccessibleSpaces,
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
    listMemberAPIKeyAccessibleSpaces,
    createMemberAPIKey,
    revokeMemberAPIKey,
    copyWithToast,
    messages,
    setAccessibleSpaces: (next: MemberAPIKeyAccessibleSpace[]) => {
      spaceStore = next.map((s) => ({ ...s }))
    },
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

test('MCP configuration panel renders copy-ready snippets for all 4 agents, auto-fills freshly created key, and reverts to placeholder when dismissed', async (t) => {
  const originalWindow = globalThis.window
  Object.defineProperty(globalThis, 'window', {
    value: { location: { origin: 'https://mivo.corp.internal' } },
    configurable: true,
    writable: true,
  })
  t.after(() => {
    Object.defineProperty(globalThis, 'window', {
      value: originalWindow,
      configurable: true,
      writable: true,
    })
  })

  const view = await mountMemberAPIKeys(t)

  assert.equal(view.vm.mcpEndpointUrl, 'https://mivo.corp.internal/mcp')
  assert.equal(view.vm.activeAgentTab, 'antigravity')
  assert.deepEqual(
    view.vm.mcpAgentPresets.map((p: { id: string }) => p.id),
    ['antigravity', 'codex', 'workbuddy', 'deepseekHarness'],
  )

  // Initially placeholder-masked in all 4 agent snippets
  for (const preset of view.vm.mcpAgentPresets) {
    const parsed = JSON.parse(preset.snippet)
    assert.equal(parsed.mcpServers.mivo.headers.Authorization, 'Bearer <your-api-key>')
    assert.equal(parsed.mcpServers.mivo.url || parsed.mcpServers.mivo.serverUrl, 'https://mivo.corp.internal/mcp')
  }

  // Creating a key automatically pre-fills all 4 agent snippets in this session
  view.vm.openCreateDialog()
  view.vm.form.name = 'DeepSeek Harness Key'
  await view.vm.handleCreate()
  await flush()

  for (const preset of view.vm.mcpAgentPresets) {
    const parsed = JSON.parse(preset.snippet)
    assert.equal(
      parsed.mcpServers.mivo.headers.Authorization,
      'Bearer mvk_newtoken_super_secret_plain_once',
    )
  }

  // Copy active snippet and endpoint URL
  view.vm.activeAgentTab = 'deepseekHarness'
  await view.vm.copyAgentSnippet('deepseekHarness')
  await view.vm.copyMcpEndpointUrl()

  assert.equal(view.copyWithToast.mock.callCount(), 2)
  const copiedSnippet = JSON.parse(view.copyWithToast.mock.calls[0].arguments[0])
  assert.equal(copiedSnippet.mcpServers.mivo.url, 'https://mivo.corp.internal/mcp')
  assert.equal(
    copiedSnippet.mcpServers.mivo.headers.Authorization,
    'Bearer mvk_newtoken_super_secret_plain_once',
  )
  assert.equal(view.copyWithToast.mock.calls[1].arguments[0], 'https://mivo.corp.internal/mcp')

  // Dismissing the one-time reveal reverts snippets back to <your-api-key>
  view.vm.dismissCreatedToken()
  await flush()
  for (const preset of view.vm.mcpAgentPresets) {
    const parsed = JSON.parse(preset.snippet)
    assert.equal(parsed.mcpServers.mivo.headers.Authorization, 'Bearer <your-api-key>')
  }
})

test('Accessible Spaces preview loads cross-workspace exposed Spaces on mount, supports refresh, and shows guidance when empty', async (t) => {
  const view = await mountMemberAPIKeys(t, [], [
    {
      id: 'space-team-plaza',
      name: 'Company Public Plaza',
      space_type: 'public_plaza',
      tenant_id: 10000,
      tenant_name: 'Acme Team Workspace',
      my_role: 'contributor',
    },
    {
      id: 'space-team-eng',
      name: 'Engineering Specs',
      space_type: 'department_project',
      tenant_id: 10000,
      tenant_name: 'Acme Team Workspace',
      my_role: 'viewer',
    },
  ])

  assert.equal(view.listMemberAPIKeyAccessibleSpaces.mock.callCount(), 1)
  assert.equal(view.vm.accessibleSpaces.length, 2)
  assert.equal(view.vm.accessibleSpaces[0].tenant_name, 'Acme Team Workspace')
  assert.equal(view.vm.spaceTypeLabel('public_plaza'), 'space.tier.publicPlaza')
  assert.equal(view.vm.spaceTypeLabel('department_project'), 'space.tier.departmentProject')

  // Refresh after Spaces are turned off -> empty state
  view.setAccessibleSpaces([])
  await view.vm.loadAccessibleSpaces()
  await flush()
  assert.equal(view.listMemberAPIKeyAccessibleSpaces.mock.callCount(), 2)
  assert.equal(view.vm.accessibleSpaces.length, 0)
})
