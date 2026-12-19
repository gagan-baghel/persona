// The admin page's own tiny router: /admin, /admin/<page>. The hub serves admin/index.html for each of them.
import { useSyncExternalStore } from "react";
import type { Page } from "./nav";
import { NAV } from "./nav";

const ASSISTANT_SCOPED_PAGES = new Set<Page>(["extensions"]);

export function pageOf(pathname: string): Page {
  let seg = pathname.replace(/^\/admin\/?/, "").split("/")[0];
  if (seg === "plugins") seg = "extensions"; // a bookmark from before #1845

  return NAV.find((n) => n.page === seg)?.page ?? "overview";
}

export function pathOf(page: Page): string {
  return page === "overview" ? "/admin" : `/admin/${page}`;
}

export function searchForPage(page: Page, search = location.search): string {
  const params = new URLSearchParams(search);
  if (page !== "extensions") params.delete("extension");
  if (!ASSISTANT_SCOPED_PAGES.has(page)) params.delete("assistant");
  const qs = params.toString();
  return qs ? `?${qs}` : "";
}

/** Strict `?assistant=` parser: empty or repeated selectors stay non-undefined so they fail closed instead of falling back to the Hub default. */
export function readAdminAssistant(search = location.search): string | undefined {
  const ids = new URLSearchParams(search).getAll("assistant");
  return ids.length ? ids.join(",") : undefined;
}

const listeners = new Set<() => void>();
const notify = () => listeners.forEach((l) => l());
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => listeners.delete(l);
};
addEventListener("popstate", notify);

export function navigate(page: Page) {
  const next = pathOf(page) + searchForPage(page);
  const cur = location.pathname + location.search + location.hash;
  if (next !== cur) history.pushState(null, "", next);
  notify();
}

/** Selects an assistant in the current page's query string (`?assistant=<id>`), clearing stale extension-specific deep-link state (`extension`, `#network`). */
export function setAdminAssistant(id?: string, options?: { replace?: boolean }) {
  const params = new URLSearchParams(location.search);
  params.delete("extension");
  if (id === undefined) params.delete("assistant");
  else params.set("assistant", id);
  const qs = params.toString();
  const hash = location.hash === "#network" ? "" : location.hash;
  const next = location.pathname + (qs ? `?${qs}` : "") + hash;
  const cur = location.pathname + location.search + location.hash;
  if (next !== cur) {
    if (options?.replace) history.replaceState(null, "", next);
    else history.pushState(null, "", next);
  }
  notify();
}

export function usePage(): Page {
  const path = useSyncExternalStore(subscribe, () => location.pathname);
  return pageOf(path);
}

export function useAdminSearch(): string {
  return useSyncExternalStore(subscribe, () => location.search);
}

export function useAdminAssistant(): string | undefined {
  return readAdminAssistant(useAdminSearch());
}

// Dev only (screenshots): ?dialog=<name> opens that page's dialog on load. Always "" in production builds.
export function devDialog(): string {
  return import.meta.env.DEV ? (new URLSearchParams(location.search).get("dialog") ?? "") : "";
}
