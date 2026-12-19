import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import test from 'node:test';
import { resolveArkTSImport } from './support/arkts-import.mjs';

const stubs = new Map([
  ['@kit.ArkTS', 'export const util = {generateRandomUUID: () => "example"};'],
  ['./HubRepository', 'export const segment = encodeURIComponent;']
]);
registerHooks({
  resolve(name, context, next) {
    if (stubs.has(name)) return {url: 'data:text/javascript,' + encodeURIComponent(stubs.get(name)), shortCircuit: true};
    if (context.parentURL?.endsWith('.ets') && name.startsWith('.')) return resolveArkTSImport(name, context.parentURL);
    return next(name, context);
  },
  load(url, context, next) {
    if (!url.endsWith('.ets')) return next(url, context);
    const text = readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*|@Trace\s+/g, '');
    return {source: stripTypeScriptTypes(text), format: 'module', shortCircuit: true};
  }
});
const {AssistantModelSwitchController} = await import('../entry/src/main/ets/models/AssistantModelSwitch.ets');
const {ResourceRow} = await import('../entry/src/main/ets/models/Wire.ets');
const ui = readFileSync(new URL('../entry/src/main/ets/components/AssistantModelSheet.ets', import.meta.url), 'utf8');
const tick = () => new Promise(resolve => setImmediate(resolve));
function row(id = 'chat', machine = 'box', manager = 'owner') {
  const r = new ResourceRow(id, 'Example', 'conversation');
  Object.assign(r, {session: id, machine, manager, raw: JSON.stringify({launcher: 'claude', requested_model: 'm-1', model: 'gateway/m-2'})});
  return r;
}
function setup() {
  const controller = new AssistantModelSwitchController();
  const requests = [];
  const repo = {label: 'Atlas', fail: '', pause: undefined, writes: 0,
    async call(path, verb = 'GET') {
      requests.push({path, verb});
      if (verb !== 'GET') {
        this.writes++;
        if (this.write) return this.write.promise;
        throw {status: 409, code: 'busy'};
      }
      const models = path.includes('/models?');
      if (path.includes('/segments')) return {enabled: false, epoch: 1};
      const label = this.label;
      const kind = models ? 'models' : 'launchers';
      if (this.pause?.kind === kind) await this.pause.promise;
      if (this.fail === kind) throw {status: 503, code: 'offline'};
      if (models) return {models: Array.from({length: 60}, (_, i) => ({
        id: 'm-' + (i + 1), name: label + ' ' + (i + 1), aliases: ['alias-' + i], efforts: ['low', 'high']
      }))};
      return {launchers: [{name: 'claude', display_name: 'Example', agent: 'claude', source: 'builtin'}]};
    }};
  const client = {connected: true, demo: false, mainId: 'chat', mainMachineId: 'box', sidebarConfig: '{}',
    features: [], gen: 1, account: 'owner', scope() {return this.account;}, connectionGeneration() {return this.gen;},
    repo: () => repo, refresh: async () => {}};
  return {controller, client, repo, requests};
}

test('same-chat live updates after a refused pick do not reload the catalog or erase the error', async () => {
  const {controller: c, client, repo, requests} = setup();
  await c.load(client, row());
  await c.putModelPick(client, row(), 'claude', 'm-8');
  const error = c.error, count = requests.length;
  assert.ok(error);
  for (let n = 0; n < 8; n++) await c.load(client, row());
  assert.equal(requests.length, count);
  assert.equal(c.error, error);
  assert.equal(repo.writes, 1);
});

test('duplicate pushes during initial load and after an initial error wait for explicit retry', async () => {
  const {controller: c, client, repo, requests} = setup();
  const gate = repo.pause = {kind: 'launchers', ...Promise.withResolvers()};
  repo.fail = 'launchers';
  const loading = c.load(client, row());
  const duplicates = [c.load(client, row()), c.load(client, row())];
  assert.equal(c.loading, true);
  gate.resolve();
  await Promise.all([loading, ...duplicates]);
  await c.load(client, row());
  assert.equal(requests.length, 2);
  assert.ok(c.error);
  repo.fail = '';
  await c.load(client, row(), true);
  assert.equal(c.visibleModels.length, 60);
  assert.equal(c.error, '');
  assert.ok(requests.at(-1).path.endsWith('&refresh=1'));
});

