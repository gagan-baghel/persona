// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ensureTodo, getState, reset } from "./store";

describe("ensureTodo", () => {
  let listReads = 0;
  let rowReads: string[] = [];
  const notFound = () => new Response(JSON.stringify({ error: "not found", code: "todo_not_found" }), { status: 404, headers: { "Content-Type": "application/json" } });
  let rowAnswer: (id: string) => Response = notFound;

  const settle = async () => {
    await vi.dynamicImportSettled(); // the row read loads with the first row the list leaves out
    await new Promise((resolve) => setTimeout(resolve, 0));
  };

  beforeEach(() => {
    reset();
    listReads = 0;
    rowReads = [];
    rowAnswer = notFound;
    vi.stubGlobal("localStorage", { getItem: () => "mock-token", setItem: () => {}, removeItem: () => {} });
    vi.stubGlobal("fetch", vi.fn(async (url: string) => {
      const path = new URL(url, "http://hub.example").pathname;
      if (path === "/api/v1/todos") {
        listReads++;
        return new Response(JSON.stringify({ todos: [], todo_write_seq: 5 }), {
          status: 200,
          headers: { "Content-Type": "application/json", "X-Persona-Todo-Write-Seq": "5" },
        });
      }
      if (path.startsWith("/api/v1/todos/")) {
        const id = decodeURIComponent(path.slice("/api/v1/todos/".length));
        rowReads.push(id);
        return rowAnswer(id);
      }
      return new Response(JSON.stringify({}), { status: 200, headers: { "Content-Type": "application/json" } });
    }));
  });

  afterEach(async () => {
    await settle(); // a row read a test started finishes inside it
    reset();
    vi.unstubAllGlobals();
  });

  it("coalesces concurrent unknown ids into one forced full read and records the confirmation", async () => {
    await Promise.all([ensureTodo("todo_missing_a", 5), ensureTodo("todo_missing_b", 5)]);
    expect(listReads).toBe(1);
    expect(getState().todoWriteSeq).toBe(5);
    expect(getState().todoRefetchDone.todo_missing_a).toBeTypeOf("number");
    expect(getState().todoRefetchDone.todo_missing_b).toBeTypeOf("number");
    expect(getState().todoRefreshing).toBe(false);
  });

  it("forces the list read only; the hand-off cards read a missing row themselves (lib/todo-lookup.ts)", async () => {
    await ensureTodo("todo_missing_a", 5);
    await settle();
    expect(listReads).toBe(1);
    expect(rowReads).toEqual([]);
  });
});
