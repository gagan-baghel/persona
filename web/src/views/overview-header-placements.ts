// Pure runtime projection for `core/overview.header` (#28869 Phase 5-3).
// Governs `core/overview.follow-all` under Option A per-client scopes (`web:regular` / `web:compact`)
// without touching `/navigation.overview` card arrangement (`core/overview.cards-and-sections`) or the
// host-protected arrangement editor (`core/overview.arrangement-editor`).
import type { PublicPlacements } from "../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../lib/ui-placements-wire";

export const OVERVIEW_HEADER_REGION = "core/overview.header" satisfies WebUIPlacementRegionID;
export const OVERVIEW_FOLLOW_ALL = "core/overview.follow-all" satisfies WebUIPlacementEntryID;

export const overviewHeaderPlacementBinding = {
  region: OVERVIEW_HEADER_REGION,
  entries: {
    [OVERVIEW_FOLLOW_ALL]: { defaultVisibility: "pinned" as UIPlacementVisibility },
  },
} as const;

export type OverviewHeaderEntryID = keyof typeof overviewHeaderPlacementBinding.entries;

export interface ProjectedOverviewHeader {
  showFollowAll: boolean;
  limit?: number;
}

const BUNDLED_FALLBACK: ProjectedOverviewHeader = {
  showFollowAll: true,
};

export function projectOverviewHeader(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedOverviewHeader {
  if (!placements) return BUNDLED_FALLBACK;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === OVERVIEW_HEADER_REGION);
  if (!bucket?.entries?.length) return BUNDLED_FALLBACK;

  const entry = bucket.entries.find(
    (item) => item.id === OVERVIEW_FOLLOW_ALL && item.binding?.hosts.includes("web"),
  );
  if (!entry) return BUNDLED_FALLBACK;

  const cap = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const showFollowAll = entry.visibility === "pinned" && (cap === undefined || cap > 0);
  return { showFollowAll, limit: bucket.limit };
}
