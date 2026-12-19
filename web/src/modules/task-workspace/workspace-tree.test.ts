import { expect, it } from "vitest";
import { todoID } from "../../lib/ids-wire";
import { buildDirectionSections, focusDirectionSections, type WorkspaceSidebarTask } from "./workspace-tree";
import type { TodoBoardProjection } from "../../lib/todo-board-wire";

it("orders open work by active status, pin order and recency without changing the default tree", () => {
  const ids = ["history", "ended", "older", "newer", "pin2", "pin1", "empty", ""];
  const board = {
    direction_groups: ids.map((id) => ({
      direction_id: id, label: id, todo_ids: [id || "loose"],
      counts: { done: id === "history" ? 500 : 0, needs_you: 0 },
    })),
  } as unknown as TodoBoardProjection;
  const openTaskById = new Map<string, WorkspaceSidebarTask>();
  for (const [id, bucket] of [
    ["ended", "in_progress"], ["older", "todo"], ["newer", "waiting"],
    ["pin2", "pending_review"], ["pin1", "todo"], ["loose", "todo"],
  ] as const) {
    openTaskById.set(id, {
      id, bucket, entry: { todo_id: todoID(id) }, title: id, isClosed: false, waitReason: "",
      repos: [], hasPendingDecision: false, updatedAt: id === "newer" ? "2026-12-02" : "2026-12-01",
    });
  }
  const input = { board, openTaskById, directionLabelById: new Map(), uncategorizedLabel: "Loose", normalizedQuery: "", activeDirectionId: "" };
  const endedIds = new Set(["empty", "ended"]);
  const sections = buildDirectionSections({ ...input, endedIds });
  const groups = focusDirectionSections(sections, openTaskById, endedIds, ["ended", "pin1", "pin2", "history"]);
  expect(groups.active.map((s) => s.id)).toEqual(["pin1", "pin2", "newer", "older", "ended"]);
  expect(groups.loose?.label).toBe("Loose");
  expect(groups.history.map((s) => s.id)).toEqual(["history", "empty"]);
  expect(buildDirectionSections(input).map((s) => s.label)).toEqual(["Loose", ...ids.slice(0, 6)]);
});
