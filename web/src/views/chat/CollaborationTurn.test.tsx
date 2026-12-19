// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { SESSIONS_HIERARCHY_FEATURE } from "../../lib/child-sessions";
import { displayLines, type FeedItem, type TaskPlan } from "../../lib/feed";
import { BUILTIN_MANAGER } from "../../lib/manager-choice";
import { SESSIONS_LIST_FEATURE } from "../../lib/session-list";
import { stateName } from "../../lib/state-labels";
import { applyCompleteSessions, getState, refreshAssistant, refreshTodos, reset, taskSessionLookup } from "../../lib/store";
import { emptyTaskIndex } from "../../lib/tasks";
import { chatLines } from "../../lib/turns";
import type { Item, Session } from "../../lib/types";
import { heldChild, useChildSessions } from "../../lib/use-child-sessions";
import { FeedLineView } from "../assistant/Tasks";
import { ChatContext } from "./chat-context";
import { forgetExpanded } from "./expanded";
import { ChatLineView } from "./Lines";

globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const mid = "example-computer";
const sid = "example-assistant";
const todoId = "example-calendar";
const title = "Prepare the sample calendar";
const reply = "The calendar is underway.";
const failure = "No worker was available.";
const success = "The worker accepted the assignment.";
const at = (seconds: number) => new Date(Date.UTC(2026, 6, 1, 0, 0, seconds)).toISOString();
const worker: Session = { machine_id: mid, session_id: "example-dev", title, state: "working", agent: "codex" } as Session;
const child: Session = { machine_id: mid, session_id: "example-review", title: "Review the sample dates", state: "working", agent: "claude" } as Session;
const roles = { revision: 1, roles: { dev: { display_name: "Developer", runtime: "codex" }, review: { display_name: "Reviewer", runtime: "claude" } } };

function item(seq: number, role: Item["role"], kind: Item["kind"], fields: Partial<Item> = {}): Item {
  return { id: `item-${seq}`, seq, role, kind, ts: at(seq * 10), ...fields };
}

function attempt(seq: number, name: string, input: Record<string, unknown>, text: string, isError = false) {
  const tool_use_id = `attempt-${seq}`;
  return [
    item(seq, "assistant", "tool_use", { tool_name: `mcp__persona__${name}`, tool_input: input, tool_use_id }),
    item(seq + 1, "user", "tool_result", { text, tool_use_id, is_error: isError }),
  ];
}

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  forgetExpanded();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  vi.unstubAllGlobals();
});

function HoldPagedChildren() {
  useChildSessions(mid, sid, true);
  return null;
}

async function show(dispatch: "task_plan" | "agent_start", childSource?: "store" | "paged") {
  const task = { title, prompt: "Use the fictional dates.", tier: "@dev" };
  const toolInput = dispatch === "task_plan" ? { tasks: [task] } : task;
  const plan: TaskPlan = {
    id: "example-plan", state: "started", conversation: sid,
    tasks: [{ ...task, machine: mid, cwd: "/example", todo_id: todoId, resolved: { preset: "dev", agent: "codex" } }],
  };
  const feed: FeedItem = dispatch === "task_plan"
    ? { id: "plan-feed", conversation: sid, at: at(35), kind: "plan", ref: plan.id, body: { plan } }
    : { id: "task-feed", conversation: sid, at: at(40), kind: "task", ref: todoId, body: { wake: "started", preset: "dev" } };
  const agents = [{ machine_id: mid, session_id: worker.session_id, linked_at: at(40) }];
  const items = [
    item(1, "user", "text", { text: "Prepare a calendar for the example garden club." }),
    ...attempt(2, dispatch, toolInput, failure, true),
    ...attempt(4, dispatch, toolInput, success),
  ];
  if (childSource) {
    const receipt = { machine_id: mid, session_id: child.session_id, todo_id: todoId, launch: { preset: "review", agent: "claude" } };
    items.push(...attempt(6, "task_spawn", { tier: "@review", title: child.title, prompt: "Review the fictional dates." }, JSON.stringify(receipt)));
  }
  items.push(item(8, "assistant", "text", { text: reply }));
  const todos = [{ id: todoId, title, origin: sid, created_at: at(35), updated_at: at(40), agents: childSource ? [...agents, { machine_id: mid, session_id: child.session_id, linked_at: at(60), source: "spawned" }] : agents }];
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    const { pathname: path, searchParams } = new URL(url, window.location.href);
    if (path.endsWith("/sessions") && searchParams.get("parent_session_id") === sid) {
      const pending = { ...child, state: "needs_you", status: "needs_you", folded_under: sid, started_at: at(60), updated_at: at(65) };
      return Response.json({ sessions: [pending], remove: [], has_more: false, revision: "r1", total: 1 });
    }
    return Response.json(path.endsWith("/model-roles") ? roles : path.endsWith("/assistant")
      ? { machine_id: mid, manager: BUILTIN_MANAGER, conversations: [], collaboration_roles: true }
      : path.endsWith("/todos") ? { todos } : {});
  }));
  await act(async () => {
    const features = childSource === "paged" ? [SESSIONS_LIST_FEATURE, SESSIONS_HIERARCHY_FEATURE] : [];
    applyCompleteSessions(childSource === "store" ? [worker, child] : [worker], [], { features });
    await refreshAssistant();
    await refreshTodos();
  });

  const lines = chatLines(items);
  const segment = lines.find((line) => line.kind === "segment")!;
  const places = childSource && segment.kind === "segment" ? new Map([[segment.seg.id, [{ sid: child.session_id, at: at(60) }]]]) : undefined;
  await act(async () => root.render(
    <ChatContext.Provider value={{ tasks: emptyTaskIndex(), subagents: [], scope: `${mid}/${sid}:`, lineStyle: "assistant", collaborationRoles: true, manager: BUILTIN_MANAGER, children: places }}>
      {childSource === "paged" && <HoldPagedChildren />}
      {displayLines(lines, [feed]).map((line) => line.kind === "chat"
        ? <ChatLineView key={line.id} line={line.line} mid={mid} sid={sid} assistant expandFold={async () => {}} />
        : line.kind === "feed" && <FeedLineView key={line.id} item={line.item} simplified />)}
    </ChatContext.Provider>,
  ));
  await waitForRender(() => expect(roleName(handoffs()[0])).toBe("@Developer"));
}

