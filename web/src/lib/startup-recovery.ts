// Recovery path when main.tsx fails before React mounts (stale cached shell after a hub upgrade,
// missing startup chunk, or fatal init error). Never imports React so it works even if React itself failed to load.
import { hasKey, t } from "../i18n";
import { isChunkError, reloadClearingShell, reloadForStaleChunk, reloadPage } from "./chunk-recovery";

/** During startup (main.tsx), every awaited network operation is a module import (JS or i18n catalog chunk). */
export function isStartupLoadError(error: unknown): boolean {
  if (isChunkError(error)) return true;
  const msg = error instanceof Error ? `${error.name} ${error.message}` : String(error);
  return /\bTypeError\b.*(?:Load failed|Failed to fetch|NetworkError)/i.test(msg);
}

function fallbackCopy(chunk: boolean): { title: string; body: string; reload: string } {
  const titleKey = chunk ? "pageboundary.chunk_title" : "pageboundary.error_title";
  const bodyKey = chunk ? "pageboundary.chunk_body" : "pageboundary.error_body";
  try {
    if (hasKey(titleKey) && hasKey(bodyKey) && hasKey("pageboundary.reload")) {
      return { title: t(titleKey), body: t(bodyKey), reload: t("pageboundary.reload") };
    }
  } catch {
    // i18n catalog itself may have failed to load before startup aborted.
  }
  return chunk
    ? {
        title: "This page didn't load",
        body: "The hub may have just been updated. Reloading should fix it.",
        reload: "Reload",
      }
    : {
        title: "Something went wrong on this page",
        body: "Try reloading. If that doesn't help, go to another page and come back.",
        reload: "Reload",
      };
}

/** Renders a standalone DOM recovery screen into `mount` so startup failures never leave a blank page. */
export function renderStartupFallback(
  mount: HTMLElement | null,
  error: unknown,
  reload: () => void = reloadPage,
): void {
  if (!mount) return;
  const text = fallbackCopy(isStartupLoadError(error));
  const doc = mount.ownerDocument;
  const wrap = doc.createElement("div");
  wrap.setAttribute("role", "alert");
  wrap.dataset.startupFallback = "1";
  wrap.className = "flex h-full flex-col items-center justify-center gap-3 bg-page px-6 text-center text-ink";

  const title = doc.createElement("p");
  title.className = "text-card-title font-medium text-ink";
  title.textContent = text.title;

  const body = doc.createElement("p");
  body.className = "max-w-xs text-meta text-ink-3";
  body.textContent = text.body;

  const button = doc.createElement("button");
  button.type = "button";
  button.className = "rounded-control bg-surface px-4 py-2 text-meta font-medium text-ink shadow-btn hover:bg-hover";
  button.textContent = text.reload;
  button.addEventListener("click", () => reloadClearingShell(reload));

  wrap.append(title, body, button);
  mount.replaceChildren(wrap);
}

/** Handles an uncaught startup failure in main.tsx: reloads once for stale/missing chunks, else draws a recovery UI. */
export function recoverStartup(
  mount: HTMLElement | null,
  error: unknown,
  reload: () => void = reloadPage,
): boolean {
  console.error(error);
  if (isStartupLoadError(error) && reloadForStaleChunk(error, reload, isStartupLoadError)) return true;
  renderStartupFallback(mount, error, reload);
  return false;
}
