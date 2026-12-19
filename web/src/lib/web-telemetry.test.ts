import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { BATCH, FLUSH_MS, LONG_FRAME_MS, MAX_QUEUED, startWebTelemetry, type Measure } from "./web-telemetry";

type Entry = PerformanceEntry & { interactionId?: number; value?: number; hadRecentInput?: boolean };

function harness(opts: { nav?: Partial<PerformanceNavigationTiming>; types?: string[]; enabled?: boolean } = {}) {
  const handlers = new Map<string, (entries: Entry[]) => void>();
  const sent: Measure[][] = [];
  let hide: () => void = () => {};
  let on = opts.enabled ?? true;
  let serverOn = true;
  const stop = startWebTelemetry({
    send: async (m) => {
      sent.push(m);
      return serverOn;
    },
    enabled: () => on,
    observe: (type, fn) => {
      if (opts.types && !opts.types.includes(type)) return null;
      handlers.set(type, fn);
      return () => handlers.delete(type);
    },
    navigation: () => opts.nav as PerformanceNavigationTiming | undefined,
    onHidden: (fn) => {
      hide = fn;
      return () => (hide = () => {});
    },
  });
  const entry = (e: Partial<Entry>) => ({ name: "", entryType: "", startTime: 0, duration: 0, toJSON: () => ({}), ...e }) as Entry;
  return {
    sent,
    stop,
    emit: (type: string, ...es: Partial<Entry>[]) => handlers.get(type)?.(es.map(entry)),
    observed: () => [...handlers.keys()],
    hide: () => hide(),
    setEnabled: (v: boolean) => (on = v),
    setServerOn: (v: boolean) => (serverOn = v),
  };
}

const flushTimers = async () => {
  await vi.advanceTimersByTimeAsync(FLUSH_MS);
};

describe("web telemetry", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("sends the page load once and long frames as they come, numbers only", async () => {
    const h = harness({ nav: { responseStart: 120.4, domContentLoadedEventEnd: 640, loadEventEnd: 0 } });
    h.emit("long-animation-frame", { duration: LONG_FRAME_MS - 1 }, { duration: 180.6 });
    await flushTimers();
    expect(h.sent).toEqual([
      [
        { name: "ttfb", value: 120 },
        { name: "dom_ready", value: 640 },
        { name: "long_frame", value: 181 },
      ],
    ]);
    expect(JSON.stringify(h.sent)).not.toMatch(/https?:|\//);
  });

  it("sends a page view's vitals when the page is hidden, then starts them again", async () => {
    const h = harness();
    h.emit("largest-contentful-paint", { startTime: 900 }, { startTime: 1840 });
    h.emit("event", { duration: 300 }, { duration: 96, interactionId: 7 }, { duration: 210, interactionId: 8 });
    h.emit("layout-shift", { value: 0.02 }, { value: 0.5, hadRecentInput: true }, { value: 0.015 });
    h.hide();
    await vi.runOnlyPendingTimersAsync();
    expect(h.sent.flat()).toEqual([
      { name: "lcp", value: 1840 },
      { name: "inp", value: 210 },
      { name: "cls", value: 35 },
    ]);
    h.hide();
    await flushTimers();
    expect(h.sent).toHaveLength(1); // nothing new measured: nothing sent
  });

  it("falls back to long tasks where the browser has no long animation frames", () => {
    const h = harness({ types: ["longtask", "event"] });
    expect(h.observed().sort()).toEqual(["event", "longtask"]);
  });

  it("sends nothing while the feature is off, at most a batch at a time, and keeps at most MAX_QUEUED", async () => {
    const h = harness({ enabled: false });
    for (let i = 0; i < MAX_QUEUED + 20; i++) h.emit("long-animation-frame", { duration: 60 });
    await flushTimers();
    expect(h.sent).toHaveLength(0);
    h.setEnabled(true);
    await flushTimers();
    await flushTimers();
    await flushTimers();
    expect(h.sent.map((b) => b.length)).toEqual([BATCH, MAX_QUEUED - BATCH]);
  });

  it("stops when the server says telemetry is off", async () => {
    const h = harness();
    h.setServerOn(false);
    h.emit("long-animation-frame", { duration: 70 });
    await flushTimers();
    expect(h.sent).toHaveLength(1);
    expect(h.observed()).toEqual([]);
    h.emit("long-animation-frame", { duration: 70 });
    await flushTimers();
    expect(h.sent).toHaveLength(1);
  });
});
