import {
  HandwriteController,
  InstantShapeGenerator,
  PointPredictor,
  StylusFrameBoost,
  stylusInteraction
} from '@kit.Penkit';
import type { ShapeInfo } from '@kit.Penkit';
import {
  DEFAULT_SHAPE_HOLD_MS,
  isValidNativePrediction,
  mapNativeShapeType,
  predictNextPoint
} from '../core/PenkitStroke';
import type {
  PenSample,
  PredictedTailPoint,
  RecognizedShapeKind
} from '../core/PenkitStroke';

export interface NativeRecognizedShapeEvent {
  kind: RecognizedShapeKind;
  shapeType: number;
  shapeString: string;
  shapePath: Path2D;
}

export interface PenkitCapabilities {
  handwrite: boolean;
  stylusService: boolean;
  stylusSensor: boolean;
  frameBoost: boolean;
}

function extractDimensionNumber(value: Dimension | undefined): number | undefined {
  if (typeof value === 'number') {
    return Number.isFinite(value) ? value : undefined;
  }
  if (typeof value === 'string') {
    const parsed = Number.parseFloat(value);
    return Number.isFinite(parsed) ? parsed : undefined;
  }
  return undefined;
}

/**
 * Maps ArkUI `TouchType` (`Down=0, Up=1, Move=2, Cancel=3`) to `StylusFrameBoost.forceRefreshOneFrame(action)`.
 * Verified against `@hms.stylus.handwrite.d.ts`: `0:down, 2:move, 1:up, 3:cancel`.
 */
export function mapTouchTypeToFrameBoostAction(touchType: TouchType): number {
  if (touchType === TouchType.Down) return 0;
  if (touchType === TouchType.Move) return 2;
  if (touchType === TouchType.Up) return 1;
  return 3;
}

export function isPenkitHandwriteSupported(): boolean {
  try {
    return canIUse('SystemCapability.Stylus.Handwrite');
  } catch (_) {
    return false;
  }
}

export function isStylusInteractionSupported(): boolean {
  try {
    return canIUse('SystemCapability.Stylus.StylusService');
  } catch (_) {
    return false;
  }
}

export function probePenkitCapabilities(): PenkitCapabilities {
  const handwrite = isPenkitHandwriteSupported();
  const stylusService = isStylusInteractionSupported();
  let stylusSensor = false;
  if (stylusService) {
    try {
      stylusSensor = stylusInteraction.isSensorSupported() === true;
    } catch (_) {
      stylusSensor = false;
    }
  }
  return {
    handwrite: handwrite,
    stylusService: stylusService,
    stylusSensor: stylusSensor,
    frameBoost: handwrite
  };
}

/**
 * Guarded wrapper around `@kit.Penkit` (`PointPredictor`, `InstantShapeGenerator`,
 * `StylusFrameBoost`, `stylusInteraction`, and optional `HandwriteController`).
 * Degrades cleanly to pure-TS `PenkitStroke` fallbacks on devices without PenKit or M-Pencil.
 */
export class NativePenkitSession {
  private predictor: PointPredictor | undefined = undefined;
  private shapeGenerator: InstantShapeGenerator | undefined = undefined;
  private frameBoost: StylusFrameBoost | undefined = undefined;
  private handwriteController: HandwriteController | undefined = undefined;
  private frameBoostDisabled: boolean = false;
  private doubleTapReceiver: ((event: stylusInteraction.DoubleTapEvent) => void) | undefined = undefined;
  private squeezeReceiver: ((event: stylusInteraction.SqueezeEvent) => void) | undefined = undefined;
  private shapeCallback: ((event: NativeRecognizedShapeEvent) => void) | undefined = undefined;
  private released: boolean = false;
  readonly capabilities: PenkitCapabilities;

  constructor() {
    this.capabilities = probePenkitCapabilities();
    if (this.capabilities.handwrite) {
      try {
        this.predictor = new PointPredictor();
      } catch (_) {
        this.predictor = undefined;
      }
      try {
        this.frameBoost = new StylusFrameBoost();
      } catch (_) {
        this.frameBoost = undefined;
        this.frameBoostDisabled = true;
      }
    }
  }

  /**
   * Lazily initializes a `HandwriteController` bridge when supported by the device.
   */
  ensureHandwriteController(): HandwriteController | undefined {
    if (this.released || !this.capabilities.handwrite) return undefined;
    if (this.handwriteController) return this.handwriteController;
    try {
      this.handwriteController = new HandwriteController();
      return this.handwriteController;
    } catch (_) {
      this.handwriteController = undefined;
      return undefined;
    }
  }

  /**
   * Predicts the next low-latency ink tail point via native `PointPredictor.getPredictionPoint()`
   * when available and within plausible distance (`0.5..52vp` from last raw sample, rejecting `{0,0}`),
   * falling back seamlessly to `PenkitStroke.predictNextPoint()`.
   */
  predictPoint(
    event: TouchEvent | undefined,
    fallbackSamples: readonly PenSample[]
  ): PredictedTailPoint | undefined {
    if (!this.released && event && this.predictor) {
      try {
        const predicted = this.predictor.getPredictionPoint(event);
        const px = extractDimensionNumber(predicted?.x);
        const py = extractDimensionNumber(predicted?.y);
        const lastRaw = fallbackSamples.length > 0 ? fallbackSamples[fallbackSamples.length - 1] : undefined;
        if (
          px !== undefined &&
          py !== undefined &&
          isValidNativePrediction(
            { x: px, y: py },
            lastRaw ? { x: lastRaw.x, y: lastRaw.y } : undefined
          )
        ) {
          return {
            x: px,
            y: py,
            confidence: 0.95,
            source: 'native'
          };
        }
      } catch (_) {
        // Degrade silently to pure-TS quadratic predictor.
      }
    }
    return predictNextPoint(fallbackSamples);
  }

