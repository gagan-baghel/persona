import test from 'node:test';
import assert from 'node:assert/strict';
import {
  parseFoldCategories,
  parseFoldCategoryCount,
  foldScope,
  foldRounds,
  isServerBackgroundFold,
  isWorkFold,
  serverFoldRoundCount,
  normalizeCategoryKind,
  buildUnifiedBackgroundGroup,
  projectUnifiedBackgroundGroups,
  roundSignal,
  buildResultMap,
  isTerminalFailVisibleNotice,
  backgroundFoldRangeQuery,
  insideFoldRange,
  reduceBackgroundFoldPage,
  mergeFoldItems,
  BackgroundFoldSessionCache,
  mergeContiguousTailWindow,
  summarizeUnifiedBackground,
  unifiedCategoryLabelKey,
  summarizeServerBackgroundFold,
} from '../entry/src/main/ets/core/UnifiedBackgroundFold.ts';
import {
  nextAutoEarlierFill,
  MAX_AUTO_EARLIER_FILLS,
  AutoEarlierFillBudget,
} from '../entry/src/main/ets/core/ConversationReading.ts';

const at = (seq) => new Date(Date.UTC(2026, 11, 19, 12, 0, seq % 60)).toISOString();
const item = (seq, kind, role = 'assistant', fields = {}) => ({ id: 'i' + seq, seq, ts: at(seq), kind, role, ...fields });
const userText = (seq, fields = {}) => item(seq, 'text', 'user', fields);
const call = (seq, name, id, fields = {}) => item(seq, 'tool_use', 'assistant', { tool_name: name, tool_use_id: id, ...fields });
const result = (seq, id, text, fields = {}) => item(seq, 'tool_result', 'user', { tool_use_id: id, text: typeof text === 'string' ? text : JSON.stringify(text), ...fields });
const serverFold = (seq, fold) => item(seq, 'fold', 'assistant', { fold: { through_seq: seq + 9, through_id: 't' + seq, ...fold } });

// ---------------------------------------------------------------- wire decoding

test('fold scope defaults to work and tolerates missing/unknown fields from old hubs', () => {
  assert.equal(foldScope(undefined), 'work');
  assert.equal(foldScope({ through_seq: 9, through_id: 'x' }), 'work');
  assert.equal(foldScope({ through_seq: 9, through_id: 'x', scope: 'background' }), 'background');
  assert.equal(foldScope({ through_seq: 9, through_id: 'x', scope: 'custom_scope' }), 'custom_scope');
  assert.equal(foldRounds({ through_seq: 1, through_id: 'x', rounds: 4 }), 4);
  assert.equal(foldRounds({ through_seq: 1, through_id: 'x', rounds: 0 }), undefined);
  assert.equal(foldRounds({ through_seq: 1, through_id: 'x', rounds: '3' }), undefined);
});

test('category decoding keeps valid entries in order and drops malformed ones', () => {
  assert.deepEqual(parseFoldCategoryCount({ kind: 'patrol', count: 2 }), { kind: 'patrol', count: 2 });
  assert.equal(parseFoldCategoryCount({ kind: '', count: 2 }), null);
  assert.equal(parseFoldCategoryCount({ kind: 'patrol', count: 0 }), null);
  assert.equal(parseFoldCategoryCount({ kind: 'patrol', count: -1 }), null);
  assert.equal(parseFoldCategoryCount('nope'), null);
  assert.deepEqual(
    parseFoldCategories([
      { kind: 'supervision', count: 2 },
      { kind: 'bad', count: 0 },
      { count: 3 },
      { kind: 'patrol', count: 1 },
      'x',
    ]),
    [{ kind: 'supervision', count: 2 }, { kind: 'patrol', count: 1 }],
  );
  assert.deepEqual(parseFoldCategories(undefined), []);
});

test('unknown category kinds normalize to notice while known kinds survive', () => {
  assert.equal(normalizeCategoryKind('patrol'), 'patrol');
  assert.equal(normalizeCategoryKind('future_kind_xyz'), 'notice');
  assert.equal(normalizeCategoryKind(undefined), 'notice');
});

