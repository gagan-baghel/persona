import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { testFixture } from './support/test-resources.mjs';
import { native } from './support/device-runtime.mjs';

const stubs = new Map([
  ['w26b:client', 'export class ClientModel {}'],
  ['w26b:repo', 'export function segment(v) { return encodeURIComponent(v); } export class HubRepository {}'],
  ['w26b:transport', `
    export class EndpointConfig { constructor(baseUrl='', hubId='', token='', pin='', managerId='') { Object.assign(this, { baseUrl, hubId, token, pin, managerId }); } }
    export class HttpFailure extends Error {
      constructor(status, code, resultUnknown = false, resultPending = false) {
        super(code || 'request_failed'); this.status = status; this.code = code || 'request_failed';
        this.resultUnknown = resultUnknown; this.resultPending = resultPending;
      }
    }
    export class HubTransport {
      constructor(config) { this.config = config; }
      async request() { throw new Error('transport_must_not_be_used'); }
      async requestBytes() { throw new Error('transport_must_not_be_used'); }
      send() { throw new Error('transport_must_not_be_used'); }
      close() {}
    }
  `],
  ['w26b:local', 'export class LocalStore {}'],
  ['w26b:mutation', 'export class MutationRecord {} export class MutationStore { static shared() { throw new Error("unused"); } }'],
  ['w26b:arkts', 'export const util = { generateRandomUUID: () => "uuid-1", TextDecoder: { create: () => ({ decodeToString: () => "" }) } };'],
  ['w26b:notify', `
    export const notificationManager = {
      SlotType: { SOCIAL_COMMUNICATION: 1 },
      ContentType: { NOTIFICATION_CONTENT_BASIC_TEXT: 0 },
      async isNotificationEnabled() { return true; }
    };
  `],
  ['w26b:ability', `
    export const common = {};
    export const Permissions = {};
    export const abilityAccessCtrl = globalThis.__personaDeviceTest.abilityAccessCtrl;
    export const bundleManager = { BundleFlag: { GET_BUNDLE_INFO_DEFAULT: 0 }, getBundleInfoForSelfSync: () => ({ name: 'persona' }) };
    export const wantAgent = {};
  `]
]);

registerHooks({
  resolve(specifier, context, next) {
    if (specifier === '@kit.CalendarKit') return { url: 'w26b:calendarkit', shortCircuit: true };
    if (specifier === '@kit.AbilityKit') return { url: 'w26b:ability', shortCircuit: true };
    if (specifier === '@kit.NotificationKit') return { url: 'w26b:notify', shortCircuit: true };
    if (specifier === '@kit.ArkTS') return { url: 'w26b:arkts', shortCircuit: true };
    if (specifier === '../platform/HubTransport') return { url: 'w26b:transport', shortCircuit: true };
    if (specifier === '../platform/LocalStore') return { url: 'w26b:local', shortCircuit: true };
    if (specifier === './MutationStore') return { url: 'w26b:mutation', shortCircuit: true };
    if (context.parentURL?.endsWith('/TodoWorkspace.ets')) {
      if (specifier === './ClientModel') return { url: 'w26b:client', shortCircuit: true };
      if (specifier === './HubRepository') return { url: 'w26b:repo', shortCircuit: true };
    }
    if (context.parentURL?.endsWith('.ets') || context.parentURL?.endsWith('.ts')) {
      if (specifier.endsWith('/design/Strings')) return { url: 'w26b:strings', shortCircuit: true };
      if (specifier.startsWith('.')) {
        const tsUrl = new URL(specifier.endsWith('.ts') ? specifier : specifier + '.ts', context.parentURL);
        if (existsSync(tsUrl)) return { url: tsUrl.href, shortCircuit: true };
        const etsUrl = new URL(specifier.endsWith('.ets') ? specifier : specifier + '.ets', context.parentURL);
        if (existsSync(etsUrl)) return { url: etsUrl.href, shortCircuit: true };
      }
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url === 'w26b:strings') return { format: 'module', source: 'export const tr = k => k;', shortCircuit: true };
    if (url === 'w26b:calendarkit') {
      return {
        format: 'module',
        source: 'export const calendarManager = globalThis.__personaDeviceTest.calendarManager;',
        shortCircuit: true
      };
    }
    if (stubs.has(url)) return { format: 'module', source: stubs.get(url), shortCircuit: true };
    if (url.endsWith('.ets') || url.endsWith('.ts')) {
      const source = readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*/g, '').replace(/@Trace\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(source), shortCircuit: true };
    }
    return next(url, context);
  }
});

