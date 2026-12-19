// One run in a task's history: shared by Routines' run list and TaskEditor's history so Routines keeps TaskEditor
// off its initial chunk until the user opens the editor dialog.
import { t } from "../../i18n";
import { useChosenManager } from "../../lib/manager-choice";
import { machineWithHub } from "../../lib/mesh";
import { useProviderNames } from "../../lib/provider-names";
import { momentLabel, parseTime, runDetail, runExecutionLines, runPhase, runStatusWord, type Run, type RunPhase, type TaskExecution } from "../../lib/routines";
import { useStore } from "../../lib/store";
import { cx } from "../../ui/atoms";
import { Disclosure } from "../../ui/Disclosure";
import { ErrorDetailsText } from "../../ui/ErrorNotice";
import { Icon } from "../../ui/icons";

/** One run in a task's history: when, how it went. */
export function RunLine({ run, now, onOpen, showTitle }: { run: Run; now: Date; onOpen?: (sid: string, mid?: string) => void; showTitle?: boolean }) {
  const at = parseTime(run.at);
  const phase = runPhase(run);
  const failed = phase === "failed";
  const origin = !run.session_id && !!run.origin_session_id && !!run.origin_machine_id;
  const sid = origin ? run.origin_session_id : run.session_id;
  const mid = origin ? run.origin_machine_id : run.machine_id;
  const open = sid && onOpen ? () => onOpen(sid, mid) : undefined;
  const body = (
    <>
      <RunMark phase={phase} label={runStatusWord(run)} />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-meta text-ink">{showTitle ? run.title : at ? momentLabel(at, now) : runStatusWord(run)}</span>
        <span className={cx("block truncate text-submeta", failed ? "text-red" : "text-ink-3")}>
          {showTitle && at ? `${String(at.getHours()).padStart(2, "0")}:${String(at.getMinutes()).padStart(2, "0")} · ` : ""}
          {phase === "succeeded" && !run.quiet && <>{runStatusWord(run)} · </>}
          {runDetail(run)}
          {origin && <> · {t("assistant-taskeditor.open_source")}</>}
        </span>
      </span>
      {open && <Icon name="chevronRight" size={12} stroke={2} className="shrink-0 text-ink-3" />}
    </>
  );
  return <div>{open ? (
    <button type="button" onClick={open} title={origin ? t("assistant-taskeditor.open_source") : t("assistant-taskeditor.open_run")} className="flex w-full items-center gap-2.5 px-3.5 py-2 text-left transition-colors hover:bg-hover">
      {body}
    </button>
  ) : (
    <div className="flex items-center gap-2.5 px-3.5 py-2">{body}</div>
  )}
    {run.execution && <RunExecution run={run} execution={run.execution} />}
  </div>;
}

/** What the run ran with, in words first; the values as recorded under their own Original fold (DESIGN_SYSTEM
 *  3.10.1: the original is always the second layer). */
function RunExecution({ run, execution }: { run: Run; execution: TaskExecution }) {
  const names = useProviderNames(useChosenManager() ?? "");
  const machines = useStore((s) => s.machines);
  const { plain, raw } = runExecutionLines(execution, names, execution.machine_id ? machineWithHub(execution.machine_id, machines) : "");
  return (
    <Disclosure className="px-3.5 pb-2 text-submeta text-ink-3" data-run-execution>
      {run.conversation && <p>{t(`assistant-taskeditor.conversation_${run.conversation}`)}{run.conversation_reason ? ` · ${t("assistant-taskeditor.conversation_changed")}` : ""}</p>}
      {plain.map((line, i) => <p key={i} className="break-words">{line}</p>)}
      {raw && <Disclosure kind="raw" className="mt-1"><ErrorDetailsText text={raw} /></Disclosure>}
    </Disclosure>
  );
}

export function RunMark({ phase, label }: { phase: RunPhase; label: string }) {
  if (phase === "skipped") return <span aria-label={label} role="img" className="size-[18px] shrink-0 rounded-full border-[1.5px] border-line-strong" />;
  const success = phase === "succeeded";
  const failed = phase === "failed";
  const icon = success ? "check" : failed ? "x" : phase === "running" ? "activity" : phase === "unconfirmed" ? "info" : "clock";
  return (
    <span aria-label={label} role="img" className={cx("flex size-[18px] shrink-0 items-center justify-center rounded-full",
      success ? "bg-green-tint text-green" : failed ? "bg-field text-red" : phase === "running" ? "bg-field text-accent-ink" : "bg-field text-ink-3")}>
      <Icon name={icon} size={11} stroke={success || failed ? 3 : 2} />
    </span>
  );
}
