// The graph canvas's camera (#31932; views/extensions/ViewBody10.tsx): where a view is, what fits a box into the part
// of the stage nothing floats over, whether a box is already in sight, and the flight from one view to another. The
// layer's transform is written at once (a redraw, a test or a later gesture reads the view it ends on); the flight is
// only how it looks on the way, played by the Web Animations API where there is one, and skipped under Reduce Motion.

export interface CanvasView { x: number; y: number; zoom: number }
export interface Rect { x: number; y: number; w: number; h: number }
/** What floats over the stage's edges (the inspector on the right, the phone's sheet at the bottom), in px. */
export interface Cover { top?: number; right?: number; bottom?: number; left?: number }

/** A step's flight and the zoom buttons' glide; the step's highlight takes HIGHLIGHT_MS. */
export const FLY_MS = 520;
export const GLIDE_MS = 200;
export const HIGHLIGHT_MS = 320;
/** Ease in and out: a flight starts and lands gently. */
export const FLY_EASE = "cubic-bezier(0.65, 0, 0.35, 1)";

const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));

export const transformOf = (v: CanvasView) => `translate(${v.x}px, ${v.y}px) scale(${v.zoom})`;

/** The stage's free area: the stage less what floats over it. */
export function freeArea(w: number, h: number, cover: Cover = {}): Rect {
  const l = cover.left ?? 0, r = cover.right ?? 0, t = cover.top ?? 0, b = cover.bottom ?? 0;
  return { x: l, y: t, w: Math.max(1, w - l - r), h: Math.max(1, h - t - b) };
}

/** The view that fits `box` (layer px) into the free area with `inset` around it, its zoom held to [lo, hi], centred. */
export function fitView(box: Rect, area: Rect, inset: number, lo: number, hi: number): CanvasView {
  const zoom = clamp(Math.min((area.w - 2 * inset) / Math.max(1, box.w), (area.h - 2 * inset) / Math.max(1, box.h)), lo, hi);
  return { zoom, x: area.x + area.w / 2 - (box.x + box.w / 2) * zoom, y: area.y + area.h / 2 - (box.y + box.h / 2) * zoom };
}

/** Is `box` (layer px) wholly inside the free area under view `v`, `margin` px clear of its edges? */
export function inSight(box: Rect, v: CanvasView, area: Rect, margin: number): boolean {
  const x = v.x + box.x * v.zoom, y = v.y + box.y * v.zoom;
  return x >= area.x + margin && y >= area.y + margin && x + box.w * v.zoom <= area.x + area.w - margin && y + box.h * v.zoom <= area.y + area.h - margin;
}

/** The smallest box around some boxes. */
export function around(boxes: Rect[]): Rect | null {
  if (!boxes.length) return null;
  const x = Math.min(...boxes.map((b) => b.x)), y = Math.min(...boxes.map((b) => b.y));
  return { x, y, w: Math.max(...boxes.map((b) => b.x + b.w)) - x, h: Math.max(...boxes.map((b) => b.y + b.h)) - y };
}

export const reducedMotion = (): boolean => typeof window !== "undefined" && !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

/**
 * Moves the layer from `from` to `to`: the transform is `to` at once; the animation plays the way there, for `ms`, with
 * a zoom dip at the middle of a long flight (`dip`, a fraction of the zoom) so the person sees where it goes. Returns a
 * stop that ends the animation where the transform already is (a new gesture takes over from there).
 */
export function fly(pane: HTMLElement, from: CanvasView, to: CanvasView, ms: number, dip = 0): () => void {
  pane.style.transform = transformOf(to);
  if (reducedMotion() || typeof pane.animate !== "function" || ms <= 0) return () => {};
  const same = Math.abs(from.x - to.x) < 0.5 && Math.abs(from.y - to.y) < 0.5 && Math.abs(from.zoom - to.zoom) < 0.001;
  if (same) return () => {};
  const frames: Keyframe[] = [{ transform: transformOf(from) }];
  if (dip > 0) {
    // the midpoint of the way, drawn a little smaller: the point between the two centres stays where it would be
    const zoom = ((from.zoom + to.zoom) / 2) * (1 - dip);
    const mid = { x: (from.x + to.x) / 2, y: (from.y + to.y) / 2, zoom: (from.zoom + to.zoom) / 2 };
    const k = zoom / mid.zoom;
    const cx = pane.parentElement?.clientWidth ? pane.parentElement.clientWidth / 2 : 0;
    const cy = pane.parentElement?.clientHeight ? pane.parentElement.clientHeight / 2 : 0;
    frames.push({ offset: 0.5, transform: transformOf({ zoom, x: cx - (cx - mid.x) * k, y: cy - (cy - mid.y) * k }) });
  }
  frames.push({ transform: transformOf(to) });
  const anim = pane.animate(frames, { duration: ms, easing: FLY_EASE });
  return () => anim.cancel();
}

/** Is the flight between two views long enough for a zoom dip: the centre moves more than half the stage? */
export function farFlight(from: CanvasView, to: CanvasView, w: number, h: number): boolean {
  return Math.hypot(from.x - to.x, from.y - to.y) > Math.max(w, h) / 2;
}
