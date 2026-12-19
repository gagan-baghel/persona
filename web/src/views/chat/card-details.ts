// A waiting card's Details in the side panel (#24195; DESIGN_SYSTEM 3.10.1: a fold in the bottom decision area opens a
// panel, the desktop's side panel, still named Details). The card hands its Details over by key and opens the panel;
// the panel (CardDetailsPanel) gives back the element to draw them in, and the card draws them there itself through a
// portal, so they keep the card's context and change as the card does. As the Inbox chat does (views/inbox/chat-panel.ts).
import { useSyncExternalStore } from "react";
import { closePanel, getPanel, openPanel } from "../../lib/panel";

export interface CardDetailsShown {
  /** The panel's title: what the card is about, in its own words. */
  title: string;
  /** Where the panel draws them, once it is open. */
  target?: HTMLElement;
}

const shown = new Map<string, CardDetailsShown>();
const listeners = new Set<() => void>();
const changed = () => listeners.forEach((l) => l());

/** Card `key`'s Details in the side panel, titled `title`. */
export function openCardDetails(key: string, title: string) {
  shown.set(key, { ...shown.get(key), title });
  changed();
  const p = getPanel();
  if (p?.kind !== "card-details" || p.key !== key) openPanel({ kind: "card-details", key });
}

/** Closes card `key`'s Details if the panel shows them. */
export function closeCardDetails(key: string) {
  const p = getPanel();
  if (p?.kind === "card-details" && p.key === key) closePanel();
}

/** The card is gone (answered, or the page moved on): its Details go with it. */
export function forgetCardDetails(key: string) {
  closeCardDetails(key);
  if (shown.delete(key)) changed();
}

/** The panel's element for card `key` (null once the panel closes). */
export function setCardDetailsTarget(key: string, el: HTMLElement | null) {
  const s = shown.get(key);
  if (!s || s.target === (el ?? undefined)) return;
  shown.set(key, { ...s, target: el ?? undefined });
  changed();
}

const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
};

export function useCardDetails(key: string): CardDetailsShown | undefined {
  return useSyncExternalStore(subscribe, () => shown.get(key), () => shown.get(key));
}
