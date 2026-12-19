// @vitest-environment node
import { describe, expect, it, vi } from "vitest";
import type { TodoSummary } from "./todo-view-wire";
import {
  extractAtItemId,
  groupConversationTopics,
  hasSubstantiveBoard,
  isPendingDeliveryTopic,
  isSameConversationSourcePath,
  todoProjectionBadge,
  topicsEventMatchesConversation,
  topicSourceHref,
  type ConversationTopic,
  type ConversationTopicBoard,
} from "./conversation-topics";

vi.mock("./manager-choice", () => ({
  defaultKnown: () => true,
  messageManager: (m: Record<string, unknown>) => (typeof m.manager === "string" && m.manager ? m.manager : "assistant"),
  ownerHeaders: (m?: string) => (m ? { "X-Persona-Manager": m } : undefined),
  sameManager: (a?: string, b?: string) => (a || "assistant") === (b || "assistant"),
}));

const AT = "2026-11-30T10:00:00Z";

function topic(over: Partial<ConversationTopic> = {}): ConversationTopic {
  return {
    id: "t1",
    title: "Confirm launch date",
    status: "needs_action",
    source_state: "available",
    source_item_id: "item-1",
    source_path: "/persona/chat-1?at=item-1",
    user_override: false,
    updated_at: AT,
    ...over,
  };
}

function board(over: Partial<ConversationTopicBoard> = {}): ConversationTopicBoard {
  return {
    logical_conversation_id: "chat-1",
    goal: "",
    version: 0,
    freshness: "unknown",
    persistent: false,
    updated_at: AT,
    counts: { needs_action: 0, handed_off: 0, resolved: 0, total: 0 },
    topics: [],
    ...over,
  };
}

