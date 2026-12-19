// Inbox scopes on the web (docs/assistant/inbox.md "Channels and scopes", #21259): an extension may offer named sets of
// connector channels (GET /api/v1/inbox/scopes), and the hub answers the list narrowed to one (GET /api/v1/inbox?scope=).
// A scope filters the shared list by membership: the scoped answer gives the ids of the items in it, and the page draws
// only the shared list's rows with those ids. The shared list (lib/inbox.ts) is never replaced, so the sidebar's badge,
// ⌘K, the hand-off cards, the detail pane, the marks still being sent and bulk actions all keep reading it.
//
// "Scope" already names the current assistant's (lib/current-assistant.ts), the folder store's credential scope and a
// bulk action's words; here it is always the Inbox's. No words of its own: only the Inbox page (views/inbox) imports
// this module, and it keeps lib/inbox.ts, the store, the sidebar and the router off it (inbox-scopes.lazy.test.ts).
import { useEffect, useLayoutEffect, useMemo, useSyncExternalStore } from "react";
import { api, ApiError, enc, errorText } from "./api";
import { requestHome, requestHomeMachine, type RequestHomeRef } from "./child-sessions";
import { stampedHeaders } from "./manager-choice";
import { isResumed } from "./reconnect";
import { onHubEvent } from "./store";

/** The Agent session a scope stands for. */
export interface InboxScopeSession {
  machine_id: string;
  session_id: string;
}

/** One scope as GET /api/v1/inbox/scopes lists it: `id` is opaque (sent back as it is), `provider` the offering
 *  contribution's name and `provider_id` what tells two providers of one name apart (a newer hub's). */
export interface InboxScope {
  id: string;
  name: string;
  provider: string;
  provider_id?: string;
  session?: InboxScopeSession;
}

/** A provider the hub could not ask for its scopes just now: a picked scope of its is not gone. */
export interface InboxScopeProvider {
  provider_id: string;
  provider: string;
}

/** The scope picked, as this browser keeps it: enough to name it, and to find its Agent's waiting rows, before the scopes
 *  are read (and while its provider is not there). */
export type InboxScopePick = InboxScope;

/** The scoped list's state: none picked (idle), its first answer still out (loading), in (ok), or the last read failed,
 *  its provider down or slow (unavailable) or anything else (failed); either keeps what was shown. */
export type InboxScopeStatus = "idle" | "loading" | "ok" | "unavailable" | "failed";

export interface InboxScopeState {
  /** The manager the scopes are read from ("" with one), once the Inbox page asked; null before. */
  manager: string | null;
  /** The scopes offered; null until read. */
  scopes: InboxScope[] | null;
  unavailable: InboxScopeProvider[];
  /** Whether the hub has scopes at all: an older one answers 404 / 405. */
  support: "unknown" | "yes" | "no";
  /** When the scopes were last read (ms). */
  scopesAt: number;
  pick: InboxScopePick | null;
  /** The ids of the items in the picked scope, from its last good answer; null before the first. */
  members: Set<string> | null;
  etag: string;
  status: InboxScopeStatus;
  /** A scoped read is out. */
  busy: boolean;
  /** Why the last scoped read failed. */
  error: string;
  /** The last pick dropped because the hub no longer has it (404) or cannot scope (an older manager): the page says so
   *  once per `seq`. */
  gone: { name: string; seq: number } | null;
  /** Bumped by every change of pick: an answer to an earlier one is dropped. */
  epoch: number;
}

/** How long the scopes read count as fresh: the hub keeps them as long. */
export const SCOPES_FRESH_MS = 15_000;
/** How often a picked scope is read again while the page is in sight: nothing pushes when a scope's channels change. */
export const SCOPE_POLL_MS = 60_000;
/** Where the picks are kept on this device: `{ "<manager, or '' with one>": InboxScopePick }`. */
export const SCOPE_KEY = "inbox.scope";

const INITIAL: InboxScopeState = { manager: null, scopes: null, unavailable: [], support: "unknown", scopesAt: 0, pick: null, members: null, etag: "", status: "idle", busy: false, error: "", gone: null, epoch: 0 };

