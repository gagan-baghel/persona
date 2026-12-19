// Shared coordination for "Locate current conversation in sidebar" across both classic Sidebar and SidebarDerived.
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../i18n";
import { clearSidebarLocate, getPendingSidebarLocate, onSidebarLocate, type SidebarLocateRequest } from "./sidebar-api";
import { toast } from "../ui/atoms";

export type LocateAvailability = "pending" | "present" | "hidden-by-filter";

export interface SidebarLocateContextValue {
  /** Active explicit locate request being tracked by this sidebar instance (null when idle). */
  request: SidebarLocateRequest | null;
  /** Reports whether `requestId` is present in the active list, still loading, or excluded by active sidebar filters. */
  report: (requestId: number, status: LocateAvailability) => void;
}

const NOOP_LOCATE: SidebarLocateContextValue = {
  request: null,
  report: () => {},
};

export const SidebarLocateContext = createContext<SidebarLocateContextValue>(NOOP_LOCATE);

export function useSidebarLocateContext(): SidebarLocateContextValue {
  return useContext(SidebarLocateContext);
}

/** Whether `el` currently sits inside a collapsed / 0px clipped container between itself and `scroller`. */
function isClippedCollapsed(el: HTMLElement, scroller: HTMLElement): boolean {
  for (let p = el.parentElement; p && p !== scroller; p = p.parentElement) {
    if (p.hasAttribute("inert")) return true;
    const style = getComputedStyle(p);
    if (style.overflowY === "hidden" || style.overflowY === "clip") {
      if (p.getBoundingClientRect().height < 1) return true;
    }
  }
  return false;
}

/** Brings `el` into view inside its nearest scrolling ancestor when it is not fully visible, avoiding sticky
 *  headers (`[data-sidebar-sticky]` and `[data-sidebar-group-heading]`).
 *  Returns `"visible"` when no scroll was needed, `"scrolled"` when scrolled, `"clipped"` when still inside a
 *  0px opening Collapse (caller should retry after layout/transition), or `"none"` when no scrolling ancestor exists. */
export function revealSidebarRow(el: HTMLElement): "visible" | "scrolled" | "clipped" | "none" {
  for (let p = el.parentElement; p; p = p.parentElement) {
    const o = getComputedStyle(p).overflowY;
    if (o !== "auto" && o !== "scroll") continue;
    if (isClippedCollapsed(el, p)) return "clipped";
    const r = el.getBoundingClientRect();
    const b = p.getBoundingClientRect();
    if (b.height <= 0) return "none";
    // A row under the pinned Persona row (#5581) or a sticky group heading is obscured, not fully visible.
    const pinned = p.querySelector<HTMLElement>(":scope > [data-sidebar-sticky]");
    let top = pinned && !pinned.contains(el) ? pinned.getBoundingClientRect().bottom : b.top;
    for (let group = el.closest("[data-sidebar-group]"); group; group = group.parentElement?.closest("[data-sidebar-group]") ?? null) {
      const heading = group.querySelector<HTMLElement>(":scope > [data-sidebar-group-heading]");
      if (heading && !heading.contains(el)) top = Math.max(top, heading.getBoundingClientRect().bottom);
    }
    // Keep top bounded inside the scroller so degenerate geometry never inverts the visible band.
    top = Math.min(Math.max(top, b.top), b.bottom);
    if (r.top >= top && r.bottom <= b.bottom) return "visible";
    const visibleHeight = Math.max(0, b.bottom - top);
    const visibleCenter = top + visibleHeight / 2;
    let delta = r.top + r.height / 2 - visibleCenter;
    // If centering would tuck the top edge under a sticky heading (e.g. very short viewport), align its top below `top`.
    if (r.top - delta < top) delta = r.top - top;
    p.scrollTop += delta;
    return "scrolled";
  }
  return "none";
}

