// Smart composite priority sorting for Persona Agents lists.
// Blends urgency tier (needs_you > error > active working > unread/just-finished > pinned > background > idle > offline),
// pinned status, recent foreground user attention decay, and time-decay recency while honoring frozen clocks from
// useActivityDates / useActivityRanks so rows never jump under a hovering pointer.
import { useSyncExternalStore } from "react";
import { activityOf, backgroundWaiting, stateOf, viewOf } from "./format";
import { isMuted } from "./session-actions";
import { sortDate, type ActivityDate, type ActivityRank } from "./agent-sort";
import type { AgentMutes, Space } from "./agent-groups";
import type { HerdrMachine, HerdrSpace } from "./herdr-tree";
import type { RepoMachine, RepoWorktree } from "./agent-repos-core";
import type { TreeAgent } from "./todo-tree";
import { byWorkspacePin } from "./workspace-catalog";
import { byTime, timeMs } from "./times";
import { agentKey, type AgentPins } from "./pins";
import type { Session } from "./types";

const RECENT_FOCUS_KEY = "persona.smartSortRecentFocus.v1";
const RECENT_FOCUS_MAX_ENTRIES = 48;
const RECENT_FOCUS_HALF_LIFE_MS = 30 * 60_000;
const FOCUS_FREQ_HALF_LIFE_MS = 2 * 60 * 60_000;
const RECENCY_HALF_LIFE_MS = 60 * 60_000;
const WORKING_FRESH_HALF_LIFE_MS = 25 * 60_000;

interface FocusEntry {
  ts: number;
  count: number;
}

let focusEntries = new Map<string, FocusEntry>();
let focusLoaded = false;
let focusRevision = 0;
const focusListeners = new Set<() => void>();

function notifyFocusListeners() {
  focusRevision += 1;
  focusListeners.forEach((fn) => fn());
}

function reloadFocusTimestamps() {
  focusLoaded = false;
  focusEntries = new Map();
  loadFocusEntries();
  notifyFocusListeners();
}

if (typeof window !== "undefined") {
  window.addEventListener("storage", (ev) => {
    if (ev.key === RECENT_FOCUS_KEY || ev.key === null) {
      reloadFocusTimestamps();
    }
  });
}

/** Subscribe to recent-focus updates so Sidebar smart-sort comparators re-evaluate when focus changes. */
export function useSmartFocusRevision(): number {
  return useSyncExternalStore(
    (cb) => {
      focusListeners.add(cb);
      return () => {
        focusListeners.delete(cb);
      };
    },
    () => focusRevision,
    () => focusRevision,
  );
}

function loadFocusEntries(): Map<string, FocusEntry> {
  if (focusLoaded) return focusEntries;
  focusLoaded = true;
  try {
    const raw = localStorage.getItem(RECENT_FOCUS_KEY);
    if (!raw) return focusEntries;
    const parsed = JSON.parse(raw) as unknown;
    if (parsed && typeof parsed === "object") {
      for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
        if (typeof v === "number" && Number.isFinite(v) && v > 0) {
          focusEntries.set(k, { ts: v, count: 1 });
        } else if (v && typeof v === "object") {
          const rec = v as { ts?: unknown; count?: unknown };
          if (typeof rec.ts === "number" && Number.isFinite(rec.ts) && rec.ts > 0) {
            const count = typeof rec.count === "number" && Number.isFinite(rec.count) && rec.count > 0 ? rec.count : 1;
            focusEntries.set(k, { ts: rec.ts, count: Math.min(8, count) });
          }
        }
      }
    }
  } catch {
    // Ignore unreadable storage.
  }
  return focusEntries;
}

function saveFocusEntries() {
  try {
    const entries = [...focusEntries.entries()]
      .sort((a, b) => b[1].ts - a[1].ts)
      .slice(0, RECENT_FOCUS_MAX_ENTRIES);
    focusEntries = new Map(entries);
    localStorage.setItem(RECENT_FOCUS_KEY, JSON.stringify(Object.fromEntries(entries)));
  } catch {
    // Ignore storage quota errors.
  }
}

/** Record when the user actively opened/focused a session so smart sort grants smooth foreground affinity. */
export function recordSmartSessionFocus(mid: string, sid: string, nowMs = Date.now()) {
  if (!mid || !sid) return;
  const key = agentKey({ machine_id: mid, session_id: sid });
  const map = loadFocusEntries();
  const prev = map.get(key);
  let nextCount = 1;
  if (prev && prev.ts > 0) {
    const decayed = prev.count * Math.pow(0.5, Math.max(0, nowMs - prev.ts) / FOCUS_FREQ_HALF_LIFE_MS);
    nextCount = Math.min(8, Number((decayed + 1).toFixed(2)));
  }
  map.set(key, { ts: nowMs, count: nextCount });
  saveFocusEntries();
  notifyFocusListeners();
}