const waitForRender = (ready: () => void) => vi.waitFor(async () => {
  await act(async () => { await vi.dynamicImportSettled(); });
  ready();
}, { timeout: 5000 });
const work = () => host.querySelector<HTMLButtonElement>("[data-work-group] > button")!;
const cards = () => [...host.querySelectorAll("[data-role-activity-card]")];
const handoffs = () => [...host.querySelectorAll("[data-handoff-card]")];
const binding = (card: Element | undefined) => card?.querySelector("[data-role-activity-binding]")?.textContent;
const roleName = (card: Element | undefined) => binding(card)?.split(" · ")[0];

it.each(["task_plan", "agent_start"] as const)("keeps failed and successful %s attempts in the fold and shows the handoff once", async (dispatch) => {
  await show(dispatch);
  expect(work().getAttribute("aria-expanded")).toBe("false");
  expect(host.querySelectorAll("[data-work-group]")).toHaveLength(1);
  expect(host.querySelectorAll("[data-collaboration-trace]")).toHaveLength(0);
  expect(handoffs()).toHaveLength(1);
  expect(cards()).toEqual(handoffs());
  expect(host.textContent).toContain(reply);
  expect(host.querySelector("[data-latest-text]")!.compareDocumentPosition(handoffs()[0]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

  act(() => work().click());
  const attemptButtons = () => [...host.querySelectorAll<HTMLButtonElement>(`[data-collaboration-trace="${dispatch}"] > button`)];
  await waitForRender(() => expect(attemptButtons()).toHaveLength(2));
  const attempts = attemptButtons();
  expect(attempts).toHaveLength(2);
  expect(roleName(handoffs()[0])).toBe("@Developer");
  expect(attempts.map(roleName)).toEqual(["@Developer", "@Developer"]);
  expect(host.textContent).not.toContain("@dev");
  expect(cards()).toEqual(handoffs());

  await act(async () => attempts[0].click());
  expect(host.textContent).toContain(failure);
  await act(async () => attempts[1].click());
  expect(host.textContent).toContain(success);
});

it("shows a standalone task_spawn role card when its child has no durable handoff", async () => {
  await show("task_plan", "store");
  await waitForRender(() => expect(cards()).toHaveLength(2));
  expect(work().getAttribute("aria-expanded")).toBe("false");
  expect(handoffs()).toHaveLength(1);
  expect(cards()).toHaveLength(2);
  const spawned = cards().find((card) => !handoffs().includes(card))!;
  expect(spawned.textContent).toContain(child.title);
  expect(roleName(spawned)).toBe("@Reviewer");
  expect(spawned.closest("[data-work-group]")).toBeNull();
  act(() => work().click());
  await waitForRender(() => expect(host.querySelectorAll("[data-collaboration-trace=task_plan]")).toHaveLength(2));
  expect(cards()).toHaveLength(2);
  expect(host.querySelector("[data-child-card], [data-collaboration-trace=task_spawn]")).toBeNull();
});

it("marks a spawned child that needs the reader when its live row only exists in the paged child list", async () => {
  await show("task_plan", "paged");
  await waitForRender(() => {
    expect(heldChild(mid, child.session_id)?.state).toBe("needs_you");
    const spawned = cards().find((card) => !handoffs().includes(card));
    expect(spawned?.querySelector('.status-mark[data-state="needs_you"]')).not.toBeNull();
    expect(spawned?.textContent).toContain(stateName("needs_you"));
  });
  expect(taskSessionLookup(getState())(mid, child.session_id)).toBeUndefined();
});
