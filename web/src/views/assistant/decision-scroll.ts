import type { ScrollMode } from "../../lib/chat-scroll-fsm";
import { REPIN_AT_BOTTOM, REPIN_NEAR } from "../../lib/disclosure";

const FOLD_GAP = 60;
// Extend the input window on each matching scroll event so a touch fling still counts after touchend.
const INPUT_IDLE_MS = 250;

export interface DecisionScroll {
  input(view: HTMLElement, movement: number | KeyboardEvent): boolean;
  moved(view: HTMLElement, delta: number, mode: ScrollMode, dragging: boolean): boolean;
  end(): void;
}

function keyDirection(view: HTMLElement, event: KeyboardEvent): number {
  const target = event.target;
  if (!(target instanceof Element) || (target !== document.body && !view.contains(target))) return 0;
  if (event.altKey || event.ctrlKey || event.metaKey) return 0;
  if (event.key === " ") return target.closest("button, [role=button]") ? 0 : event.shiftKey ? -1 : 1;
  if (["ArrowUp", "PageUp", "Home"].includes(event.key)) return -1;
  return ["ArrowDown", "PageDown", "End"].includes(event.key) ? 1 : 0;
}

/** The chat owns scrollTop and following. The dock only acts on matching input and movement at a stable layout. */
export function watchDecisionScroll(collapse: () => void, reopen: () => boolean): DecisionScroll {
  let input: { view: HTMLElement; range: number; direction: number; at: number } | undefined;
  const rangeOf = (view: HTMLElement) => view.scrollHeight - view.clientHeight;
  return {
    input(view, movement) {
      const direction = typeof movement === "number" ? Math.sign(movement) : keyDirection(view, movement);
      const range = rangeOf(view);
      input = { view, range, direction, at: performance.now() };
      // Folding can extend the viewport all the way to the tail. A new down gesture can then reach it without a scroll event.
      return direction > 0 && range - view.scrollTop <= REPIN_AT_BOTTOM && reopen();
    },
    moved(view, delta, mode, dragging) {
      if (!delta || input?.view !== view) return false;
      const range = rangeOf(view);
      if (range !== input.range) {
        input.range = range;
        return false;
      }
      const now = performance.now();
      if (!dragging && (Math.sign(delta) !== input.direction || now - input.at > INPUT_IDLE_MS)) return false;
      input.at = now;
      const gap = range - view.scrollTop;
      if (mode === "reading" && delta < 0 && gap > FOLD_GAP) collapse();
      return mode === "following" && delta > 0 && gap < REPIN_NEAR && reopen();
    },
    end: reopen,
  };
}
