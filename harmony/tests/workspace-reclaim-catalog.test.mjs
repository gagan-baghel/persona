import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import test from 'node:test';
import { parseWorkspaceInventory, parseWorkspaceRemoval } from '../entry/src/main/ets/core/AgentWorktree.ts';

// Run the production panel lifecycle and confirmation; only its transport and ArkUI rendering are absent.
const source = readFileSync(new URL('../entry/src/main/ets/components/AgentRepositoryRows.ets', import.meta.url), 'utf8');
const panel = source.slice(source.indexOf('struct MachineWorkspaceReclaim'));
const methods = panel.slice(panel.indexOf('  aboutToAppear()'), panel.indexOf('  private retentionText()'))
  .replace(/^\s*@Monitor\([^\n]+\)\s*$/gm, '');
const makePanel = new Function('WorktreeActions', 'HttpFailure', 'tr', 'reclaimBlockerKey',
  'return ' + stripTypeScriptTypes(`class Panel {\n${methods}\n}`, {mode:'transform'}));
const machine = 'mac/one', kind = 'managed_worktree';
const target = {id:'storage-id', path:'/checkout/feature', kind, previewToken:'signed', eligible:true};
function dispatch(change, outcome) {
  const receipt=Promise.withResolvers(), requests=[], notifications=[];
  const owner={connected:true, epoch:7, scopeKey:'home/work', profile:{manager:'work'},
    scope(){return this.scopeKey;}, connectionGeneration(){return this.epoch;},
    owns(g,s){return g===this.epoch && s===this.scopeKey;}};
  const Panel=makePanel({async confirmWorkspaceReclaim(who,mid,item){
    requests.push(['confirm',who,mid,item]);
    return parseWorkspaceRemoval(await receipt.promise, mid,item.id,item.kind);
  }}, Error, key=>key, key=>key);
  const p=Object.assign(new Panel(), {owner, machine:{id:machine,key:()=>machine},expanded:true,busy:false,
    sequence:0,items:[target],preview:target,ownsPreview:()=>true,receipt:'',error:'',
    onReclaimed:(...args)=>notifications.push(args)});
  p.aboutToAppear(); p.load=async()=>{requests.push(['panel reload']);};
  const done=p.confirm(target);
  assert.equal(requests.length,1,'mutation already dispatched');
  // The filter-keyed ListItemGroup is disposed before the node answers.
  p.aboutToDisappear(); change(owner,p);
  receipt.resolve({machine_id:machine, items:[{resource_id:target.id,resource_kind:kind,...outcome}]});
  return done.then(()=>({owner,p,requests,notifications}));
}

test('filter unmount delivers a physical reclaim receipt once without delivering to, or reloading, the dismissed panel', async () => {
  for (const warning of ['', 'persistence_failed']) {
    const {owner,p,requests,notifications}=await dispatch(()=>{}, {removed:true,skip_reason:warning});
    assert.equal(notifications.length,1,'the original catalog still owns the confirmed operation');
    assert.deepEqual(notifications[0],[owner,machine,target.path]);
    assert.equal(p.receipt,''); assert.equal(p.error,''); assert.deepEqual(p.items,[]);
    assert.equal(requests.length,1,'no replay and no panel inventory read');
  }
});

test('detached confirmations from a disconnected, rebound or re-paired owner are not delivered', async () => {
  for (const change of [o=>{o.connected=false;},o=>{o.scopeKey='other/work';},o=>{o.epoch++;}]) {
    const {notifications,requests}=await dispatch(change,{removed:true});
    assert.deepEqual(notifications,[]); assert.equal(requests.length,1);
  }
});

test('a skipped, unknown or mismatched reclaim reply never invalidates the catalog', async () => {
  for (const result of [{removed:false,skip_reason:'worktree_dirty'}, {removed:false,skip_reason:'operation_unknown'},
    {removed:true,resource_id:'not-the-selection'}, {removed:'true'}]) {
    const {notifications,requests}=await dispatch(()=>{},result);
    assert.deepEqual(notifications,[]); assert.equal(requests.length,1);
  }
});

test('a parent-only inventory entry cannot authorize removing that parent as a managed checkout', () => {
  const row={resource_id:'id',resource_kind:kind,workspace_path:'/container',can_reclaim:true,preview_token:'signed'};
  const parse=fields=>parseWorkspaceInventory({machine_id:machine,managed_worktrees:[{...row,...fields}]},machine).items[0];
  assert.equal(parse({}).eligible,false);
  assert.equal(parse({path:'/container/one'}).path,'/container/one');
  assert.equal(parse({resource_kind:'empty_workspace'}).eligible,true,'the container itself is the selected empty workspace');
});