test('server background folds are distinguished from legacy work folds', () => {
  const bg = serverFold(10, { scope: 'background' });
  const work = serverFold(10, {});
  assert.equal(isServerBackgroundFold(bg), true);
  assert.equal(isServerBackgroundFold(work), false);
  assert.equal(isWorkFold(work), true);
  assert.equal(isServerBackgroundFold(userText(1)), false);
});

test('server fold round count prefers rounds then category sum then one', () => {
  assert.equal(serverFoldRoundCount({ scope: 'background', rounds: 5 }), 5);
  assert.equal(serverFoldRoundCount({ scope: 'background', categories: [{ kind: 'a', count: 2 }, { kind: 'b', count: 3 }] }), 5);
  assert.equal(serverFoldRoundCount({ scope: 'background' }), 1);
  assert.equal(serverFoldRoundCount(undefined), 1);
});

// ------------------------------------------------------- unified heterogeneous folding

test('heterogeneous background activity coalesces into one group with total and breakdown', () => {
  const run = [
    userText(1, { source: { kind: 'supervision' } }),
    call(2, 'mcp__persona__supervision_finish', 'f1', { tool_input: { visibility: 'silent' } }),
    result(3, 'f1', { visibility: 'silent' }),
    userText(4, { source: { kind: 'patrol' } }),
    call(5, 'mcp__persona__todo_get', 't1'),
    result(6, 't1', '{}'),
    serverFold(7, { scope: 'background', rounds: 2, categories: [{ kind: 'conversation', count: 2 }] }),
  ];
  const group = buildUnifiedBackgroundGroup(run);
  assert.equal(group.collapsed, true);
  // supervision(1) + patrol(1) + server conversation(2) = 4
  assert.equal(group.count, 4);
  const map = Object.fromEntries(group.categories.map(c => [c.kind, c.count]));
  assert.equal(map.supervision, 1);
  assert.equal(map.patrol, 1);
  assert.equal(map.conversation, 2);
  assert.deepEqual(group.serverFoldIds, ['i7']);
});

test('multiple server background folds aggregate their category counts', () => {
  const run = [
    serverFold(2, { scope: 'background', categories: [{ kind: 'patrol', count: 2 }] }),
    serverFold(5, { scope: 'background', categories: [{ kind: 'patrol', count: 1 }, { kind: 'notice', count: 3 }] }),
  ];
  const group = buildUnifiedBackgroundGroup(run);
  assert.equal(group.collapsed, true);
  assert.equal(group.count, 6);
  const map = Object.fromEntries(group.categories.map(c => [c.kind, c.count]));
  assert.equal(map.patrol, 3);
  assert.equal(map.notice, 3);
});

test('projectUnifiedBackgroundGroups splits on real owner messages and keeps tail run', () => {
  const items = [
    userText(1, { client_msg_id: 'u1', text: 'first ask' }),
    call(2, 'mcp__persona__todo_get', 't1'),
    result(3, 't1', '{}'),
    userText(4, { client_msg_id: 'u2', text: 'second ask' }),
    userText(5, { source: { kind: 'patrol' } }),
    call(6, 'mcp__persona__todo_get', 't2'),
    result(7, 't2', '{}'),
  ];
  const groups = projectUnifiedBackgroundGroups(items);
  // One run between u1 and u2, one tail run after u2.
  assert.equal(groups.length, 2);
  assert.equal(groups[0].startSeq, 2);
  assert.equal(groups[1].startSeq, 5);
  assert.ok(groups.every(g => g.collapsed));
});

// ------------------------------------------------------- settled approval auto-collapse

