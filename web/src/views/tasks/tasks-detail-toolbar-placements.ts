// Web task detail uses the same ordered projection for Core and contributed header actions.
import { effectiveUIPlacements, orderPlacementGroup } from "../../lib/ui-placements-effective";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const TASKS_DETAIL_TOOLBAR_REGION = "core/tasks.detail-toolbar" satisfies WebUIPlacementRegionID;

export const TASKS_DONE_CHECK = "core/tasks.done-check" satisfies WebUIPlacementEntryID;
export const TASKS_QUIET = "core/tasks.quiet" satisfies WebUIPlacementEntryID;
export const TASKS_REFRESH = "core/tasks.refresh" satisfies WebUIPlacementEntryID;
export const TASKS_DELETE = "core/tasks.delete" satisfies WebUIPlacementEntryID;
export const TASKS_OPEN_DELIVERABLES = "core/tasks.open-deliverables" satisfies WebUIPlacementEntryID;
export const TASKS_HANDOFF = "core/tasks.handoff" satisfies WebUIPlacementEntryID;
export const TASKS_WATCH_INFO = "core/tasks.watch-info" satisfies WebUIPlacementEntryID;
export const TASKS_ROLE_PIPELINE = "core/tasks.role-pipeline" satisfies WebUIPlacementEntryID;

export const RELEASED_TASK_DETAIL_TOOL_IDS = [
  "core/tasks.split", "core/tasks.merge", "core/tasks.parent", "core/tasks.subtask", "core/tasks.trace",
] as const satisfies readonly WebUIPlacementEntryID[];

const RELEASED_MENU_IDS = [
  ...RELEASED_TASK_DETAIL_TOOL_IDS, "core/tasks.add-gate", "core/tasks.add-decision", "core/tasks.external-run",
] as const satisfies readonly WebUIPlacementEntryID[];

export const tasksDetailToolbarPlacementBinding = {
  region: TASKS_DETAIL_TOOLBAR_REGION,
  entries: {
    "core/tasks.split": { defaultVisibility: "hidden" },
    "core/tasks.merge": { defaultVisibility: "hidden" },
    "core/tasks.parent": { defaultVisibility: "hidden" },
    "core/tasks.subtask": { defaultVisibility: "hidden" },
    "core/tasks.trace": { defaultVisibility: "hidden" },
    "core/tasks.add-gate": { defaultVisibility: "hidden" },
    "core/tasks.add-decision": { defaultVisibility: "hidden" },
    "core/tasks.external-run": { defaultVisibility: "hidden" },
    [TASKS_DONE_CHECK]: { defaultVisibility: "more" as UIPlacementVisibility },
    [TASKS_QUIET]: { defaultVisibility: "more" as UIPlacementVisibility },
    [TASKS_REFRESH]: { defaultVisibility: "more" as UIPlacementVisibility },
    [TASKS_DELETE]: { defaultVisibility: "more" as UIPlacementVisibility },
    [TASKS_OPEN_DELIVERABLES]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [TASKS_HANDOFF]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [TASKS_WATCH_INFO]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [TASKS_ROLE_PIPELINE]: { defaultVisibility: "hidden" as UIPlacementVisibility },
  },
} as const;

export type TasksDetailToolbarEntryID = keyof typeof tasksDetailToolbarPlacementBinding.entries;
export type TasksDetailHeaderActionID = Exclude<TasksDetailToolbarEntryID, typeof TASKS_OPEN_DELIVERABLES | typeof TASKS_WATCH_INFO>;

export const TASKS_DETAIL_TOOLBAR_ENTRY_IDS = Object.keys(tasksDetailToolbarPlacementBinding.entries) as TasksDetailToolbarEntryID[];
const KNOWN_IDS = new Set<string>(TASKS_DETAIL_TOOLBAR_ENTRY_IDS);

export interface ProjectedTasksDetailToolbar {
  /** Header actions rendered directly in the sticky detail bar, in projected order. */
  pinnedHeader: readonly TasksDetailHeaderActionID[];
  /** Header actions tucked inside the ⋯ overflow menu, in projected order. */
  moreHeader: readonly TasksDetailHeaderActionID[];
  /** Effective visibility for every registered entry in `core/tasks.detail-toolbar`. */
  visibility: Readonly<Record<TasksDetailToolbarEntryID, UIPlacementVisibility>>;
  /** Whether task deliverables sections (`TaskDeliverables`) are visible. */
  showDeliverables: boolean;
  /** Whether command watch controls (`TaskWatchInfo`) are visible. */
  showWatchInfo: boolean;
  limit?: number;
}

// Keep shipped menu rows where they were until the user accepts a placement.
// New IDs outside this set always use their declared default.
const BUNDLED_VISIBILITY = Object.fromEntries(
  Object.entries(tasksDetailToolbarPlacementBinding.entries).map(([id, entry]) => [id, entry.defaultVisibility]),
) as Record<TasksDetailToolbarEntryID, UIPlacementVisibility>;
for (const id of RELEASED_MENU_IDS) BUNDLED_VISIBILITY[id] = "more";

export function projectTasksDetailToolbar(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedTasksDetailToolbar {
  const bucket = effectiveUIPlacements(placements, webUIPlacementScope(formFactor))
    .find(item => item.region_id === TASKS_DETAIL_TOOLBAR_REGION);
  const visibility = { ...BUNDLED_VISIBILITY };
  const adopted = new Set<TasksDetailToolbarEntryID>();
  for (const entry of bucket?.entries ?? []) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility || !KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as TasksDetailToolbarEntryID;
    adopted.add(id);
    visibility[id] = entry.visibility;
  }

  const order = orderPlacementGroup(TASKS_DETAIL_TOOLBAR_ENTRY_IDS, adopted);
  const cap = bucket?.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const pinnedHeader: TasksDetailHeaderActionID[] = [];
  const spilledHeader: TasksDetailHeaderActionID[] = [];
  const explicitMoreHeader: TasksDetailHeaderActionID[] = [];

  for (const id of order) {
    if (id === TASKS_OPEN_DELIVERABLES || id === TASKS_WATCH_INFO) continue;
    const vis = visibility[id];
    if (vis === "pinned") {
      if (cap === undefined || pinnedHeader.length < cap) {
        pinnedHeader.push(id);
      } else {
        visibility[id] = "more";
        spilledHeader.push(id);
      }
    } else if (vis === "more") {
      explicitMoreHeader.push(id);
    }
  }

  return {
    pinnedHeader,
    moreHeader: [...spilledHeader, ...explicitMoreHeader],
    visibility,
    showDeliverables: visibility[TASKS_OPEN_DELIVERABLES] !== "hidden",
    showWatchInfo: visibility[TASKS_WATCH_INFO] !== "hidden",
    limit: bucket?.limit,
  };
}
