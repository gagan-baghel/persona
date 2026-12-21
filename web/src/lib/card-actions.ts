// The secondary actions a pending card offers, as the hub declares them on the card (`card.actions`, #24104 and
// #24221, spec/fixtures/card-actions): a client draws each listed action and no other, disabled where the hub says so.
// A card that carries no `card` (from a hub before #24104) keeps the rule each card worked out before, which its caller
// passes as the fallback. Where and under which words an action is drawn stays the client's (the fixture's README).
import type { PendingCardActionKey } from "./card-actions-wire";

export interface CardOffer {
  /** Drawn on the card. */
  offered: boolean;
  /** Drawn but not usable, for a reason the hub knows (a decision with no review round to dismiss). */
  disabled: boolean;
}

/** What `card` declares, by action key: undefined for no card at all (a hub before #24104), so the caller falls back. A
 *  card with no `actions` offers none. */
function declared(card: unknown): Map<string, boolean> | undefined {
  if (!card || typeof card !== "object") return undefined;
  const actions = (card as { actions?: unknown }).actions;
  const out = new Map<string, boolean>();
  if (!Array.isArray(actions)) return out;
  for (const a of actions) {
    if (a && typeof a === "object" && typeof (a as { key?: unknown }).key === "string") {
      out.set((a as { key: string }).key, (a as { disabled?: unknown }).disabled === true);
    }
  }
  return out;
}

/** Whether `card` offers `key`, and whether it is usable; `fallback` (offered, never hub-disabled) without a card. */
export function cardOffer(card: unknown, key: PendingCardActionKey, fallback: boolean): CardOffer {
  const listed = declared(card);
  if (!listed) return { offered: fallback, disabled: false };
  return listed.has(key) ? { offered: true, disabled: listed.get(key) === true } : { offered: false, disabled: false };
}

/** The raw action the hub listed for `key` (its `target` destination included), or undefined when not listed. */
export function cardAction(card: unknown, key: PendingCardActionKey): { key: string; disabled?: boolean; target?: string } | undefined {
  if (!card || typeof card !== "object") return undefined;
  const actions = (card as { actions?: unknown }).actions;
  if (!Array.isArray(actions)) return undefined;
  return actions.find((a) => a && typeof a === "object" && (a as { key?: unknown }).key === key) as
    | { key: string; disabled?: boolean; target?: string }
    | undefined;
}

/** Whether a card carries the hub's declaration at all (`card`), so a caller can tell a declared "none" from an old hub. */
export function declaresActions(card: unknown): boolean {
  return declared(card) !== undefined;
}

/** Whether an Agent's card offers Leave to computer: as the hub declares it, else wherever it may (`no_hand_back`). */
export function offersHandBack(ix: { card?: unknown; no_hand_back?: boolean }): boolean {
  return cardOffer(ix.card, "hand_back", !ix.no_hand_back).offered;
}
