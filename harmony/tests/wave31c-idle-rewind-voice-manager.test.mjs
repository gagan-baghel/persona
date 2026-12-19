import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  audioHarness, makeClient, native, waitFor
} from './support/device-runtime.mjs';
import { testFixture } from './support/test-resources.mjs';

const { DeviceFeatures } = await import('../entry/src/main/ets/models/DeviceFeatures.ets');
const { ManagementModel } = await import('../entry/src/main/ets/models/ManagementModel.ets');
const { HttpFailure } = await import('persona-device:hub-transport');
const createDevice = testFixture(DeviceFeatures, (device) => device.background());

const {
  DEFAULT_ASSISTANT_MANAGER,
  VOICE_MANAGER_HEADER,
  extensionStreamManagerOverride,
  resolveVoiceExtensionManager,
  resolveVoiceExtensionManagerFromRow,
  voiceDiscoveryHeaders,
  voiceExtensionHeaders,
  voiceExtensionSubKey,
  voiceIdentityKey,
  voiceLeadPreferenceKey,
  voiceModelPurposeId,
  voiceModelPurposePath,
  voiceSettingsTargetForNotice,
  voiceSettingsTargetManager,
  voiceSpeechGatePreferenceKey,
  voiceSpeechInfoPath,
  voiceSpeechSpeakPath,
  voiceTimbrePreferenceKey,
  voiceWebSocketPath
} = await import('../entry/src/main/ets/core/VoiceManagerRouting.ts');

const { evaluateRewindEligibility } = await import('../entry/src/main/ets/core/RewindEdit.ts');

const context = {};

function readyFrame(target, features = ['resume', 'speech_gate'], extra = {}) {
  return { type: 'ready', protocol: 2, target, input_rate: 8000, output_rate: 8000, features, ...extra };
}

