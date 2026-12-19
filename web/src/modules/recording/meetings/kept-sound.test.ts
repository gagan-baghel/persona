// A meeting's sound kept on this computer until the hub has it (docs/web/web.md "Meetings", Kept sound): kept in the
// browser's IndexedDB by the second, dropped up to a point, forgotten with its meeting; sent as contiguous runs (only the
// holes when asked, to the sample); and a meeting finished later: its sound, then the complete upload, or the plain word
// that the hub took no more.
import { IDBFactory, IDBKeyRange } from "fake-indexeddb";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { browserKeptSound, finishKept, keptRuns, RATE, sendKept, type KeptMeeting, type KeptSound } from "./kept-sound";

const second = (at: number, value = at, length = RATE) => ({ at, pcm: new Int16Array(length).fill(value) });
const meeting = (over: Partial<KeptMeeting> = {}): KeptMeeting => ({
  id: "m1", title: "Weekly sync", source: "mic", startedAt: "2026-12-02T10:00:00.000Z", seconds: 3, bookmarks: [1], language: "en", ended: false, savedAt: 0, ...over,
});

let kept: KeptSound;
beforeEach(() => {
  vi.stubGlobal("indexedDB", new IDBFactory());
  vi.stubGlobal("IDBKeyRange", IDBKeyRange);
  kept = browserKeptSound();
});
afterEach(() => vi.unstubAllGlobals());

describe("kept sound", () => {
  it("keeps seconds by meeting, drops those that end by a point, and forgets a meeting whole", async () => {
    for (const at of [0, 1, 2]) await kept.add("m1", second(at));
    await kept.add("m2", second(0, 9));
    await kept.save(meeting());
    expect((await kept.read("m1")).map((c) => c.at)).toEqual([0, 1, 2]);
    expect((await kept.read("m1"))[1].pcm[0]).toBe(1);
    await kept.drop("m1", 2.5); // the second from 2 ends at 3: kept
    expect((await kept.read("m1")).map((c) => c.at)).toEqual([2]);
    expect((await kept.meetings()).map((m) => m.id)).toEqual(["m1"]);
    await kept.forget("m1");
    expect(await kept.read("m1")).toEqual([]);
    expect(await kept.meetings()).toEqual([]);
    expect((await kept.read("m2")).map((c) => c.at)).toEqual([0]);
  });

  it("makes contiguous runs, split where a second is missing and at the most a request takes", () => {
    const runs = keptRuns([second(2), second(0), second(1), second(5)], RATE, 2 * RATE);
    expect(runs.map((r) => [r.at, r.pcm.length / RATE])).toEqual([[0, 2], [2, 1], [5, 1]]);
    expect(Array.from(runs[0].pcm.subarray(RATE - 1, RATE + 1))).toEqual([0, 1]);
  });

  it("sends only the holes when asked, to the sample", async () => {
    for (const at of [0, 1, 2]) await kept.add("m1", second(at));
    const sent: [number, number, number][] = [];
    const d = { kept, uploadAudio: vi.fn(async (_id: string, at: number, pcm: Int16Array) => (sent.push([at, pcm.length, pcm[0]]), {})), upload: vi.fn(), now: () => 0 };
    expect(await sendKept(d, "m1", [[0.5, 1.25], [2.75, 9]])).toBeCloseTo(1);
    expect(sent).toEqual([[0.5, 0.75 * RATE, 0], [2.75, 0.25 * RATE, 2]]);
  });
});

