import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { registerHooks, stripTypeScriptTypes } from 'node:module';

const here = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(here, '../..');

function deferred() {
  let resolveFn, rejectFn;
  const promise = new Promise((res, rej) => {
    resolveFn = res;
    rejectFn = rej;
  });
  return { promise, resolve: resolveFn, reject: rejectFn };
}

async function waitUntil(pred, maxTicks = 64, label = 'condition') {
  for (let i = 0; i < maxTicks; i++) {
    if (pred()) return;
    await Promise.resolve();
  }
  assert.ok(pred(), `Bounded wait exceeded ${maxTicks} ticks waiting for: ${label}`);
}

registerHooks({
  resolve(spec, ctx, next) {
    if (spec === '@kit.ArkTS' || spec === '@kit.ArkUI' || spec.startsWith('@kit.')) {
      return { url: 'w63-kit-stub:' + spec, shortCircuit: true };
    }
    if (ctx.parentURL && ctx.parentURL.includes('/harmony/entry/src/main/ets/')) {
      if (spec === '../platform/HubTransport') {
        return { url: 'w63-hub-transport-stub:', shortCircuit: true };
      }
      if (spec === './Wire') {
        return { url: new URL('./Wire.ets', ctx.parentURL).href, shortCircuit: true };
      }
      const target = new URL(spec, ctx.parentURL);
      if (!/\.[a-z]+$/i.test(target.pathname)) {
        if (target.pathname.endsWith('/InboxAutomationModel') || target.pathname.endsWith('/Wire')) {
          target.pathname += '.ets';
        } else {
          target.pathname += '.ts';
        }
        return { url: target.href, shortCircuit: true };
      }
    }
    return next(spec, ctx);
  },
  load(url, ctx, next) {
    if (url === 'w63-hub-transport-stub:') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `export class HttpFailure extends Error {
          constructor(status, code = '', message = '') {
            super(message || code || 'http_error');
            this.status = status;
            this.code = code;
          }
        }`
      };
    }
    if (url.startsWith('w63-kit-stub:')) {
      return {
        format: 'module',
        shortCircuit: true,
        source: 'export const util = { generateRandomUUID() { return "uuid"; } }; export const buffer = {}; export default {};'
      };
    }
    if (url.endsWith('.ets') || url.endsWith('.ts')) {
      if (url.includes('/harmony/entry/src/main/ets/')) {
        const raw = readFileSync(new URL(url), 'utf8')
          .replace(/@ObservedV2\s*/g, '')
          .replace(/@Trace\s+/g, '');
        return { format: 'module', source: stripTypeScriptTypes(raw), shortCircuit: true };
      }
    }
    return next(url, ctx);
  }
});

const unreadMod = await import('../entry/src/main/ets/core/UnreadQuietRules.ts');
const botmuxMod = await import('../entry/src/main/ets/core/BotmuxSettings.ts');
const idleMod = await import('../entry/src/main/ets/core/IdleCloseSettings.ts');
const extMod = await import('../entry/src/main/ets/core/ExtensionSchedulesClients.ts');
const inboxMod = await import('../entry/src/main/ets/core/InboxAutomation.ts');
const settingsRegMod = await import('../entry/src/main/ets/core/SettingsV2Registry.ts');
const { InboxAutomationModel } = await import('../entry/src/main/ets/models/InboxAutomationModel.ets');
const { HttpFailure } = await import('w63-hub-transport-stub:');

function makeOwner({ id = 'hub-a', manager = 'mgr-a', gen = 1, connected = true, demo = false, call }) {
  const scope = id + ':' + manager;
  return {
    connected,
    demo,
    profile: { id, manager },
    connectionGeneration: () => gen,
    scope: () => scope,
    owns: (g, s) => g === gen && s === scope,
    repo: () => ({ call })
  };
}

function validConfig(overrides = {}) {
  return {
    enabled: true,
    sources: [{
      id: 'src-mail',
      name: 'Mail',
      enabled: true,
      command: '/usr/local/bin/mail-feed',
      args: [],
      interval_seconds: 300,
      timeout_seconds: 30,
      format: 'jsonl',
      tier: 'fyi',
      tags: []
    }],
    scripts: [{
      id: 'script-triage',
      name: 'Triage',
      enabled: true,
      path: '/usr/local/bin/triage.sh',
      args: ['--fast'],
      timeout_seconds: 30
    }],
    rules: [{
      id: 'rule-repo',
      name: 'Repo',
      source: 'command',
      tag: 'repo',
      value: 'persona',
      script_id: 'script-triage'
    }],
    ...overrides
  };
}

