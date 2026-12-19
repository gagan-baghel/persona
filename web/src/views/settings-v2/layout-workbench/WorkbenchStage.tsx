// Proportionally scaled 1:1 preview stage container with unified pan-zoom and CanvasDragContext (#28869 Phase 12-2).
// Wraps InterfaceLayoutPreview in CanvasDragContext.Provider without modifying InterfaceLayoutPreview.tsx.
import { useCallback, useEffect, useRef, useState, type MouseEvent, type PointerEvent as ReactPointerEvent, type RefObject } from "react";
import { createPortal } from "react-dom";
import { t } from "../../../i18n";
import type { UIPlacementFormFactor } from "../../../lib/ui-placements-projection";
import { Icon } from "../../../ui/icons";
import type { PageArrangement } from "../../SidebarPageList";
import { InterfaceLayoutPreview } from "../InterfaceLayoutPreview";
import type { WorkbenchScene } from "../interface-layout-catalog";
import type { ResolvedWorkbenchRegion } from "../interface-layout-model";
import { destinationLabelFor } from "./EntryPresentationControls";
import {
  CanvasDragContext,
  useCanvasDrag,
  type CanvasComposerDropRequest,
  type ComposerDropZone,
} from "./useCanvasDrag";
import {
  clampScale,
  DRAG_THRESHOLD_PX,
  wheelDeltaToScaleFactor,
  type StagePan,
} from "./useStageScale";

interface DragSession {
  pointerId: number;
  button: number;
  startX: number;
  startY: number;
  startPanX: number;
  startPanY: number;
  active: boolean;
}

interface PinchSession {
  startDist: number;
  startMidX: number;
  startMidY: number;
  startScale: number;
  startPanX: number;
  startPanY: number;
}

function isEditableElement(node: EventTarget | null): boolean {
  if (!(node instanceof HTMLElement)) return false;
  const tag = node.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
  return node.isContentEditable;
}

function viewportCenterOf(el: HTMLDivElement | null): { x: number; y: number; hasRect: boolean } {
  if (!el) return { x: 0, y: 0, hasRect: false };
  const rect = el.getBoundingClientRect();
  if (rect.width > 0 && rect.height > 0) {
    return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2, hasRect: true };
  }
  return { x: 0, y: 0, hasRect: false };
}

export interface WorkbenchStageProps {
  stageViewportRef: RefObject<HTMLDivElement | null>;
  previewDark: boolean;
  baseW: number;
  baseH: number;
  effectiveScale: number;
  pan: StagePan;
  scaledW: number;
  scaledH: number;
  zoomPercent: number;
  assistantName: string;
  formFactor: UIPlacementFormFactor;
  scene: WorkbenchScene;
  regionsById: ReadonlyMap<string, ResolvedWorkbenchRegion>;
  navArrangement: PageArrangement;
  activeRegionId: string;
  focusedItemId: string | null;
  showHidden: boolean;
  pinnedSavedPrompts: readonly { id: string; name: string }[];
  canWritePlacements?: boolean;
  onComposerDrop?: (request: CanvasComposerDropRequest) => void;
  onComposerStepOrder?: (entryId: string, direction: -1 | 1) => void;
  onComposerSwitchSlot?: (entryId: string, destination: ComposerDropZone) => void;
  onPanChange: (pan: StagePan) => void;
  onZoomByFactor: (factor: number, anchorDx: number, anchorDy: number) => void;
  onPinchTransform: (nextScale: number, nextPan: StagePan) => void;
  onInteractStart?: () => void;
  onSelectZone: (regionId: string, anchor: HTMLElement | null) => void;
  onSelectItem: (regionId: string, itemId: string, anchor: HTMLElement | null) => void;
}

