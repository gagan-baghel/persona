import {
  SCREEN_VIDEO_DECODER_FLAG_KEYFRAME,
  SCREEN_VIDEO_FRAME_FLAG_KEYFRAME,
  SCREEN_VIDEO_FRAME_FLAG_REFINEMENT,
  SCREEN_VIDEO_REPORT_FLAG_DECODING_ERROR,
  avccSampleToAnnexB,
  combineFormatAndSampleToAnnexB,
  computeScreenVideoBudget,
  createScreenVideoSurfaceDecoder,
  encodeKeyframeMessage,
  encodeReceiverReport,
  encodeStartMessage,
  encodeUpdateMessage,
  decodeScreenVideoMessage,
  mapScreenVideoCloseCode,
  mapScreenVideoPausedReason,
  screenVideoConnectPath,
  ScreenVideoParser,
  ScreenVideoWireError
} from '../core/ScreenVideoProtocol';
import type {
  ScreenVideoBudget,
  ScreenVideoDecodedMessage,
  ScreenVideoDecoderFactory,
  ScreenVideoDecoderStats,
  ScreenVideoFallbackKind,
  ScreenVideoFormatMessage,
  ScreenVideoFrameMessage,
  ScreenVideoHelloMessage,
  ScreenVideoSurfaceDecoder
} from '../core/ScreenVideoProtocol';

export interface ScreenVideoTransport {
  connect(
    onMessage: (message: string) => void,
    onState: (state: string, cause?: Error) => void,
    onBinary: (bytes: ArrayBuffer) => void
  ): Promise<void>;
  sendBinary(bytes: ArrayBuffer, replaceQueuedMotion?: boolean, category?: 'video_report'): boolean;
  close(): void;
  getCloseCode?(): number;
  getCloseReason?(): string;
}

export interface ScreenVideoReadyTarget {
  readonly machineId: string;
  readonly pairToken: string;
  readonly createTransport: (path: string) => ScreenVideoTransport;
}

export interface ScreenVideoWantTarget {
  readonly displayId?: number;
  readonly codecs: string[];
}

export function fallbackMessageKeyForKind(kind: ScreenVideoFallbackKind, detail: string = ''): string {
  if (detail === 'decoder') return 'screen_video_fallback_decoder';
  if (detail === 'silent') return 'screen_video_fallback_silent';
  switch (kind) {
    case 'locked':
      return 'screen_video_fallback_locked';
    case 'not_allowed':
      return 'screen_video_fallback_permission';
    case 'busy':
      return 'screen_video_fallback_busy';
    case 'unavailable':
      return 'screen_video_fallback_unavailable';
    case 'lost':
      return 'screen_video_fallback_lost';
    default:
      return '';
  }
}

const DEFAULT_OPENING_TIMEOUT_MS: number = 15000;
const DEFAULT_SILENCE_TIMEOUT_MS: number = 3000;
const DEFAULT_WATCHDOG_TICK_MS: number = 250;
const DEFAULT_BACKOFF_INITIAL_MS: number = 30000;
const DEFAULT_BACKOFF_MAX_MS: number = 300000;
const DEFAULT_STABLE_MS: number = 60000;
const DEFAULT_MAX_SIZE: number = 1920;

/**
 * Coordinates the hardware video channel alongside RFB (`apple/Modules/ScreenShare/ScreenVideoLink.swift`):
 * opens `/api/v1/machines/{mid}/screen/video/connect?pair=<hex>&refusals=close`, decodes HEVC/H.264
 * frames onto an XComponent surface via `ScreenVideoSurfaceDecoder`, holds RFB updates while video
 * renders, and falls back seamlessly to RFB on close/error/pause/silence.
 */
@ObservedV2
export class ScreenVideoLink {
  @Trace showing: boolean = false;
  @Trace connecting: boolean = false;
  @Trace fallback: ScreenVideoFallbackKind = 'none';
  @Trace fallbackMessageKey: string = '';
  @Trace codec: string = '';
  @Trace width: number = 0;
  @Trace height: number = 0;
  @Trace fps: number = 0;
  @Trace kbps: number = 0;
  @Trace encoder: string = '';
  @Trace encoderNote: string = '';
  @Trace retryAtMs: number = 0;
  @Trace decoderStats: ScreenVideoDecoderStats | undefined = undefined;

