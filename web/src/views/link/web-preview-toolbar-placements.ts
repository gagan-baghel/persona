// Pure runtime projection for `core/web-and-document-preview.toolbar` (#28869 Phase 5-4).
// Reconciles the two Core link-preview toolbar actions (`copy-link`, `open-tab`) against
// `usePublicUIPlacements` under Option A per-client scopes (`web:regular` / `web:compact`) with zero-surprise fallback.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const WEB_PREVIEW_TOOLBAR_REGION =
  "core/web-and-document-preview.toolbar" satisfies WebUIPlacementRegionID;

export const WEB_PREVIEW_COPY_LINK =
  "core/web-and-document-preview.copy-link" satisfies WebUIPlacementEntryID;
export const WEB_PREVIEW_OPEN_TAB =
  "core/web-and-document-preview.open-tab" satisfies WebUIPlacementEntryID;

export const webPreviewToolbarPlacementBinding = {
  region: WEB_PREVIEW_TOOLBAR_REGION,
  entries: {
    [WEB_PREVIEW_COPY_LINK]: { defaultVisibility: "more" as UIPlacementVisibility },
    [WEB_PREVIEW_OPEN_TAB]: { defaultVisibility: "pinned" as UIPlacementVisibility },
  },
} as const;

export type WebPreviewToolbarEntryID = keyof typeof webPreviewToolbarPlacementBinding.entries;

const ALL_ENTRIES = Object.keys(
  webPreviewToolbarPlacementBinding.entries,
) as WebPreviewToolbarEntryID[];
const KNOWN_ENTRIES = new Set<string>(ALL_ENTRIES);

const BUNDLED_PINNED: readonly WebPreviewToolbarEntryID[] = [WEB_PREVIEW_OPEN_TAB];
const BUNDLED_MORE: readonly WebPreviewToolbarEntryID[] = [WEB_PREVIEW_COPY_LINK];
const BUNDLED_VISIBILITY: Readonly<Record<WebPreviewToolbarEntryID, UIPlacementVisibility>> = {
  [WEB_PREVIEW_COPY_LINK]: "more",
  [WEB_PREVIEW_OPEN_TAB]: "pinned",
};
const EMPTY_HIDDEN: ReadonlySet<WebPreviewToolbarEntryID> = new Set<WebPreviewToolbarEntryID>();

export interface ProjectedWebPreviewToolbar {
  pinned: readonly WebPreviewToolbarEntryID[];
  more: readonly WebPreviewToolbarEntryID[];
  hidden: ReadonlySet<WebPreviewToolbarEntryID>;
  visibility: Readonly<Record<WebPreviewToolbarEntryID, UIPlacementVisibility>>;
  limit?: number;
}

const BUNDLED_RESULT: ProjectedWebPreviewToolbar = {
  pinned: BUNDLED_PINNED,
  more: BUNDLED_MORE,
  hidden: EMPTY_HIDDEN,
  visibility: BUNDLED_VISIBILITY,
};

export function projectWebPreviewToolbar(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedWebPreviewToolbar {
  if (!placements) return BUNDLED_RESULT;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === WEB_PREVIEW_TOOLBAR_REGION);
  if (!bucket) return BUNDLED_RESULT;

  const rawPinned: WebPreviewToolbarEntryID[] = [];
  const rawMore: WebPreviewToolbarEntryID[] = [];
  for (const entry of bucket.entries ?? []) {
    if (!entry.binding?.hosts.includes("web") || !KNOWN_ENTRIES.has(entry.id)) continue;
    const id = entry.id as WebPreviewToolbarEntryID;
    if (entry.visibility === "pinned") rawPinned.push(id);
    else if (entry.visibility === "more") rawMore.push(id);
  }

  const cap = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const pinned = cap !== undefined ? rawPinned.slice(0, cap) : rawPinned;
  const spilled = cap !== undefined ? rawPinned.slice(cap) : [];
  const more = [...spilled, ...rawMore];

  const visibility = {} as Record<WebPreviewToolbarEntryID, UIPlacementVisibility>;
  const hidden = new Set<WebPreviewToolbarEntryID>();
  for (const id of ALL_ENTRIES) {
    visibility[id] = "hidden";
    hidden.add(id);
  }
  for (const id of pinned) {
    visibility[id] = "pinned";
    hidden.delete(id);
  }
  for (const id of more) {
    visibility[id] = "more";
    hidden.delete(id);
  }

  return { pinned, more, hidden, visibility, limit: bucket.limit };
}
