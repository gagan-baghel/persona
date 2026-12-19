// Pure runtime projection for `core/navigation.sidebar-conversation-menu` (#28869 Phase 4-C2).
// Aligns strictly with server/internal/assistant/uiplacements/uiplacementshttp/recommendation.go.
// Preserves 100% identical menu items, order, and dividers on legacy Hubs, unadopted baselines,
// and default recommendations while supporting show (pinned), tuck (more), hide, and reorder.
import type { PublicPlacements } from "../lib/ui-placements-client";
import { effectiveUIPlacements, orderPlacementGroup } from "../lib/ui-placements-effective";
import { webUIPlacementScope, type UIPlacementFormFactor } from "../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../lib/ui-placements-registry";
import { uIPlacementRegionID, type UIPlacementVisibility } from "../lib/ui-placements-wire";
import { CONVERSATION_HEADER_REGION, CONVERSATION_NEW_SEGMENT, projectHeaderBucket } from "./chat/conversation-header-placements";
import { fixedChatKeys, headerOverflowPlacementBinding } from "./chat/fixed-chat-placements";
import type { MenuItem } from "../ui/atoms";

export const SIDEBAR_CONVERSATION_MENU_REGION = uIPlacementRegionID(
  "core/navigation.sidebar-conversation-menu" satisfies WebUIPlacementRegionID,
);

export const SIDEBAR_CONVERSATION_MENU_ENTRY_IDS = [
  "core/navigation.conversation-group",
  "core/navigation.conversation-mark-read",
  "core/navigation.conversation-compact",
  "core/navigation.conversation-clear",
  "core/navigation.conversation-new-main",
  "core/navigation.conversation-move-direction",
  "core/navigation.conversation-rename",
  "core/navigation.conversation-archive",
  "core/navigation.conversation-copy-id",
  "core/navigation.conversation-delete",
] as const satisfies readonly WebUIPlacementEntryID[];

export type SidebarConversationMenuEntryID = (typeof SIDEBAR_CONVERSATION_MENU_ENTRY_IDS)[number];

export const SIDEBAR_CONVERSATION_MENU_DEFAULTS: Readonly<Record<SidebarConversationMenuEntryID, UIPlacementVisibility>> = {
  "core/navigation.conversation-group": "more",
  "core/navigation.conversation-mark-read": "more",
  "core/navigation.conversation-compact": "more",
  "core/navigation.conversation-clear": "more",
  "core/navigation.conversation-new-main": "more",
  "core/navigation.conversation-move-direction": "more",
  "core/navigation.conversation-rename": "more",
  "core/navigation.conversation-archive": "more",
  "core/navigation.conversation-copy-id": "more",
  "core/navigation.conversation-delete": "more",
};

export const sidebarConversationMenuPlacementBinding = {
  region: "core/navigation.sidebar-conversation-menu" satisfies WebUIPlacementRegionID,
  entries: SIDEBAR_CONVERSATION_MENU_DEFAULTS,
} as const;

export interface ResolvedSidebarConversationMenuPlacements {
  /** True when `core/navigation.sidebar-conversation-menu` has live adopted Web placements; false preserves legacy defaults 1:1. */
  live: boolean;
  showNewSegment: boolean;
  showProject: boolean;
  /** True when all 10 entries match the shipped default visibility (`more`) and canonical order. */
  isDefault: boolean;
  visibility: Readonly<Record<SidebarConversationMenuEntryID, UIPlacementVisibility>>;
  order: readonly SidebarConversationMenuEntryID[];
  pinned: readonly SidebarConversationMenuEntryID[];
  more: readonly SidebarConversationMenuEntryID[];
}

const KNOWN_IDS = new Set<string>(SIDEBAR_CONVERSATION_MENU_ENTRY_IDS);

const BUNDLED_FALLBACK: ResolvedSidebarConversationMenuPlacements = {
  live: false,
  showNewSegment: true,
  showProject: true,
  isDefault: true,
  visibility: SIDEBAR_CONVERSATION_MENU_DEFAULTS,
  order: SIDEBAR_CONVERSATION_MENU_ENTRY_IDS,
  pinned: [],
  more: SIDEBAR_CONVERSATION_MENU_ENTRY_IDS,
};

