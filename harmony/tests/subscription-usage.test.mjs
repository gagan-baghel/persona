import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {registerHooks,stripTypeScriptTypes} from 'node:module';
import { resolveArkTSImport } from './support/arkts-import.mjs';
registerHooks({
  resolve(name,context,next){
    if(context.parentURL?.endsWith('.ets') && ['./ClientModel','../platform/HubTransport'].includes(name))return {url:'usage-test:'+name,shortCircuit:true};
    if (name.startsWith('.') && context.parentURL) return resolveArkTSImport(name, context.parentURL);
    return next(name,context);
  },
  load(url,context,next){
    if(url.startsWith('usage-test:'))return {shortCircuit:true,format:'module',source:'export class ClientModel{};export class HttpFailure extends Error{constructor(status){super();this.status=status;}}'};
    if(!url.endsWith('.ets'))return next(url,context);
    return {shortCircuit:true,format:'module',source:stripTypeScriptTypes(readFileSync(new URL(url),'utf8').replace(/@ObservedV2\s*|@Trace\s+/g,''))};
  }
});
const {MachineSubscriptionUsage,SubscriptionAccount,subscriptionGroups,usageTimelinePosition,usageProviderTitle}=await import('../entry/src/main/ets/models/MachineSubscriptionUsage.ets');
const {HttpFailure}=await import('usage-test:../platform/HubTransport');
const now=Date.parse('2026-11-23T12:00:00Z'), hour=3600000;
const win=(label,hours,extra={})=>({label,used_percent:50,window_minutes:0,resets_at:new Date(now+hours*hour).toISOString(),...extra});
const account=(name,provider,windows,extra={})=>new SubscriptionAccount({id:name,name,provider,sampled_at:new Date(now).toISOString(),windows,...extra},'hub');
test('provider and account order, model-specific windows, expired samples and stale pace match the Swift card rules',()=>{
  const later=account('A','claude',[win('Fable',10,{model:'Fable'}),win('7d',62),win('5h',2,{protect_percent:99})]);
  const first=account('Z','CLAUDE',[win('7d',30)]), noWeek=account('B','claude',[win('5h',2)]), codex=account('Pro','codex',[win('7d',50)]);
  const old=account('old','unused',[win('5h',3)],{sampled_at:new Date(now-73*hour).toISOString()});const expired=account('expired','unused',[win('5h',-1)]);
  const groups=subscriptionGroups([codex,later,old,noWeek,first,expired],now);
  assert.deepEqual(groups.map(g=>g.provider),['codex','claude']);assert.deepEqual(groups[1].accounts.map(a=>a.name),['Z','A','B']);
  assert.deepEqual(later.liveWindows(now).map(w=>w.label),['5h','7d','Fable']);const sample=later.liveWindows(now)[0];assert.equal(sample.protection,99);assert.equal(sample.pace(now,false),60);assert.ok(Number.isNaN(sample.pace(now,true)));
  assert.equal(usageTimelinePosition(24),.45);assert.equal(usageTimelinePosition(200),1);assert.equal(usageTimelinePosition(-1),0);assert.equal(usageProviderTitle('xai','Other'),'xAI');
});
const ticks=()=>new Promise(resolve=>setImmediate(resolve));
function create(id,response){let gen=1;let saved='';let reads=0;let calls=0;let blocked=false;const scope=()=>id+'/current';const o={profile:{id},connected:true,isAppInForeground:()=>!blocked,scope,connectionGeneration:()=>gen,owns:(g,s)=>gen===g&&s===scope(),repo:()=>({call:async path=>{assert.equal(path,'/api/v1/usage/windows');calls++;return response();}}),directoryOwners:()=>[o],loadView:async key=>{assert.equal(key,'usage.hiddenProviders');reads++;return saved;},saveView:async(key,body)=>{assert.equal(key,'usage.hiddenProviders');saved=body;},version:()=>{gen++;},foreground:value=>{blocked=!value},callCount:()=>calls,readCount:()=>reads,persisted:()=>saved};return o;}
test('cache is per connected hub, never crosses ownership, a 404 empties it, and the filter only writes a device preference',async()=>{
  let status=200;const sample={id:'id',provider:'codex',name:'Member',windows:[win('7d',24)]};const first=create('one',()=>{if(status!==200)throw new HttpFailure(status);return {accounts:[sample]};});const second=create('two',()=>({accounts:[sample]}));first.directoryOwners=()=>[first,second];const m=new MachineSubscriptionUsage();await m.refresh(first,true);await ticks();assert.equal(m.accounts.length,2);assert.notEqual(m.accounts[0].id,m.accounts[1].id);await m.refresh(first,false);assert.equal(first.callCount(),1);m.setShown(first,'codex',false);await ticks();assert.deepEqual(JSON.parse(first.persisted()),{hidden:['codex']});assert.equal(first.callCount(),1);status=503;await m.refresh(first,true);assert.equal(m.accounts.length,2);status=404;await m.refresh(first,true);assert.deepEqual(m.accounts.map(a=>a.id),[JSON.stringify(['two','id'])]);first.directoryOwners=()=>[first];await m.refresh(first,true);assert.deepEqual(m.accounts,[]);first.foreground(false);const count=first.callCount();await m.refresh(first,true);assert.equal(first.callCount(),count);
});
test('a late payload from a previous connection cannot repopulate the visible account list',async()=>{
  let finish;const owner=create('old',()=>new Promise(resolve=>{finish=resolve;}));const m=new MachineSubscriptionUsage();const loading=m.refresh(owner,true);await ticks();owner.version();finish({accounts:[{id:'lost',provider:'other',windows:[win('5h',1)]}]});await loading;assert.deepEqual(m.accounts,[]);
});

