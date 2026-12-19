// A meeting recorded in this browser (docs/web/web.md "Meetings"): created by a hub-mode upload from a computer, its
// sound sent as 100 ms PCM16 frames once the hub is ready (from where the hub says), the hub's captions and sentences
// shown, a reconnect sending again what the hub lacks, and the end told on the socket and in a complete upload. A hub
// that would not transcribe it fails the start.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { KeptChunk, KeptMeeting, KeptSound } from "./kept-sound";
import type { MeetingAudio } from "./recorder-audio";

function memoryKept() {
  const chunks = new Map<string, KeptChunk[]>();
  const rows = new Map<string, KeptMeeting>();
  const kept: KeptSound = {
    save: async (m) => void rows.set(m.id, m),
    add: async (id, c) => void chunks.set(id, [...(chunks.get(id) ?? []).filter((x) => x.at !== c.at), c].sort((a, b) => a.at - b.at)),
    read: async (id, from = -Infinity, to = Infinity) => (chunks.get(id) ?? []).filter((c) => c.at >= from && c.at < to),
    bounds: async (id) => {
      const all = chunks.get(id) ?? [];
      return all.length ? { first: all[0].at, end: all.at(-1)!.at + all.at(-1)!.pcm.length / 16_000, count: all.length } : null;
    },
    drop: async (id, before) => void chunks.set(id, (chunks.get(id) ?? []).filter((c) => c.at > before - 1)),
    remove: async (id, from, to) => void chunks.set(id, (chunks.get(id) ?? []).filter((c) => c.at < from || c.at >= to)),
    forget: async (id) => {
      chunks.delete(id);
      rows.delete(id);
    },
    meetings: async () => [...rows.values()],
  };
  return { kept, chunks, rows, seconds: (id: string) => (chunks.get(id) ?? []).map((c) => c.at) };
}

/** Lets the kept writes and sends settle. */
const settle = async () => {
  for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0));
};

type Sock = { binaryType: string; readyState: number; onopen: ((e: unknown) => void) | null; onmessage: ((e: { data: unknown }) => void) | null; onclose: ((e: unknown) => void) | null; sent: (string | ArrayBuffer)[]; url: string; send(d: string | ArrayBuffer): void; close: ReturnType<typeof vi.fn<() => void>> };

function harness(transcription = "hub") {
  const sockets: Sock[] = [];
  const uploads: Record<string, unknown>[] = [];
  const timers: { f: () => void; ms: number }[] = [];
  let frame: ((pcm: Int16Array, level: number) => void) | null = null;
  const shareEnded: (() => void)[] = [];
  const store = memoryKept();
  const log: string[] = [];
  const audio: MeetingAudio = {
    shared: false,
    start: async (f) => void (frame = f),
    pause: vi.fn(),
    onShareEnded: (cb) => void shareEnded.push(cb),
    close: vi.fn(),
  };
  const deps = {
    openAudio: vi.fn(async () => audio),
    socketURL: (id: string) => `ws://hub.example/api/v1/recordings/${id}/audio`,
    openSocket: (url: string) => {
      const s: Sock = { binaryType: "", readyState: 1, onopen: null, onmessage: null, onclose: null, sent: [], url, send: (d) => void s.sent.push(d), close: vi.fn<() => void>() };
      sockets.push(s);
      return s;
    },
    upload: vi.fn(async (_id: string, body: Record<string, unknown>, _opts?: { keepalive?: boolean }) => {
      uploads.push(body);
      log.push(`upload${body.complete ? " complete" : ""}`);
      return { transcription };
    }),
    kept: store.kept,
    uploadAudio: vi.fn(async (_id: string, at: number, pcm: Int16Array) => {
      log.push(`audio ${at}+${pcm.length / 16_000}`);
      return { gaps: [] as [number, number][] };
    }),
    locks: null as Pick<LockManager, "request"> | null,
    keep: vi.fn(async (_id: string, _reason: string) => ({ kept: true })),
    now: () => 1_764_000_000_000,
    uuid: () => "0d3c2b1a-0000-4000-8000-000000000001",
    setTimer: (f: () => void, ms: number) => timers.push({ f, ms }),
    clearTimer: () => {},
  };
  const speak = (seconds: number) => frame?.(new Int16Array(16_000 * seconds), 0.4);
  const say = (s: Sock, m: Record<string, unknown>) => s.onmessage?.({ data: JSON.stringify(m) });
  return { deps, sockets, uploads, timers, audio, shareEnded, speak, say, store, log };
}

beforeEach(() => vi.resetModules());
afterEach(() => vi.unstubAllGlobals());

