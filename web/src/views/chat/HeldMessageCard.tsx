// A message Claude Code held on the computer (#25941): its "Held message from another session" dialog as a card that
// says who wrote the message and shows all of it, why it was held, and Deliver / Don't deliver for the dialog's own two
// choices, with Handle on the computer to hand it back. Never "always deliver": the hub reads only those two choices.
// Off the first screen: Interactions.tsx loads it only when such a card appears (lazyPage), drawing the terminal's
// question until it is in.
import { useRef, useState } from "react";
import { t } from "../../i18n";
import { offersHandBack } from "../../lib/card-actions";
import type { Interaction } from "../../lib/types";
import { Button, Kbd } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { CardText } from "./CardDetails";
import { Card, resolve, useCardKeys } from "./Interactions";
import { useChatCardTapGuard } from "./card-tap-guard";

/** The card's grey line: why the session held it, naming the sender when the card knows it. */
export function heldWhy(cause: string | undefined, from: string | undefined): string {
  switch (cause) {
    case "no_mode":
      return from ? t("chat-heldmessage.why_no_mode", { from }) : t("chat-heldmessage.why_no_mode_unknown");
    case "mismatch":
      return from ? t("chat-heldmessage.why_mismatch", { from }) : t("chat-heldmessage.why_mismatch_unknown");
    case "setting":
      return t("chat-heldmessage.why_setting");
  }
  return "";
}

export function HeldMessageCard({ ix }: { ix: Interaction }) {
  const d = ix.dialog;
  const held = d?.held ?? {};
  const from = held.from?.trim() || undefined;
  const text = (held.text || d?.detail || "").trim();
  const pressable = !!held.deliver && !!held.deny;
  const tapGuard = useChatCardTapGuard(ix);
  const [busy, setBusy] = useState<string | null>(null);
  const pending = useRef(false);
  const go = async (body: Record<string, unknown>, key: string) => {
    if (pending.current) return;
    pending.current = true;
    setBusy(key);
    try {
      await resolve(ix, body);
    } finally {
      pending.current = false;
      setBusy(null);
    }
  };
  const handBack = offersHandBack(ix) ? () => void go({ dismiss: true }, "dismiss") : undefined;
  // Enter delivers, as the primary button says; Don't deliver stays an explicit press
  const keys = useCardKeys({
    enter: () => {
      if (!pressable || busy !== null) return false;
      void go({ option: held.deliver }, "deliver");
    },
  });
  const why = heldWhy(held.cause, from);
  return (
    <Card
      kicker={t("chat-heldmessage.kicker")}
      title={from ? t("chat-heldmessage.title", { from }) : t("chat-heldmessage.title_unknown")}
      cardKeys={keys}
      tapGuard={tapGuard}
      busy={busy !== null}
      footer={
        <div className="flex w-full min-w-0 flex-wrap items-center gap-2" data-held-actions="">
          {pressable ? (
            <>
              <Button tone="primary" icon="send" busy={busy === "deliver"} disabled={busy !== null} onClick={() => void go({ option: held.deliver }, "deliver")}>
                {t("chat-heldmessage.deliver")}
                {keys.focused && <Kbd>Enter</Kbd>}
              </Button>
              <Button busy={busy === "deny"} disabled={busy !== null} onClick={() => void go({ option: held.deny }, "deny")}>
                {t("chat-heldmessage.deny")}
              </Button>
            </>
          ) : (
            <p className="min-w-0 flex-1 text-label leading-snug text-orange" data-held-no-keys="">{t("chat-heldmessage.no_keys")}</p>
          )}
          {handBack && (
            <Button tone="quiet" icon="monitor" className="ml-auto" busy={busy === "dismiss"} disabled={busy !== null} onClick={handBack}>
              {t("chat-heldmessage.computer")}
            </Button>
          )}
        </div>
      }
    >
      {from && (
        <p className="mb-2 flex min-w-0 flex-wrap items-center gap-1.5 text-label text-ink-2" data-held-from="">
          <span>{t("chat-heldmessage.from")}</span>
          <span className="inline-flex min-w-0 items-center gap-1 rounded-chip bg-inset px-1.5 py-px text-ink shadow-hairline">
            <Icon name="agent" size={12} stroke={2} className="shrink-0 text-ink-3" />
            <span className="truncate">{from}</span>
            {held.from_runtime && <span className="shrink-0 text-ink-3">· {held.from_runtime}</span>}
          </span>
        </p>
      )}
      {text && <CardText id={`${ix.id}:held`} title={t("chat-heldmessage.message")} text={text} lines={6} data-held-text="" />}
      {why && (
        <p className="mt-2 flex min-w-0 items-start gap-1.5 text-label leading-snug text-ink-3" data-held-why="">
          <Icon name="info" size={13} stroke={2} className="mt-px shrink-0" />
          <span className="min-w-0">{why}</span>
        </p>
      )}
    </Card>
  );
}
