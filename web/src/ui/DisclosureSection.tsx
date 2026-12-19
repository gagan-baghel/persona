// A fold whose header names what it holds (docs/design/DESIGN_SYSTEM.md 3.10.1): a group of form fields the form needs
// to call by name ("Advanced options" where a form has several folds), a section named after its content, or a list
// headed by a row of its own (an icon, a title, a count). The header keeps its own words, as it names a place rather
// than saying "Details"; the chevron, aria-expanded and Collapse's motion are Disclosure's. Facts in a card and raw text
// use Disclosure and its four kinds of words instead.
import { useState, type ReactNode, type Ref } from "react";
import { Collapse, cx } from "./atoms";
import { DisclosureChevron, type DataAttributes } from "./Disclosure";

/** The header alone, for a caller that holds the open state: a button with the caller's row in it and the chevron at
 *  its start or end. Without a `className` it is a full-width row; one replaces that layout whole. */
export function DisclosureHeader({ open, onToggle, children, className, chevron = "start", chevronSize, chevronClassName, controls, testId, ref, ...data }: {
  open: boolean;
  onToggle: () => void;
  children: ReactNode;
  className?: string;
  chevron?: "start" | "end";
  chevronSize?: number;
  chevronClassName?: string;
  controls?: string;
  testId?: string;
  ref?: Ref<HTMLButtonElement>;
} & DataAttributes) {
  const mark = <DisclosureChevron open={open} size={chevronSize} className={cx("shrink-0", chevronClassName)} />;
  return (
    <button ref={ref} type="button" aria-expanded={open} aria-controls={controls} data-testid={testId} onClick={onToggle} {...data}
      className={cx("text-left", className ?? "flex w-full min-w-0 items-center gap-2")}>
      {chevron === "start" && mark}
      {children}
      {chevron === "end" && mark}
    </button>
  );
}

/** What a header folds, unclipped once still, so a field's focus ring or a picker's menu inside is not cut off.
 *  Kept mounted while folded (inert), as the browser's own fold kept it: a form's folded fields keep what was typed
 *  and their own state. `lazy`: mounted only once opened, for a long list or output nobody may open. `className` goes
 *  on the box inside. */
export function DisclosureBody({ open, children, className, id, lazy = false }: { open: boolean; children: ReactNode; className?: string; id?: string; lazy?: boolean }) {
  return (
    <Collapse open={open} lazy={lazy} unclipped>
      <div id={id} className={className}>{children}</div>
    </Collapse>
  );
}

/** A header and the body it folds, folded at first unless `defaultOpen`. `bodyId` names the body for the header's
 *  aria-controls. */
export function DisclosureSection({ header, children, defaultOpen = false, lazy = false, id, className, headerClassName, bodyClassName, bodyId, chevron, chevronSize, chevronClassName, testId, headerTestId, ...data }: {
  header: ReactNode;
  children: ReactNode;
  defaultOpen?: boolean;
  /** Mount the body only once opened (DisclosureBody). */
  lazy?: boolean;
  /** The outer box's id (a page's anchor). */
  id?: string;
  className?: string;
  headerClassName?: string;
  bodyClassName?: string;
  bodyId?: string;
  chevron?: "start" | "end";
  chevronSize?: number;
  chevronClassName?: string;
  testId?: string;
  headerTestId?: string;
} & DataAttributes) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <div id={id} className={className} data-testid={testId} {...data}>
      <DisclosureHeader open={open} onToggle={() => setOpen((o) => !o)} className={headerClassName} chevron={chevron} chevronSize={chevronSize} chevronClassName={chevronClassName} controls={bodyId} testId={headerTestId}>
        {header}
      </DisclosureHeader>
      <DisclosureBody open={open} className={bodyClassName} id={bodyId} lazy={lazy}>
        {children}
      </DisclosureBody>
    </div>
  );
}
