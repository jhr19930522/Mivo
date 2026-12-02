import type { KnowledgeFolderNode, KnowledgeFolderTree } from '@/api/knowledge-base/index'
import { normalizeFolderPath } from './folderTree'

export interface OptimisticTag {
  id: string
  name: string
  color?: string
  source?: 'manual' | 'ai'
}

export interface OptimisticDocumentCard {
  id: string
  folder_path?: string
  tags?: OptimisticTag[]
  [key: string]: any
}

function cloneNode(node: KnowledgeFolderNode): KnowledgeFolderNode {
  return {
    ...node,
    children: (node.children || []).map(cloneNode),
  }
}

export function cloneFolderTree(tree: KnowledgeFolderTree | null): KnowledgeFolderTree | null {
  if (!tree) return null
  return {
    ...tree,
    folders: (tree.folders || []).map(cloneNode),
  }
}

export function cloneDocumentCards<T extends OptimisticDocumentCard>(cards: T[]): T[] {
  return cards.map((card) => ({
    ...card,
    tags: Array.isArray(card.tags) ? card.tags.map((tag) => ({ ...tag })) : card.tags,
  }))
}

export function applyOptimisticDocumentTags<T extends OptimisticDocumentCard>(
  cards: T[],
  documentIds: string[],
  nextTags: OptimisticTag[],
): T[] {
  const targetIds = new Set(documentIds)
  return cards.map((card) => {
    if (!targetIds.has(card.id)) return card
    return {
      ...card,
      tags: nextTags.map((tag) => ({ ...tag })),
    }
  })
}

function sortNodes(nodes: KnowledgeFolderNode[]): void {
  nodes.sort((a, b) => a.name.localeCompare(b.name))
  for (const node of nodes) {
    if (node.children?.length) sortNodes(node.children)
  }
}

function ensureFolderNode(rootFolders: KnowledgeFolderNode[], path: string): KnowledgeFolderNode | null {
  const normalized = normalizeFolderPath(path)
  if (!normalized) return null
  const segments = normalized.split('/')
  let level = rootFolders
  let currentPath = ''
  let current: KnowledgeFolderNode | null = null
  for (const segment of segments) {
    currentPath = currentPath ? `${currentPath}/${segment}` : segment
    let node = level.find((item) => item.path === currentPath)
    if (!node) {
      node = {
        path: currentPath,
        name: segment,
        document_count: 0,
        total_count: 0,
        children: [],
      }
      level.push(node)
      level.sort((a, b) => a.name.localeCompare(b.name))
    }
    if (!node.children) node.children = []
    current = node
    level = node.children
  }
  return current
}

function adjustFolderCount(tree: KnowledgeFolderTree, path: string, delta: number): void {
  const normalized = normalizeFolderPath(path)
  if (!normalized) {
    tree.root_document_count = Math.max(0, (tree.root_document_count ?? 0) + delta)
    return
  }
  const segments = normalized.split('/')
  let level = tree.folders
  let currentPath = ''
  for (let i = 0; i < segments.length; i += 1) {
    currentPath = currentPath ? `${currentPath}/${segments[i]}` : segments[i]
    const node = level.find((item) => item.path === currentPath)
    if (!node) return
    node.total_count = Math.max(0, (node.total_count ?? 0) + delta)
    if (i === segments.length - 1) {
      node.document_count = Math.max(0, (node.document_count ?? 0) + delta)
    }
    level = node.children || []
  }
}

function isWithinFolder(path: string, scope: string): boolean {
  if (!scope) return true
  return path === scope || path.startsWith(`${scope}/`)
}

export function applyOptimisticMoveToFolder<T extends OptimisticDocumentCard>(params: {
  cards: T[]
  total: number
  folderTree: KnowledgeFolderTree | null
  selectedFolderPath: string
  isFiltering: boolean
  ids: string[]
  targetFolderPath: string
}): {
  cards: T[]
  total: number
  folderTree: KnowledgeFolderTree | null
} {
  const idSet = new Set(params.ids)
  const target = normalizeFolderPath(params.targetFolderPath)
  const currentScope = normalizeFolderPath(params.selectedFolderPath)
  const nextTree = cloneFolderTree(params.folderTree)

  let removedCount = 0
  const nextCards: T[] = []

  for (const card of params.cards) {
    if (!idSet.has(card.id)) {
      nextCards.push(card)
      continue
    }

    const from = normalizeFolderPath(card.folder_path || '')
    if (nextTree && from !== target) {
      adjustFolderCount(nextTree, from, -1)
      if (target) {
        ensureFolderNode(nextTree.folders, target)
      }
      adjustFolderCount(nextTree, target, 1)
    }

    const staysVisible = params.isFiltering
      ? isWithinFolder(target, currentScope)
      : target === currentScope

    if (staysVisible) {
      nextCards.push({ ...card, folder_path: target })
    } else {
      removedCount += 1
    }
  }

  return {
    cards: nextCards,
    total: Math.max(0, params.total - removedCount),
    folderTree: nextTree,
  }
}

function rewritePathPrefix(path: string, from: string, to: string): string {
  if (path === from) return to
  if (path.startsWith(`${from}/`)) return `${to}${path.slice(from.length)}`
  return path
}

function rewriteNodeSubtree(node: KnowledgeFolderNode, from: string, to: string): KnowledgeFolderNode {
  const nextPath = rewritePathPrefix(node.path, from, to)
  const segments = nextPath.split('/').filter(Boolean)
  return {
    ...node,
    path: nextPath,
    name: segments[segments.length - 1] || node.name,
    children: (node.children || []).map((child) => rewriteNodeSubtree(child, from, to)),
  }
}

