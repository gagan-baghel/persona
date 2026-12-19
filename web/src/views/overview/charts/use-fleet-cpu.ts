// The Computers section's per-machine 24 h CPU reads (PR-D1): one GET /api/v1/machines/{id}/metrics?range=24h per
// online computer, immediately and every five minutes while Overview is open — the same read the old inline DayLine
// used, now keeping each sample's timestamp so the fleet line chart can align machines on one shared label axis.
import { useEffect, useState } from "react";
import { api, enc } from "../../../lib/api";
import type { DetailMetrics } from "../../../lib/machine-detail";

export interface FleetCpuPoint {
  /** Unix seconds of the step. */
  t: number;
  /** Average CPU percent of the step (0–100). */
  cpu: number;
}

/** Each online computer's valid (non-gap, measured) CPU samples, keyed by machine id. */
export function useFleetCpu(ids: string[]): Record<string, FleetCpuPoint[]> {
  const [byId, setById] = useState<Record<string, FleetCpuPoint[]>>({});
  const key = ids.join(",");
  useEffect(() => {
    if (!key) return;
    const ctrl = new AbortController();
    const read = () => {
      for (const id of key.split(",")) {
        void api<{ metrics: DetailMetrics }>(`/machines/${enc(id)}/metrics?range=24h`, { signal: ctrl.signal }).then(
          (r) =>
            setById((d) => ({
              ...d,
              [id]: (r.metrics.points ?? [])
                .filter((p) => !p.gap && p.cpu !== undefined)
                .map((p) => ({ t: p.t, cpu: p.cpu as number })),
            })),
          () => { /* the line stays empty; the numbers beside the rows come from /metrics */ },
        );
      }
    };
    read();
    const every = setInterval(read, 5 * 60_000);
    return () => {
      ctrl.abort();
      clearInterval(every);
    };
  }, [key]);
  return byId;
}
