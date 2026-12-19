// A finished independent review is rare: its report and answer controls load with the card, not the chat's first screen.
import { useRef, useState } from "react";
import { t } from "../../i18n";
import type { Interaction } from "../../lib/types";
import { Button } from "../../ui/atoms";
import { useChatCardTapGuard } from "./card-tap-guard";
import { CardText } from "./CardDetails";
import { Card, resolve, useCardKeys } from "./Interactions";

export function SessionReviewCard({ ix }: { ix: Interaction }) {
  const [busy, setBusy] = useState<string>();
  const sending = useRef(false);
  const q = ix.questions?.[0];
  const options = q?.options ?? [];
  const sendOption = options.find((option) => option.action !== "defer") ?? options[0];
  const dismissOption = options.find((option) => option.action === "defer") ?? options.find((option) => option !== sendOption);
  const go = async (label: string) => {
    if (!q || sending.current) return;
    sending.current = true;
    setBusy(label);
    try {
      await resolve(ix, { answers: { [q.question]: label } });
    } finally {
      sending.current = false;
      setBusy(undefined);
    }
  };
  const keys = useCardKeys({
    enter: () => {
      if (!sendOption || sending.current) return false;
      void go(sendOption.label);
    },
  });
  const tapGuard = useChatCardTapGuard(ix);
  if (!q || options.length !== 2 || !sendOption || !dismissOption || sendOption === dismissOption) return null;
  const parts: string[] = [];
  if (typeof ix.review_count === "number") {
    parts.push(t("lib-turns.findings", { count: ix.review_count }));
  }
  if (typeof ix.blocking_count === "number" && ix.blocking_count > 0) {
    parts.push(t("chat-session-review.blocking", { count: ix.blocking_count }));
  }
  const launcher = ix.reviewer_launcher?.trim() ?? "";
  const model = ix.reviewer_model?.trim() ?? "";
  const reviewer = launcher && model && model !== launcher ? `${launcher} (${model})` : launcher || model;
  if (reviewer) parts.push(reviewer);
  const kindLabel = ix.review_kind === "plan"
    ? t("assistant-second-opinion.kind_plan")
    : ix.review_kind === "decision"
      ? t("assistant-second-opinion.kind_decision")
      : "";
  const baseKicker = ix.summary?.trim() || (parts.length > 0 ? parts.join(" · ") : q.header || t("chat-interactions.question"));
  const kicker = kindLabel ? `${kindLabel} · ${baseKicker}` : baseKicker;
  const title = q.question.split(/\r?\n/, 1)[0].trim() || q.header || t("chat-interactions.question");
  return (
    <Card
      kicker={kicker}
      title={title}
      cardKeys={keys}
      tapGuard={tapGuard}
      footer={
        <>
          <Button tone="quiet" busy={busy === dismissOption.label} disabled={busy !== undefined} title={dismissOption.label} className="min-w-0 shrink" onClick={() => void go(dismissOption.label)}>
            <span className="truncate">{dismissOption.label}</span>
          </Button>
          <Button tone="primary" busy={busy === sendOption.label} disabled={busy !== undefined} title={sendOption.label} className="min-w-0 shrink" onClick={() => void go(sendOption.label)}>
            <span className="truncate">{sendOption.label}</span>
          </Button>
        </>
      }
    >
      {/* the report's first lines in the card, the whole of it in Details beside the chat (#24195) */}
      <CardText id={`${ix.id}:report`} title={title} text={ix.review_report ?? ""} look="markdown" lines={6}
        className="rounded-control bg-inset px-3 py-2.5 shadow-hairline" data-review-report="" data-review-kind={ix.review_kind || "code"} />
      {kindLabel && (
        <p data-review-advisory className="text-submeta text-ink-3">
          {t("assistant-second-opinion.advisory_only")}
        </p>
      )}
    </Card>
  );
}
