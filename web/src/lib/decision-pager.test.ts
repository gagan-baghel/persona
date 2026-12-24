import { describe, expect, it } from "vitest";
import { DECISION_SHOWN_LIMIT, DECISION_SHOWN_STORAGE_KEY, decisionCards, decisionDots, decisionKey, decisionPosition, rememberDecisionShown, shownDecisionKeys, taskDecisionCards, withheldRowCards } from "./decision-pager";
import { assistantEntries } from "./assistant-entries";
import { blockedDecisionSkip, decisionSource } from "./decision-details";
import type { Interaction, Item } from "./types";
import { makeSessionLookup, type Todo } from "./todos";

function question(id: string, extra: Partial<Interaction> = {}): Interaction {
  return { id, machine_id: "machine", session_id: "session", kind: "question", ...extra };
}

describe("assistant decisions", () => {
  it("keeps the conversation's order, sorts the tasks by age, and removes duplicate cards", () => {
    const own = question("own", { created_at: "2026-11-24T10:00:00Z" });
    const cards = decisionCards([own, question("another")], [
      { interaction: question("later", { created_at: "2026-11-24T09:30:00Z" }), taskTitle: "Later" },
      { interaction: own, taskTitle: "Duplicate" },
      { interaction: question("early", { created_at: "2026-11-24T09:00:00Z" }), taskTitle: "Early" },
    ]);
    expect(cards.map(({ interaction }) => interaction.id)).toEqual(["own", "another", "early", "later"]);
    expect(cards[0].taskTitle).toBeUndefined();
    expect(decisionKey(own)).not.toBe(decisionKey({ ...own, manager: "another-manager" }));
  });

  it("keeps the selected ID on arrival and advances from the previous position when answered", () => {
    expect(decisionPosition(["new", "a", "b", "c"], "b", 1)).toBe(2);
    expect(decisionPosition(["a", "c"], "b", 1)).toBe(1);
    expect(decisionPosition(["a"], "b", 1)).toBe(0);
    expect(decisionPosition([], "b", 1)).toBe(-1);
    expect(decisionDots(11, 10)).toEqual([4, 5, 6, 7, 8, 9, 10]);
  });

  it("only projects active task agents in this conversation and manager", () => {
    const time = "2026-11-24T11:00:00Z";
    const todo = {
      id: "task", origin: "assistant", title: "Check the backup", manager: "local",
      created_at: time, updated_at: time,
      agents: [{ machine_id: "machine", session_id: "session", linked_at: time },
        { machine_id: "machine", session_id: "released", linked_at: time, released_at: time }],
    };
    const own = question("task-card", { manager: "local" });
    const differentManager = question("wrong-manager", { manager: "remote" });
    const released = question("old-card", { manager: "local", session_id: "released" });
    const input = { conversation: "assistant", manager: "local", todos: [todo],
      interactions: [own, differentManager, released], feed: [], plans: {}, lookup: makeSessionLookup([]) };
    expect(taskDecisionCards(input)).toEqual([{ interaction: own, taskTitle: todo.title }]);
    expect(taskDecisionCards({ ...input, conversation: "another-assistant" })).toEqual([]);
    expect(taskDecisionCards({ ...input, manager: "remote" })).toEqual([]);
  });

  it("treats an explicit assistant manager as the built-in default", () => {
    const time = "2026-11-24T11:00:00Z";
    const todo = {
      id: "task", origin: "assistant", title: "Check the backup", manager: "assistant",
      created_at: time, updated_at: time,
      agents: [{ machine_id: "machine", session_id: "session", linked_at: time }],
    };
    const ask = question("assistant-card", { manager: "assistant" });
    expect(taskDecisionCards({ conversation: "assistant", manager: "", todos: [todo], interactions: [ask],
      feed: [], plans: {}, lookup: makeSessionLookup([]) })).toEqual([{ interaction: ask, taskTitle: todo.title }]);
  });

  it("uses a cross-machine child's task home and does not surface supervisor-held requests", () => {
    const time = "2026-11-24T11:00:00Z";
    const agent = { machine_id: "machine", session_id: "session", linked_at: time };
    const makeTodo = (id: string, title: string) => ({
      id, title, origin: "assistant", manager: "local", created_at: time, updated_at: time, agents: [agent],
    });
    const first = makeTodo("a", "Other task");
    const tied = makeTodo("z", "Task with the child");
    const child = question("child", { manager: "local", machine_id: "other-machine", session_id: "worker",
      folded_under: agent.session_id, folded_under_machine_id: agent.machine_id, folded_as: "worker" });
    const held = { ...child, id: "held", delegating: true };
    const lookup = makeSessionLookup([{ machine_id: agent.machine_id, session_id: agent.session_id,
      cwd: "/project", title: "Agent", status: "needs_you", todo: { id: tied.id, title: tied.title } }]);
    const input = { conversation: "assistant", conversationMachine: "machine", manager: "local", todos: [first, tied],
      interactions: [child, held], lookup, feed: [], plans: {} };
    expect(taskDecisionCards(input)).toEqual([{ interaction: child, taskTitle: tied.title }]);
    // An Agent works for one open task at a time and `Session.todo` names it. When that is another conversation's
    // task, this conversation's row that still lists the Agent is behind, so the request is asked over there (#40465).
    const elsewhere = { ...tied, origin: "other-assistant" };
    expect(taskDecisionCards({ ...input, main: "assistant", todos: [first, elsewhere] })).toEqual([]);
    expect(taskDecisionCards({ ...input, conversation: "other-assistant", todos: [first, elsewhere] })).toEqual([
      { interaction: child, taskTitle: tied.title },
    ]);
    // A tie to a task that has ended holds nothing: the request stays with the open task that lists the Agent.
    expect(taskDecisionCards({ ...input, main: "assistant", todos: [first, { ...elsewhere, done_at: time }] })).toEqual([
      { interaction: child, taskTitle: first.title },
    ]);
    const foldedIntoAssistant = question("task-agent", { manager: "local", folded_under: "assistant" });
    expect(taskDecisionCards({ ...input, interactions: [foldedIntoAssistant] })).toEqual([
      { interaction: foldedIntoAssistant, taskTitle: tied.title },
    ]);
  });

  it("keeps a worker's request under this conversation's task when the conversation is itself a task's Agent", () => {
    const time = "2026-11-24T11:00:00Z";
    const task = (id: string, origin: string, session_id: string): Todo => ({
      id, title: `Task ${id}`, origin, manager: "local", created_at: time, updated_at: time,
      agents: [{ machine_id: "machine", session_id, linked_at: time }],
    });
    const todos = [task("whole", "main", "talk"), task("part", "talk", "worker")];
    const ask = question("ask", { manager: "local", session_id: "worker", folded_under: "talk" });
    const input = { conversation: "talk", conversationMachine: "machine", main: "main", manager: "local", todos,
      interactions: [ask], feed: [], plans: {}, lookup: makeSessionLookup([]) };
    expect(taskDecisionCards(input)).toEqual([{ interaction: ask, taskTitle: "Task part" }]);
    expect(assistantEntries({ ...input, sessions: [] }).needsYou).toEqual([
      expect.objectContaining({ kind: "task", key: "task:part", asks: [ask] }),
    ]);
  });

  it("hands a request to the task's supervisor when the former one is itself a task's Agent", () => {
    const at = "2026-11-24T11:00:00Z";
    const task = (id: string, origin: string, session_id: string, extra: Partial<Todo> = {}): Todo => ({
      id, title: `Task ${id}`, origin, manager: "local", created_at: at, updated_at: at,
      agents: [{ machine_id: "machine", session_id, linked_at: at }], ...extra,
    });
    const todos = [task("whole", "main", "former"),
      task("part", "current", "worker", { quiet: true, phase: "needs_you", supervision: { supervisor: "current", state: "needs_user" } })];
    const ask = question("ask", { kind: "permission", manager: "local", session_id: "worker", folded_under: "former" });
    const input = (conversation: string) => ({ conversation, conversationMachine: "machine", main: "main", manager: "local", todos,
      interactions: [ask], feed: [], plans: {}, lookup: makeSessionLookup([]) });
    expect(taskDecisionCards(input("current"))).toEqual([{ interaction: ask, taskTitle: "Task part" }]);
    expect(assistantEntries({ ...input("current"), sessions: [] }).needsYou).toEqual([
      expect.objectContaining({ kind: "task", key: "task:part", asks: [ask] }),
    ]);
    expect(taskDecisionCards({ ...input("former"), includeHandoffs: true })).toEqual([
      { interaction: ask, taskTitle: "Task part", handedOff: true },
    ]);
    expect([...withheldRowCards(input("former"))]).toEqual([ask]);
  });

  it("keeps a task this conversation supervises when its origin is another conversation", () => {
    const time = "2026-11-24T11:00:00Z";
    const agent = { machine_id: "machine", session_id: "session", linked_at: time };
    const todo = {
      id: "supervised", title: "Review the change", origin: "other-conversation", manager: "local",
      created_at: time, updated_at: time, agents: [agent],
      supervision: { supervisor: "assistant", state: "user_check" as const },
    };
    const ask = question("supervised-ask", { manager: "local" });
    const input = {
      conversation: "assistant", main: "main", manager: "local", todos: [todo],
      interactions: [ask], feed: [], plans: {}, lookup: makeSessionLookup([]),
    };
    expect(taskDecisionCards(input)).toEqual([{ interaction: ask, taskTitle: todo.title }]);
  });

  it.each(["main", "origin"])("routes quiet task approvals away from %s after a handoff while keeping direct requests", (origin) => {
    const at = "2026-11-24T11:00:00Z";
    const task: Todo = {
      id: "task", title: "Check the release", origin, quiet: true, phase: "pending_review", created_at: at, updated_at: at,
      supervision: { supervisor: "current", state: "user_check" }, delivery: { state: "pr", unblock: "user" },
      agents: [{ machine_id: "machine", session_id: "session", linked_at: at }],
    };
    const permission = question("permission", { kind: "permission" });
    const plan = question("plan", { kind: "plan" });
    const direct = question("direct");
    const escalated = question("escalated", { kind: "permission", delegate: { reason: "Needs your approval" } });
    const input = {
      main: "main", interactions: [permission, plan, direct, escalated], feed: [], plans: {}, lookup: makeSessionLookup([]),
    };
    const cards = (conversation: string, todo = task) => taskDecisionCards({ ...input, conversation, todos: [todo] });
    const ids = (rows: ReturnType<typeof cards>) => rows.map(({ interaction }) => interaction.id).sort();
    expect(ids(cards(origin))).toEqual(["direct", "escalated"]);
    expect(ids(cards(origin, { ...task, phase: "future_phase" as Todo["phase"] }))).toEqual(["direct", "escalated"]);
    expect(ids(cards(origin, { ...task, phase: "needs_you", delivery: undefined,
      supervision: { supervisor: "current", state: "needs_user" } }))).toEqual(["direct", "escalated"]);
    expect(ids(cards(origin, { ...task, delivery: undefined }))).toEqual(["direct", "escalated", "permission", "plan"]);
    expect(ids(cards("current"))).toEqual(["direct", "escalated", "permission", "plan"]);
    expect(ids(cards(origin, { ...task, quiet: false }))).toEqual(["direct", "escalated", "permission", "plan"]);
    const own = question("own", { session_id: origin, kind: "permission" });
    expect(decisionCards([own], cards(origin))[0]).toEqual({ interaction: own });
  });

  it("routes only bound worker requests after handback across machines", () => {
    const at = "2026-11-24T11:00:00Z";
    const agent = { machine_id: "machine", session_id: "session", linked_at: at };
    const task: Todo = {
      id: "review", title: "Choose a release date", quiet: true, origin: "current", created_at: at, updated_at: at,
      supervision: { supervisor: "current", state: "needs_user" }, agents: [agent],
      ask: { outcome: "decide", asked_at: at, verdict: "Choose a date", recommend: "Friday" },
    };
    const fold = { folded_under: "previous", folded_under_machine_id: "hub" };
    const permission = question("approval", { ...fold, kind: "permission" });
    const direct = question("question", fold);
    const escalated = question("escalated", { ...fold, kind: "permission", delegate: { reason: "Please approve" } });
    const standalone = question("another", { ...fold, kind: "permission", machine_id: "other" });
    const input = {
      conversation: "previous", conversationMachine: "hub", main: "main", todos: [task],
      interactions: [permission, direct, escalated, standalone], feed: [], plans: {}, lookup: makeSessionLookup([]),
    };
    expect(taskDecisionCards({ ...input, conversation: "current" })).toEqual([{ interaction: permission, taskTitle: task.title }]);
    expect(taskDecisionCards(input)).toEqual([]);
    expect(withheldRowCards(input)).toEqual(new Set([permission]));
    expect(withheldRowCards({ ...input, conversationMachine: "unrelated" }).size).toBe(0);
    for (const patch of [{ quiet: false }, { done_at: at }, { agents: [{ ...agent, released_at: at }] }, { manager: "remote" }]) {
      const todos = [{ ...task, ...patch }];
      expect(taskDecisionCards({ ...input, conversation: "current", todos })).toEqual([]);
      expect(withheldRowCards({ ...input, todos }).size).toBe(0);
    }
  });

  it("keeps terminal requests and approvals in their existing answer channels", () => {
    expect(blockedDecisionSkip(question("read", { kind: "screen" }))).toBe("terminal");
    expect(blockedDecisionSkip(question("read-with-chat", { kind: "screen", dialog: { options: [{ key: "2", label: "Reply in chat", kind: "chat" }] } }))).toBe("terminal_chat");
    expect(blockedDecisionSkip(question("command", { kind: "screen", dialog: { command: "echo example" } }))).toBe("permission");
    expect(blockedDecisionSkip(question("permit", { kind: "permission" }))).toBe("permission");
    expect(blockedDecisionSkip(question("plan", { kind: "plan" }))).toBe("plan");
    expect(blockedDecisionSkip(question("plain"))).toBeUndefined();
  });

  it("finds an exact tool call, or the newest question for a terminal-read task", () => {
    const items: Item[] = [
      { id: "request", role: "user", kind: "text", seq: 1 },
      { id: "first", role: "assistant", kind: "tool_use", tool_use_id: "exact", tool_name: "AskUserQuestion", seq: 2 },
      { id: "reply", role: "assistant", kind: "text", text: "Here are two more choices.", seq: 3 },
      { id: "last", role: "assistant", kind: "tool_use", tool_use_id: "other", tool_name: "request_user_input", seq: 4 },
    ];
    expect(decisionSource(question("card", { tool_use_id: "exact" }), items, true)).toBe("request");
    expect(decisionSource(question("terminal", { kind: "screen" }), items, true)).toBe("reply");
    expect(decisionSource(question("missing", { tool_use_id: "missing" }), items, true)).toBeUndefined();
  });

  it("finds the message before a wrapped Persona question without a call ID", () => {
    const questions = [{ question: "Send the brief?", multi_select: false, options: [] }];
    const items: Item[] = [
      { id: "request", role: "user", kind: "text", seq: 1 },
      { id: "reply", role: "assistant", kind: "text", text: "The brief is ready.", seq: 2 },
      { id: "ask", role: "assistant", kind: "tool_use", tool_name: "persona_call", tool_input: { name: "ask_user", arguments: { questions } }, seq: 3 },
    ];
    expect(decisionSource(question("card", { questions }), items, false)).toBe("reply");
    expect(decisionSource(question("terminal", { kind: "screen" }), items, true)).toBe("reply");
  });

  it("finds the assistant message for a prose-reply fallback card", () => {
    const items: Item[] = [
      { id: "u1", role: "user", kind: "text", text: "Any blockers?", seq: 1 },
      { id: "a1", role: "assistant", kind: "text", text: "Older update without a question.", seq: 2 },
      { id: "a2", role: "assistant", kind: "text", text: "1. **要不要现在就把“清屏 + 新 iOS 包”推下去**：\n   - 方案 A：现在推\n   - 方案 B：明天推", seq: 3 },
    ];
    const fallback = question("work_fallback", {
      tool_name: "persona_triage",
      questions: [{ question: "对话里在等你回复：\n1. 要不要现在就把“清屏 + 新 iOS 包”推下去：\n- 方案 A：现在推\n- 方案 B：明天推", header: "来自「Persona 方向」", multi_select: false, options: [] }],
    });
    expect(decisionSource(fallback, items, false)).toBe("a2");
    expect(decisionSource(fallback, items, true)).toBe("a2");
    expect(decisionSource(fallback, items.slice(0, 2), false)).toBeUndefined();
    expect(decisionSource(fallback, items.slice(0, 2), true)).toBeUndefined();
    expect(decisionSource(fallback, [...items.slice(0, 2), { ...items[2]!, withdrawn: true }], true)).toBeUndefined();
  });

  it("does not send an unanchored task permission to the task's last question", () => {
    const items: Item[] = [
      { id: "reply", role: "assistant", kind: "text", text: "The report is ready.", seq: 1 },
      { id: "ask", role: "assistant", kind: "tool_use", tool_name: "ask_user", seq: 2 },
    ];
    expect(decisionSource(question("permission", { kind: "permission" }), items, true)).toBeUndefined();
  });
});

