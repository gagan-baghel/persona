// @vitest-environment jsdom
// Unit tests for the unified embedded/fullscreen pan-zoom engine in useStageScale.ts (#28869).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { UIPlacementFormFactor } from "../../../lib/ui-placements-projection";
import { DESKTOP_BASE_H, DESKTOP_BASE_W, PHONE_BASE_H, PHONE_BASE_W } from "./preview/previewShared";
import {
  clampPan,
  clampScale,
  computeAnchoredZoom,
  computeAutoScale,
  DRAG_THRESHOLD_PX,
  MAX_SCALE,
  MIN_SCALE,
  useStageScale,
  wheelDeltaToScaleFactor,
  ZOOM_STEP,
} from "./useStageScale";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("useStageScale pure math helpers", () => {
  it("exposes expected zoom bounds and drag threshold constants", () => {
    expect(MIN_SCALE).toBe(0.34);
    expect(MAX_SCALE).toBe(2.0);
    expect(ZOOM_STEP).toBe(0.1);
    expect(DRAG_THRESHOLD_PX).toBe(5);
  });

  it("clamps scale strictly within [34%, 200%] and handles non-finite inputs", () => {
    expect(clampScale(0.1)).toBe(MIN_SCALE);
    expect(clampScale(3.5)).toBe(MAX_SCALE);
    expect(clampScale(1.45)).toBe(1.45);
    expect(clampScale(Number.NaN)).toBe(MIN_SCALE);
    expect(clampScale(Number.POSITIVE_INFINITY)).toBe(MIN_SCALE);
  });

  it("fits the full 1280x760 desktop and 390x844 phone artboard inside embedded and fullscreen viewports without clipping", () => {
    const embeddedWide = computeAutoScale({
      formFactor: "regular",
      fullscreen: false,
      stageBox: { width: 960, height: 520 },
      baseW: DESKTOP_BASE_W,
      baseH: DESKTOP_BASE_H,
    });
    expect(embeddedWide).toBeLessThanOrEqual(0.64);
    expect(DESKTOP_BASE_W * embeddedWide).toBeLessThanOrEqual(960 - 32 + 1);
    expect(DESKTOP_BASE_H * embeddedWide).toBeLessThanOrEqual(520 - 32 + 1);

    // Short laptop viewport: height constrains autoScale so artboard never clips vertically.
    const embeddedShort = computeAutoScale({
      formFactor: "regular",
      fullscreen: false,
      stageBox: { width: 960, height: 390 },
      baseW: DESKTOP_BASE_W,
      baseH: DESKTOP_BASE_H,
    });
    expect(DESKTOP_BASE_H * embeddedShort).toBeLessThanOrEqual(390 - 32 + 5);

    const embeddedPhone = computeAutoScale({
      formFactor: "compact",
      fullscreen: false,
      stageBox: { width: 960, height: 480 },
      baseW: PHONE_BASE_W,
      baseH: PHONE_BASE_H,
    });
    expect(PHONE_BASE_H * embeddedPhone).toBeLessThanOrEqual(480 - 32 + 5);

    const fullscreenDesktop = computeAutoScale({
      formFactor: "regular",
      fullscreen: true,
      stageBox: { width: 1200, height: 820 },
      baseW: DESKTOP_BASE_W,
      baseH: DESKTOP_BASE_H,
    });
    expect(fullscreenDesktop).toBeGreaterThan(embeddedWide);
    expect(fullscreenDesktop).toBeLessThanOrEqual(0.88);
  });

  it("clamps pan so zoomed corners are reachable while the canvas can never be lost off-screen", () => {
    const viewport = { width: 900, height: 480 };

    // At 150% zoom (1920x1140), every edge is reachable with breathing room, but huge drags clamp cleanly.
    const clampedZoomed = clampPan({ x: 5000, y: -5000 }, 1.5, DESKTOP_BASE_W, DESKTOP_BASE_H, viewport);
    expect(clampedZoomed.x).toBeGreaterThan((1920 - 900) / 2);
    expect(clampedZoomed.x).toBeLessThan(1920 / 2 + 900 / 2);
    expect(clampedZoomed.y).toBeLessThan(-((1140 - 480) / 2));
    expect(Math.abs(clampedZoomed.y)).toBeLessThan(1140 / 2 + 480 / 2);

    // At default 55% zoom (704x418), user can still nudge smoothly without dragging canvas out of sight.
    const clampedDefault = clampPan({ x: 2000, y: 2000 }, 0.55, DESKTOP_BASE_W, DESKTOP_BASE_H, viewport);
    expect(clampedDefault.x).toBeGreaterThanOrEqual(80);
    expect(clampedDefault.x).toBeLessThan(viewport.width / 2);
    expect(clampedDefault.y).toBeGreaterThanOrEqual(80);
    expect(clampedDefault.y).toBeLessThan(viewport.height / 2);

    // Non-finite inputs recover safely to 0.
    expect(clampPan({ x: Number.NaN, y: Number.POSITIVE_INFINITY }, 1, DESKTOP_BASE_W, DESKTOP_BASE_H, viewport)).toEqual({
      x: 0,
      y: 0,
    });
  });

  it("keeps the canvas point under the pointer anchored during pointer-centered zoom", () => {
    const stageBox = { width: 960, height: 500 };
    const currentScale = 0.6;
    const nextScale = 1.2;
    const currentPan = { x: 20, y: -15 };
    const anchorDx = 180;
    const anchorDy = -90;

    const canvasPointBefore = {
      x: (anchorDx - currentPan.x) / currentScale,
      y: (anchorDy - currentPan.y) / currentScale,
    };

    const result = computeAnchoredZoom({
      currentScale,
      nextScale,
      currentPan,
      anchorDx,
      anchorDy,
      baseW: DESKTOP_BASE_W,
      baseH: DESKTOP_BASE_H,
      stageBox,
    });

    const canvasPointAfter = {
      x: (anchorDx - result.pan.x) / result.scale,
      y: (anchorDy - result.pan.y) / result.scale,
    };
    expect(result.scale).toBe(1.2);
    expect(canvasPointAfter.x).toBeCloseTo(canvasPointBefore.x, 1);
    expect(canvasPointAfter.y).toBeCloseTo(canvasPointBefore.y, 1);
  });

  it("normalizes pixel, line, and page wheel deltas smoothly", () => {
    expect(wheelDeltaToScaleFactor(-4, 0)).toBeGreaterThan(1);
    expect(wheelDeltaToScaleFactor(-100, 0)).toBeGreaterThan(wheelDeltaToScaleFactor(-4, 0));
    expect(wheelDeltaToScaleFactor(100, 0)).toBeLessThan(1);
    expect(wheelDeltaToScaleFactor(-3, 1)).toBeGreaterThan(1);
    expect(wheelDeltaToScaleFactor(1, 2)).toBeLessThan(1);
    // Huge synthetic delta is bounded cleanly.
    expect(wheelDeltaToScaleFactor(-10000, 0)).toBeCloseTo(wheelDeltaToScaleFactor(-240, 0), 6);
  });
});

