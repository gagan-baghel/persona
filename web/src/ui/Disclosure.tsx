// One way to fold and unfold, everywhere on the web (docs/design/DESIGN_SYSTEM.md 3.10.1): a quiet button that stays
// where it is, a chevron that turns down, its words becoming "Hide", and what it holds opening under it with Collapse's
// motion. Four kinds of words and no others: "Show full text" for a long text, "Show all N" for a list, "Details" for
// facts only someone digging needs, "Original" for the raw text under those. Never the browser's own <details>.
// A fold whose header names its section instead (a form's "Advanced options", a list headed by a row of its own) is
// DisclosureSection (./DisclosureSection.tsx), with this chevron and the same motion.
import { useState, type ReactNode } from "react";
import { Button, Collapse, cx, foldMotion } from "./atoms";
import { Icon } from "./icons";
import { t } from "../i18n";

export type DisclosureKind = "details" | "raw" | "full" | "all";

/** What the button says: its kind's words while folded ("Show all N" with the count), "Hide" once open; the original
 *  text keeps its name either way, as it is the second fold inside the details. */
export function disclosureLabel(kind: DisclosureKind, open: boolean, count = 0): string {
  if (kind === "raw") return t("ui-disclosure.raw");
  if (open) return t(kind === "details" ? "ui-disclosure.hide" : "ui-disclosure.show_less");
  if (kind === "all") return t("ui-disclosure.show_all", { count });
  return t(kind === "full" ? "ui-disclosure.full_text" : "ui-disclosure.details");
}

/** The fold's chevron: pointing right while folded, turning down once open (a section header's too, DisclosureSection). */
export function DisclosureChevron({ open, size = 12, className }: { open: boolean; size?: number; className?: string }) {
  return <Icon name="chevronRight" size={size} stroke={2.2}
    className={cx("transition-transform motion-reduce:transition-none", foldMotion(open), open && "rotate-90", className)} />;
}

/** A caller's own data-* attributes, kept on the fold's outer box (a test's or a style's hook). */
export type DataAttributes = { [key: `data-${string}`]: string | boolean | undefined };

/** The button alone, for a caller that grows its own content (a clamped text, a list's hidden rows) or lays the button
 *  out in a row of actions with the content further down (ErrorNotice). */
export function DisclosureButton({ kind = "details", open, onToggle, count, controls, className, testId, ...data }: { kind?: DisclosureKind; open: boolean; onToggle: () => void; count?: number; controls?: string; className?: string; testId?: string } & DataAttributes) {
  const hasPadding = className ? /(?:^|\s)!?p(?:[xlr])?-/.test(className) : false;
  return (
    <Button tone="quiet" size="sm" expanded={open} aria-controls={controls} testId={testId} onClick={onToggle} className={cx("touch-hit", !hasPadding && "pl-1.5 pr-2", open && "text-ink", className)} {...data}>
      <DisclosureChevron open={open} />
      {disclosureLabel(kind, open, count)}
    </Button>
  );
}

/** What a disclosure holds, opening under its button: mounted when it opens (nothing folded costs a node or turns up
 *  in the page's find), held while it closes. `className` goes on the padded box inside. */
export function DisclosurePanel({ open, children, className, id }: { open: boolean; children: ReactNode; className?: string; id?: string }) {
  return (
    <Collapse open={open} lazy>
      <div id={id} className={cx("pt-2", className)}>
        {children}
      </div>
    </Collapse>
  );
}

/** A button and what it unfolds under it, folded at first. */
export function Disclosure({ kind = "details", children, className, panelClassName, testId, ...data }: { kind?: DisclosureKind; children: ReactNode; className?: string; panelClassName?: string; testId?: string } & DataAttributes) {
  const [open, setOpen] = useState(false);
  return (
    <div className={cx("flex min-w-0 flex-col", className)} data-testid={testId} {...data}>
      <DisclosureButton kind={kind} open={open} onToggle={() => setOpen((o) => !o)} className="-ml-2 self-start" />
      <DisclosurePanel open={open} className={panelClassName}>
        {children}
      </DisclosurePanel>
    </div>
  );
}
