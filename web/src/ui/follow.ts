// What moves on a page when a panel beside it takes or gives back its room (ui/panel-motion.ts, the sidebar's
// lib/sidebar-transition.ts): the page's parts that slide along, read from the two layouts, and the curves. Kept apart
// from the panel motion itself because the sidebar's is on the first screen and the side panels' is not.
import { prefersReducedMotion } from "./stream/motion";

/** How long a panel takes to open, and to go. */
export const PANEL_OPEN_MS = 320;
export const PANEL_CLOSE_MS = 240;
/** The longest a panel waits off screen for what it shows (a part loaded on first use) before it moves anyway. */
export const PANEL_WAIT_MS = 500;
/** Opening: fast, then settling gently into place, never past it (a spring's overshoot read as a wobble, the owner
 *  2026-12-03). */
export const OPEN_EASE = "cubic-bezier(0.22, 1, 0.36, 1)";
/** Easing out of the way: quick at first, no overshoot. */
export const CLOSE_EASE = "cubic-bezier(0.32, 0.72, 0, 1)";

/** Whether things move at all here (no Web Animations in tests, or the reader asked for less motion). */
export const canMove = (el: Element | null | undefined): el is HTMLElement =>
  Boolean(el && typeof (el as HTMLElement).animate === "function" && !prefersReducedMotion());

/** One moving part of the page: where it is drawn in the layout without the panel's room taken (`x`, `y` from where
 *  the layout with it puts it). */
export interface Follower {
  el: HTMLElement;
  dx: number;
  dy: number;
}

type Box = Pick<DOMRect, "left" | "top" | "width" | "height">;
const same = (a: number, b: number) => Math.abs(a - b) < 0.5;

/** An element's children as boxes: one drawn as its children (`display: contents`, a header's group of buttons) is
 *  looked through. */
function boxed(el: Element, out: HTMLElement[] = []): HTMLElement[] {
  for (const child of el.children) {
    if (!(child instanceof HTMLElement)) continue;
    if (getComputedStyle(child).display === "contents") boxed(child, out);
    else out.push(child);
  }
  return out;
}

/**
 * The page's parts that move when `change` lays it out again: read before and after it (layouts, no paint between),
 * leaving the page as `change` left it. `dx`/`dy` take a part from where it was to where it is now.
 */
export function followersOf(page: HTMLElement, change: () => void, depth = 11, most = 48, read: (el: HTMLElement) => Box = (el) => el.getBoundingClientRect()): Follower[] {
  const before = new Map<HTMLElement, Box>();
  // breadth first, so a busy subtree cannot use up the count before the page's other parts are seen
  let level: HTMLElement[] = [page];
  for (let d = 0; d < depth && level.length && before.size < most * 8; d++) {
    const next: HTMLElement[] = [];
    for (const parent of level) {
      for (const child of boxed(parent)) {
        if (before.size >= most * 8) continue;
        const box = read(child);
        if (!box.width && !box.height) continue;
        before.set(child, box);
        next.push(child);
      }
    }
    level = next;
  }
  change();
  const out: Follower[] = [];
  const moved = (el: HTMLElement) => {
    const style = getComputedStyle(el);
    const set = (v: string | undefined) => Boolean(v) && v !== "none";
    return set(style.transform) || set(style.translate) || style.position === "fixed";
  };
  const visit = (parent: HTMLElement) => {
    for (const child of boxed(parent)) {
      if (out.length >= most) continue;
      const was = before.get(child);
      if (!was) continue;
      const now = read(child);
      const dx = was.left - now.left, dy = was.top - now.top;
      if (!same(was.width, now.width) || !same(was.height, now.height)) {
        // one edge kept, the other moved (a full-width scroller, a header): its parts may keep their size and move
        // on their own; both edges moved (a centered column the panel narrows): it follows by its start, where
        // reading starts, and takes its new width (its lines' new wrap) where the page takes its layout
        const bothMoved = !same(dx, 0) && !same(was.left + was.width, now.left + now.width);
        // (across only: its new height is its lines' new wrap, not a move, and a chat held at its end keeps its end)
        if (bothMoved && !moved(child)) out.push({ el: child, dx, dy: 0 });
        else visit(child);
        continue;
      }
      if (same(dx, 0) && same(dy, 0)) continue; // stays where it is, and all in it
      // something of its own already drawn moved (a centered banner's translate, a list row's transform): its parts
      // move instead, so its own stays as it is
      if (moved(child)) {
        visit(child);
        continue;
      }
      out.push({ el: child, dx, dy });
    }
  };
  visit(page);
  return out;
}

/** Where a running motion draws `el` now, as a translation (0, 0 when nothing moves it). */
export function drawnShift(el: HTMLElement): [number, number] {
  const m = getComputedStyle(el).transform;
  if (!m || m === "none") return [0, 0];
  const v = /matrix(3d)?\(([^)]*)\)/.exec(m)?.[2].split(",").map(Number);
  if (!v) return [0, 0];
  return v.length === 16 ? [v[12], v[13]] : [v[4], v[5]];
}

