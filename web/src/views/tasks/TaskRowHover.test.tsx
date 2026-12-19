// @vitest-environment jsdom
// The Tasks page's row hover card (#30043): a fine pointer resting on a task row shows its primary Agent's state, the
// last it said and computer · Agent · time; a touch, a task no Agent worked on and a short pass show nothing, and a
// card never counts as having seen the session.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const seen = vi.hoisted(() => ({ views: [] as string[], reads: [] as string[] }));
vi.mock("../../lib/store", async (original) => {
  const store = await original<typeof import("../../lib/store")>();
  return {
    ...store,
    viewSession: (mid: string, sid: string) => {
      seen.views.push(`${mid}/${sid}`);
      return () => {};
    },
    markRead: (mid: string, sid: string) => {
      seen.reads.push(`${mid}/${sid}`);
    },
  };
});

import { clearTaskCache, getCachedTaskDetail, taskID, taskManagerID, type TaskDetailsResponse } from "../../features/tasks";
import { stateName } from "../../lib/state-labels";
import { applyCompleteSessions, getState, reset } from "../../lib/store";
import type { TodoAgent } from "../../lib/todos";
import type { Session } from "../../lib/types";
import { settleRosterDefault } from "../../lib/manager-choice";
import { setRoster } from "../../lib/managers";
import { prefetchTaskDetail, TASK_ROW_HOVER_DWELL_MS, taskRowHover, TaskRowHoverHost } from "./TaskRowHover";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const AT = "2026-12-05T10:00:00Z";
const agentSession: Session = {
  machine_id: "studio", session_id: "s1", title: "Draft the plan", cwd: "/work", status: "needs_you", state: "needs_you", agent: "claude",
  updated_at: AT, last_text: "Two venues are free that week. Which one should I book?",
};

let host: HTMLDivElement;
let root: Root;
let fine: boolean;
let agentsByTask: Record<string, TodoAgent[]>;

const card = () => document.querySelector<HTMLElement>("[data-task-row-hover-card]");

function render() {
  act(() => root.render(<>
    <div data-row="with" {...taskRowHover({ id: "todo_a", manager: "assistant", title: "Plan the offsite" })}>Plan the offsite</div>
    <div data-row="without" {...taskRowHover({ id: "todo_b", manager: "assistant", title: "Write notes" })}>Write notes</div>
    <TaskRowHoverHost />
  </>));
}

