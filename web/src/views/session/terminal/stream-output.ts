import { AWAIT_FULL_MS, FrameOrder, decodeBase64, type TerminalFrame } from "../../../lib/terminal";

type Cursor = { epoch: string; seq: number };
type StreamWrite = Omit<TerminalFrame, "data"> & { bytes: Uint8Array };
type ScreenWrite = { bytes: Uint8Array; cols: number; rows: number; full: true };
type Write = StreamWrite | ScreenWrite;

const MAX_WAITING_BYTES = 4 << 20;
const MAX_WAITING_FRAMES = 4096;
const REPLAY_TIMEOUT_MS = 1500;
let nextReplayId = 0;

// Public xterm.reset() resets the grid and modes, but the input parser and UTF-8 decoder can still hold a fragment.
// CAN aborts either fragment at an authoritative snapshot boundary. Contiguous delta bytes go through unchanged.
function cancelPartialInput(bytes: Uint8Array): Uint8Array {
  const snapshot = new Uint8Array(bytes.length + 1);
  snapshot[0] = 0x18;
  snapshot.set(bytes, 1);
  return snapshot;
}

/** Just one xterm write is in flight. A reset or resize for the next write waits for xterm to parse the previous one. */
class TerminalWrites {
  private waiting: Write[] = [];
  private waitingBytes = 0;
  private active = false;
  paused = false;
  parsed: Cursor | null = null;

  constructor(private readonly write: (item: Write, parsed: () => void) => void, private readonly onSpace: (changedEpoch: boolean) => void) {}

  retain(item: Write): boolean {
    if (item.full) this.clear(); // a snapshot supersedes any writes that have not started
    const bytes = item.bytes.length;
    if (this.waiting.length && (this.waitingBytes + bytes > MAX_WAITING_BYTES || this.waiting.length >= MAX_WAITING_FRAMES)) return false;
    this.waiting.push(item);
    this.waitingBytes += bytes;
    return true;
  }

  clear() {
    this.waiting = [];
    this.waitingBytes = 0;
  }

  pump() {
    if (this.active || this.paused) return;
    const item = this.waiting.shift();
    if (!item) return;
    this.waitingBytes -= item.bytes.length;
    this.active = true;
    const write = item.full ? { ...item, bytes: cancelPartialInput(item.bytes) } : item;
    this.write(write, () => {
      const previousEpoch = this.parsed?.epoch;
      this.parsed = "epoch" in item ? { epoch: item.epoch, seq: item.seq } : null;
      this.active = false;
      this.onSpace(previousEpoch !== this.parsed?.epoch);
      this.pump();
    });
  }
}

export type ReplayRequest = { epoch: string; after_seq: number; request_id: string };
type Replay = { id: string; cursor: Cursor; timer: ReturnType<typeof setTimeout> };

interface OutputOptions {
  write: (item: Write, parsed: () => void) => void;
  confirmEpoch: () => void;
  stopLocal: () => void;
  dropLocal: () => void;
  sentReplay: (request: ReplayRequest) => boolean;
  resubscribe: (watchGone: boolean) => void;
}

function decode(frame: TerminalFrame): StreamWrite | null {
  const bytes = decodeBase64(frame.data);
  if (!bytes) return null;
  const { epoch, seq, full, cols, rows } = frame;
  return { epoch, seq, full, cols, rows, bytes };
}

function sequence(seq: unknown): seq is number {
  return typeof seq === "number" && Number.isSafeInteger(seq) && seq > 0;
}

/** Validate the complete replay before a full snapshot can reset the terminal. */
function replayFrames(msg: Record<string, unknown>, cursor: Cursor): StreamWrite[] | null {
  const { status, epoch, frames, end_seq } = msg;
  if (typeof epoch !== "string" || !epoch || !sequence(end_seq) || !Array.isArray(frames)) return null;
  if (status === "caught_up") {
    if (epoch !== cursor.epoch || end_seq !== cursor.seq + frames.length) return null;
  } else if (status !== "full_rebuild" || frames[0]?.full !== true) return null;
  const first = end_seq - frames.length + 1;
  const result: StreamWrite[] = [];
  for (const [index, frame] of frames.entries()) {
    if (!frame || !sequence(frame.seq) || frame.seq !== first + index || typeof frame.full !== "boolean"
      || !Number.isSafeInteger(frame.cols) || frame.cols < 0 || !Number.isSafeInteger(frame.rows) || frame.rows < 0
      || typeof frame.data !== "string") return null;
    const write = decode({ epoch, seq: frame.seq, full: frame.full, cols: frame.cols, rows: frame.rows, data: frame.data });
    if (!write) return null;
    result.push(write);
  }
  return result;
}

