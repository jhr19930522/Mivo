import assert from 'node:assert/strict'
import test from 'node:test'

import {
  MAX_CLIENT_SHA256_BYTES,
  canActivateModel,
  canEvaluateModel,
  canRollbackModel,
  computeEvalDelta,
  formatEvalMetric,
  formatSampleNegativesCount,
  isTrapZeroRegression,
  modelStateTheme,
  shortenSha256,
  shouldAutoHashModelArchive,
  toClauseRefRows,
  validateGoldenItemForm,
  validateModelUploadForm,
  validateSynthesisForm,
} from './trainingConsoleState.ts'

test('validateSynthesisForm validates optional IDs and bounded maxClauses', () => {
  assert.deepEqual(
    validateSynthesisForm({ knowledgeBaseId: ' kb-1 ', knowledgeId: '', maxClauses: '120' }),
    { valid: true, payload: { knowledge_base_id: 'kb-1', max_clauses: 120 } },
  )
  assert.deepEqual(
    validateSynthesisForm({ knowledgeBaseId: '', knowledgeId: '', maxClauses: '' }),
    { valid: true, payload: {} },
  )
  assert.equal(
    validateSynthesisForm({ knowledgeBaseId: '', knowledgeId: '', maxClauses: '0' }).errorKey,
    'regulationTraining.errors.invalidMaxClauses',
  )
  assert.equal(
    validateSynthesisForm({ knowledgeBaseId: '', knowledgeId: '', maxClauses: '99999' }).errorKey,
    'regulationTraining.errors.invalidMaxClauses',
  )
})

test('validateGoldenItemForm enforces query, expected clauses, and complete clause pairs', () => {
  const ok = validateGoldenItemForm({
    query: '  风险参与是否属于信贷资产转让？ ',
    isTrap: true,
    origin: 'correction',
    expected: [
      { knowledge_id: 'doc-1', clause_key: 'art_12', title: '银保监办发〔2020〕1号' },
      { knowledge_id: '', clause_key: '', title: '' },
    ],
    distractors: [{ knowledge_id: 'doc-2', clause_key: 'art_5', title: '' }],
  })
  assert.equal(ok.valid, true)
  assert.deepEqual(ok.payload, {
    query: '风险参与是否属于信贷资产转让？',
    expected: [{ knowledge_id: 'doc-1', clause_key: 'art_12', title: '银保监办发〔2020〕1号' }],
    distractors: [{ knowledge_id: 'doc-2', clause_key: 'art_5' }],
    is_trap: true,
    origin: 'correction',
  })

  assert.equal(
    validateGoldenItemForm({
      query: '',
      isTrap: false,
      origin: 'manual',
      expected: [{ knowledge_id: 'doc-1', clause_key: 'art_1', title: '' }],
      distractors: [],
    }).errorKey,
    'regulationTraining.errors.goldenQueryRequired',
  )

  assert.equal(
    validateGoldenItemForm({
      query: 'q',
      isTrap: false,
      origin: 'manual',
      expected: [{ knowledge_id: '', clause_key: '', title: '' }],
      distractors: [],
    }).errorKey,
    'regulationTraining.errors.goldenExpectedRequired',
  )

  assert.equal(
    validateGoldenItemForm({
      query: 'q',
      isTrap: false,
      origin: 'manual',
      expected: [{ knowledge_id: 'doc-1', clause_key: '', title: '' }],
      distractors: [],
    }).errorKey,
    'regulationTraining.errors.clauseRowIncomplete',
  )
})

test('validateModelUploadForm enforces file, safe version tag, and 64-hex sha256', () => {
  const blob = new Blob(['weights'])
  const validSha = 'A'.repeat(64)
  const ok = validateModelUploadForm({
    file: blob,
    version: 'reranker-v20261206-180000',
    sha256: validSha,
    exportId: ' exp-1 ',
  })
  assert.equal(ok.valid, true)
  assert.equal(ok.payload?.version, 'reranker-v20261206-180000')
  assert.equal(ok.payload?.sha256, 'a'.repeat(64))
  assert.equal(ok.payload?.export_id, 'exp-1')

  assert.equal(
    validateModelUploadForm({ file: null, version: 'v1', sha256: validSha, exportId: '' }).errorKey,
    'regulationTraining.errors.modelFileRequired',
  )
  assert.equal(
    validateModelUploadForm({ file: blob, version: '../evil', sha256: validSha, exportId: '' }).errorKey,
    'regulationTraining.errors.invalidModelVersion',
  )
  assert.equal(
    validateModelUploadForm({ file: blob, version: 'v1', sha256: 'not-a-sha', exportId: '' }).errorKey,
    'regulationTraining.errors.invalidSha256',
  )
})

