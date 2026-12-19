/**
 * Manages one held-mic dictation WebSocket session against the hub speech service (`#33330`).
 * Mirrors `apple/Persona/Voice/HubDictationSession.swift`: any refusal, error frame, disconnect,
 * or timeout marks the session `failed` so on-device recognition stays authoritative without blocking.
 */

import {
  HUB_DICTATION_CANCEL,
  HUB_DICTATION_FINAL_WAIT_MS,
  HUB_DICTATION_READY_WAIT_MS,
  HUB_DICTATION_START,
  HUB_DICTATION_STOP,
  HubDictationFrames,
  HubDictationTranscript,
  parseHubDictationEvent
} from './HubDictationWire';

export type HubDictationState = 'connecting' | 'live' | 'stopping' | 'finished' | 'failed';

export interface HubDictationSocket {
  connect(onText: (payload: string) => void, onClosed: () => void): Promise<void>;
  sendText(payload: string): boolean;
  sendBinary(payload: ArrayBuffer): boolean;
  close(): void;
}

export class HubDictationSession {
  private readonly socket: HubDictationSocket;
  private readonly changed: (() => void) | undefined;
  private readonly frames: HubDictationFrames = new HubDictationFrames();
  private readonly transcript: HubDictationTranscript = new HubDictationTranscript();
  private stateVal: HubDictationState = 'connecting';
  private failureReason: string = '';
  private opened: boolean = false;
  private socketConnected: boolean = false;
  private closed: boolean = false;
  private readyTimer: number = -1;
  private finalTimer: number = -1;
  private waiters: Array<() => void> = [];

  constructor(socket: HubDictationSocket, changed?: () => void) {
    this.socket = socket;
    this.changed = changed;
  }

  state(): HubDictationState {
    return this.stateVal;
  }

  isWorking(): boolean {
    return this.stateVal === 'connecting' || this.stateVal === 'live' || this.stateVal === 'stopping';
  }

  isFinished(): boolean {
    return this.stateVal === 'finished';
  }

  text(): string {
    return this.transcript.text();
  }

  committedText(): string {
    return this.transcript.committed();
  }

  failure(): string {
    return this.failureReason;
  }

  sentBytes(): number {
    return this.frames.sentBytes();
  }

  open(readyWaitMs: number = HUB_DICTATION_READY_WAIT_MS): void {
    if (this.opened || !this.isWorking()) return;
    this.opened = true;
    this.clearReadyTimer();
    this.readyTimer = setTimeout((): void => {
      this.readyTimer = -1;
      if (this.stateVal === 'connecting') {
        this.fail('timeout');
      }
    }, readyWaitMs);
    this.socket.connect(
      (raw: string): void => this.handleText(raw),
      (): void => this.fail('closed')
    ).then((): void => {
      if (this.stateVal !== 'connecting') {
        try { this.socket.close(); } catch (_) {}
        return;
      }
      this.socketConnected = true;
      if (!this.socket.sendText(HUB_DICTATION_START)) {
        this.fail('closed');
      }
    }).catch((): void => {
      this.fail('closed');
    });
  }

  pushAudio(pcm: Uint8Array): void {
    if (this.closed || !this.isWorking() || this.stateVal === 'stopping') return;
    const readyFrames = this.frames.take(pcm);
    for (let i = 0; i < readyFrames.length; i += 1) {
      if (!this.sendFrame(readyFrames[i])) return;
    }
  }

  stop(waitMs: number = HUB_DICTATION_FINAL_WAIT_MS): Promise<boolean> {
    if (this.stateVal === 'finished') return Promise.resolve(true);
    if (this.stateVal === 'failed') return Promise.resolve(false);
    if (this.stateVal === 'connecting') {
      if (this.socketConnected) {
        try { this.socket.sendText(HUB_DICTATION_CANCEL); } catch (_) {}
      }
      this.fail('stopped_before_ready');
      return Promise.resolve(false);
    }
    if (this.stateVal === 'live') {
      this.closed = true;
      const tailFrames = this.frames.drain();
      for (let i = 0; i < tailFrames.length; i += 1) {
        if (!this.sendFrame(tailFrames[i])) return Promise.resolve(false);
      }
      this.stateVal = 'stopping';
      if (!this.socket.sendText(HUB_DICTATION_STOP)) {
        this.fail('closed');
        return Promise.resolve(false);
      }
      this.clearFinalTimer();
      this.finalTimer = setTimeout((): void => {
        this.finalTimer = -1;
        if (this.stateVal === 'stopping') {
          this.fail('timeout');
        }
      }, waitMs);
    }
    return new Promise<boolean>((resolve: (finished: boolean) => void): void => {
      if (this.stateVal !== 'stopping') {
        resolve(this.stateVal === 'finished');
        return;
      }
      this.waiters.push((): void => {
        resolve(this.stateVal === 'finished');
      });
    });
  }

  cancel(): void {
    if (!this.isWorking()) return;
    if (this.socketConnected) {
      try { this.socket.sendText(HUB_DICTATION_CANCEL); } catch (_) {}
    }
    this.fail('cancelled');
  }

  private handleText(raw: string): void {
    if (!this.isWorking()) return;
    const ev = parseHubDictationEvent(raw);
    if (ev.kind === 'ready') {
      if (this.stateVal !== 'connecting') return;
      this.clearReadyTimer();
      this.stateVal = 'live';
      const backlog = this.frames.open();
      for (let i = 0; i < backlog.length; i += 1) {
        if (!this.sendFrame(backlog[i])) return;
      }
      this.notifyChanged();
      return;
    }
    if (ev.kind === 'interim' || ev.kind === 'sentence') {
      if (this.transcript.take(ev)) {
        this.notifyChanged();
      }
      return;
    }
    if (ev.kind === 'done') {
      if (this.stateVal === 'stopping') {
        this.end('finished');
      } else {
        this.transcript.reset();
        this.fail('unexpected_done');
      }
      return;
    }
    if (ev.kind === 'error') {
      this.fail(ev.code);
    }
  }

  private sendFrame(frame: Uint8Array): boolean {
    const buf = frame.buffer.slice(frame.byteOffset, frame.byteOffset + frame.byteLength) as ArrayBuffer;
    let ok = false;
    try {
      ok = this.socket.sendBinary(buf);
    } catch (_) {
      ok = false;
    }
    if (!ok) {
      this.fail('closed');
      return false;
    }
    return true;
  }

  private fail(reason: string): void {
    if (!this.isWorking()) return;
    this.failureReason = reason;
    this.end('failed');
  }

  private end(finalState: HubDictationState): void {
    this.clearReadyTimer();
    this.clearFinalTimer();
    this.closed = true;
    this.stateVal = finalState;
    this.frames.clear();
    try { this.socket.close(); } catch (_) {}
    const pending = this.waiters;
    this.waiters = [];
    for (let i = 0; i < pending.length; i += 1) {
      pending[i]();
    }
    this.notifyChanged();
  }

  private clearReadyTimer(): void {
    if (this.readyTimer !== -1) {
      clearTimeout(this.readyTimer);
      this.readyTimer = -1;
    }
  }

  private clearFinalTimer(): void {
    if (this.finalTimer !== -1) {
      clearTimeout(this.finalTimer);
      this.finalTimer = -1;
    }
  }

  private notifyChanged(): void {
    const cb = this.changed;
    if (cb) cb();
  }
}
