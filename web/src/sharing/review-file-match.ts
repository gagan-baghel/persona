// Which review share a file in the viewer belongs to (FileView's banner): only the file viewer asks, so it stays off the
// first screen, away from the unread count the sidebar reads (review-unread.ts).
import type { ReviewSnapshotSummary } from "./review-client";

export function matchReviewSnapshotForFile(
  reviews: readonly ReviewSnapshotSummary[],
  opts: { mid?: string; path?: string; markdownTitle?: string },
): ReviewSnapshotSummary | null {
  if (!Array.isArray(reviews) || reviews.length === 0) return null;
  const path = opts.path?.trim() ?? "";
  const mid = opts.mid?.trim() ?? "";
  const title = opts.markdownTitle?.trim() ?? "";
  let best: { item: ReviewSnapshotSummary; score: number } | null = null;
  for (const r of reviews) {
    if (r.status === "revoked") continue;
    if (mid && r.source_machine && r.source_machine !== mid) continue;
    if (path && r.source_item_id && r.source_item_id !== path) continue;
    const sameItem = Boolean(path && r.source_item_id && r.source_item_id === path);
    const sameTitle = Boolean(title && r.title === title);
    if (!sameItem && !sameTitle) continue;
    const sameMachine = Boolean(!mid || !r.source_machine || r.source_machine === mid);
    const score = (sameItem ? 1000 : 100) + (sameMachine ? 200 : 0);
    if (!best) {
      best = { item: r, score };
      continue;
    }
    if (score !== best.score) {
      if (score > best.score) best = { item: r, score };
      continue;
    }
    const unreadDiff = (Number(r.unread_comment_count) || 0) - (Number(best.item.unread_comment_count) || 0);
    if (unreadDiff !== 0) {
      if (unreadDiff > 0) best = { item: r, score };
      continue;
    }
    const countDiff = (r.comment_count || 0) - (best.item.comment_count || 0);
    if (countDiff !== 0) {
      if (countDiff > 0) best = { item: r, score };
      continue;
    }
    if (r.created_at > best.item.created_at) {
      best = { item: r, score };
    }
  }
  return best?.item ?? null;
}
