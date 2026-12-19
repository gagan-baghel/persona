import { describe, expect, it } from "vitest";
import type { Machine } from "../../../lib/types";
import { FLEET_CPU_BUCKETS, fleetCpuChart, resampleFleetCpu } from "./fleet-cpu";
import type { FleetCpuPoint } from "./use-fleet-cpu";

const points = (n: number, startCpu = 10): FleetCpuPoint[] =>
  Array.from({ length: n }, (_, i) => ({ t: 1_764_000_000 - i * 240, cpu: startCpu + (i % 40) }));

const machines: Machine[] = [
  { id: "mac-a", name: "Mac A", online: true } as Machine,
  { id: "mac-b", name: "Mac B", online: true } as Machine,
  { id: "mac-off", name: "Old Mac", online: false } as Machine,
];

describe("resampleFleetCpu", () => {
  it("returns exactly the bucket count with averaged, clamped values", () => {
    const out = resampleFleetCpu(points(360));
    expect(out.values).toHaveLength(FLEET_CPU_BUCKETS);
    expect(out.labelMs).toHaveLength(FLEET_CPU_BUCKETS);
    expect(out.values.every((v) => v >= 0 && v <= 100)).toBe(true);
    // the first slot averages the first ~8 samples (cpu 10..17 -> rounded 14)
    expect(out.values[0]).toBeGreaterThanOrEqual(10);
    expect(out.values[0]).toBeLessThanOrEqual(17);
  });

  it("clamps out-of-range readings and handles empty input", () => {
    const out = resampleFleetCpu([{ t: 1, cpu: 150 }, { t: 2, cpu: -20 }], 4);
    expect(out.values).toHaveLength(4);
    expect(out.values.every((v) => v >= 0 && v <= 100)).toBe(true);
    expect(resampleFleetCpu([])).toEqual({ values: [], labelMs: [] });
  });
});

describe("fleetCpuChart", () => {
  it("builds one line series per online machine with data, shared labels and percent unit", () => {
    const item = fleetCpuChart(machines, {
      "mac-a": points(360, 20),
      "mac-b": points(360, 40),
      "mac-off": points(10),
    });
    expect(item).not.toBeNull();
    expect(item!.type).toBe("chart");
    expect(item!.kind).toBe("line");
    expect(item!.unit).toBe("%");
    expect(item!.series).toHaveLength(2); // the offline machine is excluded
    for (const series of item!.series ?? []) {
      expect(series.points).toHaveLength(FLEET_CPU_BUCKETS);
      expect(series.color).toBeTruthy();
    }
    expect(item!.series![0]!.name).toContain("Mac A");
    // all series share the first series' labels
    const labels = item!.series![0]!.points.map((p) => p.label);
    for (const series of item!.series ?? []) {
      expect(series.points.map((p) => p.label)).toEqual(labels);
    }
  });

  it("returns null before any machine has two samples", () => {
    expect(fleetCpuChart(machines, { "mac-a": [{ t: 1, cpu: 10 }] })).toBeNull();
    expect(fleetCpuChart(machines, {})).toBeNull();
    expect(fleetCpuChart([], {})).toBeNull();
  });
});
