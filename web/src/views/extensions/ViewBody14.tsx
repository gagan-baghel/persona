// UI v14 native declarative visual & reactive components (RFC 4.3, ADR-5):
// - `cell_strip`: proportional or uniform segmented bar + crisp legend (memory / byte masks / traffic split)
// - `matrix_grid`: 2D reactive heat-map tile grid with optional row/column headers
// - `diagram`: allowlisted SVG primitives (`rect`, `circle`, `line`, `path`, `text`, `group` ONLY —
//              zero `<script>`, zero `href`/`xlink:href`, zero `url(...)`, zero `<foreignObject>`)
// - `formula`: publication-grade typographic formula (`symbol`, `op`, `value`, `fraction`, `group`, `sub`, `sup`)
// - `control_bar`: client-local reactive `pills` (segmented groove) and custom engineered `slider` bound to `View.model[bind]`
//
// All 5 renderers draw pure native DOM/SVG with semantic Persona tokens, so Export / Share as Image
// renders live `View.model` state crisply without ever degrading to `fallback`.
import type { CSSProperties, ReactNode } from "react";
import type { UIItem } from "../../lib/extension-ui";
import { toneOf } from "../../lib/extension-ui-presentation";
import { colorOf, hue, type UIColor } from "../../lib/extension-ui-v6";
import { cx } from "../../ui/atoms";
import "../../ui/intelligent-card.css";

// ── Editorial Semantic Palette (90% neutral / 8% muted semantic / 2% terracotta ridge) ─

type SemanticRole = "indigo" | "ochre" | "sage" | "terracotta" | "iris";

const SEMANTIC_SERIES_FILLS = [
  "var(--v14-bar-primary)",
  "var(--v14-bar-secondary)",
  "var(--v14-bar-tertiary)",
] as const;

function resolveSemanticRole(tone?: unknown, color?: unknown): SemanticRole | undefined {
  const c = typeof color === "string" ? colorOf(color) : undefined;
  if (c === "blue") return "indigo";
  if (c === "amber" || c === "orange") return "ochre";
  if (c === "green" || c === "teal") return "sage";
  if (c === "red") return "terracotta";
  if (c === "purple") return "iris";
  if (typeof tone === "string") {
    const t = toneOf(tone);
    if (t === "positive") return "sage";
    if (t === "caution") return "ochre";
    if (t === "danger") return "terracotta";
  }
  return undefined;
}

const ROLE_FILL_VAR: Record<SemanticRole, string> = {
  indigo: "var(--v14-indigo)",
  ochre: "var(--v14-ochre)",
  sage: "var(--v14-sage)",
  terracotta: "var(--v14-terracotta)",
  iris: "var(--v14-iris)",
};

function resolveSeriesFill(index: number, cell: ResolvedCell): { fill: string; opacity: number } {
  if (cell.active === false) {
    return { fill: "var(--v14-groove-bg)", opacity: 0.72 };
  }
  const role = resolveSemanticRole(cell.tone, cell.color);
  if (role) return { fill: ROLE_FILL_VAR[role], opacity: 1 };
  if (index === 0) return { fill: SEMANTIC_SERIES_FILLS[0], opacity: 1 };
  if (index === 1) return { fill: SEMANTIC_SERIES_FILLS[1], opacity: 1 };
  if (index === 2) return { fill: SEMANTIC_SERIES_FILLS[2], opacity: 1 };
  return { fill: "var(--v14-ink-3)", opacity: Math.max(0.32, 0.72 - (index - 2) * 0.14) };
}

