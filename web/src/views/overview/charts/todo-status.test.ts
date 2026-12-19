import { describe, expect, it } from "vitest";
import { t } from "../../../i18n";
import { stateName } from "../../../lib/state-labels";
import type { TodoBoardCounts } from "../../../lib/todo-board-wire";
import { todoStatusChart } from "./todo-status";

const counts: TodoBoardCounts = {
  needs_you: 3,
  can_wait: 5,
  in_progress: 2,
  pending_review: 1,
  waiting: 4,
  todo: 7,
  someday: 9,
  done: 42,
  cancelled: 2,
  open_total: 31,
};

describe("todoStatusChart", () => {
  it("builds a donut from the seven open server buckets with the open total in the hole", () => {
    const item = todoStatusChart(counts);
    expect(item).not.toBeNull();
    expect(item!.type).toBe("chart");
    expect(item!.kind).toBe("donut");
    expect(item!.title).toBe(t("overview-morning.todo_chart_title"));
    expect(item!.center).toBe("31");
    const pts = item!.series![0]!.points;
    expect(pts).toHaveLength(7);
    expect(pts.map((p) => p.value)).toEqual([3, 2, 1, 4, 5, 7, 9]);
    expect(pts.map((p) => p.label)).toEqual([
      // the needs-you state's one name (lib/state-labels.ts), not a word of the chart's own
      stateName("needs_you"),
      t("overview-morning.todo_status_in_progress"),
      t("overview-morning.todo_status_pending_review"),
      t("overview-morning.todo_status_waiting"),
      t("overview-morning.todo_status_can_wait"),
      t("overview-morning.todo_status_todo"),
      t("overview-morning.todo_status_someday"),
    ]);
    expect(item!.detail).toBe(t("overview-morning.todo_chart_detail", { done: 42, cancelled: 2 }));
  });

  it("drops zero buckets and falls back to the summed open total", () => {
    const allClosed: TodoBoardCounts = { ...counts, needs_you: 0, can_wait: 0, in_progress: 0, pending_review: 0, waiting: 0, todo: 0, someday: 0, open_total: 0 };
    expect(todoStatusChart(allClosed)).toBeNull();
    const onlyTodo: TodoBoardCounts = { ...allClosed, todo: 6, open_total: 6 };
    const partial = todoStatusChart(onlyTodo);
    expect(partial!.series![0]!.points).toHaveLength(1);
    expect(partial!.center).toBe("6");
  });

  it("returns null without a projection", () => {
    expect(todoStatusChart(null)).toBeNull();
    expect(todoStatusChart(undefined)).toBeNull();
  });
});
