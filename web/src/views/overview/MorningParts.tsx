// The morning glance's shared pieces (views/Home.tsx): no cards, a section is its title and a rule running to the
// right, and its lines sit on the page itself.
import { formatDate } from "../../i18n";
import { href, onLinkClick, type Route } from "../../lib/router";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

/** A section's head: its title, a count in the section's colour, a rule to the right, a link at the end. */
export function Rule({ title, count, tone, link }: { title: string; count?: number | string; tone?: string; link?: { to: Route; label: string; placementId?: string } }) {
  return (
    <div className="mb-3 flex items-center gap-2.5 text-tree-row">
      <h2 className="shrink-0 font-semibold text-ink-2">{title}</h2>
      {count !== undefined && <span title={`${title}: ${count}`} className={cx("font-semibold tabular-nums", tone ?? "text-ink-3")}><span aria-hidden>{count}</span><span className="sr-only">{title}: {count}</span></span>}
      <span aria-hidden className="h-px min-w-4 flex-1 bg-line" />
      {link && (
        <a data-ui-placement={link.placementId} href={href(link.to)} onClick={(e) => onLinkClick(e, link.to)} className="flex shrink-0 items-center gap-1 whitespace-nowrap text-ink-3 hover:text-ink-2">
          {link.label}
          <Icon name="arrowRight" size={11} stroke={2.2} />
        </a>
      )}
    </div>
  );
}

/** What a section says when it has nothing: one quiet line where its rows would be. */
export function Quiet({ children }: { children: React.ReactNode }) {
  return <p className="py-1 text-meta text-ink-3">{children}</p>;
}

/** "09:00", in the browser's clock. */
export const clock = (d?: Date | string) => (d ? formatDate(d, { hour: "2-digit", minute: "2-digit" }) : "");

/** A percentage's colour: red from 90, orange from 75, else the text's. */
export const loadTone = (v: number) => (v >= 90 ? "text-red" : v >= 75 ? "text-orange" : "text-ink");