const labs = await import('../entry/src/main/ets/core/LabsSettings.ts');
const acceptAll = await import('../entry/src/main/ets/core/AcceptVerifications.ts');
const dayCard = await import('../entry/src/main/ets/core/TodoCalendarDayCard.ts');
const subtasksCore = await import('../entry/src/main/ets/core/TodoSubtasks.ts');
const nav = await import('../entry/src/main/ets/core/PhoneSettingsNavigation.ts');
const { TODO_PHONE_SECTIONS, TodoPhoneSections, isTodoCancelled, phoneTodoTitle } = await import('../entry/src/main/ets/models/TodoPhoneSections.ets');
const { TodoWorkspace, TodoWorkspaceItem, normalizeTodoGroupKey } = await import('../entry/src/main/ets/models/TodoWorkspace.ets');
const { DemoRepository } = await import('../entry/src/main/ets/models/DemoRepository.ets');
const { NativeNotifications } = await import('../entry/src/main/ets/platform/NativeNotifications.ets');
const { NativeCalendarEvents } = await import('../entry/src/main/ets/platform/NativeCalendarEvents.ets');
const { ResourceRow } = await import('../entry/src/main/ets/models/Wire.ets');
const { HttpFailure } = await import('w26b:transport');
const createTodoWorkspace = testFixture(TodoWorkspace, (ws) => ws.close());

const etsText = (rel) => readFileSync(new URL('../entry/src/main/ets/' + rel, import.meta.url), 'utf8');

function makeTodoRaw(id, extra = {}) {
  return {
    id,
    title: 'Todo ' + id,
    notes: '',
    manager: 'work',
    created_at: '2026-11-10T10:00:00Z',
    updated_at: '2026-11-10T10:00:00Z',
    agents: [],
    spaces: [],
    ...extra
  };
}

function makeWorkspaceHarness(options = {}) {
  const state = {
    manager: options.manager || 'work',
    group: options.group || 'hub-1',
    generation: 1,
    scope: 'hub-1:' + (options.manager || 'work'),
    connected: true,
    todos: (options.todos || []).map((t) => structuredClone(t)),
    sessions: options.sessions || [],
    machines: options.machines || [],
    conversations: options.conversations || [],
    views: new Map(),
    calls: [],
    todosV2: options.todosV2
  };
  const repo = {
    async call(path, method = 'GET', body = {}) {
      state.calls.push({ path, method, body });
      if (options.request) return options.request({ path, method, body }, state);
      if (path.split('?')[0] === '/api/v1/todos' && method === 'GET') {
        return {
          todos: structuredClone(state.todos),
          counts: options.counts || {
            open: state.todos.filter((t) => !t.done_at).length,
            needs_you: 0,
            in_progress: 0,
            sections: {
              needs_you: 0, can_wait: 0, working: 0, waiting: 0,
              todo: state.todos.filter((t) => !t.done_at).length, just_finished: 0, someday: 0, done: 0
            }
          }
        };
      }
      if (path.split('?')[0] === '/api/v1/todos' && method === 'POST') {
        const item = makeTodoRaw('created-quick', { ...body, created_at: '2026-11-20T09:00:00Z' });
        state.todos.unshift(item);
        return { todo: structuredClone(item) };
      }
      return { ok: true };
    }
  };
  const client = {
    get connected() { return state.connected; },
    demo: false,
    get todosV2() { return state.todosV2; },
    get sessions() { return state.sessions; },
    get machines() { return state.machines; },
    get conversations() { return state.conversations; },
    knowledge: [],
    todos: [],
    profile: { id: state.group, manager: state.manager },
    managers: [],
    features: options.features || ['todo_view', 'todo_seen'],
    scope: () => state.scope,
    connectionGeneration: () => state.generation,
    owns: (g, s) => g === state.generation && s === state.scope,
    operationBlocked: () => false,
    viewRevision: () => 0,
    loadView: async (k) => state.views.get(state.scope + ':' + k) || '',
    saveView: async (k, v) => { state.views.set(state.scope + ':' + k, v); },
    viewFor: async () => client,
    repo: () => repo
  };
  return { client, state };
}

