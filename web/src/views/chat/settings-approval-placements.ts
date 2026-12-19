// Pure projection for individually selectable settings changes on approval cards.
// Aligns with server/internal/assistant/uiplacements/uiplacementshttp/recommendation_chat.go.
// Layouts that have not adopted this region keep the shipped approval controls. Once adopted,
// the list, select-all action and per-change checkboxes are managed as separate entries.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const SETTINGS_APPROVAL_REGION =
  "core/conversation.settings-approval" satisfies WebUIPlacementRegionID;

export const SETTINGS_APPROVAL_CHANGE_LIST =
  "core/conversation.settings-approval-change-list" satisfies WebUIPlacementEntryID;
export const SETTINGS_APPROVAL_SELECT_ALL =
  "core/conversation.settings-approval-select-all" satisfies WebUIPlacementEntryID;
export const SETTINGS_APPROVAL_CHANGE_ITEM =
  "core/conversation.settings-approval-change-item" satisfies WebUIPlacementEntryID;

export const settingsApprovalPlacementBinding = {
  region: SETTINGS_APPROVAL_REGION,
  entries: {
    [SETTINGS_APPROVAL_CHANGE_LIST]: { defaultVisibility: "hidden" as UIPlacementVisibility },
    [SETTINGS_APPROVAL_SELECT_ALL]: { defaultVisibility: "hidden" as UIPlacementVisibility },
    [SETTINGS_APPROVAL_CHANGE_ITEM]: { defaultVisibility: "hidden" as UIPlacementVisibility },
  },
} as const;

export interface ProjectedSettingsApproval {
  showChangeList: boolean;
  showSelectAll: boolean;
  showChangeItem: boolean;
}

const LEGACY_SETTINGS_APPROVAL: ProjectedSettingsApproval = {
  showChangeList: true,
  showSelectAll: true,
  showChangeItem: true,
};

/** Resolve the itemized approval controls for the active Web form factor. */
export function projectSettingsApproval(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedSettingsApproval {
  if (!placements) return LEGACY_SETTINGS_APPROVAL;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === SETTINGS_APPROVAL_REGION);
  if (!bucket) return LEGACY_SETTINGS_APPROVAL;
  const visibility = new Map<string, UIPlacementVisibility>();
  for (const entry of bucket.entries ?? []) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility) continue;
    visibility.set(entry.id, entry.visibility);
  }
  return {
    showChangeList: visibility.get(SETTINGS_APPROVAL_CHANGE_LIST) !== "hidden",
    showSelectAll: visibility.get(SETTINGS_APPROVAL_SELECT_ALL) !== "hidden",
    showChangeItem: visibility.get(SETTINGS_APPROVAL_CHANGE_ITEM) !== "hidden",
  };
}
