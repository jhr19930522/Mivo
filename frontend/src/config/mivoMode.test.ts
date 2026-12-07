import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import test, { after, before } from 'node:test'
import { createPinia } from 'pinia'
import { createServer, type ViteDevServer } from 'vite'

import {
  isWorkbenchHiddenCommand,
  isWorkbenchHiddenMenuPath,
  isWorkbenchHiddenRoute,
  isWorkbenchHiddenSettingsSection,
  isWorkbenchOnlyMode,
  resolveWorkbenchRouteRedirect,
  WORKBENCH_HIDDEN_SETTINGS_SECTIONS,
  WORKBENCH_LANDING_PATH,
} from './mivoMode'

test('workbench-only mode defaults to enabled for Mivo Phase 1 and honors explicit opt-out', () => {
  assert.equal(isWorkbenchOnlyMode({}), true)
  assert.equal(isWorkbenchOnlyMode({ VITE_MIVO_WORKBENCH_ONLY: '' }), true)
  assert.equal(isWorkbenchOnlyMode({ VITE_MIVO_WORKBENCH_ONLY: 'true' }), true)
  assert.equal(isWorkbenchOnlyMode({ VITE_MIVO_WORKBENCH_ONLY: '1' }), true)
  assert.equal(isWorkbenchOnlyMode({ VITE_MIVO_WORKBENCH_ONLY: 'false' }), false)
  assert.equal(isWorkbenchOnlyMode({ VITE_MIVO_WORKBENCH_ONLY: 'FALSE' }), false)
  assert.equal(isWorkbenchOnlyMode({ VITE_MIVO_WORKBENCH_ONLY: '0' }), false)
  assert.equal(isWorkbenchOnlyMode({ VITE_MIVO_WORKBENCH_ONLY: false }), false)
})

test('hidden surfaces redirect cleanly to the knowledge workbench while Chat routes stay enabled', () => {
  const hiddenTargets = [
    { name: 'agentList', path: '/platform/agents' },
    { name: 'automationList', path: '/platform/automations' },
    { name: 'automationList', path: '/platform/automations/auto-9' },
    { name: 'artifactLibrary', path: '/platform/artifacts' },
    { name: 'toolbox', path: '/platform/toolbox' },
    { name: 'toolbox', path: '/platform/toolbox/skills' },
    // Path-only lookup (e.g. saved Lite deep-link path or raw URL)
    { path: '/platform/agents' },
    { path: '/platform/automations/123' },
    { path: '/platform/artifacts' },
    { path: '/platform/toolbox/mcp' },
  ]

  for (const target of hiddenTargets) {
    assert.equal(isWorkbenchHiddenRoute(target, true), true, `expected hidden route: ${JSON.stringify(target)}`)
    assert.equal(resolveWorkbenchRouteRedirect(target, true), WORKBENCH_LANDING_PATH)
    assert.equal(isWorkbenchHiddenRoute(target, false), false, `expected allowed route when flag off: ${JSON.stringify(target)}`)
    assert.equal(resolveWorkbenchRouteRedirect(target, false), null)
  }

  const allowedTargets = [
    { name: 'globalCreatChat', path: '/platform/creatChat' },
    { name: 'kbCreatChat', path: '/platform/knowledge-bases/space-1/creatChat' },
    { name: 'chat', path: '/platform/chat/session-42' },
    { path: '/platform/creatChat' },
    { path: '/platform/chat/abc' },
    { path: '/platform/knowledge-bases/space-1/creatChat' },
    { name: 'knowledgeBaseList', path: '/platform/knowledge-bases' },
    { name: 'knowledgeBaseDetail', path: '/platform/knowledge-bases/space-1' },
    { name: 'settings', path: '/platform/settings' },
    { name: 'organizationList', path: '/platform/organizations' },
    { name: 'login', path: '/login' },
  ]

  for (const target of allowedTargets) {
    assert.equal(isWorkbenchHiddenRoute(target, true), false, `expected allowed workbench route: ${JSON.stringify(target)}`)
    assert.equal(resolveWorkbenchRouteRedirect(target, true), null)
  }
})

