import { t } from "../i18n";
import { CONFIGURATION_VERSION, type ConfigurationDocument } from "./configuration/contract";
import { uiLabFormSource } from "./ui-lab-source";

const ID = "review-report";
const FIELD = "review_report";

function document_(enabled: boolean, revision: string, shared: boolean): ConfigurationDocument {
  return {
    schema_version: CONFIGURATION_VERSION,
    id: ID,
    revision,
    title: t("settings-labs.area_task_reviews"),
    groups: [{ id: ID, title: t("settings-labs.trial"), fields: [{
      id: FIELD, kind: "toggle", default: false,
      title: t("settings-labs.review_report_title"), description: t("settings-labs.review_report_hint"),
      details: [
        { title: t("settings-labs.scope"), description: shared ? t("settings-labs.scope_shared_web") : t("settings-labs.scope_browser") },
        { title: t("settings-labs.activation"), description: t("settings-labs.review_report_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.review_report_rollback") },
      ],
    }] }],
    values: { [FIELD]: enabled },
  };
}

export function reviewReportLabsSource(manager?: string) {
  return uiLabFormSource(manager, "review_report", FIELD, document_);
}
