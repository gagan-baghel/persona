// Additional fields for an expanded model error: the plain facts (ids, time, status, how many times), then the raw text
// under its own Original fold, folded until asked for, with Copy (DESIGN_SYSTEM.md 3.10.1, #23233).
import type { APIErrorInfo } from "../../lib/api-errors";
import type { RecoveryExhaustedView } from "../../lib/model-fallback";
import { clock } from "../../lib/format";
import { t } from "../../i18n";
import { copyText, cx } from "../../ui/atoms";
import { Disclosure } from "../../ui/Disclosure";
import { ErrorDetailsText } from "../../ui/ErrorNotice";
import { Icon } from "../../ui/icons";

export function APIErrorDetails({ info, count, at, exhausted }: { info: APIErrorInfo; count: number; at?: string; exhausted?: RecoveryExhaustedView | null }) {
  return (
    <div className="flex flex-col gap-1.5">
      {info.requestId && <Field label={t("chat-api-error-details.request_id")} value={info.requestId} />}
      {info.session && <Field label="Session" value={info.session} />}
      {at && <Field label={t("chat-api-error-details.time")} value={clock(at)} copy={false} />}
      {info.status !== undefined && <Field label={t("chat-api-error-details.status")} value={String(info.status)} copy={false} />}
      {count > 1 && <Field label={t("chat-api-error-details.repeated")} value={t("chat-api-error-details.api_repeated", { count })} copy={false} mono={false} />}
      {exhausted?.tried && (
        <div className="min-w-0 text-label leading-5 [overflow-wrap:anywhere] text-ink-2" data-testid="recovery-exhausted-tried">
          {t("chat-modelfallback.exhausted_tried", { models: exhausted.tried })}
        </div>
      )}
      <Disclosure kind="raw" className="mt-0.5">
        <ErrorDetailsText text={info.raw} />
      </Disclosure>
    </div>
  );
}

function Field({ label, value, copy = true, mono = true }: { label: string; value: string; copy?: boolean; mono?: boolean }) {
  return (
    <div className="flex min-w-0 items-center gap-2 text-label leading-5">
      <span className="w-20 shrink-0 truncate text-ink-3">{label}</span>
      <span className={cx("min-w-0 truncate text-ink-2", mono && "font-mono")}>{value}</span>
      {copy && (
        <button type="button" onClick={() => copyText(value)} aria-label={t("chat-api-error-details.copy_field", { label })} className="flex size-5 shrink-0 items-center justify-center rounded-[5px] text-ink-3 hover:bg-hover-2 hover:text-ink">
          <Icon name="copy" size={11} />
        </button>
      )}
    </div>
  );
}
