// Pure runtime projection for `core/devices.actions` (#28869 Phase 5-4).
// Kept minimal because `ConnectionPill` and `AddComputerEntry` sit on the initial Web bundle path.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const DEVICES_ACTIONS_REGION = "core/devices.actions" satisfies WebUIPlacementRegionID;

export const DEVICES_VIEW_MODE = "core/devices.view-mode" satisfies WebUIPlacementEntryID;
export const DEVICES_LOAD_DEFINITION = "core/devices.load-definition" satisfies WebUIPlacementEntryID;
export const DEVICES_ADD_COMPUTER = "core/devices.add-computer" satisfies WebUIPlacementEntryID;
export const DEVICES_COPY_SETUP = "core/devices.copy-setup" satisfies WebUIPlacementEntryID;
export const DEVICES_SHARE_SETUP = "core/devices.share-setup" satisfies WebUIPlacementEntryID;
export const DEVICES_CONNECTION_DETAILS = "core/devices.connection-details" satisfies WebUIPlacementEntryID;
export const DEVICES_PAIRED_DEVICES = "core/devices.paired-devices" satisfies WebUIPlacementEntryID;

export const devicesActionsPlacementBinding = {
  region: DEVICES_ACTIONS_REGION,
  entries: {
    [DEVICES_VIEW_MODE]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [DEVICES_LOAD_DEFINITION]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [DEVICES_ADD_COMPUTER]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [DEVICES_COPY_SETUP]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [DEVICES_SHARE_SETUP]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [DEVICES_CONNECTION_DETAILS]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [DEVICES_PAIRED_DEVICES]: { defaultVisibility: "pinned" as UIPlacementVisibility },
  },
} as const;

export type DevicesActionsEntryID = keyof typeof devicesActionsPlacementBinding.entries;

const ALL_ENTRIES = Object.keys(devicesActionsPlacementBinding.entries) as DevicesActionsEntryID[];
const KNOWN_ENTRIES = new Set<string>(ALL_ENTRIES);

const BUNDLED_VISIBILITY: Readonly<Record<DevicesActionsEntryID, UIPlacementVisibility>> = {
  [DEVICES_VIEW_MODE]: "pinned",
  [DEVICES_LOAD_DEFINITION]: "pinned",
  [DEVICES_ADD_COMPUTER]: "pinned",
  [DEVICES_COPY_SETUP]: "pinned",
  [DEVICES_SHARE_SETUP]: "pinned",
  [DEVICES_CONNECTION_DETAILS]: "pinned",
  [DEVICES_PAIRED_DEVICES]: "pinned",
};

const EMPTY_HIDDEN: ReadonlySet<DevicesActionsEntryID> = new Set<DevicesActionsEntryID>();

export interface ProjectedDevicesActions {
  pinned: readonly DevicesActionsEntryID[];
  more: readonly DevicesActionsEntryID[];
  hidden: ReadonlySet<DevicesActionsEntryID>;
  visibility: Readonly<Record<DevicesActionsEntryID, UIPlacementVisibility>>;
  limit?: number;
}

const BUNDLED_RESULT: ProjectedDevicesActions = {
  pinned: ALL_ENTRIES,
  more: [],
  hidden: EMPTY_HIDDEN,
  visibility: BUNDLED_VISIBILITY,
};

export function projectDevicesActions(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedDevicesActions {
  if (!placements) return BUNDLED_RESULT;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === DEVICES_ACTIONS_REGION);
  if (!bucket) return BUNDLED_RESULT;

  const rawPinned: DevicesActionsEntryID[] = [];
  const rawMore: DevicesActionsEntryID[] = [];
  for (const entry of bucket.entries ?? []) {
    if (!entry.binding?.hosts.includes("web") || !KNOWN_ENTRIES.has(entry.id)) continue;
    const id = entry.id as DevicesActionsEntryID;
    if (entry.visibility === "pinned") rawPinned.push(id);
    else if (entry.visibility === "more") rawMore.push(id);
  }

  const cap = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const pinned = cap !== undefined ? rawPinned.slice(0, cap) : rawPinned;
  const spilled = cap !== undefined ? rawPinned.slice(cap) : [];
  const more = [...spilled, ...rawMore];

  const visibility = {} as Record<DevicesActionsEntryID, UIPlacementVisibility>;
  const hidden = new Set<DevicesActionsEntryID>();
  for (const id of ALL_ENTRIES) {
    visibility[id] = "hidden";
    hidden.add(id);
  }
  for (const id of pinned) {
    visibility[id] = "pinned";
    hidden.delete(id);
  }
  for (const id of more) {
    visibility[id] = "more";
    hidden.delete(id);
  }

  return { pinned, more, hidden, visibility, limit: bucket.limit };
}
