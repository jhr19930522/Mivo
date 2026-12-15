import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

import {
  applyAutoTagLLMPreset,
  AUTO_TAG_LLM_PRESETS,
  buildAutoTagLLMUpdatePayload,
  filterTagDictionaryEntries,
  matchAutoTagLLMPreset,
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
  // TDesign clearable <t-select> emits undefined when cleared via the × button.
  assert.equal(filterTagDictionaryEntries(entries, undefined, undefined).length, 3)
  assert.equal(filterTagDictionaryEntries(entries, null, null).length, 3)
})

test('tag-dictionary section stays outside overflow-hidden resource-list shell so long lists scroll', () => {
  const settingsSource = readFileSync(new URL('../settings/Settings.vue', import.meta.url), 'utf8')
  const match = settingsSource.match(/'content-wrapper--resource-list':\s*\[([^\]]+)\]/)
  assert.ok(match, 'expected content-wrapper--resource-list binding in Settings.vue')
  assert.ok(!match[1].includes("'tag-dictionary'"), 'tag-dictionary must scroll inside .settings-body instead of being clipped')
})

test('matchAutoTagLLMPreset and applyAutoTagLLMPreset support Google AI Studio native and OpenAI-compatible modes', () => {
  assert.ok(AUTO_TAG_LLM_PRESETS.some((p) => p.id === 'google-ai-studio'))
  assert.ok(AUTO_TAG_LLM_PRESETS.some((p) => p.id === 'google-ai-studio-openai'))

  const nativePreset = matchAutoTagLLMPreset('https://generativelanguage.googleapis.com/v1beta/')
  assert.equal(nativePreset?.id, 'google-ai-studio')
  assert.equal(nativePreset?.apiKeyPlaceholder, 'AIza...')

  const openaiPreset = matchAutoTagLLMPreset('https://generativelanguage.googleapis.com/v1beta/openai/')
  assert.equal(openaiPreset?.id, 'google-ai-studio-openai')

  assert.equal(matchAutoTagLLMPreset('https://custom.internal.example/v1'), undefined)

  const filled = applyAutoTagLLMPreset(
    { baseUrl: '', modelName: '', apiKeyInput: 'AIza-keep-me', clearApiKey: false },
    'google-ai-studio',
  )
  assert.deepEqual(filled, {
    baseUrl: 'https://generativelanguage.googleapis.com/v1beta',
    modelName: 'gemini-2.5-flash',
    apiKeyInput: 'AIza-keep-me',
    clearApiKey: false,
  })

  const payload = buildAutoTagLLMUpdatePayload(filled)
  assert.equal(payload.valid, true)
  assert.deepEqual(payload.payload, {
    base_url: 'https://generativelanguage.googleapis.com/v1beta',
    model_name: 'gemini-2.5-flash',
    api_key: 'AIza-keep-me',
  })
})
