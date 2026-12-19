export type ScreenVideoCodec = 'hevc' | 'avc';

export const SCREEN_VIDEO_MIN_DIMENSION: number = 16;
export const SCREEN_VIDEO_MAX_DIMENSION: number = 8192;

export const SCREEN_VIDEO_BUFFER_FLAG_NONE: number = 0;
export const SCREEN_VIDEO_BUFFER_FLAG_EOS: number = 1 << 0;
export const SCREEN_VIDEO_BUFFER_FLAG_SYNC_FRAME: number = 1 << 1;
export const SCREEN_VIDEO_BUFFER_FLAG_CODEC_DATA: number = 1 << 3;

export interface HardwareCodecCapabilities {
  hevc: boolean;
  avc: boolean;
  hevcName: string;
  avcName: string;
}

export interface ScreenVideoDecoderStats {
  active: boolean;
  codecName: string;
  mime: string;
  width: number;
  height: number;
  queuedInputBuffers: number;
  framesSubmitted: number;
  framesRendered: number;
  bytesSubmitted: number;
  droppedFrames: number;
  decodeErrors: number;
  eosCount: number;
  streamChanges: number;
  lastError: number;
}

export interface ScreenVideoSessionConfig {
  codec: ScreenVideoCodec;
  width: number;
  height: number;
  surfaceId: string;
}

export interface AnnexBNalUnit {
  offset: number;
  startCodeLength: number;
  nalHeaderOffset: number;
  length: number;
  nalType: number;
}

export function emptyHardwareCodecCapabilities(): HardwareCodecCapabilities {
  return {
    hevc: false,
    avc: false,
    hevcName: '',
    avcName: ''
  };
}

export function emptyDecoderStats(): ScreenVideoDecoderStats {
  return {
    active: false,
    codecName: '',
    mime: '',
    width: 0,
    height: 0,
    queuedInputBuffers: 0,
    framesSubmitted: 0,
    framesRendered: 0,
    bytesSubmitted: 0,
    droppedFrames: 0,
    decodeErrors: 0,
    eosCount: 0,
    streamChanges: 0,
    lastError: 0
  };
}

export function normalizeScreenVideoCodec(codec: string): ScreenVideoCodec | null {
  const normalized = (codec || '').trim().toLowerCase();
  if (normalized === 'hevc' || normalized === 'h265' || normalized === 'video/hevc') {
    return 'hevc';
  }
  if (normalized === 'avc' || normalized === 'h264' || normalized === 'video/avc') {
    return 'avc';
  }
  return null;
}

export function isValidDecoderDimensions(width: number, height: number): boolean {
  return Number.isInteger(width) &&
    Number.isInteger(height) &&
    width >= SCREEN_VIDEO_MIN_DIMENSION &&
    width <= SCREEN_VIDEO_MAX_DIMENSION &&
    height >= SCREEN_VIDEO_MIN_DIMENSION &&
    height <= SCREEN_VIDEO_MAX_DIMENSION;
}

const MAX_UINT64_STR = '18446744073709551615';

export function isValidSurfaceId(surfaceId: string): boolean {
  const trimmed = (surfaceId || '').trim();
  if (!/^[0-9]{1,20}$/.test(trimmed)) {
    return false;
  }
  if (/^0+$/.test(trimmed)) {
    return false;
  }
  const normalized = trimmed.replace(/^0+/, '');
  if (normalized.length > MAX_UINT64_STR.length) {
    return false;
  }
  if (normalized.length === MAX_UINT64_STR.length && normalized > MAX_UINT64_STR) {
    return false;
  }
  return true;
}

export function validateSessionConfig(config: ScreenVideoSessionConfig): void {
  if (!normalizeScreenVideoCodec(config.codec)) {
    throw new Error('screen_video_invalid_codec');
  }
  if (!isValidDecoderDimensions(config.width, config.height)) {
    throw new Error('screen_video_invalid_dimensions');
  }
  if (!isValidSurfaceId(config.surfaceId)) {
    throw new Error('screen_video_invalid_surface_id');
  }
}

function findStartCode(bytes: Uint8Array, fromIndex: number): { offset: number; length: number } | null {
  const limit = bytes.length - 3;
  for (let i = fromIndex; i <= limit; i++) {
    if (bytes[i] === 0 && bytes[i + 1] === 0) {
      if (bytes[i + 2] === 1) {
        return { offset: i, length: 3 };
      }
      if (i + 3 < bytes.length && bytes[i + 2] === 0 && bytes[i + 3] === 1) {
        return { offset: i, length: 4 };
      }
    }
  }
  return null;
}

export function parseAnnexBNalUnits(bytes: Uint8Array, codec: ScreenVideoCodec): AnnexBNalUnit[] {
  const units: AnnexBNalUnit[] = [];
  if (!bytes || bytes.length < 4) {
    return units;
  }
  let cursor = findStartCode(bytes, 0);
  while (cursor !== null) {
    const hdrOffset = cursor.offset + cursor.length;
    if (hdrOffset >= bytes.length) {
      break;
    }
    const next = findStartCode(bytes, hdrOffset);
    const endOffset = next !== null ? next.offset : bytes.length;
    const headerByte = bytes[hdrOffset];
    const nalType = codec === 'hevc' ? ((headerByte >> 1) & 0x3f) : (headerByte & 0x1f);
    units.push({
      offset: cursor.offset,
      startCodeLength: cursor.length,
      nalHeaderOffset: hdrOffset,
      length: endOffset - hdrOffset,
      nalType
    });
    cursor = next;
  }
  return units;
}

