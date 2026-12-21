import test from 'node:test';
import assert from 'node:assert/strict';
import {
  buildPersonalTodoCalendarRequest,
  buildPersonalTodoDelegateRequest,
  buildPersonalTodoHandoffOffersRequest,
  buildPersonalTodoHandoffRequest,
  buildPersonalTodoItemRequest,
  buildPersonalTodoItemsRequest,
  buildPersonalTodoRestoreRequest,
  buildPersonalTodoSomedayRequest,
  parsePersonalTodoCalendar,
  parsePersonalTodoDelegation,
  parsePersonalTodoHandoffOffers,
  parsePersonalTodoHandoffResult,
  parsePersonalTodoItemResponse,
  parsePersonalTodoPage,
  resolvePersonalTodosSource
} from '../entry/src/main/ets/core/PersonalTodos.ts';
import { calendarSlotInstant } from '../entry/src/main/ets/core/TodoDueBuckets.ts';

const features = ['tasks_contracts_v1', 'modules', 'module.personal-todos'];
const id = 'todo/check #1';
const manager = 'work';
const prefix = '/api/v1/modules/personal-todos';
const itemPath = '/items/todo%2Fcheck%20%231';
const item = {
  id, title: 'Check the calendar', notes: 'After lunch', created_at: '2026-12-09T13:00:00Z',
  updated_at: '2026-12-09T13:15:00Z', due_date: '2026-12-10',
  checklist: [{ id: 'step-1', title: 'Pick a time', done: false }]
};

test('Personal To-dos discovery uses the selected manager and keeps one home in each rollout state', () => {
  const input = {
    features, defaultManager: 'assistant', targetManager: manager,
    roster: [
      { id: 'assistant', online: true, tasks_contracts_v1: true, module_features: ['modules', 'module.personal-todos'] },
      { id: manager, online: true, tasks_contracts_v1: true, module_features: ['modules'] },
      { id: 'old', online: true, tasks_contracts_v1: false }
    ]
  };
  assert.equal(resolvePersonalTodosSource(input), 'core_tasks');
  assert.equal(resolvePersonalTodosSource({ ...input, targetManager: 'assistant' }), 'personal_todos');
  assert.equal(resolvePersonalTodosSource({ ...input, targetManager: 'old' }), 'legacy');
  assert.equal(resolvePersonalTodosSource({ features, defaultManager: manager, targetManager: manager }), 'legacy');
  assert.equal(resolvePersonalTodosSource({ ...input, roster: input.roster.slice(1), targetManager: 'other' }), 'legacy');
});

function expectRequest(request, method, path, body) {
  assert.equal(request.method, method);
  assert.equal(request.path, prefix + path);
  assert.deepEqual(request.headers, { 'X-Persona-Manager': manager });
  assert.deepEqual(request.body, body);
}

test('Personal To-dos CRUD and marks encode the item address, manager, and wire body', () => {
  expectRequest(buildPersonalTodoItemsRequest(manager), 'GET', '/items');
  expectRequest(buildPersonalTodoItemsRequest(manager, 'POST', { title: item.title }), 'POST', '/items', { title: item.title });
  expectRequest(buildPersonalTodoItemRequest(manager, id), 'GET', itemPath);
  for (const changes of [{ done: true }, { done: false }, { notes: '', due_at: null, remind_at: null }]) {
    expectRequest(buildPersonalTodoItemRequest(manager, id, 'PATCH', changes), 'PATCH', itemPath, changes);
  }
  expectRequest(buildPersonalTodoItemRequest(manager, id, 'DELETE'), 'DELETE', itemPath);
  const until = '2026-12-15T10:00:00Z';
  expectRequest(buildPersonalTodoSomedayRequest(manager, id, true, until), 'PUT', itemPath + '/someday', { until });
  expectRequest(buildPersonalTodoSomedayRequest(manager, id, true), 'PUT', itemPath + '/someday');
  expectRequest(buildPersonalTodoSomedayRequest(manager, id, false), 'DELETE', itemPath + '/someday');
  expectRequest(buildPersonalTodoRestoreRequest(manager, id), 'PUT', itemPath + '/restored');
  assert.throws(() => buildPersonalTodoItemsRequest(' '), /manager_required/);
});

