import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { projectTranscriptRows } from '../entry/src/main/ets/core/Domain.ts';
import {
  collaborationCall, collaborationHandle, standaloneCollaborationStep
} from '../entry/src/main/ets/core/CollaborationTranscript.ts';
import { parseEngineSwitchText } from '../entry/src/main/ets/core/EngineSwitch.ts';
import {
  decodeHandoffRangePage, decodeTodoHandoff, findTodoHandoff, handoffActionBody, handoffRangePath, todoHandoffPath
} from '../entry/src/main/ets/core/TodoHandoff.ts';

const item = (seq, kind, role, fields = {}) => ({ id: 'item-' + seq, seq, kind, role, ...fields });
const tool = (seq, name, fields = {}) =>
  item(seq, 'tool_use', 'assistant', { tool_name: name, tool_use_id: 'call-' + seq, ...fields });
const receipt = (seq, call, fields = {}) => item(seq, 'tool_result', 'user', { tool_use_id: 'call-' + call, ...fields });
const project = (items, enabled, memory) => projectTranscriptRows(items, false, [], '', undefined, undefined, memory, enabled);

test('only opted-in Persona role dispatches become independent timeline rows', () => {
  const items = [
    item(1, 'text', 'user', { text: 'Review the plan' }),
    tool(2, 'Read'),
    receipt(3, 2, { text: 'Plan' }),
    tool(4, 'mcp__persona__task_spawn', { tool_input: { tier: '@review', title: 'Review the plan' } }),
    receipt(5, 4, { text: JSON.stringify({
      session_id: 'child', machine_id: 'computer', todo_id: 'todo-test',
      launch: { preset: 'review', actual_model: 'model-1', speed: 'fast' },
    }) }),
    tool(6, 'Read'),
    receipt(7, 6, { text: 'Details' }),
    item(8, 'text', 'assistant', { text: 'I found two changes.' }),
    item(9, 'text', 'user', { text: 'Thanks' }),
  ];
  const memory = { exchanges: new Map() };
  const before = project(items, false, memory);
  assert.equal(before.some(row => row.kind === 'collaboration'), false);
  assert.ok(before.flatMap(row => row.work?.inspectionSteps ?? []).some(step => step.id === 'item-4'));
  const enabled = project(items, true, memory);
  const role = enabled.find(row => row.kind === 'collaboration');
  assert.deepEqual(enabled.map(row => row.kind), ['input', 'work', 'collaboration', 'reply', 'input']);
  assert.deepEqual(enabled.filter(row => row.kind === 'work').flatMap(row => row.work.inspectionSteps.map(step => step.id)), ['item-2', 'item-6']);
  assert.ok(!enabled.find(row => row.kind === 'reply').processIds.includes(role.id));
  assert.deepEqual(collaborationCall(role.step, role.handle), {
    handle: 'review', presetDisplayName: '', engine: '', description: 'Review the plan', status: 'done',
    model: 'model-1', speed: 'fast', machine: 'computer', session: 'child', todo: 'todo-test',
    resultText: '', reports: [],
  });
  assert.equal(project(items, false, memory).some(row => row.kind === 'collaboration'), false);

  const source = readFileSync(new URL('../entry/src/main/ets/components/Conversation.ets', import.meta.url), 'utf8');
  assert.match(source, /@Builder message\(entry: RepeatItem<ConversationLine>\)[\s\S]*?if \(entry\.item\.message!\.collaboration\)[\s\S]*?CollaborationRoleRow\(/);
});

test('plans, Agent starts and failed spawns stay in the work summary while a launched child stays standalone', () => {
  const items = [
    item(1, 'text', 'user', { text: 'Ship the review' }),
    tool(2, 'task_plan', { tool_input: { tasks: [{ tier: 'review', title: 'Single plan task' }] } }),
    receipt(3, 2, { text: JSON.stringify({ plan: { tasks: [{ todo_id: 'todo-plan' }] } }) }),
    tool(4, 'agent_start', { tool_input: { tier: 'review' } }),
    receipt(5, 4, { text: 'started' }),
    tool(6, 'task_spawn', { tool_input: { tier: 'review', title: 'Failed child' } }),
    receipt(7, 6, { is_error: true, text: 'No capacity' }),
    tool(8, 'task_spawn', { tool_input: { tier: 'review', title: 'Launched child' } }),
    receipt(9, 8, { text: JSON.stringify({ session_id: 'child', machine_id: 'computer', todo_id: 'todo-spawn' }) }),
    item(10, 'text', 'assistant', { text: 'Done.' }),
  ];
  const memory = { exchanges: new Map() };
  const rows = project(items, true, memory);
  assert.deepEqual(rows.map(row => row.kind), ['input', 'work', 'collaboration', 'reply']);
  assert.deepEqual(rows.filter(row => row.kind === 'work')
    .flatMap(row => row.work.inspectionSteps.map(step => step.id)), ['item-2', 'item-4', 'item-6']);
  assert.equal(rows.find(row => row.kind === 'collaboration').step.id, 'item-8');
  assert.ok(!rows.some(row => row.kind === 'collaboration' && row.step.id === 'item-6'));
  assert.equal(standaloneCollaborationStep(items[1], { is_error: false }), false);
  assert.equal(standaloneCollaborationStep(items[3], null), false);
  assert.equal(standaloneCollaborationStep(items[5], { is_error: true }), false);
  assert.equal(standaloneCollaborationStep(items[7], { is_error: false }), true);
  // A spawn still running has no result yet, so it remains inspectable inside the work summary.
  const running = project([items[0], items[7]], true, { exchanges: new Map() });
  assert.deepEqual(running.map(row => row.kind), ['input', 'work']);
});

test('recognizes the dispatch shapes and leaves other namespaces and ordinary work alone', () => {
  assert.equal(collaborationHandle(tool(1, 'task_spawn')), '');
  assert.equal(collaborationHandle(tool(1, 'mcp_persona_9be8234a_agent_start', { tool_input: { tier: '@review' } })), 'review');
  assert.equal(collaborationHandle(tool(1, 'mcp__plugin_persona__task_plan', { tool_input: { tasks: [{ tier: 'supervise' }] } })), 'supervise');
  assert.equal(collaborationHandle(tool(1, 'mcp__other__task_spawn', { tool_input: { tier: 'review' } })), undefined);
  assert.equal(collaborationHandle(tool(1, 'agent_start', { tool_input: { tier: '@invalid role' } })), undefined);
  assert.equal(collaborationHandle(tool(1, 'task_plan', { tool_input: { tasks: [{ tier: 'review' }, { tier: 'test' }] } })), undefined);
});

test('compact engine switches preserve same-engine continuations only when enabled', () => {
  const block = '<persona-context kind="engine-switch" from="engine-a" to="engine-a" handoff_id="handoff-test" todo_id="todo-test" from_tier="draft" to_tier="review">Saved progress</persona-context>';
  assert.equal(parseEngineSwitchText(block).engineSwitch, undefined);
  const current = parseEngineSwitchText(block + '\nContinue', true);
  assert.deepEqual(current.engineSwitch, {
    from: 'engine-a', to: 'engine-a', model: '', resumed: false, text: 'Saved progress',
    handoffId: 'handoff-test', todoId: 'todo-test', fromTier: 'draft', toTier: 'review',
  });
  assert.equal(current.remainingText, 'Continue');
});

test('handoff details decode additive fields and preserve missing legacy metadata', () => {
  const raw = {
    id: 'handoff-test', summary: 'Saved progress', source_model: 'source-model', target_model: 'target-model',
    source_tier: 'draft', target_tier: 'review', target_machine: 'computer',
    budget: { limit_tokens: 4096, reserved_tokens: 512, kept_tokens: 2800, omitted_items: 4 },
    source_ranges: [
      { machine_id: 'computer', session_id: 'session', agent: 'runner', from_seq: 5, to_seq: 12, omitted: true, history: 'snapshot', item_count: 8 },
      { machine_id: 'computer', session_id: 'session', from_seq: 11, to_seq: 7 },
    ],
    delivery_status: 'accepted', delivered_at: '2026-12-09T11:00:00Z',
  };
  const handoff = findTodoHandoff({ handoffs: [raw] }, raw.id);
  assert.deepEqual(handoff, {
    id: raw.id, summary: raw.summary, sourceModel: 'source-model', targetModel: 'target-model',
    sourceTier: 'draft', targetTier: 'review', targetMachine: 'computer',
    budget: { limitTokens: 4096, reservedTokens: 512, keptTokens: 2800, omittedItems: 4 },
    sourceRanges: [{ machine: 'computer', session: 'session', agent: 'runner', fromSeq: 5, toSeq: 12,
      history: 'snapshot', itemCount: 8, omitted: true, truncated: false }],
    deliveryStatus: 'accepted', deliveryError: '', deliveredAt: raw.delivered_at,
  });
  const legacy = decodeTodoHandoff({ id: 'legacy', summary: 'Inline handoff' });
  assert.equal(legacy.summary, 'Inline handoff');
  assert.equal(legacy.budget, undefined);
  assert.equal(legacy.deliveryStatus, undefined);
  assert.equal(legacy.deliveredAt, '');
  assert.deepEqual(legacy.sourceRanges, []);
  for (const delivery_status of ['pending', 'rejected', 'unknown', 'accepted']) {
    assert.equal(decodeTodoHandoff({ id: 'h', delivery_status }).deliveryStatus, delivery_status);
  }
  const future = decodeTodoHandoff({ id: 'h', delivery_status: 'new-status', delivery_error: 'No reply', delivered_at: 'bad-clock' });
  assert.equal(future.deliveryStatus, 'unknown');
  assert.equal(future.deliveryError, 'No reply');
  assert.equal(future.deliveredAt, '');
  assert.equal(findTodoHandoff({ handoffs: [raw] }, 'missing'), undefined);
});

test('source rereads stay within the authorized sequence and snapshot; preview and confirm reuse one operation', () => {
  const range = { machine: 'target/box', session: 's', fromSeq: 5, toSeq: 12, itemCount: 8,
    history: 'snap+1', agent: '', omitted: true, truncated: false };
  assert.equal(handoffRangePath(range, 5),
    '/api/v1/sessions/target%2Fbox/s/items?from_seq=5&through_seq=12&lazy_images=1&history=snap%2B1');
  assert.equal(decodeHandoffRangePage({ history: 'another' }, range, 5), undefined);
  const page = { history: 'snap+1', more: true, items: [
    { seq: 4, text: 'before' }, { seq: 5, text: 'kept' }, { seq: 6, tool_name: 'Read' },
  ] };
  assert.deepEqual(decodeHandoffRangePage(page, range, 5), { rows: ['kept', 'Read'], next: 7 });
  assert.deepEqual(decodeHandoffRangePage({ ...page, items: [{ seq: 12, text: 'last' }, { seq: 13, text: 'after' }] }, range, 7),
    { rows: ['last'], next: undefined });
  const encoded = (...args) => JSON.parse(JSON.stringify(handoffActionBody(...args)));
  assert.deepEqual(encoded('role', 'review', 'box', 'op', true), { operation_id: 'op', tier: 'review', rerun: true, preview: true });
  assert.deepEqual(encoded('role', 'review', 'box', 'op', false), { operation_id: 'op', tier: 'review', rerun: true });
  assert.deepEqual(encoded('engine', 'target-launcher', 'box', 'op', false), { operation_id: 'op', launcher: 'target-launcher', machine: 'box' });
  assert.equal(todoHandoffPath('todo/one', 'POST'), '/api/v1/tasks/todo%2Fone/handoffs');
  assert.equal(todoHandoffPath('todo/one', 'GET'), '/api/v1/tasks/todo%2Fone/handoffs');
});

test('handoff localization has the same keys and substitutions in every HarmonyOS catalog', () => {
  const catalog = (locale) => JSON.parse(readFileSync(
    new URL('../entry/src/main/resources/' + locale + '/element/collaboration_handoff.json', import.meta.url), 'utf8')).string;
  const shape = (locale) => catalog(locale).map(({ name, value }) =>
    [name, (value.match(/\{[^}]+\}/g) ?? []).sort()]);
  for (const locale of ['en_US', 'zh_CN', 'ja_JP']) assert.deepEqual(shape(locale), shape('base'));
});
