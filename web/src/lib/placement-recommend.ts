// Read-only task-aware computer placement recommendations and headroom views.
// Wraps POST /api/v1/assistant/placement/recommend with request normalization,
// credential/sequence fencing (ABA race safety), and graceful fallback.
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { t } from "../i18n";
import { api, ApiError, credentialOwner, errorText, isAbort, subscribeCredentialOwner } from "./api";
import type { PlanTask, PlanTaskEdit } from "./feed";
import type {
  MachinePlacementHeadroom,
  PlacementRecommendation,
  PlacementRecommendRequest,
  PlacementRecommendResponse,
} from "./machine-resources";
import type { Machine } from "./types";

const MAX_CAPABILITIES = 16;
const MAX_CANDIDATES = 32;
const MAX_REQUIRED_CLIS = 16;
const VALID_WORKSPACE_MODES = new Set([
  "backend",
  "container",
  "new",
  "existing",
  "none",
  "scratch",
  "space",
]);

export type PlacementLoadStatus = "idle" | "loading" | "ready" | "unavailable" | "error";

export interface PlacementLoadState<T> {
  status: PlacementLoadStatus;
  data: T | null;
  error: string;
  retry: () => void;
}

/** Extracts the wire workspace_mode accepted by POST /api/v1/assistant/placement/recommend. */
export function taskWorkspaceMode(workspace: unknown): string {
  if (!workspace) return "";
  if (typeof workspace === "string") {
    const trimmed = workspace.trim();
    return VALID_WORKSPACE_MODES.has(trimmed) ? trimmed : "";
  }
  if (typeof workspace === "object") {
    const rec = workspace as Record<string, unknown>;
    if (typeof rec.mode === "string") {
      const mode = rec.mode.trim();
      if (VALID_WORKSPACE_MODES.has(mode)) return mode;
    }
    if ("backend" in rec && rec.backend) return "backend";
    if ("container" in rec && rec.container) return "container";
    if ("existing" in rec && typeof rec.existing === "string") return "existing";
    if ("new" in rec && rec.new !== undefined) return "new";
    if ("scratch" in rec && rec.scratch) return "scratch";
    if ("none" in rec && rec.none) return "none";
  }
  return "";
}

/** Whether a task's workspace binds it strictly to its assigned computer (mirrors server MachineLocalWorkspace). */
export function isTaskMachineLocal(
  task: Pick<PlanTask, "workspace" | "workspace_inferred" | "workspace_resolved">,
): boolean {
  if (task.workspace_resolved?.created || task.workspace_resolved?.reused) return true;
  const mode = taskWorkspaceMode(task.workspace);
  if (mode === "backend" || mode === "container" || mode === "space") return true;
  if (mode === "existing" && !task.workspace_inferred) return true;
  return false;
}

function dedupeTrimmed(values: readonly string[] | undefined, limit: number): string[] | undefined {
  if (!values?.length) return undefined;
  const unique: string[] = [];
  const seen = new Set<string>();
  for (const raw of values) {
    const v = raw.trim();
    if (!v || seen.has(v)) continue;
    seen.add(v);
    unique.push(v);
    if (unique.length >= limit) break;
  }
  return unique.length ? unique : undefined;
}

/** Builds a strict wire payload containing only fields accepted by Go's DisallowUnknownFields decoder. */
export function buildPlacementRecommendRequest(input: PlacementRecommendRequest): PlacementRecommendRequest {
  const out: PlacementRecommendRequest = {};
  const planId = input.plan_id?.trim();
  if (planId) out.plan_id = planId;
  if (typeof input.task_index === "number" && Number.isInteger(input.task_index) && input.task_index >= 0) {
    out.task_index = input.task_index;
  }
  const os = input.os?.trim();
  if (os) out.os = os;
  const capabilities = dedupeTrimmed(input.capabilities, MAX_CAPABILITIES);
  if (capabilities) out.capabilities = capabilities;
  if (input.require_hub) out.require_hub = true;
  const candidates = dedupeTrimmed(input.candidate_machines, MAX_CANDIDATES);
  if (candidates) out.candidate_machines = candidates;
  const requiredClis = dedupeTrimmed(input.required_clis, MAX_REQUIRED_CLIS);
  if (requiredClis) out.required_clis = requiredClis;
  const requiredRepoOrigin = input.required_repo_origin?.trim();
  if (requiredRepoOrigin) out.required_repo_origin = requiredRepoOrigin;
  const requiredEgressClass = input.required_egress_class?.trim();
  if (requiredEgressClass) out.required_egress_class = requiredEgressClass;
  const requiredSkillFingerprint = input.required_skill_fingerprint?.trim();
  if (requiredSkillFingerprint) out.required_skill_fingerprint = requiredSkillFingerprint;
  const launcher = input.launcher?.trim();
  if (launcher) out.launcher = launcher;
  const tier = input.tier?.trim();
  if (tier) out.tier = tier;
  const host = input.host?.trim();
  if (host) out.host = host;
  const pool = input.pool?.trim();
  if (pool) out.pool = pool;
  const cwd = input.cwd?.trim();
  if (cwd) out.cwd = cwd;
  const workspaceMode = input.workspace_mode?.trim();
  if (workspaceMode && VALID_WORKSPACE_MODES.has(workspaceMode)) out.workspace_mode = workspaceMode;
  if (input.check_cwd && out.cwd) out.check_cwd = true;
  return out;
}