  onShowing: (on: boolean) => void = (_on: boolean): void => {};
  onFirstFrame: () => void = (): void => {};
  onFallbackChanged: (kind: ScreenVideoFallbackKind, key: string) => void = (): void => {};

  private decoderFactory: ScreenVideoDecoderFactory = (): ScreenVideoSurfaceDecoder | undefined => createScreenVideoSurfaceDecoder();
  private wantTarget: ScreenVideoWantTarget | undefined = undefined;
  private readyTarget: ScreenVideoReadyTarget | undefined = undefined;
  private heldReasons: Set<string> = new Set();
  private surfaceId: string = '';
  private budget: ScreenVideoBudget = computeScreenVideoBudget('wifi');
  private maxSize: number = DEFAULT_MAX_SIZE;
  private openingTimeoutMs: number = DEFAULT_OPENING_TIMEOUT_MS;
  private silenceTimeoutMs: number = DEFAULT_SILENCE_TIMEOUT_MS;
  private backoffInitialMs: number = DEFAULT_BACKOFF_INITIAL_MS;
  private backoffMaxMs: number = DEFAULT_BACKOFF_MAX_MS;
  private nextBackoffMs: number = DEFAULT_BACKOFF_INITIAL_MS;
  private stableMs: number = DEFAULT_STABLE_MS;

  private generation: number = 0;
  private transport: ScreenVideoTransport | undefined = undefined;
  private parser: ScreenVideoParser = new ScreenVideoParser();
  private decoder: ScreenVideoSurfaceDecoder | undefined = undefined;
  private decoderOpen: boolean = false;
  private decoderOpening: boolean = false;
  private pendingHello: ScreenVideoHelloMessage | undefined = undefined;
  private latestFormat: ScreenVideoFormatMessage | undefined = undefined;
  private needsFormatPrefix: boolean = false;
  private pendingFrameQueue: ScreenVideoFrameMessage[] = [];
  private heardAny: boolean = false;
  private silencePaused: boolean = false;
  private lastHeardAt: number = 0;
  private shownSinceMs: number = 0;
  private bytesInWindow: number = 0;
  private watchdogTimer: number = -1;
  private retryTimer: number = -1;
  private openingOpenedKey: string = '';

  constructor(
    decoderFactory?: ScreenVideoDecoderFactory,
    openingTimeoutMs: number = DEFAULT_OPENING_TIMEOUT_MS,
    silenceTimeoutMs: number = DEFAULT_SILENCE_TIMEOUT_MS,
    backoffInitialMs: number = DEFAULT_BACKOFF_INITIAL_MS,
    backoffMaxMs: number = DEFAULT_BACKOFF_MAX_MS,
    stableMs: number = DEFAULT_STABLE_MS
  ) {
    if (decoderFactory) this.decoderFactory = decoderFactory;
    this.openingTimeoutMs = openingTimeoutMs;
    this.silenceTimeoutMs = silenceTimeoutMs;
    this.backoffInitialMs = backoffInitialMs;
    this.backoffMaxMs = backoffMaxMs;
    this.nextBackoffMs = backoffInitialMs;
    this.stableMs = stableMs;
  }

  setDecoderFactory(factory: ScreenVideoDecoderFactory): void {
    this.decoderFactory = factory;
  }

  setMaxSize(maxSize: number): void {
    if (Number.isFinite(maxSize) && maxSize > 0) {
      this.maxSize = Math.max(1920, Math.round(maxSize));
    }
  }

  setSurfaceId(surfaceId: string): void {
    const clean = (surfaceId || '').trim();
    if (clean === this.surfaceId) return;
    this.surfaceId = clean;
    if (!clean) {
      this.stopStream();
      return;
    }
    if (this.pendingHello && this.decoder && !this.decoderOpen && !this.decoderOpening) {
      void this.ensureSurfaceOpened(this.generation, this.pendingHello);
    }
    this.reconsider();
  }

  getSurfaceId(): string {
    return this.surfaceId;
  }

  setBudget(next: ScreenVideoBudget): void {
    const changed = next.fps !== this.budget.fps || next.maxKbps !== this.budget.maxKbps;
    this.budget = next;
    if (changed && this.transport && this.heardAny) {
      this.sendWire(encodeUpdateMessage({ fps: next.fps, max_kbps: next.maxKbps }));
    }
  }

