/**
 * Pure TypeScript specification for HarmonyOS graded linear-motor haptic tiers.
 *
 * Preset effect IDs match `@ohos.vibrator.d.ts` (`EffectId` & `HapticFeedback`),
 * intensities map to `[0, 100]` (`VibratePreset.intensity`), and `shouldEmitHaptic`
 * coalesces high-frequency gesture/scroll ticks cleanly.
 */

export type HapticTier =
  | 'tick'
  | 'selection'
  | 'impactLight'
  | 'impactMedium'
  | 'impactHeavy'
  | 'success'
  | 'warning'
  | 'error';

export type HapticUsage = 'physicalFeedback' | 'touch' | 'notification';

export const HAPTIC_PRESET_IDS = {
  CLOCK_TIMER: 'haptic.clock.timer',
  EFFECT_SOFT: 'haptic.effect.soft',
  EFFECT_HARD: 'haptic.effect.hard',
  EFFECT_SHARP: 'haptic.effect.sharp',
  EFFECT_NOTICE_SUCCESS: 'haptic.notice.success',
  EFFECT_NOTICE_WARNING: 'haptic.notice.warning',
  EFFECT_NOTICE_FAILURE: 'haptic.notice.fail'
} as const;

export interface HapticTierSpec {
  readonly tier: HapticTier;
  readonly effectId: string;
  readonly intensity: number;
  readonly usage: HapticUsage;
  readonly fallbackPresets: readonly string[];
  readonly fallbackDurationMs: number;
  readonly minIntervalMs: number;
}

export const HAPTIC_TIER_ORDER: readonly HapticTier[] = [
  'tick',
  'selection',
  'impactLight',
  'impactMedium',
  'impactHeavy',
  'success',
  'warning',
  'error'
];

export const HAPTIC_TIER_SPECS: Record<HapticTier, HapticTierSpec> = {
  tick: {
    tier: 'tick',
    effectId: HAPTIC_PRESET_IDS.CLOCK_TIMER,
    intensity: 45,
    usage: 'physicalFeedback',
    fallbackPresets: [HAPTIC_PRESET_IDS.EFFECT_SOFT],
    fallbackDurationMs: 10,
    minIntervalMs: 24
  },
  selection: {
    tier: 'selection',
    effectId: HAPTIC_PRESET_IDS.CLOCK_TIMER,
    intensity: 55,
    usage: 'physicalFeedback',
    fallbackPresets: [HAPTIC_PRESET_IDS.EFFECT_SOFT],
    fallbackDurationMs: 12,
    minIntervalMs: 28
  },
  impactLight: {
    tier: 'impactLight',
    effectId: HAPTIC_PRESET_IDS.EFFECT_SOFT,
    intensity: 65,
    usage: 'touch',
    fallbackPresets: [HAPTIC_PRESET_IDS.CLOCK_TIMER],
    fallbackDurationMs: 15,
    minIntervalMs: 24
  },
  impactMedium: {
    tier: 'impactMedium',
    effectId: HAPTIC_PRESET_IDS.EFFECT_HARD,
    intensity: 80,
    usage: 'touch',
    fallbackPresets: [HAPTIC_PRESET_IDS.EFFECT_SOFT, HAPTIC_PRESET_IDS.CLOCK_TIMER],
    fallbackDurationMs: 22,
    minIntervalMs: 32
  },
  impactHeavy: {
    tier: 'impactHeavy',
    effectId: HAPTIC_PRESET_IDS.EFFECT_SHARP,
    intensity: 95,
    usage: 'touch',
    fallbackPresets: [HAPTIC_PRESET_IDS.EFFECT_HARD, HAPTIC_PRESET_IDS.EFFECT_SOFT],
    fallbackDurationMs: 30,
    minIntervalMs: 40
  },
  success: {
    tier: 'success',
    effectId: HAPTIC_PRESET_IDS.EFFECT_NOTICE_SUCCESS,
    intensity: 85,
    usage: 'notification',
    fallbackPresets: [HAPTIC_PRESET_IDS.EFFECT_SOFT, HAPTIC_PRESET_IDS.CLOCK_TIMER],
    fallbackDurationMs: 24,
    minIntervalMs: 60
  },
  warning: {
    tier: 'warning',
    effectId: HAPTIC_PRESET_IDS.EFFECT_NOTICE_WARNING,
    intensity: 90,
    usage: 'notification',
    fallbackPresets: [HAPTIC_PRESET_IDS.EFFECT_HARD, HAPTIC_PRESET_IDS.EFFECT_SOFT],
    fallbackDurationMs: 28,
    minIntervalMs: 60
  },
  error: {
    tier: 'error',
    effectId: HAPTIC_PRESET_IDS.EFFECT_NOTICE_FAILURE,
    intensity: 100,
    usage: 'notification',
    fallbackPresets: [HAPTIC_PRESET_IDS.EFFECT_SHARP, HAPTIC_PRESET_IDS.EFFECT_HARD],
    fallbackDurationMs: 36,
    minIntervalMs: 60
  }
};

export function getHapticTierSpec(tier: HapticTier): HapticTierSpec {
  return HAPTIC_TIER_SPECS[tier];
}

export function presetFallbackChain(tier: HapticTier): string[] {
  const spec = getHapticTierSpec(tier);
  const chain: string[] = [];
  const seen: Set<string> = new Set<string>();
  const candidates = [spec.effectId, ...spec.fallbackPresets];
  for (let i = 0; i < candidates.length; i++) {
    const id = candidates[i];
    if (id && !seen.has(id)) {
      seen.add(id);
      chain.push(id);
    }
  }
  return chain;
}

export function resolveHapticPreset(
  tier: HapticTier,
  isSupported: (effectId: string) => boolean
): string | undefined {
  const chain = presetFallbackChain(tier);
  for (let i = 0; i < chain.length; i++) {
    if (isSupported(chain[i])) return chain[i];
  }
  return undefined;
}

export function shouldEmitHaptic(
  enabled: boolean,
  nowMs: number,
  lastMs: number,
  minIntervalMs: number
): boolean {
  if (!enabled || !Number.isFinite(nowMs)) return false;
  if (!Number.isFinite(minIntervalMs) || minIntervalMs <= 0) return true;
  if (!Number.isFinite(lastMs) || lastMs <= 0) return true;
  return (nowMs - lastMs) >= minIntervalMs;
}
