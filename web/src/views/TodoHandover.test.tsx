// @vitest-environment jsdom
// #4678: the "Hand to agent" dialog keeps what is typed and the agent picked while sessions are pushed; it starts over only
// when it opens again, and moves the pick only once the picked agent is gone. The hub is faked; the data made up.
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../i18n";
import type { Todo } from "../lib/todos";
import type { Session } from "../lib/types";
import { SESSIONS_LIST_FEATURE } from "../lib/session-list";

vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

const api = vi.fn(async (_path: string, _init?: unknown): Promise<unknown> => ({}));
vi.mock("../lib/api", async (orig) => ({
  ...(await orig<typeof import("../lib/api")>()),
  api: (path: string, init?: unknown) => api(path, init),
}));
const toastMock = vi.hoisted(() => vi.fn());
vi.mock("../ui/atoms", async (orig) => ({
  ...(await orig<typeof import("../ui/atoms")>()),
  toast: (...a: unknown[]) => toastMock(...a),
}));
// a new agent for a to-do starts in New Agent itself (#26246): what it was asked to open with
const openedMock = vi.hoisted(() => vi.fn((..._a: unknown[]) => undefined));
vi.mock("../lib/new-agent", async (orig) => ({
  ...(await orig<typeof import("../lib/new-agent")>()),
  openNewAgent: (...a: unknown[]) => openedMock(...a),
}));
const openFromPageMock = vi.hoisted(() => vi.fn((..._a: unknown[]) => undefined));
vi.mock("../lib/handoff", async (orig) => ({
  ...(await orig<typeof import("../lib/handoff")>()),
  openFromPage: (...a: unknown[]) => openFromPageMock(...a),
}));
const queueToSessionMock = vi.hoisted(() => vi.fn((..._a: unknown[]) => ({ id: "out-1", sent: Promise.resolve(true) })));
const adoptConversationMock = vi.hoisted(() => vi.fn());
const askPersonaOfMock = vi.hoisted(() => vi.fn(async (..._a: unknown[]) => ({ sent: Promise.resolve(true) })));
vi.mock("../lib/ask-persona", () => ({
  askPersonaOf: (...a: unknown[]) => askPersonaOfMock(...a),
}));
vi.mock("../lib/outbox", async (orig) => ({
  ...(await orig<typeof import("../lib/outbox")>()),
  queueToSession: (...a: unknown[]) => queueToSessionMock(...a),
  adoptConversation: (...a: unknown[]) => adoptConversationMock(...a),
}));

