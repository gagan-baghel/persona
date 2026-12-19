// Persistent browser-local preferences for the Share-Image Studio (#26357).
// Session-only state (includeQuestion, expandEdges, highlights, manualTerms, exemptIds, undo/redo) lives in React state
// and resets cleanly each time the Studio opens.
import { removeStoredValue, storedValue, storeValue } from "../../lib/compatibility";
import { SHARE_REDACT_TERMS_KEY, type RedactMode } from "../../lib/share-redact";

export type ShareWidthPreset = "mobile" | "standard" | "wide";
/** Legacy two-option width mode kept for backward-compatible localStorage migration. */
export type ShareWidthMode = "narrow" | "wide";
export type ShareThemeMode = "auto" | "light" | "dark";

export const MIN_SHARE_WIDTH = 320;
export const DEFAULT_SHARE_WIDTH = 390;
export const SHARE_WIDTH_SLIDER_MIN = 320;
export const SHARE_WIDTH_SLIDER_MAX = 1200;

export const SHARE_WIDTH_PRESETS: Record<ShareWidthPreset, number> = {
  mobile: 390,
  standard: 640,
  wide: 840,
};

/** Clamps a card width to the safe lower bound (`>= 320px`) with no artificial upper cap. */
export function clampShareWidth(width: number, fallback = DEFAULT_SHARE_WIDTH): number {
  if (!Number.isFinite(width)) return fallback;
  return Math.max(MIN_SHARE_WIDTH, Math.round(width));
}
export type ShareSurface = "plain" | "mist" | "paper" | "aurora";
export type SharePagingMode = "auto" | "single";
export type ShareFooterLayout = "left" | "outer" | "center" | "split";
export type ShareWatermarkStyle = "tiled" | "center" | "corner" | "ribbon";
export type ShareWatermarkStrength = "soft" | "strong";
export type ShareBrushMode = "highlight" | "mask-once" | "mask-term" | "delete";
export type ShareHighlightColor = "amber" | "mint" | "sky" | "rose" | "violet";
export type ShareHighlightStyle = "fill" | "underline" | "wave";

export interface ShareHighlight {
  text: string;
  color: ShareHighlightColor;
  style: ShareHighlightStyle;
}

export interface ShareRedactToggleCategories {
  secrets: boolean;
  pii: boolean;
  networkPaths: boolean;
}

export interface ShareStudioPrefs {
  heading: boolean;
  footer: boolean;
  footerNote: string;
  footerLayout: ShareFooterLayout;
  mode: RedactMode;
  categories: ShareRedactToggleCategories;
  anonSender: boolean;
  watermark: boolean;
  watermarkText: string;
  watermarkStyle: ShareWatermarkStyle;
  watermarkStrength: ShareWatermarkStrength;
  surface: ShareSurface;
  themeMode: ShareThemeMode;
  canvasWidth: number;
  paging: SharePagingMode;
  hlColor: ShareHighlightColor;
  hlStyle: ShareHighlightStyle;
  rememberTerms: boolean;
}

export const SHARE_IMAGE_PREFS_KEY = "persona.shareImage.prefs";

export const DEFAULT_SHARE_PREFS: ShareStudioPrefs = {
  heading: true,
  footer: true,
  footerNote: "",
  footerLayout: "left",
  mode: "redact",
  categories: { secrets: true, pii: true, networkPaths: true },
  anonSender: false,
  watermark: false,
  watermarkText: "",
  watermarkStyle: "tiled",
  watermarkStrength: "soft",
  surface: "mist",
  themeMode: "auto",
  canvasWidth: DEFAULT_SHARE_WIDTH,
  paging: "auto",
  hlColor: "amber",
  hlStyle: "fill",
  rememberTerms: true,
};

const MODES = new Set<RedactMode>(["off", "redact", "mask-solid", "mask-mosaic"]);
const SURFACES = new Set<ShareSurface>(["plain", "mist", "paper", "aurora"]);
const THEMES = new Set<ShareThemeMode>(["auto", "light", "dark"]);
const PAGINGS = new Set<SharePagingMode>(["auto", "single"]);
const FOOTER_LAYOUTS = new Set<ShareFooterLayout>(["left", "outer", "center", "split"]);
const WM_STYLES = new Set<ShareWatermarkStyle>(["tiled", "center", "corner", "ribbon"]);
const WM_STRENGTHS = new Set<ShareWatermarkStrength>(["soft", "strong"]);
const HL_COLORS = new Set<ShareHighlightColor>(["amber", "mint", "sky", "rose", "violet"]);
const HL_STYLES = new Set<ShareHighlightStyle>(["fill", "underline", "wave"]);

