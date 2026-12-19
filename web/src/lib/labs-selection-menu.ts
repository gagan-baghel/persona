// Settings › Labs › "Menu for selected words" (#31799, docs/web/web.md "Labs"): a browser-local trial, off by default.
// On, right-clicking words selected in a chat opens Persona's menu with the floating toolbar's actions instead of the
// browser's own (Shift + right click keeps the browser's); off, nothing changes. The chat reads the switch at each right
// click (views/chat/CommentMarks.tsx), this module (the Labs page's) writes it: each spells the key, a test holds them
// equal.
import { t } from "../i18n";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource } from "./configuration/contract";

export const SELECTION_MENU_LAB_KEY = "persona.labs.selection_menu";
export const SELECTION_MENU_LABS_ID = "selection-menu";
const FIELD = "enabled";

function enabled(): boolean {
  try {
    return localStorage.getItem(SELECTION_MENU_LAB_KEY) === "1";
  } catch {
    return false;
  }
}

/** Turns the trial on or off; false when the browser refused to keep it. */
export function writeSelectionMenuLab(on: boolean): boolean {
  const raw = on ? "1" : null;
  try {
    if (raw === null) localStorage.removeItem(SELECTION_MENU_LAB_KEY);
    else localStorage.setItem(SELECTION_MENU_LAB_KEY, raw);
    if (localStorage.getItem(SELECTION_MENU_LAB_KEY) !== raw) return false;
  } catch {
    return false;
  }
  // told as the storage event other tabs get, so one listener hears both
  window.dispatchEvent(new StorageEvent("storage", { key: SELECTION_MENU_LAB_KEY }));
  return true;
}

function subscribe(l: () => void): () => void {
  const storage = (e: StorageEvent) => {
    if (e.key === null || e.key === SELECTION_MENU_LAB_KEY) l();
  };
  window.addEventListener("storage", storage);
  return () => window.removeEventListener("storage", storage);
}

function document_(): ConfigurationDocument {
  const on = enabled();
  return {
    schema_version: CONFIGURATION_VERSION,
    id: SELECTION_MENU_LABS_ID,
    revision: String(on),
    title: t("settings-labs.area_selection"),
    groups: [{ id: SELECTION_MENU_LABS_ID, title: t("settings-labs.trial"), fields: [{
      id: FIELD, kind: "toggle", default: false,
      title: t("settings-labs.selection_menu_title"), description: t("settings-labs.selection_menu_hint"),
      details: [
        { title: t("settings-labs.scope"), description: t("settings-labs.scope_browser") },
        { title: t("settings-labs.activation"), description: t("settings-labs.selection_menu_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.selection_menu_rollback") },
      ],
    }] }],
    values: { [FIELD]: on },
  };
}

export function selectionMenuLabsSource(): ConfigurationSource {
  return {
    key: `labs:${SELECTION_MENU_LABS_ID}`,
    read: async () => document_(),
    update: async (update) => {
      const refused = checkUpdate(document_(), update);
      if (refused) throw refused;
      const on = update.reset?.includes(FIELD) ? false : update.changes?.[FIELD] === true;
      if (!writeSelectionMenuLab(on)) throw new ConfigurationError("storage_failed", t("settings-labs.save_failed"));
      return document_();
    },
    subscribe,
  };
}
