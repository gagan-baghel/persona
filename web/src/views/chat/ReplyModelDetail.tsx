// A reply's model detail (#26534, ReplyModel.tsx), loaded the first time one is opened: the model that answered by its
// name for people and by the name the provider reported, exactly as it came (a gateway's route included), with a copy
// button; the model picked for it where known; and why the two differ when they do. Drawn over the page so a clipping
// chat never cuts it; a press elsewhere, Escape or a scroll puts it away.
import { useEffect, useId, useLayoutEffect, useRef, useState, type RefObject } from "react";
import { createPortal } from "react-dom";
import { t } from "../../i18n";
import { replyModelName, type ReplyModel } from "../../lib/model-change";
import { cleanModelRef } from "../../lib/model-display";
import { placeMenu } from "../../ui/overlay";
import { ModelId } from "./ModelId";

/** The panel's width at most, in px. */
const WIDTH = 320;

function ModelRow({ label, id, copy }: { label: string; id: string; copy?: boolean }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5 px-3 py-2">
      <div className="text-submeta text-ink-3">{label}</div>
      <div className="min-w-0 text-label font-medium break-words text-ink">{replyModelName(id) || id}</div>
      <ModelId id={id} copy={copy} />
    </div>
  );
}

export default function ReplyModelDetail({ anchor, model, onClose }: { anchor: RefObject<HTMLElement | null>; model: ReplyModel; onClose: () => void }) {
  const panel = useRef<HTMLDivElement>(null);
  const titleId = useId();
  const [place, setPlace] = useState<{ left: number; top: number; width: number } | null>(null);
  const close = useRef(onClose);
  useLayoutEffect(() => {
    close.current = onClose;
  });
  useEffect(() => {
    const down = (e: PointerEvent) => {
      const at = e.target as Node;
      if (!anchor.current?.contains(at) && !panel.current?.contains(at)) close.current();
    };
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      close.current();
      anchor.current?.focus();
    };
    const away = (e: Event) => {
      if (!panel.current?.contains(e.target as Node)) close.current();
    };
    addEventListener("pointerdown", down, true);
    addEventListener("keydown", key);
    addEventListener("scroll", away, true);
    return () => {
      removeEventListener("pointerdown", down, true);
      removeEventListener("keydown", key);
      removeEventListener("scroll", away, true);
    };
  }, [anchor]);
  useLayoutEffect(() => {
    if (!anchor.current || !panel.current) return;
    const p = placeMenu(anchor.current.getBoundingClientRect(), panel.current.offsetHeight, { width: WIDTH, align: "left", side: "bottom", screenW: innerWidth, screenH: innerHeight, gap: 4 });
    setPlace({ left: p.left, top: p.top, width: p.width });
  }, [anchor, model]);
  // the pick as recorded, without the Markdown an older conversation's switch kept ("`seed Lite`")
  const pick = cleanModelRef(model.picked);
  const picked = pick && pick !== model.answered ? pick : undefined;
  return createPortal(
    <div
      ref={panel}
      role="dialog"
      aria-labelledby={titleId}
      data-reply-model-detail
      style={{ left: place?.left ?? -9999, top: place?.top ?? -9999, width: place?.width ?? WIDTH }}
      className="fixed z-50 flex max-h-[calc(100dvh-(--spacing(4)))] flex-col overflow-y-auto rounded-card bg-surface py-1 shadow-overlay"
    >
      <div id={titleId} className="px-3 pt-1.5 pb-0.5 text-label font-medium text-ink">{t("chat-lines.reply_model_title")}</div>
      <ModelRow label={t("chat-lines.reply_model_answered")} id={model.answered} copy />
      {picked && <ModelRow label={t("chat-lines.reply_model_picked")} id={picked} />}
      {model.off && (
        <p className="mx-3 mt-0.5 mb-2 rounded-control bg-orange-tint px-2.5 py-1.5 text-label leading-[1.45] text-orange">{t("chat-lines.reply_model_off_note")}</p>
      )}
    </div>,
    document.body,
  );
}
