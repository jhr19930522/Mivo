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
  const name = values.name.trim()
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
      color: values.color.trim(),
      category: values.category.trim(),
      description: values.description.trim(),
    },
  }
}

export function buildAutoTagLLMUpdatePayload(values: AutoTagLLMFormValues): AutoTagLLMValidationResult {
  const baseUrl = values.baseUrl.trim()
  const modelName = values.modelName.trim()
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
    const trimmedKey = values.apiKeyInput.trim()
    if (trimmedKey) {
      payload.api_key = trimmedKey
    }
  }
  return { valid: true, payload }
}

export function filterTagDictionaryEntries(
  entries: TagDictionaryEntry[],
  keyword: string,
  category: string,
): TagDictionaryEntry[] {
  const kw = keyword.trim().toLowerCase()
  const cat = category.trim().toLowerCase()
  return entries.filter((entry) => {
    if (cat && (entry.category || '').trim().toLowerCase() !== cat) {
      return false
    }
    if (!kw) return true
    const haystack = [entry.name, entry.category || '', entry.description || ''].join(' ').toLowerCase()
    return haystack.includes(kw)
  })
}
