import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import test, { after, before } from 'node:test'
import { createPinia, setActivePinia } from 'pinia'
import { createServer, type ViteDevServer } from 'vite'

let server: ViteDevServer
let router: typeof import('./index').default
let useAuthStore: typeof import('../stores/auth').useAuthStore
let useDeploymentCapabilitiesStore: typeof import('../stores/deploymentCapabilities').useDeploymentCapabilitiesStore

const savedStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
const savedSession = Object.getOwnPropertyDescriptor(globalThis, 'sessionStorage')
const savedDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
const savedWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const savedHistory = Object.getOwnPropertyDescriptor(globalThis, 'history')
const storage = new Map<string, string>()

before(async () => {
  const mockStorage = {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
    removeItem: (key: string) => storage.delete(key),
    clear: () => storage.clear(),
  }
  const mockHistory = {
    state: null,
    length: 1,
    pushState() {},
    replaceState() {},
    go() {},
  }
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: mockStorage })
  Object.defineProperty(globalThis, 'sessionStorage', { configurable: true, value: mockStorage })
  Object.defineProperty(globalThis, 'history', { configurable: true, value: mockHistory })
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/', search: '', hash: '', href: 'http://localhost/' },
      history: mockHistory,
      addEventListener() {},
      removeEventListener() {},
      matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      getElementById: () => null,
      querySelector: () => null,
      createElement: () => ({ style: {} }),
      documentElement: {
        style: { setProperty() {}, removeProperty() {} },
        dataset: {},
        setAttribute() {},
        removeAttribute() {},
        classList: { add() {}, remove() {}, toggle() {} },
      },
    },
  })

  server = await createServer({
    configFile: false,
    plugins: [
      {
        name: 'workbench-router-test',
        enforce: 'pre',
        resolveId(id, importer) {
          if (id === 'vue-router' && importer && !importer.includes('workbench-router-shim')) {
            return '\0workbench-router-shim'
          }
          if (id.endsWith('/utils/request')) return '\0offline-request'
          if (id.endsWith('/i18n')) return '\0offline-i18n'
          if (id === 'tdesign-vue-next') return '\0mock-tdesign'
          if (id.endsWith('.vue')) return '\0stub-vue'
        },
        load(id) {
          if (id === '\0workbench-router-shim') {
            return `export * from 'vue-router';
import { createMemoryHistory } from 'vue-router';
export const createWebHistory = () => createMemoryHistory();`
          }
          if (id === '\0offline-request') {
            return 'const request = () => Promise.resolve({ success: true, data: {} }); export { request as get, request as post, request as put, request as del };'
          }
          if (id === '\0offline-i18n') {
            return 'import { ref } from "vue"; export default { global: { locale: ref("en-US"), t: key => key } }'
          }
          if (id === '\0mock-tdesign') {
            return 'export const MessagePlugin = { warning() {}, error() {}, success() {}, info() {} };'
          }
          if (id === '\0stub-vue') {
            return 'export default { name: "StubView", render: () => null };'
          }
        },
      },
    ],
    resolve: { alias: { '@': fileURLToPath(new URL('../', import.meta.url)) } },
    ssr: { noExternal: ['tdesign-vue-next', 'vue-router'] },
    optimizeDeps: { noDiscovery: true, entries: [] },
    server: { middlewareMode: true, hmr: false },
    appType: 'custom',
  })

  const pinia = createPinia()
  setActivePinia(pinia)
  ;({ useAuthStore } = await server.ssrLoadModule('/src/stores/auth.ts'))
  ;({ useDeploymentCapabilitiesStore } = await server.ssrLoadModule('/src/stores/deploymentCapabilities.ts'))
  const authStore = useAuthStore(pinia)
  authStore.setToken('test-token')
  authStore.setUser({ id: 'member-1', username: 'alice', email: 'alice@mivo.local' } as any)
  authStore.setTenant({ id: 'tenant-1', name: 'Mivo', owner_id: 'member-1', created_at: '', updated_at: '' })
  authStore.setMemberships([{ tenant_id: 1, tenant_name: 'Mivo', role: 'admin', is_home: true }] as any)
  const caps = useDeploymentCapabilitiesStore(pinia)
  caps.ensureLoaded = async () => {}
  ;({ default: router } = await server.ssrLoadModule('/src/router/index.ts'))
})

after(async () => {
  await server?.close()
  if (savedStorage) Object.defineProperty(globalThis, 'localStorage', savedStorage)
  else Reflect.deleteProperty(globalThis, 'localStorage')
  if (savedSession) Object.defineProperty(globalThis, 'sessionStorage', savedSession)
  else Reflect.deleteProperty(globalThis, 'sessionStorage')
  if (savedDocument) Object.defineProperty(globalThis, 'document', savedDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  if (savedWindow) Object.defineProperty(globalThis, 'window', savedWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (savedHistory) Object.defineProperty(globalThis, 'history', savedHistory)
  else Reflect.deleteProperty(globalThis, 'history')
})

test('authenticated Member navigating directly to hidden URLs is redirected to the knowledge workbench', async () => {
  const hiddenUrls = [
    '/platform/agents',
    '/platform/automations',
    '/platform/automations/auto-42',
    '/platform/artifacts',
    '/platform/toolbox',
    '/platform/toolbox/skills',
  ]

  for (const url of hiddenUrls) {
    await router.push(url)
    assert.equal(
      router.currentRoute.value.path,
      '/platform/knowledge-bases',
      `direct navigation to ${url} should redirect cleanly to /platform/knowledge-bases`,
    )
  }
})

test('authenticated Member navigating directly to Chat routes is allowed for Regulatory Review Mode', async () => {
  const allowedChatUrls = [
    '/platform/creatChat',
    '/platform/knowledge-bases/space-1/creatChat',
    '/platform/chat/session-123',
  ]

  for (const url of allowedChatUrls) {
    await router.push(url)
    assert.equal(
      router.currentRoute.value.path,
      url,
      `direct navigation to ${url} should remain accessible in Regulatory Review Mode`,
    )
  }
})

test('direct navigation to ?tab=wiki or ?tab=graph on a Space strips the hidden tab cleanly', async () => {
  for (const tab of ['wiki', 'graph']) {
    await router.push(`/platform/knowledge-bases/space-9?tab=${tab}&knowledge_id=doc-7`)
    assert.equal(router.currentRoute.value.path, '/platform/knowledge-bases/space-9')
    assert.equal(router.currentRoute.value.query.tab, undefined)
    assert.equal(router.currentRoute.value.query.knowledge_id, 'doc-7')
  }
})

test('authenticated Member navigating to root lands on the knowledge workbench without redirecting away', async () => {
  await router.push('/')
  assert.equal(router.currentRoute.value.path, '/platform/knowledge-bases')

  await router.push('/platform/knowledge-bases/space-42')
  assert.equal(router.currentRoute.value.path, '/platform/knowledge-bases/space-42')
})
