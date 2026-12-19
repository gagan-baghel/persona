// A multi-select terminal question's card: drawn only for such a dialog, so it loads with the first one (Interactions.tsx
// PlainScreenCard), off the first screen (#20767).
// What the agent is waiting on (questions, plans, permissions, terminal dialogs, MCP forms and links), as Beautiful UI's Approval Card.
import { useState } from "react";
import { DigitHint } from "./Choice";
import { offersHandBack } from "../../lib/card-actions";
import type { Interaction } from "../../lib/types";
import { Button, Kbd } from "../../ui/atoms";
import { CardText } from "./CardDetails";
import { t } from "../../i18n";
import { useChatCardTapGuard } from "./card-tap-guard";
import { Card, OPTION_KEY, OptionLabel, resolve, useCardKeys } from "./Interactions";

/** A multi-select terminal question: ticks (starting from what the computer shows) and the free text, sent together;
 *  the computer's boxes end up as here, one key at a time (node/dialogmulti.go). */
export function MultiScreenCard({ ix }: { ix: Interaction }) {
  const d = ix.dialog!;
  const options = d.options ?? [];
  const field = options.find((o) => o.kind === "type_something");
  const [picked, setPicked] = useState(() => new Set(options.filter((o) => !o.kind && o.checked).map((o) => o.key)));
  const [text, setText] = useState(field?.text ?? "");
  const [busy, setBusy] = useState<string | null>(null);
  const go = async (body: Record<string, unknown>, key: string) => {
    setBusy(key);
    await resolve(ix, body);
    setBusy(null);
  };
  const toggle = (key: string) => setPicked((p) => {
    const next = new Set(p);
    if (next.has(key)) next.delete(key); else next.add(key);
    return next;
  });
  const chat = options.find((o) => o.kind === "chat");
  const answer = text.trim();
  // digits tick the boxes by place (their key badges are the computer's own digits); Enter is the submit button's send
  const plain = options.filter((o) => !o.kind);
  const keys = useCardKeys({
    digit: (n) => {
      const o = plain[n - 1];
      if (!o || busy !== null) return false;
      toggle(o.key);
      return true;
    },
    enter: () => {
      if (busy !== null || (picked.size === 0 && !answer)) return false;
      void go({ options: options.map((o) => o.key).filter((k) => picked.has(k)), text: answer || undefined }, "multi");
    },
  });
  const tapGuard = useChatCardTapGuard(ix);
  return (
    <Card
      kicker={[d.header, t("chat-interactions.multi_select")].filter(Boolean).join(" · ")}
      title={d.question || t("chat-interactions.multi_title")}
      cardKeys={keys}
      tapGuard={tapGuard}
      onDismiss={!offersHandBack(ix) ? undefined : () => go({ dismiss: true }, "dismiss")}
      busy={busy !== null}
      footer={
        <>
          {chat && (
            <Button busy={busy === chat.key} disabled={busy !== null} onClick={() => go({ option: chat.key }, chat.key)}>
              {t("chat-interactions.say_in_chat")}
            </Button>
          )}
          <span className="flex-1" />
          <Button
            tone="primary"
            busy={busy === "multi"}
            disabled={busy !== null || (picked.size === 0 && !answer)}
            onClick={() => go({ options: options.map((o) => o.key).filter((k) => picked.has(k)), text: answer || undefined }, "multi")}
          >
            {d.submit === "Next" ? t("chat-interactions.next_question") : t("chat-interactions.submit")}
            {keys.focused && <Kbd>Enter</Kbd>}
          </Button>
        </>
      }
    >
      {d.detail && <CardText id={`${ix.id}:detail`} title={d.question || t("chat-interactions.screen_title")} text={d.detail} look="mono" className="mb-2" data-screen-detail="" />}
      <div className="flex flex-col gap-0.5">
        {plain.map((o, i) => (
          <button
            key={o.key}
            type="button"
            role="checkbox"
            aria-checked={picked.has(o.key)}
            disabled={busy !== null}
            data-tap-answer
            onClick={() => toggle(o.key)}
            className="touch-hit -mx-1.5 flex items-start gap-2 rounded-control px-1.5 py-1.5 text-left transition-colors hover:bg-hover disabled:opacity-60"
          >
            <span className={`mt-[1px] ${OPTION_KEY} ${picked.has(o.key) ? "bg-accent text-white" : "bg-field text-ink-2"}`}>
              {picked.has(o.key) ? "✓" : o.key}
            </span>
            {keys.focused && i < 9 && <DigitHint n={i + 1} />}
            <span className="min-w-0">
              <OptionLabel label={o.label} />
              {o.detail && <span className="block text-label text-ink-3">{o.detail}</span>}
            </span>
          </button>
        ))}
        {field && (
          <input
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder={t("chat-interactions.other_answer")}
            disabled={busy !== null}
            className="mt-1 h-8 min-w-0 rounded-control bg-surface px-2.5 text-meta text-ink shadow-btn outline-none placeholder:text-ink-3"
          />
        )}
      </div>
    </Card>
  );
}
