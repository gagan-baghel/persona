// The Agents list's filters (#6589): the Filter menu's choices and the words ⌘K put on the list with "Filter Agents
// list". The list has no search field of its own any more, so the palette sets its query here, and the title row's
// Filter button and the chips above the list read the same choices. Kept for this page's life, not stored.
import { useSyncExternalStore } from "react";
import type { AgentDimensionFilters } from "./agent-chatlist-filter";

// Nothing filtered, and whether anything is: here rather than with the filters' rules (lib/agent-chatlist-filter.ts),
// which load with the first filter or the Filter's menu, since the list is never filtered at first paint.
export const DEFAULT_DIMENSION_FILTERS: AgentDimensionFilters = {
  query: "",
  scope: "all",
  harnesses: [],
  projects: [],
  models: [],
  machines: [],
  pinnedOnly: false,
  searchAsCode: false,
};

/** Whether any dimension filter, search query, scope, or Search-as-Code mode is currently active. */
export function hasActiveDimensionFilters(f: AgentDimensionFilters): boolean {
  return Boolean(
    f.query.trim() ||
      f.scope !== "all" ||
      f.harnesses.length > 0 ||
      f.projects.length > 0 ||
      f.models.length > 0 ||
      f.machines.length > 0 ||
      f.pinnedOnly ||
      f.since ||
      f.searchAsCode ||
      f.customPlanCode?.trim(),
  );
}

let filters: AgentDimensionFilters = DEFAULT_DIMENSION_FILTERS;
const subscribers = new Set<() => void>();

const subscribe = (f: () => void) => {
  subscribers.add(f);
  return () => void subscribers.delete(f);
};
export const getAgentListFilters = () => filters;

export function setAgentListFilters(next: AgentDimensionFilters) {
  if (next === filters) return;
  filters = next;
  subscribers.forEach((f) => f());
}

/** ⌘K's "Filter Agents list": what was typed narrows the list, its operators as the field took them. */
export function filterAgentList(query: string) {
  setAgentListFilters({ ...filters, query: query.trim() });
}

/** Back to nothing filtered (a new login, a test). */
export function resetAgentListFilters() {
  setAgentListFilters(DEFAULT_DIMENSION_FILTERS);
}

export function useAgentListFilters(): AgentDimensionFilters {
  return useSyncExternalStore(subscribe, getAgentListFilters, getAgentListFilters);
}

/** What the hub's paged list can narrow by, as its filter parameters, for the Filter's choices: the words go to the hub as
 *  `q` and one computer as `machine_id`. Null when a choice has no such parameter (a model, a harness, a project, Pinned,
 *  a search scope, a time window, Search as Code, several computers: the hub counts and filters none of them by these
 *  names), so the complete list, which applies every one, answers instead. */
export function pagedFilterOf(f: AgentDimensionFilters): Partial<Record<"machine_id", string>> | null {
  if (f.harnesses.length || f.projects.length || f.models.length || f.machines.length > 1 || f.pinnedOnly || f.scope !== "all" || f.since || f.searchAsCode) return null;
  return f.machines.length ? { machine_id: f.machines[0]! } : {};
}
