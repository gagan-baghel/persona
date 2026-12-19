// On-device Mac meeting transcription controller tests: bridge detection, PUT /recordings/{id} device-mode creation,
// POST /recordings/{id}/live batching / gap recovery / retries (matching iOS MeetingLive), and complete+ended_at upload.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { DesktopBridge, DesktopMeetingTranscriptionEvent } from "../../../lib/desktop-types";
import { desktopMeetingTranscriptionSupported, DeviceMeetingController, MAX_LIVE_BATCH, normalizeMeetingLanguage, type LiveSegment } from "./device-recorder";
import type { Recording } from "./recorder";

const settle = async () => {
  for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0));
};

function createBridgeMock(supported = true) {
  let listener: ((event: DesktopMeetingTranscriptionEvent) => void) | null = null;
  const startedWith: Array<{ readonly lang?: string } | undefined> = [];
  const pausedCalls: boolean[] = [];
  let stopCount = 0;
  let cancelCount = 0;
  let startResult: { readonly ok: boolean; readonly error?: "not-allowed" | "speech-denied" | "audio-capture" | "model-unavailable" | "unavailable" | "failed" } = { ok: true };

  const bridge: Partial<DesktopBridge> = {
    version: 1,
    platform: "darwin",
    deviceName: "Persona desktop",
    meetingTranscribeSupported: () => supported,
    startMeetingTranscription: vi.fn(async (opts) => {
      startedWith.push(opts);
      return startResult;
    }),
    pauseMeetingTranscription: vi.fn((paused: boolean) => {
      pausedCalls.push(paused);
    }),
    stopMeetingTranscription: vi.fn(() => {
      stopCount += 1;
    }),
    cancelMeetingTranscription: vi.fn(() => {
      cancelCount += 1;
    }),
    onMeetingTranscriptionEvent: vi.fn((cb: (event: DesktopMeetingTranscriptionEvent) => void) => {
      listener = cb;
      return () => {
        if (listener === cb) listener = null;
      };
    }),
  };

  return {
    bridge: bridge as DesktopBridge,
    emit: (event: DesktopMeetingTranscriptionEvent) => listener?.(event),
    hasListener: () => listener !== null,
    startedWith,
    pausedCalls,
    get stopCount() {
      return stopCount;
    },
    get cancelCount() {
      return cancelCount;
    },
    setStartResult: (r: typeof startResult) => {
      startResult = r;
    },
  };
}

function createHarness() {
  const uploads: Array<{ id: string; body: Record<string, unknown>; opts?: { keepalive?: boolean } }> = [];
  const livePosts: Array<{ id: string; body: { from: number; segments: LiveSegment[] } }> = [];
  const timers: Array<{ id: number; f: () => void; ms: number; cleared: boolean }> = [];
  let nextTimerId = 1;
  let clockNow = 1_764_000_000_000;
  const serverLive: LiveSegment[] = [];

  const openAudio = vi.fn(async () => {
    throw new Error("hub audio must not open in device mode");
  });
  const openSocket = vi.fn(() => {
    throw new Error("hub websocket must not open in device mode");
  });
  const upload = vi.fn(async (id: string, body: Record<string, unknown>, opts?: { keepalive?: boolean }) => {
    uploads.push({ id, body, opts });
    return { transcription: "device" };
  });
  const postLive = vi.fn(async (id: string, body: { from: number; segments: LiveSegment[] }) => {
    livePosts.push({ id, body });
    const fresh = body.segments.slice(Math.min(Math.max(0, serverLive.length - body.from), body.segments.length));
    serverLive.push(...fresh);
    return { next: serverLive.length, attendance: "notes", fed: 0 };
  });

  const deps = {
    openAudio,
    openSocket,
    upload,
    postLive,
    now: () => clockNow,
    uuid: () => "0d3c2b1a-0000-4000-8000-000000000042",
    setTimer: (f: () => void, ms: number) => {
      const entry = { id: nextTimerId++, f, ms, cleared: false };
      timers.push(entry);
      return entry.id;
    },
    clearTimer: (id: unknown) => {
      const entry = timers.find((t) => t.id === id);
      if (entry) entry.cleared = true;
    },
  };

  return {
    deps,
    uploads,
    livePosts,
    timers,
    serverLive,
    advanceNow: (ms: number) => {
      clockNow += ms;
    },
  };
}

