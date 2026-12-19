// Pure runtime projection for `core/agents.worktree-actions` (#28869 Phase 5-1).
// Aligns strictly with server/internal/assistant/uiplacements/uiplacementshttp/recommendation.go.
// Preserves informational status notes and legacy menu layout 1:1 on older Hubs.
import type { PublicPlacements } from "../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../lib/ui-placements-registry";
import { uIPlacementRegionID, type UIPlacementVisibility } from "../lib/ui-placements-wire";
import type { MenuItem } from "../ui/menu-model";

export const WORKTREE_ACTIONS_REGION = uIPlacementRegionID("core/agents.worktree-actions" satisfies WebUIPlacementRegionID);

export const WORKTREE_OPEN = "core/agents.worktree-open" satisfies WebUIPlacementEntryID;
export const WORKTREE_NEW_AGENT = "core/agents.worktree-new-agent" satisfies WebUIPlacementEntryID;
export const WORKTREE_NEW_CHILD = "core/agents.worktree-new-child" satisfies WebUIPlacementEntryID;
export const WORKTREE_RENAME = "core/agents.worktree-rename" satisfies WebUIPlacementEntryID;
export const WORKTREE_COPY_NAME = "core/agents.worktree-copy-name" satisfies WebUIPlacementEntryID;
export const WORKTREE_COPY_PATH = "core/agents.worktree-copy-path" satisfies WebUIPlacementEntryID;
export const WORKTREE_PARENT = "core/agents.worktree-parent" satisfies WebUIPlacementEntryID;
export const WORKTREE_CLOSE = "core/agents.worktree-close" satisfies WebUIPlacementEntryID;
export const WORKTREE_DELETE = "core/agents.worktree-delete" satisfies WebUIPlacementEntryID;
export const WORKTREE_CLOSE_SPACE = "core/agents.worktree-close-space" satisfies WebUIPlacementEntryID;

export const WORKTREE_ACTIONS_ENTRY_IDS = [
  WORKTREE_OPEN,
  WORKTREE_NEW_AGENT,
  WORKTREE_NEW_CHILD,
  WORKTREE_RENAME,
  WORKTREE_COPY_NAME,
  WORKTREE_COPY_PATH,
  WORKTREE_PARENT,
  WORKTREE_CLOSE,
  WORKTREE_DELETE,
  WORKTREE_CLOSE_SPACE,
] as const satisfies readonly WebUIPlacementEntryID[];

export type WorktreeActionEntryID = (typeof WORKTREE_ACTIONS_ENTRY_IDS)[number];

export const WORKTREE_ACTIONS_DEFAULTS: Readonly<Record<WorktreeActionEntryID, UIPlacementVisibility>> = {
  [WORKTREE_OPEN]: "more",
  [WORKTREE_NEW_AGENT]: "more",
  [WORKTREE_NEW_CHILD]: "more",
  [WORKTREE_RENAME]: "more",
  [WORKTREE_COPY_NAME]: "more",
  [WORKTREE_COPY_PATH]: "more",
  [WORKTREE_PARENT]: "more",
  [WORKTREE_CLOSE]: "more",
  [WORKTREE_DELETE]: "more",
  [WORKTREE_CLOSE_SPACE]: "more",
};

export const worktreeActionsPlacementBinding = {
  region: "core/agents.worktree-actions" satisfies WebUIPlacementRegionID,
  entries: WORKTREE_ACTIONS_DEFAULTS,
} as const;

export const WORKTREE_MENU_KEY_TO_ID: Readonly<Record<string, WorktreeActionEntryID>> = {
  open: WORKTREE_OPEN,
  "new-agent": WORKTREE_NEW_AGENT,
  child: WORKTREE_NEW_CHILD,
  rename: WORKTREE_RENAME,
  "copy-name": WORKTREE_COPY_NAME,
  "copy-path": WORKTREE_COPY_PATH,
  parent: WORKTREE_PARENT,
  close: WORKTREE_CLOSE,
  delete: WORKTREE_DELETE,
  "close-space": WORKTREE_CLOSE_SPACE,
};

