// Adapt the selected Assistant's agents_highlights Labs setting to the Labs form (#18803, #18807).
import { t } from "../i18n";
import { api, ApiError } from "./api";
import { MANAGER_HEADER, sameManager, shownManager } from "./manager-choice";
import { onHubEvent, patchAssistant } from "./store";
import type { AssistantInfo, FeatureDecision } from "./types";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource } from "./configuration/contract";

const field = "agents_highlights";
type Settings = {
  manager?: string;
  agents_highlights?: boolean;
  settings_revision?: string;
  features?: FeatureDecision[];
  feature_channel_changes?: AssistantInfo["feature_channel_changes"];
};

function document(manager: string, state: Settings, saved = false): ConfigurationDocument {
  if (state.manager !== manager) throw new ConfigurationError("configuration_unavailable");
  const supported = typeof state.agents_highlights === "boolean";
  return {
    schema_version: CONFIGURATION_VERSION,
    id: "assistant-agents-highlights",
    revision: String(state.agents_highlights),
    title: t("settings-labs.area_agents"),
    groups: [{
      id: "agents-highlights",
      title: t("settings-labs.trial"),
      fields: [{
        id: field,
        kind: "toggle",
        default: false,
        title: t("settings-labs.agents_highlights_title"),
        description: t("settings-labs.agents_highlights_hint"),
        ...(!supported && { read_only: true, disabled_reason: t("settings-labs.agents_highlights_unsupported") }),
        details: [
          { title: t("settings-labs.scope"), description: t("settings-labs.agents_highlights_scope") },
          { title: t("settings-labs.activation"), description: t("settings-labs.agents_highlights_activation") },
          { title: t("settings-labs.rollback"), description: t("settings-labs.agents_highlights_rollback") },
        ],
      }],
    }],
    values: { [field]: state.agents_highlights === true },
    ...(saved && { notices: { [field]: { kind: "info", message: t("settings-labs.agents_highlights_saved") } } }),
  };
}

export function agentsHighlightsLabsSource(manager: string): ConfigurationSource {
  const headers = { [MANAGER_HEADER]: manager };
  return {
    key: `labs:assistant-agents-highlights:${manager}`,
    subscribe: (changed) => onHubEvent("assistant_settings", (event) => {
      if (event.manager === manager) changed();
    }),
    read: async (signal) => document(manager, await api<Settings>("/assistant", { headers, signal })),
    update: async (update, signal) => {
      const expected = update.revision === "true";
      const refused = checkUpdate(document(manager, { manager, agents_highlights: expected }), update);
      if (refused) throw refused;
      const value = update.reset?.includes(field) ? false : update.changes?.[field];
      try {
        const state = await api<Settings>("/assistant", {
          method: "PUT",
          headers,
          signal,
          json: { agents_highlights: value, expected_agents_highlights: expected },
        });
        if (state.agents_highlights !== value) throw new ConfigurationError("configuration_unavailable");
        if (sameManager(manager, shownManager())) {
          patchAssistant({
            agents_highlights: state.agents_highlights === true,
            ...(state.settings_revision && { settings_revision: state.settings_revision }),
            ...(state.features && { features: state.features, feature_channel_changes: state.feature_channel_changes }),
          });
        }
        return document(manager, state, true);
      } catch (e) {
        if (e instanceof ApiError) throw ConfigurationError.fromBody(e.body, e.status);
        throw e;
      }
    },
  };
}
