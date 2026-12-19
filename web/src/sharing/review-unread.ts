import { useEffect, useSyncExternalStore } from "react";
import { getToken } from "../lib/api";
import type { ReviewSnapshotSummary } from "./review-client";
import { listReviewShares } from "./review-list";

const POLL_MS = 45_000;

let unreadTotal = 0;
let cachedReviews: ReviewSnapshotSummary[] = [];
let listeners = new Set<() => void>();
let inFlight: Promise<void> | null = null;
let mountCount = 0;
let pollTimer: ReturnType<typeof setInterval> | null = null;

function notifyListeners() {
  for (const fn of listeners) fn();
}

export function sumUnreadReviewComments(reviews: readonly ReviewSnapshotSummary[] | undefined): number {
  if (!Array.isArray(reviews)) return 0;
  let total = 0;
  for (const r of reviews) {
    if (r.status === "revoked" || r.status === "expired") continue;
    total += Math.max(0, Number(r.unread_comment_count) || 0);
  }
  return total;
}

export function setReviewsUnreadCount(next: number) {
  const normalized = Math.max(0, Math.floor(next) || 0);
  if (normalized === unreadTotal) return;
  unreadTotal = normalized;
  notifyListeners();
}

export function setReviewSnapshotsCache(reviews: ReviewSnapshotSummary[]) {
  cachedReviews = reviews;
  unreadTotal = sumUnreadReviewComments(reviews);
  notifyListeners();
}

export function resetReviewsUnreadForTest() {
  unreadTotal = 0;
  cachedReviews = [];
  inFlight = null;
  notifyListeners();
}

export async function refreshReviewsUnread(): Promise<void> {
  if (!getToken()) {
    if (unreadTotal !== 0 || cachedReviews.length > 0) {
      cachedReviews = [];
      unreadTotal = 0;
      notifyListeners();
    }
    return;
  }
  if (inFlight) return inFlight;
  inFlight = listReviewShares()
    .then((res) => {
      if (Array.isArray(res?.reviews)) {
        setReviewSnapshotsCache(res.reviews);
      }
    })
    .catch(() => {
      // Non-fatal: keep last known badge count across transient network blips.
    })
    .finally(() => {
      inFlight = null;
    });
  return inFlight;
}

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

function handleVisibilityOrFocus() {
  if (typeof document === "undefined" || document.visibilityState !== "hidden") {
    void refreshReviewsUnread();
  }
}

function useReviewLifecycle() {
  useEffect(() => {
    mountCount++;
    if (mountCount === 1) {
      void refreshReviewsUnread();
      if (typeof window !== "undefined") {
        window.addEventListener("focus", handleVisibilityOrFocus);
      }
      if (typeof document !== "undefined") {
        document.addEventListener("visibilitychange", handleVisibilityOrFocus);
      }
      pollTimer = setInterval(() => {
        if (typeof document === "undefined" || document.visibilityState !== "hidden") {
          void refreshReviewsUnread();
        }
      }, POLL_MS);
    }
    return () => {
      mountCount--;
      if (mountCount === 0) {
        if (pollTimer) {
          clearInterval(pollTimer);
          pollTimer = null;
        }
        if (typeof window !== "undefined") {
          window.removeEventListener("focus", handleVisibilityOrFocus);
        }
        if (typeof document !== "undefined") {
          document.removeEventListener("visibilitychange", handleVisibilityOrFocus);
        }
      }
    };
  }, []);
}

export function useReviewsUnread(): number {
  const count = useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => {
        listeners.delete(cb);
      };
    },
    () => unreadTotal,
    () => 0,
  );
  useReviewLifecycle();
  return count;
}

const EMPTY_REVIEWS: ReviewSnapshotSummary[] = [];

export function useReviewSnapshots(): ReviewSnapshotSummary[] {
  const list = useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => {
        listeners.delete(cb);
      };
    },
    () => cachedReviews,
    () => EMPTY_REVIEWS,
  );
  useReviewLifecycle();
  return list;
}
