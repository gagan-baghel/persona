import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';

const tokensSrc = readFileSync(new URL('../entry/src/main/ets/design/Tokens.ets', import.meta.url), 'utf8');
const Tokens = new Function(
  'return ' + stripTypeScriptTypes(tokensSrc.slice(tokensSrc.indexOf('export class Tokens')).replace('export class ', 'class '))
)();

const ROLES = [
  'largeTitle',
  'display',
  'pageTitle',
  'navTitle',
  'cardTitle',
  'bodyUi',
  'bodyReading',
  'secondary',
  'sectionHeader',
  'caption',
  'label',
  'badge',
  'codeBlock',
  'inlineCode',
  'buttonPrimary',
  'buttonSecondary',
  'metricHero',
  'metricCompact'
];

const SCALES = [0.85, 1, 1.15, 1.3, 1.45, 1.75, 2, 3.2];
const READING_ROLES = new Set(['bodyReading', 'inlineCode']);

test('Tokens exposes 18 PersonaTypeRole entries with monotonic scaling across 0.85x to 3.2x for standard and compact', () => {
  assert.equal(ROLES.length, 18);
  assert.equal(Tokens.tabularNumerals, '"tnum" 1');
  assert.equal(Tokens.proportionalNumerals, '"pnum" 1');
  assert.equal(Tokens.typeLargeTitle, 32);
  assert.equal(Tokens.compactBreakpointVp, 380);
  assert.equal(Tokens.isCompactWidth(0), false);
  assert.equal(Tokens.isCompactWidth(380), true);
  assert.equal(Tokens.isCompactWidth(381), false);

  for (const compact of [false, true]) {
    for (const role of ROLES) {
      const base = Tokens.typeSize(role, compact);
      assert.ok(base > 0, `${role} compact=${compact} base > 0`);
      let prev = 0;
      for (const scale of SCALES) {
        const eff = Tokens.effectiveFontVp(role, scale, compact);
        assert.ok(eff >= prev, `${role} compact=${compact} scale=${scale} monotonic (${eff} >= ${prev})`);
        prev = eff;

        const capped = Tokens.cappedFontVp(role, scale, compact);
        assert.match(capped, /^\d+(\.\d+)?vp$/);

        const lhStr = Tokens.typeLineHeightVp(role, scale, compact);
        assert.match(lhStr, /^\d+(\.\d+)?vp$/);
        const lh = Number.parseFloat(lhStr);
        assert.ok(lh + 0.05 >= 1.15 * eff, `${role} compact=${compact} scale=${scale} lineHeight ${lh} >= 1.15 * ${eff}`);
      }

      const at175 = Tokens.effectiveFontVp(role, 1.75, compact);
      const at200 = Tokens.effectiveFontVp(role, 2.0, compact);
      const at320 = Tokens.effectiveFontVp(role, 3.2, compact);
      if (READING_ROLES.has(role)) {
        assert.ok(at200 > at175, `${role} scales above 1.75x`);
        assert.ok(at320 > at200, `${role} scales up to 3.0x`);
        assert.ok(Math.abs(at320 - base * 3.0) < 1e-9);
      } else {
        assert.equal(at175, at200, `${role} compact=${compact} plateaus between 1.75x and 2.0x`);
        assert.equal(at200, at320, `${role} compact=${compact} plateaus between 2.0x and 3.2x`);
      }
    }
  }
});

test('badge floor, typeMinScaleFor, and PhoneStyle.scaledMetric honor compact slab bounds', () => {
  assert.equal(Tokens.effectiveFontVp('badge', 0.85, false), 12);
  assert.equal(Tokens.effectiveFontVp('badge', 0.85, true), 11);
  assert.ok(Tokens.effectiveFontVp('badge', 0.85, true) >= 11);

  assert.equal(Tokens.typeMinScaleFor(11), 0.96);
  assert.equal(Tokens.typeMinScaleFor(12), 0.96);
  assert.equal(Tokens.typeMinScaleFor(13), 0.92);
  assert.equal(Tokens.typeMinScaleFor(14), 0.90);
  assert.equal(Tokens.typeMinScaleFor(15), 0.90);
  assert.equal(Tokens.typeMinScaleFor(16), 0.88);
  assert.equal(Tokens.typeMinScaleFor(17), 0.88);
  assert.equal(Tokens.typeMinScaleFor(22), 0.85);

  const phoneStyleSrc = readFileSync(new URL('../entry/src/main/ets/design/PhoneStyle.ets', import.meta.url), 'utf8');
  const styleClass = phoneStyleSrc.slice(phoneStyleSrc.indexOf('export class PhoneStyle'), phoneStyleSrc.indexOf('export type NavigationMark')).replace('export class ', 'class ');
  const PhoneStyle = new Function('Tokens', 'Colors', '$r', 'return ' + stripTypeScriptTypes(styleClass))(Tokens, {}, () => ({}));
  assert.ok(Math.abs(PhoneStyle.scaledMetric(44, 58, 0.85) - 44 * 0.88) < 1e-9);
  assert.ok(Math.abs(PhoneStyle.scaledMetric(44, 58, 0.9) - 44 * 0.9) < 1e-9);
  assert.equal(PhoneStyle.scaledMetric(44, 58, 1), PhoneStyle.formSize(44, 58, 1));
  assert.equal(PhoneStyle.scaledMetric(44, 58, 1.5), PhoneStyle.formSize(44, 58, 1.5));
});

