// The agent's plan (TodoWrite, Claude Code's task calls) in the chat. Its progress is a chip in its exchange's work
// summary header (PlanChip; the owner picked it on 2026-12-18 over a card among the steps): the step it is on of how
// many and that step, opening the whole list. While that chip is out of view, a pill above the composer says the same
// (PlanPill, after cindy's TodoListCard) and opens the same list (PlanReveal). Both load on demand, off the chat's first
// screen (WorkGroup and ChatView take them lazily); what the chat reads on every render (which plan is the newest,
// whether its chip is in view, Close Plan) is in latest-plan.ts.
import { cloneElement, useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactElement, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";
import { t } from "../../i18n";
import { spinStyle } from "../../lib/busy-motion";
import { isPlanOfTwo, planProgress, type PlanList, type Todo, type WorkGroupNode } from "../../lib/work-groups";
import { cx, EASE, EXIT_MS, useExit } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { MOVE_MS } from "../../ui/motion";
import { useEscapeClose } from "../../ui/overlay";
import type { WorkProps } from "./WorkGroup";

// ── the marks (cindy's Circle, CircleCheck and loader arc: the icon library's circle, circle-check, loader-circle) ──

/** The marks' size (cindy's 18); the stroke is the library's for that size. */
const MARK = 18;

/** One turn of the arc, while the turn runs (cindy's spinner cycle). */
const ARC_TURN_MS = 1000;

/** The step in progress: an arc on the same circle as a pending step's, with a gap. It turns only while the turn runs
 *  (an interrupted plan must not look busy), and never with reduced motion: unlike the spinners it does not carry
 *  BUSY_MOTION (lib/busy-motion.ts), as cindy's arc stands still there; its shape alone says "in progress". The turning
 *  is on the box around the SVG, the SVG itself stays still (cindy's Spinner). */
function ActiveMark({ live }: { live?: boolean }) {
  return (
    <span className="inline-flex shrink-0 items-center justify-center text-ink" data-plan-arc={live ? "turning" : "still"} style={live ? spinStyle(ARC_TURN_MS) : undefined}>
      <Icon name="loader-circle" size={MARK} className="shrink-0" />
    </span>
  );
}

function TodoMark({ status, live }: { status: Todo["status"]; live?: boolean }) {
  if (status === "in_progress") return <ActiveMark live={live} />;
  return <Icon name={status === "completed" ? "circle-check" : "circle"} size={MARK} className={cx("shrink-0", status === "completed" ? "text-tool-ink" : "text-ink")} />;
}

/** A step's words in the list: done ones dimmed, the one in progress semibold (cindy's flyout). */
const todoText = (status: Todo["status"]) => (status === "completed" ? "text-tool-ink" : status === "in_progress" ? "font-semibold text-ink" : "text-ink");

/** How far along the current step is, a still ring (it says where the plan is, not that something runs). Its change
 *  moves (MOVE_MS); with reduced motion the stylesheet takes every transition to 1 ms, so it jumps. */
function ProgressRing({ progress, size = 16 }: { progress: number; size?: number }) {
  const stroke = 2;
  const r = (size - stroke) / 2;
  const c = 2 * Math.PI * r;
  const p = Math.min(1, Math.max(0, progress));
  return (
    <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} aria-hidden="true" focusable="false" className="shrink-0" data-plan-ring>
      <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke="var(--tool-ink)" strokeWidth={stroke} opacity={0.45} />
      <circle
        cx={size / 2}
        cy={size / 2}
        r={r}
        fill="none"
        stroke="var(--ink)"
        strokeWidth={stroke}
        strokeLinecap="round"
        strokeDasharray={c}
        strokeDashoffset={c * (1 - p)}
        transform={`rotate(-90 ${size / 2} ${size / 2})`}
        style={{ transition: `stroke-dashoffset ${MOVE_MS}ms ${EASE}` }}
      />
    </svg>
  );
}

// ── the list, and what opens it ──

type Reveal = "closed" | "hover" | "pinned";

