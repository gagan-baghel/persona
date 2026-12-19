// The covered-by task trial (#31238): let a supervisor register remaining work as carried by another running task.
// Same compare-and-swap shape as the other assistant Labs sources; default off.
import { t } from "../i18n";
import { api, ApiError, credentialOwner } from "./api";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource } from "./configuration/contract";
import { MANAGER_HEADER, sameManager, shownManager } from "./manager-choice";
import { onHubEvent, patchAssistant } from "./store";
import type { AssistantInfo } from "./types";

const field = "covered_by_task";
const id = "assistant-covered-by-task";
type Settings = Pick<AssistantInfo, "manager" | "covered_by_task" | "settings_revision">;

function document(manager: string, state: Settings, saved = false): ConfigurationDocument {
  if (state.manager !== manager) throw new ConfigurationError("configuration_unavailable");
  const supported = typeof state.covered_by_task === "boolean";
  return {
    schema_version: CONFIGURATION_VERSION,
    id,
    revision: supported ? String(state.covered_by_task) : "unsupported",
    title: t("settings-labs.work_area"),
    groups: [{ id: "covered-by-task", title: t("settings-labs.trial"), fields: [{
      id: field, kind: "toggle", default: false,
      title: t("settings-labs.covered_by_task_title"), description: t("settings-labs.covered_by_task_hint"),
      ...(!supported && { read_only: true, disabled_reason: t("settings-labs.collaboration_roles_unsupported") }),
      details: [
        { title: t("settings-labs.scope"), description: t("settings-labs.covered_by_task_scope") },
        { title: t("settings-labs.activation"), description: t("settings-labs.covered_by_task_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.covered_by_task_rollback") },
      ],
    }] }],
    values: { [field]: state.covered_by_task === true },
    ...(saved && { notices: { [field]: { kind: "info", message: t("settings-labs.collaboration_roles_saved") } } }),
  };
}

export function coveredByTaskLabsSource(manager: string): ConfigurationSource {
  const headers = { [MANAGER_HEADER]: manager };
  return {
    key: `labs:${id}:${manager}`,
    subscribe: (changed) => onHubEvent("assistant_settings", (event) => {
      if (event.manager === manager) changed();
    }),
    read: async (signal) => document(manager, await api<Settings>("/assistant", { headers, signal })),
    update: async (update, signal) => {
      const expected = update.revision === "true" ? true : update.revision === "false" ? false : undefined;
      const refused = checkUpdate(document(manager, { manager, covered_by_task: expected }), update);
      if (refused) throw refused;
      const enabled = !update.reset?.includes(field) && update.changes?.[field] === true;
      const owner = credentialOwner();
      try {
        const state = await api<Settings>("/assistant", { method: "PUT", headers, signal,
          json: { covered_by_task: enabled, expected_covered_by_task: expected } });
        if (state.covered_by_task !== enabled) throw new ConfigurationError("configuration_unavailable");
        const result = document(manager, state, true);
        if (!signal?.aborted && owner === credentialOwner() && sameManager(manager, shownManager())) {
          patchAssistant({ covered_by_task: enabled, ...(state.settings_revision && { settings_revision: state.settings_revision }) });
        }
        return result;
      } catch (error) {
        if (error instanceof ApiError) throw ConfigurationError.fromBody(error.body, error.status);
        throw error;
      }
    },
  };
}