let state: InboxScopeState = INITIAL;
const listeners = new Set<() => void>();
/** Bumped by every switch of manager (and the tests' reset): a scopes list read before it is dropped. */
let generation = 0;
let scopesLoading: Promise<void> | null = null;
let scopedInFlight: Promise<void> | null = null;
let scopedAgain = false;
/** Numbers the scoped reads' runs: only the current one settles what it started. */
let scopedRun = 0;

function emit() {
  listeners.forEach((l) => l());
}

function set(patch: Partial<InboxScopeState>) {
  state = { ...state, ...patch };
  emit();
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => void listeners.delete(l);
}

/** The state as it is now. */
export function getInboxScopes(): InboxScopeState {
  return state;
}

/** A part of the state, redrawn when it changes: `select` returns a field (or a value made of primitives). */
export function useInboxScopes<T>(select: (s: InboxScopeState) => T): T {
  const read = () => select(state);
  return useSyncExternalStore(subscribe, read, read);
}

// ── the hub's answers, read defensively ─────────

const text = (v: unknown): v is string => typeof v === "string" && v.trim() !== "";

function sessionOf(v: unknown): InboxScopeSession | undefined {
  if (!v || typeof v !== "object") return undefined;
  const s = v as Record<string, unknown>;
  return text(s.machine_id) && text(s.session_id) ? { machine_id: s.machine_id, session_id: s.session_id } : undefined;
}

function scopeOf(v: unknown): InboxScope | undefined {
  if (!v || typeof v !== "object") return undefined;
  const s = v as Record<string, unknown>;
  if (!text(s.id) || !text(s.name)) return undefined;
  const session = sessionOf(s.session);
  return {
    id: s.id,
    name: s.name,
    provider: typeof s.provider === "string" ? s.provider : "",
    ...(text(s.provider_id) && { provider_id: s.provider_id }),
    ...(session && { session }),
  };
}

/** The scopes of GET /api/v1/inbox/scopes; anything that is not `{scopes: [...]}` is none, and an entry that does not
 *  hold is left out. */
export function parseScopes(raw: unknown): InboxScope[] {
  const list = raw && typeof raw === "object" ? (raw as { scopes?: unknown }).scopes : undefined;
  return Array.isArray(list) ? list.map((v: unknown) => scopeOf(v)).filter((s): s is InboxScope => Boolean(s)) : [];
}

/** The providers the same answer says could not be asked (`unavailable`, a newer hub's); none otherwise. */
export function parseUnavailable(raw: unknown): InboxScopeProvider[] {
  const list = raw && typeof raw === "object" ? (raw as { unavailable?: unknown }).unavailable : undefined;
  if (!Array.isArray(list)) return [];
  return list.flatMap((v: unknown): InboxScopeProvider[] => {
    const p: Record<string, unknown> = v && typeof v === "object" ? (v as Record<string, unknown>) : {};
    return text(p.provider_id) ? [{ provider_id: p.provider_id, provider: typeof p.provider === "string" ? p.provider : "" }] : [];
  });
}

/** A section of the switcher's menu: one provider's scopes, by `provider_id` (by `provider` from a hub without it), in
 *  the order they first show up; `provider` is its title, null when every scope is one provider's (no titles). */
export interface InboxScopeSection {
  key: string;
  provider: string | null;
  scopes: InboxScope[];
}

export function scopeSections(scopes: InboxScope[]): InboxScopeSection[] {
  const sections = new Map<string, InboxScopeSection>();
  for (const s of scopes) {
    const key = s.provider_id || s.provider;
    const section: InboxScopeSection = sections.get(key) ?? { key, provider: s.provider || key, scopes: [] };
    section.scopes.push(s);
    sections.set(key, section);
  }
  const out = [...sections.values()];
  return out.length > 1 ? out : out.map((s) => ({ ...s, provider: null }));
}

/** The first scope that stands for the Agent session `mid`/`sid` (two may: the first wins). */
export function scopeForSession(scopes: InboxScope[], mid: string, sid: string): InboxScope | undefined {
  return scopes.find((s) => s.session?.machine_id === mid && s.session.session_id === sid);
}

