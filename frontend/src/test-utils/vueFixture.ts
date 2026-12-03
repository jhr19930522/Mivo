import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { join } from 'node:path'
import type { TestContext } from 'node:test'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import * as vueI18n from 'vue-i18n'
import ts from 'typescript'

export function change(operation: string, ids: Record<string, string[]> = {}) {
  return { operation, area: operation.split('.')[0], ids }
}

export async function flush() {
  await new Promise<void>(resolve => setImmediate(resolve))
  await vue.nextTick()
}

export function fixture(
  t: TestContext,
  storage: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'> = { getItem: () => null, setItem() {}, removeItem() {} },
) {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const window = Object.assign(new EventTarget(), { innerHeight: 900, innerWidth: 1200, setTimeout, clearTimeout })
  const globals = {
    window, CustomEvent, setTimeout, clearTimeout, setInterval, clearInterval,
    localStorage: storage, sessionStorage: storage,
    requestAnimationFrame: (callback: () => void) => setTimeout(callback, 16),
    document: { documentElement: { clientHeight: 900 }, querySelector: () => null },
  }
  function evaluate(source: string, dependencies: Record<string, unknown>, fallback?: (name: string) => unknown) {
    const exports: any = {}
    runInNewContext(ts.transpileModule(source, {
      compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    }).outputText, {
      exports, console, ...globals,
      require(name: string) {
        if (name in dependencies) return dependencies[name]
        if (fallback) return fallback(name)
        throw new Error(`Unexpected dependency: ${name}`)
      },
    })
    return exports
  }
  const dataChange = evaluate(readFileSync(new URL('../utils/assistantDataChange.ts', import.meta.url), 'utf8'), { vue })
  const renderer = vue.createRenderer<object, object>({
    createElement: () => ({}), createText: () => ({}), createComment: () => ({}),
    insert() {}, remove() {}, setElementText() {}, setText() {}, patchProp() {},
    parentNode: () => null, nextSibling: () => null,
  })
  function mount(component: any, props = {}) {
    component.render = () => null
    const app = renderer.createApp(component, props)
    const vm: any = app.mount({})
    let mounted = true
    const close = () => { if (mounted) { mounted = false; app.unmount() } }
    t.after(close)
    return { vm, close }
  }
  function component(file: URL, dependencies: Record<string, unknown>, props = {}) {
    const { descriptor } = parse(readFileSync(file, 'utf8'), { filename: file.pathname })
    const script = compileScript(descriptor, { id: 'assistant-refresh-test' }).content
      .replace('__expose();', '')
      .replace('return __returned__', '__expose(__returned__); return __returned__')
    const require = createRequire(file)
    const compiled = evaluate(script, {
      vue, '@/utils/assistantDataChange': dataChange, ...dependencies,
    }, name => {
      if (name.endsWith('.vue')) return { default: {} }
      if (name.startsWith('.')) return require(name)
      assert.fail(`Unexpected component dependency: ${name}`)
    })
    return mount(compiled.default, props)
  }
  return { window, evaluate, mount, component, dataChange, emit: dataChange.emitAssistantDataChange }
}

export interface HostNode {
  kind: 'element' | 'text' | 'comment'
  tag?: unknown
  text?: string
  props: Record<string, any>
  children: HostNode[]
  parent: HostNode | null
  style?: Record<string, string>
}

export function createHostElement(tag: unknown): HostNode {
  return { kind: 'element', tag, text: '', props: {}, children: [], parent: null, style: {} }
}

export function createHostRenderer() {
  const teleportTarget = createHostElement('teleport-target')
  return vue.createRenderer<HostNode, HostNode>({
    querySelector: () => teleportTarget,
    createElement: (tag) => createHostElement(tag),
    insert(child, parent, anchor) {
      child.parent = parent
      const index = anchor ? parent.children.indexOf(anchor) : -1
      if (index >= 0) parent.children.splice(index, 0, child)
      else parent.children.push(child)
    },
    remove(child) {
      const parent = child.parent
      if (!parent) return
      const index = parent.children.indexOf(child)
      if (index >= 0) parent.children.splice(index, 1)
    },
    createText: (text) => ({ kind: 'text', text, props: {}, children: [], parent: null }),
    createComment: (text) => ({ kind: 'comment', text, props: {}, children: [], parent: null }),
    setText(node, text) {
      node.text = text
    },
    setElementText(node, text) {
      node.children = [{ kind: 'text', text, props: {}, children: [], parent: node }]
    },
    patchProp(el, key, _previous, next) {
      el.props[key] = next
    },
    parentNode: (node) => node.parent,
    nextSibling: (node) => {
      const parent = node.parent
      if (!parent) return null
      const index = parent.children.indexOf(node)
      return parent.children[index + 1] ?? null
    },
  })
}