test('#21726: Check and close SOP placement prioritizes 48h shelved BEFORE check, keeps check open, and handles cancelled', () => {
  assert.deepEqual(TODO_PHONE_SECTIONS, ['needs_you', 'working', 'pr', 'other', 'just_done', 'check', 'shelved', 'done']);
  assert.equal(phoneTodoTitle('check'), 'phone_todo_section_check');

  const now = Date.parse('2026-11-20T12:00:00Z');
  const recentMove = '2026-11-20T10:00:00Z';
  const recentSeen = '2026-11-20T11:00:00Z';
  const oldMove = '2026-11-16T08:00:00Z';
  const oldSeen = '2026-11-17T08:00:00Z';
  const directory = new TodoPhoneSections([], now);

  // Unsupervised finished turn, unseen -> just_done
  const unseenFinished = new TodoWorkspaceItem(makeTodoRaw('unseen', {
    updated_at: recentMove,
    ask: { verdict: 'Ready to close', asked_at: recentMove, outcome: 'done' }
  }), 'work');
  assert.equal(directory.place(unseenFinished).section, 'just_done');

  // Unsupervised finished turn, seen recently (<48h) -> check (rule 9a), still open!
  const seenRecentCheck = new TodoWorkspaceItem(makeTodoRaw('check-me', {
    updated_at: recentMove,
    seen_at: recentSeen,
    ask: { verdict: 'Ready to close', asked_at: recentMove, outcome: 'done' }
  }), 'work');
  assert.equal(directory.place(seenRecentCheck).section, 'check');
  assert.equal(seenRecentCheck.isDone(), false);

  // Open concern when seen -> other, NEVER check
  const seenConcern = new TodoWorkspaceItem(makeTodoRaw('open-concern', {
    kind: 'concern',
    updated_at: recentMove,
    seen_at: recentSeen,
    ask: { verdict: 'Finished check', asked_at: recentMove, outcome: 'done' }
  }), 'work');
  assert.equal(directory.place(seenConcern).section, 'other');

  // 48h stale finished & seen task with origin (no future due date) -> shelved BEFORE check!
  const staleFinishedSeen = new TodoWorkspaceItem(makeTodoRaw('stale-seen', {
    origin: 'conv-main',
    updated_at: oldMove,
    seen_at: oldSeen,
    ask: { verdict: 'Finished', asked_at: oldMove, outcome: 'done' }
  }), 'work');
  assert.equal(directory.place(staleFinishedSeen).section, 'shelved');

  // Open PR takes precedence over both shelved and check
  const seenWithPR = new TodoWorkspaceItem(makeTodoRaw('open-pr-seen', {
    origin: 'conv-main',
    updated_at: oldMove,
    seen_at: oldSeen,
    pr_url: 'https://github.com/org/repo/pull/99',
    delivery: { state: 'pr', at: oldMove },
    ask: { verdict: 'PR ready', asked_at: oldMove, outcome: 'done' }
  }), 'work');
  assert.equal(directory.place(seenWithPR).section, 'pr');

  // Accepted review -> done immediately
  const acceptedReview = new TodoWorkspaceItem(makeTodoRaw('accepted', {
    updated_at: recentMove,
    supervision: { state: 'accepted', reviews: [{ verdict: 'accepted', at: recentMove }] }
  }), 'work');
  assert.equal(directory.place(acceptedReview).section, 'done');

  // Cancelled (with cancelled_at even without done_at) -> done + phone_todo_row_cancelled
  const cancelledNoDoneAt = new TodoWorkspaceItem(makeTodoRaw('cancelled-1', {
    origin: 'conv-main',
    updated_at: recentMove,
    cancelled_at: recentMove,
    cancelled_reason: 'Superseded by user'
  }), 'work');
  assert.equal(isTodoCancelled(cancelledNoDoneAt), true);
  assert.equal(directory.place(cancelledNoDoneAt).section, 'done');
  assert.equal(directory.rowContext(cancelledNoDoneAt).statusKey, 'phone_todo_row_cancelled');
});