for (const failing of ['launchers', 'models']) {
  test('existing rows and effort choices survive a failed ' + failing + ' refresh and recover on retry', async () => {
    const {controller: c, client, requests, repo} = setup();
    await c.load(client, row());
    const rows = c.visibleModels;
    assert.equal(rows[29].name, 'Atlas 30');
    const gate = repo.pause = {kind: failing, ...Promise.withResolvers()};
    repo.fail = failing;
    const load = c.load(client, row(), true);
    await tick();
    assert.equal(c.visibleModels, rows);
    assert.equal(c.loading, true);
    assert.ok(!c.canPickFromCatalog());
    gate.resolve();
    await load;
    assert.equal(c.visibleModels, rows);
    assert.deepEqual(c.activeEffortsForSheet(), ['low', 'high']);
    assert.ok(c.error || c.modelsError);
    assert.ok(!c.canPickFromCatalog());
    const count = requests.length;
    await c.load(client, row());
    assert.equal(requests.length, count);
    repo.fail = '';
    repo.label = 'Updated';
    await c.load(client, row(), true);
    assert.equal(c.visibleModels[29].name, 'Updated 30');
    assert.equal(c.error || c.modelsError, '');
    assert.ok(c.canPickFromCatalog());
    assert.equal(repo.writes, 0);
  });
}

test('disconnect retains a read-only list and reconnect reads once per generation', async () => {
  const {controller: c, client, repo, requests} = setup();
  await c.load(client, row());
  const rows = c.visibleModels;
  client.connected = false;
  await c.load(client, row());
  assert.equal(c.visibleModels, rows);
  assert.ok(!c.canPickFromCatalog());
  const gate = repo.pause = {kind: 'models', ...Promise.withResolvers()};
  client.gen++;
  client.connected = true;
  const again = c.load(client, row());
  await tick();
  assert.equal(c.visibleModels, rows);
  const count = requests.length;
  const pushes = [c.load(client, row()), c.load(client, row())];
  gate.resolve();
  await Promise.all([again, ...pushes]);
  assert.equal(requests.length, count);
  assert.equal(requests.filter(r => r.path.includes('/models?')).length, 2);
  assert.ok(c.canPickFromCatalog());
});

test('a new chat, owner or machine clears stale choices before the first response, including offline', async () => {
  for (const dest of [row('second'), row('chat', 'other'), row('chat', 'box', 'other')]) {
    const {controller: c, client, repo} = setup();
    await c.load(client, row());
    c.confirmSwitchOpen = true;
    client.connected = false;
    await c.load(client, dest);
    assert.deepEqual(c.visibleModels, []);
    assert.deepEqual(c.launchers, []);
    assert.deepEqual(c.aliases, {});
    assert.equal(c.confirmSwitchOpen, false);
    client.connected = true;
    repo.label = 'Birch';
    await c.load(client, dest);
    assert.equal(c.visibleModels[29].name, 'Birch 30');
  }
});

test('a late read cannot replace the new chat or clear a newer in-flight request', async () => {
  const {controller: c, client, repo} = setup();
  const gate = repo.pause = {kind: 'models', ...Promise.withResolvers()};
  const old = c.load(client, row());
  await tick();
  repo.pause = undefined;
  repo.label = 'Birch';
  await c.load(client, row('second'));
  gate.resolve();
  await old;
  assert.equal(c.visibleModels[29].name, 'Birch 30');
  assert.equal(c.loading || c.modelsLoading, false);
});

