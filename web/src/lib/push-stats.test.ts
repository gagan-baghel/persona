import { beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "./api";
import {
  aggregatePushDays,
  fetchPushDailyStats,
  pushDayAxis,
  PUSH_REASON_P2_SILENT,
  type PushDayStatsRow,
} from "./push-stats";

vi.mock("./api", () => ({ api: vi.fn() }));
const apiMock = vi.mocked(api);

const day = (date: string, over: Partial<PushDayStatsRow> = {}): PushDayStatsRow => ({
  date,
  manager: "default",
  sent: 10,
  intercepted: 4,
  by_reason: { ln_p1_held: 2, [PUSH_REASON_P2_SILENT]: 1, ln_dedup_12h: 1 },
  ...over,
});

beforeEach(() => apiMock.mockReset());

describe("push daily stats aggregation", () => {
  it("sums per-manager rows into sent / held / silenced stacks", () => {
    const rows = [
      day("2026-12-04", { manager: "a", sent: 10, intercepted: 4, by_reason: { ln_p1_held: 2, [PUSH_REASON_P2_SILENT]: 1, ln_dedup_12h: 1 } }),
      day("2026-12-04", { manager: "b", sent: 5, intercepted: 2, by_reason: { [PUSH_REASON_P2_SILENT]: 2 } }),
      day("2026-12-03", { sent: 3, intercepted: 0, by_reason: {} }),
    ];
    const out = aggregatePushDays(rows);
    expect(out.map((d) => d.date)).toEqual(["2026-12-03", "2026-12-04"]);
    const last = out[1]!;
    expect(last.sent).toBe(15);
    expect(last.silenced).toBe(3);
    expect(last.intercepted).toBe(6);
    // held is every intercept except the P2 silent lane: P1 holds + dedup on manager a
    expect(last.held).toBe(3);
    expect(last.held + last.silenced).toBe(last.intercepted);
    expect(out[0]).toMatchObject({ sent: 3, held: 0, silenced: 0, intercepted: 0 });
  });

  it("treats a missing by_reason as no silenced pushes and ignores malformed rows", () => {
    const out = aggregatePushDays([
      { date: "2026-12-04", sent: 1, intercepted: 2 },
      { date: "bad", sent: 9, intercepted: 9 },
      { date: "", sent: 9 } as PushDayStatsRow,
      null as unknown as PushDayStatsRow,
    ]);
    expect(out).toEqual([{ date: "2026-12-04", sent: 1, held: 2, silenced: 0, intercepted: 2 }]);
  });

  it("builds a zero-filled UTC axis of exactly the requested days, oldest first", () => {
    const now = new Date(Date.UTC(2026, 11, 5, 12, 0, 0)); // 2026-12-05 UTC
    const axis = pushDayAxis([{ date: "2026-12-05", sent: 7, held: 1, silenced: 0, intercepted: 1 }], 7, now);
    expect(axis.map((d) => d.date)).toEqual([
      "2026-11-29", "2026-11-30", "2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-05",
    ]);
    expect(axis[6]).toMatchObject({ sent: 7, held: 1 });
    expect(axis[0]).toMatchObject({ sent: 0, held: 0, silenced: 0 });
  });
});

describe("fetchPushDailyStats", () => {
  it("asks the daily endpoint for 7 days and returns the filled axis", async () => {
    // the axis ends today (UTC): the answer's day is today's
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.UTC(2026, 11, 5, 12, 0, 0));
    try {
      apiMock.mockResolvedValue({
        since: "2026-11-29T00:00:00Z",
        days: [day("2026-12-05", { sent: 20, intercepted: 3, by_reason: { [PUSH_REASON_P2_SILENT]: 3 } })],
      });
      const out = await fetchPushDailyStats(7);
      expect(apiMock).toHaveBeenCalledWith("/push/stats/daily?days=7", {});
      expect(out).toHaveLength(7);
      expect(out.at(-1)).toMatchObject({ date: "2026-12-05", sent: 20, silenced: 3, held: 0 });
    } finally {
      vi.useRealTimers();
    }
  });

  it("passes an abort signal through", async () => {
    apiMock.mockResolvedValue({ days: [] });
    const ctrl = new AbortController();
    await fetchPushDailyStats(3, ctrl.signal);
    expect(apiMock).toHaveBeenCalledWith("/push/stats/daily?days=3", { signal: ctrl.signal });
  });

  it("fails like a request when the answer carries no days array", async () => {
    apiMock.mockResolvedValue({ since: "x" });
    await expect(fetchPushDailyStats(7)).rejects.toThrow(/no days/);
  });
});
