// @vitest-environment jsdom
// Code projects is a projection over the same Assistant and Agent rows (#22416): switching lenses changes placement,
// not routes, row actions, pinned directions, tag groups or the saved ordinary Agent grouping.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ get matches() { return query === "(max-width: 1023px)" && viewport.narrow; }, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
const arrange = vi.hoisted(() => ({ down: vi.fn((_event: unknown, _rows: () => unknown) => {}), preload: vi.fn(() => {}) }));
const viewport = vi.hoisted(() => ({ narrow: false }));
vi.mock("./assistant/hold-arrange-trigger", () => ({
  holdArrangeDown: arrange.down,
  preloadHoldArrange: arrange.preload,
}));
import { t } from "../i18n";
import { connect, getState, refreshTodos, reset, upsertSession } from "../lib/store";
import { SESSIONS_AGENTS_ONLY_FEATURE } from "../lib/runtime-list";
import { CODE_PROJECTS_LABS_KEY } from "../lib/code-projects-preferences";
import type { Todo } from "../lib/todos";
import type { Session } from "../lib/types";
import type { Route } from "../lib/router";
import { Sidebar } from "./shell/navigation/Sidebar";
import { checkedGrouping, chooseGroupingFromMenu, offeredGroupings } from "./sidebar-grouping.testkit";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class FakeSocket {
  static OPEN = 1;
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

const iso = "2026-12-04T00:00:00Z";
const hub = "hub";
const conversation = (id: string, extra: Partial<Session> = {}): Session => ({
  machine_id: hub, session_id: id, title: id, cwd: "", status: "idle", state: "idle", assistant: true,
  updated_at: iso, ...extra,
});
const agent = (machine: string, id: string, cwd: string, extra: Partial<Session> = {}): Session => ({
  machine_id: machine, session_id: id, title: id, cwd, status: "working", state: "working", updated_at: iso, ...extra,
});

const main = conversation("main", { title: "Main chat" });
const direction = conversation("direction", { title: "Release direction" });
const tagged = conversation("tagged", { title: "Tagged research", tags: ["Focus"] });
const chatApp = conversation("chat-app", { title: "Fix app checkout" });
const chatServer = conversation("chat-server", { title: "Deploy API" });
const chatOther = conversation("chat-other", { title: "Trip plan", state: "unread" });
const background = conversation("background", { title: "Background supervisor" });
const CONVERSATIONS = [main, direction, tagged, chatApp, chatServer, chatOther, background];

const pinnedAgent = agent("laptop", "agent-pinned", "/home/demo/code/app", { title: "Pinned app Agent" });
const serverAgent = agent("server", "agent-server", "/srv/code/app", { title: "Server app Agent" });
const AGENTS = [pinnedAgent, serverAgent];
const TODOS: Todo[] = [
  { id: "task-app", title: "Fix app", origin: chatApp.session_id, created_at: iso, updated_at: iso,
    agents: [{ machine_id: "laptop", session_id: pinnedAgent.session_id, linked_at: iso }] },
  { id: "task-server", title: "Deploy API", origin: chatServer.session_id, created_at: iso, updated_at: iso,
    agents: [{ machine_id: "server", session_id: serverAgent.session_id, linked_at: iso }] },
  { id: "task-tagged", title: "Research", origin: tagged.session_id, created_at: iso, updated_at: iso,
    agents: [{ machine_id: "server", session_id: serverAgent.session_id, linked_at: iso }] },
];

let failTodoRead = false;

const json = (body: unknown, status = 200) => Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }));
const flush = async () => {
  await act(async () => { await vi.dynamicImportSettled(); });
  for (let i = 0; i < 16; i++) await act(async () => { await Promise.resolve(); });
};
const rowHref = (id: string) => `/persona/${id}`;
const conversationLink = (id: string) => document.querySelector<HTMLAnchorElement>(`a[href="${rowHref(id)}"]`);
const allConversationLinks = (id: string) => [...document.querySelectorAll<HTMLAnchorElement>(`a[href="${rowHref(id)}"]`)];