/** The flyout's gap from what opened it, and the band over the gap that keeps the pointer "over" while it crosses
 *  (cindy's mb-2 and h-3). */
const FLYOUT_GAP = 8;
const HOVER_BRIDGE = 12;
/** cindy's flyout widths: at least 220, at most 420 and the screen less its margins. */
const FLYOUT_MIN = 220;
const FLYOUT_MAX = 420;
const SCREEN_MARGIN = 16;
/** Below a chip it opens downwards while this much of the window is left under it, else upwards: the list scrolls
 *  past 280 (max-h-70) plus its padding. */
const ROOM_BELOW = 300;

/** Where the flyout goes, on screen, and the band from it to what opened it (hover only). */
interface Place {
  left: number;
  top: number;
  transform: string;
  maxWidth: number;
  bridge: { left: number; top: number; width: number };
}

/** `column`: centered on the composer's column, its bottom a little above the trigger (cindy centers it on the
 *  composer, so a pill pushed aside by something next to it still opens in the middle). `trigger`: from the trigger's
 *  left edge, under it where there is room, else over it. It is drawn on the page's body, since what holds the trigger
 *  scrolls and would clip it. Placed again when the window, the chat or the column under it changes. */
function useFlyoutPlace(shown: boolean, trigger: RefObject<HTMLElement | null>, anchor: "column" | "trigger"): Place | null {
  const [place, setPlace] = useState<Place | null>(null);
  useLayoutEffect(() => {
    const el = trigger.current;
    if (!shown || !el) return;
    const column = el.closest("[data-chat-dock]") ?? el.closest("[data-chat-scroll]") ?? el.parentElement ?? el;
    const measure = () => {
      const r = el.getBoundingClientRect();
      const screen = document.documentElement.clientWidth || innerWidth;
      const widest = Math.max(0, Math.min(FLYOUT_MAX, screen - 2 * SCREEN_MARGIN));
      if (anchor === "trigger") {
        // from the trigger's left edge, moved left as far as a list at its widest needs (on a phone: the screen's width)
        const left = Math.max(SCREEN_MARGIN, Math.min(r.left, screen - SCREEN_MARGIN - widest));
        const below = innerHeight - r.bottom >= ROOM_BELOW;
        setPlace({
          left,
          top: below ? r.bottom + FLYOUT_GAP : r.top - FLYOUT_GAP,
          transform: below ? "none" : "translateY(-100%)",
          maxWidth: Math.min(widest, screen - SCREEN_MARGIN - left),
          bridge: { left: r.left, top: below ? r.bottom : r.top - HOVER_BRIDGE, width: r.width },
        });
        return;
      }
      const c = column.getBoundingClientRect();
      const cs = getComputedStyle(column);
      const inner = c.width - (parseFloat(cs.paddingLeft) || 0) - (parseFloat(cs.paddingRight) || 0);
      setPlace({
        left: c.left + (parseFloat(cs.paddingLeft) || 0) + inner / 2,
        top: r.top - FLYOUT_GAP,
        transform: "translate(-50%, -100%)",
        maxWidth: Math.max(0, Math.min(widest, inner > 0 ? inner : FLYOUT_MAX)),
        bridge: { left: r.left, top: r.top - HOVER_BRIDGE, width: r.width },
      });
    };
    measure();
    const vv = window.visualViewport;
    // the box over the composer scrolls once what is in it is taller than it may be, and the chat scrolls a chip
    // that is not stuck: the trigger moves with them
    const boxes = [el.closest("[data-scroll-box]"), el.closest("[data-chat-scroll]")].filter((b): b is Element => !!b);
    addEventListener("resize", measure);
    vv?.addEventListener("resize", measure);
    for (const b of boxes) b.addEventListener("scroll", measure, { passive: true });
    const ro = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    ro?.observe(column);
    return () => {
      removeEventListener("resize", measure);
      vv?.removeEventListener("resize", measure);
      for (const b of boxes) b.removeEventListener("scroll", measure);
      ro?.disconnect();
    };
  }, [shown, trigger, anchor]);
  return shown ? place : null;
}

