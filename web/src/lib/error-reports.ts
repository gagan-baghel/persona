// The page's own errors, sent to the hub's error reports (docs/protocol/protocol.md "Error reports", docs/web/web.md "Error reports").
// Captured: uncaught errors, unhandled rejections, what the page boundaries catch, and a main thread blocked for 5 seconds
// or more (one anr warning per page load, lib/freeze-watch.ts). Sent only while the hub's hello `features` has
// `error_reports`; kept in localStorage until a 2xx (at most 50, at most 7 days); dropped as soon as a hello says the
// feature is off. Nothing the user wrote goes in: an error's name, message and stack (with URLs cut to their path), a
// freeze's script paths, and breadcrumbs of code-chosen text (a route's name, a failed request's method, path pattern and status,
// an operation's name and outcome), with the running operation's name and trace id start as tags (lib/rum/rum.ts).
// Reporting never throws and never reports itself.

import type { ErrorBreadcrumb, ErrorException, ErrorFrame, ErrorLevel, ErrorReport } from "./extension-wire";
import { listenForWindowErrors, setErrorSink, urlPath, type ErrorSink } from "./error-hook";

export { urlPath };

export const ERROR_REPORTS_FEATURE = "error_reports";
export const QUEUE_KEY = "persona.errorReports";
export const MAX_QUEUE = 50;
export const MAX_AGE_MS = 7 * 24 * 3600_000;
export const BATCH = 20;
export const MAX_BREADCRUMBS = 30;
export const FLUSH_DELAY_MS = 2_000;
export const DEDUPE_MS = 5_000;
/** A main-thread block of this long, or longer, is one anr warning (lib/freeze-watch.ts). */
export const FREEZE_MS = 5_000;
const MAX_MESSAGE = 1024;
const MAX_FRAMES = 50;

// ── scrubbing ──────────────────────────────────────────

/** First-pass scrub of free text (an error message): URLs become their path, queries and fragments go, so do e-mail
 *  addresses. The hub scrubs again. */
