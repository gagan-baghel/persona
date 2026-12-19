import test from 'node:test';
import assert from 'node:assert/strict';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { readFileSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import { helperPath as coreHelper } from './support/host-replay.mjs';
import { testFixture, waitForRequest } from './support/test-resources.mjs';

globalThis.agentWorkspaceCoreSort = (input) => {
  const result = spawnSync(coreHelper, [], {input: (() => {
    const payload = Buffer.from(input);
    const frame = Buffer.alloc(5);
    frame.writeUInt32LE(payload.length + 1, 0); frame[4] = 10;
    return Buffer.concat([frame, payload]);
  })(), encoding: 'buffer', timeout: 10000, maxBuffer: 32 * 1024 * 1024});
  if (result.error || result.status !== 0) throw new Error('real core helper failed');
  const size = result.stdout.readUInt32LE(0);
  if (size < 1 || result.stdout[4] !== 1) throw new Error('real core rejected the input');
  return result.stdout.subarray(5, 4 + size).toString('utf8');
};


registerHooks({
  resolve(specifier, context, next) {
    if (specifier === 'libpersona_core_ohos.so') return {url: 'agent-workspace-core:', shortCircuit: true};
    if (context.parentURL?.endsWith('/AgentWorkspace.ets') && specifier === './Wire')
      return { url: new URL('./Wire.ets', context.parentURL).href, shortCircuit: true };
    if (context.parentURL?.includes('/entry/src/main/ets/')) {
      const resolved = new URL(specifier, context.parentURL);
      if (['/SessionRelations','/Wire','/AgentActivityGroups','/AgentRepositoryPlace','/MachineDashboard','/InteractionDecision','/AgentViews','/AgentViewWire','/VoiceLintWire'].some(name=>resolved.pathname.endsWith(name))) resolved.pathname += '.ets';
      else if (!/\.[a-z]+$/i.test(resolved.pathname)) resolved.pathname += '.ts';
      return { url: resolved.href, shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url === 'agent-workspace-core:') return {format: 'module', shortCircuit: true,
      source: 'export default {coreProjectSort(input) { return globalThis.agentWorkspaceCoreSort(input); }};'};
    if (url.endsWith('.ets') || url.endsWith('/AgentListAdapter.ts') || url.endsWith('/AgentListProjection.ts')) {
      const source = readFileSync(new URL(url), 'utf8').replace(/@ObservedV2\s*/g, '').replace(/@Trace\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(source), shortCircuit: true };
    }
    return next(url, context);
  }
});

const { SessionArchive } = await import('../entry/src/main/ets/models/SessionArchive.ets');
const { AgentViewCore } = await import('../entry/src/main/ets/models/AgentViews.ets');
const { hostAgentViews } = await import('./agent-view-core.mjs');
AgentViewCore.fallback = hostAgentViews;
const { AgentWorkspace, coreRowId } = await import('../entry/src/main/ets/models/AgentWorkspace.ets');
const createAgentWorkspace = testFixture(AgentWorkspace, workspace => workspace.hide());
const { ResourceRow, Wire } = await import('../entry/src/main/ets/models/Wire.ets');

function agent(id, fields = {}) {
  const data = {
    session_id: id, machine_id: 'm1', manager: 'work', title: 'Agent ' + id, cwd: '/repo', repo_root: '/repo',
    pane_id: 'herdr:pane-' + id, worktree: '/repo', branch: 'main', status: 'working', state: 'working', updated_at: '2026-11-11T10:00:00Z',
    ...fields
  };
  return ResourceRow.from(data, 'session');
}

function machine(id = 'm1', trust = 'personal', manager = 'work') {
  return ResourceRow.from({ id, manager, name: 'Computer ' + id, online: true, trust }, 'machine');
}

function clone(value) { return JSON.parse(JSON.stringify(value)); }

function clientFixture(options = {}) {
  const state = {
    scope: 'hub:work', generation: 3, manager: 'work', calls: [], blocked: new Set(),
    prefs: {
      pins: { spaces: ['m1/keep-space'], sessions: ['m1/keep-session'] },
      mutes: { spaces: ['m1/space'], sessions: ['m1/keep-muted'], allowed: ['m1/allowed', 'keep/allowed'] }
    }, history: (options.history || []).map((row) => row instanceof ResourceRow ? JSON.parse(row.raw) : row), views: new Map(), request: undefined
  };
  const repo = {
    async call(path, method = 'GET', body = {}) {
      const call = { path, method, body: clone(body) };
      state.calls.push(call);
      if (state.request) {
        const result = await state.request(call, state);
        if (result !== undefined) return clone(result);
      }
      if (path === '/api/v1/pins' && method === 'GET') return clone(state.prefs.pins);
      if (path === '/api/v1/mutes' && method === 'GET') return clone(state.prefs.mutes);
      if (path === '/api/v1/pins' && method === 'PUT') { state.prefs.pins = clone(body); return clone(body); }
      if (path === '/api/v1/mutes' && method === 'PUT') { state.prefs.mutes = clone(body); return clone(body); }
      if (path.startsWith('/api/v1/sessions/archived')) return { sessions: state.history };
      return { ok: true };
    }
  };
  const client = {
    connected: true, demo: false, sessionsReady: true, archives: new SessionArchive(), profile: { manager: state.manager }, features: [],
    hideAgentIntroducedUnread: false,
    broadHideAgentIntroducedUnread: false,
    hasAnyQuietUnreadActive() { return this.hideAgentIntroducedUnread; },
    sessions: options.sessions || [agent('s1', {manager: state.manager})], machines: options.machines || [machine('m1', 'personal', state.manager)],
    selected: new ResourceRow(),
    repo() { return repo; },
    scope() { return state.scope; },
    connectionGeneration() { return state.generation; },
    owns(generation, scope) { return generation === state.generation && scope === state.scope; },
    target(row) { return JSON.stringify([this.scope(), row.kind, row.machine, row.id]); },
    machineName(id) { return this.machines.find((row) => row.id === id)?.title || id; },
    shortPath(path) { return path.replace(/\\/g, '/').split('/').filter(Boolean).slice(-2).join('/'); },
    operationBlocked(path) { return state.blocked.has(path); },
    async loadView(key) { return state.views.get(key === 'agent-hub-mode' ? key : state.scope + ':' + key) || ''; },
    async saveView(key, value) { state.views.set(key === 'agent-hub-mode' ? key : state.scope + ':' + key, value); },
    directoryOwners(){return[this];}, groupName(){return 'Hub';}, directoryOwnerFor(row){return row.manager===this.profile.manager ? this : undefined;}, async refreshDirectory(){},
    async refresh() {}
  };
  return { state, client, repo };
}

async function opened(options = {}) {
  const fixture = clientFixture(options), workspace = createAgentWorkspace();
  await workspace.open(fixture.client);
  return { ...fixture, workspace };
}

test('Needs You leaves out a waiting row whose every card its supervisor holds, through the core fallback',async()=>{
  const {AgentDecisionQueue}=await import('../entry/src/main/ets/models/AgentDecisionQueue.ets');
  const waiting=id=>agent(id,{state:'needs_you',status:'idle'});
  const {workspace,client,repo}=await opened({sessions:['bare','held','mixed','parent'].map(waiting)});
  const card=(id,session_id,kind,delegating,extras={})=>({id,session_id,machine_id:'m1',manager:'work',kind,delegating,...extras});
  let cards=[card('approval','held','permission',true),card('plan','mixed','plan',true),
    card('ask','mixed','question',true),card('branch','child','screen',true,{folded_under:'parent'})];
  repo.decisions=async()=>structuredClone(cards);
  const queue=new AgentDecisionQueue();
  async function refresh(){await queue.reload(client);workspace.updateSupervisorCards(client,queue);}
  const section=id=>workspace.groups.find(g=>g.id===id)?.rows.map(r=>r.id).sort();
  await refresh();
  // The older manager sends no view: the shared core decides it with the cards (D11). A card of a session the list
  // does not have decides nothing, so the parent still waits in its terminal.
  assert.deepEqual(section('state/needs'),['bare','mixed','parent']);
  assert.deepEqual(section('state/working'),['held']);
  assert.equal(workspace.filterCounts.needsYou,3);
  workspace.setQuickFilter('needsYou');
  assert.deepEqual(workspace.visibleRows().map(r=>r.id).sort(),['bare','mixed','parent']);
  workspace.setSearch('parent');
  assert.equal(workspace.filterCounts.needsYou,1);
  workspace.setSearch('');workspace.setQuickFilter('all');
  cards=cards.map(c=>({...c,delegating:false}));
  await refresh();
  assert.deepEqual(section('state/needs'),['bare','held','mixed','parent']);
  assert.equal(workspace.filterCounts.needsYou,4);
});

test('still-running roots keep their order on heartbeat while new work, priority changes and pins remain actionable', async () => {
  const event = (id, minute, phase = 'working') => agent(id, {updated_at:'2026-11-15T10:' + minute + ':00Z',
    view:{phase, reason:{kind:phase === 'working' ? 'turn' : 'terminal_dialog'}, rank:phase === 'working' ? 20 : 0}});
  const { workspace, client } = await opened({ sessions:[event('one','02'), event('two','01')] });
  const members = section => workspace.groups.find(group => group.id === section)?.rows.map(row => row.id) || [];
  assert.deepEqual(members('state/working'), ['one','two']);
  client.sessions = [event('new','07'), event('two','06'), event('one','02')]; workspace.update(client,false);
  assert.deepEqual(members('state/working'), ['one','two','new']);
  client.sessions = [event('one','09','needs_you'), event('new','08'), event('two','03')]; workspace.update(client,false);
  assert.deepEqual(members('state/needs'), ['one']);
  assert.deepEqual(members('state/working'), ['two','new']);
  client.sessions = [event('one','12'),event('new','11'),event('two','10')]; workspace.update(client,false);
  assert.deepEqual(members('state/working'), ['two','new','one']);
  await workspace.togglePin(client.sessions[0]);
  assert.deepEqual(members('pinned'), ['one']);
  assert.deepEqual(members('state/working'), ['two','new']);
  workspace.setGroupingMode('recent');
  assert.equal(workspace.groups.find(group => group.presentation === 'recent').rows[0].id, 'new');
});

test('Recent anchors running peers during heartbeats, keeps other chronological slots, and reseeds after explicit filters', async () => {
  const at = (id, minute, phase = 'working') => agent(id, {status: phase === 'done' ? 'done' : 'working',
    state: phase === 'done' ? 'unread' : 'working', updated_at:'2026-11-15T10:'+minute+':00Z',
    view:{ phase, reason:{kind:phase === 'working' ? 'turn' : 'unread'}, rank:phase === 'working' ? 20 : 30 }});
  const {workspace,client}=await opened({sessions:[at('one','31'),at('done','29','done'),at('two','27'),at('other','22','done')]});
  workspace.setGroupingMode('recent');
  const ids=()=>workspace.groups.find(group=>group.presentation==='recent').rows.map(row=>row.id);
  assert.deepEqual(ids(),['one','done','two','other']);
  // Native chronological slots are two, other, one, done, new. Only the surviving running peers exchange slots.
  client.sessions=[at('two','47'),at('other','44','done'),at('one','40'),at('done','36','done'),at('new','33')];
  workspace.update(client,false);
  assert.deepEqual(ids(),['one','other','two','done','new']);
  workspace.setQuickFilter('working');
  assert.deepEqual(ids(),['two','one','new']);
  workspace.setQuickFilter('all');
  assert.deepEqual(ids(),['two','other','one','done','new']);
  await workspace.togglePin(client.sessions[2]);
  assert.deepEqual(workspace.groups.find(group=>group.id==='pinned').rows.map(row=>row.id),['one']);
  assert.deepEqual(ids(),['two','other','done','new']);
});

test('unprioritized heartbeat cannot reorder working spaces or siblings inside an app project', async () => {
  const event = (id, space, minute) => agent(id,{space_id:'project-'+space,space_name:space,cwd:'/work/'+space,
    agent:'codex',agent_surface:'desktop',space_kind:'codex_app',updated_at:'2026-11-15T10:'+minute+':00Z'});
  const {workspace, client}=await opened({sessions:[event('one','Alpha','02'),event('two','Beta','01')]});
  for (const mode of ['space','app']) {
    client.sessions=[event('one','Alpha','02'),event('two','Beta','01')];workspace.update(client,false);
    workspace.setGroupingMode(mode);
    const groups=()=>workspace.groups.filter(group=>mode==='space' ? group.id!=='state/needs' : group.presentation==='app-project');
    const original=groups().map(group=>group.id);assert.equal(original.length,2);
    client.sessions=[event('two','Beta','08'),event('one','Alpha','02')];workspace.update(client,false);
    assert.deepEqual(groups().map(group=>group.id),original);
    if(mode==='app') {assert.equal(groups()[0].firstProject,true);assert.equal(groups()[1].lastProject,true);}
  }
});

test('warm list refresh reuses native sorting while previews, state changes and timed searches stay current', async (t) => {
  const now = Date.parse('2026-12-05T08:00:00Z');
  t.mock.timers.enable({ apis: ['Date'], now });
  const make = (last_text, state = 'working') => agent('same', { state, status: state, last_text,
    updated_at: new Date(now - 30 * 60_000).toISOString(), view: {phase: state, reason: {kind:state === 'needs_you' ? 'terminal_dialog' : 'turn'}, rank:state === 'needs_you' ? 10 : 30} });
  const { workspace, client } = await opened({sessions: [make('initial preview')]});
  const calls = [], original = globalThis.agentWorkspaceCoreSort;
  t.after(() => { globalThis.agentWorkspaceCoreSort = original; });
  globalThis.agentWorkspaceCoreSort = (wire) => { calls.push(JSON.parse(wire)); return original(wire); };
  t.mock.timers.tick(2000);
  workspace.update(client, false);
  assert.equal(calls.length, 0, 'a clock tick alone does not invalidate an ordinary roster');
  assert.ok(workspace.adapter.cacheStats().hits > 0, 'warm clock tick hits the native sort cache');
  const prevHits = workspace.adapter.cacheStats().hits;
  client.sessions = [make('new unique preview')];
  workspace.update(client, false);
  assert.equal(calls.length, 0, 'an unfiltered preview-only change can use the existing projection');
  assert.ok(workspace.adapter.cacheStats().hits > prevHits, 'preview-only change still hits sort cache');
  assert.equal(workspace.visibleRows()[0].readData().last_text, 'new unique preview');
  workspace.setSearch('unique');
  assert.ok(calls.some(input => input.sessions.some(row => row.last_text === 'new unique preview') && typeof input.settings.now === 'string'));
  assert.deepEqual(workspace.visibleRows().map(row => row.id), ['same']);
  workspace.setSearch('since:24h');
  assert.deepEqual(workspace.visibleRows().map(row => row.id), ['same']);
  t.mock.timers.tick(24 * 60 * 60_000);
  workspace.update(client, false);
  assert.deepEqual(workspace.visibleRows(), [], 'the core reevaluates the expiry with the current clock');
  workspace.setSearch('');
  client.sessions = [make('third preview', 'needs_you')];
  workspace.update(client, false);
  assert.deepEqual(workspace.groups.find(group => group.id === 'state/needs').rows.map(row => row.id), ['same']);
  assert.ok(calls.at(-1).sessions.every(row => !('last_text' in row)) && !('now' in calls.at(-1).settings),
    'unfiltered sort input omits volatile now and last_text');
});

test('the Agents list reads the manager\'s view over the frozen state and cards', async () => {
  const view = (phase, reason, rank, counted) => ({ phase, reason, rank, ...(counted ? { counted } : {}) });
  const sessions = [
    agent('held', { state: 'needs_you', view: view('working', { kind: 'turn' }, 30) }),
    agent('asks', { state: 'idle', view: view('done', { kind: 'asks', question: 'Tuesday?' }, 21) }),
    agent('failed', { state: 'unread', view: view('error', { kind: 'restart_interrupted', resumable: true }, 0) }),
    agent('dialog', { state: 'working', view: view('needs_you', { kind: 'terminal_dialog' }, 10, true) }),
    agent('muted', { state: 'needs_you', view: view('needs_you', { kind: 'cards', n: 1 }, 11) }),
  ];
  const { workspace } = await opened({ sessions });
  assert.deepEqual(workspace.groups.map((group) => [group.id, group.rows.map((row) => row.id)]), [
    ['state/error', ['failed']], ['state/needs', ['dialog', 'muted']], ['state/done', ['asks']], ['state/working', ['held']]
  ]);
  assert.equal(workspace.filterCounts.needsYou, 2);
});

test('the phone app and recent groupings read the native filtered inventory, retain history and use deterministic local folds', async () => {
  const when = n => `2026-01-01T00:00:${String(n).padStart(2,'0')}Z`;
  const sessions = [
    agent('z', {agent:'codex',agent_surface:'desktop',space_kind:'codex_app',space_id:'codex-project:/r/a',space_name:'Alpha',space_index:2,updated_at:when(8)}),
    agent('a', {agent:'codex',agent_surface:'desktop',space_kind:'codex_app',space_id:'codex-project:/r/b',space_name:'Beta',space_index:1,updated_at:when(4)}),
    agent('loose', {agent:'codex',agent_surface:'desktop',space_kind:'codex_app',space_id:'codex-project:/Users/u/Documents/Codex/2026-01-01/untitled',space_name:'untitled',updated_at:when(3)}),
    agent('old', {agent:'claude',agent_surface:'desktop',state:'offline',updated_at:when(1)}),
    agent('engine', {space_kind:'herdr-core',updated_at:when(5)}),
    agent('other', {updated_at:when(5)}),
    agent('keep-session',{agent:'codex',agent_surface:'desktop',updated_at:when(9)})
  ];
  const {workspace}=await opened({sessions});
  workspace.setGroupingMode('app');
  assert.deepEqual(workspace.groups.filter(g=>g.presentation==='app' || g.presentation==='app-parent').map(g=>g.id),
    ['app/desktop/claude code','app/desktop/codex','app/engine/herdr-core','app/other']);
  const codexProjects=()=>workspace.groups.filter(g=>g.parent==='app/desktop/codex').map(g=>[g.machineName,g.rows.map(x=>x.id)]);
  assert.deepEqual(codexProjects(),[['Beta',['a']],['Alpha',['z']],['',['loose']]]);
  workspace.toggleFold('app/desktop/codex'); assert.deepEqual(codexProjects(),[]);
  workspace.toggleFold('app/desktop/codex'); assert.equal(codexProjects().length,3);
  workspace.setGroupingMode('recent');
  assert.deepEqual(workspace.groups.find(g=>g.id==='recent').rows.map(x=>x.id),['z','engine','other','a','loose','old']);
  workspace.setSearch('Agent old');
  assert.deepEqual(workspace.unpinnedRows.map(x=>x.id),['old']);
  assert.deepEqual(workspace.groups.find(g=>g.id==='recent').rows.map(x=>x.id),['old']);
});

test('phone grouping preference survives temporarily unavailable tasks and the same choice is restored after lookup', async () => {
  const fixture=clientFixture(), workspace=createAgentWorkspace(undefined,'repo');
  await workspace.open(fixture.client);
  assert.equal(workspace.groupingMode,'repo');
  assert.deepEqual(workspace.groupingOptions(),['repo','space','state','machine','app','recent']);
  workspace.updateGroupingSupport(true,true); workspace.setGroupingMode('direction');
  workspace.updateGroupingSupport(true,false); assert.equal(workspace.groupingMode,'todo');
  workspace.updateGroupingSupport(false,false); assert.equal(workspace.groupingMode,'space');
  workspace.updateGroupingSupport(true,true); assert.equal(workspace.groupingMode,'direction');
  workspace.toggleGroupingFold('todo/unknown',true); assert.equal(workspace.groupingFolded('todo/unknown',true),false);
  workspace.toggleGroupingFold('todo/unknown',false); assert.equal(workspace.groupingFolded('todo/unknown',true),true);
});

test('machine and project groupings display the real pending rows above their outline only for an unfiltered or Needs You view', async () => {
  const {workspace}=await opened({sessions:[agent('pending',{state:'needs_you',status:'needs_you',space_name:'Weather'}),agent('running',{space_name:'Weather'})]});
  for(const mode of ['machine','space']){
    workspace.setGroupingMode(mode);
    assert.deepEqual(workspace.groups[0].rows.map(value=>value.id),['pending']);
    assert.equal(workspace.groups[0].id,'state/needs');
    workspace.setSearch('Weather');assert.ok(workspace.groups.every(group=>group.id!=='state/needs'));
    workspace.setSearch('');workspace.setQuickFilter('working');assert.ok(workspace.groups.every(group=>group.id!=='state/needs'));
    workspace.setQuickFilter('needsYou');assert.equal(workspace.groups[0].id,'state/needs');
    workspace.setQuickFilter('all');
  }
});

test('pins fetch the current document and preserve unrelated space and session keys', async () => {
  const { workspace, state, client } = await opened();
  const row = client.sessions[0];
  state.prefs.pins = { spaces: ['m1/space-a', 'm1/space-b'], sessions: ['m1/s1', 'm2/other'] };
  state.calls.length = 0;
  assert.equal(await workspace.togglePin(row), true);
  assert.deepEqual(state.calls.map((call) => [call.method, call.path]), [
    ['GET', '/api/v1/pins'], ['PUT', '/api/v1/pins']
  ]);
  assert.deepEqual(state.calls[1].body, { spaces: ['m1/space-a', 'm1/space-b'], sessions: ['m2/other'] });
});

test('unmuting an agent inherited from a muted space writes an allowed exception', async () => {
  const { workspace, state, client } = await opened();
  const row = client.sessions[0]; row.raw = JSON.stringify({ ...row.data(), space_name: 'space' });
  state.prefs.mutes = { spaces: ['m1/space', 'm2/keep'], sessions: ['m2/session'], allowed: ['m1/existing', 'keep/allowed'] };
  state.calls.length = 0;
  assert.equal(workspace.isMuted(row), true);
  assert.equal(await workspace.toggleMute(row), true);
  assert.deepEqual(state.calls.map((call) => [call.method, call.path]), [
    ['GET', '/api/v1/mutes'], ['PUT', '/api/v1/mutes']
  ]);
  assert.deepEqual(state.calls[1].body, {
    spaces: ['m1/space', 'm2/keep'], sessions: ['m2/session'], allowed: ['m1/existing', 'keep/allowed', 'm1/s1']
  });
  assert.equal(workspace.isMuted(row), false);
});

test('muting an agent opts it back into a mute beneath an allowed exception', async () => {
  const { workspace, state, client } = await opened();
  const row = client.sessions[0]; row.raw = JSON.stringify({ ...row.data(), space_name: 'space' });
  state.prefs.mutes = { spaces: ['m1/space', 'm2/keep'], sessions: ['m2/session'], allowed: ['m1/s1', 'keep/allowed'] };
  await workspace.refresh(client);
  state.calls.length = 0;
  assert.equal(workspace.isMuted(row), false);
  assert.equal(await workspace.toggleMute(row), true);
  assert.deepEqual(state.calls[1].body, {
    spaces: ['m1/space', 'm2/keep'], sessions: ['m2/session', 'm1/s1'], allowed: ['keep/allowed']
  });
  assert.equal(workspace.isMuted(row), true);
});

test('rename, close, delete, and seen use the existing routes and exact request bodies', async () => {
  const s1 = agent('s1');
  const done = agent('done', { state: 'unread', status: 'done' });
  const { workspace, state } = await opened({ sessions: [s1, done] });
  state.calls.length = 0;
  assert.equal(await workspace.rename(s1, 'Renamed', 'review'), true);
  assert.equal(await workspace.close(s1), true);
  assert.equal(await workspace.delete(done), true);
  assert.equal(await workspace.markSeen(done), true);
  assert.deepEqual(state.calls.filter((call) => call.path.includes('/sessions/')).map((call) => [call.method, call.path, call.body]), [
    ['POST', '/api/v1/sessions/m1/s1/rename', { title: 'Renamed', tab_name: 'review' }],
    ['POST', '/api/v1/sessions/m1/s1/close', {}],
    ['DELETE', '/api/v1/sessions/m1/done', {}],
    ['POST', '/api/v1/sessions/m1/done/seen', { manual: true, observed_at: '2026-11-11T10:00:00Z' }]
  ]);
});

test('a Just finished row uses the existing seen route and leaves its section immediately', async () => {
  const finished = agent('finished', {
    state: 'idle', status: 'done', work: { phase: 'done', just_finished: true }
  });
  const { workspace, state } = await opened({ sessions: [finished] });
  assert.deepEqual(workspace.groups.map((group) => group.id), ['state/done']);
  assert.equal(workspace.canMarkSeen(finished), true);
  state.calls.length = 0;

  assert.equal(await workspace.markSeen(finished), true);
  assert.deepEqual(state.calls.map((call) => [call.method, call.path]), [
    ['POST', '/api/v1/sessions/m1/finished/seen']
  ]);
  assert.equal(finished.data().work.just_finished, true, 'the caller keeps its immutable row');
  const current = workspace.latestSourceRows.find((row) => row.id === 'finished');
  assert.equal(current.data().work.just_finished, false);
  assert.equal(workspace.canMarkSeen(current), false);
  assert.equal(workspace.groups.some((group) => group.id === 'state/done'), false);
  assert.equal(workspace.visibleRows().some((row) => row.id === 'finished'), false);
});

test('every five-phase section has a native label in every resource set', () => {
  const source = readFileSync(new URL('../entry/src/main/ets/components/AgentListPage.ets', import.meta.url), 'utf8');
  const expected = {
    'state/needs': ['needs_you'], 'state/error': ['agent_group_error', 'Errors', 'Errors', '出错', 'エラー'],
    'state/working': ['working'], 'state/done': ['agent_group_done', 'Done', 'Done', '已完成', '完了'], 'state/idle': ['agent_group_idle'],
  };
  for (const [group, [key, ...values]] of Object.entries(expected)) {
    assert.ok(source.includes(`'${group}': '${key}'`), group);
    ['base', 'en_US', 'zh_CN', 'ja_JP'].forEach((locale, index) => {
      const resources = JSON.parse(readFileSync(new URL(`../entry/src/main/resources/${locale}/element/string.json`, import.meta.url), 'utf8'));
      const value = resources.string.find((entry) => entry.name === key)?.value;
      assert.ok(value, `${locale} ${key}`);
      if (values.length) assert.equal(value, values[index], `${locale} ${key}`);
    });
  }
});

test('history loads only when the hub advertises the archive capability and honors machine selection', async () => {
  const archived = agent('archive-1', { archived: true, state: 'offline', status: 'offline' });
  const { workspace, state, client } = await opened({ history: [archived] });
  client.features = ['agent_session_archives'];
  state.calls.length = 0;
  await workspace.setMachineFilter('m1');
  await workspace.setHistory(true);
  assert.ok(state.calls.some((call) => call.method === 'GET' && call.path === '/api/v1/sessions/archived?machine_id=m1&manager=work'));
  workspace.toggleFold('state/idle');
  assert.deepEqual(workspace.groups.flatMap((group) => group.rows).map((row) => row.id), ['archive-1'], 'archived offline snapshots remain readable history');
});

test('the iOS state list shows friendly identity and state while retaining complete inspection metadata', async () => {
  const row = agent('s1', { cwd: '/work/persona', repo_root: '/work/persona', worktree: '/work/persona', last_text: 'Checking the build' });
  const { workspace } = await opened({ sessions: [row], machines: [machine('m1')] });
  assert.equal(workspace.groupingMode, 'state');
  assert.deepEqual(workspace.groups.map((group) => group.id), ['state/working']);
  assert.equal(workspace.groups[0].showMachine, false);
  assert.equal(workspace.groups[0].showRepository, false);
  assert.equal(workspace.groups[0].showWorktree, false);
  assert.deepEqual(workspace.rowMetadata(row), ['Hub · work', 'Computer m1', 'work/persona', 'working', 'Checking the build']);
  assert.deepEqual(workspace.listMetadata(row), ['Hub', 'Computer m1', 'working', 'Checking the build']);
});

test('iOS state, machine and space groupings share core visibility and release reading freeze', async () => {
  const first = agent('s1', { repo_root: '/work/persona', worktree: '/work/persona' });
  const second = agent('s2', { repo_root: '/work/persona', worktree: '/work/persona/feature', branch: 'feature' });
  const third = agent('s3', { machine_id: 'm2', repo_root: '/other/repo', cwd: '/other/repo', worktree: '/other/repo' });
  const { workspace, client } = await opened({ sessions: [first, second, third], machines: [machine('m1'), machine('m2')] });
  assert.equal(workspace.visibleRows().length, 3);
  assert.deepEqual(workspace.groups.map((group) => group.id), ['state/working']);
  workspace.setGroupingMode('machine');
  assert.deepEqual(workspace.groups.map((group) => group.id), ['machine/work|m1', 'machine/work|m2']);
  assert.ok(workspace.groups.every((group) => group.showMachine && !group.showRepository && !group.showWorktree));
  workspace.setGroupingMode('space');
  assert.equal(workspace.groups.length, 2);
  assert.ok(workspace.groups.every((group) => !group.showMachine && !group.showRepository && !group.showWorktree));
  workspace.setGroupingMode('state');
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), ['s1', 's2', 's3']);
  workspace.setReadingDetail(true);
  client.sessions = [first, second, third];
  workspace.update(client, true);
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), ['s1', 's2', 's3']);
  client.sessions = [first, second, third, agent('s4')];
  workspace.update(client, true);
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), ['s1', 's2', 's3']);
  workspace.setGroupingMode('machine');
  const groupedOrder = workspace.visibleRows().map((row) => row.id);
  assert.deepEqual(groupedOrder, ['s1', 's2', 's4', 's3']);
  client.sessions = [first, second, third, agent('s4'), agent('s5', { state: 'needs_you' })];
  workspace.update(client, true);
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), groupedOrder);
});

