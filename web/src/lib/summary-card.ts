// The progress summary in the capsule row (#25535, replacing the card pinned to the top of the chat, #23000): the hub marks
// the summary it keeps current with `pin: "top"` (docs/assistant/owner-utterances.md "Progress"). The web no longer draws
// it at the top: the main chat's capsule row ends with a Summary entry that opens it in a tray, and the transcript draws
// it as one line that opens the same tray. The entry's number is the card's `entry_count` and its "new" is the card's
// `needs_look`, both the hub's (clients only read them); opening it sends the card action `opened` (#24076).
import type { AssistantView } from "./extension-wire";
import { api } from "./api";
import { actionsPath } from "./assistant-view-store";
import { uuid } from "./format";

/** The conversation's summary: the newest card the hub pins (it keeps at most one). */
export function summaryCard(views: Record<string, AssistantView>): AssistantView | undefined {
  let out: AssistantView | undefined;
  for (const v of Object.values(views)) {
    if (v.pin !== "top") continue;
    if (!out || v.created_at > out.created_at || (v.created_at === out.created_at && v.id > out.id)) out = v;
  }
  return out;
}

/** The summary's one number on its entry: the hub's `entry_count`, 0 from a hub without it (the entry shows none). */
export const summaryCount = (card: AssistantView | undefined): number => {
  const n = card?.view.entry_count;
  return typeof n === "number" && Number.isFinite(n) && n > 0 ? Math.floor(n) : 0;
};

/** Whether the summary still needs the owner's look: the hub's `needs_look`, never worked out here. */
export const summaryIsNew = (card: AssistantView | undefined): boolean => card?.view.needs_look === true;

/** What the summary says under its title: the text of its leading section keyed `status` (its update time), "" without
 *  one. The hub's words. */
export function summaryStatus(card: AssistantView | undefined): string {
  const first = card?.view.sections?.[0];
  if (first?.key !== "status") return "";
  for (const it of first.items ?? []) if (it?.type === "text" && typeof it.text === "string" && it.text) return it.text;
  return "";
}

const OPEN_EVENT = "persona:summary-open";

/** Asks the conversation's capsule row to open the Summary tray (the transcript's summary line). */
export function requestSummaryTray(conversation: string): void {
  window.dispatchEvent(new CustomEvent(OPEN_EVENT, { detail: conversation }));
}

/** Listens for requestSummaryTray on `conversation`; returns the unsubscribe. */
export function onSummaryTrayRequest(conversation: string, open: () => void): () => void {
  const listener = (event: Event) => {
    if ((event as CustomEvent).detail === conversation) open();
  };
  window.addEventListener(OPEN_EVENT, listener);
  return () => window.removeEventListener(OPEN_EVENT, listener);
}

/**
 * Tells the hub the owner opened the summary, so what it showed no longer needs their look on any device (#24076): the
 * card action `opened` on the actions route. Only while the hub says it is new; nothing is recorded on this side (the
 * hub draws the card again without needs_look). A 409 (no longer the newest card), a 400 (a hub without it) or a
 * network failure changes nothing: the card stays as the hub has it.
 */
export function openedSummary(conversation: string, card: AssistantView | undefined): void {
  if (!card || !summaryIsNew(card)) return;
  void api(actionsPath(conversation, card.id), { method: "POST", json: { action: "opened", client_msg_id: uuid() } }).catch(() => {});
}
