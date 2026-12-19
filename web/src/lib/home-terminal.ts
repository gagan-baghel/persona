// The Terminal page's rules (docs/web/web.md "Terminal", docs/integrations/terminal.md §19): which computer and which
// shell `/shell` opens, from what this browser used last and what each computer's terminal listing says. Each computer
// keeps one home space, the user's own shells (My terminals): the node marks it (`role: "home"`) and says which host keeps
// it (`abilities.home_space`); the hub opens or reuses a shell there (`POST /machines/{mid}/panes {home, reuse}`).
// Pure (storage is passed in), so the rules are tested without a DOM; no words: the page says them. Loaded with the page
// only, never on the first screen.
import { BASE } from "./base";
import type { PaneDTO, PaneHostDTO, PaneSpaceDTO, PanesResponse } from "./terminals";

// ── what a computer's listing says ───────────────────────

export const isHomeSpace = (w: Pick<PaneSpaceDTO, "role">) => w.role === "home";

/** A plain shell: no Agent runs there, and it is no stopped Agent's terminal either. */
export const isPlainShell = (p: Pick<PaneDTO, "agent" | "session_id" | "agent_session">) => !p.agent && !p.session_id && !p.agent_session;

/** The host whose node says it keeps the computer's home space; none on an older node or with no such host. */
export function homeHost(resp: PanesResponse | undefined): PaneHostDTO | undefined {
  return resp?.hosts.find((h) => h.abilities?.home_space === true);
}

/** The home space and its host, once the node has made it (on the first shell asked for). */
export function homeSpace(resp: PanesResponse | undefined): { host: PaneHostDTO; space: PaneSpaceDTO } | undefined {
  for (const host of resp?.hosts ?? []) {
    const space = (host.workspaces ?? []).find(isHomeSpace);
    if (space) return { host, space };
  }
  return undefined;
}

/** One shell of My terminals, as the strip shows it: its tab's number and name. */
export interface HomeShell {
  /** What the terminal opens by ("pane:<pane>"). */
  id: string;
  tabId: string;
  /** herdr's number for the tab (absent from a host that does not number them). */
  number?: number;
  /** The tab's name. */
  label: string;
  /** What the terminal says it runs (its title, or the program in front), for a tooltip. */
  title: string;
}

const paneNumber = (p: PaneDTO) => Number(p.pane.match(/:p(\d+)$/)?.[1] ?? Number.MAX_SAFE_INTEGER);

/** The home space's plain shells, in its tabs' order (a tab with several gives one entry for each). */
export function homeShells(resp: PanesResponse | undefined): HomeShell[] {
  const found = homeSpace(resp);
  if (!found) return [];
  const { host, space } = found;
  const tabs = (host.tabs ?? []).filter((t) => t.workspace_id === space.id);
  const out: (HomeShell & { order: number; at: number })[] = [];
  for (const p of host.panes ?? []) {
    if (p.workspace_id !== space.id || !isPlainShell(p)) continue;
    const tab = tabs.find((t) => t.id === p.tab_id);
    out.push({
      id: p.terminal,
      tabId: p.tab_id,
      ...(tab?.number !== undefined && { number: tab.number }),
      label: tab?.label || p.title?.trim() || "",
      title: [p.title?.trim(), p.foreground?.trim()].filter((x, i, all) => x && all.indexOf(x) === i).join(" · "),
      order: tab?.number ?? Number.MAX_SAFE_INTEGER,
      at: paneNumber(p),
    });
  }
  out.sort((a, b) => a.order - b.order || a.tabId.localeCompare(b.tabId, undefined, { numeric: true }) || a.at - b.at);
  return out.map(({ order: _o, at: _a, ...shell }) => shell);
}

/** Whether the home space lists this terminal (an Agent started in one of its tabs too). */
export function inHomeSpace(resp: PanesResponse | undefined, id: string): boolean {
  const found = homeSpace(resp);
  return Boolean(found?.host.panes?.some((p) => p.workspace_id === found.space.id && (p.terminal === id || p.session_id === id)));
}

