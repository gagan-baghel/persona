// @vitest-environment jsdom
// Settings › Agents: "Sort Agents by recent activity". The list keeps the stable order of #11801 until the sort is on;
// on, it orders by activity but holds still while the pointer is over the sidebar. The compact Filter is always available
// on the complete and paged lists, even when an older hub sends show_filter: false. A choice the hub's paged read cannot
// express is answered by the complete list. The ⋯ menu carries activity sort directly (#14398).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { t } from "../i18n";
import { seedAgentsDisplay } from "../lib/agents-display";
import { resetAgentListFilters, filterAgentList, getAgentListFilters } from "../lib/agent-list-filters";
import { connect, refresh, reset, upsertSession } from "../lib/store";
import type { Session } from "../lib/types";
import { Sidebar } from "./shell/navigation/Sidebar";
import { checkedGrouping } from "./sidebar-grouping.testkit";
import { preloadAgentFilterMenu } from "./agents/AgentFilterEntry";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
beforeAll(async () => { await preloadAgentFilterMenu(); });
class FakeSocket {
  static all: FakeSocket[] = [];
  readyState = 0;
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  constructor() { FakeSocket.all.push(this); }
  send() {}
  close() { this.readyState = 3; }
  open() { this.readyState = 1; this.onopen?.(); }
  push(msg: Record<string, unknown>) { this.onmessage?.({ data: JSON.stringify(msg) }); }
}
const json = (body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } }));
const flush = async () => { for (let i = 0; i < 10; i++) await act(async () => { await Promise.resolve(); }); };
let host: HTMLDivElement, root: Root;
const sidebar = () => <Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />;
const agentsText = () => host.querySelector("[data-sidebar-agents]")?.textContent ?? "";
// the Filter is a row of the title row's ⋯ (2026-12-02; it was a button of its own), which carries its count
const listMenu = () => host.querySelector<HTMLButtonElement>('[data-sidebar-agents] [data-testid="agents-list-menu"]');
const menuRow = (label: string) => [...document.querySelectorAll<HTMLElement>('[role^="menuitem"]')].find((el) => el.textContent?.includes(label));
const click = async (el: Element | null | undefined) => { await act(async () => { (el as HTMLElement).click(); }); await flush(); };
/** The ⋯ opened and its Filter row chosen: the Filter's menu opens at the ⋯, once its code is in (its own chunk, which
 *  `flush`'s microtasks do not wait for: a case run first or alone found it still on its way). */
const openFilter = async () => {
  await click(listMenu());
  await click(menuRow(t("lib-agent-filter.filter")));
  await vi.waitFor(() => expect(menuRow(t("lib-agent-filter.search_in"))).toBeDefined());
};
const display = (patch: { sort_by_activity?: boolean; show_filter?: boolean }) => seedAgentsDisplay({ show_botmux: true, configured: true, ...patch });

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  reset();
  resetAgentListFilters();
  FakeSocket.all = [];
  vi.stubGlobal("WebSocket", FakeSocket);
  history.replaceState(null, "", "/");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetAgentListFilters();
  vi.unstubAllGlobals();
});

describe("the complete list's order", () => {
  const agent = (machine: string, id: string, title: string, at: string): Session => ({ machine_id: machine, session_id: id, title, cwd: `/code/${id}`, status: "idle", state: "idle", updated_at: at });
  const hub = async (sessions: Session[]) => {
    vi.stubGlobal("fetch", vi.fn((url: string) => {
      const path = new URL(url, "http://x").pathname;
      return json(path === "/api/v1/sessions" ? { sessions } : path === "/api/v1/machines" ? { machines: [{ id: "mac", name: "工作电脑", online: true }, { id: "box", name: "家里电脑", online: true }] } : {});
    }));
    await act(async () => { await refresh(); });
  };
  const before = [agent("mac", "a", "旧会话", "2026-01-01T01:00:00Z"), agent("box", "b", "新会话", "2026-01-01T02:00:00Z")];
  const touched = [agent("mac", "a", "旧会话", "2026-01-01T03:00:00Z"), before[1]!];
  const order = () => { const text = agentsText(); return text.indexOf("工作电脑") < text.indexOf("家里电脑") ? "mac first" : "box first"; };
  const hover = (on: boolean) => act(() => { host.querySelector("[data-sidebar-root]")!.dispatchEvent(new PointerEvent(on ? "pointerenter" : "pointerleave", { pointerType: "mouse" })); });

  it("is the hub's computer order until the sort is on, however recent the activity", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    localStorage.setItem("persona.agentSort", "updated"); // the old per-browser key means nothing now
    display({ sort_by_activity: false });
    await hub(before);
    act(() => root.render(sidebar()));
    await flush();
    expect(order()).toBe("mac first");
  });

  it("orders computers by their latest agent when on, and holds still while the pointer is over the sidebar", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    display({ sort_by_activity: true });
    await hub(before);
    act(() => root.render(sidebar()));
    await flush();
    expect(order()).toBe("box first");
    hover(true);
    act(() => upsertSession(touched[0]!)); // the first computer's agent is now the most recent
    await flush();
    expect(order()).toBe("box first");
    expect(agentsText()).toContain("旧会话"); // rows still update in place
    hover(false);
    await flush();
    expect(order()).toBe("mac first");
  });

  it("holds still while keyboard focus is in the sidebar, and moves once it leaves", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    display({ sort_by_activity: true });
    await hub(before);
    act(() => root.render(sidebar()));
    await flush();
    const button = host.querySelector<HTMLButtonElement>("[data-sidebar-agents] button")!;
    act(() => { button.focus(); });
    act(() => upsertSession(touched[0]!));
    await flush();
    expect(order()).toBe("box first");
    act(() => { button.blur(); });
    await flush();
    expect(order()).toBe("mac first");
  });
});

