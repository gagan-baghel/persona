import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { randomUUID } from 'node:crypto';
import { resolveArkTSImport } from './support/arkts-import.mjs';
import * as comm from '../entry/src/main/ets/core/AgentCommunication.ts';
import * as tasks from '../entry/src/main/ets/core/TasksKernel.ts';
import * as time from '../entry/src/main/ets/core/TimeRule.ts';
import * as speed from '../entry/src/main/ets/core/ModelSpeed.ts';
import { parseSecretHandoffRequest } from '../entry/src/main/ets/core/SecretCards.ts';

const ets = new URL('../entry/src/main/ets/', import.meta.url);
const source = (name) => readFileSync(new URL(name, ets), 'utf8');
const tick = () => new Promise((resolve) => setImmediate(resolve));
const stub = (url) => ({ url, shortCircuit: true });
const mocks = {
  'fixture:kit': 'export const url = { URL: { parseURL: v => new URL(v) } }; export const util = { generateRandomUUID: () => crypto.randomUUID() };',
  'fixture:client': 'export class ClientModel {}',
  'fixture:repo': 'export const segment = encodeURIComponent;',
  'fixture:strings': 'export const tr = key => key;',
  'fixture:store': 'export class LocalStore {}',
  'fixture:http': 'export class HttpFailure extends Error { constructor(status, code, resultUnknown = false) { super(code); Object.assign(this, { status, code, resultUnknown }); } }'
};
registerHooks({
  resolve(specifier, context, next) {
    if (mocks[specifier]) return stub(specifier);
    if (specifier === '@kit.ArkTS') return stub('fixture:kit');
    if (context.parentURL?.endsWith('.ets')) {
      if (specifier === './ClientModel') return stub('fixture:client');
      if (specifier === './HubRepository') return stub('fixture:repo');
      if (specifier === '../platform/HubTransport') return stub('fixture:http');
      if (specifier === '../platform/LocalStore') return stub('fixture:store');
      if (specifier === '../design/Strings') return stub('fixture:strings');
      if (specifier.startsWith('.')) return resolveArkTSImport(specifier, context.parentURL);
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (mocks[url]) return { format: 'module', source: mocks[url], shortCircuit: true };
    if (url.endsWith('.ets')) {
      const code = readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*|@Trace\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(code), shortCircuit: true };
    }
    return next(url, context);
  }
});

const { Wire, ResourceRow } = await import('../entry/src/main/ets/models/Wire.ets');
const { ExtensionUIModel } = await import('../entry/src/main/ets/models/ExtensionUI.ets');
const { sessionModeAvailable } = await import('../entry/src/main/ets/models/SessionModes.ets');
const { HttpFailure } = await import('fixture:http');
const { MutationStore } = await import('../entry/src/main/ets/models/MutationStore.ets');
function owner(call, readView = async () => '{"view":{"sections":[]}}') {
  const profile = { id: 'hub', manager: 'manager' };
  return {
    profile, features: [], connected: true, demo: false, sessions: [], selected: new ResourceRow(),
    connectionGeneration: () => 1, scope: () => profile.id + '/' + profile.manager,
    owns(g, s) { return g === 1 && s === this.scope(); },
    refresh: async () => {}, observeEvents: () => () => {},
    repo: () => ({ call, transport: { request: readView } })
  };
}
// Exercise the production component methods with a local repository. Strip only ArkUI decorators and builders.
function controller(file, name, end, deps = {}) {
  const text = source('components/' + file + '.ets').split('export struct ' + name + ' {')[1].split(end)[0];
  const body = text.replace(/@Monitor\([^)]*\)|@(?:Local|Require|Param|Computed)\b/g, '');
  const env = { Wire, HttpFailure, nativeEnvironment: {}, tr: k => k, trError: k => k, ...deps };
  const js = stripTypeScriptTypes('class Subject {' + body + '\n}', { mode: 'transform' });
  return new Function(...Object.keys(env), 'return ' + js)(...Object.values(env));
}
const launcherStrings = new Map(JSON.parse(readFileSync(
  new URL('../resources/base/element/wave44b_comms_discovery_1pw.json', ets), 'utf8')).string.map(row => [row.name, row.value]));
