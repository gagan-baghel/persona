// @vitest-environment jsdom
// The token calendar on the new-chat page (#9506): with usage it shows today's and the last 30 days' tokens over a
// square a day; a clicked day shows its own tokens and four kinds, clicked again today's line is back; a hub with no
// usage or without the route (older) shows nothing; it reads when the tab comes back, never on a timer.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import type { UsageDays } from "../../lib/usage-history";

const hub = vi.hoisted(() => ({ calls: [] as string[], answer: "days" as "days" | "quiet" | "older" }));
vi.mock("../../lib/api", async (orig) => {
  const real = await orig<typeof import("../../lib/api")>();
  return {
    ...real,
    api: (path: string) => {
      hub.calls.push(path);
      if (hub.answer === "older") return Promise.reject(new real.ApiError(404, "not found", {}));
      const days = hub.answer === "quiet"
        ? [{ date: "2026-11-16" }, { date: "2026-11-17" }]
        : [
            { date: "2026-11-15", cache_read: 500_000_000 },
            { date: "2026-11-16", in: 1, out: 2_000_000, cache_write: 30_000_000, cache_read: 5_800_000_000 },
            { date: "2026-11-17", cache_read: 3_200_000_000 },
          ];
      return Promise.resolve({ usage: { zone: "UTC", stored: true, days } });
    },
  };
});

import TokenCalendar from "./TokenCalendar";

let root: Root;
let host: HTMLDivElement;
const origResizeObserver = globalThis.ResizeObserver;

const SAMPLE_DAYS: UsageDays = {
  zone: "UTC",
  stored: true,
  days: [
    { date: "2026-11-15", cache_read: 500_000_000 },
    { date: "2026-11-16", in: 1, out: 2_000_000, cache_write: 30_000_000, cache_read: 5_800_000_000 },
    { date: "2026-11-17", cache_read: 3_200_000_000 },
  ],
};

beforeEach(() => {
  hub.calls = [];
  hub.answer = "days";
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  globalThis.ResizeObserver ??= class {
    observe() {}
    disconnect() {}
    unobserve() {}
  } as unknown as typeof ResizeObserver;
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  globalThis.ResizeObserver = origResizeObserver;
  await initI18n("zh-Hans");
});

async function show() {
  await act(async () => root.render(<TokenCalendar />));
  await act(async () => {});
}

