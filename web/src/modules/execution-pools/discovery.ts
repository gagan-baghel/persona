// Model discovery, per-machine native sign-in pulling, CLI gateway alias isolation,
// and effort-variant folding helpers scoped to the execution-pools module.
import { ApiError, errorText } from "../../lib/api";
import { executionChannels, type ChannelModel, type ExecutionCatalog } from "../../lib/execution";
import { effortVariantBase, launcherModels, type AgentModel } from "../../lib/launcher-models";
import { defaultVariant, groupVariants, variantName } from "../../lib/model-variant-groups";
import { refreshExecutionChannelModels, type NativeMachineModelGroup } from "./api";

export const ALL_MACHINES_SCOPE = "__all__";

const EFFORT_ORDER = ["minimal", "low", "medium", "high", "xhigh", "max", "ultra"] as const;

export const EFFORT_CHOICES: ReadonlyArray<string> = ["", "low", "medium", "high", "xhigh", "max"];

export function localModelsCacheKey(runtime: string, machineScope?: string): string {
  const rt = runtime.trim();
  const scope = machineScope?.trim() || ALL_MACHINES_SCOPE;
  return `${rt}@${scope}`;
}

export interface NativeMachineOption {
  id: string;
  name: string;
  online: boolean;
  kind?: string;
}

/** Returns online machines eligible for pulling a native runtime's local sign-in model catalog. */
export function nativeMachinesForTool(
  execCatalog: ExecutionCatalog | null,
  machines: ReadonlyArray<{ id: string; name?: string; online?: boolean; kind?: string }>,
  runtime: string,
  explicitMachines?: readonly string[],
): NativeMachineOption[] {
  const allow = explicitMachines?.length ? new Set(explicitMachines) : null;
  const nativeCh = runtime.trim() ? `native:${runtime.trim()}` : "";
  const catalogById = new Map((execCatalog?.machines ?? []).map((m) => [m.machine, m]));
  const nameById = new Map<string, string>();
  const onlineById = new Map<string, boolean>();
  const kindById = new Map<string, string>();
  const order: string[] = [];

  const register = (id: string, name?: string, online?: boolean, kind?: string) => {
    if (!id || (allow && !allow.has(id))) return;
    if (!order.includes(id)) order.push(id);
    if (name && !nameById.has(id)) nameById.set(id, name);
    if (online !== undefined) onlineById.set(id, online);
    if (kind && !kindById.has(id)) kindById.set(id, kind);
  };

  for (const m of machines) register(m.id, m.name || m.id, Boolean(m.online), m.kind);
  for (const m of execCatalog?.machines ?? []) {
    register(m.machine, m.name || m.machine, onlineById.get(m.machine) ?? m.online);
  }

  const onlineAll = order.filter((id) => onlineById.get(id));
  const withNative = nativeCh
    ? onlineAll.filter((id) => catalogById.get(id)?.channels?.includes(nativeCh))
    : onlineAll;
  const picked = withNative.length > 0 ? withNative : onlineAll;
  return picked.map((id) => ({
    id,
    name: nameById.get(id) || id,
    online: Boolean(onlineById.get(id)),
    kind: kindById.get(id),
  }));
}

/** Default single machine to pull local sign-in models from (hub-local kind preferred when eligible, else first online). */
export function defaultPullMachineForTool(
  execCatalog: ExecutionCatalog | null,
  machines: ReadonlyArray<{ id: string; name?: string; online?: boolean; kind?: string }>,
  runtime: string,
  explicitMachines?: readonly string[],
): string {
  const opts = nativeMachinesForTool(execCatalog, machines, runtime, explicitMachines);
  if (opts.length === 0) return "";
  const local = opts.find((m) => m.kind === "local" || m.id === "local");
  return local ? local.id : opts[0]!.id;
}

/**
 * Re-clamps a stored per-route pull-machine scope against the currently eligible online machines so
 * going offline or unchecking a machine in explicit member mode never leaves a stale target.
 */
export function clampPullMachineScope(
  storedScope: string | undefined,
  eligible: ReadonlyArray<{ id: string }>,
  defaultMachine: string,
): string {
  const clean = storedScope?.trim() ?? "";
  if (clean === ALL_MACHINES_SCOPE) {
    return eligible.length > 1 ? ALL_MACHINES_SCOPE : eligible[0]?.id || ALL_MACHINES_SCOPE;
  }
  if (clean && eligible.some((m) => m.id === clean)) {
    return clean;
  }
  return defaultMachine || eligible[0]?.id || ALL_MACHINES_SCOPE;
}

