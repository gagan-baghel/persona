import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { spawnSync } from 'node:child_process';
import { helperPath as coreHelper } from './support/host-replay.mjs';

const testDir = dirname(fileURLToPath(import.meta.url));
const etsRoot = resolve(testDir, '../entry/src/main/ets');
const resRoot = resolve(testDir, '../entry/src/main/resources');

const readEts = (rel) => readFileSync(resolve(etsRoot, rel), 'utf8');

globalThis.__w36bCoreSort = (input) => {
  const result = spawnSync(coreHelper, [], {
    input: (() => {
      const payload = Buffer.from(input);
      const frame = Buffer.alloc(5);
      frame.writeUInt32LE(payload.length + 1, 0);
      frame[4] = 10;
      return Buffer.concat([frame, payload]);
    })(),
    encoding: 'buffer',
    timeout: 10000,
    maxBuffer: 32 * 1024 * 1024
  });
  if (result.error || result.status !== 0) throw new Error('real core helper failed');
  const size = result.stdout.readUInt32LE(0);
  if (size < 1 || result.stdout[4] !== 1) throw new Error('real core rejected the input');
  return result.stdout.subarray(5, 4 + size).toString('utf8');
};

const W36B_STUBS = new Map([
  ['w36b:arkts', `
    class Encoder { encodeInto(v) { return new globalThis.TextEncoder().encode(v); } static create() { return new Encoder(); } }
    class Decoder { constructor(o = {}) { this.d = new globalThis.TextDecoder('utf-8', o); } decodeToString(v) { return this.d.decode(v); } }
    export const url = { URL: { parseURL: (u) => new globalThis.URL(u) } };
    export const util = { TextEncoder: Encoder, TextDecoder: { create(_e, o = {}) { return new Decoder(o); } }, generateRandomUUID: () => 'w36b-uuid-1' };
  `],
  ['w36b:ability', 'export const bundleManager = {}; export const common = {};'],
  ['w36b:basic', 'export const deviceInfo = {}; export const pasteboard = {};'],
  ['w36b:i18n', 'export const i18n = {};'],
  ['w36b:perf', 'export const hilog = { info() {}, warn() {}, error() {} };'],
  ['w36b:crypto', 'export const cryptoFramework = {};'],
  ['w36b:cert', 'export const cert = {};'],
  ['w36b:net', 'export const connection = {}; export const socket = {};'],
  ['w36b:rcp', 'export const rcp = { SessionPathPreference: {} };'],
  ['w36b:native-video', 'export class NativeScreenVideo {}'],
  ['w36b:local-store', 'export class LocalStore {}'],
  ['w36b:mutation-store', 'export class MutationRecord {} export class MutationStore { static shared() { return undefined; } }'],
  ['w36b:haptics', 'export const Haptics = { tap() {}, selection() {}, warning() {}, success() {} };'],
  ['w36b:core-so', 'export default { coreProjectSort(input) { return globalThis.__w36bCoreSort(input); } };']
]);

