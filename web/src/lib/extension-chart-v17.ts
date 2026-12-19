// Pure UI v17 chart geometry: per-series kinds and axes, annotation-aware ranges, and continuous runs between gaps.
// The component owns pointer state; this file keeps ranges and path construction testable without a DOM.
import type { ChartPoint, ChartSeries, UIItem } from "./extension-ui";
import { areaBands, barSpans, chartExtent, labelWidth, valueAxis, type BarSpan } from "./extension-ui-presentation";
import { curvePath } from "./extension-chart-shape";

export type ChartAxis = "left" | "right";
export type ChartSeriesKind = "bar" | "line" | "area";

export interface DrawSeries {
  source: ChartSeries;
  index: number;
  kind: ChartSeriesKind;
  axis: ChartAxis;
}

export const kindOf = (series: ChartSeries, fallback: string): ChartSeriesKind =>
  series.kind === "bar" || series.kind === "line" || series.kind === "area"
    ? series.kind
    : fallback === "line" || fallback === "area"
      ? fallback
      : "bar";

export const axisOf = (series: ChartSeries): ChartAxis => (series.axis === "right" ? "right" : "left");

/** Whether a series or annotation actually uses this axis. */
export function hasAxisContent(item: UIItem, side: ChartAxis): boolean {
  return (item.series ?? []).some((s) => axisOf(s) === side) ||
    [...(item.reference_lines ?? []), ...(item.reference_bands ?? [])].some((a) => (a.axis ?? "left") === side);
}

/** Only an actual right-axis series or annotation opts in to the dual-axis layout. */
export function usesRightAxis(item: UIItem): boolean {
  return hasAxisContent(item, "right");
}

/** Whether the old XY renderer cannot draw this item without losing a v17 field. */
export function isV17Chart(item: UIItem): boolean {
  const kind = item.kind ?? "bar";
  if (kind !== "bar" && kind !== "line" && kind !== "area") return false;
  return !!item.right_unit || !!item.reference_lines?.length || !!item.reference_bands?.length ||
    (item.series ?? []).some((s) => !!s.kind || !!s.axis || s.points.some((p) => p.missing === true));
}

export function drawSeries(item: UIItem): DrawSeries[] {
  const fallback = item.kind ?? "bar";
  return (item.series ?? []).map((source, index) => ({ source, index, kind: kindOf(source, fallback), axis: axisOf(source) }));
}

const hasValue = (series: ChartSeries[]) => series.some((s) => s.points.some((p) => !p.missing && Number.isFinite(p.value)));

/**
 * One axis's independent range. Missing values never contribute; reference lines and both ends of bands do. Any bar
 * or area on the axis pins its baseline to zero, while a line-only axis keeps the existing close-fitting valueAxis rule.
 */
export function axisModel(item: UIItem, side: ChartAxis, count = 4): ReturnType<typeof valueAxis> {
  const members = drawSeries(item).filter((s) => s.axis === side);
  const extents: number[] = [];
  for (const kind of ["bar", "area", "line"] as const) {
    const group = members.filter((s) => s.kind === kind).map((s) => s.source);
    if (!group.length || !hasValue(group)) continue;
    extents.push(...chartExtent(group, kind, !!item.stacked && kind !== "line"));
  }
  for (const line of item.reference_lines ?? []) {
    if ((line.axis ?? "left") === side && Number.isFinite(line.value)) extents.push(line.value);
  }
  for (const band of item.reference_bands ?? []) {
    if ((band.axis ?? "left") !== side) continue;
    if (Number.isFinite(band.from)) extents.push(band.from);
    if (Number.isFinite(band.to)) extents.push(band.to);
  }
  const min = extents.length ? Math.min(...extents) : 0;
  const max = extents.length ? Math.max(...extents) : 1;
  const baseline = members.some((s) => s.kind === "bar") ? "bar" : members.some((s) => s.kind === "area") ? "area" : "line";
  return valueAxis(min, max, baseline, count);
}

/** Consecutive indexes with real readings. An absent, non-finite or missing point ends the current run. */
export function valueRuns(points: readonly ChartPoint[], n = points.length): number[][] {
  const runs: number[][] = [];
  let run: number[] = [];
  for (let i = 0; i < n; i++) {
    const p = points[i];
    if (p && !p.missing && Number.isFinite(p.value)) run.push(i);
    else {
      if (run.length) runs.push(run);
      run = [];
    }
  }
  if (run.length) runs.push(run);
  return runs;
}

export interface CurveSegment {
  indexes: number[];
  line: string;
  fill: string;
}

const through = (indexes: number[], values: readonly number[], xs: readonly number[], y: (v: number) => number, start: "M" | "L" = "M", back = false) => {
  const px = indexes.map((i) => xs[i]);
  const py = indexes.map((i) => y(values[i]));
  return back ? curvePath(px.reverse(), py.reverse(), start) : curvePath(px, py, start);
};

