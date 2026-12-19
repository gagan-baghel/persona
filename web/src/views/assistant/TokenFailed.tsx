// Token usage that could not be read (#29410): said in the section's place, in a card, with Retry; Token usage
// (TokenUsagePage.tsx) and a project's breakdown (TokenProjects.tsx) both show it. Its strings are the calendar's.
import { t } from "../../i18n";
import { Button } from "../../ui/atoms";
import { Empty } from "./parts";

/** The numbers could not be read: said in their place, with Retry (they are also read again when the tab comes back
 *  to the front). */
export function UsageFailed({ onRetry }: { onRetry: () => void }) {
  return (
    <div className="mt-5 rounded-card bg-surface shadow-card" data-token-failed>
      <Empty icon="warning" title={t("tokencalendar.failed")} action={<Button onClick={onRetry}>{t("tokencalendar.retry")}</Button>} />
    </div>
  );
}
