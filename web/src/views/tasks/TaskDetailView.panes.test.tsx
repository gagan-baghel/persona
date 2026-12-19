// @vitest-environment jsdom
// The Tasks page's three panes (#30043): beside the task detail, the selected task's Agent session; a toggle beside
// each pane folds it, one of the two always stays, the detail folds first when there is no room, the linked-Agent rows
// show their session here, and a task with no Agent lists its subtasks or offers the detail's own hand-off.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PanelChrome } from "../shell/chat/ChatView";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
});

vi.mock("../../features/tasks/lazy-task-dialog", () => ({
  HandoverDialog: Object.assign(
    ({ open, todo }: { open: boolean; todo: { id: string } }) => (open ? <div data-testid="handover-dialog">{todo.id}</div> : null),
    { preload: () => Promise.resolve() },
  ),
}));
// the session pane's chat: the real one is the session page's ChatView (its own tests cover what it draws and that it
// counts as seen); here it shows what the pane hands it
vi.mock("../shell/chat/ChatView", async (original) => ({
  ...(await original<typeof import("../shell/chat/ChatView")>()),
  ChatView: ({ mid, sid, panel }: { mid: string; sid: string; panel: PanelChrome }) => (
    <div data-testid="pane-chat" data-session={`${mid}/${sid}`}>
      <div data-testid="pane-chat-lead">{panel.lead}</div>
      <div data-testid="pane-chat-eyebrow">{panel.eyebrow}</div>
      {panel.openPage}
    </div>
  ),
}));

import { t } from "../../i18n";
import { clearTaskCache, taskID, taskManagerID, type TaskDetailsResponse } from "../../features/tasks";
import { settleRosterDefault } from "../../lib/manager-choice";
import { setRoster } from "../../lib/managers";
import { applyCompleteSessions, patchAssistant, refreshTodos } from "../../lib/store";
import type { Session } from "../../lib/types";
import { TaskDetailView } from "./TaskDetailView";
import {
  resetTaskPanesForTest,
  resolveTaskPanes,
  TASKS_DETAIL_FOLDED_KEY,
  TASKS_DETAIL_MIN,
  TASKS_SESSION_MIN,
  useTaskPanePrefs,
} from "./tasks-session-layout";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const flush = async (times = 10) => {
  for (let i = 0; i < times; i++) await act(async () => { await Promise.resolve(); });
};

const AT = "2026-12-05T00:00:00Z";
const session = (sid: string, state: NonNullable<Session["state"]>): Session => ({ machine_id: "m1", session_id: sid, title: `Session ${sid}`, cwd: "/code", status: state, state, updated_at: AT });

let host: HTMLDivElement;
let root: Root;
let opened: Array<{ id: string; manager?: string }>;
let railToggles: number;

beforeEach(() => {
  localStorage.clear();
  resetTaskPanesForTest();
  clearTaskCache();
  settleRosterDefault();
  setRoster({ default: "assistant", managers: [{ id: "assistant", name: "Home", online: true, tasks_contracts_v1: true }] });
  opened = [];
  railToggles = 0;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  setRoster(null);
  clearTaskCache();
  localStorage.clear();
  resetTaskPanesForTest();
  vi.unstubAllGlobals();
});

/** The page's part: the layout for a room right of the tree, following the stored choices. */
function Page({ room, narrow = false }: { room: number; narrow?: boolean }) {
  const prefs = useTaskPanePrefs();
  const panes = resolveTaskPanes({ narrow, room, prefs });
  return (
    <TaskDetailView
      taskId="todo_p"
      manager="assistant"
      canWrite
      panes={panes}
      onToggleRail={() => { railToggles++; }}
      onOpenTask={(id, manager) => opened.push({ id, manager })}
    />
  );
}

async function render(over: Partial<TaskDetailsResponse["task"]>, { room = 1400, narrow = false, todos = [] as unknown[] } = {}) {
  vi.stubGlobal("fetch", vi.fn(async (input: string) => {
    const url = new URL(input, location.origin);
    if (url.pathname === "/api/v1/tasks/todo_p") {
      const detail: TaskDetailsResponse = {
        task: {
          id: taskID("todo_p"), manager: taskManagerID("assistant"), title: "Plan the launch", notes: "", phase: "idle",
          created_at: AT, updated_at: AT, done_at: null, quiet: false, agents: [], ...over,
        },
        criteria: [], rounds: [], decisions: [], links: [], gates: [], handoffs: [],
      };
      return Response.json(detail);
    }
    if (url.pathname === "/api/v1/tasks/todo_p/timeline") return Response.json({ id: "todo_p", manager: "assistant", events: [] });
    if (url.pathname.includes("/todos")) return Response.json({ todos });
    return Response.json({});
  }));
  if (todos.length) await act(async () => { await refreshTodos({ invalidate: true }); });
  await act(async () => root.render(<Page room={room} narrow={narrow} />));
  await flush();
}

