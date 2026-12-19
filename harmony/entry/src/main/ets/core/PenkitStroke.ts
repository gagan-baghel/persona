/**
 * Pure-TS M-Pencil / stylus annotation engine for HarmonyOS `@kit.Penkit` + Canvas fallback.
 * Covers adaptive stroke smoothing, velocity/pressure width modulation, palm rejection,
 * instant shape recognition (line, rectangle, ellipse, arrow), predicted-tail extrapolation,
 * barrel double-tap Pen <-> Eraser state machine, and stroke hit-testing for eraser mode.
 */

export type PenInputSource = 'pen' | 'finger' | 'mouse' | 'unknown';

export interface PenSample {
  x: number;
  y: number;
  timestampMs: number;
  pressure: number;
  tiltX: number;
  tiltY: number;
  source: PenInputSource;
  contactArea: number;
  touchId: number;
}

export interface StrokePoint {
  x: number;
  y: number;
  widthFactor: number;
  pressure: number;
}

export interface PredictedTailPoint {
  x: number;
  y: number;
  confidence: number;
  source: 'native' | 'fallback';
}

export type PalmRejectionReason =
  | 'stylus'
  | 'finger_allowed'
  | 'palm_area'
  | 'stylus_only_finger'
  | 'active_stylus_lock';

export interface PalmRejectionDecision {
  accept: boolean;
  reason: PalmRejectionReason;
}

export type RecognizedShapeKind = 'line' | 'rectangle' | 'ellipse' | 'arrow';

export interface ShapePoint2D {
  x: number;
  y: number;
}

