// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { UIPlace } from "../lib/extension-ui";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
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
const slotState = vi.hoisted(() => ({ places: [] as UIPlace[] }));
vi.mock("../lib/extension-slots", async (original) => ({
  ...(await original<typeof import("../lib/extension-slots")>()),
  useExtensionSlot: (placement: string) => slotState.places.filter((p) => p.placement === placement),
}));
import { t } from "../i18n";
import { startupMatcher } from "../i18n/startup-keys";
import startupNamespaces from "../i18n/startup-namespaces.json";
import { resetDirectionNames } from "../lib/direction-names";
import { resetDirectionTree } from "../lib/direction-tree";
import { setSidebarCollapsed } from "../lib/layout";
import {
  HIDDEN_NAV_PAGES_KEY,
  resetHiddenNavPages,
  resetSidebarRowDisplay,
  ROW_DISPLAY_KEY,
} from "../lib/sidebar-display";
import { resetSidebarPrefs, setPageShown } from "../lib/sidebar-pages";
import { refresh, reset } from "../lib/store";
import { href } from "../lib/router";
import type { Machine, Session } from "../lib/types";
import { Toasts } from "../ui/atoms";
import { Sidebar, SidebarRail, useNavPages } from "./shell/navigation/Sidebar";
import { SidebarNavVisibilityGroup } from "./settings/SidebarNavVisibility";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const machines: Machine[] = [
  { id: "hub", name: "Home Hub", online: true },
  { id: "remote-box", name: "Studio Box", online: true },
];

const mainChat: Session = {
  machine_id: "hub",
  execution_machine_id: "remote-box",
  session_id: "main-1",
  title: "Persona",
  cwd: "/persona",
  status: "idle",
  state: "idle",
  assistant: true,
  pending_interactions: 2,
  updated_at: "2026-12-09T10:00:00Z",
};

const pinnedDirection: Session = {
  machine_id: "hub",
  execution_machine_id: "remote-box",
  session_id: "lead-1",
  title: "Launch prep",
  cwd: "/persona",
  status: "idle",
  state: "idle",
  assistant: true,
  origin: "spawned",
  updated_at: "2026-12-09T11:00:00Z",
};

const recentChat: Session = {
  machine_id: "hub",
  execution_machine_id: "remote-box",
  session_id: "recent-1",
  title: "Weekly notes",
  cwd: "/persona",
  status: "idle",
  state: "idle",
  assistant: true,
  origin: "spawned",
  updated_at: "2026-12-09T12:00:00Z",
};

const extNavPages: UIPlace[] = [
  {
    extension: "demo-ext",
    extension_name: "Demo Extension",
    id: "dashboard",
    title: "Demo Board",
    icon: "star",
    placement: "nav_page",
  },
];

const answers: Record<string, unknown> = {
  "/api/v1/assistant": {
    machine_id: "hub",
    online: true,
    main: "main-1",
    leaders: ["lead-1"],
    conversations: [mainChat, pinnedDirection, recentChat],
  },
  "/api/v1/assistant/directions/tree": {
    directions: [
      {
        id: "lead-1",
        name: "Launch prep",
        running: false,
        counts: { doing: 1, needs_you: 1, user_check: 1 },
        tasks: [],
      },
    ],
  },
  "/api/v1/machines": { machines },
  "/api/v1/sessions": { sessions: [mainChat, pinnedDirection, recentChat] },
  "/api/v1/extensions/ui": { places: extNavPages },
  "/api/v1/todos": { todos: [] },
};

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

const openMenuVia = async (btn: HTMLButtonElement) => {
  act(() => btn.click());
  await act(() => vi.dynamicImportSettled());
  await flush();
};

const menuCheckbox = (text: string) =>
  [...document.body.querySelectorAll<HTMLButtonElement>('[role="menu"] [role="menuitemcheckbox"]')].find((el) =>
    el.textContent?.includes(text),
  );

const menuAction = (text: string) =>
  [...document.body.querySelectorAll<HTMLButtonElement>('[role="menu"] [role="menuitem"]')].find((el) =>
    el.textContent?.includes(text),
  );

const closeMenu = async () => {
  act(() => void window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  await flush();
};

beforeEach(() => {
  localStorage.clear();
  setSidebarCollapsed(false);
  reset();
  resetSidebarPrefs();
  resetSidebarRowDisplay();
  resetHiddenNavPages();
  resetDirectionTree();
  resetDirectionNames();
  slotState.places = [...extNavPages];
  vi.stubGlobal(
    "fetch",
    vi.fn((input: string) => {
      const url = new URL(input, "http://hub.example.com");
      const body = answers[url.pathname] ?? {};
      return Promise.resolve(new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } }));
    }),
  );
  history.replaceState(null, "", "/");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetSidebarPrefs();
  resetSidebarRowDisplay();
  resetHiddenNavPages();
  resetDirectionTree();
  resetDirectionNames();
  slotState.places = [];
  vi.unstubAllGlobals();
});