test('Personal To-dos list preserves server buckets and validates item identity', () => {
  const due = {
    zone: 'Asia/Tokyo', next_boundary: '2026-12-10T00:00:00+09:00',
    groups: [{ key: 'later', total_count: 1, visible_count: 1, todo_ids: [id] }]
  };
  assert.deepEqual(parsePersonalTodoPage({ items: [item], due }), { items: [item], due });
  assert.deepEqual(parsePersonalTodoPage({ items: null }).items, []);
  assert.equal(parsePersonalTodoPage({ items: [item] }).due, undefined);
  assert.throws(() => parsePersonalTodoPage({ todos: [item] }), /invalid_personal_todos_response/);
  assert.equal(parsePersonalTodoItemResponse({ item }, id), item);
  assert.throws(() => parsePersonalTodoItemResponse({ item }, 'todo_other'), /invalid_personal_todos_response/);
});

test('Personal To-dos calendar uses an exclusive civil end and preserves the server day for mixed items', () => {
  const range = '/calendar?from=2026-12-09&to=2026-12-11';
  expectRequest(buildPersonalTodoCalendarRequest(manager, '2026-12-09', '2026-12-11'), 'GET', range);
  expectRequest(buildPersonalTodoCalendarRequest(manager, '2026-12-09', '2026-12-11', true), 'GET', range + '&show_done=true');
  const calendar = {
    time_zone: 'Asia/Tokyo', entries: [
      { id, title: item.title, day: '2026-12-10', due_at: '2026-12-09T17:15:00Z',
        all_day: false, done: true, reminding: false, schedule_only: true }
    ]
  };
  assert.deepEqual(parsePersonalTodoCalendar(calendar), calendar);
  const slot = calendarSlotInstant(new Date(2026, 11, 10).getTime(), 2 * 60 + 15, 0, calendar.time_zone);
  assert.equal(Date.parse(slot), Date.parse(calendar.entries[0].due_at));
  assert.equal(calendarSlotInstant(new Date(2026, 2, 8).getTime(), 2 * 60 + 30, 0, 'America/New_York'), '2026-03-08T07:30:00.000Z');
});

test('Personal To-dos delegation and handoff keep separate Core Task and conversation addresses', () => {
  expectRequest(buildPersonalTodoDelegateRequest(manager, id), 'POST', itemPath + '/delegate');
  assert.deepEqual(parsePersonalTodoDelegation({ task_id: 'todo_task' }, manager), { id: 'todo_task', manager });
  assert.throws(() => parsePersonalTodoDelegation({ task_id: '' }, manager), /invalid_personal_todos_response/);

  const main = { machine_id: 'hub', session_id: 'main' };
  const target = { machine_id: 'computer', session_id: 'conversation' };
  expectRequest(buildPersonalTodoHandoffOffersRequest(manager, id), 'GET', itemPath + '/handoff');
  expectRequest(buildPersonalTodoHandoffOffersRequest(manager, id, true), 'GET', itemPath + '/handoff?handoff_conversations=all');
  const offers = { main, presets: [{ id: 'plan', title: 'Make a plan', ask: 'Please make a plan.' }],
    targets: [], more: 0, conversations: [{ ...target, title: 'Planning', active_at: item.updated_at }], more_conversations: 0 };
  assert.deepEqual(parsePersonalTodoHandoffOffers(offers), offers);
  assert.equal(parsePersonalTodoHandoffOffers({ ...offers, main: null }).main, null);
  const send = { text: 'Find a time', client_id: 'op-1' };
  const record = { session: target, kind: 'conversation', title: 'Planning', client_id: 'op-2' };
  expectRequest(buildPersonalTodoHandoffRequest(manager, id, send), 'POST', itemPath + '/handoff', send);
  expectRequest(buildPersonalTodoHandoffRequest(manager, id, record), 'POST', itemPath + '/handoff', record);

  const result = { item: { ...item, handoffs: [{ ...main, kind: 'main', at: item.updated_at }] }, session: main, reused: true };
  assert.deepEqual(parsePersonalTodoHandoffResult(result, id), result);
  assert.throws(() => parsePersonalTodoHandoffResult(result, 'todo_other'), /invalid_personal_todos_response/);
});
