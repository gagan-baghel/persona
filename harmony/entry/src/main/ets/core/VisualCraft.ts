/**
 * Pure TypeScript visual craft utilities for HarmonyOS Wave 29A:
 * - 8-stop smoothstep scrim & horizontal chip EdgeFade calculations
 * - Dual-layer Clay & BeautifulUI shadow + specular hairline rim specs
 * - Offscreen skeleton shimmer pulse phase & Reduce Motion fallback
 * - 3x3 PixelLoader chevron/orbit cell opacity curves & live 0.1s tabular timer
 * - Multi-question BeautifulApprovalCard stepper state machine & deliberate-tap guard
 * - Collection view state selector (skeleton / empty / search empty / error / content)
 */

export type CraftElevationTier = 'card' | 'floating' | 'hero' | 'button' | 'overlay';

export interface CraftShadowLayer {
  readonly radius: number;
  readonly offsetX: number;
  readonly offsetY: number;
  readonly kind: 'key' | 'ambient' | 'highlight' | 'clay_depth' | 'floating' | 'none';
}

export interface SurfaceCraftSpec {
  readonly styleId: string;
  readonly dark: boolean;
  readonly tier: CraftElevationTier;
  readonly primaryShadow: CraftShadowLayer;
  readonly secondaryShadow: CraftShadowLayer | null;
  readonly hasDualShadow: boolean;
  readonly rimWidthVp: number;
  readonly hasSpecularTopRim: boolean;
  readonly specularTopRimWidthVp: number;
  readonly usesBlurMaterial: boolean;
}

export interface SmoothstepStop {
  readonly location: number;
  readonly alpha: number;
}

export interface HorizontalEdgeFadeMetrics {
  readonly showLeading: boolean;
  readonly showTrailing: boolean;
  readonly active: boolean;
  readonly fadeWidthVp: number;
  readonly fadeFraction: number;
  readonly clearFraction: number;
  readonly leadingOpacity: number;
  readonly trailingOpacity: number;
}

export interface ShimmerPhaseState {
  readonly progress: number;
  readonly translateFraction: number;
  readonly pulseOpacity: number;
  readonly animated: boolean;
}

export type PixelLoaderPattern = 'drive' | 'dots' | 'orbit';

export type OdometerDirection = 'up' | 'down' | 'none';

export interface OdometerStepFormat {
  readonly label: string;
  readonly current: number;
  readonly total: number;
  readonly direction: OdometerDirection;
}

export interface ApprovalStepperChoice {
  readonly preview?: string;
  readonly key: string;
  readonly label: string;
  readonly detail?: string;
  readonly tag?: string;
  readonly enabled?: boolean;
}

export interface ApprovalStepperQuestion {
  readonly key: string;
  readonly prompt: string;
  readonly eyebrow?: string;
  readonly multiSelect: boolean;
  readonly choices: readonly ApprovalStepperChoice[];
  readonly allowsCustom: boolean;
}

export interface ApprovalStepperAnswers {
  readonly picks: Readonly<Record<string, readonly string[]>>;
  readonly custom: Readonly<Record<string, string>>;
}

export type CollectionVisualState = 'skeleton' | 'error' | 'empty_search' | 'empty_default' | 'content';

const PIXEL_ORBIT_ORDER: readonly number[] = [0, 1, 2, 5, 8, 7, 6, 3];
const PIXEL_KEYFRAMES: ReadonlyArray<readonly [number, number]> = [
  [0, 0.15],
  [0.18, 1.0],
  [0.42, 1.0],
  [0.62, 0.15],
  [1.0, 0.15]
];

export const DELIBERATE_TAP_DRAG_THRESHOLD_VP: number = 10;
export const DELIBERATE_TAP_COOLDOWN_MS: number = 250;
export const APPROVAL_AUTO_ADVANCE_DELAY_MS: number = 480;

/** Clamps a number to [min, max], returning min if non-finite. */
export function clampUnit(value: number): number {
  if (!Number.isFinite(value)) return 0;
  if (value <= 0) return 0;
  if (value >= 1) return 1;
  return value;
}

/** Cubic Hermite smoothstep curve: 3t^2 - 2t^3 on [0, 1]. */
export function smoothstep(t: number): number {
  const x = clampUnit(t);
  return x * x * (3 - 2 * x);
}

/**
 * Generates an 8-interval (9-stop) smoothstep scrim opacity table matching iOS EasedFade.
 * When `solidFraction > 0`, inserts an opaque anchor at 0 before easing to clear over the remainder.
 */