  want(target: ScreenVideoWantTarget | undefined): void {
    const same = (!target && !this.wantTarget) || (!!target && !!this.wantTarget &&
      target.displayId === this.wantTarget.displayId &&
      target.codecs.join(',') === this.wantTarget.codecs.join(','));
    if (same) return;
    this.wantTarget = target;
    if (!target) {
      this.setFallback('none', '');
      this.stopRetry();
      this.nextBackoffMs = this.backoffInitialMs;
    }
    this.reconsider();
  }

  rfb(target: ScreenVideoReadyTarget | undefined): void {
    const same = (!target && !this.readyTarget) || (!!target && !!this.readyTarget &&
      target.machineId === this.readyTarget.machineId &&
      target.pairToken === this.readyTarget.pairToken);
    if (same) return;
    this.readyTarget = target;
    this.stopRetry();
    this.reconsider();
  }

  hold(reason: string, on: boolean): void {
    const wasEmpty = this.heldReasons.size === 0;
    if (on) this.heldReasons.add(reason);
    else this.heldReasons.delete(reason);
    if (wasEmpty !== (this.heldReasons.size === 0)) {
      this.reconsider();
    }
  }

  requestKeyframe(): void {
    if (this.transport && this.heardAny) {
      this.sendWire(encodeKeyframeMessage());
    }
  }

  retryNow(): void {
    this.stopRetry();
    this.nextBackoffMs = this.backoffInitialMs;
    this.setFallback('none', '');
    this.reconsider();
  }

  stopByUser(): void {
    this.wantTarget = undefined;
    this.stopRetry();
    this.nextBackoffMs = this.backoffInitialMs;
    this.setFallback('none', '');
    this.stopStream();
  }

  close(): void {
    this.wantTarget = undefined;
    this.readyTarget = undefined;
    this.heldReasons.clear();
    this.stopRetry();
    this.nextBackoffMs = this.backoffInitialMs;
    this.setFallback('none', '');
    this.stopStream();
  }

  private reconsider(): void {
    const canOpen = !!this.wantTarget && !!this.readyTarget && this.heldReasons.size === 0 && this.retryTimer === -1;
    if (!canOpen) {
      this.stopStream();
      return;
    }
    const want = this.wantTarget!;
    const ready = this.readyTarget!;
    const key = ready.machineId + '|' + ready.pairToken + '|' + String(want.displayId ?? 'main') + '|' + want.codecs.join(',');
    if (this.transport && this.openingOpenedKey === key) return;
    this.stopStream();
    this.openStream(want, ready, key);
  }

