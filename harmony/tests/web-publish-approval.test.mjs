import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import test from 'node:test';
import * as publishing from '../entry/src/main/ets/core/WebPublish.ts';

const read = path => readFileSync(new URL('../entry/src/main/' + path, import.meta.url), 'utf8');
const source = read('ets/components/WebPublishPage.ets');
const compile = text => stripTypeScriptTypes(text, {mode: 'transform'});
const wire = read('ets/models/Wire.ets');
const Wire = new Function('return ' + compile(wire.slice(wire.indexOf('class Wire {'), wire.indexOf('export class ImageLimits'))))();
const methods = source.slice(source.indexOf('  @Local private loading:'), source.indexOf('  @Builder originBanner'))
  .replace(/@Local\s+/g, '');
const config = '/api/v1/artifacts/config', pages = '/api/v1/artifacts', drafts = '/api/v1/artifact-drafts';
const denial = () => Object.assign(new Error('Untrusted server text'), {status: 403, code: 'owner_enrollment_required'});
const ok = {
  [config]: {enabled: true},
  [pages]: {artifacts: [{artifact_id: 'site', title: 'Example'}]},
  [drafts]: {drafts: [{draft_id: 'draft', status: 'pending', revision: 1, content_sha256: 'body'}]}
};

function mount() {
  const calls = [], errors = [];
  const scope = {...publishing, Wire, tr: key => key, util: {generateRandomUUID: () => 'example'},
    picker: {DocumentSelectOptions: class {}, DocumentViewPicker: class { async select() { return ['sample.html']; } }},
    fileIo: {OpenMode: {}, openSync: () => ({fd: 1}), statSync: () => ({size: 1}), readSync: () => 1, closeSync() {}},
    nativeEnvironment: {leaveTextInput() {}}, Haptics: {error() {}, success() {}, selection() {}},
    toastCenter: {error: text => errors.push(text), success() {}}};
  const Page = new Function(...Object.keys(scope), 'return ' + compile('class Page {' + methods + '}'))(...Object.values(scope));
  const page = new Page();
  const repo = {respond: path => ok[path], async call(path, method = 'GET') {
    calls.push([method, path]);
    return this.respond(path);
  }};
  repo.uploadArtifactDraft = path => repo.call(path, 'POST');
  page.getUIContext = () => ({getHostContext: () => ({})});
  page.model = {connected: true, viewerRole: 'full', generation: 1, repo: () => repo, scope: () => 'test',
    connectionGeneration() { return this.generation; }, owns(gen, key) { return gen === this.generation && key === this.scope(); }};
  page.mounted = true;
  return {page, repo, calls, errors};
}

function checkBlocked(page) {
  assert.equal(page.approvalRequired, true);
  assert.equal(page.loading, false);
  assert.equal(page.config, undefined);
  assert.deepEqual(page.artifacts, []);
  assert.deepEqual(page.drafts, []);
  assert.equal(page.activeDraft, undefined);
  assert.equal(page.versionArtifact, undefined);
  assert.deepEqual(page.versions, []);
  assert.equal(page.errorText, '');
}

test('only the device approval code on 403 enters the enrollment state', () => {
  const map = publishing.mapWebPublishConflict;
  assert.equal(map(denial()), 'web_publish_owner_enrollment');
  assert.equal(map({status: 403, code: 'human_owner_required'}), 'web_publish_action_failed');
  assert.equal(map({status: 403, message: 'owner_enrollment_required'}), 'web_publish_action_failed');
  assert.equal(map({status: 500, code: 'owner_enrollment_required'}), 'web_publish_action_failed');
  assert.equal(map({status: 404}), 'web_publish_not_found');
  assert.equal(map({status: 409, code: 'draft_changed'}), 'web_publish_draft_changed');
});

for (const route of [config, pages, drafts]) {
  test('approval at ' + route + ' hides prior data and retry reads fresh pages and drafts', async () => {
    const {page, repo, calls} = mount();
    await page.loadAll();
    page.versionArtifact = page.artifacts[0];
    page.versions = [{version: 1}];
    page.activeDraft = page.drafts[0];
    repo.respond = path => { if (path === route) throw denial(); return ok[path]; };
    await page.loadAll();
    checkBlocked(page);
    await page.loadAll();
    checkBlocked(page);
    repo.respond = path => path === pages ? {artifacts: [{artifact_id: 'fresh'}]} : ok[path];
    await page.loadAll();
    assert.equal(page.approvalRequired, false);
    assert.equal(page.config.enabled, true);
    assert.deepEqual(page.artifacts.map(a => a.id), ['fresh']);
    assert.deepEqual(page.drafts.map(d => d.id), ['draft']);
    assert.deepEqual(calls.slice(-3), [config, pages, drafts].map(path => ['GET', path]));
    assert.ok(calls.every(([verb]) => verb === 'GET'));
  });
}

