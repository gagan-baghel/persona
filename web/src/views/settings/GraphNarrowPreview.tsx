// Settings › Labs "Graph cards that fit a phone" (#30400): the live Before / After miniature beside the switch
// (docs/design/PRINCIPLES.md, "Visual and layout switches"). Both drawings come from the same three sample steps in
// the design system's tokens, with no image asset; the side the switch currently selects is ringed and marked current.
// Nothing moves, so reduced motion needs nothing of its own.
import { t } from "../../i18n";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

const surface = "mt-2 rounded-control border border-line bg-inset p-2.5 text-submeta leading-snug text-ink-2";
const STEPS = ["graph_preview_step_1", "graph_preview_step_2", "graph_preview_step_3"] as const;

/** A sample node: the graph node's card surface, radius and hairline border at miniature size. */
function Node({ text, wrap }: { text: string; wrap?: boolean }) {
  return (
    <span className={cx("block w-[88px] shrink-0 rounded-chip border border-line bg-surface px-1.5 py-1 text-submeta leading-tight font-medium text-ink", wrap ? "line-clamp-2 break-words" : "truncate")}>
      {text}
    </span>
  );
}

/** Before: left to right, one line per title, no arrowhead; the third step runs off the narrow frame. */
function Across() {
  return (
    <span aria-hidden className="flex items-center overflow-hidden">
      {STEPS.map((key, i) => (
        <span key={key} className="flex shrink-0 items-center">
          {i > 0 && <span className="h-px w-3 bg-ink-3" />}
          <Node text={t(`settings-labs.${key}`)} />
        </span>
      ))}
    </span>
  );
}

/** After: top to bottom, titles on up to two lines, a small arrowhead at the end of each edge. */
function Down() {
  return (
    <span aria-hidden className="flex flex-col items-center">
      {STEPS.map((key, i) => (
        <span key={key} className="flex flex-col items-center">
          {i > 0 && (
            <Icon name="arrow-down" size={12} className="text-ink-3" />
          )}
          <Node text={t(`settings-labs.${key}`)} wrap />
        </span>
      ))}
    </span>
  );
}

function Side({ label, current, children }: { label: string; current: boolean; children: React.ReactNode }) {
  return (
    <div
      data-preview-side={current ? "current" : undefined}
      aria-current={current ? "true" : undefined}
      className={cx("flex min-w-0 flex-col gap-1.5 rounded-control bg-surface p-2", current ? "ring-1 ring-accent" : "border border-line")}
    >
      <span className={cx("text-submeta font-medium", current ? "text-accent-ink" : "text-ink-3")}>{label}</span>
      <div className="w-[120px] max-w-full self-center overflow-hidden">{children}</div>
    </div>
  );
}

export function GraphNarrowPreview({ on }: { on: boolean }) {
  return (
    <div className={surface} data-settings-preview="graph-narrow" data-preview-value={on ? "on" : "off"}>
      <p className="mb-1.5 font-medium">{t("settings-labs.preview")}</p>
      <p className="sr-only">{t(on ? "settings-labs.graph_preview_on" : "settings-labs.graph_preview_off")}</p>
      <div className="grid grid-cols-2 gap-2">
        <Side label={t("settings-labs.graph_preview_before")} current={!on}><Across /></Side>
        <Side label={t("settings-labs.graph_preview_after")} current={on}><Down /></Side>
      </div>
    </div>
  );
}
