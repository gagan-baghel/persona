// Runs one html card (#4215, docs/assistant/assistant-views.md "Free-form HTML rendering"): its code in a worker
// (html-runtime.worker.ts, QuickJS), its drawing in a frame of an opaque origin (sandbox="allow-scripts" only) whose
// CSP lets nothing load and runs nothing but its own script (frame.js, by nonce). Every operation is checked here on
// the way through (sanitize.ts). The worker is terminated from here when the card stops, when it takes too long to
// answer a ping, or when it draws past the bounds (limits.ts).
//
// Why the frame runs a script of its own: WebKit runs no listener in a frame without allow-scripts, the page's
// included, so a script-less frame can't tell the page what the user did there.
import wasmUrl from "@jitl/quickjs-wasmfile-release-sync/wasm?url";
import { buildVerifiedBundleAssets, relativeAssets, workerResources } from "./bundle-assets";
import { ACTION_BYTES_MOST, FRAME_MESSAGE_BYTES_MOST, PING_MS, RUNNING_NARROW, RUNNING_WIDE, runtimeLimits, STALL_MS, type RuntimeProfile } from "./limits";
import FRAME_SCRIPT from "./frame.js?raw";
import { CONTENT_MOST } from "./height";
import type { ActionPayload, ActionResult, BundleResources, CardInfo, FromWorker, GuestEvent, StopReason, ToWorker } from "./protocol";
import { FRAME_SANDBOX, frameNonce, frameShell, LimitError, Sanitizer, type Clean } from "./sanitize";

let compiled: Promise<WebAssembly.Module> | null = null;

/** QuickJS, compiled once on the page and handed to every card's worker (which itself loads nothing). */
export function runtimeModule(): Promise<WebAssembly.Module> {
  compiled ??= (async () => {
    const res = await fetch(wasmUrl);
    if (!res.ok) throw new Error(`QuickJS: ${res.status}`);
    try {
      return await WebAssembly.compileStreaming(res.clone());
    } catch {
      return WebAssembly.compile(await res.arrayBuffer());
    }
  })();
  compiled.catch(() => (compiled = null));
  return compiled;
}

export type RuntimeState = { kind: "loading" } | { kind: "running" } | { kind: "stopped"; reason: StopReason | "user" };

export interface RunOptions {
  /** An iframe already in the page, its sandbox exactly FRAME_SANDBOX ("allow-scripts"); checked before anything runs. */
  frame: HTMLIFrameElement;
  html: string;
  info: CardInfo;
  /** A bridge call the card made: true when the user confirmed it and it went through. */
  onBridge: (kind: "reply" | "open", value: string) => Promise<boolean>;
  onState: (s: RuntimeState) => void;
  /** How tall what the card draws is, in CSS pixels, whenever that changes (frame.js). */
  onHeight?: (height: number) => void;
  /** The card's own errors (an exception in its code): what the first one says. */
  onError?: (message: string) => void;
  /** Runtime profile: "card" (default, assistant HTML cards) or "extension_web" (Tier 1 extension Web bundles). */
  profile?: RuntimeProfile;
  /** Sealed image, font and data assets, only for extension_web. */
  bundleAssets?: Readonly<Record<string, string>>;
  bundleEntry?: string;
  bundleResources?: BundleResources;
  /** A privileged bundle action from one live, trusted click. */
  onAction?: (action: string, payload: ActionPayload, signal: AbortSignal) => Promise<ActionResult | false>;
  /** Semantic `--p-*` theme variables injected into the initial frame shell. */
  themeVars?: Readonly<Record<string, string>>;
  /** Made for tests: another worker (the same code, another URL). */
  worker?: () => Worker;
}

export interface RunningCard {
  stop(): void;
  /** Hot-updates `--p-*` theme variables and color-scheme inside the running display frame without reloading. */
  updateTheme?(dark: boolean, vars: Readonly<Record<string, string>>): void;
}

const newWorker = () => new Worker(new URL("./html-runtime.worker.ts", import.meta.url), { type: "module", name: "persona-html-card" });

