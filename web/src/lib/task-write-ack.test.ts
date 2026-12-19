// Unit coverage for the tasks_write_ack_v2 scalar receipt parser and its fold onto the legacy Todo row
// (#34745, #34278, W2-S5a). The adapter is pure: malformed or foreign bodies must be rejected so callers keep
// treating them as the legacy rich reply rather than fabricating a row.
import { describe, expect, it } from "vitest";
import {
  normalizeTaskWriteReply,
  parseTaskWriteAck,
  parseTaskWriteAckReply,
  taskWriteAckToTodo,
} from "./task-write-ack";
import type { Todo } from "./todos";

const baseTodo: Todo = {
  id: "t1",
  title: "Old title",
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-02T00:00:00Z",
  done_at: "2026-01-03T00:00:00Z",
  reopened_at: "2026-01-04T00:00:00Z",
  seen_at: "2026-01-05T00:00:00Z",
  priority: "high",
  project: "old-project",
  due_at: "2026-02-01T00:00:00Z",
};

describe("parseTaskWriteAck", () => {
  it("parses the base scalar row and the four tasks_write_ack_v2 scalars", () => {
    const ack = parseTaskWriteAck({
      id: "t1",
      manager: "m1",
      title: "New title",
      notes: "notes",
      created_at: "2026-01-01T00:00:00Z",
      updated_at: "2026-01-02T00:00:00Z",
      done_at: "2026-01-03T00:00:00Z",
      cancelled_at: "2026-01-06T00:00:00Z",
      due_at: "2026-03-01T00:00:00Z",
      project: "proj-x",
      priority: "high",
      quiet: true,
    });
    expect(ack).not.toBeNull();
    expect(ack).toMatchObject({
      id: "t1",
      manager: "m1",
      title: "New title",
      notes: "notes",
      cancelled_at: "2026-01-06T00:00:00Z",
      due_at: "2026-03-01T00:00:00Z",
      project: "proj-x",
      priority: "high",
      quiet: true,
    });
  });

  it("accepts the v2 envelope with an explicit null still_running", () => {
    const reply = parseTaskWriteAckReply({ task: { id: "t1" }, still_running: null });
    expect(reply?.task.id).toBe("t1");
    expect(reply?.still_running).toBeNull();
  });

  it("rejects non-objects, arrays, missing/blank id, and a legacy rich reply", () => {
    expect(parseTaskWriteAck(null)).toBeNull();
    expect(parseTaskWriteAck("nope")).toBeNull();
    expect(parseTaskWriteAck([])).toBeNull();
    expect(parseTaskWriteAck({})).toBeNull();
    expect(parseTaskWriteAck({ id: "" })).toBeNull();
    expect(parseTaskWriteAck({ id: 42 })).toBeNull();
    // Legacy /todos PATCH body: { todo: {...}, ok, summary, counts }.
    expect(parseTaskWriteAck({ todo: { id: "t1" }, ok: true })).toBeNull();
    expect(parseTaskWriteAckReply({ todo: { id: "t1" } })).toBeNull();
  });

  it("ignores wrong-typed scalar fields instead of crashing", () => {
    const ack = parseTaskWriteAck({ id: "t1", title: 7, priority: false, quiet: "yes", project: 3 });
    expect(ack).toEqual({ id: "t1" });
  });
});

describe("taskWriteAckToTodo", () => {
  it("folds provided scalars onto the known row", () => {
    const todo = taskWriteAckToTodo(
      { id: "t1", title: "Done", done_at: "2026-03-01T00:00:00Z", priority: "low", project: "p2" },
      baseTodo,
    );
    expect(todo.title).toBe("Done");
    expect(todo.done_at).toBe("2026-03-01T00:00:00Z");
    expect(todo.priority).toBe("low");
    expect(todo.project).toBe("p2");
    // Fields the receipt did not carry are retained from the base.
    expect(todo.notes).toBeUndefined();
    expect(todo.due_at).toBe("2026-02-01T00:00:00Z");
  });

  it("treats absent omitzero lifecycle clocks as cleared (null)", () => {
    // A TaskWritten with no done_at/reopened_at/seen_at means the zero state.
    const todo = taskWriteAckToTodo({ id: "t1" }, baseTodo);
    expect(todo.done_at).toBeNull();
    expect(todo.reopened_at).toBeNull();
    expect(todo.seen_at).toBeNull();
  });

  it("maps the v2 closed priority normal to the Todo empty-default vocabulary", () => {
    expect(taskWriteAckToTodo({ id: "t1", priority: "normal" }).priority).toBe("");
    expect(taskWriteAckToTodo({ id: "t1", priority: "high" }).priority).toBe("high");
    expect(taskWriteAckToTodo({ id: "t1", priority: "low" }).priority).toBe("low");
  });

  it("does not let an absent additive v2 scalar erase a known base value (older manager)", () => {
    const todo = taskWriteAckToTodo({ id: "t1", done_at: "2026-03-01T00:00:00Z" }, baseTodo);
    expect(todo.project).toBe("old-project");
    expect(todo.due_at).toBe("2026-02-01T00:00:00Z");
    expect(todo.priority).toBe("high");
    expect(todo.cancelled_at).toBeUndefined();
  });

  it("builds a usable Todo without a base row", () => {
    const todo = taskWriteAckToTodo({ id: "t9", title: "Fresh" });
    expect(todo.id).toBe("t9");
    expect(todo.title).toBe("Fresh");
    expect(todo.done_at).toBeNull();
  });
});

describe("normalizeTaskWriteReply", () => {
  it("normalizes a scalar envelope into the todo delta shape", () => {
    const r = normalizeTaskWriteReply({ task: { id: "t1", title: "X" } }, baseTodo);
    expect(r.todo?.id).toBe("t1");
    expect(r.todo?.title).toBe("X");
    expect(r.todo?.done_at).toBeNull();
  });

  it("passes a legacy rich reply through untouched, including its count delta", () => {
    const legacy = {
      ok: true,
      todo: { id: "t1", title: "Legacy", created_at: "c", updated_at: "u" },
      counts: { open: 3 },
      base_count_revision: 7,
      count_revision: 8,
      summary: { section: "working" },
    };
    const r = normalizeTaskWriteReply(legacy, baseTodo);
    expect(r).toBe(legacy);
    expect(r.todo?.title).toBe("Legacy");
    expect(r.counts).toEqual({ open: 3 });
  });

  it("treats an explicit null still_running as undefined for the delta type", () => {
    const r = normalizeTaskWriteReply({ task: { id: "t1" }, still_running: null });
    expect(r.still_running).toBeUndefined();
  });

  it("tolerates null/undefined bodies", () => {
    expect(normalizeTaskWriteReply(null).todo).toBeUndefined();
    expect(normalizeTaskWriteReply(undefined).todo).toBeUndefined();
  });
});