function memoryStore(): Storage {
  const values = new Map<string, string>();
  return {
    get length() { return values.size; },
    clear: () => values.clear(),
    getItem: (key) => values.get(key) ?? null,
    key: (index) => [...values.keys()][index] ?? null,
    removeItem: (key) => void values.delete(key),
    setItem: (key, value) => void values.set(key, String(value)),
  };
}

describe("auto-shown decision cache", () => {
  it("keeps keys per conversation and does not duplicate a shown card", () => {
    const store = memoryStore();
    rememberDecisionShown("one", "a", store);
    rememberDecisionShown("two", "b", store);
    rememberDecisionShown("one", "a", store);
    rememberDecisionShown("one", "c", store);
    expect(shownDecisionKeys("one", store)).toEqual(new Set(["a", "c"]));
    expect(shownDecisionKeys("two", store)).toEqual(new Set(["b"]));
    expect(shownDecisionKeys("", store).size).toBe(0);
    const stored = JSON.parse(store.getItem(DECISION_SHOWN_STORAGE_KEY) ?? "[]") as unknown[];
    expect(stored).toHaveLength(3);
  });

  it("bounds the newest-first list and moves a touched key to the front", () => {
    const store = memoryStore();
    for (let i = 0; i < DECISION_SHOWN_LIMIT + 5; i++) rememberDecisionShown("one", `k${i}`, store);
    expect(shownDecisionKeys("one", store).has("k0")).toBe(false);
    expect(shownDecisionKeys("one", store).has("k4")).toBe(false);
    expect(shownDecisionKeys("one", store).has("k5")).toBe(true);
    rememberDecisionShown("one", "k5", store);
    const entries = JSON.parse(store.getItem(DECISION_SHOWN_STORAGE_KEY) ?? "[]") as { key: string }[];
    expect(entries).toHaveLength(DECISION_SHOWN_LIMIT);
    expect(entries[0]?.key).toBe("k5");
  });

  it("treats malformed data and blocked storage as an empty cache without throwing", () => {
    const store = memoryStore();
    store.setItem(DECISION_SHOWN_STORAGE_KEY, "{not json");
    expect(shownDecisionKeys("one", store).size).toBe(0);

    const blocked: Storage = {
      get length(): number { throw new DOMException("blocked", "SecurityError"); },
      clear() { throw new DOMException("blocked", "SecurityError"); },
      getItem() { throw new DOMException("blocked", "SecurityError"); },
      key() { throw new DOMException("blocked", "SecurityError"); },
      removeItem() { throw new DOMException("blocked", "SecurityError"); },
      setItem() { throw new DOMException("blocked", "SecurityError"); },
    };
    expect(shownDecisionKeys("one", blocked).size).toBe(0);
    expect(() => rememberDecisionShown("one", "a", blocked)).not.toThrow();
  });
});
