// A task's state as one mark on every surface of the workspace (#24256): the left list, the overview's rows, the
// direction board's cards and subtasks, and the status groups' headers. All draw StatusMark, so the same task wears
// the same mark everywhere (in progress the working arc, awaiting review the unread dot, waiting the waiting mark),
// where the overview and the board once drew dots of their own colours. Finished and cancelled are a tick and a cross.
import { parseTodoBoardSectionKey } from "../../lib/todo-board-wire";
import { Icon } from "../../ui/icons";
import { StatusMark } from "../../ui/StatusMark";

export function TaskStatusIndicator({ bucket }: { bucket: string }) {
  const parsed = parseTodoBoardSectionKey(bucket);
  if (parsed === "done") {
    return <Icon name="check" size={12} stroke={2.4} className="shrink-0 text-green" aria-hidden />;
  }
  if (parsed === "cancelled") {
    return <Icon name="x" size={12} stroke={2.2} className="shrink-0 text-ink-3" aria-hidden />;
  }
  if (parsed === "needs_you") {
    return <StatusMark state="needs_you" size="sm" label={false} />;
  }
  if (parsed === "in_progress") {
    return <StatusMark state="working" size="sm" label={false} />;
  }
  if (parsed === "pending_review") {
    return <StatusMark state="unread" size="sm" label={false} />;
  }
  if (parsed === "waiting" || parsed === "can_wait") {
    return <StatusMark state="working" waiting size="sm" label={false} />;
  }
  return <StatusMark state="idle" size="sm" label={false} />;
}