export interface FoldedModelOption {
  /** Base display ID (e.g. "gemini-4-neon" for effort-suffixed variants, or canonical ID for standalone models). */
  id: string;
  /** Human-readable name without effort qualifier (e.g. "Gemini 4 Neon"). */
  label: string;
  /** Supported thinking efforts in canonical order. */
  efforts: string[];
  /** Default effort level (prefers "medium" for folded variants). */
  defaultEffort: string;
  /** Present when effort levels are encoded as model ID suffixes; maps effort -> concrete variant ID. */
  variants?: Record<string, string>;
  /** All concrete backend model IDs represented by this option. */
  concreteIds: string[];
}

function effortRank(level: string): number {
  const idx = (EFFORT_ORDER as readonly string[]).indexOf(level);
  return idx < 0 ? EFFORT_ORDER.length : idx;
}

function sortEfforts(levels: readonly string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of levels) {
    const clean = raw.trim().toLowerCase();
    if (!clean || seen.has(clean)) continue;
    seen.add(clean);
    out.push(clean);
  }
  return out.sort((a, b) => effortRank(a) - effortRank(b));
}

function channelModelVariantLevel(m: ChannelModel): string | undefined {
  const def = m.default_effort?.trim().toLowerCase();
  if (def && effortVariantBase(m.canonical, def)) return def;
  for (const eff of m.efforts ?? []) {
    const clean = eff.trim().toLowerCase();
    if (clean && effortVariantBase(m.canonical, clean)) return clean;
  }
  for (const level of EFFORT_ORDER) {
    if (effortVariantBase(m.canonical, level)) return level;
  }
  return undefined;
}

function channelModelVariantBase(m: ChannelModel): string | undefined {
  const level = channelModelVariantLevel(m);
  return level ? effortVariantBase(m.canonical, level) : undefined;
}

/** Folds effort-suffixed model variants (e.g. gemini-4-neon-low/medium/high/xhigh) into one base option. */
export function foldChannelModels(models: readonly ChannelModel[]): FoldedModelOption[] {
  return groupVariants(models, channelModelVariantBase).map((group) => {
    if (group.length === 1) {
      const m = group[0]!;
      return {
        id: m.canonical,
        label: m.name?.trim() || m.canonical,
        efforts: sortEfforts(m.efforts ?? []),
        defaultEffort: m.default_effort?.trim().toLowerCase() || "",
        concreteIds: [m.canonical],
      };
    }
    const base = channelModelVariantBase(group[0]!) ?? group[0]!.canonical;
    const variants: Record<string, string> = {};
    const effortSet: string[] = [];
    for (const m of group) {
      const level = channelModelVariantLevel(m);
      if (level && !variants[level]) {
        variants[level] = m.canonical;
        effortSet.push(level);
      }
    }
    const efforts = sortEfforts(effortSet);
    const rec = defaultVariant(group, channelModelVariantLevel);
    const defaultEffort = (rec && channelModelVariantLevel(rec)) || efforts[0] || "";
    const label = variantName(
      group.map((m) => m.name?.trim() || m.canonical),
      base,
    );
    return {
      id: base,
      label,
      efforts,
      defaultEffort,
      variants,
      concreteIds: group.map((m) => m.canonical),
    };
  });
}

/** Picks the concrete backend model ID for an option given the route's chosen effort level. */
export function resolveConcreteModelForEffort(option: FoldedModelOption, effort: string): string {
  if (!option.variants) return option.id;
  const clean = effort.trim().toLowerCase();
  if (clean && option.variants[clean]) return option.variants[clean]!;
  if (clean && option.efforts.length > 0) {
    const targetRank = effortRank(clean);
    let best = option.efforts[0]!;
    let bestDist = Math.abs(effortRank(best) - targetRank);
    for (const candidate of option.efforts.slice(1)) {
      const dist = Math.abs(effortRank(candidate) - targetRank);
      if (dist < bestDist) {
        best = candidate;
        bestDist = dist;
      }
    }
    return option.variants[best] ?? option.concreteIds[0] ?? option.id;
  }
  return option.variants[option.defaultEffort] ?? option.concreteIds[0] ?? option.id;
}

