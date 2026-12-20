// Pure runtime projection for `core/agents.row-menu` (#28869 Phase 5-1).
// Aligns strictly with server/internal/assistant/uiplacements/uiplacementshttp/recommendation.go.
// Keeps host-protected Stop/Interrupt intact and preserves legacy menu layout 1:1 on older Hubs.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import { uIPlacementRegionID, type UIPlacementVisibility } from "../../lib/ui-placements-wire";
import type { MenuItem } from "../../ui/menu-model";

export const AGENT_ROW_MENU_REGION = uIPlacementRegionID("core/agents.row-menu" satisfies WebUIPlacementRegionID);

export const AGENT_ROW_SEEN = "core/agents.row-seen" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_PROMOTE_UNREAD = "core/agents.row-promote-unread" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_ATTACH = "core/agents.row-attach" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_OPEN_SPATIAL = "core/agents.row-open-spatial" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_OPEN_SPLIT = "core/agents.row-open-split" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_PIN = "core/agents.row-pin" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_RENAME = "core/agents.row-rename" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_MUTE = "core/agents.row-mute" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_HAND_OFF = "core/agents.row-hand-off" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_LINK_TODO = "core/agents.row-link-todo" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_UNLINK_TODO = "core/agents.row-unlink-todo" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_MOVE_DIRECTION = "core/agents.row-move-direction" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_COPY_FOLDER = "core/agents.row-copy-folder" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_COPY_RESUME = "core/agents.row-copy-resume" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_ARCHIVE = "core/agents.row-archive" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_CLOSE = "core/agents.row-close" satisfies WebUIPlacementEntryID;
export const AGENT_ROW_DELETE = "core/agents.row-delete" satisfies WebUIPlacementEntryID;

export const AGENT_ROW_MENU_ENTRY_IDS = [
  AGENT_ROW_SEEN,
  AGENT_ROW_PROMOTE_UNREAD,
  AGENT_ROW_ATTACH,
  AGENT_ROW_OPEN_SPATIAL,
  AGENT_ROW_OPEN_SPLIT,
  AGENT_ROW_PIN,
  AGENT_ROW_RENAME,
  AGENT_ROW_MUTE,
  AGENT_ROW_HAND_OFF,
  AGENT_ROW_LINK_TODO,
  AGENT_ROW_UNLINK_TODO,
  AGENT_ROW_MOVE_DIRECTION,
  AGENT_ROW_COPY_FOLDER,
  AGENT_ROW_COPY_RESUME,
  AGENT_ROW_ARCHIVE,
  AGENT_ROW_CLOSE,
  AGENT_ROW_DELETE,
] as const satisfies readonly WebUIPlacementEntryID[];

export type AgentRowMenuEntryID = (typeof AGENT_ROW_MENU_ENTRY_IDS)[number];

export const AGENT_ROW_MENU_DEFAULTS: Readonly<Record<AgentRowMenuEntryID, UIPlacementVisibility>> = {
  [AGENT_ROW_SEEN]: "more",
  [AGENT_ROW_PROMOTE_UNREAD]: "hidden",
  [AGENT_ROW_ATTACH]: "more",
  [AGENT_ROW_OPEN_SPATIAL]: "more",
  [AGENT_ROW_OPEN_SPLIT]: "more",
  [AGENT_ROW_PIN]: "more",
  [AGENT_ROW_RENAME]: "more",
  [AGENT_ROW_MUTE]: "more",
  [AGENT_ROW_HAND_OFF]: "more",
  [AGENT_ROW_LINK_TODO]: "more",
  [AGENT_ROW_UNLINK_TODO]: "more",
  [AGENT_ROW_MOVE_DIRECTION]: "more",
  [AGENT_ROW_COPY_FOLDER]: "more",
  [AGENT_ROW_COPY_RESUME]: "more",
  [AGENT_ROW_ARCHIVE]: "more",
  [AGENT_ROW_CLOSE]: "more",
  [AGENT_ROW_DELETE]: "more",
};

export const agentRowMenuPlacementBinding = {
  region: "core/agents.row-menu" satisfies WebUIPlacementRegionID,
  entries: {
    [AGENT_ROW_SEEN]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_PROMOTE_UNREAD]: { defaultVisibility: "hidden" as UIPlacementVisibility },
    [AGENT_ROW_ATTACH]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_OPEN_SPATIAL]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_OPEN_SPLIT]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_PIN]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_RENAME]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_MUTE]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_HAND_OFF]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_LINK_TODO]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_UNLINK_TODO]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_MOVE_DIRECTION]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_COPY_FOLDER]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_COPY_RESUME]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_ARCHIVE]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_CLOSE]: { defaultVisibility: "more" as UIPlacementVisibility },
    [AGENT_ROW_DELETE]: { defaultVisibility: "more" as UIPlacementVisibility },
  },
} as const;