describe("a long outage's sound", () => {
  it("is read, sent and forgotten 300 seconds at a time, never loaded whole", async () => {
    for (let at = 0; at < 700; at++) await kept.add("m1", second(at, 0, 16));
    expect(await kept.bounds("m1")).toEqual({ first: 0, end: 700 + 16 / RATE - 1, count: 700 });
    const read = vi.spyOn(kept, "read");
    const sent: [number, number][] = [];
    const d = { kept, uploadAudio: vi.fn(async (_id: string, at: number, pcm: Int16Array) => (sent.push([at, pcm.length]), {})), upload: vi.fn(), now: () => 0 };
    await sendKept(d, "m1", undefined, true);
    expect(read.mock.calls.map((c) => [c[1], c[2]])).toEqual([[0, 300], [300, 600], [600, 900]]);
    expect(sent).toHaveLength(700); // these short chunks lie apart: each its own run
    expect(await kept.bounds("m1")).toBeNull();
  });

  it("goes on from the window that failed when tried again", async () => {
    for (let at = 0; at < 400; at++) await kept.add("m1", second(at, 0, 16));
    const ats: number[] = [];
    let down = true;
    const uploadAudio = vi.fn(async (_id: string, at: number) => {
      if (at === 310 && down) {
        down = false;
        throw new TypeError("Failed to fetch");
      }
      ats.push(at);
      return {};
    });
    const d = { kept, uploadAudio, upload: vi.fn(), now: () => 0 };
    await expect(sendKept(d, "m1", undefined, true)).rejects.toThrow();
    expect((await kept.bounds("m1"))?.first).toBe(300); // the first window went up and was forgotten
    await sendKept(d, "m1", undefined, true);
    expect(ats.filter((at) => at < 300)).toHaveLength(300); // none of it sent twice
    expect(ats.filter((at) => at >= 300 && at < 310)).toHaveLength(20); // the failed window's start, again
    expect(await kept.bounds("m1")).toBeNull();
  });

  it("forgets only the seconds that went up whole when only part was sent", async () => {
    for (let at = 0; at < 10; at++) await kept.add("m1", second(at));
    const d = { kept, uploadAudio: vi.fn(async () => ({})), upload: vi.fn(), now: () => 0 };
    await sendKept(d, "m1", [[0.5, 5]], true);
    expect((await kept.read("m1")).map((c) => c.at)).toEqual([0, 5, 6, 7, 8, 9]);
  });

  it("recovers fractional-timestamp chunks overlapping a gap start and keeps partially-sent fractional chunks", async () => {
    await kept.add("m1", second(9.4, 9));
    await kept.add("m1", second(10.4, 10));
    await kept.add("m1", second(11.4, 11));
    await kept.add("m1", second(12.4, 12));
    const sent: [number, number, number, number][] = [];
    const d = {
      kept,
      uploadAudio: vi.fn(async (_id: string, at: number, pcm: Int16Array) => {
        sent.push([at, pcm.length, pcm[0], pcm[pcm.length - 1]]);
        return {};
      }),
      upload: vi.fn(),
      now: () => 0,
    };
    expect(await sendKept(d, "m1", [[11.0, 12.0]], true)).toBeCloseTo(1);
    expect(sent).toEqual([[11, RATE, 10, 11]]);
    // Neither 10.4 ([10.4, 11.4)) nor 11.4 ([11.4, 12.4)) lies wholly inside [11.0, 12.0]
    expect((await kept.read("m1")).map((c) => c.at)).toEqual([9.4, 10.4, 11.4, 12.4]);

    // When a fractional chunk lies wholly inside [from, to], only that chunk is removed
    await sendKept(d, "m1", [[11.0, 12.5]], true);
    expect((await kept.read("m1")).map((c) => c.at)).toEqual([9.4, 10.4, 12.4]);
  });
});

describe("browserKeptSound storage and IndexedDB lifecycle", () => {
  it("persists only the Int16Array subarray slice instead of the whole backing buffer", async () => {
    const backing = new Int16Array(RATE * 3);
    backing.fill(99);
    backing.fill(42, RATE, RATE * 2);
    const slice = backing.subarray(RATE, RATE * 2);
    await kept.add("m1", { at: 1, pcm: slice });

    const [chunk] = await kept.read("m1");
    expect(chunk.pcm.length).toBe(RATE);
    expect(chunk.pcm[0]).toBe(42);
    expect(chunk.pcm[chunk.pcm.length - 1]).toBe(42);
    expect(await kept.bounds("m1")).toEqual({ first: 1, end: 2, count: 1 });
  });

  it("closes a database handle that finishes opening after onblocked", async () => {
    const close = vi.fn();
    const lateDb = { close, onversionchange: null, onclose: null } as unknown as IDBDatabase;
    let openReq: {
      result: IDBDatabase;
      error: DOMException | null;
      onupgradeneeded: (() => void) | null;
      onerror: (() => void) | null;
      onblocked: (() => void) | null;
      onsuccess: (() => void) | null;
    } | null = null;
    vi.stubGlobal("indexedDB", {
      open: vi.fn(() => {
        openReq = {
          result: lateDb,
          error: null,
          onupgradeneeded: null,
          onerror: null,
          onblocked: null,
          onsuccess: null,
        };
        queueMicrotask(() => openReq?.onblocked?.());
        return openReq;
      }),
    });

    const local = browserKeptSound();
    await expect(local.meetings()).rejects.toThrow("blocked");
    openReq!.onsuccess?.();
    expect(close).toHaveBeenCalledTimes(1);
  });

  it("reopens IndexedDB after browser-initiated db.onclose", async () => {
    const real = new IDBFactory();
    const opened: IDBDatabase[] = [];
    const open = vi.fn((name: string, version?: number) => {
      const req = real.open(name, version);
      req.addEventListener("success", () => opened.push(req.result));
      return req;
    });
    vi.stubGlobal("indexedDB", { open } as unknown as IDBFactory);

    const local = browserKeptSound();
    await local.add("m1", second(0, 7));
    expect(opened).toHaveLength(1);

    // Simulate browser forcibly closing the database connection
    const firstDb = opened[0];
    firstDb.close();
    firstDb.onclose?.(new Event("close"));

    const chunks = await local.read("m1");
    expect(open).toHaveBeenCalledTimes(2);
    expect(chunks.map((c) => [c.at, c.pcm[0]])).toEqual([[0, 7]]);
  });
});

