// The Agents list's opt-in activity order (Settings › Agents › "Sort Agents by recent activity", the hub's
// `sort_by_activity`). Off (the default) the sidebar keeps the stable structural order of #11801: the hub's computer
// order, herdr's workspaces, tabs and panes. On, the rows go by time only and each grouping's sections (machines,
// spaces, repositories, tabs) by their latest agent, except that "By repo" keeps its machines in order. By status the
// sections are the states, so that grouping keeps its own order.
//
// Every helper takes the clock it reads an agent's time from (`ActivityDate`): the sidebar freezes it while the pointer
// is over the list or focus is in it (`useActivityDates`), so the order only moves once the person has looked away.
import { useLayoutEffect, useMemo, useRef } from "react";
import type { Space } from "./agent-groups";
import type { AgentPhase } from "./agent-view-wire";
import type { RepoMachine, RepoWorktree } from "./agent-repos-core";
import { stateOf, viewOf } from "./format";
import type { HerdrMachine, HerdrSpace } from "./herdr-tree";
import {
  compareStabilizedItems,
  useSidebarTimeSort,
  useStabilizedTimeSnapshot,
  type SidebarTimeSortMode,
  type TimeSortBucket,
} from "./sidebar-time-sort";
import type { TodoTree, TreeAgent } from "./todo-tree";
import type { Session } from "./types";
import { byTime, timeMs } from "./times";
import { byWorkspacePin } from "./workspace-catalog";

/** An agent's time for ordering. */
export type ActivityDate = (s: Session) => string;

/** An agent's time: a working one by when it started working, so its every line does not move it. */
export function sortDate(s: Session): string {
  return (stateOf(s) === "working" ? s.state_since || s.updated_at : s.updated_at) ?? "";
}

const keyOf = (s: Session) => `${s.machine_id}\u0000${s.session_id}`;

/** The times as of the last render the list was not held still, and the clock that reads them. While `frozen` the
 *  order keeps those times (a session this clock has not seen yet reads its own), so state marks, counts and rows
 *  update in place and nothing moves; once released it reads the current times and the list reorders. */
export function useActivityDates(sessions: readonly Session[], frozen: boolean): ActivityDate {
  const live = useMemo(() => new Map(sessions.map((s): [string, string] => [keyOf(s), sortDate(s)])), [sessions]);
  const held = useRef(live);
  if (!frozen) held.current = live;
  const dates = frozen ? held.current : live;
  return useMemo(() => (s: Session) => dates.get(keyOf(s)) ?? sortDate(s), [dates]);
}

/** An agent's place in the priority order (#18750), lower first: the hub's rank as it sends it (docs/protocol/agent-states.md
 *  "Rank": error, needs you, done, working, idle, a muted one last in its phase), the order the iPhone sorts its rows by
 *  (AgentListOrder.rank). Nothing is derived here: a different order is the hub's to say, so every client shows the same. */
export type ActivityRank = (s: Session) => number;
const rankOf: ActivityRank = (s) => viewOf(s).rank;

/** The ranks as of the last render the list was not held still, as `useActivityDates` keeps the times: while `frozen`
 *  a row that changes state keeps its place until the person looks away. */
export function useActivityRanks(sessions: readonly Session[], frozen: boolean): ActivityRank {
  const live = useMemo(() => new Map(sessions.map((s): [string, number] => [keyOf(s), rankOf(s)])), [sessions]);
  const held = useRef(live);
  if (!frozen) held.current = live;
  const ranks = frozen ? held.current : live;
  return useMemo(() => (s: Session) => ranks.get(keyOf(s)) ?? rankOf(s), [ranks]);
}

/** An agent's section in By status: its state as of the last render the list was not held still, as `useActivityDates`
 *  keeps the times, so a row that changes state keeps its section (its dot shows the new one) until the person looks
 *  away (the user, 2026-12-11). One held in Idle, which is drawn folded, that comes to need the user or fails goes up at
 *  once: what needs the user is never hidden. */
export type ActivityPhase = (s: Session) => AgentPhase;

export function useActivityPhases(sessions: readonly Session[], frozen: boolean): ActivityPhase {
  const live = useMemo(() => new Map(sessions.map((s): [string, AgentPhase] => [keyOf(s), stateOf(s)])), [sessions]);
  const held = useRef(live);
  if (!frozen) held.current = live;
  const phases = frozen ? held.current : live;
  return useMemo(() => (s: Session) => {
    const now = stateOf(s);
    const was = phases.get(keyOf(s));
    return was === undefined || (was === "idle" && (now === "needs_you" || now === "error")) ? now : was;
  }, [phases]);
}

