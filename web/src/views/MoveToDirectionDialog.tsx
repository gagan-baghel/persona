// Lazy dialog for filing a session under a direction or setting it on its own, with Undo toast (#11516, #22441).
import { useMemo, useState } from "react";
import { t } from "../i18n";
import { errorText } from "../lib/api";
import {
  fileSessionToDirection,
  findFiledDirectionId,
  isDirectionSessionsRouteMissing,
  notifyDirectionFiledChanges,
  type DirectionFilingAnswer,
  type DirectionFilingTarget,
} from "../lib/direction-sessions";
import {
  directionTitle,
  leaderDirections,
  refreshDirectionTree,
  useDirectionTree,
  type Direction,
} from "../lib/direction-tree";
import { sessionTitle } from "../lib/format";
import type { Session } from "../lib/types";
import { Button, cx, Dialog, toast, type ToastAction } from "../ui/atoms";
import { Icon } from "../ui/icons";

export type MoveNotifyFn = (message: string, tone: "ok" | "error" | "info", action?: ToastAction) => void;

export interface RunDirectionMoveOptions {
  machineId: string;
  sessionId: string;
  target: DirectionFilingTarget;
  targetName?: string;
  headers?: HeadersInit;
  onFile?: (machineId: string, sessionId: string, target: DirectionFilingTarget) => Promise<DirectionFilingAnswer>;
  onNotify?: MoveNotifyFn;
  onRefresh?: () => Promise<unknown> | void;
  onMoved?: (answer: DirectionFilingAnswer) => void;
}

/** Sends a direction filing write once, refreshes the direction tree and open detail cards, and shows a toast with Undo
 *  sending `answer.previous` verbatim (including explicit `null` for undoing a first filing). */
export async function runDirectionMove({
  machineId,
  sessionId,
  target,
  targetName,
  headers,
  onFile,
  onNotify,
  onRefresh,
  onMoved,
}: RunDirectionMoveOptions): Promise<DirectionFilingAnswer | null> {
  const notify: MoveNotifyFn = onNotify ?? ((msg, tone, action) => toast(msg, tone, action));
  const doFile = onFile ?? ((mid: string, sid: string, dir: DirectionFilingTarget) => fileSessionToDirection(mid, sid, dir, { headers }));
  const doRefresh = onRefresh ?? (() => refreshDirectionTree());
  try {
    const answer = await doFile(machineId, sessionId, target);
    notifyDirectionFiledChanges([answer.previous, answer.direction]);
    void Promise.resolve(doRefresh()).catch(() => {});
    onMoved?.(answer);

    if (!answer.changed) {
      const words = target && targetName
        ? t("direction-sessions.already_in", { name: targetName })
        : t("direction-sessions.already_on_its_own");
      notify(words, "info");
      return answer;
    }

    const words = target && targetName
      ? t("direction-sessions.moved_to", { name: targetName })
      : t("direction-sessions.set_on_its_own");
    const undoAction: ToastAction = {
      label: t("direction-sessions.undo"),
      run: () => {
        void (async () => {
          try {
            const restored = await doFile(machineId, sessionId, answer.previous);
            notifyDirectionFiledChanges([answer.direction, answer.previous, restored.direction]);
            void Promise.resolve(doRefresh()).catch(() => {});
            onMoved?.(restored);
            notify(t("direction-sessions.undone"), "ok");
          } catch (err) {
            if (isDirectionSessionsRouteMissing(err)) {
              notify(t("direction-sessions.not_available"), "info");
            } else {
              notify(t("direction-sessions.undo_failed", { error: errorText(err) }), "error");
            }
          }
        })();
      },
    };
    notify(words, "ok", undoAction);
    return answer;
  } catch (err) {
    if (isDirectionSessionsRouteMissing(err)) {
      notify(t("direction-sessions.not_available"), "info");
    } else {
      notify(errorText(err), "error");
    }
    return null;
  }
}

export interface MoveToDirectionDialogProps {
  open: boolean;
  session?: Pick<Session, "machine_id" | "session_id" | "title"> | null;
  /** Current direction id when already known (e.g. from the direction detail page). */
  currentDirectionId?: string | null;
  onClose: () => void;
  /** Controlled direction choices (skips global direction tree store). */
  directions?: readonly Direction[];
  headers?: HeadersInit;
  onMoved?: (answer: DirectionFilingAnswer) => void;
  onFile?: (machineId: string, sessionId: string, target: DirectionFilingTarget) => Promise<DirectionFilingAnswer>;
  onNotify?: MoveNotifyFn;
  onRefresh?: () => Promise<unknown> | void;
}

