// UI version 18 collapsible section wrapper (loaded on demand only when a view uses Section.collapsible).
import { useId, type ReactNode } from "react";
import type { UISection } from "../../lib/extension-ui";
import { hue } from "../../lib/extension-ui-v6";
import { t } from "../../i18n";
import { Collapse, cx, EASE, Spinner } from "../../ui/atoms";
import { DisclosureChevron } from "../../ui/Disclosure";
import { Icon } from "../../ui/icons";
import { ROW_ICON } from "./icon-map";
import { useNativeState } from "./native-state";
import type { ViewHandlers } from "./ViewBody";
import { glyphOf } from "./ViewBody6";

export interface CollapsibleSectionProps {
  section: UISection;
  embedded?: boolean;
  compact?: boolean;
  bare?: boolean;
  card?: boolean;
  nodeHandlers?: ViewHandlers["nodeHandlers"];
  busy: string;
  canPress?: ViewHandlers["canPress"];
  onPress: ViewHandlers["onPress"];
  children: ReactNode;
}

export function CollapsibleSection({
  section, embedded, compact, bare, card, nodeHandlers, busy, canPress, onPress, children,
}: CollapsibleSectionProps) {
  const local = section.key ? nodeHandlers?.(section.key).local : undefined;
  const [expanded, setExpanded] = useNativeState(local, "section-open", section.collapsed !== true);
  const panelId = useId();
  const glyph = glyphOf(section.icon, ROW_ICON);
  const link = section.link;
  const linkPending = !!link && busy === link.action.id;
  const headerTitle = section.title || t("ui-disclosure.details");
  const wrappedCard = !compact && !bare && !card;

  return (
    <section
      data-section-collapsible=""
      data-section-expanded={expanded ? "true" : "false"}
      style={{ animation: `fade-up 280ms ${EASE} both` }}
      className={cx(
        bare && "py-0.5",
        wrappedCard && (embedded ? "overflow-clip rounded-control bg-inset shadow-hairline" : "overflow-clip rounded-card bg-surface shadow-card"),
      )}
    >
      <div
        className={cx(
          "flex min-w-0 items-center gap-1.5",
          wrappedCard ? "px-4 py-2.5" : card ? "px-4 pt-3 pb-1.5" : compact ? "px-4 py-1.5" : "px-3 py-2",
        )}
      >
        <button
          type="button"
          aria-expanded={expanded}
          aria-controls={panelId}
          onClick={() => setExpanded((o) => !o)}
          className="flex min-w-0 flex-1 items-center gap-2 rounded-control py-0.5 text-left transition-colors hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          <DisclosureChevron open={expanded} size={12} className="shrink-0 text-ink-3" />
          {glyph && <Icon name={glyph} size={14} className="shrink-0" style={{ color: hue(section.icon_color, "var(--ink-2)") }} />}
          <span className={cx("min-w-0 flex-1 truncate font-medium", wrappedCard || card ? "text-meta text-ink" : "text-label text-ink-2")}>
            {headerTitle}
          </span>
        </button>
        {link && (
          <button
            type="button"
            disabled={!!busy || (canPress ? !canPress(link.action) : false)}
            onClick={() => onPress(link.action)}
            className="touch-hit -my-1 -mr-1.5 flex max-w-[45%] shrink-0 items-center gap-0.5 rounded-control px-1.5 py-1 text-label whitespace-nowrap text-accent-ink transition-colors enabled:hover:bg-hover disabled:text-ink-3"
          >
            <span className="truncate">{link.title}</span>
            {linkPending ? <Spinner /> : <Icon name="chevronRight" size={11} stroke={2.2} className="shrink-0" />}
          </button>
        )}
      </div>
      <Collapse open={expanded} unclipped>
        <div id={panelId} className={cx(wrappedCard && "border-t border-line/70")}>
          {children}
          {section.footer && (
            <p className={cx("leading-relaxed text-submeta text-ink-3", compact ? "px-4 pb-1" : "px-4 pt-1 pb-3")}>
              {section.footer}
            </p>
          )}
        </div>
      </Collapse>
    </section>
  );
}
