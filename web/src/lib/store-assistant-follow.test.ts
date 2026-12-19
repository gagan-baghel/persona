import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { recentConversations } from "./conversation-origins";
import { chooseManager } from "./manager-choice";
import { applyCompleteSessions, connect, getState, refreshAssistant, reset } from "./store";
import type { Session } from "./types";

// #9049: on a socket in list mode the hub sends hints only, so the assistant's conversations (the Persona sidebar, All
// chats) must follow the rows the list reads after a hint, or a conversation read mid-turn keeps spinning.

class Socket {
  static OPEN = 1;
  static last: Socket;
  readyState = 1;
  onopen?: () => void;
  onmessage?: (event: { data: string }) => void;
  constructor(public url: string) { Socket.last = this; }
  send() {}
  close() { this.readyState = 3; }
  push(value: unknown) { this.onmessage?.({ data: JSON.stringify(value) }); }
}

const row = (id: string, extra: Partial<Session> = {}): Session => ({ machine_id: "hub", session_id: id, title: id, cwd: "/home/me/.persona/assistant", status: "idle", state: "idle", updated_at: "2026-11-16T05:00:00Z", ...extra });
const working = (id: string, extra: Partial<Session> = {}) => row(id, { status: "working", state: "working", assistant: true, ...extra });
let changed: Session[];
let baseline: Session[]; // the first-page answer a readFirst / rebaseline reads
let expired: boolean; // the next delta read answers 409 revision_expired once
let conversations: Session[];
let assistantManager: string | undefined;
let assistantReads: number;
let assistantFails: number; // the next reads of /assistant that answer 503
let assistantHeld: Promise<void> | null; // the next read of /assistant answers once this settles, with what it read when asked
let answerExtra: Record<string, unknown>; // more fields of every /assistant answer (its manager, its sidebar total)

beforeEach(() => {
  vi.useFakeTimers();
  changed = [];
  baseline = [];
  expired = false;
  assistantManager = undefined;
  assistantReads = 0;
  assistantFails = 0;
  assistantHeld = null;
  answerExtra = {};
  conversations = [working("main"), working("leader", { turn_error: "API Error: 503", turn_error_kind: "server" })];
  vi.stubGlobal("WebSocket", Socket);
  vi.stubGlobal("location", { protocol: "http:", host: "demo" });
  vi.stubGlobal("localStorage", { getItem: () => "demo-token" });
  vi.stubGlobal("window", { setTimeout, clearTimeout });
  vi.stubGlobal("fetch", vi.fn(async (path: string) => {
    const url = new URL(path, "http://demo");
    if (url.pathname === "/api/v1/assistant") {
      assistantReads++;
      if (assistantFails > 0 && assistantFails--) return Response.json({ error: "database down" }, { status: 503 });
      const answer = Response.json({ machine_id: "hub", ...(assistantManager ? { manager: assistantManager } : {}), main: "main", background_supervisor: "bg", conversations, ...answerExtra });
      const held = assistantHeld;
      assistantHeld = null;
      if (held) await held;
      return answer;
    }
    if (url.pathname === "/api/v1/sessions") {
      if (url.searchParams.has("counts")) return Response.json({ total: 3, machine: { hub: 3 }, project: {}, group: {}, state: {}, revision: "r1" });
      if (url.searchParams.has("since")) {
        if (expired) {
          expired = false;
          return new Response(JSON.stringify({ code: "revision_expired", error: "expired" }), { status: 409 });
        }
        return Response.json({ sessions: changed, remove: [], total: 3, has_more: false, revision: "r2" });
      }
      return Response.json({ sessions: baseline, remove: [], total: baseline.length || 3, has_more: false, revision: "r1" });
    }
    return Response.json({});
  }));
});
afterEach(() => { reset(); vi.useRealTimers(); vi.unstubAllGlobals(); });
const settle = () => vi.advanceTimersByTimeAsync(0);
const conversation = (id: string) => getState().assistant?.conversations.find((c) => c.session_id === id);
/** What the sidebar's Recent lists (views/shell/navigation/Sidebar.tsx), by id. */
const recent = () => {
  const a = getState().assistant;
  return recentConversations(a?.conversations ?? [], a?.main, a?.leaders ?? [], a?.background_supervisor).map((c) => c.session_id);
};
const kept = (id: string) => getState().sessions.hub?.find((s) => s.session_id === id);