function resolveSvgPaint(tone?: unknown, color?: unknown, fallback = "none"): string {
  const c = typeof color === "string" ? colorOf(color) : undefined;
  if (c === "red") return "var(--v14-ridge)";
  if (c === "gray") return "var(--v14-ink-3)";
  if (c === "blue") return "var(--v14-indigo)";
  if (c === "amber" || c === "orange") return "var(--v14-ochre)";
  if (c === "green" || c === "teal") return "var(--v14-sage)";
  if (c === "purple") return "var(--v14-iris)";
  if (c) return hue(c as UIColor);
  if (typeof tone === "string") {
    const t = toneOf(tone);
    if (t === "danger") return "var(--v14-ridge)";
    if (t === "positive") return "var(--v14-sage)";
    if (t === "caution") return "var(--v14-ochre)";
    return "var(--v14-ink-3)";
  }
  return fallback;
}

// ── 1. cell_strip ─────────────────────────────────────────────────────────

interface ResolvedCell {
  id?: string;
  label: string;
  value?: unknown;
  tone?: string;
  color?: string;
  active?: boolean;
  width_ratio?: number;
}

function formatCellValue(value: unknown): string {
  return value == null ? "" : String(value);
}

export function CellStrip({ item }: { item: UIItem }) {
  const raw = item as UIItem & { cells?: unknown[]; caption?: string };
  const cells = (Array.isArray(raw.cells) ? raw.cells : []).slice(0, 64) as ResolvedCell[];
  if (!cells.length) return null;

  const hasRatios = cells.some((c) => typeof c.width_ratio === "number" && Number.isFinite(c.width_ratio) && c.width_ratio > 0);
  const ratioSum = hasRatios
    ? cells.reduce((acc, c) => acc + (typeof c.width_ratio === "number" && Number.isFinite(c.width_ratio) && c.width_ratio > 0 ? c.width_ratio : 0), 0)
    : cells.length;

  return (
    <div className="p-v14-block" data-v14-component="cell_strip">
      {item.title && <div className="p-v14-block-label">{item.title}</div>}
      <div className="p-v14-strip-track" role="img" aria-label={item.title || "Proportional breakdown"}>
        {cells.map((cell, i) => {
          const swatch = resolveSeriesFill(i, cell);
          const rawRatio = typeof cell.width_ratio === "number" && Number.isFinite(cell.width_ratio) && cell.width_ratio > 0 ? cell.width_ratio : 1;
          const pct = ratioSum > 0 ? (rawRatio / ratioSum) * 100 : 100 / cells.length;
          const valText = formatCellValue(cell.value);
          const style: CSSProperties = {
            flexGrow: hasRatios ? Math.max(0.015, rawRatio) : 1,
            flexBasis: `${Math.max(1.5, pct).toFixed(2)}%`,
            backgroundColor: swatch.fill,
            opacity: swatch.opacity,
          };
          return (
            <div
              key={cell.id ?? i}
              data-v14-cell={cell.id ?? String(i)}
              data-active={cell.active ? "true" : "false"}
              style={style}
              title={valText ? `${cell.label}: ${valText}` : cell.label}
              className="p-v14-strip-seg"
            />
          );
        })}
      </div>
      <div className="p-v14-strip-legend">
        {cells.map((cell, i) => {
          const swatch = resolveSeriesFill(i, cell);
          const rawRatio = typeof cell.width_ratio === "number" && Number.isFinite(cell.width_ratio) && cell.width_ratio > 0 ? cell.width_ratio : 0;
          const pctText = hasRatios && ratioSum > 0 && rawRatio > 0 ? `${((rawRatio / ratioSum) * 100).toFixed(1)}%` : "";
          const valText = formatCellValue(cell.value);
          const showPct = pctText && !valText.includes("%");
          return (
            <div key={cell.id ?? i} className="p-v14-strip-legend-item">
              <span
                className="p-v14-strip-dot"
                style={{ backgroundColor: swatch.fill, opacity: swatch.opacity }}
                aria-hidden="true"
              />
              <span style={{ color: "var(--v14-ink-2)" }}>{cell.label}</span>
              {showPct && <span className="font-mono text-submeta tabular-nums" style={{ color: "var(--v14-ink-3)" }}>{pctText}</span>}
              {valText !== "" && (
                <span className="font-mono text-label font-semibold tabular-nums" style={{ color: "var(--v14-ink)" }} title={valText}>
                  {valText}
                </span>
              )}
            </div>
          );
        })}
      </div>
      {raw.caption && <p className="mt-2 text-submeta text-ink-3">{raw.caption}</p>}
    </div>
  );
}

