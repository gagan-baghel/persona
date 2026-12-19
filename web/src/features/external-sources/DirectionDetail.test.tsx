// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import type { Todo } from "../../lib/todos";

vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

const apiMock = vi.fn(async (_path: string, _init?: unknown): Promise<unknown> => ({}));
vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: (path: string, init?: unknown) => apiMock(path, init),
}));

const { getState } = await import("../../lib/store");
const { DIRECTION_TREE_PATH, resetDirectionTree } = await import("../../lib/direction-tree");
const { DirectionDetail } = await import("./DirectionDetail");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const HOUR = 3_600_000;
const iso = (agoMs: number) => new Date(Date.now() - agoMs).toISOString();

const makeTodo = (id: string, title: string, patch: Partial<Todo> = {}): Todo => ({
  id,
  title,
  created_at: iso(10 * HOUR),
  updated_at: iso(2 * HOUR),
  agents: [],
  ...patch,
});

const seed = (patch: Record<string, unknown>) =>
  Object.assign(getState() as unknown as Record<string, unknown>, patch);

const initialState = { ...getState() };

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

beforeEach(async () => {
  await initI18n("en");
  apiMock.mockReset();
  apiMock.mockImplementation(async (path) => path === "/assistant/leaders"
    ? { leaders: [{ id: "dir_core", name: "Core Platform" }] }
    : {});
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  history.replaceState(null, "", "/");
  seed(initialState);
  resetDirectionTree();
  vi.restoreAllMocks();
  await initI18n("zh-Hans");
});

describe("Direction detail", () => {
  it("shows the direction's projected tasks and linked sessions under todos_v2 and returns to the To-dos history entry", async () => {
    const tasks = Array.from({ length: 6 }, (_, index) => ({
      id: `projected-${index}`,
      title: `Projected task ${index + 1}`,
      state: index === 0 ? "needs_you" : "planned",
    }));
    const read = apiMock.getMockImplementation()!;
    apiMock.mockImplementation((path, init) => {
      if (path === DIRECTION_TREE_PATH) {
        return Promise.resolve({ directions: [{ id: "dir_core", name: "Core Platform", counts: { needs_you: 1 }, tasks }] });
      }
      if (path === "/assistant/directions/dir_core") {
        return Promise.resolve({ id: "dir_core", name: "Core Platform", sessions: [
          { machine_id: "m1", session_id: "linked-review", title: "Linked review", source: "owner", state: "idle" },
        ] });
      }
      return read(path, init);
    });
    seed({ features: ["direction_sessions"], todos: [], assistant: { machine_id: "m1", main: "main", conversations: [], todos_v2: true } });
    history.pushState({ fromTodos: true }, "", "/todos?direction=dir_core");
    const backSpy = vi.spyOn(history, "back").mockImplementation(() => {});

    await act(async () => root.render(<DirectionDetail id="dir_core" />));
    await act(async () => { await vi.dynamicImportSettled(); });
    await flush();

    const summary = host.querySelector('[data-testid="direction-detail-todos-summary"]')!;
    expect([...summary.querySelectorAll("li > button > span:first-child")].map((row) => row.textContent)).toEqual(tasks.map((task) => task.title));
    expect(summary.querySelectorAll('[data-task-state="planned"]')).toHaveLength(5);
    expect(summary.textContent).toContain(t("todos.v2_header_needs_you", { count: 1 }));
    expect(host.querySelector("h1")?.textContent).toBe("Core Platform");
    expect(host.querySelector('[data-testid="direction-filed-session-row"]')?.textContent).toContain("Linked review");

    const backBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) =>
      b.textContent?.includes(t("todos.back_to_list")),
    )!;
    await act(async () => backBtn.click());
    expect(backSpy).toHaveBeenCalledTimes(1);
  });

  it.each([false, true])("shows the scoped active preview with no direction tree (todos_v2=%s)", async (todosV2) => {
    const active = makeTodo("t_dir_1", "Build sync engine", { effective_direction_id: "dir_core" });
    const completed = makeTodo("t_dir_2", "Completed task", { direction_id: "dir_core", done_at: iso(HOUR) });
    const other = makeTodo("t_dir_3", "Another direction", { direction_id: "dir_other" });
    seed({ todos: [active, completed, other], assistant: { machine_id: "m1", main: "main", conversations: [], todos_v2: todosV2 } });
    await act(async () => root.render(<DirectionDetail id="dir_core" />));
    await flush();
    const summary = host.querySelector('[data-testid="direction-detail-todos-summary"]')!;
    expect([...summary.querySelectorAll("li")].map((row) => row.textContent)).toEqual([active.title]);
  });

  it("renders all projected direction tasks when the assistant profile omits todos_v2", async () => {
    const tasks = Array.from({ length: 6 }, (_, index) => ({
      id: `projected-no-flag-${index}`,
      title: `Projected task ${index + 1}`,
      state: "planned",
    }));
    const read = apiMock.getMockImplementation()!;
    apiMock.mockImplementation((path, init) => {
      if (path === DIRECTION_TREE_PATH) {
        return Promise.resolve({ directions: [{ id: "dir_core", name: "Core Platform", counts: { needs_you: 0 }, tasks }] });
      }
      return read(path, init);
    });
    seed({ todos: [], assistant: { machine_id: "m1", main: "main", conversations: [] } });

    await act(async () => root.render(<DirectionDetail id="dir_core" />));
    await flush();

    const summary = host.querySelector('[data-testid="direction-detail-todos-summary"]')!;
    expect([...summary.querySelectorAll("li > button > span:first-child")].map((row) => row.textContent)).toEqual(
      tasks.map((task) => task.title),
    );
  });
});
