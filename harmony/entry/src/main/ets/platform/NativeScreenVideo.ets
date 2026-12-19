import nativeScreenVideo from 'libpersona_screen_video.so';
import type { NativeScreenVideoBridge } from 'libpersona_screen_video.so';
import {
  emptyDecoderStats,
  emptyHardwareCodecCapabilities,
  isArrayBufferDetached,
  isValidFeedPayload,
  normalizeScreenVideoCodec,
  validateSessionConfig,
  xorMaskInPlaceFallback
} from '../core/ScreenVideoNativeContract';
import type {
  HardwareCodecCapabilities,
  ScreenVideoCodec,
  ScreenVideoDecoderStats
} from '../core/ScreenVideoNativeContract';

let backendOverrideForTest: Partial<NativeScreenVideoBridge> | undefined = undefined;

export function setNativeScreenVideoBackendForTest(backend?: Partial<NativeScreenVideoBridge>): void {
  backendOverrideForTest = backend;
}

function resolveNativeBackend(): Partial<NativeScreenVideoBridge> | undefined {
  if (backendOverrideForTest) {
    return backendOverrideForTest;
  }
  try {
    if (nativeScreenVideo && typeof nativeScreenVideo === 'object') {
      return nativeScreenVideo;
    }
  } catch (_) {}
  return undefined;
}

export class ScreenVideoDecoderSession {
  private handleValue: number;
  private closed: boolean;
  private lastErrorValue: number;
  private readonly codecValue: ScreenVideoCodec;

  constructor(handle: number, codec: ScreenVideoCodec, initialError: number = 0) {
    this.handleValue = handle;
    this.codecValue = codec;
    this.closed = handle <= 0;
    this.lastErrorValue = initialError;
  }

  get handle(): number {
    return this.handleValue;
  }

  get codec(): ScreenVideoCodec {
    return this.codecValue;
  }

  isOpen(): boolean {
    return !this.closed && this.handleValue > 0;
  }

  feedFrame(data: ArrayBuffer, ptsUs: number, flags: number = 0): boolean {
    if (!this.isOpen() || !isValidFeedPayload(data, ptsUs, flags)) {
      return false;
    }
    const backend = resolveNativeBackend();
    if (!backend || typeof backend.feedAccessUnit !== 'function') {
      return false;
    }
    try {
      return backend.feedAccessUnit(this.handleValue, data, ptsUs, flags) === true;
    } catch (_) {
      return false;
    }
  }

  flush(): boolean {
    if (!this.isOpen()) {
      return false;
    }
    const backend = resolveNativeBackend();
    if (!backend || typeof backend.flushDecoder !== 'function') {
      return false;
    }
    try {
      return backend.flushDecoder(this.handleValue) === true;
    } catch (_) {
      return false;
    }
  }

  destroy(): boolean {
    if (this.closed || this.handleValue <= 0) {
      this.closed = true;
      return false;
    }
    const targetHandle = this.handleValue;
    this.closed = true;
    this.handleValue = 0;
    const backend = resolveNativeBackend();
    if (!backend || typeof backend.destroyDecoder !== 'function') {
      return false;
    }
    try {
      return backend.destroyDecoder(targetHandle) === true;
    } catch (_) {
      return false;
    }
  }

  stats(): ScreenVideoDecoderStats {
    if (!this.isOpen()) {
      const base = emptyDecoderStats();
      base.lastError = this.lastErrorValue;
      return base;
    }
    const backend = resolveNativeBackend();
    if (!backend || typeof backend.getDecoderStats !== 'function') {
      return emptyDecoderStats();
    }
    try {
      const raw = backend.getDecoderStats(this.handleValue);
      return {
        active: raw.active === true,
        codecName: typeof raw.codecName === 'string' ? raw.codecName : '',
        mime: typeof raw.mime === 'string' ? raw.mime : '',
        width: typeof raw.width === 'number' ? raw.width : 0,
        height: typeof raw.height === 'number' ? raw.height : 0,
        queuedInputBuffers: typeof raw.queuedInputBuffers === 'number' ? raw.queuedInputBuffers : 0,
        framesSubmitted: typeof raw.framesSubmitted === 'number' ? raw.framesSubmitted : 0,
        framesRendered: typeof raw.framesRendered === 'number' ? raw.framesRendered : 0,
        bytesSubmitted: typeof raw.bytesSubmitted === 'number' ? raw.bytesSubmitted : 0,
        droppedFrames: typeof raw.droppedFrames === 'number' ? raw.droppedFrames : 0,
        decodeErrors: typeof raw.decodeErrors === 'number' ? raw.decodeErrors : 0,
        eosCount: typeof raw.eosCount === 'number' ? raw.eosCount : 0,
        streamChanges: typeof raw.streamChanges === 'number' ? raw.streamChanges : 0,
        lastError: typeof raw.lastError === 'number' ? raw.lastError : 0
      };
    } catch (_) {
      return emptyDecoderStats();
    }
  }
}

