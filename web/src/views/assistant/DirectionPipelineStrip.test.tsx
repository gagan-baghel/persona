// @vitest-environment jsdom
// A Direction Leader's concurrent pipeline strip: it projects the direction's active to-dos' summaries, filters by the
// direction, collapses, and loads the dynamic catalog only from a swap.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Todo } from "../../lib/todos";
import { collaborationRoleSlug, rolePipelineStageID, type RolePipelineSummary } from "../../lib/task-core-wire";

vi.mock("../../lib/api", async (orig) => ({ ...(await orig<typeof import("../../lib/api")>()), api: vi.fn() }));
import { getState } from "../../lib/store";
import DirectionPipelineStrip from "./DirectionPipelineStrip";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => { act(() => root.unmount()); host.remove(); });

const summary = (state: RolePipelineSummary["state"], role: string): RolePipelineSummary => ({
  state, current: 1, total: 2, rework_rounds: state === "rework" ? 1 : 0, max_rework_rounds: 2,
  stages: [{ id: rolePipelineStageID("a"), kind: "implement", role: collaborationRoleSlug(role), current: true }, { id: rolePipelineStageID("b"), kind: "review", role: collaborationRoleSlug("@review") }],
  last_finding: state === "rework" ? "missing test" : undefined,
  updated_at: "2026-12-14T01:00:00Z",
});
const todo = (id: string, direction: string, state: RolePipelineSummary["state"], done = false): Todo => ({
  id, title: id, effective_direction_id: direction, done_at: done ? "2026-12-14T01:00:00Z" : undefined,
  role_pipeline: summary(state, "@dev"),
} as unknown as Todo);

it("shows only the direction's active pipelines, with rework kept visible", () => {
  Object.assign(getState(), {
    assistant: { manager: "assistant", collaboration_roles: true, conversations: [] },
    todos: [
      todo("t1", "dir_a", "running"),
      todo("t2", "dir_a", "rework"),
      todo("t3", "dir_b", "running"),
      todo("t4", "dir_a", "pending_review", true),
      { ...todo("t5", "dir_a", "running"), role_pipeline: undefined } as unknown as Todo,
    ],
  });
  act(() => root.render(<DirectionPipelineStrip sid="dir_a" name="Release" manager="assistant" />));
  const strip = host.querySelector("[data-direction-pipeline-strip]");
  expect(strip?.getAttribute("data-direction-pipeline-count")).toBe("2");
  expect(host.querySelectorAll("[data-direction-pipeline-card]")).toHaveLength(2);
  expect(host.querySelector("[data-direction-pipeline-rework]")?.textContent).toContain("1/2");
  expect(host.querySelector("[data-direction-pipeline-strip]")?.getAttribute("aria-label")).toContain("Release");
});

it("draws nothing while the switch is off or the direction has no active pipeline", () => {
  Object.assign(getState(), {
    assistant: { manager: "assistant", collaboration_roles: false, conversations: [] },
    todos: [todo("t1", "dir_a", "running")],
  });
  act(() => root.render(<DirectionPipelineStrip sid="dir_a" name="Release" manager="assistant" />));
  expect(host.textContent).toBe("");
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: true, conversations: [] }, todos: [todo("t2", "dir_b", "running")] });
  act(() => root.render(<DirectionPipelineStrip sid="dir_a" name="Release" manager="assistant" />));
  expect(host.textContent).toBe("");
});

it("collapses to the summary row", () => {
  Object.assign(getState(), {
    assistant: { manager: "assistant", collaboration_roles: true, conversations: [] },
    todos: [todo("t1", "dir_a", "running")],
  });
  act(() => root.render(<DirectionPipelineStrip sid="dir_a" name="Release" manager="assistant" />));
  const button = host.querySelector<HTMLButtonElement>("[data-direction-pipeline-collapse]")!;
  act(() => button.click());
  expect(host.querySelector("[data-direction-pipeline-cards]")).toBeNull();
  expect(host.querySelector("[data-direction-pipeline-strip]")).not.toBeNull();
});

