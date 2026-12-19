import { useShownManager } from "../lib/manager-choice";
import { onDemand } from "../lib/on-demand";
import { useUILab } from "../lib/ui-lab-preferences";

export type { RpgRole } from "../lib/role-icons";

const icons = onDemand(() => import("./RoleIconImage"));

/** Keep the original marks until the selected pack and its labels are ready. */
export function useRpgRoleIcons() {
  const enabled = useUILab("rpg_role_icons", useShownManager());
  const pack = icons.useModule(enabled);
  return enabled ? pack : undefined;
}
