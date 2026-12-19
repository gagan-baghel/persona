// @vitest-environment jsdom
import { act, Suspense } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { connectModuleHub, registerModule, resetModulesForTest } from "../core/module-host";
import { t } from "../i18n";
import { lazyPage } from "../lib/lazy-page";
import { MANAGER_HEADER, chooseManager, resetManagerChoice } from "../lib/manager-choice";
import { currentRoster, onRoster, resetRoster, setRoster } from "../lib/managers";
import { navigate, routePath, useRoute } from "../lib/router";
import { getState, subscribe } from "../lib/store";
import { PersonalTodosGate, TodosSplitGate } from "./TodosSplitGate";

vi.mock("./PersonalTodosStarting", () => ({
  PersonalTodosStarting: ({ targetManager }: { targetManager: string }) => <p>Set up calendar for {targetManager}</p>,
}));

const ScopedTasksPage = lazyPage(() => import("./TodosLinkPages").then((m) => m.ScopedTasksPage), { listed: false });
const current = { id: "current", name: "Current", online: true, tasks_contracts_v1: true, module_features: ["modules", "module.personal-todos"] };
const legacy = { id: "older", name: "Older", online: true };
const work = { id: "work", name: "Work", online: true, tasks_contracts_v1: true, module_features: ["modules"] };
const managers = { default: current.id, managers: [current, legacy, work, { id: "away", name: "Away", online: false }] };

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;

const fetchFor = (reply: (url: string, manager: string | null) => Response | Promise<Response>) => {
  const fetcher = vi.fn((url: string, init?: RequestInit) => url === "/api/v1/managers"
    ? Promise.resolve(Response.json(managers))
    : Promise.resolve(reply(url, new Headers(init?.headers).get(MANAGER_HEADER))));
  vi.stubGlobal("fetch", fetcher);
  return fetcher;
};

function RoutedPage() {
  const route = useRoute();
  if (route.name === "todos") return <TodosSplitGate route={route} />;
  if (route.name === "tasks" && route.conversation && !route.id) return <ScopedTasksPage route={route} />;
  return <PersonalTodosGate route={route}><p>{routePath(route)}</p></PersonalTodosGate>;
}

async function settle() {
  await act(async () => vi.dynamicImportSettled());
  for (let i = 0; i < 4; i++) await act(async () => { await Promise.resolve(); });
  await act(async () => vi.dynamicImportSettled());
}

async function mount(path: string) {
  history.replaceState(null, "", path);
  await act(async () => root.render(<Suspense fallback={<p>Loading</p>}><RoutedPage /></Suspense>));
  await settle();
}

async function moveHistory(move: () => void) {
  await act(async () => {
    const changed = new Promise<void>((resolve) => window.addEventListener("popstate", () => resolve(), { once: true }));
    move();
    await changed;
  });
  await settle();
}

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  connectModuleHub(() => ({ ...getState(), features: ["modules", "todo_related_conversation"] }), subscribe, {
    read: (id = current.id) => currentRoster()?.managers.find((entry) => entry.id === id)?.module_features,
    subscribe: onRoster,
  });
  registerModule({
    id: "personal-todos", feature: "module.personal-todos", title: () => "", description: () => "",
    routes: [{ base: "personal-todos", managerScoped: true, title: () => "" }],
    load: async () => ({}),
  });
  setRoster(managers);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetModulesForTest();
  resetRoster();
  resetManagerChoice();
  vi.unstubAllGlobals();
});

