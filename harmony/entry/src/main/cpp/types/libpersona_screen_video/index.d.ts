export interface HardwareCodecProbe {
  hevc: boolean;
  avc: boolean;
  hevcName: string;
  avcName: string;
}

export interface NativeDecoderStats {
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

export interface NativeScreenVideoBridge {
  probeHardwareCodecs(): HardwareCodecProbe;
  createDecoder(codec: string, width: number, height: number, surfaceId: string): number;
  feedAccessUnit(handle: number, data: ArrayBuffer, ptsUs: number, flags?: number): boolean;
  flushDecoder(handle: number): boolean;
  destroyDecoder(handle: number): boolean;
  getDecoderStats(handle: number): NativeDecoderStats;
  xorMaskInPlace(buffer: ArrayBuffer, maskKey: Uint8Array): void;
}

declare const bridge: NativeScreenVideoBridge;
export default bridge;
