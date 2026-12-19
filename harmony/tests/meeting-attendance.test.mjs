import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { publicMutationError } from '../entry/src/main/ets/core/TransportPolicy.ts';

const root = new URL('../entry/src/main/', import.meta.url);
const source = file => readFileSync(new URL(file, root), 'utf8');
const id = 'a0000000-1111-4222-8333-000000000001';
const base = '/api/v1/recordings/' + id;
const next = () => new Promise(resolve => setImmediate(resolve));
const live = (rev = 4, attendance = 'listener', can_speak = true, state = 'ready') =>
  ({ attendance, can_speak, room: { state }, revs: { room: rev } });

test('the recording facts use one role row for both layouts, and release it off screen', () => {
  const page = source('ets/components/KnowledgeWorkspacePage.ets');
  const facts = page.slice(page.indexOf('@Builder recordingMetaSection()'), page.indexOf('@Builder minutesArtifactBadge('));
  // A second recording can be ready in the same render pass that clears the first one.
  assert.match(facts, /ForEach\(\[this.workspace.selected.key\(\)\]/);
  assert.match(facts, /MeetingAttendanceRow\(/);
  assert.match(facts, /recording:\s*this.workspace.selected/);
  assert.match(facts, /detail:\s*this.workspace.detail/);
  assert.match(facts, /visible:\s*this.visible/);
  const row = source('ets/components/MeetingAttendanceRow.ets');
  assert.match(row, /environment.foreground/);
  assert.match(row, /aboutToDisappear\(\)[^{]*\{[^}]*\.close\(\)/);
  assert.match(row, /accessibilityText/);
  assert.match(row, /\.enabled\(!this.attendance.busy\)/);
  assert.match(row, /knowledge.recording.attendance.error/);
});

test('only attendance PUT refusals expose a bounded public Hub explanation', () => {
  const path = base + '/attendance', body = JSON.stringify({error:'Meeting ended.'});
  assert.equal(publicMutationError('PUT', path, 409, body), 'Meeting ended.');
  assert.equal(publicMutationError('PUT', path, 403, body), 'Meeting ended.');
  assert.equal(publicMutationError('PUT', path, 409, JSON.stringify({error:'x'.repeat(650)})).length, 512);
  for (const [m,p,status] of [['GET',path,409],['PUT',path+'/extra',409],['PUT',path,500],['PUT',base+'/private',403]]) {
    assert.equal(publicMutationError(m,p,status,body), '');
  }
});

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (context.parentURL?.endsWith('/MeetingAttendance.ets') && specifier === './Wire') {
      return {url:new URL('./Wire.ets',context.parentURL).href, shortCircuit:true};
    }
    return nextResolve(specifier, context);
  },
  load(url, context, nextLoad) {
    if (!url.endsWith('.ets')) return nextLoad(url, context);
    const code = readFileSync(new URL(url),'utf8').replace(/@(ObservedV2|Trace)\s+/g,'');
    return {format:'module',source:stripTypeScriptTypes(code,{mode:'transform'}),shortCircuit:true};
  }
});
const {MeetingAttendance} = await import('../entry/src/main/ets/models/MeetingAttendance.ets');
const {ResourceRow} = await import('../entry/src/main/ets/models/Wire.ets');

function setup() {
  const store = new MeetingAttendance();
  const row = new ResourceRow(id, 'Planning', 'knowledge');
  row.path = 'recordings'; row.manager = 'home'; row.group = 'account';
  const detail = {kind:'recordings',id,meta:{kind:'meeting',device:'lark',attendance:'listener'}};
  const reads=[], writes=[], observers=new Set();
  const repo = {call(path,method='GET',body,op,admit) {
    const job={...Promise.withResolvers(),method,path,body,op,admit};
    (method==='GET'?reads:writes).push(job);
    return job.promise;
  }};
  const model = {
    profile:{id:'account',manager:'home'}, connected:true, demo:false, features:['meeting_attendance','meeting_conversation','meeting_live_view'],
    viewerRole:'full',generation:1, foreground:true, allowed:true, blocked:false, repository:repo,
    isAppInForeground(){return this.foreground}, isRecordingModuleAllowed(){return this.allowed},
    repo(){return this.repository}, scope(){return this.profile.id+'/'+this.profile.manager},
    connectionGeneration(){return this.generation},owns(gen,scope){return this.generation===gen&&this.scope()===scope},
    operationBlocked(path){assert.equal(path,base+'/attendance');return this.blocked},
    observeEvents(f){observers.add(f);return ()=>observers.delete(f)}
  };
  function sync(visible=true){store.sync(model,row,detail,visible)}
  function emit(changed=['room'],rev=5,recording_id=id,manager='home',type='meeting_live') {
    const payload=JSON.stringify({type,recording_id,manager,changed,revs:{room:rev}});
    for(const f of [...observers]) f(payload,type);
  }
  async function connected() {
    sync();assert.equal(store.role,'listener');assert.equal(store.switchable,false);
    assert.equal(reads.length,1);assert.equal(reads[0].path,base+'/live?parts=room');
    reads[0].resolve(live());await next();
    assert.equal(store.switchable,true);
  }
  return {store,model,row,detail,reads,writes,observers,sync,emit,connected};
}

