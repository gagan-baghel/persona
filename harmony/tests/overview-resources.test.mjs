import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';

registerHooks({
  resolve(specifier, context, nextResolve) {
    if ((specifier.startsWith('./') || specifier.startsWith('../')) && !/\.[a-zA-Z0-9]+$/.test(specifier) && context.parentURL) {
      for (const ext of ['.ts', '.ets']) {
        const candidate = new URL(specifier + ext, context.parentURL);
        if (existsSync(candidate)) {
          return { url: candidate.href, shortCircuit: true };
        }
      }
    }
    return nextResolve(specifier, context);
  },
  load(url, context, nextLoad) {
    if (url.endsWith('.ets')) {
      const raw = readFileSync(new URL(url), 'utf8')
        .replace(/@ObservedV2\s*/g, '')
        .replace(/@Trace\s+/g, '');
      return {
        format: 'module',
        shortCircuit: true,
        source: stripTypeScriptTypes(raw)
      };
    }
    return nextLoad(url, context);
  }
});

const sidebarNav = await import('../entry/src/main/ets/core/SidebarNavigation.ts');
const tokenUsage = await import('../entry/src/main/ets/core/TokenUsage.ts');
const resourcesCore = await import('../entry/src/main/ets/core/ResourcesCore.ts');
const overviewCore = await import('../entry/src/main/ets/core/OverviewCore.ts');

const ETS_ROOT = new URL('../entry/src/main/ets/', import.meta.url);
const RES_ROOT = new URL('../entry/src/main/resources/', import.meta.url);

function readEts(relPath) {
  return readFileSync(new URL(relPath, ETS_ROOT), 'utf8');
}

function readJson(relPath) {
  return JSON.parse(readFileSync(new URL(relPath, RES_ROOT), 'utf8'));
}

function extractPlaceholders(str) {
  return (str.match(/\{[a-zA-Z0-9_]+\}/g) || []).sort();
}

