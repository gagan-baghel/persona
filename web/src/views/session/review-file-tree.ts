// ReviewPanel's changed-file tree (#19588): adapt the shared code tree to git review files, with case-insensitive
// path filtering and the same folded directory chains, stable directory-first ordering, status letters and line totals.
import { buildTree, statusMark, type FileStatus, type TreeEntry, type TreeNode } from "../../lib/code-view";
import type { GitReviewFile } from "../../lib/session-review";

export const REVIEW_TREE_WIDTH_KEY = "persona.review.treeWidth";
export const REVIEW_TREE_OPEN_KEY = "persona.review.treeOpen";
export const REVIEW_SINGLE_FILE_KEY = "persona.review.singleFile";

export type ReviewTreeFile = Pick<GitReviewFile, "path" | "old_path" | "status" | "added" | "deleted" | "binary" | "generated">;

/** The file as the shared code tree draws it. */
export function reviewTreeEntry(file: ReviewTreeFile): TreeEntry {
  return {
    path: file.path,
    status: file.status,
    additions: file.added,
    deletions: file.deleted,
    generated: file.generated,
  };
}

/** Files whose whole path contains the query, ignoring case; the review's file order is retained for prev/next. */
export function filterReviewFiles<T extends ReviewTreeFile>(files: readonly T[], query: string): T[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return [...files];
  return files.filter((file) => file.path.toLowerCase().includes(needle));
}

/** Directories first and alphabetical at each level; a chain of single-child directories becomes one node. */
export function buildReviewFileTree(files: readonly ReviewTreeFile[], query = ""): TreeNode[] {
  return buildTree(filterReviewFiles(files, query).map(reviewTreeEntry));
}

/** M/A/D/R (and the shared fallback for other statuses), kept identical to the diff card's status mark. */
export function reviewStatusMark(status?: FileStatus) {
  return statusMark(status);
}

type ReviewKeyEvent = {
  target: EventTarget | null;
  key: string;
  isComposing?: boolean;
  keyCode: number;
};

/** True when a keyboard event came from a field or editable region whose arrows belong to the text. */
export function reviewKeyIsEditable(target: EventTarget | null): boolean {
  return target instanceof Element && Boolean(target.closest("input,textarea,select,[contenteditable]:not([contenteditable='false']),[role='separator']"));
}

/** Left/right file stepping, never while typing, composing IME text, or using the tree resize separator. */
export function reviewFileKeyStep(event: ReviewKeyEvent): -1 | 0 | 1 {
  if (event.isComposing || event.keyCode === 229 || reviewKeyIsEditable(event.target)) return 0;
  if (event.key === "ArrowLeft") return -1;
  if (event.key === "ArrowRight") return 1;
  return 0;
}