test('a meeting conversation can read, switch and follow the room without the live transcript view', async () => {
  const {model, store, connected, reads, writes, emit} = setup();
  model.features = ['meeting_attendance', 'meeting_conversation'];
  await connected();
  const update = store.choose('participant');
  assert.equal(store.role, 'participant');
  assert.equal(writes.length, 1);
  assert.equal(writes[0].path, base + '/attendance');
  assert.deepEqual(writes[0].body, {attendance: 'participant'});
  assert.equal(writes[0].admit(), true);
  writes[0].resolve({attendance: 'participant', can_speak: true});
  await update;
  emit(['lines', 'topics'], 5);
  assert.equal(reads.length, 1);
  emit(['room'], 6);
  assert.equal(reads[1].path, base + '/live?parts=room');
  reads[1].resolve(live(6, 'listener', false));
  await next();
  assert.equal(store.role, 'listener');
  assert.equal(store.switchable, false);
  await store.choose('participant');
  assert.equal(writes.length, 1);
  store.close();
});

test('without a room the saved role is read-only, even with a mismatched live view flag', async () => {
  for (const features of [[], ['meeting_attendance'], ['meeting_live_view']]) {
    const {model, store, sync, reads, writes, observers} = setup();
    model.features = features;
    sync();
    await store.choose('participant');
    assert.equal(store.role, 'listener');
    assert.equal(store.switchable, false);
    assert.equal(reads.length + writes.length + observers.size, 0);
  }
});

test('losing meeting conversation support cancels admission and invalidates the pending reply', async () => {
  const {model, store, sync, connected, writes, observers} = setup();
  await connected();
  const pending = store.choose('participant');
  model.features = ['meeting_attendance', 'meeting_live_view'];
  assert.equal(writes[0].admit(), false);
  sync();
  writes[0].resolve({attendance: 'participant', can_speak: true});
  await pending;
  assert.equal(store.role, 'listener');
  assert.equal(store.switchable, false);
  assert.equal(observers.size, 0);
});

test('show the recorded role without network or controls when a meeting cannot switch',async()=>{
  for(const state of ['ended_at','trimmed_at','complete','transcribing','stopped_at','offline','read','answer_only','demo','unsupported','disabled','hidden','background','other manager','other account']){
    const {store,model,detail,reads,writes,sync,observers}=setup();
    const meta=detail.meta;meta.attendance='participant';
    if(state.endsWith('_at')) meta[state]='2026-12-01T00:00:00Z';
    if(state==='complete') meta.complete=true;
    if(state==='transcribing') meta.state=state;
    if(state==='offline') model.connected=false;
    if(['read','answer_only'].includes(state)) model.viewerRole=state;
    if(state==='demo') model.demo=true;
    if(state==='unsupported') model.features=[];
    if(state==='disabled') model.allowed=false;
    if(state==='background') model.foreground=false;
    if(state==='other manager') model.profile.manager='away';
    if(state==='other account') model.profile.id='away';
    sync(state!=='hidden');
    assert.equal(store.role,state.startsWith('other ')?'':'participant',state);
    assert.equal(store.switchable,false,state);
    await store.choose('listener');
    assert.equal(reads.length+writes.length+observers.size,0,state);
  }
});

test('ignore a phone, an imported note, mismatched or missing detail and unsupported roles',async()=>{
  for(const change of ['phone','note','different','empty','off']){
    const {store,sync,detail,reads}=setup();
    if(change==='phone') detail.meta.device='phone';
    if(change==='note') detail.meta.kind='note';
    if(change==='different') detail.id='another';
    if(change==='empty') detail.meta={};
    if(change==='off') detail.meta.attendance='off';
    sync();
    if(change==='off') {reads[0].resolve(live(3,'off',true));await next()}
    else assert.equal(reads.length,0);
    assert.equal(store.role,'');assert.equal(store.switchable,false);
  }
});

