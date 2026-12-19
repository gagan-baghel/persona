import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

// A long-pressed message is lifted over the chat. The lifted content's props are bound to `liftMessage`
// and re-read while it animates away, so dismissing it must not clear the message (that crashed with
// "Cannot read property role of undefined"). Closing `liftOpen` alone stops every lifted action.
const src = readFileSync(resolve(dirname(fileURLToPath(import.meta.url)), '../entry/src/main/ets/components/Conversation.ets'), 'utf8');

function didDismissBody() {
  const match = src.match(/didDismiss:\(\):void => \{([^}]*)\}/);
  assert.ok(match, 'the lift presentation has a didDismiss handler');
  return match[1];
}

test('dismissing the lift keeps the message and frame the content is still bound to', () => {
  const state = { liftOpen: true, liftMessage: { id: 'm', role: 'assistant', text: 'hi' }, liftFrame: { left: 0 }, ownedLift: {} };
  new Function(didDismissBody()).call(state);
  assert.equal(state.liftOpen, false);
  assert.equal(state.ownedLift, undefined);
  assert.equal(state.liftMessage.role, 'assistant', 'the bound props can still read the message');
  assert.deepEqual(state.liftFrame, { left: 0 });
});

test('lifted actions are gated on liftOpen, so a dismissed lift does nothing', () => {
  const start = src.indexOf('  private currentLift(): ChatMessage | undefined {');
  assert.ok(start >= 0, 'currentLift is defined');
  assert.match(src.slice(start, src.indexOf('\n  }\n', start)), /return this\.liftOpen && /);
});
