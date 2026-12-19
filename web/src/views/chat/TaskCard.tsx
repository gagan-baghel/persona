// A task the agent started itself, in the chat where it started it (#5030, after cindy's AgentTaskCard): a subagent's
// (SubagentCard), a child session's (ChildSessionCard) and a workflow run's (WorkflowCallCard) share it. Progress is a
// row, not a card (#24666, the card audit's P6 Q3, the owner 2026-12-06): the status mark, a small kind label and the
// title; a second line with what ran it, what it ran on, what it used and how long it took ("Running for …", each
// second, while it runs); the status word in a right-hand column and a fixed end slot. The row is one button: it opens
// the task in place, or opens where it lives. Several tasks next to each other are rows of one card (TaskCardGroup).
import { createContext, useContext, type ReactNode } from "react";
import { t } from "../../i18n";
import { cx, Spinner, useNow } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { workDuration, type AgentStatus } from "../../lib/work-groups";

/** The status word, the same four on every task card. */
export function taskStatusWord(status: AgentStatus): string {
  return t(`chat-subagentcard.status_${status}`);
}

/** The row's mark: a spinner while it runs, otherwise the outcome's icon; only a failure is red, and a task that is
 *  through is green, as a hand-off row's end slot is. */
function StatusMark({ status }: { status: AgentStatus }) {
  if (status === "running") return <Spinner size={12} />;
  return <Icon name={status === "failed" ? "warning" : status === "stopped" ? "stop" : "check"} size={14} stroke={2.2} />;
}

/** "Running for 1m 5s", counted each second in its own leaf: the ticking redraws nothing else of the card. */
export function RunningFor({ since }: { since: number }) {
  const now = useNow(1000);
  return (
    <span className="tabular-nums" data-task-elapsed>
      {t("chat-subagentcard.running_for", { duration: workDuration(Math.max(0, now - since)) })}
    </span>
  );
}

/** The model chip on the second line: the line's own size and color, only a chip's fill and radius. */
export function ModelChip({ children }: { children: ReactNode }) {
  return (
    <span className="inline-flex items-center rounded-full bg-field px-1.5 py-0.5" data-task-model>
      {children}
    </span>
  );
}

export interface TaskCardProps {
  /** The small word before the title ("Subagent"); none for a workflow, which says so on its second line. */
  label?: string;
  title: string;
  status: AgentStatus;
  /** The second line's pieces, in order (the harness, the model chip, tokens, tool uses, the time). */
  meta: ReactNode[];
  /** Lines under the second one (a workflow's phase and its agents). */
  extra?: ReactNode;
  /** The head's own button: what it does, and how it says so. */
  onClick: () => void;
  ariaLabel: string;
  /** Set when the head opens the card in place; unset when it opens something else (`trailing` says what). */
  expanded?: boolean;
  /** The mark at the head's end; the chevron (turned while open) when unset. */
  trailing?: ReactNode;
  /** The card's opened part, under the head. */
  children?: ReactNode;
  data?: Record<string, string | undefined>;
}

/** Whether a task card is a row of a group's card (TaskCardGroup), which draws the shell and the hairlines itself. */
const InTaskGroup = createContext(false);

/** The tasks the agent started next to each other, as rows of one card (P6 Q3, the owner 2026-12-06): a head counting
 *  them, from two upwards, then a row each with a hairline between. One task is the same row in a card of its own. */
export function TaskCardGroup({ count, children }: { count: number; children: ReactNode }) {
  const head = count > 1;
  return (
    <InTaskGroup.Provider value={true}>
      <div data-task-cards={count} className="flex w-full min-w-0 flex-col overflow-hidden rounded-card bg-surface shadow-card">
        {head && (
          <div data-task-cards-head className="flex min-h-8 min-w-0 items-center gap-2 px-3.5 pt-2 pb-1.5 text-label leading-[1.333333] text-ink-2">
            <Icon name="agent" size={13} stroke={2} className="shrink-0" />
            <span className="min-w-0 truncate font-medium tabular-nums">{t("chat-subagentcard.group_title", { count })}</span>
          </div>
        )}
        <div className={cx("flex min-w-0 flex-col divide-y divide-line", head && "border-t border-line")}>{children}</div>
      </div>
    </InTaskGroup.Provider>
  );
}

export function TaskCard({ label, title, status, meta, extra, onClick, ariaLabel, expanded, trailing, children, data }: TaskCardProps) {
  const row = useContext(InTaskGroup);
  return (
    <div className={cx("flex w-full min-w-0 flex-col", !row && "rounded-card bg-surface shadow-card")} {...data}>
      <button
        type="button"
        onClick={onClick}
        aria-expanded={expanded}
        aria-label={ariaLabel}
        className="flex min-h-11 w-full min-w-0 items-center gap-2.5 px-3.5 py-2 text-left transition-colors hover:bg-hover focus-visible:bg-hover focus-visible:outline-none"
      >
        <span className={cx("flex size-5 shrink-0 items-center justify-center", status === "failed" ? "text-red" : status === "running" ? "text-ink-2" : status === "completed" ? "text-green" : "text-ink-3")}>
          <StatusMark status={status} />
        </span>
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="flex min-w-0 items-center gap-2">
            {label && <span className="shrink-0 text-submeta text-ink-2">{label}</span>}
            <span className="min-w-0 truncate text-[length:var(--chat-secondary)] leading-[1.428571] font-medium text-ink">{title}</span>
          </span>
          {meta.length > 0 && (
            <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-label leading-[1.333333] text-ink-3" data-task-meta>
              {meta}
            </span>
          )}
          {extra}
        </span>
        <span className={cx("max-w-[40%] shrink-0 truncate text-label leading-[1.333333]", status === "failed" ? "font-medium text-red" : "text-ink-2")} data-task-status={status}>
          {taskStatusWord(status)}
        </span>
        <span data-task-slot className="flex size-5 shrink-0 items-center justify-center">
          {trailing ?? (
            <Icon name="chevronRight" size={14} stroke={2.2} className="shrink-0 text-ink-3 transition-transform duration-150 motion-reduce:transition-none" style={{ transform: expanded ? "rotate(90deg)" : "none" }} />
          )}
        </span>
      </button>
      {children}
    </div>
  );
}
