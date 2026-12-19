/**
 * HarmonyOS Driver Descriptor wire contract, built-in table, alias folding,
 * unified resolver ("descriptor first -> static table fallback"), brand/title/
 * resume/mode/effort helpers, and unified TakeoverCapability contract.
 *
 * Source of truth:
 *   - server/internal/proto/driver.go (`DriverDescriptorWire` & closed enums)
 *   - server/internal/agentexec/builtin/descriptors.go (four built-in drivers)
 *
 * Zero ArkUI imports; strict ArkTS compatible and Node host-testable.
 */

export const DRIVER_DESCRIPTOR_VERSION: number = 1;

// ---------------------------------------------------------------------------
// Closed wire enums with explicit unknown case ('')
// ---------------------------------------------------------------------------

export type DriverFamily = '' | 'claude' | 'codex' | 'agy' | 'traex';
export const DRIVER_FAMILY_UNKNOWN: DriverFamily = '';
export const DRIVER_FAMILY_CLAUDE: DriverFamily = 'claude';
export const DRIVER_FAMILY_CODEX: DriverFamily = 'codex';
export const DRIVER_FAMILY_AGY: DriverFamily = 'agy';
export const DRIVER_FAMILY_TRAEX: DriverFamily = 'traex';

export const BUILTIN_DRIVER_FAMILIES: readonly DriverFamily[] = [
  DRIVER_FAMILY_CLAUDE,
  DRIVER_FAMILY_CODEX,
  DRIVER_FAMILY_AGY,
  DRIVER_FAMILY_TRAEX
];

export function parseDriverFamily(raw: string | undefined | null): DriverFamily {
  if (typeof raw !== 'string') return DRIVER_FAMILY_UNKNOWN;
  switch (raw) {
    case 'claude': return DRIVER_FAMILY_CLAUDE;
    case 'codex': return DRIVER_FAMILY_CODEX;
    case 'agy': return DRIVER_FAMILY_AGY;
    case 'traex': return DRIVER_FAMILY_TRAEX;
    default: return DRIVER_FAMILY_UNKNOWN;
  }
}

export function isKnownDriverFamily(family: DriverFamily): boolean {
  return family !== DRIVER_FAMILY_UNKNOWN;
}

export type DriverProtocol = '' | 'cli' | 'app-server' | 'acp';
export const DRIVER_PROTOCOL_UNKNOWN: DriverProtocol = '';
export const DRIVER_PROTOCOL_CLI: DriverProtocol = 'cli';
export const DRIVER_PROTOCOL_APP_SERVER: DriverProtocol = 'app-server';
export const DRIVER_PROTOCOL_ACP: DriverProtocol = 'acp';

export function parseDriverProtocol(raw: string | undefined | null): DriverProtocol {
  if (typeof raw !== 'string') return DRIVER_PROTOCOL_UNKNOWN;
  switch (raw) {
    case 'cli': return DRIVER_PROTOCOL_CLI;
    case 'app-server': return DRIVER_PROTOCOL_APP_SERVER;
    case 'acp': return DRIVER_PROTOCOL_ACP;
    default: return DRIVER_PROTOCOL_UNKNOWN;
  }
}

export type DriverPermissionMode = '' | 'default' | 'acceptEdits' | 'plan' | 'auto' | 'bypassPermissions';
export const DRIVER_PERMISSION_MODE_UNKNOWN: DriverPermissionMode = '';
export const DRIVER_PERMISSION_MODE_DEFAULT: DriverPermissionMode = 'default';
export const DRIVER_PERMISSION_MODE_ACCEPT_EDITS: DriverPermissionMode = 'acceptEdits';
export const DRIVER_PERMISSION_MODE_PLAN: DriverPermissionMode = 'plan';
export const DRIVER_PERMISSION_MODE_AUTO: DriverPermissionMode = 'auto';
export const DRIVER_PERMISSION_MODE_BYPASS: DriverPermissionMode = 'bypassPermissions';

export const CANONICAL_PERMISSION_MODES: readonly DriverPermissionMode[] = [
  DRIVER_PERMISSION_MODE_DEFAULT,
  DRIVER_PERMISSION_MODE_ACCEPT_EDITS,
  DRIVER_PERMISSION_MODE_PLAN,
  DRIVER_PERMISSION_MODE_AUTO,
  DRIVER_PERMISSION_MODE_BYPASS
];

export const INBOX_AGENT_PERMISSION_MODES: readonly DriverPermissionMode[] = [
  DRIVER_PERMISSION_MODE_DEFAULT,
  DRIVER_PERMISSION_MODE_ACCEPT_EDITS,
  DRIVER_PERMISSION_MODE_AUTO,
  DRIVER_PERMISSION_MODE_BYPASS
];

export const AGY_INBOX_PERMISSION_MODES: readonly DriverPermissionMode[] = [
  DRIVER_PERMISSION_MODE_DEFAULT,
  DRIVER_PERMISSION_MODE_ACCEPT_EDITS,
  DRIVER_PERMISSION_MODE_BYPASS
];

export function parseDriverPermissionMode(raw: string | undefined | null): DriverPermissionMode {
  if (typeof raw !== 'string') return DRIVER_PERMISSION_MODE_UNKNOWN;
  switch (raw) {
    case 'default': return DRIVER_PERMISSION_MODE_DEFAULT;
    case 'acceptEdits': return DRIVER_PERMISSION_MODE_ACCEPT_EDITS;
    case 'plan': return DRIVER_PERMISSION_MODE_PLAN;
    case 'auto': return DRIVER_PERMISSION_MODE_AUTO;
    case 'bypassPermissions': return DRIVER_PERMISSION_MODE_BYPASS;
    default: return DRIVER_PERMISSION_MODE_UNKNOWN;
  }
}

export type DriverEffortLevel = '' | 'minimal' | 'low' | 'medium' | 'high' | 'xhigh' | 'max' | 'ultra';
export const DRIVER_EFFORT_UNKNOWN: DriverEffortLevel = '';
export const DRIVER_EFFORT_MINIMAL: DriverEffortLevel = 'minimal';
export const DRIVER_EFFORT_LOW: DriverEffortLevel = 'low';
export const DRIVER_EFFORT_MEDIUM: DriverEffortLevel = 'medium';
export const DRIVER_EFFORT_HIGH: DriverEffortLevel = 'high';
export const DRIVER_EFFORT_XHIGH: DriverEffortLevel = 'xhigh';
export const DRIVER_EFFORT_MAX: DriverEffortLevel = 'max';
export const DRIVER_EFFORT_ULTRA: DriverEffortLevel = 'ultra';

export const CLAUDE_EFFORT_LEVELS: readonly DriverEffortLevel[] = [
  DRIVER_EFFORT_LOW,
  DRIVER_EFFORT_MEDIUM,
  DRIVER_EFFORT_HIGH,
  DRIVER_EFFORT_XHIGH,
  DRIVER_EFFORT_MAX
];

export const CODEX_EFFORT_LEVELS: readonly DriverEffortLevel[] = [
  DRIVER_EFFORT_MINIMAL,
  DRIVER_EFFORT_LOW,
  DRIVER_EFFORT_MEDIUM,
  DRIVER_EFFORT_HIGH,
  DRIVER_EFFORT_XHIGH,
  DRIVER_EFFORT_MAX,
  DRIVER_EFFORT_ULTRA
];

