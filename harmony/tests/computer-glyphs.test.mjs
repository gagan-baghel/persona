import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const source = path => readFileSync(new URL('../entry/src/main/ets/' + path, import.meta.url), 'utf8');

test('computers keep the computer glyph; the phone and tablet glyph is only for signed-in devices', () => {
  const symbols = source('design/Symbols.ets');
  assert.match(symbols, /static readonly machine: Resource = \$r\('sys\.symbol\.computer'\);/);
  assert.match(symbols, /static readonly device: Resource = \$r\('sys\.symbol\.pad_and_iphone'\);/);
  for (const path of ['components/MachineDirectory.ets', 'components/ProjectsPage.ets', 'pages/Index.ets', 'design/DeviceMark.ets',
    'components/AssistantWelcome.ets']) {
    assert.doesNotMatch(source(path), /Symbols\.device\b/, path + ' draws a computer, not a signed-in device');
  }
});
