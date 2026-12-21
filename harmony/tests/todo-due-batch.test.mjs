import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';

import {
  DUE_BOUNDARY_GRACE_MS,
  DUE_BOUNDARY_MAX_STEP_MS,
  DUE_BOUNDARY_MAX_TRIES,
  DUE_BOUNDARY_RETRY_MS,
  computeDueBoundaryWaitMs,
  dueBucketTitleKey,
  parseDueBoundaryMs,
  projectDueBuckets,
  projectFallbackDueBuckets
} from '../entry/src/main/ets/core/TodoDueBuckets.ts';

import {
  clearBatchItems,
  computeBatchEligibility,
  computeTodoClearDue,
  computeTodoRescheduleDue,
  computeTodoRescheduleDueForItem,
  computeTodoRescheduleForDate,
  createBatchSelectionState,
  enterBatchSelection,
  exitBatchSelection,
  formatLocalDayKey,
  reconcileBatchSelection,
  selectAllBatchItems,
  summarizeBatchExecution,
  toggleBatchItem
} from '../entry/src/main/ets/core/BatchSelection.ts';

const stubs = new Map([
  ['w37c-stub:arkts', 'export const util = { TextDecoder: { create: () => ({ decodeToString: () => "" }) } };'],
  ['w37c-stub:local-store', 'export class LocalStore {}'],
  ['w37c-stub:mutation-store', 'export class MutationRecord {} export class MutationStore { static shared() { return undefined; } }'],
  ['w37c-stub:client', 'export class ClientModel {}'],
  ['w37c-stub:repository', 'export function segment(value) { return encodeURIComponent(value); } export class HubRepository {}'],
  ['w37c-stub:transport', `
    export class EndpointConfig {
      constructor(baseUrl, hubId, token, pin, managerId = '') {
        Object.assign(this, { baseUrl, hubId, token, pin, managerId });
      }
    }
    export class HttpFailure extends Error {
      constructor(status, code, resultUnknown = false, resultPending = false) {
        super(code);
        this.status = status;
        this.code = code;
        this.resultUnknown = resultUnknown;
        this.resultPending = resultPending;
      }
    }
    export class HubTransport {
      constructor(config) { this.config = config; }
      close() {}
    }
  `]
]);

