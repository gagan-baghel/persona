import { Suspense, useState, type ReactNode } from "react";
import { lazyPage } from "../../lib/lazy-page";
import type { Context } from "../../lib/turns";
import { cx } from "../../ui/atoms";
import { DisclosureBody, DisclosureHeader } from "../../ui/DisclosureSection";
import { Icon, type IconName } from "../../ui/icons";
import { t } from "../../i18n";
import type { ContextLinkProps } from "./ContextDetails";

// What a message carries besides what the user wrote (picked page excerpts, everything a Feishu /agent request hands
// its agent): one folded row under the bubble; open, a list of titles; each title opens to its text. The row is the
// shared fold's header (DisclosureHeader, DESIGN_SYSTEM 3.10.1): its own icon and count, the fold's chevron and motion.

export const CONTEXT_ICONS: Record<string, IconName> = { instructions: "info", doc: "book", edit: "pencil", skill: "spark", repository: "git" };
const ContextDetails = lazyPage(() => import("./ContextDetails").then((m) => m.ContextDetails));

export type { ContextLinkClick, ContextLinkProps } from "./ContextDetails";

export interface ContextGroupProps extends ContextLinkProps {
  contexts: Context[];
  /** Controlled disclosure state; omitting it keeps the internal toggle state. */
  open?: boolean;
  /** Called when the user toggles the disclosure. */
  onOpenChange?: (open: boolean) => void;
  /** Controlled details renderer skips the default lazy ContextDetails chunk. */
  renderDetails?: (contexts: Context[]) => ReactNode;
  /** Which side of its row the group lines up on. The default "end" keeps the right-aligned user bubble layout
   *  (the header sits at the 560 px box's end and stays there when opened); a relayed source block is left-aligned
   *  ("start") so the row does not jump right when it opens (#23779). */
  align?: "start" | "end";
}

export function contextLabel(c: Context): string {
  if (c.kind === "skill") return `${t("link-contextchips.skill")} · ${c.title ?? ""} · ${c.text.split("\n")[0]}`;
  return c.title || c.url || t("chat-contextgroup.quote");
}

export function contextSummary(cs: Context[]): string {
  if (cs.length === 1) return t(cs[0].kind === "edit" ? "chat-contextgroup.summary_edit" : "chat-contextgroup.summary_single", { label: contextLabel(cs[0]) });
  return t("chat-contextgroup.summary_many", { count: cs.length });
}

export function ContextGroup({ contexts, open: controlledOpen, onOpenChange, renderDetails, align = "end", ...linkProps }: ContextGroupProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(false);
  const open = controlledOpen ?? uncontrolledOpen;
  const one = contexts.length === 1;
  const toggle = () => {
    const next = !open;
    if (controlledOpen === undefined) setUncontrolledOpen(next);
    onOpenChange?.(next);
  };
  return (
    <div data-context-group={align} className={cx("flex max-w-full flex-col", align === "start" ? "items-start" : "items-end", open && "w-[min(100%,560px)]")}>
      <DisclosureHeader open={open} onToggle={toggle} chevron="end" chevronSize={13}
        className="flex max-w-full min-w-0 items-center gap-1.5 rounded-control px-2 py-1 text-[12px] whitespace-nowrap text-ink-3 transition-colors duration-100 hover:bg-hover-2 hover:text-ink-2">
        <Icon name={one ? CONTEXT_ICONS[contexts[0].kind] ?? "quote" : "layers"} size={13} className="shrink-0" />
        <span className="min-w-0 truncate">{contextSummary(contexts)}</span>
      </DisclosureHeader>
      <div className="w-full">
        <DisclosureBody open={open} lazy>
          {renderDetails ? (
            <ControlledContextDetails contexts={contexts} renderDetails={renderDetails} />
          ) : (
            <Suspense fallback={null}><ContextDetails contexts={contexts} {...linkProps} /></Suspense>
          )}
        </DisclosureBody>
      </div>
    </div>
  );
}

function ControlledContextDetails({ contexts, renderDetails }: { contexts: Context[]; renderDetails: (contexts: Context[]) => ReactNode }) {
  return <>{renderDetails(contexts)}</>;
}
