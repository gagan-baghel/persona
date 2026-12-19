// Checkpoint worktree forks (Labs: workspace_checkpoint_rewind): fork a finished turn's hidden checkpoint into an
// isolated managed Git worktree on its own branch, start a candidate session there, then adopt the candidate or discard
// its worktree. Loaded only by the lazy fork dialog and candidate bar, so a default install makes no request.
import { api, ApiError, errorText, sessionPath } from "./api";
import { t } from "../i18n";

export type CheckpointForkState = "active" | "adopted" | "discarded";

export interface CheckpointFork {
  id: string;
  machine_id: string;
  source_session_id: string;
  source_turn: number;
  candidate_session_id: string;
  worktree_path: string;
  branch: string;
  root?: string;
  title?: string;
  parent_todo_id?: string;
  state: CheckpointForkState;
  role?: string;
  launcher?: string;
  runtime?: string;
  channel?: string;
  model?: string;
  effort?: string;
  readonly?: boolean;
  idempotency_key?: string;
  created_at: string;
  updated_at: string;
  revision?: number;
}

export interface CheckpointForkRequest {
  turn?: number;
  role?: string;
  prompt?: string;
  branch?: string;
  title?: string;
  parent_todo_id?: string;
  idempotency_key?: string;
}

export interface CheckpointForkResponse {
  fork: CheckpointFork;
  session?: { session_id?: string; [key: string]: unknown };
}

export interface CheckpointForkStateResponse {
  fork?: CheckpointFork;
}

export interface CheckpointForkResolveRequest {
  action: "adopt" | "discard";
  fork_id?: string;
  parent_todo_id?: string;
  discard_siblings?: boolean;
}

export interface CheckpointForkResolveResponse {
  fork: CheckpointFork;
  discarded?: CheckpointFork[];
  linked_todo_id?: string;
}

/** POST …/checkpoints/fork: materialize a candidate worktree from one turn's checkpoint and start its session. */
export async function forkCheckpoint(mid: string, sid: string, input: CheckpointForkRequest): Promise<CheckpointForkResponse> {
  return api<CheckpointForkResponse>(`${sessionPath(mid, sid)}/checkpoints/fork`, { method: "POST", json: input });
}

/** GET …/checkpoints/fork: the candidate record when this session is a fork candidate. */
export async function loadCheckpointFork(mid: string, sid: string, signal?: AbortSignal): Promise<CheckpointForkStateResponse> {
  return api<CheckpointForkStateResponse>(`${sessionPath(mid, sid)}/checkpoints/fork`, { signal });
}

/** POST …/checkpoints/fork/resolve: adopt a candidate or stop it and remove its worktree. */
export async function resolveCheckpointFork(mid: string, sid: string, input: CheckpointForkResolveRequest): Promise<CheckpointForkResolveResponse> {
  return api<CheckpointForkResolveResponse>(`${sessionPath(mid, sid)}/checkpoints/fork/resolve`, { method: "POST", json: input });
}

/** The hub's answer to a fork or resolution that did not happen, in words for the dialog, bar or toast. */
export function checkpointForkFailure(e: unknown): string {
  if (e instanceof ApiError) {
    switch (e.code) {
      case "workspace_checkpoint_rewind_off": return t("rewind.fork_lab_off");
      case "collaboration_roles_off": return t("rewind.fork_roles_off");
      case "role_unresolved": return t("rewind.fork_role_unresolved");
      case "checkpoint_not_found": return t("rewind.checkpoint_not_found");
      case "checkpoint_fork_not_found": return t("rewind.fork_not_found");
      case "fork_already_adopted": return t("rewind.fork_already_adopted");
      case "fork_already_discarded": return t("rewind.fork_already_discarded");
      case "todo_unavailable": return t("rewind.fork_todo_unavailable");
    }
    if (e.status === 403) return t("rewind.fork_needs_full_device");
    if ((e.status === 404 || e.status === 405) && e.code !== "gone") return t("rewind.fork_hub_unsupported");
  }
  return errorText(e);
}
