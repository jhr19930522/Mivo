import { inject, provide, ref, type InjectionKey, type Ref } from 'vue'
import {
  resolveReferenceSource,
  type KnowledgeReferenceLike,
  type ReferenceHighlightTarget,
  type ReferenceSourceTarget,
} from '../utils/referenceSources'

export type ChatReferencesDrawerOpenOptions = {
  references: KnowledgeReferenceLike[]
  highlight?: ReferenceHighlightTarget | null
  messageId?: string
  sessionId?: string
  query?: string
  sourceKey?: string
}

/** Default width of the references panel, which the chat column makes room for. */
export const REFERENCES_PANEL_WIDTH = 420

export type ChatReferencesDrawerContext = {
  visible: Ref<boolean>
  /** When true (Review Mode desktop split), the panel stays docked side-by-side. */
  persistentSplit: Ref<boolean>
  references: Ref<KnowledgeReferenceLike[]>
  highlight: Ref<ReferenceHighlightTarget | null>
  messageId: Ref<string>
  sessionId: Ref<string>
  query: Ref<string>
  sourceKey: Ref<string>
  /** The cited chunk shown inside its original document, or null for the list. */
  source: Ref<ReferenceSourceTarget | null>
  /** Current panel width in px; the source view is wider than the list. */
  panelWidth: Ref<number>
  open: (options: ChatReferencesDrawerOpenOptions) => void
  toggle: (options: ChatReferencesDrawerOpenOptions) => boolean
  close: () => void
  setPersistentSplit: (enabled: boolean) => void
  setHighlight: (highlight: ReferenceHighlightTarget | null) => void
  openSource: (target: ReferenceSourceTarget) => void
  closeSource: () => void
}

const CHAT_REFERENCES_DRAWER_KEY: InjectionKey<ChatReferencesDrawerContext> = Symbol(
  'chatReferencesDrawer',
)

export function provideChatReferencesDrawer(): ChatReferencesDrawerContext {
  const visible = ref(false)
  const persistentSplit = ref(false)
  const references = ref<KnowledgeReferenceLike[]>([])
  const highlight = ref<ReferenceHighlightTarget | null>(null)
  const messageId = ref('')
  const sessionId = ref('')
  const query = ref('')
  const sourceKey = ref('')
  const source = ref<ReferenceSourceTarget | null>(null)
  const panelWidth = ref(REFERENCES_PANEL_WIDTH)

  const getFallbackSourceKey = (options: ChatReferencesDrawerOpenOptions) => {
    if (options.sourceKey) return options.sourceKey
    if (options.messageId) return `message:${options.messageId}`
    return options.references
      .map((item) => item.id || item.knowledge_id || item.knowledge_title || item.metadata?.url || '')
      .filter(Boolean)
      .join('|')
  }

  // Citation clicks ask for the original document; other openings show the list.
  const sourceFor = (next: ReferenceHighlightTarget | null | undefined) =>
    next?.openSource ? resolveReferenceSource(references.value, next) : null

  const open = (options: ChatReferencesDrawerOpenOptions) => {
    references.value = Array.isArray(options.references) ? options.references : []
    highlight.value = options.highlight ?? null
    messageId.value = options.messageId || ''
    sessionId.value = options.sessionId || ''
    query.value = options.query || ''
    sourceKey.value = getFallbackSourceKey(options)
    source.value = sourceFor(options.highlight)
    visible.value = true
  }

  const toggle = (options: ChatReferencesDrawerOpenOptions) => {
    const nextSourceKey = getFallbackSourceKey(options)
    if (visible.value && !persistentSplit.value && sourceKey.value && sourceKey.value === nextSourceKey) {
      close()
      return false
    }
    open(options)
    return true
  }

  const close = () => {
    highlight.value = null
    sourceKey.value = ''
    source.value = null
    query.value = ''
    if (persistentSplit.value) {
      references.value = []
      visible.value = true
      return
    }
    visible.value = false
  }

  const setPersistentSplit = (enabled: boolean) => {
    persistentSplit.value = enabled
    if (enabled) {
      visible.value = true
    } else if (!source.value && !references.value.length) {
      visible.value = false
    }
  }

  const setHighlight = (next: ReferenceHighlightTarget | null) => {
    highlight.value = next
    if (next?.openSource) source.value = sourceFor(next)
    if (next && (references.value.length || source.value)) {
      visible.value = true
    }
  }

  const openSource = (target: ReferenceSourceTarget) => {
    source.value = target
    visible.value = true
  }

  const closeSource = () => {
    source.value = null
  }

  const ctx: ChatReferencesDrawerContext = {
    visible,
    persistentSplit,
    references,
    highlight,
    messageId,
    sessionId,
    query,
    sourceKey,
    source,
    panelWidth,
    open,
    toggle,
    close,
    setPersistentSplit,
    setHighlight,
    openSource,
    closeSource,
  }

  provide(CHAT_REFERENCES_DRAWER_KEY, ctx)
  return ctx
}

export function useChatReferencesDrawer(): ChatReferencesDrawerContext | null {
  return inject(CHAT_REFERENCES_DRAWER_KEY, null)
}
