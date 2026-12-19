// Settings › Labs › "Right-hand workspace" (#30419, docs/web/web.md "Labs"): a browser-local trial, off by default. On, the
// right-hand panel beside an Agent chat is the conversation's workspace, a row of tabs (views/WorkspaceTabs.tsx,
// lib/workspace.ts); off, it is one panel at a time as before. The side panel reads the switch in lib/workspace.ts,
// this module (the Labs page's) writes it: each spells the key, a test holds them equal.
import { t } from "../i18n";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource } from "./configuration/contract";

export const WORKSPACE_LAB_KEY = "persona.labs.side_workspace";
export const WORKSPACE_LABS_ID = "side-workspace";
const FIELD = "enabled";

function enabled(): boolean {
  try {
    return localStorage.getItem(WORKSPACE_LAB_KEY) === "1";
  } catch {
    return false;
  }
}

/** Turns the trial on or off; false when the browser refused to keep it. */
export function writeWorkspaceLab(on: boolean): boolean {
  const raw = on ? "1" : null;
  try {
    if (raw === null) localStorage.removeItem(WORKSPACE_LAB_KEY);
    else localStorage.setItem(WORKSPACE_LAB_KEY, raw);
    if (localStorage.getItem(WORKSPACE_LAB_KEY) !== raw) return false;
  } catch {
    return false;
  }
  // told as the storage event other tabs get, so one listener hears both
  window.dispatchEvent(new StorageEvent("storage", { key: WORKSPACE_LAB_KEY }));
  return true;
}

function subscribe(l: () => void): () => void {
  const storage = (e: StorageEvent) => {
    if (e.key === null || e.key === WORKSPACE_LAB_KEY) l();
  };
  window.addEventListener("storage", storage);
  return () => window.removeEventListener("storage", storage);
}

function document_(): ConfigurationDocument {
  const on = enabled();
  return {
    schema_version: CONFIGURATION_VERSION,
    id: WORKSPACE_LABS_ID,
    revision: String(on),
    title: t("settings-labs.area_side_panel"),
    groups: [{ id: WORKSPACE_LABS_ID, title: t("settings-labs.trial"), fields: [{
      id: FIELD, kind: "toggle", default: false,
      title: t("settings-labs.side_workspace_title"), description: t("settings-labs.side_workspace_hint"),
      details: [
        { title: t("settings-labs.scope"), description: t("settings-labs.scope_browser") },
        { title: t("settings-labs.activation"), description: t("settings-labs.side_workspace_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.side_workspace_rollback") },
      ],
    }] }],
    values: { [FIELD]: on },
  };
}

export function workspaceLabsSource(): ConfigurationSource {
  return {
    key: `labs:${WORKSPACE_LABS_ID}`,
    read: async () => document_(),
    update: async (update) => {
      const refused = checkUpdate(document_(), update);
      if (refused) throw refused;
      const on = update.reset?.includes(FIELD) ? false : update.changes?.[FIELD] === true;
      if (!writeWorkspaceLab(on)) throw new ConfigurationError("storage_failed", t("settings-labs.save_failed"));
      return document_();
    },
    subscribe,
  };
}
