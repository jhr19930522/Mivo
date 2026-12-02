export interface AutoTagConfig {
  enabled: boolean
  modelId: string
  maxTags: number
  skipIfTagged: boolean
}

export interface TagWithProvenance {
  id: string
  name?: string
  color?: string
  source?: 'manual' | 'ai'
}

export function createDefaultAutoTagConfig(): AutoTagConfig {
  return {
    enabled: false,
    modelId: '',
    maxTags: 3,
    skipIfTagged: false,
  }
}

export function shouldPromptAutoTagCompliance(previousEnabled: boolean, nextEnabled: boolean): boolean {
  return !previousEnabled && nextEnabled
}

export function didEnableAutoTagBackfill(initialEnabled: boolean, submittedEnabled: boolean): boolean {
  return !initialEnabled && submittedEnabled
}

export function documentTagsChanged(
  prevTags: TagWithProvenance[] | undefined,
  nextTags: TagWithProvenance[] | undefined,
): boolean {
  const prev = Array.isArray(prevTags) ? prevTags : []
  const next = Array.isArray(nextTags) ? nextTags : []
  if (prev.length !== next.length) return true
  const serialize = (tags: TagWithProvenance[]) =>
    tags
      .map((tag) => `${tag.id}:${tag.name || ''}:${tag.color || ''}:${tag.source || ''}`)
      .sort()
      .join('|')
  return serialize(prev) !== serialize(next)
}
