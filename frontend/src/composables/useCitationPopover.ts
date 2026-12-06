import { onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'
import { resolveCitationChunkId, type CitationKnowledgeRef } from '@/utils/citationMarkdown'
import {
  getCitationChunkCache,
  setCitationChunkCache,
  type CitationChunkCacheValue,
} from '@/utils/citationChunkCache'
import { useChatReferencesDrawer } from '@/composables/useChatReferencesDrawer'
import type { ReferenceHighlightTarget } from '@/utils/referenceSources'
import { citationAnchorText } from '@/utils/citationAnchor'

export type CitationFloatState = {
  visible: boolean
  type: 'kb' | 'web'
  top: number
  left: number
  title: string
  content: string
  url: string
  loading: boolean
  error: string
  chunkId?: string
  knowledgeId?: string
  knowledgeBaseId?: string
  documentTitle?: string
  clauseKey?: string
  clauseLabel?: string
  query?: string
  messageId?: string
  sessionId?: string
}

type CitationPopoverOptions = {
  mode: 'chat' | 'embed'
  getKnowledgeReferences?: () => CitationKnowledgeRef[] | null | undefined
  getQuery?: () => string | undefined
  getMessageId?: () => string | undefined
  getSessionId?: () => string | undefined
  getCacheScope: () => string
  fetchChunk: (chunkId: string) => Promise<{ data?: { content?: unknown; knowledge_id?: unknown; knowledge_base_id?: unknown } } | undefined>
  notFoundError?: () => string
  loadError: () => string
}

/** Shared interaction lifecycle; entry points retain their access and error policies. */
export function useCitationPopover(rootRef: Ref<HTMLElement | null>, options: CitationPopoverOptions) {
  const referencesDrawer = useChatReferencesDrawer()
  const isChat = options.mode === 'chat'
  const popupSelector = `.${options.mode}-citation-float`
  const float = ref<CitationFloatState>({
    visible: false,
    type: 'kb',
    top: 0,
    left: 0,
    title: '',
    content: '',
    url: '',
    loading: false,
    error: '',
  })

  let hoverTimer: number | null = null
  let closeTimer: number | null = null

  let requestVersion = 0
  // A single component can receive repeated hover/click events before a
  // request settles. Share that request within its current access scope.
  const inFlight = new Map<string, Promise<CitationChunkCacheValue>>()
  let boundRoot: HTMLElement | null = null
  let disposed = false

  const cancelHover = () => {
    if (hoverTimer !== null) window.clearTimeout(hoverTimer)
    hoverTimer = null
  }

  const reset = () => {
    requestVersion++
    inFlight.clear()
    cancelHover()
    cancelClose()
    float.value.visible = false
    float.value.loading = false
    float.value.content = ''
    float.value.error = ''
    float.value.chunkId = undefined
    float.value.knowledgeId = undefined
    float.value.knowledgeBaseId = undefined
    float.value.documentTitle = undefined
    float.value.clauseKey = undefined
    float.value.clauseLabel = undefined
    float.value.query = undefined
    float.value.messageId = undefined
    float.value.sessionId = undefined
  }

  const resolveChunkId = (el: HTMLElement) => {
    const raw = el.getAttribute('data-chunk-id') || ''
    return resolveCitationChunkId(raw, {
      doc: el.getAttribute('data-doc') || '',
      kbId: el.getAttribute('data-kb-id') || '',
    }, options.getKnowledgeReferences?.()) || raw
  }

  const positionFor = (el: HTMLElement, offsetY = 0) => {
    const rect = el.getBoundingClientRect()
    float.value.top = rect.bottom + window.scrollY + 6 + offsetY
    float.value.left = Math.min(rect.left + window.scrollX, window.innerWidth - 320)
  }

  const openWeb = (el: HTMLElement) => {
    requestVersion++
    const url = el.getAttribute('data-url') || ''
    float.value.type = 'web'
    float.value.url = url
    float.value.title = el.querySelector('.tip-title')?.textContent || ''
    float.value.content = ''
    float.value.loading = false
    float.value.error = ''
    float.value.chunkId = undefined
    float.value.knowledgeId = undefined
    float.value.knowledgeBaseId = undefined
    float.value.documentTitle = undefined
    float.value.clauseKey = undefined
    float.value.clauseLabel = undefined
    float.value.query = undefined
    float.value.messageId = undefined
    float.value.sessionId = undefined
    float.value.visible = true
    positionFor(el)
  }

  const findMatchingRef = (chunkId: string, clauseKey: string, knowledgeId: string) => {
    const refs = options.getKnowledgeReferences?.() || []
    if (!refs.length) return undefined
    if (chunkId) {
      const byChunk = refs.find((r) => r?.id === chunkId)
      if (byChunk) return byChunk
    }
    if (clauseKey) {
      const byClause = refs.find((r) => {
        const refClause = String(r?.clause_key || r?.metadata?.clause_key || '').trim()
        if (refClause !== clauseKey) return false
        if (knowledgeId && r?.knowledge_id && r.knowledge_id !== knowledgeId) return false
        return true
      })
      if (byClause) return byClause
    }
    if (knowledgeId) {
      return refs.find((r) => r?.knowledge_id === knowledgeId)
    }
    return undefined
  }

  const openKb = async (el: HTMLElement, retry = false) => {
    // Embedded hover historically loads the raw ID; drawer highlights resolve aliases.
    const chunkId = isChat ? resolveChunkId(el) : el.getAttribute('data-chunk-id') || ''
    const baseTitle = el.getAttribute('data-doc') || ''
    const attrKnowledgeId = (el.getAttribute('data-knowledge-id') || '').trim()
    const attrKnowledgeBaseId = (el.getAttribute('data-kb-id') || '').trim()
    const attrClauseKey = (el.getAttribute('data-clause-key') || '').trim()
    const clauseLabel = (el.getAttribute('data-clause-label') || '').trim()
    const matchedRef = isChat ? findMatchingRef(chunkId, attrClauseKey, attrKnowledgeId) : undefined
    const resolvedKnowledgeId = attrKnowledgeId || String(matchedRef?.knowledge_id || '').trim()
    const resolvedKnowledgeBaseId = attrKnowledgeBaseId || String(matchedRef?.knowledge_base_id || '').trim()
    const resolvedClauseKey = attrClauseKey || String(matchedRef?.clause_key || matchedRef?.metadata?.clause_key || '').trim()
    const resolvedClauseLabel = clauseLabel || String(matchedRef?.clause_label || matchedRef?.metadata?.clause_label || '').trim()
    const title = resolvedClauseLabel && baseTitle ? `${baseTitle} · ${resolvedClauseLabel}` : (baseTitle || resolvedClauseLabel)
    if (!chunkId) return
    const version = ++requestVersion
    float.value.type = 'kb'
    float.value.title = title
    float.value.url = ''
    float.value.chunkId = chunkId
    float.value.knowledgeId = resolvedKnowledgeId || undefined
    float.value.knowledgeBaseId = resolvedKnowledgeBaseId || undefined
    float.value.documentTitle = baseTitle || matchedRef?.knowledge_title || undefined
    float.value.clauseKey = resolvedClauseKey || undefined
    float.value.clauseLabel = resolvedClauseLabel || undefined
    float.value.query = isChat ? (options.getQuery?.() || undefined) : undefined
    float.value.messageId = isChat ? (options.getMessageId?.() || undefined) : undefined
    float.value.sessionId = isChat ? (options.getSessionId?.() || undefined) : undefined
    float.value.visible = true
    positionFor(el, 4)

    const scope = options.getCacheScope()
    const key = JSON.stringify([scope, chunkId])
    const cached = getCitationChunkCache(scope, chunkId)
    const retryDue = cached?.retryable && (retry || Date.now() >= (cached.retryAfter ?? Infinity))
    if (!inFlight.has(key) && cached && !retryDue) {
      float.value.content = cached.content
      float.value.error = cached.error || ''
      if (!float.value.knowledgeId && cached.knowledgeId) float.value.knowledgeId = cached.knowledgeId
      if (!float.value.knowledgeBaseId && cached.knowledgeBaseId) float.value.knowledgeBaseId = cached.knowledgeBaseId
      float.value.loading = false
      return
    }

    float.value.loading = true
    float.value.error = ''
    float.value.content = ''
    let request = inFlight.get(key)
    if (!request) {
      request = (async (): Promise<CitationChunkCacheValue> => {
        try {
          const res = await options.fetchChunk(chunkId)
          const content = String(res?.data?.content || '').trim()
          const knowledgeId = typeof res?.data?.knowledge_id === 'string' ? res.data.knowledge_id.trim() : ''
          const knowledgeBaseId = typeof res?.data?.knowledge_base_id === 'string' ? res.data.knowledge_base_id.trim() : ''
          return {
            content,
            ...(knowledgeId ? { knowledgeId } : {}),
            ...(knowledgeBaseId ? { knowledgeBaseId } : {}),
            ...(!content && options.notFoundError ? { error: options.notFoundError() } : {}),
          }
        } catch (error: unknown) {
          // A missing/deleted chunk stays cached; other failures may be
          // transient: explicit clicks retry immediately, hovers after a short cooldown.
          const httpError = error as { $httpStatus?: unknown; status?: unknown } | null
          const status = httpError?.$httpStatus ?? httpError?.status
          const retryable = status !== 404
          return { content: '', error: options.loadError(), retryable,
            ...(retryable ? { retryAfter: Date.now() + 5000 } : {}) }
        }
      })()
      inFlight.set(key, request)
    }
    const result = await request
    if (inFlight.get(key) === request) inFlight.delete(key)
    // Replaced hovers, roots and access scopes must not receive late responses.
    if (disposed || version !== requestVersion || scope !== options.getCacheScope()) return
    setCitationChunkCache(scope, chunkId, result)
    float.value.content = result.content
    float.value.error = result.error || ''
    if (!float.value.knowledgeId && result.knowledgeId) float.value.knowledgeId = result.knowledgeId
    if (!float.value.knowledgeBaseId && result.knowledgeBaseId) float.value.knowledgeBaseId = result.knowledgeBaseId
    float.value.loading = false
  }

  const scheduleClose = () => {
    cancelClose()
    closeTimer = window.setTimeout(() => {
      closeTimer = null
      if (isChat && document.querySelector(`.citation-kb:hover, .citation-web:hover, ${popupSelector}:hover`)) return
      float.value.visible = false
    }, 120)
  }

  const cancelClose = () => {
    if (closeTimer !== null) {
      window.clearTimeout(closeTimer)
      closeTimer = null
    }
  }

  const onMouseOver = (e: Event) => {
    const target = e.target as HTMLElement
    const kbEl = target.closest?.('.citation-kb') as HTMLElement | null
    const webEl = target.closest?.('.citation-web') as HTMLElement | null
    if (!kbEl && !webEl) return
    cancelClose()
    cancelHover()
    hoverTimer = window.setTimeout(() => {
      hoverTimer = null
      if (kbEl) void openKb(kbEl)
      else if (webEl) openWeb(webEl)
    }, kbEl ? 80 : 40)
  }

  const onMouseOut = (e: Event) => {
    const rt = (e as MouseEvent).relatedTarget as HTMLElement | null
    if (rt?.closest?.(`.citation-kb, .citation-web, ${popupSelector}`)) return
    cancelHover()
    scheduleClose()
  }

  const openDrawerForCitation = (payload: ReferenceHighlightTarget) => {
    const refs = options?.getKnowledgeReferences?.() || []
    const canResolveClauseDirectly = Boolean(payload.openSource && payload.clauseKey && payload.knowledgeId)
    if (!referencesDrawer || (!refs.length && !canResolveClauseDirectly)) return false
    // A delayed hover or an in-flight load must not resurrect a popup after
    // the user has opened the references drawer instead.
    reset()
    const query = options.getQuery?.()
    const messageId = options.getMessageId?.()
    const sessionId = options.getSessionId?.()
    referencesDrawer.open({
      references: refs,
      highlight: payload,
      ...(messageId ? { messageId } : {}),
      ...(sessionId ? { sessionId } : {}),
      ...(query ? { query } : {}),
    })
    return true
  }

  const onClick = (e: Event) => {
    const target = e.target as HTMLElement
    const webEl = target.closest?.('.citation-web') as HTMLElement | null
    if (webEl) {
      e.preventDefault()
      e.stopPropagation()
      const url = webEl.getAttribute('data-url') || ''
      if (openDrawerForCitation({ url })) return
      openWeb(webEl)
      return
    }

    const kbEl = target.closest?.('.citation-kb') as HTMLElement | null
    if (kbEl) {
      e.preventDefault()
      e.stopPropagation()
      const chunkId = resolveChunkId(kbEl)
      const knowledgeId = (kbEl.getAttribute('data-knowledge-id') || '').trim()
      const clauseKey = (kbEl.getAttribute('data-clause-key') || '').trim()
      const clauseLabel = (kbEl.getAttribute('data-clause-label') || '').trim()
      // Chat opens the cited document at the cited passage; the embed has no
      // access to original files and keeps the reference list.
      const source = isChat ? {
        anchorText: citationAnchorText(kbEl),
        openSource: true,
        documentTitle: kbEl.getAttribute('data-doc') || '',
        knowledgeBaseId: kbEl.getAttribute('data-kb-id') || '',
        ...(knowledgeId ? { knowledgeId } : {}),
        ...(clauseKey ? { clauseKey } : {}),
        ...(clauseLabel ? { clauseLabel } : {}),
      } : {}
      if (openDrawerForCitation({ chunkId, ...source })) return
      void openKb(kbEl, true)
      return
    }
    if (!isChat && target.closest?.('.citation-wiki')) {
      e.preventDefault()
      e.stopPropagation()
    }
  }

  const onViewportChange = () => {
    if (float.value.visible) scheduleClose()
  }

  const unbind = () => {
    boundRoot?.removeEventListener('mouseover', onMouseOver, true)
    boundRoot?.removeEventListener('mouseout', onMouseOut, true)
    boundRoot?.removeEventListener('click', onClick, true)
    window.removeEventListener('scroll', onViewportChange, true)
    window.removeEventListener('resize', onViewportChange, true)
    boundRoot = null
  }

  const rebind = () => {
    if (disposed || boundRoot === rootRef.value) return
    unbind()
    reset()
    boundRoot = rootRef.value
    if (!boundRoot) return
    boundRoot.addEventListener('mouseover', onMouseOver, true)
    boundRoot.addEventListener('mouseout', onMouseOut, true)
    boundRoot.addEventListener('click', onClick, true)
    if (isChat) {
      window.addEventListener('scroll', onViewportChange, true)
      window.addEventListener('resize', onViewportChange, true)
    }
  }

  watch(rootRef, rebind, { flush: 'post' })
  watch(options.getCacheScope, reset, { flush: 'sync' })
  onMounted(rebind)
  onBeforeUnmount(() => {
    disposed = true
    unbind()
    reset()
  })

  return { float, rebind, cancelClose, scheduleClose }
}
