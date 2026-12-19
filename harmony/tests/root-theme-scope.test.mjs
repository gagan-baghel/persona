import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';

// ArkUI records every component first rendered inside a WithTheme scope and forgets them only when that scope is
// destroyed. A scope around an @Entry page lives as long as the process, so its records grew until the JS heap ran
// out (#30971). Pages take their look from ArkUI's default theme instead; WithTheme stays in short-lived containers.

const pagesDir = new URL('../entry/src/main/ets/pages/', import.meta.url);

function body(source, start) {
  const open = source.indexOf('{', start);
  let depth = 0;
  for (let i = open; i < source.length; i++) {
    if (source[i] === '{') depth++;
    else if (source[i] === '}' && --depth === 0) return source.slice(open + 1, i);
  }
  throw new Error('unbalanced braces');
}

function entryBuild(source) {
  const entry = source.indexOf('@Entry');
  if (entry < 0) return null;
  const build = source.indexOf('\n  build() {', entry);
  assert.ok(build > 0, 'an @Entry struct has a build()');
  return body(source, build);
}

test('no @Entry page wraps its root in a WithTheme scope', () => {
  const pages = readdirSync(pagesDir).filter((name) => name.endsWith('.ets'));
  let checked = 0;
  for (const name of pages) {
    const build = entryBuild(readFileSync(new URL(name, pagesDir), 'utf8'));
    if (build === null) continue;
    checked++;
    assert.doesNotMatch(build, /\bWithTheme\(/, `${name}: build() must not contain a WithTheme scope`);
  }
  assert.ok(checked > 0);
});

test('the app root applies its look through the default theme, before the first build and on every change', () => {
  const index = readFileSync(new URL('Index.ets', pagesDir), 'utf8');
  assert.match(index, /@Computed get rootTheme\(\): CustomTheme \{ return nativeLookTheme\(this\.look, this\.model\.style, this\.environment\.dark\); \}/);
  assert.match(index, /@Monitor\('rootTheme'\) rootThemeChanged\(\): void \{ ThemeControl\.setDefaultTheme\(this\.rootTheme\); \}/);
  const appear = body(index, index.indexOf('\n  aboutToAppear(): void {'));
  assert.match(appear.trimStart(), /^ThemeControl\.setDefaultTheme\(this\.rootTheme\);/);
  // The root ThemeScope still mirrors the applied theme's tokens into Colors.
  assert.match(entryBuild(index), /ThemeScope\(\{ systemControls:/);
});
