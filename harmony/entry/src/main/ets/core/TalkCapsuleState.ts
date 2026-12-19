/**
 * Pure state machine and drag-zone classifier for the Hold-to-Transcribe Talk Capsule (`#19355`).
 * Aligned with iOS `ComposerTalkCapsule.swift` (`Theme.TalkCapsule` & `ComposerTalkHold`).
 */

export const TALK_LIFT_DISTANCE: number = 56;
export const TALK_EDIT_OFFSET: number = 44;
export const TALK_TAP_SLOP: number = 16;
export const TALK_FIELD_HOLD_DELAY_MS: number = 220;
export const TALK_PREVIEW_MAX_LINES: number = 3;
export const MAX_TALK_DRAFT_LENGTH: number = 100000;

export type ComposerFieldPressStage = 'idle' | 'pressed' | 'holding' | 'spent';
export interface ComposerFieldPressOutcome {
  readonly kind: 'none' | 'tap' | 'release' | 'abandon';
  readonly dx: number;
  readonly dy: number;
}

export type TalkCapsulePhase = 'idle' | 'holding' | 'canceling' | 'edit_on_release' | 'unavailable';
export type TalkReleaseZone = 'release-send' | 'slide-up-cancel' | 'slide-up-right-edit';
export type TalkCapsuleAction = 'send' | 'cancel' | 'edit';

export interface TalkReleaseOutcome {
  readonly action: TalkCapsuleAction;
  readonly text: string;
  readonly empty: boolean;
}

function clampFinite(value: number): number {
  return Number.isFinite(value) ? value : 0;
}

export function classifyTalkDragZone(dx: number, dy: number): TalkReleaseZone {
  const safeDx = clampFinite(dx);
  const safeDy = clampFinite(dy);
  const upward = Math.max(0, -safeDy);
  if (upward < TALK_LIFT_DISTANCE) {
    return 'release-send';
  }
  return safeDx >= TALK_EDIT_OFFSET ? 'slide-up-right-edit' : 'slide-up-cancel';
}

export function withinTalkTapSlop(dx: number, dy: number): boolean {
  const safeDx = clampFinite(dx);
  const safeDy = clampFinite(dy);
  return Math.hypot(safeDx, safeDy) <= TALK_TAP_SLOP;
}

export function joinDictatedDraft(
  draft: string,
  heard: string,
  maxLength: number = MAX_TALK_DRAFT_LENGTH
): string {
  const limit = Number.isFinite(maxLength) && maxLength > 0 ? Math.floor(maxLength) : MAX_TALK_DRAFT_LENGTH;
  const spoken = heard.trim();
  if (!spoken) return draft.length > limit ? draft.slice(0, limit) : draft;
  const joined = !draft
    ? spoken
    : /\s$/.test(draft)
      ? draft + spoken
      : draft + ' ' + spoken;
  return joined.length > limit ? joined.slice(0, limit) : joined;
}

export class TalkCapsuleStateMachine {
  modeOn: boolean = false;
  phase: TalkCapsulePhase = 'idle';
  zone: TalkReleaseZone = 'release-send';
  draft: string = '';
  heard: string = '';
  dx: number = 0;
  dy: number = 0;
  unavailableReason: string = '';
  runId: number = 0;
  private committed: boolean = false;

  isActive(): boolean {
    return this.phase === 'holding' || this.phase === 'canceling' || this.phase === 'edit_on_release';
  }

  toggleMode(): boolean {
    if (this.modeOn) {
      this.cancelActive();
      this.modeOn = false;
      return false;
    }
    this.clearUnavailable();
    this.modeOn = true;
    return true;
  }

  exitMode(): void {
    if (!this.modeOn) return;
    if (!this.isActive()) {
      this.modeOn = false;
    }
  }

  beginHold(draft: string, available: boolean, unavailableReason: string = 'phone_dictation_unavailable'): boolean {
    if (this.isActive()) return false;
    if (!available) {
      this.phase = 'unavailable';
      this.unavailableReason = unavailableReason || 'phone_dictation_unavailable';
      this.zone = 'release-send';
      this.dx = 0;
      this.dy = 0;
      this.heard = '';
      return false;
    }
    this.runId += 1;
    this.draft = draft;
    this.heard = '';
    this.dx = 0;
    this.dy = 0;
    this.zone = 'release-send';
    this.unavailableReason = '';
    this.committed = false;
    this.phase = 'holding';
    return true;
  }

  moveHold(dx: number, dy: number): TalkReleaseZone {
    const safeDx = clampFinite(dx);
    const safeDy = clampFinite(dy);
    if (!this.isActive()) return this.zone;
    this.dx = Math.max(-480, Math.min(480, safeDx));
    this.dy = Math.max(-480, Math.min(240, safeDy));
    const nextZone = classifyTalkDragZone(this.dx, this.dy);
    this.zone = nextZone;
    if (nextZone === 'slide-up-cancel') this.phase = 'canceling';
    else if (nextZone === 'slide-up-right-edit') this.phase = 'edit_on_release';
    else this.phase = 'holding';
    return nextZone;
  }

  updatePreview(text: string, runId?: number): boolean {
    if (runId !== undefined && runId !== this.runId) return false;
    if (!this.isActive()) return false;
    this.heard = text;
    return true;
  }