export function smoothstepScrimStops(
  solidFraction: number = 0,
  steps: number = 8,
  opaqueToClear: boolean = true
): SmoothstepStop[] {
  const safeSteps = Math.max(2, Math.min(16, Math.round(Number.isFinite(steps) ? steps : 8)));
  const start = clampUnit(solidFraction);
  const length = Math.max(0, 1 - start);
  const out: SmoothstepStop[] = [];

  if (opaqueToClear) {
    if (start > 0) {
      out.push({ location: 0, alpha: 1 });
    }
    for (let i = 0; i <= safeSteps; i++) {
      const t = i / safeSteps;
      const eased = smoothstep(t);
      const location = Math.min(1, Number((start + length * t).toFixed(4)));
      const alpha = Number((1 - eased).toFixed(4));
      out.push({ location, alpha });
    }
    return out;
  }

  for (let i = 0; i <= safeSteps; i++) {
    const t = i / safeSteps;
    const eased = smoothstep(t);
    const location = Math.min(1, Number((length * t).toFixed(4)));
    const alpha = Number(eased.toFixed(4));
    out.push({ location, alpha });
  }
  if (start > 0) {
    out.push({ location: 1, alpha: 1 });
  }
  return out;
}

/**
 * Computes horizontal chip scroller edge-fade visibility & geometry from scroll metrics.
 * Matches iOS EdgeFade: never exceeds 25% of container width, inactive when all chips fit.
 */
export function computeHorizontalEdgeFade(
  scrollOffsetX: number,
  contentWidthVp: number,
  viewportWidthVp: number,
  fadeEdgeVp: number = 24,
  clearVp: number = 0,
  thresholdVp: number = 1
): HorizontalEdgeFadeMetrics {
  const viewport = Number.isFinite(viewportWidthVp) && viewportWidthVp > 0 ? viewportWidthVp : 0;
  const content = Number.isFinite(contentWidthVp) && contentWidthVp > 0 ? contentWidthVp : 0;
  const offset = Number.isFinite(scrollOffsetX) ? scrollOffsetX : 0;
  const threshold = Math.max(0.5, Number.isFinite(thresholdVp) ? thresholdVp : 1);

  if (viewport <= 0 || content <= viewport + threshold) {
    return {
      showLeading: false,
      showTrailing: false,
      active: false,
      fadeWidthVp: 0,
      fadeFraction: 0,
      clearFraction: 0,
      leadingOpacity: 0,
      trailingOpacity: 0
    };
  }

  const maxOffset = Math.max(0, content - viewport);
  const clampedOffset = Math.max(0, Math.min(maxOffset, offset));
  const showLeading = clampedOffset > threshold;
  const showTrailing = clampedOffset < maxOffset - threshold;
  const safeFade = Math.max(0, Number.isFinite(fadeEdgeVp) ? fadeEdgeVp : 24);
  const fadeFraction = Math.min(safeFade / viewport, 0.25);
  const clearFraction = Math.min(Math.max(0, Number.isFinite(clearVp) ? clearVp : 0) / viewport, fadeFraction);
  const fadeWidthVp = Math.round(viewport * fadeFraction * 10) / 10;

  // Smoothly ramp opacity over the first/last 12vp of scroll travel so edge masks never pop abruptly.
  const leadingOpacity = showLeading ? smoothstep(Math.min(1, clampedOffset / 12)) : 0;
  const trailingOpacity = showTrailing ? smoothstep(Math.min(1, (maxOffset - clampedOffset) / 12)) : 0;

  return {
    showLeading,
    showTrailing,
    active: showLeading || showTrailing,
    fadeWidthVp,
    fadeFraction: Number(fadeFraction.toFixed(4)),
    clearFraction: Number(clearFraction.toFixed(4)),
    leadingOpacity: Number(leadingOpacity.toFixed(4)),
    trailingOpacity: Number(trailingOpacity.toFixed(4))
  };
}

/**
 * Computes dual-layer shadow geometry, rim thickness, specular top hairline flag, and blur material
 * for each Persona interface style across card/floating/hero/button/overlay tiers.
 */
