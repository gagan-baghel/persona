// @vitest-environment jsdom
// The compact pipeline rail reads the to-do's projected summary (no request per row) and only loads the role catalog
// when its quick-swap menu opens. Off means nothing is drawn and no request is made.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Todo } from "../../lib/todos";
import { collaborationRoleSlug, rolePipelineStageID, type RolePipelineSummary } from "../../lib/task-core-wire";

const api = vi.hoisted(() => vi.fn());
vi.mock("../../lib/api", async (orig) => ({ ...(await orig<typeof import("../../lib/api")>()), api }));
import { getState } from "../../lib/store";
import RolePipelineMiniRail from "./RolePipelineMiniRail";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  api.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => { act(() => root.unmount()); host.remove(); });

const summary = (over: Partial<RolePipelineSummary> = {}): RolePipelineSummary => ({
  state: "rework", current: 1, total: 2, rework_rounds: 1, max_rework_rounds: 2,
  stages: [
    { id: rolePipelineStageID("investigate"), kind: "investigate", role: collaborationRoleSlug("@codeinsight"), done: true },
    { id: rolePipelineStageID("implement"), kind: "implement", role: collaborationRoleSlug("@dev"), current: true, sent_back: true },
  ],
  last_head: "0123456789abcdef", last_finding: "the regression test is missing",
  updated_at: "2026-12-14T01:00:00Z", ...over,
});
const todo = (rp: RolePipelineSummary | undefined): Todo => ({
  id: "todo_1", title: "Fix the login crash", role_pipeline: rp, manager: "assistant",
} as unknown as Todo);

it("draws the dynamic stages, rework count and receipt, with no request", () => {
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: true, conversations: [] } });
  act(() => root.render(<RolePipelineMiniRail todo={todo(summary())} />));
  expect(host.querySelector("[data-role-pipeline-mini]")?.getAttribute("data-role-pipeline-mini")).toBe("rework");
  expect(host.querySelector('[data-mini-stage="0"]')?.textContent).toContain("@codeinsight");
  expect(host.querySelector('[data-mini-stage="1"]')?.textContent).toContain("@dev");
  expect(host.querySelector("[data-role-pipeline-mini-rework]")?.textContent).toContain("1/2");
  expect(host.querySelector("[data-role-pipeline-mini-finding]")?.textContent).toContain("regression test");
  expect(api).not.toHaveBeenCalled();
});

it("clears the orange sent-back stage and stale finding once the review has passed", () => {
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: true, conversations: [] } });
  const passed: RolePipelineSummary = {
    state: "pending_review", current: 1, total: 2, rework_rounds: 1, max_rework_rounds: 2,
    stages: [
      { id: rolePipelineStageID("implement"), kind: "implement", role: collaborationRoleSlug("@dev"), done: true },
      // An older manager could still project the historical marker: the rail must not paint it while not reworking.
      { id: rolePipelineStageID("review"), kind: "review", role: collaborationRoleSlug("@review"), done: true, sent_back: true },
    ],
    last_finding: "the regression test is missing", updated_at: "2026-12-14T01:00:00Z",
  };
  act(() => root.render(<RolePipelineMiniRail todo={todo(passed)} />));
  const review = host.querySelector<HTMLElement>('[data-mini-stage="1"]');
  expect(review?.textContent).toContain("✓");
  expect(review?.textContent).not.toContain("!");
  expect(review?.className).toContain("green");
  expect(review?.className).not.toContain("orange");
  expect(host.querySelector("[data-role-pipeline-mini-finding]")).toBeNull();
  expect(host.querySelector("[data-role-pipeline-mini-rework]")).toBeNull();
});

it("stays silent while collaboration_roles is off, with or without a summary", () => {
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: false, conversations: [] } });
  act(() => root.render(<RolePipelineMiniRail todo={todo(summary())} />));
  expect(host.textContent).toBe("");
  expect(api).not.toHaveBeenCalled();
});

it("loads the role catalog only when the owner opens the inline swap", async () => {
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: true, conversations: [] } });
  api.mockResolvedValueOnce({ roles: [{ role: "@review", name: "Reviewer", capability: "review", kind: "review", runtime: "claude", readonly: true, worktree: false, default_contract: { commit: true, verdict: true }, purpose: "" }] });
  act(() => root.render(<RolePipelineMiniRail todo={todo(summary())} />));
  const swap = host.querySelector<HTMLButtonElement>("[data-role-pipeline-mini-swap]");
  expect(swap).not.toBeNull();
  await act(async () => { swap!.click(); });
  expect(api).toHaveBeenCalledTimes(1);
  expect(api.mock.calls[0][0]).toBe("/assistant/collaboration-roles");
});

