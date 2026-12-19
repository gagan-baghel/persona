// A row that scrolls sideways when it does not fit (tabs, filter chips, a segmented control wider than its column) has
// no scrollbar, and a mouse wheel only turns up and down: without a trackpad the items past the edge were out of reach
// (#26203). Over such a row the wheel now turns it sideways, until the row reaches the end the turn goes toward; from
// there the turn is the page's again, so the sidebar or page under the row is never stuck. A trackpad's own sideways
// swipe, Shift + wheel and a pinch or Ctrl + wheel stay the browser's. The row also keeps its chosen item in view.
import { useCallback, useEffect, useRef, type RefCallback, type RefObject } from "react";
import { scrollBehavior } from "./stream/motion";

/** What a wheel event says, in the fields this reads. */
export interface WheelTurn {
  deltaX: number;
  deltaY: number;
  deltaMode: number;
  shiftKey: boolean;
  ctrlKey: boolean;
  metaKey: boolean;
}

/** A row's sideways extent, in its own fields. */
export interface RowExtent {
  scrollLeft: number;
  scrollWidth: number;
  clientWidth: number;
}

// a "line" of a wheel that counts in lines (Firefox, some Linux mice): Chrome's own step for one
const LINE_PX = 40;
// a step this long is a wheel's notch, which glides as the page's own wheel scroll does; shorter steps come from a
// trackpad or a free-spinning wheel many times a second and follow it at once (animating each would lag behind)
const NOTCH_PX = 40;
// a glide still on its way counts from where it is going, so quick notches add up instead of restarting from wherever
// the animation had reached
const GLIDE_MS = 500;

/** Where a wheel turn over a sideways row takes it (its new scrollLeft, counted from `from`), or null when the turn is
 *  not the row's: the row fits, it is already at the end the turn goes toward, the turn is mostly sideways already (a
 *  trackpad's swipe, which the browser scrolls), or Shift, Ctrl or ⌘ is held (the browser's own sideways scroll and
 *  zoom). */
export function sidewaysTarget(turn: WheelTurn, row: RowExtent, from = row.scrollLeft): number | null {
  if (turn.shiftKey || turn.ctrlKey || turn.metaKey) return null;
  if (Math.abs(turn.deltaY) <= Math.abs(turn.deltaX)) return null;
  const max = row.scrollWidth - row.clientWidth;
  if (max < 1) return null;
  const step = turn.deltaY * (turn.deltaMode === 1 ? LINE_PX : turn.deltaMode === 2 ? row.clientWidth : 1);
  if (step > 0 ? from >= max - 0.5 : from <= 0.5) return null;
  return Math.min(max, Math.max(0, from + step));
}

/** Turns the wheel sideways over `row` (sidewaysTarget decides when); returns what takes the listener off. Not passive:
 *  a turn the row takes must not also scroll the page under it. */
export function sidewaysWheel(row: HTMLElement): () => void {
  let glide: { to: number; at: number } | null = null;
  const wheel = (e: WheelEvent) => {
    const from = glide && e.timeStamp - glide.at < GLIDE_MS && Math.abs(row.scrollLeft - glide.to) >= 1 ? glide.to : row.scrollLeft;
    const to = sidewaysTarget(e, row, from);
    if (to === null) return;
    e.preventDefault();
    const notch = e.deltaMode !== 0 || Math.abs(e.deltaY) >= NOTCH_PX;
    const behavior = notch ? scrollBehavior() : "auto";
    glide = behavior === "auto" ? null : { to, at: e.timeStamp };
    if (typeof row.scrollTo === "function") row.scrollTo({ left: to, behavior });
    else row.scrollLeft = to;
  };
  row.addEventListener("wheel", wheel, { passive: false });
  return () => row.removeEventListener("wheel", wheel);
}

/** How a row marks its chosen item: a segment, a radio, a tab, a page link or a pressed chip. */
const CHOSEN = '[data-selected="true"], [aria-checked="true"], [aria-selected="true"], [aria-current="page"], [aria-pressed="true"]';
/** Room kept between the chosen item and the row's edges; the end's is the 16 px fade the sidebar's rows draw there. */
const EDGE = { start: 4, end: 16 };

/** Scrolls `row` just enough that its chosen item is inside it (clear of the edges), and not at all when it already
 *  is or the row fits. Measured on screen, so a chosen item inside a segmented track inside the row counts. */
export function revealChosen(row: HTMLElement, behavior: ScrollBehavior): void {
  const on = row.querySelector<HTMLElement>(CHOSEN);
  if (!on || row.scrollWidth - row.clientWidth < 1) return;
  const box = row.getBoundingClientRect();
  const item = on.getBoundingClientRect();
  const dx = item.left < box.left + EDGE.start ? item.left - box.left - EDGE.start
    : item.right > box.right - EDGE.end ? item.right - box.right + EDGE.end : 0;
  if (dx) row.scrollBy?.({ left: dx, behavior });
}

/** The ref for a row that scrolls sideways: the wheel turns it (sidewaysWheel), and, given `chosen` (the choice, any
 *  value that changes with it), the chosen item is scrolled into view, at once on the first draw and gliding after, as
 *  reduced motion allows. Leave `chosen` out where the row keeps its chosen item in view itself or has none. `ref` is
 *  the page's own ref to the same element, kept filled. */
export function useSidewaysRow<T extends HTMLElement = HTMLDivElement>({ chosen, ref }: { chosen?: unknown; ref?: RefObject<T | null> } = {}): RefCallback<T> {
  const row = useRef<T | null>(null);
  const off = useRef<(() => void) | null>(null);
  // a callback ref, so a row drawn later or drawn anew (a list that comes and goes) gets the wheel too; it returns no
  // clean-up, so it also works joined with other refs, which are called with null when the element goes
  const attach = useCallback((el: T | null) => {
    off.current?.();
    off.current = el ? sidewaysWheel(el) : null;
    row.current = el;
    if (ref) ref.current = el;
  }, [ref]);
  const drawn = useRef(false);
  useEffect(() => {
    if (chosen === undefined) return;
    const first = !drawn.current;
    drawn.current = true;
    if (row.current) revealChosen(row.current, first ? "auto" : scrollBehavior());
  }, [chosen]);
  return attach;
}
