import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import test from 'node:test';
import { resolveArkTSImport } from './support/arkts-import.mjs';
import { validateReviewPasscode } from '../entry/src/main/ets/core/ReviewShares.ts';

const stubs = new Map([
  ['@kit.ArkTS', `export const util = {TextDecoder: {create: (enc, opts) => ({
    decodeToString: bytes => new TextDecoder(enc, opts).decode(bytes)})}};`],
  ['../platform/HubTransport', 'export class HttpFailure extends Error {constructor(status, code) {super(code); Object.assign(this, {status, code});}}'],
  ['./HubRepository', 'export const segment = encodeURIComponent;']
]);
registerHooks({
  resolve(specifier, context, next) {
    if (stubs.has(specifier)) return {url: 'data:text/javascript,' + encodeURIComponent(stubs.get(specifier)), shortCircuit: true};
    if (context.parentURL?.endsWith('.ets') && specifier.startsWith('.')) return resolveArkTSImport(specifier, context.parentURL);
    return next(specifier, context);
  },
  load(url, context, next) {
    if (!url.endsWith('.ets')) return next(url, context);
    const source = readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*|@Trace\s+|@Computed\s+/g, '');
    return {source: stripTypeScriptTypes(source, {mode: 'transform'}), format: 'module', shortCircuit: true};
  }
});
const { ReviewCenterStore } = await import('../entry/src/main/ets/models/ReviewCenterStore.ets');
const { HttpFailure } = await import('../platform/HubTransport');
const src = readFileSync(new URL('../entry/src/main/ets/components/ReviewCenterPage.ets', import.meta.url), 'utf8');
const methods = src.slice(src.indexOf('  @Local private nowMs:'), src.indexOf('  private copyPlainText(')) +
  src.slice(src.indexOf('  private confirmRevoke('), src.indexOf('  private async runDigest(')) +
  src.slice(src.indexOf('  private async submitReply('), src.indexOf('  @Builder listCard('));
const inputHandler = src.match(/TextInput\(\{ text: this\.passcodeDraft,[\s\S]*?\.onChange\(\(val: string\) => \{ ([^}]+) \}\)/)?.[1];
assert.ok(inputHandler, 'the passcode test drives the real input change handler');
const labelHandler = src.match(/TextInput\(\{ text: this\.inviteLabelDraft,[\s\S]*?\.onChange\(\(val: string\) => \{ ([^}]+) \}\)/)?.[1];
const bypassHandler = src.match(/\.select\(this\.inviteBypassPasscode\)[\s\S]*?\.onChange\(\(checked: boolean\) => \{ ([^}]+) \}\)/)?.[1];
const toggleHandler = src.match(/\.onClick\(\(\) => \{ ([^}]+) \}\)\s*\.id\('review_center\.invite\.bypass'\)/)?.[1];
assert.ok(labelHandler && bypassHandler && toggleHandler, 'exercise both ways to change invitation options');
let successes = 0;
const submitHandler = src.match(/\.onClick\((.+)\)\s*\.id\('review_center\.invite\.create'\)/)?.[1];
assert.ok(submitHandler, 'exercise the button bound for this visit');
const Page = new Function('Haptics', 'validateReviewPasscode', 'tr', 'DialogAlignment', 'Colors', 'return ' + stripTypeScriptTypes('class Page {' +
  methods.replace(/@Local\s+|@Monitor\([^)]*\)\s*/g, '') + ` inputPasscode(val) { ${inputHandler} }
    inputInvite(val) { ${labelHandler} }
    checkBypass(checked) { ${bypassHandler} }
    toggleBypass() { ${toggleHandler} }
    inviteButton(snapshotId) { return ${submitHandler}; }}`,
  {mode: 'transform'}))({success() { successes++; }}, validateReviewPasscode, key => key, {Center: 1}, {danger: 1});

const base = '/api/v1/review-shares';
const tick = () => new Promise(resolve => setImmediate(resolve));
const bytes = body => ({data: new TextEncoder().encode(JSON.stringify(body)).buffer});
const summary = (id, unread = 0) => ({id, title: id, comment_count: 3, unread_comment_count: unread});
const document = (id, unread = 0) => ({review: {...summary(id, unread), markdown: 'Full text: ' + id},
  comments: [{id: 'thread', visibility: 'internal', body: 'Owner only'}]});
function owner({get = id => bytes(document(id)), list = () => [], post} = {}) {
  const calls = [];
  const model = {profile: {id: 'hub', manager: 'owner'}, generation: 1, pairing: 0, demo: false, connected: true,
    scope() { return this.profile.id + '/' + this.profile.manager; },
    connectionGeneration() { return this.generation; }, pairingRevision() { return this.pairing; },
    owns(g, s) { return this.generation === g && this.scope() === s; }, observeEvents: () => () => {}};
  model.repo = () => ({
    transport: {async requestBytes(path, method, _body, _type, _op, _upload, responseLimit, readOptions) {
      calls.push([method, path]); assert.equal(method, 'GET'); assert.ok(path.startsWith(base + '/'));
      return get(path.slice(base.length + 1), responseLimit, readOptions);
    }},
    async call(path, method) {
      calls.push([method, path]); assert.equal(path, base); assert.equal(method, 'GET'); return {reviews: await list()};
    },
    async requestDirect(path, method, body) {
      calls.push([method, path]); return post?.(path, method, body);
    }
  });
  return {model, calls};
}
function show(model, store = new ReviewCenterStore()) {
  const page = Object.assign(new Page(), {model, store, initialSnapshotId: ''});
  page.aboutToAppear();
  return page;
}
const draft = {activeThreadId: 'thread', replyDraft: 'unsent reply', noteDraft: 'unsaved note', replyVisibility: 'internal', detailTab: 'all', sectionFilter: 'section'};
function resolutionEvent(status, note, id = 'thread') {
  return {id: 'e', snapshot_id: 'a', comment_id: id, actor_role: 'owner', event_kind: 'status_change', to_status: status, note};
}
function editorReceipt(kind, root, text = draft) {
  if (kind === 'reply') return {comment: {id: 'sent', author_role: 'owner', parent_id: root.id, body: text.replyDraft, visibility: text.replyVisibility}};
  return {comment: {...root, resolution_status: 'in_progress', resolution_note: text.noteDraft}, event: resolutionEvent('in_progress', text.noteDraft, root.id)};
}
function assertDraft(page) { for (const [key, value] of Object.entries(draft)) assert.equal(page[key], value, key); }
function assertNoDraft(page) { for (const key of ['activeThreadId', 'replyDraft', 'noteDraft']) assert.equal(page[key], '', key); }

