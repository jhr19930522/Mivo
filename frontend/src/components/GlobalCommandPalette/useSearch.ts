import { ref, watch, onMounted, onBeforeUnmount, computed } from 'vue'
import { fastMetadataSearch, knowledgeSemanticSearch } from '@/api/knowledge-base'
import { searchMessages, type MessageSearchGroupItem } from '@/api/chat-history'
import { useOrganizationStore } from '@/stores/organization'
import { useChatResourcesStore } from '@/stores/chatResources'
import { useMenuStore } from '@/stores/menu'
import { isWorkbenchOnlyMode } from '@/config/mivoMode'
import type { SourceLocator } from '@/utils/sourceLocator'
import type { SearchHitAnchor } from '@/utils/searchHitLocate'

export interface CmdkKb {
  id: string
  name: string
  type?: string
}

export interface CmdkAgent {
  id: string
  name: string
  description?: string
  avatar?: string
  isBuiltin: boolean
  source: 'own' | 'shared'
  orgName?: string
}

export interface CmdkSessionItem {
  id: string
  title: string
}

export interface CmdkMetadataTag {
  id: string
  name: string
  color?: string
}

export interface CmdkMetadataHit {
  id: string
  kbId: string
  kbName: string
  spaceType?: string
  title: string
  fileName: string
  fileType: string
  folderPath: string
  parseStatus?: string
  tags: CmdkMetadataTag[]
  updatedAt?: string
}

export interface CmdkChunk {
  id: string
  chunk_index: number
  knowledge_id: string
  knowledge_base_id: string
  knowledge_title: string
  knowledge_filename?: string
  knowledge_source?: string
  chunk_type?: string
  kb_name: string
  content: string
  matched_content?: string
  match_type: 'vector' | 'keyword' | string
  score: number
  source_locators?: SourceLocator[]
  anchor?: SearchHitAnchor | null
}

export interface CmdkFileGroup {
  knowledgeId: string
  kbId: string
  title: string
  fileName?: string
  kbName: string
  chunks: CmdkChunk[]
}

export interface CmdkMsgGroup {
  sessionId: string
  sessionTitle: string
  items: MessageSearchGroupItem[]
}

export type CmdkSearchEngine = 'metadata' | 'knowledge' | 'messages'

/**
 * useCmdkSearch — 80ms-debounced, cancellable dual-engine search that issues
 * independent concurrent queries to:
 *   • GET  /api/v1/knowledge/fast-search (sub-20ms PostgreSQL pinyin/metadata)
 *   • POST /api/v1/knowledge-search      (hybrid semantic + BM25 + rerank body)
 *   • (non-workbench mode only) /api/v1/messages/search (chat history)
 *
 * Each engine updates its reactive result list and loading flag independently
 * as soon as its response settles so fast metadata hits render immediately
 * above streaming hybrid body hits without being blocked by slow reranking.
 *
 * Cancellation uses a monotonic request id (`requestSeq`) so stale responses
 * from any engine are dropped cleanly.
 */
