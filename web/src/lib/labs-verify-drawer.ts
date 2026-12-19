import { t } from "../i18n";
import { CONFIGURATION_VERSION, type ConfigurationDocument } from "./configuration/contract";
import { uiLabFormSource } from "./ui-lab-source";

export const VERIFY_DRAWER_LABS_ID = "verify-drawer";
export const VERIFY_DRAWER_FIELD = "enabled";

function document_(enabled: boolean, revision: string, shared: boolean): ConfigurationDocument {
  return {
    schema_version: CONFIGURATION_VERSION,
    id: VERIFY_DRAWER_LABS_ID,
    revision,
    title: t("settings-labs.work_area"),
    groups: [{ id: "assistant", title: t("settings-labs.trial"), fields: [{
      id: VERIFY_DRAWER_FIELD, kind: "toggle", default: false,
      title: t("settings-labs.verify_drawer_title"), description: t("settings-labs.verify_drawer_hint"),
      details: [
        { title: t("settings-labs.scope"), description: shared ? t("settings-labs.scope_shared_web") : t("settings-labs.scope_browser") },
        { title: t("settings-labs.activation"), description: t("settings-labs.verify_drawer_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.verify_drawer_rollback") },
      ],
    }] }],
    values: { [VERIFY_DRAWER_FIELD]: enabled },
  };
}

export function verifyDrawerLabsSource(manager?: string) {
  return uiLabFormSource(manager, "verify_drawer", VERIFY_DRAWER_FIELD, document_);
}
