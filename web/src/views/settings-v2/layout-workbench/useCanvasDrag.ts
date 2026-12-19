// Unified canvas cross-slot drag & drop engine + DragSubject model (#28869 Phase 12-2).
// Injected via CanvasDragContext in WorkbenchStage.tsx (zero modifications to InterfaceLayoutPreview.tsx).
// Supports mouse, touch, and keyboard/button alternatives with local-only feedback during drag and one atomic PATCH on drop.
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
  type RefObject,
} from "react";
import { t } from "../../../i18n";
import type { PublicPlacements } from "../../../lib/ui-placements-client";
import { placementOrderEdits, type UIPlacementEdit } from "../../../lib/ui-placements-edits";
import {
  uIPlacementID,
  uIPlacementRegionID,
  uIPlacementSlotID,
  type UIPlacementID,
  type UIPlacementScope,
} from "../../../lib/ui-placements-wire";
import type { IconName } from "../../../ui/icons";
import { COMPOSER_ACTIONS_REGION } from "../../chat/composer-actions-placements";
import { COMPOSER_STATUS_BAR_REGION } from "../../chat/composer-status-bar-placements";
import {
  buildEntryDestinationOps,
  type ComposerDestination,
  type ResolvedWorkbenchItem,
  type ResolvedWorkbenchRegion,
} from "../interface-layout-model";
import { reorderableOrderOf } from "./projection";

export const CANVAS_DRAG_THRESHOLD_PX = 6;
export const PLUS_HOVER_DWELL_MS = 300;
const DROP_ZONE_PAD_PX = 8;
const DRAG_SUBJECT_MIME = "application/x-persona-drag-subject";

/** Unified discriminated drag payload validated at every drop boundary (design §6.4B). */
export type DragSubject =
  | {
      kind: "placement";
      owner: string;
      regionId: string;
      entryId: string;
    }
  | {
      kind: "sidebar-page";
      pageId: string;
    }
  | {
      kind: "overview-entry";
      entryId: string;
    };

export type ComposerDropZone = ComposerDestination;

export interface CanvasComposerDropRequest {
  subject: DragSubject;
  destination: ComposerDropZone;
  anchorItemId?: string;
  position?: "before" | "after";
}

export interface CanvasDragHoverTarget {
  zone: ComposerDropZone;
  anchorItemId?: string;
  position?: "before" | "after";
}

export interface ActiveCanvasDrag {
  subject: Extract<DragSubject, { kind: "placement" }>;
  label: string;
  icon: IconName;
  sourceZone: ComposerDropZone;
  legalZones: ReadonlySet<ComposerDropZone>;
  pointerX: number;
  pointerY: number;
  pointerType: string;
}

export function isPlacementDragSubject(
  subject: DragSubject | null | undefined,
): subject is Extract<DragSubject, { kind: "placement" }> {
  return Boolean(subject && subject.kind === "placement" && subject.regionId && subject.entryId);
}

export function isSidebarPageDragSubject(
  subject: DragSubject | null | undefined,
): subject is Extract<DragSubject, { kind: "sidebar-page" }> {
  return Boolean(subject && subject.kind === "sidebar-page" && subject.pageId);
}

export function isOverviewEntryDragSubject(
  subject: DragSubject | null | undefined,
): subject is Extract<DragSubject, { kind: "overview-entry" }> {
  return Boolean(subject && subject.kind === "overview-entry" && subject.entryId);
}

export function serializeDragSubject(subject: DragSubject): string {
  return JSON.stringify(subject);
}