/** What a trigger of the list gets from PlanReveal. */
interface Trigger {
  ref: RefObject<HTMLButtonElement | null>;
  id: string;
  revealed: boolean;
  /** Opens the list pinned, or closes it: the trigger's click. */
  toggleExpanded: () => void;
  onKeyDown: (e: KeyboardEvent) => void;
  controls: string;
}

/** The plan's whole list in a flyout, and what opens it. `hover`: hovering the trigger shows it and leaving hides it
 *  (the pill); either way a click pins it open, and a second click, a press outside or Esc closes it. Pinned, it is a
 *  non-modal dialog on the overlay Escape stack (Esc closes only the topmost overlay, and the chat's Esc, which stops a
 *  running turn, leaves it be: ChatView looks for one). `onClose` adds the flyout's ✕ (Close Plan). `live`: the turn
 *  runs, so the step in progress turns. */
function PlanReveal({ todos, live, onClose, anchor, hover, children }: { todos: Todo[]; live?: boolean; onClose?: () => void; anchor: "column" | "trigger"; hover?: boolean; children: (trigger: Trigger) => ReactNode }) {
  const flyoutId = useId();
  const triggerId = `${flyoutId}-trigger`;
  const wrap = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const flyout = useRef<HTMLDivElement>(null);
  const card = useRef<HTMLDivElement>(null);
  const closeButton = useRef<HTMLButtonElement>(null);
  const [mode, setMode] = useState<Reveal>("closed");
  const revealed = mode !== "closed";
  const pinned = mode === "pinned";
  const exit = useExit(revealed, EXIT_MS.card, () => [card.current?.animate([{ opacity: 1 }, { opacity: 0 }], { duration: EXIT_MS.card, easing: "ease-in", fill: "forwards" })]);
  const place = useFlyoutPlace(exit.mounted, trigger, anchor);
  useEscapeClose(pinned, () => setMode("closed"));

  useEffect(() => {
    if (!pinned) return;
    // the flyout is on the body, not inside the trigger's box: a press on it is not outside
    const inside = (n: EventTarget | null) => n instanceof Node && (!!wrap.current?.contains(n) || !!flyout.current?.contains(n));
    const down = (e: PointerEvent) => {
      if (!inside(e.target)) setMode("closed");
    };
    document.addEventListener("pointerdown", down, true);
    return () => document.removeEventListener("pointerdown", down, true);
  }, [pinned]);

  // The flyout is drawn on the body, so the browser's Tab order would reach its ✕ only at the end of the page: Tab goes
  // from the trigger to the ✕ while it shows, and from the ✕ on to what comes after the trigger (cindy's DOM order).
  const tabIn = (e: KeyboardEvent) => {
    if (e.key !== "Tab" || e.shiftKey || !revealed || !closeButton.current) return;
    e.preventDefault();
    closeButton.current.focus();
  };
  const tabOut = (e: KeyboardEvent) => {
    if (e.key !== "Tab") return;
    // back to the trigger; going forward the browser then moves on from it, as if the ✕ came right after it
    trigger.current?.focus();
    if (e.shiftKey) e.preventDefault();
  };
  const spatial = () => document.documentElement.classList.contains("is-spatial");
  return (
    <div
      ref={wrap}
      className="inline-flex min-w-0 items-center"
      onMouseEnter={hover ? () => !spatial() && setMode((m) => (m === "closed" ? "hover" : m)) : undefined}
      onMouseLeave={hover ? () => !spatial() && setMode((m) => (m === "hover" ? "closed" : m)) : undefined}
    >
      {children({ ref: trigger, id: triggerId, revealed, toggleExpanded: () => setMode((m) => (m === "pinned" ? "closed" : "pinned")), onKeyDown: tabIn, controls: flyoutId })}
      {exit.mounted &&
        place &&
        createPortal(
          <>
            {/* the band between the trigger and the flyout: crossing it, the pointer is still over the trigger */}
            {hover && <div aria-hidden className="fixed z-30" style={{ left: place.bridge.left, top: place.bridge.top, width: place.bridge.width, height: HOVER_BRIDGE }} />}
            <div
              ref={flyout}
              id={flyoutId}
              role={pinned ? "dialog" : undefined}
              aria-labelledby={pinned ? triggerId : undefined}
              data-plan-flyout={exit.leaving ? "leaving" : mode}
              className="fixed z-30 w-max"
              style={{ left: place.left, top: place.top, transform: place.transform, minWidth: Math.min(FLYOUT_MIN, place.maxWidth), maxWidth: place.maxWidth } as CSSProperties}
            >
              <div
                ref={card}
                aria-hidden={!revealed}
                className="relative w-full overflow-hidden rounded-xl border border-line bg-surface"
                style={{ animation: `pop-in 160ms ${EASE} both`, transformOrigin: place.transform === "none" ? "top left" : anchor === "trigger" ? "bottom left" : "bottom center" }}
              >
                {onClose && revealed && (
                  <button
                    ref={closeButton}
                    type="button"
                    onClick={onClose}
                    onKeyDown={tabOut}
                    aria-label={t("chat-plancard.close")}
                    title={t("chat-plancard.close")}
                    className="absolute top-2 right-2 z-10 flex size-7 items-center justify-center rounded-full text-tool-ink transition-colors hover:bg-tool-hover hover:text-ink active:scale-[0.98]"
                    data-plan-close
                  >
                    <Icon name="x" size={14} stroke={2} />
                  </button>
                )}
                <div className={cx("flex max-h-70 flex-col gap-0.5 overflow-y-auto overscroll-contain py-2.5 pl-3.5", onClose ? "pr-10" : "pr-3.5")} data-plan-list>
                  {todos.map((todo, i) => (
                    <div key={i} className="flex h-7.5 items-center gap-2.5" data-todo={todo.status}>
                      <TodoMark status={todo.status} live={live} />
                      <span className={cx("mt-px min-w-0 truncate text-[length:var(--chat-secondary)]", todoText(todo.status))}>{todo.content}</span>
                    </div>
                  ))}
                </div>
              </div>
            </div>
          </>,
          document.body,
        )}
    </div>
  );
}