let host: HTMLDivElement;
let root: Root;

async function choose(label: string) {
  await chooseGroupingFromMenu(label, host);
  await flush();
}
const repoChats = () => [...host.querySelectorAll<HTMLElement>("[data-code-project-chats]")];
const other = () => host.querySelector<HTMLElement>("[data-code-project-other]");
const conversationTitlesWithin = (el: Element | null | undefined) =>
  [...(el?.querySelectorAll<HTMLElement>("a[href^='/persona/']") ?? [])].map((a) => a.getAttribute("href"));

async function render(paged: boolean, labs = true, options: { dimensions?: boolean; narrow?: boolean; route?: Route } = {}) {
  viewport.narrow = options.narrow ?? false;
  const route = options.route ?? { name: "persona", sid: chatApp.session_id };
  localStorage.setItem("persona.agentGrouping", "machine");
  if (labs) localStorage.setItem(CODE_PROJECTS_LABS_KEY, "1");
  const fetch = vi.fn((input: string) => {
    const url = new URL(input, "http://hub.example.com");
    const path = url.pathname;
    if (path.endsWith("/assistant")) return json({
      machine_id: hub, main: main.session_id, leaders: [direction.session_id], background_supervisor: background.session_id,
      conversation_tag_filters: ["Focus"], conversations: CONVERSATIONS,
    });
    if (path.endsWith("/assistant/leaders")) return json({ leaders: [] });
    if (path.endsWith("/sessions")) {
      const q = url.searchParams;
      const scoped = q.get("agents_only") === "1";
      const rows = scoped ? AGENTS : [...AGENTS, ...CONVERSATIONS];
      if (q.has("counts")) return json({ total: AGENTS.length, revision: "r1", state: { working: AGENTS.length }, machine: { laptop: 1, server: 1 }, group: {}, project: {} });
      if (q.has("since")) return json({ sessions: [], remove: [], has_more: false, revision: "r1", total: AGENTS.length });
      if (q.has("session_id")) {
        const wanted = q.get("session_id");
        return json({ sessions: rows.filter((s) => s.session_id === wanted), remove: [], has_more: false, revision: "r1", total: 1 });
      }
      // Code projects always selects the complete By-repository list. On a paged hub its baseline follows cursors;
      // put the pinned navigation Agent beyond the bounded first page and on the last complete-list page.
      if (paged && q.get("summary") === "0" && !q.has("since")) {
        if (q.get("cursor") === "agent-tail") {
          return json({ sessions: [pinnedAgent], remove: [], has_more: false, revision: "r1", total: AGENTS.length });
        }
        return json({ sessions: [serverAgent], remove: [], has_more: true, next_cursor: "agent-tail", revision: "r1", total: AGENTS.length });
      }
      return json({ sessions: rows, remove: [], has_more: false, revision: "r1", total: rows.length });
    }
    if (path.endsWith("/pins")) return json({ sessions: [`${pinnedAgent.machine_id}/${pinnedAgent.session_id}`], spaces: [] });
    if (path.endsWith("/machines")) return json({ machines: [{ id: "laptop", name: "Demo laptop", online: true }, { id: "server", name: "Demo server", online: true }] });
    if (path.endsWith("/todos")) return failTodoRead ? json({ error: "synthetic read failure" }, 500) : json({ todos: TODOS });
    if (path.endsWith("/agents/display-settings")) return json({ show_botmux: false, configured: true, show_filter: false });
    if (path.endsWith("/mutes")) return json({ spaces: [], sessions: [], allowed: [] });
    if (path.endsWith("/interactions")) return json({ interactions: [] });
    if (path.endsWith("/workspaces")) return json({ workspaces: [] });
    return json({});
  });
  vi.stubGlobal("fetch", fetch);
  history.replaceState(null, "", rowHref(chatApp.session_id));
  act(() => {
    connect();
    const socket = FakeSocket.all.at(-1)!;
    socket.open();
    socket.push({ type: "hello", features: [
      ...(paged ? ["sessions_list", "sessions_lookup", SESSIONS_AGENTS_ONLY_FEATURE, "sessions_todo"] : []),
      ...(options.dimensions ? ["sessions_dimensions"] : []),
    ] });
  });
  await flush();
  act(() => root.render(<Sidebar route={route} onSearch={() => {}} onNewAgent={() => {}} />));
  await flush();
  return fetch;
}

