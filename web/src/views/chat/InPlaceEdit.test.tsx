// @vitest-environment jsdom
// In-place bubble editing, Assistant rewind, two-phase failure recovery, and read-only history branches (#18238).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { BranchPayload, BranchSummary, Item, Session } from "../../lib/types";
import { resetOutboxClaimsForTests, resetRestoredForTests } from "../../lib/outbox";
import { setOutbox } from "../../lib/store";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (q: string) => ({ matches: q.includes("fine"), addEventListener() {}, removeEventListener() {} });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
  Element.prototype.scrollIntoView = () => {};
});

const captured = vi.hoisted(() => ({
  session: {
    machine_id: "hub",
    session_id: "c1",
    title: "Assistant",
    cwd: "/code",
    status: "idle",
    state: "idle",
    assistant: true,
    agent: "claude",
    capabilities: { read: true, send: true, rewind: true, rewind_code: false, edit_in_place: true },
  } as Session,
}));

const transcript = vi.hoisted(() => ({
  items: [] as Item[],
  history: "hist-1",
  replaceEpoch: 0,
  loading: false,
  firstRead: true,
  error: "",
  hasMore: false,
  loadingEarlier: false,
  loadEarlier: async () => undefined,
  expandFold: async () => true,
  streaming: "",
  streamEnded: false,
  streamEndedThrough: undefined as number | undefined,
  notLive: false,
  tailBranches: [] as BranchSummary[],
  reload: vi.fn(),
  refresh: vi.fn(),
}));

vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));
vi.mock("../../lib/store", async (importOriginal) => {
  const store = await importOriginal<typeof import("../../lib/store")>();
  return {
    ...store,
    getSession: () => captured.session,
    useStore: <T,>(select: (s: ReturnType<typeof store.getState>) => T) =>
      select({ ...store.getState(), sessions: { hub: [captured.session] } }),
  };
});
vi.mock("../../lib/panel", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/panel")>(), usePanel: () => null }));
vi.mock("../../lib/router", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/router")>(), useRoute: () => ({ name: "persona" }) }));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }) }));

const { ChatView } = await import("../shell/chat/ChatView");
const { initI18n } = await import("../../i18n");
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let fetcher: ReturnType<typeof vi.fn>;

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await vi.dynamicImportSettled();
      await new Promise((r) => setTimeout(r, 0));
    });
  }
};

const rewinds = () => fetcher.mock.calls.filter(([url]) => String(url).endsWith("/sessions/hub/c1/rewind"));
const messages = () => fetcher.mock.calls.filter(([url]) => String(url).endsWith("/sessions/hub/c1/messages"));
const branchFetches = () => fetcher.mock.calls.filter(([url]) => String(url).includes("/assistant/conversations/hub/c1/branches/"));

const setInputValue = (el: HTMLTextAreaElement, text: string) =>
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, text);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });

const editTextarea = () => host.querySelector<HTMLTextAreaElement>("[data-in-place-edit-input]");
const composerTextarea = () => host.querySelector<HTMLTextAreaElement>("[data-composer-input], [data-chat-dock] textarea");
const buttonByText = (text: string, rootEl: ParentNode = host) =>
  [...rootEl.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === text);
const editButtons = () => [...host.querySelectorAll<HTMLButtonElement>('button[aria-label="编辑"]')];
const editAsNewButtons = () => [...host.querySelectorAll<HTMLButtonElement>('button[aria-label="编辑并重发"]')];

const baseItems = (): Item[] => [
  { id: "u1#0", seq: 1, role: "user", kind: "text", text: "Plan a 2-day Osaka trip", ts: "2026-12-01T10:00:00Z" },
  { id: "a1#0", seq: 2, role: "assistant", kind: "text", text: "Here is an Osaka plan.", ts: "2026-12-01T10:00:05Z" },
  { id: "u2#0", seq: 3, role: "user", kind: "text", text: "Add dinner spots", ts: "2026-12-01T10:01:00Z" },
  { id: "a2#0", seq: 4, role: "assistant", kind: "text", text: "Try Dotonbori.", ts: "2026-12-01T10:01:05Z" },
];