test('explicit speaking support, a valid role and a running room are required, even on older Hubs',async()=>{
  for(const answer of [live(3,'listener',false),live(3,'listener','true'),live(3,'participant',true,'ended'),
    live(3,'listener',true,'deleted'),{attendance:'participant'},{can_speak:true},{},new Error('no route')]){
    const {store,reads,writes,sync}=setup();sync();
    if(answer instanceof Error) reads[0].reject(answer);else reads[0].resolve(answer);
    await next();assert.equal(store.switchable,false);
    assert.equal(store.role,answer.attendance||'listener');
    await store.choose('participant');assert.equal(writes.length,0);
  }
});

test('the pick is immediate, puts just the role once, and adopts the confirmed capability',async()=>{
  const {store,connected,writes,reads,model,emit}=setup();await connected();
  await store.choose('listener');await store.choose('off');assert.equal(writes.length,0);
  model.blocked=true;await store.choose('participant');assert.equal(store.errorCode,'pending_action');
  model.blocked=false;emit();reads[1].resolve(live(5));await next();
  const done=store.choose('participant');
  assert.equal(store.role,'participant');assert.equal(store.busy,true);assert.equal(store.errorCode,'');
  await store.choose('listener');await store.choose('participant');assert.equal(writes.length,1);
  const job=writes[0];assert.equal(job.method,'PUT');assert.equal(job.path,base+'/attendance');
  assert.deepEqual(job.body,{attendance:'participant'});assert.equal(job.admit(),true);
  job.resolve({attendance:'participant',can_speak:false});await done;
  assert.equal(store.role,'participant');assert.equal(store.switchable,false);assert.equal(store.busy,false);
  assert.equal(reads.length,2);
});

test('refusals roll back the switch and show the public reason, never an arbitrary error body',async()=>{
  const {store,connected,writes}=setup();await connected();
  const attempt=store.choose('participant');
  writes[0].reject({userMessage:'Meeting ended.',status:409,rawBody:'hidden'});await attempt;
  assert.equal(store.role,'listener');assert.equal(store.busy,false);assert.equal(store.switchable,false);
  assert.equal(store.problem,'Meeting ended.');
  const retry=setup();await retry.connected();
  const failed=retry.store.choose('participant');
  retry.writes[0].reject({status:400,rawBody:'hidden'});await failed;
  assert.equal(retry.store.role,'listener');assert.equal(retry.store.problem,'');assert.equal(retry.store.errorCode,'failed');
  const changed=retry.store.choose('participant');assert.equal(retry.store.errorCode,'');
  retry.writes[1].resolve({attendance:'participant',can_speak:true});await changed;
  assert.equal(retry.store.role,'participant');
});

test('a missing confirmation is read back without a second write',async()=>{
  for(const unknown of [true,false]){
    const {store,connected,reads,writes}=setup();await connected();
    const pending=store.choose('participant');
    if(unknown) writes[0].reject({resultUnknown:true});else writes[0].resolve({});
    await pending;
    assert.equal(store.role,'listener');assert.equal(store.errorCode,'result_unknown');
    assert.equal(store.switchable,false);assert.equal(reads.length,2);
    reads[1].resolve(live(6,'participant'));await next();
    assert.equal(store.role,'participant');assert.equal(writes.length,1);
  }
});

test('read the newer room only, filter unrelated events, coalesce bursts and ignore older revisions',async()=>{
  const {store,connected,emit,reads,observers}=setup();await connected();
  emit(['asks']);emit(['room'],8,'else');emit(['room'],8,id,'else');emit(['room'],4);emit(['room'],3);
  assert.equal(reads.length,1);
  emit(['room'],5,id.toUpperCase());emit(['room'],6);emit(['room'],7);
  assert.equal(reads.length,2);reads[1].resolve(live(5,'participant'));await next();
  assert.equal(reads.length,3);assert.equal(store.role,'participant');
  reads[2].resolve(live(7,'listener'));await next();assert.equal(store.role,'listener');
  emit(['room'],null);assert.equal(reads.length,4);
  reads[3].resolve(live(6,'participant'));await next();assert.equal(store.role,'listener');
  emit(['room'],8);reads[4].resolve(live(8,'listener',true,'ended'));await next();
  assert.equal(store.switchable,false);emit(['room'],9);assert.equal(reads.length,5);
  store.close();assert.equal(observers.size,0);
});

test('an overtaken read never changes the choice, before or after the write completes',async()=>{
  for(const writeFirst of [true,false]){
    const {store,connected,emit,reads,writes}=setup();await connected();emit();
    const pending=store.choose('participant');emit(['room'],6);
    if(writeFirst){writes[0].resolve(live(6,'participant'));await pending;}
    reads[1].resolve(live(5,'listener'));await next();
    assert.equal(store.role,'participant');
    if(!writeFirst){assert.equal(reads.length,2);writes[0].resolve(live(6,'participant'));await pending;}
    assert.equal(reads.length,3);assert.equal(store.role,'participant');
    reads[2].resolve(live(6,'participant'));await next();
    assert.equal(store.role,'participant');assert.equal(store.switchable,true);assert.equal(writes.length,1);
  }
});

