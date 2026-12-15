export interface TagDictionaryEntry {
  id: string
  name: string
  color?: string
  category?: string
  description?: string
  sort_order?: number
  created_by?: string
  created_at?: string
  updated_at?: string
}

export interface TagDictionaryFormValues {
  name: string
  color: string
  category: string
  description: string
}

export interface TagDictionaryFormResult {
  valid: boolean
  errorKey?: string
  payload?: {
    name: string
    color: string
    category: string
    description: string
  }
}

export interface AutoTagLLMFormValues {
  baseUrl: string
  modelName: string
  apiKeyInput: string
  clearApiKey: boolean
}

export interface AutoTagLLMUpdatePayload {
  base_url: string
  model_name: string
  api_key?: string
  clear_api_key?: boolean
}

export interface AutoTagLLMValidationResult {
  valid: boolean
  errorKey?: string
  payload?: AutoTagLLMUpdatePayload
}

export type AutoTagLLMPresetId =
  | 'google-ai-studio'
  | 'google-ai-studio-openai'
  | 'openai'
  | 'deepseek'
  | 'aliyun'

export interface AutoTagLLMPreset {
  id: AutoTagLLMPresetId
  labelKey: string
  baseUrl: string
  modelName: string
  apiKeyPlaceholder: string
  docsUrl?: string
}

export const AUTO_TAG_LLM_PRESETS: readonly AutoTagLLMPreset[] = [
  {
    id: 'google-ai-studio',
    labelKey: 'tagDictionary.llm.presets.googleAiStudio',
    baseUrl: 'https://generativelanguage.googleapis.com/v1beta',
    modelName: 'gemini-2.5-flash',
    apiKeyPlaceholder: 'AIza...',
    docsUrl: 'https://aistudio.google.com/apikey',
  },
  {
    id: 'google-ai-studio-openai',
    labelKey: 'tagDictionary.llm.presets.googleAiStudioOpenai',
    baseUrl: 'https://generativelanguage.googleapis.com/v1beta/openai',
    modelName: 'gemini-2.5-flash',
    apiKeyPlaceholder: 'AIza...',
    docsUrl: 'https://aistudio.google.com/apikey',
  },
  {
    id: 'openai',
    labelKey: 'tagDictionary.llm.presets.openai',
    baseUrl: 'https://api.openai.com/v1',
    modelName: 'gpt-4o-mini',
    apiKeyPlaceholder: 'sk-...',
  },
  {
    id: 'deepseek',
    labelKey: 'tagDictionary.llm.presets.deepseek',
    baseUrl: 'https://api.deepseek.com/v1',
    modelName: 'deepseek-chat',
    apiKeyPlaceholder: 'sk-...',
  },
  {
    id: 'aliyun',
    labelKey: 'tagDictionary.llm.presets.aliyun',
    baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
    modelName: 'qwen-plus',
    apiKeyPlaceholder: 'sk-...',
  },
] as const

function normalizeBaseUrl(raw: string): string {
  return String(raw || '').trim().replace(/\/+$/, '').toLowerCase()
}

export function matchAutoTagLLMPreset(baseUrl: string): AutoTagLLMPreset | undefined {
  const normalized = normalizeBaseUrl(baseUrl)
  if (!normalized) return undefined
  const exact = AUTO_TAG_LLM_PRESETS.find((preset) => normalizeBaseUrl(preset.baseUrl) === normalized)
  if (exact) return exact
  if (normalized.includes('generativelanguage.googleapis.com')) {
    const id: AutoTagLLMPresetId = normalized.endsWith('/openai')
      ? 'google-ai-studio-openai'
      : 'google-ai-studio'
    return AUTO_TAG_LLM_PRESETS.find((preset) => preset.id === id)
  }
  return undefined
}

export function applyAutoTagLLMPreset(
  values: AutoTagLLMFormValues,
  presetId: AutoTagLLMPresetId,
): AutoTagLLMFormValues {
  const preset = AUTO_TAG_LLM_PRESETS.find((item) => item.id === presetId)
  if (!preset) return { ...values }
  return {
    ...values,
    baseUrl: preset.baseUrl,
    modelName: preset.modelName,
  }
}

export const TAG_DICTIONARY_PRESET_COLORS = [
  '#1677ff',
  '#52c41a',
  '#722ed1',
  '#fa8c16',
  '#eb2f96',
  '#13c2c2',
  '#2f54eb',
  '#faad14',
] as const

export function validateTagDictionaryForm(values: TagDictionaryFormValues): TagDictionaryFormResult {
  const name = String(values.name ?? '').trim()
  if (!name) {
    return { valid: false, errorKey: 'tagDictionary.errors.nameRequired' }
  }
  if (Array.from(name).length > 128) {
    return { valid: false, errorKey: 'tagDictionary.errors.nameTooLong' }
  }
  return {
    valid: true,
    payload: {
      name,
      color: String(values.color ?? '').trim(),
      category: String(values.category ?? '').trim(),
      description: String(values.description ?? '').trim(),
    },
  }
}

export function buildAutoTagLLMUpdatePayload(values: AutoTagLLMFormValues): AutoTagLLMValidationResult {
  const baseUrl = String(values.baseUrl ?? '').trim()
  const modelName = String(values.modelName ?? '').trim()
  if (baseUrl) {
    try {
      const parsed = new URL(baseUrl)
      if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
        return { valid: false, errorKey: 'tagDictionary.errors.invalidBaseUrl' }
      }
    } catch {
      return { valid: false, errorKey: 'tagDictionary.errors.invalidBaseUrl' }
    }
  }
  const payload: AutoTagLLMUpdatePayload = {
    base_url: baseUrl,
    model_name: modelName,
  }
  if (values.clearApiKey) {
    payload.clear_api_key = true
  } else {
    const trimmedKey = String(values.apiKeyInput ?? '').trim()
    if (trimmedKey) {
      payload.api_key = trimmedKey
    }
  }
  return { valid: true, payload }
}

export function filterTagDictionaryEntries(
  entries: TagDictionaryEntry[],
  keyword: string | null | undefined,
  category: string | null | undefined,
): TagDictionaryEntry[] {
  const kw = String(keyword ?? '').trim().toLowerCase()
  const cat = String(category ?? '').trim().toLowerCase()
  return entries.filter((entry) => {
    if (cat && (entry.category || '').trim().toLowerCase() !== cat) {
      return false
    }
    if (!kw) return true
    const haystack = [entry.name, entry.category || '', entry.description || ''].join(' ').toLowerCase()
    return haystack.includes(kw)
  })
}
