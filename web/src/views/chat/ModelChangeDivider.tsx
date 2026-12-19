// The line across the chat where an upstream refusal's fallback changed the replies' model (#5034, lib/model-change.ts):
// cindy's model-only switch chip with the refusal's reason, "⇄ Opus 5.5 → Opus 5 · ⚠ Refused" (#23233; a terminal session
// too, #24276), between two hairlines: the switch said once, in the chat's own record, instead of a card. Not a control.
// Any other change of model is said by the replies' own model labels (ReplyModel.tsx, #26534), never a line.
import { replyModelName } from "../../lib/model-change";
import { recoveryCause } from "../../lib/model-fallback";
import { Icon } from "../../ui/icons";
import { t } from "../../i18n";

/** Why a refusal's fallback switched, in a few plain words, never "upstream" (one wording for every chat):
 *  the node's own recovery names its cause (#7824), any other refusal record says the request was refused. */
export function refusalReason(category?: string): string {
  return recoveryCause(category) ?? t("chat-lines.model_refused");
}

/** `from` absent: a refusal record that does not say which model it refused (only where it moved to). `refusal`: the
 *  switch was a refusal's fallback, its reason after the models. */
export function ModelChangeDivider({ from, to, refusal }: { from?: string; to: string; refusal?: { category?: string } }) {
  const before = from ? replyModelName(from) : "";
  const after = replyModelName(to);
  const reason = refusal ? refusalReason(refusal.category) : "";
  const models = before ? `${before} → ${after}` : after;
  const said = before ? t("chat-lines.model_changed", { from: before, to: after }) : models;
  return (
    <div role="separator" aria-label={reason ? `${said} · ${reason}` : said} className="w-full py-2 select-none" data-model-change data-model-refusal={refusal ? "" : undefined}>
      <div className="flex w-full min-w-0 items-center gap-3">
        <span aria-hidden className="h-px min-w-4 flex-1 bg-line-strong" />
        <span aria-hidden className="flex min-w-0 items-center gap-1.5 rounded-full border border-line-strong bg-page/50 px-2.5 py-1 text-[11px] text-ink-3" title={from ? `${from} → ${to}` : to}>
          <Icon name="arrowLeftRight" size={12} className="shrink-0" />
          <span className="min-w-0 truncate">{models}</span>
          {reason && (
            <>
              <span className="shrink-0">·</span>
              <Icon name="warning" size={12} className="shrink-0 text-orange" />
              <span className="min-w-0 truncate text-orange">{reason}</span>
            </>
          )}
        </span>
        <span aria-hidden className="h-px min-w-4 flex-1 bg-line-strong" />
      </div>
    </div>
  );
}