describe("a meeting recorded in this browser", () => {
  it("tells the desktop app's tray once it records, paused or not, and nothing while it starts or once it ends (#21379)", async () => {
    const sent: { recording?: { name: string; paused: boolean } }[] = [];
    let pick: ((action: string) => void) | null = null;
    vi.stubGlobal("window", {
      personaDesktop: { setLive: (l: (typeof sent)[number]) => void sent.push(l), onLiveAction: (cb: (action: string) => void) => { pick = cb; return () => {}; } },
      addEventListener: () => {},
      removeEventListener: () => {},
    });
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    const starting = r.startRecording("mic", "产品周会");
    expect(r.recording()?.phase).toBe("starting");
    expect(sent.some((l) => l.recording)).toBe(false); // its Stop would do nothing yet
    await starting;
    expect(sent.at(-1)?.recording).toEqual({ name: "产品周会", paused: false });
    r.pauseRecording(true);
    expect(sent.at(-1)?.recording).toEqual({ name: "产品周会", paused: true });
    r.pauseRecording(false);
    // the island's Pause and Resume (#21418) act on it
    pick!("pause-recording");
    expect(r.recording()?.phase).toBe("paused");
    pick!("resume-recording");
    expect(r.recording()?.phase).toBe("recording");
    void r.stopRecording();
    expect(sent.at(-1)?.recording).toBeUndefined();
  });

  it("is created as a computer's hub-mode meeting and sends its sound once the hub is ready", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "产品周会");
    expect(h.deps.openAudio).toHaveBeenCalledWith("mic");
    expect(h.uploads[0]).toMatchObject({ device: "computer", kind: "meeting", transcription: "hub", title: "产品周会", complete: false, segments: [] });
    expect(r.recording()?.phase).toBe("recording");
    const s = h.sockets[0];
    expect(s.url).toContain("/api/v1/recordings/0d3c2b1a-0000-4000-8000-000000000001/audio");
    s.onopen?.({});
    expect(JSON.parse(s.sent[0] as string)).toMatchObject({ type: "start", at: 0 });
    h.speak(0.25); // before ready: held, not sent
    expect(s.sent.filter((d) => typeof d !== "string")).toHaveLength(0);
    h.say(s, { type: "ready", from: 0, gaps: [], next: 0 });
    const frames = s.sent.filter((d) => typeof d !== "string") as ArrayBuffer[];
    expect(frames).toHaveLength(2);
    expect(frames[0].byteLength).toBe(3200); // 100 ms of 16 kHz PCM16
    h.speak(0.1);
    expect(s.sent.filter((d) => typeof d !== "string")).toHaveLength(3);
    expect(r.recording()?.seconds).toBeCloseTo(0.3);
  });

  it("keeps the level out of the state and tells the page once a frame is whole, not every block it hears", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    let told = 0;
    r.subscribeRecording(() => told++);
    h.speak(0.05); // half a frame
    expect(r.meterLevel.current).toBe(0.4);
    expect(told).toBe(0);
    h.speak(0.05);
    expect(told).toBe(1);
    expect(r.recording()?.seconds).toBeCloseTo(0.1);
    r.pauseRecording(true);
    expect(r.meterLevel.current).toBe(0);
  });

  it("shows the hub's captions as they settle and its sentences in their place", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    const s = h.sockets[0];
    h.say(s, { type: "ready", from: 0, gaps: [], next: 0 });
    h.say(s, { type: "interim", start: 1, text: "导出功能" });
    expect(r.recording()?.interim?.text).toBe("导出功能");
    h.say(s, { type: "interim", start: 5, text: "文档要不要" });
    expect(r.recording()?.lines.map((l) => l.text)).toEqual(["导出功能"]);
    h.say(s, { type: "line", n: 0, start: 1, end: 4, text: "导出功能这周先上线。" });
    h.say(s, { type: "line", n: 0, start: 1, end: 4, text: "导出功能这周先上线。" });
    expect(r.recording()?.lines.map((l) => l.text)).toEqual(["导出功能这周先上线。"]);
    h.say(s, { type: "problem", code: "upstream_busy" });
    expect(r.recording()?.problem).toBe("upstream_busy");
    h.say(s, { type: "problem", code: null });
    expect(r.recording()?.problem).toBeNull();
  });

  it("reconnects and sends again from where the hub says it lacks the sound", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    const first = h.sockets[0];
    h.say(first, { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(1);
    first.onclose?.({});
    expect(r.recording()?.link).toBe("down");
    const retry = h.timers.find((t) => t.ms === 1_000)!;
    retry.f();
    const second = h.sockets[1];
    second.onopen?.({});
    h.say(second, { type: "ready", from: 0.5, gaps: [], next: 0 });
    expect(second.sent.filter((d) => typeof d !== "string")).toHaveLength(5); // 0.5 s → 1.0 s
    expect(r.recording()?.link).toBe("live");
  });

  it("after a link down past the minute kept, seeks to the oldest sound held before sending it", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    const first = h.sockets[0];
    h.say(first, { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(1);
    first.onclose?.({});
    h.speak(70); // 71 s in all; the last 60 are kept, from 11.0
    h.timers.find((t) => t.ms === 1_000)!.f();
    const second = h.sockets[1];
    second.onopen?.({});
    h.say(second, { type: "ready", from: 1, gaps: [], next: 0 });
    const after = second.sent.slice(1);
    expect(JSON.parse(after[0] as string)).toEqual({ type: "seek", at: 11 });
    expect(after.slice(1).filter((d) => typeof d !== "string")).toHaveLength(600);
  });

  it("sends from the hub's own sample when it already has part of a frame", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    const s = h.sockets[0];
    s.onopen?.({});
    h.speak(0.3);
    h.say(s, { type: "ready", from: 0.15, gaps: [], next: 0 });
    const frames = s.sent.filter((d) => typeof d !== "string") as ArrayBuffer[];
    expect(frames.map((f) => f.byteLength)).toEqual([1600, 3200]); // 0.15 → 0.2, then 0.2 → 0.3
    expect(s.sent.some((d) => typeof d === "string" && d.includes("seek"))).toBe(false);
  });

  it("keeps every second on this computer until the hub's ack passes it", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "Weekly sync");
    const id = r.recording()!.id;
    h.say(h.sockets[0], { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(3.5);
    await settle();
    expect(h.store.seconds(id)).toEqual([0, 1, 2]); // the half second goes in once whole, or at the end
    expect(h.store.rows.get(id)).toMatchObject({ title: "Weekly sync", ended: false });
    h.say(h.sockets[0], { type: "ack", at: 2.2 });
    await settle();
    expect(h.store.seconds(id)).toEqual([2]);
  });

  it("after a long outage sends the stretch skipped from what is kept, and drops nothing past it until then", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    const id = r.recording()!.id;
    h.say(h.sockets[0], { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(1);
    h.sockets[0].onclose?.({});
    h.speak(70);
    h.timers.find((t) => t.ms === 1_000)!.f();
    const second = h.sockets[1];
    second.onopen?.({});
    h.say(second, { type: "ready", from: 1, gaps: [], next: 0 }); // the minute kept in memory runs from 11
    h.say(second, { type: "ack", at: 71 });
    await settle();
    expect(h.log.filter((l) => l.startsWith("audio"))).toEqual(["audio 1+10"]);
    h.say(second, { type: "ack", at: 71 });
    await settle();
    expect(h.store.seconds(id)).toEqual([]);
  });

  it("sends the hub's own gaps from what is kept", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    h.speak(5);
    await settle();
    h.say(h.sockets[0], { type: "ready", from: 5, gaps: [[1, 2.5]], next: 0 });
    await settle();
    expect(h.log.filter((l) => l.startsWith("audio"))).toEqual(["audio 1+1.5"]);
  });

  it("ends: what is kept goes up before the complete upload, and is forgotten", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    const id = r.recording()!.id;
    h.say(h.sockets[0], { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(2.5);
    await r.stopRecording();
    expect(h.log.slice(-2)).toEqual(["audio 0+2.5", "upload complete"]);
    expect(h.store.rows.size).toBe(0);
    expect(h.store.seconds(id)).toEqual([]);
    expect(r.finishingMeetings()).toEqual([]);
  });

  it("ends with the hub out of reach: kept, said to be waiting, and finished once it answers", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "Weekly sync");
    const id = r.recording()!.id;
    h.speak(2);
    h.deps.uploadAudio.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    await r.stopRecording();
    expect(r.recording()?.phase).toBe("ended");
    expect(h.store.rows.get(id)).toMatchObject({ ended: true, seconds: 2 });
    expect(r.finishingMeetings()).toEqual([{ id, title: "Weekly sync", state: "waiting", seconds: 0 }]);
    await r.finishKeptMeetings();
    expect(r.finishingMeetings()).toEqual([{ id, title: "Weekly sync", state: "sent", seconds: 0 }]);
    expect(h.store.rows.size).toBe(0);
    r.dismissFinishing(id);
    expect(r.finishingMeetings()).toEqual([]);
  });

  it("a tab closing with the hub holding all of it ends the meeting now and keeps nothing", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    const id = r.recording()!.id;
    const s = h.sockets[0];
    h.say(s, { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(2);
    await settle();
    r.leaveRecording();
    await settle();
    expect(JSON.parse(s.sent.at(-1) as string)).toEqual({ type: "end", at: 2 });
    expect(h.deps.upload.mock.calls.at(-1)?.[2]).toEqual({ keepalive: true });
    expect(h.uploads.at(-1)).toMatchObject({ complete: true });
    expect(h.store.rows.size).toBe(0);
    expect(h.store.seconds(id)).toEqual([]);
  });

  it("a tab closing while the link is down leaves the meeting uncompleted, kept for later", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    const id = r.recording()!.id;
    h.say(h.sockets[0], { type: "ready", from: 0, gaps: [], next: 0 });
    h.sockets[0].onclose?.({});
    h.speak(2.5);
    r.leaveRecording();
    await settle();
    expect(h.uploads.some((u) => u.complete)).toBe(false);
    expect(h.store.rows.get(id)).toMatchObject({ ended: true });
    expect(h.store.seconds(id)).toEqual([0, 1, 2]);
  });

  it("finishes a meeting a closed tab cut off, not one another tab may still be recording", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    const now = h.deps.now();
    const row = (id: string, savedAt: number): KeptMeeting => ({ id, title: id, source: "mic", startedAt: "2026-12-02T10:00:00.000Z", seconds: 1, bookmarks: [], language: "en", ended: false, savedAt });
    await h.store.kept.save(row("cut-off", now - 20 * 60_000));
    await h.store.kept.add("cut-off", { at: 0, pcm: new Int16Array(16_000) });
    await h.store.kept.save(row("other-tab", now - 60_000));
    await r.finishKeptMeetings();
    expect(r.finishingMeetings().map((f) => [f.id, f.state])).toEqual([["cut-off", "sent"]]);
    expect([...h.store.rows.keys()]).toEqual(["other-tab"]);
    expect(h.uploads.at(-1)).toMatchObject({ complete: true, title: "cut-off" });
  });

  it("ends: the socket's end at the recording's second, then a complete upload", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    const s = h.sockets[0];
    h.say(s, { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(2);
    r.bookmark();
    await r.stopRecording();
    expect(JSON.parse(s.sent.at(-1) as string)).toEqual({ type: "end", at: 2 });
    expect(h.uploads.at(-1)).toMatchObject({ complete: true, duration: 2, bookmarks: [{ at: 2, label: "" }] });
    expect(h.audio.close).toHaveBeenCalled();
    expect(r.recording()?.phase).toBe("ended");
  });

  it("fails the start where the hub would not transcribe it, and closes the microphone", async () => {
    const h = harness("device");
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    expect(r.recording()).toMatchObject({ phase: "failed", error: "not_hub" });
    expect(h.audio.close).toHaveBeenCalled();
    expect(h.sockets).toHaveLength(0);
  });

  it("says why when the browser would not give the microphone", async () => {
    const h = harness();
    h.deps.openAudio.mockRejectedValueOnce(Object.assign(new Error("denied"), { name: "NotAllowedError" }));
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("tab", "");
    expect(r.recording()).toMatchObject({ phase: "failed", error: "not_allowed" });
  });
});

