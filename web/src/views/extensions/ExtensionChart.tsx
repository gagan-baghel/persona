// An extension's chart (docs/extensions/extensions.md "UI slots" "New items" chart, "UI version 6"): bars (side by side or stacked), lines,
// and in UI version 6 areas (stacked or not), candlesticks (with the volume under them) and donuts / pies, drawn with
// the web's own colors (a tone is a role color, a named color its token, the rest the series palette in order). Thin
// marks with a rounded free end, a 2px surface gap between touching bars, lines and areas as smooth monotone curves
// (never past their points), hairline grid, short numbers on the right; labels thinned so they never overlap.
// Hovering (or the arrow keys) shows the label and every series' value (a candle's open, high, low, close and volume;
// a slice's share) in a small card beside the crosshair, lines listed from the highest value down; the card, the
// crosshair and the dots glide from label to label (#27942). A finger's tap or sideways drag leaves the read-out where it
// lifts, until a tap outside the plot. A line far from zero hugs its values instead of starting at zero; its points
// get dots when they are few enough to tell apart, its latest always. A compact chart hides the value axis and
// usually shows only the first and last labels. A week of daily bars shows dates wherever they fit.
// The geometry is in lib/extension-ui.ts, lib/extension-ui-v6.ts and
// lib/extension-chart-shape.ts.
import { useEffect, useMemo, useRef, useState } from "react";
import { barPath, centerLines, curvePath, dotsFit, glide, readoutOrder, tipTransform, tipWidth } from "../../lib/extension-chart-shape";
import { barSpans, chartExtent, compactNumber, edgeLabels, labelWidth, linear, niceTicks, pointText, valueAxis, seriesColors, sliceColors, stackedShare, thinLabels, type SharePart } from "../../lib/extension-ui-presentation";
import type { ChartPoint, UIItem } from "../../lib/extension-ui";
import { arcPath, areaBands, candleColors, candleExtent, candleOf, shareText, slices } from "../../lib/extension-ui-v6";
import { t } from "../../i18n";
import { cx } from "../../ui/atoms";
import { ChartFrame, ChartSeriesTable, LABEL_H, plotHeight } from "./ChartFrame";
import { useTween } from "../../ui/motion";
import { useWidth } from "../../lib/use-width";
import { dragAxis } from "../../lib/drawer";
import { annotationText, isV17Chart } from "../../lib/extension-chart-v17";
import { ExtensionChartV17 } from "./ExtensionChartV17";

const FONT = 10.5; // axis text, px
const TOP = 6;
const VOL_GAP = 6; // between a candlestick's prices and its volume

type XYKind = "bar" | "line" | "area" | "candlestick";

const KIND_NAME: Record<string, () => string> = {
  bar: () => t("extensions-extensionchart.kind_bar"),
  line: () => t("extensions-extensionchart.kind_line"),
  area: () => t("extensions-extensionchart.kind_area"),
  candlestick: () => t("extensions-extensionchart.kind_candlestick"),
  donut: () => t("extensions-extensionchart.kind_donut"),
  pie: () => t("extensions-extensionchart.kind_pie"),
};

/** What a screen reader hears first: the chart's title, its kind, how many points and which series. */
function summaryOf(item: UIItem, kind: string, n: number): string {
  const series = item.series ?? [];
  const kindName = (KIND_NAME[kind] ?? KIND_NAME.bar)();
  const body =
    series.length > 1
      ? t("extensions-extensionchart.summary_series", { kind: kindName, count: n, series: series.map((s) => s.name).filter(Boolean).join(t("extensions-extensionchart.series_sep")) })
      : t("extensions-extensionchart.summary", { kind: kindName, count: n });
  return item.title ? t("extensions-extensionchart.titled", { title: item.title, text: body }) : body;
}

export function ExtensionChart({ item, compact }: { item: UIItem; compact?: boolean }) {
  if (isV17Chart(item)) return <ExtensionChartV17 item={item} compact={compact} />;
  if (item.kind === "donut" || item.kind === "pie") return <RoundChart item={item} compact={compact} />;
  // A stacked bar of one category (a persona-card's single day) is a horizontal segmented bar, not a lone column.
  const share = stackedShare(item);
  if (share) return <ShareChart item={item} compact={compact} shares={share} />;
  return <XYChart item={item} compact={compact} />;
}