test('VoiceManagerRouting resolves default, unstamped, and non-default managers identically to iOS VoiceAvailability.manager', () => {
  assert.equal(DEFAULT_ASSISTANT_MANAGER, 'assistant');
  assert.equal(VOICE_MANAGER_HEADER, 'X-Persona-Manager');

  assert.equal(resolveVoiceExtensionManager('m-2', undefined), 'm-2');
  assert.equal(resolveVoiceExtensionManager('m-2', 'assistant'), 'm-2');
  assert.equal(resolveVoiceExtensionManager('assistant', undefined), '');
  assert.equal(resolveVoiceExtensionManager(undefined, undefined), '');
  assert.equal(resolveVoiceExtensionManager('', undefined), '');
  assert.equal(resolveVoiceExtensionManager('m-1', 'm-1'), '');
  assert.equal(resolveVoiceExtensionManager('assistant', 'm-1'), 'assistant');
  assert.equal(resolveVoiceExtensionManager('', 'm-1'), 'assistant');

  assert.equal(resolveVoiceExtensionManagerFromRow({ id: 'voice', manager: 'm-2' }, 'assistant'), 'm-2');
  assert.equal(resolveVoiceExtensionManagerFromRow({ id: 'voice', manager_id: 'm-3' }, 'assistant'), 'm-3');
  assert.equal(resolveVoiceExtensionManagerFromRow({ id: 'voice' }, ''), '');

  // HTTP headers & WS paths
  assert.deepEqual(voiceDiscoveryHeaders('assistant'), { 'X-Persona-Manager': '' });
  assert.deepEqual(voiceDiscoveryHeaders('m-1'), { 'X-Persona-Manager': '' });
  assert.equal(voiceDiscoveryHeaders(''), undefined);
  assert.equal(voiceDiscoveryHeaders(undefined), undefined);

  assert.deepEqual(voiceExtensionHeaders('m-2', 'assistant', 'assistant'), { 'X-Persona-Manager': 'm-2' });
  assert.equal(voiceExtensionHeaders('', 'assistant', 'assistant'), undefined);
  assert.equal(voiceExtensionHeaders('', '', ''), undefined);
  assert.deepEqual(voiceExtensionHeaders('', 'm-1', 'assistant'), { 'X-Persona-Manager': '' });

  assert.equal(voiceWebSocketPath('voice', 'm-2'), '/api/v1/extensions/voice/ws?manager=m-2');
  assert.equal(voiceWebSocketPath('voice', ''), '/api/v1/extensions/voice/ws');
  assert.equal(voiceModelPurposeId('voice'), 'plugin.voice');
  assert.equal(voiceModelPurposePath('voice'), '/api/v1/model-config/purposes/plugin.voice');
  assert.equal(voiceSpeechInfoPath('volc', 'volc'), '/api/v1/extensions/volc/speech/volc/info');
  assert.equal(voiceSpeechSpeakPath('volc', 'volc'), '/api/v1/extensions/volc/speech/volc/speak');

  // Stream manager override for HubTransport.stream()
  assert.equal(extensionStreamManagerOverride('/api/v1/extensions/voice/ws?manager=m-2', 'assistant'), 'm-2');
  assert.equal(extensionStreamManagerOverride('/api/v1/extensions/voice/ws', 'm-1'), '');
  assert.equal(extensionStreamManagerOverride('/api/v1/ws', 'm-1'), 'm-1');
  assert.equal(extensionStreamManagerOverride('/api/v1/recordings/11111111-1111-4111-8111-111111111111/audio', 'm-1'), 'm-1');

  // Preference keys & voiceIdentity (#22890)
  assert.equal(voiceExtensionSubKey('voice', ''), 'voice');
  assert.equal(voiceExtensionSubKey('voice', 'm-2'), 'voice@m-2');
  assert.equal(voiceTimbrePreferenceKey('g-keys', 'voice', ''), 'voice.timbre.g-keys.voice');
  assert.equal(voiceTimbrePreferenceKey('g-keys', 'voice', 'm-2'), 'voice.timbre.g-keys.voice@m-2');
  assert.equal(voiceSpeechGatePreferenceKey('', 'voice', ''), 'voice.speechGate.-.voice');
  assert.equal(voiceSpeechGatePreferenceKey('g-keys', 'voice', 'm-2'), 'voice.speechGate.g-keys.voice@m-2');
  assert.equal(voiceLeadPreferenceKey('g-keys', 'voice', '', 'marin'), 'voice.lead.g-keys.voice.marin');
  assert.equal(voiceLeadPreferenceKey('g-keys', 'voice', 'm-2', ''), 'voice.lead.g-keys.voice@m-2.-');
  assert.notEqual(
    voiceIdentityKey('hub:p', 'session:s1', 'voice', ''),
    voiceIdentityKey('hub:p', 'session:s1', 'voice', 'm-2')
  );

  // Settings link manager target (#22890)
  assert.equal(voiceSettingsTargetManager('m-2', 'assistant', 'm-3'), 'm-2');
  assert.equal(voiceSettingsTargetManager('', 'assistant', 'm-3'), 'assistant');
  assert.deepEqual(
    voiceSettingsTargetForNotice('voice', 'm-2', 'no_upstream', 'assistant', 'assistant'),
    { page: 'extension_detail', id: 'voice', manager: 'm-2' }
  );
  assert.deepEqual(
    voiceSettingsTargetForNotice('voice', 'm-2', 'model_unavailable', 'assistant', 'assistant'),
    { page: 'model_purpose', id: 'plugin.voice', manager: 'm-2' }
  );
});

