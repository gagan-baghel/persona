// Typed API client and pure helpers for Settings v2 Capabilities › Skills & Tools (#28440).
// Covers capability usage analytics, tri-state pinning, tool-visibility toggles, external MCP maintenance,
// and per-CLI capability inventory. Lives inside the lazy Settings v2 chunk so FIRST_SCREEN_BUDGET is untouched.
import { ApiError, api } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";

export type CapabilityUsageKind = "tool" | "mcp_server" | "skill" | "cli_tool";
export type CapabilityPinMode = "default" | "pinned" | "folded";
export type CapabilityVisibility = "allowed" | "disabled";
export type CapabilityLoadingState = "eager" | "folded" | "excluded" | "aggregate";
export type CapabilityRecommendation = "pin" | "fold" | "none";
export type CapabilityWindow = "7d" | "30d";
export type CapabilityScene = "all" | "main" | "ordinary" | "space" | "leader";

const CAPABILITY_LOADING_REASONS = ["default", "required", "pinned", "folded", "budget", "locked", "visibility"] as const;
export type CapabilityLoadingReason = (typeof CAPABILITY_LOADING_REASONS)[number];

function knownLoadingReason(value: unknown): CapabilityLoadingReason | undefined {
  return CAPABILITY_LOADING_REASONS.find((reason) => reason === value);
}

export const CAPABILITY_WINDOWS: readonly CapabilityWindow[] = ["7d", "30d"];
/** Editable scenes come first; all is the read-only overview and stays last. */
export const CAPABILITY_SCENES: readonly CapabilityScene[] = ["main", "leader", "ordinary", "space", "all"];

export interface CapabilityUsageCounts {
  calls_total: number;
  calls_direct: number;
  calls_folded: number;
  calls_error: number;
  calls_discovered?: number;
  fold_rate: number;
  error_rate: number;
  avg_duration_ms: number;
  last_used_at?: string;
}

export interface CapabilityUsageEntry extends CapabilityUsageCounts {
  name: string;
  kind: CapabilityUsageKind;
  source: string;
  schema_bytes: number;
  effective_state: CapabilityLoadingState;
  default_state: CapabilityLoadingState;
  pin_override: CapabilityPinMode;
  sensitive_locked: boolean;
  recommendation: CapabilityRecommendation;
  description?: string;
  visibility?: CapabilityVisibility;
  visibility_disabled?: boolean; // Older hubs send only this key.
  loading_reason?: CapabilityLoadingReason;
}

export interface CapabilityBudgetProjection {
  source: "reference" | "session";
  unit: "weighted_bytes";
  profiles: {
    client: "antigravity" | "claude_code" | "codex" | "unknown";
    startup_budget_bytes: number;
    discovery_budget_bytes: number;
    eager_context_bytes: number;
    discovery_spare_bytes: number;
    last_advertised?: {
      revision: string;
      used_bytes: number;
      promoted_count: number;
      remaining_bytes: number;
    };
  }[];
}


export interface CapabilityUsage {
  window: CapabilityWindow | string;
  start_day: string;
  end_day: string;
  scene: CapabilityScene | string;
  loading_scene: string;
  eager_context_bytes: number;
  recommended_budget_bytes: number;
  totals: CapabilityUsageCounts;
  items: CapabilityUsageEntry[];
  budget_projection?: CapabilityBudgetProjection;
}

export type ToolSurfaceMode = "legacy" | "compact";

export interface ToolSurfaceConfig {
  configured_mode: ToolSurfaceMode;
  effective_mode: ToolSurfaceMode;
  source: "default" | "settings" | "manager_file" | "load_all_tools";
  file_mode?: ToolSurfaceMode;
  includes_directions?: boolean;
}

export interface CapabilityPin {
  kind: CapabilityUsageKind;
  name: string;
  scene?: string;
  mode: CapabilityPinMode;
}

export interface CapabilityPinUpdate {
  kind?: CapabilityUsageKind;
  name?: string;
  scene?: string;
  mode?: CapabilityPinMode;
  updates?: CapabilityPin[];
  reset_all?: boolean;
}

export interface CapabilityPinning {
  overrides: CapabilityPin[];
}

export type ToolVisibilityRole = "main" | "leader" | "background" | "ordinary";

