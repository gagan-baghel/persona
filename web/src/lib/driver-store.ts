// Runtime cache of active driver capability descriptors ingested from launchers.list and optional drivers.list.
// Kept razor-thin so cold first screens stay well within FIRST_SCREEN_BUDGET (#31625); full enum parsers, built-in
// descriptor table and resolveDriver live in driver-descriptor.ts (loaded off the first screen). Headless.
import { api, ApiError, enc } from "./api";
import { MANAGER_HEADER } from "./manager-choice";
import type { DriverDescriptorWire, Launcher, Session, SessionCapabilities } from "./types";

export type DriverTarget =
  | string
  | null
  | undefined
  | Pick<Launcher, "name" | "agent" | "agent_type" | "driver" | "display_name">
  | Pick<Session, "machine_id" | "agent" | "launcher" | "source_kind" | "agent_label" | "driver" | "capabilities">
  | {
      machine_id?: string;
      name?: string;
      agent?: string | null;
      agent_type?: string;
      launcher?: string;
      source_kind?: string | null;
      agent_label?: string;
      display_name?: string;
      driver?: DriverDescriptorWire;
      capabilities?: SessionCapabilities | null;
    };

/** Normalizes a driver family, alias or launcher id for lookup ("TRAE CLI", "trae-cli" -> "traecli"). */
export function normalizeDriverKey(raw: string | undefined | null): string {
  return (raw ?? "").trim().toLowerCase().replace(/[\s._-]+/g, "");
}

type DriverIndex = Map<string, DriverDescriptorWire>;

const byMachine = new Map<string, DriverIndex>();
const globalIndex: DriverIndex = new Map();
const listeners = new Set<() => void>();
let version = 0;

function notify(): void {
  version++;
  for (const fn of listeners) fn();
}

function indexDescriptor(target: DriverIndex, desc: DriverDescriptorWire, extra: readonly (string | undefined)[] = []): void {
  for (const raw of [desc.family, desc.ext_id, desc.runtime_id, ...(desc.aliases ?? []), ...extra]) {
    const key = normalizeDriverKey(raw);
    if (key) target.set(key, desc);
  }
}

/** Records any driver descriptors carried on a machine's launchers.list response. No-op for older hubs without `driver`. */
export function ingestLauncherDrivers(
  machineId: string,
  launchers: readonly Pick<Launcher, "name" | "agent" | "agent_type" | "driver">[] | null | undefined,
): void {
  if (!launchers?.length) return;
  let machineMap = byMachine.get(machineId);
  let changed = false;
  for (const l of launchers) {
    if (!l.driver) continue;
    if (!machineMap) byMachine.set(machineId, (machineMap = new Map()));
    indexDescriptor(machineMap, l.driver, [l.name, l.agent_type, l.agent]);
    indexDescriptor(globalIndex, l.driver, [l.agent_type, l.agent]);
    changed = true;
  }
  if (changed) notify();
}

/** Records a machine's drivers.list descriptor payload. Replaces that machine's machine-scoped descriptor index. */
export function ingestDriverList(
  machineId: string,
  drivers: readonly DriverDescriptorWire[] | null | undefined,
): void {
  if (!drivers) return;
  const machineMap: DriverIndex = new Map();
  for (const desc of drivers) {
    if (!desc) continue;
    indexDescriptor(machineMap, desc);
    indexDescriptor(globalIndex, desc);
  }
  if (machineMap.size > 0) byMachine.set(machineId, machineMap);
  else byMachine.delete(machineId);
  notify();
}

/** Optional drivers.list fetch for hubs that expose it; older hubs (404) return [] cleanly without error. */
export async function fetchMachineDrivers(
  machineId: string,
  opts: { manager?: string; signal?: AbortSignal } = {},
): Promise<DriverDescriptorWire[]> {
  try {
    const res = await api<{ drivers?: DriverDescriptorWire[] }>(`/machines/${enc(machineId)}/drivers`, {
      signal: opts.signal,
      headers: opts.manager ? { [MANAGER_HEADER]: opts.manager } : undefined,
    });
    const list = res.drivers ?? [];
    ingestDriverList(machineId, list);
    return list;
  } catch (e) {
    if (e instanceof ApiError && (e.status === 404 || e.status === 501)) return [];
    throw e;
  }
}

/** Looks up an active descriptor by family, alias, launcher name or ext/runtime id. Prefers machine scope when given. */
export function lookupDriver(key: string | undefined | null, machineId?: string): DriverDescriptorWire | undefined {
  const norm = normalizeDriverKey(key);
  if (!norm) return undefined;
  return (machineId && byMachine.get(machineId)?.get(norm)) || globalIndex.get(norm);
}

/** Looks up an active live descriptor for a target (inline `.driver` -> machine/global `driver-store`). */
export function lookupActiveDescriptor(target: DriverTarget, explicit?: DriverDescriptorWire): DriverDescriptorWire | undefined {
  if (explicit) return explicit;
  if (!target) return undefined;
  if (typeof target === "string") return lookupDriver(target);
  const t = target as { machine_id?: string; name?: string; launcher?: string; agent_type?: string; agent?: string | null; source_kind?: string | null; driver?: DriverDescriptorWire };
  if (t.driver) return t.driver;
  if (t.source_kind === "codex_app_server" || t.source_kind === "codex_history") return lookupDriver("codex", t.machine_id);
  for (const key of [t.name, t.launcher, t.agent_type, t.agent]) {
    const hit = key ? lookupDriver(key, t.machine_id) : undefined;
    if (hit) return hit;
  }
  return undefined;
}

/** Returns deduplicated active descriptors for a machine (or across all machines when machineId is omitted). */
export function listActiveDrivers(machineId?: string): DriverDescriptorWire[] {
  const map = machineId ? byMachine.get(machineId) : globalIndex;
  return map ? Array.from(new Set(map.values())) : [];
}

/** Subscribes to descriptor store updates (compatible with useSyncExternalStore without importing React here). */
export function subscribeDrivers(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** Monotonic version counter bumped on every descriptor update. */
export function driverStoreVersion(): number {
  return version;
}

/** Clears cached descriptors (for unit tests). */
export function resetDriverStore(): void {
  byMachine.clear();
  globalIndex.clear();
  version = 0;
}