test('wiki and graph tabs on a Space URL strip the hidden tab while keeping other query parameters', () => {
  for (const hiddenTab of ['wiki', 'graph']) {
    const redirect = resolveWorkbenchRouteRedirect(
      {
        name: 'knowledgeBaseDetail',
        path: '/platform/knowledge-bases/space-1',
        query: { tab: hiddenTab, knowledge_id: 'doc-9' },
      },
      true,
    )
    assert.deepEqual(redirect, {
      path: '/platform/knowledge-bases/space-1',
      query: { knowledge_id: 'doc-9' },
      replace: true,
    })
  }

  assert.equal(
    resolveWorkbenchRouteRedirect(
      { name: 'knowledgeBaseDetail', path: '/platform/knowledge-bases/space-1', query: { tab: 'documents' } },
      true,
    ),
    null,
  )
  assert.equal(
    resolveWorkbenchRouteRedirect(
      { name: 'knowledgeBaseDetail', path: '/platform/knowledge-bases/space-1', query: { tab: 'wiki' } },
      false,
    ),
    null,
  )
})

test('hidden menu paths and command palette actions exclude out-of-scope surfaces while allowing Chat', () => {
  for (const hiddenPath of ['artifacts', 'agents', 'automations', 'toolbox']) {
    assert.equal(isWorkbenchHiddenMenuPath(hiddenPath, true), true)
    assert.equal(isWorkbenchHiddenMenuPath(hiddenPath, false), false)
  }
  for (const allowedPath of ['creatChat', 'knowledge-bases', 'organizations', 'settings', 'logout']) {
    assert.equal(isWorkbenchHiddenMenuPath(allowedPath, true), false)
  }
  for (const hiddenCmd of ['open-assistant', 'open-agents']) {
    assert.equal(isWorkbenchHiddenCommand(hiddenCmd, true), true)
    assert.equal(isWorkbenchHiddenCommand(hiddenCmd, false), false)
  }
  assert.equal(isWorkbenchHiddenCommand('new-chat', true), false)
  assert.equal(isWorkbenchHiddenCommand('open-kb-list', true), false)
  assert.equal(isWorkbenchHiddenCommand('open-settings', true), false)
})

let server: ViteDevServer
let useMenuStore: typeof import('../stores/menu').useMenuStore
let useAuthStore: typeof import('../stores/auth').useAuthStore
let useDeploymentCapabilitiesStore: typeof import('../stores/deploymentCapabilities').useDeploymentCapabilitiesStore
const savedStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
const storage = new Map<string, string>()

before(async () => {
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => storage.set(key, value),
      removeItem: (key: string) => storage.delete(key),
    },
  })
  server = await createServer({
    configFile: false,
    plugins: [
      {
        name: 'mivo-mode-menu-test',
        enforce: 'pre',
        resolveId(id) {
          if (id.endsWith('/utils/request')) return '\0offline-request'
          if (id.endsWith('/i18n')) return '\0offline-i18n'
        },
        load(id) {
          if (id === '\0offline-request') {
            return 'const request = () => { throw new Error("Unexpected network request") }; export { request as get, request as post, request as put, request as del };'
          }
          if (id === '\0offline-i18n') {
            return 'import { ref } from "vue"; export default { global: { locale: ref("en-US"), t: key => key } }'
          }
        },
      },
    ],
    resolve: { alias: { '@': fileURLToPath(new URL('../', import.meta.url)) } },
    optimizeDeps: { noDiscovery: true, entries: [] },
    server: { middlewareMode: true, hmr: false },
    appType: 'custom',
  })
  ;({ useMenuStore } = await server.ssrLoadModule('/src/stores/menu.ts'))
  ;({ useAuthStore } = await server.ssrLoadModule('/src/stores/auth.ts'))
  ;({ useDeploymentCapabilitiesStore } = await server.ssrLoadModule('/src/stores/deploymentCapabilities.ts'))
})

after(async () => {
  await server?.close()
  if (savedStorage) Object.defineProperty(globalThis, 'localStorage', savedStorage)
  else Reflect.deleteProperty(globalThis, 'localStorage')
})

