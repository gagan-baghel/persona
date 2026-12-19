// Structured setting-change records (GET /settings/changes) and selectable entries on a settings approval card.
import { api, enc } from "./api";
import { MANAGER_HEADER } from "./manager-choice";
import type { Interaction } from "./types";

export type SettingChangeActor = "user" | "assistant" | "autonomous" | (string & {});
export type SettingChangeStatus = "applied" | "failed" | "reverted" | (string & {});

export interface SettingChangeItem {
  id: string;
  batch_id?: string;
  interaction_id?: string;
  created_at: string;
  actor: SettingChangeActor;
  scope: string;
  key: string;
  title?: string;
  before?: unknown;
  after?: unknown;
  status: SettingChangeStatus;
  revertible: boolean;
  reverted_at?: string;
  error?: string;
  sensitive?: boolean;
  redacted?: boolean;
}

export interface SettingChangesResponse {
  items: SettingChangeItem[];
  next_cursor?: string;
}

export interface ApprovalSettingChange {
  changeId: string;
  title: string;
  key: string;
  scope: string;
  before?: unknown;
  after?: unknown;
  revertible?: boolean;
  sensitive: boolean;
}

function object(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

function stringValue(value: unknown): string {
  return typeof value === "string" ? value : "";
}

/** Every effective entry must carry a stable id; older cards without them keep the original answer shape. */
export function selectableSettingChanges(ix: Interaction): ApprovalSettingChange[] | undefined {
  if (ix.tool_name !== "persona_settings" || ix.fields?.some((field) => field.secret)) return undefined;
  const input = object(ix.tool_input);
  if (!input) return undefined;
  const rawRows = Array.isArray(input.changes)
    ? input.changes
    : typeof input.change_id === "string" ? [input] : [];
  if (!rawRows.length) return undefined;
  const changes: ApprovalSettingChange[] = [];
  for (const raw of rawRows) {
    const row = object(raw);
    const changeId = stringValue(row?.change_id).trim();
    if (!row || !changeId) return undefined;
    const sensitive = row.sensitive === true || row.redacted === true;
    changes.push({
      changeId,
      title: stringValue(row.title) || stringValue(row.setting),
      key: stringValue(row.key),
      scope: stringValue(row.scope),
      before: sensitive ? undefined : row.before,
      after: sensitive ? undefined : row.after,
      revertible: typeof row.revertible === "boolean" ? row.revertible : undefined,
      sensitive,
    });
  }
  return changes;
}

export function settingValueText(value: unknown): string {
  if (value === undefined) return "";
  if (typeof value === "string") return value;
  if (value === null) return "null";
  if (typeof value === "number" || typeof value === "boolean" || typeof value === "bigint") return String(value);
  try {
    return JSON.stringify(value) ?? "";
  } catch {
    return "";
  }
}

function managerHeaders(manager?: string): Record<string, string> | undefined {
  return manager ? { [MANAGER_HEADER]: manager } : undefined;
}

export function listSettingChanges(manager: string | undefined, before?: string): Promise<SettingChangesResponse> {
  return api<SettingChangesResponse>("/settings/changes", {
    query: { limit: "50", ...(before ? { before } : {}) },
    headers: managerHeaders(manager),
  });
}

export function revertSettingChange(manager: string | undefined, id: string): Promise<{ item: SettingChangeItem }> {
  return api<{ item: SettingChangeItem }>(`/settings/changes/${enc(id)}/revert`, {
    method: "POST",
    headers: managerHeaders(manager),
  });
}

/** Quick approval surfaces keep the old whole-batch meaning by selecting every id. */
export function withDefaultSelectedChanges(ix: Interaction, body: Record<string, unknown>): Record<string, unknown> {
  if (body.allow !== true || Object.hasOwn(body, "selected_change_ids")) return body;
  const changes = selectableSettingChanges(ix);
  if (!changes?.length) return body;
  return { ...body, selected_change_ids: changes.map((change) => change.changeId) };
}