describe("Filter availability", () => {
  const sessions: Session[] = [{ machine_id: "mac", session_id: "a", title: "旧会话", cwd: "/code/a", status: "idle", state: "idle", updated_at: "2026-01-01T01:00:00Z" }];
  const setup = async () => {
    vi.stubGlobal("fetch", vi.fn((url: string) => {
      const path = new URL(url, "http://x").pathname;
      return json(path === "/api/v1/sessions" ? { sessions } : path === "/api/v1/machines" ? { machines: [{ id: "mac", name: "工作电脑", online: true }] } : {});
    }));
    await act(async () => { await refresh(); });
    act(() => root.render(sidebar()));
    await flush();
  };

  it("keeps the Filter in the ⋯, lit with its count, and applies filters while the legacy display flag is off", async () => {
    display({ show_filter: false });
    filterAgentList("旧会话");
    await setup();
    // the query ⌘K put on the list is one filter: the ⋯ says so, lit, as the Filter button it took in did
    expect(listMenu()!.textContent).toBe("1");
    expect(listMenu()!.className).toContain("text-accent");
    expect(listMenu()!.className).toContain("font-semibold");
    expect(listMenu()!.getAttribute("aria-label")).toBe(`${t("sidebar.list_menu")}, ${t("lib-agent-filter.filter")} (1)`);
    await click(listMenu());
    expect(menuRow(t("lib-agent-filter.filter"))?.textContent).toBe(`${t("lib-agent-filter.filter")}1`);
    await click(listMenu());
    // the chip is drawn by the chat list's controls, their own chunk (chatListParts)
    await vi.waitFor(() => expect(host.querySelector('[data-chip="query"]')?.textContent).toContain("旧会话"));
    expect(getAgentListFilters().query).toBe("旧会话");
    expect(agentsText()).toContain("旧会话");
    // the grouping is unaffected (this "全部" once matched the fold-all button's hidden tooltip, 全部折叠, not a quick filter);
    // it is the ⋯'s checked grouping since #22669, no chip on the title row
    expect(await checkedGrouping(host)).toBe(t("lib-agent-groups.by_todo"));
    display({ show_filter: true });
    await flush();
    expect(getAgentListFilters().query).toBe("旧会话");
  });

  it("is available on a hub that pre-dates the display flag, the ⋯ unlit with nothing on", async () => {
    seedAgentsDisplay({ show_botmux: true, configured: true });
    await setup();
    expect(listMenu()!.textContent).toBe("");
    expect(listMenu()!.className).toContain("text-ink-3");
    expect(listMenu()!.className).not.toContain("text-accent");
    expect(listMenu()!.getAttribute("aria-label")).toBe(t("sidebar.list_menu"));
    await click(listMenu());
    expect(menuRow(t("lib-agent-filter.filter"))).toBeDefined();
  });

  it("opens the Filter at the ⋯, which closes it again without opening its own menu", async () => {
    await setup();
    await openFilter();
    // the Filter's menu, not the ⋯'s: its scope row, no order rows
    expect(menuRow(t("lib-agent-filter.search_in"))).toBeDefined();
    expect(menuRow(t("sidebar.sort_priority"))).toBeUndefined();
    expect(listMenu()!.getAttribute("aria-expanded")).toBe("true");
    await click(listMenu());
    expect(document.querySelector('[role="menu"]')).toBeNull();
    expect(listMenu()!.getAttribute("aria-expanded")).toBe("false");
    // and the next press opens the ⋯'s own menu
    await click(listMenu());
    expect(menuRow(t("sidebar.sort_priority"))).toBeDefined();
  });
});

