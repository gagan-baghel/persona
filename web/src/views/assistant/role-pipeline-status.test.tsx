// @vitest-environment jsdom
// #33033: while a pipeline is still active, a stage whose Agent stopped (an error, a usage limit, a failed start) says
// the task's own status in the task's own word and tone, so the pipeline's surfaces never contradict the task's row.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { getState } from "../../lib/store";
import type { Session } from "../../lib/types";
import type { Todo } from "../../lib/todos";
import { useStoppedStage, useStoppedStages } from "./role-pipeline-status";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => { act(() => root.unmount()); host.remove(); });

const AT = "2026-12-14T01:00:00Z";
const agent: Todo["agents"] = [{ machine_id: "mac_1", session_id: "s1", linked_at: AT }];
const todo = (extra: Partial<Todo> = {}): Todo => ({
  id: "todo_1", title: "Fix the login crash", manager: "assistant", created_at: AT, updated_at: AT, agents: agent,
  role_pipeline: { state: "running", current: 0, total: 2, rework_rounds: 0, max_rework_rounds: 2, stages: [], updated_at: AT },
  ...extra,
} as unknown as Todo);
const session = (patch: Partial<Session>): Session => ({
  machine_id: "mac_1", session_id: "s1", title: "", cwd: "/code", status: "idle", state: "idle", updated_at: AT, ...patch,
} as Session);

function Probe({ id, manager, state }: { id: string; manager?: string; state: "running" | "pending_review" }) {
  const one = useStoppedStage(id, manager, state);
  const many = useStoppedStages([{ ...todo(), id } as Todo]);
  return <output data-one={one?.stop} data-one-label={one?.label} data-one-red={one?.red} data-many={many[0]?.stop} />;
}

it("says Interrupted, in the task's word and tone, when the stage's Agent stopped on an error", () => {
  const cut = "API Error: Connection lost mid-response.";
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: true }, todos: [todo()], sessions: { mac_1: [session({ state: "unread", status: "unread", turn_error: cut })] } });
  act(() => root.render(<Probe id="todo_1" state="running" />));
  const out = host.querySelector("output")!;
  expect(out.getAttribute("data-one")).toBe("interrupted");
  expect(out.getAttribute("data-one-label")).toBe("已中断");
  expect(out.getAttribute("data-one-red")).toBe("true");
  expect(out.getAttribute("data-many")).toBe("interrupted");
});

it("says Usage limit in orange, and Didn't start for a failed start", () => {
  Object.assign(getState(), {
    assistant: { manager: "assistant", collaboration_roles: true }, todos: [todo()],
    sessions: { mac_1: [session({ state: "idle", status: "idle", turn_error: "usage limit reached", turn_error_kind: "usage_limit" })] },
  });
  act(() => root.render(<Probe id="todo_1" state="running" />));
  expect(host.querySelector("output")!.getAttribute("data-one")).toBe("usage_limit");
  expect(host.querySelector("output")!.getAttribute("data-one-red")).toBe("false");
  Object.assign(getState(), { todos: [todo({ start_error: "launcher missing" })], sessions: {} });
  act(() => root.render(<Probe id="todo_1" state="running" />));
  expect(host.querySelector("output")!.getAttribute("data-one")).toBe("failed");
});

it("keeps the pipeline's word while the task works, and once it waits for review", () => {
  Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: true }, todos: [todo()], sessions: { mac_1: [session({ state: "working", status: "working" })] } });
  act(() => root.render(<Probe id="todo_1" state="running" />));
  expect(host.querySelector("output")!.getAttribute("data-one")).toBeNull();
  Object.assign(getState(), { sessions: { mac_1: [session({ state: "unread", status: "unread", turn_error: "cut off" })] } });
  act(() => root.render(<Probe id="todo_1" state="pending_review" />));
  expect(host.querySelector("output")!.getAttribute("data-one")).toBeNull();
});
