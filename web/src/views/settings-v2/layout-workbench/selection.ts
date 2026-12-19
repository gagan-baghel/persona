// Single source of truth for Web Studio workbench selection (#28869 Phase 12-3).
// Canvas, Feed, Fullscreen Inspector, ControlFloatBar, and RegionQuickPopover all derive from one
// WorkbenchSelection object (regionId + itemId + scope), preventing dual-state drift.
import type { UIPlacementScope } from "../../../lib/ui-placements-wire";

export type WorkbenchSelectionSurface = "canvas" | "feed" | "inspector" | "search" | "keyboard";

export interface WorkbenchSelection {
  regionId: string;
  itemId: string | null;
  scope: UIPlacementScope;
  surface: WorkbenchSelectionSurface;
}

export interface SelectionOverlayAnchor {
  kind: "item" | "region";
  anchor: HTMLElement;
}

export interface DerivedFloatBarState {
  regionId: string;
  itemId: string;
  anchor: HTMLElement;
}

export interface DerivedRegionPopoverState {
  regionId: string;
  anchor: HTMLElement;
}

export function createWorkbenchSelection(
  regionId: string,
  scope: UIPlacementScope,
  itemId: string | null = null,
  surface: WorkbenchSelectionSurface = "canvas",
): WorkbenchSelection {
  return { regionId, itemId, scope, surface };
}

export function withSelectionScope(
  selection: WorkbenchSelection,
  scope: UIPlacementScope,
): WorkbenchSelection {
  return selection.scope === scope ? selection : { ...selection, scope };
}

export function selectWorkbenchRegion(
  current: WorkbenchSelection,
  regionId: string,
  surface: WorkbenchSelectionSurface = "canvas",
): WorkbenchSelection {
  if (current.regionId === regionId && current.itemId === null && current.surface === surface) {
    return current;
  }
  return {
    regionId,
    itemId: null,
    scope: current.scope,
    surface,
  };
}

export function selectWorkbenchItem(
  current: WorkbenchSelection,
  regionId: string,
  itemId: string,
  surface: WorkbenchSelectionSurface = "canvas",
): WorkbenchSelection {
  if (current.regionId === regionId && current.itemId === itemId && current.surface === surface) {
    return current;
  }
  return {
    regionId,
    itemId,
    scope: current.scope,
    surface,
  };
}

export function isRegionSelected(selection: WorkbenchSelection, regionId: string): boolean {
  return selection.regionId === regionId;
}

export function isItemSelected(selection: WorkbenchSelection, regionId: string, itemId: string): boolean {
  return selection.regionId === regionId && selection.itemId === itemId;
}

/** Derive ControlFloatBar state directly from unified selection + anchor (never stores duplicate regionId/itemId). */
export function deriveFloatBarState(
  selection: WorkbenchSelection,
  overlay: SelectionOverlayAnchor | null,
): DerivedFloatBarState | null {
  if (!overlay || overlay.kind !== "item" || !selection.itemId) return null;
  return {
    regionId: selection.regionId,
    itemId: selection.itemId,
    anchor: overlay.anchor,
  };
}

/** Derive RegionQuickPopover state directly from unified selection + anchor (never stores duplicate regionId). */
export function deriveRegionPopoverState(
  selection: WorkbenchSelection,
  overlay: SelectionOverlayAnchor | null,
): DerivedRegionPopoverState | null {
  if (!overlay || overlay.kind !== "region" || selection.itemId !== null) return null;
  return {
    regionId: selection.regionId,
    anchor: overlay.anchor,
  };
}
