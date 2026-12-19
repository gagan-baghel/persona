export interface ReviewAssetMeta {
  id: string;
  original_ref: string;
  filename: string;
  mime_type: string;
  size_bytes: number;
}

export interface ReviewCommentItem {
  id: string;
  parent_id: string | null;
  section_key: string;
  section_label?: string;
  author_name: string;
  author_role?: "reviewer" | "owner";
  body: string;
  is_mine: boolean;
  created_at: string;
  quote_text?: string;
  quote_prefix?: string;
  quote_suffix?: string;
  quote_start?: number | null;
  quote_end?: number | null;
  invite_label?: string;
  resolution_status?: "open" | "in_progress" | "resolved" | "wontfix";
  resolution_note?: string;
  resolved_at?: string | null;
}

export interface ReviewViewerInfo {
  display_name: string;
  has_name: boolean;
  invited_as?: string;
}

export type ReviewViewer = ReviewViewerInfo;

export interface CreatePublicCommentInput {
  section_key: string;
  parent_id?: string | null;
  body: string;
  display_name?: string;
  quote_text?: string;
  quote_prefix?: string;
  quote_suffix?: string;
  quote_start?: number | null;
  quote_end?: number | null;
}

export interface ReviewDocumentData {
  id: string;
  title: string;
  markdown: string;
  locked: boolean;
  expires_at: string | null;
  created_at: string;
  assets: ReviewAssetMeta[];
}

export interface PublicReviewPayload {
  status: "active" | "locked" | "passcode_required";
  requires_passcode: boolean;
  unlocked: boolean;
  locked?: boolean;
  review?: ReviewDocumentData;
  comments?: ReviewCommentItem[];
  viewer: ReviewViewerInfo;
}

export class ReviewApiError extends Error {
  constructor(
    readonly code: string,
    readonly status: number,
    readonly retryAfterSeconds = 0,
  ) {
    super(code);
  }
}

const INVITE_TOKEN_RE = /^[A-Za-z0-9._-]{8,512}$/;

/** Extracts and validates a signed `?inv=<token>` query parameter. */
export function extractInviteToken(search?: string): string {
  const rawSearch = search !== undefined
    ? search
    : (typeof window !== "undefined" ? window.location.search : "");
  if (!rawSearch) return "";
  const val = new URLSearchParams(rawSearch).get("inv")?.trim() ?? "";
  return INVITE_TOKEN_RE.test(val) ? val : "";
}

function inviteStorageKey(token: string): string {
  return `persona-review-invite:${token.slice(0, 16)}`;
}

/** Resolves the invite token from URL search params, falling back to tab-scoped sessionStorage. */
export function resolveInviteToken(token: string, search?: string): string {
  const fromSearch = extractInviteToken(search);
  if (fromSearch) {
    if (token && typeof sessionStorage !== "undefined") {
      try {
        sessionStorage.setItem(inviteStorageKey(token), fromSearch);
      } catch {
        // Ignore storage errors in restricted contexts.
      }
    }
    return fromSearch;
  }
  if (token && typeof sessionStorage !== "undefined") {
    try {
      const saved = sessionStorage.getItem(inviteStorageKey(token))?.trim() ?? "";
      if (INVITE_TOKEN_RE.test(saved)) return saved;
    } catch {
      // Ignore storage errors in restricted contexts.
    }
  }
  return "";
}

/** Builds X-Review-Invite request headers when a valid signed invite token is present. */
export function reviewInviteHeaders(token: string, inviteToken?: string): Record<string, string> {
  const inv = inviteToken !== undefined
    ? (INVITE_TOKEN_RE.test(inviteToken.trim()) ? inviteToken.trim() : "")
    : resolveInviteToken(token);
  return inv ? { "X-Review-Invite": inv } : {};
}

export function reviewAssetURL(token: string, assetId: string): string {
  return `/api/public/reviews/${encodeURIComponent(token)}/assets/${encodeURIComponent(assetId)}`;
}

export function reviewAssetFetchInit(token: string, inviteToken?: string): RequestInit {
  return {
    credentials: "same-origin",
    cache: "no-store",
    redirect: "error",
    headers: {
      ...reviewInviteHeaders(token, inviteToken),
    },
  };
}

export function fetchPublicAsset(token: string, assetId: string, inviteToken?: string): Promise<Response> {
  return fetch(reviewAssetURL(token, assetId), reviewAssetFetchInit(token, inviteToken));
}

async function callPublicReview<T>(path: string, init?: RequestInit, inviteHeaders?: Record<string, string>): Promise<T> {
  const res = await fetch(path, {
    ...init,
    credentials: "same-origin",
    cache: "no-store",
    redirect: "error",
    headers: {
      Accept: "application/json",
      ...(init?.body ? { "Content-Type": "application/json" } : {}),
      ...(inviteHeaders ?? {}),
      ...(init?.headers ?? {}),
    },
  });
  const retryAfter = Number(res.headers.get("Retry-After") ?? "0") || 0;
  let data: Record<string, unknown> = {};
  try {
    data = (await res.json()) as Record<string, unknown>;
  } catch {
    throw new ReviewApiError("invalid_response", res.status, retryAfter);
  }
  if (!res.ok) {
    throw new ReviewApiError(typeof data.code === "string" ? data.code : "request_failed", res.status, retryAfter);
  }
  return data as T;
}

export function fetchPublicReview(token: string, inviteToken?: string): Promise<PublicReviewPayload> {
  return callPublicReview<PublicReviewPayload>(
    `/api/public/reviews/${encodeURIComponent(token)}`,
    undefined,
    reviewInviteHeaders(token, inviteToken),
  );
}

export function unlockPublicReview(token: string, passcode: string, inviteToken?: string): Promise<{ unlocked: boolean }> {
  return callPublicReview<{ unlocked: boolean }>(
    `/api/public/reviews/${encodeURIComponent(token)}/unlock`,
    {
      method: "POST",
      body: JSON.stringify({ passcode }),
    },
    reviewInviteHeaders(token, inviteToken),
  );
}

export function updatePublicProfile(token: string, displayName: string, inviteToken?: string): Promise<{ viewer: ReviewViewerInfo }> {
  return callPublicReview<{ viewer: ReviewViewerInfo }>(
    `/api/public/reviews/${encodeURIComponent(token)}/profile`,
    {
      method: "POST",
      body: JSON.stringify({ display_name: displayName }),
    },
    reviewInviteHeaders(token, inviteToken),
  );
}

export function createPublicComment(
  token: string,
  payload: CreatePublicCommentInput,
  inviteToken?: string,
): Promise<{ comment: ReviewCommentItem; viewer: ReviewViewerInfo }> {
  return callPublicReview<{ comment: ReviewCommentItem; viewer: ReviewViewerInfo }>(
    `/api/public/reviews/${encodeURIComponent(token)}/comments`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    reviewInviteHeaders(token, inviteToken),
  );
}