function installManagerAwareHub(fixture, { ownerManager, rosterDefault = 'assistant' }) {
  fixture.model.rosterDefaultId = rosterDefault;
  const calls = [];
  fixture.model.repo = () => ({
    transport: fixture.state.transport,
    async call(path, method = 'GET', body = {}, _op = '', _admit = undefined, _ack = false, _fn = undefined, _empty = false, _bytes = undefined, extraHeaders = undefined) {
      // Simulate real HubTransport + mergedAsk: unless extraHeaders explicitly overrides X-Persona-Manager,
      // HubTransport attaches profile.manager, and mergedAsk only merges all managers when X-Persona-Manager is empty.
      const sentManager = extraHeaders && Object.prototype.hasOwnProperty.call(extraHeaders, 'X-Persona-Manager')
        ? extraHeaders['X-Persona-Manager']
        : (fixture.model.profile.manager || '');
      calls.push({ path, method, extraHeaders, effectiveManager: sentManager });
      if (path === '/api/v1/extensions') {
        if (sentManager) {
          return {
            extensions: (native.extensionList.extensions || []).filter((item) => (item.manager || rosterDefault || 'assistant') === sentManager)
          };
        }
        return native.extensionList;
      }
      const expectedHeader = ownerManager === (rosterDefault || 'assistant') || !ownerManager ? '' : ownerManager;
      const actualHeader = sentManager === (rosterDefault || 'assistant') ? '' : sentManager;
      if (actualHeader !== expectedHeader) {
        throw new HttpFailure(404, 'extension_not_found');
      }
      if (path.endsWith('/info')) {
        return native.extensionInfo;
      }
      if (path.includes('/voices')) {
        return { voices: [{ id: 'marin', name: 'Marin' }, { id: 'cedar', name: 'Cedar' }], default: 'marin' };
      }
      if (path.startsWith('/api/v1/model-config/purposes/plugin.')) {
        return { purpose: { id: 'plugin.voice', effective: { model: 'custom/live' } } };
      }
      return { ok: true };
    }
  });
  return calls;
}

test('DeviceFeatures routes /info, /voices, model-config/purposes/plugin.<id>, and /ws to non-default manager m-2 (#22553)', async () => {
  native.reset();
  native.extensionList = {
    extensions: [{ id: 'voice', name: 'Voice', kind: 'voice', status: 'running', manager: 'm-2' }]
  };
  native.extensionInfo = { protocol: 2, features: ['resume', 'speech_gate'] };

  const fixture = makeClient({ manager: 'assistant', rosterDefaultId: 'assistant' });
  const calls = installManagerAwareHub(fixture, { ownerManager: 'm-2', rosterDefault: 'assistant' });

  const device = createDevice();
  device.bind(fixture.model, context, () => {});
  await device.refreshVoice();

  assert.equal(device.voiceExtensionId, 'voice');
  assert.equal(device.voiceExtensionManager, 'm-2');
  assert.equal(device.voiceStatus, 'voice_ready');
  assert.deepEqual(
    calls.find((c) => c.path === '/api/v1/extensions')?.extraHeaders,
    { 'X-Persona-Manager': '' },
    'GET /api/v1/extensions suppresses active profile manager so Hub mergedAsk returns all managers'
  );
  assert.deepEqual(
    calls.find((c) => c.path === '/api/v1/extensions/voice/info')?.extraHeaders,
    { 'X-Persona-Manager': 'm-2' }
  );

  // /ws uses ?manager=m-2 on initial connect and reconnect
  await device.startVoice();
  assert.equal(fixture.state.transport.streams.length, 1);
  const firstStream = fixture.state.transport.streams[0];
  assert.equal(firstStream.path, '/api/v1/extensions/voice/ws?manager=m-2');

  const start = firstStream.sent.find((f) => f.type === 'start');
  assert.ok(start);
  firstStream.emitText(readyFrame(start.target, ['resume', 'speech_gate'], { model: 'custom/live' }));
  await waitFor(() => audioHarness.capturers.length === 1);

  // /voices and model-config/purposes/plugin.<id> send X-Persona-Manager: m-2
  await device.loadVoiceVoices(true);
  assert.deepEqual(device.voiceVoiceIds, ['marin', 'cedar']);
  assert.deepEqual(
    calls.find((c) => c.path.startsWith('/api/v1/extensions/voice/voices'))?.extraHeaders,
    { 'X-Persona-Manager': 'm-2' }
  );

  const purpose = await device.loadVoiceModelPurpose();
  assert.equal(purpose?.purpose?.effective?.model, 'custom/live');
  assert.deepEqual(
    calls.find((c) => c.path === '/api/v1/model-config/purposes/plugin.voice')?.extraHeaders,
    { 'X-Persona-Manager': 'm-2' }
  );

  // Reconnect preserves ?manager=m-2
  firstStream.emitState('closed');
  await waitFor(() => fixture.state.transport.streams.length === 2, 3000);
  assert.equal(fixture.state.transport.streams[1].path, '/api/v1/extensions/voice/ws?manager=m-2');

  await device.endVoice();
});

