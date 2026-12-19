// @vitest-environment jsdom
import { act, useEffect } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementVisibility,
} from "../../lib/ui-placements-wire";

const placementsState = vi.hoisted(() => ({
  value: undefined as PublicPlacements | undefined,
  narrow: false,
  tabbed: false,
}));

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

vi.mock("../../lib/ui-placements-client", async (original) => ({
  ...(await original<typeof import("../../lib/ui-placements-client")>()),
  usePublicUIPlacements: () => placementsState.value,
}));

vi.mock("../../lib/viewport", async (original) => ({
  ...(await original<typeof import("../../lib/viewport")>()),
  useMedia: () => placementsState.narrow,
}));

vi.mock("../../lib/ui-lab-preferences", async (original) => ({
  ...(await original<typeof import("../../lib/ui-lab-preferences")>()),
  useUILab: (name: string) => name === "task_detail_tabs" && placementsState.tabbed,
}));

vi.mock("../../core/TasksSlots", async (original) => ({
  ...(await original<typeof import("../../core/TasksSlots")>()),
  TaskDetailSlot: function TestContribution() {
    const setTools = useTaskDetailHeaderBridge()?.setTools;
    useEffect(() => {
      const item = { icon: "branch", onSelect: vi.fn() };
      setTools?.([
        { ...item, placementId: "core/tasks.split", label: "Split task" },
        { ...item, placementId: "core/tasks.unknown", label: "Unregistered tool" },
      ] as TaskDetailTool[]);
      return () => setTools?.([]);
    }, [setTools]);
    return null;
  },
}));

vi.mock("../../features/tasks/lazy-task-dialog", () => ({
  HandoverDialog: Object.assign(() => null, { preload: () => Promise.resolve() }),
}));

import { clearTaskCache, taskID, taskManagerID, type TaskDetailsResponse } from "../../features/tasks";
import { taskDetailHeaderTools, useTaskDetailHeaderBridge, type TaskDetailTool } from "./TaskDetailHeaderContext";
import { initI18n, t } from "../../i18n";
import { settleRosterDefault } from "../../lib/manager-choice";
import { setRoster } from "../../lib/managers";
import { getState, patchAssistant } from "../../lib/store";
import TaskDeliverables from "../assistant/TaskDeliverables";
import { TaskWatchInfo } from "../assistant/TaskWatchInfo";
import { TaskDetailView } from "./TaskDetailView";
import { TasksBasicPage } from "./TasksBasicPage";
import {
  projectTasksBoardToolbar,
  TASKS_BOARD_FIND,
  TASKS_BOARD_TOOLBAR_REGION,
  TASKS_OPEN_DETAIL,
} from "./tasks-board-toolbar-placements";
import {
  projectTasksDetailToolbar,
  TASKS_DELETE,
  TASKS_DETAIL_TOOLBAR_REGION,
  TASKS_DONE_CHECK,
  TASKS_HANDOFF,
  TASKS_OPEN_DELIVERABLES,
  TASKS_QUIET,
  TASKS_REFRESH,
  TASKS_ROLE_PIPELINE,
  TASKS_WATCH_INFO,
} from "./tasks-detail-toolbar-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const owner = {
  kind: "hub_public" as const,
  hub_scope: "hub-1",
  manager_id: uIPlacementManagerID("default"),
};

const webEntry = (id: string, visibility: UIPlacementVisibility) => ({
  id: uIPlacementID(id),
  visibility,
  binding: { hosts: ["web"] },
});

const defaultBoardBucket: UIPlacementBucket = {
  scope: uIPlacementScope("global"),
  region_id: uIPlacementRegionID(TASKS_BOARD_TOOLBAR_REGION),
  entries: [
    webEntry(TASKS_BOARD_FIND, "pinned"),
    webEntry(TASKS_OPEN_DETAIL, "pinned"),
  ],
};

