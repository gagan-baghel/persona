import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { resolve } from 'node:path';

registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.endsWith('.ets') && specifier === '../platform/HubTransport') {
      return { url: 'wave61:http-client', shortCircuit: true };
    }
    if (context.parentURL?.endsWith('.ets') && specifier === '@kit.ArkTS') {
      return { url: 'wave61:arkts', shortCircuit: true };
    }
    if (context.parentURL?.endsWith('.ets') && specifier === './HubRepository') {
      return { url: 'wave61:hub-repo', shortCircuit: true };
    }
    if (context.parentURL?.endsWith('.ets') && specifier === './ClientModel') {
      return { url: 'wave61:client-model', shortCircuit: true };
    }
    if ((context.parentURL?.endsWith('.ets') || context.parentURL?.endsWith('.ts')) && specifier.startsWith('.')) {
      const base = new URL(specifier, context.parentURL);
      if (existsSync(new URL(base.href + '.ts'))) return { url: base.href + '.ts', shortCircuit: true };
      if (existsSync(new URL(base.href + '.ets'))) return { url: base.href + '.ets', shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url === 'wave61:http-client') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `
          export class HttpFailure extends Error {
            constructor(status = 0, code = 'failed', resultUnknown = false, resultPending = false, userMessage = '', rawBody = '', fields = undefined) {
              super(code);
              this.status = status;
              this.code = code;
              this.resultUnknown = resultUnknown;
              this.resultPending = resultPending;
              this.userMessage = userMessage;
              this.rawBody = rawBody;
              this.fields = fields || {};
            }
          }
        `
      };
    }
    if (url === 'wave61:arkts') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `
          let idSeq = 0;
          export const util = { generateRandomUUID: () => 'op-w61-' + (++idSeq) };
        `
      };
    }
    if (url === 'wave61:hub-repo') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `
          export function segment(value) { return encodeURIComponent(value); }
        `
      };
    }
    if (url === 'wave61:client-model') {
      return {
        format: 'module',
        shortCircuit: true,
        source: `export class ClientModel {}`
      };
    }
    if (!url.endsWith('.ets')) return next(url, context);
    const cleaned = readFileSync(new URL(url), 'utf8')
      .replace(/@ObservedV2\s*/g, '')
      .replace(/@Trace\s+/g, '');
    return { format: 'module', source: stripTypeScriptTypes(cleaned), shortCircuit: true };
  }
});

const switchAll = await import('../entry/src/main/ets/core/ModelSwitchAll.ts');
const { ModelSwitchAllModel } = await import('../entry/src/main/ets/models/ModelSwitchAllModel.ets');
const logic = await import('../entry/src/main/ets/core/AssistantModelSwitchLogic.ts');
const { AssistantModelSwitchController } = await import('../entry/src/main/ets/models/AssistantModelSwitch.ets');
const modelDisplay = await import('../entry/src/main/ets/core/ModelDisplay.ts');
const subQuota = await import('../entry/src/main/ets/core/SubscriptionQuota.ts');
const { SubscriptionAccount } = await import('../entry/src/main/ets/models/MachineSubscriptionUsage.ets');
const { ResourceRow } = await import('../entry/src/main/ets/models/Wire.ets');
const { HttpFailure } = await import('wave61:http-client');

const repoRoot = resolve(import.meta.dirname, '../..');
const resRoot = resolve(repoRoot, 'harmony/entry/src/main/resources');

const NOW_ISO = process.env.PERSONA_TEST_NOW_ISO || new Date().toISOString();
const NOW_MS = Date.parse(NOW_ISO);

function deferred() {
  let resolveFn;
  let rejectFn;
  const promise = new Promise((res, rej) => {
    resolveFn = res;
    rejectFn = rej;
  });
  return { promise, resolve: resolveFn, reject: rejectFn };
}

function flushMicrotasks() {
  return new Promise((res) => setImmediate(res));
}

function createHarness(opts = {}) {
  const queue = [];
  let gen = opts.gen ?? 1;
  let scope = opts.scope ?? 'hub-a';
  let manager = opts.manager ?? 'mgr-a';
  let features = opts.features ?? ['assistant_model_pick', 'assistant_segments', 'assistant_model_pick_pin'];
  let refreshCount = 0;
  let loadChatCount = 0;
  const model = {
    connected: true,
    demo: false,
    language: 'en',
    mainMachineId: 'm1',
    mainId: 'c1',
    sidebarConfig: '{}',
    rosterDefaultId: manager,
    profile: { id: 'p1', manager },
    get features() { return features; },
    scope: () => scope,
    connectionGeneration: () => gen,
    owns: (g, s) => g === gen && s === scope,
    machineName: (id) => `Mac-${id}`,
    refresh: async () => { refreshCount += 1; },
    loadChat: async () => { loadChatCount += 1; },
    repo: () => ({
      call: (path, method = 'GET', body, opId) => {
        const d = deferred();
        queue.push({ path, method, body, opId, resolve: d.resolve, reject: d.reject });
        return d.promise;
      }
    })
  };
  const take = (pathPrefix, method) => {
    const idx = queue.findIndex((c) => c.path.startsWith(pathPrefix) && (!method || c.method === method));
    assert.ok(idx >= 0, `expected ${method || '*'} ${pathPrefix}, queue has: ${queue.map((c) => c.method + ' ' + c.path).join(', ')}`);
    return queue.splice(idx, 1)[0];
  };
  return {
    queue,
    model,
    take,
    setGen: (g) => { gen = g; },
    setScope: (s) => { scope = s; },
    setManager: (m) => { manager = m; model.profile.manager = m; model.rosterDefaultId = m; },
    setFeatures: (f) => { features = f; },
    refreshCount: () => refreshCount,
    loadChatCount: () => loadChatCount
  };
}

