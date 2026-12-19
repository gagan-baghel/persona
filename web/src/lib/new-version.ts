// An open page picks up a new web build (#4331; docs/web/web.md "New versions"). The service worker already serves a
// fresh index.html to every navigation, but a page that stays open never navigates again, so it kept the old build for
// days. The page asks the hub for its shell now and then (on a reconnect, when it comes back to the front, every few
// minutes) and compares the entry script the shell loads with the one this page runs; the build's file names carry
// their content hash, so a new build always names another one. That covers a web-only deploy, which leaves the hub's
// own version (hello `server_version`, /api/v1/health) unchanged.
//
// When a new build is found, the page asks the service worker to cache its shell and startup files. The page reloads
// by itself once preparation finishes or 20 seconds pass, and when nothing would be lost. The page must be idle
// (no key or pointer for a while, or hidden), with no draft or open dialog or menu. A busy page shows a toast right
// away and keeps looking for a quiet moment. Its Reload button skips the preparation wait.
//
// Something live that a reload would end holds it (holdReload, #22594): a meeting recorded in this page looks idle to
// the checks above (nobody types, the tab is often hidden), and a reload would end it behind the owner's back. While held
// the page never reloads by itself; the toast says why (the holder's words) and the reload comes once the last hold goes
// and the page is quiet.
import { BASE } from "./base";
import { clientCompatRefusal, onClientCompatRefusal, type ClientCompatRefusal } from "./api";
import { reloadClearingShell } from "./chunk-recovery";
import { onHello } from "./store";

/** How long the page has to be left alone before it reloads by itself. */
export const QUIET_MS = 60_000;
/** How often an open page asks for the shell. */
export const CHECK_EVERY_MS = 5 * 60_000;
/** A check asked for within this long of the last one is skipped (focus flapping, several reconnects). */
export const CHECK_GAP_MS = 20_000;
/** While a new build waits for a quiet moment, how often the page looks again. */
export const WAIT_TICK_MS = 15_000;
/** How long automatic reload waits for the worker to prepare the new shell. */
export const PREPARE_MAX_MS = 20_000;
/** A copy of sw-shell.ts KEEP_SHELL_MESSAGE. A shared import would create a chunk the classic worker can't load. */
export const KEEP_SHELL_MESSAGE = "persona.keep-shell";

/** The entry script a shell loads (its `<script type="module" src="./assets/…">`), null when it has none: not the
 *  app's shell (a sign-in page of a layer in front of the hub) or a dev server. */