export function parseDragSubject(raw: string | null | undefined): DragSubject | null {
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== "object") return null;
    if (
      parsed.kind === "placement" &&
      typeof parsed.owner === "string" &&
      typeof parsed.regionId === "string" &&
      typeof parsed.entryId === "string" &&
      parsed.regionId &&
      parsed.entryId
    ) {
      return { kind: "placement", owner: parsed.owner, regionId: parsed.regionId, entryId: parsed.entryId };
    }
    if (parsed.kind === "sidebar-page" && typeof parsed.pageId === "string" && parsed.pageId) {
      return { kind: "sidebar-page", pageId: parsed.pageId };
    }
    if (parsed.kind === "overview-entry" && typeof parsed.entryId === "string" && parsed.entryId) {
      return { kind: "overview-entry", entryId: parsed.entryId };
    }
  } catch {
    return null;
  }
  return null;
}

export function writeDragSubjectToTransfer(transfer: DataTransfer, subject: DragSubject): void {
  const encoded = serializeDragSubject(subject);
  try {
    transfer.setData(DRAG_SUBJECT_MIME, encoded);
  } catch {
    // Fallback to text/plain in environments with restricted DataTransfer types.
  }
  transfer.setData(
    "text/plain",
    subject.kind === "placement"
      ? subject.entryId
      : subject.kind === "sidebar-page"
        ? subject.pageId
        : subject.entryId,
  );
}

export function readDragSubjectFromTransfer(transfer: DataTransfer): DragSubject | null {
  try {
    const structured = parseDragSubject(transfer.getData(DRAG_SUBJECT_MIME));
    if (structured) return structured;
  } catch {
    // Ignore unsupported MIME lookups.
  }
  return null;
}

/**
 * Compute the set of legal drop zones for a Composer item strictly from its server-declared
 * `entryChoices.slots` and `entryChoices.visibilities` (or native single-slot fallback when no choices exist).
 */
export function legalComposerDropTargets(
  entry: ResolvedWorkbenchItem | undefined,
  regionId: string = COMPOSER_ACTIONS_REGION,
): ReadonlySet<ComposerDropZone> {
  const legal = new Set<ComposerDropZone>();
  if (!entry) return legal;
  if (
    entry.source === "protected" ||
    entry.source === "bundled" ||
    entry.item.visibilityLocked ||
    entry.item.id === "core/composer.open-attachments"
  ) {
    return legal;
  }
  const choices = entry.entryChoices;
  if (choices) {
    const allowVis = (vis: "pinned" | "more" | "hidden") =>
      !choices.visibilities || choices.visibilities.includes(vis);
    if (allowVis("pinned")) {
      if (choices.slots?.includes(uIPlacementSlotID("in-composer"))) legal.add("in-composer");
      if (choices.slots?.includes(uIPlacementSlotID("bottom-bar"))) legal.add("bottom-bar");
    }
    if (allowVis("more")) legal.add("more");
    if (allowVis("hidden")) legal.add("hidden");
    return legal;
  }
  if (regionId === COMPOSER_STATUS_BAR_REGION) {
    legal.add("bottom-bar");
    legal.add("hidden");
    return legal;
  }
  // Standard composer action without cross-slot choices: can reorder in its native slot or move to + / hidden.
  legal.add(entry.slot === "bottom-bar" ? "bottom-bar" : "in-composer");
  legal.add("more");
  legal.add("hidden");
  return legal;
}

function reorderedWithAnchor(
  currentOrder: readonly UIPlacementID[],
  fromId: UIPlacementID,
  anchorId: UIPlacementID,
  position: "before" | "after",
): UIPlacementID[] {
  if (fromId === anchorId) return [];
  const fromIdx = currentOrder.indexOf(fromId);
  const anchorIdx = currentOrder.indexOf(anchorId);
  if (fromIdx < 0 || anchorIdx < 0) return [];
  const desired = currentOrder.filter((id) => id !== fromId);
  const insertAt = desired.indexOf(anchorId) + (position === "after" ? 1 : 0);
  desired.splice(insertAt, 0, fromId);
  return desired.every((id, idx) => id === currentOrder[idx]) ? [] : desired;
}