export function parseDriverEffortLevel(raw: string | undefined | null): DriverEffortLevel {
  if (typeof raw !== 'string') return DRIVER_EFFORT_UNKNOWN;
  switch (raw) {
    case 'minimal': return DRIVER_EFFORT_MINIMAL;
    case 'low': return DRIVER_EFFORT_LOW;
    case 'medium': return DRIVER_EFFORT_MEDIUM;
    case 'high': return DRIVER_EFFORT_HIGH;
    case 'xhigh': return DRIVER_EFFORT_XHIGH;
    case 'max': return DRIVER_EFFORT_MAX;
    case 'ultra': return DRIVER_EFFORT_ULTRA;
    default: return DRIVER_EFFORT_UNKNOWN;
  }
}

export type DriverIconKind = '' | 'builtin' | 'extension' | 'url';
export const DRIVER_ICON_KIND_UNKNOWN: DriverIconKind = '';
export const DRIVER_ICON_KIND_BUILTIN: DriverIconKind = 'builtin';
export const DRIVER_ICON_KIND_EXTENSION: DriverIconKind = 'extension';
export const DRIVER_ICON_KIND_URL: DriverIconKind = 'url';

export function parseDriverIconKind(raw: string | undefined | null): DriverIconKind {
  if (typeof raw !== 'string') return DRIVER_ICON_KIND_UNKNOWN;
  switch (raw) {
    case 'builtin': return DRIVER_ICON_KIND_BUILTIN;
    case 'extension': return DRIVER_ICON_KIND_EXTENSION;
    case 'url': return DRIVER_ICON_KIND_URL;
    default: return DRIVER_ICON_KIND_UNKNOWN;
  }
}

export type DriverWireProtocol = '' | 'anthropic_messages' | 'openai_responses' | 'openai_chat' | 'gemini_native';
export const DRIVER_WIRE_PROTOCOL_UNKNOWN: DriverWireProtocol = '';

export function parseDriverWireProtocol(raw: string | undefined | null): DriverWireProtocol {
  if (typeof raw !== 'string') return DRIVER_WIRE_PROTOCOL_UNKNOWN;
  switch (raw) {
    case 'anthropic_messages':
    case 'openai_responses':
    case 'openai_chat':
    case 'gemini_native':
      return raw;
    default:
      return DRIVER_WIRE_PROTOCOL_UNKNOWN;
  }
}

export type DriverEffortVia = '' | 'cli_flag' | 'env' | 'acp_config' | 'model_suffix';
export const DRIVER_EFFORT_VIA_UNKNOWN: DriverEffortVia = '';

export function parseDriverEffortVia(raw: string | undefined | null): DriverEffortVia {
  if (typeof raw !== 'string') return DRIVER_EFFORT_VIA_UNKNOWN;
  switch (raw) {
    case 'cli_flag':
    case 'env':
    case 'acp_config':
    case 'model_suffix':
      return raw;
    default:
      return DRIVER_EFFORT_VIA_UNKNOWN;
  }
}

export type DriverTakeoverKind = '' | 'claude' | 'codex' | 'driver';
export const DRIVER_TAKEOVER_UNKNOWN: DriverTakeoverKind = '';
export const DRIVER_TAKEOVER_CLAUDE: DriverTakeoverKind = 'claude';
export const DRIVER_TAKEOVER_CODEX: DriverTakeoverKind = 'codex';
export const DRIVER_TAKEOVER_DRIVER: DriverTakeoverKind = 'driver';

export function parseDriverTakeoverKind(raw: string | undefined | null): DriverTakeoverKind {
  if (typeof raw !== 'string') return DRIVER_TAKEOVER_UNKNOWN;
  switch (raw) {
    case 'claude': return DRIVER_TAKEOVER_CLAUDE;
    case 'codex': return DRIVER_TAKEOVER_CODEX;
    case 'driver': return DRIVER_TAKEOVER_DRIVER;
    default: return DRIVER_TAKEOVER_UNKNOWN;
  }
}

export type DriverAttestation = '' | 'none' | 'pid-lineage' | 'verified-companion' | 'sandbox-relay';
export const DRIVER_ATTESTATION_UNKNOWN: DriverAttestation = '';

export function parseDriverAttestation(raw: string | undefined | null): DriverAttestation {
  if (typeof raw !== 'string') return DRIVER_ATTESTATION_UNKNOWN;
  switch (raw) {
    case 'none':
    case 'pid-lineage':
    case 'verified-companion':
    case 'sandbox-relay':
      return raw;
    default:
      return DRIVER_ATTESTATION_UNKNOWN;
  }
}

export type DriverPackageKind = '' | 'builtin' | 'extension';
export const DRIVER_PACKAGE_KIND_UNKNOWN: DriverPackageKind = '';

export function parseDriverPackageKind(raw: string | undefined | null): DriverPackageKind {
  if (typeof raw !== 'string') return DRIVER_PACKAGE_KIND_UNKNOWN;
  switch (raw) {
    case 'builtin':
    case 'extension':
      return raw;
    default:
      return DRIVER_PACKAGE_KIND_UNKNOWN;
  }
}

export type DriverTranscriptKind = string;

// ---------------------------------------------------------------------------
// Wire DTOs matching server/internal/proto/driver.go field-for-field
// ---------------------------------------------------------------------------

export interface DriverIconWire {
  readonly kind?: DriverIconKind;
  readonly key?: string;
  readonly path?: string;
}

export interface DriverBrandWire {
  readonly accent?: string;
  readonly glyph?: string;
}

export interface DriverModeMappingWire {
  readonly permission?: Record<string, string>;
  readonly effort?: Record<string, string>;
}

export interface DriverUsesWire {
  readonly interactive_session?: boolean;
  readonly hosted_assistant?: boolean;
  readonly model_invocation?: boolean;
  readonly model_discovery?: boolean;
  readonly health_probe?: boolean;
  readonly terminal_pane?: boolean;
  readonly resume_session?: boolean;
}

export interface DriverDispatchWire {
  readonly native_inbox?: boolean;
  readonly native_review?: boolean;
  readonly companion?: boolean;
  readonly headless?: boolean;
  readonly needs_assistant_backend?: boolean;
  readonly chat_modes?: boolean;
}

export interface DriverRuntimeWire {
  readonly wire_protocols?: readonly DriverWireProtocol[];
  readonly effort_via?: DriverEffortVia;
  readonly live_switch?: readonly string[];
  readonly resume_across_channel?: boolean;
  readonly model_families?: readonly string[];
  readonly managed?: boolean;
}

export interface DriverBehaviorsWire {
  readonly first_message_direct_start?: boolean;
  readonly rewind?: boolean;
  readonly fork?: boolean;
  readonly run_here?: boolean;
  readonly terminal_claim?: boolean;
  readonly transcript_kinds?: readonly DriverTranscriptKind[];
  readonly history?: boolean;
  readonly checkpoint?: boolean;
  readonly assistant?: boolean;
  readonly model_run?: boolean;
  readonly model_catalog?: boolean;
  readonly usage_reader?: boolean;
  readonly hook_install?: boolean;
}

export interface DriverTakeoverWire {
  readonly supported?: boolean;
  readonly kind?: DriverTakeoverKind;
}

export interface DriverOriginWire {
  readonly inbox_policy?: boolean;
  readonly attestation?: DriverAttestation;
}

export interface DriverPackageWire {
  readonly kind?: DriverPackageKind;
  readonly name?: string;
  readonly version?: string;
  readonly path?: string;
}

export interface DriverDescriptorWire {
  readonly version?: number;
  readonly family?: DriverFamily;
  readonly protocol?: DriverProtocol;
  readonly ext_id?: string;
  readonly runtime_id?: string;

  readonly display_name?: string;
  readonly aliases?: readonly string[];
  readonly icon?: DriverIconWire;
  readonly brand?: DriverBrandWire;
  readonly search_terms?: readonly string[];