// ── 2. matrix_grid ────────────────────────────────────────────────────────

export function MatrixGrid({ item }: { item: UIItem }) {
  const raw = item as UIItem & {
    columns?: unknown;
    row_labels?: unknown[];
    col_labels?: unknown[];
    cells?: unknown[];
  };
  const cols = Math.max(1, Math.min(16, typeof raw.columns === "number" ? Math.floor(raw.columns) : 4));
  const cells = (Array.isArray(raw.cells) ? raw.cells : []).slice(0, 256) as ResolvedCell[];
  if (!cells.length) return null;

  const rowLabels = Array.isArray(raw.row_labels) ? raw.row_labels.map(String) : [];
  const colLabels = Array.isArray(raw.col_labels) ? raw.col_labels.map(String) : [];
  const rowCount = Math.ceil(cells.length / cols);

  // Assign stepped Slate-Indigo heat tiers (0..3) across active cells for subtle borderless progression.
  const activeIndices: number[] = [];
  for (let i = 0; i < cells.length; i++) {
    if (cells[i]?.active === true) activeIndices.push(i);
  }
  const heatByIndex = new Map<number, number>();
  const activeTotal = activeIndices.length;
  for (let rank = 0; rank < activeTotal; rank++) {
    const tier = activeTotal <= 1 ? 2 : Math.min(3, Math.round((rank / (activeTotal - 1)) * 3));
    heatByIndex.set(activeIndices[rank], tier);
  }

  return (
    <div className="p-v14-block" data-v14-component="matrix_grid">
      {item.title && <div className="p-v14-block-label">{item.title}</div>}
      <div className="overflow-x-auto">
        <div
          className="p-v14-matrix-grid"
          style={{
            gridTemplateColumns: rowLabels.length
              ? `28px repeat(${cols}, minmax(52px, 1fr))`
              : `repeat(${cols}, minmax(52px, 1fr))`,
          }}
        >
          {colLabels.length > 0 && (
            <>
              {rowLabels.length > 0 && <div />}
              {Array.from({ length: cols }, (_, c) => (
                <div key={`col-${c}`} className="p-v14-matrix-header truncate pb-0.5 text-center">
                  {colLabels[c] ?? ""}
                </div>
              ))}
            </>
          )}
          {Array.from({ length: rowCount }, (_, r) => (
            <MatrixRow
              key={`row-${r}`}
              rowIndex={r}
              cols={cols}
              rowLabel={rowLabels.length ? (rowLabels[r] ?? "") : undefined}
              cells={cells.slice(r * cols, (r + 1) * cols)}
              heatByIndex={heatByIndex}
            />
          ))}
        </div>
      </div>
    </div>
  );
}

function MatrixRow({
  rowIndex,
  cols,
  rowLabel,
  cells,
  heatByIndex,
}: {
  rowIndex: number;
  cols: number;
  rowLabel?: string;
  cells: ResolvedCell[];
  heatByIndex: ReadonlyMap<number, number>;
}) {
  return (
    <>
      {rowLabel !== undefined && (
        <div className="p-v14-matrix-header flex items-center">{rowLabel}</div>
      )}
      {cells.map((cell, c) => {
        const active = cell.active === true;
        const flatIdx = rowIndex * cols + c;
        const heat = active ? heatByIndex.get(flatIdx) : undefined;
        const valText = formatCellValue(cell.value);
        return (
          <div
            key={cell.id ?? `${rowIndex}-${c}`}
            data-v14-matrix-cell={cell.id ?? `${rowIndex}-${c}`}
            data-active={active ? "true" : "false"}
            data-heat={heat !== undefined ? String(heat) : undefined}
            title={valText ? `${cell.label}: ${valText}` : cell.label}
            className="p-v14-matrix-tile"
          >
            <span
              className={cx("truncate font-mono text-submeta leading-tight", active ? "font-semibold" : "font-normal")}
              style={{ color: active ? "var(--v14-ink)" : "var(--v14-ink-3)" }}
            >
              {cell.label}
            </span>
            {valText !== "" && (
              <span
                className={cx("mt-1 truncate font-mono text-submeta leading-tight tabular-nums", active ? "font-medium" : "font-normal")}
                style={{ color: active ? "var(--v14-indigo-tile-sub)" : "var(--v14-ink-3)", opacity: active ? 1 : 0.72 }}
              >
                {valText}
              </span>
            )}
          </div>
        );
      })}
    </>
  );
}