describe("old To-dos links", () => {
  it("replaces the old conversation URL once and keeps its filter through refresh, Back and Forward", async () => {
    const fetcher = fetchFor(() => Response.json({ todos: [
      { id: "one", title: "Task in this conversation", origin: "side-chat" },
      { id: "two", title: "Task from another conversation", origin: "another-chat" },
    ] }));
    await mount("/overview");
    const old = "/todos?conversation=side-chat&manager=work";
    const canonical = "/tasks?conversation=side-chat&manager=work";
    await act(async () => navigate(old));
    await settle();
    expect(location.pathname + location.search).toBe(canonical);
    expect(host.textContent).toContain("Task in this conversation");
    expect(host.textContent).not.toContain("Task from another conversation");
    expect(host.querySelector("a")?.getAttribute("href")).toBe("/tasks/one?conversation=side-chat&manager=work");

    act(() => root.unmount());
    root = createRoot(host);
    await mount(canonical);
    expect(host.textContent).toContain("Task in this conversation");
    await moveHistory(() => history.back());
    expect(location.pathname).toBe("/overview");
    await moveHistory(() => history.forward());
    expect(location.pathname + location.search).toBe(canonical);
    const scopedReads = fetcher.mock.calls.filter(([url]) => url !== "/api/v1/managers");
    expect(scopedReads.length).toBeGreaterThan(0);
    for (const [url, options] of scopedReads) {
      expect(new URL(url, location.origin).searchParams.get("related_conversation_id")).toBe("side-chat");
      expect(new Headers(options?.headers).get(MANAGER_HEADER)).toBe(work.id);
    }
  });

  it("cold-reads the same ID by linked Manager in a mixed roster", async () => {
    const fetcher = fetchFor((path, manager) => {
      if (path === "/api/v1/tasks/revision") return Response.json({ code: "tasks_contracts_unavailable" }, { status: 409 });
      if (path === "/api/v1/assistant") return Response.json({ tasks_kernel: false });
      if (path.includes("/modules/personal-todos/items/")) return Response.json({ item: { id: "same" } });
      return Response.json({ todo: { id: "same", manager, title: "Legacy copy", notes: "Legacy details" } });
    });
    chooseManager(work.id);
    await mount("/todos/same?manager=older");
    expect(location.pathname + location.search).toBe("/todos/same?manager=older");
    expect(host.textContent).toContain("Legacy copy");
    expect(host.textContent).toContain("Legacy details");
    expect(host.querySelector("button, input, textarea")).toBeNull();

    await act(async () => navigate("/todos/same?manager=current"));
    await settle();
    expect(location.pathname + location.search).toBe("/personal-todos/items/same?manager=current");
    expect(host.textContent).not.toContain("Legacy copy");
    const reads = fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET", new Headers(init?.headers).get(MANAGER_HEADER)]);
    expect(reads.filter(([, , manager]) => manager !== work.id)).toEqual([
      ["/api/v1/tasks/revision", "GET", legacy.id],
      ["/api/v1/assistant", "GET", legacy.id],
      ["/api/v1/todos/same", "GET", legacy.id],
      ["/api/v1/modules/personal-todos/items/same", "GET", current.id],
    ]);
  });

  it.each([
    { manager: "pending", response: { tasks_kernel: true }, code: 409, message: "todos-split.link_unknown" },
    { manager: "away", response: {}, code: 503, message: "tasks-core.offline_title" },
    { manager: "private", response: { code: "other_manager" }, code: 403, message: "todos-split.link_forbidden" },
  ])("keeps the URL and displays a distinct read-only state for $manager", async ({ manager, response, code, message }) => {
    const fetcher = fetchFor((path) => path === "/api/v1/assistant" ? Response.json(response)
      : Response.json(code === 409 ? { code: "tasks_contracts_unavailable" } : response, { status: code }));
    const address = `/todos?conversation=side-chat&id=same&manager=${manager}`;
    await mount(address);
    expect(host.textContent).toContain(t(message));
    expect(location.pathname + location.search).toBe(address);
    expect(fetcher.mock.calls.every(([url]) => url === "/api/v1/tasks/revision" || url === "/api/v1/assistant")).toBe(true);
  });

  it("uses the target's optional module state and only offers setup for the calendar", async () => {
    const fetcher = fetchFor(() => Response.json({}));
    await mount("/todos?manager=work");
    expect(host.textContent).toBe("/tasks?manager=work");
    await act(async () => navigate("/todos?id=same&manager=work"));
    await settle();
    expect(host.textContent).toBe("/tasks/same?manager=work");
    await act(async () => navigate("/todos?view=calendar&mode=month&date=2026-12-09&manager=work"));
    await settle();
    expect(location.pathname + location.search).toBe("/personal-todos/calendar/month/2026-12-09?manager=work");
    expect(host.textContent).toBe("Set up calendar for work");
    expect(fetcher).not.toHaveBeenCalled();

    await act(async () => setRoster({ ...managers, managers: [current, legacy, { ...work, module_features: current.module_features }] }));
    await settle();
    expect(host.textContent).toBe("/personal-todos/calendar/month/2026-12-09?manager=work");
  });

  it("keeps a late personal lookup from replacing the address after Back", async () => {
    let finish!: (value: Response) => void;
    const fetcher = fetchFor(() => new Promise((resolve) => { finish = resolve; }));
    await mount("/overview");
    await act(async () => navigate("/todos/same?manager=current"));
    await settle();
    expect(fetcher).toHaveBeenCalledTimes(1);
    await moveHistory(() => history.back());
    await act(async () => finish(Response.json({ item: { id: "same" } })));
    expect(location.pathname).toBe("/overview");
  });
});
