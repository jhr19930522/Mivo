import assert from 'node:assert/strict'
import test from 'node:test'

import {
  buildAutoTagLLMUpdatePayload,
  filterTagDictionaryEntries,
  validateTagDictionaryForm,
  type TagDictionaryEntry,
} from './tagDictionaryState'

test('validateTagDictionaryForm trims fields and rejects blank names', () => {
  assert.equal(validateTagDictionaryForm({ name: '   ', color: '', category: '', description: '' }).valid, false)

  const ok = validateTagDictionaryForm({
    name: '  Compliance  ',
    color: ' #1677ff ',
    category: ' Governance ',
    description: ' Legal & audit ',
  })
  assert.equal(ok.valid, true)
  assert.deepEqual(ok.payload, {
    name: 'Compliance',
    color: '#1677ff',
    category: 'Governance',
    description: 'Legal & audit',
  })
})

test('buildAutoTagLLMUpdatePayload preserves existing secret when apiKey input is blank', () => {
  const keepSecret = buildAutoTagLLMUpdatePayload({
    baseUrl: ' https://api.openai.com/v1 ',
    modelName: ' gpt-4o-mini ',
    apiKeyInput: '   ',
    clearApiKey: false,
  })
  assert.equal(keepSecret.valid, true)
  assert.deepEqual(keepSecret.payload, {
    base_url: 'https://api.openai.com/v1',
    model_name: 'gpt-4o-mini',
  })

  const replaceSecret = buildAutoTagLLMUpdatePayload({
    baseUrl: 'https://api.deepseek.com/v1',
    modelName: 'deepseek-chat',
    apiKeyInput: 'sk-new-secret-123',
    clearApiKey: false,
  })
  assert.equal(replaceSecret.valid, true)
  assert.deepEqual(replaceSecret.payload, {
    base_url: 'https://api.deepseek.com/v1',
    model_name: 'deepseek-chat',
    api_key: 'sk-new-secret-123',
  })

  const cleared = buildAutoTagLLMUpdatePayload({
    baseUrl: 'https://api.deepseek.com/v1',
    modelName: 'deepseek-chat',
    apiKeyInput: '',
    clearApiKey: true,
  })
  assert.equal(cleared.valid, true)
  assert.deepEqual(cleared.payload, {
    base_url: 'https://api.deepseek.com/v1',
    model_name: 'deepseek-chat',
    clear_api_key: true,
  })

  const invalidUrl = buildAutoTagLLMUpdatePayload({
    baseUrl: 'ftp://invalid.example.com',
    modelName: 'gpt-4o-mini',
    apiKeyInput: '',
    clearApiKey: false,
  })
  assert.equal(invalidUrl.valid, false)
})

test('filterTagDictionaryEntries filters by category and case-insensitive keyword', () => {
  const entries: TagDictionaryEntry[] = [
    { id: '1', name: 'Compliance', color: '#1677ff', category: 'Governance', description: 'SOC2 audit' },
    { id: '2', name: 'Architecture', color: '#722ed1', category: 'Engineering', description: 'System design' },
    { id: '3', name: 'Onboarding', color: '#52c41a', category: 'People', description: 'New member guide' },
  ]

  assert.equal(filterTagDictionaryEntries(entries, '', '').length, 3)
  assert.deepEqual(
    filterTagDictionaryEntries(entries, '', 'Engineering').map((e) => e.id),
    ['2'],
  )
  assert.deepEqual(
    filterTagDictionaryEntries(entries, 'soc2', '').map((e) => e.id),
    ['1'],
  )
})
