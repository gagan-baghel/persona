// @vitest-environment node
// How the History tab arranges its records (#23235, the design the owner approved on 2026-12-06): the tone each row's
// icon tile takes, consecutive routine successes of one task merged into one row, and the days, split by the calendar
// day in the device's time zone, each with a heading of its own.
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { entryAt, historyDays, historyTone, mergeRoutineRuns, runHolding, type HistoryEntry } from "./inbox-history";
import type { UnifiedNotificationItem } from "./notifications-timeline";

const item = (over: Partial<UnifiedNotificationItem> & { id: string; at: string }): UnifiedNotificationItem => ({
  kind: "routine_push",
  status: "handled",
  title: "Evening review",
  ...over,
});
const run = (id: string, at: string, over: Partial<UnifiedNotificationItem> = {}) =>
  item({ id, at, kind: "routine_push", runStatus: "ok", sourceLabel: "Evening review", ...over });
const ids = (entries: readonly HistoryEntry[]) => entries.map((e) => (e.kind === "row" ? e.item.id : `${e.id}(${e.items.map((i) => i.id).join(",")})`));

describe("the tone of a record's icon tile", () => {
  it("follows how a run went, and is blue for a notice and green only for an outcome that went ahead", () => {
    expect(historyTone(run("a", "2026-12-05T10:00:00Z"))).toBe("ok");
    expect(historyTone(item({ id: "b", at: "2026-12-05T10:00:00Z", runStatus: "failed" }))).toBe("failed");
    expect(historyTone(item({ id: "c", at: "2026-12-05T10:00:00Z", runStatus: "skipped" }))).toBe("neutral");
    expect(historyTone(item({ id: "d", at: "2026-12-05T10:00:00Z", kind: "notify_user" }))).toBe("notice");
    for (const outcomeKind of ["answered", "answered_by_assistant", "allowed", "accepted", "done", "resolved"] as const) {
      expect(historyTone(item({ id: "e", at: "2026-12-05T10:00:00Z", kind: "interaction", outcomeKind }))).toBe("ok");
    }
    for (const outcomeKind of ["declined", "dismissed", "expired", "cancelled", "rework", "ongoing"] as const) {
      expect(historyTone(item({ id: "f", at: "2026-12-05T10:00:00Z", kind: "needs_user", outcomeKind }))).toBe("neutral");
    }
  });
});

describe("repeated routine successes", () => {
  it("merge only when two or more successes of one task sit next to each other", () => {
    const entries = mergeRoutineRuns([
      run("r1", "2026-12-05T21:00:00Z"),
      run("r2", "2026-12-04T21:00:00Z"),
      run("r3", "2026-12-03T21:00:00Z"),
      run("other", "2026-12-03T09:00:00Z", { sourceLabel: "Morning digest" }),
    ]);
    expect(ids(entries)).toEqual(["run:r1(r1,r2,r3)", "other"]);
    expect(entryAt(entries[0])).toBe("2026-12-05T21:00:00Z");
  });

  it("is split by a failure, a skip, a held run and another task in between", () => {
    const between: Partial<UnifiedNotificationItem>[] = [{ runStatus: "failed" }, { runStatus: "skipped" }, { held: true }, { sourceLabel: "Morning digest" }];
    for (const over of between) {
      const entries = mergeRoutineRuns([
        run("a", "2026-12-05T21:00:00Z"),
        run("mid", "2026-12-05T12:00:00Z", over),
        run("b", "2026-12-04T21:00:00Z"),
      ]);
      expect(ids(entries)).toEqual(["a", "mid", "b"]);
    }
  });

  it("gives the run the record a link names, so that row can open onto it", () => {
    const entries = mergeRoutineRuns([run("r1", "2026-12-05T21:00:00Z"), run("r2", "2026-12-04T21:00:00Z")]);
    expect(runHolding(entries, "r2")).toBe("run:r1");
    expect(runHolding(entries, "nobody")).toBeUndefined();
    expect(runHolding(entries, undefined)).toBeUndefined();
  });
});

describe("the days of the list", () => {
  const savedTZ = process.env.TZ;
  beforeEach(() => {
    process.env.TZ = "Asia/Shanghai";
  });
  afterEach(() => {
    if (savedTZ === undefined) delete process.env.TZ;
    else process.env.TZ = savedTZ;
  });

  it("gives every day a heading, says which one is today, and splits by the calendar day, not by 24 hours", () => {
    const now = Date.parse("2026-12-06T09:00:00+08:00");
    const days = historyDays(
      mergeRoutineRuns([
        item({ id: "today_1", at: "2026-12-06T08:30:00+08:00" }),
        item({ id: "today_2", at: "2026-12-06T00:10:00+08:00" }),
        // 23 hours before now, yet the day before: its own day, as all of that day's records read alike
        item({ id: "yesterday", at: "2026-12-05T10:00:00+08:00" }),
        item({ id: "earlier", at: "2026-12-04T21:00:00+08:00" }),
      ]),
      now,
    );
    expect(days.map((d) => [d.today, ids(d.entries)])).toEqual([
      [true, ["today_1", "today_2"]],
      [false, ["yesterday"]],
      [false, ["earlier"]],
    ]);
    // the heading's own time is the newest record of its day, so the view can write the date from it
    expect(days.map((d) => d.at)).toEqual(["2026-12-06T08:30:00+08:00", "2026-12-05T10:00:00+08:00", "2026-12-04T21:00:00+08:00"]);
  });

  it("reads the calendar day in the device's time zone", () => {
    // one evening and one small hour of the same Shanghai day, which in Los Angeles are two days
    const entries = mergeRoutineRuns([item({ id: "evening", at: "2026-12-06T20:00:00+08:00" }), item({ id: "small_hours", at: "2026-12-06T00:30:00+08:00" })]);
    const now = Date.parse("2026-12-06T23:00:00+08:00");
    expect(historyDays(entries, now).map((d) => [d.today, ids(d.entries)])).toEqual([[true, ["evening", "small_hours"]]]);
    process.env.TZ = "America/Los_Angeles";
    expect(historyDays(entries, now).map((d) => [d.today, ids(d.entries)])).toEqual([
      [true, ["evening"]],
      [false, ["small_hours"]],
    ]);
  });

  it("keeps a record with no time of its own with the day above it", () => {
    const now = Date.parse("2026-12-06T09:00:00+08:00");
    const days = historyDays(mergeRoutineRuns([item({ id: "a", at: "2026-12-05T10:00:00+08:00" }), item({ id: "broken", at: "" })]), now);
    expect(days.map((d) => ids(d.entries))).toEqual([["a", "broken"]]);
  });
});
