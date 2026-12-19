import { t } from "../i18n";
import {
  checkUpdate,
  CONFIGURATION_VERSION,
  ConfigurationError,
  type ConfigurationDocument,
  type ConfigurationSource,
  type ConfigurationUpdate,
} from "./configuration/contract";

import { sessionInsightsLab, subscribeSessionInsightsLab, writeSessionInsightsLab } from "./session-insights-lab";

export const SESSION_INSIGHTS_LAB_ID = "session-insights";
const FIELD = "session_insights";

function document_(): ConfigurationDocument {
  const enabled = sessionInsightsLab();
  return {
    schema_version: CONFIGURATION_VERSION,
    id: SESSION_INSIGHTS_LAB_ID,
    revision: String(enabled),
    title: t("settings-labs.work_area"),
    groups: [
      {
        id: SESSION_INSIGHTS_LAB_ID,
        title: t("settings-labs.trial"),
        fields: [
          {
            id: FIELD,
            kind: "toggle",
            default: false,
            title: t("settings-labs.session_insights_title"),
            description: t("settings-labs.session_insights_hint"),
            details: [
              { title: t("settings-labs.scope"), description: t("settings-labs.scope_browser") },
              { title: t("settings-labs.activation"), description: t("settings-labs.session_insights_activation") },
              { title: t("settings-labs.rollback"), description: t("settings-labs.session_insights_rollback") },
            ],
          },
        ],
      },
    ],
    values: { [FIELD]: enabled },
  };
}

export function sessionInsightsLabsSource(): ConfigurationSource {
  return {
    key: `labs:${SESSION_INSIGHTS_LAB_ID}`,
    read: async () => document_(),
    update: async (update: ConfigurationUpdate) => {
      const refused = checkUpdate(document_(), update);
      if (refused) throw refused;
      const enabled = update.reset?.includes(FIELD) ? false : update.changes?.[FIELD] === true;
      if (!writeSessionInsightsLab(enabled)) {
        throw new ConfigurationError("storage_failed", t("settings-labs.save_failed"));
      }
      return document_();
    },
    subscribe: subscribeSessionInsightsLab,
  };
}
