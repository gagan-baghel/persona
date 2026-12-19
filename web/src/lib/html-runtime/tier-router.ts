// 3-Tier HTML execution & sensitivity router (RFC 1.2, 3.3, 5.2; ADR-2, ADR-3).
// Enforces fail-closed data-sensitivity routing and Desktop Tier 1 verification.
import { getDesktopHtmlSandbox, type DesktopHtmlSandbox } from "./native-frame";
import type { ViewDisplayMode, ViewSensitivity } from "../extension-wire";

export type ExecutionLane = "tier1" | "lane2a" | "lane2b" | "lane2c";
export type HtmlDisplayMode = "inline" | "side_panel" | "fullscreen";

export interface PersonaHostCapability {
  readonly bridgeVersion: "1.1";
  readonly displayModes: readonly HtmlDisplayMode[];
  readonly tier: ExecutionLane;
  readonly mcpAppsReady: boolean;
}

export interface LaneResolutionInput {
  /** `window.personaDesktop?.htmlSandbox` when running inside Electron Desktop. */
  desktopSandbox?: Partial<DesktopHtmlSandbox> | null;
  /** Optional cross-origin sandbox host. It does not activate Lane 2C while no production HTML payload transport exists. */
  sandboxOrigin?: string;
  /** Current page origin (defaults to `window.location.origin`), reserved for a future transported MCP resolver. */
  pageOrigin?: string;
  /** Context/card sensitivity classification. Absent or unknown fails closed to `"sensitive"`. */
  sensitivity?: ViewSensitivity | string;
  /** Settings › Labs `visual_answers_lane2b` toggle (default false). */
  lane2bLabEnabled?: boolean;
  /** Explicit per-card user click ("Run in native sandbox") for a non-sensitive card. */
  userApprovedLane2b?: boolean;
}

export interface LaneResolution {
  /** Lane 2C is excluded until a production MCP caller supplies an HTML payload transport. */
  lane: Exclude<ExecutionLane, "lane2c">;
  reason:
    | "desktop_tier1_verified"
    | "non_sensitive_lane2b_lab"
    | "non_sensitive_lane2b_user"
    | "sensitive_locked_lane2a"
    | "default_lane2a";
  /** True when the user may explicitly opt this single non-sensitive card into Lane 2B. */
  canOfferLane2bUpgrade: boolean;
  /** True when the card is explicitly non-sensitive (safe to unlock Lane 2B). */
  nonSensitive: boolean;
}

/** Narrow viewport breakpoint matching Tailwind `lg` (1024px): below this, `side_panel` falls back to `fullscreen`. */
export const SIDE_PANEL_MIN_WIDTH = 1024;

/** Checks whether the Electron Desktop Tier 1 native HTML sandbox bridge is present and verified. */
export function isVerifiedDesktopTier1(sandbox?: Partial<DesktopHtmlSandbox> | null): sandbox is DesktopHtmlSandbox {
  const s = sandbox !== undefined ? sandbox : getDesktopHtmlSandbox();
  return Boolean(s && s.mode === "electron-webrequest" && s.verified === true);
}

/**
 * Validates that an advertised `hello.sandbox_origin` is a well-formed HTTP(S) origin
 * strictly distinct from the current page's origin (required by SEP-1865 Lane 2C).
 */
export function isValidCrossOriginSandbox(sandboxOrigin: string | undefined, pageOrigin?: string): string | null {
  const raw = (sandboxOrigin ?? "").trim();
  if (!raw) return null;
  try {
    const parsed = new URL(raw);
    if (parsed.protocol !== "https:" && parsed.protocol !== "http:") return null;
    if (parsed.username || parsed.password) return null;
    if (parsed.pathname !== "/" || parsed.search || parsed.hash) return null;
    const current = pageOrigin ?? (typeof window !== "undefined" ? window.location.origin : "");
    if (current && parsed.origin === current) return null;
    return parsed.origin;
  } catch {
    return null;
  }
}

/**
 * Resolves the execution lane for an assistant HTML card. MCP resources with Lane 2C transport need a separate
 * transport-owning caller; none exists in production today.
 *
 * Security invariants:
 * - Verified Electron Desktop always runs in Tier 1 (OS/Chromium webRequest + will-frame-navigate isolation).
 * - Unverified Desktop or plain Web browser never enters Tier 1.
 * - `sensitive` or unspecified/unclassified sensitivity is strictly locked to Lane 2A on pure Web (never Lane 2B).
 * - `non_sensitive` enters Lane 2B when `visual_answers_lane2b` Lab is enabled or on explicit per-card user click.
 * - Lane 2C is currently unavailable here: no production MCP resource caller has HTML payload transport.
 *   `sandbox_origin` never overrides the sensitivity guard or changes an assistant HTML card away from Lane 2A/2B.
 *   A future non-sensitive MCP resource needs a transport-owning execution path before it can select Lane 2C.
 */
export function resolveHtmlExecutionLane(input: LaneResolutionInput): LaneResolution {
  const nonSensitive = input.sensitivity === "non_sensitive";

  if (isVerifiedDesktopTier1(input.desktopSandbox)) {
    return {
      lane: "tier1",
      reason: "desktop_tier1_verified",
      canOfferLane2bUpgrade: false,
      nonSensitive,
    };
  }

  if (!nonSensitive) {
    return {
      lane: "lane2a",
      reason: "sensitive_locked_lane2a",
      canOfferLane2bUpgrade: false,
      nonSensitive: false,
    };
  }

  if (input.lane2bLabEnabled) {
    return {
      lane: "lane2b",
      reason: "non_sensitive_lane2b_lab",
      canOfferLane2bUpgrade: false,
      nonSensitive: true,
    };
  }

  if (input.userApprovedLane2b) {
    return {
      lane: "lane2b",
      reason: "non_sensitive_lane2b_user",
      canOfferLane2bUpgrade: false,
      nonSensitive: true,
    };
  }

  return {
    lane: "lane2a",
    reason: "default_lane2a",
    canOfferLane2bUpgrade: true,
    nonSensitive: true,
  };
}

/** Normalizes `View.display_mode` or a requested SEP-1865 display mode to a supported mode. */
export function normalizeDisplayMode(raw?: ViewDisplayMode | string | null): HtmlDisplayMode {
  if (raw === "fullscreen") return "fullscreen";
  if (raw === "side_panel" || raw === "pip") return "side_panel";
  return "inline";
}

/** Resolves the effective display mode, falling back `side_panel` to `fullscreen` on narrow screens. */
export function effectiveDisplayMode(requested: HtmlDisplayMode, viewportWidth?: number): HtmlDisplayMode {
  if (requested !== "side_panel") return requested;
  const w = viewportWidth ?? (typeof window !== "undefined" ? window.innerWidth : SIDE_PANEL_MIN_WIDTH);
  return w < SIDE_PANEL_MIN_WIDTH ? "fullscreen" : "side_panel";
}

/** Constructs the read-only `window.persona.host` v1.1 capability object (RFC 3.7). */
export function buildPersonaHostCapability(tier: ExecutionLane, mcpAppsReady = tier !== "lane2a"): PersonaHostCapability {
  return Object.freeze({
    bridgeVersion: "1.1" as const,
    displayModes: Object.freeze(["inline", "side_panel", "fullscreen"] as const),
    tier,
    mcpAppsReady,
  });
}