/**
 * Pure atomic PATCH builder for a Composer canvas drag-and-drop operation.
 * Produces at most ONE `adopt_recommendation` (for moved item + anchor only if adoptable),
 * followed by minimal `set_visibility`, `set_slot`, and `move_before` ops.
 * Returns `[]` on invalid subject, illegal destination, or true no-op.
 */
export function buildCanvasComposerDropOps(
  snapshot: PublicPlacements | undefined,
  region: ResolvedWorkbenchRegion | undefined,
  scope: UIPlacementScope,
  request: CanvasComposerDropRequest,
): UIPlacementEdit[] {
  if (!snapshot || !region) return [];
  const subject = request.subject;
  if (!isPlacementDragSubject(subject)) return [];
  if (subject.regionId !== region.region.id) return [];

  const entry = region.items.find((item) => item.item.id === subject.entryId);
  if (!entry) return [];

  const legal = legalComposerDropTargets(entry, region.region.id);
  if (!legal.has(request.destination)) return [];

  const regionId = uIPlacementRegionID(region.region.id);
  const fromPid = uIPlacementID(entry.item.id);

  // Moving to `+` menu (`more`) or explicit Hide (`hidden`) preserves existing `slot` untouched.
  if (request.destination === "more" || request.destination === "hidden") {
    if (entry.entryChoices) {
      return buildEntryDestinationOps(snapshot, regionId, entry, request.destination, scope);
    }
    if (entry.source === "live" && entry.visibility === request.destination) return [];
    const ops: UIPlacementEdit[] = [];
    if (entry.source === "adoptable") {
      ops.push({
        op: "adopt_recommendation",
        revision: snapshot.layout.revision,
        recommendation_digest: snapshot.recommendation.digest,
        confirmed: [{ target: { region_id: regionId, id: fromPid }, leaf: "binding" }],
      });
    }
    ops.push({ op: "set_visibility", target: { region_id: regionId, id: fromPid }, visibility: request.destination });
    return ops;
  }

  // Destination is `in-composer` or `bottom-bar`.
  const adoptIds = new Set<UIPlacementID>();
  const nonAdoptOps: UIPlacementEdit[] = [];

  if (entry.entryChoices) {
    const destOps = buildEntryDestinationOps(snapshot, regionId, entry, request.destination, scope);
    for (const op of destOps) {
      if (op.op === "adopt_recommendation") {
        for (const c of op.confirmed) {
          if (c.target.id) adoptIds.add(c.target.id);
        }
      } else {
        nonAdoptOps.push(op);
      }
    }
  } else {
    if (entry.source === "adoptable") adoptIds.add(fromPid);
    if (entry.visibility !== "pinned") {
      nonAdoptOps.push({ op: "set_visibility", target: { region_id: regionId, id: fromPid }, visibility: "pinned" });
    }
  }

  // Optional intra-slot reorder or positioned cross-slot insertion.
  if (request.anchorItemId && request.anchorItemId !== entry.item.id) {
    const anchorPid = uIPlacementID(request.anchorItemId);
    const { order, adoptable } = reorderableOrderOf(region);
    const pending = new Set<UIPlacementID>(adoptable);
    const participants = order.filter((id) => !pending.has(id) || id === fromPid || id === anchorPid);
    const pos = request.position ?? "before";
    const desired = reorderedWithAnchor(participants, fromPid, anchorPid, pos);
    if (desired.length > 0) {
      if (pending.has(fromPid)) adoptIds.add(fromPid);
      if (pending.has(anchorPid)) adoptIds.add(anchorPid);
      const nextIdx = desired.indexOf(fromPid) + 1;
      const beforePid = desired[nextIdx];
      if (beforePid) {
        nonAdoptOps.push({ op: "move_before", target: { region_id: regionId, id: fromPid }, before_id: beforePid });
      } else {
        const liveOrder = participants.filter((id) => !pending.has(id));
        nonAdoptOps.push(...placementOrderEdits(regionId, liveOrder, desired));
      }
    }
  }

  if (!nonAdoptOps.length) return [];

  const ops: UIPlacementEdit[] = [];
  if (adoptIds.size > 0) {
    ops.push({
      op: "adopt_recommendation",
      revision: snapshot.layout.revision,
      recommendation_digest: snapshot.recommendation.digest,
      confirmed: [...adoptIds].map((id) => ({ target: { region_id: regionId, id }, leaf: "binding" as const })),
    });
  }
  ops.push(...nonAdoptOps);
  return ops;
}

