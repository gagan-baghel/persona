// The one shape of every reference waiting above the composer's input (#29430): a forwarded message, the quote and the
// comments. An inset card with the accent rule at its left, a heading line (its mark and where it comes from) in
// `ink-3`, what it carries under it, and × at its end. A long passage folds to its lines and opens in place.
import { useLayoutEffect, useRef, useState, type HTMLAttributes, type ReactNode } from "react";
import { cx, EASE } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

type BarProps = Omit<HTMLAttributes<HTMLDivElement>, "children"> & {
  heading: ReactNode;
  remove?: { label: string; run: () => void };
  children?: ReactNode;
};

/** A reference over the input: the rule, the heading, the content and its ×. */
export function ReferenceBar({ heading, remove, children, className, style, ...rest }: BarProps) {
  return (
    <div
      {...rest}
      className={cx("flex min-w-0 items-start gap-2 rounded-control bg-inset py-1.5 pr-1 pl-2 shadow-hairline", className)}
      style={{ animation: `pop-in 180ms ${EASE} both`, ...style }}
    >
      <span aria-hidden className="w-[3px] shrink-0 self-stretch rounded-full bg-accent" />
      <div className="flex min-w-0 flex-1 flex-col items-start gap-0.5 py-px">
        <div className="flex w-full min-w-0 items-center gap-1 text-submeta font-medium whitespace-nowrap text-ink-3" data-reference-heading>
          {heading}
        </div>
        {children}
      </div>
      {remove && (
        <button
          type="button"
          aria-label={remove.label}
          title={remove.label}
          onClick={remove.run}
          className="touch-hit flex size-6 shrink-0 items-center justify-center rounded-full text-ink-3 transition-colors hover:bg-hover-2 hover:text-ink-2"
        >
          <Icon name="x" size={12} stroke={2.4} />
        </button>
      )}
    </div>
  );
}

/** A reference's words folded to `lines`, with a button that opens the whole passage in place and folds it again. */
export function FoldedText({ text, lines = 2, expand, collapse }: { text: string; lines?: 1 | 2; expand: string; collapse: string }) {
  const ref = useRef<HTMLSpanElement>(null);
  const [long, setLong] = useState(false);
  const [open, setOpen] = useState(false);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || open) return;
    const measure = () => setLong(el.scrollHeight > el.clientHeight + 1);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [text, open]);
  return (
    <>
      <span
        ref={ref}
        className={cx(
          open ? "whitespace-pre-line" : lines === 1 ? "line-clamp-1" : "line-clamp-2",
          "max-w-full text-tree-row leading-[1.5] text-ink-2 [overflow-wrap:anywhere]",
        )}
        data-reference-text
        data-open={open || undefined}
      >
        {text}
      </span>
      {(long || open) && (
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((o) => !o)}
          data-reference-toggle
          className="-ml-1 inline-flex items-center gap-0.5 rounded-control px-1 text-submeta font-medium whitespace-nowrap text-ink-3 transition-colors hover:bg-hover-2 hover:text-ink-2 pointer-coarse:min-h-11"
        >
          {open ? collapse : expand}
          <Icon name="chevron" size={11} className={cx("shrink-0", open && "rotate-180")} />
        </button>
      )}
    </>
  );
}
