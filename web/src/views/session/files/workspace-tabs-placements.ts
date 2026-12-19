// Pure runtime projection for `core/files.workspace-tabs` (#28869 Phase 5-2).
// Aligns strictly with server/internal/assistant/uiplacements/uiplacementshttp/recommendation.go.
// Kept dependency-light so shell hosts such as WorktreeActions incur negligible startup cost.
import type { PublicPlacements } from "../../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../../lib/ui-placements-wire";

export const WORKSPACE_TABS_REGION = "core/files.workspace-tabs" satisfies WebUIPlacementRegionID;

export const WORKSPACE_BROWSER = "core/files.workspace-browser" satisfies WebUIPlacementEntryID;
export const WORKSPACE_GIT = "core/files.workspace-git" satisfies WebUIPlacementEntryID;
export const WORKSPACE_CHANGES = "core/files.workspace-changes" satisfies WebUIPlacementEntryID;
export const WORKSPACE_REVIEW = "core/files.workspace-review" satisfies WebUIPlacementEntryID;
export const WORKSPACE_GIT_REFRESH = "core/files.git-refresh" satisfies WebUIPlacementEntryID;
export const WORKSPACE_GIT_HISTORY = "core/files.git-history" satisfies WebUIPlacementEntryID;
export const WORKSPACE_DIFF_SCOPE = "core/files.diff-scope" satisfies WebUIPlacementEntryID;
export const WORKSPACE_DIFF_VIEW = "core/files.diff-view" satisfies WebUIPlacementEntryID;
export const WORKSPACE_REVIEW_COMMIT = "core/files.review-commit" satisfies WebUIPlacementEntryID;
export const WORKSPACE_WORKTREE_MENU = "core/files.worktree-menu" satisfies WebUIPlacementEntryID;

export const WORKSPACE_TABS_ENTRY_IDS = [
  WORKSPACE_BROWSER,
  WORKSPACE_GIT,
  WORKSPACE_CHANGES,
  WORKSPACE_REVIEW,
  WORKSPACE_GIT_REFRESH,
  WORKSPACE_GIT_HISTORY,
  WORKSPACE_DIFF_SCOPE,
  WORKSPACE_DIFF_VIEW,
  WORKSPACE_REVIEW_COMMIT,
  WORKSPACE_WORKTREE_MENU,
] as const satisfies readonly WebUIPlacementEntryID[];

export type WorkspaceTabsEntryID = (typeof WORKSPACE_TABS_ENTRY_IDS)[number];

export const WORKSPACE_TABS_DEFAULTS: Readonly<Record<WorkspaceTabsEntryID, UIPlacementVisibility>> = {
  [WORKSPACE_BROWSER]: "pinned",
  [WORKSPACE_GIT]: "pinned",
  [WORKSPACE_CHANGES]: "pinned",
  [WORKSPACE_REVIEW]: "pinned",
  [WORKSPACE_GIT_REFRESH]: "pinned",
  [WORKSPACE_GIT_HISTORY]: "pinned",
  [WORKSPACE_DIFF_SCOPE]: "pinned",
  [WORKSPACE_DIFF_VIEW]: "pinned",
  [WORKSPACE_REVIEW_COMMIT]: "pinned",
  [WORKSPACE_WORKTREE_MENU]: "more",
};

export const workspaceTabsPlacementBinding = {
  region: WORKSPACE_TABS_REGION,
  entries: WORKSPACE_TABS_DEFAULTS,
} as const;

const KNOWN_IDS = new Set<string>(WORKSPACE_TABS_ENTRY_IDS);

export interface ProjectedWorkspaceTabs {
  live: boolean;
  order: readonly WorkspaceTabsEntryID[];
  visibility: Readonly<Record<WorkspaceTabsEntryID, UIPlacementVisibility>>;
  pinned: readonly WorkspaceTabsEntryID[];
  more: readonly WorkspaceTabsEntryID[];
  hidden: ReadonlySet<WorkspaceTabsEntryID>;
  limit?: number;
}

function buildProjected(
  live: boolean,
  order: readonly WorkspaceTabsEntryID[],
  visibility: Readonly<Record<WorkspaceTabsEntryID, UIPlacementVisibility>>,
  limit?: number,
): ProjectedWorkspaceTabs {
  const pinned: WorkspaceTabsEntryID[] = [];
  const more: WorkspaceTabsEntryID[] = [];
  const hidden = new Set<WorkspaceTabsEntryID>();
  for (const id of order) {
    const vis = visibility[id];
    if (vis === "pinned") pinned.push(id);
    else if (vis === "more") more.push(id);
    else hidden.add(id);
  }
  return { live, order, visibility, pinned, more, hidden, limit };
}

const BUNDLED_FALLBACK = buildProjected(false, WORKSPACE_TABS_ENTRY_IDS, WORKSPACE_TABS_DEFAULTS);

/** Project `core/files.workspace-tabs` for the active Web form factor (`web:regular` / `web:compact`). */
export function projectWorkspaceTabs(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedWorkspaceTabs {
  if (!placements) return BUNDLED_FALLBACK;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === WORKSPACE_TABS_REGION);
  if (!bucket?.entries?.length) return BUNDLED_FALLBACK;

  const liveById = new Map<WorkspaceTabsEntryID, UIPlacementVisibility>();
  const liveOrder: WorkspaceTabsEntryID[] = [];
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility || !KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as WorkspaceTabsEntryID;
    if (!liveById.has(id)) liveOrder.push(id);
    liveById.set(id, entry.visibility);
  }
  if (!liveOrder.length) return BUNDLED_FALLBACK;

  const order: WorkspaceTabsEntryID[] = [];
  const emitted = new Set<WorkspaceTabsEntryID>();
  let cursor = 0;
  for (const id of WORKSPACE_TABS_ENTRY_IDS) {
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
  for (const id of WORKSPACE_TABS_ENTRY_IDS) {
    if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }

  const visibility: Record<WorkspaceTabsEntryID, UIPlacementVisibility> = { ...WORKSPACE_TABS_DEFAULTS };
  for (const [id, vis] of liveById) visibility[id] = vis;

  const cap = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  if (cap !== undefined) {
    let kept = 0;
    for (const id of order) {
      if (visibility[id] !== "pinned") continue;
      if (kept < cap) kept++;
      else visibility[id] = "more";
    }
  }

  return buildProjected(true, order, visibility, bucket.limit);
}