/** Resolve `core/navigation.sidebar-conversation-menu` for the active Web form factor (`web:regular` / `web:compact`). */
export function resolveSidebarConversationMenuPlacements(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ResolvedSidebarConversationMenuPlacements {
  if (!placements) return BUNDLED_FALLBACK;
  const sheet = effectiveUIPlacements(placements, webUIPlacementScope(formFactor));
  // Mirror these two header commands only when the user's header layout allows them.
  const header = projectHeaderBucket(sheet.find((item) => item.region_id === CONVERSATION_HEADER_REGION));
  const shared = {
    showNewSegment: !header.entries.some((item) => item.id === CONVERSATION_NEW_SEGMENT && item.visibility === "hidden"),
    showProject: fixedChatKeys(sheet, headerOverflowPlacementBinding).has("conversation-project"),
  };
  const bucket = sheet.find((item) => item.region_id === SIDEBAR_CONVERSATION_MENU_REGION);
  if (!bucket?.entries?.length) return { ...BUNDLED_FALLBACK, ...shared };

  const liveById = new Map<SidebarConversationMenuEntryID, UIPlacementVisibility>();
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility) continue;
    if (!KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as SidebarConversationMenuEntryID;
    liveById.set(id, entry.visibility);
  }
  if (!liveById.size) return { ...BUNDLED_FALLBACK, ...shared };

  const order = orderPlacementGroup(SIDEBAR_CONVERSATION_MENU_ENTRY_IDS, liveById);
  const visibility = { ...SIDEBAR_CONVERSATION_MENU_DEFAULTS };
  for (const [id, vis] of liveById) visibility[id] = vis;

  const limit = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const pinned: SidebarConversationMenuEntryID[] = [];
  const overflowedPinned: SidebarConversationMenuEntryID[] = [];
  const explicitMore: SidebarConversationMenuEntryID[] = [];

  for (const id of order) {
    const vis = visibility[id];
    if (vis === "pinned") {
      if (limit === undefined || pinned.length < limit) {
        pinned.push(id);
      } else {
        visibility[id] = "more";
        overflowedPinned.push(id);
      }
    } else if (vis === "more") {
      explicitMore.push(id);
    }
  }

  const isDefault =
    pinned.length === 0 &&
    overflowedPinned.length === 0 &&
    explicitMore.length === SIDEBAR_CONVERSATION_MENU_ENTRY_IDS.length &&
    order.every((id, idx) => id === SIDEBAR_CONVERSATION_MENU_ENTRY_IDS[idx] && visibility[id] === "more");

  return {
    ...shared,
    live: true,
    isDefault,
    visibility,
    order,
    pinned,
    more: [...overflowedPinned, ...explicitMore],
  };
}

/** Map a ConversationRowMenu item key to its registered `core/navigation.sidebar-conversation-menu` placement ID. */
export function placementIDForConversationMenuKey(key: string): SidebarConversationMenuEntryID | undefined {
  switch (key) {
    case "group-new":
    case "group-move":
    case "group-out":
      return "core/navigation.conversation-group";
    case "mark-read":
      return "core/navigation.conversation-mark-read";
    case "compact":
      return "core/navigation.conversation-compact";
    case "clear":
      return "core/navigation.conversation-clear";
    case "newmain":
      return "core/navigation.conversation-new-main";
    case "move-to-direction":
      return "core/navigation.conversation-move-direction";
    case "rename":
      return "core/navigation.conversation-rename";
    case "archive":
      return "core/navigation.conversation-archive";
    case "copy":
      return "core/navigation.conversation-copy-id";
    case "delete":
      return "core/navigation.conversation-delete";
    default:
      return undefined;
  }
}

// Only these shipped host controls keep their fixed positions. New rows need a placement.
const HOST_KEYS = new Set([
  "open-tab", "direction-detail", "conversation-project", CONVERSATION_NEW_SEGMENT, "pin", "convert-to-pin", "leader", "end",
  "move-up", "move-down", "order-reset", "leader-move-up", "leader-move-down",
]);

type MenuUnit =
  | { kind: "managed"; id: SidebarConversationMenuEntryID; items: MenuItem[] }
  | { kind: "host"; items: MenuItem[] };

function clearDivider(item: MenuItem): MenuItem {
  if (!item.divider) return item;
  const copy = { ...item };
  delete copy.divider;
  return copy;
}

function withDivider(item: MenuItem): MenuItem {
  return item.divider ? item : { ...item, divider: true };
}

