// @vitest-environment jsdom
// Exercise the real store and sidebar: a telemetry push must skip tree construction, while the fields the sidebar
// draws and each memoized component's own subscriptions still reach the screen.
import { openAgentMore } from "../test/agent-menu";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { openFirstScreenGateForRoute } from "../lib/first-screen-gate";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
const renders = vi.hoisted(() => new Map<string, number>());
vi.mock("../i18n", async (load) => {
  const real = await load<typeof import("../i18n")>();
  return { ...real, t: (...args: Parameters<typeof real.t>) => {
    // These labels are read once in the bodies of the Agents block (its ⋯'s grouping heading), filter bar and
    // account row.
    renders.set(args[0], (renders.get(args[0]) ?? 0) + 1);
    return real.t(...args);
  } };
});
vi.mock("../lib/todo-tree", async (load) => {
  const real = await load<typeof import("../lib/todo-tree")>();
  return { ...real, buildTodoTree: vi.fn(real.buildTodoTree) };
});
vi.mock("../lib/todos", async (load) => {
  const real = await load<typeof import("../lib/todos")>();
  return { ...real, buildTodoAgentGroups: vi.fn(real.buildTodoAgentGroups) };
});
vi.mock("./LinkTodoDialog", async (load) => {
  const real = await load<typeof import("./LinkTodoDialog")>();
  return { ...real, LinkTodoDialog: (props: Parameters<typeof real.LinkTodoDialog>[0]) => {
    renders.set("link", (renders.get("link") ?? 0) + 1);
    return <real.LinkTodoDialog {...props} />;
  } };
});
vi.mock("./AgentMenus", async (load) => {
  const real = await load<typeof import("./AgentMenus")>();
  return { ...real, MarkSeenDialog: (props: Parameters<typeof real.MarkSeenDialog>[0]) => {
    renders.set("seen", (renders.get("seen") ?? 0) + 1);
    return <real.MarkSeenDialog {...props} />;
  } };
});
vi.mock("../lib/usage-windows", async (load) => {
  const real = await load<typeof import("../lib/usage-windows")>();
  return { ...real, useUsageWindows: () => {
    renders.set("usage", (renders.get("usage") ?? 0) + 1);
    return real.useUsageWindows();
  } };
});
import { t } from "../i18n";
import { connect, flushPushes, getState, refresh, reset } from "../lib/store";
import { buildTodoTree } from "../lib/todo-tree";
import { buildTodoAgentGroups, type Todo } from "../lib/todos";
import type { Machine, Session } from "../lib/types";
import type { UsageAccount } from "../lib/usage-windows";
import { Sidebar } from "./shell/navigation/Sidebar";
import { SidebarRowHoverHost } from "./SidebarRowHover";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const at = "2026-11-10T10:00:00Z";
const TODOS_ETAG = 'W/"todos-1"';
const machines: Machine[] = [
  { id: "laptop", name: "Laptop", online: true, last_seen: at, hub_id: "home", hub_name: "Home" },
  { id: "desktop", name: "Desktop", online: true, last_seen: at, hub_id: "office", hub_name: "Office" },
];
const agent: Session = { machine_id: "laptop", session_id: "build", title: "Build app", cwd: "/code/weather", status: "working", state: "working", updated_at: at };
const todo: Todo = { id: "release", title: "Release app", created_at: at, updated_at: at, agents: [{ machine_id: "laptop", session_id: "build", linked_at: at }] };
const account = (used: number): UsageAccount => ({ id: "plan", provider: "codex", name: "Plan", sampled_at: at, windows: [{ label: "5h", window_minutes: 300, used_percent: used }] });
let usage: UsageAccount[];

