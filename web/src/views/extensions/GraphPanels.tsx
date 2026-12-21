// The graph canvas's walkthrough and the phone's sheet (#31932; ViewBody10.tsx draws the canvas): the steps as a list
// above the outline (the whole graph first, then each step, the current one open with its detail), as one row above
// a narrow page's canvas, and the bottom sheet a phone's Full screen keeps everything in. Styles: ViewBody10.css.
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { t } from "../../i18n";
import { cx, IconButton } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

export interface StepLike { title: string; detail?: string }

/** A step's title as the list shows it: a number the author wrote in front of it ("1. ", "2、") goes, the chip says it. */
export function stepTitle(title: string, index: number): string {
  const m = /^\s*(\d+)\s*[.、．:：)）]\s*/.exec(title);
  return m && Number(m[1]) === index + 1 && m[0].length < title.length ? title.slice(m[0].length) : title;
}

/** Where the walkthrough is: "1 / 3", or "3 steps" on the whole graph. */
const position = (index: number, count: number) => (index < 0 ? t("extensions-viewbody.graph_steps_count", { count }) : `${index + 1} / ${count}`);

function Arrows({ index, count, onPick }: { index: number; count: number; onPick: (i: number) => void }) {
  return (
    <span className="flex shrink-0 items-center">
      <IconButton icon="chevronLeft" label={t("extensions-viewbody.graph_step_previous")} size={28} disabled={index < 0} onClick={() => onPick(index - 1)} />
      <IconButton icon="chevronRight" label={t("extensions-viewbody.graph_step_next")} size={28} disabled={index >= count - 1} onClick={() => onPick(index + 1)} />
    </span>
  );
}

/**
 * The steps: `panel` is the list down the leading side (the whole graph, then each step, ↑ / ↓ walk it), `bar` the one
 * row above a narrow page's canvas, `sheet` the head of the phone's sheet (the list too once it is pulled up).
 * `status` is what a screen reader hears when the step changes.
 */
export function GraphSteps({ steps, index, onPick, variant, status, open }: {
  steps: StepLike[];
  index: number;
  onPick: (i: number) => void;
  variant: "panel" | "bar" | "sheet";
  status: string;
  /** The sheet is pulled up past its peek: the detail in full and the list. */
  open?: boolean;
}) {
  const count = steps.length;
  const current = index >= 0 ? steps[index] : undefined;
  const listKey = (e: React.KeyboardEvent) => {
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp" && e.key !== "Home" && e.key !== "End") return;
    e.preventDefault();
    const next = e.key === "Home" ? -1 : e.key === "End" ? count - 1 : Math.max(-1, Math.min(count - 1, index + (e.key === "ArrowDown" ? 1 : -1)));
    onPick(next);
    const row = (e.currentTarget as HTMLElement).querySelector<HTMLElement>(`[data-graph-step-row="${next}"]`);
    row?.focus();
  };
  const live = <span className="sr-only" role="status" aria-atomic="true">{status}</span>;
  const chip = (i: number) => (
    <span aria-hidden className={cx("graph-step-chip", i === index && "graph-step-chip-on")}>
      {i < 0 ? <Icon name="fit" size={11} /> : i + 1}
    </span>
  );
  const row = (i: number) => {
    const s = i >= 0 ? steps[i] : undefined;
    const on = i === index;
    return (
      <button
        key={i}
        type="button"
        data-graph-step-row={i}
        aria-current={on ? "step" : undefined}
        tabIndex={on ? 0 : -1}
        onClick={() => onPick(i)}
        className={cx("graph-step-row", on && "graph-step-row-on")}
      >
        {chip(i)}
        <span className="graph-step-text">
          <span className="graph-step-title">{s ? stepTitle(s.title, i) : t("extensions-viewbody.graph_overview")}</span>
          {on && s?.detail && <span className="graph-step-detail">{s.detail}</span>}
        </span>
      </button>
    );
  };
  if (variant === "panel") {
    return (
      <div data-graph-steps="" className="graph-steps">
        <div className="graph-panel-head">
          <span className="graph-panel-title">{t("extensions-viewbody.graph_steps")}</span>
          <span className="graph-panel-count">{position(index, count)}</span>
          <span className="flex-1" />
          <Arrows index={index} count={count} onPick={onPick} />
        </div>
        <div role="group" aria-label={t("extensions-viewbody.graph_steps")} className="graph-step-list" onKeyDown={listKey}>
          {row(-1)}
          {steps.map((_, i) => row(i))}
        </div>
        {live}
      </div>
    );
  }
  // the bar and the sheet's head: the current step on one row, the arrows at its end
  return (
    <div data-graph-steps="" className={variant === "bar" ? "graph-steps-bar" : "graph-steps-sheet"}>
      <div className="graph-steps-head">
        {chip(index)}
        <span className="graph-steps-now">{current ? stepTitle(current.title, index) : t("extensions-viewbody.graph_overview")}</span>
        <Arrows index={index} count={count} onPick={onPick} />
      </div>
      <p className={cx("graph-steps-detail", !open && "graph-steps-detail-one")}>{current ? current.detail ?? "" : position(-1, count)}</p>
      {open && variant === "sheet" && (
        <div role="group" aria-label={t("extensions-viewbody.graph_steps")} className="graph-step-list" onKeyDown={listKey}>
          {row(-1)}
          {steps.map((_, i) => row(i))}
        </div>
      )}
      {live}
    </div>
  );
}

