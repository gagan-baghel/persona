// Pure helpers shared by extension views, loaded with them. The tones the first screen reads are in extension-tone.ts.
import { t } from "../i18n";
import { colorOf, hue } from "./extension-ui-colors";
import { isHttps } from "./extension-ui-read";
import { TONES, toneOf } from "./extension-tone";
import type { UITone } from "./extension-ui-slots";
import type { ChartPoint, ChartSeries, UIItem } from "./extension-ui";

export { isHttps, TONES, toneOf };

/** A ratio as a percentage the bar can draw: 0…100, whatever the extension sent. */
export function percent(ratio?: number): number {
  if (typeof ratio !== "number" || !Number.isFinite(ratio)) return 0;
  return Math.round(Math.min(1, Math.max(0, ratio)) * 1000) / 10;
}

/** A number field typed into that does not read as a number. */
export function numberProblem(text: string): string {
  const s = text.trim();
  return s && !Number.isFinite(Number(s)) ? t("lib-extension-ui.not_a_number") : "";
}

/** How a section lays out: metrics side by side, buttons in one row, everything else on its own line. */
export type UIBlock = { kind: "metrics"; items: UIItem[] } | { kind: "buttons"; items: UIItem[] } | { kind: "item"; item: UIItem };

export function blocks(items: UIItem[]): UIBlock[] {
  const out: UIBlock[] = [];
  for (const it of items) {
    const last = out[out.length - 1];
    if (it.type === "metric" || it.type === "button") {
      const kind = it.type === "metric" ? "metrics" : "buttons";
      if (last && last.kind === kind) last.items.push(it);
      else out.push({ kind, items: [it] });
    } else out.push({ kind: "item", item: it });
  }
  return out;
}

/** Only https pictures load (no credentials go with them). */
export const imageURL = (url?: string): string | undefined => (url && isHttps(url) ? url : undefined);

/** The one or two letters a picture falls back on: the extension's, else the first letter of the title. */
export function initials(text?: string, title?: string): string {
  const t = (text ?? "").trim();
  if (t) return Array.from(t).slice(0, 2).join("");
  const first = Array.from((title ?? "").trim())[0];
  return first ? first.toUpperCase() : "";
}

/** A table's cells, as many as it has columns (missing ones blank, extra ones dropped), at most 100 rows. */
export function tableRows(item: UIItem): string[][] {
  const n = item.columns?.length ?? 0;
  return (item.rows ?? []).slice(0, 100).map((r) => Array.from({ length: n }, (_, i) => (typeof r[i] === "string" ? r[i] : r[i] == null ? "" : String(r[i]))));
}

// ── charts ──────────────────────────────────────────────

/** Each label's stacked bounds of an area chart (each series on the ones before it); not stacked, from zero. */
export interface AreaBand {
  from: number;
  to: number;
  /** UI v17: no reading here; neither the band nor its value contributes to a stack or a path. */
  missing?: boolean;
}

export function areaBands(series: readonly ChartSeries[], stacked: boolean): AreaBand[][] {
  const n = series[0]?.points.length ?? 0;
  const acc = new Array<number>(n).fill(0);
  return series.map((s) =>
    Array.from({ length: n }, (_, i) => {
      const p = s.points[i];
      if (!p || p.missing || !Number.isFinite(p.value)) return { from: stacked ? acc[i] : 0, to: stacked ? acc[i] : 0, missing: true };
      const v = p.value;
      if (!stacked) return { from: 0, to: v };
      const from = acc[i];
      acc[i] += v;
      return { from, to: acc[i] };
    }),
  );
}

/** A number written short: 950, 1.2K, 3.4M, 2B; small ones with at most two decimals. */
export function compactNumber(v: number): string {
  if (!Number.isFinite(v)) return "—";
  const a = Math.abs(v);
  const sign = v < 0 ? "-" : "";
  const short = (x: number) => {
    const d = x >= 100 ? 0 : x >= 10 ? 1 : 2;
    return String(Number(x.toFixed(d)));
  };
  // a value that rounds up into the next unit is written in it (999,950 → 1M, not 1000K)
  for (const [n, u] of [[1e12, "T"], [1e9, "B"], [1e6, "M"], [1e3, "K"]] as const) {
    if (a >= n * 0.9995) return sign + short(a / n) + u;
  }
  return sign + short(a);
}

/** A point's value as the chart writes it: a gap is a dash, else the extension's display or a short number with the unit. */
export const pointText = (p: ChartPoint, unit?: string) => p.missing ? "—" : p.display || `${compactNumber(p.value)}${unit ? ` ${unit}` : ""}`;

/** A linear scale from a domain to a range, clamped to the range so extreme fallback values stay finite in SVG. */
export const linear = (d0: number, d1: number, r0: number, r1: number) => (v: number) => {
  const t = d1 === d0 ? 0.5 : (v - d0) / (d1 - d0);
  return Number.isFinite(t) ? r0 + Math.min(1, Math.max(0, t)) * (r1 - r0) : (r0 + r1) / 2;
};

