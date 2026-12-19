// Keep read Agent rows in their previous section for the current Web page visit (#18021), or across page
// navigations until refresh / Clear seen when the hub opt-in keep_seen_unread setting is on (#19618).
// Read receipts are independent of this in-memory presentation state.
import { useMemo, useSyncExternalStore } from "react";
import type { HeldOrderOptions, HeldPlace, HeldSeenMap } from "./agent-groups";
import { activityOf } from "./format";
import { agentKey } from "./pins";
import { seenCopy, unseen } from "./seen-outbox";
import { sameValue } from "./stable-lines";
import type { Session } from "./types";

export interface SeenVisitSnapshot {
  generation: number;
  seen: HeldSeenMap;
  open: Readonly<Record<string, HeldPlace>>;
  snapshots: Readonly<Record<string, Session>>;
}

let shownThisVisit = new Map<string, HeldPlace>();
let keepAcrossNav = false;
let visit: SeenVisitSnapshot = { generation: 0, seen: {}, open: {}, snapshots: {} };
const visitListeners = new Set<() => void>();
const EMPTY_HELD: HeldOrderOptions = {};

function emitVisit(next: SeenVisitSnapshot) {
  visit = next;
  visitListeners.forEach((f) => f());
}

const subscribeVisit = (l: () => void) => { visitListeners.add(l); return () => { visitListeners.delete(l); }; };
export const getSeenVisit = (): SeenVisitSnapshot => visit;
export const getShownThisVisitForTest = (): ReadonlyMap<string, HeldPlace> => shownThisVisit;
export const useSeenVisit = (): SeenVisitSnapshot => useSyncExternalStore(subscribeVisit, getSeenVisit, getSeenVisit);

export function heldOrderFor(state: SeenVisitSnapshot): HeldOrderOptions {
  const hasOpen = Object.keys(state.open).length > 0;
  const hasSeen = Object.keys(state.seen).length > 0;
  if (!hasSeen && !hasOpen) return EMPTY_HELD;
  return { heldSeen: hasOpen ? (hasSeen ? { ...state.seen, ...state.open } : state.open) : state.seen };
}

export function useHeldSeenOrder(): HeldOrderOptions {
  const state = useSeenVisit();
  return useMemo(() => heldOrderFor(state), [state]);
}

export function noteShownUnseen(rows: Readonly<Record<string, HeldPlace>>, currentSessions?: readonly Session[]): void {
  const keys = Object.keys(rows);
  if (!keys.length) return;
  for (const key of keys) shownThisVisit.set(key, rows[key]!);
  if (currentSessions) holdNotedSeen(currentSessions, keys);
}

export function holdNotedSeen(sessions: Iterable<Session>, onlyKeys?: Iterable<string>): void {
  const hasShown = shownThisVisit.size > 0;
  if (!hasShown && !Object.keys(visit.snapshots).length) return;

  const byKey = new Map<string, Session>();
  for (const s of sessions) byKey.set(agentKey(s), s);

  const seen: Record<string, HeldPlace> = { ...visit.seen };
  const snapshots: Record<string, Session> = { ...visit.snapshots };
  let changed = false;

  if (hasShown) {
    for (const key of onlyKeys ?? shownThisVisit.keys()) {
      const place = shownThisVisit.get(key);
      if (!place) continue;
      const s = byKey.get(key);
      const st = s ? activityOf(s) : undefined;
      if (s && (st === "idle" || st === "unknown") && !unseen(s)) shownThisVisit.delete(key);
      else if (!(key in seen)) continue;
      if (seen[key] !== place) { seen[key] = place; changed = true; }
      if (s && !sameValue(snapshots[key], s)) { snapshots[key] = s; changed = true; }
    }
  }
  for (const key of Object.keys(snapshots)) {
    const s = byKey.get(key);
    if (s && !sameValue(snapshots[key], s)) { snapshots[key] = s; changed = true; }
  }
  if (changed) emitVisit({ generation: visit.generation, seen, open: visit.open, snapshots });
}

export function recordMarkedSeen(s: Session, place: HeldPlace, isViewed: boolean): void {
  const key = agentKey(s);
  const copy = seenCopy(s);
  const open = isViewed && visit.open[key] !== place ? { ...visit.open, [key]: place } : visit.open;
  const keep = !isViewed || shownThisVisit.has(key) || key in visit.seen;
  if (keep) shownThisVisit.delete(key);
  const seen = keep && visit.seen[key] !== place ? { ...visit.seen, [key]: place } : visit.seen;
  const snapshots = (key in open || key in seen) && !sameValue(visit.snapshots[key], copy) ? { ...visit.snapshots, [key]: copy } : visit.snapshots;
  if (open !== visit.open || seen !== visit.seen || snapshots !== visit.snapshots) emitVisit({ generation: visit.generation, seen, open, snapshots });
}

export function releaseOpenSeen(key: string): void {
  if (!(key in visit.open)) return;
  const open = { ...visit.open };
  delete open[key];
  let snapshots = visit.snapshots;
  if (!(key in visit.seen) && key in snapshots) {
    const next = { ...snapshots };
    delete next[key];
    snapshots = next;
  }
  emitVisit({ generation: visit.generation, seen: visit.seen, open, snapshots });
}

export function releaseSeen(keys: Iterable<string>): void {
  const seen: Record<string, HeldPlace> = { ...visit.seen };
  const open: Record<string, HeldPlace> = { ...visit.open };
  const snapshots: Record<string, Session> = { ...visit.snapshots };
  let changed = false;
  for (const key of keys) {
    shownThisVisit.delete(key);
    if (key in seen) { delete seen[key]; changed = true; }
    if (key in open) { delete open[key]; changed = true; }
    if (key in snapshots) { delete snapshots[key]; changed = true; }
  }
  if (changed) emitVisit({ generation: visit.generation, seen, open, snapshots });
}

export function releaseAllSeen(keeping?: Readonly<Record<string, HeldPlace>>): void {
  shownThisVisit = new Map(keeping ? Object.entries(keeping) : []);
  if (Object.keys(visit.seen).length || Object.keys(visit.open).length || Object.keys(visit.snapshots).length) {
    emitVisit({ generation: visit.generation, seen: {}, open: {}, snapshots: {} });
  }
}

export function keepSeenAcrossNavigation(): boolean {
  return keepAcrossNav;
}

export function setKeepSeenAcrossNavigation(on: boolean): void {
  const prev = keepAcrossNav;
  keepAcrossNav = on;
  if (prev && !on) resetSeenVisit(true);
}

/** Collapse read rows at a page boundary unless the opt-in keep_seen_unread setting is on (#18021, #19618). */
export function resetSeenVisitOnNavigation(): void {
  if (keepAcrossNav) return;
  resetSeenVisit(true);
}

/** The sidebar can keep showing the same unread rows across pages. A different assistant starts with no candidates. */
export function resetSeenVisit(keepUnread = false): void {
  if (!keepUnread) shownThisVisit.clear();
  emitVisit({ generation: visit.generation + 1, seen: {}, open: {}, snapshots: {} });
}
