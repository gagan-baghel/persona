// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { ApiError } from "../../lib/api";
import { assistantEntries } from "../../lib/assistant-entries";
import type { PlanTask, TaskPlan } from "../../lib/feed";
import { todoID } from "../../lib/ids-wire";
import { loadPages } from "../../lib/lazy-page";
import { pendingPlanCounts } from "../../lib/pending-plan-counts";
import { getState } from "../../lib/store";
import { resolveWorkGoalActions } from "../../lib/todo-detail-template";
import { activeSubtaskStatus, makeSessionLookup, todoStatus, type Todo } from "../../lib/todos";
import type { Session } from "../../lib/types";
import { boardRowStatus } from "../../features/tasks/board-row-status";

const startPlan = vi.fn(async (..._args: unknown[]): Promise<TaskPlan | undefined> => undefined);
const dismissPlan = vi.fn(async (..._args: unknown[]) => {});
const openTask = vi.fn((_id: string) => {});
const toast = vi.fn((..._args: unknown[]) => {});

vi.mock("../../lib/feed-actions", async (orig) => ({
  ...(await orig<typeof import("../../lib/feed-actions")>()),
  startPlan: (...args: unknown[]) => startPlan(...args),
  dismissPlan: (...args: unknown[]) => dismissPlan(...args),
}));
vi.mock("../../lib/handoff", async (orig) => ({
  ...(await orig<typeof import("../../lib/handoff")>()),
  openTask: (id: string) => openTask(id),
}));
vi.mock("../../ui/atoms", async (orig) => ({
  ...(await orig<typeof import("../../ui/atoms")>()),
  toast: (...args: unknown[]) => toast(...args),
}));

const { PlanCard } = await import("./Tasks");
beforeAll(() => loadPages(), 60_000);
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;

