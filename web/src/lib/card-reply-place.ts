// Where a message sent from a card sits against the card it answers (plan B, docs/assistant/assistant-views.md): a
// presentation-only read of the chat's lines, never what the hub stores, the model reads or chat search finds.
import { createContext } from "react";
import { cardReply } from "./assistant-card-actions";
import { segmentItemIds } from "./chat-search";
import type { ChatLine } from "./turns";

export interface CardReplyPlace {
  /** The card is right above: the previous visible exchange ends with the reply that drew it, nothing in between. */
  attached: boolean;
  /** The card's text item is drawn among these lines: the receipt can scroll back to it. */
  loaded: boolean;
}

/** The text item a card key names (`<item id>/<n>`, AssistantFences.key; the hub's view key). */
export function cardItemOf(view: string): string {
  const slash = view.lastIndexOf("/");
  return slash > 0 ? view.slice(0, slash) : view;
}

/** Each card reply's place, by its message id. `lines` in chat order; null marks any other visible row (a feed card, a
 *  quick result…) that comes between and so breaks "right under its card". */
export function cardReplyPlaces(lines: readonly (ChatLine | null)[]): Map<string, CardReplyPlace> {
  const out = new Map<string, CardReplyPlace>();
  let drawn: Set<string> | undefined;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line?.kind !== "segment" || !line.seg.user) continue;
    const reply = cardReply(line.seg.user.text);
    if (!reply) continue;
    const item = cardItemOf(reply.view);
    drawn ??= new Set(lines.flatMap((l) => (l?.kind === "segment" ? segmentItemIds(l.seg) : [])));
    const prev = i > 0 ? lines[i - 1] : null;
    // the card's reply is that exchange's last words: no other visible answer after it
    const attached = prev?.kind === "segment" && (prev.seg.answer ? prev.seg.answer.id === item : segmentItemIds(prev.seg).includes(item));
    out.set(line.seg.user.id, { attached, loaded: drawn.has(item) });
  }
  return out;
}

/** The chat's card replies' places (ChatView provides them; none: every card reply is a receipt with no jump). */
export const CardReplyPlaces = createContext<ReadonlyMap<string, CardReplyPlace>>(new Map());

/** One line naming what was chosen: the reply's first words, then the form's values. */
export function cardReplySummary(text: string, values: Record<string, string>): string {
  const first = text.split("\n").map((l) => l.trim()).find(Boolean) ?? "";
  const vals = Object.values(values).map((v) => v.trim()).filter(Boolean);
  return [first, ...vals.filter((v) => !first.includes(v))].join(" · ");
}