const defaultDetailBucket: UIPlacementBucket = {
  scope: uIPlacementScope("global"),
  region_id: uIPlacementRegionID(TASKS_DETAIL_TOOLBAR_REGION),
  entries: [
    webEntry(TASKS_DONE_CHECK, "more"),
    webEntry(TASKS_QUIET, "more"),
    webEntry(TASKS_REFRESH, "more"),
    webEntry(TASKS_DELETE, "more"),
    webEntry(TASKS_OPEN_DELIVERABLES, "pinned"),
    webEntry(TASKS_HANDOFF, "pinned"),
    webEntry(TASKS_WATCH_INFO, "pinned"),
    webEntry(TASKS_ROLE_PIPELINE, "hidden"),
  ],
};

function makeSnapshot(overrides: UIPlacementBucket[] = []): PublicPlacements {
  return {
    layout: {
      owner,
      revision: uIPlacementRevision("rev-1"),
      baseline: [defaultBoardBucket, defaultDetailBucket],
      overrides,
    },
    recommendation: {
      digest: "digest-1",
      baseline: [defaultBoardBucket, defaultDetailBucket],
    },
  };
}

const flush = async (times = 8) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

describe("Tasks board & detail toolbar projections", () => {
  it("projects core/tasks.board-toolbar defaults and scope overrides", () => {
    expect(projectTasksBoardToolbar(undefined, "regular")).toMatchObject({
      showBoardFind: true,
      showOpenDetail: true,
    });

    const snap = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TASKS_BOARD_TOOLBAR_REGION),
        entries: [{ id: uIPlacementID(TASKS_BOARD_FIND), visibility: "hidden" }],
      },
      {
        scope: uIPlacementScope("web:compact"),
        region_id: uIPlacementRegionID(TASKS_BOARD_TOOLBAR_REGION),
        entries: [{ id: uIPlacementID(TASKS_OPEN_DETAIL), visibility: "hidden" }],
      },
    ]);

    expect(projectTasksBoardToolbar(snap, "regular")).toMatchObject({
      showBoardFind: false,
      showOpenDetail: true,
    });
    expect(projectTasksBoardToolbar(snap, "compact")).toMatchObject({
      showBoardFind: true,
      showOpenDetail: false,
    });
  });

  const released = [
    "core/tasks.split", "core/tasks.merge", "core/tasks.parent", "core/tasks.subtask", "core/tasks.trace",
    "core/tasks.add-gate", "core/tasks.add-decision", "core/tasks.external-run",
  ];

  it("allows only registered single tools, and projects them with the built-in tab actions", () => {
    const item = { label: "Split", icon: "branch", onSelect: vi.fn() };
    const tools = taskDetailHeaderTools([
      { ...item, key: "unknown" },
      { ...item, placementId: "core/tasks.refresh" },
      { ...item, placementId: "core/tasks.unknown" },
      { ...item, placementId: "core/tasks.split" },
      { ...item, placementId: "core/tasks.split", children: [item] },
    ] as TaskDetailTool[]);
    expect([...tools.values()]).toEqual([{ ...item, key: "split" }]);

    const snapshot = makeSnapshot();
    snapshot.effective = [{
      scope: uIPlacementScope("web:regular"),
      region_id: uIPlacementRegionID(TASKS_DETAIL_TOOLBAR_REGION),
      entries: released.map(id => webEntry(id, id === "core/tasks.add-decision" ? "pinned" : "hidden")),
    }];
    const regular = projectTasksDetailToolbar(snapshot, "regular");
    expect(regular.pinnedHeader).toContain("core/tasks.add-decision");
    expect(regular.moreHeader.filter(id => released.includes(id))).toEqual([]);
    expect([...regular.pinnedHeader, ...regular.moreHeader].filter(id => tools.has(id))).toEqual([]);
    expect(projectTasksDetailToolbar(snapshot, "compact").moreHeader.slice(0, released.length)).toEqual(released);
  });

  it("keeps core/tasks.role-pipeline hidden until an override makes it visible", () => {
    const hidden = projectTasksDetailToolbar(undefined, "regular");
    expect(hidden.visibility[TASKS_ROLE_PIPELINE]).toBe("hidden");
    expect([...hidden.pinnedHeader, ...hidden.moreHeader]).not.toContain(TASKS_ROLE_PIPELINE);
    const shown = projectTasksDetailToolbar(makeSnapshot([{
      scope: uIPlacementScope("web:regular"),
      region_id: uIPlacementRegionID(TASKS_DETAIL_TOOLBAR_REGION),
      entries: [webEntry(TASKS_ROLE_PIPELINE, "more")],
    }]), "regular");
    expect(shown.moreHeader).toContain(TASKS_ROLE_PIPELINE);
  });

  it("projects core/tasks.detail-toolbar defaults, pins, hides, and reorders", () => {
    const bundled = projectTasksDetailToolbar(undefined, "regular");
    expect(bundled.pinnedHeader).toEqual([TASKS_HANDOFF]);
    expect(bundled.moreHeader).toEqual([...released, TASKS_DONE_CHECK, TASKS_QUIET, TASKS_REFRESH, TASKS_DELETE]);
    expect(bundled.showDeliverables).toBe(true);
    expect(bundled.showWatchInfo).toBe(true);

    const snap = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TASKS_DETAIL_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(TASKS_DONE_CHECK), visibility: "pinned" },
          { id: uIPlacementID(TASKS_REFRESH), visibility: "pinned" },
          { id: uIPlacementID(TASKS_HANDOFF), visibility: "more" },
          { id: uIPlacementID(TASKS_OPEN_DELIVERABLES), visibility: "hidden" },
          { id: uIPlacementID(TASKS_WATCH_INFO), visibility: "hidden" },
        ],
      },
    ]);

    const projected = projectTasksDetailToolbar(snap, "regular");
    expect(projected.pinnedHeader).toEqual([TASKS_DONE_CHECK, TASKS_REFRESH]);
    expect(projected.moreHeader).toEqual([...released, TASKS_QUIET, TASKS_DELETE, TASKS_HANDOFF]);
    expect(projected.showDeliverables).toBe(false);
    expect(projected.showWatchInfo).toBe(false);
  });
});

