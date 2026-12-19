// Pure runtime projection for `core/files.preview-toolbar` (#28869 Phase 3-a3 + Phase 5-2).
// Reconciles all nine server-recommended file preview toolbar entries against `usePublicUIPlacements`
// under Option A per-client scopes (`web:regular` / `web:compact`) with zero-disturbance bundled fallback.
import type { PublicPlacements } from "../../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../../lib/ui-placements-wire";

export const FILE_PREVIEW_TOOLBAR_REGION = "core/files.preview-toolbar" satisfies WebUIPlacementRegionID;

export const FILE_VIEW_MODE = "core/files.view-mode" satisfies WebUIPlacementEntryID;
export const FILE_EDIT = "core/files.edit" satisfies WebUIPlacementEntryID;
export const FILE_REVIEW_COMMENTS = "core/files.review-comments" satisfies WebUIPlacementEntryID;
export const FILE_PUBLISH_REVIEW = "core/files.publish-review" satisfies WebUIPlacementEntryID;
export const FILE_PREVIEW_RELOAD = "core/files.preview-reload" satisfies WebUIPlacementEntryID;
export const FILE_PREVIEW_HISTORY = "core/files.preview-history" satisfies WebUIPlacementEntryID;
export const FILE_PREVIEW_PORT = "core/files.preview-port" satisfies WebUIPlacementEntryID;
export const FILE_ARCHIVE_ENTRY_DOWNLOAD = "core/files.archive-entry-download" satisfies WebUIPlacementEntryID;
export const FILE_ARCHIVE_FILTER = "core/files.archive-filter" satisfies WebUIPlacementEntryID;

export const filePreviewToolbarPlacementBinding = {
  region: FILE_PREVIEW_TOOLBAR_REGION,
  entries: {
    [FILE_VIEW_MODE]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [FILE_EDIT]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [FILE_REVIEW_COMMENTS]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [FILE_PUBLISH_REVIEW]: { defaultVisibility: "more" as UIPlacementVisibility },
    [FILE_PREVIEW_RELOAD]: { defaultVisibility: "more" as UIPlacementVisibility },
    [FILE_PREVIEW_HISTORY]: { defaultVisibility: "more" as UIPlacementVisibility },
    [FILE_PREVIEW_PORT]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [FILE_ARCHIVE_ENTRY_DOWNLOAD]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [FILE_ARCHIVE_FILTER]: { defaultVisibility: "pinned" as UIPlacementVisibility },
  },
} as const;

export type FilePreviewToolbarEntryID = keyof typeof filePreviewToolbarPlacementBinding.entries;

export type FileViewHeaderEntryID =
  | typeof FILE_VIEW_MODE
  | typeof FILE_EDIT
  | typeof FILE_REVIEW_COMMENTS
  | typeof FILE_PUBLISH_REVIEW
  | typeof FILE_PREVIEW_RELOAD
  | typeof FILE_PREVIEW_HISTORY;

const HEADER_ENTRIES: readonly FileViewHeaderEntryID[] = [
  FILE_VIEW_MODE,
  FILE_EDIT,
  FILE_REVIEW_COMMENTS,
  FILE_PUBLISH_REVIEW,
  FILE_PREVIEW_RELOAD,
  FILE_PREVIEW_HISTORY,
];
const HEADER_ENTRY_SET = new Set<string>(HEADER_ENTRIES);
const KNOWN_ENTRIES = new Set<string>(Object.keys(filePreviewToolbarPlacementBinding.entries));

const BUNDLED_PINNED: readonly FileViewHeaderEntryID[] = [
  FILE_VIEW_MODE,
  FILE_EDIT,
  FILE_REVIEW_COMMENTS,
  FILE_PUBLISH_REVIEW,
];

const BUNDLED_HIDDEN: ReadonlySet<FilePreviewToolbarEntryID> = new Set([
  FILE_PREVIEW_RELOAD,
  FILE_PREVIEW_HISTORY,
]);

const BUNDLED_VISIBILITY: Readonly<Record<FilePreviewToolbarEntryID, UIPlacementVisibility>> = {
  [FILE_VIEW_MODE]: "pinned",
  [FILE_EDIT]: "pinned",
  [FILE_REVIEW_COMMENTS]: "pinned",
  [FILE_PUBLISH_REVIEW]: "pinned",
  [FILE_PREVIEW_RELOAD]: "hidden",
  [FILE_PREVIEW_HISTORY]: "hidden",
  [FILE_PREVIEW_PORT]: "pinned",
  [FILE_ARCHIVE_ENTRY_DOWNLOAD]: "pinned",
  [FILE_ARCHIVE_FILTER]: "pinned",
};

export interface ProjectedFilePreviewToolbar {
  /** Governed FileView header entries shown directly in the header, in projected order. */
  pinned: readonly FileViewHeaderEntryID[];
  /** Governed FileView header entries tucked into the header overflow (`⋯`) menu, in projected order. */
  more: readonly FileViewHeaderEntryID[];
  /** Governed entries hidden from their host surface. */
  hidden: ReadonlySet<FilePreviewToolbarEntryID>;
  /** Effective visibility per entry across FileView, PreviewPanel, and ArchiveView. */
  visibility: Readonly<Record<FilePreviewToolbarEntryID, UIPlacementVisibility>>;
  /** Effective visibility for the PreviewPanel server/port switcher (`core/files.preview-port`). */
  previewPort: UIPlacementVisibility;
  /** Effective visibility for ArchiveView per-entry download buttons (`core/files.archive-entry-download`). */
  archiveEntryDownload: UIPlacementVisibility;
  /** Effective visibility for ArchiveView entry filter input (`core/files.archive-filter`). */
  archiveFilter: UIPlacementVisibility;
  /** Effective exposure cap when provided by the layout bucket. */
  limit?: number;
}

