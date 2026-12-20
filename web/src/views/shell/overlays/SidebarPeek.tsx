// The sidebar over the page while it is folded to the rail (the owner, 2026-12-02): resting a mouse or a pen on the rail
// unfolds the rail itself into the whole sidebar, floating over the page, which stays where it is. Its surface opens
// from the rail's 56 px to the sidebar's width, and every rail icon moves to where the sidebar has the same thing (the
// assistant, search, the fold button, Main Chat, New chat, each page, a new Agent), cross-fading where the two draw it
// differently; the rest fades in behind them. Folding back runs the same in reverse from wherever it is, and lands on
// the rail. Only transforms and opacity move (the compositor's, smooth however busy the page is), and the sidebar is
// mounted and laid out while the pointer rests, before anything moves: nothing on the page is laid out again.
// It folds back once the pointer is on neither it nor a menu or dialog it opened (not while you type in one of its
// fields), on a press outside, and on Esc (which then reaches nothing else, not the chat's Interrupt); its fold button
// unfolds the column for good. Loaded off the first screen (App.tsx); the rail asks for it (SidebarRail `onPeek`).
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { getSidebarWidth } from "../../../lib/layout";
import { CLOSE_EASE, OPEN_EASE } from "../../../ui/follow";
import { prefersReducedMotion } from "../../../ui/stream/motion";

/** How long the pointer rests on the rail before it unfolds (a pass on the way to an icon unfolds nothing). */
export const PEEK_OPEN_MS = 250;
/** How long the pointer may be off it before it folds back (a slip past its edge keeps it). */
export const PEEK_CLOSE_MS = 200;
const RAIL = 56;
const OPEN_MS = 340;
const CLOSE_MS = 220;
/** What the pointer may be over and keep it: the rail, the panel, and the menus and dialogs the panel opens (portals). */
const KEEPS = '[data-sidebar-rail], [data-sidebar-peek], [role="menu"], [role="dialog"], [role="listbox"]';
/** The rail's and the sidebar's things that move: the assistant, the fold button, links (by address), labelled buttons. */
const MOVERS = "[data-assistant-switcher], [data-sidebar-collapse], a[href], button[aria-label]";
const typing = (el: Element | null) => Boolean(el?.matches("input, textarea, [contenteditable='true']"));

const keyOf = (el: Element): string | null =>
  el.hasAttribute("data-assistant-switcher") ? "switcher"
    : el.hasAttribute("data-sidebar-collapse") ? "collapse"
      : el.tagName === "A" ? `href:${el.getAttribute("href")}`
        : el.getAttribute("aria-label") ? `label:${el.getAttribute("aria-label")}` : null;
/** What of a mover is drawn moving: the assistant's face, else its icon. */
const glyphOf = (el: Element): HTMLElement | null =>
  ((el.hasAttribute("data-assistant-switcher") ? el.firstElementChild : el.querySelector("svg, img")) ?? el.firstElementChild) as HTMLElement | null;

/** One rail mover's way: its glyph's box on the rail, the sidebar's same glyph and box, and the two copies that fly
 *  (the rail's whole button, so its badge goes along; the sidebar's glyph). */
type Flight = { railBox: DOMRect; dest?: HTMLElement; destBox?: DOMRect; railClone: HTMLElement; destClone?: HTMLElement; out?: string };

/** A copy of `el` drawn at `box` in `layer`, in its own colour (it leaves the row that gave it that colour). */
function cloneAt(el: HTMLElement, box: DOMRect, layer: HTMLElement): HTMLElement {
  const c = el.cloneNode(true) as HTMLElement;
  // a copied picture is decoded again: in step with this frame, not a blank one first
  for (const img of c.querySelectorAll("img")) img.decoding = "sync";
  Object.assign(c.style, { position: "absolute", left: `${box.left}px`, top: `${box.top}px`, width: `${box.width}px`, height: `${box.height}px`, margin: "0", color: getComputedStyle(el).color, transformOrigin: "0 0", visibility: "visible" });
  layer.append(c);
  return c;
}
/** The transform that draws something laid out at `to` where `from` is. */
const between = (from: DOMRect, to: DOMRect) => `translate(${from.left - to.left}px, ${from.top - to.top}px) scale(${to.width ? from.width / to.width : 1})`;
/** The shift that takes something at `from` to `to`. */
const shift = (from: DOMRect, to: DOMRect) => `translate(${to.left - from.left}px, ${to.top - from.top}px)`;

