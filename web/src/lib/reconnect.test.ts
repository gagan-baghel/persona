import { describe, expect, it } from "vitest";
import { afterEvent, afterHello, GRACE_MS, graceUntil, isResumed, NO_CURSOR, REFUSED_FIRST_MS, REFUSED_MAX_MS, refusedDelay, RESTART_GRACE_MS, retryDelay, shownConn, wsQuery } from "./reconnect";

describe("grace window", () => {
  it("keeps an ordinary drop invisible for 8 s, then shows it as before", () => {
    const d = { at: 1000, restart: false };
    expect(graceUntil(d)).toBe(1000 + GRACE_MS);
    expect(shownConn(d, 3, 1000)).toBe("online");
    expect(shownConn(d, 3, 1000 + GRACE_MS - 1)).toBe("online");
    expect(shownConn(d, 0, 1000 + GRACE_MS)).toBe("connecting");
    expect(shownConn(d, 2, 1000 + GRACE_MS)).toBe("offline");
  });

  it("keeps a restart invisible for 30 s", () => {
    const d = { at: 0, restart: true };
    expect(shownConn(d, 20, RESTART_GRACE_MS - 1)).toBe("online");
    expect(shownConn(d, 20, RESTART_GRACE_MS)).toBe("offline");
  });

  it("without a drop that began online, shows what it always did", () => {
    expect(shownConn(null, 0, 0)).toBe("connecting");
    expect(shownConn(null, 1, 0)).toBe("connecting");
    expect(shownConn(null, 2, 0)).toBe("offline");
  });
});

describe("retry delay", () => {
  it("after a restart: 150–400 ms, then every 0.5–1 s for 30 s", () => {
    expect(retryDelay(0, true, 0, 0)).toBe(150);
    expect(retryDelay(0, true, 0, 0.999)).toBeLessThan(400);
    expect(retryDelay(1, true, 5_000, 0)).toBe(500);
    expect(retryDelay(9, true, 29_000, 0.999)).toBeLessThan(1000);
  });

  it("after the quick phase, and after an ordinary drop: fast once, then the old backoff", () => {
    expect(retryDelay(0, true, 30_000, 0.999)).toBeLessThanOrEqual(600);
    expect(retryDelay(0, false, 0, 0.999)).toBeLessThanOrEqual(600);
    expect(retryDelay(1, false, 0, 0.5)).toBe(1200);
    expect(retryDelay(2, false, 0, 0.5)).toBe(2400);
    expect(retryDelay(10, false, 0, 0.5)).toBe(15_000);
  });

  it("after refusals while the sign-in works: doubles from 5 s to a 2 min cap, ±20%, never under Retry-After (#28863)", () => {
    expect(refusedDelay(1, 0.5)).toBe(REFUSED_FIRST_MS);
    expect(refusedDelay(2, 0.5)).toBe(2 * REFUSED_FIRST_MS);
    expect(refusedDelay(3, 0.5)).toBe(4 * REFUSED_FIRST_MS);
    expect(refusedDelay(50, 0.5)).toBe(REFUSED_MAX_MS);
    expect(refusedDelay(1, 0)).toBe(0.8 * REFUSED_FIRST_MS);
    expect(refusedDelay(50, 0.999)).toBeLessThan(1.2 * REFUSED_MAX_MS);
    expect(refusedDelay(50, 0)).toBeGreaterThanOrEqual(0.8 * REFUSED_MAX_MS);
    expect(refusedDelay(1, 0.5, 900_000)).toBe(900_000);
    // never the ordinary backoff's pace: no refused wait is under 4 s
    for (let n = 1; n < 20; n++) expect(refusedDelay(n, 0)).toBeGreaterThanOrEqual(4_000);
  });
});

describe("event cursor", () => {
  it("adds the resume point to the socket's query only once there is a stream, without any token", () => {
    const admission = "platform=web&client_protocol=2&min_hub_protocol=1";
    expect(wsQuery(NO_CURSOR)).toBe(admission);
    expect(wsQuery({ stream: "s1", seq: 42 })).toBe(`event_stream=s1&event_seq=42&${admission}`);
    expect(wsQuery(NO_CURSOR, ["sessions_delta"])).toBe(`features=sessions_delta&${admission}`);
    expect(wsQuery({ stream: "s1", seq: 42 }, ["sessions_delta"])).toBe(`event_stream=s1&event_seq=42&features=sessions_delta&${admission}`);
  });

  it("follows numbered broadcasts, ignores the rest and older numbers", () => {
    let c = afterHello(NO_CURSOR, { type: "hello", event_stream: "s1", event_seq: 10 });
    expect(c).toEqual({ stream: "s1", seq: 10 });
    c = afterEvent(c, { type: "sessions", event_seq: 11 });
    c = afterEvent(c, { type: "items" });
    c = afterEvent(c, { type: "todos", event_seq: 9 });
    expect(c).toEqual({ stream: "s1", seq: 11 });
  });

  it("a full hello covers up to its number; a resumed one waits for the replay", () => {
    const c = { stream: "s1", seq: 11 };
    expect(afterHello(c, { event_stream: "s1", event_seq: 20 })).toEqual({ stream: "s1", seq: 20 });
    const resumed = afterHello(c, { event_stream: "s1", event_seq: 20, resumed: true });
    expect(resumed).toEqual(c);
    expect(afterEvent(resumed, { type: "machines", event_seq: 12 })).toEqual({ stream: "s1", seq: 12 });
  });

  it("starts over on another stream, and forgets it with a hub that numbers nothing", () => {
    expect(afterHello({ stream: "s1", seq: 99 }, { event_stream: "s2", event_seq: 3 })).toEqual({ stream: "s2", seq: 3 });
    expect(afterHello({ stream: "s1", seq: 99 }, { type: "hello" })).toEqual(NO_CURSOR);
    expect(afterEvent(NO_CURSOR, { event_seq: 5 })).toEqual(NO_CURSOR);
  });

  it("only resumed: true is a resume", () => {
    expect(isResumed({ resumed: true })).toBe(true);
    expect(isResumed({ resumed: false })).toBe(false);
    expect(isResumed({})).toBe(false);
  });
});