const ToolSection = controller('SettingsV2Subpages', 'DiscoveredLaunchersSection', '  build()',
  { tr: key => launcherStrings.get(key) || key, managerHeader: manager => ({ 'X-Persona-Manager': manager }) });
const Scopes = controller('AgentCommunicationScopesCard', 'AgentCommunicationScopesCard', '  @Builder grantCard',
  { ...comm, Colors: { danger: 'danger' }, Haptics: { success() {}, tap() {}, error() {} }, toastCenter: { success() {} },
    DialogAlignment: { Center: 0 }, formatGrantDeadlineDisplay: () => ({ status: 'none', exactTime: '' }), interfaceIntlLocale: () => 'en',
    httpErrorCode: () => ({ status: 0, code: '', rawBody: '' }) });
const Controls = controller('SessionTools', 'AgentSessionControls', '  build()', { ...speed, sessionModeAvailable });
const tool = { machine: 'computer', machine_name: 'Computer', source: 'desktop', launcher: 'example', enabled: false };
const grant = (id, todo, machine, session) => ({
  id, messages: { identity: 'user', delegation: { todo_id: todo, machine_id: machine, session_id: session,
    recipients: ['Alice'], topic: 'Schedule', expires_at: '2030-01-01T12:00:00Z' } }
});
const inventory = [grant('first', 'task', 'a', 'same'), grant('second', 'other', 'b', 'same')];

test('task and session reads use the selected manager, with no unscoped list on partial identity', async () => {
  const card = new Scopes(), calls = [];
  card.model = owner(async (...args) => { calls.push(args); return { authorizations: inventory }; });
  card.showSwitch = false;
  card.machineId = 'a';
  card.aboutToAppear();
  assert.equal(calls.length, 0);
  card.sessionId = 'same';
  card.managerOverride = 'team';
  card.onScopeChanged();
  await tick();
  assert.deepEqual(card.visibleGrants.map(g => g.id), ['first']);
  assert.deepEqual(calls.map(c => [c[0], c[9]]), [[comm.agentCommunicationGrantsPath(), { 'X-Persona-Manager': 'team' }]]);
  card.machineId = card.sessionId = '';
  card.todoId = 'other';
  card.onScopeChanged();
  assert.equal(card.visibleGrants.length, 0);
  await tick();
  assert.deepEqual(card.visibleGrants.map(g => g.id), ['second']);
  let dialog;
  card.getUIContext = () => ({ showAlertDialog: d => { dialog = d; } });
  card.confirmRevokeGrant(card.visibleGrants[0]);
  card.todoId = 'task';
  card.onScopeChanged();
  dialog.secondaryButton.action();
  assert.ok(calls.every(c => c[1] === 'GET'));
  card.aboutToDisappear();
});

test('a delayed grants response cannot populate a retargeted or unmounted card', async () => {
  const pending = [], card = new Scopes();
  card.model = owner(() => new Promise(resolve => pending.push(resolve)));
  card.showSwitch = false; card.todoId = 'task';
  card.aboutToAppear();
  card.managerOverride = 'second';
  card.onScopeChanged();
  pending[0]({ authorizations: inventory });
  await tick();
  assert.equal(card.grants.length, 0);
  card.aboutToDisappear();
  pending[1]({ authorizations: inventory });
  await tick();
  assert.equal(card.grants.length, 0);
});

