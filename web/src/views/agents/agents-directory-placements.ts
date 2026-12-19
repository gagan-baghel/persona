// Pure runtime projection for `core/agents.directory-actions` (#28869 Phase 5-1).
// Aligns strictly with server/internal/assistant/uiplacements/uiplacementshttp/recommendation.go.
// Preserves legacy desktop/phone layout 1:1 when no Hub snapshot is loaded or the region is unadopted.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, scopeLayers, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import { uIPlacementRegionID, type UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const AGENTS_DIRECTORY_REGION = uIPlacementRegionID("core/agents.directory-actions" satisfies WebUIPlacementRegionID);

export const AGENTS_DIR_SEARCH = "core/agents.directory-search" satisfies WebUIPlacementEntryID;
export const AGENTS_DIR_FILTERS = "core/agents.directory-filters" satisfies WebUIPlacementEntryID;
export const AGENTS_DIR_GROUPING = "core/agents.directory-grouping" satisfies WebUIPlacementEntryID;
export const AGENTS_DIR_SORT = "core/agents.directory-sort" satisfies WebUIPlacementEntryID;
export const AGENTS_DIR_STYLE = "core/agents.directory-style" satisfies WebUIPlacementEntryID;
export const AGENTS_DIR_NEW_AGENT = "core/agents.directory-new-agent" satisfies WebUIPlacementEntryID;
export const AGENTS_DIR_NEW_TERMINAL = "core/agents.directory-new-terminal" satisfies WebUIPlacementEntryID;
export const AGENTS_DIR_SHELL = "core/agents.directory-shell" satisfies WebUIPlacementEntryID;
export const AGENTS_DIR_TERMINAL_HISTORY = "core/agents.directory-terminal-history" satisfies WebUIPlacementEntryID;
export const AGENTS_DIR_NEW_IN_GROUP = "core/agents.directory-new-in-group" satisfies WebUIPlacementEntryID;
export const AGENTS_DIR_GROUP_ACTIONS = "core/agents.directory-group-actions" satisfies WebUIPlacementEntryID;

export const AGENTS_DIRECTORY_ENTRY_IDS = [
  AGENTS_DIR_SEARCH,
  AGENTS_DIR_FILTERS,
  AGENTS_DIR_GROUPING,
  AGENTS_DIR_SORT,
  AGENTS_DIR_STYLE,
  AGENTS_DIR_NEW_AGENT,
  AGENTS_DIR_NEW_TERMINAL,
  AGENTS_DIR_SHELL,
  AGENTS_DIR_TERMINAL_HISTORY,
  AGENTS_DIR_NEW_IN_GROUP,
  AGENTS_DIR_GROUP_ACTIONS,
] as const satisfies readonly WebUIPlacementEntryID[];

export type AgentsDirectoryEntryID = (typeof AGENTS_DIRECTORY_ENTRY_IDS)[number];

export type AgentsDirectoryAddEntryID =
  | typeof AGENTS_DIR_NEW_AGENT
  | typeof AGENTS_DIR_NEW_TERMINAL
  | typeof AGENTS_DIR_SHELL;

export type AgentsDirectoryToolbarEntryID =
  | typeof AGENTS_DIR_TERMINAL_HISTORY
  | typeof AGENTS_DIR_NEW_AGENT
  | typeof AGENTS_DIR_NEW_TERMINAL
  | typeof AGENTS_DIR_SHELL;

export const AGENTS_DIRECTORY_DEFAULTS: Readonly<Record<AgentsDirectoryEntryID, UIPlacementVisibility>> = {
  [AGENTS_DIR_SEARCH]: "pinned",
  [AGENTS_DIR_FILTERS]: "pinned",
  [AGENTS_DIR_GROUPING]: "pinned",
  [AGENTS_DIR_SORT]: "pinned",
  [AGENTS_DIR_STYLE]: "more",
  [AGENTS_DIR_NEW_AGENT]: "pinned",
  [AGENTS_DIR_NEW_TERMINAL]: "more",
  [AGENTS_DIR_SHELL]: "more",
  [AGENTS_DIR_TERMINAL_HISTORY]: "pinned",
  [AGENTS_DIR_NEW_IN_GROUP]: "pinned",
  [AGENTS_DIR_GROUP_ACTIONS]: "more",
};

export const AGENTS_DIRECTORY_COMPACT_DEFAULTS: Readonly<Record<AgentsDirectoryEntryID, UIPlacementVisibility>> = {
  ...AGENTS_DIRECTORY_DEFAULTS,
  [AGENTS_DIR_NEW_AGENT]: "more",
};

export const agentsDirectoryPlacementBinding = {
  region: "core/agents.directory-actions" satisfies WebUIPlacementRegionID,
  entries: AGENTS_DIRECTORY_DEFAULTS,
} as const;

const KNOWN_IDS = new Set<string>(AGENTS_DIRECTORY_ENTRY_IDS);
const ADD_MENU_IDS = new Set<AgentsDirectoryEntryID>([
  AGENTS_DIR_NEW_AGENT,
  AGENTS_DIR_NEW_TERMINAL,
  AGENTS_DIR_SHELL,
]);
const BUNDLED_TOOLBAR_ORDER: readonly AgentsDirectoryToolbarEntryID[] = [
  AGENTS_DIR_TERMINAL_HISTORY,
  AGENTS_DIR_NEW_AGENT,
  AGENTS_DIR_NEW_TERMINAL,
  AGENTS_DIR_SHELL,
];
const TOOLBAR_IDS = new Set<AgentsDirectoryEntryID>(BUNDLED_TOOLBAR_ORDER);

