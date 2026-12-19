import { strict as assert } from 'node:assert';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import test from 'node:test';
import * as share from '../entry/src/main/ets/core/AgentSharing.ts';

const read = name => readFileSync(new URL('../entry/src/main/' + name, import.meta.url), 'utf8');
const ui = read('ets/components/AgentSharingSheet.ets');
const methods = ui.slice(ui.indexOf('  @Local private phase:'), ui.indexOf('  @Builder guidanceCard'))
  .replace(/@Local\s+/g, '');
const tick = () => new Promise(resolve => setImmediate(resolve));
const raw = (id, name) => ({agent_label: name, messages: [{role: 'assistant', message_id: id, text: 'Hello'}]});
const catalog = name => share.parseShareCatalog({...raw('catalog', name), snapshot_id: 'snap', snapshot_version: 'v',
  can_share: true, expires_at: '2099-01-01T00:00:00Z', next_cursor: 'next'});
const target = (id = 'saved') => share.parseShareMetadata({share_id: id, revision: 3, content_version: 4});
const page = (name, id = 'first') => ({...raw(id, name), revision: 3, content_version: 4, next_cursor: 'more'});
const preview = (id, name) => ({...raw('preview', name), preview_id: id, can_create: true, next_cursor: 'next'});

function mount(kind = 'conversation', locale = 'en_US') {
  const strings = new Map(['string', 'wave41_summary_sharing'].flatMap(file =>
    JSON.parse(read('resources/' + locale + '/element/' + file + '.json')).string.map(e => [e.name, e.value])));
  const scope = {...share, tr: k => strings.get(k), Scroller: class {}, setTimeout() {},
    Wire: {object: (data, key) => data[key]}, util: {generateRandomUUID: () => 'sample'},
    Haptics: {success() {}}, toastCenter: {success() {}}};
  const Sheet = new Function(...Object.keys(scope), 'return ' + stripTypeScriptTypes('class Sheet {' + methods + '}', {mode: 'transform'}))(...Object.values(scope));
  const sheet = new Sheet();
  const calls = [];
  const repo = {async call(path, method, body) {
    calls.push({path, method, body});
    return repo.reply(path, body);
  }};
  sheet.model = {viewerRole: 'full', repo: () => repo, machines: [], managers: [], profile: {manager: 'owner'}, connected: true,
    scope: () => 'owner', connectionGeneration: () => 9, owns: (gen, key) => gen === 9 && key === 'owner'};
  sheet.sessionRow = {kind, machine: 'test', session: 'chat', manager: 'owner'};
  sheet.mounted = true;
  sheet.sameDestination = sheet.captureDestination();
  sheet.catalog = catalog('Today');
  sheet.phase = 'form';
  return {sheet, strings, repo, calls};
}

// Run the actual Text and selectable row accessibility expressions against different snapshot names.
function bindings(sheet, role) {
  const message = {role, text: 'Hello'};
  const render = expr => new Function('m', 'compactShareSnippet', 'return ' + expr).call(sheet, message, share.compactShareSnippet);
  const visible = [...ui.matchAll(/Text\((this\.roleLabel\(m\.role[^)]*\))\)\s*\n/g)].map(m => render(m[1]));
  const spoken = [...ui.matchAll(/\.accessibilityText\((this\.roleLabel\(m\.role.*compactShareSnippet\(m\.text\))\)/g)].map(m => render(m[1]));
  return {visible, spoken};
}

for (const locale of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
  test('visible and spoken speakers use their own share, ' + locale, () => {
    for (const kind of ['conversation', 'session']) {
      const {sheet, strings} = mount(kind, locale);
      sheet.preview = share.parseSharePreview(preview('prev', '  Preview  '));
      sheet.editingAgentLabel = 'Saved';
      const generic = strings.get('share_role_assistant');
      assert.ok(generic && strings.get('share_role_you') && strings.get('share_role_system'));
      assert.equal(strings.get('persona'), 'Persona');
      const names = kind === 'conversation' ? ['Today', 'Preview', 'Today', 'Saved'] : Array(4).fill(generic);
      for (const [role, labels] of [['assistant', names], ['user', Array(4).fill(strings.get('share_role_you'))],
        ['system', Array(4).fill(strings.get('share_role_system'))]]) {
        assert.deepEqual(bindings(sheet, role), {visible: labels, spoken: [labels[0] + ': Hello', labels[3] + ': Hello']});
      }
      sheet.catalog = catalog('   ');
      sheet.preview = share.parseSharePreview(preview('old', 42));
      sheet.editingAgentLabel = '';
      assert.deepEqual(bindings(sheet, 'assistant').visible, Array(4).fill(kind === 'conversation' ? 'Persona' : generic));
    }
  });
}