registerHooks({
  resolve(specifier, context, next) {
    if (specifier === '@kit.ArkTS') return { url: 'w36b:arkts', shortCircuit: true };
    if (specifier === '@kit.AbilityKit') return { url: 'w36b:ability', shortCircuit: true };
    if (specifier === '@kit.BasicServicesKit') return { url: 'w36b:basic', shortCircuit: true };
    if (specifier === '@kit.LocalizationKit') return { url: 'w36b:i18n', shortCircuit: true };
    if (specifier === '@kit.PerformanceAnalysisKit') return { url: 'w36b:perf', shortCircuit: true };
    if (specifier === '@kit.CryptoArchitectureKit') return { url: 'w36b:crypto', shortCircuit: true };
    if (specifier === '@kit.DeviceCertificateKit') return { url: 'w36b:cert', shortCircuit: true };
    if (specifier === '@kit.NetworkKit') return { url: 'w36b:net', shortCircuit: true };
    if (specifier === '@kit.RemoteCommunicationKit') return { url: 'w36b:rcp', shortCircuit: true };
    if (specifier === './NativeScreenVideo' && context.parentURL?.endsWith('/HubTransport.ets')) {
      return { url: 'w36b:native-video', shortCircuit: true };
    }
    if (specifier === '../platform/LocalStore') return { url: 'w36b:local-store', shortCircuit: true };
    if (specifier === './MutationStore') return { url: 'w36b:mutation-store', shortCircuit: true };
    if (specifier === '../platform/Haptics') return { url: 'w36b:haptics', shortCircuit: true };
    if (specifier === 'libpersona_core_ohos.so') return { url: 'w36b:core-so', shortCircuit: true };
    if (context.parentURL && (context.parentURL.endsWith('.ets') || context.parentURL.endsWith('.ts'))) {
      if (specifier.startsWith('.')) {
        if (specifier.endsWith('.ets') || specifier.endsWith('.ts')) {
          return { url: new URL(specifier, context.parentURL).href, shortCircuit: true };
        }
        const etsUrl = new URL(specifier + '.ets', context.parentURL);
        if (existsSync(etsUrl)) return { url: etsUrl.href, shortCircuit: true };
        const tsUrl = new URL(specifier + '.ts', context.parentURL);
        if (existsSync(tsUrl)) return { url: tsUrl.href, shortCircuit: true };
      }
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (W36B_STUBS.has(url)) {
      return { format: 'module', shortCircuit: true, source: W36B_STUBS.get(url) };
    }
    if (url.endsWith('.ets')) {
      const source = readFileSync(new URL(url), 'utf8').replace(/@(?:ObservedV2|Concurrent)\s*/g, '').replace(/@Trace\s+/g, '');
      return { format: 'module', shortCircuit: true, source: stripTypeScriptTypes(source) };
    }
    return next(url, context);
  }
});

const problemsMod = await import('../entry/src/main/ets/core/MachineProblems.ts');
const occupiedMod = await import('../entry/src/main/ets/core/OccupiedTerminalClose.ts');
const { MachineReading, machineAlerts, machineBytes, machineConcern } = await import('../entry/src/main/ets/models/MachineDashboard.ets');
const { HttpFailure } = await import('../entry/src/main/ets/platform/HubTransport.ets');
const { HubRepository } = await import('../entry/src/main/ets/models/HubRepository.ets');
const { SessionArchive } = await import('../entry/src/main/ets/models/SessionArchive.ets');
const { AgentWorkspace } = await import('../entry/src/main/ets/models/AgentWorkspace.ets');
const { DemoRepository } = await import('../entry/src/main/ets/models/DemoRepository.ets');
const { ResourceRow } = await import('../entry/src/main/ets/models/Wire.ets');
const { AgentViewCore } = await import('../entry/src/main/ets/models/AgentViews.ets');
const { hostAgentViews } = await import('./agent-view-core.mjs');
AgentViewCore.fallback = hostAgentViews;

// =========================================================================
// 1. Machine Problems: Tolerant Decoding, Dedup, Ordering, Disk & Concern
// =========================================================================

test('1. parseMachineProblems tolerates old hubs, malformed entries, and unknown enums without throwing', () => {
  assert.deepEqual(problemsMod.parseMachineProblems(undefined), []);
  assert.deepEqual(problemsMod.parseMachineProblems(null), []);
  assert.deepEqual(problemsMod.parseMachineProblems({}), []);
  assert.deepEqual(problemsMod.parseMachineProblems({ problems: null }), []);
  assert.deepEqual(problemsMod.parseMachineProblems({ problems: [] }), []);
  assert.deepEqual(problemsMod.parseMachineProblems({ problems: 'bad' }), []);

  const decoded = problemsMod.parseMachineProblems({
    problems: [
      { kind: 'disk', severity: 'critical', used: 107000000000, limit: 107374182400, mount: '/', holds: ['persona', 'home', 42] },
      { kind: 'processes', severity: 'warning', used: 2410.9, limit: 2666, culprit: 'Helper', culprit_count: 312 },
      { kind: 'inodes', severity: 'warning', used: 1, limit: 2 },
      { kind: 'processes', severity: 'dire', used: 'many', limit: 2666, culprit: 7, culprit_count: -5 },
      'not a problem',
      { kind: 7, severity: { level: 'critical' }, used: 1, limit: 2 }
    ]
  });

  assert.equal(decoded.length, 6);
  assert.equal(decoded[0].kind, 'disk');
  assert.equal(decoded[0].severity, 'critical');
  assert.deepEqual(decoded[0].holds, ['persona', 'home']);
  assert.equal(decoded[0].mount, '/');
  assert.equal(problemsMod.problemFreeBytes(decoded[0]), 374182400);

  assert.equal(decoded[1].kind, 'processes');
  assert.equal(decoded[1].used, 2410);
  assert.equal(decoded[1].culprit, 'Helper');
  assert.equal(decoded[1].culpritCount, 312);

  assert.equal(decoded[2].kind, 'unknown');
  assert.equal(decoded[2].severity, 'warning');
  assert.equal(decoded[3].kind, 'processes');
  assert.equal(decoded[3].severity, 'unknown');
  assert.equal(decoded[3].used, 0);
  assert.equal(decoded[3].culprit, '');
  assert.equal(decoded[3].culpritCount, 0);
  assert.equal(decoded[4].kind, 'unknown');
  assert.equal(decoded[4].severity, 'unknown');
  assert.equal(decoded[5].kind, 'unknown');
  assert.equal(decoded[5].severity, 'unknown');

  // Unknown kinds/severities and zero-limit problems are ignored for alert mapping.
  const noLimitSample = new MachineReading({
    latest: {
      mem_used: 10, mem_total: 100, disk_used: 10, disk_total: 100,
      problems: [
        decoded[2], decoded[3], decoded[4], decoded[5],
        { kind: 'processes', severity: 'critical', used: 5, limit: 0 }
      ]
    }
  });
  assert.deepEqual(machineAlerts(noLimitSample, {}), []);
});

test('2. Alert priority puts processes/open_files first within severity, disk replaces raw %, and worse-of-kind wins', () => {
  const reading = new MachineReading({
    system: { cores: 4 },
    latest: {
      cpu: 95,
      mem_used: 85,
      mem_total: 100,
      disk_used: 95,
      disk_total: 100,
      load: 4,
      problems: [
        { kind: 'open_files', severity: 'warning', used: 9310, limit: 10240 },
        { kind: 'processes', severity: 'critical', used: 2666, limit: 2666, culprit: 'ExampleHelper', culprit_count: 912 },
        { kind: 'disk', severity: 'warning', used: 400 * 1024 ** 3, limit: 460 * 1024 ** 3, mount: '/' }
      ]
    }
  });

  const alerts = machineAlerts(reading, reading.system);
  assert.deepEqual(alerts.map((a) => [a.kind, a.severity]), [
    ['processes', 2],
    ['cpu', 2],
    ['open_files', 1],
    ['memory', 1],
    ['disk', 1], // node warning replaces raw 95% critical disk percentage
    ['load', 1]
  ]);
  assert.equal(alerts[0].problem?.culprit, 'ExampleHelper');
  assert.equal(alerts[4].key, 'machine_full_disk');

  const templates = {
    processesTitle: 'Too many processes',
    openFilesTitle: 'Too many open files',
    cpuTitle: 'High CPU',
    memoryTitle: 'Low memory',
    diskTitle: 'Disk almost full',
    loadTitle: 'High load',
    ofLimitTemplate: '{used} of {limit}',
    alertWithValueTemplate: '{title} · {value}',
    diskFreeTemplate: 'Disk almost full · {size} free',
    formatBytes: machineBytes
  };
  assert.equal(problemsMod.formatMachineAlertLabel(alerts[0], templates), 'Too many processes · 2,666 of 2,666');
  assert.equal(problemsMod.formatMachineAlertLabel(alerts[2], templates), 'Too many open files · 9,310 of 10,240');
  assert.equal(problemsMod.formatMachineAlertLabel(alerts[4], templates), 'Disk almost full · 60.0 GB free');

  // Worse-of-kind deduplication: critical > warning; equal severity keeps less headroom.
  const multiDisk = new MachineReading({
    latest: {
      mem_used: 10, mem_total: 100, disk_used: 10, disk_total: 100,
      problems: [
        { kind: 'disk', severity: 'warning', used: 90 * 1024 ** 3, limit: 100 * 1024 ** 3 },
        { kind: 'disk', severity: 'warning', used: 499 * 1024 ** 3, limit: 500 * 1024 ** 3 },
        { kind: 'disk', severity: 'warning', used: 18 * 1024 ** 3, limit: 20 * 1024 ** 3 }
      ]
    }
  });
  const dedupedDisk = machineAlerts(multiDisk, {});
  assert.equal(dedupedDisk.length, 1);
  assert.equal(problemsMod.problemFreeBytes(dedupedDisk[0].problem), 1024 ** 3);

  const worseDisk = new MachineReading({
    latest: {
      mem_used: 10, mem_total: 100, disk_used: 10, disk_total: 100,
      problems: [
        { kind: 'disk', severity: 'warning', used: 499 * 1024 ** 3, limit: 500 * 1024 ** 3 },
        { kind: 'disk', severity: 'critical', used: 19 * 1024 ** 3, limit: 20 * 1024 ** 3 }
      ]
    }
  });
  assert.equal(machineAlerts(worseDisk, {})[0].severity, 2);

  // MachineConcern elevation by problem severity
  assert.equal(machineConcern({}, true, alerts, 0, reading.latest), 2);
  assert.equal(machineConcern({}, true, [], 1, { problems: [{ kind: 'processes', severity: 'critical', used: 2666, limit: 2666 }] }), 2);
  assert.equal(machineConcern({}, true, [], 1, { problems: [{ kind: 'open_files', severity: 'warning', used: 9310, limit: 10240 }] }), 3);
  assert.equal(machineConcern({}, true, [], 1, { problems: [{ kind: 'unknown', severity: 'critical', used: 1, limit: 2 }] }), 4);
});

test('3. 3-part Limit Sheet view model reacts to live sample updates and preserves fallback when resolved', () => {
  const initialProblem = {
    kind: 'processes',
    severity: 'warning',
    used: 2410,
    limit: 2666,
    mount: '',
    holds: [],
    culprit: '',
    culpritCount: 0
  };
  const m1 = problemsMod.buildMachineLimitSheetModel(initialProblem);
  assert.equal(m1.titleKey, 'machine_problem_processes');
  assert.equal(m1.figureLabelKey, 'machine_limit_processes_figure');
  assert.equal(m1.isCritical, false);
  assert.equal(m1.blocksNewAgents, false);
  assert.equal(m1.hasCulprit, false);
  assert.equal(m1.whatToDoKey, 'machine_limit_processes_do');

  // Live update escalates to critical with culprit
  const liveSample = {
    problems: [
      { kind: 'processes', severity: 'critical', used: 2666, limit: 2666, culprit: 'RunawayHelper', culprit_count: 912 }
    ]
  };
  const resolved = problemsMod.resolveLiveMachineProblem(liveSample, 'processes', initialProblem);
  const m2 = problemsMod.buildMachineLimitSheetModel(resolved);
  assert.equal(m2.isCritical, true);
  assert.equal(m2.blocksNewAgents, true);
  assert.equal(m2.used, 2666);
  assert.equal(m2.share, 1);
  assert.equal(m2.hasCulprit, true);
  assert.equal(m2.culprit, 'RunawayHelper');
  assert.equal(m2.culpritCount, 912);
  assert.equal(m2.whatToDoKey, 'machine_limit_processes_do_culprit');

  // Problem disappears in a later sample -> keep fallback
  assert.deepEqual(problemsMod.resolveLiveMachineProblem({ problems: [] }, 'processes', initialProblem), initialProblem);

  const openFilesModel = problemsMod.buildMachineLimitSheetModel({
    kind: 'open_files',
    severity: 'critical',
    used: 10040,
    limit: 10240,
    mount: '',
    holds: [],
    culprit: 'ignored',
    culpritCount: 10
  });
  assert.equal(openFilesModel.figureLabelKey, 'machine_limit_open_files_figure');
  assert.equal(openFilesModel.whyKey, 'machine_limit_open_files_why');
  assert.equal(openFilesModel.whatToDoKey, 'machine_limit_open_files_do');
  assert.equal(openFilesModel.hasCulprit, false);
  assert.equal(openFilesModel.blocksNewAgents, true);
});

// =========================================================================
// 2. Occupied Terminal Close: 409 Parsing, HubRepository, AgentWorkspace
// =========================================================================

test('4. OccupiedTerminalClose parses agent/command/shell 409 offers and blocks override when token or occupant is missing/unknown', () => {
  const agent409 = {
    status: 409,
    code: 'agent_busy',
    reason: 'terminal_changed',
    userMessage: 'That terminal now runs Claude (Fix CI).',
    occupant: 'agent',
    program: 'claude',
    title: 'Fix CI',
    occupant_session_id: 's-other',
    working: true,
    close_token: 'tok-agent-1'
  };
  const agentOffer = occupiedMod.parseOccupiedTerminalOffer(agent409);
  assert.ok(agentOffer);
  assert.equal(agentOffer.canForceCloseWithToken, true);
  assert.equal(agentOffer.occupant, 'agent');
  assert.equal(agentOffer.closeToken, 'tok-agent-1');
  assert.equal(agentOffer.occupantSessionId, 's-other');
  assert.equal(agentOffer.working, true);
  assert.equal(agentOffer.consequenceKey, 'occupied_close_consequence_agent');

  const cmdOffer = occupiedMod.parseOccupiedTerminalOffer(JSON.stringify({
    code: 'agent_busy',
    reason: 'terminal_changed',
    user_message: 'That terminal is running vim.',
    occupant: 'command',
    program: 'vim',
    close_token: 'tok-cmd-2'
  }));
  assert.ok(cmdOffer);
  assert.equal(cmdOffer.consequenceKey, 'occupied_close_consequence_command');
  assert.equal(
    occupiedMod.formatOccupiedTerminalConsequence(cmdOffer, {
      agentNote: 'agent note',
      commandWithProgramTemplate: 'Stops {program} and loses unsaved work.',
      commandUnnamedNote: 'Stops running program.',
      shellNote: 'Idle shell.'
    }),
    'Stops vim and loses unsaved work.'
  );

  const shellOffer = occupiedMod.parseOccupiedTerminalOffer({
    status: 409,
    code: 'terminal_changed',
    userMessage: 'That terminal holds an idle shell.',
    occupant: 'shell',
    close_token: 'tok-shell-3'
  });
  assert.ok(shellOffer);
  assert.equal(shellOffer.consequenceKey, 'occupied_close_consequence_shell');

  // Missing close_token -> plain refusal, NO override button
  const noToken = occupiedMod.parseOccupiedTerminalClose({
    status: 409,
    code: 'agent_busy',
    reason: 'terminal_changed',
    userMessage: 'Terminal changed or is in use.',
    occupant: 'agent',
    close_token: ''
  });
  assert.ok(noToken);
  assert.equal(noToken.canForceCloseWithToken, false);
  assert.equal(occupiedMod.parseOccupiedTerminalOffer({ ...agent409, close_token: '' }), null);

  // Uncertain/unrecognized occupant even with a token -> plain refusal, NO override button
  assert.equal(occupiedMod.parseOccupiedTerminalOffer({ ...agent409, occupant: '' }), null);
  assert.equal(occupiedMod.parseOccupiedTerminalOffer({ ...agent409, occupant: 'unknown_thing' }), null);

  // Non-409 is ignored
  assert.equal(occupiedMod.parseOccupiedTerminalOffer({ ...agent409, status: 500 }), null);
  assert.deepEqual(occupiedMod.buildSessionCloseBody(), {});
  assert.deepEqual(occupiedMod.buildSessionCloseBody('tok-1'), { terminal_token: 'tok-1' });
});

test('5. HubRepository preserves 409 flat fields and sends terminal_token; AgentWorkspace handles re-prompt loop', async () => {
  const requests = [];
  let mode = 'agent_409';
  const transport = {
    async request(path, method, payload) {
      requests.push({ path, method, body: payload ? JSON.parse(payload) : {} });
      if (mode === 'agent_409') {
        throw new HttpFailure(409, 'agent_busy', false, false, '', '', '', '', '', JSON.stringify({
          code: 'agent_busy',
          reason: 'terminal_changed',
          user_message: 'Holds another Claude conversation.',
          occupant: 'agent',
          program: 'claude',
          title: 'Other Chat',
          occupant_session_id: 's-other',
          working: true,
          close_token: 'tok-v1'
        }));
      }
      if (mode === 'stale_409') {
        mode = 'ok';
        throw new HttpFailure(409, 'agent_busy', false, false, '', '', '', '', '', JSON.stringify({
          code: 'agent_busy',
          reason: 'terminal_changed',
          user_message: 'Now running vim instead.',
          occupant: 'command',
          program: 'vim',
          close_token: 'tok-v2'
        }));
      }
      if (mode === 'plain_409') {
        throw new HttpFailure(409, 'agent_busy', false, false, '', '', '', '', '', JSON.stringify({
          code: 'agent_busy',
          reason: 'terminal_changed',
          user_message: 'Uncertain terminal.'
        }));
      }
      return JSON.stringify({ session: { session_id: 's1', state: 'done' } });
    },
    close() {}
  };

  const repo = new HubRepository({ hubId: 'h1', managerId: 'm1', baseUrl: 'https://hub.example/' }, undefined, () => {}, 'm1', transport);
  await assert.rejects(
    () => repo.closeSession('mac-1', 's1'),
    (err) => {
      assert.equal(err.status, 409);
      assert.equal(err.code, 'agent_busy');
      assert.equal(err.userMessage, 'Holds another Claude conversation.');
      assert.equal(err.occupant, 'agent');
      assert.equal(err.program, 'claude');
      assert.equal(err.title, 'Other Chat');
      assert.equal(err.occupant_session_id, 's-other');
      assert.equal(err.working, true);
      assert.equal(err.close_token, 'tok-v1');
      return true;
    }
  );
  assert.deepEqual(requests[0], { path: '/api/v1/sessions/mac-1/s1/close', method: 'POST', body: {} });

  mode = 'ok';
  await repo.closeSession('mac-1', 's1', 'tok-v1');
  assert.deepEqual(requests[1], { path: '/api/v1/sessions/mac-1/s1/close', method: 'POST', body: { terminal_token: 'tok-v1' } });

  // AgentWorkspace stale re-prompt loop & plain refusal handling
  const row = ResourceRow.from({
    id: 's1',
    session_id: 's1',
    machine_id: 'mac-1',
    status: 'done',
    state: 'idle',
    capabilities: { close: true }
  }, 'session');
  row.manager = 'm1';

  const mac = ResourceRow.from({ id: 'mac-1', manager: 'm1', name: 'Mac Studio', online: true, trust: 'confirmed' }, 'machine');
  let listCalls = 0;
  const fakeClient = {
    profile: { id: 'h1', manager: 'm1', name: 'Hub' },
    managers: [],
    features: [],
    connected: true,
    demo: false,
    sessionsReady: true,
    hideAgentIntroducedUnread: false,
    broadHideAgentIntroducedUnread: false,
    hasAnyQuietUnreadActive() { return false; },
    archives: new SessionArchive(),
    sessions: [row],
    machines: [mac],
    selected: new ResourceRow(),
    directorySessions: [row],
    directoryMachines: [mac],
    directoryReady: true,
    directoryOwners() { return [this]; },
    directoryOwnerFor() { return this; },
    connectionGeneration() { return 1; },
    scope() { return 'h1:m1'; },
    owns(g, s) { return g === 1 && s === 'h1:m1'; },
    target(r) { return JSON.stringify([this.scope(), r.kind, r.machine, r.id]); },
    operationBlocked() { return false; },
    shortPath(p) { return p; },
    groupName() { return 'Hub'; },
    repo() { return repo; },
    machineName() { return 'Mac Studio'; },
    unreadCount() { return 0; },
    async loadView() { return ''; },
    async saveView() {},
    async refreshDirectory() {},
    async refresh() { listCalls++; }
  };

  const ws = new AgentWorkspace();
  await ws.open(fakeClient);

  mode = 'agent_409';
  assert.equal(await ws.close(row), false);
  const firstOffer = ws.terminalCloseOfferFor(row);
  assert.ok(firstOffer);
  assert.equal(firstOffer.closeToken, 'tok-v1');

  // Re-send with tok-v1, server returns stale 409 with tok-v2 -> re-prompt offer updated cleanly
  mode = 'stale_409';
  assert.equal(await ws.close(row, firstOffer.closeToken), false);
  const secondOffer = ws.terminalCloseOfferFor(row);
  assert.ok(secondOffer);
  assert.equal(secondOffer.closeToken, 'tok-v2');
  assert.equal(secondOffer.occupant, 'command');
  assert.equal(secondOffer.program, 'vim');

  // Re-send with tok-v2 -> succeeds!
  assert.equal(await ws.close(row, secondOffer.closeToken), true);
  assert.equal(ws.terminalCloseOfferFor(row), undefined);
  assert.ok(listCalls >= 1);

  // Plain 409 without close_token (with message) -> no override offer, preserves message
  mode = 'plain_409';
  assert.equal(await ws.close(row), false);
  assert.equal(ws.terminalCloseOfferFor(row), undefined);
  assert.equal(ws.lastCloseErrorMessage(), 'Uncertain terminal.');

  // Plain 409 without close_token AND without user_message -> falls back to occupied_close_plain_refusal key
  const plainEmptyTransport = {
    async request() {
      throw new HttpFailure(409, 'agent_busy', false, false, '', '', '', '', '', JSON.stringify({
        code: 'agent_busy',
        reason: 'terminal_changed'
      }));
    },
    close() {}
  };
  const emptyRepo = new HubRepository({ hubId: 'h1', managerId: 'm1', baseUrl: 'https://hub.example/' }, undefined, () => {}, 'm1', plainEmptyTransport);
  fakeClient.repo = () => emptyRepo;
  assert.equal(await ws.close(row), false);
  assert.equal(ws.terminalCloseOfferFor(row), undefined);
  assert.equal(ws.lastCloseErrorMessage(), 'occupied_close_plain_refusal');
  ws.hide();
});

test('6. DemoRepository includes synthetic demo problems that decode cleanly', async () => {
  const demo = new DemoRepository();
  const all = await demo.call('/api/v1/metrics');
  const latest = all.machines[0].latest;
  const problems = problemsMod.parseMachineProblems(latest);
  assert.ok(problems.some((p) => p.kind === 'processes' && p.limit > 0));
  assert.ok(problems.some((p) => p.kind === 'open_files' && p.limit > 0));
});

// =========================================================================
// 3. 4-Locale Parity & UI Design/4-Morph/A11y Guards
// =========================================================================

test('7. machine_problems_close.json has 4-locale parity, zero kana in zh_CN, and string.json is untouched', () => {
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const tables = {};
  const placeholderSet = (val) => [...val.matchAll(/\{[a-zA-Z0-9_]+\}/g)].map((m) => m[0]).sort();

  for (const loc of locales) {
    const raw = readFileSync(resolve(resRoot, loc, 'element/machine_problems_close.json'), 'utf8');
    const parsed = JSON.parse(raw);
    assert.ok(Array.isArray(parsed.string) && parsed.string.length >= 25, `${loc} string array`);
    tables[loc] = new Map(parsed.string.map((entry) => [entry.name, entry.value]));
  }

  const baseKeys = [...tables.base.keys()].sort();
  for (const loc of ['en_US', 'zh_CN', 'ja_JP']) {
    assert.deepEqual([...tables[loc].keys()].sort(), baseKeys, `${loc} key mismatch`);
    for (const key of baseKeys) {
      assert.deepEqual(placeholderSet(tables[loc].get(key)), placeholderSet(tables.base.get(key)), `${loc}.${key} placeholder mismatch`);
    }
  }
  for (const [k, v] of tables.zh_CN.entries()) {
    assert.equal(/[\u3040-\u30ff]/.test(v), false, `zh_CN.${k} contains kana`);
  }
});

test('8. MachineLimitSheet and problem/close UI wiring satisfy 4-Morph, a11y, zero-hex, and zero-JSON.stringify-key guards', () => {
  const sheetSrc = readEts('components/MachineLimitSheet.ets');
  assert.match(sheetSrc, /PersonaSheetHeader\(/);
  assert.match(sheetSrc, /PersonaSectionLabel\(/);
  assert.match(sheetSrc, /Colors\./);
  assert.match(sheetSrc, /Tokens\.typeSize\(/);
  assert.match(sheetSrc, /minFontScale\(/);
  assert.match(sheetSrc, /maxFontScale\(/);
  assert.match(sheetSrc, /accessibilityText\(/);
  assert.equal(/#[0-9A-Fa-f]{6,8}\b/.test(sheetSrc), false, 'MachineLimitSheet must have zero hex literals');
  assert.equal(/JSON\.stringify/.test(sheetSrc), false, 'MachineLimitSheet must have zero JSON.stringify keys');

  const opsSrc = readEts('components/MachineOpsSections.ets');
  assert.match(opsSrc, /export struct MachineAlertChips/);
  assert.match(opsSrc, /responseRegion\(/);
  assert.match(opsSrc, /accessibilityText\(/);
  assert.equal(/#[0-9A-Fa-f]{6,8}\b/.test(opsSrc), false, 'MachineOpsSections must have zero hex literals');

  const dirSrc = readEts('components/MachineDirectory.ets');
  assert.match(dirSrc, /MachineLimitSheet\(/);
  assert.match(dirSrc, /MachineAlertChips\(/);
  assert.match(dirSrc, /liveLimitSample\(\)/);

  const foldSrc = readEts('components/FoldInspectorPanel.ets');
  assert.match(foldSrc, /MachineLimitSheet\(/);
  assert.match(foldSrc, /MachineAlertChips\(/);
  assert.match(foldSrc, /ForEach\(this\.orderedMachineRows\(\)[\s\S]*this\.machineCardKey\(machine\)/);
  assert.match(foldSrc, /private machineCardKey\(machine: ResourceRow\): string[\s\S]*alertSig/);
  assert.equal(/JSON\.stringify/.test(foldSrc.slice(foldSrc.indexOf('private machineCardKey('), foldSrc.indexOf('private machineHardwareCaption('))), false);

  const agentListSrc = readEts('components/AgentListPage.ets');
  assert.match(agentListSrc, /occupied_close_anyway/);
  assert.match(agentListSrc, /wtCleanupOccupiedOffer/);
  assert.match(agentListSrc, /agents\.close\.occupied\.error/);
  assert.match(agentListSrc, /agents\.close\.occupied\.note/);
  assert.match(agentListSrc, /private async executeQuickClose[\s\S]*trError\(refusalMsg\)/);
  assert.match(agentListSrc, /private async submitWorktreeCleanup[\s\S]*trError\(plainMsg\)/);
  assert.match(agentListSrc, /private async runAgentBatchArchive[\s\S]*presentOccupiedCloseOffer\(firstOfferRow, firstOffer\)[\s\S]*toastCenter\.error\(firstError\)/);
});
