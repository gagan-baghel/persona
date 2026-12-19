// A trackpad pinch (or ctrl + wheel) on an image in the file panel zooms the picture, not the page (#23169), with the
// chat viewer's zoom model (lib/image-zoom.ts: 1–6× at the pointer, never pulled off an edge). A plain wheel still
// scrolls the panel. Once zoomed a drag moves the picture, and a double click or 0 goes back to fit.
import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent, type RefObject } from "react";
import { clampView, IDENTITY, isZoomed, panView, wheelFactor, zoomAt, type Point, type Rect, type Size, type View } from "../../../lib/image-zoom";

/** Where the picture sits at 1× in the canvas, from its on-screen box drawn under `v`, and the canvas's size. */
export function fittedIn(picture: DOMRect, canvas: DOMRect, v: View): { fit: Rect; area: Size } {
  return {
    fit: { x: picture.left - canvas.left - v.x, y: picture.top - canvas.top - v.y, width: picture.width / v.scale, height: picture.height / v.scale },
    area: { width: canvas.width, height: canvas.height },
  };
}

/** The pinch's next view, or null when the wheel is not a pinch (a plain wheel scrolls the panel). */
export function pinchView(v: View, e: { deltaY: number; deltaMode: number; ctrlKey: boolean }, p: Point, fit: Rect, area: Size): View | null {
  if (!e.ctrlKey || fit.width <= 0 || fit.height <= 0) return null;
  return zoomAt(v, wheelFactor(e), p, fit, area);
}

/** The CSS that draws `v` on the picture (its origin is the fitted top-left, as lib/image-zoom.ts counts). */
export function viewTransform(v: View): string | undefined {
  return isZoomed(v) ? `translate(${v.x}px, ${v.y}px) scale(${v.scale})` : undefined;
}

export function useImagePinch(canvas: RefObject<HTMLElement | null>, picture: RefObject<HTMLElement | null>, key: string) {
  const [view, setView] = useState<View>(IDENTITY);
  const viewRef = useRef(view);
  viewRef.current = view;
  const drag = useRef<Point | null>(null);
  const [dragging, setDragging] = useState(false);
  // another picture (a fallback, another file) starts at fit
  useEffect(() => setView(IDENTITY), [key]);

  const geometry = () => {
    const c = canvas.current,
      p = picture.current;
    return c && p ? fittedIn(p.getBoundingClientRect(), c.getBoundingClientRect(), viewRef.current) : null;
  };

  // React's wheel listener is passive, so it could not keep the browser from zooming the page
  useEffect(() => {
    const el = canvas.current;
    if (!el) return;
    const wheel = (e: WheelEvent) => {
      const g = geometry();
      if (!g || !e.ctrlKey) return;
      const r = el.getBoundingClientRect();
      const next = pinchView(viewRef.current, e, { x: e.clientX - r.left, y: e.clientY - r.top }, g.fit, g.area);
      if (!next) return;
      e.preventDefault();
      setView(next);
    };
    el.addEventListener("wheel", wheel, { passive: false });
    return () => el.removeEventListener("wheel", wheel);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const zoomed = isZoomed(view);
  const reset = () => setView(IDENTITY);
  const handlers = {
    onPointerDown: (e: PointerEvent<HTMLElement>) => {
      if (!zoomed || e.button !== 0) return;
      drag.current = { x: e.clientX, y: e.clientY };
      e.currentTarget.setPointerCapture?.(e.pointerId);
      setDragging(true);
    },
    onPointerMove: (e: PointerEvent<HTMLElement>) => {
      const last = drag.current,
        g = geometry();
      if (!last || !g) return;
      drag.current = { x: e.clientX, y: e.clientY };
      setView((v) => panView(clampView(v, g.fit, g.area), e.clientX - last.x, e.clientY - last.y, g.fit, g.area));
    },
    onPointerUp: () => {
      drag.current = null;
      setDragging(false);
    },
    onPointerCancel: () => {
      drag.current = null;
      setDragging(false);
    },
    onDoubleClick: () => {
      if (zoomed) reset();
    },
    onKeyDown: (e: KeyboardEvent<HTMLElement>) => {
      if (zoomed && e.key === "0" && !e.metaKey && !e.ctrlKey && !e.altKey) {
        e.preventDefault();
        reset();
      }
    },
  };
  return { view, zoomed, dragging, handlers };
}
