// Claude Code asking on its terminal to run a command (#5266), as a screen card in plain words: "Waiting for your
// approval", "Claude wants to run a command", the agent's words, the command, the warning plainly with Claude Code's own
// under "Show original", the countdown running, and Deny / Allow for the prompt's No / Yes (a prompt with more choices
// keeps its numbered rows). Off the first screen and the idle tier: Interactions.tsx loads it only when a command card
// appears (lazyPage) and draws the terminal's question until it is in. The iPhone's ScreenForm says the same (apple/Persona/Views/Interactions/ScreenCommandAsk.swift).
import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { offersHandBack } from "../../lib/card-actions";
import { allowDeny, commandAsk, type CommandAsk } from "../../lib/command-ask";
import { countdownLine, originalWords, riskLine } from "../../lib/command-ask-lines";
import { agentLabel } from "../../lib/mentions";
import type { TapGuardHandle } from "../../lib/tap-guard";
import type { Interaction } from "../../lib/types";
import { BUSY_MOTION, spinStyle } from "../../lib/busy-motion";
import { Button, Kbd } from "../../ui/atoms";
import { Disclosure } from "../../ui/Disclosure";
import { ErrorDetailsText } from "../../ui/ErrorNotice";
import { Icon } from "../../ui/icons";
import { declinesCommand } from "../../lib/approval-impact";
import { RowConfirm } from "../settings/SettingsParts";
import { ApprovalImpactLine, useApprovalReview } from "./ApprovalReview";
import { DigitHint } from "./Choice";
import { Card, CloseBlockedAgent, OptionLabel, resolve, useCardKeys } from "./Interactions";
import { CardText } from "./CardDetails";
import { useChatCardTapGuard } from "./card-tap-guard";

export interface CommandScreenCardProps {
  ix: Interaction;
  /** Controlled answer handler replacing the default `resolve(ix, body)` network and toast path. */
  onResolve?: (body: Record<string, unknown>) => Promise<unknown> | void;
  /** Controlled hand-back handler (`null` hides Hand back; omitted routes through `onResolve` or default `resolve`). */
  onDismiss?: (() => Promise<unknown> | void) | null;
  /** Explicit tap-guard handle (`null` disables the default chat tap-guard surface; omitted uses `useChatCardTapGuard`). */
  tapGuard?: TapGuardHandle | null;
  /** Controlled close-blocked-agent action (`null` hides the control without reading the store; omitted renders default `CloseBlockedAgent`). */
  onCloseBlockedAgent?: (() => Promise<unknown> | void) | null;
}

export function CommandScreenCard(props: CommandScreenCardProps) {
  if (props.tapGuard !== undefined) {
    return <CommandScreenCardView {...props} resolvedTapGuard={props.tapGuard ?? undefined} />;
  }
  return <DefaultCommandScreenCard {...props} />;
}

function DefaultCommandScreenCard(props: CommandScreenCardProps) {
  const tapGuard = useChatCardTapGuard(props.ix);
  return <CommandScreenCardView {...props} resolvedTapGuard={tapGuard} />;
}