test('replacing, closing, or retiring the detail cancels only its in-flight owner download', async () => {
  for (const exit of ['switch', 'close', 'owner', 'dispose']) {
    const reads = [], {model} = owner({get(id, limit, options) {
      const result = Promise.withResolvers(), read = {id, result, cancellations: 0}; reads.push(read);
      assert.equal(limit, 32 * 1024 * 1024); assert.ok(options?.transferMs > 15000);
      options.bindCancel(() => { read.cancellations++; }); return result.promise;
    }});
    const store = new ReviewCenterStore(), first = store.openShare('a', model);
    const second = store.openShare('b', model);
    assert.deepEqual(reads.map(r => r.cancellations), [1, 0]);
    reads[0].result.resolve(bytes(document('a'))); assert.equal(await first, undefined);
    if (exit === 'switch') {
      const newest = store.openShare('a', model); reads[2].result.resolve(bytes(document('a'))); await newest;
    } else if (exit === 'close') store.closeShare();
    else if (exit === 'owner') store.configure(owner().model);
    else store.dispose();
    assert.equal(reads[1].cancellations, 1, exit);
    reads[1].result.resolve(bytes(document('b'))); assert.equal(await second, undefined);
    assert.equal(store.detail?.review.id, exit === 'switch' ? 'a' : undefined);
    store.dispose(); assert.ok(reads.every(r => r.cancellations <= 1), exit);
  }
});

test('same owner and snapshot restore both editors, their thread and visibility after hiding, reconnecting and refreshing', async () => {
  const {model} = owner(), page = show(model);
  await page.openSnapshot('a'); Object.assign(page, draft);
  page.setPageVisible(false);
  assert.equal(page.store.detail, undefined);
  model.generation++;
  page.setPageVisible(true); await tick();
  assert.equal(page.store.detail.review.id, 'a'); assertDraft(page);
  await page.openSnapshot('a'); assertDraft(page);
  await page.openSnapshot('b'); assertNoDraft(page); assert.equal(page.replyVisibility, 'public');
  page.aboutToDisappear();
});

test('a hidden editor never follows a new owner model, manager or pairing, even for identical snapshot and thread IDs', async () => {
  for (const change of ['model', 'manager', 'pairing']) {
    const {model} = owner(), page = show(model);
    await page.openSnapshot('a'); Object.assign(page, draft); page.setPageVisible(false);
    if (change === 'model') page.model = owner().model;
    if (change === 'manager') model.profile.manager = 'another';
    if (change === 'pairing') model.pairing++;
    page.setPageVisible(true); await tick();
    assert.equal(page.store.selectedId, '', change); assertNoDraft(page);
    await page.openSnapshot('a'); assertNoDraft(page);
    page.aboutToDisappear();
  }
});

test('an identity change while visible retires the open editors; a hidden older page cannot rebind a replacement', async () => {
  const {model} = owner(), store = new ReviewCenterStore(), page = show(model, store);
  await page.openSnapshot('a'); Object.assign(page, draft);
  model.profile.manager = 'other'; page.syncReviewStore();
  assert.equal(store.selectedId, ''); assertNoDraft(page);
  await page.openSnapshot('a'); assertNoDraft(page); page.setPageVisible(false);
  const replacement = show(owner().model, store); await replacement.openSnapshot('b');
  page.syncReviewStore(); assert.equal(store.selectedId, 'b');
  assert.equal(store.detail.review.markdown, 'Full text: b'); page.aboutToDisappear(); replacement.aboutToDisappear();
});

test('confirmed submissions clear only the submitted reply or note, not newer text typed while the write was pending', async () => {
  for (const kind of ['reply', 'note']) {
    const result = Promise.withResolvers(), {model} = owner({post: () => result.promise});
    const page = show(model); await page.openSnapshot('a'); Object.assign(page, draft);
    const root = page.store.detail.comments[0];
    const sent = kind === 'reply' ? page.submitReply('a', root) : page.applyResolution('a', root, 'in_progress');
    const key = kind === 'reply' ? 'replyDraft' : 'noteDraft'; page[key] = 'new text';
    result.resolve(editorReceipt(kind, root));
    await sent; assert.equal(page[key], 'new text', kind); page.aboutToDisappear();
  }
});

test('opening a review does not mark a concurrent, undisplayed comment as read', async () => {
  const comments = [{id: 'a', body: 'First'}]; let marked = 0;
  const snapshot = () => ({id: 'share', comment_count: comments.length, open_comment_count: comments.length,
    unread_comment_count: comments.length - marked});
  const {model, calls} = owner({list: () => [snapshot()], get() {
    const response = bytes({review: {...snapshot(), markdown: 'Document'}, comments});
    comments.push({id: 'b', body: 'Arrived after the read'}); return response;
  }, post() { marked = comments.length; return {review: snapshot()}; }});
  const store = new ReviewCenterStore(), bundle = await store.openShare('share', model);
  assert.deepEqual(bundle.comments.map(c => c.id), ['a']); await store.refreshList(model);
  assert.equal(marked, 0, 'the Hub marks through POST time, not through the returned comment IDs');
  assert.equal(store.unreadTotal, 2); assert.equal(calls.filter(([m]) => m === 'POST').length, 0);
});

test('a stale detail and list cannot undo a confirmed revocation or hide unrelated rows', async () => {
  const get = Promise.withResolvers(), list = Promise.withResolvers(); let hold = false;
  const {model} = owner({get: id => hold ? get.promise : bytes(document(id)), list: () => hold ? list.promise : [summary('a')],
    post: (path, method) => { assert.equal(method, 'DELETE'); assert.equal(path, base + '/a');
      return {review: {...summary('a'), status: 'revoked', revoked_at: '2026-12-12T09:00:00Z'}}; }});
  const store = new ReviewCenterStore(); await store.openShare('a', model); hold = true;
  const olderDetail = store.openShare('a', model), olderList = store.refreshList(model);
  assert.equal(await store.revokeShare('a', model), true);
  get.resolve(bytes(document('a'))); await olderDetail; list.resolve([summary('a'), summary('b', 1)]); await olderList;
  assert.equal(store.detail.review.status, 'revoked'); assert.equal(store.detail.review.markdown, 'Full text: a');
  assert.equal(store.reviews.find(r => r.id === 'a').status, 'revoked'); assert.equal(store.unreadTotal, 1);
  assert.equal(store.loadingDetail, false); assert.equal(store.loadingList, false);
});

const settingsRow = (id, locked = false, has_passcode = false) =>
  ({...summary(id), locked, has_passcode, status: locked ? 'locked' : 'active'});
const savedAt = '2026-12-12T09:25:00.123456789Z';
const sampleInput = 'review'.repeat(2);