test('quota labels distinguish equal plans without changing identity, sort order, source or percentages', () => {
  const make = (id, label) => account('Codex Pro', 'codex', [win('5h', 2), win('7d', 48)],
    { id, plan: 'Pro', account_label: label, machines: ['Laptop'], extra: { future: true } });
  const first = make('one', ' Team North '), second = make('two', 'Studio');
  assert.deepEqual(subscriptionGroups([first, second], now)[0].accounts.map(a => a.accountLabel), ['Team North', 'Studio']);
  assert.deepEqual([first.title, second.title], ['Codex Pro', 'Codex Pro']);
  assert.equal(first.plan, '');
  assert.notEqual(first.id, second.id);
  assert.equal(first.id, make('one', 'Renamed').id);
  assert.deepEqual(first.machines, ['Laptop']);
  assert.deepEqual(first.liveWindows(now).map(w => w.percent), [50, 50]);
  assert.equal(first.planReset(300, now), now + 2 * hour);
});

test('quota labels are optional display text and never come from ids or private details', () => {
  for (const value of [undefined, null, {}, [], false, 7, ' ', 'x'.repeat(129), '界'.repeat(43), '\ud800']) {
    const a = account('Legacy seat', 'antigravity', [win('5h', 2)], {
      plan: 'Google AI Ultra', id: 'opaque', account_label: value, account_key: 'hidden', persona_account: { name: 'Private' }
    });
    assert.equal(a.accountLabel, '');
    assert.equal(a.title, 'Legacy seat');
    assert.equal(a.plan, 'Google AI Ultra');
  }
  const seat = label => account('Claude', 'anthropic', [], { plan: 'Max', account_label: label });
  assert.equal(seat('  Research\n Desk  ').accountLabel, 'Research Desk');
  assert.equal(seat('🌿'.repeat(32)).accountLabel, '🌿'.repeat(32));
  assert.equal(seat('Research').title, 'Claude Max');
  assert.equal(seat('Research').plan, '');
  const google = account('Google AI Ultra', 'antigravity', [], { plan: 'google ai ultra', account_label: 'Studio' });
  assert.equal(google.title, 'Google AI Ultra');
  assert.equal(google.plan, '');
});

test('refreshing just the label or dropping it invalidates the provider card, and an older read cannot put it back', async () => {
  const item = { id: 'one', provider: 'codex', name: 'Codex', windows: [win('5h', 2)] };
  const reply = label => ({ accounts: [{ ...item, account_label: label }] });
  let release;
  const delayed = new Promise(resolve => { release = resolve; });
  const queue = [reply('First'), delayed, reply('Second'), reply(undefined)];
  const owner = create('one', () => queue.shift()), source = new MachineSubscriptionUsage();
  const group = () => subscriptionGroups(source.accounts, now)[0];
  await source.refresh(owner, true);
  const oldKey = group().cardKey(), identity = group().accounts[0].id;
  const slow = source.refresh(owner, true);
  await source.refresh(owner, true);
  const newKey = group().cardKey();
  assert.notEqual(oldKey, newKey);
  release(reply('Late'));
  await slow;
  assert.equal(group().accounts[0].accountLabel, 'Second');
  assert.equal(group().accounts[0].id, identity);
  await source.refresh(owner, true);
  assert.notEqual(group().cardKey(), newKey);
  assert.equal(group().accounts[0].accountLabel, '');
  assert.equal(owner.callCount(), 4);
  assert.equal(owner.persisted(), '');
});

