// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const screen = vi.hoisted(() => ({ narrow: false }));
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({
    get matches() { return query === "(max-width: 1023px)" && screen.narrow; },
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

import { t } from "../i18n";
import { resetDirectionNames } from "../lib/direction-names";
import { resetDirectionTree, type DirectionTree } from "../lib/direction-tree";
import { resetSidebarRowDisplay } from "../lib/sidebar-display";
import {
  DIRECTIONS_MAX_VISIBLE_KEY,
  getDirectionsMaxVisible,
  resetDirectionsMaxVisible,
  setDirectionsMaxVisible,
} from "../lib/sidebar-directions";
import { refresh, reset } from "../lib/store";
import type { Session } from "../lib/types";
import { Toasts } from "../ui/atoms";
import { Sidebar } from "./shell/navigation/Sidebar";
import { SidebarDirectionsSection } from "./SidebarDirections";
import { DirectionsCountRow } from "./settings/LookSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const conversation = (session_id: string, title: string, extra: Partial<Session> = {}): Session => ({
  machine_id: "hub",
  session_id,
  title,
  cwd: "/persona",
  status: "idle",
  state: "idle",
  assistant: true,
  origin: "user",
  updated_at: "2026-12-10T09:00:00Z",
  ...extra,
});

const DIR_IDS = ["dir-1", "dir-2", "dir-3", "dir-4", "dir-5", "dir-6"] as const;

function makeDataTransfer() {
  const data = new Map<string, string>();
  return {
    effectAllowed: "all",
    dropEffect: "none",
    setData: (type: string, val: string) => { data.set(type, val); },
    getData: (type: string) => data.get(type) ?? "",
    types: [] as string[],
  };
}

function dragEvent(type: string, opts: { clientY?: number; dataTransfer?: ReturnType<typeof makeDataTransfer> } = {}) {
  const ev = new Event(type, { bubbles: true, cancelable: true }) as DragEvent;
  Object.defineProperty(ev, "clientY", { value: opts.clientY ?? 0 });
  Object.defineProperty(ev, "dataTransfer", { value: opts.dataTransfer ?? makeDataTransfer() });
  return ev;
}

