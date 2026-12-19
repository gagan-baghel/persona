/**
 * Pure domain types, wire parsers, grouping, and badge derivation for Conversation Topics Phase 1 (`#19359` / `#19636`).
 * Aligned with `apple/Shared/ConversationTopics.swift` and `server/internal/assistantwire/conversation_topics.go`.
 */
import { phoneWhenText } from './PhoneDate.ts';

export const CONVERSATION_TOPICS_FEATURE: string = 'conversation_topics';
export const TOPIC_RESOLUTION_MAX_CHARS: number = 240;

export type ConversationTopicsCapability = 'available' | 'unavailable' | string;
export type ConversationTopicStatus = 'needs_action' | 'handed_off' | 'resolved' | string;
export type ConversationTopicFreshness = 'fresh' | 'stale' | 'incomplete' | 'error' | 'unavailable' | 'unknown' | string;
export type ConversationTopicSourceState = 'available' | 'missing' | 'unknown' | string;
export type ConversationTopicTodoState = 'available' | 'missing' | 'unavailable' | 'unknown' | string;

export interface ConversationTopicLabels {
  readonly needsAction: string;
  readonly handedOff: string;
  readonly resolved: string;
  readonly fresh: string;
  readonly stale: string;
  readonly incomplete: string;
  readonly error: string;
  readonly unknown: string;
  readonly unavailable: string;
  readonly pendingDelivery: string;
}

export interface ConversationTopicCounts {
  readonly needsAction: number;
  readonly handedOff: number;
  readonly resolved: number;
  readonly total: number;
}

export interface ConversationTopicTodoSummary {
  readonly phase: string;
  readonly reason: string;
}

export interface ConversationTopicTodoProjection {
  readonly state: ConversationTopicTodoState;
  readonly summary: ConversationTopicTodoSummary | null;
}

export interface ConversationTopic {
  readonly id: string;
  readonly title: string;
  readonly status: ConversationTopicStatus;
  readonly resolution: string;
  readonly todoId: string;
  readonly targetConversationId: string;
  readonly sourceItemId: string;
  readonly sourcePath: string;
  readonly sourceState: ConversationTopicSourceState;
  readonly userOverride: boolean;
  readonly todo: ConversationTopicTodoProjection | null;
  readonly updatedAt: string;
}

export interface ConversationTopicBoard {
  readonly logicalConversationId: string;
  readonly goal: string;
  readonly version: number;
  readonly coveredThroughItemId: string;
  readonly freshness: ConversationTopicFreshness;
  readonly lastError: string;
  readonly persistent: boolean;
  readonly updatedAt: string;
  readonly counts: ConversationTopicCounts;
  readonly topics: ConversationTopic[];
}

export interface ConversationTopicsRead {
  readonly capability: ConversationTopicsCapability;
  readonly board: ConversationTopicBoard | null;
  readonly labels: ConversationTopicLabels;
}

export interface GroupedConversationTopics {
  readonly needsAction: ConversationTopic[];
  readonly handedOff: ConversationTopic[];
  readonly resolved: ConversationTopic[];
  readonly other: ConversationTopic[];
}

export interface ConversationTopicsBadge {
  readonly shown: boolean;
  readonly needsAction: number;
  readonly total: number;
}

function asObj(raw: Object | null | undefined): Record<string, Object> | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return raw as Record<string, Object>;
}

function asStr(raw: Object | undefined, fallback: string = ''): string {
  return typeof raw === 'string' ? raw : fallback;
}

function asInt(raw: Object | undefined, fallback: number = 0): number {
  return typeof raw === 'number' && Number.isFinite(raw) ? Math.trunc(raw) : fallback;
}

function asBool(raw: Object | undefined, fallback: boolean = false): boolean {
  return typeof raw === 'boolean' ? raw : fallback;
}

export function emptyTopicLabels(): ConversationTopicLabels {
  return {
    needsAction: '',
    handedOff: '',
    resolved: '',
    fresh: '',
    stale: '',
    incomplete: '',
    error: '',
    unknown: '',
    unavailable: '',
    pendingDelivery: ''
  };
}

export function parseConversationTopicLabels(raw: Object | null | undefined): ConversationTopicLabels {
  const obj = asObj(raw);
  if (!obj) return emptyTopicLabels();
  return {
    needsAction: asStr(obj['needs_action']),
    handedOff: asStr(obj['handed_off']),
    resolved: asStr(obj['resolved']),
    fresh: asStr(obj['fresh']),
    stale: asStr(obj['stale']),
    incomplete: asStr(obj['incomplete']),
    error: asStr(obj['error']),
    unknown: asStr(obj['unknown']),
    unavailable: asStr(obj['unavailable']),
    pendingDelivery: asStr(obj['pending_delivery'])
  };
}

export function parseConversationTopicCounts(raw: Object | null | undefined): ConversationTopicCounts {
  const obj = asObj(raw);
  if (!obj) return { needsAction: 0, handedOff: 0, resolved: 0, total: 0 };
  return {
    needsAction: Math.max(0, asInt(obj['needs_action'], 0)),
    handedOff: Math.max(0, asInt(obj['handed_off'], 0)),
    resolved: Math.max(0, asInt(obj['resolved'], 0)),
    total: Math.max(0, asInt(obj['total'], 0))
  };
}

function parseTodoProjection(raw: Object | null | undefined): ConversationTopicTodoProjection | null {
  const obj = asObj(raw);
  if (!obj) return null;
  const summaryObj = asObj(obj['summary']);
  const summary: ConversationTopicTodoSummary | null = summaryObj
    ? { phase: asStr(summaryObj['phase']), reason: asStr(summaryObj['reason']) }
    : null;
  return {
    state: asStr(obj['state'], 'unavailable'),
    summary
  };
}