export interface ToolVisibilityRule {
  allowlist?: string[];
  denylist?: string[];
  expires_at?: string;
}

export interface ToolVisibilityPolicies {
  roles?: Partial<Record<ToolVisibilityRole, ToolVisibilityRule>>;
  sessions?: Array<Record<string, unknown>>;
}

interface ToolVisibilityEnvelope {
  tool_visibility: ToolVisibilityPolicies | null;
}

export type MCPServerSource = "custom" | "extension";
export type MCPTransport = "stdio" | "http";
/** Closed string enum required by PUT /api/v1/assistant/capabilities/mcp-servers. Never send booleans. */
export type MCPServerEnablement = "enabled" | "disabled";

export interface ManagedMCPServer {
  name: string;
  source: MCPServerSource;
  extension_id?: string;
  transport: MCPTransport;
  command?: string;
  url_host?: string;
  enabled: boolean;
  pin_mode: CapabilityPinMode;
  pin_override?: CapabilityPinMode;
  env_keys: string[];
  has_secrets: boolean;
}

export interface ManagedMCPServers {
  mcp_servers: ManagedMCPServer[];
  extensions_available: boolean;
}

export interface MCPServerUpdate {
  name: string;
  source: MCPServerSource;
  extension_id?: string;
  transport?: MCPTransport;
  command?: string;
  args?: string[];
  url?: string;
  env?: Record<string, string | null>;
  enabled?: MCPServerEnablement;
  pin_mode?: CapabilityPinMode;
  delete?: boolean;
}

export type PinnedSkillStatus = "included" | "truncated" | "over_budget" | "unavailable";

export interface PinnedSkillSummary {
  name: string;
  bytes: number;
  status: PinnedSkillStatus;
}

export interface PinnedSkillSummaries {
  bytes: number;
  limit_bytes: number;
  item_limit_bytes: number;
  items: PinnedSkillSummary[];
}

export type CLICapabilitiesStatus =
  | "ready"
  | "partial"
  | "no_config"
  | "offline"
  | "unavailable"
  | "unsupported";

export type CLIConfigStatus = "read" | "missing" | "invalid" | "unreadable";

export interface CLIConfigFile {
  path: string;
  status: CLIConfigStatus;
}

export type CLIToolCategory = "execution" | "files" | "search" | "web" | "coordination";

export interface CLIBuiltinTool {
  name: string;
  category: CLIToolCategory;
  description?: string;
}

export interface LocalMCPServer {
  name: string;
  transport: MCPTransport;
  command?: string;
  url_host?: string;
  source_path: string;
  env_keys: string[];
  enabled: boolean;
}

export interface CLICapabilities {
  launcher: string;
  engine?: string;
  status: CLICapabilitiesStatus;
  status_text?: string;
  tools: CLIBuiltinTool[];
  mcp_servers: LocalMCPServer[];
  config_files: CLIConfigFile[];
  pinned_skill_summaries?: PinnedSkillSummaries;
  write_boundary?: CLIWriteBoundary;
}

export interface CLIWriteBoundary {
  mode: "off" | "confirm" | "enforce";
  os_sandbox: boolean;
}

export interface CapabilityToolBytes {
  total_bytes: number;
  description_bytes: number;
  schema_bytes: number;
  schema_description_bytes: number;
  schema_structure_bytes: number;
  declaration_overhead_bytes?: number;
}

export interface CapabilityToolProperty {
  name: string;
  type: string;
  required: boolean;
  description: string;
  bytes: number;
}

export interface CapabilityToolInspection {
  kind: "tool";
  name: string;
  source: string;
  loading_scene: string;
  default_state: CapabilityLoadingState;
  effective_state: CapabilityLoadingState;
  pin_override: CapabilityPinMode;
  sensitive_locked: boolean;
  loading_reason?: CapabilityLoadingReason;
  description: string;
  input_schema: string;
  breakdown: CapabilityToolBytes;
  properties: CapabilityToolProperty[];
}

export type SkillInspectScope = "shared" | "cli";
export type SkillInspectSource = "builtin" | "extension" | "user" | "cli";
export type SkillInspectStatus = "ready" | "offline" | "unavailable" | "not_found";

export interface SkillInspectFile {
  path: string;
  size_bytes: number;
}

