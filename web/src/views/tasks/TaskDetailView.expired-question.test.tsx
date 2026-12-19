// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { clearTaskCache, taskID, taskManagerID, type TaskDetailsResponse } from "../../features/tasks";
import { settleRosterDefault } from "../../lib/manager-choice";
import { getState } from "../../lib/store";
import { setRoster, type ManagerList } from "../../lib/managers";
import { TaskDetailView } from "./TaskDetailView";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const flush = async (times = 8) => {
  for (let i = 0; i < times; i++) await act(async () => { await Promise.resolve(); });
};

const asked = "2026-12-08T15:46:46.534880051Z";
const taskPath = "/api/v1/tasks/todo_ask_q1";
const home = { id: "assistant", name: "Home", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true };
const team = { ...home, id: "team-mgr", name: "Team" };
const later = { round_at: asked, later_until: "2026-12-08T17:46:46.534880051Z", receipt: "later-example" };
let host: HTMLDivElement;
let root: Root;
let posts: { path: string; body: unknown }[];
let laterWrites: { path: string; method: string; manager: string | null; body: unknown }[];

beforeEach(() => {
  clearTaskCache();
  settleRosterDefault();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  posts = [];
  laterWrites = [];
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  setRoster(null);
  Object.assign(getState(), { features: [] });
  clearTaskCache();
  vi.unstubAllGlobals();
});

async function renderExpiredAsk(roster: ManagerList = { default: home.id, managers: [home, { ...team, tasks_decision_later_v1: true }] }) {
  setRoster(roster);
  let deferred = false;
  vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, location.origin);
    if (url.pathname === "/api/v1/managers") return Response.json(roster);
    if (url.pathname.endsWith("/decision-later") && (init?.method === "PUT" || init?.method === "DELETE")) {
      laterWrites.push({ path: url.pathname, method: init.method, manager: new Headers(init.headers).get("X-Persona-Manager"), body: JSON.parse(String(init.body)) });
      deferred = init.method === "PUT";
      return deferred ? Response.json(later) : new Response(null, { status: 204 });
    }
    if (init?.method === "POST") {
      posts.push({ path: url.pathname, body: JSON.parse(String(init.body)) });
      return Response.json({ ask: `todo:decision@${asked}`, outcome: "answered" });
    }
    if (url.pathname === taskPath) {
      const detail: TaskDetailsResponse = {
        task: {
          id: taskID("todo_ask_q1"), manager: taskManagerID(team.id), title: "Need your answer", notes: "", phase: "needs_you",
          created_at: asked, updated_at: asked, done_at: null, quiet: false, agents: [],
          ...(deferred ? { decision_later: later } : {}),
          ask: {
            outcome: "decide",
            verdict: "How should we proceed?",
            question: "How should we proceed?",
            asked_at: asked,
            questions: [{
              question: "How should we proceed?",
              options: [{ label: "Ship now", description: "" }, { label: "Wait", description: "" }],
            }],
          },
        } as TaskDetailsResponse["task"],
        criteria: [], rounds: [], decisions: [], links: [], gates: [], handoffs: [],
      };
      return Response.json(detail);
    }
    if (url.pathname === `${taskPath}/timeline`) return Response.json({ id: "todo_ask_q1", manager: team.id, events: [] });
    return Response.json({});
  }));
  act(() => root.render(<TaskDetailView taskId="todo_ask_q1" manager={team.id} canWrite />));
  await flush();
}

const card = () => host.querySelector<HTMLElement>('[data-testid="task-ask-card"]')!;
const button = (label: string) => [...card().querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === label);

describe("an expired ask_user question on the task page", () => {
  it("defers and restores the same round through the owning Manager's Core routes", async () => {
    await renderExpiredAsk();
    await act(async () => button(t("assistant-task-actions.later"))!.click());
    await flush();
    const notice = host.querySelector<HTMLElement>('[data-testid="decision-later-notice"]')!;
    await act(async () => notice.querySelector("button")!.click());
    await flush();
    expect(laterWrites).toEqual([
      { path: `${taskPath}/decision-later`, method: "PUT", manager: team.id, body: { round_at: asked } },
      { path: `${taskPath}/decision-later`, method: "DELETE", manager: team.id, body: { round_at: asked, receipt: later.receipt } },
    ]);
    expect(button(t("assistant-task-actions.later"))).toBeDefined();
  });

  it("requires the owning Manager to advertise the Core deferral routes", async () => {
    Object.assign(getState(), { features: ["todo_decision_later"] });
    await renderExpiredAsk({ default: home.id, managers: [{ ...home, tasks_decision_later_v1: true }, team] });
    expect(button(t("assistant-task-actions.later"))).toBeUndefined();
  });

  it("shows single-question options and Later while omitting supervisor-only actions", async () => {
    await renderExpiredAsk();
    expect([...card().querySelectorAll("button")].map((b) => b.textContent)).toEqual([
      "Ship now", "Wait", t("tasks-core.ask_send"), t("assistant-task-actions.later"),
    ]);
    expect(button(t("tasks-core.ask_decide_yourself"))).toBeUndefined();
    expect(button(t("tasks-core.ask_dismiss"))).toBeUndefined();

    await act(async () => button("Wait")!.click());
    await flush();
    const askPath = `/api/v1/tasks/todo_ask_q1/asks/${encodeURIComponent(`todo:decision@${asked}`)}/answer`;
    expect(posts).toEqual([{ path: askPath, body: { option: "Wait" } }]);
  });

  it("submits custom text replies through the asks route", async () => {
    await renderExpiredAsk();
    const input = card().querySelector<HTMLInputElement>("input")!;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    await act(async () => {
      setter.call(input, "Custom note");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => button(t("tasks-core.ask_send"))!.click());
    await flush();
    const askPath = `/api/v1/tasks/todo_ask_q1/asks/${encodeURIComponent(`todo:decision@${asked}`)}/answer`;
    expect(posts).toEqual([{ path: askPath, body: { text: "Custom note" } }]);
  });
});
