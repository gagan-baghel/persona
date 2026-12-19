import test from 'node:test';
import assert from 'node:assert/strict';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { readFileSync } from 'node:fs';
import { testFixture } from './support/test-resources.mjs';

registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.endsWith('/KnowledgeWorkspace.ets') && specifier === './Wire') {
      return { url: new URL('./Wire.ets', context.parentURL).href, shortCircuit: true };
    }
    if (context.parentURL?.endsWith('/KnowledgeWorkspace.ets') && specifier === '../core/KBCorrections') {
      return { url: new URL('../core/KBCorrections.ts', context.parentURL).href, shortCircuit: true };
    }
    if (context.parentURL?.includes('/harmony/entry/src/main/ets/core/') && specifier.startsWith('./') && !specifier.endsWith('.ts')) {
      return { url: new URL(specifier + '.ts', context.parentURL).href, shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url.endsWith('.ets')) {
      const source = readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*/g, '').replace(/@Trace\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(source), shortCircuit: true };
    }
    return next(url, context);
  }
});

const RecordingArtifacts = await import('../entry/src/main/ets/core/RecordingArtifacts.ts');
const SupervisionFleet = await import('../entry/src/main/ets/core/SupervisionFleet.ts');
const { KnowledgeWorkspace } = await import('../entry/src/main/ets/models/KnowledgeWorkspace.ets');
const { ResourceRow } = await import('../entry/src/main/ets/models/Wire.ets');
const createKnowledgeWorkspace = testFixture(KnowledgeWorkspace, (workspace) => workspace.hide());

function failure(status, code) {
  const err = new Error(code);
  err.status = status;
  err.code = code;
  return err;
}

function makeWorkspaceFixture(options = {}) {
  const calls = [];
  const byteCalls = [];
  const manager = 'owner';
  let artifactsHandler = options.artifactsHandler;
  let bytesHandler = options.bytesHandler;

  const transport = {
    async requestBytes(path) {
      byteCalls.push(path);
      if (bytesHandler) return await bytesHandler(path);
      return { status: 200, data: new Uint8Array([1, 2, 3, 4]).buffer, contentType: 'image/png' };
    }
  };

  const repo = {
    transport,
    async call(path, method = 'GET', body = {}, op = '') {
      calls.push({ path, method, body, op });
      if (path.endsWith('/artifacts') && method === 'GET') {
        if (artifactsHandler) return await artifactsHandler(path, calls.length);
        return {
          artifacts: [
            {
              n: 2,
              id: 'art-2',
              kind: 'image',
              source: 'chat',
              at: 125,
              sharer: 'Lin',
              title: 'Architecture Diagram',
              has_image: true,
              mime: 'image/png',
              width: 1280,
              height: 720,
              cited: true
            },
            {
              n: 1,
              id: 'art-1',
              kind: 'doc',
              source: 'magic_share',
              at: 18,
              shared_at: '2026-12-07T10:00:18Z',
              sharer: 'Alex',
              share_id: 'share-1',
              title: 'Q4 Rollout Plan',
              url: 'https://example.com/docs/rollout',
              content: 'Phase 1 launches Friday.',
              caption: 'Primary rollout doc',
              note: 'Reviewed in meeting',
              has_image: false,
              cited: true
            }
          ]
        };
      }
      if (method === 'GET' && path.startsWith('/api/v1/kb/recordings/')) {
        return {
          detail: {
            id: decodeURIComponent(path.slice('/api/v1/kb/recordings/'.length).split('?')[0]),
            kind: 'recordings',
            meta: {
              name: 'Weekly Sync',
              device: 'lark',
              started_at: '2026-12-07T10:00:00Z',
              duration_sec: 1845
            },
            segments: [{ text: 'Let us review M1', offset_sec: 18 }],
            minutes: {
              version: 2,
              markdown: 'Summary text',
              overview: {
                conclusions: [{ text: 'Ship rollout on Friday', strong: ['Friday'], artifact: 1 }],
                groups: [{
                  title: 'Engineering',
                  topics: [{
                    title: 'Architecture',
                    bullets: [{ text: 'Confirm gateway diagram', strong: ['gateway'], artifact: 2 }]
                  }]
                }]
              },
              references: [
                { n: 1, kind: 'doc', title: 'Q4 Rollout Plan', url: 'https://example.com/docs/rollout', sharer: 'Alex', at: 18, cited: true },
                { n: 2, kind: 'image', title: 'Architecture Diagram', sharer: 'Lin', at: 125, cited: true, has_image: true }
              ],
              actions: [{ id: 'a1', what: 'Send rollout email', who: 'Alex', artifact: 1 }]
            }
          },
          matches: [],
          agents: []
        };
      }
      return { items: [], tags: [] };
    }
  };

  const client = {
    connected: true,
    demo: false,
    profile: { id: 'hub-1', manager },
    machines: [],
    repo() { return repo; },
    scope() { return 'hub:' + manager; },
    connectionGeneration() { return 1; },
    owns(gen, scope) { return gen === 1 && scope === 'hub:' + manager; },
    operationBlocked() { return false; },
    async loadView() { return ''; },
    viewRevision() { return 0; },
    async saveView() {},
    async viewFor() { return client; }
  };

  const row = ResourceRow.from({ id: 'rec-42', kind: 'recordings', name: 'Weekly Sync', manager }, 'knowledge');
  row.path = 'recordings';
  row.manager = manager;

  return {
    client,
    repo,
    row,
    calls,
    byteCalls,
    setArtifactsHandler(fn) { artifactsHandler = fn; },
    setBytesHandler(fn) { bytesHandler = fn; }
  };
}

