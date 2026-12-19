// Pure runtime projection for `core/navigation.sidebar-hover-card` (#28869 Phase 8-1).
// Lives in its own lazy-only module imported by SidebarRowHoverCard so the cold first screen pays 0 B.
import type { PublicPlacements } from "../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../lib/ui-placements-wire";

export const SIDEBAR_HOVER_CARD_REGION = "core/navigation.sidebar-hover-card" satisfies WebUIPlacementRegionID;

export const NAV_HOVER_PREVIEW = "core/navigation.hover-preview" satisfies WebUIPlacementEntryID;
export const NAV_HOVER_CHIPS = "core/navigation.hover-chips" satisfies WebUIPlacementEntryID;
export const NAV_HOVER_ACTIVITY = "core/navigation.hover-activity" satisfies WebUIPlacementEntryID;
export const NAV_HOVER_MACHINE = "core/navigation.hover-machine" satisfies WebUIPlacementEntryID;
export const NAV_HOVER_WORKSPACE = "core/navigation.hover-workspace" satisfies WebUIPlacementEntryID;
export const NAV_HOVER_BRANCH = "core/navigation.hover-branch" satisfies WebUIPlacementEntryID;
export const NAV_HOVER_SOURCE = "core/navigation.hover-source" satisfies WebUIPlacementEntryID;
export const NAV_HOVER_TODO = "core/navigation.hover-todo" satisfies WebUIPlacementEntryID;

export const sidebarHoverCardPlacementBinding = {
  region: SIDEBAR_HOVER_CARD_REGION,
  entries: {
    [NAV_HOVER_PREVIEW]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [NAV_HOVER_CHIPS]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [NAV_HOVER_ACTIVITY]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [NAV_HOVER_MACHINE]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [NAV_HOVER_WORKSPACE]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [NAV_HOVER_BRANCH]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [NAV_HOVER_SOURCE]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [NAV_HOVER_TODO]: { defaultVisibility: "pinned" as UIPlacementVisibility },
  },
} as const;

export type SidebarHoverCardEntryID = keyof typeof sidebarHoverCardPlacementBinding.entries;
export type SidebarHoverDetailEntryID =
  | typeof NAV_HOVER_ACTIVITY
  | typeof NAV_HOVER_MACHINE
  | typeof NAV_HOVER_WORKSPACE
  | typeof NAV_HOVER_BRANCH
  | typeof NAV_HOVER_SOURCE
  | typeof NAV_HOVER_TODO;

const BUNDLED_DETAIL_ORDER: readonly SidebarHoverDetailEntryID[] = [
  NAV_HOVER_ACTIVITY,
  NAV_HOVER_MACHINE,
  NAV_HOVER_WORKSPACE,
  NAV_HOVER_BRANCH,
  NAV_HOVER_SOURCE,
  NAV_HOVER_TODO,
];
const DETAIL_IDS = new Set<string>(BUNDLED_DETAIL_ORDER);

export interface ProjectedSidebarHoverCard {
  showPreview: boolean;
  showChips: boolean;
  showActivity: boolean;
  showMachine: boolean;
  showWorkspace: boolean;
  showBranch: boolean;
  showSource: boolean;
  showTodo: boolean;
  /** Visible `<dl>` metadata lines in projected order. */
  detailOrder: readonly SidebarHoverDetailEntryID[];
}

export const DEFAULT_SIDEBAR_HOVER_CARD: ProjectedSidebarHoverCard = {
  showPreview: true,
  showChips: true,
  showActivity: true,
  showMachine: true,
  showWorkspace: true,
  showBranch: true,
  showSource: true,
  showTodo: true,
  detailOrder: BUNDLED_DETAIL_ORDER,
};

export function projectSidebarHoverCard(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedSidebarHoverCard {
  if (!placements) return DEFAULT_SIDEBAR_HOVER_CARD;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === SIDEBAR_HOVER_CARD_REGION);
  if (!bucket) return DEFAULT_SIDEBAR_HOVER_CARD;

  const visById = new Map<string, UIPlacementVisibility>();
  const presentDetails: SidebarHoverDetailEntryID[] = [];
  for (const entry of bucket.entries ?? []) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility) continue;
    visById.set(entry.id, entry.visibility);
    if (DETAIL_IDS.has(entry.id)) {
      presentDetails.push(entry.id as SidebarHoverDetailEntryID);
    }
  }

  const detailOrder: SidebarHoverDetailEntryID[] = [];
  const emitted = new Set<string>();
  let cursor = 0;
  for (const id of BUNDLED_DETAIL_ORDER) {
    if (visById.has(id)) {
      while (cursor < presentDetails.length) {
        const nextId = presentDetails[cursor++]!;
        if (emitted.has(nextId)) continue;
        emitted.add(nextId);
        if (visById.get(nextId) !== "hidden") detailOrder.push(nextId);
        break;
      }
    } else if (!emitted.has(id)) {
      emitted.add(id);
      detailOrder.push(id);
    }
  }
  for (const nextId of presentDetails) {
    if (!emitted.has(nextId)) {
      emitted.add(nextId);
      if (visById.get(nextId) !== "hidden") detailOrder.push(nextId);
    }
  }

  return {
    showPreview: visById.get(NAV_HOVER_PREVIEW) !== "hidden",
    showChips: visById.get(NAV_HOVER_CHIPS) !== "hidden",
    showActivity: visById.get(NAV_HOVER_ACTIVITY) !== "hidden",
    showMachine: visById.get(NAV_HOVER_MACHINE) !== "hidden",
    showWorkspace: visById.get(NAV_HOVER_WORKSPACE) !== "hidden",
    showBranch: visById.get(NAV_HOVER_BRANCH) !== "hidden",
    showSource: visById.get(NAV_HOVER_SOURCE) !== "hidden",
    showTodo: visById.get(NAV_HOVER_TODO) !== "hidden",
    detailOrder,
  };
}