export function clearSmartSessionFocusForTests() {
  focusEntries = new Map();
  focusLoaded = true;
  try {
    localStorage.removeItem(RECENT_FOCUS_KEY);
  } catch {
    // Ignore storage failures.
  }
  notifyFocusListeners();
}

export function getSmartSessionFocusTime(mid: string, sid: string): number {
  return loadFocusEntries().get(agentKey({ machine_id: mid, session_id: sid }))?.ts ?? 0;
}

function getSmartSessionFocusEntry(mid: string, sid: string): FocusEntry | undefined {
  return loadFocusEntries().get(agentKey({ machine_id: mid, session_id: sid }));
}

export interface SmartSortContext {
  nowMs?: number;
  pins?: AgentPins | null;
  mutes?: AgentMutes | null;
  rankOf?: ActivityRank;
  dateOf?: ActivityDate;
}

function isSessionPinned(s: Session, pins: AgentPins | null | undefined): boolean {
  if (!pins) return false;
  return pins.sessions.includes(agentKey(s));
}

/**
 * Compute a deterministic smart-priority score for a session (higher = closer to top).
 * Tier weights separate urgent items cleanly while recency + pin + foreground focus rank peers smoothly within a tier.
 */
export function computeSmartSessionScore(s: Session, ctx: SmartSortContext = {}): number {
  const nowMs = ctx.nowMs ?? Date.now();
  const dateStr = (ctx.dateOf ?? sortDate)(s);
  const updatedMs = timeMs(dateStr);
  const pinned = isSessionPinned(s, ctx.pins);
  const muted = ctx.mutes ? isMuted(s, ctx.mutes) : false;
  const phase = stateOf(s);
  const activity = activityOf(s);
  const hubRank = (ctx.rankOf ?? ((x: Session) => viewOf(x).rank))(s);
  const bgWait = backgroundWaiting(s);

  const updatedAgeMs = updatedMs > 0 ? Math.max(0, nowMs - updatedMs) : Number.POSITIVE_INFINITY;

  let tierScore: number;
  if (phase === "needs_you" || activity === "needs_you") {
    tierScore = muted ? 480 : 1200;
  } else if (phase === "error" || s.status === "error") {
    tierScore = muted ? 460 : 1120;
  } else if ((phase === "working" || activity === "working") && !bgWait) {
    // Fresh active working sessions stay high; long-running silent/batch workers decay smoothly so they
    // don't bury freshly finished, pinned, or actively focused conversations.
    const freshness = Number.isFinite(updatedAgeMs) ? Math.pow(0.5, updatedAgeMs / WORKING_FRESH_HALF_LIFE_MS) : 0;
    tierScore = muted ? 400 : 620 + 260 * freshness;
  } else if (activity === "unread" || phase === "done") {
    const finishFresh = Number.isFinite(updatedAgeMs) ? Math.pow(0.5, updatedAgeMs / RECENCY_HALF_LIFE_MS) : 0;
    tierScore = muted ? 360 : 720 + 130 * finishFresh;
  } else if (bgWait) {
    tierScore = muted ? 320 : 600;
  } else if (activity === "offline") {
    tierScore = 180;
  } else if (phase === "idle" || activity === "idle") {
    tierScore = 500;
  } else {
    tierScore = 180;
  }

  // Minor tie-break nudge honoring the hub's authoritative rank ordering within identical coarse buckets.
  const rankBonus = Number.isFinite(hubRank) ? Math.max(0, 24 - hubRank * 3) : 0;

  // Pinned boost keeps starred work near the top (below blocking needs_you/error, above unpinned background jobs).
  const pinBonus = pinned ? (muted ? 120 : activity === "offline" ? 220 : 380) : 0;

  // Smooth half-life decay for recency (0..110 points).
  const recencyBonus = Number.isFinite(updatedAgeMs) ? 110 * Math.pow(0.5, updatedAgeMs / RECENCY_HALF_LIFE_MS) : 0;

  // Strong foreground attention affinity (recency + frequency) so sessions you actively drive stay right
  // at hand even after their turn finishes, instead of sinking under background batch workers.
  let focusBonus = 0;
  const focus = getSmartSessionFocusEntry(s.machine_id, s.session_id);
  if (focus && focus.ts > 0) {
    const focusAge = Math.max(0, nowMs - focus.ts);
    const recencyAffinity = 340 * Math.pow(0.5, focusAge / RECENT_FOCUS_HALF_LIFE_MS);
    const freqAffinity =
      80 * Math.min(1, Math.max(0, focus.count - 1) / 4) * Math.pow(0.5, focusAge / (RECENT_FOCUS_HALF_LIFE_MS * 2));
    focusBonus = muted ? (recencyAffinity + freqAffinity) * 0.25 : recencyAffinity + freqAffinity;
  }

  return tierScore + rankBonus + pinBonus + recencyBonus + focusBonus;
}

