// The execution-pools module's descriptor (#19426, docs/assistant/execution-pools.md): Settings › Models › Pools,
// Computer groups under Settings › Models › Computers, and the execution pool choice in New Agent. Its code and its
// strings (execution-pools.json) load on first use; none of them ship in the first screen.
//
// Its hub flag is module.execution-pools (core/module-host.ts, the hub flag rule): off on a new hub that publishes
// module flags without it, and can be hidden in this browser from its integration detail.
import { byLanguage, t, type CatalogModule } from "../../i18n";
import { moduleFeature } from "../../core/module-flags";
import type { ModuleDescriptor } from "../../core/module-host";

export const executionPools: ModuleDescriptor = {
  id: "execution-pools",
  feature: moduleFeature("execution-pools"),
  title: () => t("settings-features.module_execution_pools"),
  description: () => t("settings-features.module_execution_pools_hint"),
  modelsPages: [{
    key: "pools",
    before: "connections",
    label: () => t("settings-features.module_execution_pools_page"),
    hint: () => t("settings-features.module_execution_pools_page_hint"),
    anchors: ["settings-execution-pools", "execution-pools", "execution-pool-defaults"],
  }],
  settingsRows: ["models.computers"],
  settingsSearch: [
    {
      tab: "models",
      group: () => t("settings-features.module_execution_pools"),
      hint: () => t("settings-features.module_execution_pools_hint"),
      anchor: "settings-execution-pools",
      modelsPage: "pools",
    },
    {
      tab: "models",
      group: () => t("settings-features.module_execution_pools_zones"),
      anchor: "settings-execution-zones",
      modelsPage: "computers",
      anchors: ["settings-execution-zones", "execution-zones"],
    },
  ],
  newAgentSlots: ["advanced.options"],
  i18nNamespaces: ["execution-pools"],
  locales: byLanguage(import.meta.glob<CatalogModule>("../../i18n/locales/*/_meta.json", { query: "?catalog=module-execution-pools" })),
  load: () => import("./code").then((m) => m.code),
};
