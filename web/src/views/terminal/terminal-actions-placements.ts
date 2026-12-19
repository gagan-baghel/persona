// Pure runtime projection for `core/terminal.history-and-pane-actions` (#28869 Phase 5-2).
// Aligns strictly with server/internal/assistant/uiplacements/uiplacementshttp/recommendation.go.
// Keeps default state, legacy Hubs, and unadopted baselines 100% identical to the pre-migration UI.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const TERMINAL_ACTIONS_REGION = "core/terminal.history-and-pane-actions" satisfies WebUIPlacementRegionID;

export const TERMINAL_NEW = "core/terminal.new" satisfies WebUIPlacementEntryID;
export const TERMINAL_HISTORY = "core/terminal.history" satisfies WebUIPlacementEntryID;
export const TERMINAL_RENAME_TAB = "core/terminal.rename-tab" satisfies WebUIPlacementEntryID;
export const TERMINAL_CLOSE_TAB = "core/terminal.close-tab" satisfies WebUIPlacementEntryID;
export const TERMINAL_SHORTCUTS = "core/terminal.shortcuts" satisfies WebUIPlacementEntryID;
export const TERMINAL_WRAP = "core/terminal.wrap" satisfies WebUIPlacementEntryID;
export const TERMINAL_FILES = "core/terminal.files" satisfies WebUIPlacementEntryID;
export const TERMINAL_SETTINGS = "core/terminal.settings" satisfies WebUIPlacementEntryID;
export const TERMINAL_RECONNECT = "core/terminal.reconnect" satisfies WebUIPlacementEntryID;
export const TERMINAL_PANE_ACTIONS = "core/terminal.pane-actions" satisfies WebUIPlacementEntryID;

export const TERMINAL_ACTIONS_ENTRY_IDS = [
  TERMINAL_NEW,
  TERMINAL_HISTORY,
  TERMINAL_RENAME_TAB,
  TERMINAL_CLOSE_TAB,
  TERMINAL_SHORTCUTS,
  TERMINAL_WRAP,
  TERMINAL_FILES,
  TERMINAL_SETTINGS,
  TERMINAL_RECONNECT,
  TERMINAL_PANE_ACTIONS,
] as const satisfies readonly WebUIPlacementEntryID[];

export type TerminalActionEntryID = (typeof TERMINAL_ACTIONS_ENTRY_IDS)[number];

export const TERMINAL_ACTIONS_DEFAULTS: Readonly<Record<TerminalActionEntryID, UIPlacementVisibility>> = {
  [TERMINAL_NEW]: "pinned",
  [TERMINAL_HISTORY]: "pinned",
  [TERMINAL_RENAME_TAB]: "more",
  [TERMINAL_CLOSE_TAB]: "more",
  [TERMINAL_SHORTCUTS]: "pinned",
  [TERMINAL_WRAP]: "more",
  [TERMINAL_FILES]: "more",
  [TERMINAL_SETTINGS]: "more",
  [TERMINAL_RECONNECT]: "more",
  [TERMINAL_PANE_ACTIONS]: "more",
};

export const terminalActionsPlacementBinding = {
  region: TERMINAL_ACTIONS_REGION,
  entries: TERMINAL_ACTIONS_DEFAULTS,
} as const;

const KNOWN_IDS = new Set<string>(TERMINAL_ACTIONS_ENTRY_IDS);

export interface ProjectedTerminalActions {
  live: boolean;
  order: readonly TerminalActionEntryID[];
  visibility: Readonly<Record<TerminalActionEntryID, UIPlacementVisibility>>;
  pinned: readonly TerminalActionEntryID[];
  more: readonly TerminalActionEntryID[];
  hidden: ReadonlySet<TerminalActionEntryID>;
  limit?: number;
}

function buildProjected(
  live: boolean,
  order: readonly TerminalActionEntryID[],
  visibility: Readonly<Record<TerminalActionEntryID, UIPlacementVisibility>>,
  limit?: number,
): ProjectedTerminalActions {
  const pinned: TerminalActionEntryID[] = [];
  const more: TerminalActionEntryID[] = [];
  const hidden = new Set<TerminalActionEntryID>();
  for (const id of order) {
    const vis = visibility[id];
    if (vis === "pinned") pinned.push(id);
    else if (vis === "more") more.push(id);
    else hidden.add(id);
  }
  return { live, order, visibility, pinned, more, hidden, limit };
}

const BUNDLED_FALLBACK = buildProjected(false, TERMINAL_ACTIONS_ENTRY_IDS, TERMINAL_ACTIONS_DEFAULTS);

/** Project `core/terminal.history-and-pane-actions` for the active Web form factor (`web:regular` / `web:compact`). */
export function projectTerminalActions(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedTerminalActions {
  if (!placements) return BUNDLED_FALLBACK;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === TERMINAL_ACTIONS_REGION);
  if (!bucket?.entries?.length) return BUNDLED_FALLBACK;

  const liveById = new Map<TerminalActionEntryID, UIPlacementVisibility>();
  const liveOrder: TerminalActionEntryID[] = [];
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility || !KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as TerminalActionEntryID;
    if (!liveById.has(id)) liveOrder.push(id);
    liveById.set(id, entry.visibility);
  }
  if (!liveOrder.length) return BUNDLED_FALLBACK;

  const order: TerminalActionEntryID[] = [];
  const emitted = new Set<TerminalActionEntryID>();
  let cursor = 0;
  for (const id of TERMINAL_ACTIONS_ENTRY_IDS) {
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
  for (const id of TERMINAL_ACTIONS_ENTRY_IDS) {
    if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }

  const visibility: Record<TerminalActionEntryID, UIPlacementVisibility> = { ...TERMINAL_ACTIONS_DEFAULTS };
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
