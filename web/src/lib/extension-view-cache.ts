// An extension page's last view (docs/web/web.md "Extension pages on reload"): the full page opened again draws it at
// once, inert and marked as updating, until the extension draws the page again. Never a source of authority: nothing in
// it can be pressed. Kept in localStorage under the feed cache's hub and sign-in scope (lib/feed-cache.ts scopedKey), so
// signing out, new credentials or another hub never show it. One entry per extension, page, first state, UI version,
// owning manager and language, each at most VIEW_MAX_BYTES of JSON, at most VIEW_MAX_ENTRIES of them: the least
// recently drawn goes first. A secret field's value, a view holding the sign-in token and one over the size are not kept.
import { containsCredential, feedCacheScope, fingerprint, scopedKey } from "./feed-cache";
import { readView, type UIView } from "./extension-ui";
import { isObject } from "./extension-ui-read";

export const VIEW_MAX_BYTES = 64 * 1024;
export const VIEW_MAX_ENTRIES = 24;
export const STATE_MAX_BYTES = 16 * 1024;
export const STATE_MAX_ENTRIES = 48;
/** The UI version a page drawn over the app socket asks for (views/settings/NativeExtensionUI.tsx). */
export const NATIVE_UI_VERSION = 18;

/** Which page: an extension's page (`ui`) opened with its first state, drawn in a language. */
export interface KeptPage {
  extension: string;
  ui: string;
  state: string;
  language: string;
}

/** Whose drawing it is: the UI version it was asked with and the manager whose extension drew it. */
interface DrawnPage extends KeptPage {
  version: number;
  manager?: string;
  /** True when cached from the native UI stream (distinct from HTTP views sharing the same version). */
  native?: boolean;
}

export interface KeptKey extends DrawnPage {
  manager: string;
}

/** Which extension page's last active declarative state is remembered for a manager. */
export interface KeptStateKey {
  extension: string;
  ui: string;
  manager: string;
}

const INDEX = "ext-views";
const STATE_INDEX = "ext-states";
const parts = (k: KeptKey) => (k.native
  ? [k.extension, k.ui, k.state, k.language, k.version, k.manager, "native"]
  : [k.extension, k.ui, k.state, k.language, k.version, k.manager]);
const same = (a: KeptKey, b: KeptKey) => JSON.stringify(parts(a)) === JSON.stringify(parts(b));
const entry = (scope: string | null, k: KeptKey) => scopedKey(scope, `ext-view:${fingerprint(JSON.stringify(parts(k)))}`);
const stateParts = (k: KeptStateKey) => [k.extension, k.ui, k.manager];
const sameState = (a: KeptStateKey, b: KeptStateKey) => JSON.stringify(stateParts(a)) === JSON.stringify(stateParts(b));
const stateEntry = (scope: string | null, k: KeptStateKey) => scopedKey(scope, `ext-state:${fingerprint(JSON.stringify(stateParts(k)))}`);
const bytes = (raw: string) => new TextEncoder().encode(raw).length;
const valid = (k: Partial<KeptKey> | null): k is KeptKey =>
  !!k && [k.extension, k.ui, k.state, k.language, k.manager].every((x) => typeof x === "string")
  && Number.isSafeInteger(k.version)
  && (k.native === undefined || typeof k.native === "boolean");
const validState = (k: Partial<KeptStateKey> | null): k is KeptStateKey =>
  !!k && [k.extension, k.ui, k.manager].every((x) => typeof x === "string");

/** The kept keys, least recently drawn first. */
function index(scope: string | null): KeptKey[] {
  try {
    const key = scopedKey(scope, INDEX);
    const list: unknown = key ? JSON.parse(localStorage.getItem(key) ?? "[]") : [];
    return Array.isArray(list) ? list.filter(valid) : [];
  } catch {
    return [];
  }
}

