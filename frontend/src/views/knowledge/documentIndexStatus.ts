export function isPendingIndexStatus(status?: string): boolean {
  return status === 'pending_index' || status === 'pending'
}

export function isFailedIndexStatus(status?: string): boolean {
  return status === 'failed_index' || status === 'failed'
}

export function isIndexingInFlight(status?: string): boolean {
  return (
    status === 'pending_index' ||
    status === 'pending' ||
    status === 'processing' ||
    status === 'finalizing'
  )
}

export function canOneClickReindex(
  item: { parse_status?: string } | null | undefined,
  canMutate: boolean,
): boolean {
  return Boolean(canMutate && item && isFailedIndexStatus(item.parse_status))
}
