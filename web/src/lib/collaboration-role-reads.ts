// Collaboration roles as the chat shows them: a role's identity, handle and @mention, the role a launch resolved to
// from the hub's catalog, and the role snapshot in a launch receipt. What only the collaboration-role settings use
// (delegation mode, fallback policy, pipeline defaults, fallback diversity) is in lib/collaboration-roles.ts, which
// re-exports this file and loads with those settings.
import type { ModelRoles } from "./model-profiles";
import { stripToolResultTimestampHeaders } from "./turns";

export interface RoleIdentity {
  handle?: string;
  presetDisplayName?: string;
  engine?: string;
  builtInName?: string;
}

export function normalizeRoleHandle(value: unknown): string | undefined {
  if (typeof value !== "string") return;
  const handle = value.trim().replace(/^@/, "").toLowerCase();
  return /^[a-z0-9_-]+$/.test(handle) ? handle : undefined;
}

export const roleMention = (name: string): string => `@${name.trim().replace(/^@+/, "")}`;

/** Undefined means the live catalog has yet to answer. Null means the hub has no role catalog. */
export function resolveCollaborationRole(identity: RoleIdentity, catalog?: ModelRoles | null) {
  const handle = normalizeRoleHandle(identity.handle);
  const entries = Object.entries(catalog?.roles ?? {});
  const entry = handle ? entries.find(([key]) => normalizeRoleHandle(key) === handle)
    ?? entries.find(([, role]) => role.aliases?.some((alias) => normalizeRoleHandle(alias) === handle)) : undefined;
  const role = entry?.[1];
  return {
    handle,
    name: identity.presetDisplayName?.trim() || role?.display_name?.trim() || identity.builtInName ||
      (catalog !== undefined && handle ? `@${handle}` : undefined),
    engine: identity.engine || role?.runtime || role?.launcher,
  };
}

const record = (value: unknown): Record<string, unknown> | undefined =>
  value !== null && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
const textOf = (value: unknown) => typeof value === "string" ? value.trim() || undefined : undefined;

/** A role snapshot may be in a launch receipt or the resolved task in a single-task plan. */
export function collaborationReceipt(text?: string) {
  const body = text && stripToolResultTimestampHeaders(text).trim();
  if (!body || !body.startsWith("{")) return;
  let raw: Record<string, unknown> | undefined;
  try {
    raw = record(JSON.parse(body));
  } catch {
    return;
  }
  if (!raw) return;
  const planTasks = record(raw.plan)?.tasks ?? raw.tasks;
  const task = Array.isArray(planTasks) && planTasks.length === 1 ? record(planTasks[0]) : undefined;
  const launch = record(raw.launch) ?? record(task?.resolved) ?? raw;
  const session_id = textOf(raw.session_id);
  const handle = textOf(launch.preset);
  const presetDisplayName = textOf(launch.preset_display_name);
  if (!session_id && !handle && !presetDisplayName) return;
  return {
    raw, session_id, machine_id: textOf(raw.machine_id), todo_id: textOf(raw.todo_id),
    role: { handle, presetDisplayName, engine: textOf(launch.agent) ?? textOf(launch.runtime) ?? textOf(launch.legacy_launcher) },
    model: textOf(launch.actual_model) ?? textOf(launch.model), speed: textOf(launch.speed),
  };
}
