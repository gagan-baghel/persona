// What each leader conversation's direction is called (docs/assistant/unified-entry.md "Leader conversations"): the
// sidebar's Directions group shows that name, not the conversation's title. `GET /api/v1/assistant` lists only the
// leaders' ids (`assistant.leaders`); the names come from `GET /api/v1/assistant/leaders` (#3519, #3695), which the hub
// works out (the name given, else the project's, else the title without its "MMDD | kind | " prefix).
// Asked again whenever the leaders or their titles change; until it answers, or on a hub that cannot, a row shows its title.
// Names and counts come from the hub's direction tree (GET /api/v1/assistant/directions/tree, #4352): each current
// direction in the leaders' order with its name, its `counts` (Waiting on you is shown, #4331) and whether anything
// under it runs (`running`, the row's activity mark; the working count is not shown, #6626). The tree is
// read and held in one place, lib/direction-tree.ts (the To-dos page and the Agents list draw the same one); this module
// only takes the names and counts from it whenever it changes. The hub sends `directions` whenever the tree changes (a
// leader made or ended anywhere, a name, a task's state), and the page reads the tree again then (readDirectionTree), so
// an open sidebar follows at once. A hub without the tree answers 404: the names come from GET
// /api/v1/assistant/leaders and there are no counts.
import { useEffect, useSyncExternalStore } from "react";
import { api } from "./api";
import { DIRECTION_TREE_PATH, directionTreeNow, leaderDirections, normalizeExternalDirection, readDirectionTreeOnce, refreshDirectionTree, resetDirectionTree, subscribeDirectionTree, type Direction, type DirectionTree, type ExternalDirection } from "./direction-tree";

export const LEADERS_PATH = "/assistant/leaders";
export const TREE_PATH = DIRECTION_TREE_PATH;

/** The tree's directions as leaders: the secretary group left out. */
export function treeLeaders(tree: DirectionTree | undefined): LeaderInfo[] {
  return leaderDirections(tree).filter((d) => d.id).map((d) => ({
    id: d.id,
    name: d.name,
    ...normalizeExternalDirection(d),
    counts: { ...directionCounts(d), running: d.running || !!d.sessions?.some((session) => session.state === "working") },
  }));
}

export interface LeaderInfo {
  id: string;
  title?: string;
  name?: string;
  project?: string;
  ended?: boolean;
  /** An outside Agent (#8236), with no Persona conversation. The pair is optional and may be incomplete. */
  external?: boolean;
  machine_id?: string;
  session_id?: string;
  counts?: LeaderCounts;
}

/** What a leader's row shows of its direction (#6626): whether anything under it runs (the row's one activity mark, the
 *  tree's `running`), how many of its open tasks urgently need you ("N need you"), and optionally how many completed
 *  tasks await owner verification (`user_check`, shown calmly apart from red Needs you). */
export interface LeaderCounts {
  running: boolean;
  needs_you: number;
  user_check?: number;
}

export function directionCounts(node: Direction | undefined): LeaderCounts {
  const userCheck = node?.counts.user_check;
  return { running: node?.running ?? false, needs_you: node?.counts.needs_you ?? 0, ...(userCheck ? { user_check: userCheck } : {}) };
}

/** Standalone sessions are displayed alongside tasks under an ordinary conversation, each with one home. */
export function conversationDirectionCounts(node: Direction): LeaderCounts {
  const counts = directionCounts(node);
  const waiting = node.sessions?.filter((session) => session.state === "needs_you").length ?? 0;
  return { ...counts, needs_you: counts.needs_you + waiting };
}

/** The names of the current leaders, by conversation id (ended ones and blank names left out). */
export function directionNames(list: readonly LeaderInfo[] | undefined): Map<string, string> {
  const out = new Map<string, string>();
  for (const l of list ?? []) {
    const name = l.name?.trim();
    if (l.id && name && !l.ended) out.set(l.id, name);
  }
  return out;
}

/** What a leader row says: its direction's name, else the conversation's own title. */
export function directionLabel(names: ReadonlyMap<string, string>, id: string, title: string): string {
  return names.get(id) ?? title;
}