export function runCard(o: RunOptions): RunningCard {
  let worker: Worker | null = null;
  let done = false;
  let watchdog: ReturnType<typeof setInterval> | undefined;
  let resizer: ResizeObserver | undefined;
  const cleanups: (() => void)[] = [];
  const batches: number[] = [];
  const actionController = new AbortController();

  let sendTheme: ((dark: boolean, vars: Readonly<Record<string, string>>) => void) | null = null;
  let queuedTheme: { dark: boolean; vars: Readonly<Record<string, string>> } | null = null;

  const finish = (reason: StopReason | "user") => {
    if (done) return;
    done = true;
    sendTheme = null;
    queuedTheme = null;
    worker?.terminate();
    worker = null;
    actionController.abort();
    if (watchdog) clearInterval(watchdog);
    resizer?.disconnect();
    for (const c of cleanups) c();
    o.onState({ kind: "stopped", reason });
  };

  const post = (m: ToWorker, transfer: Transferable[] = []) => worker?.postMessage(m, transfer);

  (async () => {
    o.onState({ kind: "loading" });
    let module: WebAssembly.Module;
    try {
      module = await runtimeModule();
    } catch {
      return finish("crash");
    }
    if (done) return;
    // the frame must be sandboxed exactly so before anything is drawn in it
    if (o.frame.getAttribute("sandbox") !== FRAME_SANDBOX) return finish("crash");
    const profile: RuntimeProfile = o.profile ?? "card";
    const action = profile === "extension_web" ? o.onAction : undefined;
    const lim = runtimeLimits(profile);
    if (profile === "extension_web" && new TextEncoder().encode(o.html).length > lim.htmlBytesMost) return finish("size");
    const allowHover = profile === "extension_web";
    const entry = o.bundleEntry ?? "";
    const bundleAssets = profile === "extension_web" && o.bundleAssets
      ? buildVerifiedBundleAssets(relativeAssets(o.bundleAssets, entry), { maxImageBytes: lim.imageBytesMost })
      : undefined;
    const nonce = frameNonce();
    const sanitizer = new Sanitizer({ limits: lim, ...(bundleAssets ? { bundleAssets } : {}) });
    let frameReady = false;
    const pending: Clean[][] = [];
    const pendingBitmaps = new Map<number, ImageBitmap>();
    const toFrame = (m: Record<string, unknown>, transfer: Transferable[] = []) => o.frame.contentWindow?.postMessage({ ...m, n: nonce }, "*", transfer);
    const sendBitmap = (id: number, bitmap: ImageBitmap) => {
      if (sanitizer.tagOf(id) === "canvas" && o.frame.contentWindow) {
        try {
          toFrame({ bm: id, b: bitmap }, [bitmap]);
          return;
        } catch {
          // Close the bitmap below if transfer failed.
        }
      }
      bitmap.close();
    };
    cleanups.push(() => {
      for (const bitmap of pendingBitmaps.values()) bitmap.close();
      pendingBitmaps.clear();
    });
    sendTheme = (dark, vars) => {
      if (done) return;
      if (frameReady) toFrame({ theme: { dark, vars } });
      else queuedTheme = { dark, vars };
    };
    // The frame's messages: from this frame's window only (its origin is "null", so never judged by origin), carrying
    // its nonce, in the shape frame.js sends, within a rate. Only an actual
    // click in this display can mint a one-use action permit.
    const events: number[] = [];
    let gestureSeq = 0;
    let permit: { id: number; until: number } | undefined;
    let actionPending = false;
    const onFrame = (e: MessageEvent) => {
      const m = e.data as { n?: unknown; ready?: unknown; ev?: unknown; gesture?: unknown } | null;
      if (done || e.source !== o.frame.contentWindow || !m || typeof m !== "object" || m.n !== nonce) return;
      const now = performance.now();
      events.push(now);
      while (events.length && events[0] < now - 1000) events.shift();
      if (events.length > lim.frameEventsPerSecondMost) return;
      if (!frameMessageFits(m)) return;
      if (m.ready === true && !frameReady) {
        frameReady = true;
        if (allowHover) toFrame({ hover: true });
        if (queuedTheme) {
          toFrame({ theme: queuedTheme });
          queuedTheme = null;
        }
        for (const ops of pending.splice(0)) toFrame({ ops });
        const queuedBitmaps = [...pendingBitmaps];
        pendingBitmaps.clear();
        for (const [id, bitmap] of queuedBitmaps) sendBitmap(id, bitmap);
        return;
      }
      const h = (m as { h?: unknown }).h;
      if (typeof h === "number") {
        if (Number.isFinite(h) && h >= 0 && h <= CONTENT_MOST) o.onHeight?.(h);
        return;
      }
      const event = guestEvent(m.ev, sanitizer, { allowHover });
      if (!event) return;
      if (action && m.gesture === true && event.type === "click" && event.button === 0 && !actionPending) {
        permit = { id: ++gestureSeq, until: now + 1000 };
        post({ type: "event", event, gesture: permit.id });
      } else {
        post({ type: "event", event });
      }
    };
    window.addEventListener("message", onFrame);
    cleanups.push(() => window.removeEventListener("message", onFrame));
    o.frame.srcdoc = frameShell(o.info.dark, nonce, FRAME_SCRIPT, o.themeVars, profile);

    worker = (o.worker ?? newWorker)();
    worker.onerror = () => finish("crash");
    let lastPong = performance.now();
    worker.onmessage = (e: MessageEvent<FromWorker>) => {
      if (done) {
        if (e.data?.type === "bitmap") e.data.bitmap.close();
        return;
      }
      const m = e.data;
      switch (m.type) {
        case "ops": {
          const now = performance.now();
          batches.push(now);
          while (batches.length && batches[0] < now - 1000) batches.shift();
          if (batches.length > lim.batchesPerSecondMost) return finish("size");
          let ops: Clean[];
          try {
            ops = sanitizer.clean(JSON.parse(m.ops));
          } catch (err) {
            return finish(err instanceof LimitError ? "size" : "crash");
          }
          if (!frameReady && pendingBitmaps.size) {
            for (const [id, bitmap] of pendingBitmaps) {
              if (sanitizer.tagOf(id) !== "canvas") {
                bitmap.close();
                pendingBitmaps.delete(id);
              }
            }
          }
          if (!ops.length) return;
          if (frameReady) toFrame({ ops });
          else pending.push(ops);
          return;
        }
        case "bitmap": {
          if (sanitizer.tagOf(m.id) !== "canvas") {
            m.bitmap.close();
            return;
          }
          if (frameReady) {
            sendBitmap(m.id, m.bitmap);
          } else {
            pendingBitmaps.get(m.id)?.close();
            pendingBitmaps.set(m.id, m.bitmap);
          }
          return;
        }
        case "bridge": {
          if (profile === "extension_web") {
            post({ type: "settle", id: m.id, ok: false });
            return;
          }
          const { id } = m;
          o.onBridge(m.kind, m.value).then(
            (ok) => !done && post({ type: "settle", id, ok }),
            () => !done && post({ type: "settle", id, ok: false }),
          );
          return;
        }
        case "action": {
          if (!action || !permit || permit.id !== m.gesture || performance.now() >= permit.until || actionPending) {
            post({ type: "settle", id: m.id, ok: false });
            return;
          }
          permit = undefined;
          const payload = decodeActionPayload(m.action, m.payload);
          if (!payload) {
            post({ type: "settle", id: m.id, ok: false });
            return;
          }
          actionPending = true;
          void action(m.action, payload, actionController.signal).then(
            (result) => {
              if (!done) post({ type: "settle", id: m.id, ok: result !== false,
                ...(result !== false ? { result: JSON.stringify(result) } : {}) });
            },
            () => { if (!done) post({ type: "settle", id: m.id, ok: false }); },
          ).finally(() => { actionPending = false; });
          return;
        }
        case "error":
          o.onError?.(m.message);
          return;
        case "ready":
          o.onState({ kind: "running" });
          return;
        case "stop":
          return finish(m.reason);
        case "pong":
          lastPong = performance.now();
          return;
      }
    };
    let n = 0;
    watchdog = setInterval(() => {
      if (performance.now() - lastPong > STALL_MS) return finish("time");
      post({ type: "ping", n: ++n });
    }, PING_MS);
    if (typeof ResizeObserver !== "undefined") {
      let lastW = o.info.width;
      let lastH = o.info.height;
      resizer = new ResizeObserver(() => {
        const w = Math.round(o.frame.clientWidth);
        const h = profile === "extension_web" ? Math.round(o.frame.clientHeight) || o.info.height : o.info.height;
        if (w && (w !== lastW || h !== lastH)) post({ type: "resize", width: (lastW = w), height: (lastH = h) });
      });
      resizer.observe(o.frame);
    }
    const startInfo: CardInfo = profile === "extension_web"
      ? { ...o.info, profile, bridge: action ? "extension_action" : "none" }
      : o.info;
    const resources = profile === "extension_web" ? workerResources(entry, o.bundleResources, bundleAssets) : undefined;
    post({ type: "start", module, html: o.html, info: startInfo, profile, resources });
  })().catch(() => finish("crash"));

  return {
    stop: () => finish("user"),
    updateTheme: (dark, vars) => {
      if (done) return;
      if (sendTheme) sendTheme(dark, vars);
      else queuedTheme = { dark, vars };
    },
  };
}

