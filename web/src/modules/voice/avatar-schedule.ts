// Audio-clock video frame scheduler for the live talking-head avatar (docs/assistant/voice.md 5.13).
// Pure logic with no DOM or WebCodecs dependencies. Drops frames more than 100 ms late, holds early frames,
// runs an idle clock between replies, and closes every discarded/cleared frame immediately so no VideoFrame leaks.
import { AVATAR_IDLE_GENERATION, type AvatarMediaStamp } from "./avatar-wire";

/** Frames older than this behind the playout clock are dropped instead of shown late (100 ms). */
export const AVATAR_LATE_US = 100_000;
/** Smooth pacing lag behind the newest arriving frame while running on the idle clock (40 ms). */
export const AVATAR_IDLE_LAG_US = 40_000;
/** Jump the idle clock forward when frames arrive further ahead than this (250 ms). */
export const AVATAR_CATCH_UP_US = 250_000;
/** Longest a reply's arrived audio holds back the idle clock before playback starts (2 s). */
export const AVATAR_HOLD_AT_MOST_MS = 2_000;
/** Base time margin ahead of the playhead buffered video may span before oldest frames are evicted (1 s). */
export const AVATAR_QUEUE_MARGIN_US = 1_000_000;
/** Hard ceiling on buffered video time span even with extreme reported outputLatency (2.5 s). */
export const AVATAR_QUEUE_MAX_SPAN_US = 2_500_000;

/** Computes the allowed buffered video time span in microseconds for the current audio `outputLatency` (seconds). */
export function avatarQueueSpanUs(outputLatencyS = 0): number {
  const latUs = Number.isFinite(outputLatencyS) && outputLatencyS > 0 ? Math.round(outputLatencyS * 1_000_000) : 0;
  return Math.min(AVATAR_QUEUE_MAX_SPAN_US, AVATAR_QUEUE_MARGIN_US + latUs);
}

export interface ClosableFrame {
  close(): void;
}

export interface ScheduledFrame<P extends ClosableFrame> {
  stamp: AvatarMediaStamp;
  picture: P;
}

export type AvatarClockMode =
  | { kind: "voice"; stamp: AvatarMediaStamp }
  | { kind: "idle"; ptsUs: number }
  | { kind: "none" };

export interface AvatarScheduleDecision<P extends ClosableFrame> {
  show: ScheduledFrame<P> | null;
  dropped: number;
  clock: AvatarClockMode;
}

export class AvatarSchedule<P extends ClosableFrame> {
  private queue: ScheduledFrame<P>[] = [];
  private _cut = 0;
  private newestGen = 0;
  private awaiting: AvatarMediaStamp | null = null;
  private awaitingSinceMs = 0;
  private heardGen: number | null = null;
  private idle: { ptsUs: number; atMs: number } | null = null;
  private newestPtsUs: number | null = null;
  private lastPositionUs: number | null = null;
  private _shown: AvatarMediaStamp | null = null;

  /** Highest reply generation cut by `clear`: frames with `0 < gen <= cut` are dropped. */
  get cut(): number {
    return this._cut;
  }

  /** Number of decoded frames currently buffered in the queue. */
  get pendingCount(): number {
    return this.queue.length;
  }

  /** Stamp of the frame most recently selected for display. */
  get shown(): AvatarMediaStamp | null {
    return this._shown;
  }

  /**
   * Enqueues a decoded frame; returns false and closes `picture` immediately if its generation was cut.
   * Bounds the queue by time span (`outputLatency + margin`, not a fixed frame count), dropping and closing
   * the oldest frames first when buffered video runs further ahead than the allowed window.
   */
  add(stamp: AvatarMediaStamp, picture: P, outputLatencyS = 0): boolean {
    if (stamp.gen !== AVATAR_IDLE_GENERATION) {
      if (stamp.gen <= this._cut) {
        safeClose(picture);
        return false;
      }
      if (stamp.gen > this.newestGen) this.newestGen = stamp.gen;
    }
    const frame: ScheduledFrame<P> = { stamp, picture };
    const last = this.queue[this.queue.length - 1];
    if (last && last.stamp.ptsUs >= stamp.ptsUs) {
      const idx = this.queue.findIndex((f) => f.stamp.ptsUs >= stamp.ptsUs);
      if (idx < 0) {
        this.queue.push(frame);
      } else if (this.queue[idx]!.stamp.ptsUs === stamp.ptsUs) {
        safeClose(this.queue[idx]!.picture);
        this.queue[idx] = frame;
      } else {
        this.queue.splice(idx, 0, frame);
      }
    } else {
      this.queue.push(frame);
    }
    if (this.lastPositionUs !== null) {
      const tooLate = this.lastPositionUs - AVATAR_LATE_US;
      while (this.queue.length > 1 && this.queue[0]!.stamp.ptsUs < tooLate) {
        const dropped = this.queue.shift();
        if (dropped) safeClose(dropped.picture);
      }
    }
    const spanUs = avatarQueueSpanUs(outputLatencyS);
    const newest = this.queue[this.queue.length - 1]!.stamp.ptsUs;
    while (this.queue.length > 1 && newest - this.queue[0]!.stamp.ptsUs > spanUs) {
      const dropped = this.queue.shift();
      if (dropped) safeClose(dropped.picture);
    }
    this.newestPtsUs = this.newestPtsUs === null ? stamp.ptsUs : Math.max(this.newestPtsUs, stamp.ptsUs);
    return true;
  }

