// The Persona section's Push Grading chart: reads the hub's daily delivery counts straight from the Hub API (Orca's
// layering ruling: hub metrics stay client-direct), refreshes on the same 10-minute cadence as the token history, and
// draws the stacked spec through the lazy chart engine. Renders nothing until the first answer or when the window is
// empty; a failed read keeps the chart out (the rest of the Persona section is unaffected).
import { useEffect, useState } from "react";
import { fetchPushDailyStats, type PushDayTotals } from "../../../lib/push-stats";
import { OverviewChart } from "./OverviewChart";
import { pushGradingChart } from "./push-grading";

const REFRESH_MS = 10 * 60_000;

export function PushGradingChart() {
  const [days, setDays] = useState<PushDayTotals[] | null>(null);
  useEffect(() => {
    let alive = true;
    const ctrl = new AbortController();
    const read = () => {
      void fetchPushDailyStats(7, ctrl.signal).then(
        (next) => { if (alive) setDays(next); },
        () => { /* the chart stays absent; the next interval retries */ },
      );
    };
    read();
    const every = setInterval(read, REFRESH_MS);
    return () => {
      alive = false;
      ctrl.abort();
      clearInterval(every);
    };
  }, []);
  const item = days ? pushGradingChart(days) : null;
  if (!item) return null;
  return (
    <div className="-mx-4 mt-3">
      <OverviewChart item={item} />
    </div>
  );
}