/** Merge before FrameOrder. Received may be ahead of a gap; only retained can be advertised as a resume cursor. */
export class TerminalStreamOutput {
  private readonly writes: TerminalWrites;
  private order = new FrameOrder();
  private pendingHub = new Map<number, StreamWrite>();
  private pendingBytes = 0;
  private replay: Replay | null = null;
  private received = 0;
  private backlogged = false;
  private waitingSince: number | null = null;
  private recovering = false;
  private needsSnapshot = false;
  generation = 0;
  hubEpoch: string | null = null;

  constructor(private readonly options: OutputOptions) {
    this.writes = new TerminalWrites(options.write, this.onSpace);
  }

  get retained(): Cursor | null {
    return this.order.epoch === null ? null : { epoch: this.order.epoch, seq: this.order.seq };
  }

  get parsed(): Cursor | null { return this.writes.parsed; }

  get localEpoch(): string | null {
    return !this.backlogged && this.parsed?.epoch === this.hubEpoch ? this.hubEpoch : null;
  }

  /** Stop this generation on close or resubscribe. Accepted output can still be parsed and resumed. */
  stop() {
    this.generation++;
    this.hubEpoch = null;
    this.received = this.order.seq;
    this.clearPending();
    this.cancelReplay();
    this.options.stopLocal();
  }

  subscribe(continuing: boolean, recovering = false): Cursor | null {
    this.stop();
    const cursor = continuing && !this.needsSnapshot ? this.retained : null;
    this.needsSnapshot = false;
    this.waitingSince = cursor ? null : Date.now();
    this.recovering = recovering;
    return cursor;
  }

  /** Request the next watch fresh while still deduplicating against the bytes kept for the visible screen. */
  watchEnded() {
    this.stop();
    this.needsSnapshot = true;
  }

  /** Polling can overwrite the screen. A later stream needs a new baseline. */
  reset() {
    this.stop();
    this.order = new FrameOrder();
    this.received = 0;
    this.backlogged = false;
    this.recovering = false;
    this.needsSnapshot = false;
    this.writes.clear();
  }

  dispose() {
    this.reset();
    this.writes.paused = true;
  }

  pause() { this.writes.paused = true; }

  resume() {
    this.writes.paused = false;
    this.writes.pump();
  }

  screen(bytes: string, cols: number, rows: number) {
    this.writes.retain({ bytes: new TextEncoder().encode(bytes), cols, rows, full: true });
    this.writes.pump();
  }

  /** A valid Hub frame also acknowledges a fresh subscription, even when its bytes were already retained. */
  hub(frame: TerminalFrame): boolean {
    if (!frame.epoch || !sequence(frame.seq) || this.order.hasRetiredEpoch(frame.epoch)) return false;
    const generation = this.generation;
    const sameEpoch = frame.epoch === this.order.epoch;
    const waiting = this.waitingSince !== null && Date.now() - this.waitingSince < AWAIT_FULL_MS;
    if (!sameEpoch && !frame.full) {
      if (!waiting) this.options.resubscribe(false);
      return false;
    }
    if (sameEpoch && frame.seq <= this.order.seq) {
      if (this.recovering) return false; // an overlapping snapshot has not filled the hole yet
      this.confirm(frame.epoch);
      return true;
    }
    const follows = frame.full || frame.seq === this.order.seq + 1;
    if (this.recovering && !follows && waiting) return false; // wait for the fresh subscription's baseline
    const write = decode(frame);
    if (!write) return false;
    if (!sameEpoch) {
      this.clearPending();
      this.cancelReplay();
      this.received = 0;
      this.backlogged = false;
    }
    this.received = Math.max(this.received, frame.seq);
    if (follows) {
      if (!this.retain(write)) this.options.dropLocal();
      this.flushPending();
    } else if (!this.pendingHub.has(frame.seq) && this.pendingHub.size < MAX_WAITING_FRAMES
      && this.pendingBytes + write.bytes.length <= MAX_WAITING_BYTES) {
      this.pendingHub.set(frame.seq, write);
      this.pendingBytes += write.bytes.length;
    }
    if (!this.recovering || this.order.seq >= frame.seq) this.confirm(frame.epoch);
    this.recover();
    this.writes.pump();
    return this.generation === generation && !this.recovering;
  }

