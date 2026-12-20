import { describe, expect, it } from "vitest";
import type { Todo } from "../../lib/todos";
import { conversationTasks } from "./ConversationTasksPanel";

function task(id: string, fields: Partial<Todo>): Todo {
  return { id, title: id, created_at: "", updated_at: "", ...fields };
}

describe("conversation tasks", () => {
  it("includes tasks dispatched by the main chat and tasks supervised by it, once each", () => {
    const supervised: NonNullable<Todo["supervision"]> = { supervisor: "main", done_when: [], round: 0, reviews: [] };
    const todos = [
      task("dispatched", { origin: "main", supervision: { ...supervised, supervisor: "background" } }),
      task("supervised", { origin: "other", supervision: supervised }),
      task("both", { origin: "main", supervision: supervised }),
      task("unrelated", { origin: "other" }),
      task("other-manager", { origin: "main", manager: "another" }),
    ];
    expect(conversationTasks(todos, "main", "home", "home").map((todo) => todo.id))
      .toEqual(["dispatched", "supervised", "both"]);
  });

  it("homes an expired todo_ask_ question in its asking conversation only (#1617)", () => {
    const asked = task("todo_ask_ix1", { ask: { verdict: "Q", asked_at: "", ask_conversation: "c-asker" } });
    const todos = [asked, task("todo_ask_ix2", { ask: { verdict: "Q2", asked_at: "", ask_conversation: "c-other" } })];
    expect(conversationTasks(todos, "c-asker", "home", "home").map((todo) => todo.id)).toEqual(["todo_ask_ix1"]);
    expect(conversationTasks(todos, "c-other", "home", "home").map((todo) => todo.id)).toEqual(["todo_ask_ix2"]);
  });
});
