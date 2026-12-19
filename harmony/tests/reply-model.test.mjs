import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {sessionDisplayModel, shouldSkipPreTranscriptModelPick, sessionComposerIdentity} from '../entry/src/main/ets/core/ComposerIdentity.ts';
import {replyModelName} from '../entry/src/main/ets/core/EngineSwitch.ts';

const fixture = JSON.parse(readFileSync(new URL('../../spec/fixtures/model-names/names.json', import.meta.url)));
test('the same friendly name reaches reply labels and refusal dividers', () => {
  for (const [id, name] of fixture.display) assert.equal(replyModelName(id), name, id);
});

test('the composer keeps the requested id, even after a gateway answers with another model', () => {
  const session = {requested_model: 'seed-lite', model: 'gateway/seed-fast', effort: 'auto'};
  assert.equal(sessionDisplayModel(session), 'seed-lite');
  assert.equal(sessionDisplayModel({...session, requested_model: ''}, 'optimistic'), '');
  assert.equal(shouldSkipPreTranscriptModelPick(session, 'gateway/seed-fast'), false);
  assert.equal(shouldSkipPreTranscriptModelPick(session, 'seed-lite'), true);
  assert.equal(sessionComposerIdentity(session).effort, '');
  assert.equal(sessionComposerIdentity(session).model, 'Seed Lite');
  assert.equal(sessionDisplayModel({model:'old'}), 'old');
});

import {catalogModelName, modelDisplayName, modelContextSize, sameModelId} from '../entry/src/main/ets/core/ModelDisplay.ts';

test('shared display, context and equivalence fixture', () => {
  for (const [id, name, size] of fixture.display) {
    assert.equal(modelDisplayName(id), name, id);
    assert.equal(modelContextSize(id), size, id);
  }
  for (const [a, b, same] of fixture.same) {
    assert.equal(sameModelId(a, b), same, a + ' / ' + b);
    assert.equal(sameModelId(b, a), same, b + ' / ' + a);
  }
  assert.equal(catalogModelName('gateway/model-a', 'Custom name (200K context)'), 'Custom name');
  assert.equal(catalogModelName('gateway/gpt-5.5', 'gpt-5.5'), 'GPT-5.5');
});

import {projectTranscriptRows, transcriptExchanges} from '../entry/src/main/ets/core/Domain.ts';
import {replyLabel} from '../entry/src/main/ets/core/ReplyModels.ts';
const ask = seq => ({id:'u'+seq, seq, role:'user', kind:'text', text:'Hello'});
const say = (seq, model) => ({id:'r'+seq, seq, role:'assistant', kind:'text', text:'Hello back', model});
const sw = (seq, model_switch) => ({id:'s'+seq, seq, role:'system', kind:'notice', text:'Set model to …', model_switch});
function render(items, session={}, live=false, memory) {
  const sources = new Map();
  const rows = projectTranscriptRows(items, live, [], session.agent || '', undefined, undefined, memory, true, sources);
  const labels = rows.filter(row => sources.has(row.id)).map(row => replyLabel(sources.get(row.id), session));
  return {rows, labels, sources};
}

test('a typed switch closes the exchange and only the next reply announces it, even without a fresh user input', () => {
  const items = [ask(1), say(2,'seed'), sw(3,'opus'), say(4,'gateway/claude-opus-5-5'),ask(5),say(6,'opus')];
  const {rows, labels} = render(items, {requested_model:'new', model_pick:{model:'another'}});
  assert.deepEqual(rows.map(r=>r.kind),['input','reply','reply','input','reply']);
  assert.deepEqual(labels.map(r=>[r.picked,r.switched,r.mismatch]),[['',false,false],['opus',true,false],['opus',false,false]]);
  assert.equal(labels[1].answered,'gateway/claude-opus-5-5');
  assert.equal(transcriptExchanges(items).length,4);
});

test('live, hidden supervision and pending switches cannot misattribute a finished answer', () => {
  const session={requested_model:'new'};
  const earlier=[ask(1),say(2,'old')];
  for (const tail of [[sw(3,'new')],[ask(3)],[ask(3),say(4,'new')]]) {
    const {labels}=render([...earlier,...tail],session,true);
    assert.equal(labels.length,1);
    assert.equal(labels[0].picked,'');
  }
  assert.deepEqual(render([{...ask(1),supervision_user:true},say(2,'bot')], session).labels,[]);
  assert.deepEqual(render([ask(1),say(2,'<synthetic>')]).labels,[]);
});

