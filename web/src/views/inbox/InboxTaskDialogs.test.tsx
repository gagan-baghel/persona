// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { moduleById, moduleFeature, registerModule } from "../../core/module-host";
import { resetInboxForTests, type InboxItem } from "../../lib/inbox";
import { resetPersonalTodoSectionCacheForTests } from "../../lib/inbox-work";
import { chooseManager, settleRosterDefault } from "../../lib/manager-choice";
import { setRoster } from "../../lib/managers";
import { taskID, taskManagerID } from "../../lib/task-core-wire";
import { inboxWorkRoster, publishInboxWorkRoster } from "../../test/inbox-work-fixture";
import { Toasts } from "../../ui/atoms";
import { InboxCreateTaskDialog } from "./InboxCreateTaskDialog";
import { InboxDetail } from "./InboxDetail";
import { InboxLinkTaskDialog } from "./InboxLinkTaskDialog";
import { InboxList } from "./InboxList";
import { closeInboxTaskDialogs, InboxTaskDialogsHost, openLinkTaskDialog, openRebindTaskDialog } from "./InboxTaskDialogsHost";
import { dueMenu, TodoDialog } from "./InboxTodoDialog";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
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

vi.mock("../../lib/extension-slots", () => ({ useInboxItemPlace: () => undefined }));
vi.mock("../../lib/translate", () => ({ useTranslatePrefs: () => ({ enabled: false }), hubTranslation: () => undefined }));
vi.mock("../../lib/store", async (orig) => {
  const m = await orig<typeof import("../../lib/store")>();
  return {
    ...m,
    useStore: <T,>(sel: (s: ReturnType<typeof m.getState>) => T) => m.useStore((s) => sel({ ...s, loaded: true })),
  };
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

interface RecordedCall {
  method: string;
  path: string;
  manager: string | null;
  body?: unknown;
}

const flush = async (times = 8) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

function setInputValue(el: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  const desc = Object.getOwnPropertyDescriptor(proto, "value")!;
  desc.set!.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
}

function setSelectValue(el: HTMLSelectElement, value: string) {
  const desc = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!;
  desc.set!.call(el, value);
  el.dispatchEvent(new Event("change", { bubbles: true }));
}

const prItem: InboxItem = {
  id: "github:nwverse/persona#22810",
  manager: "assistant",
  source: "github",
  kind: "mention",
  account: "github",
  account_name: "GitHub",
  title: "Fix Inbox task linking UI",
  preview: "CI passed on PR #22810",
  summary: "PR #22810 ready for final UI review",
  count: 1,
  version: "v-pr-1",
  tier: "action",
  linked_tasks: [
    { id: taskID("task_existing_1"), title: "Existing linked task", phase: "working", via: "link" },
  ],
  external_entities: [
    {
      ref: {
        provider: "github",
        channel: "github.com",
        container: { kind: "repository", id: "nwverse/persona" },
        item: { kind: "pull_request", id: "22810" },
      },
      kind: "pull_request",
      label: "nwverse/persona#22810",
      default_bind: true,
      delivery_route: "agent_if_live",
    },
  ],
};

const chatItem: InboxItem = {
  id: "lark:oc_team:1001",
  manager: "assistant",
  source: "lark",
  kind: "group",
  account: "feishu",
  account_name: "Lark",
  title: "Release sync group",
  where: "Release sync",
  preview: "Can we push the release to Thursday?",
  summary: "Team asks whether to shift release date to Thursday.",
  count: 2,
  version: "v-chat-1",
  tier: "action",
  external_entities: [
    {
      ref: {
        provider: "lark",
        container: { kind: "chat", id: "oc_team" },
      },
      kind: "chat",
      label: "Release sync",
      default_bind: false,
      delivery_route: "supervisor_first",
    },
  ],
};

let host: HTMLDivElement;
let root: Root;

function publishWorkspaceRoster(workspaceOn = true) {
  publishInboxWorkRoster();
  if (!moduleById("task-workspace")) {
    registerModule({
      id: "task-workspace",
      feature: moduleFeature("task-workspace"),
      title: () => "Task Workspace",
      description: () => "",
      load: async () => ({}),
    });
  }
  setRoster({
    ...inboxWorkRoster,
    managers: inboxWorkRoster.managers.map((m) =>
      m.id === "assistant"
        ? {
            ...m,
            module_features: workspaceOn
              ? ["modules", "module.personal-todos", "module.task-workspace"]
              : ["modules", "module.personal-todos"],
          }
        : m,
    ),
  });
}

beforeEach(() => {
  localStorage.clear();
  resetPersonalTodoSectionCacheForTests();
  resetInboxForTests();
  closeInboxTaskDialogs();
  settleRosterDefault();
  history.replaceState(null, "", "/inbox");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  closeInboxTaskDialogs();
  chooseManager(null);
  setRoster(null);
  resetInboxForTests();
  resetPersonalTodoSectionCacheForTests();
  localStorage.clear();
  vi.unstubAllGlobals();
});

describe("Inbox dual header actions, list entries, and personal to-do sections (#22810 P4-20d)", () => {
  it("shows parallel Link task and Add to to-dos buttons on InboxDetail and hides Add to to-dos when personal-todos is off", async () => {
    publishWorkspaceRoster(true);

    // Home assistant: both tasks_inbox_v1 and personal-todos enabled
    act(() => root.render(<InboxDetail item={prItem} loaded />));
    await flush();
    const linkBtn = host.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-trigger"]');
    const todoBtn = host.querySelector<HTMLButtonElement>('[data-testid="inbox-add-todo-trigger"]');
    expect(linkBtn).not.toBeNull();
    expect(todoBtn).not.toBeNull();

    // Open Link task dropdown -> shows both options
    act(() => linkBtn!.click());
    await flush();
    const menuItems = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].map((el) => el.textContent?.trim());
    expect(menuItems).toContain("关联已有任务…");
    expect(menuItems).toContain("新建任务…");

    // Work assistant: tasks_inbox_v1 ON, personal-todos OFF -> keeps Link task, hides Add to to-dos
    act(() => root.render(<InboxDetail item={{ ...prItem, manager: "work" }} loaded />));
    await flush();
    expect(host.querySelector('[data-testid="inbox-link-task-trigger"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="inbox-add-todo-trigger"]')).toBeNull();

    // Older assistant: tasks_inbox_v1 OFF -> hides Link task
    act(() => root.render(<InboxDetail item={{ ...prItem, manager: "older" }} loaded />));
    await flush();
    expect(host.querySelector('[data-testid="inbox-link-task-trigger"]')).toBeNull();
  });

  it("exposes Link task in InboxList row hover actions, context menu, and bulk toolbar", async () => {
    publishWorkspaceRoster(true);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) => {
        const path = new URL(input, location.origin).pathname;
        if (path === "/api/v1/managers") return Response.json(inboxWorkRoster);
        if (path === "/api/v1/mail/accounts") return Response.json({ accounts: [] });
        if (path.startsWith("/api/v1/inbox")) return Response.json({ items: [prItem, chatItem] });
        return Response.json({});
      }),
    );

    act(() => root.render(<InboxList />));
    await flush();
    const row = host.querySelector<HTMLElement>(`[data-item="${prItem.id}"]`);
    expect(row).not.toBeNull();
    expect(row?.querySelector('[data-row-action="task"]')).not.toBeNull();

    // Right-click context menu contains both task linking items
    act(() => {
      row!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 20, clientY: 20 }));
    });
    await flush();
    const rowMenuText = document.querySelector('[role="menu"]')?.textContent ?? "";
    expect(rowMenuText).toContain("关联已有任务…");
    expect(rowMenuText).toContain("新建任务…");

    // Bulk selection toolbar shows Link task dropdown when selected items support tasks_inbox_v1
    act(() => root.render(<InboxList picked={new Set([`${prItem.manager}\u0000${prItem.id}`])} />));
    await flush();
    expect(host.querySelector('[data-testid="inbox-bulk-link-task"]')).not.toBeNull();
  });

  it("supports Personal To-dos section selection in TodoDialog and dueMenu while keeping Undo", async () => {
    publishWorkspaceRoster(true);
    localStorage.setItem("persona.personal-todos.sections.assistant", JSON.stringify(["Errands"]));
    const calls: RecordedCall[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) => {
        const path = new URL(input, location.origin).pathname;
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ method: init?.method ?? "GET", path, manager: new Headers(init?.headers).get("X-Persona-Manager"), body });
        if (path === "/api/v1/modules/personal-todos/items") {
          return Response.json({ items: [{ id: "pt1", section: "Reading" }, { id: "pt2", section: "Errands" }] });
        }
        if (path === "/api/v1/inbox/todo") {
          return Response.json({
            changed: [{ ...chatItem, done_at: "2026-12-05T00:00:00Z", done_by: "todo" }],
            todos: [{ item: { id: chatItem.id }, todo: { id: "pt_new" } }],
            undo: { items: [{ id: chatItem.id, todo_id: "pt_new" }] },
          });
        }
        if (path === "/api/v1/inbox/todo/undo") {
          return Response.json({ changed: [chatItem] });
        }
        return Response.json({});
      }),
    );

    // dueMenu includes section submenu when personalTodos is on
    const menuWithSections = dueMenu([chatItem], { personalTodos: true });
    expect(menuWithSections.some((m) => m.key === "section" && Array.isArray(m.children) && m.children.some((c) => c.label === "Errands"))).toBe(true);

    const onClose = vi.fn();
    act(() => {
      root.render(
        <>
          <TodoDialog items={[chatItem]} onClose={onClose} />
          <Toasts />
        </>,
      );
    });
    await flush();

    const chips = [...document.querySelectorAll<HTMLButtonElement>('[data-testid="todo-section-chip"]')];
    expect(chips.map((c) => c.textContent?.trim())).toEqual(["Errands", "Reading"]);
    // Pick "Reading"
    act(() => chips[1]!.click());
    await flush();
    const addBtn = [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "添加")!;
    await act(async () => addBtn.click());
    await flush();

    const postCall = calls.find((c) => c.path === "/api/v1/inbox/todo");
    expect(postCall?.body).toMatchObject({ section: "Reading" });
    expect(onClose).toHaveBeenCalled();

    // Toast Undo button calls /inbox/todo/undo
    const undoBtn = [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "撤销");
    expect(undoBtn).toBeDefined();
    await act(async () => undoBtn!.click());
    await flush();
    expect(calls.some((c) => c.path === "/api/v1/inbox/todo/undo")).toBe(true);
  });
});