export function WorkbenchStage({
  stageViewportRef,
  previewDark,
  baseW,
  baseH,
  effectiveScale,
  pan,
  zoomPercent,
  assistantName,
  formFactor,
  scene,
  regionsById,
  navArrangement,
  activeRegionId,
  focusedItemId,
  showHidden,
  pinnedSavedPrompts,
  canWritePlacements = false,
  onComposerDrop,
  onComposerStepOrder,
  onComposerSwitchSlot,
  onPanChange,
  onZoomByFactor,
  onPinchTransform,
  onInteractStart,
  onSelectZone,
  onSelectItem,
}: WorkbenchStageProps) {
  const [isPanning, setIsPanning] = useState(false);
  const [spaceHeld, setSpaceHeld] = useState(false);

  const canvasDrag = useCanvasDrag({
    stageRef: stageViewportRef,
    enabled: Boolean(canWritePlacements && onComposerDrop),
    onDragStart: onInteractStart,
    onDrop: onComposerDrop,
    onStepOrder: onComposerStepOrder,
    onSwitchSlot: onComposerSwitchSlot,
    onMoveToDestination: onComposerSwitchSlot,
  });

  const spaceHeldRef = useRef(false);
  const pointerHoveredRef = useRef(false);
  const dragRef = useRef<DragSession | null>(null);
  const pinchRef = useRef<PinchSession | null>(null);
  const pinchResidualTouchRef = useRef(false);
  const activeTouchesRef = useRef<Map<number, { x: number; y: number }>>(new Map());
  const suppressClickRef = useRef(false);
  const suppressTimerRef = useRef<number | null>(null);
  const windowListenersAttachedRef = useRef(false);

  const latestRef = useRef({
    effectiveScale,
    pan,
    onPanChange,
    onZoomByFactor,
    onPinchTransform,
    onInteractStart,
    canvasDragEnabled: canvasDrag.enabled,
    cancelCanvasDrag: canvasDrag.cancelDrag,
  });
  latestRef.current = {
    effectiveScale,
    pan,
    onPanChange,
    onZoomByFactor,
    onPinchTransform,
    onInteractStart,
    canvasDragEnabled: canvasDrag.enabled,
    cancelCanvasDrag: canvasDrag.cancelDrag,
  };

  const clearSuppressClick = useCallback(() => {
    suppressClickRef.current = false;
    if (suppressTimerRef.current !== null) {
      window.clearTimeout(suppressTimerRef.current);
      suppressTimerRef.current = null;
    }
  }, []);

  const armSuppressClick = useCallback(() => {
    clearSuppressClick();
    suppressClickRef.current = true;
    suppressTimerRef.current = window.setTimeout(() => {
      suppressClickRef.current = false;
      suppressTimerRef.current = null;
    }, 120);
  }, [clearSuppressClick]);

  // Native non-passive wheel listener: only intercept Ctrl/Cmd + wheel (and trackpad pinch) so normal vertical
  // scrolling never hijacks outer Settings page scroll.
  useEffect(() => {
    const el = stageViewportRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      if (!(e.ctrlKey || e.metaKey)) return;
      e.preventDefault();
      latestRef.current.onInteractStart?.();
      const center = viewportCenterOf(el);
      const anchorDx = center.hasRect ? e.clientX - center.x : 0;
      const anchorDy = center.hasRect ? e.clientY - center.y : 0;
      const factor = wheelDeltaToScaleFactor(e.deltaY, e.deltaMode);
      latestRef.current.onZoomByFactor(factor, anchorDx, anchorDy);
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [stageViewportRef]);

  // Track Space key for Figma-style hand-tool pan mode without interfering with form inputs or outer buttons.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.code !== "Space") return;
      const el = stageViewportRef.current;
      if (isEditableElement(e.target) || isEditableElement(document.activeElement)) return;
      const targetEl = e.target instanceof HTMLElement ? e.target : null;
      if (
        targetEl?.closest('button, a, [role="button"], [role="menuitem"], [role="option"]') &&
        (!el || !el.contains(targetEl))
      ) {
        return;
      }
      if (
        pointerHoveredRef.current ||
        (el && document.activeElement instanceof Node && el.contains(document.activeElement)) ||
        dragRef.current !== null
      ) {
        e.preventDefault();
      }
      if (!spaceHeldRef.current) {
        spaceHeldRef.current = true;
        setSpaceHeld(true);
      }
    };
    const releaseSpace = () => {
      if (spaceHeldRef.current) {
        spaceHeldRef.current = false;
        setSpaceHeld(false);
      }
    };
    const onWindowBlur = () => {
      releaseSpace();
      activeTouchesRef.current.clear();
      pinchRef.current = null;
      pinchResidualTouchRef.current = false;
      dragRef.current = null;
      setIsPanning(false);
      detachWindowListenersRef.current();
    };
    const onKeyUp = (e: KeyboardEvent) => {
      if (e.code === "Space") releaseSpace();
    };
    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("keyup", onKeyUp);
    window.addEventListener("blur", onWindowBlur);
    return () => {
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("keyup", onKeyUp);
      window.removeEventListener("blur", onWindowBlur);
    };
  }, [stageViewportRef]);

  const detachWindowListenersRef = useRef<() => void>(() => {});

  const handleWindowPointerMove = useCallback(
    (e: PointerEvent) => {
      const el = stageViewportRef.current;

      // Track remaining active touch coordinates even after a pinch drops to 1 finger
      // so a resumed pinch has fresh coordinates until that finger lifts.
      if (e.pointerType === "touch" && activeTouchesRef.current.has(e.pointerId)) {
        activeTouchesRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
      }

      // Multi-touch pinch zoom + pan
      if (pinchRef.current && activeTouchesRef.current.has(e.pointerId)) {
        if (activeTouchesRef.current.size === 2 && pinchRef.current.startDist > 0) {
          const [p1, p2] = Array.from(activeTouchesRef.current.values());
          if (!p1 || !p2) return;
          const dist = Math.hypot(p2.x - p1.x, p2.y - p1.y);
          const midX = (p1.x + p2.x) / 2;
          const midY = (p1.y + p2.y) / 2;
          const pinch = pinchRef.current;
          const nextScale = clampScale(pinch.startScale * (dist / pinch.startDist));
          const center = viewportCenterOf(el);
          const dx0 = center.hasRect ? pinch.startMidX - center.x : 0;
          const dy0 = center.hasRect ? pinch.startMidY - center.y : 0;
          const dx1 = center.hasRect ? midX - center.x : 0;
          const dy1 = center.hasRect ? midY - center.y : 0;
          const cx = (dx0 - pinch.startPanX) / pinch.startScale;
          const cy = (dy0 - pinch.startPanY) / pinch.startScale;
          latestRef.current.onPinchTransform(nextScale, {
            x: dx1 - cx * nextScale,
            y: dy1 - cy * nextScale,
          });
        }
        return;
      }

      // Single-pointer drag-to-pan with 5px activation threshold
      const drag = dragRef.current;
      if (!drag || drag.pointerId !== e.pointerId) return;
      const dx = e.clientX - drag.startX;
      const dy = e.clientY - drag.startY;
      if (!drag.active) {
        if (Math.hypot(dx, dy) < DRAG_THRESHOLD_PX) return;
        drag.active = true;
        try {
          el?.setPointerCapture?.(e.pointerId);
        } catch {
          // Pointer capture may not be supported in synthetic or detached test environments.
        }
        setIsPanning(true);
        latestRef.current.onInteractStart?.();
        window.getSelection?.()?.removeAllRanges?.();
      }
      latestRef.current.onPanChange({
        x: drag.startPanX + dx,
        y: drag.startPanY + dy,
      });
    },
    [stageViewportRef],
  );

  const handleWindowPointerEnd = useCallback(
    (e: PointerEvent) => {
      const el = stageViewportRef.current;
      if (e.pointerType === "touch") {
        activeTouchesRef.current.delete(e.pointerId);
      }

      if (pinchRef.current) {
        if (activeTouchesRef.current.size < 2) {
          pinchRef.current = null;
          setIsPanning(false);
          armSuppressClick();
          // Keep window listeners attached while the remaining finger is still down so its
          // pointerup/pointercancel removes it from activeTouchesRef cleanly.
          if (activeTouchesRef.current.size > 0) {
            pinchResidualTouchRef.current = true;
          } else if (!dragRef.current) {
            pinchResidualTouchRef.current = false;
            detachWindowListenersRef.current();
          }
        }
        return;
      }

      const drag = dragRef.current;
      if (!drag || drag.pointerId !== e.pointerId) {
        if (!dragRef.current && !pinchRef.current && activeTouchesRef.current.size === 0) {
          if (pinchResidualTouchRef.current) {
            pinchResidualTouchRef.current = false;
            armSuppressClick();
          }
          detachWindowListenersRef.current();
        }
        return;
      }
      const wasActive = drag.active;
      try {
        if (el?.hasPointerCapture?.(e.pointerId)) {
          el.releasePointerCapture(e.pointerId);
        }
      } catch {
        // Ignore release errors when pointer capture was unavailable.
      }
      dragRef.current = null;
      setIsPanning(false);
      if (activeTouchesRef.current.size === 0) {
        detachWindowListenersRef.current();
      }
      if (wasActive) {
        armSuppressClick();
      }
    },
    [armSuppressClick, stageViewportRef],
  );

  const detachWindowListeners = useCallback(() => {
    if (!windowListenersAttachedRef.current) return;
    windowListenersAttachedRef.current = false;
    window.removeEventListener("pointermove", handleWindowPointerMove);
    window.removeEventListener("pointerup", handleWindowPointerEnd);
    window.removeEventListener("pointercancel", handleWindowPointerEnd);
  }, [handleWindowPointerEnd, handleWindowPointerMove]);

  detachWindowListenersRef.current = detachWindowListeners;

  const attachWindowListeners = useCallback(() => {
    if (windowListenersAttachedRef.current) return;
    windowListenersAttachedRef.current = true;
    window.addEventListener("pointermove", handleWindowPointerMove);
    window.addEventListener("pointerup", handleWindowPointerEnd);
    window.addEventListener("pointercancel", handleWindowPointerEnd);
  }, [handleWindowPointerEnd, handleWindowPointerMove]);

  useEffect(() => {
    return () => {
      detachWindowListeners();
      clearSuppressClick();
    };
  }, [clearSuppressClick, detachWindowListeners]);

  const handlePointerDown = useCallback(
    (e: ReactPointerEvent<HTMLDivElement>) => {
      const el = stageViewportRef.current;
      if (e.pointerType === "touch") {
        activeTouchesRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
        if (activeTouchesRef.current.size === 2) {
          latestRef.current.cancelCanvasDrag();
          dragRef.current = null;
          pinchResidualTouchRef.current = false;
          const [p1, p2] = Array.from(activeTouchesRef.current.values());
          if (p1 && p2) {
            pinchRef.current = {
              startDist: Math.hypot(p2.x - p1.x, p2.y - p1.y),
              startMidX: (p1.x + p2.x) / 2,
              startMidY: (p1.y + p2.y) / 2,
              startScale: latestRef.current.effectiveScale,
              startPanX: latestRef.current.pan.x,
              startPanY: latestRef.current.pan.y,
            };
            latestRef.current.onInteractStart?.();
            setIsPanning(true);
            attachWindowListeners();
          }
          return;
        }
        if (activeTouchesRef.current.size > 2) return;
      } else if (e.button !== 0 && e.button !== 1) {
        return;
      }

      const immediate = e.button === 1 || spaceHeldRef.current;
      // Coexist cleanly with canvas control drag: pressing a draggable control without Space/middle-click
      // yields to useCanvasDrag instead of starting a canvas pan.
      if (!immediate && latestRef.current.canvasDragEnabled) {
        const targetEl = e.target instanceof HTMLElement ? e.target : null;
        if (targetEl?.closest('[data-canvas-draggable="true"]')) {
          if (e.pointerType === "touch") attachWindowListeners();
          return;
        }
      }

      dragRef.current = {
        pointerId: e.pointerId,
        button: e.button,
        startX: e.clientX,
        startY: e.clientY,
        startPanX: latestRef.current.pan.x,
        startPanY: latestRef.current.pan.y,
        active: immediate,
      };
      if (immediate) {
        e.preventDefault();
        try {
          el?.setPointerCapture?.(e.pointerId);
        } catch {
          // Pointer capture may not be available in synthetic test environments.
        }
        setIsPanning(true);
        latestRef.current.onInteractStart?.();
      }
      attachWindowListeners();
    },
    [attachWindowListeners, stageViewportRef],
  );

  const handleClickCapture = useCallback(
    (e: MouseEvent<HTMLDivElement>) => {
      if (canvasDrag.wasRecentlyDragging()) {
        e.preventDefault();
        e.stopPropagation();
        return;
      }
      if (suppressClickRef.current) {
        e.preventDefault();
        e.stopPropagation();
        clearSuppressClick();
      }
    },
    [canvasDrag, clearSuppressClick],
  );

  const handleAuxClick = useCallback((e: MouseEvent<HTMLDivElement>) => {
    if (e.button === 1) {
      e.preventDefault();
    }
  }, []);

  const activeDrag = canvasDrag.activeDrag;
  const hoverZone = canvasDrag.hoverTarget?.zone;

  return (
    <div
      ref={stageViewportRef}
      className={previewDark ? "uil-stage-viewport dark" : "uil-stage-viewport"}
      data-theme={previewDark ? "dark" : "light"}
      data-testid="uil-canvas"
      data-zoom={String(zoomPercent)}
      data-pan-x={String(Math.round(pan.x))}
      data-pan-y={String(Math.round(pan.y))}
      data-panning={isPanning ? "true" : undefined}
      data-space-pan={spaceHeld ? "true" : undefined}
      data-canvas-dragging={activeDrag ? "true" : undefined}
      aria-label={t("settings-ui-layout.canvas_stage_aria")}
      style={{ backgroundPosition: `${Math.round(pan.x)}px ${Math.round(pan.y)}px` }}
      onPointerEnter={() => {
        pointerHoveredRef.current = true;
      }}
      onPointerLeave={() => {
        pointerHoveredRef.current = false;
      }}
      onPointerDown={handlePointerDown}
      onClickCapture={handleClickCapture}
      onAuxClick={handleAuxClick}
      onDragStart={(e) => e.preventDefault()}
    >
      <div
        className="uil-scale-box"
        data-testid="uil-scale-box"
        style={{
          width: baseW,
          height: baseH,
          transform: `translate3d(${pan.x}px, ${pan.y}px, 0) scale(${effectiveScale})`,
        }}
      >
        <div
          className="uil-scale-inner"
          style={{
            width: baseW,
            height: baseH,
          }}
        >
          <CanvasDragContext.Provider value={canvasDrag}>
            <InterfaceLayoutPreview
              assistantName={assistantName}
              formFactor={formFactor}
              scene={scene}
              regionsById={regionsById}
              navArrangement={navArrangement}
              activeRegionId={activeRegionId}
              focusedItemId={focusedItemId}
              showHidden={showHidden}
              pinnedSavedPrompts={pinnedSavedPrompts}
              onSelectZone={onSelectZone}
              onSelectItem={onSelectItem}
            />
          </CanvasDragContext.Provider>
        </div>
      </div>

      <span className="sr-only" role="status" aria-live="polite" data-testid="uil-canvas-drag-live">
        {canvasDrag.announcement}
      </span>

      {activeDrag &&
        typeof document !== "undefined" &&
        createPortal(
          <div
            className="uil-canvas-drag-ghost"
            data-testid="uil-canvas-drag-ghost"
            data-drop-zone={hoverZone}
            style={{
              left: activeDrag.pointerX + 12,
              top: activeDrag.pointerY + 12,
            }}
            aria-hidden="true"
          >
            <Icon name={activeDrag.icon} size={12} stroke={2} className="shrink-0" />
            <span className="uil-canvas-drag-ghost-label">{activeDrag.label}</span>
            {hoverZone && (
              <span className="uil-canvas-drag-ghost-dest">
                → {destinationLabelFor(hoverZone)}
              </span>
            )}
          </div>,
          document.body,
        )}
    </div>
  );
}
