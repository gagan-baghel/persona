// Reusable, high-quality wire.View template builders for the web visual layer.
//
// Each builder is a pure function that fills in data (numbers, labels, series, nodes, rows) and
// returns a schema-valid UI v14 `View` the agent can hand to a renderer instead of hand-authoring
// coordinates. Geometry for diagrams comes from the deterministic `diagram-layout` engine; the
// reactive calculator's formulas use ONLY the 28 allowlisted `$expr` operators in view-expr.ts
// (no `pow`: bounded compound growth is expressed as an unrolled `mul` of conditional factors,
// capped at MAX_COMPOUND_YEARS so every AST stays under the depth/node budgets).
import { layoutDiagram, estimateNodeSize } from "../diagram-layout";
import type { ExprOp } from "../view-expr";
import type {
  Color,
  DiagramNode,
  Tone,
  View,
} from "../extension-wire";

// ── Small helpers ─────────────────────────────────────────────────────────

/** A bare S-expression call inside an `$expr` AST (nested calls stay bare to save AST nodes). */
type ExprScalar = string | number | boolean | null;
type ExprAst = [ExprOp, ...(ExprScalar | ExprAst)[]];

const call = (op: ExprOp, ...args: (ExprScalar | ExprAst)[]): ExprAst => [op, ...args];

/** Wrap a top-level AST call as a bindable `$expr` field. */
const bind = (ast: ExprAst): { $expr: ExprAst } => ({ $expr: ast });

const asString = (v: string | number | boolean | null | undefined): string => {
  if (v === null || v === undefined) return "";
  return typeof v === "string" ? v : String(v);
};

/** Coerce a runtime numeric input to a finite number; NaN/Infinity/non-numbers use `fallback`. */
const finiteNumber = (v: unknown, fallback: number): number =>
  typeof v === "number" && Number.isFinite(v) ? v : fallback;

const clampInt = (v: number, lo: number, hi: number): number => {
  if (!Number.isFinite(v)) return lo;
  return Math.max(lo, Math.min(hi, Math.trunc(v)));
};

const truncate = (s: string, max: number): string => (s.length > max ? s.slice(0, max) : s);

/** Truncate a string to a schema max length; undefined/null/blank collapse to `fallback`. */
const boundedText = (v: unknown, max: number, fallback: string): string => {
  const s = v === null || v === undefined ? "" : typeof v === "string" ? v : String(v);
  const clipped = truncate(s, max);
  return clipped.length > 0 ? clipped : fallback;
};

/** View/Section titles are optional and bounded to 2000 chars; empty input means "omit". */
const clipTitle = (v: unknown): string | undefined => {
  if (v === null || v === undefined) return undefined;
  const s = typeof v === "string" ? v : String(v);
  return s.length === 0 ? undefined : truncate(s, 2000);
};

/** Deterministic, schema-safe array slice. */
const cap = <T,>(arr: readonly T[], max: number): T[] => arr.slice(0, Math.max(0, max));

function section(items: View["sections"][number]["items"], title?: string, key?: string): View["sections"][number] {
  return { ...(title ? { title: truncate(title, 2000) } : {}), ...(key ? { key } : {}), items };
}

/** Schema-valid `empty` component used when a builder's primary collection is empty. */
function emptyView(opts: {
  viewTitle?: string;
  key: string;
  title: string;
  detail?: string;
  sectionTitle?: string;
}): View {
  return {
    ...(opts.viewTitle ? { title: opts.viewTitle } : {}),
    sections: [
      section(
        [
          {
            type: "empty",
            key: opts.key,
            title: truncate(opts.title, 2000),
            ...(opts.detail ? { detail: truncate(opts.detail, 2000) } : {}),
          },
        ],
        opts.sectionTitle,
        `${opts.key}-section`,
      ),
    ],
  };
}

// ── 1. kpiRow ────────────────────────────────────────────────────────────

export interface KpiDatum {
  label: string;
  value: string | number;
  detail?: string;
  tone?: Tone;
}

export interface KpiRowOptions {
  title?: string;
  sectionTitle?: string;
  key?: string;
}

