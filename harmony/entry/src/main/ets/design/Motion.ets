import { curves, UIContext } from '@kit.ArkUI';
import {
  MotionTokens,
  clampDrawerVelocity,
  resolveKeyboardMotion,
  resolveMotionDuration
} from '../core/MotionTokens';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/**
 * ArkUI motion helpers aligned to iOS Theme.Motion (apple/Shared/Design/Theme.swift).
 * Every helper honors `nativeEnvironment.reduceMotion` so users with Reduce Motion enabled
 * get instant, jump-free updates.
 */
export class Motion {
  /** Snappy 250ms transition for state changes, chip selection, and fold toggles. */
  static state(reduced: boolean = nativeEnvironment.reduceMotion): AnimateParam | undefined {
    const duration = resolveMotionDuration(MotionTokens.stateMs, reduced);
    if (duration === 0) return undefined;
    return { duration: duration, curve: curves.cubicBezierCurve(0.2, 0.0, 0.0, 1.0) };
  }

  /** Smooth 300ms transition for layout reflows, search bar reveal, and card height changes. */
  static layout(reduced: boolean = nativeEnvironment.reduceMotion): AnimateParam | undefined {
    const duration = resolveMotionDuration(MotionTokens.layoutMs, reduced);
    if (duration === 0) return undefined;
    return { duration: duration, curve: curves.cubicBezierCurve(0.25, 0.1, 0.25, 1.0) };
  }

  /** Reveal / conceal timings for floating buttons, overlays, and lifted message menus. */
  static reveal(reduced: boolean = nativeEnvironment.reduceMotion): AnimateParam | undefined {
    const duration = resolveMotionDuration(MotionTokens.revealMs, reduced);
    if (duration === 0) return undefined;
    return { duration: duration, curve: Curve.EaseOut };
  }

  static conceal(reduced: boolean = nativeEnvironment.reduceMotion): AnimateParam | undefined {
    const duration = resolveMotionDuration(MotionTokens.concealMs, reduced);
    if (duration === 0) return undefined;
    return { duration: duration, curve: Curve.EaseIn };
  }

  /** Subtle spring feedback when pressing or releasing interactive pills and cards. */
  static press(reduced: boolean = nativeEnvironment.reduceMotion): AnimateParam | undefined {
    const duration = resolveMotionDuration(MotionTokens.pressMs, reduced);
    if (duration === 0) return undefined;
    return { duration: duration, curve: Curve.EaseOut };
  }

  static release(reduced: boolean = nativeEnvironment.reduceMotion): AnimateParam | undefined {
    const duration = resolveMotionDuration(MotionTokens.releaseMs, reduced);
    if (duration === 0) return undefined;
    return { duration: duration, curve: curves.responsiveSpringMotion(0.22, 0.88) };
  }

  /** Critically-damped drawer spring inheriting finger release velocity (Theme.Motion.drawer). */
  static drawer(reduced: boolean = nativeEnvironment.reduceMotion, velocityPxPerSec: number = 0,
    spanPx: number = 320, onFinish?: () => void): AnimateParam {
    const duration = resolveMotionDuration(MotionTokens.drawerMs, reduced);
    if (duration === 0) return { duration: 0, onFinish: onFinish };
    const normalized = clampDrawerVelocity(velocityPxPerSec, spanPx);
    return {
      duration: duration,
      curve: curves.interpolatingSpring(normalized, 1, 385, 39.2),
      onFinish: onFinish
    };
  }

  /** Runs `update` inside `uiContext.animateTo` unless Reduce Motion is active. */
  static run(uiContext: UIContext | undefined, param: AnimateParam | undefined, update: () => void): void {
    if (!uiContext || !param || nativeEnvironment.reduceMotion) {
      update();
      return;
    }
    try {
      uiContext.animateTo(param, update);
    } catch (_) {
      update();
    }
  }

  /** Scale + fade transition for floating controls (Jump to Latest, Search bar, Lift menu). */
  static fadeScale(reduced: boolean = nativeEnvironment.reduceMotion, scaleFrom: number = 0.92): TransitionEffect {
    if (reduced) return TransitionEffect.IDENTITY;
    return TransitionEffect.OPACITY.combine(TransitionEffect.scale({ x: scaleFrom, y: scaleFrom }))
      .animation({ duration: MotionTokens.stateMs, curve: Curve.EaseOut });
  }

  /** Shared geometryTransition ID helper returning '' under Reduce Motion or empty keys. */
  static geometryId(scope: string, key: string, reduced: boolean = nativeEnvironment.reduceMotion): string {
    if (reduced || !scope || !key) return '';
    return scope + ':' + key;
  }

  /** Shared-element morph timing for calendar/pill/sheet geometry transitions. */
  static sharedElement(reduced: boolean = nativeEnvironment.reduceMotion): AnimateParam | undefined {
    const duration = resolveMotionDuration(MotionTokens.layoutMs, reduced);
    if (duration === 0) return undefined;
    return { duration: duration, curve: curves.cubicBezierCurve(0.2, 0.0, 0.0, 1.0) };
  }

  /** Keyboard-coupled animation timing synchronized to system KeyboardInfo curve when available. */
  static keyboard(env: NativeEnvironment = nativeEnvironment, reduced: boolean = env.reduceMotion): AnimateParam | undefined {
    const spec = resolveKeyboardMotion(env.keyboardAnimDurationMs, env.keyboardAnimCurve, env.keyboardAnimParams, reduced);
    if (spec.durationMs === 0) return undefined;
    if (spec.curveKind === 'linear') {
      return { duration: spec.durationMs, curve: Curve.Linear };
    }
    if (spec.curveKind === 'cubic_bezier' && spec.params.length >= 4) {
      return {
        duration: spec.durationMs,
        curve: curves.cubicBezierCurve(spec.params[0], spec.params[1], spec.params[2], spec.params[3])
      };
    }
    if (spec.curveKind === 'interpolating_spring' && spec.params.length >= 4 &&
      spec.params[1] > 0 && spec.params[2] > 0 && spec.params[3] > 0) {
      return {
        duration: spec.durationMs,
        curve: curves.interpolatingSpring(spec.params[0], spec.params[1], spec.params[2], spec.params[3])
      };
    }
    return { duration: spec.durationMs, curve: curves.cubicBezierCurve(0.2, 0.0, 0.0, 1.0) };
  }

  /** Vertical reveal transition for collapsible search bars and inline disclosures. */
  static slideFade(reduced: boolean = nativeEnvironment.reduceMotion, offsetY: number = -10): TransitionEffect {
    if (reduced) return TransitionEffect.IDENTITY;
    return TransitionEffect.OPACITY.combine(TransitionEffect.translate({ y: offsetY }))
      .animation({ duration: MotionTokens.stateMs, curve: curves.cubicBezierCurve(0.2, 0.0, 0.0, 1.0) });
  }
}
