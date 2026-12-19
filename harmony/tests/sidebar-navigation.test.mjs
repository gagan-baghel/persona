import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { isHubPageHidden, parseHiddenHubPages } from '../entry/src/main/ets/core/HubModules.ts';
import {
  arrangeHarmonyNavigationPages,
  buildNavigationPutPayload,
  harmonySpaceForPageKey,
  isCanonicalPageHidden,
  mergeNavigationRecord,
  moveSidebarPage,
  sidebarLayoutRows,
  readSidebarPages
} from '../entry/src/main/ets/core/SidebarNavigation.ts';

const fixture = JSON.parse(readFileSync(new URL('../../spec/fixtures/navigation/sidebar-page-aliases.json', import.meta.url), 'utf8'));
const spaces = ['overview', 'knowledge', 'schedules', 'settings'];

test('the sidebar editor recovers only omitted entries and moves around hidden and foreign slots', () => {
  const pages = { order: ['home', 'p:notes/list', 'agents', 'projects'], shown: ['agents'], hidden: ['health'] };
  const rows = sidebarLayoutRows(pages, ['agents', 'settings', 'knowledge', 'p:notes/edit', 'future-page']);
  assert.deepEqual(rows.omitted, ['agents', 'kb', 'p:notes/edit', 'future-page']);
  assert.deepEqual(rows.pages.slice(0, 2), ['home', 'projects']);
  assert.ok(rows.pages.includes('settings'));
  assert.ok(!rows.pages.includes('kb'));
  assert.ok(!rows.pages.includes('health'));
  assert.equal(moveSidebarPage(pages, rows, 'home', -1), undefined);
  assert.equal(moveSidebarPage(pages, rows, 'agents', 1), undefined);
  const moved = moveSidebarPage(pages, rows, 'home', 1);
  assert.deepEqual(moved.order.slice(0, 4), ['projects', 'p:notes/list', 'agents', 'home']);
  assert.deepEqual(moved.hidden, ['health']);
  assert.deepEqual(moved.shown, ['agents']);
  assert.deepEqual(moveSidebarPage(moved, sidebarLayoutRows(moved, rows.omitted), 'home', -1).order.slice(0, 4), pages.order);
});

test('Web hides Knowledge and Schedules in the Harmony drawer using shared page IDs', () => {
  const pages = { order: [], shown: [], hidden: ['kb', 'routines'] };
  assert.deepEqual(arrangeHarmonyNavigationPages(spaces, pages, new Set()).shownSpaces, ['overview', 'settings']);
  assert.deepEqual(arrangeHarmonyNavigationPages(spaces, pages, new Set()).hiddenSpaces, ['knowledge', 'schedules']);
  assert.equal(isCanonicalPageHidden('knowledge', pages, new Set()), true);
  assert.equal(isCanonicalPageHidden('schedules', undefined, new Set(['routines'])), true);
});

test('Web and legacy Harmony records project the same way and save shared IDs with untouched fields', () => {
  for (const record of [fixture.web, { ...fixture.web, ...fixture.harmonyAliases }]) {
    const merged = mergeNavigationRecord({ main: 'example-chat' }, { start: 'knowledge', pages: record });
    const pages = readSidebarPages(merged.pages);

    assert.equal(harmonySpaceForPageKey(merged.start), 'knowledge');
    assert.equal(harmonySpaceForPageKey('routines'), 'schedules');
    assert.deepEqual(arrangeHarmonyNavigationPages(spaces, pages, new Set()), {
      shownSpaces: ['schedules', 'overview', 'settings'],
      hiddenSpaces: ['knowledge'],
      orderedCanonicalKeys: ['routines', 'kb', 'home', 'settings']
    });
    assert.deepEqual(buildNavigationPutPayload({ start: 'knowledge', pages }), {
      start: 'kb', pages: fixture.web
    });
    assert.equal(merged.main, 'example-chat');
  }
});

test('Saving mixed aliases deduplicates pages and keeps the assignment under the shared page ID', () => {
  const web = fixture.web;
  const merged = mergeNavigationRecord({}, {
    pages: { ...web, order: [...web.order, 'schedules', 'knowledge'], assign: { ...web.assign, knowledge: '' } }
  });
  assert.deepEqual(buildNavigationPutPayload({ pages: readSidebarPages(merged.pages) }).pages, web);
});