/** A row of 3–4 headline KPI cards (schema allows 1–6). */
export function kpiRow(stats: readonly KpiDatum[] = [], options: KpiRowOptions = {}): View {
  const title = clipTitle(options.title);
  if (stats.length === 0) {
    return emptyView({
      viewTitle: title,
      key: options.key ?? "kpi-row",
      title: "No metrics yet",
      detail: "Add at least one KPI to render a stat row.",
      sectionTitle: options.sectionTitle,
    });
  }
  const cards = cap(stats, 6).map((s) => ({
    // Stat.label requires minLength 1; an empty label falls back to a stable placeholder.
    label: boundedText(s.label, 128, "Metric"),
    value: truncate(asString(s.value), 2000) || "—",
    ...(s.detail !== undefined ? { detail: truncate(asString(s.detail), 2000) } : {}),
    ...(s.tone ? { tone: s.tone } : {}),
  }));
  return {
    ...(title ? { title } : {}),
    sections: [
      section(
        [
          {
            type: "stat_grid",
            key: options.key ?? "kpi-row",
            stats: cards,
          },
        ],
        options.sectionTitle,
        "kpi-row-section",
      ),
    ],
  };
}

// ── 2. compareLine ───────────────────────────────────────────────────────

export interface CompareSeries {
  name: string;
  values: readonly number[];
  color?: Color;
  tone?: Tone;
}

export interface CompareLineInput {
  title?: string;
  sectionTitle?: string;
  /** Shared x-axis categories, in order (max 120 for a line chart). */
  categories: readonly string[];
  /** 1–4 series; each values array is aligned to categories. */
  series: readonly CompareSeries[];
  unit?: string;
  detail?: string;
  /** Optional dashed target/reference line. */
  referenceValue?: number;
  referenceLabel?: string;
}

const MAX_LINE_POINTS = 120;
const MAX_CHART_SERIES = 4;

/** A multi-series line comparison chart with aligned categories. */
export function compareLine(input: CompareLineInput): View {
  const title = clipTitle(input.title);
  const categories = cap((input.categories ?? []).map((c) => truncate(asString(c), 40)), MAX_LINE_POINTS);
  const rawSeries = cap(input.series ?? [], MAX_CHART_SERIES);
  if (categories.length === 0 || rawSeries.length === 0) {
    return emptyView({
      viewTitle: title,
      key: "compare-line",
      title: "No comparison data yet",
      detail: "Provide categories and at least one series to draw a line chart.",
      sectionTitle: input.sectionTitle,
    });
  }
  const series = rawSeries.map((s) => ({
    ...(s.name ? { name: truncate(s.name, 40) } : {}),
    // Hub viewcheck rejects a series carrying both color and tone; color wins when both are set.
    ...(s.color ? { color: s.color } : s.tone ? { tone: s.tone } : {}),
    points: categories.map((label, i) => {
      const raw = s.values[i];
      const value = typeof raw === "number" && Number.isFinite(raw) ? raw : 0;
      return { label, value };
    }),
  }));

  return {
    ...(title ? { title } : {}),
    sections: [
      section(
        [
          {
            type: "chart",
            key: "compare-line",
            kind: "line",
            ...(title ? { title } : {}),
            ...(input.unit ? { unit: truncate(input.unit, 2000) } : {}),
            ...(input.detail ? { detail: truncate(input.detail, 2000) } : {}),
            series,
            ...(input.referenceValue !== undefined && Number.isFinite(input.referenceValue)
              ? {
                  reference_lines: [
                    {
                      value: input.referenceValue,
                      ...(input.referenceLabel ? { label: truncate(input.referenceLabel, 40) } : {}),
                    },
                  ],
                }
              : {}),
          },
        ],
        input.sectionTitle,
        "compare-line-section",
      ),
    ],
  };
}

// ── 3. whatIfCalculator ───────────────────────────────────────────────────

/**
 * Maximum horizon in years. The allowlist has no `pow`, so compound growth is unrolled into
 * conditional factors; 8 years keeps the largest wrapped AST at ~155/200 nodes with depth <= 8.
 */