for (const field of ['locked', 'has_passcode']) for (const desired of [true, false]) {
  test(`${field}=${desired} requires an explicit receipt for the requested share`, async t => {
    const before = settingsRow('a', field === 'locked' && !desired, field === 'has_passcode' && !desired);
    const good = settingsRow('a', field === 'locked' && desired, field === 'has_passcode' && desired);
    const cases = [ ['confirmed', good], ['empty', null], ['wrong share', {...good, id: 'b'}],
      ['missing field', {...good, [field]: undefined}], ['wrong type', {...good, [field]: String(desired)}],
      ['opposite result', {...good, [field]: !desired}] ];
    if (field === 'locked') cases.push(['contradictory status', {...good, status: desired ? 'active' : 'locked'}]);
    for (const [name, receipt] of cases) await t.test(name, async () => {
      const {model} = owner({list: () => [before, settingsRow('b')], get: () => bytes({review: {...before, markdown: 'Document'}}),
        post(path, method, body) {
          assert.equal(path, base + '/a'); assert.equal(method, 'PATCH');
          assert.deepEqual(body, field === 'locked' ? {locked: desired} : desired ? {passcode: sampleInput} : {clear_passcode: true});
          return receipt ? {review: receipt} : {};
        }});
      const store = new ReviewCenterStore(); await store.openShare('a', model);
      store.lastCreatedSnapshotId = 'a'; store.lastCreatedPasscode = before.has_passcode ? sampleInput : '';
      const ok = field === 'locked' ? await store.setShareLocked('a', desired, model) :
        await store.updateSharePasscode('a', desired ? sampleInput : '', !desired, model);
      assert.equal(ok, name === 'confirmed');
      const expected = ok ? good : before;
      assert.equal(store.detail.review[field], expected[field]); assert.equal(store.detail.review.status, expected.status);
      assert.equal(store.detail.review.markdown, 'Document');
      assert.equal(store.reviews.find(r => r.id === 'a')[field], expected[field]);
      assert.equal(store.reviews.find(r => r.id === 'b')[field], false);
      assert.equal(Boolean(store.lastCreatedPasscode), expected.has_passcode);
      assert.equal(store.mutationError, ok ? '' : 'w44c_review_receipt_unknown'); store.dispose();
    });
  });
}

test('changing the selected share does not replace the passcode cached for the last created share', async () => {
  const {model} = owner({post: () => ({review: settingsRow('a', false, true)})});
  const store = new ReviewCenterStore(); await store.openShare('a', model);
  store.lastCreatedSnapshotId = 'b'; const other = sampleInput + 'b'; store.lastCreatedPasscode = other;
  assert.equal(await store.updateSharePasscode('a', sampleInput, false, model), true);
  assert.equal(store.detail.review.has_passcode, true); assert.ok(store.lastCreatedPasscode === other);
});

test('a lock rejection cannot roll a newer revoked observation back to active', async () => {
  let row = settingsRow('a'); const result = Promise.withResolvers();
  const {model} = owner({list: () => [row], get: () => bytes({review: {...row, markdown: 'Document'}}), post: () => result.promise});
  const store = new ReviewCenterStore(); await store.openShare('a', model);
  const write = store.setShareLocked('a', true, model);
  row = {...row, status: 'revoked', revoked_at: savedAt, updated_at: savedAt};
  await store.openShare('a', model); assert.equal(store.detail.review.status, 'revoked');
  result.reject(new HttpFailure(410, 'revoked')); assert.equal(await write, false);
  assert.equal(store.reviews[0].status, 'revoked'); assert.equal(store.detail.review.status, 'revoked');
});

const inviteReceipt = {id: 'invitation', snapshot_id: 'a', reviewer_label: 'First', bypass_passcode: true, status: 'active'};

test('an invitation receipt clears only the unchanged draft in its original editor', async t => {
  for (const change of ['unchanged', 'edit', 'retype', 'checkbox', 'toggle back', 'switch', 'return', 'hidden', 'failed after switch']) {
    await t.test(change, async () => {
      const receipt = Promise.withResolvers(), sent = [];
      const {model} = owner({list: () => [summary('a'), summary('b')], post(path, method, body) {
        sent.push({path, method, body}); return receipt.promise;
      }});
      const page = show(model);
      await page.openSnapshot('a');
      page.inputInvite('First');
      const before = successes;
      const pending = page.submitCreateInvite('a');
      assert.ok(page.store.mutating);
      if (change === 'edit' || change === 'retype') page.inputInvite('Second');
      if (change === 'retype') page.inputInvite('First');
      if (change === 'checkbox' || change === 'toggle back') page.checkBypass(false);
      if (change === 'toggle back') page.toggleBypass();
      if (['switch', 'return', 'failed after switch'].includes(change)) {
        page.backToList();
        await page.openSnapshot('b');
        if (change === 'return') await page.openSnapshot('a');
        page.inputInvite(change === 'return' ? 'First' : 'Second');
      }
      if (change === 'hidden') page.setPageVisible(false);
      const draft = page.inviteLabelDraft;
      if (change === 'failed after switch') receipt.reject(new HttpFailure(403, 'denied'));
      else receipt.resolve({invite: inviteReceipt});
      await pending;
      assert.deepEqual(sent, [{path: base + '/a/invites', method: 'POST',
        body: {reviewer_label: 'First', bypass_passcode: true, expires_in_hours: 168}}]);
      assert.equal(page.store.mutating, false);
      assert.equal(page.store.mutationError, '');
      assert.equal(page.inviteLabelDraft, change === 'unchanged' || change === 'hidden' ? '' : draft);
      assert.equal(page.inviteBypassPasscode, change !== 'checkbox');
      assert.equal(successes - before, change === 'unchanged' ? 1 : 0);
      if (['switch', 'return'].includes(change)) assert.deepEqual(page.store.detail.invites, []);
      if (['unchanged', 'edit'].includes(change)) assert.equal(page.store.detail.invites[0].id, 'invitation');
      page.aboutToDisappear();
    });
  }
});

test('an acknowledged invite does not become sendable again when its editor reappears', async t => {
  for (const change of ['hidden', 'visible again', 'retyped', 'new option', 'failed']) await t.test(change, async () => {
    const receipt = Promise.withResolvers();
    const {model, calls} = owner({post: () => receipt.promise});
    const page = show(model);
    await page.openSnapshot('a');
    page.inputInvite('First');
    const before = successes;
    const pending = page.submitCreateInvite('a');
    page.setPageVisible(false);
    if (change !== 'hidden') {
      page.setPageVisible(true);
      await tick();
      if (change === 'retyped') { page.inputInvite('Second'); page.inputInvite('First'); }
      if (change === 'new option') page.checkBypass(false);
      await page.submitCreateInvite('a');
    }
    if (change === 'failed') receipt.reject(new HttpFailure(403, 'denied'));
    else receipt.resolve({invite: inviteReceipt});
    await pending;
    if (change === 'hidden') { page.setPageVisible(true); await tick(); }
    const confirmed = change === 'hidden' || change === 'visible again';
    if (confirmed) await page.submitCreateInvite('a');
    assert.equal(calls.filter(([method]) => method === 'POST').length, 1);
    assert.equal(page.inviteLabelDraft, confirmed ? '' : 'First');
    assert.equal(page.inviteBypassPasscode, change !== 'new option');
    assert.equal(successes, before);
    page.aboutToDisappear();
  });
});