/**
 * Round ticks around the values, zero always in (bars grow from it): the axis's bottom, top and its ticks. `zero`
 * false (UI version 6: a candlestick's prices): only around the values.
 */
export function niceTicks(min: number, max: number, count = 4, zero = true): { lo: number; hi: number; ticks: number[] } {
  let lo = zero ? Math.min(0, min) : min;
  let hi = zero ? Math.max(0, max) : max;
  if (!Number.isFinite(lo) || !Number.isFinite(hi)) return { lo: 0, hi: 1, ticks: [0, 1] };
  if (hi === lo) hi = lo + 1;
  const raw = (hi - lo) / Math.max(1, count);
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = ([1, 2, 2.5, 5, 10].find((m) => m * mag >= raw - 1e-12) ?? 10) * mag;
  lo = Math.floor(lo / step + 1e-9) * step;
  hi = Math.ceil(hi / step - 1e-9) * step;
  // fall back when the step overflows/underflows, rounding overflows, or step falls below the ulp at lo/hi
  if (!(step > 0 && Number.isFinite(lo) && Number.isFinite(hi + step / 2) && lo + step > lo && hi + step > hi)) return { lo: 0, hi: 1, ticks: [0, 1] };
  const ticks: number[] = [];
  for (let v = lo; v <= hi + step / 2; v += step) ticks.push(Number(v.toPrecision(12)));
  return { lo, hi, ticks };
}

/**
 * The value axis of a chart of `kind`. Bars and areas grow from zero, so zero is always in (niceTicks). A line only
 * compares its points with each other: when they all sit on one side of zero and further from it than they spread (a
 * weight between 67 and 69 kg, a resting heart rate between 56 and 62), zero would squash them into a flat line at the
 * top, so the axis hugs them instead, with a little room above and below (never past zero). A line near zero or crossing
 * it keeps zero in.
 */
export function valueAxis(min: number, max: number, kind: string, count = 4): { lo: number; hi: number; ticks: number[] } {
  if (kind !== "line" || !Number.isFinite(min) || !Number.isFinite(max) || (min <= 0 && max >= 0)) return niceTicks(min, max, count);
  const span = max - min;
  const gap = min > 0 ? min : -max;
  if (gap <= span) return niceTicks(min, max, count);
  // a flat line: a few percent of its value above and below, so it sits in the middle
  const pad = span > 0 ? span * 0.15 : Math.abs(max) * 0.05;
  const lo = min > 0 ? Math.max(0, min - pad) : min - pad;
  const hi = max < 0 ? Math.min(0, max + pad) : max + pad;
  if (!Number.isFinite(lo) || !Number.isFinite(hi)) return { lo: 0, hi: 1, ticks: [0, 1] };
  // Rounding the ends out to a coarse step can carry them back to zero (1.1–2.1 in steps of 1 is 0–3): take finer
  // steps until the axis stays on the values' side of zero.
  const away = (a: { lo: number; hi: number }) => (min > 0 ? a.lo > 0 : a.hi < 0);
  for (let c = count; c <= count + 8; c++) {
    const a = niceTicks(lo, hi, c, false);
    if (away(a)) return a;
  }
  // no round step keeps it there (values a hair from zero next to a wide spread): the padded ends as they are
  return { lo, hi, ticks: niceTicks(lo, hi, count, false).ticks.filter((v) => v >= lo && v <= hi) };
}

/** Each label's span of the bar (or point) at a label; stacked: positives on positives, negatives under negatives. */
export interface BarSpan {
  series: number;
  from: number;
  to: number;
  /** The outermost of its stack (or any grouped bar): its free end is rounded. */
  end: boolean;
}

export function barSpans(series: ChartSeries[], stacked: boolean): BarSpan[][] {
  const n = series[0]?.points.length ?? 0;
  const out: BarSpan[][] = [];
  for (let i = 0; i < n; i++) {
    const col: BarSpan[] = [];
    let up = 0;
    let down = 0;
    series.forEach((s, k) => {
      const p = s.points[i];
      if (!p || p.missing || !Number.isFinite(p.value)) return;
      const v = p.value;
      if (!stacked) col.push({ series: k, from: 0, to: v, end: true });
      else if (v >= 0) col.push({ series: k, from: up, to: (up += v), end: false });
      else col.push({ series: k, from: down, to: (down += v), end: false });
    });
    if (stacked) {
      // the last non-empty span on each side carries the rounded end
      const top = col.filter((b) => b.to > b.from).pop();
      const bottom = col.filter((b) => b.to < b.from).pop();
      if (top) top.end = true;
      if (bottom) bottom.end = true;
    }
    out.push(col);
  }
  return out;
}

