import test from 'node:test';
import assert from 'node:assert/strict';
import { splitBackgroundRounds } from '../entry/src/main/ets/core/BackgroundActivity.ts';
import { projectTranscriptRows } from '../entry/src/main/ets/core/Domain.ts';
import {
  parseSupervisionPrompt, supervisionConversationAddress, supervisionInput, supervisionLinkAddress,
  supervisionSessionAddress, supervisionSignalKey, supervisionTaskAddress
} from '../entry/src/main/ets/core/SupervisionActivity.ts';

function prompt(estimate = 'expected 6 minutes') {
  return [
    '📋 督办：你派出去的任务有 1 个要你处理',
    '（这是 Persona 的督办消息，不是用户发的。）',
    '<persona-supervision level="triage" />',
    '1. 任务「Release notes」（todo_fixture，signal=estimate_due，链接 https://example.com/todos/todo_fixture，来源对话：「Release planning」（direction-test），链接 https://example.com/persona/direction-test）：' +
      estimate + '；在 Test computer session_id=12345678',
    '   它说：',
    '   Checks passed.',
    '   它在问：',
    '   Ready to publish?',
    '   它给的证据：',
    '   - [Release checks](https://example.com/checks)',
    '   它交回的文件（只供阅读）：',
    '   - Internal path'
  ].join('\n');
}

const item = (id, seq, role, kind, fields = {}) => ({ id, seq, role, kind, ...fields });
const input = item('opening#0', 1, 'user', 'text', {
  text: prompt(),
  source: { kind: 'supervision', conversation_id: 'direction-test' },
  injected: { kind: 'system', state: 'supervise', level: 'triage' },
});
const reply = item('reply#0', 4, 'assistant', 'text', { text: 'The review is ready.', model: 'gpt-5' });
const finish = item('finish#0', 2, 'assistant', 'tool_use', {
  tool_use_id: 'finish', tool_name: 'mcp__persona__supervision_finish'
});
const receipt = (visibility) => item('receipt#0', 3, 'user', 'tool_result', {
  tool_use_id: 'finish', text: JSON.stringify({ visibility })
});
const project = (items, enabled, live = false) => projectTranscriptRows(items, live, [], '', undefined, undefined, undefined, enabled);

test('Labs off keeps the legacy timeline while promoted activity keeps an independent reply with Labs on', () => {
  const promoted = { ...input, supervision_user: true };
  const items = [promoted, finish, receipt('silent'), reply];
  const off = splitBackgroundRounds(items, false, false);
  const on = splitBackgroundRounds(items, false, true);
  assert.deepEqual(on, off);
  assert.deepEqual(on.timeline, items);
  const legacy = project(off.timeline, false);
  const activity = project(on.timeline, true);
  assert.equal(legacy.find(row => row.kind === 'input').supervisionActivity, undefined);
  assert.deepEqual(activity.map(row => row.id), legacy.map(row => row.id));
  assert.equal(activity.find(row => row.kind === 'input').supervisionActivity.status, 'done');
  assert.equal(activity.find(row => row.kind === 'input').supervisionActivity.model, 'gpt-5');
  assert.equal(activity.find(row => row.kind === 'reply').item, reply);
});

test('a quiet round is still collapsed into Background and retains a single structured input', () => {
  const items = [input, finish, receipt('silent'), reply];
  const legacy = splitBackgroundRounds(items, false);
  const activity = splitBackgroundRounds(items, false, true);
  assert.deepEqual(legacy.timeline, []);
  assert.deepEqual(activity.timeline, []);
  assert.equal(legacy.rounds[0].supervisionActivity, undefined);
  assert.equal(activity.rounds[0].supervisionActivity.model, 'gpt-5');
  assert.equal(activity.rounds[0].items.at(-1), reply);
  assert.equal(parseSupervisionPrompt(activity.rounds[0].supervisionActivity.text)[0].id, 'todo_fixture');
});