  readonly permission_modes?: readonly DriverPermissionMode[];
  readonly refuses_start_permission_modes?: boolean;
  readonly chat_permission_modes?: readonly DriverPermissionMode[];
  readonly inbox_permission_modes?: readonly DriverPermissionMode[];
  readonly effort_levels?: readonly DriverEffortLevel[];
  readonly default_effort?: DriverEffortLevel;
  readonly allow_auto_effort?: boolean;
  readonly mode_mapping?: DriverModeMappingWire;

  readonly uses?: DriverUsesWire;
  readonly dispatch?: DriverDispatchWire;
  readonly runtime?: DriverRuntimeWire;
  readonly behaviors?: DriverBehaviorsWire;

  readonly takeover?: DriverTakeoverWire;
  readonly origin_attestation?: DriverOriginWire;
  readonly guest_isolation?: boolean;
  readonly package?: DriverPackageWire;
}

export interface DriverTakeoverCapability {
  readonly supported: boolean;
  readonly kind: DriverTakeoverKind;
}

// ---------------------------------------------------------------------------
// Wire parsing with closed-enum degradation & deep copy
// ---------------------------------------------------------------------------

function asRecord(raw: Object | undefined | null): Record<string, Object> | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  return raw as Record<string, Object>;
}

function readStr(rec: Record<string, Object>, key: string): string {
  const val = rec[key];
  return typeof val === 'string' ? val : '';
}

function readBoolOpt(rec: Record<string, Object>, key: string): boolean | undefined {
  const val = rec[key];
  return typeof val === 'boolean' ? val : undefined;
}

function readStringList(rec: Record<string, Object>, key: string): string[] | undefined {
  const raw = rec[key];
  if (!Array.isArray(raw)) return undefined;
  const out: string[] = [];
  for (const item of raw as Object[]) {
    if (typeof item === 'string') out.push(item);
  }
  return out;
}

function parsePermissionModeList(rec: Record<string, Object>, key: string): DriverPermissionMode[] | undefined {
  const raw = rec[key];
  if (!Array.isArray(raw)) return undefined;
  const out: DriverPermissionMode[] = [];
  for (const item of raw as Object[]) {
    out.push(typeof item === 'string' ? parseDriverPermissionMode(item) : DRIVER_PERMISSION_MODE_UNKNOWN);
  }
  return out;
}

function parseEffortLevelList(rec: Record<string, Object>, key: string): DriverEffortLevel[] | undefined {
  const raw = rec[key];
  if (!Array.isArray(raw)) return undefined;
  const out: DriverEffortLevel[] = [];
  for (const item of raw as Object[]) {
    out.push(typeof item === 'string' ? parseDriverEffortLevel(item) : DRIVER_EFFORT_UNKNOWN);
  }
  return out;
}

function parseIconWire(raw: Object | undefined | null): DriverIconWire | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const kind = parseDriverIconKind(readStr(rec, 'kind'));
  const key = readStr(rec, 'key').trim();
  const path = readStr(rec, 'path').trim();
  if (!kind && !key && !path) return undefined;
  const out: { kind?: DriverIconKind; key?: string; path?: string } = {};
  if (kind) out.kind = kind;
  if (key) out.key = key;
  if (path) out.path = path;
  return out;
}

function parseBrandWire(raw: Object | undefined | null): DriverBrandWire | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const accent = readStr(rec, 'accent').trim();
  const glyph = readStr(rec, 'glyph').trim();
  if (!accent && !glyph) return undefined;
  const out: { accent?: string; glyph?: string } = {};
  if (accent) out.accent = accent;
  if (glyph) out.glyph = glyph;
  return out;
}

function parseModeMappingWire(raw: Object | undefined | null): DriverModeMappingWire | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  let permission: Record<string, string> | undefined = undefined;
  const rawPerm = asRecord(rec['permission']);
  if (rawPerm) {
    permission = {};
    for (const k of Object.keys(rawPerm)) {
      const val = rawPerm[k];
      if (typeof val === 'string') {
        const parsedKey = parseDriverPermissionMode(k);
        permission[parsedKey] = val;
      }
    }
  }
  let effort: Record<string, string> | undefined = undefined;
  const rawEff = asRecord(rec['effort']);
  if (rawEff) {
    effort = {};
    for (const k of Object.keys(rawEff)) {
      const val = rawEff[k];
      if (typeof val === 'string') {
        const parsedKey = parseDriverEffortLevel(k);
        effort[parsedKey] = val;
      }
    }
  }
  if (!permission && !effort) return undefined;
  const out: { permission?: Record<string, string>; effort?: Record<string, string> } = {};
  if (permission) out.permission = permission;
  if (effort) out.effort = effort;
  return out;
}

function parseUsesWire(raw: Object | undefined | null): DriverUsesWire | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  return {
    interactive_session: readBoolOpt(rec, 'interactive_session'),
    hosted_assistant: readBoolOpt(rec, 'hosted_assistant'),
    model_invocation: readBoolOpt(rec, 'model_invocation'),
    model_discovery: readBoolOpt(rec, 'model_discovery'),
    health_probe: readBoolOpt(rec, 'health_probe'),
    terminal_pane: readBoolOpt(rec, 'terminal_pane'),
    resume_session: readBoolOpt(rec, 'resume_session')
  };
}

function parseDispatchWire(raw: Object | undefined | null): DriverDispatchWire | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  return {
    native_inbox: readBoolOpt(rec, 'native_inbox'),
    native_review: readBoolOpt(rec, 'native_review'),
    companion: readBoolOpt(rec, 'companion'),
    headless: readBoolOpt(rec, 'headless'),
    needs_assistant_backend: readBoolOpt(rec, 'needs_assistant_backend'),
    chat_modes: readBoolOpt(rec, 'chat_modes')
  };
}

function parseRuntimeWire(raw: Object | undefined | null): DriverRuntimeWire | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  let wireProtocols: DriverWireProtocol[] | undefined = undefined;
  if (Array.isArray(rec['wire_protocols'])) {
    wireProtocols = [];
    for (const item of rec['wire_protocols'] as Object[]) {
      wireProtocols.push(typeof item === 'string' ? parseDriverWireProtocol(item) : DRIVER_WIRE_PROTOCOL_UNKNOWN);
    }
  }
  const effortViaRaw = readStr(rec, 'effort_via');
  return {
    wire_protocols: wireProtocols,
    effort_via: effortViaRaw ? parseDriverEffortVia(effortViaRaw) : undefined,
    live_switch: readStringList(rec, 'live_switch'),
    resume_across_channel: readBoolOpt(rec, 'resume_across_channel'),
    model_families: readStringList(rec, 'model_families'),
    managed: readBoolOpt(rec, 'managed')
  };
}

function parseBehaviorsWire(raw: Object | undefined | null): DriverBehaviorsWire | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  return {
    first_message_direct_start: readBoolOpt(rec, 'first_message_direct_start'),
    rewind: readBoolOpt(rec, 'rewind'),
    fork: readBoolOpt(rec, 'fork'),
    run_here: readBoolOpt(rec, 'run_here'),
    terminal_claim: readBoolOpt(rec, 'terminal_claim'),
    transcript_kinds: readStringList(rec, 'transcript_kinds'),
    history: readBoolOpt(rec, 'history'),
    checkpoint: readBoolOpt(rec, 'checkpoint'),
    assistant: readBoolOpt(rec, 'assistant'),
    model_run: readBoolOpt(rec, 'model_run'),
    model_catalog: readBoolOpt(rec, 'model_catalog'),
    usage_reader: readBoolOpt(rec, 'usage_reader'),
    hook_install: readBoolOpt(rec, 'hook_install')
  };
}