/**
 * One category's shares drawn as a horizontal capsule: each series takes its part of the width in its color, a 2px
 * surface gap between touching parts (the same gap as stacked columns). The frame's legend names the colors and the
 * card's rows carry each value; several categories keep their columns (XYChart). The box keeps the lazy placeholder's
 * height so nothing below moves when the chart's chunk loads.
 */
function ShareChart({ item, compact, shares }: { item: UIItem; compact?: boolean; shares: SharePart[] }) {
  const series = item.series ?? [];
  const colors = useMemo(() => seriesColors(series), [series]);
  const summary = summaryOf(item, "bar", 1);
  return (
    <ChartFrame item={item} compact={compact} colors={colors}>
      <div className="relative flex items-center" style={{ height: plotHeight(compact) + LABEL_H }}>
        <div data-share-bar role="img" aria-label={summary} className="flex h-3 w-full gap-0.5 overflow-hidden rounded-full bg-field shadow-inset-field">
          {shares
            .filter((p) => p.ratio > 0)
            .map((p) => (
              <div
                key={p.series}
                data-share-segment={p.series}
                className="h-full"
                style={{ background: colors[p.series], flexGrow: p.ratio, flexBasis: 0 }}
              />
            ))}
        </div>
        {/* the same numbers as a table, for screen readers */}
        <div className="sr-only">
          <ChartSeriesTable item={item} />
        </div>
      </div>
    </ChartFrame>
  );
}