export interface CanvasDragContextValue {
  enabled: boolean;
  activeDrag: ActiveCanvasDrag | null;
  hoverTarget: CanvasDragHoverTarget | null;
  plusMenuExpanded: boolean;
  announcement: string;
  canDragEntry: (entry: ResolvedWorkbenchItem | undefined, regionId?: string) => boolean;
  legalZonesForEntry: (entry: ResolvedWorkbenchItem | undefined, regionId?: string) => ReadonlySet<ComposerDropZone>;
  startPointerDrag: (
    e: ReactPointerEvent<HTMLElement>,
    subject: Extract<DragSubject, { kind: "placement" }>,
    meta: {
      entry: ResolvedWorkbenchItem;
      label: string;
      icon: IconName;
      sourceZone: ComposerDropZone;
    },
  ) => void;
  wasRecentlyDragging: () => boolean;
  cancelDrag: () => void;
  stepOrder: (entryId: string, direction: -1 | 1) => void;
  switchSlot: (entryId: string, slot: "in-composer" | "bottom-bar") => void;
  moveToDestination: (entryId: string, dest: ComposerDropZone) => void;
}

const NOOP_CANVAS_DRAG: CanvasDragContextValue = {
  enabled: false,
  activeDrag: null,
  hoverTarget: null,
  plusMenuExpanded: false,
  announcement: "",
  canDragEntry: () => false,
  legalZonesForEntry: () => new Set(),
  startPointerDrag: () => {},
  wasRecentlyDragging: () => false,
  cancelDrag: () => {},
  stepOrder: () => {},
  switchSlot: () => {},
  moveToDestination: () => {},
};

export const CanvasDragContext = createContext<CanvasDragContextValue>(NOOP_CANVAS_DRAG);

export function useCanvasDragContext(): CanvasDragContextValue {
  return useContext(CanvasDragContext);
}

interface PendingDragSession {
  pointerId: number;
  pointerType: string;
  startX: number;
  startY: number;
  started: boolean;
  subject: Extract<DragSubject, { kind: "placement" }>;
  label: string;
  icon: IconName;
  sourceZone: ComposerDropZone;
  legalZones: ReadonlySet<ComposerDropZone>;
}

function pointInRect(x: number, y: number, rect: DOMRect, pad = 0): boolean {
  return (
    rect.width > 0 &&
    rect.height > 0 &&
    x >= rect.left - pad &&
    x <= rect.right + pad &&
    y >= rect.top - pad &&
    y <= rect.bottom + pad
  );
}