// ── the chip in the work summary's header ──

/** The plan in its exchange's work summary header, after its chevron (PlanHead): a ring and "step / total" of the
 *  step it is on (as the pill counts) and that step, cut to one line; on a narrow chat a running header keeps the ring
 *  and the count, and its "N steps finished" gives the chip the room (turn-capsule.css). A click opens the whole list
 *  under it (over it where the window has no room). It says the plan's progress while the turn runs (`live`); a turn
 *  cut short with steps left keeps it in secondary ink. `id`: the call it is of, which the pill above the composer
 *  watches (latest-plan.ts usePlanOutOfView). */
export function PlanChip({ id, plan, live }: { id: string; plan: PlanList; live: boolean }) {
  // the chip comes (with PlanHead, after the watch started) and goes in place of a header of the same size: say so
  useEffect(() => {
    chipMoved();
    return chipMoved;
  }, [id]);
  if (!plan.todos.length) return null;
  const own = planProgress(plan.todos);
  const total = plan.total || own.total;
  const step = plan.step ?? own.step;
  return (
    <PlanReveal todos={plan.todos} live={live} anchor="trigger">
      {(tr) => (
        <button
          ref={tr.ref}
          id={tr.id}
          type="button"
          onClick={tr.toggleExpanded}
          onKeyDown={tr.onKeyDown}
          aria-controls={tr.controls}
          aria-expanded={tr.revealed}
          aria-label={t("chat-plancard.chip_label", { step, total, current: own.current })}
          title={own.current}
          className={cx("touch-hit flex min-w-0 cursor-pointer items-center gap-1.5 rounded-full bg-field px-2.5 py-0.5 whitespace-nowrap transition-colors select-none hover:bg-hover", live ? "text-ink" : "text-ink-2")}
          data-plan-chip={live ? "live" : "stopped"}
          data-plan-id={id}
        >
          <ProgressRing progress={total ? step / total : 0} size={14} />
          <span className="text-meta font-medium tabular-nums">
            {step}/{total}
          </span>
          <span className="min-w-0 truncate text-meta" data-plan-chip-step>
            {own.current}
          </span>
        </button>
      )}
    </PlanReveal>
  );
}