export function allHostElements(node: HostNode): HostNode[] {
  const elements: HostNode[] = []
  const walk = (current: HostNode) => {
    if (current.kind === 'element') elements.push(current)
    current.children.forEach(walk)
  }
  walk(node)
  return elements
}

export function hostClassesOf(node: HostNode): string[] {
  return String(node.props.class ?? '').split(/\s+/).filter(Boolean)
}

export function hostTextOf(node: HostNode): string {
  if (node.kind === 'text') return node.text ?? ''
  return node.children.map(hostTextOf).join('')
}

const SRC_ROOT = fileURLToPath(new URL('../', import.meta.url))
const noopSfcComponent = vue.defineComponent({ name: 'Stub', setup: () => () => null })
const defaultRecycleScrollerStub = vue.defineComponent({
  name: 'RecycleScroller',
  props: {
    items: { type: Array, default: () => [] },
    itemSize: { type: Number, default: 64 },
    keyField: { type: String, default: 'id' },
    pageMode: { type: Boolean, default: false },
    buffer: { type: Number, default: 200 },
  },
  setup(props, { slots }) {
    return () =>
      vue.h(
        'div',
        { class: 'vue-recycle-scroller' },
        (props.items as any[]).map((item, index) => slots.default?.({ item, index, active: true })),
      )
  },
})

const DEFAULT_TDESIGN_STUBS = [
  't-icon',
  't-checkbox',
  't-popup',
  't-tag',
  't-button',
  't-radio',
  't-loading',
  't-tooltip',
  't-skeleton',
  't-input',
]

const sfcComponentCache = new Map<string, any>()

export interface LoadSfcViewOptions {
  dependencies?: Record<string, unknown>
  cache?: boolean
}

/**
 * Compile a Vue SFC with its template inlined and evaluate it in an isolated
 * context. Relative (`./`, `../`) and `@/` TS/JS imports resolve automatically
 * against the real source modules, and `.vue` child components stub to a no-op
 * unless explicitly overridden in `dependencies`. This keeps host-rendered
 * component tests resilient when new helper imports are added to a view.
 */
export function loadSfcView(file: URL, options: LoadSfcViewOptions = {}): any {
  const customDeps = options.dependencies ?? {}
  const useCache = options.cache ?? Object.keys(customDeps).length === 0
  const cacheKey = file.href
  if (useCache && sfcComponentCache.has(cacheKey)) {
    return sfcComponentCache.get(cacheKey)
  }

  const filename = fileURLToPath(file)
  const { descriptor } = parse(readFileSync(file, 'utf8'), { filename })
  const script = compileScript(descriptor, { id: `sfc-view-${cacheKey}`, inlineTemplate: true }).content
  const localRequire = createRequire(file)
  const teleportTarget = createHostElement('teleport-target')
  const fakeDocument = {
    querySelector: () => teleportTarget,
    createElement: () => createHostElement('detached'),
    body: teleportTarget,
  }
  const builtInDeps: Record<string, unknown> = {
    vue,
    'vue-i18n': vueI18n,
    'vue-virtual-scroller': { RecycleScroller: defaultRecycleScrollerStub },
  }

  const exports: any = {}
  runInNewContext(
    ts.transpileModule(script, {
      compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    }).outputText,
    {
      exports,
      console,
      Set,
      Map,
      document: fakeDocument,
      require(name: string) {
        if (name in customDeps) return customDeps[name]
        if (name in builtInDeps) return builtInDeps[name]
        if (name.endsWith('.vue')) return noopSfcComponent
        if (name.startsWith('@/')) return localRequire(join(SRC_ROOT, name.slice(2)))
        if (name.startsWith('.')) return localRequire(name)
        throw new Error(`Unexpected dependency: ${name}`)
      },
    },
  )

  if (useCache) sfcComponentCache.set(cacheKey, exports.default)
  return exports.default
}

export interface MountSfcViewOptions extends LoadSfcViewOptions {
  props?: Record<string, unknown>
  locale?: string
  messages?: Record<string, any>
  stubComponents?: string[]
}

export function mountSfcView(file: URL, options: MountSfcViewOptions = {}) {
  const renderer = createHostRenderer()
  const component = loadSfcView(file, {
    dependencies: options.dependencies,
    cache: options.cache,
  })
  const app = renderer.createApp(component, (options.props ?? {}) as any)
  if (options.messages) {
    const locale = options.locale ?? Object.keys(options.messages)[0] ?? 'en-US'
    app.use(vueI18n.createI18n({ legacy: false, locale, messages: options.messages }))
  }
  const stubs = new Set([...DEFAULT_TDESIGN_STUBS, ...(options.stubComponents ?? [])])
  for (const name of stubs) {
    app.component(
      name,
      vue.defineComponent({ name, setup: (_, { slots }) => () => vue.h('span', slots.default?.()) }),
    )
  }
  const root = createHostElement('root')
  const vm = app.mount(root) as any
  return {
    root,
    vm,
    unmount: () => app.unmount(),
  }
}