/** The priority order (the iPhone's By Status): by rank, then the most recently updated, then by id. */
export function priorityOrder(rank: ActivityRank = rankOf, dateOf: ActivityDate = sortDate) {
  return (a: Session, b: Session): number =>
    rank(a) - rank(b) || byTime(dateOf(b), dateOf(a)) || a.session_id.localeCompare(b.session_id) || a.machine_id.localeCompare(b.machine_id);
}

/** The priority order applied to a whole grouping's tree (#18750), as the phone lists it: inside each machine (which keep
 *  the hub's order, so a section does not jump), its spaces, nested spaces, tabs and repositories by their most urgent
 *  agent (its rank), then their latest; the agents in each by `priorityOrder`. Pinned spaces still lead their machine
 *  and a tab's panes keep their layout order. */
/** `spaceOrder`: the hub's order of the spaces (lib/space-order.ts, `machine/id` → place), which "By machine" takes over
 *  its own ranking where the hub sends one (the iPhone's rule, #19150); a space it does not name keeps its place after
 *  those it does. */
export function priorityTrees(rank: ActivityRank = rankOf, dateOf: ActivityDate = sortDate, spaceOrder?: ReadonlyMap<string, number> | null) {
  const byPriority = priorityOrder(rank, dateOf);
  /** The most urgent rank among `sessions` and, for a tie, the latest time. */
  const best = (sessions: readonly Session[]): { r: number; d: string } => {
    let r = Number.MAX_SAFE_INTEGER, d = "";
    for (const s of sessions) {
      const x = rank(s);
      if (x < r) r = x;
      const at = dateOf(s);
      if (timeMs(at) > timeMs(d)) d = at;
    }
    return { r, d };
  };
  const urgentFirst = <T,>(list: readonly T[], sessions: (x: T) => readonly Session[], id: (x: T) => string): T[] =>
    list.map((x) => ({ x, b: best(sessions(x)), k: id(x) }))
      .sort((a, b) => a.b.r - b.b.r || byTime(b.b.d, a.b.d) || a.k.localeCompare(b.k))
      .map(({ x }) => x);

  const space = (sp: HerdrSpace): HerdrSpace => ({
    ...sp,
    tabs: urgentFirst(sp.tabs, (tab) => tab.sessions, (tab) => tab.key),
    children: urgentFirst(sp.children.map(space), (c) => c.tree, (c) => c.key),
    loose: [...sp.loose].sort(byPriority),
  });

  /** "By machine". */
  const machineTree = (tree: readonly HerdrMachine[]): HerdrMachine[] =>
    tree.map((m) => {
      const spaces = m.spaces.map(space);
      const pinned = spaces.filter((sp) => sp.pinned);
      const rest = spaces.filter((sp) => !sp.pinned);
      const hubPlace = (sp: HerdrSpace) => spaceOrder?.get(`${sp.machineId}/${sp.sessions.find((x) => x.space_id)?.space_id ?? ""}`) ?? Number.MAX_SAFE_INTEGER;
      const urgent = (list: HerdrSpace[]) => {
        const ranked = urgentFirst(list, (sp) => sp.tree, (sp) => sp.key);
        return spaceOrder ? ranked.map((sp, i) => ({ sp, i })).sort((a, b) => hubPlace(a.sp) - hubPlace(b.sp) || a.i - b.i).map(({ sp }) => sp) : ranked;
      };
      return { ...m, spaces: [...urgent(pinned), ...urgent(rest)], other: [...m.other].sort(byPriority) };
    });

  /** "By project": the spaces by their most urgent agent (`arrangeSpaces` still puts the pinned ones first), "Other
   *  agents" by priority. */
  const projects = <T extends { spaces: readonly Space[]; loose: readonly Session[] }>(built: T): T =>
    ({ ...built, spaces: urgentFirst(built.spaces.map((sp) => ({ ...sp, sessions: [...sp.sessions].sort(byPriority) })), (sp) => sp.sessions, (sp) => sp.key), loose: [...built.loose].sort(byPriority) });

  const worktree = (w: RepoWorktree): RepoWorktree => ({
    ...w,
    sessions: [...w.sessions].sort(byPriority),
    children: urgentFirst(w.children.map(worktree), (c) => c.tree, (c) => c.key).sort(byWorkspacePin),
  });

  /** "By repo": each machine's repositories by their most urgent agent; a repository's main checkout still first. */
  const repoMachines = (list: readonly RepoMachine[]): RepoMachine[] =>
    list.map((m) => ({
      ...m,
      repos: urgentFirst(m.repos.map((r) => ({ ...r, worktrees: r.worktrees.map(worktree) })), (r) => r.worktrees.flatMap((w) => w.tree), (r) => r.key).sort(byWorkspacePin),
    }));

  return { machineTree, projects, repoMachines };
}