function XYChart({ item, compact }: { item: UIItem; compact?: boolean }) {
  const all = item.series ?? [];
  const kind: XYKind = item.kind === "line" || item.kind === "area" || item.kind === "candlestick" ? item.kind : "bar";
  // a candlestick has one series (the hub checks it); a point that is not a whole candle is drawn as its close
  const series = useMemo(() => (kind === "candlestick" ? all.slice(0, 1) : all), [kind, all]);
  const stacked = (kind === "bar" || kind === "area") && !!item.stacked && series.length > 1;
  const labels = useMemo(() => (series[0]?.points ?? []).map((p) => p.label), [series]);
  const n = labels.length;
  const compactWeek = compact === true && kind === "bar" && series.length === 1 && n === 7 && labels.every((label) => /^\d{2}-\d{2}$/.test(label));
  const colors = useMemo(() => seriesColors(series), [series]);
  const candles = candleColors(item.rising);
  const [box, width] = useWidth<HTMLDivElement>();
  const [hovered, setHover] = useState<number | null>(null);
  // a label that is no longer there (the chart was drawn again with fewer points) reads as none
  const hover = hovered !== null && hovered < n ? hovered : null;
  // the marks go to their new values when the extension draws the same chart (same labels and series) with new numbers
  // (#2757); the axis is the new one at once. A candlestick is drawn from its own open / high / low / close, so it is
  // not tweened.
  const values = useMemo(() => series.flatMap((s) => s.points.map((p) => p.value)), [series]);
  const shape = `${kind}${stacked ? "+" : ""}\n${series.map((s) => s.points.length).join(",")}\n${labels.join("\n")}`;
  // A compact week redraws with its current counts. Old bars on the new scale can overflow the plot after an undo.
  const tween = useTween(values, shape, { jump: () => kind === "candlestick" || compactWeek });
  const marks = useMemo(() => {
    if (!tween) return series;
    let at = 0;
    return series.map((s) => ({ ...s, points: s.points.map((p) => ({ ...p, value: tween[at++] })) }));
  }, [series, tween]);

  const banded = kind === "bar" || kind === "candlestick";
  const volume = kind === "candlestick" && n > 0 && (series[0]?.points ?? []).every((p) => typeof p.volume === "number");
  const full = plotHeight(compact);
  // a candlestick's volume takes the bottom quarter, its prices the rest
  const volH = volume ? Math.round(full * (compact ? 0.3 : 0.25)) : 0;
  const H = full - (volume ? volH + VOL_GAP : 0);
  const [mn, mx] = useMemo(() => (kind === "candlestick" ? candleExtent(series[0]?.points ?? []) : chartExtent(series, kind, stacked)), [series, kind, stacked]);
  // a line of values far from zero (a weight, a resting heart rate) hugs them; bars and areas grow from zero
  const axis = kind === "candlestick" ? niceTicks(mn, mx, compact ? 2 : 4, false) : valueAxis(mn, mx, kind, compact ? 2 : 4);
  // the numbers on the right take what the widest needs
  const maxVol = volume ? Math.max(1, ...(series[0]?.points ?? []).map((p) => p.volume ?? 0)) : 1;
  const axisW = compact ? 0 : Math.max(28, ...[...axis.ticks, ...(volume ? [maxVol] : [])].map((v) => labelWidth(compactNumber(v), FONT) + 8));
  const plotW = Math.max(0, width - axisW);
  const y = useMemo(() => linear(axis.lo, axis.hi, H, TOP), [axis.lo, axis.hi, H]);
  const zero = y(Math.max(axis.lo, Math.min(axis.hi, 0)));
  // a line that hugs its values (67–69 kg) has no zero on its axis: no zero line at its bottom edge
  const zeroIn = axis.lo <= 0 && axis.hi >= 0;
  const volTop = H + VOL_GAP;
  const vy = (v: number) => volTop + volH - (v / maxVol) * volH;

  // where each label sits: a band's middle (bars, candles) or a point (lines, areas: inset so the end dots stay inside)
  const band = n ? plotW / n : 0;
  const pad = compact ? 4 : 6;
  const xs = useMemo(
    () => labels.map((_, i) => (banded ? band * (i + 0.5) : n === 1 ? plotW / 2 : pad + (i * (plotW - 2 * pad)) / (n - 1))),
    [labels, banded, band, n, plotW, pad],
  );
  const shown = useMemo(() => {
    if (plotW <= 0) return [];
    return compact && !compactWeek ? edgeLabels(labels, plotW, FONT) : thinLabels(labels, xs, plotW, FONT);
  }, [compact, compactWeek, labels, xs, plotW]);

  // bars: a group's width, each bar at most 24px (compact 16px), 2px apart; a candle at most 12px
  const m = stacked ? 1 : series.length;
  const barW = kind === "bar" ? Math.max(1, Math.min(compact ? 16 : 24, (band * (compact ? 0.66 : 0.62) - 2 * (m - 1)) / m)) : 0;
  const candleW = kind === "candlestick" ? Math.max(1, Math.min(12, band * 0.62)) : 0;
  const spans = useMemo(() => (kind === "bar" ? barSpans(marks, stacked) : []), [kind, marks, stacked]);
  const bands = useMemo(() => (kind === "area" ? areaBands(marks, stacked) : []), [kind, marks, stacked]);
  // lines and areas as smooth curves through their points, kept while only the hover moves
  const curves = useMemo(() => {
    const through = (vs: number[], start?: "L", back?: boolean) => {
      const k = Math.min(n, vs.length);
      const px = xs.slice(0, k);
      const py = vs.slice(0, k).map(y);
      return back ? curvePath(px.reverse(), py.reverse(), start) : curvePath(px, py, start);
    };
    if (kind === "line") return marks.map((s) => ({ line: through(s.points.map((p) => p.value)), fill: "" }));
    if (kind !== "area") return [];
    return bands.map((b) => {
      const line = through(b.map((p) => p.to));
      return { line, fill: `${line}${through(b.map((p) => p.from), "L", true)}Z` };
    });
  }, [kind, marks, bands, xs, y, n]);

  const nearest = (px: number) => {
    let best = 0;
    xs.forEach((x, i) => {
      if (Math.abs(x - px) < Math.abs(xs[best] - px)) best = i;
    });
    return best;
  };
  const move = (e: React.PointerEvent<SVGRectElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    setHover(nearest(e.clientX - r.left));
  };
  // A finger (or a pen) keeps the read-out where it lifted: a tap reads a day, a sideways drag moves along the days,
  // and a tap anywhere outside the plot puts it away. A mouse reads only while it is over the plot. A drag the page
  // takes for scrolling (pointercancel) puts it away too.
  const hitRef = useRef<SVGRectElement>(null);
  const [pinned, setPinned] = useState(false);
  // drawn again with other labels or another number of points: the read-out's label may be gone, so it goes too
  useEffect(() => {
    setHover(null);
    setPinned(false);
  }, [shape]);
  const down = (e: React.PointerEvent<SVGRectElement>) => {
    move(e);
    setPinned(e.pointerType !== "mouse");
  };
  const leave = (e: React.PointerEvent<SVGRectElement>) => {
    if (e.pointerType === "mouse" || !pinned) setHover(null);
  };
  const cancel = () => {
    setPinned(false);
    setHover(null);
  };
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
  // the page (or any scroller around the chart) scrolling moves the plot from under the read-out: it goes
  const reading = hover !== null;
  useEffect(() => {
    if (!reading) return;
    const scrolled = () => {
      setPinned(false);
      setHover(null);
    };
    document.addEventListener("scroll", scrolled, { capture: true, passive: true });
    return () => document.removeEventListener("scroll", scrolled, { capture: true });
  }, [reading]);
  // A sideways finger on the plot is the chart's: the browser must not take it for a swipe back through the history
  // (touch-action pan-y still lets an upright drag scroll the page). React's touch listeners are passive, so this one is
  // the plot's own.
  const drawn = width > 0;
  useEffect(() => {
    const el = hitRef.current;
    if (!el) return;
    // the drag's direction is decided once the finger has gone SLOP (8px) from where it went down, as the drawer
    // decides it (lib/drawer.ts), and then kept for the whole touch: a small sideways wobble before an upright drag
    // leaves the page its scroll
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
    return () => {
      el.removeEventListener("touchstart", start);
      el.removeEventListener("touchmove", slide);
    };
  }, [drawn]);
  const key = (e: React.KeyboardEvent) => {
    if (!n) return;
    if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
      e.preventDefault();
      const at = hover ?? (e.key === "ArrowLeft" ? n : -1);
      setHover(Math.min(n - 1, Math.max(0, at + (e.key === "ArrowLeft" ? -1 : 1))));
    } else if (e.key === "Escape") setHover(null);
  };

  const summary = summaryOf(item, kind, n);
  const lineish = kind === "line" || kind === "area";
  const totalH = full + LABEL_H;

  return (
    <ChartFrame item={item} compact={compact} colors={colors}>
      <div ref={box} className="relative">
        {width > 0 && (
          <svg
            width={width}
            height={totalH}
            role="img"
            aria-label={summary}
            tabIndex={0}
            onKeyDown={key}
            onBlur={() => setHover(null)}
            className="block rounded-[4px] outline-none focus-visible:shadow-[0_0_0_2px_var(--accent)]"
          >
            {/* grid: hairlines at round values, short numbers on the right; a compact chart keeps only the zero line */}
            {!compact &&
              axis.ticks.map((v) => (
                <g key={v}>
                  <line x1={0} x2={plotW} y1={y(v)} y2={y(v)} stroke={v === 0 && kind !== "candlestick" ? "var(--line-strong)" : "var(--line)"} strokeWidth={1} shapeRendering="crispEdges" />
                  <text x={plotW + 6} y={y(v)} dy="0.35em" fontSize={FONT} fill="var(--ink-3)" className="tabular-nums">
                    {compactNumber(v)}
                  </text>
                </g>
              ))}
            {compact && kind !== "candlestick" && zeroIn && <line x1={0} x2={plotW} y1={zero} y2={zero} stroke="var(--line-strong)" strokeWidth={1} shapeRendering="crispEdges" />}

            {/* the hovered column, behind the marks */}
            {hover !== null && banded && <rect y={TOP - 2} width={band} height={full - TOP + 2} rx={4} fill="var(--ink)" fillOpacity={0.05} pointerEvents="none" style={glide(`translate(${band * hover}px,0)`)} />}

            {kind === "bar" &&
              spans.map((col, i) => (
                <g key={i}>
                  {col.map((b) => {
                    const k = stacked ? 0 : b.series;
                    const x = xs[i] - (m * barW + 2 * (m - 1)) / 2 + k * (barW + 2);
                    // 2px of surface between stacked segments: each gives 1px at the side it shares
                    let base = y(b.from);
                    let end = y(b.to);
                    if (Math.abs(end - base) < 0.5) return null;
                    const dir = end < base ? -1 : 1;
                    if (stacked && b.from !== 0) base += dir;
                    if (stacked && !b.end) end -= dir;
                    if ((end - base) * dir <= 0) return null;
                    return <path key={b.series} d={barPath(x, barW, base, end, compact ? 3 : 4, b.end)} fill={colors[b.series]} />;
                  })}
                </g>
              ))}

            {kind === "line" &&
              marks.map((s, k) => {
                if (n === 1) return <circle key={k} cx={xs[0]} cy={y(s.points[0].value)} r={3} fill={colors[k]} />;
                const line = curves[k]?.line ?? "";
                const last = xs[Math.min(n, s.points.length) - 1] ?? xs[0];
                return (
                  <g key={k}>
                    {marks.length === 1 && <path d={`${line}L${last.toFixed(1)},${zero}L${xs[0].toFixed(1)},${zero}Z`} fill={colors[k]} fillOpacity={0.1} />}
                    <path d={line} fill="none" stroke={colors[k]} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
                  </g>
                );
              })}

            {/* a line's points: a dot at each when they are far enough apart to tell (a week of weigh-ins), and the latest
                always, a little larger, so the last value reads at a glance */}
            {kind === "line" &&
              n > 1 &&
              marks.map((s, k) => {
                const k0 = Math.min(n, s.points.length);
                const every = dotsFit(k0, plotW - 2 * pad);
                return (
                  <g key={k} data-line-dots={k}>
                    {s.points.slice(0, k0).map((p, i) =>
                      every || i === k0 - 1 ? (
                        <circle key={i} data-latest={i === k0 - 1 ? "" : undefined} cx={xs[i]} cy={y(p.value)} r={i === k0 - 1 ? (compact ? 3 : 3.5) : compact ? 2 : 2.5} fill={colors[k]} stroke="var(--surface)" strokeWidth={1.5} />
                      ) : null,
                    )}
                  </g>
                );
              })}

            {/* areas: each series filled from the one under it (stacked) or from zero, its line on top */}
            {kind === "area" &&
              bands.map((b, k) => {
                if (n === 1) return <circle key={k} cx={xs[0]} cy={y(b[0].to)} r={3} fill={colors[k]} />;
                return (
                  <g key={k}>
                    <path d={curves[k]?.fill} fill={colors[k]} fillOpacity={stacked ? 0.32 : series.length > 1 ? 0.14 : 0.2} />
                    <path d={curves[k]?.line} fill="none" stroke={colors[k]} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
                  </g>
                );
              })}

            {/* candles: the wick from low to high, the body from open to close, rising in its color, falling in the other */}
            {kind === "candlestick" &&
              (series[0]?.points ?? []).map((p, i) => {
                const c = candleOf(p);
                const color = !c || c.up ? candles.up : candles.down;
                const x = xs[i];
                if (!c) return <circle key={i} cx={x} cy={y(p.value)} r={2} fill={color} />;
                const top = y(Math.max(c.open, c.close));
                const bottom = y(Math.min(c.open, c.close));
                return (
                  <g key={i} opacity={hover !== null && hover !== i ? 0.55 : 1}>
                    <line x1={x} x2={x} y1={y(c.high)} y2={y(c.low)} stroke={color} strokeWidth={1} shapeRendering="crispEdges" />
                    <rect x={x - candleW / 2} y={top} width={candleW} height={Math.max(1, bottom - top)} rx={candleW > 4 ? 1 : 0} fill={color} />
                  </g>
                );
              })}
            {volume &&
              (series[0]?.points ?? []).map((p, i) => {
                const c = candleOf(p);
                const top = vy(p.volume ?? 0);
                return <rect key={i} x={xs[i] - candleW / 2} y={top} width={candleW} height={Math.max(0, volTop + volH - top)} fill={!c || c.up ? candles.up : candles.down} fillOpacity={0.45} />;
              })}
            {volume && !compact && (
              <text x={plotW + 6} y={volTop + volH / 2} dy="0.35em" fontSize={FONT} fill="var(--ink-3)" className="tabular-nums">
                {compactNumber(maxVol)}
              </text>
            )}

            {/* the crosshair and the points at the hovered label (lines, areas), on the marks as drawn */}
            {hover !== null && lineish && (
              <g pointerEvents="none">
                <line y1={TOP} y2={H} stroke="var(--ink-3)" strokeWidth={1} shapeRendering="crispEdges" style={glide(`translate(${xs[hover]}px,0)`)} />
                {marks.map((s, k) => (
                  <circle key={k} r={4} fill={colors[k]} stroke="var(--surface)" strokeWidth={2} style={glide(`translate(${xs[hover]}px,${y(kind === "area" ? (bands[k]?.[hover]?.to ?? 0) : (s.points[hover]?.value ?? 0))}px)`)} />
                ))}
              </g>
            )}

            {/* labels under the plot: thinned so none overlap; the first and last flush with the edges */}
            {shown.map((i) => {
              const text = annotationText(labels[i], plotW - 12, FONT);
              const w = labelWidth(text, FONT);
              const anchor = xs[i] - w / 2 < 0 ? "start" : xs[i] + w / 2 > plotW ? "end" : "middle";
              const tx = anchor === "start" ? 0 : anchor === "end" ? plotW : xs[i];
              const dim = hover !== null && hover !== i;
              return (
                <text key={i} x={tx} y={full + 13} textAnchor={anchor} fontSize={FONT} fill="var(--ink-3)" opacity={dim ? 0.55 : 1} className="tabular-nums">
                  {text}
                </text>
              );
            })}

            {/* the hit area: the whole plot, the nearest label wins */}
            <rect
              ref={hitRef}
              data-chart-hit
              x={0}
              y={0}
              width={plotW}
              height={totalH}
              fill="transparent"
              onPointerMove={move}
              onPointerDown={down}
              onPointerLeave={leave}
              onPointerCancel={cancel}
              style={{ touchAction: "pan-y" }}
            />
          </svg>
        )}
        {width === 0 && <div style={{ height: totalH }} />}
        {hover !== null && width > 0 && (kind === "candlestick" ? <CandleTip item={item} at={hover} x={xs[hover]} plotW={plotW} /> : <Tip item={item} at={hover} x={xs[hover]} plotW={plotW} colors={colors} kind={kind} stacked={stacked} />)}
        {/* the same numbers as a table, for screen readers (in a div: a table grows past sr-only's 1px) */}
        <div className="sr-only">{kind === "candlestick" ? <CandleTable item={item} /> : <ChartSeriesTable item={item} />}</div>
      </div>
    </ChartFrame>
  );
}