export interface ShapeBounds2D {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface RecognizedShape {
  kind: RecognizedShapeKind;
  points: ShapePoint2D[];
  bounds: ShapeBounds2D;
  confidence: number;
  source: 'native' | 'fallback';
}

export type BarrelToolMode = 'pen' | 'eraser';

export interface BarrelSwitchEvent {
  previousMode: BarrelToolMode;
  nextMode: BarrelToolMode;
  nextTool: string;
  switched: boolean;
  timestampMs: number;
}

export interface ErasableMarkView {
  id: string;
  kind: string;
  width: number;
  points: ShapePoint2D[];
  text?: string;
  fontSize?: number;
}

export const DEFAULT_PALM_AREA_THRESHOLD_VP: number = 24;
export const DEFAULT_ACTIVE_STYLUS_LOCK_MS: number = 900;
export const DEFAULT_SHAPE_HOLD_MS: number = 420;
export const DEFAULT_SHAPE_HOLD_RADIUS_VP: number = 6.5;
export const BARREL_DOUBLE_TAP_DEBOUNCE_MS: number = 220;
export const MIN_NATIVE_PREDICT_DIST_VP: number = 0.5;
export const MAX_NATIVE_PREDICT_DIST_VP: number = 52;

const MIN_PEN_WIDTH_FACTOR: number = 0.45;
const MAX_PEN_WIDTH_FACTOR: number = 1.85;
const MIN_FINGER_WIDTH_FACTOR: number = 0.8;
const MAX_FINGER_WIDTH_FACTOR: number = 1.18;
const MAX_PREDICT_LOOKAHEAD_VP: number = 26;

function clamp(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return min;
  return Math.min(max, Math.max(min, value));
}

function dist(a: ShapePoint2D, b: ShapePoint2D): number {
  return Math.hypot(b.x - a.x, b.y - a.y);
}

/**
 * Unconditionally converts ArkUI `BaseEvent.timestamp` (nanoseconds since boot) to milliseconds.
 * Never branches on `> 1e12` so short device uptime (< 16.6 min) still converts accurately.
 */
export function normalizeEventTimestampMs(
  rawTimestampNs: number | undefined,
  fallbackNowMs: number
): number {
  if (typeof rawTimestampNs === 'number' && Number.isFinite(rawTimestampNs) && rawTimestampNs > 0) {
    return Math.floor(rawTimestampNs / 1e6);
  }
  return Number.isFinite(fallbackNowMs) ? Math.floor(fallbackNowMs) : 0;
}

/**
 * Validates a native `PointPredictor.getPredictionPoint()` coordinate against the latest raw
 * touch point, rejecting `{0, 0}` sentinels and wild outliers outside `[minDistVp, maxDistVp]`.
 */
export function isValidNativePrediction(
  predicted: ShapePoint2D,
  lastRaw: ShapePoint2D | undefined,
  minDistVp: number = MIN_NATIVE_PREDICT_DIST_VP,
  maxDistVp: number = MAX_NATIVE_PREDICT_DIST_VP
): boolean {
  if (!Number.isFinite(predicted.x) || !Number.isFinite(predicted.y)) return false;
  if (predicted.x === 0 && predicted.y === 0) return false;
  if (!lastRaw) return true;
  const d = Math.hypot(predicted.x - lastRaw.x, predicted.y - lastRaw.y);
  return Number.isFinite(d) && d >= minDistVp && d <= maxDistVp;
}

/**
 * Picks the farthest point from `points[0]` (the shaft apex) for native arrow recognition so
 * reversal barb tail points do not distort the arrow vector.
 */
export function findArrowTipPoint(points: readonly ShapePoint2D[]): ShapePoint2D {
  if (points.length === 0) return { x: 0, y: 0 };
  const first = points[0];
  let best = points[points.length - 1];
  let maxDist = dist(first, best);
  for (let i = 1; i < points.length; i++) {
    const d = dist(first, points[i]);
    if (d > maxDist) {
      maxDist = d;
      best = points[i];
    }
  }
  return { x: best.x, y: best.y };
}

/**
 * Maps ArkUI `SourceTool` numeric enum values (`0=Unknown, 1=Finger, 2=Pen, 3=MOUSE, 4=TOUCHPAD`).
 */
export function classifyInputSource(sourceTool: number | undefined): PenInputSource {
  if (sourceTool === 2) return 'pen';
  if (sourceTool === 1) return 'finger';
  if (sourceTool === 3 || sourceTool === 4) return 'mouse';
  return 'unknown';
}

/**
 * Normalizes pressure values across both `BaseEvent.pressure` (`[0, 1]`) and
 * `TouchObject.pressure` (`[0, 65535)`). Returns a normalized value in `[0, 1]`.
 */
export function normalizePenPressure(rawPressure: number | undefined, source: PenInputSource): number {
  if (typeof rawPressure !== 'number' || !Number.isFinite(rawPressure) || rawPressure <= 0) {
    return source === 'pen' ? 0.52 : 0.5;
  }
  if (rawPressure > 1.5) {
    return clamp(rawPressure / 65535, 0.05, 1);
  }
  return clamp(rawPressure, 0.05, 1);
}

/**
 * Computes a smooth width multiplier driven by pressure + tilt for M-Pencil (`SourceTool.Pen`)
 * and subtle velocity modulation for finger/mouse drawing.
 */
export function computeWidthFactor(
  source: PenInputSource,
  pressure: number,
  velocityVpPerMs: number,
  tiltX: number = 0,
  tiltY: number = 0,
  previousFactor: number = 1
): number {
  const safeSpeed = clamp(velocityVpPerMs, 0, 4);
  if (source === 'pen') {
    const p = normalizePenPressure(pressure, 'pen');
    const pressureFactor = 0.55 + p * 1.15;
    const speedDamping = 1.08 - Math.min(0.32, safeSpeed * 0.14);
    const tiltMag = clamp(Math.hypot(tiltX, tiltY), 0, 75);
    const tiltBonus = tiltMag > 30 ? 1 + ((tiltMag - 30) / 45) * 0.18 : 1;
    const target = clamp(pressureFactor * speedDamping * tiltBonus, MIN_PEN_WIDTH_FACTOR, MAX_PEN_WIDTH_FACTOR);
    return clamp(previousFactor * 0.35 + target * 0.65, MIN_PEN_WIDTH_FACTOR, MAX_PEN_WIDTH_FACTOR);
  }
  const fingerTarget = clamp(1.06 - Math.min(0.24, safeSpeed * 0.09), MIN_FINGER_WIDTH_FACTOR, MAX_FINGER_WIDTH_FACTOR);
  return clamp(previousFactor * 0.45 + fingerTarget * 0.55, MIN_FINGER_WIDTH_FACTOR, MAX_FINGER_WIDTH_FACTOR);
}

/**
 * Palm-rejection state machine:
 * - Always accepts active stylus (`pen`) input and records the active stylus lock timestamp.
 * - When `stylusOnlyMode` is enabled, rejects finger contacts so resting palms cannot smudge ink.
 * - When `stylusOnlyMode` is disabled, still rejects broad palm contacts (`contactArea >= threshold`)
 *   and incidental finger touches within `activeStylusLockMs` of a stylus stroke, while keeping
 *   finger drawing 100% smooth when no stylus is active.
 */
export class PalmRejectionFilter {
  stylusOnlyMode: boolean;
  readonly palmAreaThreshold: number;
  readonly activeStylusLockMs: number;
  private lastStylusMs: number = 0;
  private seenStylus: boolean = false;
  private rejectedCount: number = 0;

