/**
 * Coalescing delta pacer for live streaming replies.
 * Commits the leading delta immediately after a pause, then coalesces subsequent bursts
 * within a 160ms window (~6.25 commits/sec max) without dropping trailing characters on flush.
 * Zero ArkUI dependencies so Node host tests can import directly.
 */

export const DELTA_PACER_WINDOW_MS: number = 160;

export interface DeltaPacerDecision {
  readonly kind: 'draw' | 'later' | 'kept';
  readonly text: string;
  readonly waitMs: number;
}

export class DeltaPacer {
  readonly windowMs: number;
  private pending: Map<string, string> = new Map<string, string>();
  private drawnAt: Map<string, number> = new Map<string, number>();

  constructor(windowMs: number = DELTA_PACER_WINDOW_MS) {
    this.windowMs = Number.isFinite(windowMs) && windowMs >= 0 ? windowMs : DELTA_PACER_WINDOW_MS;
  }

  /** Offer the latest cumulative delta text for `key` at `nowMs`. */
  offer(key: string, text: string, nowMs: number = Date.now()): DeltaPacerDecision {
    if (text === '') {
      this.pending.delete(key);
      this.drawnAt.set(key, nowMs);
      return { kind: 'draw', text: '', waitMs: 0 };
    }
    if (this.pending.has(key)) {
      this.pending.set(key, text);
      return { kind: 'kept', text: text, waitMs: 0 };
    }
    const last = this.drawnAt.get(key);
    const elapsed = last !== undefined ? nowMs - last : this.windowMs;
    if (this.windowMs === 0 || elapsed >= this.windowMs) {
      this.drawnAt.set(key, nowMs);
      return { kind: 'draw', text: text, waitMs: 0 };
    }
    this.pending.set(key, text);
    return { kind: 'later', text: text, waitMs: Math.max(1, this.windowMs - elapsed) };
  }

  /** Consume and return the coalesced text when the scheduled timer fires. */
  due(key: string, nowMs: number = Date.now()): string | undefined {
    const text = this.pending.get(key);
    if (text === undefined) return undefined;
    this.pending.delete(key);
    this.drawnAt.set(key, nowMs);
    return text;
  }

  /** Flush any buffered trailing characters immediately (e.g. on turn end / done / flush). */
  flush(key: string, nowMs: number = Date.now()): string | undefined {
    return this.due(key, nowMs);
  }

  /** Drop buffered text (e.g. after durable transcript lands or stream resets) so stale text cannot follow. */
  drop(key: string): void {
    this.pending.delete(key);
  }

  /** Inspect currently buffered text without consuming it. */
  pendingText(key: string): string | undefined {
    return this.pending.get(key);
  }

  /** Clear state for one key or all keys. */
  reset(key?: string): void {
    if (key !== undefined) {
      this.pending.delete(key);
      this.drawnAt.delete(key);
      return;
    }
    this.pending.clear();
    this.drawnAt.clear();
  }
}