test('launcher confirmation targets a concrete source and takes the saved value from the reply', async () => {
  const c = new ToolSection(), calls = [];
  c.model = owner(async (...args) => {
    calls.push(args);
    return { tools: [{ ...tool, enabled: args[1] === 'PUT' }] };
  });
  let dialog;
  c.getUIContext = () => ({ showAlertDialog: d => { dialog = d; } });
  c.aboutToAppear();
  await tick();
  c.confirm(c.tools[0]);
  dialog.primaryButton.action();
  assert.equal(calls.length, 1);
  assert.equal(c.tools[0].enabled, false);
  c.confirm(c.tools[0]);
  dialog.secondaryButton.action();
  await tick();
  assert.deepEqual(calls[1].slice(0, 3), ['/api/v1/execution/discovered', 'PUT',
    { machine: 'computer', source: 'desktop', launcher: 'example', enabled: true }]);
  assert.deepEqual(calls[1][9], { 'X-Persona-Manager': 'manager' });
  assert.equal(c.tools[0].enabled, true);
  assert.equal(c.pendingChanges.size, 0);
  c.confirm(c.tools[0]);
  c.model.profile.manager = 'another';
  dialog.secondaryButton.action();
  assert.equal(calls.length, 2);
  c.aboutToDisappear();
});

test('colliding machine and launcher names are distinct in rows, spoken labels and the live confirmation', async () => {
  const c = new ToolSection(), puts = [], dialogs = [];
  const tools = [
    { ...tool, machine_name: 'Studio', machine: 'one', display_name: 'Tool', launcher: 'alpha' },
    { ...tool, machine_name: 'Studio', machine: 'one', display_name: 'Tool', launcher: 'beta' },
    { ...tool, machine_name: 'Studio', machine: 'two', display_name: 'Tool', launcher: 'alpha' },
  ];
  c.getUIContext = () => ({ showAlertDialog: dialog => dialogs.push(dialog) });
  c.model = owner(async (_path, verb, body) => {
    if (verb === 'PUT') puts.push(body);
    return { tools: tools.map(row => ({ ...row, enabled: puts.some(change =>
      change.machine === row.machine && change.launcher === row.launcher) })) };
  });
  c.aboutToAppear();
  await tick();
  for (const row of c.tools) c.confirm(row);
  assert.equal(new Set(dialogs.map(d => d.title + '\n' + d.message)).size, 3);
  for (const [i, row] of tools.entries()) {
    assert.ok(dialogs[i].title.includes(row.launcher));
    assert.ok(dialogs[i].message.includes(row.machine));
    assert.ok(dialogs[i].message.includes(row.source));
    assert.ok(c.title(row).includes(row.launcher) && c.location(row).includes(row.machine));
  }
  assert.match(source('components/SettingsV2Subpages.ets'), /accessibilityText\(this\.title\(row\) \+ ' · ' \+ this\.location\(row\)\)/);
  dialogs[1].secondaryButton.action();
  await tick();
  assert.deepEqual(puts, [{ machine: 'one', source: 'desktop', launcher: 'beta', enabled: true }]);
  c.aboutToDisappear();
});

test('a MutationStore path collision sends nothing and the same launcher can be retried after the preceding PUT settles', async () => {
  const storage = new Map(), journal = new MutationStore({
    get: async k => storage.get(k) || '', put: async (k,v) => storage.set(k,v), remove: async k => storage.delete(k)
  }, 'manager');
  const path = '/api/v1/execution/discovered';
  const previous = await journal.begin(path, 'PUT', '{}');
  const other = { ...tool, launcher: 'another' }, sends = [], c = new ToolSection();
  c.model = owner(async (_path, verb, body) => {
    if (verb === 'PUT') {
      const receipt = await journal.begin(path, verb, JSON.stringify(body));
      sends.push(body);
      await journal.finish(receipt, 'done');
    }
    return { tools: [{ ...tool, enabled: sends.length > 0 }, other] };
  });
  let dialog;
  c.getUIContext = () => ({ showAlertDialog: d => { dialog = d; } });
  c.aboutToAppear(); await tick();
  c.confirm(c.tools[0]); dialog.secondaryButton.action(); await tick();
  assert.equal(sends.length, 0);
  assert.equal(c.pendingChanges.size, 0);
  assert.equal(c.error, 'pending_action');
  assert.ok(c.tools.every(row => c.canChange(row)));
  await c.read(); await c.read();
  assert.ok(c.tools.every(row => c.canChange(row)));
  await journal.finish(previous, 'done');
  c.confirm(c.tools[0]); dialog.secondaryButton.action(); await tick();
  assert.equal(sends.length, 1);
  assert.ok(c.tools[0].enabled);
  c.aboutToDisappear();
});