describe("conversation-topics helpers", () => {
  it("keeps empty untouched boards absent (zero presence) and shows substantive or error/incomplete boards", () => {
    expect(hasSubstantiveBoard(null)).toBe(false);
    expect(hasSubstantiveBoard(board())).toBe(false);
    expect(hasSubstantiveBoard(board({ version: 2, freshness: "fresh" }))).toBe(false);
    expect(hasSubstantiveBoard(board({ goal: "Plan autumn trip" }))).toBe(true);
    expect(hasSubstantiveBoard(board({ topics: [topic()] }))).toBe(true);
    expect(hasSubstantiveBoard(board({ freshness: "incomplete" }))).toBe(true);
    expect(hasSubstantiveBoard(board({ freshness: "error", last_error: "organization_failed" }))).toBe(true);
  });

  it("keeps a stale empty board with a leftover last_error absent, matching the mobile predicates (#22454)", () => {
    // Historical corrupted rows are topics=[] + goal="" + freshness="stale" + last_error="model_error".
    expect(hasSubstantiveBoard(board({ freshness: "stale", last_error: "model_error" }))).toBe(false);
    expect(hasSubstantiveBoard(board({ goal: "   ", freshness: "stale", last_error: "model_error" }))).toBe(false);
    // A genuine error state still has presence so the failure is shown and retried.
    expect(hasSubstantiveBoard(board({ freshness: "error", last_error: "model_error" }))).toBe(true);
    expect(hasSubstantiveBoard(board({ freshness: "error" }))).toBe(true);
    // A stale board that still has real content stays substantive.
    expect(hasSubstantiveBoard(board({ freshness: "stale", last_error: "model_error", topics: [topic()] }))).toBe(true);
    expect(hasSubstantiveBoard(board({ freshness: "stale", goal: "Plan the release", last_error: "model_error" }))).toBe(true);
  });

  it("groups topics into needs_action, handed_off, and resolved in order", () => {
    const grouped = groupConversationTopics([
      topic({ id: "r1", status: "resolved", resolution: "Picked Friday" }),
      topic({ id: "h1", status: "handed_off", todo_id: "todo-1" }),
      topic({ id: "n1", status: "needs_action" }),
      topic({ id: "n2", status: "needs_action" }),
    ]);
    expect(grouped.needsAction.map((x) => x.id)).toEqual(["n1", "n2"]);
    expect(grouped.handedOff.map((x) => x.id)).toEqual(["h1"]);
    expect(grouped.resolved.map((x) => x.id)).toEqual(["r1"]);
  });

  it("identifies queued/unverified handoffs remaining in needs_action as pending delivery", () => {
    expect(isPendingDeliveryTopic(topic({ status: "needs_action", target_conversation_id: "other-chat" }))).toBe(true);
    expect(isPendingDeliveryTopic(topic({ status: "needs_action", todo_id: "todo-1" }))).toBe(true);
    expect(isPendingDeliveryTopic(topic({ status: "needs_action" }))).toBe(false);
    expect(isPendingDeliveryTopic(topic({ status: "handed_off", target_conversation_id: "other-chat" }))).toBe(false);
  });

  it("extracts ?at=<item_id> and builds source links", () => {
    expect(extractAtItemId({ source_item_id: "item-9" })).toBe("item-9");
    expect(extractAtItemId({ source_path: "/persona/chat-1?at=item-42&machine=m1" })).toBe("item-42");
    expect(extractAtItemId({})).toBeUndefined();
    expect(topicSourceHref({ source_path: "/persona/chat-1?at=item-1", source_item_id: "item-1" })).toBe("/persona/chat-1?at=item-1");
    expect(topicSourceHref({ source_item_id: "item-1" }, "/persona/chat-1")).toBe("/persona/chat-1?at=item-1");
    expect(isSameConversationSourcePath("/persona/chat-1?at=item-1", "chat-1")).toBe(true);
    expect(isSameConversationSourcePath("/persona/chat-2?at=item-1", "chat-1")).toBe(false);
  });

  it("maps canonical TodoSummary projections to independent badges without mutating topic state", () => {
    const summary = (over: Partial<TodoSummary>): TodoSummary => ({
      phase: "todo",
      section: "todo",
      reason: "rest",
      rank: 0,
      ...over,
    });
    expect(todoProjectionBadge(undefined)).toBeNull();
    expect(todoProjectionBadge({ state: "missing" })).toEqual({ key: "conversation-topics.todo_missing", tone: "muted" });
    expect(todoProjectionBadge({ state: "unavailable" })).toEqual({ key: "conversation-topics.todo_unavailable", tone: "muted" });
    expect(todoProjectionBadge({ state: "available", summary: summary({ phase: "needs_you", reason: "failed_start" }) })).toEqual({ key: "conversation-topics.todo_failed_start", tone: "red" });
    expect(todoProjectionBadge({ state: "available", summary: summary({ phase: "done", reason: "canceled" }) })).toEqual({ key: "conversation-topics.todo_canceled", tone: "muted" });
    expect(todoProjectionBadge({ state: "available", summary: summary({ phase: "needs_you", reason: "owner_decides" }) })).toEqual({ key: "conversation-topics.todo_needs_you", tone: "attention" });
    expect(todoProjectionBadge({ state: "available", summary: summary({ phase: "working", reason: "agent_running" }) })).toEqual({ key: "conversation-topics.todo_working", tone: "accent" });
    expect(todoProjectionBadge({ state: "available", summary: summary({ phase: "waiting", reason: "parked" }) })).toEqual({ key: "conversation-topics.todo_waiting", tone: "muted" });
    expect(todoProjectionBadge({ state: "available", summary: summary({ phase: "ready", reason: "finished_unseen" }) })).toEqual({ key: "conversation-topics.todo_done", tone: "green" });
    expect(todoProjectionBadge({ state: "available", summary: summary({ phase: "someday", reason: "deferred" }) })).toEqual({ key: "conversation-topics.todo_someday", tone: "muted" });
    expect(todoProjectionBadge({ state: "available", summary: summary({ phase: "todo", reason: "rest" }) })).toEqual({ key: "conversation-topics.todo_open", tone: "muted" });
  });

  it("matches WebSocket conversation_topics invalidations by conversation id and manager", () => {
    expect(topicsEventMatchesConversation({ type: "conversation_topics", conversation: "chat-1", version: 5 }, "chat-1", undefined)).toEqual({ matches: true, version: 5 });
    expect(topicsEventMatchesConversation({ type: "conversation_topics", conversation: "chat-2", version: 5 }, "chat-1", undefined)).toEqual({ matches: false });
    expect(topicsEventMatchesConversation({ type: "conversation_topics", conversation: "chat-1", version: 5, manager: "other" }, "chat-1", "assistant")).toEqual({ matches: false });
    expect(topicsEventMatchesConversation({ type: "conversation_topics", conversation: "chat-1", version: 5, manager: "other" }, "chat-1", "other")).toEqual({ matches: true, version: 5 });
  });
});
