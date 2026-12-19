import { BASE } from "./base";
import type { Machine } from "./types";

const storageKey = `persona.thumbNodeVersions${BASE ? `:${BASE}` : ""}`;
const pageEpoch = `v2-${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
type NodeVersion = { value: string; source: "storage" | "list" };
let nodeVersions: Map<string, NodeVersion> | undefined;
const pinnedVersions = new Map<string, NodeVersion | null>(); // null pins the page epoch

function readNodeVersions(): Map<string, NodeVersion> {
  const versions = new Map<string, NodeVersion>();
  try {
    const stored: unknown = JSON.parse(localStorage.getItem(storageKey) ?? "null");
    if (stored && typeof stored === "object" && !Array.isArray(stored)) {
      for (const [id, value] of Object.entries(stored)) {
        if (typeof value === "string" && value) versions.set(id, { value, source: "storage" });
      }
    }
  } catch { /* Fall back to the page epoch until the machine list arrives. */ }
  return versions;
}

/** Keep the last known versions of listed machines for a reload that renders before the hub replies. */
export function noteNodeVersions(machines: readonly Pick<Machine, "id" | "node_version">[] | null) {
  if (machines === null) return;
  const previous = nodeVersions ?? readNodeVersions();
  const next = new Map<string, NodeVersion>();
  const saved: Record<string, string> = Object.create(null);
  for (const { id, node_version } of machines) {
    const version: NodeVersion | undefined = node_version ? { value: node_version, source: "list" } : previous.get(id);
    if (!version) continue;
    next.set(id, version);
    saved[id] = version.value;
    const pinned = pinnedVersions.get(id);
    // Correct a saved version once when this page learns the node has upgraded.
    if (node_version && pinned?.source === "storage" && pinned.value !== node_version) {
      pinnedVersions.set(id, version);
    }
  }
  nodeVersions = next;
  try {
    const json = next.size ? JSON.stringify(saved) : null;
    if (localStorage.getItem(storageKey) === json) return;
    if (json === null) localStorage.removeItem(storageKey);
    else localStorage.setItem(storageKey, json);
  } catch { /* The current page can still use the versions in memory. */ }
}

export function forgetNodeVersions() {
  // Keep pinned versions so reset leaves this page's existing thumbnail URLs stable.
  nodeVersions = new Map();
  try {
    localStorage.removeItem(storageKey);
  } catch { /* The in-memory versions have already been cleared. */ }
}

export function thumbEpoch(mid: string, stable: boolean): string {
  if (!stable) return pageEpoch;
  let pinned = pinnedVersions.get(mid);
  if (pinned === undefined) {
    pinned = (nodeVersions ??= readNodeVersions()).get(mid) ?? null;
    pinnedVersions.set(mid, pinned);
  }
  return pinned ? `v2-${pinned.value}` : pageEpoch;
}