test('pagination keeps the frozen name even when the continuation omits it', () => {
  const more = share.parseShareCatalog({...raw('second'), snapshot_id: 'snap', snapshot_version: 'v'});
  assert.equal(share.appendShareCatalogPage(catalog(' Today '), more).agent_label, 'Today');
  const first = share.parseSharePreview(preview('p', 'Old'));
  const second = share.parseSharePreview({...raw('older'), preview_id: 'p'});
  assert.equal(share.mergePreviewPage(first, second).agent_label, 'Old');
  assert.equal(share.parseShareMessagePage(page(' Saved ')).agent_label, 'Saved');
});

test('a saved preview uses its own id, revision and content version and reads the frozen name', async () => {
  const {sheet, repo, calls} = mount();
  repo.reply = path => path.endsWith('/messages?limit=25') ? page('Saved') :
    path.includes('share-preview') ? preview('preview', 'Saved') : {share: target()};
  await sheet.openEditShare(target());
  await tick();
  assert.equal(sheet.editingAgentLabel, 'Saved');
  await sheet.openPreviewSheet();
  const request = calls.at(-1);
  assert.equal(request.method, 'POST');
  assert.deepEqual([request.body.operation, request.body.share_id, request.body.expected_revision,
    request.body.expected_content_version], ['update', 'saved', 3, 4]);
  assert.ok(!('snapshot_id' in request.body));
  assert.equal(sheet.preview.agent_label, 'Saved');
  sheet.editingReplacingSelection = true;
  repo.reply = () => preview('replacement', 'Today');
  await sheet.loadSanitizedPreview();
  assert.equal(calls.at(-1).body.snapshot_id, 'snap');
  assert.equal(sheet.preview.agent_label, 'Today');
  assert.equal(sheet.editingAgentLabel, 'Saved');
  sheet.resetFormForCreate();
  await sheet.openPreviewSheet();
  for (const key of ['share_id', 'expected_revision', 'expected_content_version']) assert.ok(!(key in calls.at(-1).body));
});

test('switching shares drops late messages and labels, including a legacy unnamed share', async () => {
  const {sheet, repo} = mount();
  const late = Promise.withResolvers();
  repo.reply = path => path.includes('/messages') ? page('First') : {share: target('first')};
  await sheet.openEditShare(target('first'));
  await tick();
  assert.equal(sheet.editingAgentLabel, 'First');
  repo.reply = () => late.promise;
  const older = sheet.loadMoreEditMessages();
  repo.reply = path => path.includes('/messages') ? page('', 'current') : {share: target('second')};
  await sheet.openEditShare(target('second'));
  await tick();
  late.resolve(page('First', 'other'));
  await older;
  assert.deepEqual(sheet.editingMessages.map(m => m.message_id), ['current']);
  assert.equal(bindings(sheet, 'assistant').visible.at(-1), 'Persona');
});

test('a later preview cannot receive messages or a name from an older preview', async () => {
  const {sheet, repo} = mount();
  const late = Promise.withResolvers();
  sheet.preview = share.parseSharePreview(preview('old', 'Old'));
  repo.reply = () => late.promise;
  const loading = sheet.loadOlderPreviewPage();
  sheet.invalidateSanitizedPreview();
  repo.reply = () => preview('current', 'Current');
  await sheet.loadSanitizedPreview();
  late.resolve({...preview('old', 'Old'), ...raw('stale', 'Old')});
  await loading;
  assert.equal(sheet.preview.preview_id, 'current');
  assert.equal(sheet.preview.agent_label, 'Current');
  assert.deepEqual(sheet.preview.messages.map(m => m.message_id), ['preview']);
});

