import { describe, expect, it } from "vitest";
import {
  annotationText, areaCurves, axisModel, hasAxisContent, isV17Chart, layoutAreas, layoutBars, layoutReferenceLabels,
  lineCurves, usesRightAxis, valueRuns,
} from "./extension-chart-v17";
import { areaBands, barSpans, chartExtent, labelWidth, pointText } from "./extension-ui-presentation";
import type { ChartPoint, ChartSeries, UIItem } from "./extension-ui";

const points = (values: number[], missing: number[] = []): ChartPoint[] => values.map((value, i) => ({ label: String(i), value, ...(missing.includes(i) ? { missing: true } : {}) }));
const series = (values: number[], missing: number[] = [], extra: Partial<ChartSeries> = {}): ChartSeries => ({ points: points(values, missing), ...extra });
const chart = (extra: Partial<UIItem> = {}): UIItem => ({ type: "chart", kind: "line", series: [series([67.8, 68.4])], ...extra });

describe("UI v17 chart selection and axes", () => {
  it("leaves old charts on the legacy renderer and selects every new field", () => {
    expect(isV17Chart(chart())).toBe(false);
    expect(isV17Chart(chart({ series: [series([1], [], { kind: "line" })] }))).toBe(true);
    expect(isV17Chart(chart({ reference_lines: [{ value: 68 }] }))).toBe(true);
    expect(isV17Chart(chart({ series: [series([1, 0], [1])] }))).toBe(true);
    expect(isV17Chart(chart({ kind: undefined, series: [series([1, 0], [1])] }))).toBe(true);
    expect(isV17Chart(chart({ kind: "candlestick", reference_lines: [{ value: 68 }] }))).toBe(false);
    const falseMissing = series([1]);
    falseMissing.points[0].missing = false;
    expect(isV17Chart(chart({ series: [falseMissing] }))).toBe(false);
    expect(isV17Chart(chart({ right_unit: "" }))).toBe(false);
  });

  it("opts into dual axes only for a right-axis series or annotation, not right_unit alone", () => {
    expect(usesRightAxis(chart({ right_unit: "bpm" }))).toBe(false);
    expect(usesRightAxis(chart({ series: [series([60], [], { axis: "right" })] }))).toBe(true);
    expect(usesRightAxis(chart({ reference_lines: [{ value: 60, axis: "right" }] }))).toBe(true);
    expect(usesRightAxis(chart({ reference_bands: [{ from: 55, to: 65, axis: "right" }] }))).toBe(true);
  });

  it("ignores missing values and includes reference lines and both band ends in the range", () => {
    const item = chart({ series: [series([67.8, 1000, 68.4], [1])], reference_lines: [{ value: 67.5 }], reference_bands: [{ from: 66, to: 69 }] });
    const axis = axisModel(item, "left");
    expect(axis.lo).toBeLessThanOrEqual(66);
    expect(axis.hi).toBeGreaterThanOrEqual(69);
    expect(axis.hi).toBeLessThan(1000);
    expect(axis.lo).toBeGreaterThan(0); // a line-only axis still hugs its values
  });

  it("computes independent ranges and units' zero-baseline rules for a bar/line combination", () => {
    const item = chart({
      kind: "bar", unit: "steps", right_unit: "bpm",
      series: [series([6500, 9200], [], { kind: "bar" }), series([60, 63], [], { kind: "line", axis: "right" })],
      reference_bands: [{ from: 55, to: 65, axis: "right" }],
    });
    const left = axisModel(item, "left");
    const right = axisModel(item, "right");
    expect(left.lo).toBe(0);
    expect(left.hi).toBeGreaterThanOrEqual(9200);
    expect(right.lo).toBeGreaterThan(0);
    expect(right.lo).toBeLessThanOrEqual(55);
    expect(right.hi).toBeGreaterThanOrEqual(65);
  });

  it("pins an area-only axis to zero and fits an annotation-only right axis", () => {
    expect(axisModel(chart({ kind: "area", series: [series([67.8, 68.4], [], { kind: "area" })] }), "left").lo).toBe(0);
    const right = axisModel(chart({ reference_bands: [{ from: 55, to: 65, axis: "right" }] }), "right");
    expect(right.lo).toBeGreaterThan(0);
    expect(right.lo).toBeLessThanOrEqual(55);
    expect(right.hi).toBeGreaterThanOrEqual(65);
  });

  it("fits an annotation-only axis as a line even when the other axis has bars", () => {
    const item = chart({ kind: "bar", series: [series([6500, 9200], [], { kind: "bar" })], reference_bands: [{ from: 55, to: 65, axis: "right" }] });
    const right = axisModel(item, "right");
    expect(right.lo).toBeGreaterThan(0);
    expect(right.lo).toBeLessThanOrEqual(55);
    expect(right.hi).toBeGreaterThanOrEqual(65);
  });

  it("knows when the left axis has no real content", () => {
    const item = chart({ series: [series([60, 63], [], { axis: "right" })] });
    expect(hasAxisContent(item, "left")).toBe(false);
    expect(hasAxisContent(item, "right")).toBe(true);
  });

  it("falls back to a finite axis when the whole chart is missing", () => {
    const axis = axisModel(chart({ series: [series([100, 200], [0, 1])] }), "left");
    expect(Number.isFinite(axis.lo)).toBe(true);
    expect(Number.isFinite(axis.hi)).toBe(true);
    expect(axis.ticks.every(Number.isFinite)).toBe(true);
  });
});

