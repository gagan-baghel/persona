// @vitest-environment jsdom
import { act, StrictMode, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { ManagerList } from "../lib/managers";
import type { Route } from "../lib/router";
import type { Session } from "../lib/types";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

class Socket {
  static OPEN = 1;
  static latest: Socket;
  readyState = 1;
  onopen?: () => void;
  onmessage?: (event: { data: string }) => void;
  constructor() { Socket.latest = this; }
  send() {}
  close() { this.readyState = 3; }
  push(msg: object) { this.onmessage?.({ data: JSON.stringify(msg) }); }
}

const row = (session_id: string, title: string): Session => ({
  machine_id: "computer", session_id, title, cwd: "/work", status: "working", state: "working", space_id: "example",
});
const summary = row("first", "First page Agent");
const tail = row("tail", "Beyond the first page");
const baseline = "?summary=0&limit=200";
const cursor = `${baseline}&cursor=next`;
const main: Route = { name: "persona" };
const overview: Route = { name: "home" };
const agents: Route = { name: "agent-list" };
const pagingFeatures = ["sessions_list", "sessions_lookup", "sessions_agents_only", "agent_view", "counts_view"];
const rosterWithBuiltin = (hidden: boolean): ManagerList => ({ default: "studio", managers: [
  { id: "studio", name: "Studio", online: true, default: true, counts_view: true },
  { id: "assistant", name: "Assistant", online: true, builtin: true, hide: true, ...(hidden ? { hidden: true } : { inbox_needs_you: 1 }), counts_view: true },
] });
const agentsDisplay = { show_botmux: true, configured: true, show_filter: true };
const noop = () => {};
let host: HTMLDivElement;
let root: Root;
let reads: string[];
let store: typeof import("../lib/store");
let gate: typeof import("../lib/first-screen-gate");
let sidebar: typeof import("./shell/navigation/Sidebar");
let i18n: typeof import("../i18n");
let answerTail: (() => void) | undefined;
let tailPending: Promise<void> | undefined;

const flush = async () => { await act(async () => { await vi.dynamicImportSettled(); }); };
const advance = async (ms: number) => { await act(async () => { await vi.advanceTimersByTimeAsync(ms); }); };
const sendHello = (features = ["sessions_list", "sessions_lookup"]) =>
  Socket.latest.push({ type: "hello", features });

async function mount(children: ReactNode) {
  await act(async () => root.render(<StrictMode>{children}</StrictMode>));
  await flush();
}

function sidebarAt(route = main) {
  return <sidebar.Sidebar route={route} onSearch={noop} onNewAgent={noop} />;
}

async function mountSidebar(route = main) {
  gate.openFirstScreenGateForRoute(route);
  await mount(sidebarAt(route));
}

async function hello(features?: string[]) {
  await act(async () => sendHello(features));
  await flush();
}

async function reconnect(features: string[]) {
  await act(async () => {
    store.connect();
    Socket.latest.onopen?.();
    sendHello(features);
  });
  await flush();
}

function hub({ several = false, pinned = false, mainItems, roster }: {
  several?: boolean; pinned?: boolean; mainItems?: Promise<void>; roster?: () => ManagerList;
} = {}) {
  const completeReads = reads;
  const lastPage = tailPending;
  vi.stubGlobal("fetch", vi.fn(async (input: string) => {
    const url = new URL(input, "http://hub.example.com");
    const q = url.searchParams;
    const page = { remove: [], revision: "r1", total: 2 };
    switch (url.pathname) {
      case "/api/v1/sessions": {
        if (q.has("counts")) return Response.json({ total: 2, state: { working: 2 }, machine: { computer: 2 }, group: {}, project: {}, revision: page.revision });
        const complete = q.get("summary") === "0" && !q.has("session_id");
        if (complete) completeReads.push(url.search);
        if (q.has("since")) return Response.json({ ...page, sessions: [], has_more: false });
        if (q.has("cursor")) {
          if (complete) await lastPage;
          return Response.json({ ...page, sessions: [tail], has_more: false });
        }
        return Response.json({ ...page, sessions: [summary], has_more: true, next_cursor: "next" });
      }
      case "/api/v1/agents/display-settings":
        return Response.json(agentsDisplay);
      case "/api/v1/managers":
        return Response.json(roster?.() ?? { default: "assistant", managers: [
          { id: "assistant", name: "Assistant", online: true, counts_view: true },
          ...(several ? [{ id: "studio", name: "Studio", online: true, inbox_needs_you: 3 }] : []),
        ] });
      case "/api/v1/assistant":
        return Response.json({ machine_id: "computer", main: mainItems ? "main" : undefined, conversations: [] });
      case "/api/v1/sessions/computer/main/items":
        await mainItems;
        return Response.json({ items: [], has_more: false });
      case "/api/v1/machines":
        return Response.json({ machines: [{ id: "computer", name: "Computer", online: true }] });
      case "/api/v1/machines/computer/metrics":
        return Response.json({ metrics: { points: [] } });
      case "/api/v1/pins":
        return Response.json({ sessions: pinned ? ["computer/first", "computer/tail"] : [], spaces: [] });
      case "/api/v1/todos":
        return Response.json({ todos: [] });
      default:
        return Response.json({});
    }
  }));
  act(() => {
    store.connect();
    Socket.latest.onopen?.();
  });
}

// Cold-transform the i18n/store/gate/Sidebar/App graph outside the 5s per-test and 10s per-hook budgets; the original cold cost sat in beforeEach (docs/lessons/testing.md). Each test still resets modules and re-imports.
beforeAll(async () => {
  await Promise.all([
    import("../i18n"),
    import("../lib/store"),
    import("../lib/first-screen-gate"),
    import("../lib/agents-display"),
    import("./shell/navigation/Sidebar"),
    import("../App"),
  ]);
}, 60_000);

beforeEach(async () => {
  vi.resetModules();
  localStorage.clear();
  sessionStorage.clear();
  localStorage.setItem("persona.agentGrouping", "state");
  history.replaceState(null, "", "/persona");
  i18n = await import("../i18n");
  await i18n.initI18n(i18n.SOURCE_LANG);
  [store, gate, sidebar] = await Promise.all([
    import("../lib/store"), import("../lib/first-screen-gate"), import("./shell/navigation/Sidebar"),
  ]);
  const { seedAgentsDisplay } = await import("../lib/agents-display");
  seedAgentsDisplay(agentsDisplay);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  reads = [];
  tailPending = undefined;
  answerTail = undefined;
  // React's async act yields through Node's setImmediate. Leave it on the real clock.
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date", "requestAnimationFrame", "cancelAnimationFrame"] });
  vi.stubGlobal("WebSocket", Socket);
});

afterEach(async () => {
  try {
    await act(async () => {
      root.unmount();
      store.reset();
      answerTail?.();
      gate.openFirstScreenGate();
    });
    await vi.dynamicImportSettled();
  } finally {
    host.remove();
    vi.useRealTimers();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  }
});

describe("the complete catalog on the main first screen in the App shell", () => {
  let App: typeof import("../App")["App"];

  beforeEach(async () => {
    history.replaceState(null, "", "/");
    // Load the shell before timing the test that holds its first messages.
    ({ App } = await import("../App"));
  });

  it.each([
    { layout: "Status grouping", grouping: "state", hidden: undefined, complete: true },
    { layout: "one visible assistant and a hidden built-in", grouping: "machine", hidden: true, complete: false },
    { layout: "two visible assistants", grouping: "machine", hidden: false, complete: true },
  ])("selects the sidebar list after first messages with $layout", async ({ grouping, hidden, complete }) => {
    localStorage.setItem("persona.agentGrouping", grouping);
    const { setToken } = await import("../lib/api");
    setToken("test-credential");
    let answerItems!: () => void;
    const mainItems = new Promise<void>((resolve) => { answerItems = resolve; });
    hub({ mainItems, roster: hidden === undefined ? undefined : () => rosterWithBuiltin(hidden) });
    // Mount with paging already known so the sidebar can choose its list before the first messages.
    await hello(pagingFeatures);
    vi.spyOn(store, "connect").mockImplementation(noop);
    const paged = () => host.querySelector("[data-sidebar-column] [data-paged-sessions=runtime]");
    try {
      await act(async () => root.render(<App />));
      await flush();
      expect(vi.mocked(fetch).mock.calls.some(([url]) => String(url).includes("/sessions/computer/main/items?turns=2"))).toBe(true);
      expect(gate.isMainFirstScreenPending()).toBe(true);
      expect(reads).toEqual([]);
      expect(Boolean(paged())).toBe(!complete);
      if (complete) expect(host.querySelector("[data-sidebar-column] [data-agents-preview]")?.textContent).toContain(summary.title);

      await act(async () => answerItems());
      await flush();
      expect(gate.isFirstScreenGateOpen()).toBe(true);
      expect(reads).toEqual(complete ? [baseline, cursor] : []);
      expect(Boolean(paged())).toBe(!complete);
      if (!complete) {
        await advance(3_000);
        expect(reads).toEqual([]);
        expect(vi.mocked(fetch).mock.calls.some(([input]) => {
          const { pathname, searchParams } = new URL(String(input), location.origin);
          return pathname === "/api/v1/sessions" && searchParams.get("agents_only") === "1" && searchParams.get("summary") === "1";
        })).toBe(true);
      }
    } finally {
      await act(async () => answerItems());
    }
  });
});

describe("the complete catalog on the main first screen", () => {
  it("switches to the complete sidebar list when a roster push reveals the built-in assistant", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    let hidden = true;
    hub({ roster: () => rosterWithBuiltin(hidden) });
    await mountSidebar();
    await hello(pagingFeatures);
    await act(async () => gate.openFirstScreenGate());
    await flush();
    expect(host.querySelector("[data-paged-sessions=runtime]")).not.toBeNull();
    expect(reads).toEqual([]);

    hidden = false;
    await act(async () => Socket.latest.push({ type: "managers" }));
    await flush();
    expect(host.querySelector("[data-paged-sessions=runtime]")).toBeNull();
    expect(reads).toEqual([baseline, cursor]);
    expect(host.textContent).toContain(tail.title);
  });

  it.each(["/", "/persona"])("keeps the summary on %s and starts one paged baseline after first messages, even with a waiting hello", async (path) => {
    history.replaceState(null, "", path);
    const { parse } = await import("../lib/router");
    const route = parse(path);
    gate.openFirstScreenGateForRoute(route);
    hub({ several: true });
    const { DesktopIslandSignals, setIslandOn } = await import("../lib/desktop-island");
    const { AttentionSignals } = await import("../lib/attention-signals");
    const features = ["sessions_list", "sessions_lookup", "agent_view"];
    const setIslandState = vi.fn();
    vi.stubGlobal("personaDesktop", { setIslandState, setBadge: vi.fn() });
    setIslandOn(true);
    await mount(<>{sidebarAt(route)}<AttentionSignals label="Persona" pane={undefined} /><DesktopIslandSignals /></>);
    expect(reads).toEqual([]);
    await hello(features);
    expect(gate.isFirstScreenGateOpen()).toBe(false);
    expect(reads).toEqual([]);
    expect(host.querySelector("[data-agents-preview]")?.textContent).toContain(summary.title);
    expect(host.textContent).not.toContain(tail.title);
    expect(host.textContent).toContain(i18n.t("sidebar.loading"));
    expect(host.querySelector("[data-avatar-waiting]")).not.toBeNull(); // the roster's known Inbox count
    expect(setIslandState).toHaveBeenLastCalledWith(expect.objectContaining({ working: 1, rows: [expect.objectContaining({ title: summary.title })] }));

    const heard = vi.fn();
    const off = store.onHubEvent("hello", heard);
    await reconnect(features);
    off();
    expect(heard).toHaveBeenCalledOnce();
    expect(reads).toEqual([]);
    await act(async () => gate.openFirstScreenGate());
    await flush();
    await advance(3_000);
    expect(reads).toEqual([baseline, cursor]);
    expect(host.textContent).toContain(tail.title);
    expect(host.querySelector("[data-agents-preview]")).toBeNull();
    await reconnect(features);
    expect(reads).toEqual([baseline, cursor, `${baseline}&since=r1`]);
  });

  it.each([4_000, 10_000])("starts at the %i ms cap", async (cap) => {
    hub();
    await mountSidebar();
    await hello();
    if (cap === 4_000) gate.startFirstScreenItemsCap();
    await advance(cap - 1);
    expect(reads).toEqual([]);
    await advance(1);
    expect(reads).toEqual([baseline, cursor]);
  });

  it("starts a passive sidebar's catalog immediately on another route", async () => {
    history.replaceState(null, "", "/overview");
    hub();
    await hello();
    gate.openFirstScreenGateForRoute(overview);
    act(() => root.render(<StrictMode>{sidebarAt(overview)}</StrictMode>));
    expect(gate.isFirstScreenGateOpen()).toBe(true);
    expect(reads).toEqual([baseline]);
    await flush();
    expect(reads).toEqual([baseline, cursor]);
  });

  it("gives the Agents page the shared catalog while the main gate is still closed", async () => {
    hub();
    await mountSidebar();
    await hello();
    expect(reads).toEqual([]);
    const { AgentsPage } = await import("./AgentsPage");
    await mount(<>{sidebarAt()}<AgentsPage route={agents} onToggleSidebar={noop} onNewAgent={noop} /></>);
    expect(gate.isFirstScreenGateOpen()).toBe(false);
    expect(reads).toEqual([baseline, cursor]);
    await act(async () => gate.openFirstScreenGate());
    await advance(3_000);
    expect(reads).toEqual([baseline, cursor]);
  });

  const immediateReaders: [string, () => Promise<ReactNode>][] = [
    ["Overview", async () => {
      const { Home } = await import("./Home");
      return <Home onToggleSidebar={noop} />;
    }],
    ["Inbox history", async () => {
      const { InboxHistory } = await import("./inbox/InboxHistory");
      return <InboxHistory />;
    }],
    ["computers", async () => {
      const { Machines } = await import("./Machines");
      return <Machines onToggleSidebar={noop} />;
    }],
    ["computer work", async () => {
      const { MachineDetail } = await import("./machines/MachineDetail");
      return <MachineDetail mid="computer" onToggleSidebar={noop} />;
    }],
    ["space", async () => {
      const { SpacePage } = await import("./SpacePage");
      return <SpacePage mid="computer" space="Example" onToggleSidebar={noop} />;
    }],
    ["Agent history", async () => {
      const { HistoryBrowser } = await import("./agents/HistoryBrowser");
      return <HistoryBrowser />;
    }],
    ["to-do request graph", async () => {
      const { default: TodoRequestGraph } = await import("./TodoRequestGraph");
      return <TodoRequestGraph todos={[]} lookup={() => undefined} machines={[]} onOpenTodo={noop} />;
    }],
    ["to-do handover", async () => {
      const { HandoverDialog } = await import("../features/tasks/HandoverDialog");
      const at = "2026-01-01T00:00:00Z";
      return <HandoverDialog open todo={{ id: "demo", title: "Example", created_at: at, updated_at: at }} machines={[]} onClose={noop} />;
    }],
    ["recording handoff", async () => {
      const { useRecordingHandoff } = await import("../modules/recording/RecordingHandoff");
      function RecordingHandoff() {
        useRecordingHandoff(undefined, true);
        return null;
      }
      return <RecordingHandoff />;
    }],
  ];

  it.each(immediateReaders)("starts immediately for %s", async (_label, renderReader) => {
    hub({ several: true });
    await mountSidebar();
    await hello();
    expect(reads).toEqual([]);
    await mount(<>{sidebarAt()}{await renderReader()}</>);
    expect(gate.isFirstScreenGateOpen()).toBe(false);
    expect(reads).toEqual([baseline, cursor]);
  });

  it("reads the selected computer immediately for a close-space preview", async () => {
    hub();
    await mountSidebar();
    await hello();
    expect(reads).toEqual([]);
    const { previewSpaceClose } = await import("../lib/close-space");
    const { spaceCloseScope } = await import("../lib/close-space-request");
    await previewSpaceClose({
      target: { machineId: "computer", manager: "assistant", name: "Example", groupId: "example" },
      scope: spaceCloseScope(),
    }, new AbortController().signal);
    expect(gate.isFirstScreenGateOpen()).toBe(false);
    expect(reads).toEqual([`${baseline}&machine_id=computer`, `${cursor}&machine_id=computer`]);
  });

  it.each(["filter menu", "dimension filter", "search", "pinned Agents", "Agents browser", "Agents section", "chat-list view"] as const)(
    "starts immediately for the sidebar's %s",
    async (intent) => {
      if (intent === "Agents browser") localStorage.setItem("persona.labs.code_projects", "1");
      if (intent === "filter menu") tailPending = new Promise<void>((resolve) => { answerTail = resolve; });
      hub({ pinned: intent === "pinned Agents" });
      await mountSidebar();
      await hello(intent === "Agents browser" ? ["sessions_list", "sessions_lookup", "sessions_dimensions"] : undefined);
      expect(reads).toEqual([]);
      const heading = () => [...host.querySelectorAll<HTMLButtonElement>("[data-sidebar-agents-controls] button")]
        .find((button) => button.textContent?.trim() === "Agents")!;
      if (intent === "search" || intent === "dimension filter") {
        const { filterAgentList, getAgentListFilters, setAgentListFilters } = await import("../lib/agent-list-filters");
        await act(async () => {
          if (intent === "search") filterAgentList("Beyond the first page");
          else setAgentListFilters({ ...getAgentListFilters(), pinnedOnly: true });
        });
      } else if (intent === "chat-list view") {
        const { setChatList } = await import("../lib/agent-chat-list");
        await act(async () => setChatList(true));
      } else if (intent === "Agents section") {
        await act(async () => heading().click());
        expect(reads).toEqual([]);
        await act(async () => heading().click());
      } else if (intent === "filter menu") {
        await act(async () => heading().click());
        await act(async () => host.querySelector<HTMLButtonElement>('[data-testid="agents-list-menu"]')!.click());
        const filter = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')]
          .find((item) => item.textContent?.trim() === i18n.t("lib-agent-filter.filter"))!;
        await act(async () => filter.click());
      } else {
        const target = intent === "pinned Agents" ? "[data-pinned-quick]" : `[aria-label="${i18n.t("work-entry.all")}"]`;
        await act(async () => host.querySelector<HTMLButtonElement>(target)!.click());
      }
      await flush();
      expect(gate.isFirstScreenGateOpen()).toBe(false);
      expect(reads).toEqual([baseline, cursor]);
      if (intent === "filter menu") {
        const hasFilters = () => [...document.querySelectorAll('[role="menuitem"]')]
          .some((item) => item.textContent?.includes(i18n.t("lib-agent-filter.search_in")));
        expect(hasFilters()).toBe(false);
        await act(async () => answerTail!());
        await flush();
        expect(hasFilters()).toBe(true);
      }
      if (intent === "search") {
        expect(host.textContent).toContain(tail.title);
        expect(host.textContent).not.toContain(summary.title);
      }
    },
  );

  it("starts for a saved status filter and shows loading without a zero count before the last page", async () => {
    localStorage.setItem("persona.agentFilter", "working");
    tailPending = new Promise<void>((resolve) => { answerTail = resolve; });
    hub();
    await mountSidebar();
    await hello();
    expect(gate.isFirstScreenGateOpen()).toBe(false);
    expect(reads).toEqual([baseline, cursor]);
    const working = i18n.t("lib-state-labels.working");
    const selection = () => host.querySelector('[role="radio"][aria-checked="true"]')?.getAttribute("aria-label");
    expect(selection()).toBe(working);
    expect(host.textContent).toContain(i18n.t("sidebar.loading"));
    await act(async () => answerTail!());
    expect(selection()).toBe(`${working} 2`);
    expect(host.textContent).not.toContain(i18n.t("sidebar.loading"));
  });
});