  releaseHold(settledText?: string, maxLength: number = MAX_TALK_DRAFT_LENGTH): TalkReleaseOutcome {
    if (!this.isActive()) {
      return { action: 'cancel', text: this.draft, empty: true };
    }
    const zone = this.zone;
    const spoken = (settledText !== undefined && settledText.trim() ? settledText : this.heard).trim();
    const priorDraft = this.draft;
    this.resetMotion();

    if (zone === 'slide-up-cancel') {
      return { action: 'cancel', text: priorDraft, empty: false };
    }
    if (!spoken) {
      return { action: 'cancel', text: priorDraft, empty: true };
    }
    const joined = joinDictatedDraft(priorDraft, spoken, maxLength);
    this.committed = true;
    if (zone === 'slide-up-right-edit') {
      this.modeOn = false;
      return { action: 'edit', text: joined, empty: false };
    }
    return { action: 'send', text: joined, empty: false };
  }

  abandonHold(latestHeard?: string, maxLength: number = MAX_TALK_DRAFT_LENGTH): string {
    if (!this.isActive()) {
      this.resetMotion();
      return this.draft;
    }
    const priorDraft = this.draft;
    if (this.zone === 'slide-up-cancel' || this.phase === 'canceling') {
      this.resetMotion();
      return priorDraft;
    }
    const spoken = (latestHeard !== undefined && latestHeard.trim() ? latestHeard : this.heard).trim();
    let result = priorDraft;
    if (!this.committed && spoken) {
      result = joinDictatedDraft(priorDraft, spoken, maxLength);
      this.committed = true;
      this.modeOn = false;
    }
    this.resetMotion();
    return result;
  }

  failHold(reason: string): void {
    this.runId += 1;
    this.resetMotion();
    this.phase = 'unavailable';
    this.unavailableReason = reason || 'phone_dictation_unavailable';
  }

  cancelActive(): void {
    if (this.isActive()) {
      this.runId += 1;
    }
    this.resetMotion();
  }

  clearUnavailable(): void {
    if (this.phase === 'unavailable') {
      this.phase = 'idle';
      this.unavailableReason = '';
    }
  }

  private resetMotion(): void {
    this.phase = 'idle';
    this.zone = 'release-send';
    this.dx = 0;
    this.dy = 0;
    this.heard = '';
  }
}

/**
 * Pure touch state machine for the collapsed unfocused composer field (`#25814`):
 * - touch-down enters `pressed` (`pressedLook = true`),
 * - drifting outside `TALK_TAP_SLOP` before hold becomes `spent` (`pressedLook = false`),
 * - holding `TALK_FIELD_HOLD_DELAY_MS` inside slop enters `holding` with origin reset to the hold point,
 * - quick lift inside slop returns `'tap'` so only genuine taps focus the field,
 * - lift while holding returns `'release'`, system cancellation returns `'abandon'`.
 */
export class ComposerFieldPress {
  stage: ComposerFieldPressStage = 'idle';
  dx: number = 0;
  dy: number = 0;
  private originX: number = 0;
  private originY: number = 0;

  get pressedLook(): boolean {
    return this.stage === 'pressed';
  }

  begin(x: number = 0, y: number = 0): void {
    this.stage = 'pressed';
    this.originX = clampFinite(x);
    this.originY = clampFinite(y);
    this.dx = 0;
    this.dy = 0;
  }

  move(x: number, y: number): boolean {
    const relX = clampFinite(x) - this.originX;
    const relY = clampFinite(y) - this.originY;
    this.dx = relX;
    this.dy = relY;
    if (this.stage === 'pressed' && !withinTalkTapSlop(relX, relY)) {
      this.stage = 'spent';
      return true;
    }
    return false;
  }

  hold(x: number, y: number): boolean {
    if (this.stage !== 'pressed') return false;
    const relX = clampFinite(x) - this.originX;
    const relY = clampFinite(y) - this.originY;
    if (!withinTalkTapSlop(relX, relY)) {
      this.stage = 'spent';
      return false;
    }
    this.originX = clampFinite(x);
    this.originY = clampFinite(y);
    this.dx = 0;
    this.dy = 0;
    this.stage = 'holding';
    return true;
  }

  up(x: number, y: number): ComposerFieldPressOutcome {
    const relX = clampFinite(x) - this.originX;
    const relY = clampFinite(y) - this.originY;
    this.dx = relX;
    this.dy = relY;
    let outcome: ComposerFieldPressOutcome = { kind: 'none', dx: 0, dy: 0 };
    if (this.stage === 'pressed' && withinTalkTapSlop(relX, relY)) {
      outcome = { kind: 'tap', dx: relX, dy: relY };
    } else if (this.stage === 'holding') {
      outcome = { kind: 'release', dx: relX, dy: relY };
    }
    this.reset();
    return outcome;
  }

  cancel(): ComposerFieldPressOutcome {
    const outcome: ComposerFieldPressOutcome = this.stage === 'holding'
      ? { kind: 'abandon', dx: this.dx, dy: this.dy }
      : { kind: 'none', dx: 0, dy: 0 };
    this.reset();
    return outcome;
  }

  reset(): void {
    this.stage = 'idle';
    this.originX = 0;
    this.originY = 0;
    this.dx = 0;
    this.dy = 0;
  }
}