test('SidebarNavigation: overview and resources canonical keys, aliases, validation, and deduplication', () => {
  assert.equal(sidebarNav.DEFAULT_HARMONY_SIDEBAR_KEYS[0], 'home');
  assert.equal(sidebarNav.DEFAULT_HARMONY_SIDEBAR_KEYS.includes('machines'), true);
  assert.equal(sidebarNav.DEFAULT_HARMONY_SIDEBAR_KEYS.includes('overview'), false);
  assert.equal(sidebarNav.DEFAULT_HARMONY_SIDEBAR_KEYS.includes('resources'), false);
  assert.equal(sidebarNav.DEFAULT_HARMONY_SIDEBAR_KEYS.includes('devices'), false);
  assert.equal(sidebarNav.DEFAULT_HARMONY_SIDEBAR_KEYS.includes('token_usage'), false);
  assert.equal(sidebarNav.DEFAULT_HARMONY_SIDEBAR_KEYS.includes('notifications'), false);

  assert.equal(sidebarNav.TOP_SIDEBAR_KEYS.has('home'), true);
  assert.equal(sidebarNav.TOP_SIDEBAR_KEYS.has('overview'), true);
  assert.equal(sidebarNav.TOP_SIDEBAR_KEYS.has('inbox'), true);
  assert.equal(sidebarNav.TOP_SIDEBAR_KEYS.has('todos'), true);

  // Server navigation.go pattern parity: every default Harmony sidebar key must be wire-valid
  for (const k of sidebarNav.DEFAULT_HARMONY_SIDEBAR_KEYS) {
    assert.equal(sidebarNav.isValidNavigationPageKey(k), true, `invalid key: ${k}`);
  }

  // Cross-client canonical wire keys (Web `'home'` = Overview, Main Chat = `''`/`'persona'`, `'machines'` = Resources)
  assert.equal(sidebarNav.canonicalSidebarPageKey('persona'), 'persona');
  assert.equal(sidebarNav.canonicalSidebarPageKey('todo'), 'todos');
  assert.equal(sidebarNav.canonicalSidebarPageKey('home'), 'home');
  assert.equal(sidebarNav.canonicalSidebarPageKey('overview'), 'home');
  assert.equal(sidebarNav.canonicalSidebarPageKey('machines'), 'machines');
  assert.equal(sidebarNav.canonicalSidebarPageKey('resources'), 'machines');
  assert.equal(sidebarNav.canonicalSidebarPageKey('devices'), 'machines');
  assert.equal(sidebarNav.canonicalSidebarPageKey('token_usage'), 'machines');

  assert.equal(sidebarNav.harmonySpaceForPageKey(''), 'persona');
  assert.equal(sidebarNav.harmonySpaceForPageKey('persona'), 'persona');
  assert.equal(sidebarNav.harmonySpaceForPageKey('home'), 'overview');
  assert.equal(sidebarNav.harmonySpaceForPageKey('overview'), 'overview');
  assert.equal(sidebarNav.harmonySpaceForPageKey('todos'), 'todo');
  assert.equal(sidebarNav.harmonySpaceForPageKey('machines'), 'resources');
  assert.equal(sidebarNav.harmonySpaceForPageKey('resources'), 'resources');
  assert.equal(sidebarNav.harmonySpaceForPageKey('devices'), 'resources');
  assert.equal(sidebarNav.harmonySpaceForPageKey('token_usage'), 'resources');

  assert.deepEqual(
    sidebarNav.normalizeNavigationOrderList(['overview', 'machines', 'devices', 'resources', 'home', 'inbox']),
    ['home', 'machines', 'inbox']
  );

  // Legacy token_usage in Hub order upgrades cleanly to `'machines'` when reading pages
  const upgraded = sidebarNav.readSidebarPages({
    order: ['home', 'token_usage', 'inbox'],
    shown: ['home'],
    hidden: ['machines']
  });
  assert.deepEqual(upgraded.order, ['home', 'machines', 'inbox']);
  assert.deepEqual(upgraded.hidden, ['machines']);

  // Hub order/hidden using Web/iOS `'home'` & `'machines'` aligns cleanly with Harmony `'overview'` & `'resources'`
  // without duplicates and inserts unmentioned defaults (`todos`) immediately before `'machines'`.
  const arranged = sidebarNav.arrangeHarmonyNavigationPages(
    ['overview', 'inbox', 'todo', 'resources', 'settings'],
    { order: ['machines', 'home', 'inbox'], shown: [], hidden: ['machines', 'settings'] },
    new Set()
  );
  assert.deepEqual(arranged.shownSpaces, ['todo', 'overview', 'inbox', 'settings']);
  assert.deepEqual(arranged.hiddenSpaces, ['resources']);

  // Hiding Web `'home'` (Overview) hides `'overview'` on Harmony without touching Main Chat `'persona'`
  const hiddenOverview = sidebarNav.arrangeHarmonyNavigationPages(
    ['overview', 'inbox', 'settings'],
    { order: ['home', 'inbox'], shown: [], hidden: ['home'] },
    new Set()
  );
  assert.deepEqual(hiddenOverview.shownSpaces, ['inbox', 'settings']);
  assert.deepEqual(hiddenOverview.hiddenSpaces, ['overview']);

  // Alias deduplication when legacy `'devices'`, `'resources'`, and `'machines'` coexist
  const deduped = sidebarNav.arrangeHarmonyNavigationPages(
    ['overview', 'resources', 'devices', 'settings'],
    { order: ['machines', 'devices', 'overview'], shown: [], hidden: [] },
    new Set(['devices'])
  );
  assert.deepEqual(deduped.shownSpaces, ['overview', 'settings']);
  assert.deepEqual(deduped.hiddenSpaces, ['resources']);

  // Start page visibility checks resolve across aliases and respect demoMode override
  assert.equal(
    sidebarNav.isCanonicalPageHidden('resources', { order: [], shown: [], hidden: ['machines'] }, new Set(), false),
    true
  );
  assert.equal(
    sidebarNav.isCanonicalPageHidden('home', { order: [], shown: [], hidden: ['overview'] }, new Set(), false),
    true
  );
  assert.equal(
    sidebarNav.isCanonicalPageHidden('resources', { order: [], shown: [], hidden: ['machines'] }, new Set(), true),
    false
  );

  // NavigationOrderSheet deduplicates canonical keys cleanly and selects '' for Main Chat vs 'home' for Overview
  const navSheetSrc = readEts('components/NavigationOrderSheet.ets');
  assert.match(navSheetSrc, /normalizeNavigationOrderList/);
  assert.match(navSheetSrc, /const out:\s*string\[\]\s*=\s*\[''\]/);
});

