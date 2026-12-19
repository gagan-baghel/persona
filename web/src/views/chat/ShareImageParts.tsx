// Sub-components for the Share-Image Studio (watermark layer, pure Persona brand footer, highlight popover).
import { useId } from "react";
import { t } from "../../i18n";
import { BASE } from "../../lib/base";
import { Icon } from "../../ui/icons";
import type {
  ShareFooterLayout,
  ShareHighlightColor,
  ShareHighlightStyle,
  ShareSurface,
  ShareWatermarkStrength,
  ShareWatermarkStyle,
} from "./share-image-prefs";

export const REPO_URL_TEXT = "github.com/nwverse/persona";

export const HIGHLIGHT_COLORS: readonly { id: ShareHighlightColor; labelKey: string }[] = [
  { id: "amber", labelKey: "chat-exportimage.hl_color_amber" },
  { id: "mint", labelKey: "chat-exportimage.hl_color_mint" },
  { id: "sky", labelKey: "chat-exportimage.hl_color_sky" },
  { id: "rose", labelKey: "chat-exportimage.hl_color_rose" },
  { id: "violet", labelKey: "chat-exportimage.hl_color_violet" },
];

export const HIGHLIGHT_STYLES: readonly { id: ShareHighlightStyle; labelKey: string }[] = [
  { id: "fill", labelKey: "chat-exportimage.hl_style_fill" },
  { id: "underline", labelKey: "chat-exportimage.hl_style_underline" },
  { id: "wave", labelKey: "chat-exportimage.hl_style_wave" },
];

/** Four watermark styles (inline brick-staggered SVG <pattern> tiled, center, corner stamp, top-right ribbon) × 2 strengths. */
export function ShareWatermarkLayer({
  text,
  style,
  strength,
  dark,
}: {
  text: string;
  style: ShareWatermarkStyle;
  strength: ShareWatermarkStrength;
  dark: boolean;
}) {
  const uid = useId().replace(/[^a-zA-Z0-9_-]/g, "");
  const trimmed = text.trim();
  if (!trimmed) return null;
  const strongCls = strength === "strong" ? " strong" : "";

  if (style === "corner") {
    return (
      <div className={`share-wm-layer corner${strongCls}`} data-share-watermark="corner" data-watermark-strength={strength} aria-hidden="true">
        <span className="share-wm-corner-stamp">{trimmed}</span>
      </div>
    );
  }
  if (style === "center") {
    return (
      <div className={`share-wm-layer center${strongCls}`} data-share-watermark="center" data-watermark-strength={strength} aria-hidden="true">
        <span className="share-wm-center-text">{trimmed}</span>
      </div>
    );
  }
  if (style === "ribbon") {
    return (
      <div className={`share-wm-layer ribbon${strongCls}`} data-share-watermark="ribbon" data-watermark-strength={strength} aria-hidden="true">
        <span className="share-wm-ribbon-band">{trimmed}</span>
      </div>
    );
  }

  const fill = dark
    ? (strength === "strong" ? "rgba(255,255,255,0.20)" : "rgba(255,255,255,0.11)")
    : (strength === "strong" ? "rgba(17,17,19,0.18)" : "rgba(17,17,19,0.095)");
  const cellW = Math.max(170, Math.min(250, trimmed.length * 12 + 52));
  const cellH = 112;
  const patId = `share-wm-${uid}-${dark ? "d" : "l"}-${strength}`;

  return (
    <div className={`share-wm-layer tiled${strongCls}`} data-share-watermark="tiled" data-watermark-strength={strength} aria-hidden="true">
      <svg xmlns="http://www.w3.org/2000/svg" width="100%" height="100%">
        <defs>
          <pattern id={patId} width={cellW} height={cellH} patternUnits="userSpaceOnUse" patternTransform="rotate(-24)">
            <text
              x={Math.round(cellW * 0.25)}
              y={Math.round(cellH * 0.34)}
              textAnchor="middle"
              fill={fill}
              fontFamily="-apple-system, BlinkMacSystemFont, PingFang SC, sans-serif"
              style={{ fontSize: "0.78rem", fontWeight: 600, letterSpacing: "0.06em" }}
            >
              {trimmed}
            </text>
            <text
              x={Math.round(cellW * 0.75)}
              y={Math.round(cellH * 0.84)}
              textAnchor="middle"
              fill={fill}
              fontFamily="-apple-system, BlinkMacSystemFont, PingFang SC, sans-serif"
              style={{ fontSize: "0.78rem", fontWeight: 600, letterSpacing: "0.06em" }}
            >
              {trimmed}
            </text>
          </pattern>
        </defs>
        <rect width="100%" height="100%" fill={`url(#${patId})`} />
      </svg>
    </div>
  );
}

/** Resolves effective footer layout: "outer" falls back to "left" on the borderless "plain" surface. */
export function resolveFooterLayout(layout: ShareFooterLayout, surface: ShareSurface): ShareFooterLayout {
  return layout === "outer" && surface === "plain" ? "left" : layout;
}