function save(scope: string | null, list: KeptKey[], gone: KeptKey[]) {
  for (const k of gone) {
    const key = entry(scope, k);
    if (key) localStorage.removeItem(key);
  }
  const key = scopedKey(scope, INDEX);
  if (key) localStorage.setItem(key, JSON.stringify(list));
}

/**
 * The page's last view drawn with one of `versions` (the ones the page may ask with now) by `manager`'s extension, if
 * one is kept in this hub and sign-in scope.
 */
export function readKeptView(
  page: KeptPage,
  versions: readonly number[],
  manager: string,
  scope = feedCacheScope(),
  opts?: { native?: boolean },
): { key: KeptKey; view: UIView } | null {
  const list = index(scope);
  for (let i = list.length - 1; i >= 0; i--) {
    const k = list[i];
    if (k.extension !== page.extension || k.ui !== page.ui || k.state !== page.state || k.language !== page.language) continue;
    if (k.manager !== manager || !versions.includes(k.version)) continue;
    if (opts?.native !== undefined && Boolean(k.native) !== opts.native) continue;
    try {
      const raw = localStorage.getItem(entry(scope, k) ?? "");
      if (raw && bytes(raw) <= VIEW_MAX_BYTES && !containsCredential(raw)) {
        const view: unknown = JSON.parse(raw);
        if (!hasSensitiveCopy(view)) return { key: k, view: readView(view) };
      }
    } catch {
      // unreadable: dropped below
    }
    try {
      list.splice(i, 1);
      save(scope, list, [k]); // gone, too big or unreadable: never shown
    } catch {
      return null; // storage off: the page waits for the extension, as before
    }
  }
  return null;
}

/** A secret field's value never goes to storage. */
function withoutSecrets(this: unknown, name: string, value: unknown): unknown {
  const item = this as { type?: unknown; kind?: unknown };
  return name === "value" && item?.type === "field" && item.kind === "secret" ? undefined : value;
}

/** Non-empty values currently carried by secret fields in a view, so remembered state never stores them. */
export function secretFieldValues(view: UIView): string[] {
  const out: string[] = [];
  for (const section of view.sections) {
    for (const item of section.items) {
      if (item.type === "field" && item.kind === "secret" && typeof item.value === "string" && item.value) {
        out.push(item.value);
      }
    }
  }
  return out;
}

function stateIndex(scope: string | null): KeptStateKey[] {
  try {
    const key = scopedKey(scope, STATE_INDEX);
    const list: unknown = key ? JSON.parse(localStorage.getItem(key) ?? "[]") : [];
    return Array.isArray(list) ? list.filter(validState) : [];
  } catch {
    return [];
  }
}

function saveStates(scope: string | null, list: KeptStateKey[], gone: KeptStateKey[]) {
  for (const k of gone) {
    const key = stateEntry(scope, k);
    if (key) localStorage.removeItem(key);
  }
  const key = scopedKey(scope, STATE_INDEX);
  if (key) localStorage.setItem(key, JSON.stringify(list));
}

/** The page's last active declarative state for this manager, if kept under the current hub and sign-in scope. */
export function readKeptState(key: KeptStateKey, scope = feedCacheScope()): string | null {
  const list = stateIndex(scope);
  for (let i = list.length - 1; i >= 0; i--) {
    const k = list[i];
    if (!sameState(k, key)) continue;
    try {
      const raw = localStorage.getItem(stateEntry(scope, k) ?? "");
      if (raw && bytes(raw) <= STATE_MAX_BYTES && !containsCredential(raw)) return raw;
    } catch {
      // unreadable: dropped below
    }
    try {
      list.splice(i, 1);
      saveStates(scope, list, [k]);
    } catch {
      return null;
    }
  }
  return null;
}

