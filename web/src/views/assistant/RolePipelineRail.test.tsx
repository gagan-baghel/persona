// @vitest-environment jsdom
// A task without a collaboration-role pipeline has no rail at all: no banner, no composer, no loading strip. When the
// store already knows the task has none, the rail asks the hub nothing either. Only a real pipeline draws the line.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

const reads = vi.hoisted(() => ({ pipeline: vi.fn(), dispatch: vi.fn(), roles: vi.fn(async () => [] as unknown[]) }));
vi.mock("../../lib/role-pipeline", async (original) => {
  const mod = await original<typeof import("../../lib/role-pipeline")>();
  return { ...mod, readRolePipeline: reads.pipeline, dispatchRoleAgent: reads.dispatch, readCollaborationRoles: reads.roles };
});
import { getState } from "../../lib/store";
import type { RolePipeline } from "../../lib/role-pipeline";
import type { Todo } from "../../lib/todos";
import RolePipelineRail from "./RolePipelineRail";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  reads.pipeline.mockReset();
  reads.roles.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: true, conversations: [] }, sessions: {} });
});
afterEach(() => { act(() => root.unmount()); host.remove(); });

const task = (withPipeline: boolean): Todo => ({
  id: "todo_1", title: "Fix the login crash", manager: "assistant",
  ...(withPipeline ? { role_pipeline: { state: "running", current: 0, total: 2, rework_rounds: 0, max_rework_rounds: 2, stages: [], updated_at: "2026-12-14T01:00:00Z" } } : {}),
} as unknown as Todo);

const running: RolePipeline = {
  todo_id: "todo_1", stages: [
    { id: "investigate", kind: "investigate", role: "@codeinsight", readonly: true, prompt: "find", contract: { artifact: true } },
    { id: "review", kind: "review", role: "@review", prompt: "check", contract: { commit: true, verdict: true } },
  ],
  max_rework_rounds: 2, state: "running", current: 0, rework_rounds: 0, created_at: "2026-12-14T01:00:00Z", updated_at: "2026-12-14T01:00:00Z",
};

it("is zero pixels and zero requests for a task the store says has no pipeline", async () => {
  Object.assign(getState(), { todos: [task(false)] });
  await act(async () => { root.render(<RolePipelineRail todoId="todo_1" />); });
  expect(host.textContent).toBe("");
  expect(host.querySelector("[data-role-pipeline]")).toBeNull();
  expect(reads.pipeline).not.toHaveBeenCalled();
});

it("stays empty when the hub answers that the task has no pipeline", async () => {
  reads.pipeline.mockResolvedValue(null);
  Object.assign(getState(), { todos: [] });
  await act(async () => { root.render(<RolePipelineRail todoId="todo_1" />); });
  expect(reads.pipeline).toHaveBeenCalledTimes(1);
  expect(host.textContent).toBe("");
  expect(host.querySelector("[data-role-pipeline]")).toBeNull();
});

it("draws the quiet stage line only for a real pipeline", async () => {
  reads.pipeline.mockResolvedValue(running);
  Object.assign(getState(), { todos: [task(true)] });
  await act(async () => { root.render(<RolePipelineRail todoId="todo_1" />); });
  expect(host.querySelector('[data-role-pipeline="running"]')).not.toBeNull();
  expect(host.querySelector('[data-role-stage="0"]')?.textContent).toContain("@codeinsight");
  expect(host.textContent).not.toContain("Run this task through collaboration roles");
  expect(host.querySelector('[data-testid="role-pipeline-hotswap"]')).not.toBeNull();
});

it("draws nothing while the Labs switch is off", async () => {
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: false, conversations: [] }, todos: [task(true)] });
  await act(async () => { root.render(<RolePipelineRail todoId="todo_1" />); });
  expect(host.textContent).toBe("");
  expect(reads.pipeline).not.toHaveBeenCalled();
});

it("dispatches the displayed personal stage once at the shown revision and then shows its progress", async () => {
  const stage = { ...running.stages[0], personal_agent: { account_id: "example", name: "Research" } };
  const ready = { ...running, stages: [stage], revision: 8, personal_turn: { id: "" } };
  const sent = { ...ready, revision: 9, personal_turn: { id: "turn", session_key: "thread" } };
  reads.pipeline.mockResolvedValueOnce(ready).mockResolvedValue(sent);
  reads.dispatch.mockResolvedValue(sent);
  Object.assign(getState(), { todos: [task(true)] });
  await act(async () => { root.render(<RolePipelineRail todoId="todo_1" />); });
  expect(host.querySelector("[data-personal-stage]")?.textContent).toContain("Research");
  await act(async () => { host.querySelector<HTMLButtonElement>("[data-personal-stage] button")!.click(); });
  expect(reads.dispatch).toHaveBeenCalledWith("todo_1", "assistant", 8);
  expect(host.querySelector("[data-personal-stage] button")).toBeNull();
  expect(host.querySelector("[data-role-pipeline-state] [role=status]")).not.toBeNull();
});

