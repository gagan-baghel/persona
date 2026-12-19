// The Push Grading chart's spec (PR-D1): the filled 7-day axis from lib/push-stats becomes a stacked bar with the
// three disjoint stacks the hub's daily counts support — sent (delivered), held (all intercepts except P2 silent)
// and silenced (ln_p2_silent). The reason split is already aggregated in push-stats; this file only maps totals to
// the chart engine's series shape and translates the legend words.
import { t } from "../../../i18n";
import type { UIItem } from "../../../lib/extension-ui";
import type { PushDayTotals } from "../../../lib/push-stats";

/** The axis labels are the hub's UTC day keys as compact MM/DD (no timezone shift). */
export function pushDayLabel(date: string): string {
  return /^\d{4}-\d{2}-\d{2}$/.test(date) ? date.slice(5).replace("-", "/") : date;
}

/** Null when the whole window has no push activity, so the section can leave the chart out rather than draw empty axes. */
export function pushGradingChart(days: readonly PushDayTotals[]): UIItem | null {
  if (!days.length || days.every((d) => d.sent + d.held + d.silenced === 0)) return null;
  const points = (pick: (d: PushDayTotals) => number) => days.map((d) => ({ label: pushDayLabel(d.date), value: pick(d) }));
  return {
    type: "chart",
    kind: "bar",
    stacked: true,
    title: t("overview-morning.push_chart_title"),
    detail: t("overview-morning.push_chart_detail"),
    series: [
      { name: t("overview-morning.push_series_sent"), points: points((d) => d.sent) },
      { name: t("overview-morning.push_series_held"), points: points((d) => d.held) },
      { name: t("overview-morning.push_series_silenced"), points: points((d) => d.silenced) },
    ],
  };
}
