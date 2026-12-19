// Unit tests for the live talking-head avatar wire codecs, WebCodecs capability probe, Opus decoder,
// audio-clock frame scheduler, H.264 Annex-B video decoder, and end-to-end VoiceConversation avatar flow.
import { afterEach, describe, expect, it, vi } from "vitest";
import { resetSignedURLCache, signSocketURL } from "../../lib/url-sign";
import type { Session } from "../../lib/types";
import { AvatarOpusDecoder, type DecodedAudioChunk, type OpusDecoderLike } from "./avatar-opus";
import { AVATAR_PROBE_TIMEOUT_MS, probeAvatarCodecs, resetAvatarProbeCache } from "./avatar-probe";
import { AVATAR_LATE_US, AVATAR_QUEUE_MARGIN_US, avatarQueueSpanUs, AvatarSchedule } from "./avatar-schedule";
import { AvatarVideoDecoder, type AvatarPicture, type VideoDecoderLike } from "./avatar-video";
import {
  AVATAR_FEATURE, AVATAR_FRAME_OPUS, AVATAR_FRAME_PCM, AVATAR_FRAME_VIDEO,
  AVATAR_OFFER, AVATAR_VIDEO_KEYFRAME_FLAG, h264AnnexBCodecFromSPS,
  parseAvatarAudioFrame, parseAvatarVideoFrame, type AvatarMediaStamp,
} from "./avatar-wire";
import {
  AVATAR_CLEAR_IDLE_MS, AVATAR_FADE_MS, AVATAR_STALL_MS, AVATAR_VIEW_WAIT_MS, drawPictureAspectFit, type AvatarSocketLike,
} from "./avatar";
import type { AvatarDisplayMode } from "./avatar-layout";
import { resetAvatarPosterCache, type AvatarPosterFetch } from "./avatar-poster";
import { VoiceConversation, type VoiceAudio, type VoiceAudioEvent, type VoiceDeps, type VoiceSocket } from "./conversation";
import { avatarVideoSocketURL, avatarViewFrame, parseFrame, startFrame } from "./frames";

// ── binary fixture builders (synthetic, no media assets) ──

function makePcmFrame(pcmBytes: Uint8Array): ArrayBuffer {
  const out = new Uint8Array(1 + pcmBytes.length);
  out[0] = AVATAR_FRAME_PCM;
  out.set(pcmBytes, 1);
  return out.buffer;
}

function makeOpusFrame(gen: number, ptsUs: number, payload: Uint8Array): ArrayBuffer {
  const buf = new ArrayBuffer(13 + payload.length);
  const view = new DataView(buf);
  view.setUint8(0, AVATAR_FRAME_OPUS);
  view.setUint32(1, gen, false);
  view.setUint32(5, Math.floor(ptsUs / 0x1_0000_0000), false);
  view.setUint32(9, ptsUs >>> 0, false);
  new Uint8Array(buf, 13).set(payload);
  return buf;
}

function makeVideoFrame(flags: number, gen: number, ptsUs: number, au: Uint8Array): ArrayBuffer {
  const buf = new ArrayBuffer(14 + au.length);
  const view = new DataView(buf);
  view.setUint8(0, AVATAR_FRAME_VIDEO);
  view.setUint8(1, flags);
  view.setUint32(2, gen, false);
  view.setUint32(6, Math.floor(ptsUs / 0x1_0000_0000), false);
  view.setUint32(10, ptsUs >>> 0, false);
  new Uint8Array(buf, 14).set(au);
  return buf;
}

/** Minimal synthetic Annex-B keyframe carrying SPS (profile 0x42, constraints 0xe0, level 0x1f), PPS and an IDR slice. */
const SYNTHETIC_KEY_AU = new Uint8Array([
  0, 0, 0, 1, 0x67, 0x42, 0xe0, 0x1f, 0xda, 0x02, 0x00, 0x80, // SPS (NAL type 7)
  0, 0, 0, 1, 0x68, 0xce, 0x3c, 0x80, // PPS (NAL type 8)
  0, 0, 0, 1, 0x65, 0x88, 0x84, 0x00, // IDR slice (NAL type 5)
]);

/** Minimal synthetic Annex-B delta frame (non-IDR slice, NAL type 1). */
const SYNTHETIC_DELTA_AU = new Uint8Array([0, 0, 0, 1, 0x41, 0x9a, 0x24, 0x00]);

class FakePicture implements AvatarPicture {
  closed = false;
  constructor(
    readonly id: string,
    readonly displayWidth = 512,
    readonly displayHeight = 512,
    readonly timestamp?: number,
  ) {}
  close() {
    this.closed = true;
  }
}

class Clock {
  now = 10_000;
  private timers: { at: number; fn: () => void; id: number }[] = [];
  private next = 1;
  set = (fn: () => void, ms: number) => {
    const id = this.next++;
    this.timers.push({ at: this.now + ms, fn, id });
    return id;
  };
  clear = (id: unknown) => {
    this.timers = this.timers.filter((t) => t.id !== id);
  };
  advance(ms: number) {
    const until = this.now + ms;
    for (;;) {
      this.timers.sort((a, b) => a.at - b.at);
      const t = this.timers[0];
      if (!t || t.at > until) break;
      this.timers.shift();
      this.now = t.at;
      t.fn();
    }
    this.now = until;
  }
}

class FakeSocket implements VoiceSocket, AvatarSocketLike {
  binaryType = "blob";
  readyState = 0;
  onopen: ((ev: unknown) => void) | null = null;
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onclose: ((ev: { code?: number; reason?: string }) => void) | null = null;
  sent: (string | ArrayBuffer)[] = [];
  closed = false;
  constructor(readonly url: string) {}
  send(data: string | ArrayBuffer) {
    this.sent.push(data);
  }
  close() {
    this.closed = true;
    this.readyState = 3;
  }
  open() {
    this.readyState = 1;
    this.onopen?.({});
  }
  json(o: Record<string, unknown>) {
    this.onmessage?.({ data: JSON.stringify(o) });
  }
  bin(buf: ArrayBuffer) {
    this.onmessage?.({ data: buf });
  }
  drop(code = 1006, reason = "") {
    this.readyState = 3;
    this.onclose?.({ code, reason });
  }
  texts() {
    return this.sent.filter((d): d is string => typeof d === "string").map((d) => JSON.parse(d));
  }
}

class FakeAudio implements VoiceAudio {
  playedPcm: ArrayBuffer[] = [];
  playedFloat: { samples: Float32Array; rate: number; stamp?: AvatarMediaStamp }[] = [];
  replies: boolean[] = [];
  clears = 0;
  stopped = false;
  cancelsEcho: boolean | undefined = true;
  currentPlayhead: AvatarMediaStamp | null = null;
  onEvent: ((e: VoiceAudioEvent) => void) | null = null;
  async start(o: { inputRate: number; muted: boolean; onFrame: (frame: Int16Array, rate: number) => void; onEvent: (e: VoiceAudioEvent) => void }) {
    this.onEvent = o.onEvent;
  }
  setInputRate() {}
  setMuted() {}
  play(pcm: ArrayBuffer) {
    this.playedPcm.push(pcm);
  }
  playFloat(samples: Float32Array<ArrayBuffer>, rate: number, stamp?: AvatarMediaStamp) {
    this.playedFloat.push({ samples, rate, stamp });
  }
  playhead() {
    return this.currentPlayhead;
  }
  reply(open: boolean) {
    this.replies.push(open);
  }
  clear() {
    this.clears++;
    this.currentPlayhead = null;
  }
  cue() {}
  levels() {
    return { input: 0, output: 0 };
  }
  stop() {
    this.stopped = true;
  }
}

const flush = () => new Promise((r) => setTimeout(r, 0));

// ── 1. Wire frame parsing ──

