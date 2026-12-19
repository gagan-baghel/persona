import type { Route } from "./router";
import { stripBase } from "./base";

// Give the newest page time after fetch takes it, even if the browser queues it for a connection.
const ITEMS_WAIT_MS = 4_000;
// Bound sidebar starvation even if assistant startup never gets as far as requesting items.
const MAX_WAIT_MS = 10_000;
let release: (() => void) | undefined;
const firstMessages = new Promise<void>((resolve) => { release = resolve; });
let itemsTimer: ReturnType<typeof setTimeout> | undefined;
let absoluteTimer: ReturnType<typeof setTimeout> | undefined;
let mainScreen = false;

// A throttled transcript can outlast the sidebar's four seconds. Give it up to ten seconds after startup
// strings arrive, while bounding the wait for background lazy code if the hub never answers.
const REST_CATALOG_MAX_WAIT_MS = 10_000;
let releaseRest: (() => void) | undefined;

export function isMainConversationAddress(): boolean {
  const { pathname, hash } = window.location;
  const path = stripBase(pathname);
  return /^\/(?:persona\/?)?$/.test(path) && !/^#\/?authorize-browser(?:\?|$)/.test(hash);
}

export function deferMainRestCatalog(): Promise<void> | undefined {
  if (!isMainConversationAddress()) return undefined;
  return new Promise<void>((resolve) => {
    const events = new AbortController();
    const options = { capture: true, signal: events.signal };
    const deadline = setTimeout(openRestCatalogGate, REST_CATALOG_MAX_WAIT_MS);
    releaseRest = () => {
      clearTimeout(deadline);
      events.abort();
      releaseRest = undefined;
      resolve();
    };
    // Capture intent even if an overlay stops the event from bubbling.
    window.addEventListener("pointerdown", openRestCatalogGate, options);
    window.addEventListener("keydown", openRestCatalogGate, options);
  });
}

export function openRestCatalogGate(): void {
  releaseRest?.();
}

export function isFirstScreenGateOpen(): boolean {
  return release === undefined;
}

/** The app has mounted its main conversation and its first items are still due. */
export function isMainFirstScreenPending(): boolean {
  return mainScreen && !isFirstScreenGateOpen();
}

export function afterFirstMessages(): Promise<void> {
  if (release) absoluteTimer ??= setTimeout(releaseSidebar, MAX_WAIT_MS);
  return firstMessages;
}

/** Run now unless the main conversation's first messages are pending. */
export function whenFirstMessages(run: () => void): () => void {
  if (!isMainFirstScreenPending()) {
    run();
    return () => {};
  }
  let cancelled = false;
  void afterFirstMessages().then(() => {
    if (!cancelled) run();
  });
  return () => { cancelled = true; };
}

export function startFirstScreenItemsCap(): void {
  if (release) itemsTimer ??= setTimeout(releaseSidebar, ITEMS_WAIT_MS);
}

export function openFirstScreenGate(): void {
  openRestCatalogGate();
  releaseSidebar();
}

function releaseSidebar(): void {
  if (!release) return;
  clearTimeout(itemsTimer);
  clearTimeout(absoluteTimer);
  release();
  release = undefined;
}

export function openFirstScreenGateForRoute(route: Route): void {
  if (route.name !== "persona" || route.sid) openFirstScreenGate();
  else mainScreen = true;
}
