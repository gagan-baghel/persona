// Pure runtime projection for `core/agents.history-actions` (#28869 Phase 5-1).
// Aligns strictly with server/internal/assistant/uiplacements/uiplacementshttp/recommendation.go.
// Preserves host-protected navigation, open/view, retry, and pagination paths on History, Archives, and Compare Runs.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import { uIPlacementRegionID, type UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const AGENTS_HISTORY_REGION = uIPlacementRegionID("core/agents.history-actions" satisfies WebUIPlacementRegionID);

export const AGENTS_HISTORY_FILTER = "core/agents.history-filter" satisfies WebUIPlacementEntryID;
export const AGENTS_HISTORY_RESUME = "core/agents.history-resume" satisfies WebUIPlacementEntryID;
export const AGENTS_HISTORY_REFRESH = "core/agents.history-refresh" satisfies WebUIPlacementEntryID;
export const AGENTS_HISTORY_RESTORE = "core/agents.history-restore" satisfies WebUIPlacementEntryID;
export const AGENTS_HISTORY_COMPARE_RUNS = "core/agents.history-compare-runs" satisfies WebUIPlacementEntryID;

export const AGENTS_HISTORY_ENTRY_IDS = [
  AGENTS_HISTORY_FILTER,
  AGENTS_HISTORY_RESUME,
  AGENTS_HISTORY_REFRESH,
  AGENTS_HISTORY_RESTORE,
  AGENTS_HISTORY_COMPARE_RUNS,
] as const satisfies readonly WebUIPlacementEntryID[];

export type AgentsHistoryEntryID = (typeof AGENTS_HISTORY_ENTRY_IDS)[number];

export const AGENTS_HISTORY_DEFAULTS: Readonly<Record<AgentsHistoryEntryID, UIPlacementVisibility>> = {
  [AGENTS_HISTORY_FILTER]: "pinned",
  [AGENTS_HISTORY_RESUME]: "pinned",
  [AGENTS_HISTORY_REFRESH]: "pinned",
  [AGENTS_HISTORY_RESTORE]: "pinned",
  [AGENTS_HISTORY_COMPARE_RUNS]: "more",
};

export const agentsHistoryPlacementBinding = {
  region: "core/agents.history-actions" satisfies WebUIPlacementRegionID,
  entries: AGENTS_HISTORY_DEFAULTS,
} as const;

const KNOWN_IDS = new Set<string>(AGENTS_HISTORY_ENTRY_IDS);

export interface ProjectedAgentsHistory {
  live: boolean;
  visibility: Readonly<Record<AgentsHistoryEntryID, UIPlacementVisibility>>;
  order: readonly AgentsHistoryEntryID[];
  showFilter: boolean;
  showResume: boolean;
  showRefresh: boolean;
  showRestore: boolean;
  showCompareRuns: boolean;
}

const BUNDLED_FALLBACK: ProjectedAgentsHistory = {
  live: false,
  visibility: AGENTS_HISTORY_DEFAULTS,
  order: AGENTS_HISTORY_ENTRY_IDS,
  showFilter: true,
  showResume: true,
  showRefresh: true,
  showRestore: true,
  showCompareRuns: true,
};

export function projectAgentsHistory(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedAgentsHistory {
  if (!placements) return BUNDLED_FALLBACK;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === AGENTS_HISTORY_REGION);
  if (!bucket?.entries?.length) return BUNDLED_FALLBACK;

  const liveById = new Map<AgentsHistoryEntryID, UIPlacementVisibility>();
  const liveOrder: AgentsHistoryEntryID[] = [];
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility) continue;
    if (!KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as AgentsHistoryEntryID;
    if (!liveById.has(id)) liveOrder.push(id);
    liveById.set(id, entry.visibility);
  }
  if (!liveOrder.length) return BUNDLED_FALLBACK;

  const order: AgentsHistoryEntryID[] = [];
  const emitted = new Set<AgentsHistoryEntryID>();
  let cursor = 0;
  for (const id of AGENTS_HISTORY_ENTRY_IDS) {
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
  for (const id of AGENTS_HISTORY_ENTRY_IDS) {
    if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }

  const visibility: Record<AgentsHistoryEntryID, UIPlacementVisibility> = { ...AGENTS_HISTORY_DEFAULTS };
  for (const [id, vis] of liveById) visibility[id] = vis;

  const limit = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  if (limit !== undefined) {
    let kept = 0;
    for (const id of order) {
      if (visibility[id] !== "pinned") continue;
      if (kept < limit) kept++;
      else visibility[id] = "more";
    }
  }

  return {
    live: true,
    visibility,
    order,
    showFilter: visibility[AGENTS_HISTORY_FILTER] !== "hidden",
    showResume: visibility[AGENTS_HISTORY_RESUME] !== "hidden",
    showRefresh: visibility[AGENTS_HISTORY_REFRESH] !== "hidden",
    showRestore: visibility[AGENTS_HISTORY_RESTORE] !== "hidden",
    showCompareRuns: visibility[AGENTS_HISTORY_COMPARE_RUNS] !== "hidden",
  };
}