test('ButtonStyles.barTouchRegion, compact ButtonStyles reactivity, and SelectStyles.inline cache across fontScale and compact', () => {
  const controlsSrc = readFileSync(new URL('../entry/src/main/ets/design/Controls.ets', import.meta.url), 'utf8');
  const bodyStart = controlsSrc.indexOf('type PersonaButtonRole');
  const bodyEnd = controlsSrc.indexOf('/** Keep the first row in place');
  assert.ok(bodyStart >= 0 && bodyEnd > bodyStart, 'expected Controls.ets ButtonStyles/SelectStyles section');
  const code = stripTypeScriptTypes(controlsSrc.slice(bodyStart, bodyEnd))
    .replace(/export class /g, 'class ');

  const env = { fontScale: 1, isCompactSlab: false };
  const stubColors = {
    action: '#action',
    onAction: '#onAction',
    link: '#link',
    ink: '#ink',
    control: '#control',
    divider: '#divider',
    secondary: '#secondary',
    buttonPrimaryShadow: '#shadow'
  };
  const { ButtonStyles, SelectStyles } = new Function(
    'Tokens',
    'Colors',
    'nativeEnvironment',
    'ButtonStyleMode',
    'ControlSize',
    'Color',
    'FontWeight',
    'TextOverflow',
    `${code}\nreturn { ButtonStyles, SelectStyles };`
  )(
    Tokens,
    stubColors,
    env,
    { EMPHASIZED: 'emphasized', NORMAL: 'normal', TEXTUAL: 'textual' },
    { SMALL: 'small' },
    { Transparent: 'transparent' },
    { Normal: 'normal', Medium: 'medium' },
    { Ellipsis: 'ellipsis' }
  );

  // 1. barTouchRegion preserves full width ('100%') and guarantees >=44vp hit height centered vertically.
  assert.deepEqual(ButtonStyles.barTouchRegion(36), { x: 0, y: -4, width: '100%', height: 44 });
  assert.deepEqual(ButtonStyles.barTouchRegion(44), { x: 0, y: 0, width: '100%', height: 44 });
  assert.deepEqual(ButtonStyles.barTouchRegion(48), { x: 0, y: 0, width: '100%', height: 48 });

  // 2. ButtonStyles.{primary, secondary, quiet} react dynamically to nativeEnvironment.isCompactSlab.
  const makeRecorder = () => {
    const calls = {};
    const proxy = new Proxy({}, {
      get(_target, prop) {
        return (val) => {
          calls[prop] = val;
          return proxy;
        };
      }
    });
    return { calls, proxy };
  };

  env.isCompactSlab = false;
  const regPrimary = ButtonStyles.primary;
  const regSecondary = ButtonStyles.secondary;
  const regQuiet = ButtonStyles.quiet;
  env.isCompactSlab = true;
  const cmpPrimary = ButtonStyles.primary;
  const cmpSecondary = ButtonStyles.secondary;
  const cmpQuiet = ButtonStyles.quiet;

  assert.notEqual(regPrimary, cmpPrimary);
  assert.notEqual(regSecondary, cmpSecondary);
  assert.notEqual(regQuiet, cmpQuiet);
  assert.equal(ButtonStyles.primary, cmpPrimary);

  const recReg = makeRecorder();
  regPrimary.applyNormalAttribute(recReg.proxy);
  assert.equal(recReg.calls.fontSize, Tokens.typeSize('buttonPrimary', false));

  const recCmp = makeRecorder();
  cmpPrimary.applyNormalAttribute(recCmp.proxy);
  assert.equal(recCmp.calls.fontSize, Tokens.typeSize('buttonPrimary', true));

  const recSecCmp = makeRecorder();
  cmpSecondary.applyNormalAttribute(recSecCmp.proxy);
  assert.equal(recSecCmp.calls.fontSize, Tokens.typeSize('buttonSecondary', true));

  // 3. SelectStyles.inline caches per computed cappedFontVp('bodyUi', fontScale, compact).
  const expectedSizes = new Map();
  const mods = new Map();
  for (const compact of [false, true]) {
    env.isCompactSlab = compact;
    for (const scale of [0.85, 1.0, 1.75, 3.2]) {
      env.fontScale = scale;
      const mod = SelectStyles.inline;
      const vp = Tokens.cappedFontVp('bodyUi', scale, compact);
      expectedSizes.set(`${compact}:${scale}`, vp);
      mods.set(`${compact}:${scale}`, mod);

      const rec = makeRecorder();
      mod.applyNormalAttribute(rec.proxy);
      assert.deepEqual(rec.calls.font, { size: vp, weight: 'normal' });
      assert.deepEqual(rec.calls.optionFont, { size: vp, weight: 'normal' });
      assert.deepEqual(rec.calls.selectedOptionFont, { size: vp, weight: 'medium' });
      assert.deepEqual(rec.calls.responseRegion, { x: 0, y: -4, width: '100%', height: 44 });
    }
    // 1.75x and 3.2x both plateau at bodyUi maxScale (1.35x) and share the same cached modifier.
    assert.equal(mods.get(`${compact}:1.75`), mods.get(`${compact}:3.2`));
    assert.notEqual(mods.get(`${compact}:0.85`), mods.get(`${compact}:1`));
    assert.notEqual(mods.get(`${compact}:1`), mods.get(`${compact}:1.75`));
  }
  // Regular vs compact at 1.0x have distinct sizes (16vp vs 15vp) and distinct cached modifiers.
  assert.notEqual(mods.get('false:1'), mods.get('true:1'));
  // Same size across compact=false/0.85 (14.1vp) vs compact=true/0.85 (13.2vp) stays distinct.
  assert.notEqual(expectedSizes.get('false:0.85'), expectedSizes.get('true:0.85'));
  assert.notEqual(mods.get('false:0.85'), mods.get('true:0.85'));
});