test('Pillar A: explicit isQuietUnreadRow, settle-hours support, prefix validation order, promote/unpromote & encoding', () => {
  // Explicit anyQuietActive/broadHideActive flags prevent misclassifying rows when all quiet rules are off.
  assert.equal(unreadMod.isQuietUnreadRow({ agent_introduced: true }, false, false), false);
  assert.equal(unreadMod.isQuietUnreadRow({ agent_introduced: true, background_unread: true }, false, false), false);
  assert.equal(unreadMod.isQuietUnreadRow({ agent_introduced: true }, true, true), true);
  assert.equal(unreadMod.isQuietUnreadRow({ agent_introduced: true }, true, false), false);
  assert.equal(unreadMod.isQuietUnreadRow({ agent_introduced: true, background_unread: false }, true, true), false);
  assert.equal(unreadMod.isQuietUnreadRow({ background_unread: true }, true, false), true);

  // Projected value keeps canonical provenance when all quiet rules are off for the discovery hint banner.
  assert.equal(unreadMod.isProjectedAgentIntroducedRow({ agent_introduced: true }, false, false), true);
  assert.equal(unreadMod.isProjectedAgentIntroducedRow({ agent_introduced: true }, true, false), false);

  // Unrecognized/out-of-range numeric settle hours stays supported=true (clamped) rather than silently hiding active rule.
  const outOfRange = unreadMod.parseUnreadQuietDisplayState({ unread_settle_hours: 1000 });
  assert.equal(outOfRange.unreadSettleHoursSupported, true);
  assert.equal(outOfRange.unreadSettleHours, unreadMod.MAX_UNREAD_SETTLE_HOURS);
  const fractional = unreadMod.parseUnreadQuietDisplayState({ unread_settle_hours: 36.4 });
  assert.equal(fractional.unreadSettleHoursSupported, true);
  assert.equal(fractional.unreadSettleHours, 36);

  // Control/bidi/zero-width chars rejected.
  assert.equal(unreadMod.validateUnreadQuietPrefix('bad\u202Eprefix', []).error, 'control_char');
  assert.equal(unreadMod.validateUnreadQuietPrefix('bad\u200Bprefix', []).error, 'control_char');
  assert.equal(unreadMod.validateUnreadQuietPrefix('bad\u2028prefix', []).error, 'control_char');

  // Duplicate checked before limit_reached.
  const full = Array.from({ length: unreadMod.MAX_UNREAD_QUIET_PREFIXES }, (_, i) => `p${i}`);
  assert.equal(unreadMod.validateUnreadQuietPrefix('p0', full).error, 'duplicate');
  assert.equal(unreadMod.validateUnreadQuietPrefix('new-one', full).error, 'limit_reached');

  // Promote & Unpromote helpers (5-arg canUnpromoteUnreadRow distinguishes selective-only vs broad-hide).
  assert.equal(unreadMod.canPromoteUnreadRow('unread', false, { background_unread: true }, true, false), true);
  assert.equal(unreadMod.canPromoteUnreadRow('unread', false, { background_unread: true, unread_promoted: true }, true, false), false);
  assert.equal(unreadMod.canUnpromoteUnreadRow('unread', false, { unread_promoted: true }, true, false), true);
  assert.equal(unreadMod.canUnpromoteUnreadRow('unread', false, { unread_promoted: true }, true, true), true);
  assert.equal(unreadMod.canUnpromoteUnreadRow('unread', false, { agent_introduced: true, background_unread: false, unread_promoted: false }, true, false), false);
  assert.equal(unreadMod.canUnpromoteUnreadRow('unread', false, { agent_introduced: true, background_unread: false, unread_promoted: false }, true, true), false);
  assert.equal(unreadMod.canUnpromoteUnreadRow('unread', false, { agent_introduced: true, background_unread: false }, true, false), false);
  assert.equal(unreadMod.canUnpromoteUnreadRow('unread', false, { agent_introduced: true, background_unread: false }, true, true), true);
  assert.equal(unreadMod.canUnpromoteUnreadRow('unread', true, { unread_promoted: true }, true, true), false);

  // Percent-encoding, empty ID guard & invalid observed_at omission.
  assert.equal(
    unreadMod.buildUnreadPromotePath('m/1', 'a/b?c'),
    '/api/v1/sessions/m%2F1/a%2Fb%3Fc/unread-promote'
  );
  assert.equal(unreadMod.buildUnreadPromotePath('', 's1'), '');
  assert.equal(unreadMod.buildUnreadPromotePath('m1', '   '), '');
  assert.deepEqual(unreadMod.buildHttpSeenBody('', false), {});
  assert.deepEqual(unreadMod.buildHttpSeenBody('not-a-date', true), { manual: true });
  assert.deepEqual(unreadMod.buildHttpSeenBody('', true), { manual: true });
  assert.deepEqual(
    unreadMod.buildHttpSeenBody('2026-12-19T06:00:00Z', true),
    { manual: true, observed_at: '2026-12-19T06:00:00Z' }
  );
  assert.deepEqual(
    unreadMod.buildSeenReceiptPayload('m1', 's1', 'invalid-date'),
    { type: 'seen', machine_id: 'm1', session_id: 's1' }
  );
  assert.deepEqual(
    unreadMod.buildSeenReceiptPayload('m1', 's1', ''),
    { type: 'seen', machine_id: 'm1', session_id: 's1' }
  );

  // canonical unreadQuietOrigins order, hasAckForQuietField, doesAckMatchQuietField & BotmuxSettings merge.
  const ordered = unreadMod.parseUnreadQuietDisplayState({
    unread_quiet_origins: ['channel', 'lark_agent', 'extension', 'lark_agent']
  });
  assert.deepEqual(ordered.unreadQuietOrigins, [...unreadMod.UNREAD_QUIET_ORIGINS]);
  const ack = unreadMod.parseUnreadQuietDisplayState({
    hide_background_unread: true,
    unread_quiet_prefixes: []
  });
  assert.equal(unreadMod.hasAckForQuietField(ack, 'hide_background_unread'), true);
  assert.equal(unreadMod.hasAckForQuietField(ack, 'hide_routine_task_unread'), false);
  assert.equal(unreadMod.doesAckMatchQuietField(ack, 'hide_background_unread', true), true);
  assert.equal(unreadMod.doesAckMatchQuietField(ack, 'hide_background_unread', false), false);
  assert.equal(unreadMod.doesAckMatchQuietField(ack, 'unread_quiet_prefixes', ['Build:']), false);
  // doesRawAckMatchQuietField rejects lossy normalized values before display parsing.
  assert.equal(unreadMod.doesRawAckMatchQuietField({ unread_settle_hours: 24.4 }, 'unread_settle_hours', 24), false);
  assert.equal(unreadMod.doesRawAckMatchQuietField({ unread_settle_hours: -1 }, 'unread_settle_hours', 0), false);
  assert.equal(unreadMod.doesRawAckMatchQuietField({ unread_quiet_prefixes: ['Build:', 123] }, 'unread_quiet_prefixes', ['Build:']), false);
  assert.equal(unreadMod.doesRawAckMatchQuietField({ unread_quiet_origins: ['unknown_origin'] }, 'unread_quiet_origins', []), false);
  assert.equal(unreadMod.doesRawAckMatchQuietField({ unread_settle_hours: 24 }, 'unread_settle_hours', 24), true);
  assert.equal(unreadMod.doesRawAckMatchQuietField({ unread_quiet_origins: ['channel', 'lark_agent'] }, 'unread_quiet_origins', ['lark_agent', 'channel']), true);
  const combined = botmuxMod.parseAgentsDisplaySettings({
    show_botmux: true,
    hide_routine_task_unread: true,
    unread_settle_hours: 24
  });
  assert.equal(combined.hideRoutineTaskUnread, true);
  assert.equal(combined.unreadSettleHours, 24);
});

test('Pillar B & C: IdleClose validation, Extension unsupported client, and SettingsV2 real search', () => {
  assert.equal(idleMod.validateDoneCloseMinutesInput('').ok, false);
  assert.equal(idleMod.validateDoneCloseMinutesInput('   ').ok, false);
  assert.equal(idleMod.validateDoneCloseMinutesInput('1e2').ok, false);
  assert.equal(idleMod.validateDoneCloseMinutesInput('-1').ok, false);
  assert.equal(idleMod.validateDoneCloseMinutesInput('525601').ok, false);
  assert.deepEqual(idleMod.validateDoneCloseMinutesInput('0'), { ok: true, value: 0, errorKey: '' });
  assert.deepEqual(idleMod.validateDoneCloseMinutesInput('525600'), { ok: true, value: 525600, errorKey: '' });
  assert.equal(idleMod.validateIdleCloseHoursInput('').ok, false);
  assert.equal(idleMod.validateIdleCloseHoursInput('8761').ok, false);
  assert.deepEqual(idleMod.validateIdleCloseHoursInput('24'), { ok: true, value: 24, errorKey: '' });

  assert.equal(extMod.isUnsupportedExtensionClientError(404, 'unsupported_client'), true);
  assert.equal(extMod.isUnsupportedExtensionClientError(404, 'Error: unsupported client platform'), true);
  assert.equal(extMod.isUnsupportedExtensionClientError(404, 'unsupported_client_version'), false);
  assert.equal(extMod.isUnsupportedExtensionClientError(500, 'unsupported_client'), false);
  assert.equal(extMod.isUnsupportedExtensionClientError(404, 'not_found'), false);

  const visCtx = { pairedHub: true, features: [], hasScreenSharing: false, hasAlarms: false };
  const searchRes = settingsRegMod.searchSettingsV2('done close', visCtx, (k) => k);
  assert.ok(searchRes.entries.some((m) => m.entry.id === 'phone_agent_followup'));
  const inboxSearch = settingsRegMod.searchSettingsV2('inbox automation', visCtx, (k) => k);
  assert.ok(inboxSearch.entries.some((m) => m.entry.id === 'phone_agent_followup'));
  const quietSearch = settingsRegMod.searchSettingsV2('unread quiet', visCtx, (k) => k);
  assert.ok(quietSearch.entries.some((m) => m.entry.id === 'phone_agent_followup'));
});

