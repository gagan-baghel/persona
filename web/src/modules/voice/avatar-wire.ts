// The voice avatar's wire constants and binary frame codecs (docs/assistant/voice.md 5.13).
// Pure data and parsing, with no DOM or WebCodecs dependencies, so tests run anywhere and
// unknown future frame types are skipped cleanly.

/** Feature name in `ready.features` when the call negotiated the live talking-head avatar. */
export const AVATAR_FEATURE = "avatar";

export const AVATAR_VIDEO_CODEC = "h264";
export const AVATAR_AUDIO_CODEC = "opus";

/** Query parameter naming this call's video socket (`GET .../avatar/ws?call=<ready.avatar.token>`). */
export const AVATAR_VIDEO_CALL_PARAM = "call";

/** Binary frame type bytes after avatar negotiation (docs/assistant/voice.md 5.13). */
export const AVATAR_FRAME_PCM = 0x01;
export const AVATAR_FRAME_OPUS = 0x02;
export const AVATAR_FRAME_VIDEO = 0x11;

/** Video flags bit 0: IDR keyframe beginning with its SPS and PPS in Annex-B form. */
export const AVATAR_VIDEO_KEYFRAME_FLAG = 0x01;

/** Header sizes in bytes: `[type][gen u32][pts_us u64]` and `[type][flags][gen u32][pts_us u64]`. */
export const AVATAR_OPUS_HEADER_SIZE = 13;
export const AVATAR_VIDEO_HEADER_SIZE = 14;

/** Generation 0 carries idle frames between replies and is never cut by `clear`. */
export const AVATAR_IDLE_GENERATION = 0;

/** What the browser offers in `start.avatar` when WebCodecs can decode both H.264 Annex-B and Opus. */
export interface VoiceAvatarOffer {
  readonly video: readonly string[];
  readonly audio: readonly string[];
}

export const AVATAR_OFFER: VoiceAvatarOffer = {
  video: [AVATAR_VIDEO_CODEC],
  audio: [AVATAR_AUDIO_CODEC],
};

/** The avatar session state reported in `ready.avatar` and `avatar` frames. */
export type VoiceAvatarState = "starting" | "live" | "off" | (string & {});

export interface VoiceAvatarReady {
  state: VoiceAvatarState;
  token: string;
  reason?: string;
  /** The avatar's poster version while the extension has one (docs/assistant/voice.md 5.13 "Poster"). */
  poster?: string;
  /** The video's size to expect (`video: {width, height}`), so the page lays the picture out before its first frame. */
  video?: AvatarVideoSize;
}

export interface VoiceAvatarStatus {
  state: VoiceAvatarState;
  reason?: string;
  /** The current poster version; absent: none. A change of poster alone repeats the state. */
  poster?: string;
  /** The video's size to expect, when this frame says it; absent: as said before. */
  video?: AvatarVideoSize;
}

/** A picture's size in pixels (`ready.avatar.video`, `avatar.video`). */
export interface AvatarVideoSize {
  width: number;
  height: number;
}

/** Path after the extension's root that serves the avatar's poster (`GET …/avatar/poster`). */
export const AVATAR_POSTER_PATH = "avatar/poster";

/** Position on the current avatar session's shared timeline (microseconds, monotonic per track). */
export interface AvatarMediaStamp {
  gen: number;
  ptsUs: number;
}

export interface AvatarOpusPacket {
  stamp: AvatarMediaStamp;
  data: Uint8Array<ArrayBuffer>;
}

export type AvatarAudioFrame =
  | { kind: "pcm"; pcm: ArrayBuffer }
  | { kind: "opus"; packet: AvatarOpusPacket }
  | { kind: "unknown" };

export interface AvatarVideoUnit {
  key: boolean;
  stamp: AvatarMediaStamp;
  data: Uint8Array<ArrayBuffer>;
}

/** Reads an unsigned 64-bit big-endian integer into a JS number (exact up to 2^53 - 1, ~285 years in µs). */
function readUint64BE(view: DataView, offset: number): number {
  return view.getUint32(offset, false) * 0x1_0000_0000 + view.getUint32(offset + 4, false);
}

/** Parses one extension -> app binary frame on `/ws` when the call negotiated `avatar`. */
export function parseAvatarAudioFrame(buf: ArrayBuffer): AvatarAudioFrame {
  if (buf.byteLength < 1) return { kind: "unknown" };
  const view = new DataView(buf);
  const type = view.getUint8(0);
  if (type === AVATAR_FRAME_PCM) {
    return { kind: "pcm", pcm: buf.slice(1) };
  }
  if (type === AVATAR_FRAME_OPUS) {
    if (buf.byteLength <= AVATAR_OPUS_HEADER_SIZE) return { kind: "unknown" };
    const gen = view.getUint32(1, false);
    const ptsUs = readUint64BE(view, 5);
    return {
      kind: "opus",
      packet: {
        stamp: { gen, ptsUs },
        data: new Uint8Array(buf.slice(AVATAR_OPUS_HEADER_SIZE)),
      },
    };
  }
  return { kind: "unknown" };
}

/** Parses one binary H.264 access unit frame on `/avatar/ws`; returns null for reserved or truncated frames. */
export function parseAvatarVideoFrame(buf: ArrayBuffer): AvatarVideoUnit | null {
  if (buf.byteLength <= AVATAR_VIDEO_HEADER_SIZE) return null;
  const view = new DataView(buf);
  if (view.getUint8(0) !== AVATAR_FRAME_VIDEO) return null;
  const flags = view.getUint8(1);
  const gen = view.getUint32(2, false);
  const ptsUs = readUint64BE(view, 6);
  return {
    key: (flags & AVATAR_VIDEO_KEYFRAME_FLAG) !== 0,
    stamp: { gen, ptsUs },
    data: new Uint8Array(buf.slice(AVATAR_VIDEO_HEADER_SIZE)),
  };
}

function hex2(n: number): string {
  return n.toString(16).padStart(2, "0");
}

/**
 * Extracts the WebCodecs AVC codec string (`avc1.XXYYZZ`) and an SPS byte signature from the first
 * Sequence Parameter Set (NAL type 7) inside an H.264 Annex-B access unit.
 */
export function h264AnnexBCodecFromSPS(au: Uint8Array): { codec: string; spsKey: string } | null {
  const n = au.length;
  let i = 0;
  let start = -1;
  const check = (from: number, to: number): { codec: string; spsKey: string } | null => {
    if (to - from < 4) return null;
    if ((au[from]! & 0x1f) !== 7) return null;
    const codec = `avc1.${hex2(au[from + 1]!)}${hex2(au[from + 2]!)}${hex2(au[from + 3]!)}`;
    let spsKey = "";
    for (let k = from; k < to; k++) spsKey += hex2(au[k]!);
    return { codec, spsKey };
  };
  while (i + 2 < n) {
    if (au[i] === 0 && au[i + 1] === 0 && au[i + 2] === 1) {
      if (start >= 0) {
        let end = i;
        if (end > start && au[end - 1] === 0) end--;
        const found = check(start, end);
        if (found) return found;
      }
      i += 3;
      start = i;
      continue;
    }
    i++;
  }
  if (start >= 0 && start < n) return check(start, n);
  return null;
}
