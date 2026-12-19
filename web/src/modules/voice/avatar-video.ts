// WebCodecs H.264 Annex-B video decoder for the voice avatar's `/avatar/ws` stream (docs/assistant/voice.md 5.13).
// Decodes every access unit in a run in order (including frames that the scheduler later hides by generation,
// since subsequent P-frames depend on them) and closes decoded VideoFrames whenever discarded or shut down.
import { h264AnnexBCodecFromSPS, type AvatarMediaStamp, type AvatarVideoUnit } from "./avatar-wire";

const DEFAULT_H264_CODEC = "avc1.42E01F";
const MAX_PENDING_VIDEO = 64;

/** Decoded video frame surface (browser VideoFrame or lightweight test fake). */
export interface AvatarPicture {
  readonly displayWidth: number;
  readonly displayHeight: number;
  readonly timestamp?: number;
  close(): void;
}

/** Subset of WebCodecs VideoDecoder used here (browser VideoDecoder or a test fake). */
export interface VideoDecoderLike {
  readonly state: string;
  readonly decodeQueueSize: number;
  configure(config: VideoDecoderConfig): void;
  decode(chunk: { type: "key" | "delta"; timestamp: number; data: Uint8Array<ArrayBuffer> }): void;
  close(): void;
}

export type VideoDecoderMaker = (
  output: (frame: AvatarPicture) => void,
  error: (err: unknown) => void,
) => VideoDecoderLike;

/** Interface consumed by VoiceAvatarController so tests can plug in a fake decoder. */
export interface AvatarVideoDecoding {
  decode(unit: AvatarVideoUnit): void;
  close(): void;
}

export const webCodecsVideoDecoder: VideoDecoderMaker = (output, error) => {
  const d = new VideoDecoder({ output: (frame) => output(frame), error: (e) => error(e) });
  return {
    get state() {
      return d.state;
    },
    get decodeQueueSize() {
      return d.decodeQueueSize;
    },
    configure: (c) => d.configure(c),
    decode: (c) => d.decode(new EncodedVideoChunk(c)),
    close: () => d.close(),
  };
};

export class AvatarVideoDecoder implements AvatarVideoDecoding {
  private decoder: VideoDecoderLike | null = null;
  private configured = false;
  private closed = false;
  private lastSpsKey: string | null = null;
  private epoch = 0;
  private pending: { stamp: AvatarMediaStamp; epoch: number }[] = [];
  private failures = 0;

  constructor(
    private readonly onFrame: (stamp: AvatarMediaStamp, picture: AvatarPicture) => void,
    private readonly makeDecoder: VideoDecoderMaker = webCodecsVideoDecoder,
    private readonly log: (line: string) => void = (line) => console.debug(line),
  ) {}

  decode(unit: AvatarVideoUnit): void {
    if (this.closed || unit.data.byteLength === 0) return;

    if (!this.configured) {
      if (!unit.key) return; // wait for first IDR keyframe carrying SPS/PPS
      if (!this.configureFromKeyframe(unit.data)) return;
    } else if (unit.key) {
      const sps = h264AnnexBCodecFromSPS(unit.data);
      if (sps && sps.spsKey !== this.lastSpsKey) {
        if (!this.configureFromKeyframe(unit.data)) return;
      }
    }

    if (!this.decoder || this.decoder.state === "closed") {
      this.configured = false;
      return;
    }

    const entry = { stamp: unit.stamp, epoch: this.epoch };
    this.pending.push(entry);
    if (this.pending.length > MAX_PENDING_VIDEO) this.pending.shift();
    try {
      this.decoder.decode({
        type: unit.key ? "key" : "delta",
        timestamp: unit.stamp.ptsUs,
        data: unit.data,
      });
    } catch {
      this.pending.pop();
      this.recoverFromError();
    }
  }

  close(): void {
    if (this.closed) return;
    this.closed = true;
    this.epoch++;
    this.pending = [];
    this.configured = false;
    this.lastSpsKey = null;
    this.closeUnderlying();
  }

  private configureFromKeyframe(au: Uint8Array): boolean {
    const sps = h264AnnexBCodecFromSPS(au);
    const codec = sps?.codec ?? DEFAULT_H264_CODEC;
    if (this.decoder && this.decoder.state === "closed") {
      this.decoder = null;
    }
    if (!this.decoder) {
      const dec = this.makeDecoder(
        (frame) => this.handleOutput(dec, frame),
        () => this.handleError(dec),
      );
      this.decoder = dec;
    }
    try {
      // No `description`: tells WebCodecs VideoDecoder that chunks are Annex-B H.264 access units.
      this.decoder.configure({
        codec,
        hardwareAcceleration: "no-preference",
        optimizeForLatency: true,
      });
      this.configured = true;
      this.lastSpsKey = sps?.spsKey ?? null;
      return true;
    } catch {
      this.recoverFromError();
      return false;
    }
  }

  private handleOutput(from: VideoDecoderLike, frame: AvatarPicture): void {
    if (this.closed || from !== this.decoder) {
      safeClose(frame);
      return;
    }
    const meta = this.takePending(frame.timestamp);
    if (!meta || meta.epoch !== this.epoch) {
      safeClose(frame);
      return;
    }
    this.onFrame(meta.stamp, frame);
  }

  /** Matches decoded output by `VideoFrame.timestamp` so a dropped decoder output never shifts later frames' gen/pts. */
  private takePending(timestamp: number | undefined): { stamp: AvatarMediaStamp; epoch: number } | undefined {
    while (this.pending.length > 0 && this.pending[0]!.epoch !== this.epoch) {
      this.pending.shift();
    }
    if (typeof timestamp === "number" && Number.isFinite(timestamp)) {
      const idx = this.pending.findIndex((e) => e.stamp.ptsUs === timestamp);
      if (idx < 0) return undefined;
      const [match] = this.pending.splice(idx, 1);
      return match;
    }
    return this.pending.shift();
  }

  private handleError(from: VideoDecoderLike): void {
    if (this.closed || from !== this.decoder) return;
    this.recoverFromError();
  }

  private recoverFromError(): void {
    this.failures++;
    if (this.failures % 25 === 1) {
      this.log(`[voice] avatar video decode error (${this.failures} so far); waiting for next keyframe`);
    }
    this.epoch++;
    this.pending = [];
    this.configured = false;
    this.lastSpsKey = null;
    this.closeUnderlying();
  }

  private closeUnderlying(): void {
    const d = this.decoder;
    this.decoder = null;
    if (d && d.state !== "closed") {
      try {
        d.close();
      } catch {
        // already closed
      }
    }
  }
}

function safeClose(frame: AvatarPicture): void {
  try {
    frame.close();
  } catch {
    // already closed
  }
}
