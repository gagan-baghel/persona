// A question's option, as the question card and "Change answer" (Delegated.tsx) draw it.
import { useId, type ReactNode } from "react";
import { optionDisplay } from "../../lib/tool-detail";
import { cx, Spinner } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { RecommendedTag } from "../../ui/RecommendedTag";
import { cardLinkWords, mayHoldLinks } from "./card-links";

export interface DigitHintProps {
  n: number;
  className?: string;
}

/** A digit the card's own keys pick (lib/card-keys.ts), drawn on an option — but only while the card holds keyboard
 *  focus, so a card at rest looks as it always did. Same look as a terminal dialog's key badge. */
export function DigitHint({ n, className }: DigitHintProps) {
  return <span aria-hidden data-key-hint className={cx("mt-[2px] flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-[5px] bg-field font-mono text-[10.5px] text-ink-2 shadow-hairline", className)}>{n}</span>;
}

/** The box a multi-select option ticks, or a single option's dot. `inverse`: on a row that turns ink when chosen, so
 *  the ticked box turns the surface's colour instead. */
function ChoiceMark({ on, multi = false, inverse = false }: { on: boolean; multi?: boolean; inverse?: boolean }) {
  return (
    <span
      className={cx(
        "flex size-4 shrink-0 items-center justify-center transition-colors duration-200",
        !inverse && "mt-[2px]",
        multi ? "rounded-[5px]" : "rounded-full",
        on ? (inverse ? "bg-surface text-ink" : "bg-ink text-canvas") : "text-transparent shadow-[inset_0_0_0_1.5px_var(--line-strong)]",
      )}
    >
      {multi ? <Icon name="check" size={11} stroke={3} /> : <span className="size-1.5 rounded-full bg-canvas transition-transform duration-200" style={{ transform: on ? "scale(1)" : "scale(0)" }} />}
    </span>
  );
}

export interface ChoiceLabelDisplay {
  text: string;
  recommended?: boolean;
}

export interface ChoiceProps {
  on: boolean;
  multi?: boolean;
  label: string;
  desc?: string;
  /** The assistant recommends it (its `delegate.recommend`, #544). */
  pick?: boolean;
  /** Explicit recommendation state overriding label-derived detection. */
  recommended?: boolean;
  /** Custom label parser replacing default `optionDisplay` (`lib/tool-detail`). */
  parseLabel?: (label: string) => ChoiceLabelDisplay;
  /** Custom recommendation badge renderer replacing default `RecommendedTag`. */
  renderRecommendedTag?: (kind: "option" | "assistant") => ReactNode;
  /** The digit that picks this option, while the card has keyboard focus. */
  hint?: number;
  /** Custom keyboard hint renderer replacing default `DigitHint`. */
  renderHint?: (hint: number) => ReactNode;
  disabled?: boolean;
  /** The option is one of the card's guarded answers (lib/tap-guard.ts, #8161). */
  marker?: boolean;
  /** Draw it as a decision's option row (DecisionRow.tsx, #23243): a filled row on the card, the recommended one
   *  ringed, and `desc` beside the label when the whole sentence fits there, else on the next line — never cut.
   *  Without it the option keeps the terminal dialog's look (a mark and the description under the label). */
  row?: boolean;
  /** A row whose press is the answer, on its way: a spinner at the row's end, as a decision's row shows (row only). */
  sending?: boolean;
  className?: string;
  onClick?: () => void;
  /** Controlled selection toggle callback invoked with `!on` on activation. */
  onChange?: (next: boolean) => void;
}

// The terminal dialog's look: an option's name, and its description under it (with or without links).
const DIALOG_NAME = "block text-[13px] transition-colors";
const DIALOG_DESC = "block text-[12px] leading-snug text-ink-3";

