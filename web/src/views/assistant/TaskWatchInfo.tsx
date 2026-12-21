import { useMemo, useRef, useState } from "react";
import { errorText } from "../../lib/api";
import { formatDate, t } from "../../i18n";
import { managerHeaderFor, stampedHeaders } from "../../lib/manager-choice";
import { apiTaskTwin } from "../../lib/task-twin";
import type { Todo } from "../../lib/todos";
import type { TodoWaitWatch } from "../../lib/todo-wait-wire";
import { usePublicUIPlacements } from "../../lib/ui-placements-client";
import { ONE_PANE, useMedia } from "../../lib/viewport";
import { Button } from "../../ui/atoms";
import { Disclosure } from "../../ui/Disclosure";
import { ErrorDetailsText } from "../../ui/ErrorNotice";
import { projectTasksDetailToolbar, TASKS_WATCH_INFO } from "../tasks/tasks-detail-toolbar-placements";

/** Command controls load only when a watch card is rendered, never at startup or idle. */
export function TaskWatchInfo({ todo, watch, condition, until, expanded }: {
  todo: Todo; watch: TodoWaitWatch; condition?: string; until?: number; expanded: boolean;
}) {
  const publicPlacements = usePublicUIPlacements();
  const narrow = useMedia(ONE_PANE);
  const detailPlacement = useMemo(
    () => projectTasksDetailToolbar(publicPlacements, narrow ? "compact" : "regular"),
    [publicPlacements, narrow],
  );
  const [busy, setBusy] = useState<"check" | "stop">();
  const pending = useRef(false);
  const watchIdentity = useRef("");
  watchIdentity.current = `${todo.id}:${todo.wait?.watch?.park_at ?? ""}`;
  const [watchError, setWatchError] = useState("");
  const [watchNotice, setWatchNotice] = useState("");
  const [stoppedIdentity, setStoppedIdentity] = useState("");
  const [noticeIdentity, setNoticeIdentity] = useState("");
  const observation = watch.observation;
  const watchStopped = (watch?.stopped ?? todo.supervision?.parked?.watch_stopped) || stoppedIdentity === watchIdentity.current;
  const controlWatch = async (action: "check" | "stop") => {
    if (!watch?.park_at || pending.current || watchStopped) return;
    const identity = watchIdentity.current;
    pending.current = true;
    setNoticeIdentity(identity);
    setBusy(action); setWatchError(""); setWatchNotice("");
    try {
      // Core twin first (#34278). The /tasks relay selects the manager from the request, not from a /todos owner
      // stamp, so carry the row's manager explicitly; fall back to the legacy path's noted owner for rows that omit
      // the field. The strict pre-handler-absence fallback never replays a handler 404 (an inactive/unknown watch is a
      // business refusal).
      const owner = todo.manager ?? managerHeaderFor(`/todos/${encodeURIComponent(todo.id)}`);
      await apiTaskTwin(`/tasks/${encodeURIComponent(todo.id)}/watch/${action}`, `/todos/${encodeURIComponent(todo.id)}/watch/${action}`, {
        method: "POST",
        body: JSON.stringify({ park_at: watch.park_at }),
        headers: stampedHeaders(owner),
      });
      if (watchIdentity.current === identity) {
        if (action === "stop") setStoppedIdentity(identity);
        setWatchNotice(t(action === "check" ? "task-wait.watch_queued" : "task-wait.watch_stopped"));
      }
    } catch (error) { if (watchIdentity.current === identity) setWatchError(errorText(error)); }
    finally { pending.current = false; setBusy(undefined); }
  };
  if (!detailPlacement.showWatchInfo) return null;
  const watchCondition = watch && (watch.trigger === "exit_code" ? t("task-wait.watch_exit", { code: watch.exit_code ?? "—" }) :
    watch.trigger === "changed" ? t("task-wait.watch_changed") : watch.trigger === "match" ? t("task-wait.watch_match", { match: watch.match ?? "" }) : watch.trigger);
  return <>
    <div data-watch-summary data-ui-placement={TASKS_WATCH_INFO} className="space-y-1 break-words">
      <p>{t("task-wait.wake", { wake: condition || watchCondition || "" })}</p>
      <p>{t("task-wait.watch_machine", { machine: watch.machine, seconds: watch.interval_s })}</p>
      <p>{t("task-wait.watch_risk", { risk: t(`task-wait.watch_risk_${watch.risk}`, { defaultValue: watch.risk }) })}</p>
      {until !== undefined && <p>{t("task-wait.deadline", { time: formatDate(until, { dateStyle: "medium", timeStyle: "short" }) })}</p>}
      <p data-watch-result>{observation?.checked_at ? <>
        {t("task-wait.watch_checked", { time: formatDate(observation.checked_at, { dateStyle: "medium", timeStyle: "short" }) })}
        {" · "}{observation.failure?.message || observation.result?.summary || t("task-wait.watch_no_summary")}
        {observation.hit && <> · {t("task-wait.watch_hit")}</>}
      </> : t("task-wait.watch_pending")}</p>
      {watchStopped ? <p role="status">{t("task-wait.watch_stopped")}</p> : <div className="flex flex-wrap gap-2" aria-busy={!!busy}>
        {/* runs an immediate check inside projected core/tasks.watch-info */}
        <Button className="pointer-coarse:min-h-11" testId="watch-check" disabled={!!busy || !watch.park_at} onClick={() => void controlWatch("check")}>{t(busy === "check" ? "task-wait.watch_checking" : "task-wait.watch_check")}</Button>
        {/* stops the active watch inside projected core/tasks.watch-info */}
        <Button className="pointer-coarse:min-h-11" testId="watch-stop" disabled={!!busy || !watch.park_at} onClick={() => void controlWatch("stop")}>{t(busy === "stop" ? "task-wait.watch_stopping" : "task-wait.watch_stop")}</Button>
      </div>}
      {watchError && noticeIdentity === watchIdentity.current && <p role="alert" className="text-red">{watchError}</p>}
      {watchNotice && noticeIdentity === watchIdentity.current && !watchStopped && <p role="status">{watchNotice}</p>}
    </div>
    {/* the check's facts first, the command it runs under Original (3.10.1) */}
    {expanded && <Disclosure data-watch-details panelClassName="space-y-1">
      <p>{watchCondition}</p>
      <p>{t("task-wait.watch_timeout", { seconds: watch.timeout_s ?? "—" })}</p>
      {observation?.result && <p>{t("task-wait.watch_exit", { code: observation.result.exit_code })}</p>}
      {observation?.result?.output_hash && <p className="break-all font-mono">{t("task-wait.watch_hash", { hash: observation.result.output_hash })}</p>}
      {!!observation?.failures && <p>{t("task-wait.watch_failures", { count: observation.failures })}</p>}
      <Disclosure kind="raw"><ErrorDetailsText text={watch.command} /></Disclosure>
    </Disclosure>}
  </>;
}
