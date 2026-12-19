// Viewport-safe portal anchoring hooks for the Control FloatBar and Region Quick-Edit Popover.
import { useLayoutEffect, useState, type RefObject } from "react";
import type { FloatBarState, RegionPopoverState } from "./useWorkbenchNavigation";

export interface OverlayCoords {
  left: number;
  top: number;
}

function escapeAttrValue(value: string): string {
  return value.replace(/\\/g, "\\\\").replace(/"/g, '\\"');
}

function resolveLiveFloatAnchor(
  floatBar: FloatBarState,
  workbenchRoot: HTMLElement | null | undefined,
): HTMLElement | null {
  if (floatBar.anchor.isConnected) return floatBar.anchor;
  if (!workbenchRoot) return null;
  const byItem = workbenchRoot.querySelector<HTMLElement>(
    `[data-ui-placement="${escapeAttrValue(floatBar.itemId)}"]`,
  );
  if (byItem?.isConnected) return byItem;
  const byRegion = workbenchRoot.querySelector<HTMLElement>(
    `[data-uil-slot="${escapeAttrValue(floatBar.regionId)}"]`,
  );
  return byRegion?.isConnected ? byRegion : null;
}

export function useFloatBarPosition({
  floatBar,
  floatBarRef,
  workbenchRef,
  reanchorKey,
  onDismiss,
  effectiveScale,
  fullscreen,
  inspectorOpen,
}: {
  floatBar: FloatBarState | null;
  floatBarRef: RefObject<HTMLDivElement | null>;
  workbenchRef?: RefObject<HTMLDivElement | null>;
  reanchorKey?: string;
  onDismiss: () => void;
  effectiveScale: number;
  fullscreen: boolean;
  inspectorOpen: boolean;
}): OverlayCoords | null {
  const [coords, setCoords] = useState<OverlayCoords | null>(null);

  useLayoutEffect(() => {
    if (!floatBar) {
      setCoords(null);
      return;
    }
    const compute = () => {
      const anchor = resolveLiveFloatAnchor(floatBar, workbenchRef?.current);
      if (!anchor) {
        onDismiss();
        return;
      }
      const rect = anchor.getBoundingClientRect();
      const vw = typeof window !== "undefined" ? window.innerWidth : 1280;
      const vh = typeof window !== "undefined" ? window.innerHeight : 800;
      const barBox = floatBarRef.current?.getBoundingClientRect();
      const barW = Math.round(barBox?.width || 240);
      const barH = Math.round(barBox?.height || 36);
      const margin = 12;
      const gap = 8;

      const centeredLeft = Math.round(rect.left + rect.width / 2 - barW / 2);
      const left = Math.max(margin, Math.min(centeredLeft, vw - barW - margin));
      const belowTop = Math.round(rect.bottom + gap);
      const fitsBelow = belowTop + barH <= vh - margin;
      const aboveTop = Math.round(rect.top - barH - gap);
      const top = fitsBelow
        ? Math.max(margin, belowTop)
        : aboveTop >= margin
          ? aboveTop
          : Math.max(margin, Math.min(belowTop, vh - barH - margin));

      setCoords((prev) => (prev && prev.left === left && prev.top === top ? prev : { left, top }));
    };

    compute();
    window.addEventListener("resize", compute);
    window.addEventListener("scroll", compute, { capture: true, passive: true });
    let ro: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined" && floatBarRef.current) {
      ro = new ResizeObserver(compute);
      ro.observe(floatBarRef.current);
    }
    return () => {
      window.removeEventListener("resize", compute);
      window.removeEventListener("scroll", compute, true);
      ro?.disconnect();
    };
  }, [floatBar, floatBarRef, workbenchRef, reanchorKey, onDismiss, effectiveScale, fullscreen, inspectorOpen]);

  return coords;
}

export function useRegionPopoverPosition({
  regionPopover,
  regionPopoverRef,
  onDismiss,
  effectiveScale,
  fullscreen,
  inspectorOpen,
}: {
  regionPopover: RegionPopoverState | null;
  regionPopoverRef: RefObject<HTMLDivElement | null>;
  onDismiss: () => void;
  effectiveScale: number;
  fullscreen: boolean;
  inspectorOpen: boolean;
}): OverlayCoords | null {
  const [coords, setCoords] = useState<OverlayCoords | null>(null);

  useLayoutEffect(() => {
    if (!regionPopover) {
      setCoords(null);
      return;
    }
    const compute = () => {
      const { anchor } = regionPopover;
      if (!anchor.isConnected) {
        onDismiss();
        return;
      }
      const rect = anchor.getBoundingClientRect();
      const vw = typeof window !== "undefined" ? window.innerWidth : 1280;
      const vh = typeof window !== "undefined" ? window.innerHeight : 800;
      const popBox = regionPopoverRef.current?.getBoundingClientRect();
      const popW = Math.round(popBox?.width || 336);
      const popH = Math.round(popBox?.height || 260);
      const margin = 12;
      const gap = 10;

      const spaceRight = vw - rect.right - gap - margin;
      const spaceLeft = rect.left - gap - margin;
      const spaceBelow = vh - rect.bottom - gap - margin;
      const spaceAbove = rect.top - gap - margin;

      const clampX = (x: number) => Math.max(margin, Math.min(Math.round(x), vw - popW - margin));
      const clampY = (y: number) => Math.max(margin, Math.min(Math.round(y), vh - popH - margin));

      let left: number;
      let top: number;

      const preferSide = rect.height > rect.width * 1.15;
      if (preferSide && spaceRight >= popW) {
        left = clampX(rect.right + gap);
        top = clampY(rect.top);
      } else if (preferSide && spaceLeft >= popW) {
        left = clampX(rect.left - popW - gap);
        top = clampY(rect.top);
      } else if (spaceBelow >= popH) {
        left = clampX(rect.left + rect.width / 2 - popW / 2);
        top = clampY(rect.bottom + gap);
      } else if (spaceAbove >= popH) {
        left = clampX(rect.left + rect.width / 2 - popW / 2);
        top = clampY(rect.top - popH - gap);
      } else if (spaceRight >= popW) {
        left = clampX(rect.right + gap);
        top = clampY(rect.top);
      } else if (spaceLeft >= popW) {
        left = clampX(rect.left - popW - gap);
        top = clampY(rect.top);
      } else {
        left = clampX(rect.left + rect.width / 2 - popW / 2);
        top = spaceBelow >= spaceAbove ? clampY(rect.bottom + gap) : clampY(rect.top - popH - gap);
      }

      setCoords((prev) => (prev && prev.left === left && prev.top === top ? prev : { left, top }));
    };

    compute();
    window.addEventListener("resize", compute);
    window.addEventListener("scroll", compute, { capture: true, passive: true });
    let ro: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined" && regionPopoverRef.current) {
      ro = new ResizeObserver(compute);
      ro.observe(regionPopoverRef.current);
    }
    return () => {
      window.removeEventListener("resize", compute);
      window.removeEventListener("scroll", compute, true);
      ro?.disconnect();
    };
  }, [regionPopover, regionPopoverRef, onDismiss, effectiveScale, fullscreen, inspectorOpen]);

  return coords;
}