export const MAX_COMPOUND_YEARS = 8;

export interface WhatIfInput {
  title?: string;
  /** Initial principal (model.base). */
  base?: number;
  /** Initial annual rate in percent, e.g. 7 means 7% (model.rate_pct). */
  rate?: number;
  /** Alias for {@link WhatIfInput.rate}. */
  ratePct?: number;
  /** Initial horizon in years (model.years), 1..maxYears. */
  years?: number;
  maxYears?: number;
  /** Currency prefix for money bindings, e.g. "$" or "¥". */
  currency?: string;
  baseMin?: number;
  baseMax?: number;
  rateMaxPct?: number;
  labels?: {
    base?: string;
    rate?: string;
    years?: string;
    controlsTitle?: string;
    kpisTitle?: string;
    chartTitle?: string;
    projectionTitle?: string;
  };
}

export interface WhatIfCalculator extends View {
  /** The bounded initial model (same object placed on `View.model`). */
  model: NonNullable<View["model"]>;
}

const round2 = (n: number): number => Math.round(n * 100) / 100;

/**
 * A live compound-interest what-if: three sliders mutate a bounded `model`; KPI cards and a
 * year-by-year reactive matrix recompute through allowlisted `$expr` bindings. The line chart is
 * the projection drawn from the initial state (chart points are static data by wire contract —
 * the web resolver does not bind series points).
 */
