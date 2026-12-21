import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';

const testDir = new URL('.', import.meta.url);
const etsRoot = new URL('../entry/src/main/ets/', testDir);
const resRoot = new URL('../entry/src/main/resources/', testDir);

const stubs = new Map([
  ['w38c-stub:arkts', `
    export const url = { URL: { parseURL: (raw, base) => new globalThis.URL(raw, base) } };
    export const util = {
      generateRandomUUID: () => 'uuid-w38c-1',
      TextEncoder: { create: () => ({ encodeInto: (s) => Buffer.from(s, 'utf8') }) },
      TextDecoder: { create: () => ({ decodeToString: (u8) => Buffer.from(u8).toString('utf8') }) }
    };
  `],
  ['w38c-stub:kit-arkui', 'export const LengthMetrics = { vp: (v) => v };'],
  ['w38c-stub:ability', `
    export const common = {};
    export const Permissions = '';
    export const bundleManager = {
      getBundleInfoForSelfSync: () => ({ name: 'com.nwverse.persona', versionName: '1.0.0', versionCode: 1 }),
      BundleFlag: { GET_BUNDLE_INFO_DEFAULT: 0, GET_BUNDLE_INFO_WITH_APPLICATION: 0 }
    };
    export const wantAgent = {
      OperationType: { START_ABILITY: 1 },
      WantAgentFlags: { UPDATE_PRESENT_FLAG: 1 },
      async getWantAgent(req) {
        if (globalThis.__w38cWantAgentLog) globalThis.__w38cWantAgentLog.push(req);
        return { __wantAgentReq: req };
      }
    };
    export const abilityAccessCtrl = { createAtManager: () => ({ checkAccessTokenSync: () => 0 }) };
  `],
  ['w38c-stub:notification', `
    export const notificationManager = {
      ContentType: { NOTIFICATION_CONTENT_BASIC_TEXT: 0 },
      SlotType: { SOCIAL_COMMUNICATION: 1 },
      async isNotificationEnabled() { return true; },
      async publish(req) {
        if (globalThis.__w38cNotifLog) globalThis.__w38cNotifLog.push(req);
      },
      async cancel() {},
      async cancelAll() {},
      async getActiveNotifications() { return []; }
    };
  `],
  ['w38c-stub:pushkit', `
    export const pushService = {
      async getToken() { return ''; },
      on() {},
      off() {},
      receiveMessage() {}
    };
  `],
  ['w38c-stub:basic', 'export const deviceInfo = { marketName: "HarmonyPhone", osFullName: "HarmonyOS", sdkApiVersion: 17 }; export const batteryInfo = {}; export const pasteboard = {}; export const systemDateTime = {};'],
  ['w38c-stub:i18n', 'export const i18n = { getSystemLanguage: () => "en-US", getSystemLocale: () => "en-US", System: { getSystemLanguage: () => "en-US" } };'],
  ['w38c-stub:arkdata', 'export const preferences = { async getPreferences() { return { getSync: (_k, d) => d, putSync() {}, async flush() {} }; } };'],
  ['w38c-stub:audio', 'export const audio = {};'],
  ['w38c-stub:calendar', 'export const calendarManager = {};'],
  ['w38c-stub:contacts', 'export const contact = {};'],
  ['w38c-stub:filekit', 'export const storageStatistics = {};'],
  ['w38c-stub:location', 'export const geoLocationManager = {};'],
  ['w38c-stub:network', 'export const connection = {}; export const socket = {};'],
  ['w38c-stub:haptics', 'export const Haptics = { tap() {}, selection() {}, success() {}, error() {} };'],
  ['w38c-stub:strings', 'export const tr = (k) => k; export const trError = (k) => k;'],
  ['w38c-stub:toast', 'export const toastCenter = { error() {}, info() {}, success() {} };'],
  ['w38c-stub:env', 'export const nativeEnvironment = { foreground: true, dark: false, fontScale: 1, isCompactSlab: false };'],
  ['w38c-stub:transport', `
    export class HttpFailure extends Error {
      constructor(status, code, resultUnknown = false, resultPending = false, userMessage = '') {
        super(code);
        this.status = status;
        this.code = code;
        this.resultUnknown = resultUnknown;
        this.resultPending = resultPending;
        this.userMessage = userMessage;
      }
    }
    export class HubTransport {}
  `],
  ['w38c-stub:vision', 'export const documentScanBridge = { setHandlers() {} };'],
  ['w38c-stub:alarms', 'export class PhoneAlarm {} export const nativeAlarmRows = async () => []; export const nativeAlarmPlan = async () => ({}); export const pauseNativeAlarm = async () => {}; export const resumeNativeAlarm = async () => {}; export const phoneAlarmGranted = async () => false;'],
  ['w38c-stub:writes', 'export const prepareContactWrite = async () => ({}); export const prepareCalendarWrite = async () => ({}); export const searchNativePlaces = async () => []; export const hasNativeRecurrence = () => false;'],
  ['w38c-stub:health', 'export const nativeHealthSync = { configure() {}, refreshLockedSnapshotIfStale: async () => {} };'],
  ['w38c-stub:extended', `
    export const isDeviceScreenLocked = () => false;
    export const prepareCallStartPlan = async () => ({});
    export const prepareHealthWritePlan = async () => ({});
    export const prepareMessagesComposePlan = async () => ({});
    export const runDocumentScan = async () => ({});
    export const runHealthRequestAccess = async () => ({});
    export const runHealthSamples = async () => ({});
    export const runHealthSources = async () => ({});
    export const runHealthSummary = async () => ({});
    export const runHealthTypes = async () => ({});
    export const runHealthWatch = async () => ({});
    export const runMapsNavigate = async () => ({});
    export const runMapsRoute = async () => ({});
    export const runMapsSearchNearby = async () => ({});
    export const runMediaControl = async () => ({});
    export const runMediaOpen = async () => ({});
    export const runMediaPlay = async () => ({});
    export const runMusicSnapshot = async () => ({});
    export const runPhoneNotify = async () => ({});
    export const runPhotoGet = async () => ({});
    export const runPhotosRecent = async () => ({});
    export const runVisionOcr = async () => ({});
    export const runWorkoutDetail = async () => ({});
    export const runWorkoutsRecent = async () => ({});
  `],
  ['w38c-stub:voice-audio', 'export class VoiceAudioBridge { setCallbacks() {} async stop() {} }'],
  ['w38c-stub:client-model', 'export class ClientModel {}'],
  ['w38c-stub:compat', 'export const messageDisplay = (s) => s;'],
  ['w38c-stub:kit-generic', 'export const hilog = { info() {}, warn() {}, error() {} }; export const healthStore = {}; export default {};']
]);

