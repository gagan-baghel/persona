import { connectModuleHub, moduleById, moduleFeature, registerModule } from "../core/module-host";
import { shownManager } from "../lib/manager-choice";
import { currentRoster, managerOf, onRoster, setRoster, type ManagerList } from "../lib/managers";
import { getState, subscribe } from "../lib/store";

export const inboxWorkRoster: ManagerList = {
  default: "assistant",
  managers: [
    { id: "assistant", name: "Home", online: true, tasks_contracts_v1: true, tasks_inbox_v1: true,
      module_features: ["modules", "module.personal-todos"] },
    { id: "work", name: "Work", online: true, tasks_contracts_v1: true, tasks_inbox_v1: true, module_features: ["modules"] },
    { id: "legacy", name: "Legacy", online: true, module_features: ["modules"] },
    { id: "older", name: "Older", online: true, tasks_contracts_v1: true, module_features: ["modules"] },
  ],
};

export function publishInboxWorkRoster() {
  const id = "personal-todos";
  if (!moduleById(id)) registerModule({
    id, feature: moduleFeature(id), title: () => "Personal To-dos", description: () => "",
    routes: [{ base: id, title: () => "Personal To-dos", managerScoped: true }],
    load: async () => ({ Page: () => null }),
  });
  connectModuleHub(getState, subscribe, {
    read: (manager = shownManager()) => managerOf(currentRoster(), manager)?.module_features,
    subscribe: onRoster,
  });
  setRoster(inboxWorkRoster);
}
