import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {registerHooks,stripTypeScriptTypes} from 'node:module';
import test from 'node:test';
import {coreHelper,hostAgentViews} from './agent-view-core.mjs';

registerHooks({
  resolve(specifier,context,next) {
    if (context.parentURL?.includes('/entry/src/main/ets/models/') && specifier.startsWith('./') && !/\.[a-z]+$/i.test(specifier))
      return {url:new URL(specifier+'.ets',context.parentURL).href,shortCircuit:true};
    return next(specifier,context);
  },
  load(url,context,next) {
    if (!url.endsWith('.ets')) return next(url,context);
    const source=readFileSync(new URL(url),'utf8').replace(/@ObservedV2\s*/g,'').replace(/@Trace\s+/g,'');
    return {format:'module',source:stripTypeScriptTypes(source),shortCircuit:true};
  }
});
const {ResourceRow}=await import('../entry/src/main/ets/models/Wire.ets');
const {agentAttentionCards,assistantQuestionEvidenceRows,waitingAgentBadge}=await import('../entry/src/main/ets/models/AgentAttention.ets');
const {AgentViewCore}=await import('../entry/src/main/ets/models/AgentViews.ets');
const needsYou=JSON.parse(readFileSync(new URL('../../spec/fixtures/needs-you/cases.json',import.meta.url),'utf8'));
const agentView=JSON.parse(readFileSync(new URL('../../spec/fixtures/agent-view/cases.json',import.meta.url),'utf8'));
const withCore={skip:coreHelper ? false : 'set PERSONA_CORE_HOST_REPLAY for the core fallback'};
const noCore=()=>{ throw new Error('every session carries its view'); };

test('Needs You routes manager ask_user evidence to another Assistant chat in the current scope', () => {
  const context = { fallback: 'One region.', sections: [{ items: [{ type: 'text', text: 'One region' }] }] };
  const question = {
    id: 'question', machine_id: 'test-node', session_id: 'side-chat', kind: 'question',
    tool_name: 'ask_user', questions: [{ question: 'Roll out now?' }], context_view: context
  };
  const cards = agentAttentionCards([
    { manager: 'another-manager', interaction: question },
    { manager: 'owner', interaction: question },
    { ...question, id: 'main', session_id: 'main-chat' },
    { ...question, id: 'agent', session_id: 'agent-chat' },
    { ...question, id: 'foreign', session_id: 'foreign-chat' },
    { ...question, id: 'held', delegating: true },
    { ...question, id: 'hidden', hidden_by_directory: true },
    { ...question, id: 'resolved', status: 'resolved' },
    { ...question, id: 'expired', expires_at: '2020-01-01T00:00:00Z' },
    { ...question, id: 'permission', kind: 'permission' },
    { ...question, id: 'private', private: true },
    { ...question, id: 'mirror', mirror_of: 'question' },
    { ...question, id: 'invalid', context_view: { sections: [] } },
    { ...question, id: 'runtime', tool_name: 'AskUserQuestion' }
  ], 'owner');
  const chat = (id, kind = 'conversation', group = 'my-hub') => {
    const row = ResourceRow.from({ id, machine_id: 'test-node', session_id: id, title: 'Release planning', assistant: true }, kind);
    row.group = group;
    row.manager = 'owner';
    return row;
  };
  const primary = chat('main-chat'), side = chat('side-chat');
  const evidence = assistantQuestionEvidenceRows(cards,
    [primary, side, chat('agent-chat', 'session'), chat('foreign-chat', 'conversation', 'other-hub')], primary, 'my-hub', 'owner');
  assert.deepEqual(evidence.map(({ row, card }) => [row, card.id, card.contextQuestion, card.contextView]),
    [[side, 'question', 'Roll out now?', context]]);
});

