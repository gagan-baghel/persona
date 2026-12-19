import { describe, expect, it } from "vitest";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import type { UIPlacementBucket } from "../../lib/ui-placements-wire";
import {
  SETTINGS_APPROVAL_CHANGE_ITEM,
  SETTINGS_APPROVAL_CHANGE_LIST,
  SETTINGS_APPROVAL_REGION,
  SETTINGS_APPROVAL_SELECT_ALL,
  projectSettingsApproval,
  settingsApprovalPlacementBinding,
} from "./settings-approval-placements";

function bucket(visibility: Record<string, "hidden" | "pinned" | "more">): UIPlacementBucket {
  return {
    scope: "web:regular",
    region_id: SETTINGS_APPROVAL_REGION,
    entries: Object.entries(visibility).map(([id, value]) => ({
      id,
      visibility: value,
      binding: { hosts: ["web"] },
    })),
  } as unknown as UIPlacementBucket;
}

function placements(regions: UIPlacementBucket[]): PublicPlacements {
  return {
    layout: { baseline: regions, overrides: [] },
    recommendation: { baseline: regions },
  } as unknown as PublicPlacements;
}

const visible = { showChangeList: true, showSelectAll: true, showChangeItem: true };

describe("settings approval placements", () => {
  it("declares the list and both selection controls hidden by default in the typed binding", () => {
    expect(settingsApprovalPlacementBinding.region).toBe(SETTINGS_APPROVAL_REGION);
    for (const id of [SETTINGS_APPROVAL_CHANGE_LIST, SETTINGS_APPROVAL_SELECT_ALL, SETTINGS_APPROVAL_CHANGE_ITEM]) {
      expect(settingsApprovalPlacementBinding.entries[id]?.defaultVisibility).toBe("hidden");
    }
  });

  it("keeps the shipped exposure when the feed or region is absent", () => {
    expect(projectSettingsApproval(undefined, "regular")).toEqual(visible);
    expect(projectSettingsApproval(placements([]), "regular")).toEqual(visible);
  });

  it("hides each control when its adopted placement is hidden", () => {
    const feed = placements([bucket({
      [SETTINGS_APPROVAL_CHANGE_LIST]: "hidden",
      [SETTINGS_APPROVAL_SELECT_ALL]: "hidden",
      [SETTINGS_APPROVAL_CHANGE_ITEM]: "hidden",
    })]);
    expect(projectSettingsApproval(feed, "regular")).toEqual({
      showChangeList: false,
      showSelectAll: false,
      showChangeItem: false,
    });
  });

  it("projects the list, select-all and per-change entries independently", () => {
    const feed = placements([bucket({
      [SETTINGS_APPROVAL_CHANGE_LIST]: "pinned",
      [SETTINGS_APPROVAL_SELECT_ALL]: "hidden",
      [SETTINGS_APPROVAL_CHANGE_ITEM]: "more",
    })]);
    expect(projectSettingsApproval(feed, "regular")).toEqual({
      showChangeList: true,
      showSelectAll: false,
      showChangeItem: true,
    });
  });
});
