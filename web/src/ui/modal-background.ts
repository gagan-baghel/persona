import { useLayoutEffect, useRef, type RefObject } from "react";

type InertHold = { count: number; was: boolean };
const inertHolds = new WeakMap<HTMLElement, InertHold>();

/** Makes a body portal's background inert without unlocking a pre-existing or another modal's hold on cleanup. */
function holdBackgroundInert(layer: HTMLElement): () => void {
  const held: HTMLElement[] = [];
  for (const child of Array.from(document.body.children)) {
    if (!(child instanceof HTMLElement) || child === layer || child.contains(layer)) continue;
    const existing = inertHolds.get(child);
    if (existing) existing.count++;
    else {
      inertHolds.set(child, { count: 1, was: child.inert });
      child.inert = true;
    }
    held.push(child);
  }
  return () => {
    for (const el of held) {
      const hold = inertHolds.get(el);
      if (!hold) continue;
      hold.count--;
      if (hold.count === 0) {
        el.inert = hold.was;
        inertHolds.delete(el);
      }
    }
  };
}

/** A true modal's body portal: its background is inert while open. Layout cleanup restores it before useModalFocus
 *  returns focus. If a mode switch removed the focused control, the panel takes focus before the background is held. */
export function useModalBackground(layer: RefObject<HTMLElement | null>, panel: RefObject<HTMLElement | null>, open = true): void {
  useLayoutEffect(() => {
    const root = layer.current;
    if (!open || !root) return;
    const el = panel.current;
    if (el && !el.contains(document.activeElement)) el.focus({ preventScroll: true });
    return holdBackgroundInert(root);
  }, [layer, panel, open]);
}

/** An opener that unmounts while its overlay is open gets a replacement ref on close. Give that replacement focus only
 *  when the close otherwise lost it to body; an intentional focus move outside keeps priority (returnFocus's rule). */
export function useReplacementFocus(open: boolean, opener: RefObject<HTMLElement | null>): void {
  const wasOpen = useRef(false);
  if (open) wasOpen.current = true;
  useLayoutEffect(() => {
    if (open || !wasOpen.current) return;
    wasOpen.current = false;
    if ((!document.activeElement || document.activeElement === document.body) && opener.current?.isConnected) opener.current.focus({ preventScroll: true });
  }, [open, opener]);
}
