// A task's status in words for the Tasks pages (#24266): the hub's Core phase, and for an idle task why it is idle, so
// work an Agent already did does not read "not started". An older hub sends no `idle`: the phase alone, as before.
import { t } from "../../i18n";
import { stateName } from "../../lib/state-labels";
import { parseCoreTaskIdleReason, parseCoreTaskPhase, type CoreTaskIdleReason } from "../../lib/task-core-wire";
import { parseTaskWaitKind, type CoreTaskWait } from "../../lib/task-wait-wire";
import type { TaskSummary } from "./types";

/** The words for each reason: the shared state names where one exists (lib/state-labels.ts), the plain idle phase for
 *  a task nobody has started, and the Tasks page's own words for the rest. */
function idleWords(reason: CoreTaskIdleReason): string {
  switch (reason) {
    case "not_started":
      return t("tasks-core.phase_idle");
    case "queued":
      return stateName("queued");
    case "start_failed":
      return stateName("failed");
    case "finished":
      return stateName("follow_up");
    case "stopped":
      return t("tasks-core.idle_stopped");
    case "computer_offline":
      return t("tasks-core.idle_computer_offline");
  }
}

/** Why an idle task is idle, in words; undefined for any other phase, a hub that does not say, or a reason this build
 *  does not know. */
export function taskIdleText(task: Pick<TaskSummary, "phase" | "idle">): string | undefined {
  if (task.phase !== "idle" || !task.idle) return undefined;
  const reason = parseCoreTaskIdleReason(task.idle.reason);
  return typeof reason === "string" ? idleWords(reason) : undefined;
}

/** The task's status label: why it is idle when the hub says, else its phase. */
export function taskStatusLabel(task: Pick<TaskSummary, "phase" | "idle">): string {
  const idle = taskIdleText(task);
  if (idle) return idle;
  const phase = parseCoreTaskPhase(task.phase);
  return typeof phase === "string" ? t(`tasks-core.phase_${phase}`) : t("tasks-core.phase_unknown");
}

/** A second line for a row whose status the row does not spell out (the workspace rail): why it is idle, except
 *  "not started", which is what a plain idle row already means. */
export function taskIdleCue(task: Pick<TaskSummary, "phase" | "idle"> | undefined): string | undefined {
  if (!task || task.idle?.reason === "not_started") return undefined;
  return taskIdleText(task);
}

/** What a waiting task waits for, in words (#26743): the task blocking it when the hub names one ("Blocked by Organize
 *  the test data", "… and 2 more"), else the hub's own reason, else the words for the kind of wait. */
export function taskWaitWords(wait: CoreTaskWait | undefined): string {
  if (!wait) return "";
  const by = (wait.blocked_by ?? []).filter((p) => p.title.trim());
  if (by.length === 1) return t("tasks-core.blocked_by", { title: by[0].title.trim() });
  if (by.length > 1) return t("tasks-core.blocked_by_more", { title: by[0].title.trim(), count: by.length - 1 });
  const reason = wait.reason?.trim();
  if (reason) return reason;
  const kind = parseTaskWaitKind(wait.kind);
  return t(`tasks-core.wait_${typeof kind === "string" ? kind : "unknown"}`);
}