const { getState, useStore, upsertSession, dropSession } = await import("../lib/store");
const { applyLeadersEvent, resetDirectionNames } = await import("../lib/direction-names");
const { HandoverDialog } = await import("../features/tasks/lazy-task-dialog");
await HandoverDialog.preload();

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const button = (label: string) => [...document.querySelectorAll<HTMLElement>("button")].find((b) => b.textContent?.trim() === label);
const click = async (el: Element | undefined | null) => {
  expect(el, "element").toBeTruthy();
  await act(async () => (el as HTMLElement).click());
  await flush();
};
const dialog = () => document.querySelector<HTMLElement>("[role=dialog]")!;
const box = () => dialog().querySelector<HTMLTextAreaElement>("textarea")!;
const search = () => dialog().querySelector<HTMLInputElement>(`input[aria-label="${t("todos.search_agents")}"]`)!;
const typeInto = async (el: HTMLInputElement | HTMLTextAreaElement, value: string) => {
  const set = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!;
  await act(async () => {
    set.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
};
const agentRow = (title: string) =>
  [...dialog().querySelectorAll<HTMLElement>("[role=radio]")].find((r) => r.textContent?.includes(title));
const picked = () => [...dialog().querySelectorAll<HTMLElement>("[role=radio]")].find((r) => r.className.includes("bg-accent"))?.textContent ?? "";

const iso = (agoMs: number) => new Date(Date.now() - agoMs).toISOString();
const todo: Todo = { id: "t1", title: "整理发布清单", notes: "", created_at: iso(7_200_000), updated_at: iso(3_600_000) };
const session = (sid: string, title: string, o: Partial<Session> = {}) =>
  ({ machine_id: "m1", session_id: sid, title, status: "idle", ...o }) as Session;

const seed = (patch: Record<string, unknown>) => Object.assign(getState() as unknown as Record<string, unknown>, patch);
const before = { ...getState() };

beforeEach(() => {
  api.mockReset();
  toastMock.mockReset();
  openedMock.mockReset();
  openFromPageMock.mockReset();
  queueToSessionMock.mockReset();
  queueToSessionMock.mockImplementation(() => ({ id: "out-1", sent: Promise.resolve(true) }));
  adoptConversationMock.mockReset();
  askPersonaOfMock.mockReset();
  askPersonaOfMock.mockImplementation(async () => ({ sent: Promise.resolve(true) }));
  resetDirectionNames();
  api.mockImplementation(async (path: string) => (path.endsWith("/launchers") ? { launchers: [] } : {}));
  seed({
    todos: [todo],
    todosLoaded: true,
    machines: [{ id: "m1", name: "示例电脑", online: true }],
    sessions: { m1: [session("s1", "第一个 Agent"), session("s2", "第二个 Agent")] },
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  seed(before);
  await initI18n("zh-Hans");
  vi.restoreAllMocks();
});

function HandoverHarness({ id }: { id: string }) {
  const [open, setOpen] = useState(false);
  const item = useStore((s) => s.todos.find((todo) => todo.id === id));
  const machines = useStore((s) => s.machines);
  if (!item) return null;
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>{t("todos.hand_over")}</button>
      <HandoverDialog key={id} open={open} todo={item} machines={machines} onClose={() => setOpen(false)} />
    </>
  );
}

const openDialog = async () => {
  await act(async () => root.render(<HandoverHarness id="t1" />));
  await click(button(t("todos.hand_over")));
};

const openHandover = async () => {
  await openDialog();
  await click(button(t("todos.tab_existing")));
};

describe("交给 Agent 对话框开着时", () => {
  it("filters by the row's name, space and computer, with linked Agents first and arrow navigation over matches", async () => {
    seed({
      todos: [{ ...todo, agents: [{ machine_id: "m1", session_id: "linked", linked_at: iso(1000) }] }],
      machines: [{ id: "m1", name: "Studio Laptop", online: true }, { id: "m2", name: "Desk", online: true }],
      sessions: {
        m1: [
          session("newer", "Review layout", { updated_at: iso(0) }),
          session("linked", "Review tests", { space_name: "Release Workspace", cwd: "/demo/client", workspace_cwd: "/worktrees/check", updated_at: iso(1000) }),
        ],
        m2: [session("other", "Write notes", { machine_id: "m2" })],
      },
    });
    await openHandover();
    expect(agentRow("Review tests")?.textContent).toContain("Studio Laptop");
    for (const word of ["TESTS", "WORKSPACE"]) {
      await typeInto(search(), word);
      expect(dialog().querySelectorAll("[role=radio]")).toHaveLength(1);
      expect(picked()).toContain("Review tests");
    }
    // the folders and the computer's id the row doesn't show find nothing (#26991)
    for (const word of ["/demo/CLIENT", "/worktrees/CHECK", "m1"]) {
      await typeInto(search(), word);
      expect(dialog().querySelectorAll("[role=radio]")).toHaveLength(0);
    }
    await typeInto(search(), "STUDIO LAP");
    expect([...dialog().querySelectorAll("[role=radio]")].map((row) => row.textContent)).toEqual([
      expect.stringContaining("Review tests"), expect.stringContaining("Review layout"),
    ]);
    const linked = agentRow("Review tests")!;
    const next = agentRow("Review layout")!;
    linked.focus();
    act(() => linked.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true })));
    expect(next.getAttribute("aria-checked")).toBe("true");
    expect(document.activeElement).toBe(next);
    act(() => next.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true })));
    expect(document.activeElement).toBe(linked);
    expect(linked.getAttribute("aria-checked")).toBe("true");
  });

  it("finds a row by the folder or computer id it shows, never by a parent folder it hides (#26991)", async () => {
    seed({
      machines: [{ id: "m1", name: "Studio Laptop", online: true }, { id: "m3", name: "", online: true }],
      sessions: {
        m1: [
          session("named", "Review tests", { space_name: "client", cwd: "/work/org/client", workspace_cwd: "/work/org/client" }),
          session("untitled", "", { cwd: "/work/scratch" }),
        ],
        m3: [session("bare", "Write notes", { machine_id: "m3" })],
      },
    });
    await openHandover();
    // shown: an untitled Agent's folder is its name, a nameless computer's id its place; words may span name and place
    for (const [word, title] of [["SCRATCH", "/work/scratch"], ["m3", "Write notes"], ["tests STUDIO", "Review tests"]]) {
      await typeInto(search(), word);
      const rows = [...dialog().querySelectorAll("[role=radio]")];
      expect(rows, word).toHaveLength(1);
      expect(rows[0].textContent).toContain(title);
    }
    // hidden: the named Agent's parent folder, and the id of a computer shown by its name
    for (const word of ["org", "m1"]) {
      await typeInto(search(), word);
      expect(dialog().querySelectorAll("[role=radio]"), word).toHaveLength(0);
    }
  });

  it.each([
    ["en", "Search agents", "No matching agents", "Clear"],
    ["zh-Hans", "搜索 Agent", "没有匹配的 Agent", "清除"],
    ["ja", "エージェントを検索", "一致するエージェントがありません", "クリア"],
  ])("shows the %s search and empty state, and restores the list on clear", async (lang, placeholder, empty, clear) => {
    await initI18n(lang);
    await openHandover();
    expect(search().placeholder).toBe(placeholder);
    await typeInto(search(), "no such agent");
    expect(dialog().querySelector("[role=status]")?.textContent).toBe(empty);
    expect(dialog().querySelector("[role=radiogroup]")).toBeNull();
    expect(button(t("todos.send_and_hand"))).toHaveProperty("disabled", true);
    await click(dialog().querySelector(`button[aria-label="${clear}"]`));
    expect(search().value).toBe("");
    expect(dialog().querySelectorAll("[role=radio]")).toHaveLength(2);
  });

  it("loads complete metadata on paging hubs instead of relying on the bounded summary list", async () => {
    const closed = session("closed", "Paged closed agent", { status: "offline", state: "offline", source_kind: "claude_cli", capabilities: { send: true } });
    seed({
      loaded: true,
      features: [SESSIONS_LIST_FEATURE],
      sessionSummaries: [session("s1", "Only summary")],
      todos: [{ ...todo, agents: [{ machine_id: "m1", session_id: "closed", linked_at: iso(1000) }] }],
    });
    api.mockImplementation(async (path: string) => path.startsWith("/sessions?")
      ? { sessions: [closed], remove: [], has_more: false, total: 1, revision: "handover-1" }
      : path.endsWith("/launchers") ? { launchers: [] } : {});
    await openHandover();
    expect(picked()).toContain("Paged closed agent");
    expect(agentRow("Only summary")).toBeUndefined();
    expect(api).toHaveBeenCalledWith("/sessions?summary=0&limit=200", expect.anything());
  });

  it("includes closed sendable agents only on online computers, preferring unreleased task agents", async () => {
    seed({
      todos: [{ ...todo, agents: [
        { machine_id: "m1", session_id: "closed", linked_at: iso(1000) },
        { machine_id: "m1", session_id: "released", linked_at: iso(2000), released_at: iso(1000) },
      ] }],
      machines: [{ id: "m1", name: "Online", online: true }, { id: "m2", name: "Offline", online: false }],
      sessions: {
        m1: [
          session("old", "Older", { updated_at: iso(3000) }),
          session("closed", "Closed task agent", { state: "offline", status: "offline", updated_at: iso(10000) }),
          session("released", "Released", { updated_at: iso(2000) }),
          session("recent", "Recent", { updated_at: iso(1000) }),
          session("readonly", "Read only", { source_kind: "codex_history", capabilities: { read: true } }),
          session("assistant", "Assistant", { assistant: true }),
        ],
        m2: [session("offline-host", "Offline host", { machine_id: "m2" })],
      },
    });
    await openHandover();
    const rows = [...dialog().querySelectorAll<HTMLElement>("[role=radio]")];
    expect(rows.map((r) => r.textContent)).toEqual([
      expect.stringContaining("Closed task agent"),
      expect.stringContaining("Recent"),
      expect.stringContaining("Released"),
      expect.stringContaining("Older"),
    ]);
    expect(picked()).toContain("Closed task agent");
    expect(agentRow("Closed task agent")?.textContent).toContain("已关闭，发送后恢复");
  });

  it("keeps the user's selection and text when its process closes or another task agent arrives", async () => {
    seed({ todos: [{ ...todo, agents: [{ machine_id: "m1", session_id: "linked", linked_at: iso(1000) }] }] });
    await openHandover();
    await click(agentRow("第二个 Agent"));
    await typeInto(box(), "Keep this draft");
    await act(async () => {
      upsertSession(session("s2", "第二个 Agent", { status: "offline", state: "offline" }));
      upsertSession(session("linked", "Linked later", { updated_at: iso(0) }));
    });
    await flush();
    expect(picked()).toContain("第二个 Agent");
    expect(box().value).toBe("Keep this draft");
  });

  it("falls back when the selected computer disconnects and clears a vanished selection", async () => {
    seed({
      machines: [{ id: "m1", name: "First", online: true }, { id: "m2", name: "Second", online: true }],
      sessions: { m1: [session("s1", "First")], m2: [session("s2", "Second", { machine_id: "m2" })] },
    });
    await openHandover();
    await typeInto(box(), "Keep this draft");
    await act(async () => {
      seed({ machines: [{ id: "m1", name: "First", online: false }, { id: "m2", name: "Second", online: true }] });
      upsertSession(session("s2", "Second", { machine_id: "m2", status: "working" }));
    });
    await flush();
    expect(picked()).toContain("Second");
    expect(box().value).toBe("Keep this draft");
    await act(async () => dropSession("m2", "s2"));
    await flush();
    expect(picked()).toBe("");
    expect(dialog().textContent).toContain("在线电脑上暂无可用 Agent");
  });

  it("scopes the default and submission to the linked computer when session ids collide", async () => {
    seed({
      todos: [{ ...todo, agents: [{ machine_id: "m2", session_id: "same", linked_at: iso(1000) }] }],
      machines: [{ id: "m1", name: "First", online: true }, { id: "m2", name: "Second", online: true }],
      sessions: {
        m1: [session("same", "Unrelated", { updated_at: iso(0) })],
        m2: [session("same", "Linked closed", { machine_id: "m2", status: "offline", state: "offline" })],
      },
    });
    await openHandover();
    expect(picked()).toContain("Linked closed");
    const send = [...dialog().querySelectorAll<HTMLButtonElement>("button:not([role=radio])")].find((b) => b.textContent?.includes("发送") && !b.disabled);
    await click(send);
    expect(api).toHaveBeenCalledWith("/sessions/m2/same/messages", expect.objectContaining({
      method: "POST",
      json: expect.objectContaining({ todo_id: "t1", client_msg_id: expect.any(String) }),
    }));
  });

  it("会话推送不清空输入、不改选中的 Agent", async () => {
    await openHandover();
    await click(agentRow("第二个 Agent"));
    await typeInto(box(), "把网络层的测试补齐");
    expect(picked()).toContain("第二个 Agent");

    // an agent starts working: the hub pushes its session
    await act(async () => upsertSession(session("s1", "第一个 Agent", { status: "working" })));
    await flush();
    expect(box().value).toBe("把网络层的测试补齐");
    expect(picked()).toContain("第二个 Agent");
  });

  it("选中的 Agent 不在了才换成第一个；关掉再打开从头开始", async () => {
    await openHandover();
    await click(agentRow("第二个 Agent"));
    await typeInto(box(), "先看一下");
    await act(async () => dropSession("m1", "s2"));
    await flush();
    expect(picked()).toContain("第一个 Agent");
    expect(box().value).toBe("先看一下");

    await click(button("取消"));
    await click(button("交给 Agent"));
    await click(button("已有 Agent"));
    expect(box().value).toBe("");
  });

  it("关掉再打开时输入清空，选中项回到第一个", async () => {
    await openHandover();
    await click(agentRow("第二个 Agent"));
    await typeInto(box(), "这句不发了");
    await click(button("取消"));
    await click(button("交给 Agent"));
    await click(button("已有 Agent"));
    expect(box().value).toBe("");
    expect(picked()).toContain("第一个 Agent");
  });

  it("开着时待办换了（比如被别处删掉），写给前一个待办的话不带过去", async () => {
    seed({ todos: [todo, { ...todo, id: "t2", title: "补齐测试" }] });
    await openHandover();
    await typeInto(box(), "写给整理发布清单的");
    await act(async () => root.render(<HandoverHarness id="t2" />));
    await flush();
    expect(box()?.value ?? "").toBe("");
  });

  it("guards rapid double-click on existing-agent handover so POST /messages is sent only once", async () => {
    let finishPost!: () => void;
    api.mockImplementation(async (path: string, init?: unknown) => {
      if (path.endsWith("/launchers")) return { launchers: [] };
      if ((init as { method?: string })?.method === "POST") {
        await new Promise<void>((r) => { finishPost = r; });
        return {};
      }
      return {};
    });
    await openHandover();
    const sendBtn = [...dialog().querySelectorAll<HTMLButtonElement>("button:not([role=radio])")].find((b) => b.textContent?.includes("发送"))!;
    // Two clicks in the same tick before React applies busy=true.
    await act(async () => {
      sendBtn.click();
      sendBtn.click();
    });
    const postCalls = api.mock.calls.filter(([p, init]) => p.includes("/messages") && (init as { method?: string })?.method === "POST");
    expect(postCalls).toHaveLength(1);
    await act(async () => { finishPost(); });
    await flush();
  });

  it("releases lock and allows retry when POST /messages fails, and suppresses stale completion after close or todo switch", async () => {
    let attempt = 0;
    api.mockImplementation(async (path: string, init?: unknown) => {
      if (path.endsWith("/launchers")) return { launchers: [] };
      if (path === "/todos") return { todos: [todo] };
      if ((init as { method?: string })?.method === "POST") {
        attempt += 1;
        if (attempt === 1) throw new Error("hub 500");
        return {};
      }
      return {};
    });
    await openHandover();
    const sendBtn = () => [...dialog().querySelectorAll<HTMLButtonElement>("button:not([role=radio])")].find((b) => b.textContent?.includes("发送"))!;
    await click(sendBtn());
    expect(toastMock).toHaveBeenCalledWith(expect.stringContaining("hub 500"), "error");
    expect(dialog()).toBeTruthy();
    expect(sendBtn().disabled).toBe(false);

    // Retry succeeds after failure unlocked the guard.
    await click(sendBtn());
    expect(attempt).toBe(2);
    expect(openFromPageMock).toHaveBeenCalledTimes(1);

    // Closing dialog while POST /messages is in flight suppresses stale toast/onClose/openFromPage when POST resolves.
    toastMock.mockReset();
    openFromPageMock.mockReset();
    seed({
      todos: [todo],
      todosLoaded: true,
      machines: [{ id: "m1", name: "示例电脑", online: true }],
      sessions: { m1: [session("s1", "第一个 Agent"), session("s2", "第二个 Agent")] },
    });
    let finishInFlight!: () => void;
    api.mockImplementation(async (path: string, init?: unknown) => {
      if (path.endsWith("/launchers")) return { launchers: [] };
      if (path === "/todos") return { todos: [todo] };
      if ((init as { method?: string })?.method === "POST") {
        await new Promise<void>((r) => { finishInFlight = r; });
        return {};
      }
      return {};
    });
    await click(button("交给 Agent"));
    await click(button("已有 Agent"));
    await act(async () => { sendBtn().click(); });
    await click(button("取消"));
    expect(typeof finishInFlight).toBe("function");
    await act(async () => { finishInFlight(); });
    await flush();
    expect(toastMock).not.toHaveBeenCalled();
    expect(openFromPageMock).not.toHaveBeenCalled();
  });

  it("guards rapid double-click and Cmd+Enter+click on New agent so New Agent opens only once", async () => {
    await openDialog();
    const launchBtn = [...dialog().querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("选择电脑和启动器"))!;
    await act(async () => {
      box().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", metaKey: true, bubbles: true, cancelable: true }));
      launchBtn.click();
      launchBtn.click();
    });
    await flush();
    expect(openedMock).toHaveBeenCalledTimes(1);
  });

  it("hands a task to Main chat by default when assistant is configured, including active decisions and note", async () => {
    const richTodo: Todo = {
      ...todo,
      notes: "Need to verify iOS and Web release artifacts",
      project: "persona-release",
      effective_direction_name: "Release Train",
    };
    api.mockImplementation(async (path: string) => {
      if (path.endsWith("/decisions?all=1")) {
        return {
          decisions: [
            { id: "d1", todo_id: "t1", question: "Ship order", choice: "Server first", reason: "Rolling upgrade", source: "manual", source_machine: "", source_session: "", source_message: "", supersedes_id: "", superseded_by: "", created_at: iso(1000) },
            { id: "d0", todo_id: "t1", question: "Old call", choice: "Ignored", reason: "", source: "manual", source_machine: "", source_session: "", source_message: "", supersedes_id: "", superseded_by: "d1", created_at: iso(2000) },
          ],
        };
      }
      if (path.endsWith("/launchers")) return { launchers: [] };
      return {};
    });
    seed({
      todos: [richTodo],
      assistant: {
        machine_id: "hub-1",
        main: "main-chat",
        leaders: ["dir-release"],
        conversations: [
          session("main-chat", "Main", { machine_id: "hub-1", assistant: true }),
          session("dir-release", "0501 | direction | Release", { machine_id: "hub-1", assistant: true }),
        ],
      },
    });
    applyLeadersEvent([{ id: "dir-release", name: "Release Train" }]);

    await openDialog();

    expect(picked()).toContain("主对话");
    expect(agentRow("Release Train")).toBeTruthy();

    await typeInto(box(), "Prioritize before noon");
    await click(button("交给 Persona"));

    expect(adoptConversationMock).toHaveBeenCalledWith(undefined, "main-chat", "hub-1");
    expect(queueToSessionMock).toHaveBeenCalledWith("hub-1", "main-chat", {
      text: expect.stringContaining("todo_id: t1"),
    });
    const sentText = (queueToSessionMock.mock.calls[0]?.[2] as { text: string }).text;
    expect(sentText).toContain("Need to verify iOS and Web release artifacts");
    expect(sentText).toContain("Ship order → Server first (Rolling upgrade)");
    expect(sentText).not.toContain("Old call");
    expect(sentText).toContain("project: persona-release");
    expect(sentText).toContain("Prioritize before noon");
    expect(toastMock).toHaveBeenCalledWith("已交给「主对话」", "ok");
    expect(openFromPageMock).toHaveBeenCalledWith({ name: "persona", sid: "main-chat" });
    expect(document.querySelector("[role=dialog]")).toBeNull();
  });

  it("hands a task to a pinned Direction leader conversation and opens that direction", async () => {
    seed({
      assistant: {
        machine_id: "hub-1",
        main: "main-chat",
        leaders: ["dir-release", "dir-archived"],
        conversations: [
          session("main-chat", "Main", { machine_id: "hub-1", assistant: true }),
          session("dir-release", "Release Leader", { machine_id: "hub-1", assistant: true, status: "working" }),
          session("dir-archived", "Archived Leader", { machine_id: "hub-1", assistant: true, archived: true }),
        ],
      },
    });
    applyLeadersEvent([{ id: "dir-release", name: "Release Train" }]);

    await openDialog();

    expect(agentRow("Archived Leader")).toBeUndefined();
    await click(agentRow("Release Train"));
    expect(picked()).toContain("Release Train");
    await click(button("交给 Persona"));

    expect(adoptConversationMock).toHaveBeenCalledWith(undefined, "dir-release", "hub-1");
    expect(queueToSessionMock).toHaveBeenCalledWith("hub-1", "dir-release", {
      text: expect.stringContaining("todo_id: t1"),
    });
    expect(toastMock).toHaveBeenCalledWith("已交给「Release Train」", "ok");
    expect(openFromPageMock).toHaveBeenCalledWith({ name: "persona", sid: "dir-release" });
  });

  it("falls back to askPersonaOf when handing to Main chat before a main conversation exists", async () => {
    seed({
      assistant: {
        machine_id: "hub-1",
        conversations: [],
      },
    });

    await openDialog();
    await click(button("交给 Persona"));

    expect(askPersonaOfMock).toHaveBeenCalledWith(undefined, expect.stringContaining("todo_id: t1"));
    expect(toastMock).toHaveBeenCalledWith("已交给「主对话」", "ok");
    expect(document.querySelector("[role=dialog]")).toBeNull();
  });
});
