/**
 * Pure TypeScript causal placement helper for active streaming previews & outgoing interjections (#34685).
 * Zero ArkUI dependencies so Node test suites can import directly.
 *
 * Invariants:
 * 1. An active non-empty streaming preview stays attached to its owning echoed turn (NEVER jumps below
 *    newer un-echoed outgoing `heldBubbles` / `localMessages`).
 * 2. When a newer user turn echoes AFTER `streamOwnerSeq`, a stale preview belonging to an earlier turn
 *    is NOT attached to the newer echoed turn.
 * 3. A queued interjection never suppresses an active non-empty stream or emits an empty-response placeholder.
 */

export const STREAM_OWNER_UNSET: number = -1;
export const STREAM_OWNER_PRE_ECHO: number = -2;

export interface InterjectionMessageRef {
  readonly role: string;
  readonly text: string;
  readonly hasTurnDuration: boolean;
  readonly hasProcessIds: boolean;
  readonly narration: boolean;
}

export interface InterjectionPlacementInput {
  readonly liveText: string;
  readonly streamOwnerSeq: number;
  readonly latestEchoedUserSeq: number;
  readonly lastDisplay?: InterjectionMessageRef;
}

export type InterjectionStreamPlacement = 'none' | 'replace_last' | 'append_before_outbox';

export interface InterjectionPlacementResult {
  readonly placement: InterjectionStreamPlacement;
  readonly text: string;
  readonly narration: boolean;
  readonly staleForNewTurn: boolean;
}

/**
 * Tracks the owning echoed user turn for the active live stream (#34685):
 * - Empty live text resets to `STREAM_OWNER_UNSET`.
 * - A fresh stream before the first user echo uses `STREAM_OWNER_PRE_ECHO` and adopts the
 *   first echoed user seq as soon as it arrives (never fabricating seq `0`).
 * - Once bound to an echoed turn (`>= 0`), a non-prefix edit on an older stream does NOT
 *   hijack a newer echoed turn; only an explicit `turnReset` or fresh non-empty stream after
 *   empty text rebinds to the new turn.
 */
export function resolveStreamOwnerSeq(
  currentOwnerSeq: number,
  latestEchoedUserSeq: number,
  prevLiveText: string,
  nextLiveText: string,
  turnReset: boolean = false
): number {
  if (!nextLiveText || !nextLiveText.trim()) return STREAM_OWNER_UNSET;
  if (turnReset || currentOwnerSeq === STREAM_OWNER_UNSET || !prevLiveText || !prevLiveText.trim()) {
    return latestEchoedUserSeq >= 0 ? latestEchoedUserSeq : STREAM_OWNER_PRE_ECHO;
  }
  if (currentOwnerSeq === STREAM_OWNER_PRE_ECHO) {
    return latestEchoedUserSeq >= 0 ? latestEchoedUserSeq : STREAM_OWNER_PRE_ECHO;
  }
  return currentOwnerSeq;
}

export function placeLivePreviewAndOutbox(input: InterjectionPlacementInput): InterjectionPlacementResult {
  const liveText = input.liveText || '';
  if (!liveText.trim()) {
    return { placement: 'none', text: '', narration: false, staleForNewTurn: false };
  }
  const hasKnownOwner = input.streamOwnerSeq >= 0;
  const hasNewerEcho = hasKnownOwner && input.latestEchoedUserSeq > input.streamOwnerSeq;
  if (hasNewerEcho) {
    return { placement: 'none', text: '', narration: false, staleForNewTurn: true };
  }
  const last = input.lastDisplay;
  const continues = !!last &&
    last.role === 'assistant' &&
    last.text.length > 0 &&
    !last.hasTurnDuration &&
    !last.hasProcessIds &&
    liveText.startsWith(last.text);
  return {
    placement: continues ? 'replace_last' : 'append_before_outbox',
    text: liveText,
    narration: continues && !!last && last.narration === true,
    staleForNewTurn: false
  };
}