export function whatIfCalculator(input: WhatIfInput = {}): WhatIfCalculator {
  // Every numeric input is normalized through a finite helper so NaN/Infinity can never reach
  // `model`, the sliders, or the static projection.
  const maxYears = clampInt(finiteNumber(input.maxYears ?? MAX_COMPOUND_YEARS, MAX_COMPOUND_YEARS), 1, MAX_COMPOUND_YEARS);
  const baseMin = Math.max(0, finiteNumber(input.baseMin ?? 0, 0));
  let baseMax = finiteNumber(input.baseMax ?? 1_000_000, 1_000_000);
  // Hub rejects sliders with min >= max; guarantee a strict positive span even for bad input.
  if (!(baseMax > baseMin)) baseMax = baseMin + 1;
  const base = Math.min(Math.max(finiteNumber(input.base ?? 50000, 50000), baseMin), baseMax);
  const ratePct = Math.max(0, finiteNumber(input.rate ?? input.ratePct ?? 7, 7));
  let rateMaxPct = Math.max(ratePct, finiteNumber(input.rateMaxPct ?? 20, 20));
  if (!(rateMaxPct > 0)) rateMaxPct = 20;
  const years = clampInt(finiteNumber(input.years ?? maxYears, maxYears), 1, maxYears);
  const currency = truncate(input.currency ?? "$", 2000);
  // A single-year horizon cannot back a min=1/max=1 slider (Hub requires min < max), so omit it.
  const showYearsSlider = maxYears >= 2;
  const labels = input.labels ?? {};
  const sliderLabel = (v: string | undefined, fallback: string): string => boundedText(v, 80, fallback);
  const title = clipTitle(input.title) ?? "Compound growth lab";

  const model: NonNullable<View["model"]> = { base, rate_pct: ratePct, years };

  // ── $expr fragments (all ops from the 28-op allowlist) ──────────────────
  const rateFraction = (): ExprAst => call("div", call("get", "rate_pct"), 100);
  const factorForYear = (i: number): ExprAst =>
    call("if", call("lte", i, call("get", "years")), call("add", 1, rateFraction()), 1);
  // base * Π_{i=1..maxYears} (i <= years ? 1 + rate : 1)
  const finalAmountAst = (): ExprAst =>
    call(
      "mul",
      call("get", "base"),
      ...Array.from({ length: maxYears }, (_, k) => factorForYear(k + 1)),
    );
  // Π_{i=1..maxYears} (i <= years ? 1 + rate : 1). Algebraically base-free, so the
  // multiple and interest ratio render correctly even when base = 0 (no division by base).
  const growthFactorAst = (): ExprAst =>
    call("mul", ...Array.from({ length: maxYears }, (_, k) => factorForYear(k + 1)));
  // Exact balance after i years (independent of the horizon slider).
  const balanceAtYearAst = (i: number): ExprAst =>
    i === 0
      ? call("get", "base")
      : call(
          "mul",
          call("get", "base"),
          ...Array.from({ length: i }, () => call("add", 1, rateFraction())),
        );

  const finalValue = bind(call("concat", currency, call("fixed", finalAmountAst(), 2)));
  const interestValue = bind(
    call("concat", currency, call("fixed", call("sub", finalAmountAst(), call("get", "base")), 2)),
  );
  // Reuse the base-free growth factor: no `div(amount, base)`, hence no orphan "x" at base = 0.
  const multipleValue = bind(call("concat", call("fixed", growthFactorAst(), 2), "x"));
  const rateValue = bind(call("concat", call("fixed", call("get", "rate_pct"), 2), "%"));
  const finalDetail = bind(call("concat", "After ", call("get", "years"), " years"));
  const interestDetail = bind(
    call("percent", call("sub", growthFactorAst(), 1), 1),
  );

  // ── Static projection chart from the initial state (builder fills data) ──
  const balanceAt = (i: number): number => round2(base * (1 + ratePct / 100) ** i);
  const categories = Array.from({ length: maxYears + 1 }, (_, i) => `Y${i}`);
  const balancePoints = categories.map((label, i) => ({ label, value: balanceAt(i) }));
  const principalPoints = categories.map((label) => ({ label, value: round2(base) }));

  // ── Reactive year-by-year matrix (cells bind and recompute live) ─────────
  const projectionCells = Array.from({ length: maxYears + 1 }, (_, i) => ({
    label: `Y${i}`,
    value: bind(call("concat", currency, call("fixed", balanceAtYearAst(i), 0))),
    active: bind(call("eq", i, call("get", "years"))),
  }));

  const view: WhatIfCalculator = {
    title,
    model,
    sections: [
      section(
        [
          {
            type: "control_bar",
            key: "base-slider",
            kind: "slider",
            label: sliderLabel(labels.base, "Principal"),
            bind: "base",
            min: baseMin,
            max: baseMax,
            step: 1,
          },
          {
            type: "control_bar",
            key: "rate-slider",
            kind: "slider",
            label: sliderLabel(labels.rate, "Annual rate"),
            bind: "rate_pct",
            min: 0,
            max: rateMaxPct,
            step: 0.1,
            unit: "%",
          },
          ...(showYearsSlider
            ? [
                {
                  type: "control_bar" as const,
                  key: "years-slider",
                  kind: "slider" as const,
                  label: sliderLabel(labels.years, "Horizon"),
                  bind: "years",
                  min: 1,
                  max: maxYears,
                  step: 1,
                  unit: "yrs",
                },
              ]
            : []),
        ],
        labels.controlsTitle ?? "Assumptions",
        "whatif-controls",
      ),
      section(
        [
          {
            type: "stat_grid",
            key: "whatif-kpis",
            stats: [
              { label: "Final balance", value: finalValue, detail: finalDetail, tone: "positive" },
              { label: "Total interest", value: interestValue, detail: interestDetail, tone: "positive" },
              { label: "Multiple", value: multipleValue, tone: "neutral" },
              { label: "Annual rate", value: rateValue, tone: "neutral" },
            ],
          },
        ],
        labels.kpisTitle ?? "Result",
        "whatif-kpis-section",
      ),
      section(
        [
          {
            type: "chart",
            key: "whatif-chart",
            kind: "line",
            title: truncate(labels.chartTitle ?? "Balance projection", 2000),
            unit: currency,
            series: [
              { name: "Balance", color: "blue", points: balancePoints },
              { name: "Principal", color: "gray", points: principalPoints },
            ],
            reference_lines: [{ value: round2(base), label: "Principal" }],
          },
        ],
        undefined,
        "whatif-chart-section",
      ),
      section(
        [
          {
            type: "matrix_grid",
            key: "whatif-projection",
            title: truncate(labels.projectionTitle ?? "Year-by-year balance (live)", 2000),
            columns: maxYears + 1,
            cells: projectionCells,
          },
        ],
        undefined,
        "whatif-projection-section",
      ),
    ],
  };
  return view;
}