/** Builds the task-aware recommendation request for a planned task (or its in-flight edited draft). */
export function buildTaskRecommendRequest(
  planId: string,
  taskIndex: number,
  task: Pick<PlanTask, "cwd" | "launcher" | "tier" | "host" | "pool" | "workspace" | "placement_constraints">,
  checkCwd = true,
): PlacementRecommendRequest {
  const constraints = task.placement_constraints;
  return buildPlacementRecommendRequest({
    plan_id: planId,
    task_index: taskIndex,
    os: constraints?.os,
    capabilities: constraints?.capabilities,
    require_hub: constraints?.require_hub,
    candidate_machines: constraints?.candidate_machines,
    required_clis: constraints?.required_clis,
    required_repo_origin: constraints?.required_repo_origin,
    required_egress_class: constraints?.required_egress_class,
    required_skill_fingerprint: constraints?.required_skill_fingerprint,
    launcher: task.launcher,
    tier: task.tier,
    host: task.host,
    pool: task.pool,
    cwd: task.cwd,
    workspace_mode: taskWorkspaceMode(task.workspace),
    check_cwd: checkCwd,
  });
}

function normalizeRecommendation(raw: unknown): PlacementRecommendation | null {
  if (!raw || typeof raw !== "object") return null;
  const rec = raw as Record<string, unknown>;
  if (typeof rec.machine_id !== "string" || !rec.machine_id) return null;
  const exclusions = Array.isArray(rec.exclusions)
    ? rec.exclusions.flatMap((item) => {
        if (!item || typeof item !== "object") return [];
        const entry = item as Record<string, unknown>;
        if (typeof entry.key !== "string" && typeof entry.reason !== "string") return [];
        return [{
          key: typeof entry.key === "string" ? entry.key : "",
          reason: typeof entry.reason === "string" ? entry.reason : "",
          ...(entry.args && typeof entry.args === "object" ? { args: entry.args as Record<string, unknown> } : {}),
        }];
      })
    : undefined;
  return {
    machine_id: rec.machine_id,
    name: typeof rec.name === "string" && rec.name ? rec.name : rec.machine_id,
    eligible: rec.eligible === true,
    ...(typeof rec.rank === "number" && rec.rank > 0 ? { rank: rec.rank } : {}),
    ...(rec.is_hub === true ? { is_hub: true } : {}),
    summary: typeof rec.summary === "string" ? rec.summary : "",
    headroom: rec.headroom && typeof rec.headroom === "object" ? (rec.headroom as MachinePlacementHeadroom) : null,
    ...(exclusions?.length ? { exclusions } : {}),
  };
}

/** Validates a POST /api/v1/assistant/placement/recommend JSON payload; returns null for older/unexpected responses. */
export function parsePlacementRecommendResponse(raw: unknown): PlacementRecommendResponse | null {
  if (!raw || typeof raw !== "object") return null;
  const rec = raw as Record<string, unknown>;
  if (!Array.isArray(rec.recommendations)) return null;
  return {
    auto_machine_id: typeof rec.auto_machine_id === "string" ? rec.auto_machine_id : "",
    auto_machine_name: typeof rec.auto_machine_name === "string" ? rec.auto_machine_name : "",
    auto_reason: typeof rec.auto_reason === "string" ? rec.auto_reason : "",
    hub_fallback: rec.hub_fallback === true,
    pinned_local: rec.pinned_local === true,
    pinned_reason: typeof rec.pinned_reason === "string" ? rec.pinned_reason : "",
    recommendations: rec.recommendations.flatMap((item) => {
      const parsed = normalizeRecommendation(item);
      return parsed ? [parsed] : [];
    }),
  };
}

