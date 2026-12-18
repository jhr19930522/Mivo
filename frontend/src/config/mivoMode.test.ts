import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import test, { after, before } from 'node:test'
import { createPinia } from 'pinia'
import { createServer, type ViteDevServer } from 'vite'

import {
  isWorkbenchHiddenBuiltinAgent,
  isWorkbenchHiddenCommand,
  isWorkbenchHiddenMenuPath,
  isWorkbenchHiddenRoute,
  isWorkbenchHiddenSettingsSection,
  isWorkbenchHiddenWeKnoraCloud,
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
  assert.match(menuSource, /<TenantSelector v-if="!workbenchOnly && canAccessAllTenants/)
  assert.match(menuSource, /!workbenchOnly && assistantStore\.entry === 'sidebar'/)
  assert.match(menuSource, /class="submenu"\s+v-if="!uiStore\.sidebarCollapsed"/)
  assert.match(
    menuSource,
    /<SpaceSidebarGroups\s+v-if="!workbenchOnly && item\.path === 'knowledge-bases'"/,
    'SpaceSidebarGroups must be hidden in workbench-only mode to avoid duplicating WorkbenchLeftPane',
  )
})

test('workbench-only mode hides WeKnora Cloud, gated assistant/sandbox settings, and all upstream publish integrations', () => {
  const hidden = [
    'weknoracloud',
    'assistant',
    'sandbox',
    'envvars',
    'credentialvault',
    'tenant',
    'members',
    'integration-im',
    'integration-embed',
    'integration-api',
    'integration-mcpserver',
    'integration-cli',
    'integration-chrome',
    'integration-claw',
  ]
  assert.deepEqual([...WORKBENCH_HIDDEN_SETTINGS_SECTIONS], hidden)
  for (const key of hidden) {
    assert.equal(isWorkbenchHiddenSettingsSection(key, true), true, `${key} should be hidden in workbench mode`)
    assert.equal(isWorkbenchHiddenSettingsSection(key, false), false, `${key} should remain available when opted out`)
  }
  assert.equal(isWorkbenchHiddenSettingsSection('member-api-keys', true), false)
  assert.equal(isWorkbenchHiddenSettingsSection('models', true), false)
  assert.equal(isWorkbenchHiddenSettingsSection(undefined, true), false)

  const settingsSource = readFileSync(new URL('../views/settings/Settings.vue', import.meta.url), 'utf8')
  assert.match(settingsSource, /isWorkbenchHiddenSettingsSection/)
})