test('ordinary errors, disabled publishing and the optional draft fallback remain distinct', async () => {
  const {page, repo} = mount();
  repo.respond = () => { throw Object.assign(new Error(), {status: 403, code: 'forbidden'}); };
  await page.loadAll();
  assert.equal(page.errorText, 'web_publish_action_failed');
  assert.ok(!page.approvalRequired);
  repo.respond = () => ({enabled: false});
  await page.loadAll();
  assert.equal(page.config.enabled, false);
  repo.respond = path => { if (path === drafts) throw new Error('offline'); return ok[path]; };
  await page.loadAll();
  assert.equal(page.artifacts.length, 1);
  assert.deepEqual(page.drafts, []);
  assert.ok(!page.approvalRequired);
});

for (const [action, invoke] of [
  ['draft detail', p => p.openDraftReview(p.drafts[0])],
  ['versions', p => p.openVersions(p.artifacts[0])],
  ['publish', p => { p.activeDraft = p.drafts[0]; return p.publishActiveDraft(); }],
  ['decline', p => { p.activeDraft = p.drafts[0]; return p.declineActiveDraft(); }],
  ['upload', p => { p.startUpload(); return p.uploadLocalBundle(); }],
  ['copy link', p => p.copyPublishedLink(p.artifacts[0])],
  ['restore', p => p.restoreVersion(p.artifacts[0], {version: 1})],
  ['auto update', p => p.toggleAutoUpdate(p.artifacts[0], false)],
  ['revoke', p => p.revokeArtifact(p.artifacts[0])],
  ['republish', p => p.republishArtifact(p.artifacts[0])],
  ['permanent deletion', p => p.executePermanentDelete({...p.artifacts[0], effectiveStatus: 'revoked'})]
]) {
  test(action + ' shows approval until manual retry, with no repeated action', async () => {
    const {page, repo, calls, errors} = mount();
    await page.loadAll();
    repo.respond = () => { throw denial(); };
    calls.length = 0;
    await invoke(page);
    checkBlocked(page);
    assert.deepEqual(errors, []);
    assert.equal(calls.length, 1);
    repo.respond = path => ok[path];
    await page.loadAll();
    assert.equal(page.approvalRequired, false);
    assert.equal(page.activeDraft, undefined);
    assert.deepEqual(calls.slice(1), [config, pages, drafts].map(path => ['GET', path]));
  });
}

test('approval while reading an uploaded draft stops the automatic refresh', async () => {
  const {page, repo, calls} = mount();
  await page.loadAll();
  repo.respond = path => {
    if (path === drafts) return {draft: {draft_id: 'sample'}};
    if (path === drafts + '/sample') throw denial();
    return ok[path];
  };
  calls.length = 0;
  page.startUpload();
  await page.uploadLocalBundle();
  checkBlocked(page);
  assert.deepEqual(calls, [['POST', drafts], ['GET', drafts + '/sample']]);
});

test('a stale receipt cannot replace the new connection or re-open a previously denied draft', async () => {
  const {page, repo} = mount();
  await page.loadAll();
  const late = Promise.withResolvers();
  repo.respond = () => late.promise;
  const open = page.openDraftReview(page.drafts[0]);
  repo.respond = () => { throw denial(); };
  await page.loadAll();
  checkBlocked(page);
  repo.respond = path => ok[path];
  await page.loadAll();
  late.resolve({draft: {draft_id: 'draft'}});
  await open;
  assert.equal(page.activeDraft, undefined);
  const stale = Promise.withResolvers();
  repo.respond = () => stale.promise;
  const loading = page.loadAll();
  page.model.generation++;
  repo.respond = path => ok[path];
  await page.loadAll();
  stale.reject(denial());
  await loading;
  assert.equal(page.approvalRequired, false);
  assert.equal(page.artifacts[0].id, 'site');
});

test('approval is a page with a read-only retry and localized device instructions', () => {
  const block = source.match(/if \(this\.approvalRequired\) \{\s*PersonaEmptyState\(\{([\s\S]*?)\n\s*\}\)/)?.[1];
  assert.ok(block);
  assert.match(block, /title: tr\('web_publish_owner_enrollment_title'\)/);
  assert.match(block, /message: tr\('web_publish_owner_enrollment'\)/);
  assert.match(block, /actionLabel: tr\('retry'\)/);
  assert.match(block, /onAction: \(\) => \{ void this\.loadAll\(\); \}/);
  for (const [loc, path] of Object.entries({base: 'Server admin › Devices', en_US: 'Server admin › Devices',
    zh_CN: '服务器管理 › 设备', ja_JP: 'サーバー管理 › デバイス'})) {
    const catalog = file => JSON.parse(read('resources/' + loc + '/element/' + file + '.json')).string;
    const strings = new Map([...catalog('string'), ...catalog('wave40_terminal_removals')].map(s => [s.name, s.value]));
    const detail = strings.get('web_publish_owner_enrollment');
    assert.ok(strings.get('web_publish_owner_enrollment_title')?.trim());
    assert.ok(detail.includes(path) && detail.includes(strings.get('retry')), loc);
    assert.doesNotMatch(detail, /403|owner_enrollment_required/);
  }
});