export function computeSurfaceCraft(
  styleId: string,
  dark: boolean,
  tier: CraftElevationTier = 'card'
): SurfaceCraftSpec {
  const normalized = styleId || 'glass';

  if (normalized === 'clay') {
    const primary: CraftShadowLayer = tier === 'button'
      ? { radius: 8, offsetX: 3, offsetY: 5, kind: 'clay_depth' }
      : { radius: 12, offsetX: 5, offsetY: 8, kind: 'clay_depth' };
    const secondary: CraftShadowLayer = tier === 'button'
      ? { radius: 4, offsetX: -2, offsetY: -2, kind: 'highlight' }
      : { radius: 6, offsetX: -4, offsetY: -4, kind: 'highlight' };
    return {
      styleId: normalized,
      dark,
      tier,
      primaryShadow: primary,
      secondaryShadow: secondary,
      hasDualShadow: true,
      rimWidthVp: 1,
      hasSpecularTopRim: true,
      specularTopRimWidthVp: 1,
      usesBlurMaterial: false
    };
  }

  if (normalized === 'beautiful') {
    if (tier === 'button') {
      return {
        styleId: normalized,
        dark,
        tier,
        primaryShadow: { radius: 2, offsetX: 0, offsetY: 1, kind: 'key' },
        secondaryShadow: { radius: 6, offsetX: 0, offsetY: 3, kind: 'ambient' },
        hasDualShadow: true,
        rimWidthVp: 1,
        hasSpecularTopRim: true,
        specularTopRimWidthVp: 1,
        usesBlurMaterial: false
      };
    }
    if (tier === 'hero' || tier === 'overlay') {
      return {
        styleId: normalized,
        dark,
        tier,
        primaryShadow: { radius: 16, offsetX: 0, offsetY: 10, kind: 'ambient' },
        secondaryShadow: { radius: 4, offsetX: 0, offsetY: 3, kind: 'key' },
        hasDualShadow: true,
        rimWidthVp: 1,
        hasSpecularTopRim: true,
        specularTopRimWidthVp: 1,
        usesBlurMaterial: true
      };
    }
    if (tier === 'floating') {
      return {
        styleId: normalized,
        dark,
        tier,
        primaryShadow: { radius: 12, offsetX: 0, offsetY: 6, kind: 'ambient' },
        secondaryShadow: { radius: 2, offsetX: 0, offsetY: 1.5, kind: 'key' },
        hasDualShadow: true,
        rimWidthVp: 1,
        hasSpecularTopRim: true,
        specularTopRimWidthVp: 1,
        usesBlurMaterial: true
      };
    }
    // 'card'
    return {
      styleId: normalized,
      dark,
      tier,
      primaryShadow: { radius: 10, offsetX: 0, offsetY: 5, kind: 'ambient' },
      secondaryShadow: { radius: 1.5, offsetX: 0, offsetY: 1, kind: 'key' },
      hasDualShadow: true,
      rimWidthVp: 1,
      hasSpecularTopRim: true,
      specularTopRimWidthVp: 1,
      usesBlurMaterial: false
    };
  }

  if (normalized === 'island') {
    return {
      styleId: normalized,
      dark,
      tier,
      primaryShadow: { radius: 20, offsetX: 0, offsetY: 10, kind: 'floating' },
      secondaryShadow: null,
      hasDualShadow: false,
      rimWidthVp: 0,
      hasSpecularTopRim: false,
      specularTopRimWidthVp: 0,
      usesBlurMaterial: false
    };
  }

  if (normalized === 'lark') {
    return {
      styleId: normalized,
      dark,
      tier,
      primaryShadow: { radius: 0, offsetX: 0, offsetY: 0, kind: 'none' },
      secondaryShadow: null,
      hasDualShadow: false,
      rimWidthVp: 0.5,
      hasSpecularTopRim: false,
      specularTopRimWidthVp: 0,
      usesBlurMaterial: false
    };
  }

  // 'glass' / default
  const radius = tier === 'hero' || tier === 'overlay'
    ? (dark ? 18 : 16)
    : tier === 'floating'
      ? (dark ? 14 : 12)
      : tier === 'button'
        ? 10
        : 0;
  const offsetY = tier === 'hero' || tier === 'overlay'
    ? (dark ? 6 : 4)
    : tier === 'floating'
      ? (dark ? 4 : 3)
      : tier === 'button'
        ? 3
        : 0;
  return {
    styleId: normalized,
    dark,
    tier,
    primaryShadow: { radius, offsetX: 0, offsetY, kind: radius > 0 ? 'floating' : 'none' },
    secondaryShadow: null,
    hasDualShadow: false,
    rimWidthVp: 0.5,
    hasSpecularTopRim: false,
    specularTopRimWidthVp: 0,
    usesBlurMaterial: tier === 'floating' || tier === 'overlay' || tier === 'hero'
  };
}

/**
 * Computes skeleton shimmer sweep progress & fallback calm opacity under Reduce Motion.
 */