  constructor(
    stylusOnlyMode: boolean = false,
    palmAreaThreshold: number = DEFAULT_PALM_AREA_THRESHOLD_VP,
    activeStylusLockMs: number = DEFAULT_ACTIVE_STYLUS_LOCK_MS
  ) {
    this.stylusOnlyMode = stylusOnlyMode;
    this.palmAreaThreshold = Math.max(8, palmAreaThreshold);
    this.activeStylusLockMs = Math.max(0, activeStylusLockMs);
  }

  get stylusDetected(): boolean {
    return this.seenStylus;
  }

  get rejectedContacts(): number {
    return this.rejectedCount;
  }

  evaluate(sample: PenSample): PalmRejectionDecision {
    if (sample.source === 'pen') {
      this.seenStylus = true;
      this.lastStylusMs = sample.timestampMs;
      return { accept: true, reason: 'stylus' };
    }
    if (sample.source === 'finger') {
      if (this.stylusOnlyMode) {
        this.rejectedCount++;
        return { accept: false, reason: 'stylus_only_finger' };
      }
      if (
        this.seenStylus &&
        this.lastStylusMs > 0 &&
        sample.timestampMs >= this.lastStylusMs &&
        sample.timestampMs - this.lastStylusMs <= this.activeStylusLockMs
      ) {
        this.rejectedCount++;
        return { accept: false, reason: 'active_stylus_lock' };
      }
      if (Number.isFinite(sample.contactArea) && sample.contactArea >= this.palmAreaThreshold) {
        this.rejectedCount++;
        return { accept: false, reason: 'palm_area' };
      }
    }
    return { accept: true, reason: 'finger_allowed' };
  }

  resetStylusLock(): void {
    this.lastStylusMs = 0;
  }
}

/**
 * Velocity-adaptive smoothing for stroke points. Preserves start/end anchor points accurately.
 */
export function smoothStrokePoints(samples: readonly PenSample[], minStepVp: number = 1.2): StrokePoint[] {
  if (samples.length === 0) return [];
  const out: StrokePoint[] = [];
  const first = samples[0];
  let smoothX = first.x;
  let smoothY = first.y;
  let prevFactor = computeWidthFactor(first.source, first.pressure, 0, first.tiltX, first.tiltY, 1);
  let prevTime = first.timestampMs;

  out.push({
    x: smoothX,
    y: smoothY,
    widthFactor: prevFactor,
    pressure: normalizePenPressure(first.pressure, first.source)
  });

  for (let i = 1; i < samples.length; i++) {
    const s = samples[i];
    const dt = Math.max(1, s.timestampMs - prevTime);
    const rawDist = Math.hypot(s.x - smoothX, s.y - smoothY);
    const isLast = i === samples.length - 1;
    if (!isLast && rawDist < minStepVp) continue;

    const speed = rawDist / dt;
    // Adaptive EMA: low speed filters hand tremor (alpha ~0.35), high speed tracks tightly (alpha ~0.82).
    const alpha = clamp(0.35 + speed * 0.32, 0.35, 0.85);
    smoothX = smoothX + (s.x - smoothX) * alpha;
    smoothY = smoothY + (s.y - smoothY) * alpha;
    const widthFactor = computeWidthFactor(s.source, s.pressure, speed, s.tiltX, s.tiltY, prevFactor);
    prevFactor = widthFactor;
    prevTime = s.timestampMs;

    out.push({
      x: isLast ? s.x : smoothX,
      y: isLast ? s.y : smoothY,
      widthFactor: widthFactor,
      pressure: normalizePenPressure(s.pressure, s.source)
    });
  }
  return out;
}

/**
 * Stateful incremental stroke smoother + velocity tracker used during live Canvas drawing.
 */
export class PenStrokeSession {
  private samples: PenSample[] = [];
  private points: StrokePoint[] = [];
  private activeTouchId: number = -1;
  private activeSource: PenInputSource = 'unknown';
  private holdAnchorX: number = 0;
  private holdAnchorY: number = 0;
  private holdStartMs: number = 0;
  private lastAnchorMoved: boolean = false;

