// What waits above the composer's input (#29430), in the order the sent message reads it: attachments (pictures, then
// files), references (context chips, forwards, the quote, the comments), then pasted text. Past STAGED_MAX it scrolls
// inside, so the field keeps its room, and fades the edge that has more past it as a folded bubble does (fold-scroll.tsx).
// It clips only while it scrolls: under the cap a tile's corner ×, its touch area and focus rings reach past its edge
// as they do elsewhere. Something added while it scrolls is scrolled into its view, so its arrival is seen.
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { STAGED_MAX } from "./dock";
import { useFoldScroll } from "./fold-scroll";

/** One staged item: a picture or file tile, a context chip, a forward, the quote, a comment, a pasted-text chip. */
const ITEM = "[data-attachment-id], [data-composer-attachments] > [data-state], [data-context-chips] > *, [data-forward-bar], [data-quote-bar], [data-comment-preview], [data-pasted-chip]";

/** Scrolls `box` the least that shows all of `item` (never the page around it, as scrollIntoView would). */
function reveal(box: HTMLElement, item: Element) {
  const b = box.getBoundingClientRect();
  const r = item.getBoundingClientRect();
  if (r.top < b.top) box.scrollTop -= b.top - r.top;
  else if (r.bottom > b.bottom) box.scrollTop += Math.min(r.bottom - b.bottom, r.top - b.top);
}

export function ComposerStagedArea({ children }: { children: ReactNode }) {
  const outer = useRef<HTMLDivElement>(null);
  const inner = useRef<HTMLDivElement>(null);
  // whether it scrolls, and how tall its items are: a new item under a full area brings back the fade under it
  const [size, setSize] = useState({ scrolls: false, height: 0 });
  const { scrolls } = size;
  useLayoutEffect(() => {
    const box = outer.current;
    const list = inner.current;
    if (!box || !list || typeof ResizeObserver === "undefined") return;
    const measure = () => {
      const height = list.offsetHeight;
      const next = height > box.clientHeight + 1;
      setSize((cur) => (cur.scrolls === next && cur.height === height ? cur : { scrolls: next, height }));
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(box);
    ro.observe(list);
    return () => ro.disconnect();
  }, []);
  // the last item added, until the area scrolls and can show it
  const arrived = useRef<Element | null>(null);
  useEffect(() => {
    const list = inner.current;
    if (!list || typeof MutationObserver === "undefined") return;
    const mo = new MutationObserver((records) => {
      for (const r of records) for (const n of r.addedNodes) {
        if (!(n instanceof Element)) continue;
        const item = n.matches(ITEM) ? n : n.querySelector(ITEM);
        if (item) arrived.current = item;
      }
      const box = outer.current;
      if (box && arrived.current && box.scrollHeight > box.clientHeight + 1 && getComputedStyle(box).overflowY !== "visible") {
        reveal(box, arrived.current);
        arrived.current = null;
      }
    });
    mo.observe(list, { childList: true, subtree: true });
    return () => mo.disconnect();
  }, []);
  useLayoutEffect(() => {
    const box = outer.current;
    const item = arrived.current;
    // measured after each arrival: one that fits under the cap needs no scroll, and is forgotten
    arrived.current = null;
    if (box && scrolls && item?.isConnected) reveal(box, item);
  }, [scrolls, size.height]);
  const { style: fade, ...fold } = useFoldScroll(outer, scrolls, [size.height]);
  return (
    <div
      ref={outer}
      data-composer-staged-area
      {...fold}
      className={scrolls ? "overflow-y-auto overscroll-contain" : undefined}
      style={{ maxHeight: STAGED_MAX, ...fade }}
    >
      <div ref={inner} className="flex flex-col gap-1.5">
        {children}
      </div>
    </div>
  );
}