async function mountSidebar(extra?: React.ReactNode) {
  await act(() => refresh());
  act(() => {
    root.render(
      <>
        <Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />
        {extra}
        <Toasts />
      </>,
    );
  });
  await flush();
}

describe("sidebar display options (#27527): the rows' button in the sidebar, the pages' checklist in Settings", () => {
  it("keeps sidebar-display menu copy out of startup catalogs", () => {
    const inStartup = startupMatcher(startupNamespaces);
    expect(inStartup("sidebar-display.row_header")).toBe(false);
    expect(inStartup("sidebar-display.nav_header")).toBe(false);
  });

  it("toggles row metadata independently, preserves row menus and critical waiting badges, persists across reloads, and resets with Undo", async () => {
    await mountSidebar();

    const mainRow = () => host.querySelector<HTMLAnchorElement>("[data-main-chat-row]")!;
    const leadRow = () => host.querySelector<HTMLAnchorElement>('a[href="/persona/lead-1"]')!;
    const recentRow = () => host.querySelector<HTMLAnchorElement>('a[href="/persona/recent-1"]')!;
    const trigger = () => host.querySelector<HTMLButtonElement>("[data-sidebar-row-display-btn]")!;

    // Default untouched state matches main: machine capsules, fork/origin icons, timestamps, and direction hints all visible
    expect(mainRow().querySelector("[data-execution-machine]")).not.toBeNull();
    expect(leadRow().querySelector("[data-execution-machine]")).not.toBeNull();
    expect(leadRow().querySelector('[data-origin-mark="spawned"]')).not.toBeNull();
    expect(leadRow().textContent).toContain(t("sidebar.leader_needs_you", { count: 1 }));
    expect(recentRow().querySelector("[data-execution-machine]")).not.toBeNull();
    expect(recentRow().querySelector('[data-origin-mark="spawned"]')).not.toBeNull();
    expect(recentRow().querySelector("time")).not.toBeNull();

    // Accessible outer trigger button
    expect(trigger().getAttribute("aria-haspopup")).toBe("menu");
    expect(trigger().getAttribute("aria-expanded")).toBe("false");
    expect(trigger().getAttribute("aria-label")).toBe(t("sidebar.conversation_menu"));
    const restingStyle = trigger().className;

    await openMenuVia(trigger());
    expect(trigger().getAttribute("aria-expanded")).toBe("true");
    act(() => menuCheckbox(t("sidebar-display.todo_tag"))!.click());
    await flush();
    expect(menuCheckbox(t("sidebar-display.todo_tag"))!.getAttribute("aria-checked")).toBe("false");
    expect(JSON.parse(localStorage.getItem(ROW_DISPLAY_KEY)!)).toEqual({ todoTag: false });

    // 1. Toggle Machine badge off independently
    const machineItem = menuCheckbox(t("sidebar-display.machine_badge"))!;
    expect(machineItem.getAttribute("aria-checked")).toBe("true");
    act(() => machineItem.click());
    await flush();
    expect(menuCheckbox(t("sidebar-display.machine_badge"))!.getAttribute("aria-checked")).toBe("false");
    expect(mainRow().querySelector("[data-execution-machine]")).toBeNull();
    expect(leadRow().querySelector("[data-execution-machine]")).toBeNull();
    expect(recentRow().querySelector("[data-execution-machine]")).toBeNull();
    // Other metadata stays visible
    expect(leadRow().querySelector('[data-origin-mark="spawned"]')).not.toBeNull();
    expect(recentRow().querySelector("time")).not.toBeNull();

    // 2. Toggle Fork / branch origin icon off independently
    act(() => menuCheckbox(t("sidebar-display.origin_mark"))!.click());
    await flush();
    expect(leadRow().querySelector('[data-origin-mark="spawned"]')).toBeNull();
    expect(recentRow().querySelector('[data-origin-mark="spawned"]')).toBeNull();
    expect(recentRow().querySelector("time")).not.toBeNull();

    // 3. Toggle Timestamp off independently
    act(() => menuCheckbox(t("sidebar-display.timestamp"))!.click());
    await flush();
    expect(recentRow().querySelector("time")).toBeNull();
    expect(leadRow().textContent).toContain(t("sidebar.leader_needs_you", { count: 1 }));

    // 4. Toggle Secondary status & counts off independently while keeping critical main waiting badge & row action menus
    act(() => menuCheckbox(t("sidebar-display.secondary_hints"))!.click());
    await flush();
    expect(leadRow().textContent).not.toContain(t("sidebar.leader_needs_you", { count: 1 }));
    expect(mainRow().getAttribute("data-main-waiting")).toBe("2");
    expect(leadRow().closest(".group\\/row")?.querySelector('button[aria-haspopup="menu"]')).not.toBeNull();

    await closeMenu();
    expect(trigger().className).toBe(restingStyle);
    expect(trigger().querySelector(".bg-accent")).toBeNull();

    // Persists across reload (unmount + fresh render with same localStorage)
    expect(localStorage.getItem(ROW_DISPLAY_KEY)).toBeTruthy();
    act(() => root.unmount());
    root = createRoot(host);
    await mountSidebar();
    expect(host.querySelector("[data-execution-machine]")).toBeNull();
    expect(host.querySelector('[data-origin-mark="spawned"]')).toBeNull();
    expect(host.querySelector<HTMLAnchorElement>('a[href="/persona/recent-1"]')?.querySelector("time")).toBeNull();

    // One-click Reset to defaults + Undo restores customized state
    await openMenuVia(trigger());
    const resetBtn = menuAction(t("sidebar-display.reset"))!;
    expect(resetBtn.disabled).toBe(false);
    act(() => resetBtn.click());
    await flush();
    expect(localStorage.getItem(ROW_DISPLAY_KEY)).toBeNull();
    expect(leadRow().querySelector("[data-execution-machine]")).not.toBeNull();
    expect(leadRow().querySelector('[data-origin-mark="spawned"]')).not.toBeNull();
    expect(recentRow().querySelector("time")).not.toBeNull();

    const undoBtn = [...document.body.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent?.trim() === t("sidebar-display.undo"),
    )!;
    expect(undoBtn).toBeDefined();
    act(() => undoBtn.click());
    await flush();
    expect(host.querySelector("[data-execution-machine]")).toBeNull();
    expect(host.querySelector('[data-origin-mark="spawned"]')).toBeNull();
  });

  it("draws the Persona chats menu button as a ⌄ and shows the heading's fold chevron only on hover or when folded (#32810)", async () => {
    await mountSidebar();
    const trigger = () => host.querySelector<HTMLButtonElement>("[data-sidebar-row-display-btn]")!;
    // a ⌄ on a filled square, so the heading's fold chevron stays hidden until the row is hovered
    expect(trigger().className).toContain("bg-field");
    const heading = trigger().closest(".group\\/sec")!.querySelector<HTMLButtonElement>("button[aria-expanded]")!;
    expect(heading.querySelector("svg")!.getAttribute("class")).toContain("opacity-0");
    // folded, the chevron is the only way to see the section opens again: always drawn
    act(() => heading.click());
    expect(heading.getAttribute("aria-expanded")).toBe("false");
    expect(heading.querySelector("svg")!.getAttribute("class")).not.toContain("opacity-0");
    act(() => heading.click());
    expect(heading.getAttribute("aria-expanded")).toBe("true");
    // the menu itself is unchanged: the row options under their header
    await openMenuVia(trigger());
    expect(document.body.querySelector('[role="menu"]')!.textContent).toContain(t("sidebar-display.row_header"));
    expect(menuCheckbox(t("sidebar-display.todo_tag"))).toBeDefined();
  });

  it("keeps the navigation display button out of the sidebar and the folded rail", async () => {
    await mountSidebar();
    // the page list and More still render; only the sliders button under them is gone
    expect(host.querySelector('[data-page-list] [data-page-group="more"]')).not.toBeNull();
    expect(host.querySelector("[data-sidebar-nav-display-btn]")).toBeNull();
    expect(host.querySelector("[data-sidebar-nav-display-bar]")).toBeNull();
    // the conversation rows' own display button beside Persona chats stays
    expect(host.querySelector("[data-sidebar-row-display-btn]")).not.toBeNull();

    act(() => root.unmount());
    root = createRoot(host);
    act(() => {
      root.render(<SidebarRail route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />);
    });
    await flush();
    expect(host.querySelector("[data-sidebar-nav-display-btn]")).toBeNull();
  });

  it("Settings › Appearance › Show in sidebar & More hides and restores built-in and extension pages in the sidebar at once, keeps Settings required and ⌘K intact, and resets with Undo", async () => {
    let latestNav: ReturnType<typeof useNavPages> | null = null;
    function NavProbe() {
      latestNav = useNavPages();
      return null;
    }

    await mountSidebar(
      <>
        <NavProbe />
        <SidebarNavVisibilityGroup />
      </>,
    );
    const group = () => host.querySelector<HTMLElement>('[data-settings-group="sidebar-visibility"]')!;
    const check = (k: string) => group().querySelector<HTMLButtonElement>(`[role="checkbox"][data-nav-visibility="${k}"]`)!;
    const resetButton = () =>
      [...group().querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("sidebar-display.reset"));
    const moreFold = () => host.querySelector<HTMLElement>('[data-page-list] [data-page-group="more"]');
    const moreLinks = () =>
      [...host.querySelectorAll<HTMLAnchorElement>('[data-page-list] [data-page-group="more"] a')].map((a) =>
        a.getAttribute("href"),
      );
    const extKey = "p:demo-ext/dashboard";
    const extHref = href({ name: "extension", extension: "demo-ext", ui: "dashboard" });

    expect(group().querySelector("[data-group-title]")?.textContent).toBe(t("sidebar-display.nav_header"));
    // every page has its check, on by default, and nothing to reset yet
    expect(check("review-center").getAttribute("aria-checked")).toBe("true");
    expect(check(extKey).getAttribute("aria-checked")).toBe("true");
    expect(check(extKey).textContent).toContain("Demo Board");
    expect(resetButton()).toBeUndefined();

    // the extensions' pages come under their own heading, after the built-in ones
    const heading = [...group().querySelectorAll("h3")].find((h) => h.textContent === t("sidebar-display.extensions_group"))!;
    expect(heading).toBeDefined();
    expect(heading.compareDocumentPosition(check(extKey)) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(heading.compareDocumentPosition(check("review-center")) & Node.DOCUMENT_POSITION_PRECEDING).toBeTruthy();

    // Settings is required: checked, disabled, says so, and a click changes nothing
    expect(check("settings").getAttribute("aria-checked")).toBe("true");
    expect(check("settings").disabled).toBe(true);
    expect(check("settings").textContent).toContain(t("sidebar-display.required"));
    act(() => check("settings").click());
    await flush();
    expect(check("settings").getAttribute("aria-checked")).toBe("true");
    expect(localStorage.getItem(HIDDEN_NAV_PAGES_KEY)).toBeNull();

    // External Reviews and the extension's page are under More by default
    act(() => moreFold()!.querySelector<HTMLButtonElement>(":scope > button[aria-expanded]")!.click());
    await flush();
    expect(moreLinks()).toContain("/review-center");
    expect(moreLinks()).toContain(extHref);

    // unchecking them in Settings takes them out of the sidebar at once
    act(() => check("review-center").click());
    act(() => check(extKey).click());
    await flush();
    expect(check("review-center").getAttribute("aria-checked")).toBe("false");
    expect(check(extKey).getAttribute("aria-checked")).toBe("false");
    expect(moreLinks()).not.toContain("/review-center");
    expect(moreLinks()).not.toContain(extHref);
    // ⌘K Quick Search and direct routes still have them
    expect(latestNav!.all.some((p) => p.k === "review-center")).toBe(true);
    expect(latestNav!.all.some((p) => p.k === extKey)).toBe(true);
    // the same browser storage as before the move
    expect(localStorage.getItem(HIDDEN_NAV_PAGES_KEY)).toContain("review-center");
    expect(localStorage.getItem(HIDDEN_NAV_PAGES_KEY)).toContain(extKey);
    expect(resetButton()).toBeDefined();

    // with Settings moved to the list and the rest of More hidden, More goes away
    act(() => setPageShown("settings", true));
    await flush();
    for (const k of ["routines", "kb", "machines"]) act(() => check(k).click());
    await flush();
    expect(moreFold()).toBeNull();

    // checking one again brings More back
    act(() => check("review-center").click());
    await flush();
    expect(moreFold()).not.toBeNull();

    // Reset to defaults shows every page again, and Undo hides them again
    act(() => resetButton()!.click());
    await flush();
    expect(localStorage.getItem(HIDDEN_NAV_PAGES_KEY)).toBeNull();
    expect(check(extKey).getAttribute("aria-checked")).toBe("true");
    expect(resetButton()).toBeUndefined();
    if (!moreLinks().length) act(() => moreFold()!.querySelector<HTMLButtonElement>(":scope > button[aria-expanded]")!.click());
    await flush();
    expect(moreLinks()).toContain(extHref);
    const undoBtn = [...document.body.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent?.trim() === t("sidebar-display.undo"),
    )!;
    expect(undoBtn).toBeDefined();
    act(() => undoBtn.click());
    await flush();
    expect(check(extKey).getAttribute("aria-checked")).toBe("false");
    expect(check("machines").getAttribute("aria-checked")).toBe("false");
    expect(moreLinks()).not.toContain(extHref);
  });
});
