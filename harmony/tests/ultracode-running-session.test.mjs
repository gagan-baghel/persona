import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { ultracodeOffered, ultracodeRefusalKey, ultracodeSwitch } from '../entry/src/main/ets/core/Ultracode.ts';

// Claude Code's ultracode switch on a running Agent, as the web offers it (web/src/lib/ultracode.ts).
const claude = { agent: 'claude', status: 'idle', capabilities: { modes: true } };

test('the switch is offered on a running Claude Code Agent when the hub has it', () => {
  assert.equal(ultracodeOffered(claude, ['ultracode'], true), true);
  assert.equal(ultracodeOffered(claude, [], true), false, 'an older hub shows nothing');
  assert.equal(ultracodeOffered(claude, ['ultracode'], false), false, 'modes cannot change now');
  assert.equal(ultracodeOffered({ ...claude, status: 'offline' }, ['ultracode'], true), false);
  assert.equal(ultracodeOffered({ ...claude, agent: 'codex' }, ['ultracode'], true), false);
  assert.equal(ultracodeOffered({ ...claude, source_kind: 'runtime' }, ['ultracode'], true), false);
  assert.equal(ultracodeOffered({ ...claude, assistant: true }, ['ultracode'], true), false);
});

test('the switch stands where the node saw it, or where this device just put it', () => {
  assert.equal(ultracodeSwitch(claude).on, false, 'unknown is drawn off');
  assert.equal(ultracodeSwitch({ ...claude, ultracode: true }).on, true);
  assert.equal(ultracodeSwitch({ ...claude, ultracode: false }, { on: true }).on, true);
  assert.equal(ultracodeSwitch(claude).lineKey, 'ultracode_subtitle');
});

test('a queued change and the node\'s reason are said under it', () => {
  const queued = { ...claude, ultracode_pending: true };
  assert.equal(ultracodeSwitch(queued, { on: true }).lineKey, 'ultracode_pending');
  assert.equal(ultracodeSwitch(queued).lineKey, 'ultracode_pending_other');
  const noted = ultracodeSwitch({ ...claude, ultracode_note: ' 输入框里有草稿 ' }); // i18n-ignore: node data
  assert.equal(noted.lineKey, '');
  assert.equal(noted.note, '输入框里有草稿'); // i18n-ignore: node data
});

test('refusals have words of their own', () => {
  assert.equal(ultracodeRefusalKey('node_outdated'), 'ultracode_node_outdated');
  assert.equal(ultracodeRefusalKey('ultracode_unsupported'), 'ultracode_unsupported');
  assert.equal(ultracodeRefusalKey('busy'), '');
});

test('the model chip\'s menu changes it with its own /modes request', () => {
  const chip = readFileSync(new URL('../entry/src/main/ets/components/SessionComposerModeChip.ets', import.meta.url), 'utf8');
  const modes = readFileSync(new URL('../entry/src/main/ets/models/SessionComposerModes.ets', import.meta.url), 'utf8');
  assert.match(chip, /this\.modes\.ultracodeOffered\(this\.model\)/);
  assert.match(chip, /this\.change\('ultracode'/);
  assert.match(modes, /field === 'ultracode' \? Wire\.payload\(\['ultracode'\], \[value === 'on'\]\)/);
});