test('a delayed model pick cannot overwrite a different conversation after a target change', async () => {
  const {controller: c, client, repo} = setup();
  await c.load(client, row());
  const gate = repo.write = Promise.withResolvers();
  const old = c.putModelPick(client, row(), 'claude', 'm-9');
  await c.load(client, row('second'));
  gate.resolve({model_pick: {launcher: 'claude', model: 'm-9'}});
  assert.equal(await old, false);
  assert.equal(c.effectiveSetup.model, 'm-1');
  assert.equal(c.saving, false);
});

test('the sheet observes connectivity and keeps a previously loaded catalog mounted', () => {
  assert.match(ui, /@Monitor\([^)]*'model.connected'/);
  assert.match(ui, /if \(\(this\.controller\.loading \|\| this\.controller\.modelsLoading\) && !this\.controller\.hasModelCatalog\)/);
  assert.match(ui, /this\.controller\.canPickFromCatalog\(\)/);
  assert.match(ui, /this\.controller\.modelsError/);
});

test('an old request finishing during a second model read leaves its loading flags intact', async () => {
  const {controller: c, client, repo} = setup();
  const initial = repo.pause = {kind: 'models', ...Promise.withResolvers()};
  const old = c.load(client, row());
  await tick();
  const second = repo.pause = {kind: 'models', ...Promise.withResolvers()};
  repo.label = 'New';
  const refresh = c.load(client, row(), true);
  await tick();
  initial.resolve();
  await old;
  assert.equal(c.loading && c.modelsLoading, true);
  assert.equal(c.visibleModels.length, 0);
  second.resolve();
  await refresh;
  assert.equal(c.visibleModels[0].name, 'New 1');
  assert.ok(c.canPickFromCatalog());
});

test('a failed or invalidated catalog cannot write, including before a replacement row arrives', async () => {
  for (const cause of ['generation', 'scope', 'disconnect', 'models', 'launchers']) {
    const {controller: c, client, repo} = setup();
    await c.load(client, row());
    if (cause === 'generation') client.gen++;
    else if (cause === 'scope') client.account = 'another';
    else if (cause === 'disconnect') client.connected = false;
    else {
      repo.fail = cause;
      await c.load(client, row(), true);
    }
    assert.equal(c.canPickFromCatalog(), false, cause);
    assert.equal(await c.chooseEffort(client, row(), 'high'), false);
    assert.equal(await c.putModelPick(client, row(), 'claude', 'm-7'), false);
    assert.equal(repo.writes, 0);
  }
});

test('a late launcher failure from a previous scope cannot post an error or keep the cache on reopen', async () => {
  const {controller: c, client, repo, requests} = setup();
  const gate = repo.pause = {kind: 'launchers', ...Promise.withResolvers()};
  repo.fail = 'launchers';
  const first = c.load(client, row());
  client.account = 'another';
  gate.resolve();
  await first;
  assert.equal(c.error, '');
  repo.fail = '';
  await c.load(client, row());
  const count = requests.length;
  assert.ok(c.canPickFromCatalog());
  c.dispose();
  assert.equal(c.hasModelCatalog, false);
  assert.equal(c.sameConversation(client, row()), false);
  repo.label = 'Reopened';
  await c.load(client, row());
  assert.ok(requests.length > count);
  assert.equal(c.visibleModels[0].name, 'Reopened 1');
});

test('a different launcher drops stale aliases and ignores the previous launcher response', async () => {
  const {controller: c, client, repo} = setup();
  await c.load(client, row());
  const gate = repo.pause = {kind: 'models', ...Promise.withResolvers()};
  const old = c.loadModelsForLauncher(client, row(), 'claude');
  repo.pause = undefined;
  repo.label = 'Other';
  const another = c.loadModelsForLauncher(client, row(), 'codex');
  assert.deepEqual(c.visibleModels, []);
  assert.deepEqual(c.aliases, {});
  assert.equal(c.hasModelCatalog, false);
  await another;
  gate.resolve();
  await old;
  assert.equal(c.inspectedLauncher, 'codex');
  assert.equal(c.visibleModels[0].name, 'Other 1');
  assert.equal(c.modelsLoading, false);
});