test('SupervisionFleet maps device "lark" to Feishu meeting bot key across fleet helpers', () => {
  assert.equal(SupervisionFleet.recordingDeviceLabelKey('lark'), 'supervision_device_lark');
  assert.equal(SupervisionFleet.recordingDeviceLabelKey('LARK'), 'supervision_device_lark');
  assert.equal(SupervisionFleet.recordingDeviceLabelKey(' lark '), 'supervision_device_lark');
  assert.equal(SupervisionFleet.recordingDeviceLabelKey('watch'), 'supervision_device_watch');
  assert.equal(SupervisionFleet.recordingDeviceLabelKey('computer'), 'supervision_device_computer');
  assert.equal(SupervisionFleet.recordingDeviceLabelKey('iphone'), 'supervision_device_phone');
  assert.equal(SupervisionFleet.recordingDeviceLabelKey('phone'), 'supervision_device_phone');
  assert.equal(SupervisionFleet.recordingDeviceLabelKey('custom-rig'), 'supervision_device_phone');
});

test('RecordingArtifacts sanitizes artifact URLs strictly to http and https', () => {
  assert.equal(RecordingArtifacts.safeArtifactHttpUrl('https://example.com/path?a=1#frag'), 'https://example.com/path?a=1#frag');
  assert.equal(RecordingArtifacts.safeArtifactHttpUrl('  http://docs.example.com:8080/spec  '), 'http://docs.example.com:8080/spec');
  assert.equal(RecordingArtifacts.safeArtifactHttpUrl('HTTPS://[::1]:8443/doc'), 'https://[::1]:8443/doc');

  for (const unsafe of [
    '',
    '   ',
    'javascript:alert(1)',
    'data:text/html,<script>alert(1)</script>',
    'file:///etc/passwd',
    'persona://room/123',
    'ftp://files.example.com/a',
    '//protocol-relative.example.com',
    'https://user:pass@example.com/private',
    'https://example.com\\bad',
    'https://example.com/space here',
    'https://example.com/\nnewline',
    'https:///missing-host',
    'https://example.com:99999/bad-port'
  ]) {
    assert.equal(RecordingArtifacts.safeArtifactHttpUrl(unsafe), undefined, `expected rejection for ${unsafe}`);
  }
});

