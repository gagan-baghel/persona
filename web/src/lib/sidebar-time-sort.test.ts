// @vitest-environment jsdom
import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { SidebarDirectionEntry } from "./direction-conversations";
import type { DirectionTree } from "./direction-tree";
import { directionActivityTimeMs, indexSessionActivityMs } from "./sidebar-directions";
import {
  compareStabilizedItems,
  DIRECTIONS_ORDER_DEFAULT,
  DIRECTIONS_ORDER_KEY,
  getDirectionsOrder,
  getSidebarTimeSort,
  isDefaultTimeSort,
  parseDirectionsOrder,
  parseTimeSortMode,
  resetDirectionsOrder,
  resetSidebarTimeSort,
  serializeTimeSortMode,
  setDirectionsOrder,
  setSidebarTimeSort,
  sortStabilizedByTime,
  TIME_SORT_DEBOUNCE_MS,
  TIME_SORT_DEFAULT,
  TIME_SORT_KEY,
  TIME_SORT_MODES,
  timeBucketMs,
  useStabilizedTimeOrder,
  type SidebarTimeSortMode,
} from "./sidebar-time-sort";
import type { Session } from "./types";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

beforeEach(() => {
  localStorage.clear();
  resetDirectionsOrder();
  resetSidebarTimeSort();
});