const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  startPlan.mockReset();
  dismissPlan.mockReset();
  openTask.mockReset();
  toast.mockReset();
  Object.assign(getState(), { machines: [{ id: "box", name: "Box" }], features: [] });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("plan start overlap notice", () => {
  it("shows warm amber legacy 409 banner with calm info toast and View original task + Don't start actions", async () => {
    const serverMessage = "This work may already be covered by “Fix parser edge cases”.";
    startPlan.mockRejectedValueOnce(new ApiError(409, serverMessage, {
      code: "plan_overlap",
      error: serverMessage,
      retryable: false,
      todo_id: "todo_existing_1",
      todo_title: "Fix parser edge cases",
      todo_url: "https://hub.example.com/todos/todo_existing_1",
    }));

    const task: PlanTask = { title: "Parser follow-up", prompt: "Fix parser", machine: "box", cwd: "/code/app" };
    const plan: TaskPlan = { id: "plan-overlap-1", state: "open", conversation: "conv-1", tasks: [task] };
    await act(async () => { root.render(<PlanCard plan={plan} />); });
    await flush();

    const startBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === t("assistant-tasks.plan_start"));
    expect(startBtn).toBeTruthy();
    await act(async () => { startBtn!.click(); });
    await flush();

    expect(toast).toHaveBeenCalledTimes(1);
    const [toastText, toastTone, toastAction] = toast.mock.calls[0] as [string, string, { label: string; run: () => void }];
    expect(toastText).toBe(serverMessage);
    expect(toastText).not.toContain("todo_");
    expect(toastText).not.toContain("agent_send");
    expect(toastTone).toBe("info");
    expect(toastAction?.label).toBe(t("assistant-tasks.plan_overlap_open"));
    toastAction.run();
    expect(openTask).toHaveBeenCalledWith("todo_existing_1");

    const inlineNotice = host.querySelector<HTMLElement>("[data-plan-overlap]");
    expect(inlineNotice?.textContent).toContain(serverMessage);
    expect(inlineNotice?.className).toContain("bg-orange-tint");
    expect(inlineNotice?.className).not.toContain("bg-red-tint");
    const openLink = host.querySelector<HTMLButtonElement>("[data-plan-overlap-open]");
    expect(openLink?.textContent).toBe(t("assistant-tasks.plan_overlap_open"));
    await act(async () => { openLink!.click(); });
    expect(openTask).toHaveBeenCalledTimes(2);
    expect(openTask).toHaveBeenLastCalledWith("todo_existing_1");

    const dismissLink = host.querySelector<HTMLButtonElement>("[data-plan-overlap-dismiss]");
    expect(dismissLink).toBeTruthy();
    await act(async () => { dismissLink!.click(); });
    expect(dismissPlan).toHaveBeenCalledWith(plan);
  });

  it("collapses confirmed overlap in a 3-task plan and sends skip_indices for only that item", async () => {
    const t0: PlanTask = { title: "Fix 7 SSTD bugs", prompt: "Fix 7", machine: "box", cwd: "/code/app" };
    const t1: PlanTask = { title: "Fix SSTD-007 & 010", prompt: "Fix 007", machine: "box", cwd: "/code/app" };
    const t2: PlanTask = { title: "RFC+impl Err & Str", prompt: "RFC+impl", machine: "box", cwd: "/code/app" };
    const plan: TaskPlan = {
      id: "plan-partial-confirmed",
      state: "open",
      conversation: "conv-1",
      tasks: [t0, t1, t2],
      start: {
        reason: "start_authorization",
        remember: [1, 2],
        overlaps: [{
          task_index: 0,
          certainty: "confirmed",
          todo_id: todoID("todo_sstd_1"),
          todo_title: "Fix 7 SSTD bugs",
          todo_url: "/todos/todo_sstd_1",
          todo_state: "working",
        }],
      },
    };
    await act(async () => { root.render(<PlanCard plan={plan} />); });
    await flush();

    const collapsed = host.querySelector('[data-plan-task-covered="0"]');
    expect(collapsed).not.toBeNull();
    expect(collapsed?.textContent).toContain("Fix 7 SSTD bugs");
    expect(collapsed?.textContent).toContain(t("assistant-tasks.plan_covered_running"));
    const primary = host.querySelector<HTMLButtonElement>('[data-plan-actions] [data-testid="plan-primary"]')!;
    expect(primary.textContent).toBe(t("assistant-tasks.plan_start_remaining", { count: 2 }));

    await act(async () => { primary.click(); });
    await flush();
    expect(startPlan).toHaveBeenCalledTimes(1);
    expect(startPlan.mock.calls[0]?.[4]).toEqual({ skipIndices: [0] });
  });

  it("pre-skips suspected overlap in multi-task plan by default and allows 1-click Start anyway override", async () => {
    const t0: PlanTask = { title: "Fix 7 SSTD bugs", prompt: "Fix 7", machine: "box", cwd: "/code/app" };
    const t1: PlanTask = { title: "Fix SSTD-007 & 010", prompt: "Fix 007", machine: "box", cwd: "/code/app" };
    const t2: PlanTask = { title: "RFC+impl Err & Str", prompt: "RFC+impl", machine: "box", cwd: "/code/app" };
    const plan: TaskPlan = {
      id: "plan-partial-suspected",
      state: "open",
      conversation: "conv-1",
      tasks: [t0, t1, t2],
      start: {
        reason: "start_authorization",
        overlaps: [{
          task_index: 0,
          certainty: "suspected",
          todo_id: todoID("todo_sstd_susp"),
          todo_title: "Fix 7 SSTD bugs",
          todo_url: "/todos/todo_sstd_susp",
          todo_state: "working",
        }],
      },
    };
    await act(async () => { root.render(<PlanCard plan={plan} />); });
    await flush();

    const notice = host.querySelector<HTMLElement>('[data-plan-task-suspected="0"]');
    expect(notice?.className).toContain("bg-orange-tint");
    expect(notice?.className).not.toContain("bg-red-tint");
    expect(notice?.textContent).toContain(t("assistant-tasks.plan_overlap_will_skip"));
    const primaryBefore = host.querySelector<HTMLButtonElement>('[data-plan-actions] [data-testid="plan-primary"]')!;
    expect(primaryBefore.textContent).toBe(t("assistant-tasks.plan_start_remaining", { count: 2 }));

    const toggle = host.querySelector<HTMLButtonElement>('[data-plan-overlap-toggle="0"]')!;
    expect(toggle.textContent).toBe(t("assistant-tasks.plan_overlap_start_anyway"));
    await act(async () => { toggle.click(); });
    await flush();

    const primaryAfter = host.querySelector<HTMLButtonElement>('[data-plan-actions] [data-testid="plan-primary"]')!;
    expect(primaryAfter.textContent).toBe(t("assistant-tasks.plan_start_n", { count: 3 }));
    await act(async () => { primaryAfter.click(); });
    await flush();
    expect(startPlan.mock.calls[0]?.[4]).toEqual({ allowOverlapIndices: [0] });
  });

  it("offers primary Don't start and secondary Start anyway on single-task suspected overlap", async () => {
    const plan: TaskPlan = {
      id: "plan-single-suspected",
      state: "open",
      conversation: "conv-1",
      tasks: [{ title: "Fix 7 SSTD bugs", prompt: "Fix 7", machine: "box", cwd: "/code/app" }],
      start: {
        reason: "start_authorization",
        overlaps: [{
          task_index: 0,
          certainty: "suspected",
          todo_id: todoID("todo_sstd_single"),
          todo_title: "Fix 7 SSTD bugs",
          todo_url: "/todos/todo_sstd_single",
          todo_state: "working",
        }],
      },
    };
    await act(async () => { root.render(<PlanCard plan={plan} />); });
    await flush();

    const buttons = [...host.querySelectorAll<HTMLButtonElement>("[data-plan-actions] button")];
    // the footer reads left to right as every waiting card's does (#23693): the way out, then what it asks for
    expect(buttons.map((b) => b.textContent)).toEqual([
      t("assistant-tasks.plan_overlap_start_anyway"),
      t("assistant-tasks.plan_edit"),
      t("assistant-tasks.plan_dismiss"),
    ]);
    expect(buttons.at(-1)!.dataset.testid).toBe("plan-primary");

    await act(async () => { buttons[0]!.click(); });
    await flush();
    expect(startPlan.mock.calls[0]?.[4]).toEqual({ allowOverlapIndices: [0] });
  });

  it("renders calm covered receipt for auto-dismissed covered plan and excludes it from pending counts", async () => {
    const plan: TaskPlan = {
      id: "plan-auto-covered",
      state: "dismissed",
      resolution: "covered",
      conversation: "conv-1",
      tasks: [{
        title: "Fix 7 SSTD bugs",
        prompt: "Fix 7",
        machine: "box",
        cwd: "/code/app",
        skipped: true,
        covered_by: { todo_id: todoID("todo_live_1"), todo_title: "Fix 7 SSTD bugs", todo_url: "/todos/todo_live_1", auto: true },
      }],
    };
    expect(pendingPlanCounts(new Map(), { [plan.id]: plan }, "", new Set(["conv-1"])).get("conv-1")?.needs_you ?? 0).toBe(0);

    await act(async () => { root.render(<PlanCard plan={plan} />); });
    await flush();

    const receipt = host.querySelector('[data-plan-covered]');
    expect(receipt?.textContent).toContain(t("assistant-tasks.plan_covered_by_title", { title: "Fix 7 SSTD bugs" }));
    const openBtn = host.querySelector<HTMLButtonElement>('[data-plan-covered-open="todo_live_1"]')!;
    await act(async () => { openBtn.click(); });
    expect(openTask).toHaveBeenCalledWith("todo_live_1");
  });

  it("settles race condition 200 auto_covered response with calm ok toast instead of error", async () => {
    const plan: TaskPlan = {
      id: "plan-race-200",
      state: "open",
      conversation: "conv-1",
      tasks: [{ title: "Fix 7 SSTD bugs", prompt: "Fix 7", machine: "box", cwd: "/code/app" }],
    };
    startPlan.mockResolvedValueOnce({
      ...plan,
      state: "dismissed",
      resolution: "covered",
      tasks: [{
        ...plan.tasks[0]!,
        skipped: true,
        covered_by: { todo_id: todoID("todo_live_2"), todo_title: "Fix 7 SSTD bugs", auto: true },
      }],
    });
    await act(async () => { root.render(<PlanCard plan={plan} />); });
    await flush();

    const startBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === t("assistant-tasks.plan_start"))!;
    await act(async () => { startBtn.click(); });
    await flush();
    expect(toast).toHaveBeenCalledWith(t("assistant-tasks.plan_auto_covered_toast"), "ok");
  });

  it("editing a single suspected-overlap task in PlanEdit and starting sends edits without skip_indices", async () => {
    vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
    try {
      const plan: TaskPlan = {
        id: "plan-edit-sus",
        state: "open",
        conversation: "conv-1",
        tasks: [{ title: "Fix 7 SSTD bugs", prompt: "Fix original 7", machine: "box", cwd: "/code/app" }],
        start: {
          reason: "start_authorization",
          overlaps: [{
            task_index: 0,
            certainty: "suspected",
            todo_id: todoID("todo_sstd_1"),
            todo_title: "Fix 7 SSTD bugs",
            todo_url: "/todos/todo_sstd_1",
            todo_state: "working",
          }],
        },
      };
      await act(async () => { root.render(<PlanCard plan={plan} />); });
      await flush();

      const editBtn = [...host.querySelectorAll<HTMLButtonElement>("[data-plan-actions] button")]
        .find((b) => b.textContent === t("assistant-tasks.plan_edit"))!;
      expect(editBtn).toBeTruthy();
      await act(async () => { editBtn.click(); });
      await flush();

      const titleInput = document.querySelector<HTMLInputElement>("#plan-plan-edit-sus-0-title")!;
      const promptInput = document.querySelector<HTMLTextAreaElement>("#plan-plan-edit-sus-0-prompt")!;
      expect(titleInput).toBeTruthy();
      expect(promptInput).toBeTruthy();
      await act(async () => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(titleInput, "Fix remaining SSTD bugs");
        titleInput.dispatchEvent(new Event("input", { bubbles: true }));
        Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(promptInput, "Handle edge case 8 separately");
        promptInput.dispatchEvent(new Event("input", { bubbles: true }));
      });
      await flush();

      const dialogStartBtn = [...document.querySelectorAll<HTMLButtonElement>("[data-testid='plan-edit'] button, button")]
        .filter((b) => !host.contains(b))
        .find((b) => b.textContent?.trim() === t("assistant-tasks.plan_start"))!;
      expect(dialogStartBtn).toBeTruthy();
      await act(async () => { dialogStartBtn.click(); });
      await flush();

      expect(startPlan).toHaveBeenCalledTimes(1);
      const sentEdits = startPlan.mock.calls[0]?.[2] as Partial<PlanTask>[];
      const sentOptions = startPlan.mock.calls[0]?.[4];
      expect(sentEdits?.[0]?.title).toBe("Fix remaining SSTD bugs");
      expect(sentEdits?.[0]?.prompt).toBe("Handle edge case 8 separately");
      expect(sentOptions).toBeUndefined();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("renders distinct target titles when a collapsed auto-covered plan references multiple todos", async () => {
    const plan: TaskPlan = {
      id: "plan-multi-covered",
      state: "dismissed",
      resolution: "covered",
      conversation: "conv-1",
      tasks: [
        {
          title: "Fix SSTD-001",
          prompt: "Fix 1",
          machine: "box",
          cwd: "/code/app",
          skipped: true,
          covered_by: { todo_id: todoID("todo_1"), todo_title: "Upstream SSTD-001", todo_url: "/todos/todo_1", auto: true },
        },
        {
          title: "Fix SSTD-002",
          prompt: "Fix 2",
          machine: "box",
          cwd: "/code/app",
          skipped: true,
          covered_by: { todo_id: todoID("todo_2"), todo_title: "Upstream SSTD-002", todo_url: "/todos/todo_2", auto: true },
        },
      ],
    };
    await act(async () => { root.render(<PlanCard plan={plan} />); });
    await flush();

    const btn1 = host.querySelector<HTMLButtonElement>('[data-plan-covered-open="todo_1"]')!;
    const btn2 = host.querySelector<HTMLButtonElement>('[data-plan-covered-open="todo_2"]')!;
    expect(btn1.textContent).toBe("Upstream SSTD-001");
    expect(btn2.textContent).toBe("Upstream SSTD-002");
  });

  it("renders superseded failed starts calmly on a started plan card while keeping genuine failures in red (#21809)", async () => {
    const prevTodos = getState().todos;
    try {
      Object.assign(getState(), {
        todos: [
          {
            id: "todo_cover_live",
            title: "Fix #610 cache race",
            created_at: "2026-11-30T10:00:00Z",
            updated_at: "2026-11-30T10:05:00Z",
            agents: [],
          },
          {
            id: "todo_sup_1",
            title: "Retry #610 cache race",
            plan_id: "plan-started-sup",
            created_at: "2026-11-30T10:00:00Z",
            updated_at: "2026-11-30T10:01:00Z",
            done_at: "2026-11-30T10:01:00Z",
            start_error: "machine offline",
            view: {
              phase: "done",
              section: "done",
              reason: "superseded",
              rank: 8,
              line: { key: "superseded", args: { todo_id: "todo_cover_live", todo_title: "Fix #610 cache race" } },
            },
          },
          {
            id: "todo_fail_real",
            title: "Unrelated cleanup task",
            plan_id: "plan-started-sup",
            created_at: "2026-11-30T10:00:00Z",
            updated_at: "2026-11-30T10:01:00Z",
            done_at: "2026-11-30T10:01:00Z",
            start_error: "launcher missing",
          },
        ] as Todo[],
      });
      const plan: TaskPlan = {
        id: "plan-started-sup",
        state: "started",
        conversation: "conv-1",
        tasks: [
          { title: "Retry #610 cache race", prompt: "a", machine: "box", cwd: "/code/app", todo_id: "todo_sup_1", error: "machine offline" },
          { title: "Unrelated cleanup task", prompt: "b", machine: "box", cwd: "/code/app", todo_id: "todo_fail_real", error: "launcher missing" },
        ],
      };
      await act(async () => { root.render(<PlanCard plan={plan} />); });
      await flush();

      const redErrors = [...host.querySelectorAll(".text-red")].map((el) => el.textContent);
      expect(redErrors).toHaveLength(1);
      expect(redErrors[0]).toContain("Unrelated cleanup task");
      expect(redErrors[0]).not.toContain("Retry #610 cache race");

      const coveredRow = host.querySelector('[data-plan-task-covered="0"]');
      expect(coveredRow?.textContent).toContain(t("assistant-tasks.plan_covered_by_title", { title: "Fix #610 cache race" }));
      const openBtn = host.querySelector<HTMLButtonElement>('[data-plan-overlap-open="0"]')!;
      await act(async () => { openBtn.click(); });
      expect(openTask).toHaveBeenCalledWith("todo_cover_live");
    } finally {
      Object.assign(getState(), { todos: prevTodos });
    }
  });
});