const BUNDLED_RESULT: ProjectedFilePreviewToolbar = {
  pinned: BUNDLED_PINNED,
  more: [],
  hidden: BUNDLED_HIDDEN,
  visibility: BUNDLED_VISIBILITY,
  previewPort: "pinned",
  archiveEntryDownload: "pinned",
  archiveFilter: "pinned",
};

/** Project `core/files.preview-toolbar` for the active Web form factor, falling back to bundled defaults before Hub data arrives. */
export function projectFilePreviewToolbar(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedFilePreviewToolbar {
  if (!placements) return BUNDLED_RESULT;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === FILE_PREVIEW_TOOLBAR_REGION);
  if (!bucket) return BUNDLED_RESULT;

  const rawPinned: FileViewHeaderEntryID[] = [];
  const rawMore: FileViewHeaderEntryID[] = [];
  const liveTail = new Map<FilePreviewToolbarEntryID, UIPlacementVisibility>();
  const liveHeader = new Set<FileViewHeaderEntryID>();

  for (const entry of bucket.entries ?? []) {
    if (!entry.binding?.hosts.includes("web") || !KNOWN_ENTRIES.has(entry.id) || !entry.visibility) continue;
    const id = entry.id as FilePreviewToolbarEntryID;
    if (HEADER_ENTRY_SET.has(id)) {
      const hid = id as FileViewHeaderEntryID;
      liveHeader.add(hid);
      if (entry.visibility === "pinned") rawPinned.push(hid);
      else if (entry.visibility === "more") rawMore.push(hid);
    } else {
      liveTail.set(id, entry.visibility);
    }
  }

  const cap = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const pinned = cap !== undefined ? rawPinned.slice(0, cap) : rawPinned;
  const spilled = cap !== undefined ? rawPinned.slice(cap) : [];
  const more = [...spilled, ...rawMore];

  // Tail controls keep their bundled `pinned` default until explicitly adopted or overridden on the Hub,
  // avoiding upgrade surprises when an older baseline only carries the original six FileView header entries.
  const previewPort = liveTail.get(FILE_PREVIEW_PORT) ?? "pinned";
  const archiveEntryDownload = liveTail.get(FILE_ARCHIVE_ENTRY_DOWNLOAD) ?? "pinned";
  const archiveFilter = liveTail.get(FILE_ARCHIVE_FILTER) ?? "pinned";

  const pinnedSet = new Set<FileViewHeaderEntryID>(pinned);
  const moreSet = new Set<FileViewHeaderEntryID>(more);
  const visibility: Record<FilePreviewToolbarEntryID, UIPlacementVisibility> = {
    [FILE_VIEW_MODE]: pinnedSet.has(FILE_VIEW_MODE) ? "pinned" : moreSet.has(FILE_VIEW_MODE) ? "more" : "hidden",
    [FILE_EDIT]: pinnedSet.has(FILE_EDIT) ? "pinned" : moreSet.has(FILE_EDIT) ? "more" : "hidden",
    [FILE_REVIEW_COMMENTS]: pinnedSet.has(FILE_REVIEW_COMMENTS) ? "pinned" : moreSet.has(FILE_REVIEW_COMMENTS) ? "more" : "hidden",
    [FILE_PUBLISH_REVIEW]: pinnedSet.has(FILE_PUBLISH_REVIEW) ? "pinned" : moreSet.has(FILE_PUBLISH_REVIEW) ? "more" : "hidden",
    [FILE_PREVIEW_RELOAD]: pinnedSet.has(FILE_PREVIEW_RELOAD) ? "pinned" : moreSet.has(FILE_PREVIEW_RELOAD) ? "more" : "hidden",
    [FILE_PREVIEW_HISTORY]: pinnedSet.has(FILE_PREVIEW_HISTORY) ? "pinned" : moreSet.has(FILE_PREVIEW_HISTORY) ? "more" : "hidden",
    [FILE_PREVIEW_PORT]: previewPort,
    [FILE_ARCHIVE_ENTRY_DOWNLOAD]: archiveEntryDownload,
    [FILE_ARCHIVE_FILTER]: archiveFilter,
  };

  const hidden = new Set<FilePreviewToolbarEntryID>();
  for (const id of HEADER_ENTRIES) {
    if (!pinnedSet.has(id) && !moreSet.has(id)) hidden.add(id);
  }
  if (previewPort === "hidden") hidden.add(FILE_PREVIEW_PORT);
  if (archiveEntryDownload === "hidden") hidden.add(FILE_ARCHIVE_ENTRY_DOWNLOAD);
  if (archiveFilter === "hidden") hidden.add(FILE_ARCHIVE_FILTER);
  void liveHeader;

  return {
    pinned,
    more,
    hidden,
    visibility,
    previewPort,
    archiveEntryDownload,
    archiveFilter,
    limit: bucket.limit,
  };
}
