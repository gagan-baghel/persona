import { describe, expect, it } from "vitest";
import { taskCardSlots, taskInConversation, taskMeter, taskSubtaskMeter, upsertTaskCards, type TaskCardMetadata } from "./task-cards";
import type { TaskPlan, FeedItem } from "./feed";
import type { Todo } from "./todos";
import type { Session } from "./types";

const at = "2026-11-10T08:00:00Z";
const later = "2026-11-10T08:05:00Z";
const card: TaskCardMetadata = { id: "plan:p:0", plan_id: "p", index: 0, at, updated_at: at, state: "not_started" };
const plan: TaskPlan = { id: "p", conversation: "c", created_at: at, state: "open", tasks: [{ title: "Demo task", prompt: "Demo", machine: "demo", cwd: "/demo" }] };
const todo: Todo = { id: "t", title: "Demo task", origin: "c", plan_id: "p", created_at: later, updated_at: later };
const item = (kind: FeedItem["kind"], id = kind): FeedItem => ({ id, conversation: "c", at: later, kind, ref: "t" });

describe("stable assistant task slots", () => {
  it("upserts a slot in place and retains the plan time through binding and replay", () => {
    const bound = { ...card, todo_id: "t", state: "working", at: later, updated_at: later };
    const cards = upsertTaskCards([card], [bound]);
    expect(cards).toEqual([{ ...bound, at }]);
    expect(upsertTaskCards(cards, [card])).toEqual(cards);
    expect(upsertTaskCards(cards, [])).toBe(cards);
    expect(upsertTaskCards(cards, null)).toBe(cards);
    expect(upsertTaskCards(cards)).toBe(cards);
  });

  it("folds a legacy plan, dispatch, receipt and review into one slot", () => {
    const started = { ...plan, state: "started" as const, tasks: [{ ...plan.tasks[0], todo_id: "t" }] };
    const feed = [item("task"), item("receipt"), { ...item("review"), body: { verdict: "accepted" } }];
    const cards = taskCardSlots("c", [], feed, { p: started }, [todo]);
    expect(cards).toHaveLength(1);
    expect(cards[0]).toMatchObject({ id: card.id, todo_id: "t", at, receipt_id: "receipt", state: "accepted" });
  });

  it("uses a metadata slot on a page without the original plan", () => {
    const bound = { ...card, todo_id: "t", state: "working", updated_at: later };
    expect(taskCardSlots("c", [bound], [item("task"), item("report")], {}, [todo])).toHaveLength(1);
    expect(taskCardSlots("c", [bound], [], {}, [todo])[0]).toEqual(bound);
  });

  it("replaces task-only legacy fallbacks when a plan binding arrives", () => {
    const fallback = taskCardSlots("c", [], [item("task")], {}, [todo]);
    expect(fallback[0].id).toBe("task:t");
    expect(taskCardSlots("c", [{ ...card, todo_id: "t" }], [item("task")], {}, [todo]).map((c) => c.id)).toEqual([card.id]);
    expect(taskCardSlots("c", [{ ...card, id: "task:t", todo_id: "t", plan_id: undefined }], [item("task")], {}, [todo])).toHaveLength(1);
  });

  it("deduplicates reused to-dos in stale plan payloads and cached metadata", () => {
    const oldPlan = { ...plan, tasks: [{ ...plan.tasks[0], todo_id: "t" }] };
    const newPlan = { ...oldPlan, id: "next" };
    const old = { ...card, todo_id: "t", updated_at: later };
    const current = { ...card, id: "plan:next:0", plan_id: "next", todo_id: "t" };
    const reused = { ...todo, plan_id: "next" };
    const cards = taskCardSlots("c", [current, old], [item("task"), item("receipt")], { p: oldPlan, next: newPlan }, [reused]);
    expect(cards).toHaveLength(1);
    expect(cards[0]).toMatchObject({ id: current.id, plan_id: "next", todo_id: "t" });
  });

  it("keeps authoritative current state instead of a receipt's turn outcome", () => {
    const bound = { ...card, todo_id: "t", state: "follow_up", updated_at: later };
    const receipt = { ...item("receipt"), body: { state: "done" } };
    expect(taskCardSlots("c", [bound], [receipt], {}, [])[0].state).toBe("follow_up");
  });

  it("retains other slots when only one changes", () => {
    const second = { ...card, id: "plan:p:1", index: 1 };
    expect(upsertTaskCards([card, second], [{ ...card, state: "working", updated_at: later }])).toHaveLength(2);
  });
});