function mockBox(el: HTMLElement, top: number, height: number) {
  vi.spyOn(el, "getBoundingClientRect").mockReturnValue({
    top,
    bottom: top + height,
    height,
    left: 0,
    right: 220,
    width: 220,
    x: 0,
    y: top,
    toJSON: () => ({}),
  });
}

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  localStorage.clear();
  screen.narrow = false;
  resetDirectionsMaxVisible();
  resetSidebarRowDisplay();
  history.replaceState(null, "", "/overview");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetDirectionNames();
  resetDirectionTree();
  resetDirectionsMaxVisible();
  resetSidebarRowDisplay();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("SidebarDirectionsSection folding and configurable max visible count", () => {
  const entries = [
    { id: "dir-1", conversation: conversation("dir-1", "Alpha") },
    { id: "dir-2", conversation: conversation("dir-2", "Beta") },
    { id: "dir-3", conversation: conversation("dir-3", "Gamma") },
    { id: "dir-4", conversation: conversation("dir-4", "Delta") },
    { id: "dir-5", conversation: conversation("dir-5", "Epsilon", { state: "unread", status: "done" }) },
    { id: "dir-6", conversation: conversation("dir-6", "Zeta") },
  ];

  const tree: DirectionTree = {
    directions: [
      { id: "dir-1", name: "Alpha", counts: { working: 1, needs_you: 0, stuck: 0, review: 0 }, running: true, tasks: [] },
      { id: "dir-2", name: "Beta", counts: { working: 0, needs_you: 0, stuck: 0, review: 0 }, running: false, tasks: [] },
      { id: "dir-3", name: "Gamma", counts: { working: 0, needs_you: 0, stuck: 0, review: 0 }, running: false, tasks: [] },
      { id: "dir-4", name: "Delta", counts: { working: 1, needs_you: 2, stuck: 0, review: 0 }, running: true, tasks: [] },
      { id: "dir-5", name: "Epsilon", counts: { working: 0, needs_you: 0, stuck: 0, review: 0 }, running: false, tasks: [] },
      { id: "dir-6", name: "Zeta", counts: { working: 1, needs_you: 0, stuck: 0, review: 0 }, running: true, tasks: [] },
    ],
  };

  function renderSection(opts: {
    activeId?: string;
    maxVisible?: number;
    onReorder?: (order: string[]) => void;
  } = {}) {
    act(() => {
      root.render(
        <SidebarDirectionsSection
          directions={entries}
          nameOf={(d) => d.conversation?.title ?? d.id}
          renderRow={(d) => (leading) => (
            <div className="flex items-center">
              {leading}
              <a href={`/persona/${d.id}`} draggable={false} onClick={(e) => e.preventDefault()}>
                {d.conversation?.title}
              </a>
            </div>
          )}
          reg={() => () => {}}
          hover={() => {}}
          go={() => (e) => e.preventDefault()}
          directionTree={tree}
          agentSessions={[]}
          activeId={opts.activeId}
          maxVisible={opts.maxVisible}
          onReorder={opts.onReorder}
        />,
      );
    });
  }

  const sectionToggle = () =>
    host.querySelector<HTMLButtonElement>('[data-directions-section] [role="heading"] button')!;
  const overflowToggle = () =>
    host.querySelector<HTMLButtonElement>("[data-directions-overflow-toggle]");
  const visibleDirectionIds = () =>
    [...host.querySelectorAll<HTMLElement>("[data-direction]")].map((el) => el.dataset.direction);
  const rowsContainer = () =>
    host.querySelector<HTMLElement>("[data-directions-section] [data-conv-rows]")!;

  it("renders expanded with all directions and no overflow row by default (maxVisible = 0)", () => {
    renderSection();
    expect(sectionToggle().getAttribute("aria-expanded")).toBe("true");
    expect(rowsContainer().hasAttribute("inert")).toBe(false);
    expect(visibleDirectionIds()).toEqual([...DIR_IDS]);
    expect(overflowToggle()).toBeNull();
    expect(host.querySelector('[data-directions-section] [data-conv-heading] [data-testid="state-tally"]')).toBeNull();
    expect(localStorage.getItem("fold:directions")).toBeNull();
  });

  it("collapses and expands the whole section, persists fold state, sets inert, and shows compact status tally when folded", () => {
    renderSection();
    act(() => { sectionToggle().click(); });
    expect(sectionToggle().getAttribute("aria-expanded")).toBe("false");
    expect(rowsContainer().hasAttribute("inert")).toBe(true);
    expect(localStorage.getItem("fold:directions")).toBe("1");

    // Header tally summarizes dir-4 (needs_you), dir-1 + dir-6 (working), dir-5 (unread).
    const headerTally = host.querySelector<HTMLElement>('[data-directions-section] [data-conv-heading] [data-testid="state-tally"]')!;
    expect(headerTally).not.toBeNull();
    expect(headerTally.querySelector('[data-state="needs_you"]')?.textContent).toBe("1");
    expect(headerTally.querySelector('[data-state="working"]')?.textContent).toBe("2");
    expect(headerTally.querySelector('[data-state="unread"]')?.textContent).toBe("1");

    // Remount preserves persisted collapsed state without mounting folded rows.
    act(() => root.unmount());
    root = createRoot(host);
    renderSection();
    expect(sectionToggle().getAttribute("aria-expanded")).toBe("false");
    expect(rowsContainer()).toBeNull();
    expect(visibleDirectionIds()).toEqual([]);
    expect(host.querySelector('[data-directions-section] [data-conv-heading] [data-testid="state-tally"]')).not.toBeNull();

    // Expanding mounts rows without inert, hides header tally, and stores expanded choice.
    act(() => { sectionToggle().click(); });
    expect(sectionToggle().getAttribute("aria-expanded")).toBe("true");
    expect(rowsContainer().hasAttribute("inert")).toBe(false);
    expect(visibleDirectionIds()).toEqual([...DIR_IDS]);
    expect(localStorage.getItem("fold:directions")).toBe("0");
    expect(host.querySelector('[data-directions-section] [data-conv-heading] [data-testid="state-tally"]')).toBeNull();
  });

  it("temporarily unfolds a persisted collapsed section when navigating to a direction without overwriting saved fold", () => {
    localStorage.setItem("fold:directions", "1");
    renderSection();
    expect(sectionToggle().getAttribute("aria-expanded")).toBe("false");

    renderSection({ activeId: "dir-2" });
    expect(sectionToggle().getAttribute("aria-expanded")).toBe("true");
    expect(rowsContainer().hasAttribute("inert")).toBe(false);
    expect(localStorage.getItem("fold:directions")).toBe("1");
  });

  it("folds overflow directions when maxVisible > 0, shows overflow status summary, toggles cleanly, and keeps active overflow reachable", () => {
    act(() => { setDirectionsMaxVisible(3); });
    renderSection();

    expect(visibleDirectionIds()).toEqual(["dir-1", "dir-2", "dir-3"]);
    const btn = overflowToggle()!;
    expect(btn).not.toBeNull();
    expect(btn.getAttribute("aria-expanded")).toBe("false");
    expect(btn.textContent).toContain(t("sidebar.show_more", { count: 3 }));

    // Overflow tally reflects hidden dir-4 (needs_you), dir-6 (working), dir-5 (unread).
    const tally = btn.querySelector<HTMLElement>('[data-testid="state-tally"]')!;
    expect(tally).not.toBeNull();
    expect(tally.querySelector('[data-state="needs_you"]')?.textContent).toBe("1");
    expect(tally.querySelector('[data-state="working"]')?.textContent).toBe("1");
    expect(tally.querySelector('[data-state="unread"]')?.textContent).toBe("1");

    // Expanding reveals all 6 directions and switches to Show less.
    act(() => { btn.click(); });
    expect(visibleDirectionIds()).toEqual([...DIR_IDS]);
    expect(overflowToggle()!.getAttribute("aria-expanded")).toBe("true");
    expect(overflowToggle()!.textContent).toContain(t("sidebar.show_less"));
    expect(overflowToggle()!.querySelector('[data-testid="state-tally"]')).toBeNull();

    // Collapsing returns to 3 directions.
    act(() => { overflowToggle()!.click(); });
    expect(visibleDirectionIds()).toEqual(["dir-1", "dir-2", "dir-3"]);

    // Active overflow direction (dir-5) stays surfaced while dir-4 and dir-6 remain folded.
    renderSection({ activeId: "dir-5" });
    expect(visibleDirectionIds()).toEqual(["dir-1", "dir-2", "dir-3", "dir-5"]);
    expect(overflowToggle()!.textContent).toContain(t("sidebar.show_more", { count: 2 }));
    const activeTally = overflowToggle()!.querySelector<HTMLElement>('[data-testid="state-tally"]')!;
    expect(activeTally.querySelector('[data-state="needs_you"]')?.textContent).toBe("1");
    expect(activeTally.querySelector('[data-state="working"]')?.textContent).toBe("1");
    expect(activeTally.querySelector('[data-state="unread"]')).toBeNull();
  });

  it("reacts live to cross-tab storage events changing maxVisible", () => {
    renderSection();
    expect(visibleDirectionIds()).toEqual([...DIR_IDS]);

    act(() => {
      localStorage.setItem(DIRECTIONS_MAX_VISIBLE_KEY, "2");
      window.dispatchEvent(new StorageEvent("storage", { key: DIRECTIONS_MAX_VISIBLE_KEY }));
    });
    expect(visibleDirectionIds()).toEqual(["dir-1", "dir-2"]);
    expect(overflowToggle()!.textContent).toContain(t("sidebar.show_more", { count: 4 }));

    act(() => {
      localStorage.removeItem(DIRECTIONS_MAX_VISIBLE_KEY);
      window.dispatchEvent(new StorageEvent("storage", { key: DIRECTIONS_MAX_VISIBLE_KEY }));
    });
    expect(visibleDirectionIds()).toEqual([...DIR_IDS]);
    expect(overflowToggle()).toBeNull();
  });

  it("preserves full direction order during drag-and-drop reorder while folded and after expanding overflow", () => {
    const onReorder = vi.fn();
    act(() => { setDirectionsMaxVisible(3); });
    renderSection({ onReorder });

    // Reorder within visible top 3: drag dir-1 after dir-3, keeping dir-4..dir-6 intact.
    const handle1 = host.querySelector<HTMLElement>('[data-direction-drag-handle="dir-1"]')!;
    const item3 = host.querySelector<HTMLElement>('[data-direction-drag-item="dir-3"]')!;
    mockBox(item3, 80, 40);
    const dt1 = makeDataTransfer();
    act(() => { handle1.dispatchEvent(dragEvent("dragstart", { dataTransfer: dt1 })); });
    act(() => { item3.dispatchEvent(dragEvent("dragover", { clientY: 112, dataTransfer: dt1 })); });
    act(() => { item3.dispatchEvent(dragEvent("drop", { clientY: 112, dataTransfer: dt1 })); });
    expect(onReorder).toHaveBeenLastCalledWith(["dir-2", "dir-3", "dir-1", "dir-4", "dir-5", "dir-6"]);

    // Expand overflow and drag dir-6 before dir-1.
    act(() => { overflowToggle()!.click(); });
    const handle6 = host.querySelector<HTMLElement>('[data-direction-drag-handle="dir-6"]')!;
    const item1 = host.querySelector<HTMLElement>('[data-direction-drag-item="dir-1"]')!;
    mockBox(item1, 0, 40);
    const dt2 = makeDataTransfer();
    act(() => { handle6.dispatchEvent(dragEvent("dragstart", { dataTransfer: dt2 })); });
    act(() => { item1.dispatchEvent(dragEvent("dragover", { clientY: 8, dataTransfer: dt2 })); });
    act(() => { item1.dispatchEvent(dragEvent("drop", { clientY: 8, dataTransfer: dt2 })); });
    expect(onReorder).toHaveBeenLastCalledWith(["dir-6", "dir-1", "dir-2", "dir-3", "dir-4", "dir-5"]);
  });
});