/** The motion: lifts the movers into a layer over everything, unfolds, and folds back from wherever it is. */
function peekMotion(panel: HTMLElement, surface: HTMLElement, content: HTMLElement, fade: HTMLElement, edge: HTMLElement) {
  const motion = !prefersReducedMotion() && typeof panel.animate === "function";
  let layer: HTMLElement | null = null;
  let flights: Flight[] = [];
  let running: Animation[] = [];
  const settle = () => {
    for (const f of flights) if (f.dest) f.dest.style.visibility = "";
    layer?.remove();
    layer = null;
    flights = [];
  };
  const halt = () => {
    for (const a of running) {
      try {
        a.commitStyles(); // where it is now is where the next motion starts
      } catch {
        // gone from the page: nothing to keep
      }
      a.cancel();
    }
    running = [];
  };
  const run = (el: Element, frames: Keyframe[], options: KeyframeAnimationOptions) => running.push(el.animate(frames, { fill: "forwards", ...options }));
  // pairs every rail mover with the sidebar's same thing in view, and draws both glyphs over everything
  const lift = () => {
    const box = panel.getBoundingClientRect();
    const destinations = new Map<string, HTMLElement>();
    for (const el of panel.querySelectorAll<HTMLElement>(MOVERS)) {
      const k = keyOf(el),
        glyph = glyphOf(el);
      if (!k || destinations.has(k) || !glyph || el.closest("[inert]")) continue;
      const r = glyph.getBoundingClientRect();
      if (r.width && r.top >= box.top && r.bottom <= box.bottom) destinations.set(k, glyph);
    }
    layer = document.createElement("div");
    layer.setAttribute("aria-hidden", "true");
    layer.setAttribute("data-sidebar-peek-flights", "");
    Object.assign(layer.style, { position: "fixed", inset: "0", pointerEvents: "none", zIndex: "31" });
    document.body.append(layer);
    for (const el of document.querySelectorAll<HTMLElement>(`[data-sidebar-rail] :is(${MOVERS})`)) {
      const rail = glyphOf(el),
        k = keyOf(el);
      if (!rail || !k) continue;
      const railBox = rail.getBoundingClientRect();
      if (!railBox.width) continue;
      const dest = destinations.get(k);
      destinations.delete(k);
      const destBox = dest?.getBoundingClientRect();
      flights.push({ railBox, dest, destBox, railClone: cloneAt(el, el.getBoundingClientRect(), layer), destClone: dest && destBox ? cloneAt(dest, destBox, layer) : undefined, out: destBox && shift(railBox, destBox) });
      if (dest) dest.style.visibility = "hidden";
    }
  };
  // folded onto the rail: a wipe in transforms only, the surface slid under the rail and its content slid back by as
  // much (so the content stands still and shows from the left as the surface comes out)
  const off = RAIL - panel.getBoundingClientRect().width;
  const primed = [[surface, "transform", `translateX(${off}px)`], [content, "transform", `translateX(${-off}px)`], [edge, "transform", `translateX(${off}px)`], [fade, "opacity", "0.001"]] as const;
  const prime = (on: boolean) => {
    for (const [el, prop, value] of primed) el.style[prop] = on ? value : "";
  };
  // drawn there from the start (painted while the pointer rests, nothing left to paint when it unfolds)
  if (motion) prime(true);
  return {
    unfold() {
      if (!motion) return;
      lift();
      prime(false);
      const o = { duration: OPEN_MS, easing: OPEN_EASE }; // no overshoot, as the panels (the owner, 2026-12-03)
      run(surface, [{ transform: `translateX(${off}px)` }, { transform: "none" }], o);
      run(content, [{ transform: `translateX(${-off}px)` }, { transform: "none" }], o);
      run(edge, [{ transform: `translateX(${off}px)` }, { transform: "none" }], o);
      run(fade, [{ opacity: 0.001 }, { opacity: 1 }], { duration: 200, delay: 90, easing: "ease-out", fill: "both" });
      for (const f of flights) {
        if (f.destClone && f.destBox) {
          run(f.railClone, [{ transform: "none", opacity: 1 }, { transform: f.out!, opacity: 0 }], o);
          run(f.destClone, [{ transform: between(f.railBox, f.destBox), opacity: 0 }, { transform: "none", opacity: 1 }], o);
        } else run(f.railClone, [{ opacity: 1 }, { opacity: 0 }], { duration: 150, easing: "ease-out" });
      }
      const these = [...running];
      void Promise.all(these.map((a) => a.finished)).then(() => {
        for (const a of these) a.cancel();
        running = running.filter((a) => !these.includes(a));
        settle();
      }, () => {});
    },
    /** Folds back onto the rail, then `done`. */
    fold(done: () => void) {
      if (!motion) {
        settle();
        return done();
      }
      halt();
      if (!layer) {
        // unfolded and still: the copies start where the sidebar draws them
        lift();
        for (const f of flights) {
          if (f.out) f.railClone.style.transform = f.out;
          f.railClone.style.opacity = "0";
        }
      }
      const o = { duration: CLOSE_MS, easing: CLOSE_EASE };
      run(surface, [{ transform: `translateX(${off}px)` }], o);
      run(content, [{ transform: `translateX(${-off}px)` }], o);
      run(edge, [{ transform: `translateX(${off}px)` }], o);
      run(fade, [{ opacity: 0 }], { duration: 120, easing: "ease-in" });
      for (const f of flights) {
        if (f.destClone && f.destBox) {
          run(f.destClone, [{ transform: between(f.railBox, f.destBox), opacity: 0 }], o);
          run(f.railClone, [{ transform: "none", opacity: 1 }], o);
        } else run(f.railClone, [{ opacity: 1 }], { duration: CLOSE_MS, easing: "ease-in" });
      }
      // the copies stay over the rail until the panel goes (stop, on unmount): no frame of an empty rail between
      void Promise.all(running.map((a) => a.finished)).then(done, done);
    },
    stop() {
      for (const a of running) a.cancel();
      running = [];
      settle();
    },
  };
}