function CommandScreenCardView({
  ix,
  onResolve,
  onDismiss,
  onCloseBlockedAgent,
  resolvedTapGuard,
}: CommandScreenCardProps & { resolvedTapGuard?: TapGuardHandle }) {
  const d = ix.dialog;
  const ask = commandAsk(d) ?? { command: d?.command ?? "", deadlineAllows: false };
  const pair = allowDeny(d);
  const options = d?.options ?? [];
  const review = useApprovalReview(ix);
  const [busy, setBusy] = useState<string | null>(null);
  const pending = useRef(false);
  const run = async (key: string, action: () => Promise<unknown> | void) => {
    if (pending.current) return;
    pending.current = true;
    setBusy(key);
    try {
      await action();
    } finally {
      pending.current = false;
      setBusy(null);
    }
  };
  const go = (body: Record<string, unknown>, key: string) =>
    run(key, () => (onResolve ? onResolve(body) : resolve(ix, body)));
  const choose = (key: string) => {
    if (!declinesCommand(ix, key) && review.request(key)) return;
    review.cancel();
    void go({ option: key }, key);
  };
  const confirm = () => {
    if (!review.choice || pending.current) return;
    const key = review.choice;
    review.cancel();
    void go({ option: key }, key);
  };
  const handleDismiss =
    onDismiss === null || (onDismiss === undefined && !offersHandBack(ix))
      ? undefined
      : () => void (onDismiss ? run("dismiss", onDismiss) : go({ dismiss: true }, "dismiss"));
  // digits pick the prompt's options by place, as the terminal reads them; Enter allows, as on the permission card, and
  // Deny stays an explicit press
  const keys = useCardKeys({
    digit: (n) => {
      const o = options[n - 1];
      if (!o || review.choice || busy !== null) return false;
      choose(o.key);
      return true;
    },
    enter: () => {
      if (review.choice || busy !== null || !pair) return false;
      choose(pair.allow.key);
    },
  });
  return (
    <Card
      kicker={t("chat-interactions.permission_kicker")}
      title={(d?.command === undefined ? d?.question : undefined) || t("chat-commandask.title", { agent: agentLabel({ agent: ix.agent, agent_label: ix.agent_label }) })}
      cardKeys={keys}
      tapGuard={resolvedTapGuard}
      onDismiss={handleDismiss}
      busy={busy !== null}
      footer={<div className="flex w-full min-w-0 flex-col gap-2">
        <div className="flex w-full min-w-0 flex-wrap items-center justify-between gap-2">
          {pair && (
            <Button tone="quiet" busy={busy === pair.deny.key} disabled={busy !== null} onClick={() => choose(pair.deny.key)}>
              {t("chat-interactions.deny")}
            </Button>
          )}
          <RowConfirm open={review.choice !== null} alignEnd={!!pair || review.choice !== null} confirm={t("approval-impact.confirm")} onCancel={review.cancel} onConfirm={confirm} busy={busy !== null} trigger={pair ? (
            <Button tone="primary" busy={busy === pair.allow.key} disabled={busy !== null} onClick={() => choose(pair.allow.key)}>
              {t("chat-interactions.allow")}
              {keys.focused && <Kbd>Enter</Kbd>}
            </Button>
          ) : (
            <span className="text-[11.5px] text-ink-3">{t("chat-interactions.screen_hint")}</span>
          )} />
        </div>
        {onCloseBlockedAgent === undefined ? (
          <CloseBlockedAgent ix={ix} disabled={busy !== null} />
        ) : onCloseBlockedAgent ? (
          <ControlledCloseBlockedAgent disabled={busy !== null} onClose={onCloseBlockedAgent} />
        ) : null}
      </div>}
    >
      {!ask.command && d?.detail ? <CardText id={`${ix.id}:detail`} title={ix.session_title?.trim() || t("chat-interactions.field_command")} text={d.detail} look="mono" data-screen-detail="" /> : <CommandAskBody ix={ix} ask={ask} />}
      <ApprovalImpactLine impact={review.impact} />
      {!pair && (
        <div className="flex flex-col gap-0.5">
          {options.map((o, i) => (!review.choice || declinesCommand(ix, o.key)) && (
            <button
              key={o.key}
              type="button"
              disabled={busy !== null}
              data-tap-answer
              onClick={() => choose(o.key)}
              className="touch-hit -mx-1.5 flex items-start gap-2 rounded-control px-1.5 py-1.5 text-left transition-colors hover:bg-hover disabled:opacity-60"
            >
              <span className="mt-[1px] flex h-4.5 min-w-4.5 shrink-0 items-center justify-center rounded-[5px] bg-field px-1 font-mono text-[10.5px] text-ink-2 shadow-hairline">{o.key}</span>
              {keys.focused && i < 9 && <DigitHint n={i + 1} />}
              <span className="min-w-0">
                <OptionLabel label={o.label} />
                {o.detail && <span className="block text-[12px] text-ink-3">{o.detail}</span>}
              </span>
              {busy === o.key && <span className={`ml-auto mt-1 size-3 shrink-0 rounded-full border-[1.5px] border-line-strong border-t-ink-2 ${BUSY_MOTION}`} style={spinStyle(700)} />}
            </button>
          ))}
        </div>
      )}
    </Card>
  );
}