test('an unrelated or malformed invitation receipt cannot clear a draft or add a row', async t => {
  for (const patch of [{snapshot_id: 'b'}, {reviewer_label: 'Second'}, {bypass_passcode: false},
    {bypass_passcode: undefined}, {id: ''}, {status: 'revoked'}]) {
    await t.test(JSON.stringify(patch), async () => {
      const {model} = owner({post: () => ({invite: {...inviteReceipt, ...patch}})});
      const page = show(model);
      await page.openSnapshot('a');
      page.inputInvite('First');
      await page.submitCreateInvite('a');
      assert.equal(page.inviteLabelDraft, 'First');
      assert.deepEqual(page.store.detail.invites, []);
      assert.equal(page.store.mutationError, 'w44c_review_receipt_unknown');
      page.aboutToDisappear();
    });
  }
});

test('an older read cannot remove a confirmed invitation', async t => {
  for (const source of ['detail', 'invites']) await t.test(source, async () => {
    const receipt = Promise.withResolvers(), read = Promise.withResolvers();
    const {model} = owner({post: () => receipt.promise});
    const page = show(model);
    await page.openSnapshot('a');
    const pending = page.store.createInvite('a', 'First', true, 168, model);
    const repo = model.repo();
    if (source === 'detail') repo.transport.requestBytes = () => read.promise;
    else repo.call = () => read.promise;
    model.repo = () => repo;
    const loading = source === 'detail' ? page.store.openShare('a', model) : page.store.refreshInvites('a', model);
    receipt.resolve({invite: inviteReceipt});
    await pending;
    assert.equal(page.store.detail.invites[0]?.id, 'invitation');
    read.resolve(source === 'detail' ? bytes(document('a')) : {invites: []});
    await loading;
    assert.equal(page.store.detail.invites[0]?.id, 'invitation');
    assert.equal(page.store.loadingDetail, false);
    page.aboutToDisappear();
  });
});

test('failed invitations preserve the label and closed shares never send an invite', async t => {
  for (const status of ['active', 'revoked', 'expired']) await t.test(status, async () => {
    const {model, calls} = owner({
      get: id => bytes({review: {...summary(id), status, markdown: 'Document'}}),
      post: () => { throw new HttpFailure(403, 'denied'); }
    });
    const page = show(model);
    await page.openSnapshot('a');
    page.inputInvite('First');
    await page.submitCreateInvite('a');
    assert.equal(page.inviteLabelDraft, 'First');
    assert.equal(page.store.mutating, false);
    assert.equal(page.store.mutationError, status === 'active' ? 'review_share_error_forbidden' : '');
    assert.equal(calls.filter(([method]) => method === 'POST').length, status === 'active' ? 1 : 0);
    page.aboutToDisappear();
  });
});

test('a callback from an older visit cannot submit a new draft on a return to the same ID', async () => {
  const {model, calls} = owner({post: () => ({invite: inviteReceipt})});
  const page = show(model);
  await page.openSnapshot('a');
  const oldButton = page.inviteButton('a');
  page.backToList();
  await page.openSnapshot('a');
  page.inputInvite('First');
  oldButton();
  await tick();
  assert.equal(calls.filter(([method]) => method === 'POST').length, 0);
  assert.equal(page.inviteLabelDraft, 'First');
  page.inviteButton('a')();
  await tick();
  assert.equal(calls.filter(([method]) => method === 'POST').length, 1);
  assert.equal(page.inviteLabelDraft, '');
  page.aboutToDisappear();
});

test('a retired invitation button cannot send the current draft', async () => {
  const {model, calls} = owner({post: () => ({invite: {id: 'unexpected'}})});
  const page = show(model);
  await page.openSnapshot('a');
  await page.openSnapshot('b');
  page.inputInvite('Second');
  await page.submitCreateInvite('a');
  const replacement = show(model, page.store);
  await replacement.openSnapshot('b');
  await page.submitCreateInvite('b');
  assert.equal(calls.filter(([method]) => method === 'POST').length, 0);
  assert.equal(page.inviteLabelDraft, 'Second');
  replacement.aboutToDisappear();
  page.aboutToDisappear();
});

test('a passcode receipt settles only the submitted editor revision, including navigation away and back', async t => {
  for (const change of ['unchanged', 'new text', 'same text retyped', 'a-b-a', 'hidden']) await t.test(change, async () => {
    const result = Promise.withResolvers(), {model} = owner({post: () => result.promise});
    const page = show(model); await page.openSnapshot('a'); page.showPasscodeEditor = true; page.inputPasscode(sampleInput);
    const sent = page.submitPasscodeUpdate('a');
    if (change === 'a-b-a') { await page.openSnapshot('b'); await page.openSnapshot('a'); page.showPasscodeEditor = true; page.inputPasscode(sampleInput); }
    if (change === 'new text' || change === 'same text retyped') page.inputPasscode(sampleInput + 'b');
    if (change === 'same text retyped') page.inputPasscode(sampleInput);
    if (change === 'hidden') page.setPageVisible(false);
    result.resolve({review: settingsRow('a', false, true)}); await sent;
    if (change === 'hidden') { page.setPageVisible(true); await tick(); }
    const cleared = change === 'unchanged' || change === 'hidden';
    assert.ok(page.passcodeDraft === (cleared ? '' : change === 'new text' ? sampleInput + 'b' : sampleInput));
    assert.equal(page.showPasscodeEditor, !cleared); page.aboutToDisappear();
  });
});

test('a revoke receipt must confirm the exact requested share and revoked state', async () => {
  for (const receipt of [{review: {...summary('b'), status: 'revoked'}}, {review: {...summary('a'), status: 'active'}}, {}]) {
    const {model} = owner({list: () => [summary('a'), summary('b')], post: () => receipt});
    const store = new ReviewCenterStore(); await store.openShare('a', model);
    assert.equal(await store.revokeShare('a', model), false); assert.ok(store.mutationError);
    assert.ok(store.reviews.every(r => r.status === 'active'));
  }
});

test('an older list cannot mix comment, unread and open counts from two observations', async () => {
  const empty = {id: 'a', comment_count: 0, open_comment_count: 0, unread_comment_count: 0};
  const open = {...empty, comment_count: 1, open_comment_count: 1, unread_comment_count: 1};
  const list = Promise.withResolvers(); let rows = [empty];
  const {model} = owner({list: () => rows, get: () => bytes({review: {...open, markdown: 'Review'}, comments: [{id: 'first'}]}),
    post: () => new Promise(() => {})});
  const store = new ReviewCenterStore(); store.configure(model); await tick();
  rows = list.promise; const old = store.refreshList(model); await store.openShare('a', model);
  list.resolve([empty, summary('b')]); await old;
  const counts = () => { const row = store.reviews.find(r => r.id === 'a'); return [row.comment_count, row.unread_comment_count, row.open_comment_count]; };
  assert.deepEqual(counts(), [1, 1, 1]); assert.ok(store.reviews.some(r => r.id === 'b'));
  rows = [{...open, open_comment_count: 0, resolved_comment_count: 1}]; await store.refreshList(model);
  assert.deepEqual(counts(), [1, 1, 0], 'a subsequent authoritative resolution can decrease the open count');
});