function parseTakeoverWire(raw: Object | undefined | null): DriverTakeoverWire | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const supported = readBoolOpt(rec, 'supported');
  const kindRaw = readStr(rec, 'kind');
  const kind = kindRaw ? parseDriverTakeoverKind(kindRaw) : undefined;
  if (supported === undefined && kind === undefined) return undefined;
  return { supported, kind };
}

function parseOriginWire(raw: Object | undefined | null): DriverOriginWire | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const inboxPolicy = readBoolOpt(rec, 'inbox_policy');
  const attRaw = readStr(rec, 'attestation');
  const attestation = attRaw ? parseDriverAttestation(attRaw) : undefined;
  if (inboxPolicy === undefined && attestation === undefined) return undefined;
  return { inbox_policy: inboxPolicy, attestation };
}

function parsePackageWire(raw: Object | undefined | null): DriverPackageWire | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const kindRaw = readStr(rec, 'kind');
  const kind = kindRaw ? parseDriverPackageKind(kindRaw) : undefined;
  const name = readStr(rec, 'name').trim() || undefined;
  const version = readStr(rec, 'version').trim() || undefined;
  const path = readStr(rec, 'path').trim() || undefined;
  if (!kind && !name && !version && !path) return undefined;
  return { kind, name, version, path };
}

/**
 * Parses a raw `DriverDescriptorWire` JSON object into a strongly typed, deep-copied
 * descriptor. Unknown closed-enum tokens collapse to their explicit unknown value (`''`)
 * while known presentation and capability fields continue to decode.
 */
export function parseDriverDescriptor(raw: Object | undefined | null): DriverDescriptorWire | undefined {
  const rec = asRecord(raw);
  if (!rec || Object.keys(rec).length === 0) return undefined;
  const versionVal = rec['version'];
  const version = typeof versionVal === 'number' && Number.isFinite(versionVal) ? Math.trunc(versionVal) : undefined;
  const familyRaw = readStr(rec, 'family');
  const protocolRaw = readStr(rec, 'protocol');
  const defaultEffortRaw = readStr(rec, 'default_effort');
  const displayName = readStr(rec, 'display_name').trim() || undefined;
  const extId = readStr(rec, 'ext_id').trim() || undefined;
  const runtimeId = readStr(rec, 'runtime_id').trim() || undefined;
  return {
    version,
    family: familyRaw ? parseDriverFamily(familyRaw) : DRIVER_FAMILY_UNKNOWN,
    protocol: protocolRaw ? parseDriverProtocol(protocolRaw) : DRIVER_PROTOCOL_UNKNOWN,
    ext_id: extId,
    runtime_id: runtimeId,
    display_name: displayName,
    aliases: readStringList(rec, 'aliases'),
    icon: parseIconWire(rec['icon']),
    brand: parseBrandWire(rec['brand']),
    search_terms: readStringList(rec, 'search_terms'),
    permission_modes: parsePermissionModeList(rec, 'permission_modes'),
    refuses_start_permission_modes: readBoolOpt(rec, 'refuses_start_permission_modes'),
    chat_permission_modes: parsePermissionModeList(rec, 'chat_permission_modes'),
    inbox_permission_modes: parsePermissionModeList(rec, 'inbox_permission_modes'),
    effort_levels: parseEffortLevelList(rec, 'effort_levels'),
    default_effort: defaultEffortRaw ? parseDriverEffortLevel(defaultEffortRaw) : undefined,
    allow_auto_effort: readBoolOpt(rec, 'allow_auto_effort'),
    mode_mapping: parseModeMappingWire(rec['mode_mapping']),
    uses: parseUsesWire(rec['uses']),
    dispatch: parseDispatchWire(rec['dispatch']),
    runtime: parseRuntimeWire(rec['runtime']),
    behaviors: parseBehaviorsWire(rec['behaviors']),
    takeover: parseTakeoverWire(rec['takeover']),
    origin_attestation: parseOriginWire(rec['origin_attestation']),
    guest_isolation: readBoolOpt(rec, 'guest_isolation'),
    package: parsePackageWire(rec['package'])
  };
}

/** Extracts and parses the optional `driver` block carried on a launcher or session wire record. */
export function extractDriverDescriptor(record: Record<string, Object> | undefined | null): DriverDescriptorWire | undefined {
  if (!record) return undefined;
  return parseDriverDescriptor(record['driver']);
}

// ---------------------------------------------------------------------------
// Four built-in descriptors (aligned 1:1 with server/internal/agentexec/builtin/descriptors.go)
// ---------------------------------------------------------------------------

function makeBuiltinClaude(): DriverDescriptorWire {
  return {
    version: DRIVER_DESCRIPTOR_VERSION,
    family: DRIVER_FAMILY_CLAUDE,
    protocol: DRIVER_PROTOCOL_CLI,
    display_name: 'Claude Code',
    aliases: ['claude-code', 'claudecode'],
    icon: { kind: DRIVER_ICON_KIND_BUILTIN, key: 'claude' },
    permission_modes: CANONICAL_PERMISSION_MODES.slice(),
    refuses_start_permission_modes: false,
    inbox_permission_modes: INBOX_AGENT_PERMISSION_MODES.slice(),
    effort_levels: CLAUDE_EFFORT_LEVELS.slice(),
    allow_auto_effort: true,
    uses: {
      interactive_session: true,
      hosted_assistant: true,
      model_invocation: true,
      model_discovery: true,
      health_probe: true,
      terminal_pane: true,
      resume_session: true
    },
    dispatch: {
      native_inbox: true,
      native_review: true,
      headless: true
    },
    runtime: {
      wire_protocols: ['anthropic_messages'],
      effort_via: 'cli_flag',
      live_switch: ['model', 'effort'],
      resume_across_channel: true,
      model_families: ['claude'],
      managed: true
    },
    behaviors: {
      run_here: true,
      history: true,
      assistant: true,
      model_run: true,
      model_catalog: true,
      transcript_kinds: ['claude-jsonl']
    },
    takeover: { supported: true, kind: DRIVER_TAKEOVER_CLAUDE }
  };
}

function makeBuiltinCodex(): DriverDescriptorWire {
  return {
    version: DRIVER_DESCRIPTOR_VERSION,
    family: DRIVER_FAMILY_CODEX,
    protocol: DRIVER_PROTOCOL_APP_SERVER,
    display_name: 'Codex',
    aliases: ['codex-cli', 'codexcli'],
    icon: { kind: DRIVER_ICON_KIND_BUILTIN, key: 'codex' },
    permission_modes: CANONICAL_PERMISSION_MODES.slice(),
    refuses_start_permission_modes: false,
    inbox_permission_modes: INBOX_AGENT_PERMISSION_MODES.slice(),
    effort_levels: CODEX_EFFORT_LEVELS.slice(),
    allow_auto_effort: true,
    uses: {
      interactive_session: true,
      hosted_assistant: true,
      model_invocation: true,
      model_discovery: true,
      health_probe: true,
      terminal_pane: true,
      resume_session: true
    },
    dispatch: {
      native_inbox: true,
      native_review: true,
      headless: true
    },
    runtime: {
      wire_protocols: ['openai_responses'],
      effort_via: 'cli_flag',
      live_switch: ['model', 'effort'],
      resume_across_channel: true,
      model_families: ['gpt'],
      managed: true
    },
    behaviors: {
      first_message_direct_start: true,
      run_here: true,
      history: true,
      assistant: true,
      model_run: true,
      model_catalog: true,
      transcript_kinds: ['codex-rollout', 'codex-sqlite']
    },
    takeover: { supported: true, kind: DRIVER_TAKEOVER_CODEX }
  };
}

