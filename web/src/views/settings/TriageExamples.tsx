// Settings-only examples of the same events as the iOS check-in settings, with made-up Agent work.
import { t } from "../../i18n";
import { cx } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";

type Step = readonly [icon: IconName, label: string];

const timelines = {
  auto_continue: [["warning", "temporary_error"], ["retry", "send_continue"], ["check", "keeps_going"]],
  wake: [["clock", "waiting_for_deploy"], ["bell", "in_ten_minutes"], ["search", "checks_again"]],
  tool_loop: [["run", "same_command"], ["retry", "same_command"], ["warning", "ask_to_stop"]],
  closeout_ask: [["read", "no_closeout"], ["send", "ask_once"], ["check", "agent_reports"]],
} as const satisfies Record<string, readonly Step[]>;

type ExampleProps = { active: boolean } & (
  { kind: "enabled" | "decide" | "closeout" | keyof typeof timelines }
  | { kind: "reply_reminder"; minutes: number }
);

function Timeline({ steps, active }: { steps: readonly Step[]; active: boolean }) {
  return (
    <ol className="flex flex-wrap items-center gap-1">
      {steps.map(([icon, label], index) => (
        <li key={index} className="flex min-w-0 items-center gap-1">
          {index > 0 && <Icon name="chevronRight" size={10} className="shrink-0" />}
          <span className={cx(
            "flex min-w-0 items-center gap-1.5 rounded-control px-1.5 py-0.5",
            active && index === steps.length - 1 && "bg-accent-tint font-medium text-ink",
          )}>
            <Icon name={icon} size={12} className="shrink-0" />
            {t(`settings-triage.${label}`)}
          </span>
        </li>
      ))}
    </ol>
  );
}

function ExampleContent(props: ExampleProps) {
  const { kind, active } = props;
  switch (kind) {
    case "enabled":
      return (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="flex min-w-0 flex-1 items-center gap-1.5 font-medium text-ink">
            <Icon name="agent" size={14} className="shrink-0 text-accent" />
            {t("settings-triage.sign_in_test")}
          </span>
          <span className={cx("rounded-chip px-2 py-0.5", active ? "bg-accent-tint text-ink" : "bg-surface")}>
            {t(active ? "settings-triage.waiting_for_checks" : "settings-triage.unread")}
          </span>
        </div>
      );
    case "decide":
      return (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <Icon name="todo" size={14} className={cx("shrink-0", active && "text-accent")} />
          <span className="font-medium text-ink">{t("settings-triage.beta_question")}</span>
          <span className="rounded-chip border border-line bg-surface px-2 py-0.5">{t("settings-triage.publish")}</span>
          <span className="rounded-chip border border-line bg-surface px-2 py-0.5">{t("settings-triage.not_yet")}</span>
        </div>
      );
    case "closeout":
      return (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <Icon name="file" size={14} className={cx("shrink-0", active && "text-accent")} />
          <span className="font-medium text-ink">{t("settings-triage.fixed_test")}</span>
          <span className="rounded-chip bg-surface px-2 py-0.5">{t("settings-triage.merged")}</span>
          <span className="rounded-chip bg-surface px-2 py-0.5">{t("settings-triage.not_deployed")}</span>
        </div>
      );
    case "reply_reminder":
      return (
        <div className="flex items-start gap-2">
          <Icon name="bell" size={14} className={cx("mt-0.5 shrink-0", active && "text-accent")} />
          <div className="min-w-0">
            <p className="font-medium text-ink">{t("settings-triage.seen_no_reply", { minutes: props.minutes })}</p>
            <p>{t("settings-triage.clean_up_question")}</p>
          </div>
        </div>
      );
    default:
      return <Timeline steps={timelines[kind]} active={active} />;
  }
}

export function TriageExample(props: ExampleProps) {
  return (
    <div
      data-triage-preview={props.kind}
      data-preview-value={props.active}
      className="mx-4 mb-2.5 rounded-control border border-line bg-inset px-2.5 py-2 text-submeta leading-snug text-ink-2"
    >
      <ExampleContent {...props} />
    </div>
  );
}