test('settled ask_user collapses as settled_approval; pending/active stays fail-visible', () => {
  const ask = call(2, 'mcp__persona__ask_user', 'ask1', { tool_input: { question: 'Approve?' } });
  const receipt = result(3, 'ask1', { interaction_id: 'ix-1' });

  // No receipt yet: still waiting -> owner visible.
  const pending = buildUnifiedBackgroundGroup([userText(1, { source: { kind: 'conversation' } }), ask]);
  assert.equal(pending.collapsed, false);
  assert.equal(pending.reason, 'owner');

  // Receipt present but interaction still active -> stays open.
  const activeIx = buildUnifiedBackgroundGroup(
    [userText(1, { source: { kind: 'conversation' } }), ask, receipt],
    { active: { activeInteractionIds: new Set(['ix-1']) } },
  );
  assert.equal(activeIx.collapsed, false);

  const activeTool = buildUnifiedBackgroundGroup(
    [userText(1, { source: { kind: 'conversation' } }), ask, receipt],
    { active: { activeToolUseIds: new Set(['ask1']) } },
  );
  assert.equal(activeTool.collapsed, false);

  // Settled (receipt + not in active sets) -> auto-collapses as settled_approval.
  const settled = buildUnifiedBackgroundGroup([userText(1, { source: { kind: 'conversation' } }), ask, receipt]);
  assert.equal(settled.collapsed, true);
  assert.deepEqual(settled.categories, [{ kind: 'settled_approval', count: 1 }]);
});

test('settled task_plan collapses; open plan stays visible', () => {
  const plan = call(2, 'task_plan', 'plan1', { tool_input: { tasks: [] } });
  const receipt = result(3, 'plan1', { plan_id: 'plan-open' });
  const open = buildUnifiedBackgroundGroup([plan, receipt], { active: { activePlanIds: new Set(['plan-open']) } });
  assert.equal(open.collapsed, false);
  const done = buildUnifiedBackgroundGroup([plan, receipt]);
  assert.equal(done.collapsed, true);
  assert.equal(done.categories[0].kind, 'settled_approval');
});

// ------------------------------------------------------- fail-visible boundaries

test('urgent_call, needs_user review, refusal, interrupt and terminal error stay expanded', () => {
  const ownerish = [
    ['urgent call', [userText(1, { source: { kind: 'conversation' } }), call(2, 'urgent_call', 'u1')]],
    ['needs_user review', [userText(1), call(2, 'task_review', 'r1', { tool_input: { verdict: 'needs_user' } }), result(3, 'r1', { background: true })]],
    ['refusal', [item(2, 'notice', 'assistant', { model_refusal: { subtype: 'refusal' }, text: 'I cannot.' })]],
    ['interrupt', [item(2, 'notice', 'assistant', { text: '已中断' })]],
    ['terminal api error', [item(2, 'notice', 'assistant', { text: JSON.stringify({ code: 'app_too_old', error: 'Update.' }) })]],
  ];
  for (const [label, rows] of ownerish) {
    const group = buildUnifiedBackgroundGroup(rows);
    assert.equal(group.collapsed, false, label + ' must stay visible');
    assert.equal(group.reason, 'owner', label);
  }
});

test('owner_quote / owner_subscribed source keeps the round visible', () => {
  const quoted = userText(1, { source: { kind: 'patrol', owner_quoted: true } });
  const group = buildUnifiedBackgroundGroup([quoted, call(2, 'todo_get', 't')]);
  assert.equal(group.collapsed, false);
});

test('the running live tail round always stays expanded', () => {
  const run = [userText(5, { source: { kind: 'patrol' } }), call(6, 'todo_get', 't'), result(7, 't', '{}')];
  const group = buildUnifiedBackgroundGroup(run, { running: true });
  assert.equal(group.collapsed, false);
  assert.equal(group.reason, 'live');
});

test('retrying (non-terminal) notice is not treated as a terminal error', () => {
  assert.equal(isTerminalFailVisibleNotice(item(1, 'notice', 'assistant', { text: 'Request failed（正在重试）' })), false);
  assert.equal(isTerminalFailVisibleNotice(item(1, 'notice', 'assistant', { text: '已中断' })), true);
});

test('roundSignal pairs tool calls with results by id', () => {
  const ask = call(2, 'ask_user', 'a');
  const receipt = result(3, 'a', '{}');
  const items = [ask, receipt];
  assert.equal(roundSignal(items, buildResultMap(items)), 'settled');
  assert.equal(roundSignal([ask], new Map()), 'owner');
});

// ------------------------------------------------------- on-demand lazy expansion

