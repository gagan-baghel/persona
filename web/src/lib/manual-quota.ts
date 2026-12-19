import { api, enc, credentialOwner } from "./api";
import { MANAGER_HEADER } from "./manager-choice";
import { startUsageRefresh, type UsageRefresh } from "./usage-windows";

export const AGY_QUOTA_COOLDOWN_MS = 30_000;

/** Triggers the native Antigravity quota check without reading back /usage/windows. */
export async function checkAGYQuota(machine?: string, launcher?: string, manager?: string): Promise<void> {
  const owner = credentialOwner();
  const q = [...(machine ? [`machine=${enc(machine)}`] : []), ...(launcher ? [`launcher=${enc(launcher)}`] : [])].join("&");
  await api(`/launchers/health/quota/check?${q}`, { method: "POST", timeout: 180_000, headers: manager ? { [MANAGER_HEADER]: manager } : undefined });
  if (credentialOwner() !== owner) throw new DOMException("Superseded", "AbortError");
}

/** Reads the hub's collected usage windows without starting unrelated collectors. */
export async function readUsageWindows(owner = credentialOwner()): Promise<UsageRefresh> {
  const { current, take, end } = startUsageRefresh(owner);
  try {
    const reading = await api<UsageRefresh>("/usage/windows", { cache: "no-store" });
    if (!current()) throw new DOMException("Superseded", "AbortError");
    take(reading);
    return reading;
  } finally { end(); }
}

/** The server coalesces both surfaces and all clients for 30 seconds. No user task is started. */
export async function queryAGYQuota(machine?: string, launcher?: string, manager?: string): Promise<void> {
  const owner = credentialOwner();
  await checkAGYQuota(machine, launcher, manager);
  await readUsageWindows(owner);
}
