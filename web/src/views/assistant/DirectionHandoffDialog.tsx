// Lazy confirmation dialog for handing off an active direction conversation (#32597):
// Calls POST /api/v1/assistant/directions/{id}/handoff with server defaults (carry summary, archive old chat),
// refreshes assistant and direction state, and navigates to the replacement conversation.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import { conversationPage } from "../../lib/conversation-page";
import {
  handoffDirection,
  isDirectionHandoffBusy,
  isDirectionHandoffNotFound,
  isDirectionHandoffRouteMissing,
  type DirectionHandoffRequest,
  type DirectionHandoffResponse,
} from "../../lib/direction-handoff";
import { refreshDirectionTree } from "../../lib/direction-tree";
import { sessionTitle } from "../../lib/format";
import { shownManager } from "../../lib/manager-choice";
import { navigate, type Route } from "../../lib/router";
import { refreshAssistant } from "../../lib/store";
import type { Session } from "../../lib/types";
import { Button, Dialog, toast } from "../../ui/atoms";

export interface DirectionHandoffDialogDeps {
  handoff?: (directionId: string, req: DirectionHandoffRequest, opts?: { manager?: string }) => Promise<DirectionHandoffResponse>;
  refresh?: () => Promise<boolean | void>;
  navigate?: (to: Route) => void;
  notify?: (text: string, tone: "ok" | "error") => void;
}

export interface DirectionHandoffDialogProps {
  open: boolean;
  session?: Session | null;
  scopeKey?: string;
  onClose: () => void;
  deps?: DirectionHandoffDialogDeps;
}

function handoffFailureMessage(err: unknown): string {
  if (isDirectionHandoffBusy(err)) return t("direction-sessions.handoff_busy");
  if (isDirectionHandoffRouteMissing(err)) return t("direction-sessions.not_available");
  if (isDirectionHandoffNotFound(err)) return t("direction-sessions.handoff_not_found");
  return t("direction-sessions.handoff_failed", { error: errorText(err) });
}

async function defaultRefresh(): Promise<void> {
  const updated = await refreshAssistant();
  if (updated === false) {
    throw new Error(t("chat-chatview.refresh_failed"));
  }
  await refreshDirectionTree().catch(() => {});
}

