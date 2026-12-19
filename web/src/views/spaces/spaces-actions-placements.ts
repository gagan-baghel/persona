// Pure runtime projection for `core/projects.spaces-actions` (#28869 Phase 5-4).
// Reconciles the nine server-recommended Space page, Domain space, and SpaceMenu actions against
// `usePublicUIPlacements` under Option A per-client scopes (`web:regular` / `web:compact`) with zero-surprise fallback.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const PROJECTS_SPACES_ACTIONS_REGION =
  "core/projects.spaces-actions" satisfies WebUIPlacementRegionID;

export const PROJECTS_SPACE_HISTORY = "core/projects.space-history" satisfies WebUIPlacementEntryID;
export const PROJECTS_SPACE_NEW_CHAT = "core/projects.space-new-chat" satisfies WebUIPlacementEntryID;
export const PROJECTS_SPACE_REFRESH = "core/projects.space-refresh" satisfies WebUIPlacementEntryID;
export const PROJECTS_SPACE_PIN = "core/projects.space-pin" satisfies WebUIPlacementEntryID;
export const PROJECTS_SPACE_MUTE = "core/projects.space-mute" satisfies WebUIPlacementEntryID;
export const PROJECTS_SPACE_EDIT_README = "core/projects.space-edit-readme" satisfies WebUIPlacementEntryID;
export const PROJECTS_SPACE_ARCHIVE = "core/projects.space-archive" satisfies WebUIPlacementEntryID;
export const PROJECTS_SPACE_LINK_TODO = "core/projects.space-link-todo" satisfies WebUIPlacementEntryID;
export const PROJECTS_SPACE_UNLINK_TODO = "core/projects.space-unlink-todo" satisfies WebUIPlacementEntryID;

export const projectsSpacesActionsPlacementBinding = {
  region: PROJECTS_SPACES_ACTIONS_REGION,
  entries: {
    [PROJECTS_SPACE_HISTORY]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [PROJECTS_SPACE_NEW_CHAT]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [PROJECTS_SPACE_REFRESH]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [PROJECTS_SPACE_PIN]: { defaultVisibility: "more" as UIPlacementVisibility },
    [PROJECTS_SPACE_MUTE]: { defaultVisibility: "more" as UIPlacementVisibility },
    [PROJECTS_SPACE_EDIT_README]: { defaultVisibility: "more" as UIPlacementVisibility },
    [PROJECTS_SPACE_ARCHIVE]: { defaultVisibility: "more" as UIPlacementVisibility },
    [PROJECTS_SPACE_LINK_TODO]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [PROJECTS_SPACE_UNLINK_TODO]: { defaultVisibility: "more" as UIPlacementVisibility },
  },
} as const;

export type ProjectsSpacesActionsEntryID =
  keyof typeof projectsSpacesActionsPlacementBinding.entries;

const ALL_ENTRIES = Object.keys(
  projectsSpacesActionsPlacementBinding.entries,
) as ProjectsSpacesActionsEntryID[];
const KNOWN_ENTRIES = new Set<string>(ALL_ENTRIES);

const BUNDLED_PINNED: readonly ProjectsSpacesActionsEntryID[] = [
  PROJECTS_SPACE_HISTORY,
  PROJECTS_SPACE_NEW_CHAT,
  PROJECTS_SPACE_REFRESH,
  PROJECTS_SPACE_LINK_TODO,
];

const BUNDLED_MORE: readonly ProjectsSpacesActionsEntryID[] = [
  PROJECTS_SPACE_PIN,
  PROJECTS_SPACE_MUTE,
  PROJECTS_SPACE_EDIT_README,
  PROJECTS_SPACE_ARCHIVE,
  PROJECTS_SPACE_UNLINK_TODO,
];

const BUNDLED_VISIBILITY: Readonly<Record<ProjectsSpacesActionsEntryID, UIPlacementVisibility>> = {
  [PROJECTS_SPACE_HISTORY]: "pinned",
  [PROJECTS_SPACE_NEW_CHAT]: "pinned",
  [PROJECTS_SPACE_REFRESH]: "pinned",
  [PROJECTS_SPACE_PIN]: "more",
  [PROJECTS_SPACE_MUTE]: "more",
  [PROJECTS_SPACE_EDIT_README]: "more",
  [PROJECTS_SPACE_ARCHIVE]: "more",
  [PROJECTS_SPACE_LINK_TODO]: "pinned",
  [PROJECTS_SPACE_UNLINK_TODO]: "more",
};

const EMPTY_HIDDEN: ReadonlySet<ProjectsSpacesActionsEntryID> = new Set<ProjectsSpacesActionsEntryID>();

export interface ProjectedSpacesActions {
  pinned: readonly ProjectsSpacesActionsEntryID[];
  more: readonly ProjectsSpacesActionsEntryID[];
  hidden: ReadonlySet<ProjectsSpacesActionsEntryID>;
  visibility: Readonly<Record<ProjectsSpacesActionsEntryID, UIPlacementVisibility>>;
  /** All non-hidden entries in projected order. */
  activeOrder: readonly ProjectsSpacesActionsEntryID[];
  limit?: number;
}

const BUNDLED_RESULT: ProjectedSpacesActions = {
  pinned: BUNDLED_PINNED,
  more: BUNDLED_MORE,
  hidden: EMPTY_HIDDEN,
  visibility: BUNDLED_VISIBILITY,
  activeOrder: ALL_ENTRIES,
};

export function projectSpacesActions(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedSpacesActions {
  if (!placements) return BUNDLED_RESULT;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === PROJECTS_SPACES_ACTIONS_REGION);
  if (!bucket) return BUNDLED_RESULT;

  const rawPinned: ProjectsSpacesActionsEntryID[] = [];
  const rawMore: ProjectsSpacesActionsEntryID[] = [];
  const activeOrder: ProjectsSpacesActionsEntryID[] = [];
  for (const entry of bucket.entries ?? []) {
    if (!entry.binding?.hosts.includes("web") || !KNOWN_ENTRIES.has(entry.id)) continue;
    const id = entry.id as ProjectsSpacesActionsEntryID;
    if (entry.visibility === "pinned") {
      rawPinned.push(id);
      activeOrder.push(id);
    } else if (entry.visibility === "more") {
      rawMore.push(id);
      activeOrder.push(id);
    }
  }

  const cap = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const pinned = cap !== undefined ? rawPinned.slice(0, cap) : rawPinned;
  const spilled = cap !== undefined ? rawPinned.slice(cap) : [];
  const more = [...spilled, ...rawMore];

  const visibility = {} as Record<ProjectsSpacesActionsEntryID, UIPlacementVisibility>;
  const hidden = new Set<ProjectsSpacesActionsEntryID>();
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

  return { pinned, more, hidden, visibility, activeOrder, limit: bucket.limit };
}