async function connectAndSettle(features = ["sessions_list", "sessions_lookup"]) {
  connect();
  Socket.last.push({ type: "hello", features });
  await settle();
  await settle();
  expect(conversation("leader")?.state).toBe("working");
  expect(assistantReads).toBe(2); // One read at connect and one after hello.
  assistantReads = 0; // Count the reads triggered by subsequent events separately from startup.
}

describe("the hub's sidebar total", () => {
  // A total the held chats (main and leader) cover; one above them reads the answer again (#31841, below).
  it("takes live changes, including zero, without reloading the snapshot", async () => {
    await connectAndSettle();
    for (const count of [2, 1, 2, 1, 2, 0]) {
      Socket.last.push({ type: "assistant_settings", manager: "assistant", sidebar: { unarchived_chat_count: count } });
      await settle();
      expect(getState().assistant?.sidebar?.unarchived_chat_count).toBe(count);
    }
    expect(assistantReads).toBe(0);
  });
  it("keeps a live total over an older assistant request that finishes later", async () => {
    await connectAndSettle();
    let release!: () => void;
    assistantHeld = new Promise<void>((resolve) => { release = resolve; });
    const pending = refreshAssistant();
    await settle();
    Socket.last.push({ type: "assistant_settings", manager: "assistant", sidebar: { unarchived_chat_count: 0 } });
    release();
    await pending;
    expect(getState().assistant?.sidebar?.unarchived_chat_count).toBe(0);
  });
  it("keeps a count pushed before the first assistant response arrives", async () => {
    reset();
    let release!: () => void;
    assistantHeld = new Promise<void>((resolve) => { release = resolve; });
    connect();
    await settle();
    Socket.last.push({ type: "assistant_settings", manager: "assistant", sidebar: { unarchived_chat_count: 7 } });
    release();
    await settle();
    await settle();
    expect(getState().assistant?.sidebar?.unarchived_chat_count).toBe(7);
  });
  it("ignores another manager and invalid totals", async () => {
    await connectAndSettle();
    for (const [manager, count] of [["other", 5], ["assistant", -1], ["assistant", 0.5], ["assistant", "2"], ["assistant", null]]) {
      Socket.last.push({ type: "assistant_settings", manager, sidebar: { unarchived_chat_count: count } });
    }
    await settle();
    expect(getState().assistant?.sidebar).toBeUndefined();
    expect(assistantReads).toBe(0);
  });
});

describe("the assistant's conversations follow the list (#9049)", () => {
  it("a conversation read mid-turn shows finished once a hint's read says its turn ended", async () => {
    await connectAndSettle();
    changed = [row("leader", { assistant: true, waiting: false, last_text: "Done." })];
    Socket.last.push({ type: "sessions_list", revision: "r2" });
    await settle();
    await settle();
    expect(conversation("leader")).toMatchObject({ state: "idle", status: "idle", last_text: "Done." });
    // a summary row says "none" by leaving a marker out: the failed turn before is no longer this one's
    expect(conversation("leader")?.turn_error).toBeUndefined();
    expect(conversation("leader")?.turn_error_kind).toBeUndefined();
    expect(conversation("main")?.state).toBe("working"); // not in the change: as it was
    expect(assistantReads).toBe(0); // a listed conversation's change is laid over it: the assistant is not read again
  });

  it("the detail kept of a conversation takes the change and keeps what a summary never carries", async () => {
    await connectAndSettle();
    applyCompleteSessions([working("leader", { queued: ["next"], background: [{ id: "bg", kind: "shell", description: "watch" }] }), row("agent", { state: "working", status: "working" })]);
    changed = [row("leader", { assistant: true, waiting: false }), row("agent", { waiting: false })];
    Socket.last.push({ type: "sessions_list", revision: "r2" });
    await settle();
    await settle();
    expect(kept("leader")).toMatchObject({ state: "idle", queued: ["next"], background: [{ id: "bg" }] });
    // an Agent's kept detail is not the assistant's: its own chat reads it (summaries never replace a chat's detail)
    expect(kept("agent")?.state).toBe("working");
  });

  it("rows of another machine or not among the conversations change nothing", async () => {
    await connectAndSettle();
    const before = getState().assistant;
    changed = [row("leader", { machine_id: "laptop", waiting: false }), row("stranger", { waiting: false }),
      // an assistant conversation of another machine's, and a new Agent: neither is this assistant's to read about
      row("elsewhere", { machine_id: "laptop", assistant: true, origin: "lark_agent", waiting: false }),
      row("agent", { assistant: false, waiting: false })];
    Socket.last.push({ type: "sessions_list", revision: "r2" });
    await settle();
    await settle();
    expect(getState().assistant).toBe(before);
    expect(assistantReads).toBe(0);
  });
});

