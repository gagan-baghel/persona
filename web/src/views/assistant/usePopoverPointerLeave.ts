// Pointer-leave auto-close for floating popovers opened beside sidebar rows (SidebarDerived):
// responds only to mouse pointers, bridges the gap between trigger row and panel with a short debounce,
// stays open while the user has an active search query or IME composition, and cleans up timers/listeners on unmount.
import { useCallback, useEffect, useLayoutEffect, useRef, type RefObject } from "react";

/** Delay before auto-closing a popover after the mouse pointer leaves both anchor and panel. */
export const POPOVER_POINTER_LEAVE_MS = 200;

export interface PopoverPointerLeaveOptions {
  enabled: boolean;
  open: boolean;
  anchor: HTMLElement | null;
  panelRef: RefObject<HTMLElement | null>;
  panelReady: boolean;
  keepOpen: boolean;
  onClose: () => void;
  openedByKeyboard?: boolean;
  initialPointerOutside?: boolean;
  delayMs?: number;
}

export function usePopoverPointerLeave({
  enabled,
  open,
  anchor,
  panelRef,
  panelReady,
  keepOpen,
  onClose,
  openedByKeyboard = false,
  initialPointerOutside = false,
  delayMs = POPOVER_POINTER_LEAVE_MS,
}: PopoverPointerLeaveOptions) {
  const timer = useRef<number>(0);
  const keepOpenRef = useRef(keepOpen);
  const onCloseRef = useRef(onClose);
  const pointerSeenInside = useRef(false);

  keepOpenRef.current = keepOpen;
  onCloseRef.current = onClose;

  const clearTimer = useCallback(() => {
    if (timer.current) {
      window.clearTimeout(timer.current);
      timer.current = 0;
    }
  }, []);

  useEffect(() => {
    if (keepOpen) clearTimer();
  }, [keepOpen, clearTimer]);

  // Reset inside-tracking only when the popover closes or moves to a different trigger anchor.
  useLayoutEffect(() => {
    pointerSeenInside.current = false;
  }, [open, anchor]);

  useLayoutEffect(() => {
    if (!enabled || !open || !anchor) {
      clearTimer();
      return;
    }

    const panel = panelReady ? panelRef.current : null;

    const isInside = (target: EventTarget | null): boolean =>
      target instanceof Node && Boolean(anchor.contains(target) || panel?.contains(target));

    const scheduleClose = () => {
      if (keepOpenRef.current || timer.current) return;
      timer.current = window.setTimeout(() => {
        timer.current = 0;
        if (!keepOpenRef.current) onCloseRef.current();
      }, delayMs);
    };

    const onEnter = (e: PointerEvent) => {
      if (e.pointerType !== "mouse") return;
      pointerSeenInside.current = true;
      clearTimer();
    };

    const onLeave = (e: PointerEvent) => {
      if (e.pointerType !== "mouse") return;
      if (isInside(e.relatedTarget)) return;
      scheduleClose();
    };

    const onDocPointerMove = (e: PointerEvent) => {
      if (e.pointerType !== "mouse") return;
      if (e.target instanceof Node && !e.target.isConnected) return;
      if (isInside(e.target)) {
        pointerSeenInside.current = true;
        clearTimer();
        return;
      }
      // Keyboard / non-mouse openings must not close from a resting or drifting outside cursor
      // unless the mouse has actually entered the anchor or panel first.
      if (openedByKeyboard && !pointerSeenInside.current) return;
      scheduleClose();
    };

    anchor.addEventListener("pointerenter", onEnter);
    anchor.addEventListener("pointerleave", onLeave);
    panel?.addEventListener("pointerenter", onEnter);
    panel?.addEventListener("pointerleave", onLeave);
    document.addEventListener("pointermove", onDocPointerMove, true);

    if (initialPointerOutside && !openedByKeyboard && !pointerSeenInside.current) {
      scheduleClose();
    }

    return () => {
      clearTimer();
      anchor.removeEventListener("pointerenter", onEnter);
      anchor.removeEventListener("pointerleave", onLeave);
      panel?.removeEventListener("pointerenter", onEnter);
      panel?.removeEventListener("pointerleave", onLeave);
      document.removeEventListener("pointermove", onDocPointerMove, true);
    };
  }, [enabled, open, anchor, panelRef, panelReady, openedByKeyboard, initialPointerOutside, delayMs, clearTimer]);
}