test('Capabilities, hub default with todosV2=true, opt-out fallback, and direction group key fix', async () => {
  const notif = new NativeNotifications();
  const feats = notif.features(false);
  for (const cap of ['todo_view', 'todo_places', 'todo_timeline', 'todo_asks', 'todo_seen']) {
    assert.ok(feats.includes(cap), `NativeNotifications missing ${cap}`);
  }

  const demo = new DemoRepository();
  for (const cap of ['todo_view', 'todo_places', 'todo_timeline', 'todo_asks', 'todo_seen']) {
    assert.ok(demo.features.includes(cap), `DemoRepository missing ${cap}`);
  }
  const demoTodos = await demo.call('/api/v1/todos?manager=demo', 'GET');
  assert.equal(demoTodos.todos.length, 3);
  assert.ok(demoTodos.counts && typeof demoTodos.counts.open === 'number');

  // Normalize legacy 'directions' group key
  assert.equal(normalizeTodoGroupKey('directions'), 'direction');
  assert.equal(normalizeTodoGroupKey('direction'), 'direction');

  // Default effectiveGroup() is 'hub' when hubCounts is present, regardless of retired todos_v2 boolean
  const dirTodos = [
    makeTodoRaw('t-dir', { effective_direction_id: 'dir-core', effective_direction_name: 'Core Platform' }),
    makeTodoRaw('t-none', {})
  ];
  const modern = makeWorkspaceHarness({ todos: dirTodos });
  const ws = createTodoWorkspace();
  await ws.open(modern.client);
  assert.equal(ws.effectiveGroup(), 'hub');

  // When hubCounts is absent (e.g. N-1 older Hub without counts), 'hub' falls back to 'status'
  const savedCounts = ws.hubCounts;
  ws.hubCounts = null;
  assert.equal(ws.effectiveGroup(), 'status');

  // Grouping by 'direction' (including restored legacy 'directions') buckets by effective_direction_id / uncategorized
  ws.hubCounts = savedCounts;
  ws.setGroupBy('directions');
  assert.equal(ws.effectiveGroup(), 'direction');
  const sections = ws.sections();
  assert.deepEqual(sections.map((s) => s.key), ['dir:dir-core', 'uncategorized']);
  assert.equal(sections[0].title, 'Core Platform');
  assert.equal(sections[1].title, 'todo_direction_uncategorized');
});

