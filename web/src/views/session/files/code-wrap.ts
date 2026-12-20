// Soft word-wrap helpers for code viewers (FileView CodeView and ArchiveCodeBody):
// - Persisted preference key shared across code previews.
// - Estimated prefix-sum windowing for very large files (> WRAP_DIRECT_LIMIT lines) so wrapped mode never bloats the DOM.
// - Accurate DOM-based first-visible-line detection and line-anchor scrolling for variable-height wrapped rows.
import { useCallback, useLayoutEffect, useMemo, useState } from "react";
import { columns } from "../../../lib/file-panels";
import { scrollBehavior } from "../../../ui/stream/motion";

/** Browser-local preference key for soft word-wrap in FileView / ArchiveCodeBody. */
export const CODE_WRAP_KEY = "persona.files.codeWrap";

/** Up to this many loaded lines, wrapped mode renders all lines directly for zero height-estimation drift. */
export const WRAP_DIRECT_LIMIT = 2500;

const STEP = 16;
const OVER = 40;
const CHAR_PX = 7.2; // approximate width of one 12px monospace character
const DEFAULT_WIDTH = 480;
const DEFAULT_HEIGHT = 600;

/** Estimate how many monospace columns fit in the code column of a scroller of `scrollerWidth` px. */
export function wrappedColumnsPerLine(scrollerWidth: number, digits: number): number {
  const width = scrollerWidth > 0 ? scrollerWidth : DEFAULT_WIDTH;
  // Gutter width = digits * ch + 25px; code span horizontal padding = pl-3 (12px) + pr-4 (16px) = 28px.
  const available = width - digits * CHAR_PX - 53;
  return Math.max(16, Math.floor(available / CHAR_PX));
}

/**
 * Prefix-sum vertical offsets (in px, relative to top padding) for `lines` when soft-wrapped.
 * `offsets[i]` is the estimated top of 0-based line `i`, and `offsets[lines.length]` is total content height.
 */
export function estimateWrappedOffsets(
  lines: readonly string[],
  charsPerLine: number,
  lineHeight: number,
  maxLine: number,
): Float64Array {
  const colsPerLine = Math.max(1, charsPerLine);
  const out = new Float64Array(lines.length + 1);
  for (let i = 0; i < lines.length; i++) {
    const raw = lines[i];
    const cols = raw.length > maxLine ? maxLine + 1 : columns(raw);
    const visualLines = Math.max(1, Math.ceil(cols / colsPerLine));
    out[i + 1] = out[i] + visualLines * lineHeight;
  }
  return out;
}

/** Binary-search the 0-based line index covering vertical offset `y` inside `offsets`. */
export function lineAtWrappedOffset(offsets: Float64Array, y: number): number {
  const count = offsets.length - 1;
  if (count <= 0 || y <= 0) return 0;
  let lo = 0;
  let hi = count - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (offsets[mid] <= y) lo = mid;
    else hi = mid - 1;
  }
  return lo;
}

/**
 * Find the 1-based line number of the first visible `[data-line]` row in `el`.
 * Uses binary search over rendered rows so lookups take O(log N) layout reads.
 */
export function firstVisibleCodeLine(el: HTMLDivElement, pad: number, lineHeight: number): number {
  const rows = el.querySelectorAll<HTMLElement>("[data-line]");
  if (rows.length === 0) return Math.floor(Math.max(0, el.scrollTop - pad) / lineHeight) + 1;
  const elRect = el.getBoundingClientRect();
  let lo = 0;
  let hi = rows.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (rows[mid].getBoundingClientRect().bottom > elRect.top + 1) hi = mid;
    else lo = mid + 1;
  }
  if (lo < rows.length) {
    const n = Number(rows[lo].getAttribute("data-line"));
    if (n > 0) return n;
  }
  // Unmeasured layout (e.g. jsdom with 0-height rects): fall back to fixed-height math.
  const last = rows[rows.length - 1];
  if (last.getBoundingClientRect().height > 0) {
    const n = Number(last.getAttribute("data-line"));
    if (n > 0) return n;
  }
  return Math.floor(Math.max(0, el.scrollTop - pad) / lineHeight) + 1;
}

/**
 * Scroll `el` so 1-based `targetLine` sits either at the top (`align: "top"`) or one third down (`align: "third"`).
 * Returns `true` if positioned accurately (unwrapped, or wrapped row was found in DOM), or `false` if only an
 * estimated scroll was applied because the row is outside the current large-file window.
 */
