// Unified proportional scaling and pan-zoom engine for embedded and fullscreen 1:1 preview stages (#28869).
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { UIPlacementFormFactor } from "../../../lib/ui-placements-projection";
import { DESKTOP_BASE_H, DESKTOP_BASE_W, PHONE_BASE_H, PHONE_BASE_W } from "./preview/previewShared";

const EMBEDDED_DESKTOP_MAX_SCALE = 0.64;
const EMBEDDED_PHONE_MAX_SCALE = 0.56;
const FULLSCREEN_MAX_SCALE = 0.88;
const PAN_EDGE_BREATHING = 64;
const PAN_MIN_NUDGE = 80;

export const MIN_SCALE = 0.34;
export const MAX_SCALE = 2.0;
export const ZOOM_STEP = 0.1;
export const DRAG_THRESHOLD_PX = 5;

export interface StagePan {
  x: number;
  y: number;
}

export interface StageBox {
  width: number;
  height: number;
}

const ZERO_PAN: StagePan = { x: 0, y: 0 };

export function clampScale(scale: number): number {
  if (!Number.isFinite(scale)) return MIN_SCALE;
  return Math.max(MIN_SCALE, Math.min(MAX_SCALE, scale));
}

export function computeAutoScale({
  formFactor,
  fullscreen,
  stageBox,
  baseW,
  baseH,
}: {
  formFactor: UIPlacementFormFactor;
  fullscreen: boolean;
  stageBox: StageBox;
  baseW: number;
  baseH: number;
}): number {
  const padX = fullscreen ? 40 : 32;
  const padY = fullscreen ? 36 : 32;
  const availW = Math.max(240, stageBox.width - padX);
  const availH = Math.max(240, stageBox.height - padY);
  const fitW = availW / baseW;
  const fitH = availH / baseH;
  const maxFit = fullscreen
    ? FULLSCREEN_MAX_SCALE
    : formFactor === "regular"
      ? EMBEDDED_DESKTOP_MAX_SCALE
      : EMBEDDED_PHONE_MAX_SCALE;
  return clampScale(Math.round(Math.min(fitW, fitH, maxFit) * 100) / 100);
}

export function clampPan(
  pan: StagePan,
  scale: number,
  baseW: number,
  baseH: number,
  stageBox: StageBox,
): StagePan {
  const vw = Math.max(1, stageBox.width);
  const vh = Math.max(1, stageBox.height);
  const scaledW = baseW * scale;
  const scaledH = baseH * scale;
  const minVisibleW = Math.min(scaledW * 0.5, vw * 0.5, 160);
  const minVisibleH = Math.min(scaledH * 0.5, vh * 0.5, 140);
  const keepInViewX = Math.max(0, (scaledW + vw) / 2 - minVisibleW);
  const keepInViewY = Math.max(0, (scaledH + vh) / 2 - minVisibleH);
  const maxPanX =
    scaledW > vw
      ? Math.min(keepInViewX, (scaledW - vw) / 2 + PAN_EDGE_BREATHING)
      : Math.min(keepInViewX, Math.max((vw - scaledW) / 2 + PAN_EDGE_BREATHING, PAN_MIN_NUDGE));
  const maxPanY =
    scaledH > vh
      ? Math.min(keepInViewY, (scaledH - vh) / 2 + PAN_EDGE_BREATHING)
      : Math.min(keepInViewY, Math.max((vh - scaledH) / 2 + PAN_EDGE_BREATHING, PAN_MIN_NUDGE));

  const clampAxis = (value: number, bound: number) => {
    if (!Number.isFinite(value)) return 0;
    const clamped = Math.max(-bound, Math.min(bound, value));
    return Math.abs(clamped) < 0.01 ? 0 : Math.round(clamped * 100) / 100;
  };

  return {
    x: clampAxis(pan.x, maxPanX),
    y: clampAxis(pan.y, maxPanY),
  };
}

