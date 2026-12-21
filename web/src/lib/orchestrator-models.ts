import type { AgentModel, LocalCLIDefault, OrchestratorConfig } from "./launcher-models";
import { cleanModelId, validModelId } from "./model-id";
import { modelName } from "./launcher-models";
import { effortTitle } from "./session-actions";
import { isOrchestratorModelId } from "./orchestrator-model-id";

export { isOrchestratorModelId };

const ROLE_EFFORT_ORDER = ["low", "medium", "high", "xhigh", "max"] as const;
const EFFORT_SUFFIX_NAME_RE = /\s*\((?:low|medium|high|xhigh|max)\)\s*$/i;

export interface OrchestratorRoleVariant {
  id: string;
  effort?: string;
  label: string;
  isDefault?: boolean;
}

export interface OrchestratorRoleFamily {
  baseId: string;
  name: string;
  variants: OrchestratorRoleVariant[];
}

export function isOrchestratorModelRow(
  row: Pick<AgentModel, "id" | "orchestrator"> | undefined | null,
): boolean {
  return Boolean(row && (row.orchestrator || isOrchestratorModelId(row.id)));
}

export function normalizeOrchestratorConfig(
  cfg?: OrchestratorConfig | null,
): OrchestratorConfig | undefined {
  if (!cfg) return undefined;
  const planner = cfg.planner?.trim() ?? "";
  const executor = cfg.executor?.trim() ?? "";
  if (!planner && !executor) return undefined;
  return {
    ...(planner ? { planner } : {}),
    ...(executor ? { executor } : {}),
  };
}

export function orchestratorConfigsEqual(
  a?: OrchestratorConfig | null,
  b?: OrchestratorConfig | null,
): boolean {
  const na = normalizeOrchestratorConfig(a);
  const nb = normalizeOrchestratorConfig(b);
  return (na?.planner ?? "") === (nb?.planner ?? "") && (na?.executor ?? "") === (nb?.executor ?? "");
}

function splitRoleVariant(id: string): { baseId: string; effort?: string } {
  const lower = id.toLowerCase();
  for (const level of ROLE_EFFORT_ORDER) {
    const suffix = `-${level}`;
    if (lower.endsWith(suffix) && id.length > suffix.length) {
      return { baseId: id.slice(0, id.length - suffix.length), effort: level };
    }
  }
  return { baseId: id };
}

function stripEffortFromName(name: string): string {
  const cleaned = name.replace(EFFORT_SUFFIX_NAME_RE, "").trim();
  return cleaned || name.trim();
}

function effortSortIndex(effort?: string): number {
  if (!effort) return -1;
  const idx = (ROLE_EFFORT_ORDER as readonly string[]).indexOf(effort.toLowerCase());
  return idx >= 0 ? idx : ROLE_EFFORT_ORDER.length;
}

export function groupOrchestratorRoleCandidates(models: readonly AgentModel[]): OrchestratorRoleFamily[] {
  const groups = new Map<string, OrchestratorRoleFamily>();

  const ensureGroup = (baseId: string, name: string): OrchestratorRoleFamily => {
    const key = baseId.toLowerCase();
    let group = groups.get(key);
    if (!group) {
      group = { baseId, name, variants: [] };
      groups.set(key, group);
    } else if (!group.name && name) {
      group.name = name;
    }
    return group;
  };

  const addVariant = (group: OrchestratorRoleFamily, variant: OrchestratorRoleVariant) => {
    if (group.variants.some((v) => v.id.toLowerCase() === variant.id.toLowerCase())) return;
    group.variants.push(variant);
  };

  for (const m of models) {
    if (!m.id || m.id === "default" || isOrchestratorModelRow(m)) continue;
    if (m.effort_models && Object.keys(m.effort_models).length > 0) {
      const baseName = stripEffortFromName(m.name || modelName(m));
      const group = ensureGroup(m.id, baseName);
      for (const [effort, targetId] of Object.entries(m.effort_models)) {
        if (!targetId || isOrchestratorModelId(targetId)) continue;
        addVariant(group, {
          id: targetId,
          effort,
          label: effortTitle(effort),
          isDefault: m.default_effort === effort,
        });
      }
      if (group.variants.length === 0) {
        addVariant(group, { id: m.id, label: m.name || m.id, isDefault: true });
      }
      continue;
    }

    const { baseId, effort } = splitRoleVariant(m.id);
    const rawName = m.name || modelName(m);
    const group = ensureGroup(baseId, effort ? stripEffortFromName(rawName) : rawName);
    addVariant(group, {
      id: m.id,
      effort,
      label: effort ? effortTitle(effort) : rawName,
      isDefault: effort ? effort === "high" : true,
    });
  }

  for (const group of groups.values()) {
    group.variants.sort((a, b) => effortSortIndex(a.effort) - effortSortIndex(b.effort));
  }
  return Array.from(groups.values());
}

