// Adapt the selected Assistant's hide_leader_view_bar Labs setting to the Labs form (#33228).
import { t } from "../i18n";
import { CONFIGURATION_VERSION, type ConfigurationDocument } from "./configuration/contract";
import { uiLabFormSource } from "./ui-lab-source";

export const HIDE_LEADER_VIEW_BAR_LABS_ID = "hide-leader-view-bar";
const FIELD = "hide_leader_view_bar";

function document_(enabled: boolean, revision: string, shared: boolean): ConfigurationDocument {
  return {
    schema_version: CONFIGURATION_VERSION,
    id: HIDE_LEADER_VIEW_BAR_LABS_ID,
    revision,
    title: t("settings-labs.work_area"),
    groups: [{ id: "leader-view", title: t("settings-labs.trial"), fields: [{
      id: FIELD, kind: "toggle", default: false,
      title: t("settings-labs.hide_leader_view_bar_title"),
      description: t("settings-labs.hide_leader_view_bar_hint"),
      details: [
        { title: t("settings-labs.scope"), description: shared ? t("settings-labs.scope_shared_web") : t("settings-labs.scope_browser") },
        { title: t("settings-labs.activation"), description: t("settings-labs.hide_leader_view_bar_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.hide_leader_view_bar_rollback") },
      ],
    }] }],
    values: { [FIELD]: enabled },
  };
}

export function hideLeaderViewBarLabsSource(manager?: string) {
  return uiLabFormSource(manager, FIELD, FIELD, document_);
}
