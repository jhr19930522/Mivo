import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import ts from 'typescript'

class FakeFormData {
  entries: Array<[string, unknown]> = []
  append(key: string, value: unknown) {
    this.entries.push([key, value])
  }
}

function loadTrainingApi() {
  const calls: Array<{ method: string; url: string; data?: unknown; config?: unknown; hasProgress?: boolean }> = []
  const source = readFileSync(new URL('./training.ts', import.meta.url), 'utf8')
  const compiled = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText
  const exports: Record<string, any> = {}
  runInNewContext(compiled, {
    exports,
    URLSearchParams,
    encodeURIComponent,
    FormData: FakeFormData,
    require(name: string) {
      if (name === '../utils/request') {
        return {
          get: async (url: string) => {
            calls.push({ method: 'GET', url })
            return { success: true, data: {} }
          },
          getDown: async (url: string) => {
            calls.push({ method: 'GET_DOWN', url })
            return new Blob(['zip'])
          },
          post: async (url: string, data: unknown, config?: unknown) => {
            calls.push(config === undefined ? { method: 'POST', url, data } : { method: 'POST', url, data, config })
            return { success: true, data: {} }
          },
          postUpload: async (url: string, data: unknown, onProgress?: unknown) => {
            calls.push({ method: 'POST_UPLOAD', url, data, hasProgress: typeof onProgress === 'function' })
            return { success: true, data: {} }
          },
          put: async (url: string, data: unknown) => {
            calls.push({ method: 'PUT', url, data })
            return { success: true, data: {} }
          },
          patch: async (url: string, data: unknown) => {
            calls.push({ method: 'PATCH', url, data })
            return { success: true, data: {} }
          },
          del: async (url: string) => {
            calls.push({ method: 'DELETE', url })
            return { success: true }
          },
        }
      }
      throw new Error(`Unexpected import: ${name}`)
    },
  })
  return { api: exports, calls }
}

test('createCitationCorrection posts to /api/v1/citation-corrections with full payload', async () => {
  const { api, calls } = loadTrainingApi()
  const payload = {
    session_id: 'sess-1',
    message_id: 'msg-2',
    query: '风险参与和信贷资产转让有什么区别？',
    wrong_knowledge_id: 'doc-wrong',
    wrong_clause_key: 'art_10',
    correct_knowledge_id: 'doc-right',
    correct_clause_key: 'art_12_p1',
    is_trap_candidate: true,
  }
  await api.createCitationCorrection(payload)
  assert.deepEqual(calls, [
    { method: 'POST', url: '/api/v1/citation-corrections', data: payload },
  ])
})

test('training config and synthesis endpoints use locked routes', async () => {
  const { api, calls } = loadTrainingApi()
  await api.getTrainingConfig()
  await api.updateTrainingConfig({ teacher_model_id: 'model-teacher-1' })
  await api.triggerTrainingSynthesis({ knowledge_base_id: 'kb-1', max_clauses: 50 })

  assert.deepEqual(JSON.parse(JSON.stringify(calls)), [
    { method: 'GET', url: '/api/v1/training/config' },
    { method: 'PUT', url: '/api/v1/training/config', data: { teacher_model_id: 'model-teacher-1' } },
    { method: 'POST', url: '/api/v1/training/synthesize', data: { knowledge_base_id: 'kb-1', max_clauses: 50 } },
  ])
})

test('training samples list encodes filters/pagination and patch encodes id', async () => {
  const { api, calls } = loadTrainingApi()
  await api.listTrainingSamples()
  await api.listTrainingSamples({ origin: 'correction', state: 'active', page: 2, page_size: 50 })
  await api.updateTrainingSampleState('sample/1', 'rejected')

  assert.deepEqual(JSON.parse(JSON.stringify(calls)), [
    { method: 'GET', url: '/api/v1/training/samples?page=1&page_size=20' },
    { method: 'GET', url: '/api/v1/training/samples?origin=correction&state=active&page=2&page_size=50' },
    { method: 'PATCH', url: '/api/v1/training/samples/sample%2F1', data: { state: 'rejected' } },
  ])
})

test('golden dataset CRUD endpoints use locked routes and query params', async () => {
  const { api, calls } = loadTrainingApi()
  const item = {
    query: '单一客户授信集中度上限是多少？',
    expected: [{ knowledge_id: 'doc-1', clause_key: 'art_15' }],
    distractors: [{ knowledge_id: 'doc-2', clause_key: 'art_16' }],
    is_trap: true,
    origin: 'manual',
  }
  await api.listGoldenItems()
  await api.listGoldenItems(true)
  await api.createGoldenItem(item)
  await api.updateGoldenItem('gold/1', item)
  await api.deleteGoldenItem('gold/1')

  assert.deepEqual(JSON.parse(JSON.stringify(calls)), [
    { method: 'GET', url: '/api/v1/training/golden-items?trap_only=false' },
    { method: 'GET', url: '/api/v1/training/golden-items?trap_only=true' },
    { method: 'POST', url: '/api/v1/training/golden-items', data: item },
    { method: 'PUT', url: '/api/v1/training/golden-items/gold%2F1', data: item },
    { method: 'DELETE', url: '/api/v1/training/golden-items/gold%2F1' },
  ])
})