  get isActive(): boolean {
    return this.samples.length > 0;
  }

  get touchId(): number {
    return this.activeTouchId;
  }

  get source(): PenInputSource {
    return this.activeSource;
  }

  get lastPushMovedHoldAnchor(): boolean {
    return this.lastAnchorMoved;
  }

  get rawSamples(): readonly PenSample[] {
    return this.samples;
  }

  get smoothedPoints(): readonly StrokePoint[] {
    return this.points;
  }

  begin(sample: PenSample): StrokePoint {
    this.samples = [sample];
    this.activeTouchId = sample.touchId;
    this.activeSource = sample.source;
    this.holdAnchorX = sample.x;
    this.holdAnchorY = sample.y;
    this.holdStartMs = sample.timestampMs;
    this.lastAnchorMoved = true;
    const widthFactor = computeWidthFactor(sample.source, sample.pressure, 0, sample.tiltX, sample.tiltY, 1);
    const pt: StrokePoint = {
      x: sample.x,
      y: sample.y,
      widthFactor: widthFactor,
      pressure: normalizePenPressure(sample.pressure, sample.source)
    };
    this.points = [pt];
    return pt;
  }

  push(sample: PenSample, minStepVp: number = 1.2): StrokePoint | undefined {
    if (this.samples.length === 0) return this.begin(sample);
    if (this.activeTouchId !== -1 && sample.touchId !== this.activeTouchId) return undefined;

    const prevRaw = this.samples[this.samples.length - 1];
    const prevSmooth = this.points[this.points.length - 1];
    const dt = Math.max(1, sample.timestampMs - prevRaw.timestampMs);
    const rawDist = Math.hypot(sample.x - prevSmooth.x, sample.y - prevSmooth.y);

    // Track stationary hold-at-end window for Smart Shape snapping without resetting on 240Hz micro-jitter.
    const driftFromHold = Math.hypot(sample.x - this.holdAnchorX, sample.y - this.holdAnchorY);
    if (driftFromHold > DEFAULT_SHAPE_HOLD_RADIUS_VP) {
      this.holdAnchorX = sample.x;
      this.holdAnchorY = sample.y;
      this.holdStartMs = sample.timestampMs;
      this.lastAnchorMoved = true;
    } else {
      this.lastAnchorMoved = false;
      // Suppress stationary jitter micro-oscillations so 240Hz hold noise does not inflate path length.
      if (this.points.length >= 2 && rawDist < DEFAULT_SHAPE_HOLD_RADIUS_VP * 0.6) {
        return undefined;
      }
    }

    if (rawDist < minStepVp) return undefined;

    this.samples.push(sample);
    const speed = rawDist / dt;
    const alpha = clamp(0.35 + speed * 0.32, 0.35, 0.85);
    const nextX = prevSmooth.x + (sample.x - prevSmooth.x) * alpha;
    const nextY = prevSmooth.y + (sample.y - prevSmooth.y) * alpha;
    const widthFactor = computeWidthFactor(
      sample.source,
      sample.pressure,
      speed,
      sample.tiltX,
      sample.tiltY,
      prevSmooth.widthFactor
    );
    const next: StrokePoint = {
      x: nextX,
      y: nextY,
      widthFactor: widthFactor,
      pressure: normalizePenPressure(sample.pressure, sample.source)
    };
    this.points.push(next);
    return next;
  }

  holdDurationMs(nowMs: number): number {
    if (this.samples.length === 0 || nowMs < this.holdStartMs) return 0;
    return nowMs - this.holdStartMs;
  }