/** The lowest and highest a chart reaches (stacked: the sums). */
export function chartExtent(series: ChartSeries[], kind: string, stacked: boolean): [number, number] {
  const vals =
    kind === "bar" && stacked
      ? barSpans(series, true).flatMap((c) => c.map((b) => b.to))
      : kind === "area" && stacked
        ? areaBands(series, true).flatMap((s) => s.filter((b) => !b.missing).map((b) => b.to))
        : series.flatMap((s) => s.points.filter((p) => !p.missing).map((p) => p.value));
  const finite = vals.filter(Number.isFinite);
  return finite.length ? [Math.min(...finite), Math.max(...finite)] : [0, 1];
}

/** About how wide a label is drawn, in px: CJK one em, the rest about 0.6 em. */
export function labelWidth(text: string, px: number): number {
  let w = 0;
  for (const ch of text) w += /[\u2e80-\u9fff\uac00-\ud7af\uff00-\uffef]/.test(ch) ? px : px * 0.6;
  return w;
}

/**
 * The labels to write under a chart so none overlap: every k-th (the smallest k that fits), the last one too when it
 * fits (else it takes the place of the one before). `xs` are their centers; the first and last are drawn flush with the
 * edges of [0, width].
 */
export function thinLabels(labels: string[], xs: number[], width: number, px = 10.5, gap = 8): number[] {
  const n = labels.length;
  if (!n) return [];
  const span = (i: number): [number, number] => {
    const w = labelWidth(labels[i], px);
    const a = Math.min(Math.max(0, xs[i] - w / 2), Math.max(0, width - w));
    return [a, a + w];
  };
  const fits = (list: number[]) => list.every((i, j) => j === 0 || span(list[j - 1])[1] + gap <= span(i)[0]);
  for (let k = 1; k <= n; k++) {
    const list: number[] = [];
    for (let i = 0; i < n; i += k) list.push(i);
    if (!fits(list)) continue;
    if (list[list.length - 1] !== n - 1) {
      const withLast = [...list, n - 1];
      if (fits(withLast)) return withLast;
      const swapped = [...list.slice(0, -1), n - 1];
      if (fits(swapped)) return swapped;
    }
    return list;
  }
  return [n - 1];
}

/** A compact chart writes only the first and the last label, when both fit; else the last. */
export function edgeLabels(labels: string[], width: number, px = 10.5, gap = 8): number[] {
  const n = labels.length;
  if (n <= 1) return n ? [0] : [];
  return labelWidth(labels[0], px) + labelWidth(labels[n - 1], px) + gap <= width ? [0, n - 1] : [n - 1];
}

const TONE_COLOR: Record<UITone, string> = { neutral: "var(--ink-3)", positive: "var(--green)", caution: "var(--orange)", danger: "var(--red)" };

/** A chart annotation or series tone drawn with the same existing role colors. */
export const chartToneColor = (tone?: string): string => TONE_COLOR[toneOf(tone)];

/**
 * The colors of a chart's series: a tone is its role color (an unknown one neutral); the rest take the web's series
 * colors in order (the first the main one), counted among the series without a tone.
 */
export function seriesColors(series: ChartSeries[]): string[] {
  let slot = 0;
  // UI version 6: a named color is the web's token of it (an unknown one takes the next of the palette)
  return series.map((s) => (colorOf(s.color) ? hue(s.color) : s.tone ? TONE_COLOR[toneOf(s.tone)] : `var(--series-${(slot++ % 4) + 1})`));
}

/**
 * The colors of a donut's or a pie's slices: the series' named color for the first, then the palette (the series colors
 * and then the named hues, so eight slices never repeat).
 */
export function sliceColors(n: number): string[] {
  const more = ["teal", "amber", "indigo", "orange"];
  return Array.from({ length: n }, (_, i) => (i < 4 ? `var(--series-${i + 1})` : `var(--hue-${more[(i - 4) % more.length]})`));
}

/** One segment of a single category's horizontal share bar: its series index, value and share of the total (0…1). */
export interface SharePart {
  series: number;
  value: number;
  ratio: number;
}

/**
 * Whether a stacked bar chart is one category's shares — every series holds exactly one point, all values finite and
 * non-negative and the total positive. A persona-card stacked_bar is always this shape (a single day's parts), so it
 * reads as a horizontal segmented bar rather than a lone column; a chart with two or more categories stays columns for
 * the comparison. The same rule on every app (docs/extensions/extensions.md "New items" chart; issue #5386).
 */
export function stackedShare(item: Pick<UIItem, "kind" | "stacked" | "series">): SharePart[] | null {
  const series = item.series ?? [];
  if (item.kind !== "bar" || !item.stacked || series.length === 0) return null;
  if (series.some((s) => s.points.length !== 1)) return null;
  const values = series.map((s) => s.points[0].value);
  if (values.some((v) => !Number.isFinite(v) || v < 0)) return null;
  const total = values.reduce((a, b) => a + b, 0);
  if (total <= 0) return null;
  const scale = Number.isFinite(total) ? 1 : Math.max(...values);
  const scaledTotal = values.reduce((a, b) => a + b / scale, 0);
  return values.map((value, i) => ({ series: i, value, ratio: value / scale / scaledTotal }));
}