afterEach(() => {
  localStorage.clear();
  resetDirectionsOrder();
  resetSidebarTimeSort();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("sidebar-time-sort browser preferences", () => {
  it("defaults to manual directions order and stabilized sorting off without writing localStorage", () => {
    expect(DIRECTIONS_ORDER_DEFAULT).toBe("manual");
    expect(getDirectionsOrder()).toBe("manual");
    expect(localStorage.getItem(DIRECTIONS_ORDER_KEY)).toBeNull();

    expect(TIME_SORT_MODES).toEqual(["off", "minute", "hour", "day"]);
    expect(TIME_SORT_DEFAULT).toBe("off");
    expect(TIME_SORT_DEBOUNCE_MS).toEqual({ minute: 60_000, hour: 15_000, day: 5_000 });
    expect(getSidebarTimeSort()).toBe("off");
    expect(isDefaultTimeSort(getSidebarTimeSort())).toBe(true);
    expect(localStorage.getItem(TIME_SORT_KEY)).toBeNull();
  });

  it("persists non-default modes as clean strings, removes storage at default, and migrates legacy JSON values", () => {
    setDirectionsOrder("recent");
    expect(getDirectionsOrder()).toBe("recent");
    expect(localStorage.getItem(DIRECTIONS_ORDER_KEY)).toBe("recent");

    setDirectionsOrder("manual");
    expect(getDirectionsOrder()).toBe("manual");
    expect(localStorage.getItem(DIRECTIONS_ORDER_KEY)).toBeNull();

    expect(parseDirectionsOrder(null)).toBe("manual");
    expect(parseDirectionsOrder("unknown")).toBe("manual");
    expect(parseDirectionsOrder("recent")).toBe("recent");

    setSidebarTimeSort("hour");
    expect(getSidebarTimeSort()).toBe("hour");
    expect(isDefaultTimeSort("hour")).toBe(false);
    expect(localStorage.getItem(TIME_SORT_KEY)).toBe("hour");

    setSidebarTimeSort("day");
    expect(getSidebarTimeSort()).toBe("day");
    expect(localStorage.getItem(TIME_SORT_KEY)).toBe("day");

    const prev = resetSidebarTimeSort();
    expect(prev).toBe("day");
    expect(getSidebarTimeSort()).toBe("off");
    expect(localStorage.getItem(TIME_SORT_KEY)).toBeNull();

    expect(serializeTimeSortMode("off")).toBeNull();
    expect(serializeTimeSortMode("minute")).toBe("minute");
    expect(serializeTimeSortMode("hour")).toBe("hour");
    expect(serializeTimeSortMode("day")).toBe("day");

    // Current direct strings & minimal JSON strings
    expect(parseTimeSortMode(null)).toBe("off");
    expect(parseTimeSortMode("")).toBe("off");
    expect(parseTimeSortMode("off")).toBe("off");
    expect(parseTimeSortMode("minute")).toBe("minute");
    expect(parseTimeSortMode("hour")).toBe("hour");
    expect(parseTimeSortMode("day")).toBe("day");
    expect(parseTimeSortMode('"day"')).toBe("day");
    expect(parseTimeSortMode("not-json")).toBe("off");
    expect(parseTimeSortMode("exact")).toBe("off");

    // Backward-compatible legacy JSON payloads
    expect(parseTimeSortMode('{"enabled":false,"bucket":"day","refresh":"5m"}')).toBe("off");
    expect(parseTimeSortMode('{"bucket":"day"}')).toBe("off");
    expect(parseTimeSortMode('{"enabled":true}')).toBe("hour");
    expect(parseTimeSortMode('{"enabled":true,"bucket":"day","refresh":"5m"}')).toBe("day");
    expect(parseTimeSortMode('{"enabled":true,"bucket":"hour","refresh":"30s"}')).toBe("hour");
    expect(parseTimeSortMode('{"enabled":true,"bucket":"minute","refresh":"manual"}')).toBe("minute");
    expect(parseTimeSortMode('{"enabled":true,"bucket":"exact","refresh":"1m"}')).toBe("minute");
    expect(parseTimeSortMode('{"enabled":true,"bucket":"bogus","refresh":"99s"}')).toBe("hour");
  });

  it("syncs direct and legacy updates plus storage clears across tabs via storage events", () => {
    localStorage.setItem(DIRECTIONS_ORDER_KEY, "recent");
    window.dispatchEvent(new StorageEvent("storage", { key: DIRECTIONS_ORDER_KEY }));
    expect(getDirectionsOrder()).toBe("recent");

    localStorage.setItem(TIME_SORT_KEY, '{"enabled":true,"bucket":"exact","refresh":"manual"}');
    window.dispatchEvent(new StorageEvent("storage", { key: TIME_SORT_KEY }));
    expect(getSidebarTimeSort()).toBe("minute");

    localStorage.setItem(TIME_SORT_KEY, "day");
    window.dispatchEvent(new StorageEvent("storage", { key: TIME_SORT_KEY }));
    expect(getSidebarTimeSort()).toBe("day");

    localStorage.clear();
    window.dispatchEvent(new StorageEvent("storage", { key: null }));
    expect(getDirectionsOrder()).toBe("manual");
    expect(getSidebarTimeSort()).toBe("off");
  });
});

describe("time bucketing and stable intra-bucket ordering", () => {
  it("quantizes timestamps cleanly across day, hour, and minute granularities", () => {
    const localMorning = new Date(2026, 11, 10, 9, 15, 30, 250).getTime();
    const localEvening = new Date(2026, 11, 10, 21, 45, 10, 500).getTime();
    const nextDay = new Date(2026, 11, 11, 0, 5, 0, 0).getTime();

    expect(timeBucketMs(localMorning, "day")).toBe(timeBucketMs(localEvening, "day"));
    expect(timeBucketMs(nextDay, "day")).toBeGreaterThan(timeBucketMs(localEvening, "day"));

    const h10a = "2026-12-10T10:05:12.100Z";
    const h10b = "2026-12-10T10:58:59.900Z";
    const h11 = "2026-12-10T11:00:00.000Z";
    expect(timeBucketMs(h10a, "hour")).toBe(timeBucketMs(h10b, "hour"));
    expect(timeBucketMs(h11, "hour")).toBeGreaterThan(timeBucketMs(h10b, "hour"));

    const m10a = "2026-12-10T10:05:01.000Z";
    const m10b = "2026-12-10T10:05:59.999Z";
    const m11 = "2026-12-10T10:06:00.000Z";
    expect(timeBucketMs(m10a, "minute")).toBe(timeBucketMs(m10b, "minute"));
    expect(timeBucketMs(m11, "minute")).toBeGreaterThan(timeBucketMs(m10b, "minute"));

    expect(timeBucketMs("", "hour")).toBe(0);
    expect(timeBucketMs(undefined, "day")).toBe(0);
  });

  it("preserves intra-bucket relative order under concurrent updates and slots new items cleanly", () => {
    type Item = { id: string; at: string };
    const initial: Item[] = [
      { id: "a", at: "2026-12-10T10:05:00Z" },
      { id: "b", at: "2026-12-10T10:15:00Z" },
      { id: "c", at: "2026-12-10T09:50:00Z" },
    ];
    const first = sortStabilizedByTime(initial, (x) => x.id, (x) => x.at, "hour", new Map());
    expect(first.map((x) => x.id)).toEqual(["b", "a", "c"]);

    const prevOrder = new Map(first.map((x, idx) => [x.id, idx]));

    // Concurrent update within the same 10:00 hour bucket MUST NOT swap `b` and `a`.
    const sameBucketUpdate: Item[] = [
      { id: "a", at: "2026-12-10T10:40:00Z" },
      { id: "b", at: "2026-12-10T10:15:00Z" },
      { id: "c", at: "2026-12-10T09:50:00Z" },
    ];
    const stable = sortStabilizedByTime(sameBucketUpdate, (x) => x.id, (x) => x.at, "hour", prevOrder);
    expect(stable.map((x) => x.id)).toEqual(["b", "a", "c"]);

    // New item `d` enters the 10:00 bucket without jittering existing siblings `b` and `a`.
    const withNew: Item[] = [
      ...sameBucketUpdate,
      { id: "d", at: "2026-12-10T10:42:00Z" },
    ];
    const slotted = sortStabilizedByTime(withNew, (x) => x.id, (x) => x.at, "hour", prevOrder);
    expect(slotted.map((x) => x.id)).toEqual(["d", "b", "a", "c"]);

    // Crossing into a newer hour bucket promotes `a` above `b`.
    const promoted: Item[] = [
      { id: "a", at: "2026-12-10T11:02:00Z" },
      { id: "b", at: "2026-12-10T10:15:00Z" },
      { id: "c", at: "2026-12-10T09:50:00Z" },
    ];
    const next = sortStabilizedByTime(promoted, (x) => x.id, (x) => x.at, "hour", prevOrder);
    expect(next.map((x) => x.id)).toEqual(["a", "b", "c"]);

    // Comparator is transitive across new and existing items in the same bucket.
    const keys = [
      { id: "b", timeMs: Date.parse("2026-12-10T10:15:00Z") },
      { id: "a", timeMs: Date.parse("2026-12-10T10:40:00Z") },
      { id: "d", timeMs: Date.parse("2026-12-10T10:20:00Z") },
    ];
    expect(compareStabilizedItems(keys[2]!, keys[0]!, "hour", prevOrder)).toBeLessThan(0);
    expect(compareStabilizedItems(keys[0]!, keys[1]!, "hour", prevOrder)).toBeLessThan(0);
    expect(compareStabilizedItems(keys[2]!, keys[1]!, "hour", prevOrder)).toBeLessThan(0);
  });
});

describe("useStabilizedTimeOrder bucket-matched debounce, hover hold, and new-item arrival", () => {
  type Row = { id: string; at: string; status: string };
  let host: HTMLDivElement;
  let root: Root;

  function Probe({
    rows,
    mode,
    frozen,
    out,
  }: {
    rows: readonly Row[];
    mode: SidebarTimeSortMode;
    frozen: boolean;
    out: { current: readonly Row[] };
  }) {
    out.current = useStabilizedTimeOrder(rows, (r) => r.id, (r) => r.at, { mode, frozen });
    return null;
  }

  const renderProbe = (
    rows: readonly Row[],
    out: { current: readonly Row[] },
    opts: { mode?: SidebarTimeSortMode; frozen?: boolean } = {},
  ) => {
    act(() => {
      root.render(
        createElement(Probe, {
          rows,
          mode: opts.mode ?? "hour",
          frozen: opts.frozen ?? false,
          out,
        }),
      );
    });
  };

  beforeEach(() => {
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
  });

  it("coalesces minute cross-bucket updates on a 60s cadence while updating live row status immediately", () => {
    vi.useFakeTimers();
    const out: { current: readonly Row[] } = { current: [] };

    renderProbe(
      [
        { id: "a", at: "2026-12-10T10:05:10Z", status: "idle" },
        { id: "b", at: "2026-12-10T10:05:40Z", status: "idle" },
      ],
      out,
      { mode: "minute" },
    );
    expect(out.current.map((r) => r.id)).toEqual(["b", "a"]);

    // Same-minute update: never swaps and never schedules a reorder.
    renderProbe(
      [
        { id: "a", at: "2026-12-10T10:05:55Z", status: "working" },
        { id: "b", at: "2026-12-10T10:05:40Z", status: "idle" },
      ],
      out,
      { mode: "minute" },
    );
    expect(out.current.map((r) => r.id)).toEqual(["b", "a"]);
    expect(out.current.find((r) => r.id === "a")?.status).toBe("working");
    act(() => { vi.advanceTimersByTime(120_000); });
    expect(out.current.map((r) => r.id)).toEqual(["b", "a"]);

    // Cross-minute update: waits 60s, coalescing any additional cross-minute bursts inside that window.
    renderProbe(
      [
        { id: "a", at: "2026-12-10T10:06:05Z", status: "working" },
        { id: "b", at: "2026-12-10T10:05:40Z", status: "idle" },
      ],
      out,
      { mode: "minute" },
    );
    expect(out.current.map((r) => r.id)).toEqual(["b", "a"]);
    act(() => { vi.advanceTimersByTime(59_000); });
    expect(out.current.map((r) => r.id)).toEqual(["b", "a"]);
    act(() => { vi.advanceTimersByTime(1_000); });
    expect(out.current.map((r) => r.id)).toEqual(["a", "b"]);
  });

  it("debounces hour cross-bucket updates at 15s and day cross-bucket updates at 5s", () => {
    vi.useFakeTimers();
    const out: { current: readonly Row[] } = { current: [] };

    // Hour mode: 15s debounce for woken older chat / top-of-the-hour burst
    renderProbe(
      [
        { id: "old", at: "2026-12-10T08:10:00Z", status: "idle" },
        { id: "recent", at: "2026-12-10T10:20:00Z", status: "idle" },
      ],
      out,
      { mode: "hour" },
    );
    expect(out.current.map((r) => r.id)).toEqual(["recent", "old"]);

    renderProbe(
      [
        { id: "old", at: "2026-12-10T11:02:00Z", status: "working" },
        { id: "recent", at: "2026-12-10T10:20:00Z", status: "idle" },
      ],
      out,
      { mode: "hour" },
    );
    act(() => { vi.advanceTimersByTime(14_000); });
    expect(out.current.map((r) => r.id)).toEqual(["recent", "old"]);
    act(() => { vi.advanceTimersByTime(1_000); });
    expect(out.current.map((r) => r.id)).toEqual(["old", "recent"]);

    // Day mode: 5s debounce for cross-day / woken older chat
    const yesterday = new Date(2026, 11, 9, 15, 0, 0).toISOString();
    const todayMorning = new Date(2026, 11, 10, 9, 0, 0).toISOString();
    const tomorrowEarly = new Date(2026, 11, 11, 0, 1, 0).toISOString();

    renderProbe(
      [
        { id: "yest", at: yesterday, status: "idle" },
        { id: "today", at: todayMorning, status: "idle" },
      ],
      out,
      { mode: "day" },
    );
    expect(out.current.map((r) => r.id)).toEqual(["today", "yest"]);

    renderProbe(
      [
        { id: "yest", at: tomorrowEarly, status: "working" },
        { id: "today", at: todayMorning, status: "idle" },
      ],
      out,
      { mode: "day" },
    );
    act(() => { vi.advanceTimersByTime(4_000); });
    expect(out.current.map((r) => r.id)).toEqual(["today", "yest"]);
    act(() => { vi.advanceTimersByTime(1_000); });
    expect(out.current.map((r) => r.id)).toEqual(["yest", "today"]);
  });

  it("pauses pending reorders while hovered (frozen) and flushes immediately on release", () => {
    vi.useFakeTimers();
    const out: { current: readonly Row[] } = { current: [] };

    renderProbe(
      [
        { id: "a", at: "2026-12-10T10:05:00Z", status: "idle" },
        { id: "b", at: "2026-12-10T10:15:00Z", status: "idle" },
      ],
      out,
      { mode: "hour", frozen: false },
    );
    expect(out.current.map((r) => r.id)).toEqual(["b", "a"]);

    const crossHour: Row[] = [
      { id: "a", at: "2026-12-10T11:05:00Z", status: "working" },
      { id: "b", at: "2026-12-10T10:15:00Z", status: "idle" },
    ];
    renderProbe(crossHour, out, { mode: "hour", frozen: true });

    // Even well past the 15s window, order stays frozen while hovering.
    act(() => { vi.advanceTimersByTime(60_000); });
    expect(out.current.map((r) => r.id)).toEqual(["b", "a"]);

    // Releasing hover flushes the pending reorder immediately.
    renderProbe(crossHour, out, { mode: "hour", frozen: false });
    expect(out.current.map((r) => r.id)).toEqual(["a", "b"]);
  });

  it("shows newly arriving items immediately without shuffling existing siblings and preserves passthrough when off", () => {
    vi.useFakeTimers();
    const out: { current: readonly Row[] } = { current: [] };

    const raw: Row[] = [
      { id: "a", at: "2026-12-10T10:00:00Z", status: "idle" },
      { id: "b", at: "2026-12-10T11:00:00Z", status: "idle" },
    ];
    renderProbe(raw, out, { mode: "off" });
    expect(out.current).toBe(raw);

    renderProbe(
      [
        { id: "a", at: "2026-12-10T10:05:00Z", status: "idle" },
        { id: "b", at: "2026-12-10T10:15:00Z", status: "idle" },
      ],
      out,
      { mode: "hour" },
    );
    expect(out.current.map((r) => r.id)).toEqual(["b", "a"]);

    // Existing `a` updates inside 10:00 while new `c` arrives: `c` appears immediately, `b` & `a` do not swap.
    renderProbe(
      [
        { id: "a", at: "2026-12-10T10:40:00Z", status: "working" },
        { id: "b", at: "2026-12-10T10:15:00Z", status: "idle" },
        { id: "c", at: "2026-12-10T10:42:00Z", status: "idle" },
      ],
      out,
      { mode: "hour" },
    );
    expect(out.current.map((r) => r.id)).toEqual(["c", "b", "a"]);
  });
});

describe("directionActivityTimeMs", () => {
  const session = (machine_id: string, session_id: string, updated_at: string): Session => ({
    machine_id,
    session_id,
    title: session_id,
    cwd: "/work",
    status: "idle",
    state: "idle",
    updated_at,
  });

  it("picks the newest timestamp across direction conversation, external session, filed sessions, and task agents", () => {
    const entries: SidebarDirectionEntry[] = [
      { id: "dir-conv", conversation: session("hub", "dir-conv", "2026-12-10T09:00:00Z") },
      { id: "dir-subtree", conversation: session("hub", "dir-subtree", "2026-12-10T08:00:00Z") },
      { id: "dir-ext", external: { external: true, machine_id: "mac", session_id: "ext-1" } },
    ];
    const tree: DirectionTree = {
      directions: [
        {
          id: "dir-subtree",
          name: "Subtree",
          counts: { working: 1, needs_you: 0, stuck: 0, review: 0 },
          running: true,
          sessions: [{ machine_id: "mac", session_id: "filed-1", title: "Filed", source: "leader", at: "2026-12-10T10:30:00Z", state: "working" }],
          tasks: [
            {
              id: "t-1",
              title: "Task",
              state: "working",
              agents: [
                {
                  machine_id: "mac",
                  session_id: "ag-1",
                  title: "Agent",
                  state: "working",
                  children: [{ machine_id: "mac", session_id: "ag-child", title: "Child", state: "working" }],
                },
              ],
            },
          ],
        },
      ],
    };
    const index = indexSessionActivityMs([
      session("mac", "ext-1", "2026-12-10T11:00:00Z"),
      session("mac", "ag-child", "2026-12-10T12:15:00Z"),
    ]);

    expect(directionActivityTimeMs(entries[0]!, tree, index)).toBe(Date.parse("2026-12-10T09:00:00Z"));
    expect(directionActivityTimeMs(entries[1]!, tree, index)).toBe(Date.parse("2026-12-10T12:15:00Z"));
    expect(directionActivityTimeMs(entries[2]!, tree, index)).toBe(Date.parse("2026-12-10T11:00:00Z"));
  });
});