/** Orders machines to match server placement recommendations (eligible best-first, then ineligible, then unlisted). */
export function rankMachinesByRecommendation<T extends Pick<Machine, "id">>(
  machines: readonly T[],
  recommendations?: readonly PlacementRecommendation[],
): T[] {
  if (!recommendations?.length) return [...machines];
  const byId = new Map(machines.map((m) => [m.id, m]));
  const eligible = recommendations
    .filter((r) => r.eligible)
    .sort((a, b) => (a.rank ?? Number.MAX_SAFE_INTEGER) - (b.rank ?? Number.MAX_SAFE_INTEGER));
  const ineligible = recommendations.filter((r) => !r.eligible);
  const ordered: T[] = [];
  const seen = new Set<string>();
  for (const r of [...eligible, ...ineligible]) {
    const match = byId.get(r.machine_id);
    if (match && !seen.has(match.id)) {
      seen.add(match.id);
      ordered.push(match);
    }
  }
  for (const m of machines) {
    if (!seen.has(m.id)) ordered.push(m);
  }
  return ordered;
}

/** Resolves the best display name for auto_machine_id from the recommendation payload or local machine inventory. */
export function resolveAutoMachineName(
  autoMachineId: string,
  autoMachineName: string | undefined,
  recommendations: readonly PlacementRecommendation[] | undefined,
  machines: readonly Pick<Machine, "id" | "name">[],
): string {
  const direct = autoMachineName?.trim();
  if (direct) return direct;
  if (!autoMachineId) return "";
  const rec = recommendations?.find((r) => r.machine_id === autoMachineId);
  if (rec?.name?.trim()) return rec.name.trim();
  const known = machines.find((m) => m.id === autoMachineId);
  if (known?.name?.trim()) return known.name.trim();
  return autoMachineId;
}

/** Formats concise byte headroom when a recommendation omits a preformatted summary. */
export function formatCompactBytes(bytes: number): string {
  const safe = Math.max(0, bytes);
  const gib = 1024 ** 3;
  if (safe >= gib) {
    const value = safe / gib;
    return `${value >= 10 ? Math.round(value) : Math.round(value * 10) / 10} GiB`;
  }
  const mib = 1024 ** 2;
  return `${Math.max(1, Math.round(safe / mib))} MiB`;
}

/** Returns the server-localized summary or a concise fallback derived from headroom / exclusions. */
export function formatRecommendationSummary(rec?: PlacementRecommendation | null): string {
  if (!rec) return "";
  if (rec.summary.trim()) return rec.summary.trim();
  if (!rec.eligible && rec.exclusions?.length) {
    return rec.exclusions.map((x) => x.reason.trim()).filter(Boolean).join(", ");
  }
  const h = rec.headroom;
  if (!h) return "";
  const parts: string[] = [];
  if (typeof h.memory_available_bytes === "number") {
    parts.push(t("assistant-tasks.placement_headroom_memory", { free: formatCompactBytes(h.memory_available_bytes) }));
  }
  const active = (typeof h.working_agents === "number" ? Math.max(0, h.working_agents) : 0) + Math.max(0, h.in_flight_claims ?? 0);
  if (typeof h.working_agents === "number" || (h.in_flight_claims ?? 0) > 0) {
    parts.push(t("assistant-tasks.placement_headroom_active", { count: active }));
  }
  if (typeof h.load_1m === "number" && typeof h.cores === "number" && h.cores > 0) {
    parts.push(t("assistant-tasks.placement_headroom_load", { load: h.load_1m.toFixed(1), cores: h.cores }));
  }
  return parts.join(t("assistant-tasks.list_separator"));
}

function isUnsupportedStatus(error: unknown): boolean {
  return error instanceof ApiError && (error.status === 401 || error.status === 403 || error.status === 404);
}

export async function fetchPlacementRecommendation(
  req: PlacementRecommendRequest,
  opts: { headers?: Record<string, string>; signal?: AbortSignal } = {},
): Promise<PlacementRecommendResponse | null> {
  const body = buildPlacementRecommendRequest(req);
  const raw = await api<unknown>("/assistant/placement/recommend", {
    method: "POST",
    json: body,
    headers: opts.headers,
    signal: opts.signal,
  });
  return parsePlacementRecommendResponse(raw);
}

function headersKey(headers?: Record<string, string>): string {
  if (!headers) return "";
  return JSON.stringify(Object.entries(headers).sort(([a], [b]) => a.localeCompare(b)));
}