// #22551, #22594: any device or tab can end it through the hub; it ends here as after the page's End.
describe("ended elsewhere through the hub", () => {
  async function recording(h: ReturnType<typeof harness>) {
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "");
    const s = h.sockets[0];
    s.onopen?.({});
    h.say(s, { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(1.5);
    return { r, s };
  }

  it("ends on the socket's stop: the end, what is kept, the complete upload, and says it was ended elsewhere", async () => {
    const h = harness();
    const { r, s } = await recording(h);
    h.say(s, { type: "stop" });
    await settle();
    expect(s.sent.filter((d) => typeof d === "string").map((d) => JSON.parse(d as string).type)).toContain("end");
    expect(h.audio.close).toHaveBeenCalled();
    expect(h.uploads.at(-1)).toMatchObject({ complete: true });
    expect(r.recording()).toMatchObject({ phase: "ended", endedElsewhere: true });
    expect(r.finishingMeetings()).toEqual([]);
  });

  it("ends when the hub ended it (recording_stopped), dropping sound the hub takes no more", async () => {
    const h = harness();
    h.deps.uploadAudio.mockRejectedValue(Object.assign(new Error("stopped"), { status: 409, code: "recording_stopped" }));
    const { r, s } = await recording(h);
    h.say(s, { type: "error", code: "recording_stopped", fatal: true });
    await settle();
    expect(r.recording()).toMatchObject({ phase: "ended", endedElsewhere: true, error: null });
    expect(h.store.seconds("0d3c2b1a-0000-4000-8000-000000000001")).toEqual([]);
    expect(r.finishingMeetings()).toEqual([]); // nothing left waiting to be sent
  });

  it("ends when an upload's 200 says stop (its socket down)", async () => {
    const h = harness();
    const { r } = await recording(h);
    h.deps.upload.mockImplementation(async (_id: string, body: Record<string, unknown>) => {
      h.uploads.push(body);
      return { transcription: "hub", stop: true } as never;
    });
    h.timers.find((x) => x.ms === 30_000)!.f(); // the 30-second upload
    await settle();
    expect(r.recording()).toMatchObject({ phase: "ended", endedElsewhere: true });
  });

  it("ends when another tab of this browser asks (the hub too old to end it)", async () => {
    const h = harness();
    const { r } = await recording(h);
    const { MEETINGS_CHANNEL } = await import("./meeting-parts");
    const other = new BroadcastChannel(MEETINGS_CHANNEL);
    other.postMessage({ type: "end", id: "someone-else" });
    other.postMessage({ type: "end", id: "0d3c2b1a-0000-4000-8000-000000000001" });
    other.close();
    await vi.waitFor(() => expect(r.recording()).toMatchObject({ phase: "ended", endedElsewhere: true }));
  });

  it("shows the hub's reminder until Keep Recording tells the hub, and drops it when it ends (#22603)", async () => {
    const h = harness();
    const { r, s } = await recording(h);
    h.say(s, { type: "reminder", reason: "quiet", minutes: 20 });
    expect(r.recording()?.reminder).toEqual({ reason: "quiet", minutes: 20 });
    h.say(s, { type: "reminder", reason: "loud", minutes: 5 }); // a reason this page does not know: none
    expect(r.recording()?.reminder).toEqual({ reason: "quiet", minutes: 20 });
    r.keepRecording();
    expect(r.recording()?.reminder).toBeNull();
    expect(h.deps.keep).toHaveBeenCalledWith("0d3c2b1a-0000-4000-8000-000000000001", "quiet");
    h.say(s, { type: "reminder", reason: "long", minutes: 180 });
    await r.stopRecording();
    expect(r.recording()?.reminder).toBeNull();
  });

  it("holds the page's own reload for a new build while it records, and lets go once it ends", async () => {
    const h = harness();
    const nv = await import("../../../lib/new-version");
    const { r } = await recording(h);
    expect(nv.reloadHeld()).toBeTruthy();
    await r.stopRecording();
    expect(nv.reloadHeld()).toBeUndefined();
  });
});

describe("socket teardown and stale cross-recording guards (#29203)", () => {
  it("closes the socket when a meeting ends and does not send start on a late-opening connecting socket", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "First");
    const s1 = h.sockets[0];
    s1.onopen?.({});
    h.say(s1, { type: "ready", from: 0, gaps: [], next: 0 });
    await r.stopRecording();
    expect(s1.close).toHaveBeenCalledTimes(1);

    // A socket still connecting (readyState === 0) is closed on stop and never sends start if onopen fires late.
    let seq = 1;
    h.deps.uuid = () => `0d3c2b1a-0000-4000-8000-00000000000${++seq}`;
    await r.startRecording("mic", "Second");
    const s2 = h.sockets[1];
    s2.readyState = 0;
    await r.stopRecording();
    expect(s2.close).toHaveBeenCalledTimes(1);
    s2.onopen?.({});
    expect(s2.sent).toEqual([]);
  });

  it("ignores messages and late onopen from replaced sockets across reconnects and new recordings", async () => {
    const h = harness();
    let seq = 0;
    h.deps.uuid = () => `0d3c2b1a-0000-4000-8000-00000000000${++seq}`;
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "First");
    const first = h.sockets[0];
    first.onopen?.({});
    h.say(first, { type: "ready", from: 0, gaps: [], next: 0 });

    // Reconnect replaces `first` with `second`; late traffic on `first` must be ignored.
    first.onclose?.({});
    h.timers.find((t) => t.ms === 1_000)!.f();
    const second = h.sockets[1];
    second.onopen?.({});
    h.say(second, { type: "ready", from: 0, gaps: [], next: 0 });

    const beforeSent = first.sent.length;
    first.onopen?.({});
    expect(first.sent.length).toBe(beforeSent);
    expect(first.close).toHaveBeenCalled();

    h.say(first, { type: "interim", start: 1, text: "stale interim" });
    h.say(first, { type: "line", n: 99, start: 1, end: 2, text: "stale line" });
    h.say(first, { type: "problem", code: "upstream_busy" });
    h.say(first, { type: "reminder", reason: "quiet", minutes: 30 });
    h.say(first, { type: "stop" });
    h.say(first, { type: "error", code: "failed", fatal: true });
    await settle();
    expect(r.recording()).toMatchObject({
      phase: "recording",
      lines: [],
      interim: null,
      problem: null,
      error: null,
      link: "live",
    });
    expect(r.recording()?.reminder).toBeUndefined();
    expect(r.recording()?.endedElsewhere).toBeUndefined();

    // Start a second meeting directly from ended without clearRecording(); messages from meeting #1's socket cannot affect #2.
    await r.stopRecording();
    await r.startRecording("mic", "Second");
    const third = h.sockets[2];
    third.onopen?.({});
    h.say(third, { type: "ready", from: 0, gaps: [], next: 0 });

    h.say(second, { type: "line", n: 1, start: 0, end: 1, text: "from meeting 1" });
    h.say(second, { type: "stop" });
    await settle();
    expect(r.recording()).toMatchObject({
      id: "0d3c2b1a-0000-4000-8000-000000000002",
      phase: "recording",
      lines: [],
    });
    expect(r.recording()?.endedElsewhere).toBeUndefined();
  });

  it("does not let an in-flight fillHoles from an earlier recording mutate holes, drop kept sound, or release filling of a new recording", async () => {
    const h = harness();
    let seq = 0;
    h.deps.uuid = () => `0d3c2b1a-0000-4000-8000-00000000000${++seq}`;

    let resolveFirstFill!: (v: { gaps: [number, number][] }) => void;
    let resolveSecondFill!: (v: { gaps: [number, number][] }) => void;
    let blockedFirst = false;
    let blockedSecond = false;
    h.deps.uploadAudio.mockImplementation(async (id: string, at: number, pcm: Int16Array) => {
      h.log.push(`audio ${id.slice(-1)} ${at}+${pcm.length / 16_000}`);
      if (id.endsWith("1") && at === 0 && !blockedFirst) {
        blockedFirst = true;
        return await new Promise((res) => (resolveFirstFill = res));
      }
      if (id.endsWith("2") && at === 0 && !blockedSecond) {
        blockedSecond = true;
        return await new Promise((res) => (resolveSecondFill = res));
      }
      return { gaps: [] as [number, number][] };
    });

    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);

    // Meeting #1: record 2s and start an in-flight fillHoles for [0, 1].
    await r.startRecording("mic", "First");
    h.speak(2);
    await settle();
    h.say(h.sockets[0], { type: "ready", from: 2, gaps: [[0, 1]], next: 0 });
    await settle();
    expect(blockedFirst).toBe(true);

    // Stop meeting #1 (its stopRecording uploadAudio resolves immediately via default branch) and start meeting #2.
    await r.stopRecording();
    await r.startRecording("mic", "Second");
    const id2 = r.recording()!.id;
    h.speak(2);
    await settle();
    // Meeting #2 has the same hole [0, 1] and ack=2; its own fillHoles is now in-flight.
    h.say(h.sockets[1], { type: "ready", from: 2, gaps: [[0, 1]], next: 0 });
    h.say(h.sockets[1], { type: "ack", at: 2 });
    await settle();
    expect(blockedSecond).toBe(true);
    expect(h.store.seconds(id2)).toEqual([0, 1]);

    // Now Meeting #1's stale fillHoles finishes: it must NOT drop Meeting #2's kept audio or clear Meeting #2's `filling` lock.
    resolveFirstFill({ gaps: [] });
    await settle();
    expect(h.store.seconds(id2)).toEqual([0, 1]);

    // Triggering another ready on Meeting #2 while its fillHoles is still in-flight must NOT start a duplicate concurrent uploadAudio.
    const callsBefore = h.deps.uploadAudio.mock.calls.filter(([id]) => id === id2).length;
    h.say(h.sockets[1], { type: "ready", from: 2, gaps: [[0, 1]], next: 0 });
    await settle();
    expect(h.deps.uploadAudio.mock.calls.filter(([id]) => id === id2).length).toBe(callsBefore);

    // Now finish Meeting #2's fillHoles: kept audio is dropped cleanly.
    resolveSecondFill({ gaps: [] });
    await settle();
    expect(h.store.seconds(id2)).toEqual([]);
  });

  it("ignores stale periodic upload stop responses and share-ended callbacks from an earlier recording", async () => {
    const h = harness();
    let seq = 0;
    h.deps.uuid = () => `0d3c2b1a-0000-4000-8000-00000000000${++seq}`;
    h.deps.openAudio.mockImplementation(async () => ({ ...h.audio, shared: true, grab: async () => null }));

    let resolveStaleUpload!: (v: { transcription: string; stop?: boolean }) => void;
    let periodicTriggered = false;
    h.deps.upload.mockImplementation(async (id: string, body: Record<string, unknown>) => {
      h.uploads.push(body);
      if (id.endsWith("1") && !body.complete && periodicTriggered) {
        periodicTriggered = false;
        return await new Promise((res) => (resolveStaleUpload = res));
      }
      return { transcription: "hub" };
    });

    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);

    await r.startRecording("tab", "First");
    const firstShareEnded = h.shareEnded[0];
    periodicTriggered = true;
    h.timers.find((t) => t.ms === 30_000)!.f();

    await r.stopRecording();
    await r.startRecording("tab", "Second");
    expect(r.recording()).toMatchObject({ phase: "recording", shared: true, screen: true });

    // Meeting #1's stale upload returns stop: true and its share-ended fires.
    resolveStaleUpload({ transcription: "hub", stop: true });
    firstShareEnded();
    await settle();

    expect(r.recording()).toMatchObject({
      id: "0d3c2b1a-0000-4000-8000-000000000002",
      phase: "recording",
      shared: true,
      screen: true,
    });
    expect(r.recording()?.endedElsewhere).toBeUndefined();
  });
});