beforeEach(async () => {
  await initI18n("zh-Hans");
  localStorage.clear();
  resetOutboxClaimsForTests();
  resetRestoredForTests();
  setOutbox("hub/c1", []);
  captured.session = {
    machine_id: "hub",
    session_id: "c1",
    title: "Assistant",
    cwd: "/code",
    status: "idle",
    state: "idle",
    assistant: true,
    agent: "claude",
    capabilities: { read: true, send: true, rewind: true, rewind_code: false, edit_in_place: true },
  };
  transcript.items = baseItems();
  transcript.history = "hist-1";
  transcript.replaceEpoch = 0;
  transcript.loading = false;
  transcript.firstRead = true;
  transcript.error = "";
  transcript.tailBranches = [];
  fetcher = vi.fn(async (url: string) => {
    if (String(url).endsWith("/rewind")) {
      return new Response(JSON.stringify({
        prompt: "Plan a 2-day Osaka trip",
        restore: "conversation",
        code_restored: false,
        input_cleared: false,
        branch_id: "br_v1",
        branch_group_id: "bg_1",
        history: "hist-2",
      }), { status: 200, headers: { "Content-Type": "application/json" } });
    }
    return new Response(JSON.stringify({ ok: true }), { status: 200, headers: { "Content-Type": "application/json" } });
  });
  vi.stubGlobal("fetch", fetcher);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("in-place bubble editing (#18238)", () => {
  it("opens inline editor on an Assistant message, preserves composer draft, cancels with zero requests, and runs rewind then send", async () => {
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();
    setInputValue(composerTextarea()!, "Unsent composer draft");
    await flush();

    // Assistant with capabilities.rewind=true shows "编辑" (never "编辑并重发") and conversation-only "回退到这里"
    expect(editButtons()).toHaveLength(2);
    expect(editAsNewButtons()).toHaveLength(0);
    expect(composerTextarea()?.value).toBe("Unsent composer draft");

    // Check More menu shows "回退到这里" with only "仅回退对话"
    const moreBtn = host.querySelectorAll<HTMLButtonElement>('button[aria-label="更多"]')[0]!;
    act(() => moreBtn.click());
    await flush();
    const rewindItem = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].find((el) => el.textContent?.includes("回退到这里"));
    expect(rewindItem).toBeDefined();
    expect(rewindItem?.disabled).toBe(false);
    act(() => rewindItem!.click());
    await flush();
    const subItems = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].map((el) => el.textContent?.trim());
    expect(subItems.some((s) => s?.includes("仅回退对话"))).toBe(true);
    expect(subItems.some((s) => s?.includes("回退代码和对话"))).toBe(false);
    // Close menu before editing
    act(() => document.body.dispatchEvent(new MouseEvent("mousedown", { bubbles: true })));
    await flush();

    // Edit the earlier message (u1#0): inline editor opens, composer draft stays untouched
    act(() => editButtons()[0]!.click());
    await flush();
    expect(editTextarea()?.value).toBe("Plan a 2-day Osaka trip");
    expect(composerTextarea()?.value).toBe("Unsent composer draft");
    expect(host.textContent).toContain("其后 1 轮收起至历史分支");
    expect(host.textContent).toContain("已发出的任务、消息或设置不会自动撤销");
    // Send is disabled when unchanged
    expect(buttonByText("发送")?.disabled).toBe(true);

    // Cancel sends zero requests
    act(() => buttonByText("取消")!.click());
    await flush();
    expect(editTextarea()).toBeNull();
    expect(rewinds()).toHaveLength(0);
    expect(messages()).toHaveLength(0);
    expect(composerTextarea()?.value).toBe("Unsent composer draft");

    // Re-open, edit text, and send: rewind runs first with target_item_id/expected_history/reason=edit, then messages with edit_group_id
    act(() => editButtons()[0]!.click());
    await flush();
    setInputValue(editTextarea()!, "Plan a 3-day Kyoto trip");
    expect(buttonByText("发送")?.disabled).toBe(false);
    act(() => buttonByText("发送")!.click());
    await flush();

    expect(rewinds()).toHaveLength(1);
    expect(JSON.parse(String(rewinds()[0][1].body))).toEqual({
      prompt: "Plan a 2-day Osaka trip",
      occurrence: 1,
      prompts_after: 1,
      restore: "conversation",
      target_item_id: "u1#0",
      expected_history: "hist-1",
      reason: "edit",
    });
    expect(messages()).toHaveLength(1);
    expect(JSON.parse(String(messages()[0][1].body))).toMatchObject({
      text: "Plan a 3-day Kyoto trip",
      edit_group_id: "bg_1",
    });
    expect(JSON.parse(String(messages()[0][1].body))).not.toHaveProperty("clear_draft");
    expect(composerTextarea()?.value).toBe("Unsent composer draft");
  });

  it("keeps edited text in inline editor and sends nothing when rewind fails", async () => {
    fetcher.mockImplementation(async (url: string) => {
      if (String(url).endsWith("/rewind")) {
        return new Response(JSON.stringify({ error: "Conversation is busy", code: "rewind_busy" }), { status: 409, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify({ ok: true }), { status: 200 });
    });
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    act(() => editButtons()[0]!.click());
    await flush();
    setInputValue(editTextarea()!, "Edited text must survive");
    act(() => buttonByText("发送")!.click());
    await flush();

    expect(rewinds()).toHaveLength(1);
    expect(messages()).toHaveLength(0);
    expect(editTextarea()?.value).toBe("Edited text must survive");
    expect(host.querySelector("[data-in-place-edit-error]")?.textContent).toContain("Conversation is busy");
    // Optimistic collapse rolled back: later turn is visible again
    expect(host.textContent).toContain("Add dinner spots");
  });

  it("never retries rewind when phase-2 send fails, and offers Retry send", async () => {
    let msgCalls = 0;
    fetcher.mockImplementation(async (url: string) => {
      if (String(url).endsWith("/rewind")) {
        return new Response(JSON.stringify({
          prompt: "Plan a 2-day Osaka trip",
          restore: "conversation",
          code_restored: false,
          input_cleared: false,
          branch_id: "br_v1",
          branch_group_id: "bg_retry",
        }), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      if (String(url).endsWith("/messages")) {
        msgCalls++;
        if (msgCalls === 1) {
          return new Response(JSON.stringify({ error: "Temporary send failure", code: "send_failed", delivered: "none" }), { status: 500, headers: { "Content-Type": "application/json" } });
        }
        return new Response(JSON.stringify({ ok: true }), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response("{}", { status: 200 });
    });

    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    act(() => editButtons()[0]!.click());
    await flush();
    setInputValue(editTextarea()!, "Retryable edited message");
    act(() => buttonByText("发送")!.click());
    await flush();

    expect(rewinds()).toHaveLength(1);
    expect(messages()).toHaveLength(1);
    expect(editTextarea()).toBeNull();
    expect(host.textContent).toContain("Retryable edited message");
    const retrySend = buttonByText("重试发送");
    expect(retrySend).toBeDefined();

    // Clicking "重试发送" only retries /messages with the same edit_group_id and NEVER calls /rewind again
    act(() => retrySend!.click());
    await flush();
    expect(rewinds()).toHaveLength(1);
    expect(messages()).toHaveLength(2);
    expect(JSON.parse(String(messages()[1][1].body))).toMatchObject({
      text: "Retryable edited message",
      edit_group_id: "bg_retry",
    });
  });

  it("blocks direct submission and asks for re-confirmation if the conversation updates while editing", async () => {
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    act(() => editButtons()[0]!.click());
    await flush();
    setInputValue(editTextarea()!, "Edited while another turn arrives");

    // Simulate a completed turn arriving from another device
    transcript.history = "hist-changed";
    transcript.items = [
      ...baseItems(),
      { id: "u3#0", seq: 5, role: "user", kind: "text", text: "From phone", ts: "2026-11-29T10:02:00Z" },
      { id: "a3#0", seq: 6, role: "assistant", kind: "text", text: "Done on phone.", ts: "2026-11-29T10:02:05Z" },
    ];
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    expect(editTextarea()?.value).toBe("Edited while another turn arrives");
    expect(host.querySelector("[data-branch-changed]")).not.toBeNull();
    const confirmBtn = buttonByText("确认并发送");
    expect(confirmBtn).toBeDefined();
    expect(rewinds()).toHaveLength(0);

    // Explicit re-confirmation proceeds with the updated expected_history
    act(() => confirmBtn!.click());
    await flush();
    expect(rewinds()).toHaveLength(1);
    expect(JSON.parse(String(rewinds()[0][1].body)).expected_history).toBe("hist-changed");
  });

  it("labels unsupported and boundary-blocked messages strictly as Edit as new, and keeps Edit disabled when transiently blocked", async () => {
    // 1. Old hub / Assistant without capabilities.rewind -> "编辑并重发"
    captured.session = { ...captured.session, capabilities: { read: true, send: true } };
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();
    expect(editButtons()).toHaveLength(0);
    expect(editAsNewButtons()).toHaveLength(2);

    // 2. Rewind-capable Assistant with first message before_compact -> u1 is "编辑并重发", u2 is "编辑"
    captured.session = { ...captured.session, capabilities: { read: true, send: true, rewind: true, rewind_code: false, edit_in_place: true } };
    transcript.items = baseItems().map((it) => (it.id === "u1#0" ? { ...it, before_compact: true } : it));
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();
    expect(editAsNewButtons()).toHaveLength(1);
    expect(editButtons()).toHaveLength(1);

    // 3. Transiently blocked (working) keeps label "编辑" disabled with hint in menu, never degrades to "编辑并重发"
    captured.session = { ...captured.session, state: "working", status: "working" };
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();
    expect(editButtons()).toHaveLength(1);
    const secondBubble = host.querySelectorAll("[data-user-bubble]")[1]!;
    act(() => void secondBubble.querySelector("[data-hit-target]")!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 20, clientY: 20 })));
    await flush();
    const menuItems = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')];
    const editMenuItem = menuItems.find((el) => el.textContent?.includes("编辑") && !el.textContent?.includes("编辑并重发"));
    expect(editMenuItem).toBeDefined();
    expect(editMenuItem?.disabled).toBe(true);
    expect(editMenuItem?.textContent).toContain("进行中");
  });

  it("supports ↑ in empty composer to open in-place editor on the last editable Assistant message", async () => {
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    const box = composerTextarea()!;
    act(() => void box.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowUp", bubbles: true, cancelable: true })));
    await flush();

    expect(editTextarea()?.value).toBe("Add dinner spots");
    expect(box.value).toBe("");
    // Esc cancels with zero requests
    act(() => void editTextarea()!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    await flush();
    expect(editTextarea()).toBeNull();
    expect(rewinds()).toHaveLength(0);
  });

  it("reuses original images via reuse_images_from_item_id when editing text on an image-bearing message", async () => {
    transcript.items = [
      { id: "u1#0", seq: 1, role: "user", kind: "text", text: "Look at this screenshot", ts: "2026-12-01T10:00:00Z" },
      { id: "u1#1", seq: 1, role: "user", kind: "image", image: { mime: "image/png", data: "aGVsbG8=" } },
      { id: "a1#0", seq: 2, role: "assistant", kind: "text", text: "Looks good." },
    ];
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    expect(editButtons()).toHaveLength(1);
    act(() => editButtons()[0]!.click());
    await flush();
    expect(host.textContent).toContain("原消息中的图片将保留");
    setInputValue(editTextarea()!, "Look at the header in this screenshot");
    act(() => buttonByText("发送")!.click());
    await flush();

    expect(rewinds()).toHaveLength(1);
    expect(messages()).toHaveLength(1);
    expect(JSON.parse(String(messages()[0][1].body))).toMatchObject({
      text: "Look at the header in this screenshot",
      edit_group_id: "bg_1",
      reuse_images_from_item_id: "u1#0",
    });
  });

  it("enables Edit, Rewind to here, and ↑ quick edit on an idle (offline) Assistant conversation (#22457)", async () => {
    captured.session = {
      ...captured.session,
      assistant: true,
      status: "offline",
      state: "offline",
      view: { phase: "idle", reason: { kind: "not_running" }, rank: 42 },
      capabilities: { read: true, send: true, rewind: true, rewind_code: false, edit_in_place: true },
    };
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    // Long-press / context menu on user bubble shows both "编辑" and "回退到这里" enabled (never "未运行").
    const firstBubble = host.querySelectorAll("[data-user-bubble]")[0]!;
    act(() => void firstBubble.querySelector("[data-hit-target]")!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 20, clientY: 20 })));
    await flush();
    const menuItems = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')];
    const editItem = menuItems.find((el) => el.textContent?.includes("编辑") && !el.textContent?.includes("编辑并重发"));
    const rewindItem = menuItems.find((el) => el.textContent?.includes("回退到这里"));
    expect(editItem).toBeDefined();
    expect(editItem?.disabled).toBe(false);
    expect(editItem?.textContent).not.toContain("未运行");
    expect(rewindItem).toBeDefined();
    expect(rewindItem?.disabled).toBe(false);
    expect(rewindItem?.textContent).not.toContain("未运行");

    // Clicking "编辑" in the menu opens the inline editor and submits rewind + resend.
    act(() => editItem!.click());
    await flush();
    expect(editTextarea()?.value).toBe("Plan a 2-day Osaka trip");
    setInputValue(editTextarea()!, "Plan a 3-day Kobe trip");
    act(() => buttonByText("发送")!.click());
    await flush();
    expect(rewinds()).toHaveLength(1);
    expect(messages()).toHaveLength(1);
    expect(JSON.parse(String(messages()[0][1].body))).toMatchObject({
      text: "Plan a 3-day Kobe trip",
      edit_group_id: "bg_1",
    });
  });

  const offlineAssistant = (): Session => ({
    ...captured.session,
    assistant: true,
    status: "offline",
    state: "offline",
    view: { phase: "idle", reason: { kind: "not_running" }, rank: 42 },
    capabilities: { read: true, send: true, rewind: true, rewind_code: false, edit_in_place: true },
  });

  it("supports ↑ quick edit on an offline Assistant conversation (#22457)", async () => {
    captured.session = offlineAssistant();
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    // ↑ in empty composer opens inline editor on the last message while offline.
    const box = composerTextarea()!;
    act(() => void box.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowUp", bubbles: true, cancelable: true })));
    await flush();
    expect(editTextarea()?.value).toBe("Add dinner spots");
    act(() => buttonByText("取消")!.click());
    await flush();
  });

  // One case per state: each re-render and menu round takes a few flushes, about 0.6 s on Windows, where every 0 ms
  // timer waits for the system's ~15 ms tick; the eight rounds in one case took it past the 5 s limit there (#32593).
  it.each<[string, Partial<Session>, string]>([
    ["busy", { state: "working", status: "working", view: { phase: "working", reason: { kind: "turn" }, rank: 30 } }, "进行中"],
    ["starting", { starting: true }, "进行中"],
    ["waiting on a terminal dialog", { state: "needs_you", status: "blocked", view: { phase: "needs_you", reason: { kind: "terminal_dialog" }, rank: 11 } }, "需要你"],
    ["holding a pending interaction", { pending_interactions: 1 }, "需要你"],
    ["holding a queued message", { queued: ["queued next"] }, "排队中"],
    ["holding pending input", { pending_input: true }, "排队中"],
    ["holding an undelivered message", { undelivered: [{ id: "u9", text: "queued", state: "waiting", reason: "queued", at: "2026-12-04T00:00:00Z" }] }, "排队中"],
    ["switching", { switching: true }, "切换中"],
  ])("disables Edit and Rewind to here when an offline Assistant conversation turns %s (#22457)", async (_, patch, expectedHint) => {
    const offline = offlineAssistant();
    captured.session = offline;
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    captured.session = { ...offline, ...patch };
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();
    const bubble = host.querySelectorAll("[data-user-bubble]")[0]!;
    act(() => void bubble.querySelector("[data-hit-target]")!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 20, clientY: 20 })));
    await flush();
    const items = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')];
    const editItem = items.find((el) => el.textContent?.includes("编辑") && !el.textContent?.includes("编辑并重发"));
    const rewindItem = items.find((el) => el.textContent?.includes("回退到这里"));
    expect(editItem?.disabled).toBe(true);
    expect(editItem?.textContent).toContain(expectedHint);
    expect(rewindItem?.disabled).toBe(true);
    expect(rewindItem?.textContent).toContain(expectedHint);
    act(() => document.body.dispatchEvent(new MouseEvent("mousedown", { bubbles: true })));
    await flush();
  });

  it("keeps Edit and Rewind to here disabled with Not running on an offline regular Agent session (#22457)", async () => {
    captured.session = {
      machine_id: "hub",
      session_id: "c1",
      title: "Agent",
      cwd: "/code",
      status: "offline",
      state: "offline",
      view: { phase: "idle", reason: { kind: "not_running" }, rank: 42 },
      assistant: false,
      agent: "claude",
      capabilities: { read: true, send: true, rewind: true, rewind_code: true, edit_in_place: true },
    };
    act(() => root.render(<ChatView mid="hub" sid="c1" />));
    await flush();

    const bubble = host.querySelectorAll("[data-user-bubble]")[0]!;
    act(() => void bubble.querySelector("[data-hit-target]")!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 20, clientY: 20 })));
    await flush();
    const items = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')];
    const editItem = items.find((el) => el.textContent?.includes("编辑") && !el.textContent?.includes("编辑并重发"));
    const rewindItem = items.find((el) => el.textContent?.includes("回退到这里"));
    expect(editItem?.disabled).toBe(true);
    expect(editItem?.textContent).toContain("未运行");
    expect(rewindItem?.disabled).toBe(true);
    expect(rewindItem?.textContent).toContain("未运行");
  });
});

