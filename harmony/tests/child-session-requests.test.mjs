// A folded child's request is shown in its parent's chat, labelled with who asks (web requestHome / permissionFrom).
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { requestHome, requestFromLabel, requestCardFrom } from '../entry/src/main/ets/core/RequestSource.ts';

const strings = locale => Object.fromEntries(JSON.parse(readFileSync(new URL(`../entry/src/main/resources/${locale}/element/child_sessions.json`, import.meta.url), 'utf8')).string.map(s => [s.name, s.value]));
const en = strings('en_US');
const t = key => en[key] ?? key;

test('a folded child request is homed in the session it folds under, across machines too', () => {
  assert.deepEqual(requestHome({machine_id: 'mac', session_id: 'child', folded_under: 'parent'}, true), {machine: 'mac', session: 'parent'});
  assert.deepEqual(requestHome({machine_id: 'box', session_id: 'child', folded_under: 'parent', folded_under_machine_id: 'mac'}, true), {machine: 'mac', session: 'parent'});
  assert.deepEqual(requestHome({interaction: {machine_id: 'mac', session_id: 'child', folded_under: 'parent'}}, false), {machine: 'mac', session: 'parent'});
  assert.deepEqual(requestHome({machine_id: 'mac', session_id: 'own'}, true), {machine: 'mac', session: 'own'});
});

test('side sessions fold only while the hub folds sides; without it their own children fold under the side', () => {
  const side = {machine_id: 'mac', session_id: 'side', folded_under: 'parent', folded_as: 'side'};
  assert.deepEqual(requestHome(side, true), {machine: 'mac', session: 'parent'});
  assert.deepEqual(requestHome(side, false), {machine: 'mac', session: 'side'});
  const sideChild = {machine_id: 'mac', session_id: 'grandchild', folded_under: 'parent', folded_side: 'side'};
  assert.deepEqual(requestHome(sideChild, true), {machine: 'mac', session: 'parent'});
  assert.deepEqual(requestHome(sideChild, false), {machine: 'mac', session: 'side'});
});

test('the label says which subagent, worker or side session asks, on one line and cut to 48 characters', () => {
  assert.equal(requestFromLabel({agent_id: 'a1', agent_type: '  code\n  reviewer  '}, true, t), 'From subagent · code reviewer');
  assert.equal(requestFromLabel({agent_id: 'a1', agent_type: 'main'}, true, t), '');
  assert.equal(requestFromLabel({agent_type: 'reviewer'}, true, t), '');
  assert.equal(requestFromLabel({folded_under: 'lead', session_title: '  Write the\n tests '}, true, t), 'From subagent · Write the tests');
  assert.equal(requestFromLabel({folded_under: 'lead'}, true, t), 'From subagent · Subagent task');
  assert.equal(requestFromLabel({folded_under: 'lead', session_title: 'y'.repeat(80)}, true, t), `From subagent · ${'y'.repeat(47)}…`);
  assert.equal(requestFromLabel({folded_under: 'lead', folded_as: 'worker', session_title: 'Review the change'}, true, t), 'From worker · Review the change');
  assert.equal(requestFromLabel({folded_under: 'lead', folded_as: 'side', session_title: 'btw: can it merge'}, true, t), 'From side session · btw: can it merge');
  assert.equal(requestFromLabel({kind: 'question', tool_name: 'persona_triage', questions: [{question: 'Reply?'}]}, true, t), '');
});

test('a card names a subagent only where the request is not the open chat\'s own', () => {
  const open = {machine: 'mac', session: 'parent'};
  assert.equal(requestCardFrom({kind: 'permission', machine_id: 'mac', session_id: 'parent', agent_id: 'a1', agent_type: 'Explore'}, true, open, t), 'From subagent · Explore');
  assert.equal(requestCardFrom({kind: 'question', machine_id: 'mac', session_id: 'parent', agent_id: 'a1', agent_type: 'Explore'}, true, open, t), '');
  assert.equal(requestCardFrom({kind: 'plan', machine_id: 'mac', session_id: 'child', folded_under: 'parent', session_title: 'Port the card'}, true, open, t), 'From subagent · Port the card');
  assert.equal(requestCardFrom({kind: 'plan', machine_id: 'mac', session_id: 'child', folded_under: 'parent', session_title: 'Port the card'}, true, {machine: 'mac', session: 'child'}, t), '');
});

test('every label string ships in base, en_US, zh_CN and ja_JP with its {agent} slot', () => {
  const keys = ['request_from_subagent', 'request_from_worker', 'request_from_side', 'request_from_untitled'];
  for (const locale of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
    const table = strings(locale);
    for (const key of keys) {
      assert.ok(table[key], `${locale} ${key}`);
      if (key !== 'request_from_untitled') assert.ok(table[key].includes('{agent}'), `${locale} ${key} keeps {agent}`);
    }
  }
});

test('the request card draws the label under its heading, and the parent chat hides an open side\'s requests', () => {
  const form = readFileSync(new URL('../entry/src/main/ets/components/InteractionDecisionForm.ets', import.meta.url), 'utf8');
  assert.match(form, /requestCardFrom\(/);
  assert.match(form, /if \(!this\.cardFolded\) this\.fromLine\(\)/);
  assert.match(form, /\.id\('interaction\.from'\)/);
  const cards = readFileSync(new URL('../entry/src/main/ets/components/AgentPendingCards.ets', import.meta.url), 'utf8');
  assert.match(cards, /request\.session !== this\.shownSide/);
  const chat = readFileSync(new URL('../entry/src/main/ets/components/Conversation.ets', import.meta.url), 'utf8');
  assert.match(chat, /shownSide: this\.shownSideSession\(\)/);
});