/** Task-aware placement recommendations with ABA sequence fencing, unmount cancellation, and graceful fallback. */
export function usePlacementRecommend(
  req: PlacementRecommendRequest | null,
  opts: { enabled?: boolean; headers?: Record<string, string>; debounceMs?: number } = {},
): PlacementLoadState<PlacementRecommendResponse> {
  const credential = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const enabled = opts.enabled !== false && req !== null;
  const debounceMs = opts.debounceMs ?? 0;
  const normalized = useMemo(() => (req ? buildPlacementRecommendRequest(req) : null), [req]);
  const hKey = headersKey(opts.headers);
  const requestKey = enabled && normalized ? JSON.stringify([normalized, hKey, credential]) : "";
  const [reload, setReload] = useState(0);
  const activeKey = requestKey ? `${requestKey}#${reload}` : "";
  const [state, setState] = useState<{ key: string; status: PlacementLoadStatus; data: PlacementRecommendResponse | null; error: string }>({
    key: "",
    status: "idle",
    data: null,
    error: "",
  });
  const seqRef = useRef(0);
  const lastReloadRef = useRef(0);
  const hasLoadedRef = useRef(false);
  const headersRef = useRef(opts.headers);
  headersRef.current = opts.headers;
  const payloadRef = useRef(normalized);
  payloadRef.current = normalized;

  const retry = useCallback(() => setReload((n) => n + 1), []);

  useEffect(() => {
    if (!activeKey || !payloadRef.current) {
      hasLoadedRef.current = false;
      return;
    }
    const seq = ++seqRef.current;
    const owner = credentialOwner();
    const controller = new AbortController();
    const payload = payloadRef.current;
    const headers = headersRef.current;
    const isRetry = reload !== lastReloadRef.current;
    lastReloadRef.current = reload;
    const delay = !hasLoadedRef.current || isRetry ? 0 : debounceMs;
    hasLoadedRef.current = true;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const run = () => {
      void fetchPlacementRecommendation(payload, { headers, signal: controller.signal })
        .then((parsed) => {
          if (controller.signal.aborted || seq !== seqRef.current || owner !== credentialOwner()) return;
          if (!parsed) {
            setState({ key: activeKey, status: "unavailable", data: null, error: "" });
            return;
          }
          setState({ key: activeKey, status: "ready", data: parsed, error: "" });
        })
        .catch((err) => {
          if (controller.signal.aborted || isAbort(err) || seq !== seqRef.current || owner !== credentialOwner()) return;
          if (isUnsupportedStatus(err)) {
            setState({ key: activeKey, status: "unavailable", data: null, error: "" });
            return;
          }
          setState({ key: activeKey, status: "error", data: null, error: errorText(err) });
        });
    };

    if (delay > 0) timer = setTimeout(run, delay);
    else run();

    return () => {
      if (timer !== undefined) clearTimeout(timer);
      controller.abort();
    };
  }, [activeKey, debounceMs]);

  if (!activeKey) return { status: "idle", data: null, error: "", retry };
  if (state.key !== activeKey) return { status: "loading", data: null, error: "", retry };
  return { status: state.status, data: state.data, error: state.error, retry };
}

interface IndexedEntry {
  key: string;
  status: PlacementLoadStatus;
  data: PlacementRecommendResponse | null;
  error: string;
}

interface InFlightSlot {
  key: string;
  seq: number;
  controller: AbortController;
  timer?: ReturnType<typeof setTimeout>;
}

