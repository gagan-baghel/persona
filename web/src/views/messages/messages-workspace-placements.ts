// Pure runtime projection for `core/messages.workspace-toolbar` (#28869 Phase 5-4).
// Reconciles the six server-recommended Messages header and collaboration thread controls against
// `usePublicUIPlacements` under Option A per-client scopes (`web:regular` / `web:compact`) with zero-surprise fallback.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const MESSAGES_WORKSPACE_TOOLBAR_REGION =
  "core/messages.workspace-toolbar" satisfies WebUIPlacementRegionID;

export const MESSAGES_PIN = "core/messages.pin" satisfies WebUIPlacementEntryID;
export const MESSAGES_REFRESH = "core/messages.refresh" satisfies WebUIPlacementEntryID;
export const MESSAGES_NEW_COLLABORATION = "core/messages.new-collaboration" satisfies WebUIPlacementEntryID;
export const MESSAGES_SETTINGS = "core/messages.settings" satisfies WebUIPlacementEntryID;
export const MESSAGES_COLLABORATION_MENTIONS =
  "core/messages.collaboration-mentions" satisfies WebUIPlacementEntryID;
export const MESSAGES_COLLABORATION_QUARANTINE =
  "core/messages.collaboration-quarantine" satisfies WebUIPlacementEntryID;

export const messagesWorkspaceToolbarPlacementBinding = {
  region: MESSAGES_WORKSPACE_TOOLBAR_REGION,
  entries: {
    [MESSAGES_PIN]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [MESSAGES_REFRESH]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [MESSAGES_NEW_COLLABORATION]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [MESSAGES_SETTINGS]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [MESSAGES_COLLABORATION_MENTIONS]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [MESSAGES_COLLABORATION_QUARANTINE]: { defaultVisibility: "pinned" as UIPlacementVisibility },
  },
} as const;

export type MessagesWorkspaceToolbarEntryID =
  keyof typeof messagesWorkspaceToolbarPlacementBinding.entries;

export type MessagesHeaderActionID =
  | typeof MESSAGES_PIN
  | typeof MESSAGES_REFRESH
  | typeof MESSAGES_NEW_COLLABORATION
  | typeof MESSAGES_SETTINGS;

const ALL_ENTRIES = Object.keys(
  messagesWorkspaceToolbarPlacementBinding.entries,
) as MessagesWorkspaceToolbarEntryID[];
const KNOWN_ENTRIES = new Set<string>(ALL_ENTRIES);
const HEADER_SET = new Set<string>([
  MESSAGES_PIN,
  MESSAGES_REFRESH,
  MESSAGES_NEW_COLLABORATION,
  MESSAGES_SETTINGS,
]);

const BUNDLED_HEADER_PINNED: readonly MessagesHeaderActionID[] = [
  MESSAGES_PIN,
  MESSAGES_REFRESH,
  MESSAGES_NEW_COLLABORATION,
  MESSAGES_SETTINGS,
];

const BUNDLED_VISIBILITY: Readonly<Record<MessagesWorkspaceToolbarEntryID, UIPlacementVisibility>> = {
  [MESSAGES_PIN]: "pinned",
  [MESSAGES_REFRESH]: "pinned",
  [MESSAGES_NEW_COLLABORATION]: "pinned",
  [MESSAGES_SETTINGS]: "pinned",
  [MESSAGES_COLLABORATION_MENTIONS]: "pinned",
  [MESSAGES_COLLABORATION_QUARANTINE]: "pinned",
};

const EMPTY_HIDDEN: ReadonlySet<MessagesWorkspaceToolbarEntryID> = new Set<MessagesWorkspaceToolbarEntryID>();

export interface ProjectedMessagesWorkspaceToolbar {
  pinned: readonly MessagesWorkspaceToolbarEntryID[];
  more: readonly MessagesWorkspaceToolbarEntryID[];
  hidden: ReadonlySet<MessagesWorkspaceToolbarEntryID>;
  visibility: Readonly<Record<MessagesWorkspaceToolbarEntryID, UIPlacementVisibility>>;
  headerPinned: readonly MessagesHeaderActionID[];
  headerMore: readonly MessagesHeaderActionID[];
  limit?: number;
}

const BUNDLED_RESULT: ProjectedMessagesWorkspaceToolbar = {
  pinned: ALL_ENTRIES,
  more: [],
  hidden: EMPTY_HIDDEN,
  visibility: BUNDLED_VISIBILITY,
  headerPinned: BUNDLED_HEADER_PINNED,
  headerMore: [],
};

export function projectMessagesWorkspaceToolbar(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedMessagesWorkspaceToolbar {
  if (!placements) return BUNDLED_RESULT;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === MESSAGES_WORKSPACE_TOOLBAR_REGION);
  if (!bucket) return BUNDLED_RESULT;

  const rawPinned: MessagesWorkspaceToolbarEntryID[] = [];
  const rawMore: MessagesWorkspaceToolbarEntryID[] = [];
  for (const entry of bucket.entries ?? []) {
    if (!entry.binding?.hosts.includes("web") || !KNOWN_ENTRIES.has(entry.id)) continue;
    const id = entry.id as MessagesWorkspaceToolbarEntryID;
    if (entry.visibility === "pinned") rawPinned.push(id);
    else if (entry.visibility === "more") rawMore.push(id);
  }

  const cap = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const pinned = cap !== undefined ? rawPinned.slice(0, cap) : rawPinned;
  const spilled = cap !== undefined ? rawPinned.slice(cap) : [];
  const more = [...spilled, ...rawMore];

  const visibility = {} as Record<MessagesWorkspaceToolbarEntryID, UIPlacementVisibility>;
  const hidden = new Set<MessagesWorkspaceToolbarEntryID>();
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

  return {
    pinned,
    more,
    hidden,
    visibility,
    headerPinned: pinned.filter((id): id is MessagesHeaderActionID => HEADER_SET.has(id)),
    headerMore: more.filter((id): id is MessagesHeaderActionID => HEADER_SET.has(id)),
    limit: bucket.limit,
  };
}
