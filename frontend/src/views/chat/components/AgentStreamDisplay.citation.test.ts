import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'
import { resolveCitationChunkId } from '../../../utils/citationMarkdown.ts'

const source = readFileSync(new URL('./AgentStreamDisplay.vue', import.meta.url), 'utf8')

function sliceBetween(from: string, to: string): string {
  const start = source.indexOf(from)
  const end = source.indexOf(to, start)
  assert.ok(start >= 0 && end > start, `Missing slice boundary: ${from} -> ${to}`)
  return source.slice(start, end)
}

function makeElement(className: string, attrs: Record<string, string>) {
  return {
    tagName: 'SPAN',
    closest(selector: string) {
      return selector.split(',').some((s) => s.trim() === `.${className}`) ? this : null
    },
    getAttribute(name: string) {
      return attrs[name] ?? null
    },
  }
}

function createHarness(options: { refs?: any[]; embeddedMode?: boolean } = {}) {
  const drawerSnippet = sliceBetween(
    'const openReferencesDrawer = (',
    'const cleanToolOutputContent = (',
  )
  const clickStart = source.indexOf('const onRootClick = (e: Event) => {')
  const clickEnd = source.indexOf('const onRootKeydown = (e: KeyboardEvent) => {', clickStart)
  assert.ok(clickStart >= 0 && clickEnd > clickStart)
  const keydownEnd = source.indexOf('onMounted(() => {', clickEnd)
  assert.ok(keydownEnd > clickEnd)

  const combined = [
    drawerSnippet,
    source.slice(clickStart, keydownEnd),
    '({ openReferencesDrawer, onRootClick, onRootKeydown })',
  ].join('\n')

  const compiled = ts.transpileModule(combined, {
    compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS },
  }).outputText

  const drawerCalls: any[] = []
  const openedRoutes: string[] = []
  const refs = options.refs ?? []

  const api = vm.runInNewContext(compiled, {
    props: {
      session: { id: 'msg-1' },
      embeddedMode: Boolean(options.embeddedMode),
    },
    referencesDrawer: {
      open: (payload: any) => drawerCalls.push(payload),
    },
    getReferencesForDrawer: (override?: any[]) => (override?.length ? override : refs),
    resolveCitationChunkId,
    citationAnchorText: () => '须在十五个工作日内备案',
    artifactIndexFromEventTarget: () => null,
    openArtifactDrawer: () => {},
    handleCitationActivate: () => {},
    openRouteInNewTab: (path: string) => openedRoutes.push(path),
    openWeKnoraEntity: () => {},
    openWikiDrawer: () => {},
    openImagePreview: () => {},
    WEKNORA_ENTITY_LINK_CLASS: 'weknora-entity-link',
    currentWikiKbId: { value: '' },
    console,
  })

  return { ...api, drawerCalls, openedRoutes }
}

test('AgentStreamDisplay onRootClick and onRootKeydown preserve clause_key, clause_label, and knowledge_id', () => {
  const refs = [
    {
      id: 'chunk-uuid-1',
      knowledge_id: 'doc-reg-1',
      knowledge_title: '商业银行风险管理办法',
      knowledge_base_id: 'kb-reg',
    },
  ]
  const h = createHarness({ refs })
  const kbEl = makeElement('citation-kb', {
    'data-chunk-id': 'DOC-1',
    'data-doc': '商业银行风险管理办法',
    'data-kb-id': 'kb-reg',
    'data-knowledge-id': 'doc-reg-1',
    'data-clause-key': 'art_20_p2',
    'data-clause-label': '第二十条第二款',
  })

  let prevented = false
  let stopped = false
  h.onRootClick({
    target: kbEl,
    preventDefault() { prevented = true },
    stopPropagation() { stopped = true },
  })
  assert.equal(prevented && stopped, true)
  assert.equal(h.drawerCalls.length, 1)
  assert.deepEqual(JSON.parse(JSON.stringify(h.drawerCalls[0].highlight)), {
    chunkId: 'chunk-uuid-1',
    documentTitle: '商业银行风险管理办法',
    knowledgeBaseId: 'kb-reg',
    knowledgeId: 'doc-reg-1',
    clauseKey: 'art_20_p2',
    clauseLabel: '第二十条第二款',
    anchorText: '须在十五个工作日内备案',
    openSource: true,
  })

  let keyPrevented = false
  h.onRootKeydown({
    key: 'Enter',
    target: kbEl,
    preventDefault() { keyPrevented = true },
  })
  assert.equal(keyPrevented, true)
  assert.equal(h.drawerCalls.length, 2)
  assert.deepEqual(
    JSON.parse(JSON.stringify(h.drawerCalls[1].highlight)),
    JSON.parse(JSON.stringify(h.drawerCalls[0].highlight)),
  )
})

test('AgentStreamDisplay handles clause-only citations without chunk_id and opens drawer even when refs are empty', () => {
  const h = createHarness({ refs: [] })
  const clauseOnlyEl = makeElement('citation-kb', {
    'data-chunk-id': '',
    'data-doc': '授信审批办法',
    'data-kb-id': 'kb-reg',
    'data-knowledge-id': 'doc-reg-2',
    'data-clause-key': 'art_12',
    'data-clause-label': '第十二条',
  })

  h.onRootClick({
    target: clauseOnlyEl,
    preventDefault() {},
    stopPropagation() {},
  })
  assert.equal(h.drawerCalls.length, 1)
  assert.equal(h.openedRoutes.length, 0)
  assert.deepEqual(JSON.parse(JSON.stringify(h.drawerCalls[0].highlight)), {
    chunkId: '',
    documentTitle: '授信审批办法',
    knowledgeBaseId: 'kb-reg',
    knowledgeId: 'doc-reg-2',
    clauseKey: 'art_12',
    clauseLabel: '第十二条',
    anchorText: '须在十五个工作日内备案',
    openSource: true,
  })

  // Embedded mode does not allow direct source fallback when refs are empty
  const embedded = createHarness({ refs: [], embeddedMode: true })
  embedded.onRootClick({
    target: clauseOnlyEl,
    preventDefault() {},
    stopPropagation() {},
  })
  assert.equal(embedded.drawerCalls.length, 0)
})