export function MoveToDirectionDialog(props: MoveToDirectionDialogProps) {
  if (props.directions !== undefined) {
    return <MoveToDirectionDialogView {...props} directions={props.directions} />;
  }
  return <StoreMoveToDirectionDialog {...props} />;
}

function StoreMoveToDirectionDialog(props: MoveToDirectionDialogProps) {
  const tree = useDirectionTree();
  const directions = useMemo(() => leaderDirections(tree), [tree]);
  const inferredCurrent = useMemo(() => {
    if (props.currentDirectionId !== undefined) return props.currentDirectionId;
    if (!props.session) return null;
    return findFiledDirectionId(props.session.machine_id, props.session.session_id, tree) ?? null;
  }, [props.currentDirectionId, props.session, tree]);
  return <MoveToDirectionDialogView {...props} directions={directions} currentDirectionId={inferredCurrent} />;
}

interface MoveToDirectionDialogViewProps extends Omit<MoveToDirectionDialogProps, "directions"> {
  directions: readonly Direction[];
}

function MoveToDirectionDialogView({
  open,
  session,
  currentDirectionId,
  onClose,
  directions,
  headers,
  onMoved,
  onFile,
  onNotify,
  onRefresh,
}: MoveToDirectionDialogViewProps) {
  const [busy, setBusy] = useState(false);

  const label = session ? (session.title || sessionTitle(session as Session) || t("direction-sessions.agent_fallback")) : "";

  const pick = async (target: DirectionFilingTarget, targetName?: string) => {
    if (!session || busy) return;
    setBusy(true);
    try {
      const answer = await runDirectionMove({
        machineId: session.machine_id,
        sessionId: session.session_id,
        target,
        targetName,
        headers,
        onFile,
        onNotify,
        onRefresh,
        onMoved,
      });
      if (answer) onClose();
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open && Boolean(session)} onClose={busy ? () => {} : onClose} title={t("direction-sessions.move_title")} width={400}>
      <div className="flex flex-col gap-2">
        {label && (
          <p className="truncate text-label text-ink-2" title={label}>
            {label}
          </p>
        )}
        {directions.length === 0 ? (
          <p className="py-3 text-label text-ink-3">{t("direction-sessions.no_directions")}</p>
        ) : (
          <div role="list" className="flex max-h-[260px] flex-col gap-0.5 overflow-y-auto py-0.5">
            {directions.map((d) => {
              const name = directionTitle(d);
              const isCurrent = Boolean(currentDirectionId && currentDirectionId === d.id);
              return (
                <button
                  key={d.id}
                  type="button"
                  role="listitem"
                  disabled={busy}
                  data-direction-choice={d.id}
                  aria-current={isCurrent ? "true" : undefined}
                  onClick={() => void pick(d.id, name)}
                  className={cx(
                    "flex min-h-10 w-full items-center gap-2 rounded-control px-2.5 py-2 text-left text-meta transition-colors focus-visible:outline-2 focus-visible:outline-accent",
                    isCurrent ? "bg-hover font-medium text-ink" : "text-ink hover:bg-hover",
                    busy && "opacity-60",
                  )}
                >
                  <Icon name="target" size={14} className="shrink-0 text-ink-3" />
                  <span className="min-w-0 flex-1 truncate">{name}</span>
                  {isCurrent && <Icon name="check" size={14} stroke={2.4} className="shrink-0 text-accent" />}
                </button>
              );
            })}
          </div>
        )}

        <div className="border-t border-line pt-2">
          <button
            type="button"
            disabled={busy}
            data-direction-choice=""
            onClick={() => void pick("")}
            className={cx(
              "flex min-h-10 w-full items-center gap-2 rounded-control px-2.5 py-2 text-left text-meta text-ink-2 transition-colors hover:bg-hover hover:text-ink focus-visible:outline-2 focus-visible:outline-accent",
              busy && "opacity-60",
            )}
          >
            <Icon name="x" size={14} className="shrink-0 text-ink-3" />
            <span className="min-w-0 flex-1 truncate">{t("direction-sessions.on_its_own")}</span>
          </button>
        </div>

        <div className="mt-1 flex justify-end">
          <Button tone="secondary" onClick={onClose} disabled={busy} className="whitespace-nowrap">
            {t("common.cancel")}
          </Button>
        </div>
      </div>
    </Dialog>
  );
}