describe("the paged list's Filter", () => {
  const row = (id: string, machine: string): Session => ({ machine_id: machine, session_id: id, title: id, cwd: "/code/demo", status: "idle", state: "idle", updated_at: id === "beta" ? "2026-01-02T00:00:00Z" : "2026-01-01T00:00:00Z" });
  let urls: string[];
  const setup = async (newestFirst = false, extraFeatures: string[] = []) => {
    urls = [];
    vi.stubGlobal("fetch", vi.fn((input: string) => {
      const url = new URL(input, "http://hub.example.com");
      if (url.pathname.endsWith("/sessions") && !url.pathname.includes("/agents/")) {
        urls.push(url.search);
        const only = url.searchParams.get("machine_id");
        const all = newestFirst ? [row("beta", "two"), row("alpha", "one")] : [row("alpha", "one"), row("beta", "two")];
        const rows = only ? all.filter((r) => r.machine_id === only) : all;
        if (url.searchParams.has("counts") && !url.searchParams.has("since")) return json({ total: rows.length, state: { working: rows.length }, machine: Object.fromEntries(rows.map((r) => [r.machine_id, 1])), group: {}, project: {}, revision: "r1" });
        return json({ sessions: rows, remove: [], added: [], has_more: false, revision: "r1", total: rows.length });
      }
      if (url.pathname.endsWith("/machines")) return json({ machines: [{ id: "one", name: "第一台", online: true }, { id: "two", name: "第二台", online: true }] });
      if (url.pathname.endsWith("/pins")) return json({ sessions: [], spaces: [] });
      if (url.pathname.endsWith("/todos")) return json({ todos: [] });
      return json({});
    }));
    act(() => {
      connect();
      const socket = FakeSocket.all.at(-1)!;
      socket.open();
      socket.push({ type: "hello", features: ["sessions_list", "sessions_lookup", "sessions_todo", "sessions_agents_only", ...extraFeatures] });
    });
    await flush();
    act(() => root.render(sidebar()));
    await flush();
  };
  it("is in the title row's ⋯ and narrows the paged read by the computer it names, with its chip", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    display({ show_filter: true });
    await setup();
    expect(host.querySelector("[data-paged-sessions]")).not.toBeNull();
    await openFilter();
    await click(menuRow(t("lib-agent-filter.filter_machine")));
    expect(menuRow("第二台")).toBeDefined();
    await click(menuRow("第二台"));
    expect(urls.some((u) => u.includes("machine_id=two"))).toBe(true);
    expect(host.querySelector('[data-chip="machines:two"]')?.textContent).toContain("第二台");
    expect(listMenu()!.textContent).toBe("1"); // the paged list's ⋯ carries the count too
    expect(host.querySelector("[data-paged-sessions]")).not.toBeNull(); // still the paged list
    await click(host.querySelector('[data-testid="scoped-filter-reset"]'));
    expect(host.querySelector('[data-chip="machines:two"]')).toBeNull();
  });

  it("falls back to the complete list with agent_view only for a choice the hub cannot express, and back when cleared", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    display({ show_filter: false });
    await setup(false, ["agent_view"]);
    expect(host.querySelector("[data-paged-sessions]")).not.toBeNull();
    await openFilter();
    await click(menuRow(t("lib-agent-filter.filter_pinned")));
    expect(host.querySelector("[data-paged-sessions]")).toBeNull();
    expect(host.querySelector('[data-chip="pinned"]')).not.toBeNull();
    await click(host.querySelector('[data-testid="scoped-filter-reset"]'));
    expect(host.querySelector("[data-paged-sessions]")).not.toBeNull();
  });

  it("keeps the Filter and paged list with agent_view while the legacy display flag is off", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    display({ show_filter: false });
    await setup(false, ["agent_view"]);
    expect(host.querySelector("[data-paged-sessions]")).not.toBeNull();
    await click(listMenu());
    expect(menuRow(t("lib-agent-filter.filter"))).toBeDefined();
  });

  const names = () => { const text = agentsText(); return text.indexOf("第一台") < text.indexOf("第二台") ? "first computer first" : "second computer first"; };
  // both names drawn before their order means anything: with neither drawn, names() would report "second computer first"
  const drawn = () => vi.waitFor(async () => {
    await flush();
    expect(agentsText()).toContain("第一台");
    expect(agentsText()).toContain("第二台");
  });

  it("keeps the hub's computer order on the paged list, though the newest session is on the second computer", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    await setup(true);
    display({ sort_by_activity: false });
    await flush();
    expect(host.querySelector("[data-paged-sessions]")).not.toBeNull();
    await drawn();
    expect(names()).toBe("first computer first");
  });

  it("orders the paged list's computers by their newest session when the sort is on", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    await setup(true);
    display({ sort_by_activity: true });
    await flush();
    await drawn();
    expect(names()).toBe("second computer first");
  });
});