test('hello, reconnect and returning to the page reread the room without leaving observers behind',async()=>{
  const {store,model,sync,connected,emit,reads,observers,detail}=setup();await connected();
  sync();sync();assert.equal(reads.length,1);
  emit([],0,id,'home','hello');assert.equal(store.switchable,false);
  reads[1].resolve(live(6,'participant'));await next();
  detail.meta.attendance='listener';sync();assert.equal(store.role,'participant');
  model.connected=false;sync();assert.equal(observers.size,0);assert.equal(store.switchable,false);
  model.generation++;model.connected=true;sync();assert.equal(observers.size,1);
  reads[2].resolve(live(7,'listener'));await next();
  sync(false);assert.equal(observers.size,0);
  sync();assert.equal(observers.size,1);
  model.foreground=false;sync();assert.equal(observers.size,0);
  reads[3].resolve(live(8,'participant'));await next();assert.equal(store.switchable,false);
  model.foreground=true;sync();assert.equal(reads.length,5);
  reads[4].resolve(live(9,'participant'));await next();
  assert.equal(store.role,'participant');assert.equal(store.switchable,true);
  detail.meta.complete=true;sync();assert.equal(store.switchable,false);assert.equal(observers.size,0);
  store.close();assert.equal(store.role,'');
});

test('a response for a previous recording, account, manager, connection or hidden page cannot touch the next one',async()=>{
  for(const mode of ['recording','account','manager','generation','repo','role','hidden','ended','dismissed']){
    const {store,model,row,detail,sync,connected,reads,writes,emit}=setup();
    await connected();emit();
    const save=store.choose('participant');
    if(mode==='recording') row.id=detail.id=id.slice(0,-1)+'2';
    if(mode==='account') model.profile.id=row.group='moved';
    if(mode==='manager') model.profile.manager=row.manager='away';
    if(mode==='generation') model.generation++;
    if(mode==='repo') model.repository={...model.repository};
    if(mode==='role') model.viewerRole='read';
    if(mode==='ended') detail.meta.ended_at='2026-03-02T03:00:00Z';
    if(mode==='dismissed') store.close();else sync(mode!=='hidden');
    assert.equal(writes[0].admit(),false,mode);
    const before=store.role;
    reads[1].resolve(live(8,'participant'));
    writes[0].reject({status:403,userMessage:'Old message'});await save;await next();
    assert.equal(store.problem,'',mode);assert.equal(store.role,before,mode);
    assert.equal(store.busy,false,mode);assert.equal(store.switchable,false,mode);
    if(reads.length===3){reads[2].resolve(live(1));await next();assert.equal(store.switchable,true,mode)}
    store.close();
  }
});

test('revalidate live admission at dispatch and accept only the returned role',async()=>{
  const {store,model,writes,connected}=setup();await connected();
  const attempt=store.choose('participant');assert.equal(writes[0].admit(),true);
  model.viewerRole='read';assert.equal(writes[0].admit(),false);
  model.viewerRole='full';model.connected=false;assert.equal(writes[0].admit(),false);
  model.connected=true;model.foreground=false;assert.equal(writes[0].admit(),false);
  model.foreground=true;model.profile.manager='different';assert.equal(writes[0].admit(),false);
  model.profile.manager='home';writes[0].resolve(live(5,'listener',false));await attempt;
  assert.equal(store.role,'listener');assert.equal(store.switchable,false);assert.equal(store.errorCode,'request_updated');
});

test('a same-revision echo after a successful switch cannot undo the confirmed role',async()=>{
  const {store,writes,connected,emit,reads}=setup();await connected();
  const pending=store.choose('participant');emit(['room'],5);
  writes[0].resolve({attendance:'participant',can_speak:true});await pending;
  reads[1].resolve(live(4,'listener'));await next();assert.equal(store.role,'participant');
  emit(['room'],6);reads[2].resolve(live(6,'listener'));await next();assert.equal(store.role,'listener');
});

test('all four locales show the current role and explain both modes and a failed switch',()=>{
  for(const lang of ['base','en_US','zh_CN','ja_JP']){
    const strings=JSON.parse(source('resources/'+lang+'/element/meeting_attendance.json')).string;
    const values=Object.fromEntries(strings.map(v=>[v.name,v.value]));
    assert.equal(Object.keys(values).length,6);
    for(const key of ['speak','participant','listener','participant_hint','listener_hint','switch_failed']){
      assert.ok(values['meeting_bot_'+key]?.trim());
    }
    assert.match(values.meeting_bot_switch_failed,/\{error\}/);
  }
});
