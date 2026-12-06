import assert from 'node:assert/strict'
import test from 'node:test'
import { resolveCitationChunkId, preprocessCitationTags } from './citationMarkdown.ts'

const first = '00000001-0000-4000-8000-000000000001'
const second = '00000002-0000-4000-8000-000000000002'
const refs = [
  { id: first, knowledge_title: 'Handbook', chunk_type: 'text', knowledge_base_id: 'kb' },
  { id: second, knowledge_title: 'Handbook', chunk_type: 'text', knowledge_base_id: 'kb' },
]

for (const id of ['2', 'DOC-2', 'doc-2']) {
  test(`explicit ${id} selects the second passage of the same document`, () => {
    assert.equal(resolveCitationChunkId(id, { doc: 'Handbook', kbId: 'kb' }, refs), second)
  })
}

test('FAQ indices refer to FAQ order, not the first matching document title', () => {
  const mixed = [refs[0], ...refs.map(ref => ({ ...ref, chunk_type: 'faq' }))]
  assert.equal(resolveCitationChunkId('FAQ-2', { doc: 'Handbook' }, mixed), second)
})

test('DOC indices exclude FAQ and web search references', () => {
  const mixed = [{ ...refs[0], chunk_type: 'faq' }, { ...refs[0], chunk_type: 'web_search' }, ...refs]
  assert.equal(resolveCitationChunkId('DOC-2', { doc: 'Handbook' }, mixed), second)
})

test('numeric context indices take precedence even for numeric document titles', () => {
  const numbered = refs.map(ref => ({ ...ref, knowledge_title: '2' }))
  assert.equal(resolveCitationChunkId('2', { doc: '2' }, numbered), second)
})

test('unknown or out-of-range indices retain title recovery', () => {
  for (const id of ['missing', '99', 'FAQ-99', 'DOC-99', '0']) {
    assert.equal(resolveCitationChunkId(id, { doc: 'Handbook' }, refs), first)
  }
})

test('UUID and unavailable-reference behavior is unchanged', () => {
  assert.equal(resolveCitationChunkId(second, { doc: 'Handbook' }, refs), second)
  assert.equal(resolveCitationChunkId('DOC-2', { doc: 'Handbook' }, []), 'DOC-2')
  assert.equal(resolveCitationChunkId('', { doc: 'Handbook' }, refs), '')
  assert.equal(resolveCitationChunkId('invalid', {}, refs), 'invalid')
})

test('rendered citation targets the indexed passage, not the first title match', () => {
  const html = preprocessCitationTags('<kb doc="Handbook" chunk_id="DOC-2" kb_id="kb"/>', refs)
  assert.ok(html.includes(`data-chunk-id="${second}"`))
  assert.ok(!html.includes(`data-chunk-id="${first}"`))
})

test('a conflicting index still recovers the named document', () => {
  const distinct = [refs[0], { ...refs[1], knowledge_title: 'Other' }]
  assert.equal(resolveCitationChunkId('2', { doc: 'Handbook' }, distinct), first)
})

test('an index remains usable when document metadata is unavailable', () => {
  assert.equal(resolveCitationChunkId('2', { doc: 'Handbook' }, refs.map(({ id }) => ({ id }))), second)
})

test('parses clause_key and clause_label on <kb/> tags and emits data attributes and badge', () => {
  const html = preprocessCitationTags(
    '<kb doc="商业银行风险管理办法" chunk_id="DOC-1" kb_id="kb" knowledge_id="doc-1" clause_key="ch2_art20_p2" clause_label="第二十条第二款"/>',
    refs,
  )
  assert.ok(html.includes('data-clause-key="ch2_art20_p2"'))
  assert.ok(html.includes('data-clause-label="第二十条第二款"'))
  assert.ok(html.includes('data-knowledge-id="doc-1"'))
  assert.ok(html.includes('title="商业银行风险管理办法 · 第二十条第二款"'))
  assert.ok(html.includes('<span class="citation-clause">第二十条第二款</span>'))
})

test('keeps <kb/> tag with clause_key when chunk_id is omitted and resolves ref by clause_key', () => {
  const clauseRefs = [
    {
      id: first,
      knowledge_id: 'doc-9',
      knowledge_title: '合规审查办法',
      knowledge_base_id: 'kb-reg',
      clause_key: 'art_12',
      clause_label: '第十二条',
    },
  ]
  const resolvedHtml = preprocessCitationTags(
    '<kb doc="合规审查办法" kb_id="kb-reg" clause_key="art_12"/>',
    clauseRefs,
  )
  assert.ok(resolvedHtml.includes(`data-chunk-id="${first}"`))
  assert.ok(resolvedHtml.includes('data-knowledge-id="doc-9"'))
  assert.ok(resolvedHtml.includes('data-clause-key="art_12"'))
  assert.ok(resolvedHtml.includes('data-clause-label="第十二条"'))

  const standaloneHtml = preprocessCitationTags(
    '<kb doc="合规审查办法" knowledge_id="doc-9" clause_key="art_12" clause_label="第十二条"/>',
    [],
  )
  assert.ok(standaloneHtml.includes('class="citation citation-kb"'))
  assert.ok(standaloneHtml.includes('data-clause-key="art_12"'))
  assert.ok(standaloneHtml.includes('data-knowledge-id="doc-9"'))
})

test('hydrates both data-clause-key and data-clause-label symmetrically from matched reference metadata', () => {
  const metadataRefs = [
    {
      id: first,
      knowledge_id: 'doc-11',
      knowledge_title: '风控制度',
      knowledge_base_id: 'kb-reg',
      metadata: {
        clause_key: 'ch3_art15',
        clause_label: '第十五条',
      },
    },
  ]
  const html = preprocessCitationTags('<kb doc="风控制度" chunk_id="DOC-1" kb_id="kb-reg"/>', metadataRefs)
  assert.ok(html.includes(`data-chunk-id="${first}"`))
  assert.ok(html.includes('data-knowledge-id="doc-11"'))
  assert.ok(html.includes('data-clause-key="ch3_art15"'))
  assert.ok(html.includes('data-clause-label="第十五条"'))
  assert.ok(html.includes('<span class="citation-clause">第十五条</span>'))
})