test('gatekeeper helpers gate activation strictly on gate_passed and rollback on retired', () => {
  const passedReport = {
    active_version: 'base',
    candidate_version: 'v2',
    active_mrr10: 0.72,
    candidate_mrr10: 0.81,
    active_recall5: 0.8,
    candidate_recall5: 0.88,
    total_items: 40,
    trap_total: 10,
    trap_regressions: 0,
    gate_passed: true,
    failure_reasons: [],
    item_results: [
      {
        golden_item_id: 'gold-1',
        query: '风险参与是否属于信贷资产转让？',
        is_trap: true,
        active_rank: 3,
        candidate_rank: 1,
        active_hit5: true,
        candidate_hit5: true,
        regressed: false,
        notes: 'promoted expected clause',
      },
    ],
    evaluated_at: '2026-12-06T12:00:00Z',
  }
  const failedReport = { ...passedReport, trap_regressions: 1, gate_passed: false, failure_reasons: ['trap regression'] }

  assert.equal(canActivateModel({ state: 'uploaded', eval_report: null }), false)
  assert.equal(canActivateModel({ state: 'rejected', eval_report: failedReport }), false)
  assert.equal(canActivateModel({ state: 'evaluating', eval_report: passedReport }), false)
  assert.equal(canActivateModel({ state: 'active', eval_report: passedReport }), false)
  assert.equal(canActivateModel({ state: 'uploaded', eval_report: passedReport }), true)

  assert.equal(canEvaluateModel({ state: 'uploaded' }), true)
  assert.equal(canEvaluateModel({ state: 'rejected' }), true)
  assert.equal(canEvaluateModel({ state: 'active' }), false)
  assert.equal(canEvaluateModel({ state: 'evaluating' }), false)

  assert.equal(canRollbackModel({ state: 'retired' }), true)
  assert.equal(canRollbackModel({ state: 'active' }), false)
  assert.equal(canRollbackModel({ state: 'rejected' }), false)

  assert.equal(isTrapZeroRegression(passedReport), true)
  assert.equal(isTrapZeroRegression(failedReport), false)
  assert.equal(isTrapZeroRegression(null), false)
})

test('metric formatting, deltas, state themes, and helpers behave deterministically', () => {
  assert.equal(formatEvalMetric(0.81234), '0.8123')
  assert.equal(formatEvalMetric(null), '—')

  assert.deepEqual(computeEvalDelta(0.7, 0.75), { delta: 0.75 - 0.7, formatted: '+0.0500', direction: 'up' })
  assert.deepEqual(computeEvalDelta(0.8, 0.75), { delta: 0.75 - 0.8, formatted: '-0.0500', direction: 'down' })
  assert.deepEqual(computeEvalDelta(0.8, 0.8), { delta: 0, formatted: '0.0000', direction: 'flat' })

  assert.equal(modelStateTheme('active'), 'success')
  assert.equal(modelStateTheme('evaluating'), 'primary')
  assert.equal(modelStateTheme('uploaded'), 'warning')
  assert.equal(modelStateTheme('rejected'), 'danger')
  assert.equal(modelStateTheme('retired'), 'default')

  assert.equal(formatSampleNegativesCount({ negatives: [{ knowledge_id: 'd', clause_key: 'a', text: 't' }] }), 1)
  assert.equal(shortenSha256('0123456789abcdef0123456789abcdef'), '0123456789…abcdef')
  assert.equal(toClauseRefRows([], true).length, 1)

  assert.equal(MAX_CLIENT_SHA256_BYTES, 128 * 1024 * 1024)
  assert.equal(shouldAutoHashModelArchive(null), false)
  assert.equal(shouldAutoHashModelArchive({ size: 0 }), true)
  assert.equal(shouldAutoHashModelArchive({ size: MAX_CLIENT_SHA256_BYTES }), true)
  assert.equal(shouldAutoHashModelArchive({ size: MAX_CLIENT_SHA256_BYTES + 1 }), false)
  assert.equal(shouldAutoHashModelArchive({ size: 2 * 1024 * 1024 * 1024 }), false)
})
