import { NativeScreenVideo, ScreenVideoDecoderSession } from './NativeScreenVideo';
import {
  SCREEN_VIDEO_BUFFER_FLAG_CODEC_DATA,
  SCREEN_VIDEO_BUFFER_FLAG_NONE,
  SCREEN_VIDEO_BUFFER_FLAG_SYNC_FRAME,
  classifyAnnexBFlags,
  isAnnexBAccessUnitValid,
  normalizeScreenVideoCodec
} from '../core/ScreenVideoNativeContract';
import type { ScreenVideoCodec } from '../core/ScreenVideoNativeContract';
import {
  SCREEN_VIDEO_DECODER_FLAG_CODEC_CONFIG,
  SCREEN_VIDEO_DECODER_FLAG_KEYFRAME,
  avccSampleToAnnexB,
  registerScreenVideoDecoderFactory
} from '../core/ScreenVideoProtocol';
import type { ScreenVideoDecoderStats, ScreenVideoSurfaceDecoder } from '../core/ScreenVideoProtocol';

/**
 * Bridges Wave 32A's native `OH_VideoDecoder` NAPI module (`NativeScreenVideo`) to Wave 32B's
 * abstract `ScreenVideoSurfaceDecoder` interface consumed by `ScreenVideoLink`.
 */
export class NativeScreenVideoSurfaceDecoder implements ScreenVideoSurfaceDecoder {
  private session: ScreenVideoDecoderSession | undefined = undefined;
  private activeCodec: ScreenVideoCodec = 'hevc';
  private activeWidth: number = 0;
  private activeHeight: number = 0;
  private fedFrames: number = 0;
  private lastDecodeMs: number = 0;
  private totalDecodeMs: number = 0;

  isSupported(): boolean {
    if (!NativeScreenVideo.isNativeAvailable()) {
      return false;
    }
    const caps = NativeScreenVideo.probeHardwareCodecs();
    return caps.hevc || caps.avc;
  }

  openSurface(codec: string, w: number, h: number, surfaceId: string): boolean {
    this.close();
    const normalized = normalizeScreenVideoCodec(codec);
    if (!normalized || !NativeScreenVideo.isNativeAvailable()) {
      return false;
    }
    const caps = NativeScreenVideo.probeHardwareCodecs();
    if ((normalized === 'hevc' && !caps.hevc) || (normalized === 'avc' && !caps.avc)) {
      return false;
    }
    try {
      const session = NativeScreenVideo.createSession(normalized, w, h, surfaceId);
      if (!session.isOpen()) {
        return false;
      }
      this.session = session;
      this.activeCodec = normalized;
      this.activeWidth = w;
      this.activeHeight = h;
      this.fedFrames = 0;
      this.lastDecodeMs = 0;
      this.totalDecodeMs = 0;
      return true;
    } catch (_) {
      return false;
    }
  }

  feedFrame(bytes: Uint8Array, ptsMs: number, flags: number): boolean {
    if (!this.session || !this.session.isOpen() || !bytes || bytes.length === 0) {
      return false;
    }
    const converted = avccSampleToAnnexB(bytes, 4, true);
    const annexB = (converted.length > 0 && isAnnexBAccessUnitValid(converted, this.activeCodec))
      ? converted
      : bytes;
    if (!isAnnexBAccessUnitValid(annexB, this.activeCodec)) {
      return false;
    }
    let nativeFlags = classifyAnnexBFlags(annexB, this.activeCodec);
    if ((flags & SCREEN_VIDEO_DECODER_FLAG_CODEC_CONFIG) !== 0 && nativeFlags === SCREEN_VIDEO_BUFFER_FLAG_NONE) {
      nativeFlags = SCREEN_VIDEO_BUFFER_FLAG_CODEC_DATA;
    }
    if ((flags & SCREEN_VIDEO_DECODER_FLAG_KEYFRAME) !== 0 && (nativeFlags & SCREEN_VIDEO_BUFFER_FLAG_CODEC_DATA) === 0) {
      nativeFlags |= SCREEN_VIDEO_BUFFER_FLAG_SYNC_FRAME;
    }
    const buf = new ArrayBuffer(annexB.length);
    new Uint8Array(buf).set(annexB);
    const ptsUs = Number.isFinite(ptsMs) && ptsMs >= 0 ? Math.round(ptsMs * 1000) : 0;
    const started = Date.now();
    const ok = this.session.feedFrame(buf, ptsUs, nativeFlags);
    if (ok) {
      const elapsed = Math.max(0, Date.now() - started);
      this.lastDecodeMs = elapsed;
      this.totalDecodeMs += elapsed;
      this.fedFrames++;
    }
    return ok;
  }

  flush(): void {
    this.session?.flush();
  }

  close(): void {
    const current = this.session;
    this.session = undefined;
    current?.destroy();
  }

  stats(): ScreenVideoDecoderStats {
    const s = this.session ? this.session.stats() : undefined;
    return {
      decodedFrames: s ? (s.framesRendered > 0 ? s.framesRendered : s.framesSubmitted) : this.fedFrames,
      droppedFrames: s ? s.droppedFrames : 0,
      lastDecodeMs: this.lastDecodeMs,
      avgDecodeMs: this.fedFrames > 0 ? this.totalDecodeMs / this.fedFrames : 0,
      codec: s && s.codecName ? s.codecName : this.activeCodec,
      width: s && s.width > 0 ? s.width : this.activeWidth,
      height: s && s.height > 0 ? s.height : this.activeHeight,
      hardware: true,
      errorCode: s && s.lastError !== 0 ? String(s.lastError) : ''
    };
  }
}

/**
 * Registers the native `OH_VideoDecoder` factory as the default `ScreenVideoSurfaceDecoder`
 * when `libpersona_screen_video.so` is available (no-op fallback in host Node or unsupported runtimes).
 */
export function registerNativeScreenVideoDecoder(): void {
  registerScreenVideoDecoderFactory((): ScreenVideoSurfaceDecoder | undefined => {
    if (!NativeScreenVideo.isNativeAvailable()) {
      return undefined;
    }
    return new NativeScreenVideoSurfaceDecoder();
  });
}