describe("task count meters", () => {
  it("uses actual reported counts, including zero, and otherwise the Agent plan", () => {
    const session = { plan: { done: 2, total: 5, current: "Demo check" } } as Session;
    expect(taskMeter(todo, session)).toEqual({ value: 2, total: 5, source: "steps" });
    expect(taskMeter({ ...todo, supervision: { supervisor: "c", progress: { kind: "progress", step: 0, steps: 4, text: "Starting" } } }, session)).toEqual({ value: 0, total: 4, source: "steps" });
    expect(taskMeter({ ...todo, supervision: { supervisor: "c", progress: { kind: "progress", steps: 4, text: "Starting" } } }, session)).toEqual({ value: 2, total: 5, source: "steps" });
  });

  it("never fabricates percentages from stage or unknown/out-of-range counts", () => {
    expect(taskMeter({ ...todo, stage: "review" })).toBeUndefined();
    for (const [done, total] of [[1, 0], [-1, 4], [5, 4], [NaN, 4], [1, Infinity]]) expect(taskMeter(todo, { plan: { done, total } } as Session)).toBeUndefined();
  });

  it("uses the hub's subtask count even when some closed children are outside the list window", () => {
    const parent: Todo = {
      ...todo, view: { phase: "working", section: "working", reason: "agent_running", rank: 0, steps: { done: 6, total: 8 } },
    };
    expect(taskSubtaskMeter(parent, [])).toEqual({ value: 6, total: 8, source: "children" });
    expect(taskSubtaskMeter({ ...parent, view: undefined, child_summary: { done: 6, total: 8, open: 2, working: 1, needs_you: 0 } }, [])).toEqual({ value: 6, total: 8, source: "children" });
  });

  it("counts direct completed children from a legacy list without counting cancelled or failed starts as completed", () => {
    const child = { title: "Subtask", part_of: todo.id, created_at: at, updated_at: at };
    const done = { ...child, id: "done", done_at: later };
    const failed = { ...child, id: "failed", done_at: later, start_error: "Offline" };
    const cancelled = { ...child, id: "cancelled", cancelled_at: later, done_at: later };
    const grandchild = { ...child, id: "grandchild", part_of: done.id, done_at: later };
    expect(taskSubtaskMeter(todo, [done, failed, cancelled, grandchild, { ...child, id: todo.id }])).toEqual({ value: 1, total: 2, source: "children" });
    expect(taskSubtaskMeter(todo, [failed])).toEqual({ value: 0, total: 1, source: "children" });
    expect(taskSubtaskMeter(todo, [grandchild])).toBeUndefined();
  });
});

describe("taskInConversation supervisor membership (#28499)", () => {
  const supervisedRunning: Todo = {
    ...todo,
    origin: "main",
    supervision: { supervisor: "leader-1", state: "accepted" },
  };

  it("counts a running supervised task in the current supervisor's tray", () => {
    expect(taskInConversation(supervisedRunning, "leader-1")).toBe(true);
  });

  it("keeps the origin conversation's membership", () => {
    expect(taskInConversation(supervisedRunning, "main")).toBe(true);
  });

  it("does not show it to an unrelated conversation", () => {
    expect(taskInConversation(supervisedRunning, "leader-2")).toBe(false);
  });

  it("moves membership with the supervisor when handed leader to leader", () => {
    const handed: Todo = { ...todo, origin: "leader-1", supervision: { supervisor: "leader-2", state: "accepted" } };
    expect(taskInConversation(handed, "leader-2")).toBe(true);
    expect(taskInConversation(handed, "leader-1")).toBe(true);
  });

  it("keeps the user_check review gate working and the main everyTodo view", () => {
    const review: Todo = { ...todo, origin: "main", supervision: { supervisor: "leader-1", state: "user_check" } };
    expect(taskInConversation(review, "leader-1")).toBe(true);
    expect(taskInConversation(todo, "main", true)).toBe(true);
  });
});

describe("expired ask_user question homes to its asking conversation (#1617)", () => {
  const expiredAsk: Todo = {
    id: "todo_ask_ix123",
    title: "Choose a plan",
    created_at: at,
    updated_at: at,
    // deliberately no origin and no supervision: it is no task
    ask: { verdict: "Choose a plan", outcome: "decide", asked_at: at, ask_conversation: "c-asker" },
  };

  it("belongs to the conversation the card came from", () => {
    expect(taskInConversation(expiredAsk, "c-asker")).toBe(true);
  });

  it("does not leak into another conversation", () => {
    expect(taskInConversation(expiredAsk, "c-other")).toBe(false);
  });

  it("does not home a plain task by the ask field alone; only the todo_ask_ id convention qualifies", () => {
    const ordinary: Todo = { ...expiredAsk, id: "t-ordinary" };
    expect(taskInConversation(ordinary, "c-asker")).toBe(false);
    expect(taskInConversation({ ...ordinary, origin: "c-asker" }, "c-asker")).toBe(true);
  });

  it("stops matching once the ask is answered and its ask_conversation is gone", () => {
    expect(taskInConversation({ ...expiredAsk, ask: undefined }, "c-asker")).toBe(false);
  });

  it("builds a slot for the asking conversation only", () => {
    const slots = taskCardSlots("c-asker", [], [], {}, [expiredAsk]);
    expect(slots.map((s) => s.todo_id)).toEqual(["todo_ask_ix123"]);
    expect(taskCardSlots("c-other", [], [], {}, [expiredAsk])).toEqual([]);
  });
});
