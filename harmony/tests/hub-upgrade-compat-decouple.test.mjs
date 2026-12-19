import test from 'node:test';
import assert from 'node:assert/strict';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { existsSync, readFileSync } from 'node:fs';
import { testFixture } from './support/test-resources.mjs';

function readEts(relPath) {
  return readFileSync(new URL(`../entry/src/main/ets/${relPath}`, import.meta.url), 'utf8');
}

function readRes(locale, file) {
  return JSON.parse(readFileSync(new URL(`../entry/src/main/resources/${locale}/element/${file}`, import.meta.url), 'utf8'));
}

const fakeTimers = { setCount: 0, cleared: 0 };

registerHooks({
  resolve(specifier, context, next) {
    if (specifier.startsWith('@kit.')) return { url: `persona-pr10:kit:${specifier}`, shortCircuit: true };
    if (context.parentURL?.endsWith('.ets')) {
      if (specifier === '../platform/HubTransport') return { url: 'persona-pr10:transport', shortCircuit: true };
      if (specifier === '../platform/LocalStore') return { url: 'persona-pr10:localstore', shortCircuit: true };
      if (specifier === '../platform/Pairing') return { url: 'persona-pr10:pairing', shortCircuit: true };
      if (specifier === '../platform/CredentialVault') return { url: 'persona-pr10:vault', shortCircuit: true };
      if (specifier === './SshTunnel') return { url: 'persona-pr10:ssh', shortCircuit: true };
      if (specifier === './PairingSsh') return { url: 'persona-pr10:ssh', shortCircuit: true };
      if (specifier === './KnowledgeRecording') return { url: 'persona-pr10:recording', shortCircuit: true };
      if (specifier === './DeviceLook') return { url: 'persona-pr10:devicelook', shortCircuit: true };
      if (specifier === '../platform/DictationPreference') return { url: 'persona-pr10:dictation', shortCircuit: true };
      if (specifier === '../platform/SshTunnel') return { url: 'persona-pr10:ssh', shortCircuit: true };
      if (specifier === '../platform/NativeNotifications') return { url: 'persona-pr10:notif', shortCircuit: true };
      if (specifier === '../platform/NativeLiveView') return { url: 'persona-pr10:liveview', shortCircuit: true };
      if (specifier === '../platform/DeviceLook') return { url: 'persona-pr10:devicelook', shortCircuit: true };
      if (specifier === '../platform/ChatAttachments') return { url: 'persona-pr10:attachments', shortCircuit: true };
      if (specifier === '../platform/NativePreview') return { url: 'persona-pr10:preview', shortCircuit: true };
      if (specifier === '../platform/NativeFormSync') return { url: 'persona-pr10:widget', shortCircuit: true };
      if (specifier === '../platform/NativeWidgetSync') return { url: 'persona-pr10:widget', shortCircuit: true };
      if (specifier === '../platform/NativeNetResilience') return { url: 'persona-pr10:healthsync', shortCircuit: true };
      if (specifier === '../platform/NativePushKit') return { url: 'persona-pr10:pushkit', shortCircuit: true };
      if (specifier === '../platform/KnowledgeRecording') return { url: 'persona-pr10:recording', shortCircuit: true };
      if (specifier === '../platform/LocalAiBridge') return { url: 'persona-pr10:localai', shortCircuit: true };
      if (specifier === '../platform/ConfidentialVault') return { url: 'persona-pr10:confvault', shortCircuit: true };
      if (specifier === '../platform/IndexedArchiveStore') return { url: 'persona-pr10:archivestore', shortCircuit: true };
      if (specifier === '../platform/ArchiveStore') return { url: 'persona-pr10:archivestore', shortCircuit: true };
      if (specifier === './ChatAttachments') return { url: 'persona-pr10:attachments', shortCircuit: true };
      if (specifier === '../platform/NativeHealthSync') return { url: 'persona-pr10:healthsync', shortCircuit: true };
      if (specifier === '../design/Strings') return { url: 'persona-pr10:strings', shortCircuit: true };
      if (specifier === './ReplyTranslationStore') return { url: 'persona-pr10:replystore', shortCircuit: true };
      if (specifier === './ConversationTopicsStore') return { url: 'persona-pr10:topicsstore', shortCircuit: true };
      if (specifier === './MutationStore') return { url: 'persona-pr10:mutationstore', shortCircuit: true };
      if (specifier === './HubRepository') return { url: 'persona-pr10:hubrepo', shortCircuit: true };
      if (specifier === './DemoRepository') return { url: 'persona-pr10:demorepo', shortCircuit: true };
      if (specifier === './ChatDraftStore') return { url: 'persona-pr10:draftstore', shortCircuit: true };
      if (specifier === './TranscriptModel') return { url: 'persona-pr10:transcript', shortCircuit: true };
      if (specifier === './TerminalWorkspace') return { url: 'persona-pr10:terminal', shortCircuit: true };
      if (specifier === './UIPlacementsRead') return { url: 'persona-pr10:uiplacements', shortCircuit: true };
      if (specifier === './UIPlacementsWire') return { url: 'persona-pr10:uiplacementswire', shortCircuit: true };
      if (specifier === '../core/ChatDiagnostics') return { url: 'persona-pr10:chatdiag', shortCircuit: true };
      if (specifier.startsWith('../core/')) return { url: new URL(specifier.endsWith('.ts') ? specifier : specifier + '.ts', context.parentURL).href, shortCircuit: true };
      if (specifier.startsWith('./')) return { url: new URL(specifier.endsWith('.ets') || specifier.endsWith('.ts') ? specifier : specifier + '.ets', context.parentURL).href, shortCircuit: true };
    }
    if (context.parentURL?.endsWith('.ts') && specifier === '../models/UIPlacementsWire') {
      return { url: new URL(specifier + '.ts', context.parentURL).href, shortCircuit: true };
    }
    if (context.parentURL?.endsWith('.ts') && specifier.startsWith('./') && !specifier.endsWith('.ts')) {
      return { url: new URL(specifier + '.ts', context.parentURL).href, shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url === 'persona-pr10:kit:@kit.AbilityKit') {
      return {
        format: 'module',
        source: `export const common = {}; export const bundleManager = {
          BundleFlag: { GET_BUNDLE_INFO_DEFAULT: 0 },
          getBundleInfoForSelfSync() { return { versionName: '0.17.0', versionCode: globalThis.pr10AppBuild ?? 170 }; }
        };`,
        shortCircuit: true
      };
    }
    if (url === 'persona-pr10:kit:@kit.LocalizationKit') {
      return { format: 'module', source: 'export const i18n = { getSystemLanguage: () => "en-US", System: { setAppPreferredLanguage() {} } };', shortCircuit: true };
    }
    if (url === 'persona-pr10:kit:@kit.PerformanceAnalysisKit') {
      return { format: 'module', source: 'export const hilog = { info() {}, warn() {}, error() {}, debug() {} };', shortCircuit: true };
    }
    if (url === 'persona-pr10:kit:@kit.ArkTS') {
      return { format: 'module', source: 'export const url = { URL }; export const util = { generateRandomUUID: () => "uuid-1", TextEncoder, TextDecoder: { create: () => new TextDecoder() } };', shortCircuit: true };
    }
    if (url === 'persona-pr10:kit:@kit.ArkData') {
      return { format: 'module', source: 'export const preferences = { async getPreferences() { return { getSync: (_k, d) => d, putSync() {}, async flush() {} }; } };', shortCircuit: true };
    }
    if (url.startsWith('persona-pr10:kit:')) {
      return { format: 'module', source: 'export default {};', shortCircuit: true };
    }
    if (url === 'persona-pr10:transport') {
      return {
        format: 'module',
        source: `
          export class EndpointConfig { constructor(baseUrl, hubId) { this.baseUrl = baseUrl; this.hubId = hubId; } }
          export class HttpFailure extends Error {
            constructor(status, code, resultUnknown = false, resultPending = false, userMessage = '', requestId = '', todoId = '', todoTitle = '', todoUrl = '', rawBody = '') {
              super(code || 'request_failed');
              this.name = 'HttpFailure';
              this.status = status;
              this.code = code || 'request_failed';
              this.resultUnknown = resultUnknown;
              this.resultPending = resultPending;
              this.userMessage = userMessage;
              this.requestId = requestId;
              this.todoId = todoId;
              this.todoTitle = todoTitle;
              this.todoUrl = todoUrl;
              this.rawBody = rawBody;
            }
          }
          export class HubTransport {
            constructor(config) { this.config = config; this.closeCode = 0; this.closeReason = ''; }
            getCloseCode() { return this.closeCode; }
            getCloseReason() { return this.closeReason; }
            hello() { return true; }
            async request() { return '{}'; }
            async connect() {}
            close() {}
          }
        `,
        shortCircuit: true
      };
    }
    if (url === 'persona-pr10:localstore') {
      return {
        format: 'module',
        source: `export class LocalStore {
          constructor() { this.map = new Map(); }
          allowHub() {}
          async open() {}
          async get(k) { return this.map.get(k) || ''; }
          async put(k, v) { this.map.set(k, v); }
          async remove(k) { this.map.delete(k); }
          async purgeHub() {}
          async close() {}
        }`,
        shortCircuit: true
      };
    }
    if (url === 'persona-pr10:pairing') return { format: 'module', source: 'export class PairingTarget {} export const Pairing = { async selectRoutes() { return { winner: null, attempts: [] }; } };', shortCircuit: true };
    if (url === 'persona-pr10:vault') return { format: 'module', source: 'export class CredentialVault { async get() { return "tok"; } async put() {} async remove() {} }', shortCircuit: true };
    if (url === 'persona-pr10:ssh') return { format: 'module', source: 'export class SshTunnel { async bind() {} async acquire() { return undefined; } stop() {} usingDirectAddress() {} async forget() {} } export class PairingSshRoute {}', shortCircuit: true };
    if (url === 'persona-pr10:notif') return { format: 'module', source: 'export const nativeNotifications = { receive() {}, async clear() {}, features() { return []; } };', shortCircuit: true };
    if (url === 'persona-pr10:liveview') return { format: 'module', source: 'export const nativeLiveView = { async syncFromModel() {}, async receiveFleetEvent() {}, async stopNow() {}, setForeground() {} };', shortCircuit: true };
    if (url === 'persona-pr10:devicelook') return { format: 'module', source: 'export const deviceLook = { async forgetHub() {} };', shortCircuit: true };
    if (url === 'persona-pr10:dictation') return { format: 'module', source: 'export const dictationPreference = { load() {}, get() { return "auto"; } };', shortCircuit: true };
    if (url === 'persona-pr10:attachments') return { format: 'module', source: 'export const ChatAttachments = { allowHub() {}, async forgetHub() {} };', shortCircuit: true };
    if (url === 'persona-pr10:preview') return { format: 'module', source: 'export function clearImagePreviews() {}', shortCircuit: true };
    if (url === 'persona-pr10:widget') return { format: 'module', source: 'export function scheduleWidgetSnapshotSync() {} export async function clearWidgetSnapshot() {}', shortCircuit: true };
    if (url === 'persona-pr10:recording') return { format: 'module', source: 'export const KnowledgeRecording = { async forgetProfile() {} };', shortCircuit: true };
    if (url === 'persona-pr10:localai') return { format: 'module', source: 'export class LocalAiBridge { allowHub() {} async purgeHub() {} async close() {} }', shortCircuit: true };
    if (url === 'persona-pr10:confvault') return { format: 'module', source: 'export class ConfidentialVault { async remove() {} }', shortCircuit: true };
    if (url === 'persona-pr10:archivestore') return { format: 'module', source: 'export class IndexedArchiveStore { allowHub() {} async purgeHub() {} async close() {} } export class ArchiveStore extends IndexedArchiveStore {}', shortCircuit: true };
    if (url === 'persona-pr10:pushkit') return { format: 'module', source: 'export const nativePushKit = { setEnabled() {}, async register() {} };', shortCircuit: true };
    if (url === 'persona-pr10:healthsync') return { format: 'module', source: 'export {};', shortCircuit: true };
    if (url === 'persona-pr10:strings') return { format: 'module', source: 'export const Strings = { refresh() {} }; export function tr(k) { return k; }', shortCircuit: true };
    if (url === 'persona-pr10:replystore') return { format: 'module', source: 'export const replyTranslationStore = { resetAll() {}, pauseAll() {}, resumeAll() {} }; export class ReplyTranslationOwner {}', shortCircuit: true };
    if (url === 'persona-pr10:topicsstore') return { format: 'module', source: 'export const conversationTopicsStore = { reconnect() {}, invalidate() {} };', shortCircuit: true };
    if (url === 'persona-pr10:mutationstore') return { format: 'module', source: 'export class MutationStore { static forgetHub() {} blocked() { return []; } async load() {} } export class MutationRecord {}', shortCircuit: true };
    if (url === 'persona-pr10:hubrepo') return { format: 'module', source: 'export class HubRepository { constructor(c) { this.transport = { hello() { return true; }, close() {}, getCloseCode: () => 0, getCloseReason: () => "" }; } close() {} } export function segment(v) { return encodeURIComponent(v); }', shortCircuit: true };
    if (url === 'persona-pr10:demorepo') return { format: 'module', source: 'export class DemoRepository { constructor() {} roster() { return { features: [], mainId: "", sessions: [], machines: [], conversations: [], leaders: [], todos: [], knowledge: [], inbox: [] }; } close() {} }', shortCircuit: true };
    if (url === 'persona-pr10:draftstore') return { format: 'module', source: 'export class ChatDraftStore {} export class ChatDraft {} export class ChatOutboxEntry {} export class DraftForwardImage {} export function draftForwardRows() { return []; }', shortCircuit: true };
    if (url === 'persona-pr10:transcript') return { format: 'module', source: 'export class TranscriptModel { clearLive() {} pauseAutoRetry() {} receive() {} }', shortCircuit: true };
    if (url === 'persona-pr10:terminal') return { format: 'module', source: 'export class TerminalWorkspace { hide() {} onEvent() {} }', shortCircuit: true };
    if (url === 'persona-pr10:uiplacements') return { format: 'module', source: 'export class UIPlacementsRead { constructor() { this.carrier = ""; } connect() {} disconnect() {} invalidate() {} } export function savedPromptsConcernsManager() { return false; }', shortCircuit: true };
    if (url === 'persona-pr10:uiplacementswire') return { format: 'module', source: 'export const UI_PLACEMENTS_FEATURE = "ui_placements";', shortCircuit: true };
    if (url === 'persona-pr10:chatdiag') return { format: 'module', source: 'export const chatTrace = { noteLink() {}, noteLinkShown() {} }; export function parseReplyTokenUsage() { return undefined; } export class SnapshotIndexCache {}', shortCircuit: true };
    if (url.endsWith('.ets')) {
      const source = readFileSync(new URL(url), 'utf8')
        .replace(/@ObservedV2\s*/g, '')
        .replace(/@Trace\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(source), shortCircuit: true };
    }
    return next(url, context);
  }
});

const hubCompat = await import('../entry/src/main/ets/core/HubCompat.ts');
const { ClientModel } = await import('../entry/src/main/ets/models/ClientModel.ets');
const { AdminWorkspace } = await import('../entry/src/main/ets/models/AdminWorkspace.ets');
const { HttpFailure } = await import('persona-pr10:transport');

const createClient = testFixture(ClientModel, (client) => {
  client.retired = true;
  client.stopReconnect?.();
});
const createAdminWorkspace = testFixture(AdminWorkspace, (ws) => ws.hide());

function makeAdminFixture(onCall) {
  const calls = [];
  const client = {
    profile: { id: 'hub-1', name: 'Home Hub', manager: 'default' },
    connected: true,
    features: [],
    machines: [],
    generation: 3,
    scope() { return 'hub-1:default'; },
    connectionGeneration() { return this.generation; },
    owns(gen, sc) { return this.connected && gen === this.generation && sc === this.scope(); },
    operationBlocked() { return false; },
    repo() {
      return {
        call: async (path, method = 'GET', body = {}, op = '') => {
          const entry = { path, method, body: structuredClone(body), op };
          calls.push(entry);
          const result = await onCall(entry);
          if (result !== undefined) return structuredClone(result);
          if (path === '/api/v1/hub/update/history') return { history: [] };
          return {};
        }
      };
    },
    async loadView() { return ''; },
    viewRevision() { return 0; },
    async saveView() {}
  };
  return { client, calls };
}

test('PR10: evaluateHubCompat enforces min_client_protocol, min_app_build, and min_hub_protocol=1 (N-1 compatible)', () => {
  assert.equal(hubCompat.CLIENT_PROTOCOL, 2);
  assert.equal(hubCompat.MIN_HUB_PROTOCOL, 1);

  // Absent hello or zero floors => compatible
  assert.equal(hubCompat.evaluateHubCompat(undefined, 170), 'ok');
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 1, min_client_protocol: 0, min_app_build: 0 }, 170), 'ok');

  // N-1 Hub (protocol 1, omitting min_client_protocol) stays compatible
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 1 }, 170), 'ok');

  // New Hub raising min_client_protocol=2 rejects client_protocol=1 as appTooOld
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 2, min_client_protocol: 2, min_app_build: 0 }, 170, 1, 1), 'appTooOld');
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 1, min_client_protocol: 2, min_app_build: 0 }, 170), 'ok');

  // Precedence: min_client_protocol / min_app_build takes priority over hubTooOld
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 0, min_client_protocol: 2 }, 170, 1, 1), 'appTooOld');
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 0, min_app_build: 200 }, 170, 1, 1), 'appTooOld');

  // Server parity: min_app_build > 0 rejects unknown/unreadable local build <= 0 as appTooOld
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 2, min_app_build: 200 }, 0), 'appTooOld');
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 2, min_app_build: 200 }, -1), 'appTooOld');
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 2, min_app_build: 200 }, Number.NaN), 'appTooOld');
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 2, min_app_build: 200 }), 'appTooOld');
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 2, min_app_build: 0 }, 0), 'ok');
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 2 }, 0), 'ok');

  // Hub below MIN_HUB_PROTOCOL => hubTooOld
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 0, min_client_protocol: 0 }, 170, 1, 1), 'hubTooOld');
  assert.equal(hubCompat.evaluateHubCompat({ protocol: 1, min_client_protocol: 1 }, 170, 2, 2), 'hubTooOld');

  // Admission headers & close/error code mappers
  assert.deepEqual(hubCompat.hubCompatHeaders(170), {
    'X-Persona-Client-Protocol': '2',
    'X-Persona-Min-Hub-Protocol': '1',
    'X-Persona-App-Build': '170'
  });
  assert.deepEqual(hubCompat.hubCompatHeaders('0'), {
    'X-Persona-Client-Protocol': '2',
    'X-Persona-Min-Hub-Protocol': '1'
  });
  assert.equal(hubCompat.hubCompatFromErrorCode('app_too_old'), 'appTooOld');
  assert.equal(hubCompat.hubCompatFromErrorCode('hub_too_old'), 'hubTooOld');
  assert.equal(hubCompat.hubCompatFromErrorCode('conflict'), undefined);
  assert.equal(hubCompat.hubCompatFromWsClose(1008, 'app_too_old'), 'appTooOld');
  assert.equal(hubCompat.hubCompatFromWsClose(1008, 'hub_too_old'), 'hubTooOld');
  assert.equal(hubCompat.hubCompatFromWsClose(1000, 'app_too_old'), undefined);
});