test('confirmed editor submissions settle their unchanged drafts across hide/show in either receipt order', async () => {
  for (const kind of ['reply', 'note']) for (const hidden of [true, false]) {
    const result = Promise.withResolvers(), {model, calls} = owner({post: () => result.promise});
    const store = new ReviewCenterStore(), parent = store.attach(model), page = show(model, store);
    await page.openSnapshot('a'); Object.assign(page, draft);
    const root = store.detail.comments[0], key = kind === 'reply' ? 'replyDraft' : 'noteDraft';
    const sent = kind === 'reply' ? page.submitReply('a', root) : page.applyResolution('a', root, 'in_progress');
    page.setPageVisible(false); if (!hidden) { page.setPageVisible(true); await tick(); }
    result.resolve(editorReceipt(kind, root)); await sent;
    if (hidden) { page.setPageVisible(true); await tick(); }
    assert.equal(page[key], '', `${kind}: delivered while hidden=${hidden}`);
    if (kind === 'reply') { await page.submitReply('a', root); assert.equal(calls.filter(([method]) => method === 'POST').length, 1); }
    page.aboutToDisappear(); parent();
  }
});

// Mount the thread button's real click handler with the same live row the builder receives.
function openThreadEditor(page, id, root) {
  const end = src.indexOf(".id('review_center.thread.reply_open.'");
  const start = src.lastIndexOf('.onClick(', end) + '.onClick('.length;
  const handler = src.slice(start, end).trim().slice(0, -1);
  new Function('snapshotId', 'entry', 'return ' + stripTypeScriptTypes(handler)).call(page, id, {item: {root}})();
}

test('a completed write cannot clear an identically retyped draft, returned thread or rebuilt editor', async t => {
  for (const kind of ['reply', 'note']) for (const change of ['unchanged', 'retyped', 'away and back', 'rebuilt']) {
    await t.test(`${kind}: ${change}`, async () => {
      const receipt = Promise.withResolvers();
      const {model, calls} = owner({get: () => bytes({...document('a'), comments: [{id: 'thread'}, {id: 'other'}]}), post: () => receipt.promise});
      const store = new ReviewCenterStore(), original = show(model, store); let editor = original;
      await editor.openSnapshot('a'); const [root, other] = store.detail.comments;
      const key = kind === 'reply' ? 'replyDraft' : 'noteDraft', text = draft[key];
      const type = value => kind === 'reply' ? editor.editReply(value) : editor.editNote(value);
      const send = () => kind === 'reply' ? editor.submitReply('a', root) : editor.applyResolution('a', root, 'in_progress');
      openThreadEditor(editor, 'a', root); type(text); const sent = send();
      if (change === 'retyped') { type(''); type(text); }
      if (change === 'away and back') { openThreadEditor(editor, 'a', other); openThreadEditor(editor, 'a', root); type(text); }
      if (change === 'rebuilt') {
        editor.aboutToDisappear(); editor = show(model, store); await editor.openSnapshot('a'); openThreadEditor(editor, 'a', root); type(text);
      }
      assert.equal(store.mutating, true); await send();
      receipt.resolve(editorReceipt(kind, root, {...draft, replyVisibility: 'public'})); await sent;
      assert.equal(store.mutationError, ''); assert.equal(store.mutating, false); assert.equal(store.ownsDetailPage(editor.releaseStore), true);
      assert.equal(editor[key], change === 'unchanged' ? '' : text);
      assert.deepEqual(calls.filter(([m]) => m !== 'GET'), [[kind === 'reply' ? 'POST' : 'PATCH', kind === 'reply' ? base + '/a/comments' : base + '/a/comments/thread/resolution']]);
      editor.aboutToDisappear();
    });
  }
});

test('a seen POST already in flight updates its owner list after closing or replacing the detail, never the replacement', async () => {
  for (const next of ['', 'b', 'a']) {
    const seen = Promise.withResolvers(); let reads = 0;
    const {model} = owner({list: () => [summary('a', 2), summary('b', 0)], post: () => seen.promise,
      get: id => bytes(document(id, ++reads === 1 ? 2 : 0))});
    const store = new ReviewCenterStore(), parent = store.attach(model), page = show(model, store);
    await page.openSnapshot('a'); const receipt = store.markAllCommentsRead('a', model); page.setPageVisible(false);
    let replacement;
    if (next) { replacement = show(model, store); await replacement.openSnapshot(next); }
    seen.resolve({review: {...summary('a'), owner_seen_at: '2026-12-12T09:00:00Z'}}); assert.equal(await receipt, true);
    assert.equal(store.reviews.find(row => row.id === 'a').owner_seen_at, '2026-12-12T09:00:00Z', next);
    assert.equal(store.unreadTotal, 0);
    assert.equal(store.selectedId, next); assert.equal(store.detail?.review.owner_seen_at, next ? '' : undefined);
    replacement?.aboutToDisappear(); page.aboutToDisappear(); parent();
  }
});

test('a seen receipt cannot cross a retired owner or erase an already newer seen observation', async () => {
  for (const change of ['pairing', 'model', 'newer']) {
    const seen = Promise.withResolvers(); let current = summary('a', 2);
    const newer = {...summary('a', 1), owner_seen_at: '2026-12-12T09:00:00.123900Z'};
    const {model} = owner({get: id => bytes(document(id, 2)), list: () => [current], post: () => seen.promise});
    const store = new ReviewCenterStore(), parent = store.attach(model);
    await store.openShare('a', model); const receipt = store.markAllCommentsRead('a', model); store.closeShare();
    if (change === 'model') store.configure(owner({list: () => [newer]}).model);
    else { current = newer; if (change === 'pairing') model.pairing++; await store.refreshList(model); }
    await tick(); seen.resolve({review: {...summary('a'), owner_seen_at: '2026-12-12T09:00:00.123400Z'}});
    assert.equal(await receipt, change === 'newer');
    assert.equal(store.unreadTotal, 1, change); assert.equal(store.reviews[0].owner_seen_at, newer.owner_seen_at);
    assert.equal(store.detail, undefined); parent();
  }
});

test('a list GET begun before a seen receipt cannot restore stale unread counts when it returns later', async () => {
  const seenAt = '2026-12-12T09:00:00.123456Z'; let listRead = [summary('a', 2)];
  const seen = Promise.withResolvers(), list = Promise.withResolvers();
  const {model} = owner({get: id => bytes(document(id, 2)), list: () => listRead, post: () => seen.promise});
  const store = new ReviewCenterStore(), parent = store.attach(model);
  await tick(); await store.openShare('a', model); const receipt = store.markAllCommentsRead('a', model); store.closeShare();
  listRead = list.promise; const refresh = store.refreshList(model);
  seen.resolve({review: {...summary('a'), owner_seen_at: seenAt}}); assert.equal(await receipt, true);
  assert.equal(store.unreadTotal, 0);
  list.resolve([summary('a', 2), summary('b', 1)]); await refresh;
  assert.equal(store.reviews.find(row => row.id === 'a').owner_seen_at, seenAt);
  assert.equal(store.unreadTotal, 1, 'admit other rows without undoing the receipt');
  listRead = [{...summary('a', 1), comment_count: 4, owner_seen_at: seenAt}]; await store.refreshList(model);
  assert.equal(store.unreadTotal, 1, 'a new comment after the seen watermark really is unread'); parent();
});