const row = (name: string) => host.querySelector<HTMLElement>(`[data-row="${name}"]`)!;
const enter = (el: HTMLElement, pointerType = "mouse") => act(() => el.dispatchEvent(new PointerEvent("pointerover", { pointerType, bubbles: true, relatedTarget: document.body })));
const leave = (el: HTMLElement) => act(() => el.dispatchEvent(new PointerEvent("pointerout", { pointerType: "mouse", bubbles: true, relatedTarget: document.body })));
async function dwell(ms = TASK_ROW_HOVER_DWELL_MS) {
  await act(async () => { vi.advanceTimersByTime(ms); });
  for (let i = 0; i < 30; i++) await act(async () => { await Promise.resolve(); });
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-12-05T10:05:00Z"));
  reset();
  clearTaskCache();
  settleRosterDefault();
  setRoster({ default: "assistant", managers: [{ id: "assistant", name: "Home", online: true, tasks_contracts_v1: true }] });
  getState().machines = [{ id: "studio", name: "Studio", online: true }];
  applyCompleteSessions([agentSession]);
  seen.views = [];
  seen.reads = [];
  fine = true;
  agentsByTask = { todo_a: [{ machine_id: "studio", session_id: "s1", linked_at: AT }], todo_b: [] };
  // jsdom lays nothing out: a row with no height is taken for one gone from the page
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ top: 120, left: 0, right: 320, height: 36, width: 320 } as DOMRect);
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  vi.stubGlobal("matchMedia", (media: string) => ({ matches: fine, media, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal("fetch", vi.fn(async (input: string) => {
    const id = new URL(input, location.origin).pathname.split("/").pop() ?? "";
    const detail: TaskDetailsResponse = {
      task: {
        id: taskID(id), manager: taskManagerID("assistant"), title: id, notes: "", phase: "working",
        created_at: AT, updated_at: AT, done_at: null, quiet: false, agents: agentsByTask[id] ?? [],
      },
      criteria: [], rounds: [], decisions: [], links: [], gates: [], handoffs: [],
    };
    return Response.json(detail);
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  setRoster(null);
  clearTaskCache();
  reset();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("the task row hover card", () => {
  it("shows the primary Agent's state, its last words and where it runs after a rest", async () => {
    render();
    enter(row("with"));
    await dwell(TASK_ROW_HOVER_DWELL_MS - 100);
    expect(card()).toBeNull();
    await dwell(100);
    expect(card()).not.toBeNull();
    expect(card()!.querySelector("[data-task-row-hover-state]")?.getAttribute("data-task-row-hover-state")).toBe("needs_you");
    expect(card()!.textContent).toContain(stateName("needs_you"));
    expect(card()!.querySelector("[data-task-row-hover-preview]")?.textContent).toBe(agentSession.last_text);
    const footer = card()!.querySelector("[data-task-row-hover-footer]")?.textContent ?? "";
    expect(footer).toContain("Studio");
    expect(footer.split(" · ")).toHaveLength(3);
    // the row itself gains no words
    expect(row("with").textContent).toBe("Plan the offsite");
    leave(row("with"));
    expect(card()).toBeNull();
  });

  it("never counts as having seen the session", async () => {
    render();
    enter(row("with"));
    await dwell();
    expect(card()).not.toBeNull();
    expect(seen.views).toEqual([]);
    expect(seen.reads).toEqual([]);
    const sent = vi.mocked(fetch).mock.calls.map(([url]) => String(url));
    expect(sent.some((url) => url.includes("/seen") || url.includes("/read"))).toBe(false);
  });

  it("shows nothing for a task no Agent worked on", async () => {
    render();
    enter(row("without"));
    await dwell();
    expect(card()).toBeNull();
  });

  it("shows nothing for a touch or a coarse pointer", async () => {
    render();
    enter(row("with"), "touch");
    await dwell();
    expect(card()).toBeNull();
    fine = false;
    enter(row("with"));
    await dwell();
    expect(card()).toBeNull();
  });

  it("does not fetch when sweeping quickly across rows without dwelling", async () => {
    render();
    for (let i = 0; i < 10; i++) {
      enter(row(i % 2 === 0 ? "with" : "without"));
      await act(async () => { vi.advanceTimersByTime(100); });
      leave(row(i % 2 === 0 ? "with" : "without"));
    }
    expect(vi.mocked(fetch)).not.toHaveBeenCalled();
    expect(card()).toBeNull();
  });

  it("picks up newly linked agents after the short negative-cache window expires", async () => {
    render();
    enter(row("without"));
    await dwell();
    expect(card()).toBeNull();
    leave(row("without"));

    agentsByTask.todo_b = [{ machine_id: "studio", session_id: "s1", linked_at: AT }];
    clearTaskCache();
    await act(async () => { vi.advanceTimersByTime(11_000); });
    enter(row("without"));
    await dwell();
    expect(card()).not.toBeNull();
  });

  it("prefetchTaskDetail warms detail and timeline in parallel and skips redundant fetches while fresh", async () => {
    const urls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        urls.push(url);
        if (url.endsWith("/timeline")) {
          return Promise.resolve(new Response(JSON.stringify({ id: "todo_a", manager: "assistant", events: [] }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }));
        }
        return Promise.resolve(new Response(JSON.stringify({
          task: {
            id: taskID("todo_a"),
            manager: taskManagerID("assistant"),
            title: "Plan the offsite",
            phase: "open",
            updated_at: AT,
            agents: [],
          },
          criteria: [],
          rounds: [],
          decisions: [],
          links: [],
          gates: [],
          handoffs: [],
        }), { status: 200, headers: { "Content-Type": "application/json" } }));
      }),
    );

    prefetchTaskDetail({ id: "todo_a", manager: "assistant" });
    await act(async () => { await Promise.resolve(); await Promise.resolve(); });
    expect(urls.some((u) => u.endsWith("/tasks/todo_a"))).toBe(true);
    expect(urls.some((u) => u.endsWith("/tasks/todo_a/timeline"))).toBe(true);
    const cached = getCachedTaskDetail("assistant", "todo_a");
    expect(cached?.detail.task.title).toBe("Plan the offsite");
    expect(cached?.timeline?.events).toEqual([]);

    const beforeCount = urls.length;
    prefetchTaskDetail({ id: "todo_a", manager: "assistant" });
    await act(async () => { await Promise.resolve(); });
    expect(urls.length).toBe(beforeCount);
  });
});
