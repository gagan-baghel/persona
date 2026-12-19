// What a side request's label opens (SideRequestLabel, #24254), loaded the first time one is asked for: a sentence in
// plain words, then the note the hub gave the Agent, as written ("" when the message carried only the marker: the
// sentence alone). From 640 px up a card under the label, at its end (above it when there is no room), drawn over the
// page so the chat never clips it; a press elsewhere, Escape or a scroll puts it away. On a phone the same words are in
// the card the label folds open under the bubble (SideRequestFrame).
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { t } from "../../i18n";
import { Icon } from "../../ui/icons";
import { placeMenu } from "../../ui/overlay";

/** The card's width at most, in px; narrower on a narrow screen. */
const CARD_W = 320;

export default function SideRequestPanel({ id, anchor, note, onClose }: { id: string; anchor: React.RefObject<HTMLElement | null>; note: string; onClose: () => void }) {
  const card = useRef<HTMLDivElement>(null);
  const [place, setPlace] = useState<{ left: number; top: number } | null>(null);
  const close = useRef(onClose);
  useLayoutEffect(() => {
    close.current = onClose;
  });
  useEffect(() => {
    const down = (e: PointerEvent) => {
      const at = e.target as Node;
      if (!anchor.current?.contains(at) && !card.current?.contains(at)) close.current();
    };
    const key = (e: KeyboardEvent) => e.key === "Escape" && close.current();
    // the chat scrolling under it would leave the card behind
    const away = () => close.current();
    addEventListener("pointerdown", down, true);
    addEventListener("keydown", key);
    addEventListener("scroll", away, true);
    return () => {
      removeEventListener("pointerdown", down, true);
      removeEventListener("keydown", key);
      removeEventListener("scroll", away, true);
    };
  }, [anchor]);
  const width = typeof innerWidth === "number" ? Math.min(CARD_W, innerWidth - 16) : CARD_W;
  useLayoutEffect(() => {
    if (!anchor.current || !card.current) return;
    const { left, top } = placeMenu(anchor.current.getBoundingClientRect(), card.current.offsetHeight, { width, align: "right", side: "bottom", screenW: innerWidth, screenH: innerHeight, gap: 4 });
    setPlace({ left: Math.max(8, Math.min(left, innerWidth - width - 8)), top });
  }, [anchor, note, width]);
  return createPortal(
    <div
      ref={card}
      id={id}
      role="tooltip"
      data-side-request-panel
      style={{ left: place?.left ?? -9999, top: place?.top ?? -9999, width }}
      className="fixed z-50 rounded-card bg-surface p-3 text-meta leading-[1.6] text-ink shadow-overlay"
    >
      <SideRequestNote note={note} />
    </div>,
    document.body,
  );
}

/** The card's words, over the page or under the bubble. */
export function SideRequestNote({ note }: { note: string }) {
  return (
    <>
      <p className="m-0">{t("chat-messages.side_explain")}</p>
      {note && (
        <>
          <div className="mt-2 flex items-center gap-1 text-submeta text-ink-3">
            <Icon name="info" size={11} className="shrink-0" />
            {t("chat-messages.side_sent_note")}
          </div>
          <div className="mt-1 rounded-control bg-inset px-2.5 py-1.5 text-tree-row whitespace-pre-wrap text-ink-2 [overflow-wrap:anywhere]">{note}</div>
        </>
      )}
    </>
  );
}