describe("Tasks runtime placement wiring", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    await initI18n("en");
    clearTaskCache();
    settleRosterDefault();
    setRoster({ default: "assistant", managers: [{ id: "assistant", name: "Home", online: true, tasks_contracts_v1: true }] });
    placementsState.value = undefined;
    placementsState.narrow = false;
    placementsState.tabbed = false;
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(async () => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    setRoster(null);
    clearTaskCache();
    placementsState.value = undefined;
    placementsState.narrow = false;
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    await initI18n("zh-Hans");
  });

  it("hides core/tasks.board-find in TasksBasicPage when overridden", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: string) => {
      const url = new URL(input, location.origin);
      if (url.pathname === "/api/v1/tasks") {
        return Response.json({
          tasks: [
            {
              id: "todo_1",
              manager: "assistant",
              title: "Release checklist",
              phase: "idle",
              created_at: "2026-12-05T00:00:00Z",
              updated_at: "2026-12-05T00:00:00Z",
              done_at: null,
              quiet: false,
              agents: [],
            },
          ],
          total: 1,
        });
      }
      return Response.json({});
    }));

    act(() => root.render(<TasksBasicPage onToggleSidebar={() => {}} />));
    await flush();
    expect(host.querySelector(`[data-ui-placement="${TASKS_BOARD_FIND}"]`)).not.toBeNull();

    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TASKS_BOARD_TOOLBAR_REGION),
        entries: [{ id: uIPlacementID(TASKS_BOARD_FIND), visibility: "hidden" }],
      },
    ]);
    act(() => root.render(<TasksBasicPage onToggleSidebar={() => {}} />));
    await flush();
    expect(host.querySelector(`[data-ui-placement="${TASKS_BOARD_FIND}"]`)).toBeNull();
  });

  function stubTaskDetail() {
    vi.stubGlobal("fetch", vi.fn(async (input: string) => {
      const url = new URL(input, location.origin);
      if (url.pathname === "/api/v1/tasks/todo_p53") {
        const detail: TaskDetailsResponse = {
          task: {
            id: taskID("todo_p53"),
            manager: taskManagerID("assistant"),
            title: "Ship Phase 5-3",
            notes: "",
            phase: "idle",
            created_at: "2026-12-05T00:00:00Z",
            updated_at: "2026-12-05T00:00:00Z",
            done_at: null,
            quiet: false,
            agents: [],
          },
          criteria: [],
          rounds: [],
          decisions: [],
          links: [],
          gates: [],
          handoffs: [],
        };
        return Response.json(detail);
      }
      if (url.pathname === "/api/v1/tasks/todo_p53/timeline") {
        return Response.json({ id: "todo_p53", manager: "assistant", events: [] });
      }
      return Response.json({});
    }));
  }

  it("keeps released tab actions in More until adopted and filters contributions at the header", async () => {
    stubTaskDetail();
    placementsState.tabbed = true;
    const renderDetail = () => act(() => root.render(<TaskDetailView taskId="todo_p53" manager="assistant" canWrite />));
    const menuLabels = () => [...document.querySelectorAll('[role="menuitem"]')].map(item => item.textContent?.trim());
    const gate = t("tasks-core.add_prerequisite");
    const decision = t("tasks-core.decision_add");
    const external = t("tasks-core.external_run_edit");
    renderDetail();
    await flush();
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="task-detail-more-menu"] button')!.click());
    await flush();
    expect(menuLabels().slice(0, 4)).toEqual(["Split task", gate, decision, external]);
    expect(menuLabels()).not.toContain("Unregistered tool");

    placementsState.value = makeSnapshot();
    placementsState.value.effective = [{
      scope: uIPlacementScope("web:regular"),
      region_id: uIPlacementRegionID(TASKS_DETAIL_TOOLBAR_REGION),
      entries: [
        webEntry("core/tasks.split", "hidden"),
        webEntry("core/tasks.add-gate", "hidden"),
        webEntry("core/tasks.add-decision", "pinned"),
        webEntry("core/tasks.external-run", "hidden"),
      ],
    }];
    renderDetail();
    await flush();
    expect(host.querySelector('[data-ui-placement="core/tasks.add-decision"] button')).not.toBeNull();
    expect(menuLabels()).toContain(t("tasks-core.refresh"));
    for (const label of ["Split task", "Unregistered tool", gate, decision, external]) {
      expect(menuLabels()).not.toContain(label);
    }
  });

  it("pins done-check and refresh in TaskDetailView while tucking handoff and keeping Done + More protected", async () => {
    stubTaskDetail();
    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TASKS_DETAIL_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(TASKS_DONE_CHECK), visibility: "pinned" },
          { id: uIPlacementID(TASKS_REFRESH), visibility: "pinned" },
          { id: uIPlacementID(TASKS_HANDOFF), visibility: "more" },
        ],
      },
    ]);

    act(() => root.render(<TaskDetailView taskId="todo_p53" manager="assistant" canWrite />));
    await flush();

    const bar = host.querySelector<HTMLElement>('[data-testid="task-detail-sticky-actions"]')!;
    expect(bar.querySelector(`[data-ui-placement="${TASKS_DONE_CHECK}"]`)).not.toBeNull();
    expect(bar.querySelector(`[data-ui-placement="${TASKS_REFRESH}"]`)).not.toBeNull();
    expect(bar.querySelector('[data-testid="task-hand-over"]')).toBeNull();
    // Host-protected primary Done action + ⋯ trigger stay visible.
    expect(bar.querySelector('[data-testid="task-toggle-done"]')).not.toBeNull();
    const moreWrap = bar.querySelector<HTMLElement>('[data-testid="task-detail-more-menu"]');
    expect(moreWrap?.dataset.uiProtected).toBe("true");

    // Clicking ⋯ reveals tucked Hand off along with Quiet and Delete.
    act(() => moreWrap!.querySelector("button")!.click());
    await flush();
    expect(document.body.textContent).toContain(t("tasks-core.action_hand_over"));
  });

  it.each(["more", "pinned"] as const)("shows the role-pipeline action in task detail when its placement is %s", async (visibility) => {
    stubTaskDetail();
    Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: true, conversations: [] } });
    act(() => patchAssistant({ collaboration_roles: true }));
    placementsState.value = makeSnapshot([{
      scope: uIPlacementScope("web:regular"),
      region_id: uIPlacementRegionID(TASKS_DETAIL_TOOLBAR_REGION),
      entries: [webEntry(TASKS_ROLE_PIPELINE, visibility)],
    }]);
    act(() => root.render(<TaskDetailView taskId="todo_p53" manager="assistant" canWrite />));
    await flush();
    const bar = host.querySelector<HTMLElement>('[data-testid="task-detail-sticky-actions"]')!;
    if (visibility === "pinned") {
      const pinned = bar.querySelector<HTMLElement>(`[data-ui-placement="${TASKS_ROLE_PIPELINE}"]`);
      expect(pinned).not.toBeNull();
      await act(async () => pinned!.querySelector<HTMLButtonElement>("button")!.click());
      await flush();
    } else {
      expect(bar.querySelector(`[data-ui-placement="${TASKS_ROLE_PIPELINE}"]`)).toBeNull();
      await act(async () => bar.querySelector<HTMLButtonElement>('[data-testid="task-detail-more-menu"] button')!.click());
      await flush();
      const item = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent?.includes(t("assistant-taskpanel.start_role_pipeline")));
      expect(item).toBeDefined();
      await act(async () => item!.click());
      await flush();
    }
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]');
    expect(dialog?.textContent).toContain(t("role-pipeline.start_title"));
    expect(dialog?.textContent).toContain(t("role-pipeline.start_hint"));
    act(() => patchAssistant({ collaboration_roles: false }));
  });

  it("hides the role-pipeline action in task detail by default", async () => {
    stubTaskDetail();
    Object.assign(getState(), { assistant: { manager: "assistant", collaboration_roles: true, conversations: [] } });
    act(() => patchAssistant({ collaboration_roles: true }));
    act(() => root.render(<TaskDetailView taskId="todo_p53" manager="assistant" canWrite />));
    await flush();
    const bar = host.querySelector<HTMLElement>('[data-testid="task-detail-sticky-actions"]')!;
    expect(bar.querySelector(`[data-ui-placement="${TASKS_ROLE_PIPELINE}"]`)).toBeNull();
    act(() => bar.querySelector<HTMLButtonElement>('[data-testid="task-detail-more-menu"] button')!.click());
    await flush();
    const labels = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].map((el) => el.textContent?.trim() ?? "");
    expect(labels.some((label) => label.includes(t("assistant-taskpanel.start_role_pipeline")))).toBe(false);
    act(() => patchAssistant({ collaboration_roles: false }));
  });

  it("governs TaskDeliverables and TaskWatchInfo via core/tasks.open-deliverables and core/tasks.watch-info", async () => {
    const todo = {
      id: "todo_deliv",
      title: "Deliverable task",
      created_at: "2026-12-05T00:00:00Z",
      updated_at: "2026-12-05T00:00:00Z",
      goal_review: {
        text: "Delivered PR #1",
        artifacts: [{ kind: "pr" as const, url: "https://github.com/nwverse/persona/pull/1" }],
      },
    };
    const watch = {
      trigger: "exit_code" as const,
      exit_code: 0,
      command: "echo ok",
      machine: "mac",
      interval_s: 60,
      timeout_s: 600,
      risk: "low" as const,
      park_at: "2026-12-05T00:00:00Z",
    };

    act(() => {
      root.render(
        <div>
          <TaskDeliverables todo={todo} />
          <TaskWatchInfo todo={todo} watch={watch} expanded />
        </div>,
      );
    });
    await flush();
    expect(host.querySelector(`[data-ui-placement="${TASKS_OPEN_DELIVERABLES}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${TASKS_WATCH_INFO}"]`)).not.toBeNull();

    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TASKS_DETAIL_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(TASKS_OPEN_DELIVERABLES), visibility: "hidden" },
          { id: uIPlacementID(TASKS_WATCH_INFO), visibility: "hidden" },
        ],
      },
    ]);
    act(() => {
      root.render(
        <div>
          <TaskDeliverables todo={todo} />
          <TaskWatchInfo todo={todo} watch={watch} expanded />
        </div>,
      );
    });
    await flush();
    expect(host.querySelector(`[data-ui-placement="${TASKS_OPEN_DELIVERABLES}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${TASKS_WATCH_INFO}"]`)).toBeNull();
  });
});