test('Pillar A1: ModelSwitchAll inheritance catalog, balanced validation, request builders & skip partitioning', () => {
  const meta = switchAll.parseModelInheritanceCatalog({
    layout_version: 1,
    overrides_revision: 'rev-42',
    override_writes: true,
    switch_all: true,
    counts: { total: 5, by_root: { assistant: 2, 'agent.new': 2, kb: 1 }, plugins: 1 }
  });
  assert.ok(meta);
  assert.equal(meta.overridesRevision, 'rev-42');
  assert.equal(meta.switchAll, true);
  assert.equal(meta.overrideWrites, true);
  assert.deepEqual(meta.counts, { total: 5, byRootAssistant: 2, byRootAgentNew: 2, byRootKb: 1, plugins: 1 });
  assert.equal(switchAll.parseModelInheritanceCatalog({ layout_version: 2, overrides_revision: 'rev', counts: {} }), null);
  assert.equal(switchAll.parseModelInheritanceCatalog({ layout_version: 1, overrides_revision: '', counts: {} }), null);

  const sourcesSnap = switchAll.parseModelSwitchSources({
    balanced: true,
    background_opt_in: true,
    sources: [
      { provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', quota_left_percent: 72, models: [{ id: 'sonnet', name: 'Sonnet', efforts: ['low', 'high'] }] },
      { provider: 'launcher.codex', name: 'Codex', group: 'launcher', health: 'limited', health_note: 'Tight', quota_left_percent: 15, models: [] },
      { provider: 'api.openai', name: 'OpenAI', group: 'api', health: 'ok', models: [] }
    ]
  });
  assert.equal(sourcesSnap.sources[0].quotaLeftPercent, 72);
  assert.equal(switchAll.isBalancedSelectionValid(sourcesSnap.sources, [{ provider: 'launcher.claude' }]), false);
  assert.equal(switchAll.isBalancedSelectionValid(sourcesSnap.sources, [{ provider: 'launcher.claude' }, { provider: 'api.openai' }]), false);
  assert.equal(switchAll.isBalancedSelectionValid(sourcesSnap.sources, [{ provider: 'launcher.claude' }, { provider: 'launcher.codex' }]), true);
  assert.equal(switchAll.isBalancedSelectionValid(sourcesSnap.sources, [{ provider: 'launcher.claude' }, { provider: 'launcher.claude' }]), false);
  assert.equal(switchAll.isBalancedSelectionValid(sourcesSnap.sources, [
    { provider: 'launcher.claude' },
    { provider: 'launcher.codex' },
    { provider: 'api.openai' }
  ]), true);

  const legacyReq = switchAll.buildModelSwitchAllRequest({
    provider: 'launcher.claude',
    expectedRevision: 'rev-1',
    dryRun: true,
    backgroundOptIn: false,
    includeBackground: true,
    tiersMode: 'keep_balanced',
    followDefaults: true,
    clearRoutineOverrides: true
  });
  assert.equal('include_background' in legacyReq, false, 'must omit include_background on legacy hubs');
  assert.equal(legacyReq.tiers_mode, 'keep_balanced');
  assert.equal(legacyReq.follow_defaults, true);
  assert.equal(legacyReq.clear_routine_overrides, true);

  assert.deepEqual(switchAll.buildModelOverrideRestoreRequest('  rcpt-123  '), { undo_receipt: 'rcpt-123' });
  assert.equal(switchAll.buildModelOverrideRestoreRequest('   '), null);
  assert.deepEqual(switchAll.buildModelDirectionPinRequest('launcher.claude', 'opus', ''), { provider: 'launcher.claude', model: 'opus' });

  const pins = switchAll.parseModelDirectionPins({
    pins: [
      { direction_id: 'dir-active', provider: 'launcher.claude', model: 'opus' },
      { direction_id: 'dir-stale', provider: 'launcher.claude' }
    ],
    leads: [
      { direction_id: 'dir-active', title: 'Core', pinned: true },
      { direction_id: 'dir-open', title: 'UI', pinned: false }
    ]
  });
  const picks = switchAll.parseModelConversationPicks({
    conversations: [
      { session_id: 'dir-active', machine_id: 'm1', title: 'Core', current: { provider: 'launcher.claude' }, role: 'supervisor', pinned: true },
      { session_id: 'conv-1', machine_id: 'm1', title: 'Side', current: { provider: 'launcher.codex' }, role: 'other', source: 'app', pinned: true },
      { session_id: 'conv-2', machine_id: 'm1', title: 'Free', current: { provider: 'launcher.codex' }, role: 'other', pinned: false }
    ],
    routines: []
  });
  assert.deepEqual(switchAll.countPinnedTargets(pins, picks), { directions: 1, conversations: 1 });

  const detailed = switchAll.partitionModelSwitchSkipsDetailed([
    { kind: 'default', id: 'kb', name: 'KB', code: 'background_kept', reason: 'Kept' },
    { kind: 'conversation', id: 'dir-active', name: 'Core', code: 'pinned_direction', reason: 'Pinned' },
    { kind: 'conversation', id: 'conv-1', name: 'Side', code: 'pinned_conversation', reason: 'Pinned' },
    { kind: 'override', id: 'x', name: 'X', code: 'read_only', reason: 'RO' }
  ]);
  assert.equal(detailed.backgroundKept.length, 1);
  assert.equal(detailed.pinnedSkips.length, 2);
  assert.equal(detailed.otherSkips.length, 1);
});

test('Pillar A2: ModelSwitchAllModel lifecycle (#33872, #34578, #34598), conflicts, Undo & direction pins', async () => {
  // 404 hides feature cleanly
  const h404 = createHarness();
  const m404 = new ModelSwitchAllModel();
  const p404 = m404.loadSources(h404.model, true);
  h404.take('/api/v1/model-config/switch-sources', 'GET').reject(new HttpFailure(404, 'not_found'));
  await p404;
  assert.equal(m404.unavailable, true);
  assert.equal(m404.error, '');

  // Legacy hub requires confirmation, choicesLocked during Apply, close() keeps in-flight Apply receipt (#34578)
  const h = createHarness();
  const m = new ModelSwitchAllModel();
  const pLoad = m.loadAll(h.model, true);
  h.take('/api/v1/model-config/switch-sources', 'GET').resolve({
    balanced: false,
    background_opt_in: false,
    sources: [
      { provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [{ id: 'sonnet', name: 'Sonnet', efforts: ['low', 'high'] }] },
      { provider: 'launcher.codex', name: 'Codex', group: 'launcher', health: 'ok', models: [] }
    ]
  });
  h.take('/api/v1/model-config/direction-pins', 'GET').resolve({ pins: [], leads: [{ direction_id: 'd1', title: 'Lead 1', pinned: false }] });
  h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
  await pLoad;
  assert.equal(m.needsLegacyBackgroundConfirmation(), true);

  // Preview succeeds, Apply stays gated until confirmed
  const pPrev = m.runPreview(h.model, 'rev-1');
  h.take('/api/v1/model-config/switch-all', 'POST').resolve({
    dry_run: true, applied: false, revision: 'rev-2',
    changes: [{ kind: 'default', id: 'assistant', name: 'Assistant', before: { provider: 'launcher.codex' }, after: { provider: 'launcher.claude' } }],
    skipped: [], conversations: []
  });
  assert.equal(await pPrev, true);
  assert.equal(m.canApply(), false, 'legacy background switch requires explicit confirmation');
  m.confirmLegacyBackgroundSwitch(true);
  // Confirming invalidates previous preview
  assert.equal(m.preview, null);
  const pPrev2 = m.runPreview(h.model, 'rev-1');
  h.take('/api/v1/model-config/switch-all', 'POST').resolve({
    dry_run: true, applied: false, revision: 'rev-2',
    changes: [{ kind: 'default', id: 'assistant', name: 'Assistant', before: { provider: 'launcher.codex' }, after: { provider: 'launcher.claude' } }],
    skipped: [], conversations: []
  });
  assert.equal(await pPrev2, true);
  assert.equal(m.canApply(), true);

  let catalogReloads = 0;
  const pApply = m.runApply(h.model, 'rev-1', async () => { catalogReloads += 1; });
  assert.equal(m.choicesLocked(), true);
  // Try mutating choice while Apply is locked -> ignored!
  m.pickSource('launcher.codex');
  assert.equal(m.provider, 'launcher.claude');
  // Dismiss page while Apply is in flight (#34578)
  m.close();
  assert.equal(m.legacyBackgroundConfirmed, false);
  assert.equal(m.loadingSources, false);
  h.take('/api/v1/model-config/switch-all', 'POST').resolve({
    dry_run: false, applied: true, revision: 'rev-2', undo_receipt: 'rcpt-w61',
    changes: [{ kind: 'default', id: 'assistant', name: 'Assistant', before: { provider: 'launcher.codex' }, after: { provider: 'launcher.claude' } }],
    skipped: [], conversations: []
  });
  await flushMicrotasks();
  h.take('/api/v1/model-config/direction-pins', 'GET').resolve({ pins: [], leads: [{ direction_id: 'd1', title: 'Lead 1', pinned: false }] });
  h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
  assert.equal(await pApply, true);
  assert.equal(m.applied?.undoReceipt, 'rcpt-w61', 'in-flight Apply retains Undo receipt across close()');
  assert.equal(catalogReloads, 1);

  // Undo 410 clears receipt & reports expired
  const pUndo410 = m.runUndo(h.model);
  h.take('/api/v1/model-config/overrides/restore', 'POST').reject(new HttpFailure(410, 'gone'));
  assert.equal(await pUndo410, false);
  assert.equal(m.undoError, 'wave61_switch_all_undo_expired');
  assert.equal(m.canUndo(), false);

  // Manager switch drops old applied receipt & ignores stale Apply (#34598)
  m.applied = { dryRun: false, applied: true, revision: 'rev-2', changesCount: 1, skipped: [], undoReceipt: 'rcpt-old' };
  h.setManager('mgr-b');
  m.syncOwner(h.model);
  assert.equal(m.applied, null);

  // Preview 409 reloads catalog cleanly
  const pLoadB = m.loadSources(h.model, true);
  h.take('/api/v1/model-config/switch-sources', 'GET').resolve({
    balanced: true, background_opt_in: true,
    sources: [{ provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [{ id: 'sonnet', name: 'Sonnet', efforts: ['low', 'high'] }] }]
  });
  await pLoadB;
  let conflictReloads = 0;
  const pPrev409 = m.runPreview(h.model, 'stale-rev', async () => { conflictReloads += 1; });
  h.take('/api/v1/model-config/switch-all', 'POST').reject(new HttpFailure(409, 'conflict'));
  assert.equal(await pPrev409, false);
  assert.equal(m.error, 'wave61_switch_all_conflict');
  assert.equal(conflictReloads, 1);

  // Direction Pin PUT & DELETE (requires explicit launcher selection)
  m.pickSource('launcher.claude');
  const pPin = m.saveDirectionPin(h.model, 'd1', 'launcher.claude', 'sonnet');
  const putReq = h.take('/api/v1/model-config/direction-pins/d1', 'PUT');
  assert.deepEqual(putReq.body, { provider: 'launcher.claude', model: 'sonnet' });
  putReq.resolve({ direction_id: 'd1', provider: 'launcher.claude', model: 'sonnet' });
  await flushMicrotasks();
  h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
    pins: [{ direction_id: 'd1', provider: 'launcher.claude', model: 'sonnet' }],
    leads: [{ direction_id: 'd1', title: 'Lead 1', pinned: true }]
  });
  h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
  assert.equal(await pPin, true);
  assert.equal(m.pinnedDirectionsCount, 1);

  const pUnpin = m.clearDirectionPin(h.model, 'd1');
  h.take('/api/v1/model-config/direction-pins/d1', 'DELETE').resolve({});
  await flushMicrotasks();
  h.take('/api/v1/model-config/direction-pins', 'GET').resolve({ pins: [], leads: [{ direction_id: 'd1', title: 'Lead 1', pinned: false }] });
  h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
  assert.equal(await pUnpin, true);
  assert.equal(m.pinnedDirectionsCount, 0);
});