const KNOWN_IDS = new Set<string>(WORKTREE_ACTIONS_ENTRY_IDS);

export interface ProjectedWorktreeActions {
  live: boolean;
  visibility: Readonly<Record<WorktreeActionEntryID, UIPlacementVisibility>>;
  order: readonly WorktreeActionEntryID[];
  visibleOrder: readonly WorktreeActionEntryID[];
  pinned: readonly WorktreeActionEntryID[];
  more: readonly WorktreeActionEntryID[];
}

const BUNDLED_FALLBACK: ProjectedWorktreeActions = {
  live: false,
  visibility: WORKTREE_ACTIONS_DEFAULTS,
  order: WORKTREE_ACTIONS_ENTRY_IDS,
  visibleOrder: WORKTREE_ACTIONS_ENTRY_IDS,
  pinned: [],
  more: WORKTREE_ACTIONS_ENTRY_IDS,
};

export function projectWorktreeActions(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedWorktreeActions {
  if (!placements) return BUNDLED_FALLBACK;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === WORKTREE_ACTIONS_REGION);
  if (!bucket?.entries?.length) return BUNDLED_FALLBACK;

  const liveById = new Map<WorktreeActionEntryID, UIPlacementVisibility>();
  const liveOrder: WorktreeActionEntryID[] = [];
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility) continue;
    if (!KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as WorktreeActionEntryID;
    if (!liveById.has(id)) liveOrder.push(id);
    liveById.set(id, entry.visibility);
  }
  if (!liveOrder.length) return BUNDLED_FALLBACK;

  const order: WorktreeActionEntryID[] = [];
  const emitted = new Set<WorktreeActionEntryID>();
  let cursor = 0;
  for (const id of WORKTREE_ACTIONS_ENTRY_IDS) {
    if (liveById.has(id)) {
      while (cursor < liveOrder.length) {
        const nextId = liveOrder[cursor++]!;
        if (emitted.has(nextId)) continue;
        order.push(nextId);
        emitted.add(nextId);
        break;
      }
    } else if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }
  for (const id of WORKTREE_ACTIONS_ENTRY_IDS) {
    if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }

  const visibility: Record<WorktreeActionEntryID, UIPlacementVisibility> = { ...WORKTREE_ACTIONS_DEFAULTS };
  for (const [id, vis] of liveById) visibility[id] = vis;

  const limit = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const pinned: WorktreeActionEntryID[] = [];
  const spilled: WorktreeActionEntryID[] = [];
  const explicitMore: WorktreeActionEntryID[] = [];
  for (const id of order) {
    const vis = visibility[id];
    if (vis === "pinned") {
      if (limit === undefined || pinned.length < limit) {
        pinned.push(id);
      } else {
        visibility[id] = "more";
        spilled.push(id);
      }
    } else if (vis === "more") {
      explicitMore.push(id);
    }
  }
  const more = [...spilled, ...explicitMore];

  return {
    live: true,
    visibility,
    order,
    visibleOrder: [...pinned, ...more],
    pinned,
    more,
  };
}

/** Filter and order governed worktree menu actions while preserving status note rows at the bottom. */
export function applyWorktreeActionsPlacements(items: readonly MenuItem[], projected: ProjectedWorktreeActions): MenuItem[] {
  if (!projected.live) return [...items];
  const governed = new Map<WorktreeActionEntryID, MenuItem>();
  const notes: MenuItem[] = [];

  for (const item of items) {
    const id = WORKTREE_MENU_KEY_TO_ID[item.key];
    if (id) governed.set(id, item);
    else notes.push(item);
  }

  const ordered: MenuItem[] = [];
  for (const id of projected.visibleOrder) {
    const item = governed.get(id);
    if (item) ordered.push(item);
  }

  const combined = [...ordered, ...notes];
  return combined.map((item, idx) => (idx === 0 && item.divider ? { ...item, divider: false } : item));
}