export interface ProjectedAgentsDirectory {
  live: boolean;
  visibility: Readonly<Record<AgentsDirectoryEntryID, UIPlacementVisibility>>;
  order: readonly AgentsDirectoryEntryID[];
  showSearch: boolean;
  showFilters: boolean;
  groupingVisibility: UIPlacementVisibility;
  sortVisibility: UIPlacementVisibility;
  styleVisibility: UIPlacementVisibility;
  showNewAgentInline: boolean;
  showTerminalHistoryInline: boolean;
  showNewInGroup: boolean;
  showGroupActions: boolean;
  /** Visible entries in the `+` AgentsAdd menu, in projected order. */
  addMenuOrder: readonly AgentsDirectoryAddEntryID[];
  /** Pinned toolbar actions on AgentsDirectory, in projected (or legacy default) order. */
  toolbarOrder: readonly AgentsDirectoryToolbarEntryID[];
  limit?: number;
}

function buildProjected(
  live: boolean,
  order: readonly AgentsDirectoryEntryID[],
  visibility: Readonly<Record<AgentsDirectoryEntryID, UIPlacementVisibility>>,
  hasOrderOverride: boolean,
  limit?: number,
): ProjectedAgentsDirectory {
  const addMenuOrder: AgentsDirectoryAddEntryID[] = [];
  for (const id of order) {
    if (ADD_MENU_IDS.has(id) && visibility[id] !== "hidden") {
      addMenuOrder.push(id as AgentsDirectoryAddEntryID);
    }
  }

  const toolbarSource: readonly AgentsDirectoryToolbarEntryID[] = hasOrderOverride
    ? order.filter((id): id is AgentsDirectoryToolbarEntryID => TOOLBAR_IDS.has(id))
    : BUNDLED_TOOLBAR_ORDER;
  const toolbarOrder = toolbarSource.filter((id) => visibility[id] === "pinned");

  return {
    live,
    visibility,
    order,
    showSearch: visibility[AGENTS_DIR_SEARCH] !== "hidden",
    showFilters: visibility[AGENTS_DIR_FILTERS] !== "hidden",
    groupingVisibility: visibility[AGENTS_DIR_GROUPING],
    sortVisibility: visibility[AGENTS_DIR_SORT],
    styleVisibility: visibility[AGENTS_DIR_STYLE],
    showNewAgentInline: visibility[AGENTS_DIR_NEW_AGENT] === "pinned",
    showTerminalHistoryInline: visibility[AGENTS_DIR_TERMINAL_HISTORY] === "pinned",
    showNewInGroup: visibility[AGENTS_DIR_NEW_IN_GROUP] !== "hidden",
    showGroupActions: visibility[AGENTS_DIR_GROUP_ACTIONS] !== "hidden",
    addMenuOrder,
    toolbarOrder,
    limit,
  };
}

const BUNDLED_REGULAR = buildProjected(false, AGENTS_DIRECTORY_ENTRY_IDS, AGENTS_DIRECTORY_DEFAULTS, false);
const BUNDLED_COMPACT = buildProjected(false, AGENTS_DIRECTORY_ENTRY_IDS, AGENTS_DIRECTORY_COMPACT_DEFAULTS, false);

export function projectAgentsDirectory(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedAgentsDirectory {
  const fallback = formFactor === "compact" ? BUNDLED_COMPACT : BUNDLED_REGULAR;
  if (!placements) return fallback;
  const scope = webUIPlacementScope(formFactor);
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    scope,
  ).find((item) => item.region_id === AGENTS_DIRECTORY_REGION);
  if (!bucket?.entries?.length) return fallback;

  const liveById = new Map<AgentsDirectoryEntryID, UIPlacementVisibility>();
  const liveOrder: AgentsDirectoryEntryID[] = [];
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility) continue;
    if (!KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as AgentsDirectoryEntryID;
    if (!liveById.has(id)) liveOrder.push(id);
    liveById.set(id, entry.visibility);
  }
  if (!liveOrder.length) return fallback;

  const order: AgentsDirectoryEntryID[] = [];
  const emitted = new Set<AgentsDirectoryEntryID>();
  let cursor = 0;
  for (const id of AGENTS_DIRECTORY_ENTRY_IDS) {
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
  for (const id of AGENTS_DIRECTORY_ENTRY_IDS) {
    if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }

  const defaults = formFactor === "compact" ? AGENTS_DIRECTORY_COMPACT_DEFAULTS : AGENTS_DIRECTORY_DEFAULTS;
  const visibility: Record<AgentsDirectoryEntryID, UIPlacementVisibility> = { ...defaults };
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

  const layers = scopeLayers(scope);
  const hasOrderOverride = placements.layout.overrides.some(
    (b) => b.region_id === AGENTS_DIRECTORY_REGION && layers.includes(b.scope) && (b.order?.length ?? 0) > 0,
  );

  return buildProjected(true, order, visibility, hasOrderOverride, limit);
}
