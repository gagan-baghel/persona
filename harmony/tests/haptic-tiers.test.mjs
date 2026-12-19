import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import {
  HAPTIC_PRESET_IDS,
  HAPTIC_TIER_ORDER,
  HAPTIC_TIER_SPECS,
  getHapticTierSpec,
  presetFallbackChain,
  resolveHapticPreset,
  shouldEmitHaptic
} from '../entry/src/main/ets/core/HapticTiers.ts';

test('HapticTiers defines all 8 graded tiers with valid SDK preset IDs, intensities (45..100), and usages', () => {
  assert.deepEqual(HAPTIC_TIER_ORDER, [
    'tick',
    'selection',
    'impactLight',
    'impactMedium',
    'impactHeavy',
    'success',
    'warning',
    'error'
  ]);

  const validPresets = new Set(Object.values(HAPTIC_PRESET_IDS));
  const validUsages = new Set(['physicalFeedback', 'touch', 'notification']);

  // Exact SDK @ohos.vibrator.d.ts string values
  assert.equal(HAPTIC_PRESET_IDS.CLOCK_TIMER, 'haptic.clock.timer');
  assert.equal(HAPTIC_PRESET_IDS.EFFECT_SOFT, 'haptic.effect.soft');
  assert.equal(HAPTIC_PRESET_IDS.EFFECT_HARD, 'haptic.effect.hard');
  assert.equal(HAPTIC_PRESET_IDS.EFFECT_SHARP, 'haptic.effect.sharp');
  assert.equal(HAPTIC_PRESET_IDS.EFFECT_NOTICE_SUCCESS, 'haptic.notice.success');
  assert.equal(HAPTIC_PRESET_IDS.EFFECT_NOTICE_WARNING, 'haptic.notice.warning');
  assert.equal(HAPTIC_PRESET_IDS.EFFECT_NOTICE_FAILURE, 'haptic.notice.fail');

  for (const tier of HAPTIC_TIER_ORDER) {
    const spec = getHapticTierSpec(tier);
    assert.equal(spec.tier, tier);
    assert.ok(validPresets.has(spec.effectId), `${tier} primary preset ${spec.effectId}`);
    assert.ok(spec.intensity >= 45 && spec.intensity <= 100, `${tier} intensity ${spec.intensity}`);
    assert.ok(validUsages.has(spec.usage), `${tier} usage ${spec.usage}`);
    assert.ok(spec.fallbackPresets.length >= 1, `${tier} has fallback presets`);
    for (const fallback of spec.fallbackPresets) {
      assert.ok(validPresets.has(fallback), `${tier} fallback preset ${fallback}`);
    }
    assert.ok(spec.fallbackDurationMs > 0 && spec.fallbackDurationMs <= 50);
  }

  // Impact intensity strictly increases from tick -> selection -> impactLight -> impactMedium -> impactHeavy
  assert.ok(HAPTIC_TIER_SPECS.tick.intensity < HAPTIC_TIER_SPECS.selection.intensity);
  assert.ok(HAPTIC_TIER_SPECS.selection.intensity < HAPTIC_TIER_SPECS.impactLight.intensity);
  assert.ok(HAPTIC_TIER_SPECS.impactLight.intensity < HAPTIC_TIER_SPECS.impactMedium.intensity);
  assert.ok(HAPTIC_TIER_SPECS.impactMedium.intensity < HAPTIC_TIER_SPECS.impactHeavy.intensity);
});

test('presetFallbackChain and resolveHapticPreset fall back cleanly when primary presets are unsupported', () => {
  const heavyChain = presetFallbackChain('impactHeavy');
  assert.deepEqual(heavyChain, ['haptic.effect.sharp', 'haptic.effect.hard', 'haptic.effect.soft']);

  assert.equal(
    resolveHapticPreset('impactHeavy', (id) => id === 'haptic.effect.hard' || id === 'haptic.effect.soft'),
    'haptic.effect.hard'
  );
  assert.equal(
    resolveHapticPreset('error', (id) => id === 'haptic.effect.hard'),
    'haptic.effect.hard'
  );
  assert.equal(resolveHapticPreset('tick', () => false), undefined);
});

