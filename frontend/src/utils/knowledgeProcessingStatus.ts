export type TimelineStatusInput = {
  parseStatus?: string
  traceStatus?: string
  isLatestAttempt: boolean
}

/**
 * Canonical frontend parse_status predicates.
 *
 * Mivo introduces scheduled indexing states (`pending_index`, `failed_index`)
 * alongside legacy WeKnora states (`pending`, `failed`). All frontend UI and
 * polling logic must go through these helpers rather than comparing raw
 * `parse_status` strings directly.
 */
export function isPendingParseStatus(status?: string): boolean {
  return status === 'pending_index' || status === 'pending'
}

export const isPendingIndexStatus = isPendingParseStatus

/** True only for documents queued for scheduled/deferred indexing (`pending_index`). */
export function isScheduledPendingIndexStatus(status?: string): boolean {
  return status === 'pending_index'
}

/** True for documents actively queued or running primary parse (`pending` or `processing`). */
export function isActiveProcessingStatus(status?: string): boolean {
  return status === 'pending' || status === 'processing'
}

export function isFailedParseStatus(status?: string): boolean {
  return status === 'failed_index' || status === 'failed'
}

export const isFailedIndexStatus = isFailedParseStatus

export function isParseInFlight(status?: string): boolean {
  return (
    status === 'pending_index' ||
    status === 'pending' ||
    status === 'processing' ||
    status === 'finalizing'
  )
}

export const isIndexingInFlight = isParseInFlight

/**
 * Hard-terminal parse statuses definitively end an attempt (even if a child
 * trace span was left in `running` due to a worker crash or cancel race).
 */
export function isHardTerminalParseStatus(status?: string): boolean {
  return status === 'cancelled' || status === 'completed' || isFailedParseStatus(status)
}

export function canOneClickReindex(
  item: { parse_status?: string } | null | undefined,
  canMutate: boolean,
): boolean {
  return Boolean(canMutate && item && isFailedParseStatus(item.parse_status))
}

/** A failed attempt remains actionable while the queue waits to retry it. */
export function shouldShowProcessingError(hasError: boolean, parseStatus?: string, traceStatus?: string): boolean {
  return hasError && (isFailedParseStatus(parseStatus) || traceStatus === 'failed')
}

/**
 * Convert the knowledge-level parse status to the span status vocabulary used
 * by the processing timeline.
 */
export function parseStatusToTimelineStatus(status?: string): string {
  switch (status) {
    case 'completed':
      return 'done'
    case 'processing':
      return 'running'
    case 'pending_index':
      return 'pending'
    case 'failed_index':
      return 'failed'
    default:
      return status || ''
  }
}

/**
 * The knowledge row is authoritative for the latest attempt. The root span
 * only describes the main parse pipeline and may already be `done` while
 * asynchronous enrichment is still running or has subsequently failed.
 * Historical attempts have no matching knowledge-row snapshot, so they keep
 * their own persisted root-span status.
 */
export function resolveTimelineHeaderStatus(input: TimelineStatusInput): string {
  if (input.isLatestAttempt) {
    return parseStatusToTimelineStatus(input.parseStatus) || input.traceStatus || ''
  }
  return input.traceStatus || parseStatusToTimelineStatus(input.parseStatus)
}
