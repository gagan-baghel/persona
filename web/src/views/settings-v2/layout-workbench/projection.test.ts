import { afterEach, describe, expect, it, vi } from "vitest";
import type { PublicPlacements } from "../../../lib/ui-placements-client";
import * as placements from "../../../lib/ui-placements-projection";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  uIPlacementVariantID,
  type UIPlacementBucket,
} from "../../../lib/ui-placements-wire";
import { WORKBENCH_REGIONS } from "../interface-layout-catalog";
import { resolveWorkbenchRegion } from "../interface-layout-model";
import { createWorkbenchProjection, selectFeedDomains, withNavigationPreferences } from "./projection";

const global = uIPlacementScope("global");
const regular = uIPlacementScope("web:regular");
const header = uIPlacementRegionID("core/conversation.header");
const tasks = uIPlacementID("core/conversation.tasks");
const files = uIPlacementID("core/conversation.files");

function snapshot(): PublicPlacements {
  const baseline: UIPlacementBucket[] = [
    {
      region_id: header, scope: global, limit: 4,
      entries: [tasks, files].map((id) => ({ id, visibility: "pinned", binding: { hosts: ["web"] } })),
    },
    { region_id: uIPlacementRegionID("core/files.preview-toolbar"), scope: global, entries: [] },
  ];
  return {
    layout: {
      owner: { kind: "hub_public", hub_scope: "test", manager_id: uIPlacementManagerID("owner") },
      revision: uIPlacementRevision("first"), baseline,
      overrides: [{ region_id: header, scope: regular, order: [files, tasks], entries: [{ id: tasks, visibility: "hidden" }] }],
    },
    recommendation: {
      digest: "catalog",
      baseline: [...baseline, {
        region_id: uIPlacementRegionID("core/files.preview-toolbar"), scope: regular,
        entries: [{ id: uIPlacementID("core/files.edit"), visibility: "pinned", binding: { hosts: ["web"] } }],
      }],
      variant_choices: [{ region_id: header, scope: global, variants: [uIPlacementVariantID("compact")] }],
    },
  };
}

afterEach(() => { vi.restoreAllMocks(); });

describe("workbench scope projection", () => {
  it("projects each input bucket only once, including when revisiting a scope or changing navigation", () => {
    const project = vi.spyOn(placements, "projectUIPlacements");
    const source = snapshot();
    const select = createWorkbenchProjection(source);
    const regions = select(regular, "regular");
    const view = withNavigationPreferences(regions, [], false);
    const active = view.activeRegion(header);
    expect(active.liveEntryIds).toEqual([files, tasks]);
    expect(view.regionsById.get(header)).toBe(active);
    expect(selectFeedDomains(view.resolvedRegions, "modified")[0].regions[0]).toBe(active);
    expect(withNavigationPreferences(regions, [], true).activeRegion(header)).toBe(active);
    expect(select(global, "regular")).not.toBe(regions);
    expect(select(regular, "regular")).toBe(regions);
    for (const scope of [regular, global]) {
      const calls = project.mock.calls.filter(([, , target]) => target === scope);
      expect(calls.flatMap(([layout]) => layout.baseline)).toEqual(source.layout.baseline);
      expect(calls.flatMap(([layout]) => layout.overrides)).toEqual(source.layout.overrides);
      expect(calls.flatMap(([, catalog]) => catalog.baseline)).toEqual(source.recommendation.baseline);
    }
  });

  it("matches the existing model for every region, including scoped fallbacks and both form factors", () => {
    for (const source of [snapshot(), undefined]) {
      const select = createWorkbenchProjection(source);
      for (const scope of [regular, global]) {
        for (const factor of ["regular", "compact"] as const) {
          expect(select(scope, factor)).toEqual(
            WORKBENCH_REGIONS.map((region) => resolveWorkbenchRegion(region, source, scope, factor)),
          );
        }
      }
    }
  });

  it("does not share cached rows between owners or recommendations with the same revision", () => {
    const source = snapshot();
    const first = createWorkbenchProjection(source)(regular, "regular");
    const changed = createWorkbenchProjection({
      ...source, recommendation: { digest: "empty", baseline: [] },
    })(regular, "regular");
    expect(withNavigationPreferences(first, [], false).activeRegion(header).hubBacked).toBe(true);
    expect(withNavigationPreferences(changed, [], false).activeRegion(header).hubBacked).toBe(false);
  });
});
