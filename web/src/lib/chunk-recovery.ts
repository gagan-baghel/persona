// Stale-chunk reload recovery shared by startup (main.tsx) and route boundaries (views/PageBoundary.tsx).
// Kept free of React and i18n so main.tsx can recover before either has loaded.

/** sw-routes.ts SHELL_CACHE, written again: importing a value from the worker's module splits it into a shared chunk
 *  that classic sw.js cannot import (sw-entry-check.ts); tested equal in startup-recovery.test.ts. */
export const SHELL_CACHE_NAME = "persona-shell-v2";

const RELOADED = "persona.chunkReload";
const RELOAD_WINDOW_MS = 60_000;

/** Whether an error is a chunk that would not load (a dynamic import whose file is gone, a bad MIME type, or a network failure). */
export function isChunkError(e: unknown): boolean {
  const msg = e instanceof Error ? `${e.name} ${e.message}` : String(e);
  return /dynamically imported module|Importing a module script failed|error loading dynamically|not a valid JavaScript MIME type|ChunkLoadError/i.test(msg);
}

/** Whether to reload for this error: a chunk error, and not one we already reloaded for in the last minute. */
export function reloadsFor(
  e: unknown,
  lastReload: number | null,
  now: number,
  match: (error: unknown) => boolean = isChunkError,
): boolean {
  return match(e) && (lastReload === null || now - lastReload > RELOAD_WINDOW_MS);
}

function lastReload(): number | null {
  try {
    const v = Number(sessionStorage.getItem(RELOADED));
    return Number.isFinite(v) && v > 0 ? v : null;
  } catch {
    return null;
  }
}

/** Reloads the current page (extracted so jsdom tests can observe chunk-recovery reloads without mutating window.location). */
export const reloadPage = () => location.reload();

/** Drops the cached built-in shell so a recovery reload cannot boot the same stale HTML from Service Worker cache. */
export async function clearShellCache(): Promise<void> {
  try {
    if ("caches" in globalThis) await caches.delete(SHELL_CACHE_NAME);
  } catch {
    // CacheStorage blocked or unavailable
  }
}

/** Reloads the page after clearing any stale cached shell when CacheStorage is available. */
export function reloadClearingShell(reload: () => void = reloadPage): void {
  if ("caches" in globalThis) void clearShellCache().finally(reload);
  else reload();
}

/** Reloads once when a hashed chunk fails to load (e.g. after a hub redeploy); returns true when a reload was started. */
export function reloadForStaleChunk(
  error: unknown,
  reload: () => void = reloadPage,
  match: (error: unknown) => boolean = isChunkError,
): boolean {
  if (!reloadsFor(error, lastReload(), Date.now(), match)) return false;
  let saved = false;
  try {
    sessionStorage.setItem(RELOADED, String(Date.now()));
    saved = true;
  } catch {
    // Without sessionStorage, avoid an infinite reload loop when this navigation is already a reload.
  }
  if (!saved) {
    const nav = typeof performance !== "undefined"
      ? (performance.getEntriesByType?.("navigation")[0] as PerformanceNavigationTiming | undefined)
      : undefined;
    if (nav?.type === "reload") return false;
  }
  reloadClearingShell(reload);
  return true;
}
