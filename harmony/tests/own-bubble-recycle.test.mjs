import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

// The chat list recycles a bubble for a new message. MarkdownText renders its blocks with a keyed ForEach whose items
// are built once per key, so a key that does not change with the text keeps drawing the earlier message. The owner's
// own bubbles were keyed by block kind alone and showed an earlier prompt in place of the newest one until redrawn.
const src = readFileSync(resolve(dirname(fileURLToPath(import.meta.url)), '../entry/src/main/ets/components/MarkdownText.ets'), 'utf8');

function body(signature) {
  const start = src.indexOf(signature);
  assert.ok(start >= 0, `${signature} is defined`);
  return src.slice(start, src.indexOf('\n  }\n', start));
}

test('own-message blocks are keyed by their text, like replies', () => {
  const parse = body('  private parseBlocks(): void {');
  assert.doesNotMatch(parse, /this\.ownMessage \|\| block\.kind === 'table'/);
  assert.match(parse, /const value = block\.kind === 'table' \? block\.kind : block\.source;/);
});

test('a replaced text and a reused component drop the old block wrappers', () => {
  assert.match(body("  @Monitor('text', 'messageId', 'extractTranslationSlots') textChanged(): void {"),
    /if \(replaced\) \{[^}]*this\.blocks = \[\];[^}]*\}/);
  const reuse = body('  aboutToReuse(): void {');
  assert.ok(reuse.indexOf('this.blocks = [];') >= 0 && reuse.indexOf('this.blocks = [];') < reuse.indexOf('this.parseBlocks();'),
    'reuse clears the wrappers before parsing the new text');
});
