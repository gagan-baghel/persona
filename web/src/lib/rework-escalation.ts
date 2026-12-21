// Pure model and validation for the opt-in rework escalation ladder (#31963). The server owns enforcement; this
// module only shapes the editor and guards the JSON the settings UI sends. Keep it free of React so it is unit
// tested.

export type LadderAction = "retry" | "effort+" | "next" | "stay";
export type TopAction = "retry_top" | "owner";

export const LADDER_ACTIONS: LadderAction[] = ["retry", "effort+", "next", "stay"];

// The collaboration roles the editor shows. The server resolves aliases and any owner-defined handles; these are the
// built-in handles the owner's economy profile uses (daily/core/dev/fast/review/writing).
export const LADDER_TIERS = ["dev", "core", "review", "fast", "daily", "writing"] as const;
export type LadderTier = (typeof LADDER_TIERS)[number];

export const DEFAULT_LADDER: LadderAction[] = ["retry", "next", "stay"];
export const DEFAULT_EXCLUDED_KINDS: ReworkKind[] = ["external_input", "substantive_new"];
export const REWORK_KINDS = ["external_input", "substantive_new", "repeated_error", "low_roi_edge"] as const;
export type ReworkKind = (typeof REWORK_KINDS)[number];

export interface ReworkEscalationConfig {
  enabled: boolean;
  idle_failure: boolean;
  top_action: TopAction;
  excluded_kinds: ReworkKind[];
  ladders: Record<string, LadderAction[]>;
}

export function defaultConfig(): ReworkEscalationConfig {
  return {
    enabled: false,
    idle_failure: true,
    top_action: "retry_top",
    excluded_kinds: [...DEFAULT_EXCLUDED_KINDS],
    ladders: {},
  };
}

export function isAction(value: unknown): value is LadderAction {
  return typeof value === "string" && (LADDER_ACTIONS as string[]).includes(value);
}

export function isKind(value: unknown): value is ReworkKind {
  return typeof value === "string" && (REWORK_KINDS as readonly string[]).includes(value);
}

// normalizeLadder returns the ladder to send for a tier: a valid custom ladder, else the default. Empty arrays mean
// "use default" and are not sent as an override.
export function normalizeLadder(cells: unknown): LadderAction[] | null {
  if (!Array.isArray(cells) || cells.length === 0) return null;
  if (cells.length > 10 || !cells.every(isAction)) return null;
  return cells as LadderAction[];
}

// parseConfig validates a server/settings document. Invalid pieces fall back to defaults rather than throwing, so a
// partially older hub still renders; a wholly unparsable document yields the off default.
export function parseConfig(raw: unknown): ReworkEscalationConfig {
  const base = defaultConfig();
  if (!raw || typeof raw !== "object") return base;
  const r = raw as Record<string, unknown>;
  if (typeof r.enabled === "boolean") base.enabled = r.enabled;
  if (typeof r.idle_failure === "boolean") base.idle_failure = r.idle_failure;
  if (r.top_action === "owner" || r.top_action === "retry_top") base.top_action = r.top_action;
  if (Array.isArray(r.excluded_kinds)) {
    const kinds = r.excluded_kinds.filter(isKind);
    if (kinds.length > 0 || r.excluded_kinds.length === 0) base.excluded_kinds = kinds;
  }
  if (r.ladders && typeof r.ladders === "object") {
    for (const [tier, cells] of Object.entries(r.ladders as Record<string, unknown>)) {
      const norm = normalizeLadder(cells);
      if (norm) base.ladders[tier] = norm;
    }
  }
  return base;
}

// toWire strips defaults/empty ladders so the saved document is minimal and the server's own defaults apply.
export function toWire(cfg: ReworkEscalationConfig): Record<string, unknown> {
  const ladders: Record<string, LadderAction[]> = {};
  for (const [tier, cells] of Object.entries(cfg.ladders)) {
    const norm = normalizeLadder(cells);
    if (norm && norm.join("|") !== DEFAULT_LADDER.join("|")) ladders[tier] = norm;
  }
  return {
    enabled: cfg.enabled,
    idle_failure: cfg.idle_failure,
    top_action: cfg.top_action,
    excluded_kinds: cfg.excluded_kinds,
    ladders,
  };
}

// ladderFor is the effective ladder for a tier (custom or default).
export function ladderFor(cfg: ReworkEscalationConfig, tier: string): LadderAction[] {
  return cfg.ladders[tier] ?? [...DEFAULT_LADDER];
}
