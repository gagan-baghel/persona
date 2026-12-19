import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { SnapshotIndexCache, SnapshotStringSetCache } from '../entry/src/main/ets/core/ChatDiagnostics.ts';

const testDir = dirname(fileURLToPath(import.meta.url));
const etsRoot = resolve(testDir, '../entry/src/main/ets');
const ohosTestRoot = resolve(testDir, '../entry/src/ohosTest/ets/test');
const resRoot = resolve(testDir, '../entry/src/main/resources');
const LOCALES = ['base', 'en_US', 'zh_CN', 'ja_JP'];

function readEts(rel) {
  return readFileSync(resolve(etsRoot, rel), 'utf8');
}

function readResource(locale, file) {
  return JSON.parse(readFileSync(resolve(resRoot, locale, 'element', file), 'utf8'));
}

test('each immutable snapshot is indexed once and duplicate IDs keep the first row', () => {
  const index = new SnapshotIndexCache();
  const blocked = new SnapshotStringSetCache();
  const rows = Array.from({ length: 2000 }, (_, i) => ({ id: 'item-' + i }));
  const duplicate = { id: rows[0].id };
  rows.push(duplicate);
  const exclusions = rows.filter((_, i) => i % 5 === 0).map(row => row.id);
  let visits = 0;
  const keyOf = row => { visits++; return row.id; };
  const excluded = blocked.forArray(exclusions);
  for (const row of rows.slice(0, -1)) {
    assert.equal(index.get(rows, row.id, keyOf), row);
    assert.equal(blocked.forArray(exclusions), excluded);
  }
  assert.equal(visits, rows.length);
  const replacement = rows.slice(1);
  assert.equal(index.get(replacement, duplicate.id, keyOf), duplicate);
  assert.equal(visits, rows.length + replacement.length);
  assert.equal(excluded.has('item-5'), true);
  assert.equal(blocked.forArray(['item-1']).has('item-5'), false);
});

test('the conversation component stays within its source line budget', () => {
  assert.ok(readEts('components/Conversation.ets').trimEnd().split('\n').length < 7050);
});

test('Wave44D diagnostics retain only structural events for opted-in chats and bound all retained state', async () => {
  const { CHAT_TRACE_CAPACITY, CHAT_TRACE_MAX_CHATS, ChatTraceRecorder } =
    await import('../entry/src/main/ets/core/ChatDiagnostics.ts');
  const recorder = new ChatTraceRecorder();
  const chat = JSON.stringify(['example-scope', 'session', 'example-computer', 'example-chat']);
  const other = JSON.stringify(['other-scope', 'session', 'example-computer', 'example-chat']);
  const header = '{count} trace entries';
  recorder.noteLink(chat, 'connected');
  assert.equal(recorder.isEnabled(chat), false);
  assert.equal(recorder.text(chat, header), '');
  recorder.setEnabled(chat, true);
  recorder.noteLink(other, 'connected');
  assert.equal(recorder.count(other), 0);
  const now = Date.UTC(2026, 0, 1, 1, 2, 3, 4);
  recorder.noteLink(chat, 'online', false, true, '', now);
  recorder.noteLink(chat, 'failed', false, false, 'denied wss://example.test/users/example-account/drafts?item=7', now);
  recorder.noteLink(chat, 'failed', true, false, 'Bearer example-credential', now);
  recorder.noteLink(chat, 'failed', true, false, 'socket_closed', now);
  recorder.noteLinkShown(chat, 'failed', now);
  for (const code of ['sample-document.pdf', 'project_label']) {
    recorder.noteReadFailure(chat, 'items', { name: 'HttpFailure', status: 502, code, rawBody: 'sample text' }, 0, true, now);
  }
  recorder.noteReadFailure(chat, 'fill', { status: 404, code: 'not_found' }, 18, false, now);
  recorder.noteReadFailure(chat, 'reload', { name: 'private-label', code: 'project_label', message: 'private text' }, 0, false, now);
  recorder.noteReadFailure(chat, 'items', { name: 'AbortError', message: 'private text' }, 0, false, now);
  recorder.noteStoreMade(chat, 17, 8, now);
  recorder.noteStoreEmptied(chat, 'replace', 17, 0, 2, 3, true, now);
  recorder.noteStoreLifecycle(chat, 'dropped', now);
  recorder.noteHubErrorFrame(chat, 7, true, now);
  const expected = [
    'link connected stalled=0 grace=1',
    'link failed(-) stalled=0 grace=0',
    'link failed(-) stalled=1 grace=0',
    'link failed(socket_closed) stalled=1 grace=0',
    'link shown failed',
    'items failed: hub status=502 code=- (auto retry)',
    'items failed: hub status=502 code=- (auto retry)',
    'fill failed after covered=18: hub status=404 code=not_found',
    'reload failed: Error -',
    'items failed: Error cancelled',
    'store made items=17 covered=8',
    'store emptied by replace batch: items 17→0 resets 2→3 history changed',
    'store dropped: its group went away',
    'hub error frame (items 7, anchored 1)'
  ];
  assert.deepEqual(recorder.text(chat, header).split('\n'), [
    expected.length + ' trace entries', ...expected.map(line => '[01:02:03.004] ' + line)
  ]);

  for (let i = 0; i < CHAT_TRACE_CAPACITY + 25; i++) recorder.noteLines(chat, i, false, now);
  assert.equal(recorder.count(chat), CHAT_TRACE_CAPACITY);
  assert.match(recorder.text(chat, header).split('\n')[1], / lines=25 running=0$/);
  recorder.setEnabled(chat, false);
  recorder.noteLines(chat, 42, false, now);
  assert.equal(recorder.text(chat, header), '');
  recorder.setEnabled(chat, true);
  assert.equal(recorder.text(chat, header), '');
  for (let i = 0; i < CHAT_TRACE_MAX_CHATS; i++) recorder.setEnabled('empty-chat-' + i, true);
  assert.equal(recorder.isEnabled(chat), false, 'even empty opted-in chats are bounded');
  recorder.noteLines(chat, 9, false, now);
  assert.equal(recorder.count(chat), 0);
});

