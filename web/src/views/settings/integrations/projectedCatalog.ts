import { t } from "../../../i18n";
import type {
  DecodedCapabilityAvailability, DecodedCapabilityCatalogItem, DecodedCapabilityRef,
} from "../../../lib/capabilities-catalog";
import type { IntegrationCategoryID } from "../../../lib/capabilities-catalog-wire";
import type {
  IntegrationAvailability, IntegrationCatalogItem, IntegrationFilterCapability, IntegrationKind,
  IntegrationSourceAvailability,
} from "../../../lib/integrations-projection-wire";
import { subscriptionSourceState } from "../../../lib/subscriptions";
import type { IntegrationView } from "../../../lib/settings-href";
import { supportsIcon, type IconName } from "../../../ui/icons";
import type { IntegrationItem, IntegrationTone } from "./catalog";

export const capabilityLabel = {
  channels: "settings-integrations.cap_channels",
  data: "settings-integrations.cap_data",
  tools: "settings-integrations.cap_tools",
};

/** Maps server category icon tokens (cross-platform semantic names) to Web IconName with generic fallback. */
const CATEGORY_ICON_MAP: Record<string, IconName> = {
  channels: "chat",
  archive: "archive",
  byApp: "grid",
  skills: "sparkles",
  recording: "mic",
  model: "sliders",
  lightMode: "sun",
  machine: "machine",
  diagnostics: "activity",
};

/** Resolves a server-provided category icon name to a valid Web IconName, degrading unknown names to a generic icon. */
export function resolveCategoryIcon(icon?: string): IconName {
  if (!icon) return "tag";
  if (Object.prototype.hasOwnProperty.call(CATEGORY_ICON_MAP, icon)) {
    return CATEGORY_ICON_MAP[icon]!;
  }
  return supportsIcon(icon) ? (icon as IconName) : "tag";
}

/** Localized copy keys and icons for all 22 built-in server modules (kept in lazy settings-integrations namespace). */
const BUILTIN_MODULE_META: Record<string, { key: string; icon: IconName }> = {
  briefing: { key: "briefing", icon: "sun" },
  "cache-monitor": { key: "cache_monitor", icon: "gauge" },
  "computer-use": { key: "computer_use", icon: "machine" },
  "engines-extra": { key: "engines_extra", icon: "terminal" },
  "execution-pools": { key: "execution_pools", icon: "hub" },
  github: { key: "github", icon: "git" },
  health: { key: "health", icon: "heart" },
  imessage: { key: "imessage", icon: "chat" },
  "knowledge-history": { key: "knowledge_history", icon: "book" },
  lark: { key: "lark", icon: "send" },
  mail: { key: "mail", icon: "mail" },
  office: { key: "office", icon: "file" },
  "personal-todos": { key: "personal_todos", icon: "checklist" },
  "phone-extra": { key: "phone_extra", icon: "phone" },
  recording: { key: "recording", icon: "mic" },
  "screen-share": { key: "screen_share", icon: "monitor" },
  "second-opinion": { key: "second_opinion", icon: "sparkles" },
  "task-workspace": { key: "task_workspace", icon: "layers" },
  voice: { key: "voice", icon: "voice" },
  volc: { key: "volc", icon: "volume" },
  "web-publishing": { key: "web_publishing", icon: "web" },
  "weekly-review": { key: "weekly_review", icon: "calendar" },
};

/** Human-readable localized title and description for any of the 22 built-in modules. */
export function builtinModuleCopy(moduleId: string | undefined): { title: string; description: string } | null {
  if (!moduleId || !Object.prototype.hasOwnProperty.call(BUILTIN_MODULE_META, moduleId)) return null;
  const key = BUILTIN_MODULE_META[moduleId]!.key;
  return {
    title: t(`settings-integrations.module_${key}_title`),
    description: t(`settings-integrations.module_${key}_desc`),
  };
}

/** Icon for a built-in module or resource ID when no brand/extension logo applies. */
export function builtinModuleIcon(id: string | undefined, categoryIcon?: string): IconName {
  if (id && Object.prototype.hasOwnProperty.call(BUILTIN_MODULE_META, id)) {
    return BUILTIN_MODULE_META[id]!.icon;
  }
  if (id === "feishu-bot") return "send";
  if (id === "iphone") return "phone";
  if (categoryIcon) return resolveCategoryIcon(categoryIcon);
  return "plug";
}

export function isPersonaAppRef(ref?: { kind: string; id: string }): boolean {
  return ref?.kind === "channel" && ref.id === "apps";
}