test('LabsSettings: six task preferences, manager scoping and Labs reminders', async () => {
  assert.deepEqual(labs.managerHeader('work'), { 'X-Persona-Manager': 'work' });
  assert.equal(labs.isConfigurationConflict(409, ''), true);
  assert.equal(labs.isConfigurationConflict(400, 'configuration_conflict'), true);

  assert.equal(labs.isValidTodosV2QuietHours(''), true);
  assert.equal(labs.isValidTodosV2QuietHours('22:00-08:00'), true);
  assert.equal(labs.isValidTodosV2QuietHours('08:00-08:00'), false);
  assert.equal(labs.isValidTodosV2QuietHours('24:00-08:00'), false);
  assert.deepEqual(labs.parseTodosV2QuietHours('22:30-07:15'), { start: '22:30', end: '07:15' });

  const resolvedPrefs = labs.resolveTodosV2AttentionPrefs({
    todos_v2_auto_seen: 'subtasks',
    todos_v2_pending_review_sla_hours: 12,
    todos_v2_can_wait_sla_hours: 72,
    todos_v2_fold_children: false,
    todos_v2_quiet_hours: '23:00-07:00',
    todos_v2_digest_window_minutes: 60
  });
  assert.deepEqual(resolvedPrefs, {
    todos_v2_auto_seen: 'subtasks',
    todos_v2_pending_review_sla_hours: 12,
    todos_v2_can_wait_sla_hours: 72,
    todos_v2_fold_children: false,
    todos_v2_quiet_hours: '23:00-07:00',
    todos_v2_digest_window_minutes: 60
  });

  // DemoRepository exercises /api/v1/assistant preferences, labs_seen, and X-Persona-Manager
  const demo = new DemoRepository();
  const initial = await demo.call('/api/v1/assistant?manager=demo', 'GET', {}, '', undefined, false, undefined, false, undefined, { 'X-Persona-Manager': 'demo' });
  assert.equal('todos_v2' in initial, false, 'retired todos_v2 boolean flag must be omitted under Protocol 2');

  // Wrong manager header fails with 403
  await assert.rejects(
    demo.call('/api/v1/assistant?manager=demo', 'PUT', { todos_v2_fold_children: false }, '', undefined, false, undefined, false, undefined, { 'X-Persona-Manager': 'other' }),
    (err) => err.status === 403
  );

  // Update all 6 SLA attention prefs & labs_seen
  const prefsPatch = labs.buildTodosV2AttentionPatchPayload(resolvedPrefs);
  assert.deepEqual(prefsPatch, resolvedPrefs);
  const updatedPrefs = await demo.call('/api/v1/assistant?manager=demo', 'PUT', prefsPatch, '', undefined, false, undefined, false, undefined, labs.managerHeader('demo'));
  assert.equal(updatedPrefs.todos_v2_auto_seen, 'subtasks');
  assert.equal(updatedPrefs.todos_v2_pending_review_sla_hours, 12);
  assert.equal(updatedPrefs.todos_v2_can_wait_sla_hours, 72);
  assert.equal(updatedPrefs.todos_v2_fold_children, false);
  assert.equal(updatedPrefs.todos_v2_quiet_hours, '23:00-07:00');
  assert.equal(updatedPrefs.todos_v2_digest_window_minutes, 60);

  const seenRes = await demo.call('/api/v1/assistant?manager=demo', 'PUT', labs.buildLabsSeenPayload(['timeline_highlights']), '', undefined, false, undefined, false, undefined, labs.managerHeader('demo'));
  assert.deepEqual(seenRes.labs_seen, ['timeline_highlights']);

  // Verify Settings -> Advanced -> Labs navigation route & search catalog
  assert.ok(nav.phoneSettingsRows(true, 'assistant', true).includes('labs'));
  assert.ok(!nav.phoneSettingsRows(false, 'assistant', true).includes('labs'));
  assert.ok(nav.phoneSettingsSearchCatalog.includes('labs'));
  assert.equal(nav.phoneSettingsLink('labs'), 'labs');
});

