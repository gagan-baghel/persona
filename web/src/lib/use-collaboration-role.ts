import { useEffect, useSyncExternalStore } from "react";
import { credentialOwner, onCredentialChange, subscribeCredentialOwner } from "./api";
import { useShownManager } from "./manager-choice";
import { resolveCollaborationRole, type RoleIdentity } from "./collaboration-role-reads";
import type { ModelRoles } from "./model-profiles";

const catalogs = new Map<string, ModelRoles | null>();
const pending = new Set<string>();
const listeners = new Set<() => void>();

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

onCredentialChange(() => catalogs.clear());

async function refresh(key: string, owner: string, manager: string) {
  if (pending.has(key) || owner !== credentialOwner()) return;
  pending.add(key);
  try {
    const { modelRoles } = await import("./model-profiles");
    if (owner !== credentialOwner()) return;
    const catalog = await modelRoles(manager);
    if (owner === credentialOwner()) {
      catalogs.set(key, catalog);
      listeners.forEach((listener) => listener());
    }
  } catch {
    // Preserve the last successful catalog when the manager cannot be reached.
  } finally {
    pending.delete(key);
  }
}

/** Active cards share one settings catalog for their manager and credential. */
export function useCollaborationRole(enabled: boolean, identity: RoleIdentity, manager?: string) {
  const shown = useShownManager();
  const managerId = manager ?? shown;
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const key = JSON.stringify([owner, managerId]);
  const catalog = useSyncExternalStore(subscribe, () => enabled ? catalogs.get(key) : undefined, () => undefined);
  useEffect(() => {
    if (!enabled) return;
    const read = () => { void refresh(key, owner, managerId); };
    read();
    window.addEventListener("focus", read);
    return () => window.removeEventListener("focus", read);
  }, [enabled, key, managerId, owner]);
  return resolveCollaborationRole(identity, catalog);
}