export class NativeScreenVideo {
  static isNativeAvailable(): boolean {
    const backend = resolveNativeBackend();
    return !!backend &&
      typeof backend.probeHardwareCodecs === 'function' &&
      typeof backend.xorMaskInPlace === 'function';
  }

  static probeHardwareCodecs(): HardwareCodecCapabilities {
    const backend = resolveNativeBackend();
    if (!backend || typeof backend.probeHardwareCodecs !== 'function') {
      return emptyHardwareCodecCapabilities();
    }
    try {
      const raw = backend.probeHardwareCodecs();
      return {
        hevc: raw.hevc === true,
        avc: raw.avc === true,
        hevcName: typeof raw.hevcName === 'string' ? raw.hevcName : '',
        avcName: typeof raw.avcName === 'string' ? raw.avcName : ''
      };
    } catch (_) {
      return emptyHardwareCodecCapabilities();
    }
  }

  static createSession(
    codec: ScreenVideoCodec,
    width: number,
    height: number,
    surfaceId: string
  ): ScreenVideoDecoderSession {
    const normalizedCodec = normalizeScreenVideoCodec(codec);
    if (!normalizedCodec) {
      throw new Error('screen_video_invalid_codec');
    }
    validateSessionConfig({
      codec: normalizedCodec,
      width,
      height,
      surfaceId
    });
    const backend = resolveNativeBackend();
    if (!backend || typeof backend.createDecoder !== 'function') {
      return new ScreenVideoDecoderSession(0, normalizedCodec, -1);
    }
    try {
      const handle = backend.createDecoder(normalizedCodec, width, height, surfaceId.trim());
      if (typeof handle === 'number' && handle > 0) {
        return new ScreenVideoDecoderSession(handle, normalizedCodec, 0);
      }
      return new ScreenVideoDecoderSession(0, normalizedCodec, -1);
    } catch (_) {
      return new ScreenVideoDecoderSession(0, normalizedCodec, -1);
    }
  }

  static feedFrame(
    session: ScreenVideoDecoderSession,
    data: ArrayBuffer,
    ptsUs: number,
    flags: number = 0
  ): boolean {
    return session.feedFrame(data, ptsUs, flags);
  }

  static flush(session: ScreenVideoDecoderSession): boolean {
    return session.flush();
  }

  static destroy(session: ScreenVideoDecoderSession): boolean {
    return session.destroy();
  }

  static stats(session: ScreenVideoDecoderSession): ScreenVideoDecoderStats {
    return session.stats();
  }

  static fastXorMask(buffer: ArrayBuffer, maskKey: Uint8Array): void {
    if (!(maskKey instanceof Uint8Array) || isArrayBufferDetached(maskKey.buffer as ArrayBuffer)) {
      throw new TypeError('maskKey must be a non-detached Uint8Array');
    }
    if (maskKey.length !== 4) {
      throw new RangeError('maskKey must be a 4-byte Uint8Array');
    }
    if (!(buffer instanceof ArrayBuffer) || isArrayBufferDetached(buffer)) {
      throw new TypeError('buffer must be a non-detached ArrayBuffer');
    }
    const backend = resolveNativeBackend();
    if (backend && typeof backend.xorMaskInPlace === 'function') {
      try {
        backend.xorMaskInPlace(buffer, maskKey);
        return;
      } catch (_) {}
    }
    xorMaskInPlaceFallback(buffer, maskKey);
  }
}