class FakeSocket {
  static OPEN = 1;
  static last: FakeSocket;
  readyState = 0;
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onclose: ((ev: { code: number }) => void) | null = null;
  constructor() { FakeSocket.last = this; }
  send() {}
  close() { this.readyState = 3; }
}
let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  await act(async () => { await vi.dynamicImportSettled(); }); // NodeMenu comes in a chunk of its own
  for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
};
const push = async (message: Record<string, unknown>) => {
  act(() => FakeSocket.last.onmessage?.({ data: JSON.stringify(message) }));
  act(() => flushPushes());
  await flush();
};
const clearCounts = () => {
  renders.clear();
  vi.mocked(buildTodoTree).mockClear();
  vi.mocked(buildTodoAgentGroups).mockClear();
};
// sidebar.grouping_header is the ⋯'s since #22669 (no grouping bar of its own): the Agents block reads it each time it
// draws, so it stays 0 only while the whole block skips a push. A changed row redraws the block: barReads leaves it out.
const shellReads = () => ["sidebar.grouping_header", "sidebar.quick_filters", "sidebar.theme_system", "link", "seen", "usage"].map((key) => [key, renders.get(key) ?? 0]);
const barReads = () => shellReads().filter(([key]) => key !== "sidebar.grouping_header");
// The probes the first sidebar paint itself must read. The appearance labels (sidebar.theme_system) moved into the
// assistant switcher's click-loaded menu chunk in #19094, so that key is exercised through openSwitcherMenu().
const paintReads = () => ["sidebar.grouping_header", "sidebar.quick_filters", "seen", "usage"].map((key) => [key, renders.get(key) ?? 0]);
const row = () => host.querySelector<HTMLAnchorElement>('a[href="/s/laptop/build"]');
const filterBar = () => host.querySelector('[role="radiogroup"][aria-label="' + t("sidebar.quick_filters") + '"]')!;
const switcherHead = () => host.querySelector<HTMLButtonElement>("[data-assistant-switcher]")!;
// Open the sidebar head's assistant menu the way a click does and wait for its lazy chunk (#19094): the appearance
// rows then read sidebar.theme_system / theme_light / theme_dark through the counting i18n probe.
const openSwitcherMenu = async () => {
  const head = switcherHead();
  await act(async () => {
    head.focus(); // HTMLElement.click() does not focus in jsdom; a real pointer click does.
    head.click();
    await import("./AssistantSwitcherMenu"); // wait for the same chunk the click requested
  });
  await flush();
  return document.querySelector<HTMLElement>('[role="menu"]');
};

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date(at));
  localStorage.clear();
  reset();
  usage = [account(85)];
  vi.spyOn(document, "visibilityState", "get").mockReturnValue("visible");
  vi.stubGlobal("WebSocket", FakeSocket);
  vi.stubGlobal("fetch", vi.fn((url: string, init?: RequestInit) => {
    const path = new URL(url, "http://hub.example.com").pathname;
    // Like the hub, the to-do list carries a validator and an unchanged list answers its re-read with 304: the store
    // re-reads it each time the tab comes back (#24205), and an unchanged answer must leave the rows as they are.
    const todos = path === "/api/v1/todos";
    if (todos && new Headers(init?.headers).get("If-None-Match") === TODOS_ETAG) {
      return Promise.resolve(new Response(null, { status: 304, headers: { ETag: TODOS_ETAG } }));
    }
    const answers: Record<string, unknown> = {
      "/api/v1/sessions": { sessions: [agent] },
      "/api/v1/machines": { machines },
      "/api/v1/todos": { todos: [todo] },
      "/api/v1/usage/windows": { accounts: usage },
    };
    const headers: Record<string, string> = { "Content-Type": "application/json", ...(todos && { ETag: TODOS_ETAG }) };
    return Promise.resolve(new Response(JSON.stringify(answers[path] ?? {}), { headers }));
  }));
  history.replaceState(null, "", "/overview");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  clearCounts();
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  vi.clearAllTimers();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function mount() {
  openFirstScreenGateForRoute({ name: "home" });
  await act(() => refresh());
  act(() => connect());
  act(() => { FakeSocket.last.readyState = 1; FakeSocket.last.onopen?.(); });
  await push({ type: "hello", server_version: "v1", event_stream: "stream", event_seq: 1, resumed: true, features: ["sessions_delta"] });
  act(() => root.render(<>
    <Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />
    <SidebarRowHoverHost />
  </>));
  await flush();
  // Drain mount effects and collapse transitions, then keep the clock fixed across the measured pushes.
  await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
  await flush();
  expect(host.textContent).toContain("Build app");
  // the attention-only strip reads what is left (#14690): 85% used is 15% remaining
  expect(host.querySelector('[role="progressbar"]')?.getAttribute("aria-valuenow")).toBe("15");
  expect(buildTodoTree).toHaveBeenCalled();
  expect(buildTodoAgentGroups).toHaveBeenCalled();
  // The first paint reads the Agents block's ⋯ items, filter bar, mark-seen dialog host and usage meter. The link
  // dialog stays closed (its chunk loads only on intent), and the assistant switcher's appearance labels moved into its
  // click-loaded menu chunk in #19094 (covered by the switcher-menu test below).
  for (const [, count] of paintReads()) {
    expect(count).toBeGreaterThan(0);
  }
  expect(renders.get("link") ?? 0).toBe(0); // closed dialog code now loads only on intent
  expect(renders.get("sidebar.theme_system") ?? 0).toBe(0); // read only once the switcher menu opens
  clearCounts();
}