test('a retired pairing drops an outstanding seen without waiting for an owner-change notification', async () => {
  const seen = Promise.withResolvers(), {model} = owner({list: () => [summary('a', 2)],
    get: id => bytes(document(id, 2)), post: () => seen.promise});
  const store = new ReviewCenterStore(); await store.openShare('a', model);
  const receipt = store.markAllCommentsRead('a', model); store.closeShare();
  model.pairing++; seen.resolve({review: {...summary('a'), owner_seen_at: '2026-12-12T09:00:00Z'}}); assert.equal(await receipt, false);
  assert.equal(store.unreadTotal, 2); assert.equal(store.reviews[0].owner_seen_at, '');
});

test('owner replies keep their draft unless the Hub confirms the parent, body and explicit visibility', async t => {
  const valid = {id: 'reply', author_role: 'owner', parent_id: 'thread', visibility: 'public', body: draft.replyDraft};
  for (const [name, patch] of Object.entries({valid: {}, missing: {visibility: undefined}, malformed: {visibility: 'unknown'},
    opposite: {visibility: 'internal'}, parent: {parent_id: 'other'}, body: {body: 'Different'}, role: {author_role: 'reviewer'},
    self: {id: 'thread'}})) await t.test(name, async () => {
    const {model} = owner({post: () => ({comment: {...valid, ...patch}})}), page = show(model);
    await page.openSnapshot('a'); Object.assign(page, draft, {replyVisibility: 'public'});
    await page.submitReply('a', page.store.detail.comments[0]);
    assert.equal(page.replyDraft, name === 'valid' ? '' : draft.replyDraft);
    assert.equal(page.store.detail.comments.length, name === 'valid' ? 2 : 1);
    assert.equal(page.store.mutationError, name === 'valid' ? '' : 'w44c_review_receipt_unknown'); page.aboutToDisappear();
  });
});

test('owner resolution confirms the comment, its new value and the identity of any returned event', async t => {
  const comment = {id: 'thread', body: 'Owner only', visibility: 'internal', resolution_status: 'resolved', resolution_note: draft.noteDraft};
  const event = resolutionEvent('resolved', draft.noteDraft);
  for (const [name, changes] of Object.entries({valid: {}, id: {comment: {...comment, id: 'other'}},
    status: {comment: {...comment, resolution_status: 'wontfix'}}, note: {comment: {...comment, resolution_note: ''}},
    'missing event': {event: undefined}, 'empty event': {event: {}}, 'contradictory event note': {event: {...event, note: 'Different'}},
    'wrong resulting status': {event: {...event, to_status: 'open'}},
    'other actor role': {event: {...event, actor_role: 'reviewer'}}, 'unrelated event kind': {event: {...event, event_kind: 'handoff_session'}},
    'event for another review': {event: {...event, snapshot_id: 'b'}}, 'event for another thread': {event: {...event, comment_id: 'other'}}})) {
    await t.test(name, async () => {
      const {model} = owner({post: () => ({comment, event, ...changes})}), page = show(model);
      await page.openSnapshot('a'); Object.assign(page, draft);
      await page.applyResolution('a', page.store.detail.comments[0], 'resolved');
      assert.equal(page.noteDraft, name === 'valid' ? '' : draft.noteDraft);
      assert.equal(page.store.detail.comments[0].resolution_status, name === 'valid' ? 'resolved' : 'open');
      assert.equal(page.store.detail.events.length, name === 'valid' ? 1 : 0); page.aboutToDisappear();
    });
  }
});

test('a late resolution rejection or success does not overwrite a later authoritative comment', async t => {
  for (const kind of ['rejected', 'confirmed']) await t.test(kind, async () => {
    const result = Promise.withResolvers(); let view = document('a');
    const {model} = owner({get: () => bytes(view), post: () => result.promise});
    const store = new ReviewCenterStore(); await store.openShare('a', model);
    const update = store.updateCommentResolution('a', 'thread', 'in_progress', 'Checking', model);
    assert.equal(store.detail.comments[0].resolution_status, 'in_progress');
    view = {review: {...view.review, open_comment_count: 0, resolved_comment_count: 1},
      comments: [{...view.comments[0], resolution_status: 'resolved', resolution_note: 'Verified later', updated_at: savedAt}]};
    await store.openShare('a', model);
    if (kind === 'rejected') result.reject(new HttpFailure(409, 'conflict'));
    else result.resolve({comment: {...view.comments[0], resolution_status: 'in_progress', resolution_note: 'Checking', updated_at: '2026-12-12T09:24:00Z'},
      event: resolutionEvent('in_progress', 'Checking')});
    assert.equal(await update, kind === 'confirmed');
    assert.equal(store.detail.comments[0].resolution_note, 'Verified later');
    assert.equal(store.reviews[0].resolved_comment_count, 1); assert.equal(store.mutationError, '');
  });
});

test('seen and revoke need a real server time; invalid calendar dates cannot advance or retire a share', async t => {
  for (const verb of ['seen', 'revoke']) await t.test(verb, async t => {
    for (const [name, stamp] of Object.entries({valid: savedAt, offset: '2024-02-29T08:03:00.123456+05:30',
      missing: undefined, zero: '0001-01-01T00:00:00Z', invalid: 'yesterday', rollover: '2026-02-29T12:00:00Z',
      midnight: '2026-12-12T24:00:00Z'})) await t.test(name, async () => {
      const ok = name === 'valid' || name === 'offset';
      const state = verb === 'seen' ? {owner_seen_at: stamp} : {status: 'revoked', revoked_at: stamp};
      const {model} = owner({get: id => bytes(document(id, 2)), post: () => ({review: {...summary('a'), ...state}})});
      const store = new ReviewCenterStore(); await store.openShare('a', model);
      assert.equal(await (verb === 'seen' ? store.markAllCommentsRead('a', model) : store.revokeShare('a', model)), ok);
      assert.equal(store.detail.review.status, verb === 'revoke' && ok ? 'revoked' : 'active');
      assert.equal(store.unreadTotal, ok ? 0 : 2); assert.equal(store.mutationError, ok ? '' : 'w44c_review_receipt_unknown');
    });
  });
});