function cloneDefaultPrefs(): ShareStudioPrefs {
  return {
    ...DEFAULT_SHARE_PREFS,
    categories: { ...DEFAULT_SHARE_PREFS.categories },
  };
}

function asBool(value: unknown, fallback: boolean): boolean {
  return typeof value === "boolean" ? value : fallback;
}

function asString(value: unknown, fallback: string, maxLen: number): string {
  return typeof value === "string" ? value.slice(0, maxLen) : fallback;
}

function asEnum<T extends string>(value: unknown, allowed: ReadonlySet<T>, fallback: T): T {
  return typeof value === "string" && allowed.has(value as T) ? (value as T) : fallback;
}

function resolveCanvasWidth(obj: Record<string, unknown>, fallback: number): number {
  if (typeof obj.canvasWidth === "number" && Number.isFinite(obj.canvasWidth) && obj.canvasWidth > 0) {
    return clampShareWidth(obj.canvasWidth, fallback);
  }
  if (obj.widthMode === "wide") return SHARE_WIDTH_PRESETS.standard;
  if (obj.widthMode === "narrow") return SHARE_WIDTH_PRESETS.mobile;
  return fallback;
}

export function loadSharePrefs(store?: Storage): ShareStudioPrefs {
  const base = cloneDefaultPrefs();
  let raw: string | null = null;
  try {
    raw = storedValue(SHARE_IMAGE_PREFS_KEY, store);
  } catch {
    return base;
  }
  if (!raw) return base;
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return base;
    const obj = parsed as Record<string, unknown>;
    const cats = obj.categories && typeof obj.categories === "object" && !Array.isArray(obj.categories)
      ? (obj.categories as Record<string, unknown>)
      : {};
    return {
      heading: asBool(obj.heading, base.heading),
      footer: asBool(obj.footer, base.footer),
      footerNote: asString(obj.footerNote, base.footerNote, 64),
      footerLayout: asEnum(obj.footerLayout, FOOTER_LAYOUTS, base.footerLayout),
      mode: asEnum(obj.mode, MODES, base.mode),
      categories: {
        secrets: asBool(cats.secrets, base.categories.secrets),
        pii: asBool(cats.pii, base.categories.pii),
        networkPaths: asBool(cats.networkPaths, base.categories.networkPaths),
      },
      anonSender: asBool(obj.anonSender, base.anonSender),
      watermark: asBool(obj.watermark, base.watermark),
      watermarkText: asString(obj.watermarkText, base.watermarkText, 48),
      watermarkStyle: asEnum(obj.watermarkStyle, WM_STYLES, base.watermarkStyle),
      watermarkStrength: asEnum(obj.watermarkStrength, WM_STRENGTHS, base.watermarkStrength),
      surface: asEnum(obj.surface, SURFACES, base.surface),
      themeMode: asEnum(obj.themeMode, THEMES, base.themeMode),
      canvasWidth: resolveCanvasWidth(obj, base.canvasWidth),
      paging: asEnum(obj.paging, PAGINGS, base.paging),
      hlColor: asEnum(obj.hlColor, HL_COLORS, base.hlColor),
      hlStyle: asEnum(obj.hlStyle, HL_STYLES, base.hlStyle),
      rememberTerms: asBool(obj.rememberTerms, base.rememberTerms),
    };
  } catch {
    return base;
  }
}

export function saveSharePrefs(prefs: ShareStudioPrefs, store?: Storage): void {
  try {
    storeValue(SHARE_IMAGE_PREFS_KEY, JSON.stringify(prefs), store);
  } catch {
    // Storage may be full or blocked in private browsing; keep working in-memory.
  }
}

export function clearSharePrefs(store?: Storage): void {
  try {
    removeStoredValue(SHARE_IMAGE_PREFS_KEY, store);
  } catch {
    // Ignore storage errors on reset.
  }
}

export function clearSavedRedactTerms(store?: Storage): void {
  try {
    removeStoredValue(SHARE_REDACT_TERMS_KEY, store);
  } catch {
    // Ignore storage errors when opting out of local persistence.
  }
}
