import { describe, expect, it } from "vitest";
import { buildDispatchedTasksModel } from "./agent-task-view";
import type { Todo } from "./todos";
import type { Session } from "./types";

describe("buildDispatchedTasksModel", () => {
  it("keeps ordinary local working sessions whose title mentions a todo id out of dispatchedKeys", () => {
    const todos: Todo[] = [
      {
        id: "todo_ab12cd",
        title: "Real dispatched todo",
        created_at: "2026-12-04T06:00:00Z",
        updated_at: "2026-12-04T06:00:00Z",
        done_at: null,
        agents: [{ machine_id: "m1", session_id: "s_dispatched" }],
      } as Todo,
    ];
    const localWithTodoTitle = {
      machine_id: "m4",
      session_id: "s_local",
      title: "Look into todo_ab12cd regression",
      status: "working",
      state: "working",
      started_by_persona: false,
      assistant: false,
      todo: null,
      updated_at: "2026-12-04T06:30:00Z",
    } as unknown as Session;
    const dispatched = {
      machine_id: "m1",
      session_id: "s_dispatched",
      title: "Dispatched worker",
      status: "working",
      state: "working",
      started_by_persona: true,
      assistant: false,
      todo: { id: "todo_ab12cd", title: "Real dispatched todo" },
      updated_at: "2026-12-04T06:30:00Z",
    } as unknown as Session;

    const model = buildDispatchedTasksModel({ sessions: [localWithTodoTitle, dispatched], todos });
    expect(model.dispatchedKeys.has("m4/s_local")).toBe(false);
    expect(model.dispatchedKeys.has("m1/s_dispatched")).toBe(true);
    expect(model.localSessions.map((s) => s.session_id)).toEqual(["s_local"]);
    expect(model.localActiveCount).toBe(1);
    expect(model.activeBadgeCount).toBe(1);
  });
});