test('a disconnect during a switch keeps the original operation for manual retry only on this chat', async () => {
  const {controller: c, client, repo} = setup();
  await c.load(client, row());
  const gate = repo.write = Promise.withResolvers();
  c.pendingSwitchTargetLauncher = 'claude';
  const switching = c.submitSwitch(client, row());
  client.connected = false;
  await c.load(client, row());
  assert.ok(c.switchUncertain);
  assert.equal(c.switchPending, false);
  gate.resolve({phase: 'active'});
  assert.equal(await switching, false);
  client.connected = true;
  client.gen++;
  await c.load(client, row());
  assert.equal(c.switchUncertain, true);
  assert.equal(repo.writes, 1);
  await c.load(client, row('new'));
  assert.equal(c.switchUncertain, false);
  assert.equal(await c.submitSwitch(client, row('new'), true), false);
  assert.equal(repo.writes, 1);
});

test('a disconnected switch cannot be retried on a different computer after a failed status read', async () => {
  const {controller: c, client, repo} = setup();
  client.machineName = id => id;
  const call = repo.call.bind(repo);
  let missing = false;
  const attempts = [];
  repo.call = async (path, method, body, op) => {
    if (method === 'POST') attempts.push({machine: body.machine_id, op});
    if (missing && path.includes('/chat/segments?')) throw {status: 503};
    return call(path, method);
  };
  await c.load(client, row());
  c.setTargetMachine('first', client, row());
  await tick();
  await c.chooseModelOrStageSwitch(client, row(), 'claude', 'm-19');
  assert.equal(c.confirmSwitchOpen, true);
  const gate = repo.write = Promise.withResolvers();
  const first = c.submitSwitch(client, row());
  client.connected = false;
  await c.load(client, row());
  gate.reject({status: 403, resultUnknown: false});
  assert.equal(await first, false);
  client.connected = true;
  client.gen++;
  await c.load(client, row());
  assert.ok(c.canRetrySwitch());
  missing = true;
  c.setTargetMachine('second', client, row());
  await tick();
  await c.submitSwitch(client, row(), true);
  assert.deepEqual(attempts.map(x => x.machine), ['first']);
  assert.equal(c.switchUncertain, false);
  assert.equal(c.canRetrySwitch(), false);
  assert.equal(c.pendingSwitchTargetLauncher, '');
  assert.equal(c.pendingSwitchTargetModel, '');
});

test('an uncertain operation reported without the original payload permits status checks only', async () => {
  const {controller: c, client, repo, requests} = setup();
  const call = repo.call.bind(repo);
  let phase = 'in_doubt';
  repo.call = async (path, method) => path.includes('/chat/segments?')
    ? {enabled: true, epoch: 5, switch: {operation_id: 'other-operation', phase}}
    : call(path, method);
  await c.load(client, row());
  assert.ok(c.switchUncertain);
  await c.submitSwitch(client, row(), true);
  assert.equal(repo.writes, 0);
  assert.equal(c.canRetrySwitch(), false);
  phase = 'active';
  await c.load(client, row(), true);
  assert.equal(c.switchUncertain, false);
  assert.ok(requests.every(r => r.verb === 'GET'));
  assert.match(ui, /canRetrySwitch\(\) \? 'retry' : 'check_status'/);
});

