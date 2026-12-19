// A sidebar list's filter (Active / Queued / Done, Mine / Continued / Scheduled, the derived-work popover's Active /
// To-dos / All): a value picked on the design system's segmented track, in the look of the sidebar's quick filters
// (Sidebar.tsx FilterBar). Not a hand-written tab list (src/ui/Tabs.guard.test.ts), and not ui/Tabs, the page's tab bar,
// which picks panels and is wider than the sidebar. The strip scrolls sideways when it does not fit, its end faded, and
// a mouse wheel scrolls it (useSidewaysRow).
import type { ReactNode } from "react";
import { cx } from "../ui/atoms";
import { onSegmentKey, SegmentedTrack } from "../ui/Segmented";
import { useSidewaysRow } from "../ui/use-sideways-row";

// only the mask's alpha counts, so the color is a name, not a hex value
const FADE = { maskImage: "linear-gradient(to right, black calc(100% - 16px), transparent)" };

export interface FilterSegment<T extends string> {
  id: T;
  label: string;
  /** How many the filter holds; nothing at zero. */
  count?: number;
  /** A live mark before the words (the state of what the filter holds). */
  leading?: ReactNode;
  /** The segment's own data attributes (what tests and the page's other code find it by). */
  attrs?: Record<string, string>;
}

export function SidebarFilterSegments<T extends string>({ options, value, onChange, label, className, ...rest }: {
  options: readonly FilterSegment<T>[];
  value: T;
  onChange: (id: T) => void;
  /** The group's name for a screen reader. */
  label: string;
  className?: string;
} & Record<`data-${string}`, unknown>) {
  const row = useSidewaysRow({ chosen: value });
  return (
    <div {...rest} ref={row} className={cx("scrollbar-none flex min-w-0 overflow-x-auto", className)} style={FADE}>
      <SegmentedTrack role="radiogroup" label={label} className="inline-flex shrink-0 items-center gap-0.5 rounded-full p-0.5" thumbClassName="rounded-full">
        {options.map((o, i) => {
          const on = o.id === value;
          return (
            <button
              key={o.id}
              type="button"
              role="radio"
              aria-checked={on}
              data-selected={on}
              tabIndex={on ? 0 : -1}
              {...o.attrs}
              onClick={() => { if (!on) onChange(o.id); }}
              onKeyDown={(e) => onSegmentKey(e, i, options.length, (j) => onChange(options[j]!.id))}
              className={cx("touch-hit relative z-[1] flex h-6 items-center gap-1 whitespace-nowrap rounded-full px-2 text-submeta transition-colors duration-150", on ? "font-medium text-ink" : "text-ink-2 hover:text-ink")}
            >
              {o.leading}
              {o.label}
              {o.count ? <span className={cx("tabular-nums", on ? "text-ink-2" : "text-ink-3")}>{o.count}</span> : null}
            </button>
          );
        })}
      </SegmentedTrack>
      <span aria-hidden className="w-4 shrink-0" />
    </div>
  );
}