test('accepted launcher writes remain pending until a GET confirms them; unsupported managers hide the control', async () => {
  const c = new ToolSection();
  let enabled = false;
  c.model = owner(async (_path, verb) => {
    if (verb === 'PUT') throw new HttpFailure(202, 'pending');
    return { tools: [{ ...tool, enabled }] };
  });
  c.aboutToAppear();
  await tick();
  await c.save(c.tools[0], true, c.admission());
  assert.equal(c.tools[0].enabled, false);
  assert.equal(c.pendingChanges.get(c.toolKey(tool)), true);
  enabled = true;
  await c.read();
  assert.equal(c.pendingChanges.size, 0);
  assert.equal(c.tools[0].enabled, true);
  c.model = owner(async () => { throw new HttpFailure(404, 'not_found'); });
  c.reset();
  await tick();
  assert.equal(c.unsupported, true);
  assert.deepEqual(c.tools, []);
  c.aboutToDisappear();
});

const connectionView = { sections: [{ items: [
  { type: 'row', key: 'state', title: 'Cold' },
  { type: 'button', key: 'check', title: 'Check again', action: { id: 'refresh' } }
] }] };
const authorizedView = { sections: [{ items: [{ type: 'row', title: 'Authorized' }] }] };

test('a desktop authorization completed while hidden causes one passive read on resume and no second prompt', async (t) => {
  const reply = Promise.withResolvers(), writes = [], reads = [];
  const client = owner(async (...args) => { writes.push(args); return reply.promise; }, async (_path, _verb, raw) => {
    const body = JSON.parse(raw); reads.push(body);
    assert.equal(body.action, undefined);
    return JSON.stringify({ view: authorizedView });
  });
  const model = new ExtensionUIModel(); t.after(() => model.dispose());
  model.bind(client, 'onepassword', 'connection', {}, connectionView);
  const action = model.performAction('check', 'refresh');
  model.setVisible(false);
  reply.resolve({ view: authorizedView });
  await action;
  assert.equal(reads.length, 0);
  assert.equal(model.phase, 'suspended');
  model.setVisible(true); await tick();
  assert.equal(writes.length, 1); assert.equal(reads.length, 1);
  assert.equal(model.phase, 'ready'); assert.equal(model.error, '');
  assert.deepEqual(model.view.sections, authorizedView.sections);
  assert.ok(model.canInteract());
});

test('a late manager A authorization receipt cannot release manager B while B waits for its own receipt', async (t) => {
  const a = Promise.withResolvers(), b = Promise.withResolvers();
  const ca = owner(() => a.promise), cb = owner(() => b.promise); cb.profile.manager = 'second';
  const model = new ExtensionUIModel(); t.after(() => model.dispose());
  model.bind(ca, 'onepassword', 'connection', {}, connectionView);
  const first = model.performAction('check', 'refresh');
  model.bind(cb, 'onepassword', 'connection', {}, connectionView);
  const second = model.performAction('check', 'refresh');
  assert.ok(model.busy);
  a.resolve({ view: { sections: [{ items: [{ type: 'text', text: 'First computer' }] }] } }); await first;
  assert.ok(model.busy); assert.equal(model.canInteract(), false);
  assert.deepEqual(model.view.sections, connectionView.sections);
  b.resolve({ view: authorizedView }); await second;
  assert.equal(model.busy, false); assert.ok(model.canInteract());
  assert.deepEqual(model.view.sections, authorizedView.sections);
});

