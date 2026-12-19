import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import test from 'node:test';
import * as review from '../entry/src/main/ets/core/ReviewShares.ts';

const src = readFileSync(new URL('../entry/src/main/ets/components/ReviewCenterPage.ets', import.meta.url), 'utf8');
const fieldsAndMethods = src.slice(src.indexOf('  @Local private nowMs:'), src.indexOf('  @Builder listCard('))
  .replace(/@Local\s+|@Computed\s+|@Monitor\([^)]*\)\s*/g, '');
const compile = text => stripTypeScriptTypes(text, { mode: 'transform' });
const pageSizeDefinition = src.match(/^const REVIEW_PAGE_SIZE: number = \d+;/m)?.[0] ?? '';
const Page = new Function(...Object.keys(review), compile(pageSizeDefinition) + 'return ' + compile('class Page {' + fieldsAndMethods + '}'))(...Object.values(review));

// Count what the real builder passes to ArkUI, not just what the helper promises to return.
function iteration(type, callback) {
  const repeat = `Repeat<${type}>(`;
  let expr;
  if (src.includes(repeat)) {
    const start = src.indexOf(repeat) + repeat.length;
    expr = src.slice(start, src.indexOf(').each(', start));
  } else {
    const end = src.indexOf(callback); assert.notEqual(end, -1, callback);
    expr = src.slice(src.lastIndexOf('ForEach(', end) + 'ForEach('.length, end).trim().replace(/,$/, '');
  }
  return new Function(...Object.keys(review), 'return ' + compile('(function(bundle: ReviewDetailBundle, group: ReviewThreadGroup) { const entry = {item: group}; return ' + expr + '; })'))(...Object.values(review));
}
const roots = iteration('ReviewThreadGroup', '(group: ReviewThreadGroup) => {');
const replies = iteration('ReviewExternalComment', '(reply: ReviewExternalComment) => {');
const events = iteration('ReviewCommentEvent', '(ev: ReviewCommentEvent, idx: number) => {');
const N = 2401;
function makePage(comments, events = []) {
  const detail = review.parseReviewDetailResponse({review: {id: 'share', markdown: 'Complete'}, comments, events});
  const model = {scope: () => 'scope', pairingRevision: () => 1, demo: false};
  const page = Object.assign(new Page(), {model, store: {detail, selectedId: 'share'}});
  page.selectEditor('share'); return page;
}
function visit(page, key, rows, expected) {
  const first = rows();
  assert.ok(first.length > 0 && first.length <= 24, `first page builds ${first.length} of ${expected.length} rows`);
  const seen = first.slice();
  for (let i = 1; seen.length < expected.length; i++) {
    page.selectPage(key, i); const part = rows();
    assert.ok(part.length > 0 && part.length <= first.length); seen.push(...part);
  }
  assert.deepEqual(seen, expected);
  assert.deepEqual(rows().at(-1), expected.at(-1));
  page.selectPage(key, 0); assert.deepEqual(rows(), first);
}

test('many root threads build in bounded pages, in filter order, without resetting an editor', () => {
  const page = makePage(Array.from({length: N}, (_, i) => ({id: `t${i}`, section_key: i % 2 ? 'a' : 'b'})));
  page.sectionFilter = 'a'; page.activeThreadId = 't1'; page.editReply('Unsent reply');
  const detail = page.store.detail;
  visit(page, 'threads', () => roots.call(page, detail).map(g => g.root), detail.comments.filter(c => c.section_key === 'a'));
  assert.equal(page.activeThreadId, 't1'); assert.equal(page.replyDraft, 'Unsent reply'); assert.equal(page.sectionFilter, 'a');
});

test('an individual thread with many replies has its own bounded pages including the last reply', () => {
  const page = makePage([{id:'root'}, {id:'other'}, ...Array.from({length: N}, (_, i) => ({id:`r${i}`, parent_id:'root', body:`Reply ${i}`})),
    {id:'child', parent_id:'other'}]);
  const detail = page.store.detail, groups = review.buildReviewThreadGroups(detail.comments);
  visit(page, 'replies.root', () => replies.call(page, detail, groups[0]), groups[0].replies);
  page.selectPage('replies.root', 2);
  assert.deepEqual(replies.call(page, detail, groups[1]).map(c => c.id), ['child']);
  page.selectEditor('another'); assert.equal(replies.call(page, detail, groups[0])[0].id, 'r0');
});

