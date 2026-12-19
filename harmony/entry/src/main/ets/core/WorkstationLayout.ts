/**
 * Pure-TS workstation layout engine for interactive 3-pane split resizing,
 * per-posture width persistence, snap detents, double-tap maximize/restore,
 * and wide-pane Code detach/swap on tri-fold & tablet postures.
 *
 * Zero ArkUI dependencies so host `node --test` suites can verify every bound,
 * detent crossing, and serialization case deterministically.
 */

import type { FoldPostureKind, FoldWidthClass } from './FoldPosture.ts';

export const WORKSTATION_LAYOUT_STORAGE_KEY: string = 'workstation.layout';

export const INSPECTOR_DETENT_COMPACT: number = 260;
export const INSPECTOR_DETENT_BALANCED: number = 320;
export const INSPECTOR_DETENT_CODE: number = 440;
export const INSPECTOR_DETENTS: readonly number[] = [
  INSPECTOR_DETENT_COMPACT,
  INSPECTOR_DETENT_BALANCED,
  INSPECTOR_DETENT_CODE
];

export const INSPECTOR_MIN_WIDTH_VP: number = 240;
export const INSPECTOR_MAX_WIDTH_VP: number = 640;
export const INSPECTOR_DEFAULT_CHAT_MIN_VP: number = 320;
export const INSPECTOR_SNAP_THRESHOLD_VP: number = 18;
export const INSPECTOR_SPLITTER_HIT_VP: number = 16;

export type InspectorDetentKind = 'compact' | 'balanced' | 'code_focus' | 'custom';

export interface WorkstationLayoutBounds {
  readonly minWidth: number;
  readonly maxWidth: number;
}

export interface WorkstationLayoutState {
  readonly widthsByPosture: Record<string, number>;
  readonly maximizedByPosture: Record<string, boolean>;
  readonly restoreWidthsByPosture: Record<string, number>;
  readonly codeDetached: boolean;
}

export interface InspectorMaximizeResult {
  readonly state: WorkstationLayoutState;
  readonly width: number;
  readonly maximized: boolean;
}

const VALID_POSTURES: readonly FoldPostureKind[] = [
  'straight',
  'cover',
  'dual_unfolded',
  'book_half_open',
  'trifold_angled',
  'trifold_unfolded',
  'hover_tabletop'
];

export function createDefaultWorkstationLayout(): WorkstationLayoutState {
  return {
    widthsByPosture: {},
    maximizedByPosture: {},
    restoreWidthsByPosture: {},
    codeDetached: false
  };
}

function cloneNumberRecord(source: Record<string, number>): Record<string, number> {
  const out: Record<string, number> = {};
  for (const key of Object.keys(source)) {
    out[key] = source[key];
  }
  return out;
}

function cloneBooleanRecord(source: Record<string, boolean>): Record<string, boolean> {
  const out: Record<string, boolean> = {};
  for (const key of Object.keys(source)) {
    out[key] = source[key];
  }
  return out;
}

/**
 * Computes safe minimum and maximum inspector widths for the current window and master column
 * so the primary chat pane never starves below `detailMinVp`.
 */
export function computeInspectorWidthBounds(
  windowWidthVp: number,
  masterWidthVp: number,
  detailMinVp: number = INSPECTOR_DEFAULT_CHAT_MIN_VP
): WorkstationLayoutBounds {
  const safeDetailMin = Number.isFinite(detailMinVp) && detailMinVp > 0
    ? Math.round(detailMinVp)
    : INSPECTOR_DEFAULT_CHAT_MIN_VP;
  const safeMaster = Number.isFinite(masterWidthVp) && masterWidthVp >= 0
    ? Math.round(masterWidthVp)
    : 0;
  if (!Number.isFinite(windowWidthVp) || windowWidthVp <= 0) {
    return {
      minWidth: INSPECTOR_MIN_WIDTH_VP,
      maxWidth: INSPECTOR_DETENT_CODE
    };
  }
  const availableForInspector = Math.floor(windowWidthVp - safeMaster - safeDetailMin);
  const clampedAvailable = Math.max(0, availableForInspector);
  const hardMax = Math.min(INSPECTOR_MAX_WIDTH_VP, clampedAvailable);
  const minWidth = Math.min(INSPECTOR_MIN_WIDTH_VP, hardMax);
  return {
    minWidth: minWidth,
    maxWidth: hardMax
  };
}