test('a late catalog page or edit detail from a previous manager cannot change the current share', async () => {
  const {sheet, repo, calls} = mount();
  const late = Promise.withResolvers();
  repo.reply = () => late.promise;
  const more = sheet.loadMoreCatalog();
  sheet.sessionRow.manager = 'next';
  late.resolve({...raw('other', 'Other'), snapshot_id: 'snap', snapshot_version: 'v'});
  await more;
  assert.deepEqual(sheet.catalog.messages.map(m => m.message_id), ['catalog']);
  sheet.sessionRow.manager = 'owner';
  const oldDetail = Promise.withResolvers();
  repo.reply = () => oldDetail.promise;
  await sheet.openEditShare(target());
  sheet.sessionRow.manager = 'next-again';
  oldDetail.reject(new Error('offline'));
  await tick();
  assert.equal(calls.length, 2);
  assert.equal(sheet.editingAgentLabel, '');
  assert.deepEqual(sheet.editingMessages, []);
});

test('a different content version cannot relabel or extend the saved message list', async () => {
  const {sheet, repo} = mount();
  repo.reply = path => path.includes('/messages') ? page('Saved') : {share: target()};
  await sheet.openEditShare(target());
  await tick();
  repo.reply = () => ({...page('Other', 'wrong'), content_version: 5});
  await sheet.loadMoreEditMessages();
  assert.equal(sheet.errorCode, 'revision_conflict');
  assert.equal(sheet.editingAgentLabel, 'Saved');
  assert.deepEqual(sheet.editingMessages.map(m => m.message_id), ['first']);
});

test('editing a selection while preview is pending discards the superseded reply', async () => {
  const {sheet, repo} = mount();
  const late = Promise.withResolvers();
  repo.reply = () => late.promise;
  const loading = sheet.openPreviewSheet();
  sheet.togglePickedMessage('catalog');
  late.resolve(preview('superseded', 'Other'));
  await loading;
  assert.equal(sheet.preview, undefined);
  assert.equal(sheet.previewBusy, false);
});

test('each selectable speaker and its read-only Markdown are a single accessible button', () => {
  for (const id of ['agent_share.pick.', 'agent_share.edit.msg.']) {
    const end = ui.indexOf(".id('" + id + "'");
    const row = ui.slice(ui.lastIndexOf('Button({ type: ButtonType.Normal })', end), end);
    assert.match(row, /MarkdownText\(\{[^}]*linksEnabled: false/);
    assert.match(row, /\.hitTestBehavior\(HitTestMode\.Block\)/);
    assert.match(row, /\.accessibilityText\(this\.roleLabel/);
    assert.match(row, /\.onClick\(/);
  }
  assert.match(ui, /PersonaSectionLabel\(\{\s*text: tr\('share_summary_heading'\),\s*trailing: tr\('share_item_messages'\)/);
});

test('removing a saved row after preview can be undone or saved without replaying an acknowledgement', async () => {
  const {sheet, repo, calls} = mount();
  repo.reply = path => path.includes('/messages') ? page('Saved') :
    path.includes('share-preview') ? preview('saved-preview', 'Saved') : {share: target()};
  await sheet.openEditShare(target());
  await tick();
  await sheet.openPreviewSheet();
  sheet.previewSheetOpen = false;
  sheet.toggleEditRemoveMessage('first');
  assert.equal(sheet.canRequestPreview(), false);
  assert.equal(sheet.canSaveEditedNow(), true);
  sheet.toggleEditRemoveMessage('first');
  assert.equal(sheet.canSaveEditedNow(), false);
  assert.equal(sheet.canRequestPreview(), true);
  sheet.toggleEditRemoveMessage('first');
  await sheet.saveEditedShare();
  const patches = calls.filter(c => c.method === 'PATCH');
  assert.equal(patches.length, 1);
  assert.deepEqual(patches[0].body.remove_message_ids, ['first']);
  assert.equal(patches[0].body.expected_revision, 3);
  assert.ok(!('acknowledgement' in patches[0].body) && !('selection' in patches[0].body));
});

test('removing a row cannot bypass a refusal or allow simultaneous widening', () => {
  const {sheet} = mount();
  sheet.phase = 'edit';
  sheet.editingShare = target();
  sheet.freshPreviewRequired = true;
  sheet.toggleEditRemoveMessage('first');
  assert.equal(sheet.canSaveEditedNow(), false);
  sheet.freshPreviewRequired = false;
  sheet.includeFuture = true;
  assert.equal(sheet.canSaveEditedNow(), false);
  sheet.includeFuture = false;
  sheet.editingReplacingSelection = true;
  assert.equal(sheet.canSaveEditedNow(), false);
});