export type StabilizedActivityConfig = {
  bucket: TimeSortBucket;
  sessionOrder: ReadonlyMap<string, number>;
  groupOrder: ReadonlyMap<string, number>;
  onGroupOrder?: (keys: readonly string[]) => void;
};

/** The helpers for one clock, optionally stabilized with time buckets and intra-bucket order memory. */
export function activityOrder(dateOf: ActivityDate = sortDate, stabilized?: StabilizedActivityConfig) {
  /** The latest of the agents' times ("" for none). */
  const latestOf = (sessions: readonly Session[]): string => {
    let out = "";
    for (const s of sessions) {
      const d = dateOf(s);
      if (timeMs(d) > timeMs(out)) out = d;
    }
    return out;
  };

  /** The most recently updated first, then by id (or stabilized intra-bucket rank when configured). */
  const byUpdated = (a: Session, b: Session): number => {
    if (stabilized) {
      return compareStabilizedItems(
        { id: keyOf(a), timeMs: timeMs(dateOf(a)) },
        { id: keyOf(b), timeMs: timeMs(dateOf(b)) },
        stabilized.bucket,
        stabilized.sessionOrder,
      );
    }
    return byTime(dateOf(b), dateOf(a)) || a.session_id.localeCompare(b.session_id) || a.machine_id.localeCompare(b.machine_id);
  };

  /** `list` with the most recent first (`date`), ties by `id` (or stabilized intra-bucket rank); a new array. */
  const latestFirst = <T,>(list: readonly T[], date: (x: T) => string, id: (x: T) => string): T[] => {
    if (stabilized) {
      const sorted = list
        .map((x) => ({ x, id: id(x), timeMs: timeMs(date(x)) }))
        .sort((a, b) => compareStabilizedItems(a, b, stabilized.bucket, stabilized.groupOrder));
      stabilized.onGroupOrder?.(sorted.map((item) => item.id));
      return sorted.map(({ x }) => x);
    }
    return list.map((x) => ({ x, d: date(x), k: id(x) }))
      .sort((a, b) => byTime(b.d, a.d) || a.k.localeCompare(b.k))
      .map(({ x }) => x);
  };

  /** "By project": the spaces by their latest agent, the agents inside by time. `arrangeSpaces` still puts the pinned ones
   *  first and folds the quiet ones. */
  const spacesByUpdate = (spaces: readonly Space[]): Space[] =>
    latestFirst(spaces.map((sp) => ({ ...sp, sessions: [...sp.sessions].sort(byUpdated) })), (sp) => latestOf(sp.sessions), (sp) => sp.key);

  /** "By project", both halves: the spaces as `spacesByUpdate`, and "Other agents" (`loose`) by time too. */
  const projectsByUpdate = <T extends { spaces: readonly Space[]; loose: readonly Session[] }>(built: T): T =>
    ({ ...built, spaces: spacesByUpdate(built.spaces), loose: [...built.loose].sort(byUpdated) });

  const spaceByUpdate = (sp: HerdrSpace): HerdrSpace => {
    const tabs = latestFirst(sp.tabs, (tab) => latestOf(tab.sessions), (tab) => tab.key);
    const children = latestFirst(sp.children.map(spaceByUpdate), (c) => latestOf(c.tree), (c) => c.key);
    return { ...sp, tabs, children, loose: [...sp.loose].sort(byUpdated) };
  };

  /** "By machine": the machines, their spaces, nested spaces and tabs by their latest agent (pinned spaces still lead
   *  their machine); a tab's panes keep their layout order. */
  const machineTreeByUpdate = (tree: readonly HerdrMachine[]): HerdrMachine[] => {
    const machines = tree.map((m) => {
      const spaces = m.spaces.map(spaceByUpdate);
      const pinned = spaces.filter((sp) => sp.pinned);
      const rest = spaces.filter((sp) => !sp.pinned);
      const latest = (list: HerdrSpace[]) => latestFirst(list, (sp) => latestOf(sp.tree), (sp) => sp.key);
      return { ...m, spaces: [...latest(pinned), ...latest(rest)], other: [...m.other].sort(byUpdated) };
    });
    return latestFirst(machines, (m) => latestOf(m.sessions), (m) => m.key);
  };

  const repoWorktreeByUpdate = (w: RepoWorktree): RepoWorktree => {
    const children = latestFirst(w.children.map(repoWorktreeByUpdate), (c) => latestOf(c.tree), (c) => c.key).sort(byWorkspacePin);
    return { ...w, sessions: [...w.sessions].sort(byUpdated), children };
  };

  /** "By repo": each machine's repositories by their latest agent, including nested worktrees; the machines keep their
   *  order (a section does not jump when another computer's agent updates); a repository's main checkout still comes
   *  first, child worktrees sort by their latest descendant, and agents by time. */
  const repoMachinesByUpdate = (list: readonly RepoMachine[]): RepoMachine[] =>
    list.map((m) => ({
      ...m,
      repos: latestFirst(
        m.repos.map((r) => ({ ...r, worktrees: r.worktrees.map(repoWorktreeByUpdate) })),
        (r) => latestOf(r.worktrees.flatMap((w) => w.tree)),
        (r) => r.key,
      ).sort(byWorkspacePin),
    }));

  const agentsByUpdate = (agents: readonly TreeAgent[]): TreeAgent[] =>
    agents.map((a) => ({ ...a, children: agentsByUpdate(a.children) })).sort((a, b) => byUpdated(a.session, b.session));

  /** "By to-do": the to-dos keep their order (ranked by their own status), the agents under each by time. */
  const todoTreeByUpdate = (tree: TodoTree): TodoTree => ({
    projects: tree.projects.map((p) => ({ ...p, todos: p.todos.map((td) => ({ ...td, agents: agentsByUpdate(td.agents) })) })),
    todos: tree.todos.map((td) => ({ ...td, agents: agentsByUpdate(td.agents) })),
    loose: tree.loose.map((g) => ({ ...g, agents: agentsByUpdate(g.agents) })),
  });

  return { latestOf, byUpdated, latestFirst, spacesByUpdate, projectsByUpdate, machineTreeByUpdate, repoMachinesByUpdate, todoTreeByUpdate };
}