export interface CapabilitySkillInspection {
  kind: "skill";
  name: string;
  scope: SkillInspectScope;
  source?: SkillInspectSource;
  status: SkillInspectStatus;
  status_text?: string;
  total_bytes: number;
  files: SkillInspectFile[];
  active_file: string;
  content: string;
  content_bytes: number;
  truncated: boolean;
}

export type SkillInspectParams =
  | {
      name: string;
      scope: "shared";
      machineId?: string;
      file?: string;
    }
  | {
      name: string;
      scope: "cli";
      machineId: string;
      launcher: string;
      file?: string;
    };

export interface ToolByteBreakdownSegment {
  key: "description" | "schema_description" | "schema_structure" | "declaration_overhead";
  bytes: number;
  percent: number;
  widthPercent: number;
}

function scopedHeaders(manager: string, extra?: HeadersInit): Record<string, string> {
  return {
    ...Object.fromEntries(new Headers(extra)),
    [MANAGER_HEADER]: manager,
  };
}

export function isUnsupportedCapabilityError(err: unknown): boolean {
  return err instanceof ApiError && (err.status === 404 || err.status === 501);
}

/**
 * Older hubs return 404/501 when GET /api/v1/assistant/capabilities/inspect is not deployed.
 * New hubs return 404 with code "capability_tool_unknown" when the named tool does not exist.
 */
export function isUnsupportedCapabilityInspectError(err: unknown): boolean {
  if (!(err instanceof ApiError)) return false;
  if (err.status === 501) return true;
  return err.status === 404 && err.body?.code !== "capability_tool_unknown";
}

export function isInspectToolNotFoundError(err: unknown): boolean {
  return err instanceof ApiError && err.status === 404 && err.body?.code === "capability_tool_unknown";
}

export function isSensitiveLockedError(err: unknown): boolean {
  if (!(err instanceof ApiError)) return false;
  return err.status === 422 && (err.body?.code === "sensitive_tool_locked" || true);
}

const TOOL_SURFACE_PATH = "/assistant/capabilities/tool-surface";

export function getToolSurface(manager: string, signal: AbortSignal): Promise<ToolSurfaceConfig> {
  return api<ToolSurfaceConfig>(TOOL_SURFACE_PATH, { signal, headers: scopedHeaders(manager) });
}

export function putToolSurface(
  manager: string,
  mode: ToolSurfaceMode,
  expectedMode: ToolSurfaceMode,
): Promise<ToolSurfaceConfig> {
  return api<ToolSurfaceConfig>(TOOL_SURFACE_PATH, {
    method: "PUT",
    headers: scopedHeaders(manager),
    json: { mode, expected_mode: expectedMode },
  });
}

export async function getCapabilityUsage(
  manager: string,
  params: { window: CapabilityWindow; scene: CapabilityScene },
  signal?: AbortSignal,
): Promise<CapabilityUsage> {
  const q = new URLSearchParams({ window: params.window, scene: params.scene });
  const res = await api<CapabilityUsage>(`/assistant/capabilities/usage?${q.toString()}`, {
    signal,
    headers: scopedHeaders(manager),
  });
  const projection = res?.budget_projection;
  return {
    ...res,
    budget_projection: projection?.unit === "weighted_bytes"
      && (projection.source === "reference" || projection.source === "session")
      && Array.isArray(projection.profiles) ? projection : undefined,
    items: Array.isArray(res?.items) ? res.items.map((entry) => ({
      ...entry,
      loading_reason: knownLoadingReason(entry.loading_reason),
      visibility: "visibility" in entry
        ? (entry.visibility === "allowed" || entry.visibility === "disabled" ? entry.visibility : undefined)
        : entry.visibility_disabled === undefined ? undefined : entry.visibility_disabled ? "disabled" : "allowed",
    })) : [],
  };
}

export async function getCapabilityPinning(
  manager: string,
  signal?: AbortSignal,
): Promise<CapabilityPinning> {
  const res = await api<CapabilityPinning>("/assistant/capabilities/pinning", {
    signal,
    headers: scopedHeaders(manager),
  });
  return {
    overrides: Array.isArray(res?.overrides) ? res.overrides : [],
  };
}