test('the diagnostics clipboard action rechecks its opening chat, owner, generation and debug build', async () => {
  const { ChatTraceRecorder } = await import('../entry/src/main/ets/core/ChatDiagnostics.ts');
  const recorder = new ChatTraceRecorder();
  const src = readEts('components/ChatExportSheet.ets');
  const fields = src.slice(src.indexOf('  private traceCurrent:'), src.indexOf('  private harmonyShareId:'));
  const lifecycle = src.slice(src.indexOf('  aboutToAppear()'), src.indexOf('  private async captureCardPngUri()'));
  const actions = src.slice(src.indexOf('  private copyDiagnostics()'), src.indexOf('  private prepareExportDir('));
  const implementation = stripTypeScriptTypes('class Sheet {\n' + fields + lifecycle + actions + '\n}', { mode: 'transform' });
  const writes = [];
  const pasteboard = {
    createData: (_type, text) => text,
    getSystemPasteboard: () => ({ setDataSync: text => writes.push(text) })
  };
  let catalog = 'ja_JP';
  const translate = key => readResource(catalog, 'wave44d_perf_traces_craft.json').string.find(row => row.name === key)?.value || key;
  const noFeedback = { success() {}, error() {} };
  const share = { resolveWindowId: () => 0, unregister() {} };
  const Sheet = new Function('chatTrace', 'nativeHarmonyShare', 'pasteboard', 'Haptics', 'toastCenter', 'tr',
    implementation + '\nreturn Sheet;')(recorder, share, pasteboard, noFeedback, noFeedback, translate);
  const model = {
    selected: { id: 'a' }, generation: 1, manager: 'owner', isChat: () => true,
    target() { return JSON.stringify([this.manager, 'session', 'computer', this.selected.id]); },
    connectionGeneration() { return this.generation; }, scope() { return this.manager; },
    owns(generation, scope) { return generation === this.generation && scope === this.manager; }
  };
  const open = debug => {
    const sheet = new Sheet();
    sheet.model = model;
    sheet.getUIContext = () => ({ getHostContext: () => ({ applicationInfo: { debug } }) });
    sheet.aboutToAppear();
    return sheet;
  };

  const a = model.target();
  const release = open(false);
  release.toggleTraceCapture(true);
  release.copyDiagnostics();
  assert.equal(recorder.isEnabled(a), false);
  assert.deepEqual(writes, []);
  release.aboutToDisappear();

  const sheet = open(true);
  sheet.toggleTraceCapture(true);
  recorder.noteLines(a, 17, true, 0);
  assert.equal(sheet.traceEntryCount, 1);
  sheet.copyDiagnostics();
  assert.equal(writes[0], translate('wave44d_trace_entries').replace('{count}', '1') + '\n[00:00:00.000] lines=17 running=1');
  catalog = 'en_US';
  sheet.copyDiagnostics();
  assert.equal(writes[1], 'Trace entries (1)\n[00:00:00.000] lines=17 running=1');

  model.selected.id = 'b';
  const b = model.target();
  recorder.setEnabled(b, true);
  recorder.noteLines(b, 99, false, 0);
  sheet.copyDiagnostics();
  sheet.toggleTraceCapture(false);
  assert.equal(recorder.count(a), 1);
  assert.equal(recorder.count(b), 1);
  assert.equal(writes.length, 2);
  model.selected.id = 'a';
  sheet.model = { ...model };
  sheet.copyDiagnostics();
  assert.equal(writes.length, 2);
  sheet.model = model;
  model.generation++;
  sheet.copyDiagnostics();
  assert.equal(writes.length, 2);
  sheet.aboutToDisappear();

  const reopened = open(true);
  reopened.toggleTraceCapture(false);
  assert.equal(reopened.traceEntryCount, 0);
  assert.equal(recorder.text(a, '{count}'), '');
  reopened.copyDiagnostics();
  reopened.aboutToDisappear();
  reopened.toggleTraceCapture(true);
  assert.equal(recorder.isEnabled(a), false);
  assert.equal(writes.length, 2);
});

