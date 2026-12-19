// Settings › Labs: graph cards that stay readable at phone width (#30400). Local to this browser (localStorage), off
// by default: the look depends on the width of the window the graph is drawn in, which the hub cannot see, so the
// choice never reaches the assistant, another browser or another user, and it grants nothing — it picks how the page
// already has to draw a graph it was sent. The Labs page draws it through the generic configuration form, as the
// terminal renderer's module (lib/labs-terminal.ts) does.
import { t } from "../i18n";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource, type ConfigurationUpdate } from "./configuration/contract";
import { graphNarrowLab, subscribeGraphNarrowLab, writeGraphNarrowLab } from "./labs";

export { GRAPH_NARROW_KEY, graphNarrowLab, useGraphNarrowLab } from "./labs";
export const GRAPH_NARROW_ID = "graph-narrow";
const FIELD = "graph_narrow";

function document_(): ConfigurationDocument {
  const enabled = graphNarrowLab();
  return {
    schema_version: CONFIGURATION_VERSION,
    id: GRAPH_NARROW_ID,
    revision: String(enabled),
    title: t("settings-labs.area_graph"),
    groups: [{ id: "graph", title: t("settings-labs.trial"), fields: [{
      id: FIELD, kind: "toggle", default: false,
      title: t("settings-labs.graph_narrow_title"), description: t("settings-labs.graph_narrow_hint"),
      details: [
        { title: t("settings-labs.scope"), description: t("settings-labs.scope_browser") },
        { title: t("settings-labs.activation"), description: t("settings-labs.graph_narrow_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.graph_narrow_rollback") },
      ],
    }] }],
    values: { [FIELD]: enabled },
  };
}

export function graphNarrowLabsSource(): ConfigurationSource {
  return {
    key: `labs:${GRAPH_NARROW_ID}`,
    read: async () => document_(),
    update: async (u: ConfigurationUpdate) => {
      const refused = checkUpdate(document_(), u);
      if (refused) throw refused;
      const next = u.reset?.includes(FIELD) ? false : u.changes?.[FIELD] === true;
      if (!writeGraphNarrowLab(next)) throw new ConfigurationError("storage_failed", t("settings-labs.save_failed"));
      return document_();
    },
    subscribe: subscribeGraphNarrowLab,
  };
}
