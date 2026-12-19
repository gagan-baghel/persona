// UI v17 XY charts: reference bands and lines, per-series bar/line/area kinds, independent value axes and real gaps.
// Legacy charts stay in ExtensionChart's original renderer; this engine is selected only when a v17 field is present.
import { useEffect, useMemo, useRef, useState } from "react";
import {
  annotationText, areaCurves, axisModel, axisOf, drawSeries, hasAxisContent, kindOf, layoutAreas, layoutBars,
  layoutReferenceLabels, lineCurves, usesRightAxis, valueRuns, type ChartAxis,
} from "../../lib/extension-chart-v17";
import { barPath, dotsFit, glide, readoutOrder, tipTransform, tipWidth } from "../../lib/extension-chart-shape";
import {
  chartToneColor, compactNumber, edgeLabels, labelWidth, linear, pointText, seriesColors, thinLabels,
} from "../../lib/extension-ui-presentation";
import type { UIItem } from "../../lib/extension-ui";
import { t } from "../../i18n";
import { ChartFrame, ChartSeriesTable, LABEL_H, plotHeight } from "./ChartFrame";
import { useTween } from "../../ui/motion";
import { useWidth } from "../../lib/use-width";
import { dragAxis } from "../../lib/drawer";

const FONT = 10.5;
const TOP = 6;
/** The annotations spoken with the chart and carried by its screen-reader table. */
function referenceSummary(item: UIItem): string {
  const amount = (value: number, side: ChartAxis) => {
    const unit = side === "right" ? item.right_unit : item.unit;
    return `${compactNumber(value)}${unit ? ` ${unit}` : ""}`;
  };
  const lines = (item.reference_lines ?? []).slice(0, 8).filter((line) => Number.isFinite(line.value)).map((line) => {
    const side = line.axis ?? "left";
    return line.label
      ? t("extensions-extensionchart.reference_line_labeled", { label: line.label, value: amount(line.value, side) })
      : t("extensions-extensionchart.reference_line", { value: amount(line.value, side) });
  });
  const bands = (item.reference_bands ?? []).slice(0, 6).filter((band) => Number.isFinite(band.from) && Number.isFinite(band.to)).map((band) => {
    const side = band.axis ?? "left";
    return band.label
      ? t("extensions-extensionchart.reference_band_labeled", { label: band.label, from: amount(band.from, side), to: amount(band.to, side) })
      : t("extensions-extensionchart.reference_band", { from: amount(band.from, side), to: amount(band.to, side) });
  });
  const references = [...lines, ...bands];
  return references.length ? t("extensions-extensionchart.references", { references: references.join(t("extensions-extensionchart.series_sep")) }) : "";
}

function summaryOf(item: UIItem, n: number): string {
  const series = item.series ?? [];
  const kind = item.kind === "line" ? "line" : item.kind === "area" ? "area" : "bar";
  const kindName = t(`extensions-extensionchart.kind_${kind}`);
  const body = series.length > 1
    ? t("extensions-extensionchart.summary_series", { kind: kindName, count: n, series: series.map((s) => s.name).filter(Boolean).join(t("extensions-extensionchart.series_sep")) })
    : t("extensions-extensionchart.summary", { kind: kindName, count: n });
  const base = item.title ? t("extensions-extensionchart.titled", { title: item.title, text: body }) : body;
  const references = referenceSummary(item);
  return references ? `${base} ${references}` : base;
}

