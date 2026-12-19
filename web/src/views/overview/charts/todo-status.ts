// The Persona section's Todo status donut (PR-D1): only the server-owned board projection's counts
// (lib/todo-board-wire TodoBoardCounts from GET /todos). No frontend
// grouping or scoring: the seven open status buckets are drawn as slices in the server's own key order, the hole
// carries open_total, and the closed counts (done / cancelled) go in the detail line so every server count is visible.
import { t } from "../../../i18n";
import type { UIItem } from "../../../lib/extension-ui";
import { stateName } from "../../../lib/state-labels";
import type { TodoBoardCounts, TodoBoardSectionKey } from "../../../lib/todo-board-wire";

/** The open board buckets, in the projection's display order (TODO_BOARD_SECTION_KEYS minus done/cancelled). The
 *  needs-you bucket is the needs-you state and takes its one name from lib/state-labels.ts (#3415, #23247); the other
 *  buckets have no shared state name and keep their own words. */
const OPEN_SECTIONS: readonly { key: TodoBoardSectionKey; label: () => string }[] = [
  { key: "needs_you", label: () => stateName("needs_you") },
  { key: "in_progress", label: () => t("overview-morning.todo_status_in_progress") },
  { key: "pending_review", label: () => t("overview-morning.todo_status_pending_review") },
  { key: "waiting", label: () => t("overview-morning.todo_status_waiting") },
  { key: "can_wait", label: () => t("overview-morning.todo_status_can_wait") },
  { key: "todo", label: () => t("overview-morning.todo_status_todo") },
  { key: "someday", label: () => t("overview-morning.todo_status_someday") },
];

/** The donut spec, or null when there is no projection yet or no open to-do (the chart engine caps slices at eight). */
export function todoStatusChart(counts: TodoBoardCounts | null | undefined): UIItem | null {
  if (!counts) return null;
  const points = OPEN_SECTIONS.map((section) => ({
    label: section.label(),
    value: Math.max(0, counts[section.key] ?? 0),
  })).filter((p) => p.value > 0);
  if (points.length === 0) return null;
  const openTotal = counts.open_total ?? points.reduce((sum, p) => sum + p.value, 0);
  return {
    type: "chart",
    kind: "donut",
    title: t("overview-morning.todo_chart_title"),
    center: String(openTotal),
    detail: t("overview-morning.todo_chart_detail", { done: counts.done ?? 0, cancelled: counts.cancelled ?? 0 }),
    series: [{ points }],
  };
}