describe("TokenCalendar", () => {
  it("shows today's and the last 30 days' tokens over the days, and a clicked day's own", async () => {
    await show();
    expect(hub.calls).toEqual(["/usage/days?days=280"]);
    const card = host.querySelector("[data-token-calendar]")!;
    expect(card).not.toBeNull();
    // the tests run in Chinese, and token counts still read K / M / B (docs/design/DESIGN_SYSTEM.md "Token counts")
    expect(card.textContent).toContain("今天 3.2B token");
    expect(card.textContent).toContain("近 30 天 9.53B");
    const squares = [...card.querySelectorAll<HTMLElement>("span[title]")];
    const busy = squares.find((s) => s.title.includes("5.83B"))!;
    act(() => busy.click());
    expect(card.textContent).toContain("缓存读 5.8B");
    expect(card.textContent).not.toContain("近 30 天");
    act(() => busy.click());
    expect(card.textContent).toContain("近 30 天");
  });

  it("reads again when the tab comes back to the front", async () => {
    await show();
    Object.defineProperty(document, "visibilityState", { value: "visible", configurable: true });
    await act(async () => document.dispatchEvent(new Event("visibilitychange")));
    expect(hub.calls).toHaveLength(2);
  });

  it("shows nothing without usage or on an older hub", async () => {
    hub.answer = "quiet";
    await show();
    expect(host.querySelector("[data-token-calendar]")).toBeNull();
    act(() => root.unmount());
    root = createRoot(host);
    hub.answer = "older";
    await show();
    expect(host.querySelector("[data-token-calendar]")).toBeNull();
  });

  it("settles without ResizeObserver oscillation at critical widths across zh-Hans, en, and ja", async () => {
    interface TrackedObserver {
      cb: ResizeObserverCallback;
      targets: Set<Element>;
    }
    const observers = new Set<TrackedObserver>();
    globalThis.ResizeObserver = class {
      private entry: TrackedObserver;
      constructor(cb: ResizeObserverCallback) {
        this.entry = { cb, targets: new Set() };
        observers.add(this.entry);
      }
      observe(target: Element) {
        this.entry.targets.add(target);
      }
      unobserve(target: Element) {
        this.entry.targets.delete(target);
      }
      disconnect() {
        observers.delete(this.entry);
      }
    } as unknown as typeof ResizeObserver;

    const readLayout = () => {
      const body = host.querySelector<HTMLElement>(".tc-body")!;
      const weekdaySpans = [...body.firstElementChild!.querySelectorAll("span")].slice(1);
      const weekdayLabels = weekdaySpans.map((s) => s.textContent ?? "").filter(Boolean);
      const grid = body.querySelector<HTMLElement>(".tc-grid")!;
      const sizePx = Number.parseInt(grid.style.gridAutoColumns, 10);
      return { body, gridWrap: body.lastElementChild as HTMLElement, weekdayLabels, sizePx };
    };

    // Simulate frame-by-frame ResizeObserver feedback: whenever the rendered weekday labels change width, the
    // `flex-1` grid sibling's contentRect.width updates on the next animation frame.
    const settleAt = async (bodyWidth: number, narrowWidth: number, shortWidth: number) => {
      const gap = 6;
      const lastWidth = new WeakMap<Element, number>();
      const history: { count: number; sizePx: number }[] = [];
      for (let frame = 0; frame < 15; frame++) {
        const { body, gridWrap, weekdayLabels, sizePx } = readLayout();
        const labelWidth = weekdayLabels.length === 7 ? shortWidth : narrowWidth;
        const gridWidth = Math.max(0, bodyWidth - gap - labelWidth);
        const changed: { target: Element; width: number }[] = [];
        for (const [target, w] of [
          [body, bodyWidth],
          [gridWrap, gridWidth],
        ] as const) {
          if (lastWidth.get(target) !== w) {
            lastWidth.set(target, w);
            changed.push({ target, width: w });
          }
        }
        if (changed.length === 0) {
          history.push({ count: weekdayLabels.length, sizePx });
          break;
        }
        await act(async () => {
          for (const obs of observers) {
            const matched = changed.filter((c) => obs.targets.has(c.target));
            if (matched.length) {
              obs.cb(
                matched.map((m) => ({ target: m.target, contentRect: { width: m.width } }) as unknown as ResizeObserverEntry),
                obs as unknown as ResizeObserver,
              );
            }
          }
        });
        const after = readLayout();
        history.push({ count: after.weekdayLabels.length, sizePx: after.sizePx });
      }
      return history;
    };

    const cases = [
      // Critical band: narrow leaves flex-1 >= 898px (size 14), short drops flex-1 < 898px (size 13).
      { lang: "zh-Hans", bodyWidth: 915, narrowWidth: 11, shortWidth: 23, expectCriticalCount: 3, expectCriticalSize: 14 },
      { lang: "en", bodyWidth: 920, narrowWidth: 11, shortWidth: 28, expectCriticalCount: 3, expectCriticalSize: 14 },
      { lang: "ja", bodyWidth: 915, narrowWidth: 11, shortWidth: 14, expectCriticalCount: 3, expectCriticalSize: 14 },
      // Even if a wide font pushes flex-1 < 898px when allWeekdays is already active, `allWeekdays` stays latched.
      { lang: "en", bodyWidth: 934, narrowWidth: 11, shortWidth: 40, expectCriticalCount: 7, expectCriticalSize: 13 },
    ];

    for (const c of cases) {
      observers.clear();
      act(() => root.unmount());
      root = createRoot(host);
      await initI18n(c.lang);
      await act(async () => root.render(<TokenCalendar days={SAMPLE_DAYS} page />));

      const critical = await settleAt(c.bodyWidth, c.narrowWidth, c.shortWidth);
      expect(critical.length).toBeLessThanOrEqual(3);
      expect(critical.at(-1)).toEqual({ count: c.expectCriticalCount, sizePx: c.expectCriticalSize });

      // Narrow width: 3 weekday labels, 12px cells.
      const narrow = await settleAt(500, c.narrowWidth, c.shortWidth);
      expect(narrow.length).toBeLessThanOrEqual(3);
      expect(narrow.at(-1)).toEqual({ count: 3, sizePx: 12 });

      // Wide width: all 7 weekday labels, 15px cells.
      const wide = await settleAt(1000, c.narrowWidth, c.shortWidth);
      expect(wide.length).toBeLessThanOrEqual(3);
      expect(wide.at(-1)).toEqual({ count: 7, sizePx: 15 });
    }
  });
});
