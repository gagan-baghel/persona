// Semantic `--p-*` Design Token bridge for HTML cards and MCP Apps (RFC 3.4, Phase 1).
// Reads the live computed tokens on `document.documentElement` — covering Light/Dark,
// all built-in neutral tones (`tone.ts`), accent presets, and active extension themes
// (`extension-theme.ts`) — and hot-updates running frames without recreating them.

/** All 25 semantic `--p-*` tokens injected into sandboxed HTML documents. */
export const P_TOKEN_MAP = {
  "--p-page": "--page",
  "--p-canvas": "--canvas",
  "--p-surface": "--surface",
  "--p-inset": "--inset",
  "--p-hover": "--hover",
  "--p-ink": "--ink",
  "--p-ink-2": "--ink-2",
  "--p-ink-3": "--ink-3",
  "--p-border": "--line",
  "--p-border-strong": "--line-strong",
  "--p-accent": "--accent",
  "--p-accent-ink": "--accent-ink",
  "--p-accent-tint": "--accent-tint",
  "--p-green": "--green",
  "--p-green-tint": "--green-tint",
  "--p-orange": "--orange",
  "--p-orange-tint": "--orange-tint",
  "--p-red": "--red",
  "--p-red-tint": "--red-tint",
  "--p-ai": "--ai",
  "--p-ai-tint": "--ai-tint",
  "--p-font-sans": "--font-sans",
  "--p-font-mono": "--font-mono",
  "--p-radius-card": "--radius-card",
  "--p-radius-control": "--radius-control",
} as const;

export type PTokenName = keyof typeof P_TOKEN_MAP;
export type SemanticThemeTokens = Record<PTokenName, string>;

export const P_TOKEN_NAMES: readonly PTokenName[] = Object.keys(P_TOKEN_MAP) as PTokenName[];

/** The page's chart colors, slot 1 first: the series colors (the accent first, clear of the role colors), then the two
 *  hues a donut's fifth and sixth slices take (extension-ui-presentation.ts sliceColors). Read for a frame that draws its
 *  own charts (an Antigravity widget's `--chart-1…6`, agent-embed-doc.ts); they are not part of the `--p-*` set HTML
 *  cards get on every client. */
export const CHART_TOKENS = ["--series-1", "--series-2", "--series-3", "--series-4", "--hue-teal", "--hue-amber"] as const;
export type ChartToken = (typeof CHART_TOKENS)[number];

/** Safe CSS custom-property value: strips any CSS escape, URL loader, rule delimiter or HTML tag breaker. */
export function sanitizeThemeValue(raw: string): string {
  const v = raw.trim();
  if (!v || v.length > 256) return "";
  if (/[;{}<>\\]|url\s*\(|@import|expression\s*\(|javascript:/i.test(v)) return "";
  return v;
}

/** Snapshot of the page's current scheme and its `--p-*` semantic tokens (all 25 in a browser: styles.css defines every
 *  source; none outside one, where there is no page to read). */
export interface ThemeSnapshot {
  dark: boolean;
  vars: Partial<SemanticThemeTokens>;
  /** The page's chart colors (CHART_TOKENS), read with the rest; absent where there is no page to read. */
  chart?: Partial<Record<ChartToken, string>>;
}

/**
 * Reads all 25 `--p-*` semantic CSS variables from the active document (`styles.css` Light/Dark,
 * `graphite`/`dimmed`/`warm`/`midnight` tones, accent presets, and `extension-theme.ts` overrides).
 */
export function readPageThemeTokens(doc?: Document): ThemeSnapshot {
  const targetDoc = doc ?? (typeof document !== "undefined" ? document : undefined);
  const root = targetDoc?.documentElement;
  const dark = Boolean(root?.classList.contains("dark"));
  const vars: Partial<SemanticThemeTokens> = {};
  const chart: Partial<Record<ChartToken, string>> = {};
  if (!root || typeof getComputedStyle !== "function") return { dark, vars, chart };
  const computed = getComputedStyle(root);
  const read = (cssVar: string) => sanitizeThemeValue(root.style.getPropertyValue(cssVar)) || sanitizeThemeValue(computed.getPropertyValue(cssVar));
  for (const pName of P_TOKEN_NAMES) {
    const value = read(P_TOKEN_MAP[pName]);
    if (value) vars[pName] = value;
  }
  for (const token of CHART_TOKENS) {
    const value = read(token);
    if (value) chart[token] = value;
  }
  return { dark, vars, chart };
}

/** Builds the inline `:root{...}` CSS declaration block for `frameShell` and native Tier 1 / Lane 2B documents. */
export function serializeThemeVarsCss(dark: boolean, vars?: Readonly<Record<string, string>>): string {
  // A sandboxed frame cannot read the page's custom properties, so it gets their values: the page's own, read now, under
  // what the caller passed. A frame built without a theme still draws in the app's colors.
  const merged: Record<string, string> = { ...readPageThemeTokens().vars };
  if (vars) {
    for (const [k, raw] of Object.entries(vars)) {
      if (!/^--p-[a-z0-9-]+$/.test(k)) continue;
      const clean = sanitizeThemeValue(String(raw ?? ""));
      if (clean) merged[k] = clean;
    }
  }
  const decls = [`color-scheme:${dark ? "dark" : "light"}`];
  for (const [k, v] of Object.entries(merged)) {
    decls.push(`${k}:${v}`);
  }
  return `:root{${decls.join(";")}}`;
}

/**
 * Observes live theme / tone / accent / extension-theme changes on `document.documentElement`
 * and invokes `onChange` whenever the serialized snapshot (its `--p-*` values and chart colors) changes.
 */
export function observePageThemeTokens(onChange: (snap: ThemeSnapshot) => void, doc?: Document): () => void {
  const targetDoc = doc ?? (typeof document !== "undefined" ? document : undefined);
  const root = targetDoc?.documentElement;
  if (!root || typeof window === "undefined") return () => {};

  let lastKey = "";
  const emit = () => {
    const snap = readPageThemeTokens(targetDoc);
    const key = `${snap.dark ? "d" : "l"}:${JSON.stringify(snap.vars)}:${JSON.stringify(snap.chart ?? {})}`;
    if (key === lastKey) return;
    lastKey = key;
    onChange(snap);
  };
  emit();

  let mo: MutationObserver | undefined;
  if (typeof MutationObserver === "function") {
    mo = new MutationObserver(() => emit());
    mo.observe(root, {
      attributes: true,
      attributeFilter: ["class", "style", "data-light-theme", "data-dark-theme", "data-accent", "data-extension-theme", "data-text-size"],
    });
  }
  const media = typeof window.matchMedia === "function" ? window.matchMedia("(prefers-color-scheme: dark)") : null;
  const onMedia = () => emit();
  media?.addEventListener?.("change", onMedia);
  const onStorage = () => emit();
  window.addEventListener("storage", onStorage);
  return () => {
    mo?.disconnect();
    media?.removeEventListener?.("change", onMedia);
    window.removeEventListener("storage", onStorage);
  };
}
