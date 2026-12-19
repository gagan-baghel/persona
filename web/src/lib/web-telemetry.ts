// The web app's own timings, sent to its manager (POST /api/v1/telemetry/web) while the hello's `features` has
// `telemetry`, that is while the Persona server sends telemetry to an OTLP Collector (docs/web/web.md "Telemetry").
// Measured: the page load once (ttfb, dom_ready, load), and per page view its largest paint (lcp), its slowest
// interaction (inp) and its cumulative layout shift (cls, in thousandths), each long frame of 50 ms or more as it comes
// (long_frame). Numbers only: no URL, no text, no element, nothing the user did. Loaded only once the feature is on
// (lib/error-reports-start.ts); never throws.

export const TELEMETRY_FEATURE = "telemetry";
/** How often what was measured is sent. */
export const FLUSH_MS = 60_000;
/** Measures waiting at most; more are dropped. */
export const MAX_QUEUED = 100;
/** Measures in one request at most (the manager's limit). */
export const BATCH = 50;
/** A frame this long, or longer, is a long frame. */
export const LONG_FRAME_MS = 50;

export type MeasureName = "ttfb" | "dom_ready" | "load" | "lcp" | "inp" | "long_frame" | "cls";
export type Measure = { name: MeasureName; value: number };

type Entry = PerformanceEntry & { interactionId?: number; value?: number; hadRecentInput?: boolean };

export type WebTelemetryDeps = {
  /** Sends measures; false when the server says telemetry is off (sending stops). */
  send: (measures: Measure[]) => Promise<boolean>;
  /** Whether the hello still says `telemetry`. */
  enabled: () => boolean;
  /** Watches one performance entry type (PerformanceObserver, buffered); null where the browser has none. */
  observe?: (type: string, onEntries: (entries: Entry[]) => void) => (() => void) | null;
  navigation?: () => PerformanceNavigationTiming | undefined;
  onHidden?: (fn: () => void) => () => void;
};

function observeEntries(type: string, onEntries: (entries: Entry[]) => void): (() => void) | null {
  if (typeof PerformanceObserver === "undefined" || !PerformanceObserver.supportedEntryTypes?.includes(type)) return null;
  try {
    const o = new PerformanceObserver((list) => onEntries(list.getEntries() as Entry[]));
    o.observe({ type, buffered: true, ...(type === "event" ? { durationThreshold: 40 } : {}) } as PerformanceObserverInit);
    return () => o.disconnect();
  } catch {
    return null;
  }
}

function navigationEntry(): PerformanceNavigationTiming | undefined {
  try {
    return performance.getEntriesByType("navigation")[0] as PerformanceNavigationTiming | undefined;
  } catch {
    return undefined;
  }
}

function whenHidden(fn: () => void): () => void {
  const listener = () => {
    if (document.visibilityState === "hidden") fn();
  };
  document.addEventListener("visibilitychange", listener);
  return () => document.removeEventListener("visibilitychange", listener);
}

/** Starts measuring and sending; the returned function stops both. */
export function startWebTelemetry(deps: WebTelemetryDeps): () => void {
  const observe = deps.observe ?? observeEntries;
  const queue: Measure[] = [];
  const push = (name: MeasureName, value: number) => {
    if (Number.isFinite(value) && value >= 0 && queue.length < MAX_QUEUED) queue.push({ name, value: Math.round(value) });
  };

  const nav = (deps.navigation ?? navigationEntry)();
  if (nav) {
    if (nav.responseStart > 0) push("ttfb", nav.responseStart);
    if (nav.domContentLoadedEventEnd > 0) push("dom_ready", nav.domContentLoadedEventEnd);
    if (nav.loadEventEnd > 0) push("load", nav.loadEventEnd);
  }

  // This page view's vitals, sent when the page is hidden (and started again after).
  let lcp = 0;
  let inp = 0;
  let cls = 0;
  const stops: Array<() => void> = [];
  const watch = (type: string, fn: (entries: Entry[]) => void) => {
    const stop = observe(type, fn);
    if (stop) stops.push(stop);
    return stop !== null;
  };
  watch("largest-contentful-paint", (es) => es.forEach((e) => (lcp = Math.max(lcp, e.startTime))));
  watch("event", (es) => es.forEach((e) => e.interactionId && (inp = Math.max(inp, e.duration))));
  watch("layout-shift", (es) => es.forEach((e) => !e.hadRecentInput && (cls += e.value ?? 0)));
  const longFrames = (es: Entry[]) => es.forEach((e) => e.duration >= LONG_FRAME_MS && push("long_frame", e.duration));
  if (!watch("long-animation-frame", longFrames)) watch("longtask", longFrames);

  let stopped = false;
  let sending = false;
  const pageView = () => {
    if (lcp > 0) push("lcp", lcp);
    if (inp > 0) push("inp", inp);
    if (lcp > 0 || inp > 0 || cls > 0) push("cls", cls * 1000);
    lcp = inp = cls = 0;
  };
  const flush = async () => {
    if (stopped || sending || !deps.enabled() || queue.length === 0) return;
    sending = true;
    try {
      const on = await deps.send(queue.splice(0, BATCH)).catch(() => true);
      if (!on) stop();
    } finally {
      sending = false;
    }
  };
  const timer = setInterval(() => void flush(), FLUSH_MS);
  stops.push(() => clearInterval(timer));
  stops.push(
    (deps.onHidden ?? whenHidden)(() => {
      pageView();
      void flush();
    }),
  );

  function stop() {
    if (stopped) return;
    stopped = true;
    stops.forEach((s) => s());
  }
  return stop;
}