/** The read-out's width and place: as wide as its rows need, at most the plot. */
function tipStyle(x: number, plotW: number, need: number): React.CSSProperties {
  const w = Math.min(need, plotW);
  return { ...glide(tipTransform(x, plotW, w)), maxWidth: plotW };
}

/** A number of a candle, written with the chart's unit (its display for the close). */
const priceText = (v: number | undefined, unit?: string) => (typeof v === "number" ? `${compactNumber(v)}${unit ? ` ${unit}` : ""}` : "");

function candleFacts(p: ChartPoint, unit?: string): [string, string][] {
  const c = candleOf(p);
  const out: [string, string][] = c
    ? [
        [t("extensions-extensionchart.open"), priceText(c.open, unit)],
        [t("extensions-extensionchart.high"), priceText(c.high, unit)],
        [t("extensions-extensionchart.low"), priceText(c.low, unit)],
        [t("extensions-extensionchart.close"), p.display || priceText(c.close, unit)],
      ]
    : [[t("extensions-extensionchart.close"), pointText(p, unit)]];
  if (typeof p.volume === "number") out.push([t("extensions-extensionchart.volume"), compactNumber(p.volume)]);
  return out;
}

function CandleTable({ item }: { item: UIItem }) {
  const points = item.series?.[0]?.points ?? [];
  const heads = points[0] ? candleFacts(points[0], item.unit).map(([k]) => k) : [];
  return (
    <table>
      <thead>
        <tr>
          <th scope="col">{item.title || t("extensions-extensionchart.label")}</th>
          {heads.map((h) => (
            <th key={h} scope="col">
              {h}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {points.map((p, i) => (
          <tr key={i}>
            <th scope="row">{p.label}</th>
            {candleFacts(p, item.unit).map(([k, v]) => (
              <td key={k}>{v}</td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  );
}

// one type size for the whole card (the text-submeta token; the label over the rows muted), tight rows, the dark
// tooltip colors and a raised shadow: light enough to read the lines around it. It is never wider than the plot (a
// 40-character label or value is cut with an ellipsis), and is placed by that width.
const tipClass = "pointer-events-none absolute left-0 top-0 z-10 min-w-[96px] max-w-full overflow-hidden rounded-[8px] border border-tooltip-border bg-tooltip-bg px-2 py-1.5 text-submeta leading-tight whitespace-nowrap text-tooltip-fg shadow-raised";

/**
 * The read-out at a label: the label, then per series its swatch, name (muted) and value (in a column on the right).
 * Lines and unstacked areas are listed from the highest value down, as their dots stand; the swatches keep the
 * legend's colors. Placed within the plot, so the axis numbers on its right stay readable.
 */
function Tip({ item, at, x, plotW, colors, kind, stacked }: { item: UIItem; at: number; x: number; plotW: number; colors: string[]; kind: XYKind; stacked: boolean }) {
  const series = item.series ?? [];
  const points = series.map((s) => s.points[at]);
  const order = readoutOrder(points.map((p) => p?.value), series.map((s) => s.name), kind === "line" || (kind === "area" && !stacked));
  const label = series[0]?.points[at]?.label ?? "";
  const rows = order.map((k) => [series[k]?.name ?? "", pointText(points[k]!, item.unit)] as const);
  return (
    <div role="status" className={tipClass} style={tipStyle(x, plotW, tipWidth(label, rows))}>
      <div className="mb-0.5 truncate text-tooltip-muted tabular-nums">{label}</div>
      {order.map((k, i) => (
        <div key={k} className="flex items-center gap-1.5">
          {kind === "bar" || kind === "area" ? <span aria-hidden className="inline-block size-2 shrink-0 rounded-[2px]" style={{ background: colors[k] }} /> : <span aria-hidden className="inline-block h-[2px] w-2.5 shrink-0 rounded-full" style={{ background: colors[k] }} />}
          {rows[i][0] && <span className="min-w-0 max-w-40 truncate text-tooltip-muted">{rows[i][0]}</span>}
          <span className="ms-auto min-w-0 truncate ps-3 font-medium tabular-nums">{rows[i][1]}</span>
        </div>
      ))}
    </div>
  );
}

/** A candle's read-out: its label, then open, high, low, close and the volume. */
function CandleTip({ item, at, x, plotW }: { item: UIItem; at: number; x: number; plotW: number }) {
  const p = item.series?.[0]?.points[at];
  if (!p) return null;
  const facts = candleFacts(p, item.unit);
  return (
    <div role="status" className={tipClass} style={tipStyle(x, plotW, tipWidth(p.label, facts))}>
      <div className="mb-0.5 truncate text-tooltip-muted tabular-nums">{p.label}</div>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3">
        {facts.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-tooltip-muted">{k}</dt>
            <dd className="min-w-0 truncate text-right font-medium tabular-nums">{v}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}

/**
 * A donut (its words in the hole) or a pie, its legend beside it (under it when narrow): each slice's label, value and
 * share. Hovering or focusing a slice (or its legend line) lifts it and dims the others.
 */
function RoundChart({ item, compact }: { item: UIItem; compact?: boolean }) {
  const points = (item.series?.[0]?.points ?? []).slice(0, 8);
  const donut = item.kind === "donut";
  const parts = useMemo(() => slices(points.map((p) => p.value)), [points]);
  const colors = useMemo(() => {
    const named = item.series?.[0]?.color ? seriesColors(item.series.slice(0, 1))[0] : undefined;
    const base = sliceColors(points.length);
    return named ? [named, ...base.slice(0, points.length - 1)] : base;
  }, [item.series, points.length]);
  const [hover, setHover] = useState<number | null>(null);
  const size = compact ? 84 : 132;
  const r = size / 2;
  const inner = donut ? r * 0.62 : 0;
  const lift = (i: number) => (hover === i ? 3 : 0);
  const summary = summaryOf(item, item.kind ?? "donut", points.length);
  const key = (e: React.KeyboardEvent) => {
    if (!points.length) return;
    if (e.key === "ArrowLeft" || e.key === "ArrowRight" || e.key === "ArrowUp" || e.key === "ArrowDown") {
      e.preventDefault();
      const back = e.key === "ArrowLeft" || e.key === "ArrowUp";
      const at = hover ?? (back ? points.length : -1);
      setHover((at + (back ? -1 : 1) + points.length) % points.length);
    } else if (e.key === "Escape") setHover(null);
  };
  const hovered = hover !== null ? points[hover] : undefined;
  return (
    <div className={cx(compact ? "px-4 py-2" : "px-4 pt-3 pb-2.5")}>
      {item.title && <h4 className={cx("mb-1.5 min-w-0 truncate font-medium text-ink-2", compact ? "text-submeta" : "text-tree-row")}>{item.title}</h4>}
      <div className="flex flex-wrap items-center gap-x-5 gap-y-3">
        <div className="relative shrink-0" style={{ width: size, height: size }}>
          <svg
            width={size}
            height={size}
            viewBox={`-4 -4 ${size + 8} ${size + 8}`}
            role="img"
            aria-label={summary}
            tabIndex={0}
            onKeyDown={key}
            onBlur={() => setHover(null)}
            className="overflow-visible rounded-full outline-none focus-visible:shadow-[0_0_0_2px_var(--accent)]"
          >
            {parts.map((sl, i) => {
              if (sl.share <= 0) return null;
              const mid = (sl.a0 + sl.a1) / 2;
              const dx = Math.sin(mid) * lift(i), dy = -Math.cos(mid) * lift(i);
              // a hairline of the surface between slices
              return (
                <path
                  key={i}
                  d={arcPath(r, r, r, inner, sl.a0, sl.a1)}
                  transform={`translate(${dx.toFixed(2)},${dy.toFixed(2)})`}
                  fill={colors[i]}
                  stroke="var(--surface)"
                  strokeWidth={parts.filter((p) => p.share > 0).length > 1 ? 1.5 : 0}
                  strokeLinejoin="round"
                  opacity={hover !== null && hover !== i ? 0.45 : 1}
                  onPointerEnter={() => setHover(i)}
                  onPointerDown={() => setHover(i)}
                  onPointerLeave={() => setHover(null)}
                  style={{ transition: "transform 150ms, opacity 150ms" }}
                />
              );
            })}
          </svg>
          {/* the hole: the donut's words, or the slice hovered */}
          {donut && (hovered || item.center) && (
            <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center px-3 text-center" style={{ padding: r - inner + 2 }}>
              {hovered ? (
                <>
                  <span className="max-w-full truncate text-[10.5px] text-ink-3">{hovered.label}</span>
                  <span className={cx("max-w-full truncate font-semibold text-ink tabular-nums", compact ? "text-submeta" : "text-meta")}>{shareText(parts[hover!].share)}</span>
                </>
              ) : (
                <CenterWords text={item.center ?? ""} compact={compact} />
              )}
            </div>
          )}
        </div>
        <ul className="flex min-w-[140px] flex-1 flex-col gap-1">
          {points.map((p, i) => (
            <li
              key={i}
              onPointerEnter={() => setHover(i)}
              onPointerLeave={() => setHover(null)}
              className={cx("flex items-center gap-2 rounded-[6px] px-1 text-label whitespace-nowrap transition-opacity", hover !== null && hover !== i && "opacity-55")}
            >
              <span aria-hidden className="inline-block size-2 shrink-0 rounded-[2px]" style={{ background: colors[i] }} />
              <span className="min-w-0 flex-1 truncate text-ink-2">{p.label}</span>
              <span className="shrink-0 text-ink tabular-nums">{pointText(p, item.unit)}</span>
              <span className="w-10 shrink-0 text-right text-ink-3 tabular-nums">{shareText(parts[i]?.share ?? 0)}</span>
            </li>
          ))}
        </ul>
      </div>
      {item.detail && <p className={cx("mt-1.5 text-ink-3", compact ? "text-[11px]" : "text-submeta")}>{item.detail}</p>}
    </div>
  );
}

/** A donut's words in the hole: a number and its unit on two lines (the unit smaller and muted), else one line. */
function CenterWords({ text, compact }: { text: string; compact?: boolean }) {
  const [head, tail] = centerLines(text);
  return (
    <>
      <span className={cx("max-w-full truncate font-semibold text-ink tabular-nums", compact ? "text-label" : "text-[15px]")}>{head}</span>
      {tail && <span className="max-w-full truncate text-submeta leading-tight text-ink-3">{tail}</span>}
    </>
  );
}