test('each of the five desktop authorization outcomes is presented using its returned localized SDUI', async () => {
  for (const [state, guidance] of [
    ['absent', 'Install the CLI'], ['cold', 'Check the connection'], ['awaiting_approval', 'Approve on the computer'],
    ['authorized', 'Connected'], ['locked', 'Unlock on the computer']
  ]) {
    const view = { sections: [{ items: [{ type: 'row', title: state }, { type: 'text', text: guidance }] }] };
    const model = new ExtensionUIModel();
    try {
      model.bind(owner(async () => ({ view })), 'onepassword', 'connection', {}, connectionView);
      await model.performAction('check', 'refresh');
      assert.deepEqual(model.view.sections, view.sections);
      assert.equal(model.notice, '');
      assert.ok(model.canInteract());
    } finally { model.dispose(); }
  }
});

test('the real 1Password Connection action keeps the server-rendered guidance and its desktop deadline', async (t) => {
  for (const [extension, ui, action, limit] of [
    ['onepassword', 'connection', 'refresh', 40000], ['other', 'connection', 'refresh', undefined],
    ['onepassword', 'main', 'refresh', undefined], ['onepassword', 'connection', 'other', undefined]
  ]) {
    const view = { sections: [{ items: [{ type: 'button', key: 'check', title: 'Check again', action: { id: action } }] }] };
    const reply = { sections: [{ items: [{ type: 'row', title: 'Awaiting approval' }, { type: 'text', text: 'Approve on the computer' }] }] };
    const calls = [], model = new ExtensionUIModel();
    t.after(() => model.dispose());
    model.bind(owner(async (...args) => { calls.push(args); return { view: reply }; }), extension, ui, {}, view);
    assert.equal(calls.length, 0);
    await model.performAction('check', action);
    assert.equal(calls.length, 1);
    assert.equal(calls[0][2].action, action);
    assert.equal(calls[0][10], limit);
    assert.deepEqual(model.view.sections, reply.sections);
  }
});

test('store confirmation uses the server’s vault and item label and declines incomplete or future destinations', () => {
  const field = { name: 'User', provider: 'onepassword', provider_name: '1Password', title: 'Edit › Vault A (v) › Entry (i)' };
  for (const store_operation of ['create', 'edit']) {
    const card = parseSecretHandoffRequest({ store_operation, variables: [{ ...field, value: 'must not appear' }] });
    assert.equal(card.storeTargetReady, true);
    assert.equal(card.variables[0].item, '1Password › ' + field.title);
    assert.ok(!JSON.stringify(card).includes('must not appear'));
  }
  for (const input of [
    { store_operation: 'edit', variables: [field, {}] },
    { store_operation: 'create', variables: [{ ...field, title: '' }] },
    { store_operation: 'future', variables: [field] }
  ]) {
    const card = parseSecretHandoffRequest(input);
    assert.equal(card.isStore, true);
    assert.equal(card.storeTargetReady, false);
  }
});

test('active-model tiers include ultrafast and optional catalog tiers, in advertised order only', () => {
  const options = speed.speedOptionsForSession({ service_tiers: [
    'default', { id: 'ultrafast', name: 'Ultrafast' }, 'priority', { id: 'flex', name: 'Flex' }, 'default'
  ] });
  assert.deepEqual(options.map(option => option.id), ['default', 'ultrafast', 'priority', 'flex']);
  assert.deepEqual(speed.speedOptionsForSession({ service_tiers: ['default'] }).map(option => option.id), ['default']);
});

