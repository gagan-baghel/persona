// The Agents list's quick filters (iOS AgentFilter / QuickFilterBar): "All" / "Needs you" / "Unread" / "Working", stacked on any
// grouping. Under a filter the agents it showed when it was chosen stay (`kept`): one opened from "Unread" is seen now but
// keeps its place, so the next one is still right below it.
import { t } from "../i18n";
import { sessionHost, sessionSource, type AgentMutes } from "./agent-groups";
import { isSelectiveOnlyUnread } from "./agents-display";
import { activityOf, backgroundWaiting, stateOf } from "./format";
import { agentKey, isSpacePinned, type AgentPins } from "./pins";
import { isMuted } from "./session-actions";
import { unseen } from "./seen-outbox";
import type { AgentState, Session } from "./types";
import { timeMs } from "./times";
import { stateName } from "./state-labels";

export type AgentFilter = "all" | "needs" | "unread" | "working" | "bg_waiting" | "feishu" | "terminal";

export const AGENT_FILTERS: { key: AgentFilter; label: string; state?: AgentState }[] = [
  { key: "all", label: t("lib-agent-filter.all") },
  { key: "needs", label: stateName("needs_you"), state: "needs_you" },
  { key: "unread", label: stateName("unread"), state: "unread" },
  { key: "working", label: stateName("working"), state: "working" },
  // working only on background commands that wait (#6045): its own chip, out of "Working"
  { key: "bg_waiting", label: stateName("bg_waiting"), state: "working" },
  // where the agent was opened (#2526): a botmux session (its Feishu group) or a terminal engine's pane
  { key: "feishu", label: t("lib-agent-filter.feishu") },
  { key: "terminal", label: t("lib-agent-filter.terminal") },
];

export function agentFilter(value: string | null): AgentFilter {
  return AGENT_FILTERS.find((f) => f.key === value)?.key ?? "all";
}

export const isBotmux = (s: Session) => sessionHost(s) === "botmux";

/** Provenance only. The handoff picker must ignore list visibility overrides. */
export const isAgentOrigin = (s: Pick<Session, "agent_introduced" | "is_subagent">): boolean => s.agent_introduced === true || s.is_subagent === true;

/** Canonical snapshots may have an explicit show decision even for an introduced row; selective-only mode fails open when absent. */
export const quietUnread = (s: Session): boolean => s.background_unread ?? (isSelectiveOnlyUnread() ? false : isAgentOrigin(s));

/** Historical list name used by both paged views for held rows and locate. */
export const isAgentIntroduced = quietUnread;

/** The sessions the list shows: all of them, or all but botmux's while it is hidden. */
export function withoutBotmux(sessions: Session[], hidden: boolean): Session[] {
  return hidden ? sessions.filter((s) => !isBotmux(s)) : sessions;
}

export function filterState(f: AgentFilter): AgentState | undefined {
  return AGENT_FILTERS.find((x) => x.key === f)?.state;
}

/** A muted agent that is working or finished unread is not counted or listed under "Unread" / "Working" (it sits under "Muted");
 * one that needs you still is, the same as the list's order. */
export function matchesFilter(s: Session, f: AgentFilter, mutes: AgentMutes, hideAgentIntroducedUnread = false): boolean {
  if (f === "terminal") return sessionSource(s) === "terminal" && activityOf(s) !== "offline";
  if (f === "feishu") return sessionSource(s) === "feishu";
  const state = filterState(f);
  if (!state) return true;
  if (state === "working" && backgroundWaiting(s) !== (f === "bg_waiting")) return false;
  if (f === "needs" && s.view) return s.view.counted === true;
  if (f === "unread" && hideAgentIntroducedUnread && quietUnread(s)) return false;
  return activityOf(s) === state && (state === "needs_you" || !isMuted(s, mutes));
}

export type FilterCounts = Record<Exclude<AgentFilter, "all">, number> & { agent_introduced_unread?: number };

function muteLookup(m: AgentMutes) {
  const sess = m.sessions.length ? new Set(m.sessions) : null, spaces = m.spaces.length ? new Set(m.spaces) : null, allowed = m.allowed?.length ? new Set(m.allowed) : null;
  if (!sess && !spaces) return () => false;
  return (s: Session): boolean => {
    const k = `${s.machine_id}/${s.session_id}`;
    return sess?.has(k) ? true : allowed?.has(k) ? false : Boolean(s.space_name && spaces?.has(`${s.machine_id}/${s.space_name}`));
  };
}

export function filterCounts(sessions: readonly Session[], mutes: AgentMutes, hideAgentIntroducedUnread = false): FilterCounts {
  const out: FilterCounts = { needs: 0, unread: 0, working: 0, bg_waiting: 0, feishu: 0, terminal: 0, agent_introduced_unread: 0 };
  const mutedOf = muteLookup(mutes);
  for (const s of sessions) {
    const act = activityOf(s), src = sessionSource(s);
    if (src === "feishu") out.feishu++; else if (src === "terminal" && act !== "offline") out.terminal++;
    if (s.view ? s.view.counted === true : act === "needs_you") out.needs++;
    if (act === "unread" && !mutedOf(s)) {
      const ai = quietUnread(s);
      if (ai) out.agent_introduced_unread!++;
      if (!hideAgentIntroducedUnread || !ai) out.unread++;
    } else if (act === "working" && !mutedOf(s)) out[backgroundWaiting(s) ? "bg_waiting" : "working"]++;
  }
  return out;
}

export const agentIntroducedUnreadCount = (sessions: readonly Session[], mutes: AgentMutes): number => filterCounts(sessions, mutes).agent_introduced_unread ?? 0;