export function shellEntry(html: string): string | null {
  for (const m of html.matchAll(/<script\b[^>]*>/gi)) {
    const tag = m[0];
    if (!/\btype=["']?module\b/i.test(tag)) continue;
    const src = /\bsrc=["']?\.?(\/assets\/[^"'\s?#>]+)/i.exec(tag);
    if (src) return src[1];
  }
  return null;
}

/** All the build's files a shell names up front (its entry script, stylesheets and preloads), sorted: a build that
 *  changed only its global stylesheet keeps the entry's name but not this. "" for a page that is not the app's. */
export function shellFingerprint(html: string): string {
  if (!shellEntry(html)) return "";
  const out = new Set<string>();
  for (const m of html.matchAll(/(?:src|href)=["']?\.?(\/assets\/[^"'\s?#>]+)/g)) out.add(m[1]);
  return [...out].sort().join(" ");
}

/** Whether `served` is another build than `running` (unknown on either side is no). */
export function isNewBuild(running: string | null, served: string | null): boolean {
  return !!running && !!served && running !== served;
}

export interface Calm {
  /** The page is in the background (another tab, minimized). */
  hidden: boolean;
  /** A text field holds something typed and not sent, or has the focus. */
  draft: boolean;
  /** A dialog, sheet or menu is open. */
  overlay: boolean;
  /** Milliseconds since the last key, pointer or wheel. */
  quietMs: number;
  /** Why something live holds the reload now (holdReload), in the holder's words; none while nothing does. */
  held?: string;
}

/** Whether the page may reload itself now: never over a draft, an open dialog or something live that holds it; else
 *  when hidden or left alone. */
export function mayReload(c: Calm): boolean {
  if (c.draft || c.overlay || c.held) return false;
  return c.hidden || c.quietMs >= QUIET_MS;
}

const EDITABLE = 'textarea, input:not([type]), input[type="text"], input[type="search"], input[type="url"], input[type="email"], input[type="number"], [contenteditable=""], [contenteditable="true"]';
const OVERLAY = '[role="dialog"], [role="alertdialog"], [role="menu"], [aria-modal="true"], dialog[open]';

/** Whether `doc` has a draft: a text field with something in it (an empty one with the focus, such as the composer
 *  a chat focuses by itself, is none; typing keeps the page from being quiet anyway). */
export function hasDraft(doc: Document): boolean {
  return editableDraftValues(doc).length > 0;
}

function editableDraftValues(doc: Document): string[] {
  const values: string[] = [];
  for (const el of doc.querySelectorAll<HTMLElement>(EDITABLE)) {
    if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) {
      if (!el.disabled && !el.readOnly && el.value.trim() !== "") values.push(el.value.trim());
    } else {
      const text = (el.textContent ?? "").trim();
      if (text !== "") values.push(text);
    }
  }
  return values;
}

/** True only when the page has unsent text AND every non-empty editable field's text is verified in persistent draft storage. */
export function hasVerifiedSavedDraft(
  doc: Document,
  storage?: Pick<Storage, "length" | "key" | "getItem"> | null,
): boolean {
  const values = editableDraftValues(doc);
  if (values.length === 0) return false;
  let store = storage;
  if (store === undefined) {
    try {
      store = typeof localStorage === "undefined" ? null : localStorage;
    } catch {
      store = null;
    }
  }
  if (!store) return false;
  const saved: string[] = [];
  try {
    for (let i = 0; i < store.length; i++) {
      const key = store.key(i);
      if (!key || !/(?:^|[.:])draft:/.test(key)) continue;
      const val = store.getItem(key)?.trim();
      if (val) saved.push(val);
    }
  } catch {
    return false;
  }
  if (saved.length === 0) return false;
  return values.every((value) => saved.some((stored) => stored === value || stored.includes(value)));
}

export function hasOverlay(doc: Document): boolean {
  return doc.querySelector(OVERLAY) !== null;
}

let lastInput: number | undefined;

/** Milliseconds since the page's last key, pointer or wheel; the first call starts counting, from then. */
export function quietMs(): number {
  if (lastInput === undefined) {
    lastInput = Date.now();
    for (const ev of ["keydown", "pointerdown", "wheel", "touchstart"]) addEventListener(ev, () => (lastInput = Date.now()), { capture: true, passive: true });
  }
  return Date.now() - lastInput;
}

const holds = new Map<symbol, () => string>();

/** Holds this page's own reloads (a new build's, a language another tab picked) while something live would be lost,
 *  `why` saying so in the update's toast; returns the release. The newest hold's words are shown. */
export function holdReload(why: () => string): () => void {
  const key = Symbol("hold");
  holds.set(key, why);
  return () => void holds.delete(key);
}

/** The newest hold's words, none without a hold. */
export function reloadHeld(): string | undefined {
  const last = [...holds.values()].at(-1);
  return last?.();
}

/** This page's calm now: whether it may reload itself (mayReload) for a new build or a language another tab picked
 *  (lib/language-sync.ts). */
export function pageCalm(): Calm {
  return { hidden: document.visibilityState === "hidden", draft: hasDraft(document), overlay: hasOverlay(document), quietMs: quietMs(), held: reloadHeld() };
}

/** What the checker needs from the world; tests swap it. */
export interface NewVersionDeps {
  running: () => string | null;
  fetchShell: () => Promise<string>;
  prepare?: () => Promise<unknown>;
  calm: () => Calm;
  reload: () => void;
  /** Says a new build waits, with the reload at hand; `held`: what holds it (holdReload), in the holder's words. */
  notify: (reloadNow: () => void, held?: string) => void;
  now: () => number;
}

/** One page's checker: `check` asks for the shell, `tick` reloads once preparation is done and the page is calm. */
export function newVersionChecker(deps: NewVersionDeps) {
  let last = -Infinity;
  // the shell of this page's own build as the hub first served it: what a later shell is compared with in full
  let baseline = "";
  let waiting = false;
  let prepared = !deps.prepare;
  let told = false;
  let gone = false;
  const reloadNow = () => {
    if (gone) return;
    gone = true;
    deps.reload();
  };
  const tick = () => {
    if (!waiting || gone) return;
    const calm = deps.calm();
    if (mayReload(calm)) {
      if (prepared) reloadNow();
      return;
    }
    if (!told) {
      told = true;
      deps.notify(reloadNow, calm.held);
    }
  };
  const startWaiting = () => {
    if (waiting) return;
    waiting = true;
    const { prepare } = deps;
    if (!prepare) return;
    const finish = () => {
      if (prepared) return;
      prepared = true;
      clearTimeout(timer);
      tick();
    };
    const timer = setTimeout(finish, PREPARE_MAX_MS);
    void Promise.resolve().then(prepare).then(finish, finish);
  };
  const check = async (force = false) => {
    const now = deps.now();
    if (waiting || gone || (!force && now - last < CHECK_GAP_MS)) return tick();
    last = now;
    let html: string;
    try {
      html = await deps.fetchShell();
    } catch {
      return; // the hub out of reach: the next check asks again
    }
    const entry = shellEntry(html);
    const print = shellFingerprint(html);
    if (isNewBuild(deps.running(), entry)) startWaiting();
    else if (entry && entry === deps.running()) {
      if (!baseline) baseline = print;
      else if (print !== baseline) startWaiting();
    }
    tick();
  };
  return { check, tick, waiting: () => waiting };
}

/** The entry script this page runs. */
export function runningEntry(doc: Document): string | null {
  for (const s of doc.querySelectorAll<HTMLScriptElement>('script[type="module"][src]')) {
    const src = /\.?(\/assets\/[^"'\s?#]+)/.exec(s.getAttribute("src") ?? "");
    if (src) return src[1];
  }
  return null;
}

/** Ask the active worker to cache the current shell and its startup files. Any reply ends the wait. */
export async function prepareShell(): Promise<void> {
  const sw = navigator.serviceWorker;
  if (!sw) return;
  const deadline = performance.now() + PREPARE_MAX_MS;
  const reg = await sw.getRegistration();
  if (!reg) return;
  await reg.update().catch(() => {});
  const active = reg.active;
  const remaining = deadline - performance.now();
  if (!active || remaining <= 0) return;

  const { port1, port2 } = new MessageChannel();
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    await new Promise<void>((resolve) => {
      timer = setTimeout(resolve, remaining);
      port1.onmessage = () => resolve();
      active.postMessage({ type: KEEP_SHELL_MESSAGE }, [port2]);
    });
  } finally {
    clearTimeout(timer);
    port1.close();
    port2.close();
  }
}

function begin(notify: (reloadNow: () => void, held?: string) => void) {
  if (!import.meta.env.PROD || typeof document === "undefined") return;
  const running = runningEntry(document);
  if (!running) return;
  quietMs(); // the page's quiet counts from here
  const checker = newVersionChecker({
    running: () => running,
    fetchShell: async () => {
      const r = await fetch(`${BASE}/`, { cache: "no-store", credentials: "same-origin", headers: { Accept: "text/html" } });
      if (!r.ok || r.redirected) throw new Error(String(r.status));
      return r.text();
    },
    prepare: prepareShell,
    calm: pageCalm,
    reload: () => {
      // Give the browser up to three seconds to check for a newer service worker before navigating.
      const sw = navigator.serviceWorker;
      const update = sw ? sw.getRegistration().then((reg) => reg?.update()).catch(() => {}) : Promise.resolve();
      void Promise.race([update, new Promise((r) => setTimeout(r, 3000))]).then(() => location.reload());
    },
    notify,
    now: () => Date.now(),
  });
  document.addEventListener("visibilitychange", () => void (document.visibilityState === "hidden" ? checker.tick() : checker.check()));
  addEventListener("online", () => void checker.check());
  setInterval(() => void checker.check(), CHECK_EVERY_MS);
  setInterval(() => checker.waiting() && checker.tick(), WAIT_TICK_MS);
  // at once too: a hello that came before this module loaded would otherwise leave the first check to the interval
  void checker.check(true);
  return checker;
}

/** From main.tsx: starts checking in a built page (never under Vite's dev server, whose modules aren't a build). */
export function startNewVersion(notify: (reloadNow: () => void, held?: string) => void) {
  const checker = begin(notify);
  // a hub that came back (a restart, a deploy) is asked at once
  if (checker) onHello(() => void checker.check(true));
}

export interface AppTooOldDeps {
  calm: () => Calm;
  draftSaved: () => boolean;
  reload: () => void;
  notify: (reloadNow: () => void, info: { draftSaved: boolean; held?: string }) => void;
}

const COMPAT_RELOAD_WINDOW_MS = 5 * 60_000;

function reserveCompatReload(): boolean {
  try {
    const key = `persona.compatReload:${runningEntry(document) ?? "dev"}`;
    const last = sessionStorage.getItem(key);
    const now = Date.now();
    if (last !== null && now - Number(last) < COMPAT_RELOAD_WINDOW_MS) return false;
    sessionStorage.setItem(key, String(now));
    return true;
  } catch {
    return false;
  }
}

/** Coordinates an open tab after the Hub rejects it with app_too_old: reuses mayReload() so active editors,
 *  drafts, open dialogs, and live holds are never force-reloaded, and promises saved drafts only when verified. */
export function appTooOldCoordinator(deps: AppTooOldDeps) {
  let active = false;
  let told = false;
  let gone = false;
  const reloadNow = () => {
    if (gone) return;
    gone = true;
    deps.reload();
  };
  const tick = () => {
    if (!active || gone) return;
    const calm = deps.calm();
    if (mayReload(calm)) {
      if (reserveCompatReload()) return reloadNow();
      active = false;
    }
    if (!told) {
      told = true;
      deps.notify(reloadNow, { draftSaved: calm.draft && deps.draftSaved(), held: calm.held });
    }
  };
  const trigger = () => {
    if (active || told || gone) return;
    active = true;
    tick();
  };
  return { trigger, tick, active: () => active };
}

/** Watches runtime compatibility refusals (WS or HTTP 409 app_too_old / hub_too_old) in both dev and prod builds. */
export function startCompatGuard(handlers: {
  onAppTooOld: (reloadNow: () => void, info: { draftSaved: boolean; held?: string }) => void;
  onHubTooOld?: (reloadNow: () => void, refusal: ClientCompatRefusal) => void;
}): () => void {
  if (typeof document === "undefined") return () => {};
  quietMs();
  const reload = () => reloadClearingShell();
  const coordinator = appTooOldCoordinator({
    calm: pageCalm,
    draftSaved: () => hasVerifiedSavedDraft(document),
    reload,
    notify: handlers.onAppTooOld,
  });
  let toldHubTooOld = false;
  const handle = (refusal: ClientCompatRefusal) => {
    if (refusal.code === "app_too_old") {
      coordinator.trigger();
    } else if (refusal.code === "hub_too_old" && !toldHubTooOld) {
      toldHubTooOld = true;
      handlers.onHubTooOld?.(reload, refusal);
    }
  };
  const onVisibility = () => {
    if (document.visibilityState === "hidden") coordinator.tick();
  };
  document.addEventListener("visibilitychange", onVisibility);
  const interval = setInterval(() => {
    if (coordinator.active()) coordinator.tick();
  }, WAIT_TICK_MS);
  const off = onClientCompatRefusal(handle);
  const current = clientCompatRefusal();
  if (current) handle(current);
  return () => {
    off();
    document.removeEventListener("visibilitychange", onVisibility);
    clearInterval(interval);
  };
}