test('shouldEmitHaptic enforces enabled guard and coalescing interval window', () => {
  assert.equal(shouldEmitHaptic(false, 1000, 0, 24), false);
  assert.equal(shouldEmitHaptic(true, Number.NaN, 0, 24), false);
  assert.equal(shouldEmitHaptic(true, 1000, 0, 24), true);
  assert.equal(shouldEmitHaptic(true, 1010, 1000, 24), false);
  assert.equal(shouldEmitHaptic(true, 1023, 1000, 24), false);
  assert.equal(shouldEmitHaptic(true, 1024, 1000, 24), true);
  assert.equal(shouldEmitHaptic(true, 1005, 1000, 0), true);
});

test('Haptics platform wrapper caches isSupportEffectSync, honors setEnabled, and falls back to duration when unsupported', async () => {
  const supportQueries = [];
  const vibrations = [];
  const supportedSet = new Set(['haptic.effect.soft']);
  let throwOnCheck = false;

  globalThis.__hapticsTestBoundary = {
    isSupportEffectSync(effectId) {
      supportQueries.push(effectId);
      if (throwOnCheck) throw new Error('emulator unsupported');
      return supportedSet.has(effectId);
    },
    startVibration(effect, attr) {
      vibrations.push({ effect, attr });
      return Promise.resolve();
    }
  };

  registerHooks({
    resolve(specifier, context, next) {
      if (context.parentURL?.endsWith('/Haptics.ets') && specifier === '@kit.SensorServiceKit') {
        return { url: 'haptics-test:@kit.SensorServiceKit', shortCircuit: true };
      }
      if (context.parentURL?.endsWith('/Haptics.ets') && specifier === '../core/HapticTiers') {
        return { url: new URL('../core/HapticTiers.ts', context.parentURL).href, shortCircuit: true };
      }
      return next(specifier, context);
    },
    load(url, context, next) {
      if (url === 'haptics-test:@kit.SensorServiceKit') {
        return {
          format: 'module',
          shortCircuit: true,
          source: 'export const vibrator = globalThis.__hapticsTestBoundary;'
        };
      }
      if (url.endsWith('.ets') || url.endsWith('.ts')) {
        const src = readFileSync(new URL(url), 'utf8');
        return { format: 'module', shortCircuit: true, source: stripTypeScriptTypes(src) };
      }
      return next(url, context);
    }
  });

  const { Haptics } = await import('../entry/src/main/ets/platform/Haptics.ets');

  assert.equal(Haptics.enabled, true);

  // Disabled toggle suppresses all emissions
  Haptics.setEnabled(false);
  assert.equal(Haptics.enabled, false);
  Haptics.impactMedium();
  assert.equal(vibrations.length, 0);

  // Re-enable: impactMedium falls back from EFFECT_HARD -> EFFECT_SOFT (supported)
  Haptics.setEnabled(true);
  Haptics.impactMedium();
  assert.equal(vibrations.length, 1);
  assert.equal(vibrations[0].effect.type, 'preset');
  assert.equal(vibrations[0].effect.effectId, 'haptic.effect.soft');
  assert.equal(vibrations[0].effect.intensity, HAPTIC_TIER_SPECS.impactMedium.intensity);
  assert.equal(vibrations[0].attr.usage, 'touch');

  // Repeated selection / tick queries reuse cached isSupportEffectSync results
  const queriesBefore = supportQueries.length;
  Haptics.tick();
  Haptics.tap();
  const queriesAfter = supportQueries.length;
  // haptic.clock.timer was checked once on tick(), while haptic.effect.soft was already cached
  assert.equal(queriesAfter - queriesBefore, 1);
  assert.equal(vibrations.length, 3);

  // Error tier has no supported preset in supportedSet -> falls back to duration mode without throwing
  Haptics.error();
  assert.equal(vibrations.length, 4);
  assert.equal(vibrations[3].effect.type, 'time');
  assert.equal(vibrations[3].effect.duration, HAPTIC_TIER_SPECS.error.fallbackDurationMs);
  assert.equal(vibrations[3].attr.usage, 'notification');

  // Throwing isSupportEffectSync is caught and cached safely; warning falls back to cached EFFECT_SOFT
  throwOnCheck = true;
  Haptics.warning();
  assert.equal(vibrations.length, 5);
  assert.equal(vibrations[4].effect.type, 'preset');
  assert.equal(vibrations[4].effect.effectId, 'haptic.effect.soft');
  Haptics.attention(); // coalesced within 60ms window for warning tier
  assert.equal(vibrations.length, 5);
});