export function computeAnchoredZoom({
  currentScale,
  nextScale,
  currentPan,
  anchorDx,
  anchorDy,
  baseW,
  baseH,
  stageBox,
}: {
  currentScale: number;
  nextScale: number;
  currentPan: StagePan;
  anchorDx: number;
  anchorDy: number;
  baseW: number;
  baseH: number;
  stageBox: StageBox;
}): { scale: number; pan: StagePan } {
  const clampedNext = clampScale(nextScale);
  if (!Number.isFinite(currentScale) || currentScale <= 0) {
    return {
      scale: clampedNext,
      pan: clampPan(currentPan, clampedNext, baseW, baseH, stageBox),
    };
  }
  const ratio = clampedNext / currentScale;
  const nextPan = {
    x: anchorDx - (anchorDx - currentPan.x) * ratio,
    y: anchorDy - (anchorDy - currentPan.y) * ratio,
  };
  return {
    scale: clampedNext,
    pan: clampPan(nextPan, clampedNext, baseW, baseH, stageBox),
  };
}

export function wheelDeltaToScaleFactor(deltaY: number, deltaMode: number): number {
  let dy = deltaY;
  if (deltaMode === 1) dy *= 16;
  else if (deltaMode === 2) dy *= 100;
  const clamped = Math.max(-240, Math.min(240, dy));
  return Math.exp(-clamped * 0.0022);
}

interface StageViewState {
  customScale: number | null;
  pan: StagePan;
}

