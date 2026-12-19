import { Fragment, useEffect, useId, useLayoutEffect, useReducer, useRef, useState, type ComponentProps, type MouseEvent, type ReactNode, type RefObject } from "react";
import { EASE } from "../../ui/atoms";
import { placePickerCard } from "../../ui/overlay";

const CARD_WIDTH = 280;
const EDGE = 8;
// Compact @ popover cap matching iOS MentionMenu (5.5 rows + chrome, never more than 40% of available space):
// - Fine pointer: 5.5 × 36px rows + 24px heading + 34px footer + 12px padding = 268px (fallback room: 268 / 0.4 = 670px)
// - Coarse pointer: 5.5 × 44px rows + 24px heading + 30px chrome = 296px (fallback room: 296 / 0.4 = 740px)
const AT_PANEL_MAX_H = "max-h-[min(268px,calc(var(--kb-h)*0.4),calc(var(--picker-room,670px)*0.4))] [@media(pointer:coarse)]:max-h-[min(296px,calc(var(--kb-h)*0.4),calc(var(--picker-room,740px)*0.4))]";
const DEFAULT_PANEL_MAX_H = "max-h-[min(400px,calc(var(--kb-h)*0.5),var(--picker-room,400px))]";
const AT_INSIDE_DETAIL_MIN_CARD_H = 220;
type Place = { side: "inside" | "left" | "right"; top: number; height: number; clippedTitle: boolean };
export type PickerButton = ComponentProps<"button">;