/** Comparator for smart priority sorting: highest composite score first, then newest update, then stable IDs. */
export function smartAgentOrder(ctx: SmartSortContext = {}) {
  const dateOf = ctx.dateOf ?? sortDate;
  const nowMs = ctx.nowMs ?? Date.now();
  const pinnedCtx: SmartSortContext = { ...ctx, nowMs, dateOf };
  return (a: Session, b: Session): number => {
    const diff = computeSmartSessionScore(b, pinnedCtx) - computeSmartSessionScore(a, pinnedCtx);
    if (Math.abs(diff) > 1e-6) return diff;
    return byTime(dateOf(b), dateOf(a)) || a.session_id.localeCompare(b.session_id) || a.machine_id.localeCompare(b.machine_id);
  };
}

/** Apply smart composite priority ordering across all Persona sidebar tree groupings. */
export function smartPriorityTrees(
  ctx: SmartSortContext = {},
  spaceOrder?: ReadonlyMap<string, number> | null,
) {
  const dateOf = ctx.dateOf ?? sortDate;
  const nowMs = ctx.nowMs ?? Date.now();
  const resolvedCtx: SmartSortContext = { ...ctx, nowMs, dateOf };
  const bySmart = smartAgentOrder(resolvedCtx);

  const bestScore = (sessions: readonly Session[]): { score: number; date: string } => {
    let score = -Infinity;
    let date = "";
    for (const s of sessions) {
      const sc = computeSmartSessionScore(s, resolvedCtx);
      if (sc > score) score = sc;
      const d = dateOf(s);
      if (timeMs(d) > timeMs(date)) date = d;
    }
    return { score, date };
  };

  const smartFirst = <T,>(list: readonly T[], sessions: (x: T) => readonly Session[], id: (x: T) => string): T[] =>
    list
      .map((x) => ({ x, b: bestScore(sessions(x)), k: id(x) }))
      .sort((a, b) => {
        const diff = b.b.score - a.b.score;
        if (Math.abs(diff) > 1e-6) return diff;
        return byTime(b.b.date, a.b.date) || a.k.localeCompare(b.k);
      })
      .map(({ x }) => x);

  const space = (sp: HerdrSpace): HerdrSpace => ({
    ...sp,
    tabs: smartFirst(sp.tabs, (tab) => tab.sessions, (tab) => tab.key),
    children: smartFirst(sp.children.map(space), (c) => c.tree, (c) => c.key),
    loose: [...sp.loose].sort(bySmart),
  });

  const machineTree = (tree: readonly HerdrMachine[]): HerdrMachine[] =>
    tree.map((m) => {
      const spaces = m.spaces.map(space);
      const pinned = spaces.filter((sp) => sp.pinned);
      const rest = spaces.filter((sp) => !sp.pinned);
      const hubPlace = (sp: HerdrSpace) =>
        spaceOrder?.get(`${sp.machineId}/${sp.sessions.find((x) => x.space_id)?.space_id ?? ""}`) ??
        Number.MAX_SAFE_INTEGER;
      const ordered = (list: HerdrSpace[]) => {
        const ranked = smartFirst(list, (sp) => sp.tree, (sp) => sp.key);
        return spaceOrder
          ? ranked
              .map((sp, i) => ({ sp, i }))
              .sort((a, b) => hubPlace(a.sp) - hubPlace(b.sp) || a.i - b.i)
              .map(({ sp }) => sp)
          : ranked;
      };
      return { ...m, spaces: [...ordered(pinned), ...ordered(rest)], other: [...m.other].sort(bySmart) };
    });

  const projects = <T extends { spaces: readonly Space[]; loose: readonly Session[] }>(built: T): T => ({
    ...built,
    spaces: smartFirst(
      built.spaces.map((sp) => ({ ...sp, sessions: [...sp.sessions].sort(bySmart) })),
      (sp) => sp.sessions,
      (sp) => sp.key,
    ),
    loose: [...built.loose].sort(bySmart),
  });

  const worktree = (w: RepoWorktree): RepoWorktree => ({
    ...w,
    sessions: [...w.sessions].sort(bySmart),
    children: smartFirst(w.children.map(worktree), (c) => c.tree, (c) => c.key).sort(byWorkspacePin),
  });

  const repoMachines = (list: readonly RepoMachine[]): RepoMachine[] =>
    list.map((m) => ({
      ...m,
      repos: smartFirst(
        m.repos.map((r) => ({ ...r, worktrees: r.worktrees.map(worktree) })),
        (r) => r.worktrees.flatMap((w) => w.tree),
        (r) => r.key,
      ).sort(byWorkspacePin),
    }));

  const agentsTree = (agents: readonly TreeAgent[]): TreeAgent[] =>
    agents.map((a) => ({ ...a, children: agentsTree(a.children) })).sort((a, b) => bySmart(a.session, b.session));

  return { machineTree, projects, repoMachines, agentsTree };
}
