// The one-line row under the cards over a composer: what else waits, and a press that opens it. Its own file so a
// chat can draw it without pulling in the cards' chunk (Interactions.tsx, off the first screen).
import { EASE } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

export function FoldRow({ label, detail, onClick }: { label: string; detail: string; onClick: () => void }) {
  return (
    <button
      type="button"
      data-chat-cards-fold
      // the composer keeps its focus until the click (Android): the row must not move out from under the finger first
      onMouseDown={(e) => e.preventDefault()}
      onClick={onClick}
      className="flex h-11 shrink-0 items-center gap-2 rounded-card bg-surface px-3.5 text-left shadow-card transition-colors hover:bg-hover"
      style={{ animation: `fade-up 250ms ${EASE} both` }}
    >
      <span className="size-1.5 shrink-0 rounded-full bg-status-needs" />
      <span className="shrink-0 text-[13px] font-medium whitespace-nowrap text-ink">{label}</span>
      <span className="min-w-0 flex-1 truncate text-[12.5px] text-ink-3">{detail}</span>
      <Icon name="chevronRight" size={14} stroke={2.2} className="shrink-0 text-ink-3" />
    </button>
  );
}