export function ExtensionChartV17({ item, compact }: { item: UIItem; compact?: boolean }) {
  const series = useMemo(() => item.series ?? [], [item.series]);
  const kind = item.kind === "line" || item.kind === "area" ? item.kind : "bar";
  const stacked = !!item.stacked && series.length > 1;
  const labels = useMemo(() => (series[0]?.points ?? []).map((p) => p.label), [series]);
  const n = labels.length;
  const colors = useMemo(() => seriesColors(series), [series]);
  const [box, width] = useWidth<HTMLDivElement>();
  const [hovered, setHover] = useState<number | null>(null);
  const hover = hovered !== null && hovered < n ? hovered : null;
  const values = useMemo(() => series.flatMap((s) => s.points.map((p) => p.value)), [series]);
  const shape = `${kind}${stacked ? "+" : ""}\n${series.map((s) => `${s.kind ?? kind}:${axisOf(s)}:${s.points.map((p) => p.missing ? "x" : "v").join("")}`).join("\n")}\n${labels.join("\n")}`;
  const tween = useTween(values, shape);
  const marks = useMemo(() => {
    if (!tween || tween.length !== values.length) return series;
    let at = 0;
    return series.map((s) => ({ ...s, points: s.points.map((p) => ({ ...p, value: tween[at++] })) }));
  }, [series, tween, values]);
  const drawnSeries = useMemo(() => drawSeries({ ...item, series: marks }), [item, marks]);
  const right = usesRightAxis(item);
  const leftContent = hasAxisContent(item, "left");
  const leftAxis = useMemo(() => axisModel(item, "left", compact ? 2 : 4), [item, compact]);
  const rightAxis = useMemo(() => axisModel(item, "right", compact ? 2 : 4), [item, compact]);
  const full = plotHeight(compact);
  const H = full;
  const axisWidth = (ticks: number[]) => compact ? 0 : Math.max(28, ...ticks.map((v) => labelWidth(compactNumber(v), FONT) + 8));
  const leftW = right && leftContent ? axisWidth(leftAxis.ticks) : 0;
  const rightW = axisWidth((right ? rightAxis : leftAxis).ticks);
  const plotX = leftW;
  const plotW = Math.max(0, width - leftW - rightW);
  const plotRight = plotX + plotW;
  const yLeft = useMemo(() => linear(leftAxis.lo, leftAxis.hi, H, TOP), [leftAxis.lo, leftAxis.hi, H]);
  const yRight = useMemo(() => linear(rightAxis.lo, rightAxis.hi, H, TOP), [rightAxis.lo, rightAxis.hi, H]);
  const gridAxis = leftContent ? leftAxis : rightAxis;
  const gridY = leftContent ? yLeft : yRight;
  const scaleFor = (side: ChartAxis) => side === "right" ? yRight : yLeft;
  const zeroFor = (side: ChartAxis) => {
    const axis = side === "right" ? rightAxis : leftAxis;
    return scaleFor(side)(Math.max(axis.lo, Math.min(axis.hi, 0)));
  };

  const banded = drawnSeries.some((s) => s.kind === "bar");
  const band = n ? plotW / n : 0;
  const pad = compact ? 4 : 6;
  const xs = useMemo(() => labels.map((_, i) => plotX + (banded ? band * (i + 0.5) : n === 1 ? plotW / 2 : pad + (i * (plotW - 2 * pad)) / (n - 1))), [labels, plotX, banded, band, n, plotW, pad]);
  const shown = useMemo(() => plotW > 0 ? (compact ? edgeLabels(labels, plotW, FONT) : thinLabels(labels, xs.map((x) => x - plotX), plotW, FONT)) : [], [compact, labels, xs, plotX, plotW]);
  const bars = useMemo(() => layoutBars(item, marks), [item, marks]);
  const m = bars.length;
  const barW = m ? Math.max(1, Math.min(compact ? 16 : 24, (band * (compact ? 0.66 : 0.62) - 2 * (m - 1)) / m)) : 0;
  const areas = useMemo(() => layoutAreas(item, marks), [item, marks]);
  const linePaths = useMemo(() => marks.map((s) => kindOf(s, kind) === "line" ? lineCurves(s, xs, scaleFor(axisOf(s)), n) : []), [marks, kind, xs, n, yLeft, yRight]);
  const areaPaths = useMemo(() => {
    const out = Array.from({ length: marks.length }, () => [] as ReturnType<typeof areaCurves>);
    const bounds = Array.from({ length: marks.length }, () => [] as { from: number; to: number; missing?: boolean }[]);
    for (const group of areas) group.members.forEach((member, local) => {
      const s = member.source;
      const b = group.bands[local] ?? [];
      bounds[member.index] = b;
      out[member.index] = areaCurves(s, b, xs, scaleFor(member.axis), n);
    });
    return { paths: out, bounds };
  }, [areas, marks.length, xs, n, yLeft, yRight]);

  const nearest = (px: number) => {
    let best = 0;
    xs.forEach((x, i) => { if (Math.abs(x - px) < Math.abs(xs[best] - px)) best = i; });
    return best;
  };
  const move = (e: React.PointerEvent<SVGRectElement>) => {
    if (!n) return;
    const r = e.currentTarget.getBoundingClientRect();
    setHover(nearest(e.clientX - r.left + plotX));
  };
  const hitRef = useRef<SVGRectElement>(null);
  const [pinned, setPinned] = useState(false);
  useEffect(() => { setHover(null); setPinned(false); }, [shape]);
  const down = (e: React.PointerEvent<SVGRectElement>) => { move(e); setPinned(e.pointerType !== "mouse"); };
  const leave = (e: React.PointerEvent<SVGRectElement>) => { if (e.pointerType === "mouse" || !pinned) setHover(null); };
  const cancel = () => { setPinned(false); setHover(null); };
  useEffect(() => {
    if (!pinned || hover === null) return;
    const away = (e: PointerEvent) => {
      if (e.target instanceof Node && hitRef.current?.contains(e.target)) return;
      setPinned(false);
      setHover(null);
    };
    document.addEventListener("pointerdown", away, true);
    return () => document.removeEventListener("pointerdown", away, true);
  }, [pinned, hover]);
  const reading = hover !== null;
  useEffect(() => {
    if (!reading) return;
    const scrolled = () => { setPinned(false); setHover(null); };
    document.addEventListener("scroll", scrolled, { capture: true, passive: true });
    return () => document.removeEventListener("scroll", scrolled, { capture: true });
  }, [reading]);
  const drawn = width > 0;
  useEffect(() => {
    const el = hitRef.current;
    if (!el) return;
    let from: { x: number; y: number; axis?: "x" | "y" } | null = null;
    const start = (e: TouchEvent) => {
      const f = e.touches[0];
      from = e.touches.length === 1 && f ? { x: f.clientX, y: f.clientY } : null;
    };
    const slide = (e: TouchEvent) => {
      const f = e.touches[0];
      if (!from || !f) return;
      from.axis ??= dragAxis(f.clientX - from.x, f.clientY - from.y);
      if (from.axis === "x" && e.cancelable) e.preventDefault();
    };
    el.addEventListener("touchstart", start, { passive: true });
    el.addEventListener("touchmove", slide, { passive: false });
    return () => { el.removeEventListener("touchstart", start); el.removeEventListener("touchmove", slide); };
  }, [drawn]);
  const key = (e: React.KeyboardEvent) => {
    if (!n) return;
    if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
      e.preventDefault();
      const at = hover ?? (e.key === "ArrowLeft" ? n : -1);
      setHover(Math.min(n - 1, Math.max(0, at + (e.key === "ArrowLeft" ? -1 : 1))));
    } else if (e.key === "Escape") setHover(null);
  };

  const summary = summaryOf(item, n);
  const lineish = drawnSeries.some((s) => s.kind === "line" || s.kind === "area");
  const totalH = full + LABEL_H;
  const referenceLines = (item.reference_lines ?? []).slice(0, 8).filter((line) => Number.isFinite(line.value));
  const referenceBands = (item.reference_bands ?? []).slice(0, 6).filter((band) => Number.isFinite(band.from) && Number.isFinite(band.to));
  const labelRoom = Math.max(0, Math.min(140, plotW / 2 - 8));
  const labelInputs = [
    ...referenceBands.flatMap((band, i) => {
      if (!band.label) return [];
      const side = band.axis ?? "left";
      const y = scaleFor(side);
      const text = annotationText(band.label, labelRoom, FONT);
      return text ? [{ id: `band-${i}`, kind: "band" as const, axis: side, y: Math.min(y(band.from), y(band.to)) + 12, text, title: band.label }] : [];
    }),
    ...referenceLines.flatMap((line, i) => {
      if (!line.label) return [];
      const side = line.axis ?? "left";
      const yy = scaleFor(side)(line.value);
      const text = annotationText(line.label, labelRoom, FONT);
      return text ? [{ id: `line-${i}`, kind: "line" as const, axis: side, y: yy < TOP + 14 ? yy + 12 : yy - 5, text, title: line.label }] : [];
    }),
  ];
  const placedLabels = layoutReferenceLabels(labelInputs, TOP, H);

  return (
    <ChartFrame item={item} compact={compact} colors={colors}>
      <div ref={box} className="relative">
        {width > 0 && (
          <svg width={width} height={totalH} role="img" aria-label={summary} tabIndex={0} onKeyDown={key} onBlur={() => setHover(null)} className="block rounded outline-none focus-visible:ring-2 focus-visible:ring-accent">
            <g data-reference-bands>
              {referenceBands.map((band, i) => {
                const side = band.axis ?? "left";
                const y = scaleFor(side);
                const top = Math.min(y(band.from), y(band.to));
                const height = Math.abs(y(band.to) - y(band.from));
                return <rect key={i} data-reference-band data-axis={side} x={plotX} y={top} width={plotW} height={height} fill={chartToneColor(band.tone)} fillOpacity={0.07} pointerEvents="none" />;
              })}
            </g>
            {!compact && gridAxis.ticks.map((v) => (
              <g key={`grid-${v}`} data-left-axis={right && leftContent ? "" : undefined}>
                <line x1={plotX} x2={plotRight} y1={gridY(v)} y2={gridY(v)} stroke={v === 0 ? "var(--line-strong)" : "var(--line)"} strokeWidth={1} shapeRendering="crispEdges" />
                {right && leftContent && <text x={plotX - 6} y={gridY(v)} dy="0.35em" textAnchor="end" fontSize={FONT} fill="var(--ink-3)" className="tabular-nums">{compactNumber(v)}</text>}
              </g>
            ))}
            {!compact && (right ? rightAxis : leftAxis).ticks.map((v) => {
              const y = right ? yRight : yLeft;
              return <text key={`right-${v}`} data-right-axis x={plotRight + 6} y={y(v)} dy="0.35em" fontSize={FONT} fill="var(--ink-3)" className="tabular-nums">{compactNumber(v)}</text>;
            })}
            {compact && ([...(leftContent ? ["left"] : []), ...(right ? ["right"] : [])] as ChartAxis[]).map((side) => {
              const axis = side === "right" ? rightAxis : leftAxis;
              return axis.lo <= 0 && axis.hi >= 0 ? <line key={side} data-compact-zero={side} x1={plotX} x2={plotRight} y1={zeroFor(side)} y2={zeroFor(side)} stroke="var(--line-strong)" strokeWidth={1} shapeRendering="crispEdges" /> : null;
            })}
            {hover !== null && banded && <rect x={plotX} y={TOP - 2} width={band} height={full - TOP + 2} rx={4} fill="var(--ink)" fillOpacity={0.05} pointerEvents="none" style={glide(`translate(${band * hover}px,0)`)} />}

            <g data-bars>
              {bars.map((group) => group.spans.map((col, i) => col.map((b) => {
                const member = group.members[b.series];
                if (!member) return null;
                const scale = scaleFor(member.axis);
                const x = xs[i] - (m * barW + 2 * (m - 1)) / 2 + group.slot * (barW + 2);
                let base = scale(b.from);
                let end = scale(b.to);
                if (Math.abs(end - base) < 0.5) return null;
                const dir = end < base ? -1 : 1;
                if (stacked && b.from !== 0) base += dir;
                if (stacked && !b.end) end -= dir;
                if ((end - base) * dir <= 0) return null;
                return <path key={`${group.slot}-${i}-${b.series}`} data-bar-series={member.index} data-bar-index={i} d={barPath(x, barW, base, end, compact ? 3 : 4, b.end)} fill={colors[member.index]} />;
              })))}
            </g>

            <g data-areas>
              {drawnSeries.filter((s) => s.kind === "area").map((member) => areaPaths.paths[member.index]?.map((segment, j) => {
                if (segment.indexes.length === 1) return null;
                const color = colors[member.index];
                return <g key={j} data-area-series={member.index}>
                  <path d={segment.fill} fill={color} fillOpacity={stacked ? 0.32 : series.length > 1 ? 0.14 : 0.2} />
                  <path d={segment.line} fill="none" stroke={color} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
                </g>;
              }))}
            </g>

            <g data-lines>
              {drawnSeries.filter((s) => s.kind === "line").map((member) => linePaths[member.index]?.map((segment, j) => {
                if (segment.indexes.length < 2) return null;
                const first = xs[segment.indexes[0]];
                const last = xs[segment.indexes[segment.indexes.length - 1]];
                const zero = zeroFor(member.axis);
                return <g key={j} data-line-series={member.index}>
                  {series.length === 1 && <path d={`${segment.line}L${last.toFixed(1)},${zero}L${first.toFixed(1)},${zero}Z`} fill={colors[member.index]} fillOpacity={0.1} />}
                  <path d={segment.line} fill="none" stroke={colors[member.index]} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
                </g>;
              }))}
            </g>

            <g data-reference-lines>
              {referenceLines.map((line, i) => {
                const side = line.axis ?? "left";
                const yy = scaleFor(side)(line.value);
                return <line key={i} data-reference-line data-axis={side} x1={plotX} x2={plotRight} y1={yy} y2={yy} stroke={chartToneColor(line.tone)} strokeWidth={1.5} strokeDasharray="4 4" pointerEvents="none" />;
              })}
            </g>
            <g data-reference-labels opacity={hover !== null ? 0 : 1}>
              {placedLabels.map((label) => {
                if (!label.visible) return null;
                const x = label.axis === "right" ? plotRight - 4 : plotX + 4;
                const anchor = label.axis === "right" ? "end" : "start";
                return <text key={label.id} data-reference-label={label.kind} data-reference-id={label.id} x={x} y={label.placedY} textAnchor={anchor} fontSize={FONT} fill="var(--ink-3)" stroke="var(--surface)" strokeWidth={3} strokeLinejoin="round" paintOrder="stroke" pointerEvents="none"><title>{label.title}</title>{label.text}</text>;
              })}
            </g>

            {drawnSeries.filter((s) => s.kind === "line").map((member) => {
              const s = member.source;
              const runs = valueRuns(s.points, n);
              const valid = runs.flat();
              const last = valid.at(-1);
              const isolated = new Set(runs.filter((run) => run.length === 1).flat());
              const every = dotsFit(n, plotW - 2 * pad);
              return <g key={member.index} data-line-dots={member.index}>
                {valid.map((i) => every || i === last || isolated.has(i) ? <circle key={i} data-latest={i === last ? "" : undefined} data-isolated={isolated.has(i) ? "" : undefined} cx={xs[i]} cy={scaleFor(member.axis)(s.points[i].value)} r={i === last ? (compact ? 3 : 3.5) : compact ? 2 : 2.5} fill={colors[member.index]} stroke="var(--surface)" strokeWidth={1.5} /> : null)}
              </g>;
            })}

            {drawnSeries.filter((s) => s.kind === "area").map((member) => areaPaths.paths[member.index]?.map((segment, j) => {
              if (segment.indexes.length !== 1) return null;
              const at = segment.indexes[0];
              const b = areaPaths.bounds[member.index]?.[at];
              return b ? <circle key={j} data-isolated data-area-series={member.index} cx={xs[at]} cy={scaleFor(member.axis)(b.to)} r={3} fill={colors[member.index]} stroke="var(--surface)" strokeWidth={1.5} /> : null;
            }))}

            {hover !== null && lineish && <g pointerEvents="none" data-crosshair>
              <line y1={TOP} y2={H} stroke="var(--ink-3)" strokeWidth={1} shapeRendering="crispEdges" style={glide(`translate(${xs[hover]}px,0)`)} />
              {drawnSeries.filter((s) => s.kind === "line" || s.kind === "area").map((member) => {
                const p = member.source.points[hover];
                if (!p || p.missing) return null;
                const value = member.kind === "area" ? areaPaths.bounds[member.index]?.[hover]?.to : p.value;
                if (typeof value !== "number" || !Number.isFinite(value)) return null;
                return <circle key={member.index} r={4} fill={colors[member.index]} stroke="var(--surface)" strokeWidth={2} style={glide(`translate(${xs[hover]}px,${scaleFor(member.axis)(value)}px)`)} />;
              })}
            </g>}

            {shown.map((i) => {
              const text = annotationText(labels[i], plotW - 12, FONT);
              const w = labelWidth(text, FONT);
              const local = xs[i] - plotX;
              const anchor = local - w / 2 < 0 ? "start" : local + w / 2 > plotW ? "end" : "middle";
              const tx = anchor === "start" ? plotX : anchor === "end" ? plotRight : xs[i];
              const dim = hover !== null && hover !== i;
              return <text key={i} x={tx} y={full + 13} textAnchor={anchor} fontSize={FONT} fill="var(--ink-3)" opacity={dim ? 0.55 : 1} className="tabular-nums">{text}</text>;
            })}
            <rect ref={hitRef} data-chart-hit x={plotX} y={0} width={plotW} height={totalH} fill="transparent" onPointerMove={move} onPointerDown={down} onPointerLeave={leave} onPointerCancel={cancel} style={{ touchAction: "pan-y" }} />
          </svg>
        )}
        {width === 0 && <div style={{ height: totalH }} />}
        {hover !== null && width > 0 && <Tip item={item} at={hover} x={xs[hover] - plotX} plotX={plotX} plotW={plotW} colors={colors} />}
        <div className="sr-only"><ChartSeriesTable item={item} caption={referenceSummary(item)} /></div>
      </div>
    </ChartFrame>
  );
}

