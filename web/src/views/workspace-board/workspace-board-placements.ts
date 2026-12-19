// Pure runtime projection for `core/agents.workspace-board-toolbar` (#28869 Phase 5-1).
// Aligns strictly with server/internal/assistant/uiplacements/uiplacementshttp/recommendation.go.
// Preserves legacy card/column menu order 1:1 until explicitly reordered or promoted, and keeps core board flows intact.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, scopeLayers, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import { uIPlacementRegionID, type UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const WORKSPACE_BOARD_TOOLBAR_REGION = uIPlacementRegionID(
  "core/agents.workspace-board-toolbar" satisfies WebUIPlacementRegionID,
);

export const BOARD_SELECT = "core/agents.board-select" satisfies WebUIPlacementEntryID;
export const BOARD_MOVE = "core/agents.board-move" satisfies WebUIPlacementEntryID;
export const BOARD_PIN = "core/agents.board-pin" satisfies WebUIPlacementEntryID;
export const BOARD_RENAME = "core/agents.board-rename" satisfies WebUIPlacementEntryID;
export const BOARD_REORDER = "core/agents.board-reorder" satisfies WebUIPlacementEntryID;

export const WORKSPACE_BOARD_ENTRY_IDS = [
  BOARD_SELECT,
  BOARD_MOVE,
  BOARD_PIN,
  BOARD_RENAME,
  BOARD_REORDER,
] as const satisfies readonly WebUIPlacementEntryID[];

export type WorkspaceBoardEntryID = (typeof WORKSPACE_BOARD_ENTRY_IDS)[number];
export type WorkspaceBoardCardActionID =
  | typeof BOARD_RENAME
  | typeof BOARD_PIN
  | typeof BOARD_REORDER
  | typeof BOARD_MOVE;
export type WorkspaceBoardColumnActionID = typeof BOARD_RENAME | typeof BOARD_REORDER;

export const WORKSPACE_BOARD_DEFAULTS: Readonly<Record<WorkspaceBoardEntryID, UIPlacementVisibility>> = {
  [BOARD_SELECT]: "pinned",
  [BOARD_MOVE]: "more",
  [BOARD_PIN]: "more",
  [BOARD_RENAME]: "more",
  [BOARD_REORDER]: "more",
};

export const workspaceBoardPlacementBinding = {
  region: "core/agents.workspace-board-toolbar" satisfies WebUIPlacementRegionID,
  entries: WORKSPACE_BOARD_DEFAULTS,
} as const;

const KNOWN_IDS = new Set<string>(WORKSPACE_BOARD_ENTRY_IDS);
const LEGACY_CARD_ACTION_ORDER: readonly WorkspaceBoardCardActionID[] = [
  BOARD_RENAME,
  BOARD_PIN,
  BOARD_REORDER,
  BOARD_MOVE,
];
const LEGACY_COLUMN_ACTION_ORDER: readonly WorkspaceBoardColumnActionID[] = [
  BOARD_RENAME,
  BOARD_REORDER,
];
const CARD_ACTION_SET = new Set<WorkspaceBoardEntryID>(LEGACY_CARD_ACTION_ORDER);
const COLUMN_ACTION_SET = new Set<WorkspaceBoardEntryID>(LEGACY_COLUMN_ACTION_ORDER);

export interface ProjectedWorkspaceBoard {
  live: boolean;
  visibility: Readonly<Record<WorkspaceBoardEntryID, UIPlacementVisibility>>;
  order: readonly WorkspaceBoardEntryID[];
  showSelect: boolean;
  showMove: boolean;
  showPin: boolean;
  showRename: boolean;
  showReorder: boolean;
  /** Visible governed card-menu action groups in effective render order. */
  cardMenuOrder: readonly WorkspaceBoardCardActionID[];
  /** Visible governed column-menu action groups in effective render order. */
  columnMenuOrder: readonly WorkspaceBoardColumnActionID[];
}

