import assert from 'node:assert/strict'
import test from 'node:test'

import {
  canOneClickReindex,
  isFailedIndexStatus,
  isIndexingInFlight,
  isPendingIndexStatus,
} from './documentIndexStatus.ts'
import { isKnowledgeParseInFlight } from './wikiStatusRefresh.ts'

test('pending_index and failed_index status predicates handle Mivo and legacy statuses', () => {
  assert.equal(isPendingIndexStatus('pending_index'), true)
  assert.equal(isPendingIndexStatus('pending'), true)
  assert.equal(isPendingIndexStatus('processing'), false)

  assert.equal(isFailedIndexStatus('failed_index'), true)
  assert.equal(isFailedIndexStatus('failed'), true)
  assert.equal(isFailedIndexStatus('completed'), false)

  assert.equal(isIndexingInFlight('pending_index'), true)
  assert.equal(isIndexingInFlight('pending'), true)
  assert.equal(isIndexingInFlight('processing'), true)
  assert.equal(isIndexingInFlight('finalizing'), true)
  assert.equal(isIndexingInFlight('failed_index'), false)
  assert.equal(isIndexingInFlight('completed'), false)

  assert.equal(isKnowledgeParseInFlight('pending_index'), true)
})

test('canOneClickReindex allows write Members to retry failed_index Documents and denies Viewers', () => {
  assert.equal(canOneClickReindex({ parse_status: 'failed_index' }, true), true)
  assert.equal(canOneClickReindex({ parse_status: 'failed' }, true), true)
  assert.equal(canOneClickReindex({ parse_status: 'failed_index' }, false), false)
  assert.equal(canOneClickReindex({ parse_status: 'pending_index' }, true), false)
  assert.equal(canOneClickReindex({ parse_status: 'completed' }, true), false)
})
