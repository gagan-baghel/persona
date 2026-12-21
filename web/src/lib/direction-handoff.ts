// Direction conversation handoff client (#32597):
// POST /api/v1/assistant/directions/{id}/handoff
// Hands off or replaces an active conversation-backed direction with a fresh or existing conversation,
// carrying over summary/recent turns, direction metadata, open tasks, live Agents, and wakeup routing.
import { api, ApiError, enc } from "./api";
import { isBackgroundSupervisor } from "./background-supervisor";
import { isAside } from "./conversation-origins";
import { currentHeaders, ownerHeaders, sameManager } from "./manager-choice";
import type { AssistantInfo, Session } from "./types";

export { canHandoffDirection, type DirectionHandoffEligibilityOptions } from "./direction-handoff-gate";

export type DirectionHandoffCarry = "summary" | "none";
export type DirectionHandoffOldPolicy = "archive" | "keep";

export interface DirectionHandoffRequest {
  target_conversation_id?: string;
  carry?: DirectionHandoffCarry;
  old_conversation?: DirectionHandoffOldPolicy;
  prompt?: string;
  machine_id?: string;
  launcher?: string;
  model?: string;
  effort?: string;
  runtime?: string;
  channel?: string;
}

export interface DirectionHandoffResponse {
  ok: boolean;
  old_conversation_id: string;
  new_conversation_id: string;
  machine_id: string;
  carried: boolean;
  archived: boolean;
  transferred_todos: number;
  direction_name?: string;
  project?: string;
}

const DISALLOWED_TARGET_ORIGINS = new Set(["aside", "subagent", "meeting", "weekly_review"]);

export function directionHandoffPath(directionId: string): string {
  return `/assistant/directions/${enc(directionId)}/handoff`;
}

/** Builds a clean request payload matching server/internal/assistantwire/direction_handoff.go. */
export function buildDirectionHandoffBody(req: DirectionHandoffRequest = {}): DirectionHandoffRequest {
  const body: DirectionHandoffRequest = {};
  const target = req.target_conversation_id?.trim();
  const prompt = req.prompt?.trim();
  if (target && prompt) {
    throw new Error("prompt cannot be combined with target_conversation_id");
  }
  if (target) body.target_conversation_id = target;
  if (req.carry === "summary" || req.carry === "none") body.carry = req.carry;
  if (req.old_conversation === "archive" || req.old_conversation === "keep") body.old_conversation = req.old_conversation;
  if (prompt) body.prompt = prompt;
  const machineId = req.machine_id?.trim();
  if (machineId) body.machine_id = machineId;
  const launcher = req.launcher?.trim();
  if (launcher) body.launcher = launcher;
  const model = req.model?.trim();
  if (model) body.model = model;
  const effort = req.effort?.trim();
  if (effort) body.effort = effort;
  const runtime = req.runtime?.trim();
  if (runtime) body.runtime = runtime;
  const channel = req.channel?.trim();
  if (channel) body.channel = channel;
  return body;
}

/** Filters existing conversations that are eligible targets to take over `directionId`. */
export function eligibleDirectionHandoffTargets(
  conversations: readonly Session[],
  directionId: string,
  assistant?: Pick<AssistantInfo, "main" | "background_supervisor" | "leaders" | "manager"> | null,
): Session[] {
  const leaderSet = new Set(assistant?.leaders ?? []);
  return conversations.filter((c) => {
    if (!c.session_id || c.session_id === directionId) return false;
    if (assistant?.main && c.session_id === assistant.main) return false;
    if (isBackgroundSupervisor(assistant, c.session_id)) return false;
    if (leaderSet.has(c.session_id)) return false;
    if (c.assistant === false || c.archived || c.deleted || c.space || c.agent_introduced || c.is_subagent) return false;
    if (isAside(c)) return false;
    if (c.origin && DISALLOWED_TARGET_ORIGINS.has(c.origin)) return false;
    if (c.manager && assistant?.manager && !sameManager(c.manager, assistant.manager)) return false;
    return true;
  });
}

/** True when the hub answered 409 conversation_busy because the direction is working or compacting. */
export function isDirectionHandoffBusy(error: unknown): boolean {
  return error instanceof ApiError && error.status === 409 && error.code === "conversation_busy";
}

/** True when an older Persona server does not expose the direction handoff route. */
export function isDirectionHandoffRouteMissing(error: unknown): boolean {
  if (!(error instanceof ApiError)) return false;
  return error.status === 405 || (error.status === 404 && !error.isJson);
}

/** True when the server reports the direction is no longer active or not conversation-backed. */
export function isDirectionHandoffNotFound(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404 && error.isJson;
}

/** Calls POST /api/v1/assistant/directions/{id}/handoff and validates the receipt. */
export async function handoffDirection(
  directionId: string,
  req: DirectionHandoffRequest = {},
  opts: {
    manager?: string;
    headers?: HeadersInit;
    signal?: AbortSignal;
    isAuthContextCurrent?: () => boolean;
  } = {},
): Promise<DirectionHandoffResponse> {
  const trimmedId = directionId.trim();
  if (!trimmedId) throw new Error("direction id is required");
  const body = buildDirectionHandoffBody(req);
  const headers = opts.headers ?? ownerHeaders(opts.manager) ?? currentHeaders();
  const res = await api<Partial<DirectionHandoffResponse>>(directionHandoffPath(trimmedId), {
    method: "POST",
    json: body,
    headers,
    signal: opts.signal,
    ...(opts.headers || opts.manager ? { skipManagerSelection: true } : {}),
    ...(opts.isAuthContextCurrent ? { isAuthContextCurrent: opts.isAuthContextCurrent } : {}),
  });
  if (!res?.ok || typeof res.new_conversation_id !== "string" || !res.new_conversation_id.trim()) {
    throw new Error("invalid direction handoff response");
  }
  return {
    ok: true,
    old_conversation_id: typeof res.old_conversation_id === "string" && res.old_conversation_id ? res.old_conversation_id : trimmedId,
    new_conversation_id: res.new_conversation_id,
    machine_id: typeof res.machine_id === "string" ? res.machine_id : "",
    carried: res.carried === true,
    archived: res.archived === true,
    transferred_todos: typeof res.transferred_todos === "number" && Number.isFinite(res.transferred_todos) ? res.transferred_todos : 0,
    ...(typeof res.direction_name === "string" && res.direction_name ? { direction_name: res.direction_name } : {}),
    ...(typeof res.project === "string" && res.project ? { project: res.project } : {}),
  };
}