test('Pillar D core: strict config parsing, canonical path/ID checks, duplicate rule IDs, reorder diff & unique slugs', () => {
  assert.equal(inboxMod.parseInboxAutomationConfigStrict(undefined).ok, false);
  assert.equal(inboxMod.parseInboxAutomationConfigStrict('{bad').ok, false);
  assert.equal(inboxMod.parseInboxAutomationConfigStrict({ sources: [] }).ok, false);
  assert.equal(inboxMod.parseInboxAutomationConfigStrict({ enabled: 'true', sources: [] }).ok, false);
  assert.equal(inboxMod.parseInboxAutomationConfigStrict({ enabled: false, sources: 'bad' }).ok, false);
  assert.equal(inboxMod.parseInboxAutomationConfigStrict(validConfig()).ok, true);

  // Untrimmed paths, newlines, control chars, and .. segments rejected before trimming.
  assert.equal(inboxMod.validateAbsPath('/usr/bin/tool\n'), 'path_invalid_char');
  assert.equal(inboxMod.validateAbsPath(' /usr/bin/tool'), 'path_invalid_char');
  assert.equal(inboxMod.validateAbsPath('/usr/../bin/tool'), 'path_invalid_char');
  assert.equal(inboxMod.validateAbsPath('/usr/bin/tool\t'), 'path_invalid_char');
  assert.equal(inboxMod.validateAbsPath('/usr/local/bin/tool'), '');
  assert.equal(inboxMod.validateId(' my-id'), 'id_pattern');

  // Duplicate rule IDs rejected; Hub-valid non-empty rule sources preserved during unrelated edits.
  const cfgDup = validConfig({
    rules: [
      { id: 'r1', name: 'A', source: 'command', tag: 'repo', value: 'x', script_id: 'script-triage' },
      { id: 'r1', name: 'B', source: 'webhook-custom', tag: 'repo', value: 'y', script_id: 'script-triage' }
    ]
  });
  const detailed = inboxMod.validateInboxAutomationConfigDetailed(cfgDup);
  assert.ok(detailed.some((p) => p.entity === 'rule' && p.id === 'r1' && p.key === 'duplicate_id'));
  const cfgCustomSource = validConfig({
    rules: [{ id: 'r2', name: 'B', source: 'webhook-custom', tag: 'repo', value: 'y', script_id: 'script-triage' }]
  });
  assert.deepEqual(inboxMod.validateInboxAutomationConfigDetailed(cfgCustomSource), []);
  assert.equal(
    inboxMod.validateAutomationRule(cfgCustomSource.rules[0], new Set(['script-triage']), new Set(), true),
    'source_invalid'
  );

  // Reordering rules produces a diff; undefined optional fields do not produce spurious diffs.
  const a = validConfig({
    rules: [
      { id: 'r1', name: 'A', source: 'command', tag: 'repo', value: 'x', script_id: 'script-triage' },
      { id: 'r2', name: 'B', source: 'command', tag: 'repo', value: 'y', script_id: 'script-triage' }
    ]
  });
  const b = validConfig({
    rules: [
      { id: 'r2', name: 'B', source: 'command', tag: 'repo', value: 'y', script_id: 'script-triage' },
      { id: 'r1', name: 'A', source: 'command', tag: 'repo', value: 'x', script_id: 'script-triage' }
    ]
  });
  assert.equal(inboxMod.hasInboxAutomationChanges(a, b), true);
  assert.ok(inboxMod.computeInboxAutomationDiffs(a, b).some((d) => d.id === '__order__' && d.entity === 'rule'));

  const s1 = validConfig({ sources: [{ ...validConfig().sources[0], tags: [{ key: 'repo', value: 'p' }] }] });
  const s2 = validConfig({ sources: [{ ...validConfig().sources[0], tags: [{ key: 'repo', value: 'p', name: undefined }] }] });
  assert.equal(inboxMod.hasInboxAutomationChanges(s1, s2), false);

  // Strict nested validation rejects malformed items, non-string args, invalid tags & dangling refs.
  assert.equal(inboxMod.parseInboxAutomationConfigStrict({ enabled: true, sources: [{}] }).ok, false);
  assert.equal(inboxMod.parseInboxAutomationConfigStrict({
    enabled: true,
    scripts: [{ id: 's1', path: '/bin/x', args: ['--mode', 123] }]
  }).ok, false);
  assert.equal(inboxMod.parseInboxAutomationConfigStrict({
    enabled: true,
    sources: [{ ...validConfig().sources[0], tags: [{ key: 'bad', value: 'x' }] }]
  }).ok, false);
  assert.equal(inboxMod.parseInboxAutomationConfigStrict({
    ...validConfig(),
    rules: [{ id: 'r-dangling', name: 'Dangling', source: 'command', tag: 'repo', value: 'x', script_id: 'missing' }]
  }).ok, false);

  // Reserved source ID colliding with INBOX_AUTOMATION_RULE_SOURCES is rejected.
  const reservedSourceCfg = validConfig({
    sources: [{ ...validConfig().sources[0], id: 'command' }]
  });
  assert.ok(inboxMod.validateInboxAutomationConfigDetailed(reservedSourceCfg).some((p) => p.entity === 'source' && p.key === 'id_reserved'));

  // Reordering rules produces a diff even when another rule is simultaneously added or removed.
  const reorderA = validConfig({
    rules: [
      { id: 'r1', name: 'A', source: 'command', tag: 'repo', value: 'x', script_id: 'script-triage' },
      { id: 'r2', name: 'B', source: 'command', tag: 'repo', value: 'y', script_id: 'script-triage' },
      { id: 'r-old', name: 'Old', source: 'command', tag: 'repo', value: 'o', script_id: 'script-triage' }
    ]
  });
  const reorderB = validConfig({
    rules: [
      { id: 'r2', name: 'B', source: 'command', tag: 'repo', value: 'y', script_id: 'script-triage' },
      { id: 'r1', name: 'A', source: 'command', tag: 'repo', value: 'x', script_id: 'script-triage' },
      { id: 'r-new', name: 'New', source: 'command', tag: 'repo', value: 'n', script_id: 'script-triage' }
    ]
  });
  assert.ok(inboxMod.computeInboxAutomationDiffs(reorderA, reorderB).some((d) => d.id === '__order__' && d.entity === 'rule'));

  // Unambiguous audit fallback IDs & collision-proof dedupe (['a', 'a:2', 'a']).
  const audit = inboxMod.parseInboxAutomationAudit([
    { id: 'a', ok: true },
    { id: 'a:2', ok: false },
    { id: 'a', ok: true }
  ]);
  assert.equal(new Set(audit.map((x) => x.id)).size, 3);

  // Prefix sanitization and unique slug generation.
  const sanitizedSlug = inboxMod.slugifyAutomationId('Demo', 'bad/prefix!');
  assert.ok(sanitizedSlug.startsWith('badprefix-'));

  // Unique slug generation avoids trailing dashes and collisions.
  const existing = new Set(['script-my-tool']);
  const firstSlug = inboxMod.slugifyAutomationId('My Tool!', 'script', existing);
  assert.notEqual(firstSlug, 'script-my-tool');
  assert.equal(firstSlug, 'script-my-tool-2');
  const longSlug = inboxMod.slugifyAutomationId('a'.repeat(47) + '-b', 'script');
  assert.ok(!longSlug.endsWith('-'));
});

