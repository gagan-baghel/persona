// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ensureTodo, getState, reset } from "./store";
import { lookUpTodo } from "./todo-lookup";

describe("lookUpTodo", () => {
  let rowReads: string[] = [];
  // a to-do closed long after it was made: past the list's closed window, still on the hub
  const closedLong = { id: "todo_closed_long", title: "Closed long after it was made", done_at: "2026-12-15T10:00:00Z", done_by: "review", created_at: "2026-11-01T10:00:00Z", agents: [] };
  const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  const notFound = () => json({ error: "not found", code: "todo_not_found" }, 404);
  let rowAnswer: (id: string) => Response | Promise<Response> = notFound;
  const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

  beforeEach(() => {
    reset();
    rowReads = [];
    rowAnswer = notFound;
    vi.stubGlobal("localStorage", { getItem: () => "mock-token", setItem: () => {}, removeItem: () => {} });
    vi.stubGlobal("fetch", vi.fn(async (url: string) => {
      const path = new URL(url, "http://hub.example").pathname;
      if (path.startsWith("/api/v1/todos/")) {
        const id = decodeURIComponent(path.slice("/api/v1/todos/".length));
        rowReads.push(id);
        return rowAnswer(id);
      }
      // the bounded list, caught up, without the rows these tests ask about
      if (path === "/api/v1/todos") return new Response(JSON.stringify({ todos: [], todo_write_seq: 5 }), { status: 200, headers: { "Content-Type": "application/json", "X-Persona-Todo-Write-Seq": "5" } });
      return json({});
    }));
  });

  afterEach(async () => {
    await settle();
    reset();
    vi.unstubAllGlobals();
  });

  it("a 404 records the task gone, and a settled id is not asked again", async () => {
    lookUpTodo("todo_missing_a");
    lookUpTodo("todo_missing_a"); // one read while one is out
    await settle();
    expect(rowReads).toEqual(["todo_missing_a"]);
    expect(getState().todoGone.todo_missing_a).toBe(true);
    lookUpTodo("todo_missing_a");
    await settle();
    expect(rowReads).toEqual(["todo_missing_a"]);
  });

  it("brings in a closed row the list's closed window left out, and keeps it across the next list read", async () => {
    rowAnswer = () => json({ todo: closedLong });
    lookUpTodo(closedLong.id);
    await settle();
    expect(getState().todoGone[closedLong.id]).toBeUndefined();
    expect(getState().todos.find((x) => x.id === closedLong.id)?.title).toBe(closedLong.title);
    expect(getState().olderClosedTodos.map((x) => x.id)).toContain(closedLong.id);
    await ensureTodo("todo_missing_b", 5); // another full list read, which again has no closed rows
    await settle();
    expect(getState().todos.some((x) => x.id === closedLong.id)).toBe(true);
  });

  it("a failed read says nothing and is asked again on the next call", async () => {
    rowAnswer = () => json({ error: "unavailable" }, 503);
    lookUpTodo("todo_missing_a");
    await settle();
    expect(getState().todoGone.todo_missing_a).toBeUndefined();
    lookUpTodo("todo_missing_a");
    await settle();
    expect(rowReads).toEqual(["todo_missing_a", "todo_missing_a"]);
  });
});