test('many section filters stay bounded and the last section can be selected without losing a draft', () => {
  const sections = iteration('string', '(secKey: string) => {');
  const comments = Array.from({length: N}, (_, i) => ({id:`t${i}`, section_key:`chapter-${i}`}));
  const page = makePage(comments);
  page.editReply('Unsent reply'); page.selectPage('threads', 3);
  visit(page, 'sections', () => sections.call(page, page.store.detail), comments.map(c => c.section_key));
  page.selectPage('sections', N); page.chooseSection(sections.call(page, page.store.detail).at(-1));
  assert.deepEqual(roots.call(page, page.store.detail).map(g => g.root.id), [`t${N - 1}`]);
  assert.equal(page.pageIndex('threads', N), 0); assert.equal(page.replyDraft, 'Unsent reply');
});

test('the ledger pages all events in wire order and clamps the last page after refresh', () => {
  const page = makePage([], Array.from({length: N}, (_, i) => ({id:`e${i}`, event_kind:'recorded', note:`Event ${i}`})));
  page.detailTab = 'ledger';
  visit(page, 'ledger', () => events.call(page, page.store.detail), page.store.detail.events);
  page.selectPage('ledger', N); page.store.detail = {...page.store.detail, events: page.store.detail.events.slice(0, 2)};
  assert.deepEqual(events.call(page, page.store.detail).map(e => e.id), ['e0','e1']);
});

test('a mounted ledger reads a replacement owner GET, not the bundle passed on first mount', () => {
  const page = makePage([], [{id: 'a', note: 'Before'}]);
  const first = page.store.detail, replacement = review.parseReviewDetailResponse({review: {id: 'share'},
    events: [{id: 'a', note: 'Edited'}, {id: 'b', note: 'New'}]});
  const mountedRows = () => events.call(page, first).map(e => [e.id, e.note]);
  assert.deepEqual(mountedRows(), [['a', 'Before']]);
  page.store.detail = replacement;
  assert.deepEqual(mountedRows(), [['a', 'Edited'], ['b', 'New']]);
});

// Replay the documented binding contract: ForEach retains the original generator argument
// for a surviving key; Repeat keeps its row handle and updates the handle's item. Evaluate the
// actual key and Text() expression, including the handle passed into the thread builder.
function retainedText(page, type, field, original, refreshed) {
  const repeat = src.includes(`Repeat<${type}>(`);
  const keyStart = repeat ? src.indexOf('.key(', src.indexOf(`Repeat<${type}>(`)) + 5 :
    src.indexOf('(', src.indexOf('},', src.indexOf(type === 'ReviewThreadGroup' ? 'this.threadCard(bundle,' :
      type === 'ReviewExternalComment' ? ".id('review_center.reply.'" : ".id('review_center.ledger.'")) + 2);
  const keyEnd = repeat ? src.indexOf('\n', keyStart) : src.indexOf('\n          )', keyStart);
  const keySrc = src.slice(keyStart, keyEnd).trim().replace(repeat ? /\)$/ : /,$/, '');
  const key = new Function('bundle', 'return ' + compile('(' + keySrc + ')')).call(page, page.store.detail);
  const owner = type === 'ReviewThreadGroup' ? '(?:group|entry)' : type === 'ReviewExternalComment' ? 'reply' : 'ev';
  const attr = src.match(new RegExp('Text\\((' + owner + '(?:\\.item)?\\.' + field.replaceAll('.', '\\.') + ')\\)'))?.[1];
  assert.ok(attr, `missing Text attribute for ${field}`);
  const render = new Function(attr.split('.')[0], 'return ' + attr);
  const oldHandle = repeat ? {item: original} : original;
  assert.equal(render(oldHandle), 'Before');
  const sameKey = key(original, 0) === key(refreshed, 0);
  const handle = sameKey ? oldHandle : repeat ? {item: refreshed} : refreshed;
  if (repeat && sameKey) handle.item = refreshed;
  if (type === 'ReviewThreadGroup' && repeat) assert.match(src, /\.each\(\((\w+): RepeatItem<ReviewThreadGroup>\) => \{\s*this\.threadCard\([^\n]*, \1\)/);
  return render(handle);
}

test('retained discussion rows display an equal-length replacement with the same ID and timestamp', async t => {
  const page = makePage([{id:'root', body:'Before'}, {id:'reply', parent_id:'root', body:'Before'}], [{id:'event', note:'Before'}]);
  const [group] = page.threadGroups, [reply] = group.replies, [event] = page.store.detail.events;
  for (const [type, field, original, refreshed] of [
    ['ReviewThreadGroup', 'root.body', group, {...group, root: {...group.root, body:'Edited'}}],
    ['ReviewExternalComment', 'body', reply, {...reply, body:'Edited'}],
    ['ReviewCommentEvent', 'note', event, {...event, note:'Edited'}]
  ]) await t.test(type, () => assert.equal(retainedText(page, type, field, original, refreshed), 'Edited'));
});