/** The chat's last exchange's outermost work summary header (`head`, as WorkGroup draws it) with the chat's newest plan
 *  (`p.plan`, the pill's) as its chip after it: while the turn runs, on the run that is going (a turn with words between
 *  its runs is several exchanges, and the plan may have been written in an earlier one), and once the turn was cut
 *  short (an interruption or a model API error, `p.cut`) with steps left; a turn that ended as it should draws its
 *  header alone. With the chip, the row holding both is what
 *  sticks while the summary is open (work-head.css `[data-work-head]`), and Collapse at its end is a button of its own
 *  (`collapse`); a header that spans its row gives the chip its place next to its words. */
export function PlanHead({ head, g, p, collapse }: { head: ReactElement; g: WorkGroupNode; p: WorkProps; collapse?: () => void }) {
  const plan = p.plan;
  const live = Boolean(p.turnLive ?? g.live);
  if (!plan || !isPlanOfTwo(plan) || (live ? !g.live : !(p.cut && plan.done < plan.total))) return head;
  return (
    <div data-work-head className="flex min-w-0 items-center gap-2.5">
      {head.type === "button" ? cloneElement(head as ReactElement<{ style?: CSSProperties }>, { style: { width: "auto" } }) : head}
      <PlanChip id={plan.id} plan={plan} live={live} />
      {collapse && (
        <button type="button" onClick={collapse} data-work-collapse className="ml-auto hidden shrink-0 items-center gap-1 pl-3 text-[length:var(--chat-secondary)] text-ink-3">
          {t("ui-disclosure.collapse")}
          <Icon name="chevronRight" size={12} stroke={2.2} style={{ transform: "rotate(-90deg)" }} />
        </button>
      )}
    </div>
  );
}

// ── whether the newest plan's chip is in view (latest-plan.ts usePlanOutOfView) ──

/** The watches running, each told to look for its chip again when a chip comes or goes: a chip takes the place of a
 *  header of the same size, which the body's ResizeObserver does not see. */
const watches = new Set<() => void>();
const chipMoved = () => {
  for (const look of watches) look();
};

/** Reports through `setOut` whether the chip of plan `id` in the chat's scroller `sc` is out of its view (scrolled past,
 *  not reached, or not drawn at all), until the returned stop is called. */
export function watchPlan(sc: Element, id: string, setOut: (out: boolean) => void): () => void {
  const find = () => sc.querySelector(`[data-plan-id="${CSS.escape(id)}"]`);
  return typeof IntersectionObserver === "undefined" ? watchByScroll(sc, find, setOut) : watchByIntersection(sc, id, find, setOut);
}

/** Calls `changed` when the chat's content box (the scroller's first child) changes size, or is replaced by a new one,
 *  which is watched from then on. */
function watchBody(sc: Element, changed: () => void): () => void {
  let body = sc.firstElementChild;
  const ro = new ResizeObserver(changed);
  if (body) ro.observe(body);
  const mo = typeof MutationObserver === "undefined" ? null : new MutationObserver(() => {
    if (sc.firstElementChild === body) return;
    if (body) ro.unobserve(body);
    body = sc.firstElementChild;
    if (body) ro.observe(body);
    changed();
  });
  mo?.observe(sc, { childList: true });
  return () => {
    ro.disconnect();
    mo?.disconnect();
  };
}

/** The browser says when the chip enters or leaves the view, so a scroll or a growing chat queries nothing and reads no
 *  layout (reading the rect of a chip in an unmounted exchange would lay that exchange out once the chat's
 *  width changed, #2485). Edge-adjacent counts as intersecting, the same rule as the measuring fallback. The chip is
 *  looked for again only once the one watched left the DOM, or while none is drawn: the body's ResizeObserver sees a chip
 *  that came or went; a chip redrawn at the same size in view sends its last report as it leaves; one redrawn at the same
 *  size out of view sends none (it was not intersecting and still is not), so a scroll checks that the watched chip is
 *  still in the DOM, which reads no layout, and looks for the new one at most once. */