// #33033: the document stays `running` when the stage's Agent stops on an error (no receipt). The capsule says the
// task's own status then, as the task's row and header do, instead of a green-dot Running.
const linked = (): Todo => ({
  ...task(true), created_at: "2026-12-14T01:00:00Z", updated_at: "2026-12-14T01:00:00Z",
  agents: [{ machine_id: "mac_1", session_id: "s1", linked_at: "2026-12-14T01:00:00Z" }],
} as unknown as Todo);
const stageSession = (over: Record<string, unknown>) => ({
  machine_id: "mac_1", session_id: "s1", title: "", cwd: "/code", updated_at: "2026-12-14T01:00:00Z", ...over,
});

it("says the task is interrupted, not Running, when the stage's Agent stopped on a sign-in error", async () => {
  reads.pipeline.mockResolvedValue(running);
  Object.assign(getState(), {
    todos: [linked()],
    sessions: { mac_1: [stageSession({ state: "unread", status: "unread", turn_error: "Not logged in · Please run /login" })] },
  });
  await act(async () => { root.render(<RolePipelineRail todoId="todo_1" />); });
  const capsule = host.querySelector("[data-role-pipeline-state]");
  expect(capsule?.getAttribute("data-role-pipeline-state")).toBe("running");
  expect(capsule?.getAttribute("data-role-pipeline-stopped")).toBe("interrupted");
  expect(capsule?.textContent).toContain("已中断");
  expect(capsule?.textContent).not.toContain("运行中");
  expect(capsule?.querySelector(".bg-accent-ink")).toBeNull(); // no running dot
  expect(host.querySelector('[data-role-stage="0"]')?.getAttribute("data-role-stage-stopped")).toBe("interrupted");
  expect(host.querySelector('[data-role-stage="0"]')?.textContent).toContain("!");
});

it("goes back to Running once the stage's Agent works again", async () => {
  reads.pipeline.mockResolvedValue(running);
  Object.assign(getState(), { todos: [linked()], sessions: { mac_1: [stageSession({ state: "working", status: "working" })] } });
  await act(async () => { root.render(<RolePipelineRail todoId="todo_1" />); });
  const capsule = host.querySelector("[data-role-pipeline-state]");
  expect(capsule?.getAttribute("data-role-pipeline-stopped")).toBeNull();
  expect(capsule?.textContent).toContain("运行中");
  expect(capsule?.querySelector(".bg-accent-ink")).not.toBeNull();
});

it("shows compact verify seat states only when a stage has several verify seats", async () => {
  const parallel: RolePipeline = {
    ...running, current: 1, state: "pending_review",
    stages: [
      running.stages[0],
      { ...running.stages[1], parallel_roles: ["@review", "@qa"], verify_seats: [
        { role: "@review", state: "passed" },
        { role: "@qa", state: "changes" },
      ] },
    ],
  };
  reads.pipeline.mockResolvedValue(parallel);
  Object.assign(getState(), { todos: [task(true)] });
  await act(async () => { root.render(<RolePipelineRail todoId="todo_1" />); });
  const pills = [...host.querySelectorAll("[data-verify-seat]")];
  expect(pills).toHaveLength(2);
  expect(pills[0].getAttribute("data-verify-seat")).toBe("@review");
  expect(pills[0].getAttribute("data-verify-seat-state")).toBe("passed");
  expect(pills[0].textContent).toContain("@review");
  expect(pills[1].getAttribute("data-verify-seat-state")).toBe("changes");
  expect(pills[1].textContent).toContain("!");
});

it("does not draw seat pills for a stage with only one verify seat", async () => {
  const single: RolePipeline = {
    ...running,
    stages: [running.stages[0], { ...running.stages[1], verify_seats: [{ role: "@review", state: "passed" }] }],
  };
  reads.pipeline.mockResolvedValue(single);
  Object.assign(getState(), { todos: [task(true)] });
  await act(async () => { root.render(<RolePipelineRail todoId="todo_1" />); });
  expect(host.querySelector("[data-verify-seat]")).toBeNull();
});
it("hides hot-swap while the current stage is a parallel verification group", async () => {
  const parallel: RolePipeline = {
    ...running, current: 1,
    stages: [
      running.stages[0],
      { ...running.stages[1], parallel_roles: ["@review", "@qa"], verify_seats: [
        { role: "@review", state: "running" },
        { role: "@qa", state: "running" },
      ] },
    ],
  };
  reads.pipeline.mockResolvedValue(parallel);
  Object.assign(getState(), { todos: [task(true)] });
  await act(async () => { root.render(<RolePipelineRail todoId="todo_1" />); });
  expect(host.querySelector<HTMLButtonElement>('[data-testid="role-pipeline-hotswap"]')?.disabled).toBe(true);
  expect(host.querySelectorAll("[data-verify-seat]")).toHaveLength(2);
});