describe("missing points in chart arithmetic", () => {
  it("never lets a missing value into chartExtent", () => {
    expect(chartExtent([series([1, 1000, 3], [1])], "line", false)).toEqual([1, 3]);
    expect(chartExtent([series([100, 200], [0, 1])], "line", false)).toEqual([0, 1]);
  });

  it("leaves an empty bar slot and does not add a missing value to a stack", () => {
    const bars = [series([1, 1000], [1]), series([2, 3])];
    const spans = barSpans(bars, true);
    expect(spans[0]).toHaveLength(2);
    expect(spans[1]).toHaveLength(1);
    expect(spans[1][0]).toMatchObject({ series: 1, from: 0, to: 3 });
    expect(chartExtent(bars, "bar", true)).toEqual([1, 3]);
  });

  it("marks a missing area band without adding its value to later stack bounds", () => {
    const bands = areaBands([series([2, 1000], [1]), series([3, 4])], true);
    expect(bands[0][1]).toMatchObject({ from: 0, to: 0, missing: true });
    expect(bands[1][1]).toMatchObject({ from: 0, to: 4 });
    expect(bands[1][1].missing).toBeUndefined();
  });

  it("formats a missing point as a dash even when value or display looks like a zero", () => {
    expect(pointText({ label: "day", value: 0, display: "0 kg", missing: true }, "kg")).toBe("—");
  });
});

describe("continuous paths around gaps", () => {
  it("splits first, middle, isolated and last gaps into continuous valid runs", () => {
    const p = points([100, 2, 3, 100, 5, 100, 100], [0, 3, 5, 6]);
    expect(valueRuns(p)).toEqual([[1, 2], [4]]);
    expect(valueRuns(points([100, 100], [0, 1]))).toEqual([]);
  });

  it("keeps an isolated valid reading as a one-point run", () => {
    expect(valueRuns(points([1, 100, 3, 100, 5], [1, 3]))).toEqual([[0], [2], [4]]);
  });

  it("builds separate finite line and area subpaths without crossing a missing value", () => {
    const s = series([1, 1000, 3, 1000, 5, 6], [1, 3]);
    const xs = [0, 10, 20, 30, 40, 50];
    const lines = lineCurves(s, xs, (v) => v, 6);
    expect(lines.map((run) => run.indexes)).toEqual([[0], [2], [4, 5]]);
    expect(lines[2].line).toContain("C");
    expect(lines.every((run) => !run.line.includes("1000") && !run.line.includes("NaN"))).toBe(true);
    const areas = areaCurves(s, areaBands([s], false)[0], xs, (v) => v, 6);
    expect(areas.map((run) => run.indexes)).toEqual([[0], [2], [4, 5]]);
    expect(areas[0].fill).toBe("");
    expect(areas[2].fill).toContain("Z");
    expect(areas.every((run) => !run.fill.includes("1000") && !run.fill.includes("NaN"))).toBe(true);
  });

  it("omits short or non-finite stacked area bounds as gaps instead of writing NaN", () => {
    const s = series([1, 2, 3]);
    const xs = [0, 10, 20];
    const short = areaCurves(s, [{ from: 0, to: 1 }], xs, (v) => v, 3);
    expect(short.map((run) => run.indexes)).toEqual([[0]]);
    const broken = areaCurves(s, [{ from: 0, to: 1 }, { from: Number.NaN, to: 2 }, { from: 0, to: 3 }], xs, (v) => v, 3);
    expect(broken.map((run) => run.indexes)).toEqual([[0], [2]]);
    expect([...short, ...broken].every((run) => !run.line.includes("NaN") && !run.fill.includes("NaN"))).toBe(true);
  });
});

