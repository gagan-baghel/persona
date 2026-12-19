import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { t } from "../../../i18n";
import type { UIItem } from "../../../lib/extension-ui";
import { DigestClusterCharts, type DigestChartLabels } from "./DigestCharts";

vi.mock("../../extensions/view-sections-lazy", () => ({
  ExtensionChart: ({ item }: { item: UIItem }) => (
    <div data-chart-title={item.title} data-chart-detail={item.detail}>
      {(item.series?.[0]?.points ?? []).map((point) => `${point.label}:${point.value}`).join(",")}
    </div>
  ),
}));

describe("DigestClusterCharts history scope", () => {
  it("keeps 121 done / 7 cancelled out of active bars but visible as history", () => {
    const labels: DigestChartLabels = {
      stateTitle: t("overview-digest.chart_buckets"),
      ageTitle: t("overview-digest.chart_ages"),
      lifecycleTitle: t("overview-digest.chart_lifecycle"),
      buckets: { needs_you: "Needs you", in_progress: "In progress", done: "Done", cancelled: "Cancelled" },
      ages: { d1_7: "1-7d" },
      lifecycle: { active: "Active" },
    };
    const markup = renderToStaticMarkup(<DigestClusterCharts labels={labels} cluster={{
      key: "project", total: 131, open: 3,
      buckets: { needs_you: 2, in_progress: 1, done: 121, cancelled: 7 },
      age_buckets: { d1_7: 131 }, lifecycle: { active: 3 },
    }} />);
    expect(markup).toContain("Needs you:2,In progress:1");
    expect(markup).not.toContain("Done:121");
    expect(markup).not.toContain("Cancelled:7");
    expect(markup).toContain(t("overview-digest.chart_buckets_scope"));
    expect(markup).toContain(t("overview-digest.chart_history", { done: 121, cancelled: 7 }));
    expect(markup).toContain(t("overview-digest.chart_ages"));
    expect(markup).toContain(t("overview-digest.chart_lifecycle"));
  });
});
