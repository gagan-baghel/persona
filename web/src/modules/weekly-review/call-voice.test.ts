// Cancellation and dictation stop-lifecycle regression tests for browserVoice() (call-voice.ts).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const dictation = vi.hoisted(() => ({
  instances: [] as Array<{
    cb: { ready: () => void; text: (t: string) => void; level: (n: number) => void; error: (e: string) => void; done: () => void };
    start: ReturnType<typeof vi.fn>;
    stop: ReturnType<typeof vi.fn>;
    cancel: ReturnType<typeof vi.fn>;
  }>,
}));
const apiMock = vi.hoisted(() => ({
  api: vi.fn(async (_path: string) => ({ to_seq: 10, items: [] as unknown[] })),
  queueToSession: vi.fn(() => ({ sent: Promise.resolve(true) })),
}));

vi.mock("../../lib/api", () => ({
  api: apiMock.api,
  sessionPath: (mid: string, sid: string) => `/machines/${mid}/sessions/${sid}`,
}));

vi.mock("../../lib/outbox", () => ({
  queueToSession: apiMock.queueToSession,
}));

vi.mock("../../views/chat/dictation-hub", () => ({
  HubDictationSession: class {
    start = vi.fn(async () => {});
    stop = vi.fn();
    cancel = vi.fn();
    constructor(readonly cb: (typeof dictation.instances)[number]["cb"]) {
      dictation.instances.push(this);
    }
  },
}));

import { browserVoice } from "./call-voice";

beforeEach(() => {
  vi.useFakeTimers();
  dictation.instances = [];
  apiMock.api.mockReset().mockResolvedValue({ to_seq: 10, items: [] });
  apiMock.queueToSession.mockReset().mockReturnValue({ sent: Promise.resolve(true) });
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("browserVoice cancellation and dictation finalization", () => {
  it("settles say() immediately on cut() without speechSynthesis and clears its fallback timer", async () => {
    vi.stubGlobal("speechSynthesis", undefined);
    const v = browserVoice({ language: "en", muted: () => false });
    let resolved = false;
    const p = v.say("A sentence long enough to hold the fallback timer for several seconds.").then(() => {
      resolved = true;
    });
    await Promise.resolve();
    expect(resolved).toBe(false);
    v.cut();
    await Promise.resolve();
    await Promise.resolve();
    expect(resolved).toBe(true);
    await p;
    expect(vi.getTimerCount()).toBe(0);
  });

  it("settles say() immediately on cut() even when speechSynthesis.cancel() emits no end/error event", async () => {
    const cancel = vi.fn();
    const speak = vi.fn();
    vi.stubGlobal("SpeechSynthesisUtterance", class {
      lang = "";
      voice: unknown = null;
      onend: (() => void) | null = null;
      onerror: (() => void) | null = null;
      constructor(readonly text: string) {}
    });
    vi.stubGlobal("speechSynthesis", {
      getVoices: () => [],
      speak,
      cancel,
    });
    const v = browserVoice({ language: "en", muted: () => false });
    let resolved = false;
    const p = v.say("First sentence. Second sentence.").then(() => {
      resolved = true;
    });
    await Promise.resolve();
    expect(speak).toHaveBeenCalledTimes(1);
    expect(resolved).toBe(false);
    v.cut();
    await Promise.resolve();
    await Promise.resolve();
    expect(cancel).toHaveBeenCalledTimes(1);
    expect(resolved).toBe(true);
    await p;
  });

  it("cancels a muted hear() pause immediately on cut() and clears its timer", async () => {
    vi.stubGlobal("speechSynthesis", undefined);
    const v = browserVoice({ language: "en", muted: () => true });
    let settled: string | null | undefined;
    const p = v.hear(6000).then((res) => {
      settled = res;
    });
    await Promise.resolve();
    expect(settled).toBeUndefined();
    v.cut();
    await Promise.resolve();
    expect(settled).toBeNull();
    await p;
    expect(vi.getTimerCount()).toBe(0);
  });

  it("calls session.stop() only once while waiting for dictation done after speech pauses", async () => {
    vi.stubGlobal("speechSynthesis", undefined);
    const v = browserVoice({ language: "en", muted: () => false });
    const p = v.hear(3000);
    expect(dictation.instances).toHaveLength(1);
    const session = dictation.instances[0]!;
    session.cb.ready();
    session.cb.text("when does the beta ship");

    // Advance past SPOKEN_MS (1300ms) and across several 200ms watch intervals before done arrives.
    vi.advanceTimersByTime(2400);
    expect(session.stop).toHaveBeenCalledTimes(1);

    session.cb.done();
    expect(await p).toBe("when does the beta ship");
    expect(vi.getTimerCount()).toBe(0);
  });

  it("aborts ask() polling immediately on cut() and clears its timer without extra fetches", async () => {
    vi.stubGlobal("speechSynthesis", undefined);
    const v = browserVoice({ machineId: "m1", conversationId: "c1", language: "en", muted: () => false });
    let result: string | null | undefined;
    const p = v.ask("when does the beta ship?").then((res) => {
      result = res;
    });
    // Let initial latest-items fetch and queueToSession settle into the poll sleep.
    for (let i = 0; i < 6; i++) await Promise.resolve();
    expect(apiMock.api).toHaveBeenCalledTimes(1);
    expect(result).toBeUndefined();

    v.cut();
    for (let i = 0; i < 4; i++) await Promise.resolve();
    expect(result).toBeNull();
    await p;
    expect(vi.getTimerCount()).toBe(0);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(apiMock.api).toHaveBeenCalledTimes(1);
  });

  it("aborts ask() polling immediately on close() without issuing a post-close fetch", async () => {
    vi.stubGlobal("speechSynthesis", undefined);
    const v = browserVoice({ machineId: "m1", conversationId: "c1", language: "en", muted: () => false });
    let result: string | null | undefined;
    const p = v.ask("who owns release notes?").then((res) => {
      result = res;
    });
    for (let i = 0; i < 6; i++) await Promise.resolve();
    expect(apiMock.api).toHaveBeenCalledTimes(1);

    v.close();
    for (let i = 0; i < 4; i++) await Promise.resolve();
    expect(result).toBeNull();
    await p;
    expect(vi.getTimerCount()).toBe(0);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(apiMock.api).toHaveBeenCalledTimes(1);
  });
});
