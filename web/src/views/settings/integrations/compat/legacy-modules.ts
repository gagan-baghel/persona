import { capabilityManagerID, capabilityModuleID, capabilityResourceID } from "../../../../lib/capabilities-catalog-wire";
import type { ScopedAssistantClient } from "../../../../lib/scoped-assistant-api";
import {
  isAssistantModulesUnsupported, isModuleSavedEnabled, normalizeAssistantModulesView, type AssistantModulesView,
} from "../../../../lib/settings/manager-modules";
import { capabilityCatalogItem } from "../projectedCatalog";

export async function readLegacyModules(client: ScopedAssistantClient, fresh: boolean): Promise<AssistantModulesView | null> {
  try {
    const view = await client.read<AssistantModulesView>("/assistant/modules", { fresh });
    return normalizeAssistantModulesView(view);
  } catch (error) {
    if (isAssistantModulesUnsupported(error)) return null;
    throw error;
  }
}

/** The older directory has no module lifecycle or ownership metadata. Its switch view supplies management rows. */
export function legacyModuleItems(manager: string, view: AssistantModulesView) {
  const ids = new Set([...view.opt_in, ...view.loaded, ...view.enabled, ...view.disabled]);
  return [...ids].map((id) => {
    const enabled = isModuleSavedEnabled(view, id);
    const loaded = view.loaded.includes(id);
    return capabilityCatalogItem({
      ref: { manager: capabilityManagerID(manager), kind: "builtin_module", id: capabilityResourceID(id) },
      origin: "builtin_module",
      name: id,
      categories: [],
      tier: "featured",
      availability: { state: loaded ? "available" : "module_off" },
      module_lifecycle: {
        module_id: capabilityModuleID(id), enabled, loaded, compiled: true, hot_reload: false,
        restart_required: view.restart_required && enabled !== loaded,
      },
    });
  });
}
