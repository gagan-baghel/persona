import { useState } from "react";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import { putTodo, refreshTodos } from "../../lib/store";
import { updateTodo, type Todo } from "../../lib/todos";
import { Button, toast } from "../../ui/atoms";
import { retryTaskNow, ROW_ACTIONS, useRetrying } from "./TaskRows";

export default function ReconnectStartWait({ todo, reason }: { todo: Todo; reason: string }) {
  const retrying = useRetrying(todo.id);
  const [canceling, setCanceling] = useState(false);
  const cancel = async () => {
    setCanceling(true);
    try {
      putTodo(await updateTodo(todo.id, { done: true }, todo.manager));
      void refreshTodos();
    } catch (err) {
      toast(t("assistant-tasks.close_failed", { error: errorText(err) }), "error");
      setCanceling(false);
    }
  };
  return <div className="min-w-0 space-y-1 text-xs text-ink-2">
    <div role="status" className="min-w-0 break-words">{reason}</div>
    <div className={ROW_ACTIONS} onClick={(event) => event.stopPropagation()}>
      <Button size="sm" icon="retry" busy={retrying} disabled={retrying || canceling} onClick={() => retryTaskNow(todo)}>
        {t("assistant-tasks.retry")}
      </Button>
      <Button size="sm" busy={canceling} disabled={canceling} onClick={() => void cancel()}>
        {t("assistant-tasks.cancel_start")}
      </Button>
    </div>
  </div>;
}