function badge(example,views) {
  const {sessions,interactions,mutes,quiet}=example.input;
  const rows=sessions.map(s=>{
    const view=views?.find(v=>v.id===s.machine_id+'/'+s.session_id)?.view;
    return ResourceRow.from(view ? {...s,view} : s,'session');
  });
  const todos=[ResourceRow.from({id:'quiet',quiet:true,agents:quiet.map(key=>{const [machine_id,session_id]=key.split('/');return {machine_id,session_id};})},'todo')];
  const muted=row=>{const key=row.machine+'/'+row.id,space=row.machine+'/'+row.data().space_name;
    return mutes.sessions.includes(key) || !mutes.allowed.includes(key) && mutes.spaces.includes(space);};
  return waitingAgentBadge(rows,todos,agentAttentionCards(interactions,'owner'),'group','owner',muted,true);
}

// The manager's views of the same inputs (spec/fixtures/agent-view): the badge counts only `counted` sessions and
// the cards no session stands for.
for (const example of needsYou.cases) test('the home badge reads the manager\'s views in the shared Needs You case '+example.name,()=>{
  AgentViewCore.fallback=noCore;
  const views=agentView.cases.find(c=>c.name===example.name);
  assert.ok(views,'agent-view carries every needs-you case');
  assert.equal(badge(example,views.expected.views),example.expected.badge);
});

// An older manager sends no view: the shared core's fallback decides, never ArkTS.
for (const example of needsYou.cases) test('an older manager\'s badge comes from the core fallback in '+example.name,withCore,()=>{
  AgentViewCore.fallback=hostAgentViews;
  assert.equal(badge(example),example.expected.badge);
});

test('the home badge isolates Hub and assistant scopes and reads sessions alone until the Hub answers',withCore,()=>{
  AgentViewCore.fallback=hostAgentViews;
  const local=ResourceRow.from({session_id:'same',machine_id:'mac',state:'idle',pending_interactions:2},'session');local.group='a';local.manager='one';
  const foreign=ResourceRow.from({session_id:'same',machine_id:'mac',state:'needs_you'},'session');foreign.group='b';foreign.manager='two';
  const cards=agentAttentionCards([{manager:'two',interaction:{id:'elsewhere',session_id:'',machine_id:'mac',kind:'question'}},
    {manager:'one',interaction:{id:'owned',session_id:'',machine_id:'mac',kind:'question'}},
    {manager:'one',interaction:{id:'owned',session_id:'',machine_id:'mac',kind:'question'}}],'one');
  assert.equal(waitingAgentBadge([local,foreign],[],[],'a','one',()=>false,false),1);
  assert.equal(waitingAgentBadge([local,foreign],[],[],'a','one',()=>false,true),0);
  assert.equal(waitingAgentBadge([local,foreign],[],cards,'a','one',()=>false,true),1);
});

test('the badge decodes each session\'s view once per row snapshot and never asks the core when all are sent',()=>{
  AgentViewCore.fallback=noCore;
  const counted={phase:'needs_you',reason:{kind:'terminal_dialog'},counted:true,rank:10};
  const make=id=>ResourceRow.from({session_id:id,machine_id:'studio',state:'idle',space_name:'review',view:counted},'session');
  const sessions=Array.from({length:80},(_,index)=>make(String(index)));
  let reads=0;
  for(const row of sessions){
    const original=row.data.bind(row);
    row.data=()=>{reads++;return original();};
  }
  const count=()=>waitingAgentBadge(sessions,[],[],'group','owner',()=>false,true);
  assert.equal(count(),80);
  assert.equal(count(),80);
  assert.equal(reads,0);
  const change=JSON.parse(sessions[0].raw);
  change.view={phase:'done',reason:{kind:'asks',question:'Ship it?'},rank:21};
  sessions[0].raw=JSON.stringify(change);
  assert.equal(count(),79);
  // Persona's own conversations are no Agents, whatever the frozen fields say.
  assert.equal(waitingAgentBadge([ResourceRow.from({session_id:'chat',machine_id:'studio',state:'needs_you',
    view:{phase:'needs_you',reason:{kind:'terminal_dialog'},rank:11}},'session')],[],[],'group','owner',()=>false,true),0);
});