test('DeviceFeatures sends no X-Persona-Manager and bare /ws for default manager or unstamped extensions, and names assistant when roster default moves (#22553)', async () => {
  for (const [stamp, rosterDefault, profileManager, expectedExtra, expectedWs] of [
    ['assistant', '', 'assistant', undefined, '/api/v1/extensions/voice/ws'],
    [undefined, '', 'assistant', undefined, '/api/v1/extensions/voice/ws'],
    ['m-1', 'm-1', 'm-1', undefined, '/api/v1/extensions/voice/ws'],
    ['assistant', 'm-1', 'm-1', { 'X-Persona-Manager': 'assistant' }, '/api/v1/extensions/voice/ws?manager=assistant'],
    ['assistant', 'assistant', 'm-1', { 'X-Persona-Manager': '' }, '/api/v1/extensions/voice/ws']
  ]) {
    native.reset();
    const row = { id: 'voice', name: 'Voice', kind: 'voice', status: 'running' };
    if (stamp !== undefined) row.manager = stamp;
    native.extensionList = { extensions: [row] };
    native.extensionInfo = { protocol: 2, features: ['resume', 'speech_gate'] };

    const fixture = makeClient({ manager: profileManager, rosterDefaultId: rosterDefault });
    const calls = installManagerAwareHub(fixture, {
      ownerManager: stamp || 'assistant',
      rosterDefault: rosterDefault || 'assistant'
    });

    const device = createDevice();
    device.bind(fixture.model, context, () => {});
    await device.refreshVoice();

    const expectedMgr = stamp === 'assistant' && rosterDefault === 'm-1' ? 'assistant' : '';
    assert.equal(device.voiceExtensionManager, expectedMgr);
    assert.equal(device.voiceStatus, 'voice_ready');
    assert.deepEqual(calls.find((c) => c.path === '/api/v1/extensions/voice/info')?.extraHeaders, expectedExtra);

    await device.startVoice();
    assert.equal(fixture.state.transport.streams[0].path, expectedWs);
    await device.loadVoiceVoices(true);
    assert.deepEqual(
      calls.find((c) => c.path.startsWith('/api/v1/extensions/voice/voices'))?.extraHeaders,
      expectedExtra
    );
    await device.endVoice();
  }
});

