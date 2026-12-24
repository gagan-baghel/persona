import './support/client-model-host.mjs';
import test, { after } from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { registerHooks } from 'node:module';
import { DatabaseSync } from 'node:sqlite';
import { resolveArkTSImport } from './support/arkts-import.mjs';
import { stopClientTimers } from './support/test-resources.mjs';
import { matchesHubScopeKey } from '../entry/src/main/ets/core/HubPurgeMatcher.ts';
import { feedMemoryCacheFor } from '../entry/src/main/ets/core/FeedCacheSync.ts';
import { encodeContinuationState } from '../entry/src/main/ets/core/ContinuationState.ts';
import { scopeKey } from '../entry/src/main/ets/core/Domain.ts';
import { HubAccess } from '../entry/src/main/ets/core/HubAccess.ts';
import { offlineOutboxChatKey, offlineOutboxIndexKey } from '../entry/src/main/ets/core/OfflineOutboxQueue.ts';

const root = new URL('../entry/src/main/ets/', import.meta.url);
const read = name => readFileSync(new URL(name, root), 'utf8');
const { ClientModel } = await import(new URL('models/ClientModel.ets', root));
const { HubProfile, ResourceRow } = await import(new URL('models/Wire.ets', root));
const { HttpFailure } = await import('client-boundary:../platform/HubTransport');
const { ChatDraftStore, ChatDraft, ChatOutboxEntry } = await import(new URL('models/ChatDraftStore.ets', root));

// Run the platform adapters as well as the model. Substitute only the SDK calls, not ownership or epochs.
const assets = new Map(), databases = new Map();
let beforeRead, beforeRemove, beforeOpen, failShortWrite = false, failDelete = '';
const fsyncedPaths = [];
const alias = fields => Buffer.from(fields.get('alias')).toString('hex');
const missing = () => Object.assign(new Error('not found'), { code: 24000002 });
const asset = {
  Tag: { ALIAS: 'alias', SECRET: 'secret' }, ReturnType: {}, Accessibility: {}, AuthType: {}, SyncType: {},
  async query(query) {
    const bytes = assets.get(alias(query));
    if (beforeRead) await beforeRead();
    if (!bytes) throw missing();
    return [new Map([['secret', bytes.slice()]])];
  },
  async update(query, values) {
    if (!assets.has(alias(query))) throw missing();
    assets.set(alias(query), values.get('secret').slice());
  },
  async add(values) { assets.set(alias(values), values.get('secret').slice()); },
  async remove(query) {
    if (beforeRemove) await beforeRemove();
    if (!assets.delete(alias(query))) throw missing();
  }
};
function openDatabase(_context, { name }) {
  if (!databases.has(name)) databases.set(name, new DatabaseSync(':memory:'));
  const db = databases.get(name);
  return {
    async executeSql(sql, args = []) {
      if (failDelete && sql.startsWith('DELETE') && args[0] === failDelete) throw Error('disk error');
      db.prepare(sql).run(...args);
    },
    async querySql(sql, args = []) { return this.querySqlSync(sql, args); },
    querySqlSync(sql, args = []) {
      const rows = db.prepare(sql).all(...args);
      let i = -1;
      return { goToFirstRow: () => (i = 0) < rows.length, goToNextRow: () => ++i < rows.length,
        getString: column => Object.values(rows[i])[column], close() {} };
    },
    async insert(table, { key, value }) { db.prepare(`INSERT OR REPLACE INTO ${table} VALUES (?, ?)`).run(key, value); },
    beginTransaction: () => db.exec('BEGIN IMMEDIATE'), commit: () => db.exec('COMMIT'), rollBack: () => db.exec('ROLLBACK'), close() {}
  };
}
const context = { getApplicationContext: () => ({ filesDir: 'sandbox' }) };
const locks = new Map(), fsFiles = new Map(), fdPaths = new Map();
let nextFd = 1;
const fileIo = {
  OpenMode: {},
  accessSync(path) { return fsFiles.has(path); },
  statSync(fd) {
    const bytes = fsFiles.get(fdPaths.get(fd));
    return { size: bytes ? bytes.byteLength : 0 };
  },
  openSync(path) { const fd = nextFd++; fdPaths.set(fd, path); return { fd }; },
  closeSync(file) { if (file) fdPaths.delete(file.fd); },
  async close(file) { if (file) fdPaths.delete(file.fd); },
  readSync(fd, buf) {
    const bytes = fsFiles.get(fdPaths.get(fd));
    if (!bytes) return 0;
    const view = new Uint8Array(buf);
    const len = Math.min(bytes.byteLength, view.byteLength);
    view.set(bytes.subarray(0, len));
    return len;
  },
  writeSync(fd, data, opts) {
    const bytes = typeof data === 'string'
      ? new TextEncoder().encode(data)
      : new Uint8Array(data, 0, opts?.length);
    if (failShortWrite) {
      fsFiles.set(fdPaths.get(fd), bytes.subarray(0, Math.max(0, bytes.byteLength - 1)).slice());
      return Math.max(0, bytes.byteLength - 1);
    }
    fsFiles.set(fdPaths.get(fd), bytes.slice());
    return bytes.byteLength;
  },
  fsyncSync(fd) { fsyncedPaths.push(fdPaths.get(fd)); },
  renameSync(oldPath, newPath) {
    if (!fsFiles.has(oldPath)) throw Error('ENOENT');
    fsFiles.set(newPath, fsFiles.get(oldPath));
    fsFiles.delete(oldPath);
  },
  unlinkSync(path) { fsFiles.delete(path); },
  async open(path) {
    if (beforeOpen) await beforeOpen(path);
    const fd = nextFd++; fdPaths.set(fd, path);
    const gate = Promise.withResolvers();
    return {
      fd,
      async lock(exclusive) {
        assert.equal(exclusive, true);
        const previous = locks.get(path); locks.set(path, gate.promise); await previous;
      },
      unlock() { gate.resolve(); if (locks.get(path) === gate.promise) locks.delete(path); }
    };
  }
};
const widget = {};
globalThis.wave110SDK = { openDatabase, asset, widget, fileIo };
const sdk = new Map([
  ['@kit.BasicServicesKit', 'export const screenLock = { async isScreenLocked() { return false; } };'],
  ['@kit.LocalizationKit', 'export const i18n = {};'],
  ['@kit.CoreFileKit', 'export const fileIo = globalThis.wave110SDK.fileIo;'],
  ['route-dependencies', `export const common={}, KeyCode={}, UIContext={}, util={}, photoAccessHelper={}, detectBarcode={},
    scanBarcode={}, scanCore={}, BusinessError=Error, ClientModel={}, ResourceRow={}, Wire={}, ProjectCatalog={},
    ProjectWorktree={}, NavigationContext={}, AgentReconnectRetryCoordinator={}, AgentStartBlocker={}, resolveDefaultAgentFolder={},
    Pairing={}, PairingTarget={}, PairingSsh={}, classifyUnrecognizedPairQr=()=>'phone_pair_qr_unrecognized', phonePairScanner={scanWithSystemUI:async()=>''}, phonePasswordLogin={}, isPairingAddress={}, deviceFeatures={}, urgentCallCenter={},
    nativeVoipCall={}, toastCenter={}, Haptics={}, tr={}, trError={}, formatSharedDraftText={}, formatSharedMediaUrisSummary={};`],
  ['@kit.FormKit', 'export const formBindingData = {}, formProvider = {};'],
  ['../formability/PersonaFormAbility', `export const WIDGET_PREFS_NAME='widget', WIDGET_SNAPSHOT_KEY='snapshot',
    WIDGET_FORM_IDS_KEY='ids', WIDGET_FORM_DIMS_KEY='dims';`],
  ['./WidgetSharedStore', `export const WIDGET_SHARED_DB_NAME = 'widget.db'; export const widgetSharedStore = { async update(ctx,keys,mutate) {
    const state = globalThis.wave110SDK.widget, change = mutate(state);
    Object.assign(state, change.writes); return change.result;
  } };`],
  ['../platform/Pairing', 'export class Pairing { static async reachableRoute() {} }'],
  ['../models/AgentLaunchChoices', 'export class RecentAgentSetup {} export const loadAgentSetups = () => [];'],
  ['@kit.ArkData', 'export const relationalStore = { getRdbStore: globalThis.wave110SDK.openDatabase, SecurityLevel: {}, ConflictResolution: {} };'],
  ['@kit.AbilityKit', 'export const common = {};'],
  ['@kit.ArkTS', `export const util = { generateRandomUUID: () => crypto.randomUUID(), TextEncoder: class { encodeInto(v) { return new TextEncoder().encode(v); } },
    TextDecoder: { create: (...args) => ({ decodeToString: b => new TextDecoder(...args).decode(b) }) } };`],
  ['@kit.AssetStoreKit', 'export const asset = globalThis.wave110SDK.asset;'],
  ['./ScreenCredentialStore', 'export class ScreenCredentialStore { static async forgetProfile() {} }']
]);
const hooks = registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.endsWith('/IndexRouteHelpers.ets') && specifier !== '../core/ContinuationState') {
      return { url: 'w110:route-dependencies', shortCircuit: true };
    }
    if (specifier === '../platform/HubTransport') return { url: 'client-boundary:' + specifier, shortCircuit: true };
    if (sdk.has(specifier)) return { url: 'w110:' + specifier, shortCircuit: true };
    if (context.parentURL?.endsWith('.ets') && specifier.startsWith('.')) return resolveArkTSImport(specifier, context.parentURL);
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url.startsWith('w110:')) return { format: 'module', source: sdk.get(url.slice(5)), shortCircuit: true };
    return next(url, context);
  }
});
const { LocalStore } = await import(new URL('platform/LocalStore.ets', root));
const { CredentialVault } = await import(new URL('platform/CredentialVault.ets', root));
const { Pairing } = await import('w110:../platform/Pairing');
const { HeadlessHubService } = await import(new URL('xiaoyi/HeadlessHubService.ets', root));
const share = await import(new URL('platform/ShareHandoffStore.ets', root));
const forms = await import(new URL('platform/NativeFormSync.ets', root));
const cards = await import(new URL('core/WidgetCards.ts', root));
// Distinct module instances simulate extension processes without shared static maps.
const { LocalStore: ExtensionStore } = await import(new URL('platform/LocalStore.ets#extension.ets', root));
const { CredentialVault: PeerVault } = await import(new URL('platform/CredentialVault.ets#peer.ets', root));
const { dispatchPendingContinuation } = await import(new URL('pages/IndexRouteHelpers.ets', root));
hooks.deregister();
after(() => { for (const db of databases.values()) db.close(); Reflect.deleteProperty(globalThis, 'wave110SDK'); });

const pairs = [['hub-1', 'hub-10'], ['hub_1', 'hubX1'], ['hub%', 'hub-other'], ['hub_1%test\\x', 'hubA1testx'],
  ['a:b', 'a:b:c'], ['hub\\1', 'hub1'], ['Hub', 'hub'], ['a"],"x', 'a'], ['hub-1', 'demo']];