  reset(): void {
    this.samples = [];
    this.points = [];
    this.activeTouchId = -1;
    this.activeSource = 'unknown';
    this.holdAnchorX = 0;
    this.holdAnchorY = 0;
    this.holdStartMs = 0;
    this.lastAnchorMoved = false;
  }
}

/**
 * Pure-TS low-latency point predictor fallback when `@kit.Penkit` `PointPredictor` is unavailable.
 * Uses quadratic velocity + damped acceleration over the last 2–3 samples, clamped to prevent overshoot.
 */
export function predictNextPoint(
  samples: readonly PenSample[],
  horizonMs: number = 12
): PredictedTailPoint | undefined {
  if (samples.length < 2) return undefined;
  const horizon = clamp(horizonMs, 4, 24);
  const p2 = samples[samples.length - 1];
  const p1 = samples[samples.length - 2];
  const dt1 = Math.max(1, p2.timestampMs - p1.timestampMs);
  if (dt1 > 90) return undefined;

  let vx = (p2.x - p1.x) / dt1;
  let vy = (p2.y - p1.y) / dt1;
  let ax = 0;
  let ay = 0;

  if (samples.length >= 3) {
    const p0 = samples[samples.length - 3];
    const dt0 = Math.max(1, p1.timestampMs - p0.timestampMs);
    if (dt0 <= 90) {
      const prevVx = (p1.x - p0.x) / dt0;
      const prevVy = (p1.y - p0.y) / dt0;
      const avgDt = (dt0 + dt1) * 0.5;
      ax = (vx - prevVx) / avgDt;
      ay = (vy - prevVy) / avgDt;
    }
  }

  let dx = vx * horizon + 0.25 * ax * horizon * horizon;
  let dy = vy * horizon + 0.25 * ay * horizon * horizon;
  const mag = Math.hypot(dx, dy);
  if (!Number.isFinite(mag) || mag < 1.5) return undefined;
  if (mag > MAX_PREDICT_LOOKAHEAD_VP) {
    const scale = MAX_PREDICT_LOOKAHEAD_VP / mag;
    dx *= scale;
    dy *= scale;
  }
  return {
    x: p2.x + dx,
    y: p2.y + dy,
    confidence: clamp(Math.min(1, mag / 12), 0.35, 0.85),
    source: 'fallback'
  };
}

/**
 * Maps `@kit.Penkit` `ShapeInfo.shapeType` integer codes to our normalized `RecognizedShapeKind`.
 * Codes verified against `@hms.stylus.handwrite.d.ts`:
 *   1 = Straight line, 2 = Circle/ellipse, 6 = Rectangle, 15/16/17 = Straight line with arrow(s).
 */
export function mapNativeShapeType(shapeType: number): RecognizedShapeKind | undefined {
  if (shapeType === 1) return 'line';
  if (shapeType === 2) return 'ellipse';
  if (shapeType === 6) return 'rectangle';
  if (shapeType === 15 || shapeType === 16 || shapeType === 17) return 'arrow';
  return undefined;
}

function strokePathLength(pts: readonly ShapePoint2D[]): number {
  let total = 0;
  for (let i = 1; i < pts.length; i++) {
    total += dist(pts[i - 1], pts[i]);
  }
  return total;
}

function strokeBounds(pts: readonly ShapePoint2D[]): ShapeBounds2D {
  if (pts.length === 0) return { x: 0, y: 0, width: 0, height: 0 };
  let minX = pts[0].x;
  let maxX = pts[0].x;
  let minY = pts[0].y;
  let maxY = pts[0].y;
  for (let i = 1; i < pts.length; i++) {
    if (pts[i].x < minX) minX = pts[i].x;
    if (pts[i].x > maxX) maxX = pts[i].x;
    if (pts[i].y < minY) minY = pts[i].y;
    if (pts[i].y > maxY) maxY = pts[i].y;
  }
  return { x: minX, y: minY, width: maxX - minX, height: maxY - minY };
}

function pointToSegmentDist(p: ShapePoint2D, a: ShapePoint2D, b: ShapePoint2D): number {
  const vx = b.x - a.x;
  const vy = b.y - a.y;
  const lenSq = vx * vx + vy * vy;
  if (lenSq <= 1e-9) return dist(p, a);
  const t = clamp(((p.x - a.x) * vx + (p.y - a.y) * vy) / lenSq, 0, 1);
  return Math.hypot(p.x - (a.x + t * vx), p.y - (a.y + t * vy));
}

function sampleEllipsePerimeter(bounds: ShapeBounds2D, segments: number = 36): ShapePoint2D[] {
  const cx = bounds.x + bounds.width * 0.5;
  const cy = bounds.y + bounds.height * 0.5;
  const rx = bounds.width * 0.5;
  const ry = bounds.height * 0.5;
  const out: ShapePoint2D[] = [];
  for (let i = 0; i <= segments; i++) {
    const theta = (Math.PI * 2 * i) / segments;
    out.push({ x: cx + rx * Math.cos(theta), y: cy + ry * Math.sin(theta) });
  }
  return out;
}

/**
 * Checks whether a freehand stroke has paused long enough at the end to trigger Smart Shape snapping.
 */
export function shouldTriggerShapeHold(
  points: readonly ShapePoint2D[],
  holdDurationMs: number,
  thresholdMs: number = DEFAULT_SHAPE_HOLD_MS
): boolean {
  if (points.length < 6 || holdDurationMs < thresholdMs) return false;
  return strokePathLength(points) >= 36;
}

/**
 * Pure-TS instant shape recognizer supporting straight lines, arrows, rectangles, and circles/ellipses.
 * Used as fallback on devices without `@kit.Penkit` `InstantShapeGenerator` and to produce editable
 * vector annotation marks from recognized geometry.
 */
export function recognizeInstantShape(points: readonly ShapePoint2D[]): RecognizedShape | undefined {
  if (points.length < 4) return undefined;
  const pathLen = strokePathLength(points);
  if (pathLen < 32) return undefined;

  const first = points[0];
  const last = points[points.length - 1];
  const bounds = strokeBounds(points);
  const maxDim = Math.max(bounds.width, bounds.height);
  if (maxDim < 24) return undefined;

  // 1. Straight line check
  const chord = dist(first, last);
  if (chord >= 28 && chord / pathLen >= 0.93) {
    let maxDev = 0;
    for (let i = 1; i < points.length - 1; i++) {
      const d = pointToSegmentDist(points[i], first, last);
      if (d > maxDev) maxDev = d;
    }
    const allowedDev = Math.max(8, chord * 0.065);
    if (maxDev <= allowedDev) {
      return {
        kind: 'line',
        points: [{ x: first.x, y: first.y }, { x: last.x, y: last.y }],
        bounds: bounds,
        confidence: clamp(1 - maxDev / Math.max(1, allowedDev * 1.5), 0.7, 0.99),
        source: 'fallback'
      };
    }
  }

  // 2. Arrow check: long straight shaft followed by a sharp reversal barb at the tip
  let tipIndex = 0;
  let maxFromStart = 0;
  for (let i = 1; i < points.length; i++) {
    const d = dist(first, points[i]);
    if (d > maxFromStart) {
      maxFromStart = d;
      tipIndex = i;
    }
  }
  if (tipIndex >= 2 && tipIndex <= points.length - 2 && maxFromStart >= 36) {
    const tip = points[tipIndex];
    const shaftPoints = points.slice(0, tipIndex + 1);
    const headPoints = points.slice(tipIndex);
    const shaftLen = strokePathLength(shaftPoints);
    const headLen = strokePathLength(headPoints);
    if (
      shaftLen > 0 &&
      maxFromStart / shaftLen >= 0.91 &&
      headLen >= Math.max(10, maxFromStart * 0.09) &&
      headLen <= maxFromStart * 0.75
    ) {
      let maxShaftDev = 0;
      for (let i = 1; i < shaftPoints.length - 1; i++) {
        const d = pointToSegmentDist(shaftPoints[i], first, tip);
        if (d > maxShaftDev) maxShaftDev = d;
      }
      const shaftDx = tip.x - first.x;
      const shaftDy = tip.y - first.y;
      const barbPoint = headPoints[Math.min(headPoints.length - 1, Math.max(1, Math.floor(headPoints.length * 0.5)))];
      const barbDx = barbPoint.x - tip.x;
      const barbDy = barbPoint.y - tip.y;
      const dot = shaftDx * barbDx + shaftDy * barbDy;
      const norm = Math.hypot(shaftDx, shaftDy) * Math.hypot(barbDx, barbDy);
      const cosTheta = norm > 1e-6 ? dot / norm : 1;
      // Sharp turn back toward shaft (angle > 110 deg -> cos < -0.34)
      if (maxShaftDev <= Math.max(9, maxFromStart * 0.08) && cosTheta < -0.34) {
        return {
          kind: 'arrow',
          points: [{ x: first.x, y: first.y }, { x: tip.x, y: tip.y }],
          bounds: bounds,
          confidence: 0.88,
          source: 'fallback'
        };
      }
    }
  }

  // 3. Closed shapes (Rectangle vs Circle/Ellipse)
  const closureGap = dist(first, last);
  const closedThreshold = Math.max(28, Math.min(pathLen * 0.28, maxDim * 0.45));
  if (closureGap <= closedThreshold && bounds.width >= 20 && bounds.height >= 20) {
    const minX = bounds.x;
    const maxX = bounds.x + bounds.width;
    const minY = bounds.y;
    const maxY = bounds.y + bounds.height;
    const cx = minX + bounds.width * 0.5;
    const cy = minY + bounds.height * 0.5;
    const rx = Math.max(1, bounds.width * 0.5);
    const ry = Math.max(1, bounds.height * 0.5);

    // Compute normalized ellipse error vs bounding-box perimeter error
    let ellipseErrSum = 0;
    let rectErrSum = 0;
    let cornerHits = 0;
    const cornerFlags: boolean[] = [false, false, false, false];
    const cornerZoneX = bounds.width * 0.24;
    const cornerZoneY = bounds.height * 0.24;

    for (let i = 0; i < points.length; i++) {
      const p = points[i];
      const nx = (p.x - cx) / rx;
      const ny = (p.y - cy) / ry;
      const radial = Math.hypot(nx, ny);
      ellipseErrSum += Math.abs(radial - 1);

      const dEdgeX = Math.min(Math.abs(p.x - minX), Math.abs(maxX - p.x)) / rx;
      const dEdgeY = Math.min(Math.abs(p.y - minY), Math.abs(maxY - p.y)) / ry;
      rectErrSum += Math.min(dEdgeX, dEdgeY);

      const nearLeft = p.x - minX <= cornerZoneX;
      const nearRight = maxX - p.x <= cornerZoneX;
      const nearTop = p.y - minY <= cornerZoneY;
      const nearBottom = maxY - p.y <= cornerZoneY;
      if (nearLeft && nearTop) cornerFlags[0] = true;
      if (nearRight && nearTop) cornerFlags[1] = true;
      if (nearRight && nearBottom) cornerFlags[2] = true;
      if (nearLeft && nearBottom) cornerFlags[3] = true;
    }
    for (let c = 0; c < 4; c++) {
      if (cornerFlags[c]) cornerHits++;
    }

    const avgEllipseErr = ellipseErrSum / points.length;
    const avgRectErr = rectErrSum / points.length;

    // Rectangle if points hug the 4 bounding box sides AND visit >= 3 sharp corners cleanly
    if (cornerHits >= 3 && avgRectErr <= 0.16 && avgRectErr + 0.04 < avgEllipseErr) {
      return {
        kind: 'rectangle',
        points: [{ x: minX, y: minY }, { x: maxX, y: maxY }],
        bounds: bounds,
        confidence: clamp(1 - avgRectErr * 3, 0.72, 0.96),
        source: 'fallback'
      };
    }

    // Circle / ellipse if normalized radial error around the ellipse is small
    if (avgEllipseErr <= 0.22) {
      // Snap nearly-circular drawings (aspect within 15%) to a crisp perfect circle
      const aspect = bounds.width / bounds.height;
      let snappedBounds = bounds;
      if (aspect >= 0.85 && aspect <= 1.18) {
        const side = (bounds.width + bounds.height) * 0.5;
        snappedBounds = {
          x: cx - side * 0.5,
          y: cy - side * 0.5,
          width: side,
          height: side
        };
      }
      return {
        kind: 'ellipse',
        points: sampleEllipsePerimeter(snappedBounds, 36),
        bounds: snappedBounds,
        confidence: clamp(1 - avgEllipseErr * 2.5, 0.72, 0.97),
        source: 'fallback'
      };
    }
  }

  return undefined;
}

/**
 * State machine for M-Pencil barrel double-tap (Pen <-> Eraser) tool switching.
 */
export class BarrelToolSwitchState {
  private mode: BarrelToolMode = 'pen';
  private rememberedDrawTool: string = 'pen';
  private lastSwitchMs: number = -1;
  readonly debounceMs: number;

