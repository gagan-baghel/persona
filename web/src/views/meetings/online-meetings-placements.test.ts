import { describe, expect, it } from "vitest";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { uIPlacementID, uIPlacementManagerID, uIPlacementRegionID, uIPlacementRevision, uIPlacementScope, type UIPlacementVisibility } from "../../lib/ui-placements-wire";
import { ONLINE_MEETINGS, ONLINE_MEETINGS_REGION, onlineMeetingsPlacementBinding, projectOnlineMeetings } from "./online-meetings-placements";

function sheet(entry?: { visibility: UIPlacementVisibility; hosts?: string[] }, scope = "web:regular"): PublicPlacements {
  return {
    layout: { owner: { kind: "hub_public", hub_scope: "test", manager_id: uIPlacementManagerID("owner") },
      revision: uIPlacementRevision("one"), baseline: [], overrides: [] },
    recommendation: { digest: "test", baseline: [] },
    effective: [{
      scope: uIPlacementScope(scope), region_id: uIPlacementRegionID(ONLINE_MEETINGS_REGION),
      entries: entry ? [{ id: uIPlacementID(ONLINE_MEETINGS), visibility: entry.visibility, binding: { hosts: entry.hosts ?? ["web"] } }] : [],
    }],
  };
}

describe("the Online meetings card's placement", () => {
  it("is one entry, hidden by default", () => {
    expect(onlineMeetingsPlacementBinding.entries).toEqual({ [ONLINE_MEETINGS]: { defaultVisibility: "hidden" } });
  });

  it("keeps the card hidden until the owner's layout shows it", () => {
    expect(projectOnlineMeetings(undefined, "regular").shown).toBe(false);
    expect(projectOnlineMeetings(sheet(), "regular").shown).toBe(false);
    expect(projectOnlineMeetings(sheet({ visibility: "hidden" }), "regular").shown).toBe(false);
    expect(projectOnlineMeetings(sheet({ visibility: "pinned", hosts: ["ios"] }), "regular").shown).toBe(false);
    expect(projectOnlineMeetings(sheet({ visibility: "pinned" }), "regular").shown).toBe(true);
  });

  it("reads the window's own size", () => {
    expect(projectOnlineMeetings(sheet({ visibility: "pinned" }, "web:regular"), "compact").shown).toBe(false);
    expect(projectOnlineMeetings(sheet({ visibility: "pinned" }, "web:compact"), "compact").shown).toBe(true);
  });
});
