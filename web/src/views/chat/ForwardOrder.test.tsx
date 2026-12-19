// @vitest-environment jsdom
// Forward to lists the chats in the sidebar's order (#28723): the real sidebar and the real Forward to, drawn from one
// made-up hub (a pinned Agent, a chat waiting on you, chats and Agents at work, three computers), list the same chats in
// the same order under each grouping; what the sidebar folds is in its place, what it does not show comes after.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { initI18n, t } from "../../i18n";
import { priorityOrder } from "../../lib/agent-sort";
import { resetDirectionNames } from "../../lib/direction-names";
import type { ForwardBatch } from "../../lib/forward";
import { resetManagerChoice } from "../../lib/manager-choice";
import { setAgentsFolded } from "../../lib/sidebar-api";
import { resetSidebarOrder } from "../../lib/sidebar-order";
import { refresh, refreshTodos, reset } from "../../lib/store";
import type { Session } from "../../lib/types";
import { Sidebar } from "../shell/navigation/Sidebar";
import { ForwardDialog } from "./ForwardDialog";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const at = (minutes: number) => new Date(Date.UTC(2026, 11, 10, 12, 0) - minutes * 60_000).toISOString();
const chat = (sid: string, minutes: number, fields: Partial<Session> = {}): Session =>
  ({ machine_id: "hub", session_id: sid, title: `chat ${sid}`, cwd: "/persona", status: "idle", state: "idle", assistant: true, origin: "user", updated_at: at(minutes), ...fields }) as Session;
const agent = (mid: string, sid: string, minutes: number, fields: Partial<Session> = {}): Session =>
  ({ machine_id: mid, session_id: sid, title: `agent ${sid}`, cwd: `/code/${sid}`, status: "idle", state: "idle", updated_at: at(minutes), ...fields }) as Session;
const working = { status: "working", state: "working" } as const;

// Persona: the main chat, a pinned one (常驻), one waiting on you, one at work (older than every ordinary one, so only its
// work keeps it in Recent), and seven ordinary chats, two past Recent's five.
const conversations = [
  chat("main", 0),
  chat("lead", 50),
  chat("wait", 45, { status: "blocked", state: "needs_you" }),
  chat("run", 500, working),
  ...Array.from({ length: 7 }, (_, i) => chat(`r${i + 1}`, 10 + i * 10)),
];
// Agents on two computers (and the hub's, with none): one pinned, some at work, some idle, one ended; `src` is where the
// forward comes from.
const sessions = [
  agent("mac", "src", 5, { space_id: "w1", space_name: "web" }),
  agent("mac", "pinned", 300, { space_id: "w1", space_name: "web" }),
  agent("mac", "m-run", 60, { ...working, space_id: "w1", space_name: "web" }),
  agent("mac", "m-idle", 30, { space_id: "w2", space_name: "docs" }),
  agent("box", "b-run", 20, { ...working, space_id: "a1", space_name: "api" }),
  agent("box", "b-idle", 15, { space_id: "a1", space_name: "api" }),
  agent("box", "b-wait", 25, { status: "blocked", state: "needs_you", space_id: "a2", space_name: "ops" }),
  agent("box", "b-off", 1, { status: "offline", state: "offline" }),
];
const machines = [
  { id: "hub", name: "Server", online: true },
  { id: "mac", name: "Work Mac", online: true },
  { id: "box", name: "Home box", online: true },
];