beforeEach(() => {
  localStorage.clear();
  reset();
  arrange.down.mockReset();
  arrange.preload.mockReset();
  failTodoRead = false;
  viewport.narrow = false;
  FakeSocket.all = [];
  vi.stubGlobal("WebSocket", FakeSocket);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  vi.unstubAllGlobals();
  document.querySelectorAll('[role="menu"]').forEach((el) => el.remove());
});

for (const paged of [false, true]) {
  describe(`Code projects with ${paged ? "paged" : "legacy"} Agent transport`, () => {
    it("keeps Labs off unchanged, then switches without losing rows, routes, selection or the ordinary grouping", async () => {
      const fetch = await render(paged, false);
      expect(conversationLink(chatApp.session_id)).toBeTruthy();
      expect(await checkedGrouping(host)).toBe(t("lib-agent-groups.by_machine"));
      const offeredBeforeLabs = await offeredGroupings(host);
      expect(offeredBeforeLabs.labels).not.toContain(t("lib-agent-groups.by_code_projects"));

      localStorage.setItem(CODE_PROJECTS_LABS_KEY, "1");
      window.dispatchEvent(new StorageEvent("storage", { key: CODE_PROJECTS_LABS_KEY, newValue: "1" }));
      await flush();
      await choose(t("lib-agent-groups.by_code_projects"));
      await vi.waitFor(() => expect(repoChats()).toHaveLength(2));
      if (paged) {
        const completeReads = fetch.mock.calls.filter(([input]) => String(input).includes("summary=0"));
        expect(completeReads.some(([input]) => String(input).includes("cursor=agent-tail"))).toBe(true);
      }
      expect(other()).toBeTruthy();

      // Each ungrouped conversation is drawn once in its project or Other. Directions and pinned tags never move.
      expect(allConversationLinks(chatApp.session_id)).toHaveLength(1);
      expect(allConversationLinks(chatServer.session_id)).toHaveLength(1);
      expect(allConversationLinks(chatOther.session_id)).toHaveLength(1);
      expect(conversationTitlesWithin(repoChats()[0])).toEqual([rowHref(chatApp.session_id)]);
      expect(conversationTitlesWithin(repoChats()[1])).toEqual([rowHref(chatServer.session_id)]);
      expect(conversationTitlesWithin(other())).toEqual([rowHref(chatOther.session_id)]);
      expect(conversationLink(direction.session_id)).toBeTruthy();
      expect(conversationLink(tagged.session_id)).toBeTruthy();
      expect(repoChats().some((el) => el.contains(conversationLink(tagged.session_id)))).toBe(false);
      const historyLinks = () => host.querySelectorAll<HTMLAnchorElement>('a[href="/history"]');
      const recentHeading = () => [...host.querySelectorAll('[role="heading"] button')]
        .find((b) => b.textContent === t("sidebar.recent_chats"));
      expect(recentHeading()).toBeUndefined();
      expect(historyLinks()).toHaveLength(1);
      expect(historyLinks()[0]?.textContent).toContain(t("sidebar.view_all_chats"));

      // Same basename, different machines: the two repository sections remain separate.
      const keys = repoChats().map((el) => el.dataset.codeProjectChats ?? "");
      expect(keys[0]).not.toBe(keys[1]);
      expect(keys.every((key) => key.startsWith("laptop\0") || key.startsWith("server\0"))).toBe(true);

      // The pinned Agent is only under Pinned; its navigation membership still places the conversation.
      expect(host.textContent).toContain(pinnedAgent.title);
      expect(host.querySelectorAll(`a[href="/s/laptop/${pinnedAgent.session_id}"]`)).toHaveLength(1);

      // Switching is local and reversible; the URL and open conversation are untouched.
      expect(location.pathname).toBe(rowHref(chatApp.session_id));
      expect(conversationLink(chatApp.session_id)?.getAttribute("aria-current")).toBe("page");
      expect(localStorage.getItem("persona.agentGrouping")).toBe("machine");
      await choose(t("lib-agent-groups.by_machine"));
      expect(conversationLink(chatApp.session_id)).toBeTruthy();
      expect(other()).toBeNull();
      expect(repoChats()).toHaveLength(0);
      expect(recentHeading()?.getAttribute("aria-expanded")).toBe("true");
      expect(historyLinks()).toHaveLength(1);
      expect(historyLinks()[0]?.parentElement).toBe(conversationLink(chatApp.session_id)?.closest(".sidebar-indent"));
      expect(location.pathname).toBe(rowHref(chatApp.session_id));
      expect(conversationLink(chatApp.session_id)?.getAttribute("aria-current")).toBe("page");
      expect(localStorage.getItem("persona.agentGrouping")).toBe("machine");
    });
  });
}

