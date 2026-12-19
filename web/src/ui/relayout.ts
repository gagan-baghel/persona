// The page taking its new layout once a side panel has moved (ui/panel-motion.ts; not the sidebar, whose left edge
// moves with the page's, lib/sidebar-motion.ts): where the browser has View Transitions, the change is cross-faded over
// RELAYOUT_MS instead of drawn at once, so a chat column the panel narrows (or widens) does not jump to its new line
// wrap: the page's old picture fades into its new one, and the panel is drawn above both. Loaded with the panel motion,
// never on the first screen.
import { prefersReducedMotion } from "./stream/motion";

/** How long the page's old picture takes to fade into its new layout. */
export const RELAYOUT_MS = 180;

const PAGE = "persona-relayout-page";
/** The class of what lies over the page (view-transition-class). */
const OVER = "persona-relayout-over";
let styled = false;

function style() {
  if (styled) return;
  styled = true;
  const el = document.createElement("style");
  el.dataset.relayout = "";
  // the rest of the window does not change: no fade of it. The page's pictures keep their own size, pinned to its left
  // edge, which a right-hand panel does not move (its lines are not stretched while its box changes width); what lies
  // over it takes its new place at once, its pictures never scaled (a picture with its overflow, scaled from its old
  // box to its new one, was drawn five times its size)
  el.textContent = `::view-transition-old(root),::view-transition-new(root){animation:none}
::view-transition-group(${PAGE}){animation-duration:${RELAYOUT_MS}ms;animation-timing-function:ease-out}
::view-transition-old(${PAGE}),::view-transition-new(${PAGE}){height:100%;width:auto;object-fit:none;object-position:left top;animation-duration:${RELAYOUT_MS}ms}
::view-transition-group(*.${OVER}){animation:none}
::view-transition-old(*.${OVER}){display:none}
::view-transition-new(*.${OVER}){animation:none;width:auto;height:auto;object-fit:none;object-position:left top}`;
  document.head.append(el);
}

/**
 * Runs `change` (which lays `page` out anew) as a cross-fade of the page's pictures, `over` drawn above it; at once where
 * there are no View Transitions or the reader asked for less motion.
 */
export function relayout(page: HTMLElement | null, over: (HTMLElement | null)[], change: () => void) {
  const start = (document as Document & { startViewTransition?: (update: () => void) => { finished: Promise<void> } }).startViewTransition;
  if (!page || typeof start !== "function" || prefersReducedMotion()) {
    change();
    return;
  }
  style();
  const named = [page, ...over.filter((el): el is HTMLElement => Boolean(el))];
  named.forEach((el, i) => {
    el.style.setProperty("view-transition-name", i ? `${PAGE}-over-${i}` : PAGE);
    if (i) el.style.setProperty("view-transition-class", OVER);
  });
  const done = () => named.forEach((el) => {
    el.style.removeProperty("view-transition-name");
    el.style.removeProperty("view-transition-class");
  });
  try {
    start.call(document, change).finished.then(done, done);
  } catch {
    done();
    change();
  }
}