/** Coordinates explicit "Locate current conversation in sidebar" requests for one mounted sidebar surface.
 *  - Only consumes requests while `active` is true (so hidden drawers / inactive peeks never steal a request).
 *  - Cancels pending locate work immediately if the user switches to a different conversation (`activeKey` changes).
 *  - Deduplicates rapid repeat clicks for the same request id and avoids duplicate filter-hidden toasts. */
export function useSidebarLocate({
  active,
  activeKey,
  routeIdentity,
  onStart,
  onCancel,
}: {
  active: boolean;
  activeKey: string;
  /** Optional route identifier (e.g. `href(route)`) so switching between two drill-down chats also cancels pending scroll. */
  routeIdentity?: string;
  onStart?: (req: SidebarLocateRequest) => void;
  onCancel?: () => void;
}) {
  const [request, setRequest] = useState<SidebarLocateRequest | null>(null);
  const [locateGen, setLocateGen] = useState(0);
  const activeRequestId = useRef<number | null>(null);
  const activeRequestKey = useRef<string | null>(null);
  const lastHandledId = useRef<number>(0);
  const toastedId = useRef<number>(0);
  const prevActiveKey = useRef(activeKey);
  const prevRouteId = useRef(routeIdentity);
  const onStartRef = useRef(onStart);
  onStartRef.current = onStart;
  const onCancelRef = useRef(onCancel);
  onCancelRef.current = onCancel;

  const cancel = useCallback((id?: number) => {
    const cur = activeRequestId.current;
    if (id !== undefined && cur !== id) return;
    if (cur !== null) clearSidebarLocate(cur);
    activeRequestId.current = null;
    activeRequestKey.current = null;
    setRequest(null);
    onCancelRef.current?.();
  }, []);

  const accept = useCallback((req: SidebarLocateRequest) => {
    if (!active) return;
    // Rapid re-click collapsing onto the same in-flight request: keep single active locate without restarting.
    if (activeRequestId.current === req.id) return;
    if (lastHandledId.current === req.id) return;
    lastHandledId.current = req.id;
    activeRequestId.current = req.id;
    activeRequestKey.current = req.key;
    setRequest(req);
    setLocateGen((n) => n + 1);
    onStartRef.current?.(req);
  }, [active]);

  // Pick up any request triggered while the sidebar was collapsed to the rail or closed in a drawer.
  useEffect(() => {
    if (!active) return;
    const pending = getPendingSidebarLocate();
    if (pending) accept(pending);
    return onSidebarLocate(accept);
  }, [active, accept]);

  // If the user switches from conversation A to B while A's locate is unfolding, cancel A immediately.
  useEffect(() => {
    const keyChanged = prevActiveKey.current !== activeKey;
    const routeChanged = routeIdentity !== undefined && prevRouteId.current !== routeIdentity;
    prevActiveKey.current = activeKey;
    prevRouteId.current = routeIdentity;
    if (!keyChanged && !routeChanged) return;
    if (activeRequestId.current !== null && (routeChanged || activeRequestKey.current !== activeKey)) {
      cancel();
    }
  }, [activeKey, routeIdentity, cancel]);

  // Clear pending state on unmount so a torn-down instance never leaves a stale request stuck.
  useEffect(() => () => {
    if (activeRequestId.current !== null) {
      activeRequestId.current = null;
      activeRequestKey.current = null;
    }
  }, []);

  const report = useCallback((requestId: number, status: LocateAvailability) => {
    if (activeRequestId.current !== requestId) return;
    if (status === "hidden-by-filter") {
      if (toastedId.current !== requestId) {
        toastedId.current = requestId;
        toast(t("sidebar.locate_hidden_by_filter"), "info");
      }
      cancel(requestId);
    }
  }, [cancel]);

  const markRevealed = useCallback((requestId: number) => {
    if (activeRequestId.current !== requestId) return;
    clearSidebarLocate(requestId);
    activeRequestId.current = null;
    activeRequestKey.current = null;
    setRequest(null);
  }, []);

  const contextValue = useMemo<SidebarLocateContextValue>(() => ({ request, report }), [request, report]);

  return {
    request,
    locateGen,
    contextValue,
    markRevealed,
    cancel,
  };
}