test('OverviewCore: greeting, core-weighted computers summary, CPU sparkline, and exception ranking', () => {
  assert.equal(overviewCore.greetingPeriodForHour(7), 'morning');
  assert.equal(overviewCore.greetingPeriodForHour(12), 'afternoon');
  assert.equal(overviewCore.greetingPeriodForHour(17), 'afternoon');
  assert.equal(overviewCore.greetingPeriodForHour(18), 'evening');

  const parsedMachines = resourcesCore.parseMetricsMachines({
    cards: [
      { id: 'mac-a', name: 'Studio A', online: true, cpu: { percent: 25, cores: 16 }, memory: { used: 32, total: 64 }, usage: { today: 50000 } },
      { id: 'mac-b', name: 'Node B', online: true, cpu: { percent: 95, cores: 4 }, memory: { used: 14, total: 16 }, usage: { today: 20000 } },
      { id: 'mac-c', name: 'Node C', online: true, cpu: { percent: 80, cores: 4 }, memory: { used: 8, total: 32 }, usage: { today: 10000 } },
      { id: 'mac-d', name: 'Offline Box', online: false, cpu: { percent: 0, cores: 8 }, memory: { used: 0, total: 32 }, usage: { today: 0 } }
    ]
  });
  const trend = overviewCore.normalizeCpuTrendSamples({
    points: [
      { cpu: { percent: 20 } },
      { cpu_percent: 50 },
      { cpu: 120 }
    ]
  });
  assert.deepEqual(trend, [0.2, 0.5, 1]);

  // Core-weighted fleet trend aggregation across multiple owners/lengths
  const weighted = overviewCore.aggregateFleetCpuTrend([
    { cores: 16, samples: [0.2, 0.4] },
    { cores: 8, samples: [0.5, 0.8, 1.0] }
  ]);
  assert.equal(weighted.length, 3);
  assert.ok(Math.abs(weighted[0] - 0.5) < 0.001);
  // Last bucket: (0.4*16 + 1.0*8) / 24 = 14.4 / 24 = 0.6
  assert.ok(Math.abs(weighted[2] - 0.6) < 0.001);

  const summary = overviewCore.buildOverviewComputersSummary(parsedMachines, trend);
  assert.equal(summary.fleet.totalCount, 4);
  assert.equal(summary.fleet.onlineCount, 3);
  assert.equal(summary.fleet.offlineCount, 1);
  assert.equal(summary.fleet.criticalCount, 1);
  assert.equal(summary.fleet.busyCount, 2);
  assert.equal(summary.fleet.anyCritical, true);
  // Core-weighted CPU: (25*16 + 95*4 + 80*4) / 24 = 1100 / 24 = 45.833...
  assert.ok(Math.abs(summary.fleet.cpuPercent - (1100 / 24)) < 0.01);
  // Memory bytes: (32 + 14 + 8) / (64 + 16 + 32) = 54 / 112 = 48.21%
  assert.ok(Math.abs(summary.fleet.memoryPercent - (5400 / 112)) < 0.01);
  // Exceptions sorted critical > warning > offline, preview capped at 2
  assert.deepEqual(summary.previewExceptions.map((e) => `${e.id}:${e.kind}`), ['mac-b:critical', 'mac-c:warning']);
  assert.deepEqual(summary.fleet.exceptions.map((e) => e.id), ['mac-b', 'mac-c', 'mac-d']);
});

test('OverviewCore & TokenUsage: pace-based Today tokens tile falls back cleanly without false comparisons', () => {
  // With pace from GET /api/v1/usage/hours?days=1
  const hoursWithPace = tokenUsage.parseUsageHoursResponse({
    stored: true,
    hours: [{ t: 1000, date: '2026-12-06', hour: 9, in: 100, out: 50 }],
    pace: {
      today: 120000,
      usual_by_now: 100000,
      usual_day: 240000,
      projected: 288000,
      days: 14,
      usual_hours: [10000, 15000]
    }
  });
  const fromPace = tokenUsage.evaluateResourcesTodaySummary(hoursWithPace, 999);
  assert.equal(fromPace.source, 'pace');
  assert.equal(fromPace.todayTokens, 120000);
  assert.equal(fromPace.aheadPercent, 20);

  // Without pace (older hub): sums latest day in hours, leaves aheadPercent = null (no misleading avg delta!)
  const hoursNoPace = tokenUsage.parseUsageHoursResponse({
    stored: true,
    hours: [
      { t: 100, date: '2026-12-05', hour: 23, in: 9000, out: 1000 },
      { t: 200, date: '2026-12-06', hour: 8, in: 3000, out: 1000 },
      { t: 300, date: '2026-12-06', hour: 9, in: 2000, out: 500 }
    ]
  });
  const fromHours = tokenUsage.evaluateResourcesTodaySummary(hoursNoPace, 999);
  assert.equal(fromHours.source, 'hours');
  assert.equal(fromHours.todayTokens, 6500);
  assert.equal(fromHours.aheadPercent, null);

  // SQLite / non-Postgres Hubs omit stored=true (stored=false) yet still return live hours + pace
  const sqliteNonPostgresHours = tokenUsage.parseUsageHoursResponse({
    stored: false,
    hours: [{ t: 1000, date: '2026-12-06', hour: 9, in: 300, out: 100 }],
    pace: {
      today: 90000,
      usual_by_now: 100000,
      usual_day: 200000,
      projected: 180000,
      days: 7,
      usual_hours: [10000, 12000]
    }
  });
  const fromSqlite = tokenUsage.evaluateResourcesTodaySummary(sqliteNonPostgresHours, 500);
  assert.equal(fromSqlite.source, 'pace');
  assert.equal(fromSqlite.todayTokens, 90000);
  assert.equal(fromSqlite.aheadPercent, -10);

  // Machine cards fallback when hours unavailable
  const fromMachines = tokenUsage.evaluateResourcesTodaySummary(null, 80000);
  assert.equal(fromMachines.source, 'machines');
  assert.equal(fromMachines.todayTokens, 80000);
  assert.equal(fromMachines.aheadPercent, null);

  // Today cumulative curve & normalized sparkline (works cleanly when stored is false too)
  const curve = tokenUsage.buildResourcesTodayCurve(hoursWithPace);
  assert.ok(curve);
  assert.equal(curve.cumulative.length, 10);
  assert.equal(curve.cumulative[9], 150);
  assert.equal(curve.sparkline.length, 10);
  assert.equal(curve.usualSparkline.length, 24);
  assert.ok(curve.sparkline[9] >= 0 && curve.sparkline[9] <= 1);
  assert.ok(tokenUsage.buildResourcesTodayCurve(sqliteNonPostgresHours));
});