/** Presentation only. Callers own their selection, IME, and what confirming a row does. */
export function PickerMenu<T>({ items, current, label, itemKey, group, renderRow, onHover, onPick,
  title, detail, hasDetails, describedBy, header, footer, empty, root, mode, wide = true, onBlur,
  listId, onActiveOptionChange, onKeyDown,
}: {
  items: T[]; current: number; label: string; itemKey: (item: T) => string;
  group?: (item: T) => string; renderRow: (item: T, props: PickerButton) => ReactNode;
  onHover: (i: number) => void; onPick: (item: T) => void;
  title?: string; detail?: ReactNode; hasDetails: boolean; describedBy?: (item: T, index: number) => string | undefined;
  header?: ReactNode; footer?: ReactNode; empty?: ReactNode;
  root?: RefObject<HTMLDivElement | null>; mode: "at" | "plus" | "slash"; wide?: boolean;
  onBlur?: ComponentProps<"div">["onBlur"];
  listId?: string;
  onActiveOptionChange?: (optionId: string | undefined) => void;
  onKeyDown?: ComponentProps<"div">["onKeyDown"];
}) {
  const detailId = useId();
  const fallbackListId = useId();
  const resolvedListId = listId ?? fallbackListId;
  const activeOptionId = items.length > 0 && current >= 0 && current < items.length
    ? `${resolvedListId}-opt-${current}` : undefined;
  const reportActive = useRef(onActiveOptionChange);
  reportActive.current = onActiveOptionChange;
  useEffect(() => {
    reportActive.current?.(activeOptionId);
  }, [activeOptionId]);
  useEffect(() => () => reportActive.current?.(undefined), []);
  const panel = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const active = useRef<HTMLButtonElement>(null);
  const glide = useRef<HTMLSpanElement>(null);
  const card = useRef<HTMLDivElement>(null);
  const pointer = useRef<{ x: number; y: number }>(null);
  const hovered = useRef<string>(undefined);
  const [place, setPlace] = useState<Place>({ side: "inside", top: 0, height: 0, clippedTitle: false });
  const [insideDetailFits, setInsideDetailFits] = useState(() => {
    const viewH = typeof window === "undefined" ? 800 : (window.visualViewport?.height ?? window.innerHeight);
    return viewH * 0.4 >= AT_INSIDE_DETAIL_MIN_CARD_H;
  });
  const [, measure] = useReducer((n: number) => n + 1, 0);
  const width = wide ? 480 : 320;
  const activeKey = items[current] && itemKey(items[current]);
  useLayoutEffect(() => {
    const p = panel.current;
    const popup = p?.parentElement;
    const anchor = popup?.offsetParent;
    if (!p || !popup || !anchor) return;
    // New-chat composers can sit midway down the page. Size against the actual anchor
    // and visible keyboard viewport, including when an ancestor scrolls.
    const clipEdges = (node: Element): { top: number; bottom: number } | null => {
      const cs = getComputedStyle(node);
      const clips = (Boolean(cs.overflowX) && cs.overflowX !== "visible")
        || (Boolean(cs.overflowY) && cs.overflowY !== "visible")
        || (Boolean(cs.clipPath) && cs.clipPath !== "none")
        || cs.contain.includes("paint");
      if (!clips) return null;
      const rect = node.getBoundingClientRect();
      // overflow clips at the padding box, so exclude the border widths.
      return {
        top: rect.top + Number.parseFloat(cs.borderTopWidth || "0"),
        bottom: rect.bottom - Number.parseFloat(cs.borderBottomWidth || "0"),
      };
    };
    let lastSig = "";
    const findPaneHeader = (): Element | null => {
      for (let cur: Element | null = anchor; cur && cur !== document.documentElement; cur = cur.parentElement) {
        const hit = cur.querySelector("[data-chat-header]");
        if (hit) return hit;
      }
      return document.querySelector("[data-chat-header], header");
    };
    const fit = () => {
      const box = anchor.getBoundingClientRect();
      const view = window.visualViewport;
      const top = view?.offsetTop ?? 0;
      const bottom = top + (view?.height ?? innerHeight);
      // An overflow/clip ancestor (the new-chat Starter's centered scroll region) can
      // sit well inside the visual viewport and hard-clip the popup. Size the panel
      // against the tightest such edges, not just the viewport, or its header search
      // box is cut in half at the top (and a flipped panel at the bottom).
      let ceiling = top;
      let floor = bottom;
      let node: Element | null = popup;
      while (node && node !== document.documentElement) {
        const edges = clipEdges(node);
        if (edges) {
          ceiling = Math.max(ceiling, edges.top);
          floor = Math.min(floor, edges.bottom);
        }
        node = node.parentElement;
      }
      const headerEl = findPaneHeader()?.getBoundingClientRect();
      if (headerEl && headerEl.height > 0 && headerEl.bottom <= box.top && headerEl.right > box.left && headerEl.left < box.right) {
        ceiling = Math.max(ceiling, headerEl.bottom);
      }
      const viewH = view?.height ?? innerHeight;
      const above = (mode === "plus" ? box.bottom : box.top - EDGE) - ceiling - EDGE;
      const below = floor - box.bottom - 2 * EDGE;
      const flip = mode !== "plus" && above < 144 && below > above;
      const roomPx = Math.max(1, flip ? below : above);
      const nextRoom = `${roomPx}px`;
      const fine = window.matchMedia?.("(pointer: fine)")?.matches ?? true;
      const cardMaxH = Math.min(fine ? 268 : 296, viewH * 0.4, roomPx * 0.4);
      // In compact @ mode, only show the inside skill detail when the card leaves room for >= 3 rows, chrome, and >= 2 readable lines.
      const nextInsideDetailFits = cardMaxH >= AT_INSIDE_DETAIL_MIN_CARD_H;
      const sig = `${nextRoom}|${flip}|${nextInsideDetailFits}|${Math.round(box.left)}|${Math.round(box.width)}|${window.innerWidth}|${Math.round(viewH)}`;
      if (sig === lastSig) return;
      lastSig = sig;
      popup.style.bottom = flip ? "auto" : "";
      popup.style.top = flip ? "calc(100% + 8px)" : "";
      p.style.setProperty("--picker-room", nextRoom);
      setInsideDetailFits(nextInsideDetailFits);
      measure();
    };
    const scroll = (event: Event) => { if (!(event.target instanceof Node && p.contains(event.target))) fit(); };
    fit();
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(fit);
    observer?.observe(anchor);
    // A reflow of a clipping ancestor (sidebar toggle, header wrap, text scale) moves its
    // clip edge without resizing the anchor; observe those edges too.
    let clipNode: Element | null = popup;
    while (clipNode && clipNode !== document.documentElement) {
      if (clipEdges(clipNode)) observer?.observe(clipNode);
      clipNode = clipNode.parentElement;
    }
    window.addEventListener("resize", fit);
    window.visualViewport?.addEventListener("resize", fit);
    window.visualViewport?.addEventListener("scroll", fit);
    window.addEventListener("scroll", scroll, true);
    return () => {
      observer?.disconnect();
      window.removeEventListener("resize", fit);
      window.visualViewport?.removeEventListener("resize", fit);
      window.visualViewport?.removeEventListener("scroll", fit);
      window.removeEventListener("scroll", scroll, true);
    };
  }, [mode]);
  const hover = (event: MouseEvent, i: number, key: string) => {
    const { clientX: x, clientY: y } = event;
    if (pointer.current?.x === x && pointer.current.y === y) return;
    pointer.current = { x, y };
    if ((hovered.current ?? activeKey) === key) return;
    hovered.current = key;
    onHover(i);
  };
  useLayoutEffect(() => {
    const l = list.current, row = active.current;
    const fromPointer = activeKey !== undefined && hovered.current === activeKey;
    if (!fromPointer) hovered.current = undefined;
    if (glide.current) glide.current.style.transitionProperty = fromPointer ? "none" : "";
    // A hovered row is already under the pointer, even if part of it is clipped at the scroll edge.
    if (!l || !row || fromPointer) return;
    if (row.offsetTop < l.scrollTop) l.scrollTop = row.offsetTop;
    else if (row.offsetTop + row.offsetHeight > l.scrollTop + l.clientHeight) l.scrollTop = row.offsetTop + row.offsetHeight - l.clientHeight;
  }, [current, activeKey]);

  useLayoutEffect(() => {
    const p = panel.current, row = active.current, g = glide.current;
    if (g) Object.assign(g.style, { transform: `translateY(${row?.offsetTop ?? 0}px)`, height: `${row?.offsetHeight ?? 0}px` });
    if (!p || !hasDetails) return;
    const { side, top, height } = placePickerCard(p, list.current, row, card.current, { width, cardWidth: CARD_WIDTH, edge: EDGE });
    const label = side === "inside" ? row?.querySelector<HTMLElement>("[data-picker-title]") : undefined;
    const clippedTitle = !!label && label.scrollWidth > label.clientWidth;
    setPlace(old => old.side === side && old.top === top && old.height === height && old.clippedTitle === clippedTitle
      ? old : { side, top, height, clippedTitle });
  });

  const inside = place.side === "inside";
  const showDetailCard = inside
    ? (mode === "at" ? Boolean(detail && insideDetailFits) : Boolean(detail || hasDetails))
    : Boolean(detail);
  // Group contiguous items with the same heading so ARIA listbox sections use role="group" + aria-labelledby
  // without introducing a positioned ancestor that would change option offsetTop relative to the listbox.
  const sections: Array<{ heading?: string; items: Array<{ item: T; index: number }> }> = [];
  items.forEach((item, index) => {
    const heading = group?.(item) || undefined;
    const prev = sections.at(-1);
    if (prev && prev.heading === heading) prev.items.push({ item, index });
    else sections.push({ heading, items: [{ item, index }] });
  });
  const listMinHeight = mode === "at" && inside && showDetailCard
    ? (items.length > 1 ? "min-h-[4.5rem]" : "min-h-11")
    : "min-h-0";
  return (
    <div ref={root} data-composer-panel={mode === "slash" ? undefined : mode} data-slash-palette={mode === "slash" || undefined}
      className={`absolute left-0 z-20 max-w-full ${mode === "plus" ? "bottom-0" : "bottom-full mb-2"}`}
      style={{ width, animation: `fade-in 150ms ${EASE} both` }}
      onBlur={onBlur} onKeyDown={onKeyDown} onMouseDown={e => { if (!(e.target as Element).closest("input")) e.preventDefault(); }}>
      {/* the card's corner (14 px) less its hairline and padding (7 px) is about the rows' 8 px, so a lit row follows it */}
      <div ref={panel} className={`relative flex ${mode === "at" ? AT_PANEL_MAX_H : DEFAULT_PANEL_MAX_H} ${!showDetailCard || inside ? "overflow-hidden" : ""} flex-col rounded-card border border-line bg-surface p-1.5 shadow-overlay`}>
        {header}
        {items.length > 0 && (
          <div ref={list} id={resolvedListId} role="listbox" aria-label={label} onScroll={detail && !inside ? measure : undefined} className={`relative ${listMinHeight} overflow-y-auto overscroll-contain`}>
            <span ref={glide} aria-hidden className="pointer-events-none absolute inset-x-0 top-0 rounded-control bg-hover transition-transform motion-reduce:transition-none"
              style={{ transitionDuration: "160ms", transitionTimingFunction: EASE }} />
            {sections.map((section, sectionIndex) => {
              const headingId = section.heading ? `${resolvedListId}-grp-${sectionIndex}` : undefined;
              const rowsNode = section.items.map(({ item, index: i }) => {
                const key = itemKey(item);
                return <Fragment key={key}>
                  {renderRow(item, {
                    id: `${resolvedListId}-opt-${i}`,
                    ref: i === current ? active : undefined, type: "button", role: "option", tabIndex: -1,
                    "aria-selected": i === current, "aria-describedby": describedBy?.(item, i) ?? (detail && showDetailCard && i === current ? detailId : undefined),
                    onMouseMove: event => hover(event, i, key), onClick: () => onPick(item),
                  })}
                </Fragment>;
              });
              if (!section.heading) return <Fragment key={sectionIndex}>{rowsNode}</Fragment>;
              return (
                <div key={headingId} role="group" aria-labelledby={headingId}>
                  <div id={headingId} data-picker-group className="flex h-6 items-center px-2.5 text-xs font-medium text-ink-3">{section.heading}</div>
                  {rowsNode}
                </div>
              );
            })}
          </div>
        )}
        {empty}
        {/* Keep room for details below the list in + / slash modes; in compact @ mode only show inside detail when focused and enough card room remains. */}
        {showDetailCard && (
          <div ref={card} id={detail ? detailId : undefined} data-picker-detail-card="" data-picker-detail={detail ? true : undefined}
            data-slash-card={detail && mode === "slash" ? true : undefined}
            className={inside
              ? `mt-1 ${mode === "at" ? "max-h-[4.5rem]" : "max-h-[min(8rem,18dvh,calc(var(--picker-room,400px)*0.34))]"} shrink-0 overflow-y-auto overscroll-contain border-t border-line px-2.5 pt-2 pb-1 text-meta leading-normal [overflow-wrap:anywhere]`
              : "absolute overflow-y-auto overscroll-contain rounded-card border border-line bg-surface p-3.5 shadow-overlay [overflow-wrap:anywhere]"}
            style={inside
              ? (mode === "at" ? undefined : { height: "8rem", visibility: detail ? undefined : "hidden" })
              : { width: CARD_WIDTH, left: place.side === "right" ? (panel.current?.offsetWidth || width) + EDGE : -(CARD_WIDTH + EDGE), top: place.top, maxHeight: place.height }}>
            {inside ? <>
              {place.clippedTitle && <div className="font-medium text-ink">{title}</div>}
              {detail}
            </> : <>
              <div className="text-sm font-medium text-ink">{title}</div>
              <div className="mt-2 text-meta leading-normal">{detail}</div>
            </>}
          </div>
        )}
        {footer}
      </div>
    </div>
  );
}