/** The counts of the current leaders, by conversation id. */
export function leaderCounts(list: readonly LeaderInfo[] | undefined): Map<string, LeaderCounts> {
  const out = new Map<string, LeaderCounts>();
  for (const l of list ?? []) {
    if (l.id && !l.ended && l.counts) {
      out.set(l.id, { running: l.counts.running === true, needs_you: l.counts.needs_you ?? 0, ...(l.counts.user_check ? { user_check: l.counts.user_check } : {}) });
    }
  }
  return out;
}

/** The current external directions, by their own opaque direction id (never by the outside session id). */
export function leaderExternalDirections(list: readonly LeaderInfo[] | undefined): Map<string, ExternalDirection> {
  const out = new Map<string, ExternalDirection>();
  for (const l of list ?? []) {
    const external = normalizeExternalDirection(l);
    if (l.id && !l.ended && external) out.set(l.id, external);
  }
  return out;
}

/** What a direction's row says at its end: "N need you" while tasks urgently need you, else "". What runs under it is
 *  the row's activity mark alone, never words as well (#6626: one meaning, one expression). */
export function countsLabel(c: Pick<LeaderCounts, "needs_you"> | undefined, t: (key: string, o: { count: number }) => string): string {
  return c && c.needs_you > 0 ? t("sidebar.leader_needs_you", { count: c.needs_you }) : "";
}

/** Secondary verification count for completed tasks awaiting optional owner verification (`user_check`), separate from
 *  the urgent Needs you count. */
export function userCheckLabel(c: Pick<LeaderCounts, "user_check"> | undefined, t: (key: string, o: { count: number }) => string): string {
  return c && (c.user_check ?? 0) > 0 ? t("sidebar.leader_user_check", { count: c.user_check! }) : "";
}

/** Combined row hint for a direction row: urgent Needs you first, then calm To verify when present. */
export function directionHint(c: Pick<LeaderCounts, "needs_you" | "user_check"> | undefined, t: (key: string, o: { count: number }) => string): string {
  return [countsLabel(c, t), userCheckLabel(c, t)].filter(Boolean).join(" · ");
}

/** Every leader's together (the folded section's tally): running when any runs, Needs you and user_check added up. */
export function totalCounts(counts: ReadonlyMap<string, LeaderCounts>, ids: readonly string[]): LeaderCounts {
  const out: LeaderCounts = { running: false, needs_you: 0 };
  let userCheck = 0;
  for (const id of ids) {
    const c = counts.get(id);
    if (c) {
      out.running ||= c.running;
      out.needs_you += c.needs_you;
      userCheck += c.user_check ?? 0;
    }
  }
  if (userCheck > 0) out.user_check = userCheck;
  return out;
}

/** Tally only the rows currently visible under the Persona chats section (deduplicated) so hidden/omitted directions,
 *  main-chat open plans, and folded/unlisted chats never inflate the section header above the visible rows beneath it. */
export function visibleSectionCounts(
  counts: ReadonlyMap<string, LeaderCounts>,
  directionIds: readonly string[],
  visibleRecentIds: readonly string[] = [],
): LeaderCounts {
  const seen = new Set<string>();
  const ids: string[] = [];
  for (const id of directionIds) {
    if (id && !seen.has(id)) { seen.add(id); ids.push(id); }
  }
  for (const id of visibleRecentIds) {
    if (id && !seen.has(id)) { seen.add(id); ids.push(id); }
  }
  return totalCounts(counts, ids);
}

const listeners = new Set<() => void>();
let names: Map<string, string> = new Map();
let counts: Map<string, LeaderCounts> = new Map();
let externals: Map<string, ExternalDirection> = new Map();
let askedFor = "";
let asked = 0;

function set(list: readonly LeaderInfo[] | undefined) {
  names = directionNames(list);
  counts = leaderCounts(list);
  externals = leaderExternalDirections(list);
  listeners.forEach((l) => l());
}

/** The current leaders with their names and counts, as the tree had them: taken at once, and remembered as asked for,
 *  so the next render does not ask again. Returns the leaders' ids in order. */