/** Whether any host of the computer lists this terminal. */
export function listsTerminal(resp: PanesResponse | undefined, id: string): boolean {
  return Boolean(resp?.hosts.some((h) => h.panes?.some((p) => p.terminal === id || p.session_id === id)));
}

/** Why a computer cannot keep My terminals (homeUnavailable). */
export type HomeUnavailable = "no_engine" | "other_engine" | "outdated";

/** Why a computer cannot keep My terminals, as its listing says; null: it can. Only the node's own classic herdr keeps a
 *  home space, so with no host saying `home_space`: "outdated" when such a herdr opens tabs there (an older Persona, which
 *  an update makes able; read by the host's kind as lib/host-abilities.ts reads an older node), "other_engine" when only
 *  other terminal apps open tabs (an update does not help), "no_engine" when nothing there opens one. */
export function homeUnavailable(resp: PanesResponse | undefined): HomeUnavailable | null {
  if (homeHost(resp)) return null;
  const opens = resp?.hosts.filter((h) => h.new_tab) ?? [];
  if (opens.some((h) => (h.kind || "herdr") === "herdr")) return "outdated";
  return opens.length ? "other_engine" : "no_engine";
}

/** Where a computer's page sends its terminal button: the Terminal page (`/shell/<mid>`) once the hub opens My terminals
 *  (`hub`) and that computer's listing says a host there keeps them; else its shells as before (an older hub or node,
 *  only other terminal apps, or a listing not read yet), so the button never leads to a page that cannot open one. */
export function machineShellTarget(hub: boolean, resp: PanesResponse | undefined): "shell" | "shells" {
  return hub && homeHost(resp) ? "shell" : "shells";
}

// ── what this browser used last ──────────────────────────

/** The computers this browser opened a shell on, the last first, and the shell it showed last on each. Only ids are kept,
 *  in this browser, for this hub; never sent anywhere. */
export interface HomeRecency {
  order: string[];
  pane: Record<string, string>;
}

export const MAX_RECENT_COMPUTERS = 20;

/** One list per hub: a hub served under a sub-path of an origin another one shares keeps its own (lib/recent-chats.ts). */
export const recencyKey = (base = BASE) => (base ? `persona.terminal.home.${base}` : "persona.terminal.home");

export function parseRecency(raw: string | null | undefined): HomeRecency {
  try {
    const v: unknown = raw ? JSON.parse(raw) : null;
    const o = v && typeof v === "object" ? (v as { order?: unknown; pane?: unknown }) : {};
    const order = Array.isArray(o.order) ? [...new Set(o.order.filter((m): m is string => typeof m === "string" && m !== ""))].slice(0, MAX_RECENT_COMPUTERS) : [];
    const pane: Record<string, string> = {};
    if (o.pane && typeof o.pane === "object")
      for (const [mid, id] of Object.entries(o.pane as Record<string, unknown>)) if (order.includes(mid) && typeof id === "string" && id) pane[mid] = id;
    return { order, pane };
  } catch {
    return { order: [], pane: {} };
  }
}

export function readRecency(store?: Storage): HomeRecency {
  try {
    return parseRecency((store ?? localStorage).getItem(recencyKey()));
  } catch {
    return { order: [], pane: {} };
  }
}

export function writeRecency(rec: HomeRecency, store?: Storage): void {
  try {
    (store ?? localStorage).setItem(recencyKey(), JSON.stringify(rec));
  } catch {
    // storage full or blocked: the next visit asks for the last shell instead of opening it directly
  }
}

/** `id` was shown on `mid`: that computer goes first, and the shell is the one it opens next time. */
export function noteShown(rec: HomeRecency, mid: string, id: string): HomeRecency {
  if (rec.order[0] === mid && rec.pane[mid] === id) return rec;
  const order = [mid, ...rec.order.filter((m) => m !== mid)].slice(0, MAX_RECENT_COMPUTERS);
  const pane: Record<string, string> = {};
  for (const m of order) if (m === mid) pane[m] = id;
  else if (rec.pane[m]) pane[m] = rec.pane[m];
  return { order, pane };
}

