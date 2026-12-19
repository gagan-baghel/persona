import { useCallback, useEffect, useState } from "react";
import { t } from "../../i18n";
import { confirmationEnabled, useApprovalConfirmation } from "../../lib/approval-confirmation";
import { confirmationImpact } from "../../lib/approval-action";
import type { ApprovalImpact } from "../../lib/approval-impact";
import { cardTapKey } from "../../lib/card-tap-key";
import type { Interaction } from "../../lib/types";
import { Icon } from "../../ui/icons";

// Keep the selected answer local until confirmed. A refreshed card may reuse the same ID with new input or choices,
// and switching sender on an outbound approval card must invalidate any open confirmation immediately.
export function useApprovalReview(ix: Interaction, selectedSender?: string) {
  const enabled = useApprovalConfirmation();
  const impact = enabled ? confirmationImpact(ix) : null;
  const [pending, setPending] = useState<{ key: string; choice: string } | null>(null);
  const currentKey = JSON.stringify([
    ix.id, ix.created_at, cardTapKey(ix), ix.cwd, ix.always_keys, ix.summary, ix.editable_text, ix.outward_write,
    ix.decision_class, ix.fields,
    ix.default_sender, ix.sender_options, selectedSender ?? "",
    ix.approval_batch_id, ix.owner_approval_phrases, ix.dialog?.rev, ix.dialog?.detail, ix.dialog?.command, ix.dialog?.options,
  ]);
  const choice = impact && pending && pending.key === currentKey ? pending.choice : null;
  useEffect(() => {
    if (pending && pending.key !== currentKey) setPending(null);
  }, [pending, currentKey]);
  const request = (answer: string) => {
    if (!confirmationEnabled() || !confirmationImpact(ix)) return false;
    setPending({ key: currentKey, choice: answer });
    return true;
  };
  const cancel = useCallback(() => setPending(null), []);
  return { impact, choice, request, cancel };
}

export function ApprovalImpactLine({ impact, quiet = false }: { impact: ApprovalImpact | null; quiet?: boolean }) {
  if (!impact) return null;
  if (quiet) {
    return <p role="status" className="mt-1.5 text-label leading-snug text-ink-2">{t(`approval-impact.${impact}`)}</p>;
  }
  return <p role="status" className="mt-2 flex items-start gap-1.5 text-label font-medium text-attention">
    <Icon name="warning" size={14} className="shrink-0" />{t(`approval-impact.${impact}`)}
  </p>;
}
