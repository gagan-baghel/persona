import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const harmonyRoot = new URL('../', import.meta.url);
const repoRoot = new URL('../../', import.meta.url);
const componentPath = 'entry/src/main/ets/components/PushInterceptsSheet.ets';

const readJson = (url) => JSON.parse(readFileSync(url, 'utf8'));
const harmonyValue = (locale, file, key) => {
  const table = readJson(new URL(`entry/src/main/resources/${locale}/element/${file}.json`, harmonyRoot));
  return table.string.find((entry) => entry.name === key)?.value;
};
const webValue = (locale, key) => {
  const table = readJson(new URL(`web/src/i18n/locales/${locale}/settings-notifications.json`, repoRoot));
  return table[key];
};

test('PushInterceptsSheet renders the push grading toggle only after a successful read', () => {
  const source = readFileSync(new URL(componentPath, harmonyRoot), 'utf8');
  const appearance = source.slice(source.indexOf('aboutToAppear()'), source.indexOf('aboutToDisappear()'));
  const scopeChange = source.slice(source.indexOf('onModelChanged()'), source.indexOf('private clearTimer()'));
  const refresh = source.slice(source.indexOf('private async refreshAll()'), source.indexOf('private async toggleLnMode('));

  assert.match(source, /@Local private lnModeLoaded: boolean = false;/);
  assert.match(appearance, /this\.lnModeLoaded = false;/);
  assert.match(scopeChange, /this\.lnModeLoaded = false;/);
  assert.match(refresh, /if \(!owner\.connected && !owner\.demo\) \{[\s\S]*?this\.lnModeLoaded = false;/);
  assert.match(refresh, /this\.lnModeEnabled = enabled;\s*this\.lnModeLoaded = true;/);
  assert.match(refresh, /catch \(err\) \{[\s\S]*?this\.lnModeLoaded = false;/);
  assert.match(source, /if \(this\.lnModeLoaded\) \{\s*Toggle\(\{ type: ToggleType\.Switch, isOn: this\.lnModeEnabled \}\)/);
  assert.match(source, /if \(!this\.lnModeLoaded \|\| this\.togglingMode \|\| nextEnabled === this\.lnModeEnabled\) return;/);
});

test('PushInterceptsSheet preserves a loaded mode when only the held-push read fails', () => {
  const source = readFileSync(new URL(componentPath, harmonyRoot), 'utf8');
  const refresh = source.slice(source.indexOf('private async refreshAll()'), source.indexOf('private async toggleLnMode('));

  assert.match(refresh, /let modeRead = false;/);
  assert.match(refresh, /this\.lnModeLoaded = true;\s*modeRead = true;/);
  assert.match(refresh, /catch \(err\) \{[\s\S]*?if \(!modeRead\) \{\s*this\.lnModeLoaded = false;\s*\}/);
  assert.match(refresh, /if \(!modeRead && \(status === 404 \|\| status === 405\)\) \{/);
});

test('PushInterceptsSheet shows the off-state note only after a confirmed disabled read', () => {
  const source = readFileSync(new URL(componentPath, harmonyRoot), 'utf8');

  assert.match(source, /if \(this\.lnModeLoaded && !this\.lnModeEnabled\) \{[\s\S]*?Text\(tr\('push_ln_mode_off_note'\)\)/);
});

test('Harmony push grading copy matches the default-on hub and the off-state decision gate', () => {
  const locales = [
    ['base', 'en'],
    ['en_US', 'en'],
    ['zh_CN', 'zh-Hans'],
    ['ja_JP', 'ja']
  ];
  for (const [harmonyLocale, webLocale] of locales) {
    assert.equal(
      harmonyValue(harmonyLocale, 'assistant_notifications', 'notif_prefs_ln_mode_footer'),
      webValue(webLocale, 'low_distraction_footer'),
      `${harmonyLocale} footer must match #22529`
    );
  }

  const offNotes = {
    base: 'Low-Distraction Mode is off. Non-decision pushes go out without grading; notification and phone-ring requests still follow the server-side decision-rights gate.',
    en_US: 'Low-Distraction Mode is off. Non-decision pushes go out without grading; notification and phone-ring requests still follow the server-side decision-rights gate.',
    zh_CN: '低打扰模式已关闭。非决策类推送不再分级；通知与响铃请求仍受服务端决策权限门禁限制。',
    ja_JP: '低ノイズモードはオフです。判断を必要としない通知は通常どおり配信されますが、通知・着信リクエストには引き続きサーバー側の決定権限ゲートが適用されます。'
  };
  for (const [locale, expected] of Object.entries(offNotes)) {
    assert.equal(harmonyValue(locale, 'string', 'push_ln_mode_off_note'), expected, `${locale} off-state note`);
  }
});