// #10190: a conversation another client makes while the page is open (an integration's POST
// /api/v1/assistant/conversations, a chat started on the phone) reaches Recent without a reload. The list's row of it has
// the assistant read again, once for the conversation, and the answer brings it with everything it gives one.
describe("a conversation made elsewhere comes into Recent (#10190)", () => {
  const lark = (extra: Partial<Session> = {}) => row("lark", { assistant: true, origin: "lark_agent", manager: "m-1", updated_at: "2026-11-16T05:01:00Z", ...extra });

  /** A hint and the list's read after it; past the 2 s window the last read opened, so each hint reads. */
  async function hint(revision: string) {
    Socket.last.push({ type: "sessions_list", revision });
    await vi.advanceTimersByTimeAsync(2_000);
    await settle();
    await settle();
  }

  it("an integration's new conversation has the assistant read again and shows in Recent", async () => {
    await connectAndSettle();
    expect(recent()).toEqual(["leader"]);
    // the hub knows it now: the next answer lists it, with what the list's row lacks (its whole detail)
    conversations = [...conversations, lark({ title: "Weekly report", queued: ["next"] })];
    changed = [lark({ title: "Weekly report", waiting: false })];
    await hint("r2");
    expect(assistantReads).toBe(1);
    expect(recent()).toEqual(["lark", "leader"]);
    expect(conversation("lark")).toMatchObject({ title: "Weekly report", origin: "lark_agent", manager: "m-1", queued: ["next"] });
  });

  // review of #10199: the hub can list a new conversation a moment after its row comes
  it("asks again at its next rows while the answer does not list it, three reads in all", async () => {
    await connectAndSettle();
    for (const [i, reads] of [[2, 1], [3, 2], [4, 3], [5, 3], [6, 3]]) {
      changed = [lark({ state: i % 2 ? "working" : "idle", status: i % 2 ? "working" : "idle", waiting: false })];
      await hint(`r${i}`);
      expect(assistantReads).toBe(reads);
    }
    expect(recent()).toEqual(["leader"]);
  });

  it("once the answer lists it, its later rows read nothing more", async () => {
    await connectAndSettle();
    conversations = [...conversations, lark()];
    changed = [lark({ waiting: false })];
    await hint("r2");
    expect(assistantReads).toBe(1);
    expect(recent()).toEqual(["lark", "leader"]);
    changed = [lark({ state: "working", status: "working", waiting: false })];
    await hint("r3");
    expect(assistantReads).toBe(1);
  });

  // review of #10199: a row that comes while the read is on its way is newer than that read's answer
  it("a row of it that comes while its read is on its way has it read again: archived meanwhile, it leaves Recent", async () => {
    await connectAndSettle();
    conversations = [...conversations, lark()];
    let release!: () => void;
    assistantHeld = new Promise<void>((r) => (release = r));
    changed = [lark({ waiting: false })];
    await hint("r2"); // its read waits, with the conversation as the hub had it then
    expect(assistantReads).toBe(1);
    conversations = conversations.map((c) => (c.session_id === "lark" ? { ...c, archived: true } : c));
    changed = [lark({ archived: true, waiting: false })];
    await hint("r3"); // archived on another device
    expect(assistantReads).toBe(1);
    release();
    await settle();
    await settle();
    await settle();
    expect(assistantReads).toBe(2);
    expect(recent()).toEqual(["leader"]);
  });

  // review of #10199: the once-for-each guard was one for every manager's page, and for a read that failed
  it("one whose read failed is asked about again at its next row", async () => {
    await connectAndSettle();
    assistantFails = 1;
    conversations = [...conversations, lark()];
    changed = [lark({ waiting: false })];
    await hint("r2");
    expect(assistantReads).toBe(1);
    expect(recent()).toEqual(["leader"]);
    changed = [lark({ state: "working", status: "working", waiting: false })];
    await hint("r3");
    expect(assistantReads).toBe(2);
    expect(recent()).toEqual(["lark", "leader"]);
  });

  it("one whose answer was not taken (a later one was in place) is asked about again at its next row", async () => {
    await connectAndSettle();
    let release!: () => void;
    assistantHeld = new Promise<void>((r) => (release = r));
    changed = [lark({ waiting: false })];
    await hint("r2"); // its read waits
    expect(assistantReads).toBe(1);
    await refreshAssistant(); // a later read (a send, opening a chat) is answered first, before the hub listed it
    expect(assistantReads).toBe(2);
    release();
    await settle();
    await settle();
    expect(recent()).toEqual(["leader"]);
    conversations = [...conversations, lark()];
    changed = [lark({ state: "working", status: "working", waiting: false })];
    await hint("r3");
    expect(assistantReads).toBe(3);
    expect(recent()).toEqual(["lark", "leader"]);
  });

  it("another manager's page asks about it for its own answer", async () => {
    await connectAndSettle();
    changed = [lark({ waiting: false })]; // the default's page: its answer does not list it
    await hint("r2");
    expect(assistantReads).toBe(1);
    try {
      chooseManager("m-2"); // another manager's page, read before its hub listed the conversation
      await settle();
      await settle();
      expect(assistantReads).toBe(2);
      expect(recent()).toEqual(["leader"]);
      conversations = [...conversations, lark()];
      changed = [lark({ state: "working", status: "working", waiting: false })];
      await hint("r3");
      expect(assistantReads).toBe(3);
      expect(recent()).toEqual(["lark", "leader"]);
    } finally {
      chooseManager(null);
    }
  });

  it("the main conversation and the background supervisor read nothing and stay out of Recent", async () => {
    await connectAndSettle();
    changed = [row("main", { assistant: true, waiting: false }), row("bg", { assistant: true, origin: "task", waiting: false })];
    await hint("r2");
    expect(assistantReads).toBe(0);
    expect(recent()).toEqual(["leader"]);
  });

  it("a pushed new conversation does the same on a hub without the list (sessions_delta)", async () => {
    await connectAndSettle(["sessions_delta"]);
    // a listed conversation's change is laid over it
    Socket.last.push({ type: "sessions_delta", machine_id: "hub", upsert: [row("leader", { assistant: true })], remove: [] });
    await settle();
    expect(conversation("leader")?.state).toBe("idle");
    expect(assistantReads).toBe(0);
    // another machine's and an Agent's read nothing
    Socket.last.push({ type: "sessions_delta", machine_id: "laptop", upsert: [row("elsewhere", { machine_id: "laptop", assistant: true })], remove: [] });
    Socket.last.push({ type: "sessions_delta", machine_id: "hub", upsert: [row("agent", { assistant: false })], remove: [] });
    await settle();
    expect(assistantReads).toBe(0);
    conversations = [...conversations, lark()];
    Socket.last.push({ type: "sessions_delta", machine_id: "hub", upsert: [lark()], remove: [] });
    await settle();
    await settle();
    expect(assistantReads).toBe(1);
    expect(recent()).toEqual(["lark", "leader"]);
    Socket.last.push({ type: "sessions_delta", machine_id: "hub", upsert: [lark({ state: "working", status: "working" })], remove: [] });
    await settle();
    expect(assistantReads).toBe(1);
  });
});

