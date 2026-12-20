// @vitest-environment jsdom
import { act, createRef, useRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { SEARCH_SETTLE_MS } from "../../lib/assistant-search";
import { openNewAgent } from "../../lib/new-agent";
import { navigate } from "../../lib/router";
import { useKeyboardFrame } from "../../lib/viewport";
import { setToken } from "../../lib/api";
import type { InboxItem } from "../../lib/inbox";
import { resetTypedAsksForTests } from "../../lib/inbox-handoff";
import { chooseManager, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { queueToSession, sendToSession } from "../../lib/outbox";
import { pinnedOrderKey } from "../../lib/sidebar-directions";
import { getState } from "../../lib/store";
import type { Session } from "../../lib/types";
import { HandOffDialog } from "./InboxDialogs";
import { InboxHandOffBar } from "./InboxHandOff";
import { handOffs, queueRowHandOff, rememberInboxHandOff } from "./handoff-send";

vi.mock("../../lib/new-agent", async (orig) => ({ ...await orig<typeof import("../../lib/new-agent")>(), openNewAgent: vi.fn() }));
vi.mock("../../lib/router", async (orig) => ({ ...await orig<typeof import("../../lib/router")>(), navigate: vi.fn() }));
vi.mock("../../lib/outbox", async (orig) => ({ ...await orig<typeof import("../../lib/outbox")>(),
  queueToSession: vi.fn(() => ({ id: "mock", sent: Promise.resolve(true) })), sendToSession: vi.fn(async () => true) }));
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const item: InboxItem = {
  id: "example", manager: "assistant", source: "github", kind: "mention", account: "gh", account_name: "GitHub",
  title: "Review", preview: "Check this", context: "Example", count: 1, mutes: [{ tag: "repo", value: "example/project", name: "Project" }],
};
const time = (n: number) => new Date(Date.UTC(2026, 11, 15, 10, 0, -n)).toISOString();
const agent = (n: number) => ({ machine_id: "desk", session_id: "a" + n, title: "Agent-" + n, cwd: "/example", status: "idle", updated_at: time(n) } as Session);
const chat = (n: number) => ({ machine_id: "desk", session_id: "c" + n, title: "Chat-" + n, active_at: time(n) });
const sequence = (n: number) => Array.from({ length: n }, (_, i) => i + 1);
let root: Root, host: HTMLDivElement;
let chats: ReturnType<typeof chat>[], sessions: Session[], posts: string[], reads: URL[];
let fail: string;
let epoch = 0;

function pinChats(ids: string[]) {
  Object.assign(getState(), { assistant: { pinned_conversations: ids.map((conversation_id) => ({ conversation_id, machine_id: "desk" })) } });
}

function viewport(width: number, height: number) {
  const vv = Object.assign(new EventTarget(), { height, width, offsetTop: 0, scale: 1 });
  vi.stubGlobal("visualViewport", vv);
  vi.stubGlobal("innerWidth", width);
  vi.stubGlobal("innerHeight", height);
  vi.stubGlobal("matchMedia", (q: string) => ({
    get matches() { return innerWidth <= Number(q.match(/max-width: (\d+)px/)?.[1]); },
    addEventListener() {}, removeEventListener() {},
  }));
  return vv;
}

function KeyboardFrame() {
  useKeyboardFrame(useRef<HTMLDivElement>(null));
  return null;
}

beforeEach(async () => {
  await initI18n("en");
  vi.clearAllMocks();
  localStorage.clear();
  resetManagerChoice();
  setRosterDefault("assistant");
  setToken("synthetic-picker-" + ++epoch);
  resetTypedAsksForTests();
  chats = [];
  sessions = [];
  posts = [];
  reads = [];
  fail = "";
  Object.assign(getState(), { loaded: true, sessions: { desk: sessions }, features: [], machines: [{ id: "desk", name: "Desk", online: true }],
    pins: { sessions: [], spaces: [] }, assistant: { leaders: [] } });
  vi.stubGlobal("fetch", vi.fn(async (input, init) => {
    const url = new URL(String(input), location.origin);
    if (init?.method === "POST") {
      posts.push(url.pathname);
      if (url.pathname.endsWith("/handoff/queue")) return new Response(null, { status: 404 });
      return Response.json({});
    }
    reads.push(url);
    if (fail && url.pathname.includes(fail)) return Response.json({ error: "Lookup failed" }, { status: 403 });
    if (url.pathname.endsWith("/sessions")) {
      const sid = url.searchParams.get("session_id");
      const next = url.searchParams.has("cursor");
      const rows = sid ? sessions.filter((s) => s.session_id === sid) : next ? sessions.slice(3) : sessions.slice(0, 3);
      const more = !sid && !next && sessions.length > 3;
      return Response.json({ sessions: rows, revision: "one", remove: [], total: sid ? rows.length : sessions.length, has_more: more, next_cursor: more ? "rest" : undefined });
    }
    return Response.json({ ...item, handoff: { presets: [], targets: sessions.slice(0, 3), more: Math.max(0, sessions.length - 3), conversations: chats } });
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  history.replaceState(null, "", "/");
  handOffs.reset();
  vi.unstubAllGlobals();
  resetManagerChoice();
  Object.assign(getState(), { sessions: {}, features: [], machines: [], loaded: false, assistant: undefined, pins: { sessions: [], spaces: [] } });
});

const click = async (button: HTMLElement) => act(async () => button.click());
const input = () => document.querySelector<HTMLInputElement>("input[placeholder]")!;
const type = (field: HTMLInputElement | HTMLTextAreaElement, value: string) => act(() => {
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(field), "value")!.set!.call(field, value);
  field.dispatchEvent(new Event("input", { bubbles: true }));
});
const key = (key: string, opts?: KeyboardEventInit) => act(() => {
  input().dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...opts }));
});
const button = (label: string) => [...document.querySelectorAll("button")].find((b) => b.textContent?.includes(label))!;
const rows = () => [...document.querySelectorAll<HTMLButtonElement>('[role="radio"], [role="menuitemradio"]')];
const ids = (group: string) => rows().flatMap((r) => r.textContent?.match(new RegExp(group + "-([0-9]+)"))?.slice(1).map(Number) ?? []);
const destination = () => document.querySelector("[data-handoff-target], [data-handoff-destination]")!;
const draft = () => document.querySelector("textarea")!;
const more = (group: string) => click(button(group === "Chat" ? "More conversations" : "More Agents"));
const back = () => click(document.querySelector<HTMLButtonElement>('[aria-label="Back"]')!);

describe.each(["bar", "dialog"])("Inbox %s", (surface) => {
  const bar = surface === "bar";
  const parentClose = vi.fn();
  const draw = async () => {
    await act(async () => root.render(<><KeyboardFrame />{bar
      ? <InboxHandOffBar item={item} handOff field={createRef()} page={item} />
      : <HandOffDialog item={item} page={item} onClose={parentClose} />}</>));
    type(draft(), "Keep this");
  };
  const open = async () => { if (bar) await click(destination() as HTMLElement); };
  const submit = async () => {
    await act(async () => {
      draft().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", ctrlKey: true, bubbles: true }));
      if (bar && handOffs.snapshot()[0]) handOffs.view(handOffs.snapshot()[0].id);
    });
  };
  const sheet = () => document.querySelector<HTMLElement>("[data-handoff-sheet]");
  const trigger = () => destination().closest("button")!;
  const segment = (index: number) => sheet()!.querySelectorAll<HTMLButtonElement>("[data-selected]")[index];
  const closeSheet = () => click(sheet()!.querySelector<HTMLButtonElement>('[aria-label="Close"]')!);
  const checkDraft = () => {
    expect(draft().value).toBe("Keep this");
    expect(posts).toEqual([]);
    expect(handOffs.snapshot()).toHaveLength(0);
    expect(queueToSession).not.toHaveBeenCalled();
    expect(sendToSession).not.toHaveBeenCalled();
    expect(navigate).not.toHaveBeenCalled();
  };

  it("keeps the desktop menu or inline list and both groups at 1280px", async () => {
    viewport(1280, 800);
    sessions.push(agent(1));
    chats.push(chat(1));
    await draw();
    await open();
    expect(sheet()).toBeNull();
    expect(Boolean(document.querySelector('[role="menu"]'))).toBe(bar);
    expect(ids("Chat")).toEqual([1]);
    expect(ids("Agent")).toEqual([1]);
    await more("Chat");
    type(input(), "Chat-1");
    await click(rows()[0]);
    expect(destination().textContent).toContain("Chat-1");
    checkDraft();
  });

  it.each([[320, 568], [390, 844]])("uses a half sheet then full search at %i × %i, including the paged 13th Agent", async (width, height) => {
    const vv = viewport(width, height);
    chats = sequence(13).reverse().map(chat);
    sessions.push(...sequence(13).map(agent));
    getState().features = ["sessions_list", "sessions_lookup"];
    getState().sessions = { desk: sessions.slice(0, 3) };
    getState().pins = { sessions: ["desk/a8", "desk/a5"], spaces: [] };
    pinChats(["c8", "c5"]);
    rememberInboxHandOff(item, "agent:desk/a13");
    await draw();
    expect(trigger().textContent).toContain("Agent-13");
    await click(trigger());
    expect(trigger().getAttribute("aria-expanded")).toBe("true");
    expect(segment(1).getAttribute("aria-checked")).toBe("true");
    expect(sheet()?.dataset.handoffSheet).toBe("half");
    expect(sheet()?.classList.contains("h-1/2")).toBe(true);
    expect(sheet()?.className).toContain("safe-area-inset-bottom");
    expect(sheet()?.parentElement?.className).toContain("top-(--kb-top)");
    expect(sheet()?.parentElement?.className).toContain("h-(--kb-h)");
    expect(sheet()?.textContent).toContain("New agent");
    expect(ids("Agent")).toEqual([8, 5, 1, 2, 3]);
    expect(ids("Chat")).toEqual([]);
    expect(input()).toBeNull();
    await click(segment(0));
    expect(sheet()?.textContent).toContain("Main chat");
    expect(sheet()?.textContent).toContain("New chat");
    expect(ids("Chat")).toEqual([8, 5, 1, 2, 3]);
    expect(ids("Agent")).toEqual([]);
    await more("Chat");
    expect(ids("Chat")).toEqual([4, 6, 7, 9, 10, 11, 12, 13]);
    type(input(), "Chat-8");
    expect(ids("Chat")).toEqual([8]);
    await back();
    expect(input()).toBeNull();
    expect(document.activeElement).toBe(button("More conversations"));
    await click(segment(1));
    await more("Agent");
    expect(sheet()?.dataset.handoffSheet).toBe("full");
    expect(sheet()?.classList.contains("h-full")).toBe(true);
    expect(sheet()?.className).toContain("safe-area-inset-top");
    expect(sheet()?.querySelector(".overflow-y-auto")).toBeTruthy();
    expect(document.activeElement).toBe(input());
    expect(ids("Agent")).toEqual([4, 6, 7, 9, 10, 11, 12, 13]);
    expect(rows().at(-1)?.getAttribute("aria-checked")).toBe("true");
    vv.height = height - 300;
    vv.offsetTop = 18;
    act(() => { vv.dispatchEvent(new Event("resize")); vv.dispatchEvent(new Event("scroll")); });
    expect(document.documentElement.style.getPropertyValue("--kb-h")).toBe((height - 300) + "px");
    expect(document.documentElement.style.getPropertyValue("--kb-top")).toBe("18px");
    type(input(), "Agent-13");
    expect(ids("Agent")).toEqual([13]);
    key("Escape", { isComposing: true });
    expect(input().value).toBe("Agent-13");
    key("Escape");
    expect(input().value).toBe("");
    type(input(), "Agent-8");
    expect(ids("Agent")).toEqual([8]);
    await click(rows()[0]);
    expect(sheet()).toBeNull();
    expect(trigger().textContent).toContain("Agent-8");
    expect(document.activeElement).toBe(trigger());
    expect(reads.some((u) => u.searchParams.has("cursor"))).toBe(true);
    checkDraft();
  });

  it("selects a history-only chat outside the preview and hides non-offered hits on a phone", async () => {
    viewport(390, 844);
    chats = sequence(9).map(chat);
    getState().features = ["assistant_search"];
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (url, init) => {
      if (!String(url).includes("/assistant/search")) return original(url, init);
      const hits = [{ snippet: "Meet on Tuesday", ranges: [[8, 15]] }];
      return Response.json({ results: [{ ...chat(9), hits }, { ...chat(20), hits }, { ...chat(2), machine_id: "elsewhere", hits }] });
    });
    await draw();
    await click(trigger());
    await more("Chat");
    type(input(), "Tuesday");
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, SEARCH_SETTLE_MS + 30)); });
    expect(ids("Chat")).toEqual([9]);
    expect(rows()[0].textContent).toContain("Tuesday");
    await click(rows()[0]);
    expect(sheet()).toBeNull();
    expect(trigger().textContent).toContain("Chat-9");
    checkDraft();
    chats = [];
    await submit();
    await vi.waitFor(() => expect(handOffs.snapshot()[0]?.phase).toBe("failed"));
    expect(queueToSession).not.toHaveBeenCalled();
    expect(posts).toEqual([]);
  });

  it("shows the three denial reasons and keeps a resumable chat selectable on a phone", async () => {
    viewport(320, 568);
    chats = [chat(4)];
    const unavailable = ["archived", "stopped", "read_only"].map((reason, i) => ({ ...chat(i + 1), reason }));
    pinChats(["c3", "c1", "c2"]);
    vi.mocked(fetch).mockImplementation(async () => Response.json({ ...item, handoff: { conversations: chats }, handoff_unavailable: unavailable }));
    await draw();
    await click(trigger());
    for (const [i, reason] of ["Read-only", "Archived", "Stopped"].entries()) {
      const row = button(["Chat-3", "Chat-1", "Chat-2"][i]);
      expect(row.disabled).toBe(true);
      expect(row.textContent).toContain(reason);
      await click(row);
    }
    expect(trigger().textContent).toContain("Main chat");
    await click(button("Chat-4"));
    expect(trigger().textContent).toContain("Chat-4");
    await click(trigger());
    await click(button("Main chat"));
    expect(trigger().textContent).toContain("Main chat");
    checkDraft();
  });

  it("selects Agent 13 from phone search, then rejects its stop before sending", async () => {
    viewport(390, 844);
    sessions.push(...sequence(13).map(agent), { ...agent(14), manager: "other" },
      { ...agent(15), capabilities: { read: false, send: false } }, { ...agent(16), archived: true });
    getState().features = ["sessions_list", "sessions_lookup"];
    getState().sessions = { desk: sessions.slice(0, 3) };
    await draw();
    await click(trigger());
    await click(segment(1));
    await more("Agent");
    type(input(), "Agent-");
    expect(ids("Agent")).toEqual([...sequence(13), 16]);
    expect(button("Agent-16").disabled).toBe(true);
    type(input(), "Agent-13");
    await click(rows()[0]);
    expect(trigger().textContent).toContain("Agent-13");
    checkDraft();
    sessions[12].turn_error_kind = "stopped";
    await submit();
    if (bar) await vi.waitFor(() => expect(handOffs.snapshot()[0]?.error).toContain("Stopped"));
    else expect(document.body.textContent).toContain("Stopped");
    expect(posts).toEqual([]);
    expect(queueToSession).not.toHaveBeenCalled();
    expect(sendToSession).not.toHaveBeenCalled();
  });

  it("keeps the phone draft through new Agent setup and choosing a new chat", async () => {
    viewport(320, 568);
    await draw();
    await click(trigger());
    await click(segment(1));
    await click(button("New agent"));
    expect(sheet()).toBeNull();
    expect(openNewAgent).toHaveBeenCalledWith(expect.objectContaining({ prompt: "Keep this" }));
    checkDraft();
    await click(trigger());
    await click(button("New chat"));
    expect(sheet()).toBeNull();
    expect(trigger().textContent).toContain("New chat");
    checkDraft();
  });

  it("goes back one level at a time and closes from search without closing the parent", async () => {
    viewport(390, 844);
    const pop = async () => act(async () => {
      await new Promise<void>((resolve) => {
        window.addEventListener("popstate", () => resolve(), { once: true });
        history.back();
      });
    });
    await draw();
    await click(trigger());
    await click(segment(1));
    await more("Agent");
    type(input(), "query");
    await pop();
    expect(sheet()?.dataset.handoffSheet).toBe("half");
    expect(segment(1).getAttribute("aria-checked")).toBe("true");
    expect(input()).toBeNull();
    await pop();
    expect(sheet()).toBeNull();
    expect(document.activeElement).toBe(trigger());
    await click(trigger());
    await more("Chat");
    await closeSheet();
    expect(sheet()).toBeNull();
    expect(trigger().getAttribute("aria-expanded")).toBe("false");
    expect(parentClose).not.toHaveBeenCalled();
    checkDraft();
  });

  it("shows an unpinned unavailable conversation only in search and keeps five sendable chats", async () => {
    const unavailable = [{ ...chat(1), reason: "archived" }, { ...chat(2), reason: "read_only" }];
    const conversations = sequence(7).slice(2).map(chat);
    vi.mocked(fetch).mockImplementation(async () => Response.json({ ...item, handoff: { conversations }, handoff_unavailable: unavailable }));
    await draw();
    await open();
    expect(ids("Chat")).toEqual([3, 4, 5, 6, 7]);
    await more("Chat");
    expect(ids("Chat")).toEqual([]);
    type(input(), "Chat-1");
    expect(rows()[0].disabled).toBe(true);
    expect(rows()[0].textContent).toContain("Archived");
    checkDraft();
  });

  it("reads pins and the manual order for the Inbox owner when another assistant is showing", async () => {
    chooseManager("other");
    pinChats(["c1"]);
    chats = sequence(8).map(chat);
    localStorage.setItem(pinnedOrderKey("assistant"), JSON.stringify(["c8", "c7"]));
    localStorage.setItem(pinnedOrderKey("other"), JSON.stringify(["c7", "c8"]));
    const regular = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation((url, init) => {
      if (!String(url).endsWith("/assistant")) return regular(url, init);
      expect(new Headers(init?.headers).get("X-Persona-Manager")).toBe("assistant");
      return Promise.resolve(Response.json({ conversation_pins_orthogonal: true, leaders: ["c2"],
        pinned_conversations: ["c7", "c8"].map((conversation_id) => ({ conversation_id, machine_id: "desk" })) }));
    });
    await draw();
    await open();
    expect(ids("Chat")).toEqual([8, 7, 1, 2, 3]);
    checkDraft();
  });

  it("uses the owner's reordered pins without promoting unpinned directions or changing Agent pins", async () => {
    chats = sequence(10).map(chat);
    sessions.push(...sequence(7).map(agent));
    getState().pins = { sessions: ["desk/a7"], spaces: [] };
    pinChats(["c8", "c9", "c6", "c4", "c7", "c3", "c10", "c8"]);
    Object.assign(getState().assistant!, { leaders: ["c1", "c7"], conversation_pins_orthogonal: true });
    localStorage.setItem(pinnedOrderKey(item.manager), JSON.stringify(["c1", "c7", "c4", "c6", "c9", "c3", "c10", "c7"]));
    await draw();
    await open();
    expect(ids("Chat")).toEqual([8, 7, 4, 6, 9]);
    expect(ids("Agent")).toEqual([7, 1, 2, 3, 4]);
    await more("Chat");
    expect(ids("Chat")).toEqual([3, 10, 1, 2, 5]);
    type(input(), "Chat-");
    expect(ids("Chat")).toEqual([8, 7, 4, 6, 9, 3, 10, 1, 2, 5]);
  });

  it.each([
    [0, [], [], []],
    [5, [], [1, 2, 3, 4, 5], []],
    [8, [7, 4], [7, 4, 1, 2, 3], [5, 6, 8]],
    [10, [9, 6, 4, 7, 3, 10, 8], [9, 6, 4, 7, 3], [10, 8, 1, 2, 5]],
  ] as [number, number[], number[], number[]][])("splits %i in sidebar order before searching the whole group", async (count, pins, first, rest) => {
    chats = sequence(count).reverse().map(chat);
    sessions.push(...sequence(count).reverse().map(agent));
    if (count) { chats.unshift(chat(count)); sessions.unshift(agent(count)); }
    pinChats(pins.map((n) => "c" + n));
    getState().pins = { sessions: pins.map((n) => "desk/a" + n), spaces: [] };
    await draw();
    await open();
    for (const group of ["Chat", "Agent"]) {
      expect(input()).toBeNull();
      expect(ids(group)).toEqual(first);
      await more(group);
      expect(ids(group)).toEqual(rest);
      expect(ids(group === "Chat" ? "Agent" : "Chat")).toEqual([]);
      type(input(), group + "-");
      expect(ids(group)).toEqual([...first, ...rest]);
      key("ArrowDown");
      key("Enter", { isComposing: true });
      key("Enter", { keyCode: 229 });
      expect(input().value).toBe(group + "-");
      key("Escape");
      expect(input().value).toBe("");
      expect(ids(group)).toEqual(rest);
      key("Escape");
      expect(input()).toBeNull();
      expect(ids(group)).toEqual(first);
      expect(button("More Agents")).toBeTruthy();
      expect(draft().value).toBe("Keep this");
    }
    expect(posts).toEqual([]);
    expect(handOffs.snapshot()).toHaveLength(0);
  });

  it.each(["Chat", "Agent"])("keeps the remembered 13th %s visible and submits it without replacing fifth", async (group) => {
    chats = sequence(13).map(chat);
    sessions.push(...sequence(13).map(agent));
    Object.assign(getState(), { features: ["sessions_list", "sessions_lookup"], sessions: { desk: sessions.slice(0, 3) } });
    const sid = group === "Chat" ? "c13" : "a13";
    rememberInboxHandOff(item, (group === "Chat" ? "conversation:" : "agent:") + "desk/" + sid);
    await draw();
    expect(destination().textContent).toContain(group + "-13");
    await open();
    expect(ids(group)).toEqual(sequence(5));
    await more(group);
    expect(ids(group)).toEqual(sequence(13).slice(5));
    expect(rows().at(-1)?.getAttribute("aria-checked")).toBe("true");
    await back();
    if (bar) await click(destination() as HTMLElement);
    expect(destination().textContent).toContain(group + "-13");
    expect(posts).toEqual([]);
    await submit();
    const send = !bar && group === "Agent" ? sendToSession : queueToSession;
    await vi.waitFor(() => expect(send).toHaveBeenCalledWith("desk", sid, expect.objectContaining({ text: expect.stringContaining("Keep this") })));
    expect(send).toHaveBeenCalledOnce();
    expect(reads.some((u) => u.searchParams.has("cursor"))).toBe(true);
  });

  it("loads the full list on demand and keeps an Agent search pick outside the five", async () => {
    sessions.push(...sequence(14).map(agent));
    sessions[12].last_text = "Important milestone";
    Object.assign(getState(), { features: ["sessions_list"], sessions: { desk: sessions.slice(0, 3) }, pins: { sessions: ["desk/a14"], spaces: [] } });
    await draw();
    if (bar) expect(reads).toHaveLength(0);
    await open();
    expect(ids("Agent")).toEqual([14, 1, 2, 3, 4]);
    await more("Agent");
    type(input(), "milestone");
    expect(ids("Agent")).toEqual([13]);
    await click(rows()[0]);
    expect(destination().textContent).toContain("Agent-13");
    await open();
    expect(ids("Agent")).toEqual([14, 1, 2, 3, 4]);
    expect(draft().value).toBe("Keep this");
    expect(posts).toEqual([]);
    expect(handOffs.snapshot()).toHaveLength(0);
  });

  it("finds readable archives missing from the active collection without leaking other owners", async () => {
    getState().features = ["agent_session_archives"];
    sessions.push(...sequence(6).map(agent));
    const regular = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation((url, init) => String(url).endsWith("/sessions/archived")
      ? Promise.resolve(Response.json({ sessions: [agent(7), { ...agent(8), manager: "other" },
        { ...agent(9), capabilities: { read: false, send: true } }] })) : regular(url, init));
    await draw();
    await open();
    expect(ids("Agent")).toEqual([1, 2, 3, 4, 5]);
    await more("Agent");
    expect(ids("Agent")).toEqual([6]);
    type(input(), "Agent-");
    expect(ids("Agent")).toEqual(sequence(7));
    expect(rows().at(-1)?.disabled).toBe(true);
    expect(rows().at(-1)?.textContent).toContain("Archived");
    checkDraft();
  });

  it("uses origin for handoff eligibility regardless of selective Unread visibility", async () => {
    sessions.push({ ...agent(1), background_unread: true },
      { ...agent(2), agent_introduced: true, background_unread: false },
      { ...agent(3), is_subagent: true, background_unread: false });
    await draw();
    await open();
    expect(ids("Agent")).toEqual([1]);
  });

  it("only explains readable stopped, archived and read-only Agents, never selecting them", async () => {
    sessions.push({ ...agent(1), turn_error_kind: "stopped" }, { ...agent(2), archived: true },
      { ...agent(3), capabilities: { read: true, send: false } }, { ...agent(4), manager: "other" },
      { ...agent(5), hidden_by_directory: true }, { ...agent(6), assistant: true }, { ...agent(7), is_subagent: true },
      { ...agent(8), capabilities: { read: false, send: false } }, { ...agent(9), status: "offline" });
    getState().pins = { sessions: ["desk/a2", "desk/a1", "desk/a4"], spaces: [] };
    rememberInboxHandOff(item, "agent:desk/a1");
    await draw();
    expect(document.querySelector('[role="alert"]')?.textContent).toContain("Stopped");
    await submit();
    await open();
    expect(ids("Agent")).toEqual([2, 1]);
    await more("Agent");
    type(input(), "Agent-");
    expect(ids("Agent")).toEqual([2, 1, 3]);
    for (const [i, reason] of ["Archived", "Stopped", "Read-only"].entries()) {
      expect(rows()[i].disabled).toBe(true);
      expect(rows()[i].textContent).toContain(reason);
      await click(rows()[i]);
    }
    key("ArrowDown");
    key("Enter");
    expect(destination().textContent).toContain("Choose a destination");
    expect(posts).toEqual([]);
    expect(handOffs.snapshot()).toHaveLength(0);
  });

  it.each([
    [{ turn_error_kind: "stopped" }, "Stopped"],
    [{ capabilities: { read: true, send: true, stop_cause: "user" } }, "Stopped"],
    [{ capabilities: { read: true, send: true, stop_cause: "exit" } }, "Stopped"],
    [{ archived: true }, "Archived"],
    [{ capabilities: { read: true, send: false } }, "Read-only"],
    [{ manager: "other" }, "no longer available"],
  ] as const)("rechecks %o before delivery", async (change, reason) => {
    sessions.push(agent(1));
    getState().features = ["sessions_lookup"];
    await draw();
    await open();
    await click(button("Agent-1"));
    Object.assign(sessions[0], change);
    await submit();
    if (bar) await vi.waitFor(() => expect(handOffs.snapshot()[0]?.error).toContain(reason));
    else expect(document.body.textContent).toContain(reason);
    expect(posts).toEqual([]);
    expect(queueToSession).not.toHaveBeenCalled();
    expect(sendToSession).not.toHaveBeenCalled();
  });

  it("distinguishes an explicit stop from an idle cause on a writable live Agent", async () => {
    const row = (n: number, stop_cause: string) => ({ ...agent(n), capabilities: { read: true, send: true, stop_cause } });
    sessions.push(row(1, "user"), row(2, "idle"));
    getState().pins = { sessions: ["desk/a1"], spaces: [] };
    await draw();
    await open();
    await more("Agent");
    type(input(), "Agent-");
    expect(rows()[0].textContent).toContain("Stopped");
    expect(rows()[0].disabled).toBe(true);
    expect(rows()[1].disabled).toBe(false);
    if (bar) {
      key("ArrowDown");
      key("Enter");
    } else await click(rows()[1]);
    expect(destination().textContent).toContain("Agent-2");
    expect(posts).toEqual([]);
    expect(handOffs.snapshot()).toHaveLength(0);
  });

  it.each(["conversation", "agent"])("lets the user replace a failed %s lookup without sending to Main", async (kind) => {
    fail = kind === "conversation" ? "/inbox/" : "/sessions";
    if (kind === "agent") getState().features = ["sessions_list"];
    rememberInboxHandOff(item, kind + ":desk/old");
    await draw();
    expect(document.querySelector('[role="alert"]')?.textContent).toBeTruthy();
    await submit();
    expect(handOffs.snapshot()).toHaveLength(0);
    await open();
    await click(rows()[0]);
    expect(destination().textContent).toContain("Main chat");
    expect(document.querySelector('[role="alert"]')).toBeNull();
    expect(posts).toEqual([]);
    expect(draft().value).toBe("Keep this");
  });
});