export function applyLeadersEvent(list: readonly LeaderInfo[] | undefined): string[] {
  asked++;
  set(list);
  const ids = (list ?? []).map((l) => l.id).filter(Boolean);
  toldIds = ids.join("\u0001");
  return ids;
}

/** The leaders the last tree named: while the page shows those, `directions` keeps their names and counts current (it
 *  comes again on any change), so nothing is asked for. */
let toldIds: string | null = null;
const idsOf = (key: string) => key.split("\u0001").map((k) => k.split("\u0000")[0]).filter(Boolean).join("\u0001");

/** Asks the hub for the names when `key` (the leaders and their titles) differs from the last ask. */
function ask(key: string) {
  if (key === askedFor) return;
  askedFor = key;
  if (toldIds !== null && idsOf(key) === toldIds) return;
  const n = ++asked;
  if (!key) return set([]);
  // the tree's names and counts arrive through followTree; only without a tree are the names asked for on their own
  readDirectionTreeOnce()
    .then((t) => (t ? undefined : api<{ leaders?: LeaderInfo[] }>(LEADERS_PATH).then((res) => n === asked && set(res.leaders ?? [])))) // an older hub: names only
    // a failed read: the rows keep their titles; the next change asks again
    .catch(() => n === asked && (askedFor = ""));
}

/** The tree's leaders, every time the tree changes (lib/direction-tree.ts reads it, for every screen at once). */
function followTree() {
  const t = directionTreeNow();
  if (t) applyLeadersEvent(treeLeaders(t));
}
subscribeDirectionTree(followTree);

/** Forget the names (another login, tests). */
export function resetDirectionNames() {
  askedFor = "";
  asked++;
  names = new Map();
  counts = new Map();
  externals = new Map();
  toldIds = null;
  resetDirectionTree();
}

const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => void listeners.delete(l);
};
const snapshot = () => names;

/** The direction names of `leaders` (ids), asked for again when `key` changes: pass the leaders with their titles,
 *  so a rename that changes a fallback name is picked up. */
export function useDirectionNames(key: string): ReadonlyMap<string, string> {
  useEffect(() => ask(key), [key]);
  return useSyncExternalStore(subscribe, snapshot, snapshot);
}

/** The direction name of one conversation, or undefined when it leads none (or the names are not in yet): what its page's
 *  header calls a leader conversation, as the sidebar's row does. Reads what the tree or the sidebar asked for, asks for
 *  nothing itself. */
export function useDirectionName(id: string): string | undefined {
  const name = () => names.get(id);
  return useSyncExternalStore(subscribe, name, name);
}

/** The direction names read so far, once (Forward to's rows, as the sidebar names them); a view follows them with a hook. */
export const directionNamesNow = (): ReadonlyMap<string, string> => names;

/** The currently cached direction names without triggering a fetch. */
export function useCachedDirectionNames(): ReadonlyMap<string, string> {
  return useSyncExternalStore(subscribe, snapshot, snapshot);
}

const countsSnapshot = () => counts;

/** The current leaders' counts (read with useDirectionNames, which asks for them). */
export function useLeaderCounts(): ReadonlyMap<string, LeaderCounts> {
  return useSyncExternalStore(subscribe, countsSnapshot, countsSnapshot);
}

/** The same external metadata the subscribed names and counts carry; their update also redraws the sidebar. */
export const directionExternal = (id: string): ExternalDirection | undefined => externals.get(id);

/** A permanent external id is already fully described by the tree, not a missing conversation to reread forever. */
export const isExternalDirection = (id: string): boolean => externals.has(id);

/** Reads the tree (on every hello, `since` the socket opened: a read sent since then serves; with `changed`, on
 *  `directions`, once more after any read out): the leaders' ids in order, or null when it could not be read (an older
 *  hub, a failure), in which case nothing changes. The names and counts are already taken from it by then (followTree). */
export async function readDirectionTree(changed = false, since?: number): Promise<string[] | null> {
  const t = await (changed ? refreshDirectionTree() : readDirectionTreeOnce(since));
  return t ? treeLeaders(t).map((l) => l.id) : null;
}