test('DeviceFeatures resets voiceExtensionManager whenever voiceExtensionId resets and keeps per-manager preferences & Settings links (#22553, #22890)', async () => {
  native.reset();
  native.extensionList = {
    extensions: [{ id: 'voice', name: 'Voice', kind: 'voice', status: 'running', manager: 'm-2' }]
  };
  native.extensionInfo = { protocol: 2, features: ['resume', 'speech_gate'] };

  const fixture = makeClient({ manager: 'assistant', rosterDefaultId: 'assistant' });
  installManagerAwareHub(fixture, { ownerManager: 'm-2', rosterDefault: 'assistant' });

  const device = createDevice();
  device.bind(fixture.model, context, () => {});
  await device.refreshVoice();
  assert.equal(device.voiceExtensionId, 'voice');
  assert.equal(device.voiceExtensionManager, 'm-2');

  // Set timbre & speech_gate for m-2
  await device.changeVoiceTimbre('cedar');
  await device.setVoiceSpeechGate(false);
  assert.equal(native.preferenceValues.get('voice.timbre.hub-1.voice@m-2'), 'cedar');
  assert.equal(native.preferenceValues.get('voice.speechGate.hub-1.voice@m-2'), 'false');

  // Switch to default manager's copy of the same extension id -> separate preferences (bare 'voice')
  native.extensionList = {
    extensions: [{ id: 'voice', name: 'Voice', kind: 'voice', status: 'running', manager: 'assistant' }]
  };
  installManagerAwareHub(fixture, { ownerManager: 'assistant', rosterDefault: 'assistant' });
  await device.refreshVoice();
  assert.equal(device.voiceExtensionManager, '');
  assert.equal(device.voiceTimbre, '');
  assert.equal(device.voiceSpeechGate, true);
  await device.changeVoiceTimbre('marin');
  assert.equal(native.preferenceValues.get('voice.timbre.hub-1.voice'), 'marin');
  assert.equal(native.preferenceValues.get('voice.timbre.hub-1.voice@m-2'), 'cedar');

  // Switch back to m-2 -> restores m-2's saved timbre and speechGate
  native.extensionList = {
    extensions: [{ id: 'voice', name: 'Voice', kind: 'voice', status: 'running', manager: 'm-2' }]
  };
  installManagerAwareHub(fixture, { ownerManager: 'm-2', rosterDefault: 'assistant' });
  await device.refreshVoice();
  assert.equal(device.voiceExtensionManager, 'm-2');
  assert.equal(device.voiceTimbre, 'cedar');
  assert.equal(device.voiceSpeechGate, false);

  // needs_setup on m-2 preserves voiceExtensionManager and routes Settings / plugin.<id> to m-2
  native.extensionList = {
    extensions: [{ id: 'voice', name: 'Voice', kind: 'voice', status: 'needs_setup', manager: 'm-2' }]
  };
  await device.refreshVoice();
  assert.equal(device.voiceExtensionId, 'voice');
  assert.equal(device.voiceExtensionManager, 'm-2');
  assert.equal(device.voiceStatus, 'voice_needs_setup');

  const extSettings = device.voiceSettingsDestination('');
  assert.equal(extSettings?.page, 'extension_detail');
  assert.equal(extSettings?.row.id, 'voice');
  assert.equal(extSettings?.row.manager, 'm-2');

  const modelSettings = device.voiceSettingsDestination('model_unavailable');
  assert.equal(modelSettings?.page, 'model_purpose');
  assert.equal(modelSettings?.row.id, 'plugin.voice');
  assert.equal(modelSettings?.row.manager, 'm-2');

  // When extension disappears, both voiceExtensionId and voiceExtensionManager reset to ''
  native.extensionList = { extensions: [] };
  await device.refreshVoice();
  assert.equal(device.voiceExtensionId, '');
  assert.equal(device.voiceExtensionManager, '');
  assert.equal(device.voiceStatus, 'voice_unavailable');

  // Invalid ID also resets both
  native.extensionList = {
    extensions: [{ id: 'bad/id', name: 'Voice', kind: 'voice', status: 'running', manager: 'm-2' }]
  };
  await device.refreshVoice();
  assert.equal(device.voiceExtensionId, '');
  assert.equal(device.voiceExtensionManager, '');
  assert.equal(device.voiceStatus, 'voice_unavailable');

  await device.endVoice();
});

test('HarmonyOS UI wiring connects VoiceBar and DevicePage voice Settings links to openSettingsDetail (#22890)', () => {
  const voiceBarSrc = readFileSync(new URL('../entry/src/main/ets/components/VoiceBar.ets', import.meta.url), 'utf8');
  const devicePageSrc = readFileSync(new URL('../entry/src/main/ets/components/DevicePage.ets', import.meta.url), 'utf8');
  const conversationSrc = readFileSync(new URL('../entry/src/main/ets/components/Conversation.ets', import.meta.url), 'utf8');
  const indexSrc = readFileSync(new URL('../entry/src/main/ets/pages/Index.ets', import.meta.url), 'utf8');
  const transportSrc = readFileSync(new URL('../entry/src/main/ets/platform/HubTransport.ets', import.meta.url), 'utf8');

  assert.match(voiceBarSrc, /voicebar\.notice\.settings/);
  assert.match(voiceBarSrc, /voiceSettingsDestination/);
  assert.match(voiceBarSrc, /barTouchRegion\(34\)/);
  assert.match(devicePageSrc, /voice\.open_settings/);
  assert.match(devicePageSrc, /voiceSettingsDestination/);
  assert.match(conversationSrc, /onOpenVoiceSettings/);
  assert.match(indexSrc, /onOpenVoiceSettings/);
  assert.match(transportSrc, /extensionStreamManagerOverride/);
});