const tipClass = "pointer-events-none absolute left-0 top-0 z-10 min-w-[96px] max-w-full overflow-hidden rounded-control border border-tooltip-border bg-tooltip-bg px-2 py-1.5 text-submeta leading-tight whitespace-nowrap text-tooltip-fg shadow-raised";

function tipStyle(x: number, plotX: number, plotW: number, need: number): React.CSSProperties {
  const w = Math.min(need, plotW);
  return { ...glide(tipTransform(x, plotW, w)), left: plotX, maxWidth: plotW };
}

function Tip({ item, at, x, plotX, plotW, colors }: { item: UIItem; at: number; x: number; plotX: number; plotW: number; colors: string[] }) {
  const series = item.series ?? [];
  const points = series.map((s) => s.points[at]);
  const kind = item.kind ?? "bar";
  const byValue = kind === "line" || (kind === "area" && !item.stacked);
  const values = points.map((p) => p?.missing ? undefined : p?.value);
  const present = points.map((p) => p?.value);
  const ordered = readoutOrder(present, series.map((s) => s.name), false);
  const order = byValue ? ordered.sort((a, b) => {
    const am = points[a]?.missing === true;
    const bm = points[b]?.missing === true;
    if (am !== bm) return am ? 1 : -1;
    if (am) return (series[a].name ?? "").localeCompare(series[b].name ?? "") || a - b;
    return (values[b] ?? -Infinity) - (values[a] ?? -Infinity) || (series[a].name ?? "").localeCompare(series[b].name ?? "") || a - b;
  }) : ordered;
  const label = series[0]?.points[at]?.label ?? "";
  const rows = order.map((k) => [series[k]?.name ?? "", pointText(points[k]!, axisOf(series[k]) === "right" ? item.right_unit : item.unit)] as const);
  return <div role="status" className={tipClass} style={tipStyle(x, plotX, plotW, tipWidth(label, rows))}>
    <div className="mb-0.5 truncate text-tooltip-muted tabular-nums">{label}</div>
    {order.map((k, i) => {
      const seriesKind = kindOf(series[k], kind);
      return <div key={k} className="flex items-center gap-1.5" data-tip-series={k}>
        {seriesKind === "bar" || seriesKind === "area" ? <span aria-hidden className="inline-block size-2 shrink-0 rounded-xs" style={{ background: colors[k] }} /> : <span aria-hidden className="inline-block h-[2px] w-2.5 shrink-0 rounded-full" style={{ background: colors[k] }} />}
        {rows[i][0] && <span className="min-w-0 max-w-40 truncate text-tooltip-muted">{rows[i][0]}</span>}
        <span className="ms-auto min-w-0 truncate ps-3 font-medium tabular-nums">{rows[i][1]}</span>
      </div>;
    })}
  </div>;
}