/** The Agents waiting on the user that the list shows under `pick`: all without one; under a scope that stands for a
 *  session, that session's cards (and those of the sessions folded under it, whose page is its); under any other, none.
 *  They are the apps' own rows, not list items: the hub's filter never sees them. */
export function scopeWaiting<T extends RequestHomeRef>(agents: T[], pick: InboxScopePick | null): T[] {
  if (!pick) return agents;
  const session = pick.session;
  if (!session) return [];
  return agents.filter((ix) => (ix.machine_id === session.machine_id && ix.session_id === session.session_id)
    || (requestHomeMachine(ix) === session.machine_id && requestHome(ix) === session.session_id));
}

// ── the picks kept on this device ─────────

function readPicks(): Record<string, InboxScopePick> {
  try {
    const all = JSON.parse(localStorage.getItem(SCOPE_KEY) ?? "{}") as unknown;
    return all && typeof all === "object" && !Array.isArray(all) ? (all as Record<string, InboxScopePick>) : {};
  } catch {
    return {};
  }
}

function storedPick(manager: string): InboxScopePick | null {
  return scopeOf(readPicks()[manager]) ?? null;
}

function storePick(manager: string, pick: InboxScopePick | null) {
  const all = readPicks();
  if (pick) all[manager] = pick;
  else delete all[manager];
  try {
    if (Object.keys(all).length) localStorage.setItem(SCOPE_KEY, JSON.stringify(all));
    else localStorage.removeItem(SCOPE_KEY);
  } catch {
    // storage off (a private window's quota): the pick lasts as long as the page
  }
}

/** A pick to keep: the scope as the list names it. */
function pickOf(s: InboxScope): InboxScopePick {
  return { id: s.id, name: s.name, provider: s.provider, ...(s.provider_id && { provider_id: s.provider_id }), ...(s.session && { session: s.session }) };
}

// ── reading ─────────

/** The Inbox page shows `manager`'s list ("" with one manager): its kept pick comes back, and its scopes and scoped list
 *  are read. True when that is a change (the first time, or another manager); the same one again changes nothing. */
export function activateInboxScopes(manager: string): boolean {
  if (state.manager === manager) return false;
  generation++;
  scopesLoading = null;
  const pick = storedPick(manager);
  state = { ...INITIAL, manager, pick, status: pick ? "loading" : "idle", gone: state.gone, epoch: state.epoch + 1 };
  emit();
  void loadScopes(true);
  if (pick) void reloadScoped();
  return true;
}

/** Reads the scopes offered, unless they were read in the last SCOPES_FRESH_MS (`force`: anyway). With several managers
 *  the request names the current one, whose ids they are. A 404 / 405 is a hub without scopes: none to offer. A pick
 *  kept from before stays (the hub answers 404 for a manager it could not look up just now too): only the scoped list's
 *  own answer drops it. Any other failure keeps the list read last, and is tried again (useInboxScopePolling). */
export function loadScopes(force = false): Promise<void> {
  const manager = state.manager;
  if (manager === null) return Promise.resolve();
  if (!force && state.scopes && Date.now() - state.scopesAt < SCOPES_FRESH_MS) return Promise.resolve();
  if (!force && scopesLoading) return scopesLoading;
  const gen = generation;
  const req: Promise<void> = api<unknown>("/inbox/scopes", { headers: stampedHeaders(manager || undefined) })
    .then(
      (raw) => {
        if (gen !== generation) return;
        set({ scopes: parseScopes(raw), unavailable: parseUnavailable(raw), support: "yes", scopesAt: Date.now() });
      },
      (e: unknown) => {
        if (gen !== generation) return;
        if (!(e instanceof ApiError) || (e.status !== 404 && e.status !== 405)) return;
        set({ scopes: [], unavailable: [], support: "no", scopesAt: Date.now() });
      },
    )
    .finally(() => {
      if (scopesLoading === req) scopesLoading = null;
    });
  scopesLoading = req;
  return req;
}