  constructor(initialDrawTool: string = 'pen', debounceMs: number = BARREL_DOUBLE_TAP_DEBOUNCE_MS) {
    this.rememberedDrawTool = initialDrawTool === 'eraser' ? 'pen' : initialDrawTool;
    this.mode = initialDrawTool === 'eraser' ? 'eraser' : 'pen';
    this.debounceMs = Math.max(0, debounceMs);
  }

  get currentMode(): BarrelToolMode {
    return this.mode;
  }

  get preferredDrawTool(): string {
    return this.rememberedDrawTool;
  }

  syncExternalTool(tool: string): void {
    if (tool === 'eraser') {
      this.mode = 'eraser';
      return;
    }
    this.mode = 'pen';
    if (tool === 'pen' || tool === 'box' || tool === 'arrow') {
      this.rememberedDrawTool = tool;
    }
  }

  handleDoubleTap(nowMs: number): BarrelSwitchEvent {
    const prev = this.mode;
    if (this.lastSwitchMs >= 0 && nowMs >= this.lastSwitchMs && nowMs - this.lastSwitchMs < this.debounceMs) {
      return {
        previousMode: prev,
        nextMode: prev,
        nextTool: prev === 'eraser' ? 'eraser' : this.rememberedDrawTool,
        switched: false,
        timestampMs: nowMs
      };
    }
    this.lastSwitchMs = nowMs;
    this.mode = prev === 'pen' ? 'eraser' : 'pen';
    return {
      previousMode: prev,
      nextMode: this.mode,
      nextTool: this.mode === 'eraser' ? 'eraser' : this.rememberedDrawTool,
      switched: true,
      timestampMs: nowMs
    };
  }
}

/**
 * Returns IDs of annotation marks hit by an eraser brush centered at `eraserPt` (image coordinates).
 */
export function hitTestMarksForEraser(
  marks: readonly ErasableMarkView[],
  eraserPt: ShapePoint2D,
  eraserRadius: number
): string[] {
  const r = Math.max(4, eraserRadius);
  const hits: string[] = [];

  for (let i = 0; i < marks.length; i++) {
    const mark = marks[i];
    const pad = r + Math.max(2, mark.width * 0.5);
    if (mark.points.length === 0) continue;

    if (mark.kind === 'text') {
      const anchor = mark.points[0];
      const fontSz = Math.max(14, mark.fontSize ?? 24);
      const halfW = Math.max(fontSz, ((mark.text?.length ?? 4) * fontSz * 0.34));
      const halfH = fontSz * 0.7;
      if (
        eraserPt.x >= anchor.x - halfW - pad &&
        eraserPt.x <= anchor.x + halfW + pad &&
        eraserPt.y >= anchor.y - halfH - pad &&
        eraserPt.y <= anchor.y + halfH + pad
      ) {
        hits.push(mark.id);
      }
      continue;
    }

    if (mark.kind === 'box' && mark.points.length >= 2) {
      const p0 = mark.points[0];
      const p1 = mark.points[mark.points.length - 1];
      const minX = Math.min(p0.x, p1.x);
      const maxX = Math.max(p0.x, p1.x);
      const minY = Math.min(p0.y, p1.y);
      const maxY = Math.max(p0.y, p1.y);
      const corners: ShapePoint2D[] = [
        { x: minX, y: minY },
        { x: maxX, y: minY },
        { x: maxX, y: maxY },
        { x: minX, y: maxY }
      ];
      let hit = false;
      for (let e = 0; e < 4; e++) {
        if (pointToSegmentDist(eraserPt, corners[e], corners[(e + 1) % 4]) <= pad) {
          hit = true;
          break;
        }
      }
      if (hit) hits.push(mark.id);
      continue;
    }

    if (mark.kind === 'ellipse' && mark.points.length >= 2) {
      let hit = false;
      if (mark.points.length === 2) {
        const p0 = mark.points[0];
        const p1 = mark.points[1];
        const bounds: ShapeBounds2D = {
          x: Math.min(p0.x, p1.x),
          y: Math.min(p0.y, p1.y),
          width: Math.abs(p1.x - p0.x),
          height: Math.abs(p1.y - p0.y)
        };
        const ring = sampleEllipsePerimeter(bounds, 24);
        for (let k = 1; k < ring.length; k++) {
          if (pointToSegmentDist(eraserPt, ring[k - 1], ring[k]) <= pad) {
            hit = true;
            break;
          }
        }
      } else {
        for (let k = 1; k < mark.points.length; k++) {
          if (pointToSegmentDist(eraserPt, mark.points[k - 1], mark.points[k]) <= pad) {
            hit = true;
            break;
          }
        }
      }
      if (hit) hits.push(mark.id);
      continue;
    }

    if (mark.points.length === 1) {
      if (dist(eraserPt, mark.points[0]) <= pad) hits.push(mark.id);
      continue;
    }

    // Pen, line, and arrow polyline segments
    for (let k = 1; k < mark.points.length; k++) {
      if (pointToSegmentDist(eraserPt, mark.points[k - 1], mark.points[k]) <= pad) {
        hits.push(mark.id);
        break;
      }
    }
  }

  return hits;
}