describe("InboxLinkTaskDialog (#22810 P4-20d)", () => {
  const activeTasks = [
    { id: taskID("task_existing_1"), manager: taskManagerID("assistant"), title: "Existing linked task", phase: "working", updated_at: "2026-12-05T00:00:00Z" },
    { id: taskID("task_target_2"), manager: taskManagerID("assistant"), title: "Ship release checklist", phase: "needs_you", updated_at: "2026-12-05T00:00:00Z" },
  ];

  it("defaults PR/Issue items to continuous entity follow-up with agent_if_live hint and supports Undo", async () => {
    publishWorkspaceRoster(true);
    const calls: RecordedCall[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) => {
        const path = new URL(input, location.origin).pathname;
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ method: init?.method ?? "GET", path, manager: new Headers(init?.headers).get("X-Persona-Manager"), body });
        if (path === "/api/v1/tasks") return Response.json({ tasks: activeTasks, counts: { open: 2, closed: 0, needs_you: 1 } });
        if (path === "/api/v1/tasks/task_target_2/inbox-entity-binding") {
          return Response.json({ binding: { id: "bind_1" }, link: { id: "link_b1" } });
        }
        if (path === "/api/v1/tasks/task_target_2/inbox-items") {
          return Response.json({
            links: [{ id: "link_1" }],
            changed: [prItem.id],
            undo: { items: [{ id: prItem.id, version: "v-pr-1", archive_id: "arch_1" }] },
          });
        }
        if (path === "/api/v1/tasks/task_target_2/inbox-items/undo") {
          return Response.json({ changed: [prItem.id] });
        }
        if (path.startsWith("/api/v1/inbox/")) {
          return Response.json({ ...prItem, done_at: "2026-12-05T01:00:00Z" });
        }
        return Response.json({});
      }),
    );

    const onClose = vi.fn();
    act(() => {
      root.render(
        <>
          <InboxLinkTaskDialog open items={[prItem]} onClose={onClose} />
          <Toasts />
        </>,
      );
    });
    await flush();

    // Already linked badge shown on task_existing_1
    const options = [...document.querySelectorAll<HTMLButtonElement>('[data-testid="inbox-link-task-option"]')];
    expect(options).toHaveLength(2);
    expect(options[0]!.textContent).toContain("已关联");

    // Default mode for PR (default_bind === true) is entity follow-up
    expect(document.querySelector('[data-testid="inbox-link-mode-entity"]')?.getAttribute("aria-checked")).toBe("true");
    const routeHint = document.querySelector('[data-testid="inbox-link-route-hint"]');
    expect(routeHint?.getAttribute("data-delivery-route")).toBe("agent_if_live");
    expect(routeHint?.textContent).toContain("任务 Agent 在线时直接入队同步");
    // forward_once hidden in entity mode; mark_done checked by default
    expect(document.querySelector('[data-testid="inbox-link-forward-once"]')).toBeNull();
    expect(document.querySelector<HTMLInputElement>('[data-testid="inbox-link-mark-done"]')?.checked).toBe(true);

    // Search narrows task list, select task_target_2, submit
    const search = document.querySelector<HTMLInputElement>('[data-testid="inbox-link-task-search"]')!;
    act(() => setInputValue(search, "Ship"));
    await flush();
    const filtered = document.querySelectorAll<HTMLButtonElement>('[data-testid="inbox-link-task-option"]');
    expect(filtered).toHaveLength(1);
    act(() => filtered[0]!.click());
    await flush();

    const submitBtn = document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')!;
    await act(async () => submitBtn.click());
    await flush();

    expect(calls.some((c) => c.method === "POST" && c.path === "/api/v1/tasks/task_target_2/inbox-entity-binding")).toBe(true);
    const linkCall = calls.find((c) => c.method === "POST" && c.path === "/api/v1/tasks/task_target_2/inbox-items");
    expect(linkCall?.body).toEqual({
      items: [{ id: prItem.id, version: prItem.version }],
      mark_done: true,
      forward_once: false,
    });
    expect(onClose).toHaveBeenCalled();

    // Undo button in toast triggers undoTaskInboxFiling
    const undoBtn = [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "撤销");
    expect(undoBtn).toBeDefined();
    await act(async () => undoBtn!.click());
    await flush();
    expect(calls.some((c) => c.method === "POST" && c.path === "/api/v1/tasks/task_target_2/inbox-items/undo")).toBe(true);
  });

  it("defaults Feishu group items to static snapshot and shows supervisor_first three-gate hint when switching to entity follow-up", async () => {
    publishWorkspaceRoster(true);
    const calls: RecordedCall[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) => {
        const path = new URL(input, location.origin).pathname;
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ method: init?.method ?? "GET", path, manager: new Headers(init?.headers).get("X-Persona-Manager"), body });
        if (path === "/api/v1/tasks") return Response.json({ tasks: activeTasks, counts: { open: 2, closed: 0, needs_you: 1 } });
        if (path === "/api/v1/tasks/task_target_2/inbox-items") return Response.json({ links: [{ id: "link_2" }] });
        if (path.startsWith("/api/v1/inbox/")) return Response.json(chatItem);
        return Response.json({});
      }),
    );

    act(() => root.render(<InboxLinkTaskDialog open items={[chatItem]} onClose={() => {}} />));
    await flush();

    // Default mode is static snapshot for chat (default_bind === false)
    expect(document.querySelector('[data-testid="inbox-link-mode-static"]')?.getAttribute("aria-checked")).toBe("true");
    const forwardBox = document.querySelector<HTMLInputElement>('[data-testid="inbox-link-forward-once"]')!;
    expect(forwardBox).not.toBeNull();
    expect(forwardBox.checked).toBe(false);

    // Switch to entity follow-up -> shows supervisor_first three-gate explanation
    act(() => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-mode-entity"]')!.click());
    await flush();
    const hint = document.querySelector('[data-testid="inbox-link-route-hint"]');
    expect(hint?.getAttribute("data-delivery-route")).toBe("supervisor_first");
    expect(hint?.textContent).toContain("先经收件箱分拣滤噪");
    expect(hint?.textContent).toContain("独立评估合理性与范围边界");
    expect(document.querySelector('[data-testid="inbox-link-forward-once"]')).toBeNull();

    // Switch back to static, check forward_once, submit
    act(() => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-mode-static"]')!.click());
    await flush();
    act(() => document.querySelector<HTMLInputElement>('[data-testid="inbox-link-forward-once"]')!.click());
    act(() => document.querySelectorAll<HTMLButtonElement>('[data-testid="inbox-link-task-option"]')[1]!.click());
    await flush();
    await act(async () => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')!.click());
    await flush();

    const linkCall = calls.find((c) => c.method === "POST" && c.path === "/api/v1/tasks/task_target_2/inbox-items");
    expect(linkCall?.body).toEqual({
      items: [{ id: chatItem.id, version: chatItem.version }],
      mark_done: true,
      forward_once: true,
    });
  });

  it("forces static snapshot mode for multi-select batch linking", async () => {
    publishWorkspaceRoster(true);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) => {
        const path = new URL(input, location.origin).pathname;
        if (path === "/api/v1/tasks") return Response.json({ tasks: activeTasks, counts: { open: 2, closed: 0, needs_you: 1 } });
        return Response.json({});
      }),
    );

    act(() => root.render(<InboxLinkTaskDialog open items={[prItem, chatItem]} onClose={() => {}} />));
    await flush();
    expect(document.querySelector('[data-testid="inbox-link-batch-notice"]')?.textContent).toContain("2");
    expect(document.querySelector('[data-testid="inbox-link-mode-section"]')).toBeNull();
  });

  it("renders suggested links as Possibly related instead of Already linked in Link mode", async () => {
    publishWorkspaceRoster(true);
    const suggestedItem: InboxItem = {
      ...chatItem,
      linked_tasks: [
        { id: taskID("task_existing_1"), title: "Existing linked task", phase: "working", via: "link", link_state: "suggested", source_kind: "judge", confidence: "medium" },
        { id: taskID("task_target_2"), title: "Ship release checklist", phase: "needs_you", via: "link", link_state: "confirmed", source_kind: "manual" },
      ],
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) => {
        const path = new URL(input, location.origin).pathname;
        if (path === "/api/v1/tasks") return Response.json({ tasks: activeTasks, counts: { open: 2, closed: 0, needs_you: 1 } });
        return Response.json({});
      }),
    );

    act(() => root.render(<InboxLinkTaskDialog open items={[suggestedItem]} onClose={() => {}} />));
    await flush();

    const options = [...document.querySelectorAll<HTMLButtonElement>('[data-testid="inbox-link-task-option"]')];
    expect(options).toHaveLength(2);
    expect(options[0]!.textContent).toContain("可能相关");
    expect(options[0]!.textContent).not.toContain("已关联");
    expect(options[1]!.textContent).toContain("已关联");
    expect(options[1]!.textContent).not.toContain("可能相关");
  });

  it("supports lazy Rebind mode via InboxTaskDialogsHost: disables source task, filters, handles error + success toast, and guards double-submit", async () => {
    publishWorkspaceRoster(true);
    const fromTask = { id: taskID("task_existing_1"), title: "Existing linked task", phase: "working" as const, via: "link" as const, link_state: "confirmed" as const };
    const calls: RecordedCall[] = [];
    let failFirst = true;
    let resolveSecond!: () => void;
    let rebindCount = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) => {
        const path = new URL(input, location.origin).pathname;
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ method: init?.method ?? "GET", path, manager: new Headers(init?.headers).get("X-Persona-Manager"), body });
        if (path === "/api/v1/tasks") return Response.json({ tasks: activeTasks, counts: { open: 2, closed: 0, needs_you: 1 } });
        if (path.endsWith("/rebind")) {
          rebindCount += 1;
          if (failFirst) {
            failFirst = false;
            return Response.json({ error: "target task not found" }, { status: 404 });
          }
          await new Promise<void>((r) => { resolveSecond = r; });
          return Response.json({ link: { id: "link_rebound", kind: "inbox_item", external_ref: `inbox:${prItem.id}`, role: "context", created_at: "", updated_at: "" } });
        }
        if (path.startsWith("/api/v1/inbox/")) return Response.json(prItem);
        return Response.json({});
      }),
    );

    act(() => {
      root.render(
        <>
          <InboxTaskDialogsHost />
          <Toasts />
        </>,
      );
    });
    expect(document.querySelector('[data-testid="inbox-link-task-dialog"]')).toBeNull();

    const onDone = vi.fn();
    act(() => openRebindTaskDialog(prItem, fromTask, { manager: "assistant", done: onDone }));
    await flush(12);

    const dialog = document.querySelector('[data-testid="inbox-link-task-dialog"]');
    expect(dialog?.getAttribute("data-dialog-mode")).toBe("rebind");
    expect(document.querySelector('[data-testid="inbox-rebind-source-notice"]')?.textContent).toContain("Existing linked task");
    // Static/entity mode selector and mark_done/forward_once toggles are hidden in rebind mode.
    expect(document.querySelector('[data-testid="inbox-link-mode-section"]')).toBeNull();
    expect(document.querySelector('[data-testid="inbox-link-mark-done"]')).toBeNull();
    expect(document.querySelector('[data-testid="inbox-link-forward-once"]')).toBeNull();

    const options = [...document.querySelectorAll<HTMLButtonElement>('[data-testid="inbox-link-task-option"]')];
    expect(options[0]!.dataset.rebindCurrent).toBe("true");
    expect(options[0]!.disabled).toBe(true);
    expect(options[0]!.textContent).toContain("当前关联");
    const submitBtn = document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')!;
    expect(submitBtn.disabled).toBe(true);

    // Clicking disabled current task does not enable submit.
    act(() => options[0]!.click());
    expect(submitBtn.disabled).toBe(true);

    // Search filters to target task; pick target task.
    act(() => setInputValue(document.querySelector<HTMLInputElement>('[data-testid="inbox-link-task-search"]')!, "Ship"));
    await flush();
    const filtered = document.querySelectorAll<HTMLButtonElement>('[data-testid="inbox-link-task-option"]');
    expect(filtered).toHaveLength(1);
    act(() => filtered[0]!.click());
    await flush();
    expect(submitBtn.disabled).toBe(false);

    // First submit fails -> shows inline error + failure toast, dialog stays open.
    await act(async () => submitBtn.click());
    await flush();
    expect(document.querySelector('[data-testid="inbox-link-error"]')?.textContent).toContain("target task not found");
    expect(document.body.textContent).toContain("无法改绑任务关联。");
    expect(document.body.textContent).toContain("target task not found");
    expect(onDone).not.toHaveBeenCalled();

    // Second submit with synchronous double-click only sends one request, refreshes item, shows ok toast, closes dialog.
    act(() => {
      submitBtn.click();
      submitBtn.click();
    });
    expect(rebindCount).toBe(2);
    await act(async () => {
      resolveSecond();
      await Promise.resolve();
    });
    await flush();

    const rebindCalls = calls.filter((c) => c.method === "POST" && c.path.endsWith("/rebind"));
    expect(rebindCalls).toHaveLength(2);
    expect(rebindCalls[1]).toEqual({
      method: "POST",
      path: "/api/v1/tasks/task_existing_1/inbox-items/github%3Anwverse%2Fpersona%2322810/rebind",
      manager: "assistant",
      body: { to_task_id: "task_target_2" },
    });
    expect(calls.some((c) => c.method === "GET" && c.path === "/api/v1/inbox/github:nwverse%2Fpersona%2322810")).toBe(true);
    expect(document.body.textContent).toContain("已改绑到「Ship release checklist」");
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it("shows no-other-active-tasks hint in Rebind mode when only the source task is active", async () => {
    publishWorkspaceRoster(true);
    const fromTask = { id: taskID("task_existing_1"), title: "Existing linked task", phase: "working" as const, via: "link" as const, link_state: "suggested" as const };
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) => {
        const path = new URL(input, location.origin).pathname;
        if (path === "/api/v1/tasks") return Response.json({ tasks: [activeTasks[0]], counts: { open: 1, closed: 0, needs_you: 0 } });
        return Response.json({});
      }),
    );

    act(() => root.render(<InboxLinkTaskDialog open items={[prItem]} rebindFrom={fromTask} onClose={() => {}} />));
    await flush();

    const option = document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-option"]')!;
    expect(option.disabled).toBe(true);
    // When rebinding away from a suggested link, pill says "可能相关" rather than "当前关联".
    expect(option.textContent).toContain("可能相关");
    expect(document.querySelector('[data-testid="inbox-rebind-no-other-tasks"]')?.textContent).toContain("暂无其他可改绑的活跃任务");
    expect(document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')?.disabled).toBe(true);
  });

  it("resets dialog state when switching Link <-> Rebind and closing/reopening on the same host", async () => {
    publishWorkspaceRoster(true);
    const fromTask = { id: taskID("task_existing_1"), title: "Existing linked task", phase: "working" as const, via: "link" as const, link_state: "confirmed" as const };
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string) => {
        const path = new URL(input, location.origin).pathname;
        if (path === "/api/v1/tasks") return Response.json({ tasks: activeTasks, counts: { open: 2, closed: 0, needs_you: 1 } });
        return Response.json({});
      }),
    );

    act(() => root.render(<InboxTaskDialogsHost />));
    act(() => openLinkTaskDialog([prItem]));
    await flush(10);
    expect(document.querySelector('[data-testid="inbox-link-task-dialog"]')?.getAttribute("data-dialog-mode")).toBe("link");

    // Enter query and select task in Link mode.
    act(() => setInputValue(document.querySelector<HTMLInputElement>('[data-testid="inbox-link-task-search"]')!, "Ship"));
    await flush();
    act(() => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-option"]')!.click());
    await flush();
    expect(document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')?.disabled).toBe(false);

    // Switch directly to Rebind mode on the same host -> query and selection reset.
    const staleOnDone = vi.fn();
    act(() => openRebindTaskDialog(prItem, fromTask, { manager: "assistant", done: staleOnDone }));
    await flush(10);
    expect(document.querySelector('[data-testid="inbox-link-task-dialog"]')?.getAttribute("data-dialog-mode")).toBe("rebind");
    expect(document.querySelector<HTMLInputElement>('[data-testid="inbox-link-task-search"]')?.value).toBe("");
    expect(document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')?.disabled).toBe(true);

    // Close and reopen in Link mode -> clean initial state again.
    act(() => closeInboxTaskDialogs());
    await flush();
    act(() => openLinkTaskDialog([chatItem]));
    await flush(10);
    expect(document.querySelector('[data-testid="inbox-link-task-dialog"]')?.getAttribute("data-dialog-mode")).toBe("link");
    expect(document.querySelector<HTMLInputElement>('[data-testid="inbox-link-task-search"]')?.value).toBe("");
    expect(document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')?.disabled).toBe(true);
  });

  it("shows refresh_links_failed toast, runs onDone, and closes when Rebind commits but refreshInboxItem fails", async () => {
    publishWorkspaceRoster(true);
    const fromTask = { id: taskID("task_existing_1"), title: "Existing linked task", phase: "working" as const, via: "link" as const, link_state: "confirmed" as const };
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) => {
        const path = new URL(input, location.origin).pathname;
        if (path === "/api/v1/tasks") return Response.json({ tasks: activeTasks, counts: { open: 2, closed: 0, needs_you: 1 } });
        if (init?.method === "POST" && path.endsWith("/rebind")) {
          return Response.json({ link: { id: "lnk_rebound", kind: "inbox_item", external_ref: `inbox:${prItem.id}`, role: "context", created_at: "", updated_at: "" } });
        }
        if (path.startsWith("/api/v1/inbox/")) {
          return Response.json({ error: "hub reload failed" }, { status: 503 });
        }
        return Response.json({});
      }),
    );

    const onDone = vi.fn();
    const onClose = vi.fn();
    act(() => {
      root.render(
        <>
          <InboxLinkTaskDialog open items={[prItem]} rebindFrom={fromTask} onDone={onDone} onClose={onClose} />
          <Toasts />
        </>,
      );
    });
    await flush();

    act(() => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-option"][data-task-id="task_target_2"]')!.click());
    await flush();
    await act(async () => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')!.click());
    await flush();

    expect(document.body.textContent).toContain("无法刷新关联内容。");
    expect(document.body.textContent).toContain("hub reload failed");
    expect(onDone).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("does not close or pollute a newly switched dialog when an older in-flight Rebind finishes", async () => {
    publishWorkspaceRoster(true);
    const fromTask = { id: taskID("task_existing_1"), title: "Existing linked task", phase: "working" as const, via: "link" as const, link_state: "confirmed" as const };
    let resolveStaleRebind!: () => void;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) => {
        const path = new URL(input, location.origin).pathname;
        if (path === "/api/v1/tasks") return Response.json({ tasks: activeTasks, counts: { open: 2, closed: 0, needs_you: 1 } });
        if (init?.method === "POST" && path.endsWith("/rebind")) {
          await new Promise<void>((r) => { resolveStaleRebind = r; });
          return Response.json({ link: { id: "lnk_stale", kind: "inbox_item", external_ref: `inbox:${prItem.id}`, role: "context", created_at: "", updated_at: "" } });
        }
        if (path.startsWith("/api/v1/inbox/")) return Response.json(prItem);
        return Response.json({});
      }),
    );

    act(() => {
      root.render(
        <>
          <InboxTaskDialogsHost />
          <Toasts />
        </>,
      );
    });
    const staleOnDone = vi.fn();
    act(() => openRebindTaskDialog(prItem, fromTask, { manager: "assistant", done: staleOnDone }));
    await flush(10);

    // Start in-flight Rebind on prItem.
    act(() => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-option"][data-task-id="task_target_2"]')!.click());
    await flush();
    act(() => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')!.click());
    await flush();

    // Imperatively switch host to a new Link dialog for chatItem while stale Rebind is still in flight.
    act(() => openLinkTaskDialog([chatItem]));
    await flush(10);
    expect(document.querySelector('[data-testid="inbox-link-task-dialog"]')?.getAttribute("data-dialog-mode")).toBe("link");

    // Stale Rebind completes -> must NOT close the newly opened chatItem dialog or set stale errors/busy.
    await act(async () => {
      resolveStaleRebind();
      await Promise.resolve();
    });
    await flush(10);
    const liveDialog = document.querySelector('[data-testid="inbox-link-task-dialog"]');
    expect(liveDialog).not.toBeNull();
    expect(liveDialog?.getAttribute("data-dialog-mode")).toBe("link");
    expect(staleOnDone).not.toHaveBeenCalled();
    expect(document.querySelector('[data-testid="inbox-link-error"]')).toBeNull();
    // New dialog remains interactive (can select task and enable submit).
    act(() => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-option"][data-task-id="task_target_2"]')!.click());
    await flush();
    expect(document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')?.disabled).toBe(false);
  });

  it("allows rebinding onto a task carrying a suggested/confirmed pill and disables submit when search hides the selection", async () => {
    publishWorkspaceRoster(true);
    const multiTasks = [
      ...activeTasks,
      { id: taskID("task_confirmed_3"), manager: taskManagerID("assistant"), title: "Confirmed sibling task", phase: "idle", updated_at: "2026-12-05T00:00:00Z" },
    ];
    const multiLinkItem: InboxItem = {
      ...prItem,
      linked_tasks: [
        { id: taskID("task_existing_1"), title: "Existing linked task", phase: "working", via: "link", link_state: "confirmed" },
        { id: taskID("task_target_2"), title: "Ship release checklist", phase: "needs_you", via: "link", link_state: "suggested" },
        { id: taskID("task_confirmed_3"), title: "Confirmed sibling task", phase: "idle", via: "link", link_state: "confirmed" },
      ],
    };
    const fromTask = multiLinkItem.linked_tasks![0]!;
    const calls: RecordedCall[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) => {
        const path = new URL(input, location.origin).pathname;
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ method: init?.method ?? "GET", path, manager: new Headers(init?.headers).get("X-Persona-Manager"), body });
        if (path === "/api/v1/tasks") return Response.json({ tasks: multiTasks, counts: { open: 3, closed: 0, needs_you: 1 } });
        if (init?.method === "POST" && path.endsWith("/rebind")) {
          return Response.json({ link: { id: "lnk_rebound", kind: "inbox_item", external_ref: `inbox:${multiLinkItem.id}`, role: "context", created_at: "", updated_at: "" } });
        }
        if (path.startsWith("/api/v1/inbox/")) return Response.json(multiLinkItem);
        return Response.json({});
      }),
    );

    const onClose = vi.fn();
    act(() => root.render(<InboxLinkTaskDialog open items={[multiLinkItem]} rebindFrom={fromTask} onClose={onClose} />));
    await flush();

    const suggestedOpt = document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-option"][data-task-id="task_target_2"]')!;
    const confirmedOpt = document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-option"][data-task-id="task_confirmed_3"]')!;
    expect(suggestedOpt.textContent).toContain("可能相关");
    expect(confirmedOpt.textContent).toContain("已关联");

    // Pick task_target_2 -> submit enabled.
    act(() => suggestedOpt.click());
    await flush();
    const submitBtn = document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')!;
    expect(submitBtn.disabled).toBe(false);

    // Search filters out task_target_2 -> submit MUST disable so hidden selection cannot be submitted.
    const search = document.querySelector<HTMLInputElement>('[data-testid="inbox-link-task-search"]')!;
    act(() => setInputValue(search, "Confirmed sibling"));
    await flush();
    expect(submitBtn.disabled).toBe(true);

    // Pick visible confirmed sibling task -> submit enabled and succeeds.
    act(() => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-option"][data-task-id="task_confirmed_3"]')!.click());
    await flush();
    expect(submitBtn.disabled).toBe(false);
    await act(async () => submitBtn.click());
    await flush();

    expect(calls.find((c) => c.method === "POST" && c.path.endsWith("/rebind"))?.body).toEqual({
      to_task_id: "task_confirmed_3",
    });
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

describe("InboxCreateTaskDialog (#22810 P4-20d)", () => {
  it("prefills title/notes, exposes optional task-workspace placement and entity follow-up, and opens /tasks/:id from toast", async () => {
    publishWorkspaceRoster(true);
    const calls: RecordedCall[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) => {
        const path = new URL(input, location.origin).pathname;
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ method: init?.method ?? "GET", path, manager: new Headers(init?.headers).get("X-Persona-Manager"), body });
        if (path === "/api/v1/modules/task-workspace/directions") {
          return Response.json({ directions: [{ id: "dir_release", name: "Release Train" }] });
        }
        if (path === "/api/v1/tasks") {
          return Response.json({
            tasks: [{ id: taskID("task_parent_1"), manager: taskManagerID("assistant"), title: "Epic: Inbox v2", phase: "working", updated_at: "" }],
            counts: { open: 1, closed: 0, needs_you: 0 },
          });
        }
        if (path === "/api/v1/tasks/from-inbox") {
          return Response.json({
            task: { id: "todo_created_99", manager: "assistant", title: "Fix Inbox task linking UI", notes: "PR #22810", created_at: "", updated_at: "", quiet: false },
            links: [{ id: "link_new" }],
            undo: { items: [{ id: prItem.id, version: prItem.version, archive_id: "arch_new" }] },
          });
        }
        if (path.startsWith("/api/v1/inbox/")) return Response.json(prItem);
        return Response.json({});
      }),
    );

    const onClose = vi.fn();
    act(() => {
      root.render(
        <>
          <InboxCreateTaskDialog open items={[prItem]} onClose={onClose} />
          <Toasts />
        </>,
      );
    });
    await flush();

    expect(document.querySelector<HTMLInputElement>('[data-testid="inbox-create-task-title"]')?.value).toBe("Fix Inbox task linking UI");
    expect(document.querySelector<HTMLTextAreaElement>('[data-testid="inbox-create-task-notes"]')?.value).toBe("PR #22810 ready for final UI review");
    expect(document.querySelector('[data-testid="inbox-create-task-placement"]')).not.toBeNull();
    expect(document.querySelector<HTMLInputElement>('[data-testid="inbox-create-bind-entity"]')?.checked).toBe(true);
    expect(document.querySelector('[data-testid="inbox-create-route-hint"]')?.getAttribute("data-delivery-route")).toBe("agent_if_live");

    // Pick optional direction & parent task
    act(() => setSelectValue(document.querySelector<HTMLSelectElement>('[data-testid="inbox-create-task-direction"]')!, "dir_release"));
    act(() => setSelectValue(document.querySelector<HTMLSelectElement>('[data-testid="inbox-create-task-parent"]')!, "task_parent_1"));
    await flush();

    await act(async () => document.querySelector<HTMLButtonElement>('[data-testid="inbox-create-task-submit"]')!.click());
    await flush();

    const createCall = calls.find((c) => c.method === "POST" && c.path === "/api/v1/tasks/from-inbox");
    expect(createCall?.body).toEqual({
      items: [{ id: prItem.id, version: prItem.version }],
      title: "Fix Inbox task linking UI",
      notes: "PR #22810 ready for final UI review",
      direction_id: "dir_release",
      part_of: "task_parent_1",
      mark_done: true,
      bind_entity: prItem.external_entities![0]!.ref,
    });
    expect(onClose).toHaveBeenCalled();

    // Toast offers direct link to /tasks/todo_created_99
    const openBtn = [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "查看任务");
    expect(openBtn).toBeDefined();
    act(() => openBtn!.click());
    expect(location.pathname).toBe("/tasks/todo_created_99");
  });

  it("hides workspace placement when task-workspace is disabled", async () => {
    publishWorkspaceRoster(false);
    act(() => root.render(<InboxCreateTaskDialog open items={[chatItem]} onClose={() => {}} />));
    await flush();
    expect(document.querySelector('[data-testid="inbox-create-task-placement"]')).toBeNull();
    expect(document.querySelector<HTMLInputElement>('[data-testid="inbox-create-bind-entity"]')?.checked).toBe(false);
  });

  it("keeps InboxTaskDialogsHost lazy until opened", () => {
    act(() => root.render(<InboxTaskDialogsHost />));
    expect(document.querySelector('[data-testid="inbox-link-task-dialog"]')).toBeNull();
    expect(document.querySelector('[data-testid="inbox-create-task-dialog"]')).toBeNull();
  });

  it("displays concrete entity identity, mail icon, grouping hint, and forwards label/detail on bind (#24225 P4-24b)", async () => {
    publishWorkspaceRoster(true);
    const mailItem: InboxItem = {
      id: "mail:work:7f4a2c8e9b10:88",
      manager: "assistant",
      source: "mail",
      kind: "mail",
      account: "work",
      account_name: "work@example.com",
      title: "Re: Q3 Roadmap Review",
      sender: "Alice Chen",
      preview: "Please confirm the rollout dates.",
      summary: "Alice asked to confirm Q3 rollout dates.",
      count: 1,
      version: "v-mail-1",
      tier: "action",
      mail: { account_id: "work", mailbox: "INBOX", uids: [88], from: { name: "Alice Chen", email: "alice@example.com" }, thread: "7f4a2c8e9b10" },
      external_entities: [
        {
          ref: {
            provider: "mail",
            channel: "work@example.com",
            container: { kind: "mailbox", id: "INBOX" },
            item: { kind: "thread", id: "7f4a2c8e9b10" },
          },
          kind: "thread",
          label: "邮件会话",
          name: "Q3 Roadmap Review",
          detail: "work@example.com · INBOX",
          default_bind: false,
          delivery_route: "supervisor_first",
        },
      ],
    };
    const larkTopicAndChatItem: InboxItem = {
      id: "lark:oc_release:500",
      manager: "assistant",
      source: "lark",
      kind: "mention",
      account: "feishu",
      account_name: "Feishu Work",
      title: "发布窗口确认",
      where: "Release Team",
      sender: "Bob",
      preview: "是否推迟到周四发布？",
      summary: "确认本周发布窗口。",
      count: 3,
      version: "v-lark-1",
      tier: "action",
      lark: { feed_id: "oc_release", is_group: true, is_topic: true },
      external_entities: [
        {
          ref: {
            provider: "lark",
            container: { kind: "chat", id: "oc_release" },
            item: { kind: "thread", id: "omt_500" },
          },
          kind: "thread",
          label: "话题",
          name: "发布窗口确认",
          detail: "Release Team",
          default_bind: false,
          delivery_route: "supervisor_first",
        },
        {
          ref: {
            provider: "lark",
            container: { kind: "chat", id: "oc_release" },
          },
          kind: "chat",
          label: "聊天",
          name: "Release Team",
          detail: "Feishu Work",
          default_bind: false,
          delivery_route: "supervisor_first",
        },
      ],
    };

    const activeTasks = [
      { id: taskID("task_target_2"), manager: taskManagerID("assistant"), title: "Ship Q3 roadmap", phase: "working", updated_at: "2026-12-06T00:00:00Z" },
    ];
    const calls: RecordedCall[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: string, init?: RequestInit) => {
        const path = new URL(input, location.origin).pathname;
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ method: init?.method ?? "GET", path, manager: new Headers(init?.headers).get("X-Persona-Manager"), body });
        if (path === "/api/v1/tasks") return Response.json({ tasks: activeTasks, counts: { open: 1, closed: 0, needs_you: 0 } });
        if (path === "/api/v1/tasks/task_target_2/inbox-entity-binding") return Response.json({ binding: { id: "bind_mail_1" }, link: { id: "link_b1" } });
        if (path === "/api/v1/tasks/task_target_2/inbox-items") return Response.json({ links: [{ id: "link_i1" }] });
        if (path.startsWith("/api/v1/inbox/")) return Response.json(mailItem);
        return Response.json({});
      }),
    );

    // 1. Mail thread in InboxLinkTaskDialog: source bar, mail icon, concrete subject + type badge + account detail + grouping hint + bind payload
    act(() => root.render(<InboxLinkTaskDialog open items={[mailItem]} onClose={() => {}} />));
    await flush();

    const sourceBar = document.querySelector<HTMLElement>('[data-testid="inbox-link-source-bar"]');
    expect(sourceBar?.getAttribute("data-source-icon")).toBe("mail");
    expect(sourceBar?.textContent).toContain("Re: Q3 Roadmap Review");
    expect(sourceBar?.textContent).toContain("Alice Chen · work@example.com");

    act(() => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-mode-entity"]')!.click());
    await flush();

    const summary = document.querySelector<HTMLElement>('[data-testid="inbox-link-entity-summary"]');
    expect(summary?.getAttribute("data-entity-icon")).toBe("mail");
    expect(document.querySelector('[data-testid="inbox-link-entity-name"]')?.textContent).toBe("Q3 Roadmap Review");
    expect(document.querySelector('[data-testid="inbox-link-entity-type"]')?.textContent).toBe("邮件会话");
    expect(document.querySelector('[data-testid="inbox-link-entity-detail"]')?.textContent).toBe("work@example.com · INBOX");
    expect(document.querySelector('[data-testid="inbox-link-mail-grouping-hint"]')?.textContent).toContain("规范化主题自动归组");

    act(() => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-option"]')!.click());
    await flush();
    await act(async () => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')!.click());
    await flush();

    const mailBindCall = calls.find((c) => c.method === "POST" && c.path === "/api/v1/tasks/task_target_2/inbox-entity-binding");
    expect(mailBindCall?.body).toEqual({
      external_ref: mailItem.external_entities![0]!.ref,
      label: "Q3 Roadmap Review",
      detail: "work@example.com · INBOX",
    });

    // 2. Lark dual granularity (topic + chat) in InboxLinkTaskDialog: localized badges (no raw "thread"/"chat" kind enum), switches payload
    calls.length = 0;
    act(() => root.render(<InboxLinkTaskDialog open items={[larkTopicAndChatItem]} onClose={() => {}} />));
    await flush();
    act(() => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-mode-entity"]')!.click());
    await flush();

    const choices = [...document.querySelectorAll<HTMLButtonElement>('[data-testid="inbox-link-entity-choice"]')];
    expect(choices).toHaveLength(2);
    expect(choices[0]!.textContent).toContain("发布窗口确认");
    expect(choices[0]!.textContent).toContain("话题");
    expect(choices[0]!.textContent).toContain("Release Team");
    expect(choices[0]!.textContent).not.toContain("thread");
    expect(choices[1]!.textContent).toContain("Release Team");
    expect(choices[1]!.textContent).toContain("聊天");
    expect(choices[1]!.textContent).toContain("Feishu Work");
    expect(document.querySelector('[data-testid="inbox-link-mail-grouping-hint"]')).toBeNull();

    // Switch to whole chat choice and submit
    act(() => choices[1]!.click());
    act(() => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-option"]')!.click());
    await flush();
    await act(async () => document.querySelector<HTMLButtonElement>('[data-testid="inbox-link-task-submit"]')!.click());
    await flush();

    const larkBindCall = calls.find((c) => c.method === "POST" && c.path === "/api/v1/tasks/task_target_2/inbox-entity-binding");
    expect(larkBindCall?.body).toEqual({
      external_ref: larkTopicAndChatItem.external_entities![1]!.ref,
      label: "Release Team",
      detail: "Feishu Work",
    });

    // 3. Legacy hub item without name/detail falls back cleanly with no duplicate badge or detail line
    calls.length = 0;
    act(() => root.render(<InboxLinkTaskDialog open items={[prItem]} onClose={() => {}} />));
    await flush();
    expect(document.querySelector('[data-testid="inbox-link-entity-name"]')?.textContent).toBe("nwverse/persona#22810");
    expect(document.querySelector('[data-testid="inbox-link-entity-type"]')).toBeNull();
    expect(document.querySelector('[data-testid="inbox-link-entity-detail"]')).toBeNull();

    // 4. InboxCreateTaskDialog shows matching concrete entity info & mail grouping hint
    act(() => root.render(<InboxCreateTaskDialog open items={[mailItem]} onClose={() => {}} />));
    await flush();
    expect(document.querySelector('[data-testid="inbox-create-source-bar"]')?.textContent).toContain("Alice Chen · work@example.com");
    act(() => document.querySelector<HTMLInputElement>('[data-testid="inbox-create-bind-entity"]')!.click());
    await flush();
    expect(document.querySelector('[data-testid="inbox-create-entity-summary"]')?.getAttribute("data-entity-icon")).toBe("mail");
    expect(document.querySelector('[data-testid="inbox-create-entity-name"]')?.textContent).toBe("Q3 Roadmap Review");
    expect(document.querySelector('[data-testid="inbox-create-entity-type"]')?.textContent).toBe("邮件会话");
    expect(document.querySelector('[data-testid="inbox-create-entity-detail"]')?.textContent).toBe("work@example.com · INBOX");
    expect(document.querySelector('[data-testid="inbox-create-mail-grouping-hint"]')).not.toBeNull();
  });
});
