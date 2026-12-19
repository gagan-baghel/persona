// A model's id exactly as the provider reported it (a gateway's route included), in small monospace, with a copy
// button where asked: the reply model detail's rows (ReplyModelDetail.tsx, #26534) and a cost card's model
// (TurnUsageDetails.tsx, #28697).
import { useState } from "react";
import { t } from "../../i18n";
import { copyText, cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

export function ModelId({ id, copy, className }: { id: string; copy?: boolean; className?: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className={cx("flex min-w-0 items-start gap-1.5", className)}>
      <code data-reply-model-id className="min-w-0 flex-1 font-mono text-submeta leading-[1.45] break-all text-ink-2">{id}</code>
      {copy && (
        <button
          type="button"
          aria-label={t("chat-lines.reply_model_copy")}
          title={t("chat-lines.reply_model_copy")}
          onClick={() => void copyText(id).then((ok) => setCopied(ok))}
          className="touch-hit -my-0.5 flex size-6 shrink-0 items-center justify-center rounded-control text-ink-3 transition-colors duration-150 hover:bg-hover hover:text-ink"
        >
          <Icon name={copied ? "check" : "copy"} size={13} />
        </button>
      )}
    </div>
  );
}