test('Pillar B & C: explicit switch handoff (#33942), pick pinning, and reported model owners (#34895)', async () => {
  assert.equal(logic.isExplicitSwitchHandoffRequired(409, 'conflict', 'explicit_switch_required', 'none', true), true);
  assert.equal(logic.isExplicitSwitchHandoffRequired(409, 'explicit_switch_required', '', 'none', true), false);
  assert.equal(logic.isExplicitSwitchHandoffRequired(409, 'conflict', 'explicit_switch_required', 'none', false), false);
  assert.equal(logic.isExplicitSwitchHandoffRequired(409, 'conflict', 'explicit_switch_required', 'queued', true), false);
  assert.equal(logic.isExplicitSwitchHandoffRequired(409, 'conflict', 'other_reason', 'none', true), false);
  assert.equal(logic.isExplicitSwitchHandoffRequired(400, 'conflict', 'explicit_switch_required', 'none', true), false);

  assert.equal(
    modelDisplay.formatModelSourceDetail('Anthropic', '200K context', (o) => `Source: ${o}`),
    'Source: Anthropic · 200K context'
  );
  assert.equal(modelDisplay.formatModelSourceDetail('', '200K context', (o) => `Source: ${o}`), '200K context');
  assert.equal(modelDisplay.formatModelSourceDetail('OpenRouter', '', (o) => `Source: ${o}`), 'Source: OpenRouter');
  assert.equal(
    modelDisplay.matchesModelCatalogQuery(
      { id: 'claude-sonnet-4', name: 'Sonnet 4', ownedBy: 'Anthropic', aliases: ['sonnet'] },
      'Gateway A',
      'anthropic gateway'
    ),
    true
  );
  assert.equal(
    modelDisplay.matchesModelCatalogQuery(
      { id: 'claude-sonnet-4', name: 'Sonnet 4', ownedBy: 'Anthropic' },
      'Gateway A',
      'openai'
    ),
    false
  );

  // End-to-end AssistantModelSwitchController: 409 explicit_switch_required opens switch confirm without error
  const h = createHarness();
  const row = new ResourceRow('c1', 'Chat 1', 'conversation');
  row.raw = JSON.stringify({
    session: 'c1',
    machine: 'm1',
    launcher: 'agy',
    agent: 'agy',
    source_kind: 'runtime',
    source_instance_id: 'agy',
    model: 'gemini-3',
    model_pick: { launcher: 'agy', model: 'gemini-3', pinned: true }
  });
  row.session = 'c1';
  row.machine = 'm1';
  row.group = 'p1';
  row.manager = 'mgr-a';
  const ctrl = new AssistantModelSwitchController();
  const pLoad = ctrl.load(h.model, row);
  h.take('/api/v1/machines/m1/launchers?purpose=assistant', 'GET').resolve({
    launchers: [{ name: 'agy', display_name: 'AGY', agent: 'agy', source: 'builtin' }, { name: 'agy-work', display_name: 'AGY Work', agent: 'agy', source: 'builtin' }]
  });
  h.take('/api/v1/machines/m1/launchers?purpose=assistant.main', 'GET').resolve({ launchers: [] });
  await flushMicrotasks();
  h.take('/api/v1/assistant/segments', 'GET').resolve({ enabled: true });
  await flushMicrotasks();
  h.take('/api/v1/assistant/conversations/c1/segments?machine_id=m1', 'GET').resolve({ enabled: true, epoch: 2 });
  await flushMicrotasks();
  h.take('/api/v1/machines/m1/launchers/agy/models?purpose=assistant', 'GET').resolve({
    agent: 'agy',
    models: [{ id: 'gemini-3', name: 'Gemini 3', owned_by: 'Google', efforts: ['low', 'high'] }]
  });
  await pLoad;
  assert.equal(ctrl.models[0].ownedBy, 'Google');
  assert.equal(ctrl.pickPinned, true);
  assert.equal(ctrl.canPinCurrentPick(h.model, row), true);

  // PUT .../model returns 409 explicit_switch_required + delivered=none -> opens switch confirm cleanly with zero error
  const pPick = ctrl.putModelPick(h.model, row, 'agy-work', 'gemini-3');
  const pickReq = h.take('/api/v1/assistant/conversations/c1/model', 'PUT');
  assert.equal(pickReq.body.pinned, true, 'existing pinned flag preserved on model update');
  pickReq.reject(new HttpFailure(409, 'conflict', false, false, 'Switch required', '', {
    reason: 'explicit_switch_required',
    delivered: 'none'
  }));
  assert.equal(await pPick, false);
  assert.equal(ctrl.error, '', 'handoff refusal must not display an error banner');
  assert.equal(ctrl.confirmSwitchOpen, true);
  assert.equal(ctrl.pendingSwitchTargetLauncher, 'agy-work');

  // Same-state pin call is a no-op with 0 queued requests (avoids Toggle.onChange rollback loops)
  assert.equal(await ctrl.setPickPinned(h.model, row, ctrl.pickPinned), false);
  assert.equal(h.queue.length, 0);

  // Unpin fails -> rolls back pickPinned cleanly
  const pUnpinFail = ctrl.setPickPinned(h.model, row, false);
  const unpinReq = h.take('/api/v1/assistant/conversations/c1/model', 'PUT');
  assert.deepEqual(unpinReq.body, { pinned: false, machine_id: 'm1' });
  unpinReq.reject(new HttpFailure(500, 'server_error', false, false, 'boom'));
  assert.equal(await pUnpinFail, false);
  assert.equal(ctrl.pickPinned, true, 'pin state rolled back on failure');
});

test('Pillar D: AGY multi-account quota use status (#34644) & 4-locale string parity', () => {
  const templates = {
    active: 'In use on {machines}',
    activeCooling: 'In use on {machines} · quota used up · {reset}',
    standby: 'Standby',
    cooling: 'Quota used up · {reset}'
  };
  const fmt = (ms) => `in ${Math.max(1, Math.round((ms - NOW_MS) / 60000))}m`;
  const future40m = new Date(NOW_MS + 40 * 60_000).toISOString();
  const past5m = new Date(NOW_MS - 5 * 60_000).toISOString();

  const active = subQuota.parseUsageAccountUse({ state: 'active', active_on: ['Desk', 'Laptop'] });
  assert.deepEqual(subQuota.formatUsageAccountUse(active, 2, NOW_MS, fmt, templates), {
    state: 'active',
    text: 'In use on Desk, Laptop'
  });
  const activeCool = subQuota.parseUsageAccountUse({ state: 'active', active_on: ['Desk'], cooling_until: future40m });
  assert.equal(
    subQuota.formatUsageAccountUse(activeCool, 1, NOW_MS, fmt, templates)?.text,
    'In use on Desk · quota used up · in 40m'
  );
  const cooling = subQuota.parseUsageAccountUse({ state: 'cooling', cooling_until: future40m });
  assert.deepEqual(subQuota.formatUsageAccountUse(cooling, 2, NOW_MS, fmt, templates), {
    state: 'cooling',
    text: 'Quota used up · in 40m'
  });
  const expiredCooling = subQuota.parseUsageAccountUse({ state: 'cooling', cooling_until: past5m });
  assert.equal(subQuota.formatUsageAccountUse(expiredCooling, 2, NOW_MS, fmt, templates), null);

  const standby = subQuota.parseUsageAccountUse({ state: 'standby' });
  assert.equal(subQuota.formatUsageAccountUse(standby, 1, NOW_MS, fmt, templates), null);
  assert.deepEqual(subQuota.formatUsageAccountUse(standby, 2, NOW_MS, fmt, templates), {
    state: 'standby',
    text: 'Standby'
  });

  // Unknown state stays quiet
  assert.equal(subQuota.parseUsageAccountUse({ state: 'rebalancing' }), null);

  // SubscriptionAccount decodes use & machine_launchers
  const acct = new SubscriptionAccount({
    id: 'agy-1',
    provider: 'antigravity',
    name: 'AGY Main',
    account_label: 'work@example.com',
    use: { state: 'active', active_on: ['Mac Studio'] },
    machine_launchers: { m1: ['agy', 'agy@work'] },
    windows: []
  }, 'hub-1');
  assert.equal(acct.use?.state, 'active');
  assert.deepEqual(acct.machineLaunchers, { m1: ['agy', 'agy@work'] });

  // 4-locale key parity for wave61_models_quota.json
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const keySets = locales.map((loc) => {
    const raw = JSON.parse(readFileSync(resolve(resRoot, loc, 'element/wave61_models_quota.json'), 'utf8'));
    const keys = raw.string.map((entry) => entry.name).sort();
    for (const entry of raw.string) {
      assert.ok(entry.value && entry.value.trim().length > 0, `${loc}:${entry.name} must be non-empty`);
    }
    return keys;
  });
  for (let i = 1; i < keySets.length; i += 1) {
    assert.deepEqual(keySets[i], keySets[0], `${locales[i]} keys must match base`);
  }
});