describe("avatar wire parsing and URLs", () => {
  it("parses 0x01 PCM, 0x02 Opus with 13-byte BE header, and skips reserved or truncated audio frames", () => {
    const pcm = parseAvatarAudioFrame(makePcmFrame(new Uint8Array([1, 2, 3, 4])));
    expect(pcm.kind).toBe("pcm");
    if (pcm.kind === "pcm") expect(Array.from(new Uint8Array(pcm.pcm))).toEqual([1, 2, 3, 4]);

    const bigPts = 5_000_123_456; // > 2^32 µs
    const opus = parseAvatarAudioFrame(makeOpusFrame(7, bigPts, new Uint8Array([0xfc, 0x11, 0x22])));
    expect(opus.kind).toBe("opus");
    if (opus.kind === "opus") {
      expect(opus.packet.stamp).toEqual({ gen: 7, ptsUs: bigPts });
      expect(Array.from(opus.packet.data)).toEqual([0xfc, 0x11, 0x22]);
    }

    expect(parseAvatarAudioFrame(new ArrayBuffer(0))).toEqual({ kind: "unknown" });
    expect(parseAvatarAudioFrame(new ArrayBuffer(13))).toEqual({ kind: "unknown" });
    expect(parseAvatarAudioFrame(makeOpusFrame(1, 0, new Uint8Array(0)))).toEqual({ kind: "unknown" });
    const reserved = new Uint8Array([0x09, 1, 2, 3]).buffer;
    expect(parseAvatarAudioFrame(reserved)).toEqual({ kind: "unknown" });
  });

  it("parses 0x11 video frames with 14-byte BE header, keyframe flag, and skips unknown/short frames", () => {
    const key = parseAvatarVideoFrame(makeVideoFrame(AVATAR_VIDEO_KEYFRAME_FLAG | 0xfe, 3, 1_250_000, SYNTHETIC_KEY_AU));
    expect(key).not.toBeNull();
    expect(key!.key).toBe(true);
    expect(key!.stamp).toEqual({ gen: 3, ptsUs: 1_250_000 });
    expect(Array.from(key!.data)).toEqual(Array.from(SYNTHETIC_KEY_AU));

    const delta = parseAvatarVideoFrame(makeVideoFrame(0x00, 0, 5_500_000_000, SYNTHETIC_DELTA_AU));
    expect(delta).not.toBeNull();
    expect(delta!.key).toBe(false);
    expect(delta!.stamp).toEqual({ gen: 0, ptsUs: 5_500_000_000 });

    expect(parseAvatarVideoFrame(makeVideoFrame(0x01, 1, 0, new Uint8Array(0)))).toBeNull();
    const wrongType = new Uint8Array(20);
    wrongType[0] = 0x12;
    expect(parseAvatarVideoFrame(wrongType.buffer)).toBeNull();
  });

  it("extracts the WebCodecs avc1 codec string from Annex-B SPS", () => {
    expect(h264AnnexBCodecFromSPS(SYNTHETIC_KEY_AU)?.codec).toBe("avc1.42e01f");
    expect(h264AnnexBCodecFromSPS(SYNTHETIC_DELTA_AU)).toBeNull();
  });

  it("parses and writes avatar JSON frames and builds `/avatar/ws?call=` URLs without ?token=", () => {
    expect(JSON.parse(startFrame({ target: { machine_id: "m", session_id: "s" }, avatar: AVATAR_OFFER })).avatar).toEqual({
      video: ["h264"],
      audio: ["opus"],
    });
    expect(JSON.parse(startFrame({ target: { machine_id: "m", session_id: "s" } })).avatar).toBeUndefined();
    expect(JSON.parse(avatarViewFrame(true))).toEqual({ type: "avatar_view", on: true });
    expect(JSON.parse(avatarViewFrame(false))).toEqual({ type: "avatar_view", on: false });

    const ready = parseFrame(JSON.stringify({
      type: "ready",
      protocol: 2,
      features: ["target", "reply", "avatar"],
      input_rate: 16000,
      output_rate: 24000,
      avatar: { state: "starting", token: "a1b2c3d4" },
    }));
    expect(ready).toMatchObject({
      type: "ready",
      ready: { features: ["target", "reply", "avatar"], avatar: { state: "starting", token: "a1b2c3d4" } },
    });

    expect(parseFrame('{"type":"avatar","state":"live"}')).toEqual({ type: "avatar", avatar: { state: "live", reason: undefined } });
    expect(parseFrame('{"type":"avatar","state":"off","reason":"no_video"}')).toEqual({ type: "avatar", avatar: { state: "off", reason: "no_video" } });
    // The poster's version (docs/assistant/voice.md 5.13 "Poster"): in ready.avatar and every avatar frame; junk is none.
    expect(parseFrame('{"type":"avatar","state":"live","poster":"0123456789abcdef"}')).toEqual({ type: "avatar", avatar: { state: "live", poster: "0123456789abcdef" } });
    expect(parseFrame('{"type":"avatar","state":"live","poster":"../x y"}')).toEqual({ type: "avatar", avatar: { state: "live" } });
    expect(parseFrame('{"type":"avatar","state":"live","poster":7}')).toEqual({ type: "avatar", avatar: { state: "live" } });
    expect(parseFrame(JSON.stringify({
      type: "ready", protocol: 2, features: ["avatar"], input_rate: 16000, output_rate: 24000,
      avatar: { state: "starting", token: "t1", poster: "fedcba9876543210" },
    }))).toMatchObject({ ready: { avatar: { poster: "fedcba9876543210" } } });
    expect(parseFrame('{"type":"clear","gen":4}')).toEqual({ type: "clear", gen: 4 });
    expect(parseFrame('{"type":"clear"}')).toEqual({ type: "clear" });

    const url = avatarVideoSocketURL({ protocol: "https:", host: "hub.example.com" }, "", "/extensions", "voice", "deadbeef");
    expect(url).toBe("wss://hub.example.com/api/v1/extensions/voice/avatar/ws?call=deadbeef");
    expect(new URL(url).searchParams.has("token")).toBe(false);

    const managed = avatarVideoSocketURL({ protocol: "http:", host: "127.0.0.1:18660" }, "/p", "/extensions", "voice", "deadbeef", "m-work");
    expect(managed).toBe("ws://127.0.0.1:18660/p/api/v1/extensions/voice/avatar/ws?call=deadbeef&manager=m-work");
  });
});

// ── 2. WebCodecs capability probe ──