test('the model sheet uses the requested id, carries compatible effort and sends no effort on an explicit reset', async () => {
  const {controller: c,client,repo}=setup();
  const current=row();
  current.raw=JSON.stringify({launcher:'claude',requested_model:'m-7',model:'route/m-8',effort:'high'});
  await c.load(client,current);
  assert.equal(c.selectedModelIdFor('claude'),'m-7');
  assert.deepEqual(c.effortChoices(),['','low','high']);
  const writes=[];
  repo.call=async (path, method, body)=>{
    assert.equal(path,'/api/v1/assistant/conversations/chat/model');
    assert.equal(method,'PUT');writes.push(body);return {model_pick:body};
  };
  assert.equal(await c.chooseModelOrStageSwitch(client,current,'claude','m-9'),true);
  assert.equal(writes[0].effort,'high');
  assert.equal(writes[0].model,'m-9');
  assert.equal(await c.chooseEffort(client,current,''),true);
  assert.equal(writes[1].model,'m-9');
  assert.equal('effort' in writes[1],false);
  assert.equal(c.currentEffortForSheet(),'');
  assert.equal(await c.chooseEffort(client,current,'high'),true);
  c.models.find(m=>m.id==='m-10').efforts=['low'];
  assert.equal(c.carriedEffort('m-10',current),'');
  assert.equal(await c.chooseModelOrStageSwitch(client,current,'claude','m-10'),true);
  assert.equal('effort' in writes[3],false);
  assert.equal(c.currentEffortForSheet(),'');
});

test('explicit launcher default wins over an echo, and auto has no selection of its own', async () => {
  const {controller:c,client}=setup();
  const current=row();
  current.raw=JSON.stringify({launcher:'claude',requested_model:'',model:'route/m-7',effort:'auto'});
  await c.load(client,current);
  assert.equal(c.selectedModelIdFor('claude'),'');
  assert.equal(c.currentEffortForSheet(),'');
  assert.equal(c.carriedEffort('m-3',current),'');
  assert.equal(c.selectedModelIdFor('other'),undefined);
});

test('same-chat external choice updates effort and the target of an effort-only write without reloading the catalog', async () => {
  const {controller:c,client,requests,repo}=setup();
  const original=row(), changed=row();
  original.raw=JSON.stringify({launcher:'claude',model_pick:{launcher:'claude',model:'m-1',effort:'high'}});
  changed.raw=JSON.stringify({launcher:'claude',model_pick:{launcher:'claude',model:'m-8',effort:'low'}});
  await c.load(client,original);
  const reads=requests.length;
  await c.load(client,changed);
  assert.equal(requests.length,reads);
  const sent=[];
  repo.call=async (path,method,body)=>{sent.push([method,body.model,body.effort]);return {model_pick:body};};
  const observed=[c.selectedModelIdFor('claude'),c.currentEffortForSheet()];
  assert.equal(await c.chooseEffort(client,changed,'high'),true);
  assert.deepEqual([observed,sent],[['m-8','low'],[['PUT','m-8','high']]]);
});

test('a late catalog response uses the latest requested model and effort, including a launcher default', async () => {
  const {controller:c,client,requests,repo}=setup();
  const gate=repo.pause={kind:'launchers',...Promise.withResolvers()};
  const loading=c.load(client,row());
  const current=row();
  current.raw=JSON.stringify({launcher:'claude',requested_model:'m-6',effort:'high'});
  await c.load(client,current);
  gate.resolve();
  await loading;
  assert.equal(c.selectedModelIdFor('claude'),'m-6');
  assert.equal(c.currentEffortForSheet(),'high');
  const count=requests.length;
  const latest=row();
  latest.raw=JSON.stringify({launcher:'claude',requested_model:'',effort:'auto'});
  await c.load(client,latest);
  assert.equal(c.selectedModelIdFor('claude'),'');
  assert.equal(c.currentEffortForSheet(),'');
  assert.equal(requests.length,count);
});