export function parseConversationTopic(raw: Object | null | undefined): ConversationTopic | null {
  const obj = asObj(raw);
  if (!obj) return null;
  const id = asStr(obj['id']).trim();
  if (!id) return null;
  return {
    id,
    title: asStr(obj['title']),
    status: asStr(obj['status'], 'unknown'),
    resolution: asStr(obj['resolution']),
    todoId: asStr(obj['todo_id']),
    targetConversationId: asStr(obj['target_conversation_id']),
    sourceItemId: asStr(obj['source_item_id']),
    sourcePath: asStr(obj['source_path']),
    sourceState: asStr(obj['source_state'], 'unknown'),
    userOverride: asBool(obj['user_override'], false),
    todo: parseTodoProjection(obj['todo']),
    updatedAt: asStr(obj['updated_at'])
  };
}

export function parseConversationTopicBoard(raw: Object | null | undefined): ConversationTopicBoard | null {
  const obj = asObj(raw);
  if (!obj) return null;
  const rawTopics = Array.isArray(obj['topics']) ? (obj['topics'] as Object[]) : [];
  const topics: ConversationTopic[] = [];
  for (const entry of rawTopics) {
    const parsed = parseConversationTopic(entry);
    if (parsed) topics.push(parsed);
  }
  return {
    logicalConversationId: asStr(obj['logical_conversation_id']),
    goal: asStr(obj['goal']),
    version: asInt(obj['version'], 0),
    coveredThroughItemId: asStr(obj['covered_through_item_id']),
    freshness: asStr(obj['freshness'], 'unknown'),
    lastError: asStr(obj['last_error']),
    persistent: asBool(obj['persistent'], false),
    updatedAt: asStr(obj['updated_at']),
    counts: parseConversationTopicCounts(obj['counts']),
    topics
  };
}

export function parseConversationTopicsRead(raw: Object | null | undefined): ConversationTopicsRead {
  const obj = asObj(raw);
  if (!obj) {
    return { capability: 'unavailable', board: null, labels: emptyTopicLabels() };
  }
  return {
    capability: asStr(obj['capability'], 'unavailable'),
    board: parseConversationTopicBoard(obj['board']),
    labels: parseConversationTopicLabels(obj['labels'])
  };
}

export function hasSubstantiveTopicsPresence(board: ConversationTopicBoard | null): boolean {
  if (!board) return false;
  return (
    board.counts.total > 0 ||
    board.topics.length > 0 ||
    board.goal.trim().length > 0 ||
    board.freshness === 'error' ||
    board.freshness === 'incomplete'
  );
}

export function groupConversationTopics(topics: readonly ConversationTopic[]): GroupedConversationTopics {
  const needsAction: ConversationTopic[] = [];
  const handedOff: ConversationTopic[] = [];
  const resolved: ConversationTopic[] = [];
  const other: ConversationTopic[] = [];
  for (const topic of topics) {
    if (topic.status === 'needs_action') needsAction.push(topic);
    else if (topic.status === 'handed_off') handedOff.push(topic);
    else if (topic.status === 'resolved') resolved.push(topic);
    else other.push(topic);
  }
  return { needsAction, handedOff, resolved, other };
}

export function computeTopicsBadge(board: ConversationTopicBoard | null, ready: boolean): ConversationTopicsBadge {
  if (!ready || !board || !hasSubstantiveTopicsPresence(board)) {
    return { shown: false, needsAction: 0, total: 0 };
  }
  const total = Math.max(board.counts.total, board.topics.length);
  const needsAction = board.counts.needsAction;
  return {
    shown: needsAction > 0 || total > 0,
    needsAction,
    total
  };
}

export function isTopicPendingDelivery(topic: ConversationTopic): boolean {
  return (
    topic.status === 'needs_action' &&
    (topic.targetConversationId.trim().length > 0 || topic.todoId.trim().length > 0)
  );
}

export function canJumpTopicSource(topic: ConversationTopic): boolean {
  return topic.sourceState === 'available' && topic.sourceItemId.trim().length > 0;
}

export function encodeTopicSegment(raw: string): string {
  return encodeURIComponent(raw);
}

/** Trims and caps a resolution note at 240 characters (`#21132`). */
export function normalizeTopicResolutionNote(raw: string): string {
  const trimmed = (raw || '').trim();
  if (trimmed.length <= TOPIC_RESOLUTION_MAX_CHARS) return trimmed;
  return trimmed.slice(0, TOPIC_RESOLUTION_MAX_CHARS).trim();
}

/** Returns true when a topic resolution note is non-empty and within the 240-char limit. */
export function validTopicResolutionNote(raw: string): boolean {
  const trimmed = (raw || '').trim();
  return trimmed.length > 0 && trimmed.length <= TOPIC_RESOLUTION_MAX_CHARS;
}

/** Returns true when an open topic already carries a non-empty resolution note and can resolve without re-prompting. */
export function canResolveTopicDirectly(topic: ConversationTopic): boolean {
  return topic.status !== 'resolved' && validTopicResolutionNote(topic.resolution);
}

/** Formats `topic.updatedAt` according to Design System 5.8 Time Rule (rejects zero/invalid stamps). */
export function formatTopicUpdatedWhen(
  updatedAt: string,
  locale: string = 'en',
  nowMs: number = Date.now(),
  timeZone?: string
): string {
  const raw = (updatedAt || '').trim();
  if (!raw) return '';
  return phoneWhenText(raw, nowMs, locale, timeZone);
}