export function projectionStatus(
  { state, reason }: IntegrationAvailability | DecodedCapabilityAvailability,
  ref?: { kind: string; id: string },
): { text: string; tone: IntegrationTone } {
  if (isPersonaAppRef(ref) && (state === "read_only" || state === "available")) {
    return { text: t("settings-integrations.status_default_available"), tone: "green" };
  }
  switch (state) {
    case "available": return { text: t("settings-integrations.projection_available"), tone: "green" };
    case "needs_setup": return { text: t("settings-integrations.status_not_configured"), tone: "idle" };
    case "disabled": return { text: t("settings-integrations.status_off"), tone: "idle" };
    case "module_off": return { text: t("settings-integrations.projection_module_off"), tone: "idle" };
    case "read_only": return { text: t("settings-integrations.projection_read_only"), tone: "idle" };
    case "unavailable": break;
    default: return { text: t("settings-integrations.projection_available"), tone: "idle" };
  }
  switch (reason) {
    case "rate_limited": return { text: t("settings-integrations.sub_alert_rate_limited"), tone: "orange" };
    case "not_connected": return { text: t("settings-integrations.sub_alert_not_connected"), tone: "orange" };
    case "runtime_error": return { text: t("settings-integrations.status_error"), tone: "red" };
    default: return { text: t("settings-extensions.unavailable"), tone: "red" };
  }
}

const sourceLabels = {
  extensions: "settings-extensions.title",
  channels: "settings-channels.title",
  connectors: "settings-integrations.filter_data",
  subscriptions: "subscriptions.row",
  service: "settings-integrations.group_builtin",
};

export function projectionSourceErrors(sources: readonly IntegrationSourceAvailability[]): string[] {
  return sources.flatMap(({ source, ref, availability }) => {
    if (availability.reason !== "read_failed") return [];
    if (source === "service" && ref?.id === "mail") return [t("settings-connectors.mail")];
    if (source === "service" && ref?.id === "feishu-bot") return [t("settings-feishubot.title")];
    return [t(sourceLabels[source])];
  });
}

export function projectedIntegrationView({ kind, id }: { kind: string; id: string }): IntegrationView {
  if (kind === "push_source" || kind === "subscription") {
    return { kind: "source", state: subscriptionSourceState(id) };
  }
  if (kind === "builtin_module") {
    return { kind: "builtin_module", id };
  }
  if (kind === "extension") return { kind: "extension", id };
  if (kind === "channel") return { kind: "channel", id };
  if (kind === "connector") return { kind: "connector", id };
  return { kind: "builtin", id };
}

/** Derives legacy 3-bucket capabilities from open category slugs so shared ordering helpers stay deterministic. */
function legacyCapabilitiesFromCategories(categories: readonly IntegrationCategoryID[]): IntegrationFilterCapability[] {
  const caps = new Set<IntegrationFilterCapability>();
  for (const id of categories) {
    if (id === "channels" || id === "voice_media") caps.add("channels");
    else if (id === "data") caps.add("data");
    else caps.add("tools");
  }
  if (caps.size === 0) caps.add("tools");
  return (["channels", "data", "tools"] as const).filter((c) => caps.has(c));
}

/** Keeps the existing row layout and translates the typed v1 server resource to a Settings address. */
export function projectedCatalogItem(item: IntegrationCatalogItem): IntegrationItem {
  const { ref, origin, name, availability, capabilities, capability_availability } = item;
  const { id, manager } = ref;
  const view = projectedIntegrationView(ref);
  const sourceState = view.kind === "source" ? view.state : undefined;
  const status = projectionStatus(availability, ref);
  const subjectProblems = capability_availability?.filter((cap) => cap.availability.state !== "available") ?? [];
  const problemSubtitle = subjectProblems.map(({ capability, availability }) => t("settings-integrations.projection_capability_status", {
    capability: t(capabilityLabel[capability]), status: projectionStatus(availability).text,
  })).join(" · ");
  const subtitle = problemSubtitle || (isPersonaAppRef(ref) ? t("settings-integrations.persona_auto_subtitle") : "");
  const failedCapability = subjectProblems.some(({ availability }) => availability.state === "unavailable");
  const alert = item.subscription_alert;
  let subscriptionAlert: IntegrationItem["subscriptionAlert"];
  if (alert) {
    const stateText = t(`settings-integrations.sub_alert_${alert.state}`);
    const label = typeof alert.label === "string" ? alert.label.trim() : "";
    const message = typeof alert.message === "string" ? alert.message.trim() : "";
    subscriptionAlert = {
      count: alert.count, state: alert.state, tone: alert.state === "failing" ? "red" : "orange",
      badgeText: alert.count > 1 ? t("settings-integrations.sub_alert_count", { count: alert.count }) : stateText,
      detailText: label ? (message ? `${label}: ${message}` : `${label} · ${stateText}`) : message || stateText,
    };
  }
  return {
    ref: {
      manager: ref.manager as unknown as DecodedCapabilityRef["manager"],
      kind: ref.kind,
      id: ref.id as unknown as DecodedCapabilityRef["id"],
    },
    origin, sourceState, view, name, id, manager, capabilities,
    key: JSON.stringify([manager, ref.kind, id]),
    kind: ref.kind === "extension" ? "extension" : sourceState ? "source" : "builtin",
    builtinExtension: origin === "builtin_extension",
    availabilityState: availability.state,
    relationshipIssue: item.relationship_issue,
    statusText: status.text,
    tone: status.tone,
    subtitle,
    alertTone: failedCapability ? "red" : status.tone === "red" || status.tone === "orange" ? status.tone : undefined,
    subscriptionAlert,
  };
}