test('DeviceFeatures discovery finds non-default and default voice across active profile managers and clears stale notices on bind/switch', async () => {
  native.reset();
  // Active profile is 'm-1', rosterDefaultId is 'assistant', voice runs on 'assistant' (merged list returns both managers only when X-Persona-Manager is suppressed)
  native.extensionList = {
    extensions: [{ id: 'voice', name: 'Voice', kind: 'voice', status: 'running', manager: 'assistant' }]
  };
  native.extensionInfo = { protocol: 2, features: ['resume', 'speech_gate'] };
  const first = makeClient({ manager: 'm-1', rosterDefaultId: 'assistant' });
  const firstCalls = installManagerAwareHub(first, { ownerManager: 'assistant', rosterDefault: 'assistant' });

  const device = createDevice();
  device.bind(first.model, context, () => {});
  await device.refreshVoice();
  assert.equal(device.voiceExtensionId, 'voice');
  assert.equal(device.voiceExtensionManager, '');
  assert.equal(device.voiceStatus, 'voice_ready');
  assert.deepEqual(firstCalls.find((c) => c.path === '/api/v1/extensions')?.extraHeaders, { 'X-Persona-Manager': '' });
  assert.deepEqual(firstCalls.find((c) => c.path === '/api/v1/extensions/voice/info')?.extraHeaders, { 'X-Persona-Manager': '' });

  // Simulate stale notice before binding to a different ClientModel -> bind() clears voiceNotice/voiceNoticeCode/voiceExtensionManager synchronously
  device.voiceNotice = 'Upstream key missing';
  device.voiceNoticeCode = 'no_upstream';
  const second = makeClient({ manager: 'assistant', rosterDefaultId: 'assistant' });
  installManagerAwareHub(second, { ownerManager: 'm-2', rosterDefault: 'assistant' });
  native.extensionList = {
    extensions: [{ id: 'voice', name: 'Voice', kind: 'voice', status: 'running', manager: 'm-2' }]
  };
  device.bind(second.model, context, () => {});
  assert.equal(device.voiceExtensionId, '');
  assert.equal(device.voiceExtensionManager, '');
  assert.equal(device.voiceNotice, '');
  assert.equal(device.voiceNoticeCode, '');

  await device.refreshVoice();
  assert.equal(device.voiceExtensionId, 'voice');
  assert.equal(device.voiceExtensionManager, 'm-2');
  assert.equal(device.voiceStatus, 'voice_ready');

  // Switching to needs_setup clears any active notice as well
  device.voiceNotice = 'Old error';
  device.voiceNoticeCode = 'upstream_error';
  native.extensionList = {
    extensions: [{ id: 'voice', name: 'Voice', kind: 'voice', status: 'needs_setup', manager: 'm-2' }]
  };
  await device.refreshVoice();
  assert.equal(device.voiceStatus, 'voice_needs_setup');
  assert.equal(device.voiceNotice, '');
  assert.equal(device.voiceNoticeCode, '');

  await device.endVoice();
});