test('Pillar D model (Astra P1-01): owner switch with failed B GET clears A config and blocks B submit', async () => {
  const m = new InboxAutomationModel();
  const ownerA = makeOwner({
    id: 'hub-a',
    manager: 'mgr-a',
    gen: 1,
    call: async () => ({ config: validConfig(), audit: [{ id: 'a1', ok: true }] })
  });
  assert.equal(await m.load(ownerA), true);
  assert.equal(m.available, true);
  assert.equal(m.draft.sources.length, 1);

  const ownerB = makeOwner({
    id: 'hub-b',
    manager: 'mgr-b',
    gen: 2,
    call: async () => { throw new Error('network_down'); }
  });
  assert.equal(await m.load(ownerB), false);
  assert.equal(m.available, false);
  assert.equal(m.draft.sources.length, 0);
  assert.equal(m.audit.length, 0);
  assert.equal(m.error, 'inbox_automation_load_failed');
  assert.equal(await m.submit(ownerB), '');
});

test('Pillar D model (Astra P1-02 & P1-03 & P1-06): reload keeps pending poll, rejects bad receipts, freezes draft', async () => {
  let postBody = null;
  let postResp = { status: 'failed' };
  let pollResp = { status: 'pending' };
  let getCount = 0;
  let pollCount = 0;
  const origSetTimeout = globalThis.setTimeout;
  const origClearTimeout = globalThis.clearTimeout;
  const timers = [];
  globalThis.setTimeout = (fn, ms) => {
    const entry = { fn, ms, cleared: false };
    timers.push(entry);
    return timers.length;
  };
  globalThis.clearTimeout = (id) => {
    if (timers[id - 1]) timers[id - 1].cleared = true;
  };

  try {
    const owner = makeOwner({
      call: async (path, method, body) => {
        if (method === 'POST') {
          postBody = body;
          return postResp;
        }
        if (path.includes('approval=')) {
          pollCount++;
          return pollResp;
        }
        getCount++;
        return { config: validConfig(), audit: [] };
      }
    });
    const m = new InboxAutomationModel();
    assert.equal(await m.load(owner), true);

    // Malformed / failed / declined POST without approval_id MUST NOT mark committed.
    assert.equal(m.setEnabled(false), true);
    postResp = { status: 'failed' };
    assert.equal(await m.submit(owner), 'failed');
    assert.equal(m.committed.enabled, true);
    assert.equal(m.draft.enabled, false);

    postResp = { status: 'declined' };
    assert.equal(await m.submit(owner), 'declined');
    assert.equal(m.committed.enabled, true);
    assert.equal(m.draft.enabled, false);

    postResp = { status: 'pending' }; // missing approval_id
    assert.equal(await m.submit(owner), 'failed');
    assert.equal(m.committed.enabled, true);

    postResp = {}; // empty status-less response
    assert.equal(await m.submit(owner), 'failed');
    assert.equal(m.committed.enabled, true);

    // Endpoint-specific POST receipt validation: 'applied' & 'approved' rejected; 'unchanged' succeeds.
    postResp = { status: 'applied' };
    assert.equal(await m.submit(owner), 'failed');
    assert.equal(m.committed.enabled, true);

    postResp = { status: 'approved' };
    assert.equal(await m.submit(owner), 'failed');
    assert.equal(m.committed.enabled, true);

    // Pending approval: mutators frozen, same-owner load() preserves poll, transient 503 recovers, 'approved' succeeds.
    let failTransientPoll = true;
    postResp = { status: 'pending', approval_id: 'ix_inbox_automation_1' };
    assert.equal(await m.submit(owner), 'pending');
    assert.equal(m.submitting, true);
    assert.equal(m.setEnabled(true), false, 'draft must be frozen while submitting');
    assert.equal(postBody.config.enabled, false);

    // Same-owner refresh during pending approval must NOT cancel polling or wedge submitting.
    assert.equal(await m.load(owner), true);
    assert.equal(m.submitting, true);
    assert.equal(timers.filter((t) => !t.cleared).length, 1);

    // Poll returns transient 503 first -> stays pending and schedules a distinct live retry timer.
    const prevCall = owner.repo;
    let pollErrOnce = true;
    const timersBefore503 = timers.length;
    owner.repo = () => ({
      call: async (path, method, body) => {
        if (method === 'POST') { postBody = body; return postResp; }
        if (path.includes('approval=')) {
          pollCount++;
          if (pollErrOnce && failTransientPoll) {
            pollErrOnce = false;
            throw new HttpFailure(503, 'unavailable', 'retry');
          }
          return pollResp;
        }
        getCount++;
        return { config: validConfig(), audit: [] };
      }
    });
    timers[timers.length - 1].fn();
    await waitUntil(() => timers.length > timersBefore503 && !timers[timers.length - 1].cleared, 64, '503 retry timer');
    assert.equal(pollCount, 1);
    assert.equal(m.submitting, true);
    assert.equal(m.approvalStatus, 'pending');

    // Poll returns documented 'approved' -> reconciles authoritative config.
    const beforeGets = getCount;
    pollResp = { status: 'approved' };
    timers[timers.length - 1].fn();
    await waitUntil(() => !m.submitting && !m.reconciling, 64, 'approved reconciliation');
    assert.equal(pollCount, 2);
    assert.equal(m.submitting, false);
    assert.equal(m.approvalStatus, 'approved');
    assert.ok(getCount > beforeGets, 'must refresh authoritative config after approved');
    owner.repo = prevCall;

    // Duplicate ID rejected by addSource, addScript, and addRule without overwriting originals.
    const origSource = { ...m.draft.sources[0] };
    assert.equal(m.addSource({ ...origSource, command: '/usr/bin/other' }), false);
    assert.equal(m.validationProblem?.key, 'duplicate_id');
    assert.equal(m.draft.sources[0].command, origSource.command);

    assert.equal(m.addScript({ ...validConfig().scripts[0], path: '/usr/bin/other' }), false);
    assert.equal(m.validationProblem?.key, 'duplicate_id');
    assert.equal(m.draft.scripts[0].path, validConfig().scripts[0].path);

    const origRule = { ...m.draft.rules[0] };
    assert.equal(m.addRule({ ...origRule, value: 'other-val' }), false);
    assert.equal(m.validationProblem?.key, 'duplicate_id');
    assert.equal(m.draft.rules[0].value, origRule.value);

    // Poll rejects endpoint-inappropriate 'unchanged' / 'applied' statuses without committing.
    assert.equal(inboxMod.parseInboxAutomationReceipt({ status: 'unchanged' }, 'poll').kind, 'invalid');
    assert.equal(inboxMod.parseInboxAutomationReceipt({ status: 'applied' }, 'poll').kind, 'invalid');
    assert.equal(inboxMod.parseInboxAutomationReceipt({ status: 'approved' }, 'post').kind, 'invalid');
    assert.equal(inboxMod.parseInboxAutomationReceipt({ status: 'applied' }, 'post').kind, 'invalid');
  } finally {
    globalThis.setTimeout = origSetTimeout;
    globalThis.clearTimeout = origClearTimeout;
  }
});
test('Pillar D model: malformed GET refuses editable baseline; 404 poll fails; timeout fails', async () => {
  const origSetTimeout = globalThis.setTimeout;
  const origClearTimeout = globalThis.clearTimeout;
  const timers = [];
  globalThis.setTimeout = (fn) => { timers.push({ fn, cleared: false }); return timers.length; };
  globalThis.clearTimeout = (id) => { if (timers[id - 1]) timers[id - 1].cleared = true; };
  try {
    const badOwner = makeOwner({ call: async () => ({ config: { sources: [] } }) });
    const mBad = new InboxAutomationModel();
    assert.equal(await mBad.load(badOwner), false);
    assert.equal(mBad.available, false);

    const d = deferred();
    const owner = makeOwner({
      call: async (path, method) => {
        if (method === 'POST') return { status: 'pending', approval_id: 'ix_inbox_automation_404' };
        if (path.includes('approval=')) throw new HttpFailure(404, 'not_found', 'gone');
        return d.promise;
      }
    });
    const m = new InboxAutomationModel();
    const loadP = m.load(owner);
    d.resolve({ config: validConfig(), audit: [] });
    assert.equal(await loadP, true);
    m.setEnabled(false);
    assert.equal(await m.submit(owner), 'pending');
    timers[timers.length - 1].fn();
    await waitUntil(() => !m.submitting, 64, '404 poll failure');
    assert.equal(m.submitting, false);
    assert.equal(m.approvalStatus, 'failed');

    // Poll deadline expiry reports explicit timeout error and releases submitting.
    const origNow = Date.now;
    let fakeNow = 1_700_000_000_000;
    Date.now = () => fakeNow;
    try {
      const mTimeout = new InboxAutomationModel();
      const timeoutOwner = makeOwner({
        call: async (path, method) => {
          if (method === 'POST') return { status: 'pending', approval_id: 'ix_inbox_automation_to' };
          if (path.includes('approval=')) return { status: 'pending' };
          return { config: validConfig(), audit: [] };
        }
      });
      assert.equal(await mTimeout.load(timeoutOwner), true);
      mTimeout.setEnabled(false);
      assert.equal(await mTimeout.submit(timeoutOwner), 'pending');
      fakeNow += 16 * 60 * 1000;
      timers[timers.length - 1].fn();
      await waitUntil(() => !mTimeout.submitting, 64, 'poll deadline timeout');
      assert.equal(mTimeout.submitting, false);
      assert.equal(mTimeout.approvalStatus, 'failed');
      assert.equal(mTimeout.error, 'inbox_automation_approval_timeout');
    } finally {
      Date.now = origNow;
    }
  } finally {
    globalThis.setTimeout = origSetTimeout;
    globalThis.clearTimeout = origClearTimeout;
  }
});
test('Wave 63 i18n: exact sorted key-set parity across base, en_US, zh_CN, ja_JP', () => {
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const sets = locales.map((loc) => {
    const file = resolve(repoRoot, `harmony/entry/src/main/resources/${loc}/element/string.json`);
    const parsed = JSON.parse(readFileSync(file, 'utf8'));
    return parsed.string.map((e) => e.name).sort();
  });
  for (let i = 1; i < sets.length; i++) {
    assert.deepEqual(sets[i], sets[0], `Locale ${locales[i]} diverges from base`);
  }
  const keySet = new Set(sets[0]);
  for (const required of [
    'unread_promote_action',
    'unread_unpromote_action',
    'unread_promote_show_all',
    'done_close_save_failed',
    'inbox_automation_load_failed',
    'inbox_automation_retry',
    'inbox_automation_approval_timeout',
    'inbox_automation_status_unknown',
    'inbox_automation_err_duplicate_id',
    'inbox_automation_err_id_reserved',
    'inbox_automation_err_script_unknown',
    'inbox_automation_err_source_invalid',
    'inbox_automation_remote_conflict',
    'inbox_automation_reset',
    'extension_ui_unsupported_client'
  ]) {
    assert.ok(keySet.has(required), `Missing required key: ${required}`);
  }
});