function renameNodes(nodes: KnowledgeFolderNode[], from: string, to: string): KnowledgeFolderNode[] {
  const result: KnowledgeFolderNode[] = []
  for (const node of nodes) {
    if (node.path === from) {
      result.push(rewriteNodeSubtree(node, from, to))
    } else {
      result.push({
        ...node,
        children: renameNodes(node.children || [], from, to),
      })
    }
  }
  sortNodes(result)
  return result
}

export function applyOptimisticFolderRename<T extends OptimisticDocumentCard>(params: {
  cards: T[]
  folderTree: KnowledgeFolderTree | null
  selectedFolderPath: string
  from: string
  to: string
}): {
  cards: T[]
  folderTree: KnowledgeFolderTree | null
  selectedFolderPath: string
} {
  const from = normalizeFolderPath(params.from)
  const to = normalizeFolderPath(params.to)
  const nextTree = cloneFolderTree(params.folderTree)
  if (nextTree && from && to && from !== to) {
    nextTree.folders = renameNodes(nextTree.folders, from, to)
  }

  const nextCards = params.cards.map((card) => {
    const current = normalizeFolderPath(card.folder_path || '')
    const rewritten = rewritePathPrefix(current, from, to)
    if (rewritten === current) return card
    return { ...card, folder_path: rewritten }
  })

  const nextSelectedPath = rewritePathPrefix(
    normalizeFolderPath(params.selectedFolderPath),
    from,
    to,
  )

  return {
    cards: nextCards,
    folderTree: nextTree,
    selectedFolderPath: nextSelectedPath,
  }
}

export function parentFolderPath(path: string): string {
  const normalized = normalizeFolderPath(path)
  if (!normalized) return ''
  const idx = normalized.lastIndexOf('/')
  return idx >= 0 ? normalized.slice(0, idx) : ''
}

function removeFolderNode(
  nodes: KnowledgeFolderNode[],
  target: string,
): { nodes: KnowledgeFolderNode[]; removedTotal: number } {
  const next: KnowledgeFolderNode[] = []
  let removedTotal = 0
  for (const node of nodes) {
    if (node.path === target) {
      removedTotal += node.total_count ?? 0
      continue
    }
    const childResult = removeFolderNode(node.children || [], target)
    if (childResult.removedTotal > 0) {
      removedTotal += childResult.removedTotal
      const nextTotal = Math.max(0, (node.total_count ?? 0) - childResult.removedTotal)
      const nextDirect = node.document_count ?? 0
      // Drop ancestors that only existed to hold the deleted subfolder.
      if (nextDirect === 0 && childResult.nodes.length === 0) {
        continue
      }
      next.push({
        ...node,
        total_count: nextTotal,
        children: childResult.nodes,
      })
    } else {
      next.push(node)
    }
  }
  return { nodes: next, removedTotal }
}

export function applyOptimisticFolderDelete<T extends OptimisticDocumentCard>(params: {
  cards: T[]
  total: number
  folderTree: KnowledgeFolderTree | null
  selectedFolderPath: string
  targetFolderPath: string
}): {
  cards: T[]
  total: number
  folderTree: KnowledgeFolderTree | null
  selectedFolderPath: string
} {
  const target = normalizeFolderPath(params.targetFolderPath)
  if (!target) {
    return {
      cards: params.cards,
      total: params.total,
      folderTree: params.folderTree,
      selectedFolderPath: params.selectedFolderPath,
    }
  }

  const nextTree = cloneFolderTree(params.folderTree)
  if (nextTree) {
    const removed = removeFolderNode(nextTree.folders || [], target)
    nextTree.folders = removed.nodes
    nextTree.total_document_count = Math.max(0, (nextTree.total_document_count ?? 0) - removed.removedTotal)
  }

  let removedCards = 0
  const nextCards: T[] = []
  for (const card of params.cards) {
    const cardPath = normalizeFolderPath(card.folder_path || '')
    if (isWithinFolder(cardPath, target)) {
      removedCards += 1
      continue
    }
    nextCards.push(card)
  }

  const currentSelected = normalizeFolderPath(params.selectedFolderPath)
  const nextSelectedPath = isWithinFolder(currentSelected, target)
    ? parentFolderPath(target)
    : currentSelected

  return {
    cards: nextCards,
    total: Math.max(0, params.total - removedCards),
    folderTree: nextTree,
    selectedFolderPath: nextSelectedPath,
  }
}

export async function waitForFolderDeletion(
  targetFolderPath: string,
  fetchTree: () => Promise<KnowledgeFolderTree | null>,
  options: {
    isActive?: () => boolean
    attempts?: number
    delay?: () => Promise<void>
  } = {},
): Promise<'completed' | 'pending' | 'cancelled'> {
  const target = normalizeFolderPath(targetFolderPath)
  if (!target) return 'completed'
  const isActive = options.isActive ?? (() => true)
  const delay = options.delay ?? (() => new Promise<void>((resolve) => setTimeout(resolve, 1000)))
  const attempts = options.attempts ?? 30
  const hasPath = (nodes: KnowledgeFolderNode[] | undefined): boolean =>
    (nodes || []).some((node) => node.path === target || hasPath(node.children))

  for (let i = 0; i < attempts; i += 1) {
    if (!isActive()) return 'cancelled'
    const tree = await fetchTree()
    if (!isActive()) return 'cancelled'
    if (!tree || !hasPath(tree.folders)) return 'completed'
    if (i + 1 < attempts) await delay()
  }
  return isActive() ? 'pending' : 'cancelled'
}
