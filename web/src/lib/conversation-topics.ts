// Conversation Topics Phase 1 client contract (server/internal/assistantwire/conversation_topics.go).
// Server-first thin client: all states, counts, coverage freshness, and linked to-do projections come from the manager.
import { api, enc } from "./api";
import { defaultKnown, messageManager, ownerHeaders, sameManager } from "./manager-choice";
import type { TodoSummary } from "./todo-view-wire";

export const CONVERSATION_TOPICS_FEATURE = "conversation_topics";

export type ConversationTopicsCapability = "available" | "unavailable";
export type ConversationTopicStatus = "needs_action" | "handed_off" | "resolved";
export type ConversationTopicFreshness = "fresh" | "stale" | "incomplete" | "error" | "unknown" | (string & {});
export type ConversationTopicSourceState = "available" | "missing" | "unknown";
export type ConversationTopicTodoState = "available" | "missing" | "unavailable";

export interface ConversationTopicLabels {
  needs_action?: string;
  handed_off?: string;
  resolved?: string;
  fresh?: string;
  stale?: string;
  incomplete?: string;
  error?: string;
  unknown?: string;
  unavailable?: string;
  pending_delivery?: string;
}

export interface ConversationTopicCounts {
  needs_action: number;
  handed_off: number;
  resolved: number;
  total: number;
}

export interface ConversationTopicTodoProjection {
  state: ConversationTopicTodoState;
  summary?: TodoSummary;
}

export interface ConversationTopic {
  id: string;
  title: string;
  status: ConversationTopicStatus;
  resolution?: string;
  todo_id?: string;
  target_conversation_id?: string;
  source_item_id?: string;
  source_path?: string;
  source_state: ConversationTopicSourceState;
  user_override: boolean;
  todo?: ConversationTopicTodoProjection;
  updated_at: string;
}

export interface ConversationTopicBoard {
  logical_conversation_id: string;
  goal: string;
  version: number;
  covered_through_item_id?: string;
  freshness: ConversationTopicFreshness;
  last_error?: string;
  persistent: boolean;
  updated_at: string;
  counts: ConversationTopicCounts;
  topics: ConversationTopic[];
}

export interface ConversationTopicsRead {
  capability: ConversationTopicsCapability;
  board: ConversationTopicBoard | null;
  labels?: ConversationTopicLabels;
}

export interface ConversationTopicAddInput {
  expected_version: number;
  id?: string;
  title: string;
  status?: ConversationTopicStatus;
  resolution?: string;
  todo_id?: string;
  target_conversation_id?: string;
  source_item_id?: string;
}

export interface ConversationTopicPatchInput {
  expected_version: number;
  title?: string;
  status?: ConversationTopicStatus;
  resolution?: string;
  todo_id?: string;
  target_conversation_id?: string;
  source_item_id?: string;
  deleted?: boolean;
}

export interface TopicRequestOptions {
  manager?: string;
  signal?: AbortSignal;
}

function topicsBasePath(sid: string): string {
  return `/assistant/conversations/${enc(sid)}/topics`;
}

export function fetchConversationTopics(sid: string, opts: TopicRequestOptions & { lane?: "background" } = {}): Promise<ConversationTopicsRead> {
  return api<ConversationTopicsRead>(topicsBasePath(sid), {
    headers: ownerHeaders(opts.manager),
    signal: opts.signal,
    lane: opts.lane,
    dedupe: false,
  });
}

export function refreshConversationTopics(sid: string, opts: TopicRequestOptions = {}): Promise<unknown> {
  return api(`${topicsBasePath(sid)}/refresh`, {
    method: "POST",
    headers: ownerHeaders(opts.manager),
    signal: opts.signal,
  });
}

export function addConversationTopic(sid: string, input: ConversationTopicAddInput, opts: TopicRequestOptions = {}): Promise<ConversationTopicsRead> {
  return api<ConversationTopicsRead>(`${topicsBasePath(sid)}/items`, {
    method: "POST",
    json: input,
    headers: ownerHeaders(opts.manager),
    signal: opts.signal,
  });
}

export function patchConversationTopic(sid: string, itemId: string, input: ConversationTopicPatchInput, opts: TopicRequestOptions = {}): Promise<ConversationTopicsRead> {
  return api<ConversationTopicsRead>(`${topicsBasePath(sid)}/items/${enc(itemId)}`, {
    method: "PATCH",
    json: input,
    headers: ownerHeaders(opts.manager),
    signal: opts.signal,
  });
}

/** Whether a board has substantive content or an explicit error/incomplete state worth showing.
 *  This mirrors the iOS/Android hasSubstantivePresence predicate: live topics, a non-empty goal, or an
 *  error/incomplete freshness. A stale board with no topics and no goal stays absent even when a historical
 *  last_error is still set, so a corrupted empty failure row renders zero board (#22454). */
export function hasSubstantiveBoard(board: ConversationTopicBoard | null | undefined): board is ConversationTopicBoard {
  if (!board) return false;
  if (board.topics.length > 0) return true;
  if (board.goal.trim().length > 0) return true;
  if (board.freshness === "incomplete" || board.freshness === "error") return true;
  return false;
}

