import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getState, reset, updateTodoCache } from "../../lib/store";
import { closedHistoryError, loadOlderClosed } from "./closed-history";

const api = vi.hoisted(() => vi.fn<(path: string, init?: RequestInit) => Promise<unknown>>());
vi.mock("../../lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/api")>()),
  api,
}));

beforeEach(() => {
  reset();
  api.mockReset();
});

afterEach(() => reset());

describe("closed to-do history", () => {
  it("keeps each manager's error until that manager's page succeeds", async () => {
    updateTodoCache(() => ({ closedCursors: {
      a: { has_more: true, next_cursor: "a-1" },
      b: { has_more: true, next_cursor: "b-1" },
    } }));
    api.mockRejectedValueOnce(new Error("First manager unavailable"));
    api.mockRejectedValueOnce(new Error("Second manager unavailable"));
    api.mockResolvedValueOnce({ todos: [], has_more: false });

    await loadOlderClosed();
    expect(closedHistoryError(getState(), "a")).toBe("First manager unavailable");
    expect(closedHistoryError(getState(), "b")).toBe("Second manager unavailable");

    await loadOlderClosed("b");
    expect(closedHistoryError(getState(), "a")).toBe("First manager unavailable");
    expect(closedHistoryError(getState(), "b")).toBeNull();
    expect(api.mock.calls.map(([, init]) => new Headers(init?.headers).get("X-Persona-Manager"))).toEqual(["a", "b", "b"]);
  });

  it("associates a failure with the cursor reached after skipping an empty page", async () => {
    updateTodoCache(() => ({ closedCursors: { a: { has_more: true, next_cursor: "a-1" } } }));
    api.mockResolvedValueOnce({ todos: [], has_more: true, next_cursor: "a-2" });
    api.mockRejectedValueOnce(new Error("Page unavailable"));

    await loadOlderClosed("a");

    expect(getState().closedCursors.a).toEqual({ has_more: true, next_cursor: "a-2" });
    expect(closedHistoryError(getState(), "a")).toBe("Page unavailable");
  });
});