/** The shell `id` on `mid` is gone: it is no longer the one to open there (the computer keeps its place). */
export function forgetShell(rec: HomeRecency, mid: string, id: string): HomeRecency {
  if (rec.pane[mid] !== id) return rec;
  const { [mid]: _gone, ...pane } = rec.pane;
  return { order: rec.order, pane };
}

/** The computers the switcher lists: the ones used here, the last first, then the others as the hub lists them. */
export function byRecency<T extends { id: string }>(computers: readonly T[], rec: HomeRecency): T[] {
  const rank = (id: string) => {
    const i = rec.order.indexOf(id);
    return i < 0 ? rec.order.length : i;
  };
  return computers.map((c, i) => ({ c, i })).sort((a, b) => rank(a.c.id) - rank(b.c.id) || a.i - b.i).map((x) => x.c);
}

// ── what /shell opens ────────────────────────────────────

export interface HomeListing {
  data?: PanesResponse;
  error?: string;
}

export interface ResolveInput {
  /** The hub says pane_home_space. */
  hub: boolean;
  /** The computers this page offers (the current assistant's, and one an address names). */
  computers: readonly { id: string; online: boolean }[];
  /** What the address names. */
  mid?: string;
  id?: string;
  recency: HomeRecency;
  listings: Readonly<Record<string, HomeListing | undefined>>;
  /** Terminals the page found gone (`${mid}\n${id}`): no fresh read lists them any more. */
  gone?: ReadonlySet<string>;
}

export type Resolution =
  /** The hub opens no home-space shells (an older hub): nothing to offer. */
  | { kind: "hub_outdated" }
  | { kind: "no_computers" }
  | { kind: "none_online" }
  /** Every online computer was read and none keeps a home space. */
  | { kind: "none_capable" }
  /** Several can, and this browser used none of them yet: the user picks. */
  | { kind: "pick" }
  /** The computers' listings that decide are still out. */
  | { kind: "reading" }
  /** The address names a computer this hub does not list. */
  | { kind: "unknown"; mid: string }
  /** The computer is offline: said, never swapped for another. */
  | { kind: "offline"; mid: string }
  | { kind: "loading"; mid: string }
  | { kind: "error"; mid: string; error: string }
  | { kind: "unsupported"; mid: string; why: HomeUnavailable }
  /** Show this shell; `replace`: the address becomes /shell/<mid>/<id> (in place). */
  | { kind: "show"; mid: string; id: string; replace: boolean }
  /** Ask the hub for the last shell, or a new one (`POST {home: true, reuse: true}`). */
  | { kind: "create"; mid: string }
  /** The shell the address named is gone and the space has no other: offered a new one, never opened by itself. */
  | { kind: "closed"; mid: string };

export const terminalKey = (mid: string, id: string) => `${mid}\n${id}`;

/** A computer's listing has answered (with its terminals, or with why it could not be read). */
export const settledListing = (l: HomeListing | undefined) => Boolean(l && (l.data || l.error));

/**
 * What `/shell[/<mid>[/<id>]]` shows. The address's computer, else the one this browser used last (when it is offline
 * that is said, the page never moves to another by itself), else the only online one that keeps a home space (with none,
 * the only one whose older Persona could after an update: it is named, not a vague "none can"). On it:
 * the address's shell while no read says it is gone (then the space's last shell, or the offer of a new one), else the
 * shell shown there last if its home space still lists it, else the hub's pick (the last shell, or a new one).
 */