for (const operation of ['pick','clear']) {
  test('a newer same-chat selection cannot be replaced by a late '+operation+' receipt', async () => {
    const {controller:c,client,repo}=setup();
    const initial=row(), next=row();
    initial.raw=JSON.stringify({launcher:'claude',model_pick:{launcher:'claude',model:'m-1',effort:'low'}});
    next.raw=JSON.stringify({launcher:'claude',model_pick:{launcher:'claude',model:'m-7',effort:'high'}});
    await c.load(client,initial);
    const delayed=repo.write=Promise.withResolvers();
    const pending=operation==='pick' ? c.chooseModelOrStageSwitch(client,initial,'claude','m-2') : c.clearPick(client,initial);
    assert.equal(repo.writes,1);
    await c.load(client,next);
    delayed.resolve({model_pick:{launcher:'claude',model:'m-2',effort:'low'}});
    await pending;
    assert.equal(c.selectedModelIdFor('claude'),'m-7');
    assert.equal(c.currentEffortForSheet(),'high');
    assert.equal(c.saving,false);
    assert.equal(repo.writes,1);
  });
}

test('a newer pick while a write waits for its journal entry prevents the stale dispatch', async () => {
  const {controller:c,client,repo}=setup();
  const initial=row(), newer=row();
  newer.raw=JSON.stringify({launcher:'claude',model_pick:{launcher:'claude',model:'m-4',effort:'low'}});
  await c.load(client,initial);
  const journal=Promise.withResolvers();
  const sent=[];
  repo.call=async (_path, _verb, body, _id, admit)=>{
    await journal.promise;
    if (admit && !admit()) throw {code:'request_updated'};
    sent.push(body);
    return {model_pick:body};
  };
  const pending=c.chooseEffort(client,initial,'high');
  await c.load(client,newer);
  journal.resolve();
  assert.equal(await pending,false);
  assert.deepEqual(sent,[]);
  assert.equal(c.selectedModelIdFor('claude'),'m-4');
  assert.equal(c.currentEffortForSheet(),'low');
  assert.equal(c.error,'');
});

test('an unrelated roster update leaves the acknowledged pick and catalog intact', async () => {
  const {controller:c,client,repo,requests}=setup();
  const initial=row();
  await c.load(client,initial);
  const count=requests.length, list=c.visibleModels;
  repo.call=async (_path, _verb, body, _id, admit)=>{
    assert.equal(admit(),true);
    return {model_pick:body};
  };
  assert.equal(await c.chooseModelOrStageSwitch(client,initial,'claude','m-6','high'),true);
  const changed=row();
  changed.raw=JSON.stringify({...JSON.parse(changed.raw),unread:true});
  await c.load(client,changed);
  assert.equal(c.selectedModelIdFor('claude'),'m-6');
  assert.equal(c.currentEffortForSheet(),'high');
  assert.equal(c.visibleModels,list);
  assert.equal(requests.length,count);
});

test('a remote reset during refresh wins over the submitted effort', async () => {
  const {controller:c,client,repo}=setup();
  const initial=row();
  await c.load(client,initial);
  repo.call=async (_path,_verb,body)=>({model_pick:body});
  const reset=row();
  reset.raw=JSON.stringify({launcher:'claude',model_pick:{launcher:'claude',model:'m-5'}});
  client.refresh=()=>c.load(client,reset);
  await c.chooseEffort(client,initial,'high');
  assert.equal(c.selectedModelIdFor('claude'),'m-5');
  assert.equal(c.currentEffortForSheet(),'');
});