/** Picks a scope (null: all channels): kept on this device for the manager, and its list read. An answer to the pick
 *  before is dropped (epoch). */
export function chooseScope(scope: InboxScope | null): void {
  const manager = state.manager;
  if (manager === null) return;
  const pick = scope ? pickOf(scope) : null;
  if ((pick?.id ?? null) === (state.pick?.id ?? null)) return;
  storePick(manager, pick);
  set({ pick, members: null, etag: "", status: pick ? "loading" : "idle", error: "", epoch: state.epoch + 1 });
  if (pick) void reloadScoped();
}

/** A scoped read's outcome: the answer (200 or 304) or why it failed, for the pick of `epoch`. */
export type ScopedResult =
  | { kind: "ok"; epoch: number; body: unknown; etag?: string }
  | { kind: "not_modified"; epoch: number }
  | { kind: "error"; epoch: number; status: number; code?: string; error: string };

/**
 * What a scoped read does to the state (pure):
 * - 200 with the top-level `scope`: the items in it are its rows (`members`), and the pick takes the scope's name.
 * - 304: what was read stands.
 * - 200 without `scope` (a manager from before scopes answers the whole list), or 404 `not_found` (the scope is gone) /
 *   `no_manager`: the pick goes (all channels), the scopes are read again and the page says so (`gone`).
 * - Anything else (503 `scope_unavailable`, a timeout, the network, another error): the rows shown stay, and the page says
 *   the scope could not be checked. Before any answer that is every row: an Inbox never shows empty for a failure.
 * An answer to an earlier pick (another `epoch`) changes nothing.
 */
export function scopedOutcome(prev: InboxScopeState, r: ScopedResult): { state: InboxScopeState; reloadScopes: boolean } {
  const pick = prev.pick;
  if (r.epoch !== prev.epoch || !pick) return { state: prev, reloadScopes: false };
  const drop = () => ({
    state: { ...prev, pick: null, members: null, etag: "", status: "idle" as const, error: "", gone: { name: pick.name, seq: (prev.gone?.seq ?? 0) + 1 }, epoch: prev.epoch + 1 },
    reloadScopes: true,
  });
  if (r.kind === "not_modified") return { state: { ...prev, status: prev.members ? "ok" : prev.status, error: "" }, reloadScopes: false };
  if (r.kind === "ok") {
    const body = r.body && typeof r.body === "object" ? (r.body as { items?: unknown; scope?: unknown }) : {};
    const scope = body.scope && typeof body.scope === "object" ? (body.scope as { id?: unknown; name?: unknown }) : undefined;
    if (!scope || typeof scope.id !== "string") return drop();
    const items = Array.isArray(body.items) ? body.items : [];
    const members = new Set(items.flatMap((it: unknown) => (it && typeof it === "object" && typeof (it as { id?: unknown }).id === "string" ? [(it as { id: string }).id] : [])));
    const name = text(scope.name) ? scope.name : pick.name;
    return { state: { ...prev, pick: name === pick.name ? pick : { ...pick, name }, members, etag: r.etag ?? "", status: "ok", error: "" }, reloadScopes: false };
  }
  if (r.status === 404 && (r.code === "not_found" || r.code === "no_manager")) return drop();
  return { state: { ...prev, status: r.status === 503 && r.code === "scope_unavailable" ? "unavailable" : "failed", error: r.error }, reloadScopes: false };
}

/** The scoped list, as the hub answers it for the pick: always whole (never `since`, no cursor), with its validator. */
async function readScoped(id: string, manager: string, etag: string, epoch: number): Promise<ScopedResult> {
  let status = 0;
  let tag = "";
  const headers: Record<string, string> = { ...stampedHeaders(manager || undefined) };
  if (etag) headers["If-None-Match"] = etag;
  try {
    const body = await api<unknown>(`/inbox?sources=all&scope=${enc(id)}`, {
      headers,
      onResponse: (h, code) => {
        status = code;
        tag = h?.get("ETag") ?? "";
      },
    });
    return status === 304 ? { kind: "not_modified", epoch } : { kind: "ok", epoch, body, etag: tag };
  } catch (e) {
    return { kind: "error", epoch, status: e instanceof ApiError ? e.status : 0, code: e instanceof ApiError ? e.code : undefined, error: errorText(e) };
  }
}

