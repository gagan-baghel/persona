// A waiting card taller than the room left for it in the box it scrolls in (the dock's cards over the composer, a tray's
// list) keeps its answer row in view at that box's bottom edge (Card's sticky footer, #3112), while what the row answers
// (the title, the command) is out of view above it. Then the row says what it answers, and the stack says how many cards
// it holds (docs/design/DESIGN_SYSTEM.md 4.8): never an Allow next to nothing.
import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";

/** The nearest ancestor that scrolls vertically: where a card's sticky answer row sticks. */
export function scrollBox(el: Element | null): HTMLElement | null {
  for (let p = el?.parentElement; p; p = p.parentElement) {
    const y = getComputedStyle(p).overflowY;
    if (y === "auto" || y === "scroll") return p;
  }
  return null;
}

/** Whether the end of a card's body (`end`, a zero-height mark under it) is out of view below `boxBottom`, the box's
 *  bottom edge less the answer row stuck there: the row then stands away from what it answers. Above is not "below". */
export function cutBelow(visible: boolean, end: { top: number }, boxBottom: number): boolean {
  return !visible && end.top >= boxBottom - 1;
}

/** What a card's observer says of it: `cut`, the end of its body is out of view below its answer row (under the row
 *  stuck at the box's bottom edge, or below the box); `titleShown`, its title is wholly in view above that row. */
export interface CardCut {
  cut: boolean;
  titleShown: boolean;
}

const IN_VIEW: CardCut = { cut: false, titleShown: true };

/** CardCut for a card's end mark `end`, its title `title` and its answer row `row`, kept current as the box scrolls and
 *  its cards come and go (one IntersectionObserver for both, no scroll listener). The row's height, read once, is taken
 *  off the box's bottom: what is under the stuck row is out of view as well. Everything in view where there is no
 *  observer (tests, older browsers). */
export function useCardCut(end: RefObject<HTMLElement | null>, title: RefObject<HTMLElement | null>, row: RefObject<HTMLElement | null>): CardCut {
  const [state, setState] = useState<CardCut>(IN_VIEW);
  useEffect(() => {
    const el = end.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    const head = title.current;
    const covered = Math.max(0, Math.round(row.current?.offsetHeight ?? 0));
    const io = new IntersectionObserver((entries) => setState((had) => {
      let next = had;
      for (const e of entries) {
        if (e.target === el) {
          const cut = cutBelow(e.isIntersecting, e.boundingClientRect, e.rootBounds?.bottom ?? innerHeight - covered);
          if (cut !== next.cut) next = { ...next, cut };
        } else if (e.target === head) {
          const titleShown = e.isIntersecting && e.intersectionRatio >= 0.99;
          if (titleShown !== next.titleShown) next = { ...next, titleShown };
        }
      }
      return next;
    }), { root: scrollBox(el), rootMargin: `0px 0px -${covered}px 0px`, threshold: [0, 1] });
    io.observe(el);
    if (head) io.observe(head);
    return () => io.disconnect();
  }, [end, title, row]);
  return state;
}

/** Whether `need` pixels from `top` (a block's top within its scroll box's content) end above the box's answer row:
 *  `room` is the box's visible height, `row` the sticky answer row's height stuck at its bottom. */
export function fitsAboveRow(top: number, need: number, room: number, row: number): boolean {
  return top + need <= room - row + 1;
}

/**
 * Whether a block of `need`-measured height fits in view in the box its card scrolls in, above the card's sticky answer
 * row ([data-card-actions]): a plan card's mode rows (#23693, the owner's option B, 2026-12-06), which the card offers in
 * its panel instead when they do not. The block's own height is read while it is drawn and kept, so drawing something
 * shorter in its place never flips the answer back; read again as the box changes size (the keyboard, the window).
 * Everything fits where there is no scroll box or no ResizeObserver (tests, a card in a page).
 */
export function useFitsAboveRow(slot: RefObject<HTMLElement | null>): boolean {
  const [fits, setFits] = useState(true);
  const need = useRef(0);
  useLayoutEffect(() => {
    const el = slot.current;
    const box = scrollBox(el);
    if (!el || !box) return;
    const measure = () => {
      if (fits || !need.current) need.current = Math.max(need.current, el.offsetHeight);
      const row = el.closest("[data-pending-card], [data-card]")?.querySelector<HTMLElement>("[data-card-actions]")?.offsetHeight ?? 0;
      const top = el.getBoundingClientRect().top - box.getBoundingClientRect().top + box.scrollTop;
      const next = fitsAboveRow(top, need.current, box.clientHeight, row);
      setFits((had) => (had === next ? had : next));
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(box);
    return () => ro.disconnect();
  }, [slot, fits]);
  return fits;
}
