// @vitest-environment jsdom
// What a task waits for and what waits for it (#26743): a blocking task by its title as a link (never its id), a
// deleted one said so, a pull request by its name, Mark as done only for what the owner marks done, the tasks it
// blocks as links, and a blocker added by picking a task by its title. Titles and ids are placeholders.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.mock("../../features/tasks/api", async (original) => ({
  ...await original<typeof import("../../features/tasks/api")>(),
  listTasks: vi.fn(),
}));
import { listTasks } from "../../features/tasks/api";
import { taskWaitWords, type TaskGateRecord } from "../../features/tasks";
import { initI18n, t } from "../../i18n";
import { taskID, taskManagerID } from "../../lib/task-core-wire";
import { TaskBlockedBySection, TaskBlocksSection } from "./TaskBlockers";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.resetAllMocks();
});

const gate = (over: Partial<TaskGateRecord>): TaskGateRecord => ({
  id: "blk_1", kind: "todo_done", target: "todo_prep", state: "active", edge_epoch: 1,
  created_at: "2026-12-01T08:00:00Z", updated_at: "2026-12-01T08:00:00Z", ...over,
});

function section(gates: TaskGateRecord[], extra: Partial<Parameters<typeof TaskBlockedBySection>[0]> = {}) {
  const props = {
    taskId: "todo_report", gates, canWrite: true, terminal: false, formOpen: false, onFormOpen: vi.fn(), busyAction: null,
    onAdd: vi.fn(), onMarkDone: vi.fn(), onRemove: vi.fn(), onOpen: vi.fn(), ...extra,
  };
  act(() => root.render(<TaskBlockedBySection {...props} />));
  return props;
}

describe("Blocked by", () => {
  it("names the blocking task by its title, as a link to its page, never by its id or as a gate", () => {
    const props = section([gate({ target_title: "Organize the test data", target_status: "open" })]);
    const link = host.querySelector<HTMLAnchorElement>("a.task-blocker-link")!;
    expect(link.textContent).toBe("Organize the test data");
    expect(link.getAttribute("href")).toContain("/tasks/todo_prep");
    expect(host.textContent).toContain(t("tasks-core.section_active_gates"));
    expect(host.textContent).not.toMatch(/todo_prep|gate|Satisfy/i);
    act(() => link.click());
    expect(props.onOpen).toHaveBeenCalledWith("todo_prep");
    // a task's blocker clears by itself when the task is done: only Remove
    expect([...host.querySelectorAll("button")].map((b) => b.textContent)).toEqual([t("tasks-core.gate_add"), t("tasks-core.gate_remove")]);
  });

  it("says a deleted or hidden task was deleted, without its id", () => {
    section([gate({})]);
    expect(host.textContent).toContain(t("tasks-core.gate_task_missing"));
    expect(host.textContent).not.toContain("todo_prep");
  });

  it("offers Mark as done only for what the owner marks done", () => {
    const props = section([
      gate({ id: "blk_pr", kind: "pr_merged", target: "https://example.com/org/repo/pull/7" }),
      gate({ id: "blk_sign", kind: "manual_wait", target: "Legal sign-off" }),
    ]);
    expect(host.textContent).toContain("org/repo#7");
    const done = [...host.querySelectorAll("button")].filter((b) => b.textContent === t("tasks-core.gate_satisfy"));
    expect(done).toHaveLength(1);
    act(() => done[0].click());
    expect(props.onMarkDone).toHaveBeenCalledWith("blk_sign");
  });

  it("adds a blocker by picking a task by its title, leaving out the task itself and what already blocks it", async () => {
    vi.mocked(listTasks).mockResolvedValue({
      notModified: false,
      data: {
        tasks: [
          { id: taskID("todo_report"), manager: taskManagerID("assistant"), title: "Generate the report", phase: "waiting", updated_at: "2026-12-01T08:00:00Z" },
          { id: taskID("todo_prep"), manager: taskManagerID("assistant"), title: "Organize the test data", phase: "idle", updated_at: "2026-12-01T08:00:00Z" },
          { id: taskID("todo_release"), manager: taskManagerID("assistant"), title: "Release check", phase: "idle", updated_at: "2026-12-01T08:00:00Z" },
        ],
        counts: { open: 3, closed: 0, needs_you: 0 },
      },
    });
    const props = section([gate({ target_title: "Organize the test data" })], { formOpen: true });
    await act(async () => {});
    const options = () => [...host.querySelectorAll('[role="option"]')].map((o) => o.textContent);
    expect(options()).toEqual(["Release check"]);
    const input = host.querySelector<HTMLInputElement>('input[role="combobox"]')!;
    expect(input.placeholder).toBe(t("tasks-core.gate_search_placeholder"));
    act(() => host.querySelector<HTMLElement>('[role="option"]')!.click());
    expect(props.onAdd).toHaveBeenCalledWith({ kind: "todo_done", target: "todo_release" });
  });
});

describe("Blocks and the wait's words", () => {
  it("lists the tasks waiting for this one as links", () => {
    const onOpen = vi.fn();
    act(() => root.render(<TaskBlocksSection blocks={[{ id: "todo_report", title: "Generate the report" }]} onOpen={onOpen} />));
    const link = host.querySelector<HTMLAnchorElement>('[data-testid="task-blocks-section"] a')!;
    expect(link.textContent).toBe("Generate the report");
    act(() => link.click());
    expect(onOpen).toHaveBeenCalledWith("todo_report");
  });

  it("says what blocks a waiting task by its title, and never gate", () => {
    expect(taskWaitWords({ kind: "dependency", blocked_by: [{ id: taskID("todo_prep"), title: "Organize the test data" }] })).toBe("Blocked by Organize the test data");
    expect(taskWaitWords({ kind: "dependency", blocked_by: [{ id: taskID("a"), title: "A" }, { id: taskID("b"), title: "B" }, { id: taskID("c"), title: "C" }] })).toBe("Blocked by A and 2 more");
    expect(taskWaitWords({ kind: "dependency" })).toBe(t("tasks-core.wait_dependency"));
    expect(taskWaitWords({ kind: "dependency" })).not.toMatch(/gate/i);
    expect(taskWaitWords({ kind: "external", reason: "Waiting for the deploy" })).toBe("Waiting for the deploy");
  });
});
