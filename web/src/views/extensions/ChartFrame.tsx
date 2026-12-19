// What an extension chart draws around its plot: the header (title, unit, the series legend) and the detail line. It is
// apart from ExtensionChart so ViewBody can draw the same frame, with an empty plot of the same height, while the chart's
// chunk loads (lib/lazy-page.ts): the item is as tall before the chunk arrives as after, and nothing below it moves.
import type { ReactNode } from "react";
import { t } from "../../i18n";
import { pointText, seriesColors } from "../../lib/extension-ui-presentation";
import type { UIItem } from "../../lib/extension-ui";
import { cx } from "../../ui/atoms";

/** The labels under the plot, px. */
export const LABEL_H = 18;

/** The plot's height without its labels, px. */
export function plotHeight(compact?: boolean): number {
  return compact ? 60 : 148;
}

/** The chart's mark kind: a line chart, or bars (the default). */
export function chartKind(item: UIItem): "bar" | "line" {
  return item.kind === "line" ? "line" : "bar";
}

/** Tabular values for assistive technology, shared by both XY renderers. */
export function ChartSeriesTable({ item, caption }: { item: UIItem; caption?: string }) {
  const series = item.series ?? [];
  const columns = series.map((s) => ({ ...s, unit: s.axis === "right" ? item.right_unit : item.unit }));
  return (
    <table>
      {caption && <caption>{caption}</caption>}
      <thead>
        <tr>
          <th scope="col">{item.title || t("extensions-extensionchart.label")}</th>
          {columns.map((s, k) => <th key={k} scope="col">{s.name || s.unit || t("extensions-extensionchart.value")}</th>)}
        </tr>
      </thead>
      <tbody>
        {series[0]?.points.map(({ label }, i) => (
          <tr key={i}>
            <th scope="row">{label}</th>
            {columns.map((s, k) => <td key={k}>{s.points[i] ? pointText(s.points[i], s.unit) : ""}</td>)}
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export function ChartFrame({ item, compact, colors, children }: { item: UIItem; compact?: boolean; colors?: string[]; children: ReactNode }) {
  const series = item.series ?? [];
  const kind = chartKind(item);
  const right = series.some((s) => s.axis === "right") || [...(item.reference_lines ?? []), ...(item.reference_bands ?? [])].some((a) => a.axis === "right");
  const title = item.title;
  const swatches = colors ?? seriesColors(series);
  return (
    <div className={cx(compact ? "px-4 py-2" : "px-4 pt-3 pb-2.5")}>
      {(title || series.length > 1 || (item.unit && !compact) || (right && item.right_unit && !compact)) && (
        <div className="mb-1.5 flex flex-wrap items-baseline gap-x-3 gap-y-1">
          {title && <h4 className={cx("min-w-0 truncate font-medium text-ink-2", compact ? "text-submeta" : "text-tree-row")}>{title}</h4>}
          {/* the axis' numbers are in the unit: say it once */}
          {item.unit && !compact && <span className="-ml-1.5 min-w-0 truncate text-submeta text-ink-3">{title ? `· ${item.unit}` : item.unit}</span>}
          {right && item.right_unit && !compact && <span data-right-unit className="-ml-1.5 min-w-0 truncate text-submeta text-ink-3">{title || item.unit ? `· ${item.right_unit}` : item.right_unit}</span>}
          <span className="flex-1" />
          {series.length > 1 && (
            <span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5">
              {series.map((s, i) => (
                <span key={i} className="flex min-w-0 items-center gap-1.5 text-[11px] text-ink-2">
                  {(s.kind ?? kind) === "bar" || (s.kind ?? kind) === "area" ? (
                    <span aria-hidden className="inline-block size-2 shrink-0 rounded-[2px]" style={{ background: swatches[i] }} />
                  ) : (
                    <span aria-hidden className="inline-block h-[2px] w-3 shrink-0 rounded-full" style={{ background: swatches[i] }} />
                  )}
                  <span className="min-w-0 truncate">{s.name}</span>
                </span>
              ))}
            </span>
          )}
        </div>
      )}
      {children}
      {item.detail && <p className={cx("mt-1 text-ink-3", compact ? "text-[11px]" : "text-submeta")}>{item.detail}</p>}
    </div>
  );
}