test('compare only since the last unexplained change, preserve exact upstream id and ignore the next pick', () => {
  const {labels}=render([ask(1),say(2,'old'),ask(3),say(4,'route/seed-lite'),ask(5),say(6,'seed-lite-20261201')],
    {requested_model:'seed-ultrafast',model_pick:{model:'seed-lite'}});
  assert.deepEqual(labels.map(r=>r.mismatch),[false,true,true]);
  assert.equal(labels[2].answered,'seed-lite-20261201');
  assert.equal(labels[0].picked,'');
  assert.equal(render([say(1,'seed')],{model_pick:{model:'other'}}).labels[0].mismatch,false);
});

test('older hubs keep their /model command and notice, and a non-system notice cannot forge a switch', () => {
  const cmd={...ask(1),text:'/model opus'}, old=sw(2,undefined);
  const {rows, labels}=render([cmd,old,ask(3),say(4,'opus')]);
  assert.equal(rows[0].item.text,cmd.text);
  assert.ok(rows.some(r=>r.work?.inspectionSteps.some(step=>step.id===old.id)));
  assert.equal(labels[0].switched,false);
  assert.equal(render([{...sw(1,'opus'),role:'user'},say(2,'other')]).labels[0].switched,false);
});

test('the last model in the exchange wins and work-only turns get a single footer', () => {
  const tool={id:'tool',seq:2,role:'assistant',kind:'tool_use',tool_name:'Read',model:'seed-lite'};
  const result={id:'result',seq:3,kind:'tool_result',role:'user',tool_use_id:'tool',text:'ok'};
  const a=render([ask(1),tool,result]);
  assert.equal(a.labels.length,1);assert.equal(a.labels[0].answered,'seed-lite');
  assert.equal(render([ask(1),tool,result],{},true).labels.length,0);
  const b=render([ask(1),tool,result,say(4,'other')]);
  assert.deepEqual(b.labels.map(v=>v.answered),['other']);
});

test('cached history learns a switch when an older page arrives without changing another reply', () => {
  const memory={exchanges:new Map()}, tail=[ask(2),say(3,'gateway/actual'),ask(4),say(5,'actual')];
  const old=render(tail,{},false,memory);
  const newer=render([sw(1,'picked'),...tail],{},false,memory);
  assert.equal(newer.labels[0].mismatch,true);assert.equal(newer.labels[1].switched,false);
  assert.equal(newer.labels[1].picked,'picked');
  assert.equal(old.labels[0].picked,'');
});

test('Orchestrator uses quiet attribution across changes except for evidence of a refusal fallback', () => {
  const picked='gemini-pro-orchestrator', session={agent:'agy',requested_model:picked};
  const items=[sw(1,picked),ask(2),say(3,'first'),ask(4),say(5,'second')];
  const {labels}=render(items,session);
  assert.deepEqual(labels.map(l=>[l.picked,l.mismatch,l.switched]),[[picked,false,false],[picked,false,false]]);
  const refusal={subtype:'model_refusal_fallback',original_model:picked,fallback_model:'second'};
  assert.equal(render([...items,{id:'rf',seq:6,kind:'notice',role:'system',model_refusal:refusal}],session).labels[1].mismatch,true);
  assert.equal(render(items,{...session,model_fallback:refusal}).labels[1].mismatch,true);
  const live=render(items.slice(1),session);
  assert.deepEqual(live.labels.map(l=>l.picked),['',picked]);
});

