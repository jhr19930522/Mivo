/**
 * In-place docked reading drawer scroll preservation and Escape handling
 * for Mivo's three-column knowledge workbench.
 */

export interface ScrollableLike {
  scrollTop: number
}

export interface EscapeEventLike {
  key?: string
  keyCode?: number
  isComposing?: boolean
  defaultPrevented?: boolean
  target?: EventTarget | {
    tagName?: string
    isContentEditable?: boolean
    closest?: (selector: string) => unknown
  } | null
}

export interface DrawerEscapeContext {
  drawerOpen: boolean
  hasBlockingOverlay: boolean
}

export interface WorkbenchDrawerScrollState {
  captureBeforeOpen: (wasOpen: boolean, container: ScrollableLike | null | undefined) => void
  restoreAfterClose: (container: ScrollableLike | null | undefined) => number | null
  savedScrollTop: () => number | null
  clear: () => void
}

export function createWorkbenchDrawerScrollState(): WorkbenchDrawerScrollState {
  let savedTop: number | null = null

  return {
    captureBeforeOpen(wasOpen, container) {
      // Only snapshot on the closed -> open transition so layout shifts while
      // switching documents inside an already-open drawer do not clobber the
      // Member's original browse position.
      if (wasOpen) return
      if (container && typeof container.scrollTop === 'number' && Number.isFinite(container.scrollTop)) {
        savedTop = container.scrollTop
      }
    },
    restoreAfterClose(container) {
      const target = savedTop
      savedTop = null
      if (target === null) return null
      if (container && typeof container.scrollTop === 'number') {
        container.scrollTop = target
      }
      return target
    },
    savedScrollTop() {
      return savedTop
    },
    clear() {
      savedTop = null
    },
  }
}

function isEditableTarget(target: EscapeEventLike['target']): boolean {
  if (!target || typeof target !== 'object') return false
  const candidate = target as {
    tagName?: string
    isContentEditable?: boolean
    closest?: (selector: string) => unknown
  }
  if (candidate.isContentEditable) return true
  const tag = typeof candidate.tagName === 'string' ? candidate.tagName.toUpperCase() : ''
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true
  if (typeof candidate.closest === 'function') {
    return Boolean(candidate.closest('input, textarea, select, [contenteditable="true"]'))
  }
  return false
}

export function shouldCloseDrawerOnEscape(
  event: EscapeEventLike,
  ctx: DrawerEscapeContext,
): boolean {
  if (!ctx.drawerOpen || ctx.hasBlockingOverlay) return false
  if (event.defaultPrevented) return false
  if (event.isComposing || event.keyCode === 229) return false
  if (event.key !== 'Escape') return false
  if (isEditableTarget(event.target)) return false
  return true
}
