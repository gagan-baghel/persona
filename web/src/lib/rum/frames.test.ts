import { describe, expect, it } from "vitest";
import { frameStats, keyStats, longFrameAttrs, scriptChunk } from "./frames";
import { newSpanId, newTraceId, traceparent } from "./trace";

const ORIGIN = "https://persona.example";

describe("long frames", () => {
  it("name the app's own chunk and its hash, anything else other", () => {
    expect(scriptChunk(`${ORIGIN}/assets/app-first-BAKl7JsP.js`, ORIGIN)).toEqual({ chunk: "app-first", hash: "BAKl7JsP" });
    expect(scriptChunk(`${ORIGIN}/base/admin/assets/ChatScene-Cd_V-ZKr.js?x=1`, ORIGIN)).toEqual({ chunk: "ChatScene", hash: "Cd_V-ZKr" });
    expect(scriptChunk("chrome-extension://abcdef/content.js", ORIGIN)).toEqual({ chunk: "other" });
    expect(scriptChunk("https://cdn.example/assets/lib-ABCDEFGH.js", ORIGIN)).toEqual({ chunk: "other" });
    expect(scriptChunk(`${ORIGIN}/sw.js`, ORIGIN)).toEqual({ chunk: "other" });
    expect(scriptChunk(undefined, ORIGIN)).toEqual({ chunk: "" });
  });

  it("keep the longest script's chunk, hash, function and place, never its invoker", () => {
    const attrs = longFrameAttrs(
      {
        startTime: 100,
        duration: 120,
        blockingDuration: 70,
        renderStart: 190,
        styleAndLayoutStart: 200,
        scripts: [
          { duration: 10, sourceURL: `${ORIGIN}/assets/a-AAAAAAAA.js`, invokerType: "user-callback" },
          { duration: 80, sourceURL: `${ORIGIN}/assets/ChatScene-CdV_ZKrE.js`, sourceFunctionName: "Xe", sourceCharPosition: 4521.2, invokerType: "event-listener", invoker: "BUTTON#send-to-alice.onclick" } as never,
        ],
      },
      ORIGIN,
    );
    expect(attrs).toEqual({ blocking: 70, render: 30, layout: 20, scripts: 2, script_ms: 80, chunk: "ChatScene", chunk_hash: "CdV_ZKrE", invoker_type: "event-listener", fn: "Xe", char_pos: 4521 });
    expect(JSON.stringify(attrs)).not.toContain("alice");
  });

  it("keep no function, place or hash for another origin's script", () => {
    const attrs = longFrameAttrs({ startTime: 0, duration: 60, scripts: [{ duration: 50, sourceURL: "chrome-extension://abc/x.js", sourceFunctionName: "readPage", sourceCharPosition: 9, invokerType: "weird" }] }, ORIGIN);
    expect(attrs).toEqual({ blocking: 0, scripts: 1, script_ms: 50, chunk: "other", invoker_type: "other" });
  });

  it("drop a function name that is not an identifier", () => {
    const attrs = longFrameAttrs({ startTime: 0, duration: 60, scripts: [{ duration: 50, sourceURL: `${ORIGIN}/assets/a-AAAAAAAA.js`, sourceFunctionName: "hello world <me@example.com>" }] }, ORIGIN);
    expect(attrs.fn).toBeUndefined();
  });
});

describe("frame intervals", () => {
  it("give count, median, p95, longest and dropped frames", () => {
    const stats = frameStats([16, 17, 16, 17, 16, 50, 16, 17, 16, 120]);
    expect(stats).toEqual({ frames: 10, frame_p50: 17, frame_p95: 120, frame_max: 120, dropped: 2 });
    expect(frameStats([16])).toEqual({});
  });
});

describe("trace context", () => {
  it("makes lowercase hex ids that are never all zero", () => {
    expect(newTraceId()).toMatch(/^[0-9a-f]{32}$/);
    expect(newSpanId()).toMatch(/^[0-9a-f]{16}$/);
    let calls = 0;
    const id = newSpanId((a) => {
      a.fill(calls++ === 0 ? 0 : 1);
    });
    expect(id).toBe("0101010101010101");
    expect(traceparent("a".repeat(32), "b".repeat(16), true)).toBe(`00-${"a".repeat(32)}-${"b".repeat(16)}-01`);
  });
});

describe("typing latency", () => {
  it("gives the number of keys, the median and the longest", () => {
    expect(keyStats([12, 30, 16, 90, 20])).toEqual({ keys: 5, key_p50: 20, key_max: 90 });
    expect(keyStats([])).toEqual({ keys: 0 });
  });
});