export async function putCapabilityPinning(
  manager: string,
  update: CapabilityPinUpdate,
  signal?: AbortSignal,
): Promise<CapabilityPinning> {
  const res = await api<CapabilityPinning>("/assistant/capabilities/pinning", {
    method: "PUT",
    signal,
    headers: scopedHeaders(manager),
    body: JSON.stringify(update),
  });
  return {
    overrides: Array.isArray(res?.overrides) ? res.overrides : [],
  };
}

export async function getToolVisibility(
  manager: string,
  signal?: AbortSignal,
): Promise<ToolVisibilityPolicies> {
  const res = await api<ToolVisibilityEnvelope>("/assistant/tool-visibility", {
    signal,
    headers: scopedHeaders(manager),
  });
  return res?.tool_visibility ?? {};
}

export async function putToolVisibility(
  manager: string,
  policies: ToolVisibilityPolicies,
  signal?: AbortSignal,
): Promise<ToolVisibilityPolicies> {
  const res = await api<ToolVisibilityEnvelope>("/assistant/tool-visibility", {
    method: "PUT",
    signal,
    headers: scopedHeaders(manager),
    body: JSON.stringify({ tool_visibility: policies }),
  });
  return res?.tool_visibility ?? policies;
}

export async function getManagedMCPServers(
  manager: string,
  signal?: AbortSignal,
): Promise<ManagedMCPServers> {
  const res = await api<ManagedMCPServers>("/assistant/capabilities/mcp-servers", {
    signal,
    headers: scopedHeaders(manager),
  });
  return {
    mcp_servers: Array.isArray(res?.mcp_servers)
      ? res.mcp_servers.map((s) => ({ ...s, env_keys: Array.isArray(s.env_keys) ? s.env_keys : [] }))
      : [],
    extensions_available: Boolean(res?.extensions_available),
  };
}

export async function putManagedMCPServer(
  manager: string,
  update: MCPServerUpdate,
  signal?: AbortSignal,
): Promise<ManagedMCPServers> {
  const res = await api<ManagedMCPServers>("/assistant/capabilities/mcp-servers", {
    method: "PUT",
    signal,
    headers: scopedHeaders(manager),
    body: JSON.stringify(update),
  });
  return {
    mcp_servers: Array.isArray(res?.mcp_servers)
      ? res.mcp_servers.map((s) => ({ ...s, env_keys: Array.isArray(s.env_keys) ? s.env_keys : [] }))
      : [],
    extensions_available: Boolean(res?.extensions_available),
  };
}

export async function getCLICapabilities(
  manager: string,
  params: { machineId: string; launcher: string },
  signal?: AbortSignal,
): Promise<CLICapabilities> {
  const q = new URLSearchParams({ machine_id: params.machineId, launcher: params.launcher });
  const res = await api<CLICapabilities>(`/assistant/cli-capabilities?${q.toString()}`, {
    signal,
    headers: scopedHeaders(manager),
  });
  const boundary = res?.write_boundary;
  return {
    ...res,
    tools: Array.isArray(res?.tools) ? res.tools : [],
    mcp_servers: Array.isArray(res?.mcp_servers)
      ? res.mcp_servers.map((s) => ({ ...s, env_keys: Array.isArray(s.env_keys) ? s.env_keys : [] }))
      : [],
    config_files: Array.isArray(res?.config_files) ? res.config_files : [],
    write_boundary: boundary && (boundary.mode === "off" || boundary.mode === "confirm" || boundary.mode === "enforce")
      ? boundary : undefined,
    pinned_skill_summaries: res?.pinned_skill_summaries
      ? {
          ...res.pinned_skill_summaries,
          items: Array.isArray(res.pinned_skill_summaries.items) ? res.pinned_skill_summaries.items : [],
        }
      : undefined,
  };
}

function nonNegativeInt(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? Math.round(value) : 0;
}