export function resolveHome(i: ResolveInput): Resolution {
  if (!i.hub) return { kind: "hub_outdated" };
  const known = (mid: string) => i.computers.find((c) => c.id === mid);
  let mid = i.mid;
  if (mid && !known(mid)) return { kind: "unknown", mid };
  mid ??= i.recency.order.find((m) => known(m));
  if (!mid) {
    if (!i.computers.length) return { kind: "no_computers" };
    const online = i.computers.filter((c) => c.online);
    if (!online.length) return { kind: "none_online" };
    if (online.some((c) => !settledListing(i.listings[c.id]))) return { kind: "reading" };
    const capable = online.filter((c) => homeHost(i.listings[c.id]?.data));
    if (capable.length > 1) return { kind: "pick" };
    // none can yet: the only one that opens terminals but runs an older Persona is named, so its update is one step away
    const older = online.filter((c) => homeUnavailable(i.listings[c.id]?.data) === "outdated" && i.listings[c.id]?.data);
    if (!capable.length && older.length !== 1) return { kind: "none_capable" };
    mid = (capable[0] ?? older[0]).id;
  }
  if (!known(mid)!.online) return { kind: "offline", mid };
  const l = i.listings[mid];
  if (!l?.data) return l?.error ? { kind: "error", mid, error: l.error } : { kind: "loading", mid };
  const why = homeUnavailable(l.data);
  if (why) return { kind: "unsupported", mid, why };
  const gone = (id: string) => Boolean(i.gone?.has(terminalKey(mid!, id)));
  if (i.mid === mid && i.id) {
    if (!gone(i.id)) return { kind: "show", mid, id: i.id, replace: false };
    const next = homeShells(l.data).filter((s) => !gone(s.id)).at(-1);
    return next ? { kind: "show", mid, id: next.id, replace: true } : { kind: "closed", mid };
  }
  const last = i.recency.pane[mid];
  if (last && !gone(last) && inHomeSpace(l.data, last)) return { kind: "show", mid, id: last, replace: true };
  return { kind: "create", mid };
}

// ── the page's requests for a shell ──────────────────────

/** A `POST …/panes {home}` of the page's: out, failed (the page's words for why), or answered with the shell to show. */
export interface HomeOpening {
  attempt: number;
  /** What it asked: the last shell or a new one (`reuse: true`), or a new tab ("+", `reuse: false`); Retry asks the same. */
  reuse: boolean;
  /** The shell on screen when it was asked ("+"), none from a state; a failure is said there only. */
  at?: string;
  error?: { kind: "outdated" | "forbidden" | "other"; text: string };
  opened?: string;
}

/**
 * The requests still worth keeping while the page is on `mid` with the shell `shown` on screen (none: a state instead).
 * One still out stays: its answer still comes. On `mid` with a shell shown, an answered one is done, and a failure goes
 * once a shell other than the one it was asked from is shown. Another computer's failure goes once the page is on a
 * computer (coming back asks again); its answer stays for that return. The same object when nothing goes.
 */
export function pruneOpenings(o: Readonly<Record<string, HomeOpening>>, mid: string | undefined, shown: string | undefined): Readonly<Record<string, HomeOpening>> {
  let out: Record<string, HomeOpening> | undefined;
  for (const [m, x] of Object.entries(o)) {
    if (!x.error && !x.opened) continue;
    const done = m === mid ? shown !== undefined && (x.opened !== undefined || x.at !== shown) : mid !== undefined && x.error !== undefined;
    if (!done) continue;
    out ??= { ...o };
    delete out[m];
  }
  return out ?? o;
}

/** What Retry asks: a failed request the same again (the last shell, or a new tab after "+"); one still out after a long
 *  wait, the last shell (`reuse: true`), so a "+" whose own answer still comes cannot leave two new tabs. */
export function retryReuse(o: Pick<HomeOpening, "error" | "reuse">): boolean {
  return o.error ? o.reuse : true;
}

/** A failed `POST …/panes {home}` in the page's terms: an older node (409 node_outdated), a device that may not open
 *  terminals (403), or anything else (said with the hub's words). */
export function openFailure(status: number | undefined, code: string | undefined): "outdated" | "forbidden" | "other" {
  if (status === 409 && code === "node_outdated") return "outdated";
  if (status === 403) return "forbidden";
  return "other";
}
