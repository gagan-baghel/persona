import { t } from "../i18n";
import { writeCodeProjectsEnabled } from "./code-projects-preferences";
import { CONFIGURATION_VERSION, type ConfigurationDocument } from "./configuration/contract";
import { uiLabFormSource } from "./ui-lab-source";

export { CODE_PROJECTS_LABS_KEY, codeProjectsEnabled } from "./code-projects-preferences";
export const CODE_PROJECTS_LABS_ID = "code-projects";
const FIELD = "enabled";

function document_(enabled: boolean, revision: string, shared: boolean): ConfigurationDocument {
  return {
    schema_version: CONFIGURATION_VERSION,
    id: CODE_PROJECTS_LABS_ID,
    revision,
    title: t("settings-labs.area_sidebar"),
    groups: [{ id: "sidebar", title: t("settings-labs.trial"), fields: [{
      id: FIELD, kind: "toggle", default: false,
      title: t("settings-labs.code_projects_title"), description: t("settings-labs.code_projects_hint"),
      details: [
        { title: t("settings-labs.scope"), description: shared ? t("settings-labs.scope_shared_web") : t("settings-labs.scope_browser") },
        { title: t("settings-labs.activation"), description: t("settings-labs.code_projects_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.code_projects_rollback") },
      ],
    }] }],
    values: { [FIELD]: enabled },
  };
}

export function codeProjectsLabsSource(manager?: string) {
  return uiLabFormSource(manager, "code_projects", FIELD, document_, writeCodeProjectsEnabled);
}