test('RecordingArtifacts parses artifacts, sorts ascending by n, rejects invalid refs, and clamps offsets', () => {
  assert.deepEqual(RecordingArtifacts.parseRecordingArtifacts(undefined), []);
  assert.deepEqual(RecordingArtifacts.parseRecordingArtifacts({}), []);

  const parsed = RecordingArtifacts.parseRecordingArtifacts({
    artifacts: [
      { n: 0, title: 'Zero should be dropped' },
      { n: -2, title: 'Negative should be dropped' },
      { n: 1.5, title: 'Fractional should be dropped' },
      {
        n: 3,
        id: 'art-3',
        kind: 'unexpected',
        source: 'unknown',
        at: -9,
        title: '  Untitled Doc  ',
        url: 'javascript:alert(1)',
        content: '  excerpt body  ',
        caption: '  cap  ',
        note: '  note  ',
        unreadable_reason: '  encrypted  ',
        has_image: true,
        mime: 'image/png',
        width: 800,
        height: 600,
        cited: false
      },
      {
        n: 1,
        id: 'art-1',
        kind: 'link',
        source: 'magic_share',
        at: 42.9,
        sharer: '  Maya  ',
        title: '  Design Doc  ',
        url: 'https://example.com/doc',
        cited: true
      }
    ]
  });

  assert.equal(parsed.length, 2);
  assert.equal(parsed[0].n, 1);
  assert.equal(parsed[0].kind, 'link');
  assert.equal(parsed[0].source, 'magic_share');
  assert.equal(parsed[0].at, 42.9);
  assert.equal(parsed[0].sharer, 'Maya');
  assert.equal(parsed[0].title, 'Design Doc');
  assert.equal(parsed[0].url, 'https://example.com/doc');
  assert.equal(parsed[0].cited, true);

  assert.equal(parsed[1].n, 3);
  assert.equal(parsed[1].kind, 'doc');
  assert.equal(parsed[1].source, 'magic_share');
  assert.equal(parsed[1].at, 0);
  assert.equal(parsed[1].url, 'javascript:alert(1)');
  assert.equal(parsed[1].unreadableReason, 'encrypted');
  assert.equal(parsed[1].hasImage, true);
  assert.equal(parsed[1].width, 800);
  assert.equal(parsed[1].height, 600);
  assert.equal(parsed[1].cited, false);

  assert.equal(RecordingArtifacts.parsePositiveArtifactRef({ artifact: 4 }), 4);
  assert.equal(RecordingArtifacts.parsePositiveArtifactRef({ artifact: 0 }), undefined);
  assert.equal(RecordingArtifacts.parsePositiveArtifactRef({ artifact: -1 }), undefined);
  assert.equal(RecordingArtifacts.parsePositiveArtifactRef({ artifact: 2.5 }), undefined);
  assert.equal(RecordingArtifacts.parsePositiveArtifactRef({ artifact: '2' }), undefined);

  assert.equal(RecordingArtifacts.recordingArtifactSourceKey('magic_share'), 'recording_artifact_source_magic_share');
  assert.equal(RecordingArtifacts.recordingArtifactSourceKey('chat'), 'recording_artifact_source_chat');
  assert.equal(RecordingArtifacts.recordingArtifactIconSymbol('doc'), 'doc_plaintext');
  assert.equal(RecordingArtifacts.recordingArtifactIconSymbol('image'), 'picture');
  assert.equal(RecordingArtifacts.recordingArtifactIconSymbol('file'), 'paperclip');
  assert.equal(RecordingArtifacts.recordingArtifactIconSymbol('link'), 'link');
  assert.equal(RecordingArtifacts.recordingArtifactDisplayTitle(2, '', 'https://example.com/slides', 'Material {n}'), 'https://example.com/slides');
  assert.equal(RecordingArtifacts.recordingArtifactDisplayTitle(2, '', 'javascript:alert(1)', 'Material {n}'), 'Material 2');
  assert.equal(RecordingArtifacts.artifactAnchorId(3), 'recording-artifact-3');
  assert.equal(RecordingArtifacts.hasArtifactsRevisionChanged(undefined, 1), true);
  assert.equal(RecordingArtifacts.hasArtifactsRevisionChanged(2, 2), false);
  assert.equal(RecordingArtifacts.hasArtifactsRevisionChanged(2, 3), true);
  assert.equal(RecordingArtifacts.hasArtifactsRevisionChanged(3, 2), false);
});