export function resolveRoleCandidate(
  models: readonly AgentModel[],
  id: string | undefined,
): AgentModel | undefined {
  const target = id?.trim();
  if (!target) return undefined;
  return (
    models.find((m) => m.id === target) ??
    models.find((m) => m.aliases?.includes(target)) ??
    models.find((m) => m.id.toLowerCase() === target.toLowerCase())
  );
}

export function roleDisplayName(models: readonly AgentModel[], id: string | undefined): string {
  const target = id?.trim();
  if (!target) return "";
  const row = resolveRoleCandidate(models, target);
  if (row) return modelName(row);
  for (const family of groupOrchestratorRoleCandidates(models)) {
    const v = family.variants.find((item) => item.id.toLowerCase() === target.toLowerCase());
    if (v) {
      return v.effort ? `${family.name} (${v.label})` : family.name;
    }
  }
  return target;
}

export function selectedRoleFamily(
  families: readonly OrchestratorRoleFamily[],
  id: string | undefined,
): { family?: OrchestratorRoleFamily; variant?: OrchestratorRoleVariant; unlistedId?: string } {
  const target = id?.trim();
  if (!target) return {};
  for (const family of families) {
    const variant = family.variants.find((v) => v.id.toLowerCase() === target.toLowerCase());
    if (variant) return { family, variant };
  }
  return { unlistedId: target };
}

export function selectRoleVariantForFamily(
  family: OrchestratorRoleFamily,
  preferredEffort?: string,
): string {
  if (preferredEffort) {
    const match = family.variants.find(
      (v) => v.effort?.toLowerCase() === preferredEffort.toLowerCase(),
    );
    if (match) return match.id;
  }
  return (
    family.variants.find((v) => v.isDefault)?.id ??
    family.variants.find((v) => v.effort === "high")?.id ??
    family.variants.find((v) => v.effort === "medium")?.id ??
    family.variants[0]?.id ??
    ""
  );
}

export function resolveOrchestratorRoleDefaults({
  models,
  selectedModel,
  inherited,
  localDefault,
}: {
  models: readonly AgentModel[];
  selectedModel?: string;
  inherited?: OrchestratorConfig;
  localDefault?: LocalCLIDefault;
}): OrchestratorConfig | undefined {
  const row = resolveRoleCandidate(models, selectedModel);
  const planner =
    inherited?.planner?.trim() ||
    localDefault?.orchestrator?.planner?.trim() ||
    row?.orchestrator?.default_planner?.trim() ||
    "";
  const executor =
    inherited?.executor?.trim() ||
    localDefault?.orchestrator?.executor?.trim() ||
    row?.orchestrator?.default_executor?.trim() ||
    "";
  return normalizeOrchestratorConfig({ planner, executor });
}

export function validateRoleModelInput(
  raw: string,
  models: readonly AgentModel[],
): { id: string; problem?: "invalid" | "recursive" } {
  const trimmed = raw.trim();
  if (!trimmed) return { id: "" };
  const cleaned = cleanModelId(trimmed);
  if (!validModelId(cleaned)) return { id: trimmed, problem: "invalid" };
  const row = resolveRoleCandidate(models, cleaned);
  if (isOrchestratorModelId(cleaned) || isOrchestratorModelRow(row)) {
    return { id: cleaned, problem: "recursive" };
  }
  return { id: cleaned };
}

export function formatOrchestratorSummary(
  config: OrchestratorConfig | undefined,
  models: readonly AgentModel[] = [],
  labels: { planner: string; executor: string },
): string {
  const norm = normalizeOrchestratorConfig(config);
  if (!norm) return "";
  const parts: string[] = [];
  if (norm.planner) {
    parts.push(`${labels.planner}: ${roleDisplayName(models, norm.planner)}`);
  }
  if (norm.executor) {
    parts.push(`${labels.executor}: ${roleDisplayName(models, norm.executor)}`);
  }
  return parts.join(" · ");
}