test('ModelSwitchAllModel.loadCatalogMeta decodes inheritance, falls back revision, updates on apply, and fences stale owners', async () => {
  const h = createHarness();
  const m = new ModelSwitchAllModel();

  const metaPromise = m.loadCatalogMeta(h.model);
  const metaReq = h.take('/api/v1/model-config', 'GET');
  metaReq.resolve({
    inheritance: {
      layout_version: 1,
      overrides_revision: 'rev-meta-1',
      switch_all: true,
      counts: { total: 0, by_root: {}, plugins: 0 }
    }
  });
  assert.equal(await metaPromise, true);
  assert.equal(m.switchAllSupported, true);
  assert.equal(m.inheritanceRevision, 'rev-meta-1');

  // Empty expectedRevision falls back to m.inheritanceRevision, and Apply updates it from response revision.
  const srcPromise = m.loadSources(h.model, true);
  h.take('/api/v1/model-config/switch-sources', 'GET').resolve({
    sources: [{ provider: 'launcher.codex', name: 'Codex', group: 'launcher', health: 'ok', models: [] }],
    balanced: false,
    background_opt_in: true
  });
  await srcPromise;
  const previewPromise = m.runPreview(h.model, '');
  const previewReq = h.take('/api/v1/model-config/switch-all', 'POST');
  assert.equal(previewReq.body.expected_revision, 'rev-meta-1');
  previewReq.resolve({
    dry_run: true,
    applied: false,
    revision: 'rev-meta-1',
    changes: [{ kind: 'default', id: 'assistant', name: 'Assistant', before: { provider: 'launcher.claude' }, after: { provider: 'launcher.codex' } }],
    skipped: [],
    conversations: []
  });
  assert.equal(await previewPromise, true);

  const applyPromise = m.runApply(h.model, '');
  const applyReq = h.take('/api/v1/model-config/switch-all', 'POST');
  assert.equal(applyReq.body.expected_revision, 'rev-meta-1');
  applyReq.resolve({
    dry_run: false,
    applied: true,
    revision: 'rev-meta-2',
    undo_receipt: 'rcpt-meta-2',
    changes: [{ kind: 'default', id: 'assistant', name: 'Assistant', before: { provider: 'launcher.claude' }, after: { provider: 'launcher.codex' } }],
    skipped: [],
    conversations: []
  });
  const pinsDrain = flushMicrotasks().then(() => {
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({ pins: [] });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [] });
  });
  await Promise.all([applyPromise, pinsDrain]);
  assert.equal(m.inheritanceRevision, 'rev-meta-2');

  // Stale loadCatalogMeta after owner change is ignored.
  const stalePromise = m.loadCatalogMeta(h.model);
  const staleReq = h.take('/api/v1/model-config', 'GET');
  h.setManager('mgr-b');
  m.syncOwner(h.model);
  assert.equal(m.switchAllSupported, false);
  assert.equal(m.inheritanceRevision, '');
  staleReq.resolve({
    inheritance: {
      layout_version: 1,
      overrides_revision: 'rev-stale',
      switch_all: true,
      counts: { total: 0, by_root: {}, plugins: 0 }
    }
  });
  assert.equal(await stalePromise, false);
  assert.equal(m.switchAllSupported, false);
  assert.equal(m.inheritanceRevision, '');

  // switch_all: false disables cleanly.
  const offPromise = m.loadCatalogMeta(h.model);
  h.take('/api/v1/model-config', 'GET').resolve({
    inheritance: {
      layout_version: 1,
      overrides_revision: 'rev-off',
      switch_all: false,
      counts: { total: 0, by_root: {}, plugins: 0 }
    }
  });
  assert.equal(await offPromise, false);
  assert.equal(m.switchAllSupported, false);
  assert.equal(m.inheritanceRevision, 'rev-off');

  // HTTP 404 clears switchAllSupported cleanly.
  const nfPromise = m.loadCatalogMeta(h.model);
  h.take('/api/v1/model-config', 'GET').reject(new HttpFailure(404, 'not_found'));
  assert.equal(await nfPromise, false);
  assert.equal(m.switchAllSupported, false);
});