test('external session selection updates and clears the left row selection', async () => {
  const first = agent('s1'), second = agent('s2');
  const { workspace, client } = await opened({ sessions: [first, second] });
  client.selected = agent('s2');
  workspace.toggleFold('state/idle');
  workspace.update(client);
  assert.equal(workspace.isSelected(second), true);
  client.selected = ResourceRow.from({ id: 'conversation-1', manager: 'work' }, 'conversation');
  workspace.update(client);
  assert.equal(workspace.selectedKey, '');
  assert.equal(workspace.isSelected(second), false);
  client.selected = agent('s1');
  await workspace.open(client);
  assert.equal(workspace.isSelected(first), true);
});

test('a detail reading freezes membership and refreezes after explicit filter changes', async () => {
  const first = agent('s1', { state: 'working', updated_at: '2026-11-11T10:00:00Z' });
  const second = agent('s2', { state: 'idle', status: 'idle', updated_at: '2026-11-11T09:00:00Z' });
  const { workspace, client } = await opened({ sessions: [first, second] });
  workspace.setReadingDetail(true);
  const latest = agent('s1', { state: 'idle', status: 'idle', updated_at: '2026-11-11T11:00:00Z' });
  workspace.toggleFold('state/idle');
  const added = agent('s3', { state: 'working', updated_at: '2026-11-11T12:00:00Z' });
  client.sessions = [latest, added];
  workspace.update(client, true);
  const frozen = workspace.groups.flatMap((group) => group.rows);
  assert.deepEqual(frozen.map((row) => row.id), ['s1'], 'the core folds idle state by default');
  assert.equal(frozen[0].state, 'idle');
  workspace.setQuickFilter('working');
  assert.deepEqual(workspace.groups.flatMap((group) => group.rows).map((row) => row.id), ['s3']);
  const updated = agent('s3', { state: 'idle', status: 'idle', updated_at: '2026-11-11T13:00:00Z' });
  const next = agent('s4', { state: 'working', updated_at: '2026-11-11T14:00:00Z' });
  client.sessions = [updated, next];
  workspace.update(client, true);
  assert.deepEqual(workspace.groups.flatMap((group) => group.rows).map((row) => row.id), ['s3']);
  assert.equal(workspace.visibleRows()[0].state, 'idle');

  workspace.setQuickFilter('all');
  const refrozen = workspace.visibleRows().map((row) => row.id);
  assert.deepEqual(refrozen, ['s4', 's3']);
  client.sessions = [updated, next, agent('s5', { state: 'needs_you', updated_at: '2026-11-11T15:00:00Z' })];
  workspace.update(client, true);
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), refrozen);
});