describe("finishing a kept meeting", () => {
  it("sends its sound, then the complete upload as long as the sound kept, and forgets it", async () => {
    for (const at of [0, 1, 2, 3]) await kept.add("m1", second(at));
    await kept.save(meeting({ seconds: 2 }));
    const calls: string[] = [];
    const d = {
      kept,
      uploadAudio: vi.fn(async (_id: string, at: number) => (calls.push(`audio@${at}`), {})),
      upload: vi.fn(async (_id: string, body: Record<string, unknown>) => void calls.push(`upload ${body.complete} ${body.duration}`)),
      now: () => 1_764_669_600_000,
    };
    expect(await finishKept(d, meeting({ seconds: 2 }))).toEqual({ kind: "sent" });
    expect(calls).toEqual(["audio@0", "upload true 4"]);
    expect(d.upload.mock.calls[0][1]).toMatchObject({ device: "computer", kind: "meeting", transcription: "hub", title: "Weekly sync", bookmarks: [{ at: 1, label: "" }] });
    expect(await kept.meetings()).toEqual([]);
  });

  it("keeps the sound's true end for a try after the complete upload failed", async () => {
    for (const at of [0, 1, 2, 3, 4]) await kept.add("m1", second(at));
    await kept.save(meeting({ seconds: 2 })); // the row was last written before the tab went
    const upload = vi.fn(async (_id: string, _body: Record<string, unknown>) => {});
    upload.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    const d = { kept, uploadAudio: vi.fn(async () => ({})), upload, now: () => 0 };
    expect(await finishKept(d, meeting({ seconds: 2 }))).toEqual({ kind: "waiting" });
    expect(await kept.bounds("m1")).toBeNull(); // the sound went up
    const [row] = await kept.meetings();
    expect(await finishKept(d, row)).toEqual({ kind: "sent" });
    expect(upload.mock.calls.at(-1)?.[1]).toMatchObject({ complete: true, duration: 5 });
  });

  it("says too late and forgets it where the hub's final pass started", async () => {
    await kept.add("m1", second(0));
    await kept.save(meeting());
    const refusal = Object.assign(new Error("final"), { status: 409, code: "transcription_final" });
    const d = { kept, uploadAudio: vi.fn(async () => Promise.reject(refusal)), upload: vi.fn(), now: () => 0 };
    expect(await finishKept(d, meeting())).toEqual({ kind: "too_late", seconds: 1 });
    expect(d.upload).not.toHaveBeenCalled();
    expect(await kept.meetings()).toEqual([]);
  });

  it("keeps it for later where the hub could not be reached", async () => {
    await kept.add("m1", second(0));
    await kept.save(meeting());
    const d = { kept, uploadAudio: vi.fn(async () => Promise.reject(new TypeError("Failed to fetch"))), upload: vi.fn(), now: () => 0 };
    expect(await finishKept(d, meeting())).toEqual({ kind: "waiting" });
    expect((await kept.meetings()).map((m) => m.id)).toEqual(["m1"]);
    expect(await kept.read("m1")).toHaveLength(1);
  });
});