export async function inspectToolCapability(
  manager: string,
  params: { name: string; scene?: CapabilityScene },
  signal?: AbortSignal,
): Promise<CapabilityToolInspection> {
  const q = new URLSearchParams({ kind: "tool", name: params.name });
  if (params.scene) q.set("scene", params.scene);
  const res = await api<CapabilityToolInspection>(`/assistant/capabilities/inspect?${q.toString()}`, {
    signal,
    headers: scopedHeaders(manager),
  });
  const rawBreakdown = res?.breakdown;
  const properties = Array.isArray(res?.properties)
    ? res.properties.map((p) => ({
        name: typeof p?.name === "string" ? p.name : "",
        type: typeof p?.type === "string" ? p.type : "",
        required: Boolean(p?.required),
        description: typeof p?.description === "string" ? p.description : "",
        bytes: nonNegativeInt(p?.bytes),
      }))
    : [];
  const fallbackState: CapabilityLoadingState = params.scene === "all" ? "aggregate" : "folded";
  return {
    kind: "tool",
    name: typeof res?.name === "string" && res.name ? res.name : params.name,
    source: typeof res?.source === "string" ? res.source : "",
    loading_scene: typeof res?.loading_scene === "string" ? res.loading_scene : (params.scene || "main"),
    default_state: res?.default_state ?? fallbackState,
    effective_state: res?.effective_state ?? fallbackState,
    pin_override: res?.pin_override ?? "default",
    sensitive_locked: Boolean(res?.sensitive_locked),
    loading_reason: knownLoadingReason(res?.loading_reason),
    description: typeof res?.description === "string" ? res.description : "",
    input_schema: typeof res?.input_schema === "string" ? res.input_schema : "",
    breakdown: {
      total_bytes: nonNegativeInt(rawBreakdown?.total_bytes),
      description_bytes: nonNegativeInt(rawBreakdown?.description_bytes),
      schema_bytes: nonNegativeInt(rawBreakdown?.schema_bytes),
      schema_description_bytes: nonNegativeInt(rawBreakdown?.schema_description_bytes),
      schema_structure_bytes: nonNegativeInt(rawBreakdown?.schema_structure_bytes),
      declaration_overhead_bytes: nonNegativeInt(rawBreakdown?.declaration_overhead_bytes) || undefined,
    },
    properties: sortToolPropertiesByBytes(properties),
  };
}

export async function inspectSkillCapability(
  manager: string,
  params: SkillInspectParams,
  signal?: AbortSignal,
): Promise<CapabilitySkillInspection> {
  const q = new URLSearchParams({
    kind: "skill",
    name: params.name,
    scope: params.scope,
  });
  if (params.machineId) q.set("machine_id", params.machineId);
  if (params.scope === "cli") {
    q.set("launcher", params.launcher);
  }
  if (params.file) q.set("file", params.file);
  const res = await api<CapabilitySkillInspection>(`/assistant/capabilities/inspect?${q.toString()}`, {
    signal,
    headers: scopedHeaders(manager),
  });
  const files = Array.isArray(res?.files)
    ? res.files
        .filter((f): f is SkillInspectFile => typeof f?.path === "string" && f.path.length > 0)
        .map((f) => ({ path: f.path, size_bytes: nonNegativeInt(f.size_bytes) }))
    : [];
  return {
    kind: "skill",
    name: typeof res?.name === "string" && res.name ? res.name : params.name,
    scope: res?.scope === "cli" ? "cli" : params.scope,
    source: res?.source,
    status: res?.status ?? "unavailable",
    status_text: typeof res?.status_text === "string" ? res.status_text : undefined,
    total_bytes: nonNegativeInt(res?.total_bytes),
    files: orderSkillInspectFiles(files),
    active_file: typeof res?.active_file === "string" ? res.active_file : (params.file || "SKILL.md"),
    content: typeof res?.content === "string" ? res.content : "",
    content_bytes: nonNegativeInt(res?.content_bytes),
    truncated: Boolean(res?.truncated),
  };
}

export function sortToolPropertiesByBytes(
  properties: readonly CapabilityToolProperty[],
): CapabilityToolProperty[] {
  return [...properties].sort((a, b) => (b.bytes - a.bytes) || a.name.localeCompare(b.name));
}

/** Keep SKILL.md first when present, followed by remaining files in stable order. */
export function orderSkillInspectFiles(files: readonly SkillInspectFile[]): SkillInspectFile[] {
  const entry = files.find((f) => f.path === "SKILL.md");
  if (!entry) return [...files];
  return [entry, ...files.filter((f) => f.path !== "SKILL.md")];
}

