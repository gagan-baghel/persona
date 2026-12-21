// @vitest-environment jsdom
import { act, StrictMode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { getFeedState, loadFeed, type TaskPlan } from "../../lib/feed";
import { loadPages } from "../../lib/lazy-page";
import { getState, reset, refresh, refreshTodos } from "../../lib/store";
import type { Todo } from "../../lib/todos";
import type { ConfirmRequest } from "../../ui/confirm";
import { AssistantActionBar } from "./Tasks";

const confirmAnswer = vi.hoisted(() => ({ ok: true, asked: [] as ConfirmRequest[] }));
vi.mock("../../ui/confirm", () => ({
  askConfirm: async (request: ConfirmRequest) => {
    confirmAnswer.asked.push(request);
    return confirmAnswer.ok;
  },
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
beforeAll(() => loadPages(), 60_000);

const at = "2026-12-03T13:00:00Z";
const now = new Date("2026-12-03T13:20:00Z");
const conversation = "main-chat";

let todos: Todo[];
let main: string;
let host: HTMLDivElement;
let root: Root;
let posts: { url: string; body: unknown }[];

const verification = (id: string, ask?: Todo["ask"]): Todo => ({
  id,
  title: `Finished ${id}`,
  origin: conversation,
  created_at: at,
  updated_at: at,
  supervision: { supervisor: conversation, state: "user_check", reviews: [{ at, verdict: "accepted", note: "Ready" }] },
  ...(ask ? { ask } : {}),
  view: { phase: "ready", section: "just_finished", reason: "finished_unseen", rank: 0 },
});

const decision: Todo = {
  id: "decide-ship",
  title: "Pick a ship date",
  origin: conversation,
  created_at: at,
  updated_at: at,
  supervision: { supervisor: conversation, state: "needs_user", reviews: [{ at, verdict: "needs_user", reason: "When should we ship?" }] },
  ask: { outcome: "decide", verdict: "When should we ship?", asked_at: at, recommend: "Friday", options: [{ label: "Friday", leads_to: "Ships this week" }, { label: "Monday", leads_to: "Ships next week" }] },
};

beforeEach(async () => {
  await initI18n("en");
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(now);
  posts = [];
  todos = [];
  main = conversation;
  confirmAnswer.ok = true;
  confirmAnswer.asked = [];
  const plan: TaskPlan = { id: "p1", conversation, state: "started", created_at: at, tasks: [] };
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const path = String(url);
    if (init?.method === "POST") {
      const body = JSON.parse(String(init.body ?? "{}")) as { items?: { todo_id: string }[] };
      posts.push({ url: path, body });
      const results = (body.items ?? []).map((item) => ({ todo_id: item.todo_id, result: "accepted" }));
      return new Response(JSON.stringify({ results, accepted: results.length, handled: 0, skipped: 0, failed: 0 }), { headers: { "Content-Type": "application/json" } });
    }
    const body = path.includes("/push/ln-mode") ? { enabled: false }
      : path.includes("/feed") ? { items: [], plans: { [plan.id]: plan }, task_cards: [] }
      : path.includes("/todos") ? { todos }
      : path.includes("/sessions") ? { sessions: [] }
      : path.includes("/interactions") ? { interactions: [] }
      : /\/assistant(\?|$)/.test(path) ? { machine_id: "hub", main, conversations: [] }
      : {};
    return new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  vi.useRealTimers();
  act(() => root.unmount());
  host.remove();
  reset();
  delete getFeedState().feeds[conversation];
  delete getFeedState().taskCards[conversation];
  vi.unstubAllGlobals();
});

async function openVerifyTray() {
  await act(async () => {
    await refresh();
    await loadFeed(conversation);
    await refreshTodos();
  });
  act(() => root.render(<StrictMode><AssistantActionBar conversation={conversation} /></StrictMode>));
  const entry = host.querySelector<HTMLButtonElement>('[data-assistant-actionbar] [data-tray-entry="verify"]');
  expect(entry).not.toBeNull();
  act(() => entry!.click());
  expect(host.querySelector("[data-tray-verify]")).not.toBeNull();
}

const acceptAll = () => host.querySelector<HTMLButtonElement>('[data-testid="tray-accept-all"]');

describe("Accept all in the main conversation's To verify tray (#21863)", () => {
  it("accepts only the plain verifications, after one confirmation naming the count", async () => {
    todos = [
      verification("uc-round", { outcome: "done", verdict: "Ready", asked_at: at }),
      verification("uc-plain"),
      verification("uc-cannot", { outcome: "cannot", verdict: "Could not finish", asked_at: at }),
      decision,
    ];
    getState().features = ["todo_criterion_review"];
    await openVerifyTray();
    const section = () => host.querySelector(".assistant-action-tray")!;
    const needs = host.querySelector<HTMLButtonElement>('[data-tray-entry="needs"]')!;
    const verify = host.querySelector<HTMLButtonElement>('[data-tray-entry="verify"]')!;
    expect(needs.textContent).toBe(`${t("lib-state-labels.needs_you")}1`);
    expect(verify.textContent).toBe(`${t("assistant-tasks.tray_verify")}3`);
    expect(section().querySelector("h2")?.firstChild?.textContent).toBe(t("assistant-tasks.tray_verify"));
    expect(section().querySelector("[data-tray-decisions]")).toBeNull();
    act(() => needs.click());
    expect(section().querySelector("h2")?.firstChild?.textContent).toBe(t("lib-state-labels.needs_you"));
    expect(section().textContent).toContain(decision.title);
    expect(section().querySelector("[data-tray-verify]")).toBeNull();
    expect(acceptAll()).toBeNull();
    act(() => verify.click());
    const button = acceptAll();
    expect(button?.textContent).toBe(t("assistant-tasks.accept_all", { count: 2 }));

    await act(async () => button!.click());
    expect(confirmAnswer.asked).toHaveLength(1);
    expect(confirmAnswer.asked[0].title).toBe(t("assistant-tasks.accept_all_title", { count: 2 }));
    expect(posts).toHaveLength(1);
    // Wave 1 (#34278): the Core /tasks twin is the first choice; the strict pre-handler fallback keeps /todos for N-1 hubs.
    expect(posts[0].url).toContain("/tasks/accept-verifications");
    expect(posts[0].body).toEqual({
      conversation,
      items: [{ todo_id: "uc-round", asked_at: at }, { todo_id: "uc-plain" }],
    });
  });

  it("sends nothing when the owner cancels", async () => {
    todos = [verification("uc-a"), verification("uc-b")];
    confirmAnswer.ok = false;
    await openVerifyTray();
    await act(async () => acceptAll()!.click());
    expect(confirmAnswer.asked).toHaveLength(1);
    expect(posts).toHaveLength(0);
  });

  it("does not show for a single verification: its own Pass is enough", async () => {
    todos = [verification("uc-only"), decision];
    await openVerifyTray();
    expect(acceptAll()).toBeNull();
  });

  it("does not show outside the main conversation", async () => {
    main = "another-main";
    todos = [verification("uc-a"), verification("uc-b")];
    await openVerifyTray();
    expect(acceptAll()).toBeNull();
  });
});
