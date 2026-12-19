// A Claude Code model_refusal_* record (#2528), loaded only when such a record is in the transcript. Keeping this
// notice and its words outside the eagerly loaded Lines module keeps rare recovery UI off the first screen.
import { refusalFacts } from "../../lib/model-fallback";
import { whenExact } from "../../lib/format";
import type { Item } from "../../lib/types";
import { Icon } from "../../ui/icons";
import { t } from "../../i18n";
import { ModelChangeDivider } from "./ModelChangeDivider";

/** A refusal in the chat, said once and quietly in every chat (#23233; a terminal session too, #24276): no card, the
 * chat's model divider with the reason ("Opus 5.5 → Opus 5 · ⚠ Refused"), and only where the exchange's own divider
 * does not say the switch already (Lines skips it then). The record itself (category, explanation, the refusal's
 * words) is the fallback card's Original over the composer while the fallback lasts. A refusal without a switch is the
 * same quiet line. */
export function RefusalNotice({ item }: { item: Item }) {
  const r = item.model_refusal!;
  const f = refusalFacts(r);
  if (r.subtype === "model_refusal_fallback" && f.fallback) return <ModelChangeDivider from={f.original} to={f.fallback} refusal={{ category: f.category }} />;
  return (
    <div role="separator" aria-label={t("chat-refusal.plain_refused")} title={whenExact(item.ts)} data-testid="refusal-notice" className="flex min-w-0 items-center gap-2.5 py-2 text-submeta text-orange select-none">
      <span aria-hidden className="h-px min-w-4 flex-1 bg-line-strong" />
      <span aria-hidden className="flex min-w-0 items-center gap-1.5">
        <Icon name="warning" size={12} className="shrink-0" />
        <span className="min-w-0 truncate">{t("chat-refusal.plain_refused")}</span>
      </span>
      <span aria-hidden className="h-px min-w-4 flex-1 bg-line-strong" />
    </div>
  );
}