  /** Only the bound generation and an epoch already seen on the Hub may contribute local bytes. */
  local(frame: TerminalFrame, generation: number): boolean {
    if (generation !== this.generation || frame.epoch !== this.hubEpoch || !sequence(frame.seq)) return false;
    if (frame.seq <= this.order.seq) return true;
    this.received = Math.max(this.received, frame.seq);
    if (frame.seq !== this.order.seq + 1) return false;
    const write = decode(frame);
    if (!write || !this.retain(write)) return false;
    this.flushPending();
    this.writes.pump();
    return true;
  }

  /** EOF, loss of eligibility or invalid local output only closes the local path. */
  localDropped = () => { this.recover(); };

  onReplay(msg: Record<string, unknown>) {
    const replay = this.replay;
    if (!replay || msg.request_id !== replay.id) return;
    this.cancelReplay();
    if (msg.status === "watch_gone" && msg.epoch === undefined && msg.end_seq === 0 && Array.isArray(msg.frames) && !msg.frames.length) {
      this.options.resubscribe(true);
      return;
    }
    const frames = replayFrames(msg, replay.cursor);
    if (!frames) {
      if (this.received > this.order.seq) this.options.resubscribe(false);
      return;
    }
    const epoch = msg.epoch as string;
    if (this.order.hasRetiredEpoch(epoch)) return;
    if (epoch !== this.order.epoch) {
      this.clearPending();
      this.received = 0;
      this.backlogged = false;
    }
    this.received = Math.max(this.received, msg.end_seq as number);
    for (const frame of frames) {
      // Earlier snapshots can overlap already-retained local output, including a full frame in the same epoch.
      if (frame.epoch === this.order.epoch && frame.seq <= this.order.seq) continue;
      if (!this.retain(frame)) {
        this.options.dropLocal();
        break;
      }
    }
    this.confirm(epoch);
    this.flushPending();
    this.writes.pump();
  }

  private confirm(epoch: string) {
    if (epoch !== this.hubEpoch) {
      if (this.hubEpoch) this.options.stopLocal();
      this.hubEpoch = epoch;
      this.options.confirmEpoch();
    }
    this.waitingSince = null;
    this.recovering = false;
  }

  private retain(frame: StreamWrite): boolean {
    if (!this.writes.retain(frame)) {
      this.backlogged = true;
      return false;
    }
    this.order.accept(frame, Date.now());
    if (frame.full) this.backlogged = false;
    return true;
  }

  private flushPending() {
    for (const [seq, frame] of this.pendingHub) {
      if (seq > this.order.seq) continue;
      this.pendingHub.delete(seq);
      this.pendingBytes -= frame.bytes.length;
    }
    for (let frame = this.pendingHub.get(this.order.seq + 1); frame; frame = this.pendingHub.get(this.order.seq + 1)) {
      if (!this.retain(frame)) break;
      this.pendingHub.delete(frame.seq);
      this.pendingBytes -= frame.bytes.length;
    }
  }

  private clearPending() {
    this.pendingHub.clear();
    this.pendingBytes = 0;
  }

  private onSpace = (changedEpoch: boolean) => {
    if (changedEpoch) this.options.confirmEpoch();
    if (!this.backlogged || this.writes.paused) return;
    this.backlogged = false;
    this.flushPending();
    this.recover();
  };

  private recover() {
    const cursor = this.retained;
    if (this.recovering && this.waitingSince !== null && Date.now() - this.waitingSince >= AWAIT_FULL_MS
      && !this.backlogged && this.received > this.order.seq) {
      this.options.resubscribe(false);
      return;
    }
    if (this.replay || this.backlogged || !cursor || this.hubEpoch !== cursor.epoch || this.received <= cursor.seq) return;
    const id = `web-terminal-${++nextReplayId}`;
    const timer = setTimeout(() => {
      this.cancelReplay();
      if (this.received > this.order.seq) this.options.resubscribe(false);
    }, REPLAY_TIMEOUT_MS);
    this.replay = { id, cursor, timer };
    if (!this.options.sentReplay({ epoch: cursor.epoch, after_seq: cursor.seq, request_id: id })) {
      this.cancelReplay();
      this.options.resubscribe(false);
    }
  }

  private cancelReplay() {
    if (this.replay) clearTimeout(this.replay.timer);
    this.replay = null;
  }
}
