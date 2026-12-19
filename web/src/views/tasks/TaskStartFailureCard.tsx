// The task page's failed-start notice (#24265), for everyone whose task did not start: why in plain words, by its code
// first, as the to-do surfaces say it (lib/start-retry startFailureCodeLine, then lib/start-failure startFailurePlain),
// what helps when a plain Retry cannot, "Use … instead" when the hub suggests another launcher of that computer
// (#10365), Retry only where the hub says it can help, and the facts with the hub's own words under Details › Original.
// Drawn as the shared ErrorNotice: a neutral card with the red mark only, never a red fill or ring
// (docs/design/DESIGN_SYSTEM.md "Error notices", 3.10.1, "Failed-start remedies"). An older hub sends no start_failure:
// its notice says what the text says and keeps Retry, as before.
import type { TaskStartFailure } from "../../features/tasks";
import { t } from "../../i18n";
import { startFailurePlain } from "../../lib/start-failure";
import { retryLauncher, startFailureCodeLine, startFailureHelp } from "../../lib/start-retry";
import { useStore } from "../../lib/store";
import { Button } from "../../ui/atoms";
import { Disclosure } from "../../ui/Disclosure";
import { ErrorDetailsText, ErrorNotice } from "../../ui/ErrorNotice";

export function TaskStartFailureCard({
  startError,
  failure,
  retryWith,
  canWrite,
  busy,
  onRetry,
}: {
  /** The hub's words for why it did not start (the task's start_error). */
  startError: string;
  /** Its code, computer and whether Retry can help; absent from an older hub. */
  failure?: TaskStartFailure | null;
  /** The other launchers of its computer a Retry may start it with. */
  retryWith?: string[];
  canWrite: boolean;
  /** The page's action on its way ("retry", "retry-launcher"), if any. */
  busy: string | null;
  /** Retry, on `launcher` when given ("Use … instead"). */
  onRetry: (launcher?: string) => void;
}) {
  const features = useStore((s) => s.features);
  const coded = failure?.code ? { error_code: failure.code, error_args: failure.args } : undefined;
  // refused as signed out, and the hub has since found that launcher signed in there: Retry, said so (#24471)
  const signedInAgain = Boolean(failure?.retry) && (failure?.code === "claude_not_logged_in" || failure?.code === "codex_not_logged_in");
  const agent = failure?.code === "codex_not_logged_in" ? "Codex" : "Claude Code";
  const why = signedInAgain
    ? failure?.machine ? t("tasks-core.start_signed_in_again_line", { agent, machine: failure.machine }) : t("tasks-core.start_signed_in_again_line_unnamed", { agent })
    : startFailureCodeLine(coded, failure?.machine) ?? startFailurePlain(startError);
  const help = signedInAgain ? t("tasks-core.start_signed_in_again_help") : startFailureHelp(coded) ?? (why ? undefined : t("tasks-core.start_failed_unknown"));
  const instead = failure ? retryLauncher({ retry_with: retryWith }, features) : undefined;
  const canRetry = failure ? failure.retry : true;
  const facts = [
    failure?.machine && { label: t("tasks-core.start_detail_computer"), value: failure.machine },
    failure?.args?.launcher && { label: t("tasks-core.start_detail_launcher"), value: failure.args.launcher },
    failure?.args?.directory && { label: t("tasks-core.start_detail_folder"), value: failure.args.directory },
  ].filter((f): f is { label: string; value: string } => Boolean(f));
  // the hub's words are already the line (its own sentence, nothing coded): nothing more to unfold
  const original = startError.trim() && startError.trim() !== why ? startError : undefined;
  const details = facts.length ? (
    <div className="flex flex-col gap-1.5" data-testid="task-start-error-facts">
      {facts.map((f) => (
        <div key={f.label} className="flex min-w-0 items-center gap-2 text-label leading-5">
          <span className="w-20 shrink-0 truncate text-ink-3">{f.label}</span>
          <span className="min-w-0 truncate text-ink-2">{f.value}</span>
        </div>
      ))}
      {original && (
        <Disclosure kind="raw" className="mt-0.5" testId="task-start-error-original">
          <ErrorDetailsText text={original} />
        </Disclosure>
      )}
    </div>
  ) : original ? (
    <ErrorDetailsText text={original} />
  ) : undefined;
  return (
    <ErrorNotice
      data-testid="task-start-error"
      data-start-code={failure?.code || undefined}
      message={<span data-testid="task-start-error-line">{why ? t("assistant-tasks.start_failed", { error: why }) : t("assistant-tasks.start_failed_short")}</span>}
      description={help && <span data-testid="task-start-error-help">{help}</span>}
      actions={
        canWrite && (instead || canRetry) ? (
          <>
            {instead && (
              <Button tone="secondary" size="sm" icon="retry" className="touch-hit" busy={busy === "retry-launcher"} disabled={busy !== null && busy !== "retry-launcher"} onClick={() => onRetry(instead)} data-retry-launcher={instead}>
                {t("assistant-task-actions.use_launcher_instead", { launcher: instead })}
              </Button>
            )}
            {canRetry && (
              <Button tone="secondary" size="sm" icon="retry" className="touch-hit" busy={busy === "retry"} disabled={busy !== null && busy !== "retry"} onClick={() => onRetry()} testId="task-start-retry">
                {t("tasks-core.retry_start")}
              </Button>
            )}
          </>
        ) : undefined
      }
      details={details}
      detailsKind={facts.length ? "details" : "raw"}
    />
  );
}
