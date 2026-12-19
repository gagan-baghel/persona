// This trial is a browser preference. Keep explicit off distinct from an untouched setting.
import { useSyncExternalStore } from "react";
import { moduleOn, subscribeModules } from "../core/module-host";
import { t } from "../i18n";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource } from "./configuration/contract";
import { healthWorkspaceLab, subscribeHealthWorkspaceLab } from "./labs-health-workspace";

export const HEALTH_DASHBOARD_ID = "health-dashboard";
export const HEALTH_DASHBOARD_KEY = "persona.labs.health_dashboard";
const change = "persona:health-dashboard";

function enabled(): boolean {
  try {
    return localStorage.getItem(HEALTH_DASHBOARD_KEY) === "1";
  } catch {
    return false;
  }
}

function subscribe(listener: () => void): () => void {
  const storage = (event: StorageEvent) => {
    if (event.key === null || event.key === HEALTH_DASHBOARD_KEY) listener();
  };
  window.addEventListener(change, listener);
  window.addEventListener("storage", storage);
  return () => {
    window.removeEventListener(change, listener);
    window.removeEventListener("storage", storage);
  };
}

export function useHealthDashboardLab(): boolean {
  return useSyncExternalStore(subscribe, enabled);
}

function document_(): ConfigurationDocument {
  const on = enabled();
  const available = moduleOn("health") && healthWorkspaceLab();
  return {
    schema_version: CONFIGURATION_VERSION,
    id: HEALTH_DASHBOARD_ID,
    revision: `${on}/${available}`,
    title: t("settings-labs.health_dashboard_title"),
    groups: [{ id: "health", title: t("settings-labs.trial"), fields: [{
      id: HEALTH_DASHBOARD_ID, kind: "toggle", default: false,
      title: t("settings-labs.health_dashboard_title"),
      description: t("settings-labs.health_dashboard_hint"),
      ...(!available && { read_only: true, disabled_reason: t("settings-labs.health_dashboard_requires_workspace") }),
      details: [
        { title: t("settings-labs.scope"), description: t("settings-labs.scope_browser") },
        { title: t("settings-labs.activation"), description: t("settings-labs.health_dashboard_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.health_dashboard_rollback") },
      ],
    }] }],
    values: { [HEALTH_DASHBOARD_ID]: on },
  };
}

export const healthDashboardLabsSource: ConfigurationSource = {
  key: `labs:${HEALTH_DASHBOARD_ID}`,
  read: async () => document_(),
  update: async (update) => {
    const refused = checkUpdate(document_(), update);
    if (refused) throw refused;
    const value = update.changes?.[HEALTH_DASHBOARD_ID] === true ? "1" : "0";
    try {
      localStorage.setItem(HEALTH_DASHBOARD_KEY, value);
      if (localStorage.getItem(HEALTH_DASHBOARD_KEY) !== value) throw new Error();
    } catch {
      throw new ConfigurationError("storage_failed", t("settings-labs.save_failed"));
    }
    window.dispatchEvent(new Event(change));
    return document_();
  },
  subscribe: (listener) => {
    const stops = [subscribe(listener), subscribeHealthWorkspaceLab(listener), subscribeModules(listener)];
    return () => stops.forEach((stop) => stop());
  },
};
