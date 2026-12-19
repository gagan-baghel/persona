// The Tokens section's seven-day stacked chart, wired to the lazy ExtensionChart engine through OverviewChart.
import { OverviewChart } from "./OverviewChart";
import { tokenWeekChart, type TokenWeekBucket } from "./token-week";

export function TokenWeekChart({ buckets }: { buckets: readonly TokenWeekBucket[] }) {
  // The frame's own px-4 padding is cancelled by -mx-4 so the plot and legend line up with the section's Rule title
  // and the rows above/below it (the engine frame is built for padded cards; the Overview sections are bare).
  return (
    <div className="-mx-4">
      <OverviewChart item={tokenWeekChart(buckets)} />
    </div>
  );
}
