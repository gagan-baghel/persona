import { moduleOn, subscribeModules } from "../core/module-host";
import { t } from "../i18n";
import { CONFIGURATION_VERSION, ConfigurationError, type ConfigurationSource } from "./configuration/contract";
import { confirmedDefaultManager } from "./manager-choice";
import { uiLabFormSource } from "./ui-lab-source";

const HEALTH_MAIN_CHAT = "health_main_chat";

export function healthMainChatLabsSource(manager: string): ConfigurationSource {
  const field = HEALTH_MAIN_CHAT;
  const source = uiLabFormSource(manager, field, field, (on, revision, supported) => ({
    schema_version: CONFIGURATION_VERSION, id: "health-main-chat", revision,
    title: t("settings-labs.health_workspace_area"),
    groups: [{ id: "health-main-chat", title: t("settings-labs.trial"), fields: [{
      id: field, kind: "toggle", default: false,
      title: t("settings-labs.health_main_chat_title"),
      description: t("settings-labs.health_main_chat_hint"),
      ...(!supported || !moduleOn("health") ? {
        read_only: true,
        disabled_reason: t(supported ? "settings-labs.health_workspace_requires_health" : "settings-labs.health_main_chat_unsupported"),
      } : {}),
      details: [
        { title: t("settings-labs.scope"), description: t("settings-labs.health_strength_atlas_scope") },
        { title: t("settings-labs.activation"), description: t("settings-labs.health_main_chat_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.health_main_chat_rollback") },
      ],
    }] }],
    values: { [field]: supported && revision !== "hub:null" && on },
  }));
  return {
    ...source,
    subscribe(changed) {
      const stopForm = source.subscribe?.(changed);
      const stopModules = subscribeModules(changed);
      return () => { stopForm?.(); stopModules(); };
    },
    update(update, signal) {
      if (!moduleOn("health") || !update.revision.startsWith("hub:") || confirmedDefaultManager() !== manager) {
        throw new ConfigurationError("configuration_unavailable");
      }
      return source.update(update, signal);
    },
  };
}