test('R2 regressions: mutation locks, revision binding, receipt preservation, pins, handoff, refresh & UI wiring', async () => {
  const sampleChange = [{
    kind: 'default', id: 'assistant', name: 'Assistant',
    before: { provider: 'launcher.codex' }, after: { provider: 'launcher.claude' }
  }];
  const makeCatalog = (rev, switchAll = true) => ({
    inheritance: {
      layout_version: 1,
      overrides_revision: rev,
      switch_all: switchAll,
      counts: { total: 0, by_root: {}, plugins: 0 }
    }
  });
  const makeSources = (sources, balanced = true, bgOptIn = true) => ({
    balanced,
    background_opt_in: bgOptIn,
    sources
  });

  // 1 & 2: Undo -> close() & choice change keep lock; second Undo blocked; late completion fenced across owner change.
  {
    const h = createHarness();
    const m = new ModelSwitchAllModel();
    const metaP = m.loadCatalogMeta(h.model);
    h.take('/api/v1/model-config', 'GET').resolve(makeCatalog('r1'));
    await metaP;
    const srcP = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').resolve(makeSources([
      { provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [{ id: 'sonnet', name: 'Sonnet', efforts: ['low', 'high'] }] },
      { provider: 'launcher.codex', name: 'Codex', group: 'launcher', health: 'ok', models: [] }
    ]));
    await srcP;
    const prevP = m.runPreview(h.model, 'r1');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r1', changes: sampleChange, skipped: [], conversations: [] });
    await prevP;
    const applyP = m.runApply(h.model, 'r1');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: false, applied: true, revision: 'r2', undo_receipt: 'rcpt-u1', changes: sampleChange, skipped: [], conversations: [] });
    await flushMicrotasks();
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({ pins: [], leads: [] });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    await applyP;

    const undo1 = m.runUndo(h.model);
    const undoReq = h.take('/api/v1/model-config/overrides/restore', 'POST');
    assert.equal(m.busy, 'undo');
    assert.equal(m.choicesLocked(), true);
    m.pickSource('launcher.codex');
    assert.equal(m.provider, 'launcher.claude', 'choice change ignored during Undo');
    m.close();
    assert.equal(m.busy, 'undo', 'close() must not clear in-flight Undo lock');
    assert.equal(m.canUndo(), false);
    assert.equal(await m.runUndo(h.model), false, 'second Undo must be blocked');
    assert.equal(h.queue.filter((c) => c.path.includes('overrides/restore')).length, 0);

    // Owner switch fences late Undo completion
    h.setManager('mgr-new');
    m.syncOwner(h.model);
    undoReq.resolve({ restored: true });
    assert.equal(await undo1, false);
    assert.equal(m.undone, false);
    assert.equal(m.busy, '');
  }

  // 3: Apply A delayed refresh keeps lock so Apply B cannot start and A's finally never clears another lock.
  {
    const h = createHarness();
    const m = new ModelSwitchAllModel();
    const metaP = m.loadCatalogMeta(h.model);
    h.take('/api/v1/model-config', 'GET').resolve(makeCatalog('r1'));
    await metaP;
    const srcP = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').resolve(makeSources([
      { provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [] }
    ]));
    await srcP;
    const prevP = m.runPreview(h.model, 'r1');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r1', changes: sampleChange, skipped: [], conversations: [] });
    await prevP;

    const refreshGate = deferred();
    const applyA = m.runApply(h.model, 'r1', () => refreshGate.promise);
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: false, applied: true, revision: 'r2', undo_receipt: 'rcpt-a', changes: sampleChange, skipped: [], conversations: [] });
    await flushMicrotasks();
    assert.equal(m.busy, 'apply', 'Apply lock stays held during post-commit catalog refresh');
    assert.equal(m.canApply(), false);
    assert.equal(m.canPreview(), false);
    refreshGate.resolve();
    await flushMicrotasks();
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({ pins: [], leads: [] });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    assert.equal(await applyA, true);
    assert.equal(m.busy, '');
  }

  // 4 & 5: Preview R1 -> metadata R2 invalidates preview; in-flight preview R1 rejected; failed dry run clears old preview & preserves receipt.
  {
    const h = createHarness();
    const m = new ModelSwitchAllModel();
    const meta1 = m.loadCatalogMeta(h.model);
    h.take('/api/v1/model-config', 'GET').resolve(makeCatalog('r1'));
    await meta1;
    const srcP = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').resolve(makeSources([
      { provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [] }
    ]));
    await srcP;
    const p1 = m.runPreview(h.model, 'r1');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r1', changes: sampleChange, skipped: [], conversations: [] });
    await p1;
    assert.equal(m.previewRevision, 'r1');
    assert.equal(m.canApply(), true);

    // Mismatched Apply revision is rejected and invalidates preview
    assert.equal(await m.runApply(h.model, 'r2'), false);
    assert.equal(m.preview, null);

    // Preview R1 followed by loadCatalogMeta R2 invalidates preview
    const p2 = m.runPreview(h.model, 'r1');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r1', changes: sampleChange, skipped: [], conversations: [] });
    await p2;
    const meta2 = m.loadCatalogMeta(h.model);
    h.take('/api/v1/model-config', 'GET').resolve(makeCatalog('r2'));
    await meta2;
    assert.equal(m.preview, null, 'metadata moving from r1 to r2 invalidates preview');
    assert.equal(m.canApply(), false);

    // In-flight preview R2 rejected when metadata moves to R3 before preview returns
    const pInFlight = m.runPreview(h.model, 'r2');
    const prevReq = h.take('/api/v1/model-config/switch-all', 'POST');
    const meta3 = m.loadCatalogMeta(h.model);
    h.take('/api/v1/model-config', 'GET').resolve(makeCatalog('r3'));
    await meta3;
    prevReq.resolve({ dry_run: true, applied: false, revision: 'r2', changes: sampleChange, skipped: [], conversations: [] });
    assert.equal(await pInFlight, false);
    assert.equal(m.preview, null);

    // Valid Apply at r3 -> failed dry run preserves applied receipt AND clears prior preview
    const p3 = m.runPreview(h.model, 'r3');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r3', changes: sampleChange, skipped: [], conversations: [] });
    await p3;
    const a3 = m.runApply(h.model, 'r3');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: false, applied: true, revision: 'r4', undo_receipt: 'rcpt-keep', changes: sampleChange, skipped: [], conversations: [] });
    await flushMicrotasks();
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({ pins: [], leads: [] });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    await a3;

    const pGood = m.runPreview(h.model, 'r4');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r4', changes: sampleChange, skipped: [], conversations: [] });
    await pGood;
    assert.ok(m.preview !== null);

    const pFail = m.runPreview(h.model, 'r4');
    h.take('/api/v1/model-config/switch-all', 'POST').reject(new HttpFailure(500, 'boom'));
    assert.equal(await pFail, false);
    assert.equal(m.preview, null, 'failed repeat preview must clear stale preview (P2-01)');
    assert.equal(m.applied?.undoReceipt, 'rcpt-keep', 'failed dry run must preserve Undo receipt (P1-04)');
    assert.equal(m.canUndo(), true);
  }

  // 6, 7 & 8: Balanced tiers parity, direction pin target validation & serialization with Apply/Undo/Preview
  {
    const h = createHarness();
    const m = new ModelSwitchAllModel();
    const metaP = m.loadCatalogMeta(h.model);
    h.take('/api/v1/model-config', 'GET').resolve(makeCatalog('r1'));
    await metaP;
    const srcP = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').resolve(makeSources([
      { provider: 'managed.openai', name: 'Managed', group: 'managed', health: 'ok', models: [{ id: 'gpt-x', name: 'GPT-X', efforts: ['high'] }] },
      { provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [{ id: 'sonnet', name: 'Sonnet', efforts: ['low'] }] },
      { provider: 'launcher.down', name: 'Down', group: 'launcher', health: 'down', models: [{ id: 'd1', name: 'D1', efforts: [] }] }
    ]));
    await srcP;

    // Managed selected -> cannot create direction pin or silently substitute launcher
    assert.equal(m.provider, 'managed.openai');
    assert.equal(m.eligibleSelectedPinTarget(), null);
    assert.equal(m.canCreateDirectionPin(), false);
    assert.equal(await m.saveDirectionPin(h.model, 'dir-1', 'managed.openai', 'gpt-x'), false);

    // Down launcher -> rejected
    m.pickSource('launcher.down');
    assert.equal(m.eligibleSelectedPinTarget(), null);
    assert.equal(await m.saveDirectionPin(h.model, 'dir-1', 'launcher.down', 'd1'), false);

    // Eligible launcher + mismatched model -> rejected
    m.pickSource('launcher.claude');
    assert.equal(m.canCreateDirectionPin(), true);
    assert.equal(await m.saveDirectionPin(h.model, 'dir-1', 'launcher.claude', 'gpt-x'), false);
    assert.equal(await m.saveDirectionPin(h.model, 'dir-1', 'launcher.claude', 'sonnet', 'max'), false);

    // Balanced mode disables pin creation & includes tiers matching disabled-checked UI toggle
    m.setMode('balanced');
    m.toggleBalancedSource('managed.openai');
    m.toggleBalancedSource('launcher.claude');
    assert.equal(m.eligibleSelectedPinTarget(), null);
    assert.equal(m.buildRequest(true, 'r1').include_tiers, true);

    // Seed dir-1 as a current-owner pinned row before preview + unpin
    const pSeedPins = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [{ direction_id: 'dir-1', provider: 'launcher.claude', model: 'sonnet' }],
      leads: [{ direction_id: 'dir-1', title: 'Lead 1', pinned: true }]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    await pSeedPins;

    // Switch back to single mode, preview, start unpin -> preview cleared immediately & Apply blocked
    m.setMode('single');
    m.pickSource('launcher.claude');
    const pPrev = m.runPreview(h.model, 'r1');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r1', changes: sampleChange, skipped: [], conversations: [] });
    await pPrev;
    assert.equal(m.canApply(), true);

    const pUnpin = m.clearDirectionPin(h.model, 'dir-1');
    assert.equal(m.preview, null, 'preview invalidated BEFORE pin DELETE resolves');
    assert.equal(m.canApply(), false);
    assert.equal(m.canPreview(), false);
    assert.equal(await m.runPreview(h.model, 'r1'), false);
    assert.equal(await m.saveDirectionPin(h.model, 'dir-2', 'launcher.claude', 'sonnet'), false);
    const delReq = h.take('/api/v1/model-config/direction-pins/dir-1', 'DELETE');
    delReq.resolve({});
    await flushMicrotasks();
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [{ direction_id: 'dir-keep', provider: 'launcher.claude' }],
      leads: [{ direction_id: 'dir-keep', title: 'Keep', pinned: true }]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({
      conversations: [{ session_id: 'c1', machine_id: 'm1', title: 'Chat 1', current: { provider: 'launcher.claude' }, role: 'other', pinned: true }],
      routines: []
    });
    assert.equal(await pUnpin, true);
    assert.equal(m.pinnedDirectionsCount, 1);
    assert.equal(m.pinnedConversationsCount, 1);

    // P2-03: transient 500 in loadPinCounts preserves previous pins/picks and records pinLoadError
    const pPinFail = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').reject(new HttpFailure(500, 'oops'));
    h.take('/api/v1/model-config/conversation-picks', 'GET').reject(new HttpFailure(500, 'oops'));
    await pPinFail;
    assert.equal(m.pinnedDirectionsCount, 1);
    assert.equal(m.pinnedConversationsCount, 1);
    assert.equal(m.pinLoadError, 'request_failed');
  }

  // 9: Strict handoff classifier rejects code-only match & conflicting reason (P1-08)
  assert.equal(logic.isExplicitSwitchHandoffRequired(409, 'explicit_switch_required', '', 'none', true), false);
  assert.equal(logic.isExplicitSwitchHandoffRequired(409, 'explicit_switch_required', 'different_reason', 'none', true), false);
  assert.equal(logic.isExplicitSwitchHandoffRequired(409, '', 'explicit_switch_required', 'none', true), true);

  // 10: Initial source GET 500 keeps sourcesLoaded false with error, retry recovers (P1-09) & UI wiring check
  {
    const h = createHarness();
    const m = new ModelSwitchAllModel();
    const pErr = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').reject(new HttpFailure(500, 'down'));
    await pErr;
    assert.equal(m.sourcesLoaded, false);
    assert.equal(m.unavailable, false);
    assert.ok(m.error);
    const pRetry = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').resolve(makeSources([
      { provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [] }
    ], false, true));
    await pRetry;
    assert.equal(m.sourcesLoaded, true);
    assert.equal(m.error, '');

    const pageSrc = readFileSync(resolve(repoRoot, 'harmony/entry/src/main/ets/components/PhoneAgentSettingsPage.ets'), 'utf8');
    assert.ok(pageSrc.includes('settings.model_switch_all.retry_sources'));
    assert.ok(pageSrc.includes('settings.model_switch_all.undo_error_collapsed'));
    assert.ok(pageSrc.includes('wave61_switch_all_will_create_profile'));
    assert.ok(pageSrc.includes('wave61_switch_all_balanced_tiers_included'));
  }

  // 11: setPickPinned retains committed pin if post-PUT client.refresh() rejects (P2-04)
  {
    const h = createHarness();
    h.model.refresh = async () => { throw new Error('offline refresh'); };
    const ctrl = new AssistantModelSwitchController();
    const row = new ResourceRow('c1', 'Chat', 'conversation');
    row.raw = JSON.stringify({
      session: 'c1',
      machine: 'm1',
      launcher: 'claude',
      agent: 'claude',
      source_kind: 'runtime',
      source_instance_id: 'claude',
      model: 'sonnet',
      model_pick: { launcher: 'claude', model: 'sonnet', pinned: false }
    });
    row.session = 'c1';
    row.machine = 'm1';
    row.group = 'p1';
    row.manager = 'mgr-a';
    const loadP = ctrl.load(h.model, row);
    h.take('/api/v1/machines/m1/launchers?purpose=assistant', 'GET').resolve({
      launchers: [{ name: 'claude', display_name: 'Claude', agent: 'claude', source: 'builtin' }]
    });
    h.take('/api/v1/machines/m1/launchers?purpose=assistant.main', 'GET').resolve({ launchers: [] });
    await flushMicrotasks();
    h.take('/api/v1/assistant/segments', 'GET').resolve({ enabled: true });
    await flushMicrotasks();
    h.take('/api/v1/assistant/conversations/c1/segments?machine_id=m1', 'GET').resolve({ enabled: true, epoch: 1 });
    await flushMicrotasks();
    h.take('/api/v1/machines/m1/launchers/claude/models?purpose=assistant', 'GET').resolve({
      agent: 'claude', models: [{ id: 'sonnet', name: 'Sonnet' }]
    });
    await loadP;
    const pinP = ctrl.setPickPinned(h.model, row, true);
    h.take('/api/v1/assistant/conversations/c1/model', 'PUT').resolve({
      model_pick: { launcher: 'claude', model: 'sonnet', pinned: true }
    });
    assert.equal(await pinP, true);
    assert.equal(ctrl.pickPinned, true, 'refresh error must not roll back a committed pin PUT');
    assert.equal(ctrl.error, '');
  }
});