// ── 4. mechanismDiagram ───────────────────────────────────────────────────

export interface MechanismNode {
  id: string;
  label: string;
  detail?: string;
  /** Named accent color (preferred over tone). */
  color?: Color;
  tone?: Tone;
  width?: number;
  height?: number;
  layer?: number;
}

export interface MechanismEdge {
  from: string;
  to: string;
  label?: string;
}

export interface MechanismDiagramInput {
  title?: string;
  alt?: string;
  nodes: readonly MechanismNode[];
  edges?: readonly MechanismEdge[];
  direction?: "lr" | "tb";
}

// Null-prototype record: an unknown/runtime tone such as "constructor" or "toString" must never
// resolve to a prototype function. `Tone` is an open union (`... | (string & {})`), so indexing is
// not guaranteed to return a color at runtime; resolve via an own-property check.
const TONE_TO_COLOR: Record<string, Color> = Object.assign(Object.create(null) as Record<string, Color>, {
  neutral: "gray",
  positive: "green",
  caution: "amber",
  danger: "red",
});

function resolveToneColor(tone: Tone | undefined, fallback: Color): Color {
  if (tone && Object.prototype.hasOwnProperty.call(TONE_TO_COLOR, tone)) return TONE_TO_COLOR[tone];
  return fallback;
}

/** Budget-aware primitive emission so the diagram stays within schema's 128 nodes. */
const DIAGRAM_PRIMITIVE_MAX = 128;

interface BoxSpec {
  id: string;
  label: string;
  detail?: string;
  color: Color;
  badge?: number;
  width?: number;
  height?: number;
  layer?: number;
}

interface LinkSpec {
  from: string;
  to: string;
  label?: string;
}