describe("page-leave complete/forget concurrency and audio.start rollback", () => {
  function fakeLocks() {
    const held = new Set<string>();
    const request: LockManager["request"] = (async (name: string, optionsOrCb: unknown, maybeCb?: unknown) => {
      const opts = typeof optionsOrCb === "function" ? undefined : (optionsOrCb as LockOptions | undefined);
      const cb = (typeof optionsOrCb === "function" ? optionsOrCb : maybeCb) as LockGrantedCallback<unknown>;
      if (held.has(name)) {
        if (opts?.ifAvailable) return await cb(null);
        throw new Error(`unexpected contention on ${name}`);
      }
      held.add(name);
      try {
        return await cb({ name, mode: opts?.mode ?? "exclusive" });
      } finally {
        held.delete(name);
      }
    }) as LockManager["request"];
    return { locks: { request }, held };
  }

  it("defers kept.forget until leaveRecording's complete upload resolves and keeps the lock while in flight", async () => {
    const h = harness();
    const { locks, held } = fakeLocks();
    h.deps.locks = locks;
    const forgetSpy = vi.spyOn(h.store.kept, "forget");

    let resolveComplete!: (v: { transcription: string }) => void;
    h.deps.upload.mockImplementation(async (_id: string, body: Record<string, unknown>) => {
      h.uploads.push(body);
      if (body.complete) {
        return await new Promise((res) => (resolveComplete = res));
      }
      return { transcription: "hub" };
    });

    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "Board review");
    const id = r.recording()!.id;
    const s = h.sockets[0];
    h.say(s, { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(2.5);
    await settle();

    r.leaveRecording();
    await settle();

    // Complete upload is still in flight: local row + flushed tail chunk must remain intact and locked.
    expect(h.deps.upload.mock.calls.at(-1)?.[2]).toEqual({ keepalive: true });
    expect(forgetSpy).not.toHaveBeenCalled();
    expect(h.store.rows.get(id)).toMatchObject({ title: "Board review", ended: true, seconds: 2.5 });
    expect(h.store.seconds(id)).toEqual([0, 1, 2]);
    expect(r.recording()?.phase).toBe("ending");
    expect(held.size).toBe(1);

    // Concurrent leave/stop/finishKeptMeetings must neither duplicate uploads nor touch the in-flight meeting.
    const uploadsBefore = h.uploads.length;
    r.leaveRecording();
    await r.stopRecording();
    await r.finishKeptMeetings();
    expect(h.uploads.length).toBe(uploadsBefore);
    expect(forgetSpy).not.toHaveBeenCalled();
    expect(h.store.rows.get(id)).toBeDefined();

    // Once the complete upload succeeds, kept audio is forgotten cleanly and the lock is released.
    resolveComplete({ transcription: "hub" });
    await settle();
    expect(forgetSpy).toHaveBeenCalledTimes(1);
    expect(h.store.rows.size).toBe(0);
    expect(h.store.seconds(id)).toEqual([]);
    expect(r.recording()?.phase).toBe("ended");
    expect(r.finishingMeetings()).toEqual([]);
    expect(held.size).toBe(0);
  });

  it("keeps meeting metadata and audio when leaveRecording's complete upload fails, then recovers via finishKeptMeetings", async () => {
    const h = harness();
    const { locks, held } = fakeLocks();
    h.deps.locks = locks;
    const forgetSpy = vi.spyOn(h.store.kept, "forget");

    let failOnce = true;
    h.deps.upload.mockImplementation(async (_id: string, body: Record<string, unknown>) => {
      h.uploads.push(body);
      if (body.complete && failOnce) {
        failOnce = false;
        throw new TypeError("Failed to fetch");
      }
      return { transcription: "hub" };
    });

    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "Design sync");
    const id = r.recording()!.id;
    const s = h.sockets[0];
    h.say(s, { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(2.5);
    await settle();

    r.leaveRecording();
    await settle();

    expect(forgetSpy).not.toHaveBeenCalled();
    expect(h.store.rows.get(id)).toMatchObject({ title: "Design sync", ended: true, seconds: 2.5 });
    expect(h.store.seconds(id)).toEqual([0, 1, 2]);
    expect(r.recording()?.phase).toBe("ended");
    expect(r.finishingMeetings()).toEqual([{ id, title: "Design sync", state: "waiting", seconds: 0 }]);
    expect(held.size).toBe(0);

    // Next recovery pass finishes uploading kept audio + complete and forgets it only then.
    await r.finishKeptMeetings();
    expect(forgetSpy).toHaveBeenCalledTimes(1);
    expect(h.store.rows.size).toBe(0);
    expect(h.store.seconds(id)).toEqual([]);
    expect(r.finishingMeetings()).toEqual([{ id, title: "Design sync", state: "sent", seconds: 0 }]);
  });

  it("forgets local copy on leaveRecording when the hub answers the complete upload with a permanent refusal", async () => {
    const h = harness();
    h.deps.upload.mockImplementation(async (_id: string, body: Record<string, unknown>) => {
      h.uploads.push(body);
      if (body.complete) throw Object.assign(new Error("stopped"), { status: 409, code: "recording_stopped" });
      return { transcription: "hub" };
    });

    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "Stopped elsewhere");
    const id = r.recording()!.id;
    h.say(h.sockets[0], { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(1);
    await settle();

    r.leaveRecording();
    await settle();

    expect(h.store.rows.size).toBe(0);
    expect(h.store.seconds(id)).toEqual([]);
    expect(r.recording()?.phase).toBe("ended");
    expect(r.finishingMeetings()).toEqual([]);
  });

  it("protects an in-flight stopRecording complete upload from concurrent leaveRecording and finishKeptMeetings", async () => {
    const h = harness();
    const { locks } = fakeLocks();
    h.deps.locks = locks;
    const forgetSpy = vi.spyOn(h.store.kept, "forget");

    let rejectStopComplete!: (err: Error) => void;
    let stopCompleteAttempted = false;
    h.deps.upload.mockImplementation(async (_id: string, body: Record<string, unknown>) => {
      h.uploads.push(body);
      if (body.complete && !stopCompleteAttempted) {
        stopCompleteAttempted = true;
        return await new Promise((_res, rej) => (rejectStopComplete = rej));
      }
      return { transcription: "hub" };
    });

    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "Q4 planning");
    const id = r.recording()!.id;
    h.say(h.sockets[0], { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(2);
    await settle();

    const stopping = r.stopRecording();
    await settle();
    expect(stopCompleteAttempted).toBe(true);
    expect(r.recording()?.phase).toBe("ending");

    // Pagehide and a concurrent recovery trigger arrive while complete is in flight.
    r.leaveRecording();
    await r.finishKeptMeetings();
    expect(h.uploads.filter((u) => u.complete)).toHaveLength(1);
    expect(forgetSpy).not.toHaveBeenCalled();
    expect(h.store.rows.get(id)).toMatchObject({ ended: true, seconds: 2 });

    // Network drops on the complete upload: kept record stays intact and waiting.
    rejectStopComplete(new TypeError("Failed to fetch"));
    await stopping;
    expect(forgetSpy).not.toHaveBeenCalled();
    expect(h.store.rows.get(id)).toMatchObject({ ended: true, seconds: 2 });
    expect(r.finishingMeetings()).toEqual([{ id, title: "Q4 planning", state: "waiting", seconds: 0 }]);

    // Subsequent retry succeeds and cleans up.
    await r.finishKeptMeetings();
    expect(forgetSpy).toHaveBeenCalledTimes(1);
    expect(h.store.rows.size).toBe(0);
    expect(r.finishingMeetings()).toEqual([{ id, title: "Q4 planning", state: "sent", seconds: 0 }]);
  });

  it("skips premature complete upload in stopRecording when uploading kept audio fails transiently", async () => {
    const h = harness();
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "Offline stop");
    const id = r.recording()!.id;
    h.speak(2);
    h.deps.uploadAudio.mockRejectedValueOnce(new TypeError("Failed to fetch"));

    await r.stopRecording();
    expect(h.uploads.some((u) => u.complete)).toBe(false);
    expect(h.store.rows.get(id)).toMatchObject({ ended: true, seconds: 2 });
    expect(r.finishingMeetings()).toEqual([{ id, title: "Offline stop", state: "waiting", seconds: 0 }]);

    await r.finishKeptMeetings();
    expect(h.uploads.filter((u) => u.complete)).toHaveLength(1);
    expect(h.store.rows.size).toBe(0);
  });

  it("releases an asynchronously granted Web Lock when stopRecording finishes before the lock callback runs", async () => {
    const h = harness();
    let grantCallback: (() => Promise<void>) | null = null;
    h.deps.locks = {
      request: ((_name: string, cb: () => Promise<void>) => {
        grantCallback = cb;
        return Promise.resolve();
      }) as LockManager["request"],
    };

    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    await r.startRecording("mic", "Fast stop");
    await r.stopRecording();

    expect(grantCallback).not.toBeNull();
    let settled = false;
    await grantCallback!().then(() => {
      settled = true;
    });
    expect(settled).toBe(true);
  });

  it("aborts cleanly when leaveRecording fires during starting and closes late-resolving audio", async () => {
    const h = harness();
    let resolveAudio!: (a: MeetingAudio) => void;
    h.deps.openAudio.mockImplementationOnce(() => new Promise((res) => (resolveAudio = res)));

    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);
    const starting = r.startRecording("mic", "Early exit");
    expect(r.recording()?.phase).toBe("starting");

    r.leaveRecording();
    expect(r.recording()).toMatchObject({ phase: "failed", error: null, link: "down" });

    resolveAudio(h.audio);
    await starting;
    expect(h.audio.close).toHaveBeenCalledTimes(1);
    expect(h.uploads).toHaveLength(0);
    expect(h.sockets).toHaveLength(0);
  });

  it("rolls back cleanly on async and sync audio.start failures without fake recording state or leaks, then recovers on retry", async () => {
    const beforeUnloadListeners = new Set<EventListenerOrEventListenerObject>();
    const sentTray: { recording?: { name: string; paused: boolean } }[] = [];
    vi.stubGlobal("window", {
      personaDesktop: { setLive: (l: (typeof sentTray)[number]) => void sentTray.push(l), onLiveAction: () => () => {} },
      addEventListener: (type: string, fn: EventListenerOrEventListenerObject) => {
        if (type === "beforeunload") beforeUnloadListeners.add(fn);
      },
      removeEventListener: (type: string, fn: EventListenerOrEventListenerObject) => {
        if (type === "beforeunload") beforeUnloadListeners.delete(fn);
      },
    });

    const h = harness();
    let seq = 0;
    h.deps.uuid = () => `0d3c2b1a-0000-4000-8000-00000000000${++seq}`;
    const originalStart = h.audio.start;
    const nv = await import("../../../lib/new-version");
    const r = await import("./recorder");
    r.setRecorderDeps(h.deps);

    // 1. Async rejection from audio.start (e.g., AudioWorklet or AudioContext resume failure)
    h.audio.start = vi.fn(async () => {
      throw new Error("worklet_load_failed");
    });
    await expect(r.startRecording("mic", "Async fail")).resolves.toBeUndefined();
    expect(r.recording()).toMatchObject({ phase: "failed", error: "audio_capture", link: "down" });
    expect(h.audio.close).toHaveBeenCalledTimes(1);
    expect(h.uploads).toHaveLength(0);
    expect(h.sockets).toHaveLength(0);
    expect(h.timers).toHaveLength(0);
    expect(h.store.rows.size).toBe(0);
    expect(beforeUnloadListeners.size).toBe(0);
    expect(nv.reloadHeld()).toBeUndefined();
    expect(r.meterLevel.current).toBe(0);
    expect(sentTray.some((l) => l.recording)).toBe(false);

    // 2. Synchronous throw from audio.start with permission error
    h.audio.start = vi.fn(() => {
      throw Object.assign(new Error("permission denied"), { name: "NotAllowedError" });
    });
    await expect(r.startRecording("mic", "Sync permission fail")).resolves.toBeUndefined();
    expect(r.recording()).toMatchObject({ phase: "failed", error: "not_allowed", link: "down" });
    expect(h.audio.close).toHaveBeenCalledTimes(2);
    expect(h.uploads).toHaveLength(0);
    expect(h.sockets).toHaveLength(0);
    expect(beforeUnloadListeners.size).toBe(0);

    // 3. Async rejection with NotFoundError (device unavailable)
    h.audio.start = vi.fn(async () => {
      throw Object.assign(new Error("device missing"), { name: "NotFoundError" });
    });
    await expect(r.startRecording("mic", "Device missing")).resolves.toBeUndefined();
    expect(r.recording()).toMatchObject({ phase: "failed", error: "no_audio", link: "down" });
    expect(h.audio.close).toHaveBeenCalledTimes(3);

    // 4. Synchronous throw from openAudio
    h.deps.openAudio.mockImplementationOnce(() => {
      throw new TypeError("mediaDevices unavailable");
    });
    await expect(r.startRecording("mic", "Sync open fail")).resolves.toBeUndefined();
    expect(r.recording()).toMatchObject({ phase: "failed", error: "no_audio", link: "down" });

    // 5. Retry after failures recovers cleanly without requiring manual clearRecording
    h.audio.start = originalStart;
    await r.startRecording("mic", "Recovered meeting");
    expect(r.recording()).toMatchObject({ phase: "recording", title: "Recovered meeting", error: null });
    expect(beforeUnloadListeners.size).toBe(1);
    expect(nv.reloadHeld()).toBeTruthy();
    expect(sentTray.at(-1)?.recording).toEqual({ name: "Recovered meeting", paused: false });

    const sock = h.sockets[0];
    sock.onopen?.({});
    h.say(sock, { type: "ready", from: 0, gaps: [], next: 0 });
    h.speak(1);
    expect(r.recording()?.seconds).toBeCloseTo(1);

    await r.stopRecording();
    expect(r.recording()?.phase).toBe("ended");
    expect(beforeUnloadListeners.size).toBe(0);
    expect(nv.reloadHeld()).toBeUndefined();
    expect(h.store.rows.size).toBe(0);
  });
});