test('an invalid seen receipt never clears the original unread badge', async t => {
  for (const [name, fields] of Object.entries({target: {id: 'b'}, missing: {unread_comment_count: undefined},
    negative: {unread_comment_count: -1}, fraction: {unread_comment_count: 0.5}, string: {unread_comment_count: '0'}})) {
    await t.test(name, async () => {
      const {model} = owner({get: id => bytes(document(id, 2)), post: () => ({review: {...summary('a'), owner_seen_at: savedAt, ...fields}})});
      const store = new ReviewCenterStore(); await store.openShare('a', model);
      assert.equal(await store.markAllCommentsRead('a', model), false);
      assert.equal(store.unreadTotal, 2); assert.equal(store.detail.review.owner_seen_at, '');
      assert.equal(store.mutationError, 'w44c_review_receipt_unknown');
    });
  }
});

test('a rejected resolution does not replace counts from a later list refresh', async () => {
  const result = Promise.withResolvers(); let row = {...summary('a'), open_comment_count: 1};
  const {model} = owner({list: () => [row], get: () => bytes({...document('a'), review: {...row, markdown: 'Document'}}), post: () => result.promise});
  const store = new ReviewCenterStore(); await store.openShare('a', model);
  const sent = store.updateCommentResolution('a', 'thread', 'resolved', '', model);
  row = {...row, comment_count: 4, open_comment_count: 2}; await store.refreshList(model);
  result.reject(new HttpFailure(409, 'conflict')); assert.equal(await sent, false);
  assert.equal(store.detail.comments[0].resolution_status, 'open'); assert.equal(store.reviews[0].comment_count, 4);
  assert.equal(store.reviews[0].open_comment_count, 2);
});

test('late comment errors stay off another detail, even after navigating back to the same share', async t => {
  for (const kind of ['reply', 'note', 'revoke']) await t.test(kind, async () => {
    const result = Promise.withResolvers(), {model} = owner({post: () => result.promise}), page = show(model);
    await page.openSnapshot('a'); Object.assign(page, draft); const root = page.store.detail.comments[0];
    const send = kind === 'reply' ? page.submitReply('a', root) : kind === 'note' ? page.applyResolution('a', root, 'resolved') : page.store.revokeShare('a', model);
    await page.openSnapshot('b'); await page.openSnapshot('a'); Object.assign(page, draft);
    result.reject(new HttpFailure(409, 'conflict')); await send;
    assert.equal(page.store.mutationError, ''); assertDraft(page); page.aboutToDisappear();
  });
});

test('a revoke dialog authorizes only the original visit, even when owner and share IDs match again', async t => {
  for (const why of ['same visit', 'same share refresh', 'cancel', 'share round trip', 'owner round trip', 'pairing changed', 'replacement page']) {
    await t.test(why, async () => {
      const {model, calls} = owner({post: () => ({review: {...summary('a'), status: 'revoked', revoked_at: savedAt}})});
      const page = show(model); await page.openSnapshot('a');
      let dialog, replacement;
      page.getUIContext = () => ({showAlertDialog: value => { dialog = value; }});
      page.confirmRevoke(page.store.detail.review.id);
      assert.ok(dialog);
      if (why === 'same share refresh') await page.openSnapshot('a');
      if (why === 'share round trip') { await page.openSnapshot('b'); await page.openSnapshot('a'); }
      if (why === 'owner round trip') {
        for (const manager of ['another', 'owner']) { model.profile.manager = manager; page.syncReviewStore(); await page.openSnapshot('a'); }
      }
      if (why === 'pairing changed') model.pairing++;
      if (why === 'replacement page') { page.aboutToDisappear(); replacement = show(model, page.store); await replacement.openSnapshot('a'); }
      (why === 'cancel' ? dialog.primaryButton : dialog.secondaryButton).action(); await tick();
      assert.deepEqual(calls.filter(([method]) => method === 'DELETE'), why.startsWith('same ') ? [['DELETE', base + '/a']] : []);
      replacement?.aboutToDisappear(); page.aboutToDisappear();
    });
  }
});

test('the mounted detail retry and refresh read only the visit that rendered the control', async t => {
  // Keep the actual control callback after its originating visit, as for a queued native tap.
  const retry = src.match(/title: tr\(this\.store\.detailError\),[\s\S]*?onAction: ([^\n]+)/)?.[1];
  const refresh = src.match(/trailingIdentity: 'review_center\.detail\.refresh',[\s\S]*?onTrailing: ([^\n]+)/)?.[1];
  for (const [control, expression] of [['retry', retry], ['refresh', refresh]]) {
    assert.ok(expression, control);
    const mount = new Function('snapshotId', 'return ' + stripTypeScriptTypes('(' + expression.replace(/,$/, '') + ')', {mode: 'transform'}));
    for (const change of ['same visit', 'other share', 'round trip', 'new owner', 'pairing changed', 'replacement page']) {
      await t.test(`${control}: ${change}`, async () => {
        let fail = control === 'retry';
        const {model, calls} = owner({get(id) { if (fail) throw new HttpFailure(503, 'offline'); return bytes(document(id)); }});
        const page = show(model); await page.openSnapshot('a');
        if (fail) { assert.ok(page.store.detailError); assert.equal(page.store.detail, undefined); }
        const click = mount.call(page, 'a'); fail = false;
        let replacement;
        if (change === 'other share' || change === 'round trip') await page.openSnapshot('b');
        if (change === 'round trip') await page.openSnapshot('a');
        if (change === 'new owner') { model.profile.manager = 'next'; page.syncReviewStore(); await page.openSnapshot('a'); }
        if (change === 'pairing changed') model.pairing++;
        if (change === 'replacement page') { page.aboutToDisappear(); replacement = show(model, page.store); await replacement.openSnapshot('a'); }
        const before = calls.length; click(); await tick();
        assert.deepEqual(calls.slice(before), change === 'same visit' ? [['GET', base + '/a']] : []);
        if (change === 'same visit') assert.equal(page.store.detail?.review.markdown, 'Full text: a');
        replacement?.aboutToDisappear(); page.aboutToDisappear();
      });
    }
  }
});

test('a resolution receipt lands in the same ledger position as an owner GET, including timestamp ties', async t => {
  const event = {...resolutionEvent('resolved', 'Fixed'), id: 'middle', created_at: savedAt};
  const before = {...event, id: 'zz', created_at: savedAt.replace('789Z', '788Z')};
  const after = {...event, id: 'aa', created_at: savedAt.replace('789Z', '790Z')};
  for (const exists of [false, true]) await t.test(exists ? 'already observed' : 'insert between existing events', async () => {
    const rows = [before, {...event, id: 'first'}, ...(exists ? [event] : []), {...event, id: 'next'}, after];
    const {model} = owner({get: () => bytes({...document('a'), events: rows}),
      post: () => ({comment: {...document('a').comments[0], resolution_status: 'resolved', resolution_note: 'Fixed'}, event})});
    const page = show(model); await page.openSnapshot('a');
    const ok = await page.store.updateCommentResolution('a', 'thread', 'resolved', 'Fixed', model);
    assert.equal(ok, true); assert.deepEqual(page.store.detail.events.map(row => row.id), ['zz', 'first', 'middle', 'next', 'aa']);
    page.aboutToDisappear();
  });
});