// ── 3. diagram (strict allowlisted SVG primitives only) ───────────────────

interface ResolvedDiagramNode {
  kind?: string;
  x?: number;
  y?: number;
  x2?: number;
  y2?: number;
  w?: number;
  h?: number;
  r?: number;
  rx?: number;
  d?: string;
  text?: string;
  text_anchor?: string;
  fill_tone?: string;
  fill_color?: string;
  fill_opacity?: number;
  stroke_tone?: string;
  stroke_color?: string;
  stroke_width?: number;
  stroke_dasharray?: string;
  font_size?: number;
  font_weight?: number | string;
  font_family?: string;
  opacity?: number;
  children?: ResolvedDiagramNode[];
}

const ALLOWED_ANCHORS = new Set(["start", "middle", "end"]);
/** Allow only safe SVG path commands & coordinates (no url(), letters outside SVG path syntax). */
const SAFE_SVG_PATH_RE = /^[MmLlHhVvCcSsQqTtAaZz0-9eE.,+\-\s]+$/;
const SAFE_DASHARRAY_RE = /^[0-9.,\s]{1,32}$/;
const ALLOWED_WEIGHTS = new Set(["400", "500", "600", "normal", "medium", "semibold"]);

function safeNum(v: unknown, fallback = 0): number {
  return typeof v === "number" && Number.isFinite(v) ? v : fallback;
}

function safeDashArray(v: unknown): string | undefined {
  return typeof v === "string" && SAFE_DASHARRAY_RE.test(v.trim()) ? v.trim() : undefined;
}