test('Wave44D Area 3: AttachmentStrip frame radii, AssistantBriefCard zero-date guard & ArkTS @Monitor/id cleanup', () => {
  const briefSrc = readEts('components/AssistantBriefCard.ets');
  assert.ok(briefSrc.includes('parseTimeMs'));
  assert.ok(briefSrc.includes('isMeaningfulTime'));

  const stripSrc = readEts('components/AttachmentStrip.ets');
  assert.ok(stripSrc.includes('Tokens.radiusBadge'));
  assert.ok(stripSrc.includes('.borderRadius(Tokens.radiusBadge)'));

  const viewCardSrc = readEts('components/AssistantViewCard.ets');
  assert.ok(viewCardSrc.includes('AssistantViewEffectsMonitor'));
  assert.equal((viewCardSrc.match(/@Monitor\('presentation\./g) ?? []).length, 2, 'Expected two effects-helper monitors');

  const talkSrc = readEts('components/ComposerTalkCapsule.ets');
  const previewIds = talkSrc.match(/id\('composer\.talk\.preview'\)/g) ?? [];
  assert.equal(previewIds.length, 1, 'Expected unified single composer.talk.preview id');

  // Verify ohosTest PerformanceAndLeaks includes Wave 44D benchmark
  const perfTestSrc = readFileSync(resolve(ohosTestRoot, 'PerformanceAndLeaks.test.ets'), 'utf8');
  assert.ok(perfTestSrc.includes('verifies_linear_snapshot_index_caches_and_bounded_chat_trace_recorder'));
});

test('Wave44D Area 4: 4-locale parity for wave44d_perf_traces_craft.json', () => {
  const expectedKeys = [
    'wave44d_trace_debug_toggle',
    'wave44d_trace_entries',
    'wave44d_trace_copy',
    'wave44d_trace_copied'
  ];
  for (const locale of LOCALES) {
    const json = readResource(locale, 'wave44d_perf_traces_craft.json');
    assert.ok(Array.isArray(json.string), locale + ' missing string array');
    const names = json.string.map((entry) => entry.name);
    assert.deepEqual(names, expectedKeys, locale + ' key mismatch');
    for (const entry of json.string) {
      assert.ok(typeof entry.value === 'string' && entry.value.trim().length > 0, locale + ' empty value for ' + entry.name);
      if (entry.name === 'wave44d_trace_entries') {
        assert.ok(entry.value.includes('{count}'), locale + ' missing {count} placeholder');
      }
    }
  }
});
