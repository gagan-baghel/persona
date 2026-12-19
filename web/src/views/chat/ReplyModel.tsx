// The model that wrote a reply, under it (#26534, docs/web/web.md "Model names", docs/design/DESIGN_SYSTEM.md "Reply
// model label"): its name for people, quiet; "Switched to …" for ordinary model switches; and model differences
// called out by the reply projection, said plainly in the warning colour: "Answered by X (you picked Y)".
// Orchestrated replies use the answering model's name. A click or tap opens the provider's exact reported ID
// with a copy button and the picked model where known. The quiet name alone is not drawn when the reply's cost card
// names the model (#28697, reply-card.ts), nor while its bar has not said yet whether there is one; the switch and the
// warning say what the card does not, and stay.
import { lazy, Suspense, useCallback, useContext, useRef, useState } from "react";
import { t } from "../../i18n";
import { replyModelName, type ReplyModel } from "../../lib/model-change";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { ReplyCardContext } from "./reply-card";

const ReplyModelDetail = lazy(() => import("./ReplyModelDetail"));

/** What the label says: the answering model's name, the switch it followed, or that it was not the model picked. */
export function replyModelText(model: ReplyModel): string {
  const answered = replyModelName(model.answered);
  if (model.off && model.picked) return t("chat-lines.reply_off", { answered, picked: replyModelName(model.picked) });
  if (model.switched) return t("chat-lines.reply_switched", { model: replyModelName(model.switched) });
  return answered;
}

export function ReplyModelLabel({ model }: { model: ReplyModel }) {
  const [open, setOpen] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  const close = useCallback(() => setOpen(false), []);
  const card = useContext(ReplyCardContext);
  if (!model.off && !model.switched && card !== "none") return null;
  const text = replyModelText(model);
  const detail = open && (
    <Suspense fallback={null}>
      <ReplyModelDetail anchor={anchor} model={model} onClose={close} />
    </Suspense>
  );
  if (model.off) {
    // A note in the warning colour that may take two lines on a phone, its details a button.
    return (
      <div role="note" data-reply-model="off" className="flex w-fit max-w-full min-w-0 items-start gap-1.5 rounded-control bg-orange-tint px-2.5 py-1.5 text-label leading-[1.45] text-orange">
        <Icon name="warning" size={13} stroke={2} className="mt-px shrink-0" />
        <span className="min-w-0">{text}</span>
        <button
          ref={anchor}
          type="button"
          aria-haspopup="dialog"
          aria-expanded={open}
          onClick={() => setOpen((v) => !v)}
          className="touch-hit ml-1 shrink-0 font-medium whitespace-nowrap underline-offset-2 hover:underline"
        >
          {t("chat-lines.reply_model_details")}
        </button>
        {detail}
      </div>
    );
  }
  return (
    <div data-reply-model={model.switched ? "switched" : ""} className="flex min-w-0">
      <button
        ref={anchor}
        type="button"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={t("chat-lines.reply_model_aria", { model: text })}
        title={model.answered}
        onClick={() => setOpen((v) => !v)}
        className={cx(
          "touch-hit -mx-1 inline-flex max-w-full min-w-0 items-center gap-1 rounded-chip px-1 text-submeta whitespace-nowrap text-ink-3 transition-colors duration-150 hover:bg-hover hover:text-ink-2",
          open && "bg-hover text-ink-2",
        )}
      >
        <Icon name={model.switched ? "arrowLeftRight" : "spark"} size={12} className="shrink-0" />
        <span className="min-w-0 truncate">{text}</span>
      </button>
      {detail}
    </div>
  );
}
