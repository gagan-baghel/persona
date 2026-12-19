// Pure runtime projection for `core/media.online-meetings`: the Meetings page's Online meetings card
// (web/src/modules/recording/meetings/OnlineMeetings.tsx). It is one optional entry, hidden until the owner turns it on in
// Settings › Labs › Integrations (views/settings/labs-online-meetings.ts, which writes this placement); every control of the card is
// bound to it, so none of them shows while it is hidden. A hub whose catalog does not publish the entry yet, or
// placements not read yet, keep it hidden.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { effectiveUIPlacements } from "../../lib/ui-placements-effective";
import { webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const ONLINE_MEETINGS_REGION = "core/media.online-meetings" satisfies WebUIPlacementRegionID;
export const ONLINE_MEETINGS = "module/recording/online-meetings" satisfies WebUIPlacementEntryID;

export const onlineMeetingsPlacementBinding = {
  region: ONLINE_MEETINGS_REGION,
  entries: {
    [ONLINE_MEETINGS]: { defaultVisibility: "hidden" as UIPlacementVisibility },
  },
} as const;

export interface ProjectedOnlineMeetings {
  /** The card and its controls show. */
  shown: boolean;
}

export function projectOnlineMeetings(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedOnlineMeetings {
  // Hidden unless the owner's layout says otherwise, also before the placements are read and on a hub without the entry.
  const vis = new Map<string, UIPlacementVisibility>([[ONLINE_MEETINGS, "hidden"]]);
  const bucket = effectiveUIPlacements(placements, webUIPlacementScope(formFactor))
    .find((item) => item.region_id === ONLINE_MEETINGS_REGION);
  for (const entry of bucket?.entries ?? []) {
    if (entry.id === ONLINE_MEETINGS && entry.visibility && entry.binding?.hosts.includes("web")) vis.set(entry.id, entry.visibility);
  }
  return { shown: vis.get(ONLINE_MEETINGS) !== "hidden" };
}