// #33033: a card whose stage Agent stopped on an error says the task's status instead of Running.
it("names a stopped card's task status instead of Running", () => {
  const stopped = { ...todo("t1", "dir_a", "running"), created_at: "2026-12-14T01:00:00Z", updated_at: "2026-12-14T01:00:00Z",
    agents: [{ machine_id: "mac_1", session_id: "s1", linked_at: "2026-12-14T01:00:00Z" }] } as unknown as Todo;
  Object.assign(getState(), {
    assistant: { manager: "assistant", collaboration_roles: true, conversations: [] },
    todos: [stopped, todo("t2", "dir_a", "running")],
    sessions: { mac_1: [{ machine_id: "mac_1", session_id: "s1", title: "", cwd: "/code", state: "unread", status: "unread", updated_at: "2026-12-14T01:00:00Z", turn_error: "Not logged in · Please run /login" }] },
  });
  act(() => root.render(<DirectionPipelineStrip sid="dir_a" name="Release" manager="assistant" />));
  const card = host.querySelector('[data-direction-pipeline-card="t1"]');
  expect(card?.getAttribute("data-direction-pipeline-stopped")).toBe("interrupted");
  expect(card?.querySelector("[data-direction-pipeline-stopped-label]")?.textContent).toBe("已中断");
  expect(card?.textContent).not.toContain("运行中");
  const other = host.querySelector('[data-direction-pipeline-card="t2"]');
  expect(other?.getAttribute("data-direction-pipeline-stopped")).toBeNull();
  expect(other?.textContent).toContain("运行中");
});

it("shows compact verify seat pills on a parallel verification stage", () => {
  const parallel: Todo = {
    ...todo("t1", "dir_a", "running"),
    role_pipeline: {
      state: "running", current: 1, total: 2, rework_rounds: 0, max_rework_rounds: 2, updated_at: "2026-12-14T01:00:00Z",
      stages: [
        { id: rolePipelineStageID("a"), kind: "implement", role: collaborationRoleSlug("@dev"), done: true },
        { id: rolePipelineStageID("b"), kind: "review", role: collaborationRoleSlug("@review"), current: true, verify_seats: [
          { role: collaborationRoleSlug("@review"), state: "passed" },
          { role: collaborationRoleSlug("@qa"), state: "running" },
        ] },
      ],
    },
  };
  Object.assign(getState(), {
    assistant: { manager: "assistant", collaboration_roles: true, conversations: [] },
    todos: [parallel],
  });
  act(() => root.render(<DirectionPipelineStrip sid="dir_a" name="Release" manager="assistant" />));
  const pills = [...host.querySelectorAll("[data-verify-seat]")];
  expect(pills.map((p) => p.getAttribute("data-verify-seat-state"))).toEqual(["passed", "running"]);
  expect(host.querySelector("[data-direction-pipeline-seats]")?.textContent).toContain("@qa");
  expect(host.querySelector("[data-direction-pipeline-collapse]")).not.toBeNull();
});
it("hides hot-swap only on a card whose current stage is a parallel verification group", () => {
  const parallel: Todo = {
    ...todo("t1", "dir_a", "running"),
    role_pipeline: {
      state: "running", current: 1, total: 2, rework_rounds: 0, max_rework_rounds: 2, updated_at: "2026-12-14T01:00:00Z",
      stages: [
        { id: rolePipelineStageID("a"), kind: "implement", role: collaborationRoleSlug("@dev"), done: true },
        { id: rolePipelineStageID("b"), kind: "review", role: collaborationRoleSlug("@review"), current: true, verify_seats: [
          { role: collaborationRoleSlug("@review"), state: "running" },
          { role: collaborationRoleSlug("@qa"), state: "running" },
        ] },
      ],
    },
  };
  Object.assign(getState(), {
    assistant: { manager: "assistant", collaboration_roles: true, conversations: [] },
    todos: [parallel, todo("t2", "dir_a", "running")],
  });
  act(() => root.render(<DirectionPipelineStrip sid="dir_a" name="Release" manager="assistant" />));
  expect(host.querySelector<HTMLButtonElement>('[data-direction-pipeline-card="t1"] [data-direction-pipeline-swap]')?.disabled).toBe(true);
  expect(host.querySelector<HTMLButtonElement>('[data-direction-pipeline-card="t2"] [data-direction-pipeline-swap]')?.disabled).toBe(false);
  expect(host.querySelector('[data-direction-pipeline-card="t1"] [data-direction-pipeline-seats]')).not.toBeNull();
});
