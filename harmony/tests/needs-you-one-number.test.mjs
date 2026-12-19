import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { selectShellNeedsYouItems } from '../entry/src/main/ets/core/OnboardingReadiness.ts';
import { buildWidgetCardsSnapshot } from '../entry/src/main/ets/core/WidgetCards.ts';

// docs/design/DESIGN_SYSTEM.md, "One number": the home dock and the widget draw the numbers the Agents badge and the
// Persona dot draw (counts_view's agents_needs_you and persona_cards), never totals of their own.
const ETS = resolve(new URL('../entry/src/main/ets', import.meta.url).pathname);
const source = (path) => readFileSync(resolve(ETS, path), 'utf8');

const agent = (id, at) => ({ id, kind: 'agent', title: id, summary: 'Approve', updatedAtMs: at });
const question = (id, at) => ({ id, kind: 'assistant', title: id, summary: 'Proceed?', updatedAtMs: at });
const inbox = (id, at) => ({ id, kind: 'inbox', title: id, summary: 'Reply', updatedAtMs: at, triage: 'action' });

test('the dock counts the shared numbers, not its own rows', () => {
  // Three local waiting rows, but the hub's view says one agent needs you (two are folded sides or held cards).
  const dock = selectShellNeedsYouItems([agent('a1', 3), agent('a2', 2), agent('a3', 1)], [inbox('i1', 9)], 3, false,
    [question('q1', 5)], { questions: 2, agents: 1 });
  assert.equal(dock.totalCount, 2 + 1 + 1);
  assert.deepEqual(dock.visible.map((item) => item.id), ['q1', 'a1', 'i1'], 'no more agent rows than the agents count');
  assert.equal(dock.hiddenCount, 1);
  assert.equal(dock.overflowTarget, 'chats', 'the question the dock could not show is in All Chats');
});

test('a shared count above the local rows still reaches the header and the overflow line', () => {
  const dock = selectShellNeedsYouItems([agent('a1', 3)], [], 3, true, [], { questions: 0, agents: 4 });
  assert.equal(dock.totalCount, 4);
  assert.equal(dock.hiddenCount, 3);
  assert.equal(dock.overflowTarget, 'agents');
  assert.equal(dock.overflowUsesNeedsYouCopy, true);
});

test('without shared counts the dock keeps counting its rows', () => {
  const dock = selectShellNeedsYouItems([agent('a1', 3), agent('a2', 2)], [], 3, true, [question('q1', 1)]);
  assert.equal(dock.totalCount, 3);
});

test('the widget says the Agents badge number and never the open session\'s pending requests', () => {
  const agents = [{ id: 's1', title: 'One', needsYou: true }, { id: 's2', title: 'Two', needsYou: true }];
  assert.equal(buildWidgetCardsSnapshot({ agents, agentsNeedsYouCount: 1 }).needsYouCount, 1);
  assert.equal(buildWidgetCardsSnapshot({ agents, pendingDecisionsCount: 7 }).needsYouCount, 2);
});

test('the dock, the widget and the tab read the same ClientModel totals', () => {
  assert.match(source('components/ShellNeedsYou.ets'), /questions: this\.model\.personaCardsTotal\(\)/);
  assert.match(source('components/ShellNeedsYou.ets'), /agents: this\.model\.agentsNeedsYouTotal\(/);
  assert.match(source('platform/NativeFormSync.ets'), /agentsNeedsYouCount: typeof model\.agentsNeedsYouTotal/);
  assert.doesNotMatch(source('platform/NativeFormSync.ets'), /pendingDecisions\.length/);
  assert.match(source('pages/Index.ets'), /this\.model\.agentsNeedsYouTotal\(/);
  assert.match(source('pages/Index.ets'), /this\.model\.personaCardsTotal\(\)/);
});