/**
 * Project built sidebar conversation menu items against `core/navigation.sidebar-conversation-menu`.
 * - Untouched (100% identical items and dividers) when no live placement or all entries stay at defaults.
 * - Hides entries whose visibility is `"hidden"`.
 * - Places `"pinned"` entries first in projected order, followed by `"more"` entries in projected order
 *   within the remaining managed slots while keeping host-owned rows (leader, direction-detail, reorder, end)
 *   in place and avoiding orphan leading dividers.
 */
export function applySidebarConversationMenuPlacements(
  items: readonly MenuItem[],
  resolved: ResolvedSidebarConversationMenuPlacements,
): MenuItem[] {
  if (resolved.isDefault) {
    return items.filter(({ key }) => HOST_KEYS.has(key) || placementIDForConversationMenuKey(key));
  }

  const units: MenuUnit[] = [];
  for (const item of items) {
    const id = placementIDForConversationMenuKey(item.key);
    if (!id) {
      if (HOST_KEYS.has(item.key)) units.push({ kind: "host", items: [item] });
      continue;
    }
    const last = units[units.length - 1];
    if (last && last.kind === "managed" && last.id === id) {
      last.items.push(item);
    } else {
      units.push({ kind: "managed", id, items: [item] });
    }
  }

  // ConversationRowMenu adds a divider to the item immediately following the group block.
  // Clear that group-induced divider before re-laying out, and re-apply after the group block if present.
  if (units[0]?.kind === "managed" && units[0].id === "core/navigation.conversation-group" && units[1]) {
    const follower = units[1].items[0];
    if (follower && !follower.danger && follower.key !== "move-up" && follower.key !== "leader-move-up") {
      units[1] = { ...units[1], items: [clearDivider(follower), ...units[1].items.slice(1)] };
    }
  }

  const managedById = new Map<SidebarConversationMenuEntryID, MenuUnit & { kind: "managed" }>();
  for (const unit of units) {
    if (unit.kind === "managed" && !managedById.has(unit.id)) {
      managedById.set(unit.id, unit);
    }
  }

  const pinnedUnits: Array<MenuUnit & { kind: "managed" }> = [];
  const pinnedIds = new Set<SidebarConversationMenuEntryID>();
  for (const id of resolved.pinned) {
    const unit = managedById.get(id);
    if (unit) {
      pinnedUnits.push({
        ...unit,
        items: unit.items.map((it, idx) => (idx === 0 && !it.danger ? clearDivider(it) : it)),
      });
      pinnedIds.add(id);
    }
  }

  const moreUnits: Array<MenuUnit & { kind: "managed" }> = [];
  for (const id of resolved.more) {
    const unit = managedById.get(id);
    if (unit && !pinnedIds.has(id)) {
      moreUnits.push(unit);
    }
  }

  // Keep host units anchored and fill surviving managed slots with `moreUnits` in projected order.
  const bodyUnits: MenuUnit[] = [];
  let moreCursor = 0;
  for (const unit of units) {
    if (unit.kind === "host") {
      bodyUnits.push(unit);
      continue;
    }
    if (resolved.visibility[unit.id] === "hidden" || pinnedIds.has(unit.id)) {
      continue;
    }
    const nextManaged = moreUnits[moreCursor++];
    if (nextManaged) bodyUnits.push(nextManaged);
  }
  while (moreCursor < moreUnits.length) {
    bodyUnits.push(moreUnits[moreCursor++]!);
  }

  const finalUnits: MenuUnit[] = [...pinnedUnits, ...bodyUnits];
  const out: MenuItem[] = [];
  for (let u = 0; u < finalUnits.length; u++) {
    const unit = finalUnits[u]!;
    const prevUnit = u > 0 ? finalUnits[u - 1] : undefined;
    const isFirstAfterPinned = pinnedUnits.length > 0 && u === pinnedUnits.length;
    const isFirstAfterGroup = prevUnit?.kind === "managed" && prevUnit.id === "core/navigation.conversation-group";
    for (let i = 0; i < unit.items.length; i++) {
      let item = unit.items[i]!;
      if (i === 0 && (isFirstAfterPinned || isFirstAfterGroup)) {
        item = withDivider(item);
      }
      out.push(item);
    }
  }

  if (out.length > 0 && out[0]!.divider) {
    out[0] = clearDivider(out[0]!);
  }
  return out;
}