// #31841: conversation_new opens a spawned conversation while the page is open. In summary mode the list can rebuild its
// first page (a 409 revision_expired rebaseline, a reconnect or the first read landing after /assistant); readFirst
// never emits a delta, so the baseline rows used to reach neither followConversations nor the /assistant re-read.
describe("a conversation a baseline readFirst brings is followed (#31841)", () => {
  const spawned = (id: string, extra: Partial<Session> = {}) =>
    row(id, { assistant: true, origin: "spawned", waiting: false, updated_at: "2026-12-14T10:00:00Z", ...extra });

  it("a rebaseline first page's same-machine new conversation is read into Recent", async () => {
    await connectAndSettle();
    conversations = [...conversations, spawned("new-spawn", { title: "New spawn" })];
    baseline = [spawned("new-spawn")];
    expired = true; // the hint's delta cursor is stale: the list clears and reads its first page again
    Socket.last.push({ type: "sessions_list", revision: "r2" });
    await vi.advanceTimersByTimeAsync(2_000);
    await settle();
    await settle();
    await settle();
    expect(assistantReads).toBe(1);
    expect(recent()).toEqual(["new-spawn", "leader"]);
  });

  it("follows a same-manager conversation created on another machine without opening the snapshot again for other managers", async () => {
    assistantManager = "assistant";
    await connectAndSettle();
    const remote = spawned("mac-spawn", { machine_id: "mac", manager: "assistant" });
    conversations = [...conversations, { ...remote, title: "Mac spawn" }];
    changed = [remote];
    Socket.last.push({ type: "sessions_list", revision: "r2" });
    await vi.advanceTimersByTimeAsync(2_000);
    await settle();
    await settle();
    expect(assistantReads).toBe(1);
    expect(recent()).toEqual(["mac-spawn", "leader"]);
    // A different manager's row on that machine is not this page's conversation.
    changed = [spawned("other-mgr", { machine_id: "mac", manager: "m-2" })];
    Socket.last.push({ type: "sessions_list", revision: "r3" });
    await vi.advanceTimersByTimeAsync(2_000);
    await settle();
    await settle();
    expect(assistantReads).toBe(1);
    expect(recent()).not.toContain("other-mgr");
  });

  it("follows a same-manager remote row on the legacy sessions_delta transport too", async () => {
    assistantManager = "assistant";
    await connectAndSettle(["sessions_delta"]);
    const remote = spawned("mac-delta", { machine_id: "mac", manager: "assistant" });
    conversations = [...conversations, { ...remote, title: "Mac delta" }];
    Socket.last.push({ type: "sessions_delta", machine_id: "mac", upsert: [remote], remove: [] });
    await settle();
    await settle();
    expect(assistantReads).toBe(1);
    expect(recent()).toEqual(["mac-delta", "leader"]);
  });

  it("a mixed remote push filters to the belonging row before asking or overlaying (#31841 round 2)", async () => {
    assistantManager = "assistant";
    // A same-manager remote conversation the held answer already lists: it opens the remote gate without asking.
    const listedGood = spawned("mac-listed", { machine_id: "mac", manager: "assistant", title: "Mac listed" });
    conversations = [...conversations, { ...listedGood }];
    await connectAndSettle(["sessions_delta"]);

    // One belonging new row + one non-belonging row reusing the held leader's id. Hold the /assistant re-read so the
    // buggy overlay cannot be restored by the answer landing before the assertion.
    let release!: () => void;
    assistantHeld = new Promise<void>((resolve) => { release = resolve; });
    const good = spawned("mac-new", { machine_id: "mac", manager: "assistant" });
    const hijack = row("leader", { machine_id: "mac", manager: "m-2", title: "Hijacked", assistant: true });
    Socket.last.push({ type: "sessions_delta", machine_id: "mac", upsert: [good, hijack], remove: [] });
    await settle();
    await settle();
    expect(assistantReads).toBe(1); // only the belonging new row asks
    // The held re-read has not landed yet, so a raw list.find overlay would already have overwritten leader here.
    expect(conversation("leader")).toMatchObject({ machine_id: "hub", title: "leader" });
    release();
    await settle();
    await settle();
    await settle();
    expect(conversation("leader")).toMatchObject({ machine_id: "hub", title: "leader" });

    // A row missing its own machine_id is stamped with the push envelope's machine before membership. The gate is
    // opened by the listed belonging row, so wrongly admitting the unstamped stranger would add one /assistant read.
    const readsBefore = assistantReads;
    const stranger = row("unstamped-stranger", { machine_id: "", assistant: true });
    Socket.last.push({ type: "sessions_delta", machine_id: "laptop", upsert: [listedGood, stranger], remove: [] });
    await settle();
    await settle();
    await settle();
    expect(assistantReads).toBe(readsBefore);
    expect(conversation("leader")).toMatchObject({ machine_id: "hub", title: "leader" });
  });
});

