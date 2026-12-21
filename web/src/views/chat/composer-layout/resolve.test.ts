import { describe, expect, it } from "vitest";
import type { PublicPlacements } from "../../../lib/ui-placements-client";
import {
  uIPlacementEntryVariantID, uIPlacementID, uIPlacementManagerID, uIPlacementRegionID, uIPlacementRevision,
  uIPlacementScope, uIPlacementSlotID, type UIPlacementBucket, type UIPlacementEntry,
} from "../../../lib/ui-placements-wire";
import { COMPOSER_ACTIONS_ENTRY_IDS, COMPOSER_ACTIONS_REGION } from "../composer-actions-placements";
import { COMPOSER_STATUS_BAR_REGION } from "../composer-status-bar-placements";
import { resolveComposerLayout, type ComposerEntry } from "./resolve";

const regular = uIPlacementScope("web:regular");
const actionIds = ["model", "context-meter", "permission-mode"];
const statusIds = ["status-quota", "status-source", "status-workspace"];
const entry = (name: string): UIPlacementEntry => ({
  id: uIPlacementID(`core/composer.${name}`), binding: { hosts: ["web"] }, visibility: "pinned",
});
const names = (entries: readonly ComposerEntry[]) => entries.map(({ id }) => id.replace("core/composer.", ""));

function snapshot(actions: boolean, status: boolean): PublicPlacements {
  const baseline: UIPlacementBucket[] = [];
  if (actions) baseline.push({ scope: regular, region_id: COMPOSER_ACTIONS_REGION, entries: actionIds.map(entry) });
  if (status) baseline.push({ scope: regular, region_id: uIPlacementRegionID(COMPOSER_STATUS_BAR_REGION), entries: statusIds.map(entry) });
  return {
    layout: {
      owner: { kind: "hub_public", hub_scope: "test", manager_id: uIPlacementManagerID("owner") },
      revision: uIPlacementRevision("first"), baseline, overrides: [],
    },
    recommendation: { digest: "catalog", baseline },
  };
}

describe("ComposerLayoutPlan", () => {
  it.each([[false, false], [true, false], [false, true], [true, true]])(
    "keeps both scenes in place on upgrade and variant-only edits (actions: %s, status: %s)", (actions, status) => {
      const legacy = snapshot(actions, status);
      const ids = [...(status ? statusIds : []), ...(actions ? actionIds : [])];
      const upgraded = { ...legacy, effective: [{ scope: regular, region_id: COMPOSER_ACTIONS_REGION, entries: ids.map(entry) }] };
      for (const scene of ["agent", "assistant"] as const) {
        const original = resolveComposerLayout(legacy, "regular", scene);
        expect(names(original.bottomBar)).toEqual(scene === "assistant" ? ["status-source", "context-meter"] : status
          ? [...statusIds, "context-meter"] : ["status-workspace", "context-meter", "status-source", "status-quota"]);
        expect(resolveComposerLayout(upgraded, "regular", scene)).toEqual(original);
        const changed = { ...upgraded, effective: upgraded.effective.map((bucket) => ({ ...bucket,
          entries: bucket.entries.map((item) => ({ ...item, variant: uIPlacementEntryVariantID(item.id.endsWith("context-meter") ? "ring" : "compact") })),
        })) };
        const edited = resolveComposerLayout(changed, "regular", scene);
        expect(names(edited.bottomBar)).toEqual(names(original.bottomBar));
        expect(names(edited.inComposer)).toEqual(names(original.inComposer));
      }
    },
  );

  it.each(["compact", "regular"] as const)("appends the hidden follow-up control without shifting partial %s layouts", (factor) => {
    const followUp = { ...entry("follow-up-mode"), visibility: "hidden" as const };
    expect(COMPOSER_ACTIONS_ENTRY_IDS.at(-1)).toBe(followUp.id);
    for (const scene of ["agent", "assistant", "standalone"] as const) {
      for (const saved of [[], ["model"], ["permission-mode", "model"], ["model", "open-attachments", "context-meter"]]) {
        const project = (entries: UIPlacementEntry[]) => resolveComposerLayout({
          ...snapshot(false, false),
          effective: [{ scope: uIPlacementScope(`web:${factor}`), region_id: COMPOSER_ACTIONS_REGION, entries }],
        }, factor, scene);
        const entries = saved.map(entry);
        const original = project(entries);
        expect(project([...entries, followUp])).toEqual(original);
        if (saved.length < 2) {
          expect(names(original.inComposer)).toEqual(["open-attachments", "model", "module/voice/dictation", "permission-mode"]);
        }
      }
    }
  });

  it("uses the scoped effective interleaving, retains hidden slots and ignores missing Web bindings", () => {
    const source = snapshot(true, true);
    const bottom = uIPlacementSlotID("bottom-bar");
    const inside = uIPlacementSlotID("in-composer");
    source.effective = [
      { scope: uIPlacementScope("web:compact"), region_id: COMPOSER_ACTIONS_REGION,
        entries: [{ ...entry("status-quota"), binding: { hosts: ["ios"] } }, entry("context-meter")] },
      { scope: regular, region_id: COMPOSER_ACTIONS_REGION, entries: [
        { ...entry("permission-mode"), slot: bottom }, { ...entry("status-source"), slot: inside },
        { ...entry("context-meter"), slot: inside, variant: uIPlacementEntryVariantID("ring") },
        { ...entry("status-quota"), slot: bottom, visibility: "more" },
        { ...entry("status-workspace"), slot: inside, visibility: "hidden" }, { ...entry("model"), slot: bottom },
      ] },
    ];
    const plan = resolveComposerLayout(source, "regular");
    expect(names(plan.bottomBar)).toEqual(["permission-mode", "model"]);
    expect(names(plan.inComposer).filter((name) => name.startsWith("status-") || name === "context-meter")).toEqual(["status-source", "context-meter"]);
    expect(plan.variants["core/composer.context-meter"]).toBe("ring");
    expect(names(plan.overflow)).toContain("status-quota");
    expect(plan.hidden).toMatchObject([
      { id: "core/composer.status-workspace", slot: inside },
      { id: "core/composer.follow-up-mode", slot: inside },
    ]);
    expect(names(resolveComposerLayout(source, "regular", "standalone").inComposer)).toEqual(expect.arrayContaining(["model", "permission-mode"]));
    expect(names(resolveComposerLayout(source, "compact").bottomBar)).toEqual(["status-workspace", "context-meter", "status-source", "status-quota"]);
  });
});
