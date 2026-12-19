// The cluster distribution charts: the LAZY ExtensionChart chunk (view-sections-lazy) with ChartFrame as the
// Suspense placeholder, exactly like the overview's other chart surfaces. No static import of ExtensionChart,
// no new chart dependency: bar specs are built by digest-model from the cluster's count maps.
import { Suspense } from "react";
import { ChartFrame, LABEL_H, plotHeight } from "../../extensions/ChartFrame";
import { ExtensionChart } from "../../extensions/view-sections-lazy";
import { t } from "../../../i18n";
import type { UIItem } from "../../../lib/extension-ui";
import type { DigestCluster } from "./digest-types";
import { ageChartItem, bucketChartItem, lifecycleChartItem } from "./digest-model";

function ChartSlot({ item }: { item: UIItem }) {
  return (
    <Suspense
      fallback={
        <ChartFrame item={item} compact>
          <div
            className="rounded-control bg-inset shadow-hairline"
            style={{ height: plotHeight(true) + LABEL_H }}
            aria-hidden
          />
        </ChartFrame>
      }
    >
      <ExtensionChart item={item} compact />
    </Suspense>
  );
}

export interface DigestChartLabels {
  buckets: Record<string, string>;
  ages: Record<string, string>;
  lifecycle: Record<string, string>;
  stateTitle: string;
  ageTitle: string;
  lifecycleTitle: string;
}

export function DigestClusterCharts({ cluster, labels }: { cluster: DigestCluster; labels: DigestChartLabels }) {
  const stateItem = bucketChartItem(cluster, labels.stateTitle, labels.buckets);
  const done = cluster.buckets?.done ?? 0;
  const cancelled = cluster.buckets?.cancelled ?? 0;
  stateItem.detail = [
    t("overview-digest.chart_buckets_scope"),
    done + cancelled > 0 ? t("overview-digest.chart_history", { done, cancelled }) : "",
  ].filter(Boolean).join(" ");
  const ageItem = ageChartItem(cluster, labels.ageTitle, labels.ages);
  const lifeItem = lifecycleChartItem(cluster, labels.lifecycleTitle, labels.lifecycle);
  return (
    <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
      <figure className="min-w-0 overflow-hidden rounded-card bg-surface shadow-card">
        <ChartSlot item={stateItem} />
      </figure>
      <figure className="min-w-0 overflow-hidden rounded-card bg-surface shadow-card">
        <ChartSlot item={ageItem} />
      </figure>
      <figure className="min-w-0 overflow-hidden rounded-card bg-surface shadow-card md:col-span-2 xl:col-span-1">
        <ChartSlot item={lifeItem} />
      </figure>
    </div>
  );
}