test('an empty list also stays frozen until an explicit filter recomputes it', async () => {
  const { workspace, client } = await opened({ sessions: [] });
  workspace.setReadingDetail(true);
  client.sessions = [agent('arrived')];
  workspace.update(client, true);
  assert.deepEqual(workspace.visibleRows(), []);
  workspace.setQuickFilter('all');
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), ['arrived']);
});

test('session actions refuse read-only, untrusted, and already unresolved paths', async () => {
  const readOnly = agent('readonly', { source_kind: 'codex_history', read_only_reason: 'History' });
  const pending = agent('pending');
  const { workspace, state, client } = await opened({ sessions: [readOnly, pending], machines: [machine('m1', 'pending')] });
  assert.equal(workspace.canRename(readOnly), false);
  assert.equal(workspace.canClose(readOnly), false);
  assert.equal(await workspace.rename(readOnly, 'No', ''), false);
  client.machines = [machine()]; workspace.update(client);
  const path = '/api/v1/sessions/m1/pending/rename';
  state.blocked.add(path);
  assert.equal(await workspace.rename(pending, 'No', ''), false);
  assert.equal(workspace.error, 'pending_action');
  assert.equal(state.calls.some((call) => call.path === path), false);
  client.profile.manager = 'personal'; state.manager = 'personal'; state.scope = 'hub:personal'; state.generation++;
  assert.equal(await workspace.close(pending), false);
});

test('a scope change while reading pins prevents the old pairing from writing', async () => {
  const { workspace, state, client } = await opened();
  const entered = new Promise((resolve) => { state.entered = resolve; });
  let release;
  const waiting = new Promise((resolve) => { release = resolve; });
  state.request = async (call) => {
    if (call.path === '/api/v1/pins' && call.method === 'GET') {
      state.entered();
      await waiting;
      return { spaces: ['m1/space'], sessions: ['m1/s1'] };
    }
    return undefined;
  };
  const pending = workspace.togglePin(client.sessions[0]);
  await waitForRequest(entered, pending);
  client.profile.manager = 'personal'; state.manager = 'personal'; state.scope = 'hub:personal'; state.generation++;
  release();
  assert.equal(await pending, false);
  assert.equal(state.calls.some((call) => call.method === 'PUT' && call.path === '/api/v1/pins'), false);
});

test('list filters and selection restore within their manager scope', async () => {
  const { workspace, state, client } = await opened();
  workspace.setQuickFilter('working');
  workspace.setGroupingMode('space');
  await new Promise((resolve) => setTimeout(resolve, 220));
  assert.equal(JSON.parse(state.views.get('hub:work:agent-workspace')).quick, 'working');
  assert.equal(JSON.parse(state.views.get('hub:work:agent-workspace')).grouping, 'space');
  state.scope = 'hub:personal'; state.manager = 'personal'; client.profile.manager = 'personal'; state.generation++;
  state.views.set('hub:personal:agent-workspace', JSON.stringify({ quick: 'needsYou', grouping: 'space', machine: 'p1', search: 'review', selected: '["session","personal","p1","p1-s1"]' }));
  await workspace.open(client);
  assert.equal(workspace.quickFilter, 'needsYou');
  assert.equal(workspace.groupingMode, 'space');
  assert.equal(workspace.machineFilter, 'p1');
  assert.equal(workspace.search, 'review');
  assert.equal(workspace.selectedKey, '["session","personal","p1","p1-s1"]');
});

test('the first loaded live catalog populates a cold Agents list before membership is frozen',async()=>{
 const {client}=clientFixture({sessions:[]});client.sessionsReady=false;const workspace=createAgentWorkspace();await workspace.open(client,true);assert.equal(workspace.groups.length,0);
 client.sessions=[agent('first')];client.sessionsReady=true;workspace.update(client,true);assert.deepEqual(workspace.groups.flatMap(g=>g.rows.map(r=>r.id)),['first']);
 client.sessions=[agent('later'),agent('first',{state:'needs_you'})];workspace.update(client,true);assert.deepEqual(workspace.groups.flatMap(g=>g.rows.map(r=>r.id)),['first']);
});

test('manager-qualified machine filters keep same-Hub same-ID owners independent', async () => {
  const a = clientFixture(), b = clientFixture();
  a.client.profile.id = 'hub-a'; a.client.profile.manager = 'alpha'; a.state.manager = 'alpha';
  b.client.profile.id = 'hub-a'; b.client.profile.manager = 'beta'; b.state.manager = 'beta'; b.state.scope = 'hub-a:beta';
  a.client.directoryReady = true; a.client.directoryOwners = () => [a.client, b.client];
  a.client.machines[0].manager = 'alpha'; b.client.machines[0].manager = 'beta';
  a.client.directoryOwnerFor = (row) => row.manager === 'beta' ? b.client : a.client;
  const first = agent('shared-id', {manager: 'alpha'}), second = agent('shared-id', {manager: 'beta'});
  first.group = 'hub-a'; second.group = 'hub-a';
  a.client.directorySessions = [first, second];
  const w = createAgentWorkspace(); await w.open(a.client);
  w.setGroupingMode('machine');
  assert.deepEqual(w.groups.map((group) => group.id).sort(), ['machine/hub-a|alpha|m1', 'machine/hub-a|beta|m1']);
  assert.equal(w.groups.every((group) => group.rows.length === 1), true);
  await w.setMachineFilter(w.machineIdentity(b.client.machines[0]));
  assert.deepEqual(w.visibleRows().map((row) => row.manager), ['beta']);
});

test('per-Hub pins and allowed exceptions cannot affect another Hub with the same short key', async () => {
  const a = clientFixture(), b = clientFixture();
  a.client.profile.id = 'hub-a'; b.client.profile.id = 'hub-b'; b.state.scope = 'hub-b:work';
  a.state.prefs.pins.sessions = ['m1/shared']; b.state.prefs.pins.sessions = [];
  a.state.prefs.mutes.spaces = ['m1/project']; b.state.prefs.mutes.allowed = ['m1/shared'];
  const first = agent('shared', {space_name: 'project'}), second = agent('shared', {space_name: 'project'});
  first.group = 'hub-a'; second.group = 'hub-b';
  a.client.directoryReady = true; a.client.directorySessions = [first, second];
  a.client.directoryOwners = () => [a.client, b.client]; a.client.directoryOwnerFor = (row) => row.group === 'hub-b' ? b.client : a.client;
  const w = createAgentWorkspace(); await w.open(a.client);
  assert.equal(w.isPinned(first), true); assert.equal(w.isPinned(second), false);
  assert.equal(w.isMuted(first), true); assert.equal(w.isMuted(second), false);
  assert.equal(w.groups.find((group) => group.id === 'pinned').rows[0].group, 'hub-a');
  assert.equal(w.groups.find((group) => group.id === 'pinned').rows.some((row) => row.group === 'hub-b'), false);
});

test('same-Hub manager preferences and held state remain isolated', async () => {
  const a = clientFixture(), b = clientFixture();
  a.client.profile.id = 'hub'; a.client.profile.manager = 'alpha'; a.state.manager = 'alpha';
  b.client.profile.id = 'hub'; b.client.profile.manager = 'beta'; b.state.manager = 'beta'; b.state.scope = 'hub:beta';
  a.state.prefs.pins.sessions = ['m1/shared']; b.state.prefs.pins.sessions = [];
  a.state.prefs.mutes.allowed = ['m1/shared']; b.state.prefs.mutes.spaces = ['m1/project'];
  a.client.machines[0].manager = 'alpha'; b.client.machines[0].manager = 'beta';
  const first = agent('shared', {manager: 'alpha', state: 'idle', space_name: 'project'});
  const second = agent('shared', {manager: 'beta', state: 'idle', space_name: 'project'});
  first.group = 'hub'; second.group = 'hub';
  a.client.directoryReady = true; a.client.directorySessions = [first, second];
  a.client.directoryOwners = () => [a.client, b.client]; a.client.directoryOwnerFor = (row) => row.manager === 'beta' ? b.client : a.client;
  const w = createAgentWorkspace(); await w.open(a.client);
  assert.equal(w.groups.find((group) => group.id === 'pinned').rows[0].manager, 'alpha');
  assert.equal(w.groups.find((group) => group.id === 'pinned').rows.length, 1);
  w.selectRow(first);
  assert.equal(w.isPinned(first), true); assert.equal(w.isPinned(second), false);
  assert.equal(w.isMuted(second), true); assert.equal(w.isMuted(first), false);
});

test('legacy empty manager machine filters keep the Hub group', async () => {
  const {workspace, client} = await opened();
  client.profile.id = 'hub';
  client.sessions[0].group = 'hub';
  await workspace.setMachineFilter(JSON.stringify(['hub', '', 'm1']));
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), ['s1']);
});

function switchedHubs() {
  const home = clientFixture(), work = clientFixture();
  home.client.profile.id = 'home'; home.state.scope = 'home:work';
  work.client.profile.id = 'work'; work.state.scope = 'work:work';
  const fixtures = [home, work];
  const rows = fixtures.map(({client}) => {
    const row = agent('shared-agent', {title: client.profile.id});
    row.group = client.profile.id; client.machines[0].group = row.group;
    return row;
  });
  for (const {client} of fixtures) {
    client.directoryReady = true; client.directorySessions = rows;
    client.directoryOwners = () => fixtures.map((fixture) => fixture.client);
    client.directoryOwnerFor = (row) => row.group === 'home' ? home.client : work.client;
    client.features = ['agent_session_archives'];
  }
  work.state.views = home.state.views;
  return {home, work};
}

test('All Hubs retains a deliberately chosen foreign machine across reloads and identical machine IDs', async () => {
  const {home, work} = switchedHubs();
  const workspace = createAgentWorkspace();
  await workspace.open(home.client);
  assert.deepEqual(workspace.visibleRows().map((row) => row.group).sort(), ['home', 'work']);
  const selected = workspace.machineIdentity(work.client.machines[0]);
  await workspace.setMachineFilter(selected,'Notebook');
  assert.deepEqual(workspace.visibleRows().map((row) => row.group), ['work']);
  await new Promise((resolve) => setTimeout(resolve, 240));
  const restored = createAgentWorkspace();
  await restored.open(home.client);
  assert.equal(restored.machineFilterName,'Notebook');
  restored.rememberMachineName(workspace.machineIdentity(home.client.machines[0]), 'Different computer');
  assert.equal(restored.machineFilterName,'Notebook');
  assert.equal(restored.currentHubOnly, false);
  assert.equal(restored.machineFilter, selected);
  assert.deepEqual(restored.visibleRows().map((row) => row.group), ['work']);
});

test('one-Hub mode follows the current pairing at first appearance, external switch and cold start', async () => {
  const {home, work} = switchedHubs();
  const workspace = createAgentWorkspace();
  await workspace.open(home.client);
  const oldMachine = workspace.machineIdentity(home.client.machines[0]);
  await workspace.setMachineFilter(oldMachine);
  await workspace.setCurrentHubOnly(true);
  assert.equal(workspace.machineFilter, oldMachine);
  assert.deepEqual(workspace.visibleRows().map((row) => row.group), ['home']);
  work.state.views.set('work:work:agent-workspace', JSON.stringify({machine: oldMachine}));
  workspace.hide();
  await workspace.open(work.client);
  assert.equal(workspace.currentHubOnly, true);
  assert.equal(workspace.machineFilter, '');
  assert.deepEqual(workspace.visibleRows().map((row) => row.group), ['work']);
  const restored = createAgentWorkspace();
  await restored.open(work.client);
  assert.equal(restored.currentHubOnly, true);
  assert.equal(restored.machineFilter, '');
  assert.deepEqual(restored.visibleRows().map((row) => row.group), ['work']);
  await restored.setCurrentHubOnly(false);
  assert.deepEqual(restored.visibleRows().map((row) => row.group).sort(), ['home', 'work']);
});

