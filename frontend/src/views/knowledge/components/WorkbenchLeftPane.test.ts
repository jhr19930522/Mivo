import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import * as vue from 'vue'
import * as vueI18n from 'vue-i18n'
import { createI18n } from 'vue-i18n'
import enUS from '../../../i18n/locales/en-US'
import * as workbenchSpaces from '../workbenchSpaces'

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

function mountLeftPane(props: Record<string, unknown>) {
  const source = readFileSync(new URL('./WorkbenchLeftPane.vue', import.meta.url), 'utf8')
  const { descriptor } = parse(source, { filename: 'WorkbenchLeftPane.vue' })
  const script = compileScript(descriptor, { id: 'workbench-left-pane-test', inlineTemplate: true }).content
  const exports: any = {}

  const FolderTreeStub = vue.defineComponent({
    name: 'KbFolderTree',
    props: ['tree', 'selectedPath', 'loading', 'collapsed', 'canEdit', 'rootLabel'],
    emits: ['select', 'update:collapsed', 'rename'],
    setup(treeProps, { emit }) {
      return () =>
        vue.h('div', {
          class: 'kb-folder-tree-stub',
          'data-selected-path': treeProps.selectedPath,
          onSelect: (p: string) => emit('select', p),
          onRename: (payload: { from: string; to: string }) => emit('rename', payload),
        })
    },
  })

  runInNewContext(
    ts.transpileModule(script, {
      compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    }).outputText,
    {
      exports,
      console,
      Set,
      require(name: string) {
        if (name === 'vue') return vue
        if (name === 'vue-i18n') return vueI18n
        if (name === '../workbenchSpaces') return workbenchSpaces
        if (name === './KbFolderTree.vue') return FolderTreeStub
        throw new Error(`Unexpected dependency: ${name}`)
      },
    },
  )

  const renderer = vue.createRenderer<HostNode, HostNode>({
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

  const app = renderer.createApp(exports.default, props)
  app.use(createI18n({ legacy: false, locale: 'en-US', messages: { 'en-US': enUS } }))
  for (const name of ['t-icon', 't-tooltip', 't-input', 't-loading', 't-button']) {
    app.component(name, vue.defineComponent({ name, setup: (_, { slots }) => () => vue.h('span', slots.default?.()) }))
  }
  const root = el('root')
  app.mount(root)
  const walk = (n: HostNode): HostNode[] => [n, ...n.children.flatMap(walk)]
  const textOf = (n: HostNode): string => (n.kind === 'text' ? (n.text ?? '') : n.children.map(textOf).join(''))
  return { root, walk, textOf, unmount: () => app.unmount() }
}

test('WorkbenchLeftPane renders Space switcher tiers, Folder tree, and Tag filter and emits selections', () => {
  const selectedSpaces: string[] = []
  const selectedFolders: string[] = []
  const tagUpdates: string[][] = []
  let created = 0

  const view = mountLeftPane({
    spaces: [
      { id: 'plaza', name: 'Company Plaza', space_type: 'public_plaza' },
      { id: 'eng', name: 'Engineering', space_type: 'department_project' },
      { id: 'vault', name: 'My Vault', space_type: 'personal_vault' },
    ],
    currentSpaceId: 'plaza',
    currentUserId: 'member-1',
    canCreateSpace: true,
    folderTree: { root_document_count: 1, total_document_count: 2, folders: [{ path: 'specs', name: 'specs', document_count: 1, total_count: 1 }] },
    selectedFolderPath: '',
    folderTreeLoading: false,
    canEdit: true,
    rootLabel: 'Company Plaza',
    tags: [
      { id: 't1', name: 'Architecture' },
      { id: 't2', name: 'Onboarding' },
    ],
    selectedTagIds: ['t1'],
    tagSearchQuery: '',
    tagLoading: false,
    tagHasMore: false,
    collapsed: false,
    onSelectSpace: (id: string) => selectedSpaces.push(id),
    onCreateSpace: () => { created++ },
    onSelectFolder: (path: string) => selectedFolders.push(path),
    'onUpdate:selectedTagIds': (ids: string[]) => tagUpdates.push(ids),
  })

  try {
    const hasClass = (n: HostNode, cls: string) => String(n.props.class ?? '').split(/\s+/).includes(cls)
    const nodes = view.walk(view.root)
    const spaceButtons = nodes.filter((n) => hasClass(n, 'workbench-space-item'))
    assert.equal(spaceButtons.length, 3)
    assert.equal(spaceButtons[0].props['data-space-id'], 'plaza')
    assert.equal(spaceButtons[1].props['data-space-id'], 'eng')
    assert.equal(spaceButtons[2].props['data-space-id'], 'vault')

    // Click Engineering Space
    spaceButtons[1].props.onClick()
    assert.deepEqual(selectedSpaces, ['eng'])

    // Folder tree mounted inside left pane
    const folderTree = nodes.find((n) => hasClass(n, 'kb-folder-tree-stub'))
    assert.ok(folderTree, 'Folder tree should be mounted in the left pane')
    folderTree!.props.onSelect('specs')
    assert.deepEqual(selectedFolders, ['specs'])

    // Tag filter chips
    const tagButtons = nodes.filter((n) => hasClass(n, 'workbench-tag-item'))
    assert.equal(tagButtons.length, 2)
    // Click t2 (add)
    tagButtons[1].props.onClick()
    assert.deepEqual([...tagUpdates[0]], ['t1', 't2'])
    // Click t1 (remove)
    tagButtons[0].props.onClick()
    assert.deepEqual([...tagUpdates[1]], [])

    // Create space button
    const createBtn = nodes.find((n) => hasClass(n, 'workbench-create-space-btn'))
    assert.ok(createBtn)
    createBtn!.props.onClick()
    assert.equal(created, 1)
  } finally {
    view.unmount()
  }
})