export type Detent = "peek" | "half" | "full";
const SHARE: Record<Detent, number> = { peek: 0, half: 0.5, full: 0.88 };
const PEEK = 132;

/**
 * The phone's sheet over a Full screen canvas: peek (the head only), half and full; the handle drags it (it snaps to the
 * nearest, a quick flick goes one further) and a tap on it goes up one, from full back to peek. It tells the canvas how
 * much of the stage it covers, so the camera keeps what it shows above it.
 */
export function GraphSheet({ detent, onDetent, onCover, children }: {
  detent: Detent;
  onDetent: (d: Detent) => void;
  onCover: (px: number) => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [stageH, setStageH] = useState(0);
  const [drag, setDrag] = useState<number | null>(null);
  const start = useRef<{ y: number; h: number; t: number; moved: boolean } | null>(null);
  const heightOf = useCallback((d: Detent) => (d === "peek" ? PEEK : Math.max(PEEK, Math.round(stageH * SHARE[d]))), [stageH]);
  useLayoutEffect(() => {
    const parent = ref.current?.parentElement;
    if (!parent) return;
    const read = () => setStageH(parent.clientHeight);
    read();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(read);
    ro.observe(parent);
    return () => ro.disconnect();
  }, []);
  const height = drag ?? heightOf(detent);
  useEffect(() => onCover(heightOf(detent)), [detent, heightOf, onCover]);
  const order: Detent[] = ["peek", "half", "full"];
  const down = (e: React.PointerEvent) => {
    if (e.button !== 0) return;
    start.current = { y: e.clientY, h: height, t: performance.now(), moved: false };
    (e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
  };
  const move = (e: React.PointerEvent) => {
    const s = start.current;
    if (!s) return;
    const dy = s.y - e.clientY;
    if (!s.moved && Math.abs(dy) < 4) return;
    s.moved = true;
    setDrag(Math.max(PEEK - 24, Math.min(heightOf("full"), s.h + dy)));
  };
  const up = (e: React.PointerEvent) => {
    const s = start.current;
    start.current = null;
    if (!s) return;
    if (!s.moved) {
      onDetent(order[(order.indexOf(detent) + 1) % order.length]);
      return;
    }
    const h = s.h + (s.y - e.clientY);
    const speed = (s.y - e.clientY) / Math.max(1, performance.now() - s.t); // px per ms, up is positive
    let nearest = order.reduce((best, d) => (Math.abs(heightOf(d) - h) < Math.abs(heightOf(best) - h) ? d : best), detent);
    if (Math.abs(speed) > 0.5) {
      const i = order.indexOf(nearest) + (speed > 0 && heightOf(nearest) <= h ? 1 : speed < 0 && heightOf(nearest) >= h ? -1 : 0);
      nearest = order[Math.max(0, Math.min(order.length - 1, i))];
    }
    setDrag(null);
    onDetent(nearest);
  };
  return (
    <div ref={ref} data-graph-sheet={detent} className={cx("graph-sheet", drag !== null && "graph-sheet-dragging")} style={{ height }}>
      <button
        type="button"
        data-graph-sheet-handle=""
        aria-label={t("extensions-viewbody.graph_sheet_handle")}
        className="graph-sheet-handle"
        onPointerDown={down}
        onPointerMove={move}
        onPointerUp={up}
        onPointerCancel={() => {
          start.current = null;
          setDrag(null);
        }}
      >
        <span aria-hidden className="graph-sheet-grip" />
      </button>
      <div className={cx("graph-sheet-body", detent === "peek" && drag === null && "graph-sheet-body-still")}>{children}</div>
    </div>
  );
}