test('narrowing a live archive invalidates foreign rows and ignores its older in-flight response', async () => {
  const {home, work} = switchedHubs();
  const workspace = createAgentWorkspace();
  await workspace.open(home.client);
  home.state.history = [JSON.parse(agent('home-archived').raw)];
  let release, started;
  const requested = new Promise((resolve) => started = resolve);
  work.state.request = async ({path}) => {
    if (!path.startsWith('/api/v1/sessions/archived')) return;
    started(); return new Promise((resolve) => release = resolve);
  };
  const first = workspace.setHistory(true);
  await requested;
  await workspace.setCurrentHubOnly(true);
  release({sessions: [JSON.parse(agent('foreign-archived').raw)]});
  await first;
  assert.deepEqual(workspace.visibleRows().map((row) => [row.group, row.id]), [['home', 'home-archived']]);
  assert.equal(work.state.calls.filter(({path}) => path.startsWith('/api/v1/sessions/archived')).length, 1);
});

test('All Hubs archives target the selected owner even when its computer has left the live inventory', async () => {
  const {home, work} = switchedHubs();
  const workspace = createAgentWorkspace();
  work.state.history = [JSON.parse(agent('old-work', {machine_id:'retired'}).raw)];
  work.client.machines = [];
  await workspace.open(home.client);
  const qualified = JSON.stringify(['work', 'work', 'retired']);
  await workspace.setMachineFilter(qualified); await workspace.setHistory(true);
  assert.equal(workspace.machineFilter, qualified);
  assert.deepEqual(workspace.visibleRows().map((row) => [row.group, row.id]), [['work', 'old-work']]);
  assert.ok(work.state.calls.some(({path}) => path === '/api/v1/sessions/archived?machine_id=retired&manager=work'));
  assert.ok(!home.state.calls.some(({path}) => path.startsWith('/api/v1/sessions/archived')));
  await workspace.setMachineFilter('work|work|retired');
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), ['old-work']);
});

test('time-bounded searches use caller time and group titles remain visible', async () => {
  const {workspace} = await opened({sessions: [agent('s1', {updated_at: new Date().toISOString()})]});
  workspace.setSearch('since:24h');
  assert.equal(workspace.visibleRows().length, 1);
  workspace.setGroupingMode('machine');
  assert.equal(workspace.groups[0].machineName, 'Computer m1');
  workspace.setGroupingMode('space');
  assert.equal(workspace.groups[0].machineName, 'repo');
});

test('native failure retains the same displayed rows and action authority', async () => {
  const {workspace, client} = await opened();
  const original = client.sessions[0], ticket = workspace.actionTicket(original);
  workspace.adapter = {project() {throw new Error('native unavailable');}};
  client.sessions = [agent('s1', {title: 'Replacement target'})];
  workspace.update(client);
  assert.equal(workspace.visibleRows()[0], original);
  assert.equal(ticket(), true);
  assert.equal(workspace.error, 'failed');
});

test('a pinned offline row survives frozen reading and current fold visibility', async () => {
  const pinned = agent('pinned', {state: 'offline', status: 'offline'});
  const {workspace, client} = await opened({sessions: [pinned]});
  client.sessions[0].state = 'offline';
  assert.equal(await workspace.togglePin(pinned), true);
  workspace.setReadingDetail(true);
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), ['pinned']);
  assert.equal(workspace.groups.some((group) => group.id === 'pinned'), true);
});

test('frozen reconstruction applies core visible rows, not every frozen idle row', async () => {
  const idle = agent('idle', {state: 'idle', status: 'idle'});
  const {workspace} = await opened({sessions: [idle]});
  workspace.setReadingDetail(true);
  workspace.toggleFold('state/idle');
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), ['idle']);
  workspace.toggleFold('state/idle');
  assert.deepEqual(workspace.visibleRows(), []);
});

test('archived history respects folded groups before and after expansion', async () => {
  const archived = agent('archive-folded', {archived: true, state: 'offline', status: 'offline'});
  const {workspace, client} = await opened({history: [archived]});
  client.features = ['agent_session_archives'];
  await workspace.setHistory(true);
  assert.deepEqual(workspace.visibleRows(), []);
  assert.ok(workspace.groups.some((group) => group.totalRowCount > 0 && group.folded));
  workspace.toggleFold('state/idle');
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), ['archive-folded']);
  workspace.toggleFold('state/idle');
  assert.deepEqual(workspace.visibleRows(), []);
});

test('frozen reading drops deleted and offline rows without admitting new members', async () => {
  const first = agent('keep'), second = agent('offline');
  const {workspace, client} = await opened({sessions: [first, second]});
  workspace.setReadingDetail(true);
  client.sessions = [agent('keep', {state: 'idle'}), agent('new-member')];
  workspace.toggleFold('state/idle');
  workspace.update(client, true);
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), ['keep']);
  client.sessions = [agent('keep', {state: 'offline'}), agent('new-member')];
  workspace.update(client, true);
  assert.deepEqual(workspace.visibleRows(), []);
});

test('forgetting a Hub refolds frozen groups without resurrecting rows', async () => {
  const a = clientFixture(), b = clientFixture();
  a.client.profile.id = 'hub-a'; b.client.profile.id = 'hub-b'; b.state.scope = 'hub-b:work';
  const first = agent('first'), second = agent('second');
  first.group = 'hub-a'; second.group = 'hub-b';
  a.client.directoryReady = true; a.client.directorySessions = [first, second];
  a.client.directoryOwners = () => [a.client, b.client]; a.client.directoryOwnerFor = (row) => row.group === 'hub-b' ? b.client : a.client;
  const w = createAgentWorkspace(); await w.open(a.client, true);
  w.toggleFold('state/working');
  w.toggleFold('state/working');
  w.forgetHub('hub-b');
  assert.deepEqual(w.visibleRows().map((row) => row.group), ['hub-a']);
  w.toggleFold('state/working');
  assert.ok(w.visibleRows().every((row) => row.group !== 'hub-b'));
});

test('archived sessions get a registry entry for machine grouping', async () => {
  const a = clientFixture({history: [agent('archived', {archived: true, state: 'working', machine_id: 'retired'})]});
  a.client.features = ['agent_session_archives'];
  const w = createAgentWorkspace(); await w.open(a.client);
  await w.setHistory(true);
  w.setGroupingMode('machine');
  assert.ok(w.groups.some((group) => group.id.includes('retired')));
  assert.equal(w.groups[0].machineName, 'retired');
});