test('summary rows never own Markdown after open, owner reply, or close', async () => {
  const {model} = owner({post: (_path, _method, body) => ({comment: {id: 'reply', author_role: 'owner', parent_id: 'thread', body: body.body, visibility: body.visibility}})});
  const store = new ReviewCenterStore(); const bundle = await store.openShare('a', model);
  assert.equal(bundle.review.markdown, 'Full text: a'); assert.equal(Object.hasOwn(store.reviews[0], 'markdown'), false);
  await store.replyToComment('a', bundle.comments[0], 'A reply', 'internal', model);
  assert.equal(store.detail.review.markdown, 'Full text: a'); assert.equal(store.detail.comments.length, 2);
  store.closeShare(); assert.equal(store.detail, undefined);
  assert.equal(Object.hasOwn(store.reviews[0], 'markdown'), false); assert.equal(store.reviews[0].comment_count, 4);
});

test('a legal Go-escaped 4 MiB document and internal discussion open together above the create-request limit', async () => {
  // Go encoding/json escapes each '&' as six ASCII bytes, even with no images in the owner GET.
  const length = 4 * 1024 * 1024, prefix = '{"review":{"id":"a","markdown":"';
  const suffix = '"},"comments":[{"id":"c","body":"last comment","visibility":"internal"}],"events":[{"id":"e"}]}';
  const wire = Buffer.alloc(prefix.length + 6 * length + suffix.length);
  wire.write(prefix); wire.fill('\\u0026', prefix.length, prefix.length + 6 * length); wire.write(suffix, prefix.length + 6 * length);
  const {model} = owner({get(_id, limit) {
    assert.ok(limit <= 32 * 1024 * 1024, 'must keep a native read ceiling');
    if (wire.length > limit) throw new HttpFailure(0, 'response_too_large');
    return {data: wire.buffer};
  }});
  const store = new ReviewCenterStore(), bundle = await store.openShare('a', model);
  assert.equal(bundle?.review.markdown.length, length); assert.ok(bundle.review.markdown.endsWith('&'));
  assert.equal(bundle.comments[0].visibility, 'internal'); assert.equal(bundle.comments[0].body, 'last comment');
  assert.equal(bundle.events[0].id, 'e'); store.closeShare(); assert.equal(Object.hasOwn(store.reviews[0], 'markdown'), false);
});

test('6,300 full-length comments and their ledger survive the owner GET without dropping the tail', async () => {
  const count = 6300, body = 'x'.repeat(4000);
  const response = bytes({review: {...summary('a'), markdown: 'Discussion', comment_count: count},
    comments: Array.from({length: count}, (_, i) => ({id: 'c' + i, body, visibility: i % 2 ? 'internal' : 'public'})),
    events: [{id: 'first'}, {id: 'last'}], section_titles: {'sec-1': 'Discussion'}});
  assert.ok(response.data.byteLength > 24 * 1024 * 1024);
  const {model} = owner({get(_id, limit) {
    if (response.data.byteLength > limit) throw new HttpFailure(0, 'response_too_large');
    return response;
  }});
  const store = new ReviewCenterStore(), bundle = await store.openShare('a', model);
  assert.equal(bundle?.comments.length, count); assert.equal(bundle.comments[0].id, 'c0');
  assert.equal(bundle.comments.at(-1).body.length, 4000); assert.equal(bundle.comments.at(-1).id, 'c6299');
  assert.equal(bundle.comments.at(-1).visibility, 'internal'); assert.deepEqual(bundle.events.map(e => e.id), ['first', 'last']);
  assert.equal(bundle.section_titles['sec-1'], 'Discussion');
});

test('owner read denial and a bundle beyond the local read budget never turn cached/partial detail into a successful read', async () => {
  for (const [error, key] of [[new HttpFailure(0, 'response_too_large'), 'response_too_large'], [new HttpFailure(403, 'permission_denied'), 'review_share_error_forbidden']]) {
    let fail = false;
    const {model, calls} = owner({list: () => [summary('a')], get: id => { if (fail) throw error; return bytes(document(id)); }});
    const store = new ReviewCenterStore(); await store.openShare('a', model); fail = true;
    assert.equal(await store.openShare('a', model), undefined); assert.equal(store.detailError, key);
    assert.equal(store.detail, undefined, 'do not present an incomplete or denied owner view');
    assert.equal(store.reviews[0]?.id, 'a'); assert.equal(Object.hasOwn(store.reviews[0], 'markdown'), false);
    assert.ok(calls.every(([method, path]) => method === 'GET' && [base, base + '/a'].includes(path)));
  }
});

test('a newer summary requires reading the new comments before marking the share as read', async () => {
  for (const timing of ['during', 'after']) {
    let count = 1;
    const row = () => ({...summary('a', count), comment_count: count});
    const delay = Promise.withResolvers();
    const {model, calls} = owner({list: () => [row()], get: async () => {
      const payload = bytes({review: {...row(), markdown: 'Review'},
        comments: Array.from({length: count}, (_, i) => ({id: String(i + 1), body: 'Comment ' + i}))});
      await delay.promise; return payload;
    }, post: () => ({review: {...row(), unread_comment_count: 0, owner_seen_at: savedAt}})});
    const store = new ReviewCenterStore();
    const first = store.openShare('a', model);
    if (timing === 'after') { delay.resolve(); await first; }
    count = 2;
    await store.refreshList(model);
    delay.resolve(); await first;
    assert.equal(store.detail.comments.length, 1);
    assert.equal(await store.markAllCommentsRead('a', model), false);
    assert.equal(calls.filter(([verb]) => verb === 'POST').length, 0);
    assert.equal(store.detail.comments.length, 2);
    assert.equal(store.unreadTotal, 2);
    assert.equal(await store.markAllCommentsRead('a', model), true);
    assert.equal(store.unreadTotal, 0);
    store.dispose();
  }
});

test('an in-flight detail cannot restore an active share after revocation leaves the list window', async () => {
  const get = Promise.withResolvers(), receipt = Promise.withResolvers(); let held = false, rows = [summary('a')];
  const {model} = owner({get: id => held ? get.promise : bytes(document(id)), list: () => rows, post: () => receipt.promise});
  const store = new ReviewCenterStore(); await store.openShare('a', model);
  const deleting = store.revokeShare('a', model); held = true;
  const reading = store.openShare('a', model);
  receipt.resolve({review: {...summary('a'), status: 'revoked', revoked_at: savedAt}});
  assert.equal(await deleting, true); assert.equal(store.detail.review.status, 'revoked');
  rows = [summary('b', 1)]; await store.refreshList(model); assert.equal(store.reviews.some(r => r.id === 'a'), false);
  get.resolve(bytes(document('a'))); await reading;
  assert.equal(store.detail.review.status, 'revoked'); assert.notEqual(store.reviews.find(r => r.id === 'a')?.status, 'active');
  assert.equal(store.detail.review.markdown, 'Full text: a'); assert.equal(store.unreadTotal, 1); assert.equal(store.loadingDetail, false);
  store.dispose();
});
