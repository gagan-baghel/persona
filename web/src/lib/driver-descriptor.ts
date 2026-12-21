// Descriptor-first driver resolver (proto.DriverDescriptorWire -> built-in static fallback -> unknown family safe degradation).
// Headless (zero React/UI/store imports). Cold first-screen modules import only lookupDriver/lookupActiveDescriptor from
// driver-store.ts so BUILTIN_DRIVER_DESCRIPTORS and the full resolver stay off FIRST_SCREEN_BUDGET.
import { lookupActiveDescriptor, lookupDriver, normalizeDriverKey, type DriverTarget } from "./driver-store";
import type {
  DriverDescriptorWire,
  DriverEffortLevel,
  DriverFamily,
  DriverIconWire,
  DriverPermissionMode,
  DriverProtocol,
  DriverTakeoverKind,
  Session,
} from "./types";

export { lookupActiveDescriptor, type DriverTarget } from "./driver-store";

export const KNOWN_DRIVER_FAMILIES = ["claude", "codex", "agy", "traex"] as const;
export type KnownDriverFamily = (typeof KNOWN_DRIVER_FAMILIES)[number];

export const KNOWN_DRIVER_PROTOCOLS = ["cli", "app-server", "acp"] as const;
export type KnownDriverProtocol = (typeof KNOWN_DRIVER_PROTOCOLS)[number];

export const KNOWN_PERMISSION_MODES = ["default", "acceptEdits", "plan", "auto", "bypassPermissions"] as const;
export type KnownPermissionMode = (typeof KNOWN_PERMISSION_MODES)[number];

export const KNOWN_EFFORT_LEVELS = ["minimal", "low", "medium", "high", "xhigh", "max", "ultra"] as const;
export type KnownEffortLevel = (typeof KNOWN_EFFORT_LEVELS)[number];

export const KNOWN_TAKEOVER_KINDS = ["claude", "codex", "driver"] as const;
export type KnownTakeoverKind = (typeof KNOWN_TAKEOVER_KINDS)[number];

/** Maps a wire family to the closed core enum, collapsing unknown/newer-peer strings to "". */
export function parseDriverFamily(raw: DriverFamily | string | undefined | null): KnownDriverFamily | "" {
  const id = (raw ?? "").trim().toLowerCase();
  return (KNOWN_DRIVER_FAMILIES as readonly string[]).includes(id) ? (id as KnownDriverFamily) : "";
}

/** Maps a wire protocol to the closed enum, collapsing unknown strings to "". */
export function parseDriverProtocol(raw: DriverProtocol | string | undefined | null): KnownDriverProtocol | "" {
  const id = (raw ?? "").trim().toLowerCase();
  return (KNOWN_DRIVER_PROTOCOLS as readonly string[]).includes(id) ? (id as KnownDriverProtocol) : "";
}

/** Maps a wire permission mode to the closed enum, collapsing unknown tokens to "". */
export function parseDriverPermissionMode(raw: DriverPermissionMode | string | undefined | null): KnownPermissionMode | "" {
  const id = (raw ?? "").trim();
  return (KNOWN_PERMISSION_MODES as readonly string[]).includes(id) ? (id as KnownPermissionMode) : "";
}

/** Maps a wire effort level to the closed enum, collapsing unknown tokens to "". */
export function parseDriverEffortLevel(raw: DriverEffortLevel | string | undefined | null): KnownEffortLevel | "" {
  const id = (raw ?? "").trim();
  return (KNOWN_EFFORT_LEVELS as readonly string[]).includes(id) ? (id as KnownEffortLevel) : "";
}

/** Maps a wire takeover kind to the closed enum, collapsing unknown tokens to "". */
export function parseDriverTakeoverKind(raw: DriverTakeoverKind | string | undefined | null): KnownTakeoverKind | "" {
  const id = (raw ?? "").trim().toLowerCase();
  return (KNOWN_TAKEOVER_KINDS as readonly string[]).includes(id) ? (id as KnownTakeoverKind) : "";
}

/** Filters wire permission modes to recognized canonical Persona ids, preserving order without duplicates. */
export function filterKnownPermissionModes(modes: readonly (DriverPermissionMode | string)[] | undefined | null): KnownPermissionMode[] {
  if (!modes?.length) return [];
  return Array.from(new Set(modes.map(parseDriverPermissionMode).filter((m): m is KnownPermissionMode => Boolean(m))));
}