test('the whole group header announces the section, count and next fold action; idle expansion retains its count', () => {
  const source = readFileSync(new URL('../entry/src/main/ets/components/AgentListPage.ets', import.meta.url), 'utf8');
  const header=source.slice(source.indexOf('  @Builder groupHeader('),source.indexOf('  private rowStatus('));
  assert.match(source,/return tr\(STATE_LABELS\[group\.id\] \|\| ''\) \|\| group\.machineName/);
  assert.match(header,/Button\(\{ type: ButtonType.Normal \}\)[\s\S]*Text\(this\.groupTitle\(binding\.value\)\)[\s\S]*String\(this\.groupHeaderCount\(binding\.value\)\)/);
  assert.match(header,/accessibilityText\(this\.groupTitle\(binding\.value\)[\s\S]*groupHeaderCount\(binding\.value\)[\s\S]*tr\(binding\.value\.folded \? 'agent_expand' : 'agent_collapse'\)/);
  assert.match(header,/\.onClick\(\(\) => this\.toggleGroup\(binding\.value\.id\)\)\.id\('agents\.group\.toggle.'/);
  assert.match(source,/String\(binding\.value\.totalRowCount\s*-\s*binding\.value\.rows\.length\)\s*\+\s*' '\s*\+\s*tr\('agent_group_more_idle'\)/);
  assert.ok(source.includes('this.toggleIdle(binding.value.id)'));
});

test('merged rows with identical runtime ids isolate pin, mute and mutation ownership',async()=>{
 const a=clientFixture(),b=clientFixture();a.client.profile.id='hub-a';b.client.profile.id='hub-b';b.state.scope='hub-b:work';
 const first=agent('same'),second=agent('same');first.group='hub-a';second.group='hub-b';a.client.sessions=[first];b.client.sessions=[second];
 a.client.directoryReady=true;a.client.directorySessions=[first,second];a.client.directoryOwners=()=>[a.client,b.client];a.client.directoryOwnerFor=row=>row.group==='hub-b'?b.client:a.client;
 a.client.groupName=row=>row.group==='hub-b'?'Second Hub':'First Hub';
 const w=createAgentWorkspace();await w.open(a.client);assert.equal(w.visibleRows().length,2);
 b.state.calls=[];a.state.calls=[];assert.equal(await w.togglePin(second),true);
 assert.equal(b.state.calls.some(c=>c.method==='PUT'&&c.path==='/api/v1/pins'),true);assert.equal(a.state.calls.length,0);
 assert.equal(w.isPinned(second),true);assert.equal(w.isPinned(first),false);
 b.state.calls=[];assert.equal(await w.rename(second,'Renamed',''),true);assert.equal(b.state.calls[0].path,'/api/v1/sessions/m1/same/rename');assert.equal(a.state.calls.length,0);
 w.selectExternal(second);w.update(a.client);assert.equal(w.isSelected(second),true);assert.equal(w.isSelected(first),false);
 assert.ok(w.rowMetadata(second)[0].includes('Second Hub'));
});
test('a mutation journal admission is revoked when its captured Hub goes away',async()=>{
 const f=clientFixture(),w=createAgentWorkspace();await w.open(f.client);let dispatched=0;
 f.repo.call=async(path,method,body,op,admit)=>{f.state.generation++;if(admit&&!admit())throw Error('request_updated');dispatched++;return{};};
 assert.equal(await w.rename(f.client.sessions[0],'changed',''),false);assert.equal(dispatched,0);
});

test('a background directory load cannot bypass established reading membership',async()=>{const first=agent('frozen-a'),second=agent('frozen-b'),{workspace,client}=await opened({sessions:[first,second]});workspace.setReadingDetail(true);client.directoryReady=true;client.directoryLoading=true;workspace.toggleFold('state/idle');client.directorySessions=[agent('new-member'),agent('frozen-a',{state:'idle'}),second];workspace.update(client,true);assert.deepEqual(workspace.visibleRows().map(row=>row.id),['frozen-a','frozen-b']);assert.equal(workspace.visibleRows()[0].state,'idle');});
test('forgetting a foreign Hub removes frozen rows, history, selection and action authority',async()=>{const a=clientFixture(),b=clientFixture();a.client.profile.id='hub-a';b.client.profile.id='hub-b';b.state.scope='hub-b:work';const first=agent('same'),second=agent('same');first.group='hub-a';second.group='hub-b';a.client.directoryReady=true;a.client.directorySessions=[first,second];a.client.directoryOwners=()=>[a.client,b.client];a.client.directoryOwnerFor=row=>row.group==='hub-b'?b.client:a.client;const w=createAgentWorkspace();await w.open(a.client,true);w.selectExternal(second);w.historyRows=[second];const ticket=w.actionTicket(second);assert.equal(ticket(),true);w.forgetHub('hub-b');assert.deepEqual(w.visibleRows().map(row=>row.group),['hub-a']);assert.equal(w.selectedKey,'');assert.equal(w.historyRows.length,0);assert.equal(ticket(),false);});
test('an archive-only foreign owner is included and its open confirmation cannot survive reconnect',async()=>{const a=clientFixture(),b=clientFixture({history:[agent('archived',{archived:true,state:'offline'})]});a.client.profile.id='hub-a';b.client.profile.id='hub-b';b.state.scope='hub-b:work';b.client.features=['agent_session_archives'];b.client.sessions=[];a.client.directoryOwners=()=>[a.client,b.client];a.client.directoryOwnerFor=row=>row.group==='hub-b'?b.client:a.client;const w=createAgentWorkspace();await w.open(a.client);assert.equal(w.historySupported(),true);await w.setHistory(true);assert.ok(b.state.calls.some(call=>call.path.startsWith('/api/v1/sessions/archived')));w.toggleFold('state/idle');assert.equal(w.visibleRows().length,1,'the archived offline Agent remains readable history');await w.setHistory(false);const row=a.client.sessions[0],ticket=w.actionTicket(row);assert.equal(ticket(),true);a.state.generation++;assert.equal(ticket(),false);});

const nativePageSource=readFileSync(new URL('../entry/src/main/ets/components/AgentListPage.ets',import.meta.url),'utf8');
function nativePageMethod(name){const start=nativePageSource.search(new RegExp('^  private (?:async )?'+name+'\\(','m'));assert.ok(start>=0);const body=nativePageSource.indexOf('{',start);let depth=1,quote='',escape=false,at=body+1;for(;at<nativePageSource.length&&depth;at++){const c=nativePageSource[at];if(quote){if(escape)escape=false;else if(c==='\\')escape=true;else if(c===quote)quote='';}else if(c==='"'||c==="'"||c==='`')quote=c;else if(c==='{')depth++;else if(c==='}')depth--;}return nativePageSource.slice(start,at);}
const AgentNativeActions=new Function('tr','Wire','return '+stripTypeScriptTypes('class AgentNativeActions{'+['openRename','saveRename','confirmClose','confirmDelete'].map(nativePageMethod).join('\n')+'}'))(key=>key,(await import('../entry/src/main/ets/models/Wire.ets')).Wire);
test('native rename, close and delete retain the owner generation captured when the editor or confirmation opened',async()=>{
 for(const action of ['rename','close','delete']){
  const a=clientFixture(),b=clientFixture();a.client.profile.id='hub-a';b.client.profile.id='hub-b';b.state.scope='hub-b:work';const row=agent('foreign',{state:'offline',status:'offline'});row.group='hub-b';a.client.directoryReady=true;a.client.directorySessions=[row];a.client.directoryOwners=()=>[a.client,b.client];a.client.directoryOwnerFor=()=>b.client;
  const workspace=createAgentWorkspace();await workspace.open(a.client);b.state.calls=[];const page=new AgentNativeActions();page.workspace=workspace;page.model=a.client;page.active=true;let dialog;page.getUIContext=()=>({showAlertDialog:value=>dialog=value});
  if(action==='rename'){page.openRename(row);page.renameTitle='Changed';b.state.generation++;await page.saveRename();assert.equal(page.editorOpen,false);}
  else{page[action==='close'?'confirmClose':'confirmDelete'](row);b.state.generation++;dialog.secondaryButton.action();await new Promise(resolve=>setImmediate(resolve));}
  assert.equal(b.state.calls.some(call=>call.method!=='GET'),false);
 }
});

test('forget cancels an aggregate history pass even after that Hub rows were collected',async()=>{const a=clientFixture(),b=clientFixture({history:[agent('b-history')]}),c=clientFixture();a.client.profile.id='hub-a';b.client.profile.id='hub-b';c.client.profile.id='hub-c';b.state.scope='hub-b:work';c.state.scope='hub-c:work';b.client.features=c.client.features=['agent_session_archives'];a.client.directoryOwners=()=>[a.client,b.client,c.client];a.client.directoryOwnerFor=row=>row.group==='hub-b'?b.client:row.group==='hub-c'?c.client:a.client;let release,started;const gate=new Promise(r=>release=r),entered=new Promise(r=>started=r);c.state.request=async call=>{if(call.path.startsWith('/api/v1/sessions/archived')){started();return gate;}};const w=createAgentWorkspace();await w.open(a.client);const history=w.setHistory(true);await waitForRequest(entered, history);w.forgetHub('hub-b');release({sessions:[agent('c-history').data()]});await history;assert.equal(w.loading,false);assert.equal(w.historyRows.some(row=>row.group==='hub-b'),false);assert.equal(w.visibleRows().some(row=>row.group==='hub-b'),false);});
test('turning history off invalidates its pending response before restoring the live list',async()=>{const f=clientFixture();f.client.features=['agent_session_archives'];let release,started;const gate=new Promise(r=>release=r),entered=new Promise(r=>started=r);f.state.request=async call=>{if(call.path.startsWith('/api/v1/sessions/archived')){started();return gate;}};const w=createAgentWorkspace();await w.open(f.client);const old=w.setHistory(true);await waitForRequest(entered, old);await w.setHistory(false);release({sessions:[agent('stale-archive').data()]});await old;assert.equal(w.history,false);assert.deepEqual(w.visibleRows().map(row=>row.id),['s1']);assert.equal(w.loading,false);});

test('detail activation while opening cannot freeze an empty list before its saved view loads', async () => {
  const { client } = clientFixture(), workspace = createAgentWorkspace();
  const opening = workspace.open(client, true);
  workspace.setReadingDetail(true);
  await opening;
  workspace.toggleFold('state/idle');
  assert.deepEqual(workspace.visibleRows().map(row => row.id), ['s1']);
  client.sessions = [agent('s1', { state: 'idle' }), agent('new-later')];
  workspace.update(client, true);
  assert.deepEqual(workspace.visibleRows().map(row => row.id), ['s1']);
  assert.equal(workspace.visibleRows()[0].state, 'idle');
  workspace.hide();
});


test('leaving a retained list revokes an in-flight pin while keeping grouping preferences', async () => {
 const {workspace,client,state}=await opened();workspace.setGroupingMode('machine');
 let release,entered;const ready=new Promise(r=>entered=r),gate=new Promise(r=>release=r);
 state.request=async call=>{if(call.path==='/api/v1/pins' && call.method==='GET'){entered();await gate;return {spaces:[],sessions:[]};}};
 const pending=workspace.togglePin(client.sessions[0]);await waitForRequest(ready, pending);workspace.revokeRowActions();release();
 assert.equal(await pending,false);assert.equal(state.calls.some(c=>c.method==='PUT'),false);assert.equal(workspace.groupingMode,'machine');assert.equal(workspace.isBoundTo(client),true);
});


test('a retired pin completion cannot release the busy lock of a new list operation', async t => {
  const { workspace, client, state } = await opened({sessions: [agent('s1'), agent('s2')]});
  const requests = [0, 1].map(() => ({ started: Promise.withResolvers(), release: Promise.withResolvers() }));
  t.after(() => { for (const request of requests) request.release.resolve(); });
  let reads = 0;
  state.request = async call => {
    if (call.path === '/api/v1/pins' && call.method === 'GET') {
      const request = requests[reads++];
      request.started.resolve();
      await request.release.promise;
      return { spaces: [], sessions: [] };
    }
  };
  const old = workspace.togglePin(client.sessions[0]);
  await waitForRequest(requests[0].started.promise, old);
  workspace.revokeRowActions();
  const fresh = workspace.togglePin(client.sessions[1]);
  await waitForRequest(requests[1].started.promise, fresh);
  requests[0].release.resolve();
  assert.equal(await old, false);
  assert.equal(workspace.busy, true, 'old finally must not release new operation');
  requests[1].release.resolve();
  assert.equal(await fresh, true);
  assert.equal(workspace.busy, false);
  assert.equal(state.calls.filter(call => call.method === 'PUT').length, 1);
});

test('machine idle rows expand, survive a directory update, and collapse again', async () => {
  const {workspace,client} = await opened({sessions:[agent('busy'),agent('quiet',{state:'idle',status:'idle'})]});
  workspace.setGroupingMode('machine');
  const group = workspace.groups.find(item => item.id.startsWith('machine/'));
  assert.deepEqual(group.rows.map(item => item.id), ['busy']);
  workspace.toggleIdleRows(group.id);
  workspace.update(client);
  assert.equal(workspace.idleRowsExpanded(group.id),true);
  assert.deepEqual(workspace.visibleRows().map(item=>item.id).sort(),['busy','quiet']);
  workspace.toggleIdleRows(group.id);
  assert.deepEqual(workspace.visibleRows().map(item=>item.id),['busy']);
});

test('Needs you sits above computers and spaces, even when their folds hide the row, and counts match', async () => {
  const asking = agent('asking', { state: 'needs_you', status: 'needs_you', machine_id: 'm2' });
  const { workspace } = await opened({ sessions: [agent('busy'), asking, agent('quiet', { state: 'idle', status: 'idle' })],
    machines: [machine('m1'), machine('m2')] });
  assert.equal(workspace.groups.filter(group => group.id === 'state/needs').length, 1);
  assert.equal(workspace.counts.needsYou, 1);
  assert.equal(workspace.counts.working, 1);
  workspace.setGroupingMode('machine');
  const folded = workspace.groups.find((group) => group.id === 'machine/work|m2');
  workspace.toggleFold(folded.id);
  const needs = workspace.groups[0];
  assert.equal(needs.id, 'state/needs');
  assert.deepEqual(needs.rows.map((row) => row.id), ['asking']);
  const machineGroup = workspace.groups.find((group) => group.id === 'machine/work|m2');
  assert.equal(machineGroup.folded, true);
  assert.equal(machineGroup.rows.length, 0);
  assert.equal(machineGroup.stateCounts.needs_you, 1, 'the folded computer still says what it hides');
  assert.deepEqual(workspace.groups.find((group) => group.id === 'machine/work|m1').stateCounts, { working: 1, idle: 1 });
  assert.equal(workspace.counts.needsYou, needs.rows.length, 'the chip and the section show one number');
  assert.deepEqual(workspace.visibleRows().map((row) => row.id), ['busy', 'asking'], 'each row once');
  workspace.setGroupingMode('space');
  assert.equal(workspace.groups[0].id, 'state/needs');
  workspace.setQuickFilter('working');
  assert.ok(!workspace.groups.some((group) => group.id === 'state/needs'), 'another quick filter shows only its own rows');
  assert.equal(workspace.counts.needsYou, 1, 'chip counts are taken before the filter narrows the list');
  workspace.setQuickFilter('all');
  workspace.setSearch('busy');
  assert.ok(!workspace.groups.some((group) => group.id === 'state/needs'), 'search results stand alone, as iOS');
});

test('a Projects query uses the same real Hub and machine source inventory without changing the current Agents view', async () => {
  const input=(group,id,pane,title)=>{const row=agent(id,{title,pane_id:pane,manager:'work',cwd:'/other',state:'idle'});row.group=group;return row;};
  const one=input('one','shared','w:p1','weather'), two=input('two','shared','botmux:p1','weather');
  const other=input('one','outside','w:p3','other'), native=input('one','orca','orca:p1','weather');
  const masked=input('two','else','w:p2','weather');
  const {client}=clientFixture();client.directoryMachines=[];
  const workspace=createAgentWorkspace(undefined,'repo');
  workspace.search='other tab';workspace.quickFilter='unread';workspace.machineFilter='unrelated';
  const inventory=[one,two,other,native,masked], filter=JSON.stringify(['one','work',one.machine]);
  const query=(quick,machineFilter='')=>workspace.repositoryQuery(client,inventory,'weather',quick,machineFilter);
  const terminal=query('terminal',filter);
  assert.deepEqual(terminal.filtered,['one|work|'+one.machine+'|shared']);
  assert.equal(terminal.filter_counts.terminal,1);assert.equal(terminal.filter_counts.feishu,0);
  assert.deepEqual(new Set(terminal.queryMatches),new Set(['one|work|'+one.machine+'|shared','one|work|'+native.machine+'|orca']));
  const lark=query('feishu');
  assert.deepEqual(lark.filtered,['two|work|'+two.machine+'|shared']);
  assert.equal(lark.filter_counts.terminal,2);assert.equal(lark.filter_counts.feishu,1);
  assert.deepEqual([workspace.search,workspace.quickFilter,workspace.machineFilter],['other tab','unread','unrelated']);
});

test('a Projects search with a time window keeps the sessions inside it instead of emptying the list', async () => {
  // The core resolves `since:` against the `now` its caller supplies and never reads a clock, so the repository
  // projection has to pass one: without it every row falls outside the window.
  const ago=hours=>new Date(Date.now()-hours*3600*1000).toISOString();
  const row=(id,hours)=>{const item=agent(id,{title:'weather',updated_at:ago(hours)});item.group='one';return item;};
  const recent=row('recent',1), stale=row('stale',72);
  const {client}=clientFixture();client.directoryMachines=[];
  const workspace=createAgentWorkspace(undefined,'repo');
  const inventory=[recent,stale];
  const query=text=>workspace.repositoryQuery(client,inventory,text,'all','');
  const key=item=>'one|work|'+item.machine+'|'+item.id;
  const open=query('weather');
  assert.deepEqual(open.filtered.sort(),[key(recent),key(stale)].sort(),'without a window both sessions match');
  assert.equal(open.filter_counts.working,2,'both sessions count without a window');
  const windowed=query('weather since:24h');
  assert.deepEqual(windowed.filtered,[key(recent)],'the window keeps the recent session and drops the stale one');
  assert.equal(windowed.filter_counts.working,1,'the browser counts the rows the window keeps');
  assert.deepEqual(query('weather since:7d').filtered.sort(),[key(recent),key(stale)].sort(),'a wider window keeps both');
});

function projectSearchMethods(names, schedule=setTimeout) {
  const pageSource = readFileSync(new URL('../entry/src/main/ets/components/ProjectsPage.ets', import.meta.url), 'utf8');
  const methods = names.map(name=>pageSource.match(new RegExp('^  private '+name+'\\([\\s\\S]+?^  \\}', 'm'))[0]);
  return new Function('Wire','setTimeout','return '+stripTypeScriptTypes('class Page {'+methods.join('\n')+'}'))(Wire,schedule);
}

test('project grouping changes the native result groups and keeps its machine, query and quick filter separate from Agents', async () => {
  const Page=projectSearchMethods(['selectSearchGrouping','syncSearchGroups']);
  const make = (group, id, title, machine, state='working') => {
    const row=agent(id,{title,machine_id:machine,state,status:state,agent:'claude',space_name:'weather team'});row.group=group;return row;
  };
  const chosen=make('one','shared','Weather notes','m1'), otherMachine=make('one','far','Weather notes','m2');
  const otherQuery=make('one','off','Summary','m1'), otherState=make('one','idle','Weather notes','m1','idle');
  otherQuery.raw=JSON.stringify({...otherQuery.data(),space_name:'documentation'});
  const foreign=make('two','shared','Weather notes','m1'), sources=[chosen,otherMachine,otherQuery,otherState,foreign];
  const own=clientFixture({sessions:[chosen],machines:[machine('m1'),machine('m2')]}), peer=clientFixture({sessions:[foreign]});
  own.client.profile.id='one';peer.client.profile.id='two';own.client.directoryOwners=()=>[own.client,peer.client];
  own.client.directoryOwnerFor=row=>row.group==='two'?peer.client:own.client;
  const standalone=createAgentWorkspace(undefined,'repo');await standalone.open(own.client);
  standalone.setSearch('other tab');standalone.setQuickFilter('unread');await standalone.setMachineFilter('m2');
  const projected=createAgentWorkspace(undefined,'repo',false);await projected.open(own.client);
  const machineKey=JSON.stringify(['one','work','m1']);
  const {AgentDecisionQueue}=await import('../entry/src/main/ets/models/AgentDecisionQueue.ets');
  const page=Object.assign(new Page(),{model:own.client,groupedSearchRows:()=>{},spaceDecisions:new AgentDecisionQueue(),searchMode:true,quick:'working',
    searchWorkspace:standalone,searchGroups:projected,searchTasks:{supportsTodos:false,supportsDirections:false},
    directorySearchRows:sources,catalog:{browser:{query:'weather',machine:machineKey,searchGrouping:'repo'}}});
  for(const mode of ['state','machine','repo','recent','state']){
    page.selectSearchGrouping(mode);
    assert.equal(projected.groupingMode,mode);assert.equal(standalone.groupingMode,mode);
    assert.deepEqual([page.catalog.browser.query,page.quick,page.catalog.browser.machine],['weather','working',machineKey]);
    assert.deepEqual([projected.search,projected.quickFilter,projected.machineFilter],['weather','working',machineKey]);
    assert.deepEqual([standalone.search,standalone.quickFilter,standalone.machineFilter],['other tab','unread','m2']);
    assert.deepEqual(projected.unpinnedRows.map(row=>row.key()),[chosen.key()]);
    if(mode==='state')assert.deepEqual(projected.visibleRows().map(row=>row.key()),[chosen.key()]);
    if(mode==='machine')assert.ok(projected.groups.some(group=>group.id.startsWith('machine/')));
  }
  page.selectSearchGrouping('direction');
  assert.equal(projected.groupingMode,'state');
  const previous=projected.visibleRows()[0];projected.selectRow(previous);
  page.syncSearchGroups();assert.equal(projected.isSelected(previous),true);
  await new Promise(resolve=>setTimeout(resolve,220));
  const saved=JSON.parse(own.state.views.get(own.state.scope+':agent-workspace'));
  assert.deepEqual([saved.search,saved.quick,saved.machine,saved.grouping],['other tab','unread','m2','state']);
  projected.hide();page.syncSearchGroups();assert.equal(projected.isBoundTo(own.client),false);assert.deepEqual(projected.visibleRows(),[]);
});

test('a Projects search uses one decision snapshot for its query count, grouped rows and quick-answer admission across Hubs', async () => {
  const {AgentDecisionQueue}=await import('../entry/src/main/ets/models/AgentDecisionQueue.ets');
  const {projectSearchResult}=await import('../entry/src/main/ets/models/ProjectSearch.ets');
  const cases=JSON.parse(readFileSync(new URL('../../spec/fixtures/needs-you/cases.json',import.meta.url))).cases;
  const dataset=name=>cases.find(item=>item.name===name);
  const terminal=dataset('a_routed_terminal_question_is_held');
  const mixed=dataset('a_supervisor_held_card_beside_an_open_one_leaves_the_row');
  function owner(group,fixture){
    const rows=fixture.input.sessions.map(data=>{const row=agent(data.session_id,{...data,manager:'work'});row.group=group;return row;});
    const guest=clientFixture({sessions:rows});
    guest.client.profile.id=group;
    guest.client.canApproveSession=()=>true;
    guest.cards=structuredClone(fixture.input.interactions);
    guest.writes=[];
    guest.repo.decisions=async()=>structuredClone(guest.cards);
    guest.repo.resolve=async(card,_option,_values,_op,admit)=>{
      assert.equal(admit(),true);guest.writes.push(card.id);guest.cards=guest.cards.filter(value=>value.id!==card.id);
    };
    guest.client.directoryMachines=[];
    return guest;
  }
  const primary=owner('primary',mixed),peer=owner('peer',terminal),root=primary.client;
  root.directoryOwners=()=>[root,peer.client];
  root.directoryOwnerFor=row=>row.group==='peer'?peer.client:row.group==='primary'?root:undefined;
  const sessions=[...root.sessions,...peer.client.sessions];
  const queue=new AgentDecisionQueue(),workspace=createAgentWorkspace(undefined,'repo',false),scheduled=[];
  const Page=projectSearchMethods(['refreshSpaceDecisions','syncSearchGroups'],fn=>{scheduled.push(fn);return -1;});
  const page=Object.assign(new Page(),{page:'projects',model:root,searchMode:true,groupedSearchRows:()=>{},quick:'needsYou',
    catalog:{browser:{query:'',machine:'',searchGrouping:'state'}},spaceDecisions:queue,searchGroups:workspace,directorySearchRows:sessions});
  const reload=async()=>{page.refreshSpaceDecisions();await scheduled.shift()();};
  // Reading the remote directory can complete before opening the projection workspace.
  await reload();await workspace.open(root);page.syncSearchGroups();
  const state=()=>workspace.groups.find(item=>item.id==='state/needs')?.rows.map(row=>row.id).sort() || [];
  const counted=()=>projectSearchResult(root,sessions,workspace.repositoryQuery(root,sessions,'','needsYou',''),page.searchCards,'','needsYou',
    row=>[row.group,row.manager,row.machine,row.id].join('|')).counts.needsYou;
  assert.deepEqual(state(),['p']);assert.equal(workspace.filterCounts.needsYou,1);assert.equal(counted(),1);
  assert.deepEqual(queue.forSession(root,sessions[0]).map(card=>card.request.id),mixed.expected.rows[0].cards);
  assert.deepEqual(queue.forSession(root,sessions[1]),[]);
  const userQuestion=queue.forSession(root,sessions[0])[0];
  assert.equal(queue.enabled(root,sessions[0],userQuestion),true);assert.deepEqual(userQuestion.quickOptions(),['8080','9090']);
  // The secondary Hub can escalate while the primary does not change.
  peer.cards[0]={...peer.cards[0],kind:'permission',delegating:false,tool_name:'Read'};
  await reload();
  assert.deepEqual(state(),['p','t']);assert.equal(workspace.filterCounts.needsYou,2);assert.equal(counted(),2);
  const open=queue.forSession(root,sessions[1])[0];
  assert.deepEqual(open.quickOptions(),['allow','deny']);
  peer.cards[0].delegating=true;
  await queue.answer(root,sessions[1],open,'allow','stale-preview',workspace.actionTicket(sessions[1]));
  assert.deepEqual(peer.writes,[]);assert.deepEqual(primary.writes,[]);
  // The answer's own authoritative re-read has to update both presentations even without a push event.
  assert.deepEqual(state(),['p']);assert.equal(counted(),1);
  assert.deepEqual(queue.forSession(root,sessions[1]),[]);assert.equal(queue.enabled(root,sessions[1],open),false);
  peer.cards[0].delegating=false;await reload();
  const handed=queue.forSession(root,sessions[1])[0];
  assert.equal(queue.enabled(root,sessions[1],handed),true);
  await queue.answer(root,sessions[1],handed,'allow','fresh-owner',workspace.actionTicket(sessions[1]));
  assert.deepEqual(peer.writes,['ix-terminal']);assert.deepEqual(primary.writes,[]);
  assert.deepEqual(queue.forSession(root,sessions[1]),[]);
  const listSource=readFileSync(new URL('../entry/src/main/ets/components/AgentListPage.ets',import.meta.url),'utf8');
  const lifecycle=['reloadDecisions','retireDecisions'].map(name=>listSource.match(new RegExp('^  private '+name+'\\([\\s\\S]+?^  \\}','m'))[0]);
  const List=new Function('return '+stripTypeScriptTypes('class List {'+lifecycle.join('\n')+'}'))();
  const rendered=Object.assign(new List(),{active:true,compactRoot:true,externalSearchControls:true,decisions:queue,workspace,model:root});
  rendered.reloadDecisions();rendered.retireDecisions();
  assert.equal(queue.forSession(root,sessions[0])[0].request.id,'ix-asked','returning to repository mode leaves the shared snapshot live');
  const last=page.searchCards;
  queue.clear();await queue.reload(root);
  assert.equal(page.searchCards,last,'an owner change or a closed page releases its snapshot subscription');
});

test('filters and child-only searches keep the main session and open the matching child underneath it',async()=>{
  const main=agent('main',{state:'idle'}), side=agent('side',{title:'Branch discussion',parent_agent_id:'main',state:'needs_you'}),
    codex=agent('delegate',{title:'Review snapshots',parent_session_id:'side',root_session_id:'main',is_subagent:true}),
    orphan=agent('orphan',{title:'Branch discussion',parent_agent_id:'elsewhere'}),
    embedded=agent('review',{subagents:[{id:'local',session_id:'review@local',description:'Inspect byte length',running:true}]});
  const {workspace}=await opened({sessions:[main,side,codex,orphan,embedded]});
  const ids=()=>workspace.visibleRows().map(row=>row.id);
  assert.ok(ids().includes('main') && ids().includes('orphan'));
  assert.ok(!ids().includes('side') && !ids().includes('delegate'));
  assert.equal(workspace.relations.root(codex).id,'main');
  workspace.toggleFamily(main);
  assert.deepEqual(new Set(ids().slice(ids().indexOf('main')+1,ids().indexOf('main')+3)),new Set(['side','delegate']));
  workspace.toggleFamily(main); assert.ok(!ids().includes('side'));
  workspace.setQuickFilter('needsYou');assert.deepEqual(ids(),['main']);
  workspace.setQuickFilter('all');workspace.setSearch('snapshots');assert.deepEqual(ids(),['main']);
  workspace.toggleFamily(main);assert.deepEqual(ids(),['main','delegate']);
  workspace.setSearch('byte length');assert.deepEqual(ids(),['review']);
  workspace.toggleFamily(embedded);assert.deepEqual(ids(),['review','review@local']);
  const child=workspace.visibleRows()[1]; assert.equal(child.data().read_only,true); assert.equal(workspace.relations.root(child).id,'review');
});
test('active children stay under one parent as their status, activity timestamps and arrival order change', async () => {
  const parent = agent('parent', {state:'idle', status:'done', space_name:'Parent project'});
  const child = (id, started, state='working', updated=started) => agent(id, {
    parent_session_id:'parent', state, status:state, space_name:'Child metadata',
    created_at:'2026-11-11T10:00:'+started+'Z', updated_at:'2026-11-11T10:01:'+updated+'Z'
  });
  const {workspace,client} = await opened({sessions:[child('second','02'),parent,child('first','01')]});
  const ids = () => workspace.visibleRows().map(r => r.id);
  workspace.setQuickFilter('working');
  assert.deepEqual(ids(), ['parent']);
  assert.equal(workspace.filterCounts.working,1,'two working children produce one matching family');
  workspace.toggleFamily(parent);
  assert.deepEqual(ids(), ['parent','first','second']);
  client.sessions = [child('second','02','working','59'),child('new','00'),child('first','01','unread','50'),parent];
  workspace.update(client);
  assert.deepEqual(ids(), ['parent','first','second','new'], 'existing rows keep position, a newly reported child appends');
  assert.deepEqual([workspace.filterCounts.working,workspace.filterCounts.unread],[1,1]);
  assert.equal(workspace.visibleRows()[1].state,'unread');
  for (let tick=0; tick<6; tick++) {
    const later=String(30+tick);
    const siblings=[child('first','01','unread',later),child('second','02','working',later),child('new','00','working',later)];
    client.sessions=tick%2 ? [parent,...siblings] : [...siblings.reverse(),parent];
    workspace.update(client);
    assert.deepEqual(ids(), ['parent','first','second','new']);
  }
  workspace.setQuickFilter('unread');
  assert.deepEqual(ids(), ['parent','first','second','new']);
  assert.deepEqual(workspace.unreadShownRows.map(row => row.id), ['first'], 'the unread inventory retains the matching child');
  workspace.toggleFamily(parent);
  workspace.setGroupingMode('space');
  assert.deepEqual(workspace.groups.flatMap(g=>g.memberIds), [coreRowId(parent)]);
});

test('relations isolate machines, Hubs and managers and keep cycles and unrelated forks independent',async()=>{
  const {SessionRelations}=await import('../entry/src/main/ets/models/SessionRelations.ets');
  const rows=[agent('root'),agent('foreign',{parent_session_id:'root',machine_id:'other'}),agent('otherOwner',{parent_session_id:'root',manager:'different'}),
    agent('side',{parent_agent_id:'root'}),agent('a',{parent_session_id:'b'}),agent('b',{parent_session_id:'a'}),agent('fork',{forked_from_id:'root'}),
    agent('waiting',{asking_parent_session_id:'root',state:'needs_you'})];
  rows[3].group='hub-two';
  const graph=new SessionRelations(rows);
  assert.deepEqual(graph.children(rows[0]).map(r=>r.id),['waiting']);
  for(const r of rows.slice(1,7)) assert.equal(graph.root(r),undefined);
});
test('a legacy managerless family resolves the same scoped key as the native filter', async () => {
  const root = agent('root',{manager:'',state:'idle'}), leaf = agent('leaf',{manager:'',parent_session_id:'root'});
  root.group = leaf.group = 'team';
  assert.equal(coreRowId(leaf),'team|m1/leaf');
  const {workspace} = await opened({sessions:[root,leaf]});
  workspace.setQuickFilter('working');
  assert.deepEqual(workspace.visibleRows().map(row=>row.id),['root']);
  workspace.toggleFamily(root);
  assert.deepEqual(workspace.visibleRows().map(row=>row.id),['root','leaf']);
});

test('Claude workflow transcripts are searchable, read-only and deduplicated against ordinary agents and full sessions', async () => {
  const parent = agent('main', {
    subagents: [{id:'regular', session_id:'main@regular', description:'Regular child', running:false}],
    workflows: [{run_id:'wf_one', agents:[
      {id:'review', session_id:'main@review', label:'Review schema', status:'running'},
      {id:'regular', session_id:'main@regular', label:'Duplicate child'},
      {id:'full', session_id:'main@full', label:'Duplicate full row'},
      {id:'other', session_id:'elsewhere@other', label:'Unrelated record'}
    ]}]
  });
  const full = agent('main@full', {title:'Registered child'});
  const {workspace} = await opened({sessions:[parent, full]});
  const children = workspace.relations.children(parent);
  assert.deepEqual(children.map(row => row.id).sort(), ['main@full','main@regular','main@review']);
  assert.equal(children.find(row => row.id === full.id), full);
  assert.equal(workspace.relations.root(full), parent, 'the confirmed parent roster supplies a missing backlink on a full row');
  workspace.setSearch('Review schema');
  assert.deepEqual(workspace.visibleRows().map(row => row.id), ['main']);
  workspace.toggleFamily(parent);
  const [,review] = workspace.visibleRows();
  assert.equal(review.id, 'main@review');
  assert.equal(review.state, 'working');
  assert.equal(review.data().read_only, true);
  assert.deepEqual(review.data().capabilities, {read:true});
  assert.equal(workspace.relations.root(review).id, 'main');
});

test('offline search results retain their real state and respect machine, quick and readability filters', async () => {
  const main = agent('main');
  const old = {parent_agent_id:'main', title:'Find offline transcript', state:'offline', status:'offline'};
  const side = agent('side', {...old, capabilities:{read:true}});
  const {workspace} = await opened({sessions:[main, side, agent('other', {...old, machine_id:'m2'}),
    agent('denied', {...old, capabilities:{read:false}}), agent('hidden', {...old, hidden_by_directory:true})],
    machines:[machine('m1'),machine('m2')]});
  workspace.toggleFamily(main);
  assert.ok(workspace.visibleRows().includes(side));
  await workspace.setMachineFilter('m1');
  workspace.setSearch('Find offline transcript');
  for (const grouping of ['state','machine','space']) {
    workspace.setGroupingMode(grouping);
    assert.deepEqual(workspace.visibleRows().map(row => [row.id,row.state]), [['main','working'],['side','offline']]);
    workspace.selectRow(side);
    assert.equal(workspace.isSelected(side), true);
  }
  workspace.setQuickFilter('needsYou');
  assert.equal(workspace.visibleRows().length, 0);
  workspace.setQuickFilter('all');
  assert.equal(await workspace.togglePin(side), true);
  assert.deepEqual(workspace.visibleRows().map(row => row.id), ['side']);
});

test('pinned children have one direct entry, and unpinning puts them back under their main chat', async () => {
  const main = agent('main'), side = agent('side',{parent_agent_id:'main'}), task = agent('task',{parent_session_id:'main'});
  const {workspace,client} = await opened({sessions:[main,side,task]});
  workspace.toggleFamily(main);
  workspace.update(client, true);
  assert.equal(await workspace.togglePin(side), true);
  const pinned = () => workspace.groups.find(group => group.id === 'pinned')?.rows.map(row => row.id);
  assert.deepEqual(pinned(), ['side']);
  assert.deepEqual(workspace.foldedChildren(main).map(row => row.id), ['task']);
  assert.equal(workspace.visibleRows().filter(row => row.id === 'side').length, 1);
  workspace.toggleFamily(main);
  assert.ok(workspace.visibleRows().includes(side));
  assert.equal(await workspace.togglePin(side), true);
  assert.equal(pinned(), undefined);
  assert.ok(!workspace.visibleRows().includes(side));
  workspace.toggleFamily(main);
  assert.ok(workspace.visibleRows().includes(side));
});

test('cached child activity follows the connection of its own Hub and machine', async () => {
  const makeParent = (group,manager) => {
    const row = agent('main',{manager, state:'idle', status:'idle', workflows:[
      {agents:[{id:'worker',session_id:'main@worker',label:'Cached worker',running:true}]}
    ]});
    row.group = group;
    return row;
  };
  const disconnected = makeParent('hub-a','one'), online = makeParent('hub-b','two');
  const {client,workspace} = await opened({sessions:[disconnected,online]});
  const a = clientFixture().client, b = clientFixture().client;
  a.profile.id = 'hub-a'; a.profile.manager = 'one'; a.connected = false;
  b.profile.id = 'hub-b'; b.profile.manager = 'two';
  client.directoryOwners = () => [a,b];
  client.directoryOwnerFor = row => row.group === 'hub-a' ? a : b;
  workspace.setQuickFilter('working');
  assert.deepEqual(workspace.visibleRows().map(row => row.group), ['hub-b']);
  assert.equal(workspace.relations.find(disconnected).state, 'offline');
  assert.equal(workspace.relations.children(disconnected)[0].state, 'offline');
  a.connected = true;
  a.machines = [ResourceRow.from({id:'m1',manager:'one',online:false},'machine')];
  workspace.update(client);
  assert.deepEqual(workspace.visibleRows().map(row => row.group), ['hub-b']);
  a.machines = [machine('m1','personal','one')];
  workspace.update(client);
  assert.deepEqual(workspace.visibleRows().map(row => row.group).sort(), ['hub-a','hub-b']);
});

test('every path into a parent cycle stays standalone in any directory order', async () => {
  const {SessionRelations} = await import('../entry/src/main/ets/models/SessionRelations.ets');
  const a=agent('a',{parent_session_id:'b'}), b=agent('b',{parent_session_id:'a'});
  const viaA=agent('via-a',{parent_agent_id:'a'}), viaB=agent('via-b',{parent_session_id:'b'});
  const leaf=agent('leaf',{parent_session_id:'via-a'});
  for (const rows of [[a,b,viaA,viaB,leaf],[leaf,viaB,a,viaA,b],[viaA,a,b,leaf,viaB]]) {
    const graph=new SessionRelations(rows);
    for(const row of rows) { assert.equal(graph.root(row),undefined); assert.deepEqual(graph.children(row),[]); }
  }
});

test('history list publishes the exact owner archive used to navigate an archived family', async () => {
  const main=agent('arch-main',{archived:true,state:'offline',status:'offline'});
  const task=agent('arch-task',{archived:true,state:'offline',status:'offline',parent_session_id:'arch-main'});
  const {client,workspace}=await opened({sessions:[],history:[main,task]});
  client.features=['agent_session_archives'];
  await workspace.setHistory(true);
  workspace.toggleFold('state/idle');
  const listed = workspace.visibleRows()[0];
  assert.equal(listed.id, main.id);
  const {sessionRelations}=await import('../entry/src/main/ets/models/SessionRelations.ets');
  const detail=sessionRelations(client.archives.rows);
  const [child]=detail.children(listed);
  assert.equal(child.id, task.id);
  assert.equal(detail.root(child).key(), listed.key());
  assert.equal(client.sessions.length, 0);
});

test('archive refresh merges machines without reviving stale or foreign rows', async () => {
  const archive=new SessionArchive();
  const entry=(session_id,machine_id) => ({session_id,machine_id,archived:true,manager:'work'});
  let finishAll;
  const pending=archive.read(() => new Promise(resolve => {finishAll=resolve;}),'hub','work','',()=>true);
  await archive.read(async()=>({sessions:[entry('new','m1'),entry('wrong-machine','m2'),{...entry('foreign','m1'),manager:'other'}]}),
    'hub','work','m1',()=>true);
  finishAll({sessions:[entry('stale','m1'),entry('second','m2')]});
  await pending;
  assert.deepEqual(archive.rows.map(row => row.id).sort(), ['new','second']);
  await archive.read(async()=>({sessions:[]}),'hub','work','m1',()=>false);
  assert.deepEqual(archive.rows.map(row => row.id).sort(), ['new','second']);
  await archive.read(async()=>({sessions:[]}),'hub','work','m1',()=>true);
  assert.deepEqual(archive.rows.map(row => row.id), ['second']);
});

test('a folded side chat that needs you puts its parent in Needs you, the header counts and the chip, once', async () => {
  const main = agent('main', { state: 'idle', status: 'idle', machine_id: 'm2' });
  const side = agent('side', { title: 'Branch discussion', parent_agent_id: 'main', state: 'needs_you', status: 'needs_you', machine_id: 'm2' });
  const { workspace } = await opened({ sessions: [agent('busy'), main, side], machines: [machine('m1'), machine('m2')] });
  assert.equal(workspace.familyState(main), 'needs_you');
  assert.equal(workspace.counts.needsYou, 1, 'one family, one number');
  assert.deepEqual(workspace.groups.find((group) => group.id === 'state/needs').rows.map((row) => row.id), ['main']);
  workspace.setGroupingMode('machine');
  const computer = workspace.groups.find((group) => group.id === 'machine/work|m2');
  workspace.toggleFold(computer.id);
  const needs = workspace.groups[0];
  assert.equal(needs.id, 'state/needs');
  assert.deepEqual(needs.rows.map((row) => row.id), ['main'], 'the parent row, never the folded child as well');
  assert.equal(workspace.counts.needsYou, needs.rows.length);
  assert.equal(workspace.groups.find((group) => group.id === 'machine/work|m2').stateCounts.needs_you, 1);
  workspace.toggleFamily(main);
  assert.deepEqual(workspace.displayRows(needs).map((row) => row.id), ['main'], 'an opened family does not open inside Needs you');
  workspace.setQuickFilter('needsYou');
  assert.equal(workspace.familyState(main), 'needs_you');
  assert.deepEqual(workspace.groups[0].rows.map((row) => row.id), ['main']);
});

test('folded rows use the most urgent manager view, preserve parent attention and match children individually', async () => {
  const view = (phase, kind, rank) => ({ phase, reason: { kind }, rank });
  const main = agent('root', { state: 'needs_you', view: view('idle', 'seen', 40) });
  const child = agent('side', { parent_agent_id: 'root', state: 'idle', view: view('error', 'restart_interrupted', 10) });
  const { workspace } = await opened({ sessions: [main, child] });
  assert.deepEqual(workspace.groups.find(group => group.id === 'state/error').rows.map(row => row.id), ['root']);
  assert.equal(workspace.familyView(main).phase, 'error');
  assert.equal(workspace.sessionDisplayView(main).phase, 'idle');
  assert.equal(workspace.sessionDisplayView(child).phase, 'error');
  const urgent = agent('root', { view: { ...view('needs_you', 'terminal_dialog', 0), counted: true } });
  const { workspace: waiting } = await opened({ sessions: [urgent, child] });
  assert.equal(waiting.familyView(urgent).reason.kind, 'terminal_dialog');
  assert.deepEqual(waiting.groups.find(group => group.id === 'state/needs').rows.map(row => row.id), ['root']);
});

test('Interrupt is offered on a running or waiting turn its source can stop, and posts the existing route', async () => {
  const running = agent('run');
  const waiting = agent('wait', { state: 'needs_you', status: 'needs_you' });
  const idle = agent('rest', { state: 'idle', status: 'idle' });
  const refused = agent('refused', { source_kind: 'claude_desktop', capabilities: { read: true, send: true, interrupt: false } });
  const allowed = agent('allowed', { source_kind: 'claude_desktop', capabilities: { read: true, send: true, interrupt: true } });
  const locked = agent('locked', { read_only_reason: 'history' });
  const { workspace, state } = await opened({ sessions: [running, waiting, idle, refused, allowed, locked] });
  assert.deepEqual([running, waiting, idle, refused, allowed, locked].map((row) => workspace.canInterrupt(row)),
    [true, true, false, false, true, false]);
  state.calls.length = 0;
  assert.equal(await workspace.interrupt(idle), false);
  assert.equal(await workspace.interrupt(running), true);
  assert.deepEqual(state.calls.filter((call) => call.path.includes('/sessions/')).map((call) => [call.method, call.path, call.body]), [
    ['POST', '/api/v1/sessions/m1/run/interrupt', {}]
  ]);
  state.blocked.add('/api/v1/sessions/m1/wait/interrupt');
  assert.equal(await workspace.interrupt(waiting), false, 'a request already in flight is not sent twice');
});

test('a large confirmed unread batch bounds concurrent requests and counts every accepted row', async () => {
  const sessions = Array.from({ length: 11 }, (_, index) =>
    agent('sample-' + index, { state: 'unread', status: 'done' }));
  const { workspace, state } = await opened({ sessions });
  workspace.setQuickFilter('unread');
  let inFlight = 0, peak = 0;
  state.request = async call => {
    if (!call.path.endsWith('/seen')) return undefined;
    inFlight++;
    peak = Math.max(peak, inFlight);
    await new Promise(resolve => setImmediate(resolve));
    inFlight--;
    return { ok: true };
  };
  assert.equal(await workspace.markAllSeen(), sessions.length);
  assert.equal(peak, 4);
  assert.equal(workspace.unreadToMark().length, 0);
});

test('Mark all as read resolves the unread members of a collapsed family', async () => {
  const parent = agent('parent', { state:'idle', status:'done' });
  const child = id => agent(id, { parent_session_id:parent.id, state:'unread', status:'done' });
  const { workspace, state } = await opened({ sessions:[parent, child('first'), child('second')] });
  workspace.setQuickFilter('unread');
  assert.deepEqual(workspace.visibleRows().map(row => row.id), ['parent']);
  assert.equal(workspace.filterCounts.unread, 1);
  const targets = workspace.unreadToMark();
  assert.deepEqual(targets.map(row => row.id).sort(), ['first', 'second']);
  state.calls.length = 0;
  assert.equal(await workspace.markAllSeen(targets), 2);
  assert.deepEqual(state.calls.filter(call => call.method === 'POST').map(call => call.path).sort(),
    ['/api/v1/sessions/m1/first/seen', '/api/v1/sessions/m1/second/seen']);
});

test('Mark all as read under Unread marks every listed row at once and puts back a row the hub refuses', async () => {
  const first = agent('first', { state: 'unread', status: 'done' });
  const second = agent('second', { state: 'unread', status: 'done', machine_id: 'm2' });
  const quiet = agent('keep-muted', { state: 'unread', status: 'done' });
  const { workspace, state } = await opened({ sessions: [first, second, quiet, agent('busy')], machines: [machine('m1'), machine('m2')] });
  assert.deepEqual(workspace.unreadToMark(), [], 'only under the Unread filter');
  workspace.setGroupingMode('machine');
  workspace.setQuickFilter('unread');
  workspace.toggleFold('machine/work|m2');
  assert.equal(workspace.visibleRows().some((row) => row.id === 'second'), false);
  assert.deepEqual(workspace.unreadToMark().map((row) => row.id).sort(), ['first', 'second'], 'a folded group counts; a muted row does not');
  assert.equal(workspace.counts.unread, 2, 'the chip counts the same rows');

  let release; const held = new Promise((resolve) => { release = resolve; });
  state.request = async (call) => {
    if (!call.path.endsWith('/seen')) return undefined;
    await held;
    if (call.path.includes('/second/')) throw new Error('refused');
    return { ok: true };
  };
  state.calls.length = 0;
  const done = workspace.markAllSeen();
  assert.equal(workspace.counts.unread, 0, 'the rows leave Unread before the hub answers');
  assert.deepEqual(workspace.unreadToMark(), []);
  assert.equal(workspace.busy, true);
  release();
  assert.equal(await done, 1, 'only the accepted row counts as read');
  assert.deepEqual(state.calls.map((call) => [call.method, call.path]).sort(), [
    ['POST', '/api/v1/sessions/m1/first/seen'], ['POST', '/api/v1/sessions/m2/second/seen']
  ]);
  assert.equal(workspace.latestSourceRows.find((row) => row.id === 'first').state, 'idle');
  assert.equal(workspace.latestSourceRows.find((row) => row.id === 'second').state, 'unread', 'the refused row comes back');
  assert.equal(workspace.counts.unread, 1);
  assert.equal(workspace.error, 'failed');
  assert.equal(workspace.busy, false);
});

test('Collapse all folds every group but Needs you, Expand all opens them with Idle, and neither acts during search', async () => {
  const sessions = [agent('w1'), agent('n1', { state: 'needs_you', status: 'needs_you', machine_id: 'm2' }),
    agent('i1', { state: 'idle', status: 'idle' }), agent('u1', { state: 'unread', status: 'done', machine_id: 'm2' })];
  const { workspace } = await opened({ sessions, machines: [machine('m1'), machine('m2')] });
  workspace.setGroupingMode('machine');
  assert.equal(workspace.groups[0].id, 'state/needs');
  assert.equal(workspace.canFoldAll(false), false, 'nothing is folded yet');
  workspace.foldAll(true);
  assert.deepEqual(workspace.groups.filter((group) => group.id !== 'state/needs').map((group) => group.folded), [true, true]);
  assert.deepEqual(workspace.groups[0].rows.map((row) => row.id), ['n1'], 'Needs you stays open');
  assert.equal(workspace.canFoldAll(true), false);
  assert.equal(workspace.canFoldAll(false), true);

  workspace.setGroupingMode('state');
  const byStatus = (id) => workspace.groups.find((group) => group.id === id);
  assert.equal(byStatus('state/idle').folded, true, 'Idle folds by default');
  workspace.foldAll(false);
  assert.equal(workspace.groups.every((group) => !group.folded), true, 'Expand all opens Idle too');
  workspace.foldAll(true);
  assert.equal(byStatus('state/needs').folded, false, 'By Status keeps its Needs you group open');
  assert.equal(byStatus('state/idle').folded, true);
  assert.equal(byStatus('state/working').folded, true);

  workspace.setSearch('w1');
  assert.equal(workspace.canFoldAll(true), false);
  assert.equal(workspace.canFoldAll(false), false);
});

test('the quick filter chips leave out a muted row that is unread or working, as the filters list it (iOS filterCounts)', async () => {
  const sessions = [agent('first', { state: 'unread', status: 'done' }), agent('keep-muted', { state: 'unread', status: 'done' }),
    agent('busy'), agent('muted-busy', { space_name: 'space' }), agent('ask', { state: 'needs_you', status: 'needs_you', space_name: 'space' })];
  const { workspace } = await opened({ sessions });
  assert.equal(workspace.isMuted(sessions[3]), true, 'muted through its space');
  assert.deepEqual([workspace.counts.unread, workspace.counts.working, workspace.counts.needsYou], [1, 1, 1], 'a muted row that needs you still counts');
  for (const quick of ['unread', 'working']) {
    workspace.setQuickFilter(quick);
    assert.equal(workspace.visibleRows().length, workspace.counts[quick], quick + ': the chip says what the filter lists');
  }
  workspace.setSearch('Agent first');
  assert.equal(workspace.counts.unread, 1);
});

test('Collapse all and Expand all fold the To-do and Direction sections and stay off in Recently Used', async () => {
  const { workspace } = await opened({ sessions: [agent('w1'), agent('i1', { state: 'idle', status: 'idle' })], machines: [machine('m1')] });
  workspace.supportsTodos = true;
  workspace.setGroupingMode('recent');
  assert.equal(workspace.groupingMode, 'recent');
  assert.deepEqual([workspace.canFoldAll(true), workspace.canFoldAll(false)], [false, false], 'nothing in Recently Used folds');

  workspace.setGroupingMode('todo');
  assert.equal(workspace.groupingMode, 'todo');
  const sections = [{ key: 'todo/a', folded: false }, { key: 'todo/b', folded: true }];
  assert.deepEqual([workspace.canFoldAll(true, sections), workspace.canFoldAll(false, sections)], [true, true]);
  workspace.foldAll(true, sections);
  assert.deepEqual(sections.map((section) => workspace.groupingFolded(section.key, section.folded)), [true, true]);
  assert.equal(workspace.canFoldAll(true, sections), false, 'everything is folded');
  workspace.foldAll(false, sections);
  assert.deepEqual(sections.map((section) => workspace.groupingFolded(section.key, section.folded)), [false, false],
    'Expand all opens a section folded by default too');
  assert.equal(workspace.canFoldAll(false, sections), false);
  assert.equal(workspace.folded.filter((entry) => entry.includes('todo/')).length, 2, 'one entry per section');
  workspace.setSearch('w');
  assert.equal(workspace.canFoldAll(true, sections), false, 'not during search');
});

test('Wave 63 R2: stale seen receipts preserve newer unread (markSeen & markAllSeen) and promoteUnread encodes body', async () => {
  const row1 = agent('s1', { state: 'unread', status: 'done', updated_at: '2026-12-19T06:00:00Z', background_unread: true, agent_introduced: true });
  const row2 = agent('s2', { state: 'unread', status: 'done', updated_at: '2026-12-19T06:00:00Z' });
  const calls = [];
  const { workspace, client, repo } = await opened({ sessions: [row1, row2] });
  const prevCall = repo.call.bind(repo);
  repo.call = async (path, method, body) => {
    calls.push({ path, method, body });
    if (path.endsWith('/s1/seen') || path.endsWith('/s2/seen')) {
      return { ok: true, recorded: false };
    }
    return prevCall(path, method, body);
  };
  client.hideAgentIntroducedUnread = true;
  client.broadHideAgentIntroducedUnread = false;
  client.hasAnyQuietUnreadActive = () => true;
  client.isSelectiveOnlyUnread = () => true;

  // Stale markSeen returning recorded: false leaves row unread.
  assert.equal(await workspace.markSeen(row1), false);
  assert.equal(workspace.latestSourceRows.find((r) => r.id === 's1')?.state, 'unread');

  // Stale markAllSeen returning recorded: false restores rows and returns 0 marked.
  workspace.setQuickFilter('unread');
  assert.equal(await workspace.markAllSeen([row2]), 0);
  assert.equal(workspace.latestSourceRows.find((r) => r.id === 's2')?.state, 'unread');

  // Promote action calls /unread-promote with { promoted: true }.
  assert.equal(workspace.canPromoteUnread(row1), true);
  assert.equal(await workspace.promoteUnread(row1, true), true);
  assert.ok(calls.some((c) => c.path.endsWith('/s1/unread-promote') && c.body?.promoted === true));
});

test('Wave 63 R3: foreign owner drop, selective unpromote guard, >12 promote rows, and mid-flight T2 single/mixed bulk seen', async () => {
  // 1. Selective-only ordinary foreground agent must NOT offer Return to quiet; broad-hide allows absent marker.
  const fgAgent = agent('fg', { state: 'unread', status: 'done', agent_introduced: true, background_unread: false });
  const quietRows = Array.from({ length: 15 }, (_, i) =>
    agent(`q${i}`, { state: 'unread', status: 'done', background_unread: true })
  );
  const mutedQuiet = agent('qm', { state: 'unread', status: 'done', background_unread: true });
  const { workspace, client } = await opened({ sessions: [fgAgent, ...quietRows, mutedQuiet] });
  client.hideAgentIntroducedUnread = true;
  client.broadHideAgentIntroducedUnread = false;
  client.hasAnyQuietUnreadActive = () => true;
  const mutedKey = workspace.sessionKey(mutedQuiet);
  workspace.mutesSessions = [mutedKey];
  const savedPrefs = workspace.preferences.get(client.scope());
  if (savedPrefs) savedPrefs.mutesSessions = [mutedKey];
  assert.equal(workspace.canUnpromoteUnread(fgAgent), false);
  const candidates = workspace.unreadPromoteCandidates();
  assert.equal(candidates.length, 15, 'must not truncate candidates at 12 and must exclude muted rows');
  client.broadHideAgentIntroducedUnread = true;
  assert.equal(workspace.canUnpromoteUnread(fgAgent), true);

  // 2. Foreign directory row resolves initially, then owner disappears before promoteUnread -> 0 POSTs.
  const foreignRow = agent('f1', { state: 'unread', status: 'done', background_unread: true });
  foreignRow.group = 'foreign-hub';
  const calls = [];
  const fEnv = await opened({ sessions: [foreignRow] });
  fEnv.client.hideAgentIntroducedUnread = true;
  fEnv.client.broadHideAgentIntroducedUnread = false;
  fEnv.client.hasAnyQuietUnreadActive = () => true;
  let foreignOwnerPresent = true;
  const origRepoCall = fEnv.repo.call.bind(fEnv.repo);
  fEnv.repo.call = async (path, method, body) => {
    calls.push({ path, method, body });
    return origRepoCall(path, method, body);
  };
  const origOwnerFor = fEnv.client.directoryOwnerFor.bind(fEnv.client);
  fEnv.client.directoryOwnerFor = (row) => {
    if (row.group === 'foreign-hub') return foreignOwnerPresent ? origOwnerFor(row) : undefined;
    return origOwnerFor(row);
  };
  assert.equal(fEnv.workspace.canPromoteUnread(foreignRow), true);
  foreignOwnerPresent = false;
  assert.equal(await fEnv.workspace.promoteUnread(foreignRow, true), false);
  assert.equal(calls.filter((c) => c.path.includes('unread-promote')).length, 0);

  // 3. Single markSeen preserves exact newer T2 snapshot even if server returns recorded: true & refresh rejects.
  const t1 = agent('s-t1', { state: 'unread', status: 'done', title: 'Old T1 Title', updated_at: '2026-12-19T06:00:00Z' });
  const t2 = agent('s-t1', { state: 'unread', status: 'done', title: 'Newer T2 Title', updated_at: '2026-12-19T06:05:00Z' });
  const sEnv = await opened({ sessions: [t1] });
  let resolveSingle;
  const sPrev = sEnv.repo.call.bind(sEnv.repo);
  sEnv.repo.call = async (path, method, body) => {
    if (path.endsWith('/s-t1/seen')) {
      return new Promise((r) => { resolveSingle = r; });
    }
    if (path === '/api/v1/sessions') throw new Error('refresh_failed');
    return sPrev(path, method, body);
  };
  sEnv.client.refreshDirectory = async () => { throw new Error('refresh_failed'); };
  const singleP = sEnv.workspace.markSeen(t1);
  sEnv.workspace.latestSourceRows = [t2];
  resolveSingle({ ok: true, recorded: true });
  assert.equal(await singleP, false);
  const singleAfter = sEnv.workspace.latestSourceRows.find((r) => r.id === 's-t1');
  assert.equal(singleAfter?.state, 'unread');
  assert.equal(singleAfter?.title, 'Newer T2 Title');
  assert.equal(singleAfter?.readData().updated_at, '2026-12-19T06:05:00Z');

  // 4. Mixed bulk markAllSeen: 1 ok (-> idle), 1 stale, 1 error, 1 T2 mid-flight (exact T2 preserved even if refresh rejects).
  const bOk = agent('b-ok', { state: 'unread', status: 'done', updated_at: '2026-12-19T06:00:00Z' });
  const bStale = agent('b-stale', { state: 'unread', status: 'done', updated_at: '2026-12-19T06:00:00Z' });
  const bErr = agent('b-err', { state: 'unread', status: 'done', updated_at: '2026-12-19T06:00:00Z' });
  const bAdv = agent('b-adv', { state: 'unread', status: 'done', title: 'Old Bulk Title', updated_at: '2026-12-19T06:00:00Z' });
  const bAdvT2 = agent('b-adv', { state: 'unread', status: 'done', title: 'Bulk T2 Title', updated_at: '2026-12-19T06:09:00Z' });
  const bEnv = await opened({ sessions: [bOk, bStale, bErr, bAdv] });
  bEnv.workspace.setQuickFilter('unread');
  let resolveAdv;
  const bPrev = bEnv.repo.call.bind(bEnv.repo);
  bEnv.repo.call = async (path, method, body) => {
    if (path.endsWith('/b-ok/seen')) return { ok: true, recorded: true };
    if (path.endsWith('/b-stale/seen')) return { ok: true, recorded: false };
    if (path.endsWith('/b-err/seen')) throw new Error('boom');
    if (path.endsWith('/b-adv/seen')) return new Promise((r) => { resolveAdv = r; });
    return bPrev(path, method, body);
  };
  bEnv.client.refreshDirectory = async () => { throw new Error('bulk_refresh_failed'); };
  const bulkP = bEnv.workspace.markAllSeen([bOk, bStale, bErr, bAdv]);
  bEnv.workspace.latestSourceRows = bEnv.workspace.latestSourceRows.map((r) => (r.id === 'b-adv' ? bAdvT2 : r));
  resolveAdv({ ok: true, recorded: true });
  assert.equal(await bulkP, 1);
  assert.equal(bEnv.workspace.latestSourceRows.find((r) => r.id === 'b-ok')?.state, 'idle');
  assert.equal(bEnv.workspace.latestSourceRows.find((r) => r.id === 'b-stale')?.state, 'unread');
  assert.equal(bEnv.workspace.latestSourceRows.find((r) => r.id === 'b-err')?.state, 'unread');
  const bulkAdvAfter = bEnv.workspace.latestSourceRows.find((r) => r.id === 'b-adv');
  assert.equal(bulkAdvAfter?.state, 'unread');
  assert.equal(bulkAdvAfter?.title, 'Bulk T2 Title');
  assert.equal(bulkAdvAfter?.readData().updated_at, '2026-12-19T06:09:00Z');
});

test('Wave 63 R5 (Astra R4-P2-02): mixed-owner quiet projection matches per-row promotion eligibility', async () => {
  function makeForeignOwner(id, manager, flags) {
    const mac = machine('mf-' + id, 'personal', manager);
    mac.group = id;
    const fRepo = {
      async call(path) {
        if (path === '/api/v1/pins') return { spaces: [], sessions: [] };
        if (path === '/api/v1/mutes') return { spaces: [], sessions: [], allowed: [] };
        return { ok: true };
      }
    };
    return {
      connected: true,
      demo: false,
      profile: { id, manager },
      features: [],
      machines: [mac],
      hideAgentIntroducedUnread: flags.anyQuiet,
      broadHideAgentIntroducedUnread: flags.broad,
      hasAnyQuietUnreadActive: () => flags.anyQuiet,
      scope: () => id + ':' + manager,
      connectionGeneration: () => 1,
      owns: (g, s) => g === 1 && s === id + ':' + manager,
      operationBlocked: () => false,
      target: (row) => JSON.stringify([id + ':' + manager, row.kind, row.machine, row.id]),
      machineName: (mid) => mid,
      repo: () => fRepo
    };
  }

  async function runCase(rootFlags, foreignFlags) {
    const rootLegacy = agent('root-leg', { state: 'unread', status: 'done', agent_introduced: true });
    const fLegacy = agent('f-leg', { state: 'unread', status: 'done', agent_introduced: true });
    fLegacy.group = 'hub-b'; fLegacy.machine = 'mf-hub-b'; fLegacy.manager = 'mgr-b';
    const fExplicit = agent('f-exp', { state: 'unread', status: 'done', background_unread: true });
    fExplicit.group = 'hub-b'; fExplicit.machine = 'mf-hub-b'; fExplicit.manager = 'mgr-b';
    const foreign = makeForeignOwner('hub-b', 'mgr-b', foreignFlags);

    const env = await opened({ sessions: [rootLegacy, fLegacy, fExplicit] });
    env.client.profile.id = 'hub-a';
    env.client.hideAgentIntroducedUnread = rootFlags.anyQuiet;
    env.client.broadHideAgentIntroducedUnread = rootFlags.broad;
    env.client.hasAnyQuietUnreadActive = () => rootFlags.anyQuiet;
    env.client.directoryOwners = () => [env.client, foreign];
    env.client.directoryOwnerFor = (row) => (row.group === 'hub-b' ? foreign : env.client);
    env.client.directorySessions = [rootLegacy, fLegacy, fExplicit];
    env.client.directoryReady = true;
    env.workspace.update(env.client);
    env.workspace.setQuickFilter('unread');
    const visibleIds = new Set(env.workspace.visibleRows().map((r) => r.id));
    return {
      visibleIds,
      promoteRootLegacy: env.workspace.canPromoteUnread(rootLegacy),
      promoteForeignLegacy: env.workspace.canPromoteUnread(fLegacy),
      promoteForeignExplicit: env.workspace.canPromoteUnread(fExplicit)
    };
  }

  // 1. Root broad / foreign selective-only.
  const c1 = await runCase({ anyQuiet: true, broad: true }, { anyQuiet: true, broad: false });
  assert.equal(c1.visibleIds.has('root-leg'), false);
  assert.equal(c1.promoteRootLegacy, true);
  assert.equal(c1.visibleIds.has('f-leg'), true);
  assert.equal(c1.promoteForeignLegacy, false);
  assert.equal(c1.visibleIds.has('f-exp'), false);
  assert.equal(c1.promoteForeignExplicit, true);

  // 2. Root selective-only / foreign broad.
  const c2 = await runCase({ anyQuiet: true, broad: false }, { anyQuiet: true, broad: true });
  assert.equal(c2.visibleIds.has('root-leg'), true);
  assert.equal(c2.promoteRootLegacy, false);
  assert.equal(c2.visibleIds.has('f-leg'), false);
  assert.equal(c2.promoteForeignLegacy, true);
  assert.equal(c2.visibleIds.has('f-exp'), false);
  assert.equal(c2.promoteForeignExplicit, true);

  // 3. Root inactive / foreign selective-only.
  const c3 = await runCase({ anyQuiet: false, broad: false }, { anyQuiet: true, broad: false });
  assert.equal(c3.visibleIds.has('root-leg'), true);
  assert.equal(c3.promoteRootLegacy, false);
  assert.equal(c3.visibleIds.has('f-leg'), true);
  assert.equal(c3.promoteForeignLegacy, false);
  assert.equal(c3.visibleIds.has('f-exp'), false);
  assert.equal(c3.promoteForeignExplicit, true);
});
