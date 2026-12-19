// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest";
import {
  clearSmartSessionFocusForTests,
  computeSmartSessionScore,
  recordSmartSessionFocus,
  smartAgentOrder,
} from "./smart-agent-sort";
import type { AgentPins } from "./pins";
import type { Session } from "./types";

const NOW = Date.parse("2026-12-06T06:00:00Z");

function mkSession(overrides: Partial<Session> & { session_id: string }): Session {
  return {
    machine_id: "local-mac",
    agent: "paseo",
    title: overrides.session_id,
    cwd: "/tmp/repo",
    state: "idle",
    updated_at: "2026-12-06T05:50:00Z",
    ...overrides,
  } as Session;
}

beforeEach(() => {
  localStorage.clear();
  clearSmartSessionFocusForTests();
});

describe("smart-agent-sort", () => {
  it("ranks needs_you > error > working > unread > idle > offline", () => {
    const items = [
      mkSession({ session_id: "offline", state: "offline", updated_at: "2026-12-06T05:59:00Z" }),
      mkSession({ session_id: "idle", state: "idle", updated_at: "2026-12-06T05:59:00Z" }),
      mkSession({ session_id: "unread", state: "unread", updated_at: "2026-12-06T05:59:00Z" }),
      mkSession({ session_id: "working", state: "working", updated_at: "2026-12-06T05:59:00Z" }),
      mkSession({ session_id: "error", status: "error", state: "idle", view: { phase: "error", rank: 0 }, updated_at: "2026-12-06T05:59:00Z" }),
      mkSession({ session_id: "needs", state: "needs_you", updated_at: "2026-12-06T05:59:00Z" }),
    ];

    const sorted = [...items].sort(smartAgentOrder({ nowMs: NOW }));
    expect(sorted.map((s) => s.session_id)).toEqual(["needs", "error", "working", "unread", "idle", "offline"]);
  });

  it("elevates pinned sessions above unpinned peers without eclipsing urgent needs_you", () => {
    const pins: AgentPins = { sessions: ["local-mac/pinned-idle"], spaces: [] };
    const items = [
      mkSession({ session_id: "plain-idle", state: "idle", updated_at: "2026-12-06T05:59:00Z" }),
      mkSession({ session_id: "pinned-idle", state: "idle", updated_at: "2026-12-06T05:00:00Z" }),
      mkSession({ session_id: "needs", state: "needs_you", updated_at: "2026-12-06T04:00:00Z" }),
    ];

    const sorted = [...items].sort(smartAgentOrder({ nowMs: NOW, pins }));
    expect(sorted.map((s) => s.session_id)).toEqual(["needs", "pinned-idle", "plain-idle"]);
  });

  it("applies short-term foreground focus affinity to recently inspected idle sessions", () => {
    const olderFocused = mkSession({ session_id: "focused", state: "idle", updated_at: "2026-12-06T05:30:00Z" });
    const slightlyNewer = mkSession({ session_id: "other", state: "idle", updated_at: "2026-12-06T05:40:00Z" });
    recordSmartSessionFocus("local-mac", "focused", NOW - 30_000);

    const scoreFocused = computeSmartSessionScore(olderFocused, { nowMs: NOW });
    const scoreOther = computeSmartSessionScore(slightlyNewer, { nowMs: NOW });
    expect(scoreFocused).toBeGreaterThan(scoreOther);
  });

  it("demotes muted urgent sessions below unmuted active sessions", () => {
    const mutedNeeds = mkSession({ session_id: "muted-needs", state: "needs_you", updated_at: "2026-12-06T05:59:00Z" });
    const activeWorking = mkSession({ session_id: "active-work", state: "working", updated_at: "2026-12-06T05:50:00Z" });
    const mutes = { sessions: ["local-mac/muted-needs"], spaces: [] };
    const sorted = [mutedNeeds, activeWorking].sort(smartAgentOrder({ nowMs: NOW, mutes }));
    expect(sorted.map((s) => s.session_id)).toEqual(["active-work", "muted-needs"]);
  });

  it("clearly differentiates from strict priority by elevating pinned, freshly finished, and actively focused chats above stale batch workers", () => {
    const pins: AgentPins = { sessions: ["local-mac/pinned-idle"], spaces: [] };
    const staleBatch = mkSession({
      session_id: "stale-batch-worker",
      state: "working",
      state_since: "2026-12-06T03:00:00Z",
      updated_at: "2026-12-06T03:00:00Z",
    });
    const justFocusedIdle = mkSession({
      session_id: "just-focused-idle",
      state: "idle",
      updated_at: "2026-12-06T05:57:00Z",
    });
    const freshlyDone = mkSession({
      session_id: "freshly-done",
      state: "unread",
      updated_at: "2026-12-06T05:58:00Z",
    });
    const pinnedIdle = mkSession({
      session_id: "pinned-idle",
      state: "idle",
      updated_at: "2026-12-06T05:30:00Z",
    });
    recordSmartSessionFocus("local-mac", "just-focused-idle", NOW - 30_000);
    recordSmartSessionFocus("local-mac", "just-focused-idle", NOW - 10_000);

    const sorted = [staleBatch, pinnedIdle, freshlyDone, justFocusedIdle].sort(smartAgentOrder({ nowMs: NOW, pins }));
    expect(sorted.at(-1)?.session_id).toBe("stale-batch-worker");
    expect(sorted.slice(0, 3).map((s) => s.session_id)).toContain("just-focused-idle");
    expect(sorted.slice(0, 3).map((s) => s.session_id)).toContain("pinned-idle");
    expect(sorted.slice(0, 3).map((s) => s.session_id)).toContain("freshly-done");
  });

  it("produces deterministic tie-breaking on identical timestamps and scores", () => {
    const a = mkSession({ session_id: "alpha", state: "working", updated_at: "2026-12-06T05:55:00Z" });
    const b = mkSession({ session_id: "beta", state: "working", updated_at: "2026-12-06T05:55:00Z" });
    const order = smartAgentOrder({ nowMs: NOW });
    expect(order(a, b)).toBeLessThan(0);
    expect(order(b, a)).toBeGreaterThan(0);
  });
});