function makeBuiltinAgy(): DriverDescriptorWire {
  return {
    version: DRIVER_DESCRIPTOR_VERSION,
    family: DRIVER_FAMILY_AGY,
    protocol: DRIVER_PROTOCOL_ACP,
    display_name: 'Antigravity',
    aliases: ['antigravity'],
    icon: { kind: DRIVER_ICON_KIND_BUILTIN, key: 'agy' },
    permission_modes: CANONICAL_PERMISSION_MODES.slice(),
    refuses_start_permission_modes: false,
    inbox_permission_modes: AGY_INBOX_PERMISSION_MODES.slice(),
    effort_levels: CLAUDE_EFFORT_LEVELS.slice(),
    allow_auto_effort: false,
    uses: {
      interactive_session: true,
      hosted_assistant: true,
      model_invocation: true,
      model_discovery: true,
      health_probe: true,
      terminal_pane: true,
      resume_session: true
    },
    dispatch: {
      companion: true,
      headless: true,
      needs_assistant_backend: true
    },
    runtime: {
      wire_protocols: ['gemini_native'],
      effort_via: 'acp_config',
      live_switch: ['model'],
      resume_across_channel: true,
      model_families: ['gemini'],
      managed: true
    },
    behaviors: {
      history: true,
      assistant: true,
      model_run: true,
      model_catalog: true,
      transcript_kinds: ['agy-json']
    },
    takeover: { supported: false }
  };
}

function makeBuiltinTraex(): DriverDescriptorWire {
  return {
    version: DRIVER_DESCRIPTOR_VERSION,
    family: DRIVER_FAMILY_TRAEX,
    protocol: DRIVER_PROTOCOL_CLI,
    display_name: 'TRAE CLI',
    aliases: ['traecli', 'trae-cli', 'trae_cli'],
    icon: { kind: DRIVER_ICON_KIND_BUILTIN, key: 'traex' },
    permission_modes: [],
    refuses_start_permission_modes: true,
    chat_permission_modes: CANONICAL_PERMISSION_MODES.slice(),
    inbox_permission_modes: INBOX_AGENT_PERMISSION_MODES.slice(),
    effort_levels: CODEX_EFFORT_LEVELS.slice(),
    allow_auto_effort: false,
    uses: {
      interactive_session: true,
      hosted_assistant: true,
      model_invocation: false,
      model_discovery: true,
      health_probe: true,
      terminal_pane: true,
      resume_session: true
    },
    dispatch: {
      native_inbox: true,
      chat_modes: true
    },
    behaviors: {
      history: true,
      assistant: true,
      model_run: false,
      model_catalog: true,
      transcript_kinds: ['codex-rollout']
    },
    takeover: { supported: false }
  };
}

/** Returns a fresh deep-copied built-in descriptor for one of the four core families, or undefined. */
export function builtinDriverDescriptor(family: DriverFamily): DriverDescriptorWire | undefined {
  switch (family) {
    case DRIVER_FAMILY_CLAUDE: return makeBuiltinClaude();
    case DRIVER_FAMILY_CODEX: return makeBuiltinCodex();
    case DRIVER_FAMILY_AGY: return makeBuiltinAgy();
    case DRIVER_FAMILY_TRAEX: return makeBuiltinTraex();
    default: return undefined;
  }
}

/** Returns all four built-in descriptors in canonical order (claude, codex, agy, traex). */
export function allBuiltinDriverDescriptors(): DriverDescriptorWire[] {
  return [makeBuiltinClaude(), makeBuiltinCodex(), makeBuiltinAgy(), makeBuiltinTraex()];
}

// ---------------------------------------------------------------------------
// Alias folding and static fallback table (old-hub compatibility)
// ---------------------------------------------------------------------------

/**
 * Normalizes a driver identifier by folding case and stripping separators
 * (`_`, `-`, `.`, whitespace), matching Go `agentexec.normalizeFamilyID` and Web `agentKey`.
 */
export function normalizeDriverId(raw: string | undefined | null): string {
  if (typeof raw !== 'string') return '';
  return raw.trim().toLowerCase().replace(/[\s._-]+/g, '');
}

const CORE_FAMILY_ALIASES: Record<string, DriverFamily> = {
  'claude': DRIVER_FAMILY_CLAUDE,
  'claudecode': DRIVER_FAMILY_CLAUDE,
  'codex': DRIVER_FAMILY_CODEX,
  'codexcli': DRIVER_FAMILY_CODEX,
  'codexapp': DRIVER_FAMILY_CODEX,
  'codexappserver': DRIVER_FAMILY_CODEX,
  'codexhistory': DRIVER_FAMILY_CODEX,
  'openaicodex': DRIVER_FAMILY_CODEX,
  'agy': DRIVER_FAMILY_AGY,
  'antigravity': DRIVER_FAMILY_AGY,
  'antigravitycli': DRIVER_FAMILY_AGY,
  'antigravitydesktop': DRIVER_FAMILY_AGY,
  'googleantigravity': DRIVER_FAMILY_AGY,
  'traex': DRIVER_FAMILY_TRAEX,
  'trae': DRIVER_FAMILY_TRAEX,
  'traecli': DRIVER_FAMILY_TRAEX,
  'traeagent': DRIVER_FAMILY_TRAEX
};

interface StaticRuntimeFallback {
  readonly id: string;
  readonly displayName: string;
  readonly launcherTitle: string;
  readonly iconKey: string;
}

const STATIC_RUNTIMES: Record<string, StaticRuntimeFallback> = {
  'gemini': { id: 'gemini', displayName: 'Gemini', launcherTitle: 'Gemini CLI', iconKey: 'gemini' },
  'opencode': { id: 'opencode', displayName: 'OpenCode', launcherTitle: 'opencode', iconKey: 'opencode' },
  'cursor': { id: 'cursor', displayName: 'Cursor', launcherTitle: 'Cursor', iconKey: '' },
  'pi': { id: 'pi', displayName: 'Pi', launcherTitle: 'pi', iconKey: '' },
  'omp': { id: 'omp', displayName: 'Oh My Pi', launcherTitle: 'Oh My Pi', iconKey: '' },
  'dsh': { id: 'dsh', displayName: 'DSH', launcherTitle: 'DSH', iconKey: '' },
  'grok': { id: 'grok', displayName: 'Grok', launcherTitle: 'Grok', iconKey: '' },
  'qwen': { id: 'qwen', displayName: 'Qwen', launcherTitle: 'Qwen', iconKey: '' },
  'kimi': { id: 'kimi', displayName: 'Kimi', launcherTitle: 'Kimi', iconKey: '' },
  'droid': { id: 'droid', displayName: 'Droid', launcherTitle: 'Droid', iconKey: '' }
};

const STATIC_RUNTIME_ALIASES: Record<string, string> = {
  'gemini': 'gemini',
  'geminicli': 'gemini',
  'opencode': 'opencode',
  'cursor': 'cursor',
  'cursoragent': 'cursor',
  'pi': 'pi',
  'piweb': 'pi',
  'omp': 'omp',
  'ohmypi': 'omp',
  'dsh': 'dsh',
  'deepseek': 'dsh',
  'deepseekharness': 'dsh',
  'grok': 'grok',
  'grokbuild': 'grok',
  'grokchat': 'grok',
  'grokcli': 'grok',
  'qwen': 'qwen',
  'kimi': 'kimi',
  'kimicli': 'kimi',
  'droid': 'droid'
};

/** Maps a canonical id or alias to one of the four closed core families, or `''`. */
export function foldDriverFamily(raw: string | undefined | null): DriverFamily {
  const key = normalizeDriverId(raw);
  if (!key) return DRIVER_FAMILY_UNKNOWN;
  const hit = CORE_FAMILY_ALIASES[key];
  return hit ? hit : DRIVER_FAMILY_UNKNOWN;
}