function renderDiagramNode(node: ResolvedDiagramNode, key: string, depth: number): ReactNode {
  if (!node || typeof node !== "object" || depth > 8) return null;
  const fill = resolveSvgPaint(node.fill_tone, node.fill_color, node.kind === "text" ? "var(--ink-3)" : "none");
  const stroke = resolveSvgPaint(node.stroke_tone, node.stroke_color, "none");
  const strokeWidth = node.stroke_width !== undefined ? Math.max(0, Math.min(32, safeNum(node.stroke_width, 1))) : undefined;
  const strokeDasharray = safeDashArray(node.stroke_dasharray);
  const opacity = node.opacity !== undefined ? Math.max(0, Math.min(1, safeNum(node.opacity, 1))) : undefined;
  const fillOpacity = node.fill_opacity !== undefined ? Math.max(0, Math.min(1, safeNum(node.fill_opacity, 1))) : undefined;

  switch (node.kind) {
    case "rect":
      return (
        <rect
          key={key}
          x={safeNum(node.x)}
          y={safeNum(node.y)}
          width={Math.max(0, safeNum(node.w))}
          height={Math.max(0, safeNum(node.h))}
          rx={node.rx !== undefined ? Math.max(0, safeNum(node.rx)) : undefined}
          fill={fill}
          fillOpacity={fillOpacity}
          stroke={stroke}
          strokeWidth={strokeWidth}
          strokeDasharray={strokeDasharray}
          opacity={opacity}
        />
      );
    case "circle":
      return (
        <circle
          key={key}
          cx={safeNum(node.x)}
          cy={safeNum(node.y)}
          r={Math.max(0, safeNum(node.r))}
          fill={fill}
          fillOpacity={fillOpacity}
          stroke={stroke}
          strokeWidth={strokeWidth}
          strokeDasharray={strokeDasharray}
          opacity={opacity}
        />
      );
    case "line":
      return (
        <line
          key={key}
          x1={safeNum(node.x)}
          y1={safeNum(node.y)}
          x2={safeNum(node.x2)}
          y2={safeNum(node.y2)}
          stroke={stroke === "none" ? "var(--line-strong)" : stroke}
          strokeWidth={strokeWidth ?? 1.25}
          strokeDasharray={strokeDasharray}
          opacity={opacity}
        />
      );
    case "path": {
      const d = typeof node.d === "string" && node.d.length <= 4096 && SAFE_SVG_PATH_RE.test(node.d) ? node.d : "";
      if (!d) return null;
      return (
        <path
          key={key}
          d={d}
          fill={fill}
          fillOpacity={fillOpacity}
          stroke={stroke}
          strokeWidth={strokeWidth}
          strokeDasharray={strokeDasharray}
          opacity={opacity}
        />
      );
    }
    case "text": {
      const anchor = typeof node.text_anchor === "string" && ALLOWED_ANCHORS.has(node.text_anchor)
        ? (node.text_anchor as "start" | "middle" | "end")
        : "start";
      const fontSize = node.font_size !== undefined ? Math.max(8, Math.min(20, safeNum(node.font_size, 10.5))) : 10.5;
      const weightStr = node.font_weight !== undefined ? String(node.font_weight) : undefined;
      const fontWeight = weightStr && ALLOWED_WEIGHTS.has(weightStr) ? weightStr : undefined;
      const fontFamily = node.font_family === "mono" ? "var(--font-mono)" : "var(--font-sans)";
      return (
        <text
          key={key}
          x={safeNum(node.x)}
          y={safeNum(node.y)}
          textAnchor={anchor}
          fill={fill}
          opacity={opacity}
          fontSize={fontSize}
          fontWeight={fontWeight}
          fontFamily={fontFamily}
          style={{ fontVariantNumeric: "tabular-nums" }}
        >
          {typeof node.text === "string" ? node.text : ""}
        </text>
      );
    }
    case "group": {
      const kids = Array.isArray(node.children) ? node.children.slice(0, 64) : [];
      return (
        <g key={key} opacity={opacity}>
          {kids.map((child, idx) => renderDiagramNode(child, `${key}-${idx}`, depth + 1))}
        </g>
      );
    }
    default:
      // Reject any unknown / non-allowlisted SVG tag (script, foreignObject, image, use, a, etc.)
      return null;
  }
}

export function Diagram({ item }: { item: UIItem }) {
  const raw = item as UIItem & { alt?: string; view_box?: unknown; nodes?: unknown[]; aspect?: string };
  const vb = Array.isArray(raw.view_box) && raw.view_box.length === 4 && raw.view_box.every((n) => typeof n === "number" && Number.isFinite(n))
    ? (raw.view_box as [number, number, number, number])
    : null;
  const nodes = Array.isArray(raw.nodes) ? (raw.nodes.slice(0, 128) as ResolvedDiagramNode[]) : [];
  if (!vb || !nodes.length) return null;

  return (
    <figure className="p-v14-block p-v14-diagram m-0" data-v14-component="diagram">
      {item.title && <div className="p-v14-block-label">{item.title}</div>}
      <svg
        role="img"
        aria-label={raw.alt || "Diagram"}
        viewBox={`${vb[0]} ${vb[1]} ${vb[2]} ${vb[3]}`}
      >
        {nodes.map((node, idx) => renderDiagramNode(node, `n-${idx}`, 0))}
      </svg>
      {raw.alt && <figcaption className="mt-2 text-submeta text-ink-3">{raw.alt}</figcaption>}
    </figure>
  );
}

// ── 4. formula ────────────────────────────────────────────────────────────