test('R3 regressions: explicit pin selection, reactive locks, collapsed applyError, initial pinLoadError, stale-owner toast & request_failed i18n', async () => {
  const sampleChange = [{
    kind: 'default', id: 'assistant', name: 'Assistant',
    before: { provider: 'launcher.codex' }, after: { provider: 'launcher.claude' }
  }];
  const makeCatalog = (rev) => ({
    inheritance: {
      layout_version: 1,
      overrides_revision: rev,
      switch_all: true,
      counts: { total: 0, by_root: {}, plugins: 0 }
    }
  });

  // R2-P1-01: auto-selected first healthy launcher is NOT eligible until user explicitly picks it; unloaded sources rejected
  {
    const h = createHarness();
    const m = new ModelSwitchAllModel();
    assert.equal(await m.saveDirectionPin(h.model, 'd1', 'launcher.claude'), false, 'unloaded sources rejected');
    const srcP = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').resolve({
      balanced: false,
      background_opt_in: true,
      sources: [{ provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [] }]
    });
    await srcP;
    assert.equal(m.provider, 'launcher.claude');
    assert.equal(m.sourceExplicitlySelected, false);
    assert.equal(m.eligibleSelectedPinTarget(), null);
    assert.equal(m.canCreateDirectionPin(), false);
    assert.equal(await m.saveDirectionPin(h.model, 'd1', 'launcher.claude'), false);
    assert.equal(h.queue.filter((c) => c.method === 'PUT').length, 0);

    // Tapping the already-highlighted first source counts as explicit selection
    m.pickSource('launcher.claude');
    assert.equal(m.sourceExplicitlySelected, true);
    assert.equal(m.canCreateDirectionPin(), true);
  }

  // R2-P1-02: Verify @Trace on all lock/status fields in ModelSwitchAllModel.ets
  {
    const modelSrc = readFileSync(resolve(repoRoot, 'harmony/entry/src/main/ets/models/ModelSwitchAllModel.ets'), 'utf8');
    for (const field of [
      'busy', 'pinBusyId', 'sourceExplicitlySelected', 'applyError', 'undoError',
      'pinLoadError', 'previewRevision', 'inheritanceRevision'
    ]) {
      assert.match(modelSrc, new RegExp(`@Trace\\s+${field}:`), `${field} must be @Trace`);
    }
    assert.match(modelSrc, /@Trace\s+private\s+activeMutationKind:/, 'activeMutationKind must be @Trace');
  }

  // R2-P1-03 & R2-P2-01: collapsed Apply failure sets applyError & preserves receipt; stale-owner post-refresh returns false
  {
    const h = createHarness();
    const m = new ModelSwitchAllModel();
    const metaP = m.loadCatalogMeta(h.model);
    h.take('/api/v1/model-config', 'GET').resolve(makeCatalog('r1'));
    await metaP;
    const srcP = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').resolve({
      balanced: false, background_opt_in: true,
      sources: [{ provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [] }]
    });
    await srcP;

    // Seed an earlier committed receipt
    const p1 = m.runPreview(h.model, 'r1');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r1', changes: sampleChange, skipped: [], conversations: [] });
    await p1;
    const a1 = m.runApply(h.model, 'r1');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: false, applied: true, revision: 'r2', undo_receipt: 'rcpt-prev', changes: sampleChange, skipped: [], conversations: [] });
    await flushMicrotasks();
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({ pins: [], leads: [] });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    assert.equal(await a1, true);

    // Next Apply fails with 503 after close() -> applyError set, previous receipt preserved
    const p2 = m.runPreview(h.model, 'r2');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r2', changes: sampleChange, skipped: [], conversations: [] });
    await p2;
    const a2 = m.runApply(h.model, 'r2');
    m.close();
    h.take('/api/v1/model-config/switch-all', 'POST').reject(new HttpFailure(503, 'unavailable', false, false, 'Hub busy'));
    assert.equal(await a2, false);
    assert.equal(m.applyError, 'Hub busy');
    assert.equal(m.applied?.undoReceipt, 'rcpt-prev');

    // Stale-owner Apply completion after owner switch during refresh returns false (no toast in new owner)
    const p3 = m.runPreview(h.model, 'r2');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r2', changes: sampleChange, skipped: [], conversations: [] });
    await p3;
    const refreshGate = deferred();
    const a3 = m.runApply(h.model, 'r2', () => refreshGate.promise);
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: false, applied: true, revision: 'r3', undo_receipt: 'rcpt-stale', changes: sampleChange, skipped: [], conversations: [] });
    await flushMicrotasks();
    h.setManager('mgr-b');
    m.syncOwner(h.model);
    refreshGate.resolve();
    assert.equal(await a3, false, 'stale-owner Apply must return false so no success toast fires in new owner');
  }

  // R2-P1-04 & R2-P2-02: initial pinLoadError with 0 cached rows, retry recovers, and UI checks
  {
    const h = createHarness();
    const m = new ModelSwitchAllModel();
    const pFail = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').reject(new HttpFailure(503, 'unavailable'));
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    await pFail;
    assert.equal(m.directionLeadRows.length, 0);
    assert.equal(m.pinLoadError, 'request_failed');

    const pRetry = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [], leads: [{ direction_id: 'd1', title: 'Core', pinned: false }]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    await pRetry;
    assert.equal(m.pinLoadError, '');
    assert.equal(m.directionLeadRows.length, 1);

    const pageSrc = readFileSync(resolve(repoRoot, 'harmony/entry/src/main/ets/components/PhoneAgentSettingsPage.ets'), 'utf8');
    assert.ok(pageSrc.includes('settings.model_switch_all.apply_error_collapsed'));
    assert.ok(pageSrc.includes('settings.model_switch_all.retry_pins'));
    assert.ok(pageSrc.includes('settings.model_switch_all.include_tiers_balanced'));
    assert.ok(pageSrc.includes("code === 'request_failed' || code.startsWith('wave61_')"));
    assert.ok(pageSrc.includes('toastCenter.error(this.resolveSwitchAllMessage(this.switchAllModel.applyError))'));
    const pinErrIdx = pageSrc.indexOf('if (this.switchAllModel.pinLoadError)');
    const leadRowsIdx = pageSrc.indexOf('if (this.switchAllModel.directionLeadRows.length > 0)');
    assert.ok(pinErrIdx > 0 && leadRowsIdx > 0 && pinErrIdx < leadRowsIdx, 'pinLoadError must render outside directionLeadRows.length > 0');
  }
});

test('R4 regressions: owner-bound direction pins, immediate post-mutation pin reconciliation & strict model/effort validation', async () => {
  const makeSources = (sources) => ({ balanced: false, background_opt_in: true, sources });

  // R3-P1-01: stale row captured under Manager A cannot dispatch DELETE under Manager B
  {
    const h = createHarness({ manager: 'mgr-a' });
    const m = new ModelSwitchAllModel();
    const sP = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').resolve(makeSources([
      { provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [{ id: 'sonnet', name: 'Sonnet', efforts: ['low', 'high'] }] }
    ]));
    await sP;
    const pPinsA = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [{ direction_id: 'dir-D', provider: 'launcher.claude', model: 'sonnet' }],
      leads: [{ direction_id: 'dir-D', title: 'Dir D', pinned: true }]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    await pPinsA;
    const capturedRowA = m.directionLeadRows[0];
    assert.equal(capturedRowA.directionId, 'dir-D');

    // Switch to Manager B (empty leads) -> stale row DELETE blocked
    h.setManager('mgr-b');
    assert.equal(await m.clearDirectionPin(h.model, capturedRowA.directionId, capturedRowA.ownerGeneration), false);
    assert.equal(await m.clearDirectionPin(h.model, 'dir-D'), false);
    assert.equal(h.queue.filter((c) => c.method === 'DELETE').length, 0);

    // Even when Manager B ALSO has dir-D pinned, Manager A's captured ownerGeneration is rejected
    const pPinsB = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [{ direction_id: 'dir-D', provider: 'launcher.claude', model: 'sonnet' }],
      leads: [{ direction_id: 'dir-D', title: 'Dir D (B)', pinned: true }]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    await pPinsB;
    assert.notEqual(m.directionLeadRows[0].ownerGeneration, capturedRowA.ownerGeneration);
    assert.equal(await m.clearDirectionPin(h.model, capturedRowA.directionId, capturedRowA.ownerGeneration), false);
    assert.equal(h.queue.filter((c) => c.method === 'DELETE').length, 0);
  }

  // R3-P1-02 (all 5 table rows): PUT/DELETE commit -> GET 500 keeps post-commit state; failed PUT/DELETE keeps original; owner switch fences
  {
    const h = createHarness();
    const m = new ModelSwitchAllModel();
    const sP = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').resolve(makeSources([
      { provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [{ id: 'sonnet', name: 'Sonnet', efforts: ['low'] }] }
    ]));
    await sP;
    m.pickSource('launcher.claude');
    const pSeed = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [],
      leads: [{ direction_id: 'dir-1', title: 'Lead 1', pinned: false }]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    await pSeed;

    // PUT fails -> original unpinned snapshot retained
    const pPutFail = m.saveDirectionPin(h.model, 'dir-1', 'launcher.claude', 'sonnet');
    h.take('/api/v1/model-config/direction-pins/dir-1', 'PUT').reject(new HttpFailure(500, 'fail'));
    assert.equal(await pPutFail, false);
    assert.equal(m.directionLeadRows[0].pin, null);
    assert.equal(m.pinnedDirectionsCount, 0);

    // PUT succeeds -> GET 500 -> stays pinned!
    const pPutOk = m.saveDirectionPin(h.model, 'dir-1', 'launcher.claude', 'sonnet');
    h.take('/api/v1/model-config/direction-pins/dir-1', 'PUT').resolve({ direction_id: 'dir-1', provider: 'launcher.claude', model: 'sonnet' });
    await flushMicrotasks();
    h.take('/api/v1/model-config/direction-pins', 'GET').reject(new HttpFailure(500, 'down'));
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    assert.equal(await pPutOk, true);
    assert.equal(m.directionLeadRows[0].pin?.provider, 'launcher.claude');
    assert.equal(m.pinnedDirectionsCount, 1);
    assert.equal(m.pinLoadError, 'request_failed');

    // DELETE fails -> original pinned snapshot retained
    const pDelFail = m.clearDirectionPin(h.model, 'dir-1', m.directionLeadRows[0].ownerGeneration);
    h.take('/api/v1/model-config/direction-pins/dir-1', 'DELETE').reject(new HttpFailure(500, 'fail'));
    assert.equal(await pDelFail, false);
    assert.equal(m.directionLeadRows[0].pin?.provider, 'launcher.claude');
    assert.equal(m.pinnedDirectionsCount, 1);

    // DELETE succeeds -> GET 500 -> stays unpinned!
    const pDelOk = m.clearDirectionPin(h.model, 'dir-1', m.directionLeadRows[0].ownerGeneration);
    h.take('/api/v1/model-config/direction-pins/dir-1', 'DELETE').resolve({});
    await flushMicrotasks();
    h.take('/api/v1/model-config/direction-pins', 'GET').reject(new HttpFailure(500, 'down'));
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    assert.equal(await pDelOk, true);
    assert.equal(m.directionLeadRows[0].pin, null);
    assert.equal(m.pinnedDirectionsCount, 0);
    assert.equal(m.pinLoadError, 'request_failed');

    // Owner changes during post-PUT reconciliation GET -> previous owner snapshot not published, returns false
    const pPutSwitch = m.saveDirectionPin(h.model, 'dir-1', 'launcher.claude', 'sonnet');
    h.take('/api/v1/model-config/direction-pins/dir-1', 'PUT').resolve({ direction_id: 'dir-1', provider: 'launcher.claude', model: 'sonnet' });
    await flushMicrotasks();
    const staleGet = h.take('/api/v1/model-config/direction-pins', 'GET');
    const stalePickGet = h.take('/api/v1/model-config/conversation-picks', 'GET');
    h.setManager('mgr-new');
    m.syncOwner(h.model);
    staleGet.resolve({ pins: [{ direction_id: 'dir-1', provider: 'launcher.claude' }], leads: [{ direction_id: 'dir-1', title: 'Old', pinned: true }] });
    stalePickGet.resolve({ conversations: [], routines: [] });
    assert.equal(await pPutSwitch, false);
    assert.equal(m.directionLeadRows.length, 0);
    assert.equal(m.pinnedDirectionsCount, 0);
  }

  // R3-P2-01: unconditional model & effort validation
  {
    const h = createHarness();
    const m = new ModelSwitchAllModel();
    const sP = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').resolve(makeSources([
      { provider: 'launcher.empty', name: 'Empty', group: 'launcher', health: 'ok', models: [] },
      { provider: 'launcher.noeff', name: 'NoEff', group: 'launcher', health: 'ok', models: [{ id: 'm1', name: 'M1', efforts: [] }] }
    ]));
    await sP;

    m.pickSource('launcher.empty');
    assert.equal(await m.saveDirectionPin(h.model, 'd1', 'launcher.empty', 'unknown-model', 'high'), false);
    assert.equal(await m.saveDirectionPin(h.model, 'd1', 'launcher.empty', '', 'high'), false);

    m.pickSource('launcher.noeff');
    assert.equal(await m.saveDirectionPin(h.model, 'd1', 'launcher.noeff', 'm1', 'high'), false);
    assert.equal(h.queue.filter((c) => c.method === 'PUT').length, 0);
  }
});

