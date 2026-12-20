import { t } from "../../../i18n";
import { resumeAgent, terminalResume, useResume } from "../../../lib/agent-resume";
import { sessionHost } from "../../../lib/agent-groups";
import { sourceSubtitle, sessionTitle } from "../../../lib/format";
import { forwardURL } from "../../../lib/forward-block";
import { newContext } from "../../../lib/links";
import { defaultManager } from "../../../lib/manager-choice";
import { openNewAgent } from "../../../lib/new-agent";
import { getState, useStore } from "../../../lib/store";
import type { Session } from "../../../lib/types";
import { Button } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";

export default function ReadOnlyAgentLine({ session, onResumed }: { session: Session; onResumed: () => void }) {
  const { machine_id: mid, session_id: sid } = session;
  const machine = useStore((s) => s.machines.find((m) => m.id === mid));
  const resume = useResume(mid, sid);
  const canResume = machine?.online && machine.trust !== "pending" && terminalResume(session, machine) === "available";
  const resuming = resume.phase === "resuming";
  const reason = terminalResume(session) === "available"
    ? t("chat-readonly-agent.stopped")
    : sourceSubtitle(session) || session.read_only_reason || t("chat-readonly-agent.reason");

  const startNew = () => {
    const fallbackManager = defaultManager();
    const manager = session.manager || machine?.manager || fallbackManager;
    // The row's current link wins after a move. The conversation's Tasks panel includes tasks it originated or supervises.
    const linked = session.todo || (!session.completed_todo ? getState().todos.find((todo) =>
      !todo.done_at && (todo.manager || fallbackManager) === manager &&
      todo.agents?.some((agent) => !agent.released_at && !agent.dismissed_at && !agent.start_error &&
        agent.machine_id === mid && agent.session_id === sid)) : undefined);
    openNewAgent({
      machineId: mid,
      cwd: session.cwd || session.workspace_cwd || undefined,
      host: session.host || session.space_kind || sessionHost(session) || undefined,
      launcher: session.launcher || undefined,
      forwards: [newContext("context", sessionTitle(session), forwardURL(mid, sid, ""), t("chat-readonly-agent.context"))],
      continuation: { todo: linked ? { id: linked.id, title: linked.title } : undefined },
    });
  };

  return (
    <div data-readonly-agent-line className="flex flex-wrap items-center gap-x-2 gap-y-1.5 rounded-card bg-inset px-3 py-2 text-xs text-ink-2">
      <div className="flex min-w-0 flex-1 basis-48 items-start gap-2">
        <Icon name="lock" className="shrink-0 text-ink-3" />
        <p role="status" className="min-w-0 break-words">
          {resuming ? t("chat-readonly-agent.resuming") : reason}
          {machine?.online === false && <> {t("chat-readonly-agent.computer_offline")}</>}
        </p>
      </div>
      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
        {canResume && <Button tone="secondary" className="min-h-11" icon="play" busy={resuming} onClick={() => {
          void resumeAgent(mid, sid).then((resumed) => { if (resumed) onResumed(); });
        }}>{t("chat-closed.resume")}</Button>}
        <Button tone={canResume ? "quiet" : "secondary"} className="min-h-11" icon="plus" disabled={resuming} onClick={startNew}>
          {t("chat-readonly-agent.start_new")}
        </Button>
      </div>
      {resume.phase === "failed" && <p role="alert" className="w-full break-words text-red">{t("chat-closed.resume_failed", { error: resume.error })}</p>}
    </div>
  );
}