test('ManagementModel.load("model_purpose", ..., "plugin.<id>") loads plugin purpose omitted from /api/v1/model-config and maps 404 to no_capability', async () => {
  const seenCalls = [];
  const createMgmtModel = ({ purposeFound = true } = {}) => ({
    connected: true,
    demo: false,
    features: [],
    rosterDefaultId: 'assistant',
    profile: { id: 'hub-1', manager: 'm-2', baseUrl: 'https://hub.example.com' },
    selected: { id: 'plugin.voice', title: 'plugin.voice', kind: 'settings_detail', data: () => ({}) },
    scope: () => 'hub:m-2',
    target: () => 'settings:plugin.voice',
    connectionGeneration: () => 1,
    owns: (gen, sc) => gen === 1 && sc === 'hub:m-2',
    repo: () => ({
      async call(path, method = 'GET', body = {}, _op = '', _admit = undefined, _ack = false, _fn = undefined, _empty = false, _bytes = undefined, extraHeaders = undefined) {
        seenCalls.push({ path, method, extraHeaders });
        if (path === '/api/v1/model-config') {
          // Hub omits plugin.<id> from the top-level /api/v1/model-config catalog
          return { purposes: [{ id: 'assistant', name: 'Assistant', fields: ['provider', 'model'] }], providers: [{ id: 'openai', kind: 'api' }] };
        }
        if (path === '/api/v1/model-config/purposes/plugin.voice') {
          if (!purposeFound) throw new HttpFailure(404, 'not_found');
          return {
            purpose: {
              id: 'plugin.voice',
              name: 'Voice',
              kind: 'plugin',
              fields: ['provider', 'model'],
              override: { provider: 'openai', model: 'gpt-realtime' },
              effective: { provider: 'openai', model: 'gpt-realtime' }
            },
            providers: [{ id: 'openai', name: 'OpenAI', kind: 'api' }]
          };
        }
        return {};
      }
    })
  });

  const mgmt = new ManagementModel();
  await mgmt.load('model_purpose', createMgmtModel({ purposeFound: true }), 'plugin.voice');
  assert.equal(mgmt.error, '');
  assert.equal(mgmt.selectedId, 'plugin.voice');
  assert.equal(mgmt.purpose.id, 'plugin.voice');
  assert.equal(mgmt.purposeDraft.provider, 'openai');
  assert.equal(mgmt.purposeDraft.model, 'gpt-realtime');
  assert.deepEqual(
    seenCalls.find((c) => c.path === '/api/v1/model-config/purposes/plugin.voice')?.extraHeaders,
    { 'X-Persona-Manager': 'm-2' }
  );

  // 404 on direct purpose fetch maps cleanly to no_capability
  const mgmtMissing = new ManagementModel();
  await mgmtMissing.load('model_purpose', createMgmtModel({ purposeFound: false }), 'plugin.voice');
  assert.equal(mgmtMissing.error, 'no_capability');
});

test('RewindEdit and assistant-offline overlay fixture handle idle/offline Assistant vs Agent sessions (#22490)', () => {
  const overlay = JSON.parse(
    readFileSync(new URL('../../spec/fixtures/rewind-edit/assistant-offline/eligibility.json', import.meta.url), 'utf8')
  );
  assert.ok(overlay.cases.length >= 8, 'shared assistant-offline overlay must stay intact for all clients');

  const res = evaluateRewindEligibility(
    'full',
    {
      sessionId: 'conv-main-001',
      assistant: true,
      assistantKind: 'main',
      agent: 'claude',
      sourceKind: null,
      isSubagent: false,
      guest: false,
      archived: false,
      readOnly: false,
      state: 'offline',
      starting: false,
      pendingInteractions: 0,
      hasQueuedMessages: false,
      hasPendingInput: false,
      switching: false,
      localSending: false,
      capabilities: { read: true, send: true, rewind: true, rewindCode: false, editInPlace: true }
    },
    {
      id: 'u1#0',
      role: 'user',
      kind: 'text',
      text: 'Hello',
      hasImages: false,
      imageOnly: false,
      queued: false,
      wake: false,
      from: '',
      injected: false,
      sourceKind: '',
      beforeCompact: false,
      retiredSegment: false
    }
  );
  assert.deepEqual(res, {
    showEditAction: true,
    actionLabel: 'edit',
    canEditInPlace: true,
    canRewind: true,
    canRewindCode: false,
    blockReason: null,
    confirmNotice: 'assistant_baseline'
  });
});