export function computeShimmerPhase(
  elapsedMs: number,
  periodMs: number = 1400,
  reduceMotion: boolean = false
): ShimmerPhaseState {
  if (reduceMotion) {
    return {
      progress: 0,
      translateFraction: 0,
      pulseOpacity: 0.55,
      animated: false
    };
  }
  const safePeriod = Number.isFinite(periodMs) && periodMs > 0 ? periodMs : 1400;
  const safeElapsed = Number.isFinite(elapsedMs) && elapsedMs >= 0 ? elapsedMs : 0;
  const progress = (safeElapsed % safePeriod) / safePeriod;
  // Sweeps cleanly from -1.0x to +1.0x across the skeleton surface.
  const translateFraction = -1 + progress * 2;
  const wave = 0.5 - 0.5 * Math.cos(progress * Math.PI * 2);
  const pulseOpacity = Number((0.45 + 0.4 * smoothstep(wave)).toFixed(4));
  return {
    progress: Number(progress.toFixed(4)),
    translateFraction: Number(translateFraction.toFixed(4)),
    pulseOpacity,
    animated: true
  };
}

function pixelCellDelay(pattern: PixelLoaderPattern, index: number): number | null {
  if (index < 0 || index >= 9) return null;
  if (pattern === 'orbit') {
    const orderIdx = PIXEL_ORBIT_ORDER.indexOf(index);
    return orderIdx >= 0 ? orderIdx * 0.11 : null;
  }
  const col = index % 3;
  const row = Math.floor(index / 3);
  const step = col + Math.abs(row - 1);
  return step * 0.09;
}

function interpolatePixelKeyframes(fraction: number): number {
  const f = clampUnit(fraction);
  for (let i = 0; i < PIXEL_KEYFRAMES.length - 1; i++) {
    const startT = PIXEL_KEYFRAMES[i][0];
    const startV = PIXEL_KEYFRAMES[i][1];
    const endT = PIXEL_KEYFRAMES[i + 1][0];
    const endV = PIXEL_KEYFRAMES[i + 1][1];
    if (f >= startT && f <= endT) {
      const span = endT - startT;
      if (span <= 0) return endV;
      const local = smoothstep((f - startT) / span);
      return startV + (endV - startV) * local;
    }
  }
  return 0.15;
}

/**
 * Computes the 9 cell opacities (row-major 3x3) for PixelLoader matching iOS LoadingState.swift.
 * Under Reduce Motion, freezes dim at resting values (0.15 lit cells, 0.07 center orbit hole).
 */
export function computePixelGridOpacities(
  pattern: PixelLoaderPattern,
  elapsedSeconds: number,
  reduceMotion: boolean = false
): number[] {
  const duration = pattern === 'orbit' ? 0.95 : 0.65;
  const out: number[] = [];
  for (let i = 0; i < 9; i++) {
    const delay = pixelCellDelay(pattern, i);
    if (delay === null) {
      out.push(0.07);
      continue;
    }
    if (reduceMotion || !Number.isFinite(elapsedSeconds) || elapsedSeconds < 0) {
      out.push(0.15);
      continue;
    }
    const local = elapsedSeconds - delay;
    if (local < 0) {
      out.push(0.15);
      continue;
    }
    const cycle = (local % duration) / duration;
    out.push(Number(interpolatePixelKeyframes(cycle).toFixed(4)));
  }
  return out;
}

/**
 * Formats live elapsed milliseconds in 0.1s tabular increments (`0.0s`, `12.3s`, `2m 5.0s`),
 * matching iOS `LoadingState.formatElapsed`.
 */
export function formatLiveElapsedTenths(elapsedMs: number): string {
  const safeMs = Number.isFinite(elapsedMs) && elapsedMs > 0 ? elapsedMs : 0;
  const tenths = Math.floor(safeMs / 100);
  if (tenths < 600) {
    return (tenths / 10).toFixed(1) + 's';
  }
  const minutes = Math.floor(tenths / 600);
  const restSeconds = ((tenths % 600) / 10).toFixed(1);
  return String(minutes) + 'm ' + restSeconds + 's';
}

/**
 * Formats the rolling step odometer (`1 / N`) and scroll direction for BeautifulApprovalCard.
 */
export function formatOdometerStep(
  currentIndex: number,
  totalCount: number,
  previousIndex: number = currentIndex
): OdometerStepFormat {
  const safeTotal = Math.max(1, Math.floor(Number.isFinite(totalCount) ? totalCount : 1));
  const safeCurrent = Math.max(0, Math.min(safeTotal - 1, Math.floor(Number.isFinite(currentIndex) ? currentIndex : 0)));
  const safePrev = Math.max(0, Math.min(safeTotal - 1, Math.floor(Number.isFinite(previousIndex) ? previousIndex : safeCurrent)));
  const direction: OdometerDirection = safeCurrent > safePrev ? 'up' : safeCurrent < safePrev ? 'down' : 'none';
  return {
    label: String(safeCurrent + 1) + ' / ' + String(safeTotal),
    current: safeCurrent + 1,
    total: safeTotal,
    direction
  };
}

