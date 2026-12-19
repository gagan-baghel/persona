import { describe, expect, it } from "vitest";
import { t } from "../../../i18n";
import type { PushDayTotals } from "../../../lib/push-stats";
import { pushDayLabel, pushGradingChart } from "./push-grading";

const days: PushDayTotals[] = [
  { date: "2026-11-29", sent: 1, held: 0, silenced: 0, intercepted: 0 },
  { date: "2026-11-30", sent: 2, held: 1, silenced: 0, intercepted: 1 },
  { date: "2026-12-01", sent: 3, held: 0, silenced: 1, intercepted: 1 },
  { date: "2026-12-02", sent: 4, held: 2, silenced: 1, intercepted: 3 },
  { date: "2026-12-03", sent: 5, held: 1, silenced: 2, intercepted: 3 },
  { date: "2026-12-04", sent: 6, held: 3, silenced: 0, intercepted: 3 },
  { date: "2026-12-05", sent: 7, held: 0, silenced: 0, intercepted: 0 },
];

describe("pushGradingChart", () => {
  it("maps the day totals to a three-series stacked bar with MM/DD labels", () => {
    const item = pushGradingChart(days);
    expect(item).not.toBeNull();
    expect(item!.type).toBe("chart");
    expect(item!.kind).toBe("bar");
    expect(item!.stacked).toBe(true);
    expect(item!.title).toBe(t("overview-morning.push_chart_title"));
    expect(item!.detail).toBe(t("overview-morning.push_chart_detail"));
    expect(item!.series!.map((s) => s.name)).toEqual([
      t("overview-morning.push_series_sent"),
      t("overview-morning.push_series_held"),
      t("overview-morning.push_series_silenced"),
    ]);
    expect(item!.series![0]!.points.map((p) => p.value)).toEqual(days.map((d) => d.sent));
    expect(item!.series![1]!.points.map((p) => p.value)).toEqual(days.map((d) => d.held));
    expect(item!.series![2]!.points.map((p) => p.value)).toEqual(days.map((d) => d.silenced));
    expect(item!.series![0]!.points[0]!.label).toBe("11/29");
    expect(pushDayLabel("2026-12-05")).toBe("12/05");
  });

  it("returns null for an empty or fully quiet window", () => {
    expect(pushGradingChart([])).toBeNull();
    expect(pushGradingChart(days.map((d) => ({ ...d, sent: 0, held: 0, silenced: 0, intercepted: 0 })))).toBeNull();
  });
});