beforeEach(() => vi.resetModules());
afterEach(() => vi.unstubAllGlobals());

describe("desktop meeting transcription detection and language normalization", () => {
  it("detects desktop meeting bridge availability strictly", () => {
    expect(desktopMeetingTranscriptionSupported(undefined)).toBe(false);
    expect(desktopMeetingTranscriptionSupported({ version: 1 } as DesktopBridge)).toBe(false);
    expect(desktopMeetingTranscriptionSupported(createBridgeMock(false).bridge)).toBe(false);
    expect(desktopMeetingTranscriptionSupported(createBridgeMock(true).bridge)).toBe(true);
  });

  it("normalizes Chinese and default locales", () => {
    expect(normalizeMeetingLanguage("zh-Hans-CN")).toBe("zh-CN");
    expect(normalizeMeetingLanguage("zh")).toBe("zh-CN");
    expect(normalizeMeetingLanguage("zh-Hant-TW")).toBe("zh-TW");
    expect(normalizeMeetingLanguage("en-US")).toBe("en-US");
    expect(normalizeMeetingLanguage("")).toBe("zh-CN");
  });
});

describe("device-mode meeting recorder", () => {
  it("creates a device-mode recording, streams lines to POST /live, and finishes with complete + ended_at", async () => {
    const mock = createBridgeMock(true);
    vi.stubGlobal("window", {
      personaDesktop: mock.bridge,
      addEventListener: () => {},
      removeEventListener: () => {},
    });
    vi.stubGlobal("navigator", { language: "zh-Hans" });

    const h = createHarness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);

    await r.startRecording("mic", "Mac端上转写自测", "device");
    expect(h.deps.openAudio).not.toHaveBeenCalled();
    expect(h.deps.openSocket).not.toHaveBeenCalled();
    expect(h.uploads).toHaveLength(1);
    expect(h.uploads[0].body).toMatchObject({
      device: "computer",
      kind: "meeting",
      transcription: "device",
      room: { attendance: "notes" },
      title: "Mac端上转写自测",
      language: "zh-CN",
      segments: [],
      bookmarks: [],
      complete: false,
    });
    expect(h.uploads[0].body.ended_at).toBeUndefined();
    expect(mock.startedWith).toEqual([{ lang: "zh-CN" }]);
    expect(r.recording()?.phase).toBe("starting");

    mock.emit({ type: "ready" });
    expect(r.recording()?.phase).toBe("recording");
    expect(r.recording()?.transcription).toBe("device");
    expect(r.recording()?.link).toBe("live");

    mock.emit({ type: "level", rms: 0.62 });
    expect(r.meterLevel.current).toBe(0.62);

    mock.emit({ type: "interim", start: 0.2, end: 1.4, text: "大家好，今天讨论" });
    expect(r.recording()?.interim).toEqual({ start: 0.2, text: "大家好，今天讨论" });

    mock.emit({ type: "line", start: 0.2, end: 2.8, text: "大家好，今天讨论端上转写方案。" });
    await settle();
    expect(r.recording()?.interim).toBeNull();
    expect(r.recording()?.lines).toEqual([{ start: 0.2, text: "大家好，今天讨论端上转写方案。", n: 0 }]);
    expect(h.livePosts).toEqual([
      {
        id: "0d3c2b1a-0000-4000-8000-000000000042",
        body: { from: 0, segments: [{ start: 0.2, end: 2.8, text: "大家好，今天讨论端上转写方案。" }] },
      },
    ]);

    r.pauseRecording(true);
    expect(mock.pausedCalls).toEqual([true]);
    expect(r.recording()?.phase).toBe("paused");
    expect(r.meterLevel.current).toBe(0);

    r.pauseRecording(false);
    expect(mock.pausedCalls).toEqual([true, false]);
    expect(r.recording()?.phase).toBe("recording");

    r.bookmark();
    expect(r.recording()?.bookmarks).toEqual([2.8]);

    // Stop waits for trailing finalized sentence + ended, flushes /live, then PUT complete:true + ended_at.
    h.advanceNow(5_000);
    const stopping = r.stopRecording();
    expect(mock.stopCount).toBe(1);
    mock.emit({ type: "line", start: 3.1, end: 5.4, text: "音频完全留在本机。" });
    mock.emit({ type: "ended" });
    await stopping;

    expect(mock.hasListener()).toBe(false);
    expect(r.recording()?.phase).toBe("ended");
    expect(h.serverLive).toEqual([
      { start: 0.2, end: 2.8, text: "大家好，今天讨论端上转写方案。" },
      { start: 3.1, end: 5.4, text: "音频完全留在本机。" },
    ]);
    expect(h.livePosts.at(-1)).toEqual({
      id: "0d3c2b1a-0000-4000-8000-000000000042",
      body: { from: 1, segments: [{ start: 3.1, end: 5.4, text: "音频完全留在本机。" }] },
    });
    const finalUpload = h.uploads.at(-1)!.body;
    expect(finalUpload).toMatchObject({
      device: "computer",
      kind: "meeting",
      transcription: "device",
      room: { attendance: "notes" },
      complete: true,
      duration: 5.4,
      bookmarks: [{ at: 2.8, label: "" }],
      segments: [
        { start: 0.2, end: 2.8, text: "大家好，今天讨论端上转写方案。" },
        { start: 3.1, end: 5.4, text: "音频完全留在本机。" },
      ],
    });
    expect(typeof finalUpload.ended_at).toBe("string");
  });

  it("handles 409 live_gap, 409 not_attending re-upload, network backoff, and 200-line batching", async () => {
    const mock = createBridgeMock(true);
    vi.stubGlobal("window", {
      personaDesktop: mock.bridge,
      addEventListener: () => {},
      removeEventListener: () => {},
    });
    const h = createHarness();
    const r = await import("./recorder");

    // 1) 409 not_attending -> re-uploads PUT /recordings/{id}, then retries POST /live
    // 2) 409 live_gap with next: 0 -> rewinds to next and resends
    // 3) 503 -> marks link down, retries after backoff timer
    let attempt = 0;
    h.deps.postLive.mockImplementation(async (id, body) => {
      h.livePosts.push({ id, body });
      attempt += 1;
      if (attempt === 1) throw Object.assign(new Error("not attending"), { status: 409, code: "not_attending" });
      if (attempt === 2) throw Object.assign(new Error("live gap"), { status: 409, code: "live_gap", body: { code: "live_gap", next: 0 } });
      if (attempt === 3) throw Object.assign(new Error("unavailable"), { status: 503, code: "kb_unavailable" });
      const fresh = body.segments.slice(Math.min(Math.max(0, h.serverLive.length - body.from), body.segments.length));
      h.serverLive.push(...fresh);
      return { next: h.serverLive.length, attendance: "notes", fed: 0 };
    });

    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "Retry test", "device");
    mock.emit({ type: "ready" });
    mock.emit({ type: "line", start: 1, end: 2, text: "第一句。" });
    await settle();

    // After attempt 1 (not_attending -> PUT #2), attempt 2 (live_gap), attempt 3 (503 -> link down + 2s backoff timer)
    expect(h.uploads).toHaveLength(2);
    expect(r.recording()?.link).toBe("down");
    const retryTimer = h.timers.find((t) => !t.cleared && t.ms === 2_000)!;
    expect(retryTimer).toBeDefined();
    retryTimer.f();
    await settle();
    expect(r.recording()?.link).toBe("live");
    expect(h.serverLive).toEqual([{ start: 1, end: 2, text: "第一句。" }]);

    // Batching: emit 205 more lines rapidly while holding the first post so the next send batches at MAX_LIVE_BATCH (200) + 5.
    let releaseBatch: (() => void) | null = null;
    const batches: Array<{ from: number; count: number }> = [];
    h.deps.postLive.mockImplementation(async (_id, body) => {
      batches.push({ from: body.from, count: body.segments.length });
      if (batches.length === 1) {
        await new Promise<void>((res) => {
          releaseBatch = res;
        });
      }
      h.serverLive.push(...body.segments);
      return { next: h.serverLive.length, attendance: "notes", fed: 0 };
    });

    mock.emit({ type: "line", start: 2, end: 3, text: "占位触发发送。" });
    for (let i = 0; i < MAX_LIVE_BATCH + 5; i++) {
      mock.emit({ type: "line", start: 4 + i, end: 5 + i, text: `第 ${i + 1} 句。` });
    }
    releaseBatch!();
    await settle();
    expect(batches).toEqual([
      { from: 1, count: 1 },
      { from: 2, count: MAX_LIVE_BATCH },
      { from: 2 + MAX_LIVE_BATCH, count: 5 },
    ]);
  });

  it("maps native helper start failures cleanly and cancels on page leave", async () => {
    const mock = createBridgeMock(true);
    vi.stubGlobal("window", {
      personaDesktop: mock.bridge,
      addEventListener: () => {},
      removeEventListener: () => {},
    });
    const h = createHarness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);

    await r.startRecording("mic", "", "device");
    mock.emit({ type: "error", code: "model-unavailable", message: "no zh-CN model" });
    expect(r.recording()).toMatchObject({ phase: "failed", error: "model_unavailable" });

    r.clearRecording();
    mock.setStartResult({ ok: true });
    await r.startRecording("mic", "Leave test", "device");
    mock.emit({ type: "ready" });
    mock.emit({ type: "line", start: 0, end: 2, text: "离开前的一句。" });
    await settle();
    r.leaveRecording();
    expect(mock.cancelCount).toBe(1);
    expect(h.uploads.at(-1)?.opts).toEqual({ keepalive: true });
    const leaveBody = h.uploads.at(-1)?.body as Record<string, unknown>;
    // pagehide keepalive is a lightweight complete marker: segment/bookmark arrays are empty (the line already
    // reached the hub via POST /live, which is the source of truth for device minutes).
    expect(leaveBody).toMatchObject({ complete: true, transcription: "device" });
    expect(leaveBody.segments).toEqual([]);
    expect(leaveBody.bookmarks).toEqual([]);
    expect(h.livePosts.at(-1)?.body.segments).toEqual([{ start: 0, end: 2, text: "离开前的一句。" }]);
  });

  it("fails with model_unavailable and cancels the helper when ready never arrives", async () => {
    const mock = createBridgeMock(true);
    vi.stubGlobal("window", {
      personaDesktop: mock.bridge,
      addEventListener: () => {},
      removeEventListener: () => {},
    });
    const h = createHarness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);

    await r.startRecording("mic", "Slow first-run assets", "device");
    expect(r.recording()?.phase).toBe("starting");
    const readyTimer = h.timers.find((t) => t.ms === 120_000 && !t.cleared);
    expect(readyTimer).toBeDefined();
    readyTimer!.f();
    await settle();

    expect(r.recording()).toMatchObject({ phase: "failed", error: "model_unavailable", link: "down" });
    expect(mock.cancelCount).toBe(1);
    expect(mock.hasListener()).toBe(false);
    expect(h.uploads[0]?.body).toMatchObject({ complete: false, transcription: "device" });
  });

  it("cancelStartingRecording returns to the quick start without an error and cancels the helper once", async () => {
    const mock = createBridgeMock(true);
    vi.stubGlobal("window", {
      personaDesktop: mock.bridge,
      addEventListener: () => {},
      removeEventListener: () => {},
    });
    const h = createHarness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);

    await r.startRecording("mic", "Cancel me", "device");
    expect(r.recording()?.phase).toBe("starting");
    r.cancelStartingRecording();
    expect(r.recording()).toMatchObject({ phase: "failed", error: null });
    expect(mock.cancelCount).toBe(1);
    expect(mock.hasListener()).toBe(false);

    // Starting again disposes the failed controller; dispose must not issue a second helper cancel.
    await r.startRecording("mic", "Second try", "device");
    expect(mock.cancelCount).toBe(1);
    expect(r.recording()?.phase).toBe("starting");
  });

  it("cancels a late-starting helper, skips readyTimer, and preserves clean cancel state when cancelled mid-start", async () => {
    const mock = createBridgeMock(true);
    let resolveStart!: (res: { ok: boolean; error?: "unavailable" }) => void;
    (mock.bridge.startMeetingTranscription as ReturnType<typeof vi.fn>).mockImplementationOnce(
      () => new Promise((res) => { resolveStart = res; }),
    );
    vi.stubGlobal("window", {
      personaDesktop: mock.bridge,
      addEventListener: () => {},
      removeEventListener: () => {},
    });
    const h = createHarness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);

    const starting = r.startRecording("mic", "Cancel mid-start", "device");
    await settle();
    expect(r.recording()?.phase).toBe("starting");

    r.cancelStartingRecording();
    expect(mock.cancelCount).toBe(1);
    expect(r.recording()).toMatchObject({ phase: "failed", error: null });

    resolveStart({ ok: true });
    await starting;

    // Late start resolution must cancel the newly started native engine and must not leak a 120s readyTimer.
    expect(mock.cancelCount).toBe(2);
    expect(h.timers.filter((t) => !t.cleared && t.ms === 120_000)).toEqual([]);
    expect(r.recording()).toMatchObject({ phase: "failed", error: null });

    // Late start failure after cancel must not overwrite the clean cancelled state with an error banner.
    r.clearRecording();
    (mock.bridge.startMeetingTranscription as ReturnType<typeof vi.fn>).mockImplementationOnce(
      () => new Promise((res) => { resolveStart = res; }),
    );
    const starting2 = r.startRecording("mic", "Cancel before failure", "device");
    await settle();
    r.cancelStartingRecording();
    resolveStart({ ok: false, error: "unavailable" });
    await starting2;
    expect(r.recording()).toMatchObject({ phase: "failed", error: null });

    // Rejected initial upload after cancel must not overwrite the clean cancelled state either.
    r.clearRecording();
    let rejectUpload!: (err: Error) => void;
    h.deps.upload.mockImplementationOnce(() => new Promise((_res, rej) => { rejectUpload = rej; }));
    const starting3 = r.startRecording("mic", "Cancel before upload fails", "device");
    r.cancelStartingRecording();
    rejectUpload(new Error("network down"));
    await starting3;
    expect(r.recording()).toMatchObject({ phase: "failed", error: null });
  });

  it("does not arm readyTimer after ready arrives before startMeetingTranscription resolves and clears stop flush timer", async () => {
    const mock = createBridgeMock(true);
    let resolveStart!: (res: { ok: boolean }) => void;
    (mock.bridge.startMeetingTranscription as ReturnType<typeof vi.fn>).mockImplementationOnce(
      () => new Promise((res) => { resolveStart = res; }),
    );
    vi.stubGlobal("window", {
      personaDesktop: mock.bridge,
      addEventListener: () => {},
      removeEventListener: () => {},
    });
    const h = createHarness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);

    const starting = r.startRecording("mic", "Early ready", "device");
    await settle();
    mock.emit({ type: "ready" });
    expect(r.recording()?.phase).toBe("recording");

    resolveStart({ ok: true });
    await starting;
    expect(h.timers.filter((t) => !t.cleared && t.ms === 120_000)).toEqual([]);

    const stopping = r.stopRecording();
    mock.emit({ type: "line", start: 0, end: 1, text: "Final sentence." });
    mock.emit({ type: "ended" });
    await stopping;
    expect(h.timers.filter((t) => !t.cleared && t.ms === 4_000)).toEqual([]);
  });

  it("bounds repeated 409 live_gap recoveries and falls back to backoff retry", async () => {
    const mock = createBridgeMock(true);
    vi.stubGlobal("window", {
      personaDesktop: mock.bridge,
      addEventListener: () => {},
      removeEventListener: () => {},
    });
    const h = createHarness();
    let liveAttempts = 0;
    h.deps.postLive.mockImplementation(async () => {
      liveAttempts += 1;
      if (liveAttempts > 10) throw Object.assign(new Error("gone"), { status: 410 });
      throw Object.assign(new Error("live gap"), { status: 409, code: "live_gap", body: { code: "live_gap", next: 0 } });
    });

    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "Gap loop test", "device");
    mock.emit({ type: "ready" });
    mock.emit({ type: "line", start: 0, end: 1, text: "Loop guard." });
    await settle();

    expect(liveAttempts).toBe(3);
    expect(r.recording()?.link).toBe("down");
    expect(h.timers.find((t) => !t.cleared && t.ms === 2_000)).toBeDefined();
  });

  it("bounds repeated 409 not_attending re-uploads and honors stop from recovery upload", async () => {
    const mock = createBridgeMock(true);
    vi.stubGlobal("window", {
      personaDesktop: mock.bridge,
      addEventListener: () => {},
      removeEventListener: () => {},
    });
    const h = createHarness();
    let liveAttempts = 0;
    h.deps.postLive.mockImplementation(async () => {
      liveAttempts += 1;
      if (liveAttempts > 10) throw Object.assign(new Error("gone"), { status: 410 });
      throw Object.assign(new Error("not attending"), { status: 409, code: "not_attending" });
    });

    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "Not attending loop", "device");
    mock.emit({ type: "ready" });
    mock.emit({ type: "line", start: 0, end: 1, text: "First." });
    await settle();

    // Initial upload + at most 1 recovery re-upload, then backoff instead of spinning forever.
    expect(liveAttempts).toBe(2);
    expect(h.uploads).toHaveLength(2);
    expect(r.recording()?.link).toBe("down");
    expect(h.timers.find((t) => !t.cleared && t.ms === 2_000)).toBeDefined();

    // Recovery upload returning { stop: true } notifies endedElsewhere and stops live retries.
    const endedElsewhere = vi.fn();
    let state: ReturnType<typeof r.recording> = null;
    const h2 = createHarness();
    let uploads2 = 0;
    h2.deps.upload.mockImplementation(async (id, body, opts) => {
      h2.uploads.push({ id, body, opts });
      uploads2 += 1;
      return uploads2 === 1 ? { transcription: "device" } : { transcription: "device", stop: true };
    });
    let live2 = 0;
    h2.deps.postLive.mockImplementation(async () => {
      live2 += 1;
      throw Object.assign(new Error("not attending"), { status: 409, code: "not_attending" });
    });
    const ctrl = new DeviceMeetingController(
      {
        setInitial: (rec) => { state = rec; },
        patch: (p) => { if (state) state = { ...state, ...p }; },
        meter: () => {},
        state: () => state,
        guard: () => {},
        endedElsewhere,
      },
      {
        bridge: () => mock.bridge,
        upload: h2.deps.upload,
        postLive: h2.deps.postLive,
        now: h2.deps.now,
        uuid: h2.deps.uuid,
        setTimer: h2.deps.setTimer,
        clearTimer: h2.deps.clearTimer,
      },
    );
    await ctrl.start("Stopped elsewhere");
    mock.emit({ type: "ready" });
    mock.emit({ type: "line", start: 0, end: 1, text: "Stopped." });
    await settle();

    expect(endedElsewhere).toHaveBeenCalledTimes(1);
    expect(live2).toBe(1);
  });

  it("clears stop wait timer and skips post-disposal cancel, upload, and patch when disposed during stop()", async () => {
    const mock = createBridgeMock(true);
    const h = createHarness();
    let state: Recording | null = null;
    const getState = (): Recording | null => state;
    const patches: Array<Record<string, unknown>> = [];
    const ctrl = new DeviceMeetingController(
      {
        setInitial: (rec) => { state = rec; },
        patch: (p) => {
          patches.push(p as Record<string, unknown>);
          if (state) state = { ...state, ...p };
        },
        meter: () => {},
        state: getState,
        guard: () => {},
      },
      {
        bridge: () => mock.bridge,
        upload: h.deps.upload,
        postLive: h.deps.postLive,
        now: h.deps.now,
        uuid: h.deps.uuid,
        setTimer: h.deps.setTimer,
        clearTimer: h.deps.clearTimer,
      },
    );

    await ctrl.start("Dispose during stop");
    mock.emit({ type: "ready" });
    expect(getState()?.phase).toBe("recording");

    const stopping = ctrl.stop();
    expect(mock.stopCount).toBe(1);
    const stopWaitTimer = h.timers.find((t) => t.ms === 3_500 && !t.cleared);
    expect(stopWaitTimer).toBeDefined();

    // Disposing while waiting for native ended must clear the 3.5s timer, settle stop(), and not cancel/upload/patch.
    const uploadsBefore = h.uploads.length;
    const patchesBefore = patches.length;
    ctrl.dispose();
    expect(stopWaitTimer!.cleared).toBe(true);

    // Even if the timer callback were triggered, it must not call cancelMeetingTranscription.
    stopWaitTimer!.f();
    await stopping;

    expect(mock.cancelCount).toBe(0);
    expect(h.uploads).toHaveLength(uploadsBefore);
    expect(patches.slice(patchesBefore)).toEqual([]);
  });
});