export function useStageScale({
  formFactor,
  fullscreen,
  inspectorOpen,
  scene,
  onInteractStart,
}: {
  formFactor: UIPlacementFormFactor;
  fullscreen: boolean;
  inspectorOpen: boolean;
  scene?: string;
  onInteractStart?: () => void;
}) {
  const [view, setView] = useState<StageViewState>({ customScale: null, pan: ZERO_PAN });
  const [stageBox, setStageBox] = useState<StageBox>({ width: 960, height: 500 });
  const stageViewportRef = useRef<HTMLDivElement>(null);

  const baseW = formFactor === "regular" ? DESKTOP_BASE_W : PHONE_BASE_W;
  const baseH = formFactor === "regular" ? DESKTOP_BASE_H : PHONE_BASE_H;

  useEffect(() => {
    const el = stageViewportRef.current;
    if (!el) return;
    const measure = () => {
      const w = el.clientWidth;
      const h = el.clientHeight;
      if (w > 0 || h > 0) {
        setStageBox((prev) => {
          const nextW = w > 0 ? w : prev.width;
          const nextH = h > 0 ? h : prev.height;
          return prev.width === nextW && prev.height === nextH ? prev : { width: nextW, height: nextH };
        });
      }
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [fullscreen, inspectorOpen, formFactor]);

  // Reset both zoom and pan whenever switching fullscreen or device form factor.
  useEffect(() => {
    setView({ customScale: null, pan: ZERO_PAN });
  }, [fullscreen, formFactor]);

  // Re-center pan when switching preview scenes so the newly selected scene starts framed cleanly.
  const prevSceneRef = useRef(scene);
  useEffect(() => {
    if (prevSceneRef.current !== scene) {
      prevSceneRef.current = scene;
      setView((prev) => (prev.pan.x === 0 && prev.pan.y === 0 ? prev : { ...prev, pan: ZERO_PAN }));
    }
  }, [scene]);

  const autoScale = useMemo(
    () => computeAutoScale({ formFactor, fullscreen, stageBox, baseW, baseH }),
    [baseH, baseW, formFactor, fullscreen, stageBox],
  );

  const effectiveScale = useMemo(
    () => clampScale(view.customScale ?? autoScale),
    [autoScale, view.customScale],
  );

  const pan = useMemo(
    () => clampPan(view.pan, effectiveScale, baseW, baseH, stageBox),
    [baseH, baseW, effectiveScale, stageBox, view.pan],
  );

  const layoutRef = useRef({ autoScale, baseW, baseH, stageBox, onInteractStart });
  layoutRef.current = { autoScale, baseW, baseH, stageBox, onInteractStart };

  const resetView = useCallback(() => {
    layoutRef.current.onInteractStart?.();
    setView({ customScale: null, pan: ZERO_PAN });
  }, []);

  const setCustomScale = useCallback((scale: number | null) => {
    layoutRef.current.onInteractStart?.();
    if (scale === null) {
      setView({ customScale: null, pan: ZERO_PAN });
      return;
    }
    const { autoScale: auto, baseW: bw, baseH: bh, stageBox: box } = layoutRef.current;
    setView((prev) => {
      const currentScale = clampScale(prev.customScale ?? auto);
      const currentPan = clampPan(prev.pan, currentScale, bw, bh, box);
      const result = computeAnchoredZoom({
        currentScale,
        nextScale: scale,
        currentPan,
        anchorDx: 0,
        anchorDy: 0,
        baseW: bw,
        baseH: bh,
        stageBox: box,
      });
      return { customScale: result.scale, pan: result.pan };
    });
  }, []);

  const stepZoom = useCallback((direction: -1 | 1) => {
    layoutRef.current.onInteractStart?.();
    const { autoScale: auto, baseW: bw, baseH: bh, stageBox: box } = layoutRef.current;
    setView((prev) => {
      const currentScale = clampScale(prev.customScale ?? auto);
      const currentPan = clampPan(prev.pan, currentScale, bw, bh, box);
      const nextRaw = Math.round((currentScale + direction * ZOOM_STEP) * 100) / 100;
      const result = computeAnchoredZoom({
        currentScale,
        nextScale: nextRaw,
        currentPan,
        anchorDx: 0,
        anchorDy: 0,
        baseW: bw,
        baseH: bh,
        stageBox: box,
      });
      return { customScale: result.scale, pan: result.pan };
    });
  }, []);

  const zoomByFactor = useCallback((factor: number, anchorDx: number, anchorDy: number) => {
    const { autoScale: auto, baseW: bw, baseH: bh, stageBox: box } = layoutRef.current;
    setView((prev) => {
      const currentScale = clampScale(prev.customScale ?? auto);
      const currentPan = clampPan(prev.pan, currentScale, bw, bh, box);
      const result = computeAnchoredZoom({
        currentScale,
        nextScale: currentScale * factor,
        currentPan,
        anchorDx,
        anchorDy,
        baseW: bw,
        baseH: bh,
        stageBox: box,
      });
      return { customScale: result.scale, pan: result.pan };
    });
  }, []);

  const setPan = useCallback((next: StagePan | ((prev: StagePan) => StagePan)) => {
    const { autoScale: auto, baseW: bw, baseH: bh, stageBox: box } = layoutRef.current;
    setView((prev) => {
      const currentScale = clampScale(prev.customScale ?? auto);
      const currentPan = clampPan(prev.pan, currentScale, bw, bh, box);
      const target = typeof next === "function" ? next(currentPan) : next;
      const clamped = clampPan(target, currentScale, bw, bh, box);
      if (clamped.x === prev.pan.x && clamped.y === prev.pan.y) return prev;
      return { ...prev, pan: clamped };
    });
  }, []);

  const applyPinchTransform = useCallback((nextScale: number, nextPan: StagePan) => {
    const { baseW: bw, baseH: bh, stageBox: box } = layoutRef.current;
    const clampedScale = clampScale(nextScale);
    const clampedPan = clampPan(nextPan, clampedScale, bw, bh, box);
    setView({ customScale: clampedScale, pan: clampedPan });
  }, []);

  const scaledW = Math.round(baseW * effectiveScale);
  const scaledH = Math.round(baseH * effectiveScale);
  const zoomPercent = Math.round(effectiveScale * 100);
  const isViewModified = view.customScale !== null || Math.abs(pan.x) >= 0.5 || Math.abs(pan.y) >= 0.5;

  return {
    stageViewportRef,
    baseW,
    baseH,
    autoScale,
    effectiveScale,
    pan,
    scaledW,
    scaledH,
    zoomPercent,
    isViewModified,
    setCustomScale,
    stepZoom,
    zoomByFactor,
    setPan,
    applyPinchTransform,
    resetView,
  };
}
