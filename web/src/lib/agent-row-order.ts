// Which order the Agents list's rows take (#18750): By status keeps its own, the stable structural order; every other
// grouping the sort chosen in Settings › Agents. One rule for the sidebar's complete list (views/shell/navigation/Sidebar.tsx) and for
// Forward to's Agents while the sidebar has drawn none (lib/forward-targets.ts, #28723).
import type { AgentSort } from "./agents-display";
import type { Session } from "./types";

export type RowOrder = (a: Session, b: Session) => number;

/** The order for `grouping` under `sort`, of those given: `smart` is the browser's own order, built only when it is on. */
export function agentRowOrder(sort: AgentSort, grouping: string, o: { structural: RowOrder; updated: RowOrder; priority: RowOrder; smart?: RowOrder }): RowOrder {
  if (grouping === "state") return o.structural;
  if (sort === "updated") return o.updated;
  if (sort === "smart" && o.smart) return o.smart;
  if (sort === "priority") return o.priority;
  return o.structural;
}
