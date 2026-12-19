// @vitest-environment jsdom
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import type { PublicPlacements } from "../../../../../lib/ui-placements-client";
import {
  uIPlacementEntryVariantID, uIPlacementID, uIPlacementManagerID, uIPlacementRegionID, uIPlacementRevision,
  uIPlacementScope, uIPlacementSlotID, type UIPlacementBucket,
} from "../../../../../lib/ui-placements-wire";
import { resolveComposerLayout } from "../../../../chat/composer-layout/resolve";
import { createWorkbenchProjection, selectFeedDomains, withNavigationPreferences } from "../../projection";
import { ChatScene } from "./ChatScene";

it.each(["regular", "compact"] as const)("uses the runtime's negotiated %s docks and remembers hidden slots", (factor) => {
  const scope = uIPlacementScope(`web:${factor}`);
  const region_id = uIPlacementRegionID("core/composer.actions");
  const inside = uIPlacementSlotID("in-composer");
  const bottom = uIPlacementSlotID("bottom-bar");
  const meter = uIPlacementID("core/composer.context-meter");
  const ring = uIPlacementEntryVariantID("ring");
  const binding = { hosts: ["web"] };
  const sheet: UIPlacementBucket[] = [{ scope, region_id, entries: [
    { id: uIPlacementID("core/composer.model"), binding, visibility: "pinned", slot: bottom, variant: uIPlacementEntryVariantID("compact") },
    { id: meter, binding, visibility: "pinned", slot: inside, variant: ring },
    { id: uIPlacementID("core/composer.status-source"), binding, visibility: "hidden", slot: inside },
    { id: uIPlacementID("core/composer.status-quota"), binding, visibility: "more", slot: bottom },
  ] }];
  const choice = { scope, region_id, id: meter, slots: [inside, bottom], variants: [ring] };
  const source: PublicPlacements = {
    layout: {
      owner: { kind: "hub_public", hub_scope: "test", manager_id: uIPlacementManagerID("owner") },
      revision: uIPlacementRevision("revision"), baseline: sheet, overrides: [],
    },
    effective: sheet,
    recommendation: { digest: "catalog", baseline: sheet, entry_choices: [choice] },
  };
  const { regionsById, resolvedRegions } = withNavigationPreferences(createWorkbenchProjection(source)(scope, factor), [], false);
  const actions = regionsById.get(region_id)!;
  expect(actions.composerLayout).toEqual(resolveComposerLayout(source, factor));
  expect(actions.items.find(({ item }) => item.id === meter)?.entryChoices).toEqual(choice);
  expect(regionsById.get("core/composer.status-bar")!.items).toEqual([]);
  expect(selectFeedDomains(resolvedRegions, "all").flatMap(({ regions }) => regions.map(({ region }) => region.id)))
    .not.toContain("core/composer.status-bar");
  const scene = document.createElement("div");
  scene.innerHTML = renderToStaticMarkup(<ChatScene formFactor={factor} chatLogicalWidth={factor === "regular" ? 820 : 360}
    regionsById={regionsById} activeRegionId={region_id} focusedItemId={null} showHidden
    onSelectZone={vi.fn()} onSelectItem={vi.fn()} />);
  const bar = scene.querySelector('[data-testid="uil-preview-composer-status-bar"]')!;
  expect(bar.querySelector('[data-ui-placement="core/composer.model"]')).not.toBeNull();
  expect(bar.querySelector("[data-pill-effort]")).toBeNull();
  expect(scene.querySelector('[data-context-variant="ring"]')).not.toBeNull();
  expect(scene.querySelector('[data-ui-ghost="true"][data-ui-placement="core/composer.status-source"]')).not.toBeNull();
  expect(bar.querySelector('[data-context-variant], [data-ui-ghost="true"]')).toBeNull();
  expect(scene.querySelector('[data-ui-placement="core/composer.status-quota"]')).toBeNull();
});