function applyScoped(r: ScopedResult) {
  const before = state;
  const out = scopedOutcome(before, r);
  if (out.state === before) return;
  if (out.state.pick !== before.pick && before.manager !== null) storePick(before.manager, out.state.pick);
  state = out.state;
  emit();
  if (out.reloadScopes) void loadScopes(true);
}

/** Reads the picked scope's list again (nothing without a pick); one asked for while one is out runs once more after it,
 *  so a burst of pushes is one more read. */
export function reloadScoped(): Promise<void> {
  if (!state.pick || state.manager === null) return Promise.resolve();
  if (scopedInFlight) {
    scopedAgain = true;
    return scopedInFlight;
  }
  const mine = ++scopedRun;
  set({ busy: true });
  // started from a resolved promise, so it is the one in flight before any of it runs
  scopedInFlight = Promise.resolve().then(async () => {
    try {
      do {
        scopedAgain = false;
        const { pick, manager, etag, epoch } = state;
        if (!pick || manager === null) break;
        const answer = await readScoped(pick.id, manager, etag, epoch);
        if (mine !== scopedRun) return; // the tests' reset
        applyScoped(answer);
      } while (scopedAgain);
    } finally {
      if (mine === scopedRun) {
        scopedInFlight = null;
        set({ busy: false });
      }
    }
  });
  return scopedInFlight;
}

// ── the page's hooks ─────────

/** The rows the list draws: `all` without a pick, else those the scope's last answer names (every row before it, so a
 *  first read that fails leaves the Inbox as it was). */
export function useInboxScopeRows<T extends { id: string }>(all: T[]): T[] {
  const pick = useInboxScopes((s) => s.pick);
  const members = useInboxScopes((s) => s.members);
  return useMemo(() => (pick && members ? all.filter((it) => members.has(it.id)) : all), [all, pick, members]);
}

const inSight = () => typeof document === "undefined" || document.visibilityState !== "hidden";

/**
 * The Inbox page's side of it, for `manager` ("" with one manager): the kept pick comes back and the scopes are read. While
 * the page is mounted, every hello that is not a resume and the page coming back into sight read the scopes again, picked
 * or not, so a read that failed is tried again (one in the last SCOPES_FRESH_MS stands), and the picked scope's list. While
 * a scope is picked, its list is also read again on every `inbox` push and every SCOPE_POLL_MS while the page is in sight
 * (none while hidden).
 */
export function useInboxScopePolling(manager: string): void {
  // A preview can already be in memory when the lazy page mounts. Restore the saved scope before paint.
  useLayoutEffect(() => {
    if (activateInboxScopes(manager)) return;
    // back on the page: what was read may be old
    void loadScopes();
    void reloadScoped();
  }, [manager]);
  useEffect(() => {
    // reloadScoped asks nothing without a pick
    const back = () => {
      if (!inSight()) return;
      void loadScopes();
      void reloadScoped();
    };
    const stop = onHubEvent("hello", (msg) => !isResumed(msg) && back());
    document.addEventListener("visibilitychange", back);
    return () => {
      stop();
      document.removeEventListener("visibilitychange", back);
    };
  }, []);
  const picked = useInboxScopes((s) => s.manager === manager && s.pick !== null);
  useEffect(() => {
    if (!picked) return;
    const again = () => {
      if (inSight()) void reloadScoped();
    };
    const stop = onHubEvent("inbox", again);
    const timer = setInterval(again, SCOPE_POLL_MS);
    return () => {
      stop();
      clearInterval(timer);
    };
  }, [picked]);
}

/** Tests only: nothing read, nothing picked, no page. */
export function resetInboxScopesForTests() {
  generation++;
  scopedRun++;
  state = INITIAL;
  scopesLoading = null;
  scopedInFlight = null;
  scopedAgain = false;
  emit();
}