/** Pure helper computing proportional byte-breakdown segments for a Persona tool. */
export function computeToolByteBreakdown(breakdown: CapabilityToolBytes): ToolByteBreakdownSegment[] {
  const desc = nonNegativeInt(breakdown.description_bytes);
  const schemaDesc = nonNegativeInt(breakdown.schema_description_bytes);
  const schemaStruct = nonNegativeInt(breakdown.schema_structure_bytes);
  const overhead = nonNegativeInt(breakdown.declaration_overhead_bytes);
  const sum = desc + schemaDesc + schemaStruct + overhead;
  const raw: Array<{ key: ToolByteBreakdownSegment["key"]; bytes: number }> = [
    { key: "description", bytes: desc },
    { key: "schema_description", bytes: schemaDesc },
    { key: "schema_structure", bytes: schemaStruct },
  ];
  if (overhead > 0) raw.push({ key: "declaration_overhead", bytes: overhead });
  if (sum <= 0) {
    return raw.map((item) => ({ ...item, percent: 0, widthPercent: 0 }));
  }
  return raw.map((item) => {
    const exact = (item.bytes / sum) * 100;
    return {
      ...item,
      percent: item.bytes > 0 ? Math.max(1, Math.round(exact)) : 0,
      widthPercent: Number(exact.toFixed(2)),
    };
  });
}

/**
 * Map an editable Capabilities scene to the backend ToolVisibility role (matching server
 * tooltelemetry/catalog.go). The read-only all-scenes overview has no role and never writes.
 */
export function sceneToVisibilityRole(scene: CapabilityScene): ToolVisibilityRole | undefined {
  switch (scene) {
    case "space":
    case "ordinary":
      return "ordinary";
    case "leader":
      return "leader";
    case "main":
      return "main";
    case "all":
      return undefined;
  }
}

/** Pure helper: enable or disable one Persona tool for a role while preserving all other roles and session rules. */
export function applyToolVisibilityToggle(
  policies: ToolVisibilityPolicies | null | undefined,
  role: ToolVisibilityRole,
  toolName: string,
  enabled: boolean,
): ToolVisibilityPolicies {
  const existingRoles = policies?.roles ?? {};
  const currentRule = existingRoles[role] ?? {};
  const denylist = new Set(currentRule.denylist ?? []);
  const hasAllowlist = Array.isArray(currentRule.allowlist);
  const allowlist = hasAllowlist ? new Set(currentRule.allowlist) : null;

  if (enabled) {
    denylist.delete(toolName);
    if (allowlist) allowlist.add(toolName);
  } else {
    denylist.add(toolName);
    if (allowlist) allowlist.delete(toolName);
  }

  const nextRule: ToolVisibilityRule = {};
  if (allowlist) nextRule.allowlist = [...allowlist].sort();
  if (denylist.size > 0) nextRule.denylist = [...denylist].sort();
  if (currentRule.expires_at) nextRule.expires_at = currentRule.expires_at;

  const nextRoles: Partial<Record<ToolVisibilityRole, ToolVisibilityRule>> = { ...existingRoles };
  if (nextRule.allowlist !== undefined || (nextRule.denylist && nextRule.denylist.length > 0) || nextRule.expires_at) {
    nextRoles[role] = nextRule;
  } else {
    delete nextRoles[role];
  }

  const next: ToolVisibilityPolicies = {};
  if (Object.keys(nextRoles).length > 0) next.roles = nextRoles;
  if (policies?.sessions && policies.sessions.length > 0) next.sessions = policies.sessions;
  return next;
}

/** Build a pin update payload that cleanly clears inherited wildcard overrides when restoring Default in a specific scene. */
export function buildPinUpdatePayload(
  kind: CapabilityUsageKind,
  name: string,
  scene: CapabilityScene,
  mode: CapabilityPinMode,
  overrides: readonly CapabilityPin[],
): CapabilityPinUpdate {
  if (mode !== "default") {
    return scene === "all" ? { kind, name, mode } : { kind, name, scene, mode };
  }
  if (scene === "all") {
    const matching = overrides.filter((o) => o.kind === kind && o.name === name);
    if (matching.length > 1) {
      return {
        updates: matching.map((o) => ({ kind, name, scene: o.scene || "*", mode: "default" })),
      };
    }
    if (matching.length === 1) {
      return { kind, name, scene: matching[0].scene || "*", mode: "default" };
    }
    return { kind, name, mode: "default" };
  }
  const hasSceneOverride = overrides.some((o) => o.kind === kind && o.name === name && o.scene === scene);
  const hasWildcardOverride = overrides.some(
    (o) => o.kind === kind && o.name === name && (!o.scene || o.scene === "*"),
  );
  if (hasSceneOverride && hasWildcardOverride) {
    return {
      updates: [
        { kind, name, scene, mode: "default" },
        { kind, name, scene: "*", mode: "default" },
      ],
    };
  }
  if (!hasSceneOverride && hasWildcardOverride) {
    return { kind, name, scene: "*", mode: "default" };
  }
  return { kind, name, scene, mode: "default" };
}