test('hiding changed files keeps the attribution on a finished work-only reply', async () => {
  const {ChatMessage} = await import('../entry/src/main/ets/models/Wire.ets');
  const {projectTranscriptRows} = await import('../entry/src/main/ets/core/Domain.ts');
  const {turnChangesFromWork} = await import('../entry/src/main/ets/core/WorkPresentation.ts');
  const {canShowTurnChangesCard} = await import('../entry/src/main/ets/core/TurnChanges.ts');
  const {replyLabel} = await import('../entry/src/main/ets/core/ReplyModels.ts');
  const sources = new Map();
  const rows = projectTranscriptRows([
    {id:'question',kind:'text',role:'user',seq:1,text:'Add a note'},
    {id:'write-note',kind:'tool_use',tool_name:'Write',tool_use_id:'call',role:'assistant',seq:2,
      model:'route/seed-lite',tool_input:{file_path:'notes.md',content:'Water'}},
    {id:'saved',kind:'tool_result',role:'user',seq:3,tool_use_id:'call',text:'ok'}
  ],false,[],'claude',undefined,undefined,undefined,true,sources);
  assert.deepEqual(rows.map(r=>r.kind),['input','work']);
  const msg = new ChatMessage(rows[1].id,'work');
  msg.ownerTarget='box:chat';
  msg.work=rows[1].work;
  msg.turnChanges=turnChangesFromWork(msg.work);
  msg.replySource=sources.get(msg.id);
  assert.equal(msg.turnChanges.files[0].path,'notes.md');
  assert.equal(msg.replySource.answered,'route/seed-lite');
  for (const args of [[true,false,'conversation',true],[false,false,'session',false],[true,true,'session',false]]) {
    assert.equal(canShowTurnChangesCard(...args,'','chat'),false);
    const copy=msg.withoutTurnChanges();
    assert.equal(copy.turnChanges,undefined);
    assert.equal(copy.work,msg.work);
    assert.equal(copy.ownerTarget,msg.ownerTarget);
    assert.equal(copy.replySource,msg.replySource);
    assert.equal(replyLabel(copy.replySource,{requested_model:'other'}).mismatch,true);
    assert.equal(msg.turnChanges.files.length,1);
  }
});

test('a concrete default model stays selectable by its exact ID beside the launcher default', async () => {
  const {controller:c,client,repo}=setup();
  const current=row(), real='gpt-6.2-sol';
  current.raw=JSON.stringify({launcher:'claude',requested_model:real,model:'proxy/echo'});
  const original=repo.call.bind(repo), sent=[];
  repo.call=async (path,method,body)=>{
    if (path.includes('/models?')) return {agent:'claude',models:[
      {id:'default',resolved:real,default:true,efforts:['low']},
      {id:real,default:true,efforts:['medium','high']}
    ]};
    if (method==='PUT') {sent.push(body); return {model_pick:body};}
    return original(path,method);
  };
  await c.load(client,current);
  assert.deepEqual(c.visibleModels.map(m=>[m.id,m.isDefault]),[['default',true],[real,false]]);
  assert.equal(c.selectedModelIdFor('claude'),real);
  assert.deepEqual(c.effortChoices(),['','medium','high']);
  const choose = item => c.chooseModelOrStageSwitch(client,current,'claude',item.isDefault ? '' : item.id);
  assert.equal(await choose(c.visibleModels[0]),true);
  assert.equal(c.selectedModelIdFor('claude'),'');
  assert.equal('model' in sent[0],false);
  assert.equal(await choose(c.visibleModels[1]),true);
  assert.equal(sent[1].model,real);
  assert.equal(c.selectedModelIdFor('claude'),real);
});

test('a locked launcher still shows its concrete model but accepts no model override', async () => {
  const {controller:c,client,repo}=setup();
  const current=row(), real='gpt-6.2-sol', sent=[];
  current.raw=JSON.stringify({launcher:'claude',requested_model:''});
  const original=repo.call.bind(repo);
  repo.call=async (path,method,body)=>{
    if (path.includes('/models?')) return {agent:'claude',locked:'fixed',models:[
      {id:real,default:true,efforts:['high']},{id:'not-allowed'}
    ]};
    if (method==='PUT') {sent.push(body);return {model_pick:body};}
    return original(path,method);
  };
  await c.load(client,current);
  assert.deepEqual(c.visibleModels.map(m=>[m.id,m.isDefault]),[[real,false]]);
  assert.equal(c.selectedModelIdFor('claude'),real);
  assert.equal(await c.chooseModelOrStageSwitch(client,current,'claude','not-allowed'),false);
  assert.equal(await c.chooseEffort(client,current,'high'),true);
  assert.equal(sent.length,1);
  assert.equal('model' in sent[0],false);
  assert.equal(sent[0].effort,'high');
});