/** Removes any remembered declarative state for this page under the captured sign-in scope. */
export function clearKeptState(key: KeptStateKey, scope = feedCacheScope()): void {
  const name = stateEntry(scope, key);
  if (!name) return;
  try {
    const all = stateIndex(scope);
    const list = all.filter((k) => !sameState(k, key));
    if (list.length !== all.length || localStorage.getItem(name) !== null) saveStates(scope, list, [key]);
  } catch {
    // storage off: nothing to clear
  }
}

/** Keeps the page's active declarative state under the captured sign-in scope, subject to size and secret guards. */
export function keepState(key: KeptStateKey, state: string, scope = feedCacheScope(), secretValues?: readonly string[]): boolean {
  const name = stateEntry(scope, key);
  if (!name) return false;
  if (!state) {
    clearKeptState(key, scope);
    return true;
  }
  const all = stateIndex(scope);
  const list = all.filter((k) => !sameState(k, key));
  try {
    if (bytes(state) > STATE_MAX_BYTES || containsCredential(state) || secretValues?.some((v) => v && state.includes(v))) {
      saveStates(scope, list, [key]);
      return false;
    }
    const last = all.at(-1);
    if (last && sameState(last, key) && localStorage.getItem(name) === state) return true;
    list.push(key);
    saveStates(scope, list, list.splice(0, Math.max(0, list.length - STATE_MAX_ENTRIES)));
    localStorage.setItem(name, state);
    return true;
  } catch {
    try {
      saveStates(scope, stateIndex(scope).filter((k) => !sameState(k, key)), [key]);
    } catch {
      // storage full or off
    }
    return false;
  }
}

function forgetPage<Key extends KeptStateKey>(
  page: KeptPage, scope: string | null, keys: Key[],
  saveIndex: (scope: string | null, kept: Key[], gone: Key[]) => void,
) {
  const matches = (key: Key) => key.extension === page.extension && key.ui === page.ui;
  const gone = keys.filter(matches);
  if (!gone.length) return;
  try {
    saveIndex(scope, keys.filter((key) => !matches(key)), gone);
  } catch { return; }
}

/** Returns true if any action in the view carries a sensitive clipboard copy payload. */
function hasSensitiveCopy(value: unknown): boolean {
  if (Array.isArray(value)) return value.some(hasSensitiveCopy);
  if (!isObject(value)) return false;
  return (isObject(value.copy) && value.copy.sensitive === true) || Object.values(value).some(hasSensitiveCopy);
}

/** Keep a drawing and optionally its active state under the captured sign-in scope. */
export function keepView(page: DrawnPage, view: UIView, scope = feedCacheScope(), rememberState = false): boolean {
  if (view.no_cache || hasSensitiveCopy(view)) {
    forgetPage(page, scope, index(scope), save);
    forgetPage(page, scope, stateIndex(scope), saveStates);
    return false;
  }
  const { extension, ui, manager } = page;
  if (!manager) return false;
  const state = rememberState ? view.state ?? "" : page.state;
  if (rememberState && !keepState({ extension, ui, manager }, state, scope, state ? secretFieldValues(view) : undefined)) return false;
  const key = { ...page, state, manager };
  const name = entry(scope, key);
  if (!name) return false;
  const all = index(scope);
  const list = all.filter((k) => !same(k, key));
  try {
    const raw = JSON.stringify(view, withoutSecrets);
    if (bytes(raw) > VIEW_MAX_BYTES || containsCredential(raw)) {
      save(scope, list, [key]);
      return false;
    }
    // drawn again as it was (a refresh), and the most recent already: nothing to write
    const last = all.at(-1);
    if (last && same(last, key) && localStorage.getItem(name) === raw) return true;
    list.push(key);
    save(scope, list, list.splice(0, Math.max(0, list.length - VIEW_MAX_ENTRIES)));
    localStorage.setItem(name, raw);
    return true;
  } catch {
    // storage full or off: this one is not kept, nor an older copy of it
    try {
      save(scope, index(scope).filter((k) => !same(k, key)), [key]);
    } catch {
      // as above
    }
    return false;
  }
}
