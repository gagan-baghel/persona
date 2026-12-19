import test from 'node:test';
import assert from 'node:assert/strict';
import {
  acceptanceRecheckDetailKey,
  acceptanceRecheckReasonKey,
  parseAcceptanceRecheck,
  verificationItem
} from '../entry/src/main/ets/core/AcceptVerifications.ts';

test('parseAcceptanceRecheck decodes reason, requested_at, and queued state safely', () => {
  const queued = parseAcceptanceRecheck({
    id: 'todo_1',
    supervision: {
      state: 'user_check',
      acceptance_recheck: {
        reason: 'links',
        requested_at: '2026-12-13T08:00:00Z',
        queued: true
      }
    }
  });
  assert.deepEqual(queued, {
    reason: 'links',
    requestedAt: '2026-12-13T08:00:00Z',
    queued: true
  });
  assert.equal(acceptanceRecheckReasonKey(queued.reason), 'brief_row_recheck_reason_links');
  assert.equal(acceptanceRecheckDetailKey(queued.queued), 'brief_row_recheck_queued');

  const retrying = parseAcceptanceRecheck({
    id: 'todo_2',
    supervision: {
      state: 'user_check',
      acceptance_recheck: {
        reason: 'unknown_future_reason',
        queued: false
      }
    }
  });
  assert.deepEqual(retrying, {
    reason: 'delivery',
    requestedAt: '',
    queued: false
  });
  assert.equal(acceptanceRecheckReasonKey(retrying.reason), 'brief_row_recheck_reason_delivery');
  assert.equal(acceptanceRecheckDetailKey(retrying.queued), 'brief_row_recheck_retrying');

  assert.equal(parseAcceptanceRecheck({ id: 'todo_3', supervision: { state: 'user_check' } }), undefined);
  assert.equal(parseAcceptanceRecheck({ id: 'todo_4', supervision: { state: 'user_check', acceptance_recheck: 'bad' } }), undefined);
});

test('verificationItem excludes user_check tasks waiting for acceptance_recheck', () => {
  const ready = {
    id: 'todo_ready',
    supervision: { state: 'user_check' },
    ask: { verdict: 'Verify', asked_at: '2026-12-13T08:00:00Z' }
  };
  assert.deepEqual(verificationItem(ready), { todo_id: 'todo_ready', asked_at: '2026-12-13T08:00:00Z' });

  const waiting = {
    ...ready,
    supervision: {
      state: 'user_check',
      acceptance_recheck: { reason: 'repository', requested_at: '2026-12-13T08:01:00Z', queued: true }
    }
  };
  assert.equal(verificationItem(waiting), undefined);
});
