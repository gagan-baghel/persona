// A conversation an Inbox item was handed to writes back to it (inbox_suggest with item): the reply or conclusion is
// also a card in that conversation (#5932, docs/assistant/inbox.md "Item actions"). The card is the suggestion as it was
// handed in; the item says whether it can still be sent and how it ended, so nothing here is stored on the card.

import { isDone, type InboxItem } from "./inbox";
import { scoped, type Scope } from "./current-assistant";
import type { FeedItem } from "./feed";
import type { InboxMention, InboxSuggestionAttempt } from "./inbox-events";
import { defaultManager } from "./manager-choice";

/** The card's body (assistant/inbox_handoff_card.go handoffCard). */
export interface HandoffCardBody {
  version: number;
  kind: "reply" | "conclusion" | string;
  /** A conclusion's: "fyi" (worth knowing; OK files it) or "done" (filed at once). */
  outcome?: string;
  text: string;
  mentions?: InboxMention[];
  note?: string;
  recap?: string;
  title: string;
  source: string;
  account?: string;
  sender?: string;
}

export type HandoffCardState =
  /** The item's suggestion is still this one from this conversation: Send / OK works. */
  | { state: "live" }
  /** Persona sent a reply on the user's confirmation; text: what went out. */
  | { state: "sent"; text: string; attempt?: InboxSuggestionAttempt }
  /** Only the current version's confirmed non-delivery may be retried. */
  | { state: "failed"; attempt: InboxSuggestionAttempt; retryable: boolean }
  | { state: "sending" | "uncertain"; attempt: InboxSuggestionAttempt }
  /** The user answered at the source themselves. */
  | { state: "self" }
  /** Handled without this reply going out (OK on a conclusion, Done, read elsewhere, filed by the AI). */
  | { state: "filed" }
  /** The conversation handed in a newer suggestion, or the user turned this one down. */
  | { state: "replaced" }
  /** The item is not here (yet). */
  | { state: "unknown" };

export function handoffCardBody(it: FeedItem): HandoffCardBody | undefined {
  const b = it.body as Partial<HandoffCardBody> | undefined;
  if (!b || typeof b.version !== "number" || typeof b.text !== "string") return undefined;
  return { ...b, version: b.version, text: b.text, kind: b.kind ?? "reply", title: b.title ?? "", source: b.source ?? "" };
}

/** Where the card stands, from the item as the inbox has it now. `newest`: no later card about the item in this
 *  conversation (only the newest one says how the item ended). */
export function handoffCardState(card: HandoffCardBody, conversation: string, item: InboxItem | undefined, newest: boolean): HandoffCardState {
  if (!item) return { state: "unknown" };
  const attempt = handoffCardAttempt(card, conversation, item);
  if (attempt) {
    switch (attempt.status) {
      case "sent": return { state: "sent", text: attempt.text, attempt };
      case "failed": return { state: "failed", attempt, retryable: attempt.retryable && !isDone(item) &&
        item.suggestion?.version === card.version && item.suggestion?.conversation?.session_id === conversation };
      case "sending": return { state: "sending", attempt };
      default: return { state: "uncertain", attempt }; // unknown or a future outcome cannot authorize another send
    }
  }
  if (isDone(item)) {
    if (!newest) return { state: "replaced" };
    if (item.done_by === "source_replied") return { state: "self" };
    if (item.done_by === "replied") {
      const last = [...(item.chain ?? [])].reverse().find((e) => e.kind === "confirmed" || e.kind === "self_replied");
      if (last?.kind === "self_replied") return { state: "self" };
      return { state: "sent", text: last?.detail || card.text };
    }
    return { state: "filed" };
  }
  const s = item.suggestion;
  if (s && s.version === card.version && s.conversation?.session_id === conversation) return { state: "live" };
  return { state: "replaced" };
}

/** Historical cards use their own version's receipt, never the current suggestion's text or delivery. */
function handoffCardAttempt(card: HandoffCardBody, conversation: string, item: InboxItem | undefined): InboxSuggestionAttempt | undefined {
  return item?.suggestion_attempts?.find((a) => a.version === card.version && (!a.conversation || a.conversation.session_id === conversation));
}