/** Line subpaths, one per continuous run; a one-point run is drawn as a dot by the component. */
export function lineCurves(series: ChartSeries, xs: readonly number[], y: (v: number) => number, n: number): CurveSegment[] {
  const values = series.points.map((p) => p.value);
  return valueRuns(series.points, n).map((indexes) => ({ indexes, line: through(indexes, values, xs, y), fill: "" }));
}

/** Area subpaths with the same gaps as lines; stacked bounds come from areaBands and never bridge a missing reading. */
export function areaCurves(
  series: ChartSeries,
  bands: readonly { from: number; to: number; missing?: boolean }[],
  xs: readonly number[],
  y: (v: number) => number,
  n: number,
): CurveSegment[] {
  const top = bands.map((b) => b.to);
  const bottom = bands.map((b) => b.from);
  const runs = valueRuns(series.points, n).flatMap((indexes) => {
    const out: number[][] = [];
    let run: number[] = [];
    for (const i of indexes) {
      const b = bands[i];
      if (b && !b.missing && Number.isFinite(b.from) && Number.isFinite(b.to) && Number.isFinite(xs[i])) run.push(i);
      else {
        if (run.length) out.push(run);
        run = [];
      }
    }
    if (run.length) out.push(run);
    return out;
  });
  return runs.map((indexes) => {
    const line = through(indexes, top, xs, y);
    return { indexes, line, fill: indexes.length > 1 ? `${line}${through(indexes, bottom, xs, y, "L", true)}Z` : "" };
  });
}

export interface BarGroup {
  members: DrawSeries[];
  spans: BarSpan[][];
  slot: number;
}

/** Unstacked bars each get a slot; stacked bars share one slot per axis so different units never share a stack. */
export function layoutBars(item: UIItem, series: ChartSeries[]): BarGroup[] {
  const members = drawSeries({ ...item, series }).filter((s) => s.kind === "bar");
  const groups = item.stacked
    ? (["left", "right"] as const).flatMap((axis) => {
        const selected = members.filter((s) => s.axis === axis);
        return selected.length ? [selected] : [];
      })
    : members.map((member) => [member]);
  return groups.map((group, slot) => ({ members: group, spans: barSpans(group.map((s) => s.source), !!item.stacked), slot }));
}

export interface AreaGroup {
  members: DrawSeries[];
  bands: ReturnType<typeof areaBands>;
}

/** Areas stack only with areas on the same axis; bars and lines never enter their accumulator. */
export function layoutAreas(item: UIItem, series: ChartSeries[]): AreaGroup[] {
  const members = drawSeries({ ...item, series }).filter((s) => s.kind === "area");
  const groups = item.stacked
    ? (["left", "right"] as const).flatMap((axis) => {
        const selected = members.filter((s) => s.axis === axis);
        return selected.length ? [selected] : [];
      })
    : members.map((member) => [member]);
  return groups.map((group) => ({ members: group, bands: areaBands(group.map((s) => s.source), !!item.stacked) }));
}

/** Fit an annotation inside the plot. SVG text does not ellipsis itself, so shorten by measured code points. */
export function annotationText(text: string, maxWidth: number, px = 10.5): string {
  if (!text || maxWidth <= 0) return "";
  if (labelWidth(text, px) <= maxWidth) return text;
  const chars = Array.from(text);
  let out = "";
  for (const char of chars) {
    if (labelWidth(out + char + "…", px) > maxWidth) break;
    out += char;
  }
  return out ? out + "…" : "…";
}

/**
 * Collision-free annotation baselines, independently on each side of the plot. Labels are moved no more than needed;
 * when the plot cannot hold them all, later labels in vertical order are safely omitted instead of overlapping.
 */
export function layoutReferenceLabels<T extends { axis: ChartAxis; y: number; text: string }>(
  labels: readonly T[], top: number, bottom: number, gap = 13,
): (T & { placedY: number; visible: boolean })[] {
  const out = labels.map((label) => ({ ...label, placedY: label.y, visible: false }));
  const minY = top + 12;
  const maxY = bottom - 2;
  const capacity = Math.max(0, Math.floor((maxY - minY) / gap) + 1);
  for (const axis of ["left", "right"] as const) {
    const group = labels.map((label, index) => ({ label, index }))
      .filter(({ label }) => label.axis === axis && !!label.text && Number.isFinite(label.y))
      .sort((a, b) => a.label.y - b.label.y || a.index - b.index)
      .slice(0, capacity);
    if (!group.length) continue;
    const placed: number[] = [];
    let previous = minY - gap;
    for (const { label } of group) {
      const y = Math.max(minY, Math.min(maxY, label.y), previous + gap);
      placed.push(y);
      previous = y;
    }
    if (placed[placed.length - 1] > maxY) {
      placed[placed.length - 1] = maxY;
      for (let i = placed.length - 2; i >= 0; i--) placed[i] = Math.min(placed[i], placed[i + 1] - gap);
    }
    group.forEach(({ label, index }, i) => {
      out[index] = { ...label, placedY: placed[i], visible: true };
    });
  }
  return out;
}
