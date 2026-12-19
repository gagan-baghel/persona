// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { todoID } from "../../lib/ids-wire";
import type { TodoBoardDue } from "../../lib/todo-board-wire";
import type { Todo } from "../../lib/todos";
import { consumeBoardDue, DUE_BOUNDARY_GRACE_MS, DUE_BOUNDARY_RETRY_MS, DUE_BOUNDARY_STEP_MS, DUE_BOUNDARY_TRIES, useDueBoundary } from "./due-groups";

const todo = (id: string, title = id): Todo => ({ id, title, created_at: "2026-12-01T09:00:00Z", updated_at: "2026-12-01T09:00:00Z" });
const ids = (...raw: string[]) => raw.map(todoID);

// The hub's order inside each bucket is deliberately not the rows' order, so a client that sorted would be caught.
const due: TodoBoardDue = {
  groups: [
    { key: "overdue", total_count: 2, visible_count: 2, todo_ids: ids("b", "a") },
    { key: "due_today", total_count: 1, visible_count: 1, todo_ids: ids("c") },
    { key: "later", total_count: 3, visible_count: 3, todo_ids: ids("e", "d", "f") },
  ],
  next_boundary: "2026-12-06T00:00:00+08:00",
  zone: "Asia/Shanghai",
};
const rows = ["a", "b", "c", "d", "e", "f"].map((id) => todo(id, `Title ${id}`));
const byId = new Map(rows.map((td) => [td.id, td]));

describe("consumeBoardDue (#19376)", () => {
  it("draws the hub's buckets in the hub's order with the hub's counts", () => {
    const sections = consumeBoardDue(due, byId);
    expect(sections.map((s) => s.key)).toEqual(["overdue", "due_today", "later"]);
    expect(sections.map((s) => s.todos.map((td) => td.id))).toEqual([["b", "a"], ["c"], ["e", "d", "f"]]);
    expect(sections.map((s) => s.count)).toEqual([2, 1, 3]);
  });

  it("keeps the hub's count while nothing narrows the list, even for a row not loaded yet", () => {
    const sections = consumeBoardDue(due, new Map(rows.filter((td) => td.id !== "f").map((td) => [td.id, td])));
    expect(sections[2].todos.map((td) => td.id)).toEqual(["e", "d"]);
    expect(sections[2].count).toBe(3);
  });

  it("counts the rows a search or a filter leaves, in the hub's order", () => {
    const sections = consumeBoardDue(due, byId, (td) => td.id !== "b" && td.id !== "d");
    expect(sections.map((s) => s.todos.map((td) => td.id))).toEqual([["a"], ["c"], ["e", "f"]]);
    expect(sections.map((s) => s.count)).toEqual([1, 1, 2]);
  });

  it("leaves out a bucket this app does not know", () => {
    const newer = { ...due, groups: [...due.groups, { key: "someday_soon", total_count: 1, visible_count: 1, todo_ids: ids("a") }] } as unknown as TodoBoardDue;
    expect(consumeBoardDue(newer, byId).map((s) => s.key)).toEqual(["overdue", "due_today", "later"]);
  });
});

let host: HTMLDivElement;
let root: Root;

function Probe({ boundary, refresh }: { boundary?: string; refresh: () => void }) {
  useDueBoundary(boundary, refresh);
  return null;
}

describe("useDueBoundary (#19376)", () => {
  const start = Date.parse("2026-12-05T23:59:00+08:00");
  beforeEach(() => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    vi.useFakeTimers();
    vi.setSystemTime(start);
    host = document.createElement("div");
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    vi.useRealTimers();
  });

  it("reads the list again just after the hub's boundary, not before", () => {
    const refresh = vi.fn();
    act(() => root.render(<Probe boundary={due.next_boundary} refresh={refresh} />));
    act(() => vi.advanceTimersByTime(60_000));
    expect(refresh).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(DUE_BOUNDARY_GRACE_MS));
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it("tries a past boundary again a few times while the hub still names it, then stops", () => {
    const refresh = vi.fn();
    act(() => root.render(<Probe boundary="2026-12-05T23:00:00+08:00" refresh={refresh} />));
    act(() => vi.advanceTimersByTime(DUE_BOUNDARY_RETRY_MS * (DUE_BOUNDARY_TRIES + 2)));
    expect(refresh).toHaveBeenCalledTimes(DUE_BOUNDARY_TRIES);
  });

  it("waits for a boundary days away in steps, and reads only once it has come", () => {
    const refresh = vi.fn();
    const at = new Date(start + 3 * 24 * 3_600_000).toISOString();
    act(() => root.render(<Probe boundary={at} refresh={refresh} />));
    act(() => vi.advanceTimersByTime(DUE_BOUNDARY_STEP_MS * 11));
    expect(refresh).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(DUE_BOUNDARY_STEP_MS + DUE_BOUNDARY_GRACE_MS));
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it("drops the timer when the board names a new boundary or none", () => {
    const refresh = vi.fn();
    act(() => root.render(<Probe boundary={due.next_boundary} refresh={refresh} />));
    act(() => root.render(<Probe boundary={undefined} refresh={refresh} />));
    act(() => vi.advanceTimersByTime(24 * 3_600_000));
    expect(refresh).not.toHaveBeenCalled();
  });
});