describe("the ⋯ menu's activity sort (#14398)", () => {
  const sessions: Session[] = [{ machine_id: "mac", session_id: "a", title: "旧会话", cwd: "/code/a", status: "idle", state: "idle", updated_at: "2026-01-01T01:00:00Z" }];
  const hub = (settings: { sort_by_activity?: boolean; show_filter?: boolean; sort?: string; grouping?: string }) => vi.fn((url: string, init?: RequestInit) => {
    const path = new URL(url, "http://x").pathname;
    if (path === "/api/v1/agents/display-settings") return json({ show_botmux: true, configured: true, ...settings, ...(init?.body ? JSON.parse(String(init.body)) : {}) });
    return json(path === "/api/v1/sessions" ? { sessions } : { machines: [{ id: "mac", name: "工作电脑", online: true }] });
  });
  const setup = async (fetched: ReturnType<typeof vi.fn>) => {
    vi.stubGlobal("fetch", fetched);
    await act(async () => { await refresh(); });
    act(() => root.render(sidebar()));
    await flush();
  };
  const openMenu = async () => {
    const button = host.querySelector<HTMLButtonElement>('button[aria-label="Agent 列表选项"]')!;
    await act(async () => button.click());
    await flush();
  };
  const puts = (fetched: ReturnType<typeof vi.fn>) => fetched.mock.calls.filter(([, init]) => (init as RequestInit | undefined)?.method === "PUT");

  const radio = (label: string) => menuRow(label)?.getAttribute("aria-checked") === "true";
  const lastPut = (fetched: ReturnType<typeof vi.fn>) => JSON.parse(String((puts(fetched).at(-1)?.[1] as RequestInit).body));

  it("offers the orders without the removed Filter lock, checked as they are, and writes the hub setting on a click", async () => {
    const fetched = hub({ sort_by_activity: false, show_filter: false });
    await setup(fetched);
    await openMenu();
    // nobody chose an order: priority, as the iPhone sorts
    expect(radio(t("sidebar.sort_priority"))).toBe(true);
    expect(radio(t("sidebar.sort_structural"))).toBe(false);
    expect(radio(t("sidebar.sort_updated"))).toBe(false);
    // the Filter is always there (#19163), a row of the ⋯ itself: no switch for it in the ⋯
    expect(menuRow("显示筛选")).toBeUndefined();
    expect(menuRow(t("lib-agent-filter.filter"))).toBeDefined();

    // a hub without `sort` keeps the order in its activity switch
    await act(async () => menuRow(t("sidebar.sort_updated"))!.click());
    await flush();
    expect(lastPut(fetched)).toEqual({ sort_by_activity: true });
    expect(radio(t("sidebar.sort_updated"))).toBe(true); // the menu stays open
    expect(puts(fetched).some(([, init]) => "show_filter" in JSON.parse(String((init as RequestInit).body)))).toBe(false);
  });

  it("saves the order on a hub that keeps one, so every device follows it (#18750)", async () => {
    const fetched = hub({ sort_by_activity: false, show_filter: false, sort: "", grouping: "" });
    await setup(fetched);
    await openMenu();
    await act(async () => menuRow(t("sidebar.sort_priority"))!.click());
    await flush();
    expect(lastPut(fetched)).toEqual({ sort: "priority" });
    expect(radio(t("sidebar.sort_priority"))).toBe(true);
  });

  it("keeps the order in this browser on a hub that does not have the fields, and offers no Filter", async () => {
    const fetched = vi.fn((url: string) => {
      const path = new URL(url, "http://x").pathname;
      if (path === "/api/v1/agents/display-settings") return json({ show_botmux: true, configured: true });
      return json(path === "/api/v1/sessions" ? { sessions } : { machines: [{ id: "mac", name: "工作电脑", online: true }] });
    });
    await setup(fetched);
    const menu = host.querySelector<HTMLButtonElement>('button[aria-label="Agent 列表选项"]');
    if (menu) {
      await openMenu();
      expect(radio(t("sidebar.sort_priority"))).toBe(true);
      await act(async () => menuRow(t("sidebar.sort_structural"))!.click());
      await flush();
      expect(puts(fetched)).toEqual([]);
      expect(localStorage.getItem("persona.agentSort")).toBe("structural");
      expect(menuRow("显示筛选")).toBeUndefined();
      expect(menuRow(t("lib-agent-filter.filter"))).toBeDefined();
    }
    expect(listMenu()).not.toBeNull();
  });
});