/**
 * Deliberate-tap scroll-vs-tap guard matching iOS DeliberateTap.swift:
 * rejects taps when finger travel >= 10vp or within 250ms after a scroll/drag ended.
 */
export function isDeliberateTap(
  dragDistanceVp: number,
  isDragging: boolean,
  msSinceDragEnd: number
): boolean {
  if (isDragging) return false;
  if (Number.isFinite(dragDistanceVp) && Math.abs(dragDistanceVp) >= DELIBERATE_TAP_DRAG_THRESHOLD_VP) return false;
  if (Number.isFinite(msSinceDragEnd) && msSinceDragEnd >= 0 && msSinceDragEnd < DELIBERATE_TAP_COOLDOWN_MS) return false;
  return true;
}

/** Checks whether a question step has either selected options or non-blank custom text. */
export function hasApprovalStepAnswer(
  answers: ApprovalStepperAnswers,
  questionKey: string
): boolean {
  const picked = answers.picks[questionKey];
  if (Array.isArray(picked) && picked.length > 0) return true;
  const custom = answers.custom[questionKey];
  return typeof custom === 'string' && custom.trim().length > 0;
}

/** Checks whether every question in the stepper has an answer ready for submission. */
export function canSubmitAllApprovalSteps(
  questions: readonly ApprovalStepperQuestion[],
  answers: ApprovalStepperAnswers
): boolean {
  if (!questions.length) return false;
  return questions.every((q: ApprovalStepperQuestion) => hasApprovalStepAnswer(answers, q.key));
}

/** Toggles a choice in single-choice (replace + clear custom) or multi-choice mode. */
export function toggleApprovalChoice(
  answers: ApprovalStepperAnswers,
  question: ApprovalStepperQuestion,
  choiceLabel: string
): ApprovalStepperAnswers {
  const nextPicks: Record<string, readonly string[]> = {};
  const nextCustom: Record<string, string> = {};
  for (const k of Object.keys(answers.picks)) nextPicks[k] = answers.picks[k];
  for (const k of Object.keys(answers.custom)) nextCustom[k] = answers.custom[k];

  if (!question.multiSelect) {
    nextPicks[question.key] = [choiceLabel];
    nextCustom[question.key] = '';
    return { picks: nextPicks, custom: nextCustom };
  }

  const current = answers.picks[question.key] || [];
  const exists = current.includes(choiceLabel);
  const updated = exists
    ? current.filter((item: string) => item !== choiceLabel)
    : current.concat([choiceLabel]);
  const ordered = question.choices
    .map((c: ApprovalStepperChoice) => c.label)
    .filter((label: string) => updated.includes(label));
  nextPicks[question.key] = ordered.length > 0 || exists ? ordered : updated;
  return { picks: nextPicks, custom: nextCustom };
}

/** Sets free-text custom answer on a step; clears single-choice pick when typing custom text. */
export function setApprovalCustomText(
  answers: ApprovalStepperAnswers,
  question: ApprovalStepperQuestion,
  text: string
): ApprovalStepperAnswers {
  const nextPicks: Record<string, readonly string[]> = {};
  const nextCustom: Record<string, string> = {};
  for (const k of Object.keys(answers.picks)) nextPicks[k] = answers.picks[k];
  for (const k of Object.keys(answers.custom)) nextCustom[k] = answers.custom[k];

  nextCustom[question.key] = text;
  if (!question.multiSelect && text.trim().length > 0) {
    nextPicks[question.key] = [];
  }
  return { picks: nextPicks, custom: nextCustom };
}

/** Determines whether tapping a choice should schedule auto-advance to next step / submit. */
export function shouldAutoAdvanceApprovalStep(
  question: ApprovalStepperQuestion,
  autoAdvanceEnabled: boolean
): boolean {
  return autoAdvanceEnabled && !question.multiSelect;
}

/**
 * Selects the appropriate visual placeholder state for a list/collection view.
 * Avoids showing empty states during initial loading and replaces raw spinners with skeletons.
 */
export function resolveCollectionVisualState(
  loading: boolean,
  itemCount: number,
  hasSearchOrFilter: boolean,
  hasError: boolean = false
): CollectionVisualState {
  if (itemCount > 0) return 'content';
  if (loading) return 'skeleton';
  if (hasError) return 'error';
  if (hasSearchOrFilter) return 'empty_search';
  return 'empty_default';
}