/**
 * Clamps a candidate inspector width into safe window-aware bounds.
 */
export function clampInspectorWidth(
  candidateVp: number,
  windowWidthVp: number,
  masterWidthVp: number,
  detailMinVp: number = INSPECTOR_DEFAULT_CHAT_MIN_VP
): number {
  const bounds = computeInspectorWidthBounds(windowWidthVp, masterWidthVp, detailMinVp);
  const safeCandidate = Number.isFinite(candidateVp) ? Math.round(candidateVp) : bounds.minWidth;
  return Math.max(bounds.minWidth, Math.min(bounds.maxWidth, safeCandidate));
}

/**
 * Returns the nearest snap detent (`260`, `320`, `440`) within `thresholdVp`, or `null`.
 */
export function findNearestInspectorDetent(
  widthVp: number,
  thresholdVp: number = INSPECTOR_SNAP_THRESHOLD_VP
): number | null {
  if (!Number.isFinite(widthVp)) return null;
  const threshold = Number.isFinite(thresholdVp) && thresholdVp >= 0 ? thresholdVp : INSPECTOR_SNAP_THRESHOLD_VP;
  let nearest: number | null = null;
  let bestDist = threshold + 1;
  for (const detent of INSPECTOR_DETENTS) {
    const dist = Math.abs(widthVp - detent);
    if (dist <= threshold && dist < bestDist) {
      bestDist = dist;
      nearest = detent;
    }
  }
  return nearest;
}

/**
 * Detects whether a continuous drag crossed any snap detent boundary (`260`, `320`, `440`)
 * inside the active bounds so the splitter can trigger `Haptics.tick()`.
 */
export function detectCrossedInspectorDetent(
  previousVp: number,
  nextVp: number,
  bounds?: WorkstationLayoutBounds
): number | null {
  if (!Number.isFinite(previousVp) || !Number.isFinite(nextVp) || previousVp === nextVp) {
    return null;
  }
  const low = Math.min(previousVp, nextVp);
  const high = Math.max(previousVp, nextVp);
  for (const detent of INSPECTOR_DETENTS) {
    if (bounds && (detent < bounds.minWidth || detent > bounds.maxWidth)) {
      continue;
    }
    const crossedUp = previousVp < detent && nextVp >= detent;
    const crossedDown = previousVp > detent && nextVp <= detent;
    if (crossedUp || crossedDown || (low < detent && high > detent)) {
      return detent;
    }
  }
  return null;
}

/**
 * Clamps and snaps the inspector width when the user releases the drag splitter.
 */
export function snapInspectorWidthOnRelease(
  widthVp: number,
  windowWidthVp: number,
  masterWidthVp: number,
  detailMinVp: number = INSPECTOR_DEFAULT_CHAT_MIN_VP,
  thresholdVp: number = INSPECTOR_SNAP_THRESHOLD_VP
): number {
  const bounds = computeInspectorWidthBounds(windowWidthVp, masterWidthVp, detailMinVp);
  const clamped = Math.max(bounds.minWidth, Math.min(bounds.maxWidth, Math.round(widthVp)));
  const detent = findNearestInspectorDetent(clamped, thresholdVp);
  if (detent !== null && detent >= bounds.minWidth && detent <= bounds.maxWidth) {
    return detent;
  }
  return clamped;
}

export function classifyInspectorDetent(widthVp: number): InspectorDetentKind {
  if (Math.abs(widthVp - INSPECTOR_DETENT_COMPACT) <= 6) return 'compact';
  if (Math.abs(widthVp - INSPECTOR_DETENT_BALANCED) <= 6) return 'balanced';
  if (Math.abs(widthVp - INSPECTOR_DETENT_CODE) <= 6) return 'code_focus';
  return 'custom';
}

export function isInspectorMaximizedForPosture(
  state: WorkstationLayoutState,
  posture: FoldPostureKind
): boolean {
  return state.maximizedByPosture[posture] === true;
}