  /**
   * Notes that Opus audio for a reply arrived before entering playback: holds the idle clock just before
   * that reply's first `ptsUs` until the audio is heard (or up to `AVATAR_HOLD_AT_MOST_MS`).
   */
  voiceArrived(stamp: AvatarMediaStamp, nowMs: number): void {
    if (stamp.gen === AVATAR_IDLE_GENERATION || stamp.gen <= this._cut || stamp.gen === this.heardGen || this.awaiting !== null) {
      return;
    }
    if (stamp.gen > this.newestGen) this.newestGen = stamp.gen;
    this.awaiting = stamp;
    this.awaitingSinceMs = nowMs;
  }

  /**
   * Flushes queued frames from cut generations on `clear` and raises the cut watermark.
   * Idle frames (`gen === 0`) and frames from any newer generation (`gen > cut`) are preserved
   * so the avatar can return to idle or start the next reply cleanly without dragging from the cut clock.
   */
  clear(gen?: number): void {
    const target = gen ?? this.newestGen;
    if (target > this._cut) this._cut = target;
    const kept: ScheduledFrame<P>[] = [];
    for (const frame of this.queue) {
      if (frame.stamp.gen === AVATAR_IDLE_GENERATION || frame.stamp.gen > this._cut) {
        kept.push(frame);
      } else {
        safeClose(frame.picture);
      }
    }
    this.queue = kept;
    this.newestPtsUs = kept.length > 0 ? kept[kept.length - 1]!.stamp.ptsUs : null;
    this.lastPositionUs = null;
    this.idle = null;
    this.awaiting = null;
    this.heardGen = null;
  }

  /** Empties the queue and timeline clocks (socket close / visibility hidden); keeps the cut watermark. */
  reset(): void {
    for (const frame of this.queue) safeClose(frame.picture);
    this.queue = [];
    this.awaiting = null;
    this.idle = null;
    this.newestPtsUs = null;
    this.lastPositionUs = null;
    this._shown = null;
    this.heardGen = null;
  }

  /** Resets everything including generation watermarks for a brand-new call connection. */
  resetAll(): void {
    this.reset();
    this._cut = 0;
    this.newestGen = 0;
  }

  /**
   * Picks the frame due at `nowMs` given the current audio playout `voice` position (null when no avatar
   * audio is currently playing). Drops frames more than 100 ms late and holds early frames in the queue.
   * When `outputLatencyS > 0` (e.g. Bluetooth), keeps the idle clock aligned with that output delay so
   * DTX pauses do not jump ahead and discard queued frames still waiting for the speaker.
   */
  next(voice: AvatarMediaStamp | null, nowMs: number, outputLatencyS = 0): AvatarScheduleDecision<P> {
    let position: number;
    let clock: AvatarClockMode;

    if (voice && voice.gen > this._cut) {
      position = voice.ptsUs;
      clock = { kind: "voice", stamp: voice };
      this.heardGen = voice.gen;
      if (this.awaiting?.gen === voice.gen) this.awaiting = null;
      this.idle = { ptsUs: voice.ptsUs, atMs: nowMs };
    } else if (this.newestPtsUs !== null) {
      const latUs = Number.isFinite(outputLatencyS) && outputLatencyS > 0 ? Math.min(2_000_000, Math.round(outputLatencyS * 1_000_000)) : 0;
      const idleLagUs = AVATAR_IDLE_LAG_US + latUs;
      const catchUpUs = Math.max(AVATAR_CATCH_UP_US, avatarQueueSpanUs(outputLatencyS));
      const newest = this.newestPtsUs;
      let at = this.idle
        ? this.idle.ptsUs + Math.round((nowMs - this.idle.atMs) * 1000)
        : newest - idleLagUs;
      if (newest - at > catchUpUs) at = newest - idleLagUs;
      if (at - newest > AVATAR_LATE_US) at = newest;
      if (this.awaiting && nowMs - this.awaitingSinceMs > AVATAR_HOLD_AT_MOST_MS) {
        this.heardGen = this.awaiting.gen;
        this.awaiting = null;
      }
      if (this.awaiting) at = Math.min(at, this.awaiting.ptsUs - 1);
      this.idle = { ptsUs: at, atMs: nowMs };
      position = at;
      clock = { kind: "idle", ptsUs: at };
    } else {
      return { show: null, dropped: 0, clock: { kind: "none" } };
    }

    this.lastPositionUs = position;
    const tooLate = position - AVATAR_LATE_US;
    let dropped = 0;
    let pick: ScheduledFrame<P> | null = null;

    while (this.queue.length > 0 && this.queue[0]!.stamp.ptsUs <= position) {
      const first = this.queue.shift()!;
      if (first.stamp.ptsUs < tooLate) {
        safeClose(first.picture);
        dropped++;
        continue;
      }
      if (pick !== null) {
        safeClose(pick.picture);
        dropped++;
      }
      pick = first;
    }

    if (!pick) return { show: null, dropped, clock };
    this._shown = pick.stamp;
    return { show: pick, dropped, clock };
  }
}

function safeClose(frame: ClosableFrame): void {
  try {
    frame.close();
  } catch {
    // already closed
  }
}