test('workbench-only mode gates out-of-scope built-in agents, WeKnora Cloud options, dead links, and local browser polling', () => {
  for (const id of [
    'builtin-data-analyst',
    'builtin-wiki-researcher',
    'builtin-wiki-fixer',
    'builtin-skill-installer',
    'builtin-weknora-assistant',
  ]) {
    assert.equal(isWorkbenchHiddenBuiltinAgent(id, true), true)
    assert.equal(isWorkbenchHiddenBuiltinAgent(id, false), false)
  }
  for (const id of ['builtin-quick-answer', 'builtin-regulatory-assistant', 'builtin-smart-reasoning']) {
    assert.equal(isWorkbenchHiddenBuiltinAgent(id, true), false)
  }
  assert.equal(isWorkbenchHiddenWeKnoraCloud('weknoracloud', true), true)
  assert.equal(isWorkbenchHiddenWeKnoraCloud('weknoracloud', false), false)
  assert.equal(isWorkbenchHiddenWeKnoraCloud('openai', true), false)

  const agentSelector = readFileSync(new URL('../components/AgentSelector.vue', import.meta.url), 'utf8')
  const inputField = readFileSync(new URL('../components/Input-field.vue', import.meta.url), 'utf8')
  const chatPage = readFileSync(new URL('../views/chat/index.vue', import.meta.url), 'utf8')
  const botMsg = readFileSync(new URL('../views/chat/components/botmsg.vue', import.meta.url), 'utf8')
  const manualEditor = readFileSync(new URL('../components/manual-knowledge-editor.vue', import.meta.url), 'utf8')
  const userMenu = readFileSync(new URL('../components/UserMenu.vue', import.meta.url), 'utf8')
  const parserSettings = readFileSync(new URL('../views/settings/ParserEngineSettings.vue', import.meta.url), 'utf8')
  const kbParserSettings = readFileSync(new URL('../views/knowledge/settings/KBParserSettings.vue', import.meta.url), 'utf8')
  const modelEditor = readFileSync(new URL('../components/ModelEditorDialog.vue', import.meta.url), 'utf8')
  const orgModal = readFileSync(new URL('../views/organization/OrganizationSettingsModal.vue', import.meta.url), 'utf8')
  const systemInfo = readFileSync(new URL('../views/settings/SystemInfo.vue', import.meta.url), 'utf8')
  const systemSettings = readFileSync(new URL('../views/system/SystemSettings.vue', import.meta.url), 'utf8')

  assert.match(agentSelector, /<router-link v-if="!workbenchOnly" to="\/platform\/agents"/)
  assert.match(agentSelector, /isWorkbenchHiddenBuiltinAgent/)
  assert.match(inputField, /if \(!workbenchOnly\) browserConnection\.watchStatus\(\)/)
  assert.match(inputField, /<t-tooltip v-if="!workbenchOnly && settingsStore\.isAgentStreamMode"/)
  assert.match(chatPage, /:can-ask-assistant="!embeddedMode && !workbenchOnly"/)
  assert.match(chatPage, /<BrowserTaskPreview v-if="session_id && !workbenchOnly"/)
  assert.match(chatPage, /<div v-if="!workbenchOnly && sandboxPanel && !sandboxPanel\.visible\.value" class="sandbox-header-toggle">/)
  assert.match(chatPage, /'has-sandbox-panel': !workbenchOnly && Boolean\(sandboxPanel\?\.visible\.value\)/)
  assert.match(chatPage, /<SandboxSidePanel v-if="!embeddedMode && !workbenchOnly"/)
  assert.match(botMsg, /!workbenchOnly/)
  assert.match(manualEditor, /<AssistantActionsButton v-if="!workbenchOnly"/)
  assert.match(userMenu, /<template v-if="!workbenchOnly">[\s\S]*@click="openDocs"/)
  assert.match(userMenu, /v-if="!workbenchOnly && userName && !authStore\.isLiteMode"/)
  assert.match(userMenu, /v-if="!workbenchOnly && !authStore\.isLiteMode" class="menu-item" @click="handleQuickNav\('tenant'\)"/)
  assert.match(userMenu, /v-if="!workbenchOnly && canManageMembers" class="menu-item" @click="handleQuickNav\('members'\)"/)
  const kbModal = readFileSync(new URL('../views/knowledge/KnowledgeBaseEditorModal.vue', import.meta.url), 'utf8')
  assert.match(kbModal, /if \(!workbenchOnly && editorMode\.value === 'edit' && activeKbId\.value\)/)
  assert.match(parserSettings, /isWorkbenchHiddenWeKnoraCloud/)
  assert.match(kbParserSettings, /isWorkbenchHiddenWeKnoraCloud/)
  assert.match(modelEditor, /isWorkbenchHiddenWeKnoraCloud/)
  assert.match(orgModal, /if \(!workbenchOnly\) \{[\s\S]*key: 'sharedAgents'/)
  assert.match(systemInfo, /https:\/\/github\.com\/jhr19930522\/Mivo\/issues\/new/)
  assert.match(systemSettings, /workbenchOnly && key\.startsWith\('sandbox\.'\)/)
  assert.match(chatPage, /selectRegulatoryAssistantForReview\(\)/)
})

test('settings store keeps quick-answer default and enables agent mode for builtin-regulatory-assistant', async () => {
  storage.clear()
  const { useSettingsStore } = await server.ssrLoadModule('/src/stores/settings.ts')
  const { BUILTIN_QUICK_ANSWER_ID, BUILTIN_REGULATORY_ASSISTANT_ID } = await server.ssrLoadModule('/src/api/agent/index.ts')
  const pinia = createPinia()
  const settingsStore = useSettingsStore(pinia)

  assert.equal(settingsStore.selectedAgentId, BUILTIN_QUICK_ANSWER_ID)
  assert.equal(settingsStore.isAgentStreamMode, false)

  settingsStore.selectKnowledgeBases(['kb-bank-1'])
  settingsStore.selectRegulatoryAssistantForReview()
  assert.equal(settingsStore.selectedAgentId, BUILTIN_REGULATORY_ASSISTANT_ID)
  assert.equal(settingsStore.isAgentEnabled, true)
  assert.equal(settingsStore.isAgentStreamMode, true)
  assert.deepEqual(settingsStore.getSelectedKnowledgeBases(), ['kb-bank-1'])

  settingsStore.selectAgent(BUILTIN_REGULATORY_ASSISTANT_ID)
  assert.equal(settingsStore.selectedAgentId, BUILTIN_REGULATORY_ASSISTANT_ID)
  assert.equal(settingsStore.isAgentEnabled, true)
  assert.deepEqual(settingsStore.getSelectedKnowledgeBases(), [])
})