test('PR10: HubTransport carries uniform HTTP/WS admission headers and permits diagnostic rejection hello + close 1008', () => {
  const src = readEts('platform/HubTransport.ets');
  assert.match(src, /hubCompatHeaders\(metadata\.build,\s*CLIENT_PROTOCOL,\s*MIN_HUB_PROTOCOL\)/);
  assert.match(src, /private clientHeaders\(\)[\s\S]*hubCompatHeaders/);
  assert.match(src, /private authHeaders[\s\S]*this\.clientHeaders\(\)/);
  assert.match(src, /private async sendUpgrade[\s\S]*this\.authHeaders\(\)/);
  assert.match(src, /const missingHubId = !event\['hub_id'\]/);
  assert.match(src, /min_client_protocol/);
  assert.match(src, /this\.closeCode === 1008 && hubCompatFromErrorCode\(this\.closeReason\)/);
});

test('PR10: ClientModel preserves app_too_old banner after WS rejection/disconnect, handles HTTP 409, and halts auto-reconnect', async () => {
  globalThis.pr10AppBuild = 170;
  const model = createClient();
  model.foreground = true;
  model.profile.id = 'hub-1';
  model.profile.hubId = 'hub-1';
  model.profile.manager = 'default';
  let selectProfileCalls = 0;
  model.selectProfile = async () => { selectProfileCalls++; };

  // 1) Simulate WS rejection sequence: diagnostic hello (no hub_id, min_client_protocol: 3) -> error frame -> close 1008
  let sentClientHello = 0;
  model.repository = {
    transport: {
      hello() { sentClientHello++; return true; },
      close() {}
    },
    close() {}
  };
  model.event(JSON.stringify({
    type: 'hello',
    server_version: '0.18.0',
    build: 180,
    protocol: 2,
    min_client_protocol: 3,
    min_app_build: 0
  }));
  assert.equal(model.hubCompat, 'appTooOld');
  assert.equal(model.connected, false, 'diagnostic rejection hello must not mark connected');
  assert.equal(sentClientHello, 0, 'diagnostic rejection hello must not start business handshake');

  model.event(JSON.stringify({
    type: 'error',
    code: 'app_too_old',
    error: 'Please update your Persona app.'
  }));
  assert.equal(model.hubCompat, 'appTooOld');
  assert.equal(model.hubCompatDetail, 'Please update your Persona app.');
  assert.equal(model.showHubCompatBanner(), true, 'banner must remain visible after disconnect');

  // Auto-reconnect, network resilience, and foregrounded must NOT spam reconnect while appTooOld
  model.scheduleReconnect();
  assert.equal(model.reconnectTimer, -1);
  model.handleNetworkResilienceEvent('netAvailable', true, true, false, 'wifi');
  await model.foregrounded();
  assert.equal(selectProfileCalls, 0, 'must stop meaningless reconnects on appTooOld');

  // Simulated connectHubSocket close 1008 keeps hubCompat='appTooOld' instead of resetting to 'ok'
  const fakeSocket = {
    closeCode: 1008,
    closeReason: 'app_too_old',
    getCloseCode() { return this.closeCode; },
    getCloseReason() { return this.closeReason; },
    async connect(onMsg, onState) {
      onMsg(JSON.stringify({ type: 'hello', protocol: 2, min_client_protocol: 3, min_app_build: 0 }));
      onMsg(JSON.stringify({ type: 'error', code: 'app_too_old', error: 'App is too old for this Hub.' }));
      onState('offline', new Error('app_too_old'));
    },
    close() {}
  };
  let dialFailCount = 0;
  model.hubCompat = 'ok';
  model.hubCompatDetail = '';
  model.connected = false;
  await model.connectHubSocket(fakeSocket, 'hub-1', () => true, () => true, () => { dialFailCount++; });
  assert.equal(dialFailCount, 0, 'compat rejection must not defer route via dialFailure');
  assert.equal(model.hubCompat, 'appTooOld');
  assert.equal(model.hubCompatDetail, 'App is too old for this Hub.');
  assert.equal(model.connected, false);
  assert.equal(model.showHubCompatBanner(), true);

  // 2) HTTP 409 app_too_old during active session disconnects and keeps banner visible
  model.hubCompat = 'ok';
  model.hubCompatDetail = '';
  model.connected = true;
  let repoClosed = 0;
  model.repository = { close() { repoClosed++; } };
  model.reportError(new HttpFailure(409, 'app_too_old', false, false, 'Update app to continue.'));
  assert.equal(model.hubCompat, 'appTooOld');
  assert.equal(model.hubCompatDetail, 'Update app to continue.');
  assert.equal(model.connected, false);
  assert.equal(repoClosed, 1);
  assert.equal(model.showHubCompatBanner(), true);

  // 3) Explicit user recheck clears compat state and invokes selectProfile once
  await model.recheckHubCompatibility();
  assert.equal(selectProfileCalls, 1);
  assert.equal(model.hubCompat, 'ok');

  // 4) hub_too_old HTTP 409 also surfaces banner without requiring connected=true and can be dismissed
  model.connected = false;
  model.connectionFailure(new HttpFailure(409, 'hub_too_old', false, false, 'Hub is too old.'));
  assert.equal(model.hubCompat, 'hubTooOld');
  assert.equal(model.showHubCompatBanner(), true);
  model.dismissHubCompatNotice();
  assert.equal(model.showHubCompatBanner(), false);

  delete globalThis.pr10AppBuild;
});