test('#21898: AcceptVerifications eligibility, max 50 cap, partial failure feedback, and Demo route contract', async () => {
  assert.equal(acceptAll.ACCEPT_ALL_MIN, 2);
  assert.equal(acceptAll.ACCEPT_ALL_MAX, 50);

  const roundAt = '2026-11-27T09:00:00Z';
  const candidates = [
    { todo: { id: 'v-round', supervision: { state: 'user_check' }, ask: { verdict: 'Ready', asked_at: roundAt, outcome: 'done' } }, asks: 0 },
    { todo: { id: 'v-plain', supervision: { state: 'user_check' } }, asks: 0 },
    { todo: { id: 'v-asks', supervision: { state: 'user_check' } }, asks: 1 },
    { todo: { id: 'v-decide', supervision: { state: 'user_check' }, ask: { verdict: 'Pick one', asked_at: roundAt, outcome: 'decide' } }, asks: 0 },
    { todo: { id: 'v-cannot', supervision: { state: 'user_check' }, ask: { verdict: 'Blocked', asked_at: roundAt, outcome: 'cannot' } }, asks: 0 },
    { todo: { id: 'v-done', done_at: roundAt, supervision: { state: 'user_check' } }, asks: 0 },
    { todo: { id: 'v-pending', supervision: { state: 'pending_review' } }, asks: 0 }
  ];
  const selected = acceptAll.acceptAllItems(candidates);
  assert.deepEqual(selected, [
    { todo_id: 'v-round', asked_at: roundAt },
    { todo_id: 'v-plain' }
  ]);
  assert.equal(acceptAll.isAcceptAllEligibleCount(selected.length), true);
  assert.equal(acceptAll.isAcceptAllEligibleCount(1), false);

  // Max 50 cap enforcement
  const sixty = Array.from({ length: 60 }, (_, i) => ({
    todo: { id: 't-' + i, supervision: { state: 'user_check' } },
    asks: 0
  }));
  assert.equal(acceptAll.acceptAllItems(sixty).length, 50);

  // Reply summary formatting & error keys
  const partialReply = acceptAll.parseAcceptVerificationsReply({
    results: [
      { todo_id: 'a', result: 'accepted' },
      { todo_id: 'b', result: 'skipped', code: 'round_changed' }
    ],
    accepted: 1, handled: 0, skipped: 1, failed: 0
  });
  assert.deepEqual(acceptAll.summarizeAcceptVerificationsReply(partialReply), {
    kind: 'partial',
    messageKey: 'accept_all_partial',
    acceptedCount: 1,
    leftCount: 1,
    detailCode: 'round_changed'
  });
  const allSkippedOwner = acceptAll.parseAcceptVerificationsReply({
    results: [{ todo_id: 'a', result: 'skipped', code: 'owner_approval' }],
    accepted: 0, handled: 0, skipped: 1, failed: 0
  });
  assert.equal(acceptAll.summarizeAcceptVerificationsReply(allSkippedOwner).messageKey, 'accept_all_none');
  assert.equal(acceptAll.acceptVerificationErrorKey(403, 'not_main_conversation'), 'accept_all_not_main');

  // DemoRepository /api/v1/todos/accept-verifications route
  const demo = new DemoRepository();
  await assert.rejects(
    demo.call('/api/v1/todos/accept-verifications?manager=demo', 'POST', acceptAll.buildAcceptVerificationsPayload('not-main', [{ todo_id: 'demo-todo-release' }])),
    (err) => err.status === 403 && err.code === 'not_main_conversation'
  );
  const res = await demo.call('/api/v1/todos/accept-verifications?manager=demo', 'POST', acceptAll.buildAcceptVerificationsPayload(demo.mainId, [
    { todo_id: 'demo-todo-release' },
    { todo_id: 'demo-todo-docs' },
    { todo_id: 'demo-todo-done' },
    { todo_id: 'missing-id' }
  ]));
  assert.equal(res.accepted, 1);
  assert.equal(res.skipped, 1);
  assert.equal(res.handled, 1);
  assert.equal(res.failed, 1);
});

