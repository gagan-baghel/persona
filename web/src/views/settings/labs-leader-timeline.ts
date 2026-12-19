// Settings › Labs reversible entry for direction leader timeline controls (#33369).
// Directly reads and patches the canonical `core/conversation.leader-timeline` UI placement
// under `core/conversation.chrome` so Labs and Interface Layout share one source of truth.
import { t } from "../../i18n";
import {
  CONVERSATION_CHROME_REGION,
  CONVERSATION_LEADER_TIMELINE,
  projectConversationChrome,
} from "../chat/conversation-chrome-placements";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource } from "../../lib/configuration/contract";
import {
  patchPublicUIPlacements,
  publicPlacementsReadOnly,
  publicPlacementsSnapshot,
  subscribePublicUIPlacements,
  type PublicPlacements,
} from "../../lib/ui-placements-client";
import type { UIPlacementEdit } from "../../lib/ui-placements-edits";
import { effectiveUIPlacements } from "../../lib/ui-placements-effective";
import { scopeLayers, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import { uIPlacementID, uIPlacementRegionID, type UIPlacementScope } from "../../lib/ui-placements-wire";
import { PHONE } from "../../lib/viewport";

export const LEADER_TIMELINE_LABS_ID = "leader-timeline";
const FIELD = "enabled";

function currentFormFactor(): UIPlacementFormFactor {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return "regular";
  return window.matchMedia(PHONE).matches ? "compact" : "regular";
}

function hasLiveEntry(snapshot: PublicPlacements, scope: UIPlacementScope): boolean {
  const bucket = effectiveUIPlacements(snapshot, scope).find((item) => item.region_id === CONVERSATION_CHROME_REGION);
  return Boolean(bucket?.entries?.some((entry) => entry.id === CONVERSATION_LEADER_TIMELINE && entry.binding?.hosts.includes("web")));
}

function isPlacementSupported(snapshot: PublicPlacements | undefined, scope: UIPlacementScope): boolean {
  if (!snapshot) return false;
  if (hasLiveEntry(snapshot, scope)) return true;
  const layers = new Set(scopeLayers(scope));
  return snapshot.recommendation.baseline.some(
    (bucket) =>
      bucket.region_id === CONVERSATION_CHROME_REGION &&
      layers.has(bucket.scope) &&
      bucket.entries?.some((entry) => entry.id === CONVERSATION_LEADER_TIMELINE && entry.binding?.hosts.includes("web")),
  );
}

function revisionOf(layoutRevision: string, scope: UIPlacementScope, enabled: boolean, writable: boolean): string {
  return `${layoutRevision}:${scope}:${enabled ? "1" : "0"}:${writable ? "rw" : "ro"}`;
}

function renderDocument(opts: {
  enabled: boolean;
  revision: string;
  writable: boolean;
  disabledReason?: string;
}): ConfigurationDocument {
  return {
    schema_version: CONFIGURATION_VERSION,
    id: LEADER_TIMELINE_LABS_ID,
    revision: opts.revision,
    title: t("settings-labs.leader_timeline_area"),
    groups: [{
      id: LEADER_TIMELINE_LABS_ID,
      title: t("settings-labs.trial"),
      fields: [{
        id: FIELD,
        kind: "toggle",
        default: false,
        title: t("settings-labs.leader_timeline_title"),
        description: t("settings-labs.leader_timeline_hint"),
        ...(!opts.writable && { read_only: true, disabled_reason: opts.disabledReason }),
        details: [
          { title: t("settings-labs.scope"), description: t("settings-labs.leader_timeline_scope") },
          { title: t("settings-labs.activation"), description: t("settings-labs.leader_timeline_activation") },
          { title: t("settings-labs.rollback"), description: t("settings-labs.leader_timeline_rollback") },
        ],
      }],
    }],
    values: { [FIELD]: opts.enabled },
  };
}

function currentDocument(): ConfigurationDocument {
  const formFactor = currentFormFactor();
  const scope = webUIPlacementScope(formFactor);
  const snapshot = publicPlacementsSnapshot();
  const readOnly = publicPlacementsReadOnly();
  const enabled = projectConversationChrome(snapshot, formFactor).showLeaderTimeline;
  const supported = isPlacementSupported(snapshot, scope);
  const writable = Boolean(snapshot && !readOnly && supported);

  if (!snapshot) {
    return renderDocument({
      enabled: false,
      revision: `unavailable:${scope}:${readOnly ?? "not_ready"}`,
      writable: false,
      disabledReason: t(readOnly === "unsupported" ? "settings-labs.leader_timeline_unsupported" : "settings-labs.leader_timeline_loading"),
    });
  }

  return renderDocument({
    enabled,
    revision: revisionOf(snapshot.layout.revision, scope, enabled, writable),
    writable,
    disabledReason: writable
      ? undefined
      : t(!supported || readOnly === "unsupported" ? "settings-labs.leader_timeline_unsupported" : "settings-labs.leader_timeline_loading"),
  });
}

function subscribe(listener: () => void): () => void {
  const stopPlacements = subscribePublicUIPlacements(listener);
  const mq = typeof window !== "undefined" && typeof window.matchMedia === "function" ? window.matchMedia(PHONE) : null;
  const onMedia = () => listener();
  mq?.addEventListener?.("change", onMedia);
  return () => {
    stopPlacements();
    mq?.removeEventListener?.("change", onMedia);
  };
}

export function leaderTimelineLabsSource(): ConfigurationSource {
  return {
    key: `labs:${LEADER_TIMELINE_LABS_ID}`,
    read: async () => currentDocument(),
    update: async (update) => {
      const formFactor = currentFormFactor();
      const scope = webUIPlacementScope(formFactor);
      const snapshot = publicPlacementsSnapshot();
      const readOnly = publicPlacementsReadOnly();
      const doc = currentDocument();
      const refused = checkUpdate(doc, update);
      if (refused) throw refused;
      if (!snapshot || readOnly || !isPlacementSupported(snapshot, scope)) {
        throw new ConfigurationError("configuration_unavailable");
      }

      const next = !update.reset?.includes(FIELD) && update.changes?.[FIELD] === true;
      const target = {
        region_id: uIPlacementRegionID(CONVERSATION_CHROME_REGION),
        id: uIPlacementID(CONVERSATION_LEADER_TIMELINE),
      };
      const setOp: UIPlacementEdit = {
        op: "set_visibility",
        target,
        visibility: next ? "pinned" : "hidden",
      };
      const operations: readonly UIPlacementEdit[] = hasLiveEntry(snapshot, scope)
        ? [setOp]
        : [
            {
              op: "adopt_recommendation",
              revision: snapshot.layout.revision,
              recommendation_digest: snapshot.recommendation.digest,
              confirmed: [{ target, leaf: "binding" }],
            },
            setOp,
          ];

      const result = await patchPublicUIPlacements({ base: snapshot, formFactor, operations });
      if (result.status === "saved") {
        return renderDocument({
          enabled: next,
          revision: revisionOf(result.revision, scope, next, true),
          writable: true,
        });
      }
      if (result.status === "conflict" && result.reason !== "outcome_unknown") {
        throw new ConfigurationError("configuration_conflict");
      }
      throw new ConfigurationError("configuration_unavailable");
    },
    subscribe,
  };
}
