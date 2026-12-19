import test from 'node:test';
import assert from 'node:assert/strict';
import {
  decodeDirectStartReceipt,
  decodePlanDispatchBinding,
  directStartFeedIds,
  dispatchBindingLabel,
  receiptDispatchLink,
} from '../entry/src/main/ets/core/AssistantDispatch.ts';

const at = '2026-12-09T11:00:00Z';
const direct = {
  id: 'feed-direct',
  kind: 'task',
  conversation: 'chat-fixture',
  ref: 'todo-fixture',
  at,
  body: {
    preset: 'review',
    preset_display_name: 'Review',
    agent: 'codex',
    runtime: 'codex',
    launcher: 'codex-fixture',
  },
};

test('the hub receipt identifies the resolved role and Agent before the to-do or session arrives', () => {
  const receipt = decodeDirectStartReceipt(direct);
  assert.equal(receipt.todoId, 'todo-fixture');
  assert.equal(receiptDispatchLink({}, direct.at), undefined);
  assert.equal(dispatchBindingLabel(receipt.binding, true), '@Review · Codex');
  assert.equal(dispatchBindingLabel(receipt.binding, false), 'Codex');
  assert.equal(dispatchBindingLabel(decodeDirectStartReceipt({ ...direct, body: { runtime: 'codex' } }).binding, true), 'Codex');
});

test('only modern standalone task rows are admitted, without legacy or continuation duplicates', () => {
  const old = { ...direct, id: 'feed-old', body: undefined };
  const handover = { ...direct, id: 'feed-handover', body: { ...direct.body, reason: 'handover' } };
  const resumed = { ...direct, id: 'feed-resumed', body: { ...direct.body, wake: 'resumed' } };
  const parallelSource = { ...direct, id: 'feed-duplicate' };
  const plan = { kind: 'plan', id: 'feed-plan', ref: 'plan-fixture' };
  const entries = [old, handover, resumed, direct, parallelSource, plan];
  for (const item of [old, handover, resumed, { ...direct, reason: 'handover' },
    { ...direct, ref: '' }, { ...direct, kind: 'receipt' }, { ...direct, body: [] },
    { ...direct, body: { agent: false, launcher: 7, preset_display_name: 'Display only' } }]) {
    assert.equal(decodeDirectStartReceipt(item), undefined);
  }
  assert.deepEqual([...directStartFeedIds(entries, () => undefined)], ['feed-direct']);
  assert.deepEqual([...directStartFeedIds(entries, () => ({ state: 'started', tasks: [{ todo_id: direct.ref }] }))], []);
  assert.deepEqual([...directStartFeedIds(entries, () => ({ state: 'started', tasks: [{ todo_id: direct.ref, continues: 'earlier' }] }))], ['feed-direct']);
  assert.deepEqual([...directStartFeedIds(entries, () => ({ state: 'open', tasks: [{ todo_id: direct.ref }] }))], ['feed-direct']);
});

test('a plan takes its resolved preset and keeps a bypassed requested role out of the receipt', () => {
  const task = {
    tier: 'other',
    resolved: { preset: 'review', preset_display_name: 'Review', agent: 'codex', runtime: 'claude', legacy_launcher: 'fixture' },
    dispatch: { tier: 'older', launcher: 'older-launcher' },
  };
  const resolved = decodePlanDispatchBinding(task);
  assert.deepEqual(resolved, { preset: 'review', presetDisplayName: 'Review', agent: 'codex', launcher: 'fixture' });
  assert.equal(dispatchBindingLabel(resolved, true), '@Review · Codex');
  assert.equal(dispatchBindingLabel(decodePlanDispatchBinding({
    ...task,
    resolved: { requested_preset: 'review', runtime: 'claude', legacy_launcher: 'fixture' },
  }), true), 'Claude Code');
  assert.equal(dispatchBindingLabel(decodePlanDispatchBinding({ dispatch: { tier: 'review', launcher: 'codex' } }), true), '@review · Codex');
});

test('the first Agent linked for this dispatch wins and a later continuation cannot overwrite it', () => {
  const agents = [
    { machine_id: 'computer', session_id: 'before', linked_at: '2026-12-09T10:59:59Z', agent: 'gemini' },
    { machine_id: 'computer', session_id: 'failed-attempt', linked_at: '2026-12-09T11:00:01Z', start_error: 'Offline' },
    { machine_id: 'computer', session_id: 'original', linked_at: '2026-12-09T11:00:04Z', agent: 'claude' },
    { machine_id: 'computer', session_id: 'continued', linked_at: '2026-12-09T11:15:00Z', agent: 'pi' },
  ];
  const binding = decodeDirectStartReceipt(direct).binding;
  assert.equal(receiptDispatchLink({ agents: agents.slice(0, 2) }, at), undefined);
  const linked = receiptDispatchLink({ agents: agents.reverse() }, at);
  assert.deepEqual(linked, { machineId: 'computer', sessionId: 'original', agent: 'claude' });
  assert.equal(dispatchBindingLabel(binding, true, linked), '@Review · Claude Code');
  assert.equal(dispatchBindingLabel(binding, true, linked, { source_kind: 'codex_history' }), '@Review · Codex');
  assert.equal(dispatchBindingLabel(binding, true, linked, { agent: 'agy' }), '@Review · Antigravity CLI');
  assert.equal(dispatchBindingLabel(binding, true, linked, { agent: 'custom-runner', agent_label: 'Fixture Agent' }),
    '@Review · Fixture Agent');
});

test('a dispatch label prefers the recorded name, then the Assistant catalog, then the handle', () => {
  const binding = { preset: 'review', presetDisplayName: '', agent: 'codex', launcher: 'codex-fixture' };
  const catalog = { revision: 1, roles: [
    { id: 'review', displayName: 'Reviewer', kind: 'worker', builtIn: false, inherited: false, prompt: '',
      launcher: 'codex', resolvedProviderId: '', resolvedProvider: '', resolvedModel: '', resolvedEffort: '' }
  ] };
  assert.equal(dispatchBindingLabel({ ...binding, presetDisplayName: 'Recorded' }, true, undefined, undefined, catalog),
    '@Recorded · Codex');
  assert.equal(dispatchBindingLabel(binding, true, undefined, undefined, catalog), '@Reviewer · Codex');
  assert.equal(dispatchBindingLabel({ ...binding, preset: 'unknown' }, true, undefined, undefined, catalog),
    '@unknown · Codex');
  assert.equal(dispatchBindingLabel({ ...binding, preset: '' }, true, undefined, undefined, catalog), 'Codex');
});