test('exports list, create, download URL helper, and binary download work cleanly', async () => {
  const { api, calls } = loadTrainingApi()
  await api.listTrainingExports()
  await api.createTrainingExport()
  assert.equal(api.getTrainingExportDownloadUrl('exp/42'), '/api/v1/training/exports/exp%2F42/download')
  assert.equal(
    api.getTrainingExportDownloadUrl('exp-42', '/app/weknora/'),
    '/app/weknora/api/v1/training/exports/exp-42/download',
  )
  await api.downloadTrainingExport('exp/42')

  assert.deepEqual(JSON.parse(JSON.stringify(calls)), [
    { method: 'GET', url: '/api/v1/training/exports' },
    { method: 'POST', url: '/api/v1/training/exports', data: {}, config: { timeout: 300_000 } },
    { method: 'GET_DOWN', url: '/api/v1/training/exports/exp%2F42/download' },
  ])
})

test('model versions list, multipart upload, evaluate, activate, and rollback hit locked endpoints', async () => {
  const { api, calls } = loadTrainingApi()
  const fakeBlob = new Blob(['tarball'])
  await api.listModelVersions()
  await api.uploadModelVersion(
    {
      file: fakeBlob,
      version: 'reranker-v20261206-180000',
      sha256: 'a'.repeat(64),
      export_id: 'exp-7',
    },
    () => {},
  )
  await api.evaluateModelVersion('mv/1')
  await api.activateModelVersion('mv/1')
  await api.rollbackModelVersion('mv/0')

  assert.equal(calls[0]?.method, 'GET')
  assert.equal(calls[0]?.url, '/api/v1/training/models')

  assert.equal(calls[1]?.method, 'POST_UPLOAD')
  assert.equal(calls[1]?.url, '/api/v1/training/models')
  assert.equal(calls[1]?.hasProgress, true)
  const form = calls[1]?.data as FakeFormData
  assert.deepEqual(form.entries, [
    ['file', fakeBlob],
    ['version', 'reranker-v20261206-180000'],
    ['sha256', 'a'.repeat(64)],
    ['export_id', 'exp-7'],
  ])

  assert.deepEqual(JSON.parse(JSON.stringify(calls.slice(2))), [
    { method: 'POST', url: '/api/v1/training/models/mv%2F1/evaluate', data: {}, config: { timeout: 600_000 } },
    { method: 'POST', url: '/api/v1/training/models/mv%2F1/activate', data: {}, config: { timeout: 600_000 } },
    { method: 'POST', url: '/api/v1/training/models/mv%2F0/rollback', data: {}, config: { timeout: 600_000 } },
  ])
})

test('nginx.conf and docker-entrypoint.sh configure MAX_MODEL_ARCHIVE_SIZE and long timeouts for training model routes', () => {
  const nginxConf = readFileSync(new URL('../../nginx.conf', import.meta.url), 'utf8')
  const apiProxyConf = readFileSync(new URL('../../nginx-api-proxy.conf', import.meta.url), 'utf8')
  const entrypoint = readFileSync(new URL('../../docker-entrypoint.sh', import.meta.url), 'utf8')

  const modelUploadBlock = nginxConf.match(
    /location\s+~\s+\^\/api\/v1\/training\/models\/\?\$\s*\{([\s\S]*?)\r?\n\s*\}/,
  )
  assert.ok(modelUploadBlock, 'nginx.conf must define dedicated regex location for /api/v1/training/models')
  assert.match(modelUploadBlock[1], /client_max_body_size\s+\$\{MAX_MODEL_ARCHIVE_SIZE\};/)
  assert.match(modelUploadBlock[1], /proxy_request_buffering\s+off;/)
  assert.match(modelUploadBlock[1], /proxy_pass\s+\$\{APP_SCHEME\}:\/\/\$\{APP_HOST\}:\$\{APP_PORT\};/)
  assert.match(modelUploadBlock[1], /include\s+\/etc\/nginx\/api-proxy\.conf;/)
  assert.doesNotMatch(
    modelUploadBlock[1],
    /proxy_(read|send)_timeout/,
    'avoid duplicating timeout directives already provided by api-proxy.conf',
  )

  const readTimeout = apiProxyConf.match(/proxy_read_timeout\s+(\d+)s;/)
  const sendTimeout = apiProxyConf.match(/proxy_send_timeout\s+(\d+)s;/)
  assert.ok(readTimeout && Number(readTimeout[1]) >= 600, 'api-proxy.conf proxy_read_timeout must be >= 600s')
  assert.ok(sendTimeout && Number(sendTimeout[1]) >= 600, 'api-proxy.conf proxy_send_timeout must be >= 600s')

  assert.match(entrypoint, /export\s+MAX_MODEL_ARCHIVE_SIZE=\$\{MAX_MODEL_ARCHIVE_SIZE:-4096M\}/)
  assert.match(entrypoint, /envsubst\s+'[^']*\$\{MAX_MODEL_ARCHIVE_SIZE\}[^']*'/)
})