export interface GroupedConversationTopics {
  needsAction: ConversationTopic[];
  handedOff: ConversationTopic[];
  resolved: ConversationTopic[];
}

/** Groups topics in display order: needs_action pinned first, then handed_off, then resolved. */
export function groupConversationTopics(topics: readonly ConversationTopic[]): GroupedConversationTopics {
  const needsAction: ConversationTopic[] = [];
  const handedOff: ConversationTopic[] = [];
  const resolved: ConversationTopic[] = [];
  for (const topic of topics) {
    if (topic.status === "needs_action") needsAction.push(topic);
    else if (topic.status === "handed_off") handedOff.push(topic);
    else if (topic.status === "resolved") resolved.push(topic);
  }
  return { needsAction, handedOff, resolved };
}

/** Queued/unverified handoffs stay in needs_action while retaining a target reference. */
export function isPendingDeliveryTopic(topic: ConversationTopic): boolean {
  return topic.status === "needs_action" && Boolean(topic.target_conversation_id || topic.todo_id);
}

/** Extracts the anchored message item id from source_item_id or ?at=<item_id> in source_path. */
export function extractAtItemId(topic: Pick<ConversationTopic, "source_item_id" | "source_path">): string | undefined {
  if (topic.source_item_id?.trim()) return topic.source_item_id.trim();
  if (!topic.source_path) return undefined;
  try {
    const parsed = new URL(topic.source_path, "http://placeholder.invalid");
    const at = parsed.searchParams.get("at")?.trim();
    return at || undefined;
  } catch {
    return undefined;
  }
}

/** Builds a clean ?at=<item_id> link target for jumping to a topic's source message. */
export function topicSourceHref(topic: Pick<ConversationTopic, "source_item_id" | "source_path">, currentPath?: string): string | undefined {
  if (topic.source_path) return topic.source_path;
  const at = extractAtItemId(topic);
  if (!at) return undefined;
  const base = currentPath || "/";
  const sep = base.includes("?") ? "&" : "?";
  return `${base}${sep}at=${encodeURIComponent(at)}`;
}

/** Whether source_path targets the same conversation currently open (allowing an in-place jump without remounting). */
export function isSameConversationSourcePath(sourcePath: string | undefined, sid: string): boolean {
  if (!sourcePath) return true;
  try {
    const parsed = new URL(sourcePath, "http://placeholder.invalid");
    const segments = parsed.pathname.split("/").filter(Boolean);
    if (segments.length === 0) return true;
    const last = decodeURIComponent(segments[segments.length - 1] ?? "");
    return last === sid;
  } catch {
    return true;
  }
}

export type TodoBadgeTone = "attention" | "accent" | "green" | "red" | "muted";
export type TodoBadgeKey =
  | "conversation-topics.todo_needs_you"
  | "conversation-topics.todo_working"
  | "conversation-topics.todo_waiting"
  | "conversation-topics.todo_done"
  | "conversation-topics.todo_canceled"
  | "conversation-topics.todo_failed_start"
  | "conversation-topics.todo_someday"
  | "conversation-topics.todo_open"
  | "conversation-topics.todo_missing"
  | "conversation-topics.todo_unavailable";

export interface TodoBadgeDescriptor {
  key: TodoBadgeKey;
  tone: TodoBadgeTone;
}

/** Maps a topic's canonical TodoSummary projection to a concise badge label key and visual tone. */
export function todoProjectionBadge(todo: ConversationTopicTodoProjection | undefined): TodoBadgeDescriptor | null {
  if (!todo) return null;
  if (todo.state === "missing") return { key: "conversation-topics.todo_missing", tone: "muted" };
  if (todo.state === "unavailable") return { key: "conversation-topics.todo_unavailable", tone: "muted" };
  const summary = todo.summary;
  if (!summary) return { key: "conversation-topics.todo_unavailable", tone: "muted" };
  if (summary.reason === "failed_start") return { key: "conversation-topics.todo_failed_start", tone: "red" };
  if (summary.reason === "canceled") return { key: "conversation-topics.todo_canceled", tone: "muted" };
  switch (summary.phase) {
    case "needs_you":
      return { key: "conversation-topics.todo_needs_you", tone: "attention" };
    case "working":
      return { key: "conversation-topics.todo_working", tone: "accent" };
    case "waiting":
      return { key: "conversation-topics.todo_waiting", tone: "muted" };
    case "ready":
    case "done":
      return { key: "conversation-topics.todo_done", tone: "green" };
    case "someday":
      return { key: "conversation-topics.todo_someday", tone: "muted" };
    default:
      return { key: "conversation-topics.todo_open", tone: "muted" };
  }
}

/** Whether a WebSocket `conversation_topics` invalidation event applies to this conversation. */
export function topicsEventMatchesConversation(
  msg: Record<string, unknown>,
  sid: string,
  manager: string | undefined,
): { matches: boolean; version?: number } {
  if (msg.conversation !== sid) return { matches: false };
  if (defaultKnown() && !sameManager(messageManager(msg), manager)) return { matches: false };
  const version = typeof msg.version === "number" && Number.isFinite(msg.version) ? msg.version : undefined;
  return { matches: true, version };
}