// #33033: a running pipeline whose current stage's Agent stopped on an error shows the task's status, not ● in progress.
it("marks the current stage stopped and names the task's status when its Agent was cut off", () => {
  const running = summary({ state: "running", rework_rounds: 0, last_finding: undefined, stages: [
    { id: rolePipelineStageID("investigate"), kind: "investigate", role: collaborationRoleSlug("@codeinsight"), current: true },
    { id: rolePipelineStageID("implement"), kind: "implement", role: collaborationRoleSlug("@dev") },
  ] });
  const linked = { ...todo(running), created_at: "2026-12-14T01:00:00Z", updated_at: "2026-12-14T01:00:00Z",
    agents: [{ machine_id: "mac_1", session_id: "s1", linked_at: "2026-12-14T01:00:00Z" }] } as unknown as Todo;
  Object.assign(getState(), {
    assistant: { manager: "assistant", collaboration_roles: true, conversations: [] }, todos: [linked],
    sessions: { mac_1: [{ machine_id: "mac_1", session_id: "s1", title: "", cwd: "/code", state: "idle", status: "idle", updated_at: "2026-12-14T01:00:00Z", turn_error: "Not logged in · Please run /login" }] },
  });
  act(() => root.render(<RolePipelineMiniRail todo={linked} />));
  expect(host.querySelector('[data-mini-stage="0"]')?.getAttribute("data-mini-stage-stopped")).toBe("interrupted");
  expect(host.querySelector('[data-mini-stage="0"]')?.textContent).toContain("!");
  expect(host.querySelector("[data-role-pipeline-mini-stopped]")?.textContent).toBe("已中断");
  Object.assign(getState(), { sessions: { mac_1: [{ machine_id: "mac_1", session_id: "s1", title: "", cwd: "/code", state: "working", status: "working", updated_at: "2026-12-14T01:00:00Z" }] } });
  act(() => root.render(<RolePipelineMiniRail todo={{ ...linked }} />));
  expect(host.querySelector("[data-role-pipeline-mini-stopped]")).toBeNull();
  expect(host.querySelector('[data-mini-stage="0"]')?.textContent).toContain("●");
  expect(api).not.toHaveBeenCalled();
});

it("draws compact verify seat pills from the summary projection", () => {
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: true, conversations: [] } });
  const parallel = summary({ state: "running", rework_rounds: 0, last_finding: undefined, stages: [
    { id: rolePipelineStageID("implement"), kind: "implement", role: collaborationRoleSlug("@dev"), done: true },
    { id: rolePipelineStageID("review"), kind: "review", role: collaborationRoleSlug("@review"), current: true, verify_seats: [
      { role: collaborationRoleSlug("@review"), state: "running" },
      { role: collaborationRoleSlug("@qa"), state: "passed" },
      { role: collaborationRoleSlug("@sec"), state: "failed" },
    ] },
  ] });
  act(() => root.render(<RolePipelineMiniRail todo={todo(parallel)} />));
  const pills = [...host.querySelectorAll("[data-verify-seat]")];
  expect(pills.map((p) => p.getAttribute("data-verify-seat-state"))).toEqual(["running", "passed", "failed"]);
  expect(host.querySelector("[data-role-pipeline-mini-seats]")?.textContent).toContain("@review");
  expect(api).not.toHaveBeenCalled();
});
it("hides hot-swap while the current stage is a parallel verification group", () => {
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: true, conversations: [] } });
  const parallel = summary({ state: "running", rework_rounds: 0, last_finding: undefined, current: 1, stages: [
    { id: rolePipelineStageID("implement"), kind: "implement", role: collaborationRoleSlug("@dev"), done: true },
    { id: rolePipelineStageID("review"), kind: "review", role: collaborationRoleSlug("@review"), current: true, verify_seats: [
      { role: collaborationRoleSlug("@review"), state: "running" },
      { role: collaborationRoleSlug("@qa"), state: "running" },
    ] },
  ] });
  act(() => root.render(<RolePipelineMiniRail todo={todo(parallel)} />));
  expect(host.querySelector<HTMLButtonElement>("[data-role-pipeline-mini-swap]")?.disabled).toBe(true);
  expect(host.querySelectorAll("[data-verify-seat]")).toHaveLength(2);
});