export const AGENT_ROW_MENU_KEY_TO_ID: Readonly<Record<string, AgentRowMenuEntryID>> = {
  seen: AGENT_ROW_SEEN,
  "promote-unread": AGENT_ROW_PROMOTE_UNREAD,
  attach: AGENT_ROW_ATTACH,
  "open-spatial": AGENT_ROW_OPEN_SPATIAL,
  "open-split": AGENT_ROW_OPEN_SPLIT,
  pin: AGENT_ROW_PIN,
  rename: AGENT_ROW_RENAME,
  mute: AGENT_ROW_MUTE,
  persona: AGENT_ROW_HAND_OFF,
  "link-todo": AGENT_ROW_LINK_TODO,
  "unlink-todo": AGENT_ROW_UNLINK_TODO,
  "move-to-direction": AGENT_ROW_MOVE_DIRECTION,
  cwd: AGENT_ROW_COPY_FOLDER,
  resume: AGENT_ROW_COPY_RESUME,
  archive: AGENT_ROW_ARCHIVE,
  close: AGENT_ROW_CLOSE,
  delete: AGENT_ROW_DELETE,
};

const KNOWN_IDS = new Set<string>(AGENT_ROW_MENU_ENTRY_IDS);

export interface ProjectedAgentRowMenu {
  live: boolean;
  visibility: Readonly<Record<AgentRowMenuEntryID, UIPlacementVisibility>>;
  order: readonly AgentRowMenuEntryID[];
  /** Visible entries (`pinned` first, then `more`) in projected order; `hidden` entries omitted. */
  visibleOrder: readonly AgentRowMenuEntryID[];
  pinned: readonly AgentRowMenuEntryID[];
  more: readonly AgentRowMenuEntryID[];
  /** Whether the optional Keep in Unread action for folded rows is enabled in this scope. */
  showPromoteUnread: boolean;
}

const DEFAULT_VISIBLE_ORDER: readonly AgentRowMenuEntryID[] = AGENT_ROW_MENU_ENTRY_IDS.filter(
  (id) => AGENT_ROW_MENU_DEFAULTS[id] !== "hidden",
);

const BUNDLED_FALLBACK: ProjectedAgentRowMenu = {
  live: false,
  visibility: AGENT_ROW_MENU_DEFAULTS,
  order: AGENT_ROW_MENU_ENTRY_IDS,
  visibleOrder: DEFAULT_VISIBLE_ORDER,
  pinned: [],
  more: DEFAULT_VISIBLE_ORDER,
  showPromoteUnread: false,
};

export function projectAgentRowMenu(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedAgentRowMenu {
  if (!placements) return BUNDLED_FALLBACK;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === AGENT_ROW_MENU_REGION);
  if (!bucket?.entries?.length) return BUNDLED_FALLBACK;

  const liveById = new Map<AgentRowMenuEntryID, UIPlacementVisibility>();
  const liveOrder: AgentRowMenuEntryID[] = [];
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility) continue;
    if (!KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as AgentRowMenuEntryID;
    if (!liveById.has(id)) liveOrder.push(id);
    liveById.set(id, entry.visibility);
  }
  if (!liveOrder.length) return BUNDLED_FALLBACK;

  const order: AgentRowMenuEntryID[] = [];
  const emitted = new Set<AgentRowMenuEntryID>();
  let cursor = 0;
  for (const id of AGENT_ROW_MENU_ENTRY_IDS) {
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
  for (const id of AGENT_ROW_MENU_ENTRY_IDS) {
    if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }

  const visibility: Record<AgentRowMenuEntryID, UIPlacementVisibility> = { ...AGENT_ROW_MENU_DEFAULTS };
  const visibilityById = new Map<AgentRowMenuEntryID, UIPlacementVisibility>();
  for (const id of AGENT_ROW_MENU_ENTRY_IDS) {
    const resolved = liveById.get(id) ?? AGENT_ROW_MENU_DEFAULTS[id];
    visibility[id] = resolved;
    visibilityById.set(id, resolved);
  }

  const limit = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const pinned: AgentRowMenuEntryID[] = [];
  const spilled: AgentRowMenuEntryID[] = [];
  const explicitMore: AgentRowMenuEntryID[] = [];
  for (const id of order) {
    const vis = visibility[id];
    if (vis === "pinned") {
      if (limit === undefined || pinned.length < limit) {
        pinned.push(id);
      } else {
        visibility[id] = "more";
        visibilityById.set(id, "more");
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
    showPromoteUnread: visibilityById.get(AGENT_ROW_PROMOTE_UNREAD) !== "hidden",
  };
}

/** Filter and order governed Agent row menu items while preserving host-protected items (Open in new tab, a browser's
 *  host navigation, and Interrupt/Stop) at the top in their own order. */
export function applyAgentRowMenuPlacements(items: readonly MenuItem[], projected: ProjectedAgentRowMenu): MenuItem[] {
  if (!projected.live) return [...items];
  const protectedLead: MenuItem[] = [];
  const governed = new Map<AgentRowMenuEntryID, MenuItem>();
  const trailing: MenuItem[] = [];

  for (const item of items) {
    const id = AGENT_ROW_MENU_KEY_TO_ID[item.key];
    if (id) {
      governed.set(id, item);
    } else if (item.key === "open-tab" || item.key === "stop") {
      protectedLead.push(item);
    } else {
      trailing.push(item);
    }
  }

  const orderedGoverned: MenuItem[] = [];
  for (const id of projected.visibleOrder) {
    const item = governed.get(id);
    if (item) orderedGoverned.push(item);
  }

  const combined = [...protectedLead, ...orderedGoverned, ...trailing];
  return combined.map((item, idx) => (idx === 0 && item.divider ? { ...item, divider: false } : item));
}
