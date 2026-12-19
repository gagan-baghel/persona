// Settings › Labs: 3-tab Assistant sidebar, inline derived work popover, and session lineage (#25221).
// Stored on the selected Assistant when supported so server-side/remote toggles sync across clients, falling back to
// this browser's localStorage for older managers.
import { t } from "../i18n";
import { api, ApiError } from "./api";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource, type ConfigurationUpdate } from "./configuration/contract";
import { sidebarDerivedNav, subscribeSidebarDerivedNav, writeSidebarDerivedNav } from "./labs";
import { MANAGER_HEADER, sameManager, shownManager } from "./manager-choice";
import { onHubEvent, patchAssistant } from "./store";

export { SIDEBAR_DERIVED_NAV_KEY, sidebarDerivedNav, useSidebarDerivedNav } from "./labs";
export const SIDEBAR_DERIVED_NAV_ID = "sidebar-derived-nav";
const FIELD = "derived_nav";
type Settings = { manager?: string; sidebar_derived_nav?: boolean };

function document_(on: boolean, serverSynced: boolean, saved = false): ConfigurationDocument {
  return {
    schema_version: CONFIGURATION_VERSION,
    id: SIDEBAR_DERIVED_NAV_ID,
    revision: String(on),
    title: t("settings-labs.area_sidebar"),
    groups: [{
      id: "sidebar",
      title: t("settings-labs.trial"),
      fields: [{
        id: FIELD,
        kind: "toggle",
        default: false,
        title: t("settings-labs.sidebar_derived_nav_title"),
        description: t("settings-labs.sidebar_derived_nav_hint"),
        details: [
          {
            title: t("settings-labs.scope"),
            description: serverSynced ? t("settings-labs.sidebar_derived_nav_scope") : t("settings-labs.scope_browser"),
          },
          { title: t("settings-labs.activation"), description: t("settings-labs.sidebar_derived_nav_activation") },
          { title: t("settings-labs.rollback"), description: t("settings-labs.sidebar_derived_nav_rollback") },
        ],
      }],
    }],
    values: { [FIELD]: on },
    ...(saved && { notices: { [FIELD]: { kind: "info", message: t("settings-labs.sidebar_derived_nav_saved") } } }),
  };
}

export function sidebarDerivedNavLabsSource(manager = ""): ConfigurationSource {
  const headers = manager ? { [MANAGER_HEADER]: manager } : undefined;
  let serverSynced = false;
  return {
    key: manager ? `labs:${SIDEBAR_DERIVED_NAV_ID}:${manager}` : `labs:${SIDEBAR_DERIVED_NAV_ID}`,
    read: async (signal) => {
      if (!manager) {
        serverSynced = false;
        return document_(sidebarDerivedNav(), false);
      }
      const state = await api<Settings>("/assistant", { headers, signal });
      if (state?.manager === manager && typeof state.sidebar_derived_nav === "boolean") {
        serverSynced = true;
        return document_(state.sidebar_derived_nav, true);
      }
      serverSynced = false;
      return document_(sidebarDerivedNav(), false);
    },
    update: async (u: ConfigurationUpdate, signal) => {
      if (!manager || !serverSynced) {
        const refused = checkUpdate(document_(sidebarDerivedNav(), false), u);
        if (refused) throw refused;
        const next = u.reset?.includes(FIELD) ? false : u.changes?.[FIELD] === true;
        if (!writeSidebarDerivedNav(next)) throw new ConfigurationError("storage_failed", t("settings-labs.save_failed"));
        return document_(sidebarDerivedNav(), false);
      }
      const expected = u.revision === "true";
      const refused = checkUpdate(document_(expected, true), u);
      if (refused) throw refused;
      const value = u.reset?.includes(FIELD) ? false : u.changes?.[FIELD] === true;
      try {
        const state = await api<Settings>("/assistant", {
          method: "PUT",
          headers,
          signal,
          json: { sidebar_derived_nav: value, expected_sidebar_derived_nav: expected },
        });
        if (state.sidebar_derived_nav !== value) throw new ConfigurationError("configuration_unavailable");
        if (sameManager(manager, shownManager())) patchAssistant({ sidebar_derived_nav: state.sidebar_derived_nav === true });
        if (sidebarDerivedNav()) writeSidebarDerivedNav(false);
        return document_(state.sidebar_derived_nav === true, true, true);
      } catch (e) {
        if (e instanceof ApiError) throw ConfigurationError.fromBody(e.body, e.status);
        throw e;
      }
    },
    subscribe: (changed) => {
      const offLocal = subscribeSidebarDerivedNav(changed);
      const offHub = manager
        ? onHubEvent("assistant_settings", (event) => {
          if (event.manager === manager) changed();
        })
        : undefined;
      return () => {
        offLocal();
        offHub?.();
      };
    },
  };
}
