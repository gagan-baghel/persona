import { useRef, useState } from "react";
import { formatDate, t } from "../../i18n";
import { api, credentialOwner, enc, errorText } from "../../lib/api";
import { defaultManager, stampedHeaders, sameManager } from "../../lib/manager-choice";
import { getState, hubHas, putTodo, refreshTodos, useStore } from "../../lib/store";
import { laterRound, type TodoDecisionLater } from "../../lib/todos";
import { Button, toast } from "../../ui/atoms";

function resumeTime(later: TodoDecisionLater) {
  return formatDate(later.later_until, { dateStyle: "medium", timeStyle: "short" });
}

/** Acknowledged writes and the toast share one owner, manager and round, even after the caller unmounts. */
export function useDecisionLater({
  id, manager: ownerManager, round, core, onSaved, onPending,
}: {
  id?: string;
  manager?: string;
  round?: string;
  core?: { canWrite: boolean };
  onSaved?: (value: TodoDecisionLater | undefined) => void;
  onPending?: (pending: boolean) => void;
}) {
  const supported = useStore((s) => core ? core.canWrite : hubHas(s.features, "todo_decision_later"));
  const owner = credentialOwner();
  const manager = ownerManager || defaultManager();
  const admission = useRef(false);
  const [busy, setBusy] = useState(false);
  const current = () => credentialOwner() === owner;

  function saved(value: TodoDecisionLater | undefined, receipt?: TodoDecisionLater) {
    if (!current()) return;
    const row = getState().todos.find((todo) => todo.id === id && sameManager(todo.manager, manager));
    if (row && laterRound(row) === round && (!receipt || row.decision_later?.receipt === receipt.receipt)) {
      putTodo({ ...row, decision_later: value });
    }
    onSaved?.(value);
    void refreshTodos();
  }

  async function write(receipt?: TodoDecisionLater) {
    if (!supported || admission.current || !id || !round || !current()) return;
    admission.current = true;
    setBusy(true);
    if (!receipt) onPending?.(true);
    const path = `/${core ? "tasks" : "todos"}/${enc(id)}/decision-later`;
    try {
      if (receipt) {
        await api(path, {
          method: "DELETE", json: { round_at: receipt.round_at, receipt: receipt.receipt },
          headers: stampedHeaders(manager), isAuthContextCurrent: current,
        });
        saved(undefined, receipt);
      } else {
        const value = await api<TodoDecisionLater>(path, {
          method: "PUT", json: { round_at: round }, headers: stampedHeaders(manager), isAuthContextCurrent: current,
        });
        if (!current()) return;
        saved(value);
        toast(t("assistant-task-actions.later_until", { time: resumeTime(value) }), "ok", {
          label: t("assistant-task-actions.undo_dismiss"),
          durationMs: 8000,
          run: () => write(value),
        });
      }
    } catch (error) {
      if (current()) {
        toast(t(receipt ? "assistant-task-actions.later_restore_failed" : "assistant-task-actions.later_save_failed",
          { error: errorText(error) }), "error");
        void refreshTodos();
      }
    } finally {
      if (current() && !receipt) onPending?.(false);
      admission.current = false;
      setBusy(false);
    }
  }

  return { canDefer: supported && Boolean(id && round), busy, defer: () => void write(), resume: (receipt: TodoDecisionLater) => void write(receipt) };
}

export function DecisionLaterNotice({ later, busy, onResume }: { later: TodoDecisionLater; busy: boolean; onResume?: () => void }) {
  return (
    <div data-testid="decision-later-notice" className="flex min-w-0 flex-wrap items-center gap-x-3 rounded-control bg-inset px-3 py-1">
      <p className="min-w-0 flex-1 text-meta text-ink-2">
        {t("assistant-task-actions.later_until", { time: resumeTime(later) })}
      </p>
      {onResume && <Button tone="quiet" busy={busy} className="min-h-11" onClick={onResume}>
        {t("assistant-task-actions.later_resume")}
      </Button>}
    </div>
  );
}
