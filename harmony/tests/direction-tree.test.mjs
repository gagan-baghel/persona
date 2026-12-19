import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import test from 'node:test';
import {
  directionAttentionCount,
  directionHasChildren,
  directionNodeForHome,
  directionTaskAgents,
  directionTaskSingleAgent,
  directionTreePath,
  parseDirectionTreeResponse
} from '../entry/src/main/ets/core/Directions.ts';

const modelUrl = new URL('../entry/src/main/ets/models/DirectionTreeModel.ets', import.meta.url);
const directionsUrl = new URL('../entry/src/main/ets/core/Directions.ts', import.meta.url);
const preferenceUrl = 'direction-tree-fixture:appearance';
const transportUrl = 'direction-tree-fixture:transport';
registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL === modelUrl.href) {
      if (specifier === '../core/Directions') return { url: directionsUrl.href, shortCircuit: true };
      if (specifier === './DeviceLook') return { url: preferenceUrl, shortCircuit: true };
      if (specifier === '../platform/HubTransport') return { url: transportUrl, shortCircuit: true };
    }
    return next(specifier, context);
  },
  load(url, context, next) {
    if (url === preferenceUrl) {
      return { format: 'module', source: 'export const deviceLook = { sidebarConversationTreeEnabled: false };', shortCircuit: true };
    }
    if (url === transportUrl) {
      return {
        format: 'module',
        source: 'export class HttpFailure extends Error { constructor(status, code = "") { super(code); this.status = status; this.code = code; } }',
        shortCircuit: true
      };
    }
    if (url === modelUrl.href) {
      const source = stripTypeScriptTypes(readFileSync(modelUrl, 'utf8').replace(/@ObservedV2\s*|@Trace\s+/g, ''));
      return { format: 'module', source, shortCircuit: true };
    }
    return next(url, context);
  }
});
const { DirectionTreeModel } = await import(modelUrl);
const { deviceLook } = await import(preferenceUrl);
const { HttpFailure } = await import(transportUrl);

const pinned = { id: 'pinned', name: 'Community garden', tasks: [{ id: 'first', state: 'planned' }] };
const main = { id: 'main', secretary: true, tasks: [{ id: 'second', state: 'review' }] };
const recent = { id: 'recent', running: true, tasks: [{ id: 'third', state: 'working' }] };

test('the opt-in query is omitted by default and legacy Hub responses decode without conversation homes', () => {
  assert.equal(directionTreePath(), '/api/v1/assistant/directions/tree');
  assert.equal(directionTreePath(false), directionTreePath());
  assert.equal(directionTreePath(true), directionTreePath() + '?conversation_homes=1');
  for (const response of [{ directions: [pinned, main] }, { directions: [pinned, main], conversations: null }]) {
    const tree = parseDirectionTreeResponse(response);
    assert.deepEqual(tree.conversations, []);
    assert.equal(directionNodeForHome(tree, 'pinned', 'pinned').tasks[0].id, 'first');
    assert.equal(directionNodeForHome(tree, 'main', 'main').tasks[0].id, 'second');
    assert.equal(directionNodeForHome(tree, 'conversation', 'recent'), undefined);
  }
});

test('the sidebar can resolve each home once and reads authoritative running, attention and filed session type', () => {
  const tree = parseDirectionTreeResponse({
    directions: [pinned, { ...main, counts: { working: 3, needs_you: 2, review: 4, user_check: 1 }, running: false }],
    conversations: [pinned, { ...main, secretary: false }, { id: 'external', external: true }, recent, recent,
      { id: 'filed', sessions: [{ machine_id: 'computer', session_id: 'chat', assistant: true }] }]
  });
  assert.deepEqual(tree.conversations.map(node => node.id), ['recent', 'filed']);
  const mainHome = directionNodeForHome(tree, 'main', 'main');
  assert.equal(mainHome.running, false);
  assert.equal(directionAttentionCount(mainHome), 2);
  assert.equal(mainHome.counts.user_check, 1);
  assert.equal(directionNodeForHome(tree, 'pinned', 'main'), undefined);
  assert.equal(directionNodeForHome(tree, 'main', 'other'), undefined);
  assert.equal(directionNodeForHome(tree, 'conversation', 'recent').running, true);
  const filed = directionNodeForHome(tree, 'conversation', 'filed');
  assert.equal(directionHasChildren(filed), true);
  assert.equal(directionHasChildren(undefined), false);
  assert.equal(filed.sessions[0].assistant, true);
  assert.equal(parseDirectionTreeResponse({ directions: [{ ...pinned, counts: { working: 2 } }] }).directions[0].running, true);
});

test('single-agent shortcut uses the visible Agent list and ignores transcript-only children', () => {
  const worker = { machine_id: 'computer', session_id: 'worker', title: 'Find planting dates' };
  const transcriptOnly = { machine_id: 'computer', session_id: 'worker@tool', children: [
    { machine_id: 'computer', session_id: 'hidden-child' }
  ] };
  const child = { machine_id: 'second-computer', session_id: 'worker' };
  const tasks = [{ id: 'first', agents: [{ ...worker, children: [transcriptOnly] }] },
    { id: 'second', agents: [{ ...worker, children: [child] }] }, { id: 'third' }];
  const [one, two, empty] = parseDirectionTreeResponse({ directions: [{ id: 'pinned', tasks }] }).directions[0].tasks;
  const first = directionTaskAgents(one);
  assert.equal(directionTaskSingleAgent(first)?.session_id, 'worker');
  assert.deepEqual(directionTaskAgents(two).map(line => line.depth), [0, 1]);
  assert.equal(directionTaskSingleAgent(directionTaskAgents(two)), undefined);
  assert.equal(directionTaskSingleAgent(directionTaskAgents(empty)), undefined);
  const placed = new Set();
  directionTaskAgents(one, placed);
  assert.deepEqual(directionTaskAgents(two, placed).map(line => [line.node.machine_id, line.depth]), [['second-computer', 0]]);
});