/** Filters wire effort levels to recognized canonical effort ids, preserving order without duplicates. */
export function filterKnownEffortLevels(efforts: readonly (DriverEffortLevel | string)[] | undefined | null): KnownEffortLevel[] {
  if (!efforts?.length) return [];
  return Array.from(new Set(efforts.map(parseDriverEffortLevel).filter((e): e is KnownEffortLevel => Boolean(e))));
}

const SAFE_ACCENT_RE = /^(?:var\(--[a-z0-9-]+\)|#[0-9a-fA-F]{3}|#[0-9a-fA-F]{6}|#[0-9a-fA-F]{8})$/;
const CTRL_RE = /[\u0000-\u001f\u007f]/;

/** Validates a descriptor brand accent color: allows only design-system CSS vars or 3/6/8-digit hex colors. */
export function isSafeBrandAccent(accent: string | undefined | null): string | undefined {
  const trimmed = accent?.trim();
  return trimmed && SAFE_ACCENT_RE.test(trimmed) ? trimmed : undefined;
}

/** Validates a descriptor icon path for extension assets (root-relative, no traversal) or https URLs. */
export function isSafeDriverIconPath(kind: string | undefined, path: string | undefined | null): string | undefined {
  const s = path?.trim();
  if (!s || CTRL_RE.test(s)) return undefined;
  if (kind === "extension") {
    if (!s.startsWith("/") || s.startsWith("//") || s.includes("\\") || s.split("/").includes("..")) return undefined;
    return s;
  }
  if (kind === "url") {
    if (!/^https:\/\//i.test(s)) return undefined;
    const auth = s.slice("https://".length).split(/[/?#]/, 1)[0];
    if (!auth || auth.includes("@") || auth.includes("\\")) return undefined;
    try {
      const u = new URL(s);
      if (u.protocol !== "https:" || !u.hostname || u.username || u.password) return undefined;
      return u.href;
    } catch {
      return undefined;
    }
  }
  return undefined;
}

const CLAUDE_MODES: KnownPermissionMode[] = ["default", "acceptEdits", "plan", "auto", "bypassPermissions"];
const INBOX_MODES_AGENT: KnownPermissionMode[] = ["default", "acceptEdits", "auto", "bypassPermissions"];
const CLAUDE_EFFORTS: KnownEffortLevel[] = ["low", "medium", "high", "xhigh", "max"];
const CODEX_EFFORTS: KnownEffortLevel[] = ["minimal", "low", "medium", "high", "xhigh", "max", "ultra"];

/** Static built-in descriptor table aligned with server/internal/agentexec/builtin/descriptors.go.
 *  Used strictly as fallback when an older hub omits `driver`. */
export const BUILTIN_DRIVER_DESCRIPTORS: Readonly<Record<KnownDriverFamily, DriverDescriptorWire>> = {
  claude: {
    version: 1,
    family: "claude",
    protocol: "cli",
    display_name: "Claude Code",
    aliases: ["claude-code", "claudecode"],
    icon: { kind: "builtin", key: "claude" },
    permission_modes: CLAUDE_MODES,
    inbox_permission_modes: INBOX_MODES_AGENT,
    effort_levels: CLAUDE_EFFORTS,
    allow_auto_effort: true,
    uses: { interactive_session: true, hosted_assistant: true, model_invocation: true, model_discovery: true, health_probe: true, terminal_pane: true, resume_session: true },
    dispatch: { native_inbox: true, native_review: true, headless: true },
    runtime: { wire_protocols: ["anthropic_messages"], effort_via: "cli_flag", live_switch: ["model", "effort"], resume_across_channel: true, model_families: ["claude"], managed: true },
    behaviors: { run_here: true, history: true, assistant: true, model_run: true, model_catalog: true, transcript_kinds: ["claude-jsonl"] },
    takeover: { supported: true, kind: "claude" },
  },
  codex: {
    version: 1,
    family: "codex",
    protocol: "app-server",
    display_name: "Codex",
    aliases: ["codex-cli", "codexcli"],
    icon: { kind: "builtin", key: "codex" },
    permission_modes: CLAUDE_MODES,
    inbox_permission_modes: INBOX_MODES_AGENT,
    effort_levels: CODEX_EFFORTS,
    allow_auto_effort: true,
    uses: { interactive_session: true, hosted_assistant: true, model_invocation: true, model_discovery: true, health_probe: true, terminal_pane: true, resume_session: true },
    dispatch: { native_inbox: true, native_review: true, headless: true },
    runtime: { wire_protocols: ["openai_responses"], effort_via: "cli_flag", live_switch: ["model", "effort"], resume_across_channel: true, model_families: ["gpt"], managed: true },
    behaviors: { first_message_direct_start: true, run_here: true, history: true, assistant: true, model_run: true, model_catalog: true, transcript_kinds: ["codex-rollout", "codex-sqlite"] },
    takeover: { supported: true, kind: "codex" },
  },
  agy: {
    version: 1,
    family: "agy",
    protocol: "acp",
    display_name: "Antigravity",
    aliases: ["antigravity"],
    icon: { kind: "builtin", key: "agy" },
    permission_modes: CLAUDE_MODES,
    inbox_permission_modes: ["default", "acceptEdits", "bypassPermissions"],
    effort_levels: CLAUDE_EFFORTS,
    allow_auto_effort: false,
    uses: { interactive_session: true, hosted_assistant: true, model_invocation: true, model_discovery: true, health_probe: true, terminal_pane: true, resume_session: true },
    dispatch: { companion: true, headless: true, needs_assistant_backend: true },
    runtime: { wire_protocols: ["gemini_native"], effort_via: "acp_config", live_switch: ["model"], resume_across_channel: true, model_families: ["gemini"], managed: true },
    behaviors: { history: true, assistant: true, model_run: true, model_catalog: true, transcript_kinds: ["agy-json"] },
  },
  traex: {
    version: 1,
    family: "traex",
    protocol: "cli",
    display_name: "TRAE CLI",
    aliases: ["traecli", "trae-cli", "trae_cli"],
    icon: { kind: "builtin", key: "traex" },
    refuses_start_permission_modes: true,
    chat_permission_modes: CLAUDE_MODES,
    inbox_permission_modes: INBOX_MODES_AGENT,
    effort_levels: CODEX_EFFORTS,
    allow_auto_effort: false,
    uses: { interactive_session: true, hosted_assistant: true, model_invocation: false, model_discovery: true, health_probe: true, terminal_pane: true, resume_session: true },
    dispatch: { native_inbox: true, chat_modes: true },
    behaviors: { history: true, assistant: true, model_run: false, model_catalog: true, transcript_kinds: ["codex-rollout"] },
  },
};

const BUILTIN_ALIAS_TO_FAMILY: Record<string, KnownDriverFamily> = {
  claude: "claude",
  claudecode: "claude",
  codex: "codex",
  codexcli: "codex",
  agy: "agy",
  antigravity: "agy",
  traex: "traex",
  traecli: "traex",
};

/** Folds an agent/driver alias to a canonical family id using active descriptor aliases first, then built-ins. */
export function foldDriverAlias(raw: string | undefined | null, explicit?: DriverDescriptorWire): string {
  const trimmed = (raw ?? "").trim().toLowerCase();
  const key = normalizeDriverKey(trimmed);
  if (!key) return "";
  const live = explicit ?? lookupDriver(trimmed);
  if (live) {
    const liveFamily = (live.family ?? "").trim().toLowerCase();
    if (liveFamily) return liveFamily;
    const ext = (live.ext_id ?? "").trim().toLowerCase();
    if (ext) return ext;
  }
  return BUILTIN_ALIAS_TO_FAMILY[key] ?? trimmed;
}

export interface ResolvedDriverIcon {
  kind: "builtin" | "extension" | "url" | "letter";
  key?: string;
  path?: string;
  accent?: string;
  glyph?: string;
}

export interface ResolvedDriver {
  family: string;
  knownFamily: KnownDriverFamily | "";
  protocol: KnownDriverProtocol | "";
  fromDescriptor: boolean;
  descriptor?: DriverDescriptorWire;
  displayName: string;
  aliases: readonly string[];
  icon: ResolvedDriverIcon;
  permissionModes: readonly KnownPermissionMode[];
  refusesStartPermissionModes: boolean;
  chatPermissionModes: readonly KnownPermissionMode[];
  inboxPermissionModes: readonly KnownPermissionMode[];
  effortLevels: readonly KnownEffortLevel[];
  defaultEffort: KnownEffortLevel | "";
  allowAutoEffort: boolean;
  uses: {
    interactiveSession: boolean;
    hostedAssistant: boolean;
    modelInvocation: boolean;
    modelDiscovery: boolean;
    healthProbe: boolean;
    terminalPane: boolean;
    resumeSession: boolean;
  };
  dispatch: {
    nativeInbox: boolean;
    nativeReview: boolean;
    companion: boolean;
    headless: boolean;
    needsAssistantBackend: boolean;
    chatModes: boolean;
  };
  runtime: {
    managed?: boolean;
    effortVia?: string;
    liveSwitch: readonly string[];
    resumeAcrossChannel: boolean;
    modelFamilies: readonly string[];
  };
  behaviors: {
    firstMessageDirectStart: boolean;
    rewind: boolean;
    fork: boolean;
    runHere: boolean;
    terminalClaim: boolean;
    transcriptKinds: readonly string[];
    history: boolean;
    checkpoint: boolean;
    assistant: boolean;
    modelRun: boolean;
    modelCatalog: boolean;
    usageReader: boolean;
    hookInstall: boolean;
  };
  takeover: {
    supported: boolean;
    kind: KnownTakeoverKind | "";
  };
}

function resolveIconSpec(icon: DriverIconWire | undefined, brand: DriverDescriptorWire["brand"], fallbackKey: string): ResolvedDriverIcon {
  const accent = isSafeBrandAccent(brand?.accent);
  const glyph = brand?.glyph?.trim() || undefined;
  if (icon?.kind === "builtin" && icon.key?.trim()) {
    return { kind: "builtin", key: icon.key.trim().toLowerCase(), accent, glyph };
  }
  if (icon?.kind === "extension" || icon?.kind === "url") {
    const iconKind: "extension" | "url" = icon.kind === "extension" ? "extension" : "url";
    const safePath = isSafeDriverIconPath(iconKind, icon.path);
    if (safePath) return { kind: iconKind, path: safePath, key: icon.key?.trim() || undefined, accent, glyph };
  }
  if (fallbackKey) return { kind: "builtin", key: fallbackKey, accent, glyph };
  return { kind: "letter", accent, glyph };
}

function extractRawIdentity(target: DriverTarget): { rawId: string; fallbackLabel?: string } {
  if (!target) return { rawId: "" };
  if (typeof target === "string") return { rawId: target.trim() };
  const t = target as { source_kind?: string | null; agent_type?: string; agent?: string | null; launcher?: string; name?: string; display_name?: string; agent_label?: string };
  const isCodexSource = t.source_kind === "codex_app_server" || t.source_kind === "codex_history";
  const rawId = isCodexSource ? "codex" : (t.agent_type?.trim() || t.agent?.trim() || t.launcher?.trim() || t.name?.trim() || "");
  return { rawId, fallbackLabel: (t.display_name ?? t.agent_label)?.trim() || undefined };
}

function buildResolved(desc: DriverDescriptorWire, fromDescriptor: boolean, fallbackFamily: string, fallbackLabel?: string): ResolvedDriver {
  const knownFamily = parseDriverFamily(desc.family) || (!desc.family ? parseDriverFamily(fallbackFamily) : "");
  const rawFamily = (desc.family ?? "").trim().toLowerCase()
    || (desc.ext_id ?? "").trim().toLowerCase()
    || fallbackFamily.trim().toLowerCase();
  const family = knownFamily || rawFamily;
  const protocol = parseDriverProtocol(desc.protocol);
  const displayName = desc.display_name?.trim() || fallbackLabel || family;
  const takeoverKind = parseDriverTakeoverKind(desc.takeover?.kind);

  return {
    family,
    knownFamily,
    protocol,
    fromDescriptor,
    descriptor: fromDescriptor ? desc : undefined,
    displayName,
    aliases: desc.aliases ? [...desc.aliases] : [],
    icon: resolveIconSpec(desc.icon, desc.brand, knownFamily),
    permissionModes: filterKnownPermissionModes(desc.permission_modes),
    refusesStartPermissionModes: Boolean(desc.refuses_start_permission_modes),
    chatPermissionModes: filterKnownPermissionModes(desc.chat_permission_modes),
    inboxPermissionModes: filterKnownPermissionModes(desc.inbox_permission_modes),
    effortLevels: filterKnownEffortLevels(desc.effort_levels),
    defaultEffort: parseDriverEffortLevel(desc.default_effort),
    allowAutoEffort: Boolean(desc.allow_auto_effort),
    uses: {
      interactiveSession: Boolean(desc.uses?.interactive_session),
      hostedAssistant: Boolean(desc.uses?.hosted_assistant),
      modelInvocation: Boolean(desc.uses?.model_invocation),
      modelDiscovery: Boolean(desc.uses?.model_discovery),
      healthProbe: Boolean(desc.uses?.health_probe),
      terminalPane: Boolean(desc.uses?.terminal_pane),
      resumeSession: Boolean(desc.uses?.resume_session),
    },
    dispatch: {
      nativeInbox: Boolean(desc.dispatch?.native_inbox),
      nativeReview: Boolean(desc.dispatch?.native_review),
      companion: Boolean(desc.dispatch?.companion),
      headless: Boolean(desc.dispatch?.headless),
      needsAssistantBackend: Boolean(desc.dispatch?.needs_assistant_backend),
      chatModes: Boolean(desc.dispatch?.chat_modes),
    },
    runtime: {
      managed: desc.runtime?.managed,
      effortVia: desc.runtime?.effort_via,
      liveSwitch: desc.runtime?.live_switch ? [...desc.runtime.live_switch] : [],
      resumeAcrossChannel: Boolean(desc.runtime?.resume_across_channel),
      modelFamilies: desc.runtime?.model_families ? [...desc.runtime.model_families] : [],
    },
    behaviors: {
      firstMessageDirectStart: Boolean(desc.behaviors?.first_message_direct_start),
      rewind: Boolean(desc.behaviors?.rewind),
      fork: Boolean(desc.behaviors?.fork),
      runHere: Boolean(desc.behaviors?.run_here),
      terminalClaim: Boolean(desc.behaviors?.terminal_claim),
      transcriptKinds: desc.behaviors?.transcript_kinds ? [...desc.behaviors.transcript_kinds] : [],
      history: Boolean(desc.behaviors?.history),
      checkpoint: Boolean(desc.behaviors?.checkpoint),
      assistant: Boolean(desc.behaviors?.assistant),
      modelRun: Boolean(desc.behaviors?.model_run),
      modelCatalog: Boolean(desc.behaviors?.model_catalog),
      usageReader: Boolean(desc.behaviors?.usage_reader),
      hookInstall: Boolean(desc.behaviors?.hook_install),
    },
    takeover: {
      supported: Boolean(desc.takeover?.supported),
      kind: takeoverKind,
    },
  };
}

/** Resolves a launcher, session, or raw agent id into a typed ResolvedDriver:
 *  live descriptor (inline or driver-store) -> built-in static table fallback -> unknown third-party safe degradation. */
export function resolveDriver(target: DriverTarget, explicitDescriptor?: DriverDescriptorWire): ResolvedDriver {
  const { rawId, fallbackLabel } = extractRawIdentity(target);
  const live = lookupActiveDescriptor(target, explicitDescriptor);
  if (live) return buildResolved(live, true, rawId, fallbackLabel);
  const normalized = normalizeDriverKey(rawId);
  const builtinFamily = normalized ? BUILTIN_ALIAS_TO_FAMILY[normalized] : "claude";
  if (builtinFamily) return buildResolved(BUILTIN_DRIVER_DESCRIPTORS[builtinFamily], false, builtinFamily, fallbackLabel);
  return buildResolved({}, false, rawId.toLowerCase(), fallbackLabel);
}

/** Returns the live descriptor's display name if present; undefined when absent so callers use legacy tables. */
export function driverDisplayName(target: DriverTarget, explicitDescriptor?: DriverDescriptorWire): string | undefined {
  const name = lookupActiveDescriptor(target, explicitDescriptor)?.display_name?.trim();
  return name || undefined;
}

/** Returns permission modes declared by a live descriptor for `scope`, or undefined when no live descriptor exists. */
export function driverPermissionModes(
  target: DriverTarget,
  scope: "start" | "chat" | "inbox" = "start",
  explicitDescriptor?: DriverDescriptorWire,
): KnownPermissionMode[] | undefined {
  const live = lookupActiveDescriptor(target, explicitDescriptor);
  if (!live) return undefined;
  if (scope === "start") {
    if (live.refuses_start_permission_modes) return [];
    return live.permission_modes ? filterKnownPermissionModes(live.permission_modes) : undefined;
  }
  const raw = scope === "chat" ? (live.chat_permission_modes ?? live.permission_modes) : (live.inbox_permission_modes ?? live.permission_modes);
  return raw ? filterKnownPermissionModes(raw) : undefined;
}

/** Returns effort levels declared by a live descriptor, or undefined when absent so callers use legacy rules. */
export function driverEffortLevels(
  target: DriverTarget,
  explicitDescriptor?: DriverDescriptorWire,
): KnownEffortLevel[] | undefined {
  const live = lookupActiveDescriptor(target, explicitDescriptor);
  return live?.effort_levels ? filterKnownEffortLevels(live.effort_levels) : undefined;
}

export interface ResolvedTakeover {
  supported: boolean;
  kind: KnownTakeoverKind | "";
  running: boolean;
  canResume: boolean;
  reason?: string;
  source: "capability" | "descriptor" | "none";
}

/** Unified takeover capability resolution across Session.capabilities (claude_takeover / takeover / takeover_kind)
 *  and DriverDescriptorWire.takeover, preserving exact legacy Claude/Codex behavior when fields are absent. */
export function resolveTakeover(
  session: Pick<Session, "machine_id" | "agent" | "launcher" | "source_kind" | "driver" | "capabilities"> | undefined,
  explicitDescriptor?: DriverDescriptorWire,
): ResolvedTakeover {
  if (!session) return { supported: false, kind: "", running: false, canResume: false, source: "none" };
  const caps = session.capabilities;
  const live = lookupActiveDescriptor(session, explicitDescriptor);

  if (caps?.claude_takeover) {
    return {
      supported: true,
      kind: "claude",
      running: caps.claude_takeover.running,
      canResume: caps.claude_takeover.can_resume,
      reason: caps.claude_takeover.reason,
      source: "capability",
    };
  }
  if (caps?.takeover) {
    const capKind = parseDriverTakeoverKind(caps.takeover_kind);
    const descKind = live?.takeover?.supported ? parseDriverTakeoverKind(live.takeover.kind) : "";
    const legacyKind: KnownTakeoverKind = session.agent === "claude" ? "claude" : "codex";
    return {
      supported: true,
      kind: capKind || descKind || legacyKind,
      running: caps.takeover.running,
      canResume: caps.takeover.can_resume,
      reason: caps.takeover.reason,
      source: "capability",
    };
  }
  if (live) {
    const supported = Boolean(live.takeover?.supported);
    return {
      supported,
      kind: supported ? parseDriverTakeoverKind(live.takeover?.kind) : "",
      running: false,
      canResume: false,
      source: supported ? "descriptor" : "none",
    };
  }
  if (session.agent === "claude") {
    return { supported: false, kind: "claude", running: false, canResume: false, source: "none" };
  }
  if (session.agent === "codex" || session.source_kind === "codex_app_server" || session.source_kind === "codex_history") {
    return { supported: false, kind: "codex", running: false, canResume: false, source: "none" };
  }
  return { supported: false, kind: "", running: false, canResume: false, source: "none" };
}

/** Whether a driver/session supports native async question cards (`request_user_input_async`):
 *  session capability -> live descriptor (app-server / codex transcript kinds) -> legacy `agent === "codex"`. */
export function driverSupportsNativeAsyncQuestion(
  agent: string | undefined | null,
  session?: Pick<Session, "machine_id" | "agent" | "launcher" | "source_kind" | "driver" | "capabilities">,
  explicitDescriptor?: DriverDescriptorWire,
): boolean {
  if (typeof session?.capabilities?.native_async_question === "boolean") {
    return session.capabilities.native_async_question;
  }
  const target: DriverTarget = session ? { ...session, agent: agent || session.agent } : agent;
  const live = lookupActiveDescriptor(target, explicitDescriptor);
  if (live) {
    const kinds = live.behaviors?.transcript_kinds;
    return parseDriverProtocol(live.protocol) === "app-server" || Boolean(kinds?.includes("codex-rollout") || kinds?.includes("codex-sqlite"));
  }
  return agent === "codex";
}
