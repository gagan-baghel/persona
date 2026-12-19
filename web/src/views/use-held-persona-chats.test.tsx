// @vitest-environment jsdom
// The Persona chats block held still under the pointer (the user, 2026-12-11): the order keeps the times and kinds it
// had when the hold began, rows show what they are now, a new chat waits unless it is the open one.
import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import type { AgentMutes } from "../lib/agent-groups";
import { groupPreview } from "../lib/conversation-groups";
import { resetSidebarTimeSort, setSidebarTimeSort } from "../lib/sidebar-time-sort";
import type { AssistantInfo, Session } from "../lib/types";
import { personaChatOrder } from "./sidebar-persona-order";
import { useHeldPersonaChats, type HeldPersonaChats } from "./use-held-persona-chats";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement, root: Root;
beforeEach(() => {
  localStorage.clear();
  resetSidebarTimeSort();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetSidebarTimeSort();
});

const chat = (id: string, minute: number, over: Partial<Session> = {}): Session => ({
  machine_id: "hub", session_id: id, title: id, cwd: "/", status: "idle", state: "idle", assistant: true,
  updated_at: `2026-12-11T10:${String(minute).padStart(2, "0")}:00Z`, ...over,
} as Session);
const assistant = { machine_id: "hub", main: "main", conversations: [] } satisfies AssistantInfo;
const mutes: AgentMutes = { spaces: [], sessions: [] };

function Held({ chats, frozen, open, running, out }: { chats: Session[]; frozen: boolean; open?: string; running?: ReadonlySet<string>; out: { current: HeldPersonaChats } }) {
  out.current = useHeldPersonaChats(chats, frozen, mutes, open, running);
  return null;
}

function order(chats: Session[], frozen: boolean, open?: string, o: { running?: ReadonlySet<string>; recentCount?: number; conversationOrder?: string[] } = {}) {
  const out = { current: { conversations: [] } as HeldPersonaChats };
  act(() => root.render(createElement(Held, { chats, frozen, open, running: o.running, out })));
  const info = o.conversationOrder ? { ...assistant, conversation_order: o.conversationOrder } : assistant;
  const plan = personaChatOrder({ assistant: info, conversations: out.current.conversations, preview: groupPreview(info), recentCount: o.recentCount ?? 5, mutes, treeRunningIds: o.running, timeOf: out.current.timeOf, kindOf: out.current.kindOf, compareRecent: out.current.compare }).plan;
  return { waiting: plan.waiting, recent: plan.recent, ids: [...plan.waiting, ...plan.recent].map((c) => c.session_id) };
}

describe("useHeldPersonaChats", () => {
  it("keeps the order under the pointer while rows update in place, and takes the latest order once let go", () => {
    expect(order([chat("a", 3), chat("b", 2), chat("c", 1)], false).ids).toEqual(["a", "b", "c"]);
    // c gets a newer reply and b comes to need the user: nothing moves while held, but the rows are the new ones
    const now = [chat("a", 3), chat("b", 2, { state: "needs_you" }), chat("c", 9, { title: "c renamed" })];
    const held = order(now, true);
    expect(held.ids).toEqual(["a", "b", "c"]);
    expect(held.recent.find((c) => c.session_id === "c")?.title).toBe("c renamed");
    expect(held.recent.find((c) => c.session_id === "b")?.state).toBe("needs_you");
    // released: b goes up to 等你回复 and c to the top of Recent
    const free = order(now, false);
    expect(free.waiting.map((c) => c.session_id)).toEqual(["b"]);
    expect(free.recent.map((c) => c.session_id)).toEqual(["c", "a"]);
  });

  it("holds a new chat back until let go, unless it is the open one, and drops a gone one at once", () => {
    order([chat("a", 3), chat("b", 2)], false);
    expect(order([chat("new", 9), chat("a", 3), chat("b", 2)], true).ids).toEqual(["a", "b"]);
    expect(order([chat("new", 9), chat("a", 3)], true).ids).toEqual(["a"]);
    expect(order([chat("new", 9), chat("a", 3)], false).ids).toEqual(["new", "a"]);
    // the chat just opened (New chat) is drawn at once, the hold starting again from it
    order([chat("a", 3), chat("b", 2)], false);
    expect(order([chat("mine", 9), chat("a", 3), chat("b", 2)], true, "mine").ids).toEqual(["mine", "a", "b"]);
    expect(order([chat("mine", 9), chat("a", 3), chat("b", 10)], true, "mine").ids).toEqual(["mine", "a", "b"]);
  });

  it("reads a chat whose conversation tree runs as at work, as of the hold", () => {
    const chats = [chat("a", 3), chat("b", 2), chat("c", 1)];
    // Recent shows one chat, plus the ones at work: c's tree runs, so c is shown past the count
    expect(order(chats, false, undefined, { running: new Set(["c"]), recentCount: 1 }).ids).toEqual(["a", "c"]);
    // c's tree stops while held: c keeps its place until let go
    expect(order(chats, true, undefined, { running: new Set(), recentCount: 1 }).ids).toEqual(["a", "c"]);
    expect(order(chats, false, undefined, { running: new Set(), recentCount: 1 }).ids).toEqual(["a"]);
  });

  it("never freezes an empty initial conversation list while the pointer rests over the sidebar during load", () => {
    expect(order([], true).ids).toEqual([]);
    expect(order([chat("a", 3), chat("b", 2)], true).ids).toEqual(["a", "b"]);
  });

  it("keeps cross-bucket descending order with unread chats first and intra-bucket stability despite stale conversation_order (#35503)", () => {
    setSidebarTimeSort("hour");
    const chats = [
      chat("old-dec15", 0, { updated_at: "2026-12-15T10:00:00Z" }),
      chat("mid-dec18", 0, { updated_at: "2026-12-18T15:08:00Z" }),
      chat("unread-dec18", 0, { updated_at: "2026-12-18T17:28:00Z", state: "unread", status: "done" }),
    ];
    expect(order(chats, false, undefined, { conversationOrder: ["old-dec15", "mid-dec18"] }).ids)
      .toEqual(["unread-dec18", "mid-dec18", "old-dec15"]);

    // Same-hour update to mid-dec18 stays below unread-dec18 and never swaps back to stale order.
    const sameBucket = [
      chats[0]!,
      chat("mid-dec18", 0, { updated_at: "2026-12-18T15:55:00Z" }),
      chats[2]!,
    ];
    expect(order(sameBucket, false, undefined, { conversationOrder: ["old-dec15", "mid-dec18"] }).ids)
      .toEqual(["unread-dec18", "mid-dec18", "old-dec15"]);
  });
});