test('RecordingArtifacts parses references, KBRecordingMeta, overview bold spans, and citations', () => {
  const meta = RecordingArtifacts.parseKBRecordingMeta({
    meta: {
      device: 'lark',
      started_at: '2026-12-07T09:30:00Z',
      duration: 945,
      trimmed_at: '2026-12-07T09:46:00Z'
    }
  });
  assert.ok(meta);
  assert.equal(meta.device, 'lark');
  assert.equal(meta.deviceLabelKey, 'supervision_device_lark');
  assert.equal(meta.startedAt, '2026-12-07T09:30:00Z');
  assert.equal(meta.duration, 945);
  assert.equal(meta.trimmedAt, '2026-12-07T09:46:00Z');

  assert.deepEqual(
    RecordingArtifacts.splitMinutesBoldParts('Ship release candidates and rollback gates now', ['release candidates', 'gates']),
    [
      { text: 'Ship ', bold: false },
      { text: 'release candidates', bold: true },
      { text: ' and rollback ', bold: false },
      { text: 'gates', bold: true },
      { text: ' now', bold: false }
    ]
  );

  const parsed = RecordingArtifacts.parseRecordingMinutesCitations({
    when: 'Dec 7',
    where: 'Feishu',
    attendees: ['Alex', 'Lin'],
    overview: {
      conclusions: [{ text: 'Approve rollout', strong: ['Approve'], artifact: 1 }],
      groups: [{ title: 'Infra', topics: [{ title: 'Network', bullets: [{ text: 'Use TLS', strong: ['TLS'], artifact: 2 }] }] }]
    },
    points: [{ text: 'Latency stabilized', at: 90, artifact: 2 }],
    decisions: [{ text: 'Freeze schema', who: 'Alex', at: 180, artifact: 1 }],
    open: [{ text: 'Owner for load test?', who: 'Lin', artifact: 2 }],
    references: [
      { n: 2, kind: 'image', title: 'Diagram', has_image: true, cited: true },
      { n: 1, kind: 'doc', title: 'Spec', url: 'https://example.com/spec', cited: true },
      { n: 2, kind: 'image', title: 'Duplicate' }
    ]
  });

  assert.equal(parsed.when, 'Dec 7');
  assert.equal(parsed.overview?.conclusions[0].artifact, 1);
  assert.equal(parsed.overview?.groups[0].topics[0].bullets[0].artifact, 2);
  assert.equal(parsed.points[0].artifact, 2);
  assert.equal(parsed.decisions[0].text, 'Freeze schema');
  assert.equal(parsed.decisions[0].who, 'Alex');
  assert.equal(parsed.decisions[0].artifact, 1);
  assert.equal(parsed.open[0].text, 'Owner for load test?');
  assert.deepEqual(parsed.references.map((r) => r.n), [1, 2]);
});