// #31841: a conversation the assistant opens with conversation_new can reach the hub's list without any list row of it
// reaching the page (the list's rows are its only other way in, #10190, and that way stops after three reads, takes only
// the assistant's own computer's rows, …). The hub's sidebar total counts it at once: a total above the chats the page
// holds says one is missing, and the page reads the assistant again, once for that total.
describe("a total above the chats the page holds reads them again (#31841)", () => {
  const spawned = (extra: Partial<Session> = {}) => row("spawned", { assistant: true, origin: "spawned", origin_ref: "leader", updated_at: "2026-11-16T05:02:00Z", ...extra });
  const total = (count: number) => Socket.last.push({ type: "assistant_settings", manager: "assistant", sidebar: { unarchived_chat_count: count } });
  // the hub's answer carries its manager and the total it counts from the chats it lists
  const answers = (count: number) => { answerExtra = { manager: "assistant", sidebar: { unarchived_chat_count: count } }; };
  beforeEach(() => answers(2));

  it("a conversation_new conversation no list row brought comes into Recent and the forward picker's chats", async () => {
    await connectAndSettle();
    expect(recent()).toEqual(["leader"]);
    conversations = [...conversations, spawned()];
    answers(3);
    total(3); // main, leader and the new one
    await settle();
    await settle();
    expect(assistantReads).toBe(1);
    expect(recent()).toEqual(["spawned", "leader"]);
    expect(conversation("spawned")).toMatchObject({ origin: "spawned", origin_ref: "leader" });
    expect(getState().assistant?.sidebar?.unarchived_chat_count).toBe(3);
    // the same total again (a reconnect's resend) and one the held chats already cover read nothing
    total(3);
    total(2);
    await settle();
    expect(assistantReads).toBe(1);
  });

  it("reads once for a total the answer still falls short of, and again only for a new total", async () => {
    await connectAndSettle();
    total(3); // the hub counts a chat its next answer does not list yet
    await settle();
    await settle();
    expect(assistantReads).toBe(1);
    expect(recent()).toEqual(["leader"]);
    total(3);
    await settle();
    expect(assistantReads).toBe(1);
    conversations = [...conversations, spawned(), spawned({ session_id: "spawned-2" })];
    answers(4);
    total(4);
    await settle();
    await settle();
    expect(assistantReads).toBe(2);
    expect(new Set(recent())).toEqual(new Set(["spawned", "spawned-2", "leader"]));
  });

  it("counts the held chats as the hub counts them: each once, not archived, an aside, a space's or another manager's", async () => {
    conversations = [working("main"), working("leader"), working("leader"), working("old", { archived: true }), working("side", { origin: "aside" }),
      working("health", { space: "health" }), working("theirs", { manager: "other" }), working("intro", { agent_introduced: true })];
    await connectAndSettle();
    answers(3);
    total(2);
    await settle();
    expect(assistantReads).toBe(0);
    total(3);
    await settle();
    await settle();
    expect(assistantReads).toBe(1);
  });
});