/** Finds the folded option that owns a concrete model ID (or base ID). */
export function findFoldedOption(
  modelId: string,
  options: readonly FoldedModelOption[],
): FoldedModelOption | undefined {
  const clean = modelId.trim();
  if (!clean) return undefined;
  return options.find((opt) => opt.id === clean || opt.concreteIds.includes(clean));
}

/** Computes available thinking effort choices for a route based on the selected model or catalog options. */
export function effortsForRoute(
  selectedModel: string,
  options: readonly FoldedModelOption[],
  runtime: string,
): string[] {
  const matched = findFoldedOption(selectedModel, options);
  if (matched && matched.efforts.length > 0) {
    return ["", ...matched.efforts];
  }
  const withEfforts = options.filter((o) => o.efforts.length > 0);
  if (withEfforts.length > 0) {
    const merged = sortEfforts(withEfforts.flatMap((o) => o.efforts));
    if (merged.length > 0) return ["", ...merged];
  }
  if (runtime === "codex") {
    return ["", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"];
  }
  return [...EFFORT_CHOICES];
}

export interface LiveNativeModelsEntry {
  models: ChannelModel[];
  gatewayModels?: ChannelModel[];
  machines: string[];
  machineGroups?: NativeMachineModelGroup[];
}

export interface FoldedMachineModelGroup {
  machineId: string;
  machineName: string;
  source: string;
  nativeOptions: FoldedModelOption[];
  gatewayOptions: FoldedModelOption[];
}

export interface RouteModelCatalog {
  models: string[];
  options: FoldedModelOption[];
  gatewayOptions: FoldedModelOption[];
  machineGroups: FoldedMachineModelGroup[];
  live: boolean;
  machines: string[];
}

function isCLIGatewayModelId(m: ChannelModel): boolean {
  const id = m.canonical?.trim() ?? "";
  if (!id) return false;
  if (id.includes("/")) return true;
  const lowerName = (m.name ?? "").toLowerCase();
  return lowerName.includes("· super relay") || lowerName.includes("· routing group");
}

export function splitNativeModelsList(models: readonly ChannelModel[]): {
  native: ChannelModel[];
  gateway: ChannelModel[];
} {
  const native: ChannelModel[] = [];
  const gateway: ChannelModel[] = [];
  for (const m of models) {
    if (isCLIGatewayModelId(m)) gateway.push(m);
    else native.push(m);
  }
  return { native, gateway };
}

/** Resolves available folded models, per-machine groups, and isolated CLI gateway aliases for one route. */
export function resolveRouteModelCatalog(
  route: { mode: "local" | "gateway" | "api"; runtime: string; channel: string },
  execCatalog: ExecutionCatalog | null,
  liveLocalModels: Record<string, LiveNativeModelsEntry> = {},
  liveGatewayModels: Record<string, ChannelModel[]> = {},
  machineScope?: string,
): RouteModelCatalog {
  const rawModels: ChannelModel[] = [];
  const rawGatewayModels: ChannelModel[] = [];
  const seen = new Set<string>();
  const seenGateway = new Set<string>();

  const pushModel = (m: ChannelModel, target: ChannelModel[], targetSeen: Set<string>) => {
    const clean = m.canonical?.trim();
    if (!clean || clean === "default") return;
    const key = clean.toLowerCase();
    if (targetSeen.has(key)) return;
    targetSeen.add(key);
    target.push({ ...m, canonical: clean });
  };

  let machines: string[] = [];
  let machineGroups: FoldedMachineModelGroup[] = [];

  if (route.mode === "local") {
    const rt = route.runtime.trim();
    const scope = machineScope?.trim();
    const ingestLiveEntry = (liveEntry: LiveNativeModelsEntry | undefined) => {
      if (!liveEntry) return;
      machines = liveEntry.machines;
      if (liveEntry.machineGroups?.length) {
        machineGroups = liveEntry.machineGroups.map((g) => {
          const split = splitNativeModelsList(g.models ?? []);
          const gwCombined = [...split.gateway, ...(g.gateway_models ?? [])];
          for (const m of split.native) pushModel(m, rawModels, seen);
          for (const m of gwCombined) pushModel(m, rawGatewayModels, seenGateway);
          return {
            machineId: g.machine_id,
            machineName: g.machine_name?.trim() || g.machine_id,
            source: g.source || (gwCombined.length > 0 ? "native+cli_gateway" : "native"),
            nativeOptions: foldChannelModels(split.native),
            gatewayOptions: foldChannelModels(gwCombined),
          };
        });
      } else {
        const split = splitNativeModelsList(liveEntry.models ?? []);
        for (const m of split.native) pushModel(m, rawModels, seen);
        for (const m of [...split.gateway, ...(liveEntry.gatewayModels ?? [])]) {
          pushModel(m, rawGatewayModels, seenGateway);
        }
      }
    };

    if (scope && scope !== ALL_MACHINES_SCOPE) {
      ingestLiveEntry(liveLocalModels[localModelsCacheKey(rt, scope)]);
    } else {
      const liveEntry =
        liveLocalModels[localModelsCacheKey(rt, ALL_MACHINES_SCOPE)] ??
        liveLocalModels[rt];
      ingestLiveEntry(liveEntry);
      if (rawModels.length === 0 && rawGatewayModels.length === 0 && rt) {
        const supply = execCatalog?.channels?.find((c) => c.name === `native:${rt}`);
        const split = splitNativeModelsList(supply?.models ?? []);
        for (const m of split.native) pushModel(m, rawModels, seen);
        for (const m of split.gateway) pushModel(m, rawGatewayModels, seenGateway);
      }
    }
  } else if (route.channel.trim()) {
    const chName = route.channel.trim();
    for (const m of liveGatewayModels[chName] ?? []) pushModel(m, rawModels, seen);
    const supply = execCatalog?.channels?.find((c) => c.name === chName);
    for (const m of supply?.models ?? []) pushModel(m, rawModels, seen);
  }

  return {
    models: rawModels.map((m) => m.canonical),
    options: foldChannelModels(rawModels),
    gatewayOptions: foldChannelModels(rawGatewayModels),
    machineGroups,
    live: rawModels.length > 0 || rawGatewayModels.length > 0,
    machines,
  };
}

export type PoolModelFetchErrorKind =
  | "quota_exhausted"
  | "node_offline"
  | "native_auth_or_empty"
  | "gateway_error";

export interface PoolModelFetchIssue {
  kind: PoolModelFetchErrorKind;
  detail: string;
}

const QUOTA_ERROR_CODES = new Set(["quota_exhausted", "rate_limited", "rate_limit_exceeded"]);
const OFFLINE_ERROR_CODES = new Set(["node_offline", "all_offline", "machine_offline", "err_all_offline"]);
const AUTH_EMPTY_ERROR_CODES = new Set([
  "not_logged_in",
  "native_not_logged_in",
  "auth_required",
  "models_empty",
  "unauthenticated",
]);

/** Classifies model discovery/refresh errors into quota, offline node, native auth/empty, or gateway failures. */
export function classifyPoolModelFetchError(err: unknown): PoolModelFetchIssue {
  const detail = errorText(err);
  const status = err instanceof ApiError ? err.status : 0;
  const code = (err instanceof ApiError ? err.code : "")?.toLowerCase() ?? "";

  if (
    status === 429 ||
    QUOTA_ERROR_CODES.has(code) ||
    /\b429\b|quota[_\s-]?exhausted|rate[_\s-]?limit|usage limit/i.test(detail)
  ) {
    return { kind: "quota_exhausted", detail };
  }
  if (
    status === 503 ||
    OFFLINE_ERROR_CODES.has(code) ||
    /\ball offline\b|no online|node.*offline|computer.*offline|machine.*offline/i.test(detail)
  ) {
    return { kind: "node_offline", detail };
  }
  if (
    status === 401 ||
    status === 403 ||
    AUTH_EMPTY_ERROR_CODES.has(code) ||
    /not[_\s-]?logged[_\s-]?in|unauthenticated|unauthorized|sign[_\s-]?in|login.*expired|no models/i.test(detail)
  ) {
    return { kind: "native_auth_or_empty", detail };
  }
  return { kind: "gateway_error", detail };
}

export interface NativeModelsDiscoverResult {
  models: ChannelModel[];
  gatewayModels: ChannelModel[];
  machines: string[];
  byMachine?: Record<string, ChannelModel[]>;
  machineGroups?: NativeMachineModelGroup[];
  code?: string;
  reason?: string;
}

function agentModelsToChannelModels(rows: readonly AgentModel[]): ChannelModel[] {
  const seen = new Set<string>();
  const out: ChannelModel[] = [];
  for (const row of rows) {
    if (row.custom) continue;
    const id = row.id?.trim();
    if (!id || id.toLowerCase() === "default") continue;
    const key = id.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push({
      canonical: id,
      name: row.name?.trim() || undefined,
      efforts: row.efforts?.length ? [...row.efforts] : undefined,
      default_effort: row.default_effort?.trim() || undefined,
    });
  }
  return out;
}

function mergeChannelModelLists(base: readonly ChannelModel[], incoming: readonly ChannelModel[]): ChannelModel[] {
  const out = base.map((m) => ({ ...m }));
  const idxByKey = new Map<string, number>();
  out.forEach((m, i) => idxByKey.set(m.canonical.toLowerCase(), i));
  for (const m of incoming) {
    const key = m.canonical.trim().toLowerCase();
    if (!key) continue;
    const idx = idxByKey.get(key);
    if (idx !== undefined) {
      if (!out[idx]!.name && m.name) out[idx]!.name = m.name;
      if (!out[idx]!.efforts?.length && m.efforts?.length) out[idx]!.efforts = [...m.efforts];
      if (!out[idx]!.default_effort && m.default_effort) out[idx]!.default_effort = m.default_effort;
      continue;
    }
    idxByKey.set(key, out.length);
    out.push({ ...m });
  }
  return out;
}

/**
 * Fetches models for a native local sign-in runtime across the requested online machines using the core's
 * existing per-machine launcherModels endpoint, isolating CLI gateway aliases client-side inside this module.
 */
export async function discoverNativeModels(
  runtime: string,
  opts: {
    machines?: ReadonlyArray<{ id: string; name?: string }>;
    refresh?: boolean;
    signal?: AbortSignal;
  } = {},
): Promise<NativeModelsDiscoverResult> {
  opts.signal?.throwIfAborted();
  const targets = (opts.machines ?? []).filter((m) => m.id.trim() !== "");
  if (targets.length === 0) {
    throw new ApiError(503, "no online computer available", { code: "node_offline" });
  }

  let mergedNative: ChannelModel[] = [];
  let mergedGateway: ChannelModel[] = [];
  const queried: string[] = [];
  const byMachine: Record<string, ChannelModel[]> = {};
  const machineGroups: NativeMachineModelGroup[] = [];
  let firstErr: unknown = null;
  let succeeded = 0;

  for (const target of targets) {
    opts.signal?.throwIfAborted();
    try {
      const res = await launcherModels(target.id, runtime, {
        refresh: opts.refresh ?? true,
        signal: opts.signal,
        dedupe: false,
      });
      opts.signal?.throwIfAborted();
      if (!res) {
        if (firstErr === null) {
          firstErr = new ApiError(401, "local sign-in returned no model list", { code: "models_empty" });
        }
        continue;
      }
      succeeded++;
      if (!queried.includes(target.id)) queried.push(target.id);
      const converted = agentModelsToChannelModels(res.models ?? []);
      const split = splitNativeModelsList(converted);
      byMachine[target.id] = split.native;
      const source =
        split.gateway.length > 0
          ? split.native.length > 0
            ? "native+cli_gateway"
            : "cli_gateway"
          : "native";
      machineGroups.push({
        machine_id: target.id,
        machine_name: target.name?.trim() || target.id,
        launcher: runtime,
        source,
        models: split.native,
        gateway_models: split.gateway.length > 0 ? split.gateway : undefined,
      });
      mergedNative = mergeChannelModelLists(mergedNative, split.native);
      mergedGateway = mergeChannelModelLists(mergedGateway, split.gateway);
    } catch (err) {
      if (opts.signal?.aborted) throw err;
      if (firstErr === null) firstErr = err;
    }
  }

  if (succeeded === 0 && firstErr !== null) {
    throw firstErr;
  }

  const empty = mergedNative.length === 0 && mergedGateway.length === 0;
  return {
    models: mergedNative,
    gatewayModels: mergedGateway,
    machines: queried,
    byMachine,
    machineGroups,
    code: empty ? "models_empty" : undefined,
    reason: empty ? "local sign-in returned no models" : undefined,
  };
}

/** Refreshes a managed API gateway channel's model catalog and returns its updated model rows. */
export async function discoverGatewayModels(
  channelName: string,
  opts: { signal?: AbortSignal } = {},
): Promise<ChannelModel[]> {
  await refreshExecutionChannelModels(channelName, { signal: opts.signal });
  const catalog = await executionChannels();
  const channel = catalog.channels.find((c) => c.name === channelName);
  return Array.isArray(channel?.models) ? channel.models : [];
}
