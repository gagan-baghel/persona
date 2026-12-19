// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { ApiError } from "../../lib/api";
import type { ConversationTopicBoard, ConversationTopicsRead } from "../../lib/conversation-topics";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const mocks = vi.hoisted(() => {
  const hubListeners = new Map<string, Set<(msg: Record<string, unknown>) => void>>();
  return {
    fetchConversationTopics: vi.fn(),
    refreshConversationTopics: vi.fn(),
    addConversationTopic: vi.fn(),
    patchConversationTopic: vi.fn(),
    navigate: vi.fn(),
    toast: vi.fn(),
    hubListeners,
    emitHub(type: string, msg: Record<string, unknown>) {
      hubListeners.get(type)?.forEach((fn) => fn(msg));
    },
  };
});

vi.mock("../../lib/conversation-topics", async (orig) => {
  const actual = await orig<typeof import("../../lib/conversation-topics")>();
  return {
    ...actual,
    fetchConversationTopics: mocks.fetchConversationTopics,
    refreshConversationTopics: mocks.refreshConversationTopics,
    addConversationTopic: mocks.addConversationTopic,
    patchConversationTopic: mocks.patchConversationTopic,
  };
});

vi.mock("../../lib/store", () => ({
  onHubEvent: (type: string, fn: (msg: Record<string, unknown>) => void) => {
    if (!mocks.hubListeners.has(type)) mocks.hubListeners.set(type, new Set());
    mocks.hubListeners.get(type)!.add(fn);
    return () => {
      mocks.hubListeners.get(type)?.delete(fn);
    };
  },
}));

vi.mock("../../lib/router", () => ({
  navigate: mocks.navigate,
}));

vi.mock("../../ui/atoms", async (orig) => {
  const actual = await orig<typeof import("../../ui/atoms")>();
  return {
    ...actual,
    toast: mocks.toast,
  };
});

import ConversationTopicsBar from "./ConversationTopicsBar";

const AT = "2026-11-30T10:00:00Z";

function makeBoard(over: Partial<ConversationTopicBoard> = {}): ConversationTopicBoard {
  return {
    logical_conversation_id: "chat-1",
    goal: "Coordinate the autumn trip",
    version: 3,
    freshness: "fresh",
    persistent: false,
    updated_at: AT,
    counts: { needs_action: 1, handed_off: 1, resolved: 1, total: 3 },
    topics: [
      {
        id: "t-need",
        title: "Choose hotel neighborhood",
        status: "needs_action",
        source_item_id: "item-1",
        source_path: "/persona/chat-1?at=item-1",
        source_state: "available",
        user_override: false,
        updated_at: AT,
      },
      {
        id: "t-hand",
        title: "Compare train passes",
        status: "handed_off",
        todo_id: "todo-42",
        source_item_id: "item-2",
        source_path: "/persona/chat-1?at=item-2",
        source_state: "available",
        user_override: false,
        todo: {
          state: "available",
          summary: { phase: "working", section: "working", reason: "agent_running", rank: 0 },
        },
        updated_at: AT,
      },
      {
        id: "t-done",
        title: "Pick departure weekend",
        status: "resolved",
        resolution: "Confirmed October 16–19.",
        source_item_id: "item-3",
        source_path: "/persona/chat-1?at=item-3",
        source_state: "available",
        user_override: false,
        updated_at: AT,
      },
    ],
    ...over,
  };
}

function makeRead(board: ConversationTopicBoard | null, capability: "available" | "unavailable" = "available"): ConversationTopicsRead {
  return { capability, board };
}

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  mocks.fetchConversationTopics.mockReset();
  mocks.refreshConversationTopics.mockReset();
  mocks.addConversationTopic.mockReset();
  mocks.patchConversationTopic.mockReset();
  mocks.navigate.mockReset();
  mocks.toast.mockReset();
  mocks.hubListeners.clear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

async function flush() {
  await act(async () => {
    for (let i = 0; i < 6; i++) await Promise.resolve();
  });
}

