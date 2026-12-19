// Forwarded messages over a box (#3899; iOS QuoteBarRow with the forward arrow and route): the quote bar's shape
// (ComposerQuoteBars.tsx QuoteBar), the arrow before "Forwarded from Claude · chat", its first words, and the line saying which
// computer it comes from and where it goes. Several of one chat forwarded at once (#3838) are one bar
// (ForwardGroup.tsx, its own chunk). Over a chat's composer (ForwardCard.tsx ForwardBars), New agent's first message
// and Forward to's preview. No store or router here: New agent takes it alone.
import { t } from "../../i18n";
import { forwardHeading, forwardSummary } from "../../lib/forward";
import type { ContextRef } from "../../lib/links";
import { Icon } from "../../ui/icons";
import { FoldedText, ReferenceBar } from "./ReferenceBar";

export type Forward = Pick<ContextRef, "title" | "text" | "attrs" | "route">;

/** One forward over a box: the quote bar's shape, the arrow, the heading, the words (Show all opens them in place) and the route. */
export function ForwardBar({ forward, lines = 2, onRemove }: { forward: Forward; lines?: 1 | 2; onRemove?: () => void }) {
  const heading = forwardHeading(forward.attrs);
  const summary = forwardSummary(forward.text);
  return (
    <Bar heading={heading} title={`${heading}\n${forward.text}`} route={forward.route} remove={onRemove && { label: t("chat-forward.remove"), run: onRemove }}>
      <FoldedText text={summary} lines={lines} expand={t("chat-forward.show_all")} collapse={t("chat-forward.collapse")} />
    </Bar>
  );
}

/** The bar's shape (ReferenceBar.tsx, shared with the quote and the comments), heading, route and ×; ForwardGroup.tsx
 *  draws a group in it. */
export function Bar({ heading, title, route, remove, group, children }: { heading: string; title: string; route?: string; remove?: { label: string; run: () => void }; group?: number; children: React.ReactNode }) {
  return (
    <ReferenceBar
      title={title}
      aria-label={[heading, route].filter(Boolean).join(" · ")}
      role="group"
      data-forward-bar
      data-forward-group={group}
      heading={
        <>
          <Icon name="forward" size={12} className="shrink-0" />
          <span className="min-w-0 truncate">{heading}</span>
        </>
      }
      remove={remove}
    >
      {children}
      {route && (
        <span className="max-w-full min-w-0 truncate text-submeta text-ink-3" data-forward-route>
          {route}
        </span>
      )}
    </ReferenceBar>
  );
}