export function scrubText(text: string): string {
  return text
    .replace(/\b[a-z][a-z0-9+.-]*:\/\/[^\s'"<>()]+/gi, (u) => urlPath(u))
    .replace(/(\/[^\s'"<>()?#]*)[?#][^\s'"<>()]*/g, "$1")
    .replace(/[\w.+-]+@[\w-]+(?:\.[\w-]+)+/g, "<email>");
}

const truncate = (s: string, n: number) => (s.length > n ? s.slice(0, n - 1) + "…" : s);

// The words of the hub's API paths; any other segment (a machine, session, item id, a name) becomes `:id`.
const API_WORDS = new Set(
  ("accounts agents archive assistant attach auth auto-upgrade before bind binding blob blocked botmux bots browser bulk catalog " +
    "channels chats check claude-dirs close code comments computer config connectors contributions conversations convert create " +
    "current data days decisions deploy diff dirs discover dismiss doc doctor documents done draft enabled engine error-reports " +
    "events extensions file files find fix flags fork fresh fs full git health herdr history hub image import inbox info install " +
    "interactions interrupt items kb kb-search lark launchers log login logout looks machines mail managers markets memory messages " +
    "metrics missing model-config modes moments move mutes notify oauth owner pair pair-codes panes people personas pinned pins posts " +
    "prefs prepare presets preview providers purposes queue quick quota raw reactions read reconnect refresh reject rename replies " +
    "reply resolve restore retry rewind route run runs screen secrets seen send sessions settings show skills spaces split start " +
    "status step suggestion tabs task-plans tasks thread thumb today todos token tokens translate trash tree triage ui unarchive " +
    "update upgrade upgrades usage windows workspace-board workspaces worktree").split(" "),
);

/** An API path as a pattern: no query, every segment that isn't one of the API's own words `:id`. */
export function pathPattern(path: string): string {
  const p = urlPath(path).replace(/^\/api\/v1(?=\/|$)/, "");
  return p.split("/").map((seg) => (seg === "" || API_WORDS.has(seg) ? seg : ":id")).join("/") || "/";
}

// ── stacks ─────────────────────────────────────────────

// V8: "    at fn (url:1:2)", "    at url:1:2", "    at async fn (url:1:2)"
const V8 = /^\s*at (?:(.+?) \()?(.+?):(\d+):(\d+)\)?\s*$/;
// Firefox / Safari: "fn@url:1:2", "@url:1:2"
const GECKO = /^\s*(.*?)@(.+?):(\d+):(\d+)\s*$/;

function frameFile(url: string, origin: string): { file: string; inApp: boolean } {
  let sameOrigin = false;
  try {
    const u = new URL(url, origin || undefined);
    sameOrigin = !!origin && u.origin === origin;
  } catch {
    // not a URL: "<anonymous>", "native"
  }
  const file = urlPath(url);
  return { file, inApp: sameOrigin && /\/(?:assets|src)\//.test(file) };
}

/** An Error.stack as frames, innermost last (the order of ErrorException.frames). */
export function parseStack(stack: string | undefined, origin = pageOrigin()): ErrorFrame[] {
  if (!stack) return [];
  const frames: ErrorFrame[] = [];
  for (const line of stack.split("\n")) {
    const m = V8.exec(line) ?? (line.includes("@") ? GECKO.exec(line) : null);
    if (!m) continue;
    const [, fn, url, ln, col] = m;
    if (url.startsWith("eval at ")) continue;
    const { file, inApp } = frameFile(url, origin);
    const frame: ErrorFrame = { file, line: Number(ln), column: Number(col), in_app: inApp };
    const name = (fn ?? "").replace(/^async /, "").trim();
    if (name) frame.function = truncate(name, 200);
    frames.push(frame);
    if (frames.length >= MAX_FRAMES) break;
  }
  return frames.reverse();
}

/** A React component stack (ErrorInfo.componentStack) as frames, innermost last: one per component, with its file and
 *  position where the stack has them; a component or host element React gives no position (`at div (<anonymous>)`)
 *  keeps its name. */
export function componentFrames(stack: string | null | undefined, origin = pageOrigin()): ErrorFrame[] {
  if (!stack) return [];
  const frames: ErrorFrame[] = [];
  for (const line of stack.split("\n")) {
    if (!line.trim()) continue;
    const [frame] = parseStack(line, origin);
    const name = frame ? undefined : /^\s*(?:at )?([^\s@(]+)/.exec(line)?.[1];
    if (frame) frames.push(frame);
    else if (name) frames.push({ function: truncate(name, 200) });
    if (frames.length >= MAX_FRAMES) break;
  }
  return frames.reverse();
}

/** A script URL as one frame of a freeze report: the path only. No host, query, fragment, element id or name, and no
 *  `data:`, `blob:` or `javascript:` URL. `fn` is kept only when it is a function name. */
export function scriptFrame(url: string, origin: string, fn?: string): ErrorFrame | null {
  const raw = url.trim();
  if (!raw || raw.startsWith("//") || /^(?:data|blob|javascript):/i.test(raw)) return null;
  if (!raw.startsWith("/") && !/^https?:\/\//i.test(raw)) return null;
  const { file, inApp } = frameFile(raw, origin);
  // "/" is the document itself: an inline script's sourceURL. It carries no host or query.
  if (!file.startsWith("/") || file.startsWith("//") || file.includes("@") || file.includes("://") || /[?#]/.test(file)) return null;
  const frame: ErrorFrame = { file, module: file, in_app: inApp || sameOriginDocument(raw, origin, file) };
  const name = (fn ?? "").trim();
  if (/^[$A-Za-z_][\w$.]*$/.test(name)) frame.function = truncate(name, 200);
  return frame;
}

/** An inline script whose URL is the document (`https://host/` → `/`) is this page's own code. */
function sameOriginDocument(raw: string, origin: string, file: string): boolean {
  if (file !== "/" || !origin) return false;
  try {
    return new URL(raw, origin).origin === origin;
  } catch {
    return false;
  }
}

function pageOrigin(): string {
  try {
    return typeof location === "undefined" ? "" : location.origin;
  } catch {
    return "";
  }
}

// ── the platform ───────────────────────────────────────

/** The system coarsely: macos, windows, linux, ios, android, and its major version when the user agent says it. */
export function osOf(ua: string, platform?: string): { os?: string; os_version?: string } {
  const p = (platform ?? "").toLowerCase();
  let m: RegExpExecArray | null;
  if ((m = /Android (\d+)/.exec(ua)) || p === "android") return { os: "android", os_version: m?.[1] };
  if ((m = /(?:iPhone|iPad|iPod).*? OS (\d+)/.exec(ua)) || p === "ios") return { os: "ios", os_version: m?.[1] };
  if ((m = /Windows NT (\d+)/.exec(ua)) || p === "windows") return { os: "windows", os_version: m?.[1] };
  if ((m = /Mac OS X (\d+)/.exec(ua)) || p === "macos") return { os: "macos", os_version: m?.[1] };
  if (/Linux|X11|CrOS/.test(ua) || p === "linux" || p === "chrome os") return { os: "linux" };
  return {};
}

// ── the reporter ───────────────────────────────────────

export interface Stored {
  report: ErrorReport;
  /** It was kept by an earlier page load (sent with previous_launch). */
  earlier?: boolean;
}

/** What the POST answered: ok (2xx, with whether the feature is on), or a status (0: network). */
export type SendResult = { ok: true; enabled: boolean } | { ok: false; status: number };

export interface ReporterDeps {
  storage: Pick<Storage, "getItem" | "setItem" | "removeItem"> | null;
  send: (reports: ErrorReport[]) => Promise<SendResult>;
  now: () => number;
  uuid: () => string;
  origin: string;
  platform: { os?: string; os_version?: string };
  setTimer: (fn: () => void, ms: number) => unknown;
  clearTimer: (t: unknown) => void;
  /** The page's operation when it happened (lib/rum/rum.ts): its name and the start of its trace id, as tags. */
  context?: () => Record<string, string> | null;
}

// The tags an operation may add, each in the only shape it has (lib/rum/names.ts, lib/rum/trace.ts).
const CONTEXT_TAGS: Record<string, RegExp> = { op: /^[a-z][a-z_]*(?:\.[a-z_]+)?$/, trace: /^[0-9a-f]{16}$/ };

type Gate = "unknown" | "on" | "off";

export class ErrorReporter {
  private deps: ReporterDeps;
  private gate: Gate = "unknown";
  private queue: Stored[] = [];
  private crumbs: ErrorBreadcrumb[] = [];
  private recent = new Map<string, number>();
  private busy = false;
  private sending = false;
  private timer: unknown = null;
  /** The freeze still in the queue. Cleared once a 2xx takes it; a drop tells the watch to try again. */
  private freezeId: string | null = null;
  private onFreezeDropped: (() => void) | null = null;

  constructor(deps: ReporterDeps) {
    this.deps = deps;
    this.queue = this.load().map((s) => ({ ...s, earlier: true }));
    this.save();
  }

  /** The hub's features from a hello: on sends what is kept, off drops it and keeps nothing more. */
  setFeatures(features: readonly string[]) {
    this.guard(() => {
      if (features.includes(ERROR_REPORTS_FEATURE)) {
        this.gate = "on";
        this.schedule(0);
      } else {
        this.off();
      }
    });
  }

  breadcrumb(category: string, message: string, level: "info" | "warning" | "error" = "info") {
    this.guard(() => {
      this.crumbs.push({ time: new Date(this.deps.now()).toISOString(), category, message: truncate(message, 200), level });
      if (this.crumbs.length > MAX_BREADCRUMBS) this.crumbs.splice(0, this.crumbs.length - MAX_BREADCRUMBS);
    });
  }

  /** Reports an error (anything thrown). Never throws; an error while reporting is not reported. `componentStack`:
   *  where in the component tree a boundary caught it (React's ErrorInfo). */
  capture(error: unknown, opts: { level?: ErrorLevel; mechanism?: string; componentStack?: string | null } = {}) {
    if (this.busy || this.gate === "off") return;
    this.guard(() => {
      const report = this.build(error, opts.level ?? "error", opts.mechanism, opts.componentStack);
      if (!report) return;
      const key = `${report.message}|${topFrame(report)}`;
      const now = this.deps.now();
      for (const [k, at] of this.recent) if (now - at > DEDUPE_MS) this.recent.delete(k);
      if (this.recent.has(key)) return;
      this.recent.set(key, now);
      this.queue.push({ report });
      this.trim();
      this.save();
      this.schedule(FLUSH_DELAY_MS);
    });
  }

  /** One frozen page: the main thread blocked for FREEZE_MS or more. `kind: "anr"`, `level: "warning"`, with the
   *  breadcrumbs already kept. Frames are script paths only (scriptFrame again, so a full URL cannot ride along).
   *  `false` when the feature is off or it is under the threshold, so the caller can report a later freeze. */
  captureFreeze(hit: { durationMs: number; mechanism: string; frames: ErrorFrame[]; startedAt?: number }): boolean {
    if (this.busy || this.gate === "off") return false;
    if (!Number.isFinite(hit.durationMs) || hit.durationMs < FREEZE_MS) return false;
    let queued = false;
    this.guard(() => {
      if (this.gate === "off") return;
      const text = truncate(`Main thread blocked for ${Math.round(hit.durationMs)}ms`, MAX_MESSAGE);
      const frames = cleanFreezeFrames(hit.frames, this.deps.origin);
      const exception: ErrorException = { type: "ANR", value: text };
      if (frames.length) exception.frames = frames;
      const when = typeof hit.startedAt === "number" && Number.isFinite(hit.startedAt) ? hit.startedAt : this.deps.now();
      const report: ErrorReport = {
        id: this.deps.uuid(),
        source: "web",
        kind: "anr",
        level: "warning",
        time: new Date(when).toISOString(),
        ...this.deps.platform,
        message: text,
        exceptions: [exception],
      };
      if (this.crumbs.length) report.breadcrumbs = this.crumbs.slice();
      const tags = this.contextTags();
      if (hit.mechanism === "long-animation-frame" || hit.mechanism === "longtask") tags.mechanism = hit.mechanism;
      if (Object.keys(tags).length) report.tags = tags;
      const key = `anr|${text}|${topFrame(report)}`;
      const now = this.deps.now();
      for (const [k, at] of this.recent) if (now - at > DEDUPE_MS) this.recent.delete(k);
      if (this.recent.has(key)) {
        queued = true;
        return;
      }
      this.recent.set(key, now);
      this.queue.push({ report });
      this.freezeId = report.id;
      this.trim();
      this.save();
      this.schedule(FLUSH_DELAY_MS);
      queued = true;
    });
    return queued;
  }

  /** The queued freeze was deleted (the feature turned off) and was not delivered. The watch may try again. */
  setFreezeDropListener(fn: (() => void) | null) {
    this.onFreezeDropped = fn;
  }

  /** Sends what is kept, BATCH at a time, while the feature is on. */
  async flush(): Promise<void> {
    if (this.sending || this.gate !== "on") return;
    this.sending = true;
    try {
      while (this.gate === "on") {
        this.trim();
        const batch = this.queue.slice(0, BATCH);
        if (!batch.length) break;
        let res: SendResult;
        try {
          res = await this.deps.send(batch.map((s) => (s.earlier ? { ...s.report, previous_launch: true } : s.report)));
        } catch {
          res = { ok: false, status: 0 };
        }
        if (res.ok && !res.enabled) {
          this.off();
          break;
        }
        // 2xx: taken (or dropped by the hub, not to be sent again); 4xx other than 408 / 429: never takes them
        const done = res.ok || (res.status >= 400 && res.status < 500 && res.status !== 408 && res.status !== 429);
        if (!done) break; // network or 5xx: kept for the next hello or report
        const sent = new Set(batch.map((s) => s.report.id));
        if (this.freezeId && sent.has(this.freezeId)) this.freezeId = null;
        this.queue = this.queue.filter((s) => !sent.has(s.report.id));
        this.save();
      }
    } finally {
      this.sending = false;
    }
  }

  /** For tests. */
  pending(): ErrorReport[] {
    return this.queue.map((s) => s.report);
  }

  private off() {
    const dropped = this.freezeId;
    this.freezeId = null;
    this.gate = "off";
    this.queue = [];
    if (dropped) {
      try {
        this.onFreezeDropped?.();
      } catch {
        // the watch must not break reporting
      }
    }
    if (this.timer !== null) this.deps.clearTimer(this.timer);
    this.timer = null;
    try {
      this.deps.storage?.removeItem(QUEUE_KEY);
    } catch {
      // no storage
    }
  }

  private schedule(ms: number) {
    if (this.gate !== "on") return;
    if (this.timer !== null) this.deps.clearTimer(this.timer);
    this.timer = this.deps.setTimer(() => {
      this.timer = null;
      void this.flush().catch(() => {});
    }, ms);
  }

  private guard(fn: () => void) {
    if (this.busy) return;
    this.busy = true;
    try {
      fn();
    } catch {
      // reporting must never become an error of its own
    } finally {
      this.busy = false;
    }
  }

  private build(error: unknown, level: ErrorLevel, mechanism?: string, componentStack?: string | null): ErrorReport | null {
    let type: string;
    let value: string;
    let frames: ErrorFrame[] = [];
    if (error instanceof Error || (error && typeof error === "object" && "message" in error)) {
      const e = error as Error;
      type = typeof e.name === "string" && e.name ? e.name : "Error";
      value = typeof e.message === "string" ? e.message : String(e.message);
      frames = parseStack(typeof e.stack === "string" ? e.stack : undefined, this.deps.origin);
    } else {
      type = mechanism === "unhandledrejection" ? "UnhandledRejection" : "Error";
      value = typeof error === "string" ? error : error === undefined ? "undefined" : safeString(error);
    }
    type = truncate(scrubText(type), 200);
    value = truncate(scrubText(value), MAX_MESSAGE);
    const exception: ErrorException = { type, value };
    if (frames.length) exception.frames = frames;
    const exceptions = [exception];
    // where a boundary caught it, as the outer exception: the error stays the innermost cause the hub fingerprints by
    const components = componentFrames(componentStack, this.deps.origin);
    if (components.length) exceptions.unshift({ type: "ComponentStack", value: `caught by ${mechanism ?? "a boundary"}`, frames: components });
    const report: ErrorReport = {
      id: this.deps.uuid(),
      source: "web",
      kind: "exception",
      level,
      time: new Date(this.deps.now()).toISOString(),
      ...this.deps.platform,
      message: truncate(`${type}: ${value}`, MAX_MESSAGE),
      exceptions,
    };
    if (this.crumbs.length) report.breadcrumbs = this.crumbs.slice();
    const tags = this.contextTags();
    if (mechanism) tags.mechanism = mechanism;
    if (Object.keys(tags).length) report.tags = tags;
    return report;
  }

  /** The operation's tags, only those in CONTEXT_TAGS' shapes. */
  private contextTags(): Record<string, string> {
    const tags: Record<string, string> = {};
    let ctx: Record<string, string> | null | undefined;
    try {
      ctx = this.deps.context?.();
    } catch {
      ctx = null;
    }
    for (const [key, shape] of Object.entries(CONTEXT_TAGS)) {
      const value = ctx?.[key];
      if (typeof value === "string" && shape.test(value)) tags[key] = value;
    }
    return tags;
  }

  private trim() {
    const cutoff = this.deps.now() - MAX_AGE_MS;
    this.queue = this.queue.filter((s) => Date.parse(s.report.time) >= cutoff);
    if (this.queue.length > MAX_QUEUE) this.queue = this.queue.slice(this.queue.length - MAX_QUEUE);
  }

  private load(): Stored[] {
    try {
      const raw = this.deps.storage?.getItem(QUEUE_KEY);
      const list: unknown = raw ? JSON.parse(raw) : [];
      if (!Array.isArray(list)) return [];
      const cutoff = this.deps.now() - MAX_AGE_MS;
      return list
        .filter((s): s is Stored => !!s && typeof s === "object" && !!(s as Stored).report?.id && typeof (s as Stored).report.time === "string")
        .filter((s) => Date.parse(s.report.time) >= cutoff)
        .slice(-MAX_QUEUE);
    } catch {
      return [];
    }
  }

  private save() {
    try {
      if (!this.deps.storage) return;
      if (this.queue.length) this.deps.storage.setItem(QUEUE_KEY, JSON.stringify(this.queue));
      else this.deps.storage.removeItem(QUEUE_KEY);
    } catch {
      // full or no storage: what is in memory is still sent
    }
  }
}

function topFrame(r: ErrorReport): string {
  const f = r.exceptions?.[0]?.frames?.at(-1);
  return f ? `${f.file}:${f.line}:${f.column}` : "";
}

/** Freeze frames, scrubbed again: a path only, at most MAX_FRAMES, innermost last as given.
 *  A path is not resolved against the page origin: `/assets/vendor.js` from another host must stay `in_app` false. */
function cleanFreezeFrames(frames: ErrorFrame[], origin: string): ErrorFrame[] {
  const out: ErrorFrame[] = [];
  for (const f of frames) {
    if (typeof f.file !== "string") continue;
    const pathOnly = f.file.startsWith("/") && !f.file.startsWith("//");
    const frame = scriptFrame(f.file, pathOnly ? "" : origin, f.function);
    if (!frame) continue;
    if (pathOnly) frame.in_app = f.in_app === true;
    out.push(frame);
    if (out.length >= MAX_FRAMES) break;
  }
  return out;
}

function safeString(v: unknown): string {
  try {
    return String(v);
  } catch {
    return "?";
  }
}

// ── the page's reporter ────────────────────────────────

let reporter: ErrorReporter | null = null;

/** Where the page's errors go instead while the Sentry SDK runs (lib/sentry/sentry-start.ts): reported there once, and
 *  not to the server's error reports. A frozen page is still reported here: the SDK has no such report. */
export interface SdkReporter {
  capture(error: unknown, how: { mechanism?: string; level?: "fatal" | "error" | "warning"; componentStack?: string | null }): void;
  crumb(category: string, message: string, level: "info" | "warning"): void;
}

let sdk: SdkReporter | null = null;

/** The Sentry SDK takes the page's errors from now on (null: the error reports take them again). */
export function setSdkReporter(r: SdkReporter | null) {
  sdk = r;
}

// The page's calls (lib/error-hook.ts, which the first screen carries instead of this module, #23420): they reach the
// reporter once it has started and can take the errors buffered during startup.
const pageSink: ErrorSink = {
  navigation(name) {
    reporter?.breadcrumb("navigation", name);
  },
  // a failed request to the hub; the reporter's own reports are left out
  request(method, path, status) {
    if (!reporter) return;
    const pattern = pathPattern(path);
    if (pattern === "/error-reports") return;
    reporter.breadcrumb("http", `${method.toUpperCase()} ${pattern} ${status || "network"}`, status >= 500 || status === 0 ? "error" : "warning");
  },
  boundary(error, boundary, chunk, componentStack) {
    if (sdk) sdk.capture(error, { level: chunk ? "warning" : "fatal", mechanism: boundary, componentStack });
    else reporter?.capture(error, { level: chunk ? "warning" : "fatal", mechanism: boundary, componentStack });
  },
  error(error, mechanism) {
    if (sdk) sdk.capture(error, { mechanism });
    else reporter?.capture(error, { mechanism });
  },
  pathPattern,
};
export { navigationCrumb, reportBoundary, reportError, requestCrumb } from "./error-hook";

/** Breadcrumb: one of the page's operations ended (lib/rum/rum.ts), by its name and how. */
export function opCrumb(name: string, status: string) {
  reporter?.breadcrumb("ui.op", `${name} ${status}`, status === "failed" ? "warning" : "info");
  sdk?.crumb("ui.op", `${name} ${status}`, status === "failed" ? "warning" : "info");
}

let operationContext: (() => Record<string, string> | null) | null = null;

/** What the page is doing, for the tags of the next report (lib/rum/rum.ts); null: nothing more. */
export function setErrorContext(fn: (() => Record<string, string> | null) | null) {
  operationContext = fn;
}

/** A frozen page, through the page's reporter. `false` when reporting is off or nothing was queued. */
export function reportFreeze(hit: { durationMs: number; mechanism: string; frames: ErrorFrame[]; startedAt?: number }): boolean {
  return reporter?.captureFreeze(hit) ?? false;
}

/** The queued freeze was dropped because the feature turned off. */
export function setFreezeDropListener(fn: (() => void) | null) {
  reporter?.setFreezeDropListener(fn);
}

/** Starts reporting for this page: the window's error events, and the hub's features from the store. */
export function startErrorReports(opts: {
  send: ReporterDeps["send"];
  subscribe: (l: () => void) => unknown;
  features: () => { online: boolean; features: readonly string[] };
  uuid: () => string;
}) {
  if (reporter || typeof window === "undefined") return;
  let storage: ReporterDeps["storage"] = null;
  try {
    storage = window.localStorage;
  } catch {
    // storage blocked: keep in memory only
  }
  const nav = navigator as Navigator & { userAgentData?: { platform?: string } };
  reporter = new ErrorReporter({
    storage,
    send: opts.send,
    now: Date.now,
    uuid: opts.uuid,
    origin: location.origin,
    platform: osOf(nav.userAgent ?? "", nav.userAgentData?.platform),
    setTimer: (fn, ms) => setTimeout(fn, ms),
    clearTimer: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
    context: () => operationContext?.() ?? null,
  });
  // The sink takes over from the temporary listeners before the permanent ones are attached.
  setErrorSink(pageSink);
  listenForWindowErrors();
  // The features a hello brings (each hello sets a new array): on or off from there on.
  let seen: readonly string[] | null = null;
  const check = () => {
    const { online, features } = opts.features();
    if (!online || features === seen) return;
    seen = features;
    reporter?.setFeatures(features);
  };
  opts.subscribe(check);
  check();
}

/** For tests: the page's reporter. */
export function setReporterForTest(r: ErrorReporter | null) {
  reporter = r;
  setErrorSink(r ? pageSink : null);
}