function composeDiagramView(opts: {
  title?: string;
  alt: string;
  boxes: readonly BoxSpec[];
  links: readonly LinkSpec[];
  direction?: "lr" | "tb";
}): View {
  const title = clipTitle(opts.title);
  // DiagramComponent.alt is required, non-empty and <= 300 chars.
  const alt = boundedText(opts.alt, 300, "Mechanism diagram");
  if (opts.boxes.length === 0) {
    return emptyView({
      viewTitle: title,
      key: "auto-diagram",
      title: alt,
      detail: "There are no nodes or steps to diagram yet.",
    });
  }
  const layoutInput = opts.boxes.map((b) => {
    // Text widths are geometry estimates in SVG user units (the diagram renderer owns the
    // actual type scale), so the helper's single conservative em scale is used for both lines.
    const measured = estimateNodeSize(b.label, { padX: b.badge !== undefined ? 44 : 26, minWidth: 132, maxWidth: 280 });
    const detailSize = b.detail ? estimateNodeSize(b.detail, { padX: b.badge !== undefined ? 44 : 26, minWidth: 120, maxWidth: 280 }) : null;
    const w = b.width ?? Math.max(measured.w, detailSize?.w ?? 0, b.badge !== undefined ? 150 : 0);
    const h = b.height ?? (b.detail ? 64 : 52);
    return { id: b.id, width: Math.min(280, Math.max(120, Math.ceil(w))), height: h, ...(b.layer !== undefined ? { layer: b.layer } : {}) };
  });
  const layout = layoutDiagram(
    layoutInput,
    opts.links.map((l) => ({ from: l.from, to: l.to })),
    { direction: opts.direction ?? "lr", gapAlong: 64, gapCross: 22 },
  );

  const boxById = new Map(opts.boxes.map((b) => [b.id, b]));
  const primitives: DiagramNode[] = [];
  const push = (node: DiagramNode): boolean => {
    if (primitives.length >= DIAGRAM_PRIMITIVE_MAX) return false;
    primitives.push(node);
    return true;
  };

  // Nodes first (core boxes always present).
  for (const laid of layout.nodes) {
    const spec = boxById.get(laid.id);
    const color: Color = spec?.color ?? "blue";
    const badge = spec?.badge;
    // Translucent fill wash.
    push({ kind: "rect", x: laid.x, y: laid.y, w: laid.w, h: laid.h, rx: 12, fill_color: color, opacity: 0.12 });
    // Crisp outline.
    push({ kind: "rect", x: laid.x, y: laid.y, w: laid.w, h: laid.h, rx: 12, stroke_color: color, stroke_width: 1.4 });

    const hasDetail = Boolean(spec?.detail);
    if (badge !== undefined) {
      const bcx = laid.x + 27;
      const bcy = laid.cy;
      push({ kind: "circle", x: bcx, y: bcy, r: 14, fill_color: color, opacity: 0.16 });
      push({ kind: "circle", x: bcx, y: bcy, r: 14, stroke_color: color, stroke_width: 1.3 });
      push({
        kind: "text",
        x: bcx,
        y: bcy + 4,
        text: String(badge),
        text_anchor: "middle",
        fill_color: color,
      });
      push({
        kind: "text",
        x: laid.x + 48,
        y: hasDetail ? laid.cy - 5 : laid.cy + 4,
        text: truncate(spec?.label ?? laid.id, 30),
        text_anchor: "start",
      });
      if (spec?.detail) {
        push({
          kind: "text",
          x: laid.x + 48,
          y: laid.cy + 13,
          text: truncate(spec.detail, 34),
          text_anchor: "start",
          fill_color: "gray",
        });
      }
    } else {
      push({
        kind: "text",
        x: laid.cx,
        y: hasDetail ? laid.cy - 5 : laid.cy + 4,
        text: truncate(spec?.label ?? laid.id, 34),
        text_anchor: "middle",
      });
      if (spec?.detail) {
        push({
          kind: "text",
          x: laid.cx,
          y: laid.cy + 14,
          text: truncate(spec.detail, 40),
          text_anchor: "middle",
          fill_color: "gray",
        });
      }
    }
  }

  // Edges: paths then arrows then labels (labels are first to be dropped under budget).
  // First-wins lookup so edge emission is O(E) instead of O(E^2).
  const linkByPair = new Map<string, LinkSpec>();
  for (const l of opts.links) {
    const key = `${l.from}\u0000${l.to}`;
    if (!linkByPair.has(key)) linkByPair.set(key, l);
  }
  const edgePrimitives: DiagramNode[] = [];
  const labelPrimitives: DiagramNode[] = [];
  for (const edge of layout.edges) {
    const link = linkByPair.get(`${edge.from}\u0000${edge.to}`);
    edgePrimitives.push({ kind: "path", d: edge.path, stroke_color: "gray", stroke_width: 1.5 });
    edgePrimitives.push({ kind: "path", d: edge.arrow, fill_color: "gray" });
    if (link?.label) {
      labelPrimitives.push({
        kind: "text",
        x: edge.labelX,
        y: edge.labelY - 4,
        text: truncate(link.label, 24),
        text_anchor: "middle",
        fill_color: "gray",
      });
    }
  }
  for (const p of edgePrimitives) push(p);
  for (const p of labelPrimitives) push(p);

  return {
    ...(title ? { title } : {}),
    sections: [
      section(
        [
          {
            type: "diagram",
            key: "auto-diagram",
            alt,
            view_box: layout.viewBox,
            nodes: primitives,
          },
        ],
        undefined,
        "diagram-section",
      ),
    ],
  };
}

/** A mechanism diagram with auto-placed nodes and routed edges. */
export function mechanismDiagram(input: MechanismDiagramInput): View {
  const boxes: BoxSpec[] = (input.nodes ?? []).map((n) => ({
    id: n.id,
    label: n.label,
    ...(n.detail ? { detail: n.detail } : {}),
    color: n.color ?? resolveToneColor(n.tone, "blue"),
    ...(n.width !== undefined ? { width: n.width } : {}),
    ...(n.height !== undefined ? { height: n.height } : {}),
    ...(n.layer !== undefined ? { layer: n.layer } : {}),
  }));
  return composeDiagramView({
    title: input.title,
    alt: input.alt ?? input.title ?? "Mechanism diagram",
    boxes,
    links: input.edges ?? [],
    direction: input.direction,
  });
}

