// A review meeting call answered in this browser (#19127; docs/assistant/weekly-review.md "On the web"): the core hands
// it over (core/module-host.ts takeAnsweredCall, the module's `callKinds`), this keeps what its page needs (the review,
// the call's conversation, how long it may last) and opens the review's call page, /reviews/<id>/call/<call id>, where
// Persona walks the review. A call whose review the hub did not name is left to the shell's voice.
import type { AnsweredCall } from "../../core/module-host";
import { navigate } from "../../lib/router";
import { reviewPath } from "./api";

/** The owner's ten minutes when the hub does not say (`max_seconds`). */
export const MAX_SECONDS = 600;

export interface ReviewCall {
  id: string;
  review: string;
  machineId?: string;
  conversationId?: string;
  maxSeconds: number;
  /** When it was answered (ms), for its clock and its length. */
  answeredAt: number;
}

const calls = new Map<string, ReviewCall>();

/** The review's call page. */
export const reviewCallPath = (review: string, call: string) => `${reviewPath(review)}/call/${encodeURIComponent(call)}`;

/** Takes on an answered review call: kept for its page, which it opens; false without the review's id. */
export function takeReviewCall(call: AnsweredCall, now = Date.now()): boolean {
  const review = typeof call.info.review === "string" ? call.info.review.trim() : "";
  if (!review) return false;
  const max = Number(call.info.max_seconds);
  calls.set(call.id, {
    id: call.id, review, machineId: call.machineId, conversationId: call.conversationId,
    maxSeconds: Number.isFinite(max) && max > 0 ? max : MAX_SECONDS, answeredAt: now,
  });
  navigate(reviewCallPath(review, call.id));
  return true;
}

/** The call taken on here (none after a reload: the page then shows the review as it is). */
export function reviewCall(id: string): ReviewCall | undefined {
  return calls.get(id);
}

/** The call is over: its page shows the review again. */
export function forgetReviewCall(id: string): void {
  calls.delete(id);
}