test('background fold range query uses fold seq to through_seq with fold_work=1', () => {
  const fold = serverFold(12, { scope: 'background', through_seq: 40 });
  assert.equal(backgroundFoldRangeQuery(fold), 'from_seq=12&through_seq=40&fold_work=1&lazy_images=1');
  assert.equal(backgroundFoldRangeQuery(fold, 25), 'from_seq=25&through_seq=40&fold_work=1&lazy_images=1');
});

test('reduce page keeps in-range items, drops nested background placeholders and paginates more', () => {
  const fold = serverFold(10, { scope: 'background', through_seq: 20 });
  const page = [
    item(11, 'text', 'assistant', { text: 'a' }),
    serverFold(12, { scope: 'background', through_seq: 15 }), // nested background placeholder dropped
    item(21, 'text', 'assistant', { text: 'out of range' }),
    item(13, 'tool_result', 'user', { tool_use_id: 'x' }),
  ];
  const reduced = reduceBackgroundFoldPage(fold, page, true);
  assert.deepEqual(reduced.items.map(i => i.seq), [11, 13]);
  assert.equal(reduced.more, true);
  assert.equal(reduced.nextFrom, 14);
  assert.equal(insideFoldRange(item(15, 'text'), fold), true);
  assert.equal(insideFoldRange(item(21, 'text'), fold), false);
});

test('last range page reports more=false and no nextFrom', () => {
  const fold = serverFold(10, { through_seq: 12 });
  const reduced = reduceBackgroundFoldPage(fold, [item(11, 'text'), item(12, 'text')], false);
  assert.equal(reduced.more, false);
  assert.equal(reduced.nextFrom, undefined);
});

test('session cache merges pages by fold id and stays in memory only', () => {
  const cache = new BackgroundFoldSessionCache();
  const fold = serverFold(10, { through_seq: 20 });
  cache.mergePage('f', fold, [item(11, 'text', 'assistant', { text: 'one' })], true);
  cache.mergePage('f', fold, [item(12, 'text', 'assistant', { text: 'two' })], false);
  const value = cache.get('f');
  assert.ok(value);
  assert.deepEqual(value.items.map(i => i.seq), [11, 12]);
  assert.equal(value.more, false);
  assert.equal(cache.size, 1);
  cache.clear();
  assert.equal(cache.size, 0);
});

test('mergeFoldItems dedupes by id and keeps chronological order', () => {
  const merged = mergeFoldItems(
    [item(3, 'text', 'assistant', { id: 'a3' }), item(1, 'text', 'assistant', { id: 'a1' })],
    [item(2, 'text', 'assistant', { id: 'a2' }), item(1, 'text', 'assistant', { id: 'a1' })],
  );
  assert.deepEqual(merged.map(i => i.id), ['a1', 'a2', 'a3']);
});

// ------------------------------------------------------- contiguous tail window cache

test('older pages forward-merge into a bounded contiguous tail window trimming oldest only', () => {
  const current = [2, 3, 4].map(seq => item(seq, 'text'));
  const older = [0, 1].map(seq => item(seq, 'text'));
  const merged = mergeContiguousTailWindow(current, older, true, 4);
  assert.deepEqual(merged.items.map(i => i.seq), [1, 2, 3, 4]);
  assert.equal(merged.hasMore, true); // server said more
});

test('trimmed window forces hasMore true even when the server page says no more', () => {
  const current = Array.from({ length: 6 }, (_, i) => item(i + 6, 'text'));
  const older = Array.from({ length: 6 }, (_, i) => item(i, 'text'));
  const merged = mergeContiguousTailWindow(current, older, false, 5);
  assert.equal(merged.items.length, 5);
  assert.deepEqual(merged.items.map(i => i.seq), [7, 8, 9, 10, 11]);
  assert.equal(merged.hasMore, true); // oldest dropped -> more remains
});

test('duplicate seq/id across pages does not duplicate rows', () => {
  const current = [item(2, 'text', 'assistant', { id: 'x2' })];
  const older = [item(1, 'text', 'assistant', { id: 'x1' }), item(2, 'text', 'assistant', { id: 'x2' })];
  const merged = mergeContiguousTailWindow(current, older, false, 100);
  assert.equal(merged.items.length, 2);
  assert.equal(merged.hasMore, false);
});