/** Pure official Persona brand footer (never appends custom assistant names). */
export function ShareBrandFooter({
  dark,
  layout,
  note,
  page,
}: {
  dark: boolean;
  layout: ShareFooterLayout;
  note: string;
  page?: string;
}) {
  const iconSrc = `${BASE}/${dark ? "app-icon-dark-128" : "app-icon-128"}.png`;
  const subText = note.trim() || REPO_URL_TEXT;
  const brandIcon = (
    <img
      src={iconSrc}
      alt=""
      width={20}
      height={20}
      className="size-5 shrink-0 rounded-chip object-cover"
      data-export-brand-icon={dark ? "dark" : "light"}
    />
  );

  if (layout === "outer") {
    return (
      <div className="share-outer-footer" data-export-brand-footer data-footer-layout="outer">
        <div className="share-footer-brand">
          {brandIcon}
          <span>Persona</span>
        </div>
        <div className="share-footer-right">
          <span className="truncate">{subText}</span>
          {page && <span className="share-page-tag">{page}</span>}
        </div>
      </div>
    );
  }

  if (layout === "center") {
    return (
      <div className="share-card-footer layout-center" data-export-brand-footer data-footer-layout="center">
        <span className="share-footer-center-rule" aria-hidden="true" />
        <div className="share-footer-center-row">
          {brandIcon}
          <span className="font-semibold" style={{ color: "var(--c-ink-2)" }}>Persona</span>
          <span style={{ color: "var(--c-ink-3)" }}>· {subText}</span>
          {page && <span className="share-page-tag">{page}</span>}
        </div>
      </div>
    );
  }

  if (layout === "split") {
    return (
      <div className="share-card-footer layout-split" data-export-brand-footer data-footer-layout="split">
        <div className="share-footer-brand">
          {brandIcon}
          <span>Persona</span>
        </div>
        <div className="share-footer-right">
          <span className="truncate">{subText}</span>
          {page && <span className="share-page-tag">{page}</span>}
        </div>
      </div>
    );
  }

  return (
    <div className="share-card-footer layout-left" data-export-brand-footer data-footer-layout="left">
      <div className="share-footer-left-row min-w-0 flex-1">
        {brandIcon}
        <span className="share-footer-left-brand shrink-0">Persona</span>
        <span className="share-footer-left-sep shrink-0" aria-hidden="true">·</span>
        <span className="share-footer-left-note min-w-0 truncate">{subText}</span>
      </div>
      {page && <span className="share-page-tag shrink-0">{page}</span>}
    </div>
  );
}

/** Floating popover anchored to a clicked highlight mark for color/stroke edits, mask conversion, or removal. */
export function ShareHighlightPopover({
  left,
  top,
  color,
  style,
  onColor,
  onStyle,
  onMaskOnce,
  onBlockTerm,
  onRemove,
}: {
  left: number;
  top: number;
  color: ShareHighlightColor;
  style: ShareHighlightStyle;
  onColor: (c: ShareHighlightColor) => void;
  onStyle: (s: ShareHighlightStyle) => void;
  onMaskOnce: () => void;
  onBlockTerm: () => void;
  onRemove: () => void;
}) {
  return (
    <div
      className="share-hl-pop"
      data-share-hl-popover
      role="toolbar"
      aria-label={t("chat-exportimage.hl_popover_label")}
      style={{ left, top }}
      onMouseDown={(e) => e.preventDefault()}
    >
      <div className="share-hl-dots" role="radiogroup" aria-label={t("chat-exportimage.hl_color_label")}>
        {HIGHLIGHT_COLORS.map((c) => (
          <button
            key={c.id}
            type="button"
            role="radio"
            aria-checked={color === c.id}
            aria-label={t(c.labelKey)}
            className="share-hl-dot"
            data-c={c.id}
            onClick={() => onColor(c.id)}
          />
        ))}
      </div>
      <span className="share-pop-sep" aria-hidden="true" />
      {HIGHLIGHT_STYLES.map((s) => (
        <button
          key={s.id}
          type="button"
          role="radio"
          aria-checked={style === s.id}
          className="share-hl-pop-btn"
          data-pop-style={s.id}
          onClick={() => onStyle(s.id)}
        >
          {t(s.labelKey)}
        </button>
      ))}
      <span className="share-pop-sep" aria-hidden="true" />
      <button
        type="button"
        className="share-hl-pop-btn"
        data-hl-to-mask-once
        onClick={onMaskOnce}
      >
        <Icon name="shield" size={13} />
        <span>{t("chat-exportimage.brush_mask_once")}</span>
      </button>
      <button
        type="button"
        className="share-hl-pop-btn"
        data-hl-to-block-term
        onClick={onBlockTerm}
      >
        <Icon name="shield" size={13} />
        <span>{t("chat-exportimage.brush_mask_term")}</span>
      </button>
      <span className="share-pop-sep" aria-hidden="true" />
      <button
        type="button"
        className="share-hl-pop-btn danger"
        data-hl-remove
        onClick={onRemove}
      >
        {t("chat-exportimage.remove")}
      </button>
    </div>
  );
}