test('OverviewCore: KB stats, Needs You, read-only Today schedule timeline, and Digest/Attention fallbacks', () => {
  const kbStats = overviewCore.parseKBStatsResponse({
    entries: { docs: 12, meetings: 4, people: 4, total: 20 },
    disk: { bytes: 409600 },
    search_index: { ready: true, updated_at: '2026-12-06T08:00:00Z' }
  });
  assert.equal(kbStats.available, true);
  assert.equal(kbStats.total, 20);
  assert.equal(kbStats.indexReady, true);
  assert.equal(kbStats.segments.length, 3);

  const kbFallback = overviewCore.buildFallbackKnowledgeSummary({ docs: 5, people: 3 });
  assert.equal(kbFallback.available, true);
  assert.equal(kbFallback.fromStatsEndpoint, false);
  assert.equal(kbFallback.total, 8);
  assert.equal(overviewCore.isOverviewEndpointUnsupportedStatus(404), true);
  assert.equal(overviewCore.isOverviewEndpointUnsupportedStatus(405), true);
  assert.equal(overviewCore.isOverviewEndpointUnsupportedStatus(500), false);

  // Needs You excludes resolved & displayOnly interactions and non-waiting normal todos
  const needsYou = overviewCore.buildOverviewNeedsYouItems(
    [
      { id: 'i1', title: 'Approve bash', subtitle: 'Mac', kind: 'permission', status: 'pending', machineId: 'm1', sessionId: 's1', urgent: false, displayOnly: false, updatedAtMs: 10 },
      { id: 'i2', title: 'Mirror card', subtitle: '', kind: 'notice', status: 'pending', machineId: 'm1', sessionId: 's1', urgent: false, displayOnly: true, updatedAtMs: 20 },
      { id: 'i3', title: 'Old resolved', subtitle: '', kind: 'question', status: 'resolved', machineId: 'm1', sessionId: 's1', urgent: true, displayOnly: false, updatedAtMs: 30 }
    ],
    [
      { id: 't1', title: 'Review RFC', subtitle: '', status: 'waiting_user', needsYou: true, dueAtMs: null, allDay: false, updatedAtMs: 15, urgent: true },
      { id: 't2', title: 'Normal task', subtitle: '', status: 'open', needsYou: false, dueAtMs: null, allDay: false, updatedAtMs: 50, urgent: false }
    ]
  );
  assert.deepEqual(needsYou.map((x) => x.id), ['todo:t1', 'inter:i1']);

  // Schedule + Now divider ordering
  const now = new Date('2026-12-06T12:00:00Z').getTime();
  const cal = overviewCore.buildOverviewScheduleAndCalendar(
    [
      { id: 'm1', title: 'Morning Standup', location: 'VC', startMs: now - 2 * 3600_000, endMs: now - 3600_000, allDay: false },
      { id: 'm2', title: 'Afternoon Design', location: 'Room 2', startMs: now + 3600_000, endMs: now + 7200_000, allDay: false }
    ],
    [
      { id: 't3', title: 'Release check', subtitle: '', status: 'open', needsYou: false, dueAtMs: now + 5400_000, allDay: false, updatedAtMs: now, urgent: false }
    ],
    [
      { id: 'r1', title: 'Hourly sync', enabled: true, nextRunAtMs: now + 1800_000 },
      { id: 'r2', title: 'Disabled routine', enabled: false, nextRunAtMs: now + 600_000 }
    ],
    now
  );
  assert.equal(cal.clearSchedule, false);
  assert.equal(cal.nextEvent?.title, 'Afternoon Design');
  assert.equal(cal.nowDividerIndex, 1);
  assert.deepEqual(
    cal.timelineItems.map((i) => i.title),
    ['Morning Standup', 'Hourly sync', 'Afternoon Design', 'Release check']
  );

  // Optional Digest & Attention metrics parsers against canonical Go server JSON shapes (`overview_digest.go`, `attention_metrics.go`)
  assert.equal(overviewCore.parseOverviewDigestResponse({}), null);
  assert.equal(overviewCore.parseAttentionMetricsResponse({}), null);

  const goDigest = overviewCore.parseOverviewDigestResponse({
    generated_at: '2026-12-06T09:05:00Z',
    axis: 'direction',
    totals: {
      items: 8,
      open: 5,
      waiting_on_owner: 2,
      acceptance_pending: 1,
      top_n: 2,
      clusters: 1
    },
    top_n: [
      {
        id: 't-101',
        kind: 'ask',
        title: 'Approve staging cutover',
        cluster_key: 'infra',
        cluster_label: 'Infrastructure',
        score: 940,
        reasons: [
          { code: 'owner_decision_waiting_age', params: { age_seconds: 5400 } },
          { code: 'blocks_children', params: { children: 3 } },
          { code: 'future_unmapped_code', params: { level: 'beta' } }
        ],
        board_bucket: 'needs_you',
        lifecycle_state: 'active',
        blocked_children: 3,
        due_at: '2026-12-06T12:00:00Z',
        observed_at: '2026-12-06T09:00:00Z',
        deep_link: { todo_id: 'td-101', session_id: 'sess-101' }
      },
      {
        id: 'tsk-202',
        kind: 'task',
        title: 'Nightly KB compaction',
        cluster_key: 'maintenance',
        cluster_label: 'Maintenance',
        score: 610,
        reasons: [{ code: 'deterministic_backoff', params: { fails: 4 } }],
        deep_link: { task_id: 'task-202' }
      }
    ],
    clusters: [{ key: 'infra', label: 'Infrastructure', count: 5, open_count: 4, needs_you_count: 2 }]
  });
  assert.ok(goDigest);
  assert.equal(goDigest.axis, 'direction');
  assert.equal(goDigest.total, 5);
  assert.equal(goDigest.totals.waitingOnOwner, 2);
  assert.equal(goDigest.items.length, 2);
  assert.equal(goDigest.items[0].clusterLabel, 'Infrastructure');
  assert.equal(goDigest.items[0].blockedChildren, 3);
  assert.equal(goDigest.items[0].todoId, 'td-101');
  assert.equal(goDigest.items[0].sessionId, 'sess-101');
  // Unknown structured reason code ignored cleanly per digest.go contract
  assert.equal(goDigest.items[0].reasons.length, 2);
  assert.equal(goDigest.items[0].reasons[0].code, 'owner_decision_waiting_age');
  assert.equal(goDigest.items[0].reasons[0].durationValue, 1);
  assert.equal(goDigest.items[0].reasons[0].durationUnit, 'h');
  assert.equal(goDigest.items[0].reasons[1].code, 'blocks_children');
  assert.equal(goDigest.items[0].reasons[1].count, 3);
  assert.equal(goDigest.items[1].taskId, 'task-202');
  assert.equal(goDigest.items[1].reasons[0].count, 4);
  assert.equal(goDigest.clusters[0].needsYouCount, 2);

  const goAttention = overviewCore.parseAttentionMetricsResponse({
    generated_at: '2026-12-06T09:05:00Z',
    window_7d: {
      days: 7,
      sources: { interruptions: 'ok', todos: 'ok' },
      interruptions: { total: 19, held: 6, silenced: 11 },
      confirmations: { auto_authorized: 8, user_notified: 2 },
      todos: { total_closed: 14, owner_closed: 10 },
      queue: { decision_pending: 2, acceptance_pending: 1 }
    },
    window_30d: {
      days: 30,
      sources: { interruptions: 'unavailable', todos: 'ok' },
      interruptions: { total: 40, held: 10, silenced: 15 },
      todos: { total_closed: 31 },
      queue: { decision_pending: 2, acceptance_pending: 1 }
    }
  });
  assert.ok(goAttention);
  assert.equal(goAttention.days7.intercepted, 19);
  assert.equal(goAttention.days7.held, 6);
  assert.equal(goAttention.days7.silenced, 11);
  assert.equal(goAttention.days7.handledTodos, 14);
  assert.equal(goAttention.days7.decisionPending, 2);
  assert.equal(goAttention.days7.acceptancePending, 1);
  assert.equal(goAttention.days7.pendingQueue, 3);
  assert.equal(goAttention.days7.autoAuthorized, 8);
  assert.equal(goAttention.days7.sourcesAvailable, true);
  assert.equal(goAttention.days30.intercepted, 40);
  assert.equal(goAttention.days30.sourcesAvailable, false);

  // OverviewModel static safety: never invokes write verbs or /today and drops dead client.cards calendar read
  const overviewModelSrc = readEts('models/OverviewModel.ets')
    .replace(/\/\*[\s\S]*?\*\//g, '')
    .replace(/\/\/.*$/gm, '');
  assert.doesNotMatch(overviewModelSrc, /'POST'|'PUT'|'PATCH'|'DELETE'|\/today/);
  assert.doesNotMatch(overviewModelSrc, /client\.cards/);
  assert.match(overviewModelSrc, /NativeCalendarEvents\.readEvents/);
  assert.match(overviewModelSrc, /\/api\/v1\/recordings\?now=1/);
  assert.match(overviewModelSrc, /aggregateFleetCpuTrend/);
});

test('ResourcesCore & TokenUsage: tightest quota calculation and By model parsing + stacking + older hub safety', () => {
  const now = Date.parse('2026-12-06T10:00:00Z');
  const accounts = resourcesCore.parseResourcesQuotaAccounts({
    accounts: [
      {
        id: 'acc-1',
        provider: 'anthropic',
        name: 'Claude Max',
        sampled_at: new Date(now - 60_000).toISOString(),
        windows: [
          { label: '5h', window_minutes: 300, used_percent: 88, resets_at: new Date(now + 45 * 60_000).toISOString(), protect_percent: 90 },
          { label: '7d', window_minutes: 10080, used_percent: 30, resets_at: new Date(now + 5 * 86400_000).toISOString() }
        ]
      },
      {
        id: 'acc-stale-old',
        provider: 'openai',
        name: 'Very Old',
        sampled_at: new Date(now - 5 * 86400_000).toISOString(),
        windows: [{ label: '5h', used_percent: 99 }]
      }
    ]
  });
  const tightest = resourcesCore.selectTightestQuotaSummary(accounts, now);
  assert.ok(tightest);
  assert.equal(tightest.accountId, 'acc-1');
  assert.equal(tightest.windowLabel, '5h');
  assert.equal(tightest.remainingPercent, 12);
  // Headroom = 90 - 88 = 2 < 5 -> danger tone
  assert.equal(tightest.tone, 'danger');
  assert.equal(tightest.resetKind, 'mins');
  assert.equal(tightest.resetPrimaryArg, 45);
  assert.equal(tightest.accountCount, 1);

  assert.equal(resourcesCore.parseResourcesSection('computers'), 'computers');
  assert.equal(resourcesCore.parseResourcesSection('machines'), 'computers');
  assert.equal(resourcesCore.parseResourcesSection('quotas'), 'quotas');
  assert.equal(resourcesCore.parseResourcesSection('unknown'), 'usage');

  // By model parsing & older-hub backward compatibility
  const olderHubProjects = tokenUsage.parseUsageProjectsResponse({
    zone: 'UTC',
    stored: true,
    ranges: [{ days: 7, total: { in: 1000, out: 500 }, projects: [], not_split: {} }]
  });
  assert.equal(tokenUsage.hasUsageModels(olderHubProjects), false);

  const modernProjects = tokenUsage.parseUsageProjectsResponse({
    zone: 'UTC',
    stored: true,
    ranges: [
      {
        days: 7,
        total: { in: 500, cache_write: 100, cache_read: 300, out: 100, req: 10 },
        projects: [],
        not_split: {},
        models: [
          { key: 'anthropic/claude-sonnet-4-6-20260101', slot: 1, share: 0.5, tokens: { in: 250, out: 250, req: 5 } },
          { key: 'openai/gpt-5-codex', slot: 2, share: 0.3, tokens: { in: 200, out: 100, req: 3 } },
          { key: 'deepseek-r1', slot: 0, share: 0.12, tokens: { in: 100, out: 20, req: 1 } },
          { key: '', slot: 0, share: 0.08, tokens: { in: 60, out: 20, req: 1 } }
        ]
      }
    ],
    model_days: [
      { date: '2026-12-01', slots: [10, 50, 30, 0, 0, 0] },
      { date: '2026-12-06', slots: [20, 80, 40, 0, 0, 0] }
    ],
    model_hours: [
      { t: 100, hour: 9, slots: [5, 25, 15, 0, 0, 0] }
    ]
  });
  assert.equal(tokenUsage.hasUsageModels(modernProjects), true);
  assert.equal(tokenUsage.formatModelDisplayName('anthropic/claude-sonnet-4-6-20260101'), 'claude-sonnet-4-6');
  assert.equal(tokenUsage.formatModelDisplayName(''), '');
  assert.equal(tokenUsage.formatModelDisplayName('', '未知模型'), '未知模型');

  const modelSplit = tokenUsage.summarizeUsageModels(modernProjects, '7d');
  assert.ok(modelSplit);
  assert.equal(modelSplit.slotted.length, 2);
  assert.equal(modelSplit.slotted[0].displayName, 'claude-sonnet-4-6');
  assert.equal(modelSplit.otherModels.length, 1);
  assert.equal(modelSplit.otherTokens.total, 120);
  assert.equal(modelSplit.unknownModel?.model.key, '');
  assert.equal(modelSplit.unknownModel?.model.tokens.total, 80);

  const dayChart = tokenUsage.buildModelStackedColumns(modernProjects, '7d');
  assert.equal(dayChart.columns.length, 2);
  assert.equal(dayChart.columns[1].total, 140);
  // Stack segments retain [slot 1, slot 2, ..., slot 0 (Other)] order
  assert.deepEqual(dayChart.columns[1].segments.map((s) => s.slot), [1, 2, 0]);

  const hourChart = tokenUsage.buildModelStackedColumns(modernProjects, 'today');
  assert.equal(hourChart.columns.length, 1);
  assert.equal(hourChart.columns[0].label, '09');
});

test('Demo Mode snapshots hydrate complete Overview & Resources data offline', () => {
  const demoRes = resourcesCore.createDemoResourcesSnapshot(Date.parse('2026-12-06T14:00:00Z'));
  assert.equal(demoRes.daysData.days.length, 140);
  assert.equal(tokenUsage.hasUsageModels(demoRes.projectsData), true);
  assert.ok(demoRes.todaySummary.todayTokens > 0);
  assert.ok(demoRes.todayCurve && demoRes.todayCurve.sparkline.length > 0);
  assert.equal(demoRes.fleetSummary.onlineCount, 2);
  assert.ok(demoRes.tightestQuota);

  const demoOverview = overviewCore.createDemoOverviewSnapshot(Date.parse('2026-12-06T10:00:00Z'));
  assert.equal(demoOverview.computers.fleet.onlineCount, 2);
  assert.ok(demoOverview.computers.cpuTrend.length > 0);
  assert.ok(demoOverview.knowledge.total > 0);
  assert.equal(demoOverview.calendar.clearSchedule, false);
  assert.ok(demoOverview.needsYou.length > 0);
  assert.ok(demoOverview.digest.items.length > 0);
  assert.ok(demoOverview.attention.days7.intercepted > 0);
});

test('4-Locale Strings parity, zero cross-file duplicates, and Harmony UI design invariants', () => {
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const tables = {};
  for (const locale of locales) {
    const data = readJson(`${locale}/element/overview_resources.json`);
    assert.ok(Array.isArray(data.string) && data.string.length > 0);
    const map = new Map();
    for (const entry of data.string) {
      assert.ok(entry.name && typeof entry.value === 'string');
      assert.equal(map.has(entry.name), false, `duplicate key in ${locale}/overview_resources.json: ${entry.name}`);
      map.set(entry.name, entry.value);
    }
    tables[locale] = map;

    // Check zero key collisions against ALL sibling JSON files in same locale
    const elementDir = new URL(`${locale}/element/`, RES_ROOT);
    const otherStrings = new Set();
    for (const fileName of readdirSync(elementDir)) {
      if (!fileName.endsWith('.json') || fileName === 'overview_resources.json' || fileName === 'color.json') continue;
      const other = JSON.parse(readFileSync(new URL(fileName, elementDir), 'utf8'));
      for (const s of other.string || []) {
        otherStrings.add(s.name);
      }
    }
    for (const k of map.keys()) {
      assert.equal(otherStrings.has(k), false, `cross-file duplicate string key ${k} in ${locale}`);
    }
  }

  const baseKeys = Array.from(tables.base.keys()).sort();
  for (const locale of locales.slice(1)) {
    const keys = Array.from(tables[locale].keys()).sort();
    assert.deepEqual(keys, baseKeys, `key parity mismatch in ${locale}`);
    for (const k of baseKeys) {
      assert.deepEqual(
        extractPlaceholders(tables[locale].get(k)),
        extractPlaceholders(tables.base.get(k)),
        `placeholder mismatch for ${k} in ${locale}`
      );
    }
  }

  // Exact localized terminology parity with iOS / Web (#262ed9f0fd)
  assert.equal(tables.zh_CN.get('overview'), '总览');
  assert.equal(tables.zh_CN.get('resources'), '资源');
  assert.equal(tables.ja_JP.get('overview'), '概要');
  assert.equal(tables.ja_JP.get('resources'), 'リソース');

  // Design hygiene, a11y, lifecycle & 4-morph checks across new/edited components
  for (const rel of ['components/OverviewPage.ets', 'components/ResourcesPage.ets', 'components/TokenUsageSheet.ets']) {
    const src = readEts(rel);
    assert.doesNotMatch(src, /#[0-9a-fA-F]{6,8}\b/, `forbidden hardcoded hex literal in ${rel}`);
    assert.doesNotMatch(src, /\.bindMenu\s*\(\s*\(\s*\)\s*=>/, `forbidden arrow .bindMenu in ${rel}`);
    assert.match(src, /minFontScale\(/, `missing minFontScale in ${rel}`);
    assert.match(src, /maxFontScale\(/, `missing maxFontScale in ${rel}`);
    assert.match(src, /\.accessibilityText\(/, `missing accessibilityText in ${rel}`);
  }

  const usageSrc = readEts('components/TokenUsageSheet.ets');
  assert.match(usageSrc, /\.id\(this\.embedded \? 'token\.usage\.embedded' : 'token\.usage\.sheet'\)/);
  assert.match(usageSrc, /closeIdentity:\s*'token\.usage\.close'/);
  assert.match(usageSrc, /token\.usage\.summary/);
  assert.match(usageSrc, /@Monitor\('model\.connected', 'model\.profile', 'model\.demo'\)/);
  assert.match(usageSrc, /if\s*\(this\.embedded\)/);
  assert.match(usageSrc, /token_usage_cache_read/);
  assert.match(usageSrc, /token_usage_cache_write/);

  const resPageSrc = readEts('components/ResourcesPage.ets');
  assert.doesNotMatch(resPageSrc, /sparkline\)\?\.slice\(-12\)/);
  assert.match(resPageSrc, /this\.paneWidth < 420/);
  assert.match(resPageSrc, /this\.env\.fontScale >= 1\.6/);

  const overPageSrc = readEts('components/OverviewPage.ets');
  assert.doesNotMatch(overPageSrc, /cpuTrend\.slice\(-12\)/);
  assert.match(overPageSrc, /this\.triggerOpenSchedules\(\)/);
});

test('the tightest quota carries its own optional label without changing quota selection', () => {
  const parse = (label, earlier = 'Home') => resourcesCore.parseResourcesQuotaAccounts({ accounts: [
    { id: 'one', name: 'Codex Pro', plan: 'Pro', account_label: earlier, windows: [{ label: '5h', used_percent: 19 }] },
    { id: 'two', name: 'Codex Pro', plan: 'pro', account_label: label, account_key: 'hidden', windows: [{ label: '5h', used_percent: 81 }] }
  ] });
  for (const [value, text] of [['  Work  ', 'Work'], ['Lab', 'Lab'], [null, ''], [42, ''], ['文'.repeat(43), ''], [undefined, '']]) {
    const accounts = parse(value);
    assert.equal(accounts[1].accountLabel, text);
    const quota = resourcesCore.selectTightestQuotaSummary(accounts, 0);
    assert.equal(quota.accountLabel, text);
    assert.equal(quota.accountName, 'Codex Pro');
    assert.equal(quota.accountId, 'two');
    assert.equal(quota.remainingPercent, 19);
  }
  const same = parse('Home');
  assert.equal(resourcesCore.selectTightestQuotaSummary(same, 0).accountCount, 2);
  const view = readFileSync(new URL('../entry/src/main/ets/components/ResourcesPage.ets', import.meta.url), 'utf8');
  assert.match(view, /QuotaAccountLabel\(\{ label: this\.resources\.tightestQuota\?\.accountLabel/);
  assert.match(view, /quotaAccessibility\(\): string[\s\S]{0,480}quota\.accountName, quota\.accountLabel/);
});

test('the live quota tile reads observed state on each label change and removal', () => {
  const view = readFileSync(new URL('../entry/src/main/ets/components/ResourcesPage.ets', import.meta.url), 'utf8');
  const tile = view.slice(view.indexOf('@Builder summaryTileQuota()'), view.indexOf(".id('resources.tile.quotas')"));
  assert.doesNotMatch(tile, /summaryTileQuotaCard\(this\.resources\.tightestQuota\)/);
  assert.match(tile, /if \(this\.resources\.tightestQuota\?\.accountLabel\)/);
  assert.match(tile, /\.accessibilityText\(this\.quotaAccessibility\(\)\)/);
});
