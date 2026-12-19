// An independent, read-only review of one Agent session's work (#1808). The hub owns the reviewer and its lifecycle;
// the web asks for availability only while the session menu is open and starts one only from that menu.
import { api, enc } from "./api";
import { isSessionReview } from "./types";

export { isSessionReview };

export interface SessionReviewOption {
  launcher: string;
  label: string;
  agent?: string;
}

export interface SessionReviewStatus {
  running: boolean;
  has_changes: boolean;
  not_git_repo?: boolean;
  started_at?: string;
  default_launcher?: string;
  default_model?: string;
  default_effort?: string;
  reviewers?: SessionReviewOption[];
}

export interface SessionReviewStartOptions {
  provider?: string;
  launcher?: string;
  model?: string;
  effort?: string;
}

export function sessionReviewRoute(mid: string, sid: string): string {
  return `/sessions/${enc(mid)}/${enc(sid)}/review`;
}

export function loadSessionReview(mid: string, sid: string): Promise<SessionReviewStatus> {
  return api<SessionReviewStatus>(sessionReviewRoute(mid, sid));
}

export function startSessionReview(mid: string, sid: string, opts?: SessionReviewStartOptions): Promise<unknown> {
  const hasOpts = Boolean(opts && (opts.provider || opts.launcher || opts.model || opts.effort));
  return api<unknown>(sessionReviewRoute(mid, sid), hasOpts ? { method: "POST", json: opts } : { method: "POST" });
}
