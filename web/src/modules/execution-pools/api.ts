// Execution pools and device topology zones client (docs/assistant/execution-pools.md):
// reads and saves the pools the owner saved with optimistic revision checking, manages pure topology zones,
// and resolves pool targets (including per-machine directory translation).
import { api, enc } from "../../lib/api";
import { clearExecutionCatalogCache, type ChannelModel, type CombinationLevel, type CombinationVerdict, type ExecutionSpec } from "../../lib/execution";

export type ExecutionPoolKind = "node" | "api";
export type ExecutionPoolMemberMode = "auto_matching" | "explicit";
export type ExecutionPoolSource = "explicit";

export interface ExecutionPoolCandidate {
  spec?: ExecutionSpec;
  launcher?: string;
  speed?: string;
  permission_mode?: string;
}

export interface ExecutionPoolConfig {
  id: string;
  name?: string;
  description?: string;
  kind?: ExecutionPoolKind;
  member_mode?: ExecutionPoolMemberMode;
  machines?: string[];
  spec?: ExecutionSpec;
  launcher?: string;
  speed?: string;
  permission_mode?: string;
  candidates?: ExecutionPoolCandidate[];
  aliases?: string[];
  max_concurrent_tasks?: number;
  source?: ExecutionPoolSource;
  legacy_ref?: string;
  updated?: string;
}

export interface ExecutionPoolView extends ExecutionPoolConfig {
  ready_machines: string[];
  active_tasks: number;
  available_slots: number;
}

export interface ExecutionPoolRevision {
  revision: number;
  at: string;
  action: string;
  pool?: string;
  ids: string[];
}

export interface ExecutionPoolCatalogView {
  revision: number;
  pools: ExecutionPoolView[];
  rollbacks: ExecutionPoolRevision[];
}

export interface ExecutionPoolResolveRequest {
  pool: string;
  project?: string;
  sticky_machine?: string;
  allowed_machines?: string[];
  machine_dirs?: Record<string, string>;
  spec_override?: ExecutionSpec;
}

export interface ExecutionPoolCandidateCheck {
  machine?: string;
  online?: boolean;
  candidate: number;
  launcher?: string;
  spec?: ExecutionSpec;
  level: CombinationLevel;
  headroom_known?: boolean;
  headroom_percent?: number;
  reason?: string;
}

export interface ExecutionPoolResolveResult {
  pool_id: string;
  pool_name?: string;
  kind: ExecutionPoolKind;
  matched_project?: string;
  allowed_machines?: string[];
  resolved_cwd?: string;
  machine?: string;
  sticky_hit?: boolean;
  candidate: number;
  of: number;
  spec: ExecutionSpec;
  launcher?: string;
  speed?: string;
  permission_mode?: string;
  reason: string;
  verdict: CombinationVerdict;
  active_tasks: number;
  max_concurrent_tasks?: number;
  saturated?: boolean;
  checks?: ExecutionPoolCandidateCheck[];
}

export interface TopologyZone {
  id: string;
  name?: string;
  description?: string;
  machines?: string[];
}

export interface ProjectRoute {
  id: string;
  name?: string;
  match?: string;
  zone?: string;
  machines?: string[];
  default_pool?: string;
}

export interface ExecutionTopologyView {
  revision: number;
  zones: TopologyZone[];
  project_routes: ProjectRoute[];
}

export const executionPools = (opts?: { dedupe?: boolean }) =>
  api<ExecutionPoolCatalogView>("/execution/pools", opts?.dedupe === false ? { dedupe: false } : undefined);

export const saveExecutionPool = (pool: ExecutionPoolConfig, revision?: number) =>
  api<{ ok: boolean; pool: ExecutionPoolConfig; revision: number }>(`/execution/pools/${enc(pool.id)}`, {
    method: "PUT",
    json: { ...pool, ...(revision !== undefined ? { revision } : {}) },
  });

export const deleteExecutionPool = (id: string, revision: number) =>
  api<{ ok: boolean; revision: number }>(`/execution/pools/${enc(id)}?revision=${encodeURIComponent(String(revision))}`, {
    method: "DELETE",
  });

export const rollbackExecutionPools = (revision?: number) =>
  api<{ ok: boolean; revision: number }>("/execution/pools/rollback", {
    method: "POST",
    json: revision !== undefined ? { revision } : {},
  });

export const resolveExecutionPool = (req: ExecutionPoolResolveRequest) =>
  api<ExecutionPoolResolveResult>("/execution/pools/resolve", {
    method: "POST",
    json: req,
  });

export const executionTopology = () => api<ExecutionTopologyView>("/execution/topology");

export interface NativeMachineModelGroup {
  machine_id: string;
  machine_name?: string;
  launcher?: string;
  source?: string;
  models: ChannelModel[];
  gateway_models?: ChannelModel[];
}

export interface RefreshExecutionChannelModelsResult {
  ok?: boolean;
  channel?: string;
  models?: ChannelModel[];
  gateway_models?: ChannelModel[];
  machines?: string[];
  by_machine?: Record<string, ChannelModel[]>;
  machine_groups?: NativeMachineModelGroup[];
  code?: string;
  reason?: string;
}

export const refreshExecutionChannelModels = (
  name: string,
  opts?: { machines?: string[]; refresh?: boolean; signal?: AbortSignal },
) => {
  clearExecutionCatalogCache();
  const machines = opts?.machines?.map((m) => m.trim()).filter(Boolean);
  return api<RefreshExecutionChannelModelsResult>(`/execution/channels/${enc(name)}/refresh-models`, {
    method: "POST",
    signal: opts?.signal,
    timeout: 75_000,
    json: {
      ...(machines?.length ? { machines } : {}),
      ...(opts?.refresh !== undefined ? { refresh: opts.refresh } : {}),
    },
  });
};

export const saveExecutionTopology = (
  payload: { zones: TopologyZone[]; project_routes?: ProjectRoute[] },
  revision?: number,
) =>
  api<{ ok: boolean; revision: number; zones: TopologyZone[]; project_routes: ProjectRoute[] }>("/execution/topology", {
    method: "PUT",
    json: { ...payload, ...(revision !== undefined ? { revision } : {}) },
  });