const q = <T extends Element = HTMLElement>(testId: string) => host.querySelector<T & HTMLElement>(`[data-testid="${testId}"]`);
const detailPane = () => host.querySelector<HTMLElement>(".tasks-panes-detail")!;
const shownSession = () => q("pane-chat")?.getAttribute("data-session");

const twoAgents = {
  phase: "working" as const,
  agents: [
    { machine_id: "m1", session_id: "s1", linked_at: AT },
    { machine_id: "m1", session_id: "s2", linked_at: AT },
  ],
};

describe("the session pane", () => {
  beforeEach(() => {
    applyCompleteSessions([session("s1", "working"), session("s2", "needs_you")], [], {
      assistant: { manager: "assistant", machine_id: "m1", conversations: [], task_detail_tabs: false },
    });
  });

  it.each([true, false])("closes the tabbed conversation without unlinking (with Agent: %s)", async (active) => {
    patchAssistant({ task_detail_tabs: true });
    await render(active ? twoAgents : {});
    const close = q("tasks-session-close")!;
    expect(close.getAttribute("aria-label")).toBe(t("tasks-core.session_pane_close"));
    expect(close.title).toBe(t("tasks-core.session_pane_close"));
    await act(async () => close.click());
    expect(q("tasks-session-pane")).toBeNull();
    expect(detailPane().hidden).toBe(false);
  });

  it("only unlinks the selected Agent after confirmation", async () => {
    patchAssistant({ task_detail_tabs: true });
    await render(twoAgents);
    const unlink = host.querySelector<HTMLButtonElement>(`[title="${t("tasks-core.agent_unbind")}"]`)!;
    const deletes = () => vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === "DELETE");
    await act(async () => unlink.click());
    expect(deletes()).toHaveLength(0);
    const dialog = document.querySelector('[role="dialog"]')!;
    expect(dialog.textContent).toContain("Session s1");
    await act(async () => [...dialog.querySelectorAll("button")].find(b => b.textContent === t("tasks-core.cancel"))!.click());
    expect(deletes()).toHaveLength(0);
    await act(async () => unlink.click());
    await act(async () => document.querySelector<HTMLButtonElement>('[data-testid="task-confirm-unlink"]')!.click());
    await flush();
    expect(deletes()).toHaveLength(1);
    expect(String(deletes()[0][0])).toContain("/tasks/todo_p/agents/m1/s1");
  });

  it("shows the task's primary Agent beside the detail, with no Open button over the detail", async () => {
    await render(twoAgents);
    expect(q("tasks-panes")?.getAttribute("data-detail")).toBe("open");
    expect(q("tasks-panes")?.getAttribute("data-session")).toBe("open");
    // the one that needs the owner comes first, as the header's Open did
    expect(shownSession()).toBe("m1/s2");
    expect(q("task-open-active-agent")).toBeNull();
    expect(q("tasks-session-open-page")).not.toBeNull();
    expect(q("tasks-session-close")).toBeNull();
    // both linked rows say Show here and the shown one is marked
    const rows = [...host.querySelectorAll<HTMLElement>('[data-testid="task-agent-row"]')];
    expect(rows.map((row) => row.querySelector('[data-testid="task-agent-show-here"]')?.textContent)).toEqual([t("tasks-core.agent_show_here"), t("tasks-core.agent_show_here")]);
    expect(rows.map((row) => row.getAttribute("data-shown"))).toEqual([null, "true"]);
  });

  it("switches to the row picked with Show here, and keeps that pick when the task comes back", async () => {
    await render(twoAgents);
    const first = host.querySelectorAll<HTMLElement>('[data-testid="task-agent-row"]')[0];
    act(() => first.querySelector<HTMLButtonElement>('[data-testid="task-agent-show-here"]')!.click());
    expect(shownSession()).toBe("m1/s1");
    expect(first.getAttribute("data-shown")).toBe("true");
    // the task again (a new detail view, the page still open): the pick holds
    act(() => root.unmount());
    root = createRoot(host);
    act(() => root.render(<Page room={1400} />));
    await flush();
    expect(shownSession()).toBe("m1/s1");
  });

  it("folds with the toggle at the detail's right end, which then carries the Agent's state", async () => {
    await render(twoAgents);
    const toggle = q<HTMLButtonElement>("tasks-toggle-session")!;
    expect(toggle.getAttribute("aria-pressed")).toBe("false");
    expect(q("tasks-toggle-session-dot")).toBeNull();
    act(() => toggle.click());
    expect(q("tasks-session-pane")).toBeNull();
    expect(q("tasks-toggle-session")?.getAttribute("aria-pressed")).toBe("true");
    expect(q("tasks-toggle-session-dot")?.getAttribute("data-state")).toBe("needs_you");
    // folded, Show here brings it back with that Agent
    const first = host.querySelectorAll<HTMLElement>('[data-testid="task-agent-row"]')[0];
    act(() => first.querySelector<HTMLButtonElement>('[data-testid="task-agent-show-here"]')!.click());
    expect(shownSession()).toBe("m1/s1");
  });

  it("folds the detail with the toggle at the session's left end; the session then names the task and takes the tree's toggle", async () => {
    await render(twoAgents);
    const lead = () => q("pane-chat-lead")!;
    expect(lead().querySelector('[data-testid="tasks-toggle-rail"]')).toBeNull();
    act(() => lead().querySelector<HTMLButtonElement>('[data-testid="tasks-toggle-detail"]')!.click());
    expect(detailPane().hidden).toBe(true);
    expect(localStorage.getItem(TASKS_DETAIL_FOLDED_KEY)).toBe("1");
    expect(q("tasks-session-task")?.textContent).toContain("Plan the launch");
    // the only pane left offers no toggle folding itself (the session's sits in the hidden detail)
    expect(detailPane().contains(q("tasks-toggle-session"))).toBe(true);
    act(() => lead().querySelector<HTMLButtonElement>('[data-testid="tasks-toggle-rail"]')!.click());
    expect(railToggles).toBe(1);
    // the task's name brings the detail back
    act(() => q<HTMLButtonElement>("tasks-session-task")!.click());
    expect(detailPane().hidden).toBe(false);
    expect(q("tasks-session-task")).toBeNull();
  });

  it("folds the detail first when both do not fit, without storing it, and brings it back in the session's place", async () => {
    await render(twoAgents, { room: TASKS_DETAIL_MIN + TASKS_SESSION_MIN - 40 });
    expect(detailPane().hidden).toBe(true);
    expect(shownSession()).toBe("m1/s2");
    expect(localStorage.getItem(TASKS_DETAIL_FOLDED_KEY)).toBeNull();
    act(() => q("pane-chat-lead")!.querySelector<HTMLButtonElement>('[data-testid="tasks-toggle-detail"]')!.click());
    expect(detailPane().hidden).toBe(false);
    expect(q("tasks-session-pane")).toBeNull();
  });

  it("is not there on a phone or a narrow window, where the detail keeps Open", async () => {
    await render(twoAgents, { narrow: true });
    expect(q("tasks-panes")).toBeNull();
    expect(q("tasks-toggle-session")).toBeNull();
    expect(q("task-open-active-agent")).not.toBeNull();
    expect(q("task-agent-show-here")).toBeNull();
  });
});

describe("a task with no Agent", () => {
  it("keeps the session pane, saying nobody works on it, with the detail's own hand-off", async () => {
    await render({});
    expect(q("tasks-session-pane")).not.toBeNull();
    expect(q("tasks-session-no-agent")?.textContent).toContain(t("tasks-core.session_pane_empty"));
    act(() => q<HTMLButtonElement>("tasks-session-hand-over")!.click());
    await flush();
    expect(q("handover-dialog")?.textContent).toBe("todo_p");
  });

  it("lists its subtasks, and a row selects that subtask", async () => {
    const child = { id: "todo_c", title: "Book the venue", part_of: "todo_p", manager: "assistant", created_at: AT, updated_at: AT, done_at: null };
    await render({}, { todos: [child] });
    const row = host.querySelector<HTMLButtonElement>('[data-testid="tasks-session-subtasks"] [data-task-panel-subtask="todo_c"]');
    expect(row?.textContent).toContain("Book the venue");
    act(() => row!.click());
    expect(opened).toEqual([{ id: "todo_c", manager: "assistant" }]);
  });
});