import {contextMeter, modelRowDescription, sessionModelFacts} from '../entry/src/main/ets/core/ModelDisplay.ts';
import {replyCostModelDisplayName} from '../entry/src/main/ets/core/ChatDiagnostics.ts';
const locale = lang => Object.fromEntries(JSON.parse(readFileSync(new URL('../entry/src/main/resources/' + lang + '/element/reply_model.json', import.meta.url))).string.map(r=>[r.name,r.value]));
const en=locale('base'), t=k=>en[k] ?? k;
test('all four resources keep the same keys and substitutions',()=>{
  const placeholders=text=>text.match(/\{\w+\}/g)?.sort() ?? [];
  for (const lang of ['zh_CN','en_US','ja_JP']) {
    const strings=locale(lang);
    assert.deepEqual(Object.keys(strings).sort(),Object.keys(en).sort());
    for(const key of Object.keys(en)) {
      assert.ok(strings[key].trim());
      assert.deepEqual(placeholders(strings[key]),placeholders(en[key]),lang+' / '+key);
    }
  }
});
test('catalog explanations and context usage never invent a capacity or effort',()=>{
  assert.equal(contextMeter(31800,500000,t),'Context 31.8K · 6%');
  assert.equal(contextMeter(31800,0,t),'Context 31.8K');
  assert.equal(contextMeter(0,0,t),'');
  assert.equal(modelRowDescription('From gateway','seed-lite[1m]',[],t),'1M context');
  assert.equal(modelRowDescription('Quick replies · From gateway','seed-lite[1m]',[],t),'Quick replies · 1M context');
  assert.equal(modelRowDescription('','seed-lite',['auto','medium','high'],t),'Thinking effort: medium to high');
  assert.equal(modelRowDescription('','seed-lite',['auto'],t),'No thinking effort setting');
});
test('the session chain distinguishes a named pick, a launcher default, missing data and the exact answer',()=>{
  const ids={model:'ignored',launcher:'claude',requested_model:'old',model_pick:{launcher:'claude',channel:'Test',model:'route/seed-lite'},context_window:500000};
  const info={model:'gateway/seed-lite-20261201',effort:'high'};
  assert.deepEqual(sessionModelFacts(ids,info,t),{picked:'Seed Lite · route/seed-lite',launcher:'claude · Test',answered:info.model,effort:'high',window:'500K'});
  assert.equal(sessionModelFacts({requested_model:'',model:'echo'}, {}, t).picked,'Default model');
  assert.equal(sessionModelFacts({model:'echo'}, {}, t).picked,'');
  assert.equal(sessionModelFacts({model:'echo', effort:'auto'}, {}, t).effort,'');
  for(const [id,name] of fixture.display) assert.equal(replyCostModelDisplayName(id),name);
});

import {stripTypeScriptTypes} from 'node:module';
test('the detail copies only exact ids on its own open sheet and handles a rejected clipboard write',async()=>{
  const view=readFileSync(new URL('../entry/src/main/ets/components/ReplyModelLabel.ets',import.meta.url),'utf8');
  const method=view.slice(view.indexOf('  private async copy('),view.indexOf('  @Builder modelRow'));
  const writes=[], notifications=[];
  const clipboard={createData:(_kind,value)=>value,getSystemPasteboard:()=>({async setData(data){writes.push(data)}})};
  const Label=new Function('pasteboard','toastCenter','tr',stripTypeScriptTypes('class Label {'+method+'}') + '\nreturn Label;')(
    clipboard,{success:v=>notifications.push(v),error:v=>notifications.push(v)},key=>key);
  const current=new Label();
  const answered='edge/seed-lite-20261201',picked='gateway/claude-opus-5-5[1m]';
  current.label={answered,picked};
  await current.copy(answered);
  current.open=true;
  await current.copy('from another reply');
  await current.copy(answered);
  await current.copy(picked);
  clipboard.getSystemPasteboard=()=>({async setData(){throw new Error('denied')}});
  await current.copy(answered);
  assert.deepEqual(writes,[answered,picked]);
  assert.deepEqual(notifications,['copied','copied','failed']);
});

test('a stable row can change from a switch to a mismatch and back without stale attribution',()=>{
  const source=[ask(1),say(2,'route/seed-lite')], memory={exchanges:new Map()};
  const session={requested_model:'opus'};
  const switched=render([sw(0,'seed-lite'),...source],session,false,memory);
  const rerouted=render(source,session,false,memory);
  const ordinary=render(source,{requested_model:'seed-lite'},false,memory);
  assert.deepEqual([switched,rerouted,ordinary].map(v=>[v.rows[1].id,v.labels[0].switched,v.labels[0].mismatch]),
    [['visible-u1',true,false],['visible-u1',false,true],['visible-u1',false,false]]);
});