test('session controls recheck the active model and its advertised speeds before sending a lone service tier', async () => {
  const controls = new Controls(), row = new ResourceRow('s', 'Session', 'session'), sent = [];
  row.session = 's'; row.machine = 'm'; row.manager = 'manager';
  row.raw = JSON.stringify({ model: 'first', service_tier: 'default', service_tiers: ['default','priority', { id: 'ultrafast', name: 'Ultrafast' }] });
  controls.row = row;
  controls.model = owner(async (...args) => { sent.push(args); });
  controls.model.sessions = [row];
  controls.aboutToAppear();
  await controls.changeSpeed('invalid');
  assert.equal(sent.length, 0);
  await controls.changeSpeed('ultrafast');
  assert.deepEqual(sent[0].slice(0, 3), ['/api/v1/sessions/m/s/modes', 'POST', { service_tier: 'ultrafast' }]);
  row.raw = JSON.stringify({ model: 'new', service_tiers: ['default'] });
  assert.equal(sent[0][4](), false);
  await controls.changeSpeed('ultrafast');
  assert.equal(sent.length, 1);
  controls.aboutToDisappear();
});

test('create and its mutation receipt share a bare UUID; ended links and zero dates match current client contracts', () => {
  const op = randomUUID();
  assert.equal(tasks.buildCoreTaskCreateRequest('Task', '', 'mgr', op).headers['X-Persona-Op-Id'], op);
  const create = source('components/CoreTasksView.ets').split('private async createNewTask()')[1].split('private async')[0];
  assert.match(create, /const opId = util\.generateRandomUUID\(\)/);
  assert.match(create, /buildCoreTaskCreateRequest\([^\n]+, opId\)/);
  assert.match(create, /repo\(\)\.call\(req\.path, req\.method, req\.body \|\| \{\}, opId,/);
  for (const [link, done, state, history] of [
    [{ released_at: 'yesterday' }, false, 'working', true], [{ dismissed_at: 'today' }, false, 'working', true],
    [{}, false, 'offline', true], [{}, true, '', true], [{}, false, '', false],
    [{}, false, 'done', false], [{}, true, 'done', true], [{}, true, 'needs_you', false]
  ]) assert.equal(tasks.coreTaskLinkInHistory(link, done, state), history);
  assert.equal(time.isMeaningfulTime('2019-12-31T23:59:59Z'), false);
  assert.equal(time.isMeaningfulTime('2020-01-02T00:00:00Z'), true);
  assert.match(source('components/SessionTools.ets'), /private gitDate[\s\S]*?isMeaningfulTime\(value\)/);
});

test('production routes mount the controls, resource keys agree and the tracking row links the implementation', () => {
  for (const [file, pattern] of [
    ['PhoneTodoDetailForm', /AgentCommunicationScopesCard\([\s\S]*?todoId: this\.workspace\.selected\.id/],
    ['CoreTasksView', /AgentCommunicationScopesCard\([\s\S]*?todoId: d\.task\.id/],
    ['PhoneSessionHeading', /@Builder contents\(\)[\s\S]*?AgentCommunicationScopesCard\([\s\S]*?sessionId: this\.model\.selected\.session/],
    ['AgentListPage', /bindSheet\(\$\$this\.accessOpen, this\.sessionAccessSheet\(\)/],
    ['SessionTools', /AgentCommunicationScopesCard\([\s\S]*?sessionId: this\.row\.session/],
    ['SettingsV2Subpages', /DiscoveredLaunchersSection\(\{ model: this\.model/],
    ['PhoneAgentSettingsPage', /DiscoveredLaunchersSection\(\{ model: this\.model/]
  ]) assert.match(source('components/' + file + '.ets'), pattern);
  const keys = ['base','en_US','zh_CN','ja_JP'].map(locale =>
    JSON.parse(readFileSync(new URL('../resources/' + locale + '/element/wave44b_comms_discovery_1pw.json', ets), 'utf8')).string
      .map(entry => { assert.ok(entry.value.trim()); return entry.name; }).sort());
  for (const set of keys) assert.deepEqual(set, keys[0]);
  const block = readFileSync(new URL('../../spec/cross-client-tracking.yaml', import.meta.url), 'utf8')
    .split('  - id: agent-communication-grants\n')[1].split('\n  - id:')[0];
  assert.match(block, /harmony:\n\s+status: experiment/);
  assert.match(block, /PhoneSessionHeading\.ets/);
  assert.match(block, /wave44b-comms-discovery-1pw\.test\.mjs/);
});