export default function SidebarPeek({ onClose, children }: { onClose: (muted: boolean) => void; /** The sidebar, drawn (and laid out, its lists too) from the moment the pointer rests: nothing mounts as it moves. */ children: ReactNode }) {
  const panel = useRef<HTMLDivElement>(null);
  const surface = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const fade = useRef<HTMLDivElement>(null);
  const edge = useRef<HTMLDivElement>(null);
  const motion = useRef<ReturnType<typeof peekMotion> | null>(null);
  const [shown, setShown] = useState(false);
  const close = useRef(onClose);
  close.current = onClose;
  // drawn and laid out while hidden; the first shown frame already starts the motion
  useLayoutEffect(() => {
    if (shown) motion.current?.unfold();
  }, [shown]);
  useEffect(() => {
    if (panel.current && surface.current && content.current && fade.current && edge.current) motion.current = peekMotion(panel.current, surface.current, content.current, fade.current, edge.current);
    let open = false,
      leaving = false,
      later = 0;
    const fold = (muted: boolean) => {
      if (leaving) return;
      leaving = true;
      window.clearTimeout(later);
      if (panel.current) panel.current.style.pointerEvents = "none";
      if (!open || !motion.current) return close.current(muted);
      motion.current.fold(() => close.current(muted));
    };
    const opening = window.setTimeout(() => {
      open = true;
      setShown(true);
    }, PEEK_OPEN_MS);
    const keeps = (t: EventTarget | null) => t instanceof Element && Boolean(t.closest(KEEPS));
    const move = (e: PointerEvent) => {
      if (e.pointerType === "touch") return;
      if (keeps(e.target)) {
        window.clearTimeout(later);
        later = 0;
      } else if (!open) fold(false); // left the rail before it unfolded: nothing unfolds
      else if (!later && !(panel.current?.contains(document.activeElement) && typing(document.activeElement))) later = window.setTimeout(() => fold(false), PEEK_CLOSE_MS);
    };
    const press = (e: PointerEvent) => {
      if (!keeps(e.target)) fold(true);
    };
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented || !open || document.querySelector('[role="menu"], [role="dialog"]')) return;
      // the chat's Esc (Interrupt) must not take this one too
      e.preventDefault();
      e.stopImmediatePropagation();
      if (panel.current?.contains(document.activeElement)) document.querySelector<HTMLElement>("[data-sidebar-rail] button")?.focus();
      fold(true);
    };
    document.addEventListener("pointermove", move, { passive: true });
    document.addEventListener("pointerdown", press, true);
    window.addEventListener("keydown", key, true);
    return () => {
      window.clearTimeout(opening);
      window.clearTimeout(later);
      document.removeEventListener("pointermove", move);
      document.removeEventListener("pointerdown", press, true);
      window.removeEventListener("keydown", key, true);
      motion.current?.stop();
    };
  }, []);
  const width = `var(--sidebar-w, ${getSidebarWidth()}px)`;
  return (
    <div
      ref={panel}
      data-sidebar-peek
      // over the rail (the column), as tall as it and as wide as the unfolded sidebar; until it unfolds it is drawn (so
      // painted) all but transparent, and the pointer reaches the rail through it
      style={{ position: "absolute", top: 0, bottom: 0, left: 0, zIndex: 30, width, opacity: shown ? undefined : 0.001, pointerEvents: shown ? undefined : "none" }}
    >
      {/* its edge (a hairline and the overlay's shadow) moves with the surface's edge, outside it */}
      <div ref={edge} aria-hidden className="pointer-events-none absolute inset-y-0 right-0 w-px bg-line shadow-overlay" />
      <div ref={surface} className="h-full overflow-hidden bg-canvas">
        <div ref={content} className="h-full">
          <div ref={fade} className="h-full">{children}</div>
        </div>
      </div>
    </div>
  );
}
