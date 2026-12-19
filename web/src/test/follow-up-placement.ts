import { onTestFinished, vi } from "vitest";
import * as client from "../lib/ui-placements-client";
import { uIPlacementID, uIPlacementManagerID, uIPlacementRegionID, uIPlacementRevision, uIPlacementScope } from "../lib/ui-placements-wire";

/** Exercise the normal composer projection with an explicitly accepted busy-turn control. */
export function pinFollowUpMode() {
  const placements = vi.spyOn(client, "usePublicUIPlacements").mockReturnValue({
    layout: {
      owner: { kind: "hub_public", hub_scope: "test-hub", manager_id: uIPlacementManagerID("assistant") },
      revision: uIPlacementRevision("accepted"), baseline: [], overrides: [],
    },
    recommendation: { digest: "test", baseline: [] },
    effective: ["web:compact", "web:regular"].map((scope) => ({
      scope: uIPlacementScope(scope),
      region_id: uIPlacementRegionID("core/composer.actions"),
      entries: [{ id: uIPlacementID("core/composer.follow-up-mode"), visibility: "pinned", binding: { hosts: ["web"] } }],
    })),
  });
  onTestFinished(() => { placements.mockRestore(); });
}
