// Pure runtime projection for `core/usage.popover` (#28869 Phase 8-1).
// Lives in its own lazy-only module imported by UsagePopover so the cold first screen pays 0 B.
import type { PublicPlacements } from "../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../lib/ui-placements-wire";

export const USAGE_POPOVER_REGION = "core/usage.popover" satisfies WebUIPlacementRegionID;

export const USAGE_REFRESH = "core/usage.refresh" satisfies WebUIPlacementEntryID;
export const USAGE_VIEW_TOGGLE = "core/usage.view-toggle" satisfies WebUIPlacementEntryID;
export const USAGE_SCALE_TOGGLE = "core/usage.scale-toggle" satisfies WebUIPlacementEntryID;
export const USAGE_PINNED_BAR = "core/usage.pinned-bar" satisfies WebUIPlacementEntryID;
export const USAGE_RESET_TIMELINE = "core/usage.reset-timeline" satisfies WebUIPlacementEntryID;
export const USAGE_UNCONNECTED = "core/usage.unconnected" satisfies WebUIPlacementEntryID;

export const usagePopoverPlacementBinding = {
  region: USAGE_POPOVER_REGION,
  entries: {
    [USAGE_REFRESH]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [USAGE_VIEW_TOGGLE]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [USAGE_SCALE_TOGGLE]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [USAGE_PINNED_BAR]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [USAGE_RESET_TIMELINE]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [USAGE_UNCONNECTED]: { defaultVisibility: "pinned" as UIPlacementVisibility },
  },
} as const;

export type UsagePopoverEntryID = keyof typeof usagePopoverPlacementBinding.entries;
export type UsageHeaderActionEntryID =
  | typeof USAGE_REFRESH
  | typeof USAGE_SCALE_TOGGLE
  | typeof USAGE_VIEW_TOGGLE;

const BUNDLED_HEADER_ORDER: readonly UsageHeaderActionEntryID[] = [
  USAGE_REFRESH,
  USAGE_SCALE_TOGGLE,
  USAGE_VIEW_TOGGLE,
];
const HEADER_IDS = new Set<string>(BUNDLED_HEADER_ORDER);

export interface ProjectedUsagePopover {
  showRefresh: boolean;
  showViewToggle: boolean;
  showScaleToggle: boolean;
  showPinnedBar: boolean;
  showResetTimeline: boolean;
  showUnconnected: boolean;
  /** Visible header controls in projected order. */
  headerActionOrder: readonly UsageHeaderActionEntryID[];
}

export const DEFAULT_USAGE_POPOVER: ProjectedUsagePopover = {
  showRefresh: true,
  showViewToggle: true,
  showScaleToggle: true,
  showPinnedBar: true,
  showResetTimeline: true,
  showUnconnected: true,
  headerActionOrder: BUNDLED_HEADER_ORDER,
};

export function projectUsagePopover(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedUsagePopover {
  if (!placements) return DEFAULT_USAGE_POPOVER;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === USAGE_POPOVER_REGION);
  if (!bucket) return DEFAULT_USAGE_POPOVER;

  const visById = new Map<string, UIPlacementVisibility>();
  const presentHeader: UsageHeaderActionEntryID[] = [];
  for (const entry of bucket.entries ?? []) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility) continue;
    visById.set(entry.id, entry.visibility);
    if (HEADER_IDS.has(entry.id)) {
      presentHeader.push(entry.id as UsageHeaderActionEntryID);
    }
  }

  const headerActionOrder: UsageHeaderActionEntryID[] = [];
  const emitted = new Set<string>();
  let cursor = 0;
  for (const id of BUNDLED_HEADER_ORDER) {
    if (visById.has(id)) {
      while (cursor < presentHeader.length) {
        const nextId = presentHeader[cursor++]!;
        if (emitted.has(nextId)) continue;
        emitted.add(nextId);
        if (visById.get(nextId) !== "hidden") headerActionOrder.push(nextId);
        break;
      }
    } else if (!emitted.has(id)) {
      emitted.add(id);
      headerActionOrder.push(id);
    }
  }
  for (const nextId of presentHeader) {
    if (!emitted.has(nextId)) {
      emitted.add(nextId);
      if (visById.get(nextId) !== "hidden") headerActionOrder.push(nextId);
    }
  }

  return {
    showRefresh: visById.get(USAGE_REFRESH) !== "hidden",
    showViewToggle: visById.get(USAGE_VIEW_TOGGLE) !== "hidden",
    showScaleToggle: visById.get(USAGE_SCALE_TOGGLE) !== "hidden",
    showPinnedBar: visById.get(USAGE_PINNED_BAR) !== "hidden",
    showResetTimeline: visById.get(USAGE_RESET_TIMELINE) !== "hidden",
    showUnconnected: visById.get(USAGE_UNCONNECTED) !== "hidden",
    headerActionOrder,
  };
}
