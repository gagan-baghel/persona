// Pure runtime projection for `core/inbox.list-toolbar` (#28869 Phase 3-a3 / Phase 5-3).
// Controls visibility, ordering, and optional exposure limit for Inbox filters, search, folders, source scopes,
// history tab switcher, history refresh, and selection actions under Option A per-client scopes
// (`web:regular` / `web:compact`), while preserving unadopted pre-upgrade baselines with zero surprise.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const INBOX_LIST_TOOLBAR_REGION = "core/inbox.list-toolbar" satisfies WebUIPlacementRegionID;

export const INBOX_FILTERS = "core/inbox.filters" satisfies WebUIPlacementEntryID;
export const INBOX_SEARCH = "core/inbox.search" satisfies WebUIPlacementEntryID;
export const INBOX_FOLDERS = "core/inbox.folders" satisfies WebUIPlacementEntryID;
export const INBOX_SOURCE_SCOPES = "core/inbox.source-scopes" satisfies WebUIPlacementEntryID;
export const INBOX_HISTORY = "core/inbox.history" satisfies WebUIPlacementEntryID;
export const INBOX_HISTORY_REFRESH = "core/inbox.history-refresh" satisfies WebUIPlacementEntryID;
export const INBOX_SELECTION_ACTIONS = "core/inbox.selection-actions" satisfies WebUIPlacementEntryID;

export const inboxListToolbarPlacementBinding = {
  region: INBOX_LIST_TOOLBAR_REGION,
  entries: {
    [INBOX_FILTERS]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [INBOX_SEARCH]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [INBOX_FOLDERS]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [INBOX_SOURCE_SCOPES]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [INBOX_HISTORY]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [INBOX_HISTORY_REFRESH]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [INBOX_SELECTION_ACTIONS]: { defaultVisibility: "pinned" as UIPlacementVisibility },
  },
} as const;

export type InboxListToolbarEntryID = keyof typeof inboxListToolbarPlacementBinding.entries;
export type InboxListControlID = typeof INBOX_FILTERS | typeof INBOX_SEARCH | typeof INBOX_FOLDERS;

const KNOWN_ENTRIES = new Set<string>(Object.keys(inboxListToolbarPlacementBinding.entries));
const LIST_CONTROL_IDS = new Set<string>([INBOX_FILTERS, INBOX_SEARCH, INBOX_FOLDERS]);

const BUNDLED_VISIBLE: readonly InboxListToolbarEntryID[] = [
  INBOX_SEARCH,
  INBOX_FILTERS,
  INBOX_FOLDERS,
  INBOX_SOURCE_SCOPES,
  INBOX_HISTORY,
  INBOX_HISTORY_REFRESH,
  INBOX_SELECTION_ACTIONS,
];

const BUNDLED_LIST_ORDER: readonly InboxListControlID[] = [
  INBOX_SEARCH,
  INBOX_FILTERS,
  INBOX_FOLDERS,
];

export interface ProjectedInboxListToolbar {
  /** Adopted visible entries in projected order (capped by Limit when configured), or bundled defaults when absent. */
  visible: readonly InboxListToolbarEntryID[];
  /** Visible list-column controls (`search`, `filters`, `folders`) in projected render order. */
  listOrder: readonly InboxListControlID[];
  showFilters: boolean;
  showSearch: boolean;
  showFolders: boolean;
  showSourceScopes: boolean;
  showHistory: boolean;
  showHistoryRefresh: boolean;
  showSelectionActions: boolean;
  limit?: number;
}

const BUNDLED_FALLBACK: ProjectedInboxListToolbar = {
  visible: BUNDLED_VISIBLE,
  listOrder: BUNDLED_LIST_ORDER,
  showFilters: true,
  showSearch: true,
  showFolders: true,
  showSourceScopes: true,
  showHistory: true,
  showHistoryRefresh: true,
  showSelectionActions: true,
};

export function projectInboxListToolbar(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedInboxListToolbar {
  if (!placements) return BUNDLED_FALLBACK;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === INBOX_LIST_TOOLBAR_REGION);
  if (!bucket) return BUNDLED_FALLBACK;

  const adoptedIds = new Set<InboxListToolbarEntryID>();
  const rawVisible: InboxListToolbarEntryID[] = [];
  for (const entry of bucket.entries ?? []) {
    if (!entry.binding?.hosts.includes("web") || !KNOWN_ENTRIES.has(entry.id)) continue;
    const id = entry.id as InboxListToolbarEntryID;
    adoptedIds.add(id);
    if (entry.visibility === "pinned") {
      rawVisible.push(id);
    }
  }
  if (!adoptedIds.size) return BUNDLED_FALLBACK;

  const cap = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const visible = cap !== undefined ? rawVisible.slice(0, cap) : rawVisible;
  const visibleSet = new Set<InboxListToolbarEntryID>(visible);
  // Entries absent from an older frozen baseline keep their bundled default (`pinned`) until adopted.
  const isShown = (id: InboxListToolbarEntryID) => (adoptedIds.has(id) ? visibleSet.has(id) : true);

  const listOrder = visible.filter((id): id is InboxListControlID => LIST_CONTROL_IDS.has(id));
  for (const id of BUNDLED_LIST_ORDER) {
    if (!adoptedIds.has(id) && !listOrder.includes(id)) {
      listOrder.push(id);
    }
  }

  return {
    visible,
    listOrder,
    showFilters: isShown(INBOX_FILTERS),
    showSearch: isShown(INBOX_SEARCH),
    showFolders: isShown(INBOX_FOLDERS),
    showSourceScopes: isShown(INBOX_SOURCE_SCOPES),
    showHistory: isShown(INBOX_HISTORY),
    showHistoryRefresh: isShown(INBOX_HISTORY_REFRESH),
    showSelectionActions: isShown(INBOX_SELECTION_ACTIONS),
    limit: bucket.limit,
  };
}