registerHooks({
  resolve(specifier, context, next) {
    if (stubs.has(specifier)) return { url: specifier, shortCircuit: true };
    if (specifier === '@kit.ArkTS') return { url: 'w38c-stub:arkts', shortCircuit: true };
    if (specifier === '@kit.ArkUI') return { url: 'w38c-stub:kit-arkui', shortCircuit: true };
    if (specifier === '@kit.AbilityKit') return { url: 'w38c-stub:ability', shortCircuit: true };
    if (specifier === '@kit.NotificationKit') return { url: 'w38c-stub:notification', shortCircuit: true };
    if (specifier === '@kit.PushKit') return { url: 'w38c-stub:pushkit', shortCircuit: true };
    if (specifier === '@kit.BasicServicesKit') return { url: 'w38c-stub:basic', shortCircuit: true };
    if (specifier === '@kit.LocalizationKit') return { url: 'w38c-stub:i18n', shortCircuit: true };
    if (specifier === '@kit.ArkData') return { url: 'w38c-stub:arkdata', shortCircuit: true };
    if (specifier === '@kit.AudioKit') return { url: 'w38c-stub:audio', shortCircuit: true };
    if (specifier === '@kit.CalendarKit') return { url: 'w38c-stub:calendar', shortCircuit: true };
    if (specifier === '@kit.ContactsKit') return { url: 'w38c-stub:contacts', shortCircuit: true };
    if (specifier === '@kit.CoreFileKit') return { url: 'w38c-stub:filekit', shortCircuit: true };
    if (specifier === '@kit.LocationKit') return { url: 'w38c-stub:location', shortCircuit: true };
    if (specifier === '@kit.NetworkKit') return { url: 'w38c-stub:network', shortCircuit: true };
    if (specifier.startsWith('@kit.')) return { url: 'w38c-stub:kit-generic', shortCircuit: true };
    if (specifier === './ClientModel') return { url: 'w38c-stub:client-model', shortCircuit: true };
    if (specifier === './Compatibility') return { url: 'w38c-stub:compat', shortCircuit: true };
    if (specifier.endsWith('/Haptics') || specifier === '../platform/Haptics') return { url: 'w38c-stub:haptics', shortCircuit: true };
    if (specifier.endsWith('/Strings') || specifier === '../design/Strings') return { url: 'w38c-stub:strings', shortCircuit: true };
    if (specifier.endsWith('/ToastCenter') || specifier === './ToastCenter') return { url: 'w38c-stub:toast', shortCircuit: true };
    if (specifier.endsWith('/NativeEnvironment')) return { url: 'w38c-stub:env', shortCircuit: true };
    if (specifier.endsWith('/HubTransport')) return { url: 'w38c-stub:transport', shortCircuit: true };
    if (specifier.endsWith('/NativeVisionTools')) return { url: 'w38c-stub:vision', shortCircuit: true };
    if (specifier.endsWith('/NativePhoneAlarms')) return { url: 'w38c-stub:alarms', shortCircuit: true };
    if (specifier.endsWith('/NativePhoneWrites')) return { url: 'w38c-stub:writes', shortCircuit: true };
    if (specifier.endsWith('/NativeHealthSync')) return { url: 'w38c-stub:health', shortCircuit: true };
    if (specifier.endsWith('/NativePhoneToolsExtended')) return { url: 'w38c-stub:extended', shortCircuit: true };
    if (specifier.endsWith('/VoiceAudioBridge')) return { url: 'w38c-stub:voice-audio', shortCircuit: true };
    if (context.parentURL && (context.parentURL.endsWith('.ets') || context.parentURL.endsWith('.ts')) && specifier.startsWith('.')) {
      if (specifier.endsWith('.ets') || specifier.endsWith('.ts')) {
        return { url: new URL(specifier, context.parentURL).href, shortCircuit: true };
      }
      const tsUrl = new URL(specifier + '.ts', context.parentURL);
      const targetUrl = existsSync(tsUrl) ? tsUrl : new URL(specifier + '.ets', context.parentURL);
      return { url: targetUrl.href, shortCircuit: true };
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

const speechSetup = await import('../entry/src/main/ets/core/SpeechSetup.ts');
const meetingGuard = await import('../entry/src/main/ets/core/MeetingGuard.ts');
const notifSettings = await import('../entry/src/main/ets/core/NotificationSettings.ts');
const extMeta = await import('../entry/src/main/ets/core/ExtensionSchedulesClients.ts');
const approvalExplain = await import('../entry/src/main/ets/core/ApprovalExplanation.ts');
const { MeetingHubAudio } = await import('../entry/src/main/ets/models/MeetingHubAudio.ets');
const { PhoneMeetingTranscription } = await import('../entry/src/main/ets/models/PhoneMeetingTranscription.ets');
const { DeviceFeatures } = await import('../entry/src/main/ets/models/DeviceFeatures.ets');
const { NativeNotifications } = await import('../entry/src/main/ets/platform/NativeNotifications.ets');
const { parsePushPayload } = await import('../entry/src/main/ets/platform/NativePushKit.ets');
const { ActiveRecordingsStore } = await import('../entry/src/main/ets/models/ActiveRecordingsStore.ets');
const { HttpFailure } = await import('w38c-stub:transport');

const readEts = (rel) => readFileSync(new URL(rel, etsRoot), 'utf8');
const readRes = (loc, file) => JSON.parse(readFileSync(new URL(`${loc}/element/${file}`, resRoot), 'utf8'));

test('SpeechSetup parses fixture offers, enforces HTTPS links, builds bodies, and maps server errors', () => {
  const fixturePath = new URL('../../spec/fixtures/speech-setup/setup.json', testDir);
  const fixture = JSON.parse(readFileSync(fixturePath, 'utf8'));
  const needsKey = fixture.cases.find((c) => c.name === 'meetings_need_a_key').expected.setup;
  const bothReady = fixture.cases.find((c) => c.name === 'both_ready').expected.setup;

  const parsedNeeds = speechSetup.parseSpeechSetup(needsKey);
  assert.equal(parsedNeeds.meetings.ready, false);
  const offer = speechSetup.speechSetupNeedOffer(parsedNeeds.meetings);
  assert.ok(offer);
  assert.equal(offer.extension, 'volc');
  assert.equal(offer.asks_key, true);
  assert.equal(offer.steps.length, 3);
  assert.equal(speechSetup.speechSetupNeedOffer(parsedNeeds.calls), undefined);

  const parsedReady = speechSetup.parseSpeechSetup(bothReady);
  assert.equal(speechSetup.speechSetupNeedOffer(parsedReady.meetings), undefined);
  assert.equal(speechSetup.speechSetupNeedOffer(parsedReady.calls), undefined);

  assert.equal(speechSetup.isSecureSpeechSetupUrl('https://console.volcengine.com/speech/new'), true);
  assert.equal(speechSetup.isSecureSpeechSetupUrl('http://console.volcengine.com/speech/new'), false);
  assert.equal(speechSetup.isSecureSpeechSetupUrl('javascript:alert(1)'), false);
  assert.equal(speechSetup.isSecureSpeechSetupUrl('https://bad url.example'), false);

  assert.deepEqual(speechSetup.buildSpeechSetupPostBody(''), {});
  assert.deepEqual(speechSetup.buildSpeechSetupPostBody('  volc-ak-123  '), { key: 'volc-ak-123' });
  assert.ok(speechSetup.SPEECH_SETUP_TIMEOUT_MS >= 40000);

  assert.deepEqual(
    speechSetup.resolveSpeechSetupError({ userMessage: 'Key was refused by Volcengine', code: 'check_failed' }),
    { directMessage: 'Key was refused by Volcengine', translationKey: '' }
  );
  assert.deepEqual(
    speechSetup.resolveSpeechSetupError({
      status: 400,
      code: 'invalid_secret',
      message: 'invalid_secret',
      rawBody: '{"error":"Volcengine App ID or Access Key was rejected.","code":"invalid_secret"}'
    }),
    { directMessage: 'Volcengine App ID or Access Key was rejected.', translationKey: '' }
  );
  assert.deepEqual(
    speechSetup.resolveSpeechSetupError({ status: 400, code: 'invalid_secret', message: 'invalid_secret' }),
    { directMessage: '', translationKey: 'speech_setup_check_failed' }
  );
  assert.deepEqual(
    speechSetup.resolveSpeechSetupError({ code: 'settings_moved', status: 409 }),
    { directMessage: '', translationKey: 'speech_setup_settings_moved' }
  );
  assert.deepEqual(
    speechSetup.resolveSpeechSetupError({ code: 'check_rate_limited', status: 429 }),
    { directMessage: '', translationKey: 'speech_setup_rate_limited' }
  );
  assert.deepEqual(
    speechSetup.resolveSpeechSetupError({ code: 'unknown_backend_code', status: 400 }),
    { directMessage: '', translationKey: 'failed' }
  );
  assert.deepEqual(
    speechSetup.resolveSpeechSetupError({ code: 'old_console', status: 409 }),
    { directMessage: '', translationKey: 'speech_setup_old_console' }
  );
  assert.deepEqual(
    speechSetup.resolveSpeechSetupError({ code: 'starting', status: 503 }),
    { directMessage: '', translationKey: 'speech_setup_starting' }
  );
  assert.deepEqual(
    speechSetup.resolveSpeechSetupError({ status: 403 }),
    { directMessage: '', translationKey: 'speech_setup_read_only' }
  );
});

test('PhoneMeetingTranscription loads speech-setup offer and posts key with extended timeout and 404 fallback', async () => {
  const calls = [];
  let readyAfterSetup = false;
  const fakeRepo = {
    async call(path, method = 'GET', body = {}, _op = '', admit, _c, _a, _e, _m, extraHeaders, customTimeout) {
      if (admit && !admit()) throw new Error('not_admitted');
      calls.push({ path, method, body, extraHeaders, customTimeout });
      if (path === '/api/v1/assistant') {
        return {
          manager: 'assistant',
          meeting_transcription_default: 'device',
          meeting_transcription_ready: readyAfterSetup
        };
      }
      if (path === '/api/v1/extensions') return { extensions: [] };
      if (path === speechSetup.SPEECH_SETUP_PATH) {
        return {
          meetings: readyAfterSetup
            ? { ready: true }
            : {
                ready: false,
                offer: {
                  extension: 'volc',
                  name: 'Volcengine Speech',
                  title: 'Transcribe meetings',
                  summary: 'Add key',
                  steps: [{ title: 'Step 1', url: 'https://console.volcengine.com/speech/new' }],
                  action: 'Add API Key',
                  asks_key: true
                }
              },
          calls: { ready: false }
        };
      }
      if (path === speechSetup.SPEECH_SETUP_MEETINGS_PATH && method === 'POST') {
        assert.deepEqual(body, { key: 'ak-secret-1' });
        assert.ok(customTimeout >= 45000);
        assert.equal(extraHeaders['Accept-Language'], 'zh-Hans');
        readyAfterSetup = true;
        return { meetings: { ready: true }, calls: { ready: true } };
      }
      throw new HttpFailure(404, 'not_found');
    }
  };
  const fakeModel = {
    connected: true,
    demo: false,
    features: ['extensions'],
    language: 'zh-CN',
    profile: { id: 'hub-1', manager: 'assistant' },
    scope: () => 'hub-1:assistant',
    connectionGeneration: () => 1,
    owns: (g, s) => g === 1 && s === 'hub-1:assistant',
    repo: () => fakeRepo
  };

  const store = new PhoneMeetingTranscription();
  await store.open(fakeModel);
  assert.equal(store.setupOffer?.extension, 'volc');
  await store.setupMeetings('  ak-secret-1  ');
  assert.equal(store.setupOffer, undefined);
  assert.equal(store.ready, true);
  assert.ok(calls.some((c) => c.path === speechSetup.SPEECH_SETUP_MEETINGS_PATH && c.method === 'POST'));
  store.close();
});

test('DeviceFeatures enables composer voice setup offer when voice service is absent and posts speech-setup/calls', async () => {
  const postedCalls = [];
  let callsReady = false;
  const fakeRepo = {
    async call(path, method = 'GET', body = {}, _op, _admit, _c, _a, _e, _m, extraHeaders, customTimeout) {
      if (path === '/api/v1/extensions') {
        return {
          extensions: callsReady ? [{ id: 'voice', kind: 'voice', status: 'running', manager: 'assistant' }] : []
        };
      }
      if (path.endsWith('/info')) {
        return { protocol: 2, features: ['speak'] };
      }
      if (path === speechSetup.SPEECH_SETUP_PATH) {
        return {
          meetings: { ready: false },
          calls: callsReady
            ? { ready: true }
            : {
                ready: false,
                offer: {
                  extension: 'volc',
                  name: 'Volcengine Speech',
                  title: 'Talk with Volcengine',
                  summary: 'Enable voice calls',
                  steps: [],
                  action: 'Add API Key',
                  asks_key: true
                }
              }
        };
      }
      if (path === speechSetup.SPEECH_SETUP_CALLS_PATH && method === 'POST') {
        postedCalls.push({ body, customTimeout, extraHeaders });
        callsReady = true;
        return { meetings: { ready: true }, calls: { ready: true } };
      }
      throw new HttpFailure(404, 'not_found');
    }
  };
  const fakeModel = {
    connected: true,
    demo: false,
    language: 'en-US',
    rosterDefaultId: 'assistant',
    selected: { kind: 'conversation', id: 'conv-1', machine: 'mac-1', session: 'sess-1' },
    profile: { id: 'hub-1', manager: 'assistant', baseUrl: 'https://hub.example' },
    scope: () => 'hub-1:assistant',
    target: () => 'conv-1',
    connectionGeneration: () => 1,
    owns: () => true,
    repo: () => fakeRepo,
    features: []
  };

  const df = new DeviceFeatures();
  df.model = fakeModel;
  df.foregrounded = true;
  await df.refreshVoice();
  assert.equal(df.canStartVoice(), false);
  assert.equal(df.voiceCallsOffer?.extension, 'volc');
  assert.equal(df.canStartVoiceInChat(fakeModel), true, 'composer phone icon must open calls speech setup when offer is ready');

  await df.submitCallsSpeechSetup('calls-key-99');
  assert.equal(postedCalls.length, 1);
  assert.deepEqual(postedCalls[0].body, { key: 'calls-key-99' });
  assert.ok(postedCalls[0].customTimeout >= 45000);
  assert.equal(df.voiceCallsOffer, undefined);
  assert.equal(df.canStartVoice(), true);
});

test('MeetingHubAudio uploadGap stop=true triggers remote stop and MeetingGuard parses MEETING_GUARD_END', async () => {
  assert.equal(meetingGuard.uploadGapResponseRequestsStop({ stop: true }), true);
  assert.equal(meetingGuard.uploadGapResponseRequestsStop({ stop: true, gaps: [] }), true);
  assert.equal(meetingGuard.uploadGapResponseRequestsStop({ gaps: [] }), false);

  const hubAudio = new MeetingHubAudio();
  let remoteStops = 0;
  hubAudio.onRemoteStop = () => { remoteStops++; };
  let capturedPipe;
  const io = {
    current: () => true,
    network: () => 'any:cell',
    authorize: async () => true,
    pipe: () => {
      capturedPipe = {
        async connect() {},
        write() {},
        close() {}
      };
      return capturedPipe;
    },
    pcm: async (_from, samples) => new ArrayBuffer(samples * 2),
    live: async () => ({ transcription: { state: 'live' }, lines: [] }),
    timeline: () => ({}),
    uploadGap: async () => ({ stop: true })
  };

  // Drive repair() directly through MeetingHubAudio with stop: true on uploadGap HTTP 200
  hubAudio.begin(io, 'off');
  hubAudio.effective({ transcription: 'hub' });
  hubAudio.captured(32000);
  await hubAudio.repair(io, hubAudio.epoch, { first: 0, end: 16000 });
  assert.equal(hubAudio.stopRequestedElsewhere, true);
  assert.equal(remoteStops, 1);
  hubAudio.clear();

  const rid = '11111111-2222-4333-8444-555555555555';
  const pushFromAps = parsePushPayload('DEFAULT', {
    type: 'DEFAULT',
    data: JSON.stringify({
      title: 'Meeting quiet',
      body: 'No speech detected',
      aps: { category: 'MEETING_GUARD' },
      recording_id: rid.toUpperCase()
    })
  });
  assert.equal(pushFromAps.category, 'MEETING_GUARD');
  assert.equal(pushFromAps.recordingId, rid);

  const pushFromRel = parsePushPayload('IM', {
    type: 'IM',
    data: JSON.stringify({
      related_key: `meeting-reminder:${rid}:long`
    })
  });
  assert.equal(pushFromRel.category, 'MEETING_GUARD');
  assert.equal(pushFromRel.recordingId, rid);

  assert.equal(
    meetingGuard.parseMeetingGuardEndRequest({
      notificationCategory: 'MEETING_GUARD',
      notificationAction: 'MEETING_GUARD_END',
      recording_id: rid
    }),
    rid
  );
  assert.equal(
    meetingGuard.parseMeetingGuardEndRequest({
      notificationCategory: 'SESSION_DONE',
      notificationAction: 'MEETING_GUARD_END',
      recording_id: rid
    }),
    ''
  );
  assert.equal(meetingGuard.shouldRemoteStopCapture(rid, rid.toUpperCase(), true), true);
  assert.equal(meetingGuard.shouldRemoteStopCapture(rid, rid, false), false);

  assert.equal(meetingGuard.meetingGuardEndFailureKey(404, 'recording_not_found'), 'meeting_guard_end_already_ended');
  assert.equal(meetingGuard.meetingGuardEndFailureKey(404, 'not_found'), 'meeting_guard_end_old_hub');
  assert.equal(meetingGuard.meetingGuardEndFailureKey(403, 'kb_read_only'), 'meeting_guard_end_kb_read_only');
  assert.equal(meetingGuard.meetingGuardEndFailureKey(403, 'forbidden'), 'meeting_guard_end_not_allowed');

  assert.equal(meetingGuard.parseMeetingGuardOpenRequest({ notificationCategory: 'MEETING_GUARD', link: '/meetings', recording_id: rid }), true);
  assert.equal(meetingGuard.parseMeetingGuardOpenRequest({ notificationCategory: 'MEETING_GUARD', notificationAction: 'MEETING_GUARD_END', recording_id: rid }), false);
  assert.deepEqual(JSON.parse(meetingGuard.meetingGuardOpenRouteJson({ profile: 'hub-1', manager: 'mgr-2' })).dest, 'recording');

  const storeCalls = [];
  const store = new ActiveRecordingsStore();
  try {
    const fakeClient = {
      connected: true,
      demo: false,
      profile: { id: 'hub-1', manager: 'assistant' },
      connectionGeneration: () => 1,
      scope: () => 'hub-1:assistant',
      owns: () => true,
      observeEvents: () => () => {},
      repo: () => ({
        async call(path, method, _body, _op, _admit, _c, _a, _e, _m, extraHeaders) {
          storeCalls.push({ path, method, extraHeaders });
          if (method === 'POST') throw new HttpFailure(404, 'recording_not_found');
          return { now: [] };
        }
      })
    };
    const stopOutcome = await store.stopRecording(fakeClient, rid, 'mgr-2');
    assert.equal(stopOutcome, '');
    const postCall = storeCalls.find((c) => c.method === 'POST');
    assert.ok(postCall);
    assert.deepEqual(postCall.extraHeaders, { 'X-Persona-Manager': 'mgr-2' });
    assert.equal(store.lastFailureStatus, 404);
    assert.equal(store.lastFailureCode, 'recording_not_found');
  } finally {
    store.dispose();
  }
});

test('NativeNotifications attaches MEETING_GUARD_END action button and announces extension_notify_categories', async () => {
  globalThis.__w38cWantAgentLog = [];
  globalThis.__w38cNotifLog = [];
  const nn = new NativeNotifications();
  nn.granted = true;
  assert.ok(nn.features(true).includes(notifSettings.EXTENSION_NOTIFY_CATEGORIES_FEATURE));

  const rid = 'aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee';
  const fakeModel = {
    alerts: true,
    demo: false,
    profile: { id: 'hub-1', manager: 'assistant' },
    sessions: [],
    conversations: [],
    connectionGeneration: () => 1,
    scope: () => 'hub-1:assistant',
    owns: () => true
  };
  await nn.receive(fakeModel, {
    type: 'notify',
    title: 'Keep recording?',
    body: 'Quiet for 20 minutes.',
    link: '/meetings',
    related_key: `meeting-reminder:${rid}:quiet`
  });

  assert.equal(globalThis.__w38cNotifLog.length, 1);
  const req = globalThis.__w38cNotifLog[0];
  const bodyParams = req.wantAgent.__wantAgentReq.wants[0].parameters;
  assert.equal(bodyParams.notificationCategory, 'MEETING_GUARD');
  assert.equal(bodyParams.link, '/meetings');
  assert.equal(bodyParams.recording_id, rid);
  assert.equal(req.actionButtons.length, 1);
  assert.equal(req.actionButtons[0].title, 'meeting_guard_end_action');
  const btnParams = req.actionButtons[0].wantAgent.__wantAgentReq.wants[0].parameters;
  assert.equal(btnParams.notificationCategory, 'MEETING_GUARD');
  assert.equal(btnParams.notificationAction, 'MEETING_GUARD_END');
  assert.equal(btnParams.recording_id, rid);
});

test('Extension notification categories parse, toggle path, optimistic revert, and disable reasons work', () => {
  assert.equal(notifSettings.extensionNotificationCategoriesPath(), '/api/v1/extensions/-/notification-categories');
  assert.equal(
    notifSettings.extensionNotificationCategoryTogglePath('ext/a', 'daily digest'),
    '/api/v1/extensions/ext%2Fa/-/contributions/notification_categories/daily%20digest'
  );
  assert.deepEqual(notifSettings.buildExtensionCategoryTogglePayload(false), { enabled: false });

  const list = notifSettings.parseExtensionNotificationCategories({
    categories: [
      { extension: 'rss', extension_name: 'RSS Reader', id: 'breaking', title: 'Breaking news', priority: 'P0', enabled: true, can_disable: true },
      { extension: 'mail', id: 'vip', title: 'VIP', enabled: false, can_disable: false },
      { extension: '', id: 'bad', title: 'Skip' }
    ]
  });
  assert.equal(list.length, 2);
  assert.equal(list[1].extensionName, 'mail');
  assert.equal(list[1].priority, 'P1');
  assert.equal(list[1].canDisable, false);

  const toggled = notifSettings.applyOptimisticExtensionCategoryEnabled(list, 'rss', 'breaking', false);
  assert.equal(toggled[0].enabled, false);
  assert.equal(toggled[1].enabled, false);

  assert.equal(
    notifSettings.extensionCategorySubtitle(list[0], true, false, (k) => k),
    'RSS Reader · extension_alerts_saving'
  );
  assert.equal(
    notifSettings.extensionCategorySubtitle(list[1], false, false, (k) => k),
    'mail · extension_alerts_reason_config_readonly'
  );
  assert.equal(
    notifSettings.extensionCategorySubtitle(list[0], false, true, (k) => k),
    'RSS Reader · extension_alerts_reason_readonly'
  );
});

test('Extension automatic runs use server next_text verbatim and older-hub fallback labels device GMT offset', () => {
  assert.equal(extMeta.formatScheduleGmtLabel(0), 'GMT+0');
  assert.equal(extMeta.formatScheduleGmtLabel(480), 'GMT+8');
  assert.equal(extMeta.formatScheduleGmtLabel(330), 'GMT+5:30');
  assert.equal(extMeta.formatScheduleGmtLabel(-240), 'GMT-4');

  const trEcho = (k) => {
    if (k === 'extension_schedule_next') return 'Next: {time}';
    if (k === 'extension_schedule_last') return 'Last: {status}';
    if (k === 'extension_schedule_off') return 'Off';
    if (k === 'extension_schedule_held') return 'Held';
    return k;
  };

  const schedules = extMeta.parseExtensionSchedules({
    schedules: [
      {
        id: 'morning',
        title: 'Morning brief',
        rule_text: 'Every day at 9:00',
        state: 'on',
        next_run: '2026-12-07T01:00:00Z',
        next_text: 'Next: Tomorrow at 09:00 GMT+9',
        last_run: { status_text: 'Succeeded' }
      },
      {
        id: 'legacy',
        title: 'Legacy run',
        rule_text: 'Hourly',
        state: 'held',
        next_run: '2026-12-07T02:00:00Z'
      }
    ]
  });
  assert.equal(schedules.length, 2);
  assert.equal(
    extMeta.formatExtensionScheduleHint(schedules[0], trEcho, 'en'),
    'Every day at 9:00 · Next: Tomorrow at 09:00 GMT+9 · Last: Succeeded'
  );
  const legacyHint = extMeta.formatExtensionScheduleHint(schedules[1], trEcho, 'en');
  assert.match(legacyHint, /^Hourly · Held · Next: .+ GMT(?:[+-]\d+(?::\d{2})?)?$/);
});

test('ExtensionClientSupport normalizes canonical platforms and displays single-platform/multi-platform badges and notices', () => {
  const trMap = {
    extension_client_ios: 'iPhone and iPad',
    extension_client_mac: 'Mac',
    extension_client_android: 'Android',
    extension_client_web: 'Web',
    extension_client_harmony: 'HarmonyOS',
    extension_client_only: '{platform} only',
    extension_client_unavailable: 'Open on a supported device.'
  };
  const t = (k) => trMap[k] || k;

  assert.deepEqual(
    extMeta.presentExtensionClientSupport(undefined, t),
    { platforms: [], isSupported: true, badgeText: '', unsupportedNotice: '', hasContent: false }
  );
  assert.deepEqual(
    extMeta.presentExtensionClientSupport(['mac'], t, 'harmony', 'en'),
    {
      platforms: ['mac'],
      isSupported: false,
      badgeText: 'Mac only',
      unsupportedNotice: 'Open on a supported device.',
      hasContent: true
    }
  );
  assert.deepEqual(
    extMeta.presentExtensionClientSupport(['web', 'ios', 'android', 'future_os'], t, 'harmony', 'en'),
    {
      platforms: ['ios', 'android', 'web'],
      isSupported: false,
      badgeText: 'iPhone and iPad, Android, Web',
      unsupportedNotice: 'Open on a supported device.',
      hasContent: true
    }
  );
  const harmonySupported = extMeta.presentExtensionClientSupport(['ios', 'harmony'], t, 'harmony', 'zh-CN');
  assert.equal(harmonySupported.isSupported, true);
  assert.equal(harmonySupported.badgeText, 'iPhone and iPad、HarmonyOS');
  assert.equal(harmonySupported.unsupportedNotice, '');
});

test('ApprovalExplanation classifies commands, respects privacy gates, and formats request headers/paths', () => {
  assert.deepEqual(approvalExplain.literalShellCommands('ls -la && git push origin main'), [
    ['ls', '-la'],
    ['git', 'push', 'origin', 'main']
  ]);

  assert.equal(
    approvalExplain.approvalCommand({ tool_name: 'Bash', tool_input: { command: 'pwd', cmd: 'pwd' } }),
    undefined
  );

  const pushCard = approvalExplain.approvalAction({
    kind: 'permission',
    tool_name: 'Bash',
    tool_input: { command: 'cd /repo && git push origin main' }
  });
  assert.deepEqual(pushCard, { verbs: ['push'], impact: 'push', complex: false });

  const rmCard = approvalExplain.approvalAction({
    kind: 'permission',
    tool_name: 'Bash',
    tool_input: { command: 'rm -rf /tmp/build' }
  });
  assert.deepEqual(rmCard, { verbs: ['delete_files'], impact: 'irreversible', complex: false });

  const complexCard = approvalExplain.approvalAction({
    kind: 'permission',
    tool_name: 'Bash',
    tool_input: { command: 'python3 custom_deploy.py --all' }
  });
  assert.equal(complexCard.complex, true);

  const trAction = (k) => ({
    approval_explain_sentence: '{actions}.',
    approval_action_read_files: 'Inspect local files',
    approval_action_push: 'Push Git changes to a remote repository'
  }[k] || k);
  assert.equal(
    approvalExplain.formatApprovalActionSentence({ verbs: ['read_files', 'push'], impact: 'push', complex: false }, trAction, 'en'),
    'Inspect local files and push Git changes to a remote repository.'
  );

  const eligible = {
    id: 'ix-1',
    mirror_of: 'ix-parent',
    created_at: '2026-12-06T07:00:00Z',
    kind: 'permission',
    tool_name: 'Bash',
    tool_input: { command: 'custom.sh' }
  };
  assert.equal(approvalExplain.shouldFetchAiApprovalExplanation(eligible, true, true), true);
  assert.equal(approvalExplain.shouldFetchAiApprovalExplanation(eligible, true, false), false);
  assert.equal(approvalExplain.shouldFetchAiApprovalExplanation(eligible, false, true), false);
  assert.equal(approvalExplain.shouldFetchAiApprovalExplanation({ ...eligible, private: true }, true, true), false);
  assert.equal(approvalExplain.shouldFetchAiApprovalExplanation({ ...eligible, secret: true }, true, true), false);
  assert.equal(approvalExplain.shouldFetchAiApprovalExplanation({ ...eligible, editable_text: 'hi' }, true, true), false);
  assert.equal(approvalExplain.shouldFetchAiApprovalExplanation({ ...eligible, fields: [{ key: 'k' }] }, true, true), false);

  const explainId = approvalExplain.approvalExplanationId(eligible, 'ix-1');
  const createdAt = approvalExplain.approvalExplanationCreatedAt(eligible);
  assert.equal(
    approvalExplain.approvalExplanationPath(explainId, createdAt),
    '/api/v1/assistant/approvals/ix-parent/explanation?created_at=2026-12-06T07%3A00%3A00Z'
  );
  assert.deepEqual(
    approvalExplain.approvalExplanationHeaders('work', 'ja-JP'),
    { 'X-Persona-Manager': 'work', 'Accept-Language': 'ja' }
  );
  assert.equal(approvalExplain.parseApprovalPlainExplainConfig({ manager: 'work', approval_plain_explain: true }, 'work'), true);
  assert.equal(approvalExplain.parseApprovalPlainExplainConfig({ approval_plain_explain: true }, 'work'), undefined);
  assert.equal(approvalExplain.verifyApprovalPlainExplainResponse({ manager: 'work', approval_plain_explain: true }, 'work', true), true);
  assert.equal(approvalExplain.verifyApprovalPlainExplainResponse({ approval_plain_explain: true }, 'work', true), false);
  assert.equal(approvalExplain.verifyApprovalPlainExplainResponse({ manager: 'other', approval_plain_explain: true }, 'work', true), false);
});

test('All 4 locales ship matching wave38c strings and UI/EntryAbility source wiring is complete', () => {
  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const keySets = locales.map((loc) => {
    const doc = readRes(loc, 'wave38c_meetings_ext_approvals.json');
    assert.ok(Array.isArray(doc.string) && doc.string.length > 40, `${loc} must define Wave 38C strings`);
    for (const entry of doc.string) {
      assert.equal(typeof entry.name, 'string');
      assert.equal(typeof entry.value, 'string');
      assert.ok(entry.value.trim().length > 0, `${loc} ${entry.name} must be non-empty`);
    }
    return doc.string.map((e) => e.name);
  });
  for (let i = 1; i < keySets.length; i++) {
    assert.deepEqual(keySets[i], keySets[0], `Locale ${locales[i]} keys must match base verbatim`);
  }

  const kwPage = readEts('components/KnowledgeWorkspacePage.ets');
  const setupSheet = readEts('components/SpeechSetupSheet.ets');
  const notifSheet = readEts('components/NotificationSettingsSheet.ets');
  const settingsPage = readEts('components/SettingsPage.ets');
  const decisionForm = readEts('components/InteractionDecisionForm.ets');

  assert.match(kwPage, /recordings\.speech_setup\.open/);
  assert.match(kwPage, /accessibilityText.*speech_setup_use_service/);
  assert.match(setupSheet, /responseRegion\(ButtonStyles\.barTouchRegion\(34\)\)/);
  assert.match(setupSheet, /accessibilityText\(step\.link_label/);
  assert.match(readEts('components/PhoneMeetingServices.ets'), /settings\.meeting\.speech_setup/);
  assert.match(readEts('components/ConversationVoiceHost.ets'), /SpeechSetupSheet/);
  assert.match(readEts('components/VoiceBar.ets'), /voicebar\.notice\.speech_setup/);

  assert.match(notifSheet, /notifications\.prefs\.extension_alerts/);
  assert.match(notifSheet, /\(cat: ExtensionNotificationCategory\) => cat\.extension \+ ':' \+ cat\.id/);
  assert.match(notifSheet, /viewerRole === 'read_only'/);

  assert.match(settingsPage, /extension\.schedules\.section/);
  assert.match(settingsPage, /\(sched: HarmonyExtensionScheduleItem\) => sched\.id/);
  assert.match(settingsPage, /extension\.preview\.clients/);
  assert.match(settingsPage, /extension\.detail\.clients/);
  assert.match(settingsPage, /extensions\.item\./);
  assert.match(settingsPage, /settings\.safety\.approval_plain_explain/);
  assert.match(settingsPage, /this\.approvalPlainExplain = previous;/);
  assert.match(settingsPage, /viewerRole !== 'read_only'/);
  assert.match(readEts('components/IntegrationsV2Page.ets'), /integrations\.v2\.detail\.clients_notice/);

  assert.match(decisionForm, /interaction\.permission\.plain_summary/);
  assert.match(decisionForm, /interaction\.permission\.ai_explanation/);
  assert.match(decisionForm, /requestDirect\(approvalExplanationPath\(/);
  assert.doesNotMatch(decisionForm, /repo\(\)\.call\(\s*approvalExplanationPath/);
  assert.match(decisionForm, /@Monitor\('model', 'model\.connected', 'model\.language'\)/);

  assert.match(readEts('entryability/EntryAbility.ets'), /parseMeetingGuardEndRequest/);
});
