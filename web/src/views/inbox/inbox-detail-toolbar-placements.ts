// Pure runtime projection for `core/inbox.detail-toolbar` (#28869 Phase 5-3).
// Aligns strictly with server/internal/assistant/uiplacements/uiplacementshttp/recommendation.go.
// Keeps core reply delivery (`core/inbox.reply-delivery`), Done / Move back, and the overflow `⋯` trigger host-protected.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const INBOX_DETAIL_TOOLBAR_REGION = "core/inbox.detail-toolbar" satisfies WebUIPlacementRegionID;

export const INBOX_LINK_TASK = "core/inbox.link-task" satisfies WebUIPlacementEntryID;
export const INBOX_CREATE_TODO = "core/inbox.create-todo" satisfies WebUIPlacementEntryID;
export const INBOX_OPEN_SOURCE = "core/inbox.open-source" satisfies WebUIPlacementEntryID;
export const INBOX_HAND_OFF = "core/inbox.hand-off" satisfies WebUIPlacementEntryID;
export const INBOX_DETAIL_STATUS = "core/inbox.detail-status" satisfies WebUIPlacementEntryID;
export const INBOX_REPLY_QUOTE = "core/inbox.reply-quote" satisfies WebUIPlacementEntryID;
export const INBOX_HANDOFF_IMAGES = "core/inbox.handoff-images" satisfies WebUIPlacementEntryID;

export const INBOX_DETAIL_TOOLBAR_ENTRY_IDS = [
  INBOX_LINK_TASK,
  INBOX_CREATE_TODO,
  INBOX_OPEN_SOURCE,
  INBOX_HAND_OFF,
  INBOX_DETAIL_STATUS,
  INBOX_REPLY_QUOTE,
  INBOX_HANDOFF_IMAGES,
] as const satisfies readonly WebUIPlacementEntryID[];

export type InboxDetailToolbarEntryID = (typeof INBOX_DETAIL_TOOLBAR_ENTRY_IDS)[number];

export type InboxDetailHeaderEntryID =
  | typeof INBOX_LINK_TASK
  | typeof INBOX_CREATE_TODO
  | typeof INBOX_OPEN_SOURCE
  | typeof INBOX_HAND_OFF;

const HEADER_ENTRY_IDS = new Set<string>([
  INBOX_LINK_TASK,
  INBOX_CREATE_TODO,
  INBOX_OPEN_SOURCE,
  INBOX_HAND_OFF,
]);

export const inboxDetailToolbarPlacementBinding = {
  region: INBOX_DETAIL_TOOLBAR_REGION,
  entries: {
    [INBOX_LINK_TASK]: { defaultVisibility: "pinned" as UIPlacementVisibility, compactVisibility: "more" as UIPlacementVisibility },
    [INBOX_CREATE_TODO]: { defaultVisibility: "pinned" as UIPlacementVisibility, compactVisibility: "more" as UIPlacementVisibility },
    [INBOX_OPEN_SOURCE]: { defaultVisibility: "more" as UIPlacementVisibility },
    [INBOX_HAND_OFF]: { defaultVisibility: "more" as UIPlacementVisibility },
    [INBOX_DETAIL_STATUS]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [INBOX_REPLY_QUOTE]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [INBOX_HANDOFF_IMAGES]: { defaultVisibility: "hidden" as UIPlacementVisibility },
  },
} as const;

const KNOWN_IDS = new Set<string>(INBOX_DETAIL_TOOLBAR_ENTRY_IDS);

function defaultVisibilityFor(id: InboxDetailToolbarEntryID, formFactor: UIPlacementFormFactor): UIPlacementVisibility {
  const entry = inboxDetailToolbarPlacementBinding.entries[id];
  if (formFactor === "compact" && "compactVisibility" in entry) {
    return entry.compactVisibility;
  }
  return entry.defaultVisibility;
}

export interface ProjectedInboxDetailToolbar {
  /** Header actions rendered inline before Done / ⋯, in projected order. */
  pinnedHeader: readonly InboxDetailHeaderEntryID[];
  /** Header actions tucked inside the ⋯ overflow menu, in projected order. */
  moreHeader: readonly InboxDetailHeaderEntryID[];
  /** Effective visibility for every registered entry in `core/inbox.detail-toolbar`. */
  visibility: Readonly<Record<InboxDetailToolbarEntryID, UIPlacementVisibility>>;
  /** Whether inline document status menus (`StatusMenu`) are visible. */
  showDetailStatus: boolean;
  /** Whether message quote-reply triggers (`onReply` / quote chip) are visible. */
  showReplyQuote: boolean;
  /** Whether the hand-off composer's image attachment and image-only send buttons are visible. */
  showHandoffImages: boolean;
  limit?: number;
}