/**
 * Maps a canonical id or alias to either a core family or a known non-core static runtime id,
 * or returns `''` for an unrecognized identifier.
 */
export function foldKnownDriverId(raw: string | undefined | null): string {
  const core = foldDriverFamily(raw);
  if (core) return core;
  const key = normalizeDriverId(raw);
  if (!key) return '';
  return STATIC_RUNTIME_ALIASES[key] || '';
}

/** Unwraps Paseo's engine name to its underlying provider/launcher, matching Web `providerAgent`. */
export function driverProviderAgent(agent: string | undefined | null, provider: string | undefined | null): string {
  const a = typeof agent === 'string' ? agent.trim() : '';
  const p = typeof provider === 'string' ? provider.trim() : '';
  if (a.toLowerCase() === 'paseo' && p) return p;
  return a;
}

/** First Unicode letter or digit uppercased for unknown-driver tile badges, matching Web `agentLetter`. */
export function driverLetterMark(name: string | undefined | null): string {
  if (typeof name !== 'string') return '?';
  const trimmed = name.trim();
  if (!trimmed) return '?';
  const chars = Array.from(trimmed);
  for (let i = 0; i < chars.length; i++) {
    const ch = chars[i];
    if (/[\p{L}\p{N}]/u.test(ch)) return ch.toUpperCase();
  }
  return '?';
}

// ---------------------------------------------------------------------------
// Unified resolver ("descriptor first -> static table fallback")
// ---------------------------------------------------------------------------

export interface DriverResolveInput {
  readonly agent?: string;
  readonly agentType?: string;
  readonly launcher?: string;
  readonly agentLabel?: string;
  readonly sourceKind?: string;
  readonly displayName?: string;
  readonly driver?: DriverDescriptorWire | Record<string, Object> | null;
}

export type DriverResolveSource = 'descriptor' | 'builtin' | 'static' | 'unknown';

export interface ResolvedDriver {
  readonly source: DriverResolveSource;
  readonly id: string;
  readonly family: DriverFamily;
  readonly knownCore: boolean;
  readonly displayName: string;
  readonly shortName: string;
  readonly launcherTitle: string;
  readonly iconKey: string;
  readonly brandGlyph: string;
  readonly brandAccent: string;
  readonly descriptor?: DriverDescriptorWire;
  readonly takeover: DriverTakeoverCapability;
  readonly permissionModes: readonly DriverPermissionMode[];
  readonly refusesStartPermissionModes: boolean;
  readonly chatPermissionModes: readonly DriverPermissionMode[];
  readonly inboxPermissionModes: readonly DriverPermissionMode[];
  readonly effortLevels: readonly DriverEffortLevel[];
  readonly defaultEffort: DriverEffortLevel;
  readonly allowAutoEffort: boolean;
  readonly firstMessageDirectStart: boolean;
  readonly resumeSession: boolean;
  readonly rewind: boolean;
  readonly modelRun: boolean;
  readonly modelCatalog: boolean;
  readonly runHere: boolean;
}

function filterKnownModes(modes: readonly DriverPermissionMode[] | undefined): DriverPermissionMode[] {
  if (!modes) return [];
  const out: DriverPermissionMode[] = [];
  for (const mode of modes) {
    if (mode !== DRIVER_PERMISSION_MODE_UNKNOWN && !out.includes(mode)) out.push(mode);
  }
  return out;
}

function filterKnownEfforts(efforts: readonly DriverEffortLevel[] | undefined): DriverEffortLevel[] {
  if (!efforts) return [];
  const out: DriverEffortLevel[] = [];
  for (const effort of efforts) {
    if (effort !== DRIVER_EFFORT_UNKNOWN && !out.includes(effort)) out.push(effort);
  }
  return out;
}

function compactNameForFamily(family: DriverFamily, fallback: string): string {
  switch (family) {
    case DRIVER_FAMILY_CLAUDE: return 'Claude';
    case DRIVER_FAMILY_CODEX: return 'Codex';
    case DRIVER_FAMILY_AGY: return 'Antigravity';
    case DRIVER_FAMILY_TRAEX: return 'TRAE CLI';
    default: return fallback;
  }
}

function launcherFallbackTitleForFamily(family: DriverFamily, fallback: string): string {
  switch (family) {
    case DRIVER_FAMILY_CLAUDE: return 'Claude Code';
    case DRIVER_FAMILY_CODEX: return 'Codex';
    case DRIVER_FAMILY_AGY: return 'Antigravity CLI';
    case DRIVER_FAMILY_TRAEX: return 'TRAE CLI';
    default: return fallback;
  }
}

const KNOWN_BUILTIN_ICON_KEYS: readonly string[] = ['claude', 'codex', 'agy', 'traex', 'gemini', 'opencode'];

function normalizedIconKeyFromDescriptor(descriptor: DriverDescriptorWire, fallbackKey: string): string {
  if (descriptor.icon) {
    if (descriptor.icon.kind === DRIVER_ICON_KIND_BUILTIN) {
      const key = (descriptor.icon.key || '').trim().toLowerCase();
      if (key) {
        const foldedCore = foldDriverFamily(key);
        if (foldedCore) return foldedCore;
        const staticId = STATIC_RUNTIME_ALIASES[normalizeDriverId(key)];
        if (staticId && STATIC_RUNTIMES[staticId]?.iconKey) return STATIC_RUNTIMES[staticId].iconKey;
        return KNOWN_BUILTIN_ICON_KEYS.includes(key) ? key : '';
      }
    }
    // Non-builtin icon kind (extension / url / unknown): degrade safely to letter badge on Harmony.
    return '';
  }
  return fallbackKey;
}

function isCodexSourceKind(sourceKind: string): boolean {
  const s = sourceKind.trim().toLowerCase();
  return s === 'codex_app_server' || s === 'codex_history';
}

function toDescriptorInput(input: DriverResolveInput | string | undefined | null): DriverResolveInput {
  if (typeof input === 'string') return { agent: input };
  return input ? input : {};
}