const scope = (groupId, managerId = 'personal') => scopeKey({ groupId, managerId });
const target = owner => JSON.stringify([owner, 'session', 'machine', 'same-chat']);
const managers = ['personal', 'work', ''];
const names = ['snapshot', 'view', 'share-receipt', 'mutations', 'own-sends', 'xiaoyi', 'outbox', 'attachments', 'draft',
  'draftmedia', 'transcript', 'health:snapshot', 'health:watch:types', 'health:watch:snapshot'];
function keys(id, manager) {
  const s = scope(id, manager), t = target(s);
  return [`snapshot:${s}`, `view:${s}:navigation`, `share-receipt:${s}`, `mutations:${s}`, `mutations:${s}:op`, `own-sends:${s}`,
    `xiaoyi:${s}:push-outbox`, `xiaoyi:${s}:a2a-contexts`, `xiaoyi:${s}:hub-modules`, `outbox:${s}`, `outbox:${s}:op`,
    offlineOutboxChatKey(s, t), offlineOutboxIndexKey(s), 'attachments:' + JSON.stringify([id, manager, 'machine', 'same-chat']),
    `draft:${t}`, `draftmedia:${t}:image:0`, `transcript:${t}`, `health:snapshot:${s}:summary`, `health:watch:types:${s}`,
    `health:watch:snapshot:${s}:steps`];
}
const device = ['preferences', 'profiles', 'selection_epoch', 'hub-cleanup', 'device:id', 'device:push-device-id', 'live_view_prefs',
  'device-look', 'ui.questionCardHeight', 'phone.meeting.reminders', 'phone.meeting.transcription.wifi'];