test('Wave 63 R3 (Astra R2-P1-01/02/03 & R2-P2-02/03/04): default-manager switch, reconciling freeze, arg vector preservation, raw validation, superseded reload & 404 pending', async () => {
  const origSetTimeout = globalThis.setTimeout;
  const origClearTimeout = globalThis.clearTimeout;
  const timers = [];
  globalThis.setTimeout = (fn) => { timers.push({ fn, cleared: false }); return timers.length; };
  globalThis.clearTimeout = (id) => { if (timers[id - 1]) timers[id - 1].cleared = true; };

  try {
    // R2-P1-01: Same model/gen/scope with empty profile.manager; switching rosterDefaultId A -> B clears A's draft & pending poll.
    const seenPaths = [];
    const owner = {
      connected: true,
      demo: false,
      profile: { id: 'hub-a', manager: '' },
      rosterDefaultId: 'mgr-a',
      connectionGeneration: () => 1,
      scope: () => 'hub-a:',
      owns: (g, s) => g === 1 && s === 'hub-a:',
      repo: () => ({
        call: async (path, method) => {
          seenPaths.push({ method: method || 'GET', path });
          if (method === 'POST') return { status: 'pending', approval_id: 'ix_mgr_a' };
          if (path.includes('manager=mgr-b')) throw new Error('b_load_failed');
          return { config: validConfig(), audit: [] };
        }
      })
    };
    const mOwner = new InboxAutomationModel();
    assert.equal(await mOwner.load(owner), true);
    assert.ok(seenPaths[0].path.includes('manager=mgr-a'));
    mOwner.setEnabled(false);
    assert.equal(await mOwner.submit(owner), 'pending');
    const aTimerCount = timers.length;
    owner.rosterDefaultId = 'mgr-b';
    assert.equal(await mOwner.load(owner), false);
    assert.equal(timers[aTimerCount - 1].cleared, true, 'A poll timer must be cancelled on rosterDefaultId change');
    assert.equal(mOwner.available, false);
    assert.equal(mOwner.draft.sources.length, 0);
    assert.equal(await mOwner.submit(owner), '');

    // Empty effective manager fails closed even when baseline IS available.
    const mEmptyMgr = new InboxAutomationModel();
    const emptyOwner = {
      connected: true,
      demo: false,
      profile: { id: 'hub-e', manager: '' },
      rosterDefaultId: 'mgr-e',
      connectionGeneration: () => 1,
      scope: () => 'hub-e:',
      owns: (g, s) => g === 1 && s === 'hub-e:',
      repo: () => ({ call: async () => ({ config: validConfig(), audit: [] }) })
    };
    assert.equal(await mEmptyMgr.load(emptyOwner), true);
    assert.equal(mEmptyMgr.available, true);
    mEmptyMgr.setEnabled(false);
    emptyOwner.rosterDefaultId = '';
    assert.equal(await mEmptyMgr.submit(emptyOwner), '');

    // R2-P1-03: Positional executable args preserved verbatim on normalize & submit when toggling only enabled.
    const argVec = ['--label', ' quarterly report ', '', '   ', '--mode', 'safe'];
    const cfgWithArgs = validConfig({
      sources: [{ ...validConfig().sources[0], args: argVec.slice() }],
      scripts: [{ ...validConfig().scripts[0], args: argVec.slice() }]
    });
    const normalized = inboxMod.normalizeInboxAutomationConfig(cfgWithArgs);
    assert.deepEqual(normalized.sources[0].args, argVec);
    assert.deepEqual(normalized.scripts[0].args, argVec);

    let lastSubmitted = null;
    let getDeferred = null;
    let getStarted = null;
    let postResp = { status: 'unchanged' };
    let pollResp = { status: 'pending' };
    const recOwner = makeOwner({
      call: async (path, method, body) => {
        if (method === 'POST') {
          lastSubmitted = body.config;
          return postResp;
        }
        if (path.includes('approval=')) return pollResp;
        if (getStarted) getStarted.resolve();
        if (getDeferred) return getDeferred.promise;
        return { config: cfgWithArgs, audit: [] };
      }
    });
    const mRec = new InboxAutomationModel();
    assert.equal(await mRec.load(recOwner), true);
    assert.equal(mRec.setEnabled(false), true);

    // R2-P1-02 (a) & R3-P2-04: Documented POST 'unchanged' followed by delayed GET freezes ALL mutators deterministically.
    getStarted = deferred();
    getDeferred = deferred();
    const immP = mRec.submit(recOwner);
    await getStarted.promise;
    assert.deepEqual(lastSubmitted.sources[0].args, argVec);
    assert.deepEqual(lastSubmitted.scripts[0].args, argVec);
    assert.equal(mRec.reconciling, true);
    assert.equal(mRec.canMutateDraft(), false);
    assert.equal(mRec.setEnabled(true), false);
    assert.equal(mRec.addSource({ ...validConfig().sources[0], id: 'new-src' }), false);
    assert.equal(mRec.removeSource('src-mail'), false);
    assert.equal(mRec.addScript({ ...validConfig().scripts[0], id: 'new-sc' }), false);
    assert.equal(mRec.removeScript('script-triage'), false);
    assert.equal(mRec.addRule({ ...validConfig().rules[0], id: 'new-r' }), false);
    assert.equal(mRec.removeRule('rule-repo'), false);
    assert.equal(mRec.resetDraft(), false);
    getDeferred.resolve({ config: { ...cfgWithArgs, enabled: false }, audit: [] });
    assert.equal(await immP, 'applied');
    assert.equal(mRec.reconciling, false);
    assert.equal(mRec.canMutateDraft(), true);

    // R2-P1-02 (b): Pending -> poll approved followed by delayed GET freezes ALL mutators deterministically.
    postResp = { status: 'pending', approval_id: 'ix_reconcile_2' };
    mRec.setEnabled(true);
    assert.equal(await mRec.submit(recOwner), 'pending');
    pollResp = { status: 'approved' };
    getStarted = deferred();
    getDeferred = deferred();
    timers[timers.length - 1].fn();
    await getStarted.promise;
    assert.equal(mRec.reconciling, true);
    assert.equal(mRec.canMutateDraft(), false);
    assert.equal(mRec.setEnabled(false), false);
    getDeferred.resolve({ config: { ...cfgWithArgs, enabled: true }, audit: [] });
    await waitUntil(() => !mRec.reconciling, 64, 'poll-approved reconciling clear');
    assert.equal(mRec.reconciling, false);
    assert.equal(mRec.canMutateDraft(), true);

    // R2-P2-02: Raw invalid paths/IDs rejected by addSource, addScript, and submit before normalization.
    assert.equal(mRec.addSource({ ...validConfig().sources[0], id: 'raw-bad', command: ' /usr/bin/x' }), false);
    assert.equal(mRec.addSource({ ...validConfig().sources[0], id: 'command', command: '/usr/bin/x' }), false);
    assert.equal(mRec.validationProblem?.key, 'id_reserved');
    assert.equal(mRec.addScript({ ...validConfig().scripts[0], id: 'raw-sc', path: '/usr/bin/x\n' }), false);
    assert.equal(mRec.addSource({ ...validConfig().sources[0], id: ' bad-id', command: '/usr/bin/x' }), false);
    mRec.draft.sources[0].command = ' /usr/local/bin/mail-feed';
    assert.equal(await mRec.submit(recOwner), '');
    assert.equal(mRec.validationProblem?.key, 'path_invalid_char');
    mRec.resetDraft();

    // R2-P2-03: Completion refresh L1 superseded by successful ordinary refresh L2 publishes NO stale error.
    let getIdx = 0;
    const dL1 = deferred();
    const dL1Started = deferred();
    const dL2 = deferred();
    const supOwner = makeOwner({
      call: async (path, method) => {
        if (method === 'POST') return { status: 'unchanged' };
        getIdx++;
        if (getIdx === 1) return { config: validConfig(), audit: [] };
        if (getIdx === 2) {
          dL1Started.resolve();
          return dL1.promise;
        }
        return dL2.promise;
      }
    });
    const mSup = new InboxAutomationModel();
    assert.equal(await mSup.load(supOwner), true);
    mSup.setEnabled(false);
    const subP = mSup.submit(supOwner);
    await dL1Started.promise;
    const l2Cfg = validConfig({ enabled: true, rules: [] });
    const l2P = mSup.load(supOwner);
    dL2.resolve({ config: l2Cfg, audit: [] });
    assert.equal(await l2P, true);
    dL1.reject(new Error('late_l1_failure'));
    assert.equal(await subP, 'applied');
    assert.equal(mSup.error, '');
    assert.equal(mSup.draft.enabled, true);
    assert.equal(mSup.draft.rules.length, 0);

    // R2-P2-04: Pending approval + same-owner 404 GET clears workflow, poll, draft, and baseline.
    let get404 = false;
    const uOwner = makeOwner({
      call: async (path, method) => {
        if (method === 'POST') return { status: 'pending', approval_id: 'ix_404_clear' };
        if (get404) throw new HttpFailure(404, 'not_found', 'gone');
        return { config: validConfig(), audit: [] };
      }
    });
    const mU = new InboxAutomationModel();
    assert.equal(await mU.load(uOwner), true);
    mU.setEnabled(false);
    assert.equal(await mU.submit(uOwner), 'pending');
    const pendingTimerIdx = timers.length - 1;
    get404 = true;
    assert.equal(await mU.load(uOwner), false);
    assert.equal(timers[pendingTimerIdx].cleared, true);
    assert.equal(mU.submitting, false);
    assert.equal(mU.reconciling, false);
    assert.equal(mU.approvalStatus, '');
    assert.equal(mU.available, false);
    assert.equal(mU.draft.sources.length, 0);
    assert.equal(mU.committed.sources.length, 0);
  } finally {
    globalThis.setTimeout = origSetTimeout;
    globalThis.clearTimeout = origClearTimeout;
  }
});