export function Choice({
  on,
  multi,
  label,
  desc,
  pick,
  recommended,
  parseLabel,
  renderRecommendedTag,
  hint,
  renderHint,
  disabled = false,
  marker = false,
  row = false,
  sending = false,
  className,
  onClick,
  onChange,
}: ChoiceProps) {
  const shown = parseLabel ? parseLabel(label) : optionDisplay(label);
  const isRecommended = recommended ?? Boolean(shown.recommended);
  const wordsId = useId();
  const handleClick = () => {
    if (disabled) return;
    onClick?.();
    onChange?.(!on);
  };
  const tags = (
    <>
      {isRecommended && (renderRecommendedTag ? renderRecommendedTag("option") : <RecommendedTag />)}
      {pick && (renderRecommendedTag ? renderRecommendedTag("assistant") : <RecommendedTag assistant />)}
    </>
  );
  // An option whose words may hold a web address: the button lies under its words instead of around them, so an address
  // is a link of its own beside the button, never inside it. Pressing the words is pressing the button (they let
  // presses through); pressing the link opens it and never picks the option; Tab reaches the link after the option.
  if (mayHoldLinks(shown.text) || mayHoldLinks(desc)) {
    const press = { type: "button" as const, "aria-pressed": on, "aria-labelledby": wordsId, disabled, onClick: handleClick, ...(marker ? { "data-tap-answer": "" } : {}) };
    return row ? (
      <div className={cx("relative flex w-full min-w-0", on && "text-surface", disabled && "opacity-45", className)}>
        <button {...press} className={cx("touch-hit absolute inset-0 rounded-control transition-colors",
          on ? "bg-ink" : cx("bg-field enabled:hover:bg-hover", (isRecommended || pick) && "ring-2 ring-inset ring-status-needs"))} />
        <span id={wordsId} className="pointer-events-none relative flex min-h-11 w-full min-w-0 items-center gap-2.5 px-3 py-1.5 text-left">
          {hint !== undefined && (renderHint ? renderHint(hint) : <DigitHint n={hint} />)}
          {multi && <ChoiceMark on={on} multi inverse />}
          <span className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2.5">
            <span className="min-w-0 text-meta font-semibold [overflow-wrap:anywhere]">{cardLinkWords(shown.text, { inverse: on })}{tags}</span>
            {desc && <span className={cx("min-w-0 grow text-label [overflow-wrap:anywhere]", on ? "opacity-80" : "text-ink-2")}>{cardLinkWords(desc, { inverse: on })}</span>}
          </span>
          {sending && <Spinner />}
        </span>
      </div>
    ) : (
      <div className={cx("relative -mx-1.5 flex min-w-0", disabled && "opacity-40", className)}>
        <button {...press} className="touch-hit absolute inset-0 rounded-control transition-colors duration-100 enabled:hover:bg-hover" />
        <span id={wordsId} className="pointer-events-none relative flex min-w-0 items-start gap-2 px-1.5 py-1.5 text-left">
          {hint !== undefined && (renderHint ? renderHint(hint) : <DigitHint n={hint} />)}
          <ChoiceMark on={on} multi={multi} />
          <span className="min-w-0">
            <span className={cx(DIALOG_NAME, "[overflow-wrap:anywhere]", on ? "text-ink" : "text-ink-2")}>
              {cardLinkWords(shown.text)}
              {tags}
            </span>
            {desc && <span className={cx(DIALOG_DESC, "[overflow-wrap:anywhere]")}>{cardLinkWords(desc)}</span>}
          </span>
        </span>
      </div>
    );
  }
  if (row) {
    return (
      <button type="button" aria-pressed={on} disabled={disabled} onClick={handleClick} {...(marker ? { "data-tap-answer": "" } : {})}
        className={cx(
          // touch-hit: the tap-area convention every answer keeps (ChatDock's guard); at 44 px tall it adds nothing
          "touch-hit flex min-h-11 w-full min-w-0 items-center gap-2.5 rounded-control px-3 py-1.5 text-left transition-colors disabled:opacity-45",
          on ? "bg-ink text-surface" : cx("bg-field enabled:hover:bg-hover", (isRecommended || pick) && "ring-2 ring-inset ring-status-needs"),
          className,
        )}
      >
        {hint !== undefined && (renderHint ? renderHint(hint) : <DigitHint n={hint} />)}
        {multi && <ChoiceMark on={on} multi inverse />}
        {/* the consequence sits beside the label when the whole sentence fits there, else it moves to the next line
            whole; never cut: seeing where an option leads before pressing it is the point of the row (#23243) */}
        <span className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2.5">
          <span className="shrink-0 text-meta font-semibold whitespace-nowrap">{shown.text}{tags}</span>
          {desc && <span className={cx("min-w-0 grow text-label [overflow-wrap:anywhere]", on ? "opacity-80" : "text-ink-2")}>{desc}</span>}
        </span>
        {/* a press answers: no "›", which opens something everywhere else; only the answer on its way shows here */}
        {sending && <Spinner />}
      </button>
    );
  }
  return (
    <button type="button" aria-pressed={on} disabled={disabled} onClick={handleClick} {...(marker ? { "data-tap-answer": "" } : {})} className={cx("touch-hit -mx-1.5 flex items-start gap-2 rounded-control px-1.5 py-1.5 text-left transition-colors duration-100 enabled:hover:bg-hover disabled:opacity-40", className)}>
      {hint !== undefined && (renderHint ? renderHint(hint) : <DigitHint n={hint} />)}
      <ChoiceMark on={on} multi={multi} />
      <span className="min-w-0">
        <span className={cx(DIALOG_NAME, on ? "text-ink" : "text-ink-2")}>
          {shown.text}
          {tags}
        </span>
        {desc && <span className={DIALOG_DESC}>{desc}</span>}
      </span>
    </button>
  );
}
