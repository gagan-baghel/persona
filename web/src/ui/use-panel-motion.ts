// A panel that opens and closes with ui/panel-motion.ts, as React state: what it shows stays drawn while it goes (and
// takes nothing from the focus or the pointer then), and a panel that takes room beside the page is first drawn over it,
// so nothing on the page is laid out before it moves. Imported by the panels' own lazy parts only (views/shell/overlays/SidePanel.tsx,
// views/chat/SessionOverview.tsx), never by the first screen.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { canMove, panelMotion, type PanelMotion } from "./panel-motion";

export interface PanelMotionOptions {
  /** Moves at all here (not maximized, …); Web Animations and the reader's motion setting are checked too. */
  enabled: boolean;
  side: "left" | "right";
  /** It takes room beside the page (else it lies over the page, as on a narrow screen: nothing beside it moves). */
  push: boolean;
  /** The page beside it, whose parts slide along. */
  page: (panel: HTMLElement) => HTMLElement | null;
  /** Puts it over the page or back beside it at once (the same as the `floating` style it is rendered with). */
  float: (panel: HTMLElement, over: boolean) => void;
  /** What it shows is still coming (a part loaded on first use): resolves once it is in. */
  ready?: (panel: HTMLElement) => Promise<unknown> | undefined;
  /** Whether it moves in the layout it has now (the overview stacked over a narrow chat does not slide in from the
   *  side): read as it opens or closes; false, it comes and goes at once. */
  when?: (panel: HTMLElement) => boolean;
}

export interface PanelPresence<T> {
  /** What to draw: the value while open, the last one while it goes, null once gone. */
  shown: T | null;
  /** It is going: draw it inert. */
  leaving: boolean;
  /** Draw it over the page (its `float` style). */
  floating: boolean;
  /** The panel's element. */
  ref: (el: HTMLElement | null) => void;
}

export function usePanelMotion<T>(value: T | null, options: PanelMotionOptions): PanelPresence<T> {
  const moves = options.enabled && canMove(typeof document === "undefined" ? null : document.documentElement);
  const [last, setLast] = useState(value);
  const [held, setHeld] = useState<T | null>(null);
  const [floating, setFloating] = useState(() => value != null && moves && options.push);
  if (value !== last) {
    setLast(value);
    if (value == null && last != null && moves) setHeld(last); // closed: drawn while it goes
    if (value != null && held != null) setHeld(null); // opened again while going: it turns back
    if (value != null && last == null && held == null) setFloating(moves && options.push); // opened: over the page first
  }
  const shown = value ?? held;
  const leaving = value == null && held != null;
  const [el, setEl] = useState<HTMLElement | null>(null);
  const current = useRef(options);
  current.current = options;
  const motion = useRef<{ el: HTMLElement; motion: PanelMotion } | null>(null);
  // the element an opening has run for (or that is at rest in its place without one): a panel already in its place
  // does not open again when its motion is turned back on (the overview hidden while a detail it opened takes the side
  // panel, then shown again), which would float it over a page laid out with it and slide nothing
  const opened = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    if (shown == null || !el || !moves) {
      motion.current?.motion.stop();
      motion.current = null;
      // turned off partway (maximized, or the overview hidden, within a motion): it settles at once, back in the page's
      // flow when shown, gone when going, as it would have without motion
      if (shown != null && el) {
        if (leaving) setHeld(null);
        else {
          if (current.current.push) current.current.float(el, false);
          setFloating(false);
        }
      }
      opened.current = shown != null && el && !leaving ? el : null;
      return;
    }
    const o = current.current;
    if (o.when && !o.when(el)) {
      motion.current?.motion.stop();
      motion.current = null;
      if (leaving) setHeld(null);
      else {
        if (o.push) o.float(el, false);
        setFloating(false);
      }
      opened.current = leaving ? null : el;
      return;
    }
    if (motion.current?.el !== el) {
      motion.current?.motion.stop();
      motion.current = {
        el,
        motion: panelMotion({
          panel: el,
          page: o.push ? o.page(el) : null,
          side: o.side,
          // a panel this hook put in its place without a motion (motion turned off, or not in this layout) is at rest
          atRest: opened.current === el,
          float: (over, keep) => {
            if (current.current.push) current.current.float(el, over);
            if (keep) setFloating(over && current.current.push);
          },
        }),
      };
    }
    if (leaving) {
      opened.current = null; // opened again while it goes: it turns back
      motion.current.motion.close(() => setHeld(null));
    } else if (opened.current !== el) {
      opened.current = el;
      motion.current.motion.open(current.current.ready?.(el));
    }
    // a motion per opening and closing (and per element), not per value shown
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shown != null, leaving, el, moves]);
  useEffect(() => () => motion.current?.motion.stop(), []);
  return { shown, leaving, floating: floating && shown != null, ref: setEl };
}
