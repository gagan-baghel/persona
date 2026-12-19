import { useEffect, useId, useRef, useState } from "react";
import { t } from "../../i18n";
import { api, ApiError, enc, errorText, sessionPath } from "../../lib/api";
import { navigate } from "../../lib/router";
import { refresh, upsertSession } from "../../lib/store";
import type { Session, SessionCapabilities } from "../../lib/types";
import { Button, Dialog, toast } from "../../ui/atoms";
import type { TakeoverActionProps } from "./TakeoverAction";

type Availability = NonNullable<SessionCapabilities["claude_takeover"]>;
type Plan = Availability & { token?: string };

export function claudeForkLabel(): string {
  return t("chat-claude-takeover.fork");
}

export function claudeForkReason(reason: string | undefined): string {
  return reason === "desktop" ? t("chat-claude-takeover.desktop") : t("chat-claude-takeover.unavailable");
}

export function ClaudeTakeoverAction({
  session,
  takeOverRequested = false,
  onTakeOverConsumed,
  continueRequested = false,
  onContinueConsumed,
  onPendingChange,
}: TakeoverActionProps) {
  const cap = session.capabilities?.claude_takeover;
  const { machine_id: mid, session_id: sid } = session;
  const path = `/machines/${enc(mid)}/claude/${enc(sid)}/takeover`;
  const [plan, setPlan] = useState<Plan | null>(null);
  const [phase, setPhase] = useState<"prepare" | "commit" | "fork" | null>(null);
  const description = useId();
  const busy = phase !== null;

  useEffect(() => {
    onPendingChange?.(busy || plan !== null);
  }, [onPendingChange, busy, plan]);

  const prepare = async () => {
    if (!cap?.can_resume || busy) return;
    setPhase("prepare");
    try {
      setPlan(await api<Plan>(path));
    } catch (e) {
      toast(errorText(e), "error");
    } finally {
      setPhase(null);
    }
  };

  const commit = async () => {
    if (!plan?.can_resume || !plan.token || busy) return;
    setPhase("commit");
    try {
      const { session: resumed } = await api<{ session: Session }>(path, { method: "POST", json: { token: plan.token, confirm_stop: true } });
      upsertSession({ ...resumed, machine_id: mid });
      setPlan(null);
      toast(t("chat-takeover.takeover_done"), "ok");
    } catch (e) {
      if (e instanceof ApiError && e.code === "claude_takeover_fork_only") {
        setPlan({ running: plan.running, can_resume: false, reason: "writer_busy" });
      } else {
        setPlan(null); // A retry prepares a new token even if the response was lost.
        toast(errorText(e), "error");
      }
    } finally {
      setPhase(null);
    }
  };

  const fork = async () => {
    if (busy || !session.can_fork) return;
    setPhase("fork");
    try {
      const branch = await api<{ session_id: string }>(`${sessionPath(mid, sid)}/fork`, { method: "POST", json: {} });
      await refresh();
      setPlan(null);
      navigate({ name: "session", mid, sid: branch.session_id });
      toast(t("chat-chatview.forked"), "ok");
    } catch (e) {
      toast(t("chat-chatview.fork_failed", { error: errorText(e) }), "error");
    } finally {
      setPhase(null);
    }
  };

  const prepareFromMenu = useRef(() => {});
  prepareFromMenu.current = () => { onTakeOverConsumed?.(); void prepare(); };
  useEffect(() => {
    if (takeOverRequested) prepareFromMenu.current();
  }, [takeOverRequested]);

  const forkFromMenu = useRef(() => {});
  forkFromMenu.current = () => { onContinueConsumed?.(); void fork(); };
  useEffect(() => {
    if (continueRequested) forkFromMenu.current();
  }, [continueRequested]);

  if (!cap && !plan && !busy) return null;

  return <>
    {cap?.can_resume && <Button className="touch-hit" size="sm" tone="secondary" disabled={busy} busy={phase === "prepare"} onClick={() => void prepare()}>
      {t("chat-takeover.takeover")}
    </Button>}
    {cap && !cap.can_resume && session.can_fork && <Button className="touch-hit" size="sm" tone="secondary" disabled={busy} busy={phase === "fork"} onClick={() => void fork()}>
      {claudeForkLabel()}
    </Button>}
    <Dialog
      open={plan !== null}
      title={t("chat-claude-takeover.title")}
      describedBy={description}
      onClose={() => { if (!busy) setPlan(null); }}
      footer={<>
        <Button className="touch-hit" tone="quiet" disabled={busy} onClick={() => setPlan(null)}>{t("chat-chatview.not_now")}</Button>
        {session.can_fork && <Button className="touch-hit" tone="secondary" disabled={busy} busy={phase === "fork"} onClick={() => void fork()}>{claudeForkLabel()}</Button>}
        {plan?.can_resume && <Button className="touch-hit" tone={plan.running ? "danger" : "accent"} disabled={busy} busy={phase === "commit"} onClick={() => void commit()}>
          {t("chat-takeover.takeover_confirm")}
        </Button>}
      </>}
    >
      <p id={description}>{plan?.can_resume
        ? t(plan.running ? "chat-claude-takeover.running" : "chat-claude-takeover.stopped")
        : claudeForkReason(plan?.reason)}</p>
    </Dialog>
  </>;
}