function fixture(scope = 'scope') {
  const requests = [];
  const listeners = new Set();
  const repo = {
    transport: {},
    isDefaultManager: () => true,
    call(path) {
      const request = Promise.withResolvers();
      requests.push({ path, ...request });
      return request.promise;
    }
  };
  const owner = {
    connected: true,
    scope: () => scope,
    connectionGeneration: () => 1,
    owns: (generation, target) => generation === 1 && target === scope,
    repo: () => repo,
    observeEvents(callback) {
      listeners.add(callback);
      return () => listeners.delete(callback);
    }
  };
  return { owner, repo, listeners, requests };
}

test('mode changes refresh immediately, keep pinned rows, and fence stale answers from another mode or Hub', async () => {
  const store = new DirectionTreeModel();
  const a = fixture();
  deviceLook.sidebarConversationTreeEnabled = false;
  store.bind(a.owner);
  const initial = store.refreshDirectionTree();
  assert.equal(a.requests.length, 1);
  a.requests[0].resolve({ directions: [pinned, main] });
  await initial;
  store.toggle('pinned', pinned.id);
  deviceLook.sidebarConversationTreeEnabled = true;
  store.preferenceChanged();
  const enabling = store.refreshDirectionTree();
  assert.equal(a.requests[1].path, directionTreePath(true));
  assert.equal(store.directionTree.directions[0].id, pinned.id);
  deviceLook.sidebarConversationTreeEnabled = false;
  store.preferenceChanged();
  const disabling = store.refreshDirectionTree();
  assert.equal(a.requests[2].path, directionTreePath(false));
  a.requests[2].resolve({ directions: [pinned, main] });
  await disabling;
  a.requests[1].resolve({ directions: [], conversations: [recent] });
  await enabling;
  assert.equal(store.directionTreeConversationHomes, false);
  assert.equal(store.isExpanded('pinned', pinned.id), true);
  assert.deepEqual(store.directionTree.directions.map(node => node.id), ['pinned', 'main']);
  assert.deepEqual(store.directionTree.conversations, []);

  for (const notify of a.listeners) notify('', 'directions');
  const pushed = store.refreshDirectionTree();
  const b = fixture('new-scope');
  store.bind(b.owner);
  assert.equal(a.listeners.size, 0);
  assert.deepEqual(store.directionTree.directions, []);
  a.requests[3].resolve({ directions: [pinned] });
  await pushed;
  assert.deepEqual(store.directionTree.directions, []);
  const current = store.refreshDirectionTree();
  b.requests[0].resolve({ directions: [main] });
  await current;
  assert.equal(store.directionTree.directions[0].id, main.id);
  store.close();
});

test('an older Hub can serve the classic projection under the opted-in query or omit the route', async () => {
  const store = new DirectionTreeModel();
  const { owner, requests } = fixture();
  deviceLook.sidebarConversationTreeEnabled = true;
  try {
    store.bind(owner);
    const first = store.refreshDirectionTree();
    requests[0].resolve({ directions: [pinned, main] });
    await first;
    assert.equal(store.directionTreeStatus, 'ready');
    assert.equal(store.directionTree.directions[0].id, pinned.id);
    assert.deepEqual(store.directionTree.conversations, []);
    const missing = store.refreshDirectionTree(true);
    requests[1].reject(new HttpFailure(404));
    await missing;
    assert.equal(store.directionTreeStatus, 'unsupported');
    assert.deepEqual(store.directionTree.directions, []);
  } finally {
    store.close();
    deviceLook.sidebarConversationTreeEnabled = false;
  }
});

test('sidebar direction branches deduplicate pinned filed sessions by machine and session without hiding direction details', async () => {
  const { matchesConversationPin } = await import('../entry/src/main/ets/core/ConversationPins.ts');
  const pins = [{ conversation_id: 'filed-chat', machine_id: 'mac-a' }];
  assert.equal(matchesConversationPin(pins, 'filed-chat', 'mac-a'), true);
  assert.equal(matchesConversationPin(pins, 'filed-chat', 'mac-b'), false);
  assert.equal(matchesConversationPin(pins, 'other-chat', 'mac-a'), false);
  const branchSrc = readFileSync(new URL('../entry/src/main/ets/components/DirectionBranch.ets', import.meta.url), 'utf8');
  const entrySrc = readFileSync(new URL('../entry/src/main/ets/components/SidebarDirectionEntry.ets', import.meta.url), 'utf8');
  const sheetSrc = readFileSync(new URL('../entry/src/main/ets/components/DirectionsSheet.ets', import.meta.url), 'utf8');
  assert.match(branchSrc, /matchesConversationPin\(this\.excludePinned,\s*session\.session_id,\s*session\.machine_id\)/);
  assert.match(entrySrc, /excludePinned:\s*this\.sidebarPinnedEntries/);
  // Independent Direction detail page keeps filed sessions visible and marks ordinary pinned ones.
  assert.doesNotMatch(sheetSrc, /excludePinned/);
  assert.match(sheetSrc, /isFiledSessionPinned\(filed\)/);
});
