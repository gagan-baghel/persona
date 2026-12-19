import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

// #30924: on a phone the in-chat screen is a sheet whose content is drawn from `inChatScreenRow`.
// Closing must hide the sheet and keep that row until the sheet has gone, or the sheet empties
// mid-dismissal and never slides down.
const indexSrc = readFileSync(resolve(dirname(fileURLToPath(import.meta.url)), '../entry/src/main/ets/pages/Index.ets'), 'utf8');

function method(name) {
  const start = indexSrc.indexOf(`  private ${name}(): void {`);
  assert.ok(start >= 0, `${name} is defined`);
  const end = indexSrc.indexOf('\n  }\n', start);
  return indexSrc.slice(indexSrc.indexOf('{', start) + 1, end);
}

function panel(wide) {
  const state = { inChatScreenOpen: true, inChatScreenRow: { id: 'machine' }, inChatScreenSession: { id: 'session' }, wide: () => wide };
  state.closeInChatScreen = new Function(method('closeInChatScreen')).bind(state);
  state.releaseInChatScreen = new Function(method('releaseInChatScreen')).bind(state);
  return state;
}

function sheetOptions() {
  const start = indexSrc.indexOf('this.inChatScreenSheetSystem(), {');
  assert.ok(start >= 0, 'the phone presents the in-chat screen as a sheet');
  return indexSrc.slice(start, indexSrc.indexOf('\n    })', start));
}

test('closing the phone sheet keeps its content until the sheet has gone', () => {
  const state = panel(false);
  state.closeInChatScreen();
  assert.equal(state.inChatScreenOpen, false);
  assert.deepEqual(state.inChatScreenRow, { id: 'machine' }, 'the sheet still has its content while it slides down');
  assert.deepEqual(state.inChatScreenSession, { id: 'session' });

  const onDisappear = sheetOptions().match(/onDisappear: \(\) => \{([^}]*)\}/);
  assert.ok(onDisappear, 'the sheet has an onDisappear handler');
  new Function(onDisappear[1]).call(state);
  assert.equal(state.inChatScreenRow, undefined, 'the row is released once the sheet has gone');
  assert.equal(state.inChatScreenSession, undefined);
});

test('the wide split pane has no sheet and releases at once', () => {
  const state = panel(true);
  state.closeInChatScreen();
  assert.equal(state.inChatScreenOpen, false);
  assert.equal(state.inChatScreenRow, undefined);
  assert.equal(state.inChatScreenSession, undefined);
});

test('a late onDisappear does not release a panel that was opened again', () => {
  const state = panel(false);
  state.closeInChatScreen();
  state.inChatScreenOpen = true;
  state.inChatScreenRow = { id: 'other' };
  state.releaseInChatScreen();
  assert.deepEqual(state.inChatScreenRow, { id: 'other' });
});

test('a swipe-down dismissal goes through the same close', () => {
  assert.match(sheetOptions(), /onWillDismiss: \(dismiss: DismissSheetAction\) => \{ this\.closeInChatScreen\(\); dismiss\.dismiss\(\); \}/);
});