test('PR10: AdminWorkspace handles two-level risk, online-first & long-offline folding, auto-paused notice, 409 confirm_client_compat, hard_block, and N-1 Hub', async () => {
  const warningPayload = {
    version: '0.16.0',
    channel: 'release',
    can_update: true,
    state: 'available',
    auto: true,
    latest: { version: '0.17.0', newer: true },
    confirm_client_compat: 'tok-initial-1',
    upgrade: {
      epoch: '0123456789abcdef0123456789abcdef',
      revision: 2,
      candidate_id: 'fedcba9876543210fedcba9876543210',
      risk: 'client_compat_warning',
      newly_incompatible_count: 2,
      previously_incompatible_count: 1,
      affected_clients: [
        { name: 'Old Tablet', platform: 'harmony', version: '0.14.0', build: '140', online: false, last_seen: '2026-09-01T00:00:00Z', previously_incompatible: true, collapsed: true },
        { name: 'Home Mac', platform: 'macos', version: '0.15.0', build: '150', online: false, last_seen: '2026-12-11T10:00:00Z', previously_incompatible: false, collapsed: false },
        { name: 'My Phone', platform: 'ios', version: '0.16.0', build: '160', online: true, last_seen: '2026-12-12T10:00:00Z', previously_incompatible: false, collapsed: false }
      ],
      checks: [
        { category: 'client', severity: 'warning', code: 'client_incompatible', affected: ['active_clients', 'offline_clients'], next_step: 'update_client' }
      ]
    }
  };

  let postAttempt = 0;
  const env = makeAdminFixture(async (call) => {
    if (call.path === '/api/v1/hub/update' && call.method === 'GET') {
      return warningPayload;
    }
    if (call.path === '/api/v1/hub/update' && call.method === 'POST') {
      postAttempt++;
      if (!call.body.confirm_client_compat) {
        const fresh409 = structuredClone(warningPayload);
        fresh409.confirm_client_compat = 'tok-fresh-409';
        throw new HttpFailure(409, 'http_error', false, false, '', '', '', '', '', JSON.stringify(fresh409));
      }
      if (call.body.confirm_client_compat === 'tok-fresh-409') {
        return {
          ...warningPayload,
          state: 'downloading',
          confirm_client_compat: ''
        };
      }
      throw new HttpFailure(409, 'stale_token');
    }
    return undefined;
  });

  const ws = createAdminWorkspace();
  await ws.open(env.client, 'hub_update', true);

  // Two-level decision: client_compat_warning + autoPaused + online-first + long-offline folded
  const decision = ws.hubUpgradeDecision();
  assert.equal(decision.risk, 'client_compat_warning');
  assert.equal(decision.canUpdate, true);
  assert.equal(decision.hardBlocked, false);
  assert.equal(decision.requiresClientConfirmation, true);
  assert.equal(decision.autoPausedForClientCompat, true);
  assert.equal(decision.affectsInitiatingClient, false);
  assert.equal(decision.newlyIncompatibleCount, 2);
  assert.equal(decision.previouslyIncompatibleCount, 1);
  assert.deepEqual(decision.visibleClients.map((c) => c.name), ['My Phone', 'Home Mac']);
  assert.equal(decision.visibleClients[0].online, true);
  assert.deepEqual(decision.collapsedClients.map((c) => c.name), ['Old Tablet']);
  assert.equal(ws.showCollapsedClients, false, 'long-offline devices collapsed by default');
  ws.toggleCollapsedClients();
  assert.equal(ws.showCollapsedClients, true);

  // Unconfirmed POST (even with now: true) NEVER sends confirm_client_compat; 409 refreshes token and opens confirm sheet
  const snap1 = ws.capture('/api/v1/hub/update');
  assert.equal(await ws.applyHubUpdate(snap1, true), false);
  const firstPost = env.calls.find((c) => c.method === 'POST' && c.path === '/api/v1/hub/update');
  assert.deepEqual(firstPost.body, { now: true });
  assert.equal(ws.clientCompatConfirmOpen, true);
  assert.equal(ws.clientCompatConfirmNow, true);
  assert.equal(ws.hubUpgradeDecision().confirmToken, 'tok-fresh-409');
  assert.equal(ws.error, '', '409 client_compat_warning opens confirm modal without generic error');

  // Confirming resends POST with confirm_client_compat token and closes sheet on 200
  const snap2 = ws.capture('/api/v1/hub/update');
  assert.equal(await ws.confirmClientCompatUpdate(snap2), true);
  const secondPost = env.calls.filter((c) => c.method === 'POST' && c.path === '/api/v1/hub/update')[1];
  assert.deepEqual(secondPost.body, { now: true, confirm_client_compat: 'tok-fresh-409' });
  assert.equal(ws.clientCompatConfirmOpen, false);
  assert.equal(postAttempt, 2);

  // Hard block is NEVER skippable (blocks openClientCompatConfirm, applyHubUpdate, confirmClientCompatUpdate)
  ws.hubUpdate = {
    version: '0.16.0',
    channel: 'release',
    can_update: false,
    state: 'available',
    latest: { version: '0.17.0', newer: true },
    error: 'Database migration incompatible',
    upgrade: {
      epoch: '0123456789abcdef0123456789abcdef',
      revision: 4,
      risk: 'hard_block',
      checks: [
        { category: 'db', severity: 'blocking', code: 'database_incompatible', affected: ['hub_database'], next_step: 'review_update' }
      ]
    }
  };
  const hardDecision = ws.hubUpgradeDecision();
  assert.equal(hardDecision.risk, 'hard_block');
  assert.equal(hardDecision.hardBlocked, true);
  assert.equal(hardDecision.canUpdate, false);
  assert.equal(hardDecision.requiresClientConfirmation, false);
  assert.equal(ws.openClientCompatConfirm(false), false);
  assert.equal(await ws.applyHubUpdate(ws.capture('/api/v1/hub/update'), false, 'tok-fresh-409'), false);
  assert.equal(await ws.confirmClientCompatUpdate(ws.capture('/api/v1/hub/update')), false);
  assert.equal(postAttempt, 2, 'hard_block must never dispatch POST /api/v1/hub/update');

  // Unknown future risk fails closed as hard_block
  const unknownDecision = hubCompat.parseHubUpgradeDecision({
    can_update: true,
    upgrade: { epoch: '0123456789abcdef0123456789abcdef', revision: 1, risk: 'future_unrecognized_risk' }
  });
  assert.equal(unknownDecision.hardBlocked, true);
  assert.equal(unknownDecision.canUpdate, false);

  // Stale confirmation token returning a fresh 409 with escalated hard_block closes confirm sheet and blocks
  ws.hubUpdate = structuredClone(warningPayload);
  ws.clientCompatConfirmOpen = true;
  ws.clientCompatConfirmNow = false;
  const hardConflictBody = {
    version: '0.16.0',
    channel: 'release',
    can_update: false,
    state: 'available',
    error: 'Backup unavailable',
    upgrade: {
      epoch: '0123456789abcdef0123456789abcdef',
      revision: 5,
      risk: 'hard_block',
      checks: [{ category: 'config', severity: 'blocking', code: 'backup_unavailable', next_step: 'check_backup' }]
    }
  };
  const escalatedEnv = makeAdminFixture(async (call) => {
    if (call.path === '/api/v1/hub/update' && call.method === 'GET') return warningPayload;
    if (call.path === '/api/v1/hub/update' && call.method === 'POST') {
      throw new HttpFailure(409, 'http_error', false, false, '', '', '', '', '', JSON.stringify(hardConflictBody));
    }
    return undefined;
  });
  const wsEsc = createAdminWorkspace();
  await wsEsc.open(escalatedEnv.client, 'hub_update', true);
  assert.equal(wsEsc.openClientCompatConfirm(false), true);
  assert.equal(await wsEsc.confirmClientCompatUpdate(wsEsc.capture('/api/v1/hub/update')), false);
  assert.equal(wsEsc.clientCompatConfirmOpen, false);
  assert.equal(wsEsc.hubUpgradeDecision().hardBlocked, true);

  // Tolerant N-1 Hub decoding (missing upgrade, risk, affected_clients, confirm_client_compat)
  const n1Decision = hubCompat.parseHubUpgradeDecision({
    version: '0.16.0',
    channel: 'release',
    can_update: true,
    state: 'available',
    auto: true,
    latest: { version: '0.16.1', newer: true }
  });
  assert.equal(n1Decision.risk, 'none');
  assert.equal(n1Decision.canUpdate, true);
  assert.equal(n1Decision.hardBlocked, false);
  assert.equal(n1Decision.requiresClientConfirmation, false);
  assert.equal(n1Decision.autoPausedForClientCompat, false);
  assert.equal(n1Decision.affectsInitiatingClient, false);
  assert.deepEqual(n1Decision.visibleClients, []);
  assert.deepEqual(n1Decision.collapsedClients, []);

  // Self-lockout detection when upgrade.checks includes initiating_client
  const selfLockoutDecision = hubCompat.parseHubUpgradeDecision({
    version: '0.20.0',
    channel: 'release',
    can_update: true,
    state: 'available',
    confirm_client_compat: 'tok-self-lockout',
    upgrade: {
      epoch: '0123456789abcdef0123456789abcdef',
      revision: 3,
      risk: 'client_compat_warning',
      checks: [
        { category: 'client', severity: 'blocking', code: 'client_incompatible', affected: ['initiating_client'], next_step: 'update_client' },
        { category: 'client', severity: 'blocking', code: 'client_incompatible', affected: ['active_clients'], next_step: 'update_client' }
      ]
    }
  });
  assert.equal(selfLockoutDecision.risk, 'client_compat_warning');
  assert.equal(selfLockoutDecision.requiresClientConfirmation, true);
  assert.equal(selfLockoutDecision.affectsInitiatingClient, true);
});

