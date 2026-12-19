import { t } from "../../i18n";
import type { Supervision } from "../../lib/supervision";

/** Localized presentation of the manager's durable acceptance recheck. */
export function acceptanceRecheckText(sup: Supervision | undefined): string | undefined {
  const waiting = sup?.acceptance_recheck;
  return waiting ? t("assistant-brief.recheck_returned", { reason: t(`assistant-brief.recheck_reason_${waiting.reason}`) }) : undefined;
}