function watchByIntersection(sc: Element, id: string, find: () => Element | null, setOut: (out: boolean) => void): () => void {
  let el: Element | null = null;
  const current = () => el?.isConnected && el.getAttribute("data-plan-id") === id;
  const refind = () => {
    if (current()) return;
    if (el) io.unobserve(el);
    el = find();
    // not drawn (inside a folded summary, or folded away by the hub with the work around it): the pill is where it shows
    if (!el) return setOut(true);
    io.observe(el);
  };
  // entries of a chip no longer watched may still be queued: only the watched chip's latest one counts
  const io = new IntersectionObserver((entries) => {
    const last = entries.findLast((e) => e.target === el);
    if (!last) return;
    if (current()) setOut(!last.isIntersecting);
    else refind();
  }, { root: sc });
  // while none is drawn, a scroll looks for nothing: a chip that comes back changes the body's size
  const onScroll = () => {
    if (el && !current()) refind();
  };
  refind();
  sc.addEventListener("scroll", onScroll, { passive: true });
  const unwatch = watchBody(sc, refind);
  watches.add(refind);
  return () => {
    watches.delete(refind);
    sc.removeEventListener("scroll", onScroll);
    unwatch();
    io.disconnect();
  };
}

/** Without IntersectionObserver (jsdom): measure the chip against the view on every scroll and resize. */
function watchByScroll(sc: Element, find: () => Element | null, setOut: (out: boolean) => void): () => void {
  const check = () => {
    const el = find();
    if (!el) return setOut(true);
    const r = el.getBoundingClientRect();
    const v = sc.getBoundingClientRect();
    setOut(r.bottom < v.top || r.top > v.bottom);
  };
  check();
  sc.addEventListener("scroll", check, { passive: true });
  const unwatch = watchBody(sc, check);
  watches.add(check);
  return () => {
    watches.delete(check);
    sc.removeEventListener("scroll", check);
    unwatch();
  };
}

// ── the pill above the composer ──

/** Above the composer while the newest plan's chip is out of view (cindy's TodoListCard): a still ring of how far along
 *  the current step is and "Step 3 of 5" (ChatView shows it only while steps are left, as cindy's PinnedPlanPanel).
 *  Hovering opens the whole list in a flyout above it and leaving closes it; a click pins it open (PlanReveal). The
 *  flyout's ✕ (Close Plan, `onClose`) hides the pill for this plan; the agent's plan itself is untouched. `live`: the
 *  turn runs, so the step in progress turns. */
export function PlanPill({ todos, total, step, live, onClose }: { todos: Todo[]; total?: number; step?: number; live?: boolean; onClose?: () => void }) {
  if (!todos.length) return null;
  // the hub's count where it sent one; the step comes from the items unless only the counts say it (an older node)
  const own = planProgress(todos);
  const p = { total: total ?? own.total, step: step ?? own.step };
  return (
    <div className="flex justify-center">
      <PlanReveal todos={todos} live={live} onClose={onClose} anchor="column" hover>
        {(tr) => (
          <button
            ref={tr.ref}
            id={tr.id}
            type="button"
            onClick={tr.toggleExpanded}
            onKeyDown={tr.onKeyDown}
            aria-controls={tr.controls}
            aria-expanded={tr.revealed}
            className="touch-hit flex cursor-pointer items-center gap-2 rounded-full border border-line bg-surface px-3.5 py-1.5 whitespace-nowrap transition-opacity select-none hover:opacity-80"
            data-plan-pill
          >
            <ProgressRing progress={p.total ? p.step / p.total : 0} />
            <span className="text-meta leading-none text-ink tabular-nums">{t("chat-plancard.step_of", { step: p.step, total: p.total })}</span>
          </button>
        )}
      </PlanReveal>
    </div>
  );
}