test('older injected and canonical inputs work, while user text and unrelated sources keep their current presentation', () => {
  assert.equal(supervisionInput(input, false), undefined);
  assert.equal(supervisionInput({ ...input, source: undefined }, true).text, prompt());
  assert.equal(supervisionInput({ ...input, source: undefined, injected: undefined }, true).text, prompt());
  const persisted = '<persona-context kind="message-source">{"kind":"supervision","conversation_id":"earlier"}</persona-context>';
  assert.equal(supervisionInput({ ...input, source: undefined, text: persisted + prompt() }, true).conversation, 'earlier');
  for (const userInput of [
    { ...input, source: undefined, client_msg_id: 'user-sent' },
    { ...input, source: undefined, from: 'User' },
    { ...input, source: { kind: 'conversation' } },
    { ...input, source: { kind: 'supervision', author: 'user' } },
    { ...input, source: { kind: 'supervision', owner_quoted: true } },
    { ...input, injected: { kind: 'task_notice', state: 'supervise' } },
    { ...input, source: undefined, text: persisted.replace('"supervision"', '"user"') + prompt() }
  ]) {
    assert.equal(supervisionInput(userInput, true), undefined);
  }
  assert.equal(project([input], true, true)[0].supervisionActivity.status, 'running');
  assert.equal(project([input, item('error#0', 2, 'assistant', 'text', { text: 'Service issue', is_error: true })], true)[0]
    .supervisionActivity.status, 'stopped');
});

test('structured prompts preserve task, source, session and evidence across the three language formats', () => {
  for (const estimate of ['expected 6 minutes', '预估 6 分钟', '見積もりは 6 分']) {
    const [task] = parseSupervisionPrompt(prompt(estimate));
    assert.equal(task.title, 'Release notes');
    assert.equal(task.estimatedMinutes, 6);
    assert.equal(task.machine, 'Test computer');
    assert.equal(task.session, '12345678');
    assert.equal(supervisionTaskAddress(task), 'https://example.com/todos/todo_fixture');
    assert.equal(supervisionTaskAddress({ ...task, url: undefined }), 'persona://task/todo_fixture');
    assert.equal(supervisionConversationAddress(task.origin.id, 'current', task.origin.url),
      'https://example.com/persona/direction-test');
    assert.equal(supervisionConversationAddress(task.origin.id, task.origin.id), '');
    assert.equal(supervisionConversationAddress('current', 'current', '/persona/current?at=reply%230'), '/persona/current?at=reply%230');
    assert.deepEqual(task.sections.map(section => section.kind), ['report', 'question', 'evidence']);
    assert.match(task.sections[2].text, /https:\/\/example.com\/checks/);
    assert.doesNotMatch(task.sections[2].text, /Internal path/);
  }
  const [safe] = parseSupervisionPrompt(prompt().replace('https://example.com/todos/todo_fixture', 'javascript:alert(1)'));
  assert.equal(supervisionTaskAddress(safe), 'persona://task/todo_fixture');
  assert.equal(parseSupervisionPrompt(prompt().replace('有 1 个', '有 2 个')), undefined);
  assert.equal(supervisionSignalKey('new_signal'), 'supervision_activity_signal_unknown');
});

test('grouped signals retain the first trigger and each readable section', () => {
  const raw = prompt().replace('，signal=estimate_due', '')
    .replace('）：expected', '）：\n   - signal=estimate_due：expected')
    .replace('   它给的证据：', '   - signal=report：Task update\n   它给的证据：');
  const [task] = parseSupervisionPrompt(raw);
  assert.equal(task.estimatedMinutes, 6);
  assert.equal(task.session, '12345678');
  assert.deepEqual(task.sections.map(section => section.kind), ['report', 'question', 'evidence']);
});


test('session links resolve short references inside their recorded computer and manager', () => {
  const [task] = parseSupervisionPrompt(prompt());
  const machines = [
    { id: 'machine-good', title: 'Test computer', manager: 'one' },
    { id: 'machine-foreign', title: 'Test computer', manager: 'two' }
  ];
  const sessions = [
    { machine: 'machine-good', session: '12345678-recorded', manager: 'one' },
    { machine: 'machine-foreign', session: '12345678-foreign', manager: 'two' }
  ];
  assert.equal(supervisionSessionAddress(task, 'one', machines, sessions), 'persona://session/machine-good/12345678-recorded');
  const ambiguous = [...sessions, { machine: 'machine-good', session: '12345678-also', manager: 'one' }];
  assert.equal(supervisionSessionAddress(task, 'one', machines, ambiguous), '');
  assert.equal(supervisionSessionAddress(task, 'three', machines, sessions), '');
  assert.equal(supervisionLinkAddress('https://example.com/hub/persona/test?at=reply%230', 'https://example.com/hub'),
    '/persona/test?at=reply%230');
  assert.equal(supervisionLinkAddress('https://example.com.other.test/hub/todos/task', 'https://example.com'),
    'https://example.com.other.test/hub/todos/task');
});
