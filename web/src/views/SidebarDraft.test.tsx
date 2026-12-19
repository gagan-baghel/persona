// @vitest-environment jsdom
// A conversation with words left unsent in its box says so in the sidebar (#5568): "Draft:" and the words, once you are
// not in it; sending or clearing the box takes it away; whitespace alone is no draft. A Persona chat's row says it under
// its title; an Agent's row is one line, so its draft is in its hover card, in place of what it last said, and the main
// chat (the home icon beside the assistant's head) has it in its hover card too.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  // a mouse: rows open their hover card (SidebarRowHover); a phone's drawer and every other query stay off
  window.matchMedia = ((query: string) => ({ matches: query === "(hover: hover) and (pointer: fine)", media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
// every render of a SessionRow reads its left draft once: counted per session
const draftReads = vi.hoisted(() => new Map<string, number>());
vi.mock("../lib/drafts", async (load) => {
  const real = await load<typeof import("../lib/drafts")>();
  return {
    ...real,
    useLeftDraft: (key: string | null) => {
      if (key) draftReads.set(key, (draftReads.get(key) ?? 0) + 1);
      return real.useLeftDraft(key);
    },
  };
});
import { addQuote, setQuotes } from "../lib/drafts";
import { refresh, reset } from "../lib/store";
import type { Machine, Session } from "../lib/types";
import { Composer } from "./shell/chat/Composer";
import { PersonaRow, Sidebar } from "./shell/navigation/Sidebar";
import { SidebarRowHoverHost } from "./SidebarRowHover";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const machines: Machine[] = [{ id: "mac", name: "MacBook", online: true }, { id: "hub", name: "Hub", online: true }];
// two Persona chats (their rows draw a draft under the title) and an Agent (one line: its draft is in its hover card)
const chat = (session_id: string, title: string, extra: Partial<Session> = {}): Session => ({ machine_id: "hub", session_id, title, cwd: "/persona", status: "idle", state: "idle", assistant: true, origin: "user", updated_at: "2026-05-01T10:00:00Z", ...extra });
const conversations: Session[] = [
  chat("main", "Persona"),
  chat("s1", "补齐网络层的单元测试"),
  chat("s2", "整理发布说明", { state: "unread", updated_at: "2026-05-01T09:00:00Z" }),
];
const agent: Session = { machine_id: "mac", session_id: "a1", title: "跑一遍集成测试", cwd: "/code", status: "idle", state: "unread", last_text: "发布说明整理好了" };
const answers: Record<string, unknown> = {
  "/api/v1/assistant": { machine_id: "hub", online: true, main: "main", conversations },
  "/api/v1/sessions": { sessions: [...conversations, agent] },
  "/api/v1/machines": { machines },
};

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  localStorage.clear();
  setQuotes("hub/s1", []);
  setQuotes("hub/s2", []);
  vi.stubGlobal("fetch", vi.fn((url: string) => Promise.resolve(new Response(JSON.stringify(answers[new URL(url, "http://x").pathname] ?? {}), { headers: { "Content-Type": "application/json" } }))));
  history.replaceState(null, "", "/");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  vi.unstubAllGlobals();
});

const sent: string[] = [];
// the sidebar, with the conversation `sid` open beside it (its box) or none; `box`: a box on screen for another one
// than the open page's (a side panel, the pane under a lit tab row)
const show = async (sid?: string, box = sid) => {
  act(() =>
    root.render(
      <>
        <Sidebar route={sid ? { name: "persona", sid } : { name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />
        {box && <Composer draftKey={`hub/${box}`} placeholder="" onSend={async (m) => (sent.push(m.text), true)} />}
        <SidebarRowHoverHost />
      </>,
    ),
  );
  await flush();
};
const typeInto = (text: string) =>
  act(() => {
    const el = host.querySelector("textarea")!;
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, text);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
// past the box's 250 ms save
const settle = () => act(() => new Promise((r) => setTimeout(r, 300)));
const row = (sid: string) => host.querySelector<HTMLAnchorElement>(`[data-sidebar-rows] a[href$="/persona/${sid}"]`)!;
const draftOf = (sid: string) => row(sid).querySelector("[data-draft]")?.textContent;
const lineOf = (sid: string) => row(sid).querySelector("[data-row-line]")?.textContent;
/** What the row's hover card says under its title (SidebarRowHover): a mouse rests on the row past the card's dwell. */
async function hoverCardOf(target: HTMLElement) {
  // jsdom lays nothing out: the card opens only beside a row with a height
  const box = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ top: 100, bottom: 128, height: 28, left: 0, right: 260, width: 260, x: 0, y: 100, toJSON() {} } as DOMRect);
  vi.useFakeTimers();
  try {
    act(() => void target.dispatchEvent(new PointerEvent("pointerover", { pointerType: "mouse", bubbles: true, relatedTarget: document.body })));
    await act(async () => { vi.advanceTimersByTime(250); });
    await act(async () => { await vi.dynamicImportSettled(); });
    return document.querySelector("[data-sidebar-row-hover-card] [data-sidebar-hover-preview]")?.textContent;
  } finally {
    vi.useRealTimers();
    box.mockRestore();
  }
}

describe("a sidebar row with an unsent draft (#5568)", () => {
  it("shows nothing while you type in it, and the draft once you leave", async () => {
    await act(() => refresh());
    await show("s1");
    typeInto("先把网络层的测试\n跑一遍");
    await settle();
    expect(localStorage.getItem("draft:hub/s1")).toBe("先把网络层的测试\n跑一遍");
    expect(draftOf("s1")).toBeUndefined();

    await show("s2");
    expect(draftOf("s1")).toBe("草稿：先把网络层的测试 跑一遍");
    expect(row("s1").querySelector("[data-draft] .text-status-needs-ink")?.textContent).toBe("草稿：");
    expect(draftOf("s2")).toBeUndefined();
  });

  it("is the row's line under its title, and is still there after a reload", async () => {
    localStorage.setItem("draft:hub/s2", "这段再改改");
    await act(() => refresh());
    await show();
    expect(lineOf("s2")).toBe("草稿：这段再改改");
  });

  it("keeps an Agent's row one line and says it in the row's hover card, in place of what it last said", async () => {
    localStorage.setItem("draft:mac/a1", "这段再改改");
    await act(() => refresh());
    await show();
    const agentRow = host.querySelector<HTMLAnchorElement>('[data-sidebar-rows] a[href="/s/mac/a1"]')!;
    expect(agentRow.querySelector("[data-row-line]")).toBeNull();
    expect(agentRow.textContent).not.toContain("这段再改改");
    expect(agentRow.textContent).not.toContain("发布说明整理好了");
    expect(await hoverCardOf(agentRow)).toBe("草稿：这段再改改");
  });

  it("goes when the box is cleared", async () => {
    localStorage.setItem("draft:hub/s1", "写到一半");
    await act(() => refresh());
    await show("s2");
    expect(draftOf("s1")).toBe("草稿：写到一半");
    await show("s1");
    expect(host.querySelector("textarea")!.value).toBe("写到一半");
    typeInto("");
    await show("s2");
    expect(draftOf("s1")).toBeUndefined();
    expect(localStorage.getItem("draft:hub/s1")).toBeNull();
  });

  it("goes when the words are sent", async () => {
    localStorage.setItem("draft:hub/s1", "发出去吧");
    await act(() => refresh());
    await show("s2");
    expect(draftOf("s1")).toBe("草稿：发出去吧");
    await show("s1");
    await act(async () => host.querySelector<HTMLButtonElement>('button[aria-label="发送"]')!.click());
    expect(sent.at(-1)).toBe("发出去吧");
    await show("s2");
    expect(draftOf("s1")).toBeUndefined();
  });

  it("does not re-render the list while you type", async () => {
    await act(() => refresh());
    await show("s1");
    draftReads.clear();
    typeInto("一个字");
    await settle();
    typeInto("一个字一个字");
    await settle();
    expect(localStorage.getItem("draft:hub/s1")).toBe("一个字一个字");
    expect(draftReads.get("hub/s1") ?? 0).toBe(0);
    expect(draftReads.get("hub/s2") ?? 0).toBe(0);
  });

  it("is not there for whitespace alone", async () => {
    await act(() => refresh());
    await show("s1");
    typeInto("  \n\t ");
    await show("s2");
    expect(localStorage.getItem("draft:hub/s1")).toBeNull(); // a whitespace-only draft is not saved (#32761)
    expect(draftOf("s1")).toBeUndefined();
  });

  it("is not there while the conversation's box is on screen, lit row or not", async () => {
    localStorage.setItem("draft:hub/s1", "写到一半");
    await act(() => refresh());
    await show(undefined, "s1");
    expect(row("s1").getAttribute("aria-current")).toBeNull();
    expect(draftOf("s1")).toBeUndefined();
    await show();
    expect(draftOf("s1")).toBe("草稿：写到一半");
  });

  it("says just 草稿 when only a quote waits", async () => {
    await act(() => refresh());
    await show("s2");
    act(() => void addQuote("hub/s1", { text: "引用的一段话" }));
    expect(draftOf("s1")).toBe("草稿");
    act(() => setQuotes("hub/s1", []));
    expect(draftOf("s1")).toBeUndefined();
  });
});

describe("Persona's main chat with an unsent draft (#5568)", () => {
  const main: Session = { machine_id: "hub", session_id: "main", title: "Persona", cwd: "/", status: "idle", state: "idle", assistant: true };
  const props = { go: () => () => {}, main };
  const mainChat = () => host.querySelector<HTMLAnchorElement>(`a[aria-description="Persona 主对话"]`)!;

  // the main chat is an icon beside the assistant's head: it draws no line of words, its hover card says the draft
  it("says it in Main chat's hover card when the main conversation is not open", async () => {
    localStorage.setItem("draft:hub/main", "明天的日程帮我排一下");
    act(() => root.render(<><aside data-sidebar-root><PersonaRow {...props} active={false} /></aside><SidebarRowHoverHost /></>));
    expect(mainChat().getAttribute("aria-label")).toBe("主对话");
    expect(host.querySelector("[data-draft]")).toBeNull();
    expect(await hoverCardOf(mainChat())).toBe("草稿：明天的日程帮我排一下");
  });

  it("draws nothing for it on the icon while the main conversation is open", () => {
    localStorage.setItem("draft:hub/main", "明天的日程帮我排一下");
    act(() => root.render(<><aside data-sidebar-root><PersonaRow {...props} active /></aside><Composer draftKey="hub/main" placeholder="" onSend={async () => true} /></>));
    expect(host.querySelector("[data-draft]")).toBeNull();
    expect(mainChat().textContent).not.toContain("明天的日程帮我排一下");
  });
});
