// The open Inbox items handed to a conversation that its "Wrap up" chips and entry show (handoff-card.ts has the rest
// of the hand-off card), in a module of its own so that the first screen's reader (the Tasks view's count) does not
// load the card's states with it; handoff-card.ts re-exports these.
import { scoped, type Scope } from "./current-assistant";
import { isDone, type InboxItem } from "./inbox";
import { defaultManager } from "./manager-choice";

/** How many "Wrap up" chips a conversation shows at most, newest hand-off first. */
export const WRAP_UP_MAX = 2;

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