test('#21790: DayCard state transitions, CalendarKit safety guard, 15-min drag snap haptics, and Subtasks (N)', async () => {
  const nov15 = new Date(2026, 10, 15, 14, 30).getTime();
  const nov18 = new Date(2026, 10, 18, 9, 0).getTime();

  // Opening and switching days updates active day IN PLACE without closing
  let card = dayCard.initialDayCardState();
  card = dayCard.openOrSwitchDayCard(card, nov15, 't1');
  assert.equal(card.open, true);
  assert.equal(dayCard.formatIsoDayKey(card.dayMs), '2026-11-15');
  assert.equal(card.focusedItemId, 't1');

  card = dayCard.openDayCardTodoDetail(card, 't1');
  assert.equal(card.detailTodoId, 't1');

  card = dayCard.openOrSwitchDayCard(card, nov18);
  assert.equal(card.open, true, 'DayCard stays open when tapping another day on month grid');
  assert.equal(dayCard.formatIsoDayKey(card.dayMs), '2026-11-18');
  assert.equal(card.detailTodoId, '');

  // Opening an agent from inside DayCard closes the DayCard first
  card = dayCard.openAgentClosingDayCard(card);
  assert.equal(card.open, false);

  // 15-min drag snap detector fires once per boundary transition
  assert.equal(dayCard.didCalendarLandingSnapChange(undefined, undefined, nov15, 540), true);
  assert.equal(dayCard.didCalendarLandingSnapChange(nov15, 540, nov15, 540), false);
  assert.equal(dayCard.didCalendarLandingSnapChange(nov15, 540, nov15, 555), true);
  assert.equal(dayCard.didCalendarLandingSnapChange(nov15, 555, nov18, 555), true);
  assert.equal(dayCard.didCalendarLandingSnapChange(nov15, 540, undefined, undefined), false);

  // CalendarKit safe read-only bridge degrades cleanly on denied permission & runtime errors
  native.reset();
  native.setPermission('ohos.permission.READ_CALENDAR', 'denied');
  assert.deepEqual(await NativeCalendarEvents.readEvents({}, nov15, nov18), []);

  native.setPermission('ohos.permission.READ_CALENDAR', 'granted');
  const origGetManager = native.calendarManager.getCalendarManager;
  native.calendarManager.getCalendarManager = () => ({
    async getAllCalendars() {
      return [{
        id: 1,
        getAccount: () => ({ displayName: 'Work' }),
        async queryEventInstances() {
          return [{
            id: 42,
            title: 'Standup',
            startTime: new Date(2026, 10, 15, 9, 30).getTime(),
            endTime: new Date(2026, 10, 15, 10, 0).getTime(),
            isAllDay: false
          }];
        }
      }];
    }
  });
  const events = await NativeCalendarEvents.readEvents({}, new Date(2026, 10, 15, 0, 0).getTime(), new Date(2026, 10, 16, 0, 0).getTime());
  assert.equal(events.length, 1);
  assert.equal(events[0].title, 'Standup');
  assert.equal(events[0].calendarName, 'Work');
  assert.equal(events[0].isEvent, true);
  assert.equal(dayCard.calendarEventsForDay(events, new Date(2026, 10, 15).getTime()).length, 1);
  assert.equal(dayCard.calendarEventsForDay(events, new Date(2026, 10, 16).getTime()).length, 0);

  native.calendarManager.getCalendarManager = () => { throw new Error('kit unavailable'); };
  assert.deepEqual(await NativeCalendarEvents.readEvents({}, nov15, nov18), []);
  native.calendarManager.getCalendarManager = origGetManager;

  // Subtasks including waiting children
  const subtaskCandidates = [
    { id: 'c1', manager: 'work', title: 'Waiting subtask', partOf: 'p1', doneAt: '', startError: '', working: false, waiting: true, updatedAt: '2026-11-20T09:00:00Z', createdAt: '2026-11-20T08:00:00Z' },
    { id: 'c2', manager: 'work', title: 'Done subtask', partOf: 'p1', doneAt: '2026-11-20T09:00:00Z', startError: '', working: false, waiting: false, updatedAt: '2026-11-20T09:00:00Z', createdAt: '2026-11-20T08:00:00Z' },
    { id: 'todo_od_1', manager: 'work', title: 'Internal on-demand', partOf: 'p1', doneAt: '', startError: '', working: true, waiting: false, updatedAt: '2026-11-20T09:00:00Z', createdAt: '2026-11-20T08:00:00Z' }
  ];
  assert.equal(subtasksCore.selectDirectSubtasks('p1', 'work', subtaskCandidates).map((c) => c.id).join(','), 'c1,c2');
  assert.equal(subtasksCore.rollupSubtasksState('p1', 'work', subtaskCandidates), 'waiting');

  // Workspace createQuick & subtasksFor
  const wsHarness = makeWorkspaceHarness({
    todos: [
      makeTodoRaw('p1', { title: 'Parent' }),
      makeTodoRaw('c1', { title: 'Wait child', part_of: 'p1', wait: { kind: 'date', waiting_on: 'Next Friday' } })
    ]
  });
  const ws = createTodoWorkspace();
  await ws.open(wsHarness.client);
  assert.equal(ws.subtasksFor(ws.items.find((i) => i.id === 'p1')).length, 1);
  assert.equal(ws.state(ws.items.find((i) => i.id === 'p1')), 'waiting');
  assert.equal(ws.hubSection(ws.items.find((i) => i.id === 'p1'), Date.now()), 'waiting');
  const created = await ws.createQuick('Day quick task', '2026-11-18');
  assert.equal(created?.dueDate, '2026-11-18');
});