function resolveHoverTarget(
  stageEl: HTMLElement | null,
  clientX: number,
  clientY: number,
  draggedEntryId: string,
  legalZones: ReadonlySet<ComposerDropZone>,
): CanvasDragHoverTarget | null {
  if (!stageEl) return null;

  // 1. Check exact sibling items inside legal dock slots (`in-composer` / `bottom-bar`) for before/after insertion.
  const itemEls = stageEl.querySelectorAll<HTMLElement>("[data-composer-drop-item]");
  for (const el of itemEls) {
    const itemId = el.getAttribute("data-composer-drop-item");
    const zone = el.getAttribute("data-composer-drop-parent") as ComposerDropZone | null;
    if (!itemId || itemId === draggedEntryId || !zone || !legalZones.has(zone)) continue;
    const rect = el.getBoundingClientRect();
    if (pointInRect(clientX, clientY, rect, 4)) {
      const position: "before" | "after" = clientX < rect.left + rect.width / 2 ? "before" : "after";
      return { zone, anchorItemId: itemId, position };
    }
  }

  // 2. Check priority drop zones: `+` overflow (`more`), explicit Hide (`hidden`), then dock slots.
  const zonePriority: readonly ComposerDropZone[] = ["more", "hidden", "in-composer", "bottom-bar"];
  for (const zone of zonePriority) {
    if (!legalZones.has(zone)) continue;
    const zoneEls = stageEl.querySelectorAll<HTMLElement>(`[data-composer-drop-zone="${zone}"]`);
    for (const el of zoneEls) {
      const rect = el.getBoundingClientRect();
      if (pointInRect(clientX, clientY, rect, DROP_ZONE_PAD_PX)) {
        return { zone };
      }
    }
  }

  return null;
}

export interface UseCanvasDragOptions {
  stageRef: RefObject<HTMLDivElement | null>;
  enabled: boolean;
  onDragStart?: () => void;
  onDrop?: (request: CanvasComposerDropRequest) => void;
  onStepOrder?: (entryId: string, direction: -1 | 1) => void;
  onSwitchSlot?: (entryId: string, slot: "in-composer" | "bottom-bar") => void;
  onMoveToDestination?: (entryId: string, dest: ComposerDropZone) => void;
}

