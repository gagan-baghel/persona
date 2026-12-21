import type { ReactNode } from "react";
import { DisclosureHeader } from "../../ui/DisclosureSection";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { StatusMark } from "../../ui/StatusMark";
import { collaborationAgentName, markId } from "../../lib/agent-kind";
import { roleMention } from "../../lib/collaboration-role-reads";
import type { StatusMarkState } from "../../lib/types";
import { replyModelName } from "../../lib/model-change";
import { t } from "../../i18n";

export const ROLE_ACTIVITY_SURFACE = "rounded-card bg-surface shadow-card role-activity";
export const ROLE_ACTIVITY_ROW = "flex min-h-11 w-full min-w-0 items-center gap-2.5 px-3.5 py-2 text-left transition-colors hover:bg-hover";
export const ROLE_ACTIVITY_CHIP = "min-w-0 max-w-full truncate rounded-chip bg-field px-1.5 font-medium text-ink-2";

/** Live role cards share the same row whether opening a disclosure or a different conversation. */
export function RoleActivityContent({ mark, title, badge, chip, meta, extra, status, trailing }: {
  mark: ReactNode;
  title: string;
  badge?: ReactNode;
  chip?: ReactNode;
  meta?: ReactNode;
  extra?: ReactNode;
  status?: ReactNode;
  trailing?: ReactNode;
}) {
  return <>
    {mark}
    <span className="flex min-w-0 flex-1 flex-col gap-0.5">
      <span className="flex min-w-0 items-center gap-2">
        <span title={title} className="min-w-0 truncate text-meta leading-5 font-medium text-ink">{title}</span>
        {badge}
      </span>
      {(chip || meta) && <span className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 text-label leading-4 text-ink-2">{chip}{meta}</span>}
      {extra}
    </span>
    {status}
    {trailing}
  </>;
}

export function CollaborationHeader({
  leading, name, kind, quiet = false, running, failed, open, onToggle, meta, status, controls, roleActivity, title, binding, activityState,
}: {
  leading?: ReactNode;
  name?: string;
  kind: "role" | "source";
  /** A transcript round uses the quiet disclosure row, at home inside a larger fold or on its own. */
  quiet?: boolean;
  running: boolean;
  failed?: boolean;
  open: boolean;
  onToggle: () => void;
  meta?: ReactNode;
  status?: string;
  controls?: string;
  roleActivity?: boolean;
  title?: string;
  binding?: { label: string; model?: string };
  activityState?: StatusMarkState;
}) {
  const role = name ? roleMention(name) : t("chat-lines.collaborator");
  if (kind === "role" && roleActivity) {
    const outcome = running ? "working" : failed ? "error" : "done";
    const state = activityState ?? outcome;
    const stateLabel = status || t(`chat-supervision.activity_${outcome}`);
    const label = [role, binding?.label].filter(Boolean).join(" · ");
    const chip = <span data-role-activity-binding title={[label, binding?.model].filter(Boolean).join(" · ")}
      className={ROLE_ACTIVITY_CHIP}>{label}</span>;
    return (
      <button type="button" aria-expanded={open} aria-controls={controls} onClick={onToggle}
        data-testid={title ? "role-activity-card-toggle" : undefined}
        className={cx(ROLE_ACTIVITY_ROW, "bg-transparent focus-visible:-outline-offset-2 focus-visible:outline-ink")}>
        <RoleActivityContent title={title || t("chat-supervision.activity_title")}
          mark={<>{leading}<span className="flex size-5 shrink-0 items-center justify-center"><StatusMark state={state} size="sm" label={false} /></span></>}
          chip={chip} meta={meta && <span className="min-w-0 truncate">{meta}</span>}
          status={<span title={stateLabel} className={cx("max-w-2/5 shrink-0 truncate text-label",
            state === "error" ? "font-medium text-red" : state === "needs_you" ? "font-medium text-status-needs-ink" : "text-ink-2")}>{stateLabel}</span>}
          trailing={<span className="flex size-5 shrink-0 items-center justify-center"><Icon name="chevron" size={14} stroke={2.2} className={cx("text-ink-3", open && "rotate-180")} /></span>} />
      </button>
    );
  }
  if (kind === "role" && quiet && title) {
    const state = running ? "working" : failed ? "error" : "done";
    const label = status ?? t(`chat-supervision.activity_${state}`);
    return (
      <DisclosureHeader open={open} onToggle={onToggle} controls={controls} chevron="end" chevronSize={14}
        chevronClassName="text-ink-3"
        className="role-activity flex min-h-8 w-full min-w-0 items-center gap-2 rounded-control px-2.5 py-1 text-label whitespace-nowrap text-ink-2 hover:bg-hover focus-visible:ring-2 focus-visible:ring-ink pointer-coarse:min-h-11">
        {leading}
        <span className="flex size-5 shrink-0 items-center justify-center"><StatusMark state={state} size="sm" label={false} /></span>
        <span className="flex min-w-0 flex-1 items-center gap-2">
          <span title={title} className="min-w-0 truncate">{title}</span>
          <span title={role} data-role-activity-binding className={ROLE_ACTIVITY_CHIP}>{role}</span>
        </span>
        {meta && <span className="min-w-0 truncate text-ink-3 max-sm:hidden">{meta}</span>}
        <span title={label} className={cx("max-w-2/5 shrink-0 truncate", failed && "text-red")}>{label}</span>
      </DisclosureHeader>
    );
  }
  return (
    <DisclosureHeader open={open} onToggle={onToggle} controls={controls} chevronSize={14}
      chevronClassName="text-ink-3"
      className={cx(
        "flex min-h-8 w-full min-w-0 items-center gap-2 rounded-control px-2.5 py-1 text-[length:var(--chat-secondary)] whitespace-nowrap text-ink-2 hover:bg-hover focus-visible:ring-2 focus-visible:ring-accent enabled:active:bg-hover-2 pointer-coarse:min-h-11",
        !quiet && "border border-line bg-surface hover:border-line-strong aria-expanded:border-line-strong aria-expanded:bg-inset aria-expanded:hover:bg-hover",
      )}>
      {leading}
      <span title={name} className={cx("max-w-1/2 min-w-0 shrink-0 truncate rounded-full px-1.5 py-0.5 font-medium",
        kind === "role" ? "bg-accent-tint text-accent-ink" : "bg-inset text-ink-2")}>{kind === "role" ? role : name}</span>
      <span aria-hidden className="text-ink-3">{" · "}</span>
      <span title={status} className={cx("min-w-0 truncate", failed && "text-red")}>{status ?? t(failed ? "chat-lines.background_failed" : running ? "chat-lines.background_running" : "chat-lines.background_done")}</span>
      {meta && <span className="ms-auto min-w-0 flex-1 truncate text-end text-label text-ink-3 max-sm:hidden">{meta}</span>}
    </DisclosureHeader>
  );
}

/** Name the recorded engine where available, or use the recorded reply model by itself. */
export function roleActivityBinding(launcher?: string, model?: string) {
  const modelName = model ? replyModelName(model) : undefined;
  if (!launcher?.trim()) return modelName ? { label: modelName } : undefined;
  const label = markId(launcher) === "agy" ? t("chat-supervision.engine_agy") : collaborationAgentName(launcher);
  return { label, model: modelName };
}