test('R5 regressions: 404 pin snapshot preservation, stale GET fencing & pin-membership preview invalidation', async () => {
  const sampleChange = [{
    kind: 'default', id: 'assistant', name: 'Assistant',
    before: { provider: 'launcher.codex' }, after: { provider: 'launcher.claude' }
  }];
  const makeCatalog = (rev) => ({
    inheritance: {
      layout_version: 1,
      overrides_revision: rev,
      switch_all: true,
      counts: { total: 0, by_root: {}, plugins: 0 }
    }
  });
  const makeSources = (sources) => ({ balanced: false, background_opt_in: true, sources });

  // R4-P1-01: initial 404 silent; post-PUT & post-DELETE direction-pins GET 404 preserves committed state & sets pinLoadError
  {
    const h = createHarness();
    const m = new ModelSwitchAllModel();
    const sP = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').resolve(makeSources([
      { provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [{ id: 'sonnet', name: 'Sonnet', efforts: ['low'] }] }
    ]));
    await sP;
    m.pickSource('launcher.claude');

    // Initial capability discovery 404 stays silent (no error, null snapshot)
    const pInit404 = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').reject(new HttpFailure(404, 'not_found'));
    h.take('/api/v1/model-config/conversation-picks', 'GET').reject(new HttpFailure(404, 'not_found'));
    await pInit404;
    assert.equal(m.pins, null);
    assert.equal(m.picks, null);
    assert.equal(m.pinLoadError, '');
    assert.equal(m.directionLeadRows.length, 0);

    // Seed leads A (unpinned) and B (pinned) + one pinned conversation
    const pSeed = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [{ direction_id: 'dir-B', provider: 'launcher.claude', model: 'sonnet' }],
      leads: [
        { direction_id: 'dir-A', title: 'Lead A', pinned: false },
        { direction_id: 'dir-B', title: 'Lead B', pinned: true }
      ]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({
      conversations: [{ session_id: 'c1', machine_id: 'm1', title: 'Chat 1', current: { provider: 'launcher.claude' }, role: 'other', pinned: true }],
      routines: []
    });
    await pSeed;
    assert.equal(m.pinnedDirectionsCount, 1);
    assert.equal(m.pinnedConversationsCount, 1);

    // PUT dir-A succeeds -> direction-pins GET 404 -> keeps committed pin A, unaffected lead B & surfaces pinLoadError
    const pPut = m.saveDirectionPin(h.model, 'dir-A', 'launcher.claude', 'sonnet');
    h.take('/api/v1/model-config/direction-pins/dir-A', 'PUT').resolve({ direction_id: 'dir-A', provider: 'launcher.claude', model: 'sonnet' });
    await flushMicrotasks();
    h.take('/api/v1/model-config/direction-pins', 'GET').reject(new HttpFailure(404, 'not_found'));
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({
      conversations: [{ session_id: 'c1', machine_id: 'm1', title: 'Chat 1', current: { provider: 'launcher.claude' }, role: 'other', pinned: true }],
      routines: []
    });
    assert.equal(await pPut, true);
    assert.equal(m.directionLeadRows.length, 2);
    assert.equal(m.directionLeadRows[0].pin?.provider, 'launcher.claude');
    assert.equal(m.directionLeadRows[1].pin?.provider, 'launcher.claude');
    assert.equal(m.pinnedDirectionsCount, 2);
    assert.equal(m.pinLoadError, 'request_failed');

    // DELETE dir-A succeeds -> direction-pins GET 404 -> keeps unpinned A, pinned B & surfaces pinLoadError
    const pDel = m.clearDirectionPin(h.model, 'dir-A', m.directionLeadRows[0].ownerGeneration);
    h.take('/api/v1/model-config/direction-pins/dir-A', 'DELETE').resolve({});
    await flushMicrotasks();
    h.take('/api/v1/model-config/direction-pins', 'GET').reject(new HttpFailure(404, 'not_found'));
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({
      conversations: [{ session_id: 'c1', machine_id: 'm1', title: 'Chat 1', current: { provider: 'launcher.claude' }, role: 'other', pinned: true }],
      routines: []
    });
    assert.equal(await pDel, true);
    assert.equal(m.directionLeadRows.length, 2);
    assert.equal(m.directionLeadRows[0].pin, null);
    assert.equal(m.directionLeadRows[1].pin?.provider, 'launcher.claude');
    assert.equal(m.pinnedDirectionsCount, 1);
    assert.equal(m.pinLoadError, 'request_failed');

    // Stale conversation-picks 404 after snapshot established preserves previous picks & sets pinLoadError
    const pPick404 = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [{ direction_id: 'dir-B', provider: 'launcher.claude', model: 'sonnet' }],
      leads: [
        { direction_id: 'dir-A', title: 'Lead A', pinned: false },
        { direction_id: 'dir-B', title: 'Lead B', pinned: true }
      ]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').reject(new HttpFailure(404, 'not_found'));
    await pPick404;
    assert.equal(m.pinnedConversationsCount, 1);
    assert.equal(m.pinLoadError, 'request_failed');

    // Pre-mutation GET resolving after applyLocalDirectionPin must NOT clobber committed pin
    const pStaleGet = m.loadPinCounts(h.model);
    const staleDirReq = h.take('/api/v1/model-config/direction-pins', 'GET');
    const stalePickReq = h.take('/api/v1/model-config/conversation-picks', 'GET');
    const pNewPut = m.saveDirectionPin(h.model, 'dir-A', 'launcher.claude', 'sonnet');
    h.take('/api/v1/model-config/direction-pins/dir-A', 'PUT').resolve({ direction_id: 'dir-A', provider: 'launcher.claude', model: 'sonnet' });
    await flushMicrotasks();
    const postDirReq = h.take('/api/v1/model-config/direction-pins', 'GET');
    const postPickReq = h.take('/api/v1/model-config/conversation-picks', 'GET');
    // Stale pre-mutation GET returns dir-A unpinned AFTER local commit
    staleDirReq.resolve({
      pins: [{ direction_id: 'dir-B', provider: 'launcher.claude', model: 'sonnet' }],
      leads: [
        { direction_id: 'dir-A', title: 'Lead A', pinned: false },
        { direction_id: 'dir-B', title: 'Lead B', pinned: true }
      ]
    });
    stalePickReq.resolve({ conversations: [], routines: [] });
    await pStaleGet;
    assert.equal(m.directionLeadRows[0].pin?.provider, 'launcher.claude', 'stale pre-mutation GET must be fenced by pinGeneration');
    postDirReq.resolve({
      pins: [
        { direction_id: 'dir-A', provider: 'launcher.claude', model: 'sonnet' },
        { direction_id: 'dir-B', provider: 'launcher.claude', model: 'sonnet' }
      ],
      leads: [
        { direction_id: 'dir-A', title: 'Lead A', pinned: true },
        { direction_id: 'dir-B', title: 'Lead B', pinned: true }
      ]
    });
    postPickReq.resolve({ conversations: [], routines: [] });
    assert.equal(await pNewPut, true);
    assert.equal(m.pinnedDirectionsCount, 2);
  }

  // R4-P1-02: pin membership refresh fences completed & in-flight previews; equal count A->B invalidates; identical keeps valid
  {
    const h = createHarness();
    const m = new ModelSwitchAllModel();
    const metaP = m.loadCatalogMeta(h.model);
    h.take('/api/v1/model-config', 'GET').resolve(makeCatalog('r1'));
    await metaP;
    const sP = m.loadSources(h.model, true);
    h.take('/api/v1/model-config/switch-sources', 'GET').resolve(makeSources([
      { provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [] }
    ]));
    await sP;

    const pSeed = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [{ direction_id: 'dir-A', provider: 'launcher.claude' }],
      leads: [
        { direction_id: 'dir-A', title: 'A', pinned: true },
        { direction_id: 'dir-B', title: 'B', pinned: false }
      ]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    await pSeed;

    // Preview while dir-A pinned
    const p1 = m.runPreview(h.model, 'r1');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r1', changes: sampleChange, skipped: [], conversations: [] });
    await p1;
    assert.equal(m.canApply(), true);

    // Identical pin snapshot refresh keeps preview valid
    const pSame = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [{ direction_id: 'dir-A', provider: 'launcher.claude' }],
      leads: [
        { direction_id: 'dir-A', title: 'A', pinned: true },
        { direction_id: 'dir-B', title: 'B', pinned: false }
      ]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    await pSame;
    assert.ok(m.preview !== null, 'identical pin refresh must keep preview valid');
    assert.equal(m.canApply(), true);

    // Equal count (1 -> 1) but different identity (dir-A -> dir-B) invalidates preview
    const pSwap = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [{ direction_id: 'dir-B', provider: 'launcher.claude' }],
      leads: [
        { direction_id: 'dir-A', title: 'A', pinned: false },
        { direction_id: 'dir-B', title: 'B', pinned: true }
      ]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    await pSwap;
    assert.equal(m.preview, null, 'equal-count A->B pin swap must invalidate preview');
    assert.equal(m.canApply(), false);

    // Re-preview while dir-B pinned -> remote unpin invalidates completed preview
    const p2 = m.runPreview(h.model, 'r1');
    h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r1', changes: sampleChange, skipped: [], conversations: [] });
    await p2;
    assert.equal(m.canApply(), true);
    const pUnpinRefresh = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [],
      leads: [
        { direction_id: 'dir-A', title: 'A', pinned: false },
        { direction_id: 'dir-B', title: 'B', pinned: false }
      ]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({ conversations: [], routines: [] });
    await pUnpinRefresh;
    assert.equal(m.preview, null, 'remote unpin refresh must invalidate completed preview');
    assert.equal(m.canApply(), false);

    // In-flight preview discarded when pin refresh changes conversation pin membership
    const pInFlight = m.runPreview(h.model, 'r1');
    const prevReq = h.take('/api/v1/model-config/switch-all', 'POST');
    const pConvPin = m.loadPinCounts(h.model);
    h.take('/api/v1/model-config/direction-pins', 'GET').resolve({
      pins: [],
      leads: [
        { direction_id: 'dir-A', title: 'A', pinned: false },
        { direction_id: 'dir-B', title: 'B', pinned: false }
      ]
    });
    h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({
      conversations: [{ session_id: 'c9', machine_id: 'm1', title: 'Chat 9', current: { provider: 'launcher.claude' }, role: 'other', pinned: true }],
      routines: []
    });
    await pConvPin;
    prevReq.resolve({ dry_run: true, applied: false, revision: 'r1', changes: sampleChange, skipped: [], conversations: [] });
    assert.equal(await pInFlight, false, 'in-flight preview must be discarded when pin membership changes');
    assert.equal(m.preview, null);
    assert.equal(m.canApply(), false);
  }
});

