import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {registerHooks, stripTypeScriptTypes} from 'node:module';
import test from 'node:test';
import {resolveArkTSImport} from './support/arkts-import.mjs';

registerHooks({
  resolve(spec, context, next) {
    if (['./ClientModel', '../platform/HubTransport'].includes(spec)) {
      return {url: 'schedule:native', shortCircuit: true};
    }
    if (context.parentURL?.endsWith('.ets') && spec.startsWith('.')) return resolveArkTSImport(spec, context.parentURL);
    return next(spec, context);
  },
  load(url, context, next) {
    if (url === 'schedule:native') return {format: 'module', shortCircuit: true,
      source: 'export class ClientModel {} export class HttpFailure extends Error {}'};
    if (!url.endsWith('.ets')) return next(url, context);
    const code = readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*|@Trace\s+/g, '');
    return {format: 'module', source: stripTypeScriptTypes(code), shortCircuit: true};
  }
});
const {ManagementModel} = await import('../entry/src/main/ets/models/ManagementModel.ets');
const routine = (id, tags) => ({id, title: id, prompt: 'Draft a report', enabled: true, repeat: 'daily',
  time: '09:00', ...(tags === undefined ? {} : {tags})});

async function fixture(tasks = [routine('old'), routine('a', ['Work', 'daily']), routine('b', ['work', 'daily'])]) {
  const state = {tasks, calls: [], writes: []};
  const model = {epoch: 1, forgottenEpoch: 0, profile: {id: 'demo', manager: 'owner'}, features: [],
    scope() {return this.profile.id + '/' + this.profile.manager;}, connectionGeneration() {return this.epoch;},
    owns(n, key) {return n === this.epoch && key === this.scope();}, repo: () => ({call})};
  async function call(path, method, body, op, admit) {
    state.calls.push(path);
    if (path === '/api/v1/assistant/runs') return {runs: [{id: 'run', title: 'Run'}]};
    if (method === 'GET') {
      assert.equal(path, '/api/v1/assistant/tasks');
      if (state.failRead) throw Error('offline');
      if (state.delay) return state.delay.promise;
      return {tasks: structuredClone(state.tasks)};
    }
    assert.equal(admit(), true);
    state.writes.push({path, method, body});
    if (state.failWrite) throw Error('rejected');
    if (method === 'POST') state.tasks.push({...body, id: 'new'});
    else if (method === 'PUT') Object.assign(state.tasks.find(r => r.id === body.id), body);
    else assert.fail(method);
    return {task: {...body, id: body.id || 'new'}};
  }
  const page = new ManagementModel();
  await page.load('schedules', model);
  return {page, model, state};
}

test('legacy and missing fields are empty; local filtering is exact and never changes the full list or run history', async () => {
  const {page, state} = await fixture();
  assert.deepEqual(page.rows[0].scheduleTags, []);
  assert.deepEqual(page.scheduleTagOptions, ['Work', 'daily', 'work']);
  const list = page.rows, readCount = state.calls.length;
  for (const [label, expected] of [['Work',['a']], ['work',['b']], ['daily',['a','b']], ['', ['old','a','b']]]) {
    page.selectScheduleTag(label);
    assert.deepEqual(page.rows.filter(x => page.matchesScheduleTag(x)).map(x => x.id), expected);
    assert.equal(page.rows, list);
    assert.equal(page.scheduleRuns.length, 1);
  }
  assert.equal(state.calls.length, readCount);
  assert.equal(state.writes.length, 0);
});

test('new tasks include normalized labels even if Save is tapped before Add', async () => {
  const {page, model, state} = await fixture();
  page.beginSchedule();
  assert.ok(page.applyScheduleTemplate('weekly_report', 'Report', 'Draft the report'));
  page.changeSchedule('tagInput', '  Work  ');
  page.scheduleDraft.addTag();
  page.changeSchedule('tagInput', 'Work');
  page.scheduleDraft.addTag();
  page.changeSchedule('tagInput', '  work, today  ');
  assert.equal(await page.saveSchedule(model), true);
  assert.equal(state.writes.length, 1);
  assert.equal(state.writes[0].method, 'POST');
  assert.equal(state.writes[0].body.title, 'Report');
  assert.deepEqual(state.writes[0].body.tags, ['Work','work, today']);
  assert.deepEqual(page.rows.at(-1).scheduleTags, ['Work','work, today']);
});

