import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const componentsRoot = new URL('../entry/src/main/ets/components/', import.meta.url);
const readComponent = (name) => readFileSync(new URL(name, componentsRoot), 'utf8');

const WAVE24E_FILES = [
  'StandingAuthSheet.ets',
  'AlwaysGrantsSection.ets',
  'PhoneAllChats.ets',
  'ComputerScreenPage.ets',
  'SessionTools.ets',
  'PushInterceptsSheet.ets',
  'AdminWorkspacePage.ets',
  'ExtensionView.ets'
];

test('Wave 24E: zero raw system colors, legacy Tokens.{title,body,meta,caption}, ohos_ic_public_more, or non-reactive fontScale', () => {
  for (const file of WAVE24E_FILES) {
    const src = readComponent(file);
    assert.doesNotMatch(src, /\$r\('sys\.color\.comp_background_(?:tertiary|secondary)'\)/, `${file} must not use raw sys.color.comp_background_*`);
    assert.doesNotMatch(src, /\$r\('sys\.color\.font_(?:secondary|primary|emphasize)'\)/, `${file} must not use raw sys.color.font_*`);
    assert.doesNotMatch(src, /\$r\('app\.color\.persona_danger'\)/, `${file} must use Colors.danger instead of raw app.color.persona_danger`);
    assert.doesNotMatch(src, /ohos_ic_public_more/, `${file} must use SymbolGlyph ellipsis_circle instead of ohos_ic_public_more`);
    assert.doesNotMatch(src, /\bTokens\.(title|body|meta|caption)\b/, `${file} must not use legacy Tokens.{title,body,meta,caption}`);
    assert.doesNotMatch(src, /\bnativeEnvironment\.fontScale\b/, `${file} must read reactive this.env.fontScale`);
  }
});