describe("read-only collapsed history branches (#18238)", () => {
  const archivedBranch: BranchPayload = {
    branch_id: "br_v1",
    group_id: "bg_single",
    anchor_item_id: "a1#0",
    replaced_item_id: "u2_v1#0",
    superseded_by_item_id: "u2_v2#0",
    version_index: 1,
    kind: "edit",
    source: "hub",
    read_only: true,
    partial: false,
    item_count: 3,
    created_at: "2026-12-01T10:00:00Z",
    items: [
      { id: "u2_v1#0", seq: 3, role: "user", kind: "text", text: "Plan a 2-day Osaka trip", ts: "2026-12-01T10:01:00Z" },
      { id: "f_old#0", seq: 4, role: "assistant", kind: "fold", fold: { items: 2, tools: 2, thoughts: 0, through_seq: 4 } },
      { id: "a2_v1#0", seq: 5, role: "assistant", kind: "text", text: "Here is an Osaka plan.", ts: "2026-12-01T10:01:10Z" },
    ],
    feed: [],
  };

  it("renders ‹ 2/2 › pill, lazily fetches 1/2 read-only view, preserves composer draft, and returns to 2/2", async () => {
    transcript.items = [
      { id: "u1#0", seq: 1, role: "user", kind: "text", text: "Hi", ts: "2026-12-01T10:00:00Z" },
      { id: "a1#0", seq: 2, role: "assistant", kind: "text", text: "Hello!", ts: "2026-12-01T10:00:05Z" },
      {
        id: "u2_v2#0",
        seq: 6,
        role: "user",
        kind: "text",
        text: "Plan a 3-day Kyoto trip",
        ts: "2026-12-01T10:02:00Z",
        branch_group: {
          group_id: "bg_single",
          anchor_item_id: "a1#0",
          current_index: 2,
          total: 2,
          versions: [
            { branch_id: "br_v1", version_index: 1, kind: "edit", preview: "Plan a 2-day Osaka trip", item_count: 3, source: "hub" },
            { version_index: 2, current: true, item_id: "u2_v2#0", preview: "Plan a 3-day Kyoto trip" },
          ],
        },
      },
      { id: "a2_v2#0", seq: 7, role: "assistant", kind: "text", text: "Here is a Kyoto itinerary.", ts: "2026-12-01T10:02:10Z" },
    ];
    fetcher.mockImplementation(async (url: string) => {
      if (String(url).includes("/branches/br_v1")) {
        return new Response(JSON.stringify(archivedBranch), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response("{}", { status: 200 });
    });

    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();
    setInputValue(composerTextarea()!, "Draft kept across history view");
    await flush();

    // Active branch shows 2/2 switcher and no branch fetch yet
    const pill = host.querySelector('[data-branch-switcher="bg_single"]');
    expect(pill).not.toBeNull();
    expect(pill?.getAttribute("aria-label")).toBe("已编辑，当前第 2 版，共 2 版");
    expect(pill?.querySelector("[data-branch-version]")?.textContent).toBe("2/2");
    expect(branchFetches()).toHaveLength(0);

    // Click ‹ to load version 1/2
    const prevBtn = pill!.querySelector<HTMLButtonElement>('button[aria-label="上一版本"]')!;
    act(() => prevBtn.click());
    await flush();

    expect(branchFetches()).toHaveLength(1);
    expect(String(branchFetches()[0][0])).toContain("/assistant/conversations/hub/c1/branches/br_v1?fold_work=1&lazy_images=1");
    expect(host.querySelector("[data-history-banner]")?.textContent).toContain("正在查看历史版本（1/2）· 只读");
    expect(host.querySelector("[data-history-readonly-composer]")?.textContent).toContain("返回当前版本后可继续发送");
    // Prefix kept, tail swapped to v1
    expect(host.textContent).toContain("Hi");
    expect(host.textContent).toContain("Plan a 2-day Osaka trip");
    expect(host.textContent).toContain("Here is an Osaka plan.");
    expect(host.textContent).not.toContain("Here is a Kyoto itinerary.");
    // Edit hidden in read-only history view, Copy kept
    expect(editButtons()).toHaveLength(0);
    expect(editAsNewButtons()).toHaveLength(0);
    expect(host.querySelectorAll('button[aria-label="复制消息"]').length).toBeGreaterThan(0);

    // Return to current version (2/2) restores active items & composer draft
    const returnBtn = host.querySelector<HTMLButtonElement>('[data-testid="return-current"]')!;
    act(() => returnBtn.click());
    await flush();

    expect(host.querySelector("[data-history-banner]")).toBeNull();
    expect(host.textContent).toContain("Plan a 3-day Kyoto trip");
    expect(host.textContent).toContain("Here is a Kyoto itinerary.");
    expect(composerTextarea()?.value).toBe("Draft kept across history view");

    // Switching back to 1/2 uses the in-memory cache (no second fetch)
    act(() => host.querySelector<HTMLButtonElement>('[data-branch-switcher="bg_single"] button[aria-label="上一版本"]')!.click());
    await flush();
    expect(branchFetches()).toHaveLength(1);
  });

  it("shows bottom disclosure row after a pure rewind and opens the detached tail branch read-only", async () => {
    transcript.items = [
      { id: "u1#0", seq: 1, role: "user", kind: "text", text: "Keep this", ts: "2026-12-01T10:00:00Z" },
      { id: "a1#0", seq: 2, role: "assistant", kind: "text", text: "Kept.", ts: "2026-12-01T10:00:05Z" },
    ];
    transcript.tailBranches = [
      { branch_id: "br_tail", group_id: "bg_tail", anchor_item_id: "a1#0", kind: "rewind", preview: "Rewound question", item_count: 2, source: "hub" },
    ];
    fetcher.mockImplementation(async (url: string) => {
      if (String(url).includes("/branches/br_tail")) {
        return new Response(JSON.stringify({
          branch_id: "br_tail",
          group_id: "bg_tail",
          anchor_item_id: "a1#0",
          replaced_item_id: "u2_old#0",
          version_index: 1,
          // The hub counts a rewound tail with the current conversation, before any replacement (#24122).
          total: 2,
          return_version_index: 2,
          kind: "rewind",
          source: "hub",
          read_only: true,
          items: [
            { id: "u2_old#0", seq: 3, role: "user", kind: "text", text: "Rewound question", ts: "2026-12-01T10:01:00Z" },
            { id: "a2_old#0", seq: 4, role: "assistant", kind: "text", text: "Rewound answer", ts: "2026-12-01T10:01:05Z" },
          ],
          feed: [],
        } satisfies BranchPayload), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response("{}", { status: 200 });
    });

    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    const tailRow = host.querySelector("[data-rewound-tail-row]");
    expect(tailRow?.textContent).toContain("已回退 1 段历史 · 查看");
    act(() => tailRow!.querySelector("button")!.click());
    await flush();

    expect(branchFetches()).toHaveLength(1);
    expect(host.querySelector("[data-rewound-tail-row]")).toBeNull();
    expect(host.querySelector("[data-history-banner]")?.textContent).toContain("正在查看历史版本（1/2）· 只读");
    expect(host.textContent).toContain("Rewound question");
    expect(host.textContent).toContain("Rewound answer");
  });

  it("renders cleanly on an older hub that omits all new rewind-edit fields", async () => {
    captured.session = {
      machine_id: "hub",
      session_id: "c1",
      title: "Legacy",
      cwd: "/code",
      status: "idle",
      state: "idle",
      agent: "claude",
    };
    transcript.tailBranches = undefined as unknown as BranchSummary[];
    act(() => root.render(<ChatView mid="hub" sid="c1" />));
    await flush();

    expect(host.textContent).toContain("Plan a 2-day Osaka trip");
    expect(host.querySelector("[data-branch-switcher]")).toBeNull();
    expect(host.querySelector("[data-rewound-tail-row]")).toBeNull();
    expect(editButtons()).toHaveLength(2);
  });

  it("silently refreshes transcript after live in-place edit lands via WebSocket so branch_group appears without manual reload", async () => {
    transcript.refresh.mockClear();
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    // Perform an in-place edit on the second message
    act(() => editButtons()[1]!.click());
    await flush();
    setInputValue(editTextarea()!, "Add ramen shops");
    act(() => buttonByText("发送")!.click());
    await flush();

    expect(rewinds()).toHaveLength(1);
    expect(messages()).toHaveLength(1);
    expect(transcript.refresh).not.toHaveBeenCalled();

    // Replacement user item arrives over WebSocket without branch_group
    transcript.history = "hist-2";
    transcript.replaceEpoch += 1;
    transcript.items = [
      baseItems()[0]!,
      baseItems()[1]!,
      { id: "u2_new#0", seq: 5, role: "user", kind: "text", text: "Add ramen shops", ts: "2026-12-01T10:02:00Z" },
    ];
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    // Controller triggers a single silent refresh to pull the Hub-overlaid branch_group
    expect(transcript.refresh).toHaveBeenCalledTimes(1);

    // Server returns branch_group on u2_new#0 -> pill appears immediately and no further refresh fires
    transcript.items = [
      baseItems()[0]!,
      baseItems()[1]!,
      {
        id: "u2_new#0",
        seq: 5,
        role: "user",
        kind: "text",
        text: "Add ramen shops",
        ts: "2026-12-01T10:02:00Z",
        branch_group: {
          group_id: "bg_1",
          anchor_item_id: "a1#0",
          current_index: 2,
          total: 2,
          versions: [
            { branch_id: "br_1", version_index: 1, kind: "edit", preview: "Add dinner spots", item_count: 2, source: "hub" },
            { version_index: 2, current: true, item_id: "u2_new#0", preview: "Add ramen shops" },
          ],
        },
      },
    ];
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant />));
    await flush();

    expect(host.querySelector('[data-branch-switcher="bg_1"] [data-branch-version]')?.textContent).toBe("2/2");
    expect(transcript.refresh).toHaveBeenCalledTimes(1);
  });
});
