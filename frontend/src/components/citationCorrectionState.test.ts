import assert from 'node:assert/strict'
import test from 'node:test'

import {
  buildInitialCorrectionForm,
  extractClausePreviewExcerpt,
  isChunkFallbackClause,
  isForbiddenCorrectionError,
  resolveWrongClauseDisplay,
  validateCitationCorrectionForm,
} from './citationCorrectionState.ts'

test('buildInitialCorrectionForm prefills clause key or falls back to chunkId', () => {
  const clauseTarget = {
    sessionId: 's1',
    messageId: 'm1',
    query: '授信集中度上限要求？',
    wrongKnowledgeId: 'doc-1',
    wrongDocumentTitle: '商业银行大额风险暴露管理办法',
    wrongClauseKey: 'art_20_p2',
    wrongClauseLabel: '第二十条第二款',
    chunkId: 'chunk-99',
  }
  const form = buildInitialCorrectionForm(clauseTarget)
  assert.equal(form.query, '授信集中度上限要求？')
  assert.equal(form.wrongKnowledgeId, 'doc-1')
  assert.equal(form.wrongClauseKey, 'art_20_p2')
  assert.equal(form.correctKnowledgeId, '')
  assert.equal(form.correctClauseKey, '')
  assert.equal(form.isTrapCandidate, false)
  assert.equal(isChunkFallbackClause(clauseTarget), false)
  assert.equal(resolveWrongClauseDisplay(clauseTarget), '第二十条第二款 (art_20_p2)')

  const chunkFallbackTarget = {
    wrongKnowledgeId: 'doc-2',
    chunkId: 'chunk-only-7',
  }
  const fallbackForm = buildInitialCorrectionForm(chunkFallbackTarget)
  assert.equal(fallbackForm.wrongClauseKey, 'chunk-only-7')
  assert.equal(isChunkFallbackClause(chunkFallbackTarget), true)
  assert.equal(resolveWrongClauseDisplay(chunkFallbackTarget), 'chunk-only-7')
})

test('validateCitationCorrectionForm accepts pure mis-retrieval and full correct-clause binding', () => {
  const misRetrieved = validateCitationCorrectionForm(
    {
      query: '  风险参与是否属于信贷资产转让？ ',
      wrongKnowledgeId: 'doc-wrong',
      wrongClauseKey: 'art_5',
      correctKnowledgeId: '',
      correctClauseKey: '',
      isTrapCandidate: true,
    },
    { sessionId: 'sess-1', messageId: 'msg-1' },
  )
  assert.equal(misRetrieved.valid, true)
  assert.deepEqual(misRetrieved.payload, {
    session_id: 'sess-1',
    message_id: 'msg-1',
    query: '风险参与是否属于信贷资产转让？',
    wrong_knowledge_id: 'doc-wrong',
    wrong_clause_key: 'art_5',
    is_trap_candidate: true,
  })

  const bound = validateCitationCorrectionForm({
    query: '风险参与是否属于信贷资产转让？',
    wrongKnowledgeId: 'doc-wrong',
    wrongClauseKey: 'art_5',
    correctKnowledgeId: 'doc-right',
    correctClauseKey: 'art_12_p1',
    isTrapCandidate: false,
  })
  assert.equal(bound.valid, true)
  assert.deepEqual(bound.payload, {
    query: '风险参与是否属于信贷资产转让？',
    wrong_knowledge_id: 'doc-wrong',
    wrong_clause_key: 'art_5',
    correct_knowledge_id: 'doc-right',
    correct_clause_key: 'art_12_p1',
    is_trap_candidate: false,
  })
})

test('validateCitationCorrectionForm rejects missing required fields, half-bound correct pairs, and identical clause', () => {
  assert.equal(
    validateCitationCorrectionForm({
      query: '   ',
      wrongKnowledgeId: 'doc-1',
      wrongClauseKey: 'art_1',
      correctKnowledgeId: '',
      correctClauseKey: '',
      isTrapCandidate: false,
    }).errorKey,
    'chat.citationCorrection.errors.queryRequired',
  )

  assert.equal(
    validateCitationCorrectionForm({
      query: 'q',
      wrongKnowledgeId: '',
      wrongClauseKey: 'art_1',
      correctKnowledgeId: '',
      correctClauseKey: '',
      isTrapCandidate: false,
    }).errorKey,
    'chat.citationCorrection.errors.wrongDocumentRequired',
  )

  assert.equal(
    validateCitationCorrectionForm({
      query: 'q',
      wrongKnowledgeId: 'doc-1',
      wrongClauseKey: '',
      correctKnowledgeId: '',
      correctClauseKey: '',
      isTrapCandidate: false,
    }).errorKey,
    'chat.citationCorrection.errors.wrongClauseRequired',
  )

  assert.equal(
    validateCitationCorrectionForm({
      query: 'q',
      wrongKnowledgeId: 'doc-1',
      wrongClauseKey: 'art_1',
      correctKnowledgeId: 'doc-2',
      correctClauseKey: '',
      isTrapCandidate: false,
    }).errorKey,
    'chat.citationCorrection.errors.correctPairRequired',
  )

  assert.equal(
    validateCitationCorrectionForm({
      query: 'q',
      wrongKnowledgeId: 'doc-1',
      wrongClauseKey: 'art_1',
      correctKnowledgeId: 'doc-1',
      correctClauseKey: 'art_1',
      isTrapCandidate: false,
    }).errorKey,
    'chat.citationCorrection.errors.sameAsWrong',
  )
})

test('isForbiddenCorrectionError detects 403 across axios and WithStatus error shapes', () => {
  assert.equal(isForbiddenCorrectionError({ $httpStatus: 403 }), true)
  assert.equal(isForbiddenCorrectionError({ status: 403 }), true)
  assert.equal(isForbiddenCorrectionError({ response: { status: 403 } }), true)
  assert.equal(isForbiddenCorrectionError({ status: 400 }), false)
  assert.equal(isForbiddenCorrectionError(null), false)
})

test('extractClausePreviewExcerpt formats breadcrumb and truncates long chunk text', () => {
  assert.equal(extractClausePreviewExcerpt(null), null)
  const preview = extractClausePreviewExcerpt(
    {
      breadcrumb: '第三章 > 第二十条',
      chunks: [{ content: 'a'.repeat(50) }, { content: 'b'.repeat(50) }],
    },
    40,
  )
  assert.equal(preview?.title, '第三章 > 第二十条')
  assert.equal(preview?.excerpt, `${'a'.repeat(40)}…`)
})