describe("Settings › Appearance DirectionsCountRow and Sidebar display menu integration", () => {
  it("updates Directions max visible from Appearance settings and resets cleanly to 0", () => {
    act(() => { root.render(<DirectionsCountRow />); });
    const row = host.querySelector<HTMLElement>('[data-settings-row="directions-max-visible"]')!;
    expect(row).not.toBeNull();
    const radios = () => [...row.querySelectorAll<HTMLButtonElement>('[role="radio"]')];
    const radioByText = (text: string) => radios().find((b) => b.textContent?.trim() === text)!;

    expect(radioByText(t("ui-look.directions_unlimited")).getAttribute("aria-checked")).toBe("true");
    expect(getDirectionsMaxVisible()).toBe(0);

    act(() => { radioByText("5").click(); });
    expect(getDirectionsMaxVisible()).toBe(5);
    expect(localStorage.getItem(DIRECTIONS_MAX_VISIBLE_KEY)).toBe("5");
    expect(radioByText("5").getAttribute("aria-checked")).toBe("true");

    act(() => { radioByText(t("ui-look.directions_unlimited")).click(); });
    expect(getDirectionsMaxVisible()).toBe(0);
    expect(localStorage.getItem(DIRECTIONS_MAX_VISIBLE_KEY)).toBeNull();
    expect(radioByText(t("ui-look.directions_unlimited")).getAttribute("aria-checked")).toBe("true");
  });

  it("changes Directions visible count from SidebarRowDisplayMenu and supports Reset with Undo", async () => {
    const convs = [
      conversation("main", "Persona"),
      ...DIR_IDS.map((id, i) => conversation(id, `Direction ${i + 1}`)),
    ];
    const tree: DirectionTree = {
      directions: [
        ...DIR_IDS.map((id, i) => ({
          id,
          name: `Direction ${i + 1}`,
          counts: { working: 0, needs_you: 0, stuck: 0, review: 0 },
          running: false,
          tasks: [],
        })),
      ],
    };
    vi.stubGlobal("fetch", vi.fn((url: string) => {
      const path = new URL(url, "http://x").pathname;
      const body = path === "/api/v1/assistant"
        ? { machine_id: "hub", main: "main", leaders: [...DIR_IDS], conversations: convs }
        : path === "/api/v1/assistant/directions/tree" ? tree
        : path === "/api/v1/machines" ? { machines: [{ id: "hub", name: "Hub", online: true }] } : {};
      return Promise.resolve(new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } }));
    }));

    await act(() => refresh());
    act(() => {
      root.render(
        <>
          <Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />
          <Toasts />
        </>,
      );
    });
    await flush();

    // Initially all 6 directions render with no overflow toggle.
    expect(host.querySelectorAll("[data-direction]")).toHaveLength(6);
    expect(host.querySelector("[data-directions-overflow-toggle]")).toBeNull();

    // Open display menu, drill into Directions visible submenu, choose 3.
    const trigger = host.querySelector<HTMLButtonElement>("[data-sidebar-row-display-btn]")!;
    act(() => { trigger.click(); });
    await act(() => vi.dynamicImportSettled());
    await flush();

    const dirMenuItem = [...document.body.querySelectorAll<HTMLButtonElement>('[role="menu"] [role="menuitem"]')]
      .find((b) => b.textContent?.includes(t("sidebar-display.directions_max_visible")))!;
    expect(dirMenuItem).toBeDefined();
    act(() => { dirMenuItem.click(); });
    await flush();

    const choice3 = [...document.body.querySelectorAll<HTMLButtonElement>('[role="menu"] [role="menuitemradio"]')]
      .find((b) => b.textContent?.trim() === "3")!;
    expect(choice3).toBeDefined();
    act(() => { choice3.click(); });
    await flush();

    expect(getDirectionsMaxVisible()).toBe(3);
    expect(host.querySelectorAll("[data-direction]")).toHaveLength(3);
    expect(host.querySelector("[data-directions-overflow-toggle]")?.textContent).toContain(t("sidebar.show_more", { count: 3 }));

    // Reopen display menu and Reset to defaults -> restores 0 (all 6 visible), Undo brings 3 back.
    act(() => { trigger.click(); });
    await flush();
    const resetBtn = [...document.body.querySelectorAll<HTMLButtonElement>('[role="menu"] [role="menuitem"]')]
      .find((b) => b.textContent?.includes(t("sidebar-display.reset")))!;
    expect(resetBtn.disabled).toBe(false);
    act(() => { resetBtn.click(); });
    await flush();

    expect(getDirectionsMaxVisible()).toBe(0);
    expect(localStorage.getItem(DIRECTIONS_MAX_VISIBLE_KEY)).toBeNull();
    expect(host.querySelectorAll("[data-direction]")).toHaveLength(6);

    const undoBtn = [...document.body.querySelectorAll<HTMLButtonElement>("button")]
      .find((b) => b.textContent?.trim() === t("sidebar-display.undo"))!;
    expect(undoBtn).toBeDefined();
    act(() => { undoBtn.click(); });
    await flush();
    expect(getDirectionsMaxVisible()).toBe(3);
    expect(host.querySelectorAll("[data-direction]")).toHaveLength(3);
  });
});