/** "All", and the states that have agents right now; the chosen one stays while it empties, so it can be left. */
export function shownFilters(selection: AgentFilter, counts: FilterCounts): AgentFilter[] {
  // In a tab is no longer offered (the owner, 2026-12-02): nearly every Agent runs in a terminal tab, so it hardly
  // narrows the list; one chosen before stays on the bar while chosen, to switch back from
  return AGENT_FILTERS.map((f) => f.key).filter((k) => k === "all" || (k === selection && k !== "feishu") || (k !== "terminal" && (counts[k] > 0 || (k === "unread" && (counts.agent_introduced_unread ?? 0) > 0))));
}

/** The tab filter tracks current membership. Other filters can also retain rows shown earlier in the visit. */
export function applyFilter(sessions: Session[], f: AgentFilter, mutes: AgentMutes, kept: ReadonlySet<string>, hideAgentIntroducedUnread = false): Session[] {
  if (f === "all") return sessions;
  return sessions.filter((s) => matchesFilter(s, f, mutes, hideAgentIntroducedUnread) || (f !== "terminal" && kept.has(agentKey(s))));
}

/** What a filter matches now, by key (what `kept` starts from when it is chosen). */
export function matchingKeys(sessions: Session[], f: AgentFilter, mutes: AgentMutes, hideAgentIntroducedUnread = false): Set<string> {
  const keys = new Set<string>();
  if (f === "all") return keys;
  const mutedOf = muteLookup(mutes), st = filterState(f);
  for (const s of sessions) {
    const ok = f === "terminal" ? sessionSource(s) === "terminal" && activityOf(s) !== "offline" : f === "feishu" ? sessionSource(s) === "feishu" : f === "bg_waiting" ? backgroundWaiting(s) && !mutedOf(s) : f === "working" ? activityOf(s) === "working" && !backgroundWaiting(s) && !mutedOf(s) : f === "needs" && s.view ? s.view.counted === true : !(f === "unread" && hideAgentIntroducedUnread && quietUnread(s)) && activityOf(s) === st && (st === "needs_you" || !mutedOf(s));
    if (ok) keys.add(agentKey(s));
  }
  return keys;
}

/** Takes in newly matching keys while the filter stays chosen (#12585, iOS onChange(of: matching)); same set when unchanged. */
export function extendKept(kept: ReadonlySet<string>, matching: ReadonlySet<string>): ReadonlySet<string> {
  let next: Set<string> | undefined;
  for (const key of matching) {
    if (!kept.has(key)) (next ??= new Set(kept)).add(key);
  }
  return next ?? kept;
}

/** Drops cleared keys from `kept` (Clear seen under a quick filter); same set when none were kept. */
export function removeKept(kept: ReadonlySet<string>, keys: Iterable<string>): ReadonlySet<string> {
  let next: Set<string> | undefined;
  for (const key of keys) {
    if (kept.has(key)) (next ??= new Set(kept)).delete(key);
  }
  return next ?? kept;
}

/** The finished ones nobody has seen among these, Unread or Just finished (what "Mark all as seen" marks). */
export function unreadOf(sessions: Session[]): Session[] {
  return sessions.filter(unseen);
}

// ── the spaces' order (iOS ChatsView) ──

export interface SpaceLike {
  key: string;
  machineId: string;
  name: string;
  sessions: Session[];
}

const when = (s: Session) => (stateOf(s) === "working" ? s.state_since || s.updated_at : s.updated_at) ?? "";

/** The latest of its agents' times: a working agent's every line does not move the space. */
export function spaceDate(sp: SpaceLike): string {
  return sp.sessions.reduce((m, s) => (timeMs(when(s)) > timeMs(m) ? when(s) : m), "");
}

export function isSpaceMuted(sp: SpaceLike, mutes: AgentMutes): boolean {
  return mutes.spaces.includes(`${sp.machineId}/${sp.name}`);
}

export interface SpaceArrangement<T extends SpaceLike> { active: T[]; idle: T[] }

/** Which spaces lead and which fold into "Idle spaces". Pinned spaces (not muted) lead; then the busy ones, the muted
 * busy ones after them, each in the order given (herdr's); quiet ones fold. Under a quick filter every space it leaves
 * is listed in that same stable order and none folds. Without stored membership, `busy` derives the current layout.
 * With `retainedActive`, membership or `busy` keeps a space above Idle; the caller limits `busy` to attention so an
 * ordinary working transition does not move an Idle workspace (#11801). */
export function arrangeSpaces<T extends SpaceLike>(spaces: T[], o: { pins: AgentPins; mutes: AgentMutes; filtered: boolean; busy: (sp: T) => boolean; retainedActive?: ReadonlySet<string> }): SpaceArrangement<T> {
  const lead = (sp: T) => isSpacePinned(sp.machineId, sp.name, o.pins) && !isSpaceMuted(sp, o.mutes);
  const pinned = spaces.filter(lead);
  const rest = spaces.filter((sp) => !lead(sp));
  if (o.filtered) {
    return { active: [...pinned, ...rest], idle: [] };
  }
  const busyNow = (sp: T) => o.busy(sp) || o.retainedActive?.has(sp.key) === true;
  const busy = rest.filter(busyNow);
  return {
    active: [...pinned, ...busy.filter((sp) => !isSpaceMuted(sp, o.mutes)), ...busy.filter((sp) => isSpaceMuted(sp, o.mutes))],
    idle: rest.filter((sp) => !busyNow(sp)),
  };
}