export function isAnnexBAccessUnitValid(bytes: Uint8Array, codec: ScreenVideoCodec): boolean {
  if (!bytes || bytes.length < 4) {
    return false;
  }
  const startsWith3Byte = bytes[0] === 0 && bytes[1] === 0 && bytes[2] === 1;
  const startsWith4Byte = bytes.length >= 5 && bytes[0] === 0 && bytes[1] === 0 && bytes[2] === 0 && bytes[3] === 1;
  if (!startsWith3Byte && !startsWith4Byte) {
    return false;
  }
  const units = parseAnnexBNalUnits(bytes, codec);
  return units.length > 0 && units[0].length > 0;
}

export function classifyAnnexBFlags(bytes: Uint8Array, codec: ScreenVideoCodec): number {
  const units = parseAnnexBNalUnits(bytes, codec);
  if (units.length === 0) {
    return SCREEN_VIDEO_BUFFER_FLAG_NONE;
  }
  let hasSync = false;
  let hasSlice = false;
  let hasConfig = false;
  for (let i = 0; i < units.length; i++) {
    const t = units[i].nalType;
    if (codec === 'hevc') {
      if (t >= 16 && t <= 21) {
        hasSync = true;
        hasSlice = true;
      } else if (t === 32 || t === 33 || t === 34) {
        hasConfig = true;
      } else if (t <= 31) {
        hasSlice = true;
      }
    } else {
      if (t === 5) {
        hasSync = true;
        hasSlice = true;
      } else if (t === 7 || t === 8) {
        hasConfig = true;
      } else if (t >= 1 && t <= 4) {
        hasSlice = true;
      }
    }
  }
  let flags = SCREEN_VIDEO_BUFFER_FLAG_NONE;
  if (hasSync) {
    flags |= SCREEN_VIDEO_BUFFER_FLAG_SYNC_FRAME;
  }
  if (hasConfig && !hasSlice) {
    flags |= SCREEN_VIDEO_BUFFER_FLAG_CODEC_DATA;
  }
  return flags;
}

export function isArrayBufferDetached(buffer: ArrayBuffer): boolean {
  try {
    buffer.slice(0, 0);
    return false;
  } catch (_) {
    return true;
  }
}

export function isValidFeedPayload(
  data: ArrayBuffer,
  ptsUs: number,
  flags: number = SCREEN_VIDEO_BUFFER_FLAG_NONE
): boolean {
  if (!(data instanceof ArrayBuffer) || isArrayBufferDetached(data)) {
    return false;
  }
  if (!Number.isFinite(ptsUs) || Math.floor(ptsUs) !== ptsUs || Math.abs(ptsUs) > 9007199254740991) {
    return false;
  }
  if (!Number.isInteger(flags) || flags < 0 || flags > 0x7fffffff) {
    return false;
  }
  const isEos = (flags & SCREEN_VIDEO_BUFFER_FLAG_EOS) !== 0;
  return isEos || data.byteLength > 0;
}

/**
 * Pure-TS fallback matching C++ `xorMaskInPlace` byte-for-byte.
 * Rejects mask keys whose length is not 4, detached buffers, and safely handles aliasing.
 */
export function xorMaskInPlaceFallback(
  buffer: ArrayBuffer,
  maskKey: Uint8Array,
  byteOffset: number = 0,
  byteLength?: number
): void {
  if (!(buffer instanceof ArrayBuffer) || isArrayBufferDetached(buffer)) {
    throw new TypeError('buffer must be a non-detached ArrayBuffer');
  }
  if (!(maskKey instanceof Uint8Array) || isArrayBufferDetached(maskKey.buffer as ArrayBuffer)) {
    throw new TypeError('maskKey must be a non-detached Uint8Array');
  }
  if (maskKey.length !== 4) {
    throw new RangeError('maskKey must be a 4-byte Uint8Array');
  }
  if (!Number.isInteger(byteOffset) || byteOffset < 0 || byteOffset > buffer.byteLength) {
    throw new RangeError('byteOffset out of range');
  }
  const len = byteLength === undefined ? (buffer.byteLength - byteOffset) : byteLength;
  if (!Number.isInteger(len) || len < 0 || byteOffset + len > buffer.byteLength) {
    throw new RangeError('byteLength out of range');
  }
  const k0 = maskKey[0];
  const k1 = maskKey[1];
  const k2 = maskKey[2];
  const k3 = maskKey[3];
  const view = new Uint8Array(buffer, byteOffset, len);
  let i = 0;
  const limit4 = len & ~3;
  while (i < limit4) {
    view[i] ^= k0;
    view[i + 1] ^= k1;
    view[i + 2] ^= k2;
    view[i + 3] ^= k3;
    i += 4;
  }
  if (i < len) {
    view[i] ^= k0;
    i++;
  }
  if (i < len) {
    view[i] ^= k1;
    i++;
  }
  if (i < len) {
    view[i] ^= k2;
  }
}
