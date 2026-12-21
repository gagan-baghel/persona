// What a waiting card cannot show whole (#24195, the owner's 2026-12-06 decision on the card audit's D4): nothing
// scrolls inside a card. A long text folds to a few whole lines, the last fading, and Details opens the whole of it in
// a panel (DESIGN_SYSTEM 3.10.1: a fold in the bottom decision area opens a panel, still named Details): the side panel
// on a wide screen, beside the chat, so the card and its answers stay in view; a sheet from the bottom on a phone.
import { useEffect, useId, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { usePanel, useSidePanelHosted } from "../../lib/panel";
import { PHONE, useMedia } from "../../lib/viewport";
import { cx, Dialog } from "../../ui/atoms";
import { DisclosureButton } from "../../ui/Disclosure";
import { Markdown } from "../../ui/Markdown";
import { useClamped } from "../../ui/use-clamped";
import { closeCardDetails, forgetCardDetails, openCardDetails, useCardDetails } from "./card-details";
import { cardLinkWords } from "./card-links";

/** The fold's fading last line (the class the chat's folded source message already ships). */
const FADE = "[mask-image:linear-gradient(to_bottom,black_70%,transparent)]";
/** A text shown by its end (`tail`): its first line fades instead, as more lies above. */
const FADE_TOP = "[mask-image:linear-gradient(to_top,black_70%,transparent)]";

/** A code-like text in a card: the code boxes' well, wrapped, never scrolling. */
export const CODE_WELL = "rounded-control bg-inset px-2.5 py-2 font-mono text-submeta leading-relaxed whitespace-pre-wrap break-words text-ink-2 shadow-hairline";

/** Details, and what they hold in the panel or the sheet. `id` names this fold among every card's (the card's id and
 *  which of its texts); `title` heads the panel. `trigger` draws another control in place of the Details disclosure (a
 *  plan card's "Choose how to approve" when its mode rows do not fit, #23693); it carries `aria-expanded` and, while
 *  open, `aria-controls` itself. */
export function CardDetails({ id, title, children, className, testId, trigger }: { id: string; title: string; children: ReactNode; className?: string; testId?: string; trigger?: (state: { open: boolean; toggle: () => void; controls?: string }) => ReactNode }) {
  // a phone, or a page without the side panel: a sheet
  const phone = useMedia(PHONE);
  const sheet = phone || !useSidePanelHosted();
  const [sheetOpen, setSheetOpen] = useState(false);
  const panel = usePanel();
  const inPanel = panel?.kind === "card-details" && panel.key === id;
  const shown = useCardDetails(id);
  // the card leaves (answered, or its chat closed): its Details leave the panel with it
  useEffect(() => () => forgetCardDetails(id), [id]);
  const open = sheet ? sheetOpen : inPanel;
  const toggle = () => {
    if (sheet) setSheetOpen((v) => !v);
    else if (inPanel) closeCardDetails(id);
    else openCardDetails(id, title);
  };
  const bodyId = useId();
  const body = <div id={bodyId} className="flex min-w-0 flex-col gap-3" data-card-details={id}>{children}</div>;
  const hasLeadingMargin = className ? /(?:^|\s)!?-?ml-/.test(className) : false;
  return (
    <>
      {trigger
        ? trigger({ open, toggle, controls: open ? bodyId : undefined })
        : <DisclosureButton kind="details" open={open} onToggle={toggle} controls={open ? bodyId : undefined} className={cx(!hasLeadingMargin && "-ml-2", "self-start", className)} testId={testId} />}
      {sheet && <Dialog open={sheetOpen} onClose={() => setSheetOpen(false)} title={title} width={560}>{body}</Dialog>}
      {!sheet && inPanel && shown?.target && createPortal(body, shown.target)}
    </>
  );
}

export type CardTextLook = "text" | "code" | "mono" | "terminal" | "markdown";

/** The wells a text sits in: code's, and a terminal's own colors. */
const WELL: Partial<Record<CardTextLook, string>> = {
  code: CODE_WELL,
  terminal: "rounded-control bg-(--term-bg) px-3 py-2 font-mono text-submeta leading-relaxed whitespace-pre-wrap break-words text-(--term-fg)",
};

/** The words' own type: prose, or code without a well of its own (inside a box that already is one). */
const WORDS: Partial<Record<CardTextLook, string>> = {
  text: "text-meta leading-relaxed whitespace-pre-wrap break-words text-ink",
  mono: "font-mono text-label leading-relaxed whitespace-pre-wrap break-words text-ink",
  markdown: "text-ink",
};

type DataAttributes = { [key: `data-${string}`]: string | boolean | undefined };

/** A card's long text: `lines` whole lines of it (six for a plan or a report) (`tail`: its last lines, for what a terminal printed, whose end is
 *  what matters), the last fading, and Details for the whole when that cuts any of it (`details={false}`: the card's
 *  own Details hold the whole already). A plain text's empty lines are left out while folded. `outward`: words that will be
 *  sent for others to read, drawn so nothing that goes out is hidden (ui/Markdown.tsx `outward`). `render`: how its
 *  words are drawn when not plain (a command's output with its addresses as links), folded and whole alike. */
export function CardText({
  id,
  title,
  text,
  look = "text",
  outward = false,
  lines = 3,
  tail = false,
  details = true,
  render,
  className,
  testId,
  ...data
}: {
  id: string;
  title: string;
  text: string;
  look?: CardTextLook;
  outward?: boolean;
  lines?: 2 | 3 | 4 | 6;
  tail?: boolean;
  details?: boolean;
  render?: (text: string) => ReactNode;
  className?: string;
  testId?: string;
} & DataAttributes) {
  const all = text.replace(/\s+$/, "");
  const rows = all.split("\n");
  const dropped = tail && rows.length > lines;
  const shown = dropped ? rows.slice(-lines).join("\n") : all;
  const visible = look === "text" ? shown.replace(/\n[ \t]*(?:\n[ \t]*)+/g, "\n") : shown;
  const clamp = useClamped<HTMLDivElement>(false, "y", visible);
  // empty lines left out are something the card does not show: the exact text is one press away then too
  const squeezed = visible !== shown;
  const cut = dropped || squeezed || clamp.cut;
  const clampClass = lines === 2 ? "line-clamp-2" : lines === 4 ? "line-clamp-4" : lines === 6 ? "line-clamp-6" : "line-clamp-3";
  // prose's web addresses are links, but not while lines are clamped out of sight (a link there would take focus where
  // nobody sees it, as a folded question body's do not): Details holds them then
  const words = (shown: string) => (look === "markdown" ? <Markdown text={shown} small compact outward={outward} /> : render ? render(shown)
    : look === "text" && !clamp.cut ? cardLinkWords(shown, { whole: outward }) : shown);
  return (
    <div className={cx("flex min-w-0 flex-col", className)} data-card-text={id}>
      <div className={WELL[look]}>
        <div ref={clamp.ref} data-card-text-folded={cut || undefined} className={cx(clampClass, (dropped || clamp.cut) && (dropped ? FADE_TOP : FADE), WORDS[look])} data-testid={testId} {...data}>
          {words(visible)}
        </div>
      </div>
      {cut && details && (
        <CardDetails id={id} title={title}>
          <WholeText text={all} look={look} outward={outward} render={render} />
        </CardDetails>
      )}
    </div>
  );
}

/** Something laid out that is not one text (a diff's rows): as much as a few lines' height shows, the rest hidden
 *  under a fading edge, never scrolled, and Details for `whole` when that hides any of it (`always`: whether or not,
 *  as `whole` holds more than the rows: the exact text they were drawn from). */
export function CardFold({ id, title, children, whole, always = false, className, ...data }: { id: string; title: string; children: ReactNode; whole: ReactNode; always?: boolean; className?: string } & DataAttributes) {
  const clamp = useClamped<HTMLDivElement>(false, "y");
  return (
    <div className={cx("flex min-w-0 flex-col", className)} data-card-fold={id}>
      <div ref={clamp.ref} className={cx("max-h-36 overflow-hidden", clamp.cut && FADE)} data-card-text-folded={clamp.cut || undefined} {...data}>
        {children}
      </div>
      {(clamp.cut || always) && <CardDetails id={id} title={title}>{whole}</CardDetails>}
    </div>
  );
}

/** The whole text in the panel or the sheet: where it is read, so it wraps and is never clamped. */
export function WholeText({ text, look, outward = false, render }: { text: string; look: CardTextLook; outward?: boolean; render?: (text: string) => ReactNode }) {
  if (look === "markdown") return <Markdown text={text} small outward={outward} />;
  const words = render ? render(text) : look === "text" ? cardLinkWords(text, { whole: outward }) : text;
  if (look === "text") return <p className={WORDS.text} data-card-whole-text>{words}</p>;
  return <pre className={look === "terminal" ? WELL.terminal : "font-mono text-label leading-relaxed whitespace-pre-wrap break-words text-ink-2"} data-card-whole-text>{words}</pre>;
}
