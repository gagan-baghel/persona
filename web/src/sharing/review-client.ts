import { requestReviewAPI } from "./review-list";

export { listReviewShares, ReviewShareError } from "./review-list";

export interface ReviewAssetUpload {
  original_ref: string;
  filename: string;
  mime_type: string;
  data_base64: string;
}

export interface ReviewSnapshotSummary {
  id: string;
  token_preview: string;
  title: string;
  source_machine?: string;
  source_session?: string;
  source_item_id?: string;
  supersedes_snapshot_id?: string;
  has_passcode: boolean;
  locked: boolean;
  status: "active" | "locked" | "expired" | "revoked";
  expires_at: string | null;
  revoked_at: string | null;
  owner_seen_at?: string | null;
  created_at: string;
  updated_at: string;
  comment_count: number;
  unread_comment_count?: number;
  open_comment_count?: number;
  resolved_comment_count?: number;
  asset_count: number;
}

export interface ReviewSnapshotDetail extends ReviewSnapshotSummary {
  markdown: string;
}

export interface ReviewAssetInfo {
  id: string;
  original_ref: string;
  filename: string;
  mime_type: string;
  size_bytes: number;
}

export type ReviewResolutionStatus = "open" | "in_progress" | "resolved" | "wontfix";

export interface ReviewExternalComment {
  id: string;
  parent_id: string | null;
  section_key: string;
  section_label?: string;
  author_name: string;
  author_role?: "reviewer" | "owner";
  visibility?: "public" | "internal";
  body: string;
  quote_text?: string;
  quote_prefix?: string;
  quote_suffix?: string;
  quote_start?: number | null;
  quote_end?: number | null;
  invite_id?: string;
  invite_label?: string;
  resolution_status?: ReviewResolutionStatus;
  resolution_note?: string;
  resolved_by?: string;
  resolved_at?: string | null;
  resolved_in_snapshot_id?: string;
  created_at: string;
  updated_at?: string;
}

export interface ReviewCommentEvent {
  id: string;
  snapshot_id: string;
  comment_id: string;
  actor_role: "owner" | "reviewer" | "assistant" | "system";
  actor_name: string;
  event_kind: "status_change" | "resolution_note" | "linked_snapshot" | "handoff_session" | "reply";
  from_status?: string;
  to_status?: string;
  note?: string;
  ref_snapshot_id?: string;
  ref_session_id?: string;
  created_at: string;
}

export interface ReviewInviteSummary {
  id: string;
  snapshot_id: string;
  reviewer_label: string;
  bypass_passcode: boolean;
  signed_token: string;
  status: "active" | "expired" | "revoked";
  expires_at: string | null;
  revoked_at: string | null;
  last_used_at: string | null;
  created_at: string;
}

export function createReviewShare(payload: {
  title: string;
  markdown: string;
  source_machine?: string;
  source_session?: string;
  source_item_id?: string;
  supersedes_snapshot_id?: string;
  passcode?: string;
  expires_in_hours?: number;
  confirmed: boolean;
  assets: ReviewAssetUpload[];
}): Promise<{ review: ReviewSnapshotSummary; public_url: string }> {
  return requestReviewAPI("/review-shares", "POST", payload);
}

export function getReviewShare(id: string): Promise<{
  review: ReviewSnapshotDetail;
  assets: ReviewAssetInfo[];
  comments: ReviewExternalComment[];
  events?: ReviewCommentEvent[];
  invites?: ReviewInviteSummary[];
  section_titles?: Record<string, string>;
}> {
  return requestReviewAPI(`/review-shares/${encodeURIComponent(id)}`);
}

export function createOwnerReviewComment(
  reviewId: string,
  payload: {
    parent_id?: string | null;
    section_key?: string;
    body: string;
    author_name?: string;
    visibility?: "public" | "internal";
  },
): Promise<{ comment: ReviewExternalComment }> {
  return requestReviewAPI(`/review-shares/${encodeURIComponent(reviewId)}/comments`, "POST", payload);
}

export function updateReviewCommentResolution(
  reviewId: string,
  commentId: string,
  payload: {
    resolution_status?: ReviewResolutionStatus;
    resolution_note?: string;
    resolved_in_snapshot_id?: string;
    handoff_session_id?: string;
    actor_name?: string;
  },
): Promise<{ comment: ReviewExternalComment; event: ReviewCommentEvent }> {
  return requestReviewAPI(
    `/review-shares/${encodeURIComponent(reviewId)}/comments/${encodeURIComponent(commentId)}/resolution`,
    "PATCH",
    payload,
  );
}

export function markReviewShareSeen(id: string): Promise<{ review: ReviewSnapshotSummary }> {
  return requestReviewAPI(`/review-shares/${encodeURIComponent(id)}/seen`, "POST");
}

export function updateReviewShare(
  id: string,
  patch: { locked?: boolean; passcode?: string; clear_passcode?: boolean; title?: string },
): Promise<{ review: ReviewSnapshotSummary }> {
  return requestReviewAPI(`/review-shares/${encodeURIComponent(id)}`, "PATCH", patch);
}

export function revokeReviewShare(id: string): Promise<{ review: ReviewSnapshotSummary }> {
  return requestReviewAPI(`/review-shares/${encodeURIComponent(id)}`, "DELETE");
}

export function createReviewInvite(
  reviewId: string,
  body: { reviewer_label: string; bypass_passcode?: boolean; expires_in_hours?: number | null },
): Promise<{ invite: ReviewInviteSummary }> {
  return requestReviewAPI(`/review-shares/${encodeURIComponent(reviewId)}/invites`, "POST", body);
}

export function listReviewInvites(reviewId: string): Promise<{ invites: ReviewInviteSummary[] }> {
  return requestReviewAPI(`/review-shares/${encodeURIComponent(reviewId)}/invites`);
}

export function revokeReviewInvite(reviewId: string, inviteId: string): Promise<{ invite: ReviewInviteSummary }> {
  return requestReviewAPI(
    `/review-shares/${encodeURIComponent(reviewId)}/invites/${encodeURIComponent(inviteId)}`,
    "DELETE",
  );
}

export function triggerReviewDigest(reviewId: string): Promise<{
  digested_count: number;
  total_comments: number;
  summary: string;
  notified: boolean;
}> {
  return requestReviewAPI(`/review-shares/${encodeURIComponent(reviewId)}/digest`, "POST");
}

export function buildSignedInviteURL(baseURL: string, signedToken: string): string {
  const base = baseURL.trim();
  const token = signedToken.trim();
  if (!base || !token) return base;
  const hasScheme = /^[a-zA-Z][a-zA-Z\d+\-.]*:/.test(base);
  try {
    const parsed = new URL(base, hasScheme ? undefined : "https://placeholder.local");
    parsed.searchParams.set("inv", token);
    if (hasScheme) return parsed.toString();
    const rel = `${parsed.pathname}${parsed.search}${parsed.hash}`;
    return base.startsWith("/") ? rel : rel.replace(/^\//, "");
  } catch {
    const [beforeHash, hash] = base.split("#", 2);
    const sep = beforeHash.includes("?") ? "&" : "?";
    return `${beforeHash}${sep}inv=${encodeURIComponent(token)}${hash !== undefined ? `#${hash}` : ""}`;
  }
}