test('PR10: L2 todos_v2 decoupling, L3 boundary preservation, UI guards, and 4-locale hub_upgrade_compat.json parity', () => {
  // L2: No production ArkTS code conditionally reads the retired todos_v2 boolean
  const clientSrc = readEts('models/ClientModel.ets');
  const todoWsSrc = readEts('models/TodoWorkspace.ets');
  const todoPageSrc = readEts('components/TodoWorkspacePage.ets');
  const labsPageSrc = readEts('components/LabsSettingsPage.ets');
  assert.doesNotMatch(clientSrc, /assistant\['todos_v2'\]|@Trace todosV2:/);
  assert.doesNotMatch(todoWsSrc, /\.todosV2\b/);
  assert.doesNotMatch(todoPageSrc, /\.todosV2\b|model\.todosV2/);
  assert.doesNotMatch(labsPageSrc, /\.todosV2\b|settings\.labs\.todos_v2/);

  // 6 formal attention prefs remain intact
  for (const pref of [
    'todos_v2_auto_seen',
    'todos_v2_pending_review_sla_hours',
    'todos_v2_can_wait_sla_hours',
    'todos_v2_fold_children',
    'todos_v2_quiet_hours',
    'todos_v2_digest_window_minutes'
  ]) {
    assert.match(labsPageSrc, new RegExp(pref), `LabsSettingsPage keeps formal pref ${pref}`);
    assert.match(clientSrc, new RegExp(pref), `ClientModel keeps formal pref ${pref}`);
  }

  // L3 formal capabilities must NOT be deleted
  assert.ok(existsSync(new URL('../entry/src/main/ets/components/SettingsDirectory.ets', import.meta.url)));
  assert.ok(existsSync(new URL('../entry/src/main/ets/core/IntegrationsV2.ts', import.meta.url)));
  assert.ok(existsSync(new URL('../entry/src/main/ets/components/IntegrationsV2Page.ets', import.meta.url)));

  // Top-level shell (Index.ets -> ShellOverlayHost.ets) hosts hubCompatBanner so default Assistant
  // home shows compat banner immediately without duplicating it inside AgentListPage.ets
  const indexSrc = readEts('pages/Index.ets');
  const shellOverlaySrc = readEts('components/ShellOverlayHost.ets');
  const agentListSrc = readEts('components/AgentListPage.ets');
  assert.match(indexSrc, /ShellOverlayHost\([\s\S]*onOpenHubUpdate:\s*\(\)\s*=>\s*\{\s*this\.openSettings\('hub_update'\);\s*\}/);
  assert.doesNotMatch(agentListSrc, /hubCompatBanner|agents\.hub_compat/);
  assert.match(shellOverlaySrc, /this\.model\.showHubCompatBanner\(\)[\s\S]{0,120}this\.hubCompatBanner\(\)/);
  assert.match(shellOverlaySrc, /shell\.hub_compat\.banner/);
  assert.match(shellOverlaySrc, /shell\.hub_compat\.guide/);
  assert.match(shellOverlaySrc, /shell\.hub_compat\.recheck/);
  assert.match(shellOverlaySrc, /shell\.hub_compat\.update/);
  assert.match(shellOverlaySrc, /shell\.hub_compat\.dismiss/);
  assert.match(shellOverlaySrc, /hub_compat_app_too_old_title/);
  assert.match(shellOverlaySrc, /hub_compat_app_too_old_guidance/);
  assert.match(shellOverlaySrc, /hub_compat_guidance_dialog_body/);
  assert.match(shellOverlaySrc, /recheckHubCompatibility/);

  // AdminWorkspacePage wires copyable notes, self-lockout warning, two-level risk, auto-paused notice,
  // collapsed long-offline toggle, and confirm sheet
  const adminPageSrc = readEts('components/AdminWorkspacePage.ets');
  assert.match(adminPageSrc, /'notes'\)[\s\S]{0,450}\.copyOption\(CopyOptions\.LocalDevice\)/);
  assert.match(adminPageSrc, /affectsInitiatingClient[\s\S]{0,1200}hub_upgrade_confirm_self_lockout_title/);
  assert.match(adminPageSrc, /hub_upgrade_confirm_self_lockout_body/);
  assert.match(adminPageSrc, /admin\.hub_update\.compat_confirm\.self_lockout/);
  assert.match(adminPageSrc, /admin\.hub_update\.auto_paused/);
  assert.match(adminPageSrc, /admin\.hub_update\.hard_block/);
  assert.match(adminPageSrc, /admin\.hub_update\.client_compat/);
  assert.match(adminPageSrc, /admin\.hub_update\.compat_confirm_sheet/);
  assert.match(adminPageSrc, /admin\.hub_update\.compat_confirm\.proceed/);
  assert.match(adminPageSrc, /confirmClientCompatUpdate/);

  // 4-locale parity & zero key collisions with string.json / reply_translation.json
  const baseKeys = readRes('base', 'hub_upgrade_compat.json').string.map((s) => s.name);
  assert.ok(baseKeys.length >= 25);
  assert.equal(new Set(baseKeys).size, baseKeys.length, 'no duplicate keys in base/hub_upgrade_compat.json');
  for (const loc of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
    const entries = readRes(loc, 'hub_upgrade_compat.json').string;
    assert.deepEqual(entries.map((s) => s.name), baseKeys, `${loc}/hub_upgrade_compat.json key parity`);
    for (const entry of entries) {
      assert.ok(typeof entry.value === 'string' && entry.value.trim().length > 0, `${loc}:${entry.name} non-empty`);
    }
    const existingStringNames = new Set([
      ...readRes(loc, 'string.json').string.map((s) => s.name),
      ...readRes(loc, 'reply_translation.json').string.map((s) => s.name)
    ]);
    for (const key of baseKeys) {
      assert.equal(existingStringNames.has(key), false, `no key collision for ${loc}:${key}`);
    }
  }
});