function bundledFallback(formFactor: UIPlacementFormFactor): ProjectedInboxDetailToolbar {
  const visibility = {} as Record<InboxDetailToolbarEntryID, UIPlacementVisibility>;
  const pinnedHeader: InboxDetailHeaderEntryID[] = [];
  const moreHeader: InboxDetailHeaderEntryID[] = [];
  for (const id of INBOX_DETAIL_TOOLBAR_ENTRY_IDS) {
    const vis = defaultVisibilityFor(id, formFactor);
    visibility[id] = vis;
    if (HEADER_ENTRY_IDS.has(id)) {
      if (vis === "pinned") pinnedHeader.push(id as InboxDetailHeaderEntryID);
      else if (vis === "more") moreHeader.push(id as InboxDetailHeaderEntryID);
    }
  }
  return {
    pinnedHeader,
    moreHeader,
    visibility,
    showDetailStatus: visibility[INBOX_DETAIL_STATUS] !== "hidden",
    showReplyQuote: visibility[INBOX_REPLY_QUOTE] !== "hidden",
    showHandoffImages: visibility[INBOX_HANDOFF_IMAGES] !== "hidden",
  };
}

/** Project `core/inbox.detail-toolbar` for the active Web form factor (`web:regular` / `web:compact`). */
export function projectInboxDetailToolbar(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedInboxDetailToolbar {
  if (!placements) return bundledFallback(formFactor);
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === INBOX_DETAIL_TOOLBAR_REGION);
  if (!bucket?.entries?.length) return bundledFallback(formFactor);

  const liveById = new Map<InboxDetailToolbarEntryID, UIPlacementVisibility>();
  const liveOrder: InboxDetailToolbarEntryID[] = [];
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility || !KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as InboxDetailToolbarEntryID;
    if (!liveById.has(id)) liveOrder.push(id);
    liveById.set(id, entry.visibility);
  }
  if (!liveOrder.length) return bundledFallback(formFactor);

  // Keep projected order for adopted entries while holding any unadopted entry in its canonical slot.
  const order: InboxDetailToolbarEntryID[] = [];
  const emitted = new Set<InboxDetailToolbarEntryID>();
  let cursor = 0;
  for (const id of INBOX_DETAIL_TOOLBAR_ENTRY_IDS) {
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
  for (const id of INBOX_DETAIL_TOOLBAR_ENTRY_IDS) {
    if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }

  const visibility = {} as Record<InboxDetailToolbarEntryID, UIPlacementVisibility>;
  const visibilityById = new Map<InboxDetailToolbarEntryID, UIPlacementVisibility>();
  for (const id of INBOX_DETAIL_TOOLBAR_ENTRY_IDS) {
    const resolved = liveById.get(id) ?? defaultVisibilityFor(id, formFactor);
    visibility[id] = resolved;
    visibilityById.set(id, resolved);
  }

  const cap = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const pinnedHeader: InboxDetailHeaderEntryID[] = [];
  const spilledHeader: InboxDetailHeaderEntryID[] = [];
  const explicitMoreHeader: InboxDetailHeaderEntryID[] = [];

  for (const id of order) {
    if (!HEADER_ENTRY_IDS.has(id)) continue;
    const headerId = id as InboxDetailHeaderEntryID;
    const vis = visibility[headerId];
    if (vis === "pinned") {
      if (cap === undefined || pinnedHeader.length < cap) {
        pinnedHeader.push(headerId);
      } else {
        visibility[headerId] = "more";
        spilledHeader.push(headerId);
      }
    } else if (vis === "more") {
      explicitMoreHeader.push(headerId);
    }
  }

  return {
    pinnedHeader,
    moreHeader: [...spilledHeader, ...explicitMoreHeader],
    visibility,
    showDetailStatus: visibilityById.get(INBOX_DETAIL_STATUS) !== "hidden",
    showReplyQuote: visibilityById.get(INBOX_REPLY_QUOTE) !== "hidden",
    showHandoffImages: visibilityById.get(INBOX_HANDOFF_IMAGES) !== "hidden",
    limit: bucket.limit,
  };
}
