// Settings › Labs adapter for more legible chat work rows (#30031).
// Wired to GET/PUT /api/v1/assistant with the compare-and-swap `expected_readable_work_rows` field.
import { t } from "../i18n";
import { api, ApiError, credentialOwner } from "./api";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource } from "./configuration/contract";
import { MANAGER_HEADER, sameManager, shownManager } from "./manager-choice";
import { onHubEvent, patchAssistant } from "./store";
import type { AssistantInfo } from "./types";

const field = "readable_work_rows";
const id = "assistant-readable-work-rows";
type Settings = Pick<AssistantInfo, "manager" | "readable_work_rows" | "settings_revision">;

function document(manager: string, state: Settings, saved = false): ConfigurationDocument {
  if (state.manager !== manager) throw new ConfigurationError("configuration_unavailable");
  const supported = typeof state.readable_work_rows === "boolean";
  return {
    schema_version: CONFIGURATION_VERSION,
    id,
    revision: supported ? String(state.readable_work_rows) : "unsupported",
    title: t("settings-labs.work_area"),
    groups: [{
      id: "readable-work-rows",
      title: t("settings-labs.trial"),
      fields: [{
        id: field,
        kind: "toggle",
        default: false,
        title: t("settings-labs.readable_work_rows_title"),
        description: t("settings-labs.readable_work_rows_hint"),
        ...(!supported && { read_only: true, disabled_reason: t("settings-labs.readable_work_rows_unsupported") }),
        details: [
          { title: t("settings-labs.scope"), description: t("settings-labs.readable_work_rows_scope") },
          { title: t("settings-labs.activation"), description: t("settings-labs.readable_work_rows_activation") },
          { title: t("settings-labs.rollback"), description: t("settings-labs.readable_work_rows_rollback") },
        ],
      }],
    }],
    values: { [field]: state.readable_work_rows === true },
    ...(saved && { notices: { [field]: { kind: "info", message: t("settings-labs.readable_work_rows_saved") } } }),
  };
}

export function readableWorkRowsLabsSource(manager: string): ConfigurationSource {
  const headers = { [MANAGER_HEADER]: manager };
  return {
    key: `labs:${id}:${manager}`,
    subscribe: (changed) => onHubEvent("assistant_settings", (event) => {
      if (event.manager === manager) changed();
    }),
    read: async (signal) => document(manager, await api<Settings>("/assistant", { headers, signal })),
    update: async (update, signal) => {
      const expected = update.revision === "true" ? true : update.revision === "false" ? false : undefined;
      const refused = checkUpdate(document(manager, { manager, readable_work_rows: expected }), update);
      if (refused) throw refused;
      const enabled = !update.reset?.includes(field) && update.changes?.[field] === true;
      const owner = credentialOwner();
      try {
        const state = await api<Settings>("/assistant", {
          method: "PUT",
          headers,
          signal,
          json: { readable_work_rows: enabled, expected_readable_work_rows: expected },
        });
        if (state.readable_work_rows !== enabled) throw new ConfigurationError("configuration_unavailable");
        const result = document(manager, state, true);
        if (!signal?.aborted && owner === credentialOwner() && sameManager(manager, shownManager())) {
          patchAssistant({ readable_work_rows: enabled, ...(state.settings_revision && { settings_revision: state.settings_revision }) });
        }
        return result;
      } catch (error) {
        if (error instanceof ApiError) throw ConfigurationError.fromBody(error.body, error.status);
        throw error;
      }
    },
  };
}