interface ResolvedFormulaTerm {
  kind?: string;
  text?: string;
  sub?: string;
  sup?: string;
  tone?: string;
  color?: string;
  num?: ResolvedFormulaTerm[];
  den?: ResolvedFormulaTerm[];
  children?: ResolvedFormulaTerm[];
}

function renderFormulaTerm(term: ResolvedFormulaTerm, key: string, depth: number, inFraction = false): ReactNode {
  if (!term || typeof term !== "object" || depth > 8) return null;

  const wrapScripts = (body: ReactNode) => (
    <span className="inline-flex items-baseline">
      {body}
      {term.sub && <sub className="ml-0.5 leading-none" style={{ fontSize: "0.7em", color: "var(--v14-ink-2)" }}>{term.sub}</sub>}
      {term.sup && <sup className="ml-0.5 leading-none" style={{ fontSize: "0.7em", color: "var(--v14-ink-2)" }}>{term.sup}</sup>}
    </span>
  );

  switch (term.kind) {
    case "symbol":
      return (
        <span key={key} className="p-v14-formula-sym">
          {wrapScripts(term.text ?? "")}
        </span>
      );
    case "op":
      return (
        <span key={key} className="p-v14-formula-op">
          {term.text ?? ""}
        </span>
      );
    case "value": {
      const semantic = resolveSemanticRole(term.tone, term.color);
      return (
        <span
          key={key}
          data-v14-formula-value=""
          data-semantic={semantic}
          className={inFraction ? "p-v14-formula-val" : "p-v14-formula-result"}
        >
          {wrapScripts(term.text ?? "")}
        </span>
      );
    }
    case "fraction": {
      const num = Array.isArray(term.num) ? term.num.slice(0, 16) : [];
      const den = Array.isArray(term.den) ? term.den.slice(0, 16) : [];
      return (
        <span key={key} className="p-v14-formula-frac">
          <span className="p-v14-formula-frac-num">
            {num.map((n, i) => renderFormulaTerm(n, `${key}-n-${i}`, depth + 1, true))}
          </span>
          <span className="p-v14-formula-frac-den">
            {den.map((d, i) => renderFormulaTerm(d, `${key}-d-${i}`, depth + 1, true))}
          </span>
        </span>
      );
    }
    case "group": {
      const kids = Array.isArray(term.children) ? term.children.slice(0, 16) : [];
      return (
        <span key={key} className="inline-flex flex-wrap items-center gap-1 rounded-chip px-1.5 py-0.5" style={{ backgroundColor: "var(--v14-wash)" }}>
          {kids.map((c, i) => renderFormulaTerm(c, `${key}-g-${i}`, depth + 1, inFraction))}
        </span>
      );
    }
    default:
      return null;
  }
}

export function Formula({ item }: { item: UIItem }) {
  const raw = item as UIItem & { terms?: unknown[]; caption?: string };
  const terms = Array.isArray(raw.terms) ? (raw.terms.slice(0, 32) as ResolvedFormulaTerm[]) : [];
  if (!terms.length) return null;

  return (
    <div className="p-v14-block" data-v14-component="formula">
      {item.title && <div className="p-v14-block-label">{item.title}</div>}
      <div className="p-v14-formula-box">
        {terms.map((term, i) => renderFormulaTerm(term, `t-${i}`, 0))}
      </div>
      {raw.caption && <p className="mt-2 text-submeta text-ink-3">{raw.caption}</p>}
    </div>
  );
}

// ── 5. control_bar (local reactive pills / slider) ────────────────────────

interface ControlBarOption {
  label: string;
  value: string | number | boolean;
}

export interface ControlBarProps {
  item: UIItem;
  model?: Record<string, unknown>;
  onModelChange?: (key: string, value: string | number | boolean) => void;
  exportMode?: boolean;
}