export interface CustomMCPFormInput {
  name: string;
  transport: MCPTransport;
  command: string;
  argsText: string;
  url: string;
  enabled: boolean;
  pinMode: CapabilityPinMode;
  /** New or replacement environment variable values (blank values are skipped on edit so saved secrets remain intact). */
  envEntries: Array<{ key: string; value: string }>;
  /** Existing env keys explicitly marked for deletion (sent as `null`). */
  removedEnvKeys: readonly string[];
}

const ENV_KEY_PATTERN = /^[A-Za-z_][A-Za-z0-9_]*$/;

export function isValidMCPEnvKey(key: string): boolean {
  return key.length > 0 && key.length <= 255 && ENV_KEY_PATTERN.test(key);
}

export function isValidMCPServerName(name: string): boolean {
  const trimmed = name.trim();
  if (!trimmed || trimmed.length > 128) return false;
  if (trimmed === "." || trimmed === ".." || trimmed.includes("__")) return false;
  if (trimmed === "persona" || trimmed === "persona-desktop") return false;
  return /^[A-Za-z0-9][A-Za-z0-9._-]*$/.test(trimmed);
}

export function parseMCPArgs(raw: string): string[] {
  return raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0);
}

/**
 * Construct a wire-safe MCPServerUpdate for creating or editing a custom MCP server.
 * - Uses closed enum strings `"enabled" | "disabled"` (never boolean).
 * - Sends `null` for explicitly deleted env keys; omits unchanged secrets so they are never echoed or overwritten.
 * - Clears opposing transport fields when switching between stdio and http.
 */
export function buildCustomMCPServerUpdate(
  input: CustomMCPFormInput,
  existing?: ManagedMCPServer | null,
): MCPServerUpdate {
  const isEdit = Boolean(existing);
  const transportChanged = Boolean(existing && existing.transport !== input.transport);
  const update: MCPServerUpdate = {
    name: (existing ? existing.name : input.name).trim(),
    source: "custom",
    transport: input.transport,
    pin_mode: input.pinMode,
  };

  if (!isEdit || existing!.enabled !== input.enabled) {
    update.enabled = input.enabled ? "enabled" : "disabled";
  }

  if (input.transport === "stdio") {
    const cmd = input.command.trim();
    if (cmd) update.command = cmd;
    const args = parseMCPArgs(input.argsText);
    if (args.length > 0 || transportChanged) {
      update.args = args;
    }
    if (transportChanged) {
      update.url = "";
    }
    const envPatch: Record<string, string | null> = {};
    for (const key of input.removedEnvKeys) {
      const k = key.trim();
      if (k) envPatch[k] = null;
    }
    for (const entry of input.envEntries) {
      const k = entry.key.trim();
      if (!k || !entry.value) continue;
      envPatch[k] = entry.value;
    }
    if (Object.keys(envPatch).length > 0) {
      update.env = envPatch;
    }
  } else {
    const url = input.url.trim();
    if (url) update.url = url;
    if (transportChanged) {
      update.command = "";
      update.args = [];
      if (existing && existing.env_keys.length > 0) {
        const clearedEnv: Record<string, null> = {};
        for (const k of existing.env_keys) clearedEnv[k] = null;
        update.env = clearedEnv;
      }
    }
  }

  return update;
}

export function effectiveMCPPinMode(server: ManagedMCPServer): CapabilityPinMode {
  return server.pin_override || server.pin_mode || "default";
}

export function formatRatePercent(rate: number): string {
  if (!Number.isFinite(rate) || rate <= 0) return "0%";
  const pct = Math.min(100, Math.round(rate * 100));
  return `${pct}%`;
}

export function formatAvgDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return "—";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  return `${(ms / 1000).toFixed(1)} s`;
}