test('R6 regression: composite (machineId, sessionId) identity in countPinnedTargets and preview invalidation', async () => {
  const sampleChange = [{
    kind: 'default', id: 'assistant', name: 'Assistant',
    before: { provider: 'launcher.codex' }, after: { provider: 'launcher.claude' }
  }];
  const makeCatalog = (rev) => ({
    inheritance: {
      layout_version: 1,
      overrides_revision: rev,
      switch_all: true,
      counts: { total: 0, by_root: {}, plugins: 0 }
    }
  });
  const makeSources = (sources) => ({ balanced: false, background_opt_in: true, sources });

  const pins = { pins: [], leads: [], hasLeadsField: true };
  const picks = {
    conversations: [
      { sessionId: 'shared-s1', machineId: 'm1', title: 'M1', current: { provider: 'launcher.claude' }, role: 'other', source: 'user', pickedAt: '', launcherChange: false, otherEngine: false, pinned: true },
      { sessionId: 'shared-s1', machineId: 'm2', title: 'M2', current: { provider: 'launcher.claude' }, role: 'other', source: 'user', pickedAt: '', launcherChange: false, otherEngine: false, pinned: true },
      { sessionId: 'shared-s1', machineId: 'm1', title: 'M1 dup', current: { provider: 'launcher.claude' }, role: 'other', source: 'user', pickedAt: '', launcherChange: false, otherEngine: false, pinned: true }
    ],
    routines: []
  };
  assert.deepEqual(switchAll.countPinnedTargets(pins, picks), { directions: 0, conversations: 2 });

  const h = createHarness();
  const m = new ModelSwitchAllModel();
  const metaP = m.loadCatalogMeta(h.model);
  h.take('/api/v1/model-config', 'GET').resolve(makeCatalog('r1'));
  await metaP;
  const sP = m.loadSources(h.model, true);
  h.take('/api/v1/model-config/switch-sources', 'GET').resolve(makeSources([
    { provider: 'launcher.claude', name: 'Claude', group: 'launcher', health: 'ok', models: [] }
  ]));
  await sP;

  // Two machines sharing session_id count as 2 pinned conversations (duplicate on m1 ignored)
  const pTwo = m.loadPinCounts(h.model);
  h.take('/api/v1/model-config/direction-pins', 'GET').resolve({ pins: [], leads: [] });
  h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({
    conversations: [
      { session_id: 'shared-s1', machine_id: 'm1', title: 'M1', current: { provider: 'launcher.claude' }, role: 'other', pinned: true },
      { session_id: 'shared-s1', machine_id: 'm2', title: 'M2', current: { provider: 'launcher.claude' }, role: 'other', pinned: true },
      { session_id: 'shared-s1', machine_id: 'm1', title: 'M1 dup', current: { provider: 'launcher.claude' }, role: 'other', pinned: true }
    ],
    routines: []
  });
  await pTwo;
  assert.equal(m.pinnedConversationsCount, 2);

  // Seed (m1, shared-s1), run preview, then swap to (m2, shared-s1) -> same sessionId & count 1, different machineId -> preview invalidated
  const pOne = m.loadPinCounts(h.model);
  h.take('/api/v1/model-config/direction-pins', 'GET').resolve({ pins: [], leads: [] });
  h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({
    conversations: [
      { session_id: 'shared-s1', machine_id: 'm1', title: 'M1', current: { provider: 'launcher.claude' }, role: 'other', pinned: true }
    ],
    routines: []
  });
  await pOne;
  assert.equal(m.pinnedConversationsCount, 1);

  const pPrev = m.runPreview(h.model, 'r1');
  h.take('/api/v1/model-config/switch-all', 'POST').resolve({ dry_run: true, applied: false, revision: 'r1', changes: sampleChange, skipped: [], conversations: [] });
  await pPrev;
  assert.equal(m.canApply(), true);

  const pSwap = m.loadPinCounts(h.model);
  h.take('/api/v1/model-config/direction-pins', 'GET').resolve({ pins: [], leads: [] });
  h.take('/api/v1/model-config/conversation-picks', 'GET').resolve({
    conversations: [
      { session_id: 'shared-s1', machine_id: 'm2', title: 'M2', current: { provider: 'launcher.claude' }, role: 'other', pinned: true }
    ],
    routines: []
  });
  await pSwap;
  assert.equal(m.pinnedConversationsCount, 1);
  assert.equal(m.preview, null, 'cross-machine same-sessionId pin swap must invalidate preview');
  assert.equal(m.canApply(), false);
});