describe("Look into it from an Inbox row", () => {
  const ask = { id: "background", title: "Look into it", ask: "Check this" };
  beforeEach(() => {
    sessions.push(...sequence(13).map(agent));
    Object.assign(getState(), { features: ["sessions_list", "sessions_lookup"], sessions: { desk: sessions.slice(0, 3) } });
  });

  it("still queues Main without requesting any sessions when nothing was remembered", async () => {
    await queueRowHandOff(item, ask);
    expect(handOffs.snapshot()[0].target).toEqual({ kind: "main" });
    expect(reads).toEqual([]);
  });

  it("checks the legacy collection again when a cached Agent was removed", async () => {
    getState().features = [];
    rememberInboxHandOff(item, "agent:desk/a1");
    sessions.shift();
    await expect(queueRowHandOff(item, ask)).rejects.toThrow();
    expect(reads[0].searchParams.get("machine_id")).toBe("desk");
    expect(handOffs.snapshot()).toEqual([]);
  });

  it("refreshes paged rows if an older hub lacks exact lookup", async () => {
    getState().features = ["sessions_list"];
    rememberInboxHandOff(item, "agent:desk/a13");
    await queueRowHandOff(item, ask);
    expect(reads.some((u) => u.searchParams.has("cursor"))).toBe(true);
    expect(handOffs.snapshot()[0].target).toMatchObject({ kind: "agent", session_id: "a13" });
  });

  it("looks up just the 13th Agent by machine and session, then refuses a stop during Undo", async () => {
    rememberInboxHandOff(item, "agent:desk/a13");
    await queueRowHandOff(item, ask);
    expect(reads).toHaveLength(1);
    expect(Object.fromEntries(reads[0].searchParams)).toMatchObject({ machine_id: "desk", session_id: "a13" });
    expect(handOffs.snapshot()[0].target).toMatchObject({ kind: "agent", machine_id: "desk", session_id: "a13", title: "Agent-13" });
    sessions[12].turn_error_kind = "stopped";
    handOffs.view(handOffs.snapshot()[0].id);
    await vi.waitFor(() => expect(handOffs.snapshot()[0]?.error).toBe("Stopped"));
    expect(posts).toEqual([]);
    expect(queueToSession).not.toHaveBeenCalled();
  });

  it.each(["missing", "failed", "wrong owner", "archived"])("never substitutes Main on a %s lookup", async (why) => {
    rememberInboxHandOff(item, "agent:desk/a13");
    if (why === "missing") sessions.pop();
    if (why === "failed") fail = "/sessions";
    if (why === "wrong owner") sessions[12].manager = "other";
    if (why === "archived") sessions[12].archived = true;
    await expect(queueRowHandOff(item, ask)).rejects.toThrow();
    expect(handOffs.snapshot()).toEqual([]);
    expect(posts).toEqual([]);
  });
});
