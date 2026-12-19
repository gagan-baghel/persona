import type { AgentPhase } from "./agent-view-wire";
// The one set of names for an agent's and a task's state on the web (#3415; docs/protocol/i18n.md "Agent states",
// docs/protocol/agent-states.md): every page takes its state words from here, so a state is never Needs you on one page and Waiting for you
// on the next. The words are in lib-state-labels.json; state-labels.test.ts keeps other namespaces from defining them.
import { formatDate, t } from "../i18n";
import type { TodoWait, TodoWaitKind } from "./todo-wait-wire";
import type { StatusMarkState } from "./types";

/** An agent's state (StatusMarkState), Waiting, Waiting in the background (#6045), Awaiting reply (#5096), Just finished (an agent's turn or a to-do, #9751), and the states only a task or a summary has: Done, Interrupted, Follow-up, Not started, Didn't start. A task whose agent waits to be brought back (#3274) is named by what it waits on (waitName). */
export type StateName = StatusMarkState | "waiting" | "bg_waiting" | "awaits_reply" | "just_finished" | "done" | "interrupted" | "follow_up" | "not_started" | "queued" | "failed";

export function stateName(s: StateName): string {
  return t(`lib-state-labels.${s}`);
}

/** What a waiting task waits on (#11090, lib/todo-wait-reason.ts waitReason): its owner (`owner`, the sidebar badge's
 *  waitsOnOwner), a prerequisite, a merge or deploy, something outside Persona, its own background work, the hub's
 *  automatic retry, or nothing it can tell (`unknown`). Only `owner` asks anything of the owner. */
export type LegacyWaitReason = "owner" | "prerequisite" | "delivery" | "external" | "background" | "retry" | "unknown";

export type WaitReason = LegacyWaitReason | TodoWaitKind;

const waitKindLabels: Record<TodoWaitKind, string> = {
  person_reply: "task-wait.kind_person_reply",
  merge_review: "task-wait.kind_merge_review",
  pr_merge: "task-wait.kind_pr_merge",
  external_event: "task-wait.kind_external_event",
  date: "task-wait.kind_date",
  todo_handoff: "task-wait.kind_todo_handoff",
  agent: "task-wait.kind_agent",
  usage_limit: "lib-usage-limit.short",
  parked: "lib-state-labels.waiting",
};

const waitSummaryTemplates: Record<TodoWaitKind, string> = {
  person_reply: "task-wait.summary_person_reply",
  merge_review: "task-wait.summary_merge_review",
  pr_merge: "task-wait.summary_pr_merge",
  external_event: "task-wait.summary_external_event",
  date: "task-wait.summary_date",
  todo_handoff: "task-wait.summary_todo_handoff",
  agent: "task-wait.summary_agent",
  usage_limit: "task-wait.summary_usage_limit",
  parked: "task-wait.summary_external_event",
};

const DATE_ONLY = /^(\d{4})-(\d{2})-(\d{2})$/;
const LOCAL_DATE_TIME = /^(\d{4})-(\d{2})-(\d{2})[ T](\d{2}):(\d{2})(?::(\d{2}))?$/;
const ISO_DATE_TIME = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})$/;
const ALREADY_WAIT_TEXT = /^(?:\u7b49\u5f85|\u7b49\s|waiting\b|awaiting\b)|(?:\u5f85\u3061|\u5f85\u6a5f\u4e2d)$/i;

function formatWaitDateTarget(raw: string, now: number): string | undefined {
  const currentYear = new Date(now).getFullYear();
  const dateOnly = DATE_ONLY.exec(raw);
  if (dateOnly) {
    const year = Number(dateOnly[1]);
    const month = Number(dateOnly[2]);
    const day = Number(dateOnly[3]);
    const d = new Date(year, month - 1, day);
    if (d.getFullYear() !== year || d.getMonth() !== month - 1 || d.getDate() !== day) return undefined;
    return formatDate(d, year === currentYear ? { month: "short", day: "numeric" } : { year: "numeric", month: "short", day: "numeric" }) || undefined;
  }
  const localTime = LOCAL_DATE_TIME.exec(raw);
  if (localTime) {
    const year = Number(localTime[1]);
    const month = Number(localTime[2]);
    const day = Number(localTime[3]);
    const hour = Number(localTime[4]);
    const minute = Number(localTime[5]);
    const second = localTime[6] ? Number(localTime[6]) : 0;
    const d = new Date(year, month - 1, day, hour, minute, second);
    if (
      d.getFullYear() !== year || d.getMonth() !== month - 1 || d.getDate() !== day ||
      d.getHours() !== hour || d.getMinutes() !== minute || d.getSeconds() !== second
    ) return undefined;
    const opts: Intl.DateTimeFormatOptions = { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23" };
    return formatDate(d, year === currentYear ? opts : { year: "numeric", ...opts }) || undefined;
  }
  if (ISO_DATE_TIME.test(raw)) {
    const ms = Date.parse(raw);
    if (!Number.isFinite(ms)) return undefined;
    const d = new Date(ms);
    const opts: Intl.DateTimeFormatOptions = { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23" };
    return formatDate(d, d.getFullYear() === currentYear ? opts : { year: "numeric", ...opts }) || undefined;
  }
  return undefined;
}

/** A waiting task's state word: Waiting on you, Waiting on a prerequisite … Paused (nothing needed from you). */
export function waitName(r: WaitReason): string {
  if (Object.hasOwn(waitKindLabels, r)) return t(waitKindLabels[r as TodoWaitKind]);
  return t(`lib-state-labels.waits_${r}`);
}

export function waitSummary(wait: TodoWait, now = Date.now()): string {
  const kind = serverWaitReason(wait);
  const target = wait.waiting_on?.trim();
  const reason = wait.reason?.trim();
  if (kind === "date") {
    if (target) {
      const time = formatWaitDateTarget(target, now);
      return time ? t("task-wait.summary_date_time", { time }) : t("task-wait.summary_date", { target });
    }
    const scheduled = (wait.wake_at || wait.until)?.trim();
    const time = scheduled ? formatWaitDateTarget(scheduled, now) : undefined;
    if (time) return t("task-wait.summary_date_time", { time });
    return reason || waitName(kind);
  }
  if (target) {
    if ((kind === "external_event" || kind === "parked") && ALREADY_WAIT_TEXT.test(target)) return target;
    return t(waitSummaryTemplates[kind], { target });
  }
  return reason || (wait.watch ? t("task-wait.kind_watch") : waitName(kind));
}

export function serverWaitReason(wait: TodoWait): TodoWaitKind {
  return Object.hasOwn(waitKindLabels, wait.kind) ? wait.kind : "parked";
}

/** The states a list counts in its headers and summaries: "3 need you". */
export type CountedState = "needs_you" | "working" | "bg_waiting" | "unread" | "done";

export function stateCount(s: CountedState, count: number): string {
  return t(`lib-state-labels.count_${s}`, { count });
}

/** The label for marking all finished, unseen agents as seen, optionally with a count. */
export function markAllSeenLabel(count?: number): string {
  return count === undefined ? t("lib-state-labels.mark_all_seen") : t("lib-state-labels.mark_all_seen_count", { count });
}

export function phaseName(phase: AgentPhase): string {
  return phase === "idle" ? t("lib-state-labels.phase_idle") : stateName(phase);
}

export const STATE_LABEL: Record<StatusMarkState, string> = {
  needs_you: stateName("needs_you"),
  working: stateName("working"),
  done: stateName("done"),
  error: stateName("error"),
  unread: stateName("unread"),
  idle: stateName("idle"),
  offline: stateName("offline"),
  unknown: stateName("unknown"),
};