test('Omission removes main, grouped and More entries without changing their saved placements', () => {
  const pages = readSidebarPages(fixture.web);
  const available = ['p:notes/index', ...spaces];
  const project = omitted => arrangeHarmonyNavigationPages(available, pages, new Set(), omitted);
  const original = project([]);
  assert.deepEqual(project(['schedules', 'p:notes/index', 'kb', 'settings']), {
    shownSpaces: ['overview', 'settings'], hiddenSpaces: [], orderedCanonicalKeys: ['home', 'settings']
  });
  assert.deepEqual(project([]), original);
  assert.deepEqual(buildNavigationPutPayload({ pages }).pages, fixture.web);
});

test('Navigation writes retain the independent mask and unknown fields, not unrelated preferences or assistant data', () => {
  const future = { version: 2, hints: ['a', 'b'] };
  const merged = mergeNavigationRecord({ main: 'chat', leaders: ['chat'] }, {
    start: 'knowledge', pages: fixture.web, overview: [], tabs: ['inbox'], future,
    sidebar_omitted: ['knowledge', 'kb', 'schedules', 'settings', 'p:notes/index', 'future-page']
  });
  const expected = ['kb', 'routines', 'p:notes/index', 'future-page'];
  assert.deepEqual(merged.sidebar_omitted, expected);
  const partial = mergeNavigationRecord(merged, { type: 'navigation', start: 'inbox', conversations: [{ id: 'chat' }] });
  assert.equal(Object.hasOwn(partial, 'conversations'), false);
  assert.deepEqual(buildNavigationPutPayload({ pages: readSidebarPages(partial.pages) }, partial), {
    pages: fixture.web, sidebar_omitted: expected, future
  });
  assert.deepEqual(mergeNavigationRecord(partial, { sidebar_omitted: null }).sidebar_omitted, expected);
  const cleared = mergeNavigationRecord(partial, { sidebar_omitted: [] });
  assert.deepEqual(buildNavigationPutPayload({ start: '' }, cleared), { start: '', sidebar_omitted: [], future });
  assert.deepEqual(buildNavigationPutPayload({ start: '' }, {}), { start: '' });
});

test('Sidebar omission never enters legacy access checks, including startup and extension links', () => {
  const record = { pages: { hidden: ['health'] }, sidebar_omitted: ['inbox', 'todos', 'kb', 'p:notes/index'] };
  const config = JSON.stringify(record);
  const hidden = parseHiddenHubPages(config);
  assert.deepEqual([...hidden], ['health']);
  for (const key of ['inbox', 'todo', 'knowledge', 'p:notes/index']) {
    assert.equal(isHubPageHidden(key, config), false);
    assert.equal(isCanonicalPageHidden(key, readSidebarPages(record.pages), hidden), false);
  }
  assert.equal(isHubPageHidden('health', config), true);
});

test('Navigation writes exclude pinned_conversations and conversation_pins_supported, and /navigation merges never clear pins', () => {
  const pins = [{ conversation_id: 'chat-pin', machine_id: 'studio' }];
  const existing = {
    main: 'chat-main',
    leaders: ['dir-1'],
    pinned_conversations: pins,
    conversation_pins_supported: true,
    conversation_pins_orthogonal: true,
    start: 'home',
    pages: fixture.web
  };
  const putPayload = buildNavigationPutPayload({ start: 'inbox', pages: readSidebarPages(fixture.web) }, existing);
  assert.equal(Object.hasOwn(putPayload, 'pinned_conversations'), false);
  assert.equal(Object.hasOwn(putPayload, 'conversation_pins_supported'), false);
  assert.equal(Object.hasOwn(putPayload, 'conversation_pins_orthogonal'), false);
  assert.equal(Object.hasOwn(putPayload, 'leaders'), false);

  const merged = mergeNavigationRecord(existing, {
    type: 'navigation',
    start: 'todos',
    pages: fixture.web,
    pinned_conversations: [],
    conversation_pins_supported: false,
    conversation_pins_orthogonal: false
  });
  assert.deepEqual(merged.pinned_conversations, pins);
  assert.equal(merged.conversation_pins_supported, true);
  assert.equal(merged.conversation_pins_orthogonal, true);
  assert.deepEqual(merged.leaders, ['dir-1']);
  assert.equal(merged.start, 'todos');
});