async function renderBar(props: Partial<Parameters<typeof ConversationTopicsBar>[0]> = {}) {
  const onJumpToItem = props.onJumpToItem ?? vi.fn();
  const onOpenTodo = props.onOpenTodo ?? vi.fn();
  await act(async () => {
    root.render(
      <ConversationTopicsBar
        sid="chat-1"
        mid="m1"
        featureAvailable={true}
        onJumpToItem={onJumpToItem}
        onOpenTodo={onOpenTodo}
        {...props}
      />,
    );
  });
  await flush();
  return { onJumpToItem, onOpenTodo };
}

describe("ConversationTopicsBar", () => {
  it("renders nothing (zero presence) when the board has no substantive topics", async () => {
    mocks.fetchConversationTopics.mockResolvedValue(
      makeRead({
        logical_conversation_id: "chat-1",
        goal: "",
        version: 0,
        freshness: "unknown",
        persistent: false,
        updated_at: AT,
        counts: { needs_action: 0, handed_off: 0, resolved: 0, total: 0 },
        topics: [],
      }),
    );
    await renderBar();
    expect(host.innerHTML).toBe("");
  });

  it("renders nothing for a stale empty board whose only signal is a leftover last_error (#22454)", async () => {
    mocks.fetchConversationTopics.mockResolvedValue(
      makeRead({
        logical_conversation_id: "chat-1",
        goal: "",
        version: 5,
        freshness: "stale",
        last_error: "model_error",
        persistent: false,
        updated_at: AT,
        counts: { needs_action: 0, handed_off: 0, resolved: 0, total: 0 },
        topics: [],
      }),
    );
    await renderBar();
    expect(host.innerHTML).toBe("");
    expect(host.querySelector('[data-conversation-topics-bar="ready"]')).toBeNull();
    expect(host.querySelector('[data-testid="topics-bar-freshness"]')).toBeNull();
  });

  it("still renders the error state for an empty failed board so the failure stays visible", async () => {
    mocks.fetchConversationTopics.mockResolvedValue(
      makeRead({
        logical_conversation_id: "chat-1",
        goal: "",
        version: 6,
        freshness: "error",
        last_error: "model_error",
        persistent: false,
        updated_at: AT,
        counts: { needs_action: 0, handed_off: 0, resolved: 0, total: 0 },
        topics: [],
      }),
    );
    await renderBar();
    const section = host.querySelector<HTMLElement>('[data-conversation-topics-bar="ready"]');
    expect(section).not.toBeNull();
    expect(section?.getAttribute("data-topics-freshness")).toBe("error");
    expect(host.querySelector('[data-testid="topics-bar-freshness"]')?.textContent).toContain("Last organization failed");
  });

  it("shows explicit unavailable state without ever displaying 0 pending on capability unavailable or API failure", async () => {
    mocks.fetchConversationTopics.mockResolvedValue(makeRead(null, "unavailable"));
    await renderBar();
    const bar = host.querySelector('[data-conversation-topics-bar="unavailable"]');
    expect(bar).not.toBeNull();
    expect(bar?.textContent).toContain("Conversation Topics is unavailable");
    expect(bar?.textContent).not.toMatch(/\b0\b/);

    // Retry recovers when manager becomes available
    mocks.fetchConversationTopics.mockResolvedValue(makeRead(makeBoard()));
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topics-unavailable-retry"]')?.click();
    });
    await flush();
    expect(mocks.fetchConversationTopics).toHaveBeenLastCalledWith("chat-1", { manager: undefined });
    expect(host.querySelector('[data-conversation-topics-bar="ready"]')).not.toBeNull();
  });

  it("shows unavailable state when the request fails with 503", async () => {
    mocks.fetchConversationTopics.mockRejectedValue(new ApiError(503, "unavailable", { code: "conversation_topics_unavailable" }));
    await renderBar();
    const bar = host.querySelector('[data-conversation-topics-bar="unavailable"]');
    expect(bar).not.toBeNull();
    expect(bar?.textContent).not.toMatch(/0 needs action/i);
  });

  it("renders 1-line bar, grouped drawer, ?at= jump, and linked to-do badge", async () => {
    mocks.fetchConversationTopics.mockResolvedValue(makeRead(makeBoard({ freshness: "stale" })));
    const { onJumpToItem, onOpenTodo } = await renderBar();

    expect(host.querySelector('[data-testid="topics-bar-mainline"]')?.textContent).toBe("Coordinate the autumn trip");
    expect(host.querySelector('[data-testid="topics-bar-summary"]')?.textContent).toContain("1 needs action");
    expect(host.querySelector('[data-testid="topics-bar-summary"]')?.textContent).toContain("1 resolved");
    expect(host.querySelector('[data-testid="topics-bar-freshness"]')?.textContent).toContain("New content to organize");
    expect(host.querySelector('[data-testid="topics-drawer"]')).toBeNull();

    // Expand drawer
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topics-bar-toggle"]')?.click();
    });
    const drawer = host.querySelector('[data-testid="topics-drawer"]');
    expect(drawer).not.toBeNull();

    // Groups are ordered needs_action -> handed_off -> resolved
    const groupIds = [...drawer!.querySelectorAll('[data-testid^="topics-group-"]')].map((el) => el.getAttribute("data-testid"));
    expect(groupIds).toEqual(["topics-group-needs_action", "topics-group-handed_off", "topics-group-resolved"]);

    // Resolved topic displays one-sentence conclusion
    expect(host.querySelector('[data-testid="topic-resolution-t-done"]')?.textContent).toBe("Confirmed October 16–19.");

    // Handed-off topic renders independent live to-do badge and opens the to-do
    const todoBadge = host.querySelector<HTMLButtonElement>('[data-testid="topic-todo-badge-t-hand"]');
    expect(todoBadge?.textContent).toContain("In progress");
    await act(async () => { todoBadge?.click(); });
    expect(onOpenTodo).toHaveBeenCalledWith("todo-42");

    // Source link carries ?at= and jumps in-place without leaving ?at= stuck in window.location.search
    const jump = host.querySelector<HTMLAnchorElement>('[data-testid="topic-jump-t-need"]');
    expect(jump?.getAttribute("href")).toBe("/persona/chat-1?at=item-1");
    await act(async () => { jump?.click(); });
    expect(onJumpToItem).toHaveBeenCalledWith("item-1");
    expect(window.location.search).not.toContain("at=");
  });

  it("shows 'All recorded topics handled' only when fresh and non-persistent, and never shows wrap-up copy on persistent conversations", async () => {
    const allResolved = makeBoard({
      persistent: false,
      freshness: "fresh",
      counts: { needs_action: 0, handed_off: 0, resolved: 1, total: 1 },
      topics: [makeBoard().topics[2]!],
    });
    mocks.fetchConversationTopics.mockResolvedValue(makeRead(allResolved));
    await renderBar();
    expect(host.querySelector('[data-testid="topics-bar-summary"]')?.textContent).toBe("All recorded topics handled");

    // Now render a persistent conversation (main / direction) with all resolved
    mocks.fetchConversationTopics.mockResolvedValue(makeRead({ ...allResolved, persistent: true }));
    await renderBar({ persistentFallback: true });
    const persistentSummary = host.querySelector('[data-testid="topics-bar-summary"]')?.textContent ?? "";
    expect(persistentSummary).not.toContain("All recorded topics handled");
    expect(persistentSummary).not.toMatch(/archive|wrap up/i);
    expect(persistentSummary).toContain("1 resolved");
  });

  it("supports resolve, reopen, delete with Undo restore, add missed topic, and manual reorganize", async () => {
    const initial = makeBoard();
    mocks.fetchConversationTopics.mockResolvedValue(makeRead(initial));
    await renderBar();
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topics-bar-toggle"]')?.click();
    });

    // 1. One-click resolve of a topic without a conclusion must collect a nonblank resolution note first (#21118):
    //    the backend rejects status=resolved with an empty resolution as 400 conversation_topics_invalid.
    const afterResolve = makeBoard({
      version: 4,
      counts: { needs_action: 0, handed_off: 1, resolved: 2, total: 3 },
      topics: initial.topics.map((item) => (item.id === "t-need" ? { ...item, status: "resolved" as const, user_override: true, resolution: "Hotel booked near the venue." } : item)),
    });
    mocks.patchConversationTopic.mockResolvedValueOnce(makeRead(afterResolve));
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topic-resolve-t-need"]')?.click();
    });
    await flush();
    // the note dialog is a chunk of its own (ConversationTopicsResolveDialog.tsx)
    await act(async () => { await vi.dynamicImportSettled(); });
    const resolveDialog = () => document.querySelector('[data-testid="topics-resolve-dialog"]');
    expect(resolveDialog()).not.toBeNull();
    const noteInput = document.querySelector<HTMLTextAreaElement>('[data-testid="topics-resolve-note"]')!;
    const resolveConfirm = document.querySelector<HTMLButtonElement>('[data-testid="topics-resolve-confirm"]')!;
    expect(resolveConfirm.disabled).toBe(true);
    const textSetter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    await act(async () => {
      textSetter.call(noteInput, "Hotel booked near the venue.");
      noteInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    expect(resolveConfirm.disabled).toBe(false);
    await act(async () => {
      resolveConfirm.click();
    });
    await flush();
    expect(mocks.patchConversationTopic).toHaveBeenCalledWith(
      "chat-1",
      "t-need",
      { expected_version: 3, status: "resolved", resolution: "Hotel booked near the venue." },
      { manager: undefined },
    );
    expect(resolveDialog()).toBeNull();
    expect(host.querySelector('[data-testid="topics-group-needs_action"]')).toBeNull();

    // 2. One-click reopen
    const afterReopen = makeBoard({ version: 5 });
    mocks.patchConversationTopic.mockResolvedValueOnce(makeRead(afterReopen));
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topic-reopen-t-need"]')?.click();
    });
    await flush();
    expect(mocks.patchConversationTopic).toHaveBeenCalledWith("chat-1", "t-need", { expected_version: 4, status: "needs_action" }, { manager: undefined });

    // 3. Delete + Undo restore
    const afterDelete = makeBoard({
      version: 6,
      counts: { needs_action: 0, handed_off: 1, resolved: 1, total: 2 },
      topics: initial.topics.filter((item) => item.id !== "t-need"),
    });
    mocks.patchConversationTopic.mockResolvedValueOnce(makeRead(afterDelete));
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topic-delete-t-need"]')?.click();
    });
    await flush();
    expect(mocks.patchConversationTopic).toHaveBeenCalledWith("chat-1", "t-need", { expected_version: 5, deleted: true }, { manager: undefined });
    const undoAction = mocks.toast.mock.calls.at(-1)?.[2] as { run: () => void } | undefined;
    expect(undoAction).toBeDefined();

    mocks.patchConversationTopic.mockResolvedValueOnce(makeRead(makeBoard({ version: 7 })));
    await act(async () => { undoAction!.run(); });
    await flush();
    expect(mocks.patchConversationTopic).toHaveBeenCalledWith("chat-1", "t-need", { expected_version: 6, deleted: false }, { manager: undefined });

    // 4. Add missed topic
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topics-add-toggle"]')?.click();
    });
    const input = host.querySelector<HTMLInputElement>('[data-testid="topics-add-title"]')!;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    await act(async () => {
      setter.call(input, "Book airport shuttle");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const afterAdd = makeBoard({
      version: 8,
      counts: { needs_action: 2, handed_off: 1, resolved: 1, total: 4 },
      topics: [
        ...initial.topics,
        { id: "t-added", title: "Book airport shuttle", status: "needs_action", source_state: "unknown", user_override: true, updated_at: AT },
      ],
    });
    mocks.addConversationTopic.mockResolvedValueOnce(makeRead(afterAdd));
    await act(async () => {
      host.querySelector<HTMLFormElement>('[data-testid="topics-add-form"]')?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    await flush();
    expect(mocks.addConversationTopic).toHaveBeenCalledWith(
      "chat-1",
      { expected_version: 7, title: "Book airport shuttle", status: "needs_action", resolution: undefined },
      { manager: undefined },
    );
    expect(host.querySelector('[data-testid="topic-row-t-added"]')?.textContent).toContain("Book airport shuttle");

    // 5. Manual reorganize
    mocks.refreshConversationTopics.mockResolvedValueOnce({});
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topics-reorganize-btn"]')?.click();
    });
    await flush();
    expect(mocks.refreshConversationTopics).toHaveBeenCalledWith("chat-1", { manager: undefined });
  });

  it("refreshes in real time on WebSocket conversation_topics events with newer versions", async () => {
    mocks.fetchConversationTopics.mockResolvedValueOnce(makeRead(makeBoard({ version: 3, goal: "Initial goal" })));
    await renderBar();
    expect(mocks.fetchConversationTopics).toHaveBeenLastCalledWith("chat-1", expect.objectContaining({ lane: "background" }));
    expect(host.querySelector('[data-testid="topics-bar-mainline"]')?.textContent).toBe("Initial goal");

    // Older/same version event is ignored (no redundant fetch)
    mocks.emitHub("conversation_topics", { type: "conversation_topics", conversation: "chat-1", version: 3 });
    await flush();
    expect(mocks.fetchConversationTopics).toHaveBeenCalledTimes(1);

    // Newer version triggers re-read and updates UI
    mocks.fetchConversationTopics.mockResolvedValueOnce(makeRead(makeBoard({ version: 4, goal: "Updated via WebSocket", freshness: "stale" })));
    mocks.emitHub("conversation_topics", { type: "conversation_topics", conversation: "chat-1", version: 4 });
    await flush();
    expect(mocks.fetchConversationTopics).toHaveBeenCalledTimes(2);
    expect(mocks.fetchConversationTopics).toHaveBeenLastCalledWith("chat-1", expect.objectContaining({ lane: "background" }));
    expect(host.querySelector('[data-testid="topics-bar-mainline"]')?.textContent).toBe("Updated via WebSocket");
  });

  it("renders Chinese and Japanese localizations cleanly", async () => {
    await initI18n("zh-Hans");
    mocks.fetchConversationTopics.mockResolvedValue(makeRead(makeBoard({ freshness: "stale" })));
    await renderBar();
    expect(host.querySelector('[data-testid="topics-bar-summary"]')?.textContent).toContain("1 待处理");
    expect(host.querySelector('[data-testid="topics-bar-summary"]')?.textContent).toContain("1 已了结");
    expect(host.querySelector('[data-testid="topics-bar-freshness"]')?.textContent).toContain("有新内容待整理");

    await initI18n("ja");
    mocks.fetchConversationTopics.mockResolvedValue(makeRead(makeBoard({ logical_conversation_id: "chat-ja", freshness: "incomplete" })));
    await renderBar({ sid: "chat-ja" });
    expect(host.querySelector('[data-testid="topics-bar-summary"]')?.textContent).toContain("対応が必要 1");
    expect(host.querySelector('[data-testid="topics-bar-freshness"]')?.textContent).toContain("振り返りが不完全です");
  });

  it("preserves an existing resolution when resolving a reopened topic without asking again", async () => {
    // A reopened topic can still carry its earlier conclusion; one-click resolve must send it back, not ask again.
    const withNote = makeBoard({
      topics: [
        {
          id: "t-again",
          title: "Renew the vendor contract",
          status: "needs_action",
          resolution: "Signed the one-year renewal.",
          source_state: "available",
          user_override: true,
          updated_at: AT,
        },
      ],
      counts: { needs_action: 1, handed_off: 0, resolved: 0, total: 1 },
    });
    mocks.fetchConversationTopics.mockResolvedValue(makeRead(withNote));
    await renderBar();
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topics-bar-toggle"]')?.click();
    });
    mocks.patchConversationTopic.mockResolvedValueOnce(makeRead(makeBoard({
      version: 4,
      counts: { needs_action: 0, handed_off: 0, resolved: 1, total: 1 },
      topics: [{ ...withNote.topics[0], status: "resolved" as const }],
    })));
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topic-resolve-t-again"]')?.click();
    });
    await flush();
    expect(document.querySelector('[data-testid="topics-resolve-dialog"]')).toBeNull();
    expect(mocks.patchConversationTopic).toHaveBeenCalledWith(
      "chat-1",
      "t-again",
      { expected_version: 3, status: "resolved", resolution: "Signed the one-year renewal." },
      { manager: undefined },
    );
  });

  it("opens the resolution note dialog for a bare pending topic and cancels without patching", async () => {
    const bare = makeBoard({
      topics: [
        { id: "t-bare", title: "Decide the venue", status: "needs_action", source_state: "unknown", user_override: false, updated_at: AT },
      ],
      counts: { needs_action: 1, handed_off: 0, resolved: 0, total: 1 },
    });
    mocks.fetchConversationTopics.mockResolvedValue(makeRead(bare));
    await renderBar();
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topics-bar-toggle"]')?.click();
    });
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topic-resolve-t-bare"]')?.click();
    });
    await flush();
    // the note dialog is a chunk of its own (ConversationTopicsResolveDialog.tsx)
    await act(async () => { await vi.dynamicImportSettled(); });
    const dialog = document.querySelector('[data-testid="topics-resolve-dialog"]');
    expect(dialog).not.toBeNull();
    const confirm = document.querySelector<HTMLButtonElement>('[data-testid="topics-resolve-confirm"]')!;
    expect(confirm.disabled).toBe(true);
    await act(async () => {
      document.querySelector<HTMLButtonElement>('[data-testid="topics-resolve-cancel"]')!.click();
    });
    await flush();
    expect(document.querySelector('[data-testid="topics-resolve-dialog"]')).toBeNull();
    expect(mocks.patchConversationTopic.mock.calls.filter((c) => c[1] === "t-bare")).toHaveLength(0);
  });

  it("requires a nonblank resolution in the add form when the new topic is resolved (#21118)", async () => {
    mocks.fetchConversationTopics.mockResolvedValue(makeRead(makeBoard()));
    await renderBar();
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topics-bar-toggle"]')?.click();
    });
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topics-add-toggle"]')?.click();
    });
    const title = host.querySelector<HTMLInputElement>('[data-testid="topics-add-title"]')!;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    await act(async () => {
      setter.call(title, "Close the billing question");
      title.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const status = host.querySelector<HTMLSelectElement>('[data-testid="topics-add-status"]')!;
    const selectSetter = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!;
    await act(async () => {
      selectSetter.call(status, "resolved");
      status.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush();
    const submit = host.querySelector<HTMLButtonElement>('[data-testid="topics-add-submit"]')!;
    expect(submit.disabled).toBe(true);
    const note = host.querySelector<HTMLInputElement>('[data-testid="topics-add-resolution"]')!;
    const noteSetter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    await act(async () => {
      noteSetter.call(note, "Billing confirmed on the call.");
      note.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    expect(submit.disabled).toBe(false);
    const afterAdd = makeRead(makeBoard({
      version: 4,
      counts: { needs_action: 1, handed_off: 1, resolved: 2, total: 4 },
      topics: [...makeBoard().topics, { id: "t-added", title: "Close the billing question", status: "resolved" as const, resolution: "Billing confirmed on the call.", source_state: "unknown", user_override: true, updated_at: AT }],
    }));
    mocks.addConversationTopic.mockResolvedValueOnce(afterAdd);
    await act(async () => {
      host.querySelector<HTMLFormElement>('[data-testid="topics-add-form"]')?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    await flush();
    expect(mocks.addConversationTopic).toHaveBeenCalledWith(
      "chat-1",
      { expected_version: 3, title: "Close the billing question", status: "resolved", resolution: "Billing confirmed on the call." },
      { manager: undefined },
    );
  });

  it("lets the topmost resolve dialog own Escape while it is open, keeping the drawer open (#21132 ARK)", async () => {
    const bare = makeBoard({
      topics: [
        { id: "t-bare", title: "Decide the venue", status: "needs_action", source_state: "unknown", user_override: false, updated_at: AT },
      ],
      counts: { needs_action: 1, handed_off: 0, resolved: 0, total: 1 },
    });
    mocks.fetchConversationTopics.mockResolvedValue(makeRead(bare));
    await renderBar();
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topics-bar-toggle"]')?.click();
    });
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topic-resolve-t-bare"]')?.click();
    });
    await flush();
    // the note dialog is a chunk of its own (ConversationTopicsResolveDialog.tsx)
    await act(async () => { await vi.dynamicImportSettled(); });
    const dialog = document.querySelector('[data-testid="topics-resolve-dialog"]');
    expect(dialog).not.toBeNull();

    // The section's React keydown handler sits on the event path of the portaled dialog's React tree; with the
    // dialog open it must bail out so the window-level overlay Escape stack closes the topmost dialog instead of
    // collapsing the drawer and stealing the event.
    const section = host.querySelector<HTMLElement>('[data-conversation-topics-bar="ready"]')!;
    await act(async () => {
      section.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    });
    await flush();
    expect(document.querySelector('[data-testid="topics-resolve-dialog"]')).toBeNull();
    expect(host.querySelector('[data-testid="topics-drawer"]')).not.toBeNull();
  });

  it("shows pending delivery badge for queued handoffs in needs_action, recovers from 409 conflicts, handles rolling-upgrade drops, and closes drawer on Escape", async () => {
    const queuedBoard = makeBoard({
      topics: [
        {
          id: "t-queued",
          title: "Ask design team for banner copy",
          status: "needs_action",
          target_conversation_id: "design-chat",
          source_state: "missing",
          user_override: false,
          updated_at: AT,
        },
      ],
      counts: { needs_action: 1, handed_off: 0, resolved: 0, total: 1 },
    });
    mocks.fetchConversationTopics.mockResolvedValueOnce(makeRead(queuedBoard));
    await renderBar();
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topics-bar-toggle"]')?.click();
    });

    expect(host.querySelector('[data-testid="topic-pending-delivery-t-queued"]')?.textContent).toBe("Waiting for delivery");
    expect(host.querySelector('[data-testid="topic-source-missing-t-queued"]')?.textContent).toBe("Original message unavailable");

    // 409 conflict reloads latest board (the resolve note dialog is confirmed first, so the PATCH carries a note)
    mocks.patchConversationTopic.mockRejectedValueOnce(new ApiError(409, "conflict", { code: "conversation_topics_conflict" }));
    mocks.fetchConversationTopics.mockResolvedValueOnce(makeRead({ ...queuedBoard, version: 9 }));
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="topic-resolve-t-queued"]')?.click();
    });
    await flush();
    // the note dialog is a chunk of its own (ConversationTopicsResolveDialog.tsx)
    await act(async () => { await vi.dynamicImportSettled(); });
    const conflictNote = document.querySelector<HTMLTextAreaElement>('[data-testid="topics-resolve-note"]')!;
    const conflictSetter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    await act(async () => {
      conflictSetter.call(conflictNote, "Asked design and got the copy.");
      conflictNote.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    await act(async () => {
      document.querySelector<HTMLButtonElement>('[data-testid="topics-resolve-confirm"]')!.click();
    });
    await flush();
    expect(mocks.patchConversationTopic).toHaveBeenCalledWith(
      "chat-1",
      "t-queued",
      { expected_version: 3, status: "resolved", resolution: "Asked design and got the copy." },
      { manager: undefined },
    );
    expect(mocks.fetchConversationTopics).toHaveBeenCalledTimes(2);
    expect(mocks.toast).toHaveBeenCalledWith("This review updated elsewhere. Loaded the latest version.", "info");

    // Escape with the resolve dialog still open (the 409 kept it for retry) closes the topmost dialog only;
    // a second Escape then closes the drawer and returns focus to the toggle button (#21132 ARK).
    const section = host.querySelector<HTMLElement>('[data-conversation-topics-bar="ready"]')!;
    await act(async () => {
      section.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    });
    await flush();
    expect(document.querySelector('[data-testid="topics-resolve-dialog"]')).toBeNull();
    expect(host.querySelector('[data-testid="topics-drawer"]')).not.toBeNull();
    await act(async () => {
      section.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    });
    await flush();
    expect(host.querySelector('[data-testid="topics-drawer"]')).toBeNull();

    // Rolling-upgrade feature drop transitions to unavailable (never 0 pending)
    await renderBar({ featureAvailable: false });
    const unavailable = host.querySelector('[data-conversation-topics-bar="unavailable"]');
    expect(unavailable).not.toBeNull();
    expect(unavailable?.textContent).not.toMatch(/\b0\b/);
  });
});