  private openStream(want: ScreenVideoWantTarget, ready: ScreenVideoReadyTarget, key: string): void {
    const probeDecoder = this.decoderFactory();
    if (!probeDecoder || !probeDecoder.isSupported()) {
      this.setFallback('unavailable', fallbackMessageKeyForKind('unavailable'));
      return;
    }
    this.decoder = probeDecoder;
    this.decoderOpen = false;
    this.decoderOpening = false;
    this.pendingHello = undefined;
    this.latestFormat = undefined;
    this.needsFormatPrefix = false;
    this.pendingFrameQueue = [];

    const gen = ++this.generation;
    this.openingOpenedKey = key;
    this.connecting = true;
    this.heardAny = false;
    this.silencePaused = false;
    this.lastHeardAt = Date.now();
    this.bytesInWindow = 0;
    this.parser.reset();

    const path = screenVideoConnectPath(ready.machineId, ready.pairToken);
    const transport = ready.createTransport(path);
    this.transport = transport;
    this.startWatchdog(gen);

    transport.connect(
      (_text: string): void => {
        if (gen === this.generation) {
          this.handleFailure(gen, 'lost', 'closed', true);
        }
      },
      (state: string, cause?: Error): void => {
        if (gen !== this.generation) return;
        if (state === 'offline' || state === 'closed') {
          const closeCode = transport.getCloseCode ? transport.getCloseCode() : 0;
          const closeReason = transport.getCloseReason ? transport.getCloseReason() : '';
          const causeFields = cause as Object as Record<string, Object>;
          const causeStatus = cause && typeof causeFields['status'] === 'number' ? (causeFields['status'] as number) : 0;
          const code = closeCode > 0 ? closeCode : causeStatus;
          const reason = closeReason || (cause?.message || '');
          if (code > 0 || closeReason) {
            const mapped = mapScreenVideoCloseCode(code, reason);
            this.handleFailure(gen, mapped.fallback, '', mapped.retryable);
          } else {
            const msg = (cause?.message || '').toLowerCase();
            if (msg.includes('429') || msg.includes('busy')) {
              this.handleFailure(gen, 'busy', '', true);
            } else if (msg.includes('503') || msg.includes('video_unavailable')) {
              this.handleFailure(gen, 'unavailable', '', false);
            } else {
              this.handleFailure(gen, 'lost', '', true);
            }
          }
        }
      },
      (bytes: ArrayBuffer): void => {
        if (gen !== this.generation) return;
        this.handleBinary(gen, new Uint8Array(bytes));
      }
    ).then((): void => {
      if (gen !== this.generation || this.transport !== transport) return;
      this.connecting = false;
      this.lastHeardAt = Date.now();
      const startBytes = encodeStartMessage({
        display: want.displayId,
        max_size: this.maxSize,
        fps: this.budget.fps,
        max_kbps: this.budget.maxKbps,
        codecs: want.codecs.length > 0 ? want.codecs : ['hevc', 'h264']
      });
      if (!this.sendWire(startBytes)) {
        const closeCode = transport.getCloseCode ? transport.getCloseCode() : 0;
        const closeReason = transport.getCloseReason ? transport.getCloseReason() : '';
        if (closeCode > 0 || closeReason) {
          const mapped = mapScreenVideoCloseCode(closeCode, closeReason);
          this.handleFailure(gen, mapped.fallback, '', mapped.retryable);
        } else {
          this.handleFailure(gen, 'lost', '', true);
        }
      }
    }).catch((err: Error): void => {
      if (gen !== this.generation) return;
      const fields = err as Object as Record<string, Object>;
      const status = typeof fields['status'] === 'number' ? (fields['status'] as number) : 0;
      const closeCode = transport.getCloseCode ? transport.getCloseCode() : 0;
      const closeReason = transport.getCloseReason ? transport.getCloseReason() : '';
      const code = closeCode > 0 ? closeCode : status;
      const reason = closeReason || (err.message || '');
      if (code > 0 || closeReason) {
        const mapped = mapScreenVideoCloseCode(code, reason);
        this.handleFailure(gen, mapped.fallback, '', mapped.retryable);
      } else {
        this.handleFailure(gen, 'lost', '', true);
      }
    });
  }

  private handleBinary(gen: number, chunk: Uint8Array): void {
    if (gen !== this.generation || !chunk.length) return;
    this.bytesInWindow += chunk.length;
    try {
      const raws = this.parser.push(chunk);
      for (let i = 0; i < raws.length; i++) {
        if (gen !== this.generation) return;
        const decoded = decodeScreenVideoMessage(raws[i].type, raws[i].body);
        this.handleDecoded(gen, decoded);
      }
    } catch (err) {
      if (err instanceof ScreenVideoWireError) {
        this.handleFailure(gen, 'lost', 'decoder', true);
      } else {
        this.handleFailure(gen, 'lost', '', true);
      }
    }
  }