function buildResolvedFromDescriptor(desc: DriverDescriptorWire, rawFallbackId: string): ResolvedDriver {
  const family = desc.family ? parseDriverFamily(desc.family) : DRIVER_FAMILY_UNKNOWN;
  const builtin = family ? builtinDriverDescriptor(family) : undefined;
  const id = family || (desc.ext_id || '').trim() || (desc.runtime_id || '').trim() || rawFallbackId;
  const displayName = (desc.display_name || '').trim() || builtin?.display_name || rawFallbackId || id;
  const shortName = (desc.display_name || '').trim() || compactNameForFamily(family, displayName);
  const launcherTitle = (desc.display_name || '').trim() || launcherFallbackTitleForFamily(family, displayName);
  const iconKey = normalizedIconKeyFromDescriptor(desc, builtin?.icon?.key || '');
  const brandGlyph = (desc.brand?.glyph || '').trim() || driverLetterMark(displayName || id);
  const brandAccent = (desc.brand?.accent || '').trim();

  const refusesStart = desc.refuses_start_permission_modes === true;
  const permissionModes = refusesStart
    ? []
    : (desc.permission_modes !== undefined
      ? filterKnownModes(desc.permission_modes)
      : filterKnownModes(builtin?.permission_modes));
  const chatPermissionModes = desc.chat_permission_modes !== undefined
    ? filterKnownModes(desc.chat_permission_modes)
    : filterKnownModes(builtin?.chat_permission_modes);
  const inboxPermissionModes = desc.inbox_permission_modes !== undefined
    ? filterKnownModes(desc.inbox_permission_modes)
    : filterKnownModes(builtin?.inbox_permission_modes);

  const effortLevels = desc.effort_levels !== undefined
    ? filterKnownEfforts(desc.effort_levels)
    : filterKnownEfforts(builtin?.effort_levels);
  const defaultEffort = desc.default_effort !== undefined
    ? parseDriverEffortLevel(desc.default_effort)
    : DRIVER_EFFORT_UNKNOWN;
  const allowAutoEffort = desc.allow_auto_effort !== undefined
    ? desc.allow_auto_effort
    : (builtin?.allow_auto_effort === true);

  let takeover: DriverTakeoverCapability;
  if (desc.takeover !== undefined) {
    const supported = desc.takeover.supported === true;
    const kind = supported ? parseDriverTakeoverKind(desc.takeover.kind) : DRIVER_TAKEOVER_UNKNOWN;
    takeover = { supported, kind };
  } else if (builtin?.takeover) {
    const supported = builtin.takeover.supported === true;
    takeover = { supported, kind: supported ? parseDriverTakeoverKind(builtin.takeover.kind) : DRIVER_TAKEOVER_UNKNOWN };
  } else {
    takeover = { supported: false, kind: DRIVER_TAKEOVER_UNKNOWN };
  }

  return {
    source: 'descriptor',
    id,
    family,
    knownCore: isKnownDriverFamily(family),
    displayName,
    shortName,
    launcherTitle,
    iconKey,
    brandGlyph,
    brandAccent,
    descriptor: desc,
    takeover,
    permissionModes,
    refusesStartPermissionModes: refusesStart,
    chatPermissionModes,
    inboxPermissionModes,
    effortLevels,
    defaultEffort,
    allowAutoEffort,
    firstMessageDirectStart: desc.behaviors?.first_message_direct_start ?? (builtin?.behaviors?.first_message_direct_start === true),
    resumeSession: desc.uses?.resume_session ?? (builtin?.uses?.resume_session === true),
    rewind: desc.behaviors?.rewind ?? (builtin?.behaviors?.rewind === true),
    modelRun: desc.behaviors?.model_run ?? desc.uses?.model_invocation ?? (builtin?.behaviors?.model_run === true),
    modelCatalog: desc.behaviors?.model_catalog ?? (builtin?.behaviors?.model_catalog === true),
    runHere: desc.behaviors?.run_here ?? (builtin?.behaviors?.run_here === true)
  };
}

function buildResolvedFromBuiltin(family: DriverFamily): ResolvedDriver {
  const builtin = builtinDriverDescriptor(family)!;
  const displayName = builtin.display_name || family;
  const shortName = compactNameForFamily(family, displayName);
  const launcherTitle = launcherFallbackTitleForFamily(family, displayName);
  const takeoverSupported = builtin.takeover?.supported === true;
  return {
    source: 'builtin',
    id: family,
    family,
    knownCore: true,
    displayName,
    shortName,
    launcherTitle,
    iconKey: builtin.icon?.key || '',
    brandGlyph: driverLetterMark(displayName),
    brandAccent: '',
    descriptor: builtin,
    takeover: {
      supported: takeoverSupported,
      kind: takeoverSupported ? parseDriverTakeoverKind(builtin.takeover?.kind) : DRIVER_TAKEOVER_UNKNOWN
    },
    permissionModes: filterKnownModes(builtin.permission_modes),
    refusesStartPermissionModes: builtin.refuses_start_permission_modes === true,
    chatPermissionModes: filterKnownModes(builtin.chat_permission_modes),
    inboxPermissionModes: filterKnownModes(builtin.inbox_permission_modes),
    effortLevels: filterKnownEfforts(builtin.effort_levels),
    defaultEffort: DRIVER_EFFORT_UNKNOWN,
    allowAutoEffort: builtin.allow_auto_effort === true,
    firstMessageDirectStart: builtin.behaviors?.first_message_direct_start === true,
    resumeSession: builtin.uses?.resume_session === true,
    rewind: builtin.behaviors?.rewind === true,
    modelRun: builtin.behaviors?.model_run === true,
    modelCatalog: builtin.behaviors?.model_catalog === true,
    runHere: builtin.behaviors?.run_here === true
  };
}

/**
 * Resolves a driver from wire descriptor (preferred) or static fallback table.
 * Unknown families and unknown enum values degrade safely without throwing or misclassifying.
 */
export function resolveDriver(input: DriverResolveInput | string | undefined | null): ResolvedDriver {
  const opts = toDescriptorInput(input);
  const rawAgent = (opts.agent || '').trim();
  const rawAgentType = (opts.agentType || '').trim();
  const rawLauncher = (opts.launcher || '').trim();
  const rawLabel = (opts.agentLabel || '').trim();
  const rawDisplayName = (opts.displayName || '').trim();
  const sourceKind = (opts.sourceKind || '').trim();

  const unwrappedAgent = driverProviderAgent(rawAgent || rawAgentType, rawLauncher);
  const fallbackRaw = unwrappedAgent || rawLauncher || rawLabel || rawDisplayName;

  // 1. Descriptor first
  const parsedDesc = opts.driver ? parseDriverDescriptor(opts.driver as Object) : undefined;
  if (parsedDesc) {
    return buildResolvedFromDescriptor(parsedDesc, fallbackRaw);
  }

  // 2. Source-kind precedence (Codex history/app-server)
  if (isCodexSourceKind(sourceKind)) {
    return buildResolvedFromBuiltin(DRIVER_FAMILY_CODEX);
  }

  // 3. Exact candidate resolution (agent -> launcher -> agentLabel; never substring guessing)
  const primary = unwrappedAgent || rawLauncher || rawLabel;
  if (primary) {
    const core = foldDriverFamily(primary);
    if (core) return buildResolvedFromBuiltin(core);
    const staticId = STATIC_RUNTIME_ALIASES[normalizeDriverId(primary)];
    if (staticId && STATIC_RUNTIMES[staticId]) {
      const entry = STATIC_RUNTIMES[staticId];
      return {
        source: 'static',
        id: entry.id,
        family: DRIVER_FAMILY_UNKNOWN,
        knownCore: false,
        displayName: entry.displayName,
        shortName: entry.displayName,
        launcherTitle: entry.launcherTitle,
        iconKey: entry.iconKey,
        brandGlyph: driverLetterMark(entry.displayName),
        brandAccent: '',
        takeover: { supported: false, kind: DRIVER_TAKEOVER_UNKNOWN },
        permissionModes: [],
        refusesStartPermissionModes: false,
        chatPermissionModes: [],
        inboxPermissionModes: [],
        effortLevels: [],
        defaultEffort: DRIVER_EFFORT_UNKNOWN,
        allowAutoEffort: false,
        firstMessageDirectStart: false,
        resumeSession: false,
        rewind: false,
        modelRun: false,
        modelCatalog: false,
        runHere: false
      };
    }
  }

  // 5. Generic unknown driver degradation
  const unknownTitle = rawDisplayName || rawLabel || unwrappedAgent || rawLauncher;
  return {
    source: 'unknown',
    id: fallbackRaw,
    family: DRIVER_FAMILY_UNKNOWN,
    knownCore: false,
    displayName: unknownTitle,
    shortName: unknownTitle,
    launcherTitle: unknownTitle,
    iconKey: '',
    brandGlyph: driverLetterMark(unknownTitle || fallbackRaw),
    brandAccent: '',
    takeover: { supported: false, kind: DRIVER_TAKEOVER_UNKNOWN },
    permissionModes: [],
    refusesStartPermissionModes: false,
    chatPermissionModes: [],
    inboxPermissionModes: [],
    effortLevels: [],
    defaultEffort: DRIVER_EFFORT_UNKNOWN,
    allowAutoEffort: false,
    firstMessageDirectStart: false,
    resumeSession: false,
    rewind: false,
    modelRun: false,
    modelCatalog: false,
    runHere: false
  };
}

