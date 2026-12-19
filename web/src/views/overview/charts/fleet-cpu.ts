// Pure mapping for the Computers section's fleet CPU line (PR-D1): each online machine's 24 h samples are resampled
// onto the same fixed number of index slots (the proportional axis the old inline DayLine used), averaged per slot and
// clamped to 0–100, then turned into one line series per machine with shared HH:MM labels and the engine's named hues.
// This is presentation alignment only; no status grouping or scoring.
import { formatDate, t } from "../../../i18n";
import type { UIItem } from "../../../lib/extension-ui";
import { machineWithHub } from "../../../lib/mesh";
import type { Machine } from "../../../lib/types";
import type { FleetCpuPoint } from "./use-fleet-cpu";

/** One slot per 30 minutes across a 24 h window. */
export const FLEET_CPU_BUCKETS = 48;

/** Named hues (extension-ui's Color tokens) assigned in order so more than four machines stay distinguishable. */
const FLEET_CPU_COLORS = ["blue", "teal", "green", "amber", "orange", "red", "indigo", "purple", "pink", "gray"] as const;

const clampCpu = (v: number): number => Math.min(100, Math.max(0, v));

export interface ResampledCpu {
  /** One CPU percent per slot, 0–100 rounded. */
  values: number[];
  /** The slot's mean sample time in epoch ms (0 when a slot had no timestamp). */
  labelMs: number[];
}

/**
 * Resample one machine's samples to exactly `buckets` proportional index slots: each slot is the mean of the samples
 * in its index range (a short series repeats samples across slots, as the old polyline spread the whole series).
 */
export function resampleFleetCpu(points: readonly FleetCpuPoint[], buckets: number = FLEET_CPU_BUCKETS): ResampledCpu {
  const valid = points.filter((p) => Number.isFinite(p.cpu));
  const values: number[] = [];
  const labelMs: number[] = [];
  if (valid.length === 0) return { values, labelMs };
  for (let i = 0; i < buckets; i++) {
    const a = Math.floor((i * valid.length) / buckets);
    const b = Math.max(a + 1, Math.floor(((i + 1) * valid.length) / buckets));
    let cpuSum = 0;
    let tSum = 0;
    let k = 0;
    for (let j = a; j < b && j < valid.length; j++) {
      cpuSum += clampCpu(valid[j]!.cpu);
      tSum += valid[j]!.t;
      k++;
    }
    values.push(k ? Math.round(cpuSum / k) : 0);
    labelMs.push(k ? Math.round((tSum / k) * 1000) : 0);
  }
  return { values, labelMs };
}

/** The fleet multi-machine line spec, or null when no online machine has at least two CPU samples yet. */
export function fleetCpuChart(machines: Machine[], cpuByMachine: Record<string, readonly FleetCpuPoint[]>): UIItem | null {
  const aligned = machines
    .filter((m) => m.online && (cpuByMachine[m.id]?.length ?? 0) >= 2)
    .map((m) => ({ machine: m, ...resampleFleetCpu(cpuByMachine[m.id] ?? []) }))
    .filter((a) => a.values.length === FLEET_CPU_BUCKETS);
  if (aligned.length === 0) return null;
  // every series shares the first machine's slot labels (ExtensionChart takes labels from series[0])
  const labels = aligned[0]!.labelMs.map((ms) =>
    ms ? formatDate(new Date(ms), { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }) : "",
  );
  return {
    type: "chart",
    kind: "line",
    unit: "%",
    title: t("overview-morning.cpu_day"),
    series: aligned.map((a, i) => ({
      name: machineWithHub(a.machine.id, machines),
      color: FLEET_CPU_COLORS[i % FLEET_CPU_COLORS.length],
      points: a.values.map((value, j) => ({ label: labels[j] ?? "", value })),
    })),
  };
}
