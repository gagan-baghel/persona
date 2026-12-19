// What raised a supervision digest's task, in words (SupervisionInput, SourceMessage). Only those cards show it, so it
// stays off the first screen, away from the digest parser the transcript reads (supervision-prompt.ts).
import { t } from "../../i18n";
import type { SupervisionTask } from "./supervision-prompt";

const SIGNALS = new Set([
  "all_stopped", "ask", "check", "decision_reply", "estimate_due", "failed", "idle", "inbox",
  "interrupted", "needs_you", "no_progress", "orphaned", "overdue", "park_decided", "parked_due",
  "parked_summary", "pr_conflict", "pr_event", "pr_merged", "report", "review", "review_nudge",
  "stalled", "started", "stuck", "timed_out", "todo_ready", "unjudged",
]);

export function supervisionTriggerLabel(task: SupervisionTask): string {
  if (task.estimatedMinutes !== undefined) return t("chat-supervision.estimate_due_minutes", { minutes: task.estimatedMinutes });
  const signal = SIGNALS.has(task.signal) ? task.signal : "unknown";
  return t(`chat-supervision.signal_${signal}`);
}