export function DirectionHandoffDialog({
  open,
  session,
  scopeKey,
  onClose,
  deps,
}: DirectionHandoffDialogProps) {
  const effectiveScope = JSON.stringify([
    scopeKey ?? "",
    session?.machine_id ?? "",
    session?.session_id ?? "",
    session?.manager ?? "",
  ]);
  const [instance, setInstance] = useState<{ scope: string; open: boolean; epoch: number }>(() => ({
    scope: effectiveScope,
    open,
    epoch: 1,
  }));
  const scopeChanged = instance.scope !== effectiveScope;
  const openedFresh = open && !instance.open;
  const effectiveEpoch = scopeChanged || openedFresh ? instance.epoch + 1 : instance.epoch;
  if (scopeChanged || instance.open !== open) {
    setInstance({ scope: effectiveScope, open, epoch: effectiveEpoch });
  }

  const [busyEpoch, setBusyEpoch] = useState<number | null>(null);
  const [errorState, setErrorState] = useState<{ epoch: number; message: string } | null>(null);
  const [pendingRefresh, setPendingRefresh] = useState<{ epoch: number; receipt: DirectionHandoffResponse } | null>(null);

  const busy = busyEpoch === effectiveEpoch;
  const error = errorState?.epoch === effectiveEpoch ? errorState.message : "";
  const retryReceipt = pendingRefresh?.epoch === effectiveEpoch ? pendingRefresh.receipt : null;

  const mountedRef = useRef(true);
  const openRef = useRef(open);
  const activeEpochRef = useRef(effectiveEpoch);
  const busyLockRef = useRef(false);
  const onCloseRef = useRef(onClose);
  const depsRef = useRef(deps);

  useLayoutEffect(() => {
    openRef.current = open;
    activeEpochRef.current = effectiveEpoch;
    onCloseRef.current = onClose;
    depsRef.current = deps;
  });

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      activeEpochRef.current = 0;
    };
  }, []);

  useEffect(() => {
    busyLockRef.current = false;
  }, [effectiveEpoch]);

  const title = session ? (session.title || sessionTitle(session)) : "";

  const isCurrent = (epoch: number) => mountedRef.current && openRef.current && activeEpochRef.current === epoch;

  const refreshAndOpen = async (epoch: number, targetSession: Session, receipt: DirectionHandoffResponse) => {
    const actions = depsRef.current;
    try {
      const result = await (actions?.refresh ?? defaultRefresh)();
      if (result === false) {
        throw new Error(t("chat-chatview.refresh_failed"));
      }
    } catch (err) {
      if (!isCurrent(epoch)) return;
      setPendingRefresh({ epoch, receipt });
      setErrorState({
        epoch,
        message: t("direction-sessions.handoff_refresh_failed", { error: errorText(err) }),
      });
      return;
    }
    if (!isCurrent(epoch)) return;
    setPendingRefresh(null);
    setErrorState(null);
    onCloseRef.current();
    const nextMachine = receipt.machine_id || targetSession.machine_id;
    const nextManager = targetSession.manager ?? shownManager();
    (actions?.navigate ?? navigate)(
      conversationPage(receipt.new_conversation_id, nextMachine, nextManager, undefined, true),
    );
    (actions?.notify ?? toast)(
      receipt.carried ? t("direction-sessions.handoff_done_carried") : t("direction-sessions.handoff_done"),
      "ok",
    );
  };

  const handleConfirm = async () => {
    const epoch = activeEpochRef.current;
    if (!session || busyLockRef.current || !isCurrent(epoch)) return;
    busyLockRef.current = true;
    setBusyEpoch(epoch);
    setErrorState(null);
    try {
      const actions = depsRef.current;
      const runHandoff = actions?.handoff ?? handoffDirection;
      const receipt = await runHandoff(
        session.session_id,
        { carry: "summary", old_conversation: "archive" },
        { manager: session.manager },
      );
      if (!isCurrent(epoch)) return;
      await refreshAndOpen(epoch, session, receipt);
    } catch (err) {
      if (!isCurrent(epoch)) return;
      setErrorState({ epoch, message: handoffFailureMessage(err) });
    } finally {
      if (activeEpochRef.current === epoch) {
        busyLockRef.current = false;
        if (mountedRef.current) setBusyEpoch(null);
      }
    }
  };

  const retry = async () => {
    const epoch = activeEpochRef.current;
    if (!session || !retryReceipt || busyLockRef.current || !isCurrent(epoch)) return;
    busyLockRef.current = true;
    setBusyEpoch(epoch);
    setErrorState(null);
    try {
      await refreshAndOpen(epoch, session, retryReceipt);
    } finally {
      if (activeEpochRef.current === epoch) {
        busyLockRef.current = false;
        if (mountedRef.current) setBusyEpoch(null);
      }
    }
  };

  const handleClose = () => {
    if (!busy) onClose();
  };

  return (
    <Dialog
      open={open && Boolean(session)}
      onClose={handleClose}
      title={t("direction-sessions.handoff_title")}
      width={440}
      footer={
        <>
          <Button tone="quiet" disabled={busy} onClick={onClose} className="whitespace-nowrap">
            {t("common.cancel")}
          </Button>
          {retryReceipt ? (
            <Button
              tone="primary"
              busy={busy}
              disabled={busy}
              data-direction-handoff-retry=""
              onClick={retry}
              className="whitespace-nowrap"
            >
              {t("personaassistant.retry")}
            </Button>
          ) : (
            <Button
              tone="primary"
              busy={busy}
              disabled={busy}
              data-direction-handoff-confirm=""
              onClick={handleConfirm}
              className="whitespace-nowrap"
            >
              {t("direction-sessions.handoff_confirm")}
            </Button>
          )}
        </>
      }
    >
      <div className="flex flex-col gap-3" data-direction-handoff-dialog="">
        {title && (
          <p className="truncate text-label font-medium text-ink" title={title}>
            {title}
          </p>
        )}
        <p className="text-meta leading-relaxed text-ink-2">
          {t("direction-sessions.handoff_body")}
        </p>
        {error && (
          <p role="alert" className="text-label text-red">
            {error}
          </p>
        )}
      </div>
    </Dialog>
  );
}
