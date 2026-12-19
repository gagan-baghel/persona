// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearTaskCache, getCachedTaskList } from "../../features/tasks";
import { t } from "../../i18n";
import { SIDEBAR_DEFAULT } from "../../lib/layout";
import { chooseManager, MANAGER_HEADER, resetManagerChoice } from "../../lib/manager-choice";
import { resetRoster, setRoster } from "../../lib/managers";
import { applyCompleteSessions, patchAssistant, reset } from "../../lib/store";
import { stateName } from "../../lib/state-labels";
import { RESIZE_STEP } from "../../ui/ResizeHandle";
import {
  resetTasksRailCollapsedForTest,
  TASKS_SPLIT_DEFAULT,
  TASKS_SPLIT_MAX,
  TASKS_SPLIT_MIN,
  TASKS_SPLIT_WIDTH_KEY,
} from "./tasks-split-layout";
import { TasksBasicPage } from "./TasksBasicPage";
import { TaskDetailView } from "./TaskDetailView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

interface MockObserverRecord {
  callback: IntersectionObserverCallback;
  options?: IntersectionObserverInit;
  targets: Set<Element>;
  disconnected: boolean;
}

const mockObservers: MockObserverRecord[] = [];

function triggerIntersection(target?: Element, isIntersecting = true) {
  for (const obs of [...mockObservers]) {
    if (obs.disconnected) continue;
    const matched = target ? (obs.targets.has(target) ? [target] : []) : [...obs.targets];
    if (!matched.length) continue;
    obs.callback(
      matched.map((el) => ({ isIntersecting, target: el } as IntersectionObserverEntry)),
      {} as IntersectionObserver,
    );
  }
}

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({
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

function json(body: unknown, status = 200, headers: Record<string, string> = {}) {
  return Promise.resolve(
    new Response(JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json", ...headers },
    }),
  );
}

const flush = async () => {
  for (let i = 0; i < 8; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

const setTextarea = (el: HTMLTextAreaElement, val: string) => {
  const desc = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!;
  desc.set!.call(el, val);
  el.dispatchEvent(new Event("input", { bubbles: true }));
};

function makeRichDetail(overrides: Record<string, unknown> = {}) {
  return {
    task: {
      id: "todo_cold_51",
      manager: "team-mgr",
      title: "Ship Core Tasks Web UI",
      notes: "Keep flat list minimal and fast.",
      phase: "needs_you",
      created_at: "2026-12-01T08:00:00Z",
      updated_at: "2026-12-01T10:30:00Z",
      done_at: null,
      seen_at: null,
      quiet: false,
      start_error: "Agent launcher timed out",
      wait: { kind: "user", reason: "Choose rollout scope" },
      agents: [
        {
          machine_id: "mac-studio",
          session_id: "sess_abc",
          linked_at: "2026-12-01T08:05:00Z",
          title: "Frontend worker",
          agent: "claude",
        },
      ],
      images: [
        {
          id: "img_1",
          mime: "image/png",
          width: 400,
          height: 300,
          url: "/api/v1/tasks/todo_cold_51/images/img_1?manager=team-mgr",
          name: "mockup.png",
        },
      ],
      brief: {
        id: "brief_1",
        created_at: "2026-12-01T08:00:00Z",
        started_by: "owner",
        goal: "Deliver minimalist /tasks list and 5-loop detail",
        expect_minutes: 45,
        out_of_bounds: ["Do not add kanban board"],
      },
      ask: {
        verdict: "Approve the flat /tasks release scope?",
        outcome: "decide",
        asked_at: "2026-12-01T10:00:00Z",
        recommend: "Ship flat core",
        options: [
          { label: "Ship flat core" },
          { label: "Hold for review" },
        ],
      },
      external_run: {
        source: "github_actions",
        run_id: "run-9001",
        status: "running",
        updated_at: "2026-12-01T10:25:00Z",
        summary: "CI web verification running",
        url: "https://example.com/runs/9001",
      },
      ...overrides,
    },
    criteria: [
      { criterion: "Zero board requests", state: "met", evidence: "Verified by unit tests" },
      { criterion: "Mobile 390px layout clean", state: "unchecked" },
    ],
    rounds: [{ round: 1, estimate_minutes: 45, verdict: "in_progress", summary: "Initial pass" }],
    decisions: [
      {
        id: "dec_1",
        todo_id: "todo_cold_51",
        question: "Icon choice?",
        choice: "Target icon",
        reason: "Distinct from todos checkbox",
        source: "manual",
        created_at: "2026-12-01T08:15:00Z",
      },
    ],
    gates: [
      {
        id: "blk_1",
        kind: "pr_merged",
        target: "https://github.com/nwverse/persona/pull/20112",
        state: "active",
        edge_epoch: 1,
        created_at: "2026-12-01T08:10:00Z",
        updated_at: "2026-12-01T08:10:00Z",
      },
      {
        id: "blk_2",
        kind: "manual_wait",
        target: "Legal sign-off",
        state: "active",
        edge_epoch: 1,
        created_at: "2026-12-01T08:11:00Z",
        updated_at: "2026-12-01T08:11:00Z",
      },
    ],
    links: [
      {
        id: "link_del",
        kind: "github_pr",
        external_ref: "nwverse/persona#20400",
        role: "delivery",
        delivery_state: "open",
        label: "P2-9 Web Core PR",
        url: "https://example.com/pr/20400",
        created_at: "2026-12-01T08:20:00Z",
        updated_at: "2026-12-01T08:20:00Z",
      },
      {
        id: "link_ref",
        kind: "doc",
        external_ref: "spec-v3",
        role: "reference",
        label: "Architecture Spec",
        created_at: "2026-12-01T08:20:00Z",
        updated_at: "2026-12-01T08:20:00Z",
      },
      {
        id: "link_ctx",
        kind: "kb_project",
        external_ref: "tasks-evolution",
        role: "context",
        label: "Tasks Evolution Context",
        created_at: "2026-12-01T08:20:00Z",
        updated_at: "2026-12-01T08:20:00Z",
      },
    ],
  };
}

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  localStorage.clear();
  clearTaskCache();
  resetManagerChoice();
  resetRoster();
  reset();
  resetTasksRailCollapsedForTest();
  mockObservers.length = 0;
  vi.stubGlobal(
    "IntersectionObserver",
    class MockIntersectionObserver {
      private readonly rec: MockObserverRecord;
      constructor(callback: IntersectionObserverCallback, options?: IntersectionObserverInit) {
        this.rec = { callback, options, targets: new Set(), disconnected: false };
        mockObservers.push(this.rec);
      }
      observe(el: Element) {
        this.rec.targets.add(el);
      }
      unobserve(el: Element) {
        this.rec.targets.delete(el);
      }
      disconnect() {
        this.rec.disconnected = true;
        this.rec.targets.clear();
      }
      takeRecords(): IntersectionObserverEntry[] {
        return [];
      }
    },
  );
  history.replaceState(null, "", "/tasks");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  URL.createObjectURL = vi.fn(() => "blob:mock-image");
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  clearTaskCache();
  resetManagerChoice();
  resetRoster();
  reset();
  resetTasksRailCollapsedForTest();
  vi.unstubAllGlobals();
});


describe("TasksBasicPage", () => {
  // Round 2 review finding 5: a three-digit Needs-you count must not clip the label or overflow the
  // track at the narrow pane widths (about 260 px) and 390 px. jsdom performs no layout, so this
  // component/DOM assertion pins the rendered content and the CSS grid contract that guarantees fit;
  // real-browser scrollWidth/clientWidth measurements are captured by the round-2 Playwright probe.
  it.each([260, 390])(
    "renders the 123 Needs-you count whole with the non-shrinking filter track at %spx",
    async (width) => {
      setRoster({
        default: "assistant",
        managers: [{ id: "assistant", name: "Default", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true }],
      });
      vi.stubGlobal(
        "fetch",
        vi.fn((input: string) => {
          const url = String(input);
          if (url === "/api/v1/managers") {
            return json({
              default: "assistant",
              managers: [{ id: "assistant", name: "Default", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true }],
            });
          }
          if (url.includes("/api/v1/tasks")) {
            return json({
              tasks: [
                {
                  id: "todo_123",
                  manager: "assistant",
                  title: "Awaiting your decision on the rollout",
                  phase: "needs_you",
                  updated_at: "2026-12-01T10:00:00Z",
                },
              ],
              counts: { open: 3, needs_you: 123, closed: 5 },
            });
          }
          return json({});
        }),
      );

      host.style.width = `${width}px`;
      act(() => root.render(<TasksBasicPage />));
      await flush();

      const track = host.querySelector<HTMLElement>(".tasks-core-filter-track[role='radiogroup']");
      expect(track).not.toBeNull();
      expect(track?.getAttribute("aria-label")).toBe(t("tasks-core.filter_label"));

      const needsButton = [...track!.querySelectorAll<HTMLButtonElement>('[role="radio"]')].find((b) =>
        b.textContent?.includes(t("tasks-core.filter_needs_you")),
      )!;
      expect(needsButton).toBeTruthy();

      const label = needsButton.querySelector<HTMLElement>(".tasks-core-filter-label")!;
      const count = needsButton.querySelectorAll("span")[1]!;
      expect(label.textContent?.trim()).toBe(t("tasks-core.filter_needs_you"));
      expect(count.textContent?.trim()).toBe("123");
      // The label keeps its nowrap class and never gets an ellipsis/truncation treatment.
      expect(label.className).toContain("tasks-core-filter-label");
      expect(label.className).not.toMatch(/truncate|ellipsis|text-overflow/);

      // The stylesheet contract: columns are at least max-content (the old equal thirds with min-w-0
      // and truncate forced "Needs you" to ellipsize), and labels never wrap.
      const css = readFileSync(join(__dirname, "tasks-core.css"), "utf8");
      expect(css).toMatch(
        /\.tasks-core-filter-track\s*\{[^}]*grid-template-columns:\s*repeat\(3,\s*minmax\(max-content,\s*1fr\)\)/s,
      );
      expect(css).toMatch(/\.tasks-core-filter-label\s*\{\s*white-space:\s*nowrap;\s*\}/);
      // The narrow breakpoint tightens button padding/gap so the 260 px pane still fits.
      expect(css).toMatch(/@media\s*\(max-width:\s*420px\)[\s\S]*?\.tasks-core-filter-track button/);
    },
  );

  it.each([
    { scope: "a single assistant", target: null },
    { scope: "the default assistant on a mixed-capability hub", target: "assistant" },
  ])("loads, pages and creates tasks for $scope", async ({ target }) => {
    const roster = {
      default: "assistant",
      managers: [{ id: "assistant", name: "Default", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true }],
    };
    if (target) {
      roster.managers.push({ id: "team-mgr", name: "Team", online: true, tasks_contracts_v1: false, tasks_write_routes_v1: false });
    }
    setRoster(roster);

    const requestedUrls: string[] = [];
    const taskManagers: (string | null)[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        requestedUrls.push(url);
        if (url === "/api/v1/managers") return json(roster);
        if (url.startsWith("/api/v1/tasks")) {
          const manager = new Headers(init?.headers).get(MANAGER_HEADER);
          taskManagers.push(manager);
          if (target && manager !== target) {
            return json({ code: "tasks_contracts_unavailable", error: "off" }, 409);
          }
        }
        if (url.includes("/api/v1/tasks") && init?.method === "POST") {
          return json({
            task: {
              id: "todo_created",
              manager: "assistant",
              title: "Draft release notes",
              notes: "Short summary",
              created_at: "2026-12-01T12:00:00Z",
              updated_at: "2026-12-01T12:00:00Z",
              quiet: false,
            },
          });
        }
        if (url.includes("cursor=page2")) {
          return json({
            tasks: [
              {
                id: "todo_3",
                manager: "assistant",
                title: "Second page item",
                phase: "idle",
                updated_at: "2026-12-01T07:00:00Z",
              },
            ],
            counts: { open: 2, closed: 1, needs_you: 1 },
          });
        }
        if (url.includes("filter=closed")) {
          return json({
            tasks: [
              {
                id: "todo_2",
                manager: "assistant",
                title: "Completed migration",
                phase: "done",
                updated_at: "2026-12-01T09:00:00Z",
              },
            ],
            counts: { open: 2, closed: 1, needs_you: 1 },
          });
        }
        if (url.startsWith("/api/v1/tasks")) {
          return json({
            tasks: [
              {
                id: "todo_1",
                manager: "assistant",
                title: "Review API contract",
                phase: "needs_you",
                updated_at: "2026-12-01T11:00:00Z",
                wait: { kind: "user", reason: "Confirm schema" },
              },
            ],
            counts: { open: 2, closed: 1, needs_you: 1 },
            next_cursor: "page2",
          });
        }
        return json({});
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    expect(taskManagers).toEqual([target]);
    expect(requestedUrls.some((u) => u.includes("/api/v1/tasks") && u.includes("filter=active"))).toBe(true);
    expect(getCachedTaskList(target ?? undefined, "active")?.tasks).toHaveLength(1);

    // Zero board requests and zero legacy /todos requests.
    expect(requestedUrls.some((u) => u.includes("board"))).toBe(false);
    expect(requestedUrls.some((u) => u.includes("/todos"))).toBe(false);
    expect(host.textContent).toContain("Review API contract");
    expect(host.textContent).toContain("Confirm schema");
    expect(host.textContent).not.toContain("Completed migration");

    // Visual cleanup: no duplicate subtitle counts under header and no legacy double dot+pill status noise.
    expect(host.querySelector("header p")).toBeNull();
    expect(host.querySelector(".tasks-core-dot")).toBeNull();
    expect(host.querySelector('[data-testid="tasks-flat-list"] .tasks-core-pill')).toBeNull();
    expect(host.querySelector('[data-task-row="todo_1"]')?.getAttribute("data-needs-you")).toBe("true");

    const status = host.querySelector('[data-task-row="todo_1"] .tasks-core-status[data-tone="attention"]');
    expect(status?.textContent).toBe(t("tasks-core.phase_needs_you"));
    expect(status?.querySelector(".tasks-core-status-dot")).toBeTruthy();
    const styles = readFileSync(join(__dirname, "tasks-core.css"), "utf8");
    expect(styles).not.toContain("data-needs-you");
    expect(styles).toMatch(/\.tasks-core-status-dot\s*\{\s*width: 6px;\s*height: 6px;/);

    // No persistent Load more button; IntersectionObserver sentinel auto-loads page 2.
    const sentinel = host.querySelector('[data-testid="tasks-load-more-sentinel"]')!;
    expect(sentinel).toBeTruthy();
    expect(mockObservers.some((o) => !o.disconnected && o.options?.rootMargin === "160px")).toBe(true);
    act(() => triggerIntersection(sentinel, true));
    await flush();
    expect(host.textContent).toContain("Second page item");
    expect(requestedUrls.some((u) => u.includes("filter=active") && u.includes("cursor=page2"))).toBe(true);

    // Switch filter to Done -> passes filter=closed and isolates cache per (manager, filter).
    const doneTab = [...host.querySelectorAll('[role="radio"]')].find((el) => el.textContent?.includes(t("tasks-core.filter_done"))) as HTMLElement;
    act(() => doneTab.click());
    await flush();
    expect(requestedUrls.some((u) => u.includes("filter=closed"))).toBe(true);
    expect(getCachedTaskList(target ?? undefined, "done")?.tasks.map((x) => x.id)).toEqual(["todo_2"]);
    expect(getCachedTaskList(target ?? undefined, "active")?.tasks.map((x) => x.id)).toEqual(["todo_1", "todo_3"]);
    expect(host.textContent).toContain("Completed migration");
    expect(host.textContent).not.toContain("Review API contract");

    // Quick create task (compact header button keeps full accessible label).
    const newBtn = host.querySelector<HTMLButtonElement>('[data-testid="tasks-new-btn"]')!;
    expect(newBtn).not.toBeNull();
    expect(newBtn.textContent?.trim()).toBe(t("tasks-core.new_task_short"));
    expect(newBtn.getAttribute("aria-label")).toBe(t("tasks-core.new_task"));
    act(() => newBtn.click());
    await flush();
    const form = host.querySelector<HTMLFormElement>('[data-testid="tasks-create-form"]')!;
    const titleInput = form.querySelector<HTMLInputElement>("input")!;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    act(() => {
      setter.call(titleInput, "Draft release notes");
      titleInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => {
      form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    await flush();
    expect(location.pathname).toBe("/tasks/todo_created");
    expect(new Set(taskManagers)).toEqual(new Set([target, "assistant"]));
  });

  it("opens the creation controls only after the roster advertises write routes", async () => {
    const writes: { manager: string | null; body: unknown }[] = [];
    const manager = { id: "assistant", name: "Default", online: true, tasks_contracts_v1: true };
    const roster = { default: manager.id, managers: [manager] };
    vi.stubGlobal("fetch", vi.fn((url: string, init?: RequestInit) => {
      if (url === "/api/v1/managers") return json({ ...roster, managers: [] });
      if (url === "/api/v1/tasks" && init?.method === "POST") {
        writes.push({ manager: new Headers(init.headers).get(MANAGER_HEADER), body: JSON.parse(String(init.body)) });
        return json({ task: { id: "created", manager: manager.id, title: "New task" } });
      }
      return json({ tasks: [{ id: "existing", manager: manager.id, title: "Existing task", phase: "idle" }] });
    }));

    act(() => root.render(<TasksBasicPage />));
    await flush();

    expect(host.textContent).toContain("Existing task");
    expect(host.querySelector('[data-testid="tasks-new-btn"]')).toBeNull();
    expect(host.querySelector('[data-testid="tasks-quick-add"]')).toBeNull();

    act(() => setRoster(roster));
    expect(host.querySelector('[data-testid="tasks-new-btn"]')).toBeNull();
    expect(host.querySelector('[data-testid="tasks-quick-add"]')).toBeNull();
    expect(writes).toEqual([]);

    act(() => setRoster({ ...roster, managers: [{ ...manager, tasks_write_routes_v1: true }] }));
    expect(host.querySelector('[data-testid="tasks-new-btn"]')).not.toBeNull();
    const input = host.querySelector<HTMLInputElement>('[data-testid="tasks-quick-add-input"]')!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "New task");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
    await flush();
    expect(writes).toEqual([{ manager: manager.id, body: { title: "New task" } }]);
  });

  it("uses the linked manager for a same-ID detail and the selected manager for creation", async () => {
    const current = { id: "assistant", name: "Default", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true };
    const older = { id: "team-mgr", name: "Team", online: true };
    const roster = { default: current.id, managers: [current] };
    setRoster(roster);
    const reads: (string | null)[] = [];
    const fetcher = vi.fn((url: string, init?: RequestInit) => {
      if (url === "/api/v1/managers") return json(roster);
      if (url === "/api/v1/tasks/shared") {
        const manager = new Headers(init?.headers).get(MANAGER_HEADER);
        reads.push(manager);
        return json(makeRichDetail({ id: "shared", manager, title: `Task from ${manager}`, images: [] }));
      }
      return json({ tasks: [] });
    });
    vi.stubGlobal("fetch", fetcher);

    act(() => root.render(<TasksBasicPage selectedId="shared" manager={older.id} />));
    await flush();
    expect(host.querySelector('[data-testid="task-title-display"]')?.textContent).toBe(`Task from ${older.id}`);
    expect(host.querySelector('[data-testid="task-toggle-done"]')).toBeNull();
    expect(host.querySelector('[data-testid="tasks-new-btn"]')).not.toBeNull();

    act(() => {
      setRoster({ ...roster, managers: [current, older] });
      chooseManager(older.id);
      root.render(<TasksBasicPage selectedId="shared" manager={current.id} />);
    });
    await flush();
    expect(reads).toEqual([older.id, current.id]);
    expect(host.querySelector('[data-testid="task-title-display"]')?.textContent).toBe(`Task from ${current.id}`);
    expect(host.querySelector('[data-testid="task-toggle-done"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tasks-new-btn"]')).toBeNull();
    expect(host.querySelector('[data-testid="tasks-quick-add"]')).toBeNull();
    expect(fetcher.mock.calls.some(([url]) => url.startsWith("/api/v1/todos"))).toBe(false);
  });

  it.each([
    { status: 403, code: "other_manager" },
    { status: 503, code: "assistant_offline" },
  ])("closes creation when the list read returns $code after advertising writes", async ({ status, code }) => {
    const roster = {
      default: "assistant",
      managers: [{ id: "assistant", name: "Default", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true }],
    };
    setRoster(roster);
    vi.stubGlobal("fetch", vi.fn((url: string) => url === "/api/v1/managers"
      ? json(roster)
      : json({ code, error: "List unavailable" }, status)));

    act(() => root.render(<TasksBasicPage />));
    await flush();
    expect(host.querySelector('[data-testid="tasks-list-error"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tasks-new-btn"]')).toBeNull();
    expect(host.querySelector('[data-testid="tasks-quick-add"]')).toBeNull();
  });

  // The search (#25604): on the managers with `q` once typing pauses where the roster says they search; on the loaded
  // titles, saying so, on an older hub or when the hub refuses it, until the words are cleared.
  it.each([
    { name: "searches on the managers", search: true, refuse: false },
    { name: "searches the loaded titles on an older hub", search: false, refuse: false },
    { name: "falls back to the loaded titles when the hub refuses the search", search: true, refuse: true },
  ])("$name", async ({ search, refuse }) => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const roster = {
      default: "assistant",
      managers: [{ id: "assistant", name: "Default", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true, tasks_search_v1: search }],
    };
    setRoster(roster);
    const queries: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url === "/api/v1/managers") return json(roster);
        if (!url.startsWith("/api/v1/tasks")) return json({});
        const q = new URL(url, "http://hub").searchParams.get("q") ?? "";
        queries.push(q);
        if (q && refuse) return json({ code: "task_search_unavailable", error: "can't search" }, 409);
        if (q === "release") {
          return json({ tasks: [{ id: "todo_notes", manager: "assistant", title: "Tidy up", phase: "idle", updated_at: "2026-12-01T10:00:00Z" }], counts: { open: 2, closed: 0, needs_you: 0 } });
        }
        if (q) return json({ tasks: [], counts: { open: 2, closed: 0, needs_you: 0 } });
        return json({
          tasks: [
            { id: "todo_release", manager: "assistant", title: "Release checklist", phase: "idle", updated_at: "2026-12-01T11:00:00Z" },
            { id: "todo_other", manager: "assistant", title: "Other work", phase: "idle", updated_at: "2026-12-01T09:00:00Z" },
          ],
          counts: { open: 2, closed: 0, needs_you: 0 },
        });
      }),
    );
    act(() => root.render(<TasksBasicPage />));
    await flush();
    const input = host.querySelector<HTMLInputElement>(`input[placeholder="${t("tasks-core.search_placeholder")}"]`)!;
    const type = (value: string) =>
      act(() => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
        input.dispatchEvent(new Event("input", { bubbles: true }));
      });
    type("release");
    await act(async () => {
      vi.advanceTimersByTime(350);
    });
    await flush();
    const rows = () => [...host.querySelectorAll("[data-task-row]")].map((el) => el.getAttribute("data-task-row"));
    const loadedOnly = () => host.querySelector('[data-testid="tasks-search-loaded-only"]');
    if (search && !refuse) {
      // The managers' answer: a notes match the loaded titles could not find; the counts stay whole.
      expect(queries).toEqual(["", "release"]);
      expect(rows()).toEqual(["todo_notes"]);
      expect(loadedOnly()).toBeNull();
    } else {
      // A refused search reads the whole list again (a revalidation of the page shown), as the iPhone does.
      expect(queries).toEqual(search ? ["", "release", ""] : [""]);
      expect(rows()).toEqual(["todo_release"]);
      expect(loadedOnly()?.textContent).toBe(t("tasks-core.search_loaded_only", { count: 2 }));
    }
    type("kyoto");
    await act(async () => {
      vi.advanceTimersByTime(350);
    });
    await flush();
    const empty = host.querySelector('[data-testid="tasks-list-empty"]')!;
    expect(empty.textContent).toContain(t("tasks-core.search_none_title", { query: "kyoto" }));
    const filterLabel = t("tasks-core.filter_active");
    expect(empty.textContent).toContain(
      search && !refuse
        ? t("tasks-core.search_none_hub", { filter: filterLabel })
        : t("tasks-core.search_none_loaded", { filter: filterLabel, count: 2 }),
    );
    // A refused search stays on the loaded rows: no second request with q.
    if (refuse) expect(queries.filter(Boolean)).toEqual(["release"]);
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="tasks-search-clear"]')!.click());
    await flush();
    expect(input.value).toBe("");
    expect(rows()).toEqual(["todo_release", "todo_other"]);
    vi.useRealTimers();
  });

  it("shows calm kernel-off state when backend returns 409 tasks_contracts_unavailable", async () => {
    vi.stubGlobal("fetch", vi.fn(() => json({ code: "tasks_contracts_unavailable", error: "off" }, 409)));
    act(() => root.render(<TasksBasicPage />));
    await flush();
    expect(host.querySelector('[data-testid="tasks-kernel-off"]')).not.toBeNull();
    expect(host.textContent).toContain(t("tasks-core.kernel_off_title"));
  });

  it("recovers from auto-load pagination failure via inline Retry without looping", async () => {
    let page2Attempts = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url.includes("cursor=page2")) {
          page2Attempts++;
          if (page2Attempts === 1) {
            return json({ error: "temporary timeout" }, 503);
          }
          return json({
            tasks: [
              {
                id: "todo_page2",
                manager: "assistant",
                title: "Recovered page 2 task",
                phase: "working",
                updated_at: "2026-12-01T08:00:00Z",
              },
            ],
            counts: { open: 2, closed: 0, needs_you: 0 },
          });
        }
        return json({
          tasks: [
            {
              id: "todo_page1",
              manager: "assistant",
              title: "First page task",
              phase: "working",
              updated_at: "2026-12-01T10:00:00Z",
            },
          ],
          counts: { open: 2, closed: 0, needs_you: 0 },
          next_cursor: "page2",
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    const sentinel = host.querySelector('[data-testid="tasks-load-more-sentinel"]')!;
    expect(sentinel).toBeTruthy();
    act(() => triggerIntersection(sentinel, true));
    await flush();

    // Failure pauses auto-load (removes sentinel) and renders compact error + Retry.
    expect(page2Attempts).toBe(1);
    expect(host.querySelector('[data-testid="tasks-load-more-error"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tasks-load-more-sentinel"]')).toBeNull();

    const retryBtn = host.querySelector<HTMLButtonElement>('[data-testid="tasks-load-more-retry"]')!;
    expect(retryBtn).toBeTruthy();
    act(() => retryBtn.click());
    await flush();

    expect(page2Attempts).toBe(2);
    expect(host.querySelector('[data-testid="tasks-load-more-error"]')).toBeNull();
    expect(host.textContent).toContain("Recovered page 2 task");
  });

  it("stops legacy mixed-page auto-paging once all active tasks are loaded, avoiding endless closed history", async () => {
    const requestedUrls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        requestedUrls.push(url);
        // Simulate an older server that ignores ?filter=active and returns 1 active + 1 closed with a cursor to 500 more closed tasks.
        return json({
          tasks: [
            {
              id: "todo_open_1",
              manager: "assistant",
              title: "Only open task",
              phase: "working",
              updated_at: "2026-12-01T11:00:00Z",
            },
            {
              id: "todo_closed_1",
              manager: "assistant",
              title: "Old closed task",
              phase: "done",
              updated_at: "2026-12-01T08:00:00Z",
            },
          ],
          counts: { open: 1, closed: 523, needs_you: 0 },
          next_cursor: "closed_history_page2",
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    expect(host.textContent).toContain("Only open task");
    expect(host.textContent).not.toContain("Old closed task");
    // Already collected counts.open (1) on mixed response: sentinel is not mounted so closed history is never paged.
    expect(host.querySelector('[data-testid="tasks-load-more-sentinel"]')).toBeNull();
    expect(requestedUrls.filter((u) => u.includes("cursor="))).toHaveLength(0);
  });

  it("hides assistant name in single-assistant view on multi-manager hubs and shows it in multi-assistant aggregate view", async () => {
    // 1. Multi-manager hub viewing one selected assistant ("asuna"): rows must NOT repeat "Asuna".
    setRoster({
      default: "asuna",
      managers: [
        { id: "asuna", name: "Asuna", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
        { id: "team-mgr", name: "Team", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
      ],
    });
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url === "/api/v1/managers") {
          return json({
            default: "asuna",
            managers: [
              { id: "asuna", name: "Asuna", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
              { id: "team-mgr", name: "Team", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
            ],
          });
        }
        return json({
          tasks: [
            {
              id: "todo_single_1",
              manager: "asuna",
              title: "Polish Core Tasks list",
              phase: "working",
              updated_at: "2026-12-01T11:00:00Z",
            },
          ],
          counts: { open: 1, closed: 0, needs_you: 0 },
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    expect(host.textContent).toContain("Polish Core Tasks list");
    expect(host.querySelector('[data-testid="task-row-manager"]')).toBeNull();
    expect(host.querySelector('[data-task-row="todo_single_1"]')?.textContent).not.toContain("Asuna");

    // 2. True aggregate multi-assistant view (!listManager with tasks across multiple assistants): rows show assistant names.
    act(() => root.unmount());
    clearTaskCache();
    resetRoster();
    root = createRoot(host);
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url === "/api/v1/managers") return json({ error: "not found" }, 404);
        return json({
          tasks: [
            {
              id: "todo_agg_1",
              manager: "asuna",
              title: "First assistant task",
              phase: "working",
              updated_at: "2026-12-01T11:00:00Z",
            },
            {
              id: "todo_agg_2",
              manager: "team-mgr",
              title: "Second assistant task",
              phase: "needs_you",
              updated_at: "2026-12-01T10:00:00Z",
            },
          ],
          counts: { open: 2, closed: 0, needs_you: 1 },
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    const managerLabels = [...host.querySelectorAll('[data-testid="task-row-manager"]')].map((el) => el.textContent);
    expect(managerLabels).toEqual(["asuna", "team-mgr"]);
  });

  it("invalidates sibling filter caches on Refresh so switching tabs fetches fresh tasks", async () => {
    let closedFetches = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url.includes("filter=closed")) {
          closedFetches++;
          return json({
            tasks: [
              {
                id: `todo_done_v${closedFetches}`,
                manager: "assistant",
                title: `Done version ${closedFetches}`,
                phase: "done",
                updated_at: "2026-12-01T09:00:00Z",
              },
            ],
            counts: { open: 1, closed: closedFetches, needs_you: 0 },
          });
        }
        return json({
          tasks: [
            {
              id: "todo_open_1",
              manager: "assistant",
              title: "Active item",
              phase: "working",
              updated_at: "2026-12-01T11:00:00Z",
            },
          ],
          counts: { open: 1, closed: closedFetches || 1, needs_you: 0 },
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    const doneTab = [...host.querySelectorAll('[role="radio"]')].find((el) => el.textContent?.includes(t("tasks-core.filter_done"))) as HTMLElement;
    const activeTab = [...host.querySelectorAll('[role="radio"]')].find((el) => el.textContent?.includes(t("tasks-core.filter_active"))) as HTMLElement;

    act(() => doneTab.click());
    await flush();
    expect(host.textContent).toContain("Done version 1");
    expect(closedFetches).toBe(1);

    act(() => activeTab.click());
    await flush();
    // Click Refresh on Active tab -> evicts Done tab cache.
    const refreshBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("tasks-core.refresh")}"]`)!;
    act(() => refreshBtn.click());
    await flush();
    expect(getCachedTaskList(undefined, "done")).toBeUndefined();

    act(() => doneTab.click());
    await flush();
    expect(closedFetches).toBe(2);
    expect(host.textContent).toContain("Done version 2");
  });

  it.each([
    { server: "a legacy server returning mixed phases", legacy: true },
    { server: "a server filtering before pagination", legacy: false },
  ])("includes owner reviews and pages Needs you with $server", async ({ legacy }) => {
    const task = (id: string, title: string, phase: string, updated_at: string) => ({
      id, manager: "assistant", title, phase, updated_at,
    });
    const decision = task("todo_decide", "Make a rollout decision", "needs_you", "2026-12-01T11:00:00Z");
    const review = task("todo_review", "Review the research report", "pending_review", "2026-12-01T10:30:00Z");
    const deferred = task("todo_deferred", "Decide later", "needs_you", "2026-12-01T09:00:00Z");
    const closed = task("todo_closed", "Closed task", "done", "2026-12-01T08:00:00Z");
    const counts = { open: 3, closed: 500, needs_you: legacy ? 1 : 3 };
    const requestedCursors: (string | null)[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const params = new URL(String(input), "http://localhost").searchParams;
        if (params.get("filter") !== "needs_you") return json({ tasks: [review], counts });
        const cursor = params.get("cursor");
        requestedCursors.push(cursor);
        if (cursor === "page2") {
          return json({ tasks: [deferred], counts, next_cursor: legacy ? "closed_history" : undefined });
        }
        return json({ tasks: legacy ? [decision, review, closed] : [decision, review], counts, next_cursor: "page2" });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();
    expect(host.textContent).toContain(review.title);

    const needsTab = [...host.querySelectorAll<HTMLButtonElement>('[role="radio"]')].find((el) =>
      el.textContent?.includes(t("tasks-core.filter_needs_you")),
    )!;
    act(() => needsTab.click());
    await flush();

    expect(host.textContent).toContain(decision.title);
    expect(host.textContent).toContain(review.title);
    expect(host.textContent).not.toContain(closed.title);
    // The legacy count underreports, and paging must still reach the remaining open task.
    const sentinel = host.querySelector('[data-testid="tasks-load-more-sentinel"]')!;
    expect(sentinel).toBeTruthy();
    act(() => triggerIntersection(sentinel));
    await flush();

    expect(host.textContent).toContain(deferred.title);
    expect(host.querySelector('[data-testid="tasks-load-more-sentinel"]')).toBeNull();
    expect(requestedCursors).toEqual([null, "page2"]);
  });

  it("auto-continues across rolling-upgrade empty pages and stops at the consecutive empty-page safety cap", async () => {
    const requestedCursors: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        const parsed = new URL(url, "http://localhost");
        const cursor = parsed.searchParams.get("cursor") ?? "initial";
        requestedCursors.push(cursor);
        if (parsed.searchParams.get("filter") === "needs_you") {
          // Simulate an anomalous server returning rotating cursors with empty pages forever.
          const step = cursor === "initial" ? 1 : Number(cursor.replace("empty_", "")) + 1;
          return json({
            tasks: [],
            counts: { open: 20, closed: 0, needs_you: 1 },
            next_cursor: `empty_${step}`,
          });
        }
        // Active tab: page 1 returns an empty filtered page, page 2 is also empty, page 3 has the task.
        if (cursor === "initial") {
          return json({ tasks: [], counts: { open: 1, closed: 50, needs_you: 0 }, next_cursor: "p2" });
        }
        if (cursor === "p2") {
          return json({ tasks: [], counts: { open: 1, closed: 50, needs_you: 0 }, next_cursor: "p3" });
        }
        return json({
          tasks: [
            {
              id: "todo_found_p3",
              manager: "assistant",
              title: "Found after empty filtered pages",
              phase: "working",
              updated_at: "2026-12-01T11:00:00Z",
            },
          ],
          counts: { open: 1, closed: 50, needs_you: 0 },
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    // Automatically walked initial -> p2 -> p3 without getting stuck on unchanged height.
    expect(requestedCursors).toEqual(["initial", "p2", "p3"]);
    expect(host.textContent).toContain("Found after empty filtered pages");

    // Switch to Needs you where every page is empty with a fresh cursor: stops cleanly after the safety cap (8).
    requestedCursors.length = 0;
    const needsTab = [...host.querySelectorAll('[role="radio"]')].find((el) =>
      el.textContent?.includes(t("tasks-core.filter_needs_you")),
    ) as HTMLElement;
    act(() => needsTab.click());
    for (let i = 0; i < 4; i++) {
      await flush();
    }

    // 1 initial request + 8 bounded auto-continuation requests, then stops cleanly in empty state.
    expect(requestedCursors).toHaveLength(9);
    expect(host.querySelector('[data-testid="tasks-list-empty"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tasks-loading-more"]')).toBeNull();
  });

  it("creates tasks via inline top quick-add on Enter, refreshes list, keeps focus, and exposes View details toast action (P4-14d)", async () => {
    const roster = {
      default: "assistant",
      managers: [{ id: "assistant", name: "Default", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true }],
    };
    setRoster(roster);
    let createdCount = 0;
    const createdTitles: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        if (url === "/api/v1/managers") return json(roster);
        if (url === "/api/v1/tasks" && init?.method === "POST") {
          const body = JSON.parse(String(init.body)) as { title: string };
          createdCount++;
          createdTitles.push(body.title);
          return json({
            task: {
              id: `todo_quick_${createdCount}`,
              manager: "assistant",
              title: body.title,
              notes: "",
              created_at: "2026-12-01T12:00:00Z",
              updated_at: "2026-12-01T12:00:00Z",
              quiet: false,
            },
          });
        }
        return json({
          tasks: createdTitles.map((title, idx) => ({
            id: `todo_quick_${idx + 1}`,
            manager: "assistant",
            title,
            phase: "idle",
            updated_at: "2026-12-01T12:00:00Z",
          })),
          counts: { open: createdTitles.length, closed: 0, needs_you: 0 },
        });
      }),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    const quickInput = host.querySelector<HTMLInputElement>('[data-testid="tasks-quick-add-input"]')!;
    expect(quickInput).not.toBeNull();
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;

    act(() => {
      quickInput.focus();
      setter.call(quickInput, "Capture quick task");
      quickInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => {
      quickInput.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });
    await flush();

    expect(createdTitles).toEqual(["Capture quick task"]);
    expect(quickInput.value).toBe("");
    expect(host.textContent).toContain("Capture quick task");
    // Does not force navigation away from the list so rapid capture stays uninterrupted.
    expect(location.pathname).toBe("/tasks");
  });

  it("supports desktop left-rail collapse/expand in List empty placeholder and TaskDetailView (loading, error, loaded) without duplicate sidebar controls or narrow/drawer leaks (#24130 P4-23)", async () => {
    let resolveDetail: ((res: Response) => void) | null = null;
    let detailMode: "pending" | "error" | "ok" = "pending";
    const onToggleSidebar = vi.fn();

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = new URL(input, "http://hub.example.com");
        if (url.pathname === "/api/v1/tasks") {
          return json({
            tasks: [
              {
                id: "todo_r1",
                manager: "team-mgr",
                title: "Verify unified rail toggle",
                phase: "working",
                updated_at: "2026-12-06T08:00:00Z",
              },
            ],
            counts: { open: 1, closed: 0, needs_you: 0 },
          });
        }
        if (url.pathname === "/api/v1/tasks/todo_r1") {
          if (detailMode === "pending") {
            return new Promise<Response>((resolve) => {
              resolveDetail = resolve;
            });
          }
          if (detailMode === "error") {
            return json({ error: "temporary_failure" }, 503);
          }
          return json(makeRichDetail({ id: "todo_r1", title: "Verify unified rail toggle" }));
        }
        if (url.pathname === "/api/v1/tasks/todo_r1/timeline") {
          return json({ events: [] });
        }
        return json({});
      }),
    );

    // 1. Desktop List view empty placeholder has matching rail toggle and collapses .tasks-core-list-pane smoothly.
    act(() => root.render(<TasksBasicPage onToggleSidebar={onToggleSidebar} />));
    await flush();

    const listPane = host.querySelector<HTMLElement>(".tasks-core-list-pane")!;
    const placeholderBar = host.querySelector<HTMLElement>('[data-testid="tasks-placeholder-bar"]')!;
    const placeholderToggle = placeholderBar.querySelector<HTMLButtonElement>('[data-testid="tasks-toggle-rail"]')!;
    expect(placeholderToggle).not.toBeNull();
    expect(placeholderToggle.getAttribute("aria-pressed")).toBe("false");
    expect(placeholderToggle.getAttribute("aria-label")).toBe(t("tasks-core.collapse_sidebar"));
    expect(listPane.getAttribute("data-collapsed")).toBe("false");
    expect(host.querySelector('[role="separator"]')).not.toBeNull();

    act(() => placeholderToggle.click());
    await flush();
    expect(listPane.getAttribute("data-collapsed")).toBe("true");
    expect(listPane.getAttribute("data-rail-animating")).toBe("true");
    expect(listPane.getAttribute("aria-hidden")).toBe("true");
    expect(listPane.hasAttribute("inert")).toBe(true);
    expect(host.querySelector('[role="separator"]')).toBeNull();
    expect(placeholderToggle.getAttribute("aria-pressed")).toBe("true");
    expect(placeholderToggle.getAttribute("aria-label")).toBe(t("tasks-core.expand_sidebar"));

    // 2. Opening a task while collapsed keeps the rail collapsed during loading and exposes the toggle in fallbackHeaderBar (not lg:hidden).
    act(() => root.render(<TasksBasicPage selectedId="todo_r1" manager="team-mgr" onToggleSidebar={onToggleSidebar} />));
    await flush();
    expect(host.querySelector('[data-testid="task-detail-loading"]')).not.toBeNull();
    const loadingBar = host.querySelector<HTMLElement>('[data-testid="task-detail-fallback-bar"]')!;
    expect(loadingBar.className).not.toContain("lg:hidden");
    const loadingToggle = loadingBar.querySelector<HTMLButtonElement>('[data-testid="tasks-toggle-rail"]')!;
    expect(loadingToggle).not.toBeNull();
    expect(loadingToggle.getAttribute("aria-pressed")).toBe("true");
    // No duplicate app-sidebar button beside the rail toggle in TaskDetailView.
    expect(loadingBar.querySelector(`[aria-label="${t("app.sidebar")}"]`)).toBeNull();

    // 3. Error fallback header also allows expanding the collapsed left rail.
    detailMode = "error";
    act(() => {
      resolveDetail?.(new Response(JSON.stringify({ error: "temporary_failure" }), { status: 503, headers: { "Content-Type": "application/json" } }));
    });
    await flush();
    expect(host.querySelector('[data-testid="task-detail-error"]')).not.toBeNull();
    const errorBar = host.querySelector<HTMLElement>('[data-testid="task-detail-fallback-bar"]')!;
    expect(errorBar.className).not.toContain("lg:hidden");
    const errorToggle = errorBar.querySelector<HTMLButtonElement>('[data-testid="tasks-toggle-rail"]')!;
    expect(errorToggle.getAttribute("aria-pressed")).toBe("true");
    act(() => errorToggle.click());
    await flush();
    expect(host.querySelector<HTMLElement>(".tasks-core-list-pane")?.getAttribute("data-collapsed")).toBe("false");
    expect(errorToggle.getAttribute("aria-pressed")).toBe("false");

    // 4. Loaded TaskDetailView sticky bar shows a single rail toggle (no duplicate app-sidebar button) and toggles the left rail.
    detailMode = "ok";
    const retryBtn = host.querySelector<HTMLButtonElement>('[data-testid="task-detail-error"] button:not([data-testid="tasks-toggle-rail"])')!;
    act(() => retryBtn.click());
    await flush();
    const stickyBar = host.querySelector<HTMLElement>('[data-testid="task-detail-sticky-bar"]')!;
    expect(stickyBar).not.toBeNull();
    expect(stickyBar.querySelector(`[aria-label="${t("app.sidebar")}"]`)).toBeNull();
    const detailToggle = stickyBar.querySelector<HTMLButtonElement>('[data-testid="tasks-toggle-rail"]')!;
    expect(detailToggle).not.toBeNull();
    expect(detailToggle.getAttribute("aria-pressed")).toBe("false");
    act(() => detailToggle.click());
    await flush();
    expect(detailToggle.getAttribute("aria-pressed")).toBe("true");
    expect(host.querySelector<HTMLElement>(".tasks-core-list-pane")?.getAttribute("data-collapsed")).toBe("true");

    // 5. Standalone TaskDetailView (e.g. quick-peek drawer without onToggleRail) does NOT render the rail toggle.
    act(() =>
      root.render(
        <TaskDetailView
          taskId="todo_r1"
          manager="team-mgr"
          onOpenTask={vi.fn()}
        />,
      ),
    );
    await flush();
    expect(host.querySelector('[data-testid="task-detail-view"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tasks-toggle-rail"]')).toBeNull();

    // 6. Narrow single-pane viewport hides desktop rail toggle and keeps rail uncollapsed cleanly.
    const origMatchMedia = window.matchMedia;
    const narrowMatchMedia = ((query: string) => ({
      matches: query === "(max-width: 767px)",
      media: query,
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent: () => false,
    })) as typeof window.matchMedia;
    vi.stubGlobal("matchMedia", narrowMatchMedia);
    // Reset viewport cached MediaQueryLists by rendering with ONE_PANE already matched in TaskDetailView with onBack.
    act(() =>
      root.render(
        <TaskDetailView
          taskId="todo_r1"
          manager="team-mgr"
          onBack={vi.fn()}
          onToggleSidebar={onToggleSidebar}
        />,
      ),
    );
    await flush();
    expect(host.querySelector('[data-testid="tasks-toggle-rail"]')).toBeNull();
    expect(host.querySelector('[data-testid="task-detail-sticky-bar"]')?.textContent).toContain(t("tasks-core.back_to_list"));
    vi.stubGlobal("matchMedia", origMatchMedia);
  });
});

describe("TaskDetailView independent (manager, id) cold read and 5 closed loops", () => {
  it.each([true, false])("shares the task tabs and hides only a matching latest wait (match %s)", async (match) => {
    const at = "2026-12-01T10:30:00Z";
    const reason = "Choose rollout scope";
    const detail = makeRichDetail({ images: [], start_error: "", notes: "Read the plan.\n".repeat(15) });
    const manager = "team-mgr";
    chooseManager(manager);
    applyCompleteSessions([{ machine_id: "mac-studio", session_id: "sess_abc", title: "Plan", cwd: "/", status: "working", state: "working", updated_at: at }], [], {
      features: ["todo_timeline"], assistant: { machine_id: "example", manager, conversations: [], task_detail_tabs: true },
    });
    vi.stubGlobal("fetch", vi.fn((input: string) => {
      const url = new URL(input, location.origin);
      // W2-S3: the round-history reader uses /tasks/{id}/rounds, the same {rounds} page as the legacy
      // /todos/{id}/timeline; /tasks/{id}/timeline is the separate {events} lifecycle stream.
      if (url.pathname.endsWith("/rounds") || (url.pathname.includes("/todos/") && url.pathname.endsWith("/timeline"))) {
        return json({ rounds: [{ id: "r1", at, kind: "start", entries: [
          { id: "first", type: "instruction", at, actor: { kind: "owner" }, text: "Plan the release" },
          { id: "latest", type: "report", at, actor: { kind: "persona" }, text: match ? reason : "Tests passed" },
        ] }] });
      }
      if (url.pathname.endsWith("/timeline")) return json({ events: [] });
      return json(detail);
    }));
    act(() => root.render(<TaskDetailView taskId={detail.task.id} manager={manager} />));
    const byId = (id: string) => host.querySelector<HTMLElement>(`[data-testid="${id}"]`);
    const tab = (name: string) => host.querySelector<HTMLButtonElement>(`[data-tab="${name}"]`)!;
    // The task fetch mounts the lazy timeline wrapper, which loads the activity view in turn.
    await flush();
    await act(async () => { await vi.dynamicImportSettled(); });
    await act(async () => { await vi.dynamicImportSettled(); });
    await flush();
    expect(tab("progress")?.textContent).toContain("2");
    expect(host.querySelectorAll('[role="tablist"] > [role="tab"]')).toHaveLength(2);
    expect(host.querySelectorAll('[role="tabpanel"]:not([hidden])')).toHaveLength(1);
    expect(byId("task-notes-section")!.compareDocumentPosition(tab("overview")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(byId("task-ask-card")!.closest('[role="tabpanel"]')).toBeNull();
    expect(byId("task-links-section")!.querySelector<HTMLAnchorElement>("a[data-task-link-anchor]")?.href).toBe(detail.links[0].url);
    expect(byId("task-brief-section")!.closest(".task-detail-columns")?.contains(byId("task-agents-section"))).toBe(true);
    expect(byId("task-criteria-list")!.querySelector(".task-criterion-number")?.textContent).toBe("01");
    expect(host.querySelector("[data-agent-communication-scopes]")).toBeNull();
    expect(byId("task-timeline-section")).toBeNull();
    expect(host.querySelector(".task-hint")).not.toBeNull();
    expect(byId("task-notes-display")?.lastElementChild).toBe(byId("task-notes-toggle"));
    act(() => byId("task-notes-toggle")!.click());
    act(() => tab("progress").click());
    expect(byId("task-notes-toggle")?.getAttribute("aria-expanded")).toBe("true");
    expect(byId("task-wait-info")?.textContent ?? "").toBe(match ? "" : reason);
    expect(byId("task-detail-wait-banner")).toBeNull();
    expect(byId("todo-timeline-entry")!.querySelector("svg")).toBeNull();
    expect(byId("todo-timeline-entry")!.textContent).toContain(match ? reason : "Tests passed");
    act(() => tab("overview").click());
    expect(byId("task-links-section")!.closest('[role="tabpanel"]')?.hasAttribute("hidden")).toBe(false);
    expect(byId("task-ask-card")!.querySelector("button")).not.toBeNull();
    act(() => byId("task-notes-edit-btn")!.click());
    act(() => setTextarea(byId("task-notes-input") as HTMLTextAreaElement, "Draft in progress"));
    act(() => patchAssistant({ task_detail_tabs: false }));
    expect(host.querySelector('[role="tablist"]')).toBeNull();
    expect(byId("task-detail-wait-banner")?.textContent).toContain(reason);
    expect((byId("task-notes-input") as HTMLTextAreaElement).value).toBe("Draft in progress");
  });

  it.each(["pending_review", "done", "cancelled"])("keeps the review and lifecycle actions for %s", async (phase) => {
    const pending = phase === "pending_review";
    const at = "2026-12-01T10:30:00Z";
    const path = "/api/v1/tasks/todo_review";
    const task = {
      id: "todo_review", manager: "assistant", title: "Review the research report", phase,
      created_at: at, updated_at: at, agents: [],
      ...(pending ? { ask: { verdict: "Review the findings", asked_at: at } } : { done_at: at }),
    };
    const writes: unknown[] = [];
    vi.stubGlobal("fetch", vi.fn((input: string, init?: RequestInit) => {
      const url = String(input);
      if (init?.body) writes.push({ url, method: init.method, body: JSON.parse(String(init.body)) });
      return url.endsWith("/timeline") ? json({ events: [] }) : json({ task });
    }));

    act(() => root.render(<TaskDetailView taskId={task.id} manager={task.manager} />));
    await flush();

    const button = (key: string) => [...host.querySelectorAll("button")].find((el) => el.textContent?.trim() === t(key));
    const accept = button("tasks-core.ask_accept");
    const reopen = button("tasks-core.action_reopen");
    expect(Boolean(button("tasks-core.action_complete"))).toBe(pending);
    expect(Boolean(accept)).toBe(pending);
    expect(Boolean(reopen)).toBe(!pending);

    act(() => (pending ? accept! : reopen!).click());
    await flush();
    expect(writes).toEqual(pending
      ? [{ url: `${path}/accept`, method: "POST", body: { asked_at: at } }]
      : [{ url: path, method: "PATCH", body: { done: false } }]);
  });

  it("cold-reads a task not present in the list, renders all 5 loops, and executes core write actions", async () => {
    const requests: { method: string; url: string; manager: string | null }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        const headers = new Headers(init?.headers);
        requests.push({ method, url, manager: headers.get(MANAGER_HEADER) });

        if (url.includes("/images/img_1")) {
          return Promise.resolve(new Response(new Blob(["png-bytes"], { type: "image/png" }), { status: 200 }));
        }
        if (url.split("?")[0].endsWith("/rounds")) {
          return json({ rounds: [] });
        }
        if (url.endsWith("/timeline")) {
          return json({
            id: "todo_cold_51",
            manager: "team-mgr",
            events: [
              { kind: "created", at: "2026-12-01T08:00:00Z", cause_ref: { kind: "task", id: "todo_prev" } },
              { kind: "started", at: "2026-12-01T08:05:00Z" },
              { kind: "delivered", at: "2026-12-01T10:25:00Z", cause_ref: { kind: "external_run", id: "github_actions/run-9001" } },
            ],
          });
        }
        if (method === "GET" && url.endsWith("/api/v1/tasks/todo_cold_51")) {
          return json(makeRichDetail());
        }
        if (url.endsWith("/done-check")) {
          return json({ verdict: "not_done", applied: true });
        }
        if (url.includes("/asks/") && url.endsWith("/answer")) {
          return json({ ask: "todo:decision@2026-12-01T10:00:00Z", outcome: "answered" });
        }
        return json({
          ok: true,
          task: {
            id: "todo_cold_51",
            manager: "team-mgr",
            title: "Ship Core Tasks Web UI",
            notes: "Keep flat list minimal and fast.",
            created_at: "2026-12-01T08:00:00Z",
            updated_at: "2026-12-01T10:35:00Z",
            quiet: true,
          },
        });
      }),
    );

    history.replaceState(null, "", "/tasks/todo_cold_51?manager=team-mgr");
    act(() => root.render(<TaskDetailView taskId="todo_cold_51" manager="team-mgr" />));
    await flush();

    // Verify cold read hit GET /api/v1/tasks/todo_cold_51 with X-Persona-Manager: team-mgr
    expect(requests.some((r) => r.method === "GET" && r.url === "/api/v1/tasks/todo_cold_51" && r.manager === "team-mgr")).toBe(true);
    expect(requests.some((r) => r.method === "GET" && r.url === "/api/v1/tasks/todo_cold_51/timeline" && r.manager === "team-mgr")).toBe(true);
    expect(requests.some((r) => r.method === "GET" && r.url === "/api/v1/tasks/todo_cold_51/images/img_1" && r.manager === "team-mgr")).toBe(true);

    // Loop 2: Brief, criteria & rounds
    expect(host.querySelector('[data-testid="task-brief-section"]')?.textContent).toContain("Deliver minimalist /tasks list");
    expect(host.textContent).toContain("Zero board requests");
    expect(host.textContent).toContain("Verified by unit tests");

    // Loop 3: Ask card, start retry, and recorded decisions
    expect(host.querySelector('[data-testid="task-ask-card"]')?.textContent).toContain("Approve the flat /tasks release scope?");
    // the plain cause first (#24265); the hub's words only under its Original fold, closed
    const startError = host.querySelector<HTMLElement>('[data-testid="task-start-error"]')!;
    expect(startError.querySelector('[data-testid="task-start-error-line"]')?.textContent).toBe(t("assistant-tasks.start_failed", { error: t("assistant-tasks.start_cause_timed_out") }));
    expect(startError.textContent).not.toContain("Agent launcher timed out");
    act(() => startError.querySelector<HTMLElement>("button[aria-expanded]")!.click());
    expect(startError.querySelector("pre")?.textContent).toBe("Agent launcher timed out");
    expect(host.querySelector('[data-testid="task-decisions-section"]')?.textContent).toContain("Target icon");

    // Loop 4: Gates, 3 link roles (delivery/reference/context), timeline with cause_ref, images
    // a pull request by its name and link; only the thing the owner marks done has Mark as done (#26743)
    const gatesSection = host.querySelector<HTMLElement>('[data-testid="task-gates-section"]')!;
    expect(gatesSection.textContent).toContain("nwverse/persona#20112");
    expect(gatesSection.querySelector('a[href="https://github.com/nwverse/persona/pull/20112"]')).not.toBeNull();
    expect(gatesSection.querySelectorAll('[data-kind="pr_merged"] button')).toHaveLength(1);
    expect(host.querySelector('[data-link-role="delivery"]')?.textContent).toContain("P2-9 Web Core PR");
    expect(host.querySelector('[data-link-role="reference"]')?.textContent).toContain("Architecture Spec");
    expect(host.querySelector('[data-link-role="context"]')?.textContent).toContain("Tasks Evolution Context");
    expect(host.querySelector('[data-testid="task-timeline-section"]')?.textContent).toContain("github_actions/run-9001");
    expect(host.querySelector('[data-testid="task-timeline-section"]')?.textContent).toContain("todo_prev");

    // Loop 5: Linked agents & external_run
    expect(host.querySelector('[data-testid="task-agents-section"]')?.textContent).toContain("Frontend worker");
    expect(host.querySelector('[data-testid="task-external-run-section"]')?.textContent).toContain("github_actions / run-9001");
    expect(host.querySelector('[data-testid="task-external-run-section"]')?.textContent).toContain("CI web verification running");

    // Trigger Loop 3 decision answer button
    const optBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("Ship flat core"))!;
    act(() => optBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "POST" && r.url.includes("/asks/todo%3Adecision%402026-12-01T10%3A00%3A00Z/answer"))).toBe(true);

    // Trigger Loop 4 satisfy gate
    const satisfyBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("tasks-core.gate_satisfy"))!;
    act(() => satisfyBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "POST" && r.url === "/api/v1/tasks/todo_cold_51/gates/blk_2/satisfy")).toBe(true);

    // Trigger Loop 5 open agent navigation
    const openAgentBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("tasks-core.agent_open")))!;
    act(() => openAgentBtn.click());
    await flush();
    expect(location.pathname).toBe("/s/mac-studio/sess_abc");

    // Loop 1 mutations: Mark done in sticky bar; Quiet, Re-check, and Delete in ⋯ overflow menu; deprecated Mark seen removed
    expect(host.textContent).not.toMatch(/Mark seen|标记已读|既読にする/);

    const doneBtn = host.querySelector<HTMLButtonElement>('[data-testid="task-toggle-done"]')!;
    act(() => doneBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "PATCH" && r.url === "/api/v1/tasks/todo_cold_51")).toBe(true);

    const clickMenuAction = async (label: string) => {
      const moreBtn = host.querySelector<HTMLButtonElement>('[data-testid="task-detail-more-menu"] button')!;
      act(() => moreBtn.click());
      await flush();
      const item = [...document.body.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].find((el) =>
        el.textContent?.includes(label),
      )!;
      expect(item).toBeTruthy();
      act(() => item.click());
      await flush();
    };

    await clickMenuAction(t("tasks-core.action_quiet_on"));
    expect(requests.some((r) => r.method === "PUT" && r.url === "/api/v1/tasks/todo_cold_51/quiet")).toBe(true);

    await clickMenuAction(t("tasks-core.action_done_check"));
    expect(requests.some((r) => r.method === "POST" && r.url === "/api/v1/tasks/todo_cold_51/done-check")).toBe(true);

    // Loop 5 clear external run
    const clearExtBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("tasks-core.external_run_clear"))!;
    act(() => clearExtBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "DELETE" && r.url === "/api/v1/tasks/todo_cold_51/external-run")).toBe(true);

    // Delete via ⋯ overflow menu uses in-app confirmation Dialog (never window.confirm)
    await clickMenuAction(t("tasks-core.action_delete"));
    const dialog = document.body.querySelector('[role="dialog"]')!;
    expect(dialog).toBeTruthy();
    const confirmDeleteBtn = [...dialog.querySelectorAll("button")].find((b) => b.textContent?.includes(t("tasks-core.action_delete")))!;
    act(() => confirmDeleteBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "DELETE" && r.url === "/api/v1/tasks/todo_cold_51")).toBe(true);
  });

  it("treats ONLY strict 404 task_not_found as deleted; preserves URL and offers Retry when offline", async () => {
    // 1. Offline 503 preserves URL and retries cleanly.
    let attempt = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url.endsWith("/timeline")) return json({ id: "todo_offline", manager: "remote", events: [] });
        attempt++;
        if (attempt === 1) {
          return json({ code: "assistant_offline", error: "assistant offline" }, 503);
        }
        return json(makeRichDetail({ id: "todo_offline", manager: "remote", title: "Recovered after retry" }));
      }),
    );

    history.replaceState(null, "", "/tasks/todo_offline?manager=remote");
    act(() => root.render(<TaskDetailView taskId="todo_offline" manager="remote" />));
    await flush();

    expect(host.querySelector('[data-testid="task-detail-error"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="task-detail-deleted"]')).toBeNull();
    expect(location.pathname + location.search).toBe("/tasks/todo_offline?manager=remote");

    const retryBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("tasks-core.retry")))!;
    act(() => retryBtn.click());
    await flush();
    expect(host.querySelector('[data-testid="task-detail-view"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="task-title-display"]')?.textContent).toBe("Recovered after retry");

    // 2. Plain 404 WITHOUT task_not_found code is NOT treated as deleted.
    vi.stubGlobal("fetch", vi.fn(() => json({ error: "proxy not found" }, 404)));
    act(() => root.render(<TaskDetailView taskId="todo_proxy_404" manager="remote" />));
    await flush();
    expect(host.querySelector('[data-testid="task-detail-error"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="task-detail-deleted"]')).toBeNull();

    // 3. Strict 404 with code "task_not_found" shows deleted screen.
    vi.stubGlobal("fetch", vi.fn(() => json({ code: "task_not_found", error: "not found" }, 404)));
    act(() => root.render(<TaskDetailView taskId="todo_gone" manager="remote" />));
    await flush();
    expect(host.querySelector('[data-testid="task-detail-deleted"]')).not.toBeNull();
  });

  it("hides dismissed decide asks using durable decision_review across reload and cold-open, and restores on Undo", async () => {
    const calls: { method: string; url: string; body: unknown }[] = [];
    let dismissed = false;
    const reviewAt = "2026-12-01T09:59:30Z";
    const askPayload = {
      verdict: "Approve the flat /tasks release scope?",
      outcome: "decide",
      asked_at: "2026-12-01T10:00:00Z",
      options: [{ label: "Ship flat core" }, { label: "Hold for review" }],
    };

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ method, url, body });

        if (url.endsWith("/timeline")) {
          return json({ id: "todo_dismiss", manager: "team-mgr", events: [] });
        }
        if (url.endsWith("/decision-dismiss")) {
          dismissed = true;
          return json({ review_at: reviewAt, dismissal_id: "dismiss_receipt_1" });
        }
        if (url.endsWith("/decision-undo-dismiss")) {
          dismissed = false;
          return json({ review_at: reviewAt });
        }
        if (url.endsWith("/tasks/todo_dismiss")) {
          // Real manager keeps returning `ask` after dismiss; durable dismissal is signaled by `decision_review.dismissal_id`.
          return json(
            makeRichDetail({
              id: "todo_dismiss",
              images: [],
              supervision: {
                state: "needs_user",
                reviews: [{ at: reviewAt, verdict: "needs_user", note: "Pick rollout scope" }],
              },
              ask: askPayload,
              decision_review: dismissed
                ? { review_at: reviewAt, dismissal_id: "dismiss_receipt_1" }
                : { review_at: reviewAt },
            }),
          );
        }
        if (url.endsWith("/tasks/todo_other")) {
          return json(makeRichDetail({ id: "todo_other", images: [], ask: null }));
        }
        return json({});
      }),
    );

    act(() => root.render(<TaskDetailView taskId="todo_dismiss" manager="team-mgr" />));
    await flush();

    // Dismiss decision -> sends review_at from supervision review round (not asked_at key).
    const dismissBtn = [...host.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("tasks-core.ask_dismiss"),
    )!;
    expect(dismissBtn).toBeTruthy();
    act(() => dismissBtn.click());
    await flush();

    const dismissCall = calls.find((c) => c.method === "POST" && c.url === "/api/v1/tasks/todo_dismiss/decision-dismiss");
    expect(dismissCall?.body).toEqual({ review_at: reviewAt });

    // Even though the real manager keeps returning `ask`, the interactive decision options are hidden and Undo stays reachable.
    expect(host.textContent).not.toContain("Approve the flat /tasks release scope?");
    expect(host.textContent).not.toContain("Ship flat core");
    expect(host.textContent).toContain(t("tasks-core.ask_dismissed_label"));
    expect(
      [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("tasks-core.ask_undo_dismiss")),
    ).toBeTruthy();

    // Switch away to another task and cold-open back (no in-memory dismissReceipt): durable decision_review still hides ask and offers Undo.
    act(() => root.render(<TaskDetailView taskId="todo_other" manager="team-mgr" />));
    await flush();
    expect(
      [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("tasks-core.ask_undo_dismiss")),
    ).toBeUndefined();

    clearTaskCache();
    act(() => root.render(<TaskDetailView taskId="todo_dismiss" manager="team-mgr" />));
    await flush();
    expect(host.textContent).not.toContain("Approve the flat /tasks release scope?");
    const coldUndoBtn = [...host.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === t("tasks-core.ask_undo_dismiss"),
    )!;
    expect(coldUndoBtn).toBeTruthy();

    // Clicking Undo sends both review_at and dismissal_id and makes the decision ask interactive again.
    act(() => coldUndoBtn.click());
    await flush();

    const undoCall = calls.find(
      (c) => c.method === "POST" && c.url === "/api/v1/tasks/todo_dismiss/decision-undo-dismiss",
    );
    expect(undoCall?.body).toEqual({ review_at: reviewAt, dismissal_id: "dismiss_receipt_1" });
    expect(host.textContent).toContain("Approve the flat /tasks release scope?");
    expect(host.textContent).toContain("Ship flat core");
    expect(
      [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("tasks-core.ask_undo_dismiss")),
    ).toBeUndefined();
  });

  it("keeps task image blob URLs alive across detail reloads and revokes only on unmount", async () => {
    let imageFetches = 0;
    const revokeSpy = vi.fn();
    URL.revokeObjectURL = revokeSpy;

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        if (url.includes("/images/img_1")) {
          imageFetches++;
          return Promise.resolve(new Response(new Blob(["png-bytes"], { type: "image/png" }), { status: 200 }));
        }
        if (url.endsWith("/timeline")) {
          return json({ id: "todo_img_stable", manager: "team-mgr", events: [] });
        }
        if (url.endsWith("/quiet") && init?.method === "PUT") {
          return json({
            task: {
              id: "todo_img_stable",
              manager: "team-mgr",
              title: "Image stability task",
              notes: "",
              created_at: "2026-12-01T08:00:00Z",
              updated_at: "2026-12-01T10:35:00Z",
              quiet: true,
            },
          });
        }
        return json(
          makeRichDetail({
            id: "todo_img_stable",
            title: "Image stability task",
            images: [
              {
                id: "img_1",
                mime: "image/png",
                width: 400,
                height: 300,
                url: "/api/v1/tasks/todo_img_stable/images/img_1?manager=team-mgr",
                name: "mockup.png",
              },
            ],
          }),
        );
      }),
    );

    act(() => root.render(<TaskDetailView taskId="todo_img_stable" manager="team-mgr" />));
    await flush();

    expect(imageFetches).toBe(1);
    expect(revokeSpy).toHaveBeenCalledTimes(0);

    // Triggering a mutation via ⋯ menu reloads detail with a new images array reference; existing blob URL must NOT be revoked or re-fetched.
    const moreBtn = host.querySelector<HTMLButtonElement>('[data-testid="task-detail-more-menu"] button')!;
    act(() => moreBtn.click());
    await flush();
    const quietItem = [...document.body.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].find((el) =>
      el.textContent?.includes(t("tasks-core.action_quiet_on")),
    )!;
    act(() => quietItem.click());
    await flush();

    expect(imageFetches).toBe(1);
    expect(revokeSpy).toHaveBeenCalledTimes(0);

    // Unmounting releases the object URL cleanly.
    act(() => root.unmount());
    expect(revokeSpy).toHaveBeenCalledTimes(1);
    root = createRoot(host);
  });

  it("drops unsafe URL schemes and userinfo URLs from task links and external run", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url.endsWith("/timeline")) {
          return json({ id: "todo_xss_1", manager: "team-mgr", events: [] });
        }
        const detail = makeRichDetail({
          id: "todo_xss_1",
          title: "Untrusted links task",
          images: [],
          external_run: {
            source: "ci",
            run_id: "run-bad",
            status: "running",
            updated_at: "2026-12-01T10:25:00Z",
            url: "javascript:alert(1)",
          },
        });
        return json({
          ...detail,
          links: [
            {
              id: "lk_js",
              kind: "doc",
              external_ref: "bad-js",
              role: "reference",
              label: "JS Link",
              url: "javascript:alert(1)",
              created_at: "2026-12-01T08:20:00Z",
              updated_at: "2026-12-01T08:20:00Z",
            },
            {
              id: "lk_data",
              kind: "doc",
              external_ref: "bad-data",
              role: "reference",
              label: "Data Link",
              url: "data:text/html,<script>alert(1)</script>",
              created_at: "2026-12-01T08:20:00Z",
              updated_at: "2026-12-01T08:20:00Z",
            },
            {
              id: "lk_userinfo",
              kind: "doc",
              external_ref: "bad-userinfo",
              role: "reference",
              label: "Userinfo Link",
              url: "https://user:pass@evil.example/secret",
              created_at: "2026-12-01T08:20:00Z",
              updated_at: "2026-12-01T08:20:00Z",
            },
            {
              id: "lk_rel",
              kind: "doc",
              external_ref: "bad-rel",
              role: "reference",
              label: "Single Slash Bypass",
              url: "https:/admin",
              created_at: "2026-12-01T08:20:00Z",
              updated_at: "2026-12-01T08:20:00Z",
            },
            {
              id: "lk_ok",
              kind: "github_pr",
              external_ref: "example/repo#99",
              role: "delivery",
              delivery_state: "open",
              label: "Safe PR",
              url: " https://example.com/pr/99 ",
              created_at: "2026-12-01T08:20:00Z",
              updated_at: "2026-12-01T08:20:00Z",
            },
          ],
        });
      }),
    );

    act(() => root.render(<TaskDetailView taskId="todo_xss_1" manager="team-mgr" />));
    await flush();

    const linksSection = host.querySelector('[data-testid="task-links-section"]')!;
    const linkAnchors = [...linksSection.querySelectorAll("a")];
    expect(linkAnchors.map((a) => a.getAttribute("href"))).toEqual(["https://example.com/pr/99"]);

    const extSection = host.querySelector('[data-testid="task-external-run-section"]')!;
    expect(extSection.querySelectorAll("a").length).toBe(0);
  });

  it("hides redundant assistant name in single-assistant hubs, shows it in multi-assistant hubs, and omits deprecated mark-seen", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url.endsWith("/timeline")) return json({ id: "todo_single_mgr", manager: "asuna", events: [] });
        return json(makeRichDetail({ id: "todo_single_mgr", manager: "asuna", images: [] }));
      }),
    );

    // 1. Single-assistant roster: must hide redundant "Assistant: Asuna"
    setRoster({
      default: "asuna",
      managers: [{ id: "asuna", name: "Asuna", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true }],
    });
    act(() => root.render(<TaskDetailView taskId="todo_single_mgr" manager="asuna" />));
    await flush();

    expect(host.querySelector('[data-testid="task-detail-manager"]')).toBeNull();
    expect(host.querySelector('[data-testid="task-detail-meta"]')?.textContent).not.toContain("Asuna");
    // Deprecated mark-seen button must not appear in sticky bar or overflow menu
    expect(host.textContent).not.toMatch(/Mark seen|标记已读|既読にする/);
    const moreBtn = host.querySelector<HTMLButtonElement>('[data-testid="task-detail-more-menu"] button')!;
    act(() => moreBtn.click());
    await flush();
    const menuLabels = [...document.body.querySelectorAll('[role="menuitem"]')].map((el) => el.textContent ?? "");
    expect(menuLabels.some((lbl) => lbl.includes(t("tasks-core.action_done_check")))).toBe(true);
    expect(menuLabels.some((lbl) => lbl.includes(t("tasks-core.action_quiet_on")))).toBe(true);
    expect(menuLabels.some((lbl) => lbl.includes(t("tasks-core.action_delete")))).toBe(true);
    expect(menuLabels.some((lbl) => /Mark seen|Mark unseen|标记已读|标为未读|既読にする|未読にする/.test(lbl))).toBe(false);

    // Close menu and switch to multi-assistant roster: assistant name must now show
    act(() => moreBtn.click());
    act(() => {
      setRoster({
        default: "asuna",
        managers: [
          { id: "asuna", name: "Asuna", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
          { id: "team-mgr", name: "Team", online: true, tasks_contracts_v1: true, tasks_write_routes_v1: true },
        ],
      });
    });
    await flush();
    expect(host.querySelector('[data-testid="task-detail-manager"]')?.textContent).toContain("Asuna");
  });

  it("supports reading-first click-to-edit and blur/shortcut auto-save for title and notes with no-op guard, Esc revert, and error preservation (P4-14d)", async () => {
    let failNextPatch = false;
    const patches: Record<string, unknown>[] = [];
    let currentTitle = "Initial task title";
    let currentNotes = "Original context notes";

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith("/timeline")) return json({ id: "todo_inline_edit", manager: "team-mgr", events: [] });
        if (method === "PATCH" && url === "/api/v1/tasks/todo_inline_edit") {
          const body = JSON.parse(String(init?.body ?? "{}")) as { title?: string; notes?: string };
          patches.push(body);
          if (failNextPatch) {
            failNextPatch = false;
            return json({ error: "write rejected" }, 500);
          }
          if (body.title !== undefined) currentTitle = body.title;
          if (body.notes !== undefined) currentNotes = body.notes;
          return json({
            task: {
              id: "todo_inline_edit",
              manager: "team-mgr",
              title: currentTitle,
              notes: currentNotes,
              created_at: "2026-12-01T08:00:00Z",
              updated_at: "2026-12-01T11:00:00Z",
              quiet: false,
            },
          });
        }
        return json(
          makeRichDetail({
            id: "todo_inline_edit",
            title: currentTitle,
            notes: currentNotes,
            images: [],
            ask: null,
            start_error: "",
          }),
        );
      }),
    );

    act(() => root.render(<TaskDetailView taskId="todo_inline_edit" manager="team-mgr" />));
    await flush();

    // 1. Reading state by default: no open title/notes textareas, no sticky Save button.
    expect(host.querySelector('[data-testid="task-title-display"]')?.textContent).toBe("Initial task title");
    expect(host.querySelector('[data-testid="task-title-input"]')).toBeNull();
    expect(host.querySelector('[data-testid="task-notes-display"]')?.textContent).toContain("Original context notes");
    expect(host.querySelector('[data-testid="task-notes-input"]')).toBeNull();
    expect(host.querySelector('[data-testid="task-save-meta"]')).toBeNull();

    // 2. Click title -> unchanged blur sends ZERO PATCH requests.
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="task-title-display"]')!.click());
    await flush();
    const titleInput0 = host.querySelector<HTMLTextAreaElement>('[data-testid="task-title-input"]')!;
    expect(titleInput0).not.toBeNull();
    act(() => {
      titleInput0.focus();
      titleInput0.blur();
    });
    await flush();
    expect(patches).toHaveLength(0);
    expect(host.querySelector('[data-testid="task-title-input"]')).toBeNull();

    // 3. Click title -> type draft -> Escape cancels & restores without PATCH.
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="task-title-display"]')!.click());
    await flush();
    const titleInput1 = host.querySelector<HTMLTextAreaElement>('[data-testid="task-title-input"]')!;
    act(() => setTextarea(titleInput1, "Discarded draft"));
    act(() => titleInput1.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    await flush();
    expect(patches).toHaveLength(0);
    expect(host.querySelector('[data-testid="task-title-display"]')?.textContent).toBe("Initial task title");

    // 4. Click title -> edit -> blur saves via editTask PATCH.
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="task-title-display"]')!.click());
    await flush();
    const titleInput2 = host.querySelector<HTMLTextAreaElement>('[data-testid="task-title-input"]')!;
    act(() => {
      titleInput2.focus();
      setTextarea(titleInput2, "Refined task title");
    });
    act(() => titleInput2.blur());
    await flush();
    expect(patches).toEqual([{ title: "Refined task title" }]);
    expect(host.querySelector('[data-testid="task-title-display"]')?.textContent).toBe("Refined task title");

    // 5. Reading notes are NOT wrapped in a button (text is freely selectable); clicking reading text does not open editor.
    const notesDisplay = host.querySelector<HTMLElement>('[data-testid="task-notes-display"]')!;
    expect(notesDisplay.tagName).toBe("DIV");
    expect(notesDisplay.closest("button")).toBeNull();
    act(() => notesDisplay.click());
    await flush();
    expect(host.querySelector('[data-testid="task-notes-input"]')).toBeNull();

    // Clicking the dedicated Edit button enters edit mode -> Cmd/Ctrl+Enter saves via editTask PATCH.
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="task-notes-edit-btn"]')!.click());
    await flush();
    const notesInput1 = host.querySelector<HTMLTextAreaElement>('[data-testid="task-notes-input"]')!;
    act(() => setTextarea(notesInput1, "Updated notes line"));
    act(() =>
      notesInput1.dispatchEvent(
        new KeyboardEvent("keydown", { key: "Enter", ctrlKey: true, bubbles: true, cancelable: true }),
      ),
    );
    await flush();
    expect(patches).toEqual([{ title: "Refined task title" }, { notes: "Updated notes line" }]);
    expect(host.querySelector('[data-testid="task-notes-display"]')?.textContent).toContain("Updated notes line");

    // 6. Save failure preserves user's input in edit mode and surfaces inline error.
    failNextPatch = true;
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="task-notes-edit-btn"]')!.click());
    await flush();
    const notesInput2 = host.querySelector<HTMLTextAreaElement>('[data-testid="task-notes-input"]')!;
    act(() => {
      notesInput2.focus();
      setTextarea(notesInput2, "Draft kept on failure");
    });
    act(() => notesInput2.blur());
    await flush();
    expect(host.querySelector<HTMLTextAreaElement>('[data-testid="task-notes-input"]')?.value).toBe("Draft kept on failure");
    expect(host.querySelector('[data-testid="task-notes-error"]')).not.toBeNull();
  });

  it("omits single top-bar Open PR button, promotes multi-PR/Issue links above Markdown notes, and folds long Markdown descriptions with toggle (P4-18b)", async () => {
    const longMarkdownNotes = [
      "### Implementation plan",
      "",
      "Deliver **structured above-the-fold layout** using `TaskDetailView.tsx` and `task-detail.css`.",
      "",
      "- Remove the misleading single top-bar `Open PR` button",
      "- List every delivery PR, linked issue, and doc right below subtasks",
      "- Render `task.notes` with Markdown and fold long instructions by default",
      "- Preserve free text selection without accidental edit mode triggers",
      "- Verify dark and light themes at default and large text sizes",
      "- Run full Web CI gates and count ratchets before opening PR",
    ].join("\n");

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url.endsWith("/timeline")) return json({ id: "todo_p418b", manager: "team-mgr", events: [] });
        return json({
          ...makeRichDetail({
            id: "todo_p418b",
            title: "Refactor Task Detail Structured Layout",
            notes: longMarkdownNotes,
            images: [],
            ask: null,
            start_error: "",
            wait: { kind: "external", reason: "Waiting on PR review across 2 pull requests" },
          }),
          links: [
            {
              id: "lk_pr_1",
              kind: "github_pr",
              external_ref: "nwverse/persona#22101",
              role: "delivery",
              delivery_state: "open",
              label: "feat(web): structured task detail layout",
              url: "https://github.com/nwverse/persona/pull/22101",
              created_at: "2026-12-01T08:20:00Z",
              updated_at: "2026-12-01T08:20:00Z",
            },
            {
              id: "lk_pr_2",
              kind: "github_pr",
              external_ref: "nwverse/persona#22102",
              role: "delivery",
              delivery_state: "merged",
              label: "fix(web): deduplicate direction and project labels",
              url: "https://github.com/nwverse/persona/pull/22102",
              created_at: "2026-12-01T08:25:00Z",
              updated_at: "2026-12-01T08:25:00Z",
            },
            {
              id: "lk_issue_1",
              kind: "github_issue",
              external_ref: "nwverse/persona#19908",
              role: "delivery",
              label: "Tasks Architecture & Workspace Evolution",
              url: "https://github.com/nwverse/persona/issues/19908",
              created_at: "2026-12-01T08:30:00Z",
              updated_at: "2026-12-01T08:30:00Z",
            },
          ],
        });
      }),
    );

    act(() => root.render(<TaskDetailView taskId="todo_p418b" manager="team-mgr" />));
    await flush();

    // 1. Top sticky bar MUST NOT render the single misleading task-open-pr button.
    expect(host.querySelector('[data-testid="task-open-pr"]')).toBeNull();
    expect(host.querySelector('[data-testid="task-detail-sticky-actions"]')?.querySelector('a')).toBeNull();
    expect(host.querySelector('[data-testid="task-open-active-agent"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="task-toggle-done"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="task-detail-more-menu"]')).not.toBeNull();

    // 2. Wait reason renders in its own highlighted banner below meta.
    const waitBanner = host.querySelector('[data-testid="task-detail-wait-banner"]');
    expect(waitBanner?.textContent).toContain("Waiting on PR review across 2 pull requests");

    // 3. Multi-PR & Issue links section renders ABOVE task-notes-section in DOM order.
    const linksSection = host.querySelector<HTMLElement>('[data-testid="task-links-section"]')!;
    const notesSection = host.querySelector<HTMLElement>('[data-testid="task-notes-section"]')!;
    expect(linksSection).not.toBeNull();
    expect(notesSection).not.toBeNull();
    expect(Boolean(linksSection.compareDocumentPosition(notesSection) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);

    const repoHeaderAnchors = [...linksSection.querySelectorAll<HTMLAnchorElement>("a[data-repo-header-link]")];
    expect(repoHeaderAnchors.map((a) => a.getAttribute("href"))).toEqual(["https://github.com/nwverse/persona"]);
    const linkAnchors = [...linksSection.querySelectorAll<HTMLAnchorElement>("a[data-task-link-anchor]")];
    expect(linkAnchors.map((a) => a.getAttribute("href"))).toEqual([
      "https://github.com/nwverse/persona/pull/22101",
      "https://github.com/nwverse/persona/pull/22102",
      "https://github.com/nwverse/persona/issues/19908",
    ]);
    expect(linksSection.textContent).toContain("#22101");
    expect(linksSection.textContent).toContain("#22102");
    expect(linksSection.textContent).toContain("#19908");

    // 4. Notes render real Markdown elements (heading, strong, inline code, list) inside a non-button reading container.
    const notesDisplay = notesSection.querySelector<HTMLElement>('[data-testid="task-notes-display"]')!;
    expect(notesDisplay.tagName).toBe("DIV");
    expect(notesDisplay.closest("button")).toBeNull();
    expect(notesDisplay.querySelector("h3")?.textContent).toContain("Implementation plan");
    expect(notesDisplay.querySelector("strong")?.textContent).toContain("structured above-the-fold layout");
    expect(notesDisplay.querySelector("code")?.textContent).toContain("TaskDetailView.tsx");
    expect(notesDisplay.querySelectorAll("li").length).toBeGreaterThanOrEqual(6);

    // 5. Long Markdown notes collapse by default with fade mask & aria-expanded toggle.
    const notesContent = notesDisplay.querySelector<HTMLElement>(".task-detail-notes-content")!;
    expect(notesContent.getAttribute("data-collapsed")).toBe("true");
    expect(notesDisplay.querySelector(".task-detail-notes-fade")).not.toBeNull();
    const toggleBtn = notesDisplay.querySelector<HTMLButtonElement>('[data-testid="task-notes-toggle"]')!;
    expect(toggleBtn).not.toBeNull();
    expect(toggleBtn.getAttribute("aria-expanded")).toBe("false");
    expect(toggleBtn.textContent).toContain(t("tasks-core.notes_expand"));

    // Expand -> removes fade mask and updates aria-expanded.
    act(() => toggleBtn.click());
    await flush();
    expect(notesContent.getAttribute("data-collapsed")).toBe("false");
    expect(notesDisplay.querySelector(".task-detail-notes-fade")).toBeNull();
    expect(toggleBtn.getAttribute("aria-expanded")).toBe("true");
    expect(toggleBtn.textContent).toContain(t("tasks-core.notes_collapse"));

    // Collapse back.
    act(() => toggleBtn.click());
    await flush();
    expect(notesContent.getAttribute("data-collapsed")).toBe("true");
    expect(toggleBtn.getAttribute("aria-expanded")).toBe("false");

    // 6. Short notes do NOT show collapse toggle or fade mask.
    clearTaskCache();
    vi.stubGlobal(
      "fetch",
      vi.fn((input: string) => {
        const url = String(input);
        if (url.endsWith("/timeline")) return json({ id: "todo_short_notes", manager: "team-mgr", events: [] });
        return json(
          makeRichDetail({
            id: "todo_short_notes",
            title: "Short notes task",
            notes: "Just a concise **two-word** note.",
            images: [],
            ask: null,
            start_error: "",
          }),
        );
      }),
    );
    act(() => root.render(<TaskDetailView taskId="todo_short_notes" manager="team-mgr" />));
    await flush();
    const shortDisplay = host.querySelector<HTMLElement>('[data-testid="task-notes-display"]')!;
    expect(shortDisplay.querySelector("strong")?.textContent).toBe("two-word");
    expect(shortDisplay.querySelector('[data-testid="task-notes-toggle"]')).toBeNull();
    expect(shortDisplay.querySelector(".task-detail-notes-fade")).toBeNull();
  });

  it("aligns default split width to 284px, resizes via pointer/keyboard, persists shared key, and resets on dblclick/Enter (P4-18a)", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        json({
          tasks: [
            {
              id: "todo_split_1",
              manager: "assistant",
              title: "Verify resizable split",
              phase: "working",
              updated_at: "2026-12-01T10:00:00Z",
            },
          ],
          counts: { open: 1, closed: 0, needs_you: 0 },
        }),
      ),
    );

    act(() => root.render(<TasksBasicPage />));
    await flush();

    const listPane = host.querySelector<HTMLElement>(".tasks-core-list-pane")!;
    const splitter = host.querySelector<HTMLElement>('[role="separator"]')!;
    expect(TASKS_SPLIT_DEFAULT).toBe(SIDEBAR_DEFAULT);
    expect(TASKS_SPLIT_DEFAULT).toBe(284);
    expect(listPane.getAttribute("data-split-pane")).toBe("true");
    expect(listPane.style.getPropertyValue("--tasks-split-w")).toBe("284px");
    expect(splitter).not.toBeNull();
    expect(splitter.getAttribute("aria-controls")).toBe(listPane.id);
    expect(splitter.getAttribute("aria-valuemin")).toBe(String(TASKS_SPLIT_MIN));
    expect(splitter.getAttribute("aria-valuemax")).toBe(String(TASKS_SPLIT_MAX));
    expect(splitter.getAttribute("aria-valuenow")).toBe("284");

    // Pointer drag updates live width without persisting until pointerup, clamped to [260, 480].
    act(() => {
      splitter.dispatchEvent(new PointerEvent("pointerdown", { clientX: 284, pointerId: 1, button: 0, bubbles: true, cancelable: true }));
    });
    expect(splitter.hasAttribute("data-dragging")).toBe(true);
    act(() => {
      window.dispatchEvent(new PointerEvent("pointermove", { clientX: 364, pointerId: 1, button: 0, bubbles: true, cancelable: true }));
    });
    expect(listPane.style.getPropertyValue("--tasks-split-w")).toBe("364px");
    expect(localStorage.getItem(TASKS_SPLIT_WIDTH_KEY)).toBeNull();

    act(() => {
      window.dispatchEvent(new PointerEvent("pointermove", { clientX: 900, pointerId: 1, button: 0, bubbles: true, cancelable: true }));
    });
    expect(listPane.style.getPropertyValue("--tasks-split-w")).toBe(`${TASKS_SPLIT_MAX}px`);

    act(() => {
      window.dispatchEvent(new PointerEvent("pointermove", { clientX: 340, pointerId: 1, button: 0, bubbles: true, cancelable: true }));
      window.dispatchEvent(new PointerEvent("pointerup", { clientX: 340, pointerId: 1, button: 0, bubbles: true, cancelable: true }));
    });
    expect(splitter.hasAttribute("data-dragging")).toBe(false);
    expect(listPane.style.getPropertyValue("--tasks-split-w")).toBe("340px");
    expect(localStorage.getItem(TASKS_SPLIT_WIDTH_KEY)).toBe("340");

    // Keyboard ArrowRight / Home / End adjust and persist.
    act(() => {
      splitter.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true, cancelable: true }));
    });
    expect(listPane.style.getPropertyValue("--tasks-split-w")).toBe(`${340 + RESIZE_STEP}px`);
    expect(localStorage.getItem(TASKS_SPLIT_WIDTH_KEY)).toBe(String(340 + RESIZE_STEP));

    act(() => {
      splitter.dispatchEvent(new KeyboardEvent("keydown", { key: "Home", bubbles: true, cancelable: true }));
    });
    expect(listPane.style.getPropertyValue("--tasks-split-w")).toBe(`${TASKS_SPLIT_MIN}px`);

    // Double-click resets to 284px and clears localStorage; Enter does the same.
    act(() => {
      splitter.dispatchEvent(new MouseEvent("dblclick", { bubbles: true }));
    });
    expect(listPane.style.getPropertyValue("--tasks-split-w")).toBe("284px");
    expect(localStorage.getItem(TASKS_SPLIT_WIDTH_KEY)).toBeNull();

    act(() => {
      splitter.dispatchEvent(new KeyboardEvent("keydown", { key: "End", bubbles: true, cancelable: true }));
    });
    expect(listPane.style.getPropertyValue("--tasks-split-w")).toBe(`${TASKS_SPLIT_MAX}px`);
    act(() => {
      splitter.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });
    expect(listPane.style.getPropertyValue("--tasks-split-w")).toBe("284px");
    expect(localStorage.getItem(TASKS_SPLIT_WIDTH_KEY)).toBeNull();
  });

  it("uses dedicated left-aligned vertical classes for criteria and decisions, auto-links safe URLs, merges repeated titles, folds past 3 groups, and auto-expands after recording (P4-18c)", async () => {
    const baseDecisions = [
      {
        id: "dec_layout",
        todo_id: "todo_p418c",
        question: "How to fix vertical alignment?",
        choice: "Use dedicated vertical classes in task-detail.css instead of overriding unlayered .tasks-core-item-row.",
        reason: "Tailwind v4 @layer utilities cannot override unlayered align-items: center (see https://example.com/docs/css-layers).",
        source: "agent",
        created_at: "2026-12-01T08:10:00Z",
      },
      {
        id: "dec_links",
        todo_id: "todo_p418c",
        question: "How to handle unsafe URLs in decision text?",
        choice: "Allow https://example.com/guide?tab=1#top and reject javascript:alert(1), data:text/html,<script>1</script>, https://user:pass@evil.example/x, and https:/admin.",
        reason: "Reuse safeWebURL so only credential-free http(s) links become anchors.",
        source: "agent",
        created_at: "2026-12-01T08:15:00Z",
      },
      {
        id: "dec_group",
        todo_id: "todo_p418c",
        question: "How should repeated titles render?",
        choice: "Group identical trimmed titles into one compact bulleted list.",
        reason: "Avoids repeating the same heading and timestamp for every pitfall.",
        source: "agent",
        created_at: "2026-12-01T08:20:00Z",
      },
      {
        id: "dec_fold",
        todo_id: "todo_p418c",
        question: "Default disclosure threshold",
        choice: "Show 3 groups by default and expand the rest on demand.",
        source: "agent",
        created_at: "2026-12-01T08:25:00Z",
      },
      {
        id: "dec_pit_1",
        todo_id: "todo_p418c",
        question: "踩过的坑",
        choice: "Sibling PRs touching TasksBasicPage.test.tsx may need manual rebase resolution.",
        created_at: "2026-12-01T08:30:00Z",
        source: "agent",
      },
      {
        id: "dec_pit_2",
        todo_id: "todo_p418c",
        question: " 踩过的坑 ",
        choice: "Avoid unlayered flex alignment rules that clash with Tailwind v4 utilities.",
        reason: "Always declare explicit vertical container classes.",
        created_at: "2026-12-01T08:35:00Z",
        source: "agent",
      },
      {
        id: "dec_pit_3",
        todo_id: "todo_p418c",
        question: "踩过的坑",
        choice: "Never hardcode pixel font sizes in new CSS rules.",
        created_at: "2026-12-01T08:40:00Z",
        source: "agent",
      },
      {
        id: "dec_outcome",
        todo_id: "todo_p418c",
        question: "做完的结论",
        choice: "Shipped task detail decisions polish.\nPR: https://github.com/nwverse/persona/pull/22375。",
        reason: "All web quality gates passed.",
        source: "agent",
        created_at: "2026-12-01T09:00:00Z",
      },
    ];
    let currentDecisions = [...baseDecisions];
    const postedDecisions: Record<string, unknown>[] = [];

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith("/timeline")) return json({ id: "todo_p418c", manager: "team-mgr", events: [] });
        if (method === "POST" && url === "/api/v1/tasks/todo_p418c/decisions") {
          const body = JSON.parse(String(init?.body ?? "{}")) as { question: string; choice: string; reason?: string };
          postedDecisions.push(body);
          const created = {
            id: "dec_new_user",
            todo_id: "todo_p418c",
            question: body.question,
            choice: body.choice,
            ...(body.reason ? { reason: body.reason } : {}),
            source: "manual",
            created_at: "2026-12-01T09:10:00Z",
          };
          currentDecisions = [...currentDecisions, created];
          return json({ decision: created, inserted: true });
        }
        if (url.endsWith("/tasks/todo_p418c_other")) {
          return json({
            ...makeRichDetail({ id: "todo_p418c_other", title: "Other task", images: [], ask: null, start_error: "" }),
            decisions: baseDecisions.map((d) => ({ ...d, todo_id: "todo_p418c_other" })),
          });
        }
        return json({
          ...makeRichDetail({ id: "todo_p418c", title: "Decisions Polish Task", images: [], ask: null, start_error: "" }),
          decisions: currentDecisions,
        });
      }),
    );

    act(() => root.render(<TaskDetailView taskId="todo_p418c" manager="team-mgr" />));
    await flush();

    // 1. Criteria and decisions use dedicated left-aligned vertical classes (never .tasks-core-item-row).
    const criteriaList = host.querySelector<HTMLElement>('[data-testid="task-criteria-list"]')!;
    expect(criteriaList).not.toBeNull();
    const criteriaItems = [...criteriaList.querySelectorAll("li")];
    expect(criteriaItems.length).toBeGreaterThan(0);
    for (const item of criteriaItems) {
      expect(item.classList.contains("tasks-core-criteria-item")).toBe(true);
      expect(item.classList.contains("tasks-core-item-row")).toBe(false);
    }

    const decisionsSection = host.querySelector<HTMLElement>('[data-testid="task-decisions-section"]')!;
    expect(decisionsSection.querySelector(".tasks-core-item-row")).toBeNull();
    expect(decisionsSection.querySelector('[data-testid="task-decisions-count"]')?.textContent).toBe("8");

    // 2. Progressive disclosure: default shows 3 groups with Outcome prioritized first.
    const defaultItems = [...decisionsSection.querySelectorAll<HTMLLIElement>(".tasks-core-decision-item")];
    expect(defaultItems).toHaveLength(3);
    expect(defaultItems[0].getAttribute("data-outcome")).toBe("true");
    expect(defaultItems[0].textContent).toContain("做完的结论");

    // 3. Safe URLs in choice & reason render as clickable external anchors; unsafe protocols stay plain text.
    const defaultAnchors = [...decisionsSection.querySelectorAll<HTMLAnchorElement>(".tasks-core-decision-link")];
    expect(defaultAnchors.map((a) => a.getAttribute("href"))).toEqual([
      "https://github.com/nwverse/persona/pull/22375",
      "https://example.com/docs/css-layers",
      "https://example.com/guide?tab=1#top",
    ]);
    expect(defaultAnchors[0].textContent).toContain("nwverse/persona#22375");
    expect(defaultAnchors[0].getAttribute("title")).toBe("https://github.com/nwverse/persona/pull/22375");
    expect(defaultAnchors[0].getAttribute("target")).toBe("_blank");
    expect(defaultAnchors[0].getAttribute("rel")).toBe("noopener noreferrer");
    expect(decisionsSection.textContent).toContain("javascript:alert(1)");
    expect(decisionsSection.textContent).toContain("https://user:pass@evil.example/x");

    // 4. Toggle button shows remaining decision count (5) and expands to reveal grouped pitfalls.
    const toggleBtn = decisionsSection.querySelector<HTMLButtonElement>('[data-testid="task-decisions-toggle"]')!;
    expect(toggleBtn).not.toBeNull();
    expect(toggleBtn.getAttribute("aria-expanded")).toBe("false");
    expect(toggleBtn.textContent).toContain(t("tasks-core.decisions_expand", { count: 5 }));

    act(() => toggleBtn.click());
    await flush();

    expect(toggleBtn.getAttribute("aria-expanded")).toBe("true");
    expect(toggleBtn.textContent).toContain(t("tasks-core.decisions_collapse"));

    const expandedItems = [...decisionsSection.querySelectorAll<HTMLLIElement>(".tasks-core-decision-item")];
    // 8 total entries -> 1 Outcome + 4 distinct decisions + 1 merged pitfall group = 6 groups.
    expect(expandedItems).toHaveLength(6);

    const pitfallGroups = expandedItems.filter((li) => li.querySelector(".tasks-core-decision-question")?.textContent === "踩过的坑");
    expect(pitfallGroups).toHaveLength(1);
    expect(pitfallGroups[0].getAttribute("data-grouped")).toBe("true");
    expect(pitfallGroups[0].querySelector('[data-testid="task-decision-group-count"]')?.textContent).toBe("3");
    expect(pitfallGroups[0].querySelectorAll(".tasks-core-decision-point")).toHaveLength(3);

    // Collapse back to 3 groups.
    act(() => toggleBtn.click());
    await flush();
    expect(toggleBtn.getAttribute("aria-expanded")).toBe("false");
    expect(decisionsSection.querySelectorAll(".tasks-core-decision-item")).toHaveLength(3);

    // 5. Recording a new decision while collapsed auto-expands so the new entry is immediately visible.
    const addBtn = [...decisionsSection.querySelectorAll("button")].find((b) =>
      b.textContent?.includes(t("tasks-core.decision_add")),
    )!;
    act(() => addBtn.click());
    await flush();

    const setInput = (el: HTMLInputElement, val: string) => {
      const desc = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!;
      desc.set!.call(el, val);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    };

    const form = decisionsSection.querySelector("form")!;
    const inputs = [...form.querySelectorAll<HTMLInputElement>("input")];
    expect(inputs).toHaveLength(3);
    act(() => {
      setInput(inputs[0], "Release cadence");
      setInput(inputs[1], "Ship P4-18c independently");
      setInput(inputs[2], "Keeps PR diff small and reviewable");
    });
    act(() => {
      form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    await flush();

    expect(postedDecisions).toEqual([
      {
        question: "Release cadence",
        choice: "Ship P4-18c independently",
        reason: "Keeps PR diff small and reviewable",
      },
    ]);
    expect(decisionsSection.querySelector('[data-testid="task-decisions-count"]')?.textContent).toBe("9");
    const expandedToggle = decisionsSection.querySelector<HTMLButtonElement>('[data-testid="task-decisions-toggle"]')!;
    expect(expandedToggle.getAttribute("aria-expanded")).toBe("true");
    expect(decisionsSection.textContent).toContain("Ship P4-18c independently");

    // 6. Switching to another task resets decisions back to default collapsed state.
    act(() => root.render(<TaskDetailView taskId="todo_p418c_other" manager="team-mgr" />));
    await flush();
    const otherToggle = host.querySelector<HTMLButtonElement>('[data-testid="task-decisions-toggle"]')!;
    expect(otherToggle.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelectorAll('[data-testid="task-decisions-section"] .tasks-core-decision-item')).toHaveLength(3);
  });

  it("enforces five-tier attention order, renders TodoStageBar without duplicate PR link, promotes active gates, groups GitHub/GitLab repos with quick-paste, classifies Feishu/web sources, deduplicates brief goal, and folds past agents (P4-19c)", async () => {
    const postedLinks: Record<string, unknown>[] = [];
    let currentLinks: Array<{
      id: string;
      kind: string;
      external_ref: string;
      role: string;
      delivery_state?: string;
      label?: string;
      url?: string;
      created_at: string;
      updated_at: string;
    }> = [
      {
        id: "lk_gh_pr",
        kind: "github_pr",
        external_ref: "nwverse/persona#22512",
        role: "delivery",
        delivery_state: "open",
        label: "Five-tier task detail redesign",
        url: "https://github.com/nwverse/persona/pull/22512",
        created_at: "2026-12-01T08:20:00Z",
        updated_at: "2026-12-01T08:20:00Z",
      },
      {
        id: "lk_gh_issue",
        kind: "github_issue",
        external_ref: "nwverse/persona#19908",
        role: "reference",
        label: "Tasks architecture evolution",
        url: "https://github.com/nwverse/persona/issues/19908",
        created_at: "2026-12-01T08:21:00Z",
        updated_at: "2026-12-01T08:21:00Z",
      },
      {
        id: "lk_gl_mr",
        kind: "gitlab_mr",
        external_ref: "platform/core!42",
        role: "delivery",
        delivery_state: "merged",
        label: "Add pipeline hook",
        url: "https://gitlab.com/platform/core/-/merge_requests/42",
        created_at: "2026-12-01T08:22:00Z",
        updated_at: "2026-12-01T08:22:00Z",
      },
      {
        id: "lk_feishu_doc",
        kind: "lark_doc",
        external_ref: "docs.feishu.cn/docx/abc123",
        role: "reference",
        label: "Q4 Product Spec",
        url: "https://docs.feishu.cn/docx/abc123",
        created_at: "2026-12-01T08:23:00Z",
        updated_at: "2026-12-01T08:23:00Z",
      },
      {
        id: "lk_feishu_chat",
        kind: "lark_chat",
        external_ref: "oc_release_group",
        role: "context",
        label: "Release Sync Thread",
        url: "https://applink.feishu.cn/im/chat/oc_release_group",
        created_at: "2026-12-01T08:24:00Z",
        updated_at: "2026-12-01T08:24:00Z",
      },
      {
        id: "lk_web",
        kind: "url",
        external_ref: "design.example.com/tokens",
        role: "reference",
        label: "Token Reference",
        url: "https://design.example.com/tokens",
        created_at: "2026-12-01T08:25:00Z",
        updated_at: "2026-12-01T08:25:00Z",
      },
    ];

    vi.stubGlobal(
      "fetch",
      vi.fn((input: string, init?: RequestInit) => {
        const url = String(input);
        const method = init?.method ?? "GET";
        if (url.endsWith("/timeline")) {
          return json({
            id: "todo_p419c",
            manager: "team-mgr",
            events: [
              { kind: "created", at: "2026-12-01T08:00:00Z" },
              { kind: "started", at: "2026-12-01T08:10:00Z" },
            ],
          });
        }
        if (method === "POST" && url === "/api/v1/tasks/todo_p419c/links") {
          const body = JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>;
          postedLinks.push(body);
          const created = {
            id: `lk_added_${postedLinks.length}`,
            kind: String(body.kind ?? "url"),
            external_ref: String(body.external_ref ?? ""),
            role: String(body.role ?? "reference"),
            label: body.label ? String(body.label) : undefined,
            url: body.url ? String(body.url) : undefined,
            created_at: "2026-12-01T11:00:00Z",
            updated_at: "2026-12-01T11:00:00Z",
          };
          currentLinks = [...currentLinks, created];
          return json({ link: created });
        }
        if (url.endsWith("/tasks/todo_p419c_empty")) {
          return json({
            task: {
              id: "todo_p419c_empty",
              manager: "team-mgr",
              title: "Brand new task",
              notes: "Fresh notes float to top.",
              phase: "idle",
              stage: "plan",
              stage_kind: "general",
              created_at: "2026-12-01T08:00:00Z",
              updated_at: "2026-12-01T08:00:00Z",
              done_at: null,
              quiet: false,
              agents: [],
            },
            criteria: [],
            rounds: [],
            decisions: [],
            gates: [],
            links: [],
          });
        }
        if (url.endsWith("/tasks/todo_p419c_done")) {
          return json({
            ...makeRichDetail({
              id: "todo_p419c_done",
              title: "Shipped release",
              phase: "done",
              stage: "merge",
              stage_kind: "code",
              done_at: "2026-12-01T12:00:00Z",
              ask: null,
              start_error: "",
              images: [],
            }),
            links: [],
            gates: [],
          });
        }
        return json({
          ...makeRichDetail({
            id: "todo_p419c",
            title: "Ship Core Tasks Web UI",
            stage: "review",
            stage_kind: "code",
            images: [],
            brief: {
              id: "brief_dup",
              created_at: "2026-12-01T08:00:00Z",
              started_by: "owner",
              goal: "Ship Core Tasks Web UI",
              out_of_bounds: ["No server changes"],
            },
            agents: [
              {
                machine_id: "mac-studio",
                session_id: "sess_live",
                linked_at: "2026-12-01T09:00:00Z",
                title: "Live Frontend Worker",
                agent: "claude",
              },
              {
                machine_id: "mac-studio",
                session_id: "sess_old_1",
                linked_at: "2026-12-01T07:00:00Z",
                released_at: "2026-12-01T07:45:00Z",
                title: "Past Research Worker",
                agent: "codex",
              },
            ],
          }),
          gates: [
            {
              id: "blk_active",
              kind: "pr_merged",
              target: "https://github.com/nwverse/persona/pull/22512",
              state: "active",
              edge_epoch: 1,
              created_at: "2026-12-01T08:10:00Z",
              updated_at: "2026-12-01T08:10:00Z",
            },
            {
              id: "blk_done",
              kind: "todo_done",
              target: "todo_prereq_1",
              target_title: "Draft the release notes",
              target_status: "done",
              state: "satisfied",
              edge_epoch: 1,
              created_at: "2026-12-01T07:00:00Z",
              updated_at: "2026-12-01T07:30:00Z",
            },
          ],
          links: currentLinks,
        });
      }),
    );

    act(() => root.render(<TaskDetailView taskId="todo_p419c" manager="team-mgr" />));
    await flush();

    // 1. Tier 1: TodoStageBar renders 6 steps with current="review" and NO duplicate PR anchor inside it.
    const stageBar = host.querySelector<HTMLElement>('[data-testid="task-detail-stage-bar"]')!;
    expect(stageBar).not.toBeNull();
    expect(stageBar.querySelectorAll("ol > li")).toHaveLength(6);
    expect(stageBar.querySelector('li[data-stage="review"]')?.getAttribute("data-state")).toBe("current");
    expect(stageBar.querySelector('li[data-stage="develop"]')?.getAttribute("data-state")).toBe("done");
    expect(stageBar.querySelector('li[data-stage="merge"]')?.getAttribute("data-state")).toBe("ahead");
    expect(stageBar.querySelector("a")).toBeNull();

    // 2. Five-tier DOM ordering:
    // Tier 1 (stageBar -> startError -> askCard -> waitBanner -> activeGates)
    // -> Tier 2 (links) -> Tier 3 (brief -> agents -> externalRun)
    // -> Tier 4 (decisions -> notes) -> Tier 5 (gatesHistory -> timeline)
    const orderedTestIds = [
      "task-detail-stage-bar",
      "task-start-error",
      "task-ask-card",
      "task-detail-wait-banner",
      "task-gates-section",
      "task-links-section",
      "task-brief-section",
      "task-agents-section",
      "task-external-run-section",
      "task-decisions-section",
      "task-notes-section",
      "task-gates-history",
      "task-timeline-section",
    ];
    const orderedNodes = orderedTestIds.map((id) => {
      const el = host.querySelector<HTMLElement>(`[data-testid="${id}"]`);
      expect(el, `missing ${id}`).not.toBeNull();
      return el!;
    });
    for (let i = 0; i < orderedNodes.length - 1; i++) {
      const follows = Boolean(
        orderedNodes[i].compareDocumentPosition(orderedNodes[i + 1]) & Node.DOCUMENT_POSITION_FOLLOWING,
      );
      expect(follows, `${orderedTestIds[i]} should precede ${orderedTestIds[i + 1]}`).toBe(true);
    }

    // Active gate is promoted in Tier 1; satisfied historical gate is folded at bottom near timeline.
    expect(host.querySelector('[data-testid="task-gates-section"]')?.textContent).toContain("nwverse/persona#22512");
    expect(host.querySelector('[data-testid="task-gates-section"]')?.textContent).not.toContain("Draft the release notes");
    const gatesHistory = host.querySelector<HTMLElement>('[data-testid="task-gates-history"]')!;
    const gatesHeader = gatesHistory.querySelector<HTMLButtonElement>(":scope > button[aria-expanded]")!;
    expect(gatesHeader.getAttribute("aria-expanded")).toBe("false");
    act(() => gatesHeader.click()); // the past gates mount when the fold opens
    expect(gatesHistory.textContent).toContain("Draft the release notes"); // by its title, never its id (#26743)
    expect(gatesHistory.textContent).not.toContain("todo_prereq_1");

    // 3. Tier 2: GitHub & GitLab grouped repo cards + Feishu/Web typed cards + quick-paste URL mount.
    const repoGroups = [...host.querySelectorAll<HTMLElement>('[data-testid="task-links-repo-group"]')];
    expect(repoGroups).toHaveLength(2);
    expect(repoGroups[0].getAttribute("data-repo-provider")).toBe("github");
    expect(repoGroups[0].querySelector('[data-repository-mark="github"]')).not.toBeNull();
    expect(repoGroups[0].textContent).toContain("github.com/nwverse/persona");
    expect(repoGroups[0].querySelector('[data-testid="task-links-repo-count"]')?.textContent).toBe("2");
    expect(repoGroups[0].textContent).toContain("#22512");
    expect(repoGroups[0].textContent).toContain("#19908");
    expect(repoGroups[0].textContent).toContain(t("tasks-core.link_state_open"));

    expect(repoGroups[1].getAttribute("data-repo-provider")).toBe("gitlab");
    expect(repoGroups[1].querySelector('[data-repository-mark="gitlab"]')).not.toBeNull();
    expect(repoGroups[1].textContent).toContain("gitlab.com/platform/core");
    expect(repoGroups[1].textContent).toContain("!42");
    expect(repoGroups[1].textContent).toContain(t("tasks-core.link_state_merged"));

    const otherItems = [...host.querySelectorAll<HTMLElement>('[data-testid="task-links-other-item"]')];
    expect(otherItems.map((el) => el.getAttribute("data-source-type"))).toEqual(["lark_doc", "lark_chat", "web"]);
    expect(otherItems[0].textContent).toContain(t("tasks-core.link_kind_lark_doc"));
    expect(otherItems[1].textContent).toContain(t("tasks-core.link_kind_lark_chat"));
    expect(otherItems[2].textContent).toContain("design.example.com");

    // Inline quick-paste bar: rejects invalid URL, then parses & mounts GitHub PR and GitLab Issue in one click.
    const setInput = (el: HTMLInputElement, val: string) => {
      const desc = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!;
      desc.set!.call(el, val);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    };
    const quickForm = host.querySelector<HTMLFormElement>('[data-testid="task-links-quick-paste-form"]')!;
    const quickInput = host.querySelector<HTMLInputElement>('[data-testid="task-links-quick-paste-input"]')!;
    act(() => setInput(quickInput, "https://docs.example.com/not-a-pr"));
    act(() => quickForm.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
    await flush();
    expect(host.querySelector('[data-testid="task-links-quick-paste-error"]')).not.toBeNull();
    expect(postedLinks).toHaveLength(0);

    act(() => setInput(quickInput, "https://github.com/nwverse/persona/pull/22999"));
    act(() => quickForm.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
    await flush();
    expect(postedLinks[0]).toEqual({
      kind: "github_pr",
      external_ref: "nwverse/persona#22999",
      role: "delivery",
      url: "https://github.com/nwverse/persona/pull/22999",
    });

    act(() => setInput(quickInput, "https://github.com/nwverse/persona/issues/23001"));
    act(() => quickForm.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
    await flush();
    expect(postedLinks[1]).toEqual({
      kind: "github_issue",
      external_ref: "nwverse/persona#23001",
      role: "reference",
      url: "https://github.com/nwverse/persona/issues/23001",
    });

    // 4. Tier 3: Brief goal matching task.title is hidden; criteria progress count renders; past agents start open and fold on click.
    expect(host.querySelector('[data-testid="task-brief-goal"]')).toBeNull();
    expect(host.querySelector('[data-testid="task-criteria-progress"]')?.textContent).toContain("1/2");
    expect(host.querySelectorAll('[data-testid="task-agent-row"][data-agent-active="true"]')).toHaveLength(1);
    const agentsToggle = host.querySelector<HTMLButtonElement>('[data-testid="task-agents-history-toggle"]')!;
    expect(agentsToggle.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelectorAll('[data-testid="task-agent-row"][data-agent-active="false"]')).toHaveLength(1);
    act(() => agentsToggle.click());
    await flush();
    expect(agentsToggle.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector('[data-testid="task-agents-history-list"]')).toBeNull();

    // 5. General stage_kind & empty new task: stage bar and empty links section stay hidden; notes sit right below hero.
    act(() => root.render(<TaskDetailView taskId="todo_p419c_empty" manager="team-mgr" />));
    await flush();
    expect(host.querySelector('[data-testid="task-detail-stage-bar"]')).toBeNull();
    expect(host.querySelector('[data-testid="task-links-section"]')).toBeNull();
    expect(host.querySelector('[data-testid="task-notes-display"]')?.textContent).toContain("Fresh notes float to top.");

    // 6. Terminal task renders Done step in TodoStageBar.
    act(() => root.render(<TaskDetailView taskId="todo_p419c_done" manager="team-mgr" />));
    await flush();
    const doneBar = host.querySelector<HTMLElement>('[data-testid="task-detail-stage-bar"]')!;
    expect(doneBar.querySelector('li[data-stage="done"]')?.getAttribute("data-state")).toBe("done");
  });

  // A session of a linked agent, as the hub lists it.
  const linkedSession = (session_id: string, title: string, state: "working" | "needs_you" | "unread" | "idle" | "offline") => ({
    manager: "team-mgr",
    machine_id: "mac-studio",
    session_id,
    title,
    cwd: "/repo",
    status: state === "working" ? "working" : state === "needs_you" ? "blocked" : "done",
    state,
  });
  const linkedAgent = (session_id: string, title: string, linked_at: string, extra: Record<string, string> = {}) => ({
    machine_id: "mac-studio",
    session_id,
    linked_at,
    title,
    agent: "claude",
    ...extra,
  });
  const serveTaskDetail = (id: string, agents: ReturnType<typeof linkedAgent>[], extra: Record<string, unknown> = {}) =>
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = typeof input === "string" ? input : input instanceof Request ? input.url : String(input);
      if (url.endsWith("/timeline")) return json({ events: [] });
      if (url.endsWith("/repositories") || url.includes("/external-bindings") || url.includes("/assistant")) {
        return json({ repositories: [], bindings: [], communications: [] });
      }
      return json({ ...makeRichDetail({ id, title: "Check agent status split", agents, ...extra }), links: [], gates: [] });
    });
  const rowsIn = (list: string) =>
    [...host.querySelectorAll<HTMLElement>(`[data-testid="${list}"] [data-testid="task-agent-row"]`)];

  it("keeps every live linked session in the list with its state, and shows past sessions open", async () => {
    applyCompleteSessions([
      linkedSession("sess_running", "Running worker", "working"),
      linkedSession("sess_asking", "Asking worker", "needs_you"),
      linkedSession("sess_unread", "Unread worker", "unread"),
      linkedSession("sess_seen", "Seen worker", "idle"),
      linkedSession("sess_stopped", "Stopped worker", "offline"),
    ]);
    serveTaskDetail("todo_agent_states", [
      linkedAgent("sess_running", "Running worker", "2026-12-01T09:00:00Z"),
      linkedAgent("sess_asking", "Asking worker", "2026-12-01T08:50:00Z"),
      linkedAgent("sess_unread", "Unread worker", "2026-12-01T08:40:00Z"),
      linkedAgent("sess_seen", "Seen worker", "2026-12-01T08:30:00Z"),
      linkedAgent("sess_stopped", "Stopped worker", "2026-12-01T08:20:00Z"),
      linkedAgent("sess_released", "Released worker", "2026-12-01T07:00:00Z", { released_at: "2026-12-01T07:30:00Z" }),
    ]);

    act(() => root.render(<TaskDetailView taskId="todo_agent_states" manager="team-mgr" />));
    await flush();

    const active = rowsIn("task-agents-active-list");
    expect(active.map((r) => r.textContent)).toEqual([
      expect.stringContaining("Running worker"),
      expect.stringContaining("Asking worker"),
      expect.stringContaining("Unread worker"),
      expect.stringContaining("Seen worker"),
    ]);
    expect(active[0].textContent).toContain(stateName("working"));
    expect(active[1].textContent).toContain(stateName("needs_you"));
    expect(active[2].textContent).toContain(stateName("unread"));
    expect(active[3].textContent).toContain(stateName("idle"));
    expect(active[1].querySelector(".tasks-core-pill")?.getAttribute("data-tone")).toBe("attention");
    expect(active[3].querySelector(".tasks-core-pill")?.getAttribute("data-tone")).toBe("muted");

    // past sessions are open without a click
    const toggle = host.querySelector<HTMLButtonElement>('[data-testid="task-agents-history-toggle"]')!;
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    const past = rowsIn("task-agents-history-list");
    expect(past).toHaveLength(2);
    expect(past[0].textContent).toContain("Stopped worker");
    expect(past[0].textContent).toContain(stateName("offline"));
    expect(past[1].textContent).toContain("Released worker");
    expect(past[1].textContent).toContain(t("tasks-core.agent_released"));

    act(() => toggle.click());
    await flush();
    expect(rowsIn("task-agents-history-list")).toHaveLength(0);
    expect(toggle.textContent).toContain("2");
  });

  it("does not move a linked session when its turn ends and the user reads it", async () => {
    applyCompleteSessions([
      linkedSession("sess_a", "First worker", "working"),
      linkedSession("sess_b", "Second worker", "working"),
    ]);
    serveTaskDetail("todo_agent_stable", [
      linkedAgent("sess_a", "First worker", "2026-12-01T09:00:00Z"),
      linkedAgent("sess_b", "Second worker", "2026-12-01T08:00:00Z"),
    ]);

    act(() => root.render(<TaskDetailView taskId="todo_agent_stable" manager="team-mgr" />));
    await flush();
    expect(rowsIn("task-agents-active-list").map((r) => r.textContent)).toEqual([
      expect.stringContaining("First worker"),
      expect.stringContaining("Second worker"),
    ]);

    for (const state of ["unread", "idle"] as const) {
      act(() =>
        applyCompleteSessions([linkedSession("sess_a", "First worker", state), linkedSession("sess_b", "Second worker", "working")]),
      );
      await flush();
      const rows = rowsIn("task-agents-active-list");
      expect(rows.map((r) => r.textContent)).toEqual([
        expect.stringContaining("First worker"),
        expect.stringContaining("Second worker"),
      ]);
      expect(rows[0].textContent).toContain(stateName(state));
      expect(host.querySelector('[data-testid="task-agents-history-toggle"]')).toBeNull();
    }
  });

  it("keeps Open in the header when the only linked session is seen", async () => {
    applyCompleteSessions([linkedSession("sess_seen", "Seen worker", "idle")]);
    serveTaskDetail("todo_agent_seen", [linkedAgent("sess_seen", "Seen worker", "2026-12-01T09:00:00Z")]);

    act(() => root.render(<TaskDetailView taskId="todo_agent_seen" manager="team-mgr" canWrite />));
    await flush();

    expect(rowsIn("task-agents-active-list")).toHaveLength(1);
    expect(host.querySelector('[data-testid="task-open-active-agent"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="task-hand-over"]')).toBeNull();
  });

  it("moves sessions that are not running to past sessions once the task is done", async () => {
    applyCompleteSessions([
      linkedSession("sess_running", "Running worker", "working"),
      linkedSession("sess_seen", "Seen worker", "idle"),
    ]);
    serveTaskDetail(
      "todo_agent_done",
      [
        linkedAgent("sess_running", "Running worker", "2026-12-01T09:00:00Z"),
        linkedAgent("sess_seen", "Seen worker", "2026-12-01T08:00:00Z"),
      ],
      { done_at: "2026-12-01T10:00:00Z" },
    );

    act(() => root.render(<TaskDetailView taskId="todo_agent_done" manager="team-mgr" />));
    await flush();

    expect(rowsIn("task-agents-active-list").map((r) => r.textContent)).toEqual([expect.stringContaining("Running worker")]);
    const past = rowsIn("task-agents-history-list");
    expect(past).toHaveLength(1);
    expect(past[0].textContent).toContain("Seen worker");
    expect(past[0].textContent).toContain(stateName("idle"));
  });
});