/** The default clock's helpers, for callers (and tests) that never hold the order still. */
export const { latestOf, byUpdated, projectsByUpdate, machineTreeByUpdate, repoMachinesByUpdate, todoTreeByUpdate, spacesByUpdate } = activityOrder();

const EMPTY_RANK_MAP: ReadonlyMap<string, number> = new Map();

/**
 * Activity-order helper hook for Agents lists:
 * - When stabilized time sorting is off (default) or `active` is false, behaves identically to `activityOrder(useActivityDates(...))`.
 * - When active (recent-activity sort mode) with a stabilized mode (`minute` / `hour` / `day`), applies the shared
 *   time-bucket, intra-bucket stability, bucket-matched debounce, and hover/focus hold across sessions and container groups.
 */
export function useStabilizedActivityOrder(sessions: readonly Session[], frozen: boolean, active: boolean) {
  const timeSort = useSidebarTimeSort();
  const mode: SidebarTimeSortMode = active ? timeSort : "off";
  const stabilize = mode !== "off";
  const fallbackDates = useActivityDates(sessions, frozen);
  const snapshot = useStabilizedTimeSnapshot(sessions, keyOf, sortDate, {
    mode,
    frozen,
  });

  const groupStateRef = useRef<{
    key: string;
    prevOrder: ReadonlyMap<string, number>;
    nextOrder: Map<string, number>;
  }>({
    key: "off",
    prevOrder: EMPTY_RANK_MAP,
    nextOrder: new Map(),
  });

  if (!stabilize) {
    if (groupStateRef.current.key !== "off") {
      groupStateRef.current = { key: "off", prevOrder: EMPTY_RANK_MAP, nextOrder: new Map() };
    }
  } else if (groupStateRef.current.key !== snapshot.snapshotKey) {
    const prevOrder = groupStateRef.current.nextOrder.size > 0
      ? new Map(groupStateRef.current.nextOrder)
      : EMPTY_RANK_MAP;
    groupStateRef.current = {
      key: snapshot.snapshotKey,
      prevOrder,
      nextOrder: new Map(),
    };
  }

  const order = useMemo(() => {
    if (!stabilize || !snapshot.bucket) return activityOrder(fallbackDates);
    const groupState = groupStateRef.current;
    const dateOf: ActivityDate = (s) => {
      const ms = snapshot.timeMsOf(s);
      return ms > 0 ? new Date(ms).toISOString() : "";
    };
    return activityOrder(dateOf, {
      bucket: snapshot.bucket,
      sessionOrder: snapshot.prevOrder,
      groupOrder: groupState.prevOrder,
      onGroupOrder: (keys) => {
        keys.forEach((k, idx) => groupState.nextOrder.set(k, idx));
      },
    });
  }, [stabilize, fallbackDates, snapshot]);

  useLayoutEffect(() => {
    if (!stabilize) return;
    const sortedIds = [...sessions].sort(order.byUpdated).map(keyOf);
    snapshot.noteOrder(sortedIds);
  }, [stabilize, sessions, order, snapshot]);

  return order;
}