describe("WebCodecs avatar codec probe", () => {
  it("requires secure context, H.264 Annex-B (no description), and Opus", async () => {
    const seenVideo: VideoDecoderConfig[] = [];
    const seenAudio: AudioDecoderConfig[] = [];
    const ok = await probeAvatarCodecs({
      secure: true,
      hasChunks: true,
      videoDecoder: { isConfigSupported: async (c) => (seenVideo.push(c), { supported: c.description === undefined && c.codec.startsWith("avc1.") }) },
      audioDecoder: { isConfigSupported: async (c) => (seenAudio.push(c), { supported: c.codec === "opus" }) },
    });
    expect(ok).toBe(true);
    expect(seenVideo[0]?.description).toBeUndefined();
    expect(seenAudio[0]?.codec).toBe("opus");

    expect(await probeAvatarCodecs({
      secure: false,
      hasChunks: true,
      videoDecoder: { isConfigSupported: async () => ({ supported: true }) },
      audioDecoder: { isConfigSupported: async () => ({ supported: true }) },
    })).toBe(false);

    expect(await probeAvatarCodecs({
      secure: true,
      hasChunks: true,
      videoDecoder: { isConfigSupported: async () => ({ supported: false }) },
      audioDecoder: { isConfigSupported: async () => ({ supported: true }) },
    })).toBe(false);

    expect(await probeAvatarCodecs({
      secure: true,
      hasChunks: true,
      videoDecoder: { isConfigSupported: async () => ({ supported: true }) },
      audioDecoder: { isConfigSupported: async () => ({ supported: false }) },
    })).toBe(false);
  });

  it("times out a hung codec probe after AVATAR_PROBE_TIMEOUT_MS and defaults to no offer", async () => {
    vi.useFakeTimers();
    try {
      expect(AVATAR_PROBE_TIMEOUT_MS).toBe(300);
      const pending = probeAvatarCodecs({
        secure: true,
        hasChunks: true,
        videoDecoder: { isConfigSupported: () => new Promise(() => {}) },
        audioDecoder: { isConfigSupported: async () => ({ supported: true }) },
      });
      await vi.advanceTimersByTimeAsync(AVATAR_PROBE_TIMEOUT_MS + 10);
      expect(await pending).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  it("does not cache a timed-out default probe so a subsequent call can still negotiate avatar", async () => {
    vi.useFakeTimers();
    const g = globalThis as Record<string, unknown>;
    const origSecure = Object.getOwnPropertyDescriptor(globalThis, "isSecureContext");
    const origVD = g.VideoDecoder;
    const origAD = g.AudioDecoder;
    const origEVC = g.EncodedVideoChunk;
    const origEAC = g.EncodedAudioChunk;
    let videoCalls = 0;
    resetAvatarProbeCache();
    try {
      Object.defineProperty(globalThis, "isSecureContext", { configurable: true, value: true });
      g.EncodedVideoChunk = function () {};
      g.EncodedAudioChunk = function () {};
      g.VideoDecoder = {
        isConfigSupported: () => {
          videoCalls++;
          // First call hangs past timeout; second call resolves cleanly.
          return videoCalls === 1 ? new Promise(() => {}) : Promise.resolve({ supported: true });
        },
      };
      g.AudioDecoder = {
        isConfigSupported: async () => ({ supported: true }),
      };

      const first = probeAvatarCodecs(undefined, 50);
      await vi.advanceTimersByTimeAsync(60);
      expect(await first).toBe(false);

      // Because the timeout was not cached, the next call re-probes and caches `true`.
      expect(await probeAvatarCodecs(undefined, 50)).toBe(true);
      expect(videoCalls).toBe(2);
      expect(await probeAvatarCodecs(undefined, 50)).toBe(true);
      expect(videoCalls).toBe(2);
    } finally {
      resetAvatarProbeCache();
      if (origSecure) Object.defineProperty(globalThis, "isSecureContext", origSecure);
      else delete g.isSecureContext;
      g.VideoDecoder = origVD;
      g.AudioDecoder = origAD;
      g.EncodedVideoChunk = origEVC;
      g.EncodedAudioChunk = origEAC;
      vi.useRealTimers();
    }
  });

  it("caches a slow probe's settled answer even after the first call timed out waiting for it", async () => {
    vi.useFakeTimers();
    const g = globalThis as Record<string, unknown>;
    const origSecure = Object.getOwnPropertyDescriptor(globalThis, "isSecureContext");
    const origVD = g.VideoDecoder;
    const origAD = g.AudioDecoder;
    const origEVC = g.EncodedVideoChunk;
    const origEAC = g.EncodedAudioChunk;
    let videoCalls = 0;
    let audioCalls = 0;
    resetAvatarProbeCache();
    try {
      Object.defineProperty(globalThis, "isSecureContext", { configurable: true, value: true });
      g.EncodedVideoChunk = function () {};
      g.EncodedAudioChunk = function () {};
      g.VideoDecoder = {
        isConfigSupported: () => {
          videoCalls++;
          return new Promise((resolve) => setTimeout(() => resolve({ supported: true }), 120));
        },
      };
      g.AudioDecoder = {
        isConfigSupported: () => {
          audioCalls++;
          return new Promise((resolve) => setTimeout(() => resolve({ supported: true }), 120));
        },
      };

      // First call times out at 50 ms (returns false without caching a timeout as unsupported).
      const first = probeAvatarCodecs(undefined, 50);
      await vi.advanceTimersByTimeAsync(60);
      expect(await first).toBe(false);

      // Underlying probe finishes at ~240 ms and caches `true`.
      await vi.advanceTimersByTimeAsync(250);

      // Second call gets the cached `true` immediately without re-probing or waiting another timeout.
      expect(await probeAvatarCodecs(undefined, 50)).toBe(true);
      expect(videoCalls).toBe(1);
      expect(audioCalls).toBe(1);
    } finally {
      resetAvatarProbeCache();
      if (origSecure) Object.defineProperty(globalThis, "isSecureContext", origSecure);
      else delete g.isSecureContext;
      g.VideoDecoder = origVD;
      g.AudioDecoder = origAD;
      g.EncodedVideoChunk = origEVC;
      g.EncodedAudioChunk = origEAC;
      vi.useRealTimers();
    }
  });
});

// ── 3. Audio-clock frame scheduler ──

describe("audio-clock avatar frame scheduler", () => {
  it("holds early frames, displays on-time frames, drops frames > 100 ms late, and closes dropped frames", () => {
    const sched = new AvatarSchedule<FakePicture>();
    const late = new FakePicture("late");
    const onTime = new FakePicture("onTime");
    const early = new FakePicture("early");

    sched.add({ gen: 1, ptsUs: 100_000 }, late);
    sched.add({ gen: 1, ptsUs: 260_000 }, onTime);
    sched.add({ gen: 1, ptsUs: 450_000 }, early);

    // Playhead at 300 ms: `late` is 200 ms behind (> 100 ms -> dropped & closed), `onTime` is 40 ms behind (shown), `early` stays queued.
    const d1 = sched.next({ gen: 1, ptsUs: 300_000 }, 1000);
    expect(d1.show?.picture.id).toBe("onTime");
    expect(d1.dropped).toBe(1);
    expect(late.closed).toBe(true);
    expect(onTime.closed).toBe(false);
    expect(early.closed).toBe(false);
    expect(sched.pendingCount).toBe(1);

    // Playhead at 400 ms: `early` is still 50 ms ahead -> held.
    const d2 = sched.next({ gen: 1, ptsUs: 400_000 }, 1100);
    expect(d2.show).toBeNull();
    expect(sched.pendingCount).toBe(1);

    // Playhead reaches 450 ms -> `early` shows now.
    const d3 = sched.next({ gen: 1, ptsUs: 450_000 }, 1150);
    expect(d3.show?.picture.id).toBe("early");
    expect(sched.pendingCount).toBe(0);
    expect(AVATAR_LATE_US).toBe(100_000);
  });

  it("drops and closes a lone frame 200 ms late with nothing shown", () => {
    const sched = new AvatarSchedule<FakePicture>();
    const loneLate = new FakePicture("loneLate");
    sched.add({ gen: 1, ptsUs: 100_000 }, loneLate);

    // Playhead at 300 ms: the only queued frame is 200 ms behind (> 100 ms) -> dropped, closed, nothing shown.
    const decision = sched.next({ gen: 1, ptsUs: 300_000 }, 1000);
    expect(decision.show).toBeNull();
    expect(decision.dropped).toBe(1);
    expect(loneLate.closed).toBe(true);
    expect(sched.pendingCount).toBe(0);
  });

  it("bounds buffered decoded frames by outputLatency + time margin (not a fixed frame count) and closes oldest evicted frames", () => {
    // High Bluetooth outputLatency (0.45 s): span is 1.45 s, so 26 frames over 1.0 s at 25 fps are all kept without evicting frame 0.
    expect(avatarQueueSpanUs(0.45)).toBe(AVATAR_QUEUE_MARGIN_US + 450_000);
    const btSched = new AvatarSchedule<FakePicture>();
    const btPics: FakePicture[] = [];
    for (let i = 0; i < 26; i++) {
      const pic = new FakePicture(`bt${i}`);
      btPics.push(pic);
      btSched.add({ gen: 1, ptsUs: i * 40_000 }, pic, 0.45);
    }
    expect(btSched.pendingCount).toBe(26);
    expect(btPics[0]!.closed).toBe(false);
    // Once heard audio finally reaches pts 0 after outputLatency, frame 0 is still due and shown (not evicted).
    const firstDue = btSched.next({ gen: 1, ptsUs: 0 }, 600, 0.45);
    expect(firstDue.show?.picture.id).toBe("bt0");
    // A DTX pause (voice=null) with outputLatency=0.45 s must not jump the idle clock past queued frames.
    const duringPause = btSched.next(null, 640, 0.45);
    expect(duringPause.show?.picture.id).toBe("bt1");
    expect(duringPause.dropped).toBe(0);
    btSched.reset();
    expect(btPics.every((p) => p.closed || p.id === "bt0" || p.id === "bt1")).toBe(true);

    // At 0 s outputLatency (1.0 s span): pushing 2.0 s of video at 25 fps drops and closes the oldest frames first.
    const sched = new AvatarSchedule<FakePicture>();
    const pics: FakePicture[] = [];
    for (let i = 0; i <= 50; i++) {
      const pic = new FakePicture(`f${i}`);
      pics.push(pic);
      sched.add({ gen: 1, ptsUs: i * 40_000 }, pic, 0);
    }
    // Newest is 2_000_000 us; oldest kept must be >= 1_000_000 us (index 25..50 => 26 frames).
    expect(sched.pendingCount).toBe(26);
    for (let i = 0; i < 25; i++) expect(pics[i]!.closed).toBe(true);
    for (let i = 25; i < pics.length; i++) expect(pics[i]!.closed).toBe(false);

    // Duplicate ptsUs replaces and closes the older frame so queue cannot grow without time advancing.
    const dup = new FakePicture("dup50");
    sched.add({ gen: 1, ptsUs: 50 * 40_000 }, dup, 0);
    expect(pics[50]!.closed).toBe(true);
    expect(dup.closed).toBe(false);
    expect(sched.pendingCount).toBe(26);

    sched.reset();
    expect(pics.every((p) => p.closed)).toBe(true);
    expect(dup.closed).toBe(true);
  });

  it("flushes non-idle frames on clear with nothing left over, keeps idle frames, and rejects late cut-gen frames", () => {
    const sched = new AvatarSchedule<FakePicture>();
    const cut1 = new FakePicture("cut1");
    const cut2 = new FakePicture("cut2");
    const idle = new FakePicture("idle");

    sched.add({ gen: 2, ptsUs: 1_000_000 }, cut1);
    sched.add({ gen: 2, ptsUs: 1_040_000 }, cut2);
    sched.add({ gen: 0, ptsUs: 1_080_000 }, idle);

    sched.clear(2);
    expect(cut1.closed).toBe(true);
    expect(cut2.closed).toBe(true);
    expect(idle.closed).toBe(false);
    expect(sched.pendingCount).toBe(1);

    const lateCut = new FakePicture("lateCut");
    expect(sched.add({ gen: 2, ptsUs: 1_120_000 }, lateCut)).toBe(false);
    expect(lateCut.closed).toBe(true);

    // Next generation passes through normally.
    const nextGen = new FakePicture("nextGen");
    expect(sched.add({ gen: 3, ptsUs: 1_200_000 }, nextGen)).toBe(true);
    expect(nextGen.closed).toBe(false);

    sched.reset();
    expect(idle.closed).toBe(true);
    expect(nextGen.closed).toBe(true);
    expect(sched.pendingCount).toBe(0);
  });
});

// ── 4. Opus & H.264 decoder lifecycle ──

describe("Opus and H.264 WebCodecs wrappers", () => {
  it("matches Opus decoder output in FIFO arrival order when Chrome rewrites AudioData timestamps, closes every AudioData, and drops stale output after reset", () => {
    const emitted: { len: number; rate: number; stamp: AvatarMediaStamp }[] = [];
    const closedChunks: boolean[] = [];
    let emitAudio!: (d: DecodedAudioChunk) => void;
    let decoderClosed = false;
    let resets = 0;
    // Mirror Chrome's libopus AudioDecoder: counts from first input timestamp + cumulative decoded frames
    // with occasional -1 us rounding, ignoring DTX pauses and cross-reply jumps.
    let chromeBaseUs: number | null = null;
    let chromeFrames = 0;
    let chromeCount = 0;

    const fakeDec: OpusDecoderLike = {
      state: "configured",
      configure() {},
      decode(chunk) {
        if (chromeBaseUs === null) chromeBaseUs = chunk.timestamp;
        const idx = closedChunks.length;
        closedChunks.push(false);
        const rawTs = chromeBaseUs + Math.floor((chromeFrames * 1_000_000) / 48000);
        const rewrittenTs = chromeCount % 5 === 2 ? rawTs - 1 : rawTs;
        chromeFrames += 960;
        chromeCount++;
        emitAudio({
          format: "f32-planar",
          sampleRate: 48000,
          numberOfFrames: 960,
          numberOfChannels: 1,
          timestamp: rewrittenTs,
          copyTo(dest) {
            new Float32Array((dest as ArrayBufferView).buffer, (dest as ArrayBufferView).byteOffset, 960).fill(0.25);
          },
          close() {
            closedChunks[idx] = true;
          },
        });
      },
      reset() {
        resets++;
        chromeBaseUs = null;
        chromeFrames = 0;
        chromeCount = 0;
      },
      close() {
        decoderClosed = true;
      },
    };
    const opus = new AvatarOpusDecoder(
      (samples, rate, stamp) => emitted.push({ len: samples.length, rate, stamp }),
      (output) => {
        emitAudio = output;
        return fakeDec;
      },
    );

    // 1. Contiguous packets from a non-zero base with -1 us rounding, then a 500 ms DTX pause, then reply gen 2 jump without reset.
    const inputs: AvatarMediaStamp[] = [
      { gen: 1, ptsUs: 500_000 },
      { gen: 1, ptsUs: 520_000 },
      { gen: 1, ptsUs: 540_000 }, // Chrome emits 539_999 (-1 us rounding)
      { gen: 1, ptsUs: 560_000 },
      { gen: 1, ptsUs: 1_080_000 }, // 500 ms DTX pause; Chrome emits 580_000
      { gen: 1, ptsUs: 1_100_000 }, // Chrome emits 600_000
      { gen: 2, ptsUs: 9_000_000 }, // Second reply with no clear/reset; Chrome emits 620_000
      { gen: 2, ptsUs: 9_020_000 }, // Chrome emits 639_999
    ];
    for (const stamp of inputs) {
      opus.decode({ stamp, data: new Uint8Array([0xfc, 1, 2]) });
    }
    expect(emitted).toEqual(inputs.map((stamp) => ({ len: 960, rate: 48000, stamp })));
    expect(closedChunks.every(Boolean)).toBe(true);

    // 2. Late stale AudioData delivered after reset must be discarded and still closed.
    opus.reset();
    expect(resets).toBe(1);
    let lateClosed = false;
    emitAudio({
      format: "f32-planar",
      sampleRate: 48000,
      numberOfFrames: 960,
      numberOfChannels: 1,
      timestamp: 660_000,
      copyTo() {},
      close() {
        lateClosed = true;
      },
    });
    expect(lateClosed).toBe(true);
    expect(emitted).toHaveLength(inputs.length);

    opus.close();
    expect(decoderClosed).toBe(true);
  });

  it("waits for first keyframe, configures H.264 Annex-B without description, matches output by VideoFrame.timestamp, and closes frames on shutdown", () => {
    const configs: VideoDecoderConfig[] = [];
    const received: { stamp: AvatarMediaStamp; pic: FakePicture }[] = [];
    let emitFrame!: (pic: AvatarPicture) => void;
    let closed = false;

    const fakeDec: VideoDecoderLike = {
      state: "configured",
      decodeQueueSize: 0,
      configure(c) {
        configs.push(c);
      },
      decode(chunk) {
        // Simulate decoder dropping pts 80_000 to verify timestamp matching never shifts later frames.
        if (chunk.timestamp === 80_000) return;
        emitFrame(new FakePicture(`${chunk.type}@${chunk.timestamp}`, 512, 512, chunk.timestamp));
      },
      close() {
        closed = true;
      },
    };
    const dec = new AvatarVideoDecoder(
      (stamp, pic) => received.push({ stamp, pic: pic as FakePicture }),
      (output) => {
        emitFrame = output;
        return fakeDec;
      },
    );

    // Delta before keyframe is ignored.
    dec.decode({ key: false, stamp: { gen: 0, ptsUs: 1000 }, data: SYNTHETIC_DELTA_AU });
    expect(configs).toHaveLength(0);
    expect(received).toHaveLength(0);

    // Keyframe configures Annex-B (no description) from SPS; dropped 80_000 does not shift 120_000's stamp/gen.
    dec.decode({ key: true, stamp: { gen: 1, ptsUs: 40_000 }, data: SYNTHETIC_KEY_AU });
    dec.decode({ key: false, stamp: { gen: 1, ptsUs: 80_000 }, data: SYNTHETIC_DELTA_AU });
    dec.decode({ key: false, stamp: { gen: 2, ptsUs: 120_000 }, data: SYNTHETIC_DELTA_AU });
    expect(configs).toHaveLength(1);
    expect(configs[0]?.codec).toBe("avc1.42e01f");
    expect(configs[0]?.description).toBeUndefined();
    expect(received.map((r) => r.stamp)).toEqual([
      { gen: 1, ptsUs: 40_000 },
      { gen: 2, ptsUs: 120_000 },
    ]);

    // Unknown timestamp is closed and ignored instead of guessing a pending stamp.
    const orphan = new FakePicture("orphan", 512, 512, 999_999);
    emitFrame(orphan);
    expect(orphan.closed).toBe(true);
    expect(received).toHaveLength(2);

    dec.close();
    expect(closed).toBe(true);
    // Late output after close is closed immediately.
    const late = new FakePicture("late", 512, 512, 160_000);
    emitFrame(late);
    expect(late.closed).toBe(true);
  });
});

// ── 5. End-to-end VoiceConversation avatar flow ──

function makeConversation(opts: {
  canAvatar?: boolean;
  reducedMotion?: boolean;
  initialEnabled?: boolean;
  fetchPoster?: VoiceDeps["fetchAvatarPoster"];
  decodePoster?: VoiceDeps["decodeAvatarPoster"];
  /** The decoded pictures' size (default 512×512). */
  pictureSize?: [number, number];
} = {}) {
  const clock = new Clock();
  const mainSockets: FakeSocket[] = [];
  const videoSockets: FakeSocket[] = [];
  const audio = new FakeAudio();
  const logs: string[] = [];
  const decodedPics: FakePicture[] = [];
  let persistedMode: AvatarDisplayMode | null = opts.initialEnabled === false ? "voice" : null;
  let reduced = opts.reducedMotion ?? false;
  let videoDecClosed = 0;
  let opusDecClosed = 0;
  let opusResets = 0;

  const deps: VoiceDeps = {
    socketURL: () => "ws://127.0.0.1/api/v1/extensions/voice/ws",
    openSocket: (url) => {
      const s = new FakeSocket(url);
      mainSockets.push(s);
      return s;
    },
    avatarSocketURL: (token) => `ws://127.0.0.1/api/v1/extensions/voice/avatar/ws?call=${token}`,
    openAvatarSocket: (url) => {
      const s = new FakeSocket(url);
      videoSockets.push(s);
      return s;
    },
    probeAvatar: async () => opts.canAvatar ?? true,
    makeOpusDecoder: (onAudio) => ({
      decode: (pkt) => onAudio(new Float32Array(960).fill(0.1), 48000, pkt.stamp),
      reset: () => {
        opusResets++;
      },
      close: () => {
        opusDecClosed++;
      },
    }),
    makeVideoDecoder: (onFrame) => ({
      decode: (unit) => {
        const pic = new FakePicture(`g${unit.stamp.gen}@${unit.stamp.ptsUs}`, ...(opts.pictureSize ?? [512, 512]));
        decodedPics.push(pic);
        onFrame(unit.stamp, pic);
      },
      close: () => {
        videoDecClosed++;
      },
    }),
    audio: () => audio,
    probe: async () => 503,
    resolveModel: async () => ({ ok: true, model: "rt/m1" }),
    voice: () => "soft",
    session: () => ({ machine_id: "m", session_id: "s" }) as Session,
    now: () => clock.now,
    avatarNow: () => clock.now,
    setTimer: clock.set,
    clearTimer: clock.clear,
    reducedMotion: () => reduced,
    readAvatarMode: () => persistedMode,
    writeAvatarMode: (mode) => {
      persistedMode = mode;
    },
    avatarLog: (line) => logs.push(line),
    fetchAvatarPoster: opts.fetchPoster,
    decodeAvatarPoster: opts.decodePoster,
  };

  const call = new VoiceConversation({ mid: "m", sid: "s", extensionID: "voice", deps });
  return {
    call,
    clock,
    audio,
    logs,
    decodedPics,
    mainSocket: () => mainSockets.at(-1)!,
    videoSockets,
    get persistedMode() {
      return persistedMode;
    },
    setReducedMotion(on: boolean) {
      reduced = on;
      call.refreshAvatarVisibility();
    },
    get videoDecClosed() {
      return videoDecClosed;
    },
    get opusDecClosed() {
      return opusDecClosed;
    },
    get opusResets() {
      return opusResets;
    },
  };
}

describe("VoiceConversation avatar negotiation, sync, clear, stall fallback, and old hubs", () => {
  it("leaves older hubs completely unchanged (no type byte, no avatar_view, no /avatar/ws)", async () => {
    const env = makeConversation({ canAvatar: true });
    await env.call.begin();
    const ws = env.mainSocket();
    ws.open();

    // Browser offers start.avatar because probe succeeded.
    expect(ws.texts()[0]).toMatchObject({ type: "start", avatar: { video: ["h264"], audio: ["opus"] } });

    // Older hub responds without `"avatar"` in features.
    ws.json({ type: "ready", protocol: 2, features: ["target", "reply"], input_rate: 16000, output_rate: 24000 });
    expect(env.call.getSnapshot().avatarNegotiated).toBe(false);
    expect(env.call.getSnapshot().avatarShowing).toBe(false);

    // Even if UI marks surface visible, no avatar_view is sent and no video socket opens.
    env.call.setAvatarSurface("main", true, null, null);
    expect(ws.texts().filter((m) => m.type === "avatar_view")).toHaveLength(0);
    expect(env.videoSockets).toHaveLength(0);

    // Raw PCM binary frame without type byte passes straight through unchanged.
    const rawPcm = new Uint8Array([0x02, 0x00, 0x10, 0x20]).buffer;
    ws.bin(rawPcm);
    expect(env.audio.playedPcm).toHaveLength(1);
    expect(env.audio.playedPcm[0]!.byteLength).toBe(4);
    expect(env.audio.playedFloat).toHaveLength(0);

    // Old-style clear without gen still clears audio.
    ws.json({ type: "clear" });
    expect(env.audio.clears).toBe(1);
    env.call.end({ kind: "user" });
  });

  it("omits start.avatar when browser lacks WebCodecs support", async () => {
    const env = makeConversation({ canAvatar: false });
    await env.call.begin();
    const ws = env.mainSocket();
    ws.open();
    expect(ws.texts()[0].avatar).toBeUndefined();
    env.call.end({ kind: "user" });
  });

  it("takes the picture's size said ahead in ready.avatar and avatar frames, then the decoded frame's", async () => {
    const env = makeConversation({ canAvatar: true, pictureSize: [448, 768] });
    await env.call.begin();
    const ws = env.mainSocket();
    ws.open();
    ws.json({
      type: "ready", protocol: 2, features: ["target", "reply", AVATAR_FEATURE], input_rate: 16000, output_rate: 24000,
      avatar: { state: "starting", token: "calltok123", video: { width: 448, height: 768 } },
    });
    expect(env.call.getSnapshot().avatarVideoSize).toEqual({ width: 448, height: 768 });
    expect(env.call.getSnapshot().avatarFrameSize).toBeNull();

    // a frame without a size keeps the one said; a nonsense size is none said
    ws.json({ type: "avatar", state: "live" });
    expect(env.call.getSnapshot().avatarVideoSize).toEqual({ width: 448, height: 768 });
    ws.json({ type: "avatar", state: "live", video: { width: -4, height: "x" } });
    expect(env.call.getSnapshot().avatarVideoSize).toEqual({ width: 448, height: 768 });
    // a new size said mid-call (a keyframe may change it)
    ws.json({ type: "avatar", state: "live", video: { width: 576, height: 1024 } });
    expect(env.call.getSnapshot().avatarVideoSize).toEqual({ width: 576, height: 1024 });

    // the first decoded frame's real size
    env.call.setAvatarSurface("main", true, null, null);
    const vws = env.videoSockets[0]!;
    vws.open();
    vws.bin(makeVideoFrame(AVATAR_VIDEO_KEYFRAME_FLAG, 0, 100_000, SYNTHETIC_KEY_AU));
    env.clock.advance(80);
    env.call.tickAvatar();
    expect(env.call.getSnapshot().avatarShowing).toBe(true);
    expect(env.call.getSnapshot().avatarFrameSize).toEqual({ width: 448, height: 768 });
    env.call.end({ kind: "user" });
    expect(env.call.getSnapshot().avatarNegotiated).toBe(false);
  });

  it("starts with the display mode kept on the device: Voice only sends avatar_view off and opens no video", async () => {
    const env = makeConversation({ canAvatar: true, initialEnabled: false });
    await env.call.begin();
    const ws = env.mainSocket();
    ws.open();
    ws.json({
      type: "ready", protocol: 2, features: ["target", "reply", AVATAR_FEATURE], input_rate: 16000, output_rate: 24000,
      avatar: { state: "starting", token: "calltok123" },
    });
    // the mode is known at ready: off at once, without waiting for the page
    expect(ws.texts().at(-1)).toEqual({ type: "avatar_view", on: false });
    env.call.setAvatarSurface("main", true, null, null);
    expect(env.call.getSnapshot().avatarMode).toBe("voice");
    expect(ws.texts().filter((m) => m.type === "avatar_view")).toEqual([{ type: "avatar_view", on: false }]);
    expect(env.videoSockets).toHaveLength(0);
    // Side by side shows it again; another mode that shows it changes nothing on the wire
    env.call.setAvatarMode("side");
    expect(ws.texts().at(-1)).toEqual({ type: "avatar_view", on: true });
    expect(env.videoSockets).toHaveLength(1);
    const sent = ws.texts().length;
    env.call.setAvatarMode("full");
    expect(ws.texts()).toHaveLength(sent);
    expect(env.videoSockets).toHaveLength(1);
    expect(env.persistedMode).toBe("full");
    env.call.end({ kind: "user" });
  });

  it("starts a shown call with avatar_view on only: no off before the stage first reports, so one avatar session", async () => {
    const env = makeConversation({ canAvatar: true });
    await env.call.begin();
    const ws = env.mainSocket();
    ws.open();
    const views = () => ws.texts().filter((m) => m.type === "avatar_view").map((m) => m.on);
    ws.json({
      type: "ready", protocol: 2, features: ["target", "reply", AVATAR_FEATURE], input_rate: 16000, output_rate: 24000,
      avatar: { state: "starting", token: "calltok123", video: { width: 448, height: 768 } },
    });
    // ready came before the stage was drawn: nothing is said yet (an off would end the avatar's first session)
    expect(views()).toEqual([]);
    expect(env.videoSockets).toHaveLength(0);
    // the stage mounts a moment later and shows the video
    env.clock.advance(18);
    env.call.setAvatarSurface("main", true, null, null);
    expect(views()).toEqual([true]);
    expect(env.videoSockets).toHaveLength(1);
    // the wait's end says nothing more
    env.clock.advance(AVATAR_VIEW_WAIT_MS * 2);
    expect(views()).toEqual([true]);
    // Voice only still turns the video off, and showing it again turns it on
    env.call.setAvatarMode("voice");
    expect(views()).toEqual([true, false]);
    expect(env.videoSockets[0]!.closed).toBe(true);
    env.call.setAvatarMode("full");
    expect(views()).toEqual([true, false, true]);
    expect(env.videoSockets).toHaveLength(2);
    // the stage hidden (another tab) says off at once once something was said
    env.call.setAvatarSurface("main", false, null, null);
    expect(views()).toEqual([true, false, true, false]);
    env.call.end({ kind: "user" });
    env.clock.advance(AVATAR_VIEW_WAIT_MS * 2);
    expect(views()).toEqual([true, false, true, false]);
  });

  it("says off when the page does not show the stage within AVATAR_VIEW_WAIT_MS, and at once when the mode, reduced motion or the avatar explain it", async () => {
    const ready = (ws: FakeSocket, state = "starting") =>
      ws.json({
        type: "ready", protocol: 2, features: ["target", "reply", AVATAR_FEATURE], input_rate: 16000, output_rate: 24000,
        avatar: { state, token: "calltok123" },
      });
    const views = (ws: FakeSocket) => ws.texts().filter((m) => m.type === "avatar_view").map((m) => m.on);

    // a page that never shows the stage (hidden tab): off once the wait is over, on when it shows
    const hidden = makeConversation({ canAvatar: true });
    await hidden.call.begin();
    const ws = hidden.mainSocket();
    ws.open();
    ready(ws);
    hidden.call.setAvatarSurface("main", false, null, null);
    hidden.clock.advance(AVATAR_VIEW_WAIT_MS - 1);
    expect(views(ws)).toEqual([]);
    hidden.clock.advance(1);
    expect(views(ws)).toEqual([false]);
    expect(hidden.videoSockets).toHaveLength(0);
    hidden.call.setAvatarSurface("main", true, null, null);
    expect(views(ws)).toEqual([false, true]);
    expect(hidden.videoSockets).toHaveLength(1);
    hidden.call.end({ kind: "user" });

    // Voice only chosen during the wait: off at once
    const switched = makeConversation({ canAvatar: true });
    await switched.call.begin();
    const ws2 = switched.mainSocket();
    ws2.open();
    ready(ws2);
    switched.call.setAvatarMode("voice");
    expect(views(ws2)).toEqual([false]);
    switched.clock.advance(AVATAR_VIEW_WAIT_MS * 2);
    expect(views(ws2)).toEqual([false]);
    switched.call.end({ kind: "user" });

    // reduced motion, or an avatar that is off, is known at ready: off at once
    const reduced = makeConversation({ canAvatar: true, reducedMotion: true });
    await reduced.call.begin();
    const ws3 = reduced.mainSocket();
    ws3.open();
    ready(ws3);
    expect(views(ws3)).toEqual([false]);
    reduced.call.end({ kind: "user" });

    const off = makeConversation({ canAvatar: true });
    await off.call.begin();
    const ws4 = off.mainSocket();
    ws4.open();
    ready(ws4, "off");
    expect(views(ws4)).toEqual([false]);
    off.call.end({ kind: "user" });
  });

  it("opens /avatar/ws only while visible, syncs frames by audio clock, logs first-frame offset, clears cleanly within 300 ms, and falls back after >1s stall", async () => {
    const env = makeConversation({ canAvatar: true });
    await env.call.begin();
    const ws = env.mainSocket();
    ws.open();

    ws.json({
      type: "ready",
      protocol: 2,
      features: ["target", "reply", AVATAR_FEATURE],
      input_rate: 16000,
      output_rate: 24000,
      avatar: { state: "starting", token: "calltok123" },
    });

    // Not visible yet -> nothing said until the stage reports (or AVATAR_VIEW_WAIT_MS), no video socket open.
    expect(env.call.getSnapshot().avatarNegotiated).toBe(true);
    expect(env.videoSockets).toHaveLength(0);
    expect(ws.texts().filter((m) => m.type === "avatar_view")).toHaveLength(0);

    // Surface becomes visible -> sends avatar_view{on:true} and opens /avatar/ws?call=calltok123.
    env.call.setAvatarSurface("main", true, null, null);
    expect(ws.texts().at(-1)).toEqual({ type: "avatar_view", on: true });
    expect(env.videoSockets).toHaveLength(1);
    expect(env.videoSockets[0]!.url).toContain("/avatar/ws?call=calltok123");
    const vws = env.videoSockets[0]!;
    vws.open();

    // Avatar transitions to live. Still orb fallback before first frame.
    ws.json({ type: "avatar", state: "live" });
    expect(env.call.getSnapshot().avatarShowing).toBe(false);

    // Reply 1: Opus audio arrives, plus two H.264 video frames (100 ms & 200 ms).
    ws.json({ type: "reply", state: "start" });
    ws.bin(makeOpusFrame(1, 100_000, new Uint8Array([0xfc, 1, 2])));
    expect(env.audio.playedFloat).toHaveLength(1);
    expect(env.audio.playedFloat[0]!.stamp).toEqual({ gen: 1, ptsUs: 100_000 });

    vws.bin(makeVideoFrame(AVATAR_VIDEO_KEYFRAME_FLAG, 1, 100_000, SYNTHETIC_KEY_AU));
    vws.bin(makeVideoFrame(0x00, 1, 200_000, SYNTHETIC_DELTA_AU));

    // Audio playhead is at 115 ms -> frame at 100 ms displays (offset -15 ms), frame at 200 ms stays held.
    env.audio.currentPlayhead = { gen: 1, ptsUs: 115_000 };
    env.call.tickAvatar();
    expect(env.call.getSnapshot().avatarShowing).toBe(true);
    expect(env.call.avatarPendingFrames).toBe(1);
    // Drawn VideoFrame is closed immediately (no leaks!).
    expect(env.decodedPics[0]!.closed).toBe(true);
    expect(env.decodedPics[1]!.closed).toBe(false);
    expect(env.logs.some((l) => /avatar reply gen=1 first frame audio=115ms offset=-15ms/.test(l))).toBe(true);

    // Clear generation 1 -> flushes audio, Opus decoder, and queued video frame immediately with nothing left over.
    const clearStart = env.clock.now;
    ws.json({ type: "clear", gen: 1 });
    expect(env.audio.clears).toBe(1);
    expect(env.opusResets).toBe(1);
    expect(env.call.avatarPendingFrames).toBe(0);
    expect(env.decodedPics[1]!.closed).toBe(true);

    // Late Opus & video frames from cut generation 1 are dropped cleanly.
    ws.bin(makeOpusFrame(1, 240_000, new Uint8Array([0xfc, 3])));
    expect(env.audio.playedFloat).toHaveLength(1);
    vws.bin(makeVideoFrame(0x00, 1, 240_000, SYNTHETIC_DELTA_AU));
    expect(env.call.avatarPendingFrames).toBe(0);
    expect(env.decodedPics.at(-1)!.closed).toBe(true);

    // No idle frame arrives within 300 ms -> falls back to idle orb look within 300 ms and logs clear->idle!
    env.clock.advance(AVATAR_CLEAR_IDLE_MS);
    expect(env.clock.now - clearStart).toBe(AVATAR_CLEAR_IDLE_MS);
    expect(env.call.getSnapshot().avatarShowing).toBe(false);
    expect(env.logs.some((l) => /avatar clear->idle 300ms/.test(l))).toBe(true);

    // Idle frame (gen 0) arrives -> video smoothly resumes once idle pacing lag passes.
    vws.bin(makeVideoFrame(AVATAR_VIDEO_KEYFRAME_FLAG, 0, 500_000, SYNTHETIC_KEY_AU));
    env.clock.advance(80);
    env.call.tickAvatar();
    expect(env.call.getSnapshot().avatarShowing).toBe(true);

    // Frames stop for > 1 s -> falls back to orb.
    env.clock.advance(AVATAR_STALL_MS + 100);
    expect(env.call.getSnapshot().avatarShowing).toBe(false);

    // Voice only -> kept on the device, sends avatar_view{on:false}, closes video socket & decoder.
    env.call.setAvatarMode("voice");
    expect(env.persistedMode).toBe("voice");
    expect(env.call.getSnapshot().avatarMode).toBe("voice");
    expect(env.call.getSnapshot().avatarEnabled).toBe(false);
    expect(ws.texts().at(-1)).toEqual({ type: "avatar_view", on: false });
    expect(vws.closed).toBe(true);
    expect(env.videoDecClosed).toBe(1);

    // Full screen -> opens new video socket; prefers-reduced-motion closes it again and sends avatar_view{on:false}.
    env.call.setAvatarMode("full");
    expect(env.persistedMode).toBe("full");
    expect(env.videoSockets).toHaveLength(2);
    expect(ws.texts().at(-1)).toEqual({ type: "avatar_view", on: true });
    env.setReducedMotion(true);
    expect(ws.texts().at(-1)).toEqual({ type: "avatar_view", on: false });
    expect(env.videoSockets[1]!.closed).toBe(true);

    // End call -> closes Opus decoder and cleans up all resources.
    env.call.end({ kind: "user" });
    expect(env.opusDecClosed).toBe(1);
    expect(env.audio.stopped).toBe(true);
    await flush();
  });

  it("keeps /avatar/ws open when main view hides while PiP remains visible, and closes when both hide", async () => {
    const env = makeConversation({ canAvatar: true });
    await env.call.begin();
    const ws = env.mainSocket();
    ws.open();
    ws.json({
      type: "ready",
      protocol: 2,
      features: ["target", AVATAR_FEATURE],
      input_rate: 16000,
      output_rate: 24000,
      avatar: { state: "live", token: "pipcall" },
    });

    env.call.setAvatarSurface("main", true, null, null);
    expect(env.videoSockets).toHaveLength(1);
    env.call.setAvatarSurface("pip", true, null, null);
    env.call.setAvatarSurface("main", false, null, null);
    // Still open because PiP is visible!
    expect(env.videoSockets[0]!.closed).toBe(false);
    expect(ws.texts().filter((m) => m.type === "avatar_view")).toEqual([{ type: "avatar_view", on: true }]);

    // Closing PiP sends avatar_view{on:false} and closes /avatar/ws.
    env.call.setAvatarSurface("pip", false, null, null);
    expect(env.videoSockets[0]!.closed).toBe(true);
    expect(ws.texts().at(-1)).toEqual({ type: "avatar_view", on: false });
    env.call.end({ kind: "user" });
  });

  it("falls back to orb during 0x01 PCM replies and when avatar transitions to off", async () => {
    const env = makeConversation({ canAvatar: true });
    await env.call.begin();
    const ws = env.mainSocket();
    ws.open();
    ws.json({
      type: "ready",
      protocol: 2,
      features: ["target", "reply", AVATAR_FEATURE],
      input_rate: 16000,
      output_rate: 24000,
      avatar: { state: "live", token: "pcmfallback" },
    });
    env.call.setAvatarSurface("main", true, null, null);
    const vws = env.videoSockets[0]!;
    vws.open();

    // Idle video frame showing.
    vws.bin(makeVideoFrame(AVATAR_VIDEO_KEYFRAME_FLAG, 0, 100_000, SYNTHETIC_KEY_AU));
    env.clock.advance(80);
    env.call.tickAvatar();
    expect(env.call.getSnapshot().avatarShowing).toBe(true);

    // Hub falls back to 0x01 PCM for a reply -> orb shows and PCM reaches audio.play.
    ws.json({ type: "reply", state: "start" });
    ws.bin(makePcmFrame(new Uint8Array([1, 2, 3, 4])));
    expect(env.audio.playedPcm).toHaveLength(1);
    expect(env.call.getSnapshot().avatarShowing).toBe(false);

    // Avatar goes off -> closes video socket, stays on orb.
    ws.json({ type: "avatar", state: "off", reason: "lost" });
    expect(env.call.getSnapshot().avatarState).toBe("off");
    expect(vws.closed).toBe(true);
    env.call.end({ kind: "user" });
  });

  it("shows the avatar's poster named by ready and avatar frames, keeps it while a new one loads, and reuses it next call", async () => {
    resetAvatarPosterCache();
    const fetched: string[] = [];
    let serving: string | null = "p1";
    const released: string[] = [];
    const fetchPoster = async (): Promise<AvatarPosterFetch | null> => {
      fetched.push(serving ?? "none");
      return serving ? { blob: new Blob([serving]), version: serving } : null;
    };
    const decodePoster = async (blob: Blob) => {
      const v = await blob.text();
      return { url: `blob:${v}`, backdrop: `rgb(0 ${v.length} 0)`, release: () => released.push(v) };
    };
    const env = makeConversation({ canAvatar: true, fetchPoster, decodePoster });
    await env.call.begin();
    const ws = env.mainSocket();
    ws.open();
    ws.json({
      type: "ready", protocol: 2, features: ["target", "reply", AVATAR_FEATURE], input_rate: 16000, output_rate: 24000,
      avatar: { state: "starting", token: "postertok", poster: "p1" },
    });
    // Known, not decoded yet: no picture and no orb (the stage shows its plain backdrop).
    expect(env.call.getSnapshot().avatarPosterState).toBe("loading");
    expect(env.call.getSnapshot().avatarPoster).toBeNull();
    await flush();
    await flush();
    let snap = env.call.getSnapshot();
    expect(snap.avatarPosterState).toBe("ready");
    expect(snap.avatarPoster).toBe("blob:p1");
    expect(snap.avatarBackdrop).toBe("rgb(0 2 0)");
    expect(fetched).toEqual(["p1"]);

    // A new portrait at the service: the same state again with another poster; the old one shows until the new one is in.
    const stateLines = env.logs.filter((l) => l.includes("avatar state=")).length;
    serving = "p22";
    ws.json({ type: "avatar", state: "starting", poster: "p22" });
    expect(env.logs.filter((l) => l.includes("avatar state=")).length).toBe(stateLines);
    expect(env.call.getSnapshot().avatarPoster).toBe("blob:p1");
    expect(env.call.getSnapshot().avatarPosterState).toBe("ready");
    await flush();
    await flush();
    snap = env.call.getSnapshot();
    expect(snap.avatarPoster).toBe("blob:p22");
    expect(snap.avatarBackdrop).toBe("rgb(0 3 0)");

    // A state change naming the same poster fetches nothing.
    ws.json({ type: "avatar", state: "live", poster: "p22" });
    expect(fetched).toEqual(["p1", "p22"]);
    env.call.end({ kind: "user" });

    // The next call of the same extension shows the kept poster at once when its ready names it.
    const next = makeConversation({ canAvatar: true, fetchPoster, decodePoster });
    await next.call.begin();
    const ws2 = next.mainSocket();
    ws2.open();
    ws2.json({
      type: "ready", protocol: 2, features: ["target", AVATAR_FEATURE], input_rate: 16000, output_rate: 24000,
      avatar: { state: "starting", token: "again", poster: "p22" },
    });
    expect(next.call.getSnapshot().avatarPosterState).toBe("ready");
    expect(next.call.getSnapshot().avatarPoster).toBe("blob:p22");
    expect(fetched).toEqual(["p1", "p22"]);

    // A frame without a poster: none (the orb again), and the kept one is forgotten; a version the hub no longer has
    // fails to the orb.
    ws2.json({ type: "avatar", state: "off", reason: "lost" });
    expect(next.call.getSnapshot().avatarPosterState).toBe("none");
    expect(next.call.getSnapshot().avatarPoster).toBeNull();
    serving = null;
    ws2.json({ type: "avatar", state: "off", reason: "lost", poster: "p333" });
    await flush();
    await flush();
    expect(next.call.getSnapshot().avatarPosterState).toBe("failed");
    expect(next.call.getSnapshot().avatarPoster).toBeNull();
    next.call.end({ kind: "user" });

    // So a third call naming the old version loads it afresh instead of showing a removed portrait.
    serving = "p22";
    const third = makeConversation({ canAvatar: true, fetchPoster, decodePoster });
    await third.call.begin();
    const ws4 = third.mainSocket();
    ws4.open();
    ws4.json({
      type: "ready", protocol: 2, features: ["target", AVATAR_FEATURE], input_rate: 16000, output_rate: 24000,
      avatar: { state: "starting", token: "third", poster: "p22" },
    });
    expect(third.call.getSnapshot().avatarPosterState).toBe("loading");
    await flush();
    await flush();
    expect(third.call.getSnapshot().avatarPoster).toBe("blob:p22");
    expect(fetched).toEqual(["p1", "p22", "none", "p22"]);
    third.call.end({ kind: "user" });

    // An older extension (no poster in ready) and a page without the fetch: no poster at all.
    const old = makeConversation({ canAvatar: true });
    await old.call.begin();
    const ws3 = old.mainSocket();
    ws3.open();
    ws3.json({
      type: "ready", protocol: 2, features: ["target", AVATAR_FEATURE], input_rate: 16000, output_rate: 24000,
      avatar: { state: "starting", token: "old", poster: "p22" },
    });
    expect(old.call.getSnapshot().avatarPosterState).toBe("none");
    old.call.end({ kind: "user" });
    resetAvatarPosterCache();
  });

  it("fades the last picture out before clearing it, and fills letterbox bars with the video's own backdrop", async () => {
    const env = makeConversation({ canAvatar: true });
    await env.call.begin();
    const ws = env.mainSocket();
    ws.open();
    ws.json({
      type: "ready", protocol: 2, features: ["target", "reply", AVATAR_FEATURE], input_rate: 16000, output_rate: 24000,
      avatar: { state: "live", token: "fade" },
    });
    const ops: string[] = [];
    const ctx = {
      fillStyle: "",
      clearRect: () => ops.push("clear"),
      fillRect: () => ops.push(`fill ${ctx.fillStyle}`),
      drawImage: () => ops.push("draw"),
    };
    const canvas = { width: 0, height: 0, getContext: () => ctx, getBoundingClientRect: () => ({ width: 100, height: 100 }) } as unknown as HTMLCanvasElement;
    env.call.setAvatarSurface("main", true, canvas, null);
    const vws = env.videoSockets[0]!;
    vws.open();
    vws.bin(makeVideoFrame(AVATAR_VIDEO_KEYFRAME_FLAG, 0, 100_000, SYNTHETIC_KEY_AU));
    env.clock.advance(80);
    env.call.tickAvatar();
    expect(env.call.getSnapshot().avatarShowing).toBe(true);
    expect(ops).toEqual(["clear", "draw"]);

    // A stall: showing goes off at once (the stage fades the canvas out), the picture is cleared only after the fade.
    ops.length = 0;
    env.clock.advance(AVATAR_STALL_MS + 100);
    expect(env.call.getSnapshot().avatarShowing).toBe(false);
    expect(ops).toEqual([]);
    env.clock.advance(AVATAR_FADE_MS);
    expect(ops).toEqual(["clear"]);
    env.call.end({ kind: "user" });

    // A 16:9 picture in the square: the bars are the backdrop colour, not empty.
    ops.length = 0;
    drawPictureAspectFit(canvas, new FakePicture("wide", 640, 360), null, "rgb(1 2 3)");
    expect(ops).toEqual(["clear", "fill rgb(1 2 3)", "draw"]);
    // No colour known: the tile's own background, never see-through bars over what is under the canvas.
    ops.length = 0;
    const tile = { parentElement: null };
    const inTile = { ...canvas, getContext: () => ctx, getBoundingClientRect: () => ({ width: 100, height: 100 }), width: 200, height: 200, parentElement: tile } as unknown as HTMLCanvasElement;
    const win = { devicePixelRatio: 2, getComputedStyle: (el: unknown) => ({ backgroundColor: el === tile ? "rgb(4, 5, 6)" : "rgba(0, 0, 0, 0)" }) } as unknown as Window;
    drawPictureAspectFit(inTile, new FakePicture("wide", 640, 360), win, null);
    expect(ops).toEqual(["clear", "fill rgb(4, 5, 6)", "draw"]);
    ops.length = 0;
    drawPictureAspectFit(canvas, new FakePicture("square", 512, 512), null, "rgb(1 2 3)");
    expect(ops).toEqual(["clear", "draw"]);
  });

  it("fills a non-square video's bars with the poster's colour when the video's own edge cannot be read", async () => {
    resetAvatarPosterCache();
    const env = makeConversation({
      canAvatar: true,
      pictureSize: [640, 360],
      fetchPoster: async () => ({ blob: new Blob(["p1"]), version: "p1" }),
      decodePoster: async () => ({ url: "blob:p1", backdrop: "rgb(9, 9, 9)", release: () => {} }),
    });
    await env.call.begin();
    const ws = env.mainSocket();
    ws.open();
    ws.json({
      type: "ready", protocol: 2, features: ["target", "reply", AVATAR_FEATURE], input_rate: 16000, output_rate: 24000,
      avatar: { state: "live", token: "wide", poster: "p1" },
    });
    await flush();
    await flush();
    expect(env.call.getSnapshot().avatarPosterState).toBe("ready");
    const ops: string[] = [];
    const ctx = { fillStyle: "", clearRect: () => ops.push("clear"), fillRect: () => ops.push(`fill ${ctx.fillStyle}`), drawImage: () => ops.push("draw") };
    const canvas = { width: 0, height: 0, getContext: () => ctx, getBoundingClientRect: () => ({ width: 100, height: 100 }) } as unknown as HTMLCanvasElement;
    env.call.setAvatarSurface("main", true, canvas, null);
    const vws = env.videoSockets[0]!;
    vws.open();
    vws.bin(makeVideoFrame(AVATAR_VIDEO_KEYFRAME_FLAG, 0, 100_000, SYNTHETIC_KEY_AU));
    env.clock.advance(80);
    env.call.tickAvatar();
    expect(env.call.getSnapshot().avatarShowing).toBe(true);
    expect(ops).toEqual(["clear", "fill rgb(9, 9, 9)", "draw"]);
    env.call.end({ kind: "user" });
    resetAvatarPosterCache();
  });

  it("logs clear->idle promptly when an idle frame arrives before 300 ms", async () => {
    const env = makeConversation({ canAvatar: true });
    await env.call.begin();
    const ws = env.mainSocket();
    ws.open();
    ws.json({
      type: "ready",
      protocol: 2,
      features: ["target", "reply", AVATAR_FEATURE],
      input_rate: 16000,
      output_rate: 24000,
      avatar: { state: "live", token: "fastidle" },
    });
    env.call.setAvatarSurface("main", true, null, null);
    const vws = env.videoSockets[0]!;
    vws.open();

    vws.bin(makeVideoFrame(AVATAR_VIDEO_KEYFRAME_FLAG, 1, 100_000, SYNTHETIC_KEY_AU));
    env.audio.currentPlayhead = { gen: 1, ptsUs: 100_000 };
    env.call.tickAvatar();
    expect(env.call.getSnapshot().avatarShowing).toBe(true);

    ws.json({ type: "clear", gen: 1 });
    env.clock.advance(80);
    vws.bin(makeVideoFrame(AVATAR_VIDEO_KEYFRAME_FLAG, 0, 220_000, SYNTHETIC_KEY_AU));
    env.call.tickAvatar(); // starts idle clock on first frame arrival (as rAF does within 16 ms)
    env.clock.advance(40);
    env.call.tickAvatar();
    expect(env.call.getSnapshot().avatarShowing).toBe(true);
    expect(env.decodedPics.at(-1)!.closed).toBe(true);
    expect(env.logs.some((l) => /avatar clear->idle 120ms/.test(l))).toBe(true);
    env.call.end({ kind: "user" });
  });

  it("runs the codec probe only after microphone permission and model resolution finish", async () => {
    const order: string[] = [];
    let releaseMic!: () => void;
    const micReady = new Promise<void>((resolve) => {
      releaseMic = resolve;
    });
    const audio: VoiceAudio = {
      async start() {
        order.push("mic-start");
        await micReady;
        order.push("mic-done");
      },
      setInputRate() {},
      setMuted() {},
      play() {},
      clear() {},
      cue() {},
      levels: () => ({ input: 0, output: 0 }),
      cancelsEcho: true,
      stop() {},
    };
    const sockets: FakeSocket[] = [];
    const call = new VoiceConversation({
      mid: "m1",
      sid: "s1",
      extensionID: "voice",
      deps: {
        audio: () => audio,
        resolveModel: async () => {
          order.push("model");
          return { ok: true, model: "gpt" };
        },
        voice: () => undefined,
        session: () => undefined,
        socketURL: () => "ws://127.0.0.1/api/v1/extensions/voice/ws",
        openSocket: (url) => {
          const s = new FakeSocket(url);
          sockets.push(s);
          return s;
        },
        probe: async () => 503,
        now: () => 0,
        setTimer: () => 1,
        clearTimer: () => {},
        probeAvatar: async () => {
          order.push("probe");
          return true;
        },
      },
    });

    const starting = call.begin();
    // While the mic prompt is open, probeAvatar must not have started yet.
    await Promise.resolve();
    expect(order).toEqual(["mic-start"]);
    releaseMic();
    await starting;
    expect(order).toEqual(["mic-start", "mic-done", "model", "probe"]);
    call.end({ kind: "user" });
  });
});

describe("signed socket compatibility for /avatar/ws?call=", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    resetSignedURLCache();
  });

  it("signs `/api/v1/extensions/voice/avatar/ws?call=<token>` cleanly without colliding with ?token=", async () => {
    const origLocation = globalThis.location;
    Object.defineProperty(globalThis, "location", {
      configurable: true,
      value: { href: "https://hub.example.com/", protocol: "https:", host: "hub.example.com" },
    });
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          urls: ["/api/v1/extensions/voice/avatar/ws?call=abc123def&sig=v1.payload.mac"],
          expires_at: new Date(Date.now() + 60_000).toISOString(),
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );
    try {
      const url = avatarVideoSocketURL({ protocol: "https:", host: "hub.example.com" }, "", "/extensions", "voice", "abc123def");
      const signed = await signSocketURL(url, { token: "dev-token" });
      expect(signed).toBe("wss://hub.example.com/api/v1/extensions/voice/avatar/ws?call=abc123def&sig=v1.payload.mac");
      const body = JSON.parse(String(fetchSpy.mock.calls[0]?.[1]?.body));
      expect(body).toEqual({ urls: ["/api/v1/extensions/voice/avatar/ws?call=abc123def"] });
      expect(new URL(signed).searchParams.get("call")).toBe("abc123def");
      expect(new URL(signed).searchParams.has("token")).toBe(false);
    } finally {
      Object.defineProperty(globalThis, "location", { configurable: true, value: origLocation });
    }
  });
});