const EVENT_TYPES = new Set(["click", "input", "change", "keydown", "toggle", "focus"]);
const HOVER_EVENT_TYPES = new Set(["pointerenter", "pointerleave", "mouseenter", "mouseleave", "blur"]);
const POINTER_TYPES = new Set(["mouse", "pen", "touch"]);
const MESSAGE_KEYS = new Set(["n", "ready", "ev", "h", "gesture"]);
const EVENT_KEYS = new Set([
  "type", "target", "relatedTarget", "pointerType", "value", "checked", "open", "selectedIndex",
  "key", "code", "repeat", "button", "shiftKey", "ctrlKey", "altKey", "metaKey",
]);

/** A frame message's shape and size: only the keys frame.js sends, within FRAME_MESSAGE_BYTES_MOST. */
export function frameMessageFits(m: object): boolean {
  if (Object.keys(m).some((k) => !MESSAGE_KEYS.has(k))) return false;
  const gesture = (m as { gesture?: unknown }).gesture;
  if (gesture !== undefined && gesture !== true) return false;
  const h = (m as { h?: unknown }).h;
  if (h !== undefined && typeof h !== "number") return false;
  const ev = (m as { ev?: unknown }).ev;
  if (ev !== undefined && (!ev || typeof ev !== "object" || Object.keys(ev).some((k) => !EVENT_KEYS.has(k)))) return false;
  try {
    return JSON.stringify(m).length <= FRAME_MESSAGE_BYTES_MOST;
  } catch {
    return false;
  }
}

