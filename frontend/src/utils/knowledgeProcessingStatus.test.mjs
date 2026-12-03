import test from 'node:test'
import assert from 'node:assert/strict'

import {
  canOneClickReindex,
  isActiveProcessingStatus,
  isFailedIndexStatus,
  isFailedParseStatus,
  isHardTerminalParseStatus,
  isIndexingInFlight,
  isParseInFlight,
  isPendingIndexStatus,
  isPendingParseStatus,
  isScheduledPendingIndexStatus,
  parseStatusToTimelineStatus,
  resolveTimelineHeaderStatus,
  shouldShowProcessingError,
} from './knowledgeProcessingStatus.ts'

test('failed attempts expose their cause while awaiting an automatic retry', () => {
  assert.equal(shouldShowProcessingError(true, 'processing', 'failed'), true)
  assert.equal(shouldShowProcessingError(true, 'failed', 'done'), true)
  assert.equal(shouldShowProcessingError(true, 'failed_index', 'done'), true)
  assert.equal(shouldShowProcessingError(true, 'processing', 'running'), false)
  assert.equal(shouldShowProcessingError(false, 'failed', 'failed'), false)
})

test('latest attempt uses failed knowledge status even when root span is done', () => {
  assert.equal(resolveTimelineHeaderStatus({
    parseStatus: 'failed',
    traceStatus: 'done',
    isLatestAttempt: true,
  }), 'failed')
  assert.equal(resolveTimelineHeaderStatus({
    parseStatus: 'failed_index',
    traceStatus: 'done',
    isLatestAttempt: true,
  }), 'failed')
})

test('latest attempt keeps finalizing distinct from a completed root span', () => {
  assert.equal(resolveTimelineHeaderStatus({
    parseStatus: 'finalizing',
    traceStatus: 'done',
    isLatestAttempt: true,
  }), 'finalizing')
})

test('historical attempt keeps its own root status', () => {
  assert.equal(resolveTimelineHeaderStatus({
    parseStatus: 'failed',
    traceStatus: 'done',
    isLatestAttempt: false,
  }), 'done')
})

test('parse status maps completed, processing, pending_index, and failed_index into timeline vocabulary', () => {
  assert.equal(parseStatusToTimelineStatus('completed'), 'done')
  assert.equal(parseStatusToTimelineStatus('processing'), 'running')
  assert.equal(parseStatusToTimelineStatus('pending_index'), 'pending')
  assert.equal(parseStatusToTimelineStatus('failed_index'), 'failed')
})

test('canonical parse status predicates handle both Mivo scheduled and legacy statuses', () => {
  assert.equal(isPendingParseStatus('pending'), true)
  assert.equal(isPendingParseStatus('pending_index'), true)
  assert.equal(isPendingParseStatus('processing'), false)
  assert.equal(isPendingIndexStatus, isPendingParseStatus)

  assert.equal(isScheduledPendingIndexStatus('pending_index'), true)
  assert.equal(isScheduledPendingIndexStatus('pending'), false)

  assert.equal(isActiveProcessingStatus('pending'), true)
  assert.equal(isActiveProcessingStatus('processing'), true)
  assert.equal(isActiveProcessingStatus('pending_index'), false)

  assert.equal(isFailedParseStatus('failed'), true)
  assert.equal(isFailedParseStatus('failed_index'), true)
  assert.equal(isFailedParseStatus('completed'), false)
  assert.equal(isFailedIndexStatus, isFailedParseStatus)

  assert.equal(isParseInFlight('pending'), true)
  assert.equal(isParseInFlight('pending_index'), true)
  assert.equal(isParseInFlight('processing'), true)
  assert.equal(isParseInFlight('finalizing'), true)
  assert.equal(isParseInFlight('completed'), false)
  assert.equal(isParseInFlight('failed_index'), false)
  assert.equal(isIndexingInFlight, isParseInFlight)

  assert.equal(isHardTerminalParseStatus('completed'), true)
  assert.equal(isHardTerminalParseStatus('cancelled'), true)
  assert.equal(isHardTerminalParseStatus('failed'), true)
  assert.equal(isHardTerminalParseStatus('failed_index'), true)
  assert.equal(isHardTerminalParseStatus('pending_index'), false)
  assert.equal(isHardTerminalParseStatus('finalizing'), false)

  assert.equal(canOneClickReindex({ parse_status: 'failed_index' }, true), true)
  assert.equal(canOneClickReindex({ parse_status: 'failed' }, true), true)
  assert.equal(canOneClickReindex({ parse_status: 'failed_index' }, false), false)
  assert.equal(canOneClickReindex({ parse_status: 'pending_index' }, true), false)
})