/** How many "Wrap up" chips a conversation shows at most, newest hand-off first. */
export const WRAP_UP_MAX = 2;

/** What a "Wrap up" chip says besides its title: a reply waiting to be sent, another suggestion (a conclusion, an
 *  Agent to start) waiting to be confirmed, or nothing while the item is still being worked on. */
export type WrapUpWait = "send" | "confirm" | undefined;

/** The suggestion of item it waiting for the owner, as a Wrap up chip shows it. */
export function wrapUpWait(it: InboxItem): WrapUpWait {
  const s = it.suggestion;
  if (!s || s.target_stale) return undefined;
  if (it.suggestion_attempts?.some((a) => a.version === s.version)) return undefined;
  return s.kind === "reply" ? "send" : "confirm";
}

interface WrapUpCandidate {
  item: InboxItem;
  at: number;
}

function wrapUpCandidates(items: InboxItem[], sid: string): WrapUpCandidate[] {
  const candidates: WrapUpCandidate[] = [];
  for (const item of items) {
    if (isDone(item) || (item.handling?.state === "done" && !item.suggestion)) continue;
    const handoff = item.handoffs?.findLast((h) => h.session_id === sid);
    if (!handoff) continue;
    const at = Date.parse(handoff.at ?? "") || 0;
    if (at >= 0) candidates.push({ item, at });
  }
  return candidates;
}

function newestWrapUps(candidates: WrapUpCandidate[]): InboxItem[] {
  return candidates
    .sort((a, b) => b.at - a.at)
    .slice(0, WRAP_UP_MAX)
    .map(({ item }) => item);
}

/** The open items handed to conversation sid, newest hand-off first: each gets a "Wrap up" chip over the composer.
 *  An item whose handling is done with no suggestion waiting has nothing left to wrap up: it stays in the Inbox,
 *  the one home of the request, and gets no chip. The items themselves, so the list compares equal while they do. */
export function wrapUpItems(items: InboxItem[], sid: string): InboxItem[] {
  return newestWrapUps(wrapUpCandidates(items, sid));
}

function wrapUpItemKey({ id, manager }: InboxItem): string {
  // Match sameItem, including empty and unstamped managers.
  return JSON.stringify([manager || defaultManager(), id]);
}

/** The items the Wrap up entry counts and its tray draws (#24989): the Inbox's own rows plus any routed item only its
 *  history still holds, scoped to the assistant being shown, each item once. The capsule row and the
 *  rows read the same list, so the number on the entry is what opening it shows. */
export function conversationWrapUps(items: InboxItem[], history: InboxItem[], scope: Scope, sid: string): InboxItem[] {
  const candidates = [...wrapUpCandidates(items, sid), ...wrapUpCandidates(history, sid)];
  if (!candidates.length) return [];

  const candidatesByItem = new Map(candidates.map((candidate) => [candidate.item, candidate]));
  const candidateIds = new Set(candidates.map(({ item }) => item.id));
  const candidateKeys = new Set(candidates.map(({ item }) => wrapUpItemKey(item)));
  const hasCandidate = (item: InboxItem) => candidateIds.has(item.id) && candidateKeys.has(wrapUpItemKey(item));

  // Keep earlier versions of candidate identities through scoping. They can suppress a later duplicate.
  // Any current version takes precedence over history, even if it is out of scope or cannot wrap up.
  const current = items.filter(hasCandidate);
  const currentKeys = new Set(current.map(wrapUpItemKey));
  const routed = history.filter((item) => !isDone(item) && hasCandidate(item) && !currentKeys.has(wrapUpItemKey(item)));
  const visible: WrapUpCandidate[] = [];
  for (const item of scoped([...current, ...routed], scope)) {
    if (!candidateKeys.delete(wrapUpItemKey(item))) continue;
    const candidate = candidatesByItem.get(item);
    if (candidate) visible.push(candidate);
  }
  return newestWrapUps(visible);
}
