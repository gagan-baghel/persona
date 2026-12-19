import { latestReview } from "./supervision";
import type { Todo } from "./todos";

function clean(text: string | undefined): string {
  return text?.trim() ?? "";
}

/** The reason the hub projected for a Needs-you row (`view.line.args.text`), when it has one. Decision and question
 *  rows render their own cards; this is the fallback for a stopped or otherwise waiting task with no open ask. */
export function projectedWaitingReason(todo: Pick<Todo, "view">): string {
  return clean(todo.view?.line?.args?.text);
}

/** The newest conclusion the task ledger can show: the latest review's verdict words, or the completion check's
 *  reason when that check is newer (a reopened task can have an accepted review and a later not-done check).
 *  Empty when neither exists. */
export function latestTaskConclusion(todo: Pick<Todo, "supervision" | "check">): string {
  const review = latestReview(todo.supervision);
  const reviewText = clean(review?.reason) || clean(review?.note);
  const checkText = clean(todo.check?.reason);
  const reviewAt = Date.parse(review?.at ?? "") || 0;
  const checkAt = Date.parse(todo.check?.at ?? "") || 0;
  return checkAt > reviewAt ? checkText || reviewText : reviewText || checkText;
}

/** Both lines for a quiet Needs-you body, without repeating the same sentence twice. */
export function needsYouSummary(todo: Pick<Todo, "view" | "supervision" | "check">): { reason: string; conclusion: string } {
  const reason = projectedWaitingReason(todo);
  let conclusion = latestTaskConclusion(todo);
  if (conclusion === reason) conclusion = "";
  return { reason, conclusion };
}