describe("the sidebar shell across store pushes", () => {
  it("skips tree construction and unchanged shell components for load and memory pushes", async () => {
    await mount();
    const before = host.textContent;
    for (let i = 1; i <= 3; i++) {
      await push({ type: "machines", machines: machines.map((m) => ({ ...m, load: [i, i, i], memory: { used: i * 1024, total: 8192 }, last_seen: new Date(Date.parse(at) + i).toISOString() })) });
    }
    expect(buildTodoTree).not.toHaveBeenCalled();
    expect(buildTodoAgentGroups).not.toHaveBeenCalled();
    expect(shellReads()).toEqual(shellReads().map(([key]) => [key, 0]));
    expect(host.textContent).toBe(before);
    // Prove the socket notifications were delivered, not merely queued behind a frozen timer.
    expect(getState().machines[0].last_seen).toBe(new Date(Date.parse(at) + 3).toISOString());
  });

  it("updates the changed agent but skips the bars, meters and closed dialogs when counts stay equal", async () => {
    await mount();
    for (let i = 1; i <= 3; i++) {
      await push({ type: "sessions", machine_id: "laptop", sessions: [{ ...agent, title: `Build app ${i}` }] });
    }
    expect(buildTodoTree).toHaveBeenCalledTimes(3);
    expect(buildTodoAgentGroups).toHaveBeenCalledTimes(3);
    expect(host.textContent).toContain("Build app 3");
    expect(barReads()).toEqual(barReads().map(([key]) => [key, 0]));
    // A change to the counted state must still update the quick filter.
    await push({ type: "sessions", machine_id: "laptop", sessions: [{ ...agent, state: "needs_you", status: "needs_you" }] });
    expect([...filterBar().querySelectorAll("button")].some((b) => b.title === t("lib-state-labels.needs_you"))).toBe(true);
    expect(renders.get("sidebar.quick_filters")).toBeGreaterThan(0);
    expect(filterBar().textContent).toContain("1");
  });

  it("chooses the latest matching sessions after the filter bar skipped a push", async () => {
    await mount();
    const replacement = { ...agent, session_id: "replacement", title: "Build replacement" };
    await push({ type: "sessions", machine_id: "laptop", sessions: [replacement] });
    expect(renders.get("sidebar.quick_filters") ?? 0).toBe(0);
    // a quick filter names itself in its title until chosen (its text is a mark and a count)
    const working = [...filterBar().querySelectorAll<HTMLButtonElement>("button")].find((b) => b.title === t("lib-state-labels.working"))!;
    act(() => working.click());
    await flush();
    expect(localStorage.getItem("persona.agentFilter")).toBe("working");
    await push({ type: "sessions", machine_id: "laptop", sessions: [{ ...replacement, state: "idle", status: "idle" }] });
    // A selected filter keeps its original matches after their state changes; the stable handler must have
    // captured replacement, not the old build session from the last time the bar rendered.
    expect(host.querySelector('a[href="/s/laptop/replacement"]')?.textContent).toContain("Build replacement");
    expect(row()).toBeNull();
  });

  it("opens and closes the memoized link dialog for the current row", async () => {
    await mount();
    const openLink = async () => {
      await act(async () => {
        row()!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 10, clientY: 10 }));
        await import("./AgentRowMenu");
      });
      await flush();
      openAgentMore();
      const link = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((b) => b.textContent?.includes(t("agentmenus.link_to_todo")))!;
      expect(link).toBeTruthy();
      await act(async () => {
        link.click();
        await import("./LinkTodoDialog"); // wait for the same chunk the click requested
      });
      await flush();
      expect(renders.get("link")).toBeGreaterThan(0);
      return document.querySelector('[role="dialog"][aria-modal="true"]');
    };
    expect((await openLink())?.textContent).toContain("Build app");
    act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })));
    await flush();
    expect(document.querySelector('[role="dialog"][aria-modal="true"]')).toBeNull();
    await push({ type: "sessions", machine_id: "laptop", sessions: [{ ...agent, title: "Build changed" }] });
    expect((await openLink())?.textContent).toContain("Build changed");
  });

  it("opens, cancels and completes mark seen through its stable callbacks", async () => {
    await mount();
    await push({ type: "sessions", machine_id: "laptop", sessions: [{ ...agent, state: "unread", status: "idle" }] });
    const unread = [...filterBar().querySelectorAll<HTMLButtonElement>("button")].find((b) => b.title === t("lib-state-labels.unread"))!;
    act(() => unread.click());
    await flush();
    const openSeen = async () => {
      const button = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes(t("lib-state-labels.mark_all_seen")))!;
      act(() => button.click());
      await flush();
      return document.querySelector('[role="dialog"][aria-modal="true"]')!;
    };
    const first = await openSeen();
    expect(first).toBeTruthy();
    const cancel = [...first.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("common.cancel"))!;
    act(() => cancel.click());
    await flush();
    expect(document.querySelector('[role="dialog"][aria-modal="true"]')).toBeNull();
    expect(getState().sessions.laptop[0].state).toBe("unread");
    const second = await openSeen();
    const done = [...second.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("lib-state-labels.mark_all_seen_count", { count: 1 }))!;
    act(() => done.click());
    await flush();
    expect(document.querySelector('[role="dialog"][aria-modal="true"]')).toBeNull();
    expect(getState().sessions.laptop[0].state).toBe("idle");
    expect(row()).toBeNull(); // completion clears the filter's kept matches too
  });

  it("updates computer and hub names in the card and rebuilds when a computer goes offline", async () => {
    await mount();
    const link = row()!;
    vi.spyOn(window, "matchMedia").mockReturnValue({ matches: true, addEventListener() {} } as unknown as MediaQueryList);
    vi.spyOn(link, "getBoundingClientRect").mockReturnValue({ top: 100, height: 32 } as DOMRect);
    const card = () => document.querySelector("[data-sidebar-row-hover-card]");
    expect(link.textContent).not.toContain("Home · Laptop");
    act(() => link.dispatchEvent(new PointerEvent("pointerover", { pointerType: "mouse", bubbles: true })));
    await act(async () => { vi.advanceTimersByTime(250); });
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(card()?.textContent).toContain("Home · Laptop");
    await push({ type: "machines", machines: machines.map((m) => m.id === "laptop" ? { ...m, name: "Notebook", hub_name: "Studio" } : m) });
    expect(card()?.textContent).toContain("Studio · Notebook");
    expect(card()?.textContent).not.toContain("Home · Laptop");
    expect(buildTodoTree).toHaveBeenCalled();
    act(() => link.dispatchEvent(new PointerEvent("pointerout", { pointerType: "mouse", bubbles: true, relatedTarget: document.body })));
    expect(card()).toBeNull();
    clearCounts();
    await push({ type: "machines", machines: getState().machines.map((m) => m.id === "laptop" ? { ...m, online: false } : m) });
    expect(buildTodoTree).toHaveBeenCalled();
    expect(buildTodoAgentGroups).toHaveBeenCalled();
    // The head's connection line (the eager SwitcherRow, not the click-loaded appearance menu) re-reads the online
    // count when the machine totals change.
    expect(renders.get("sidebar.computers_online")).toBeGreaterThan(0);
    expect(host.textContent).toContain(t("sidebar.computers_online", { online: 1, total: 2, count: 2 }));
    // the agent moves into the folded Recent section, which mounts no rows: it is there once Recent opens
    const recent = () => host.querySelector<HTMLButtonElement>('[data-tree-branch="recent"] button[aria-expanded]');
    expect(row()).toBeNull();
    expect(recent()?.getAttribute("aria-expanded")).toBe("false");
    act(() => recent()!.click());
    await flush();
    expect(row()?.closest('[data-tree-branch="recent"]')).toBeTruthy();
    await push({ type: "machines", machines });
    expect(getState().machines[0].name).toBe("Laptop");
    expect(host.textContent).toContain(t("sidebar.computers_online", { online: 2, total: 2, count: 2 }));
  });

  it("keeps the usage meter's own refresh live behind its memo boundary", async () => {
    await mount();
    usage = [account(90)];
    act(() => document.dispatchEvent(new Event("visibilitychange")));
    await flush();
    expect(renders.get("usage")).toBeGreaterThan(0);
    expect(host.querySelector('[role="progressbar"]')?.getAttribute("aria-valuenow")).toBe("10"); // 90% used, 10% left
    expect(buildTodoTree).not.toHaveBeenCalled();
  });

  it("reads the appearance labels through the assistant switcher's lazy menu boundary", async () => {
    await mount();
    // #19094 moved the roster/appearance/hub rows into AssistantSwitcherMenu, loaded on the head's first click;
    // the first paint must not read sidebar.theme_system, and opening the menu must read all three theme labels.
    expect(renders.get("sidebar.theme_system") ?? 0).toBe(0);
    const menu = await openSwitcherMenu();
    expect(menu).toBeTruthy();
    expect(menu?.textContent).toContain(t("sidebar.theme_system"));
    expect(menu?.textContent).toContain(t("sidebar.theme_light"));
    expect(menu?.textContent).toContain(t("sidebar.theme_dark"));
    expect(renders.get("sidebar.theme_system")).toBeGreaterThan(0);
    expect(renders.get("sidebar.theme_light")).toBeGreaterThan(0);
    expect(renders.get("sidebar.theme_dark")).toBeGreaterThan(0);
    // Closing the menu and pushing an unchanged shell must not re-run the lazy menu's reads (it stays unmounted).
    act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    await flush();
    expect(document.querySelector('[role="menu"]')).toBeNull();
    const themeReadsAfterClose = renders.get("sidebar.theme_system") ?? 0;
    await push({ type: "machines", machines: machines.map((m) => ({ ...m, load: [1, 1, 1] })) });
    expect(renders.get("sidebar.theme_system") ?? 0).toBe(themeReadsAfterClose);
  });
});
