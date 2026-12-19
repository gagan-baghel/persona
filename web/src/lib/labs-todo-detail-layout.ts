import { t } from "../i18n";
import { CONFIGURATION_VERSION, type ConfigurationDocument } from "./configuration/contract";
import { uiLabFormSource } from "./ui-lab-source";

const ID = "todo-detail-layout";
const FIELD = "layout";

function document_(enabled: boolean, revision: string, shared: boolean): ConfigurationDocument {
  return {
    schema_version: CONFIGURATION_VERSION,
    id: ID,
    revision,
    title: t("settings-labs.todo_detail_area"),
    groups: [{ id: "todo-detail", title: t("settings-labs.trial"), fields: [{
      id: FIELD, kind: "toggle", default: false,
      title: t("settings-labs.todo_detail_title"), description: t("settings-labs.todo_detail_hint"),
      details: [
        { title: t("settings-labs.scope"), description: shared ? t("settings-labs.scope_shared_web") : t("settings-labs.scope_browser") },
        { title: t("settings-labs.activation"), description: t("settings-labs.todo_detail_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.todo_detail_rollback") },
      ],
    }] }],
    values: { [FIELD]: enabled },
  };
}

export function todoDetailLayoutLabsSource(manager?: string) {
  return uiLabFormSource(manager, "todo_detail_layout", FIELD, document_);
}