it("keeps press-and-hold ordering in project and Other containers and counts unread chats hidden by folds", async () => {
  await render(false);
  await choose(t("lib-agent-groups.by_code_projects"));
  await vi.waitFor(() => expect(repoChats()).toHaveLength(2));

  const projectList = repoChats()[0]!;
  const repoHeading = projectList.closest("[data-sidebar-group]")!.querySelector("[data-sidebar-group-heading]")!;
  expect(repoHeading.textContent).toBe("app");
  const otherList = other()!;
  act(() => projectList.dispatchEvent(new PointerEvent("pointerover", { bubbles: true })));
  expect(arrange.preload).toHaveBeenCalledTimes(1);
  act(() => {
    projectList.querySelector<HTMLElement>("[data-arrange-row]")!.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, button: 0, pointerType: "mouse" }));
  });
  expect(arrange.down).toHaveBeenCalledTimes(1);
  const rows = arrange.down.mock.calls[0]![1] as () => Session[];
  const orderedIds = rows().map((c) => c.session_id);
  expect(orderedIds).toHaveLength(4);
  expect(new Set(orderedIds)).toEqual(new Set([chatApp.session_id, chatServer.session_id, chatOther.session_id, tagged.session_id]));
  act(() => {
    otherList.querySelector<HTMLElement>("[data-arrange-row]")!.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, button: 0, pointerType: "mouse" }));
  });
  expect(arrange.down).toHaveBeenCalledTimes(2);

  // chat-other is unread. Its repository/Other heading already reports it; folding Other must not clear the store's
  // unread state, and the running Agent remains loaded and present rather than being released by a fold/window change.
  expect(getState().sessions[hub]?.find((s) => s.session_id === chatOther.session_id)?.state).toBe("unread");
  const otherToggle = [...other()!.closest("[data-sidebar-group]")!.querySelectorAll<HTMLButtonElement>("button[aria-expanded]")].find((b) => b.textContent?.includes(t("sidebar.code_project_other")))!;
  act(() => otherToggle.click());
  await flush();
  const otherHeading = otherToggle.closest('[data-sidebar-group-heading]')!;
  expect(otherHeading.textContent).toContain("1");
  expect(otherHeading.querySelector('[data-testid="state-tally"]')?.textContent).toContain("1");
  expect(getState().sessions[hub]?.find((s) => s.session_id === chatOther.session_id)?.state).toBe("unread");
  expect(getState().sessions.laptop?.some((s) => s.session_id === pinnedAgent.session_id)).toBe(true);
  expect(host.textContent).toContain(pinnedAgent.title);
  act(() => otherToggle.click());
  await flush();
  expect(other()).toContain(conversationLink(chatOther.session_id));
  expect(getState().sessions[hub]?.find((s) => s.session_id === chatOther.session_id)?.state).toBe("unread");
});