// ---------------------------------------------------------------------------
// Unified capability, title, brand, and resume-command projections
// ---------------------------------------------------------------------------

/** Reads the unified driver-level TakeoverCapability (descriptor first -> built-in fallback). */
export function resolveTakeoverCapability(
  input: DriverResolveInput | DriverDescriptorWire | string | undefined | null
): DriverTakeoverCapability {
  if (!input) return { supported: false, kind: DRIVER_TAKEOVER_UNKNOWN };
  if (typeof input === 'string') return resolveDriver(input).takeover;
  const rec = input as Object as Record<string, Object>;
  if ('takeover' in rec || 'family' in rec || 'protocol' in rec || 'version' in rec) {
    const desc = parseDriverDescriptor(rec);
    if (desc) return resolveDriver({ driver: desc }).takeover;
  }
  return resolveDriver(input as DriverResolveInput).takeover;
}

export type DriverTitleStyle = 'full' | 'compact' | 'launcher';

/**
 * Resolves the human-readable driver title across boards, decision cards, pickers,
 * and rows without fragmented per-view hardcoded title tables.
 */
export function resolveDriverDisplayTitle(
  input: DriverResolveInput | string | undefined | null,
  style: DriverTitleStyle = 'full'
): string {
  const opts = toDescriptorInput(input);
  const rawAgent = (opts.agent || opts.agentType || '').trim();
  const rawLauncher = (opts.launcher || '').trim();
  const rawLabel = (opts.agentLabel || '').trim();
  const rawDisplayName = (opts.displayName || '').trim();
  const resolved = resolveDriver(opts);

  if (style === 'launcher') {
    const key = (rawLauncher || rawAgent).trim().toLowerCase();
    // Respect explicit custom display_name unless it merely echoes the raw id or bare TRAE spelling.
    if (rawDisplayName && rawDisplayName.toLowerCase() !== key) {
      const isTraeKey = foldDriverFamily(key) === DRIVER_FAMILY_TRAEX;
      const isBareTraeLabel = isTraeKey && foldDriverFamily(rawDisplayName) === DRIVER_FAMILY_TRAEX;
      if (!isBareTraeLabel) return rawDisplayName;
    }
    if (resolved.source === 'descriptor' && resolved.displayName) return resolved.displayName;
    if (key === 'claude-desktop') return 'Claude Desktop';
    if (key === 'codex-app') return 'Codex App';
    if (resolved.source === 'builtin' || resolved.source === 'static') return resolved.launcherTitle;
    return rawDisplayName || rawLauncher || rawAgent || 'Claude Code';
  }

  if (style === 'compact') {
    // Paseo runtime unwrapping: when label is empty or echoes 'paseo', use the provider/launcher name.
    if (rawAgent.toLowerCase() === 'paseo') {
      if (rawLabel && rawLabel.toLowerCase() !== 'paseo') return rawLabel;
      if (rawLauncher && rawLauncher.toLowerCase() !== 'paseo') {
        const providerResolved = resolveDriver({ agent: rawLauncher, driver: opts.driver });
        if (providerResolved.source === 'descriptor' && providerResolved.displayName) return providerResolved.displayName;
        if (providerResolved.knownCore) return providerResolved.shortName;
        return rawLauncher;
      }
      return '';
    }
    if (resolved.source === 'descriptor' && resolved.descriptor?.display_name) {
      return resolved.descriptor.display_name;
    }
    if (resolved.knownCore) return resolved.shortName;
    return rawLabel || rawAgent || rawLauncher;
  }

  // 'full' style
  if (resolved.source === 'descriptor' && resolved.displayName) return resolved.displayName;
  if (rawLabel && !resolved.knownCore) return rawLabel;
  if (resolved.displayName) return resolved.displayName;
  return rawLabel || rawAgent || rawLauncher;
}

/**
 * Resolves a session or row's brand icon key (`'claude' | 'codex' | 'agy' | 'traex' | 'gemini' | 'opencode' | ''`)
 * using descriptor icon key first, then exact source-kind / alias folding (never substring guessing).
 */
export function resolveDriverBrandKey(input: DriverResolveInput | string | undefined | null): string {
  const resolved = resolveDriver(input);
  return resolved.iconKey;
}

export interface AgentRowBrandResolution {
  readonly brand: string;
  readonly provider: string;
  readonly glyph: string;
}

/**
 * Resolves AgentListPage row brand, provider label, and fallback letter glyph from raw session wire data.
 * Source kind (`codex_app_server`/`codex_history`) wins over `agent`; an empty legacy record defaults to Claude.
 */
export function resolveAgentRowBrand(data: Record<string, Object> | undefined | null): AgentRowBrandResolution {
  if (!data) return { brand: 'claude', provider: '', glyph: 'C' };
  const driver = extractDriverDescriptor(data);
  const agent = (readStr(data, 'agent') || readStr(data, 'agent_type')).trim();
  const label = (readStr(data, 'agent_label') || readStr(data, 'launcher')).trim();
  const sourceKind = readStr(data, 'source_kind').trim();

  if (!driver && !agent && !label && !sourceKind) {
    return { brand: 'claude', provider: '', glyph: 'C' };
  }

  const resolved = resolveDriver({
    agent,
    launcher: readStr(data, 'launcher').trim(),
    agentLabel: readStr(data, 'agent_label').trim(),
    sourceKind,
    driver
  });

  const brand = resolved.iconKey;
  let provider: string;
  if (resolved.source === 'descriptor' && resolved.descriptor?.display_name) {
    provider = resolved.descriptor.display_name;
  } else if (label) {
    provider = label;
  } else if (resolved.knownCore) {
    provider = resolved.shortName;
  } else {
    provider = agent.toLowerCase();
  }
  const glyph = (resolved.descriptor?.brand?.glyph || '').trim() || driverLetterMark(provider || resolved.displayName || agent);
  return { brand, provider, glyph };
}

function quoteShellSingle(value: string): string {
  return "'" + value.replace(/'/g, "'\\''") + "'";
}

/** Returns the CLI resume prefix (`'claude --resume '`, `'codex resume '`, `'traex resume '`, or `''`). */
export function resolveDriverResumePrefix(input: DriverResolveInput | string | undefined | null): string {
  const opts = toDescriptorInput(input);
  if ((opts.sourceKind || '').trim().toLowerCase() === 'runtime') return '';
  const resolved = resolveDriver(opts);
  if (resolved.source === 'descriptor' && resolved.descriptor?.uses?.resume_session === false) return '';
  switch (resolved.family) {
    case DRIVER_FAMILY_CODEX: return 'codex resume ';
    case DRIVER_FAMILY_TRAEX: return 'traex resume ';
    case DRIVER_FAMILY_CLAUDE: return 'claude --resume ';
    default: return '';
  }
}

/** Builds a copyable terminal resume command for a session, or `''` when unsupported. */
export function resolveDriverResumeCommand(
  input: DriverResolveInput | string | undefined | null,
  threadId: string,
  folder: string = ''
): string {
  const cleanThread = (threadId || '').trim();
  if (!/^[A-Za-z0-9_][A-Za-z0-9._:-]*$/.test(cleanThread)) return '';
  const prefix = resolveDriverResumePrefix(input);
  if (!prefix) return '';
  const cleanFolder = (folder || '').trim();
  if (!cleanFolder) return prefix + cleanThread;
  const quotedPath = cleanFolder.startsWith('~/')
    ? '~/' + quoteShellSingle(cleanFolder.slice(2))
    : quoteShellSingle(cleanFolder);
  return 'cd -- ' + quotedPath + ' && ' + prefix + cleanThread;
}