test('edits omit unchanged tags, toggles never write tags, and removing the last tag clears them explicitly', async () => {
  const {page, model, state} = await fixture();
  page.beginSchedule(page.rows[1]);
  page.changeSchedule('title', 'A title');
  assert.ok(await page.saveSchedule(model));
  assert.equal('tags' in state.writes[0].body, false);
  assert.ok(await page.setScheduleEnabled(model, page.rows[1], false));
  assert.equal('tags' in state.writes[1].body, false);
  page.beginSchedule(page.rows[1]);
  assert.deepEqual(page.scheduleDraft.tags, ['Work','daily']);
  page.scheduleDraft.removeTag('daily');
  page.scheduleDraft.removeTag('Work');
  assert.ok(await page.saveSchedule(model));
  assert.deepEqual(state.writes[2].body.tags, []);
  assert.deepEqual(page.rows[1].scheduleTags, []);
  assert.deepEqual(page.scheduleTagOptions, ['work','daily']);
});

test('adding the first label to a legacy task and cancelling an edit preserve unrelated fields', async () => {
  const {page, model, state} = await fixture();
  page.beginSchedule(page.rows[0]);
  page.changeSchedule('tagInput', '巡检');
  page.cancelSchedule();
  assert.equal(state.writes.length, 0);
  page.beginSchedule(page.rows[0]);
  assert.deepEqual(page.scheduleDraft.tags, []);
  assert.equal(page.scheduleDraft.tagInput, '');
  page.changeSchedule('tagInput', '巡检');
  assert.ok(await page.saveSchedule(model));
  assert.deepEqual(state.writes[0].body.tags, ['巡检']);
  assert.equal(state.writes[0].body.prompt, 'Draft a report');
  assert.equal('push' in state.writes[0].body, false);
});

test('normalization follows Go whitespace, preserves punctuation and embedded newlines, and compares by case', async () => {
  const {page,model,state} = await fixture([routine('tagged', [' A ', 'A','a','', 'two\nlines','\u0085x\u3000','\ufeffx'])]);
  assert.deepEqual(page.rows[0].scheduleTags, ['A','a','two\nlines','x','\ufeffx']);
  page.beginSchedule(page.rows[0]);
  page.changeSchedule('tagInput', '\u0085 new + tag \u3000');
  assert.ok(await page.saveSchedule(model));
  assert.deepEqual(state.writes[0].body.tags, ['A','a','two\nlines','x','\ufeffx','new + tag']);
});

test('the server limits count Unicode code points and apply after deduplication, including cron', async () => {
  const {page,model,state} = await fixture([routine('full',Array.from({length: 16}, (_,i) => 't'+i))]);
  page.beginSchedule(page.rows[0]);
  page.changeSchedule('repeat','cron');
  page.changeSchedule('tagInput',' t4 ');
  assert.equal(page.scheduleValid(), true);
  page.changeSchedule('tagInput','t16');
  assert.equal(page.scheduleValid(), false);
  assert.equal(await page.saveSchedule(model), false);
  assert.equal(page.scheduleDraft.tagError(), 'schedule_tags_too_many');
  page.scheduleDraft.removeTag('t1');
  page.changeSchedule('tagInput','🌗'.repeat(65));
  assert.equal(page.scheduleValid(), false);
  assert.equal(page.scheduleDraft.tagError(), 'schedule_tag_too_long');
  assert.equal(state.writes.length, 0);
  page.changeSchedule('tagInput','🌗'.repeat(64));
  assert.ok(await page.saveSchedule(model));
  assert.equal(state.writes[0].body.tags.length, 16);
});

test('a filter survives refresh and a failed read, then falls back to All if its last match disappears', async () => {
  const {page,model,state} = await fixture();
  page.selectScheduleTag('Work');
  state.failRead = true;
  await page.load('schedules',model);
  assert.ok(page.error);
  state.failRead = false;
  await page.load('schedules',model);
  assert.equal(page.scheduleTag,'Work');
  page.beginSchedule(page.rows[1]);
  page.scheduleDraft.removeTag('Work');
  assert.ok(await page.saveSchedule(model));
  assert.equal(page.scheduleTag,'');
  assert.equal(page.rows.filter(x => page.matchesScheduleTag(x)).length, 3);
});