export function scrollToCodeLine(
  el: HTMLDivElement,
  targetLine: number,
  opts: {
    wrapped: boolean;
    pad: number;
    lineHeight: number;
    align: "top" | "third";
    smooth?: boolean;
    offsets?: Float64Array | null;
  },
): boolean {
  const { wrapped, pad, lineHeight, align, smooth, offsets } = opts;
  const setScroll = (top: number) => {
    if (smooth && typeof el.scrollTo === "function") el.scrollTo({ top, behavior: scrollBehavior() });
    else el.scrollTop = top;
  };
  if (!wrapped) {
    const y = pad + (targetLine - 1) * lineHeight;
    setScroll(align === "third" ? Math.max(0, y - el.clientHeight / 3) : Math.max(0, y));
    return true;
  }
  const row = el.querySelector<HTMLElement>(`[data-line="${targetLine}"]`);
  if (row) {
    const elRect = el.getBoundingClientRect();
    const rowRect = row.getBoundingClientRect();
    const rowTop =
      rowRect.height > 0 || rowRect.top !== 0 || elRect.top !== 0
        ? rowRect.top - elRect.top + el.scrollTop
        : row.offsetTop;
    const desired = align === "third" ? Math.max(0, rowTop - el.clientHeight / 3) : Math.max(0, rowTop);
    setScroll(desired);
    return true;
  }
  if (offsets && targetLine >= 1 && targetLine < offsets.length) {
    const approx = pad + offsets[targetLine - 1];
    setScroll(align === "third" ? Math.max(0, approx - el.clientHeight / 3) : Math.max(0, approx));
  }
  return false;
}

/**
 * Estimated variable-height windowing used only when soft-wrap is enabled on very large files
 * (`lines.length > WRAP_DIRECT_LIMIT`). Keeps DOM size bounded without overlapping rows.
 */
export function useWrappedWindow(
  scroller: React.RefObject<HTMLElement | null>,
  lines: readonly string[],
  opts: { enabled: boolean; digits: number; lineHeight: number; pad: number; maxLine: number },
): {
  start: number;
  end: number;
  topSpace: number;
  bottomSpace: number;
  offsets: Float64Array | null;
  focusLine: (line: number) => void;
} {
  const { enabled, digits, lineHeight, pad, maxLine } = opts;
  const count = lines.length;
  const [scrollerWidth, setScrollerWidth] = useState(DEFAULT_WIDTH);
  const [win, setWin] = useState<[number, number]>([0, Math.min(count, 96)]);

  const charsPerLine = wrappedColumnsPerLine(scrollerWidth, digits);
  const offsets = useMemo(
    () => (enabled ? estimateWrappedOffsets(lines, charsPerLine, lineHeight, maxLine) : null),
    [enabled, lines, charsPerLine, lineHeight, maxLine],
  );

  useLayoutEffect(() => {
    const el = scroller.current;
    if (!enabled || !el || !offsets) return;
    let raf = 0;
    const update = () => {
      raf = 0;
      const w = el.clientWidth;
      if (w > 0) setScrollerWidth((prev) => (Math.abs(prev - w) >= 8 ? w : prev));
      const viewTop = Math.max(0, el.scrollTop - pad);
      const viewBottom = viewTop + (el.clientHeight || DEFAULT_HEIGHT);
      const first = lineAtWrappedOffset(offsets, viewTop);
      const last = lineAtWrappedOffset(offsets, viewBottom);
      const s = Math.max(0, Math.floor((first - OVER) / STEP) * STEP);
      const e = Math.min(count, Math.ceil((last + 1 + OVER) / STEP) * STEP);
      setWin((prev) => (prev[0] === s && prev[1] === e ? prev : [s, e]));
    };
    const later = () => {
      if (!raf) raf = requestAnimationFrame(update);
    };
    update();
    el.addEventListener("scroll", later, { passive: true });
    const ro = new ResizeObserver(later);
    ro.observe(el);
    return () => {
      el.removeEventListener("scroll", later);
      ro.disconnect();
      cancelAnimationFrame(raf);
    };
  }, [enabled, scroller, offsets, count, pad]);

  const focusLine = useCallback(
    (line: number) => {
      if (!enabled || count === 0) return;
      const idx = Math.max(0, Math.min(count - 1, line - 1));
      const s = Math.max(0, Math.floor((idx - OVER) / STEP) * STEP);
      const e = Math.min(count, Math.ceil((idx + 1 + OVER) / STEP) * STEP);
      setWin((prev) => (prev[0] === s && prev[1] === e ? prev : [s, e]));
    },
    [enabled, count],
  );

  if (!enabled || !offsets) {
    return { start: 0, end: 0, topSpace: 0, bottomSpace: 0, offsets: null, focusLine };
  }
  const start = Math.min(win[0], count);
  const end = Math.min(win[1], count);
  return {
    start,
    end,
    topSpace: offsets[start],
    bottomSpace: offsets[count] - offsets[end],
    offsets,
    focusLine,
  };
}
