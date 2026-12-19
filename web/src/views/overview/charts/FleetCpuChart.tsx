// The Computers section's interactive fleet CPU line: one series per online computer from the shared 24 h reads
// (useFleetCpu in MorningSystem's Computers), drawn through the lazy chart engine. The per-machine rows below keep
// their live CPU/memory/disk numbers and the small DayLine sparkline; this chart adds the cross-machine comparison
// with hover / keyboard read-outs and an ARIA table.
import type { Machine } from "../../../lib/types";
import { OverviewChart } from "./OverviewChart";
import { fleetCpuChart } from "./fleet-cpu";
import type { FleetCpuPoint } from "./use-fleet-cpu";

export function FleetCpuChart({ machines, cpuByMachine }: { machines: Machine[]; cpuByMachine: Record<string, FleetCpuPoint[]> }) {
  const item = fleetCpuChart(machines, cpuByMachine);
  if (!item) return null;
  return (
    <div className="-mx-4 mb-2 mt-1">
      <OverviewChart item={item} />
    </div>
  );
}