test('owner changes retire the draft and filter even when the same label exists on both managers', async () => {
  const {page,model,state} = await fixture();
  page.selectScheduleTag('Work');
  page.beginSchedule(page.rows[1]);
  page.changeSchedule('tagInput','private');
  const gate = state.delay = Promise.withResolvers();
  const late = page.load('schedules',model);
  model.profile.manager = 'second';
  state.delay = null;
  state.tasks = [routine('a',['Work'])];
  await page.load('schedules',model);
  gate.resolve({tasks:[routine('old',['private'])]});
  await late;
  assert.equal(page.scheduleTag,'');
  assert.deepEqual(page.scheduleTagOptions, ['Work']);
  assert.equal(page.scheduleDraft.tagInput,'');
  assert.equal(await page.saveSchedule(model),false);
  assert.equal(state.writes.length,0);
});

test('an untouched draft cannot overwrite labels from a newer read; a conflicting label edit is refused', async () => {
  for (const edited of [false,true]) {
    const {page,model,state} = await fixture();
    page.beginSchedule(page.rows[1]);
    if (edited) page.changeSchedule('tagInput','local');
    state.tasks[1].tags=['remote'];
    await page.load('schedules',model);
    assert.equal(await page.saveSchedule(model), !edited);
    assert.deepEqual(state.tasks[1].tags, ['remote']);
    if (edited) {
      assert.equal(state.writes.length,0);
      assert.equal(page.error, 'schedule_tags_changed');
    } else assert.equal('tags' in state.writes[0].body, false);
  }
});

test('a refused edit retains the entered label and filter for a deliberate retry', async () => {
  const {page,model,state} = await fixture();
  page.selectScheduleTag('Work');
  page.beginSchedule(page.rows[1]);
  page.changeSchedule('tagInput','new');
  state.failWrite=true;
  assert.equal(await page.saveSchedule(model),false);
  assert.equal(page.scheduleDraft.tagInput,'new');
  assert.equal(page.scheduleTag,'Work');
  assert.deepEqual(page.rows[1].scheduleTags,['Work','daily']);
  assert.equal(state.writes.length,1);
});

test('the editor and filter use localized labels and preserve the independent history bindings', () => {
  const read = name => readFileSync(new URL('../entry/src/main/' + name, import.meta.url),'utf8');
  const controls = read('ets/components/ScheduleTags.ets');
  const settings = read('ets/components/SettingsPage.ets');
  assert.match(settings, /ForEach\(this\.visibleSchedules,/);
  assert.match(settings, /ScheduleTagBadges\(\{ tags: binding\.value\.scheduleTags/);
  assert.match(settings, /ForEach\(this\.scheduleRunBindings,/);
  assert.match(controls, /accessibilitySelected\(this\.management\.scheduleTag === tag\)/);
  assert.match(controls, /accessibilityText\(tr\('remove'\) \+ ' ' \+ tag\)/);
  const keys = ['schedule_tags_all','schedule_tag_input','schedule_tag_add','schedule_tags_too_many',
    'schedule_tag_too_long','schedule_tags_changed'].sort();
  for (const locale of ['base','en_US','zh_CN','ja_JP']) {
    const data = JSON.parse(read('resources/' + locale + '/element/schedule_tags.json')).string;
    assert.deepEqual(data.map(x => x.name).sort(), keys);
    assert.ok(data.every(x => x.value.trim()));
  }
});

test('the Create menu starts a valid draft before applying a template on a fresh schedules page', async () => {
  const settings = readFileSync(new URL('../entry/src/main/ets/components/SettingsPage.ets', import.meta.url), 'utf8');
  const menu = settings.slice(settings.indexOf('ForEach(listScheduleTemplates()'), settings.indexOf('private scheduleTime('));
  const handler = menu.match(/\.onClick\(\(\) => \{([\s\S]*?)\n\s*\}\)/);
  assert.ok(handler);
  const select = new Function('template', 'tr', stripTypeScriptTypes(handler[1]));
  const {page, model, state} = await fixture();
  const ui = {management: page, scheduleEditOpen: false};
  select.call(ui, {id:'weekly_report', titleKey:'Report', promptKey:'Draft it'}, key => key);
  assert.equal(ui.scheduleEditOpen, true);
  assert.equal(page.scheduleDraft.title, 'Report');
  assert.equal(state.writes.length, 0);
  page.changeSchedule('tagInput', 'Weekly');
  assert.ok(await page.saveSchedule(model));
  assert.deepEqual(state.writes[0].body.tags, ['Weekly']);
});