export function ControlBar({ item, model, onModelChange, exportMode }: ControlBarProps) {
  const raw = item as UIItem & {
    kind?: string;
    bind?: string;
    options?: ControlBarOption[];
    min?: number;
    max?: number;
    step?: number;
    unit?: string;
  };
  const bind = typeof raw.bind === "string" ? raw.bind : "";
  if (!bind) return null;

  const current = model && Object.prototype.hasOwnProperty.call(model, bind) ? model[bind] : undefined;

  if (raw.kind === "pills") {
    const options = Array.isArray(raw.options) ? raw.options.slice(0, 8) : [];
    if (!options.length) return null;
    return (
      <div className="p-v14-pills-row" data-v14-component="control_bar" data-control-kind="pills">
        {item.label && <span className="text-tree-row font-medium text-ink-2">{item.label}</span>}
        <div role="radiogroup" aria-label={item.label || bind} className="p-v14-pills-groove">
          {options.map((opt, idx) => {
            const active = current === opt.value || (current === undefined && idx === 0);
            return (
              <button
                key={`${String(opt.value)}-${idx}`}
                type="button"
                role="radio"
                aria-checked={active}
                disabled={exportMode}
                onClick={() => !exportMode && onModelChange?.(bind, opt.value)}
                className={cx("p-v14-pill", exportMode && "pointer-events-none")}
              >
                {opt.label}
              </button>
            );
          })}
        </div>
      </div>
    );
  }

  if (raw.kind === "slider") {
    const min = typeof raw.min === "number" && Number.isFinite(raw.min) ? raw.min : 0;
    const max = typeof raw.max === "number" && Number.isFinite(raw.max) ? raw.max : 100;
    const step = typeof raw.step === "number" && Number.isFinite(raw.step) && raw.step > 0 ? raw.step : 1;
    const numVal = typeof current === "number" && Number.isFinite(current) ? current : min;
    const clamped = Math.max(min, Math.min(max, numVal));
    const unit = typeof raw.unit === "string" ? raw.unit : "";
    const fillPct = max > min ? ((clamped - min) / (max - min)) * 100 : 0;

    return (
      <div className="p-v14-slider-row" data-v14-component="control_bar" data-control-kind="slider">
        <div className="p-v14-slider-head">
          <span className="text-tree-row font-medium text-ink-2">{item.label || bind}</span>
          <span className="p-v14-slider-val" data-v14-slider-value="">
            {clamped}
            {unit ? <span className="p-v14-slider-unit">{unit}</span> : null}
          </span>
        </div>
        <input
          type="range"
          min={min}
          max={max}
          step={step}
          value={clamped}
          disabled={exportMode}
          aria-label={item.label || bind}
          style={{ "--p-slider-fill": `${fillPct}%` } as CSSProperties}
          onChange={(e) => {
            if (exportMode) return;
            const parsed = Number(e.target.value);
            if (Number.isFinite(parsed)) onModelChange?.(bind, parsed);
          }}
          className={cx("p-v14-range", exportMode && "pointer-events-none")}
        />
        <div className="p-v14-slider-scale">
          <span>{min}{unit ? ` ${unit}` : ""}</span>
          <span>{max}{unit ? ` ${unit}` : ""}</span>
        </div>
      </div>
    );
  }

  return null;
}

/** Lazy-loaded dispatcher for all 5 UI v14 components (keeps ViewBody idle tier untouched). */
export function ViewBody14Item({
  item,
  model,
  onModelChange,
  exportMode,
}: {
  item: UIItem;
  model?: Record<string, unknown>;
  onModelChange?: (key: string, value: string | number | boolean) => void;
  exportMode?: boolean;
}) {
  switch (item.type) {
    case "cell_strip":
      return <CellStrip item={item} />;
    case "matrix_grid":
      return <MatrixGrid item={item} />;
    case "diagram":
      return <Diagram item={item} />;
    case "formula":
      return <Formula item={item} />;
    case "control_bar":
      return <ControlBar item={item} model={model} onModelChange={onModelChange} exportMode={exportMode} />;
    default:
      return null;
  }
}