/**
 * Resolves the effective inspector width for the current posture, clamped dynamically
 * to the live window and master column widths.
 */
export function resolveInspectorWidth(
  state: WorkstationLayoutState,
  posture: FoldPostureKind,
  fallbackWidthVp: number,
  windowWidthVp: number,
  masterWidthVp: number,
  detailMinVp: number = INSPECTOR_DEFAULT_CHAT_MIN_VP
): number {
  const bounds = computeInspectorWidthBounds(windowWidthVp, masterWidthVp, detailMinVp);
  if (state.maximizedByPosture[posture] === true) {
    return bounds.maxWidth;
  }
  const saved = state.widthsByPosture[posture];
  const preferred = typeof saved === 'number' && Number.isFinite(saved) && saved > 0
    ? saved
    : fallbackWidthVp;
  return clampInspectorWidth(preferred, windowWidthVp, masterWidthVp, detailMinVp);
}

/**
 * Updates the saved width for a posture after dragging the splitter and clears maximized state
 * unless the user dragged all the way to the upper bound.
 */
export function applyInspectorDragWidth(
  state: WorkstationLayoutState,
  posture: FoldPostureKind,
  widthVp: number,
  windowWidthVp: number,
  masterWidthVp: number,
  detailMinVp: number = INSPECTOR_DEFAULT_CHAT_MIN_VP
): WorkstationLayoutState {
  const clamped = clampInspectorWidth(widthVp, windowWidthVp, masterWidthVp, detailMinVp);
  const widths = cloneNumberRecord(state.widthsByPosture);
  const maximized = cloneBooleanRecord(state.maximizedByPosture);
  const restores = cloneNumberRecord(state.restoreWidthsByPosture);
  widths[posture] = clamped;
  maximized[posture] = false;
  return {
    widthsByPosture: widths,
    maximizedByPosture: maximized,
    restoreWidthsByPosture: restores,
    codeDetached: state.codeDetached
  };
}

/**
 * Double-tap handler on the splitter handle: toggles between maximized Code/Diff Focus width
 * and the previous restored width for the active `FoldPostureKind`.
 */
export function toggleInspectorMaximize(
  state: WorkstationLayoutState,
  posture: FoldPostureKind,
  currentWidthVp: number,
  windowWidthVp: number,
  masterWidthVp: number,
  detailMinVp: number = INSPECTOR_DEFAULT_CHAT_MIN_VP
): InspectorMaximizeResult {
  const bounds = computeInspectorWidthBounds(windowWidthVp, masterWidthVp, detailMinVp);
  const widths = cloneNumberRecord(state.widthsByPosture);
  const maximized = cloneBooleanRecord(state.maximizedByPosture);
  const restores = cloneNumberRecord(state.restoreWidthsByPosture);

  const currentlyMax = state.maximizedByPosture[posture] === true ||
    (bounds.maxWidth - currentWidthVp <= 4 && typeof state.restoreWidthsByPosture[posture] === 'number');

  if (currentlyMax) {
    const savedRestore = restores[posture];
    const targetRestore = typeof savedRestore === 'number' && Number.isFinite(savedRestore) && savedRestore > 0
      ? savedRestore
      : INSPECTOR_DETENT_BALANCED;
    const restoredWidth = clampInspectorWidth(targetRestore, windowWidthVp, masterWidthVp, detailMinVp);
    widths[posture] = restoredWidth;
    maximized[posture] = false;
    return {
      state: {
        widthsByPosture: widths,
        maximizedByPosture: maximized,
        restoreWidthsByPosture: restores,
        codeDetached: state.codeDetached
      },
      width: restoredWidth,
      maximized: false
    };
  }

  const remembered = clampInspectorWidth(currentWidthVp, windowWidthVp, masterWidthVp, detailMinVp);
  restores[posture] = remembered >= bounds.maxWidth - 4 ? INSPECTOR_DETENT_BALANCED : remembered;
  const maxTarget = bounds.maxWidth;
  widths[posture] = maxTarget;
  maximized[posture] = true;
  return {
    state: {
      widthsByPosture: widths,
      maximizedByPosture: maximized,
      restoreWidthsByPosture: restores,
      codeDetached: state.codeDetached
    },
    width: maxTarget,
    maximized: true
  };
}

