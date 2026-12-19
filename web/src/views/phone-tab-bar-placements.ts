// Pure runtime projection for `core/navigation.mobile-tab-bar` (#28869 Phase 3-a3).
// Assistant, Agents, and Settings remain host-protected and always reachable; optional tabs
// (`core/navigation.phone-messages`, `core/navigation.phone-external-chats`) honor `web:compact` visibility, order, and Limit (default 4).
import type { PublicPlacements } from "../lib/ui-placements-client";
import { projectUIPlacements, scopeLayers, webUIPlacementScope } from "../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../lib/ui-placements-wire";

export const MOBILE_TAB_BAR_REGION = "core/navigation.mobile-tab-bar" satisfies WebUIPlacementRegionID;

export const PHONE_MESSAGES_TAB = "core/navigation.phone-messages" satisfies WebUIPlacementEntryID;
export const PHONE_EXTERNAL_CHATS_TAB = "core/navigation.phone-external-chats" satisfies WebUIPlacementEntryID;

export const mobileTabBarPlacementBinding = {
  region: MOBILE_TAB_BAR_REGION,
  entries: {
    [PHONE_MESSAGES_TAB]: { defaultVisibility: "hidden" as UIPlacementVisibility },
    [PHONE_EXTERNAL_CHATS_TAB]: { defaultVisibility: "pinned" as UIPlacementVisibility },
  },
} as const;

export type OptionalPhoneTab = "messages" | "external";

/** Assistant, Agents, and Settings are host-protected tabs that always occupy 3 slots. */
export const PROTECTED_PHONE_TAB_COUNT = 3;

export interface ProjectedMobileTabBar {
  /** Optional tabs to render between Agents and Settings, in projected order and capped by Limit. */
  optionalTabs: readonly OptionalPhoneTab[];
  /** Whether `/messages` is treated as a primary phone tab destination by `phoneTabOf`. */
  allowMessagesRoute: boolean;
  /** Raw projected region limit when provided. */
  limit?: number;
}

export function projectMobileTabBar(
  placements: PublicPlacements | undefined,
  options: {
    hasExternal: boolean;
    legacyMessagesHome: boolean;
    activeOptionalTab?: OptionalPhoneTab;
  },
): ProjectedMobileTabBar {
  const { hasExternal, legacyMessagesHome, activeOptionalTab } = options;
  if (!placements) {
    const optionalTabs: OptionalPhoneTab[] = [];
    if (legacyMessagesHome) optionalTabs.push("messages");
    if (hasExternal || activeOptionalTab === "external") optionalTabs.push("external");
    return { optionalTabs, allowMessagesRoute: legacyMessagesHome };
  }

  const scope = webUIPlacementScope("compact");
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    scope,
  ).find((item) => item.region_id === MOBILE_TAB_BAR_REGION);

  if (!bucket) {
    const optionalTabs: OptionalPhoneTab[] = [];
    if (legacyMessagesHome) optionalTabs.push("messages");
    if (hasExternal || activeOptionalTab === "external") optionalTabs.push("external");
    return { optionalTabs, allowMessagesRoute: legacyMessagesHome };
  }

  const layers = scopeLayers(scope);
  const hasMessagesOverride = placements.layout.overrides.some(
    (b) =>
      b.region_id === MOBILE_TAB_BAR_REGION &&
      layers.includes(b.scope) &&
      (b.entries ?? []).some((e) => e.id === PHONE_MESSAGES_TAB && e.visibility !== undefined),
  );

  const candidates: OptionalPhoneTab[] = [];
  let messagesEligible = false;

  for (const entry of bucket.entries ?? []) {
    if (!entry.binding?.hosts.includes("web")) continue;
    if (entry.id === PHONE_MESSAGES_TAB) {
      const enabled = entry.visibility === "pinned" || (!hasMessagesOverride && legacyMessagesHome);
      if (enabled) {
        messagesEligible = true;
        candidates.push("messages");
      }
    } else if (entry.id === PHONE_EXTERNAL_CHATS_TAB) {
      if (entry.visibility === "pinned" && hasExternal) {
        candidates.push("external");
      }
    }
  }

  const maxOptional =
    bucket.limit !== undefined && bucket.limit > 0
      ? Math.max(0, bucket.limit - PROTECTED_PHONE_TAB_COUNT)
      : Number.MAX_SAFE_INTEGER;
  const optionalTabs = candidates.slice(0, maxOptional);

  // Keep the current destination visible even when its source has gone or limit tightened while on that route.
  if (activeOptionalTab && !optionalTabs.includes(activeOptionalTab)) {
    if (activeOptionalTab === "external" || (activeOptionalTab === "messages" && (messagesEligible || legacyMessagesHome))) {
      optionalTabs.push(activeOptionalTab);
    }
  }

  return {
    optionalTabs,
    allowMessagesRoute: optionalTabs.includes("messages") || (messagesEligible && maxOptional > 0),
    limit: bucket.limit,
  };
}