// ── 5. causeEffectFlow ───────────────────────────────────────────────────

export interface CauseEffectStep {
  title: string;
  detail?: string;
  color?: Color;
  tone?: Tone;
}

export interface CauseEffectFlowInput {
  title?: string;
  alt?: string;
  steps: readonly CauseEffectStep[];
  direction?: "lr" | "tb";
}

/** Restrained cyclic accent palette for ordered step badges. */
const STEP_COLORS: Color[] = ["blue", "teal", "green", "amber", "purple"];

/** An ordered cause-and-effect flow: numbered step cards connected in sequence. */
export function causeEffectFlow(input: CauseEffectFlowInput): View {
  const steps = cap(input.steps ?? [], 12);
  const boxes: BoxSpec[] = steps.map((s, i) => ({
    id: `step-${i + 1}`,
    label: s.title,
    ...(s.detail ? { detail: s.detail } : {}),
    color: s.color ?? resolveToneColor(s.tone, STEP_COLORS[i % STEP_COLORS.length]),
    badge: i + 1,
  }));
  const links: LinkSpec[] = [];
  for (let i = 0; i < steps.length - 1; i += 1) {
    links.push({ from: `step-${i + 1}`, to: `step-${i + 2}` });
  }
  return composeDiagramView({
    title: input.title,
    alt: input.alt ?? input.title ?? "Cause-and-effect flow",
    boxes,
    links,
    direction: input.direction ?? "lr",
  });
}

// ── 6. dataTable ──────────────────────────────────────────────────────────

export interface DataTableColumn {
  title: string;
  align?: "start" | "end";
}

export type DataTableCell = string | number | boolean | null | undefined;

export interface DataTableInput {
  title?: string;
  sectionTitle?: string;
  columns: readonly (string | DataTableColumn)[];
  rows?: readonly (readonly DataTableCell[])[];
  caption?: string;
  sortable?: boolean;
}

const MAX_TABLE_COLUMNS = 8;
const MAX_TABLE_ROWS = 100;

/** A schema-valid table (1–8 columns, ≤100 rows, string cells). */
export function dataTable(input: DataTableInput): View {
  const title = clipTitle(input.title);
  const columns = cap(input.columns ?? [], MAX_TABLE_COLUMNS).map((c) =>
    typeof c === "string" ? { title: truncate(c, 200) } : { title: truncate(c.title, 200), ...(c.align ? { align: c.align } : {}) },
  );
  if (columns.length === 0) {
    return emptyView({
      viewTitle: title,
      key: "data-table",
      title: "No columns to display",
      detail: "Provide at least one column to render a table.",
      sectionTitle: input.sectionTitle,
    });
  }
  const colCount = columns.length;
  const rows = cap(input.rows ?? [], MAX_TABLE_ROWS).map((row) =>
    Array.from({ length: colCount }, (_, i) => truncate(asString(row[i]), 2000)),
  );
  return {
    ...(title ? { title } : {}),
    sections: [
      section(
        [
          {
            type: "table",
            key: "data-table",
            columns,
            rows,
            ...(input.caption ? { caption: truncate(input.caption, 2000) } : {}),
            ...(input.sortable !== undefined ? { sortable: input.sortable } : {}),
          },
        ],
        input.sectionTitle,
        "data-table-section",
      ),
    ],
  };
}

// ── Registry for galleries / agent discovery ───────────────────────────────

export const VISUAL_TEMPLATE_NAMES = [
  "kpiRow",
  "compareLine",
  "whatIfCalculator",
  "mechanismDiagram",
  "causeEffectFlow",
  "dataTable",
] as const;

export type VisualTemplateName = (typeof VISUAL_TEMPLATE_NAMES)[number];