/** Translates a pure `/api/v1/assistant/capabilities` item into the unified Settings catalog row. */
export function capabilityCatalogItem(item: DecodedCapabilityCatalogItem): IntegrationItem {
  const { ref, origin, availability, categories, tier, module_lifecycle, contributions } = item;
  const { id, manager } = ref;
  const view = projectedIntegrationView(ref);
  const sourceState = view.kind === "source" ? view.state : undefined;
  const status = projectionStatus(availability, ref);
  const isBuiltinOrigin = origin === "builtin_module" || origin === "builtin_service" || origin === "builtin_extension" ||
    (origin === "standalone_connector" && Boolean(module_lifecycle?.compiled));
  const moduleId = module_lifecycle?.module_id ?? (ref.kind === "builtin_module" ? id : undefined);
  const localizedBuiltin = isBuiltinOrigin ? builtinModuleCopy(moduleId) : null;
  const name = localizedBuiltin?.title ?? (item.name.trim() || id);
  const description = localizedBuiltin?.description ?? item.description;
  const lifecycleNote = module_lifecycle?.restart_required
    ? t("settings-integrations.restart_pending_hint")
    : module_lifecycle?.reason;
  const subtitle = lifecycleNote || description || (isPersonaAppRef(ref) ? t("settings-integrations.persona_auto_subtitle") : "");
  return {
    ref,
    origin,
    sourceState,
    view,
    name,
    rawName: item.name,
    description,
    id,
    manager,
    capabilities: legacyCapabilitiesFromCategories(categories),
    categoryIds: categories,
    tier,
    moduleLifecycle: module_lifecycle,
    contributions,
    key: JSON.stringify([manager, ref.kind, id]),
    kind: ref.kind === "extension" ? "extension" : sourceState ? "source" : "builtin",
    builtinExtension: origin === "builtin_extension",
    availabilityState: availability.state,
    relationshipIssue: item.relationship_issue,
    statusText: status.text,
    tone: status.tone,
    subtitle,
    alertTone: status.tone === "red" || status.tone === "orange" ? status.tone : undefined,
  };
}

/** Old built-in addresses included service, channel and connector ids in a single namespace. */
export function projectedResource(view: IntegrationView, items?: readonly IntegrationCatalogItem[]): { kind: IntegrationKind; id: string } | null {
  switch (view.kind) {
    case "extension":
    case "channel":
    case "connector": return { kind: view.kind, id: view.id };
    case "builtin":
      if (items?.some(({ ref }) => ref.kind === "service" && ref.id === view.id)) return { kind: "service", id: view.id };
      if (view.id === "lark" || view.id === "github" || view.id === "imessage" || view.id === "larkcli") {
        return { kind: "connector", id: view.id };
      }
      if (view.id === "apps" || view.id === "voice" || view.id === "feishu-mention" || view.id === "feishu") {
        return { kind: "channel", id: view.id };
      }
      return { kind: "service", id: view.id };
    case "source": {
      try {
        const state = JSON.parse(view.state) as { p?: string; id?: string } | null;
        if (state?.p !== "source" || typeof state.id !== "string" || !state.id) return null;
        const push = items?.some(({ ref }) => ref.kind === "push_source" && ref.id === state.id);
        return { kind: push ? "push_source" : "subscription", id: state.id };
      } catch {
        return null;
      }
    }
    default: return null;
  }
}

/** Resolves a Settings IntegrationView into a canonical capability detail resource `(kind, id)`. */
export function capabilityResource(
  view: IntegrationView,
  items?: readonly DecodedCapabilityCatalogItem[],
): { kind: string; id: string } | null {
  if (view.kind === "builtin_module") {
    // Module settings links name the module. The target assistant's catalog owns the actual host address.
    if (!items) return null;
    const host = items.find(({ module_lifecycle }) => module_lifecycle?.module_id === view.id)?.ref;
    return host ? { kind: host.kind, id: host.id } : { kind: "builtin_module", id: view.id };
  }
  if (view.kind === "builtin") {
    const matched = items?.find(({ ref }) => ref.id === view.id && ref.kind !== "extension" && ref.kind !== "push_source" && ref.kind !== "subscription");
    if (matched) return { kind: matched.ref.kind, id: matched.ref.id };
  }
  if (view.kind === "source") {
    try {
      const state = JSON.parse(view.state) as { p?: string; id?: string } | null;
      if (state?.p !== "source" || typeof state.id !== "string" || !state.id) return null;
      const push = items?.some(({ ref }) => ref.kind === "push_source" && ref.id === state.id);
      return { kind: push ? "push_source" : "subscription", id: state.id };
    } catch {
      return null;
    }
  }
  return projectedResource(view);
}