test('RecordingArtifacts evaluates meeting_live artifact events and evicts removed image keys', () => {
  assert.deepEqual(
    RecordingArtifacts.evaluateMeetingLiveArtifactsEvent(JSON.stringify({ type: 'hello', recording_id: 'rec-42', revs: { artifacts: 2 } }), 'rec-42', 0),
    { matched: true, isHello: true, hasArtifactsChange: false, shouldRefresh: true }
  );
  assert.deepEqual(
    RecordingArtifacts.evaluateMeetingLiveArtifactsEvent(JSON.stringify({ type: 'session_update', recording_id: 'rec-42' }), 'rec-42', 0),
    { matched: false, isHello: false, hasArtifactsChange: false, shouldRefresh: false }
  );
  assert.deepEqual(
    RecordingArtifacts.evaluateMeetingLiveArtifactsEvent(JSON.stringify({ type: 'meeting_live', recording_id: 'rec-other', changed: ['artifacts'], revs: { artifacts: 2 } }), 'rec-42', 0),
    { matched: false, isHello: false, hasArtifactsChange: false, shouldRefresh: false }
  );
  assert.deepEqual(
    RecordingArtifacts.evaluateMeetingLiveArtifactsEvent(JSON.stringify({ type: 'meeting_live', recording_id: 'REC-42', changed: ['transcript'], revs: { artifacts: 2 } }), 'rec-42', 2),
    { matched: true, isHello: false, hasArtifactsChange: false, rev: 2, shouldRefresh: false }
  );
  assert.deepEqual(
    RecordingArtifacts.evaluateMeetingLiveArtifactsEvent(JSON.stringify({ type: 'meeting_live', recording_id: 'REC-42', changed: ['artifacts'], revs: { artifacts: 3 } }), 'rec-42', 2),
    { matched: true, isHello: false, hasArtifactsChange: true, rev: 3, shouldRefresh: true }
  );
  assert.deepEqual(
    RecordingArtifacts.evaluateMeetingLiveArtifactsEvent(JSON.stringify({ type: 'meeting_live', recording_id: 'rec-42', changed: ['transcript'], revs: { artifacts: 4 } }), 'rec-42', 3),
    { matched: true, isHello: false, hasArtifactsChange: true, rev: 4, shouldRefresh: true }
  );

  const evicted = RecordingArtifacts.evictMissingArtifactImageKeys(
    [{ n: 1, hasImage: true }, { n: 2, hasImage: true }, { n: 3, hasImage: false }],
    [{ n: 1, hasImage: true }, { n: 3, hasImage: true }]
  );
  assert.deepEqual(evicted, [2]);

  const demoSamples = RecordingArtifacts.demoSampleArtifactsForRecording('demo-recording-notes');
  assert.ok(demoSamples.length > 0);
  for (const item of demoSamples) {
    if (item.url) assert.ok(item.url.startsWith('https://example.com/'));
  }
});

test('KnowledgeWorkspace loads artifacts, gracefully treats 404/gone as empty, gates refresh revs, and loads credentialed image bytes', async () => {
  const env = makeWorkspaceFixture();
  const ws = createKnowledgeWorkspace();

  await ws.open(env.client, env.row);
  assert.equal(ws.artifactsLoaded, true);
  assert.equal(ws.error, '');
  const artifactsGets = env.calls.filter((c) => c.method === 'GET' && c.path === '/api/v1/recordings/rec-42/artifacts');
  assert.equal(artifactsGets.length, 1);

  const parsed = RecordingArtifacts.parseRecordingArtifacts(ws.artifactsRaw);
  assert.deepEqual(parsed.map((a) => a.n), [1, 2]);
  const meta = RecordingArtifacts.parseKBRecordingMeta(ws.detail);
  assert.equal(meta?.deviceLabelKey, 'supervision_device_lark');

  const bytes = await ws.fetchRecordingArtifactImageBytes('rec-42', 2);
  assert.ok(bytes instanceof ArrayBuffer);
  assert.equal(bytes.byteLength, 4);
  assert.deepEqual(env.byteCalls, ['/api/v1/recordings/rec-42/artifacts/2']);

  assert.equal(await ws.fetchRecordingArtifactImageBytes('other-rec', 2), undefined);
  assert.equal(await ws.fetchRecordingArtifactImageBytes('rec-42', 0), undefined);

  env.setArtifactsHandler(async () => { throw failure(500, 'temporary_failure'); });
  assert.equal(await ws.refreshRecordingArtifacts('rec-42', 5), false);
  assert.equal(ws.hasKnownArtifactsRevision(5), false);

  env.setArtifactsHandler(async () => ({ artifacts: [{ n: 1, kind: 'doc', source: 'chat', at: 5, title: 'Recovered' }] }));
  assert.equal(await ws.refreshRecordingArtifacts('rec-42', 5), true);
  assert.equal(ws.hasKnownArtifactsRevision(5), true);
  assert.equal(await ws.refreshRecordingArtifacts('rec-42', 5), false);

  const env404 = makeWorkspaceFixture({
    artifactsHandler: async () => { throw failure(404, 'not_found'); }
  });
  const ws404 = createKnowledgeWorkspace();
  await ws404.open(env404.client, env404.row);
  assert.equal(ws404.artifactsLoaded, true);
  assert.equal(ws404.error, '');
  assert.deepEqual(RecordingArtifacts.parseRecordingArtifacts(ws404.artifactsRaw), []);
  assert.equal(ws404.detail.id, 'rec-42');
});