export function useCanvasDrag({
  stageRef,
  enabled,
  onDragStart,
  onDrop,
  onStepOrder,
  onSwitchSlot,
  onMoveToDestination,
}: UseCanvasDragOptions): CanvasDragContextValue {
  const [activeDrag, setActiveDrag] = useState<ActiveCanvasDrag | null>(null);
  const [hoverTarget, setHoverTarget] = useState<CanvasDragHoverTarget | null>(null);
  const [plusMenuExpanded, setPlusMenuExpanded] = useState(false);
  const [announcement, setAnnouncement] = useState("");

  const sessionRef = useRef<PendingDragSession | null>(null);
  const hoverTargetRef = useRef<CanvasDragHoverTarget | null>(null);
  const plusDwellTimerRef = useRef<number | null>(null);
  const recentDragUntilRef = useRef(0);
  const listenersAttachedRef = useRef(false);

  const latestRef = useRef({ onDragStart, onDrop, onStepOrder, onSwitchSlot, onMoveToDestination });
  latestRef.current = { onDragStart, onDrop, onStepOrder, onSwitchSlot, onMoveToDestination };

  const clearPlusDwell = useCallback(() => {
    if (plusDwellTimerRef.current !== null) {
      window.clearTimeout(plusDwellTimerRef.current);
      plusDwellTimerRef.current = null;
    }
  }, []);

  const detachRef = useRef<() => void>(() => {});

  const endSession = useCallback(
    (reason: "drop" | "cancel", announceText?: string) => {
      const session = sessionRef.current;
      clearPlusDwell();
      detachRef.current();
      if (session?.started) {
        recentDragUntilRef.current = Date.now() + 140;
      }
      sessionRef.current = null;
      hoverTargetRef.current = null;
      setActiveDrag(null);
      setHoverTarget(null);
      setPlusMenuExpanded(false);
      if (announceText) {
        setAnnouncement(announceText);
      } else if (reason === "cancel" && session?.started) {
        setAnnouncement(t("settings-ui-layout.drag_cancelled_aria", { item: session.label }));
      }
    },
    [clearPlusDwell],
  );

  const updatePlusDwell = useCallback(
    (nextHover: CanvasDragHoverTarget | null) => {
      if (nextHover?.zone === "more") {
        if (plusDwellTimerRef.current === null) {
          plusDwellTimerRef.current = window.setTimeout(() => {
            plusDwellTimerRef.current = null;
            setPlusMenuExpanded(true);
          }, PLUS_HOVER_DWELL_MS);
        }
      } else {
        clearPlusDwell();
        setPlusMenuExpanded(false);
      }
    },
    [clearPlusDwell],
  );

  const handleWindowPointerMove = useCallback(
    (e: PointerEvent) => {
      const session = sessionRef.current;
      if (!session || session.pointerId !== e.pointerId) return;

      const dx = e.clientX - session.startX;
      const dy = e.clientY - session.startY;
      if (!session.started) {
        if (Math.hypot(dx, dy) < CANVAS_DRAG_THRESHOLD_PX) return;
        session.started = true;
        latestRef.current.onDragStart?.();
        window.getSelection?.()?.removeAllRanges?.();
        setAnnouncement(t("settings-ui-layout.drag_started_aria", { item: session.label }));
      }

      if (e.cancelable) e.preventDefault();

      setActiveDrag({
        subject: session.subject,
        label: session.label,
        icon: session.icon,
        sourceZone: session.sourceZone,
        legalZones: session.legalZones,
        pointerX: e.clientX,
        pointerY: e.clientY,
        pointerType: session.pointerType,
      });

      const nextHover = resolveHoverTarget(
        stageRef.current,
        e.clientX,
        e.clientY,
        session.subject.entryId,
        session.legalZones,
      );
      const prev = hoverTargetRef.current;
      if (
        prev?.zone !== nextHover?.zone ||
        prev?.anchorItemId !== nextHover?.anchorItemId ||
        prev?.position !== nextHover?.position
      ) {
        hoverTargetRef.current = nextHover;
        setHoverTarget(nextHover);
        updatePlusDwell(nextHover);
      }
    },
    [stageRef, updatePlusDwell],
  );

  const handleWindowPointerUp = useCallback(
    (e: PointerEvent) => {
      const session = sessionRef.current;
      if (!session || session.pointerId !== e.pointerId) return;
      const wasStarted = session.started;
      const target = wasStarted
        ? resolveHoverTarget(
            stageRef.current,
            e.clientX,
            e.clientY,
            session.subject.entryId,
            session.legalZones,
          ) ?? hoverTargetRef.current
        : null;

      if (wasStarted && target && session.legalZones.has(target.zone)) {
        const dropReq: CanvasComposerDropRequest = {
          subject: session.subject,
          destination: target.zone,
          anchorItemId: target.anchorItemId,
          position: target.position,
        };
        endSession("drop", t("settings-ui-layout.drag_dropped_aria", { item: session.label }));
        latestRef.current.onDrop?.(dropReq);
        return;
      }
      endSession("cancel");
    },
    [endSession, stageRef],
  );

  const handleWindowPointerCancel = useCallback(
    (e: PointerEvent) => {
      const session = sessionRef.current;
      if (!session || session.pointerId !== e.pointerId) return;
      endSession("cancel");
    },
    [endSession],
  );

  const handleWindowKeyDown = useCallback(
    (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (!sessionRef.current) return;
      e.preventDefault();
      e.stopPropagation();
      endSession("cancel");
    },
    [endSession],
  );

  const handleWindowBlur = useCallback(() => {
    if (sessionRef.current) endSession("cancel");
  }, [endSession]);

  const detachListeners = useCallback(() => {
    if (!listenersAttachedRef.current) return;
    listenersAttachedRef.current = false;
    window.removeEventListener("pointermove", handleWindowPointerMove);
    window.removeEventListener("pointerup", handleWindowPointerUp);
    window.removeEventListener("pointercancel", handleWindowPointerCancel);
    window.removeEventListener("keydown", handleWindowKeyDown, true);
    window.removeEventListener("blur", handleWindowBlur);
  }, [
    handleWindowBlur,
    handleWindowKeyDown,
    handleWindowPointerCancel,
    handleWindowPointerMove,
    handleWindowPointerUp,
  ]);

  detachRef.current = detachListeners;

  const attachListeners = useCallback(() => {
    if (listenersAttachedRef.current) return;
    listenersAttachedRef.current = true;
    window.addEventListener("pointermove", handleWindowPointerMove, { passive: false });
    window.addEventListener("pointerup", handleWindowPointerUp);
    window.addEventListener("pointercancel", handleWindowPointerCancel);
    window.addEventListener("keydown", handleWindowKeyDown, true);
    window.addEventListener("blur", handleWindowBlur);
  }, [
    handleWindowBlur,
    handleWindowKeyDown,
    handleWindowPointerCancel,
    handleWindowPointerMove,
    handleWindowPointerUp,
  ]);

  useEffect(() => {
    return () => {
      clearPlusDwell();
      detachListeners();
    };
  }, [clearPlusDwell, detachListeners]);

  const canDragEntry = useCallback(
    (entry: ResolvedWorkbenchItem | undefined, regionId?: string) =>
      enabled && legalComposerDropTargets(entry, regionId).size > 0,
    [enabled],
  );

  const legalZonesForEntry = useCallback(
    (entry: ResolvedWorkbenchItem | undefined, regionId?: string) =>
      enabled ? legalComposerDropTargets(entry, regionId) : new Set<ComposerDropZone>(),
    [enabled],
  );

  const startPointerDrag = useCallback(
    (
      e: ReactPointerEvent<HTMLElement>,
      subject: Extract<DragSubject, { kind: "placement" }>,
      meta: {
        entry: ResolvedWorkbenchItem;
        label: string;
        icon: IconName;
        sourceZone: ComposerDropZone;
      },
    ) => {
      if (!enabled) return;
      if (e.pointerType !== "touch" && e.button !== 0) return;
      // If a second touch finger arrives, abort drag so WorkbenchStage pinch-zoom takes over cleanly.
      if (sessionRef.current && e.pointerType === "touch" && sessionRef.current.pointerId !== e.pointerId) {
        endSession("cancel");
        return;
      }
      const legalZones = legalComposerDropTargets(meta.entry, subject.regionId);
      if (legalZones.size === 0) return;

      sessionRef.current = {
        pointerId: e.pointerId,
        pointerType: e.pointerType || "mouse",
        startX: e.clientX,
        startY: e.clientY,
        started: false,
        subject,
        label: meta.label,
        icon: meta.icon,
        sourceZone: meta.sourceZone,
        legalZones,
      };
      attachListeners();
    },
    [attachListeners, enabled, endSession],
  );

  const wasRecentlyDragging = useCallback(() => Date.now() < recentDragUntilRef.current, []);

  const cancelDrag = useCallback(() => endSession("cancel"), [endSession]);

  const stepOrder = useCallback((entryId: string, direction: -1 | 1) => {
    latestRef.current.onStepOrder?.(entryId, direction);
  }, []);

  const switchSlot = useCallback((entryId: string, slot: "in-composer" | "bottom-bar") => {
    latestRef.current.onSwitchSlot?.(entryId, slot);
  }, []);

  const moveToDestination = useCallback((entryId: string, dest: ComposerDropZone) => {
    latestRef.current.onMoveToDestination?.(entryId, dest);
  }, []);

  return useMemo(
    () => ({
      enabled,
      activeDrag,
      hoverTarget,
      plusMenuExpanded,
      announcement,
      canDragEntry,
      legalZonesForEntry,
      startPointerDrag,
      wasRecentlyDragging,
      cancelDrag,
      stepOrder,
      switchSlot,
      moveToDestination,
    }),
    [
      activeDrag,
      announcement,
      canDragEntry,
      cancelDrag,
      enabled,
      hoverTarget,
      legalZonesForEntry,
      moveToDestination,
      plusMenuExpanded,
      startPointerDrag,
      stepOrder,
      switchSlot,
      wasRecentlyDragging,
    ],
  );
}