export function useCmdkSearch(options: {
  /** When set, scopes knowledge search to these Spaces. Re-evaluated on each search. */
  lockedKbIds?: () => string[]
  /** Whether the palette may search; closing it invalidates pending work. */
  enabled?: () => boolean
  /** How many fast metadata hits to request; defaults to 12. */
  metadataLimit?: number
  /** How many knowledge chunks to keep after grouping; default no-cap. */
  chunkLimit?: number
  /** Debounce delay in ms. Defaults to 80ms (Mivo Phase 1 dual-engine Cmd+K). */
  debounceMs?: number
  /** 当前部署是否提供智能体路由；不提供时不发起预加载请求。 */
  agentsEnabled?: () => boolean
}) {
  const debounceMs = options.debounceMs ?? 80
  const metadataLimit = options.metadataLimit ?? 12
  const workbenchOnly = isWorkbenchOnlyMode()
  let disposed = false
  const isEnabled = () => options.enabled?.() !== false

  const query = ref('')
  const metadataLoading = ref(false)
  const bodyLoading = ref(false)
  const messagesLoading = ref(false)
  const loading = computed(() => metadataLoading.value || bodyLoading.value || messagesLoading.value)
  const hasSearched = ref(false)
  const searchFailures = ref<CmdkSearchEngine[]>([])

  // All Spaces/KBs the current Member can read (own + shared). Loaded lazily & cached.
  const knowledgeBases = ref<CmdkKb[]>([])
  const kbsLoaded = ref(false)
  let kbsLoadingPromise: Promise<boolean> | null = null

  const metadataHits = ref<CmdkMetadataHit[]>([])
  const totalMetadata = ref(0)
  const fileGroups = ref<CmdkFileGroup[]>([])
  const messageGroups = ref<CmdkMsgGroup[]>([])
  const totalChunks = ref(0)
  const totalMessages = ref(0)

  // Agents (disabled in Mivo workbench-only mode).
  const agents = ref<CmdkAgent[]>([])
  const agentsLoaded = ref(false)
  let agentsLoadingPromise: Promise<void> | null = null

  const orgStore = useOrganizationStore()
  const menuStore = useMenuStore()

  const ensureKbs = async (): Promise<boolean> => {
    if (disposed) return false
    if (kbsLoaded.value) return true
    if (kbsLoadingPromise) return kbsLoadingPromise
    kbsLoadingPromise = (async () => {
      try {
        const chatResources = useChatResourcesStore()
        await chatResources.ensureKnowledgeBases()
        if (disposed) return false
        const own: CmdkKb[] = chatResources.rawKnowledgeBases.map((kb: any) => ({
          id: String(kb.id),
          name: kb.name || '',
          type: kb.type,
        }))
        const ownIds = new Set(own.map(k => k.id))
        const sharedList: CmdkKb[] = (orgStore.sharedKnowledgeBases || [])
          .filter((s: any) => s?.knowledge_base != null)
          .map((s: any) => ({
            id: String(s.knowledge_base.id),
            name: s.knowledge_base.name || '',
            type: s.knowledge_base.type,
          }))
          .filter((k: CmdkKb) => !ownIds.has(k.id))
        knowledgeBases.value = [...own, ...sharedList]
        kbsLoaded.value = true
        return true
      } catch (e) {
        if (!disposed) console.error('[cmdk] failed to load knowledge bases', e)
        return false
      } finally {
        kbsLoadingPromise = null
      }
    })()
    return kbsLoadingPromise
  }

  // Derived: Space/KB name lookup
  const getKbName = (kbId: string): string => {
    if (!kbId) return ''
    const kb = knowledgeBases.value.find(k => k.id === kbId)
    return kb?.name || ''
  }

  // Space name hits (client-side, works even before remote search returns).
  const kbMatches = computed<CmdkKb[]>(() => {
    const q = query.value.trim().toLowerCase()
    if (!q) return []
    return knowledgeBases.value
      .filter(k => k.name.toLowerCase().includes(q))
      .slice(0, 4)
  })

  const ensureAgents = async (): Promise<void> => {
    if (disposed || workbenchOnly || options.agentsEnabled?.() === false) return
    if (agentsLoaded.value) return
    if (agentsLoadingPromise) return agentsLoadingPromise
    agentsLoadingPromise = (async () => {
      try {
        const chatResources = useChatResourcesStore()
        await chatResources.ensureAgents()
        if (disposed) return
        const own: CmdkAgent[] = chatResources.agents.map((a: any) => ({
          id: String(a.id),
          name: a.name || '',
          description: a.description,
          avatar: a.avatar,
          isBuiltin: !!a.is_builtin,
          source: 'own',
        }))
        const ownIds = new Set(own.map(a => a.id))
        const sharedList: CmdkAgent[] = (orgStore.sharedAgents || [])
          .filter((s: any) => s?.agent != null)
          .map((s: any) => ({
            id: String(s.agent.id),
            name: s.agent.name || '',
            description: s.agent.description,
            avatar: s.agent.avatar,
            isBuiltin: !!s.agent.is_builtin,
            source: 'shared' as const,
            orgName: s.org_name,
          }))
          .filter((a: CmdkAgent) => !ownIds.has(a.id))
        agents.value = [...own, ...sharedList]
        agentsLoaded.value = true
      } catch (e) {
        if (!disposed) console.error('[cmdk] failed to load agents', e)
      } finally {
        agentsLoadingPromise = null
      }
    })()
    return agentsLoadingPromise
  }

  const agentMatches = computed<CmdkAgent[]>(() => {
    if (workbenchOnly || options.agentsEnabled?.() === false) return []
    const q = query.value.trim().toLowerCase()
    if (!q) return []
    return agents.value
      .filter(a => {
        const name = (a.name || '').toLowerCase()
        const desc = (a.description || '').toLowerCase()
        return name.includes(q) || desc.includes(q)
      })
      .slice(0, 5)
  })

  const sessionList = computed<CmdkSessionItem[]>(() => {
    if (workbenchOnly) return []
    const chatMenu = (menuStore.menuArr as any[]).find((m: any) => m.path === 'creatChat')
    const children = (chatMenu?.children as any[]) || []
    return children.map((c: any) => ({
      id: String(c.id || ''),
      title: c.title || '',
    }))
  })

  const sessionMatches = computed<CmdkSessionItem[]>(() => {
    if (workbenchOnly) return []
    const q = query.value.trim().toLowerCase()
    if (!q) return []
    const coveredBySession = new Set(messageGroups.value.map(g => g.sessionId))
    return sessionList.value
      .filter(s => s.title && s.title.toLowerCase().includes(q))
      .filter(s => !coveredBySession.has(s.id))
      .slice(0, 5)
  })

  // Monotonic id to drop stale responses.
  let requestSeq = 0
  let debounceTimer: ReturnType<typeof setTimeout> | null = null

  const clearResults = () => {
    searchFailures.value = []
    metadataHits.value = []
    totalMetadata.value = 0
    fileGroups.value = []
    messageGroups.value = []
    totalChunks.value = 0
    totalMessages.value = 0
    hasSearched.value = false
  }

  // Invalidate synchronously: Vue's default batching can hide A -> B -> A changes.
  const invalidateSearch = () => {
    requestSeq++
    if (debounceTimer !== null) clearTimeout(debounceTimer)
    debounceTimer = null
    metadataLoading.value = false
    bodyLoading.value = false
    messagesLoading.value = false
    clearResults()
    return requestSeq
  }

  const isCurrent = (seq: number) => !disposed && isEnabled() && seq === requestSeq

  const recordFailure = (engine: CmdkSearchEngine) => {
    if (!searchFailures.value.includes(engine)) {
      searchFailures.value = [...searchFailures.value, engine]
    }
  }

  const runMetadataEngine = async (q: string, seq: number, scoped: boolean, locked: string[]) => {
    if (!isCurrent(seq)) return
    if (typeof fastMetadataSearch !== 'function') {
      metadataLoading.value = false
      return
    }
    try {
      const res: any = await fastMetadataSearch({
        q,
        knowledge_base_ids: scoped ? locked : undefined,
        limit: metadataLimit,
      })
      if (!isCurrent(seq)) return
      if (!res?.success || (res.data !== null && !Array.isArray(res.data))) {
        throw new Error('Invalid fast metadata search response')
      }
      const rows = (res.data || []) as any[]
      metadataHits.value = rows.map((item) => ({
        id: String(item.id || ''),
        kbId: String(item.knowledge_base_id || ''),
        kbName: item.knowledge_base_name || getKbName(String(item.knowledge_base_id || '')),
        spaceType: item.space_type || '',
        title: item.title || item.file_name || String(item.id || ''),
        fileName: item.file_name || item.title || '',
        fileType: item.file_type || '',
        folderPath: item.folder_path || '',
        parseStatus: item.parse_status || '',
        tags: Array.isArray(item.tags)
          ? item.tags.map((t: any) => ({
              id: String(t.id || ''),
              name: String(t.name || ''),
              color: t.color,
            }))
          : [],
        updatedAt: item.updated_at || '',
      }))
      totalMetadata.value = typeof res.total === 'number' ? res.total : metadataHits.value.length
    } catch (err) {
      if (!isCurrent(seq)) return
      metadataHits.value = []
      totalMetadata.value = 0
      recordFailure('metadata')
      console.error('[cmdk] fast metadata search failed', err)
    } finally {
      if (isCurrent(seq)) {
        metadataLoading.value = false
      }
    }
  }

  const runBodyEngine = async (q: string, seq: number, scoped: boolean, locked: string[]) => {
    if (!isCurrent(seq)) return
    try {
      let knowledgeAvailable = true
      let kbIds: string[]
      if (scoped) {
        kbIds = locked
      } else {
        knowledgeAvailable = await ensureKbs()
        if (!isCurrent(seq)) return
        kbIds = knowledgeBases.value.map(k => k.id)
      }
      if (!knowledgeAvailable) {
        throw new Error('Knowledge base discovery failed')
      }

      const chunks: any[] = kbIds.length > 0
        ? await knowledgeSemanticSearch({ query: q, knowledge_base_ids: kbIds }).then((res: any) => {
            // A nil Go slice is serialized as null, which is a valid empty result.
            if (!res?.success || (res.data !== null && !Array.isArray(res.data))) {
              throw new Error('Invalid knowledge search response')
            }
            return res.data || []
          })
        : []

      if (!isCurrent(seq)) return

      const fmap = new Map<string, CmdkFileGroup>()
      for (const item of chunks) {
        const kid = item.knowledge_id || 'unknown'
        if (!fmap.has(kid)) {
          fmap.set(kid, {
            knowledgeId: kid,
            kbId: item.knowledge_base_id || '',
            title: item.knowledge_title || item.knowledge_filename || kid,
            fileName: item.knowledge_filename || undefined,
            kbName: getKbName(item.knowledge_base_id),
            chunks: [],
          })
        }
        fmap.get(kid)!.chunks.push({
          id: item.id,
          chunk_index: item.chunk_index,
          knowledge_id: kid,
          knowledge_base_id: item.knowledge_base_id || '',
          knowledge_title: item.knowledge_title || '',
          knowledge_filename: item.knowledge_filename || undefined,
          knowledge_source: item.knowledge_source || undefined,
          chunk_type: item.chunk_type || undefined,
          kb_name: getKbName(item.knowledge_base_id),
          content: item.content || '',
          matched_content: item.matched_content,
          match_type: item.match_type || 'vector',
          score: item.score || 0,
          source_locators: Array.isArray(item.source_locators) ? item.source_locators : undefined,
          anchor: item.anchor || undefined,
        })
      }
      fileGroups.value = Array.from(fmap.values())
      totalChunks.value = chunks.length
    } catch (err) {
      if (!isCurrent(seq)) return
      fileGroups.value = []
      totalChunks.value = 0
      recordFailure('knowledge')
      console.error('[cmdk] knowledge search failed', err)
    } finally {
      if (isCurrent(seq)) {
        bodyLoading.value = false
      }
    }
  }

  const runMessagesEngine = async (q: string, seq: number, scoped: boolean) => {
    if (!isCurrent(seq)) return
    if (scoped || workbenchOnly) {
      messageGroups.value = []
      totalMessages.value = 0
      messagesLoading.value = false
      return
    }
    // Wait for initial KB discovery settlement before firing legacy message
    // search so closing/unmounting while preload is pending never dispatches
    // obsolete message requests; ignore discovery failure so message hits
    // still succeed independently.
    await ensureKbs()
    if (!isCurrent(seq)) return
    try {
      const msgRes: any = await searchMessages({ query: q, mode: 'hybrid', limit: 30 }).then((res: any) => {
        if (!res?.success || !res.data || (res.data.items !== null && !Array.isArray(res.data.items))) {
          throw new Error('Invalid message search response')
        }
        return { ...res.data, items: res.data.items || [] }
      })
      if (!isCurrent(seq)) return

      const mmap = new Map<string, CmdkMsgGroup>()
      const items: MessageSearchGroupItem[] = msgRes.items || []
      for (const m of items) {
        const sid = m.session_id || 'unknown'
        if (!mmap.has(sid)) {
          mmap.set(sid, {
            sessionId: sid,
            sessionTitle: m.session_title || '',
            items: [],
          })
        }
        mmap.get(sid)!.items.push(m)
      }
      messageGroups.value = Array.from(mmap.values())
      totalMessages.value = msgRes.total || items.length
    } catch (err) {
      if (!isCurrent(seq)) return
      messageGroups.value = []
      totalMessages.value = 0
      recordFailure('messages')
      console.error('[cmdk] message search failed', err)
    } finally {
      if (isCurrent(seq)) {
        messagesLoading.value = false
      }
    }
  }

  const runSearch = (q: string, seq: number) => {
    if (!isCurrent(seq)) return
    hasSearched.value = true
    searchFailures.value = []

    const locked = (options.lockedKbIds?.() || []).slice()
    const scoped = locked.length > 0

    // Fire all active engines independently in parallel without Promise.allSettled
    // blocking so sub-20ms metadata hits render immediately above streaming body hits.
    metadataLoading.value = typeof fastMetadataSearch === 'function'
    bodyLoading.value = true
    messagesLoading.value = !scoped && !workbenchOnly

    void runMetadataEngine(q, seq, scoped, locked)
    void runBodyEngine(q, seq, scoped, locked)
    if (!scoped && !workbenchOnly) {
      void runMessagesEngine(q, seq, scoped)
    }
  }

  // Compare complete scope snapshots independent of order.
  const lockedSignature = () =>
    (options.lockedKbIds?.() || []).slice().sort().join(',')

  const retrySearch = () => {
    const trimmed = query.value.trim()
    if (disposed || !isEnabled() || !trimmed || loading.value) return
    if (debounceTimer) clearTimeout(debounceTimer)
    debounceTimer = null
    runSearch(trimmed, ++requestSeq)
  }

  watch([query, lockedSignature, isEnabled], ([val]) => {
    const seq = invalidateSearch()
    const trimmed = (val as string).trim()
    if (!trimmed || !isCurrent(seq)) return
    debounceTimer = setTimeout(() => {
      debounceTimer = null
      runSearch(trimmed, seq)
    }, debounceMs)
  }, { flush: 'sync' })

  onBeforeUnmount(() => {
    disposed = true
    invalidateSearch()
  })

  onMounted(() => {
    // Preload Space list so Space name matches & body scope are ready immediately.
    ensureKbs()
    if (!workbenchOnly && options.agentsEnabled?.() !== false) {
      ensureAgents()
    }
  })

  return {
    query,
    loading,
    metadataLoading,
    bodyLoading,
    hasSearched,
    searchFailures,
    retrySearch,
    knowledgeBases,
    metadataHits,
    totalMetadata,
    fileGroups,
    messageGroups,
    kbMatches,
    agents,
    agentMatches,
    sessionMatches,
    totalChunks,
    totalMessages,
    clearResults,
    ensureKbs,
    ensureAgents,
  }
}
