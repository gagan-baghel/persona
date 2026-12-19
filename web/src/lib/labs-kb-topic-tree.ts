// Adapt the topic tree Labs setting to the Labs form: topics under their parent topics on the knowledge map, subtopics
// at any depth on a topic page (docs/web/web.md "Labs"). Local to this browser (localStorage), off by default, as the
// sidebar's keep-place lab is: the knowledge base's files hold the parents, so nothing about the tree needs the hub to
// remember the choice.
//
// Only Settings writes the switch, and it reads and writes the key here rather than through the knowledge views' store
// (lib/labs-kb-topic-tree-store.ts, the same key): a module both import is a chunk of its own, whose name the first
// screen's preload map carries (FIRST_SCREEN_BUDGET). A write sends a storage event, which the views and this form
// hear as they hear another tab's change, as lib/sidebar-usage-settings.ts does.
import { t } from "../i18n";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource, type ConfigurationUpdate } from "./configuration/contract";

export const KB_TOPIC_TREE_ID = "kb-topic-tree";
const FIELD = "topic_tree";
const KEY = "persona.labs.kb_topic_tree";

function kbTopicTree(): boolean {
  try {
    return localStorage.getItem(KEY) === "1";
  } catch {
    return false;
  }
}

function writeKbTopicTree(on: boolean): boolean {
  const raw = on ? "1" : null;
  try {
    if (raw === null) localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, raw);
    if (localStorage.getItem(KEY) !== raw) return false;
  } catch {
    return false;
  }
  dispatchEvent(new StorageEvent("storage", { key: KEY }));
  return true;
}

function subscribeKbTopicTree(l: () => void): () => void {
  const storage = (e: StorageEvent) => {
    if (e.key === null || e.key === KEY) l();
  };
  addEventListener("storage", storage);
  return () => removeEventListener("storage", storage);
}

function document_(): ConfigurationDocument {
  return {
    schema_version: CONFIGURATION_VERSION,
    id: KB_TOPIC_TREE_ID,
    revision: String(kbTopicTree()),
    title: t("settings-labs.area_knowledge"),
    groups: [{ id: "kb-topic-tree", title: t("settings-labs.trial"), fields: [{
      id: FIELD, kind: "toggle", default: false,
      title: t("settings-labs.kb_topic_tree_title"), description: t("settings-labs.kb_topic_tree_hint"),
      details: [
        { title: t("settings-labs.scope"), description: t("settings-labs.kb_topic_tree_scope") },
        { title: t("settings-labs.activation"), description: t("settings-labs.kb_topic_tree_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.kb_topic_tree_rollback") },
      ],
    }] }],
    values: { [FIELD]: kbTopicTree() },
  };
}

export function kbTopicTreeLabsSource(): ConfigurationSource {
  return {
    key: `labs:${KB_TOPIC_TREE_ID}`,
    read: async () => document_(),
    update: async (u: ConfigurationUpdate) => {
      const refused = checkUpdate(document_(), u);
      if (refused) throw refused;
      const next = u.reset?.includes(FIELD) ? false : u.changes?.[FIELD] === true;
      if (!writeKbTopicTree(next)) throw new ConfigurationError("storage_failed", t("settings-labs.save_failed"));
      return document_();
    },
    subscribe: subscribeKbTopicTree,
  };
}