test('Wave 24E: StandingAuthSheet & AlwaysGrantsSection fix clipped wide hit targets and polish layout', () => {
  const standing = readComponent('StandingAuthSheet.ets');
  const always = readComponent('AlwaysGrantsSection.ets');

  assert.doesNotMatch(standing, /ButtonStyles\.touchRegion\(Tokens\.controlBar\)/);
  assert.doesNotMatch(always, /ButtonStyles\.touchRegion\(Tokens\.controlBar\)/);
  assert.match(standing, /ButtonStyles\.barTouchRegion\(Tokens\.controlBar\)/);
  assert.match(always, /ButtonStyles\.barTouchRegion\(Tokens\.controlBar\)/);

  assert.match(standing, /Colors\.codeSurface/);
  assert.match(standing, /Colors\.hairlineGlass/);
  assert.match(standing, /\.labelStyle\(\{\s*maxLines:\s*1,\s*overflow:\s*TextOverflow\.Ellipsis\s*\}\)/);
  assert.match(standing, /FlexWrap\.Wrap[\s\S]*?alignContent:\s*FlexAlign\.Center/);
  assert.match(standing, /\.cachedCount\(5\)/);
  assert.match(standing, /Refresh\(\{\s*refreshing:\s*\$\$this\.pullRefreshing\s*\}\)/);
  assert.match(standing, /Tokens\.typeLineHeightVp\(/);
  assert.match(always, /Tokens\.typeLineHeightVp\(/);
});

test('Wave 24E: PhoneAllChats upgrades chip/undo/header touch regions, reactive env, and floating toast', () => {
  const src = readComponent('PhoneAllChats.ets');

  assert.match(src, /Tokens\.controlCompact/);
  assert.match(src, /ButtonStyles\.barTouchRegion\(Tokens\.controlCompact\)/);
  assert.match(src, /ButtonStyles\.barTouchRegion\(38\)/);
  assert.match(src, /ButtonStyles\.touchRegion\(40\)/);
  assert.match(src, /padding\(\{\s*left:\s*56,\s*right:\s*56\s*\}\)/);
  assert.match(src, /Colors\.toastSurface/);
  assert.match(src, /PhoneStyle\.floatingBorder\(this\.env\.dark\)/);
  assert.match(src, /Colors\.pressOverlay/);
  assert.match(src, /\.cachedCount\(5\)/);
  assert.match(src, /Tokens\.typeLineHeightVp\(/);
  assert.match(src, /Haptics\./);
  assert.match(src, /AssistantChatTitle\(/);
  assert.match(src, /AssistantChatStateMark\(/);
  assert.match(src, /\.id\('shell\.all_chats'\)/);
});

test('Wave 24E: ComputerScreenPage migrates typography, elevates cards/keycaps, and preserves lifecycle methods', () => {
  const src = readComponent('ComputerScreenPage.ets');

  assert.match(src, /@Local private env:\s*NativeEnvironment\s*=\s*nativeEnvironment;/);
  assert.match(src, /Tokens\.typeSize\('pageTitle',\s*this\.env\.isCompactSlab\)/);
  assert.match(src, /Tokens\.typeLineHeightVp\(/);
  assert.match(src, /ButtonStyles\.barTouchRegion\(Tokens\.controlCompact\)/);
  assert.match(src, /minWidth:\s*68,\s*minHeight:\s*Tokens\.touch/);
  assert.match(src, /Tokens\.tabularNumerals/);
  assert.match(src, /Colors\.hairlineGlass/);
  assert.match(src, /Colors\.dangerWash/);
  assert.match(src, /Colors\.secondaryGlassInk/);
  assert.match(src, /Motion\.release\(this\.env\.reduceMotion\)/);
  assert.match(src, /Haptics\./);
  assert.match(src, /id\('screen\.zoom\.reset'\)/);
});

test('Wave 24E: SessionTools normalizes touch regions, SelectStyles.inline, inputs, and Preview cards', () => {
  const src = readComponent('SessionTools.ets');

  assert.match(src, /ButtonStyles\.barTouchRegion\(34\)/);
  assert.match(src, /ButtonStyles\.touchRegion\(buttonHeight\)/);
  assert.match(src, /ButtonStyles\.barTouchRegion\(Tokens\.controlCompact\)/);
  assert.match(src, /ButtonStyles\.barTouchRegion\(40\)/);
  assert.match(src, /ButtonStyles\.barTouchRegion\(28\)/);
  assert.match(src, /ButtonStyles\.barTouchRegion\(36\)/);
  assert.match(src, /Select\([\s\S]*?SelectStyles\.inline[\s\S]*?\.id\('session\.files\.conflict'\)/);
  assert.match(src, /Select\([\s\S]*?SelectStyles\.inline[\s\S]*?\.id\('session\.git\.branch'\)/);
  assert.match(src, /PersonaStatusPill\(/);
  assert.match(src, /summarizeUnifiedDiff/);
  assert.match(src, /gitMarkBadgeLabel/);
  assert.match(src, /terminalKeyButton/);
  assert.match(src, /compactHeader/);
  assert.match(src, /this\.paneWidth < 400/);
  assert.match(src, /compactFolderBreadcrumbBar/);
});

test('Wave 24E: PushInterceptsSheet adds line heights, wrapping error banner, barTouchRegion, and P1/P2 distinction', () => {
  const src = readComponent('PushInterceptsSheet.ets');

  assert.match(src, /Tokens\.typeLineHeightVp\(/);
  assert.match(src, /\.maxLines\(1\)\s*\.flexShrink\(0\)/);
  assert.match(src, /\.alignItems\(VerticalAlign\.Top\)/);
  assert.match(src, /ButtonStyles\.barTouchRegion\(Tokens\.controlBar\)/);
  assert.match(src, /Colors\.hairlineGlass/);
  assert.match(src, /\.accessibilityText\(tr\('push_ln_mode_title'\)\)/);
  assert.match(src, /PersonaStatusPill\(/);
  assert.match(src, /id\('push\.intercepts\.disabled'\)/);
});

test('Wave 24E: AdminWorkspacePage elevates cards/inputs/feedback banners and preserves invariants', () => {
  const src = readComponent('AdminWorkspacePage.ets');

  assert.match(src, /PhoneStyle\.cardRadius/);
  assert.match(src, /PhoneStyle\.cardBorder\(this\.env\.dark\)/);
  assert.match(src, /PhoneStyle\.cardElevation\(this\.env\.dark\)/);
  assert.match(src, /Colors\.codeSurface/);
  assert.match(src, /Colors\.dangerWash/);
  assert.match(src, /Colors\.needsWash/);
  assert.match(src, /Tokens\.tabularNumerals/);
  assert.match(src, /SymbolGlyph\(\$r\('sys\.symbol\.ellipsis_circle'\)\)/);
  assert.match(src, /Haptics\./);
  assert.match(src, /Toggle\(\{ type: ToggleType\.Switch, isOn: Wire\.bool\(this\.workspace\.hubUpdate, 'auto'\) \}\)\.enabled\(this\.writeAllowed\(\) && !this\.workspace\.hubUpdateWorking\(\)\)/);
});

test('Wave 24E: ExtensionView upgrades cards, tinted badges, responsive tiles, and action icons', () => {
  const src = readComponent('ExtensionView.ets');

  assert.match(src, /PhoneStyle\.cardBorder\(this\.env\.dark\)/);
  assert.match(src, /PhoneStyle\.cardElevation\(this\.env\.dark\)/);
  assert.match(src, /Tokens\.radiusCard/);
  assert.match(src, /toneColor\(/);
  assert.match(src, /toneWash\(/);
  assert.match(src, /inCarousel \? \(this\.isCompact\(\) \? 176 : 200\) : \(this\.isCompact\(\) \|\| this\.env\.fontScale >= 1\.6 \? '100%' : '48%'\)/);
  assert.match(src, /SymbolGlyph\(\$r\('sys\.symbol\.ellipsis_circle'\)\)/);
  assert.match(src, /button\.value\.tone === 'danger' \? Colors\.danger/);
  assert.match(src, /Haptics\./);
});