/**
 * Code pane detach/swap is offered on tri-fold unfolded and XL tablet workstations
 * where a wide bottom/primary split can comfortably display diffs, files, and terminal.
 */
export function canDetachCodePane(
  posture: FoldPostureKind,
  widthClass: FoldWidthClass,
  windowWidthVp: number
): boolean {
  if (posture === 'trifold_unfolded') return true;
  if (widthClass === 'xl') return true;
  return Number.isFinite(windowWidthVp) && windowWidthVp >= 960 && posture !== 'cover' && posture !== 'straight';
}

export function toggleCodeDetached(
  state: WorkstationLayoutState,
  allowed: boolean
): WorkstationLayoutState {
  const nextDetached = allowed ? !state.codeDetached : false;
  return {
    widthsByPosture: cloneNumberRecord(state.widthsByPosture),
    maximizedByPosture: cloneBooleanRecord(state.maximizedByPosture),
    restoreWidthsByPosture: cloneNumberRecord(state.restoreWidthsByPosture),
    codeDetached: nextDetached
  };
}

export function setCodeDetached(
  state: WorkstationLayoutState,
  detached: boolean
): WorkstationLayoutState {
  return {
    widthsByPosture: cloneNumberRecord(state.widthsByPosture),
    maximizedByPosture: cloneBooleanRecord(state.maximizedByPosture),
    restoreWidthsByPosture: cloneNumberRecord(state.restoreWidthsByPosture),
    codeDetached: detached
  };
}

export function serializeWorkstationLayout(state: WorkstationLayoutState): string {
  return JSON.stringify({
    v: 1,
    widths: state.widthsByPosture,
    maximized: state.maximizedByPosture,
    restores: state.restoreWidthsByPosture,
    codeDetached: state.codeDetached === true
  });
}

function isValidPostureKey(key: string): boolean {
  return VALID_POSTURES.includes(key as FoldPostureKind);
}

export function deserializeWorkstationLayout(raw: string | undefined | null): WorkstationLayoutState {
  if (typeof raw !== 'string' || !raw.trim()) {
    return createDefaultWorkstationLayout();
  }
  try {
    const parsed = JSON.parse(raw) as Record<string, Object>;
    if (!parsed || typeof parsed !== 'object') {
      return createDefaultWorkstationLayout();
    }
    const widths: Record<string, number> = {};
    const rawWidths = parsed['widths'] as Record<string, Object> | undefined;
    if (rawWidths && typeof rawWidths === 'object') {
      for (const key of Object.keys(rawWidths)) {
        const val = Number(rawWidths[key]);
        if (isValidPostureKey(key) && Number.isFinite(val) && val >= INSPECTOR_MIN_WIDTH_VP && val <= INSPECTOR_MAX_WIDTH_VP) {
          widths[key] = Math.round(val);
        }
      }
    }
    const maximized: Record<string, boolean> = {};
    const rawMax = parsed['maximized'] as Record<string, Object> | undefined;
    if (rawMax && typeof rawMax === 'object') {
      for (const key of Object.keys(rawMax)) {
        if (isValidPostureKey(key) && typeof rawMax[key] === 'boolean') {
          maximized[key] = rawMax[key] as boolean;
        }
      }
    }
    const restores: Record<string, number> = {};
    const rawRestores = parsed['restores'] as Record<string, Object> | undefined;
    if (rawRestores && typeof rawRestores === 'object') {
      for (const key of Object.keys(rawRestores)) {
        const val = Number(rawRestores[key]);
        if (isValidPostureKey(key) && Number.isFinite(val) && val >= INSPECTOR_MIN_WIDTH_VP && val <= INSPECTOR_MAX_WIDTH_VP) {
          restores[key] = Math.round(val);
        }
      }
    }
    return {
      widthsByPosture: widths,
      maximizedByPosture: maximized,
      restoreWidthsByPosture: restores,
      codeDetached: parsed['codeDetached'] === true
    };
  } catch (_) {
    return createDefaultWorkstationLayout();
  }
}