/** Per-task placement recommendations for a multi-task plan editor; only refetches tasks whose constraints changed. */
export function usePlanPlacementRecommendations(
  planId: string,
  tasks: readonly PlanTaskEdit[],
  originalTasks: readonly PlanTask[],
  opts: {
    coveredIndices?: ReadonlySet<number>;
    headers?: Record<string, string>;
    debounceMs?: number;
  } = {},
): Record<number, PlacementLoadState<PlacementRecommendResponse>> {
  const credential = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const debounceMs = opts.debounceMs ?? 200;
  const hKey = headersKey(opts.headers);
  const [reloads, setReloads] = useState<Record<number, number>>({});
  const [entries, setEntries] = useState<Record<number, IndexedEntry>>({});
  const headersRef = useRef(opts.headers);
  headersRef.current = opts.headers;
  const slotsRef = useRef<Map<number, InFlightSlot>>(new Map());
  const loadedOnceRef = useRef<Set<number>>(new Set());
  const lastReloadsRef = useRef<Map<number, number>>(new Map());
  const retryFnsRef = useRef<Map<number, () => void>>(new Map());

  const descriptors = tasks.map((task, index) => {
    const orig = originalTasks[index];
    if (orig?.skipped || opts.coveredIndices?.has(index)) return { index, activeKey: "", payload: null, reloadCount: 0 };
    const merged: Pick<PlanTask, "cwd" | "launcher" | "tier" | "host" | "pool" | "workspace" | "placement_constraints"> = {
      cwd: task.cwd,
      launcher: orig?.launcher,
      tier: orig?.tier,
      host: orig?.host,
      pool: orig?.pool,
      workspace: task.workspace !== undefined ? task.workspace : orig?.workspace,
      placement_constraints: orig?.placement_constraints,
    };
    const payload = buildTaskRecommendRequest(planId, index, merged, true);
    const reloadCount = reloads[index] ?? 0;
    const activeKey = `${JSON.stringify([payload, hKey, credential])}#${reloadCount}`;
    return { index, activeKey, payload, reloadCount };
  });

  const signature = descriptors.map((d) => `${d.index}:${d.activeKey}`).join("\u0000");
  const descriptorsRef = useRef(descriptors);
  descriptorsRef.current = descriptors;

  useEffect(() => {
    const slots = slotsRef.current;
    const current = descriptorsRef.current;
    const liveIndices = new Set(current.filter((d) => d.activeKey).map((d) => d.index));

    for (const [idx, slot] of slots.entries()) {
      if (!liveIndices.has(idx)) {
        if (slot.timer !== undefined) clearTimeout(slot.timer);
        slot.controller.abort();
        slots.delete(idx);
      }
    }

    for (const { index, activeKey, payload, reloadCount } of current) {
      if (!activeKey || !payload) continue;
      const existing = slots.get(index);
      if (existing?.key === activeKey) continue;
      if (existing) {
        if (existing.timer !== undefined) clearTimeout(existing.timer);
        existing.controller.abort();
      }
      const seq = (existing?.seq ?? 0) + 1;
      const controller = new AbortController();
      const owner = credentialOwner();
      const headers = headersRef.current;
      const isRetry = reloadCount !== (lastReloadsRef.current.get(index) ?? 0);
      lastReloadsRef.current.set(index, reloadCount);
      const delay = !loadedOnceRef.current.has(index) || isRetry ? 0 : debounceMs;
      loadedOnceRef.current.add(index);
      const slot: InFlightSlot = { key: activeKey, seq, controller };
      slots.set(index, slot);

      const run = () => {
        void fetchPlacementRecommendation(payload, { headers, signal: controller.signal })
          .then((parsed) => {
            const latest = slots.get(index);
            if (controller.signal.aborted || !latest || latest.seq !== seq || owner !== credentialOwner()) return;
            setEntries((prev) => ({
              ...prev,
              [index]: parsed
                ? { key: activeKey, status: "ready", data: parsed, error: "" }
                : { key: activeKey, status: "unavailable", data: null, error: "" },
            }));
          })
          .catch((err) => {
            const latest = slots.get(index);
            if (controller.signal.aborted || isAbort(err) || !latest || latest.seq !== seq || owner !== credentialOwner()) return;
            setEntries((prev) => ({
              ...prev,
              [index]: isUnsupportedStatus(err)
                ? { key: activeKey, status: "unavailable", data: null, error: "" }
                : { key: activeKey, status: "error", data: null, error: errorText(err) },
            }));
          });
      };

      if (delay > 0) slot.timer = setTimeout(run, delay);
      else run();
    }
  }, [signature, debounceMs]);

  useEffect(() => {
    const slots = slotsRef.current;
    return () => {
      for (const slot of slots.values()) {
        if (slot.timer !== undefined) clearTimeout(slot.timer);
        slot.controller.abort();
      }
      slots.clear();
    };
  }, []);

  const out: Record<number, PlacementLoadState<PlacementRecommendResponse>> = {};
  for (const { index, activeKey } of descriptors) {
    let retry = retryFnsRef.current.get(index);
    if (!retry) {
      retry = () => setReloads((prev) => ({ ...prev, [index]: (prev[index] ?? 0) + 1 }));
      retryFnsRef.current.set(index, retry);
    }
    if (!activeKey) {
      out[index] = { status: "idle", data: null, error: "", retry };
      continue;
    }
    const entry = entries[index];
    if (!entry || entry.key !== activeKey) {
      out[index] = { status: "loading", data: null, error: "", retry };
      continue;
    }
    out[index] = { status: entry.status, data: entry.data, error: entry.error, retry };
  }
  return out;
}
