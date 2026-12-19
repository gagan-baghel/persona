import { vibrator } from '@kit.SensorServiceKit';
import {
  getHapticTierSpec,
  resolveHapticPreset,
  shouldEmitHaptic,
  type HapticTier
} from '../core/HapticTiers';

/**
 * Graded linear-motor tactile feedback matching iOS `Haptics` (apple/Persona/App/AppModel.swift).
 * Caches preset support checks safely and degrades silently on devices/emulators without a vibrator motor.
 */
export class Haptics {
  static enabled: boolean = true;
  private static effectSupportCache: Map<string, boolean> = new Map<string, boolean>();
  private static lastEmitByTier: Map<HapticTier, number> = new Map<HapticTier, number>();

  static setEnabled(on: boolean): void {
    Haptics.enabled = on;
  }

  private static isEffectSupported(effectId: string): boolean {
    const cached = Haptics.effectSupportCache.get(effectId);
    if (cached !== undefined) return cached;
    let supported = false;
    try {
      supported = vibrator.isSupportEffectSync(effectId);
    } catch (_) {
      supported = false;
    }
    Haptics.effectSupportCache.set(effectId, supported);
    return supported;
  }

  private static triggerTier(tier: HapticTier): void {
    const spec = getHapticTierSpec(tier);
    const now = Date.now();
    const last = Haptics.lastEmitByTier.get(tier) || 0;
    if (!shouldEmitHaptic(Haptics.enabled, now, last, spec.minIntervalMs)) return;
    Haptics.lastEmitByTier.set(tier, now);

    const effectId = resolveHapticPreset(tier, (id: string): boolean => Haptics.isEffectSupported(id));
    try {
      if (effectId) {
        vibrator.startVibration(
          { type: 'preset', effectId: effectId, count: 1, intensity: spec.intensity },
          { usage: spec.usage }
        ).catch(() => {});
      } else {
        vibrator.startVibration(
          { type: 'time', duration: spec.fallbackDurationMs },
          { usage: spec.usage }
        ).catch(() => {});
      }
    } catch (_) {
      // Emulator or device without vibrator support: degrade quietly.
    }
  }

  static tick(): void {
    Haptics.triggerTier('tick');
  }

  static selection(): void {
    Haptics.triggerTier('selection');
  }

  static impactLight(): void {
    Haptics.triggerTier('impactLight');
  }

  static impactMedium(): void {
    Haptics.triggerTier('impactMedium');
  }

  static impactHeavy(): void {
    Haptics.triggerTier('impactHeavy');
  }

  static success(): void {
    Haptics.triggerTier('success');
  }

  static warning(): void {
    Haptics.triggerTier('warning');
  }

  static error(): void {
    Haptics.triggerTier('error');
  }

  static tap(): void {
    Haptics.impactLight();
  }

  static attention(): void {
    Haptics.warning();
  }
}