test('auto earlier fill is bounded to MAX_AUTO_EARLIER_FILLS', () => {
  assert.equal(MAX_AUTO_EARLIER_FILLS, 4);
  let used = 0;
  const sequence = [];
  for (;;) {
    const next = nextAutoEarlierFill(used);
    if (next === null) break;
    used = next;
    sequence.push(used);
  }
  assert.deepEqual(sequence, [1, 2, 3, 4]);
  assert.equal(nextAutoEarlierFill(4), null);
});

test('AutoEarlierFillBudget allows a burst then blocks until reset', () => {
  const budget = new AutoEarlierFillBudget();
  const allowed = [];
  for (let i = 0; i < 7; i++) allowed.push(budget.allowAutoFill());
  assert.deepEqual(allowed, [true, true, true, true, false, false, false]);
  assert.equal(budget.usedFills, 4);
  budget.reset();
  assert.equal(budget.usedFills, 0);
  assert.equal(budget.allowAutoFill(), true);
});

test('category label keys are stable and every known kind maps', () => {
  for (const kind of ['supervision','conversation','patrol','scheduled_task','internal_review','settled_approval','extension','notice','auto_forward','auto_routed','auto_section','totally_unknown']) {
    const key = unifiedCategoryLabelKey(kind);
    assert.match(key, /^bg_cat_/);
    assert.equal(unifiedCategoryLabelKey(kind), unifiedCategoryLabelKey(kind));
  }
  assert.equal(unifiedCategoryLabelKey('auto_forward'), 'bg_cat_auto_forward');
  assert.equal(unifiedCategoryLabelKey('whatever'), 'bg_cat_notice');
});

test('summarizeUnifiedBackground totals and orders the category breakdown', () => {
  const groups = [
    { id: 'a', startSeq: 1, endSeq: 4, count: 3, collapsed: true, categories: [
      { kind: 'patrol', count: 2 }, { kind: 'supervision', count: 1 } ], itemIds: [], serverFoldIds: [] },
    { id: 'b', startSeq: 5, endSeq: 8, count: 2, collapsed: true, categories: [
      { kind: 'patrol', count: 1 }, { kind: 'notice', count: 1 } ], itemIds: [], serverFoldIds: [] },
  ];
  const summary = summarizeUnifiedBackground(groups);
  assert.equal(summary.total, 5);
  assert.equal(summary.groupCount, 2);
  assert.equal(summary.allCollapsed, true);
  assert.equal(summary.hasFailVisible, false);
  assert.deepEqual(summary.categories.map(c => [c.kind, c.count]), [
    ['supervision', 1], ['patrol', 3], ['notice', 1],
  ]);
  assert.equal(summary.categories.find(c => c.kind === 'patrol').labelKey, 'bg_cat_patrol');
});

test('a single fail-visible group marks the summary as not safely collapsible', () => {
  const summary = summarizeUnifiedBackground([
    { id: 'a', startSeq: 1, endSeq: 2, count: 1, collapsed: true, categories: [{ kind: 'notice', count: 1 }], itemIds: [], serverFoldIds: [] },
    { id: 'b', startSeq: 3, endSeq: 4, count: 1, collapsed: false, reason: 'terminal', categories: [{ kind: 'notice', count: 1 }], itemIds: [], serverFoldIds: [] },
  ]);
  assert.equal(summary.hasFailVisible, true);
  assert.equal(summary.allCollapsed, false);
});

test('summarizeServerBackgroundFold reads rounds and categories and rejects work folds', () => {
  const fold = item(10, 'fold', 'assistant', {
    fold: { id: 'f10', kind: 'fold', scope: 'background', rounds: 3, categories: [
      { kind: 'patrol', count: 2 }, { kind: 'conversation', count: 1 } ] },
  });
  const view = summarizeServerBackgroundFold(fold);
  assert.ok(view);
  assert.equal(view.foldId, 'i10');
  assert.equal(view.total, 3);
  assert.deepEqual(view.categories.map(c => c.kind), ['conversation', 'patrol']);
  const work = item(11, 'fold', 'assistant', { fold: { id: 'f11', kind: 'fold' } });
  assert.equal(summarizeServerBackgroundFold(work), undefined);
});