const json = (body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } }));
let host: HTMLDivElement, root: Root, dialogHost: HTMLDivElement, dialogRoot: Root;
const flush = async () => {
  await act(async () => { await vi.dynamicImportSettled(); });
  for (let i = 0; i < 10; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(async () => {
  localStorage.clear();
  sessionStorage.clear();
  reset();
  resetSidebarOrder();
  await initI18n("en");
  vi.stubGlobal("fetch", vi.fn((url: string) => {
    const path = new URL(url, "http://x").pathname;
    if (path === "/api/v1/assistant") return json({ machine_id: "hub", main: "main", leaders: ["lead"], conversations });
    if (path === "/api/v1/sessions") return json({ sessions });
    if (path === "/api/v1/machines") return json({ machines });
    if (path === "/api/v1/pins") return json({ sessions: ["mac/pinned"], spaces: [] });
    if (path === "/api/v1/todos") return json({ todos: [] });
    return json({});
  }));
  history.replaceState(null, "", "/s/mac/src");
  host = document.createElement("div");
  dialogHost = document.createElement("div");
  document.body.append(host, dialogHost);
  root = createRoot(host);
  dialogRoot = createRoot(dialogHost);
});

afterEach(async () => {
  act(() => dialogRoot.unmount());
  act(() => root.unmount());
  await act(async () => { await vi.dynamicImportSettled(); });
  host.remove();
  dialogHost.remove();
  reset();
  resetSidebarOrder();
  resetDirectionNames();
  resetManagerChoice();
  vi.unstubAllGlobals();
});

/** The chat a sidebar link opens: a Persona chat's (`hub/<id>`) or an Agent's (`<machine>/<id>`). */
function linkKey(a: HTMLAnchorElement): string | undefined {
  const href = a.getAttribute("href") ?? "";
  const persona = /^\/persona\/([^/?#]+)/.exec(href);
  if (persona && persona[1] !== "new") return `hub/${decodeURIComponent(persona[1])}`;
  const agent = /^\/s\/([^/?#]+)\/([^/?#]+)/.exec(href);
  return agent ? `${decodeURIComponent(agent[1])}/${decodeURIComponent(agent[2])}` : undefined;
}
/** The chats the sidebar shows, top to bottom (each once): its rows' links outside a folded group. */
const sidebarKeys = () => [...new Set([...host.querySelectorAll<HTMLAnchorElement>("[data-sidebar-root] a[href]")].filter((a) => !a.closest("[inert]")).flatMap((a) => linkKey(a) ?? []))];
/** Forward to's rows, top to bottom, with the block each is in. */
const forwardRows = () => [...document.querySelectorAll<HTMLElement>("[data-forward-block] [data-forward-target]")].map((el) => ({ key: el.dataset.forwardTarget!, block: el.closest<HTMLElement>("[data-forward-block]")!.dataset.forwardBlock! }));
const forwardKeys = () => forwardRows().map((r) => r.key);
const groupTitles = (block: string) => [...document.querySelectorAll<HTMLElement>(`[data-forward-block="${block}"] [data-forward-group]`)].map((g) => g.getAttribute("aria-label") ?? "");

const batch: ForwardBatch = { drafts: [{ source: { mid: "mac", sid: "src", item: "i1", role: "user", author: "Me", chat: "agent src" }, raw: "hello" }] };
// what Forward to leaves out: where the forward comes from, the main chat (its row is above the lists), an ended Agent
const notTargets = new Set(["mac/src", "hub/main", "box/b-off"]);

async function draw(grouping: string) {
  localStorage.setItem("persona.agentGrouping", grouping);
  await act(async () => { await refresh(); await refreshTodos(); });
  act(() => root.render(<Sidebar route={{ name: "session", mid: "mac", sid: "src" }} onSearch={() => {}} onNewAgent={() => {}} />));
  await flush();
}
async function openForward() {
  act(() => dialogRoot.render(<ForwardDialog batch={batch} open onClose={() => {}} />));
  await flush();
}

describe("Forward to's order", () => {
  it.each(["machine", "state", "space", "todo"])("is the sidebar's, by %s, each folded group's chats in its place", async (grouping) => {
    await draw(grouping);
    const shown = sidebarKeys().filter((k) => !notTargets.has(k));
    // the sidebar shows Agents of both computers under this grouping (the check below is not an empty one)
    expect(shown.filter((k) => k.startsWith("mac/")).length).toBeGreaterThan(0);
    expect(shown.filter((k) => k.startsWith("box/")).length).toBeGreaterThan(0);
    await openForward();
    const listed = forwardKeys();
    // every chat the sidebar shows is listed, in the sidebar's order, and nothing it leaves out
    expect(listed.filter((k) => shown.includes(k))).toEqual(shown);
    for (const k of notTargets) expect(listed).not.toContain(k);
    // every Agent the sidebar holds that takes a forward, folded or not, is in the Agents block
    expect(forwardRows().filter((r) => r.block === "agents").map((r) => r.key).sort()).toEqual(["box/b-idle", "box/b-run", "box/b-wait", "mac/m-idle", "mac/m-run", "mac/pinned"]);
    // Persona's chats as the sidebar's block lists them, under its headings; past Recent's five, last, in their order
    expect(forwardRows().filter((r) => r.block === "persona").map((r) => r.key)).toEqual(["hub/lead", "hub/wait", "hub/r1", "hub/r2", "hub/r3", "hub/r4", "hub/r5", "hub/run"]);
    expect(groupTitles("persona")).toEqual([t("sidebar.directions"), t("sidebar.waiting_chats"), t("sidebar.recent_chats")]);
    expect(forwardRows().filter((r) => r.block === "more").map((r) => r.key)).toEqual(["hub/r6", "hub/r7"]);
    expect(listed.slice(-2)).toEqual(["hub/r6", "hub/r7"]);
  });

  it("is the sidebar's to the last row with every group open, under the sidebar's headings", async () => {
    await draw("machine");
    act(() => setAgentsFolded(false));
    await flush();
    const shown = sidebarKeys().filter((k) => !notTargets.has(k));
    await openForward();
    const listed = forwardKeys();
    // the Persona chats the sidebar shows, then its Agents as it draws them; each computer's idle Agents, which By
    // machine still folds under its "idle" row, at the end of that computer's group; then the chats past Recent's count
    const on = (mid: string) => shown.filter((k) => k.startsWith(`${mid}/`) && k !== "mac/pinned");
    expect(on("mac")).toContain("mac/m-run");
    expect(on("box")).toEqual(expect.arrayContaining(["box/b-wait", "box/b-run"]));
    expect(shown.filter((k) => k.startsWith("hub/"))).toEqual(listed.filter((k) => k.startsWith("hub/") && k !== "hub/r6" && k !== "hub/r7"));
    expect(shown.filter((k) => !k.startsWith("hub/"))).toEqual(["mac/pinned", ...on("mac"), ...on("box")]);
    expect(listed.filter((k) => !k.startsWith("hub/"))).toEqual(["mac/pinned", ...on("mac"), "mac/m-idle", ...on("box"), "box/b-idle"]);
    // the Agents' groups: Pinned, then each computer with Agents, as the sidebar's headings say
    expect(groupTitles("agents")).toEqual([t("sidebar.pinned_section"), "Work Mac", "Home box"]);
  });

  it("follows the sidebar when its grouping changes", async () => {
    await draw("machine");
    await openForward();
    const byMachine = forwardKeys();
    act(() => dialogRoot.render(<></>));
    act(() => root.unmount());
    root = createRoot(host);
    await draw("state");
    const shown = sidebarKeys().filter((k) => !notTargets.has(k));
    await openForward();
    expect(forwardKeys().filter((k) => shown.includes(k))).toEqual(shown);
    expect(forwardKeys()).not.toEqual(byMachine);
  });

  it("keeps the order the sidebar had once its Agents are gone (a phone's drawer closed)", async () => {
    await draw("machine");
    const before = sidebarKeys().filter((k) => !notTargets.has(k) && !k.startsWith("hub/"));
    act(() => root.unmount());
    await openForward();
    expect(forwardRows().filter((r) => r.block === "agents").map((r) => r.key).filter((k) => before.includes(k))).toEqual(before);
  });

  it("orders the Agents by computer, in the sidebar's row order, when the sidebar never drew them", async () => {
    await act(async () => { await refresh(); });
    await openForward();
    expect(groupTitles("agents")).toEqual(["Work Mac", "Home box"]);
    // each computer's in the sidebar's row order (the priority order, the default sort)
    const order = priorityOrder();
    const rows = (mid: string) => sessions.filter((s) => s.machine_id === mid && !notTargets.has(`${mid}/${s.session_id}`)).sort(order).map((s) => `${mid}/${s.session_id}`);
    expect(forwardRows().filter((r) => r.block === "agents").map((r) => r.key)).toEqual([...rows("mac"), ...rows("box")]);
  });

  it("only leaves rows out when searching, and finds an ended Agent too", async () => {
    await draw("machine");
    await openForward();
    const all = forwardKeys();
    const field = document.querySelector<HTMLInputElement>("[data-forward-dialog] input")!;
    const type = async (q: string) => {
      await act(async () => {
        const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
        set.call(field, q);
        field.dispatchEvent(new Event("input", { bubbles: true }));
      });
      await flush();
    };
    await type("agent");
    const found = forwardKeys();
    expect(found.filter((k) => all.includes(k))).toEqual(all.filter((k) => found.includes(k)));
    expect(found).toContain("box/b-off");
    await type("chat");
    expect(forwardKeys()).toEqual(all.filter((k) => k.startsWith("hub/")));
  });
});