  private handleDecoded(gen: number, msg: ScreenVideoDecodedMessage): void {
    if (gen !== this.generation) return;
    switch (msg.kind) {
      case 'hello': {
        this.markHeard(false);
        if (this.decoderOpen || this.decoderOpening) {
          this.closeDecoder();
          this.decoder = this.decoderFactory();
        }
        if (!this.decoder || !this.decoder.isSupported()) {
          this.handleFailure(gen, 'unavailable', '', false);
          return;
        }
        this.pendingHello = msg.hello;
        this.codec = msg.hello.codec.toLowerCase() === 'h264' ? 'H.264' : 'HEVC';
        this.width = msg.hello.width;
        this.height = msg.hello.height;
        this.encoder = msg.hello.encoder || '';
        this.encoderNote = msg.hello.fallback || '';
        this.latestFormat = undefined;
        this.needsFormatPrefix = false;
        this.pendingFrameQueue = [];
        if (this.surfaceId) {
          void this.ensureSurfaceOpened(gen, msg.hello);
        }
        break;
      }
      case 'format': {
        this.markHeard(false);
        this.latestFormat = msg.format;
        this.needsFormatPrefix = true;
        break;
      }
      case 'frame': {
        this.markHeard(false);
        const bytesCount = this.bytesInWindow;
        this.bytesInWindow = 0;
        const frame = msg.frame;
        this.sendReport(frame, bytesCount, 0);
        if (this.decoderOpen) {
          this.decodeFrame(gen, frame);
        } else {
          // Hold only latest frames if surface is still opening asynchronously.
          if ((frame.flags & SCREEN_VIDEO_FRAME_FLAG_KEYFRAME) !== 0) {
            this.pendingFrameQueue = [frame];
          } else if (this.pendingFrameQueue.length > 0 && this.pendingFrameQueue.length < 30) {
            this.pendingFrameQueue.push(frame);
          }
          if (this.pendingHello && this.surfaceId && !this.decoderOpening) {
            void this.ensureSurfaceOpened(gen, this.pendingHello);
          }
        }
        break;
      }
      case 'heartbeat': {
        this.markHeard(false);
        break;
      }
      case 'paused': {
        this.markHeard(true);
        this.show(false);
        const kind = mapScreenVideoPausedReason(msg.paused.reason);
        this.setFallback(kind, fallbackMessageKeyForKind(kind));
        break;
      }
      case 'resumed': {
        this.markHeard(false);
        break;
      }
      case 'timing': {
        this.fps = msg.timing.fps;
        this.kbps = msg.timing.kbps;
        break;
      }
      case 'encoding': {
        this.width = msg.encoding.width;
        this.height = msg.encoding.height;
        this.fps = msg.encoding.fps;
        break;
      }
      default:
        // Unknown or phone->helper message types are cleanly skipped.
        break;
    }
  }

  private async ensureSurfaceOpened(gen: number, hello: ScreenVideoHelloMessage): Promise<void> {
    if (gen !== this.generation || !this.decoder || !this.surfaceId || this.decoderOpen || this.decoderOpening) return;
    this.decoderOpening = true;
    try {
      const ok = await Promise.resolve(this.decoder.openSurface(hello.codec, hello.width, hello.height, this.surfaceId));
      if (gen !== this.generation) return;
      this.decoderOpening = false;
      if (!ok) {
        this.handleFailure(gen, 'lost', 'decoder', true);
        return;
      }
      this.decoderOpen = true;
      const queued = this.pendingFrameQueue.slice();
      this.pendingFrameQueue = [];
      for (let i = 0; i < queued.length; i++) {
        if (gen !== this.generation || !this.decoderOpen) break;
        this.decodeFrame(gen, queued[i]);
      }
    } catch (_) {
      if (gen === this.generation) {
        this.decoderOpening = false;
        this.handleFailure(gen, 'lost', 'decoder', true);
      }
    }
  }

  private decodeFrame(gen: number, frame: ScreenVideoFrameMessage): void {
    if (gen !== this.generation || !this.decoder || !this.decoderOpen) return;
    const isKeyframe = (frame.flags & SCREEN_VIDEO_FRAME_FLAG_KEYFRAME) !== 0;
    const includeFormat = this.latestFormat !== undefined && (isKeyframe || this.needsFormatPrefix);
    const annexB = includeFormat
      ? combineFormatAndSampleToAnnexB(this.latestFormat!.parameterSets, frame.sample)
      : avccSampleToAnnexB(frame.sample, 4, true);
    if (includeFormat) this.needsFormatPrefix = false;

    const ptsMs = Math.floor(frame.captureMicros / 1000);
    let decoderFlags = 0;
    if (isKeyframe) decoderFlags |= SCREEN_VIDEO_DECODER_FLAG_KEYFRAME;
    if ((frame.flags & SCREEN_VIDEO_FRAME_FLAG_REFINEMENT) !== 0) decoderFlags |= 2;

    let fed = false;
    try {
      fed = this.decoder.feedFrame(annexB, ptsMs, decoderFlags);
    } catch (_) {
      fed = false;
    }
    if (!fed) {
      this.sendReport(frame, 0, SCREEN_VIDEO_REPORT_FLAG_DECODING_ERROR);
      this.handleFailure(gen, 'lost', 'decoder', true);
      return;
    }
    try {
      this.decoderStats = this.decoder.stats();
    } catch (_) { /* optional stats */ }
    if (!this.showing) {
      this.setFallback('none', '');
      this.show(true);
      this.onFirstFrame();
    }
  }