  /**
   * Invokes API 26 `StylusFrameBoost.forceRefreshOneFrame(action)` during active pen drags.
   * Latches off on permission error (201) or unsupported platforms to avoid per-frame exceptions.
   */
  boostFrame(touchType: TouchType): boolean {
    if (this.released || this.frameBoostDisabled || !this.frameBoost) return false;
    try {
      const action = mapTouchTypeToFrameBoostAction(touchType);
      const rc = this.frameBoost.forceRefreshOneFrame(action);
      return rc === 0;
    } catch (_) {
      this.frameBoostDisabled = true;
      return false;
    }
  }

  /**
   * Configures native `InstantShapeGenerator` for hold-at-end shape snapping on supported devices.
   */
  configureInstantShape(
    width: number,
    height: number,
    pauseMs: number = DEFAULT_SHAPE_HOLD_MS,
    onRecognized?: (event: NativeRecognizedShapeEvent) => void
  ): boolean {
    if (this.released || !this.capabilities.handwrite) return false;
    if (onRecognized) {
      this.shapeCallback = onRecognized;
    }
    try {
      if (!this.shapeGenerator) {
        this.shapeGenerator = new InstantShapeGenerator();
        this.shapeGenerator.onShapeRecognized((info: ShapeInfo): void => {
          if (this.released || !this.shapeCallback) return;
          const kind = mapNativeShapeType(info.shapeType);
          if (!kind) return;
          this.shapeCallback({
            kind: kind,
            shapeType: info.shapeType,
            shapeString: info.shapeString || '',
            shapePath: info.shapePath
          });
        });
      }
      if (Number.isFinite(width) && Number.isFinite(height) && width > 0 && height > 0) {
        this.shapeGenerator.notifyAreaChange(width, height);
      }
      if (Number.isFinite(pauseMs) && pauseMs >= 100) {
        this.shapeGenerator.setPauseTime(Math.round(pauseMs));
      }
      return true;
    } catch (_) {
      this.shapeGenerator = undefined;
      return false;
    }
  }

  notifyCanvasAreaChange(width: number, height: number): void {
    if (this.released || !this.shapeGenerator) return;
    if (!Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0) return;
    try {
      this.shapeGenerator.notifyAreaChange(width, height);
    } catch (_) {}
  }

  processTouchForInstantShape(event: TouchEvent): boolean {
    if (this.released || !this.shapeGenerator) return false;
    try {
      this.shapeGenerator.processTouchEvent(event);
      return true;
    } catch (_) {
      return false;
    }
  }

  /**
   * Subscribes to M-Pencil barrel `doubleTap` and optional `squeeze` events via `stylusInteraction`.
   */
  subscribeBarrelEvents(
    onDoubleTap: (timestampMs: number) => void,
    onSqueeze?: (timestampMs: number) => void
  ): boolean {
    if (this.released || !this.capabilities.stylusService) return false;
    this.unsubscribeBarrelEvents();
    let attached = false;
    try {
      const doubleTapCb = (_event: stylusInteraction.DoubleTapEvent): void => {
        if (this.released) return;
        // Normalize to wall-clock ms so hardware uptime timestamps and UI pill taps share one clock domain.
        onDoubleTap(Date.now());
      };
      stylusInteraction.on('doubleTap', doubleTapCb);
      this.doubleTapReceiver = doubleTapCb;
      attached = true;
    } catch (_) {
      this.doubleTapReceiver = undefined;
    }
    if (onSqueeze) {
      try {
        const squeezeCb = (_event: stylusInteraction.SqueezeEvent): void => {
          if (this.released) return;
          onSqueeze(Date.now());
        };
        stylusInteraction.on('squeeze', squeezeCb);
        this.squeezeReceiver = squeezeCb;
        attached = true;
      } catch (_) {
        this.squeezeReceiver = undefined;
      }
    }
    return attached;
  }

  unsubscribeBarrelEvents(): void {
    if (this.doubleTapReceiver) {
      try {
        stylusInteraction.off('doubleTap', this.doubleTapReceiver);
      } catch (_) {}
      this.doubleTapReceiver = undefined;
    }
    if (this.squeezeReceiver) {
      try {
        stylusInteraction.off('squeeze', this.squeezeReceiver);
      } catch (_) {}
      this.squeezeReceiver = undefined;
    }
  }

  release(): void {
    this.released = true;
    this.unsubscribeBarrelEvents();
    if (this.shapeGenerator) {
      try {
        this.shapeGenerator.release();
      } catch (_) {}
      this.shapeGenerator = undefined;
    }
    this.predictor = undefined;
    this.frameBoost = undefined;
    this.handwriteController = undefined;
    this.shapeCallback = undefined;
  }
}