test('quota cards, reset timeline and window descriptions identify the same account, including a lone provider', () => {
  const src = readFileSync(new URL('../entry/src/main/ets/components/MachineSubscriptionCards.ets', import.meta.url), 'utf8');
  assert.match(src, /return showNameRow \|\| !!a\.accountLabel/);
  assert.match(src, /accessibilityText\(\[a\.title,\s*a\.accountLabel,\s*w\.label/);
  assert.match(src, /accessibilityText\(\[a\.title,\s*a\.accountLabel,\s*Number\.isFinite/);
  assert.ok((src.match(/QuotaAccountLabel\(\{ label: a\.accountLabel/g) || []).length >= 2);
  assert.equal((src.match(/=>g\.cardKey\(\)/g) || []).length, 2);
  assert.doesNotMatch(src, /\.id\([^\n]*accountLabel/);
});

const { ResourcesModel } = await import('../entry/src/main/ets/models/ResourcesModel.ets');
function quotaClient(records) {
  const owner = create('work', () => ({}));
  let calls = 0;
  owner.machines = [];
  owner.repo = () => ({ call: async path => {
    if (path === '/api/v1/metrics') return { machines: [] };
    if (path === '/api/v1/usage/hours?days=1') return { hours: [] };
    assert.equal(path, '/api/v1/usage/windows');
    calls++;
    const next = records.shift();
    if (next instanceof Error) throw next;
    return next;
  } });
  owner.requests = () => calls;
  return owner;
}
const quotaReply = label => ({ accounts: [
  { id: 'a', name: 'Codex Pro', provider: 'codex', account_label: label, windows: [{ label: '5h', used_percent: 91 }] },
  { id: 'b', name: 'Codex Pro', provider: 'codex', account_label: 'Home', windows: [{ label: '5h', used_percent: 21 }] }
] });

test('Resources reads the heading and rows together, even on explicit refresh and removal', async () => {
  const client = quotaClient([quotaReply('Work'), quotaReply('Studio'), quotaReply(undefined), new HttpFailure(503), new HttpFailure(404)]);
  const model = new ResourcesModel();
  await model.refresh(client);
  assert.equal(client.requests(), 1);
  assert.equal(model.tightestQuota.accountLabel, 'Work');
  assert.equal(model.subscriptions.accounts[0].accountLabel, 'Work');
  for (const label of ['Studio', '', '']) {
    await model.refreshQuotas(client);
    assert.equal(model.tightestQuota.accountLabel, label);
    assert.equal(model.subscriptions.accounts[0].accountLabel, label);
    assert.equal(model.tightestQuota.remainingPercent, 9);
  }
  await model.refreshQuotas(client);
  assert.equal(model.tightestQuota, null);
  assert.equal(model.subscriptions.accounts.length, 0);
  assert.equal(client.requests(), 5);
  assert.equal(model.quotaError, false);
});

test('a quota response cannot restore labels after another refresh or a scope reset', async () => {
  let finish, late;
  const client = quotaClient([new Promise(r => { finish = r; }), quotaReply('Current'), new Promise(r => { late = r; })]);
  const model = new ResourcesModel();
  const slow = model.refresh(client);
  await model.refreshQuotas(client);
  finish(quotaReply('Stale'));
  await slow;
  assert.equal(model.tightestQuota.accountLabel, 'Current');
  assert.equal(model.subscriptions.accounts[0].accountLabel, 'Current');
  const old = model.refreshQuotas(client);
  model.reset();
  late(quotaReply('Gone'));
  await old;
  assert.equal(model.tightestQuota, null);
  assert.deepEqual(model.subscriptions.accounts, []);
});

test('the foldable inspector shows labels below titles and clears them before loading a different profile', () => {
  const src = readFileSync(new URL('../entry/src/main/ets/components/FoldInspectorPanel.ets', import.meta.url), 'utf8');
  assert.match(src, /Text\(account\.title \|\| usageProviderTitle/);
  assert.match(src, /QuotaAccountLabel\(\{ label: account\.accountLabel/);
  const change = src.slice(src.indexOf('connectionStateChanged()'), src.indexOf('private activeOwner()'));
  assert.ok(change.indexOf('this.usageAccounts = []') < change.indexOf('this.refreshMachinesTelemetry()'));
  assert.doesNotMatch(change, /if \(!this\.model\.profile\.id\)\s*\{[^}]*this\.usageAccounts = \[\]/);
});

test('identical account ids on two Hubs keep the selected label, and a failed read never borrows another account', async () => {
  const first = quotaClient([new HttpFailure(503), quotaReply('First'), new HttpFailure(405)]);
  const second = quotaClient([quotaReply('Second'), quotaReply('Second')]);
  second.profile.id = 'other';
  const model = new ResourcesModel();
  await model.refresh(first);
  assert.equal(model.quotaError, true);
  assert.equal(model.tightestQuota, null);
  first.directoryOwners = () => [first, second];
  await model.refreshQuotas(first);
  assert.equal(model.quotaError, false);
  assert.equal(model.tightestQuota.accountLabel, 'First');
  assert.notEqual(model.subscriptions.accounts[0].id, model.subscriptions.accounts[2].id);
  await model.refreshQuotas(first);
  assert.equal(model.tightestQuota.accountLabel, 'Second');
  assert.equal(model.subscriptions.accounts.length, 2);
  assert.equal(first.requests(), 3);
  assert.equal(second.requests(), 2);
});

test('the quota grid spans two scaled reset lanes instead of stretching to the scroll viewport', () => {
  const src = readFileSync(new URL('../entry/src/main/ets/components/MachineSubscriptionCards.ets', import.meta.url), 'utf8');
  const timeline = src.slice(src.indexOf('struct SubscriptionTimeline'), src.indexOf('export struct MachineSubscriptionCards'));
  assert.match(timeline, /private laneHeight\(\): number[^}]+nativeEnvironment\.fontScale/);
  assert.match(timeline, /\.height\(this\.laneHeight\(\)\)/);
  assert.match(timeline, /\.height\(2 \* this\.laneHeight\(\)\)/);
  assert.doesNotMatch(timeline, /\.width\(h===0 \? 1\.5 : 0\.5\)\.height\('100%'\)/);
});
