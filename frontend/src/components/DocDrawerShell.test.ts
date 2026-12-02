import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import * as vue from 'vue'

type HostNode = {
  kind: 'element' | 'text' | 'comment'
  tag?: unknown
  text?: string
  props: Record<string, any>
  children: HostNode[]
  parent: HostNode | null
}

function el(tag: unknown): HostNode {
  return { kind: 'element', tag, text: '', props: {}, children: [], parent: null }
}

function mountShell(props: Record<string, unknown>) {
  const source = readFileSync(new URL('./DocDrawerShell.vue', import.meta.url), 'utf8')
  const { descriptor } = parse(source, { filename: 'DocDrawerShell.vue' })
  const script = compileScript(descriptor, { id: 'doc-drawer-shell-test', inlineTemplate: true }).content
  const exports: any = {}

  runInNewContext(
    ts.transpileModule(script, {
      compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    }).outputText,
    {
      exports,
      console,
      require(name: string) {
        if (name === 'vue') return vue
        throw new Error(`Unexpected dependency: ${name}`)
      },
    },
  )

  const teleportTarget = el('body')
  const renderer = vue.createRenderer<HostNode, HostNode>({
    querySelector: () => teleportTarget,
    createElement: el,
    createText: (text) => ({ kind: 'text', text, props: {}, children: [], parent: null }),
    createComment: (text) => ({ kind: 'comment', text, props: {}, children: [], parent: null }),
    insert(child, parent, anchor) {
      child.parent = parent
      const idx = anchor ? parent.children.indexOf(anchor) : -1
      if (idx >= 0) parent.children.splice(idx, 0, child)
      else parent.children.push(child)
    },
    remove(child) {
      if (!child.parent) return
      const idx = child.parent.children.indexOf(child)
      if (idx >= 0) child.parent.children.splice(idx, 1)
    },
    setText(node, text) { node.text = text },
    setElementText(node, text) { node.children = [{ kind: 'text', text, props: {}, children: [], parent: node }] },
    patchProp(node, key, _prev, next) { node.props[key] = next },
    parentNode: (node) => node.parent,
    nextSibling: (node) => node.parent?.children[node.parent.children.indexOf(node) + 1] ?? null,
  })

  const app = renderer.createApp({
    render: () =>
      vue.h(exports.default, props, {
        header: () => vue.h('span', { class: 'slot-header' }, 'Doc Title'),
        default: () => vue.h('div', { class: 'slot-body' }, 'Doc Body'),
      }),
  })
  app.component('t-icon', vue.defineComponent({ setup: () => () => vue.h('i') }))
  app.component(
    't-drawer',
    vue.defineComponent({
      props: ['visible', 'size'],
      emits: ['close'],
      setup(drawerProps, { slots }) {
        return () =>
          drawerProps.visible
            ? vue.h('div', { class: 't-drawer-stub', 'data-size': drawerProps.size }, [
                slots.header?.(),
                slots.default?.(),
              ])
            : null
      },
    }),
  )
  const root = el('root')
  app.mount(root)
  const walk = (n: HostNode): HostNode[] => [n, ...n.children.flatMap(walk)]
  return { root, walk, unmount: () => app.unmount() }
}

test('DocDrawerShell renders an in-place docked reading pane when docked=true and emits close', () => {
  let closed = 0
  const view = mountShell({
    docked: true,
    visible: true,
    width: 600,
    resizing: false,
    closeLabel: 'Close reading pane (Esc)',
    onClose: () => { closed++ },
  })
  try {
    const nodes = view.walk(view.root)
    const aside = nodes.find((n) => n.tag === 'aside' && String(n.props.class ?? '').includes('doc-docked-drawer'))
    assert.ok(aside, 'docked mode should render an in-place <aside class="doc-docked-drawer">')
    assert.equal(
      nodes.some((n) => String(n.props.class ?? '').includes('t-drawer-stub')),
      false,
      'docked mode must not render a teleported overlay <t-drawer>',
    )
    const closeBtn = nodes.find((n) => String(n.props.class ?? '').includes('doc-docked-drawer__close'))
    assert.ok(closeBtn)
    closeBtn!.props.onClick()
    assert.equal(closed, 1)
  } finally {
    view.unmount()
  }
})

test('DocDrawerShell hides docked pane completely when visible=false and uses t-drawer when docked=false', () => {
  const closedDocked = mountShell({ docked: true, visible: false, width: 600, resizing: false })
  try {
    const aside = closedDocked.walk(closedDocked.root).find((n) => n.tag === 'aside')
    assert.equal(aside, undefined)
  } finally {
    closedDocked.unmount()
  }

  const overlay = mountShell({ docked: false, visible: true, width: 654, resizing: false })
  try {
    const drawer = overlay.walk(overlay.root).find((n) => String(n.props.class ?? '').includes('t-drawer-stub'))
    assert.ok(drawer, 'non-docked mode should retain legacy <t-drawer>')
  } finally {
    overlay.unmount()
  }
})