registerHooks({
  resolve(specifier, context, next) {
    if (specifier === '@kit.ArkTS') return { url: 'w37c-stub:arkts', shortCircuit: true };
    if (specifier === '../platform/LocalStore') return { url: 'w37c-stub:local-store', shortCircuit: true };
    if (specifier === './MutationStore') return { url: 'w37c-stub:mutation-store', shortCircuit: true };
    if (specifier === './ClientModel' && context.parentURL?.endsWith('/TodoWorkspace.ets')) {
      return { url: 'w37c-stub:client', shortCircuit: true };
    }
    if (specifier === './HubRepository' && context.parentURL?.endsWith('/TodoWorkspace.ets')) {
      return { url: 'w37c-stub:repository', shortCircuit: true };
    }
    if (specifier === '../platform/HubTransport') {
      return { url: 'w37c-stub:transport', shortCircuit: true };
    }
    if (context.parentURL?.endsWith('.ets') && specifier.startsWith('.')) {
      const base = new URL(specifier, context.parentURL);
      if (specifier.endsWith('.ts') || specifier.endsWith('.ets')) {
        return { url: base.href, shortCircuit: true };
      }
      const tsUrl = new URL(specifier + '.ts', context.parentURL);
      if (existsSync(tsUrl)) {
        return { url: tsUrl.href, shortCircuit: true };
      }
      return { url: new URL(specifier + '.ets', context.parentURL).href, shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (stubs.has(url)) return { format: 'module', source: stubs.get(url), shortCircuit: true };
    if (url.endsWith('.ets')) {
      const source = readFileSync(new URL(url), 'utf8')
        .replace(/@ObservedV2\s*/g, '')
        .replace(/@Trace\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(source), shortCircuit: true };
    }
    return next(url, context);
  }
});

const { TodoWorkspace } = await import('../entry/src/main/ets/models/TodoWorkspace.ets');
const { TODO_BOARD_DUE_KEYS, parseTodoBoardDueKey } = await import('../entry/src/main/ets/models/TodoBoardWire.ets');
const { HttpFailure } = await import('w37c-stub:transport');

const harmonyRoot = new URL('../', import.meta.url);
const etsRoot = new URL('entry/src/main/ets/', harmonyRoot);
const resRoot = new URL('entry/src/main/resources/', harmonyRoot);
const readEts = (rel) => readFileSync(new URL(rel, etsRoot), 'utf8');
const LOCALES = ['base', 'en_US', 'zh_CN', 'ja_JP'];

function makeTodoRow(id, fields = {}) {
  return {
    id,
    title: 'Todo ' + id,
    notes: '',
    manager: 'work',
    created_at: '2026-12-04T10:00:00Z',
    updated_at: '2026-12-04T10:00:00Z',
    agents: [],
    spaces: [],
    ...fields
  };
}

// Mirror server/internal/assistantwire.TaskWritten: no due/remind/priority/project fields.
function narrowTaskWritten(row) {
  const out = {
    id: row.id,
    manager: row.manager || 'work',
    title: row.title,
    notes: row.notes || '',
    created_at: row.created_at || '2026-12-04T10:00:00Z',
    updated_at: row.updated_at
  };
  if (row.done_at) out.done_at = row.done_at;
  if (row.reopened_at) out.reopened_at = row.reopened_at;
  if (row.seen_at) out.seen_at = row.seen_at;
  out.quiet = !!row.quiet;
  if (row.external_run !== undefined) out.external_run = row.external_run;
  return structuredClone(out);
}

function makeWorkspaceHarness(todos = [], opts = {}) {
  const state = {
    manager: opts.manager || 'work',
    group: opts.group || 'profile-1',
    generation: 1,
    scope: 'hub:' + (opts.manager || 'work'),
    todos: todos.map((t) => structuredClone(t)),
    views: new Map(opts.views || []),
    boardDue: opts.boardDue ? structuredClone(opts.boardDue) : undefined,
    boardProjection: opts.boardProjection ? structuredClone(opts.boardProjection) : undefined,
    failDeleteIds: new Set(opts.failDeleteIds || []),
    failPatchIds: new Set(opts.failPatchIds || []),
    calls: []
  };

  const repo = {
    async call(path, method = 'GET', body = {}) {
      state.calls.push({ path, method, body: structuredClone(body) });
      const bare = path.split('?')[0];
      if (bare === '/api/v1/todos' && method === 'GET') {
        const res = { todos: structuredClone(state.todos) };
        if (state.boardProjection || state.boardDue) {
          res.board = {
            status_groups: [],
            direction_groups: [],
            sidebar_tree: [],
            counts: { open: 0, needs_you: 0, in_progress: 0, waiting: 0, completed: 0, done_today: 0, cancelled: 0 },
            ...(state.boardProjection || {}),
            ...(state.boardDue ? { due: structuredClone(state.boardDue) } : {})
          };
        }
        return res;
      }
      if ((bare.startsWith('/api/v1/todos/') || bare.startsWith('/api/v1/tasks/')) && method === 'PATCH') {
        const id = decodeURIComponent(bare.split('/')[4]);
        if (state.failPatchIds.has(id)) {
          throw new HttpFailure(500, 'request_failed');
        }
        const idx = state.todos.findIndex((t) => t.id === id);
        const cur = idx >= 0 ? state.todos[idx] : makeTodoRow(id);
        const updated = { ...cur, ...body, updated_at: '2026-12-06T12:00:00Z' };
        if (Object.prototype.hasOwnProperty.call(body, 'due_at') && body.due_at === null) {
          delete updated.due_at;
          delete updated.due_date;
        } else if (body.due_at) {
          delete updated.due_date;
        } else if (body.due_date) {
          delete updated.due_at;
        }
        if (idx >= 0) state.todos[idx] = updated;
        if (bare.startsWith('/api/v1/tasks/')) {
          // Faithful assistantwire.TaskWritten: due/remind/priority/project are absent.
          return { task: narrowTaskWritten(updated) };
        }
        return { todo: structuredClone(updated) };
      }
      if ((bare.startsWith('/api/v1/todos/') || bare.startsWith('/api/v1/tasks/')) && method === 'DELETE') {
        const id = decodeURIComponent(bare.split('/')[4]);
        if (state.failDeleteIds.has(id)) {
          throw new HttpFailure(403, 'permission_denied');
        }
        state.todos = state.todos.filter((t) => t.id !== id);
        return bare.startsWith('/api/v1/tasks/') ? { ok: true } : { deleted: true, ok: true };
      }
      if (bare === '/api/v1/modules/task-workspace/board' && method === 'GET') {
        if (!state.boardProjection && !state.boardDue) return {};
        return {
          status_groups: [],
          direction_groups: [],
          sidebar_tree: [],
          counts: { open: 0, needs_you: 0, in_progress: 0, waiting: 0, completed: 0, done_today: 0, cancelled: 0 },
          ...(state.boardProjection || {}),
          ...(state.boardDue ? { due: structuredClone(state.boardDue) } : {})
        };
      }
      return { ok: true };
    }
  };

  const client = {
    connected: true,
    demo: false,
    sessions: [],
    machines: [],
    conversations: [],
    knowledge: [],
    todosV2: opts.todosV2 ?? false,
    managers: [],
    features: opts.features || [],
    profile: { id: state.group, manager: state.manager },
    repo: () => repo,
    scope: () => state.scope,
    connectionGeneration: () => state.generation,
    owns: (g, s) => g === state.generation && s === state.scope,
    operationBlocked: () => false,
    registerBackgroundFlush() {},
    unregisterBackgroundFlush() {},
    async loadView(key) { return state.views.get(state.scope + ':' + key) || ''; },
    viewRevision: () => 0,
    async saveView(key, value) { state.views.set(state.scope + ':' + key, value); },
    async viewFor() { return client; }
  };

  return { client, state };
}

// ── 1. Hub Due Buckets, Fallback Projection & Boundary Timer Math ───────────

test('projectDueBuckets consumes hub due groups in hub order, honors counts, skips empty/unknown, and tracks undated', () => {
  assert.deepEqual([...TODO_BOARD_DUE_KEYS], ['overdue', 'due_today', 'later']);
  assert.equal(parseTodoBoardDueKey('due_today'), 'due_today');
  assert.deepEqual(parseTodoBoardDueKey('mystery'), { unknown: 'mystery' });
  assert.equal(dueBucketTitleKey('overdue'), 'todo_due_group_overdue');
  assert.equal(dueBucketTitleKey('due_today'), 'todo_due_group_due_today');
  assert.equal(dueBucketTitleKey('later'), 'todo_due_group_later');

  const items = [
    { id: 't_later_undated_2', hasDue: false, done: false, failedStart: false, someday: false, dueAtMs: Number.NaN, dueEndMs: Number.NaN },
    { id: 't_overdue_1', hasDue: true, done: false, failedStart: false, someday: false, dueAtMs: 1000, dueEndMs: 1000 },
    { id: 't_later_dated', hasDue: true, done: false, failedStart: false, someday: false, dueAtMs: 5000, dueEndMs: 5000 },
    { id: 't_later_undated_1', hasDue: false, done: false, failedStart: false, someday: false, dueAtMs: Number.NaN, dueEndMs: Number.NaN },
    { id: 't_someday_unbucketed', hasDue: false, done: false, failedStart: false, someday: true, dueAtMs: Number.NaN, dueEndMs: Number.NaN },
    { id: 't_done_excluded', hasDue: false, done: true, failedStart: false, someday: false, dueAtMs: Number.NaN, dueEndMs: Number.NaN }
  ];

  const groups = [
    { key: 'overdue', totalCount: 7, visibleCount: 7, todoIds: ['t_overdue_1', 'missing_hidden'] },
    { key: 'future_unknown', totalCount: 2, visibleCount: 2, todoIds: ['t_later_dated'] },
    { key: 'due_today', totalCount: 0, visibleCount: 0, todoIds: [] },
    {
      key: 'later',
      totalCount: 9,
      visibleCount: 9,
      todoIds: ['t_later_dated', 't_overdue_1', 't_later_undated_1', 't_later_undated_2']
    }
  ];

  const full = projectDueBuckets(groups, TODO_BOARD_DUE_KEYS, items, false);
  assert.equal(full.usedServerBuckets, true);
  assert.equal(full.buckets.length, 2);
  assert.deepEqual(full.buckets[0], {
    key: 'overdue',
    titleKey: 'todo_due_group_overdue',
    displayCount: 7,
    ids: ['t_overdue_1']
  });
  assert.deepEqual(full.buckets[1], {
    key: 'later',
    titleKey: 'todo_due_group_later',
    displayCount: 9,
    ids: ['t_later_dated', 't_later_undated_1', 't_later_undated_2']
  });
  assert.deepEqual(full.undatedIds, ['t_later_undated_1', 't_later_undated_2']);
  assert.equal(full.undatedCount, 2);

  // When search/scope/status filter narrows the list, displayCount uses visible row count.
  const narrowed = projectDueBuckets(groups, TODO_BOARD_DUE_KEYS, items, true);
  assert.equal(narrowed.buckets[0].displayCount, 1);
  assert.equal(narrowed.buckets[1].displayCount, 3);

  // Fallback projection must also exclude someday items from buckets and undatedCount.
  const fallback = projectFallbackDueBuckets(items, 500);
  assert.deepEqual(fallback.undatedIds, ['t_later_undated_2', 't_later_undated_1']);
  assert.equal(fallback.undatedCount, 2);
});

test('projectFallbackDueBuckets cleanly buckets older-hub items when board.due is omitted', () => {
  const now = new Date(2026, 11, 6, 14, 0, 0, 0).getTime();
  const items = [
    {
      id: 'past',
      hasDue: true,
      done: false,
      failedStart: false,
      dueAtMs: new Date(2026, 11, 5, 10, 0, 0, 0).getTime(),
      dueEndMs: new Date(2026, 11, 5, 10, 0, 0, 0).getTime()
    },
    {
      id: 'today_late',
      hasDue: true,
      done: false,
      failedStart: false,
      dueAtMs: new Date(2026, 11, 6, 20, 0, 0, 0).getTime(),
      dueEndMs: new Date(2026, 11, 6, 20, 0, 0, 0).getTime()
    },
    {
      id: 'today_soon',
      hasDue: true,
      done: false,
      failedStart: false,
      dueAtMs: new Date(2026, 11, 6, 16, 0, 0, 0).getTime(),
      dueEndMs: new Date(2026, 11, 6, 16, 0, 0, 0).getTime()
    },
    {
      id: 'next_week',
      hasDue: true,
      done: false,
      failedStart: false,
      dueAtMs: new Date(2026, 11, 13, 9, 0, 0, 0).getTime(),
      dueEndMs: new Date(2026, 11, 13, 9, 0, 0, 0).getTime()
    },
    {
      id: 'no_date',
      hasDue: false,
      done: false,
      failedStart: false,
      dueAtMs: Number.NaN,
      dueEndMs: Number.NaN
    },
    {
      id: 'closed',
      hasDue: false,
      done: true,
      failedStart: false,
      dueAtMs: Number.NaN,
      dueEndMs: Number.NaN
    }
  ];

  const out = projectFallbackDueBuckets(items, now);
  assert.equal(out.usedServerBuckets, false);
  assert.deepEqual(
    out.buckets.map((b) => [b.key, b.displayCount, b.ids]),
    [
      ['overdue', 1, ['past']],
      ['due_today', 2, ['today_soon', 'today_late']],
      ['later', 2, ['next_week', 'no_date']]
    ]
  );
  assert.deepEqual(out.undatedIds, ['no_date']);
  assert.equal(out.undatedCount, 1);
});

test('computeDueBoundaryWaitMs bounds long sleeps to 6h, waits 1s after boundary, and stops after 3 retries', () => {
  assert.equal(parseDueBoundaryMs(undefined), undefined);
  assert.equal(parseDueBoundaryMs('  '), undefined);
  assert.equal(parseDueBoundaryMs('not-a-date'), undefined);

  const now = Date.parse('2026-12-06T12:00:00Z');
  assert.equal(computeDueBoundaryWaitMs(undefined, now, 0), undefined);
  assert.equal(
    computeDueBoundaryWaitMs('2026-12-08T00:00:00Z', now, 0),
    DUE_BOUNDARY_MAX_STEP_MS
  );
  assert.equal(
    computeDueBoundaryWaitMs('2026-12-06T12:01:00Z', now, 0),
    60_000 + DUE_BOUNDARY_GRACE_MS
  );
  // Boundary just passed -> grace (1s) on first try, retry (60s) up to MAX_TRIES, then stop.
  const passed = '2026-12-06T11:59:55Z';
  assert.equal(computeDueBoundaryWaitMs(passed, now, 0), DUE_BOUNDARY_GRACE_MS);
  assert.equal(computeDueBoundaryWaitMs(passed, now, 1), DUE_BOUNDARY_RETRY_MS);
  assert.equal(computeDueBoundaryWaitMs(passed, now, 2), DUE_BOUNDARY_RETRY_MS);
  assert.equal(DUE_BOUNDARY_MAX_TRIES, 3);
  assert.equal(computeDueBoundaryWaitMs(passed, now, 3), undefined);
});

// ── 2. TodoWorkspace Integration: Due Grouping, Fallback, Clear Due, Batch Delete ─

test('TodoWorkspace loads board.due, supports due group fallback on older hubs, and renders undated + done sections', async () => {
  const todos = [
    makeTodoRow('t_over', { title: 'Pay bill', due_date: '2026-12-01' }),
    makeTodoRow('t_today', { title: 'Review PR', due_date: '2026-12-06' }),
    makeTodoRow('t_later', { title: 'Plan Q1', due_date: '2026-12-20' }),
    makeTodoRow('t_undated', { title: 'Loose idea' }),
    makeTodoRow('t_waiting_parked', { title: 'Waiting undated', wait: { kind: 'parked' }, supervision: { state: 'parked' } }),
    makeTodoRow('t_waiting_parked_past', { title: 'Waiting past', wait: { kind: 'parked' }, due_date: '2026-12-01' }),
    makeTodoRow('t_someday', { title: 'Someday idea', view: { section: 'someday', phase: 'someday', rank: 0 } }),
    makeTodoRow('t_someday_until', { title: 'Someday until far', someday_until: '9999-12-31T00:00:00Z' }),
    makeTodoRow('t_done', { title: 'Finished', done_at: '2026-12-05T10:00:00Z' })
  ];
  const boardDue = {
    groups: [
      { key: 'overdue', total_count: 4, visible_count: 2, todo_ids: ['t_over', 't_waiting_parked_past'] },
      { key: 'due_today', total_count: 1, visible_count: 1, todo_ids: ['t_today'] },
      { key: 'later', total_count: 3, visible_count: 3, todo_ids: ['t_later', 't_undated', 't_waiting_parked'] }
    ],
    next_boundary: '2026-12-07T00:00:00Z',
    zone: 'Asia/Shanghai'
  };

  // Saved view prefers 'due', newer hub supplies board.due
  const harness = makeWorkspaceHarness(todos, {
    boardDue,
    views: [['hub:work:todo-workspace', JSON.stringify({ group: 'due' })]]
  });
  const ws = new TodoWorkspace();
  await ws.open(harness.client, undefined, true);
  assert.equal(ws.hasDueBuckets(), true);
  assert.equal(ws.groupBy, 'due');
  assert.equal(ws.effectiveGroup(), 'due');
  const readNow = Date.parse('2026-12-06T10:00:00Z');
  // Active Waiting (parked) undated items ARE counted in dueUndatedCount; Someday / someday_until / Done are excluded.
  assert.equal(ws.dueUndatedCount(readNow), 2);

  const secs = ws.sections(readNow);
  assert.deepEqual(
    secs.map((s) => [s.key, s.title, s.displayCount, s.rows.map((g) => g.lead.id)]),
    [
      ['overdue', 'todo_due_group_overdue', 4, ['t_over', 't_waiting_parked_past']],
      ['due_today', 'todo_due_group_due_today', 1, ['t_today']],
      ['later', 'todo_due_group_later', 3, ['t_later', 't_undated', 't_waiting_parked']],
      ['done', 'phone_todo_section_done', -1, ['t_done']]
    ]
  );

  // Older hub omits board.due: effectiveGroup falls back cleanly to 'status' while preserving saved groupBy = 'due'
  harness.state.boardDue = undefined;
  await ws.refresh();
  assert.equal(ws.hasDueBuckets(), false);
  assert.equal(ws.groupBy, 'due');
  assert.equal(ws.effectiveGroup(), 'status');

  // Calling dueSections & dueUndatedCount directly without boardDue preserves active parked Waiting rows & excludes Someday
  const fallbackNow = new Date(2026, 11, 6, 14, 0, 0, 0).getTime();
  assert.equal(ws.dueUndatedCount(fallbackNow), 2);
  const fallbackSecs = ws.dueSections(ws.items.slice(), fallbackNow);
  assert.deepEqual(
    fallbackSecs.map((s) => [s.key, s.rows.map((g) => g.lead.id)]),
    [
      ['overdue', ['t_over', 't_waiting_parked_past']],
      ['due_today', ['t_today']],
      ['later', ['t_later', 't_undated', 't_waiting_parked']],
      ['done', ['t_done']]
    ]
  );
  ws.close();
});

test('TodoWorkspace reschedule supports clearing due dates (PATCH due_at: null) and preserving timed due_at', async () => {
  const todos = [
    makeTodoRow('t_timed', { due_at: '2026-12-08T15:30:00.000Z' }),
    makeTodoRow('t_day', { due_date: '2026-12-08' }),
    makeTodoRow('t_empty', {})
  ];
  const harness = makeWorkspaceHarness(todos);
  const ws = new TodoWorkspace();
  await ws.open(harness.client, undefined, true);

  const timedItem = ws.items.find((t) => t.id === 't_timed');
  const dayItem = ws.items.find((t) => t.id === 't_day');
  const emptyItem = ws.items.find((t) => t.id === 't_empty');
  assert.ok(timedItem && dayItem && emptyItem);
  assert.equal(ws.hasDueValue(timedItem), true);
  assert.equal(ws.hasDueValue(dayItem), true);
  assert.equal(ws.hasDueValue(emptyItem), false);

  // No-op when clearing an already undated item
  const noOpClear = await ws.reschedule(emptyItem, computeTodoClearDue());
  assert.equal(noOpClear, false);

  // Clear due date on day-based todo sends { due_at: null }
  const clearedOk = await ws.reschedule(dayItem, computeTodoClearDue());
  assert.equal(clearedOk, true);
  const patchClearCall = harness.state.calls.find(
    (c) => c.method === 'PATCH' && c.path.includes('t_day')
  );
  assert.ok(patchClearCall);
  assert.equal(Object.prototype.hasOwnProperty.call(patchClearCall.body, 'due_at'), true);
  assert.equal(patchClearCall.body.due_at, null);
  const refreshedDayItem = ws.items.find((t) => t.id === 't_day');
  assert.equal(refreshedDayItem.dueAt, '');
  assert.equal(refreshedDayItem.dueDate, '');
  assert.equal(ws.hasDueValue(refreshedDayItem), false);

  // Rescheduling timedItem to picked date preserves local clock time
  const pickedDate = new Date(2026, 11, 20, 0, 0, 0, 0);
  const timedTarget = computeTodoRescheduleForDate(pickedDate, timedItem.dueAt);
  assert.ok(timedTarget.at);
  assert.equal(timedTarget.day, '');
  const prevParsed = new Date(Date.parse(timedItem.dueAt));
  const nextParsed = new Date(Date.parse(timedTarget.at));
  assert.equal(nextParsed.getFullYear(), 2026);
  assert.equal(nextParsed.getMonth(), 11);
  assert.equal(nextParsed.getDate(), 20);
  assert.equal(nextParsed.getHours(), prevParsed.getHours());
  assert.equal(nextParsed.getMinutes(), prevParsed.getMinutes());
  ws.close();
});

test('TodoWorkspace batch delete holds rows for Undo, restores on release, and reports partial failures cleanly', async () => {
  const todos = [
    makeTodoRow('d_1', { due_date: '2026-12-06' }),
    makeTodoRow('d_2', { due_date: '2026-12-06' }),
    makeTodoRow('d_3', { due_date: '2026-12-07' })
  ];
  const boardDue = {
    groups: [
      { key: 'due_today', total_count: 2, visible_count: 2, todo_ids: ['d_1', 'd_2'] },
      { key: 'later', total_count: 1, visible_count: 1, todo_ids: ['d_3'] }
    ]
  };
  const harness = makeWorkspaceHarness(todos, { boardDue, failDeleteIds: ['d_2'] });
  const ws = new TodoWorkspace();
  await ws.open(harness.client, undefined, true);
  ws.setGroupBy('due');

  const d1 = ws.items.find((t) => t.id === 'd_1');
  const d2 = ws.items.find((t) => t.id === 'd_2');
  const d3 = ws.items.find((t) => t.id === 'd_3');

  // Stage delete (Undo hold): items disappear from scopedItems with 0 DELETE requests yet
  ws.holdBatchDelete([d1, d2]);
  assert.deepEqual(ws.scopedItems().map((t) => t.id), ['d_3']);
  assert.equal(harness.state.calls.filter((c) => c.method === 'DELETE').length, 0);

  // Undo restores held items cleanly
  ws.releaseBatchDelete([d1, d2]);
  assert.deepEqual(ws.scopedItems().map((t) => t.id), ['d_1', 'd_2', 'd_3']);

  // Commit with partial failure (d_1 succeeds, d_2 fails): failed d_2 returns visible, boardDue decrements d_1
  ws.holdBatchDelete([d1, d2]);
  const outcome = await ws.commitBatchDelete([d1, d2]);
  assert.equal(outcome.deleted, 1);
  assert.equal(outcome.failed, 1);
  assert.equal(outcome.aborted, false);
  assert.equal(outcome.lastError, 'permission_denied');
  assert.deepEqual(ws.scopedItems().map((t) => t.id), ['d_2', 'd_3']);
  assert.deepEqual(
    harness.state.calls.filter((c) => c.method === 'DELETE').map((c) => c.path),
    ['/api/v1/todos/d_1?manager=work', '/api/v1/todos/d_2?manager=work']
  );
  const dueSecs = ws.sections();
  assert.deepEqual(
    dueSecs.map((s) => [s.key, s.displayCount, s.rows.map((g) => g.lead.id)]),
    [
      ['due_today', 1, ['d_2']],
      ['later', 1, ['d_3']]
    ]
  );
  ws.close();
});

test('TodoWorkspace rescheduleById restores previous due_at and cleared due dates after upsert/refresh replaces item instances', async () => {
  const todos = [
    makeTodoRow('r_timed', { due_at: '2026-12-08T15:30:00.000Z' }),
    makeTodoRow('r_undated', {})
  ];
  const harness = makeWorkspaceHarness(todos);
  const ws = new TodoWorkspace();
  await ws.open(harness.client, undefined, true);

  const originalTimed = ws.items.find((t) => t.id === 'r_timed');
  const originalUndated = ws.items.find((t) => t.id === 'r_undated');
  const prevTimed = { at: originalTimed.dueAt, day: originalTimed.dueDate, clear: false };
  const prevUndated = { at: originalUndated.dueAt, day: originalUndated.dueDate, clear: true };

  // Reschedule both items; upsert inside reschedule() replaces the TodoWorkspaceItem instances in ws.items.
  assert.equal(await ws.reschedule(originalTimed, { at: '', day: '', clear: true }), true);
  assert.equal(await ws.reschedule(originalUndated, { at: '', day: '2026-12-12' }), true);
  assert.notStrictEqual(ws.findLiveItem('r_timed', 'work'), originalTimed);

  // Trigger full refresh() which replaces all items again before Undo runs.
  await ws.refresh();

  // Calling reschedule(staleRef, ...) fails canMove() because staleRef !== live instance in ws.items,
  // whereas rescheduleById resolves the live instance and restores exact prior due dates!
  assert.equal(await ws.reschedule(originalTimed, prevTimed, true), false);
  assert.equal(await ws.rescheduleById('r_timed', 'work', prevTimed, true), true);
  assert.equal(await ws.rescheduleById('r_undated', 'work', prevUndated, true), true);

  const restoredTimed = ws.findLiveItem('r_timed', 'work');
  const restoredUndated = ws.findLiveItem('r_undated', 'work');
  assert.equal(Date.parse(restoredTimed.dueAt), Date.parse('2026-12-08T15:30:00.000Z'));
  assert.equal(restoredTimed.dueDate, '');
  assert.equal(restoredUndated.dueAt, '');
  assert.equal(restoredUndated.dueDate, '');
  ws.close();
});

test('TodoWorkspace detached batch delete flushes cleanly after close and aborts on generation/scope/profile change', async () => {
  const todos = [
    makeTodoRow('x_1', { due_date: '2026-12-06' }),
    makeTodoRow('x_2', { due_date: '2026-12-07' })
  ];
  const harness = makeWorkspaceHarness(todos);
  const ws = new TodoWorkspace();
  await ws.open(harness.client, undefined, true);

  // Captured owner survives ws.close() (simulating aboutToDisappear flushing confirmed deletes).
  const owner = ws.captureBatchOwner();
  assert.ok(owner);
  ws.close();
  assert.equal(ws.active, false);

  const flushed = await TodoWorkspace.commitDetachedBatchDelete(owner, [
    { id: 'x_1', manager: 'work' }
  ]);
  assert.equal(flushed.deleted, 1);
  assert.equal(flushed.failed, 0);
  assert.equal(flushed.aborted, false);
  assert.deepEqual(harness.state.todos.map((t) => t.id), ['x_2']);

  // Once connectionGeneration, scope, or profile.id changes, detached delete MUST abort before sending DELETE.
  harness.state.generation = 2;
  assert.equal(TodoWorkspace.ownsDetachedOwner(owner), false);
  const abortedOnGen = await TodoWorkspace.commitDetachedBatchDelete(owner, [
    { id: 'x_2', manager: 'work' }
  ]);
  assert.equal(abortedOnGen.aborted, true);
  assert.equal(abortedOnGen.deleted, 0);
  assert.deepEqual(harness.state.todos.map((t) => t.id), ['x_2']);

  harness.state.generation = 1;
  harness.client.profile.id = 'profile-2';
  assert.equal(TodoWorkspace.ownsDetachedOwner(owner), false);
  const abortedOnProfile = await TodoWorkspace.commitDetachedBatchDelete(owner, [
    { id: 'x_2', manager: 'work' }
  ]);
  assert.equal(abortedOnProfile.aborted, true);
  assert.equal(abortedOnProfile.deleted, 0);
  assert.deepEqual(harness.state.todos.map((t) => t.id), ['x_2']);

  harness.client.profile.id = 'profile-1';
  harness.state.scope = 'hub:other';
  assert.equal(TodoWorkspace.ownsDetachedOwner(owner), false);
});

// ── 3. BatchSelection State Transitions, Eligibility & Summary Math ──────────

test('BatchSelection exposes canDelete, canClearDue, date preservation, clear target, and outcome summary', () => {
  // Keep legacy computeTodoRescheduleDue contract intact
  const base = new Date(2026, 11, 6, 10, 0, 0, 0);
  assert.deepEqual(computeTodoRescheduleDue('today', base), { at: '', day: '2026-12-06' });
  assert.deepEqual(computeTodoRescheduleDue('tomorrow', base), { at: '', day: '2026-12-07' });
  assert.deepEqual(computeTodoRescheduleDue('next_week', base), { at: '', day: '2026-12-13' });
  assert.equal(formatLocalDayKey(base), '2026-12-06');

  assert.deepEqual(computeTodoClearDue(), { at: '', day: '', clear: true });
  assert.deepEqual(
    computeTodoRescheduleForDate(new Date(2026, 11, 15), ''),
    { at: '', day: '2026-12-15' }
  );
  const timedIso = new Date(2026, 11, 6, 14, 45, 0, 0).toISOString();
  const shiftedPreset = computeTodoRescheduleDueForItem('tomorrow', timedIso, base);
  assert.equal(shiftedPreset.day, '');
  assert.equal(new Date(Date.parse(shiftedPreset.at)).getDate(), 7);
  assert.equal(new Date(Date.parse(shiftedPreset.at)).getHours(), 14);
  assert.equal(new Date(Date.parse(shiftedPreset.at)).getMinutes(), 45);

  // Eligibility: todos with and without due dates
  const meta = [
    { id: 'a', done: false, hasDue: false, canReschedule: true, canClearDue: false, canDelete: true, canHandoff: true },
    { id: 'b', done: false, hasDue: true, canReschedule: true, canClearDue: true, canDelete: true, canHandoff: true },
    { id: 'ro', done: false, hasDue: true, canReschedule: false, canClearDue: false, canDelete: false, canHandoff: true }
  ];
  const onlyUndated = computeBatchEligibility('todos', ['a'], meta);
  assert.equal(onlyUndated.canDelete, true);
  assert.equal(onlyUndated.canReschedule, true);
  assert.equal(onlyUndated.canClearDue, false);

  const onlyReadOnly = computeBatchEligibility('todos', ['ro'], meta);
  assert.equal(onlyReadOnly.canDelete, false);
  assert.equal(onlyReadOnly.canReschedule, false);
  assert.equal(onlyReadOnly.canClearDue, false);

  const withDated = computeBatchEligibility('todos', ['a', 'b'], meta);
  assert.equal(withDated.canDelete, true);
  assert.equal(withDated.canClearDue, true);

  // State transitions: enter, shift-toggle, reconcile, clear, selectAll, exit
  const ordered = ['a', 'b', 'c', 'd'];
  let st = createBatchSelectionState();
  assert.equal(st.active, false);
  st = enterBatchSelection('a');
  st = toggleBatchItem(st, 'c', ordered, true);
  assert.deepEqual([...st.selectedIds], ['a', 'b', 'c']);
  st = reconcileBatchSelection(st, ['b', 'c', 'd']);
  assert.deepEqual([...st.selectedIds], ['b', 'c']);
  st = clearBatchItems(st);
  assert.deepEqual([...st.selectedIds], []);
  st = selectAllBatchItems(ordered);
  assert.deepEqual([...st.selectedIds], ['a', 'b', 'c', 'd']);
  st = exitBatchSelection();
  assert.deepEqual(st, { active: false, selectedIds: [], anchorId: '' });

  // Outcome summaries
  assert.deepEqual(summarizeBatchExecution(0, 0), { kind: 'none', total: 0, succeeded: 0, failed: 0 });
  assert.deepEqual(summarizeBatchExecution(3, 0), { kind: 'all_succeeded', total: 3, succeeded: 3, failed: 0 });
  assert.deepEqual(summarizeBatchExecution(2, 1), { kind: 'partial', total: 3, succeeded: 2, failed: 1 });
  assert.deepEqual(summarizeBatchExecution(0, 2), { kind: 'all_failed', total: 2, succeeded: 0, failed: 2 });
});

// ── 4. 4-Locale Parity (`Inactive` + `todo_due_batch.json`) & UI Wiring ───────

test('phone_todo_section_shelved uses Inactive / 暂无进展 / 動きなし across all 4 locales', () => {
  const expected = {
    base: 'Inactive',
    en_US: 'Inactive',
    zh_CN: '暂无进展',
    ja_JP: '動きなし'
  };
  for (const locale of LOCALES) {
    const data = JSON.parse(readFileSync(new URL(`${locale}/element/string.json`, resRoot), 'utf8')).string;
    const entry = data.find((item) => item.name === 'phone_todo_section_shelved');
    assert.ok(entry, `Missing phone_todo_section_shelved in ${locale}/element/string.json`);
    assert.equal(entry.value, expected[locale], `Unexpected translation in ${locale}`);
  }
});

test('todo_due_batch.json passes 4-locale parity, collision, placeholder, and zero-unused-key checks', () => {
  const placeholderSet = (text) => [...text.matchAll(/\{([a-zA-Z0-9_]+)\}/g)].map((m) => m[1]).sort();
  const baseEntries = JSON.parse(readFileSync(new URL('base/element/todo_due_batch.json', resRoot), 'utf8')).string;
  const baseKeys = baseEntries.map((e) => e.name);
  assert.equal(new Set(baseKeys).size, baseKeys.length, 'Duplicate keys in base/todo_due_batch.json');

  for (const locale of LOCALES) {
    const entries = JSON.parse(readFileSync(new URL(`${locale}/element/todo_due_batch.json`, resRoot), 'utf8')).string;
    const keys = entries.map((e) => e.name);
    assert.deepEqual([...keys].sort(), [...baseKeys].sort(), `Locale key mismatch in ${locale}/todo_due_batch.json`);
    for (const entry of entries) {
      assert.ok(entry.value.trim().length > 0, `Empty value for ${entry.name} in ${locale}`);
      const baseMatch = baseEntries.find((b) => b.name === entry.name);
      assert.deepEqual(
        placeholderSet(entry.value),
        placeholderSet(baseMatch.value),
        `Placeholder mismatch for ${entry.name} in ${locale}`
      );
    }

    // Check zero collisions with any other element/*.json in the same locale
    const dir = new URL(`${locale}/element/`, resRoot);
    for (const file of readdirSync(dir)) {
      if (file === 'todo_due_batch.json' || !file.endsWith('.json')) continue;
      const other = JSON.parse(readFileSync(new URL(file, dir), 'utf8')).string || [];
      const collisions = other.filter((e) => baseKeys.includes(e.name)).map((e) => e.name);
      assert.deepEqual(collisions, [], `Key collision between todo_due_batch.json and ${locale}/${file}: ${collisions.join(', ')}`);
    }
  }

  // Zero unused keys across our source files
  const combinedSource = [
    readEts('core/TodoDueBuckets.ts'),
    readEts('core/BatchSelection.ts'),
    readEts('models/TodoWorkspace.ets'),
    readEts('components/TodoWorkspacePage.ets')
  ].join('\n');
  const unused = baseKeys.filter((k) => !combinedSource.includes(`'${k}'`));
  assert.deepEqual(unused, [], `Unused keys in todo_due_batch.json: ${unused.join(', ')}`);
});

test('TodoWorkspacePage wires due group order, overdue danger tint, undated footer, boundary cleanup, batch delete & date picker', () => {
  const page = readEts('components/TodoWorkspacePage.ets');

  // Group selector order: hub (optional), status, due (optional), direction, project, thread
  assert.match(
    page,
    /groupKeys\(\): string\[\] \{[\s\S]*if \(this\.workspace\.hubCounts\) keys\.push\('hub'\);[\s\S]*keys\.push\('status'\);[\s\S]*if \(this\.workspace\.hasDueBuckets\(\)\) keys\.push\('due'\);[\s\S]*keys\.push\('direction', 'project', 'thread'\);/
  );

  // Overdue header title + count tinted with Colors.danger
  assert.match(page, /if \(key==='overdue'\) return Colors\.danger;/);
  assert.match(page, /binding\.value\.key === 'overdue' \? Colors\.danger/);

  // Undated footer computed once per binding sync and rendered conditionally in due mode
  assert.match(page, /this\.dueUndatedTotal = this\.dueMode\(\) && next\.length > 0/);
  assert.match(page, /if \(this\.dueMode\(\) && this\.dueUndatedTotal > 0\)/);
  assert.match(page, /\.id\('todos\.due\.undated_footer'\)/);

  // Boundary timer gated on dueMode + groupBy monitor; profileChanged & aboutToDisappear clean held delete timers & toasts
  assert.match(page, /aboutToDisappear\(\): void \{[\s\S]*this\.clearDueBoundaryTimer\(\);[\s\S]*this\.flushPendingBatchDeletesOnDisappear\(\);/);
  assert.match(page, /profileChanged\(\): void \{[\s\S]*this\.cancelBatchDeleteTimer\(true, true\);[\s\S]*this\.batchSelection = exitBatchSelection\(\);[\s\S]*this\.clearDueBoundaryTimer\(\);/);
  assert.match(page, /!this\.dueMode\(\) \|\| !boundary/);
  assert.match(page, /@Monitor\('workspace\.boardDue', 'workspace\.groupBy', 'visible', 'model\.connected', 'tasksKernelSplitTab'\)/);

  // Live (id, manager) reschedule Undo + ownership checks across dialog/batch operations
  assert.match(page, /rescheduleById\(entry\.id, entry\.manager, entry\.previous, true\)/);
  assert.match(page, /this\.model\.owns\(generation, scope\)/);
  assert.match(page, /selectAllBatchItems\(failedIds\)/);

  // Batch delete action + AlertDialog confirmation + Undo toast
  assert.match(page, /id:\s*'delete'[\s\S]*destructive:\s*true/);
  assert.match(page, /showAlertDialog\(\{[\s\S]*todo_batch_delete_confirm_title/);
  assert.match(page, /todo_batch_deleted_toast/);

  // Reschedule strip includes Today, Tomorrow, Next Week, Pick a Date…, No Due Date
  assert.match(page, /id\('todos\.batch\.reschedule\.pick_date'\)/);
  assert.match(page, /id\('todos\.batch\.reschedule\.no_date'\)/);
  assert.match(page, /showDatePickerDialog\(\{/);
});