function ControlledCloseBlockedAgent({ disabled, onClose }: { disabled: boolean; onClose: () => Promise<unknown> | void }) {
  const [confirming, setConfirming] = useState(false);
  const [closing, setClosing] = useState(false);
  const pending = useRef(false);
  const close = async () => {
    if (pending.current) return;
    pending.current = true;
    setClosing(true);
    try {
      await onClose();
      setConfirming(false);
    } finally {
      pending.current = false;
      setClosing(false);
    }
  };
  if (!confirming) return <Button className="min-h-11" disabled={disabled} onClick={() => setConfirming(true)}>{t("chat-interactions.close_agent")}</Button>;
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <p className="text-ink-2">{t("chat-interactions.close_agent_hint")}</p>
      <div className="flex flex-wrap gap-2">
        <Button className="min-h-11" disabled={disabled || closing} onClick={() => setConfirming(false)}>{t("chat-interactions.close_agent_cancel")}</Button>
        <Button className="min-h-11" tone="danger" busy={closing} disabled={disabled || closing} onClick={() => void close()}>{t("chat-interactions.close_agent_confirm")}</Button>
      </div>
    </div>
  );
}

/** A command's permission prompt read off the terminal, in plain words (#5266): the agent's own words for it, the command
 *  (a long one folded until "Show all"), the warning in plain words with Claude Code's own under "Show original", and the
 *  countdown running. The iPhone's ScreenCommandAskBody says the same. */
function CommandAskBody({ ix, ask }: { ix: Interaction; ask: CommandAsk }) {
  const title = ix.session_title?.trim() || t("chat-interactions.field_command");
  const original = originalWords(ask);
  return (
    <div className="mb-1 flex flex-col gap-2">
      {ask.description && <p className="text-meta leading-relaxed whitespace-pre-wrap text-ink">{ask.description}</p>}
      <div className="flex flex-col">
        <div className="mb-1 text-submeta font-medium text-ink-3">{t("chat-interactions.field_command")}</div>
        <CardText id={`${ix.id}:command`} title={title} text={ask.command} look="code" lines={4} data-screen-command="" />
      </div>
      {riskLine(ask) && (
        <div className="flex flex-col">
          <p data-screen-risk className="flex items-start gap-1.5 text-label leading-snug font-medium text-orange">
            <Icon name="warning" size={13} className="mt-px shrink-0" />
            {riskLine(ask)}
          </p>
          {original && (
            <Disclosure kind="raw" className="mt-1">
              <ErrorDetailsText text={original} />
            </Disclosure>
          )}
        </div>
      )}
      {ask.deadlineAt !== undefined && <Countdown ask={ask} />}
    </div>
  );
}

/** The countdown Claude Code runs before it answers the prompt itself, drawn again once a second until it runs out
 *  (one timeout at a time, on the second's edge), then what happens. */
function Countdown({ ask }: { ask: CommandAsk }) {
  const [now, setNow] = useState(() => Date.now());
  const end = ask.deadlineAt;
  useEffect(() => {
    if (end === undefined || now >= end) return;
    const id = setTimeout(() => setNow(Date.now()), (end - now) % 1000 || 1000);
    return () => clearTimeout(id);
  }, [now, end]);
  return (
    <p data-screen-countdown role="timer" className="flex items-center gap-1.5 text-[12px] font-medium text-ink-3 tabular-nums">
      <Icon name="clock" size={12} stroke={2.2} className="shrink-0" />
      {countdownLine(ask, now)}
    </p>
  );
}