test('Wave 63 R4 (Astra R3-P1-01 & R3-P2-01/05/06): dirty reload conflict, custom Hub rule source, deadline enforcement & strict baseline bounds', async () => {
  const origSetTimeout = globalThis.setTimeout;
  const origClearTimeout = globalThis.clearTimeout;
  const origNow = Date.now;
  const timers = [];
  let fakeNow = 1_750_000_000_000;
  globalThis.setTimeout = (fn, ms) => { timers.push({ fn, ms, cleared: false }); return timers.length; };
  globalThis.clearTimeout = (id) => { if (timers[id - 1]) timers[id - 1].cleared = true; };
  Date.now = () => fakeNow;

  try {
    // R3-P1-01: load A -> edit enabled only -> reload B with extra script/rule -> conflict blocks silent deletion.
    const cfgA = validConfig();
    const cfgB = validConfig({
      scripts: [
        ...validConfig().scripts,
        { id: 'script-two', name: 'Two', enabled: true, path: '/usr/local/bin/two.sh', args: [], timeout_seconds: 30 }
      ],
      rules: [
        ...validConfig().rules,
        { id: 'rule-two', name: 'Two', source: 'webhook-custom', tag: 'repo', value: 'other', script_id: 'script-two' }
      ]
    });
    let serverCfg = cfgA;
    let postCalls = 0;
    let lastPosted = null;
    const conflictOwner = makeOwner({
      call: async (path, method, body) => {
        if (method === 'POST') {
          postCalls++;
          lastPosted = body.config;
          return { status: 'unchanged' };
        }
        return { config: serverCfg, audit: [] };
      }
    });
    const mC = new InboxAutomationModel();
    assert.equal(await mC.load(conflictOwner), true);
    assert.equal(mC.setEnabled(false), true);
    serverCfg = cfgB;
    assert.equal(await mC.load(conflictOwner), true);
    assert.equal(mC.remoteConflict, true);
    assert.equal(mC.error, 'inbox_automation_remote_conflict');
    assert.equal(await mC.submit(conflictOwner), '');
    assert.equal(postCalls, 0, 'must not submit stale draft over remote additions');

    // Resetting adopts B (including custom rule source 'webhook-custom'); toggling enabled preserves both!
    assert.equal(mC.resetDraft(), true);
    assert.equal(mC.remoteConflict, false);
    assert.equal(mC.draft.scripts.length, 2);
    // R3-P2-01: Newly authored unknown source rejected by addRule, while existing 'webhook-custom' survives submit.
    assert.equal(mC.addRule({ id: 'new-bad', name: 'Bad', source: 'bogus_source', tag: 'repo', value: 'x', script_id: 'script-two' }), false);
    assert.equal(mC.validationProblem?.key, 'source_invalid');
    assert.equal(mC.setEnabled(false), true);
    assert.equal(await mC.submit(conflictOwner), 'applied');
    assert.equal(postCalls, 1);
    assert.equal(lastPosted.scripts.length, 2);
    assert.equal(lastPosted.rules.find((r) => r.id === 'rule-two')?.source, 'webhook-custom');

    // R3-P2-05 (a): Late timer firing past deadline with 'approved' fails BEFORE dispatch.
    let pollCalls = 0;
    let pollDeferred = null;
    const dlOwner = makeOwner({
      call: async (path, method) => {
        if (method === 'POST') return { status: 'pending', approval_id: 'ix_dl_1' };
        if (path.includes('approval=')) {
          pollCalls++;
          if (pollDeferred) return pollDeferred.promise;
          return { status: 'approved' };
        }
        return { config: validConfig(), audit: [] };
      }
    });
    const mDl = new InboxAutomationModel();
    assert.equal(await mDl.load(dlOwner), true);
    mDl.setEnabled(false);
    assert.equal(await mDl.submit(dlOwner), 'pending');
    fakeNow += 16 * 60 * 1000;
    timers[timers.length - 1].fn();
    await Promise.resolve();
    assert.equal(pollCalls, 0, 'expired poll timer must fail before dispatching GET');
    assert.equal(mDl.error, 'inbox_automation_approval_timeout');
    assert.equal(mDl.submitting, false);

    // R3-P2-05 (b): In-flight poll resolving 'approved' AFTER deadline fails on timeout without committing.
    mDl.setEnabled(false);
    assert.equal(await mDl.submit(dlOwner), 'pending');
    pollDeferred = deferred();
    timers[timers.length - 1].fn();
    await Promise.resolve();
    assert.equal(pollCalls, 1);
    fakeNow += 16 * 60 * 1000;
    pollDeferred.resolve({ status: 'approved' });
    await waitUntil(() => !mDl.submitting, 64, 'in-flight expired poll timeout');
    assert.equal(mDl.error, 'inbox_automation_approval_timeout');
    assert.equal(mDl.committed.enabled, true);

    // R4-P2-01: Hub-valid noncanonical persisted rule source ('webhook-custom ') round-trips verbatim on unrelated edit.
    const nonCanonicalCfg = validConfig({
      rules: [{ ...validConfig().rules[0], source: 'webhook-custom ' }]
    });
    let postedNonCanonical = null;
    const ncOwner = makeOwner({
      call: async (path, method, body) => {
        if (method === 'POST') {
          postedNonCanonical = body.config;
          return { status: 'unchanged' };
        }
        return { config: nonCanonicalCfg, audit: [] };
      }
    });
    const mNc = new InboxAutomationModel();
    assert.equal(await mNc.load(ncOwner), true);
    assert.equal(mNc.available, true);
    assert.equal(mNc.setEnabled(false), true);
    assert.equal(await mNc.submit(ncOwner), 'applied');
    assert.equal(postedNonCanonical.rules[0].source, 'webhook-custom ');

    // Newly authored rule with trailing whitespace source is still rejected.
    assert.equal(mNc.addRule({ ...validConfig().rules[0], id: 'new-ws', source: 'command ' }), false);
    assert.equal(mNc.validationProblem?.key, 'source_invalid');

    // R3-P2-06 & R4-P2-04: Isolate malformed IDs/paths/bounds with NO dangling script_id confounders, plus exact-limit positives.
    const badConfigs = [
      validConfig({ rules: [], scripts: [{ ...validConfig().scripts[0], id: ' bad-id' }] }),
      validConfig({ scripts: [{ ...validConfig().scripts[0], path: 'bin/tool' }] }),
      validConfig({ sources: [{ ...validConfig().sources[0], command: '/usr/../bin/tool' }] }),
      validConfig({
        sources: Array.from({ length: 33 }, (_, i) => ({ ...validConfig().sources[0], id: `s${i}` }))
      }),
      validConfig({
        rules: [],
        scripts: Array.from({ length: 33 }, (_, i) => ({ ...validConfig().scripts[0], id: `sc${i}` }))
      }),
      validConfig({
        rules: Array.from({ length: 129 }, (_, i) => ({ ...validConfig().rules[0], id: `r${i}` }))
      })
    ];
    for (const bad of badConfigs) {
      assert.equal(inboxMod.parseInboxAutomationConfigStrict(bad).ok, false);
      const mBad = new InboxAutomationModel();
      const badO = makeOwner({ call: async () => ({ config: bad, audit: [] }) });
      assert.equal(await mBad.load(badO), false);
      assert.equal(mBad.available, false);
    }

    // Positive boundary controls: exact limits (32 sources, 32 scripts, 128 rules) MUST pass strict parser & load().
    const exactLimitCfg = {
      enabled: true,
      sources: Array.from({ length: 32 }, (_, i) => ({ ...validConfig().sources[0], id: `src-${i}` })),
      scripts: Array.from({ length: 32 }, (_, i) => ({ ...validConfig().scripts[0], id: `script-${i}` })),
      rules: Array.from({ length: 128 }, (_, i) => ({ ...validConfig().rules[0], id: `rule-${i}`, script_id: `script-${i % 32}` }))
    };
    assert.equal(inboxMod.parseInboxAutomationConfigStrict(exactLimitCfg).ok, true);
    const mExact = new InboxAutomationModel();
    const exactO = makeOwner({ call: async () => ({ config: exactLimitCfg, audit: [] }) });
    assert.equal(await mExact.load(exactO), true);
    assert.equal(mExact.available, true);

    // R6 (Astra R5-P2-01): rejected removeScript (in-use) & duplicate addSource do NOT block submitting a valid dirty draft.
    let submittedClean = false;
    const r6Owner = makeOwner({
      call: async (path, method) => {
        if (method === 'POST') {
          submittedClean = true;
          return { status: 'unchanged' };
        }
        return { config: validConfig(), audit: [] };
      }
    });
    const mR6 = new InboxAutomationModel();
    assert.equal(await mR6.load(r6Owner), true);
    assert.equal(mR6.setEnabled(false), true);
    assert.equal(mR6.canSubmitDraft(), true);
    assert.equal(mR6.removeScript('script-triage'), false);
    assert.equal(mR6.draft.scripts.length, 1);
    assert.equal(mR6.validationProblem, null);
    assert.equal(mR6.canSubmitDraft(), true);
    assert.equal(mR6.addSource({ ...validConfig().sources[0] }), false);
    assert.equal(mR6.canSubmitDraft(), true);
    assert.equal(await mR6.submit(r6Owner), 'applied');
    assert.equal(submittedClean, true);

    // R6 (Astra R5-P2-02): successful approval reconciliation clears obsolete remote-conflict error.
    let r6ServerCfg = validConfig();
    const mR6c = new InboxAutomationModel();
    const r6cOwner = makeOwner({
      call: async (path, method) => {
        if (method === 'POST') return { status: 'pending', approval_id: 'ix_r6_clear_err' };
        if (path.includes('approval=')) return { status: 'approved' };
        return { config: r6ServerCfg, audit: [] };
      }
    });
    assert.equal(await mR6c.load(r6cOwner), true);
    assert.equal(mR6c.setEnabled(false), true);
    assert.equal(await mR6c.submit(r6cOwner), 'pending');
    // Conflicting reload while approval is pending sets remoteConflict & error.
    r6ServerCfg = validConfig({ enabled: true, rules: [] });
    assert.equal(await mR6c.load(r6cOwner), true);
    assert.equal(mR6c.remoteConflict, true);
    assert.equal(mR6c.error, 'inbox_automation_remote_conflict');
    // Approval completes and authoritative GET succeeds -> clears obsolete conflict error.
    r6ServerCfg = validConfig({ enabled: false, rules: [] });
    timers[timers.length - 1].fn();
    await waitUntil(() => !mR6c.submitting && !mR6c.reconciling, 64, 'r6 conflict clear on approval');
    assert.equal(mR6c.approvalStatus, 'approved');
    assert.equal(mR6c.remoteConflict, false);
    assert.equal(mR6c.reconciling, false);
    assert.equal(mR6c.error, '');

    // R7 (Astra R6-P2-01): load A -> edit A' -> reload B (conflict) -> reload A (clears conflict, keeps A', submits).
    let r7ServerCfg = validConfig();
    let r7Posts = 0;
    const r7Owner = makeOwner({
      call: async (path, method) => {
        if (method === 'POST') {
          r7Posts++;
          return { status: 'unchanged' };
        }
        return { config: r7ServerCfg, audit: [] };
      }
    });
    const mR7 = new InboxAutomationModel();
    assert.equal(await mR7.load(r7Owner), true);
    assert.equal(mR7.setEnabled(false), true);
    r7ServerCfg = validConfig({
      scripts: [
        ...validConfig().scripts,
        { id: 'script-extra', name: 'Extra', enabled: true, path: '/usr/local/bin/extra.sh', args: [], timeout_seconds: 30 }
      ]
    });
    assert.equal(await mR7.load(r7Owner), true);
    assert.equal(mR7.remoteConflict, true);
    assert.equal(mR7.error, 'inbox_automation_remote_conflict');
    assert.equal(mR7.canSubmitDraft(), false);
    r7ServerCfg = validConfig();
    assert.equal(await mR7.load(r7Owner), true);
    assert.equal(mR7.draft.enabled, false);
    assert.equal(mR7.remoteConflict, false);
    assert.equal(mR7.error, '');
    assert.equal(mR7.canSubmitDraft(), true);
    assert.equal(await mR7.submit(r7Owner), 'applied');
    assert.equal(r7Posts, 1);

    // R7 (Astra R6-P2-02): exact-limit draft rejects +1 overflow with too_many_*, preserves dirty draft, allows replace after remove.
    const capCfg = {
      enabled: true,
      sources: Array.from({ length: 32 }, (_, i) => ({ ...validConfig().sources[0], id: `src-${i}` })),
      scripts: Array.from({ length: 32 }, (_, i) => ({ ...validConfig().scripts[0], id: `script-${i}` })),
      rules: Array.from({ length: 128 }, (_, i) => ({ ...validConfig().rules[0], id: `rule-${i}`, script_id: `script-${i % 31}` }))
    };
    const mCap = new InboxAutomationModel();
    const capOwner = makeOwner({ call: async () => ({ config: capCfg, audit: [] }) });
    assert.equal(await mCap.load(capOwner), true);
    assert.equal(mCap.setEnabled(false), true);
    assert.equal(mCap.canSubmitDraft(), true);

    assert.equal(mCap.addSource({ ...validConfig().sources[0], id: 'src-overflow' }), false);
    assert.equal(mCap.draft.sources.length, 32);
    assert.equal(mCap.validationProblem?.key, 'too_many_sources');
    assert.equal(mCap.canSubmitDraft(), true);

    assert.equal(mCap.addScript({ ...validConfig().scripts[0], id: 'script-overflow' }), false);
    assert.equal(mCap.draft.scripts.length, 32);
    assert.equal(mCap.validationProblem?.key, 'too_many_scripts');
    assert.equal(mCap.canSubmitDraft(), true);

    assert.equal(mCap.addRule({ ...validConfig().rules[0], id: 'rule-overflow', script_id: 'script-0' }), false);
    assert.equal(mCap.draft.rules.length, 128);
    assert.equal(mCap.validationProblem?.key, 'too_many_rules');
    assert.equal(mCap.canSubmitDraft(), true);

    assert.equal(mCap.removeSource('src-31'), true);
    assert.equal(mCap.addSource({ ...validConfig().sources[0], id: 'src-replacement' }), true);
    assert.equal(mCap.draft.sources.length, 32);

    assert.equal(mCap.removeScript('script-31'), true);
    assert.equal(mCap.addScript({ ...validConfig().scripts[0], id: 'script-replacement' }), true);
    assert.equal(mCap.draft.scripts.length, 32);

    assert.equal(mCap.removeRule('rule-127'), true);
    assert.equal(mCap.addRule({ ...validConfig().rules[0], id: 'rule-replacement', script_id: 'script-0' }), true);
    assert.equal(mCap.draft.rules.length, 128);
  } finally {
    globalThis.setTimeout = origSetTimeout;
    globalThis.clearTimeout = origClearTimeout;
    Date.now = origNow;
  }
});
