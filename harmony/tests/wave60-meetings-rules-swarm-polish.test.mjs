import test from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { resolve } from 'node:path';

registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.endsWith('.ets') && specifier === '../platform/HubTransport') {
      return { url: 'wave60:http-client', shortCircuit: true };
    }
    if ((context.parentURL?.endsWith('.ets') || context.parentURL?.endsWith('.ts')) && specifier.startsWith('.')) {
      const base = new URL(specifier, context.parentURL);
      if (existsSync(new URL(base.href + '.ts'))) return { url: base.href + '.ts', shortCircuit: true };
      if (existsSync(new URL(base.href + '.ets'))) return { url: base.href + '.ets', shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url === 'wave60:http-client') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `
          export class HttpFailure extends Error {
            constructor(status = 0, code = 'failed', resultUnknown = false, resultPending = false, userMessage = '') {
              super(code);
              this.status = status;
              this.code = code;
              this.resultUnknown = resultUnknown;
              this.resultPending = resultPending;
              this.userMessage = userMessage;
            }
            static requestFailed() {
              return new HttpFailure(0, 'request_failed', false, false, '');
            }
          }
        `
      };
    }
    if (!url.endsWith('.ets')) return next(url, context);
    const cleaned = readFileSync(new URL(url), 'utf8')
      .replace(/@ObservedV2\s*/g, '')
      .replace(/@Trace\s+/g, '');
    return { format: 'module', source: stripTypeScriptTypes(cleaned), shortCircuit: true };
  }
});

const bookings = await import('../entry/src/main/ets/core/MeetingsBooking.ts');
const rules = await import('../entry/src/main/ets/core/MeetingsAutoJoinRules.ts');
const swarm = await import('../entry/src/main/ets/core/SwarmBoard.ts');
const { MeetingsAutoJoinRulesModel } = await import('../entry/src/main/ets/models/MeetingsAutoJoinRulesModel.ets');
const { MeetingsBookingModel } = await import('../entry/src/main/ets/models/MeetingsBookingModel.ets');
const { MeetingsSessionCoordinator } = await import('../entry/src/main/ets/models/MeetingsSessionCoordinator.ets');
const { SwarmBoardModel } = await import('../entry/src/main/ets/models/SwarmBoardModel.ets');
const { HttpFailure } = await import('wave60:http-client');

const repoRoot = resolve(import.meta.dirname, '../..');
const harmonyRoot = resolve(repoRoot, 'harmony');
const etsRoot = resolve(harmonyRoot, 'entry/src/main/ets');
const resRoot = resolve(harmonyRoot, 'entry/src/main/resources');

function deferred() {
  let resolveFn;
  let rejectFn;
  const promise = new Promise((res, rej) => {
    resolveFn = res;
    rejectFn = rej;
  });
  return { promise, resolve: resolveFn, reject: rejectFn };
}

async function flushMicrotasks(turns = 6) {
  for (let i = 0; i < turns; i += 1) {
    await Promise.resolve();
  }
}

function futureIso(daysAhead) {
  return new Date(Date.now() + daysAhead * 24 * 60 * 60 * 1000).toISOString();
}

function createMeetingsHarness() {
  const queue = [];
  let gen = 1;
  let scope = 'hub-r13';
  const model = {
    connected: true,
    demo: false,
    features: ['meetings_join'],
    connectionGeneration: () => gen,
    scope: () => scope,
    owns: (g, s) => g === gen && s === scope,
    repo: () => ({
      call: (path, method, body) => {
        const d = deferred();
        queue.push({ path, method, body, ...d });
        return d.promise;
      }
    })
  };
  const take = (pathPrefix) => {
    const idx = queue.findIndex((c) => c.path.startsWith(pathPrefix));
    assert.ok(idx >= 0, `expected ${pathPrefix}, queue has: ${queue.map((c) => c.path).join(', ')}`);
    return queue.splice(idx, 1)[0];
  };
  const drainRefresh = async (
    providers = [{ provider: 'feishu', calendar: 'ready' }],
    events = [],
    bookingsArr = [],
    until = '2026-12-31T00:00:00Z'
  ) => {
    take('/api/v1/meetings/upcoming').resolve({ providers, events, until });
    await flushMicrotasks();
    take('/api/v1/meetings/bookings').resolve({ bookings: bookingsArr });
    await flushMicrotasks();
  };
  return {
    queue,
    model,
    take,
    drainRefresh,
    setGen: (g) => { gen = g; },
    setScope: (s) => { scope = s; },
    scopeKey: () => `${gen}|${scope}`
  };
}

test('Part A1: MeetingsBooking decodes rule, maps error keys (with silent hide), checks grant URLs, and gates skip/cancel combinations', () => {
  for (const [source, repeat, wantSkip] of [
    ['owner', 'once', false],
    ['owner', 'series', true],
    ['chat', 'once', false],
    ['chat', 'series', true],
    ['rule', 'once', true],
    ['rule', 'series', true]
  ]) {
    const parsed = bookings.parseMeetingBooking({
      id: `bk-${source}-${repeat}`,
      provider: 'feishu',
      repeat,
      source,
      rule: source === 'rule' ? 'organizer' : undefined,
      title: 'Weekly triage',
      created_at: '2026-12-18T00:00:00Z'
    });
    assert.ok(parsed);
    if (source === 'rule') {
      assert.equal(parsed.rule, 'organizer');
    }
    assert.equal(bookings.canSkipMeetingBooking(parsed), wantSkip, `skip ${source}+${repeat}`);
    assert.equal(bookings.canCancelMeetingBooking(parsed), source !== 'rule', `cancel ${source}+${repeat}`);
  }

  assert.equal(bookings.isSafeExternalGrantUrl('http://example.com'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('javascript:alert(1)'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https://'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https:///path'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https://user@example.com/a'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https://bad host/a'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https://..'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https://example.com:abc'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https://example.com:99999/grant'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https://example.com:0/grant'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https://[not-an-ip]/grant'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https://[:::]/grant'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https://example.com:123:443/grant'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https://example.com\\other/grant'), false);
  assert.equal(bookings.isSafeExternalGrantUrl('https://example.com/grant?ok=1'), true);
  assert.equal(bookings.isSafeExternalGrantUrl('https://feishu.cn/auth?x=1'), true);
  assert.equal(bookings.isSafeExternalGrantUrl('https://[::1]:8443/auth'), true);
  assert.equal(bookings.normalizeSafeExternalGrantUrl('  https://feishu.cn/auth?x=1  '), 'https://feishu.cn/auth?x=1');
  assert.equal(bookings.normalizeSafeExternalGrantUrl('https://[not-an-ip]/grant'), '');

  // P2-2: meetingOccurrenceKey escapes ':', '%', '/', spaces, and Unicode cleanly so '.' inside components stays collision-free
  assert.notEqual(bookings.meetingOccurrenceKey('a.b', 'c'), bookings.meetingOccurrenceKey('a', 'b.c'));
  assert.notEqual(bookings.meetingOccurrenceKey('a:b', 'c'), bookings.meetingOccurrenceKey('a', 'b:c'));
  assert.equal(bookings.meetingOccurrenceKey('feishu/1 2%3', '会议:id.1'), 'feishu%2F1%202%253:%E4%BC%9A%E8%AE%AE%3Aid.1');

  // R12/R13 direct table-driven coverage for pure-Date.UTC RFC 3339, server bounds, official Go fixtures & authoritative parsers
  assert.equal(bookings.isStrictRfc3339Timestamp('2026-12-18T10:00:00Z'), true);
  assert.equal(bookings.isStrictRfc3339Timestamp('2026-12-18T10:00:00.123456789+08:00'), true);
  assert.equal(
    bookings.parseStrictRfc3339Ms('2026-12-18T10:00:00.123456789+08:00'),
    Date.UTC(2026, 11, 18, 2, 0, 0, 123)
  );
  assert.equal(
    bookings.normalizeBookingStartInput('2026-12-20T09:30', 480),
    '2026-12-20T09:30:00+08:00'
  );
  assert.equal(
    bookings.normalizeBookingStartInput('2026-12-20 09:30', -300),
    '2026-12-20T09:30:00-05:00'
  );
  assert.equal(bookings.normalizeBookingStartInput('2026-02-30T09:30', 0), '');
  for (const badTs of ['', 'not-a-time', '2026-12-18 10:00:00Z', '2026-12-18 10:00', '2026-12-18T10:00:00', '2026-02-30T10:00:00Z']) {
    assert.equal(bookings.isStrictRfc3339Timestamp(badTs), false, `expected invalid RFC3339: ${badTs}`);
    assert.equal(bookings.isValidBookingStartIso(badTs, Date.parse('2026-12-18T00:00:00Z')), false, `expected invalid booking start: ${badTs}`);
  }
  const baseNow = Date.UTC(2026, 11, 18, 0, 0, 0, 0);
  assert.equal(bookings.isValidBookingStartIso('2020-01-01T00:00:00Z', baseNow), false);
  assert.equal(bookings.isValidBookingStartIso('2026-12-17T23:00:00Z', baseNow), false);
  assert.equal(bookings.isValidBookingStartIso('2026-12-17T23:00:00.001Z', baseNow), true);
  assert.equal(bookings.isValidBookingStartIso('2026-12-20T08:00:00+08:00', baseNow), true);
  assert.equal(bookings.isValidBookingStartIso(new Date(baseNow + 366 * 24 * 60 * 60 * 1000).toISOString(), baseNow), true);
  assert.equal(bookings.isValidBookingStartIso(new Date(baseNow + 366 * 24 * 60 * 60 * 1000 + 1).toISOString(), baseNow), false);

  assert.ok(bookings.parseAuthoritativeMeetingsUpcoming({ providers: [], events: [], until: '2026-12-31T00:00:00Z' }));
  assert.ok(bookings.parseAuthoritativeMeetingsUpcoming({
    providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
    events: [
      { provider: 'feishu', event_id: 'shared-ev', title: 'F', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' },
      { provider: 'zoom', event_id: 'shared-ev', title: 'Z', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }
    ],
    until: '2026-12-31T00:00:00Z'
  }));
  for (const badUp of [
    null,
    {},
    { providers: null, events: [], until: '2026-12-31T00:00:00Z' },
    { providers: [], events: null, until: '2026-12-31T00:00:00Z' },
    { providers: [], events: [] },
    { providers: [], events: [], until: null },
    { providers: [], events: [], until: '' },
    { providers: [], events: [], until: 'not-a-time' },
    { providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'feishu', calendar: 'unavailable' }], events: [], until: '2026-12-31T00:00:00Z' },
    {
      providers: [{ provider: 'feishu', calendar: 'ready' }],
      events: [
        { provider: 'feishu', event_id: 'dup-ev', title: 'A', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' },
        { provider: 'feishu', event_id: 'dup-ev', title: 'B', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }
      ],
      until: '2026-12-31T00:00:00Z'
    },
    { providers: [{ calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' },
    { providers: [{ provider: 'feishu' }], events: [], until: '2026-12-31T00:00:00Z' },
    { providers: [{ provider: 'feishu', calendar: 'unknown' }], events: [], until: '2026-12-31T00:00:00Z' },
    { providers: [], events: [{ provider: 'feishu', event_id: 'e1', title: 'X', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', booking_id: 'b1', booking_repeat: 'bogus' }], until: '2026-12-31T00:00:00Z' },
    { providers: [], events: [{ provider: 'feishu', event_id: 'e-bad-start', title: 'X', start: 'tomorrow', end: '2026-12-18T11:00:00Z' }], until: '2026-12-31T00:00:00Z' },
    { providers: [], events: [{ provider: 'feishu', event_id: 'e-no-end', title: 'X', start: '2026-12-18T10:00:00Z' }], until: '2026-12-31T00:00:00Z' },
    { providers: [], events: [{ provider: 'feishu', event_id: 'e-bad-end', title: 'X', start: '2026-12-18T10:00:00Z', end: 'later' }], until: '2026-12-31T00:00:00Z' },
    { providers: [], events: [{ provider: 'feishu', event_id: 'e-no-title', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], until: '2026-12-31T00:00:00Z' },
    { providers: [], events: [{ provider: 'feishu', event_id: 'e-bad-bkid', title: 'X', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', booking_id: 123, booking_repeat: 'series' }], until: '2026-12-31T00:00:00Z' },
    { providers: [], events: [{ provider: 'feishu', event_id: 'e-repeat-noid', title: 'X', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', booking_repeat: 'series' }], until: '2026-12-31T00:00:00Z' },
    { providers: [], events: [{ provider: 'feishu', event_id: 'e-bad-join', title: 'X', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'bogus' }], until: '2026-12-31T00:00:00Z' }
  ]) {
    assert.equal(bookings.parseAuthoritativeMeetingsUpcoming(badUp), null);
  }

  // Verify every official generated Go wire fixture in spec/fixtures/meetings/values.json passes strict authoritative parsers
  const fixtureDoc = JSON.parse(readFileSync(resolve(repoRoot, 'spec/fixtures/meetings/values.json'), 'utf8'));
  for (const c of fixtureDoc.cases) {
    const def = c.expected?.definition;
    const val = c.expected?.value;
    if (def === 'MeetingsUpcoming') assert.ok(bookings.parseAuthoritativeMeetingsUpcoming(val), `fixture ${c.name}`);
    if (def === 'MeetingBooking') assert.ok(bookings.parseAuthoritativeMeetingBooking(val), `fixture ${c.name}`);
    if (def === 'MeetingBookings') assert.ok(bookings.parseAuthoritativeMeetingBookings(val), `fixture ${c.name}`);
    if (def === 'MeetingJoin') assert.ok(bookings.parseAuthoritativeMeetingJoin(val), `fixture ${c.name}`);
  }

  // R13 Astra P1-1 + R15 Astra Nit-3: upcoming-to-booking resolution enforces matching provider (without unrelated export guards)
  const crossProvEv = {
    provider: 'feishu', eventId: 'ev-x', title: 'Sync', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z',
    meetingDisplay: '', isOrganizer: false, organizerName: '', inProgress: false, isPrivate: false,
    repeating: true, bookingId: 'bk-cross', bookingRepeat: 'series', overlaps: [], overlapFirst: false, joinState: ''
  };
  const zoomBooking = bookings.parseAuthoritativeMeetingBooking({ id: 'bk-cross', provider: 'zoom', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z' });
  assert.equal(bookings.resolveUpcomingBookingForEvent(crossProvEv, [zoomBooking]), null);
  assert.equal(bookings.resolveUpcomingBookingActionKind(crossProvEv, [zoomBooking], true), 'reconcile');

  for (const badBk of [
    null,
    { id: 'b1', provider: 'feishu', source: 'owner', created_at: '2026-12-18T00:00:00Z' },
    { id: 'b1', provider: 'feishu', repeat: 'weekly', source: 'owner', created_at: '2026-12-18T00:00:00Z' },
    { id: 'b1', provider: 'feishu', repeat: 123, source: 'owner', created_at: '2026-12-18T00:00:00Z' },
    { id: 'b1', provider: 'feishu', repeat: 'once', source: 'magic', created_at: '2026-12-18T00:00:00Z' },
    { id: 'b1', provider: 'feishu', repeat: 'once', source: false, created_at: '2026-12-18T00:00:00Z' },
    { id: 'b1', provider: 'feishu', repeat: 'once', source: 'owner' },
    { id: 'b1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: 'yesterday' },
    { id: 'b1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: {} },
    { id: 'b1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { start: 'soon' } },
    { id: 'b1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { start: '2026-12-18T10:00:00Z', end: 'bad' } },
    { id: 'b1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 99, start: '2026-12-18T10:00:00Z' } },
    { id: 'b1', provider: 'zoom', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' }
  ]) {
    assert.equal(bookings.parseAuthoritativeMeetingBooking(badBk, '', 'feishu'), null);
  }
  assert.ok(bookings.parseAuthoritativeMeetingBookings({ bookings: [] }));
  assert.equal(bookings.parseAuthoritativeMeetingBookings({}), null);
  assert.equal(bookings.parseAuthoritativeMeetingBookings({ bookings: null }), null);
  assert.equal(
    bookings.parseAuthoritativeMeetingBookings({
      bookings: [
        { id: 'bk-dup', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' },
        { id: 'bk-dup', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z' }
      ]
    }),
    null
  );

  assert.ok(bookings.parseAuthoritativeMeetingJoin({ provider: 'feishu', state: 'failed', action: 'passcode' }, '', 'feishu'));
  assert.ok(bookings.parseAuthoritativeMeetingJoin({ provider: 'feishu', join_id: 'j-1', state: 'waiting' }, 'j-1', 'feishu'));
  for (const badJoin of [
    null,
    {},
    { state: 'waiting', join_id: 'j-1' },
    { provider: 'feishu', state: 'waiting' },
    { provider: 'feishu', state: 'joined' },
    { provider: 'feishu', state: 'cancelled' },
    { provider: 'feishu', join_id: 'j-1', state: 'mystery' },
    { provider: 'feishu', join_id: 'j-other', state: 'waiting' },
    { provider: 'zoom', join_id: 'j-1', state: 'waiting' }
  ]) {
    assert.equal(bookings.parseAuthoritativeMeetingJoin(badJoin, badJoin?.provider === 'zoom' || badJoin?.join_id === 'j-other' ? 'j-1' : '', 'feishu'), null);
  }

  assert.equal(bookings.meetingsErrorStringKey('forbidden'), '');
  assert.equal(bookings.meetingsErrorStringKey('meetings_off'), '');
  assert.equal(bookings.meetingsErrorStringKey('not_found'), 'meetings_generic_failed');
  assert.equal(bookings.meetingsErrorStringKey('booking_changed'), 'meetings_err_booking_changed');
  assert.equal(bookings.meetingsErrorStringKey('limit_reached'), 'meetings_err_limit_reached');
  assert.equal(bookings.meetingsErrorStringKey('calendar_failed'), 'meetings_err_calendar_failed');
  assert.equal(bookings.meetingsErrorStringKey('calendar_grant_unavailable'), 'meetings_err_grant_unavailable');
  assert.equal(bookings.meetingsErrorStringKey('invalid_request'), 'meetings_err_invalid_request');
  assert.equal(bookings.meetingsErrorStringKey('unavailable'), 'meetings_err_unavailable');
  assert.equal(bookings.meetingsErrorStringKey('other_error'), 'meetings_generic_failed');

  assert.equal(rules.meetingRuleErrorStringKey('', 'forbidden'), '');
  assert.equal(rules.meetingRuleErrorStringKey('', 'meetings_off'), '');
  assert.equal(rules.meetingRuleErrorStringKey('', 'not_found'), 'meetings_generic_failed');
  assert.equal(rules.meetingRuleErrorStringKey('', 'unavailable'), 'meetings_err_unavailable');
  assert.equal(rules.meetingRuleErrorStringKey('title_keywords_required', 'invalid_request'), 'meetings_rule_err_title_required');
  assert.equal(rules.meetingRuleErrorStringKey('too_many_keywords', 'invalid_request'), 'meetings_rule_err_too_many');
  assert.equal(rules.meetingRuleErrorStringKey('keyword_too_long', 'invalid_request'), 'meetings_rule_err_too_long');
});

test('Part A2: MeetingsAutoJoinRules omits unknown kinds on PUT per rulesOf(), validates authoritative GET/ACK payloads, counts code points, and filters active rule bookings', () => {
  const rawUnknownEntry = {
    kind: 'custom_vip',
    on: true,
    keywords: ['exec', 'board'],
    match_mode: 'exact',
    organizer_ids: ['u1', 'u2'],
    conditions: [null, { priority: 3, nullable: null }]
  };
  const parsed = rules.parseMeetingRuleSets({
    sets: [
      {
        provider: 'feishu',
        rules: [
          { kind: 'title', on: true, keywords: ['Design', 'design', 'Review'] },
          rawUnknownEntry
        ],
        exclude_keywords: ['1:1', '1:1'],
        include_private: false,
        include_unanswered: true
      }
    ]
  });
  assert.equal(parsed.sets.length, 1);
  const set = parsed.sets[0];
  assert.deepEqual(set.rules.map((r) => r.kind), ['organizer', 'title', 'accepted', 'custom_vip']);

  // Unknown server rule kinds parse read-only and fail closed on PUT (Astra R18 P1-1)
  assert.equal(rules.hasUnknownMeetingRuleKind(set), true);
  const toggled = rules.withUpdatedRule(set, 'organizer', true);
  assert.equal(rules.validateMeetingRuleSet(toggled), 'unsupported_rule_kind');
  assert.equal(rules.buildMeetingRuleSetPayload(toggled), null);
  const knownOnlySet = {
    ...set,
    rules: set.rules.filter((r) => r.kind === 'organizer' || r.kind === 'title' || r.kind === 'accepted')
  };
  assert.equal(rules.hasUnknownMeetingRuleKind(knownOnlySet), false);
  const knownPayload = rules.buildMeetingRuleSetPayload(rules.withUpdatedRule(knownOnlySet, 'organizer', true));
  assert.ok(knownPayload);
  assert.deepEqual(knownPayload.rules.map((r) => r.kind), ['organizer', 'title', 'accepted']);

  // Authoritative GET rejects missing sets, provider-only objects, missing known kinds, and duplicate providers
  assert.equal(rules.parseAuthoritativeMeetingRuleSets({}), null);
  assert.equal(rules.parseAuthoritativeMeetingRuleSets({ sets: [{ provider: 'feishu' }] }), null);
  assert.equal(rules.parseAuthoritativeMeetingRuleSets({
    sets: [{ provider: 'feishu', rules: [{ kind: 'organizer', on: true }] }]
  }), null);
  assert.equal(rules.parseAuthoritativeMeetingRuleSets({
    sets: [
      { provider: 'feishu', rules: [{ kind: 'organizer', on: false }, { kind: 'title', on: false }, { kind: 'accepted', on: false }] },
      { provider: 'feishu', rules: [{ kind: 'organizer', on: true }, { kind: 'title', on: false }, { kind: 'accepted', on: false }] }
    ]
  }), null);
  const authSets = rules.parseAuthoritativeMeetingRuleSets({
    sets: [
      { provider: 'feishu', rules: [{ kind: 'organizer', on: true }, { kind: 'title', on: false }, { kind: 'accepted', on: false }] }
    ]
  });
  assert.equal(authSets?.sets.length, 1);

  // Strict PUT ACK rejects provider-only, empty/partial rules, duplicate kinds, enabled empty title, or mismatched provider
  assert.equal(rules.parseMeetingRuleSetAck({ provider: 'feishu' }, 'feishu'), null);
  assert.equal(rules.parseMeetingRuleSetAck({ provider: 'feishu', rules: [] }, 'feishu'), null);
  assert.equal(rules.parseMeetingRuleSetAck({ provider: 'feishu', rules: [{ kind: 'organizer', on: true }] }, 'feishu'), null);
  assert.equal(rules.parseMeetingRuleSetAck({
    provider: 'feishu',
    rules: [
      { kind: 'organizer', on: true },
      { kind: 'organizer', on: false },
      { kind: 'title', on: false },
      { kind: 'accepted', on: false }
    ]
  }, 'feishu'), null);
  assert.equal(rules.parseMeetingRuleSetAck({
    provider: 'feishu',
    rules: [
      { kind: 'organizer', on: true },
      { kind: 'title', on: true, keywords: [] },
      { kind: 'accepted', on: false }
    ]
  }, 'feishu'), null);
  const validKnownRules = [
    { kind: 'organizer', on: true },
    { kind: 'title', on: false },
    { kind: 'accepted', on: false }
  ];
  assert.equal(rules.parseMeetingRuleSetAck({ provider: 'feishu', rules: 'invalid' }, 'feishu'), null);
  assert.equal(rules.parseMeetingRuleSetAck({ provider: 'feishu', rules: validKnownRules, exclude_keywords: [123] }, 'feishu'), null);
  assert.equal(rules.parseMeetingRuleSetAck({ provider: 'feishu', rules: validKnownRules, include_private: 'yes' }, 'feishu'), null);
  assert.equal(rules.parseMeetingRuleSetAck({ provider: 'zoom', rules: validKnownRules }, 'feishu'), null);
  // Server wireRules() ACK omits unknown kinds and succeeds when all 3 known kinds are present
  assert.ok(rules.parseMeetingRuleSetAck({
    provider: 'feishu',
    rules: [
      { kind: 'organizer', on: true },
      { kind: 'title', on: true, keywords: ['Design'] },
      { kind: 'accepted', on: false }
    ]
  }, 'feishu'));

  // Duplicate unknown rule kinds from server are deduplicated cleanly
  const dedupUnknown = rules.parseMeetingRuleSet({
    provider: 'feishu',
    rules: [
      { kind: 'organizer', on: false },
      { kind: 'title', on: false },
      { kind: 'accepted', on: false },
      { kind: 'future_x', on: true, keywords: Array.from({ length: 25 }, (_, i) => `k${i}`), tag: 'first' },
      { kind: 'future_x', on: false, tag: 'second' }
    ]
  });
  assert.ok(dedupUnknown);
  assert.equal(dedupUnknown.rules.filter((r) => r.kind === 'future_x').length, 1);
  // Unknown kinds still fail closed even when deduplicated
  assert.equal(rules.hasUnknownMeetingRuleKind(dedupUnknown), true);
  assert.equal(rules.validateMeetingRuleSet(dedupUnknown), 'unsupported_rule_kind');

  // Keyword parsing splits commas/semicolons/newlines and collapses internal spaces like server oneSpaced
  assert.deepEqual(rules.parseRuleKeywordsInput('Hiring   loop; 1:1；weekly， design\nsync'), [
    'Hiring loop',
    '1:1',
    'weekly',
    'design',
    'sync'
  ]);

  // Exact 20/21 count, 40/41 Unicode code-point bounds, and empty enabled title validation
  const twentyWords = Array.from({ length: 20 }, (_, idx) => `w${idx}`);
  const twentyOneWords = Array.from({ length: 21 }, (_, idx) => `w${idx}`);
  assert.equal(rules.validateMeetingRuleSet(rules.withUpdatedRule(knownOnlySet, 'title', true, [])), 'title_keywords_required');
  assert.equal(rules.validateMeetingRuleSet(rules.withUpdatedRule(knownOnlySet, 'title', true, twentyWords)), '');
  assert.equal(rules.validateMeetingRuleSet(rules.withUpdatedRule(knownOnlySet, 'title', true, twentyOneWords)), 'too_many_keywords');
  assert.equal(rules.validateMeetingRuleSet({ ...knownOnlySet, excludeKeywords: twentyWords }), '');
  assert.equal(rules.validateMeetingRuleSet({ ...knownOnlySet, excludeKeywords: twentyOneWords }), 'too_many_keywords');
  assert.equal(rules.validateMeetingRuleSet(rules.withUpdatedRule(knownOnlySet, 'title', true, ['😀'.repeat(40)])), '');
  assert.equal(rules.validateMeetingRuleSet(rules.withUpdatedRule(knownOnlySet, 'title', true, ['😀'.repeat(41)])), 'keyword_too_long');
  assert.equal(rules.validateMeetingRuleSet({ ...knownOnlySet, excludeKeywords: ['b'.repeat(41)] }), 'keyword_too_long');

  // Draft isolation (structured baseline-bound drafts) & verbatim server keyword preservation on read (Astra P1-3)
  let drafts = {};
  assert.deepEqual(set.excludeKeywords, ['1:1', '1:1']);
  assert.equal(rules.resolveStructuredRuleDraftText(drafts, 'feishu', set.rules[1].keywords), 'Design, design, Review');
  drafts = rules.withStructuredRuleDraft(drafts, 'feishu', '', 1, set.rules[1].keywords);
  assert.equal(rules.resolveStructuredRuleDraftText(drafts, 'feishu', set.rules[1].keywords), '');
  drafts = rules.withStructuredRuleDraft(drafts, 'zoom', 'Roadmap', 1, []);
  assert.equal(rules.resolveStructuredRuleDraftText(drafts, 'zoom', []), 'Roadmap');
  assert.equal(rules.resolveStructuredRuleDraftText(drafts, 'feishu', set.rules[1].keywords), '');

  // P2-3 + R14 Astra P1-5: Untouched AND edited comma/semicolon/quote keywords preserve server-valid keyword boundaries
  const commaKeywords = ['Finance, Legal', 'Q1; Sync'];
  assert.equal(rules.formatRuleKeywordsInput(commaKeywords), '"Finance, Legal", "Q1; Sync"');
  assert.equal(rules.isUntouchedStructuredRuleDraft({}, 'feishu', rules.formatRuleKeywordsInput(commaKeywords), commaKeywords), true);
  assert.equal(rules.isUntouchedStructuredRuleDraft(rules.withStructuredRuleDraft({}, 'feishu', 'Edited', 1, commaKeywords), 'feishu', 'Edited', commaKeywords), false);
  assert.deepEqual(rules.resolveStructuredKeywordsForSave({}, 'feishu', commaKeywords), commaKeywords);
  const commaWithAppended = rules.resolveStructuredRuleDraftText({}, 'feishu', commaKeywords) + ', Board';
  assert.deepEqual(rules.parseRuleKeywordsInput(commaWithAppended), ['Finance, Legal', 'Q1; Sync', 'Board']);
  assert.deepEqual(rules.resolveStructuredKeywordsForSave(
    rules.withStructuredRuleDraft({}, 'feishu', 'Alpha, Beta', 1, commaKeywords),
    'feishu',
    commaKeywords
  ), ['Alpha', 'Beta']);

  // R13 Astra P1-2: Structured baseline-bound drafts detect remote baseline change, drop missing providers, and block save
  let sDrafts = {};
  assert.equal(rules.isUntouchedStructuredRuleDraft(sDrafts, 'feishu', 'Finance', ['Finance']), true);
  assert.deepEqual(rules.resolveStructuredKeywordsForSave(sDrafts, 'feishu', commaKeywords), commaKeywords);
  sDrafts = rules.withStructuredRuleDraft(sDrafts, 'feishu', 'Finance, Legal', 1, ['Finance']);
  sDrafts = rules.withStructuredRuleDraft(sDrafts, 'feishu', 'Finance, Legal, Ops', 2, ['Finance']);
  assert.equal(sDrafts.feishu.baselineRevision, 1);
  assert.deepEqual(sDrafts.feishu.baselineKeywords, ['Finance']);
  // Unchanged baseline keeps draft clean
  sDrafts = rules.reconcileStructuredRuleDrafts(sDrafts, [{ ...set, provider: 'feishu', excludeKeywords: ['Finance'] }], 'exclude');
  assert.equal(rules.isStructuredRuleDraftConflicted(sDrafts, 'feishu', ['Finance']), false);
  assert.deepEqual(rules.resolveStructuredKeywordsForSave(sDrafts, 'feishu', ['Finance']), ['Finance', 'Legal', 'Ops']);
  // Refreshed baseline changed to ['Finance', 'Confidential'] -> marked conflicted and save blocked
  sDrafts = rules.reconcileStructuredRuleDrafts(sDrafts, [{ ...set, provider: 'feishu', excludeKeywords: ['Finance', 'Confidential'] }], 'exclude');
  assert.equal(rules.isStructuredRuleDraftConflicted(sDrafts, 'feishu', ['Finance', 'Confidential']), true);
  assert.equal(rules.resolveStructuredKeywordsForSave(sDrafts, 'feishu', ['Finance', 'Confidential']), null);
  assert.equal(rules.resolveStructuredRuleDraftText(sDrafts, 'feishu', ['Finance', 'Confidential']), 'Finance, Legal, Ops');
  // Provider disappearing from confirmed sets drops draft
  sDrafts = rules.reconcileStructuredRuleDrafts(sDrafts, [{ ...set, provider: 'zoom', excludeKeywords: [] }], 'exclude');
  assert.equal(Object.keys(sDrafts).includes('feishu'), false);

  // P2-4: canShowNoMatchedRuleBookings requires rulesBaselineCurrent && !rulesLoading
  assert.equal(
    rules.canShowNoMatchedRuleBookings('feishu', [{ provider: 'feishu', calendar: 'ready' }], true, true, false, '', false, '', true, false),
    true
  );
  assert.equal(
    rules.canShowNoMatchedRuleBookings('feishu', [{ provider: 'feishu', calendar: 'ready' }], true, true, false, '', false, '', false, false),
    false
  );
  assert.equal(
    rules.canShowNoMatchedRuleBookings('feishu', [{ provider: 'feishu', calendar: 'ready' }], true, true, false, '', false, '', true, true),
    false
  );

  const ruleOnly = rules.filterRuleBookings([
    bookings.parseMeetingBooking({ id: 'b1', provider: 'feishu', repeat: 'once', source: 'rule', next: { event_id: 'ev-1', start: '2026-12-18T10:00:00Z' }, created_at: '2026-12-18T00:00:00Z' }),
    bookings.parseMeetingBooking({ id: 'b2', provider: 'zoom', repeat: 'once', source: 'rule', next: { event_id: 'ev-2', start: '2026-12-18T11:00:00Z' }, created_at: '2026-12-18T00:00:00Z' }),
    bookings.parseMeetingBooking({ id: 'b3', provider: 'feishu', repeat: 'once', source: 'owner', next: { event_id: 'ev-3', start: '2026-12-18T12:00:00Z' }, created_at: '2026-12-18T00:00:00Z' }),
    bookings.parseMeetingBooking({ id: 'b4', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z' })
  ], 'feishu');
  assert.deepEqual(ruleOnly.map((b) => b.id), ['b1']);
});

test('Part A3: MeetingsAutoJoinRulesModel handles GET during/before PUT, malformed GET/ACK, per-provider revisions, and silent/forbidden PUT & GET codes', async () => {
  const fullRules = (orgOn = false) => [
    { kind: 'organizer', on: orgOn },
    { kind: 'title', on: false },
    { kind: 'accepted', on: false }
  ];
  const queue = [];
  let gen = 1;
  let scope = 'hub-a';
  const mockModel = {
    connected: true,
    demo: false,
    features: ['meetings_join'],
    connectionGeneration: () => gen,
    scope: () => scope,
    owns: (g, s) => g === gen && s === scope,
    repo: () => ({
      call: (path, method, body) => {
        const d = deferred();
        queue.push({ path, method, body, ...d });
        return d.promise;
      }
    })
  };

  const rm = new MeetingsAutoJoinRulesModel();
  const r0 = rm.refresh(mockModel);
  queue.shift().resolve({
    sets: [
      { provider: 'feishu', rules: fullRules(false), include_private: false, include_unanswered: false },
      { provider: 'zoom', rules: fullRules(false), include_private: false, include_unanswered: false }
    ]
  });
  await r0;
  const zoomRevBefore = rm.revisionForProvider('zoom');

  // 1. Editing feishu bumps feishu revision without recreating zoom; simultaneous provider save is blocked
  const putFeishu = rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'organizer', true), rm.confirmedRevisionForProvider('feishu'));
  assert.equal(rm.revisionForProvider('zoom'), zoomRevBefore);
  const simultaneousZoom = await rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[1], 'organizer', true), rm.confirmedRevisionForProvider('zoom'));
  assert.equal(simultaneousZoom, null);
  const zoomRevAfterSimultaneous = rm.revisionForProvider('zoom');
  assert.ok(zoomRevAfterSimultaneous > zoomRevBefore);
  assert.equal(queue.length, 1);
  assert.equal(queue[0].method, 'GET');
  queue.shift().resolve({
    sets: [
      { provider: 'feishu', rules: fullRules(false), include_private: false, include_unanswered: false },
      { provider: 'zoom', rules: fullRules(false), include_private: false, include_unanswered: false }
    ]
  });
  await flushMicrotasks();
  assert.equal(queue.length, 1);
  assert.equal(queue[0].method, 'PUT');

  // Refresh invoked DURING in-flight PUT is deferred until PUT settles cleanly
  await rm.refresh(mockModel);
  assert.equal(queue.length, 1);
  const putCall = queue.shift();
  putCall.resolve(putCall.body);
  await putFeishu;
  assert.equal(rm.savingProvider, '');
  // Deferred follow-up refresh now runs against post-save state; unchanged zoom revision stays stable
  assert.equal(queue.length, 1);
  assert.equal(queue[0].method, 'GET');
  queue.shift().resolve({
    sets: [
      { provider: 'feishu', rules: fullRules(true), include_private: false, include_unanswered: false },
      { provider: 'zoom', rules: fullRules(false), include_private: false, include_unanswered: false }
    ]
  });
  await flushMicrotasks();
  assert.equal(rm.ruleSets[0].rules[0].on, true);
  assert.equal(rm.revisionForProvider('zoom'), zoomRevAfterSimultaneous);

  // Malformed GET leaves existing ruleSets intact, sets baselineCurrent=false & canMutate=false, and surfaces unknown error
  const badGet = rm.refresh(mockModel);
  queue.shift().resolve({ sets: [{ provider: 'feishu' }] });
  await badGet;
  assert.equal(rm.ruleSets.length, 2);
  assert.equal(rm.lastErrorCode, 'unknown');
  assert.equal(rm.baselineCurrent, false);
  assert.equal(rm.canMutate(), false);
  assert.equal(await rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'organizer', false), rm.confirmedRevisionForProvider('feishu')), null);
  assert.equal(queue.length, 0);

  // 2. P1-2: Replacement PUT is blocked while authoritative GET is loading; newer server privacy prefs survive & HTTP PUT failure rolls back
  const preGet = rm.refresh(mockModel);
  assert.equal(rm.loading, true);
  assert.equal(rm.canMutate(), false);
  const blockedWhileLoading = await rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'organizer', false), rm.confirmedRevisionForProvider('feishu'));
  assert.equal(blockedWhileLoading, null);
  assert.equal(queue.length, 1);
  assert.equal(rm.loading, true);
  queue.shift().resolve({
    sets: [{ provider: 'feishu', rules: fullRules(true), include_private: false, exclude_keywords: ['secret'] }]
  });
  await preGet;
  assert.equal(rm.loading, false);
  assert.equal(rm.baselineCurrent, true);
  assert.equal(rm.canMutate(), true);
  assert.equal(rm.ruleSets[0].includePrivate, false);
  assert.deepEqual(rm.ruleSets[0].excludeKeywords, ['secret']);

  const failPut = rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'organizer', false), rm.confirmedRevisionForProvider('feishu'));
  assert.equal(queue[0]?.method, 'GET');
  queue.shift().resolve({
    sets: [{ provider: 'feishu', rules: fullRules(true), include_private: false, exclude_keywords: ['secret'] }]
  });
  await flushMicrotasks();
  const failPutCall = queue.shift();
  assert.equal(failPutCall.method, 'PUT');
  assert.equal(failPutCall.body.include_private, false);
  assert.deepEqual(failPutCall.body.exclude_keywords, ['secret']);
  failPutCall.reject(new HttpFailure(503, 'unavailable', false, false, 'Backend offline'));
  await failPut;
  assert.equal(rm.savingProvider, '');
  assert.equal(rm.ruleSets[0].rules[0].on, true);
  assert.equal(rm.lastErrorCode, 'unavailable');
  assert.equal(rm.errorText, 'Backend offline');
  assert.equal(queue.length, 0);

  // 2b. Validation failure bumps provider UI revision so Toggle reverts cleanly
  const revBeforeValidationErr = rm.revisionForProvider('feishu');
  const invalidSave = await rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'title', true, []), rm.confirmedRevisionForProvider('feishu'));
  assert.equal(invalidSave, null);
  assert.equal(rm.validationError, 'title_keywords_required');
  assert.equal(rm.revisionForProvider('feishu') > revBeforeValidationErr, true);

  // 3. Same-provider malformed / provider-only PUT ACK rolls back and triggers authoritative GET:
  //    preserves error when reconciled server state does NOT match requested change, clears error when it confirms change (Astra P2-7)
  const badAckPut = rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'organizer', false), rm.confirmedRevisionForProvider('feishu'));
  queue.shift().resolve({
    sets: [{ provider: 'feishu', rules: fullRules(true), include_private: false, exclude_keywords: ['secret'] }]
  });
  await flushMicrotasks();
  queue.shift().resolve({ provider: 'feishu' });
  const badRes = await badAckPut;
  assert.equal(badRes, null);
  assert.equal(rm.ruleSets[0].rules[0].on, true);
  assert.equal(rm.lastErrorCode, 'unknown');
  assert.equal(queue[0]?.method, 'GET');
  queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
  await flushMicrotasks();
  assert.equal(rm.reconcileRequired, false);
  assert.equal(rm.lastErrorCode, 'unknown');

  const badAckConfirmedPut = rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'organizer', false), rm.confirmedRevisionForProvider('feishu'));
  queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
  await flushMicrotasks();
  queue.shift().resolve({ provider: 'feishu' });
  assert.equal(await badAckConfirmedPut, null);
  assert.equal(rm.lastErrorCode, 'unknown');
  assert.equal(queue[0]?.method, 'GET');
  queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
  await flushMicrotasks();
  assert.equal(rm.reconcileRequired, false);
  assert.equal(rm.lastErrorCode, '');
  // Restore organizer=true for downstream checks in Part A3
  const pRestoreOrg = rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'organizer', true), rm.confirmedRevisionForProvider('feishu'));
  queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
  await flushMicrotasks();
  queue.shift().resolve({ provider: 'feishu', rules: fullRules(true) });
  await pRestoreOrg;

  // 4. Connection generation change clears dirty state on refresh
  gen = 2;
  const rGen = rm.refresh(mockModel);
  assert.equal(rm.ruleSets.length, 0);
  queue.shift().resolve({ sets: [] });
  await rGen;

  // 5. Silent hide on 404/405/410/501 route absence & forbidden/403/meetings_off on BOTH GET and PUT + recovery
  for (const status of [404, 405, 410, 501]) {
    const rmLegacy = new MeetingsAutoJoinRulesModel();
    const pLegacy = rmLegacy.refresh(mockModel);
    queue.shift().reject(new HttpFailure(status, 'not_found', false, false, ''));
    await pLegacy;
    assert.equal(rmLegacy.unsupported, true);
    assert.equal(rmLegacy.isAvailable(mockModel), false);
    assert.equal(rmLegacy.lastErrorCode, '');
    assert.equal(rmLegacy.errorText, '');

    // PUT route absence also marks unsupported silently and rolls back
    const rmPutLegacy = new MeetingsAutoJoinRulesModel();
    const pSeed = rmPutLegacy.refresh(mockModel);
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await pSeed;
    const pPutLegacy = rmPutLegacy.saveRuleSet(mockModel, rules.withUpdatedRule(rmPutLegacy.ruleSets[0], 'organizer', true), rmPutLegacy.confirmedRevisionForProvider('feishu'));
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();
    queue.shift().reject(new HttpFailure(status, '', false, false, ''));
    assert.equal(await pPutLegacy, null);
    assert.equal(rmPutLegacy.unsupported, true);
    assert.equal(rmPutLegacy.ruleSets.length, 0);
    assert.equal(rmPutLegacy.lastErrorCode, '');
  }
  for (const [status, code] of [[403, 'forbidden'], [403, 'custom_forbidden'], [409, 'meetings_off']]) {
    const rmHide = new MeetingsAutoJoinRulesModel();
    const pHide = rmHide.refresh(mockModel);
    queue.shift().reject(new HttpFailure(status, code, false, false, ''));
    await pHide;
    assert.equal(rmHide.hiddenByError, true);
    assert.equal(rmHide.isAvailable(mockModel), false);
    rmHide.reset();
    const pRecover = rmHide.refresh(mockModel);
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await pRecover;
    assert.equal(rmHide.hiddenByError, false);
    assert.equal(rmHide.isAvailable(mockModel), true);

    // PUT 403 / meetings_off also sets hiddenByError and clears sets
    const pPutHide = rmHide.saveRuleSet(mockModel, rules.withUpdatedRule(rmHide.ruleSets[0], 'organizer', true), rmHide.confirmedRevisionForProvider('feishu'));
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();
    queue.shift().reject(new HttpFailure(status, code, false, false, ''));
    assert.equal(await pPutHide, null);
    assert.equal(rmHide.hiddenByError, true);
    assert.equal(rmHide.ruleSets.length, 0);
  }

  // 6. P1-5: Ambiguous PUT failure (resultUnknown/resultPending) latches reconcileRequired, blocks blind PUTs, and clears once GET succeeds
  const rmRec = new MeetingsAutoJoinRulesModel();
  const pSeedRec = rmRec.refresh(mockModel);
  queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
  await pSeedRec;
  const pAmbigPut = rmRec.saveRuleSet(mockModel, rules.withUpdatedRule(rmRec.ruleSets[0], 'organizer', true), rmRec.confirmedRevisionForProvider('feishu'));
  queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
  await flushMicrotasks();
  queue.shift().reject(new HttpFailure(0, 'timeout', true, false, ''));
  assert.equal(await pAmbigPut, null);
  assert.equal(rmRec.reconcileRequired, true);
  // Follow-up reconciliation GET queued automatically; fails once -> still blocked
  assert.equal(queue.length, 1);
  assert.equal(queue[0].method, 'GET');
  // Further blind PUT while reconcileRequired is true returns null with 0 requests
  assert.equal(await rmRec.saveRuleSet(mockModel, rules.withUpdatedRule(rmRec.ruleSets[0], 'accepted', true), rmRec.confirmedRevisionForProvider('feishu')), null);
  assert.equal(queue.length, 1);
  queue.shift().reject(new HttpFailure(503, 'unavailable', false, false, ''));
  await flushMicrotasks();
  assert.equal(rmRec.reconcileRequired, true);
  assert.equal(await rmRec.saveRuleSet(mockModel, rules.withUpdatedRule(rmRec.ruleSets[0], 'accepted', true), rmRec.confirmedRevisionForProvider('feishu')), null);
  assert.equal(queue.length, 0);
  // Authoritative GET succeeds -> reflects server state (organizer=true), unblocks writes, and bumps reconciledRevision
  const revBeforeReconcile = rmRec.reconciledRevision;
  const pReconcileOk = rmRec.refresh(mockModel);
  queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
  await pReconcileOk;
  assert.equal(rmRec.reconcileRequired, false);
  assert.equal(rmRec.reconciledRevision, revBeforeReconcile + 1);
  assert.equal(rmRec.ruleSets[0].rules[0].on, true);

  // Ordinary GET when reconcileRequired === false does NOT bump reconciledRevision
  const pNormalGet = rmRec.refresh(mockModel);
  queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
  await pNormalGet;
  assert.equal(rmRec.reconciledRevision, revBeforeReconcile + 1);

  // resultPending: true + failed reconcile GET keeps reconcileRequired latched until GET succeeds
  const pPendingPut = rmRec.saveRuleSet(mockModel, rules.withUpdatedRule(rmRec.ruleSets[0], 'organizer', false), rmRec.confirmedRevisionForProvider('feishu'));
  queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
  await flushMicrotasks();
  queue.shift().reject(new HttpFailure(0, 'pending', false, true, ''));
  assert.equal(await pPendingPut, null);
  assert.equal(rmRec.reconcileRequired, true);
  assert.equal(queue[0]?.method, 'GET');
  queue.shift().reject(new HttpFailure(500, 'unavailable', false, false, ''));
  await flushMicrotasks();
  assert.equal(rmRec.reconcileRequired, true);
  assert.equal(rmRec.lastErrorCode, 'unavailable');
  assert.equal(await rmRec.saveRuleSet(mockModel, rules.withUpdatedRule(rmRec.ruleSets[0], 'accepted', true), rmRec.confirmedRevisionForProvider('feishu')), null);
  assert.equal(queue.length, 0);
  const pPendingRecOk = rmRec.refresh(mockModel);
  queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
  await pPendingRecOk;
  assert.equal(rmRec.reconcileRequired, false);
  assert.equal(rmRec.lastErrorCode, '');
  assert.equal(rmRec.reconciledRevision, revBeforeReconcile + 2);

  // Malformed PUT ACK + failed reconcile GET also keeps reconcileRequired latched until GET succeeds
  const pBadAckLock = rmRec.saveRuleSet(mockModel, rules.withUpdatedRule(rmRec.ruleSets[0], 'organizer', true), rmRec.confirmedRevisionForProvider('feishu'));
  queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
  await flushMicrotasks();
  queue.shift().resolve({ provider: 'feishu' });
  assert.equal(await pBadAckLock, null);
  assert.equal(rmRec.reconcileRequired, true);
  assert.equal(queue[0]?.method, 'GET');
  queue.shift().reject(new HttpFailure(503, 'unavailable', false, false, ''));
  await flushMicrotasks();
  assert.equal(await rmRec.saveRuleSet(mockModel, rules.withUpdatedRule(rmRec.ruleSets[0], 'accepted', true), rmRec.confirmedRevisionForProvider('feishu')), null);
  assert.equal(queue.length, 0);
  const pBadAckRecOk = rmRec.refresh(mockModel);
  queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
  await pBadAckRecOk;
  assert.equal(rmRec.reconcileRequired, false);
  assert.equal(rmRec.reconciledRevision, revBeforeReconcile + 3);

  // Carbon P2-1: clearValidationError clears title_keywords_required + invalid_request while leaving real HTTP error intact
  await rmRec.saveRuleSet(mockModel, rules.withUpdatedRule(rmRec.ruleSets[0], 'title', true, []), rmRec.confirmedRevisionForProvider('feishu'));
  assert.equal(rmRec.validationError, 'title_keywords_required');
  assert.equal(rmRec.lastErrorCode, 'invalid_request');
  rmRec.clearValidationError();
  assert.equal(rmRec.validationError, '');
  assert.equal(rmRec.lastErrorCode, '');

  // Carbon Nit-2: refresh clears loading=false in finally even when model.owns flips mid-flight
  const pFlipRefresh = rmRec.refresh(mockModel);
  assert.equal(rmRec.loading, true);
  const flipCall = queue.shift();
  gen += 1;
  flipCall.resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
  await pFlipRefresh;
  assert.equal(rmRec.loading, false);

  // R12 Astra P1-4: Stale rendered ruleSet / outdated baseline revision MUST NOT overwrite newer confirmed baseline
  const rmGuard = new MeetingsAutoJoinRulesModel();
  const pSetA = rmGuard.refresh(mockModel);
  queue.shift().resolve({
    sets: [{ provider: 'feishu', rules: fullRules(false), include_private: true, include_unanswered: false, exclude_keywords: [] }]
  });
  await pSetA;
  const staleSetA = rmGuard.ruleSets[0];
  const staleRev = rmGuard.confirmedRevisionForProvider('feishu');
  const pSetB = rmGuard.refresh(mockModel);
  queue.shift().resolve({
    sets: [{ provider: 'feishu', rules: fullRules(false), include_private: false, include_unanswered: false, exclude_keywords: ['secret'] }]
  });
  await pSetB;
  assert.notEqual(rmGuard.confirmedRevisionForProvider('feishu'), staleRev);
  const uiRevBeforeReject = rmGuard.revisionForProvider('feishu');
  assert.equal(await rmGuard.saveRuleSet(mockModel, rules.withUpdatedRule(staleSetA, 'organizer', true), staleRev), null);
  assert.equal(await rmGuard.setRuleEnabled(mockModel, 'feishu', staleRev, 'organizer', true), null);
  assert.equal(await rmGuard.setExclusionFlag(mockModel, 'feishu', staleRev, 'private', false), null);
  assert.equal(queue.length, 0);
  assert.equal(rmGuard.ruleSets[0].includePrivate, false);
  assert.deepEqual(rmGuard.ruleSets[0].excludeKeywords, ['secret']);
  assert.ok(rmGuard.revisionForProvider('feishu') > uiRevBeforeReject);

  // Current baseline revision succeeds cleanly via field-scoped helper without touching includePrivate/excludeKeywords
  const curRev = rmGuard.confirmedRevisionForProvider('feishu');
  const pFieldPut = rmGuard.setRuleEnabled(mockModel, 'feishu', curRev, 'organizer', true);
  const preGetCall = queue.shift();
  assert.equal(preGetCall.method, 'GET');
  preGetCall.resolve({
    sets: [{
      provider: 'feishu',
      rules: fullRules(false),
      include_private: false,
      include_unanswered: false,
      exclude_keywords: ['secret']
    }]
  });
  await flushMicrotasks();
  const fieldPutCall = queue.shift();
  assert.equal(fieldPutCall.method, 'PUT');
  assert.equal(fieldPutCall.body.include_private, false);
  assert.deepEqual(fieldPutCall.body.exclude_keywords, ['secret']);
  fieldPutCall.resolve({
    provider: 'feishu',
    rules: fullRules(true),
    include_private: false,
    include_unanswered: false,
    exclude_keywords: ['secret']
  });
  assert.ok(await pFieldPut);
  assert.equal(rmGuard.ruleSets[0].rules[0].on, true);
  assert.notEqual(rmGuard.confirmedRevisionForProvider('feishu'), curRev);
});

test('Part A4: MeetingsBookingModel separates operation lanes, isolates retries & join/booking exclusion, and enforces scope fencing', async () => {
  const queue = [];
  let gen = 1;
  let scope = 'hub-a';
  const mockModel = {
    connected: true,
    demo: false,
    features: ['meetings_join'],
    connectionGeneration: () => gen,
    scope: () => scope,
    owns: (g, s) => g === gen && s === scope,
    repo: () => ({
      call: (path, method, body) => {
        const d = deferred();
        queue.push({ path, method, body, ...d });
        return d.promise;
      }
    })
  };

  const bm = new MeetingsBookingModel();
  const drainEventsRefresh = async (
    events = [
      { provider: 'feishu', event_id: 'e1', title: 'Sync', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' },
      { provider: 'feishu', event_id: 'ev-B', title: 'B', start: '2026-12-18T11:00:00Z', end: '2026-12-18T12:00:00Z' },
      { provider: 'feishu', event_id: 'ev-pass', title: 'Pass', start: '2026-12-18T12:00:00Z', end: '2026-12-18T13:00:00Z' },
      { provider: 'feishu', event_id: 'ev-wait', title: 'Wait', start: '2026-12-18T13:00:00Z', end: '2026-12-18T14:00:00Z' }
    ],
    providers = [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant' }]
  ) => {
    await flushMicrotasks();
    while (queue.some((c) => c.path.startsWith('/api/v1/meetings/upcoming'))) {
      const idxUp = queue.findIndex((c) => c.path.startsWith('/api/v1/meetings/upcoming'));
      queue.splice(idxUp, 1)[0].resolve({ providers, events, until: '2026-12-25T00:00:00Z' });
      await flushMicrotasks();
      const idxBk = queue.findIndex((c) => c.path === '/api/v1/meetings/bookings');
      if (idxBk >= 0) {
        queue.splice(idxBk, 1)[0].resolve({
          bookings: [{ id: 'bk-1', provider: 'feishu', repeat: 'series', source: 'owner', next: { event_id: 'ev-1', start: '2026-12-18T10:00:00Z' }, created_at: '2026-12-18T00:00:00Z' }]
        });
        await flushMicrotasks();
      }
    }
  };
  // 1. Atomic refresh: if second GET fails, upcoming events are NOT half-published
  const failHalf = bm.refresh(mockModel);
  queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'needs_grant' }], events: [{ provider: 'feishu', event_id: 'half', title: 'Half', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], until: '2026-12-31T00:00:00Z' });
  await flushMicrotasks();
  queue.shift().reject(new HttpFailure(500, 'unavailable', false, false, ''));
  await failHalf;
  assert.equal(bm.events.length, 0);

  // Full refresh succeeds and clears prior error
  const fullOk = bm.refresh(mockModel);
  queue.shift().resolve({
    providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant' }],
    events: [
      { provider: 'feishu', event_id: 'e1', title: 'Sync', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' },
      { provider: 'feishu', event_id: 'ev-B', title: 'B', start: '2026-12-18T11:00:00Z', end: '2026-12-18T12:00:00Z' },
      { provider: 'feishu', event_id: 'ev-pass', title: 'Pass', start: '2026-12-18T12:00:00Z', end: '2026-12-18T13:00:00Z' },
      { provider: 'feishu', event_id: 'ev-wait', title: 'Wait', start: '2026-12-18T13:00:00Z', end: '2026-12-18T14:00:00Z' }
    ],
    until: '2026-12-25T00:00:00Z'
  });
  await flushMicrotasks();
  queue.shift().resolve({
    bookings: [{ id: 'bk-1', provider: 'feishu', repeat: 'series', source: 'owner', next: { event_id: 'ev-1', start: '2026-12-18T10:00:00Z' }, created_at: '2026-12-18T00:00:00Z' }]
  });
  await fullOk;
  assert.equal(bm.events.length, 4);
  assert.equal(bm.bookings.length, 1);
  assert.equal(bm.bookingsLoaded, true);
  assert.equal(bm.lastErrorCode, '');

  // 2. Concurrent join and calendar grant run in independent lanes
  const beforeAttempt = bm.activeJoinAttemptId;
  const joinP = bm.joinByInput(mockModel, 'https://meet.example.com/A');
  assert.equal(bm.activeJoinAttemptId > beforeAttempt, true);
  const joinCall = queue.shift();
  const grantP = bm.requestCalendarGrant(mockModel, bm.providers[1]);
  const grantCall = queue.shift();
  grantCall.resolve({ link: 'https://auth.example.com/grant' });
  const link = await grantP;
  assert.equal(link, 'https://auth.example.com/grant');
  joinCall.resolve({ join_id: 'jn-A', provider: 'feishu', state: 'failed', action: 'passcode' });
  const joinResA = await joinP;
  assert.equal(joinResA?.joinId, 'jn-A');
  assert.equal(bm.canStartJoin(), true);
  await drainEventsRefresh();

  // 3. P0-1: Meeting A failed with passcode, then Meeting B POST fails at HTTP layer -> must NEVER retry A's passcode against B
  const joinBP = bm.joinOccurrence(mockModel, 'feishu', 'ev-B');
  assert.equal(bm.activeJoin, null);
  assert.equal(bm.isJoinBusy(), true);
  queue.shift().reject(new HttpFailure(500, 'unavailable', false, false, ''));
  await joinBP;
  assert.equal(bm.activeJoin, null);
  assert.equal(bm.isJoinBusy(), false);
  const retryAfterB = await bm.retryLastJoin(mockModel, 'secret-passcode');
  assert.equal(retryAfterB, null);
  assert.equal(queue.length, 0);

  // 4. P0-3 & waiting->failed retry: while waiting, canStartJoin() blocks new joins; poll failure unlocks retryLastJoin; cancel clears lastJoinTarget
  const joinPassWaitP = bm.joinOccurrence(mockModel, 'feishu', 'ev-pass');
  queue.shift().resolve({ join_id: 'jn-pass', provider: 'feishu', state: 'waiting' });
  await joinPassWaitP;
  await drainEventsRefresh();
  assert.equal(bm.canStartJoin(), false);
  assert.equal(await bm.joinOccurrence(mockModel, 'feishu', 'ev-blocked'), null);
  assert.equal(await bm.joinByInput(mockModel, 'blocked-while-waiting'), null);
  assert.equal(queue.length, 0);
  const pollPassFailP = bm.pollActiveJoin(mockModel);
  queue.shift().resolve({ join_id: 'jn-pass', provider: 'feishu', state: 'failed', action: 'passcode' });
  await pollPassFailP;
  await drainEventsRefresh();
  assert.equal(bm.canStartJoin(), true);
  const retryPassP = bm.retryLastJoin(mockModel, '4321');
  const retryPassCall = queue.shift();
  assert.equal(retryPassCall.method, 'POST');
  assert.equal(retryPassCall.path, '/api/v1/meetings/join');
  assert.deepEqual(retryPassCall.body, { provider: 'feishu', event_id: 'ev-pass', passcode: '4321' });
  retryPassCall.resolve({ join_id: 'jn-pass-2', provider: 'feishu', state: 'joined' });
  await retryPassP;
  await drainEventsRefresh();
  assert.equal(await bm.retryLastJoin(mockModel, '9999'), null);

  const joinWaitP = bm.joinOccurrence(mockModel, 'feishu', 'ev-wait');
  assert.equal(bm.isJoinBusy(), true);
  assert.equal(await bm.cancelActiveJoin(mockModel), false);
  assert.equal(await bm.pollActiveJoin(mockModel), null);
  assert.equal(queue.length, 1);
  queue.shift().resolve({ join_id: 'jn-wait', provider: 'feishu', state: 'waiting' });
  await joinWaitP;
  await drainEventsRefresh();
  assert.equal(bm.isJoinBusy(), false);
  assert.equal(bm.canStartJoin(), false);

  const pollWaitP = bm.pollActiveJoin(mockModel);
  const stalePollCall = queue.shift();
  assert.equal(stalePollCall.path, '/api/v1/meetings/joins/jn-wait');
  const cancelWaitP = bm.cancelActiveJoin(mockModel);
  assert.equal(bm.isJoinBusy(), true);
  assert.equal(await bm.pollActiveJoin(mockModel), null);
  assert.equal(await bm.joinByInput(mockModel, '123456789'), null);
  const cancelJoinCall = queue.shift();
  assert.equal(cancelJoinCall.method, 'DELETE');
  assert.equal(cancelJoinCall.path, '/api/v1/meetings/joins/jn-wait');
  // Resolve stale poll BEFORE or AFTER cancel -> must not overwrite cancelled state
  stalePollCall.resolve({ join_id: 'jn-wait', provider: 'feishu', state: 'waiting', message: 'stale' });
  assert.equal(await pollWaitP, null);
  cancelJoinCall.resolve({ join_id: 'jn-wait', provider: 'feishu', state: 'cancelled' });
  assert.equal(await cancelWaitP, true);
  assert.equal(bm.activeJoin?.state, 'cancelled');
  assert.equal(bm.isJoinBusy(), false);
  assert.equal(await bm.retryLastJoin(mockModel, '1234'), null);
  await drainEventsRefresh();

  // Poll clears previous error on success, and 404 not_found clears activeJoin + retry target
  const jn404P = bm.joinByInput(mockModel, '987654321');
  queue.shift().resolve({ join_id: 'jn-404', provider: 'feishu', state: 'waiting' });
  await jn404P;
  await drainEventsRefresh();
  const pollErrP = bm.pollActiveJoin(mockModel);
  queue.shift().reject(new HttpFailure(500, 'unavailable', false, false, ''));
  await pollErrP;
  assert.equal(bm.lastErrorCode, 'unavailable');
  const pollOkP = bm.pollActiveJoin(mockModel);
  queue.shift().resolve({ join_id: 'jn-404', provider: 'feishu', state: 'waiting' });
  await pollOkP;
  assert.equal(bm.lastErrorCode, '');
  const pollGoneP = bm.pollActiveJoin(mockModel);
  queue.shift().reject(new HttpFailure(404, 'not_found', false, false, ''));
  assert.equal(await pollGoneP, null);
  assert.equal(bm.activeJoin, null);
  assert.equal(bm.lastErrorCode, '');
  assert.equal(await bm.retryLastJoin(mockModel, '1'), null);
  await drainEventsRefresh();

  // 5. P0-2: bookTyped / bookOccurrence / skipBookingOccurrence / cancelBooking share bookingBusy lock cleanly
  const typedStart = futureIso(2);
  const bookTypedP = bm.bookTyped(mockModel, 'https://meet.example.com/future', typedStart, '1234');
  assert.equal(bm.isBookingBusy(), true);
  assert.equal(await bm.cancelBooking(mockModel, 'bk-1', 'series'), false);
  assert.equal(await bm.skipBookingOccurrence(mockModel, 'bk-1', 'ev-1'), null);
  const bookCall = queue.shift();
  assert.equal(bookCall.method, 'POST');
  assert.equal(bookCall.path, '/api/v1/meetings/bookings');
  assert.deepEqual(bookCall.body, { input: 'https://meet.example.com/future', start: typedStart, passcode: '1234' });
  bookCall.resolve({ id: 'bk-new', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { start: typedStart } });
  await flushMicrotasks();
  assert.equal(queue[0]?.path, '/api/v1/meetings/upcoming?days=14');
  queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
  await flushMicrotasks();
  queue.shift().resolve({ bookings: [{ id: 'bk-new', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { start: typedStart } }] });
  const createdBooking = await bookTypedP;
  assert.equal(createdBooking?.id, 'bk-new');
  assert.equal(bm.isBookingBusy(), false);

  // Explicit bookOccurrence and cancelBooking paths & repeat query params, plus 404/not_found reconciliation
  const seedBookE1P = bm.refresh(mockModel);
  queue.shift().resolve({
    providers: [{ provider: 'feishu', calendar: 'ready' }],
    events: [{ provider: 'feishu', event_id: 'e1', title: 'E1', start: futureIso(1), end: futureIso(2), repeating: false }],
    until: futureIso(14)
  });
  await flushMicrotasks();
  queue.shift().resolve({ bookings: [] });
  await seedBookE1P;
  const bookOccP = bm.bookOccurrence(mockModel, 'feishu', 'e1', 'once');
  const bookOccCall = queue.shift();
  assert.equal(bookOccCall.method, 'POST');
  assert.equal(bookOccCall.path, '/api/v1/meetings/bookings');
  assert.deepEqual(bookOccCall.body, { provider: 'feishu', event_id: 'e1', repeat: 'once' });
  bookOccCall.resolve({ id: 'bk-occ', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'e1', start: futureIso(1) } });
  await flushMicrotasks();
  queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
  await flushMicrotasks();
  queue.shift().resolve({ bookings: [{ id: 'bk-occ', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'e1', start: futureIso(1) } }] });
  assert.equal((await bookOccP)?.id, 'bk-occ');

  const cancelOkP = bm.cancelBooking(mockModel, 'bk-occ', 'once');
  const cancelOkCall = queue.shift();
  assert.equal(cancelOkCall.method, 'DELETE');
  assert.equal(cancelOkCall.path, '/api/v1/meetings/bookings/bk-occ?repeat=once');
  cancelOkCall.resolve({ bookings: [] });
  await flushMicrotasks();
  queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
  await flushMicrotasks();
  queue.shift().resolve({ bookings: [] });
  assert.equal(await cancelOkP, true);

  const cancelGoneP = bm.cancelBooking(mockModel, 'bk-gone', 'series');
  const cancelGoneCall = queue.shift();
  assert.equal(cancelGoneCall.path, '/api/v1/meetings/bookings/bk-gone?repeat=series');
  cancelGoneCall.reject(new HttpFailure(404, 'not_found', false, false, ''));
  assert.equal(await cancelGoneP, false);
  assert.equal(bm.lastErrorCode, 'booking_changed');
  assert.equal(queue[0]?.path, '/api/v1/meetings/upcoming?days=14');
  queue.shift().resolve({ providers: [], events: [], until: '2026-12-31T00:00:00Z' });
  await flushMicrotasks();
  queue.shift().resolve({ bookings: [] });
  await flushMicrotasks();

  // Reverse ordering: skip in flight blocks bookOccurrence & cancelBooking, and releases cleanly on reject (409 or 404/not_found)
  const skipP = bm.skipBookingOccurrence(mockModel, 'bk-1', 'ev-1');
  assert.equal(bm.isBookingBusy(), true);
  assert.equal(await bm.bookOccurrence(mockModel, 'feishu', 'e1', 'once'), null);
  assert.equal(await bm.cancelBooking(mockModel, 'bk-1', 'series'), false);
  const skipCall = queue.shift();
  assert.equal(skipCall.method, 'POST');
  assert.equal(skipCall.path, '/api/v1/meetings/bookings/bk-1/skip');
  assert.deepEqual(skipCall.body, { event_id: 'ev-1' });
  skipCall.reject(new HttpFailure(404, 'not_found', false, false, ''));
  assert.equal(await skipP, null);
  assert.equal(bm.isBookingBusy(), false);
  assert.equal(bm.lastErrorCode, 'booking_changed');
  assert.equal(queue[0]?.path, '/api/v1/meetings/upcoming?days=14');
  queue.shift().resolve({ providers: [], events: [], until: '2026-12-31T00:00:00Z' });
  await flushMicrotasks();
  queue.shift().resolve({ bookings: [] });
  await flushMicrotasks();

  // 6. P1-7: Scope/reset change DURING post-mutation refresh returns null and never bumps new scope revision
  const seedResetE1P = bm.refresh(mockModel);
  queue.shift().resolve({
    providers: [{ provider: 'feishu', calendar: 'ready' }],
    events: [{ provider: 'feishu', event_id: 'e1', title: 'E1', start: futureIso(1), end: futureIso(2), repeating: true }],
    until: futureIso(14)
  });
  await flushMicrotasks();
  queue.shift().resolve({ bookings: [] });
  await seedResetE1P;
  const bookResetP = bm.bookOccurrence(mockModel, 'feishu', 'e1', 'series');
  queue.shift().resolve({ id: 'bk-s', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z' });
  await flushMicrotasks();
  bm.reset();
  const revAfterReset = bm.dataRevision;
  queue.shift().resolve({ providers: [], events: [], until: '2026-12-31T00:00:00Z' });
  assert.equal(await bookResetP, null);
  assert.equal(bm.dataRevision, revAfterReset);
  queue.length = 0;

  // 7. P1-6: Scope change WITHOUT intervening refresh blocks all cached-target actions
  const primeP = bm.refresh(mockModel);
  queue.shift().resolve({
    providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant' }],
    events: [{ provider: 'feishu', event_id: 'e1', title: 'Sync', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }],
    until: '2026-12-25T00:00:00Z'
  });
  await flushMicrotasks();
  queue.shift().resolve({ bookings: [{ id: 'bk-1', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z' }] });
  await primeP;
  const failJoinScopeP = bm.joinOccurrence(mockModel, 'feishu', 'e1');
  queue.shift().resolve({ join_id: 'jn-old', provider: 'feishu', state: 'failed', action: 'passcode' });
  await failJoinScopeP;
  await drainEventsRefresh();
  scope = 'hub-b';
  assert.equal(await bm.retryLastJoin(mockModel, '1234'), null);
  assert.equal(await bm.pollActiveJoin(mockModel), null);
  assert.equal(await bm.cancelActiveJoin(mockModel), false);
  assert.equal(await bm.joinOccurrence(mockModel, 'feishu', 'e1'), null);
  assert.equal(await bm.bookOccurrence(mockModel, 'feishu', 'e1', 'once'), null);
  assert.equal(await bm.cancelBooking(mockModel, 'bk-1', 'series'), false);
  assert.equal(await bm.skipBookingOccurrence(mockModel, 'bk-1', 'e1'), null);
  await bm.loadMoreUpcoming(mockModel);
  assert.equal(await bm.requestCalendarGrant(mockModel, { provider: 'feishu', calendar: 'needs_grant', grantPending: false, grantLink: '' }), '');
  assert.equal(queue.length, 0);

  // 8. P2-1: forbidden / meetings_off hide & recovery
  for (const [status, code] of [[403, 'forbidden'], [409, 'meetings_off']]) {
    scope = 'hub-c';
    gen += 1;
    const hideP = bm.refresh(mockModel);
    queue.shift().reject(new HttpFailure(status, code, false, false, ''));
    await hideP;
    assert.equal(bm.hiddenByError, true);
    assert.equal(bm.isAvailable(mockModel), false);
    bm.reset();
    const okP = bm.refresh(mockModel);
    queue.shift().resolve({ providers: [], events: [], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({ bookings: [] });
    await okP;
    assert.equal(bm.hiddenByError, false);
    assert.equal(bm.isAvailable(mockModel), true);
  }

  // 9. P1-5: authEpoch prevents stale in-flight refresh resolved AFTER 403/meetings_off hide from clearing hiddenByError or repopulating data
  const inflightRefreshP = bm.refresh(mockModel);
  queue.shift().resolve({
    providers: [{ provider: 'feishu', calendar: 'ready' }],
    events: [{ provider: 'feishu', event_id: 'stale-ev', title: 'Stale', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }],
    until: '2026-12-31T00:00:00Z'
  });
  await flushMicrotasks();
  const staleBookingsCall = queue.shift();
  const hideMutP = bm.bookTyped(mockModel, 'https://meet.example.com/auth-epoch', futureIso(3));
  queue.shift().reject(new HttpFailure(403, 'forbidden', false, false, ''));
  await hideMutP;
  assert.equal(bm.hiddenByError, true);
  assert.equal(bm.bookingsLoaded, false);
  staleBookingsCall.resolve({
    bookings: [{ id: 'stale-bk', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' }]
  });
  await inflightRefreshP;
  assert.equal(bm.hiddenByError, true);
  assert.equal(bm.isAvailable(mockModel), false);
  assert.equal(bm.bookings.length, 0);
  assert.equal(bm.bookingsLoaded, false);
  assert.equal(bm.bookingsSnapshotCurrent, false);

  // 10. P0-1: Authorization invalidation fences concurrent grant, join, poll, cancelJoin, and booking DELETE/POST lanes
  // 10a: Concurrent grant + 403 booking failure -> stale grant resolves with link, must return '' & clear lastGrantLink
  {
    const bmLane = new MeetingsBookingModel();
    const pInit = bmLane.refresh(mockModel);
    queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'needs_grant' }], events: [{ provider: 'feishu', event_id: 'ev1', title: 'M', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({ bookings: [{ id: 'bk-live', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' }] });
    await pInit;
    const pGrantStale = bmLane.requestCalendarGrant(mockModel, bmLane.providers[0]);
    const grantCallStale = queue.shift();
    const pBook403 = bmLane.bookTyped(mockModel, 'https://meet.example.com/grant-403', futureIso(3));
    queue.shift().reject(new HttpFailure(403, 'forbidden', false, false, ''));
    await pBook403;
    grantCallStale.resolve({ link: 'https://auth.example.com/stale' });
    assert.equal(await pGrantStale, '');
    assert.equal(bmLane.lastGrantLink, '');
    assert.equal(bmLane.hiddenByError, true);
  }
  // 10b: Concurrent join & cancelBooking + 409/meetings_off -> neither restores activeJoin/bookings nor starts follow-up GET
  {
    const bmLane = new MeetingsBookingModel();
    const pInit = bmLane.refresh(mockModel);
    queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ provider: 'feishu', event_id: 'ev1', title: 'M', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({ bookings: [{ id: 'bk-1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' }] });
    await pInit;
    const pJoinStale = bmLane.joinOccurrence(mockModel, 'feishu', 'ev1');
    const joinCallStale = queue.shift();
    const pDelOff = bmLane.cancelBooking(mockModel, 'bk-1', 'once');
    queue.shift().reject(new HttpFailure(409, 'meetings_off', false, false, ''));
    await pDelOff;
    joinCallStale.resolve({ join_id: 'jn-stale', provider: 'feishu', state: 'joined' });
    assert.equal(await pJoinStale, null);
    assert.equal(bmLane.activeJoin, null);
    assert.equal(bmLane.isJoinBusy(), false);
    assert.equal(queue.length, 0);
  }
  // 10c: Concurrent poll/cancelJoin & stale DELETE surviving bookings when another lane hits 403
  {
    const bmLane = new MeetingsBookingModel();
    const pInit = bmLane.refresh(mockModel);
    queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ provider: 'feishu', event_id: 'ev1', title: 'M', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({ bookings: [{ id: 'bk-1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' }] });
    await pInit;
    const pJn = bmLane.joinOccurrence(mockModel, 'feishu', 'ev1');
    queue.shift().resolve({ join_id: 'jn-live', provider: 'feishu', state: 'waiting' });
    await pJn;
    await drainEventsRefresh([]);
    const pPollStale = bmLane.pollActiveJoin(mockModel);
    const pollCallStale = queue.shift();
    const pDelStale = bmLane.cancelBooking(mockModel, 'bk-1', 'once');
    const delCallStale = queue.shift();
    const pSkip403 = bmLane.skipBookingOccurrence(mockModel, 'bk-1', '');
    // skipBookingOccurrence blocked by bookingBusy -> test bookTyped + pollActiveJoin against grant 403
    assert.equal(await pSkip403, null);
    const pJoinFail403 = bmLane.cancelActiveJoin(mockModel);
    queue.shift().reject(new HttpFailure(403, 'forbidden', false, false, ''));
    assert.equal(await pJoinFail403, false);
    pollCallStale.resolve({ join_id: 'jn-live', provider: 'feishu', state: 'waiting' });
    assert.equal(await pPollStale, null);
    delCallStale.resolve({ bookings: [{ id: 'bk-stale', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' }] });
    assert.equal(await pDelStale, false);
    assert.equal(bmLane.bookings.length, 0);
    assert.equal(bmLane.isBookingBusy(), false);
    assert.equal(queue.length, 0);
  }

  // 11. P1-3 & P2-7: Model rejects cached rule cancel (0 calls), allows rule skip '{}' payload, and DELETE preserves returned bookings
  {
    const bmRule = new MeetingsBookingModel();
    const pInit = bmRule.refresh(mockModel);
    queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({
      bookings: [
        { id: 'bk-rule', provider: 'feishu', repeat: 'once', source: 'rule', rule: 'organizer', next: { event_id: 'ev-r', start: '2026-12-18T10:00:00Z' }, created_at: '2026-12-18T00:00:00Z' },
        { id: 'bk-owner', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' },
        { id: 'bk-other', provider: 'feishu', repeat: 'series', source: 'chat', created_at: '2026-12-18T00:00:00Z' }
      ]
    });
    await pInit;
    assert.equal(await bmRule.cancelBooking(mockModel, 'bk-rule', 'once'), false);
    assert.equal(queue.length, 0);

    const pRuleSkip = bmRule.skipBookingOccurrence(mockModel, 'bk-rule', '');
    const ruleSkipCall = queue.shift();
    assert.equal(ruleSkipCall.method, 'POST');
    assert.equal(ruleSkipCall.path, '/api/v1/meetings/bookings/bk-rule/skip');
    assert.deepEqual(ruleSkipCall.body, {});
    ruleSkipCall.resolve({ id: 'bk-rule', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({ bookings: [{ id: 'bk-owner', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' }, { id: 'bk-other', provider: 'feishu', repeat: 'series', source: 'chat', created_at: '2026-12-18T00:00:00Z' }] });
    await pRuleSkip;

    const pDelKeep = bmRule.cancelBooking(mockModel, 'bk-owner', 'once');
    queue.shift().resolve({ bookings: [{ id: 'bk-other', provider: 'feishu', repeat: 'series', source: 'chat', created_at: '2026-12-18T00:00:00Z' }] });
    await flushMicrotasks();
    assert.equal(bmRule.bookings.map((b) => b.id).join(','), 'bk-other');
    queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({ bookings: [{ id: 'bk-other', provider: 'feishu', repeat: 'series', source: 'chat', created_at: '2026-12-18T00:00:00Z' }] });
    assert.equal(await pDelKeep, true);
  }

  // 12. P1-4: Failed cancelActiveJoin (503) preserves lastJoinTarget so poll->failed(passcode) can retry; 404 clears it
  {
    const bmJoin = new MeetingsBookingModel();
    const pInit = bmJoin.refresh(mockModel);
    queue.shift().resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }],
      events: [{ provider: 'feishu', event_id: 'ev-retry', title: 'Retry', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }],
      until: '2026-12-31T00:00:00Z'
    });
    await flushMicrotasks();
    queue.shift().resolve({ bookings: [] });
    await pInit;
    const pJ = bmJoin.joinOccurrence(mockModel, 'feishu', 'ev-retry');
    queue.shift().resolve({ join_id: 'jn-r1', provider: 'feishu', state: 'waiting' });
    await pJ;
    await drainEventsRefresh([{ provider: 'feishu', event_id: 'ev-retry', title: 'Retry', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'waiting' }], [{ provider: 'feishu', calendar: 'ready' }]);
    const pDel503 = bmJoin.cancelActiveJoin(mockModel);
    queue.shift().reject(new HttpFailure(503, 'unavailable', false, false, ''));
    assert.equal(await pDel503, false);
    const pPollFail = bmJoin.pollActiveJoin(mockModel);
    queue.shift().resolve({ join_id: 'jn-r1', provider: 'feishu', state: 'failed', action: 'passcode' });
    await pPollFail;
    await drainEventsRefresh([{ provider: 'feishu', event_id: 'ev-retry', title: 'Retry', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'failed' }], [{ provider: 'feishu', calendar: 'ready' }]);
    const pRetryOk = bmJoin.retryLastJoin(mockModel, '4321');
    const retryCall = queue.shift();
    assert.equal(retryCall.method, 'POST');
    assert.equal(retryCall.path, '/api/v1/meetings/join');
    assert.deepEqual(retryCall.body, { provider: 'feishu', event_id: 'ev-retry', passcode: '4321' });
    retryCall.resolve({ join_id: 'jn-r2', provider: 'feishu', state: 'waiting' });
    await pRetryOk;
    await drainEventsRefresh([{ provider: 'feishu', event_id: 'ev-retry', title: 'Retry', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'waiting' }], [{ provider: 'feishu', calendar: 'ready' }]);
    const pDel404 = bmJoin.cancelActiveJoin(mockModel);
    queue.shift().reject(new HttpFailure(404, 'not_found', false, false, ''));
    assert.equal(await pDel404, false);
    await drainEventsRefresh([{ provider: 'feishu', event_id: 'ev-retry', title: 'Retry', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], [{ provider: 'feishu', calendar: 'ready' }]);
    assert.equal(bmJoin.activeJoin, null);
    assert.equal(await bmJoin.retryLastJoin(mockModel, '4321'), null);
  }

  // 13. P2-2 & P2-4: Empty intermediate window continues pagination up to MAX_UPCOMING_PAGES; bookingsSnapshotCurrent stays false across unrelated error resets
  {
    const bmPage = new MeetingsBookingModel();
    const pInit = bmPage.refresh(mockModel);
    queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ provider: 'feishu', event_id: 'e1', title: 'W1', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], until: '2026-12-25T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({ bookings: [] });
    await pInit;
    assert.equal(bmPage.bookingsSnapshotCurrent, true);

    // Failed refresh clears bookingsSnapshotCurrent; subsequent pollActiveJoin keeps refresh error isolated & does NOT mark bookings snapshot current
    const pJWait = bmPage.joinOccurrence(mockModel, 'feishu', 'e1');
    queue.shift().resolve({ join_id: 'jn-snap', provider: 'feishu', state: 'waiting' });
    await pJWait;
    await drainEventsRefresh();
    const pFailRef = bmPage.refresh(mockModel);
    assert.equal(bmPage.loading, true);
    assert.equal(bmPage.bookingsSnapshotCurrent, true);
    queue.shift().reject(new HttpFailure(500, 'unavailable', false, false, ''));
    await flushMicrotasks();
    queue.shift().reject(new HttpFailure(500, 'unavailable', false, false, ''));
    await pFailRef;
    assert.equal(bmPage.lastErrorCode, 'unavailable');
    assert.equal(bmPage.bookingsSnapshotCurrent, false);
    const pPollClearErr = bmPage.pollActiveJoin(mockModel);
    queue.shift().resolve({ join_id: 'jn-snap', provider: 'feishu', state: 'joined' });
    await pPollClearErr;
    assert.equal(bmPage.lastErrorCode, 'unavailable');
    assert.equal(bmPage.bookingsSnapshotCurrent, false);
    await drainEventsRefresh(
      [{ provider: 'feishu', event_id: 'e1', title: 'W1', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }],
      [{ provider: 'feishu', calendar: 'ready' }]
    );

    // Empty intermediate window keeps advancing `until`, then MAX_UPCOMING_PAGES caps pagination
    const pMoreEmpty = bmPage.loadMoreUpcoming(mockModel);
    queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2027-01-08T00:00:00Z' });
    await pMoreEmpty;
    assert.equal(bmPage.until, '2027-01-08T00:00:00Z');
    const pMorePopulated = bmPage.loadMoreUpcoming(mockModel);
    queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ provider: 'feishu', event_id: 'e3', title: 'W3', start: '2027-01-10T10:00:00Z', end: '2027-01-10T11:00:00Z' }], until: '2027-01-22T00:00:00Z' });
    await pMorePopulated;
    assert.equal(bmPage.events.map((e) => e.eventId).join(','), 'e1,e3');
    for (let page = 4; page <= MeetingsBookingModel.MAX_UPCOMING_PAGES; page += 1) {
      const nextDay = String(10 + page).padStart(2, '0');
      const pNext = bmPage.loadMoreUpcoming(mockModel);
      queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: `2027-02-${nextDay}T00:00:00Z` });
      await pNext;
    }
    assert.equal(bmPage.until, '');
  }

  // 14. Astra P2-4: Independent cross-lane authorization fences (loadMore, skip, cancelJoin, live poll) & owns-flip loading reset
  {
    const runAuthRace = async (scenario) => {
      const bmRace = new MeetingsBookingModel();
      const pInit = bmRace.refresh(mockModel);
      queue.shift().resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant' }],
        events: [{ provider: 'feishu', event_id: 'ev1', title: 'Race', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }],
        until: '2026-12-25T00:00:00Z'
      });
      await flushMicrotasks();
      queue.shift().resolve({
        bookings: [{ id: 'bk-1', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z' }]
      });
      await pInit;
      await scenario(bmRace);
      assert.equal(bmRace.hiddenByError, true);
      assert.equal(bmRace.loading, false);
      assert.equal(bmRace.loadingMore, false);
      assert.equal(bmRace.isJoinBusy(), false);
      assert.equal(bmRace.isBookingBusy(), false);
      assert.equal(queue.length, 0);
    };

    // 14a. loadMoreUpcoming in flight + join hits 403
    await runAuthRace(async (bmRace) => {
      const pMore = bmRace.loadMoreUpcoming(mockModel);
      const moreCall = queue.shift();
      const pJoin403 = bmRace.joinOccurrence(mockModel, 'feishu', 'ev1');
      queue.shift().reject(new HttpFailure(403, 'forbidden', false, false, ''));
      await pJoin403;
      moreCall.resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ provider: 'feishu', event_id: 'ev2', title: 'Stale', start: '2026-12-26T10:00:00Z', end: '2026-12-26T11:00:00Z' }], until: '2027-01-01T00:00:00Z' });
      await pMore;
      assert.equal(bmRace.events.length, 0);
      assert.equal(bmRace.until, '');
    });

    // 14b. unblocked skipBookingOccurrence in flight + grant hits 403
    await runAuthRace(async (bmRace) => {
      const pSkip = bmRace.skipBookingOccurrence(mockModel, 'bk-1', 'ev1');
      const skipCall = queue.shift();
      const pGrant403 = bmRace.requestCalendarGrant(mockModel, bmRace.providers[1]);
      queue.shift().reject(new HttpFailure(403, 'forbidden', false, false, ''));
      await pGrant403;
      skipCall.resolve({ id: 'bk-1', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z' });
      assert.equal(await pSkip, null);
    });

    // 14c. live pollActiveJoin (without cancelActiveJoin) + grant hits 403 -> no join restored
    await runAuthRace(async (bmRace) => {
      const pJoinWait = bmRace.joinOccurrence(mockModel, 'feishu', 'ev1');
      queue.shift().resolve({ join_id: 'jn-live', provider: 'feishu', state: 'waiting' });
      await pJoinWait;
      await drainEventsRefresh([]);
      const pLivePoll = bmRace.pollActiveJoin(mockModel);
      const livePollCall = queue.shift();
      const pGrant403 = bmRace.requestCalendarGrant(mockModel, bmRace.providers[1]);
      queue.shift().reject(new HttpFailure(403, 'forbidden', false, false, ''));
      await pGrant403;
      livePollCall.resolve({ join_id: 'jn-live', provider: 'feishu', state: 'joined' });
      assert.equal(await pLivePoll, null);
      assert.equal(bmRace.activeJoin, null);
    });
  }

  // 15. Astra P1-2: suspendForHide preserves waiting typed-join handle & clears non-waiting; P2-2 not_found error & reconcile; P2-3 DELETE dataRevision bump
  {
    const bmHide = new MeetingsBookingModel();
    const pInit = bmHide.refresh(mockModel);
    queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({ bookings: [] });
    await pInit;

    // 404/not_found on joinByInput surfaces localized error and triggers upcoming refresh
    const pJoinMissing = bmHide.joinByInput(mockModel, 'https://meet.example.com/missing');
    queue.shift().reject(new HttpFailure(404, 'not_found', false, false, ''));
    assert.equal(await pJoinMissing, null);
    assert.equal(bmHide.lastErrorCode, 'not_found');
    assert.equal(bookings.meetingsErrorStringKey(bmHide.lastErrorCode), 'meetings_generic_failed');
    assert.equal(queue[0]?.path, '/api/v1/meetings/upcoming?days=14');
    queue.shift().resolve({ providers: [], events: [], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({ bookings: [] });
    await flushMicrotasks();

    // waiting typed join -> suspendForHide() preserves activeJoin & lastJoinTarget -> resume poll -> fail(passcode) -> retry OR cancel
    const pTypedWait = bmHide.joinByInput(mockModel, 'https://meet.example.com/typed-wait');
    queue.shift().resolve({ join_id: 'jn-typed', provider: 'feishu', state: 'waiting' });
    await pTypedWait;
    const pInflightPoll = bmHide.pollActiveJoin(mockModel);
    const hiddenPollCall = queue.shift();
    assert.equal(bmHide.suspendForHide(), true);
    assert.equal(bmHide.canStartJoin(), false);
    hiddenPollCall.resolve({ join_id: 'jn-typed', provider: 'feishu', state: 'joined' });
    assert.equal(await pInflightPoll, null);
    assert.equal(bmHide.activeJoin?.state, 'waiting');
    const pResumePoll = bmHide.pollActiveJoin(mockModel);
    queue.shift().resolve({ join_id: 'jn-typed', provider: 'feishu', state: 'failed', action: 'passcode' });
    await pResumePoll;
    const pRetryTyped = bmHide.retryLastJoin(mockModel, '7788');
    const retryTypedCall = queue.shift();
    assert.equal(retryTypedCall.method, 'POST');
    assert.deepEqual(retryTypedCall.body, { provider: 'feishu', input: 'https://meet.example.com/typed-wait', passcode: '7788' });
    retryTypedCall.resolve({ join_id: 'jn-typed-2', provider: 'feishu', state: 'joined' });
    await pRetryTyped;
    // Non-waiting activeJoin -> suspendForHide() returns false and resets
    assert.equal(bmHide.suspendForHide(), false);
    assert.equal(bmHide.activeJoin, null);

    // P2-3: cancelBooking bumps dataRevision immediately after DELETE snapshot even when subsequent refresh rejects 500
    const pSeedTwo = bmHide.refresh(mockModel);
    queue.shift().resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({
      bookings: [
        { id: 'bk-a', provider: 'feishu', repeat: 'once', source: 'owner', overlaps: ['bk-b'], created_at: '2026-12-18T00:00:00Z' },
        { id: 'bk-b', provider: 'feishu', repeat: 'once', source: 'owner', overlaps: ['bk-a'], overlap_first: true, created_at: '2026-12-18T00:00:00Z' }
      ]
    });
    await pSeedTwo;
    const revBeforeDel = bmHide.dataRevision;
    const pCancelFailRef = bmHide.cancelBooking(mockModel, 'bk-a', 'once');
    queue.shift().resolve({
      bookings: [{ id: 'bk-b', provider: 'feishu', repeat: 'once', source: 'owner', overlaps: [], overlap_first: false, created_at: '2026-12-18T00:00:00Z' }]
    });
    await flushMicrotasks();
    assert.equal(bmHide.dataRevision > revBeforeDel, true);
    assert.deepEqual(bmHide.bookings.map((b) => [b.id, b.overlaps.length]), [['bk-b', 0]]);
    queue.shift().reject(new HttpFailure(500, 'unavailable', false, false, ''));
    await flushMicrotasks();
    queue.shift().reject(new HttpFailure(500, 'unavailable', false, false, ''));
    assert.equal(await pCancelFailRef, true);

    // Carbon Nit-2: refresh clears loading=false when model.owns flips mid-flight
    const pOwnsFlip = bmHide.refresh(mockModel);
    assert.equal(bmHide.loading, true);
    const ownsFlipCall = queue.shift();
    gen += 1;
    ownsFlipCall.resolve({ providers: [], events: [], until: '2026-12-31T00:00:00Z' });
    await pOwnsFlip;
    assert.equal(bmHide.loading, false);
  }
});

test('Part A5: MeetingsSessionCoordinator handles in-flight join/rules hide, occurrence joinState sync, grant A vs B fencing, and 4-state calendar empty guard', async () => {
  const queue = [];
  let gen = 1;
  let scope = 'hub-coord';
  const mockModel = {
    connected: true,
    demo: false,
    features: ['meetings_join'],
    connectionGeneration: () => gen,
    scope: () => scope,
    owns: (g, s) => g === gen && s === scope,
    repo: () => ({
      call: (path, method, body) => {
        const d = deferred();
        queue.push({ path, method, body, ...d });
        return d.promise;
      }
    })
  };
  const fullRules = (orgOn = false) => [
    { kind: 'organizer', on: orgOn },
    { kind: 'title', on: false },
    { kind: 'accepted', on: false }
  ];
  const takeFrom = (q, pathPrefix) => {
    const idx = q.findIndex((c) => c.path.startsWith(pathPrefix));
    assert.ok(idx >= 0, `expected ${pathPrefix}, queue has: ${q.map((c) => c.path).join(', ')}`);
    return q.splice(idx, 1)[0];
  };
  const drainRefresh = async (q, providers = [{ provider: 'feishu', calendar: 'ready' }], events = [], bookingsArr = []) => {
    const up = takeFrom(q, '/api/v1/meetings/upcoming');
    up.resolve({ providers, events, until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    const bk = takeFrom(q, '/api/v1/meetings/bookings');
    bk.resolve({ bookings: bookingsArr });
    await flushMicrotasks();
  };

  // 1. P1-1 & P2-2: Hide during in-flight joinByInput POST + stale grant_link cleared -> POST returns waiting silently -> restore polls & cancels
  {
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let transientClears = 0;
    let fullClears = 0;
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: '1|hub-coord' };

    coord.syncLifecycle(mockModel, ctx, () => { transientClears += 1; }, () => { fullClears += 1; });
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'needs_grant', grant_link: 'https://stale.example/g' }], [], []);
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();
    assert.equal(bm.providers.length, 1);

    const pJoinPost = bm.joinByInput(mockModel, 'https://meet.example.com/hidden-post');
    const joinCall = queue.shift();
    // Hide while join POST is still in flight
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: '1|hub-coord' };
    coord.syncLifecycle(mockModel, ctx, () => { transientClears += 1; }, () => { fullClears += 1; });
    assert.equal(transientClears, 1);
    assert.equal(bm.providers.length, 0);
    assert.equal(bm.lastGrantLink, '');
    assert.equal(bm.canStartJoin(), false);
    // POST settles while hidden -> waiting join handle preserved, 0 hidden refreshes triggered
    joinCall.resolve({ join_id: 'jn-hidden', provider: 'feishu', state: 'waiting' });
    const hiddenJoin = await pJoinPost;
    assert.equal(hiddenJoin?.joinId, 'jn-hidden');
    assert.equal(queue.length, 0);
    // Restore -> refresh + auto pollActiveJoin
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: '1|hub-coord' };
    coord.syncLifecycle(mockModel, ctx, () => { transientClears += 1; }, () => { fullClears += 1; });
    assert.equal(queue[0].path, '/api/v1/meetings/upcoming?days=14');
    assert.equal(queue[1].path, '/api/v1/meetings/rules');
    assert.equal(queue[2].path, '/api/v1/meetings/joins/jn-hidden');
    const pollRestore = queue.splice(2, 1)[0];
    const rulesRestore = queue.splice(1, 1)[0];
    await drainRefresh(queue);
    rulesRestore.resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    pollRestore.resolve({ join_id: 'jn-hidden', provider: 'feishu', state: 'waiting' });
    await flushMicrotasks();
    // Restored waiting join can now be stopped cleanly
    const pCancelRestored = bm.cancelActiveJoin(mockModel);
    takeFrom(queue, '/api/v1/meetings/joins/jn-hidden').resolve({ join_id: 'jn-hidden', provider: 'feishu', state: 'cancelled' });
    assert.equal(await pCancelRestored, true);
    assert.equal(bm.canStartJoin(), true);
    // Owner change while hidden discards an in-flight join POST cleanly
    const pJoinOwnerSwap = bm.joinByInput(mockModel, 'https://meet.example.com/owner-swap');
    const swapCall = queue.shift();
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: '1|hub-coord' };
    coord.syncLifecycle(mockModel, ctx, () => { transientClears += 1; }, () => { fullClears += 1; });
    gen += 1;
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: '2|hub-coord' };
    coord.syncLifecycle(mockModel, ctx, () => { transientClears += 1; }, () => { fullClears += 1; });
    swapCall.resolve({ join_id: 'jn-old-gen', provider: 'feishu', state: 'waiting' });
    assert.equal(await pJoinOwnerSwap, null);
    assert.equal(bm.activeJoin, null);
  }

  // 2. R11 P1-3 & Nit-2: Restore during in-flight rules PUT queues deferred GET across all 5 settlement outcomes
  for (const mode of ['success', 'definitive_fail', 'ambiguous', 'malformed_ack', 'failed_deferred_get']) {
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };

    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(queue);
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    const pPut = rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'organizer', true), rm.confirmedRevisionForProvider('feishu'));
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();
    const putCall = takeFrom(queue, '/api/v1/meetings/rules');
    assert.equal(putCall.method, 'PUT');
    // Hide while PUT is in flight -> rules PUT barrier preserved
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    // Restore BEFORE PUT settles -> bookings refreshes; rules GET is DEFERRED (0 pre-commit GETs), 2nd PUT blocked
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(queue);
    assert.equal(queue.length, 0);
    assert.equal(await rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'accepted', true), rm.confirmedRevisionForProvider('feishu')), null);
    assert.equal(queue.length, 0);

    const revBefore = rm.reconciledRevision;
    if (mode === 'success') {
      putCall.resolve({ provider: 'feishu', rules: fullRules(true) });
      assert.ok(await pPut);
      // Exactly 1 deferred rules GET queued right after successful PUT settlement
      assert.equal(queue.length, 1);
      assert.equal(queue[0].method, 'GET');
      assert.equal(queue[0].path, '/api/v1/meetings/rules');
      queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(true), include_private: true }] });
      await flushMicrotasks();
      assert.equal(rm.ruleSets[0].includePrivate, true);
      assert.equal(rm.baselineCurrent, true);
    } else if (mode === 'definitive_fail') {
      putCall.reject(new HttpFailure(503, 'unavailable', false, false, ''));
      assert.equal(await pPut, null);
      assert.equal(rm.ruleSets[0].rules[0].on, false);
      // Definitive fail MUST still issue the 1 restore-deferred GET and preserve unavailable while GET runs
      assert.equal(queue.length, 1);
      assert.equal(queue[0].method, 'GET');
      queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false), include_private: true }] });
      await flushMicrotasks();
      assert.equal(rm.lastErrorCode, 'unavailable');
      assert.equal(rm.ruleSets[0].includePrivate, true);
      assert.equal(rm.baselineCurrent, true);
    } else if (mode === 'ambiguous') {
      putCall.reject(new HttpFailure(0, 'timeout', true, false, ''));
      await pPut;
      coord.onRulesReconcileStateChanged();
      assert.equal(bm.ruleBookingsCurrent, false);
      assert.equal(queue.length, 1);
      assert.equal(queue[0].path, '/api/v1/meetings/rules');
      queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
      await flushMicrotasks();
      assert.equal(rm.reconcileRequired, false);
      assert.equal(rm.reconciledRevision, revBefore + 1);
      coord.onRulesReconciled(mockModel, ctx);
      await drainRefresh(queue);
      assert.equal(bm.bookingsSnapshotCurrent, true);
      assert.equal(bm.ruleBookingsCurrent, true);
    } else if (mode === 'malformed_ack') {
      putCall.resolve({ provider: 'feishu' });
      assert.equal(await pPut, null);
      assert.equal(rm.reconcileRequired, true);
      assert.equal(queue.length, 1);
      assert.equal(queue[0].method, 'GET');
      queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
      await flushMicrotasks();
      assert.equal(rm.reconcileRequired, false);
      assert.equal(rm.reconciledRevision, revBefore + 1);
    } else {
      putCall.resolve({ provider: 'feishu', rules: fullRules(true) });
      await pPut;
      assert.equal(queue.length, 1);
      queue.shift().reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
      assert.equal(rm.baselineCurrent, false);
      assert.equal(rm.canMutate(), false);
      assert.equal(await rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'accepted', true), rm.confirmedRevisionForProvider('feishu')), null);
      assert.equal(queue.length, 0);
      const pRecRules = rm.refresh(mockModel);
      takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
      await pRecRules;
      assert.equal(rm.baselineCurrent, true);
    }
    assert.equal(queue.length, 0);
  }

  // 3. P1-3: Occurrence joinState updates immutably on joined / failed / cancelled, and skips refresh on waiting->waiting poll
  {
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    const ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'ev-sync', title: 'Sync', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], []);
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();
    assert.equal(bm.events[0].joinState, '');

    const pJ = bm.joinOccurrence(mockModel, 'feishu', 'ev-sync');
    queue.shift().resolve({ join_id: 'jn-s1', provider: 'feishu', state: 'waiting' });
    await pJ;
    assert.equal(bm.events[0].joinState, 'waiting');
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'ev-sync', title: 'Sync', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'waiting' }], []);

    // Unchanged waiting->waiting poll does NOT queue an unnecessary upcoming refresh
    const pSamePoll = bm.pollActiveJoin(mockModel);
    queue.shift().resolve({ join_id: 'jn-s1', provider: 'feishu', state: 'waiting' });
    await pSamePoll;
    assert.equal(queue.length, 0);

    // Cancel updates occurrence joinState -> 'cancelled' immediately and refreshes
    const pCancel = bm.cancelActiveJoin(mockModel);
    queue.shift().resolve({ join_id: 'jn-s1', provider: 'feishu', state: 'cancelled' });
    assert.equal(await pCancel, true);
    assert.equal(bm.events[0].joinState, 'cancelled');
    await drainRefresh(queue);
  }

  // 4. P2-1, P2-3, P2-4 & Opus P2-3/P2-4: grant A vs cached link B, hide/http fences, 4 calendar states, stale cancelJoin, and event not_found->booking_changed
  {
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(
      queue,
      [
        { provider: 'feishu', calendar: 'needs_grant' },
        { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://zoom.example/resume' },
        { provider: 'bad', calendar: 'needs_grant', grant_pending: true, grant_link: 'http://insecure.example/g' }
      ],
      [{ provider: 'feishu', event_id: 'ev-gone', title: 'Gone', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }],
      []
    );
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    // Grant A POST in flight -> cached HTTPS link B opened -> only B opens, late A fenced out
    const openedLinks = [];
    const pGrantA = coord.launchCalendarGrant(mockModel, bm.providers[0], () => ctx, async (u) => { openedLinks.push(u); });
    const grantACall = queue.shift();
    const openedB = await coord.launchCalendarGrant(mockModel, bm.providers[1], () => ctx, async (u) => { openedLinks.push(u); });
    assert.equal(openedB, true);
    grantACall.resolve({ link: 'https://feishu.example/stale-grant' });
    assert.equal(await pGrantA, false);
    assert.deepEqual(openedLinks, ['https://zoom.example/resume']);
    assert.equal(bm.lastGrantLink, 'https://zoom.example/resume');

    // Unsafe http:// resume link is rejected without launching or issuing a redundant pending POST;
    // a fresh needs_grant provider whose POST returns http:// is also blocked and surfaces calendar_grant_unavailable.
    assert.equal(await bm.requestCalendarGrant(mockModel, bm.providers[2]), '');
    assert.equal(bm.lastGrantLink, '');
    assert.equal(bm.lastErrorCode, 'calendar_grant_unavailable');
    assert.equal(await coord.launchCalendarGrant(mockModel, bm.providers[2], () => ctx, async (u) => { openedLinks.push(u); }), false);
    assert.equal(bm.lastErrorCode, 'calendar_grant_unavailable');
    assert.equal(queue.length, 0);
    const freshUnsafe = { provider: 'bad2', calendar: 'needs_grant', grantPending: false, grantLink: '' };
    const pFreshRefresh = bm.refresh(mockModel);
    queue.shift().resolve({ providers: [bm.providers[0], bm.providers[1], bm.providers[2], freshUnsafe], events: [], until: '2027-01-01T00:00:00Z' });
    await flushMicrotasks();
    queue.shift().resolve({ bookings: [] });
    await pFreshRefresh;
    const pFreshUnsafe = coord.launchCalendarGrant(mockModel, freshUnsafe, () => ctx, async (u) => { openedLinks.push(u); });
    const insecureCall = queue.shift();
    assert.equal(insecureCall.path, '/api/v1/meetings/calendar-grant');
    insecureCall.resolve({ link: 'http://still-insecure.example' });
    assert.equal(await pFreshUnsafe, false);
    assert.equal(bm.lastGrantLink, '');
    assert.equal(bm.lastErrorCode, 'calendar_grant_unavailable');

    // Visibility hide during grant POST blocks openLink
    const pGrantHide = coord.launchCalendarGrant(mockModel, bm.providers[0], () => ctx, async (u) => { openedLinks.push(u); });
    const grantHideCall = queue.shift();
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    grantHideCall.resolve({ link: 'https://feishu.example/after-hide' });
    assert.equal(await pGrantHide, false);
    assert.deepEqual(openedLinks, ['https://zoom.example/resume']);

    // Stale cancelActiveJoin settling after bookTyped 409/meetings_off returns false & restores nothing
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], []);
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();
    const pW = bm.joinByInput(mockModel, 'https://meet.example.com/cancel-race');
    queue.shift().resolve({ join_id: 'jn-cr', provider: 'feishu', state: 'waiting' });
    await pW;
    const pCancelStale = bm.cancelActiveJoin(mockModel);
    const cancelStaleCall = queue.shift();
    const pBookOff = bm.bookTyped(mockModel, 'https://meet.example.com/x', futureIso(3));
    queue.shift().reject(new HttpFailure(409, 'meetings_off', false, false, ''));
    await pBookOff;
    cancelStaleCall.resolve({ join_id: 'jn-cr', provider: 'feishu', state: 'cancelled' });
    assert.equal(await pCancelStale, false);
    assert.equal(bm.activeJoin, null);
    assert.equal(bm.isJoinBusy(), false);
    assert.equal(queue.length, 0);

    // P2-3: canShowNoMatchedRuleBookings across 4 calendar states
    assert.equal(rules.canShowNoMatchedRuleBookings('feishu', [{ provider: 'feishu', calendar: 'ready', grantPending: false, grantLink: '' }], true, true, false, '', false, ''), true);
    assert.equal(rules.canShowNoMatchedRuleBookings('feishu', [{ provider: 'feishu', calendar: 'needs_grant', grantPending: false, grantLink: '' }], true, true, false, '', false, ''), false);
    assert.equal(rules.canShowNoMatchedRuleBookings('feishu', [{ provider: 'feishu', calendar: 'unavailable', grantPending: false, grantLink: '' }], true, true, false, '', false, ''), false);
    assert.equal(rules.canShowNoMatchedRuleBookings('feishu', [], true, true, false, '', false, ''), false);

    // Opus P2-4: bookOccurrence 404/not_found remaps to booking_changed; bookTyped keeps not_found
    bm.reset();
    const pBookPrep = bm.refresh(mockModel);
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'ev-gone', title: 'Gone', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], []);
    await pBookPrep;
    const pOccGone = bm.bookOccurrence(mockModel, 'feishu', 'ev-gone', 'once');
    queue.shift().reject(new HttpFailure(404, 'not_found', false, false, ''));
    await pOccGone;
    assert.equal(bm.lastErrorCode, 'booking_changed');
    await drainRefresh(queue);
    const pTypedGone = bm.bookTyped(mockModel, 'https://meet.example.com/missing', futureIso(3));
    queue.shift().reject(new HttpFailure(404, 'not_found', false, false, ''));
    await pTypedGone;
    assert.equal(bm.lastErrorCode, 'not_found');
    await drainRefresh(queue);
  }

  // 5. R9 P1-1: Idle hide keeps scopeOwner & compose drafts for same-owner restore, and clears on owner swap or feature removal
  {
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let draft = { link: '', start: '' };
    const onClearTransient = () => {};
    const onClearAll = () => { draft = { link: '', start: '' }; };

    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, onClearTransient, onClearAll);
    await drainRefresh(queue);
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    draft = { link: 'https://meet.example.com/draft-a', start: '2026-12-20T11:00:00Z' };
    // Idle hide + same-owner restore preserves drafts
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, onClearTransient, onClearAll);
    assert.equal(coord.scopeOwner, `${gen}|${scope}`);
    assert.equal(draft.link, 'https://meet.example.com/draft-a');
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, onClearTransient, onClearAll);
    assert.equal(draft.link, 'https://meet.example.com/draft-a');
    await drainRefresh(queue);
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    // Idle hide -> owner change -> restore clears owner A's draft
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, onClearTransient, onClearAll);
    gen += 1;
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, onClearTransient, onClearAll);
    assert.deepEqual(draft, { link: '', start: '' });
    assert.equal(coord.scopeOwner, '');
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, onClearTransient, onClearAll);
    await drainRefresh(queue);
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    // Idle hide -> feature removal -> restore clears draft
    draft = { link: 'https://meet.example.com/draft-feat', start: '2026-12-20T12:00:00Z' };
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, onClearTransient, onClearAll);
    mockModel.features = [];
    coord.syncLifecycle(mockModel, ctx, onClearTransient, onClearAll);
    assert.deepEqual(draft, { link: '', start: '' });
    mockModel.features = ['meetings_join'];
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, onClearTransient, onClearAll);
    assert.deepEqual(draft, { link: '', start: '' });
    await drainRefresh(queue);
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();
  }

  // 6. R9 P1-2: Restore-time race (/upcoming resolves 'waiting', terminal poll arrives while refresh awaits /bookings, old /bookings resolves)
  {
    for (const terminal of [
      { kind: 'joined', wire: { join_id: 'jn-race', provider: 'feishu', state: 'joined' }, want: 'joined' },
      { kind: 'failed', wire: { join_id: 'jn-race', provider: 'feishu', state: 'failed', reason: 'passcode' }, want: 'failed' },
      { kind: '404', wire: null, want: '' }
    ]) {
      const bm = new MeetingsBookingModel();
      const rm = new MeetingsAutoJoinRulesModel();
      const coord = new MeetingsSessionCoordinator(bm, rm);
      let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
      coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
      await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'ev-r1', title: 'Race', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], []);
      queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
      await flushMicrotasks();

      const pWait = bm.joinOccurrence(mockModel, 'feishu', 'ev-r1');
      queue.shift().resolve({ join_id: 'jn-race', provider: 'feishu', state: 'waiting' });
      await pWait;
      await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'ev-r1', title: 'Race', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'waiting' }], []);

      // Hide clears events while preserving waiting join; restore launches /upcoming, /rules, /joins/jn-race
      ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
      coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
      assert.equal(bm.events.length, 0);
      ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
      coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
      const restoreUpcoming = takeFrom(queue, '/api/v1/meetings/upcoming');
      takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
      const restorePoll = takeFrom(queue, '/api/v1/meetings/joins/jn-race');

      // Step A: /upcoming resolves with stale waiting snapshot -> old /bookings starts; events still []
      restoreUpcoming.resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }],
        events: [{ provider: 'feishu', event_id: 'ev-r1', title: 'Race', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'waiting' }],
        until: '2026-12-31T00:00:00Z'
      });
      await flushMicrotasks();
      const staleBookings = takeFrom(queue, '/api/v1/meetings/bookings');

      // Step B: terminal poll settles while old /bookings is still in flight -> queues superseding refresh!
      if (terminal.kind === '404') {
        restorePoll.reject(new HttpFailure(404, 'not_found', false, false, ''));
      } else {
        restorePoll.resolve(terminal.wire);
      }
      await flushMicrotasks();

      // Step C: stale /bookings resolves (must NOT publish waiting!) -> drain superseding refresh
      staleBookings.resolve({ bookings: [] });
      await flushMicrotasks();
      assert.equal(bm.events.length, 0);
      await drainRefresh(
        queue,
        [{ provider: 'feishu', calendar: 'ready' }],
        [{ provider: 'feishu', event_id: 'ev-r1', title: 'Race', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: terminal.want }],
        []
      );
      assert.equal(bm.events[0].joinState, terminal.want);
    }
  }

  // 7. R9 P1-3: Hide preserves in-flight booking create/skip/cancel barrier across restore-before-settle, hidden settle, and owner change
  {
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'ev-bk1', title: 'Weekly', start: futureIso(3), end: futureIso(4), repeating: true }],
      []
    );
    queue.shift().resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    // (a) Occurrence series create POST -> hide -> restore BEFORE settlement -> lock stays busy (blocks 2nd POST) -> POST settles -> refreshes bookings
    const pCreate = bm.bookOccurrence(mockModel, 'feishu', 'ev-bk1', 'series');
    const createCall = takeFrom(queue, '/api/v1/meetings/bookings');
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    assert.equal(bm.isBookingBusy(), true);
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], []);
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();
    assert.equal(bm.isBookingBusy(), true);
    assert.equal(await bm.bookTyped(mockModel, 'https://meet.example.com/bk-dup', futureIso(3)), null);
    assert.equal(queue.length, 0);
    const bkRow = {
      id: 'bk-1',
      provider: 'feishu',
      repeat: 'series',
      source: 'owner',
      title: 'Weekly',
      meeting_display: 'Weekly',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'ev-bk1', start: '2026-12-21T09:00:00Z', end: '2026-12-21T10:00:00Z' }
    };
    createCall.resolve(bkRow);
    await flushMicrotasks();
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], [bkRow]);
    const created = await pCreate;
    assert.equal(created?.id, 'bk-1');
    assert.equal(bm.isBookingBusy(), false);
    assert.equal(bm.bookings.length, 1);

    // (b1) Skip settles WHILE hidden -> 0 hidden GETs, lock released cleanly, restore fetches authoritative state
    const pSkip = bm.skipBookingOccurrence(mockModel, 'bk-1', 'ev-bk1');
    const skipCall = takeFrom(queue, '/api/v1/meetings/bookings/bk-1/skip');
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    assert.equal(bm.isBookingBusy(), true);
    const bkRowAdvanced = {
      ...bkRow,
      next: { event_id: 'ev-bk2', start: '2026-12-28T09:00:00Z', end: '2026-12-28T10:00:00Z' }
    };
    skipCall.resolve(bkRowAdvanced);
    const skipped = await pSkip;
    assert.equal(skipped?.id, 'bk-1');
    assert.equal(skipped?.next?.eventId, 'ev-bk2');
    assert.equal(queue.length, 0);
    assert.equal(bm.isBookingBusy(), false);
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], [bkRowAdvanced]);
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    // (b2) Cancel settles WHILE hidden -> bookings stay empty while hidden, 0 hidden GETs, restore sees cancelled state
    const pCancelBk = bm.cancelBooking(mockModel, 'bk-1', 'series');
    const cancelBkCall = takeFrom(queue, '/api/v1/meetings/bookings/bk-1?repeat=series');
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    assert.equal(bm.isBookingBusy(), true);
    cancelBkCall.resolve({ bookings: [] });
    assert.equal(await pCancelBk, true);
    assert.equal(bm.bookings.length, 0);
    assert.equal(queue.length, 0);
    assert.equal(bm.isBookingBusy(), false);
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], []);
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    // (c) Owner swap while hidden discards late booking settlement
    const pOwnerBk = bm.bookTyped(mockModel, 'https://meet.example.com/bk-swap', futureIso(3));
    const ownerBkCall = takeFrom(queue, '/api/v1/meetings/bookings');
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    gen += 1;
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    ownerBkCall.resolve(bkRow);
    assert.equal(await pOwnerBk, null);
    assert.equal(bm.bookings.length, 0);
    assert.equal(bm.isBookingBusy(), false);
  }

  // 8. R9 P2-1 (post-openLink fences & throws), P2-5 (pendingRefreshAfterSave consumed on restore GET), Nit-1 (table-driven occurrence joinState), Nit-2 (onRulesSaved)
  {
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(
      queue,
      [
        { provider: 'feishu', calendar: 'needs_grant' },
        { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://zoom.example/ok' }
      ],
      [
        { provider: 'feishu', event_id: 'ev-same', title: 'Feishu Same', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' },
        { provider: 'zoom', event_id: 'ev-same', title: 'Zoom Same', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'waiting' }
      ],
      []
    );
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    // P2-1: async rejection AFTER teardown is ignored; async rejection AFTER launch B is ignored; synchronous throw sets error when current
    const rej1 = deferred();
    const pRej1 = coord.launchCalendarGrant(mockModel, bm.providers[0], () => ctx, () => rej1.promise);
    takeFrom(queue, '/api/v1/meetings/calendar-grant').resolve({ link: 'https://feishu.example/g1' });
    await flushMicrotasks();
    coord.teardown(() => {});
    rej1.reject(new Error('open_failed_after_teardown'));
    assert.equal(await pRej1, false);
    assert.equal(bm.lastErrorCode, '');

    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(
      queue,
      [
        { provider: 'feishu', calendar: 'needs_grant' },
        { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://zoom.example/ok' }
      ],
      [
        { provider: 'feishu', event_id: 'ev-same', title: 'Feishu Same', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' },
        { provider: 'zoom', event_id: 'ev-same', title: 'Zoom Same', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'waiting' }
      ],
      []
    );
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    const rejA = deferred();
    const pLaunchRejA = coord.launchCalendarGrant(mockModel, bm.providers[1], () => ctx, () => rejA.promise);
    await flushMicrotasks();
    const pLaunchOkB = await coord.launchCalendarGrant(mockModel, bm.providers[1], () => ctx, async () => {});
    assert.equal(pLaunchOkB, true);
    rejA.reject(new Error('stale_launch_rejected'));
    assert.equal(await pLaunchRejA, false);
    assert.equal(bm.lastErrorCode, '');

    assert.equal(
      await coord.launchCalendarGrant(mockModel, bm.providers[1], () => ctx, () => { throw new Error('sync_open_fail'); }),
      false
    );
    assert.equal(bm.lastErrorCode, 'calendar_grant_unavailable');

    // P2-5: Ambiguous PUT settles while hidden -> restore GET clears pendingRefreshAfterSave -> next normal PUT emits 0 follow-up GETs
    const pAmbPut = rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'organizer', true), rm.confirmedRevisionForProvider('feishu'));
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();
    const ambPutCall = takeFrom(queue, '/api/v1/meetings/rules');
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    ambPutCall.reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbPut;
    assert.equal(rm.reconcileRequired, true);
    assert.equal(queue.length, 0);
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], bm.events, []);
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
    await flushMicrotasks();
    assert.equal(rm.reconcileRequired, false);
    const pFollowPut = rm.saveRuleSet(mockModel, rules.withUpdatedRule(rm.ruleSets[0], 'accepted', true), rm.confirmedRevisionForProvider('feishu'));
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ provider: 'feishu', rules: [{ kind: 'organizer', on: true }, { kind: 'title', on: false }, { kind: 'accepted', on: true }] });
    assert.ok(await pFollowPut);
    assert.equal(queue.length, 0);

    // Nit-2: onRulesSaved refreshes bookings only when visible and scope matches
    coord.onRulesSaved(mockModel, { ...ctx, visible: false });
    assert.equal(queue.length, 0);
    coord.onRulesSaved(mockModel, { ...ctx, scopeKey: '99|other' });
    assert.equal(queue.length, 0);
    coord.onRulesSaved(mockModel, ctx);
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [
        { provider: 'feishu', event_id: 'ev-same', title: 'Feishu Same', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' },
        { provider: 'zoom', event_id: 'ev-same', title: 'Zoom Same', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'waiting' }
      ],
      []
    );

    // Nit-1: Table-driven immediate occurrence joinState sync (immutable object replacement, cross-provider isolation, 404 clearing)
    const beforeEv = bm.events[0];
    const pImmJoined = bm.joinOccurrence(mockModel, 'feishu', 'ev-same');
    takeFrom(queue, '/api/v1/meetings/join').resolve({ join_id: 'jn-imm1', provider: 'feishu', state: 'joined' });
    await pImmJoined;
    assert.notEqual(bm.events[0], beforeEv);
    assert.equal(beforeEv.joinState, '');
    assert.equal(bm.events[0].joinState, 'joined');
    assert.equal(bm.events[1].joinState, 'waiting');
    bm.activeJoin = null;
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'ev-same', title: 'Feishu Same', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], []);

    const pImmFailed = bm.joinOccurrence(mockModel, 'feishu', 'ev-same');
    takeFrom(queue, '/api/v1/meetings/join').resolve({ join_id: 'jn-imm2', provider: 'feishu', state: 'failed', reason: 'ended' });
    await pImmFailed;
    assert.equal(bm.events[0].joinState, 'failed');
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'ev-same', title: 'Feishu Same', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], []);

    for (const pollCase of [
      { kind: 'joined', wire: { join_id: 'jn-t1', provider: 'feishu', state: 'joined' }, want: 'joined' },
      { kind: 'failed', wire: { join_id: 'jn-t1', provider: 'feishu', state: 'failed', reason: 'passcode' }, want: 'failed' },
      { kind: 'poll404', wire: null, want: '' },
      { kind: 'cancel404', wire: null, want: '' }
    ]) {
      const pStart = bm.joinOccurrence(mockModel, 'feishu', 'ev-same');
      takeFrom(queue, '/api/v1/meetings/join').resolve({ join_id: 'jn-t1', provider: 'feishu', state: 'waiting' });
      await pStart;
      assert.equal(bm.events[0].joinState, 'waiting');
      await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'ev-same', title: 'Feishu Same', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'waiting' }], []);
      if (pollCase.kind === 'cancel404') {
        const pC = bm.cancelActiveJoin(mockModel);
        takeFrom(queue, '/api/v1/meetings/joins/jn-t1').reject(new HttpFailure(404, 'not_found', false, false, ''));
        assert.equal(await pC, false);
      } else if (pollCase.kind === 'poll404') {
        const pP = bm.pollActiveJoin(mockModel);
        takeFrom(queue, '/api/v1/meetings/joins/jn-t1').reject(new HttpFailure(404, 'not_found', false, false, ''));
        assert.equal(await pP, null);
      } else {
        const pP = bm.pollActiveJoin(mockModel);
        takeFrom(queue, '/api/v1/meetings/joins/jn-t1').resolve(pollCase.wire);
        await pP;
      }
      assert.equal(bm.events[0].joinState, pollCase.want);
      if (pollCase.kind === 'joined') bm.activeJoin = null;
      await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'ev-same', title: 'Feishu Same', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], []);
    }
  }

  // 9. R10 P1-1 (booking reconcileRequired latch), P1-3 (local create/skip sync on refresh fail), P2-2 (lane error isolation), P2-3 (canLoadMoreUpcoming)
  {
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    const bkRule = {
      id: 'bk-r1',
      provider: 'feishu',
      repeat: 'once',
      source: 'rule',
      rule: 'organizer',
      title: 'Auto Org',
      meeting_display: 'Auto Org',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'ev-r1', start: '2026-12-21T09:00:00Z', end: '2026-12-21T10:00:00Z' }
    };
    const bkSeries = {
      id: 'bk-s1',
      provider: 'feishu',
      repeat: 'series',
      source: 'owner',
      title: 'Standup',
      meeting_display: 'Standup',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'ev-s1', start: '2026-12-22T09:00:00Z', end: '2026-12-22T10:00:00Z' }
    };
    const pSeedUp = takeFrom(queue, '/api/v1/meetings/upcoming');
    pSeedUp.resolve({
      providers: [{ provider: 'feishu', calendar: 'ready', grant_pending: false, grant_link: '' }, { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://zoom.example/ok' }],
      events: [{ provider: 'feishu', event_id: 'ev-occ-new', title: 'New Occ', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z' }],
      until: '2026-12-25T00:00:00Z'
    });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').resolve({ bookings: [bkRule, bkSeries] });
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    // P2-3: canLoadMoreUpcoming requires !loading && !loadingMore
    assert.equal(bm.canLoadMoreUpcoming(), true);
    const pRefCheck = bm.refresh(mockModel);
    assert.equal(bm.loading, true);
    assert.equal(bm.canLoadMoreUpcoming(), false);
    takeFrom(queue, '/api/v1/meetings/upcoming').resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://zoom.example/ok' }],
      events: [{ provider: 'feishu', event_id: 'ev-occ-new', title: 'New Occ', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z' }],
      until: '2026-12-25T00:00:00Z'
    });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').resolve({ bookings: [bkRule, bkSeries] });
    await pRefCheck;
    assert.equal(bm.canLoadMoreUpcoming(), true);

    // P1-3: skip rule booking with next:null followed by failed /upcoming removes local booking & sets bookingsSnapshotCurrent=false
    const pSkipRuleFailRef = bm.skipBookingOccurrence(mockModel, 'bk-r1', '');
    takeFrom(queue, '/api/v1/meetings/bookings/bk-r1/skip').resolve({
      id: 'bk-r1',
      provider: 'feishu',
      repeat: 'once',
      source: 'rule',
      rule: 'organizer',
      title: 'Auto Org',
      meeting_display: 'Auto Org',
      created_at: '2026-12-18T00:00:00Z'
    });
    await flushMicrotasks();
    assert.deepEqual(bm.bookings.map((b) => b.id), ['bk-s1']);
    assert.equal(bm.bookingsSnapshotCurrent, false);
    takeFrom(queue, '/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    const skippedRuleView = await pSkipRuleFailRef;
    assert.equal(skippedRuleView?.id, 'bk-r1');
    assert.deepEqual(bm.bookings.map((b) => b.id), ['bk-s1']);
    assert.equal(bm.bookingsSnapshotCurrent, false);

    // P1-3: skip series booking with updated next followed by failed /bookings replaces local booking with updated next
    const pSkipSeriesFailRef = bm.skipBookingOccurrence(mockModel, 'bk-s1', 'ev-s1');
    const bkSeriesSkipped = {
      ...bkSeries,
      next: { event_id: 'ev-s2', start: '2026-12-29T09:00:00Z', end: '2026-12-29T10:00:00Z' }
    };
    takeFrom(queue, '/api/v1/meetings/bookings/bk-s1/skip').resolve(bkSeriesSkipped);
    await flushMicrotasks();
    assert.equal(bm.bookings[0].next?.eventId, 'ev-s2');
    assert.equal(bm.bookingsSnapshotCurrent, false);
    takeFrom(queue, '/api/v1/meetings/upcoming').resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://zoom.example/ok' }],
      events: [{ provider: 'feishu', event_id: 'ev-occ-new', title: 'New Occ', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z' }],
      until: '2026-12-25T00:00:00Z'
    });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    const skippedSeriesView = await pSkipSeriesFailRef;
    assert.equal(skippedSeriesView?.next?.eventId, 'ev-s2');
    assert.equal(bm.bookings[0].next?.eventId, 'ev-s2');
    assert.equal(bm.bookingsSnapshotCurrent, false);

    // P1-3: bookOccurrence followed by failed /upcoming inserts booking locally and updates ev-occ-new.bookingId
    const pSeedOccSnap = bm.refresh(mockModel);
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://zoom.example/ok' }],
      [{ provider: 'feishu', event_id: 'ev-occ-new', title: 'New Occ', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z' }],
      [bkSeriesSkipped]
    );
    await pSeedOccSnap;
    const pBookOccFailRef = bm.bookOccurrence(mockModel, 'feishu', 'ev-occ-new', 'once');
    const bkOccCreated = {
      id: 'bk-occ1',
      provider: 'feishu',
      repeat: 'once',
      source: 'owner',
      title: 'New Occ',
      meeting_display: 'New Occ',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'ev-occ-new', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z' }
    };
    takeFrom(queue, '/api/v1/meetings/bookings').resolve(bkOccCreated);
    await flushMicrotasks();
    assert.equal(bm.bookings.some((b) => b.id === 'bk-occ1'), true);
    assert.equal(bm.events[0].bookingId, 'bk-occ1');
    assert.equal(bm.bookingsSnapshotCurrent, false);
    takeFrom(queue, '/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    const bookedOccView = await pBookOccFailRef;
    assert.equal(bookedOccView?.id, 'bk-occ1');
    assert.equal(bm.bookings.some((b) => b.id === 'bk-occ1'), true);
    assert.equal(bm.events[0].bookingId, 'bk-occ1');
    assert.equal(bm.bookingsSnapshotCurrent, false);

    // Authoritative recovery refresh restores bookingsSnapshotCurrent = true
    const pRecoverSnap = bm.refresh(mockModel);
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://zoom.example/ok' }],
      [{ provider: 'feishu', event_id: 'ev-occ-new', title: 'New Occ', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z', booking_id: 'bk-occ1' }],
      [bkSeriesSkipped, bkOccCreated]
    );
    await pRecoverSnap;
    assert.equal(bm.bookingsSnapshotCurrent, true);

    // P1-1: Ambiguous failures (resultUnknown/resultPending) on create, skip, and cancel lock bookings until authoritative refresh
    for (const ambCase of ['create', 'skip', 'cancel']) {
      let pAmb;
      if (ambCase === 'create') {
        pAmb = bm.bookTyped(mockModel, 'https://meet.example.com/amb-create', futureIso(3));
        takeFrom(queue, '/api/v1/meetings/bookings').reject(new HttpFailure(0, 'timeout', true, false, ''));
      } else if (ambCase === 'skip') {
        pAmb = bm.skipBookingOccurrence(mockModel, 'bk-s1', 'ev-s2');
        takeFrom(queue, '/api/v1/meetings/bookings/bk-s1/skip').reject(new HttpFailure(0, 'pending', false, true, ''));
      } else {
        pAmb = bm.cancelBooking(mockModel, 'bk-occ1', 'once');
        takeFrom(queue, '/api/v1/meetings/bookings/bk-occ1?repeat=once').reject(new HttpFailure(0, 'timeout', true, false, ''));
      }
      await pAmb;
      assert.equal(bm.reconcileRequired, true);
      assert.equal(bm.canMutateBookings(), false);
      // Duplicate create/skip/cancel while reconciliation GET is pending returns null/false with 0 requests
      assert.equal(await bm.bookTyped(mockModel, 'https://meet.example.com/dup', futureIso(3)), null);
      assert.equal(await bm.skipBookingOccurrence(mockModel, 'bk-s1', ''), null);
      assert.equal(await bm.cancelBooking(mockModel, 'bk-occ1', 'once'), false);
      // Reconciliation GET failed -> reconcileRequired remains latched and still blocks mutations
      takeFrom(queue, '/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
      takeFrom(queue, '/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
      assert.equal(bm.reconcileRequired, true);
      assert.equal(bm.canMutateBookings(), false);
      assert.equal(await bm.bookTyped(mockModel, 'https://meet.example.com/dup2', futureIso(3)), null);
      assert.equal(queue.length, 0);
      // Explicit recovery GET succeeds -> clears reconcileRequired and unblocks mutations
      const pRecOk = bm.refresh(mockModel);
      await drainRefresh(
        queue,
        [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://zoom.example/ok' }],
        [{ provider: 'feishu', event_id: 'ev-occ-new', title: 'New Occ', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z', booking_id: 'bk-occ1' }],
        [bkSeriesSkipped, bkOccCreated]
      );
      await pRecOk;
      assert.equal(bm.reconcileRequired, false);
      assert.equal(bm.canMutateBookings(), true);
    }

    // P1-1 hidden ambiguous settlement -> 0 hidden GETs, stays locked across hide/restore, clears on restore refresh;
    // also verify owner swap clears reconcileRequired cleanly
    const pAmbHidden = bm.bookTyped(mockModel, 'https://meet.example.com/amb-hidden', futureIso(3));
    const ambHiddenCall = takeFrom(queue, '/api/v1/meetings/bookings');
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    ambHiddenCall.reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbHidden;
    assert.equal(bm.reconcileRequired, true);
    assert.equal(queue.length, 0);
    // Repeated hide preserves reconcileRequired & scopeOwner
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    assert.equal(bm.reconcileRequired, true);
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    // Restore GET failed -> still locked; 2nd refresh clears
    takeFrom(queue, '/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, true);
    assert.equal(bm.canMutateBookings(), false);
    const pRestoreRec = bm.refresh(mockModel);
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://zoom.example/ok' }],
      [],
      [bkSeriesSkipped]
    );
    await pRestoreRec;
    assert.equal(bm.reconcileRequired, false);

    // Owner swap while reconciling discards stale GET and resets reconcileRequired
    const pAmbOwner = bm.cancelBooking(mockModel, 'bk-s1', 'series');
    takeFrom(queue, '/api/v1/meetings/bookings/bk-s1?repeat=series').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbOwner;
    assert.equal(bm.reconcileRequired, true);
    const staleUp = takeFrom(queue, '/api/v1/meetings/upcoming');
    gen += 1;
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    assert.equal(bm.reconcileRequired, false);
    staleUp.resolve({ providers: [], events: [], until: '2026-12-31T00:00:00Z' });
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://zoom.example/ok' }],
      [],
      []
    );
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    // P2-2: Concurrent lane error isolation
    // (a) Waiting poll succeeding does NOT clear booking limit_reached
    const pWaitPoll = bm.joinByInput(mockModel, 'https://meet.example.com/poll-lane');
    takeFrom(queue, '/api/v1/meetings/join').resolve({ join_id: 'jn-lane', provider: 'feishu', state: 'waiting' });
    await pWaitPoll;
    const pBookLimit = bm.bookTyped(mockModel, 'https://meet.example.com/over-limit', futureIso(3));
    takeFrom(queue, '/api/v1/meetings/bookings').reject(new HttpFailure(409, 'limit_reached', false, false, ''));
    await pBookLimit;
    assert.equal(bm.lastErrorCode, 'limit_reached');
    const pPollOk = bm.pollActiveJoin(mockModel);
    takeFrom(queue, '/api/v1/meetings/joins/jn-lane').resolve({ join_id: 'jn-lane', provider: 'feishu', state: 'waiting' });
    await pPollOk;
    assert.equal(bm.lastErrorCode, 'limit_reached');

    // (b) Late openLink rejection does NOT overwrite a newer booking error
    const grantOpenDef = deferred();
    const pGrantRace = coord.launchCalendarGrant(mockModel, bm.providers[1], () => ctx, () => grantOpenDef.promise);
    await flushMicrotasks();
    const pNewBookErr = bm.bookTyped(mockModel, 'https://meet.example.com/over-limit-2', futureIso(3));
    takeFrom(queue, '/api/v1/meetings/bookings').reject(new HttpFailure(409, 'limit_reached', false, false, ''));
    await pNewBookErr;
    assert.equal(bm.lastErrorCode, 'limit_reached');
    grantOpenDef.reject(new Error('late_open_failed'));
    assert.equal(await pGrantRace, false);
    assert.equal(bm.lastErrorCode, 'limit_reached');

    // (c) R11 P2-1: Non-hiding poll failure does NOT overwrite booking limit_reached, and subsequent poll success preserves it
    const pPollErr = bm.pollActiveJoin(mockModel);
    takeFrom(queue, '/api/v1/meetings/joins/jn-lane').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await pPollErr;
    assert.equal(bm.lastErrorCode, 'limit_reached');
    const pPollOkAfterErr = bm.pollActiveJoin(mockModel);
    takeFrom(queue, '/api/v1/meetings/joins/jn-lane').resolve({ join_id: 'jn-lane', provider: 'feishu', state: 'waiting' });
    await pPollOkAfterErr;
    assert.equal(bm.lastErrorCode, 'limit_reached');
    // Authoritative 403/forbidden poll still triggers full global invalidation
    const pPollForb = bm.pollActiveJoin(mockModel);
    takeFrom(queue, '/api/v1/meetings/joins/jn-lane').reject(new HttpFailure(403, 'forbidden', false, false, ''));
    await pPollForb;
    assert.equal(bm.hiddenByError, true);
    assert.equal(bm.lastErrorCode, 'forbidden');
  }

  // 10. R11 P1-1 (malformed snapshots keep reconcileRequired), P1-2 (malformed 2xx ACKs latch reconcileRequired), P1-4 (cancelRenderedBooking prevents once->series upgrade)
  {
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    const bkOnce = {
      id: 'bk-once-1',
      provider: 'feishu',
      repeat: 'once',
      source: 'owner',
      title: 'One-off',
      meeting_display: 'One-off',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'ev-o1', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z' }
    };
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'ev-o1', title: 'One-off', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z', booking_id: 'bk-once-1', booking_repeat: 'once' }],
      [bkOnce]
    );
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    // P1-4: Cancel rendered as 'once' -> cached booking changes to 'series' -> cancelRenderedBooking refuses DELETE & triggers refresh
    bm.bookings = [{ ...bm.bookings[0], repeat: 'series' }];
    const cancelChanged = await bm.cancelRenderedBooking(mockModel, 'bk-once-1', 'once');
    assert.equal(cancelChanged, false);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(bm.bookingsSnapshotCurrent, false);
    assert.equal(queue.filter((c) => c.method === 'DELETE').length, 0);
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'ev-o1', title: 'One-off', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z', booking_id: 'bk-once-1', booking_repeat: 'once' }],
      [bkOnce]
    );
    assert.equal(bm.bookingsSnapshotCurrent, true);

    // P1-2: Malformed 2xx create ACK -> preserves local state, latches reconcileRequired, blocks mutations, recovers only on valid GET
    const pBadCreate = bm.bookTyped(mockModel, 'https://meet.example.com/bad-ack', futureIso(3), '', 'feishu');
    takeFrom(queue, '/api/v1/meetings/bookings').resolve({ id: 'bk-wrong-provider', provider: 'zoom' });
    assert.equal(await pBadCreate, null);
    assert.equal(bm.reconcileRequired, true);
    assert.equal(bm.lastErrorCode, 'unknown');
    assert.equal(bm.bookings.length, 1);
    assert.equal(bm.bookingsSnapshotCurrent, false);
    // Blocked while recovery GET is in flight
    assert.equal(await bm.bookTyped(mockModel, 'https://meet.example.com/blocked', futureIso(3)), null);
    // P1-1: Malformed recovery /bookings ({ bookings: 'invalid' }) MUST NOT release reconcileRequired!
    takeFrom(queue, '/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').resolve({ bookings: 'invalid' });
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, true);
    assert.equal(bm.canMutateBookings(), false);
    assert.equal(bm.bookings.length, 1);
    assert.equal(bm.bookingsSnapshotCurrent, false);
    // Also reject malformed individual booking record
    const pBadRecGet = bm.refresh(mockModel);
    takeFrom(queue, '/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').resolve({ bookings: [{ id: '' }] });
    await pBadRecGet;
    assert.equal(bm.reconcileRequired, true);
    assert.equal(bm.canMutateBookings(), false);
    // Authoritative valid GET releases reconcileRequired
    const pGoodRec = bm.refresh(mockModel);
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], [bkOnce]);
    await pGoodRec;
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.bookingsSnapshotCurrent, true);

    // P1-2: Skip with mismatched ID does NOT delete local booking and latches reconcileRequired
    const pBadSkip = bm.skipBookingOccurrence(mockModel, 'bk-once-1', '');
    takeFrom(queue, '/api/v1/meetings/bookings/bk-once-1/skip').resolve({
      id: 'bk-different',
      provider: 'feishu',
      repeat: 'once',
      source: 'rule',
      created_at: '2026-12-18T00:00:00Z'
    });
    assert.equal(await pBadSkip, null);
    assert.equal(bm.reconcileRequired, true);
    assert.equal(bm.bookings.length, 1);
    assert.equal(bm.bookings[0].id, 'bk-once-1');
    // Valid /bookings during malformed /upcoming releases skip_series barrier with booking_unconfirmed (Astra P2-3)
    takeFrom(queue, '/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').resolve({ bookings: [bkOnce] });
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');
    // Recover properly
    const pGoodSkipRec = bm.refresh(mockModel);
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], [bkOnce]);
    await pGoodSkipRec;
    assert.equal(bm.reconcileRequired, false);

    // P1-2: Malformed 2xx DELETE ACK while hidden latches reconcileRequired with 0 hidden GETs and unlocks on restore
    const pHideDelAck = bm.cancelBooking(mockModel, 'bk-once-1', 'once');
    const delCall = takeFrom(queue, '/api/v1/meetings/bookings/bk-once-1?repeat=once');
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    delCall.resolve({ bookings: 'malformed' });
    assert.equal(await pHideDelAck, false);
    assert.equal(bm.reconcileRequired, true);
    assert.equal(queue.length, 0);
    // Restore -> recovery GET unlocks
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], []);
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, false);
  }

  // 11. R12 comprehensive checks: Astra P1-1..P1-5, P2-1..P2-3 & Opus P2-1..P2-2, Nit-3
  {
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    const bkSeries = {
      id: 'bk-ser-12',
      provider: 'feishu',
      repeat: 'series',
      source: 'owner',
      title: 'Series Standup',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'ev-ser-12', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z' }
    };
    const bkRule = {
      id: 'bk-rule-12',
      provider: 'feishu',
      repeat: 'once',
      source: 'rule',
      rule: 'organizer',
      title: 'Rule Auto',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'ev-rule-12', start: '2026-12-24T09:00:00Z', end: '2026-12-24T10:00:00Z' }
    };
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'ev-ser-12', title: 'Series Standup', start: '2026-12-23T09:00:00Z', end: '2026-12-23T10:00:00Z', booking_id: 'bk-ser-12', booking_repeat: 'series' }],
      [bkSeries, bkRule]
    );
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
    await flushMicrotasks();

    // (a) Opus P2-1: routine refresh() from confirmed snapshot keeps bookingsSnapshotCurrent === true while loading === true
    const pRoutine = bm.refresh(mockModel);
    assert.equal(bm.loading, true);
    assert.equal(bm.bookingsSnapshotCurrent, true);
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries, bkRule]);
    await pRoutine;

    // (b) Astra P1-1 + Opus P2-2: Visible contradictory DELETE ACK ({ bookings: [bkSeries] }) rejected;
    // latches reconcileRequired, keeps snapshot, and successful recovery clears resolved 'unknown' error
    const pBadDelVis = bm.cancelBooking(mockModel, 'bk-ser-12', 'series');
    takeFrom(queue, '/api/v1/meetings/bookings/bk-ser-12?repeat=series').resolve({ bookings: [bkSeries, bkRule] });
    assert.equal(await pBadDelVis, false);
    assert.equal(bm.reconcileRequired, true);
    assert.equal(bm.bookingsSnapshotCurrent, false);
    assert.equal(bm.lastErrorCode, 'unknown');
    assert.equal(bm.bookings.length, 2);
    // Malformed recovery enums/duplicate IDs keep reconcileRequired latched (Astra P1-2)
    takeFrom(queue, '/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').resolve({ bookings: [{ id: 'bk-ser-12', provider: 'feishu', repeat: 'weekly', source: 'owner', created_at: '2026-12-18T00:00:00Z' }] });
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, true);
    const pDupRec = bm.refresh(mockModel, 14, true);
    takeFrom(queue, '/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').resolve({ bookings: [bkSeries, { ...bkSeries, repeat: 'once' }] });
    await pDupRec;
    assert.equal(bm.reconcileRequired, true);
    // Authoritative valid recovery unlocks mutation barrier, but retains 'booking_unconfirmed' error because bk-ser-12 was NOT cancelled (R16 P1-3 + R18 P2-7)
    const pRecClear = bm.refresh(mockModel, 14, true);
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries, bkRule]);
    await pRecClear;
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // Suspended contradictory DELETE ACK starts 0 hidden GETs; restore GET still seeing bk-ser-12 retains 'booking_unconfirmed' error
    const pBadDelHide = bm.cancelBooking(mockModel, 'bk-ser-12', 'series');
    const delHideCall = takeFrom(queue, '/api/v1/meetings/bookings/bk-ser-12?repeat=series');
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    delHideCall.resolve({ bookings: [bkSeries] });
    assert.equal(await pBadDelHide, false);
    assert.equal(bm.reconcileRequired, true);
    assert.equal(bm.bookingsSnapshotCurrent, false);
    assert.equal(queue.length, 0);
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries, bkRule]);
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // Recovery GET where bk-ser-12 IS absent confirms cancellation and clears 'unknown' error
    const pConfirmedDel = bm.cancelBooking(mockModel, 'bk-ser-12', 'series');
    takeFrom(queue, '/api/v1/meetings/bookings/bk-ser-12?repeat=series').resolve({ bookings: [bkSeries, bkRule] });
    assert.equal(await pConfirmedDel, false);
    assert.equal(bm.lastErrorCode, 'unknown');
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], [bkRule]);
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, '');
    const pReSeed = bm.refresh(mockModel);
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries, bkRule]);
    await pReSeed;

    // (c) Astra P1-3 + Opus Nit-3: skipRenderedBooking rejects stale repeat/source; impossible skip ACKs latch reconcileRequired
    const staleSkipRes = await bm.skipRenderedBooking(mockModel, 'bk-ser-12', 'once', 'owner', 'ev-ser-12');
    assert.equal(staleSkipRes, null);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(bm.bookingsSnapshotCurrent, false);
    assert.equal(queue.filter((c) => c.method === 'POST').length, 0);
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries, bkRule]);
    // Wrong provider on skip ACK
    const pSkipWrongProv = bm.skipBookingOccurrence(mockModel, 'bk-ser-12', 'ev-ser-12');
    takeFrom(queue, '/api/v1/meetings/bookings/bk-ser-12/skip').resolve({ ...bkSeries, provider: 'zoom' });
    assert.equal(await pSkipWrongProv, null);
    assert.equal(bm.reconcileRequired, true);
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries, bkRule]);
    // Impossible downgrade series->owner once with next:null does NOT delete local booking
    const pSkipImpossible = bm.skipBookingOccurrence(mockModel, 'bk-ser-12', 'ev-ser-12');
    takeFrom(queue, '/api/v1/meetings/bookings/bk-ser-12/skip').resolve({
      id: 'bk-ser-12',
      provider: 'feishu',
      repeat: 'once',
      source: 'owner',
      created_at: '2026-12-18T00:00:00Z'
    });
    assert.equal(await pSkipImpossible, null);
    assert.equal(bm.reconcileRequired, true);
    assert.equal(bm.bookings.length, 2);
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries, bkRule]);
    // Rule-skip ACK retaining next is rejected + hidden settle latches with 0 GETs
    const pSkipRuleNext = bm.skipBookingOccurrence(mockModel, 'bk-rule-12', '');
    const ruleSkipCall = takeFrom(queue, '/api/v1/meetings/bookings/bk-rule-12/skip');
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    ruleSkipCall.resolve(bkRule);
    assert.equal(await pSkipRuleNext, null);
    assert.equal(bm.reconcileRequired, true);
    assert.equal(queue.length, 0);
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${gen}|${scope}` };
    coord.syncLifecycle(mockModel, ctx, () => {}, () => {});
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'ev-ser-12', title: 'Ser 12', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }],
      [bkSeries, bkRule]
    );
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
    await flushMicrotasks();

    // (d) Astra P1-5: Malformed 2xx join POST / GET poll / DELETE cancel never clear active waiting join or infer 'cancelled'
    const pBadPostJoin = bm.joinOccurrence(mockModel, 'feishu', 'ev-ser-12');
    takeFrom(queue, '/api/v1/meetings/join').resolve({});
    assert.equal(await pBadPostJoin, null);
    assert.equal(bm.activeJoin, null);
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');
    assert.equal(bm.joinReconcileRequired, true);
    // Drain inconclusive auto-refresh -> R20 P1-1 keeps barrier latched until explicit user refresh
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'ev-ser-12', title: 'Ser 12', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }],
      [bkSeries, bkRule]
    );
    assert.equal(bm.joinReconcileRequired, true);
    const pExplicitRec = bm.refresh(mockModel);
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'ev-ser-12', title: 'Ser 12', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }],
      [bkSeries, bkRule]
    );
    await pExplicitRec;
    assert.equal(bm.joinReconcileRequired, false);
    // Valid waiting join
    const pValidWait = bm.joinOccurrence(mockModel, 'feishu', 'ev-ser-12');
    takeFrom(queue, '/api/v1/meetings/join').resolve({ join_id: 'jn-12', provider: 'feishu', state: 'waiting' });
    assert.equal((await pValidWait)?.joinId, 'jn-12');
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'ev-ser-12', title: 'Ser 12', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'waiting' }],
      [bkSeries, bkRule]
    );
    // Malformed poll (missing join_id, wrong join_id, wrong provider) keeps waiting handle + retry target + lock intact
    for (const badPoll of [
      null,
      {},
      { provider: 'feishu', state: 'waiting' },
      { provider: 'feishu', join_id: 'jn-wrong', state: 'joined' },
      { provider: 'zoom', join_id: 'jn-12', state: 'joined' },
      { provider: 'feishu', join_id: 'jn-12', state: 'weird_state' }
    ]) {
      const pPollBad = bm.pollActiveJoin(mockModel);
      takeFrom(queue, '/api/v1/meetings/joins/jn-12').resolve(badPoll);
      const kept = await pPollBad;
      assert.equal(kept?.joinId, 'jn-12');
      assert.equal(bm.activeJoin?.state, 'waiting');
      assert.equal(bm.canStartJoin(), false);
      assert.equal(bm.lastErrorCode, 'unknown');
    }
    // Malformed DELETE response does NOT clear waiting join or return true
    const pBadCancelJoin = bm.cancelActiveJoin(mockModel);
    takeFrom(queue, '/api/v1/meetings/joins/jn-12').resolve({});
    assert.equal(await pBadCancelJoin, false);
    assert.equal(bm.activeJoin?.joinId, 'jn-12');
    assert.equal(bm.activeJoin?.state, 'waiting');
    assert.equal(bm.canStartJoin(), false);
    // Original waiting handle remains cancellable with valid ACK
    const pGoodCancelJoin = bm.cancelActiveJoin(mockModel);
    takeFrom(queue, '/api/v1/meetings/joins/jn-12').resolve({ provider: 'feishu', join_id: 'jn-12', state: 'cancelled' });
    assert.equal(await pGoodCancelJoin, true);
    assert.equal(bm.activeJoin?.state, 'cancelled');
    assert.equal(bm.canStartJoin(), true);
    await drainRefresh(
      queue,
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'ev-ser-12', title: 'Ser 12', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }],
      [bkSeries, bkRule]
    );
    assert.equal(queue.length, 0);

    // (e) Astra P2-1 + Opus P2-1: bookings GET starts -> ambiguous rules PUT -> markBookingsStale ->
    // older bookings GET keeps ruleBookingsCurrent=false while owner bookingsSnapshotCurrent commits ->
    // rules reconcile + fresh bookings GET restores ruleBookingsCurrent=true
    const pInflightBk = bm.refresh(mockModel);
    const oldUpCall = takeFrom(queue, '/api/v1/meetings/upcoming');
    const pAmbRule = rm.setRuleEnabled(mockModel, 'feishu', rm.confirmedRevisionForProvider('feishu'), 'organizer', false);
    const preGetAmb = takeFrom(queue, '/api/v1/meetings/rules');
    assert.equal(preGetAmb.method, 'GET');
    preGetAmb.resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/rules').reject(new HttpFailure(0, 'timeout', true, false, ''));
    assert.equal(await pAmbRule, null);
    assert.equal(rm.reconcileRequired, true);
    coord.onRulesReconcileStateChanged();
    assert.equal(bm.ruleBookingsCurrent, false);
    // Older bookings GET completes -> ruleBookingsCurrent MUST stay false, while owner snapshot commits cleanly
    oldUpCall.resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: '2026-12-31T00:00:00Z' });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').resolve({ bookings: [bkRule] });
    await pInflightBk;
    assert.equal(bm.ruleBookingsCurrent, false);
    assert.equal(bm.bookingsSnapshotCurrent, true);
    // Rules reconcile GET fails -> rule bookings remain stale until rules reconcile + fresh bookings GET complete
    takeFrom(queue, '/api/v1/meetings/rules').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    assert.equal(rm.reconcileRequired, true);
    assert.equal(bm.ruleBookingsCurrent, false);
    const pRmRec = rm.refresh(mockModel, true);
    takeFrom(queue, '/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await pRmRec;
    assert.equal(rm.reconcileRequired, false);
    coord.onRulesReconciled(mockModel, ctx);
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], []);
    assert.equal(bm.bookingsSnapshotCurrent, true);
    assert.equal(bm.ruleBookingsCurrent, true);

    // (f) Astra P2-2: Unrelated join error arriving while booking POST is in flight survives post-booking refresh
    const laneTypedStart = futureIso(3);
    const pBkCreate = bm.bookTyped(mockModel, 'https://meet.example.com/lane-preserve', laneTypedStart, '', 'feishu');
    const bkPostCall = takeFrom(queue, '/api/v1/meetings/bookings');
    const pJoinFail = bm.joinByInput(mockModel, 'https://meet.example.com/err');
    takeFrom(queue, '/api/v1/meetings/join').reject(new HttpFailure(502, 'calendar_failed', false, false, ''));
    assert.equal(await pJoinFail, null);
    assert.equal(bm.lastErrorCode, 'calendar_failed');
    bkPostCall.resolve({
      id: 'bk-new-12',
      provider: 'feishu',
      repeat: 'once',
      source: 'owner',
      created_at: '2026-12-18T00:00:00Z',
      next: { start: laneTypedStart }
    });
    await flushMicrotasks();
    await drainRefresh(queue, [{ provider: 'feishu', calendar: 'ready' }], [], []);
    assert.ok(await pBkCreate);
    assert.equal(bm.lastErrorCode, 'calendar_failed');

    // (g) Astra P2-3: Pagination rejects equal, offset-equivalent, and regressing cursors (keeps terminal until === '')
    const pPgInit = bm.refresh(mockModel);
    takeFrom(queue, '/api/v1/meetings/upcoming').resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }],
      events: [{ provider: 'feishu', event_id: 'ev-p0', title: 'P0', start: '2026-12-19T10:00:00Z', end: '2026-12-19T11:00:00Z' }],
      until: '2026-12-31T00:00:00Z'
    });
    await flushMicrotasks();
    takeFrom(queue, '/api/v1/meetings/bookings').resolve({ bookings: [] });
    await pPgInit;
    assert.equal(bm.canLoadMoreUpcoming(), true);
    for (const nonAdvancing of [
      '2026-12-31T00:00:00Z',
      '2026-12-31T08:00:00+08:00',
      '2026-12-30T23:59:59Z'
    ]) {
      bm.until = '2026-12-31T00:00:00Z';
      bm.upcomingPages = 1;
      const pMore = bm.loadMoreUpcoming(mockModel);
      takeFrom(queue, '/api/v1/meetings/upcoming?days=14&from=2026-12-31T00%3A00%3A00Z').resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }],
        events: [{ provider: 'feishu', event_id: 'ev-p1', title: 'P1', start: '2026-12-31T09:00:00Z', end: '2026-12-31T10:00:00Z' }],
        until: nonAdvancing
      });
      await pMore;
      assert.equal(bm.until, '', `non-advancing cursor should terminate: ${nonAdvancing}`);
      assert.equal(bm.canLoadMoreUpcoming(), false);
    }
  }
});

test('Part B1: SwarmBoard encodes session/assistant paths (with machine_id and explicit limit=0), formats times, and counts workers cleanly', () => {
  // Path building & encoding (machine_id sent when assistant && mid, limit=0 emitted explicitly)
  assert.equal(
    swarm.swarmBoardPath({ mid: 'm/a:b ?#', sid: 's/1 2?#' }, 5, 100, true),
    '/api/v1/sessions/m%2Fa%3Ab%20%3F%23/s%2F1%202%3F%23/swarm?summary=1&since_seq=5&limit=100'
  );
  assert.equal(
    swarm.swarmBoardPath({ mid: 'ignored-mid', sid: 'conv/中文?#', assistant: true }, 0.5, 0.5, false),
    '/api/v1/assistant/conversations/conv%2F%E4%B8%AD%E6%96%87%3F%23/swarm?limit=0&machine_id=ignored-mid'
  );
  assert.equal(
    swarm.swarmBoardPath({ mid: '', sid: 'conv-only', assistant: true }, 0, undefined, false),
    '/api/v1/assistant/conversations/conv-only/swarm'
  );
  assert.equal(
    swarm.swarmBoardPath({ mid: 'm1', sid: 's1' }, -1, -1, false),
    '/api/v1/sessions/m1/s1/swarm'
  );
  assert.equal(
    swarm.swarmBoardPath({ mid: 'm1', sid: 's1' }, Infinity, 9999, false),
    '/api/v1/sessions/m1/s1/swarm?limit=500'
  );

  assert.equal(swarm.formatSwarmMessageTime('   '), '');
  const detStamp = '2026-12-18T09:05:00Z';
  const detNow = Date.parse(detStamp);
  assert.match(swarm.formatSwarmMessageTime(detStamp, detNow), /^\d{2}:\d{2}:\d{2}$/);
  assert.match(swarm.formatSwarmMessageTime(detStamp, detNow + 48 * 3600_000), /^\d{2}-\d{2} \d{2}:\d{2}$/);
  assert.equal(swarm.formatSwarmMessageTime('not-a-timestamp'), 'not-a-timestamp');

  // seq <= 0 dropped, duplicate seq deduplicated WITHOUT marking truncated=true
  const b = swarm.parseSwarmBoard({
    present: true,
    active: true,
    latest_seq: 2,
    members: [
      { name: 'coordinator', role: 'coordinator', state: 'waiting' },
      { name: 'w1', role: 'worker', state: 'working' },
      { name: 'w2', role: 'worker', state: 'waiting' }
    ],
    messages: [
      { seq: 0, agent: 'a', text: 'bad-zero' },
      { seq: -3, agent: 'a', text: 'bad-neg' },
      { seq: 2, agent: 'a', text: 'two' },
      { seq: 1, agent: 'b', text: 'one' },
      { seq: 2, agent: 'a', text: 'two-b' }
    ]
  });
  assert.equal(b.hasLatestSeqField, true);
  assert.equal(b.truncated, false);
  assert.deepEqual(b.messages.map((m) => m.seq), [1, 2]);
  assert.equal(b.messages[1].text, 'two-b');

  const counts = swarm.summarizeSwarmBoard(b);
  assert.equal(counts.workerCount, 2);
  assert.equal(counts.workingCount, 1);
  assert.equal(counts.waitingCount, 1);
  assert.equal(counts.memberCount, 3);

  const many = Array.from({ length: 520 }, (_, i) => ({ seq: i + 1, agent: 'w', text: `m${i}` }));
  const stats = swarm.mergeSwarmMessagesWithStats([], many, swarm.SWARM_MAX_RETAINED_MESSAGES);
  assert.equal(stats.evicted, true);
  assert.equal(stats.messages.length, swarm.SWARM_MAX_RETAINED_MESSAGES);
  assert.equal(stats.messages[0].seq, 21);
});

test('Part B2: SwarmBoardModel skips catch-up on empty-history tail snap, preserves cache on metadata-only/swarm_id failure, and handles silent 404/405/410/501->500', async () => {
  const calls = [];
  const queue = [];
  const mockModel = {
    connected: true,
    demo: false,
    connectionGeneration: () => 1,
    scope: () => 'hub-a',
    owns: (g, s) => g === 1 && s === 'hub-a',
    repo: () => ({
      call: (path) => {
        calls.push(path);
        const d = deferred();
        queue.push(d);
        return d.promise;
      }
    })
  };

  const sm = new SwarmBoardModel();
  // P2-6: Existing board on same target with deliveredSeq === 0, incremental === true, receiving tail snap (latest_seq=50, has_more=true) MUST NOT catch-up loop
  const pPrimeZero = sm.refreshBoard(mockModel, { mid: 'z1', sid: 's1' }, false);
  queue.shift().resolve({ present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 0, swarm: { swarm_id: 'sw-z', title: 'Z' }, messages: [] });
  await pPrimeZero;
  const pZeroIncrTail = sm.refreshBoard(mockModel, { mid: 'z1', sid: 's1' }, true, 200);
  assert.equal(calls[calls.length - 1].includes('since_seq='), false);
  queue.shift().resolve({
    present: true, active: true, truncated: false, members: [], latest_seq: 50, has_more: true,
    swarm: { swarm_id: 'sw-z', title: 'Z' },
    messages: [{ seq: 49, agent: 'w', text: 'm49' }, { seq: 50, agent: 'w', text: 'm50' }]
  });
  const countBeforeTailResolve = calls.length;
  const zTailBoard = await pZeroIncrTail;
  assert.equal(calls.length, countBeforeTailResolve);
  assert.deepEqual(zTailBoard?.messages.map((m) => m.seq), [49, 50]);
  const pAfterZTail = sm.refreshBoard(mockModel, { mid: 'z1', sid: 's1' }, true, 200);
  assert.equal(calls[calls.length - 1].includes('since_seq=50'), true);
  queue.shift().resolve({ present: true, active: true, truncated: false, members: [], latest_seq: 50, has_more: false, swarm: { swarm_id: 'sw-z', title: 'Z' }, messages: [] });
  await pAfterZTail;

  // P1-1 / Carbon P2-1: Metadata-only (limit=0) A->B swarm_id swap where B's latest_seq >, ===, or < A's cursor clears old messages & resets deliveredSeq
  for (const nextSeq of [100, 50, 12]) {
    const smMeta = new SwarmBoardModel();
    const pInitA = smMeta.refreshBoard(mockModel, { mid: 'mA', sid: 'sA' }, false);
    queue.shift().resolve({
      present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 50,
      swarm: { swarm_id: 'sw-A', title: 'Swarm A' },
      messages: [{ seq: 49, agent: 'a', text: 'A49' }, { seq: 50, agent: 'a', text: 'A50' }]
    });
    await pInitA;
    const pMetaSwap = smMeta.refreshBoard(mockModel, { mid: 'mA', sid: 'sA' }, true, 0);
    queue.shift().resolve({
      present: true, active: true, truncated: false, members: [], latest_seq: nextSeq, has_more: false,
      swarm: { swarm_id: `sw-B-${nextSeq}`, title: 'Swarm B' },
      messages: []
    });
    const swapped = await pMetaSwap;
    assert.equal(swapped?.swarmId, `sw-B-${nextSeq}`);
    assert.deepEqual(swapped?.messages, []);
    const pFollowB = smMeta.refreshBoard(mockModel, { mid: 'mA', sid: 'sA' }, true, 200);
    assert.equal(calls[calls.length - 1].includes('since_seq='), false);
    queue.shift().resolve({
      present: true, active: true, truncated: false, members: [], latest_seq: nextSeq, has_more: false,
      swarm: { swarm_id: `sw-B-${nextSeq}`, title: 'Swarm B' },
      messages: [{ seq: nextSeq, agent: 'b', text: `B${nextSeq}` }]
    });
    const loadedB = await pFollowB;
    assert.deepEqual(loadedB?.messages.map((m) => m.text), [`B${nextSeq}`]);
  }
  // Same-swarm limit=0 cursor regression also resets cached messages & cursor
  {
    const smReg = new SwarmBoardModel();
    const pInit = smReg.refreshBoard(mockModel, { mid: 'mR', sid: 'sR' }, false);
    queue.shift().resolve({
      present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 40,
      swarm: { swarm_id: 'sw-same', title: 'Same' },
      messages: [{ seq: 40, agent: 'w', text: 'old40' }]
    });
    await pInit;
    const pMetaReg = smReg.refreshBoard(mockModel, { mid: 'mR', sid: 'sR' }, true, 0);
    queue.shift().resolve({
      present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 5,
      swarm: { swarm_id: 'sw-same', title: 'Same' },
      messages: []
    });
    const regBoard = await pMetaReg;
    assert.deepEqual(regBoard?.messages, []);
    const pFollow = smReg.refreshBoard(mockModel, { mid: 'mR', sid: 'sR' }, true, 200);
    assert.equal(calls[calls.length - 1].includes('since_seq='), false);
    queue.shift().resolve({ present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 5, messages: [{ seq: 5, agent: 'w', text: 'new5' }] });
    await pFollow;
  }

  // Metadata-only query (limit === 0) on SAME swarm preserves cached messages & deliveredSeq
  const metaCallStart = calls.length;
  const pInitTail = sm.refreshBoard(mockModel, { mid: 'a:b', sid: 'c' }, false);
  queue.shift().resolve({
    present: true, active: true, truncated: false, members: [], latest_seq: 50, has_more: true,
    swarm: { swarm_id: 'sw-tail', title: 'Tail Swarm' },
    messages: [{ seq: 49, agent: 'w', text: 'm49' }, { seq: 50, agent: 'w', text: 'm50' }]
  });
  await pInitTail;
  const pMetaOnly = sm.refreshBoard(mockModel, { mid: 'a:b', sid: 'c' }, true, 0);
  assert.equal(calls[metaCallStart + 1].includes('limit=0'), true);
  queue.shift().resolve({
    present: true, active: true, truncated: false, members: [], latest_seq: 50, has_more: false,
    swarm: { swarm_id: 'sw-tail', title: 'Tail Swarm Updated' },
    messages: []
  });
  const metaBoard = await pMetaOnly;
  assert.equal(metaBoard?.title, 'Tail Swarm Updated');
  assert.deepEqual(metaBoard?.messages.map((m) => m.seq), [49, 50]);

  // Delimiter-containing IDs stay distinct from m="a", sid="b:c"
  const pA = sm.refreshBoard(mockModel, { mid: 'a:b', sid: 'c' }, false);
  queue.shift().resolve({
    present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 10,
    swarm: { swarm_id: 'sw-1', title: 'Swarm 1' },
    messages: [{ seq: 10, agent: 'w', text: 'hi' }]
  });
  await pA;

  // Multi-page catch-up (P1-8 + R37 P2-4): latest_seq=500 with has_more=true & messages [11,12] advances with 1-seq overlap (since_seq=11), NOT 500
  const catchUpCallIdx = calls.length;
  const pCatchUp = sm.refreshBoard(mockModel, { mid: 'a:b', sid: 'c' }, true, 2);
  assert.equal(calls[catchUpCallIdx].includes('since_seq=10'), true);
  queue.shift().resolve({
    present: true, active: true, truncated: false, members: [], latest_seq: 500, has_more: true,
    swarm: { swarm_id: 'sw-1', title: 'Swarm 1' },
    messages: [{ seq: 11, agent: 'w', text: 'm11' }, { seq: 12, agent: 'w', text: 'm12' }]
  });
  await flushMicrotasks();
  assert.equal(calls[catchUpCallIdx + 1].includes('since_seq=11'), true);
  queue.shift().resolve({
    present: true, active: true, truncated: false, members: [], latest_seq: 500, has_more: false,
    swarm: { swarm_id: 'sw-1', title: 'Swarm 1' },
    messages: [{ seq: 13, agent: 'w', text: 'm13' }, { seq: 500, agent: 'w', text: 'm500' }]
  });
  const caught = await pCatchUp;
  assert.deepEqual(caught?.messages.map((m) => m.seq), [10, 11, 12, 13, 500]);

  // Same-target swarm_id change clears old swarm content immediately so failed replacement fetch never shows prior swarm
  const pSwarmChangeFail = sm.refreshBoard(mockModel, { mid: 'a:b', sid: 'c' }, true);
  queue.shift().resolve({
    present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 600,
    swarm: { swarm_id: 'sw-2', title: 'Swarm 2' },
    messages: [{ seq: 600, agent: 'w', text: 'new' }]
  });
  await flushMicrotasks();
  queue.shift().reject(new HttpFailure(503, 'unavailable', false, false, ''));
  await pSwarmChangeFail;
  assert.equal(sm.errorCode, 'swarm_load_failed');
  assert.equal(sm.board, null);
  const pSwarmRecoverFull = sm.refreshBoard(mockModel, { mid: 'a:b', sid: 'c' }, true);
  assert.equal(calls[calls.length - 1].includes('since_seq='), false);
  queue.shift().resolve({
    present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 601,
    swarm: { swarm_id: 'sw-2', title: 'Swarm 2' },
    messages: [{ seq: 601, agent: 'w', text: 'recovered' }]
  });
  await pSwarmRecoverFull;
  assert.equal(sm.board?.swarmId, 'sw-2');

  // Explicit latest_seq: 0 regression triggers full snapshot reset (since_seq=0)
  const resetCallIdx = calls.length;
  const pReset = sm.refreshBoard(mockModel, { mid: 'a:b', sid: 'c' }, true);
  assert.equal(calls[resetCallIdx].includes('since_seq=601'), true);
  queue.shift().resolve({ present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 0, messages: [] });
  await flushMicrotasks();
  assert.equal(calls[resetCallIdx + 1].includes('since_seq='), false);
  queue.shift().resolve({ present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 0, messages: [] });
  const bReset = await pReset;
  assert.equal(bReset?.latestSeq, 0);
  assert.equal(bReset?.messages.length, 0);

  // Silent route absence codes 404/405/410/501 transition cleanly to 500 error & recover
  for (const silentCode of [404, 405, 410, 501]) {
    const pSilent = sm.refreshBoard(mockModel, { mid: 'a', sid: `b:${silentCode}` }, true);
    queue.shift().reject(new HttpFailure(silentCode, 'not_found', false, false, ''));
    await pSilent;
    assert.equal(sm.unavailable, true);
    assert.equal(sm.errorCode, '');
  }

  const pErr500 = sm.refreshBoard(mockModel, { mid: 'a', sid: 'b:c' }, false);
  queue.shift().reject(new HttpFailure(500, 'server_error', false, false, 'Boom'));
  await pErr500;
  assert.equal(sm.unavailable, false);
  assert.equal(sm.errorCode, 'swarm_load_failed');
  assert.equal(sm.errorText, 'Boom');

  const pRecover = sm.refreshBoard(mockModel, { mid: 'a', sid: 'b:c' }, false);
  queue.shift().resolve({ present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 1, messages: [{ seq: 1, agent: 'w', text: 'ok' }] });
  await pRecover;
  assert.equal(sm.errorCode, '');
  const pFailAfterOk = sm.refreshBoard(mockModel, { mid: 'a', sid: 'b:c' }, true);
  queue.shift().reject(new HttpFailure(502, 'bad_gateway', false, false, ''));
  await pFailAfterOk;
  assert.equal(sm.errorCode, 'swarm_load_failed');
  // Next incremental retry must NOT clear errorText/errorCode before network settles
  const pInflightRetry = sm.refreshBoard(mockModel, { mid: 'a', sid: 'b:c' }, true);
  assert.equal(sm.errorCode, 'swarm_load_failed');
  queue.shift().reject(new HttpFailure(410, 'gone', false, false, ''));
  await pInflightRetry;
  assert.equal(sm.unavailable, true);
  assert.equal(sm.errorCode, '');

  // Carbon Nit-2: refreshBoard clears loading=false in finally even when model.owns flips mid-flight
  let owned = true;
  const flipMock = {
    connected: true,
    demo: false,
    connectionGeneration: () => 1,
    scope: () => 'hub-a',
    owns: () => owned,
    repo: () => mockModel.repo()
  };
  const smFlip = new SwarmBoardModel();
  const pSwarmFlip = smFlip.refreshBoard(flipMock, { mid: 'a', sid: 'flip' }, false);
  assert.equal(smFlip.loading, true);
  owned = false;
  queue.shift().resolve({ present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 1, messages: [] });
  await pSwarmFlip;
  assert.equal(smFlip.loading, false);

  // R10 P2-5: Logical Assistant conversation where execution machineId changes without swarmId triggers reset/tail refresh
  const smMach = new SwarmBoardModel();
  const pMachInit = smMach.refreshBoard(mockModel, { mid: 'old-m', sid: 'conv-logical', assistant: true }, false);
  assert.equal(calls[calls.length - 1], '/api/v1/assistant/conversations/conv-logical/swarm?limit=200&machine_id=old-m');
  queue.shift().resolve({
    present: true,
    active: true, has_more: false, truncated: false, members: [],
    machine_id: 'm-a',
    session_id: 's-1',
    latest_seq: 5,
    messages: [{ seq: 5, agent: 'c', text: 'from A' }]
  });
  await pMachInit;
  assert.equal(smMach.board?.messages.length, 1);

  // Incremental poll returns different machine_id='m-b' and higher latest_seq=8 with no swarm_id -> fetches fresh tail snapshot
  const pMachInc = smMach.refreshBoard(mockModel, { mid: 'old-m', sid: 'conv-logical', assistant: true }, true);
  assert.equal(calls[calls.length - 1], '/api/v1/assistant/conversations/conv-logical/swarm?since_seq=5&limit=200&machine_id=old-m');
  queue.shift().resolve({
    present: true,
    active: true, has_more: false, truncated: false, members: [],
    machine_id: 'm-b',
    session_id: 's-2',
    latest_seq: 8,
    messages: [{ seq: 8, agent: 'w', text: 'partial B' }]
  });
  await flushMicrotasks();
  assert.ok(calls[calls.length - 1].startsWith('/api/v1/assistant/conversations/conv-logical/swarm?limit='));
  queue.shift().resolve({
    present: true,
    active: true, has_more: false, truncated: false, members: [],
    machine_id: 'm-b',
    session_id: 's-2',
    latest_seq: 8,
    messages: [{ seq: 8, agent: 'c', text: 'tail B' }]
  });
  await pMachInc;
  assert.equal(smMach.board?.machineId, 'm-b');
  assert.deepEqual(smMach.board?.messages.map((m) => m.text), ['tail B']);

  // Metadata-only poll with changed machine_id and missing swarm_id resets stale messages & deliveredSeq
  const pMachMeta = smMach.refreshBoard(mockModel, { mid: 'old-m', sid: 'conv-logical', assistant: true }, false, 0);
  assert.equal(calls[calls.length - 1], '/api/v1/assistant/conversations/conv-logical/swarm?limit=0&machine_id=old-m');
  queue.shift().resolve({
    present: true,
    active: true, has_more: false, truncated: false, members: [],
    machine_id: 'm-c',
    session_id: 's-3',
    latest_seq: 12,
    messages: []
  });
  await pMachMeta;
  assert.equal(smMach.board?.machineId, 'm-c');
  assert.equal(smMach.board?.messages.length, 0);

  // R12 Astra P2-4 + R13 Nit-1: Explicit 403 authorization denial wipes cached board content & cursor and recovers with full fetch
  const sm403 = new SwarmBoardModel();
  const pLoad403 = sm403.refreshBoard(mockModel, { mid: 'a', sid: 'sec-403' }, false);
  queue.shift().resolve({
    present: true,
    active: true, has_more: false, truncated: false, members: [],
    swarm: { swarm_id: 'sw-sec' },
    latest_seq: 4,
    messages: [{ seq: 4, agent: 'worker-1', text: 'sensitive worker message' }]
  });
  await pLoad403;
  assert.equal(sm403.board?.swarmId, 'sw-sec');
  assert.equal(sm403.board?.messages.length, 1);
  assert.equal(sm403.forbidden, false);
  const pDenied = sm403.refreshBoard(mockModel, { mid: 'a', sid: 'sec-403' }, true);
  queue.shift().reject(new HttpFailure(403, 'forbidden', false, false, ''));
  assert.equal(await pDenied, null);
  assert.equal(sm403.forbidden, true);
  assert.equal(sm403.board, null);
  assert.equal(sm403.errorCode, '');
  // Authorized retry fetches full snapshot (limit=200, no since_seq) and clears forbidden
  const pReAuth = sm403.refreshBoard(mockModel, { mid: 'a', sid: 'sec-403' }, true);
  assert.equal(calls[calls.length - 1], '/api/v1/sessions/a/sec-403/swarm?limit=200');
  queue.shift().resolve({
    present: true,
    active: true, has_more: false, truncated: false, members: [],
    swarm: { swarm_id: 'sw-sec' },
    latest_seq: 5,
    messages: [{ seq: 5, agent: 'worker-1', text: 're-authorized' }]
  });
  await pReAuth;
  assert.equal(sm403.forbidden, false);
  assert.equal(sm403.board?.swarmId, 'sw-sec');
  assert.equal(sm403.board?.messages.length, 1);
  assert.equal(sm403.board?.messages[0].text, 're-authorized');
});

function placeholders(str) {
  return [...str.matchAll(/\{[A-Za-z0-9_]+\}/g)].map((m) => m[0]).sort();
}

function collectLocaleStringKeys(locDir) {
  const keys = new Set();
  const elemDir = resolve(resRoot, locDir, 'element');
  for (const file of readdirSync(elemDir)) {
    if (!file.endsWith('.json')) continue;
    const raw = JSON.parse(readFileSync(resolve(elemDir, file), 'utf8'));
    if (Array.isArray(raw.string)) {
      for (const entry of raw.string) {
        if (typeof entry?.name === 'string' && entry.name.length > 0) {
          keys.add(entry.name);
        }
      }
    }
  }
  return keys;
}

test('Part A6 (R13): Isolated tests for provider-bound booking actions, baseline-bound rule drafts, series skip ACK, required until, coordinator error preservation, pagination providers, cancelActiveJoin outcomes, and monotonic rule revisions', async (t) => {
  await t.test('Astra P1-1: cancelRenderedBooking & skipRenderedBooking reject mismatched rendered provider with 0 mutations', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [{
        provider: 'feishu', event_id: 'ev-1', title: 'Misattributed',
        start: futureIso(2), end: futureIso(3), booking_id: 'bk-1', booking_repeat: 'series', repeating: true
      }],
      [{
        id: 'bk-1', provider: 'zoom', repeat: 'series', source: 'owner',
        created_at: '2026-12-18T00:00:00Z',
        next: { event_id: 'ev-z1', start: futureIso(2) }
      }]
    );
    await pInit;

    assert.equal(bookings.resolveUpcomingBookingActionKind(bm.events[0], bm.bookings, bm.bookingsSnapshotCurrent), 'reconcile');
    assert.equal(await bm.cancelRenderedBooking(h.model, 'bk-1', 'series', 'feishu'), false);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(h.queue.filter((c) => c.method === 'DELETE' || c.method === 'POST').length, 0);
    // Astra P2-5: Keep zoom bk-1 seeded so skipRenderedBooking specifically exercises the provider mismatch guard
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [{
        provider: 'feishu', event_id: 'ev-1', title: 'Misattributed',
        start: futureIso(2), end: futureIso(3), booking_id: 'bk-1', booking_repeat: 'series', repeating: true
      }],
      [{
        id: 'bk-1', provider: 'zoom', repeat: 'series', source: 'owner',
        created_at: '2026-12-18T00:00:00Z',
        next: { event_id: 'ev-z1', start: futureIso(2), end: futureIso(3) }
      }]
    );
    assert.equal(bm.bookings[0]?.provider, 'zoom');
    assert.equal(await bm.skipRenderedBooking(h.model, 'bk-1', 'series', 'owner', 'ev-1', 'feishu'), null);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(h.queue.filter((c) => c.method === 'DELETE' || c.method === 'POST').length, 0);
    await h.drainRefresh([], [], []);
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P1-3: series skip ACK retaining explicitly skipped event latches reconcileRequired (visible & suspended), while later-event skip keeps earlier next', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    const bkSeries = {
      id: 'bk-ser', provider: 'feishu', repeat: 'series', source: 'owner',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'ev-next', start: futureIso(2) }
    };
    coord.syncLifecycle(h.model, { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() }, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries]);
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    // Visible series skip retaining same skipped next event -> rejected
    const pBad = bm.skipBookingOccurrence(h.model, 'bk-ser', 'ev-next');
    h.take('/api/v1/meetings/bookings/bk-ser/skip').resolve(bkSeries);
    assert.equal(await pBad, null);
    assert.equal(bm.reconcileRequired, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries]);
    assert.equal(bm.reconcileRequired, false);

    // Suspended series skip retaining skipped event -> latched with 0 hidden GETs
    const pSuspBad = bm.skipBookingOccurrence(h.model, 'bk-ser', 'ev-next');
    const callSusp = h.take('/api/v1/meetings/bookings/bk-ser/skip');
    coord.syncLifecycle(h.model, { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: h.scopeKey() }, () => {}, () => {});
    callSusp.resolve(bkSeries);
    assert.equal(await pSuspBad, null);
    assert.equal(bm.reconcileRequired, true);
    assert.equal(h.queue.length, 0);
    coord.syncLifecycle(h.model, { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() }, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries]);
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    // Valid skip of a LATER occurrence ('ev-later') leaving earlier next ('ev-next') unchanged succeeds cleanly
    const pLaterOk = bm.skipBookingOccurrence(h.model, 'bk-ser', 'ev-later');
    h.take('/api/v1/meetings/bookings/bk-ser/skip').resolve(bkSeries);
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries]);
    const resLater = await pLaterOk;
    assert.equal(resLater?.next?.eventId, 'ev-next');
    assert.equal(bm.reconcileRequired, false);
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P1-4 + P2-3 + Opus P2-4: required upcoming until, empty providers on pagination, and single-ID local cancel removal', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const bkA = { id: 'bk-a', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' };
    const bkB = { id: 'bk-b', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' };
    const pInit = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/1' }],
      [],
      [bkA, bkB],
      '2026-12-25T00:00:00Z'
    );
    await pInit;

    // Missing/null/empty until fails closed (keeps prior calendar data), while authoritative /bookings confirms cancel is still present
    const pAmb = bm.cancelBooking(h.model, 'bk-a', 'once');
    h.take('/api/v1/meetings/bookings/bk-a?repeat=once').reject(new HttpFailure(0, 'timeout', true, false, ''));
    assert.equal(await pAmb, false);
    assert.equal(bm.reconcileRequired, true);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [], events: [], until: '' });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkA, bkB] });
    await flushMicrotasks();
    // Astra R21 P2-1: cancel depends only on /bookings, so barrier releases with booking_unconfirmed while malformed /upcoming is preserved
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');
    assert.equal(bm.upcomingSnapshotCurrent, false);
    assert.equal(bm.providers.length, 1);

    // Authoritative recovery clears latch
    const pRec = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/1' }],
      [],
      [bkA, bkB],
      '2026-12-25T00:00:00Z'
    );
    await pRec;
    assert.equal(bm.reconcileRequired, false);

    // Astra P2-3: Pagination with providers: [] clears stale needs_grant provider
    const pMore = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=2026-12-25T00%3A00%3A00Z').resolve({
      providers: [],
      events: [],
      until: '2027-01-08T00:00:00Z'
    });
    await pMore;
    assert.equal(bm.providers.length, 0);

    // Opus P2-4 & R28 Astra P2-4: DELETE returns authoritative replacement booking collection (keeps bkB)
    const pCancelA = bm.cancelBooking(h.model, 'bk-a', 'once');
    h.take('/api/v1/meetings/bookings/bk-a?repeat=once').resolve({ bookings: [bkB] });
    await flushMicrotasks();
    assert.deepEqual(bm.bookings.map((b) => b.id), ['bk-b']);
    await h.drainRefresh([], [], []);
    assert.equal(await pCancelA, true);
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P2-1 + P2-4 + Opus P2-2: coordinator preserves unrelated error, cancelActiveJoin distinguishes outcomes, and rules revisions stay monotonic after reset', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    const fullRules = (on = false) => [{ kind: 'organizer', on }, { kind: 'title', on: false }, { kind: 'accepted', on: false }];
    const ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh();
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();

    // Astra P2-1: Concurrent join error survives onRulesSaved() refresh
    const pRulePut = rm.setRuleEnabled(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), 'organizer', true);
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(false) }] });
    await flushMicrotasks();
    const putCall = h.take('/api/v1/meetings/rules');
    const pJoinFail = bm.joinByInput(h.model, 'https://meet.example.com/x');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(502, 'calendar_failed', false, false, ''));
    assert.equal(await pJoinFail, null);
    assert.equal(bm.lastErrorCode, 'calendar_failed');
    putCall.resolve({ provider: 'feishu', rules: fullRules(true) });
    assert.ok(await pRulePut);
    coord.onRulesSaved(h.model, ctx);
    await h.drainRefresh();
    assert.equal(bm.lastErrorCode, 'calendar_failed');

    // Astra P2-4: cancelActiveJoin waiting -> false + unavailable; joined -> false; cancelled -> true
    const pWait = bm.joinByInput(h.model, 'https://meet.example.com/w');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'jn-outcome', state: 'waiting' });
    assert.equal((await pWait)?.joinId, 'jn-outcome');
    const pCancelStillWaiting = bm.cancelActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/jn-outcome').resolve({ provider: 'feishu', join_id: 'jn-outcome', state: 'waiting' });
    assert.equal(await pCancelStillWaiting, false);
    assert.equal(bm.activeJoin?.state, 'waiting');
    assert.equal(bm.canStartJoin(), false);
    assert.equal(bm.lastErrorCode, 'unavailable');

    const pCancelLateJoined = bm.cancelActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/jn-outcome').resolve({ provider: 'feishu', join_id: 'jn-outcome', state: 'joined' });
    assert.equal(await pCancelLateJoined, false);
    assert.equal(bm.activeJoin?.state, 'joined');
    assert.equal(bm.canStartJoin(), true);

    const pWait2 = bm.joinByInput(h.model, 'https://meet.example.com/w2');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'jn-outcome-2', state: 'waiting' });
    await pWait2;
    const pCancelConfirmed = bm.cancelActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/jn-outcome-2').resolve({ provider: 'feishu', join_id: 'jn-outcome-2', state: 'cancelled' });
    assert.equal(await pCancelConfirmed, true);
    assert.equal(bm.activeJoin?.state, 'cancelled');

    // Opus P2-2: reset() increments resetEpoch and keeps provider revision numbers monotonic (> preReset)
    const preResetConf = rm.confirmedRevisionForProvider('feishu');
    const preResetUi = rm.revisionForProvider('feishu');
    const epoch0 = rm.resetEpoch;
    rm.reset();
    assert.equal(rm.resetEpoch, epoch0 + 1);
    h.setGen(2);
    const pAfterReset = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
    await pAfterReset;
    assert.ok(rm.confirmedRevisionForProvider('feishu') > preResetConf);
    assert.ok(rm.revisionForProvider('feishu') > preResetUi);
    assert.equal(h.queue.length, 0);
  });
});

test('Part A7 (R14): Isolated regressions for durable conflict protection, confirmed-only draft monitor, DST local normalization, one-off occurrence guards, lossless keywords, strict schema timestamps, card skip gating, and formatter', async (t) => {
  await t.test('Astra P1-1 + Opus P2-2: further typing into conflicted title or exclude draft keeps conflict locked until explicit discard', () => {
    for (const [field, initialWords, updatedWords] of [
      ['title', ['Standup'], ['Standup', 'Urgent']],
      ['exclude', ['Finance'], ['Finance', 'Confidential']]
    ]) {
      let drafts = {};
      drafts = rules.withStructuredRuleDraft(drafts, 'feishu', 'My Custom, Draft', 1, initialWords);
      assert.equal(rules.isStructuredRuleDraftConflicted(drafts, 'feishu', initialWords), false);
      const refreshedSet = [{
        provider: 'feishu',
        rules: [
          { kind: 'organizer', on: false, keywords: [] },
          { kind: 'title', on: true, keywords: field === 'title' ? updatedWords : ['UnrelatedTitleSentinel'] },
          { kind: 'accepted', on: false, keywords: [] }
        ],
        excludeKeywords: field === 'exclude' ? updatedWords : ['UnrelatedExcludeSentinel'],
        includePrivate: true,
        includeUnanswered: true
      }];
      drafts = rules.reconcileStructuredRuleDrafts(drafts, refreshedSet, field);
      assert.equal(rules.isStructuredRuleDraftConflicted(drafts, 'feishu', updatedWords), true);
      assert.equal(rules.resolveStructuredKeywordsForSave(drafts, 'feishu', updatedWords), null);

      // Additional keystrokes while conflicted MUST preserve original baseline and conflicted=true
      drafts = rules.withStructuredRuleDraft(drafts, 'feishu', 'My Custom, Draft!', 2, updatedWords);
      assert.equal(drafts.feishu.baselineRevision, 1);
      assert.deepEqual(drafts.feishu.baselineKeywords, initialWords);
      assert.equal(drafts.feishu.conflicted, true);
      assert.equal(rules.isStructuredRuleDraftConflicted(drafts, 'feishu', updatedWords), true);
      assert.equal(rules.resolveStructuredKeywordsForSave(drafts, 'feishu', updatedWords), null);

      // Explicit discard clears conflict and restores latest confirmed baseline text
      drafts = rules.withoutStructuredRuleDraft(drafts, 'feishu');
      assert.equal(rules.isStructuredRuleDraftConflicted(drafts, 'feishu', updatedWords), false);
      assert.equal(rules.resolveStructuredRuleDraftText(drafts, 'feishu', updatedWords), rules.formatRuleKeywordsInput(updatedWords));
      assert.deepEqual(rules.resolveStructuredKeywordsForSave(drafts, 'feishu', updatedWords), updatedWords);
    }
  });

  await t.test('Astra P1-2 + Opus P1-1: optimistic rule PUT never bumps confirmedDataRevision; 400/503 failure keeps draft unconflicted and retryable', async () => {
    const h = createMeetingsHarness();
    const rm = new MeetingsAutoJoinRulesModel();
    const baseSet = (kw) => ({
      provider: 'feishu',
      rules: [
        { kind: 'organizer', on: false, keywords: [] },
        { kind: 'title', on: true, keywords: kw },
        { kind: 'accepted', on: false, keywords: [] }
      ],
      exclude_keywords: kw
    });
    const pInit = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [baseSet(['A'])] });
    await pInit;
    assert.equal(rm.baselineCurrent, true);

    // Simulates @Monitor('confirmedDataRevision') on KnowledgeWorkspacePage
    let drafts = {};
    let monitorRuns = 0;
    let lastConfirmedRev = rm.confirmedDataRevision;
    const pumpMonitor = () => {
      if (rm.confirmedDataRevision !== lastConfirmedRev) {
        lastConfirmedRev = rm.confirmedDataRevision;
        monitorRuns += 1;
        if (rm.baselineCurrent && rm.savingProvider === '') {
          drafts = rules.reconcileStructuredRuleDrafts(drafts, rm.confirmedRuleSets(), 'exclude');
        }
      }
    };

    const baseRev = rm.confirmedRevisionForProvider('feishu');
    drafts = rules.withStructuredRuleDraft(drafts, 'feishu', 'A, B', baseRev, ['A']);
    const pFail503 = rm.setExclusionKeywords(h.model, 'feishu', baseRev, ['A', 'B']);
    h.take('/api/v1/meetings/rules').resolve({ sets: [baseSet(['A'])] });
    await flushMicrotasks();
    // During optimistic PUT: ruleSets reflects ['A', 'B'], but confirmedDataRevision did NOT bump and confirmedRuleSets stayed ['A']
    pumpMonitor();
    assert.equal(monitorRuns, 0);
    assert.deepEqual(rm.confirmedRuleSetForProvider('feishu')?.excludeKeywords, ['A']);
    assert.equal(rules.isStructuredRuleDraftConflicted(drafts, 'feishu', rm.confirmedRuleSetForProvider('feishu')?.excludeKeywords || []), false);

    // HTTP 503 failure rolls back ruleSets; confirmedDataRevision still unchanged; draft stays unconflicted & saveable
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    assert.equal(await pFail503, null);
    pumpMonitor();
    assert.equal(monitorRuns, 0);
    assert.equal(rules.isStructuredRuleDraftConflicted(drafts, 'feishu', rm.confirmedRuleSetForProvider('feishu')?.excludeKeywords || []), false);
    const wordsAfter503 = rules.resolveStructuredKeywordsForSave(drafts, 'feishu', rm.confirmedRuleSetForProvider('feishu')?.excludeKeywords || []);
    assert.deepEqual(wordsAfter503, ['A', 'B']);

    // HTTP 400 failure likewise keeps draft unconflicted
    const pFail400 = rm.setExclusionKeywords(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), wordsAfter503);
    h.take('/api/v1/meetings/rules').resolve({ sets: [baseSet(['A'])] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(400, 'invalid_request', false, false, ''));
    assert.equal(await pFail400, null);
    pumpMonitor();
    assert.equal(rules.isStructuredRuleDraftConflicted(drafts, 'feishu', rm.confirmedRuleSetForProvider('feishu')?.excludeKeywords || []), false);

    // Successful retry commits confirmedSets, clears savingProvider BEFORE confirmedDataRevision fires, then draft can be cleared
    const pRetryOk = rm.setExclusionKeywords(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), ['A', 'B']);
    h.take('/api/v1/meetings/rules').resolve({ sets: [baseSet(['A'])] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/rules').resolve({ ...baseSet(['A']), exclude_keywords: ['A', 'B'] });
    const saved = await pRetryOk;
    assert.ok(saved);
    assert.equal(rm.savingProvider, '');
    pumpMonitor();
    assert.equal(monitorRuns, 1);
    drafts = rules.withoutStructuredRuleDraft(drafts, 'feishu');
    assert.equal(rm.confirmedRevisionForProvider('feishu') > baseRev, true);

    // Remote GET update DOES bump confirmedDataRevision and conflicts a concurrent draft
    const rev2 = rm.confirmedRevisionForProvider('feishu');
    drafts = rules.withStructuredRuleDraft(drafts, 'feishu', 'A, B, C', rev2, ['A', 'B']);
    const pRemote = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [baseSet(['A', 'B', 'Remote'])] });
    await pRemote;
    pumpMonitor();
    assert.equal(monitorRuns, 2);
    assert.equal(rules.isStructuredRuleDraftConflicted(drafts, 'feishu', rm.confirmedRuleSetForProvider('feishu')?.excludeKeywords || []), true);
    assert.equal(rules.resolveStructuredKeywordsForSave(drafts, 'feishu', rm.confirmedRuleSetForProvider('feishu')?.excludeKeywords || []), null);
  });

  await t.test('Astra P1-3 + Opus P2-1 + Nit-1: normalizeBookingStartInput resolves target date DST offsets & rejects gaps/ambiguous fall-back; year 0001/0050 preserved', () => {
    // Nit-1: years 0001 and 0050 stay in first century (never remapped to 1901/1950)
    const y0001 = bookings.parseStrictRfc3339Ms('0001-01-01T00:00:00Z');
    const y0050 = bookings.parseStrictRfc3339Ms('0050-01-01T00:00:00Z');
    assert.equal(new Date(y0001).getUTCFullYear(), 1);
    assert.equal(new Date(y0050).getUTCFullYear(), 50);

    // Subprocess timezone verification with real runtime DST transitions (no explicit tzOffsetMinutes passed)
    const moduleHref = new URL('../entry/src/main/ets/core/MeetingsBooking.ts', import.meta.url).href;
    const probeScript = `
      import * as m from ${JSON.stringify(moduleHref)};
      console.log(JSON.stringify({
        winter: m.normalizeBookingStartInput('2026-12-20T09:30'),
        summer: m.normalizeBookingStartInput('2026-07-20T09:30'),
        springGap: m.normalizeBookingStartInput('2026-03-08T02:30'),
        fallAmbig: m.normalizeBookingStartInput('2026-11-01T01:30'),
        explicitEdt: m.normalizeBookingStartInput('2026-11-01T01:30:00-04:00'),
        explicitEst: m.normalizeBookingStartInput('2026-11-01T01:30:00-05:00'),
        lordHoweStd: m.normalizeBookingStartInput('2026-07-15T09:00'),
        lordHoweDst: m.normalizeBookingStartInput('2026-12-15T09:00'),
        lordHoweGap: m.normalizeBookingStartInput('2026-10-04T02:15'),
        lordHoweAmbig: m.normalizeBookingStartInput('2027-04-04T01:45')
      }));
    `;
    const runTz = (tz) => {
      const res = spawnSync(process.execPath, ['--input-type=module', '-e', probeScript], {
        env: { ...process.env, TZ: tz },
        encoding: 'utf8'
      });
      assert.equal(res.status, 0, res.stderr);
      return JSON.parse(res.stdout.trim());
    };

    const ny = runTz('America/New_York');
    assert.equal(ny.winter, '2026-12-20T09:30:00-05:00');
    assert.equal(ny.summer, '2026-07-20T09:30:00-04:00');
    assert.equal(ny.springGap, '');
    assert.equal(ny.fallAmbig, '');
    assert.equal(ny.explicitEdt, '2026-11-01T01:30:00-04:00');
    assert.equal(ny.explicitEst, '2026-11-01T01:30:00-05:00');

    const sh = runTz('Asia/Shanghai');
    assert.equal(sh.winter, '2026-12-20T09:30:00+08:00');
    assert.equal(sh.summer, '2026-07-20T09:30:00+08:00');

    const utc = runTz('UTC');
    assert.equal(utc.summer, '2026-07-20T09:30:00Z');

    const lh = runTz('Australia/Lord_Howe');
    assert.equal(lh.lordHoweStd, '2026-07-15T09:00:00+10:30');
    assert.equal(lh.lordHoweDst, '2026-12-15T09:00:00+11:00');
    assert.equal(lh.lordHoweGap, '');
    assert.equal(lh.lordHoweAmbig, '');
  });

  await t.test('Astra P1-4 + P2-3: one-off event_id/scope contradictions route to reconcile & reject mutations; series later occurrence stays enabled; empty next skips disabled on cards', async () => {
    const mkEv = (overrides = {}) => ({
      provider: 'feishu', eventId: 'ev-A', title: 'Sync', start: futureIso(2), end: futureIso(3),
      meetingDisplay: '', isOrganizer: false, organizerName: '', inProgress: false, isPrivate: false,
      repeating: false, bookingId: 'bk-1', bookingRepeat: 'once', overlaps: [], overlapFirst: false, joinState: '',
      ...overrides
    });
    const mkBk = (overrides = {}) => bookings.parseAuthoritativeMeetingBooking({
      id: 'bk-1', provider: 'feishu', repeat: 'once', source: 'rule',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'ev-B', start: futureIso(2), end: futureIso(3) },
      ...overrides
    });

    // Contradictory one-off next.event_id -> resolve returns null & action is 'reconcile'
    const ruleOneOffWrongEv = mkBk({ repeat: 'once', source: 'rule', next: { event_id: 'ev-B', start: futureIso(2) } });
    const ownerOneOffWrongEv = mkBk({ repeat: 'once', source: 'owner', next: { event_id: 'ev-B', start: futureIso(2) } });
    assert.equal(bookings.resolveUpcomingBookingForEvent(mkEv(), [ruleOneOffWrongEv]), null);
    assert.equal(bookings.resolveUpcomingBookingActionKind(mkEv(), [ruleOneOffWrongEv], true), 'reconcile');
    assert.equal(bookings.resolveUpcomingBookingActionKind(mkEv(), [ownerOneOffWrongEv], true), 'reconcile');

    // Explicit bookingRepeat disagreement -> 'reconcile'
    const seriesBk = mkBk({ repeat: 'series', source: 'owner', next: { event_id: 'ev-A', start: futureIso(2) } });
    assert.equal(bookings.resolveUpcomingBookingActionKind(mkEv({ bookingRepeat: 'once' }), [seriesBk], true), 'reconcile');

    // Later series occurrence (ev.eventId !== matched.next.eventId) remains allowed ('cancel')
    assert.equal(bookings.resolveUpcomingBookingActionKind(mkEv({ eventId: 'ev-later', bookingRepeat: 'series' }), [seriesBk], true), 'cancel');

    // P2-3: Card skip gating hides non-rule series with null/empty next.eventId while keeping rule skip active
    assert.equal(bookings.canSkipMeetingBookingCard(mkBk({ repeat: 'series', source: 'owner', next: null })), false);
    assert.equal(bookings.canSkipMeetingBookingCard(mkBk({ repeat: 'series', source: 'owner', next: { event_id: '', start: futureIso(2) } })), false);
    assert.equal(bookings.canSkipMeetingBookingCard(mkBk({ repeat: 'series', source: 'owner', next: { event_id: 'ev-1', start: futureIso(2) } })), true);
    assert.equal(bookings.canSkipMeetingBookingCard(mkBk({ repeat: 'once', source: 'rule', next: null })), true);

    // Model rendered guards block contradictory one-off cancel/skip & empty non-rule series skip with 0 mutations
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [],
      [{ id: 'bk-1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'ev-B', start: futureIso(2) } }]
    );
    await pInit;
    assert.equal(await bm.cancelRenderedBooking(h.model, 'bk-1', 'once', 'feishu', 'ev-A'), false);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(h.queue.filter((c) => c.method === 'DELETE').length, 0);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [],
      [{ id: 'bk-rule', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'ev-B', start: futureIso(2) } }]
    );
    assert.equal(await bm.skipRenderedBooking(h.model, 'bk-rule', 'once', 'rule', '', 'feishu', 'ev-A'), null);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(h.queue.filter((c) => c.method === 'POST').length, 0);

    // Series card with missing next.eventId refuses empty skip on non-rule series
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [],
      [{ id: 'bk-ser-empty', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'ev-1', start: futureIso(2) } }]
    );
    assert.equal(await bm.skipRenderedBooking(h.model, 'bk-ser-empty', 'series', 'owner', '', 'feishu', 'ev-1'), null);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(h.queue.filter((c) => c.method === 'POST').length, 0);

    // Series later-occurrence skip succeeds cleanly when occurrence is confirmed owned in upcoming events
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'ev-2', title: 'Series 2', start: futureIso(9), end: futureIso(10), booking_id: 'bk-ser-ok', booking_repeat: 'series', repeating: true }],
      [{ id: 'bk-ser-ok', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'ev-1', start: futureIso(2) } }]
    );
    const pSkipLater = bm.skipRenderedBooking(h.model, 'bk-ser-ok', 'series', 'owner', 'ev-2', 'feishu', 'ev-2');
    const skipCall = h.take('/api/v1/meetings/bookings/bk-ser-ok/skip');
    assert.deepEqual(skipCall.body, { event_id: 'ev-2' });
    skipCall.resolve({ id: 'bk-ser-ok', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'ev-1', start: futureIso(2) } });
    await flushMicrotasks();
    await h.drainRefresh();
    assert.equal((await pSkipLater)?.id, 'bk-ser-ok');
  });

  await t.test('Astra P1-5: keyword format+parse round-trips commas, Chinese punctuation, semicolons, and quotes losslessly across edits', () => {
    const complexWords = ['Finance, Legal', 'Q1; Sync', 'Team、A，B；C', 'Say "Hi" Now'];
    const formatted = rules.formatRuleKeywordsInput(complexWords);
    assert.deepEqual(rules.parseRuleKeywordsInput(formatted), complexWords);
    // Append new keyword without splitting existing entries
    assert.deepEqual(rules.parseRuleKeywordsInput(formatted + ', Board'), [...complexWords, 'Board']);
    // Remove an entry and keep remaining boundaries intact
    const minusSecond = rules.formatRuleKeywordsInput([complexWords[0], complexWords[2], complexWords[3]]);
    assert.deepEqual(rules.parseRuleKeywordsInput(minusSecond), [complexWords[0], complexWords[2], complexWords[3]]);
    // Modify one quoted entry without corrupting others
    const edited = rules.formatRuleKeywordsInput(complexWords).replace('"Q1; Sync"', '"Q2; Sync"');
    assert.deepEqual(rules.parseRuleKeywordsInput(edited), ['Finance, Legal', 'Q2; Sync', 'Team、A，B；C', 'Say "Hi" Now']);
  });

  await t.test('Astra P2-2 + P2-6 + Opus Nit-2 & Nit-3: upcoming reconcile retry recovers rules->bookings; nanosecond formatter uses UTC epoch; padded ID trims; hide resets ruleBookingsCurrent', async () => {
    // Astra P2-6: 9-digit Go RFC3339Nano with non-zero offset formats via parseStrictRfc3339Ms
    let receivedMs = -1;
    let receivedLocale = '';
    const out = bookings.formatMeetingTimestampWith(
      '2026-12-20T17:30:00.123456789+08:00',
      Date.UTC(2026, 11, 18, 0, 0, 0),
      'en-US',
      (ms, _now, loc, timed) => {
        receivedMs = ms;
        receivedLocale = loc;
        assert.equal(timed, true);
        return 'Sun, Dec 20, 9:30 AM';
      }
    );
    assert.equal(out, 'Sun, Dec 20, 9:30 AM');
    assert.equal(receivedMs, Date.UTC(2026, 11, 20, 9, 30, 0, 123));
    assert.equal(receivedLocale, 'en-US');

    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    const fullRules = (on = false) => [{ kind: 'organizer', on }, { kind: 'title', on: false }, { kind: 'accepted', on: false }];
    const ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };
    const ev = { provider: 'feishu', event_id: 'ev-r', title: 'Auto', start: futureIso(2), end: futureIso(3), booking_id: 'bk-r', booking_repeat: 'once' };
    const bkRule = { id: 'bk-r', provider: 'feishu', repeat: 'once', source: 'rule', rule: 'organizer', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'ev-r', start: futureIso(2), end: futureIso(3) } };

    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkRule]);
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
    await flushMicrotasks();

    // Ambiguous rules PUT -> follow-up rules GET fails -> upcoming card shows 'reconcile'
    const pPut = rm.setRuleEnabled(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), 'organizer', false);
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pPut;
    coord.onRulesReconcileStateChanged();
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    assert.equal(rm.reconcileRequired, true);
    assert.equal(bookings.resolveUpcomingBookingActionKind(bm.events[0], bm.bookings, bm.bookingsSnapshotCurrent, bm.ruleBookingsCurrent, rm.reconcileRequired), 'reconcile');

    // Upcoming-card retry invokes rm.refresh (not only bm.refresh) -> triggers reconciledRevision -> refreshes bookings -> Skip restored!
    const pRuleRec = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullRules(true) }] });
    await pRuleRec;
    assert.equal(rm.reconcileRequired, false);
    coord.onRulesReconciled(h.model, ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkRule]);
    assert.equal(bookings.resolveUpcomingBookingActionKind(bm.events[0], bm.bookings, bm.bookingsSnapshotCurrent, bm.ruleBookingsCurrent, rm.reconcileRequired), 'skip');

    // Opus Nit-2: padded bookingId trims mutatingBookingId consistently
    const pSeedTrim = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [],
      [{ id: 'bk-trim', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'ev-1', start: futureIso(2) } }]
    );
    await pSeedTrim;
    const pCancelTrim = bm.cancelBooking(h.model, ' bk-trim ', 'series');
    assert.equal(bm.mutatingBookingId, 'bk-trim');
    h.take('/api/v1/meetings/bookings/bk-trim?repeat=series').resolve({ bookings: [] });
    await flushMicrotasks();
    await h.drainRefresh();
    assert.equal(await pCancelTrim, true);

    // Opus Nit-3: 403/hide resets ruleBookingsCurrent = true
    bm.markBookingsStale();
    assert.equal(bm.ruleBookingsCurrent, false);
    const pHide = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(403, 'forbidden', false, false, ''));
    await pHide;
    assert.equal(bm.hiddenByError, true);
    assert.equal(bm.ruleBookingsCurrent, true);
  });
});

test('Part A8 (R15): Isolated regressions for save-rebase vs remote conflict, MeetingSkipIntent, upcoming validation strictness, checked keyword quoting & whitespace, t/z canonicalization, fake-scheduler grant/waiting timers, create ACK guards, and Swarm target transition', async (t) => {
  await t.test('Astra P1-1 + Opus P2-1: own PUT ACK rebases newer edits and drops convergent hide/resume drafts for both title & exclude, never rebasing genuine remote conflicts', async () => {
    for (const field of ['title', 'exclude']) {
      const h = createMeetingsHarness();
      const rm = new MeetingsAutoJoinRulesModel();
      const makeSet = (kw) => ({
        provider: 'feishu',
        rules: [
          { kind: 'organizer', on: false, keywords: [] },
          { kind: 'title', on: true, keywords: field === 'title' ? kw : ['TitleKeep'] },
          { kind: 'accepted', on: false, keywords: [] }
        ],
        exclude_keywords: field === 'exclude' ? kw : ['ExcludeKeep']
      });
      const pInit = rm.refresh(h.model);
      h.take('/api/v1/meetings/rules').resolve({ sets: [makeSet(['A'])] });
      await pInit;

      let drafts = {};
      const baseRev = rm.confirmedRevisionForProvider('feishu');
      drafts = rules.withStructuredRuleDraft(drafts, 'feishu', 'A, B', baseRev, ['A']);
      const submitted = rules.resolveStructuredKeywordsForSaveChecked(drafts, 'feishu', ['A']).words;
      assert.deepEqual(submitted, ['A', 'B']);

      const pSave = field === 'title'
        ? rm.setRuleEnabled(h.model, 'feishu', baseRev, 'title', true, submitted)
        : rm.setExclusionKeywords(h.model, 'feishu', baseRev, submitted);
      h.take('/api/v1/meetings/rules').resolve({ sets: [makeSet(['A'])] });
      await flushMicrotasks();

      // (a) Continued editing during PUT -> ACK -> rebaseStructuredRuleDraft updates baseline without conflicting -> can save newer edit
      drafts = rules.withStructuredRuleDraft(drafts, 'feishu', 'A, B, C', baseRev, ['A']);
      h.take('/api/v1/meetings/rules').resolve(makeSet(['A', 'B']));
      const saved1 = await pSave;
      assert.ok(saved1);
      const nextWords = field === 'title' ? saved1.rules[1].keywords : saved1.excludeKeywords;
      drafts = rules.rebaseStructuredRuleDraft(drafts, 'feishu', ['A'], nextWords, rm.confirmedRevisionForProvider('feishu'));
      drafts = rules.reconcileStructuredRuleDrafts(drafts, rm.confirmedRuleSets(), field);
      assert.equal(rules.isStructuredRuleDraftConflicted(drafts, 'feishu', nextWords), false);
      assert.equal(rules.resolveStructuredRuleDraftText(drafts, 'feishu', nextWords), 'A, B, C');
      const newerSave = rules.resolveStructuredKeywordsForSaveChecked(drafts, 'feishu', nextWords);
      assert.equal(newerSave.status, 'ok');
      assert.deepEqual(newerSave.words, ['A', 'B', 'C']);

      // Save newer edit cleanly
      const rev2 = rm.confirmedRevisionForProvider('feishu');
      const pSave2 = field === 'title'
        ? rm.setRuleEnabled(h.model, 'feishu', rev2, 'title', true, newerSave.words)
        : rm.setExclusionKeywords(h.model, 'feishu', rev2, newerSave.words);
      h.take('/api/v1/meetings/rules').resolve({ sets: [makeSet(['A', 'B'])] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/rules').resolve(makeSet(['A', 'B', 'C']));
      assert.ok(await pSave2);

      // (b) Convergent draft matching confirmed state (e.g., hide/resume during PUT or another client committing same words) drops cleanly without conflict
      const convDrafts = rules.withStructuredRuleDraft({}, 'feishu', 'A, B, C', rev2, ['A', 'B']);
      const afterConv = rules.reconcileStructuredRuleDrafts(convDrafts, rm.confirmedRuleSets(), field);
      assert.equal(Object.keys(afterConv).includes('feishu'), false);

      // (c) Already-conflicted draft is NEVER rebased by rebaseStructuredRuleDraft
      const parsedConfSet = rules.parseMeetingRuleSet(makeSet(['A', 'B', 'C']));
      const conflicted = rules.reconcileStructuredRuleDrafts(
        rules.withStructuredRuleDraft({}, 'feishu', 'LocalOnly', 1, ['Orig']),
        [parsedConfSet],
        field
      );
      assert.equal(conflicted.feishu.conflicted, true);
      const stillConflicted = rules.rebaseStructuredRuleDraft(conflicted, 'feishu', ['Orig'], ['A', 'B', 'C'], 99);
      assert.equal(stillConflicted.feishu.conflicted, true);
      assert.deepEqual(stillConflicted.feishu.baselineKeywords, ['Orig']);
    }
  });

  await t.test('Astra P1-2: skipRenderedBooking enforces MeetingSkipIntent (next rejects E1->E2 and null; occurrence allows later series event & rejects detached event)', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const bkSeries = {
      id: 'bk-ser', provider: 'feishu', repeat: 'series', source: 'owner',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E2', start: futureIso(2), end: futureIso(3) }
    };
    const pInit = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [
        { provider: 'feishu', event_id: 'E2', title: 'S2', start: futureIso(2), end: futureIso(3), booking_id: 'bk-ser', booking_repeat: 'series', repeating: true },
        { provider: 'feishu', event_id: 'E3', title: 'S3', start: futureIso(9), end: futureIso(10), booking_id: 'bk-ser', booking_repeat: 'series', repeating: true },
        { provider: 'feishu', event_id: 'E-other', title: 'Other', start: futureIso(10), end: futureIso(11), repeating: true }
      ],
      [bkSeries]
    );
    await pInit;

    // 'next' intent with stale rendered E1 when current next is E2 -> rejected with 0 POSTs
    assert.equal(await bm.skipRenderedBooking(h.model, 'bk-ser', 'series', 'owner', 'E1', 'feishu', 'E1', 'next'), null);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(h.queue.filter((c) => c.method === 'POST').length, 0);

    // 'next' intent when current booking has next: null -> rejected with 0 POSTs
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [],
      [{ ...bkSeries, next: undefined }]
    );
    assert.equal(await bm.skipRenderedBooking(h.model, 'bk-ser', 'series', 'owner', 'E1', 'feishu', 'E1', 'next'), null);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(h.queue.filter((c) => c.method === 'POST').length, 0);

    // Re-seed with next=E2, E3 linked to bk-ser, E-other unlinked
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [
        { provider: 'feishu', event_id: 'E2', title: 'S2', start: futureIso(2), end: futureIso(3), booking_id: 'bk-ser', booking_repeat: 'series', repeating: true },
        { provider: 'feishu', event_id: 'E3', title: 'S3', start: futureIso(9), end: futureIso(10), booking_id: 'bk-ser', booking_repeat: 'series', repeating: true },
        { provider: 'feishu', event_id: 'E-other', title: 'Other', start: futureIso(10), end: futureIso(11), repeating: true }
      ],
      [bkSeries]
    );

    // Detached event E-other no longer owned by bk-ser -> rejected
    assert.equal(await bm.skipRenderedBooking(h.model, 'bk-ser', 'series', 'owner', 'E-other', 'feishu', 'E-other', 'occurrence'), null);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(h.queue.filter((c) => c.method === 'POST').length, 0);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [
      { provider: 'feishu', event_id: 'E2', title: 'S2', start: futureIso(2), end: futureIso(3), booking_id: 'bk-ser', booking_repeat: 'series', repeating: true },
      { provider: 'feishu', event_id: 'E3', title: 'S3', start: futureIso(9), end: futureIso(10), booking_id: 'bk-ser', booking_repeat: 'series', repeating: true }
    ], [bkSeries]);

    // Later series occurrence E3 while next is E2 STILL succeeds under 'occurrence' intent
    const pOccSkip = bm.skipRenderedBooking(h.model, 'bk-ser', 'series', 'owner', 'E3', 'feishu', 'E3', 'occurrence');
    const postCall = h.take('/api/v1/meetings/bookings/bk-ser/skip');
    assert.deepEqual(postCall.body, { event_id: 'E3' });
    postCall.resolve(bkSeries);
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries]);
    assert.equal((await pOccSkip)?.id, 'bk-ser');
  });

  await t.test('Astra P1-3 + P2-1: malformed upcoming snapshots cannot release reconcileRequired', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const validBk = { id: 'bk-lock', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' };
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [validBk]);
    await pInit;

    const pAmb = bm.cancelBooking(h.model, 'bk-lock', 'once');
    h.take('/api/v1/meetings/bookings/bk-lock?repeat=once').reject(new HttpFailure(0, 'timeout', true, false, ''));
    assert.equal(await pAmb, false);
    assert.equal(bm.reconcileRequired, true);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();

    for (const badUpcoming of [
      { providers: [{ provider: 'feishu', calendar: 'unknown' }], events: [], until: '2026-12-31T00:00:00Z' },
      { providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ provider: 'feishu', event_id: 'e1', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z' }], until: '2026-12-31T00:00:00Z' },
      { providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ provider: 'feishu', event_id: 'e1', title: 'S', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', booking_id: 123, booking_repeat: 'series' }], until: '2026-12-31T00:00:00Z' },
      { providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ provider: 'feishu', event_id: 'e1', title: 'S', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', booking_repeat: 'once' }], until: '2026-12-31T00:00:00Z' },
      { providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ provider: 'feishu', event_id: 'e1', title: 'S', start: '2026-12-18T10:00:00Z', end: '2026-12-18T11:00:00Z', join_state: 'bogus' }], until: '2026-12-31T00:00:00Z' }
    ]) {
      const pAttempt = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve(badUpcoming);
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [validBk] });
      await pAttempt;
      // Astra R21 P2-1: cancel barrier releases from authoritative /bookings while malformed /upcoming keeps upcomingSnapshotCurrent=false
      assert.equal(bm.upcomingSnapshotCurrent, false);
      assert.equal(bm.reconcileRequired, false);
      assert.equal(bm.lastErrorCode, 'booking_unconfirmed');
      const pRelatch = bm.cancelBooking(h.model, 'bk-lock', 'once');
      h.take('/api/v1/meetings/bookings/bk-lock?repeat=once').reject(new HttpFailure(0, 'timeout', true, false, ''));
      await pRelatch;
      h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
      assert.equal(bm.reconcileRequired, true);
    }

    const pGood = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [validBk]);
    await pGood;
    assert.equal(bm.reconcileRequired, false);
  });

  await t.test('Astra P1-4 + Opus P2-4 + Astra P2-2 + Opus P2-3 + P2-6 + Nit-2: quoting checks, internal spaces, t/z canonicalization, create ACK checks, and Swarm forbidden reset', async () => {
    // Astra P1-4 + Opus P2-4: Preserve multi-spaces & tabs via quoting; reject unterminated opening quote & trailing post-quote garbage
    const wsKeywords = ['Q3  review', 'Tab\tSync', 'Finance, Legal', ' say "hi" ', 'Simple'];
    const formatted = rules.formatRuleKeywordsInput(wsKeywords);
    assert.deepEqual(rules.parseRuleKeywordsInputChecked(formatted), { words: wsKeywords, error: '' });
    assert.deepEqual(rules.parseRuleKeywordsInputChecked('"Finance, Legal, Confidential'), { words: [], error: 'invalid_quoting' });
    assert.deepEqual(rules.parseRuleKeywordsInputChecked('"Finance, Legal"trailing'), { words: [], error: 'invalid_quoting' });
    assert.deepEqual(rules.parseRuleKeywordsInputChecked('"Finance, Legal" , Board'), { words: ['Finance, Legal', 'Board'], error: '' });
    const draftsBadQuote = rules.withStructuredRuleDraft({}, 'feishu', '"Finance, Legal, Confidential', 1, ['Finance, Legal', 'Confidential']);
    assert.deepEqual(rules.resolveStructuredKeywordsForSaveChecked(draftsBadQuote, 'feishu', ['Finance, Legal', 'Confidential']), {
      status: 'invalid_quoting',
      words: []
    });
    assert.equal(rules.meetingRuleErrorStringKey('invalid_quoting', 'invalid_request'), 'meetings_rule_err_invalid_quoting');

    // Astra P2-2 + Opus P2-3: Canonicalize lowercase 't'/'z' in booking request serialization
    assert.equal(bookings.normalizeBookingStartInput('2027-07-01t09:30:00z'), '2027-07-01T09:30:00Z');
    assert.equal(bookings.normalizeBookingStartInput('2027-07-01t09:30:00.125+08:00'), '2027-07-01T09:30:00.125+08:00');
    const typedReq = bookings.buildMeetingBookingTypedRequest('123456789', '2027-06-20t09:00:00z', '', '', Date.UTC(2027, 5, 18, 0, 0, 0));
    assert.equal(typedReq?.start, '2027-06-20T09:00:00Z');

    // Astra P2-6: submitBooking rejects contradictory one-off next.event_id AND series ACK for typed booking, allows series next difference
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E1', title: 'Meet', start: futureIso(2), end: futureIso(3), repeating: true }],
      []
    );
    await pInit;

    const pBadOcc = bm.bookOccurrence(h.model, 'feishu', 'E1', 'once');
    h.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-bad-occ', provider: 'feishu', repeat: 'once', source: 'owner',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E2', start: futureIso(2), end: futureIso(3) }
    });
    assert.equal(await pBadOcc, null);
    assert.equal(bm.reconcileRequired, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], []);
    assert.equal(bm.reconcileRequired, false);

    const pBadTypedSeries = bm.bookTyped(h.model, 'https://meet.example.com/t1', futureIso(3), '', 'feishu');
    h.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-bad-series', provider: 'feishu', repeat: 'series', source: 'owner',
      created_at: '2026-12-18T00:00:00Z'
    });
    assert.equal(await pBadTypedSeries, null);
    assert.equal(bm.reconcileRequired, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], []);

    const pReseedE1 = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E1', title: 'Meet', start: futureIso(2), end: futureIso(3), repeating: true }],
      []
    );
    await pReseedE1;
    const pSeriesOk = bm.bookOccurrence(h.model, 'feishu', 'E1', 'series');
    h.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-ser-ok', provider: 'feishu', repeat: 'series', source: 'owner',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E2', start: futureIso(9), end: futureIso(10) }
    });
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], []);
    assert.equal((await pSeriesOk)?.id, 'bk-ser-ok');

    // Astra Nit-2: SwarmBoardModel resets forbidden=false immediately when switching targets
    const sbQueue = [];
    const sbModel = {
      connected: true, demo: false, features: [], connectionGeneration: () => 1, scope: () => 's',
      owns: () => true, repo: () => ({ call: (path) => { const d = deferred(); sbQueue.push({ path, ...d }); return d.promise; } })
    };
    const sb = new SwarmBoardModel();
    const pTargetA = sb.refreshBoard(sbModel, { assistant: false, mid: 'm', sid: 'sA' });
    sbQueue.shift().reject(new HttpFailure(403, 'forbidden', false, false, ''));
    await pTargetA;
    assert.equal(sb.forbidden, true);
    const pTargetB = sb.refreshBoard(sbModel, { assistant: false, mid: 'm', sid: 'sB' });
    // Immediately upon switching targets (before B resolves), forbidden must already be cleared
    assert.equal(sb.forbidden, false);
    sbQueue.shift().resolve({ title: 'B', members: [], messages: [], has_more: false });
    await pTargetB;
    assert.equal(sb.forbidden, false);
  });

  await t.test('Astra P2-3 + P2-5 + Nit-4: fake-scheduler waiting join polling, bounded grant backoff, and O(1) upcoming action descriptor', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    let nextTimerId = 1;
    const timers = new Map();
    const fakeScheduler = {
      setTimeout: (fn, ms) => {
        const id = nextTimerId++;
        timers.set(id, { id, fn, ms });
        return id;
      },
      clearTimeout: (id) => { timers.delete(id); }
    };
    const fireTimerByDelay = async (ms) => {
      const entry = [...timers.values()].find((x) => x.ms === ms);
      assert.ok(entry, `expected timer with delay ${ms}`);
      timers.delete(entry.id);
      entry.fn();
      await flushMicrotasks();
    };

    const coord = new MeetingsSessionCoordinator(bm, rm, fakeScheduler);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }], [], []);
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    // Grant launch starts bounded backoff polling and clears once calendar becomes 'ready'
    const opened = [];
    const pGrant = coord.launchCalendarGrant(h.model, bm.providers[0], () => ctx, async (u) => { opened.push(u); });
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/start' });
    assert.equal(await pGrant, true);
    assert.equal(opened.length, 1);
    assert.equal([...timers.values()].some((t) => t.ms === 3000), true);
    await fireTimerByDelay(3000);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], []);
    assert.equal([...timers.values()].some((t) => t.ms === 6000), false);

    // Waiting join schedules single 15s poll, re-arms on waiting, stops on terminal 'joined', and clears on hide/teardown
    const pWait = bm.joinByInput(h.model, 'https://meet.example.com/wait');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'jn-sched', state: 'waiting' });
    await pWait;
    coord.syncWaitingJoinPoll(h.model, () => ctx);
    assert.equal([...timers.values()].filter((t) => t.ms === bookings.MEETINGS_POLL_INTERVAL_MS).length, 1);
    await fireTimerByDelay(bookings.MEETINGS_POLL_INTERVAL_MS);
    h.take('/api/v1/meetings/joins/jn-sched').resolve({ provider: 'feishu', join_id: 'jn-sched', state: 'waiting' });
    await flushMicrotasks();
    assert.equal([...timers.values()].filter((t) => t.ms === bookings.MEETINGS_POLL_INTERVAL_MS).length, 1);
    await fireTimerByDelay(bookings.MEETINGS_POLL_INTERVAL_MS);
    h.take('/api/v1/meetings/joins/jn-sched').resolve({ provider: 'feishu', join_id: 'jn-sched', state: 'joined' });
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.state, 'joined');
    assert.equal(timers.size, 0);

    // Pause on hide clears active wait timer
    const pWait2 = bm.joinByInput(h.model, 'https://meet.example.com/wait2');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'jn-sched-2', state: 'waiting' });
    await pWait2;
    coord.syncWaitingJoinPoll(h.model, () => ctx);
    assert.equal(timers.size, 1);
    ctx = { ...ctx, visible: false };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    assert.equal(timers.size, 0);
    coord.teardown(() => {});

    // Astra Nit-4: O(1) resolveUpcomingOccurrenceAction descriptor parity
    const bks = [
      bookings.parseAuthoritativeMeetingBooking({ id: 'b-own', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z' }),
      bookings.parseAuthoritativeMeetingBooking({ id: 'b-rule', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'e-rule', start: futureIso(2) } })
    ];
    const idx = bookings.indexBookingsById(bks);
    const evOwn = { provider: 'feishu', eventId: 'e-own', title: 'Own', start: futureIso(2), end: futureIso(3), meetingDisplay: '', isOrganizer: false, organizerName: '', inProgress: false, isPrivate: false, repeating: true, bookingId: 'b-own', bookingRepeat: 'series', overlaps: [], overlapFirst: false, joinState: '' };
    const evRule = { ...evOwn, eventId: 'e-rule', bookingId: 'b-rule', bookingRepeat: 'once', repeating: false };
    assert.deepEqual(bookings.resolveUpcomingOccurrenceAction(evOwn, idx, true, true, false), {
      kind: 'cancel', matched: bks[0], repeat: 'series', source: 'owner'
    });
    assert.deepEqual(bookings.resolveUpcomingOccurrenceAction(evRule, idx, true, true, false), {
      kind: 'skip', matched: bks[1], repeat: 'once', source: 'rule'
    });
    assert.equal(bookings.resolveUpcomingOccurrenceAction(evRule, idx, true, false, true).kind, 'reconcile');
  });
});

test('Part A9 (R16): Isolated regressions for pre-PUT concurrency, semantic rules & booking ACKs, strict CSV quoting, occurrence ownership, pre-launch grant tracking, single-flight poll, join_state badge, collectionRevision, full backoff, and draft controller', async (t) => {
  await t.test('Astra P1-1: pre-PUT authoritative GET aborts on remote privacy/rule change with 0 PUTs, refreshes baseline, sets rules_changed, and handles hide', async () => {
    const h = createMeetingsHarness();
    const rm = new MeetingsAutoJoinRulesModel();
    const baseSet = (priv, unans, orgOn, excl, titleWords) => ({
      provider: 'feishu',
      rules: [
        { kind: 'organizer', on: orgOn, keywords: [] },
        { kind: 'title', on: titleWords.length > 0, keywords: titleWords },
        { kind: 'accepted', on: false, keywords: [] }
      ],
      exclude_keywords: excl,
      include_private: priv,
      include_unanswered: unans
    });

    const pInit = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [baseSet(true, true, false, [], ['Standup'])] });
    await pInit;
    const rev0 = rm.confirmedRevisionForProvider('feishu');

    let draftState = {
      titleDrafts: rules.withStructuredRuleDraft({}, 'feishu', 'Standup, Urgent', rev0, ['Standup']),
      excludeDrafts: {},
      titleEditors: { feishu: true },
      inFlightSave: null
    };

    // Another client changed include_private=false & exclude_keywords=['Confidential'] between GET and local toggle!
    const pToggle = rm.setRuleEnabled(h.model, 'feishu', rev0, 'organizer', true);
    const preGet = h.take('/api/v1/meetings/rules');
    assert.equal(preGet.method, 'GET');
    preGet.resolve({ sets: [baseSet(false, true, false, ['Confidential'], ['Standup'])] });
    const res = await pToggle;
    assert.equal(res, null);
    assert.equal(h.queue.length, 0);
    assert.equal(rm.validationError, 'rules_changed');
    assert.equal(rm.savingProvider, '');
    assert.equal(rm.confirmedRuleSetForProvider('feishu')?.includePrivate, false);
    assert.deepEqual(rm.confirmedRuleSetForProvider('feishu')?.excludeKeywords, ['Confidential']);
    assert.equal(rm.ruleSets[0].rules[0].on, false);

    // @Monitor('confirmedDataRevision') reconciles open draft: title keywords were unchanged so draft survives!
    draftState = rules.reconcileRuleDraftStateOnConfirmed(draftState, rm.confirmedRuleSets(), rm.baselineCurrent, rm.savingProvider);
    assert.equal(rules.isStructuredRuleDraftConflicted(draftState.titleDrafts, 'feishu', ['Standup']), false);

    // Same-field divergence marks exclusion draft conflicted without PUT
    const rev1 = rm.confirmedRevisionForProvider('feishu');
    draftState = {
      ...draftState,
      excludeDrafts: rules.withStructuredRuleDraft({}, 'feishu', 'Confidential, Internal', rev1, ['Confidential'])
    };
    const pExclSave = rm.setExclusionKeywords(h.model, 'feishu', rev1, ['Confidential', 'Internal']);
    h.take('/api/v1/meetings/rules').resolve({ sets: [baseSet(false, true, false, ['Confidential', 'Board'], ['Standup'])] });
    assert.equal(await pExclSave, null);
    assert.equal(h.queue.length, 0);
    assert.equal(rm.validationError, 'rules_changed');
    draftState = rules.reconcileRuleDraftStateOnConfirmed(draftState, rm.confirmedRuleSets(), rm.baselineCurrent, rm.savingProvider);
    assert.equal(rules.isStructuredRuleDraftConflicted(draftState.excludeDrafts, 'feishu', rm.confirmedRuleSetForProvider('feishu')?.excludeKeywords || []), true);

    // Page hide during pre-PUT GET aborts cleanly with 0 PUTs
    const rev2 = rm.confirmedRevisionForProvider('feishu');
    const pHideGet = rm.setExclusionFlag(h.model, 'feishu', rev2, 'private', true);
    const hidePreGet = h.take('/api/v1/meetings/rules');
    rm.suspendForHide();
    hidePreGet.resolve({ sets: [baseSet(false, true, false, ['Confidential', 'Board'], ['Standup'])] });
    assert.equal(await pHideGet, null);
    assert.equal(h.queue.length, 0);
    rm.resumeFromHide();
    const pResumeRef = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [baseSet(false, true, false, ['Confidential', 'Board'], ['Standup'])] });
    await pResumeRef;
  });

  await t.test('Astra P1-2 + P2-4: contradictory valid rules ACKs rejected & rolled back; Go oneSpaced canonicalization reconciles & enforces 40-char limit', async () => {
    const h = createMeetingsHarness();
    const rm = new MeetingsAutoJoinRulesModel();
    const makeWire = (overrides = {}) => ({
      provider: 'feishu',
      rules: [
        { kind: 'organizer', on: overrides.orgOn ?? false, keywords: [] },
        { kind: 'title', on: overrides.titleOn ?? true, keywords: overrides.titleWords ?? ['Standup'] },
        { kind: 'accepted', on: false, keywords: [] }
      ],
      exclude_keywords: overrides.exclWords ?? ['Internal'],
      include_private: overrides.includePrivate ?? true,
      include_unanswered: overrides.includeUnanswered ?? false
    });

    const p0 = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [makeWire()] });
    await p0;

    // Table-driven contradictory structurally valid 200 ACKs
    const scenarios = [
      {
        name: 'unchanged title keywords',
        op: (rev) => rm.setRuleEnabled(h.model, 'feishu', rev, 'title', true, ['Standup', 'Urgent']),
        ack: makeWire({ titleWords: ['Standup'] }),
        wantConf: ['Internal']
      },
      {
        name: 'unchanged exclusions',
        op: (rev) => rm.setExclusionKeywords(h.model, 'feishu', rev, ['Internal', 'Confidential']),
        ack: makeWire({ exclWords: ['Internal'] }),
        wantConf: ['Internal']
      },
      {
        name: 'unchanged organizer toggle',
        op: (rev) => rm.setRuleEnabled(h.model, 'feishu', rev, 'organizer', true),
        ack: makeWire({ orgOn: false }),
        wantConf: ['Internal']
      },
      {
        name: 'contradictory include_private flag',
        op: (rev) => rm.setExclusionFlag(h.model, 'feishu', rev, 'private', true),
        ack: makeWire({ includePrivate: true }),
        wantConf: ['Internal']
      }
    ];
    for (const sc of scenarios) {
      const rev = rm.confirmedRevisionForProvider('feishu');
      const pOp = sc.op(rev);
      h.take('/api/v1/meetings/rules').resolve({ sets: [makeWire()] });
      await flushMicrotasks();
      const putCall = h.take('/api/v1/meetings/rules');
      assert.equal(putCall.method, 'PUT', sc.name);
      putCall.resolve(sc.ack);
      assert.equal(await pOp, null, `${sc.name}: contradictory ACK must return null`);
      assert.equal(rm.reconcileRequired, true, `${sc.name}: reconcileRequired must latch`);
      assert.equal(rm.lastErrorCode, 'unknown', `${sc.name}: error code unknown`);
      assert.deepEqual(rm.confirmedRuleSetForProvider('feishu')?.excludeKeywords, sc.wantConf);
      assert.deepEqual(rm.confirmedRuleSetForProvider('feishu')?.rules[1].keywords, ['Standup']);
      // Recover cleanly
      h.take('/api/v1/meetings/rules').resolve({ sets: [makeWire()] });
      await flushMicrotasks();
      assert.equal(rm.reconcileRequired, false);
    }

    // P2-4: Go oneSpaced() + dedup semantics
    const parsedWs = rules.parseRuleKeywordsInputChecked('"Q3  review", "Tab\tSync", "q3 review"');
    assert.deepEqual(parsedWs, { words: ['Q3  review', 'Tab\tSync', 'q3 review'], error: '' });
    assert.deepEqual(rules.canonicalizeMeetingKeywordsForServer(parsedWs.words), ['Q3  review'.trim().replace(/\s+/g, ' '), 'Tab\tSync'.trim().replace(/\s+/g, ' ')]);
    assert.deepEqual(rules.canonicalizeMeetingKeywordsForServer(['  Q3\t\treview  ', 'q3 review']), ['Q3 review']);

    // 41 chars before oneSpaced -> 40 chars after oneSpaced -> VALID per Go rulesOf()!
    const padded40 = 'a'.repeat(20) + '  ' + 'b'.repeat(19);
    const validAfterCollapse = rules.withUpdatedRule(rm.ruleSets[0], 'title', true, [padded40]);
    assert.equal(rules.validateMeetingRuleSet(validAfterCollapse), '');
    const payload = rules.buildMeetingRuleSetPayload(validAfterCollapse);
    assert.deepEqual(payload.rules[1].keywords, ['a'.repeat(20) + ' ' + 'b'.repeat(19)]);

    // Ambiguous/normalized ACK + ambiguous-write GET reconciliation accept server-normalized words
    const revNorm = rm.confirmedRevisionForProvider('feishu');
    let drafts = rules.withStructuredRuleDraft({}, 'feishu', '"Q3  review", "Tab\tSync"', revNorm, ['Standup']);
    const pNormSave = rm.setRuleEnabled(h.model, 'feishu', revNorm, 'title', true, ['Q3  review', 'Tab\tSync']);
    h.take('/api/v1/meetings/rules').resolve({ sets: [makeWire()] });
    await flushMicrotasks();
    const putNorm = h.take('/api/v1/meetings/rules');
    assert.deepEqual(putNorm.body.rules[1].keywords, ['Q3 review', 'Tab Sync']);
    putNorm.resolve(makeWire({ titleWords: ['Q3 review', 'Tab Sync'] }));
    const savedNorm = await pNormSave;
    assert.ok(savedNorm);
    assert.equal(rm.reconcileRequired, false);
    drafts = rules.reconcileStructuredRuleDrafts(drafts, rm.confirmedRuleSets(), 'title');
    assert.equal(Object.keys(drafts).includes('feishu'), false);

    // Ambiguous PUT + recovery GET returning Go-normalized words clears error!
    const revAmb = rm.confirmedRevisionForProvider('feishu');
    const pNormAmb = rm.setExclusionKeywords(h.model, 'feishu', revAmb, ['Budget  Q4']);
    h.take('/api/v1/meetings/rules').resolve({ sets: [makeWire({ titleWords: ['Q3 review', 'Tab Sync'] })] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(0, 'timeout', true, false, ''));
    assert.equal(await pNormAmb, null);
    assert.equal(rm.reconcileRequired, true);
    h.take('/api/v1/meetings/rules').resolve({
      sets: [makeWire({ titleWords: ['Q3 review', 'Tab Sync'], exclWords: ['Budget Q4'] })]
    });
    await flushMicrotasks();
    assert.equal(rm.reconcileRequired, false);
    assert.equal(rm.lastErrorCode, '');
  });

  await t.test('Astra P1-3: booking reconciliation clears error ONLY when snapshot confirms cancel, rule skip, series skip, or create', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const ev1 = { provider: 'feishu', event_id: 'E1', title: 'Series 1', start: futureIso(2), end: futureIso(3), booking_id: 'bk-ser', booking_repeat: 'series', repeating: true };
    const ev2 = { provider: 'feishu', event_id: 'E2', title: 'Series 2', start: futureIso(9), end: futureIso(10), booking_id: 'bk-ser', booking_repeat: 'series', repeating: true };
    const bkSer = { id: 'bk-ser', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E1', start: futureIso(2), end: futureIso(3) } };
    const bkRule = { id: 'bk-rule', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-r', start: futureIso(4), end: futureIso(5) } };

    const p0 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev1, ev2], [bkSer, bkRule]);
    await p0;

    // 1. Rule skip: recovery GET still has bk-rule -> error stays 'booking_unconfirmed'; recovery GET drops bk-rule -> error clears
    const pSkipRuleAmb = bm.skipBookingOccurrence(h.model, 'bk-rule', '');
    h.take('/api/v1/meetings/bookings/bk-rule/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkipRuleAmb;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev1, ev2], [bkSer, bkRule]);
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    const pSkipRuleOk = bm.skipBookingOccurrence(h.model, 'bk-rule', '');
    h.take('/api/v1/meetings/bookings/bk-rule/skip').resolve({ id: 'wrong-id' });
    await pSkipRuleOk;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev1, ev2], [bkSer]);
    assert.equal(bm.lastErrorCode, '');

    // 2. Series next skip (E1): still next=E1 retains error; advanced to next=E2 clears error
    const pSkipSerAmb = bm.skipBookingOccurrence(h.model, 'bk-ser', 'E1');
    h.take('/api/v1/meetings/bookings/bk-ser/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkipSerAmb;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev1, ev2], [bkSer]);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    const bkSerNext2 = { ...bkSer, next: { event_id: 'E2', start: futureIso(9), end: futureIso(10) } };
    const pSkipSerOk = bm.skipBookingOccurrence(h.model, 'bk-ser', 'E1');
    h.take('/api/v1/meetings/bookings/bk-ser/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkipSerOk;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev1, booking_id: '', booking_repeat: '' }, ev2], [bkSerNext2]);
    assert.equal(bm.lastErrorCode, '');

    // 3. Occurrence create & typed create
    const evFree = { provider: 'feishu', event_id: 'E-free', title: 'Free', start: futureIso(5), end: futureIso(6) };
    const pSeedFree = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evFree], [bkSerNext2]);
    await pSeedFree;
    const pOccCreateFail = bm.bookOccurrence(h.model, 'feishu', 'E-free', 'once');
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pOccCreateFail;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evFree], [bkSerNext2]);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    const pOccCreateOk = bm.bookOccurrence(h.model, 'feishu', 'E-free', 'once');
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pOccCreateOk;
    const bkFree = { id: 'bk-free', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-free', start: futureIso(5), end: futureIso(6) } };
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...evFree, booking_id: 'bk-free', booking_repeat: 'once' }], [bkSerNext2, bkFree]);
    assert.equal(bm.lastErrorCode, '');

    const typedStart = futureIso(7);
    const pTypedAmb = bm.bookTyped(h.model, 'https://meet.example.com/typed-rec', typedStart, '', 'feishu');
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pTypedAmb;
    const bkTyped = { id: 'bk-typed-rec', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { start: typedStart } };
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSerNext2, bkFree, bkTyped]);
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');
    assert.equal(bm.bookings.some((b) => b.id === 'bk-typed-rec'), true);
  });

  await t.test('Astra P1-4: unescaped internal/orphan quotes rejected on both title and exclusion save paths with 0 PUTs', async () => {
    const rm = new MeetingsAutoJoinRulesModel();
    const h = createMeetingsHarness();
    const baseSet = { provider: 'feishu', rules: [{ kind: 'organizer', on: false }, { kind: 'title', on: true, keywords: ['Orig'] }, { kind: 'accepted', on: false }] };
    const p0 = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [baseSet] });
    await p0;

    for (const bad of ['Finance, Legal", Confidential', 'Alpha"Beta, Gamma', '"Unclosed', '"Closed"trailing']) {
      assert.deepEqual(rules.parseRuleKeywordsInputChecked(bad), { words: [], error: 'invalid_quoting' }, bad);
      for (const draftsCheck of [
        rules.resolveStructuredKeywordsForSaveChecked(rules.withStructuredRuleDraft({}, 'feishu', bad, 1, ['Orig']), 'feishu', ['Orig']),
        rules.resolveStructuredKeywordsForSaveChecked(rules.withStructuredRuleDraft({}, 'feishu', bad, 1, []), 'feishu', [])
      ]) {
        assert.equal(draftsCheck.status, 'invalid_quoting', bad);
        rm.reportValidationError('invalid_quoting');
        assert.equal(rm.validationError, 'invalid_quoting');
        assert.equal(h.queue.length, 0);
      }
    }
    // Escaped doubled quotes parse losslessly
    assert.deepEqual(rules.parseRuleKeywordsInputChecked('"Say ""Hi"" Now", Ops'), { words: ['Say "Hi" Now', 'Ops'], error: '' });
  });

  await t.test('Astra P2-1 + P2-2 + Nit-3: positive occurrence ownership, hide-before-openLink-settles, and complete 4-step bounded grant backoff', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    let nextTimerId = 1;
    const timers = new Map();
    const fakeScheduler = {
      setTimeout: (fn, ms) => { const id = nextTimerId++; timers.set(id, { id, fn, ms }); return id; },
      clearTimeout: (id) => { timers.delete(id); }
    };
    const coord = new MeetingsSessionCoordinator(bm, rm, fakeScheduler);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'ready' }],
      [{ provider: 'zoom', event_id: 'E3', title: 'Zoom E3', start: futureIso(9), end: futureIso(10), booking_id: 'bk-z', booking_repeat: 'series', repeating: true }],
      [
        { id: 'bk-ser', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E2', start: futureIso(2) } },
        { id: 'bk-z', provider: 'zoom', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E3', start: futureIso(9) } }
      ]
    );
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    // P2-1: 'occurrence' rejects disappeared feishu E3 (present only under zoom), rejects renderedEventId mismatch, while 'next' stays independent of events
    assert.equal(await bm.skipRenderedBooking(h.model, 'bk-ser', 'series', 'owner', 'E3', 'feishu', 'E3', 'occurrence'), null);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'needs_grant' }],
      [{ provider: 'feishu', event_id: 'E3', title: 'E3', start: futureIso(9), end: futureIso(10), booking_id: 'bk-ser', booking_repeat: 'series', repeating: true }],
      [{ id: 'bk-ser', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E2', start: futureIso(2) } }]
    );
    assert.equal(await bm.skipRenderedBooking(h.model, 'bk-ser', 'series', 'owner', 'E3', 'feishu', 'E2', 'occurrence'), null);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }], [], [{ id: 'bk-ser', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E2', start: futureIso(2) } }]);
    const pNextOk = bm.skipRenderedBooking(h.model, 'bk-ser', 'series', 'owner', 'E2', 'feishu', 'E2', 'next');
    h.take('/api/v1/meetings/bookings/bk-ser/skip').resolve({ id: 'bk-ser', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E4', start: futureIso(16) } });
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }], [], []);
    assert.equal((await pNextOk)?.next?.eventId, 'E4');

    // P2-2: Hide occurs BEFORE deferred openLink resolves -> restore sees needs_grant & arms 3000ms retry!
    const openDefer = deferred();
    const pHideGrant = coord.launchCalendarGrant(h.model, bm.providers[0], () => ctx, () => openDefer.promise);
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/hide-race' });
    await flushMicrotasks();
    ctx = { ...ctx, visible: false };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    openDefer.resolve();
    await pHideGrant;
    assert.equal(timers.size, 0);
    assert.equal(h.queue.length, 0);

    // Same-owner restore -> arms full [3000, 6000, 12000, 20000] sequence on persisting needs_grant & stops after 4th attempt
    ctx = { ...ctx, visible: true };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }], [], []);
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    // Nit-1/Nit-3: Verify complete [3000, 6000, 12000, 20000] sequence, 1 request at a time, stops with 0 timers after 4th attempt (and on 4x HTTP 503 failure)
    const observedDelays = [];
    for (const expectedDelay of [3000, 6000, 12000, 20000]) {
      assert.equal(timers.size, 1);
      const entry = [...timers.values()][0];
      assert.equal(entry.ms, expectedDelay);
      observedDelays.push(entry.ms);
      timers.delete(entry.id);
      entry.fn();
      await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }], [], []);
    }
    assert.deepEqual(observedDelays, [3000, 6000, 12000, 20000]);
    assert.equal(timers.size, 0);

    // Astra Nit-1: 4x HTTP 503 failures during grant retry backoff also consume the bounded [3000, 6000, 12000, 20000] budget and stop
    const pGrant503 = coord.launchCalendarGrant(h.model, bm.providers[0], () => ctx, async () => {});
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/503-budget' });
    assert.equal(await pGrant503, true);
    const delaysOn503 = [];
    for (const expectedDelay of [3000, 6000, 12000, 20000]) {
      assert.equal(timers.size, 1);
      const entry = [...timers.values()][0];
      assert.equal(entry.ms, expectedDelay);
      delaysOn503.push(entry.ms);
      timers.delete(entry.id);
      entry.fn();
      h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
    }
    assert.deepEqual(delaysOn503, [3000, 6000, 12000, 20000]);
    assert.equal(timers.size, 0);

    // Verify failing openLink cleans up pendingGrantProviders so hide->restore does NOT arm retry, and mid-delay hide cancels
    const pReFreshProviders = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }], [], []);
    await pReFreshProviders;
    // R33 (Opus P1-1): server explicitly reported `needs_grant && !grantPending`, so the prior retained
    // link is pruned and the next launch issues a fresh grant POST.
    const pFailOpen = coord.launchCalendarGrant(h.model, bm.providers[0], () => ctx, () => Promise.reject(new Error('open_fail')));
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/503-retry' });
    assert.equal(await pFailOpen, false);
    assert.equal(bm.lastErrorCode, 'calendar_grant_unavailable');
    ctx = { ...ctx, visible: false };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    ctx = { ...ctx, visible: true };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }], [], []);
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();
    assert.equal(timers.size, 0);

    // Mid-delay cancellation check
    const pArmCancel = coord.launchCalendarGrant(h.model, bm.providers[0], () => ctx, async () => {});
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/mid-cancel' });
    await pArmCancel;
    assert.equal([...timers.values()][0].ms, 3000);
    coord.teardown(() => {});
    assert.equal(timers.size, 0);
  });

  await t.test('Astra P2-3 + P2-5 + P2-7 + Nit-2 + Nit-4: single-flight polling, join_state badge, collectionRevision stability, resolver parity, and pure save settlement controller', async (st) => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    let nextTimerId = 1;
    const timers = new Map();
    const fakeScheduler = {
      setTimeout: (fn, ms) => { const id = nextTimerId++; timers.set(id, { id, fn, ms }); return id; },
      clearTimeout: (id) => { timers.delete(id); }
    };
    const coord = new MeetingsSessionCoordinator(bm, rm, fakeScheduler);
    st.after(() => coord.teardown(() => {}));
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E1', title: 'Evt 1', start: futureIso(2), end: futureIso(3) }],
      []
    );
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    // P2-3 + P2-7: Start waiting join -> concurrent restore/manual/timer polls coalesce to 1 GET; unchanged waiting->waiting bumps dataRevision WITHOUT bumping collectionRevision
    const pJoin = bm.joinByInput(h.model, 'https://meet.example.com/single-flight');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'jn-sf', state: 'waiting' });
    await pJoin;
    if (h.queue.length > 0) {
      await h.drainRefresh(
        [{ provider: 'feishu', calendar: 'ready' }],
        [{ provider: 'feishu', event_id: 'E1', title: 'Evt 1', start: futureIso(2), end: futureIso(3), join_id: 'jn-sf', join_state: 'waiting' }],
        []
      );
    }
    const colRev0 = bm.collectionRevision;
    const dataRev0 = bm.dataRevision;

    const p1 = bm.pollActiveJoin(h.model);
    const p2 = bm.pollActiveJoin(h.model);
    assert.equal(h.queue.filter((c) => c.path.includes('/meetings/joins/jn-sf')).length, 1);
    h.take('/api/v1/meetings/joins/jn-sf').resolve({ provider: 'feishu', join_id: 'jn-sf', state: 'waiting' });
    const [r1, r2] = await Promise.all([p1, p2]);
    assert.equal(r1?.state, 'waiting');
    assert.equal(r2?.state, 'waiting');
    assert.ok(bm.dataRevision > dataRev0);
    assert.equal(bm.collectionRevision, colRev0, 'Unchanged waiting->waiting poll must NOT bump collectionRevision');

    // Slow active poll cancelled by cancelActiveJoin -> old poll invalidated, new attempt works cleanly without flag corruption
    const pSlow = bm.pollActiveJoin(h.model);
    const slowPollCall = h.take('/api/v1/meetings/joins/jn-sf');
    const pCancel = bm.cancelActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/jn-sf').resolve({ provider: 'feishu', join_id: 'jn-sf', state: 'cancelled' });
    assert.equal(await pCancel, true);
    slowPollCall.resolve({ provider: 'feishu', join_id: 'jn-sf', state: 'waiting' });
    assert.equal(await pSlow, null);
    assert.equal(bm.activeJoin?.state, 'cancelled');

    // P2-5: meetingJoinStatusStringKey + typed booking joinId without state
    assert.equal(bookings.meetingJoinStatusStringKey('waiting'), 'meetings_join_state_waiting');
    assert.equal(bookings.meetingJoinStatusStringKey('joined'), 'meetings_join_state_joined');
    assert.equal(bookings.meetingJoinStatusStringKey('cancelled'), 'meetings_join_state_cancelled');
    assert.equal(bookings.meetingJoinStatusStringKey('failed'), 'meetings_join_state_failed');
    assert.equal(bookings.meetingJoinStatusStringKey('', 'jn-req-1'), 'meetings_join_state_requested');
    assert.equal(bookings.meetingJoinStatusStringKey('', ''), '');
    const parsedTypedReq = bookings.parseAuthoritativeMeetingBooking({
      id: 'bk-typed-req', provider: 'feishu', repeat: 'once', source: 'owner',
      created_at: '2026-12-18T00:00:00Z',
      next: { start: futureIso(2), join_id: 'jn-req-1' }
    });
    assert.equal(bookings.meetingJoinStatusStringKey(parsedTypedReq.next.joinState, parsedTypedReq.next.joinId), 'meetings_join_state_requested');

    // Nit-2: equivalence between resolveUpcomingBookingActionKind and resolveUpcomingOccurrenceAction
    const bkArr = [
      bookings.parseAuthoritativeMeetingBooking({ id: 'bk-a', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-a', start: futureIso(2) } }),
      bookings.parseAuthoritativeMeetingBooking({ id: 'bk-b', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-b', start: futureIso(2) } })
    ];
    const bkMap = bookings.indexBookingsById(bkArr);
    const evCases = [
      { provider: 'feishu', eventId: 'E-0', title: '0', start: futureIso(2), end: futureIso(3), meetingDisplay: '', isOrganizer: false, organizerName: '', inProgress: false, isPrivate: false, repeating: false, bookingId: '', bookingRepeat: '', overlaps: [], overlapFirst: false, joinState: '' },
      { provider: 'feishu', eventId: 'E-a', title: 'A', start: futureIso(2), end: futureIso(3), meetingDisplay: '', isOrganizer: false, organizerName: '', inProgress: false, isPrivate: false, repeating: false, bookingId: 'bk-a', bookingRepeat: 'once', overlaps: [], overlapFirst: false, joinState: '' },
      { provider: 'feishu', eventId: 'E-b', title: 'B', start: futureIso(2), end: futureIso(3), meetingDisplay: '', isOrganizer: false, organizerName: '', inProgress: false, isPrivate: false, repeating: false, bookingId: 'bk-b', bookingRepeat: 'once', overlaps: [], overlapFirst: false, joinState: '' },
      { provider: 'feishu', eventId: 'E-miss', title: 'M', start: futureIso(2), end: futureIso(3), meetingDisplay: '', isOrganizer: false, organizerName: '', inProgress: false, isPrivate: false, repeating: false, bookingId: 'bk-missing', bookingRepeat: 'once', overlaps: [], overlapFirst: false, joinState: '' }
    ];
    for (const evCase of evCases) {
      for (const snap of [true, false]) {
        for (const ruleCurr of [true, false]) {
          for (const recReq of [true, false]) {
            assert.equal(
              bookings.resolveUpcomingBookingActionKind(evCase, bkArr, snap, ruleCurr, recReq),
              bookings.resolveUpcomingOccurrenceAction(evCase, bkMap, snap, ruleCurr, recReq).kind
            );
          }
        }
      }
    }

    // Nit-4: Execute production reconcileRuleDraftStateOnConfirmed & settleRuleKeywordSaveState against MeetingsAutoJoinRulesModel
    const makeRuleSet = (words) => ({
      provider: 'feishu',
      rules: [{ kind: 'organizer', on: false }, { kind: 'title', on: true, keywords: words }, { kind: 'accepted', on: false }],
      exclude_keywords: ['Excl'],
      include_private: true,
      include_unanswered: false
    });
    const pR0 = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [makeRuleSet(['K1'])] });
    await pR0;
    const revStart = rm.confirmedRevisionForProvider('feishu');
    let state = {
      titleDrafts: rules.withStructuredRuleDraft({}, 'feishu', 'K1, K2', revStart, ['K1']),
      excludeDrafts: {},
      titleEditors: { feishu: true },
      inFlightSave: null
    };
    const save1 = { provider: 'feishu', field: 'title', expectedBaseline: ['K1'], lifecycleRev: 1, fieldRev: 1 };
    state = { ...state, inFlightSave: save1 };
    // Contradictory/failed ACK -> saved === null keeps draft intact
    const pFailSave = rm.setRuleEnabled(h.model, 'feishu', revStart, 'title', true, ['K1', 'K2']);
    h.take('/api/v1/meetings/rules').resolve({ sets: [makeRuleSet(['K1'])] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    const nullSaved = await pFailSave;
    assert.equal(nullSaved, null);
    state = rules.settleRuleKeywordSaveState(state, save1, 1, 1, nullSaved, rm.confirmedRevisionForProvider('feishu'), rm.confirmedRuleSets(), rm.baselineCurrent, rm.savingProvider);
    assert.equal(state.inFlightSave, null);
    assert.equal(state.titleDrafts.feishu.text, 'K1, K2');
    assert.equal(state.titleEditors.feishu, true);

    // Continued typing during PUT (fieldRev advances 1 -> 2) rebases without conflicting
    const save2 = { provider: 'feishu', field: 'title', expectedBaseline: ['K1'], lifecycleRev: 1, fieldRev: 1 };
    state = { ...state, inFlightSave: save2 };
    const pOkSave = rm.setRuleEnabled(h.model, 'feishu', revStart, 'title', true, ['K1', 'K2']);
    h.take('/api/v1/meetings/rules').resolve({ sets: [makeRuleSet(['K1'])] });
    await flushMicrotasks();
    state = { ...state, titleDrafts: rules.withStructuredRuleDraft(state.titleDrafts, 'feishu', 'K1, K2, K3', revStart, ['K1']) };
    h.take('/api/v1/meetings/rules').resolve(makeRuleSet(['K1', 'K2']));
    const savedObj = await pOkSave;
    assert.ok(savedObj);
    state = rules.settleRuleKeywordSaveState(state, save2, 1, 2, savedObj, rm.confirmedRevisionForProvider('feishu'), rm.confirmedRuleSets(), rm.baselineCurrent, rm.savingProvider);
    assert.equal(state.inFlightSave, null);
    assert.equal(state.titleDrafts.feishu.conflicted, false);
    assert.deepEqual(state.titleDrafts.feishu.baselineKeywords, ['K1', 'K2']);
    assert.equal(state.titleDrafts.feishu.text, 'K1, K2, K3');

    // Clean save with unchanged revisions clears draft and closes title editor
    const rev3 = rm.confirmedRevisionForProvider('feishu');
    const save3 = { provider: 'feishu', field: 'title', expectedBaseline: ['K1', 'K2'], lifecycleRev: 1, fieldRev: 2 };
    state = { ...state, inFlightSave: save3 };
    const pCleanSave = rm.setRuleEnabled(h.model, 'feishu', rev3, 'title', true, ['K1', 'K2', 'K3']);
    h.take('/api/v1/meetings/rules').resolve({ sets: [makeRuleSet(['K1', 'K2'])] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/rules').resolve(makeRuleSet(['K1', 'K2', 'K3']));
    const savedClean = await pCleanSave;
    assert.ok(savedClean);
    state = rules.settleRuleKeywordSaveState(state, save3, 1, 2, savedClean, rm.confirmedRevisionForProvider('feishu'), rm.confirmedRuleSets(), rm.baselineCurrent, rm.savingProvider);
    assert.equal(state.titleDrafts.feishu, undefined);
    assert.equal(state.titleEditors.feishu, undefined);
  });
});

test('Part C/D: 4-locale wave60 parity, 100% tr() coverage, typed Error failures, KnowledgeWorkspacePage wiring, and read-only SwarmBoardPanel', () => {
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const parsed = locales.map((loc) => {
    const raw = JSON.parse(readFileSync(resolve(resRoot, loc, 'element/wave60_meetings_swarm.json'), 'utf8'));
    assert.ok(Array.isArray(raw.string) && raw.string.length >= 42, `${loc} should have >=42 strings`);
    const names = raw.string.map((s) => s.name);
    assert.equal(new Set(names).size, names.length, `${loc} contains duplicate string names`);
    const map = new Map();
    for (const entry of raw.string) {
      assert.ok(typeof entry.name === 'string' && entry.name.length > 0);
      assert.ok(typeof entry.value === 'string' && entry.value.trim().length > 0);
      map.set(entry.name, entry.value);
    }
    return { loc, names: names.sort(), map, allKeys: collectLocaleStringKeys(loc) };
  });
  const base = parsed[0];
  for (let i = 1; i < parsed.length; i += 1) {
    assert.deepEqual(parsed[i].names, base.names, `${parsed[i].loc} locale keys mismatch base`);
    for (const key of base.names) {
      assert.deepEqual(
        placeholders(parsed[i].map.get(key)),
        placeholders(base.map.get(key)),
        `${parsed[i].loc}.${key} placeholders mismatch base`
      );
    }
  }

  const knowledgeSrc = readFileSync(resolve(etsRoot, 'components/KnowledgeWorkspacePage.ets'), 'utf8');
  const swarmUiSrc = readFileSync(resolve(etsRoot, 'components/SwarmBoardPanel.ets'), 'utf8');
  const rulesSrc = readFileSync(resolve(etsRoot, 'core/MeetingsAutoJoinRules.ts'), 'utf8');

  // Verify every static tr('...') key in KnowledgeWorkspacePage & SwarmBoardPanel exists across all 4 locales
  for (const [label, src] of [['KnowledgeWorkspacePage.ets', knowledgeSrc], ['SwarmBoardPanel.ets', swarmUiSrc]]) {
    const usedKeys = new Set([...src.matchAll(/\btr\(\s*'([^']+)'\s*[,)]/g)].map((m) => m[1]));
    assert.ok(usedKeys.size > 0, `${label} should use tr() keys`);
    for (const locObj of parsed) {
      const missing = [...usedKeys].filter((k) => !locObj.allKeys.has(k));
      assert.deepEqual(missing, [], `${label} missing tr() keys in ${locObj.loc}: ${missing.join(', ')}`);
    }
  }

  // Verify every dynamically returned error string key exists in all 4 locales
  const dynamicKeys = new Set();
  for (const code of [
    'booking_changed', 'booking_unconfirmed', 'join_unconfirmed', 'limit_reached', 'calendar_failed',
    'calendar_grant_unavailable', 'invalid_request', 'unavailable', 'unknown'
  ]) {
    const k = bookings.meetingsErrorStringKey(code);
    if (k) dynamicKeys.add(k);
  }
  for (const vErr of ['unsupported_rule_kind', 'incomplete_rules', 'title_keywords_required', 'too_many_keywords', 'keyword_too_long', 'invalid_quoting', 'rules_changed']) {
    const k = rules.meetingRuleErrorStringKey(vErr, 'invalid_request');
    if (k) dynamicKeys.add(k);
  }
  for (const [jsState, jId] of [['waiting', ''], ['joined', ''], ['cancelled', ''], ['failed', ''], ['', 'jn-1']]) {
    const jk = bookings.meetingJoinStatusStringKey(jsState, jId);
    if (jk) dynamicKeys.add(jk);
  }
  for (const locObj of parsed) {
    assert.match(locObj.map.get('meetings_provider_settings_hint') || '', /Persona/);
    const missing = [...dynamicKeys].filter((k) => !locObj.allKeys.has(k));
    assert.deepEqual(missing, [], `Dynamic error keys missing in ${locObj.loc}: ${missing.join(', ')}`);
  }

  // Error contract check: HttpFailure & HeadlessHubFailure extend Error, and non-Error catches wrap typed failures
  const hubTransportSrc = readFileSync(resolve(etsRoot, 'platform/HubTransport.ets'), 'utf8');
  const headlessSrc = readFileSync(resolve(etsRoot, 'xiaoyi/HeadlessHubService.ets'), 'utf8');
  const hubRepoSrc = readFileSync(resolve(etsRoot, 'models/HubRepository.ets'), 'utf8');
  assert.match(hubTransportSrc, /export class HttpFailure extends Error/);
  assert.match(headlessSrc, /export class HeadlessHubFailure extends Error/);
  assert.match(hubRepoSrc, /throw HttpFailure\.requestFailed\(/);
  assert.match(headlessSrc, /throw new HeadlessHubFailure\(/);

  // R8-R14 Coordinator & UI wiring assertions
  assert.match(knowledgeSrc, /this\.meetingsCoordinator\.syncLifecycle\([\s\S]*if \(!ctx\.pageAvailable \|\| !ctx\.visible \|\| !ctx\.isRecordingsRoot\) return;\s*this\.meetingPreferences\.open\(this\.model\);\s*this\.meetingSpeech\.open\(this\.model\);/);
  assert.match(knowledgeSrc, /@Monitor\('meetingsAutoJoinRules\.reconciledRevision'\)/);
  assert.match(knowledgeSrc, /@Monitor\('meetingsAutoJoinRules\.reconcileRequired'\)/);
  assert.match(knowledgeSrc, /@Monitor\('meetingsAutoJoinRules\.confirmedDataRevision'\)\s*reconcileRuleDraftsOnConfirmedChange\(\)/);
  assert.match(knowledgeSrc, /suspendMeetingSessionForHide\(\)/);
  assert.match(knowledgeSrc, /launchCalendarGrant\(/);
  assert.match(knowledgeSrc, /clearValidationError\(\)/);
  assert.match(knowledgeSrc, /canShowNoMatchedRuleBookings\(/);
  assert.match(knowledgeSrc, /this\.meetingsAutoJoinRules\.refresh\(this\.model\);[\s\S]{0,120}\.id\('meetings\.rules\.reconcile_retry'\)/);
  assert.match(knowledgeSrc, /this\.meetingsBooking\.refresh\(this\.model\);[\s\S]{0,120}\.id\('meetings\.booking\.reconcile_retry'\)/);
  assert.match(knowledgeSrc, /Button\(tr\('meetings_booking_skip_this_occurrence'\),[\s\S]{0,1200}\.id\('meetings\.upcoming\.skip_once\.' \+ this\.meetingOccurrenceUiKey\(ev\)\)/);
  assert.match(knowledgeSrc, /\.enabled\(this\.meetingsBooking\.canLoadMoreUpcoming\(\)\)[\s\S]{0,550}\.id\('meetings\.upcoming\.load_more'\)/);
  assert.match(knowledgeSrc, /private meetingsUpcomingCancelActions\([^)]*\)[\s\S]{0,2600}cancelRenderedBooking\(this\.model,\s*bookingId,\s*bookingRepeat,\s*ev\.provider,\s*ev\.eventId,\s*true\)/);
  assert.match(knowledgeSrc, /cancelRenderedBooking\(\s*this\.model,\s*booking\.id,\s*booking\.repeat,\s*booking\.provider,\s*booking\.next\?\.eventId \|\| '',\s*false\s*\)/);
  assert.match(knowledgeSrc, /hasUnknownMeetingRuleKind\(/);
  assert.match(knowledgeSrc, /meetings_rule_err_unsupported_kind/);
  assert.match(knowledgeSrc, /canMutateProviderRules\(/);
  assert.match(knowledgeSrc, /this\.meetingsAutoJoinRules\.hiddenByError/);
  assert.match(knowledgeSrc, /joinReconcileRequired/);
  assert.match(knowledgeSrc, /visibleUpcomingWindow\(/);
  assert.match(knowledgeSrc, /meetings\.upcoming\.show_more/);
  assert.match(knowledgeSrc, /join\.state === 'joined' && !join\.recordingId/);
  assert.match(knowledgeSrc, /this\.meetingsBooking\.joinByInput\(this\.model, raw\)/);
  assert.match(knowledgeSrc, /'rule_occurrence'/);
  assert.match(knowledgeSrc, /upcomingSnapshotCurrent/);
  assert.match(knowledgeSrc, /Math\.min\(\s*this\.visibleUpcomingCount \+ MEETINGS_UPCOMING_VISIBLE_STEP/);
  assert.match(knowledgeSrc, /canStartOccurrenceJoin\(/);
  assert.match(knowledgeSrc, /skipRenderedBooking\(/);
  assert.match(knowledgeSrc, /canSkipMeetingBookingCard\(/);
  assert.match(knowledgeSrc, /formatMeetingTimestampWith\(/);
  assert.match(knowledgeSrc, /meetings_rule_discard_draft/);
  assert.doesNotMatch(knowledgeSrc, /private formatMeetingTime\(iso: string\): string\s*\{[\s\S]{0,250}Date\.parse\(/);
  assert.match(knowledgeSrc, /confirmedRevisionForProvider\(/);
  assert.match(knowledgeSrc, /setRuleEnabled\(/);
  assert.match(knowledgeSrc, /setExclusionKeywords\(/);
  assert.match(knowledgeSrc, /setExclusionFlag\(/);
  assert.match(knowledgeSrc, /meetingsUpcomingActionButtons\(/);
  assert.match(knowledgeSrc, /resolveUpcomingOccurrenceAction\(/);
  assert.match(knowledgeSrc, /triggerUpcomingReconcileRefresh\(/);
  assert.match(knowledgeSrc, /syncWaitingJoinPoll\(/);
  assert.match(knowledgeSrc, /settleRuleKeywordSaveState\(/);
  assert.match(knowledgeSrc, /reconcileRuleDraftStateOnConfirmed\(/);
  assert.match(knowledgeSrc, /dispatchRuleKeywordSave\(/);
  assert.match(knowledgeSrc, /meetingJoinStatusStringKey\(/);
  assert.match(knowledgeSrc, /meetings\.booking\.join_state\./);
  assert.match(knowledgeSrc, /meetingActiveJoinRenderKey\(/);
  assert.match(knowledgeSrc, /meetingProviderRowRenderKey\(/);
  assert.match(knowledgeSrc, /meetingBookingRowRenderKey\(/);
  assert.match(knowledgeSrc, /meetingUpcomingRowRenderKey\(/);
  assert.match(knowledgeSrc, /!this\.meetingsAutoJoinRules\.unsupported/);
  assert.doesNotMatch(knowledgeSrc, /\bcanSkipMeetingBooking\b/);
  assert.doesNotMatch(knowledgeSrc, /inFlightRuleSaveBaseline/);
  assert.match(knowledgeSrc, /ruleBookingsCurrent/);
  assert.match(knowledgeSrc, /resetEpoch/);
  assert.match(knowledgeSrc, /this\.meetingsAutoJoinRules\.reconcileRequired/);
  assert.match(rulesSrc, /resolveStructuredKeywordsForSaveChecked\(/);
  assert.match(knowledgeSrc, /dispatchRuleKeywordSave\(/);
  assert.match(knowledgeSrc, /isUntouchedStructuredRuleDraft\(/);
  assert.match(knowledgeSrc, /isStructuredRuleDraftConflicted\(/);
  assert.match(knowledgeSrc, /meetingOccurrenceKey\(/);
  assert.match(knowledgeSrc, /canShowNoMatchedRuleBookings\([\s\S]{0,800}this\.meetingsAutoJoinRules\.baselineCurrent,\s*this\.meetingsAutoJoinRules\.loading/);
  assert.match(knowledgeSrc, /meetings\.grant\.open\.[\s\S]{0,1200}meetings\.grant\.refresh\./);
  assert.match(knowledgeSrc, /this\.meetingsCoordinator\.onRulesSaved\(/);
  assert.match(knowledgeSrc, /join\.state === 'waiting' && join\.joinId/);
  assert.match(knowledgeSrc, /normalizeBookingStartInput\(startIso\)/);
  assert.match(knowledgeSrc, /isValidBookingStartIso\(normalizedStart\)/);

  assert.match(knowledgeSrc, /this\.meetingsBooking\.isAvailable\(this\.model\)/);
  assert.match(knowledgeSrc, /this\.meetingsBookingInteractivePanel\(\)/);
  assert.match(knowledgeSrc, /this\.meetingsAutoJoinRules\.ruleSets\.length > 0 \|\| this\.rulesPanelErrorText\(\) !== ''/);
  assert.match(knowledgeSrc, /this\.teardownMeetingSessionState\(\)/);
  assert.match(knowledgeSrc, /revisionForProvider\(ruleSet\.provider\)/);
  assert.match(knowledgeSrc, /meetingsErrorStringKey\(/);
  assert.match(knowledgeSrc, /canStartJoin\(\)/);
  assert.match(knowledgeSrc, /canCancelMeetingBooking\(/);
  assert.match(knowledgeSrc, /upcomingOccurrenceAction\(/);
  assert.match(knowledgeSrc, /meetings\.upcoming\.reconcile\./);
  assert.match(knowledgeSrc, /canMutateMeetingRules\(\)/);
  assert.match(knowledgeSrc, /meetings_private_fallback_title/);
  assert.match(knowledgeSrc, /bookingsSnapshotCurrent/);
  assert.match(knowledgeSrc, /meetingPasscodeBoundTarget/);
  assert.match(knowledgeSrc, /bookingsLoaded/);
  assert.match(knowledgeSrc, /switchMeetingComposeMode\(/);
  assert.match(knowledgeSrc, /formatMeetingTimestampWith\([\s\S]*phoneDueDate/);
  assert.match(knowledgeSrc, /meetings_rule_title_pending/);
  assert.match(knowledgeSrc, /meetings_rule_cancel_edit/);
  assert.match(knowledgeSrc, /Toggle\(\{\s*type:\s*ToggleType\.Switch,\s*isOn:\s*this\.findRuleOn\(ruleSet,\s*'title'\)\s*\}\)/);
  assert.doesNotMatch(knowledgeSrc, /ruleSet\.excludeKeywords\.join/);

  assert.doesNotMatch(swarmUiSrc, /\bButton\s*\(/);
  assert.doesNotMatch(swarmUiSrc, /\.onClick\s*\(/);
  assert.match(swarmUiSrc, /workersTallyText\(/);
  assert.match(swarmUiSrc, /formatSwarmMessageTime\(/);
  assert.match(swarmUiSrc, /tr\('swarm_load_failed'\)/);
  assert.match(swarmUiSrc, /swarm\.board\.error/);
  assert.match(swarmUiSrc, /\(thread\.id \|\| 'thread'\) \+ ':' \+ String\(index\) \+ ':' \+ String\(this\.swarmModel\.revision\)/);
  assert.match(swarmUiSrc, /msg\.seq > 0 \? String\(msg\.seq\) : 'msg-' \+ String\(index\)/);
  assert.match(swarmUiSrc, /visibleSwarmMessages\(/);
  assert.match(swarmUiSrc, /selectVisibleSwarmMessages\(/);
  assert.match(swarmUiSrc, /!this\.swarmModel\.forbidden/);
});

test('Part A10 (R17): Go EqualFold/IsSpace parity, strict ACK/reconciliation guards, preflight race & abort safety, and grant isolation', async (t) => {
  await t.test('Astra P1-1: submitBooking ACK guards reject cross-repeat swap and allow same-repeat series with rotated next.eventId', async () => {
    const h1 = createMeetingsHarness();
    const bm1 = new MeetingsBookingModel();
    const pInit = bm1.refresh(h1.model);
    await h1.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [
        { provider: 'feishu', event_id: 'E-once', title: 'Once Evt', start: futureIso(2), end: futureIso(3), repeating: false },
        { provider: 'feishu', event_id: 'E-ser-1', title: 'Series Evt', start: futureIso(4), end: futureIso(5), repeating: true }
      ],
      []
    );
    await pInit;

    // once -> series ACK mismatch triggers reconcileRequired & unknown error
    const pSwapToSer = bm1.bookOccurrence(h1.model, 'feishu', 'E-once', 'once');
    h1.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-bad-rep-1',
      provider: 'feishu',
      repeat: 'series',
      source: 'owner',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E-once', start: futureIso(2) }
    });
    assert.equal(await pSwapToSer, null);
    assert.equal(bm1.reconcileRequired, true);
    assert.equal(bm1.lastErrorCode, 'unknown');
    await h1.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], []);
    assert.equal(bm1.reconcileRequired, false);

    const pReseedSer = bm1.refresh(h1.model);
    await h1.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [
        { provider: 'feishu', event_id: 'E-once', title: 'Once Evt', start: futureIso(2), end: futureIso(3), repeating: false },
        { provider: 'feishu', event_id: 'E-ser-1', title: 'Series Evt', start: futureIso(4), end: futureIso(5), repeating: true }
      ],
      []
    );
    await pReseedSer;
    // series -> once ACK mismatch triggers reconcileRequired & unknown error
    const pSwapToOnce = bm1.bookOccurrence(h1.model, 'feishu', 'E-ser-1', 'series');
    h1.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-bad-rep-2',
      provider: 'feishu',
      repeat: 'once',
      source: 'owner',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E-ser-1', start: futureIso(4) }
    });
    assert.equal(await pSwapToOnce, null);
    assert.equal(bm1.reconcileRequired, true);
    assert.equal(bm1.lastErrorCode, 'unknown');
    await h1.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], []);
    assert.equal(bm1.reconcileRequired, false);

    const pReseedSer2 = bm1.refresh(h1.model);
    await h1.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [
        { provider: 'feishu', event_id: 'E-once', title: 'Once Evt', start: futureIso(2), end: futureIso(3), repeating: false },
        { provider: 'feishu', event_id: 'E-ser-1', title: 'Series Evt', start: futureIso(4), end: futureIso(5), repeating: true }
      ],
      []
    );
    await pReseedSer2;
    // series -> series ACK with rotated next.event_id is accepted cleanly (no spurious mismatch)
    const pSerOk = bm1.bookOccurrence(h1.model, 'feishu', 'E-ser-1', 'series');
    h1.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-ser-ok',
      provider: 'feishu',
      repeat: 'series',
      source: 'owner',
      created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E-ser-next-2', start: futureIso(11) }
    });
    await flushMicrotasks();
    await h1.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [
      { id: 'bk-ser-ok', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-ser-next-2', start: futureIso(11) } }
    ]);
    const okAck = await pSerOk;
    assert.equal(okAck?.id, 'bk-ser-ok');
    assert.equal(bm1.reconcileRequired, false);
    assert.equal(bm1.lastErrorCode, '');
    assert.equal(h1.queue.length, 0);
  });

  await t.test('Astra P1-2 + Opus P2-7: typed-create stays conservative across unrelated/rule/unloaded states and occurrence-create handles prior owner/chat vs rule->owner takeover', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const evTakeover = { provider: 'feishu', event_id: 'E-rule', title: 'Rule Owned', start: futureIso(3), end: futureIso(4), booking_id: 'bk-rule-old', booking_repeat: 'once', repeating: false };
    const evOwnerPre = { provider: 'feishu', event_id: 'E-owner-pre', title: 'Already Owner', start: futureIso(6), end: futureIso(7), repeating: false };
    const bkRuleOld = { id: 'bk-rule-old', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-rule', start: futureIso(3) } };
    const bkOwnerPre = { id: 'bk-owner-pre', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-owner-pre', start: futureIso(6) } };

    const pSeed = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evTakeover, evOwnerPre], [bkRuleOld, bkOwnerPre]);
    await pSeed;

    // 1. Typed create timeout: server adds unrelated owner + zoom booking + rule booking -> retains lastErrorCode='unknown' & unlocks reconcileRequired
    const tStart = futureIso(8);
    const pTyped = bm.bookTyped(h.model, 'https://meet.example.com/typed-check', tStart, '', 'feishu');
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pTyped;
    assert.equal(bm.reconcileRequired, true);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [evTakeover, evOwnerPre],
      [
        bkRuleOld,
        bkOwnerPre,
        { id: 'bk-other-zoom', provider: 'zoom', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { start: tStart } },
        { id: 'bk-other-rule', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z', next: { start: tStart } }
      ]
    );
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // Clear unconfirmed error via clean refresh before next check
    const pClr = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evTakeover, evOwnerPre], [bkRuleOld, bkOwnerPre]);
    await pClr;
    assert.equal(bm.lastErrorCode, '');

    // 2. Opus P2-7: Pre-existing owner booking on E-owner-pre does NOT falsely confirm ambiguous occurrence create
    const pSeedPre = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [
        { ...evTakeover, booking_id: '', booking_repeat: '' },
        evOwnerPre
      ],
      [{ ...bkRuleOld, next: undefined }, { ...bkOwnerPre, next: undefined }]
    );
    await pSeedPre;
    const pOccPreOwner = bm.bookOccurrence(h.model, 'feishu', 'E-owner-pre', 'once');
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pOccPreOwner;
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [evTakeover, { ...evOwnerPre, booking_id: 'bk-owner-pre', booking_repeat: 'once' }],
      [bkRuleOld, bkOwnerPre]
    );
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // 3. Opus P2-7: rule -> owner takeover on E-rule DOES confirm ambiguous occurrence create and clears error
    const pSeedTake = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ ...evTakeover, booking_id: '', booking_repeat: '' }, { ...evOwnerPre, booking_id: 'bk-owner-pre', booking_repeat: 'once' }],
      [{ ...bkRuleOld, next: undefined }, bkOwnerPre]
    );
    await pSeedTake;
    const pTakeover = bm.bookOccurrence(h.model, 'feishu', 'E-rule', 'once');
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pTakeover;
    const bkOwnerTook = { id: 'bk-rule-old', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-rule', start: futureIso(3) } };
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [evTakeover, { ...evOwnerPre, booking_id: 'bk-owner-pre', booking_repeat: 'once' }],
      [bkOwnerTook, bkOwnerPre]
    );
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, '');

    // 4. Astra R21 P2-4: Unloaded snapshot refuses bookOccurrence with 0 POSTs
    const bmUnloaded = new MeetingsBookingModel();
    const pPartial = bmUnloaded.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }],
      events: [{ provider: 'feishu', event_id: 'E-unloaded', title: 'Unloaded', start: futureIso(9), end: futureIso(10), repeating: false }],
      until: futureIso(14)
    });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await pPartial;
    assert.equal(bmUnloaded.bookingsLoaded, false);
    assert.equal(bmUnloaded.canBookOccurrence('feishu', 'E-unloaded', 'once'), false);
    assert.equal(await bmUnloaded.bookOccurrence(h.model, 'feishu', 'E-unloaded', 'once'), null);
    assert.equal(h.queue.length, 0);
  });

  await t.test('Opus P1-1: skip_rule and skip_series ambiguous recovery with explicit and empty baseline eventId', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const s2 = futureIso(9);
    const s3 = futureIso(16);
    const bkOnceRule = { id: 'bk-once-rule', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-or', start: s1 } };
    const bkSerRule = { id: 'bk-ser-rule', provider: 'feishu', repeat: 'series', source: 'rule', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-sr-1', start: s1 } };
    const bkSerRuleEmptyId = { id: 'bk-ser-rule-empty', provider: 'feishu', repeat: 'series', source: 'rule', created_at: '2026-12-18T00:00:00Z', next: { start: s1 } };
    const bkSerOwner = { id: 'bk-ser-owner', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-so-1', start: s1 } };

    assert.equal(bookings.canSkipMeetingBookingCard(bookings.parseAuthoritativeMeetingBooking(bkSerRule)), true);
    assert.equal(bookings.canSkipMeetingBookingCard(bookings.parseAuthoritativeMeetingBooking(bkSerRuleEmptyId)), false);

    const pInit = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E-or', title: 'Once Rule', start: s1, end: futureIso(3), booking_id: 'bk-once-rule', booking_repeat: 'once', repeating: false }],
      [bkOnceRule, bkSerRule, bkSerRuleEmptyId, bkSerOwner]
    );
    await pInit;

    // 1. once rule skip -> disappears from bookings => cleared
    const pSkipOnceRule = bm.skipRenderedBooking(h.model, 'bk-once-rule', 'once', 'rule', '', 'feishu', 'E-or', 'rule');
    h.take('/api/v1/meetings/bookings/bk-once-rule/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkipOnceRule;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSerRule, bkSerRuleEmptyId, bkSerOwner]);
    assert.equal(bm.lastErrorCode, '');

    // 2. series rule skip via skipRenderedBooking('next') with explicit eventId: unchanged next => retains 'booking_unconfirmed'
    const pSkipSerRuleSame = bm.skipRenderedBooking(h.model, 'bk-ser-rule', 'series', 'rule', 'E-sr-1', 'feishu', 'E-sr-1', 'next');
    h.take('/api/v1/meetings/bookings/bk-ser-rule/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkipSerRuleSame;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSerRule, bkSerRuleEmptyId, bkSerOwner]);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // 3. series rule skip with explicit eventId: uncovered skipped occurrence + advanced next => clears error
    const pSkipSerRuleAdv = bm.skipRenderedBooking(h.model, 'bk-ser-rule', 'series', 'rule', 'E-sr-1', 'feishu', 'E-sr-1', 'next');
    h.take('/api/v1/meetings/bookings/bk-ser-rule/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkipSerRuleAdv;
    const bkSerRuleAdv = { ...bkSerRule, next: { event_id: 'E-sr-2', start: s2 } };
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E-sr-1', title: 'SR1', start: s1, end: futureIso(3) }],
      [bkSerRuleAdv, bkSerRuleEmptyId, bkSerOwner]
    );
    assert.equal(bm.lastErrorCode, '');

    // 4. empty eventId fallback on skipBookingOccurrence('bk-ser-rule', '') falls back to cached next.eventId ('E-sr-2'):
    //    unchanged next => retains 'booking_unconfirmed'; uncovered E-sr-2 + advanced to 'E-sr-3' => clears error
    const pFallbackSame = bm.skipBookingOccurrence(h.model, 'bk-ser-rule', '');
    h.take('/api/v1/meetings/bookings/bk-ser-rule/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pFallbackSame;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSerRuleAdv, bkSerRuleEmptyId, bkSerOwner]);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    const pFallbackAdv = bm.skipBookingOccurrence(h.model, 'bk-ser-rule', '');
    h.take('/api/v1/meetings/bookings/bk-ser-rule/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pFallbackAdv;
    const bkSerRuleAdv3 = { ...bkSerRule, next: { event_id: 'E-sr-3', start: s3 } };
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E-sr-2', title: 'SR2', start: s2, end: futureIso(10) }],
      [bkSerRuleAdv3, bkSerRuleEmptyId, bkSerOwner]
    );
    assert.equal(bm.lastErrorCode, '');

    // 5. series rule skip when booking itself has NO next.event_id (empty effective eventId):
    //    conservatively retains 'booking_unconfirmed' even if next.start changes (because pending.eventId === '')
    const pNoIdConserv = bm.skipBookingOccurrence(h.model, 'bk-ser-rule-empty', '');
    h.take('/api/v1/meetings/bookings/bk-ser-rule-empty/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pNoIdConserv;
    const bkSerRuleEmptyAdv = { ...bkSerRuleEmptyId, next: { start: s2 } };
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSerRuleAdv3, bkSerRuleEmptyAdv, bkSerOwner]);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // 6. owner series skip: uncovered skipped occurrence + advances next => clears
    const pOwnerAdv = bm.skipRenderedBooking(h.model, 'bk-ser-owner', 'series', 'owner', 'E-so-1', 'feishu', 'E-so-1', 'next');
    h.take('/api/v1/meetings/bookings/bk-ser-owner/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pOwnerAdv;
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E-so-1', title: 'SO1', start: s1, end: futureIso(3) }],
      [bkSerRuleAdv3, bkSerRuleEmptyAdv, { ...bkSerOwner, next: { event_id: 'E-so-2', start: s2 } }]
    );
    assert.equal(bm.lastErrorCode, '');
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P1-3 + Opus P2-8: Go unicode.SimpleFold & 25-char unicode.IsSpace golden parity + verbatim server reads', async () => {
    // 1. Go SimpleFold equivalence check for distinct & equivalent code points
    assert.notEqual(rules.goEqualFoldKey('\u0130'), rules.goEqualFoldKey('i\u0307'));
    assert.equal(rules.goEqualFoldKey('\u03A3'), rules.goEqualFoldKey('\u03C3')); // Σ == σ
    assert.equal(rules.goEqualFoldKey('\u03A3'), rules.goEqualFoldKey('\u03C2')); // Σ == ς
    assert.equal(rules.goEqualFoldKey('k'), rules.goEqualFoldKey('\u212A')); // k == K Kelvin sign
    assert.equal(rules.goEqualFoldKey('s'), rules.goEqualFoldKey('\u017F')); // s == ſ long s
    assert.notEqual(rules.goEqualFoldKey('i'), rules.goEqualFoldKey('\u0131')); // i != ı (dotless i does NOT fold to i in SimpleFold)

    // 2. 25-char Go unicode.IsSpace: U+0085 NEL collapsed; U+FEFF BOM preserved
    assert.equal(rules.normalizeMeetingKeywordSpaces('\u0085foo\u0085\u0085bar\u0085'), 'foo bar');
    assert.equal(rules.normalizeMeetingKeywordSpaces('\uFEFFsecret\uFEFF'), '\uFEFFsecret\uFEFF');
    assert.deepEqual(rules.parseRuleKeywordsInputChecked('\u0085Alpha\u0085,\uFEFFBeta'), { words: ['Alpha', '\uFEFFBeta'], error: '' });

    // 3. canonicalizeMeetingKeywordsForServer preserves Go-distinct items (unlike JS .toLowerCase())
    assert.deepEqual(
      rules.canonicalizeMeetingKeywordsForServer(['\u0130', 'i\u0307', 'k', '\u212A', '\uFEFFsecret']),
      ['\u0130', 'i\u0307', 'k', '\uFEFFsecret']
    );

    // 4. Server read preserves array verbatim and PUT re-sends distinct exclusions untouched
    const parsedSet = rules.parseMeetingRuleSet({
      provider: 'feishu',
      rules: [{ kind: 'organizer', on: false }, { kind: 'title', on: true, keywords: ['\u0130', 'i\u0307'] }, { kind: 'accepted', on: false }],
      exclude_keywords: ['\u0130', 'i\u0307', '\uFEFFsecret']
    });
    assert.deepEqual(parsedSet.rules[1].keywords, ['\u0130', 'i\u0307']);
    assert.deepEqual(parsedSet.excludeKeywords, ['\u0130', 'i\u0307', '\uFEFFsecret']);

    const h = createMeetingsHarness();
    const rm = new MeetingsAutoJoinRulesModel();
    const rawSet = {
      provider: 'feishu',
      rules: [{ kind: 'organizer', on: false }, { kind: 'title', on: true, keywords: ['\u0130', 'i\u0307'] }, { kind: 'accepted', on: false }],
      exclude_keywords: ['\u0130', 'i\u0307', '\uFEFFsecret'],
      include_private: false,
      include_unanswered: false
    };
    const pGet = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [rawSet] });
    await pGet;
    const pSave = rm.setRuleEnabled(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), 'organizer', true);
    h.take('/api/v1/meetings/rules').resolve({ sets: [rawSet] });
    await flushMicrotasks();
    const putCall = h.take('/api/v1/meetings/rules');
    assert.equal(putCall.method, 'PUT');
    assert.deepEqual(putCall.body.exclude_keywords, ['\u0130', 'i\u0307', '\uFEFFsecret']);
    putCall.resolve({ ...rawSet, rules: [{ kind: 'organizer', on: true }, { kind: 'title', on: true, keywords: ['\u0130', 'i\u0307'] }, { kind: 'accepted', on: false }] });
    await pSave;
    assert.deepEqual(rm.ruleSets[0].excludeKeywords, ['\u0130', 'i\u0307', '\uFEFFsecret']);
  });

  await t.test('Astra P1-4 + P1-5 + Opus P2-1/2/3/4/5: manual reconcile mismatch retention, preGET suspend-restore abort, rules_changed divergence, and saveRuleSet preflight', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };
    const mkSet = (org, kw = ['K']) => ({
      provider: 'feishu',
      rules: [{ kind: 'organizer', on: org }, { kind: 'title', on: true, keywords: kw }, { kind: 'accepted', on: false }],
      exclude_keywords: [],
      include_private: false,
      include_unanswered: false
    });

    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], []);
    h.take('/api/v1/meetings/rules').resolve({ sets: [mkSet(false)] });
    await flushMicrotasks();

    // 1. Astra P1-4: Ambiguous PUT -> auto GET fails -> manual rm.refresh() returns unchanged org=false => unlocks reconcileRequired & RESTORES lastErrorCode='unknown'
    const pAmb = rm.setRuleEnabled(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), 'organizer', true);
    h.take('/api/v1/meetings/rules').resolve({ sets: [mkSet(false)] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmb;
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(503, 'unavailable', false, false, 'Offline'));
    await flushMicrotasks();
    assert.equal(rm.reconcileRequired, true);
    const pManual = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [mkSet(false)] });
    await pManual;
    assert.equal(rm.reconcileRequired, false);
    assert.equal(rm.lastErrorCode, 'unknown');
    assert.equal(rm.errorText, '');

    // Ambiguous PUT -> auto GET fails -> manual rm.refresh() with MISSING provider => unlocks & restores lastErrorCode='unknown'
    const pAmb2 = rm.setRuleEnabled(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), 'organizer', true);
    h.take('/api/v1/meetings/rules').resolve({ sets: [mkSet(false)] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmb2;
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(503, 'unavailable', false, false, 'Offline'));
    await flushMicrotasks();
    const pManualMissing = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await pManualMissing;
    assert.equal(rm.reconcileRequired, false);
    assert.equal(rm.lastErrorCode, 'unknown');

    // Re-seed feishu
    const pReseed = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [mkSet(false)] });
    await pReseed;

    // 2. Astra P1-5 + Opus P2-1: hide -> restore BEFORE pre-PUT GET settles aborts with 0 PUTs, bumps providerRevision, and runs restore GET
    const provRevBeforeAbort = rm.revisionForProvider('feishu');
    const pRacePreGet = rm.setRuleEnabled(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), 'organizer', true);
    const stalePreGet = h.take('/api/v1/meetings/rules');
    assert.equal(stalePreGet.method, 'GET');
    ctx = { ...ctx, visible: false };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    ctx = { ...ctx, visible: true };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], []);
    assert.equal(h.queue.length, 0, 'Restore rules GET stays deferred while savingProvider is active');
    stalePreGet.resolve({ sets: [mkSet(false)] });
    assert.equal(await pRacePreGet, null);
    assert.equal(rm.revisionForProvider('feishu') > provRevBeforeAbort, true);
    assert.equal(h.queue.length, 1);
    const restoreGet = h.take('/api/v1/meetings/rules');
    assert.equal(restoreGet.method, 'GET');
    restoreGet.resolve({ sets: [mkSet(false)] });
    await flushMicrotasks();

    // Settling pre-PUT GET while STILL hidden: 0 PUTs, 0 GETs, providerRevision bumped, next restore emits 1 GET
    const provRevWhileHidden = rm.revisionForProvider('feishu');
    const pHidePreGet = rm.setRuleEnabled(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), 'organizer', true);
    const hiddenPreGet = h.take('/api/v1/meetings/rules');
    ctx = { ...ctx, visible: false };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    hiddenPreGet.resolve({ sets: [mkSet(false)] });
    assert.equal(await pHidePreGet, null);
    assert.equal(rm.revisionForProvider('feishu') > provRevWhileHidden, true);
    assert.equal(h.queue.length, 0);
    ctx = { ...ctx, visible: true };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], []);
    const afterHideRestoreGet = h.take('/api/v1/meetings/rules');
    assert.equal(afterHideRestoreGet.method, 'GET');
    afterHideRestoreGet.resolve({ sets: [mkSet(false)] });
    await flushMicrotasks();

    // 3. R31 Astra P2-5: transient 503 on pre-PUT GET clears baselineCurrent until a fresh GET succeeds
    const pPreGet503 = rm.setRuleEnabled(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), 'organizer', true);
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(503, 'unavailable', false, false, 'Try again'));
    assert.equal(await pPreGet503, null);
    assert.equal(rm.baselineCurrent, false);
    assert.equal(rm.lastErrorCode, 'unavailable');
    const pRecoverBase = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [mkSet(false)] });
    await pRecoverBase;
    assert.equal(rm.baselineCurrent, true);

    // 4. Astra P2-1/2 + Opus P2-2/4/5: remote rules_changed during saveRuleSet()/setRuleEnabled() clears deferred refresh, preserves rules_changed, bumps reconciledRevision & coordinator marks ruleBookingsCurrent=false + refreshes bookings
    const recRevBefore = rm.reconciledRevision;
    const pDivSave = rm.saveRuleSet(h.model, rules.withUpdatedRule(rm.ruleSets[0], 'organizer', true), rm.confirmedRevisionForProvider('feishu'));
    // Invoke deferred refresh while pre-PUT GET is in flight -> later cleared when rules_changed happens!
    await rm.refresh(h.model);
    assert.equal(h.queue.length, 1);
    h.take('/api/v1/meetings/rules').resolve({ sets: [mkSet(false, ['UpdatedElsewhere'])] });
    assert.equal(await pDivSave, null);
    assert.equal(h.queue.length, 0, 'Diverged pre-PUT GET clears queued pendingRefreshAfterSave without extra GET');
    assert.equal(rm.validationError, 'rules_changed');
    assert.equal(rm.reconciledRevision, recRevBefore + 1);
    coord.onRulesReconciled(h.model, ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], []);
    assert.equal(bm.ruleBookingsCurrent, true);
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P2-3..P2-7 + Opus P2-6 + Nit-3: bookingIndex clear, join_id parsing, concurrent grant isolation, loadMore stale eviction, join mirror, and dispatchRuleKeywordSave', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    let nextTimerId = 1;
    const timers = new Map();
    const fakeScheduler = {
      setTimeout: (fn, ms) => { const id = nextTimerId++; timers.set(id, { id, fn, ms }); return id; },
      clearTimeout: (id) => { timers.delete(id); }
    };
    const coord = new MeetingsSessionCoordinator(bm, rm, fakeScheduler);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };

    const b1 = { id: 'bk-1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E1', start: futureIso(2) } };
    const b2 = { id: 'bk-2', provider: 'zoom', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E2', start: futureIso(3) } };
    const ev1 = { provider: 'feishu', event_id: 'E1', title: 'F1', start: futureIso(2), end: futureIso(3), booking_id: 'bk-1', booking_repeat: 'once', repeating: false };
    const ev2 = { provider: 'zoom', event_id: 'E2', title: 'Z1', start: futureIso(3), end: futureIso(4), booking_id: 'bk-2', booking_repeat: 'once', repeating: false };

    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'ready' }],
      [ev1, ev2],
      [b1, b2],
      futureIso(14)
    );
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    // 1. Astra P2-3: bookingIndex stays in sync and is cleared on suspendForHide, reset, and 403
    assert.equal(bm.bookingsByIdMap().has('bk-1'), true);
    bm.suspendForHide();
    assert.equal(bm.bookingsByIdMap().size, 0);
    const pR1 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], [ev1, ev2], [b1, b2], futureIso(14));
    await pR1;
    assert.equal(bm.bookingsByIdMap().has('bk-1'), true);
    const p403 = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(403, 'forbidden', false, false, ''));
    await p403;
    assert.equal(bm.bookingsByIdMap().size, 0);

    // Re-seed with zoom=ready, feishu=needs_grant and valid RFC3339 until
    bm.reset();
    coord.syncLifecycle(h.model, { ...ctx, visible: false }, () => {}, () => {});
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'ready' }],
      [ev1, ev2],
      [b1, b2],
      futureIso(14)
    );
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    // 2. Opus P2-6: join state mirrored onto bookings[*].next.joinState without changing collectionRevision on waiting->waiting poll
    const bkForJoin = { id: 'bk-jn', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E1', start: futureIso(2) } };
    const pSeedJoin = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [ev1, ev2],
      [b1, b2, bkForJoin],
      futureIso(14)
    );
    await pSeedJoin;
    const pJ = bm.joinOccurrence(h.model, 'feishu', 'E1');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'jn-m-1', state: 'waiting' });
    await pJ;
    assert.equal(bm.bookings.find((b) => b.id === 'bk-jn')?.next.joinState, 'waiting');
    assert.equal(bm.bookings.find((b) => b.id === 'bk-jn')?.next.joinId, 'jn-m-1');
    const bkForJoinWaiting = { ...bkForJoin, next: { event_id: 'E1', start: futureIso(2), join_id: 'jn-m-1', join_state: 'waiting' } };
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [{ ...ev1, join_id: 'jn-m-1', join_state: 'waiting' }, ev2],
      [b1, b2, bkForJoinWaiting],
      futureIso(14)
    );
    const colRevJoin = bm.collectionRevision;
    const pPollW = bm.pollActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/jn-m-1').resolve({ provider: 'feishu', join_id: 'jn-m-1', state: 'waiting' });
    await pPollW;
    assert.equal(bm.collectionRevision, colRevJoin);
    const pPollJ = bm.pollActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/jn-m-1').resolve({ provider: 'feishu', join_id: 'jn-m-1', state: 'joined' });
    await pPollJ;
    assert.equal(bm.bookings.find((b) => b.id === 'bk-jn')?.next.joinState, 'joined');
    assert.equal(bm.collectionRevision, colRevJoin + 1);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [{ ...ev1, join_id: 'jn-m-1', join_state: 'joined' }, ev2],
      [b1, b2, { ...bkForJoin, next: { event_id: 'E1', start: futureIso(2), join_id: 'jn-m-1', join_state: 'joined' } }],
      futureIso(14)
    );

    // Cancel another waiting join mirrors cancelled onto booking (after prior joined join clears)
    bm.activeJoin = null;
    const pResetJ2 = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [ev1, ev2],
      [b1, b2, { ...bkForJoin, next: { event_id: 'E1', start: futureIso(2), join_id: 'jn-m-1', join_state: 'failed' } }],
      futureIso(14)
    );
    await pResetJ2;
    const pJ2 = bm.joinOccurrence(h.model, 'feishu', 'E1');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'jn-m-2', state: 'waiting' });
    await pJ2;
    const bkForJoinWaiting2 = { ...bkForJoin, next: { event_id: 'E1', start: futureIso(2), join_id: 'jn-m-2', join_state: 'waiting' } };
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [{ ...ev1, join_id: 'jn-m-2', join_state: 'waiting' }, ev2],
      [b1, b2, bkForJoinWaiting2],
      futureIso(14)
    );
    const pC2 = bm.cancelActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/jn-m-2').resolve({ provider: 'feishu', join_id: 'jn-m-2', state: 'cancelled' });
    await pC2;
    assert.equal(bm.bookings.find((b) => b.id === 'bk-jn')?.next.joinState, 'cancelled');
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [{ ...ev1, join_id: 'jn-m-2', join_state: 'cancelled' }, ev2],
      [b1, b2, { ...bkForJoin, next: { event_id: 'E1', start: futureIso(2), join_id: 'jn-m-2', join_state: 'cancelled' } }],
      futureIso(14)
    );

    // 3. Astra P2-6: loadMoreUpcoming detects provider leaving 'ready' (e.g. zoom->needs_grant), filters stale zoom events, marks stale, triggers refresh
    const pMore = bm.loadMoreUpcoming(h.model, 14);
    h.take('/api/v1/meetings/upcoming').resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant' }],
      events: [{ provider: 'feishu', event_id: 'E3', title: 'F3', start: futureIso(4), end: futureIso(5) }],
      until: futureIso(28)
    });
    await pMore;
    assert.equal(bm.events.some((e) => e.provider === 'zoom'), false);
    assert.equal(bm.bookingsSnapshotCurrent, false);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'needs_grant' }],
      [ev1],
      [b1],
      futureIso(14)
    );
    assert.equal(bm.bookingsSnapshotCurrent, true);

    // 4. Astra P2-4: join_id non-string and unexpected join_state rejected cleanly, while join_id-only accepted
    assert.equal(bookings.parseAuthoritativeMeetingBooking({ id: 'b-bad-jid', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { start: futureIso(2), join_id: 123 } }), null);
    assert.equal(bookings.parseAuthoritativeMeetingBooking({ id: 'b-bad-js', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { start: futureIso(2), join_state: 'unexpected' } }), null);
    const bJidOnly = bookings.parseAuthoritativeMeetingBooking({ id: 'b-ok-jid', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { start: futureIso(2), join_id: 'jn-99' } });
    assert.equal(bJidOnly?.next.joinId, 'jn-99');
    assert.equal(bJidOnly?.next.joinState, '');

    // 5. Astra P2-5: Concurrent provider A (feishu) and provider B (zoom) openLink() handoffs isolate failures cleanly
    const grantDeferA = deferred();
    const grantDeferB = deferred();
    const pGrantA = coord.launchCalendarGrant(h.model, { provider: 'feishu', calendar: 'needs_grant' }, () => ctx, () => grantDeferA.promise);
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/a' });
    await flushMicrotasks();
    const pGrantB = coord.launchCalendarGrant(h.model, { provider: 'zoom', calendar: 'needs_grant' }, () => ctx, () => grantDeferB.promise);
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/b' });
    await flushMicrotasks();
    grantDeferA.reject(new Error('a_failed'));
    assert.equal(await pGrantA, false);
    grantDeferB.resolve();
    assert.equal(await pGrantB, true);
    assert.equal(timers.size, 1);
    coord.teardown(() => {});
    assert.equal(timers.size, 0);

    // 6. Astra Nit-3: decideRuleKeywordSave & dispatchRuleKeywordSave
    const draftsOk = rules.withStructuredRuleDraft({}, 'feishu', 'Alpha, Beta', 1, ['Old']);
    const draftsBad = rules.withStructuredRuleDraft({}, 'feishu', 'Bad"Quote', 1, ['Old']);
    let errCount = 0;
    const savedCalls = [];
    assert.equal(rules.dispatchRuleKeywordSave(false, draftsOk, 'feishu', ['Old'], () => { errCount += 1; }, (w) => { savedCalls.push(w); }), 'skip');
    assert.equal(errCount, 0);
    assert.equal(savedCalls.length, 0);
    assert.equal(rules.dispatchRuleKeywordSave(true, draftsBad, 'feishu', ['Old'], () => { errCount += 1; }, (w) => { savedCalls.push(w); }), 'invalid_quoting');
    assert.equal(errCount, 1);
    assert.equal(savedCalls.length, 0);
    assert.equal(rules.dispatchRuleKeywordSave(true, draftsOk, 'feishu', ['Old'], () => { errCount += 1; }, (w) => { savedCalls.push(w); }), 'save');
    assert.equal(errCount, 1);
    assert.deepEqual(savedCalls, [['Alpha', 'Beta']]);
    assert.equal(h.queue.length, 0);
  });
});

test('Part A11 (R18): Regressions for Astra R17 P1-1..P1-5, P2-1..P2-8, and Nits 1-4', async (t) => {
  await t.test('Astra P1-1: rule+series skip ACKs succeed cleanly, empty eventId fallback catches retained skipped occurrence, and rule+once validates termination', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const s2 = futureIso(9);
    const s3 = futureIso(16);
    const bkRuleSer = { id: 'bk-rser', provider: 'feishu', repeat: 'series', source: 'rule', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-rs-1', start: s1 } };
    const bkRuleOnce = { id: 'bk-ronce', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-ro-1', start: s1 } };
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkRuleSer, bkRuleOnce], futureIso(14));
    await pInit;

    // 1. Valid rule+series ACK advancing next returns updated directly without malformed-ACK lock
    const pAdv = bm.skipBookingOccurrence(h.model, 'bk-rser', 'E-rs-1');
    h.take('/api/v1/meetings/bookings/bk-rser/skip').resolve({
      id: 'bk-rser', provider: 'feishu', repeat: 'series', source: 'rule', created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E-rs-2', start: s2 }
    });
    await flushMicrotasks();
    const advSnap = { ...bkRuleSer, next: { event_id: 'E-rs-2', start: s2 } };
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [advSnap, bkRuleOnce], futureIso(14));
    const rAdv = await pAdv;
    assert.equal(rAdv?.next?.eventId, 'E-rs-2');
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, '');

    // 2. Empty eventId fallback uses cached effectiveEventId ('E-rs-2') so retaining E-rs-2 triggers malformed ACK -> reconcile
    const pRetainedFallback = bm.skipBookingOccurrence(h.model, 'bk-rser', '');
    h.take('/api/v1/meetings/bookings/bk-rser/skip').resolve(advSnap);
    assert.equal(await pRetainedFallback, null);
    assert.equal(bm.reconcileRequired, true);
    assert.equal(bm.lastErrorCode, 'unknown');
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [advSnap, bkRuleOnce], futureIso(14));
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // 3. Valid rule+series ACK with next: null (no remaining future occurrence) succeeds cleanly
    const pNoMore = bm.skipBookingOccurrence(h.model, 'bk-rser', 'E-rs-2');
    h.take('/api/v1/meetings/bookings/bk-rser/skip').resolve({
      id: 'bk-rser', provider: 'feishu', repeat: 'series', source: 'rule', created_at: '2026-12-18T00:00:00Z'
    });
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkRuleOnce], futureIso(14));
    const rNoMore = await pNoMore;
    assert.equal(rNoMore?.id, 'bk-rser');
    assert.equal(rNoMore?.next, null);
    assert.equal(bm.lastErrorCode, '');

    // 4. rule+once rejects non-null next and accepts terminating next === null
    const pBadOnce = bm.skipBookingOccurrence(h.model, 'bk-ronce', '');
    h.take('/api/v1/meetings/bookings/bk-ronce/skip').resolve({
      id: 'bk-ronce', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E-ro-1', start: s3 }
    });
    assert.equal(await pBadOnce, null);
    assert.equal(bm.reconcileRequired, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkRuleOnce], futureIso(14));

    const pGoodOnce = bm.skipBookingOccurrence(h.model, 'bk-ronce', '');
    h.take('/api/v1/meetings/bookings/bk-ronce/skip').resolve({
      id: 'bk-ronce', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z'
    });
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    const rGoodOnce = await pGoodOnce;
    assert.equal(rGoodOnce?.next, null);
    assert.equal(bm.lastErrorCode, '');
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P1-2: submitBooking ACK guards reject rule source, mismatched typed instant, and missing/wrong one-off eventId while allowing timezone equivalence & chat idempotence', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const pInit = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E1', title: 'Evt 1', start: s1, end: futureIso(3), repeating: false }],
      [],
      futureIso(14)
    );
    await pInit;

    // 1. source: 'rule' ACK rejected
    const pRuleSrc = bm.bookOccurrence(h.model, 'feishu', 'E1', 'once');
    h.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-r', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E1', start: s1 }
    });
    assert.equal(await pRuleSrc, null);
    assert.equal(bm.reconcileRequired, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'E1', title: 'Evt 1', start: s1, end: futureIso(3), repeating: false }], [], futureIso(14));

    // 2. One-off occurrence create missing next object or event_id rejected
    const pMissingEv = bm.bookOccurrence(h.model, 'feishu', 'E1', 'once');
    h.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-missing-ev', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z'
    });
    assert.equal(await pMissingEv, null);
    assert.equal(bm.reconcileRequired, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'E1', title: 'Evt 1', start: s1, end: futureIso(3), repeating: false }], [], futureIso(14));

    // 3. Typed create mismatched start instant rejected
    const typedStart = futureIso(4);
    const wrongStart = futureIso(5);
    const pBadStart = bm.bookTyped(h.model, 'https://meet.example.com/typed-1', typedStart, '', 'feishu');
    h.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-wrong-ts', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
      next: { start: wrongStart }
    });
    assert.equal(await pBadStart, null);
    assert.equal(bm.reconcileRequired, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'E1', title: 'Evt 1', start: s1, end: futureIso(3), repeating: false }], [], futureIso(14));

    // 4. Typed create accepts equivalent instant formatted with UTC Z vs +08:00 offset & idempotent chat source
    const targetUtc = new Date(typedStart);
    const plus8 = new Date(targetUtc.getTime() + 8 * 3600 * 1000);
    const pad2 = (n) => String(n).padStart(2, '0');
    const plus8Iso = `${plus8.getUTCFullYear()}-${pad2(plus8.getUTCMonth() + 1)}-${pad2(plus8.getUTCDate())}T${pad2(plus8.getUTCHours())}:${pad2(plus8.getUTCMinutes())}:${pad2(plus8.getUTCSeconds())}+08:00`;
    // Floor typedStart to whole seconds for exact instant equality with second-precision plus8Iso
    const cleanTypedIso = new Date(Math.floor(targetUtc.getTime() / 1000) * 1000).toISOString();
    const pEqInstant = bm.bookTyped(h.model, 'https://meet.example.com/typed-ok', cleanTypedIso, '', 'feishu');
    h.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-chat-ok', provider: 'feishu', repeat: 'once', source: 'chat', created_at: '2026-12-18T00:00:00Z',
      next: { start: plus8Iso }
    });
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [
      { id: 'bk-chat-ok', provider: 'feishu', repeat: 'once', source: 'chat', created_at: '2026-12-18T00:00:00Z', next: { start: cleanTypedIso } }
    ], futureIso(14));
    const ok = await pEqInstant;
    assert.equal(ok?.id, 'bk-chat-ok');
    assert.equal(bm.lastErrorCode, '');
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P1-3 + P1-4 + P2-6: active join render key, cancelActiveJoin non-waiting guard, provider-bound retry, and isolated booking joinId fallback', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const bkWithExistingJoin = {
      id: 'bk-keep-jid', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E1', start: s1, join_id: 'jn-original', join_state: 'failed' }
    };
    const pInit = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E1', title: 'Evt 1', start: s1, end: futureIso(3) }],
      [bkWithExistingJoin],
      futureIso(14)
    );
    await pInit;

    // 1. Provider-neutral typed join -> immediate failed(passcode) binds retry provider to 'zoom'
    const pFailImm = bm.joinByInput(h.model, 'https://zoom.us/j/999');
    h.take('/api/v1/meetings/join').resolve({
      provider: 'zoom', join_id: 'jn-z1', state: 'failed', action: 'passcode', retryable: true, message: 'Enter passcode'
    });
    await pFailImm;
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E1', title: 'Evt 1', start: s1, end: futureIso(3) }],
      [bkWithExistingJoin],
      futureIso(14)
    );
    const keyFail = bookings.meetingActiveJoinRenderKey(bm.activeJoin, bm.activeJoinAttemptId);
    assert.equal(await bm.cancelActiveJoin(h.model), false);
    assert.equal(h.queue.length, 0, 'cancelActiveJoin must emit 0 calls when state !== waiting');

    const pRetryImm = bm.retryLastJoin(h.model, '4321');
    const retryCall = h.take('/api/v1/meetings/join');
    assert.equal(retryCall.body.provider, 'zoom');
    assert.equal(retryCall.body.passcode, '4321');
    retryCall.resolve({ provider: 'zoom', join_id: 'jn-z2', state: 'waiting', give_up_at: futureIso(1) });
    await pRetryImm;
    const keyWait = bookings.meetingActiveJoinRenderKey(bm.activeJoin, bm.activeJoinAttemptId);
    assert.notEqual(keyWait, keyFail);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E1', title: 'Evt 1', start: s1, end: futureIso(3) }],
      [bkWithExistingJoin],
      futureIso(14)
    );

    // waiting -> poll -> failed(passcode) also binds provider
    const pPollFail = bm.pollActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/jn-z2').resolve({
      provider: 'zoom', join_id: 'jn-z2', state: 'failed', action: 'passcode', retryable: true
    });
    await pPollFail;
    const keyPollFail = bookings.meetingActiveJoinRenderKey(bm.activeJoin, bm.activeJoinAttemptId);
    assert.notEqual(keyPollFail, keyWait);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E1', title: 'Evt 1', start: s1, end: futureIso(3) }],
      [bkWithExistingJoin],
      futureIso(14)
    );

    const pRetryAfterPoll = bm.retryLastJoin(h.model, '9999');
    const retryCall2 = h.take('/api/v1/meetings/join');
    assert.equal(retryCall2.body.provider, 'zoom');
    retryCall2.resolve({ provider: 'zoom', join_id: 'jn-z3', state: 'joined', recording_id: 'rec-9' });
    await pRetryAfterPoll;
    const keyJoined = bookings.meetingActiveJoinRenderKey(bm.activeJoin, bm.activeJoinAttemptId);
    assert.notEqual(keyJoined, keyPollFail);
    assert.equal(bookings.meetingActiveJoinRenderKey(bm.activeJoin, bm.activeJoinAttemptId), keyJoined);
    assert.equal(await bm.cancelActiveJoin(h.model), false);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E1', title: 'Evt 1', start: s1, end: futureIso(3) }],
      [bkWithExistingJoin],
      futureIso(14)
    );

    // 2. P2-6: ID-less failed occurrence join for E1 must NOT overwrite bk-keep-jid's existing 'jn-original'
    const pOccFail = bm.joinOccurrence(h.model, 'feishu', 'E1');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
    await pOccFail;
    assert.equal(bm.bookings.find((b) => b.id === 'bk-keep-jid')?.next.joinId, 'jn-original');
    assert.equal(bm.bookings.find((b) => b.id === 'bk-keep-jid')?.next.joinState, 'failed');
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E1', title: 'Evt 1', start: s1, end: futureIso(3) }],
      [bkWithExistingJoin],
      futureIso(14)
    );
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P1-5 + P2-1 + P2-7: contradictory reconciliation, empty-next series skip conservatism, loadMore readiness transition, and booking_unconfirmed locale strings', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const bkSer = { id: 'bk-ser', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-s1', start: s1 } };
    const ev1 = { provider: 'feishu', event_id: 'E1', title: 'E1', start: s1, end: futureIso(3), repeating: false };

    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev1], [bkSer], futureIso(14));
    await pInit;

    // 1. P1-5 contradictory occurrence create: E1 -> bk-c1, but bk-c1 is once with next.event_id='E2' => retains booking_unconfirmed
    const pAmbCreate = bm.bookOccurrence(h.model, 'feishu', 'E1', 'once');
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbCreate;
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ ...ev1, booking_id: 'bk-c1', booking_repeat: 'once' }],
      [bkSer, { id: 'bk-c1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E2', start: s1 } }],
      futureIso(14)
    );
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // 2. P1-5 series skip with missing occurrence & surviving series having next: null => retains booking_unconfirmed
    const pAmbSkip = bm.skipBookingOccurrence(h.model, 'bk-ser', 'E-s1');
    h.take('/api/v1/meetings/bookings/bk-ser/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbSkip;
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'needs_grant' }],
      [],
      [{ id: 'bk-ser', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z' }],
      futureIso(14)
    );
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // 3. P2-1 loadMoreUpcoming: feishu enters 'ready' (with 0 cached events), zoom not ready -> drops incoming zoom events, marks stale & triggers refresh
    const pMore = bm.loadMoreUpcoming(h.model, 14);
    h.take('/api/v1/meetings/upcoming').resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant' }],
      events: [
        { provider: 'feishu', event_id: 'E-f2', title: 'F2', start: futureIso(16), end: futureIso(17) },
        { provider: 'zoom', event_id: 'E-z2', title: 'Z2', start: futureIso(16), end: futureIso(17) }
      ],
      until: futureIso(28)
    });
    await pMore;
    assert.equal(bm.events.some((e) => e.provider === 'zoom'), false);
    assert.equal(bm.bookingsSnapshotCurrent, false);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant' }], [], [], futureIso(14));
    assert.equal(bm.bookingsSnapshotCurrent, true);
    assert.equal(bookings.meetingsErrorStringKey('booking_unconfirmed'), 'meetings_err_booking_unconfirmed');
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P2-3 + P2-4 + P2-5 + P2-8 + Nit-4: other-provider adoption on PUT failure, stale saveRuleSet block, post-handoff grant isolation, raw Swarm text, and row key stability', async () => {
    // 1. P2-3 + P2-4: provider B changes during provider A's preflight GET -> A's PUT fails 503 -> confirmedDataRevision & reconciledRevision both bump after savingProvider clears; stale saveRuleSet emits 0 calls
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    let nextTimerId = 1;
    const timers = new Map();
    const fakeScheduler = {
      setTimeout: (fn, ms) => { const id = nextTimerId++; timers.set(id, { id, fn, ms }); return id; },
      clearTimeout: (id) => { timers.delete(id); }
    };
    const coord = new MeetingsSessionCoordinator(bm, rm, fakeScheduler);
    const ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };
    const mkPair = (orgA, orgB) => ([
      { provider: 'feishu', rules: [{ kind: 'organizer', on: orgA }, { kind: 'title', on: true, keywords: ['A'] }, { kind: 'accepted', on: false }], exclude_keywords: [], include_private: false, include_unanswered: false },
      { provider: 'zoom', rules: [{ kind: 'organizer', on: orgB }, { kind: 'title', on: false }, { kind: 'accepted', on: false }], exclude_keywords: [], include_private: false, include_unanswered: false }
    ]);

    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'needs_grant' }], [], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: mkPair(false, false) });
    await flushMicrotasks();

    const oldFeishuSet = rm.ruleSets[0];
    const oldFeishuRev = rm.confirmedRevisionForProvider('feishu');
    const confRev0 = rm.confirmedDataRevision;
    const recRev0 = rm.reconciledRevision;

    // A starts save -> preflight returns unchanged A + updated B -> PUT 503
    const pSaveA = rm.setRuleEnabled(h.model, 'feishu', oldFeishuRev, 'organizer', true);
    h.take('/api/v1/meetings/rules').resolve({ sets: mkPair(false, true) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    assert.equal(await pSaveA, null);
    assert.equal(rm.savingProvider, '');
    assert.equal(rm.ruleSets[1].rules[0].on, true);
    assert.ok(rm.confirmedDataRevision > confRev0);
    assert.ok(rm.reconciledRevision > recRev0);
    coord.onRulesReconciled(h.model, ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'needs_grant' }], [], [], futureIso(14));

    // P2-4: refresh updates feishu revision -> stale captured set + oldFeishuRev emits 0 HTTP calls
    const pRefresh = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: mkPair(true, true) });
    await pRefresh;
    assert.equal(await rm.saveRuleSet(h.model, rules.withUpdatedRule(oldFeishuSet, 'accepted', true), oldFeishuRev), null);
    assert.equal(h.queue.length, 0);

    // 2. P2-5: deferred provider A handoff + failing provider B launch + A success -> shared polling IS armed
    const defA = deferred();
    const defB = deferred();
    const pGrantA = coord.launchCalendarGrant(h.model, { provider: 'feishu', calendar: 'needs_grant' }, () => ctx, () => defA.promise);
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/a18' });
    await flushMicrotasks();
    const pGrantB = coord.launchCalendarGrant(h.model, { provider: 'zoom', calendar: 'needs_grant' }, () => ctx, () => defB.promise);
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/b18' });
    await flushMicrotasks();
    defB.reject(new Error('b_failed'));
    assert.equal(await pGrantB, false);
    defA.resolve();
    assert.equal(await pGrantA, true);
    assert.equal(timers.size, 1);
    coord.teardown(() => {});
    assert.equal(timers.size, 0);

    // 3. P2-2: unsupported rules endpoint (404) leaves rule-booking Skip actionable while 403/hiddenByError does not
    const pBm404 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    await pBm404;
    const rm404 = new MeetingsAutoJoinRulesModel();
    const p404 = rm404.refresh(h.model);
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(404, 'not_found', false, false, ''));
    await p404;
    assert.equal(rm404.unsupported, true);
    assert.equal(rm404.baselineCurrent, false);
    const canRuleMutate = (rMod) =>
      bm.canMutateBookings() && bm.bookingsSnapshotCurrent && !bm.loading &&
      !(!bm.ruleBookingsCurrent || (!rMod.unsupported && !rMod.baselineCurrent) || rMod.reconcileRequired || rMod.savingProvider !== '');
    assert.equal(canRuleMutate(rm404), true);
    const rm403 = new MeetingsAutoJoinRulesModel();
    const p403 = rm403.refresh(h.model);
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(403, 'forbidden', false, false, ''));
    await p403;
    assert.equal(canRuleMutate(rm403), false);

    // 4. P2-8: parseSwarmBoard preserves leading indentation, trailing spaces, and blank lines in msg.text
    const parsedBoard = swarm.parseSwarmBoard({
      present: true,
      active: true,
      messages: [
        { seq: 1, agent: 'worker-1', text: '  if (ok) {\n\n    return true;\n  }  ', time: '2026-12-18T00:00:00Z', kind: 'status' }
      ]
    });
    assert.equal(parsedBoard.messages[0]?.text, '  if (ok) {\n\n    return true;\n  }  ');

    // 4. Nit-4: per-row render keys change only for mutated row
    const b1 = bookings.parseAuthoritativeMeetingBooking({ id: 'bk-k1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E1', start: futureIso(2), join_state: 'waiting' } });
    const b2 = bookings.parseAuthoritativeMeetingBooking({ id: 'bk-k2', provider: 'zoom', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E2', start: futureIso(3) } });
    const b1Updated = bookings.parseAuthoritativeMeetingBooking({ id: 'bk-k1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E1', start: futureIso(2), join_state: 'joined' } });
    assert.notEqual(bookings.meetingBookingRowRenderKey(b1Updated), bookings.meetingBookingRowRenderKey(b1));
    assert.equal(bookings.meetingBookingRowRenderKey(b2), bookings.meetingBookingRowRenderKey(b2));
    assert.equal(h.queue.length, 0);
  });
});

test('Part A12 (R19): Regressions for Astra R18 P1-1..P1-4, P2-1..P2-8, Nit-2 and Opus R18 P2-1..P2-4, Nits 1-2', async (t) => {
  const fullKnownRules = (orgOn = false, accOn = false) => ([
    { kind: 'organizer', on: orgOn },
    { kind: 'title', on: false },
    { kind: 'accepted', on: accOn }
  ]);

  await t.test('Astra P1-1 & P2-2: unknown 4th server rule kind fails closed initially and on pre-PUT GET; incomplete replacement emits 0 PUTs', async () => {
    const h = createMeetingsHarness();
    const rm = new MeetingsAutoJoinRulesModel();
    const withFourth = [
      { kind: 'organizer', on: false },
      { kind: 'title', on: false },
      { kind: 'accepted', on: false },
      { kind: 'vip_room', on: true }
    ];

    // Initial GET carries 4th server kind -> read-only, 0 PUTs
    const pInit4 = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: withFourth }] });
    await pInit4;
    assert.equal(rules.hasUnknownMeetingRuleKind(rm.ruleSets[0]), true);
    assert.equal(rm.canMutateProvider('feishu'), false);
    assert.equal(await rm.setRuleEnabled(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), 'organizer', true), null);
    assert.equal(rm.validationError, 'unsupported_rule_kind');
    assert.equal(rm.lastErrorCode, '');
    assert.equal(h.queue.length, 0);

    // Starts with 3 known kinds -> pre-PUT GET reveals 4th kind -> aborts with 0 PUTs and switches card read-only
    const pKnown = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullKnownRules(false) }] });
    await pKnown;
    assert.equal(rm.canMutateProvider('feishu'), true);
    const pRace = rm.setRuleEnabled(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), 'organizer', true);
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: withFourth }] });
    assert.equal(await pRace, null);
    assert.equal(h.queue.filter((c) => c.method === 'PUT').length, 0);
    assert.equal(rm.validationError, 'unsupported_rule_kind');
    assert.equal(rm.canMutateProvider('feishu'), false);
    assert.equal(rules.hasUnknownMeetingRuleKind(rm.ruleSets[0]), true);

    // P2-2: Incomplete replacement set (missing 'accepted') rejected before HTTP
    const pBack = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullKnownRules(false) }] });
    await pBack;
    const incompleteSet = {
      provider: 'feishu',
      rules: [{ kind: 'organizer', on: true, keywords: [] }, { kind: 'title', on: false, keywords: [] }],
      excludeKeywords: [],
      includePrivate: true,
      includeUnanswered: true
    };
    assert.equal(rules.validateMeetingRuleSet(incompleteSet), 'incomplete_rules');
    assert.equal(rules.buildMeetingRuleSetPayload(incompleteSet), null);
    assert.equal(await rm.saveRuleSet(h.model, incompleteSet, rm.confirmedRevisionForProvider('feishu')), null);
    assert.equal(rm.validationError, 'incomplete_rules');
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P1-2: initial Join Now omits passcode; retry after action=passcode sends passcode with bound provider', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const reqNoPass = bookings.buildMeetingJoinInputRequest('https://zoom.us/j/555');
    assert.ok(reqNoPass);
    assert.equal('passcode' in reqNoPass, false);

    const pJoin = bm.joinByInput(h.model, 'https://zoom.us/j/555');
    const initCall = h.take('/api/v1/meetings/join');
    assert.equal('passcode' in initCall.body, false);
    initCall.resolve({ provider: 'zoom', join_id: 'jn-pc1', state: 'failed', action: 'passcode', retryable: true });
    await pJoin;

    const pRetry = bm.retryLastJoin(h.model, '7788');
    const retryCall = h.take('/api/v1/meetings/join');
    assert.deepEqual(retryCall.body, { input: 'https://zoom.us/j/555', provider: 'zoom', passcode: '7788' });
    retryCall.resolve({ provider: 'zoom', join_id: 'jn-pc2', state: 'waiting', give_up_at: futureIso(1) });
    await pRetry;
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P1-3: uncertain occurrence & typed joins latch joinReconcileRequired, block new joins, and reconcile conservatively', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-j1', title: 'Standup', start: s1, end: futureIso(3) };
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };

    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;

    // 1. Occurrence join: malformed 200 ACK -> refresh fails (stays latched) -> waiting without join_id stays latched (R20 P1-2)
    const pBadAck = bm.joinOccurrence(h.model, 'feishu', 'E-j1');
    h.take('/api/v1/meetings/join').resolve({ invalid: true });
    assert.equal(await pBadAck, null);
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');
    assert.equal(bm.canStartJoin(), false);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, true);
    const pRecWait = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
    await pRecWait;
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.activeJoin, null);
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');
    assert.equal(bm.canStartJoin(), false);

    // Explicit refresh confirming 'joined' clears latch and warning
    const pRecJoined = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [], futureIso(14));
    await pRecJoined;
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.lastErrorCode, '');
    assert.equal(bm.canStartJoin(), true);

    // 2. Occurrence join: resultUnknown -> refresh confirms via booking next.join_state='joined'
    const pRecClear1 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pRecClear1;
    const pUnk = bm.joinOccurrence(h.model, 'feishu', 'E-j1');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    assert.equal(await pUnk, null);
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [ev],
      [{ id: 'bk-j1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-j1', start: s1, join_state: 'joined' } }],
      futureIso(14)
    );
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.lastErrorCode, '');

    // 3. Occurrence join: resultPending -> inconclusive auto-refresh keeps latch (R20 P1-1); explicit refresh releases while retaining 'join_unconfirmed'
    const pRecClear2 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pRecClear2;
    const pPend = bm.joinOccurrence(h.model, 'feishu', 'E-j1');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'pending', false, true, ''));
    assert.equal(await pPend, null);
    assert.equal(bm.joinReconcileRequired, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');
    assert.equal(await bm.joinOccurrence(h.model, 'feishu', 'E-j1'), null);
    assert.equal(h.queue.length, 0);
    const pUserRelease = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pUserRelease;
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');

    // 4. Typed join: resultPending latches, emits 0 auto-refreshes, survives hide->restore & background refresh(preserveError=true),
    // releases latch on explicit user refresh(preserveError=false) while keeping 'join_unconfirmed'
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullKnownRules(false) }] });
    await flushMicrotasks();

    const pTypedPend = bm.joinByInput(h.model, 'https://meet.example.com/typed-uncertain');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'pending', false, true, ''));
    assert.equal(await pTypedPend, null);
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');
    assert.equal(bm.canStartJoin(), false);
    assert.equal(h.queue.length, 0, 'typed uncertain join must not auto-refresh');

    // Background refresh(preserveError=true) keeps latch and warning
    const pBgRef = bm.refresh(h.model, 14, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [{ id: 'bk-unrelated', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { start: s1, join_state: 'joined' } }], futureIso(14));
    await pBgRef;
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');

    // Hide -> restore preserves latch and warning
    ctx = { pageAvailable: true, visible: false, isRecordingsRoot: true, scopeKey: h.scopeKey() };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    assert.equal(bm.joinReconcileRequired, true);
    ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: fullKnownRules(false) }] });
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');

    // Explicit user refresh(preserveError=false) releases latch while retaining warning
    const pUserRef = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pUserRef;
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.canStartJoin(), true);
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');

    // Owner swap clears cleanly
    const pTypedUnk2 = bm.joinByInput(h.model, 'https://meet.example.com/typed-unk2');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pTypedUnk2;
    assert.equal(bm.joinReconcileRequired, true);
    bm.reset();
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.lastErrorCode, '');
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P1-4: overlapping pagination merges newer occurrence, invalidates snapshot on association change, and guards occurrence vs card cancel', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const bkSeries = { id: 'bk-s1', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-out', start: futureIso(20) } };
    const evAssociated = { provider: 'feishu', event_id: 'E-boundary', title: 'Standup', start: s1, end: futureIso(3), repeating: true, booking_id: 'bk-s1', booking_repeat: 'series' };

    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evAssociated], [bkSeries], futureIso(14));
    await pInit;
    assert.equal(bm.events[0].bookingId, 'bk-s1');

    // Page 2 returns overlapping boundary occurrence E-boundary with booking association removed
    const pMore = bm.loadMoreUpcoming(h.model, 14);
    h.take('/api/v1/meetings/upcoming').resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }],
      events: [
        { provider: 'feishu', event_id: 'E-boundary', title: 'Standup', start: s1, end: futureIso(3), repeating: true },
        { provider: 'feishu', event_id: 'E-page2', title: 'Page 2', start: futureIso(16), end: futureIso(17) }
      ],
      until: futureIso(28)
    });
    await pMore;
    const mergedBoundary = bm.events.find((e) => e.eventId === 'E-boundary');
    assert.equal(mergedBoundary?.bookingId, '');
    assert.equal(bm.bookingsSnapshotCurrent, false);
    // Finish the triggered first-window refresh
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E-boundary', title: 'Standup', start: s1, end: futureIso(3), repeating: true }],
      [bkSeries],
      futureIso(14)
    );
    assert.equal(bm.bookingsSnapshotCurrent, true);

    // Stale occurrence-row cancel (fromOccurrence=true) refuses with booking_changed and 0 DELETEs
    const occCancel = await bm.cancelRenderedBooking(h.model, 'bk-s1', 'series', 'feishu', 'E-boundary', true);
    assert.equal(occCancel, false);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(h.queue.filter((c) => c.method === 'DELETE').length, 0);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSeries], futureIso(14));

    // Booking-card cancel (fromOccurrence=false) still works even when next.eventId is outside loaded events window
    const pCardCancel = bm.cancelRenderedBooking(h.model, 'bk-s1', 'series', 'feishu', 'E-out', false);
    const delCall = h.take('/api/v1/meetings/bookings/bk-s1?repeat=series');
    assert.equal(delCall.method, 'DELETE');
    delCall.resolve({ bookings: [] });
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    assert.equal(await pCardCancel, true);
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P2-1, P2-3, P2-4 & Opus P2-1: mutually exclusive unsupported/hiddenByError, first-window provider filter, and series-skip recovery', async () => {
    const h = createMeetingsHarness();
    const rm = new MeetingsAutoJoinRulesModel();
    const bm = new MeetingsBookingModel();

    // P2-1: 404 -> 403 -> 404 and 404 with forbidden/meetings_off code
    const p404 = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(404, 'not_found', false, false, ''));
    await p404;
    assert.equal(rm.unsupported, true);
    assert.equal(rm.hiddenByError, false);

    const p403 = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(403, 'forbidden', false, false, ''));
    await p403;
    assert.equal(rm.hiddenByError, true);
    assert.equal(rm.unsupported, false);

    const p404Again = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(404, 'not_found', false, false, ''));
    await p404Again;
    assert.equal(rm.unsupported, true);
    assert.equal(rm.hiddenByError, false);

    for (const code of ['forbidden', 'meetings_off']) {
      const p404Code = rm.refresh(h.model);
      h.take('/api/v1/meetings/rules').reject(new HttpFailure(404, code, false, false, ''));
      await p404Code;
      assert.equal(rm.hiddenByError, true);
      assert.equal(rm.unsupported, false);
    }

    // P2-3: First-window refresh filters needs_grant, unavailable, and absent providers
    const s1 = futureIso(2);
    const pUp = bm.refresh(h.model);
    await h.drainRefresh(
      [
        { provider: 'feishu', calendar: 'ready' },
        { provider: 'zoom', calendar: 'needs_grant' },
        { provider: 'teams', calendar: 'unavailable' }
      ],
      [
        { provider: 'feishu', event_id: 'ok', title: 'OK', start: s1, end: futureIso(3) },
        { provider: 'zoom', event_id: 'ng', title: 'NG', start: s1, end: futureIso(3) },
        { provider: 'teams', event_id: 'un', title: 'UN', start: s1, end: futureIso(3) },
        { provider: 'ghost', event_id: 'gh', title: 'GH', start: s1, end: futureIso(3) }
      ],
      [],
      futureIso(14)
    );
    await pUp;
    assert.deepEqual(bm.events.map((e) => e.provider + ':' + e.eventId), ['feishu:ok']);

    // P2-4 & Opus P2-1: Series-skip recovery rejects incompatible repeat/provider/source;
    // final-occurrence skip leaving next=null confirms when calendar='ready', keeps warning when calendar!='ready'
    const bkSer = { id: 'bk-sr', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-last', start: s1 } };
    for (const badReplacement of [
      { id: 'bk-sr', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-other', start: futureIso(9) } },
      { id: 'bk-sr', provider: 'zoom', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-other', start: futureIso(9) } },
      { id: 'bk-sr', provider: 'feishu', repeat: 'series', source: 'rule', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-other', start: futureIso(9) } }
    ]) {
      const pSeed = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSer], futureIso(14));
      await pSeed;
      const pSkip = bm.skipBookingOccurrence(h.model, 'bk-sr', 'E-last');
      h.take('/api/v1/meetings/bookings/bk-sr/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
      await pSkip;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [badReplacement], futureIso(14));
      assert.equal(bm.lastErrorCode, 'booking_unconfirmed');
    }

    // Final-occurrence skip with next=null and NO occurrence evidence -> retains 'booking_unconfirmed'
    const pSeedNoEv = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSer], futureIso(14));
    await pSeedNoEv;
    const pSkipFinalNoEv = bm.skipBookingOccurrence(h.model, 'bk-sr', 'E-last');
    h.take('/api/v1/meetings/bookings/bk-sr/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkipFinalNoEv;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [{ id: 'bk-sr', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z' }], futureIso(14));
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // Final-occurrence skip with next=null AND E-last affirmatively uncovered in upcoming -> confirms & clears error
    const pSeedReady = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSer], futureIso(14));
    await pSeedReady;
    const pSkipFinalOk = bm.skipBookingOccurrence(h.model, 'bk-sr', 'E-last');
    h.take('/api/v1/meetings/bookings/bk-sr/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkipFinalOk;
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E-last', title: 'Last', start: s1, end: futureIso(3) }],
      [{ id: 'bk-sr', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z' }],
      futureIso(14)
    );
    assert.equal(bm.lastErrorCode, '');

    // Final-occurrence skip with next=null while calendar='needs_grant' -> retains 'booking_unconfirmed'
    const pSeedNG = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSer], futureIso(14));
    await pSeedNG;
    const pSkipFinalNG = bm.skipBookingOccurrence(h.model, 'bk-sr', 'E-last');
    h.take('/api/v1/meetings/bookings/bk-sr/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkipFinalNG;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }], [], [{ id: 'bk-sr', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z' }], futureIso(14));
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P2-5, P2-6, P2-7, P2-8 & Opus Nit-1: joined recordingId poll, ns instant key, collision/non-PII render keys, and upcoming window cap', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();

    // P2-5: joined active join without recordingId polls & acquires recordingId; cancelActiveJoin emits 0 calls
    const pJoin = bm.joinByInput(h.model, 'https://zoom.us/j/rec');
    h.take('/api/v1/meetings/join').resolve({ provider: 'zoom', join_id: 'jn-rec', state: 'joined' });
    await pJoin;
    assert.equal(bm.activeJoin?.state, 'joined');
    assert.equal(bm.activeJoin?.recordingId, '');
    const keyBeforeRec = bookings.meetingActiveJoinRenderKey(bm.activeJoin, bm.activeJoinAttemptId);
    assert.equal(await bm.cancelActiveJoin(h.model), false);
    assert.equal(h.queue.length, 0);

    const pPollRec = bm.pollActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/jn-rec').resolve({ provider: 'zoom', join_id: 'jn-rec', state: 'joined', recording_id: 'rec-42' });
    await pPollRec;
    assert.equal(bm.activeJoin?.recordingId, 'rec-42');
    assert.notEqual(bookings.meetingActiveJoinRenderKey(bm.activeJoin, bm.activeJoinAttemptId), keyBeforeRec);

    // P2-6: exact nanosecond instant key and typed-create ACK rejection on sub-ms mismatch
    assert.notEqual(
      bookings.rfc3339ExactInstantKey('2027-06-15T12:00:00.123000001Z'),
      bookings.rfc3339ExactInstantKey('2027-06-15T12:00:00.123999999Z')
    );
    assert.equal(
      bookings.rfc3339ExactInstantKey('2027-06-15T12:00:00.123456789Z'),
      bookings.rfc3339ExactInstantKey('2027-06-15T20:00:00.123456789+08:00')
    );
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    await pInit;
    const baseSec = Math.floor((Date.now() + 2 * 3600 * 1000) / 1000) * 1000;
    const prefix = new Date(baseSec).toISOString().replace('.000Z', '');
    const pSubMs = bm.bookTyped(h.model, 'https://meet.example.com/ns', `${prefix}.123000001Z`, '', 'feishu');
    h.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-ns', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
      next: { start: `${prefix}.123999999Z` }
    });
    assert.equal(await pSubMs, null);
    assert.equal(bm.reconcileRequired, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));

    // P2-7 & Opus Nit-1: delimiter collisions, grant-link rotation, and no raw URL/private title in render keys
    const bkA = bookings.parseAuthoritativeMeetingBooking({ id: 'bk-c', provider: 'feishu', repeat: 'once', source: 'owner', title: 'A|B', meeting_display: 'C', created_at: '2026-12-18T00:00:00Z' });
    const bkB = bookings.parseAuthoritativeMeetingBooking({ id: 'bk-c', provider: 'feishu', repeat: 'once', source: 'owner', title: 'A', meeting_display: 'B|C', created_at: '2026-12-18T00:00:00Z' });
    assert.notEqual(bookings.meetingBookingRowRenderKey(bkA), bookings.meetingBookingRowRenderKey(bkB));
    const bkPriv = bookings.parseAuthoritativeMeetingBooking({ id: 'bk-priv', provider: 'feishu', repeat: 'once', source: 'owner', title: 'Secret Board Review', meeting_display: 'Secret Board Review', created_at: '2026-12-18T00:00:00Z' });
    assert.equal(bookings.meetingBookingRowRenderKey(bkPriv).includes('Secret Board Review'), false);
    const pKey1 = bookings.meetingProviderRowRenderKey({ provider: 'zoom', calendar: 'needs_grant', grantPending: true, grantLink: 'https://auth.secret.example/?token=xyz1' });
    const pKey2 = bookings.meetingProviderRowRenderKey({ provider: 'zoom', calendar: 'needs_grant', grantPending: true, grantLink: 'https://auth.secret.example/?token=xyz2' });
    assert.notEqual(pKey1, pKey2);
    assert.equal(pKey1.includes('token=xyz1'), false);
    assert.equal(pKey1.includes('auth.secret.example'), false);

    // P2-8: visibleUpcomingWindow caps 300 events to 40 and grows cleanly
    const events300 = Array.from({ length: 300 }, (_, i) => ({
      provider: 'feishu', eventId: `e-${i}`, title: `M${i}`, start: futureIso(1), end: futureIso(2),
      meetingDisplay: '', isOrganizer: false, organizerName: '', inProgress: false, isPrivate: false,
      repeating: false, bookingId: '', bookingRepeat: '', overlaps: [], overlapFirst: false, joinState: ''
    }));
    assert.equal(bookings.visibleUpcomingWindow(events300, 40).length, 40);
    assert.equal(bookings.visibleUpcomingWindow(events300, 80).length, 80);
    assert.equal(bookings.visibleUpcomingWindow(events300, 5).length, bookings.MEETINGS_UPCOMING_VISIBLE_STEP);
    assert.equal(h.queue.length, 0);
  });

  await t.test('Opus P2-2, Opus P2-4, Astra Nit-2 & Opus Nit-2: single reconciledRevision bump, grant backoff preservation, and Swarm revision/blank-message handling', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    let nextTimerId = 1;
    const timers = new Map();
    const fakeScheduler = {
      setTimeout: (fn, ms) => { const id = nextTimerId++; timers.set(id, { id, fn, ms }); return id; },
      clearTimeout: (id) => { timers.delete(id); }
    };
    const coord = new MeetingsSessionCoordinator(bm, rm, fakeScheduler);
    const ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };
    const mkPair = (orgA, orgB) => ([
      { provider: 'feishu', rules: fullKnownRules(orgA) },
      { provider: 'zoom', rules: fullKnownRules(orgB) }
    ]);

    // Opus P2-2: ambiguous PUT when provider B changed during preflight bumps reconciledRevision only ONCE (on reconcile refresh)
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'needs_grant' }], [], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: mkPair(false, false) });
    await flushMicrotasks();
    const recBefore = rm.reconciledRevision;
    const pAmbPut = rm.setRuleEnabled(h.model, 'feishu', rm.confirmedRevisionForProvider('feishu'), 'organizer', true);
    h.take('/api/v1/meetings/rules').resolve({ sets: mkPair(false, true) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/rules').reject(new HttpFailure(0, 'timeout', true, false, ''));
    assert.equal(await pAmbPut, null);
    assert.equal(rm.reconciledRevision, recBefore, 'must not bump reconciledRevision in finally when follow-up refresh runs');
    h.take('/api/v1/meetings/rules').resolve({ sets: mkPair(true, true) });
    await flushMicrotasks();
    assert.equal(rm.reconciledRevision, recBefore + 1);

    // Opus P2-4: failed provider B openLink must NOT reset provider A's ongoing grant backoff [3000, 6000, 12000, 20000]
    const pGrantA = coord.launchCalendarGrant(h.model, { provider: 'feishu', calendar: 'needs_grant' }, () => ctx, async () => {});
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/a-backoff' });
    assert.equal(await pGrantA, true);
    assert.equal([...timers.values()][0].ms, 3000);
    // Fire attempt 0 -> moves grantPollAttempt to 1, next timer scheduled at 6000ms
    const t0 = [...timers.values()][0];
    timers.delete(t0.id);
    t0.fn();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'needs_grant' }], [], [], futureIso(14));
    assert.equal([...timers.values()][0].ms, 6000);
    // Provider B openLink rejects -> existing timer & backoff remain at 6000ms -> next fires at 12000ms
    const pGrantB = coord.launchCalendarGrant(h.model, { provider: 'zoom', calendar: 'needs_grant' }, () => ctx, async () => { throw new Error('open_fail'); });
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/b-backoff' });
    assert.equal(await pGrantB, false);
    const t1 = [...timers.values()][0];
    assert.equal(t1.ms, 6000);
    timers.delete(t1.id);
    t1.fn();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'needs_grant' }], [], [], futureIso(14));
    assert.equal([...timers.values()][0].ms, 12000);
    coord.teardown(() => {});
    assert.equal(timers.size, 0);

    // Astra Nit-2 & Opus Nit-2: unchanged SwarmBoardModel poll does NOT bump revision; whitespace-only message preserved verbatim
    const sm = new SwarmBoardModel();
    const sCalls = [];
    const swarmModelMock = {
      connected: true,
      demo: false,
      connectionGeneration: () => 1,
      scope: () => 's1',
      owns: (g, s) => g === 1 && s === 's1',
      repo: () => ({
        call: (path) => {
          const d = deferred();
          sCalls.push({ path, ...d });
          return d.promise;
        }
      })
    };
    const boardPayload = (title, text) => ({
      present: true,
      active: true, has_more: false, truncated: false, members: [],
      latest_seq: 1,
      swarm: { swarm_id: 'sw-1', title },
      messages: [{ seq: 1, agent: 'w1', text, time: '2026-12-18T00:00:00Z', kind: 'status' }]
    });
    const pS1 = sm.refreshBoard(swarmModelMock, { mid: 'm1', sid: 'sess-1' });
    sCalls.shift().resolve(boardPayload('Board', '   \n  '));
    await pS1;
    assert.equal(sm.board?.messages[0]?.text, '   \n  ');
    const rev1 = sm.revision;
    const pS2 = sm.refreshBoard(swarmModelMock, { mid: 'm1', sid: 'sess-1' });
    sCalls.shift().resolve(boardPayload('Board', '   \n  '));
    await pS2;
    assert.equal(sm.revision, rev1, 'identical poll must not bump SwarmBoardModel.revision');
    const pS3 = sm.refreshBoard(swarmModelMock, { mid: 'm1', sid: 'sess-1' });
    sCalls.shift().resolve(boardPayload('Board Updated', '   \n  '));
    await pS3;
    assert.equal(sm.revision, rev1 + 1, 'visible title change must bump SwarmBoardModel.revision');
    assert.equal(h.queue.length, 0);
  });
});

test('Part A13 (R20): Regressions for Astra R19 P1-1..P1-2, P2-1..P2-6, Nits 1-2 and Carbon High R19 Nits 1-3', async (t) => {
  await t.test('Astra P1-1 & P1-2: uncertain calendar join retains barrier on inconclusive refresh, recovers waiting join with join_id, and blocks duplicate on ID-less waiting', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    let nextTimerId = 1;
    const timers = new Map();
    const fakeScheduler = {
      setTimeout: (fn, ms) => { const id = nextTimerId++; timers.set(id, { id, fn, ms }); return id; },
      clearTimeout: (id) => { timers.delete(id); }
    };
    const coord = new MeetingsSessionCoordinator(bm, rm, fakeScheduler);
    const ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-p20', title: 'R20 Sync', start: s1, end: futureIso(3) };

    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    // P1-1: resultPending -> inconclusive auto-refresh keeps barrier latched & blocks second join (0 POSTs)
    const pPend = bm.joinOccurrence(h.model, 'feishu', 'E-p20');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'pending', false, true, ''));
    assert.equal(await pPend, null);
    assert.equal(bm.joinReconcileRequired, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.canStartJoin(), false);
    assert.equal(await bm.joinOccurrence(h.model, 'feishu', 'E-p20'), null);
    assert.equal(h.queue.length, 0);

    // Explicit refresh where /upcoming fails 503 while /bookings succeeds MUST keep calendar joinReconcileRequired latched
    const pExpCalFail = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await pExpCalFail;
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.canStartJoin(), false);

    // P1-2: refresh discovers matching booking with join_state='waiting' & join_id='jn-recov' -> GET /joins/jn-recov fails 503 (keeps latch)
    const pRecFail = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({
      bookings: [{ id: 'bk-w1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-p20', start: s1, join_id: 'jn-recov', join_state: 'waiting' } }]
    });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/jn-recov').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await pRecFail;
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.activeJoin?.state, 'waiting');
    assert.equal(bm.activeJoin?.joinId, 'jn-recov');
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');

    // Next refresh succeeds GET /joins/jn-recov -> restores activeJoin, clears latch & error, coordinator arms waiting poll, cancelActiveJoin succeeds
    const pRecOk = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({
      bookings: [{ id: 'bk-w1', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-p20', start: s1, join_id: 'jn-recov', join_state: 'waiting' } }]
    });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/jn-recov').resolve({ join_id: 'jn-recov', provider: 'feishu', state: 'waiting', give_up_at: futureIso(1) });
    await pRecOk;
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.lastErrorCode, '');
    assert.equal(bm.activeJoin?.joinId, 'jn-recov');
    assert.equal(bm.activeJoin?.state, 'waiting');
    coord.syncWaitingJoinPoll(h.model, () => ctx);
    assert.equal(timers.size, 1);

    const pCancel = bm.cancelActiveJoin(h.model);
    const delCall = h.take('/api/v1/meetings/joins/jn-recov');
    assert.equal(delCall.method, 'DELETE');
    delCall.resolve({ join_id: 'jn-recov', provider: 'feishu', state: 'cancelled' });
    assert.equal(await pCancel, true);
    assert.equal(bm.activeJoin?.state, 'cancelled');
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    coord.teardown(() => {});
    assert.equal(timers.size, 0);
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P2-1, P2-2, P2-3 & P2-4: absent-provider guard, rule_occurrence live check, auth purge, and typed ACK rejecting calendar event_id', async () => {
    const h = createMeetingsHarness();
    const rm = new MeetingsAutoJoinRulesModel();
    const bm = new MeetingsBookingModel();

    // P2-1: canMutateProvider returns false (never throws) for absent provider, empty sets, and removed provider
    const pLoad1 = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [{ provider: 'feishu', rules: [{ kind: 'organizer', on: false }, { kind: 'title', on: false }, { kind: 'accepted', on: false }] }] });
    await pLoad1;
    assert.equal(rm.canMutateProvider('zoom'), false);
    assert.equal(rm.canMutateProvider('feishu'), true);
    const pLoadEmpty = rm.refresh(h.model);
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await pLoadEmpty;
    assert.equal(rm.canMutateProvider('feishu'), false);

    // P2-2: skipRenderedBooking 'rule_occurrence' requires live event match while card 'rule' works without loaded event
    const s1 = futureIso(2);
    const bkRule = { id: 'bk-ro', provider: 'feishu', repeat: 'once', source: 'rule', rule: 'organizer', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-ro', start: s1 } };
    const pSeed = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkRule], futureIso(14));
    await pSeed;
    assert.equal(await bm.skipRenderedBooking(h.model, 'bk-ro', 'once', 'rule', '', 'feishu', 'E-ro', 'rule_occurrence'), null);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(h.queue.filter((c) => c.method === 'POST').length, 0);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkRule], futureIso(14));
    const pCardRuleSkip = bm.skipRenderedBooking(h.model, 'bk-ro', 'once', 'rule', '', 'feishu', 'E-ro', 'rule');
    h.take('/api/v1/meetings/bookings/bk-ro/skip').resolve({ id: 'bk-ro', provider: 'feishu', repeat: 'once', source: 'rule', created_at: '2026-12-18T00:00:00Z' });
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    assert.equal((await pCardRuleSkip)?.id, 'bk-ro');

    // P2-3: uncertain typed join -> unrelated 403 -> clears joinReconcileRequired & pending target across hide/restore
    const pTypedUnk = bm.joinByInput(h.model, 'https://private.example.com/secret-token');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    assert.equal(await pTypedUnk, null);
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.hasPendingOrWaitingJoin(), true);
    const pForb = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(403, 'forbidden', false, false, ''));
    await pForb;
    assert.equal(bm.hiddenByError, true);
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.hasPendingOrWaitingJoin(), false);
    assert.equal(h.queue.length, 0, '403 on /upcoming must fence globally with 0 /bookings calls');

    // P2-4: bookTyped rejects same-start calendar booking ACK carrying non-empty next.event_id
    const bm2 = new MeetingsBookingModel();
    const pInit2 = bm2.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    await pInit2;
    const typedStart = futureIso(3);
    const pTypedAckCal = bm2.bookTyped(h.model, 'https://meet.example.com/typed-cal', typedStart, '', 'feishu');
    h.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-cal-wrong', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E-cal-mismatch', start: typedStart }
    });
    assert.equal(await pTypedAckCal, null);
    assert.equal(bm2.reconcileRequired, true);
    assert.equal(bm2.bookings.length, 0);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P2-5, P2-6 & Carbon High Nit-1: independent /bookings freshness on calendar outage, Swarm presentation projection, and hide-during-openLink backoff reset', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    let nextTimerId = 1;
    const timers = new Map();
    const fakeScheduler = {
      setTimeout: (fn, ms) => { const id = nextTimerId++; timers.set(id, { id, fn, ms }); return id; },
      clearTimeout: (id) => { timers.delete(id); }
    };
    const coord = new MeetingsSessionCoordinator(bm, rm, fakeScheduler);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };

    // P2-5: /upcoming 503 while /bookings succeeds -> standalone booking cancel works, upcoming-row cancel & skip refused
    const bkTyped = { id: 'bk-typed-ind', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { start: futureIso(4) } };
    const evLive = { provider: 'feishu', event_id: 'E-live', title: 'Live', start: futureIso(2), end: futureIso(3), repeating: true, booking_id: 'bk-ser-ind', booking_repeat: 'series' };
    const bkSer = { id: 'bk-ser-ind', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-live', start: futureIso(2) } };
    const pSeed = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evLive], [bkTyped, bkSer], futureIso(14));
    await pSeed;
    assert.equal(bm.upcomingSnapshotCurrent, true);
    assert.equal(bm.bookingsSnapshotCurrent, true);

    const pOutage = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkTyped, bkSer] });
    await pOutage;
    assert.equal(bm.bookingsSnapshotCurrent, true);
    assert.equal(bm.upcomingSnapshotCurrent, false);

    // Upcoming-row cancel & occurrence skip refuse when upcomingSnapshotCurrent is false
    assert.equal(await bm.cancelRenderedBooking(h.model, 'bk-ser-ind', 'series', 'feishu', 'E-live', true), false);
    assert.equal(bm.lastErrorCode, 'booking_changed');
    assert.equal(h.queue.filter((c) => c.method === 'DELETE').length, 0);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkTyped, bkSer] });
    await flushMicrotasks();

    // Standalone booking-card cancel succeeds cleanly even during calendar outage
    const pCancelTyped = bm.cancelRenderedBooking(h.model, 'bk-typed-ind', 'once', 'feishu', '', false);
    const delTyped = h.take('/api/v1/meetings/bookings/bk-typed-ind?repeat=once');
    assert.equal(delTyped.method, 'DELETE');
    delTyped.resolve({ bookings: [bkSer] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkSer] });
    assert.equal(await pCancelTyped, true);

    // P2-6: SwarmBoardModel presentation projection ignores whitespace, off-window older messages, unrendered phase, and repeated identical errors
    const sm = new SwarmBoardModel();
    const sCalls = [];
    const smModel = {
      connected: true, demo: false, connectionGeneration: () => 1, scope: () => 'sw',
      owns: (g, s) => g === 1 && s === 'sw',
      repo: () => ({ call: (path) => { const d = deferred(); sCalls.push({ path, ...d }); return d.promise; } })
    };
    const mkMsgs = (oldText, count = 10, tailText = '') => {
      const list = Array.from({ length: count }, (_, i) => ({
        seq: i + 1, agent: 'w1', text: i === 0 ? oldText : `msg-${i + 1}`, time: '2026-12-18T00:00:00Z', kind: 'status'
      }));
      if (tailText !== '') {
        list.push({ seq: count + 1, agent: 'w1', text: tailText, time: '2026-12-18T00:00:00Z', kind: 'status' });
      }
      return list;
    };
    const pS0 = sm.refreshBoard(smModel, { mid: 'm1', sid: 's1' });
    sCalls.shift().resolve({
      present: true, active: true, has_more: false, truncated: false, latest_seq: 10, swarm: { swarm_id: 'sw-20', title: 'S' },
      members: [{ name: 'w1', role: 'worker', state: 'working', phase: 'p1', model: 'm1' }],
      messages: mkMsgs('old-v1')
    });
    await pS0;
    const revBase = sm.revision;
    // Whitespace message + off-window edit + unrendered phase change -> NO revision bump
    const pS1 = sm.refreshBoard(smModel, { mid: 'm1', sid: 's1' });
    sCalls.shift().resolve({
      present: true, active: true, has_more: false, truncated: false, latest_seq: 11, swarm: { swarm_id: 'sw-20', title: 'S' },
      members: [{ name: 'w1', role: 'worker', state: 'working', phase: 'p2', model: 'm1' }],
      messages: mkMsgs('old-v2', 10, '   \n\t  ')
    });
    await pS1;
    assert.equal(sm.revision, revBase);
    // Repeated identical 500 errors bump revision only on first error transition
    const pErr1 = sm.refreshBoard(smModel, { mid: 'm1', sid: 's1' });
    sCalls.shift().reject(new HttpFailure(500, 'unavailable', false, false, ''));
    await pErr1;
    assert.equal(sm.revision, revBase + 1);
    const pErr2 = sm.refreshBoard(smModel, { mid: 'm1', sid: 's1' });
    sCalls.shift().reject(new HttpFailure(500, 'unavailable', false, false, ''));
    await pErr2;
    assert.equal(sm.revision, revBase + 1);

    // Carbon High Nit-1: onPageHide before openLink resolves still resets grantPollAttempt to 0
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'needs_grant' }], [], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();
    const pG1 = coord.launchCalendarGrant(h.model, { provider: 'feishu', calendar: 'needs_grant' }, () => ctx, async () => {});
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/g1' });
    await pG1;
    const tFirst = [...timers.values()][0];
    assert.equal(tFirst.ms, 3000);
    timers.delete(tFirst.id);
    tFirst.fn();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'needs_grant' }], [], [], futureIso(14));
    assert.equal([...timers.values()][0].ms, 6000);

    const openDef = deferred();
    const pG2 = coord.launchCalendarGrant(h.model, { provider: 'zoom', calendar: 'needs_grant' }, () => ctx, () => openDef.promise);
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/g2' });
    await flushMicrotasks();
    // Hide before openLink resolves
    ctx = { ...ctx, visible: false };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    openDef.resolve();
    assert.equal(await pG2, true);
    // Return to foreground -> grantPollAttempt was reset to 0 so timer starts at 3000ms
    ctx = { ...ctx, visible: true };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'needs_grant' }], [], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();
    assert.equal([...timers.values()][0].ms, 3000);
    coord.teardown(() => {});
    assert.equal(timers.size, 0);
    assert.equal(h.queue.length, 0);
  });
});

test('Part A14 (R21): Regressions for Astra R20 P1-1..P1-2, P2-1..P2-4, Nit-1 and Opus R20 P2-1..P2-4, Nits 1-4', async (t) => {
  await t.test('Astra P1-1 & Opus P2-3: requested join with join_id and no join_state triggers fenced recovery on auto & explicit refresh, committing revisions first', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-req', title: 'Req Join', start: s1, end: futureIso(3) };
    const bkReq = {
      id: 'bk-req', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E-req', start: s1, join_id: 'jn-req' }
    };
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;

    const pUnk = bm.joinOccurrence(h.model, 'feishu', 'E-req');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'pending', false, true, ''));
    assert.equal(await pUnk, null);
    assert.equal(bm.joinReconcileRequired, true);

    // Auto-refresh sees matching join_id with absent join_state on both endpoints -> GET /joins/jn-req -> 503 keeps barrier
    const colBefore = bm.collectionRevision;
    const dataBefore = bm.dataRevision;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkReq] });
    await flushMicrotasks();
    // Opus P2-3: revisions already bumped BEFORE recovery GET settles
    assert.ok(bm.collectionRevision > colBefore);
    assert.ok(bm.dataRevision > dataBefore);
    h.take('/api/v1/meetings/joins/jn-req').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, true);

    // Explicit refresh with same requested snapshot also recovers via GET /joins/jn-req (never releases prematurely)
    const pExpReq = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkReq] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/jn-req').resolve({ join_id: 'jn-req', provider: 'feishu', state: 'waiting', give_up_at: futureIso(1) });
    await pExpReq;
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.activeJoin?.joinId, 'jn-req');
    assert.equal(bm.activeJoin?.state, 'waiting');
    assert.equal(bm.lastErrorCode, '');
    assert.equal(h.queue.length, 0);
  });

  await t.test('R21 guard: terminal booking join_state with join_id is never treated as requested', async () => {
    for (const terminalState of ['failed', 'cancelled']) {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const s1 = futureIso(2);
      const ev = { provider: 'feishu', event_id: 'E-term', title: 'Term Join', start: s1, end: futureIso(3) };
      const bkTerm = {
        id: 'bk-term', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
        next: { event_id: 'E-term', start: s1, join_id: 'j-old-fail', join_state: terminalState }
      };
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;

      const pUnk = bm.joinOccurrence(h.model, 'feishu', 'E-term');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
      assert.equal(await pUnk, null);
      assert.equal(bm.joinReconcileRequired, true);
      // Drain auto-refresh: terminal booking state with non-empty join_id must NOT trigger GET /joins/j-old-fail
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkTerm], futureIso(14));
      assert.equal(h.queue.some((c) => c.path.includes('j-old-fail')), false);
      assert.equal(bm.joinReconcileRequired, true);

      // Explicit refresh with ready calendar releases barrier without querying stale terminal join_id
      const pExp = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkTerm], futureIso(14));
      await pExp;
      assert.equal(h.queue.some((c) => c.path.includes('j-old-fail')), false);
      assert.equal(bm.joinReconcileRequired, false);
      assert.equal(h.queue.length, 0);
    }
  });

  await t.test('Astra P1-2, P2-1, P2-2 & Opus P2-2: stale upcoming blocks joinOccurrence & loadMore; non-ready provider holds explicit release; split-snapshot joined fetches recording_id', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-s21', title: 'S21', start: s1, end: futureIso(3) };
    const bkReq = {
      id: 'bk-s21', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E-s21', start: s1, join_id: 'jn-blk' }
    };
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;

    // P1-2 & Opus P2-2: /upcoming 503 while /bookings succeeds -> canStartOccurrenceJoin=false, canLoadMoreUpcoming=false, 0 calls
    const pStale = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await pStale;
    assert.equal(bm.upcomingSnapshotCurrent, false);
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-s21'), false);
    assert.equal(bm.canLoadMoreUpcoming(), false);
    assert.equal(await bm.joinOccurrence(h.model, 'feishu', 'E-s21'), null);
    await bm.loadMoreUpcoming(h.model);
    assert.equal(h.queue.length, 0);

    // Typed join still works despite stale calendar
    const pTyped = bm.joinByInput(h.model, 'https://zoom.us/j/2121');
    h.take('/api/v1/meetings/join').resolve({ join_id: 'jn-t21', provider: 'zoom', state: 'failed', action: 'passcode', retryable: true });
    await pTyped;
    assert.equal(bm.activeJoin?.joinId, 'jn-t21');
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));

    // Requested join_id on booking blocks canStartOccurrenceJoin even when upcoming is fresh
    const pReqSnap = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
    await pReqSnap;
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-s21'), false);

    // P2-1: Explicit refresh where target provider is 'unavailable' / 'needs_grant' / absent keeps uncertain calendar join latched
    const pFresh = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pFresh;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-s21');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmb;
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    for (const badProv of [[{ provider: 'feishu', calendar: 'unavailable' }], [{ provider: 'feishu', calendar: 'needs_grant' }], []]) {
      const pNonReady = bm.refresh(h.model);
      await h.drainRefresh(badProv, [], [], futureIso(14));
      await pNonReady;
      assert.equal(bm.joinReconcileRequired, true);
    }

    // P2-2: Split-snapshot joined recovery updates ev.joinState immediately and fetches recording_id
    const pSplitOk = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({
      bookings: [{ id: 'bk-j21', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-s21', start: s1, join_id: 'jn-done', join_state: 'joined' } }]
    });
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.events[0].joinState, 'joined');
    h.take('/api/v1/meetings/joins/jn-done').resolve({ join_id: 'jn-done', provider: 'feishu', state: 'joined', recording_id: 'rec-77' });
    await pSplitOk;
    assert.equal(bm.activeJoin?.recordingId, 'rec-77');
    assert.equal(h.queue.length, 0);

    // P2-2 detail 503 preserves confirmed joined state without re-latching
    bm.activeJoin = null;
    const pResetSplit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pResetSplit;
    const pAmb2 = bm.joinOccurrence(h.model, 'feishu', 'E-s21');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmb2;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({
      bookings: [{ id: 'bk-j21', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-s21', start: s1, join_id: 'jn-done2', join_state: 'joined' } }]
    });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/jn-done2').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.events[0].joinState, 'joined');
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P2-3, P2-4, Nit-1 & Opus Nits 3-4: grant pruning on upcomingSnapshotCurrent, no Swarm error flicker, masked fallbacks, and zh/ja wording', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    let nextTimerId = 1;
    const timers = new Map();
    const fakeScheduler = {
      setTimeout: (fn, ms) => { const id = nextTimerId++; timers.set(id, { id, fn, ms }); return id; },
      clearTimeout: (id) => { timers.delete(id); }
    };
    const coord = new MeetingsSessionCoordinator(bm, rm, fakeScheduler);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };

    // P2-3: grant handoff -> hide -> resume -> /upcoming 503 while /bookings succeeds keeps pending grant & timer armed
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant' }], [], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();
    const pGrant = coord.launchCalendarGrant(h.model, { provider: 'feishu', calendar: 'needs_grant' }, () => ctx, async () => {});
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/p23' });
    assert.equal(await pGrant, true);
    ctx = { ...ctx, visible: false };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    ctx = { ...ctx, visible: true };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    assert.equal(bm.upcomingSnapshotCurrent, false);
    assert.equal(timers.size, 1, 'pending grant timer must remain armed when /upcoming fails');
    const tRetry = [...timers.values()][0];
    timers.delete(tRetry.id);
    tRetry.fn();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    assert.equal(timers.size, 0, 'pending grant prunes once /upcoming confirms ready');
    coord.teardown(() => {});

    // P2-4 & Nit-1: Swarm error stays visible during in-flight same-target retry; masked goalLine/thread.goal do not bump revision
    const sm = new SwarmBoardModel();
    const sCalls = [];
    const smModel = {
      connected: true, demo: false, connectionGeneration: () => 1, scope: () => 'sw21',
      owns: (g, s) => g === 1 && s === 'sw21',
      repo: () => ({ call: (path) => { const d = deferred(); sCalls.push({ path, ...d }); return d.promise; } })
    };
    const pFail1 = sm.refreshBoard(smModel, { mid: 'm1', sid: 's1' });
    sCalls.shift().reject(new HttpFailure(500, 'unavailable', false, false, ''));
    await pFail1;
    assert.equal(sm.errorCode, 'swarm_load_failed');
    const pRetryDef = sm.refreshBoard(smModel, { mid: 'm1', sid: 's1' });
    assert.equal(sm.errorCode, 'swarm_load_failed', 'error banner must not flicker to empty while retry is in flight');
    sCalls.shift().resolve({
      present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 1, swarm: { swarm_id: 'sw-21', title: 'S21' },
      plan: { goal: { title: 'Main Goal', line: 'masked-1' }, threads: [{ id: 't1', title: 'Thread Title', goal: 'masked-t1', workers: ['w1'] }] },
      messages: [{ seq: 1, agent: 'w1', text: '   ' }]
    });
    await pRetryDef;
    assert.equal(sm.errorCode, '');
    const revMasked = sm.revision;
    const pMaskedChange = sm.refreshBoard(smModel, { mid: 'm1', sid: 's1' });
    sCalls.shift().resolve({
      present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 1, swarm: { swarm_id: 'sw-21', title: 'S21' },
      plan: { goal: { title: 'Main Goal', line: 'masked-2' }, threads: [{ id: 't1', title: 'Thread Title', goal: 'masked-t2', workers: ['w1'] }] },
      messages: [{ seq: 1, agent: 'w1', text: '   ' }]
    });
    await pMaskedChange;
    assert.equal(sm.revision, revMasked);

    // Opus Nits 3-4: zh_CN & ja_JP wording
    const zh = JSON.parse(readFileSync(resolve(resRoot, 'zh_CN/element/wave60_meetings_swarm.json'), 'utf8'));
    const ja = JSON.parse(readFileSync(resolve(resRoot, 'ja_JP/element/wave60_meetings_swarm.json'), 'utf8'));
    assert.match(zh.string.find((s) => s.name === 'meetings_rule_err_unsupported_kind')?.value || '', /自动参会规则/);
    assert.match(ja.string.find((s) => s.name === 'meetings_rule_err_changed')?.value || '', /再読み込みしました/);
    assert.equal(h.queue.length, 0);
  });
});

test('Part A15 (R22): Regressions for Astra R21 P1-1..P1-2, P2-1..P2-5, Nit-1..Nit-2 and Opus R21 P2-1..P2-3, Nit-1..Nit-2', async (t) => {
  await t.test('Astra P1-1 & Opus P2-1: calendar retryLastJoin blocks affirmative waiting/joined/requested joins but allows unavailable calendar; typed retry stays independent', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-r22', title: 'R22 Retry', start: s1, end: futureIso(3) };

    for (const conflictCase of [
      { name: 'waiting', events: [{ ...ev, join_state: 'waiting' }], bookings: [] },
      { name: 'joined', events: [{ ...ev, join_state: 'joined' }], bookings: [] },
      {
        name: 'requested',
        events: [ev],
        bookings: [{ id: 'bk-r22', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-r22', start: s1, join_id: 'jn-req22' } }]
      }
    ]) {
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pFail = bm.joinOccurrence(h.model, 'feishu', 'E-r22');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
      await pFail;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], conflictCase.events, conflictCase.bookings, futureIso(14));
      assert.equal(bm.canRetryLastJoin(), false, `${conflictCase.name} must block canRetryLastJoin()`);
      assert.equal(await bm.retryLastJoin(h.model, '1234'), null, `${conflictCase.name} must send 0 retry POSTs`);
      assert.equal(h.queue.length, 0);
    }

    // Calendar outage (/upcoming 503 while /bookings empty) still permits intentional retry
    const pInit2 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit2;
    const pFail2 = bm.joinOccurrence(h.model, 'feishu', 'E-r22');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', state: 'failed', retryable: true });
    await pFail2;
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    assert.equal(bm.upcomingSnapshotCurrent, false);
    assert.equal(bm.canRetryLastJoin(), true);
    const pRetryOk = bm.retryLastJoin(h.model);
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'jn-ok22', state: 'joined', recording_id: 'rec-22' });
    assert.equal((await pRetryOk)?.recordingId, 'rec-22');
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [], futureIso(14));

    // Typed retry stays independent of calendar freshness
    const pTypedFail = bm.joinByInput(h.model, 'https://zoom.us/j/2222');
    h.take('/api/v1/meetings/join').resolve({ provider: 'zoom', state: 'failed', retryable: true });
    await pTypedFail;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    assert.equal(bm.canRetryLastJoin(), true);
    const pTypedRetry = bm.retryLastJoin(h.model);
    h.take('/api/v1/meetings/join').resolve({ provider: 'zoom', join_id: 'jn-t22', state: 'joined' });
    assert.equal((await pTypedRetry)?.joinId, 'jn-t22');
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P1-2: order-independent 3-booking joined ID selection and no downgrade from contradictory detail GET', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-ord', title: 'Order Test', start: s1, end: futureIso(3) };
    const bkWait = { id: 'bk-w', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-ord', start: s1, join_id: 'J1', join_state: 'waiting' } };
    const bkJoinNoId = { id: 'bk-jn', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-ord', start: s1, join_state: 'joined' } };
    const bkJoinJ2 = { id: 'bk-j2', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-ord', start: s1, join_id: 'J2', join_state: 'joined' } };
    const perms = [
      [bkWait, bkJoinNoId, bkJoinJ2],
      [bkJoinNoId, bkWait, bkJoinJ2],
      [bkJoinJ2, bkWait, bkJoinNoId]
    ];
    for (const bookingsList of perms) {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-ord');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
      await pAmb;
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: bookingsList });
      await flushMicrotasks();
      const detailCall = h.take('/api/v1/meetings/joins/J2');
      detailCall.resolve({ join_id: 'J2', provider: 'feishu', state: 'joined', recording_id: 'rec-j2' });
      await flushMicrotasks();
      assert.equal(bm.activeJoin?.joinId, 'J2');
      assert.equal(bm.activeJoin?.recordingId, 'rec-j2');
      assert.equal(bm.joinReconcileRequired, false);
      assert.equal(h.queue.length, 0);
    }

    // Split snapshot: /upcoming says joined, /bookings supplies waiting J1; contradictory detail response never downgrades joined
    for (const badState of ['waiting', 'failed', 'cancelled']) {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-ord');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
      await pAmb;
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'joined' }], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkWait] });
      await flushMicrotasks();
      assert.equal(bm.joinReconcileRequired, false);
      assert.equal(bm.events[0].joinState, 'joined');
      assert.equal(bm.bookings[0].next?.joinState, 'waiting');
      h.take('/api/v1/meetings/joins/J1').resolve({ join_id: 'J1', provider: 'feishu', state: badState });
      await flushMicrotasks();
      assert.equal(bm.events[0].joinState, 'joined');
      assert.equal(bm.activeJoin, null);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-ord'), false);
      assert.equal(h.queue.length, 0);
    }
  });

  await t.test('Astra P2-1 & P2-2: /bookings independently resolves cancel/skip_rule during /upcoming outage; joined detail retries after transient 503', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const bkDel = { id: 'bk-del', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' };
    const bkRule = { id: 'bk-rule', provider: 'feishu', repeat: 'once', source: 'rule', rule: 'organizer', created_at: '2026-12-18T00:00:00Z' };
    const bkSer = { id: 'bk-ser', provider: 'feishu', repeat: 'series', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-s', start: futureIso(2) } };
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkDel, bkRule, bkSer], futureIso(14));
    await pInit;

    // Confirmed cancel absence during /upcoming 503 releases reconcileRequired while preserving calendar error
    const pAmbDel = bm.cancelBooking(h.model, 'bk-del', 'once');
    h.take('/api/v1/meetings/bookings/bk-del?repeat=once').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbDel;
    assert.equal(bm.reconcileRequired, true);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkRule, bkSer] });
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.canMutateBookings(), true);
    assert.equal(bm.upcomingSnapshotCurrent, false);
    assert.equal(bm.lastErrorCode, 'unavailable');

    // skip_series releases global barrier with booking_unconfirmed once valid /bookings commits during /upcoming 503 (Astra P2-3)
    const pAmbSer = bm.skipBookingOccurrence(h.model, 'bk-ser', 'E-s');
    h.take('/api/v1/meetings/bookings/bk-ser/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbSer;
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkRule, { ...bkSer, next: undefined }] });
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');
    const pSerRecover = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkRule, { ...bkSer, next: undefined }], futureIso(14));
    await pSerRecover;
    assert.equal(bm.reconcileRequired, false);

    // P2-2: transient 503 on joined detail GET installs minimal joined view & retries on next explicit refresh
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-hyd', title: 'Hydrate', start: s1, end: futureIso(3) };
    const bkJoin = { id: 'bk-hyd', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-hyd', start: s1, join_id: 'jn-hyd', join_state: 'joined' } };
    const pSeed = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pSeed;
    const pAmbJ = bm.joinOccurrence(h.model, 'feishu', 'E-hyd');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbJ;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJoin] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/jn-hyd').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.activeJoin?.state, 'joined');
    assert.equal(bm.activeJoin?.joinId, 'jn-hyd');
    assert.equal(bm.activeJoin?.recordingId, '');
    // Next explicit refresh retries detail hydration and populates recordingId
    const pHydRetry = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'joined' }], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJoin] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/jn-hyd').resolve({ join_id: 'jn-hyd', provider: 'feishu', state: 'joined', recording_id: 'rec-hyd' });
    await pHydRetry;
    assert.equal(bm.activeJoin?.recordingId, 'rec-hyd');
    assert.equal(h.queue.length, 0);
  });

  await t.test('Astra P2-3, P2-4, P2-5, Nit-2 & Opus P2-3: page-2 revisit coverage, booking association conflict/canBookOccurrence, skip_limit_reached, index cache reuse, and Swarm error clear', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const p1Until = futureIso(14);
    const p2Start = futureIso(20);
    const p2End = futureIso(21);
    const p2Until = futureIso(28);
    const evP2 = { provider: 'feishu', event_id: 'E-p2', title: 'Page 2', start: p2Start, end: p2End, repeating: false };

    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    await pInit;
    const pMore = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evP2], until: p2Until
    });
    await pMore;

    // P2-3: Ambiguous join on page-2 event triggers revisit GET on page-2 cursor; 300-event cap holds barrier; clean covered revisit releases
    const pAmbP2 = bm.joinOccurrence(h.model, 'feishu', 'E-p2');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbP2;
    const revisitPath = '/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    const rev1 = h.take(revisitPath);
    rev1.reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    // R32 Astra P1-1: bounded days=1 start revisit runs after non-covering prior revisit
    h.take('/api/v1/meetings/upcoming?days=1&from=' + encodeURIComponent(p2Start)).reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, true);

    const pExpCap = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    const cappedEvents = Array.from({ length: 300 }, (_, i) => ({
      provider: 'feishu', event_id: 'cap-' + i, title: 'C', start: p2Start, end: p2End
    }));
    h.take(revisitPath).resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: cappedEvents, until: p2Until });
    await flushMicrotasks();
    // Bounded narrower 1-day revisit also fires on saturated 300-event page (Astra P1-2)
    h.take('/api/v1/meetings/upcoming?days=1&from=' + encodeURIComponent(p2Start)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: cappedEvents, until: futureIso(21)
    });
    await pExpCap;
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.joinReconcileCalendarSaturated, true);
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), true);

    const pExpRel = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    h.take(revisitPath).resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evP2], until: p2Until });
    await pExpRel;
    assert.equal(bm.joinReconcileRequired, false);

    // P2-4: Split snapshot where ev.bookingId==='' but bookings has matching next.eventId => reconcile & canBookOccurrence=false
    const bkConflict = { id: 'bk-conf', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-p2', start: p2Start } };
    const pSplitBk = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evP2], [bkConflict], p2Until);
    await pSplitBk;
    assert.equal(bookings.resolveUpcomingOccurrenceAction(bm.events[0], bm.bookingsByIdMap(), true, true, false, bm.bookingsByOccurrenceMap()).kind, 'reconcile');
    assert.equal(bookings.resolveUpcomingBookingActionKind(bm.events[0], bm.bookings, true, true, false), 'reconcile');
    assert.equal(bm.canBookOccurrence('feishu', 'E-p2', 'once'), false);
    assert.equal(bm.canBookOccurrence('feishu', 'E-p2', 'series'), false);
    assert.equal(await bm.bookOccurrence(h.model, 'feishu', 'E-p2', 'once'), null);
    assert.equal(h.queue.length, 0);

    // Nit-2: cached Map reuse until collection ref changes
    const occMap1 = bm.bookingsByOccurrenceMap();
    const occMap2 = bm.bookingsByOccurrenceMap();
    const evMap1 = bm.eventsByOccurrenceMap();
    const evMap2 = bm.eventsByOccurrenceMap();
    assert.equal(occMap1, occMap2);
    assert.equal(evMap1, evMap2);

    // P2-5: limit_reached on skip maps to skip_limit_reached across all 4 locales; bookTyped keeps limit_reached
    const pBookLim = bm.bookTyped(h.model, 'https://meet.example.com/lim22', futureIso(3));
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(409, 'limit_reached', false, false, ''));
    assert.equal(await pBookLim, null);
    assert.equal(bm.lastErrorCode, 'limit_reached');
    const pSkipLim = bm.skipBookingOccurrence(h.model, 'bk-conf', 'E-p2');
    h.take('/api/v1/meetings/bookings/bk-conf/skip').reject(new HttpFailure(409, 'limit_reached', false, false, ''));
    assert.equal(await pSkipLim, null);
    assert.equal(bm.lastErrorCode, 'skip_limit_reached');
    assert.equal(bookings.meetingsErrorStringKey('skip_limit_reached'), 'meetings_err_skip_limit_reached');
    assert.equal(bookings.meetingsErrorStringKey('limit_reached'), 'meetings_err_limit_reached');
    for (const loc of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
      const cat = JSON.parse(readFileSync(resolve(resRoot, loc + '/element/wave60_meetings_swarm.json'), 'utf8'));
      const val = cat.string.find((s) => s.name === 'meetings_err_skip_limit_reached')?.value || '';
      assert.ok(val.length > 0, `missing meetings_err_skip_limit_reached in ${loc}`);
      assert.equal(/cancel another|取消其他预约|他の予約をキャンセル/i.test(val), false, `wrong advice in ${loc}`);
    }

    // Opus P2-3: SwarmBoardModel clears both errorCode and errorText on success
    const sm = new SwarmBoardModel();
    const sCalls = [];
    const smModel = {
      connected: true, demo: false, connectionGeneration: () => 1, scope: () => 'sw22',
      owns: (g, s) => g === 1 && s === 'sw22',
      repo: () => ({ call: (path) => { const d = deferred(); sCalls.push({ path, ...d }); return d.promise; } })
    };
    const pSErr = sm.refreshBoard(smModel, { mid: 'm', sid: 's' });
    sCalls.shift().reject(new HttpFailure(500, 'unavailable', false, false, 'server exploded'));
    await pSErr;
    assert.equal(sm.errorCode, 'swarm_load_failed');
    assert.equal(sm.errorText, 'server exploded');
    const pSOk = sm.refreshBoard(smModel, { mid: 'm', sid: 's' });
    sCalls.shift().resolve({ present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 1, swarm: { swarm_id: 'sw-22', title: 'OK' }, messages: [{ seq: 1, agent: 'w', text: 'ok' }] });
    await pSOk;
    assert.equal(sm.errorCode, '');
    assert.equal(sm.errorText, '');
  });
});

test('Part A16 (R23): Regressions for Astra R22 P1-1..P1-2, P2-1..P2-4, and Nit-1', async (t) => {
  await t.test('Astra P1-1: affirmative join evidence invalidates lastJoinTarget across /bookings failures and later-page disappearance', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-p1a', title: 'Retry Guard', start: s1, end: futureIso(3) };

    // Case 1: failed -> affirmative booking requested join_id -> /bookings 503 -> retry stays blocked (0 POSTs)
    const pInit1 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit1;
    const pFail1 = bm.joinOccurrence(h.model, 'feishu', 'E-p1a');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
    await pFail1;
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [ev],
      [{ id: 'bk-p1a', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-p1a', start: s1, join_id: 'jn-p1a' } }],
      futureIso(14)
    );
    assert.equal(bm.canRetryLastJoin(), false);
    const pBkFail = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await pBkFail;
    assert.equal(bm.bookingsSnapshotCurrent, false);
    assert.equal(bm.upcomingSnapshotCurrent, false);
    assert.equal(bm.canRetryLastJoin(), false);
    assert.equal(await bm.retryLastJoin(h.model, '9999'), null);
    assert.equal(h.queue.length, 0);

    // Case 2: failed on later page -> affirmative waiting on later page -> page-1 refresh omits occurrence -> retry stays blocked
    const p1Until = futureIso(14);
    const p2Until = futureIso(28);
    const evP2 = { provider: 'feishu', event_id: 'E-p2w', title: 'P2 Wait', start: futureIso(20), end: futureIso(21) };
    const pInit2 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    await pInit2;
    const pLoad2 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evP2], until: p2Until
    });
    await pLoad2;
    const pFail2 = bm.joinOccurrence(h.model, 'feishu', 'E-p2w');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', state: 'failed', retryable: true });
    await pFail2;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    const pLoad2Again = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }],
      events: [{ ...evP2, join_state: 'waiting' }],
      until: p2Until
    });
    await pLoad2Again;
    assert.equal(bm.canRetryLastJoin(), false);
    const pP1 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    await pP1;
    assert.equal(bm.canRetryLastJoin(), false);
    assert.equal(await bm.retryLastJoin(h.model), null);
    assert.equal(h.queue.length, 0);

    // Case 3: failed with no affirmative evidence ever seen -> /upcoming 503 outage still permits retry
    const pInit3 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], p1Until);
    await pInit3;
    const pFail3 = bm.joinOccurrence(h.model, 'feishu', 'E-p1a');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', state: 'failed', retryable: true });
    await pFail3;
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    assert.equal(bm.canRetryLastJoin(), true);
  });

  await t.test('Astra P1-2 & P2-2: pollActiveJoin rejects downgrades of joined state; shared detail fence prevents losing recordingId; contradictory joined detail keeps minimal view', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-j23', title: 'Sync 23', start: s1, end: futureIso(3) };
    const bkJ = { id: 'bk-j23', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-j23', start: s1, join_id: 'jn-23', join_state: 'joined' } };

    // Minimal joined view -> manual poll returning waiting or failed is rejected; joined+recordingId enriches
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-j23');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmb;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/jn-23').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.state, 'joined');
    assert.equal(bm.activeJoin?.recordingId, '');

    for (const badState of ['waiting']) {
      const pBad = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/jn-23').resolve({ join_id: 'jn-23', provider: 'feishu', state: badState });
      const res = await pBad;
      assert.equal(res?.state, 'joined');
      assert.equal(bm.activeJoin?.state, 'joined');
      assert.equal(bm.events[0].joinState, 'joined');
    }

    // P2-2 Order A: manual poll returns R1 first, older hydration GET returns '' second -> R1 preserved
    const pHyd = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'joined' }], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
    await flushMicrotasks();
    const hydCall = h.take('/api/v1/meetings/joins/jn-23');
    const pPollR1 = bm.pollActiveJoin(h.model);
    const pollCall = h.take('/api/v1/meetings/joins/jn-23');
    pollCall.resolve({ join_id: 'jn-23', provider: 'feishu', state: 'joined', recording_id: 'R1' });
    assert.equal((await pPollR1)?.recordingId, 'R1');
    hydCall.resolve({ join_id: 'jn-23', provider: 'feishu', state: 'joined', recording_id: '' });
    await pHyd;
    assert.equal(bm.activeJoin?.recordingId, 'R1');

    // Contradictory detail GET when joinIdMatchesState preserves minimal joined view and keeps recovery alive
    const h2 = createMeetingsHarness();
    const bm2 = new MeetingsBookingModel();
    const pInit2 = bm2.refresh(h2.model);
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit2;
    const pAmb2 = bm2.joinOccurrence(h2.model, 'feishu', 'E-j23');
    h2.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmb2;
    h2.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h2.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
    await flushMicrotasks();
    h2.take('/api/v1/meetings/joins/jn-23').resolve({ join_id: 'jn-23', provider: 'feishu', state: 'waiting' });
    await flushMicrotasks();
    assert.equal(bm2.activeJoin?.state, 'joined');
    assert.equal(bm2.activeJoin?.joinId, 'jn-23');
    const pRetryHyd = bm2.refresh(h2.model);
    h2.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'joined' }], until: futureIso(14) });
    await flushMicrotasks();
    h2.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
    await flushMicrotasks();
    h2.take('/api/v1/meetings/joins/jn-23').resolve({ join_id: 'jn-23', provider: 'feishu', state: 'joined', recording_id: 'R2' });
    await pRetryHyd;
    assert.equal(bm2.activeJoin?.recordingId, 'R2');

    // Direct joined response -> contradictory poll is rejected
    const evDirect = { provider: 'feishu', event_id: 'E-j23d', title: 'Direct 23', start: s1, end: futureIso(3) };
    const pSeedDirect = bm2.refresh(h2.model);
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evDirect], [], futureIso(14));
    await pSeedDirect;
    const pDirect = bm2.joinOccurrence(h2.model, 'feishu', 'E-j23d');
    h2.take('/api/v1/meetings/join').resolve({ join_id: 'jn-direct', provider: 'feishu', state: 'joined' });
    await pDirect;
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...evDirect, join_state: 'joined' }], [], futureIso(14));
    const pBadDirectPoll = bm2.pollActiveJoin(h2.model);
    h2.take('/api/v1/meetings/joins/jn-direct').resolve({ join_id: 'jn-direct', provider: 'feishu', state: 'waiting' });
    assert.equal((await pBadDirectPoll)?.state, 'joined');
    assert.equal(bm2.activeJoin?.state, 'joined');
    assert.equal(h2.queue.length, 0);
  });

  await t.test('Astra P2-1, P2-3, P2-4 & Nit-1: tentative requested revisit, rendered freshness guards, independent joinUnconfirmedNotice, and safe active-join label', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const p1Until = futureIso(14);
    const p2Start = futureIso(20);
    const p2End = futureIso(21);
    const p2Until = futureIso(28);
    const evP2 = { provider: 'feishu', event_id: 'E-rev23', title: 'Board Review', start: p2Start, end: p2End, repeating: false };
    const bkReq = { id: 'bk-req23', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-rev23', start: p2Start, join_id: 'jn-404' } };

    // P2-1: tentative requested match on page-2 still triggers page-2 revisit; detail 404 releases once covered
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    await pInit;
    const pMore = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evP2], until: p2Until
    });
    await pMore;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-rev23');
    assert.equal(bm.activeJoinLabel, '');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmb;
    const revisitPath = '/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkReq] });
    await flushMicrotasks();
    h.take(revisitPath).resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evP2], until: p2Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/jn-404').reject(new HttpFailure(404, 'not_found', false, false, ''));
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, true, 'auto-refresh does not release on 404');
    // Explicit refresh revisits page-2, sees stronger joined state on page-2 -> clears barrier and sets active label
    const bkJoinedOk = { ...bkReq, next: { ...bkReq.next, join_id: 'jn-p2-ok' } };
    const pExp = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJoinedOk] });
    await flushMicrotasks();
    h.take(revisitPath).resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...evP2, join_state: 'joined' }], until: p2Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/jn-p2-ok').resolve({ join_id: 'jn-p2-ok', provider: 'feishu', state: 'joined', recording_id: 'rec-p2' });
    await pExp;
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.activeJoin?.recordingId, 'rec-p2');

    // P2-3: cancelRenderedBooking & skipRenderedBooking reject stale snapshots / loading / stale ruleBookingsCurrent
    const bkTyped = { id: 'bk-t23', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z' };
    const bkRule = { id: 'bk-r23', provider: 'feishu', repeat: 'once', source: 'rule', rule: 'organizer', created_at: '2026-12-18T00:00:00Z' };
    const pBkInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkTyped, bkRule], p1Until);
    await pBkInit;
    bm.markBookingsStale();
    assert.equal(await bm.cancelRenderedBooking(h.model, 'bk-r23', 'once', 'feishu'), false);
    assert.equal(await bm.skipRenderedBooking(h.model, 'bk-r23', 'once', 'rule', '', 'feishu'), null);
    assert.equal(h.queue.length, 0);
    const pBkFail = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await pBkFail;
    assert.equal(bm.bookingsSnapshotCurrent, false);
    assert.equal(await bm.cancelRenderedBooking(h.model, 'bk-t23', 'once', 'feishu'), false);
    assert.equal(await bm.skipRenderedBooking(h.model, 'bk-r23', 'once', 'rule', '', 'feishu'), null);
    assert.equal(h.queue.length, 0);
    // Calendar-only outage still allows standalone typed booking cancel
    const pUpFail = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(502, 'calendar_failed', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkTyped, bkRule] });
    await pUpFail;
    assert.equal(bm.bookingsSnapshotCurrent, true);
    assert.equal(bm.upcomingSnapshotCurrent, false);
    const pCancelTyped = bm.cancelRenderedBooking(h.model, 'bk-t23', 'once', 'feishu');
    h.take('/api/v1/meetings/bookings/bk-t23?repeat=once').resolve({ bookings: [bkRule] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(502, 'calendar_failed', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkRule] });
    assert.equal(await pCancelTyped, true);

    // P2-4: ambiguous typed join -> explicit refresh with calendar_failed releases barrier BUT keeps joinUnconfirmedNotice=true
    const pAmbTyped = bm.joinByInput(h.model, 'https://zoom.us/j/secret?pwd=xyz');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbTyped;
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.joinUnconfirmedNotice, true);
    assert.equal(bm.activeJoinLabel, '');
    const pExpTyped = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(502, 'calendar_failed', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkRule] });
    await pExpTyped;
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'calendar_failed');
    assert.equal(bm.joinUnconfirmedNotice, true);

    // Clean explicit refresh clears joinUnconfirmedNotice
    const pClean = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkRule], p1Until);
    await pClean;
    assert.equal(bm.joinUnconfirmedNotice, false);

    // Nit-1: safe label sanitizes URLs & private titles; typed fallback exists in all 4 locales; UI IDs wired
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Q4 Planning', '', false), 'Q4 Planning');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('https://zoom.us/j/123?pwd=abc', 'Safe Name', false), 'Safe Name');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Secret Board', '', true), '');
    const pPriv = bm.refresh(h.model);
    await h.drainRefresh(
      [{ provider: 'feishu', calendar: 'ready' }],
      [{ provider: 'feishu', event_id: 'E-priv', title: 'Hidden Title', start: p2Start, end: p2End, private: true }],
      [],
      p2Until
    );
    await pPriv;
    const pJoinPriv = bm.joinOccurrence(h.model, 'feishu', 'E-priv');
    h.take('/api/v1/meetings/join').resolve({ join_id: 'jn-priv', provider: 'feishu', state: 'waiting' });
    await pJoinPriv;
    assert.equal(bm.activeJoinPrivate, true);
    assert.equal(bm.activeJoinLabel, '');
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p2Until);

    for (const loc of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
      const cat = JSON.parse(readFileSync(resolve(resRoot, loc + '/element/wave60_meetings_swarm.json'), 'utf8'));
      assert.ok((cat.string.find((s) => s.name === 'meetings_join_typed_fallback_label')?.value || '').length > 0);
    }
    const kwSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/components/KnowledgeWorkspacePage.ets'), 'utf8');
    assert.match(kwSrc, /meetings\.join\.active_label/);
    assert.match(kwSrc, /meetings\.join\.unconfirmed_notice/);
  });
});

test('Part A17 (R24): Regressions for Astra R23 P1-1..P1-3, P2-1..P2-4, Nit-1 and Opus R23 P1-1..P1-2, P2-1..P2-4, Nits 1-5', async (t) => {
  await t.test('Astra P1-1: valid /upcoming affirmative join invalidates retry target even if /bookings fails or is malformed; unready provider ignored', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-up1', title: 'Upcoming Guard', start: s1, end: futureIso(3) };

    // Case 1: failed (passcode) -> /upcoming says joined -> /bookings rejects 503 -> retry blocked (0 POSTs)
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pFail = bm.joinOccurrence(h.model, 'feishu', 'E-up1');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
      await pFail;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      assert.equal(bm.hasRetryTarget(), true);
      assert.equal(bm.canRetryLastJoin(), true);
      const revBefore = bm.retryTargetRevision;
      const pRef = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }],
        events: [{ ...ev, join_state: 'joined' }],
        until: futureIso(14)
      });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await pRef;
      assert.equal(bm.bookingsSnapshotCurrent, false);
      assert.equal(bm.upcomingSnapshotCurrent, false);
      assert.equal(bm.hasRetryTarget(), false);
      assert.equal(bm.canRetryLastJoin(), false);
      // R31 Astra P1-3: ID-less failed retry target stays dormant (not permanently erased) while only ID-less evidence exists.
      assert.equal(bm.retryTargetRevision, revBefore);
      assert.equal(await bm.retryLastJoin(h.model, '1234'), null);
      assert.equal(h.queue.length, 0);
    }

    // Case 2: failed -> /upcoming says waiting -> /bookings malformed -> subsequent outage -> retry stays blocked (0 POSTs)
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pFail = bm.joinOccurrence(h.model, 'feishu', 'E-up1');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
      await pFail;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      const pRef = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }],
        events: [{ ...ev, join_state: 'waiting' }],
        until: futureIso(14)
      });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: 'malformed' });
      await pRef;
      assert.equal(bm.hasRetryTarget(), false);
      assert.equal(bm.canRetryLastJoin(), false);
      const pOutage = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
      await pOutage;
      assert.equal(bm.canRetryLastJoin(), false);
      assert.equal(await bm.retryLastJoin(h.model, '5678'), null);
      assert.equal(h.queue.length, 0);
    }

    // Case 3: unready provider event in /upcoming does NOT invalidate retry target
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pFail = bm.joinOccurrence(h.model, 'feishu', 'E-up1');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
      await pFail;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      const pRef = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({
        providers: [{ provider: 'feishu', calendar: 'unavailable' }],
        events: [{ ...ev, join_state: 'joined' }],
        until: futureIso(14)
      });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await pRef;
      assert.equal(bm.hasRetryTarget(), true);
      assert.equal(bm.canRetryLastJoin(), true);
    }
  });

  await t.test('Opus P1-2: stale in-flight refresh and loadMoreUpcoming snapshots never drop passcode retry target after waiting->failed', async () => {
    const s1 = futureIso(2);
    const p1Until = futureIso(14);
    const p2Until = futureIso(28);
    const ev = { provider: 'feishu', event_id: 'E-op12', title: 'Stale Snap', start: s1, end: futureIso(3) };

    // Case 1: refresh() starts while waiting -> poll transitions waiting->failed(passcode) -> stale /upcoming lands with waiting (no supersession)
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], p1Until);
      await pInit;
      const pWait = bm.joinOccurrence(h.model, 'feishu', 'E-op12');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'jn-op12', state: 'waiting' });
      await pWait;
      const staleUp = h.take('/api/v1/meetings/upcoming');
      const pPollFail = bm.pollActiveJoin(h.model);
      const pollCall = h.take('/api/v1/meetings/joins/jn-op12');
      // Resolve stale refresh from waiting phase after poll transitions to failed(passcode)
      pollCall.resolve({
        provider: 'feishu', join_id: 'jn-op12', state: 'failed', action: 'passcode', retryable: true
      });
      await pPollFail;
      assert.equal(bm.activeJoin?.state, 'failed');
      assert.equal(bm.hasRetryTarget(), true);
      // Earlier refresh lands with stale waiting state -> ignored without clearing retry target
      staleUp.resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'waiting' }], until: p1Until });
      await flushMicrotasks();
      assert.equal(bm.hasRetryTarget(), true);
      // Fresh refresh kicked by poll stateChanged fails on /bookings -> retry target still intact
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'failed' }], until: p1Until });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
      assert.equal(bm.hasRetryTarget(), true);
      assert.equal(bm.canRetryLastJoin(), true);
      const pRetry = bm.retryLastJoin(h.model, '4321');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'jn-op12-ok', state: 'joined' });
      assert.equal((await pRetry)?.joinId, 'jn-op12-ok');
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [], p1Until);
      assert.equal(h.queue.length, 0);
    }

    // Case 2: direct non-suspended loadMoreUpcoming starts while waiting -> poll changes waiting->failed -> stale page lands with waiting
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], p1Until);
      await pInit;
      const pWait = bm.joinOccurrence(h.model, 'feishu', 'E-op12');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'jn-lm13', state: 'waiting' });
      await pWait;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], p1Until);
      const pMore = bm.loadMoreUpcoming(h.model);
      const moreCall = h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until));
      const pPollFail = bm.pollActiveJoin(h.model);
      const pollCall = h.take('/api/v1/meetings/joins/jn-lm13');
      // Drop events only after starting loadMore so poll stateChanged does not supersede loadMore with refresh()
      bm.events = [];
      pollCall.resolve({ provider: 'feishu', join_id: 'jn-lm13', state: 'failed', action: 'passcode', retryable: true });
      await pPollFail;
      assert.equal(bm.activeJoin?.state, 'failed');
      moreCall.resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'waiting' }], until: p2Until });
      await pMore;
      const staleAfterMoreUp = h.take('/api/v1/meetings/upcoming');
      assert.equal(bm.hasRetryTarget(), true);
      assert.equal(bm.canRetryLastJoin(), true);
      const pRetry = bm.retryLastJoin(h.model, '7777');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'jn-lm13-ok', state: 'joined' });
      assert.equal((await pRetry)?.joinId, 'jn-lm13-ok');
      staleAfterMoreUp.resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
      await flushMicrotasks();
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [], p1Until);
      assert.equal(h.queue.length, 0);
    }
  });

  await t.test('Astra P1-2: same-ID /bookings joined confirmation promotes waiting activeJoin and fences delayed waiting poll', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-prom', title: 'Promote Test', start: s1, end: futureIso(3) };
    const bkWait = {
      id: 'bk-prom', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E-prom', start: s1, join_id: 'J-prom', join_state: 'waiting' }
    };
    const bkJoin = {
      ...bkWait,
      next: { event_id: 'E-prom', start: s1, join_id: 'J-prom', join_state: 'joined' }
    };
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pWait = bm.joinOccurrence(h.model, 'feishu', 'E-prom');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-prom', state: 'waiting' });
    await pWait;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkWait], futureIso(14));

    // Start delayed waiting poll P1
    const pDelayedPoll = bm.pollActiveJoin(h.model);
    const delayedPollCall = h.take('/api/v1/meetings/joins/J-prom');

    // Ordinary refresh sees same-ID J-prom as joined in /bookings -> promotes activeJoin & clears retry target
    const pProm = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJoin] });
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.state, 'joined');
    assert.equal(bm.hasRetryTarget(), false);
    assert.equal(bm.canRetryLastJoin(), false);
    assert.equal(bm.events[0].joinState, 'joined');
    const hydCall = h.take('/api/v1/meetings/joins/J-prom');

    // Delayed poll P1 returns failed/passcode -> MUST be rejected (fenced by activeJoinConfirmedSeq)
    delayedPollCall.resolve({ provider: 'feishu', join_id: 'J-prom', state: 'failed', action: 'passcode', retryable: true });
    await pDelayedPoll;
    assert.equal(bm.activeJoin?.state, 'joined');
    assert.equal(bm.events[0].joinState, 'joined');
    assert.equal(bm.bookings[0].next?.joinState, 'joined');
    assert.equal(bm.hasRetryTarget(), false);

    // Hydration completes cleanly with recording_id
    hydCall.resolve({ provider: 'feishu', join_id: 'J-prom', state: 'joined', recording_id: 'rec-prom' });
    await pProm;
    assert.equal(bm.activeJoin?.state, 'joined');
    assert.equal(bm.activeJoin?.recordingId, 'rec-prom');
    assert.equal(h.queue.length, 0);
  });

  await t.test('Opus P1-1: ordering-based joined transitions accept later cancelled/failed polls and final non-joined hydration while rejecting pre-confirmation lag', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-op11', title: 'Transition Test', start: s1, end: futureIso(3) };

    // Case 1: confirmed joined -> LATER poll returns cancelled -> applies and updates events/bookings
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const bkJ = {
        id: 'bk-11a', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
        next: { event_id: 'E-op11', start: s1, join_id: 'J-11a', join_state: 'joined' }
      };
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-op11');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-11a', state: 'joined' });
      await pJoin;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [bkJ], futureIso(14));
      const pCancelPoll = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-11a').resolve({ provider: 'feishu', join_id: 'J-11a', state: 'cancelled' });
      const res = await pCancelPoll;
      assert.equal(res?.state, 'cancelled');
      assert.equal(bm.activeJoin?.state, 'cancelled');
      assert.equal(bm.events[0].joinState, 'cancelled');
      assert.equal(bm.bookings[0].next?.joinState, 'cancelled');
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'cancelled' }], [], futureIso(14));
      assert.equal(h.queue.length, 0);
    }

    // Case 2: confirmed joined -> LATER poll returns failed -> applies
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-op11');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-11b', state: 'joined' });
      await pJoin;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [], futureIso(14));
      const pFailPoll = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-11b').resolve({ provider: 'feishu', join_id: 'J-11b', state: 'failed', reason: 'left' });
      const res = await pFailPoll;
      assert.equal(res?.state, 'failed');
      assert.equal(bm.activeJoin?.state, 'failed');
      assert.equal(bm.events[0].joinState, 'failed');
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'failed' }], [], futureIso(14));
    }

    // Case 3: hydrateJoinedDetail with joinIdMatchesState=true receives newer authoritative cancelled -> applies & clears pendingJoinedDetail (no loop)
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const bkJ = {
        id: 'bk-11c', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
        next: { event_id: 'E-op11', start: s1, join_id: 'J-11c', join_state: 'joined' }
      };
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-op11');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
      await pAmb;
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/joins/J-11c').resolve({ provider: 'feishu', join_id: 'J-11c', state: 'cancelled' });
      await flushMicrotasks();
      assert.equal(bm.activeJoin?.state, 'cancelled');
      assert.equal(bm.joinReconcileRequired, false);
      // Subsequent explicit refresh must NOT re-issue detail GET (pendingJoinedDetail cleared)
      const pAfter = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pAfter;
      assert.equal(h.queue.length, 0);
    }
  });

  await t.test('Astra P1-3 & Opus P2-1: strict joinDetailSerial fencing across poll and hydration (both orders, stale 404/503/conflicting recordingId, enrichment fill, cross-attempt)', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-fence', title: 'Fence Test', start: s1, end: futureIso(3) };
    const bkJ = {
      id: 'bk-f', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E-fence', start: s1, join_id: 'J-f', join_state: 'joined' }
    };

    const seedMinimalJoined = async () => {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-fence');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
      await pAmb;
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/joins/J-f').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
      assert.equal(bm.activeJoin?.state, 'joined');
      assert.equal(bm.activeJoin?.recordingId, '');
      return { h, bm };
    };

    // Order A: poll A starts -> hydration B succeeds with R1 -> stale poll A fails with 404, 503, or conflicting R_OLD
    for (const staleOutcome of ['404', '503', 'conflict']) {
      const { h, bm } = await seedMinimalJoined();
      const pPollA = bm.pollActiveJoin(h.model);
      const pollACall = h.take('/api/v1/meetings/joins/J-f');
      const pHydB = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'joined' }], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
      await flushMicrotasks();
      const hydBCall = h.take('/api/v1/meetings/joins/J-f');
      hydBCall.resolve({ provider: 'feishu', join_id: 'J-f', state: 'joined', recording_id: 'R1' });
      await pHydB;
      assert.equal(bm.activeJoin?.recordingId, 'R1');

      if (staleOutcome === '404') {
        pollACall.reject(new HttpFailure(404, 'not_found', false, false, ''));
      } else if (staleOutcome === '503') {
        pollACall.reject(new HttpFailure(503, 'unavailable', false, false, ''));
      } else {
        pollACall.resolve({ provider: 'feishu', join_id: 'J-f', state: 'joined', recording_id: 'R_OLD' });
      }
      await pPollA;
      assert.equal(bm.activeJoin?.joinId, 'J-f', `Order A ${staleOutcome} must keep activeJoin`);
      assert.equal(bm.activeJoin?.recordingId, 'R1', `Order A ${staleOutcome} must keep R1`);
    }

    // Order B: hydration B starts -> poll A succeeds with R1 -> stale hydration B fails with 404/503/conflict
    for (const staleOutcome of ['404', '503', 'conflict']) {
      const { h, bm } = await seedMinimalJoined();
      const pHydB = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'joined' }], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
      await flushMicrotasks();
      const hydBCall = h.take('/api/v1/meetings/joins/J-f');
      const pPollA = bm.pollActiveJoin(h.model);
      const pollACall = h.take('/api/v1/meetings/joins/J-f');
      pollACall.resolve({ provider: 'feishu', join_id: 'J-f', state: 'joined', recording_id: 'R1' });
      await pPollA;
      assert.equal(bm.activeJoin?.recordingId, 'R1');

      if (staleOutcome === '404') {
        hydBCall.reject(new HttpFailure(404, 'not_found', false, false, ''));
      } else if (staleOutcome === '503') {
        hydBCall.reject(new HttpFailure(503, 'unavailable', false, false, ''));
      } else {
        hydBCall.resolve({ provider: 'feishu', join_id: 'J-f', state: 'joined', recording_id: 'R_OLD' });
      }
      await pHydB;
      assert.equal(bm.activeJoin?.recordingId, 'R1', `Order B ${staleOutcome} must keep R1`);
      // Verify pendingJoinedDetail was NOT restored by stale hydration failure
      const pCheck = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [bkJ], futureIso(14));
      await pCheck;
      assert.equal(h.queue.length, 0);
    }

    // Enrichment-only exception: older poll fills empty recordingId when newer response had ''
    {
      const { h, bm } = await seedMinimalJoined();
      const pPollA = bm.pollActiveJoin(h.model);
      const pollACall = h.take('/api/v1/meetings/joins/J-f');
      const pHydB = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'joined' }], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/joins/J-f').resolve({ provider: 'feishu', join_id: 'J-f', state: 'joined', recording_id: '' });
      await pHydB;
      assert.equal(bm.activeJoin?.recordingId, '');
      pollACall.resolve({ provider: 'feishu', join_id: 'J-f', state: 'joined', recording_id: 'R_FILL' });
      await pPollA;
      assert.equal(bm.activeJoin?.recordingId, 'R_FILL');
    }

    // Current authoritative 404/not_found still clears activeJoin; superseded 403/forbidden still hides
    {
      const { h, bm } = await seedMinimalJoined();
      const pPoll404 = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-f').reject(new HttpFailure(404, 'not_found', false, false, ''));
      assert.equal(await pPoll404, null);
      assert.equal(bm.activeJoin, null);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    }

    // Superseded poll 403/forbidden triggers global hide
    {
      const { h, bm } = await seedMinimalJoined();
      const pPoll403 = bm.pollActiveJoin(h.model);
      const call403 = h.take('/api/v1/meetings/joins/J-f');
      const pHyd = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'joined' }], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/joins/J-f').resolve({ provider: 'feishu', join_id: 'J-f', state: 'joined', recording_id: 'R2' });
      await pHyd;
      assert.equal(bm.activeJoin?.recordingId, 'R2');
      call403.reject(new HttpFailure(403, 'forbidden', false, false, ''));
      await pPoll403;
      assert.equal(bm.hiddenByError, true);
      assert.equal(bm.lastErrorCode, 'forbidden');
    }

    // Opus P2-1: stale hydration does not overwrite a newer submitJoin() attempt
    {
      const { h, bm } = await seedMinimalJoined();
      const pHydOld = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'joined' }], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
      await flushMicrotasks();
      const oldHydCall = h.take('/api/v1/meetings/joins/J-f');
      const pNewAttempt = bm.joinByInput(h.model, 'https://zoom.us/j/new-attempt');
      const newJoinCall = h.take('/api/v1/meetings/join');
      oldHydCall.resolve({ provider: 'feishu', join_id: 'J-f', state: 'joined', recording_id: 'R_STALE' });
      await pHydOld;
      assert.equal(bm.activeJoin, null);
      newJoinCall.resolve({ provider: 'zoom', join_id: 'J-new', state: 'waiting' });
      assert.equal((await pNewAttempt)?.joinId, 'J-new');
      assert.equal(bm.activeJoin?.joinId, 'J-new');
    }
  });

  await t.test('Astra P2-1..P2-3 & Opus P2-2, P2-4: deferred unconfirmed notice clear, error-lane preservation, retryTargetRevision, label isolation, and dismiss UI', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const evA = { provider: 'feishu', event_id: 'E-A', title: 'Standup', start: s1, end: futureIso(3) };

    // Astra P2-1: failed & superseded explicit refreshes preserve joinUnconfirmedNotice
    const pAmbTyped = bm.joinByInput(h.model, 'https://zoom.us/j/uncertain24');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbTyped;
    const pRel = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(502, 'calendar_failed', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await pRel;
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.joinUnconfirmedNotice, true);

    // Failed explicit refresh (/bookings 503) keeps notice
    const pExpFail = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
    await pExpFail;
    assert.equal(bm.joinUnconfirmedNotice, true);

    // Superseded explicit refresh keeps notice
    const pSup1 = bm.refresh(h.model);
    const sup1Up = h.take('/api/v1/meetings/upcoming');
    const pSup2 = bm.refresh(h.model);
    sup1Up.resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(14) });
    assert.equal(bm.joinUnconfirmedNotice, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    await pSup1;
    await pSup2;
    assert.equal(bm.joinUnconfirmedNotice, false, 'clean committed explicit refresh clears notice');

    // Opus P2-4: dismissJoinUnconfirmedNotice() clears notice
    const pAmb2 = bm.joinByInput(h.model, 'https://zoom.us/j/uncertain24b');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmb2;
    const pRel2 = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(502, 'calendar_failed', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await pRel2;
    assert.equal(bm.joinUnconfirmedNotice, true);
    bm.dismissJoinUnconfirmedNotice();
    assert.equal(bm.joinUnconfirmedNotice, false);

    // Astra P2-2: contradictory joined->waiting poll preserves booking limit_reached error
    const pSeed = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evA], [], futureIso(14));
    await pSeed;
    const pJoinA = bm.joinOccurrence(h.model, 'feishu', 'E-A');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-A', state: 'joined' });
    await pJoinA;
    assert.equal(bm.activeJoinLabel, 'Standup');
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...evA, join_state: 'joined' }], [], futureIso(14));
    const pBkErr = bm.bookTyped(h.model, 'https://meet.example.com/lim24', futureIso(3));
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(409, 'limit_reached', false, false, ''));
    await pBkErr;
    assert.equal(bm.lastErrorCode, 'limit_reached');
    const pContraPoll = bm.pollActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/J-A').resolve({ provider: 'feishu', join_id: 'J-A', state: 'waiting' });
    assert.equal((await pContraPoll)?.state, 'joined');
    assert.equal(bm.lastErrorCode, 'limit_reached');

    // Opus P2-2: recovering a DIFFERENT join B whose occurrence is absent must NOT inherit Standup label or privacy flag
    bm.activeJoinPrivate = true;
    const pAmbB = bm.joinOccurrence(h.model, 'feishu', 'E-B-missing');
    assert.equal(await pAmbB, null);
    bm.joinReconcileRequired = true;
    bm.pendingUncertainJoin = { provider: 'feishu', eventId: 'E-B-missing', start: s1, end: futureIso(3), pageFrom: '' };
    // Simulate activeJoin still holding meeting A while reconciling B (edge case)
    bm.activeJoin = { provider: 'feishu', joinId: 'J-A', state: 'joined', recordingId: '', reason: '', message: '', giveUpAt: '', retryable: false, action: 'none' };
    bm.activeJoinLabel = 'Standup';
    bm.activeJoinPrivate = true;
    const pRecB = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({
      bookings: [{ id: 'bk-b', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z', next: { event_id: 'E-B-missing', start: s1, join_id: 'J-B', join_state: 'waiting' } }]
    });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/J-B').resolve({ provider: 'feishu', join_id: 'J-B', state: 'waiting' });
    await pRecB;
    assert.equal(bm.activeJoin?.joinId, 'J-B');
    assert.equal(bm.activeJoinLabel, '');
    assert.equal(bm.activeJoinPrivate, false);

    // Source assertions for Astra P2-3 and Opus P2-4
    const kwSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/components/KnowledgeWorkspacePage.ets'), 'utf8');
    assert.match(kwSrc, /@Monitor\('meetingsBooking\.activeJoinAttemptId', 'meetingsBooking\.retryTargetRevision'\)/);
    assert.match(kwSrc, /join\.state === 'failed' && join\.action === 'passcode' && this\.meetingsBooking\.hasRetryTarget\(\)/);
    assert.match(kwSrc, /join\.state === 'failed' && join\.retryable && join\.action !== 'passcode' && this\.meetingsBooking\.hasRetryTarget\(\)/);
    assert.match(kwSrc, /meetings\.join\.unconfirmed_notice\.dismiss/);
    assert.match(kwSrc, /dismissJoinUnconfirmedNotice\(\)/);
  });

  await t.test('Astra P2-4 & Opus Nits 1-3, 5: Swarm safe-integer sequence validation, label "?" / emoji slicing, render key discriminator, and non-sticky error merge', async () => {
    // Swarm safe integer boundary tests
    const maxSafe = Number.MAX_SAFE_INTEGER;
    const validMax = swarm.parseAuthoritativeSwarmBoard({
      present: true,
      active: true, has_more: false, truncated: false, members: [],
      latest_seq: maxSafe,
      swarm: { swarm_id: 'sw-max' },
      messages: [{ seq: maxSafe, agent: 'w', text: 'edge' }]
    });
    assert.ok(validMax);
    assert.equal(validMax.latestSeq, maxSafe);
    assert.equal(swarm.swarmBoardPath({ mid: 'm', sid: 's' }, validMax.latestSeq), `/api/v1/sessions/m/s/swarm?since_seq=${maxSafe}`);

    for (const badLatest of [maxSafe + 2, 1.5, -1, Infinity, '5']) {
      assert.equal(
        swarm.parseAuthoritativeSwarmBoard({ present: true, active: true, latest_seq: badLatest, messages: [] }),
        null,
        `unsafe latest_seq=${String(badLatest)} must be rejected`
      );
    }
    for (const badMsgSeq of [maxSafe + 2, 2.25, -4, NaN, '9']) {
      assert.equal(
        swarm.parseAuthoritativeSwarmBoard({ present: true, active: true, latest_seq: 10, messages: [{ seq: badMsgSeq, agent: 'w', text: 'bad' }] }),
        null,
        `unsafe msg seq=${String(badMsgSeq)} must be rejected`
      );
    }

    // SwarmBoardModel rejects unsafe cursor without overwriting valid cache or converting incremental into tail mode
    const sm = new SwarmBoardModel();
    const sCalls = [];
    const smModel = {
      connected: true, demo: false, connectionGeneration: () => 1, scope: () => 'sw24',
      owns: (g, s) => g === 1 && s === 'sw24',
      repo: () => ({ call: (path) => { const d = deferred(); sCalls.push({ path, ...d }); return d.promise; } })
    };
    const pInit = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, false);
    sCalls.shift().resolve({ present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 42, swarm: { swarm_id: 'sw-24' }, messages: [{ seq: 42, agent: 'w', text: 'ok' }] });
    await pInit;
    assert.equal(sm.board?.latestSeq, 42);

    const pBad = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, true);
    const badReq = sCalls.shift();
    assert.match(badReq.path, /since_seq=42/);
    badReq.resolve({ present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: maxSafe + 2, swarm: { swarm_id: 'sw-24' }, messages: [] });
    await pBad;
    assert.equal(sm.errorCode, 'swarm_load_failed');
    assert.equal(sm.board?.latestSeq, 42);

    const pNext = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, true);
    const nextReq = sCalls.shift();
    assert.match(nextReq.path, /since_seq=42/, 'incremental cursor must remain intact after rejected unsafe snapshot');
    nextReq.resolve({ present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 43, swarm: { swarm_id: 'sw-24' }, messages: [{ seq: 43, agent: 'w', text: 'next' }] });
    await pNext;
    assert.equal(sm.errorCode, '');
    assert.equal(sm.board?.latestSeq, 43);

    // Opus Nit-1 & Nit-2: '?' in normal titles allowed; URL/host/query rejected; code-point slicing preserves emoji
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Can we sync?', '', false), 'Can we sync?');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('What about v2.0?', '', false), 'What about v2.0?');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('zoom.us/j/123?pwd=abc', 'Fallback', false), 'Fallback');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('meet.example.com?token=1', 'Fallback', false), 'Fallback');
    const emojiLabel = bookings.safeMeetingJoinDisplayLabel('😀'.repeat(125), '', false);
    assert.equal(Array.from(emojiLabel).length, 120);
    assert.equal(emojiLabel, '😀'.repeat(120));

    // Opus Nit-3: discriminator avoids collision between private and literal '__private__' or 'p:'
    const sampleJoin = { provider: 'feishu', joinId: 'j1', state: 'joined', recordingId: '', reason: '', message: '', giveUpAt: '', retryable: false, action: 'none' };
    assert.notEqual(
      bookings.meetingActiveJoinRenderKey(sampleJoin, 1, 'p:'),
      bookings.meetingActiveJoinRenderKey(sampleJoin, 1, 'l:__private__')
    );
    assert.notEqual(
      bookings.meetingActiveJoinRenderKey(sampleJoin, 1, 'p:'),
      bookings.meetingActiveJoinRenderKey(sampleJoin, 1, 'l:p:')
    );

    // Opus Nit-5: joined detail merge keeps recordingId monotonic while clearing stale message/reason
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-n5', title: 'Msg Clear', start: s1, end: futureIso(3) };
    const pInitM = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInitM;
    const pJM = bm.joinOccurrence(h.model, 'feishu', 'E-n5');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-n5', state: 'joined', recording_id: 'R-keep', message: 'Old notice', reason: 'lag' });
    await pJM;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [], futureIso(14));
    const pPollClear = bm.pollActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/J-n5').resolve({ provider: 'feishu', join_id: 'J-n5', state: 'joined', recording_id: '', message: '', reason: '' });
    await pPollClear;
    assert.equal(bm.activeJoin?.recordingId, 'R-keep');
    assert.equal(bm.activeJoin?.message, '');
    assert.equal(bm.activeJoin?.reason, '');
  });
});

test('Part A18 (R25): Regressions for Astra R24 P1-1..P1-3, P2-1..P2-5, Nits 1-2 and Opus R24 P2-1..P2-5, Nit-3', async (t) => {
  await t.test('Astra P1-1: early /upcoming affirmative join blocks BOTH retry and ordinary occurrence Join Now while /bookings is pending', async () => {
    const s1 = futureIso(2);
    const ev1 = { provider: 'feishu', event_id: 'E-dup1', title: 'Primary', start: s1, end: futureIso(3) };
    const ev2 = { provider: 'feishu', event_id: 'E-dup2', title: 'Unrelated', start: futureIso(4), end: futureIso(5) };

    for (const nextState of ['joined', 'waiting']) {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev1, ev2], [], futureIso(14));
      await pInit;
      const pFail = bm.joinOccurrence(h.model, 'feishu', 'E-dup1');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
      await pFail;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev1, ev2], [], futureIso(14));
      assert.equal(bm.canRetryLastJoin(), true);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-dup1'), true);

      const pRef = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }],
        events: [{ ...ev1, join_state: nextState }, ev2],
        until: futureIso(14)
      });
      await flushMicrotasks();
      const bookingsReq = h.take('/api/v1/meetings/bookings');
      // While /bookings is STILL pending: loading gates ALL ordinary occurrence joins, AND retry is blocked for E-dup1
      assert.equal(bm.canRetryLastJoin(), false, `${nextState} must block retry while /bookings pending`);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-dup1'), false, `${nextState} must block Join Now while /bookings pending`);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-dup2'), false, 'ordinary Join Now is gated while refresh loading');
      assert.equal(await bm.retryLastJoin(h.model, '1234'), null);
      assert.equal(await bm.joinOccurrence(h.model, 'feishu', 'E-dup1'), null);
      assert.equal(await bm.joinOccurrence(h.model, 'feishu', 'E-dup2'), null);
      assert.equal(h.queue.length, 0);

      // Finish refresh
      bookingsReq.resolve({ bookings: [] });
      await pRef;
      assert.equal(bm.canRetryLastJoin(), false);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-dup1'), false);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-dup2'), true, 'unrelated occurrence becomes joinable once refresh commits');
    }
  });

  await t.test('Astra P1-2: current joined -> failed reconstructs retry target identically across direct occurrence, booking-promoted, and typed joins; joined -> cancelled clears it', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-rf', title: 'Reconstruct', start: s1, end: futureIso(3) };

    // Case 1: direct occurrence joined -> failed(passcode) via pollActiveJoin()
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-rf');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-rf1', state: 'joined' });
      await pJoin;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [], futureIso(14));
      assert.equal(bm.hasRetryTarget(), false);

      const pPoll = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-rf1').resolve({ provider: 'feishu', join_id: 'J-rf1', state: 'failed', action: 'passcode', retryable: true });
      await pPoll;
      assert.equal(bm.activeJoin?.state, 'failed');
      assert.equal(bm.hasRetryTarget(), true);
      assert.equal(bm.canRetryLastJoin(), true);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'failed' }], [], futureIso(14));
      const pRetry = bm.retryLastJoin(h.model, '1234');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-rf1-ok', state: 'joined' });
      assert.equal((await pRetry)?.joinId, 'J-rf1-ok');
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [], futureIso(14));
    }

    // Case 2: booking-promoted waiting -> joined -> failed(retryable) via pollActiveJoin()
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const bkJoin = {
        id: 'bk-rf2', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
        next: { event_id: 'E-rf', start: s1, join_id: 'J-rf2', join_state: 'joined' }
      };
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pWait = bm.joinOccurrence(h.model, 'feishu', 'E-rf');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-rf2', state: 'waiting' });
      await pWait;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
      const pProm = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJoin] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/joins/J-rf2').resolve({ provider: 'feishu', join_id: 'J-rf2', state: 'joined' });
      await pProm;
      assert.equal(bm.activeJoin?.state, 'joined');
      assert.equal(bm.hasRetryTarget(), false);

      const pPollFail = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-rf2').resolve({ provider: 'feishu', join_id: 'J-rf2', state: 'failed', retryable: true });
      await pPollFail;
      assert.equal(bm.hasRetryTarget(), true);
      assert.equal(bm.canRetryLastJoin(), true);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'failed' }], [], futureIso(14));
    }

    // Case 3: direct typed joined -> failed(passcode) reconstructs typed target; joined -> cancelled clears origin & retry
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pJoin = bm.joinByInput(h.model, 'https://zoom.us/j/555123');
      h.take('/api/v1/meetings/join').resolve({ provider: 'zoom', join_id: 'J-rf3', state: 'joined' });
      await pJoin;
      const pPoll = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-rf3').resolve({ provider: 'zoom', join_id: 'J-rf3', state: 'failed', action: 'passcode', retryable: true });
      await pPoll;
      assert.equal(bm.hasRetryTarget(), true);
      assert.equal(bm.canRetryLastJoin(), true);
      const pRetry = bm.retryLastJoin(h.model, '9999');
      h.take('/api/v1/meetings/join').resolve({ provider: 'zoom', join_id: 'J-rf3-ok', state: 'joined' });
      assert.equal((await pRetry)?.joinId, 'J-rf3-ok');
      const pCancel = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-rf3-ok').resolve({ provider: 'zoom', join_id: 'J-rf3-ok', state: 'cancelled' });
      await pCancel;
      assert.equal(bm.hasRetryTarget(), false);
      assert.equal(bm.canRetryLastJoin(), false);
    }
  });

  await t.test('Astra P1-3: current hydration 404/not_found clears promoted joined card and collections; tentative 404 stays conservative', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-h404', title: 'Hyd404', start: s1, end: futureIso(3) };
    const bkJoin = {
      id: 'bk-h404', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
      next: { event_id: 'E-h404', start: s1, join_id: 'J-h404', join_state: 'joined' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pWait = bm.joinOccurrence(h.model, 'feishu', 'E-h404');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-h404', state: 'waiting' });
    await pWait;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
    const pProm = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJoin] });
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.state, 'joined');
    h.take('/api/v1/meetings/joins/J-h404').reject(new HttpFailure(404, 'not_found', false, false, ''));
    await pProm;
    assert.equal(bm.activeJoin, null);
    assert.equal(bm.events[0].joinState, '');
    assert.equal(bm.bookings[0].next?.joinState, '');
    // Subsequent clean refresh lacking the join stays clean (no lingering detail GET)
    const pClean = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pClean;
    assert.equal(bm.activeJoin, null);
    assert.equal(h.queue.length, 0);
  });

  await t.test('Opus P2-1..P2-4 & Nit-3: cross-join hydration guard, waiting-only promotion, catch submittingJoin guard, cancelSeq snapshot, and single lastJoinTarget setter', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-op25', title: 'Opus25', start: s1, end: futureIso(3) };

    // P2-2: promoteActiveJoinFromBookings() does NOT promote failed or cancelled activeJoin back to joined
    for (const termState of ['failed', 'cancelled']) {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const bkJoin = {
        id: 'bk-term', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
        next: { event_id: 'E-op25', start: s1, join_id: 'J-term', join_state: 'joined' }
      };
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-op25');
      h.take('/api/v1/meetings/join').resolve({
        provider: 'feishu', join_id: 'J-term', state: termState, action: termState === 'failed' ? 'passcode' : 'none', retryable: termState === 'failed'
      });
      await pJoin;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: termState }], [], futureIso(14));
      const pRef = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkJoin], futureIso(14));
      await pRef;
      assert.equal(bm.activeJoin?.state, termState, `must not promote ${termState} back to joined`);
      assert.equal(h.queue.length, 0);
    }

    // P2-1 & P2-3: hydration for A finishing (success or 503 catch) while activeJoin holds waiting B does not overwrite B
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const bkA = {
        id: 'bk-a', provider: 'feishu', repeat: 'once', source: 'owner', created_at: '2026-12-18T00:00:00Z',
        next: { event_id: 'E-op25', start: s1, join_id: 'J-A', join_state: 'joined' }
      };
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-op25');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
      await pAmb;
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkA] });
      await flushMicrotasks();
      const hydACall = h.take('/api/v1/meetings/joins/J-A');
      const pJoinB = bm.joinByInput(h.model, 'https://zoom.us/j/999888');
      const joinBCall = h.take('/api/v1/meetings/join');
      // Catch error landing during submittingJoin === true is ignored
      hydACall.reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
      assert.equal(bm.activeJoin, null);
      joinBCall.resolve({ provider: 'zoom', join_id: 'J-B', state: 'waiting' });
      await pJoinB;
      assert.equal(bm.activeJoin?.joinId, 'J-B');
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    }

    // P2-4: cancelActiveJoin returning joined stamps cancelSeq captured before await
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pWait = bm.joinOccurrence(h.model, 'feishu', 'E-op25');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-cs', state: 'waiting' });
      await pWait;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
      const pCancel = bm.cancelActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-cs').resolve({ provider: 'feishu', join_id: 'J-cs', state: 'joined' });
      assert.equal(await pCancel, false);
      assert.equal(bm.activeJoin?.state, 'joined');
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [], futureIso(14));
      const pLaterCancel = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-cs').resolve({ provider: 'feishu', join_id: 'J-cs', state: 'cancelled' });
      assert.equal((await pLaterCancel)?.state, 'cancelled');
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'cancelled' }], [], futureIso(14));
    }

    // Nit-3: single direct assignment to this.lastJoinTarget inside setLastJoinTarget()
    const bmSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/models/MeetingsBookingModel.ets'), 'utf8');
    const directAssigns = bmSrc.match(/this\.lastJoinTarget\s*=/g) || [];
    assert.equal(directAssigns.length, 1, `expected exactly 1 direct this.lastJoinTarget assignment, found ${directAssigns.length}`);
  });

  await t.test('Astra P2-1 & P2-2: dismissible notice always visible (join-owned & unrelated errors) and survives unrelated syncLifecycle feature refresh', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    const ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: '1|hub-a' };

    // Join-owned join_unconfirmed: dismiss clears both notice and lastErrorCode
    const pAmb = bm.joinByInput(h.model, 'https://zoom.us/j/u25');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmb;
    assert.equal(bm.joinUnconfirmedNotice, true);
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');
    bm.dismissJoinUnconfirmedNotice();
    assert.equal(bm.joinUnconfirmedNotice, false);
    assert.equal(bm.lastErrorCode, '');
    assert.equal(bm.joinReconcileRequired, true, 'dismissing notice does not bypass reconcile barrier');

    // Released notice survives unrelated syncLifecycle feature refresh, clears on explicit bm.refresh()
    const pRel = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(502, 'calendar_failed', false, false, ''));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await pRel;
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.joinUnconfirmedNotice, true);
    assert.equal(bm.lastErrorCode, 'calendar_failed');

    // Unrelated syncLifecycle refresh (acknowledgeUnconfirmedNotice = false) preserves notice
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({
      sets: [{
        provider: 'feishu',
        rules: [
          { kind: 'organizer', on: false, keywords: [] },
          { kind: 'title', on: false, keywords: [] },
          { kind: 'accepted', on: false, keywords: [] }
        ]
      }]
    });
    await flushMicrotasks();
    assert.equal(bm.joinUnconfirmedNotice, true, 'syncLifecycle must not clear unconfirmed notice');

    // Explicit user refresh clears notice
    const pExplicit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    await pExplicit;
    assert.equal(bm.joinUnconfirmedNotice, false);

    // Source checks for duplicate error suppression and unconditional dismissible notice
    const kwSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/components/KnowledgeWorkspacePage.ets'), 'utf8');
    assert.match(kwSrc, /if \(!this\.meetingsBooking\.hiddenByError && this\.meetingsBooking\.joinUnconfirmedNotice\)/);
    assert.match(kwSrc, /this\.meetingsBooking\.joinUnconfirmedNotice && this\.meetingsBooking\.lastErrorCode === 'join_unconfirmed'/);
  });

  await t.test('Astra P2-3 & Opus P2-5: strict authoritative SwarmBoard rejects null/non-array/non-object/seq=0 while keeping present:false valid and preserving cursor', async () => {
    assert.equal(swarm.parseAuthoritativeSwarmBoard({ present: false })?.present, false);
    for (const badPayload of [
      null,
      undefined,
      [],
      'str',
      { present: 'yes' },
      { present: true, latest_seq: null },
      { present: true, messages: 'bad' },
      { present: true, latest_seq: 12, has_more: false, messages: [{ seq: 11, text: 'ok' }, null] },
      { present: true, latest_seq: 12, has_more: false, messages: [{ seq: 0, text: 'zero' }] }
    ]) {
      assert.equal(swarm.parseAuthoritativeSwarmBoard(badPayload), null, `expected null for ${JSON.stringify(badPayload)}`);
    }

    const sm = new SwarmBoardModel();
    const sCalls = [];
    const smModel = {
      connected: true, demo: false, connectionGeneration: () => 1, scope: () => 'sw25',
      owns: (g, s) => g === 1 && s === 'sw25',
      repo: () => ({ call: (path) => { const d = deferred(); sCalls.push({ path, ...d }); return d.promise; } })
    };
    const pInit = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, false);
    sCalls.shift().resolve({ present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 10, swarm: { swarm_id: 'sw-25' }, messages: [{ seq: 10, agent: 'w', text: 'ten' }] });
    await pInit;
    assert.equal(sm.board?.latestSeq, 10);

    const pBad = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, true);
    const badReq = sCalls.shift();
    assert.match(badReq.path, /since_seq=10/);
    badReq.resolve({
      present: true, active: true, truncated: false, members: [], latest_seq: 12, has_more: false,
      swarm: { swarm_id: 'sw-25' },
      messages: [{ seq: 11, agent: 'w', text: 'eleven' }, null]
    });
    await pBad;
    assert.equal(sm.errorCode, 'swarm_load_failed');
    assert.equal(sm.board?.latestSeq, 10);

    const pNext = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, true);
    assert.match(sCalls.shift().path, /since_seq=10/, 'cursor must not advance past malformed page');
  });

  await t.test('Astra P2-4 & P2-5: conflicted title rule draft remains visible after remote disable; scheme-less meeting URLs sanitized while "?" titles preserved', () => {
    const enabledSet = {
      provider: 'feishu',
      excludeKeywords: [],
      skipPrivate: false,
      skipUnanswered: false,
      rules: [{ kind: 'title', on: true, keywords: ['Standup'] }]
    };
    const disabledSet = {
      provider: 'feishu',
      excludeKeywords: [],
      skipPrivate: false,
      skipUnanswered: false,
      rules: [{ kind: 'title', on: false, keywords: [] }]
    };
    const state = {
      titleDrafts: rules.withStructuredRuleDraft({}, 'feishu', 'Standup, Sync', 1, ['Standup']),
      excludeDrafts: {},
      titleEditors: {},
      inFlightSave: null
    };
    const reconciled = rules.reconcileRuleDraftStateOnConfirmed(state, [disabledSet], true, '');
    assert.equal(reconciled.titleDrafts['feishu'].conflicted, true);
    assert.equal(rules.shouldShowRuleTitleEditor(disabledSet, reconciled.titleEditors, reconciled.titleDrafts), true);
    assert.equal(rules.shouldShowRuleTitleEditor(disabledSet, {}, {}), false);
    assert.equal(rules.shouldShowRuleTitleEditor(enabledSet, {}, {}), true);

    const kwSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/components/KnowledgeWorkspacePage.ets'), 'utf8');
    assert.match(kwSrc, /if \(shouldShowRuleTitleEditor\(ruleSet, this\.ruleTitleEditors, this\.ruleTitleDrafts\)\)/);

    // P2-5: scheme-less meeting addresses rejected; ordinary '?' and slash titles preserved
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Ready for launch?', '', false), 'Ready for launch?');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Q4 Planning / Design', '', false), 'Q4 Planning / Design');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('What about v2.0?', '', false), 'What about v2.0?');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('meet.example.com/join/123456', 'Safe Name', false), 'Safe Name');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('//meet.example.com/private-room', '', false), '');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('zoom.us/j/123 pwd: abc', 'Fallback', false), 'Fallback');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('www.zoom.us', '', false), '');
  });
});

test('Part A19 (R26): Regressions for Astra R25 P1-1..P1-4, P2-1..P2-4, Nits 1-2 and Opus R25 P1-1, P2-1..P2-4, Nits 1-4', async (t) => {
  await t.test('Astra P1-1 & Opus P2-1: per-occurrence affirmative evidence survives unrelated join failure, /bookings error, and superseding refresh start', async () => {
    const s1 = futureIso(2);
    const evA = { provider: 'feishu', event_id: 'E-a26', title: 'Alpha', start: s1, end: futureIso(3) };
    const evB = { provider: 'feishu', event_id: 'E-b26', title: 'Beta', start: futureIso(4), end: futureIso(5) };

    // Case 1 (Astra P1-1): upcoming(A joined) -> submit B -> invalid_request -> attempt A while /bookings pending
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evA, evB], [], futureIso(14));
      await pInit;

      const pRef = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }],
        events: [{ ...evA, join_state: 'joined' }, evB],
        until: futureIso(14)
      });
      await flushMicrotasks();
      const bookingsReq = h.take('/api/v1/meetings/bookings');

      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-a26'), false);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-b26'), false, 'ordinary Join Now is gated while refresh loading');

      // Unrelated typed join failure increments global joinSerial while /bookings is pending
      const pTypedFail = bm.joinByInput(h.model, 'https://meet.example.com/unrelated-26');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(400, 'invalid_request', false, false, 'bad input'));
      await pTypedFail;

      // Still blocked for A even though global joinSerial incremented on unrelated failure!
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-a26'), false, 'unrelated join failure must not clear A affirmative evidence');
      assert.equal(await bm.joinOccurrence(h.model, 'feishu', 'E-a26'), null);
      assert.equal(h.queue.length, 0, 'no second POST for A may be dispatched');

      bookingsReq.resolve({ bookings: [] });
      await pRef;
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-a26'), false);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-b26'), true);
    }

    // Case 2 (Opus P2-1): /upcoming reports waiting, /bookings fails -> canStartOccurrenceJoin stays false across failure & next refresh start
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evA], [], futureIso(14));
      await pInit;
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-a26'), true);

      const pRef1 = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }],
        events: [{ ...evA, join_state: 'waiting' }],
        until: futureIso(14)
      });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(500, 'unavailable', false, false, 'bookings down'));
      await pRef1;
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-a26'), false, 'bookings failure must keep waiting block intact');

      // Starting another refresh must NOT clear A before replacement /upcoming settles
      const pRef2 = bm.refresh(h.model);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-a26'), false, 'new refresh start must not clear affirmative evidence');
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evA], [], futureIso(14));
      await pRef2;
      // Only after a complete clean /upcoming + /bookings snapshot clears A does Join Now re-enable
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-a26'), true);
    }
  });

  await t.test('Astra P1-2 & Opus Nit-3: typed waiting -> booking-promoted joined preserves typed origin across hydration failed/passcode and hydration joined -> poll failed', async () => {
    const typedInput = 'https://zoom.us/j/9988776655';
    const createdAt = futureIso(-1);
    const nextStart = futureIso(2);
    const typedBooking = (joinId, joinState) => ({
      id: 'BK-typed-26',
      provider: 'zoom',
      repeat: 'once',
      source: 'owner',
      title: 'Typed Sync',
      meeting_display: '998 877 6655',
      created_at: createdAt,
      next: { event_id: '', start: nextStart, end: futureIso(3), join_id: joinId, join_state: joinState }
    });

    // Subcase A: hydration returns failed / action: passcode
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pJoin = bm.joinByInput(h.model, typedInput, 'oldpass', 'zoom');
      h.take('/api/v1/meetings/join').resolve({ provider: 'zoom', join_id: 'J-t26a', state: 'waiting' });
      await pJoin;

      const pRef = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'zoom', calendar: 'unavailable' }], events: [], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [typedBooking('J-t26a', 'joined')] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/joins/J-t26a').resolve({
        provider: 'zoom', join_id: 'J-t26a', state: 'failed', action: 'passcode', retryable: true
      });
      await pRef;

      assert.equal(bm.activeJoin?.state, 'failed');
      assert.equal(bm.hasRetryTarget(), true);
      assert.equal(bm.canRetryLastJoin(), true);
      const pRetry = bm.retryLastJoin(h.model, '');
      const retryReq = h.take('/api/v1/meetings/join');
      assert.equal(retryReq.body.input, typedInput);
      assert.equal(retryReq.body.provider, 'zoom');
      assert.equal(retryReq.body.passcode, undefined, 'old passcode must not be retained');
      retryReq.resolve({ provider: 'zoom', join_id: 'J-t26a-2', state: 'waiting' });
      await pRetry;
    }

    // Subcase B: hydration returns joined without recording -> manual poll returns failed/retryable
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pJoin = bm.joinByInput(h.model, typedInput, 'oldpass', 'zoom');
      h.take('/api/v1/meetings/join').resolve({ provider: 'zoom', join_id: 'J-t26b', state: 'waiting' });
      await pJoin;

      const pRef = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'zoom', calendar: 'unavailable' }], events: [], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [typedBooking('J-t26b', 'joined')] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/joins/J-t26b').resolve({ provider: 'zoom', join_id: 'J-t26b', state: 'joined' });
      await pRef;

      const pPoll = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-t26b').resolve({
        provider: 'zoom', join_id: 'J-t26b', state: 'failed', action: 'passcode', retryable: true
      });
      await pPoll;

      assert.equal(bm.hasRetryTarget(), true);
      const pRetry = bm.retryLastJoin(h.model, 'newpass');
      const retryReq = h.take('/api/v1/meetings/join');
      assert.equal(retryReq.body.input, typedInput);
      assert.equal(retryReq.body.provider, 'zoom');
      assert.equal(retryReq.body.passcode, 'newpass');
      retryReq.resolve({ provider: 'zoom', join_id: 'J-t26b-2', state: 'waiting' });
      await pRetry;
    }
  });

  await t.test('Astra P1-3: lagging same failed joinId temporarily suppresses retry and restores it on clean snapshot; different joinId clears permanently', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-lag26', title: 'Lag Check', start: s1, end: futureIso(3) };
    const bkWith = (joinId, joinState) => ({
      id: 'BK-lag26', provider: 'feishu', repeat: 'once', source: 'owner', title: 'Lag Check',
      created_at: futureIso(-1),
      next: { event_id: 'E-lag26', start: s1, end: futureIso(3), join_id: joinId, join_state: joinState }
    });

    // Subcase 1: same failed joinId lags in /bookings -> suppressed then restored on clean snapshot
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;

      const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-lag26');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-lag1', state: 'waiting' });
      await pJoin;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkWith('J-lag1', 'waiting')], futureIso(14));

      const pPoll = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-lag1').resolve({
        provider: 'feishu', join_id: 'J-lag1', state: 'failed', action: 'passcode', retryable: true
      });
      await pPoll;
      // Stale affirmative collection still reporting the SAME failed joinId
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkWith('J-lag1', 'waiting')], futureIso(14));
      assert.equal(bm.hasRetryTarget(), false, 'suppressed during stale affirmative conflict');
      assert.equal(bm.canRetryLastJoin(), false);

      // Clean collection arrives -> retry target is restored!
      const pClean = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'failed' }], [bkWith('J-lag1', 'failed')], futureIso(14));
      await pClean;
      assert.equal(bm.hasRetryTarget(), true, 'retry must re-enable after clean snapshot');
      assert.equal(bm.canRetryLastJoin(), true);
    }

    // Subcase 2: genuinely DIFFERENT active joinId permanently clears lastJoinTarget
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;

      const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-lag26');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-old26', state: 'waiting' });
      await pJoin;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkWith('J-old26', 'waiting')], futureIso(14));

      const pPoll = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-old26').resolve({
        provider: 'feishu', join_id: 'J-old26', state: 'failed', action: 'passcode', retryable: true
      });
      await pPoll;
      // Different joinId J-new26 is active!
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkWith('J-new26', 'waiting')], futureIso(14));
      assert.equal(bm.hasRetryTarget(), false);

      // Even after a clean snapshot, J-old26's retry target must stay permanently cleared
      const pClean = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pClean;
      assert.equal(bm.hasRetryTarget(), false, 'different joinId must permanently clear old retry target');
    }
  });

  await t.test('Astra P1-4 & Opus P2-4: decideTitleRuleToggleAction prevents activating hidden stored keywords and blocks conflicted drafts with feedback', () => {
    assert.equal(rules.decideTitleRuleToggleAction(false, ['Standup'], true, false, false), 'submit');
    assert.equal(rules.decideTitleRuleToggleAction(false, ['Standup'], true, true, false), 'open_pending_editor');
    assert.equal(rules.decideTitleRuleToggleAction(false, [], true, false, false), 'open_pending_editor');
    assert.equal(rules.decideTitleRuleToggleAction(false, ['Standup'], true, true, true), 'block_conflicted_draft');
    assert.equal(rules.decideTitleRuleToggleAction(false, ['Standup'], false, true, false), 'cancel_pending_editor');
    assert.equal(rules.decideTitleRuleToggleAction(false, ['Standup'], false, true, true), 'block_conflicted_draft');
    assert.equal(rules.decideTitleRuleToggleAction(true, ['Standup'], false, true, true), 'submit');

    const kwSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/components/KnowledgeWorkspacePage.ets'), 'utf8');
    assert.match(kwSrc, /decideTitleRuleToggleAction\(/);
    assert.match(kwSrc, /showToast\(\{ message: tr\('meetings_rule_draft_conflicted'\) \}\)/);
  });

  await t.test('Opus P1-1 & Astra P2-1: SwarmBoard accepts messages:null as [], rejects {} / bad booleans / latest_seq < maxMsgSeq', async () => {
    const nullMsgs = swarm.parseAuthoritativeSwarmBoard({
      present: true, active: true, latest_seq: 0, has_more: false, truncated: false, members: null, messages: null
    });
    assert.notEqual(nullMsgs, null);
    assert.deepEqual(nullMsgs?.members, []);
    assert.deepEqual(nullMsgs?.messages, []);
    assert.equal(nullMsgs?.present, true);

    for (const badPayload of [
      {},
      { latest_seq: 0, messages: [] },
      { present: true, active: 'yes', messages: [] },
      { present: true, has_more: 'true', latest_seq: 100, messages: [{ seq: 51, text: 'u' }] },
      { present: true, truncated: 1, messages: [] },
      { present: true, latest_seq: 5, messages: [{ seq: 6, text: 'beyond latest' }] }
    ]) {
      assert.equal(swarm.parseAuthoritativeSwarmBoard(badPayload), null, `expected null for ${JSON.stringify(badPayload)}`);
    }

    const sm = new SwarmBoardModel();
    const sCalls = [];
    const smModel = {
      connected: true, demo: false, connectionGeneration: () => 1, scope: () => 'sw26',
      owns: (g, s) => g === 1 && s === 'sw26',
      repo: () => ({ call: (path) => { const d = deferred(); sCalls.push({ path, ...d }); return d.promise; } })
    };
    const pInit = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, false);
    sCalls.shift().resolve({ present: true, active: true, has_more: false, truncated: false, members: [], latest_seq: 50, swarm: { swarm_id: 'sw-26' }, messages: [{ seq: 50, agent: 'w', text: 'fifty' }] });
    await pInit;

    const pBad = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, true);
    sCalls.shift().resolve({ present: true, active: true, truncated: false, members: [], latest_seq: 100, has_more: 'true', messages: [{ seq: 51, agent: 'w', text: 'partial' }] });
    await pBad;
    assert.equal(sm.errorCode, 'swarm_load_failed');
    assert.equal(sm.board?.latestSeq, 50);
  });

  await t.test('Astra P2-4 & Opus P2-2: cancelActiveJoin late-join feedback & currentJoinEventTarget propagation on cancel', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-cl26', title: 'Late Cancel', start: s1, end: futureIso(3) };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;

    const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-cl26');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-cl1', state: 'waiting' });
    await pJoin;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));

    const pCancel = bm.cancelActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/J-cl1').resolve({ provider: 'feishu', join_id: 'J-cl1', state: 'joined', recording_id: 'REC-26' });
    assert.equal(await pCancel, false);
    assert.equal(bm.activeJoin?.state, 'joined');
    assert.equal(bm.activeJoin?.recordingId, 'REC-26');
    assert.equal(bm.activeJoinCancelLate, true);
    assert.equal(bm.events[0].joinState, 'joined');
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [], futureIso(14));

    // Clears on reset()
    bm.reset();
    assert.equal(bm.activeJoinCancelLate, false);

    // Opus P2-2: cancelActiveJoin propagates cancelled state via activeJoinOriginTarget even when activeJoinEventTarget was cleared
    const h2 = createMeetingsHarness();
    const bm2 = new MeetingsBookingModel();
    const pInit2 = bm2.refresh(h2.model);
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit2;
    const pJoin2 = bm2.joinOccurrence(h2.model, 'feishu', 'E-cl26');
    h2.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-cl2', state: 'waiting' });
    await pJoin2;
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
    bm2.activeJoinEventTarget = null;
    const pCancel2 = bm2.cancelActiveJoin(h2.model);
    h2.take('/api/v1/meetings/joins/J-cl2').resolve({ provider: 'feishu', join_id: 'J-cl2', state: 'cancelled' });
    assert.equal(await pCancel2, true);
    assert.equal(bm2.events[0].joinState, 'cancelled', 'must fall back to activeJoinOriginTarget before clearing it');
  });

  await t.test('Opus P2-3, Opus Nit-1, Astra P2-2/P2-3/P2-4, i18n parity & single-setter ratchet', async () => {
    // Opus P2-3
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Design / Q&A?', '', false), 'Design / Q&A?');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('1:1 / any blockers?', '', false), '1:1 / any blockers?');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Standup:zoom.us/j/123456', 'Safe', false), 'Safe');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('(meet.google.com/abc-defg-hij)', '', false), '');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Room foo?token=123', '', false), '');

    // Opus Nit-1: explicit acknowledgeUnconfirmedNotice=true with preserveError=true clears notice when non-reconciling
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    bm.joinUnconfirmedNotice = true;
    const pRef = bm.refresh(h.model, 14, true, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    await pRef;
    assert.equal(bm.joinUnconfirmedNotice, false);

    // Page source checks (Astra P2-2, P2-3, P2-4)
    const kwSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/components/KnowledgeWorkspacePage.ets'), 'utf8');
    assert.match(kwSrc, /@Monitor\('meetingsBooking\.hiddenByError'\)/);
    assert.match(kwSrc, /meetings\.join\.cancel_late/);
    assert.match(kwSrc, /meetings\.booking\.passcode_guidance\./);
    assert.match(kwSrc, /if \(booking\.next !== null && booking\.next\.eventId !== '' && booking\.source !== 'rule'\)/);

    // Exact single-setter ratchet on MeetingsBookingModel.ets
    const modelSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/models/MeetingsBookingModel.ets'), 'utf8');
    const lastJoinAssigns = modelSrc.match(/this\.lastJoinTarget\s*=/g) || [];
    assert.equal(lastJoinAssigns.length, 1, 'lastJoinTarget must only be mutated inside setLastJoinTarget()');

    // All 4 locales have exact R26 keys
    for (const loc of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
      const data = JSON.parse(readFileSync(resolve(harmonyRoot, `entry/src/main/resources/${loc}/element/wave60_meetings_swarm.json`), 'utf8'));
      const names = new Set(data.string.map((s) => s.name));
      assert.equal(names.has('meetings_cancel_late'), true, `${loc} missing meetings_cancel_late`);
      assert.equal(names.has('meetings_booking_passcode_repair_guidance'), true, `${loc} missing meetings_booking_passcode_repair_guidance`);
    }
  });
});

test('Part A20 (R27): Regressions for Astra R26 P1-1..P1-4, P2-1..P2-4, Nits 1-2 and Opus R26 P1-1, P2-1..P2-4, Nits 1-3', async (t) => {
  const fullBoard = (overrides = {}) => ({
    present: true,
    active: true,
    latest_seq: 0,
    has_more: false,
    truncated: false,
    members: [],
    messages: [],
    ...overrides
  });

  await t.test('Astra P1-1 & Opus P1-1, P2-1: page-2 affirmative waiting cleared by subsequent clean page-2 while booking-backed marks survive event-only pages', async () => {
    const p1Until = futureIso(14);
    const p2Until = futureIso(28);
    const evP2 = { provider: 'feishu', event_id: 'E-p2-27', title: 'Page 2 Meeting', start: futureIso(20), end: futureIso(21) };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();

    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    await pInit;

    // Load page 2 with waiting state -> blocks Join Now
    const pL1 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }],
      events: [{ ...evP2, join_state: 'waiting' }],
      until: p2Until
    });
    await pL1;
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-p2-27'), false);

    // First-window refresh omits E-p2-27 -> preserves event-only mark
    const pRef1 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    await pRef1;
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-p2-27'), false);

    // Reload page 2 returning clean empty join_state -> clears obsolete event-only mark and bumps collectionRevision
    const revBefore = bm.collectionRevision;
    const pL2 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }],
      events: [evP2],
      until: p2Until
    });
    await pL2;
    assert.ok(bm.collectionRevision > revBefore);
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-p2-27'), true, 'clean page 2 must re-enable Join Now');

    // Booking-backed mark must NOT be cleared by an event-only clean page 2
    const bk = {
      id: 'BK-p2-27', provider: 'feishu', repeat: 'once', source: 'owner', title: 'Page 2 Meeting',
      created_at: futureIso(-1),
      next: { event_id: 'E-p2-27', start: evP2.start, end: evP2.end, join_id: 'J-bk27', join_state: 'waiting' }
    };
    const pRef2 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bk], p1Until);
    await pRef2;
    const pL3 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }],
      events: [evP2],
      until: p2Until
    });
    await pL3;
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-p2-27'), false, 'booking-backed mark must survive clean event-only page 2');
  });

  await t.test('Astra P1-2: terminal J1 failure/cancel/404 must not erase competing live join J2 or offer retry for J1', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-comp27', title: 'Competing', start: s1, end: futureIso(3) };
    const bk = (joinId, state) => ({
      id: 'BK-comp27', provider: 'feishu', repeat: 'once', source: 'owner', title: 'Competing',
      created_at: futureIso(-1),
      next: { event_id: 'E-comp27', start: s1, end: futureIso(3), join_id: joinId, join_state: state }
    });

    // Poll J1 -> failed while J2 is stored in observedAffirmativeOccurrences, and follow-up refresh fails
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pJ1 = bm.joinOccurrence(h.model, 'feishu', 'E-comp27');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-1', state: 'waiting' });
      await pJ1;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bk('J-2', 'waiting')], futureIso(14));

      const pPoll = bm.pollActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-1').resolve({ provider: 'feishu', join_id: 'J-1', state: 'failed', action: 'passcode', retryable: true });
      await pPoll;
      // Replacement refresh fails -> collections non-current
      h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      await flushMicrotasks();

      assert.equal(bm.hasRetryTarget(), false, 'must not offer J1 retry when J2 is live');
      assert.equal(bm.canRetryLastJoin(), false);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-comp27'), false);
    }

    // Cancel J1 returning 404 must also preserve J2 evidence
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pJ1 = bm.joinOccurrence(h.model, 'feishu', 'E-comp27');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-1', state: 'waiting' });
      await pJ1;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bk('J-2', 'waiting')], futureIso(14));

      const pCancel = bm.cancelActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-1').reject(new HttpFailure(404, 'not_found', false, false, 'gone'));
      await pCancel;
      h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      await flushMicrotasks();

      assert.equal(bm.hasRetryTarget(), false);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-comp27'), false);
    }
  });

  await t.test('Astra P1-3 & Opus Nit-1: paginated waiting -> booking promotion -> hydration failed/passcode -> ambiguous retry revisits original pageFrom/start window', async () => {
    const p1Until = futureIso(14);
    const p2Until = futureIso(28);
    const s2 = futureIso(20);
    const e2 = futureIso(21);
    const evP2 = { provider: 'feishu', event_id: 'E-hyd27', title: 'Page2 Hydrate', start: s2, end: e2 };
    const bkP2 = (joinId, joinState) => ({
      id: 'BK-hyd27', provider: 'feishu', repeat: 'once', source: 'owner', title: 'Page2 Hydrate',
      created_at: futureIso(-1),
      next: { event_id: 'E-hyd27', start: s2, end: e2, join_id: joinId, join_state: joinState }
    });
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    await pInit;
    const pLoad2 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evP2], until: p2Until
    });
    await pLoad2;

    const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-hyd27');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-hyd27', state: 'waiting' });
    await pJoin;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkP2('J-hyd27', 'waiting')], p1Until);

    // Booking promotes waiting -> joined, then hydration returns failed/passcode
    const pProm = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkP2('J-hyd27', 'joined')] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/J-hyd27').resolve({
      provider: 'feishu', join_id: 'J-hyd27', state: 'failed', action: 'passcode', retryable: true
    });
    await pProm;
    assert.equal(bm.hasRetryTarget(), true);

    // Ambiguous retry -> MUST revisit original pageFrom window (p1Until)!
    const pAmb = bm.retryLastJoin(h.model, '1234');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, 'timeout'));
    await pAmb;
    assert.equal(bm.joinReconcileRequired, true);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    const revisitReq = h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until));
    assert.ok(revisitReq, 'reconciliation must revisit the preserved pageFrom window');
    revisitReq.resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evP2], until: p2Until });
    await flushMicrotasks();
  });

  await t.test('Astra P1-4 & Opus P2-4: SwarmBoard requires all non-omitempty fields on present:true, coerces null members/messages to [], and rejects incomplete completed incremental pages', async () => {
    const emptyNull = swarm.parseAuthoritativeSwarmBoard(fullBoard({ members: null, messages: null }));
    assert.notEqual(emptyNull, null);
    assert.deepEqual(emptyNull?.members, []);
    assert.deepEqual(emptyNull?.messages, []);
    assert.equal(swarm.parseAuthoritativeSwarmBoard({ present: false })?.present, false);

    for (const missingField of ['active', 'latest_seq', 'has_more', 'truncated', 'members', 'messages']) {
      const payload = fullBoard();
      delete payload[missingField];
      assert.equal(swarm.parseAuthoritativeSwarmBoard(payload), null, `missing ${missingField} must be rejected`);
    }

    const sm = new SwarmBoardModel();
    const sCalls = [];
    const smModel = {
      connected: true, demo: false, connectionGeneration: () => 1, scope: () => 'sw27',
      owns: (g, s) => g === 1 && s === 'sw27',
      repo: () => ({ call: (path) => { const d = deferred(); sCalls.push({ path, ...d }); return d.promise; } })
    };
    const pInit = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, false);
    sCalls.shift().resolve(fullBoard({ latest_seq: 10, swarm: { swarm_id: 'sw-27' }, messages: [{ seq: 10, agent: 'w', text: 'ten' }] }));
    await pInit;

    // Inconsistent completed incremental page: has_more:false, latest_seq:15, max delivered:12 -> reject & preserve cursor 10
    const pBadInc = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, true);
    const incReq = sCalls.shift();
    assert.match(incReq.path, /since_seq=10/);
    incReq.resolve(fullBoard({
      latest_seq: 15, has_more: false, swarm: { swarm_id: 'sw-27' },
      messages: [{ seq: 11, agent: 'w', text: '11' }, { seq: 12, agent: 'w', text: '12' }]
    }));
    await pBadInc;
    assert.equal(sm.errorCode, 'swarm_load_failed');
    assert.equal(sm.board?.latestSeq, 10);

    const pNext = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, true);
    assert.match(sCalls.shift().path, /since_seq=10/, 'cursor must remain at 10 after incomplete incremental page');
  });

  await t.test('Astra P2-1: unavailable-provider reconcile escape unlocks unrelated providers while keeping occurrence duplicate guard and unconfirmed notice', async () => {
    const s1 = futureIso(2);
    const evFeishu = { provider: 'feishu', event_id: 'E-unav27', title: 'Unavail', start: s1, end: futureIso(3) };
    const evZoom = { provider: 'zoom', event_id: 'E-z27', title: 'Ready Zoom', start: futureIso(4), end: futureIso(5) };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], [evFeishu, evZoom], [], futureIso(14));
    await pInit;

    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-unav27');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, 'timeout'));
    await pAmb;
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), false);

    // Feishu becomes unavailable while Zoom remains ready
    await h.drainRefresh([{ provider: 'feishu', calendar: 'unavailable' }, { provider: 'zoom', calendar: 'ready' }], [evZoom], [], futureIso(14));
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.joinReconcileProviderUnavailable, true);
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), true);

    bm.acknowledgeUnavailableJoinReconcile();
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.joinUnconfirmedNotice, true);
    assert.equal(bm.canStartJoin(), true);
    assert.equal(bm.canStartOccurrenceJoin('zoom', 'E-z27'), true);
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-unav27'), false, 'unresolved occurrence must remain protected against duplicates');
  });

  await t.test('Astra P2-2..P2-4, Opus Nit-2, i18n parity & single-setter ratchet', async () => {
    // Astra P2-3
    const excludeDrafts = rules.withStructuredRuleDraft({}, 'feishu', 'Private', 1, []);
    assert.equal(rules.shouldBlockRuleBroadeningForExcludeDraft(true, excludeDrafts, 'feishu'), true);
    assert.equal(rules.shouldBlockRuleBroadeningForExcludeDraft(false, excludeDrafts, 'feishu'), false);
    assert.equal(rules.shouldBlockRuleBroadeningForExcludeDraft(true, {}, 'feishu'), false);

    // Astra P2-4: refresh(model, 14, true, true) clears both joinUnconfirmedNotice AND join-owned join_unconfirmed error
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-ack27', title: 'Ack', start: s1, end: futureIso(3) };
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-ack27');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, 'timeout'));
    await pAmb;
    // Drain automatic preserveError=true reconcile refresh, then explicit refresh releases uncertain join
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    assert.equal(bm.joinReconcileRequired, true);
    const pRel = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pRel;
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.joinUnconfirmedNotice, true);
    assert.equal(bm.lastErrorCode, 'join_unconfirmed');

    const pAck = bm.refresh(h.model, 14, true, true);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pAck;
    assert.equal(bm.joinUnconfirmedNotice, false);
    assert.equal(bm.lastErrorCode, '', 'join-owned join_unconfirmed error must clear alongside notice');

    // Opus Nit-2: preserve "R&D=Q3", reject em-dash and en-dash glued addresses
    assert.equal(bookings.safeMeetingJoinDisplayLabel('R&D=Q3', '', false), 'R&D=Q3');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Sync\u2014zoom.us/j/1', 'Safe', false), 'Safe');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Sync\u2013meet.google.com/abc', '', false), '');

    // Page source checks & 4-locale checks (Astra P2-1, P2-2, P2-3)
    const kwSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/components/KnowledgeWorkspacePage.ets'), 'utf8');
    assert.match(kwSrc, /blockRuleBroadeningIfExcludeDraftDirty\(/);
    assert.match(kwSrc, /meetings\.join\.reconcile_unlock/);
    assert.match(kwSrc, /meetings_booking_series_passcode_repair_guidance/);
    assert.match(kwSrc, /booking\.source !== 'rule'/);

    for (const loc of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
      const data = JSON.parse(readFileSync(resolve(harmonyRoot, `entry/src/main/resources/${loc}/element/wave60_meetings_swarm.json`), 'utf8'));
      const names = new Set(data.string.map((s) => s.name));
      for (const k of [
        'meetings_join_unlock_other_providers',
        'meetings_booking_series_passcode_repair_guidance',
        'meetings_rule_save_exclusions_first'
      ]) {
        assert.equal(names.has(k), true, `${loc} missing ${k}`);
      }
    }

    // Exact single-setter ratchet on MeetingsBookingModel.ets
    const modelSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/models/MeetingsBookingModel.ets'), 'utf8');
    const lastJoinAssigns = modelSrc.match(/this\.lastJoinTarget\s*=/g) || [];
    assert.equal(lastJoinAssigns.length, 1, 'lastJoinTarget must only be mutated inside setLastJoinTarget()');
  });
});

test('Part A21 (R28): Regressions for Astra R27 P1-1..P1-3, P2-1..P2-5, Nit-1 and Opus R27 P1-1..P1-2, P2-1..P2-5, Nits 1-4', async (t) => {
  const fullBoard = (overrides = {}) => ({
    present: true,
    active: true,
    latest_seq: 0,
    has_more: false,
    truncated: false,
    members: [],
    messages: [],
    ...overrides
  });

  await t.test('Astra P1-1: ID-less immediate failed POST preserves competing live J2 evidence and rendered state', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-idless28', title: 'ID-less Race', start: s1, end: futureIso(3) };
    const bkJ2 = {
      id: 'BK-j2-28', provider: 'feishu', repeat: 'once', source: 'owner', title: 'ID-less Race',
      created_at: futureIso(-1),
      next: { event_id: 'E-idless28', start: s1, end: futureIso(3), join_id: 'J-2-live', join_state: 'waiting' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;

    const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-idless28');
    const postReq = h.take('/api/v1/meetings/join');
    // Concurrent refresh observes live booking-backed J2 while POST is in flight
    const pRef = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkJ2], futureIso(14));
    await pRef;

    // In-flight POST returns immediate failure WITHOUT join_id
    postReq.resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
    await pJoin;
    // Follow-up automatic refresh fails
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();

    assert.equal(bm.events[0].joinState, 'waiting', 'must not overwrite live J2 occurrence state with ID-less failed POST');
    assert.equal(bm.hasRetryTarget(), false);
    assert.equal(bm.canRetryLastJoin(), false);
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-idless28'), false);
  });

  await t.test('Astra P1-2: installMinimalJoinedView and promoteActiveJoinFromBookings preserve page-2 provenance across transient hydration error', async () => {
    const p1Until = futureIso(14);
    const p2Until = futureIso(28);
    const s2 = futureIso(20);
    const e2 = futureIso(21);
    const evP2 = { provider: 'feishu', event_id: 'E-min28', title: 'Min Hydrate', start: s2, end: e2 };
    const bkP2 = (joinId, state) => ({
      id: 'BK-min28', provider: 'feishu', repeat: 'once', source: 'owner', title: 'Min Hydrate',
      created_at: futureIso(-1),
      next: { event_id: 'E-min28', start: s2, end: e2, join_id: joinId, join_state: state }
    });
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    await pInit;
    const pLoad2 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evP2], until: p2Until
    });
    await pLoad2;

    // Ambiguous page-2 join -> bookings confirm joined -> hydration fails transiently -> minimal view installed with pageFrom!
    const pAmb1 = bm.joinOccurrence(h.model, 'feishu', 'E-min28');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, 'timeout'));
    await pAmb1;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkP2('J-min28', 'joined')] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/J-min28').reject(new HttpFailure(503, 'unavailable', false, false, 'temp'));
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.state, 'joined');

    // Manual poll returns failed/passcode -> ambiguous retry -> revisit MUST hit p1Until!
    const pPoll = bm.pollActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/J-min28').resolve({ provider: 'feishu', join_id: 'J-min28', state: 'failed', action: 'passcode', retryable: true });
    await pPoll;
    const pAmb2 = bm.retryLastJoin(h.model, '9999');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, 'timeout'));
    await pAmb2;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    const revisitReq = h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until));
    assert.ok(revisitReq, 'minimal joined installation must preserve pageFrom for later ambiguous retry');
    revisitReq.resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evP2], until: p2Until });
    await flushMicrotasks();
  });

  await t.test('Astra P1-3 & Opus P2-5: unavailable provider sets unlock flag on requested/waiting retained branches; unlock bumps revisions', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-req28', title: 'Req Unavail', start: s1, end: futureIso(3) };
    const bkReq = (joinId, joinState) => ({
      id: 'BK-req28', provider: 'feishu', repeat: 'once', source: 'owner', title: 'Req Unavail',
      created_at: futureIso(-1),
      next: { event_id: 'E-req28', start: s1, end: futureIso(3), join_id: joinId, join_state: joinState }
    });
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-req28');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, 'timeout'));
    await pAmb;

    // Provider unavailable + requested join + detail 404 -> MUST expose unlock!
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'unavailable' }, { provider: 'zoom', calendar: 'ready' }], events: [], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkReq('J-req28', '')] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/J-req28').reject(new HttpFailure(404, 'not_found', false, false, 'missing'));
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.joinReconcileProviderUnavailable, true);
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), true);

    // Waiting without usable join_id while provider unavailable -> unlock stays true
    const pRefWait = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'unavailable' }, { provider: 'zoom', calendar: 'ready' }], [], [bkReq('', 'waiting')], futureIso(14));
    await pRefWait;
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), true);

    // Acknowledge unlock while concurrent refresh is in flight -> duplicate guard mark survives!
    const pConc = bm.refresh(h.model);
    bm.acknowledgeUnavailableJoinReconcile();
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-req28'), false);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], [ev], [], futureIso(14));
    await pConc;
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-req28'), false, 'stale concurrent refresh must not wipe unlock guard mark');
  });

  await t.test('Opus P1-1 & P1-2: exact pageFrom check rejects P3 for P2 pending join; monotonic occurrenceRevSeq prevents ABA', async () => {
    const p2 = futureIso(20);
    const p3 = futureIso(30);
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    assert.equal(bm.isUpcomingWindowCoveringPending(
      { providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(40) },
      { provider: 'feishu', eventId: 'E-p2only', start: '', end: '', pageFrom: p2 },
      Date.parse(p3)
    ), false);
    assert.equal(bm.isUpcomingWindowCoveringPending(
      { providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(40) },
      { provider: 'feishu', eventId: 'E-p2only', start: '', end: '', pageFrom: p2 },
      Date.parse(p2)
    ), true);

    bm.bumpOccurrenceJoinRevision('feishu', 'E-aba');
    const r1 = bm.occurrenceJoinRevision.get(bookings.meetingOccurrenceKey('feishu', 'E-aba'));
    bm.occurrenceJoinRevision.delete(bookings.meetingOccurrenceKey('feishu', 'E-aba'));
    bm.bumpOccurrenceJoinRevision('feishu', 'E-aba');
    const r2 = bm.occurrenceJoinRevision.get(bookings.meetingOccurrenceKey('feishu', 'E-aba'));
    assert.ok(r2 > r1, 'monotonic occurrenceRevSeq must never reuse previous revision after delete');
  });

  await t.test('Astra P2-1 & Opus P2-4: SwarmBoardModel rejects inconsistent tail reads and stalled has_more incremental reads', async () => {
    const sm = new SwarmBoardModel();
    const sCalls = [];
    const smModel = {
      connected: true, demo: false, connectionGeneration: () => 1, scope: () => 'sw28',
      owns: (g, s) => g === 1 && s === 'sw28',
      repo: () => ({ call: (path) => { const d = deferred(); sCalls.push({ path, ...d }); return d.promise; } })
    };
    const pBadTail = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, false);
    sCalls.shift().resolve(fullBoard({ latest_seq: 100, swarm: { swarm_id: 'sw-28' }, messages: [{ seq: 90, agent: 'w', text: 'stale' }] }));
    await pBadTail;
    assert.equal(sm.errorCode, 'swarm_load_failed');
    assert.equal(sm.board, null);

    const pGoodInit = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, false);
    sCalls.shift().resolve(fullBoard({ latest_seq: 10, swarm: { swarm_id: 'sw-28' }, messages: [{ seq: 10, agent: 'w', text: 'ten' }] }));
    await pGoodInit;
    assert.equal(sm.errorCode, '');

    const pStalled = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, true);
    sCalls.shift().resolve(fullBoard({ latest_seq: 20, has_more: true, swarm: { swarm_id: 'sw-28' }, messages: [] }));
    await pStalled;
    assert.equal(sm.errorCode, 'swarm_load_failed');
    assert.equal(sm.board?.latestSeq, 10);

    const pMeta = sm.refreshBoard(smModel, { mid: 'm', sid: 's' }, true, 0);
    sCalls.shift().resolve(fullBoard({ latest_seq: 10, has_more: false, swarm: { swarm_id: 'sw-28' }, messages: [] }));
    await pMeta;
    assert.equal(sm.errorCode, '');
  });

  await t.test('Astra P2-4 & P2-5: cancelBooking applies authoritative DELETE list; fresh /upcoming provider state blocks stale grant link on /bookings failure', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const bk1 = { id: 'BK-1', provider: 'feishu', repeat: 'once', source: 'owner', title: 'One', created_at: futureIso(-1), overlap_first: false, overlaps: ['BK-2'] };
    const bk2 = { id: 'BK-2', provider: 'feishu', repeat: 'once', source: 'owner', title: 'Two', created_at: futureIso(-1), overlap_first: true, overlaps: [] };
    const bk3 = { id: 'BK-3', provider: 'feishu', repeat: 'once', source: 'owner', title: 'Concurrent', created_at: futureIso(-1), overlap_first: false, overlaps: [] };
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://old.example/grant' }], [], [bk1], futureIso(14));
    await pInit;

    const staleStatus = bm.providers[0];
    const pCancel = bm.cancelBooking(h.model, 'BK-1', 'once');
    h.take('/api/v1/meetings/bookings/BK-1?repeat=once').resolve({ bookings: [bk2, bk3] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    assert.equal(await pCancel, true);
    assert.deepEqual(bm.bookings.map((b) => b.id), ['BK-2', 'BK-3']);

    const pRef = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await pRef;
    assert.equal(bm.providers[0].calendar, 'ready');
    assert.equal(await bm.requestCalendarGrant(h.model, staleStatus), '', 'stale captured grant link must not be launchable');
  });

  await t.test('Astra P2-2/P2-3, Opus P2-2/P2-3 & Nits 1-4, single-setter ratchet', () => {
    assert.equal(rules.isTitleKeywordEditBroadening(true, ['Standup', 'Sync'], ['Standup']), false);
    assert.equal(rules.isTitleKeywordEditBroadening(true, ['Standup'], ['Standup', 'Review']), true);
    assert.equal(rules.isTitleKeywordEditBroadening(false, ['Standup'], ['Standup']), true);

    assert.equal(bookings.safeMeetingJoinDisplayLabel('R&D=Q3', '', false), 'R&D=Q3');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Sync &pwd=123456', 'Safe', false), 'Safe');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Meeting &token=abc', '', false), '');

    const kwSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/components/KnowledgeWorkspacePage.ets'), 'utf8');
    assert.match(kwSrc, /savingProvider === set\.provider\) return/);
    assert.match(kwSrc, /!this\.isRuleTitleDraftConflicted\(set\)/);
    assert.match(kwSrc, /isTitleKeywordEditBroadening\(/);
    assert.match(kwSrc, /providersSnapshotCurrent && !this\.meetingsBooking\.loading/);

    for (const loc of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
      const data = JSON.parse(readFileSync(resolve(harmonyRoot, `entry/src/main/resources/${loc}/element/wave60_meetings_swarm.json`), 'utf8'));
      const entry = data.string.find((s) => s.name === 'meetings_booking_series_passcode_repair_guidance');
      assert.ok(entry && entry.value.length > 10, `${loc} missing clarified series guidance`);
    }

    const modelSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/models/MeetingsBookingModel.ets'), 'utf8');
    const lastJoinAssigns = modelSrc.match(/this\.lastJoinTarget\s*=/g) || [];
    assert.equal(lastJoinAssigns.length, 1, 'lastJoinTarget must only be mutated inside setLastJoinTarget()');
  });
});

test('Part A22 (R29): Regressions for Astra R28 P1-1..P1-3, P2-1..P2-5, Nits 1-2 and Opus R28 P2-1..P2-7, Nits 1-4', async (t) => {
  const fullBoard = (overrides = {}) => ({
    present: true,
    active: true,
    swarm: { swarm_id: 'sw-r29', title: 'R29 Board', backend: 'agy' },
    latest_seq: 0,
    has_more: false,
    truncated: false,
    members: [],
    messages: [],
    ...overrides
  });

  await t.test('Astra P1-1 & Opus P2-6: event-only waiting survives ID-less failed POST, heals on clean refresh, and empty-events competing submit triggers refresh', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-eo29', title: 'Event Only', start: s1, end: futureIso(3) };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;

    const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-eo29');
    const postReq = h.take('/api/v1/meetings/join');

    // Intervening refresh observes event-only waiting (no booking row -> joinId '')
    const pRef = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
    await pRef;

    // Deferred POST returns immediate failed WITHOUT join_id
    postReq.resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
    await pJoin;
    // Follow-up refresh fails (503)
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();

    assert.equal(bm.events[0].joinState, 'waiting', 'uncorrelated event-only waiting must not be overwritten');
    assert.equal(bm.hasRetryTarget(), false);
    assert.equal(bm.canRetryLastJoin(), false);
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-eo29'), false);

    // Clean authoritative refresh heals the stale mark and bumps collectionRevision
    const revBefore = bm.collectionRevision;
    const pHeal = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: '' }], [], futureIso(14));
    await pHeal;
    assert.ok(bm.collectionRevision > revBefore);
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-eo29'), true);

    // Opus P2-6: competing submit with events=[] still schedules a follow-up refresh
    const pSeedEmpty = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    await pSeedEmpty;
    const pRetry = bm.joinByInput(h.model, 'https://zoom.us/j/empty29', '', 'zoom');
    h.take('/api/v1/meetings/join').resolve({ provider: 'zoom', state: 'failed', action: 'passcode', retryable: true });
    await pRetry;
    assert.equal(h.queue.length, 0, 'non-competing typed failure with events=[] does not trigger extra refresh');
    const pOccSeed = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pOccSeed;
    const pJoin2 = bm.joinOccurrence(h.model, 'feishu', 'E-eo29');
    const post2 = h.take('/api/v1/meetings/join');
    const pRefEmpty = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [{
      id: 'BK-eo29', provider: 'feishu', repeat: 'once', source: 'owner', title: 'EO', created_at: futureIso(-1),
      next: { event_id: 'E-eo29', start: s1, end: futureIso(3), join_id: 'J-eo-live', join_state: 'waiting' }
    }], futureIso(14));
    await pRefEmpty;
    assert.equal(bm.events.length, 0);
    post2.resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
    await pJoin2;
    assert.ok(h.queue.some((r) => r.path.startsWith('/api/v1/meetings/upcoming')), 'competing empty-events submit must trigger refresh');
  });

  await t.test('Astra P1-2: skip_series requires affirmative uncovered evidence via targeted revisit; rejects reorder, null next, and outage', async () => {
    const p1Until = futureIso(14);
    const p2Until = futureIso(28);
    const s1 = futureIso(2);
    const e1 = futureIso(3);
    const s2 = futureIso(20);
    const e2 = futureIso(21);
    const ev1 = { provider: 'feishu', event_id: 'E-s1-29', title: 'S1', start: s1, end: e1, booking_id: 'BK-ser29', booking_repeat: 'series', repeating: true };
    const ev2 = { provider: 'feishu', event_id: 'E-s2-29', title: 'S2', start: s2, end: e2, booking_id: 'BK-ser29', booking_repeat: 'series', repeating: true };
    const bk = (evId, st, en) => ({
      id: 'BK-ser29', provider: 'feishu', repeat: 'series', source: 'owner', title: 'Series 29', created_at: futureIso(-1),
      next: evId ? { event_id: evId, start: st, end: en } : undefined
    });
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev1], [bk('E-s2-29', s2, e2)], p1Until);
    await pInit;
    const pMore = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev2], until: p2Until
    });
    await pMore;

    // (a) Reordered series: E-s2-29 skipped ambiguously; bookings next becomes E-s1-29 while revisit still shows E-s2-29 covered -> booking_unconfirmed
    const pSkipA = bm.skipBookingOccurrence(h.model, 'BK-ser29', 'E-s2-29');
    h.take('/api/v1/meetings/bookings/BK-ser29/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkipA;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev1], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bk('E-s1-29', s1, e1)] });
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, true, 'must retain barrier until targeted revisit completes');
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev2], until: p2Until
    });
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // (b) Targeted revisit shows E-s2-29 affirmatively uncovered (booking_id: '') -> confirmed!
    const pReseed = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev1], [bk('E-s2-29', s2, e2)], p1Until);
    await pReseed;
    const pMore2 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev2], until: p2Until
    });
    await pMore2;
    const pSkipB = bm.skipBookingOccurrence(h.model, 'BK-ser29', 'E-s2-29');
    h.take('/api/v1/meetings/bookings/BK-ser29/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkipB;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev1], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bk('E-s1-29', s1, e1)] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev2, booking_id: '', booking_repeat: '' }], until: p2Until
    });
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, '');

    // (c) Unavailable /upcoming with valid /bookings releases skip_series with booking_unconfirmed (Astra P2-3)
    const pSkipC = bm.skipBookingOccurrence(h.model, 'BK-ser29', 'E-s1-29');
    h.take('/api/v1/meetings/bookings/BK-ser29/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkipC;
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bk('', '', '')] });
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');
  });

  await t.test('Astra P1-3: ordinary joinOccurrence is gated while /bookings pending or provider not ready; intentional retry unaffected', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-sup29', title: 'Superseded', start: s1, end: futureIso(3) };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-sup29'), true);

    // Delay /bookings after /upcoming switches feishu to needs_grant
    const pRef = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'needs_grant' }], events: [], until: futureIso(14) });
    await flushMicrotasks();
    const bookingsReq = h.take('/api/v1/meetings/bookings');
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-sup29'), false);
    assert.equal(await bm.joinOccurrence(h.model, 'feishu', 'E-sup29'), null);
    assert.equal(h.queue.length, 0);
    bookingsReq.resolve({ bookings: [] });
    await pRef;
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-sup29'), false);
  });

  await t.test('Astra P2-1 & Opus P2-1: grant POST completion fenced against concurrent provider change; prunePendingGrantProviders uses providersSnapshotCurrent; stale tap bumps grantSerial', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${h.model.connectionGeneration()}|${h.model.scope()}` };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], [], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    // Concurrent refresh makes feishu 'ready' while grant POST is in flight -> no openLink(), no error!
    const opened = [];
    const pGrant = coord.launchCalendarGrant(h.model, bm.providers[0], () => ctx, async (u) => { opened.push(u); });
    const postGrant = h.take('/api/v1/meetings/calendar-grant');
    const pRefReady = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'bk down'));
    await pRefReady;
    assert.equal(bm.providersSnapshotCurrent, true);
    assert.equal(bm.upcomingSnapshotCurrent, false);

    postGrant.resolve({ link: 'https://auth.example.com/late-grant' });
    assert.equal(await pGrant, false);
    assert.equal(opened.length, 0);
    assert.equal(bm.lastGrantLink, '');
    assert.equal(bm.lastErrorCode, 'unavailable', 'refresh lane error remains; no calendar_grant_unavailable set');

    // Stale-snapshot tap returns '' WITHOUT cancelling an older valid in-flight grant POST (Opus P2-1)
    const pSeedNG = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], [], [], futureIso(14));
    await pSeedNG;
    const pOldGrant = bm.requestCalendarGrant(h.model, bm.providers[0]);
    const oldPost = h.take('/api/v1/meetings/calendar-grant');
    const pBadUp = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await pBadUp;
    assert.equal(bm.providersSnapshotCurrent, false);
    assert.equal(await bm.requestCalendarGrant(h.model, { provider: 'feishu', calendar: 'needs_grant', grantPending: false, grantLink: '' }), '');
    oldPost.resolve({ link: 'https://auth.example.com/valid-despite-stale-tap' });
    assert.equal(await pOldGrant, 'https://auth.example.com/valid-despite-stale-tap');
    assert.equal(bm.lastGrantLink, 'https://auth.example.com/valid-despite-stale-tap');

    const coordSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/models/MeetingsSessionCoordinator.ets'), 'utf8');
    assert.match(coordSrc, /if \(!this\.bookings\.providersSnapshotCurrent\) return;/);
    coord.teardown(() => {});
  });

  await t.test('Astra P2-2: retained cancelBooking DELETE across suspendForHide/resumeFromHide keeps monotonic occurrenceRevSeq and rejects stale affirmative evidence', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-aba29', title: 'ABA', start: s1, end: futureIso(3) };
    const bkWait = (id) => ({
      id, provider: 'feishu', repeat: 'once', source: 'owner', title: 'ABA', created_at: futureIso(-1),
      next: { event_id: 'E-aba29', start: s1, end: futureIso(3), join_id: 'J-aba29', join_state: 'waiting' }
    });
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;

    const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-aba29');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-aba29', state: 'waiting' });
    await pJoin;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkWait('BK-del29'), bkWait('BK-other29')], futureIso(14));

    const pDel = bm.cancelBooking(h.model, 'BK-del29', 'once');
    const delReq = h.take('/api/v1/meetings/bookings/BK-del29?repeat=once');
    assert.equal(bm.suspendForHide(), true);
    bm.resumeFromHide();

    // After resume, J-aba29 transitions to failed; monotonic occurrenceRevSeq must advance beyond pre-hide rev
    const pPoll = bm.pollActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/J-aba29').resolve({ provider: 'feishu', join_id: 'J-aba29', state: 'failed', action: 'passcode', retryable: true });
    await pPoll;

    // Now the pre-hide DELETE resolves with obsolete waiting booking BK-other29
    delReq.resolve({ bookings: [bkWait('BK-other29')] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    assert.equal(await pDel, true);

    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-aba29'), true, 'stale DELETE across hide/resume must not re-record obsolete waiting mark');
  });

  await t.test('Astra P2-3: SwarmBoardModel incremental lower-bound rejects mixed old/new and replay-only pages', async () => {
    const h = createMeetingsHarness();
    const sm = new SwarmBoardModel();
    const target = { assistant: false, mid: 'm1', sid: 's1' };
    const pInit = sm.refreshBoard(h.model, target, false, 10);
    h.take('/api/v1/sessions/m1/s1/swarm?limit=10').resolve(fullBoard({
      latest_seq: 100, has_more: false,
      messages: [{ seq: 99, agent: 'a', text: 'orig-99', time: '2026-12-18T00:00:00Z' }, { seq: 100, agent: 'a', text: 'orig-100', time: '2026-12-18T00:00:01Z' }]
    }));
    await pInit;
    assert.equal(sm.board.messages[0].text, 'orig-99');

    // (a) Mixed page with seq 99 <= since_seq=100 and seq 101
    const pMix = sm.refreshBoard(h.model, target, true, 10);
    h.take('/api/v1/sessions/m1/s1/swarm?since_seq=100&limit=10').resolve(fullBoard({
      latest_seq: 101, has_more: false,
      messages: [{ seq: 99, agent: 'a', text: 'tampered', time: '2026-12-18T00:00:00Z' }, { seq: 101, agent: 'a', text: 'new', time: '2026-12-18T00:00:02Z' }]
    }));
    await pMix;
    assert.equal(sm.errorCode, 'swarm_load_failed');
    assert.equal(sm.board.messages[0].text, 'orig-99', 'cached seq 99 must remain untouched');

    // (b) Replay-only completed page
    const pRep = sm.refreshBoard(h.model, target, true, 10);
    h.take('/api/v1/sessions/m1/s1/swarm?since_seq=100&limit=10').resolve(fullBoard({
      latest_seq: 100, has_more: false,
      messages: [{ seq: 99, agent: 'a', text: 'tampered-2', time: '2026-12-18T00:00:00Z' }]
    }));
    await pRep;
    assert.equal(sm.errorCode, 'swarm_load_failed');
    assert.equal(sm.board.messages[0].text, 'orig-99');
  });

  await t.test('Astra P2-4: targeted join revisit provider unavailability enables unlock; transport error does not', async () => {
    const p1Until = futureIso(14);
    const p2Until = futureIso(28);
    const s2 = futureIso(20);
    const evP2 = { provider: 'feishu', event_id: 'E-rev29', title: 'P2', start: s2, end: futureIso(21) };
    const evZ = { provider: 'zoom', event_id: 'E-z29', title: 'Zoom', start: futureIso(2), end: futureIso(3) };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], [evZ], [], p1Until);
    await pInit;
    const pMore = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], events: [evP2], until: p2Until
    });
    await pMore;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-rev29');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, 'timeout'));
    await pAmb;

    // Transport failure on revisit must NOT falsely report provider unavailable
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], events: [evZ], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    // R32 Astra P1-1: bounded days=1 start revisit runs after non-covering prior revisit
    h.take('/api/v1/meetings/upcoming?days=1&from=' + encodeURIComponent(s2)).reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), false);

    // Authoritative revisit reporting feishu needs_grant MUST enable unlock
    const pRef2 = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], events: [evZ], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'needs_grant' }, { provider: 'zoom', calendar: 'ready' }], events: [evZ], until: p2Until
    });
    await pRef2;
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), true);
  });

  await t.test('Astra P2-5: terminal poll/cancel/404 for J1 preserve competing live J2 event state and booking row while updating J1 row', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-t29', title: 'Compete', start: s1, end: futureIso(3) };
    const bk = (id, joinId, state) => ({
      id, provider: 'feishu', repeat: 'once', source: 'owner', title: 'Compete', created_at: futureIso(-1),
      next: { event_id: 'E-t29', start: s1, end: futureIso(3), join_id: joinId, join_state: state }
    });
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-t29');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-1', state: 'waiting' });
    await pJoin;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bk('BK-1', 'J-1', 'waiting'), bk('BK-2', 'J-2', 'waiting')], futureIso(14));

    // Poll J-1 returns failed while J-2 is competing live on BK-2
    const pPoll = bm.pollActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/J-1').resolve({ provider: 'feishu', join_id: 'J-1', state: 'failed', action: 'passcode', retryable: true });
    await pPoll;
    assert.equal(bm.events[0].joinState, 'waiting', 'competing live J2 must keep occurrence waiting');
    assert.equal(bm.bookings.find((b) => b.id === 'BK-2').next.joinState, 'waiting', 'J2 booking row must remain waiting');
    assert.equal(bm.bookings.find((b) => b.id === 'BK-1').next.joinState, 'failed', 'J1 booking row updates to failed');
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-t29'), false, 'promoted J2 mark must keep occurrence protected');
  });

  await t.test('Opus P2-2, P2-4, P2-5, P2-7 & Nit-2: pre-dispatch broadening check, series promote guard, cancelBooking preserves waiting activeJoin, label separators', async () => {
    // Opus Nit-2
    assert.equal(bookings.safeMeetingJoinDisplayLabel('R&D=Q3', '', false), 'R&D=Q3');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Sync;pwd=123', 'Safe', false), 'Safe');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Sync#token=abc', '', false), '');

    // Opus P2-2 & Astra Nit-2: saveTitleRuleKeywords uses single decideRuleKeywordSave() before blockRuleBroadeningIfExcludeDraftDirty()
    const kwSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/components/KnowledgeWorkspacePage.ets'), 'utf8');
    const fnStart = kwSrc.indexOf('private saveTitleRuleKeywords(');
    const fnSlice = kwSrc.slice(fnStart, kwSrc.indexOf('private saveRuleExclusions(', fnStart));
    assert.ok(fnSlice.indexOf('decideRuleKeywordSave(') >= 0 && fnSlice.indexOf('decideRuleKeywordSave(') < fnSlice.indexOf('blockRuleBroadeningIfExcludeDraftDirty('));

    // Opus P2-5 & P2-7: cancelBooking keeps pre-existing local waiting activeJoin even when joinTransitionRevision === startJoinRev, bumps collectionRevision
    const s1 = futureIso(2);
    const bkWait = (id, joinState) => ({
      id, provider: 'feishu', repeat: 'once', source: 'owner', title: 'Keep', created_at: futureIso(-1),
      next: { event_id: 'E-k29', start: s1, end: futureIso(3), join_id: 'J-k29', join_state: joinState }
    });
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'E-k29', title: 'Keep', start: s1, end: futureIso(3) }], [], futureIso(14));
    await pInit;
    const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-k29');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-k29', state: 'waiting' });
    await pJoin;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'E-k29', title: 'Keep', start: s1, end: futureIso(3), join_state: 'waiting' }], [bkWait('BK-del', 'waiting'), bkWait('BK-keep', 'waiting')], futureIso(14));

    const revBefore = bm.collectionRevision;
    const pCancel = bm.cancelBooking(h.model, 'BK-del', 'once');
    // Server returns lagging BK-keep with join_state: '' while local activeJoin is 'waiting'
    h.take('/api/v1/meetings/bookings/BK-del?repeat=once').resolve({ bookings: [bkWait('BK-keep', '')] });
    await flushMicrotasks();
    assert.ok(bm.collectionRevision > revBefore, 'cancelBooking must bump collectionRevision');
    assert.equal(bm.bookings[0].next.joinState, 'waiting', 'local waiting activeJoin must be re-applied over lagging DELETE list');
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    assert.equal(await pCancel, true);
  });
});

test('Part A23 (R30): Regressions for Astra R29 P1-1..P1-3, P2-1..P2-7, Nits 1-2 and Opus R29 P1-1..P1-2, P2-1..P2-6, Nits 1-5', async (t) => {
  const fullBoard = (overrides = {}) => ({
    present: true,
    active: true,
    swarm: { swarm_id: 'sw-r30', title: 'R30 Board', backend: 'agy' },
    latest_seq: 0,
    has_more: false,
    truncated: false,
    members: [],
    messages: [],
    ...overrides
  });

  await t.test('Astra P1-1: uncorrelated requested-only booking join_id returning failed/cancelled/404 preserves waiting occurrence and retains barrier', async () => {
    for (const outcome of ['failed', 'cancelled', '404']) {
      const s1 = futureIso(2);
      const ev = { provider: 'feishu', event_id: 'E-req30', title: 'Waiting Occ', start: s1, end: futureIso(3) };
      const bkReq = {
        id: 'BK-req30', provider: 'feishu', repeat: 'once', source: 'owner', title: 'Waiting Occ', created_at: futureIso(-1),
        next: { event_id: 'E-req30', start: s1, end: futureIso(3), join_id: 'J-req30' }
      };
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-req30');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, 'timeout'));
      await pAmb;

      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'waiting' }], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkReq] });
      await flushMicrotasks();
      if (outcome === '404') {
        h.take('/api/v1/meetings/joins/J-req30').reject(new HttpFailure(404, 'not_found', false, false, 'gone'));
      } else {
        h.take('/api/v1/meetings/joins/J-req30').resolve({ provider: 'feishu', join_id: 'J-req30', state: outcome });
      }
      await flushMicrotasks();

      assert.equal(bm.events[0].joinState, 'waiting', `${outcome}: occurrence must remain waiting`);
      assert.equal(bm.joinReconcileRequired, true, `${outcome}: barrier must stay latched`);
      assert.equal(bm.bookingsSnapshotCurrent, false);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-req30'), false);
      assert.equal(bm.bookings[0].next.joinState, outcome === '404' ? '' : outcome);
    }
  });

  await t.test('Astra P1-2: saturated 300-event calendar triggers bounded 1-day revisit and enables unlock while protecting target occurrence', async () => {
    const p1Until = futureIso(14);
    const s2 = futureIso(20);
    const e2 = futureIso(21);
    const evFeishu = { provider: 'feishu', event_id: 'E-sat30', title: 'Dense', start: s2, end: e2 };
    const evZoom = { provider: 'zoom', event_id: 'E-z30', title: 'Zoom Free', start: futureIso(2), end: futureIso(3) };
    const cap = (prefix) => Array.from({ length: 300 }, (_, i) => ({
      provider: 'feishu', event_id: `${prefix}-${i}`, title: 'Busy', start: s2, end: e2
    }));
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], [evZoom], [], p1Until);
    await pInit;
    const pMore = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], events: [evFeishu], until: futureIso(28)
    });
    await pMore;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-sat30');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, 'timeout'));
    await pAmb;

    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], events: cap('p1'), until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], events: cap('p2'), until: futureIso(28)
    });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming?days=1&from=' + encodeURIComponent(s2)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], events: cap('d1'), until: futureIso(21)
    });
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.joinReconcileCalendarSaturated, true);
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), true);
    bm.acknowledgeUnavailableJoinReconcile();
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.joinReconcileCalendarSaturated, false);
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-sat30'), false, 'target occurrence remains protected');

    const pFresh = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], [evZoom], [], p1Until);
    await pFresh;
    assert.equal(bm.canStartOccurrenceJoin('zoom', 'E-z30'), true, 'unrelated provider joinable after saturated unlock');
  });

  await t.test('Astra P1-3 & Opus P2-4: skip-series revisit publishes ready->needs_grant provider changes, removes stale events, and bumps revisions', async () => {
    const p1Until = futureIso(14);
    const s1 = futureIso(2);
    const s2 = futureIso(20);
    const ev1 = { provider: 'feishu', event_id: 'E-p1-30', title: 'P1', start: s1, end: futureIso(3), join_state: 'waiting' };
    const ev2 = { provider: 'feishu', event_id: 'E-p2-30', title: 'P2', start: s2, end: futureIso(21), booking_id: 'BK-sr30', booking_repeat: 'series', repeating: true };
    const bk = (evId, st) => ({
      id: 'BK-sr30', provider: 'feishu', repeat: 'series', source: 'owner', title: 'Series', created_at: futureIso(-1),
      next: { event_id: evId, start: st, end: futureIso(21) }
    });
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev1], [bk('E-p2-30', s2)], p1Until);
    await pInit;
    const pMore = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev2], until: futureIso(28)
    });
    await pMore;
    const pSkip = bm.skipBookingOccurrence(h.model, 'BK-sr30', 'E-p2-30');
    h.take('/api/v1/meetings/bookings/BK-sr30/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkip;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev1], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bk('E-p1-30', s1)] });
    await flushMicrotasks();
    const colRevBefore = bm.collectionRevision;
    const dataRevBefore = bm.dataRevision;
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], events: [], until: futureIso(28)
    });
    await flushMicrotasks();
    assert.equal(bm.providers[0].calendar, 'needs_grant');
    assert.equal(bm.events.length, 0, 'non-ready provider events must be removed after skip revisit');
    assert.ok(bm.collectionRevision > colRevBefore && bm.dataRevision > dataRevBefore);
  });

  await t.test('Astra P2-1, P2-2 & Opus P1-1: dormant passcode retry restores after clean refresh; other booking_id does not confirm skip; empty joinId leaves unrelated booking untouched', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-dm30', title: 'Dormant', start: s1, end: futureIso(3) };
    const otherBk = {
      id: 'BK-other-empty', provider: 'feishu', repeat: 'series', source: 'owner', title: 'Other', created_at: futureIso(-1),
      next: { event_id: 'E-other-30', start: futureIso(5), end: futureIso(6), join_id: '', join_state: 'waiting' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [otherBk], futureIso(14));
    await pInit;
    const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-dm30');
    const postReq = h.take('/api/v1/meetings/join');
    const pMid = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [otherBk], futureIso(14));
    await pMid;
    postReq.resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
    await pJoin;
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    assert.equal(bm.hasRetryTarget(), false, 'suppressed while event-only waiting persists');
    assert.equal(bm.bookings[0].next.joinState, 'waiting', 'Opus P1-1: unrelated empty-joinId booking untouched');
    const pClean = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: '' }], [otherBk], futureIso(14));
    await pClean;
    assert.equal(bm.hasRetryTarget(), true, 'dormant passcode retry target restores on clean refresh');
    assert.equal(bm.canRetryLastJoin(), true);

    // Astra P2-2: series A skip with target E covered by BK-other must NOT falsely confirm
    const bkA = { id: 'BK-A30', provider: 'feishu', repeat: 'series', source: 'owner', title: 'A', created_at: futureIso(-1), next: { event_id: 'E-dm30', start: s1, end: futureIso(3) } };
    const pSeed = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, booking_id: 'BK-A30', booking_repeat: 'series' }], [bkA], futureIso(14));
    await pSeed;
    const pSkip = bm.skipBookingOccurrence(h.model, 'BK-A30', 'E-dm30');
    h.take('/api/v1/meetings/bookings/BK-A30/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pSkip;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, booking_id: 'BK-other', booking_repeat: 'series' }], [{ ...bkA, next: { event_id: 'E-later', start: futureIso(9), end: futureIso(10) } }], futureIso(14));
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed', 'another booking_id must not confirm series A skip');
  });

  await t.test('Astra P2-4, P2-5 & Opus P2-2: post-handoff grant rejection after ready suppresses error; transient 503 keeps valid link; DELETE promotes waiting->joined', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${h.model.connectionGeneration()}|${h.model.scope()}` };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], [], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    const openDef = deferred();
    const pLaunch = coord.launchCalendarGrant(h.model, bm.providers[0], () => ctx, () => openDef.promise);
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/ok30' });
    await flushMicrotasks();
    const pReady = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
    await pReady;
    openDef.reject(new Error('os_cancelled'));
    assert.equal(await pLaunch, false);
    assert.equal(bm.lastErrorCode, '', 'no grant failure error after provider became ready');

    // Opus P2-2: transient /upcoming 503 during grant POST keeps valid link
    const pNG = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], [], [], futureIso(14));
    await pNG;
    const pGrant = bm.requestCalendarGrant(h.model, bm.providers[0]);
    const gPost = h.take('/api/v1/meetings/calendar-grant');
    const pUp503 = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await pUp503;
    gPost.resolve({ link: 'https://auth.example.com/survive503' });
    assert.equal(await pGrant, 'https://auth.example.com/survive503');
    coord.teardown(() => {});

    // Astra P2-5: DELETE replacement reporting joined promotes local waiting activeJoin instead of regressing it
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-del30', title: 'Promote', start: s1, end: futureIso(3) };
    const bk = (id, state) => ({
      id, provider: 'feishu', repeat: 'once', source: 'owner', title: 'Promote', created_at: futureIso(-1),
      next: { event_id: 'E-del30', start: s1, end: futureIso(3), join_id: 'J-del30', join_state: state }
    });
    const bm2 = new MeetingsBookingModel();
    const h2 = createMeetingsHarness();
    const pI = bm2.refresh(h2.model);
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pI;
    const pJ = bm2.joinOccurrence(h2.model, 'feishu', 'E-del30');
    h2.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-del30', state: 'waiting' });
    await pJ;
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bk('BK-del', 'waiting'), bk('BK-keep', 'waiting')], futureIso(14));
    const pDel = bm2.cancelBooking(h2.model, 'BK-del', 'once');
    h2.take('/api/v1/meetings/bookings/BK-del?repeat=once').resolve({ bookings: [bk('BK-keep', 'joined')] });
    await flushMicrotasks();
    h2.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h2.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    assert.equal(await pDel, true);
    assert.equal(bm2.activeJoin?.state, 'joined');
    assert.equal(bm2.bookings[0].next.joinState, 'joined');
  });

  await t.test('Astra P2-6, P2-7 & Opus Nit-2: Swarm raw limit/lower-bound validation, plan clear on omitted plan, and secret label regex', async () => {
    assert.equal(bookings.safeMeetingJoinDisplayLabel('R&D=Q3', '', false), 'R&D=Q3');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Sync &access_token=abc', 'Safe', false), 'Safe');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Sync;passwd=123', '', false), '');
    assert.equal(bookings.safeMeetingJoinDisplayLabel('Sync#auth=xyz', '', false), '');

    const h = createMeetingsHarness();
    const sm = new SwarmBoardModel();
    const target = { assistant: false, mid: 'm30', sid: 's30' };
    // Initial limit=0 containing a message must be rejected
    const pBadMeta = sm.refreshBoard(h.model, target, false, 0);
    h.take('/api/v1/sessions/m30/s30/swarm?limit=0').resolve(fullBoard({
      latest_seq: 1, messages: [{ seq: 1, agent: 'a', text: 'nope', time: '2026-12-18T00:00:00Z' }]
    }));
    await pBadMeta;
    assert.equal(sm.errorCode, 'swarm_load_failed');

    // Valid initial board with plan
    const pInit = sm.refreshBoard(h.model, target, false, 500);
    h.take('/api/v1/sessions/m30/s30/swarm?limit=500').resolve(fullBoard({
      latest_seq: 600,
      plan: { goal: { title: 'G', line: 'L' }, threads: [{ id: 't1', title: 'T1', goal: 'gt', workers: ['w1'] }] },
      messages: [{ seq: 600, agent: 'a', text: 'ok', time: '2026-12-18T00:00:00Z' }]
    }));
    await pInit;
    assert.equal(sm.board.goalTitle, 'G');
    assert.equal(sm.board.threads.length, 1);

    // Oversized (>500 raw) incremental response whose evicted lowest seq <= since_seq must be rejected
    const pOver = sm.refreshBoard(h.model, target, true, 500);
    const msgs501 = [{ seq: 500, agent: 'a', text: 'low', time: '2026-12-18T00:00:00Z' }];
    for (let s = 601; s <= 1100; s += 1) {
      msgs501.push({ seq: s, agent: 'a', text: 'x', time: '2026-12-18T00:00:00Z' });
    }
    h.take('/api/v1/sessions/m30/s30/swarm?since_seq=600&limit=500').resolve(fullBoard({
      latest_seq: 1100, has_more: false, messages: msgs501
    }));
    await pOver;
    assert.equal(sm.errorCode, 'swarm_load_failed');
    assert.equal(sm.board.latestSeq, 600);

    // Same-identity incremental omitting plan clears goalTitle, goalLine, and threads
    const pNoPlan = sm.refreshBoard(h.model, target, true, 500);
    h.take('/api/v1/sessions/m30/s30/swarm?since_seq=600&limit=500').resolve(fullBoard({
      latest_seq: 601, has_more: false, messages: [{ seq: 601, agent: 'a', text: 'next', time: '2026-12-18T00:00:01Z' }]
    }));
    await pNoPlan;
    assert.equal(sm.board.goalTitle, '');
    assert.equal(sm.board.goalLine, '');
    assert.equal(sm.board.threads.length, 0);
  });
});

test('Part A24 (R31): Regressions for Astra R30 P1-1..P1-4, P2-1..P2-7 & Opus R30 P2-1..P2-5', async (t) => {
  const fullBoard = (overrides = {}) => ({
    present: true,
    active: true,
    machine_id: 'm31',
    session_id: 's31',
    latest_seq: 0,
    has_more: false,
    truncated: false,
    members: [],
    messages: [],
    swarm: { swarm_id: 'sw-r31', title: 'R31 Board', backend: 'agy' },
    ...overrides
  });

  await t.test('Astra P1-1: dense calendar pagination (>300 events) advances via last start and flags same-start/non-progress truncation', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const d1 = futureIso(1);
    const d10 = futureIso(10);
    const d14 = futureIso(14);
    const d24 = futureIso(24);
    const page1 = Array.from({ length: 300 }, (_, i) => ({
      provider: 'feishu',
      event_id: `E-d1-${i}`,
      title: `M-${i}`,
      start: i < 299 ? d1 : d10,
      end: futureIso(11)
    }));
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], page1, [], d14);
    await pInit;
    assert.equal(bm.until, d10, 'must NOT jump past remaining day10..day14 events');
    assert.equal(bm.upcomingWindowTruncated, false);
    assert.equal(bm.canLoadMoreUpcoming(), true);

    const pMore = bm.loadMoreUpcoming(h.model);
    const page2Events = [
      { provider: 'feishu', event_id: 'E-d1-299', title: 'M-299', start: d10, end: futureIso(11) },
      ...Array.from({ length: 50 }, (_, i) => ({
        provider: 'feishu',
        event_id: `E-d2-${i}`,
        title: `N-${i}`,
        start: futureIso(12),
        end: futureIso(13)
      }))
    ];
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(d10)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }],
      events: page2Events,
      until: d24
    });
    await pMore;
    assert.equal(bm.events.length, 350, 'all 350 occurrences present with overlap deduplicated');
    assert.equal(bm.until, d24);
    assert.equal(bm.upcomingWindowTruncated, false);

    // 300 same-start occurrences on Page 1 -> stop advancing & flag upcomingWindowTruncated
    const sameStartPage = Array.from({ length: 300 }, (_, i) => ({
      provider: 'feishu', event_id: `E-same-${i}`, title: 'Same', start: d1, end: futureIso(2)
    }));
    const pSame = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], sameStartPage, [], d14);
    await pSame;
    assert.equal(bm.until, '');
    assert.equal(bm.canLoadMoreUpcoming(), false);
    assert.equal(bm.upcomingWindowTruncated, true);

    // Non-progress on Page 2 (300 ongoing events with maxStart <= prevCursor) -> stop & flag truncated
    const pSeedProg = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], page1, [], d14);
    await pSeedProg;
    assert.equal(bm.upcomingWindowTruncated, false);
    const pNonProg = bm.loadMoreUpcoming(h.model);
    const stuckEvents = Array.from({ length: 300 }, (_, i) => ({
      provider: 'feishu', event_id: `E-stuck-${i}`, title: 'Stuck', start: i < 299 ? futureIso(8) : d10, end: futureIso(15)
    }));
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(d10)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: stuckEvents, until: d24
    });
    await pNonProg;
    assert.equal(bm.until, '');
    assert.equal(bm.upcomingWindowTruncated, true);

    // Verify localized truncation notice key exists in all 4 locales and is wired in KnowledgeWorkspacePage.ets
    for (const loc of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
      const json = JSON.parse(readFileSync(resolve(harmonyRoot, `entry/src/main/resources/${loc}/element/wave60_meetings_swarm.json`), 'utf8'));
      const entry = json.string.find((s) => s.name === 'meetings_upcoming_truncated');
      assert.ok(entry && entry.value.trim().length > 0, `${loc} missing meetings_upcoming_truncated`);
    }
    const pageSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/components/KnowledgeWorkspacePage.ets'), 'utf8');
    assert.match(pageSrc, /meetings\.upcoming\.truncated_notice/);
  });

  await t.test('Astra P1-2: calendar outage (/upcoming 503) unblocks unrelated booking mutations and deliberate join unlock', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-out31', title: 'Outage Target', start: s1, end: futureIso(3), repeating: false };
    const bkOther = { id: 'bk-other-31', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1) };
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkOther], futureIso(14));
    await pInit;

    // Ambiguous occurrence booking create + repeated /upcoming 503 with valid /bookings
    const pAmbBk = bm.bookOccurrence(h.model, 'feishu', 'E-out31', 'once');
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbBk;
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'cal down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkOther] });
    await flushMicrotasks();
    assert.equal(bm.reconcileRequired, false, 'global booking barrier released on valid /bookings');
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');
    assert.equal(bm.canMutateBookings(), true);

    // Unrelated cancel succeeds during outage
    const pDel = bm.cancelBooking(h.model, 'bk-other-31', 'once');
    h.take('/api/v1/meetings/bookings/bk-other-31?repeat=once').resolve({ bookings: [] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'cal down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    assert.equal(await pDel, true);

    // Unrelated typed booking succeeds during outage
    const pTyped = bm.bookTyped(h.model, 'https://meet.example.com/typed31', futureIso(4));
    h.take('/api/v1/meetings/bookings').resolve({
      id: 'bk-t31', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(0),
      next: { event_id: '', start: futureIso(4) }
    });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'cal down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({
      bookings: [{ id: 'bk-t31', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(0), next: { event_id: '', start: futureIso(4) } }]
    });
    assert.ok(await pTyped);

    // Unresolved occurrence stays blocked until clean /upcoming carries it unbooked
    bm.upcomingSnapshotCurrent = true;
    assert.equal(bm.canBookOccurrence('feishu', 'E-out31', 'once'), false, 'unresolved occurrence stays protected');
    const pClean = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pClean;
    assert.equal(bm.canBookOccurrence('feishu', 'E-out31', 'once'), true, 'unblocks once clean /upcoming confirms unbooked');

    // Ambiguous occurrence join + auto-refresh /upcoming 503 (no unlock yet) -> deliberate refresh /upcoming 503 (unlock enabled!)
    const pAmbJ = bm.joinOccurrence(h.model, 'feishu', 'E-out31');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmbJ;
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'cal down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, true);
    assert.equal(bm.joinReconcileCalendarUnavailable, false, 'auto-refresh alone does not expose outage unlock');
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), false);

    const pDelib = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'cal down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await pDelib;
    assert.equal(bm.joinReconcileCalendarUnavailable, true);
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), true);
    bm.acknowledgeUnavailableJoinReconcile();
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.joinReconcileCalendarUnavailable, false);
    assert.equal(bm.canStartJoin(), true);
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-out31'), false, 'ambiguous occurrence remains protected');
    const pOtherJoin = bm.joinByInput(h.model, 'https://meet.example.com/other31');
    h.take('/api/v1/meetings/join').resolve({ join_id: 'jn-other31', provider: 'feishu', state: 'waiting' });
    assert.equal((await pOtherJoin)?.joinId, 'jn-other31');
  });

  await t.test('Astra P1-3 & Opus P2-2: ID-less immediate failure & requested-only competing ID preserve dormant passcode retry target across 3 refreshes', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-idless31', title: 'Passcode', start: s1, end: futureIso(3) };

    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-idless31');
    const postReq = h.take('/api/v1/meetings/join');
    // Overlapping refresh reports ID-less waiting
    const pMid = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
    await pMid;
    // POST returns immediate failed (passcode) WITHOUT join_id
    postReq.resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
    await pJoin;
    // Refresh 1 still reports ID-less waiting
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
    assert.equal(bm.hasRetryTarget(), false);
    // Refresh 2 still reports ID-less waiting
    const pRef2 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
    await pRef2;
    assert.equal(bm.hasRetryTarget(), false);
    // Refresh 3 reports clean snapshot -> dormant retry target MUST restore!
    const pRef3 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: '' }], [], futureIso(14));
    await pRef3;
    assert.equal(bm.hasRetryTarget(), true, 'ID-less failed retry target survives 2 waiting refreshes');
    assert.equal(bm.canRetryLastJoin(), true);

    // Requested-only competing booking ID keeps retry target dormant (not permanently cleared)
    const bkReq = { id: 'BK-req-c31', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1), next: { event_id: 'E-idless31', start: s1, join_id: 'J-req-only' } };
    const pJoin2 = bm.joinOccurrence(h.model, 'feishu', 'E-idless31');
    const post2 = h.take('/api/v1/meetings/join');
    const pMidReq = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
    await pMidReq;
    post2.resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
    await pJoin2;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
    assert.equal(bm.hasRetryTarget(), false, 'dormant while requested-only ID present');
    const pClean2 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pClean2;
    assert.equal(bm.hasRetryTarget(), true, 'requested-only ID must NOT permanently erase retry target');

    // Confirmed (waiting) booking with distinct join_id permanently clears retry target
    const bkConf = { id: 'BK-conf-c31', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1), next: { event_id: 'E-idless31', start: s1, join_id: 'J-conf-other', join_state: 'waiting' } };
    const pJoin3 = bm.joinOccurrence(h.model, 'feishu', 'E-idless31');
    const post3 = h.take('/api/v1/meetings/join');
    const pMidConf = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkConf], futureIso(14));
    await pMidConf;
    post3.resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
    await pJoin3;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkConf], futureIso(14));
    const pClean3 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pClean3;
    assert.equal(bm.hasRetryTarget(), false, 'confirmed distinct join_id permanently clears retry target');
  });

  await t.test('Astra P1-4, Opus P2-1 & Opus P2-3: requested-only triggers narrow revisit, refuted ID is skipped on re-refresh, and skipRevisit saturation does not leak', async () => {
    for (const outcome of ['failed', 'cancelled', '404']) {
      const p1Until = futureIso(14);
      const s2 = futureIso(20);
      const e2 = futureIso(21);
      const evP2 = { provider: 'feishu', event_id: 'E-reqsat31', title: 'Dense Req', start: s2, end: e2 };
      const bkReq = { id: 'BK-reqsat31', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1), next: { event_id: 'E-reqsat31', start: s2, end: e2, join_id: 'J-dead31' } };
      const cap = (prefix) => Array.from({ length: 300 }, (_, i) => ({
        provider: 'feishu', event_id: `${prefix}-${i}`, title: 'Busy', start: s2, end: e2
      }));
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
      await pInit;
      const pMore = bm.loadMoreUpcoming(h.model);
      h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evP2], until: futureIso(28)
      });
      await pMore;
      const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-reqsat31');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, 'timeout'));
      await pAmb;

      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: cap('p1'), until: p1Until });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkReq] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }], events: cap('p2'), until: futureIso(28)
      });
      await flushMicrotasks();
      // Narrow 1-day revisit MUST fire even though bkReq gave a requested-only match!
      h.take('/api/v1/meetings/upcoming?days=1&from=' + encodeURIComponent(s2)).resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...evP2, join_state: 'waiting' }], until: futureIso(21)
      });
      await flushMicrotasks();
      if (outcome === '404') {
        h.take('/api/v1/meetings/joins/J-dead31').reject(new HttpFailure(404, 'not_found', false, false, 'gone'));
      } else {
        h.take('/api/v1/meetings/joins/J-dead31').resolve({ provider: 'feishu', join_id: 'J-dead31', state: outcome });
      }
      await flushMicrotasks();
      assert.equal(bm.joinReconcileRequired, true, `${outcome}: barrier retained`);

      // Next refresh still returns same dead requested-only J-dead31 -> MUST skip redundant GET /joins/J-dead31 (Opus P2-3)!
      const pAgain = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: cap('p1b'), until: p1Until });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkReq] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }], events: cap('p2b'), until: futureIso(28)
      });
      await flushMicrotasks();
      h.take('/api/v1/meetings/upcoming?days=1&from=' + encodeURIComponent(s2)).resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...evP2, join_state: 'waiting' }], until: futureIso(21)
      });
      await pAgain;
      assert.equal(h.queue.length, 0, `${outcome}: dead requested join_id must NOT be re-fetched`);
      assert.equal(bm.joinReconcileRequired, true);
    }

    // Uncovered saturated requested-only terminal candidate retains barrier & exposes saturated unlock
    {
      const p1Until = futureIso(14);
      const s2 = futureIso(20);
      const e2 = futureIso(21);
      const evP2 = { provider: 'feishu', event_id: 'E-uncov31', title: 'Uncov', start: s2, end: e2 };
      const bkReq = { id: 'BK-uncov31', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1), next: { event_id: 'E-uncov31', start: s2, end: e2, join_id: 'J-uncov' } };
      const cap = (prefix) => Array.from({ length: 300 }, (_, i) => ({
        provider: 'feishu', event_id: `${prefix}-${i}`, title: 'Busy', start: s2, end: e2
      }));
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
      await pInit;
      const pMore = bm.loadMoreUpcoming(h.model);
      h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evP2], until: futureIso(28)
      });
      await pMore;
      const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-uncov31');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, 'timeout'));
      await pAmb;
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: cap('u1'), until: p1Until });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkReq] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }], events: cap('u2'), until: futureIso(28)
      });
      await flushMicrotasks();
      h.take('/api/v1/meetings/upcoming?days=1&from=' + encodeURIComponent(s2)).resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }], events: cap('u3'), until: futureIso(21)
      });
      await flushMicrotasks();
      h.take('/api/v1/meetings/joins/J-uncov').resolve({ provider: 'feishu', join_id: 'J-uncov', state: 'failed' });
      await flushMicrotasks();
      assert.equal(bm.joinReconcileRequired, true, 'uncovered requested-only failure must NOT settle ambiguous join');
      assert.equal(bm.joinReconcileCalendarSaturated, true);
    }

    // Opus P2-1: saturated skipRevisit must NOT leak into unrelated join's saturation check
    {
      const p1Until = futureIso(14);
      const s2 = futureIso(20);
      const evSer = { provider: 'feishu', event_id: 'E-sr31', title: 'Ser', start: s2, end: futureIso(21), booking_id: 'BK-sr31', booking_repeat: 'series', repeating: true };
      const bkSer = { id: 'BK-sr31', provider: 'feishu', repeat: 'series', source: 'owner', created_at: futureIso(-1), next: { event_id: 'E-sr31', start: s2, end: futureIso(21) } };
      const cap = Array.from({ length: 300 }, (_, i) => ({ provider: 'feishu', event_id: `sk-${i}`, title: 'Busy', start: s2, end: futureIso(21) }));
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkSer], p1Until);
      await pInit;
      const pMore = bm.loadMoreUpcoming(h.model);
      h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evSer], until: futureIso(28)
      });
      await pMore;
      const pSkip = bm.skipBookingOccurrence(h.model, 'BK-sr31', 'E-sr31');
      h.take('/api/v1/meetings/bookings/BK-sr31/skip').reject(new HttpFailure(0, 'timeout', true, false, ''));
      await pSkip;
      // Drain the auto-refresh started by skipBookingOccurrence with /upcoming failing so reconcile stays latched
      h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, ''));
      await flushMicrotasks();
      // Simultaneously latch an ambiguous join on E-sr31 (no revisitFrom override needed — verify skipRevisit saturation doesn't leak)
      bm.joinReconcileRequired = true;
      bm.pendingUncertainJoin = { provider: 'feishu', eventId: 'E-no-revisit', start: '', end: '', pageFrom: '' };
      const pBoth = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [{ ...bkSer, next: undefined }] });
      await flushMicrotasks();
      // skipRevisit returns 300 events (saturated!)
      h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }], events: cap, until: futureIso(28)
      });
      await pBoth;
      assert.equal(bm.joinReconcileRequired, true);
      assert.equal(bm.joinReconcileCalendarSaturated, false, 'skipRevisit saturation must NOT leak into join window');
    }
  });

  await t.test('Astra P2-1 & P2-2: omitted provider does not refute in-flight grant; stale launch tap does not supersede valid grant POST', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${h.model.connectionGeneration()}|${h.model.scope()}` };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    await h.drainRefresh([
      { provider: 'feishu', calendar: 'needs_grant', grant_pending: false },
      { provider: 'zoom', calendar: 'ready' }
    ], [], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    const opened = [];
    const pGrantA = coord.launchCalendarGrant(h.model, bm.providers[0], () => ctx, async (u) => { opened.push(u); });
    const postA = h.take('/api/v1/meetings/calendar-grant');

    // Concurrent /upcoming omits feishu (transient per-provider error) and returns only zoom
    const pOmit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'zoom', calendar: 'ready' }], [], [], futureIso(14));
    await pOmit;
    assert.equal(bm.isProviderGrantRefuted('feishu'), false, 'omission is inconclusive, not refutation');

    // Stale tap on ready provider zoom must NOT supersede A's valid launch in coordinator or model
    assert.equal(bm.canActionCalendarGrant(h.model, 'zoom'), false);
    const revBefore = coord.grantLaunchRevision;
    assert.equal(await coord.launchCalendarGrant(h.model, { provider: 'zoom', calendar: 'needs_grant', grantPending: false, grantLink: '' }, () => ctx, async () => {}), false);
    assert.equal(coord.grantLaunchRevision, revBefore, 'stale tap must not bump grantLaunchRevision');

    postA.resolve({ link: 'https://auth.example.com/survive-omit' });
    assert.equal(await pGrantA, true);
    assert.deepEqual(opened, ['https://auth.example.com/survive-omit']);
    coord.teardown(() => {});
  });

  await t.test('Astra P2-3, P2-4, P2-5 & P2-7: newly-ready revisit follow-up, DELETE promotion hydrates recordingId, preflight GET clears baselineCurrent, early eviction on /bookings 503', async () => {
    // P2-3: targeted revisit reporting zoom needs_grant -> ready schedules ONE first-window refresh
    {
      const p1Until = futureIso(14);
      const s2 = futureIso(20);
      const evP2 = { provider: 'feishu', event_id: 'E-nr31', title: 'NR', start: s2, end: futureIso(21) };
      const evZoom = { provider: 'zoom', event_id: 'E-z-nr31', title: 'Zoom', start: futureIso(2), end: futureIso(3) };
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([
        { provider: 'feishu', calendar: 'ready' },
        { provider: 'zoom', calendar: 'needs_grant', grant_pending: false }
      ], [], [], p1Until);
      await pInit;
      const pMore = bm.loadMoreUpcoming(h.model);
      h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant', grant_pending: false }],
        events: [evP2], until: futureIso(28)
      });
      await pMore;
      const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-nr31');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
      await pAmb;
      h.take('/api/v1/meetings/upcoming').resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant', grant_pending: false }],
        events: [], until: p1Until
      });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
        providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
        events: [evP2], until: futureIso(28)
      });
      await flushMicrotasks();
      // Bounded follow-up first-window refresh loads zoom's events!
      await h.drainRefresh([
        { provider: 'feishu', calendar: 'ready' },
        { provider: 'zoom', calendar: 'ready' }
      ], [evZoom], [], p1Until);
      assert.equal(bm.events.length, 1);
      assert.equal(bm.events[0].eventId, 'E-z-nr31');
      assert.equal(bm.upcomingSnapshotCurrent, true);
    }

    // P2-4: DELETE promotion waiting -> joined hydrates recordingId automatically on post-DELETE refresh
    {
      const s1 = futureIso(2);
      const ev = { provider: 'feishu', event_id: 'E-hyd31', title: 'Hyd', start: s1, end: futureIso(3) };
      const bk = (id, state) => ({
        id, provider: 'feishu', repeat: 'once', source: 'owner', title: 'Hyd', created_at: futureIso(-1),
        next: { event_id: 'E-hyd31', start: s1, end: futureIso(3), join_id: 'J-hyd31', join_state: state }
      });
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pJ = bm.joinOccurrence(h.model, 'feishu', 'E-hyd31');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-hyd31', state: 'waiting' });
      await pJ;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bk('BK-d1', 'waiting'), bk('BK-d2', 'waiting')], futureIso(14));
      const pDel = bm.cancelBooking(h.model, 'BK-d1', 'once');
      h.take('/api/v1/meetings/bookings/BK-d1?repeat=once').resolve({ bookings: [bk('BK-d2', 'joined')] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'joined' }], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: [bk('BK-d2', 'joined')] });
      await flushMicrotasks();
      h.take('/api/v1/meetings/joins/J-hyd31').resolve({ provider: 'feishu', join_id: 'J-hyd31', state: 'joined', recording_id: 'rec-31' });
      assert.equal(await pDel, true);
      assert.equal(bm.activeJoin?.state, 'joined');
      assert.equal(bm.activeJoin?.recordingId, 'rec-31');
    }

    // P2-5: preflight GET failure clears baselineCurrent on MeetingsAutoJoinRulesModel
    {
      const h = createMeetingsHarness();
      const rm = new MeetingsAutoJoinRulesModel();
      const baseSet = {
        provider: 'feishu',
        rules: [
          { kind: 'organizer', on: false, keywords: [] },
          { kind: 'title', on: false, keywords: [] },
          { kind: 'accepted', on: false, keywords: [] }
        ]
      };
      const pInit = rm.refresh(h.model);
      h.take('/api/v1/meetings/rules').resolve({ sets: [baseSet] });
      await pInit;
      assert.equal(rm.baselineCurrent, true);
      const rev = rm.confirmedRevisionForProvider('feishu');
      const pSave = rm.setRuleEnabled(h.model, 'feishu', rev, 'organizer', true);
      h.take('/api/v1/meetings/rules').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      assert.equal(await pSave, null);
      assert.equal(rm.baselineCurrent, false, 'preflight GET failure must mark baselineCurrent false');
      assert.equal(rm.canMutate(), false);
    }

    // P2-7: primary refresh early eviction removes non-ready provider events even when /bookings fails
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const ev = { provider: 'feishu', event_id: 'E-ev31', title: 'Evict', start: futureIso(2), end: futureIso(3) };
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      assert.equal(bm.events.length, 1);
      const pBkFail = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], events: [], until: futureIso(14) });
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'bk down'));
      await pBkFail;
      assert.equal(bm.providers[0].calendar, 'needs_grant');
      assert.equal(bm.events.length, 0, 'obsolete events must be evicted immediately on provider downgrade');
    }
  });

  await t.test('Astra P2-6, Nit-2 & Opus P2-5: SwarmBoardModel fences known<->missing swarmId transitions and clears omitted backend', async () => {
    const h = createMeetingsHarness();
    const sm = new SwarmBoardModel();
    const target = { assistant: false, mid: 'm31', sid: 's31' };

    const pInit = sm.refreshBoard(h.model, target, false, 200);
    h.take('/api/v1/sessions/m31/s31/swarm?limit=200').resolve(fullBoard({
      latest_seq: 10, messages: [{ seq: 10, agent: 'a', text: 'first', time: '2026-12-18T00:00:00Z' }]
    }));
    await pInit;
    assert.equal(sm.board.swarmId, 'sw-r31');
    assert.equal(sm.board.backend, 'agy');

    // Same-identity incremental omitting backend clears board.backend to ''
    const pNoBackend = sm.refreshBoard(h.model, target, true, 200);
    h.take('/api/v1/sessions/m31/s31/swarm?since_seq=10&limit=200').resolve(fullBoard({
      latest_seq: 11, swarm: { swarm_id: 'sw-r31', title: 'R31 Board' },
      messages: [{ seq: 11, agent: 'a', text: 'no-be', time: '2026-12-18T00:00:01Z' }]
    }));
    await pNoBackend;
    assert.equal(sm.board.backend, '');

    // Known -> missing swarmId on same machine with non-regressing seq triggers fresh tail fetch
    const pKnownToMissing = sm.refreshBoard(h.model, target, true, 200);
    h.take('/api/v1/sessions/m31/s31/swarm?since_seq=11&limit=200').resolve(fullBoard({
      latest_seq: 12, swarm: {}, messages: [{ seq: 12, agent: 'a', text: 'anon', time: '2026-12-18T00:00:02Z' }]
    }));
    await flushMicrotasks();
    h.take('/api/v1/sessions/m31/s31/swarm?limit=200').resolve(fullBoard({
      latest_seq: 12, swarm: {}, messages: [{ seq: 12, agent: 'a', text: 'anon-fresh', time: '2026-12-18T00:00:02Z' }]
    }));
    await pKnownToMissing;
    assert.equal(sm.board.swarmId, '');
    assert.equal(sm.board.messages.length, 1);
    assert.equal(sm.board.messages[0].text, 'anon-fresh');

    // Missing -> known swarmId on same machine with non-regressing seq triggers fresh tail fetch
    const pMissingToKnown = sm.refreshBoard(h.model, target, true, 200);
    h.take('/api/v1/sessions/m31/s31/swarm?since_seq=12&limit=200').resolve(fullBoard({
      latest_seq: 13, swarm: { swarm_id: 'sw-new31', title: 'New' },
      messages: [{ seq: 13, agent: 'a', text: 'new', time: '2026-12-18T00:00:03Z' }]
    }));
    await flushMicrotasks();
    h.take('/api/v1/sessions/m31/s31/swarm?limit=200').resolve(fullBoard({
      latest_seq: 13, swarm: { swarm_id: 'sw-new31', title: 'New' },
      messages: [{ seq: 13, agent: 'a', text: 'new-fresh', time: '2026-12-18T00:00:03Z' }]
    }));
    await pMissingToKnown;
    assert.equal(sm.board.swarmId, 'sw-new31');
    assert.equal(sm.board.messages.length, 1);
    assert.equal(sm.board.messages[0].text, 'new-fresh');

    // Confirmed same-swarm machine migration still merges incrementally
    const pMigrate = sm.refreshBoard(h.model, target, true, 200);
    h.take('/api/v1/sessions/m31/s31/swarm?since_seq=13&limit=200').resolve(fullBoard({
      machine_id: 'm32', latest_seq: 14, swarm: { swarm_id: 'sw-new31', title: 'New' },
      messages: [{ seq: 14, agent: 'a', text: 'migrated', time: '2026-12-18T00:00:04Z' }]
    }));
    await pMigrate;
    assert.equal(sm.board.machineId, 'm32');
    assert.equal(sm.board.messages.length, 2);
  });
});

test('Part A25 (R32): Regressions for Astra R31 P1-1..P1-3, P2-1..P2-6, Nits 1-3 & Opus R31 P2-1..P2-5', async (t) => {
  await t.test('Astra P1-1: rescheduled 3-page occurrence updates provenance, runs unsaturated start revisit, and exposes escape hatch', async () => {
    const p1Until = futureIso(14);
    const p2Until = futureIso(28);
    const p3Until = futureIso(42);
    const oldStart = futureIso(20);
    const oldEnd = futureIso(21);
    const newStart = futureIso(30);
    const newEnd = futureIso(31);
    const evOld = { provider: 'feishu', event_id: 'E-resch32', title: 'Moved', start: oldStart, end: oldEnd };
    const evNew = { provider: 'feishu', event_id: 'E-resch32', title: 'Moved', start: newStart, end: newEnd };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    await pInit;
    const pLoad2 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evOld], until: p2Until
    });
    await pLoad2;
    const pLoad3 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p2Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evNew], until: p3Until
    });
    await pLoad3;

    // Ambiguous join MUST revisit page-3 (p2Until), NOT stale page-2 (p1Until)!
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-resch32');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, 'timeout'));
    await pAmb;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    // Force unsaturated non-covering response on page-3 revisit -> MUST trigger bounded days=1 start revisit!
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p2Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(29)
    });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming?days=1&from=' + encodeURIComponent(newStart)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: newStart
    });
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, true);

    // Deliberate refresh with still-uncovered unsaturated revisit MUST enable protected escape hatch
    const pDelib = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p2Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(29)
    });
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming?days=1&from=' + encodeURIComponent(newStart)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: newStart
    });
    await pDelib;
    assert.equal(bm.joinReconcileCalendarUnavailable, true);
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), true);
    bm.acknowledgeUnavailableJoinReconcile();
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-resch32'), false, 'target stays protected');
  });

  await t.test('Astra P1-2: submitBooking and skipBookingOccurrence ACKs publish affirmative join evidence before invalidating freshness', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-ack32', title: 'Ack', start: s1, end: futureIso(3), repeating: true };

    // Case 1: submitBooking ACK with requested-only join_id suppresses passcode retry despite failed follow-up refresh, restores on clean refresh
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pFail = bm.joinOccurrence(h.model, 'feishu', 'E-ack32');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
      await pFail;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      assert.equal(bm.canRetryLastJoin(), true);

      const pBk = bm.bookOccurrence(h.model, 'feishu', 'E-ack32', 'once');
      h.take('/api/v1/meetings/bookings').resolve({
        id: 'BK-ack-req', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(0),
        next: { event_id: 'E-ack32', start: s1, end: futureIso(3), join_id: 'J-ack-req' }
      });
      await flushMicrotasks();
      h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      await pBk;
      assert.equal(bm.hasRetryTarget(), false, 'requested-only ACK suppresses retry immediately');
      assert.equal(bm.canRetryLastJoin(), false);
      const pClean = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pClean;
      assert.equal(bm.hasRetryTarget(), true, 'requested-only ACK restores on clean refresh');
    }

    // Case 2: skipBookingOccurrence ACK with confirmed distinct waiting join_id permanently clears failed retry target
    {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const s2 = futureIso(4);
      const ev2 = { provider: 'feishu', event_id: 'E-ack-next', title: 'Next', start: s2, end: futureIso(5), repeating: true };
      const bkSer = {
        id: 'BK-ser32', provider: 'feishu', repeat: 'series', source: 'owner', created_at: futureIso(-1),
        next: { event_id: 'E-ack32', start: s1, end: futureIso(3) }
      };
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev, ev2], [bkSer], futureIso(14));
      await pInit;
      const pFail = bm.joinOccurrence(h.model, 'feishu', 'E-ack-next');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', state: 'failed', action: 'passcode', retryable: true });
      await pFail;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev, ev2], [bkSer], futureIso(14));
      assert.equal(bm.canRetryLastJoin(), true);

      const pSkip = bm.skipBookingOccurrence(h.model, 'BK-ser32', 'E-ack32');
      h.take('/api/v1/meetings/bookings/BK-ser32/skip').resolve({
        id: 'BK-ser32', provider: 'feishu', repeat: 'series', source: 'owner', created_at: futureIso(-1),
        next: { event_id: 'E-ack-next', start: s2, end: futureIso(5), join_id: 'J-skip-conf', join_state: 'waiting' }
      });
      await flushMicrotasks();
      h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').resolve({ bookings: 'malformed' });
      await pSkip;
      assert.equal(bm.hasRetryTarget(), false);
      assert.equal(bm.canRetryLastJoin(), false);
      const pClean = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev2], [], futureIso(14));
      await pClean;
      assert.equal(bm.hasRetryTarget(), false, 'confirmed distinct join_id from skip ACK permanently clears retry target');
    }
  });

  await t.test('Astra P1-3: ambiguous typed join unlocks on deliberate refresh after /bookings 503 or malformed response', async () => {
    for (const mode of ['503', 'malformed']) {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pAmb = bm.joinByInput(h.model, 'https://meet.example.com/typed32');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
      await pAmb;
      assert.equal(bm.joinReconcileRequired, true);
      assert.equal(bm.canReleaseUnavailableJoinReconcile(), false);

      const pBg = bm.refresh(h.model, 14, true);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(14) });
      await flushMicrotasks();
      if (mode === '503') {
        h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      } else {
        h.take('/api/v1/meetings/bookings').resolve({ bookings: 'bad' });
      }
      await pBg;
      assert.equal(bm.joinReconcileBookingsUnavailable, false, `${mode}: background refresh does not expose unlock`);

      const pExp = bm.refresh(h.model);
      h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(14) });
      await flushMicrotasks();
      if (mode === '503') {
        h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      } else {
        h.take('/api/v1/meetings/bookings').resolve({ bookings: 'bad' });
      }
      await pExp;
      assert.equal(bm.joinReconcileBookingsUnavailable, true, `${mode}: deliberate refresh exposes bookings-unavailable unlock`);
      assert.equal(bm.canReleaseUnavailableJoinReconcile(), true);
      bm.acknowledgeUnavailableJoinReconcile();
      assert.equal(bm.joinReconcileRequired, false);
      assert.equal(bm.joinUnconfirmedNotice, true);
      assert.equal(bm.canStartJoin(), true);
    }
  });

  await t.test('Astra P2-1 & Nit-2: refuted requested join ID ignored consistently; covered 404 cleans row; confirmed same ID still honored; capped at 16', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-ref32', title: 'Refuted', start: s1, end: futureIso(3) };
    const bkReq = {
      id: 'BK-ref32', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-ref32', start: s1, end: futureIso(3), join_id: 'J-ref32' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-ref32');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkReq] });
    await flushMicrotasks();
    // Covered requested-only 404 cleans booking row, records refutation, and allows explicit release
    h.take('/api/v1/meetings/joins/J-ref32').reject(new HttpFailure(404, 'not_found', false, false, 'gone'));
    await flushMicrotasks();
    assert.equal(bm.bookings[0].next.joinId, '');
    const pExp = bm.refresh(h.model);
    // Lagging server still returns the same refuted requested-only J-ref32!
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
    await pExp;
    assert.equal(bm.joinReconcileRequired, false, 'refuted ID skipped so covered release succeeds');
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-ref32'), true, 'refuted requested-only ID must NOT block occurrence action');

    // Same ID later confirmed `waiting` IS still honored!
    const bkConf = { ...bkReq, next: { ...bkReq.next, join_state: 'waiting' } };
    const pConf = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkConf], futureIso(14));
    await pConf;
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-ref32'), false);
  });

  await t.test('Astra P2-2: transient provider omission in loadMoreUpcoming keeps healthy provider pagination advancing', async () => {
    const p1Until = futureIso(14);
    const p2Until = futureIso(28);
    const evF = { provider: 'feishu', event_id: 'E-f32', title: 'F', start: futureIso(2), end: futureIso(3) };
    const evZ = { provider: 'zoom', event_id: 'E-z32', title: 'Z', start: futureIso(20), end: futureIso(21) };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], [evF], [], p1Until);
    await pInit;
    const pMore = bm.loadMoreUpcoming(h.model);
    // Page 2 omits feishu due to transient per-provider error; zoom succeeds
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'zoom', calendar: 'ready' }], events: [evZ], until: p2Until
    });
    await pMore;
    assert.equal(h.queue.length, 0, 'transient omission must NOT trigger destructive first-window refresh');
    assert.equal(bm.events.length, 1);
    assert.equal(bm.events[0].eventId, 'E-z32');
    assert.equal(bm.until, p2Until);
    assert.equal(bm.canLoadMoreUpcoming(), true);
  });

  await t.test('Astra P2-3 & Nit-1: direct calendar passcode repair for once/series bookings and cause-neutral truncation notice', async () => {
    const s1 = futureIso(2);
    const bkOnce = {
      id: 'BK-rp-once', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      passcode_unreadable: true, next: { event_id: 'E-rp1', start: s1, end: futureIso(3) }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkOnce], futureIso(14));
    await pInit;
    assert.equal(bm.canRepairBookingPasscode('BK-rp-once', 'feishu', 'once', 'E-rp1'), true);
    const pRepair = bm.repairCalendarBookingPasscode(h.model, 'BK-rp-once', 'feishu', 'once', 'E-rp1', '654321');
    const req = h.take('/api/v1/meetings/bookings');
    assert.equal(req.method, 'POST');
    assert.deepEqual(req.body, { provider: 'feishu', event_id: 'E-rp1', repeat: 'once', passcode: '654321' });
    req.resolve({ ...bkOnce, passcode_unreadable: false });
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [{ ...bkOnce, passcode_unreadable: false }], futureIso(14));
    assert.equal((await pRepair)?.passcodeUnreadable, false);

    // Still-unreadable ACK routes to reconcile
    const pInit2 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkOnce], futureIso(14));
    await pInit2;
    const pBadRepair = bm.repairCalendarBookingPasscode(h.model, 'BK-rp-once', 'feishu', 'once', 'E-rp1', '999999');
    h.take('/api/v1/meetings/bookings').resolve({ ...bkOnce, passcode_unreadable: true });
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkOnce], futureIso(14));
    assert.equal(await pBadRepair, null);

    for (const loc of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
      const data = JSON.parse(readFileSync(resolve(harmonyRoot, `entry/src/main/resources/${loc}/element/wave60_meetings_swarm.json`), 'utf8'));
      const trunc = data.string.find((s) => s.name === 'meetings_upcoming_truncated');
      assert.ok(trunc && !/overlap|重叠|重複/i.test(trunc.value), `${loc} truncation notice should be cause-neutral`);
      assert.ok(data.string.find((s) => s.name === 'meetings_booking_repair_passcode'));
      assert.ok(data.string.find((s) => s.name === 'meetings_booking_save_passcode'));
    }
    const pageSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/components/KnowledgeWorkspacePage.ets'), 'utf8');
    assert.match(pageSrc, /meetings\.booking\.repair_passcode\./);
  });

  await t.test('Astra P2-4 & P2-6: retained fallback grant link survives openLink rejection; poll completion tokens prevent overlap across lifecycles', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    let nextTimerId = 1;
    const timers = new Map();
    const fakeScheduler = {
      setTimeout: (fn, ms) => { const id = nextTimerId++; timers.set(id, { id, fn, ms }); return id; },
      clearTimeout: (id) => { timers.delete(id); }
    };
    const coord = new MeetingsSessionCoordinator(bm, rm, fakeScheduler);
    let ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: `${h.model.connectionGeneration()}|${h.model.scope()}` };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], [], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();

    // P2-4: grant POST succeeds, openLink rejects -> retained link reused without second POST, pruned on ready
    const pFailOpen = coord.launchCalendarGrant(h.model, bm.providers[0], () => ctx, async () => { throw new Error('os_denied'); });
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/retained32' });
    assert.equal(await pFailOpen, false);
    assert.equal(bm.retainedGrantLinkForProvider('feishu'), 'https://auth.example.com/retained32');
    const reopened = [];
    const okReuse = await coord.launchCalendarGrant(h.model, bm.providers[0], () => ctx, async (u) => { reopened.push(u); });
    assert.equal(okReuse, true);
    assert.deepEqual(reopened, ['https://auth.example.com/retained32']);
    assert.equal(h.queue.length, 0, 'retained fallback link must not issue a second grant POST');

    // P2-6: lifecycle-1 grant poll resolving AFTER hide->resume->lifecycle-2 poll started must NOT clear lifecycle-2 flag
    const fireFirstTimer = () => {
      const entry = timers.entries().next().value;
      assert.ok(entry, 'expected scheduled timer');
      timers.delete(entry[0]);
      entry[1].fn();
    };
    fireFirstTimer();
    const lc1Up = h.take('/api/v1/meetings/upcoming');
    ctx = { ...ctx, visible: false };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    ctx = { ...ctx, visible: true };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {}, () => ctx);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], [], [], futureIso(14));
    h.take('/api/v1/meetings/rules').resolve({ sets: [] });
    await flushMicrotasks();
    fireFirstTimer();
    const lc2Up = h.take('/api/v1/meetings/upcoming');
    lc1Up.reject(new HttpFailure(503, 'unavailable', false, false, 'stale'));
    await flushMicrotasks();
    // Resolve lc2 cleanly; no duplicate overlapping timer should have been armed while lc2 was running
    assert.equal(timers.size, 0, 'stale lc1 completion must not arm overlapping timer while lc2 in flight');
    lc2Up.resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    assert.equal(bm.retainedGrantLinkForProvider('feishu'), '', 'ready transition prunes retained grant link');
    coord.teardown(() => {});
  });

  await t.test('Astra P2-5 & Opus P2-1: Swarm same-page duplicate seq newer-copy-wins and fresh tail reconciliation; joined->terminal clears barrier cleanly', async () => {
    const h = createMeetingsHarness();
    const sm = new SwarmBoardModel();
    const target = { assistant: false, mid: 'm32', sid: 's32' };
    const pInit = sm.refreshBoard(h.model, target, false, 200);
    h.take('/api/v1/sessions/m32/s32/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm32', session_id: 's32', latest_seq: 1, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-32', title: 'S32' },
      messages: [{ seq: 1, agent: 'a', text: 'seed', time: '2026-12-18T00:00:00Z' }]
    });
    await pInit;
    // Duplicate seq=2 split across limit=1 pages: incremental skips second copy, fresh tail reconciles newer copy
    const pInc = sm.refreshBoard(h.model, target, true, 1);
    h.take('/api/v1/sessions/m32/s32/swarm?since_seq=1&limit=1').resolve({
      present: true, active: true, machine_id: 'm32', session_id: 's32', latest_seq: 3, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-32', title: 'S32' },
      messages: [{ seq: 2, agent: 'a', text: 'orig', time: '2026-12-18T00:00:01Z' }]
    });
    await flushMicrotasks();
    h.take('/api/v1/sessions/m32/s32/swarm?since_seq=2&limit=1').resolve({
      present: true, active: true, machine_id: 'm32', session_id: 's32', latest_seq: 3, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-32', title: 'S32' },
      messages: [{ seq: 3, agent: 'a', text: 'three', time: '2026-12-18T00:00:02Z' }]
    });
    await pInc;
    const pTail = sm.refreshBoard(h.model, target, false, 200);
    h.take('/api/v1/sessions/m32/s32/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm32', session_id: 's32', latest_seq: 3, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-32', title: 'S32' },
      messages: [
        { seq: 2, agent: 'a', text: 'orig', time: '2026-12-18T00:00:01Z' },
        { seq: 2, agent: 'a', text: 'replacement', time: '2026-12-18T00:00:01Z' },
        { seq: 3, agent: 'a', text: 'three', time: '2026-12-18T00:00:02Z' }
      ]
    });
    await pTail;
    assert.equal(sm.board.messages.find((m) => m.seq === 2)?.text, 'replacement');

    // Opus P2-1: correlated joined match recovering terminal cancelled via hydrateJoinedDetail clears barrier cleanly
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-jt32', title: 'JT', start: s1, end: futureIso(3) };
    const bkJ = {
      id: 'BK-jt32', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-jt32', start: s1, end: futureIso(3), join_id: 'J-jt32', join_state: 'joined' }
    };
    const hm = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pSeed = bm.refresh(hm.model);
    await hm.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pSeed;
    const pAmb = bm.joinOccurrence(hm.model, 'feishu', 'E-jt32');
    hm.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    hm.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'joined' }], until: futureIso(14) });
    await flushMicrotasks();
    hm.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
    await flushMicrotasks();
    hm.take('/api/v1/meetings/joins/J-jt32').resolve({ provider: 'feishu', join_id: 'J-jt32', state: 'cancelled' });
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.activeJoin?.state, 'cancelled');
  });
});

test('Part A26 (R33): Regressions for Astra R32 P1-1..P1-4, P2-1..P2-7 & Opus R32 P1-1, P2-1..P2-4', async (t) => {
  await t.test('Astra P1-1: bookings outage (thrown & malformed) unlocks occurrence joins across ready, unavailable & omitted providers', async () => {
    for (const mode of ['503', 'malformed']) {
      for (const provState of ['ready', 'unavailable', 'omitted']) {
        const s1 = futureIso(2);
        const ev = { provider: 'feishu', event_id: 'E-bkout33', title: 'BO', start: s1, end: futureIso(3) };
        const h = createMeetingsHarness();
        const bm = new MeetingsBookingModel();
        const pInit = bm.refresh(h.model);
        await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
        await pInit;

        const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-bkout33');
        h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
        await pAmb;
        assert.equal(bm.joinReconcileRequired, true);
        assert.equal(bm.canReleaseUnavailableJoinReconcile(), false);

        const providers = provState === 'omitted'
          ? [{ provider: 'zoom', calendar: 'ready' }]
          : [{ provider: 'feishu', calendar: provState === 'ready' ? 'ready' : 'needs_grant' }];
        // Drain the automatic background refresh started by beginUncertainJoinReconciliation()
        h.take('/api/v1/meetings/upcoming').resolve({ providers, events: provState === 'ready' ? [ev] : [], until: futureIso(14) });
        await flushMicrotasks();
        if (mode === '503') {
          h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
        } else {
          h.take('/api/v1/meetings/bookings').resolve({ bookings: 'bad' });
        }
        await flushMicrotasks();
        assert.equal(bm.joinReconcileBookingsUnavailable, false, `${mode}/${provState}: bg refresh must not latch`);
        assert.equal(bm.canReleaseUnavailableJoinReconcile(), false);

        // Deliberate refresh with early /upcoming affirmative evidence + failing /bookings unlocks unrelated joins
        const upEv = provState === 'ready' ? [{ ...ev, join_state: 'waiting' }] : [];
        const pExp = bm.refresh(h.model);
        h.take('/api/v1/meetings/upcoming').resolve({ providers, events: upEv, until: futureIso(14) });
        await flushMicrotasks();
        if (mode === '503') {
          h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
        } else {
          h.take('/api/v1/meetings/bookings').resolve({ bookings: 'bad' });
        }
        await pExp;
        assert.equal(bm.joinReconcileBookingsUnavailable, true, `${mode}/${provState}: deliberate refresh latches bookings-unavailable`);
        assert.equal(bm.canReleaseUnavailableJoinReconcile(), true);
        bm.acknowledgeUnavailableJoinReconcile();
        assert.equal(bm.joinReconcileRequired, false);
        assert.equal(bm.joinUnconfirmedNotice, true);
        assert.equal(bm.canStartJoin(), true, `${mode}/${provState}: unrelated joins unlocked`);
      }
    }
  });

  await t.test('Astra P1-2: booking POST (including empty event_id) and Skip ACKs promote waiting active join & fence stale polls', async () => {
    for (const pathKind of ['post_with_event', 'post_empty_event', 'skip']) {
      const s1 = futureIso(2);
      const ev = { provider: 'feishu', event_id: 'E-prom33', title: 'Prom', start: s1, end: futureIso(3), repeating: pathKind === 'skip' };
      const bkInit = {
        id: 'BK-prom33', provider: 'feishu', repeat: pathKind === 'skip' ? 'series' : 'once', source: 'owner', created_at: futureIso(-1),
        next: { event_id: 'E-prom33', start: s1, end: futureIso(3) }
      };
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], pathKind === 'skip' ? [bkInit] : [], futureIso(14));
      await pInit;
      const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-prom33');
      h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-prom33', state: 'waiting' });
      await pJoin;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], pathKind === 'skip' ? [bkInit] : [], futureIso(14));
      assert.equal(bm.activeJoin?.state, 'waiting');

      // Start an in-flight pre-ACK poll that will return stale `failed` after ACK promotes to `joined`
      const pOldPoll = bm.pollActiveJoin(h.model);
      const oldPollReq = h.take('/api/v1/meetings/joins/J-prom33');

      // For skip, model skipping an earlier occurrence so `updated.next` is the active occurrence `E-prom33` itself.
      const ackNextEventId = pathKind === 'post_empty_event' ? '' : 'E-prom33';
      const bkJoined = {
        id: 'BK-prom33', provider: 'feishu', repeat: pathKind === 'skip' ? 'series' : 'once', source: 'owner', created_at: futureIso(-1),
        next: { event_id: ackNextEventId, start: s1, end: futureIso(3), join_id: 'J-prom33', join_state: 'joined' }
      };
      let pMut;
      if (pathKind === 'skip') {
        pMut = bm.skipBookingOccurrence(h.model, 'BK-prom33', 'E-prom33-prev');
        h.take('/api/v1/meetings/bookings/BK-prom33/skip').resolve(bkJoined);
      } else if (pathKind === 'post_empty_event') {
        pMut = bm.bookTyped(h.model, 'https://meet.example.com/prom33', s1);
        h.take('/api/v1/meetings/bookings').resolve(bkJoined);
      } else {
        pMut = bm.bookOccurrence(h.model, 'feishu', 'E-prom33', 'once');
        h.take('/api/v1/meetings/bookings').resolve(bkJoined);
      }
      await flushMicrotasks();
      assert.equal(bm.activeJoin?.state, 'joined', `${pathKind}: ACK must immediately promote waiting -> joined`);

      // Delayed pre-ACK poll returning failed must NOT regress promoted joined state
      oldPollReq.resolve({ provider: 'feishu', join_id: 'J-prom33', state: 'failed' });
      await pOldPoll;
      assert.equal(bm.activeJoin?.state, 'joined', `${pathKind}: stale pre-ACK poll fenced`);

      // Follow-up refresh fails on /upcoming & /bookings -> joined state survives
      h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      await flushMicrotasks();
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      await pMut;
      assert.equal(bm.activeJoin?.state, 'joined', `${pathKind}: survives failed follow-up refresh`);
    }
  });

  await t.test('Astra P1-3 & P2-6: requested refutation survives next immediate passcode failure & suppresses requested badge; covered terminal refutes', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-rf33', title: 'RF', start: s1, end: futureIso(3) };
    const bkReq = {
      id: 'BK-rf33', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-rf33', start: s1, end: futureIso(3), join_id: 'J-rf33-old' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-rf33');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14) });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkReq] });
    await flushMicrotasks();
    // Covered requested-only terminal failed records refutation & clears barrier
    h.take('/api/v1/meetings/joins/J-rf33-old').resolve({ provider: 'feishu', join_id: 'J-rf33-old', state: 'failed' });
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, false);

    // Lagging refresh still returns requested-only J-rf33-old -> UI badge suppressed
    const pLag = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
    await pLag;
    assert.equal(bm.effectiveBookingJoinStatusKey(bm.bookings[0]), '', 'refuted requested-only ID must not render Join requested badge');
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-rf33'), true);

    // New join attempt fails immediately with action=passcode (bumps occurrenceJoinRevision!)
    const pPassFail = bm.joinOccurrence(h.model, 'feishu', 'E-rf33');
    h.take('/api/v1/meetings/join').resolve({
      provider: 'feishu', join_id: 'J-rf33-new', state: 'failed', reason: 'wrong_passcode', action: 'passcode', retryable: true
    });
    await pPassFail;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
    assert.equal(bm.canRetryLastJoin(), true, 'refuted J-rf33-old must NOT resurrect after occurrenceJoinRevision bump');
    assert.equal(bm.effectiveBookingJoinStatusKey(bm.bookings[0]), '', 'badge remains suppressed');

    // If J-rf33-old later becomes CONFIRMED waiting, it clears the refutation and renders waiting badge
    const bkConf = { ...bkReq, next: { ...bkReq.next, join_state: 'waiting' } };
    const pConf = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkConf], futureIso(14));
    await pConf;
    assert.equal(bm.effectiveBookingJoinStatusKey(bm.bookings[0]), 'meetings_join_state_waiting');
  });

  await t.test('Astra P1-4, P2-4, P2-5 & Opus P2-1: passcode_unreadable strict bool, whitespace preserved, correlated repair ID & ambiguous repair reconcile', async () => {
    const baseRaw = {
      id: 'BK-r33', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-r33', start: futureIso(2), end: futureIso(3) }
    };
    assert.equal(bookings.parseAuthoritativeMeetingBooking(baseRaw)?.passcodeUnreadable, false);
    assert.equal(bookings.parseAuthoritativeMeetingBooking({ ...baseRaw, passcode_unreadable: true })?.passcodeUnreadable, true);
    assert.equal(bookings.parseAuthoritativeMeetingBooking({ ...baseRaw, passcode_unreadable: false })?.passcodeUnreadable, false);
    for (const bad of ['true', 'false', 1, 0, null, {}, []]) {
      assert.equal(bookings.parseAuthoritativeMeetingBooking({ ...baseRaw, passcode_unreadable: bad }), null, `reject non-boolean ${JSON.stringify(bad)}`);
    }

    const bkLost = { ...baseRaw, passcode_unreadable: true };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkLost], futureIso(14));
    await pInit;

    // Whitespace-only rejected
    assert.equal(await bm.repairCalendarBookingPasscode(h.model, 'BK-r33', 'feishu', 'once', 'E-r33', '   '), null);
    assert.equal(h.queue.length, 0);

    // Boundary whitespace preserved on wire
    const pKeepWs = bm.repairCalendarBookingPasscode(h.model, 'BK-r33', 'feishu', 'once', 'E-r33', '  1234  ');
    const reqWs = h.take('/api/v1/meetings/bookings');
    assert.equal(reqWs.body.passcode, '  1234  ', 'boundary whitespace must not be trimmed');
    // Different booking ID ACK -> rejected as booking_rebooked + refresh
    reqWs.resolve({ ...baseRaw, id: 'BK-replaced', passcode_unreadable: false });
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkLost], futureIso(14));
    assert.equal(await pKeepWs, null);
    assert.equal(bm.lastErrorCode, 'booking_rebooked');

    // Ambiguous repair reconciles ONLY on same booking ID with passcodeUnreadable === false
    const pAmb = bm.repairCalendarBookingPasscode(h.model, 'BK-r33', 'feishu', 'once', 'E-r33', '5678');
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmb;
    assert.equal(bm.reconcileRequired, true);
    // Replacement ID does NOT confirm (drain auto-refresh triggered on ambiguous error)
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [{ ...baseRaw, id: 'BK-other', passcode_unreadable: false }], futureIso(14));
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // Same ID with passcodeUnreadable === false DOES confirm
    const pInit2 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkLost], futureIso(14));
    await pInit2;
    const pAmb2 = bm.repairCalendarBookingPasscode(h.model, 'BK-r33', 'feishu', 'once', 'E-r33', '5678');
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmb2;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [{ ...baseRaw, passcode_unreadable: false }], futureIso(14));
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.lastErrorCode, '');
  });

  await t.test('Opus P1-1 & Astra P2-3: retained grant link pruned on needs_grant && !grantPending, prefers server link, and expires after 15m TTL', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], [], [], futureIso(14));
    await pInit;
    const pPost = bm.requestCalendarGrant(h.model, bm.providers[0]);
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/g1' });
    assert.equal(await pPost, 'https://auth.example.com/g1');
    assert.equal(bm.retainedGrantLinkForProvider('feishu'), 'https://auth.example.com/g1');

    // Transient omission preserves retained link
    const pOmit = bm.refresh(h.model);
    await h.drainRefresh([], [], [], futureIso(14));
    await pOmit;
    // Server says needs_grant && grant_pending: true with newer link -> prefers newer server link
    const pNew = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/g2' }], [], [], futureIso(14));
    await pNew;
    assert.equal(bm.retainedGrantLinkForProvider('feishu'), 'https://auth.example.com/g2');

    // Server says needs_grant && grant_pending: false -> prunes retained link, next action POSTs fresh
    const pDropped = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], [], [], futureIso(14));
    await pDropped;
    assert.equal(bm.retainedGrantLinkForProvider('feishu'), '', 'needs_grant && !grantPending must prune retained link');
    const pRePost = bm.requestCalendarGrant(h.model, bm.providers[0]);
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/g3' });
    assert.equal(await pRePost, 'https://auth.example.com/g3');

    // TTL expiry after 15 minutes forces fresh POST
    const origNow = Date.now;
    try {
      Date.now = () => origNow() + 16 * 60 * 1000;
      assert.equal(bm.retainedGrantLinkForProvider('feishu'), '', 'expired retained link returns empty');
      const pTtlPost = bm.requestCalendarGrant(h.model, bm.providers[0]);
      h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/g4' });
      assert.equal(await pTtlPost, 'https://auth.example.com/g4');
    } finally {
      Date.now = origNow;
    }
  });

  await t.test('Astra P2-1, P2-2 & Opus P2-3, P2-4: ready->omitted->ready keeps pages, rescheduled merge re-sorts & clears provenance, null primary skips start revisit', async () => {
    const p1 = futureIso(14);
    const p2 = futureIso(28);
    const p3 = futureIso(42);
    const evA1 = { provider: 'feishu', event_id: 'A1', title: 'A1', start: futureIso(2), end: futureIso(3) };
    const evA2 = { provider: 'feishu', event_id: 'A2', title: 'A2', start: futureIso(20), end: futureIso(21) };
    const evA3 = { provider: 'feishu', event_id: 'A3', title: 'A3', start: futureIso(32), end: futureIso(33) };
    const evA1Moved = { provider: 'feishu', event_id: 'A1', title: 'A1', start: futureIso(35), end: futureIso(36) };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const initP = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], [evA1], [], p1);
    await initP;

    const m2 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evA2], until: p2
    });
    await m2;
    assert.equal(h.queue.length, 0);

    const m3 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p2)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }],
      events: [evA3, evA1Moved], until: p3
    });
    await m3;
    assert.equal(h.queue.length, 0, 'ready->omitted->ready must NOT reset pagination');
    assert.deepEqual(bm.events.map((e) => e.eventId), ['A2', 'A3', 'A1'], 'rescheduled overlapping event re-sorted chronologically');
    assert.equal(bm.occurrencePageFrom.get('feishu:A1'), p2);

    // First-window refresh clears stale provenance
    const rReset = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evA2], [], p1);
    await rReset;
    assert.equal(bm.occurrencePageFrom.size, 0, 'first-window refresh clears occurrencePageFrom');

    // Conversely, needs_grant -> omitted -> ready DOES trigger a first-window refresh
    const rNg = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'needs_grant' }], [evA2], [], p1);
    await rNg;
    const ng2 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p2
    });
    await ng2;
    assert.equal(h.queue.length, 0);
    const ng3 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p2)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], events: [], until: p3
    });
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], [evA2], [], p1);
    await ng3;
    assert.equal(bm.until, p1, 'needs_grant -> omitted -> ready must refresh first window');

    // Opus P2-3: when primary /upcoming failed (lastJoinCheckedUpcoming === null), do NOT fire extra days=1 start revisit
    const h2 = createMeetingsHarness();
    const bm2 = new MeetingsBookingModel();
    const p2Init = bm2.refresh(h2.model);
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evA1], [], p1);
    await p2Init;
    const p2Amb = bm2.joinOccurrence(h2.model, 'feishu', 'A1');
    h2.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await p2Amb;
    h2.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h2.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await flushMicrotasks();
    assert.equal(h2.queue.filter((c) => c.path.includes('days=1')).length, 0, 'null primary upcoming skips extra days=1 start revisit');
  });

  await t.test('Astra P2-7: Swarm detectable duplicate-seq boundary (has_more && pageMax === latest_seq) auto-reconciles via single tail fetch', async () => {
    const h = createMeetingsHarness();
    const sm = new SwarmBoardModel();
    const target = { assistant: false, mid: 'm33', sid: 's33' };
    const pInit = sm.refreshBoard(h.model, target, false, 200);
    h.take('/api/v1/sessions/m33/s33/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm33', session_id: 's33', latest_seq: 10, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-33', title: 'S33' },
      messages: [{ seq: 10, agent: 'a', text: 'base', time: '2026-12-18T00:00:00Z' }]
    });
    await pInit;
    const pInc = sm.refreshBoard(h.model, target, true, 1);
    h.take('/api/v1/sessions/m33/s33/swarm?since_seq=10&limit=1').resolve({
      present: true, active: true, machine_id: 'm33', session_id: 's33', latest_seq: 11, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-33', title: 'S33' },
      messages: [{ seq: 11, agent: 'a', text: 'old-11', time: '2026-12-18T00:00:01Z' }]
    });
    await flushMicrotasks();
    // Expect automatic bounded fresh tail snapshot (`since_seq=0`)
    h.take('/api/v1/sessions/m33/s33/swarm?limit=1').resolve({
      present: true, active: true, machine_id: 'm33', session_id: 's33', latest_seq: 11, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-33', title: 'S33' },
      messages: [{ seq: 11, agent: 'a', text: 'new-11', time: '2026-12-18T00:00:01Z' }]
    });
    await pInc;
    assert.equal(sm.board.messages.find((m) => m.seq === 10)?.text, 'base', 'earlier cached message retained');
    assert.equal(sm.board.messages.find((m) => m.seq === 11)?.text, 'new-11', 'duplicate-seq tail converged automatically');
    assert.equal(sm.board.hasMore, false);
    assert.equal(h.queue.length, 0);

    // Verify !tailPage.present during duplicate-seq tail fetch bumps revision cleanly
    const revBeforeAbsent = sm.revision;
    const pAbs = sm.refreshBoard(h.model, target, true, 1);
    h.take('/api/v1/sessions/m33/s33/swarm?since_seq=11&limit=1').resolve({
      present: true, active: true, machine_id: 'm33', session_id: 's33', latest_seq: 12, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-33', title: 'S33' },
      messages: [{ seq: 12, agent: 'a', text: 'old-12', time: '2026-12-18T00:00:02Z' }]
    });
    await flushMicrotasks();
    h.take('/api/v1/sessions/m33/s33/swarm?limit=1').resolve({ present: false });
    await pAbs;
    assert.equal(sm.board.present, false);
    assert.ok(sm.revision > revBeforeAbsent, 'absent tail snapshot must bump revision');
  });
});

test('Part A27 (R34): Regressions for Astra R33 P1-1..P1-4, P2-1..P2-6, Nits 1-2 & Opus R33 P2-1..P2-6', async (t) => {
  await t.test('Astra P1-1, P2-3 & Opus P2-2/P2-3: confirmed rebooking copy across 4 locales, bound editor wiring, absent-ID uncertain repair & booking_changed cleanup', async () => {
    for (const loc of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
      const data = JSON.parse(readFileSync(resolve(harmonyRoot, `entry/src/main/resources/${loc}/element/wave60_meetings_swarm.json`), 'utf8'));
      const byName = new Map(data.string.map((s) => [s.name, s.value]));
      assert.match(byName.get('meetings_booking_repair_passcode') || '', /rebook|重新预约|再予約/i, `${loc} repair CTA must disclose rebook`);
      assert.match(byName.get('meetings_booking_save_passcode') || '', /rebook|重新预约|再予約/i, `${loc} save CTA must confirm rebook`);
      assert.match(byName.get('meetings_booking_series_passcode_repair_guidance') || '', /fold|合并|統合/i, `${loc} series guidance must disclose folding`);
    }
    const pageSrc = readFileSync(resolve(harmonyRoot, 'entry/src/main/ets/components/KnowledgeWorkspacePage.ets'), 'utf8');
    assert.match(pageSrc, /isRepairEditorBoundTo\(/);
    assert.match(pageSrc, /repairPasscodeTargetChanged\(/);
    assert.doesNotMatch(pageSrc, /bookingJoinStatusBadge\(/);
    assert.match(pageSrc, /'meetingsBooking\.submittingBooking'/);
    assert.match(pageSrc, /\.catch\(\(\) => \{/);

    const s1 = futureIso(2);
    const bkLost = {
      id: 'BK-r34', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      passcode_unreadable: true, next: { event_id: 'E-r34', start: s1, end: futureIso(3) }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkLost], futureIso(14));
    await pInit;

    // Wrong-ID booking_rebooked early return leaves reconcileRequired === false && submittingBooking === false
    const pWrong = bm.repairCalendarBookingPasscode(h.model, 'BK-r34', 'feishu', 'once', 'E-r34', '1234');
    h.take('/api/v1/meetings/bookings').resolve({ ...bkLost, id: 'BK-new', passcode_unreadable: false });
    await flushMicrotasks();
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkLost], futureIso(14));
    assert.equal(await pWrong, null);
    assert.equal(bm.reconcileRequired, false);
    assert.equal(bm.submittingBooking, false);
    assert.equal(bm.lastErrorCode, 'booking_rebooked');

    // Original ID absent after uncertain repair -> NOT confirmed (both normal refresh & /upcoming outage)
    for (const upFail of [false, true]) {
      const pAmb = bm.repairCalendarBookingPasscode(h.model, 'BK-r34', 'feishu', 'once', 'E-r34', '1234');
      h.take('/api/v1/meetings/bookings').reject(new HttpFailure(0, 'timeout', true, false, ''));
      await pAmb;
      assert.equal(bm.reconcileRequired, true);
      if (upFail) {
        h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
        await flushMicrotasks();
        h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
        await flushMicrotasks();
      } else {
        await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
      }
      assert.equal(bm.reconcileRequired, false);
      assert.equal(bm.lastErrorCode, 'booking_unconfirmed', `absent ID (upFail=${upFail}) must not confirm repair`);
      const pSeed = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkLost], futureIso(14));
      await pSeed;
    }
  });

  await t.test('Astra P1-2, P2-1 & Nit-1: 404/not_found refutes dead join across poll/cancel/hydrate; confirmed collection snapshot clears refutation', async () => {
    for (const pathKind of ['poll', 'cancel', 'hydrate_active', 'hydrate_orphan']) {
      const s1 = futureIso(2);
      const ev = { provider: 'feishu', event_id: 'E-404r34', title: 'NF', start: s1, end: futureIso(3) };
      const bkReq = {
        id: 'BK-404r34', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
        next: { event_id: 'E-404r34', start: s1, end: futureIso(3), join_id: 'J-404r34' }
      };
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;

      if (pathKind === 'hydrate_active' || pathKind === 'hydrate_orphan') {
        const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-404r34');
        h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
        await pAmb;
        const bkJ = { ...bkReq, next: { ...bkReq.next, join_state: 'joined' } };
        h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...ev, join_state: 'joined' }], until: futureIso(14) });
        await flushMicrotasks();
        h.take('/api/v1/meetings/bookings').resolve({ bookings: [bkJ] });
        await flushMicrotasks();
        if (pathKind === 'hydrate_active') {
          bm.activeJoin = { provider: 'feishu', joinId: 'J-404r34', state: 'joined', recordingId: '', reason: '', message: '', giveUpAt: '', retryable: false, action: 'none' };
        }
        h.take('/api/v1/meetings/joins/J-404r34').reject(new HttpFailure(404, 'not_found', false, false, 'gone'));
        await flushMicrotasks();
      } else {
        const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-404r34');
        h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-404r34', state: 'waiting' });
        await pJoin;
        await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
        const pAct = pathKind === 'poll' ? bm.pollActiveJoin(h.model) : bm.cancelActiveJoin(h.model);
        h.take('/api/v1/meetings/joins/J-404r34').reject(new HttpFailure(404, 'not_found', false, false, 'gone'));
        await pAct;
        await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
      }

      // Lagging requested-only row must stay refuted (no badge, occurrence join stays available)
      const pLag = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
      await pLag;
      assert.equal(bm.effectiveBookingJoinStatusKey(bm.bookings[0]), '', `${pathKind}: dead 404 join must not resurrect requested badge`);
      assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-404r34'), true, `${pathKind}: occurrence join must remain available`);
    }

    // Astra P2-1: refuted J -> confirmed waiting J in /bookings (reconcileObservedAffirmativeOnRefresh) -> requested-only J clears refutation
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-clr34', title: 'CLR', start: s1, end: futureIso(3) };
    const bkReq = {
      id: 'BK-clr34', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-clr34', start: s1, end: futureIso(3), join_id: 'J-clr34' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-clr34');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-clr34', state: 'waiting' });
    await pJoin;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
    const pPoll = bm.pollActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/J-clr34').reject(new HttpFailure(404, 'not_found', false, false, 'gone'));
    await pPoll;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
    assert.equal(bm.effectiveBookingJoinStatusKey(bm.bookings[0]), '');
    // Confirmed waiting J in /bookings clears refutation even if already observed
    const bkConf = { ...bkReq, next: { ...bkReq.next, join_state: 'waiting' } };
    const pConf = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkConf], futureIso(14));
    await pConf;
    assert.equal(bm.effectiveBookingJoinStatusKey(bm.bookings[0]), 'meetings_join_state_waiting');
    // Subsequent requested-only J is now honored again (refutation was cleared)
    const pAfter = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
    await pAfter;
    assert.equal(bm.effectiveBookingJoinStatusKey(bm.bookings[0]), 'meetings_join_state_requested');
  });

  await t.test('Astra P1-3: persistent detail outage on requested-only row unlocks unrelated joins on deliberate refresh; waiting stays protected', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-dtl34', title: 'DTL', start: s1, end: futureIso(3) };
    const bkReq = {
      id: 'BK-dtl34', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-dtl34', start: s1, end: futureIso(3), join_id: 'J-dtl34' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-dtl34');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    // Automatic background refresh: detail 503 must NOT latch unlock
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
    h.take('/api/v1/meetings/joins/J-dtl34').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    assert.equal(bm.joinReconcileDetailUnavailable, false);
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), false);

    // Deliberate refresh: detail 503 latches joinReconcileDetailUnavailable
    const pExp = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
    h.take('/api/v1/meetings/joins/J-dtl34').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await pExp;
    assert.equal(bm.joinReconcileDetailUnavailable, true);
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), true);
    bm.acknowledgeUnavailableJoinReconcile();
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.joinUnconfirmedNotice, true);
    assert.equal(bm.canStartJoin(), true);
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-dtl34'), false, 'occurrence duplicate guard preserved');

    // Confirmed waiting join stays protected during detail outage
    const bkWait = { ...bkReq, next: { ...bkReq.next, join_state: 'waiting' } };
    const pAmb2 = bm.joinByInput(h.model, 'https://meet.example.com/wait34');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb2;
    bm.pendingUncertainJoin = { provider: 'feishu', eventId: 'E-dtl34', start: s1, end: futureIso(3), pageFrom: '' };
    bm.joinReconcileRequired = true;
    const pExpW = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkWait], futureIso(14));
    h.take('/api/v1/meetings/joins/J-dtl34').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await pExpW;
    assert.equal(bm.joinReconcileDetailUnavailable, false, 'confirmed waiting join must stay protected');
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), false);
  });

  await t.test('Astra P1-4, P2-6 & Opus P2-6: pre-POST refresh cannot prune newer grant link; expired server resume URL revalidates before reuse/POST', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], [], [], futureIso(14));
    await pInit;

    // Start refresh whose /upcoming returns needs_grant && !grantPending while /bookings stays deferred
    const pRef = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({
      providers: [{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], events: [], until: futureIso(14)
    });
    await flushMicrotasks();
    // Grant POST succeeds while deferred /bookings is still in flight
    const pGrant = bm.requestCalendarGrant(h.model, bm.providers[0]);
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/fresh34' });
    assert.equal(await pGrant, 'https://auth.example.com/fresh34');
    // Deferred /bookings now completes; stale refresh must NOT prune fresh34
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await pRef;
    assert.equal(bm.retainedGrantLinkForProvider('feishu'), 'https://auth.example.com/fresh34', 'pre-POST refresh must not prune newer grant link');

    // Server resume link cached > 15m triggers bounded /upcoming revalidation
    const pSrv = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/srv-old' }], [], [], futureIso(14));
    await pSrv;
    const origNow = Date.now;
    try {
      Date.now = () => origNow() + 16 * 60 * 1000;
      const pReval = bm.requestCalendarGrant(h.model, bm.providers[0]);
      h.take('/api/v1/meetings/upcoming?days=14').resolve({
        providers: [{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], events: [], until: futureIso(14)
      });
      await flushMicrotasks();
      h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/srv-new' });
      assert.equal(await pReval, 'https://auth.example.com/srv-new');
    } finally {
      Date.now = origNow;
    }
  });

  await t.test('Astra P2-2, Nit-2 & Opus P2-5: omitted returning provider marks window truncated; compareMeetingOccurrences total order', async () => {
    const a = { provider: 'feishu', eventId: 'E1', title: '', start: '2027-01-01T00:00:00.000001Z', end: '' };
    const b = { provider: 'feishu', eventId: 'E1', title: '', start: '2027-01-01T00:00:00.000002Z', end: '' };
    const c = { provider: 'feishu', eventId: 'E2', title: '', start: '2027-01-01T00:00:00.000002Z', end: '' };
    const bad = { provider: 'feishu', eventId: 'E0', title: '', start: 'not-a-date', end: '' };
    assert.ok(bookings.compareMeetingOccurrences(a, b) < 0, 'sub-ms nanosecond ordering');
    assert.ok(bookings.compareMeetingOccurrences(b, c) < 0, 'eventId tie-breaker');
    assert.ok(bookings.compareMeetingOccurrences(a, bad) < 0, 'finite sorts before non-finite');
    assert.ok(bookings.compareMeetingOccurrences(bad, a) > 0, 'antisymmetric');

    const p1 = futureIso(14);
    const p2 = futureIso(28);
    const p3 = futureIso(42);
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], [], [], p1);
    await pInit;
    const m2 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: p2
    });
    await m2;
    assert.equal(bm.upcomingWindowTruncated, true, 'omitted ready provider flags pagination incomplete');
    const m3 = bm.loadMoreUpcoming(h.model);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p2)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], events: [], until: p3
    });
    await m3;
    assert.equal(bm.upcomingWindowTruncated, true, 'returning provider still had earlier windows omitted');
    const pReset = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }, { provider: 'zoom', calendar: 'ready' }], [], [], p1);
    await pReset;
    assert.equal(bm.upcomingWindowTruncated, false, 'clean first-window refresh clears incomplete marker');
  });

  await t.test('Astra P2-4, P2-5 & Opus P2-4: failed duplicate tail keeps board healthy and retries on next incremental; contiguous tail not marked truncated', async () => {
    const h = createMeetingsHarness();
    const sm = new SwarmBoardModel();
    const target = { assistant: false, mid: 'm34', sid: 's34' };
    const pInit = sm.refreshBoard(h.model, target, false, 200);
    h.take('/api/v1/sessions/m34/s34/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm34', session_id: 's34', latest_seq: 10, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-34', title: 'S34' },
      messages: [{ seq: 10, agent: 'a', text: 'base', time: '2026-12-18T00:00:00Z' }]
    });
    await pInit;

    // Incremental hits duplicate boundary, opportunistic tail fetch returns malformed -> keeps board healthy & marks retry pending
    const pInc = sm.refreshBoard(h.model, target, true, 1);
    h.take('/api/v1/sessions/m34/s34/swarm?since_seq=10&limit=1').resolve({
      present: true, active: true, machine_id: 'm34', session_id: 's34', latest_seq: 11, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-34', title: 'S34' },
      messages: [{ seq: 11, agent: 'a', text: 'old-11', time: '2026-12-18T00:00:01Z' }]
    });
    await flushMicrotasks();
    h.take('/api/v1/sessions/m34/s34/swarm?limit=1').resolve({ broken: true });
    await pInc;
    assert.equal(sm.errorCode, '', 'failed opportunistic tail must not turn healthy board into error state');
    assert.equal(sm.board.messages.find((m) => m.seq === 11)?.text, 'old-11');
    assert.equal(sm.board.truncated, false, 'transient tail failure must not permanently taint truncated');

    // Next ordinary incremental refresh retries fresh tail fetch and converges
    const pRetry = sm.refreshBoard(h.model, target, true, 1);
    h.take('/api/v1/sessions/m34/s34/swarm?limit=1').resolve({
      present: true, active: true, machine_id: 'm34', session_id: 's34', latest_seq: 11, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-34', title: 'S34' },
      messages: [{ seq: 11, agent: 'a', text: 'new-11', time: '2026-12-18T00:00:01Z' }]
    });
    await pRetry;
    assert.equal(sm.board.messages.find((m) => m.seq === 11)?.text, 'new-11');
    assert.equal(sm.board.hasMore, false);
    assert.equal(sm.board.truncated, false);

    // Astra P2-4/P2-5 (R35): overlapping forward replay for limit>=2 (since_seq = pageMax - 1) converges cleanly
    const sm2 = new SwarmBoardModel();
    const p2Init = sm2.refreshBoard(h.model, target, false, 200);
    h.take('/api/v1/sessions/m34/s34/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm34', session_id: 's34', latest_seq: 10, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-34', title: 'S34' },
      messages: [{ seq: 10, agent: 'a', text: 'base', time: '2026-12-18T00:00:00Z' }]
    });
    await p2Init;
    const p2Inc = sm2.refreshBoard(h.model, target, true, 2);
    h.take('/api/v1/sessions/m34/s34/swarm?since_seq=10&limit=2').resolve({
      present: true, active: true, machine_id: 'm34', session_id: 's34', latest_seq: 12, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-34', title: 'S34' },
      messages: [
        { seq: 11, agent: 'a', text: 'm11', time: '2026-12-18T00:00:01Z' },
        { seq: 12, agent: 'a', text: 'old-12', time: '2026-12-18T00:00:02Z' }
      ]
    });
    await flushMicrotasks();
    h.take('/api/v1/sessions/m34/s34/swarm?since_seq=11&limit=2').resolve({
      present: true, active: true, machine_id: 'm34', session_id: 's34', latest_seq: 12, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-34', title: 'S34' },
      messages: [{ seq: 12, agent: 'a', text: 'new-12', time: '2026-12-18T00:00:02Z' }]
    });
    await p2Inc;
    assert.equal(sm2.board.truncated, false, 'contiguous duplicate-boundary replay must not be falsely flagged truncated');
    assert.equal(sm2.board.messages.find((m) => m.seq === 12)?.text, 'new-12');
  });

  await t.test('Opus P2-1: mid-POST occurrence revision bump fences ACK waiting->joined promotion', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-fnc34', title: 'FNC', start: s1, end: futureIso(3) };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-fnc34');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-fnc34', state: 'waiting' });
    await pJoin;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));

    const pBook = bm.bookOccurrence(h.model, 'feishu', 'E-fnc34', 'once');
    // Simulate a concurrent occurrence revision bump while the booking POST is in flight
    bm.bumpOccurrenceJoinRevision('feishu', 'E-fnc34');
    h.take('/api/v1/meetings/bookings').resolve({
      id: 'BK-fnc34', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-fnc34', start: s1, end: futureIso(3), join_id: 'J-fnc34', join_state: 'joined' }
    });
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.state, 'waiting', 'fenced ACK must not promote after occurrence revision changed');
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await pBook;
  });
});

test('Part A28 (R35): Regressions for Astra R34 P1-1..P1-3, P2-1..P2-6 & Opus R34 P1-1..P1-3, P2-1..P2-6', async (t) => {
  await t.test('Astra P1-1, P2-1 & Opus P1-2, P2-2: providerPublishedSeq blocks stale reval URL/needs_grant overwrite; becameReady refreshes; omission surfaces error', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/A' }], [], [], futureIso(14));
    await pInit;

    // 1. Expired A reval (readSeq older) -> newer B refresh -> delayed A returns -> opens B, not A
    const origNow = Date.now;
    let fakeNow = origNow();
    try {
      Date.now = () => fakeNow;
      fakeNow += 16 * 60 * 1000;
      const pReval = bm.requestCalendarGrant(h.model, bm.providers[0]);
      const revalReq = h.take('/api/v1/meetings/upcoming?days=14');

      const pNewB = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/B' }], [], [], futureIso(14));
      await pNewB;

      revalReq.resolve({
        providers: [{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/A' }],
        events: [], until: futureIso(14)
      });
      assert.equal(await pReval, 'https://auth.example.com/B', 'stale A revalidation must not overwrite newer B');

      // 2. Expired A reval -> newer ready refresh -> delayed A does NOT resurrect needs_grant
      fakeNow += 16 * 60 * 1000;
      const pRevalReady = bm.requestCalendarGrant(h.model, bm.providers[0]);
      const revalReadyReq = h.take('/api/v1/meetings/upcoming?days=14');
      const pReady = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], futureIso(14));
      await pReady;
      revalReadyReq.resolve({
        providers: [{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/A' }],
        events: [], until: futureIso(14)
      });
      assert.equal(await pRevalReady, '', 'delayed needs_grant must not resurrect over ready');
      assert.equal(bm.providers[0].calendar, 'ready');

      // 3. Revalidation discovers ready provider -> marks incomplete & schedules bounded refresh
      const pSeed3 = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/old3' }], [], [], futureIso(14));
      await pSeed3;
      fakeNow += 16 * 60 * 1000;
      const pBecomeReady = bm.requestCalendarGrant(h.model, bm.providers[0]);
      h.take('/api/v1/meetings/upcoming?days=14').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [], until: futureIso(14) });
      assert.equal(await pBecomeReady, '');
      assert.equal(bm.upcomingSnapshotCurrent, false, 'newly ready provider must invalidate upcomingSnapshotCurrent');
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ provider: 'feishu', event_id: 'E-new35', title: 'New', start: futureIso(2), end: futureIso(3) }], [], futureIso(14));
      assert.equal(bm.events.length, 1);

      // 4. Revalidation omits provider -> surfaces calendar_grant_unavailable (not silent)
      const pSeed4 = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/old4' }], [], [], futureIso(14));
      await pSeed4;
      fakeNow += 16 * 60 * 1000;
      const pOmit = bm.requestCalendarGrant(h.model, bm.providers[0]);
      h.take('/api/v1/meetings/upcoming?days=14').resolve({ providers: [], events: [], until: futureIso(14) });
      assert.equal(await pOmit, '');
      assert.equal(bm.lastErrorCode, 'calendar_grant_unavailable');
    } finally {
      Date.now = origNow;
    }
  });

  await t.test('Astra P1-2: confirmed waiting match installs minimal waiting view on detail 503/malformed and enables cancel', async () => {
    for (const mode of ['503', 'malformed']) {
      const s1 = futureIso(2);
      const ev = { provider: 'feishu', event_id: 'E-mw35', title: 'MW', start: s1, end: futureIso(3) };
      const bkW = {
        id: 'BK-mw35', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
        next: { event_id: 'E-mw35', start: s1, end: futureIso(3), join_id: 'J-mw35', join_state: 'waiting' }
      };
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-mw35');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
      await pAmb;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));
      if (mode === '503') {
        h.take('/api/v1/meetings/joins/J-mw35').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      } else {
        h.take('/api/v1/meetings/joins/J-mw35').resolve({ bad: true });
      }
      await flushMicrotasks();
      assert.equal(bm.activeJoin?.state, 'waiting', `${mode}: minimal waiting view restored`);
      assert.equal(bm.activeJoin?.joinId, 'J-mw35');
      assert.equal(bm.joinReconcileDetailUnavailable, false);

      // User can cancel the waiting join directly and clear the matching reconcile barrier
      const pCancel = bm.cancelActiveJoin(h.model);
      h.take('/api/v1/meetings/joins/J-mw35').resolve({ provider: 'feishu', join_id: 'J-mw35', state: 'cancelled' });
      assert.equal(await pCancel, true);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      assert.equal(bm.joinReconcileRequired, false, `${mode}: authoritative cancel clears matching reconcile barrier`);
    }
  });

  await t.test('Astra P1-3 & Opus P1-3: waiting/uncorrelated-hydrate 404 refute dead ID; detail success clears joinReconcileDetailUnavailable', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-w404-35', title: 'W404', start: s1, end: futureIso(3) };
    const bkW = {
      id: 'BK-w404-35', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-w404-35', start: s1, end: futureIso(3), join_id: 'J-w404-35', join_state: 'waiting' }
    };
    const bkReq = {
      id: 'BK-w404-35', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-w404-35', start: s1, end: futureIso(3), join_id: 'J-w404-35' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-w404-35');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));
    h.take('/api/v1/meetings/joins/J-w404-35').reject(new HttpFailure(404, 'not_found', false, false, 'gone'));
    await flushMicrotasks();
    // Lagging requested-only row must stay refuted
    const pLag = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
    await pLag;
    assert.equal(bm.effectiveBookingJoinStatusKey(bm.bookings[0]), '');

    // Opus P1-3: latched detail-unavailable clears when a subsequent detail read succeeds (uncovered terminal)
    const h2 = createMeetingsHarness();
    const bm2 = new MeetingsBookingModel();
    const p2Init = bm2.refresh(h2.model);
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await p2Init;
    const p2Amb = bm2.joinOccurrence(h2.model, 'feishu', 'E-w404-35');
    h2.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await p2Amb;
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkReq], futureIso(1));
    h2.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(s1)).reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h2.take('/api/v1/meetings/joins/J-w404-35').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    const p2Exp = bm2.refresh(h2.model);
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
    h2.take('/api/v1/meetings/joins/J-w404-35').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await p2Exp;
    assert.equal(bm2.joinReconcileDetailUnavailable, true);
    const p2Bg = bm2.refresh(h2.model, 14, true);
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [bkReq], futureIso(1));
    h2.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(s1)).reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h2.take('/api/v1/meetings/joins/J-w404-35').resolve({ provider: 'feishu', join_id: 'J-w404-35', state: 'failed' });
    await p2Bg;
    assert.equal(bm2.joinReconcileDetailUnavailable, false, 'valid detail response clears detail-unavailable latch');
  });

  await t.test('Astra P2-4, P2-5 & Opus P2-4/P2-5: limit=2 failed replay keeps truncated=false and replays without skipping intervening messages', async () => {
    const h = createMeetingsHarness();
    const sm = new SwarmBoardModel();
    const target = { assistant: false, mid: 'm35', sid: 's35' };
    const pInit = sm.refreshBoard(h.model, target, false, 200);
    h.take('/api/v1/sessions/m35/s35/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm35', session_id: 's35', latest_seq: 9, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-35', title: 'S35' },
      messages: [{ seq: 9, agent: 'a', text: 'nine', time: '2026-12-18T00:00:00Z' }]
    });
    await pInit;

    const pInc = sm.refreshBoard(h.model, target, true, 2);
    h.take('/api/v1/sessions/m35/s35/swarm?since_seq=9&limit=2').resolve({
      present: true, active: true, machine_id: 'm35', session_id: 's35', latest_seq: 11, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-35', title: 'S35' },
      messages: [
        { seq: 10, agent: 'a', text: 'ten', time: '2026-12-18T00:00:01Z' },
        { seq: 11, agent: 'a', text: '11a', time: '2026-12-18T00:00:02Z' }
      ]
    });
    await flushMicrotasks();
    // Overlapping replay fails with 503 -> board stays healthy with truncated === false
    h.take('/api/v1/sessions/m35/s35/swarm?since_seq=10&limit=2').reject(new HttpFailure(500, 'err', false, false, 'boom'));
    await pInc;
    assert.equal(sm.board.truncated, false, 'transient replay failure must not taint truncated');
    assert.equal(sm.errorCode, '');

    // Messages 12, 13, 14 arrive; next ordinary incremental refresh replays from since_seq=10!
    const pNext = sm.refreshBoard(h.model, target, true, 2);
    h.take('/api/v1/sessions/m35/s35/swarm?since_seq=10&limit=2').resolve({
      present: true, active: true, machine_id: 'm35', session_id: 's35', latest_seq: 14, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-35', title: 'S35' },
      messages: [
        { seq: 11, agent: 'a', text: '11b', time: '2026-12-18T00:00:02Z' },
        { seq: 12, agent: 'a', text: 'twelve', time: '2026-12-18T00:00:03Z' }
      ]
    });
    await flushMicrotasks();
    h.take('/api/v1/sessions/m35/s35/swarm?since_seq=11&limit=2').resolve({
      present: true, active: true, machine_id: 'm35', session_id: 's35', latest_seq: 14, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-35', title: 'S35' },
      messages: [
        { seq: 13, agent: 'a', text: 'thirteen', time: '2026-12-18T00:00:04Z' },
        { seq: 14, agent: 'a', text: 'fourteen', time: '2026-12-18T00:00:05Z' }
      ]
    });
    await pNext;
    assert.equal(sm.board.messages.find((m) => m.seq === 11)?.text, '11b');
    assert.deepEqual(sm.board.messages.map((m) => m.seq), [9, 10, 11, 12, 13, 14], 'zero skipped messages across replay');
    assert.equal(sm.board.truncated, false);
  });

  await t.test('Astra P2-6, Opus P2-3 & Opus Nit-3: active joined stays protected on lagging refresh; rolled booking does not promote; exact sub-ms order', async () => {
    const a = { provider: 'feishu', eventId: 'E1', title: '', start: '2027-01-01T00:00:00.123456789Z', end: '' };
    const b = { provider: 'feishu', eventId: 'E1', title: '', start: '2027-01-01T00:00:00.1235Z', end: '' };
    assert.ok(bookings.compareMeetingOccurrences(a, b) < 0, 'sub-ms 123456789 < 123500000');

    const s1 = futureIso(2);
    const evJ = { provider: 'feishu', event_id: 'E-j35', title: 'J', start: s1, end: futureIso(3) };
    const evO = { provider: 'feishu', event_id: 'E-other35', title: 'O', start: futureIso(4), end: futureIso(5) };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evJ, evO], [], futureIso(14));
    await pInit;
    const pJoin = bm.joinOccurrence(h.model, 'feishu', 'E-j35');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-j35', state: 'joined' });
    await pJoin;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evJ, evO], [], futureIso(14));
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-j35'), false, 'active joined occurrence stays guarded on lagging refresh');
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-other35'), true, 'unrelated occurrence stays joinable');

    // Opus P2-3: rolled booking next.event_id !== origin event_id does NOT promote activeJoin
    const h2 = createMeetingsHarness();
    const bm2 = new MeetingsBookingModel();
    const p2Init = bm2.refresh(h2.model);
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...evJ, repeating: true }], [{
      id: 'BK-roll35', provider: 'feishu', repeat: 'series', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-j35', start: s1, end: futureIso(3) }
    }], futureIso(14));
    await p2Init;
    const p2Join = bm2.joinOccurrence(h2.model, 'feishu', 'E-j35');
    h2.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-roll35', state: 'waiting' });
    await p2Join;
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...evJ, repeating: true, join_state: 'waiting' }], [{
      id: 'BK-roll35', provider: 'feishu', repeat: 'series', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-j35', start: s1, end: futureIso(3), join_id: 'J-roll35', join_state: 'waiting' }
    }], futureIso(14));
    const pSkip = bm2.skipBookingOccurrence(h2.model, 'BK-roll35', 'E-j35');
    h2.take('/api/v1/meetings/bookings/BK-roll35/skip').resolve({
      id: 'BK-roll35', provider: 'feishu', repeat: 'series', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-j35-next', start: futureIso(9), end: futureIso(10), join_id: 'J-roll35', join_state: 'joined' }
    });
    await flushMicrotasks();
    assert.equal(bm2.activeJoin?.state, 'waiting', 'rolled next.event_id must not promote waiting activeJoin on E-j35');
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evO], [], futureIso(14));
    await pSkip;

    for (const loc of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
      const data = JSON.parse(readFileSync(resolve(harmonyRoot, `entry/src/main/resources/${loc}/element/wave60_meetings_swarm.json`), 'utf8'));
      assert.ok(data.string.find((s) => s.name === 'meetings_err_booking_rebooked'), `${loc} must include meetings_err_booking_rebooked`);
    }
  });

  await t.test('R35 pre-review regressions: minimal waiting 404 cleanup, refresh provider fence, and limit=2 duplicate replay advance', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-pre35', title: 'Pre35', start: s1, end: futureIso(3) };
    const bkW = {
      id: 'BK-pre35', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-pre35', start: s1, end: futureIso(3), join_id: 'J-pre35', join_state: 'waiting' }
    };

    // 1. Confirmed waiting minimal view followed by GET /joins/<id> 404 clears activeJoin and unlocks canStartJoin()
    const h1 = createMeetingsHarness();
    const bm1 = new MeetingsBookingModel();
    const p1Init = bm1.refresh(h1.model);
    await h1.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await p1Init;
    const p1Amb = bm1.joinOccurrence(h1.model, 'feishu', 'E-pre35');
    h1.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await p1Amb;
    await h1.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));
    h1.take('/api/v1/meetings/joins/J-pre35').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    assert.equal(bm1.activeJoin?.joinId, 'J-pre35');
    assert.equal(bm1.activeJoin?.state, 'waiting');
    const p1R2 = bm1.refresh(h1.model);
    await h1.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));
    h1.take('/api/v1/meetings/joins/J-pre35').reject(new HttpFailure(404, 'not_found', false, false, 'gone'));
    await p1R2;
    assert.equal(bm1.activeJoin, null, '404 on confirmed waiting join must clear minimal waiting activeJoin');
    assert.equal(bm1.canStartJoin(), true, 'clearing dead minimal waiting join unlocks canStartJoin()');

    // 2. refreshInternal awaiting /bookings while newer requestCalendarGrant revalidation updates provider status
    const h2 = createMeetingsHarness();
    const bm2 = new MeetingsBookingModel();
    const p2Init = bm2.refresh(h2.model);
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await p2Init;
    const p2Ref = bm2.refresh(h2.model);
    h2.take('/api/v1/meetings/upcoming').resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14)
    });
    await flushMicrotasks();
    // Newer grant revalidation revokes feishu to needs_grant while /bookings is deferred
    bm2.providers = [{ provider: 'feishu', calendar: 'needs_grant', grantPending: true, grantLink: 'https://auth.example.com/rev35' }];
    bm2.providersSnapshotObtainedAtMs = Date.now() - 16 * 60 * 1000;
    const p2Reval = bm2.requestCalendarGrant(h2.model, bm2.providers[0]);
    h2.take('/api/v1/meetings/upcoming?days=14').resolve({
      providers: [{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], events: [], until: futureIso(14)
    });
    await flushMicrotasks();
    h2.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/fresh-rev35' });
    assert.equal(await p2Reval, 'https://auth.example.com/fresh-rev35');
    h2.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await p2Ref;
    assert.equal(bm2.events.length, 0, 'deferred /bookings must not re-insert events for revoked provider');
    assert.equal(bm2.providers[0].calendar, 'needs_grant');

    // Also verify newer ready provider during deferred /bookings marks upcomingSnapshotCurrent = false
    const h2b = createMeetingsHarness();
    const bm2b = new MeetingsBookingModel();
    const p2bInit = bm2b.refresh(h2b.model);
    await h2b.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/old' }], [], [], futureIso(14));
    await p2bInit;
    const p2bRef = bm2b.refresh(h2b.model);
    h2b.take('/api/v1/meetings/upcoming').resolve({
      providers: [{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/old' }],
      events: [], until: futureIso(14)
    });
    await flushMicrotasks();
    bm2b.providersSnapshotObtainedAtMs = Date.now() - 16 * 60 * 1000;
    const p2bReval = bm2b.requestCalendarGrant(h2b.model, bm2b.providers[0]);
    h2b.take('/api/v1/meetings/upcoming?days=14').resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev], until: futureIso(14)
    });
    assert.equal(await p2bReval, '');
    assert.equal(bm2b.providers[0].calendar, 'ready');
    assert.equal(bm2b.upcomingSnapshotCurrent, false, 'newer ready provider must mark older upcomingSnapshotCurrent=false');
    h2b.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await p2bRef;
    assert.equal(bm2b.upcomingSnapshotCurrent, false, 'superseded older /bookings must not clear upcomingSnapshotCurrent=false');
    await h2b.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    assert.equal(bm2b.upcomingSnapshotCurrent, true, 'follow-up refresh restores upcomingSnapshotCurrent=true');
    assert.equal(bm2b.events.length, 1);

    // 3. SwarmBoardModel limit=2 after failed duplicate boundary at seq=10 advances cleanly when seq=11,12 arrive
    const h3 = createMeetingsHarness();
    const sm = new SwarmBoardModel();
    const target = { assistant: false, mid: 'm35b', sid: 's35b' };
    const p3Init = sm.refreshBoard(h3.model, target, false, 200);
    h3.take('/api/v1/sessions/m35b/s35b/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm35b', session_id: 's35b', latest_seq: 8, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-35b', title: 'S35B' },
      messages: [{ seq: 8, agent: 'a', text: 'eight', time: '2026-12-18T00:00:00Z' }]
    });
    await p3Init;
    const p3Fail = sm.refreshBoard(h3.model, target, true, 2);
    h3.take('/api/v1/sessions/m35b/s35b/swarm?since_seq=8&limit=2').resolve({
      present: true, active: true, machine_id: 'm35b', session_id: 's35b', latest_seq: 10, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-35b', title: 'S35B' },
      messages: [
        { seq: 10, agent: 'a', text: '10a', time: '2026-12-18T00:00:01Z' },
        { seq: 10, agent: 'a', text: '10b', time: '2026-12-18T00:00:02Z' }
      ]
    });
    await flushMicrotasks();
    h3.take('/api/v1/sessions/m35b/s35b/swarm?since_seq=9&limit=2').reject(new HttpFailure(500, 'unavailable', false, false, 'boom'));
    await p3Fail;

    const p3Rec = sm.refreshBoard(h3.model, target, true, 2);
    h3.take('/api/v1/sessions/m35b/s35b/swarm?since_seq=9&limit=2').resolve({
      present: true, active: true, machine_id: 'm35b', session_id: 's35b', latest_seq: 12, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-35b', title: 'S35B' },
      messages: [
        { seq: 10, agent: 'a', text: '10a', time: '2026-12-18T00:00:01Z' },
        { seq: 10, agent: 'a', text: '10b', time: '2026-12-18T00:00:02Z' }
      ]
    });
    await flushMicrotasks();
    h3.take('/api/v1/sessions/m35b/s35b/swarm?since_seq=10&limit=2').resolve({
      present: true, active: true, machine_id: 'm35b', session_id: 's35b', latest_seq: 12, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-35b', title: 'S35B' },
      messages: [
        { seq: 11, agent: 'a', text: 'eleven', time: '2026-12-18T00:00:03Z' },
        { seq: 12, agent: 'a', text: 'twelve', time: '2026-12-18T00:00:04Z' }
      ]
    });
    await p3Rec;
    assert.deepEqual(sm.board?.messages.map((m) => m.seq), [8, 10, 11, 12], 'limit=2 replay must advance past duplicate boundary to 11,12');
    assert.equal(sm.board?.hasMore, false);
    assert.equal(sm.board?.truncated, false);
  });
});

test('Part A29 (R36): Regressions for Astra R35 P1-1..P1-3, P2-1..P2-6 & Nit-1', async (t) => {
  await t.test('Astra P1-1: stale loadMoreUpcoming discarded before mutation when newer provider snapshot revokes calendar; canBookOccurrence checks ready', async () => {
    const s1 = futureIso(2);
    const s2 = futureIso(5);
    const u4 = futureIso(4);
    const ev1 = { provider: 'feishu', event_id: 'E-p36-1', title: 'One', start: s1, end: futureIso(3) };
    const ev2 = { provider: 'feishu', event_id: 'E-p36-2', title: 'Two', start: s2, end: futureIso(6) };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh(
      [
        { provider: 'feishu', calendar: 'ready' },
        { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/z-old' }
      ],
      [ev1],
      [],
      u4
    );
    await pInit;
    assert.equal(bm.canBookOccurrence('feishu', 'E-p36-1', 'once'), true);

    // Start Load More (readSeq = N)
    const pMore = bm.loadMoreUpcoming(h.model, 14);
    const moreReq = h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(u4));

    // Grant revalidation (readSeq = N+1) revokes feishu -> unavailable
    bm.providersSnapshotObtainedAtMs = Date.now() - 16 * 60 * 1000;
    const pReval = bm.requestCalendarGrant(h.model, bm.providers[1]);
    h.take('/api/v1/meetings/upcoming?days=14').resolve({
      providers: [
        { provider: 'feishu', calendar: 'unavailable' },
        { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/z-new' }
      ],
      events: [],
      until: futureIso(14)
    });
    assert.equal(await pReval, 'https://auth.example.com/z-new');
    assert.equal(bm.events.length, 0);

    // Older pagination response arrives claiming feishu is ready with ev2 -> discarded!
    moreReq.resolve({
      providers: [
        { provider: 'feishu', calendar: 'ready' },
        { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/z-old' }
      ],
      events: [ev2],
      until: futureIso(14)
    });
    await pMore;
    assert.equal(bm.events.length, 0, 'stale pagination must not restore revoked provider events');
    assert.equal(bm.canBookOccurrence('feishu', 'E-p36-1', 'once'), false);
    assert.equal(bm.canBookOccurrence('feishu', 'E-p36-2', 'once'), false);
    await h.drainRefresh(
      [
        { provider: 'feishu', calendar: 'unavailable' },
        { provider: 'zoom', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/z-new' }
      ],
      [],
      [],
      futureIso(14)
    );
    assert.equal(bm.events.length, 0);
  });

  await t.test('Astra P1-2: 503 -> minimal waiting -> manual waiting recovery replaces/resyncs poll timer', async () => {
    const timers = new Map();
    let nextTimerId = 1;
    const scheduler = {
      setTimeout: (fn, ms) => { const id = nextTimerId++; timers.set(id, { id, fn, ms }); return id; },
      clearTimeout: (id) => { timers.delete(id); }
    };
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-poll36', title: 'Poll36', start: s1, end: futureIso(3) };
    const bkW = {
      id: 'BK-poll36', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-poll36', start: s1, end: futureIso(3), join_id: 'J-poll36', join_state: 'waiting' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const rm = new MeetingsAutoJoinRulesModel();
    const coord = new MeetingsSessionCoordinator(bm, rm, scheduler);
    const ctx = { pageAvailable: true, visible: true, isRecordingsRoot: true, scopeKey: h.scopeKey() };
    coord.syncLifecycle(h.model, ctx, () => {}, () => {});
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));

    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-poll36');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));
    h.take('/api/v1/meetings/joins/J-poll36').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.state, 'waiting');
    assert.equal(bm.activeJoin?.joinId, 'J-poll36');
    const attempt1 = bm.activeJoinAttemptId;

    coord.syncWaitingJoinPoll(h.model, () => ctx);
    assert.equal(timers.size, 1);

    // Explicit refresh recovers waiting join, incrementing activeJoinAttemptId
    const pRec = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));
    h.take('/api/v1/meetings/joins/J-poll36').resolve({ provider: 'feishu', join_id: 'J-poll36', state: 'waiting', give_up_at: futureIso(1) });
    await pRec;
    assert.ok(bm.activeJoinAttemptId > attempt1);

    // Case A: syncWaitingJoinPoll replaces stale timer; firing it polls J-poll36
    coord.syncWaitingJoinPoll(h.model, () => ctx);
    assert.equal(timers.size, 1);
    const [timerA] = Array.from(timers.values());
    timers.delete(timerA.id);
    timerA.fn();
    await flushMicrotasks();
    h.take('/api/v1/meetings/joins/J-poll36').resolve({ provider: 'feishu', join_id: 'J-poll36', state: 'waiting', give_up_at: futureIso(1) });
    await flushMicrotasks();
    assert.equal(timers.size, 1, 'polling must continue after recovery attempt bump');
  });

  await t.test('Astra P1-3: delayed poll returning terminal or 404 cannot erase newer reconciliation recovery joined state', async () => {
    for (const delayedOutcome of ['failed', 'cancelled', '404']) {
      const s1 = futureIso(2);
      const ev = { provider: 'feishu', event_id: 'E-ord36', title: 'Ord36', start: s1, end: futureIso(3) };
      const bkW = {
        id: 'BK-ord36', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
        next: { event_id: 'E-ord36', start: s1, end: futureIso(3), join_id: 'J-ord36', join_state: 'waiting' }
      };
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-ord36');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
      await pAmb;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));
      h.take('/api/v1/meetings/joins/J-ord36').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
      await flushMicrotasks();
      assert.equal(bm.activeJoin?.state, 'waiting');

      // Start poll for J-ord36 (detailSeq = N), leave in flight
      const pOldPoll = bm.pollActiveJoin(h.model);
      const oldPollReq = h.take('/api/v1/meetings/joins/J-ord36');

      // Explicit refresh recovers J-ord36 as joined with recording_id (detailSeq = N+1)
      const pRec = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));
      h.take('/api/v1/meetings/joins/J-ord36').resolve({ provider: 'feishu', join_id: 'J-ord36', state: 'joined', recording_id: 'rec-36' });
      await pRec;
      assert.equal(bm.activeJoin?.state, 'joined');
      assert.equal(bm.activeJoin?.recordingId, 'rec-36');

      // Delayed older poll resolves terminal or 404 -> must be fenced
      if (delayedOutcome === '404') {
        oldPollReq.reject(new HttpFailure(404, 'not_found', false, false, 'gone'));
      } else {
        oldPollReq.resolve({ provider: 'feishu', join_id: 'J-ord36', state: delayedOutcome });
      }
      await pOldPoll;
      assert.equal(bm.activeJoin?.state, 'joined', `${delayedOutcome}: older poll must not erase recovered joined state`);
      assert.equal(bm.activeJoin?.recordingId, 'rec-36', `${delayedOutcome}: recording_id preserved`);
    }
  });

  await t.test('Astra P2-1: overlapping provider reads without POST let newer read resume URL L2 win over L1', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/L0' }], [], [], futureIso(14));
    await pInit;

    // Dispatch read N and read N+1 concurrently before either completes
    const pN = bm.refresh(h.model);
    const upN = h.take('/api/v1/meetings/upcoming?days=14');
    bm.providersSnapshotObtainedAtMs = Date.now() - 16 * 60 * 1000;
    const pReval = bm.requestCalendarGrant(h.model, { provider: 'feishu', calendar: 'needs_grant', grantPending: true, grantLink: 'https://auth.example.com/L0' });
    const upN1 = h.take('/api/v1/meetings/upcoming?days=14');

    // Read N finishes first with L1
    upN.resolve({
      providers: [{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/L1' }],
      events: [], until: futureIso(14)
    });
    await flushMicrotasks();
    // Read N+1 finishes second with newer L2 (no intervening POST)
    upN1.resolve({
      providers: [{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/L2' }],
      events: [], until: futureIso(14)
    });
    assert.equal(await pReval, 'https://auth.example.com/L2', 'newer server read L2 must not be stripped by L1');
    h.take('/api/v1/meetings/bookings').resolve({ bookings: [] });
    await pN;
    assert.equal(bm.retainedGrantLinkForProvider('feishu'), 'https://auth.example.com/L2');
  });

  await t.test('Astra P2-2: incompatible replacement-ID repair ACKs route to reconcile, not booking_rebooked', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-rep36', title: 'Rep36', start: s1, end: futureIso(3), booking_id: 'BK-old', booking_repeat: 'once' };
    const bkOld = {
      id: 'BK-old', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      passcode_unreadable: true, next: { event_id: 'E-rep36', start: s1, end: futureIso(3) }
    };
    const cases = [
      { name: 'passcode_unreadable', ack: { id: 'BK-new', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1), passcode_unreadable: true, next: { event_id: 'E-rep36', start: s1, end: futureIso(3) } } },
      { name: 'wrong_event_id', ack: { id: 'BK-new', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1), passcode_unreadable: false, next: { event_id: 'E-other', start: s1, end: futureIso(3) } } },
      { name: 'missing_next', ack: { id: 'BK-new', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1), passcode_unreadable: false, next: null } }
    ];
    for (const c of cases) {
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkOld], futureIso(14));
      await pInit;
      const pRep = bm.repairCalendarBookingPasscode(h.model, 'BK-old', 'feishu', 'once', 'E-rep36', '1234');
      h.take('/api/v1/meetings/bookings').resolve(c.ack);
      assert.equal(await pRep, null);
      assert.notEqual(bm.lastErrorCode, 'booking_rebooked', `${c.name}: must not report booking_rebooked`);
      assert.equal(bm.reconcileRequired, true, `${c.name}: must latch reconcileRequired`);
    }

    // Valid series replacement-ID ACK with null next still classifies as booking_rebooked
    const hS = createMeetingsHarness();
    const bmS = new MeetingsBookingModel();
    const bkSeries = { ...bkOld, repeat: 'series' };
    const pSInit = bmS.refresh(hS.model);
    await hS.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, repeating: true, booking_repeat: 'series' }], [bkSeries], futureIso(14));
    await pSInit;
    const pSRep = bmS.repairCalendarBookingPasscode(hS.model, 'BK-old', 'feishu', 'series', 'E-rep36', '1234');
    hS.take('/api/v1/meetings/bookings').resolve({
      id: 'BK-new-s', provider: 'feishu', repeat: 'series', source: 'owner', created_at: futureIso(-1),
      passcode_unreadable: false, next: null
    });
    assert.equal(await pSRep, null);
    assert.equal(bmS.lastErrorCode, 'booking_rebooked');
  });

  await t.test('Astra P2-3: uncorrelated joined-detail failed/cancelled refutes dead requested candidate ID while keeping event joined', async () => {
    for (const termState of ['failed', 'cancelled']) {
      const s1 = futureIso(2);
      const ev = { provider: 'feishu', event_id: 'E-unc36', title: 'Unc36', start: s1, end: futureIso(3) };
      const bkReq = {
        id: 'BK-unc36', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
        next: { event_id: 'E-unc36', start: s1, end: futureIso(3), join_id: 'J-dead36' }
      };
      const h = createMeetingsHarness();
      const bm = new MeetingsBookingModel();
      const pInit = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
      await pInit;
      const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-unc36');
      h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
      await pAmb;
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [bkReq], futureIso(14));
      h.take('/api/v1/meetings/joins/J-dead36').resolve({ provider: 'feishu', join_id: 'J-dead36', state: termState });
      await flushMicrotasks();
      assert.equal(bm.effectiveBookingJoinStatusKey(bm.bookings[0]), termState === 'failed' ? 'meetings_join_state_failed' : 'meetings_join_state_cancelled');
      // After event-level joined disappears, lagging requested-only row stays suppressed
      const pLag = bm.refresh(h.model);
      await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkReq], futureIso(14));
      await pLag;
      assert.equal(bm.effectiveBookingJoinStatusKey(bm.bookings[0]), '', `${termState}: lagging requested row must stay refuted`);
    }
  });

  await t.test('Astra P2-4 & P2-5: Swarm identity change on overlap recovery fetches tail; 3-copy duplicate with growth keeps tail fallback', async () => {
    // 1. Identity change during overlap recovery must fetch fresh since_seq=0 tail instead of jumping to latest_seq=20
    const h1 = createMeetingsHarness();
    const sm1 = new SwarmBoardModel();
    const target = { assistant: false, mid: 'm36', sid: 's36' };
    const p1Init = sm1.refreshBoard(h1.model, target, false, 200);
    h1.take('/api/v1/sessions/m36/s36/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm36', session_id: 's36', latest_seq: 5, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-old', title: 'Old' },
      messages: [{ seq: 5, agent: 'a', text: 'five', time: '2026-12-18T00:00:00Z' }]
    });
    await p1Init;
    const p1Rec = sm1.refreshBoard(h1.model, target, true, 2);
    h1.take('/api/v1/sessions/m36/s36/swarm?since_seq=5&limit=2').resolve({
      present: true, active: true, machine_id: 'm36', session_id: 's36', latest_seq: 7, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-old', title: 'Old' },
      messages: [
        { seq: 6, agent: 'a', text: 'six', time: '2026-12-18T00:00:01Z' },
        { seq: 7, agent: 'a', text: '7a', time: '2026-12-18T00:00:02Z' }
      ]
    });
    await flushMicrotasks();
    // Overlap request encounters a brand new swarm with latest_seq=20, has_more=true
    h1.take('/api/v1/sessions/m36/s36/swarm?since_seq=6&limit=2').resolve({
      present: true, active: true, machine_id: 'm36', session_id: 's36', latest_seq: 20, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-new', title: 'New' },
      messages: [
        { seq: 7, agent: 'b', text: 'n7', time: '2026-12-18T00:00:03Z' },
        { seq: 8, agent: 'b', text: 'n8', time: '2026-12-18T00:00:04Z' }
      ]
    });
    await flushMicrotasks();
    h1.take('/api/v1/sessions/m36/s36/swarm?limit=2').resolve({
      present: true, active: true, machine_id: 'm36', session_id: 's36', latest_seq: 20, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-new', title: 'New' },
      messages: [
        { seq: 19, agent: 'b', text: 'n19', time: '2026-12-18T00:00:10Z' },
        { seq: 20, agent: 'b', text: 'n20', time: '2026-12-18T00:00:11Z' }
      ]
    });
    await p1Rec;
    assert.equal(sm1.board?.swarmId, 'sw-new');
    assert.deepEqual(sm1.board?.messages.map((m) => m.text), ['n19', 'n20']);

    // 2. 3 duplicate copies (7a, 7b, 7c) + newly appended 8 during limit=2 overlap recovery
    const h2 = createMeetingsHarness();
    const sm2 = new SwarmBoardModel();
    const p2Init = sm2.refreshBoard(h2.model, target, false, 200);
    h2.take('/api/v1/sessions/m36/s36/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm36', session_id: 's36', latest_seq: 5, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-g', title: 'Grow' },
      messages: [{ seq: 5, agent: 'a', text: 'five', time: '2026-12-18T00:00:00Z' }]
    });
    await p2Init;
    const p2Inc = sm2.refreshBoard(h2.model, target, true, 2);
    h2.take('/api/v1/sessions/m36/s36/swarm?since_seq=5&limit=2').resolve({
      present: true, active: true, machine_id: 'm36', session_id: 's36', latest_seq: 7, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-g', title: 'Grow' },
      messages: [
        { seq: 6, agent: 'a', text: 'six', time: '2026-12-18T00:00:01Z' },
        { seq: 7, agent: 'a', text: '7a', time: '2026-12-18T00:00:02Z' }
      ]
    });
    await flushMicrotasks();
    // Overlap from 6 returns [7a, 7b] with latest_seq=8, has_more=true (7c still behind 7b)
    h2.take('/api/v1/sessions/m36/s36/swarm?since_seq=6&limit=2').resolve({
      present: true, active: true, machine_id: 'm36', session_id: 's36', latest_seq: 8, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-g', title: 'Grow' },
      messages: [
        { seq: 7, agent: 'a', text: '7a', time: '2026-12-18T00:00:02Z' },
        { seq: 7, agent: 'a', text: '7b', time: '2026-12-18T00:00:03Z' }
      ]
    });
    await flushMicrotasks();
    // Bounded forward catch-up delivers seq=8
    h2.take('/api/v1/sessions/m36/s36/swarm?since_seq=7&limit=2').resolve({
      present: true, active: true, machine_id: 'm36', session_id: 's36', latest_seq: 8, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-g', title: 'Grow' },
      messages: [{ seq: 8, agent: 'a', text: 'eight', time: '2026-12-18T00:00:05Z' }]
    });
    await p2Inc;
    assert.equal(sm2.board?.messages.find((m) => m.seq === 8)?.text, 'eight');

    // Next incremental refresh MUST run since_seq=0 tail fallback so 7c converges over 7b
    const p2Tail = sm2.refreshBoard(h2.model, target, true, 2);
    h2.take('/api/v1/sessions/m36/s36/swarm?limit=2').resolve({
      present: true, active: true, machine_id: 'm36', session_id: 's36', latest_seq: 8, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-g', title: 'Grow' },
      messages: [
        { seq: 7, agent: 'a', text: '7c', time: '2026-12-18T00:00:04Z' },
        { seq: 8, agent: 'a', text: 'eight', time: '2026-12-18T00:00:05Z' }
      ]
    });
    await p2Tail;
    assert.equal(sm2.board?.messages.find((m) => m.seq === 7)?.text, '7c', 'tail fallback must converge newest duplicate copy 7c');
  });

  await t.test('Astra P2-6: definitive 404 on minimal waiting view clears activeJoin, hasRetryTarget, and canRetryLastJoin', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-p26', title: 'P26', start: s1, end: futureIso(3) };
    const bkW = {
      id: 'BK-p26', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-p26', start: s1, end: futureIso(3), join_id: 'J-p26', join_state: 'waiting' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-p26');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));
    h.take('/api/v1/meetings/joins/J-p26').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.joinId, 'J-p26');
    assert.equal(bm.hasRetryTarget(), true);

    const p404 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));
    h.take('/api/v1/meetings/joins/J-p26').reject(new HttpFailure(404, 'not_found', false, false, 'gone'));
    await p404;
    assert.equal(bm.activeJoin, null);
    assert.equal(bm.hasRetryTarget(), false);
    assert.equal(bm.canRetryLastJoin(), false);
    assert.equal(bm.canStartJoin(), true);
  });
});

test('Part A30 (R37): Regressions for Astra R36 P1-1..P1-2, P2-1..P2-5, Nit-1 & Opus R36 P1-1, P2-1..P2-3', async (t) => {
  await t.test('Opus P1-1: 404 on stale waiting ID A while live active join B runs on same occurrence preserves lastJoinTarget', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-op37', title: 'Op37', start: s1, end: futureIso(3) };
    const bkA = {
      id: 'BK-op37', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-op37', start: s1, end: futureIso(3), join_id: 'J-A', join_state: 'waiting' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-op37');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    // Direct test of helper: live join B owns lastJoinTarget on E-op37 while stale A gets 404
    bm.activeJoin = { provider: 'feishu', joinId: 'J-B', state: 'waiting', recordingId: '', reason: '', message: '', giveUpAt: '', retryable: false, action: 'none' };
    bm.setLastJoinTarget({ provider: 'feishu', eventId: 'E-op37', input: '', start: s1, end: futureIso(3), pageFrom: '' });
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkA], futureIso(14));
    h.take('/api/v1/meetings/joins/J-A').reject(new HttpFailure(404, 'not_found', false, false, 'gone'));
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.joinId, 'J-B', 'live join B must remain active');
    assert.equal(bm.hasRetryTarget(), true, 'lastJoinTarget for live join B must NOT be cleared by stale A 404');
  });

  await t.test('Astra P1-1 & Opus P2-1: cancelActiveJoin and recovery GET stay mutually exclusive; late DELETE preserves recordingId', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-cx37', title: 'Cx37', start: s1, end: futureIso(3) };
    const bkJ1 = {
      id: 'BK-cx37', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-cx37', start: s1, end: futureIso(3), join_id: 'J1', join_state: 'waiting' }
    };
    const bkJ2 = {
      id: 'BK-cx37', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-cx37', start: s1, end: futureIso(3), join_id: 'J2', join_state: 'waiting' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-cx37');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkJ1], futureIso(14));
    h.take('/api/v1/meetings/joins/J1').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.joinId, 'J1');

    // Start DELETE /joins/J1
    const pCancel = bm.cancelActiveJoin(h.model);
    const delReq = h.take('/api/v1/meetings/joins/J1');
    // Refresh during in-flight DELETE sees J2 -> MUST NOT dispatch GET /joins/J2 or replace J1
    const pMid = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkJ2], futureIso(14));
    await pMid;
    assert.equal(bm.activeJoin?.joinId, 'J1', 'recovery must not replace J1 while cancel is in flight');
    assert.equal(bm.joinReconcileRequired, true, 'reconcile barrier must stay latched during cancel');

    // Finish DELETE J1 -> cancelled; schedules post-cancel refresh
    delReq.resolve({ provider: 'feishu', join_id: 'J1', state: 'cancelled' });
    assert.equal(await pCancel, true);
    assert.equal(bm.activeJoin?.state, 'cancelled');

    // Late DELETE returning joined without recording_id preserves existing recordingId enrichment
    const h2 = createMeetingsHarness();
    const bm2 = new MeetingsBookingModel();
    const p2Init = bm2.refresh(h2.model);
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await p2Init;
    const p2J = bm2.joinOccurrence(h2.model, 'feishu', 'E-cx37');
    h2.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-late37', state: 'waiting' });
    await p2J;
    const p2C = bm2.cancelActiveJoin(h2.model);
    const del2 = h2.take('/api/v1/meetings/joins/J-late37');
    bm2.activeJoin = { provider: 'feishu', joinId: 'J-late37', state: 'joined', recordingId: 'rec-keep37', reason: '', message: '', giveUpAt: '', retryable: false, action: 'none' };
    del2.resolve({ provider: 'feishu', join_id: 'J-late37', state: 'joined' });
    assert.equal(await p2C, false);
    assert.equal(bm2.activeJoin?.recordingId, 'rec-keep37', 'late cancel ACK must preserve existing recordingId');
  });

  await t.test('Astra P1-2: confirmed active joined stays joined on lagging waiting refresh and loadMoreUpcoming', async () => {
    const s1 = futureIso(2);
    const s2 = futureIso(6);
    const u4 = futureIso(4);
    const ev1 = { provider: 'feishu', event_id: 'E-jm37', title: 'JM37', start: s1, end: futureIso(3) };
    const ev2 = { provider: 'feishu', event_id: 'E-jm37-2', title: 'JM37-2', start: s2, end: futureIso(7) };
    const bkW = {
      id: 'BK-jm37', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-jm37', start: s1, end: futureIso(3), join_id: 'J-jm37', join_state: 'waiting' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev1], [], u4);
    await pInit;
    const pJ = bm.joinOccurrence(h.model, 'feishu', 'E-jm37');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-jm37', state: 'waiting' });
    await pJ;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev1, join_state: 'waiting' }], [bkW], u4);
    const pPoll = bm.pollActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/J-jm37').resolve({ provider: 'feishu', join_id: 'J-jm37', state: 'joined', recording_id: 'rec-jm37' });
    await pPoll;
    // Follow-up refresh returns lagging waiting snapshot for J-jm37
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev1, join_state: 'waiting' }], [bkW], u4);
    assert.equal(bm.bookings[0].next?.joinState, 'joined', 'confirmed active joined booking must not regress to waiting');
    assert.equal(bm.events[0].joinState, 'joined', 'confirmed active joined occurrence must not regress to waiting');

    // Pagination merge also preserves joined over lagging waiting boundary occurrence
    const pMore = bm.loadMoreUpcoming(h.model, 14);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(u4)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }],
      events: [{ ...ev1, join_state: 'waiting' }, ev2],
      until: futureIso(14)
    });
    await pMore;
    assert.equal(bm.events.find((e) => e.eventId === 'E-jm37')?.joinState, 'joined', 'pagination must not regress joined to waiting');
  });

  await t.test('Astra P2-1: GET(A) -> POST(B) -> retry returns B, then post-POST GET(C) returns C', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], [], [], futureIso(14));
    await pInit;
    const pPost = bm.requestCalendarGrant(h.model, bm.providers[0]);
    const postReq = h.take('/api/v1/meetings/calendar-grant');

    // Overlapping GET publishes server resume link A before POST resolves
    const pGetA = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/A' }], [], [], futureIso(14));
    await pGetA;

    // POST completes with newer B
    postReq.resolve({ link: 'https://auth.example.com/B' });
    assert.equal(await pPost, 'https://auth.example.com/B');
    // Retry immediately prefers unvalidated POST B over stale GET A
    assert.equal(await bm.requestCalendarGrant(h.model, bm.providers[0]), 'https://auth.example.com/B');

    // Subsequent genuinely post-POST GET publishes C -> C wins
    const pGetC = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: true, grant_link: 'https://auth.example.com/C' }], [], [], futureIso(14));
    await pGetC;
    assert.equal(await bm.requestCalendarGrant(h.model, bm.providers[0]), 'https://auth.example.com/C');
  });

  await t.test('Astra P2-2: repair reconciliation rejects one-off missing next or wrong event_id', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-rr37', title: 'RR37', start: s1, end: futureIso(3), booking_id: 'BK-rr37', booking_repeat: 'once' };
    const bkOld = {
      id: 'BK-rr37', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      passcode_unreadable: true, next: { event_id: 'E-rr37', start: s1, end: futureIso(3) }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkOld], futureIso(14));
    await pInit;
    const pRep = bm.repairCalendarBookingPasscode(h.model, 'BK-rr37', 'feishu', 'once', 'E-rr37', '1234');
    h.take('/api/v1/meetings/bookings').resolve({ invalid: true });
    await pRep;
    // Drain auto-refresh with missing next -> must NOT confirm repair
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [{ ...bkOld, passcode_unreadable: false, next: null }], futureIso(14));
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // Start another repair with wrong event_id on reconcile -> must NOT confirm
    const pInit2 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkOld], futureIso(14));
    await pInit2;
    const pRep2 = bm.repairCalendarBookingPasscode(h.model, 'BK-rr37', 'feishu', 'once', 'E-rr37', '1234');
    h.take('/api/v1/meetings/bookings').resolve({ invalid: true });
    await pRep2;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [{ ...bkOld, passcode_unreadable: false, next: { event_id: 'E-wrong', start: s1, end: futureIso(3) } }], futureIso(14));
    assert.equal(bm.lastErrorCode, 'booking_unconfirmed');

    // Exact matching event_id confirms repair cleanly
    const pInit3 = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [bkOld], futureIso(14));
    await pInit3;
    const pRep3 = bm.repairCalendarBookingPasscode(h.model, 'BK-rr37', 'feishu', 'once', 'E-rr37', '1234');
    h.take('/api/v1/meetings/bookings').resolve({ invalid: true });
    await pRep3;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [{ ...bkOld, passcode_unreadable: false }], futureIso(14));
    assert.equal(bm.lastErrorCode, '');
    assert.equal(bm.reconcileRequired, false);
  });

  await t.test('Astra P2-3, P2-4 & Opus P2-3: Swarm overlap identity failure surfaces error; intermediate split converges; tail fallback survives catch-up', async () => {
    const target = { assistant: false, mid: 'm37', sid: 's37' };
    // 1. Overlap-detected identity change whose fresh tail fetch fails 500 surfaces swarm_load_failed
    const h1 = createMeetingsHarness();
    const sm1 = new SwarmBoardModel();
    const p1Init = sm1.refreshBoard(h1.model, target, false, 200);
    h1.take('/api/v1/sessions/m37/s37/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm37', session_id: 's37', latest_seq: 5, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-old37', title: 'Old' },
      messages: [{ seq: 5, agent: 'a', text: 'five', time: '2026-12-18T00:00:00Z' }]
    });
    await p1Init;
    const p1Rec = sm1.refreshBoard(h1.model, target, true, 2);
    h1.take('/api/v1/sessions/m37/s37/swarm?since_seq=5&limit=2').resolve({
      present: true, active: true, machine_id: 'm37', session_id: 's37', latest_seq: 7, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-old37', title: 'Old' },
      messages: [{ seq: 6, agent: 'a', text: 'six', time: '2026-12-18T00:00:01Z' }, { seq: 7, agent: 'a', text: '7a', time: '2026-12-18T00:00:02Z' }]
    });
    await flushMicrotasks();
    h1.take('/api/v1/sessions/m37/s37/swarm?since_seq=6&limit=2').resolve({
      present: true, active: true, machine_id: 'm37', session_id: 's37', latest_seq: 20, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-new37', title: 'New' },
      messages: [{ seq: 7, agent: 'b', text: 'n7', time: '2026-12-18T00:00:03Z' }, { seq: 8, agent: 'b', text: 'n8', time: '2026-12-18T00:00:04Z' }]
    });
    await flushMicrotasks();
    h1.take('/api/v1/sessions/m37/s37/swarm?limit=2').reject(new HttpFailure(500, 'unavailable', false, false, 'boom'));
    await p1Rec;
    assert.equal(sm1.board, null);
    assert.equal(sm1.errorCode, 'swarm_load_failed');
    const p1Retry = sm1.refreshBoard(h1.model, target, true, 2);
    h1.take('/api/v1/sessions/m37/s37/swarm?limit=2').resolve({
      present: true, active: true, machine_id: 'm37', session_id: 's37', latest_seq: 20, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-new37', title: 'New' },
      messages: [{ seq: 20, agent: 'b', text: 'n20', time: '2026-12-18T00:00:10Z' }]
    });
    await p1Retry;
    assert.equal(sm1.board?.swarmId, 'sw-new37');

    // 2. Intermediate split [11, 12(old), 12(new), 13] with deliveredSeq=10, limit=2 converges 12(new) and 13
    const h2 = createMeetingsHarness();
    const sm2 = new SwarmBoardModel();
    const p2Init = sm2.refreshBoard(h2.model, target, false, 200);
    h2.take('/api/v1/sessions/m37/s37/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm37', session_id: 's37', latest_seq: 10, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-mid37', title: 'Mid' },
      messages: [{ seq: 10, agent: 'a', text: 'ten', time: '2026-12-18T00:00:00Z' }]
    });
    await p2Init;
    const p2Inc = sm2.refreshBoard(h2.model, target, true, 2);
    h2.take('/api/v1/sessions/m37/s37/swarm?since_seq=10&limit=2').resolve({
      present: true, active: true, machine_id: 'm37', session_id: 's37', latest_seq: 13, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-mid37', title: 'Mid' },
      messages: [{ seq: 11, agent: 'a', text: 'm11', time: '2026-12-18T00:00:01Z' }, { seq: 12, agent: 'a', text: '12-old', time: '2026-12-18T00:00:02Z' }]
    });
    await flushMicrotasks();
    h2.take('/api/v1/sessions/m37/s37/swarm?since_seq=11&limit=2').resolve({
      present: true, active: true, machine_id: 'm37', session_id: 's37', latest_seq: 13, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-mid37', title: 'Mid' },
      messages: [{ seq: 12, agent: 'a', text: '12-old', time: '2026-12-18T00:00:02Z' }, { seq: 12, agent: 'a', text: '12-new', time: '2026-12-18T00:00:03Z' }]
    });
    await flushMicrotasks();
    h2.take('/api/v1/sessions/m37/s37/swarm?since_seq=12&limit=2').resolve({
      present: true, active: true, machine_id: 'm37', session_id: 's37', latest_seq: 13, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-mid37', title: 'Mid' },
      messages: [{ seq: 13, agent: 'a', text: 'm13', time: '2026-12-18T00:00:04Z' }]
    });
    await p2Inc;
    assert.equal(sm2.board?.messages.find((m) => m.seq === 12)?.text, '12-new');
    assert.equal(sm2.board?.messages.find((m) => m.seq === 13)?.text, 'm13');

    // Opus P2-3: next incremental refresh still runs since_seq=0 tail fallback after boundary overflow + forward catch-up
    const p2Tail = sm2.refreshBoard(h2.model, target, true, 2);
    h2.take('/api/v1/sessions/m37/s37/swarm?limit=2').resolve({
      present: true, active: true, machine_id: 'm37', session_id: 's37', latest_seq: 13, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-mid37', title: 'Mid' },
      messages: [{ seq: 12, agent: 'a', text: '12-final', time: '2026-12-18T00:00:03Z' }, { seq: 13, agent: 'a', text: 'm13', time: '2026-12-18T00:00:04Z' }]
    });
    await p2Tail;
    assert.equal(sm2.board?.messages.find((m) => m.seq === 12)?.text, '12-final');
  });

  await t.test('Astra P2-5 & Opus P2-2: page-2 ID-less joined revisit registers observation & read-only card; hydrate clears matching activeJoin', async () => {
    const p1Until = futureIso(14);
    const p2Start = futureIso(20);
    const p2End = futureIso(21);
    const evP2 = { provider: 'feishu', event_id: 'E-p2j37', title: 'Page2 Meeting', start: p2Start, end: p2End };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    await pInit;
    const pMore = bm.loadMoreUpcoming(h.model, 14);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evP2], until: futureIso(28)
    });
    await pMore;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-p2j37');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    // First-window refresh omits E-p2j37 -> targeted revisit returns ID-less join_state='joined'
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...evP2, join_state: 'joined' }], until: futureIso(28)
    });
    await flushMicrotasks();
    assert.equal(bm.joinReconcileRequired, false);
    assert.equal(bm.activeJoin?.state, 'joined');
    assert.equal(bm.activeJoin?.joinId, '');
    assert.equal(bm.activeJoinLabel, 'Page2 Meeting');

    // Opus P2-2: uncorrelated failed detail in hydrateJoinedDetail clears matching minimal waiting activeJoin
    const s1 = futureIso(2);
    const evH = { provider: 'feishu', event_id: 'E-hyd37', title: 'Hyd37', start: s1, end: futureIso(3) };
    const bkReq = {
      id: 'BK-hyd37', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-hyd37', start: s1, end: futureIso(3), join_id: 'J-hyd37' }
    };
    const h2 = createMeetingsHarness();
    const bm2 = new MeetingsBookingModel();
    const p2Init = bm2.refresh(h2.model);
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [evH], [], futureIso(14));
    await p2Init;
    const p2Amb = bm2.joinOccurrence(h2.model, 'feishu', 'E-hyd37');
    h2.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await p2Amb;
    bm2.activeJoin = { provider: 'feishu', joinId: 'J-hyd37', state: 'waiting', recordingId: '', reason: '', message: '', giveUpAt: '', retryable: false, action: 'none' };
    await h2.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...evH, join_state: 'joined' }], [bkReq], futureIso(14));
    h2.take('/api/v1/meetings/joins/J-hyd37').resolve({ provider: 'feishu', join_id: 'J-hyd37', state: 'failed' });
    await flushMicrotasks();
    assert.equal(bm2.activeJoin, null, 'uncorrelated terminal candidate matching activeJoin must clear it');
  });
});

test('Part A31 (R38): Regressions for Astra R37 P1-1, P2-1..P2-5, Nit-1 & Opus R37 P2-1..P2-5', async (t) => {
  await t.test('Astra P1-1: refresh seeing joined while cancelActiveJoin DELETE is in flight defers reconciliation and preserves DELETE outcome/recordingId', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-cj38', title: 'CJ38', start: s1, end: futureIso(3) };
    const bkW = {
      id: 'BK-cj38', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-cj38', start: s1, end: futureIso(3), join_id: 'J-cj38', join_state: 'waiting' }
    };
    const bkJ = {
      id: 'BK-cj38', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-cj38', start: s1, end: futureIso(3), join_id: 'J-cj38', join_state: 'joined' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-cj38');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));
    h.take('/api/v1/meetings/joins/J-cj38').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.joinId, 'J-cj38');
    const attemptBeforeCancel = bm.activeJoinAttemptId;

    const pCancel = bm.cancelActiveJoin(h.model);
    const delReq = h.take('/api/v1/meetings/joins/J-cj38');
    // Full refresh sees booking joined while DELETE is in flight -> must NOT dispatch GET /joins/J-cj38 or bump attemptId
    const pMid = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [bkJ], futureIso(14));
    await pMid;
    assert.equal(h.queue.filter((r) => r.path === '/api/v1/meetings/joins/J-cj38').length, 0, 'no GET hydration during DELETE');
    assert.equal(bm.activeJoinAttemptId, attemptBeforeCancel, 'attemptId must stay owned by in-flight DELETE');

    delReq.resolve({ provider: 'feishu', join_id: 'J-cj38', state: 'joined', recording_id: 'rec-late38' });
    assert.equal(await pCancel, false);
    assert.equal(bm.activeJoin?.state, 'joined');
    assert.equal(bm.activeJoin?.recordingId, 'rec-late38');
    assert.equal(bm.activeJoinCancelLate, true);
    assert.equal(bm.joinReconcileRequired, false);
  });

  await t.test('Astra P2-1: delayed Skip ACK carrying lagging waiting does not regress confirmed active joined booking', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-sk38', title: 'SK38', start: s1, end: futureIso(3), repeating: true, booking_id: 'BK-sk38', booking_repeat: 'series' };
    const bkW = {
      id: 'BK-sk38', provider: 'feishu', repeat: 'series', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-sk38', start: s1, end: futureIso(3), join_id: 'J-sk38', join_state: 'waiting' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: '' }], [], futureIso(14));
    await pInit;
    const pJ = bm.joinOccurrence(h.model, 'feishu', 'E-sk38');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-sk38', state: 'waiting' });
    await pJ;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));

    // Skip a later occurrence (in flight)
    const pSkip = bm.skipBookingOccurrence(h.model, 'BK-sk38', 'E-sk38-later');
    const skipReq = h.take('/api/v1/meetings/bookings/BK-sk38/skip');

    // Intervening poll confirms J-sk38 is joined
    const pPoll = bm.pollActiveJoin(h.model);
    h.take('/api/v1/meetings/joins/J-sk38').resolve({ provider: 'feishu', join_id: 'J-sk38', state: 'joined', recording_id: 'rec-sk38' });
    await pPoll;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [{ ...bkW, next: { ...bkW.next, join_state: 'joined' } }], futureIso(14));

    // Delayed Skip ACK carries lagging waiting state; follow-up refresh fails 503
    skipReq.resolve(bkW);
    await flushMicrotasks();
    h.take('/api/v1/meetings/upcoming').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await pSkip;
    assert.equal(bm.bookings.find((b) => b.id === 'BK-sk38')?.next?.joinState, 'joined', 'delayed Skip ACK must not regress joined row to waiting');
  });

  await t.test('Astra P2-2, P2-3 & Opus P2-2: sanitized ID-less joined label, pagination preservation & explicit terminal teardown', async () => {
    const p1Until = futureIso(14);
    const p2Start = futureIso(20);
    const p2End = futureIso(21);
    const evUnsafe = {
      provider: 'feishu', event_id: 'E-san38',
      title: 'https://meet.example.com/abc?pwd=secret',
      meeting_display: 'Team Sync',
      start: p2Start, end: p2End
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    await pInit;
    const pMore = bm.loadMoreUpcoming(h.model, 14);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [evUnsafe], until: futureIso(28)
    });
    await pMore;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-san38');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [], [], p1Until);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...evUnsafe, join_state: 'joined' }], until: futureIso(28)
    });
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.state, 'joined');
    assert.equal(bm.activeJoin?.joinId, '');
    assert.equal(bm.activeJoinLabel.includes('pwd=secret'), false, 'URL/token must be sanitized');
    assert.equal(bm.activeJoinLabel, 'Team Sync');
    assert.equal(await bm.cancelActiveJoin(h.model), false, 'cancelActiveJoin short-circuits on ID-less card');

    // loadMoreUpcoming returning E-san38 with lagging '' preserves joined
    const pMoreLag = bm.loadMoreUpcoming(h.model, 14);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [{ ...evUnsafe, join_state: '' }], until: futureIso(28)
    });
    await pMoreLag;
    assert.equal(bm.events.find((e) => e.eventId === 'E-san38')?.joinState, 'joined');
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-san38'), false);

    // Explicit terminal event clears the stale read-only ID-less card
    const pTerm = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...evUnsafe, join_state: 'failed' }], [], futureIso(28));
    await pTerm;
    assert.equal(bm.activeJoin, null, 'explicit terminal occurrence clears ID-less joined card');
    assert.equal(bm.events.find((e) => e.eventId === 'E-san38')?.joinState, 'failed', 'explicit terminal event state must remain failed');
  });

  await t.test('Astra P2-4, P2-5 & Nit-1: interrupted intermediate overlap persists; long backlog finishes forward before tail fallback; metadataOnly clears pending', async () => {
    const target = { assistant: false, mid: 'm38', sid: 's38' };
    // 1. Interrupted intermediate overlap persists pendingDuplicateBoundarySeq immediately
    const h1 = createMeetingsHarness();
    const sm1 = new SwarmBoardModel();
    const p1Init = sm1.refreshBoard(h1.model, target, false, 200);
    h1.take('/api/v1/sessions/m38/s38/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 10, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38a', title: 'A' },
      messages: [{ seq: 10, agent: 'a', text: 'ten', time: '2026-12-18T00:00:00Z' }]
    });
    await p1Init;
    const p1Int = sm1.refreshBoard(h1.model, target, true, 2);
    h1.take('/api/v1/sessions/m38/s38/swarm?since_seq=10&limit=2').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 14, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38a', title: 'A' },
      messages: [{ seq: 11, agent: 'a', text: 'm11', time: '2026-12-18T00:00:01Z' }, { seq: 12, agent: 'a', text: '12-old', time: '2026-12-18T00:00:02Z' }]
    });
    await flushMicrotasks();
    h1.take('/api/v1/sessions/m38/s38/swarm?since_seq=11&limit=2').reject(new HttpFailure(500, 'err', false, false, 'boom'));
    await p1Int;
    // Next incremental refresh MUST still start from since_seq=11!
    const p1Rec = sm1.refreshBoard(h1.model, target, true, 2);
    h1.take('/api/v1/sessions/m38/s38/swarm?since_seq=11&limit=2').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 14, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38a', title: 'A' },
      messages: [{ seq: 12, agent: 'a', text: '12-new', time: '2026-12-18T00:00:02Z' }, { seq: 13, agent: 'a', text: 'm13', time: '2026-12-18T00:00:03Z' }]
    });
    await flushMicrotasks();
    h1.take('/api/v1/sessions/m38/s38/swarm?since_seq=12&limit=2').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 14, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38a', title: 'A' },
      messages: [{ seq: 14, agent: 'a', text: 'm14', time: '2026-12-18T00:00:04Z' }]
    });
    await p1Rec;
    assert.equal(sm1.board?.messages.find((m) => m.seq === 12)?.text, '12-new');
    assert.deepEqual(sm1.board?.messages.map((m) => m.seq), [10, 11, 12, 13, 14]);

    // 2. Long backlog: deferred tail fallback waits until forward catch-up reaches high-water mark
    const h2 = createMeetingsHarness();
    const sm2 = new SwarmBoardModel();
    const p2Init = sm2.refreshBoard(h2.model, target, false, 200);
    h2.take('/api/v1/sessions/m38/s38/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 10, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38b', title: 'B' },
      messages: [{ seq: 10, agent: 'a', text: 'ten', time: '2026-12-18T00:00:00Z' }]
    });
    await p2Init;
    const p2Run1 = sm2.refreshBoard(h2.model, target, true, 2);
    h2.take('/api/v1/sessions/m38/s38/swarm?since_seq=10&limit=2').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 18, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38b', title: 'B' },
      messages: [{ seq: 11, agent: 'a', text: '11', time: '2026-12-18T00:00:01Z' }, { seq: 12, agent: 'a', text: '12a', time: '2026-12-18T00:00:02Z' }]
    });
    await flushMicrotasks();
    // Overflow at seq=12 sets pendingDuplicateTailFallback=true while advancing
    h2.take('/api/v1/sessions/m38/s38/swarm?since_seq=11&limit=2').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 18, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38b', title: 'B' },
      messages: [{ seq: 12, agent: 'a', text: '12a', time: '2026-12-18T00:00:02Z' }, { seq: 12, agent: 'a', text: '12b', time: '2026-12-18T00:00:03Z' }]
    });
    await flushMicrotasks();
    h2.take('/api/v1/sessions/m38/s38/swarm?since_seq=12&limit=2').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 18, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38b', title: 'B' },
      messages: [{ seq: 13, agent: 'a', text: '13', time: '2026-12-18T00:00:04Z' }, { seq: 14, agent: 'a', text: '14', time: '2026-12-18T00:00:05Z' }]
    });
    await flushMicrotasks();
    h2.take('/api/v1/sessions/m38/s38/swarm?since_seq=13&limit=2').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 18, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38b', title: 'B' },
      messages: [{ seq: 14, agent: 'a', text: '14', time: '2026-12-18T00:00:05Z' }, { seq: 15, agent: 'a', text: '15', time: '2026-12-18T00:00:06Z' }]
    });
    await flushMicrotasks();
    h2.take('/api/v1/sessions/m38/s38/swarm?since_seq=14&limit=2').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 18, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38b', title: 'B' },
      messages: [{ seq: 15, agent: 'a', text: '15', time: '2026-12-18T00:00:06Z' }, { seq: 16, agent: 'a', text: '16', time: '2026-12-18T00:00:07Z' }]
    });
    await p2Run1;

    // Refresh 2 MUST continue forward from since_seq=15 (NOT jump to since_seq=0 tail!)
    const p2Run2 = sm2.refreshBoard(h2.model, target, true, 2);
    h2.take('/api/v1/sessions/m38/s38/swarm?since_seq=15&limit=2').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 18, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38b', title: 'B' },
      messages: [{ seq: 16, agent: 'a', text: '16', time: '2026-12-18T00:00:07Z' }, { seq: 17, agent: 'a', text: '17', time: '2026-12-18T00:00:08Z' }]
    });
    await flushMicrotasks();
    h2.take('/api/v1/sessions/m38/s38/swarm?since_seq=16&limit=2').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 18, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38b', title: 'B' },
      messages: [{ seq: 17, agent: 'a', text: '17', time: '2026-12-18T00:00:08Z' }, { seq: 18, agent: 'a', text: '18', time: '2026-12-18T00:00:09Z' }]
    });
    await p2Run2;
    assert.deepEqual(sm2.board?.messages.map((m) => m.seq), [10, 11, 12, 13, 14, 15, 16, 17, 18], 'zero gaps across long backlog');

    // Refresh 3 now runs the deferred since_seq=0 tail fallback cleanly
    const p2Tail = sm2.refreshBoard(h2.model, target, true, 2);
    h2.take('/api/v1/sessions/m38/s38/swarm?limit=2').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 18, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38b', title: 'B' },
      messages: [{ seq: 17, agent: 'a', text: '17', time: '2026-12-18T00:00:08Z' }, { seq: 18, agent: 'a', text: '18', time: '2026-12-18T00:00:09Z' }]
    });
    await p2Tail;

    // 3. metadataOnly identity change clears pending duplicate fields
    const p2Meta = sm2.refreshBoard(h2.model, target, true, 0);
    h2.take('/api/v1/sessions/m38/s38/swarm?since_seq=18&limit=0').resolve({
      present: true, active: true, machine_id: 'm38', session_id: 's38', latest_seq: 2, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-38c', title: 'C' }, messages: []
    });
    await p2Meta;
    assert.equal(sm2.board?.swarmId, 'sw-38c');
  });

  await t.test('Opus P2-4: stale unvalidated POST link ignored once provider is no longer needs_grant', async () => {
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'needs_grant', grant_pending: false }], [], [], futureIso(14));
    await pInit;
    const pPost = bm.requestCalendarGrant(h.model, bm.providers[0]);
    h.take('/api/v1/meetings/calendar-grant').resolve({ link: 'https://auth.example.com/post38' });
    assert.equal(await pPost, 'https://auth.example.com/post38');
    bm.providers = [{ provider: 'feishu', calendar: 'ready', grantPending: false, grantLink: '' }];
    assert.equal(await bm.requestCalendarGrant(h.model, bm.providers[0]), '', 'must not reopen grant flow once ready');
  });
});

test('Part A32 (R39): Regressions for Astra R38 P2-3, P2-4 & Opus R38 P2-2, P2-3, P2-5', async (t) => {
  await t.test('Astra P2-3: confirmed waiting card suppresses unavailable reconcile unlock during provider outage', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-w39', title: 'W39', start: s1, end: futureIso(3) };
    const bkW = {
      id: 'BK-w39', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-w39', start: s1, end: futureIso(3), join_id: 'J-w39', join_state: 'waiting' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-w39');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(504, 'unavailable', true, false, ''));
    await pAmb;
    // Booking confirms waiting join with ID; detail GET fails 503; calendar provider is omitted/unavailable.
    await h.drainRefresh([{ provider: 'zoom', calendar: 'ready' }], [], [bkW], futureIso(14));
    h.take('/api/v1/meetings/joins/J-w39').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    assert.equal(bm.activeJoin?.state, 'waiting');
    assert.equal(bm.activeJoin?.joinId, 'J-w39');
    assert.equal(bm.joinReconcileProviderUnavailable, true);
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), false, 'must not offer unlock while confirmed waiting card blocks joining');
    assert.equal(bm.canStartJoin(), false);
  });

  await t.test('Astra P2-4 & Opus P2-2: cancel ownership fence preserves newer deferred flag & unifies pendingJoinedDetail during cancel', async () => {
    const s1 = futureIso(2);
    const ev = { provider: 'feishu', event_id: 'E-cf39', title: 'CF39', start: s1, end: futureIso(3) };
    const bkW = {
      id: 'BK-cf39', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-cf39', start: s1, end: futureIso(3), join_id: 'J-cf39a', join_state: 'waiting' }
    };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInit;
    const pJoinA = bm.joinOccurrence(h.model, 'feishu', 'E-cf39');
    h.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-cf39a', state: 'waiting' });
    await pJoinA;
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));

    // Session A starts DELETE (in flight)
    const pCancelA = bm.cancelActiveJoin(h.model);
    const delA = h.take('/api/v1/meetings/joins/J-cf39a');

    // Reset simulates session teardown; Session B starts a new cancel with deferred reconcile flag set
    bm.reset();
    const hB = createMeetingsHarness();
    const pInitB = bm.refresh(hB.model);
    await hB.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInitB;
    const pJoinB = bm.joinOccurrence(hB.model, 'feishu', 'E-cf39');
    hB.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-cf39b', state: 'waiting' });
    await pJoinB;
    await hB.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [{ ...bkW, next: { ...bkW.next, join_id: 'J-cf39b' } }], futureIso(14));
    const pCancelB = bm.cancelActiveJoin(hB.model);
    const delB = hB.take('/api/v1/meetings/joins/J-cf39b');
    // Trigger a refresh during Session B's cancel so needsPostCancelReconcileRefresh = true on Session B
    bm.joinReconcileRequired = true;
    bm.pendingUncertainJoin = { provider: 'feishu', eventId: 'E-cf39', start: s1, end: futureIso(3), pageFrom: '' };
    const pMidB = bm.refresh(hB.model);
    await hB.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [bkW], futureIso(14));
    await pMidB;

    // Now stale Session A DELETE settles -> must NOT clear Session B's cancellingJoin or trigger Session A refresh
    delA.reject(new HttpFailure(503, 'unavailable', false, false, 'stale A'));
    assert.equal(await pCancelA, false);
    assert.equal(h.queue.length, 0, 'superseded cancel A must not trigger refresh on model A');
    assert.equal(hB.queue.length, 0, 'superseded cancel A must not consume Session B deferred refresh flag');
    assert.equal(bm.cancellingJoin, true, 'Session B cancellingJoin must remain set');

    // Session B DELETE fails 503 -> its own finally MUST trigger follow-up refresh
    delB.reject(new HttpFailure(503, 'unavailable', false, false, 'fail B'));
    assert.equal(await pCancelB, false);
    assert.equal(bm.cancellingJoin, false);
    assert.equal(hB.queue.some((r) => r.path.startsWith('/api/v1/meetings/upcoming')), true, 'Session B finally triggers deferred refresh');
    await hB.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));

    // (b) Opus P2-2: refresh during active cancel with pendingJoinedDetail defers hydration;
    // DELETE 503 triggers follow-up refresh promoting & hydrating joined + recordingId;
    // DELETE cancelled clears pendingJoinedDetail to null.
    const hC = createMeetingsHarness();
    const bmC = new MeetingsBookingModel();
    const pInitC = bmC.refresh(hC.model);
    await hC.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInitC;
    const pJoinC = bmC.joinOccurrence(hC.model, 'feishu', 'E-cf39');
    hC.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-cf39c', state: 'waiting' });
    await pJoinC;
    await hC.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
    const bkJoinedC = {
      id: 'BK-cf39c', provider: 'feishu', repeat: 'once', source: 'owner', created_at: futureIso(-1),
      next: { event_id: 'E-cf39', start: s1, end: futureIso(3), join_id: 'J-cf39c', join_state: 'joined' }
    };
    const pCancelC = bmC.cancelActiveJoin(hC.model);
    const delC = hC.take('/api/v1/meetings/joins/J-cf39c');
    bmC.pendingJoinedDetail = { provider: 'feishu', eventId: 'E-cf39', joinId: 'J-cf39c', joinIdMatchesState: true, start: s1, end: futureIso(3), pageFrom: '' };
    const pRefC = bmC.refresh(hC.model);
    await hC.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [bkJoinedC], futureIso(14));
    await pRefC;
    assert.equal(hC.queue.filter((r) => r.path === '/api/v1/meetings/joins/J-cf39c').length, 0, 'no GET hydration during active DELETE');
    delC.reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    assert.equal(await pCancelC, false);
    await hC.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'joined' }], [bkJoinedC], futureIso(14));
    hC.take('/api/v1/meetings/joins/J-cf39c').resolve({ provider: 'feishu', join_id: 'J-cf39c', state: 'joined', recording_id: 'rec-cf39c' });
    await flushMicrotasks();
    assert.equal(bmC.activeJoin?.state, 'joined');
    assert.equal(bmC.activeJoin?.recordingId, 'rec-cf39c');
    assert.equal(bmC.pendingJoinedDetail, null);

    // Cancelled DELETE clears pendingJoinedDetail to null
    const hD = createMeetingsHarness();
    const bmD = new MeetingsBookingModel();
    const pInitD = bmD.refresh(hD.model);
    await hD.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev], [], futureIso(14));
    await pInitD;
    const pJoinD = bmD.joinOccurrence(hD.model, 'feishu', 'E-cf39');
    hD.take('/api/v1/meetings/join').resolve({ provider: 'feishu', join_id: 'J-cf39d', state: 'waiting' });
    await pJoinD;
    await hD.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [{ ...ev, join_state: 'waiting' }], [], futureIso(14));
    const pCancelD = bmD.cancelActiveJoin(hD.model);
    const delD = hD.take('/api/v1/meetings/joins/J-cf39d');
    bmD.pendingJoinedDetail = { provider: 'feishu', eventId: 'E-cf39', joinId: 'J-cf39d', joinIdMatchesState: true, start: s1, end: futureIso(3), pageFrom: '' };
    delD.resolve({ provider: 'feishu', join_id: 'J-cf39d', state: 'cancelled' });
    assert.equal(await pCancelD, true);
    assert.equal(bmD.pendingJoinedDetail, null, 'cancelled DELETE clears pendingJoinedDetail');
  });

  await t.test('Opus P2-5: loadMoreUpcoming does not let stale earlier-page rows clear protected observations', async () => {
    const p1Until = futureIso(14);
    const s1 = futureIso(2);
    const s2 = futureIso(20);
    const ev1 = { provider: 'feishu', event_id: 'E-p1-39', title: 'Page1', start: s1, end: futureIso(3) };
    const ev2 = { provider: 'feishu', event_id: 'E-p2-39', title: 'Page2', start: s2, end: futureIso(21) };
    const h = createMeetingsHarness();
    const bm = new MeetingsBookingModel();
    const pInit = bm.refresh(h.model);
    await h.drainRefresh([{ provider: 'feishu', calendar: 'ready' }], [ev1], [], p1Until);
    await pInit;
    // Ambiguous join on E-p1-39: /upcoming succeeds with ev1 (joinState:''), /bookings fails 503 ->
    // deliberate refresh repeats bookings outage while upcomingSnapshotCurrent stays true -> user acknowledges unlock.
    const pAmb = bm.joinOccurrence(h.model, 'feishu', 'E-p1-39');
    h.take('/api/v1/meetings/join').reject(new HttpFailure(0, 'timeout', true, false, ''));
    await pAmb;
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev1], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await flushMicrotasks();
    const pDelib = bm.refresh(h.model);
    h.take('/api/v1/meetings/upcoming').resolve({ providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev1], until: p1Until });
    await flushMicrotasks();
    h.take('/api/v1/meetings/bookings').reject(new HttpFailure(503, 'unavailable', false, false, 'down'));
    await pDelib;
    assert.equal(bm.canReleaseUnavailableJoinReconcile(), true);
    bm.acknowledgeUnavailableJoinReconcile();
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-p1-39'), false, 'E-p1-39 protected after acknowledge');

    // Simulate page-1 snapshot remaining eligible for pagination so loadMoreUpcoming runs directly on stale page-1 rows.
    bm.upcomingSnapshotCurrent = true;
    // loadMoreUpcoming returns page 2 WITHOUT E-p1-39 -> stale page-1 E-p1-39 row must NOT erase protection
    const pMore = bm.loadMoreUpcoming(h.model, 14);
    h.take('/api/v1/meetings/upcoming?days=14&from=' + encodeURIComponent(p1Until)).resolve({
      providers: [{ provider: 'feishu', calendar: 'ready' }], events: [ev2], until: futureIso(28)
    });
    await pMore;
    assert.equal(bm.canStartOccurrenceJoin('feishu', 'E-p1-39'), false, 'page-2 load must preserve earlier-page protection');
  });

  await t.test('Opus P2-3: Swarm overlap page -> final page -> next incremental refresh uses plain since_seq=deliveredSeq', async () => {
    const target = { assistant: false, mid: 'm39', sid: 's39' };
    const h = createMeetingsHarness();
    const sm = new SwarmBoardModel();
    const pInit = sm.refreshBoard(h.model, target, false, 200);
    h.take('/api/v1/sessions/m39/s39/swarm?limit=200').resolve({
      present: true, active: true, machine_id: 'm39', session_id: 's39', latest_seq: 10, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-39', title: 'R39' },
      messages: [{ seq: 10, agent: 'a', text: 'ten', time: '2026-12-19T00:00:00Z' }]
    });
    await pInit;
    const pInc = sm.refreshBoard(h.model, target, true, 2);
    // Page 1 returns [11, 12] with has_more=true, latest_seq=13 -> overlap replay from since_seq=11
    h.take('/api/v1/sessions/m39/s39/swarm?since_seq=10&limit=2').resolve({
      present: true, active: true, machine_id: 'm39', session_id: 's39', latest_seq: 13, has_more: true, truncated: false,
      members: [], swarm: { swarm_id: 'sw-39', title: 'R39' },
      messages: [{ seq: 11, agent: 'a', text: 'm11', time: '2026-12-19T00:00:01Z' }, { seq: 12, agent: 'a', text: 'm12', time: '2026-12-19T00:00:02Z' }]
    });
    await flushMicrotasks();
    // Final overlap page returns [12, 13] with has_more=false -> clears pendingDuplicateBoundarySeq to 0
    h.take('/api/v1/sessions/m39/s39/swarm?since_seq=11&limit=2').resolve({
      present: true, active: true, machine_id: 'm39', session_id: 's39', latest_seq: 13, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-39', title: 'R39' },
      messages: [{ seq: 12, agent: 'a', text: 'm12', time: '2026-12-19T00:00:02Z' }, { seq: 13, agent: 'a', text: 'm13', time: '2026-12-19T00:00:03Z' }]
    });
    await pInc;
    // Next incremental refresh MUST send plain since_seq=13 (NOT since_seq=12!)
    const pNext = sm.refreshBoard(h.model, target, true, 2);
    h.take('/api/v1/sessions/m39/s39/swarm?since_seq=13&limit=2').resolve({
      present: true, active: true, machine_id: 'm39', session_id: 's39', latest_seq: 13, has_more: false, truncated: false,
      members: [], swarm: { swarm_id: 'sw-39', title: 'R39' },
      messages: []
    });
    await pNext;
    assert.deepEqual(sm.board?.messages.map((m) => m.seq), [10, 11, 12, 13]);
  });
});