test('UI architectural guards & 4-locale todos_v2_daycard.json parity (base, en_US, zh_CN, ja_JP)', () => {
  const newUiFiles = ['components/TodoCalendarDayCard.ets', 'components/LabsSettingsPage.ets'];
  for (const rel of newUiFiles) {
    const src = etsText(rel);
    assert.doesNotMatch(src, /#[0-9A-Fa-f]{6,8}\b/, `${rel} contains hardcoded hex literals`);
    assert.match(src, /Tokens\./, `${rel} uses design Tokens`);
    assert.match(src, /Colors\./, `${rel} uses semantic Colors`);
    assert.match(src, /Haptics\./, `${rel} wires Haptics`);
    assert.match(src, /Tokens\.controlBar/, `${rel} enforces >=44vp hit targets`);
  }

  // Never chain two .bindSheet() modifiers on the same ArkUI node in TodoWorkspacePage
  const todoPage = etsText('components/TodoWorkspacePage.ets');
  assert.match(todoPage, /Column\(\)\.width\(0\)\.height\(0\)\s*\.bindSheet\(\$\$this\.dayCardOpen/);
  assert.match(todoPage, /detents:\s*\[SheetSize\.MEDIUM,\s*SheetSize\.LARGE\]/);
  assert.match(todoPage, /enableOutsideInteractive:\s*true/);
  assert.match(todoPage, /calendarViewModeChanged\(\)/);
  assert.match(todoPage, /Haptics\.tick\(\)/);
  assert.match(todoPage, /TodoCalendarDayCard\(/);
  assert.match(todoPage, /todos\.calendar\.month_style\./);
  assert.match(todoPage, /todos\.calendar\.system_events\.toggle/);

  // API 26 menu builder binding: direct parameterized builder call (no arrow wrapper)
  const labsPage = etsText('components/LabsSettingsPage.ets');
  assert.match(labsPage, /\.bindMenu\(this\.pickerMenu\(kind\)\)/);
  assert.doesNotMatch(labsPage, /\.bindMenu\(menuBuilder\)/);

  // DayCard async detail guard reads from full workspace items
  const dayCardPage = etsText('components/TodoCalendarDayCard.ets');
  assert.match(dayCardPage, /detailOpenSeq/);
  assert.match(dayCardPage, /this\.workspace\.items\.find/);

  // Accept all button wired in AssistantCards and AssistantBriefCard
  assert.match(etsText('components/AssistantCards.ets'), /tray-accept-all/);
  assert.match(etsText('components/AssistantBriefCard.ets'), /assistant\.brief\.accept_all/);

  // 4-locale parity & zero collisions with string.json
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const stringJsonKeys = new Set(
    JSON.parse(readFileSync(new URL('../entry/src/main/resources/base/element/string.json', import.meta.url), 'utf8')).string.map((s) => s.name)
  );
  const keyMaps = new Map();
  for (const loc of locales) {
    const entries = JSON.parse(readFileSync(new URL(`../entry/src/main/resources/${loc}/element/todos_v2_daycard.json`, import.meta.url), 'utf8')).string;
    assert.ok(Array.isArray(entries) && entries.length === 68, `${loc} unexpected entry count`);
    const map = new Map();
    for (const e of entries) {
      assert.ok(e.name && typeof e.value === 'string' && e.value.length > 0, `${loc} invalid entry ${e.name}`);
      assert.equal(map.has(e.name), false, `${loc} duplicate key ${e.name}`);
      assert.equal(stringJsonKeys.has(e.name), false, `${loc} collides with string.json: ${e.name}`);
      map.set(e.name, e.value);
    }
    assert.ok(map.has('todo_state_waiting'), `${loc} missing todo_state_waiting`);
    keyMaps.set(loc, map);
  }
  const baseKeys = [...keyMaps.get('base').keys()];
  for (const loc of ['en_US', 'zh_CN', 'ja_JP']) {
    assert.deepEqual([...keyMaps.get(loc).keys()], baseKeys, `${loc} key mismatch vs base`);
  }
});