  private sendReport(frame: ScreenVideoFrameMessage, bytesSinceLast: number, flags: number): void {
    const arrivalMicros = Date.now() * 1000;
    this.sendWire(encodeReceiverReport({
      lastFrame: frame.number,
      captureMicros: frame.captureMicros,
      arrivalMicros,
      bytesSinceLast,
      flags
    }), true);
  }

  private sendWire(bytes: Uint8Array, replaceableReport: boolean = false): boolean {
    if (!this.transport) return false;
    const buf = new ArrayBuffer(bytes.length);
    new Uint8Array(buf).set(bytes);
    return replaceableReport ? this.transport.sendBinary(buf, true, 'video_report') : this.transport.sendBinary(buf);
  }

  private markHeard(paused: boolean): void {
    this.heardAny = true;
    this.silencePaused = paused;
    this.lastHeardAt = Date.now();
  }

  private startWatchdog(gen: number): void {
    this.stopWatchdog();
    this.watchdogTimer = setInterval((): void => {
      if (gen !== this.generation || this.silencePaused) return;
      const limit = this.heardAny ? this.silenceTimeoutMs : this.openingTimeoutMs;
      if (Date.now() - this.lastHeardAt > limit) {
        this.handleFailure(gen, 'lost', 'silent', true);
      }
    }, DEFAULT_WATCHDOG_TICK_MS);
  }

  private stopWatchdog(): void {
    if (this.watchdogTimer !== -1) {
      clearInterval(this.watchdogTimer);
      this.watchdogTimer = -1;
    }
  }

  private stopRetry(): void {
    if (this.retryTimer !== -1) {
      clearTimeout(this.retryTimer);
      this.retryTimer = -1;
    }
    this.retryAtMs = 0;
  }

  private stopStream(): void {
    this.generation++;
    this.connecting = false;
    this.openingOpenedKey = '';
    this.stopWatchdog();
    const t = this.transport;
    this.transport = undefined;
    try { t?.close(); } catch (_) {}
    this.closeDecoder();
    this.parser.reset();
    this.pendingHello = undefined;
    this.latestFormat = undefined;
    this.needsFormatPrefix = false;
    this.pendingFrameQueue = [];
    this.show(false);
  }

  private closeDecoder(): void {
    const d = this.decoder;
    this.decoder = undefined;
    this.decoderOpen = false;
    this.decoderOpening = false;
    this.decoderStats = undefined;
    if (d) {
      try { d.flush(); } catch (_) {}
      try { d.close(); } catch (_) {}
    }
    this.show(false);
  }

  private handleFailure(gen: number, kind: ScreenVideoFallbackKind, detail: string, retryable: boolean): void {
    if (gen !== this.generation) return;
    this.stopStream();
    if (!this.wantTarget || !this.readyTarget) return;
    const key = fallbackMessageKeyForKind(kind, detail);
    this.setFallback(kind, key);
    if (!retryable) return;
    const waitMs = this.nextBackoffMs;
    this.nextBackoffMs = Math.min(this.nextBackoffMs * 2, this.backoffMaxMs);
    this.retryAtMs = Date.now() + waitMs;
    this.retryTimer = setTimeout((): void => {
      this.retryTimer = -1;
      this.retryAtMs = 0;
      this.reconsider();
    }, waitMs);
  }

  private setFallback(kind: ScreenVideoFallbackKind, key: string): void {
    if (this.fallback === kind && this.fallbackMessageKey === key) return;
    this.fallback = kind;
    this.fallbackMessageKey = key;
    this.onFallbackChanged(kind, key);
  }

  private show(on: boolean): void {
    if (this.showing === on) return;
    this.showing = on;
    if (on) {
      this.shownSinceMs = Date.now();
    } else {
      if (this.shownSinceMs > 0 && Date.now() - this.shownSinceMs >= this.stableMs) {
        this.nextBackoffMs = this.backoffInitialMs;
      }
      this.shownSinceMs = 0;
      this.fps = 0;
      this.kbps = 0;
    }
    this.onShowing(on);
  }
}