describe("mixed-kind layouts and annotation labels", () => {
  it("keeps lines out of bar slots and separates stacked bars on different axes", () => {
    const mixed = chart({ kind: "bar", series: [series([1], [], { kind: "bar" }), series([2], [], { kind: "line", axis: "right" })] });
    expect(layoutBars(mixed, mixed.series!)).toHaveLength(1);
    const stacked = chart({ kind: "bar", stacked: true, series: [series([1], [], { kind: "bar" }), series([2], [], { kind: "bar", axis: "right" })] });
    expect(layoutBars(stacked, stacked.series!).map((g) => g.slot)).toEqual([0, 1]);
  });

  it("stacks only areas on the same axis", () => {
    const item = chart({ kind: "area", stacked: true, series: [series([1], [], { kind: "area" }), series([2], [], { kind: "line" }), series([3], [], { kind: "area", axis: "right" })] });
    const groups = layoutAreas(item, item.series!);
    expect(groups).toHaveLength(2);
    expect(groups.map((g) => g.members[0].axis)).toEqual(["left", "right"]);
  });

  it("ellipsizes a long annotation to its measured narrow-screen room", () => {
    const text = "A very long normal-range annotation";
    const fitted = annotationText(text, 45);
    expect(fitted.endsWith("…")).toBe(true);
    expect(labelWidth(fitted, 10.5)).toBeLessThanOrEqual(45);
    expect(annotationText("Goal", 45)).toBe("Goal");
    expect(annotationText("Goal", 0)).toBe("");
  });

  it("separates same-value and adjacent labels on each axis without moving the other axis", () => {
    const placed = layoutReferenceLabels([
      { id: "a", axis: "left" as const, y: 50, text: "A" },
      { id: "b", axis: "left" as const, y: 50, text: "B" },
      { id: "c", axis: "left" as const, y: 56, text: "C" },
      { id: "r", axis: "right" as const, y: 50, text: "R" },
    ], 6, 148);
    const left = placed.filter((l) => l.axis === "left").map((l) => l.placedY);
    expect(left[1] - left[0]).toBeGreaterThanOrEqual(13);
    expect(left[2] - left[1]).toBeGreaterThanOrEqual(13);
    expect(placed.find((l) => l.id === "r")?.placedY).toBe(50);
    expect(placed.every((l) => l.visible)).toBe(true);
  });

  it("safely omits labels that cannot fit in a compact plot", () => {
    const placed = layoutReferenceLabels(Array.from({ length: 6 }, (_, i) => ({ id: String(i), axis: "left" as const, y: 30, text: String(i) })), 6, 60);
    const visible = placed.filter((l) => l.visible);
    expect(visible).toHaveLength(4);
    expect(placed.filter((l) => !l.visible)).toHaveLength(2);
    expect(visible.every((l) => l.placedY >= 18 && l.placedY <= 58)).toBe(true);
    expect(visible.slice(1).every((l, i) => l.placedY - visible[i].placedY >= 13)).toBe(true);
  });
});