it("does not place from cached task links after a failed refresh and offers retry", async () => {
  await render(false);
  await choose(t("lib-agent-groups.by_code_projects"));
  await vi.waitFor(() => expect(repoChats()).toHaveLength(2));

  failTodoRead = true;
  await act(async () => { await refreshTodos(); });
  await flush();
  expect(repoChats()).toHaveLength(0);
  expect(other()?.textContent).toContain(chatApp.title);
  // the plain words in the red line, the hub's error under Original (#24539)
  expect(host.querySelector('[role="alert"]')?.textContent).toBe(t("sidebar.todos_read_failed"));
  const original = [...host.querySelectorAll<HTMLButtonElement>("button[aria-expanded]")].find((b) => b.textContent?.includes(t("ui-disclosure.raw")))!;
  await act(async () => original.click());
  expect(host.querySelector("pre")?.textContent).toContain("synthetic read failure");

  const retry = [...host.querySelectorAll("button")].find((button) => button.textContent === t("sidebar.retry"))!;
  failTodoRead = false;
  await act(async () => retry.click());
  await flush();
  await vi.waitFor(() => expect(repoChats()).toHaveLength(2));
});

it("keeps Pending in the narrow Agents drawer after the browser was switched on", async () => {
  await render(false, true, { dimensions: true });
  const codeProjectsAction = () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("lib-agent-groups.by_code_projects")}"]`);
  const allAction = () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("work-entry.all")}"]`);
  await vi.waitFor(() => expect(codeProjectsAction()).toBeTruthy());
  await act(async () => codeProjectsAction()!.click());
  await vi.waitFor(() => expect(repoChats()).toHaveLength(2));

  // The same mounted Sidebar follows navigation to the narrow full-page Agents route. The earlier browser choice
  // must not hide both Pending and the Agents block that this route deliberately does not draw in the drawer.
  viewport.narrow = true;
  act(() => root.render(<Sidebar route={{ name: "agent-list" }} onSearch={() => {}} onNewAgent={() => {}} />));
  await flush();
  expect(host.textContent).toContain(t("work-entry.pending"));
  expect(host.querySelector("[data-sidebar-agents]")).toBeNull();
  expect(codeProjectsAction()).toBeNull();
  expect(allAction()).toBeNull();

  act(() => root.render(<Sidebar route={{ name: "persona", sid: chatApp.session_id }} onSearch={() => {}} onNewAgent={() => {}} />));
  await flush();
  await vi.waitFor(() => expect(repoChats()).toHaveLength(2));
});

it("updates a projected conversation from the live store, follows archive state, and opens the same actions menu", async () => {
  await render(false);
  await choose(t("lib-agent-groups.by_code_projects"));
  await vi.waitFor(() => expect(repoChats()).toHaveLength(2));
  act(() => upsertSession({ ...chatOther, title: "Trip plan, updated" }));
  await flush();
  expect(other()?.textContent).toContain("Trip plan, updated");

  act(() => upsertSession({ ...chatOther, title: "Trip plan, updated", archived: true }));
  await flush();
  expect(conversationLink(chatOther.session_id)).toBeNull();

  const row = conversationLink(chatApp.session_id)!;
  act(() => void row.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 10, clientY: 10 })));
  await vi.waitFor(() => expect(document.querySelector('[role="menu"]')).not.toBeNull());
  expect(document.querySelector('[role="menu"]')?.textContent).toContain(t("conversation-menu.rename"));
  expect(document.querySelector('[role="menu"]')?.textContent).toContain(t("conversation-menu.archive"));
  act(() => void window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })));
  await flush();

  act(() => upsertSession({ ...chatOther, title: "Trip plan, updated", archived: false }));
  await flush();
  expect(conversationLink(chatOther.session_id)).not.toBeNull();
  await choose(t("lib-agent-groups.by_machine"));
  const ordinary = conversationLink(chatApp.session_id)!;
  act(() => void ordinary.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 10, clientY: 10 })));
  await vi.waitFor(() => expect(document.querySelector('[role="menu"]')).not.toBeNull());
  expect(document.querySelector('[role="menu"]')?.textContent).toContain(t("conversation-menu.rename"));
  expect(document.querySelector('[role="menu"]')?.textContent).toContain(t("conversation-menu.archive"));
});
