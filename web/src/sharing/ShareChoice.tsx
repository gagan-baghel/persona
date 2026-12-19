import { cx } from "../ui/atoms";
import { onSegmentKey, SegmentedTrack } from "../ui/Segmented";

/** A row that picks one value (DESIGN_SYSTEM 3.7.1.1): a radio group on the shared segmented track. The Share dialog's
 *  and the review snapshot dialog's expiry and other one-of choices, so both dialogs draw them the same way. */
export function ShareChoice({ label: name, value, options, onChange, disabled }: { label: string; value: string; options: { v: string; label: string; disabled?: boolean }[]; onChange: (v: string) => void; disabled?: boolean }) {
  return (
    <SegmentedTrack role="radiogroup" label={name} className={cx("share-choice-track flex flex-wrap gap-0.5 rounded-control p-0.5", disabled && "opacity-60")} thumbClassName="rounded-chip">
      {options.map((o, i) => (
        <button key={o.v} type="button" role="radio" aria-checked={value === o.v} data-selected={value === o.v} tabIndex={value === o.v ? 0 : -1}
          disabled={disabled || o.disabled}
          onClick={() => onChange(o.v)}
          onKeyDown={(e) => onSegmentKey(e, i, options.length, (j) => { if (!options[j].disabled) onChange(options[j].v); })}
          className={cx("relative z-[1] h-8 flex-1 rounded-chip px-3 text-meta whitespace-nowrap transition-colors duration-150 disabled:cursor-default disabled:opacity-45",
            value === o.v ? "font-medium text-ink" : "text-ink-3 enabled:hover:text-ink-2")}>
          {o.label}
        </button>
      ))}
    </SegmentedTrack>
  );
}