test('useMenuStore shows Chat alongside Knowledge workbench while hiding Agents, Automations, Artifacts, and Toolbox', () => {
  storage.clear()
  const pinia = createPinia()
  const authStore = useAuthStore(pinia)
  authStore.setTenant({
    id: 'tenant-1',
    name: 'Mivo',
    owner_id: 'member-1',
    created_at: '',
    updated_at: '',
  })
  authStore.setMemberships([
    { tenant_id: 1, tenant_name: 'Mivo', role: 'admin', is_home: true },
  ] as any)
  useDeploymentCapabilitiesStore(pinia)
  const menuStore = useMenuStore(pinia)

  const visiblePaths = menuStore.visibleMenuArr.map((item) => item.path)
  assert.ok(visiblePaths.includes('creatChat'), 'Chat entry must be visible for Regulatory Review Mode')
  assert.ok(visiblePaths.includes('knowledge-bases'), 'Knowledge workbench entry must remain visible')
  assert.ok(visiblePaths.includes('settings'), 'Settings entry must remain visible')
  for (const hidden of ['artifacts', 'agents', 'automations', 'toolbox']) {
    assert.equal(visiblePaths.includes(hidden), false, `${hidden} must be hidden in workbench-only mode`)
  }
})

test('router, platform shell, and sidebar menu gate all LLM surfaces without deleting upstream modules', () => {
  const routerSource = readFileSync(new URL('../router/index.ts', import.meta.url), 'utf8')
  const platformSource = readFileSync(new URL('../views/platform/index.vue', import.meta.url), 'utf8')
  const menuSource = readFileSync(new URL('../components/menu.vue', import.meta.url), 'utf8')

  assert.match(routerSource, /resolveWorkbenchRouteRedirect/)
  assert.match(routerSource, /isWorkbenchHiddenRoute/)
  assert.match(routerSource, /isWorkbenchOnlyMode/)
  assert.match(platformSource, /<AssistantPanel\s+v-if="!workbenchOnly"/)
  assert.match(platformSource, /<AssistantLauncher\s+v-if="!workbenchOnly"/)
  assert.match(platformSource, /<AssistantPageBridge\s+v-if="!workbenchOnly"/)
  assert.match(platformSource, /if \(!workbenchOnly\)\s*\{\s*void useChatResourcesStore\(\)\.prefetchChatInput\(\)/)
  assert.match(menuSource, /!workbenchOnly && assistantStore\.entry === 'sidebar'/)
  assert.match(menuSource, /class="submenu"\s+v-if="!workbenchOnly && !uiStore\.sidebarCollapsed"/)
  assert.match(
    menuSource,
    /<SpaceSidebarGroups\s+v-if="!workbenchOnly && item\.path === 'knowledge-bases'"/,
    'SpaceSidebarGroups must be hidden in workbench-only mode to avoid duplicating WorkbenchLeftPane',
  )
})

test('workbench-only mode hides WeKnora Cloud and non-MCP publish integrations while keeping MCP Server', () => {
  const hidden = [
    'weknoracloud',
    'integration-im',
    'integration-embed',
    'integration-api',
    'integration-cli',
    'integration-chrome',
    'integration-claw',
  ]
  assert.deepEqual([...WORKBENCH_HIDDEN_SETTINGS_SECTIONS], hidden)
  for (const key of hidden) {
    assert.equal(isWorkbenchHiddenSettingsSection(key, true), true, `${key} should be hidden in workbench mode`)
    assert.equal(isWorkbenchHiddenSettingsSection(key, false), false, `${key} should remain available when opted out`)
  }
  assert.equal(isWorkbenchHiddenSettingsSection('integration-mcpserver', true), false)
  assert.equal(isWorkbenchHiddenSettingsSection('member-api-keys', true), false)
  assert.equal(isWorkbenchHiddenSettingsSection('models', true), false)
  assert.equal(isWorkbenchHiddenSettingsSection(undefined, true), false)

  const settingsSource = readFileSync(new URL('../views/settings/Settings.vue', import.meta.url), 'utf8')
  assert.match(settingsSource, /isWorkbenchHiddenSettingsSection/)
})