test('writer inventory: new storage sinks or unclassified namespaces require an ownership decision', () => {
  const writers = new Set(), observed = new Set();
  // Includes adapters using backing, storage, prefs, host.local() and transaction batches. Not all
  // put() calls write LocalStore: preferences, AssetStore and the widget WAL have independent ownership.
  const scopedFiles = ['ChatDraftStore', 'ChatAttachments', 'ClientMessagingController', 'ClientConnectionController',
    'ClientModel', 'ClientSessionStore', 'ForwardTransferCleanup', 'MutationStore', 'TranscriptModel', 'NativeHealthSync', 'HeadlessHubService', 'OfflineOutboxQueue'];
  const others = ['LocalStore', 'DeviceLook', 'MeetingAudioNetwork', 'NativeMeetingServices', 'NativeLiveView', 'ReplyTranslationStore',
    'AgentSharingSheet', 'EntryBackupAbility', 'IntentSuggestionsService', 'NativeHandPreference', 'SshTunnel', 'WidgetSharedStore'];
  const nonStore = new Set(['device:', 'held:', 'local:', 'live-activity:', 'live-reply:', 'recap:', 'computer:', 'desktop:',
    'opt_in:', 'auto_workout_reports:']);
  for (const path of readdirSync(root, { recursive: true })) {
    if (!/\.(ets|ts)$/.test(path)) continue;
    const text = read(path), file = path.split('/').pop().replace(/\.[^.]+$/, '');
    if (!/\.(?:put|updateRecords)\s*\(/.test(text)) continue;
    writers.add(file);
    if (!scopedFiles.includes(file)) continue;
    for (const [, prefix] of text.matchAll(/['"`]([a-z][\w-]*(?::[a-z-]+)*:)['"`]\s*(?:\+|;)/g)) {
      if (!nonStore.has(prefix)) observed.add(prefix.slice(0, -1));
    }
    for (const [, key] of text.matchAll(/\.(?:put|updateRecords)\(\s*['"`]([^'"`]+)['"`]/g)) {
      if (!device.includes(key) && key !== 'agents-introduced-unread-hint-dismissed') observed.add(key.split(':')[0]);
    }
  }
  assert.deepEqual(writers, new Set([...scopedFiles, ...others]));
  assert.deepEqual(observed, new Set(names));
  for (const name of observed) assert.ok(keys('hub-1', 'work').some(k => k.startsWith(name + ':') && matchesHubScopeKey(k, 'hub-1')), name);
});

test('encoded first-field matching resists wildcard, delimiter, quoting, case and nested target collisions', () => {
  for (const [a, b] of pairs) for (const [id, sibling] of [[a, b], [b, a]]) {
    for (const manager of [...managers, sibling]) {
      const reserved = ['cache', 'widget', 'recording', 'push', 'continuation', 'starred', 'bgseen', 'highlights', 'relay'];
      for (const key of [...keys(id, manager), ...reserved.map(n => `${n}:${scope(id, manager)}:${sibling}`)]) {
        assert.equal(matchesHubScopeKey(key, id), true, key);
        assert.equal(matchesHubScopeKey(key, sibling), false, key);
        assert.equal(matchesHubScopeKey(key, ''), false, key);
      }
    }
    for (const key of [...device, `view:${scope(sibling)}:${scope(id)}`, `unowned:${scope(id)}`]) assert.equal(matchesHubScopeKey(key, id), false);
  }
});

async function database(t, name) {
  const local = new LocalStore(name + '.db');
  await local.open({}); t.after(() => local.close()); return local;
}
test('SQLite removes every manager and shard, including health, without hiding sibling keys or leaving peer RAM behind', async t => {
  const local = await database(t, 'collision'), peer = await database(t, 'collision');
  for (const key of device) if (key !== 'selection_epoch') await local.put(key, key === 'profiles' ? '{"active":"live"}' : 'device');
  for (const [a, b] of pairs) {
    local.allowHub(a); local.allowHub(b);
    for (const hub of [a, b]) for (const m of managers) {
      for (const k of keys(hub, m)) await peer.put(k, hub);
      feedMemoryCacheFor(peer).set(target(scope(hub, m)), hub);
    }
    const key = `view:${scope(a)}:navigation`, epoch = local.revision(key);
    const purge = local.purgeHub(a); peer.allowHub(a);
    assert.equal(await peer.get(key), ''); await purge;
    await assert.rejects(peer.put(key, 'stale', epoch), /scope_retired/);
    for (const m of managers) {
      for (const k of keys(a, m)) assert.equal(await peer.get(k), '', k);
      for (const k of keys(b, m)) assert.equal(await local.get(k), b, k);
      assert.ok(!feedMemoryCacheFor(peer).get(target(scope(a, m))));
      assert.equal(feedMemoryCacheFor(peer).get(target(scope(b, m))), b);
    }
    await peer.purgeHub(b);
  }
  assert.deepEqual(new Set(await local.keys()), new Set(device));
});

test('failed transaction cannot expose a partial purge through allowHub; a retry completes it', async t => {
  const local = await database(t, 'rollback'), rows = keys('a:b', 'work');
  for (const key of rows) await local.put(key, 'private');
  failDelete = rows[2];
  try { await assert.rejects(local.purgeHub('a:b'), /disk error/); } finally { failDelete = ''; }
  local.allowHub('a:b');
  assert.equal(databases.get('rollback.db').prepare('SELECT count(*) AS n FROM client_state').get().n, rows.length);
  assert.equal(await local.get(rows[0]), '');
  await local.purgeHub('a:b'); local.allowHub('a:b'); assert.deepEqual(await local.keys(), []);
});

test('AssetStore rejects ambiguous aliases and suppresses reads that overlap removal or repair', async () => {
  const vault = new CredentialVault(context), peer = new CredentialVault(context);
  for (const id of [undefined, '', ' ', '\t', '\u3000', '\ud800']) {
    await assert.rejects(vault.get(id), /invalid_hub_id/);
    await assert.rejects(vault.put(id, 'fixture'), /invalid_hub_id/);
    await assert.rejects(vault.remove(id, true), /invalid_hub_id/);
  }
  for (const [a, b] of pairs) {
    await vault.put(a, 'first'); await peer.put(b, 'second');
    const gate = Promise.withResolvers(), entered = Promise.withResolvers();
    beforeRead = async () => { entered.resolve(); await gate.promise; };
    let delivered = false;
    const stale = peer.get(a, () => { delivered = true; });
    await entered.promise; beforeRead = undefined;
    await vault.remove(a); await peer.put(a, 'replacement'); gate.resolve();
    assert.equal(await stale, null); assert.equal(delivered, false);
    assert.equal(await vault.get(a), 'replacement'); assert.equal(await vault.get(b), 'second');
    const pending = peer.put(a, 'in-flight'); await vault.remove(a); await pending;
    assert.equal(await peer.get(a), null); await peer.remove(b);
  }
  await vault.put('hub-1', 'old'); beforeRemove = () => { throw Error('locked'); };
  try { await assert.rejects(peer.remove('hub-1'), /storage_unavailable/); } finally { beforeRemove = undefined; }
  assert.equal(await vault.get('hub-1'), null); await peer.remove('hub-1');
});

test('legacy plain and protected pairings stay readable and rotate atomically on the next put', async () => {
  const vault = new CredentialVault(context), id = 'legacy-pair';
  const alias = Buffer.from('persona.harmony.device-token.v1:' + id).toString('hex');
  const access = HubAccess.fromInput('https://example.invalid', 'fixture-id', 'fixture-value');
  for (const edge of [undefined, access]) {
    assets.set(alias, new TextEncoder().encode(edge ? edge.protect('prior') : 'prior'));
    const prior = await vault.pairingGeneration(id);
    let restored;
    assert.equal(await vault.get(id, value => { restored = value; }, prior), 'prior');
    assert.deepEqual(restored, edge);
    await vault.put(id, 'next', edge);
    assert.equal(await vault.get(id, undefined, prior), null);
    assert.equal(await vault.get(id, value => { restored = value; }), 'next');
    assert.deepEqual(restored, edge);
    assert.equal(await vault.removeIfMatches(id, 'next', await vault.pairingGeneration(id)), 'removed');
  }
});

function profile(id, manager = 'personal') {
  const p = new HubProfile(id); p.hubId = id; p.manager = manager; return p;
}
function client(t, local) {
  const model = new ClientModel(local);
  model.vault = new CredentialVault(context); model.profiles = [profile('hub-1'), profile('hub-10')];
  model.profile = model.profiles[0]; model.connected = true;
  t.after(() => stopClientTimers(model)); return model;
}

test('rapid manager, Hub and Demo changes cannot mix drafts, forwarded payloads, outbox rows or metadata', async t => {
  const local = await database(t, 'drafts'), store = new ChatDraftStore(local), model = client(t, local);
  const owners = [scope('hub-1'), scope('hub-1', 'work'), scope('hub-10'), scope('demo', 'demo')];
  const image = { id: '01234567-89ab-cdef-0123-456789abcdef', item: 'message', mime: 'image/png' };
  for (const s of owners) {
    await store.save(target(s), Object.assign(new ChatDraft(), { text: s }));
    await store.appendForwards(target(s), [{ kind: 'forward', msg: image.item }], [{ ...image, data: s }], 'transfer', () => true);
    await store.stage(s, Object.assign(new ChatOutboxEntry(), { id: 'op', target: target(s), text: s }));
  }
  await assert.rejects(store.stage(owners[0], Object.assign(new ChatOutboxEntry(), { id: 'other', target: target(owners[1]) })), /scope_retired/);
  await assert.rejects(store.saveShare(target(owners[1]), new ChatDraft(), owners[2], 'receipt', Date.now() + 60000), /scope_retired/);
  const rounds = Array.from({ length: 25 }, () => [...owners, owners[0]]).flat();
  await Promise.all(rounds.map(async s => {
    const draft = await store.read(target(s)); assert.equal(draft.text, s);
    assert.equal((await store.forwardedImages(target(s), draft.context, 1, () => true))[0].data, s);
    assert.deepEqual((await store.list(s)).map(r => r.text), [s]);
  }));
  const health = model.healthSnapshotBacking(), healthKey = 'health:watch:types:' + owners[0];
  await health.put(healthKey, 'private');
  model.messageCardReplies.set('same', 'private'); model.detail = 'private';
  await model.useDemo(); assert.equal(model.detail, ''); assert.equal(model.messageCardReplies.size, 0);
  assert.equal(await health.get(healthKey), '');
  await assert.rejects(model.healthSnapshotBacking().put('health:watch:types:' + model.scope(), 'demo'), /scope_retired/);
  await model.clearOnDemo();
  await local.purgeHub('hub-1'); local.allowHub('hub-1');
  for (const s of owners.slice(0, 2)) {
    assert.equal((await store.read(target(s))).text, ''); assert.deepEqual(await store.list(s), []);
    assert.equal(await store.removeForwardTransfer(target(s), 'transfer'), undefined);
  }
  assert.equal((await store.read(target(owners[2]))).text, owners[2]);
  assert.equal((await store.list(owners[2])).length, 1);
});

test('forget fans out by profile, including inactive health consent, side views, push, share and background cursors', async t => {
  const local = await database(t, 'forget'), model = client(t, local), a = 'hub-1', b = 'hub-10';
  const retained = new Map(), calls = [];
  const { preferences } = await import('client-boundary:@kit.ArkData');
  const { nativePushKit } = await import('client-boundary:../platform/NativePushKit');
  t.mock.method(preferences, 'getPreferences', async () => ({ getAllSync: () => Object.fromEntries(retained),
    deleteSync: k => retained.delete(k), flush: async () => {} }));
  t.mock.method(nativePushKit, 'forgetHub', id => calls.push(['push', id]));
  const destinations = [['./ChatAttachments', 'ChatAttachments', 'forgetHub'], ['./KnowledgeRecording', 'KnowledgeRecording', 'forgetProfile'],
    ['../platform/NativeNotifications', 'nativeNotifications', 'clear'], ['../platform/NativeLiveView', 'nativeLiveView', 'stopNow']];
  for (const [file, name, method] of destinations) {
    const adapter = (await import('client-boundary:' + file))[name];
    t.mock.method(adapter, method, async (...args) => calls.push([name, args[name === 'ChatAttachments' ? 1 : 0]]));
  }
  model.context = {}; model.pendingShareTodo = { targetProfileId: b };
  model.pendingShareHandoff = { envelope: { targetProfileId: b }, release: () => assert.fail('sibling release') };
  model.setPendingContinuationDraft(a, 'machine', 'chat', 'private');
  const side = client(t, local); side.directoryParent = model; side.draft = 'private'; side.sessions = [new ResourceRow('secret')];
  model.sideViews.add(side);
  const seen = '2026-01-01T00:00:00Z';
  for (const id of [a, b]) {
    await model.vault.put(id, id);
    model.backgroundSeenStore.merge(id, 'work', { main_seen_by_session: { same: seen } });
    for (const m of managers) {
      for (const prefix of ['opt_in:', 'auto_workout_reports:']) retained.set(prefix + scope(id, m), true);
      for (const k of keys(id, m)) await local.put(k, id);
    }
  }
  await model.forgetProfile(a); local.allowHub(a);
  assert.equal(model.pendingShareTodo.targetProfileId, b); assert.equal(model.pendingShareHandoff.envelope.targetProfileId, b);
  assert.equal(model.pendingContinuationDraft, undefined); assert.equal(side.retired, true); assert.equal(side.draft, ''); assert.deepEqual(side.sessions, []);
  assert.equal(model.backgroundSeenStore.mainSeenForSession(a, 'work', 'same'), '');
  assert.equal(model.backgroundSeenStore.mainSeenForSession(b, 'work', 'same'), seen);
  assert.equal(await model.vault.get(a), null); assert.equal(await model.vault.get(b), b);
  assert.equal(retained.size, managers.length * 2);
  for (const m of managers) {
    assert.ok(retained.has('opt_in:' + scope(b, m)) && retained.has('auto_workout_reports:' + scope(b, m)));
    for (const k of keys(a, m)) assert.equal(await local.get(k), '', k);
    for (const k of keys(b, m)) assert.equal(await local.get(k), b, k);
  }
  assert.deepEqual(new Set(calls.map(([name]) => name)), new Set(['push', ...destinations.map(d => d[1])]));
  assert.ok(calls.every(([, id]) => id === a));
  const entry = read('entryability/EntryAbility.ets');
  for (const call of ['clearHomeShortcutsOnForget(hubId,', 'prunePendingWidgetTogglesForHub(context, hubId)',
    'cancelWorkSchedulerOnForget(hubId,', 'pushInvalidationCoordinator.clearOwner(hubId)', 'purgeShareHandoffsForHub(context, hubId,']) {
    assert.ok(entry.includes(call), call);
  }
});

test('401 retires live projections only after AssetStore confirms removal; stale, edge, 403 and Demo failures preserve the other alias', async t => {
  const local = await database(t, 'auth'), model = client(t, local);
  const [a, b] = model.profiles, peer = new CredentialVault(context);
  await model.vault.put(a.id, 'first'); await model.vault.put(b.id, 'second');
  for (const e of [new HttpFailure(403), new HttpFailure(401, 'cloudflare_access_required')]) model.reportError(e);
  assert.equal(await peer.get(a.id), 'first');
  const work = client(t, local); work.profile = profile(a.id, 'work'); work.detached = true; work.directoryParent = model;
  model.sessionToken = 'older'; work.sessionToken = 'first'; work.sessionGeneration = await peer.pairingGeneration(a.id);
  model.views.set(work.scope(), work); model.draft = 'private'; model.sessions = [new ResourceRow('same')];
  model.selected = model.sessions[0]; model.messages = [{ id: 'private' }]; model.repository = { close() {} };
  model.countsViews = { [a.id]: { personal: {} }, [b.id]: { personal: {} } };
  const epoch = model.connectionGeneration(), gate = Promise.withResolvers(), entered = Promise.withResolvers();
  beforeRemove = () => { entered.resolve(); return gate.promise; };
  try {
    work.failure(new HttpFailure(401, 'unauthorized'));
    await entered.promise;
    assert.equal(model.draft, 'private'); assert.equal(work.retired, false);
    assert.equal(model.pairingRequired, false); assert.equal(model.connectionGeneration(), epoch);
  } finally { beforeRemove = undefined; gate.resolve(); }
  assert.equal(await peer.get(a.id), null);
  await new Promise(setImmediate);
  assert.equal(model.connected, false); assert.equal(model.repository, undefined); assert.equal(model.draft, '');
  assert.equal(model.owns(epoch, scope(a.id)), false); assert.deepEqual(model.sessions, []); assert.deepEqual(model.messages, []);
  assert.deepEqual(Object.keys(model.countsViews), [b.id]);
  assert.equal(work.retired, true); assert.equal(model.workspaceStatus(a), 'workspace_pair_again');
  assert.equal(await peer.get(b.id), 'second');
  await peer.put(a.id, 'repaired'); work.reportError(new HttpFailure(401)); assert.equal(await peer.get(a.id), 'repaired');
  const stale = Promise.withResolvers(); model.transcript = { older: () => stale.promise, close() {} };
  const older = model.loadOlder(); model.transcript = undefined; model.profile = b;
  stale.reject(new HttpFailure(401)); assert.equal(await older, false); assert.equal(await peer.get(b.id), 'second');
  await model.useDemo(); model.reportError(new HttpFailure(401)); assert.equal(await peer.get(b.id), 'second');
  await model.clearOnDemo();
});


test('switching the real client A/personal → A/work → B/personal → Demo → A retires each previous owner', async t => {
  const local = await database(t, 'switch'), model = client(t, local);
  model.foreground = false; // Local/offline projection only: never start a socket.
  const store = new ChatDraftStore(local), profiles = [profile('hub-1'), profile('hub-1', 'work'), profile('hub-10')];
  for (const p of profiles) {
    const s = scope(p.id, p.manager);
    await store.save(target(s), Object.assign(new ChatDraft(), { text: s, revision: s }));
  }
  for (let iteration = 0; iteration < 8; iteration++) {
    for (const p of profiles) {
      const old = model.connectionGeneration(), previous = model.scope();
      await model.selectProfile(p); assert.equal(model.owns(old, previous), false);
      assert.equal(model.draft, ''); assert.equal(model.sourceContext, ''); assert.equal(model.messageSideRequests.size, 0);
      const row = new ResourceRow('same-chat', 'Chat', 'session'); row.machine = 'machine';
      await model.select(row, false); assert.equal(model.draft, scope(p.id, p.manager));
      model.messageSideRequests.set('same', model.scope());
    }
    await model.useDemo(); assert.equal(model.draft, ''); assert.equal(model.messageSideRequests.size, 0);
  }
  await model.selectProfile(profiles[0]); assert.equal(model.scope(), scope('hub-1'));
});

test('a late unowned 401 needs an authenticated rejection from the current generation', async t => {
  const local = await database(t, 'late'), model = client(t, local), vault = model.vault;
  const id = model.profile.id; await vault.put(id, 'current');
  const check = Promise.withResolvers();
  model.repository = { transport: { request: () => check.promise }, close() {} };
  model.reportError(new HttpFailure(401, 'unauthorized'));
  model.advanceConnection(); check.reject(new HttpFailure(401, 'unauthorized')); await new Promise(setImmediate);
  assert.equal(await vault.get(id), 'current');
  model.repository.transport.request = async () => '{}'; model.reportError(new HttpFailure(401, 'unauthorized'));
  await new Promise(setImmediate); assert.equal(await vault.get(id), 'current');
  model.sessionToken = 'current'; model.sessionGeneration = await model.vault.pairingGeneration(id);
  model.repository.transport.request = async () => { throw new HttpFailure(401, 'expired_token'); };
  model.reportError(new HttpFailure(401, 'unauthorized')); await new Promise(setImmediate);
  assert.equal(await vault.get(id), null); assert.equal(model.connected, false);
  await assert.rejects(model.select(new ResourceRow('same-chat')), /request_updated/);
});

test('widget presentation clear after scoped prune cannot discard pending work for another Hub', async () => {
  const actions = ['hub-1', 'hub-10'].map(profileId => ({ profileId, managerId: 'work', todoId: 'same', done: true,
    queuedAt: Date.now(), demoMode: false }));
  const k = cards.WIDGET_STORE_PENDING_TOGGLES_KEY;
  widget[k] = cards.serializePendingTodoToggles(actions);
  await forms.prunePendingWidgetTogglesForHub({}, 'hub-1'); await forms.clearWidgetSnapshot({});
  assert.deepEqual(cards.parsePendingTodoToggles(widget[k]), actions.slice(1));
});

test('XiaoYi never substitutes the first sibling, dispatches a retired connection, or revokes a newer alias', async t => {
  const local = await database(t, 'headless'), service = new HeadlessHubService(context, 'headless.db');
  t.after(() => service.close());
  const a = profile('hub-1'), b = profile('hub-10');
  a.baseUrl = b.baseUrl = 'https://example.invalid/';
  await local.put('profiles', JSON.stringify({ active: 'gone', profiles: [b] }));
  await assert.rejects(service.loadActiveProfile(), e => e.code === 'xiaoyi_not_paired');
  await local.put('profiles', JSON.stringify({ active: a.id, profiles: [a, b] }));
  await service.vault.put(a.id, 'first'); await service.vault.put(b.id, 'second');
  const conn = await service.openConnection(), pending = Promise.withResolvers(), dispatched = Promise.withResolvers();
  let requests = 0;
  conn.transport.request = () => { requests++; dispatched.resolve(); return pending.promise; };
  const old = service.requestJson(conn, '/api/v1/managers');
  await dispatched.promise;
  await service.vault.put(a.id, 'repaired'); pending.reject(new HttpFailure(401, 'unauthorized'));
  await assert.rejects(old, e => e.code === 'xiaoyi_auth_expired');
  await assert.rejects(service.requestJson(conn, '/api/v1/managers')); assert.equal(requests, 1);
  assert.equal(await service.vault.get(a.id), 'repaired');
  const current = await service.openConnection();
  current.transport.request = async () => { throw new HttpFailure(401, 'unauthorized'); };
  await assert.rejects(service.requestJson(current, '/api/v1/managers'));
  assert.equal(await service.vault.get(a.id), null); assert.equal(await service.vault.get(b.id), 'second');
});


test('an anonymous route-probe rejection cannot erase an alias; the single-route authenticated roster can', async t => {
  const model = client(t, await database(t, 'dial'));
  const id = model.profile.id;
  model.repository = undefined; model.connected = false;
  await model.vault.put(id, 'current');
  model.profile.addresses = ['https://example.invalid/'];
  model.connectionFailure(new HttpFailure(401, 'unauthorized'), true);
  assert.equal(await model.vault.get(id), 'current');
  model.profile.addresses = []; model.sessionToken = 'current'; model.sessionGeneration = await model.vault.pairingGeneration(id);
  model.connectionFailure(new HttpFailure(401, 'unauthorized'));
  assert.equal(await model.vault.get(id), null);
});


test('share targets and headless launches never fall through from Demo or a missing active profile', async t => {
  const local = await database(t, 'persona'), model = client(t, local), service = new HeadlessHubService(context);
  t.after(() => service.close());
  globalThis.canIUse = () => true; t.after(() => Reflect.deleteProperty(globalThis, 'canIUse'));
  for (const p of model.profiles) p.baseUrl = 'https://example.invalid/';
  const picker = async () => (await share.loadShareTargetsFromLocalStore({}))[0].profileId;
  await model.saveProfiles(); assert.equal(await picker(), model.profile.id);
  await model.useDemo(); await local.keys();
  assert.equal(await picker(), '');
  await assert.rejects(service.loadActiveProfile('hub-1'), e => e.code === 'xiaoyi_not_paired');
  await local.put('profiles', JSON.stringify({ active: 'missing', profiles: model.profiles }));
  assert.equal(await picker(), ''); await model.clearOnDemo();
});

test('health preferences distinguish overflow owners and managers and forget ambiguous legacy truncations', async t => {
  const { preferences } = await import('client-boundary:@kit.ArkData');
  const retained = new Map();
  t.mock.method(preferences, 'getPreferences', async () => ({
    get: async (key, fallback) => retained.get(key) ?? fallback,
    put: async (key, value) => retained.set(key, value), getAllSync: () => Object.fromEntries(retained),
    deleteSync: key => retained.delete(key), flush: async () => {}
  }));
  const adapter = registerHooks({
    resolve(specifier, context, next) {
      if (specifier === '@kit.ArkData') return { url: 'client-boundary:' + specifier, shortCircuit: true };
      if (specifier === '@kit.HealthServiceKit' || specifier === '@kit.AbilityKit') {
        return { url: 'data:text/javascript,export const healthStore = {}, common = {};', shortCircuit: true };
      }
      if (context.parentURL?.endsWith('/NativeHealthSync.ets')) return resolveArkTSImport(specifier, context.parentURL);
      return next(specifier, context);
    }
  });
  const { nativeHealthSync: sync } = await import(new URL('platform/NativeHealthSync.ets', root)).finally(() => adapter.deregister());
  const local = await database(t, 'health-overflow'), model = client(t, local), context = {};
  const sibling = 'x'.repeat(127) + 'B', manager = 'm'.repeat(140);
  model.context = context;
  model.profile = profile(sibling);
  const owners = [124, 125, 126, 127, 128].map(n => 'x'.repeat(n - 1) + 'A').concat('short');
  model.profiles = [model.profile, ...owners.map(id => profile(id))];
  const siblingScope = scope(sibling, manager);
  // Missing v2 consent must not turn an old explicit refusal into a locked-phone read.
  const legacy = 'opt_in:' + siblingScope.slice(0, 128);
  retained.set(legacy, false);
  t.mock.method(sync, 'isCapable', () => true);
  const status = t.mock.method(sync, 'checkStatus', async () => 'unauthorized');
  assert.equal(await sync.refreshLockedSnapshotIfStale(context, local, Date.now(), siblingScope), false);
  assert.equal(status.mock.callCount(), 0);
  for (const [setter, getter, prefix] of [['setOptIn', 'isOptedIn', 'opt_in:'],
    ['setAutoWorkoutReportsEnabled', 'isAutoWorkoutReportsEnabled', 'auto_workout_reports:']]) {
    for (const id of owners) {
      const s = scope(id, manager);
      retained.set(prefix + s.slice(0, 128), true);
      assert.equal(await sync[getter](context, s), false, 'a legacy truncation cannot authorize the new scope');
      assert.equal(await sync[setter](context, s, true), true);
      assert.equal(await sync[getter](context, s), true);
      assert.equal(await sync[getter](context, scope(id, manager + '2')), false);
      assert.equal(await sync[getter](context, siblingScope), false);
    }
    assert.equal(await sync[setter](context, siblingScope, true), true);
  }
  for (const id of owners) await model.forgetProfile(id);
  assert.equal(retained.size, 2);
  assert.equal(await sync.isOptedIn(context, siblingScope), true);
  assert.equal(await sync.isAutoWorkoutReportsEnabled(context, siblingScope), true);
});

test('forget with no open handle commits before returning and never reports a RAM-only purge as complete', async t => {
  const name = 'closed-forget.db', local = new LocalStore(name), owner = 'closed-owner';
  const key = `snapshot:${scope(owner)}`, sibling = `snapshot:${scope(owner + '-other')}`;
  await local.open({}); await local.put(key, 'old'); await local.put(sibling, 'keep'); await local.close();
  const db = databases.get(name), persisted = () => db.prepare('SELECT value FROM client_state WHERE key = ?').get(key)?.value;
  const cold = new LocalStore(name);
  await assert.rejects(cold.purgeHub(owner), /storage_unavailable/);
  failDelete = key;
  try { await assert.rejects(local.purgeHub(owner), /disk error/); } finally { failDelete = ''; }
  assert.equal(persisted(), 'old');
  await local.purgeHub(owner);
  assert.equal(persisted(), undefined, 'no subsequent open or in-memory fence is needed to hide the old row');
  const fresh = await database(t, 'closed-forget'); fresh.allowHub(owner);
  assert.equal(await fresh.get(key), ''); assert.equal(await fresh.get(sibling), 'keep');
  await fresh.put(key, 'new'); assert.equal(await fresh.get(key), 'new');
});

test('legacy share drafts need independent ownership proof on first open and again at forget', async t => {
  const name = 'legacy-drafts.db', a = scope('legacy-a'), b = scope('legacy-b', 'work');
  const owned = (owner, chat) => 'draft:' + JSON.stringify([owner, 'conversation', '', chat]);
  const seed = openDatabase({}, { name });
  await seed.executeSql('CREATE TABLE client_state (key TEXT PRIMARY KEY, value TEXT NOT NULL)');
  const put = (key, value) => seed.insert('client_state', { key, value: JSON.stringify(value) });
  await put('profiles', { active: 'legacy-a' });
  await put('draft:ambiguous', { text: 'private', context: b, revision: 'old' });
  await put('draft:malformed', { text: 'private', scope: '["legacy-b"]' });
  await put('draft:recover', { text: 'saved', scope: b });
  await put('draft:changed', { text: 'old', scope: a });
  await put(owned(a, 'changed'), { text: 'new' });
  await seed.close();
  const local = await database(t, 'legacy-drafts'), drafts = new ChatDraftStore(local);
  assert.deepEqual(new Set(await local.keys()), new Set(['profiles', owned(b, 'recover'), owned(a, 'changed')]));
  assert.equal((await drafts.read(owned(b, 'recover').slice(6))).text, 'saved');
  assert.equal((await drafts.read(owned(a, 'changed').slice(6))).text, 'new');
  await drafts.saveShare('main', new ChatDraft(), b, 'receipt', Date.now() + 60000);
  assert.ok(await local.get(owned(b, 'main'))); assert.equal(await local.get('draft:main'), '');
  // An older writer arrives after the one-time migration. Purge must clean it in the same transaction.
  await local.put('draft:late', JSON.stringify({ text: 'ambiguous' }));
  await local.put('draft:late-a', JSON.stringify({ text: 'remove', scope: a }));
  await local.put('draft:late-b', JSON.stringify({ text: 'preserve', scope: b }));
  await local.purgeHub('legacy-a'); local.allowHub('legacy-a');
  assert.deepEqual(new Set(await local.keys()), new Set(['profiles', owned(b, 'recover'), owned(b, 'main'),
    'share-receipt:' + b, owned(b, 'late-b')]));
});

async function headlessFixture(t, name, isolated = false) {
  const local = await database(t, name), model = client(t, local);
  const service = new HeadlessHubService(context, name + '.db');
  if (isolated) service.local = new ExtensionStore(name + '.db');
  t.after(() => service.close());
  model.profile.baseUrl = 'https://example.invalid/';
  await model.saveProfiles(); await model.vault.put(model.profile.id, 'first');
  const conn = await service.openConnection();
  return { local, model, service, conn, key: service.pushOutboxKey(conn.scope) };
}

test('a transient push failure after revocation never reaches retry admission', async t => {
  const { local, model, service, conn, key } = await headlessFixture(t, 'push-revoked');
  service.openConnection = async () => conn;
  conn.transport.request = async () => {
    await model.vault.remove(model.profile.id);
    throw new HttpFailure(503);
  };
  const saved = t.mock.method(service, 'saveOutbox');
  await assert.rejects(service.pushSubscriptionItem('news', 'private'), e => e.code === 'xiaoyi_auth_expired');
  assert.equal(saved.mock.callCount(), 0); assert.equal(await local.get(key), '');
});

test('a current push can queue and drain, but Demo committed ahead of its write blocks retry', async t => {
  const { local, model, service, conn, key } = await headlessFixture(t, 'push-demo');
  service.openConnection = async () => conn;
  const offline = async () => { throw new HttpFailure(503); };
  conn.transport.request = offline;
  assert.equal((await service.pushSubscriptionItem('news', 'private')).status, 'queued');
  assert.equal(JSON.parse(await local.get(key))[0].body, 'private');
  conn.transport.request = async () => '{}';
  assert.equal((await service.pushSubscriptionItem('news', 'next')).status, 'sent');
  assert.equal(await local.get(key), '');
  conn.transport.request = offline;
  const write = service.local.updateRecords.bind(service.local);
  service.local.updateRecords = async (...args) => {
    await model.useDemo();
    return write(...args);
  };
  await assert.rejects(service.pushSubscriptionItem('news', 'late'), /scope_retired/);
  assert.equal(model.demo, true); assert.equal(await local.get(key), '');
});

test('both a successful drain and a retry roll back if the credential changes during the transaction', async t => {
  for (const retry of [true, false]) {
    const { local, model, service, conn, key } = await headlessFixture(t, 'push-write-' + retry);
    const original = JSON.stringify([{ key: 'existing', body: 'prior', createdAtMs: Date.now() }]);
    await local.put(key, original);
    service.openConnection = async () => conn;
    conn.transport.request = async () => { if (retry) throw new HttpFailure(503); return '{}'; };
    const db = service.local.store, execute = db.executeSql.bind(db);
    let mutated = false;
    db.executeSql = async (sql, args) => {
      await execute(sql, args);
      if (args[0] === key) {
        mutated = true;
        await model.vault.put(model.profile.id, 'replacement');
      }
    };
    await assert.rejects(service.pushSubscriptionItem('news', 'private'));
    assert.ok(mutated); assert.equal(await local.get(key), original);
  }
});

test('Demo waits for durable selection and leaves the current session intact if the commit fails', async t => {
  const { model, service, local } = await headlessFixture(t, 'demo-failed');
  const original = model.profile, epoch = model.connectionGeneration(), prior = await local.profileSelection();
  model.draft = 'unsent';
  const gate = Promise.withResolvers(), entered = Promise.withResolvers();
  t.mock.method(local.store, 'commit', async () => { entered.resolve(); await gate.promise; throw Error('disk full'); });
  const switching = model.useDemo();
  await entered.promise;
  assert.equal(model.demo, false); assert.equal(model.profile, original);
  gate.resolve(); await switching;
  assert.equal(model.demo, false); assert.equal(model.connected, true); assert.equal(model.error, 'cache_unavailable');
  assert.equal(model.profile, original); assert.equal(model.draft, 'unsent'); assert.equal(model.connectionGeneration(), epoch);
  assert.equal((await service.loadActiveProfile()).id, original.id);
  assert.deepEqual(await local.profileSelection(), prior);
});

test('Demo fences pre-opened XiaoYi dispatch, late results and queued writes, even after switching back', async t => {
  const { model, service, local, conn, key } = await headlessFixture(t, 'demo-headless');
  const original = model.profile, before = await local.get('profiles');
  const gate = Promise.withResolvers(), entered = Promise.withResolvers();
  const request = t.mock.method(conn.transport, 'request', () => { entered.resolve(); return gate.promise; });
  const inflight = service.requestJson(conn, '/api/v1/managers');
  await entered.promise;
  await model.useDemo(); assert.equal(model.demo, true);
  gate.resolve('{}'); await assert.rejects(inflight, e => e.code === 'xiaoyi_auth_expired');
  await assert.rejects(service.requestJson(conn, '/api/v1/managers'));
  await assert.rejects(service.saveOutbox(conn, [{ key: 'stale' }]));
  await service.saveStoredHubModules(conn, ['private']);
  assert.equal(await local.get(service.hubModulesKey(original.id)), ''); assert.equal(await local.get(key), '');
  await assert.rejects(service.openConnection(original.id), e => e.code === 'xiaoyi_not_paired');
  model.foreground = false; await model.selectProfile(original);
  assert.equal(await local.get('profiles'), before);
  await assert.rejects(service.requestJson(conn, '/api/v1/managers'));
  assert.equal(request.mock.callCount(), 1); assert.equal(await model.vault.get(original.id), 'first');
});

test('a profiles change outside this process blocks both dispatch and transaction admission', async t => {
  const { service, conn, local, key } = await headlessFixture(t, 'cross-process');
  const request = t.mock.method(conn.transport, 'request', async () => '{}');
  const db = databases.get('cross-process.db');
  db.prepare('UPDATE client_state SET value = ? WHERE key = ?').run(JSON.stringify({ active: 'demo' }), 'profiles');
  await assert.rejects(service.requestJson(conn, '/api/v1/managers'));
  await assert.rejects(service.saveOutbox(conn, [{ key: 'stale' }]), /request_updated/);
  assert.equal(request.mock.callCount(), 0); assert.equal(await local.get(key), '');
});

test('an isolated extension rejects a pre-Demo response and write after live → Demo → identical live', async t => {
  const { model, service, local, conn, key } = await headlessFixture(t, 'epoch-round-trip', true);
  const live = model.profile, before = await local.profileSelection();
  conn.transport.request = async () => {
    await model.useDemo(); assert.equal(model.demo, true);
    model.foreground = false; await model.selectProfile(live);
    return '{}';
  };
  await assert.rejects(service.requestJson(conn, '/api/v1/managers'), e => e.code === 'xiaoyi_auth_expired');
  const after = await service.local.profileSelection();
  assert.equal(after.registry, before.registry);
  assert.equal(Number(after.selectionEpoch), Number(before.selectionEpoch) + 2);
  await assert.rejects(service.saveOutbox(conn, [{ key: 'stale' }]), /scope_retired/);
  assert.equal(await local.get(key), '');
});

test('the selection epoch follows manager round trips, not labels or address edits', async t => {
  const { model, service, conn, local } = await headlessFixture(t, 'manager-round-trip', true);
  const before = await local.profileSelection(); model.foreground = false;
  await model.selectManager('work'); await model.selectManager('personal');
  assert.equal((await local.profileSelection()).registry, before.registry);
  await assert.rejects(service.saveOutbox(conn, []), /scope_retired/);
});

test('each staggered route probe checks the durable selection before admission', async t => {
  const { model, service } = await headlessFixture(t, 'probe-epoch', true);
  model.profile.viaAddresses = ['https://relay.invalid/']; await model.saveProfiles();
  const probes = [];
  t.mock.method(Pairing, 'reachableRoute', async (_url, _addresses, _via, _id, _pin, admit) => {
    probes.push(admit()); await model.useDemo(); probes.push(admit());
    throw Error('request_updated');
  });
  await service.openConnection(); assert.deepEqual(probes, [true, false]);
});

test('a no-op and inactive rename preserve POST success and write admission; a route edit does not', async t => {
  const { model, service, local, conn, key } = await headlessFixture(t, 'post-rename');
  const prior = await local.profileSelection();
  conn.transport.request = async (_path, method) => {
    assert.equal(method, 'POST');
    await model.saveProfiles(); await model.renameWorkspace(model.profiles[1], 'Other');
    return '{"sent":true}';
  };
  assert.deepEqual(await service.requestJson(conn, '/api/v1/subscriptions/-/push', 'POST', {}), { sent: true });
  const after = await local.profileSelection();
  assert.notEqual(after.registry, prior.registry); assert.equal(after.selectionEpoch, prior.selectionEpoch);
  await service.saveOutbox(conn, [{ key: 'kept' }]);
  model.profile.viaAddresses = ['https://relay.invalid/']; await model.saveProfiles();
  assert.equal((await local.profileSelection()).selectionEpoch, prior.selectionEpoch);
  await assert.rejects(service.requestJson(conn, '/api/v1/managers'), e => e.code === 'xiaoyi_auth_expired');
  await assert.rejects(service.saveOutbox(conn, []), /request_updated/);
  assert.equal(JSON.parse(await local.get(key))[0].key, 'kept');
});

test('a 401 cannot revoke a new credential installed by a process with independent vault revisions', async t => {
  const { model, service, conn } = await headlessFixture(t, 'peer-repair');
  const id = conn.profile.id, peer = new PeerVault(context), revision = service.vault.revision(id);
  const remove = service.vault.removeIfMatches.bind(service.vault);
  t.mock.method(service.vault, 'removeIfMatches', async (...args) => {
    await peer.put(id, 'replacement'); // After ownership validation, before vault admission.
    return remove(...args);
  });
  conn.transport.request = async () => { throw new HttpFailure(401); };
  await assert.rejects(service.requestJson(conn, '/api/v1/managers'));
  assert.equal(await service.vault.get(id), 'replacement');
  model.sessionToken = 'first'; model.sessionGeneration = conn.pairingGeneration; model.failure(new HttpFailure(401));
  assert.equal(await model.vault.get(id), 'replacement');
  await new Promise(setImmediate);
  assert.equal(model.pairingRequired, false); assert.equal(service.vault.revision(id), revision);
});

test('an identical token reissued after selection cannot be revoked by either stale 401', async t => {
  const { model, service, conn } = await headlessFixture(t, 'same-token-401');
  const id = conn.profile.id, peer = new PeerVault(context), token = conn.usedToken;
  const revoked = t.mock.method(model, 'revokePairing'), reconnect = t.mock.method(model, 'scheduleReconnect', () => {});
  const remove = service.vault.removeIfMatches.bind(service.vault);
  let headlessOutcome;
  t.mock.method(service.vault, 'removeIfMatches', async (...args) => {
    await peer.put(id, token); // After checkCurrent, before lock admission.
    headlessOutcome = await remove(...args);
    return headlessOutcome;
  });
  conn.transport.request = async () => { throw new HttpFailure(401); };
  await assert.rejects(service.requestJson(conn, '/api/v1/managers'));
  assert.equal(headlessOutcome, 'replaced');
  const next = await peer.pairingGeneration(id);
  assert.notEqual(next, conn.pairingGeneration); assert.equal(await peer.get(id), token);

  // Exercise the real foreground read, not a generation looked up when the 401 arrives.
  t.after(() => { Reflect.deleteProperty(globalThis, 'clientTestRequest'); });
  globalThis.clientTestRequest = async () => {
    await peer.put(id, token);
    throw new HttpFailure(401);
  };
  const foreground = t.mock.method(model.vault, 'removeIfMatches');
  await model.selectProfile(model.profile, true);
  assert.equal(foreground.mock.calls[0].arguments[2], next);
  assert.equal(await foreground.mock.calls[0].result, 'replaced');
  assert.equal(revoked.mock.callCount(), 0); assert.equal(reconnect.mock.callCount(), 1);
  assert.notEqual(await peer.pairingGeneration(id), next); assert.equal(await peer.get(id), token);
});

test('rejectCredential holds the pairing lifecycle lock through asynchronous Hub cleanup', async t => {
  const { model, conn } = await headlessFixture(t, 'revocation-lock');
  const peer = new PeerVault(context), id = conn.profile.id;
  model.sessionToken = conn.usedToken; model.sessionGeneration = conn.pairingGeneration;
  const entered = Promise.withResolvers(), resume = Promise.withResolvers();
  const { nativeNotifications } = await import('client-boundary:../platform/NativeNotifications');
  let state = 'old';
  t.mock.method(nativeNotifications, 'clear', async hub => {
    entered.resolve(hub); await resume.promise; state = 'cleared';
  });
  model.failure(new HttpFailure(401));
  assert.equal(await entered.promise, id); assert.equal(await peer.get(id), null);
  const replacement = peer.put(id, 'new-pair').then(() => { state = 'replacement'; });
  try {
    await new Promise(setImmediate);
    assert.equal(await peer.pairingGeneration(id), ''); assert.equal(state, 'old');
  } finally { resume.resolve(); }
  await replacement;
  assert.equal(state, 'replacement'); assert.equal(await model.vault.get(id), 'new-pair');
  const next = await peer.pairingGeneration(id);
  await assert.rejects(model.vault.removeIfMatches(id, 'new-pair', next, async () => { throw Error('cleanup'); }), /cleanup/);
  assert.equal(locks.size, 0); await peer.put(id, 'after-throw'); assert.equal(await model.vault.get(id), 'after-throw');
});

test('failed removals block only the rejected generation and recover on verified peer replacement', async () => {
  const vault = new CredentialVault(context), peer = new PeerVault(context);
  for (const conditional of [false, true]) {
    const id = 'failed-removal-' + conditional;
    await vault.put(id, 'first'); const first = await vault.pairingGeneration(id);
    beforeRemove = () => { throw Error('locked'); };
    try {
      await assert.rejects(conditional ? vault.removeIfMatches(id, 'first', first) : vault.remove(id), /storage_unavailable/);
    } finally { beforeRemove = undefined; }
    assert.equal(await peer.get(id), 'first'); assert.equal(await vault.get(id), null);
    assert.equal(await vault.removeIfMatches(id, 'wrong', first), 'replaced');
    assert.equal(await vault.get(id), null, 'a token mismatch alone is not a new generation');
    beforeRead = () => { throw Error('cannot compare'); };
    try {
      assert.equal(await vault.get(id), null, 'unverifiable reads stay blocked');
      await assert.rejects(vault.removeIfMatches(id, 'older', 'stale-generation'), /storage_unavailable/);
    } finally { beforeRead = undefined; }
    assert.equal(await vault.get(id), null, 'a failed stale comparison cannot lift the existing block');
    const key = Buffer.from('persona.harmony.device-token.v1:' + id).toString('hex');
    const stored = assets.get(key);
    assets.delete(key); assert.equal(await vault.get(id), null);
    assets.set(key, new TextEncoder().encode('legacy')); assert.equal(await vault.get(id), null);
    assets.set(key, stored); assert.equal(await vault.get(id), null);
    const entered = Promise.withResolvers(), resume = Promise.withResolvers();
    beforeRead = () => { entered.resolve(); return resume.promise; };
    const stale = vault.get(id);
    await entered.promise; beforeRead = undefined;
    await peer.put(id, 'second'); const second = await peer.pairingGeneration(id);
    assert.notEqual(first, second);
    if (conditional) {
      assert.equal(await vault.removeIfMatches(id, 'first', first), 'replaced');
      assert.equal(CredentialVault.failedRemovals.has(id), false);
    }
    assert.equal(await vault.get(id), 'second'); assert.equal(await vault.get(id, undefined, first), null);
    resume.resolve(); assert.equal(await stale, null, 'a delayed blocked snapshot cannot outlive recovery');
    assert.equal(CredentialVault.failedRemovals.has(id), false);
  }
});

test('failed removal on lock error or unreadable generation still recovers on a later peer put', async () => {
  const vault = new CredentialVault(context), peer = new PeerVault(context);
  // 1) Lock acquisition fails before mutate runs while AssetStore is readable.
  const lockId = 'failed-lock-removal';
  await vault.put(lockId, 'first');
  beforeOpen = () => { throw Error('lock unavailable'); };
  try { await assert.rejects(vault.remove(lockId), /lock unavailable/); } finally { beforeOpen = undefined; }
  assert.equal(await vault.get(lockId), null, 'original pairing stays blocked after lock failure');
  await peer.put(lockId, 'peer-after-lock');
  assert.equal(await vault.get(lockId), 'peer-after-lock', 'peer replacement lifts lock-failure block');

  // 2) Both generation lookup and AssetStore deletion fail under the lock.
  const unreadId = 'failed-unread-removal';
  await vault.put(unreadId, 'first');
  beforeRead = () => { throw Error('asset read down'); };
  beforeRemove = () => { throw Error('asset remove down'); };
  try { await assert.rejects(vault.remove(unreadId), /storage_unavailable/); }
  finally { beforeRead = undefined; beforeRemove = undefined; }
  assert.equal(await vault.get(unreadId), null, 'unread pre-failure pairing stays blocked once AssetStore recovers');
  await peer.put(unreadId, 'peer-after-outage');
  assert.equal(await vault.get(unreadId), 'peer-after-outage', 'higher-epoch peer put lifts unread-removal block');

  // 3) Unconditional remove reserves the write queue synchronously before pre-read resolves.
  const queueId = 'queue-sync-removal';
  await vault.put(queueId, 'first');
  const preReadEntered = Promise.withResolvers(), preReadRelease = Promise.withResolvers();
  beforeRead = () => {
    beforeRead = undefined;
    preReadEntered.resolve();
    return preReadRelease.promise;
  };
  const removing = vault.remove(queueId);
  const concurrentGet = vault.get(queueId);
  const laterPut = vault.put(queueId, 'replacement');
  await preReadEntered.promise;
  preReadRelease.resolve();
  await Promise.all([removing, laterPut]);
  assert.equal(await concurrentGet, null, 'get during queued remove observes removal rather than pre-remove token');
  assert.equal(await vault.get(queueId), 'replacement', 'later put runs after earlier remove');

  // 4) Pre-read sees A, peer commits B before lock, then under-lock lookup + deletion both fail -> B stays blocked.
  const raceId = 'pre-read-masked-race';
  await vault.put(raceId, 'A');
  let readCalls = 0;
  beforeRead = () => {
    readCalls++;
    if (readCalls > 1) throw Error('asset read down under lock');
  };
  beforeOpen = async path => {
    if (path.endsWith('lifecycle.lock')) {
      const savedRead = beforeRead; beforeRead = undefined;
      const savedOpen = beforeOpen; beforeOpen = undefined;
      try { await peer.put(raceId, 'B'); } finally { beforeRead = savedRead; beforeOpen = savedOpen; }
    }
  };
  beforeRemove = () => { throw Error('asset remove down'); };
  try { await assert.rejects(vault.remove(raceId), /storage_unavailable/); }
  finally { beforeRead = undefined; beforeOpen = undefined; beforeRemove = undefined; }
  assert.equal(await vault.get(raceId), null, 'peer generation B present at failed delete cannot bypass via stale pre-read A');
  await peer.put(raceId, 'C');
  assert.equal(await vault.get(raceId), 'C', 'later peer generation C lifts the under-lock epoch fence');

  // 5) Simultaneous double fault (pre-read AND lock acquisition both fail) stays fail-closed until a local mutation succeeds.
  const doubleId = 'double-fault-removal';
  await vault.put(doubleId, 'stale');
  beforeRead = () => { throw Error('asset down'); };
  beforeOpen = () => { throw Error('lock down'); };
  try { await assert.rejects(vault.remove(doubleId), /lock down/); }
  finally { beforeRead = undefined; beforeOpen = undefined; }
  assert.equal(await vault.get(doubleId), null, 'pre-fault pairing stays blocked after double fault');
  await peer.put(doubleId, 'peer-during-double-fault-block');
  assert.equal(await vault.get(doubleId), null, 'double fault stays fail-closed without an OS boot identifier');
  await vault.put(doubleId, 'local-repaired');
  assert.equal(await vault.get(doubleId), 'local-repaired', 'local put clears fail-closed double-fault fence');

  // 6) Short write on epoch temp file never truncates or regresses the persisted epoch counter.
  const shortId = 'short-write-epoch';
  const priorEpochBytes = fsFiles.get('sandbox/device-credentials.epoch')?.slice();
  assert.ok(priorEpochBytes && priorEpochBytes.byteLength > 0);
  failShortWrite = true;
  try { await assert.rejects(vault.put(shortId, 'tok'), /storage_unavailable/); }
  finally { failShortWrite = false; }
  assert.deepEqual(fsFiles.get('sandbox/device-credentials.epoch'), priorEpochBytes, 'persisted epoch stays intact on short write');
  assert.equal(fsFiles.has('sandbox/device-credentials.epoch.tmp'), false, 'failed temp file is cleaned up');

  // 7) Parent directory is fsynced on durable epoch publication, and malformed/non-decimal/overflow epoch files reject.
  fsyncedPaths.length = 0;
  await vault.put('dir-fsync-check', 'tok');
  assert.ok(fsyncedPaths.includes('sandbox/device-credentials.epoch.tmp'));
  assert.ok(fsyncedPaths.includes('sandbox'));
  const savedEpoch = fsFiles.get('sandbox/device-credentials.epoch').slice();
  const badEpochs = [
    new Uint8Array(0),
    new Uint8Array([0xef, 0xbb, 0xbf, 0x35]), // UTF-8 BOM + "5"
    ...['0x10', '1e3', '5 trailing', '1'.repeat(40), String(Number.MAX_SAFE_INTEGER)].map(s => new TextEncoder().encode(s))
  ];
  for (const bad of badEpochs) {
    fsFiles.set('sandbox/device-credentials.epoch', bad);
    try {
      await assert.rejects(vault.put('bad-epoch-check', 'tok'), /storage_unavailable/);
    } finally {
      fsFiles.set('sandbox/device-credentials.epoch', savedEpoch);
    }
  }
});

test('revokePairing waits for all adapters under the lock and surfaces cleanup rejection instead of reporting removed', async t => {
  const { model, conn } = await headlessFixture(t, 'revoke-cleanup-reject');
  const id = model.profile.id;
  model.context = context;
  model.sessionToken = conn.usedToken; model.sessionGeneration = conn.pairingGeneration;
  const notif = (await import('client-boundary:../platform/NativeNotifications')).nativeNotifications;
  const live = (await import('client-boundary:../platform/NativeLiveView')).nativeLiveView;
  const liveGate = Promise.withResolvers();
  let liveStopped = false;
  t.mock.method(notif, 'clear', async () => { throw Error('notification clear failed'); });
  t.mock.method(live, 'stopNow', async () => { await liveGate.promise; liveStopped = true; });
  const removal = model.vault.removeIfMatches(id, conn.usedToken, conn.pairingGeneration, () => model.revokePairing(id));
  await new Promise(setImmediate);
  assert.equal(liveStopped, false);
  liveGate.resolve();
  await assert.rejects(removal, /cleanup_incomplete/);
  assert.equal(liveStopped, true, 'all sibling cleanup adapters still settle under the lifecycle lock');
  assert.equal(model.error, 'cleanup_incomplete');
  assert.equal(model.pairingRequired, true);
  assert.equal(locks.size, 0);
});

test('a replaced 401 reconnects only the stale transport without discarding Hub actions, views or alerts', async t => {
  const { model, local, conn } = await headlessFixture(t, 'stale-rejection');
  const id = model.profile.id, owner = model.scope(), pairing = model.pairingRevision();
  const work = client(t, local); work.profile = profile(id, 'work'); work.directoryParent = model;
  model.views.set(work.scope(), work); model.sessionToken = conn.usedToken; model.sessionGeneration = conn.pairingGeneration;
  model.repository = { close: t.mock.fn() }; const close = model.repository.close;
  const side = client(t, local); side.directoryParent = model; side.detached = true; side.repository = model.repository;
  side.sessionToken = model.sessionToken; side.sessionGeneration = model.sessionGeneration; side.draft = 'side'; model.sideViews.add(side);
  const pending = Promise.withResolvers(), closeReader = t.mock.fn();
  side.transcript = { older: () => pending.promise, close: closeReader };
  side.messages = [{ id: 'visible' }];
  const older = side.loadOlder(), failure = t.mock.method(side, 'failure');
  const reconnect = t.mock.method(model, 'scheduleReconnect', () => {}), calls = [];
  for (const [file, name, method] of [['NativeNotifications', 'nativeNotifications', 'clear'], ['NativeLiveView', 'nativeLiveView', 'stopNow'],
    ['NativePushKit', 'nativePushKit', 'forgetHub']]) {
    const adapter = (await import('client-boundary:../platform/' + file))[name];
    t.mock.method(adapter, method, async hub => calls.push([name, hub]));
  }
  model.draft = 'keep'; model.messages = [{ id: 'keep' }]; model.pendingShareTodo = { targetProfileId: id };
  model.heldRevisions.set(owner, 7); model.heldReceipts = [{ scope: owner }];
  model.countsViews = { [id]: { personal: {} } };
  const seen = '2026-01-01T00:00:00Z';
  model.backgroundSeenStore.merge(id, 'work', { main_seen_by_session: { same: seen } });
  await new PeerVault(context).put(id, 'second');
  model.failure(new HttpFailure(401)); await new Promise(setImmediate);
  assert.equal(close.mock.callCount(), 1); assert.equal(reconnect.mock.callCount(), 1);
  assert.equal(model.pairingRevision(), pairing); assert.equal(model.pairingRequired, false);
  assert.equal(model.views.get(work.scope()), work); assert.equal(work.retired, false);
  assert.equal(model.draft, 'keep'); assert.deepEqual(model.messages, [{ id: 'keep' }]);
  assert.equal(model.heldRevisions.get(owner), 7); assert.deepEqual(model.heldReceipts, [{ scope: owner }]);
  assert.equal(model.pendingShareTodo.targetProfileId, id); assert.ok(model.countsViews[id]);
  assert.equal(model.backgroundSeenStore.mainSeenForSession(id, 'work', 'same'), seen);
  assert.deepEqual(calls, []); assert.equal(await model.vault.get(id), 'second');
  assert.equal(side.connected, false); assert.equal(side.repository, undefined);
  model.repository = { close() {} }; model.sessionToken = 'second';
  model.sessionGeneration = await model.vault.pairingGeneration(id); model.connected = true; model.syncSideViews();
  assert.equal(side.sessionGeneration, model.sessionGeneration);
  assert.equal(side.repository, model.repository); assert.equal(side.sessionToken, 'second'); assert.equal(side.draft, 'side');
  pending.reject(new HttpFailure(401)); assert.equal(await older, false);
  assert.equal(closeReader.mock.callCount(), 1); assert.equal(failure.mock.callCount(), 0);
  assert.deepEqual(side.messages, [{ id: 'visible' }]); assert.equal(await model.vault.get(id), 'second');
});

test('an absent credential requires pairing only if the rejected pairing still owns the Hub', async t => {
  for (const superseded of [false, true]) {
    const model = client(t, await database(t, 'absent-' + superseded)), id = model.profile.id;
    await model.vault.put(id, 'gone'); model.sessionGeneration = await model.vault.pairingGeneration(id);
    await model.vault.remove(id); model.sessionToken = 'gone'; model.draft = 'pending';
    const revision = model.pairingRevision();
    model.failure(new HttpFailure(401));
    if (superseded) model.retirePairing(id);
    await new Promise(setImmediate);
    assert.equal(model.pairingRequired, !superseded);
    assert.equal(model.draft, superseded ? 'pending' : '');
    assert.equal(model.pairingRevision(), revision + 1);
  }
});

test('a queued failing put cannot veto a matching removal or lose its own writer fence', async t => {
  const vault = new CredentialVault(context), peer = new PeerVault(context), id = 'queued-repair';
  await vault.put(id, 'first');
  const generation = await vault.pairingGeneration(id);
  assert.equal(await vault.removeIfMatches(id, 'older', generation), 'replaced');
  const entered = Promise.withResolvers(), gate = Promise.withResolvers();
  beforeRead = () => { entered.resolve(); return gate.promise; };
  const removal = vault.removeIfMatches(id, 'first', generation);
  await entered.promise; beforeRead = undefined;
  const update = t.mock.method(asset, 'update', async () => { throw Error('write failed'); });
  const failed = assert.rejects(vault.put(id, 'next'), /storage_unavailable/), fence = vault.revision(id);
  gate.resolve(); assert.equal(await removal, 'removed'); await failed;
  assert.equal(vault.revision(id), fence);
  assert.equal(await peer.get(id), null, 'an independent vault must see physical deletion');
  assert.equal(await peer.removeIfMatches(id, 'first', generation), 'absent');
  update.mock.restore(); await peer.put(id, 'repaired'); assert.equal(await vault.get(id), 'repaired');
});

test('unchanged profiles and independent vault revisions cannot admit a prior pairing response or commit', async t => {
  const { model, local, service, conn, key } = await headlessFixture(t, 'peer-generation', true);
  const peer = new PeerVault(context), id = model.profile.id, prior = await local.profileSelection();
  const old = conn.pairingGeneration; assert.ok(old); assert.notEqual(old, conn.usedToken);
  conn.transport.request = async () => { await peer.put(id, 'another-pair'); return '{}'; };
  await assert.rejects(service.requestJson(conn, '/api/v1/managers'), e => e.code === 'xiaoyi_auth_expired');
  assert.deepEqual(await service.local.profileSelection(), prior);
  assert.equal(service.vault.revision(id), conn.credentialRevision);
  assert.notEqual(await service.vault.pairingGeneration(id), old);
  await assert.rejects(service.saveOutbox(conn, [{ key: 'old' }]), /scope_retired/);
  const current = await service.openConnection();
  const db = service.local.store, execute = db.executeSql.bind(db);
  t.mock.method(db, 'executeSql', async (sql, args) => {
    await execute(sql, args);
    if (args[0] === key) await peer.put(id, 'another-pair'); // Even reissuing identical bytes rotates ownership.
  });
  await assert.rejects(service.saveOutbox(current, [{ key: 'late' }]), /scope_retired/);
  assert.notEqual(await peer.pairingGeneration(id), current.pairingGeneration);
  assert.equal(await local.get(key), '');
  for (const k of await local.keys()) assert.ok(!(await local.get(k)).includes('another-pair'));
});

test('the cross-process writer lock spans the vault compare/remove gap', async t => {
  const { service, conn } = await headlessFixture(t, 'peer-lock');
  const peer = new PeerVault(context), id = conn.profile.id;
  let repair, finished = false;
  beforeRemove = async () => {
    repair = peer.put(id, 'new-pair').then(() => { finished = true; });
    await new Promise(setImmediate);
    assert.equal(finished, false);
  };
  try { await service.vault.removeIfMatches(id, 'first', conn.pairingGeneration); } finally { beforeRemove = undefined; }
  assert.ok(repair); await repair; assert.equal(await service.vault.get(id), 'new-pair');
});

test('concurrent Demo callers await one durable commit and the in-memory activation', async t => {
  const { model, local } = await headlessFixture(t, 'demo-join');
  const gate = Promise.withResolvers(), entered = Promise.withResolvers(), save = model.saveProfiles.bind(model);
  const saves = t.mock.method(model, 'saveProfiles', async generation => {
    entered.resolve(); await gate.promise; await save(generation);
  });
  const first = model.useDemo(); await entered.promise;
  const seen = [], second = model.useDemo().then(() => seen.push([model.demo, model.profile.id]));
  await new Promise(setImmediate); assert.deepEqual(seen, []);
  gate.resolve(); await Promise.all([first, second]);
  assert.deepEqual(seen, [[true, 'demo']]); assert.equal(saves.mock.callCount(), 1);
  assert.equal(JSON.parse(await local.get('profiles')).active, 'demo');
});

test('a superseding selectProfile persists Hub B even when the Demo write retires', async t => {
  const { model, local } = await headlessFixture(t, 'demo-cancel');
  const gate = Promise.withResolvers(), entered = Promise.withResolvers(), write = local.updateRecords.bind(local);
  t.mock.method(local, 'updateRecords', async (...args) => {
    if (args[0] === 'profiles' && JSON.parse(args[2].get('profiles')).active === 'demo') {
      entered.resolve(); await gate.promise;
    }
    return write(...args);
  });
  const demo = model.useDemo(); await entered.promise;
  model.foreground = false;
  const b = model.profiles[1], selecting = model.selectProfile(b);
  await new Promise(setImmediate); assert.equal(model.profile.id, b.id);
  gate.resolve(); await Promise.all([demo, selecting]);
  assert.equal(model.demo, false); assert.equal(JSON.parse(await local.get('profiles')).active, b.id);
  // A rejected predecessor (rather than a handled storage failure) is also just a barrier.
  model.demoTransition = Promise.reject(new Error('scope_retired'));
  await model.saveProfiles(); model.demoTransition = undefined;
});

test('Demo after a superseding live selection starts a new transition and keeps it until its own commit', async t => {
  const { model, local } = await headlessFixture(t, 'demo-restart');
  const gates = [Promise.withResolvers(), Promise.withResolvers()], write = local.updateRecords.bind(local);
  let saves = 0;
  t.mock.method(local, 'updateRecords', async (...args) => {
    if (args[0] === 'profiles' && JSON.parse(args[2].get('profiles')).active === 'demo' && saves < 2) {
      await gates[saves++].promise;
    }
    return write(...args);
  });
  const first = model.useDemo(); await new Promise(setImmediate); assert.equal(saves, 1);
  model.foreground = false;
  const selecting = model.selectProfile(model.profiles[1]); await new Promise(setImmediate);
  assert.equal(model.profile.id, model.profiles[1].id);
  model.pendingContinuation = 'keep';
  const second = model.useDemo(true), active = model.demoTransition;
  await new Promise(setImmediate); assert.equal(saves, 2);
  gates[0].resolve(); await first; await new Promise(setImmediate);
  assert.equal(model.demoTransition, active); assert.equal(model.demo, false);
  gates[1].resolve(); await Promise.all([second, selecting]);
  assert.equal(model.demo, true); assert.equal(model.pendingContinuation, 'keep');
  assert.equal(JSON.parse(await local.get('profiles')).active, 'demo');
});

test('a cold Demo continuation opens its restored view exactly once after activation', async t => {
  const local = await database(t, 'cold-demo'), model = new ClientModel(local);
  t.after(() => stopClientTimers(model)); model.context = context; model.ready = true;
  const opened = [], host = { model, navigationRestoredScope: scope('demo', 'demo'), supportsFoldInspector: false,
    closeOverlays() {}, openSpace(space) { opened.push(space); } };
  model.pendingContinuation = encodeContinuationState({ demoMode: true, routeKind: 'overview', section: 12 });
  dispatchPendingContinuation(host); assert.equal(model.demo, false); assert.ok(model.pendingContinuation);
  assert.deepEqual(opened, []); await model.demoTransition; await new Promise(setImmediate);
  assert.equal(model.demo, true); assert.equal(model.pendingContinuation, '');
  dispatchPendingContinuation(host); assert.deepEqual(opened, ['overview']);
});

test('bootstrap keeps a persisted Demo continuation away from the first saved live Hub', async t => {
  const local = await database(t, 'boot-demo');
  await local.put('profiles', JSON.stringify({ active: 'demo', profiles: [profile('live')] }));
  const model = new ClientModel(local); t.after(() => stopClientTimers(model));
  model.pendingContinuation = encodeContinuationState({ demoMode: true, routeKind: 'resources' });
  const notifications = (await import('client-boundary:../platform/NativeNotifications')).nativeNotifications;
  notifications.initialize = async () => {}; t.after(() => Reflect.deleteProperty(notifications, 'initialize'));
  await model.initialize(context);
  assert.equal(model.demo, true); assert.equal(model.profile.id, 'demo');
  const opened = [];
  dispatchPendingContinuation({ model, navigationRestoredScope: '', closeOverlays() {}, openSpace: space => opened.push(space) });
  assert.ok(model.pendingContinuation);
  dispatchPendingContinuation({ model, navigationRestoredScope: model.scope(), closeOverlays() {}, openSpace: space => opened.push(space) });
  assert.deepEqual(opened, ['resources']);
});

test('edge access challenges pause reconnect without changing pairing or session projections', async t => {
  const model = client(t, await database(t, 'edge'));
  const id = model.profile.id, pairing = model.pairingRevision(), generation = model.connectionGeneration();
  await model.vault.put(id, 'live');
  model.profile.addresses = ['https://example.invalid/']; model.sessions = [new ResourceRow('keep')];
  const view = client(t, model.local); model.views.set(view.scope(), view);
  for (const anonymous of [true, false]) for (const code of ['cloudflare_access_required', 'cloudflare_access_rejected']) {
    model.reconnectPaused = false;
    model.connectionFailure(new HttpFailure(401, code), anonymous);
    assert.equal(model.error, code); assert.equal(model.pairingRequired, false); assert.equal(model.reconnectPaused, true);
    assert.equal(model.reconnectTimer, -1); assert.equal(model.sessions[0].id, 'keep'); assert.equal(view.retired, false);
    assert.equal(model.connectionGeneration(), generation); assert.equal(model.pairingRevision(), pairing);
    assert.equal(await model.vault.get(id), 'live');
  }
});

test('multi-address selection distinguishes anonymous, authenticated roster and unconfirmed socket 401s', async t => {
  t.after(() => {
    Reflect.deleteProperty(globalThis, 'clientPairingAddress'); Reflect.deleteProperty(globalThis, 'clientTestRequest');
  });
  const calls = [];
  for (const [file, name, method] of [['NativeNotifications', 'nativeNotifications', 'clear'], ['NativeLiveView', 'nativeLiveView', 'stopNow'],
    ['NativePushKit', 'nativePushKit', 'forgetHub']]) {
    const adapter = (await import('client-boundary:../platform/' + file))[name];
    t.mock.method(adapter, method, async id => calls.push([name, id]));
  }
  for (const stage of ['anonymous', 'redirect', 'html', 'roster', 'socket']) {
    const model = client(t, await database(t, 'routes-' + stage)), p = model.profile, id = p.id;
    p.baseUrl = 'https://primary.invalid/'; p.addresses = ['https://secondary.invalid/']; p.pin = 'A'.repeat(43);
    await model.vault.put(id, 'live');
    const pairing = model.pairingRevision(), owner = model.scope();
    const seen = '2026-01-01T00:00:00Z';
    const stages = [];
    globalThis.clientPairingAddress = async primary => {
      stages.push('anonymous');
      model.countsViews = { [id]: { personal: {} } }; model.pendingShareTodo = { targetProfileId: id };
      model.heldRevisions.set(owner, 1); model.heldReceipts = [{ scope: owner }];
      model.backgroundSeenStore.merge(id, 'work', { main_seen_by_session: { same: seen } });
      if (stage === 'anonymous') throw new HttpFailure(401);
      return primary;
    };
    globalThis.clientTestRequest = async path => {
      assert.equal(path, '/api/v1/managers');
      if (stage === 'redirect' || stage === 'html') {
        stages.push(stage);
        throw new HttpFailure(stage === 'redirect' ? 302 : 200, 'cloudflare_access_required');
      }
      stages.push('roster');
      if (stage === 'roster') throw new HttpFailure(401);
      return JSON.stringify({ default: p.manager, managers: [{ id: p.manager }] });
    };
    model.connectHubSocket = async (_transport, _hub, _owns, confirm, failed) => {
      stages.push('socket'); assert.ok(confirm); assert.equal(model.repository, undefined);
      failed(new HttpFailure(401)); return false;
    };
    calls.length = 0;
    await model.selectProfile(p, true);
    assert.equal(stages.at(-1), stage);
    if (stage === 'anonymous' || stage === 'redirect' || stage === 'html') {
      if (stage !== 'anonymous') {
        assert.equal(model.error, 'cloudflare_access_required'); assert.equal(model.reconnectPaused, true);
      }
      assert.equal(await model.vault.get(id), 'live'); assert.equal(model.pairingRevision(), pairing);
      assert.equal(model.pairingRequired, false); assert.deepEqual(calls, []); continue;
    }
    assert.equal(await model.vault.get(id), null);
    await new Promise(setImmediate);
    assert.equal(model.pairingRevision(), pairing + 1);
    assert.equal(model.pairingRequired, true); assert.equal(model.error, 'workspace_pair_again');
    assert.equal(model.backgroundSeenStore.mainSeenForSession(id, 'work', 'same'), '');
    assert.equal(model.pendingShareTodo, undefined); assert.equal(model.countsViews[id], undefined);
    assert.equal(model.heldRevisions.has(owner), false); assert.deepEqual(model.heldReceipts, []);
    assert.deepEqual(new Map(calls), new Map([['nativeNotifications', id], ['nativeLiveView', id], ['nativePushKit', id]]));
  }
});

test('share staging checks pairing on both sides of the receipt read and forget calls the concrete push adapter', async t => {
  const local = await database(t, 'direct-methods'), model = client(t, local), id = model.profile.id;
  const readReceipt = Promise.withResolvers();
  t.mock.method(local, 'get', () => readReceipt.promise);
  const pending = model.setPendingShareDraft({ until: Date.now() + 60000,
    envelope: { targetProfileId: id, targetManagerId: model.profile.manager, token: 'receipt' } }, 'private');
  model.retirePairing(id); readReceipt.resolve(''); assert.equal(await pending, 'retry');
  const { nativePushKit } = await import('client-boundary:../platform/NativePushKit');
  const forget = t.mock.method(nativePushKit, 'forgetHub', () => {});
  model.forgetShareTargets(id); assert.deepEqual(forget.mock.calls[0].arguments, [id]);
  assert.doesNotMatch(read('models/ClientModel.ets'), /pairingRevision\?\.|typeof nativePushKit\.forgetHub/);
});

test('concurrent cross-Hub vault mutations serialize native lock acquisition per path to prevent I/O pool starvation', async () => {
  const vault = new CredentialVault(context);
  const hubs = Array.from({ length: 8 }, (_, i) => `concurrent-hub-${i}`);
  const activePerPath = new Map(), peakPerPath = new Map();
  const prevOpen = fileIo.open;
  fileIo.open = async (path, mode) => {
    const next = (activePerPath.get(path) || 0) + 1;
    activePerPath.set(path, next);
    peakPerPath.set(path, Math.max(peakPerPath.get(path) || 0, next));
    const handle = await prevOpen.call(fileIo, path, mode);
    const origUnlock = handle.unlock.bind(handle);
    return {
      ...handle,
      unlock() {
        activePerPath.set(path, (activePerPath.get(path) || 1) - 1);
        return origUnlock();
      }
    };
  };
  try {
    await Promise.all(hubs.map(h => vault.put(h, 'tok-' + h)));
    await Promise.all(hubs.map(h => vault.remove(h)));
  } finally {
    fileIo.open = prevOpen;
  }
  assert.equal(peakPerPath.get('sandbox/device-pairing-lifecycle.lock'), 1);
  assert.equal(peakPerPath.get('sandbox/device-credentials.lock'), 1);
  for (const h of hubs) assert.equal(await vault.get(h), null);
});