describe("useStageScale hook lifecycle", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
    class FakeRO {
      private cb: ResizeObserverCallback;
      constructor(cb: ResizeObserverCallback) {
        this.cb = cb;
      }
      observe(target: Element) {
        Object.defineProperty(target, "clientWidth", { configurable: true, value: 920 });
        Object.defineProperty(target, "clientHeight", { configurable: true, value: 480 });
        this.cb([], {} as ResizeObserver);
      }
      unobserve() {}
      disconnect() {}
    }
    vi.stubGlobal("ResizeObserver", FakeRO);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  });

  it("supports 34%-200% zoom, pan, resetView, mode-switch reset, and scene re-centering", async () => {
    let latest!: ReturnType<typeof useStageScale>;
    const onInteractStart = vi.fn();

    function Harness(props: {
      formFactor: UIPlacementFormFactor;
      fullscreen: boolean;
      scene: string;
    }) {
      latest = useStageScale({
        formFactor: props.formFactor,
        fullscreen: props.fullscreen,
        inspectorOpen: true,
        scene: props.scene,
        onInteractStart,
      });
      return <div ref={latest.stageViewportRef} />;
    }

    await act(async () => {
      root.render(<Harness formFactor="regular" fullscreen={false} scene="chat" />);
    });

    const initialZoom = latest.zoomPercent;
    expect(initialZoom).toBeGreaterThanOrEqual(34);
    expect(initialZoom).toBeLessThanOrEqual(64);
    expect(latest.pan).toEqual({ x: 0, y: 0 });
    expect(latest.isViewModified).toBe(false);

    // Step zoom up to 200%
    for (let i = 0; i < 20; i++) {
      await act(async () => latest.stepZoom(1));
    }
    expect(latest.effectiveScale).toBe(MAX_SCALE);
    expect(latest.zoomPercent).toBe(200);
    expect(latest.isViewModified).toBe(true);
    expect(onInteractStart).toHaveBeenCalled();

    // Pan and verify clamping
    await act(async () => latest.setPan({ x: 200, y: -120 }));
    expect(latest.pan).toEqual({ x: 200, y: -120 });

    // Switching scene re-centers pan
    await act(async () => {
      root.render(<Harness formFactor="regular" fullscreen={false} scene="files" />);
    });
    expect(latest.pan).toEqual({ x: 0, y: 0 });

    // Small wheel/pinch deltas accumulate without getting stuck on integer rounding
    await act(async () => latest.setCustomScale(1.0));
    await act(async () => {
      latest.zoomByFactor(1.004, 0, 0);
      latest.zoomByFactor(1.004, 0, 0);
      latest.zoomByFactor(1.004, 0, 0);
    });
    expect(latest.effectiveScale).toBeGreaterThan(1.01);

    // Reset clears both customScale and pan
    await act(async () => latest.setPan({ x: 80, y: 40 }));
    await act(async () => latest.resetView());
    expect(latest.zoomPercent).toBe(initialZoom);
    expect(latest.pan).toEqual({ x: 0, y: 0 });
    expect(latest.isViewModified).toBe(false);

    // Step zoom down to 34%
    for (let i = 0; i < 10; i++) {
      await act(async () => latest.stepZoom(-1));
    }
    expect(latest.effectiveScale).toBe(MIN_SCALE);
    expect(latest.zoomPercent).toBe(34);

    // Switching fullscreen resets zoom & pan
    await act(async () => latest.setPan({ x: 50, y: 30 }));
    await act(async () => {
      root.render(<Harness formFactor="regular" fullscreen={true} scene="files" />);
    });
    expect(latest.pan).toEqual({ x: 0, y: 0 });
    expect(latest.isViewModified).toBe(false);

    // Switching formFactor resets zoom & pan
    await act(async () => {
      latest.setCustomScale(1.5);
      latest.setPan({ x: 100, y: 60 });
    });
    await act(async () => {
      root.render(<Harness formFactor="compact" fullscreen={true} scene="files" />);
    });
    expect(latest.pan).toEqual({ x: 0, y: 0 });
    expect(latest.isViewModified).toBe(false);
  });
});