test('KnowledgeWorkspacePage and 4-locale wave41_meeting_artifacts.json satisfy Wave 41A wiring and hygiene invariants', () => {
  const pageSrc = readFileSync(new URL('../entry/src/main/ets/components/KnowledgeWorkspacePage.ets', import.meta.url), 'utf8');
  const artifactsSrc = readFileSync(new URL('../entry/src/main/ets/core/RecordingArtifacts.ts', import.meta.url), 'utf8');
  const workspaceSrc = readFileSync(new URL('../entry/src/main/ets/models/KnowledgeWorkspace.ets', import.meta.url), 'utf8');

  assert.equal(/@kit\.ArkUI|@ohos\./.test(artifactsSrc), false, 'RecordingArtifacts.ts must remain pure TS with zero ArkUI imports');
  assert.equal(pageSrc.includes('model.observeEvents'), true);
  assert.equal(pageSrc.includes('evaluateMeetingLiveArtifactsEvent'), true);
  assert.equal(/\/live\?parts=/.test(pageSrc), false, 'Never pass artifacts in GET .../live?parts=');
  assert.equal(/\/live\?parts=/.test(workspaceSrc), false);
  assert.equal(pageSrc.includes('recordingMetaSection'), true);
  assert.equal(pageSrc.includes('recordingArtifactsSection'), true);
  assert.equal(pageSrc.includes('minutesArtifactBadge'), true);
  assert.equal(pageSrc.includes('minutesReferencesSection'), true);
  assert.equal(pageSrc.includes('artifactImagePreviewCover'), true);
  assert.equal(pageSrc.includes('.release()'), true);
  assert.equal(pageSrc.includes('safeArtifactHttpUrl'), true);
  assert.equal(pageSrc.includes('recording_artifact_excerpt'), true);
  assert.equal(pageSrc.includes("'[M' + String(n) + '] '"), true);
  assert.equal(pageSrc.includes("'[M' + String(ref.n) + ']'"), true);
  assert.equal(pageSrc.includes('artifactRowKey('), true);
  assert.equal(pageSrc.includes('topicRowKey('), true);
  assert.equal(/bindContentCover\(\$\$this\.artifactPreviewOpen,\s*this\.artifactImagePreviewCover\(\),\s*\{[\s\S]*?onDisappear:\s*\(\)\s*=>[\s\S]*?closeArtifactImagePreview\(\)/.test(pageSrc), true);
  assert.equal(/Wire\.text\(action,\s*'text'\)[\s\S]*?parsePositiveArtifactRef\(action\)/.test(pageSrc), true);
  assert.equal(/#[0-9a-fA-F]{6,8}\b/.test(artifactsSrc), false);

  const locales = ['base', 'en_US', 'zh_CN', 'ja_JP'];
  const keySets = [];
  for (const loc of locales) {
    const raw = readFileSync(new URL(`../entry/src/main/resources/${loc}/element/wave41_meeting_artifacts.json`, import.meta.url), 'utf8');
    const json = JSON.parse(raw);
    const map = new Map();
    for (const item of json.string) {
      assert.equal(map.has(item.name), false, `duplicate key ${item.name} in ${loc}`);
      map.set(item.name, item.value);
    }
    keySets.push({ loc, map });
  }
  const baseKeys = [...keySets[0].map.keys()].sort();
  for (const { loc, map } of keySets) {
    assert.deepEqual([...map.keys()].sort(), baseKeys, `key mismatch in ${loc}`);
  }
  assert.equal(keySets.find((x) => x.loc === 'base').map.get('supervision_device_lark'), 'Feishu meeting bot');
  assert.equal(keySets.find((x) => x.loc === 'en_US').map.get('supervision_device_lark'), 'Feishu meeting bot');
  assert.equal(keySets.find((x) => x.loc === 'zh_CN').map.get('supervision_device_lark'), '飞书会议助手');
  assert.equal(keySets.find((x) => x.loc === 'ja_JP').map.get('supervision_device_lark'), 'Feishu ミーティングボット');
});