describe("parent to-do with running subtasks", () => {
  // The fixtures are dated: on the real clock the parent, 48 hours without progress of its own, would be shelved
  // (todoBucket) and leave In progress. These cases are about the roll-up, so they run at the fixtures' time.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date("2026-11-30T12:30:00Z"));
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  const runningSession: Session = {
    machine_id: "box",
    session_id: "run-1",
    title: "Worker",
    status: "working",
    state: "working",
    updated_at: "2026-11-30T12:00:00Z",
  } as Session;

  const parent: Todo = {
    id: "todo_parent",
    title: "Parent umbrella goal",
    origin: "main-chat",
    created_at: "2026-11-30T10:00:00Z",
    updated_at: "2026-11-30T10:00:00Z",
    agents: [],
  };

  const runningChild: Todo = {
    id: "todo_child",
    title: "Running subtask",
    part_of: parent.id,
    origin: "main-chat",
    created_at: "2026-11-30T10:05:00Z",
    updated_at: "2026-11-30T12:00:00Z",
    agents: [{ machine_id: "box", session_id: "run-1", title: "Worker", linked_at: "2026-11-30T10:05:00Z" }],
  };

  it("rolls up working state from child_summary, view.steps, and open part_of children", () => {
    const lookup = makeSessionLookup([runningSession]);
    expect(todoStatus({ ...parent, child_summary: { total: 1, open: 1, needs_you: 0, working: 1, done: 0 } }, lookup)).toBe("working");
    expect(todoStatus({
      ...parent,
      view: { phase: "working", section: "working", reason: "agent_running", rank: 0, steps: { done: 0, total: 1 } },
    }, lookup)).toBe("working");
    expect(boardRowStatus({ ...parent, child_summary: { total: 1, open: 1, needs_you: 0, working: 1, done: 0 } }, "todo")).toBe("working");
    expect(activeSubtaskStatus(parent.id, [parent, runningChild], lookup)).toBe("working");

    const entries = assistantEntries({
      conversation: "main-chat",
      main: "main-chat",
      todos: [parent, runningChild],
      sessions: [runningSession],
      interactions: [],
      plans: {},
      feed: [],
      now: Date.parse("2026-12-03T12:00:00Z"),
    });
    const parentEntry = entries.running.find((item) => item.kind === "task" && item.todo.id === parent.id);
    expect(parentEntry && parentEntry.kind === "task" ? parentEntry.status : undefined).toBe("working");
  });

  it("promotes opening the active child agent and demotes hand-over on parent work-goal detail", () => {
    const lookup = makeSessionLookup([runningSession]);
    const actions = resolveWorkGoalActions(parent, lookup, [runningChild]);
    expect(actions.primaryAction).toBe("open_agent");
    expect(actions.activeAgent?.sessionId).toBe("run-1");
    expect(actions.handOverTone).toBe("secondary");
    expect(actions.handOverMode).toBe("add_agent");

    const summaryOnlyActions = resolveWorkGoalActions(
      { ...parent, child_summary: { total: 1, open: 1, needs_you: 0, working: 1, done: 0 } },
      lookup,
      [],
    );
    expect(summaryOnlyActions.handOverTone).toBe("secondary");
    expect(summaryOnlyActions.handOverMode).toBe("add_agent");
  });
});