const BUNDLED_FALLBACK: ProjectedWorkspaceBoard = {
  live: false,
  visibility: WORKSPACE_BOARD_DEFAULTS,
  order: WORKSPACE_BOARD_ENTRY_IDS,
  showSelect: true,
  showMove: true,
  showPin: true,
  showRename: true,
  showReorder: true,
  cardMenuOrder: LEGACY_CARD_ACTION_ORDER,
  columnMenuOrder: LEGACY_COLUMN_ACTION_ORDER,
};

export function projectWorkspaceBoard(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedWorkspaceBoard {
  if (!placements) return BUNDLED_FALLBACK;
  const scope = webUIPlacementScope(formFactor);
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    scope,
  ).find((item) => item.region_id === WORKSPACE_BOARD_TOOLBAR_REGION);
  if (!bucket?.entries?.length) return BUNDLED_FALLBACK;

  const liveById = new Map<WorkspaceBoardEntryID, UIPlacementVisibility>();
  const liveOrder: WorkspaceBoardEntryID[] = [];
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility) continue;
    if (!KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as WorkspaceBoardEntryID;
    if (!liveById.has(id)) liveOrder.push(id);
    liveById.set(id, entry.visibility);
  }
  if (!liveOrder.length) return BUNDLED_FALLBACK;

  const order: WorkspaceBoardEntryID[] = [];
  const emitted = new Set<WorkspaceBoardEntryID>();
  let cursor = 0;
  for (const id of WORKSPACE_BOARD_ENTRY_IDS) {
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
  for (const id of WORKSPACE_BOARD_ENTRY_IDS) {
    if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }

  const visibility: Record<WorkspaceBoardEntryID, UIPlacementVisibility> = { ...WORKSPACE_BOARD_DEFAULTS };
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
    (b) => b.region_id === WORKSPACE_BOARD_TOOLBAR_REGION && layers.includes(b.scope) && (b.order?.length ?? 0) > 0,
  );
  const hasPinnedCardAction = LEGACY_CARD_ACTION_ORDER.some((id) => visibility[id] === "pinned");
  const baseCardOrder: readonly WorkspaceBoardCardActionID[] = hasOrderOverride
    ? order.filter((id): id is WorkspaceBoardCardActionID => CARD_ACTION_SET.has(id))
    : LEGACY_CARD_ACTION_ORDER;
  const cardMenuOrder: WorkspaceBoardCardActionID[] = hasPinnedCardAction
    ? [
        ...baseCardOrder.filter((id) => visibility[id] === "pinned"),
        ...baseCardOrder.filter((id) => visibility[id] === "more"),
      ]
    : baseCardOrder.filter((id) => visibility[id] !== "hidden");

  const hasPinnedColumnAction = LEGACY_COLUMN_ACTION_ORDER.some((id) => visibility[id] === "pinned");
  const baseColumnOrder: readonly WorkspaceBoardColumnActionID[] = hasOrderOverride
    ? order.filter((id): id is WorkspaceBoardColumnActionID => COLUMN_ACTION_SET.has(id))
    : LEGACY_COLUMN_ACTION_ORDER;
  const columnMenuOrder: WorkspaceBoardColumnActionID[] = hasPinnedColumnAction
    ? [
        ...baseColumnOrder.filter((id) => visibility[id] === "pinned"),
        ...baseColumnOrder.filter((id) => visibility[id] === "more"),
      ]
    : baseColumnOrder.filter((id) => visibility[id] !== "hidden");

  return {
    live: true,
    visibility,
    order,
    showSelect: visibility[BOARD_SELECT] !== "hidden",
    showMove: visibility[BOARD_MOVE] !== "hidden",
    showPin: visibility[BOARD_PIN] !== "hidden",
    showRename: visibility[BOARD_RENAME] !== "hidden",
    showReorder: visibility[BOARD_REORDER] !== "hidden",
    cardMenuOrder,
    columnMenuOrder,
  };
}
