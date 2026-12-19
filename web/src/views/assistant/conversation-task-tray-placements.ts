// Pure runtime projection for `core/conversation.task-tray` (#28869 Phase 8-2).
// Projects both visibility and display order across the composer-top assistant task tray capsules.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const CONVERSATION_TASK_TRAY_REGION = "core/conversation.task-tray" satisfies WebUIPlacementRegionID;

export const CONVERSATION_TASK_TRAY_BAR = "core/conversation.task-tray-bar" satisfies WebUIPlacementEntryID;
export const CONVERSATION_TASK_TRAY_NEEDS = "core/conversation.task-tray-needs" satisfies WebUIPlacementEntryID;
export const CONVERSATION_TASK_TRAY_RUNNING = "core/conversation.task-tray-running" satisfies WebUIPlacementEntryID;
export const CONVERSATION_TASK_TRAY_VERIFY = "core/conversation.task-tray-verify" satisfies WebUIPlacementEntryID;
export const CONVERSATION_TASK_TRAY_PARKED = "core/conversation.task-tray-parked" satisfies WebUIPlacementEntryID;
export const CONVERSATION_TASK_TRAY_REVIEW = "core/conversation.task-tray-review" satisfies WebUIPlacementEntryID;
export const CONVERSATION_TASK_TRAY_FINISHED = "core/conversation.task-tray-finished" satisfies WebUIPlacementEntryID;
export const CONVERSATION_TASK_TRAY_WRAPUP = "core/conversation.task-tray-wrapup" satisfies WebUIPlacementEntryID;
export const CONVERSATION_TASK_TRAY_SUMMARY = "core/conversation.task-tray-summary" satisfies WebUIPlacementEntryID;

export const conversationTaskTrayPlacementBinding = {
  region: CONVERSATION_TASK_TRAY_REGION,
  entries: {
    [CONVERSATION_TASK_TRAY_BAR]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [CONVERSATION_TASK_TRAY_NEEDS]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [CONVERSATION_TASK_TRAY_RUNNING]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [CONVERSATION_TASK_TRAY_VERIFY]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [CONVERSATION_TASK_TRAY_PARKED]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [CONVERSATION_TASK_TRAY_REVIEW]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [CONVERSATION_TASK_TRAY_FINISHED]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [CONVERSATION_TASK_TRAY_WRAPUP]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [CONVERSATION_TASK_TRAY_SUMMARY]: { defaultVisibility: "pinned" as UIPlacementVisibility },
  },
} as const;

export type ConversationTaskTrayEntryID = keyof typeof conversationTaskTrayPlacementBinding.entries;
export type TaskTrayCapsuleKey = "needs" | "running" | "verify" | "parked" | "review" | "finished" | "wrapup" | "summary";

const CAPSULE_TO_ID: Readonly<Record<TaskTrayCapsuleKey, ConversationTaskTrayEntryID>> = {
  needs: CONVERSATION_TASK_TRAY_NEEDS,
  running: CONVERSATION_TASK_TRAY_RUNNING,
  verify: CONVERSATION_TASK_TRAY_VERIFY,
  parked: CONVERSATION_TASK_TRAY_PARKED,
  review: CONVERSATION_TASK_TRAY_REVIEW,
  finished: CONVERSATION_TASK_TRAY_FINISHED,
  wrapup: CONVERSATION_TASK_TRAY_WRAPUP,
  summary: CONVERSATION_TASK_TRAY_SUMMARY,
};

const ID_TO_CAPSULE: Readonly<Record<string, TaskTrayCapsuleKey>> = {
  [CONVERSATION_TASK_TRAY_NEEDS]: "needs",
  [CONVERSATION_TASK_TRAY_RUNNING]: "running",
  [CONVERSATION_TASK_TRAY_VERIFY]: "verify",
  [CONVERSATION_TASK_TRAY_PARKED]: "parked",
  [CONVERSATION_TASK_TRAY_REVIEW]: "review",
  [CONVERSATION_TASK_TRAY_FINISHED]: "finished",
  [CONVERSATION_TASK_TRAY_WRAPUP]: "wrapup",
  [CONVERSATION_TASK_TRAY_SUMMARY]: "summary",
};

const BUNDLED_CAPSULE_ORDER: readonly TaskTrayCapsuleKey[] = [
  "needs",
  "running",
  "verify",
  "parked",
  "review",
  "finished",
  "wrapup",
  "summary",
];

export interface ProjectedConversationTaskTray {
  showBar: boolean;
  /** Visible task-tray capsules in projected display order (empty when `showBar` is false). */
  capsuleOrder: readonly TaskTrayCapsuleKey[];
}

export const DEFAULT_CONVERSATION_TASK_TRAY: ProjectedConversationTaskTray = {
  showBar: true,
  capsuleOrder: BUNDLED_CAPSULE_ORDER,
};

export function projectConversationTaskTray(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedConversationTaskTray {
  if (!placements) return DEFAULT_CONVERSATION_TASK_TRAY;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === CONVERSATION_TASK_TRAY_REGION);
  if (!bucket?.entries?.length) return DEFAULT_CONVERSATION_TASK_TRAY;

  const visById = new Map<string, UIPlacementVisibility>();
  const presentCapsules: TaskTrayCapsuleKey[] = [];
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility) continue;
    visById.set(entry.id, entry.visibility);
    const capsule = ID_TO_CAPSULE[entry.id];
    if (capsule) presentCapsules.push(capsule);
  }

  const showBar = visById.get(CONVERSATION_TASK_TRAY_BAR) !== "hidden";
  if (!showBar) return { showBar: false, capsuleOrder: [] };

  const capsuleOrder: TaskTrayCapsuleKey[] = [];
  const emitted = new Set<TaskTrayCapsuleKey>();
  let cursor = 0;
  for (const key of BUNDLED_CAPSULE_ORDER) {
    const id = CAPSULE_TO_ID[key];
    if (visById.has(id)) {
      while (cursor < presentCapsules.length) {
        const nextKey = presentCapsules[cursor++]!;
        if (emitted.has(nextKey)) continue;
        emitted.add(nextKey);
        if (visById.get(CAPSULE_TO_ID[nextKey]) !== "hidden") capsuleOrder.push(nextKey);
        break;
      }
    } else if (!emitted.has(key)) {
      emitted.add(key);
      capsuleOrder.push(key);
    }
  }
  for (const nextKey of presentCapsules) {
    if (!emitted.has(nextKey)) {
      emitted.add(nextKey);
      if (visById.get(CAPSULE_TO_ID[nextKey]) !== "hidden") capsuleOrder.push(nextKey);
    }
  }

  return { showBar: true, capsuleOrder };
}