function decodeActionPayload(action: string, json: string): ActionPayload | null {
  if (typeof action !== "string" || !/^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$/.test(action) ||
      typeof json !== "string" || json.length > ACTION_BYTES_MOST || new TextEncoder().encode(json).length > ACTION_BYTES_MOST) return null;
  try {
    const data = JSON.parse(json) as ActionPayload;
    return data && typeof data === "object" && !Array.isArray(data)
      && Object.values(data).every((value) => typeof value === "string") ? data : null;
  } catch {
    return null;
  }
}

/** What the frame says the user did, as the guest takes it: a known node, the event's fields with their types. */
export function guestEvent(raw: unknown, s: Pick<Sanitizer, "has">, opts?: { allowHover?: boolean }): GuestEvent | null {
  if (!raw || typeof raw !== "object") return null;
  const r = raw as Record<string, unknown>;
  const target = Number(r.target);
  const typeAllowed = typeof r.type === "string" && (EVENT_TYPES.has(r.type) || (!!opts?.allowHover && HOVER_EVENT_TYPES.has(r.type)));
  if (!typeAllowed || !Number.isSafeInteger(target) || !s.has(target)) return null;
  const e: GuestEvent = { type: r.type as string, target };
  if (opts?.allowHover && r.relatedTarget !== undefined) {
    const rel = Number(r.relatedTarget);
    if (Number.isSafeInteger(rel) && s.has(rel)) e.relatedTarget = rel;
  }
  if (opts?.allowHover && typeof r.pointerType === "string" && POINTER_TYPES.has(r.pointerType)) {
    e.pointerType = r.pointerType as GuestEvent["pointerType"];
  }
  if (typeof r.value === "string") e.value = r.value.slice(0, 64 * 1024);
  if (typeof r.checked === "boolean") e.checked = r.checked;
  if (typeof r.open === "boolean") e.open = r.open;
  if (typeof r.selectedIndex === "number" && Number.isSafeInteger(r.selectedIndex)) e.selectedIndex = r.selectedIndex;
  if (typeof r.key === "string") e.key = r.key.slice(0, 32);
  if (typeof r.code === "string" && /^[A-Za-z0-9_]{1,32}$/.test(r.code)) e.code = r.code;
  if (typeof r.repeat === "boolean") e.repeat = r.repeat;
  if (typeof r.button === "number" && Number.isInteger(r.button) && r.button >= 0 && r.button <= 2) e.button = r.button;
  for (const k of ["shiftKey", "ctrlKey", "altKey", "metaKey"] as const) if (typeof r[k] === "boolean") e[k] = r[k] as boolean;
  return e;
}

// ── how many cards run at once ──

interface Slot {
  at: number;
  evict: () => void;
}
const running = new Set<Slot>();

const most = () => (typeof matchMedia === "function" && matchMedia("(max-width: 640px)").matches ? RUNNING_NARROW : RUNNING_WIDE);

/**
 * A place for one more card to run, or null when as many run as may. `force` (the user pressed Run): the card
 * that has run longest gives its place up (`evict`).
 */
export function claimSlot(evict: () => void, force = false): Slot | null {
  if (running.size >= most()) {
    if (!force) return null;
    const oldest = [...running].sort((a, b) => a.at - b.at)[0];
    running.delete(oldest);
    oldest.evict();
  }
  const s = { at: performance.now(), evict };
  running.add(s);
  return s;
}

export function releaseSlot(s: Slot | null | undefined) {
  if (s) running.delete(s);
}

/** How many run now (tests). */
export const runningCount = () => running.size;
