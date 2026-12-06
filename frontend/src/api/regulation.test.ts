import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import ts from 'typescript'

function loadRegulationApi() {
  const calls: Array<{ method: string; url: string; data?: unknown }> = []
  const source = readFileSync(new URL('./regulation.ts', import.meta.url), 'utf8')
  const compiled = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText
  const exports: Record<string, any> = {}
  runInNewContext(compiled, {
    exports,
    URLSearchParams,
    encodeURIComponent,
    require(name: string) {
      if (name === '../utils/request') {
        return {
          get: async (url: string) => {
            calls.push({ method: 'GET', url })
            return { success: true, data: {} }
          },
          patch: async (url: string, data: unknown) => {
            calls.push({ method: 'PATCH', url, data })
            return { success: true, data: {} }
          },
          post: async (url: string, data: unknown) => {
            calls.push({ method: 'POST', url, data })
            return { success: true, data: {} }
          },
        }
      }
      throw new Error(`Unexpected import: ${name}`)
    },
  })
  return { api: exports, calls }
}

test('updateKnowledgeRegulationMetadata issues PATCH to the locked knowledge regulation-metadata endpoint', async () => {
  const { api, calls } = loadRegulationApi()
  const patch = {
    doc_number: '银保监发〔2023〕1号',
    issuing_authority: '国家金融监督管理总局',
    effective_date: '2023-06-01',
    effectiveness_status: 'effective',
    business_lines: ['零售金融', '风险管理'],
  }

  await api.updateKnowledgeRegulationMetadata('doc/1', patch)
  assert.deepEqual(calls, [
    {
      method: 'PATCH',
      url: '/api/v1/knowledge/doc%2F1/regulation-metadata',
      data: patch,
    },
  ])
})

test('listSupersedeCandidates defaults to state=pending and encodes custom states', async () => {
  const { api, calls } = loadRegulationApi()

  await api.listSupersedeCandidates('space-1')
  await api.listSupersedeCandidates('space-1', 'marked_repealed')
  await api.listSupersedeCandidates('space-1', '')

  assert.deepEqual(calls, [
    {
      method: 'GET',
      url: '/api/v1/knowledge-bases/space-1/supersede-candidates?state=pending',
    },
    {
      method: 'GET',
      url: '/api/v1/knowledge-bases/space-1/supersede-candidates?state=marked_repealed',
    },
    {
      method: 'GET',
      url: '/api/v1/knowledge-bases/space-1/supersede-candidates',
    },
  ])
})

test('resolveSupersedeCandidate issues POST with the chosen action and optional old_knowledge_id', async () => {
  const { api, calls } = loadRegulationApi()

  await api.resolveSupersedeCandidate('cand-9', 'mark_repealed')
  await api.resolveSupersedeCandidate('cand-10', 'mark_partial', { oldKnowledgeId: 'doc-older' })
  await api.resolveSupersedeCandidate('cand-11', 'dismiss')

  assert.deepEqual(JSON.parse(JSON.stringify(calls)), [
    {
      method: 'POST',
      url: '/api/v1/supersede-candidates/cand-9/resolve',
      data: { action: 'mark_repealed' },
    },
    {
      method: 'POST',
      url: '/api/v1/supersede-candidates/cand-10/resolve',
      data: { action: 'mark_partial', old_knowledge_id: 'doc-older' },
    },
    {
      method: 'POST',
      url: '/api/v1/supersede-candidates/cand-11/resolve',
      data: { action: 'dismiss' },
    },
  ])
})

test('getRegulationClause encodes both knowledgeId and clauseKey', async () => {
  const { api, calls } = loadRegulationApi()

  await api.getRegulationClause('doc-42', 'ch_2/art_20#p2')
  assert.deepEqual(calls, [
    {
      method: 'GET',
      url: '/api/v1/knowledge/doc-42/clauses/ch_2%2Fart_20%23p2',
    },
  ])
})
