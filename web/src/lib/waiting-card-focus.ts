// Where the "focus-card" shortcut sends the keyboard, in a module of its own so that the first screen's reader
// (lib/use-shortcuts.ts) does not load the card's key handling in card-keys.ts with it; that module re-exports it.

/** A card shown but not answerable here (a session this page cannot approve): InteractionCard wraps it in a disabled
 *  fieldset, which stops its buttons but not a plain div's focus — so the card's own keys stand down there too. */
export const UNANSWERABLE = "fieldset[disabled]";

/** The first waiting card on the page that is showing and can be answered here (what the "focus-card" shortcut gives
 *  the keyboard). */
export function focusWaitingCard(): boolean {
  const el = [...document.querySelectorAll<HTMLElement>(`[data-card-keys]:not(${UNANSWERABLE} *)`)]
    .find((e) => e.getClientRects().length > 0);
  if (!el) return false;
  el.focus();
  return true;
}
