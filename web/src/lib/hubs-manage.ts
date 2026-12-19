// Settings hub management (views/Hubs.tsx): URL validation messages and add/rename/remove/restore mutations.
// Kept separate from lib/hubs.ts so the first screen does not carry Settings-only mutations or the lib-hubs catalog.
import { t } from "../i18n";
import { forgetRemovedHub, loadHubs, loadRemoved, MAX_HUBS, parseHubURL, saveHubs, saveRemoved, type HubURLError, type SavedHub } from "./hubs";

const URL_ERROR_KEYS = {
  url_empty: "lib-hubs.url_empty",
  url_invalid: "lib-hubs.url_invalid",
  url_scheme: "lib-hubs.url_scheme",
  url_credentials: "lib-hubs.url_credentials",
  url_path: "lib-hubs.url_path",
} as const satisfies Record<HubURLError, string>;

/** The address for what the user typed (an origin, or one with the sub-path a proxy serves the hub under), or why
 * it is not one. No scheme means https. */
export function normalizeHubURL(input: string): { url: string } | { error: string } {
  const parsed = parseHubURL(input);
  return "url" in parsed ? parsed : { error: t(URL_ERROR_KEYS[parsed.reason]) };
}

/** Add a hub by the address the user typed; the error is shown under the field. */
export function addHub(input: string, label = ""): { list: SavedHub[] } | { error: string } {
  const n = normalizeHubURL(input);
  if (!("url" in n)) return n;
  const list = loadHubs();
  if (list.some((h) => h.url === n.url)) return { error: t("lib-hubs.already_added") };
  if (list.length >= MAX_HUBS) return { error: t("lib-hubs.too_many", { count: MAX_HUBS }) };
  forgetRemovedHub(n.url);
  return { list: saveHubs([...list, { url: n.url, ...(label.trim() ? { label: label.trim() } : {}), added: Date.now() }]) };
}

export function renameHub(url: string, label: string): SavedHub[] {
  return saveHubs(loadHubs().map((h) => (h.url === url ? { url: h.url, ...(h.name ? { name: h.name } : {}), ...(label.trim() ? { label: label.trim() } : {}), ...(h.added ? { added: h.added } : {}) } : h)));
}

/** Remove a hub from this page's list, and mark it removed so the next switch takes the removal to the other pages. */
export function removeHub(url: string): SavedHub[] {
  saveRemoved([{ url, at: Date.now() }, ...loadRemoved()]);
  return saveHubs(loadHubs().filter((h) => h.url !== url));
}

/** Undo of removeHub (#18014): the hub goes back where it was, with its label and name, and its removal marker goes
 *  (it counts as added again now, so a marker another page already took loses to it). */
export function restoreHub(hub: SavedHub, index: number): SavedHub[] {
  const list = loadHubs();
  if (list.some((h) => h.url === hub.url)) return list;
  if (list.length >= MAX_HUBS) throw new Error(t("lib-hubs.too_many", { count: MAX_HUBS }));
  const marker = loadRemoved().find((r) => r.url === hub.url);
  const added = Math.max(Date.now(), (marker?.at ?? 0) + 1);
  forgetRemovedHub(hub.url);
  const at = Math.max(0, Math.min(index, list.length));
  return saveHubs([...list.slice(0, at), { ...hub, added }, ...list.slice(at)]);
}
