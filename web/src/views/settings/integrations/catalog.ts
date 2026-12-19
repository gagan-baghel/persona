// Pure aggregation, deduplication, capability classification, and deep-link target resolution
// for the lazy-loaded unified Integrations & Extensions view (integrations_v2, #14874 / Refs #14802).
import { formatList, t } from "../../../i18n";
import { mailSummary, type MailAccount } from "../../../lib/agent-settings";
import { channelStateText, channelSubtitle, channelTone, type Channel } from "../../../lib/channels";
import { connectorSummary, connectorTone, storesData, type HubConnector } from "../../../lib/connectors";
import { listAuthNote } from "../../../lib/extension-auth";
import { channelOf, extensionState, extensionTone, type HubExtension } from "../../../lib/extensions";
import { botSummary, botTone, type FeishuBotStatus } from "../../../lib/feishu-bot";
import type {
  DecodedCapabilityOrigin, DecodedCapabilityRef, DecodedCapabilityRelationshipIssue, DecodedCapabilityState,
  DecodedCapabilityTier,
} from "../../../lib/capabilities-catalog";
import type {
  CapabilityContribution, CapabilityModuleLifecycle, IntegrationCategoryID, IntegrationCategoryMeta,
} from "../../../lib/capabilities-catalog-wire";
import type {
  IntegrationFilterCapability as IntegrationCapability,
  IntegrationSubscriptionAlertState as SubscriptionAlertState,
} from "../../../lib/integrations-projection-wire";
import { defaultManager, sameManager } from "../../../lib/manager-choice";
import {
  isPushSubscription,
  isSubscriptionAlertState,
  subscriptionSourceState,
  type HubSubscription,
} from "../../../lib/subscriptions";
import { integrationManager, type IntegrationFilter, type IntegrationsRoute, type IntegrationView } from "../../../lib/settings-href";
import type { IntegrationTarget } from "./model";

export type IntegrationListFilter = IntegrationFilter | "attention";
export type IntegrationSourceFilter = "all" | "installed" | "builtin" | "attention";
export type IntegrationListLayout = "flat" | "grouped";
export type IntegrationAttentionGroup = "attention" | "in_use" | "off_and_builtin";
export type IntegrationTone = "green" | "orange" | "red" | "idle";

export interface IntegrationAttentionGroups {
  attention: IntegrationItem[];
  inUse: IntegrationItem[];
  offAndBuiltin: IntegrationItem[];
}

export interface IntegrationFlatList {
  attention: IntegrationItem[];
  items: IntegrationItem[];
}

export interface IntegrationCapabilityGroup {
  capability: IntegrationCapability;
  items: IntegrationItem[];
}

export interface IntegrationCapabilityGroups {
  attention: IntegrationItem[];
  groups: IntegrationCapabilityGroup[];
}

/** What an item's badge and subtitle say about its subscriptions' alerts, worked out here from the hub's subscriptions.
 * Not the wire's `IntegrationSubscriptionAlert` (`schema/wire/integrations-projection.schema.json`). */
export interface SubscriptionAlertSummary {
  count: number;
  tone: "red" | "orange";
  state: SubscriptionAlertState;
  badgeText: string;
  detailText: string;
}

export interface LarkGatewaySummary {
  configured: boolean;
  connected: boolean;
  name?: string;
  error?: string;
}

export interface IntegrationCategoryGroup {
  id: string;
  label: string;
  icon?: string;
  items: IntegrationItem[];
}

export interface IntegrationCategoryGroups {
  attention: IntegrationItem[];
  groups: IntegrationCategoryGroup[];
}

export interface IntegrationItem {
  key: string;
  ref?: DecodedCapabilityRef;
  origin?: DecodedCapabilityOrigin;
  kind: "builtin" | "extension" | "source";
  /** True when an `extension` item ships built into Persona (`extension.source === "builtin"`). */
  builtinExtension?: boolean;
  id: string;
  name: string;
  /** Original server-supplied name before localized built-in copy overrides (preserved for search). */
  rawName?: string;
  description?: string;
  manager?: string;
  capabilities: IntegrationCapability[];
  /** Server-driven open category slugs in primary-first order (capabilities catalog v1). */
  categoryIds?: IntegrationCategoryID[];
  /** Server display tier: `featured` (shown inline) or `advanced` (folded in default All view). */
  tier?: DecodedCapabilityTier;
  /** Read-only server module lifecycle for built-in modules and host-attached modules. */
  moduleLifecycle?: CapabilityModuleLifecycle;
  /** Read-only declared contribution summaries from capabilities catalog v1. */
  contributions?: CapabilityContribution[];
  tone: IntegrationTone;
  statusText: string;
  subtitle?: string;
  alertTone?: "red" | "orange";
  subscriptionAlert?: SubscriptionAlertSummary;
  availabilityState?: DecodedCapabilityState;
  relationshipIssue?: DecodedCapabilityRelationshipIssue;
  channel?: Channel;
  connector?: HubConnector;
  extension?: HubExtension;
  subscription?: HubSubscription;
  /** Encoded declarative UI state passed to SourcesUI for standalone push sources. */
  sourceState?: string;
  view: IntegrationView;
  /** Target passed to `<IntegrationDetail />` (absent for standalone push sources opened in SourcesUI). */
  target?: IntegrationTarget;
}

export interface IntegrationCatalogInput {
  extensions: readonly HubExtension[];
  channels: readonly Channel[];
  connectors: readonly HubConnector[];
  subscriptions?: readonly HubSubscription[];
  hasMail: boolean;
  hasLark: boolean;
  hasFeishuBot: boolean;
  mailAccounts?: readonly MailAccount[] | null;
  larkStatus?: LarkGatewaySummary | null;
  feishuBotStatus?: FeishuBotStatus | null;
  ownerManager?: string;
}

const NARROW_LIST: Intl.ListFormatOptions = { type: "conjunction", style: "narrow" };
const RESERVED_BUILTIN_CONNECTORS = new Set(["mail", "lark", "larkcli", "imessage", "github"]);
const CHANNEL_POINTS = new Set(["channel", "channels", "voice"]);
const DATA_POINTS = new Set(["connectors", "connector", "messaging", "inbox", "knowledge", "sources", "sync"]);

function nonDefaultManager(manager?: string): string | undefined {
  return manager && manager !== defaultManager() ? manager : undefined;
}

function classifyExtensionCapabilities(
  ext: HubExtension,
  matchedChannel?: Channel,
  matchedConnectors: readonly HubConnector[] = [],
): IntegrationCapability[] {
  const caps = new Set<IntegrationCapability>();
  const points = Object.keys(ext.contributes ?? {}).filter((k) => (ext.contributes?.[k]?.length ?? 0) > 0);

  if (matchedChannel || points.some((p) => CHANNEL_POINTS.has(p))) {
    caps.add("channels");
  }
  if (
    matchedConnectors.some((c) => storesData(c)) ||
    points.some((p) => DATA_POINTS.has(p))
  ) {
    caps.add("data");
  }
  if (matchedConnectors.some((c) => !storesData(c))) {
    caps.add("channels");
  }
  if (points.some((p) => !CHANNEL_POINTS.has(p) && !DATA_POINTS.has(p))) {
    caps.add("tools");
  }
  if (caps.size === 0) {
    caps.add("tools");
  }
  return (["channels", "data", "tools"] as const).filter((c) => caps.has(c));
}

function worstTone(...tones: IntegrationTone[]): IntegrationTone {
  if (tones.includes("red")) return "red";
  if (tones.includes("orange")) return "orange";
  if (tones.includes("green")) return "green";
  return "idle";
}

const ALERT_RANK: Record<SubscriptionAlertState, number> = {
  failing: 3,
  needs_recipe: 2,
  rate_limited: 1,
  not_connected: 0,
};

function subscriptionAlertLabel(state: SubscriptionAlertState): string {
  switch (state) {
    case "failing":
      return t("settings-integrations.sub_alert_failing");
    case "needs_recipe":
      return t("settings-integrations.sub_alert_needs_recipe");
    case "rate_limited":
      return t("settings-integrations.sub_alert_rate_limited");
    case "not_connected":
      return t("settings-integrations.sub_alert_not_connected");
  }
}

function buildSubscriptionAlert(subs: readonly HubSubscription[]): SubscriptionAlertSummary | undefined {
  const alerts = subs.filter((s): s is HubSubscription & { state: SubscriptionAlertState } => isSubscriptionAlertState(s.state));
  if (!alerts.length) return undefined;
  const sorted = [...alerts].sort((a, b) => ALERT_RANK[b.state] - ALERT_RANK[a.state]);
  const worst = sorted[0]!;
  const state = worst.state;
  const tone: "red" | "orange" = state === "failing" ? "red" : "orange";
  const badgeText = alerts.length > 1
    ? t("settings-integrations.sub_alert_count", { count: alerts.length })
    : subscriptionAlertLabel(state);
  const errMsg = worst.error?.message?.trim() ?? "";
  const detailText = errMsg
    ? (worst.label ? `${worst.label}: ${errMsg}` : errMsg)
    : (worst.label ? `${worst.label} · ${subscriptionAlertLabel(state)}` : subscriptionAlertLabel(state));
  return { count: alerts.length, tone, state, badgeText, detailText };
}

function attachSubscriptions(item: IntegrationItem, ownedSubs: readonly HubSubscription[]): IntegrationItem {
  if (!ownedSubs.length) return item;
  const capabilities = item.capabilities.includes("data")
    ? item.capabilities
    : (["channels", "data", "tools"] as const).filter((c) => c === "data" || item.capabilities.includes(c));
  const alert = buildSubscriptionAlert(ownedSubs);
  if (!alert) {
    return capabilities === item.capabilities ? item : { ...item, capabilities };
  }
  const tone = worstTone(item.tone, alert.tone);
  const alertTone: "red" | "orange" = item.alertTone === "red" || alert.tone === "red" ? "red" : "orange";
  const subtitle = item.alertTone === "red" && item.subtitle ? item.subtitle : alert.detailText;
  return {
    ...item,
    capabilities,
    tone,
    alertTone,
    subtitle,
    subscriptionAlert: alert,
  };
}

/**
 * Aggregates built-in services, hub connectors, channels, installed extensions, and standalone push
 * sources into a single deduplicated list. A multi-capability extension (for example `larkx`
 * contributing connector + channel + tools) appears once with combined capability tags, merged
 * target metadata, and any pull warning/error hints from its owned subscriptions.
 */
export function buildIntegrationCatalog(input: IntegrationCatalogInput): IntegrationItem[] {
  const owner = nonDefaultManager(input.ownerManager);
  const installedChannels = input.channels.filter((c) => c.source !== "market");
  const allSubscriptions = input.subscriptions ?? [];
  const claimedChannels = new Set<string>();
  const claimedConnectors = new Set<string>();
  const claimedSubscriptions = new Set<string>();

  const claimSubscriptions = (predicate: (s: HubSubscription) => boolean): HubSubscription[] => {
    const matched: HubSubscription[] = [];
    for (const s of allSubscriptions) {
      if (claimedSubscriptions.has(s.id) || !predicate(s)) continue;
      claimedSubscriptions.add(s.id);
      matched.push(s);
    }
    return matched;
  };

  // 1. Installed extensions first so their contributed channels, connectors, and subscriptions merge into one object.
  const extensionItems: IntegrationItem[] = input.extensions.map((ext) => {
    const extManager = nonDefaultManager(ext.manager ?? owner);
    const contribConnectors = (ext.contributes?.connectors ?? []).filter((id) => id.trim() !== "");
    const contribChannels = (ext.contributes?.channel ?? []).filter((id) => id.trim() !== "");

    const matchedConnectors: HubConnector[] = [];
    for (const c of input.connectors) {
      if (claimedConnectors.has(c.id)) continue;
      if (contribConnectors.includes(c.id) || (!RESERVED_BUILTIN_CONNECTORS.has(c.id) && c.id === ext.id)) {
        matchedConnectors.push(c);
        claimedConnectors.add(c.id);
      }
    }

    const matchedChannels: Channel[] = [];
    for (const ch of installedChannels) {
      if (claimedChannels.has(ch.id)) continue;
      if (
        contribChannels.includes(ch.id) ||
        (ch.source === "plugin" && (ch.plugin === ext.id || ch.id === ext.id))
      ) {
        matchedChannels.push(ch);
        claimedChannels.add(ch.id);
      }
    }

    const matchedConnectorIds = new Set(matchedConnectors.map((c) => c.id));
    const ownedSubscriptions = claimSubscriptions(
      (s) =>
        !isPushSubscription(s) &&
        (s.extension === ext.id ||
          contribConnectors.includes(s.connector) ||
          matchedConnectorIds.has(s.connector) ||
          (!RESERVED_BUILTIN_CONNECTORS.has(s.connector) && s.connector === ext.id)),
    );

    const primaryChannel = matchedChannels[0];
    const primaryConnector = matchedConnectors[0];
    const channelId = primaryChannel?.id ?? channelOf(ext) ?? undefined;
    const channelIds = [...new Set([...contribChannels, ...matchedChannels.map((ch) => ch.id)])];
    const connectorId = primaryConnector?.id ?? contribConnectors[0] ?? undefined;

    const capabilities = classifyExtensionCapabilities(ext, primaryChannel, matchedConnectors);
    const rawExtTone = extensionTone(ext);
    const extTone: IntegrationTone = ext.status === "needs_setup" ? "idle" : rawExtTone;
    const tone = worstTone(
      extTone,
      ...(primaryChannel ? [channelTone(primaryChannel)] : []),
      ...(primaryConnector ? [connectorTone(primaryConnector)] : []),
    );

    const needs = ext.needs_setup?.length
      ? t("settings-extensions.needs_setup", { items: formatList(ext.needs_setup, NARROW_LIST) })
      : "";
    const sandboxDenied = ext.sandbox?.egress?.denied ?? 0;
    const sandboxBlockedCount = sandboxDenied > 0 ? sandboxDenied : (ext.sandbox?.egress?.recent_denied?.length ?? 0);
    const sandboxNote = sandboxBlockedCount > 0
      ? t("settings-integrations.sandbox_blocked", { count: sandboxBlockedCount })
      : "";
    const statusText = `${extensionState(ext)}${listAuthNote(ext.auth)}${ext.upgrade?.state === "needs_permission" ? t("settings-extensions.upgrade_pending") : ""}`;
    const errorNote = ext.error || (primaryChannel?.state === "error" ? primaryChannel.error : undefined) || (primaryConnector?.status === "error" ? primaryConnector.error : undefined);
    const startingNote = primaryConnector?.status === "starting" ? primaryConnector.error : undefined;
    const subtitle = errorNote || sandboxNote || startingNote || needs || primaryChannel?.account?.name || primaryConnector?.account || ext.description;
    const authNeedsAttention = ext.auth?.state === "expired" ||
      (ext.status !== "disabled" && ext.status !== "needs_setup" && ext.enabled !== false && ext.auth?.state === "signed_out");
    const alertTone: "red" | "orange" | undefined = errorNote || tone === "red"
      ? "red"
      : (sandboxBlockedCount > 0 || ext.upgrade?.state === "needs_permission" || authNeedsAttention || tone === "orange")
        ? "orange"
        : undefined;

    const builtinExtension = ext.source === "builtin";
    return attachSubscriptions(
      {
        key: `ext:${extManager ?? ""}:${ext.id}`,
        kind: "extension",
        ...(builtinExtension ? { builtinExtension: true } : {}),
        id: ext.id,
        name: ext.name,
        description: ext.description,
        manager: extManager,
        capabilities,
        tone,
        statusText,
        subtitle,
        alertTone,
        channel: primaryChannel,
        connector: primaryConnector,
        extension: ext,
        view: { kind: "extension", id: ext.id },
        target: {
          kind: "extension",
          id: ext.id,
          name: ext.name,
          ...(channelId ? { channelId } : {}),
          ...(channelIds.length > 0 && { channelIds }),
          ...(connectorId ? { connectorId } : {}),
          ...(extManager ? { manager: extManager } : {}),
        },
      },
      ownedSubscriptions,
    );
  });

  // 2. Built-in services (deduplicated against built-in channels, connectors, and their subscriptions).
  const builtinItems: IntegrationItem[] = [];

  const mailConnector = input.connectors.find((c) => c.id === "mail");
  claimedConnectors.add("mail");
  if (input.hasMail) {
    const mailSubs = claimSubscriptions((s) => !isPushSubscription(s) && s.connector === "mail");
    const accounts = input.mailAccounts;
    const hasError = accounts?.some((a) => a.status === "error") || mailConnector?.status === "error";
    const connected = (accounts && accounts.length > 0 && !hasError) || mailConnector?.status === "ok";
    const tone: IntegrationTone = accounts === null ? "idle" : hasError ? "red" : connected ? "green" : "idle";
    const statusText = accounts === null ? t("settings-connectors.status_unknown") : accounts
      ? (accounts.length > 0 ? mailSummary([...accounts]) : t("settings-integrations.status_not_configured"))
      : (mailConnector ? connectorSummary(mailConnector) : t("settings-integrations.status_not_configured"));
    builtinItems.push(
      attachSubscriptions(
        {
          key: `builtin:${owner ?? ""}:mail`,
          kind: "builtin",
          id: "mail",
          name: t("settings-connectors.mail"),
          description: t("settings-integrations.mail_description"),
          manager: owner,
          capabilities: ["data"],
          tone,
          statusText,
          subtitle: t("settings-integrations.mail_description"),
          alertTone: tone === "red" ? "red" : undefined,
          connector: mailConnector,
          view: { kind: "builtin", id: "mail" },
          target: {
            kind: "builtin",
            id: "mail",
            name: t("settings-connectors.mail"),
            description: t("settings-integrations.mail_description"),
            ...(owner ? { manager: owner } : {}),
          },
        },
        mailSubs,
      ),
    );
  }

  const feishuChannel = installedChannels.find((c) => c.id === "feishu" && !claimedChannels.has("feishu"));
  const larkcliConnector = input.connectors.find((c) => c.id === "larkcli" && !claimedConnectors.has("larkcli"));
  if (input.hasFeishuBot || feishuChannel || larkcliConnector) {
    claimedChannels.add("feishu");
    claimedConnectors.add("larkcli");
    const larkcliSubs = claimSubscriptions((s) => !isPushSubscription(s) && s.connector === "larkcli");
    const bot = input.feishuBotStatus ?? null;
    const tone: IntegrationTone = bot
      ? worstTone(botTone(bot) ?? "idle", ...(feishuChannel ? [channelTone(feishuChannel)] : []), ...(larkcliConnector ? [connectorTone(larkcliConnector)] : []))
      : feishuChannel
        ? worstTone(channelTone(feishuChannel), ...(larkcliConnector ? [connectorTone(larkcliConnector)] : []))
        : larkcliConnector
          ? connectorTone(larkcliConnector)
          : "idle";
    const statusText = bot
      ? botSummary(bot)
      : feishuChannel
        ? channelStateText(feishuChannel)
        : larkcliConnector
          ? connectorSummary(larkcliConnector)
          : t("settings-connectors.status_unknown");
    const name = bot?.bot_name || feishuChannel?.name || t("settings-feishubot.title");
    const description = t("settings-integrations.feishu_bot_description");
    const subtitle = (feishuChannel?.state === "error" && feishuChannel.error)
      || (larkcliConnector?.status === "error" && larkcliConnector.error)
      || feishuChannel?.account?.name
      || description;
    const caps: IntegrationCapability[] = larkcliConnector ? ["channels", "data"] : ["channels"];
    builtinItems.push(
      attachSubscriptions(
        {
          key: `builtin:${owner ?? ""}:feishu-bot`,
          kind: "builtin",
          id: "feishu-bot",
          name,
          description,
          manager: owner,
          capabilities: caps,
          tone,
          statusText,
          subtitle,
          alertTone: tone === "red" ? "red" : tone === "orange" ? "orange" : undefined,
          channel: feishuChannel,
          connector: larkcliConnector,
          view: { kind: "builtin", id: "feishu-bot" },
          target: {
            kind: "builtin",
            id: "feishu-bot",
            name,
            description,
            channelId: feishuChannel?.id ?? "feishu",
            ...(larkcliConnector ? { connectorId: larkcliConnector.id } : {}),
            ...(owner ? { manager: owner } : {}),
          },
        },
        larkcliSubs,
      ),
    );
  }

  const larkConnector = input.connectors.find((c) => c.id === "lark" && !claimedConnectors.has("lark"));
  if (input.hasLark) {
    claimedConnectors.add("lark");
    const larkSubs = claimSubscriptions((s) => !isPushSubscription(s) && s.connector === "lark");
    const ls = input.larkStatus;
    const tone: IntegrationTone = ls === null ? "idle" : ls
      ? (ls.error ? "red" : ls.connected ? "green" : "idle")
      : (larkConnector ? connectorTone(larkConnector) : "idle");
    const statusText = ls === null ? t("settings-connectors.status_unknown") : ls
      ? (ls.error ? t("settings-integrations.status_error") : ls.connected ? t("settings-integrations.status_connected") : t("settings-integrations.status_not_configured"))
      : (larkConnector ? connectorSummary(larkConnector) : t("settings-integrations.status_not_configured"));
    builtinItems.push(
      attachSubscriptions(
        {
          key: `builtin:${owner ?? ""}:lark`,
          kind: "builtin",
          id: "lark",
          name: t("settings-connectors.lark"),
          description: t("settings-integrations.lark_gateway_description"),
          manager: owner,
          capabilities: ["data"],
          tone,
          statusText,
          subtitle: ls?.error || ls?.name || t("settings-integrations.lark_gateway_description"),
          alertTone: ls?.error ? "red" : undefined,
          connector: larkConnector,
          view: { kind: "builtin", id: "lark" },
          target: {
            kind: "builtin",
            id: "lark",
            name: t("settings-connectors.lark"),
            description: t("settings-integrations.lark_gateway_description"),
            ...(owner ? { manager: owner } : {}),
          },
        },
        larkSubs,
      ),
    );
  }

  // Remaining unclaimed connectors (for example GitHub, Messages / iMessage, or legacy connectors).
  for (const c of input.connectors) {
    if (claimedConnectors.has(c.id)) continue;
    claimedConnectors.add(c.id);
    const matchedChannel = installedChannels.find((ch) => !claimedChannels.has(ch.id) && ch.id === c.id);
    if (matchedChannel) claimedChannels.add(matchedChannel.id);
    const connectorSubs = claimSubscriptions((s) => !isPushSubscription(s) && s.connector === c.id);

    const cManager = nonDefaultManager(c.manager ?? owner);
    const caps: IntegrationCapability[] = [];
    if (matchedChannel || !storesData(c)) caps.push("channels");
    if (storesData(c)) caps.push("data");
    if (!caps.length) caps.push("data");

    const tone = worstTone(connectorTone(c), ...(matchedChannel ? [channelTone(matchedChannel)] : []));
    builtinItems.push(
      attachSubscriptions(
        {
          key: `builtin:${cManager ?? ""}:${c.id}`,
          kind: "builtin",
          id: c.id,
          name: c.name,
          manager: cManager,
          capabilities: caps,
          tone,
          statusText: connectorSummary(c),
          subtitle: c.error || (matchedChannel ? channelSubtitle(matchedChannel) : c.account),
          alertTone: tone === "red" ? "red" : tone === "orange" ? "orange" : undefined,
          channel: matchedChannel,
          connector: c,
          view: { kind: "builtin", id: c.id },
          target: {
            kind: "builtin",
            id: c.id,
            name: c.name,
            connectorId: c.id,
            ...(matchedChannel ? { channelId: matchedChannel.id } : {}),
            ...(cManager ? { manager: cManager } : {}),
          },
        },
        connectorSubs,
      ),
    );
  }

  // Remaining unclaimed installed channels (Persona apps, voice, /agent mention, or plugin channels without extension_manager).
  for (const ch of installedChannels) {
    if (claimedChannels.has(ch.id)) continue;
    claimedChannels.add(ch.id);
    const isApp = ch.kind === "app";
    const tone: IntegrationTone = isApp ? (ch.state === "error" ? "red" : "green") : channelTone(ch);
    builtinItems.push({
      key: `channel:${owner ?? ""}:${ch.id}`,
      kind: "builtin",
      id: ch.id,
      name: ch.name,
      description: ch.description,
      manager: owner,
      capabilities: ["channels"],
      tone,
      statusText: isApp && ch.state !== "error" ? t("settings-integrations.status_default_available") : channelStateText(ch),
      subtitle: channelSubtitle(ch) || (isApp ? t("settings-integrations.persona_auto_subtitle") : ""),
      alertTone: ch.state === "error" ? "red" : undefined,
      channel: ch,
      view: { kind: "channel", id: ch.id },
      target: {
        kind: "builtin",
        id: ch.id,
        name: ch.name,
        description: ch.description,
        channelId: ch.id,
        connectorId: null,
        ...(owner ? { manager: owner } : {}),
      },
    });
  }

  // 3. Standalone push sources (e.g. iOS Shortcuts push sources) not owned by any built-in connector or extension.
  const pushSourceItems: IntegrationItem[] = [];
  for (const s of allSubscriptions) {
    if (claimedSubscriptions.has(s.id) || !isPushSubscription(s)) continue;
    claimedSubscriptions.add(s.id);
    const sourceState = subscriptionSourceState(s.id);
    const alert = buildSubscriptionAlert([s]);
    const active = s.state === "ok" && (s.to_inbox || s.to_kb);
    const tone: IntegrationTone = alert ? alert.tone : active ? "green" : "idle";
    const statusText = alert
      ? alert.badgeText
      : active
        ? t("settings-integrations.status_receiving")
        : t("settings-integrations.status_off");
    const name = s.label || s.source_name || t("settings-integrations.push_source_default_name");
    const description = t("settings-integrations.push_source_description");
    const subtitle = alert
      ? alert.detailText
      : s.source_name
        ? t("settings-integrations.push_source_device_hint", { device: s.source_name })
        : description;
    pushSourceItems.push({
      key: `source:${owner ?? ""}:${s.id}`,
      kind: "source",
      id: s.id,
      name,
      description,
      manager: owner,
      capabilities: ["data"],
      tone,
      statusText,
      subtitle,
      alertTone: alert?.tone,
      subscriptionAlert: alert,
      subscription: s,
      sourceState,
      view: { kind: "source", state: sourceState },
    });
  }

  const builtinExtensionItems = extensionItems.filter((it) => it.builtinExtension);
  const installedExtensionItems = extensionItems.filter((it) => !it.builtinExtension);

  return [...builtinItems, ...builtinExtensionItems, ...pushSourceItems, ...installedExtensionItems];
}

function hasSandboxAlert(item: IntegrationItem): boolean {
  const egress = item.extension?.sandbox?.egress;
  return Boolean(egress && ((egress.denied ?? 0) > 0 || (egress.recent_denied?.length ?? 0) > 0));
}

/** True for always-available read-only system capabilities (such as Persona Apps) that sit with off/built-in rows. */
export function isSystemReadOnlyBuiltin(item: IntegrationItem): boolean {
  if (item.channel?.kind === "app") return true;
  if (item.ref?.kind === "channel" && item.ref.id === "apps") return true;
  if (item.availabilityState === "read_only") return true;
  return false;
}

/** Highest operational alert severity across the item's own state, sandbox denials, auth expiry, and subscription alerts.
 * Unconfigured optional integrations (`needs_setup`) are neutral and never classified as needing attention. */
export function effectiveAlertTone(item: IntegrationItem): "red" | "orange" | undefined {
  if (item.alertTone === "red" || item.tone === "red" || item.subscriptionAlert?.tone === "red") return "red";
  if (
    item.alertTone === "orange" ||
    item.tone === "orange" ||
    item.subscriptionAlert?.tone === "orange" ||
    item.relationshipIssue !== undefined ||
    hasSandboxAlert(item) ||
    item.extension?.upgrade?.state === "needs_permission" ||
    item.extension?.auth?.state === "expired" ||
    (item.extension?.status !== "disabled" &&
      item.extension?.status !== "needs_setup" &&
      item.extension?.enabled !== false &&
      item.extension?.auth?.state === "signed_out")
  ) {
    return "orange";
  }
  return undefined;
}

/** True for optional integrations that are not yet set up or turned off (and have no active alert). */
export function isIntegrationUnconfigured(item: IntegrationItem): boolean {
  if (effectiveAlertTone(item) !== undefined) return false;
  if (isSystemReadOnlyBuiltin(item)) return false;
  if (item.availabilityState === "needs_setup" || item.availabilityState === "disabled") return true;
  if (item.extension?.enabled === false || item.extension?.status === "disabled" || item.extension?.status === "needs_setup") return true;
  if (item.extension?.status === "starting") return false;
  return item.tone === "idle";
}

/** Classifies an integration into operational attention groups: Needs attention -> In use -> Off & built-in. */
export function classifyIntegrationAttention(item: IntegrationItem): IntegrationAttentionGroup {
  if (effectiveAlertTone(item) !== undefined) return "attention";
  if (isSystemReadOnlyBuiltin(item)) return "off_and_builtin";
  if (isIntegrationUnconfigured(item)) return "off_and_builtin";
  if (item.tone === "green") return "in_use";
  return "off_and_builtin";
}

const CAPABILITY_ORDER: readonly IntegrationCapability[] = ["channels", "data", "tools"];

function capabilityPriority(item: IntegrationItem): number {
  if (item.capabilities.includes("channels")) return 0;
  if (item.capabilities.includes("data")) return 1;
  return 2;
}

function primaryCapability(item: IntegrationItem): IntegrationCapability {
  if (item.capabilities.includes("channels")) return "channels";
  if (item.capabilities.includes("data")) return "data";
  return "tools";
}

function originPriority(item: IntegrationItem): number {
  if (item.kind === "builtin" || item.origin === "builtin_service") return 0;
  if (item.builtinExtension || item.origin === "builtin_extension") return 1;
  if (item.kind === "extension") return 2;
  return 3;
}

/** Readiness tier for non-alert rows: configured/active -> system default-available -> unconfigured/off. */
function readinessPriority(item: IntegrationItem): number {
  if (isIntegrationUnconfigured(item)) return 2;
  if (isSystemReadOnlyBuiltin(item)) return 1;
  return 0;
}

function compareAttentionEntries(
  a: { item: IntegrationItem; index: number },
  b: { item: IntegrationItem; index: number },
): number {
  const aRed = effectiveAlertTone(a.item) === "red" ? 0 : 1;
  const bRed = effectiveAlertTone(b.item) === "red" ? 0 : 1;
  if (aRed !== bRed) return aRed - bRed;

  const aSubRank = a.item.subscriptionAlert ? ALERT_RANK[a.item.subscriptionAlert.state] : -1;
  const bSubRank = b.item.subscriptionAlert ? ALERT_RANK[b.item.subscriptionAlert.state] : -1;
  if (aSubRank !== bSubRank) return bSubRank - aSubRank;

  const aSubCount = a.item.subscriptionAlert?.count ?? 0;
  const bSubCount = b.item.subscriptionAlert?.count ?? 0;
  if (aSubCount !== bSubCount) return bSubCount - aSubCount;

  const capDiff = capabilityPriority(a.item) - capabilityPriority(b.item);
  if (capDiff !== 0) return capDiff;

  return a.index - b.index;
}

function compareNormalEntries(
  a: { item: IntegrationItem; index: number },
  b: { item: IntegrationItem; index: number },
  sortByCapability: boolean,
): number {
  const readyDiff = readinessPriority(a.item) - readinessPriority(b.item);
  if (readyDiff !== 0) return readyDiff;

  if (sortByCapability) {
    const capDiff = capabilityPriority(a.item) - capabilityPriority(b.item);
    if (capDiff !== 0) return capDiff;
  }

  const originDiff = originPriority(a.item) - originPriority(b.item);
  if (originDiff !== 0) return originDiff;

  return a.index - b.index;
}

/** Computes capability counts for a visible list of integrations. */
export function countIntegrationItems(items: readonly IntegrationItem[]): Record<IntegrationFilter, number> {
  return {
    all: items.length,
    channels: items.filter((it) => it.capabilities.includes("channels")).length,
    data: items.filter((it) => it.capabilities.includes("data")).length,
    tools: items.filter((it) => it.capabilities.includes("tools")).length,
  };
}

/** Orders items for the default Flat layout: active faults pinned above a single flat list (configured first, unconfigured after). */
export function orderFlatIntegrationItems(items: readonly IntegrationItem[]): IntegrationFlatList {
  const indexed = items.map((item, index) => ({ item, index, isAlert: effectiveAlertTone(item) !== undefined }));
  const attention = indexed
    .filter((entry) => entry.isAlert)
    .sort(compareAttentionEntries)
    .map((entry) => entry.item);
  const normal = indexed
    .filter((entry) => !entry.isAlert)
    .sort((a, b) => compareNormalEntries(a, b, true))
    .map((entry) => entry.item);
  return { attention, items: normal };
}

/** Groups items by capability (Chat channels / Data sources / Tools & appearance) with active faults pinned on top. */
export function groupIntegrationItemsByCapability(
  items: readonly IntegrationItem[],
  activeFilter: IntegrationListFilter = "all",
): IntegrationCapabilityGroups {
  const indexed = items.map((item, index) => ({ item, index, isAlert: effectiveAlertTone(item) !== undefined }));
  const attention = indexed
    .filter((entry) => entry.isAlert)
    .sort(compareAttentionEntries)
    .map((entry) => entry.item);
  const normal = indexed.filter((entry) => !entry.isAlert);

  const buckets = new Map<IntegrationCapability, { item: IntegrationItem; index: number }[]>();
  for (const cap of CAPABILITY_ORDER) buckets.set(cap, []);
  for (const entry of normal) {
    const cap: IntegrationCapability =
      activeFilter === "channels" || activeFilter === "data" || activeFilter === "tools"
        ? activeFilter
        : primaryCapability(entry.item);
    buckets.get(cap)!.push(entry);
  }

  const groups: IntegrationCapabilityGroup[] = [];
  for (const capability of CAPABILITY_ORDER) {
    const entries = buckets.get(capability)!;
    if (entries.length === 0) continue;
    entries.sort((a, b) => compareNormalEntries(a, b, false));
    groups.push({ capability, items: entries.map((entry) => entry.item) });
  }
  return { attention, groups };
}

/** Groups and prioritizes items by operational attention (Needs attention -> In use -> Off & built-in). */
export function groupIntegrationItems(items: readonly IntegrationItem[]): IntegrationAttentionGroups {
  const indexed = items.map((item, index) => ({ item, index, group: classifyIntegrationAttention(item) }));

  const attention = indexed
    .filter((entry) => entry.group === "attention")
    .sort(compareAttentionEntries)
    .map((entry) => entry.item);

  const inUse = indexed
    .filter((entry) => entry.group === "in_use")
    .sort((a, b) => {
      const capDiff = capabilityPriority(a.item) - capabilityPriority(b.item);
      if (capDiff !== 0) return capDiff;

      const originDiff = originPriority(a.item) - originPriority(b.item);
      if (originDiff !== 0) return originDiff;

      return a.index - b.index;
    })
    .map((entry) => entry.item);

  const offAndBuiltin = indexed
    .filter((entry) => entry.group === "off_and_builtin")
    .sort((a, b) => {
      const aSystem = isSystemReadOnlyBuiltin(a.item) ? 1 : 0;
      const bSystem = isSystemReadOnlyBuiltin(b.item) ? 1 : 0;
      if (aSystem !== bSystem) return aSystem - bSystem;

      const capDiff = capabilityPriority(a.item) - capabilityPriority(b.item);
      if (capDiff !== 0) return capDiff;

      return a.index - b.index;
    })
    .map((entry) => entry.item);

  return { attention, inUse, offAndBuiltin };
}

/** Filters items by the active capability or attention filter chip. */
export function filterIntegrationItems(items: readonly IntegrationItem[], filter: IntegrationListFilter): IntegrationItem[] {
  if (filter === "all") return [...items];
  if (filter === "attention") return items.filter((it) => classifyIntegrationAttention(it) === "attention");
  return items.filter((it) => it.capabilities.includes(filter));
}

/** True for marketplace or user-configured extensions (not built-in modules/services/extensions). */
export function isInstalledExtensionItem(item: IntegrationItem): boolean {
  if (item.origin === "installed_extension" || item.origin === "configured_extension") return true;
  if (item.origin) return false;
  return item.kind === "extension" && !item.builtinExtension;
}

/** True for built-in modules, services, built-in extensions, and compiled built-in connectors. */
export function isBuiltinCapabilityItem(item: IntegrationItem): boolean {
  if (
    item.origin === "builtin_module" ||
    item.origin === "builtin_service" ||
    item.origin === "builtin_extension"
  ) {
    return true;
  }
  if (item.origin === "standalone_connector" && item.moduleLifecycle?.compiled) return true;
  if (item.ref?.kind === "channel" && item.ref.id === "apps") return true;
  if (item.origin) return false;
  return item.kind === "builtin" || Boolean(item.builtinExtension);
}

/** Matches a capability catalog row against a free-text query across localized name, raw name, id, description, and category labels. */
export function matchesCapabilitySearch(
  item: IntegrationItem,
  rawQuery: string,
  categoryLabels: ReadonlyMap<string, string>,
): boolean {
  const query = rawQuery.trim().toLocaleLowerCase();
  if (!query) return true;
  const tokens = query.split(/\s+/).filter(Boolean);
  const haystack = [
    item.name,
    item.rawName ?? "",
    item.id,
    item.moduleLifecycle?.module_id ?? "",
    item.description ?? "",
    item.subtitle ?? "",
    ...(item.categoryIds ?? []).flatMap((catId) => [catId, categoryLabels.get(catId) ?? ""]),
  ].join(" ").toLocaleLowerCase();
  return tokens.every((token) => haystack.includes(token));
}

/** Counts source filter tabs (`all`, `installed`, `builtin`, `attention`) across visible capability items. */
export function countCapabilitySources(items: readonly IntegrationItem[]): Record<IntegrationSourceFilter, number> {
  let installed = 0;
  let builtin = 0;
  let attention = 0;
  for (const item of items) {
    if (isInstalledExtensionItem(item)) installed++;
    if (isBuiltinCapabilityItem(item)) builtin++;
    if (effectiveAlertTone(item) !== undefined) attention++;
  }
  return { all: items.length, installed, builtin, attention };
}

/** Filters capability items by source tab, optional server category slug, and optional search query. */
export function filterCapabilityItems(
  items: readonly IntegrationItem[],
  {
    source,
    category,
    query,
    categoryLabels,
  }: {
    source: IntegrationSourceFilter;
    category: IntegrationCategoryID | null;
    query: string;
    categoryLabels: ReadonlyMap<string, string>;
  },
): IntegrationItem[] {
  return items.filter((item) => {
    if (source === "installed" && !isInstalledExtensionItem(item)) return false;
    if (source === "builtin" && !isBuiltinCapabilityItem(item)) return false;
    if (source === "attention" && effectiveAlertTone(item) === undefined) return false;
    if (category && !(item.categoryIds ?? []).includes(category)) return false;
    if (query.trim() && !matchesCapabilitySearch(item, query, categoryLabels)) return false;
    return true;
  });
}

/** Splits non-alert items into inline primary items and bottom-folded advanced built-in capabilities when default anti-noise folding applies. */
export function partitionAdvancedCapabilities(
  items: readonly IntegrationItem[],
  collapseAdvanced: boolean,
): { primary: IntegrationItem[]; advanced: IntegrationItem[] } {
  if (!collapseAdvanced) return { primary: [...items], advanced: [] };
  const primary: IntegrationItem[] = [];
  const advanced: IntegrationItem[] = [];
  for (const item of items) {
    if (item.tier === "advanced") advanced.push(item);
    else primary.push(item);
  }
  return { primary, advanced };
}

/** Groups non-alert capability items by their primary server category in server order (for By category layout). */
export function groupCapabilityItemsByCategory(
  items: readonly IntegrationItem[],
  categories: readonly IntegrationCategoryMeta[],
  selectedCategory: IntegrationCategoryID | null,
): IntegrationCategoryGroups {
  const indexed = items.map((item, index) => ({ item, index, isAlert: effectiveAlertTone(item) !== undefined }));
  const attention = indexed
    .filter((entry) => entry.isAlert)
    .sort(compareAttentionEntries)
    .map((entry) => entry.item);
  const normal = indexed.filter((entry) => !entry.isAlert);

  const metaById = new Map<string, IntegrationCategoryMeta>(categories.map((cat) => [cat.id, cat]));
  const buckets = new Map<string, { item: IntegrationItem; index: number }[]>();
  const uncategorizedKey = "__other__";

  for (const entry of normal) {
    const bucketId = selectedCategory && (entry.item.categoryIds ?? []).includes(selectedCategory)
      ? selectedCategory
      : entry.item.categoryIds?.[0] ?? uncategorizedKey;
    const list = buckets.get(bucketId) ?? [];
    list.push(entry);
    buckets.set(bucketId, list);
  }

  const orderedIds = [
    ...categories.map((c) => c.id as string),
    ...[...buckets.keys()].filter((id) => id !== uncategorizedKey && !metaById.has(id)),
    uncategorizedKey,
  ];
  const seen = new Set<string>();
  const groups: IntegrationCategoryGroup[] = [];
  for (const id of orderedIds) {
    if (seen.has(id)) continue;
    seen.add(id);
    const entries = buckets.get(id);
    if (!entries?.length) continue;
    entries.sort((a, b) => compareNormalEntries(a, b, false));
    const meta = metaById.get(id);
    groups.push({
      id,
      label: meta?.label ?? (id === uncategorizedKey ? t("settings-integrations.group_other") : id),
      icon: meta?.icon,
      items: entries.map((entry) => entry.item),
    });
  }
  return { attention, groups };
}

/** Resolves an active IntegrationsRoute into an IntegrationTarget for `<IntegrationDetail />`. */
export function resolveIntegrationTarget(
  route: IntegrationsRoute,
  items: readonly IntegrationItem[],
  currentManager: string | null | undefined,
): IntegrationTarget | null {
  const { view } = route;
  const manager = integrationManager(route.scope);
  const targetManager = manager ?? currentManager ?? undefined;

  if (view.kind === "extension") {
    const matched = items.find((it) => it.kind === "extension" && it.id === view.id && sameManager(it.manager, targetManager));
    return matched?.target ?? {
      kind: "extension",
      id: view.id,
      ...(manager ? { manager } : {}),
    };
  }

  if (view.kind === "builtin") {
    const matched = items.find((it) => it.kind === "builtin" && it.id === view.id && sameManager(it.manager, targetManager));
    return matched?.target ?? {
      kind: "builtin",
      id: view.id,
      ...(manager ? { manager } : {}),
    };
  }

  if (view.kind === "channel") {
    const matched = items.find((it) => includesChannel(it, view.id) && sameManager(it.manager, targetManager));
    if (matched?.target) return { ...matched.target, channelId: view.id };
    return {
      kind: "builtin",
      id: view.id,
      channelId: view.id,
      connectorId: null,
      ...(manager ? { manager } : {}),
    };
  }

  if (view.kind === "connector") {
    // Keep larkcli openable directly as its own connector detail when navigated via connector:larkcli.
    if (view.id === "larkcli") {
      return {
        kind: "builtin",
        id: "larkcli",
        connectorId: "larkcli",
        ...(manager ? { manager } : {}),
      };
    }
    const matched = items.find(
      (it) =>
        (it.connector?.id === view.id || it.extension?.contributes?.connectors?.includes(view.id)) &&
        sameManager(it.manager, targetManager),
    );
    if (matched?.target) return matched.target;
    return {
      kind: "builtin",
      id: view.id,
      connectorId: view.id,
      ...(manager ? { manager } : {}),
    };
  }

  return null;
}

function matchesSourceState(item: IntegrationItem, rawState: string): boolean {
  if (item.kind !== "source") return false;
  if (item.sourceState === rawState) return true;
  try {
    const parsed = JSON.parse(rawState) as { p?: string; id?: string };
    return parsed.p === "source" && parsed.id === item.id;
  } catch {
    return false;
  }
}

function includesChannel(item: IntegrationItem, id: string): boolean {
  return item.channel?.id === id || item.target?.channelId === id ||
    (item.target?.kind === "extension" && !!item.target.channelIds?.includes(id));
}

/** Finds the standalone push source for this view, if the directory has it. */
export function resolveSourceItem(
  route: IntegrationsRoute,
  items: readonly IntegrationItem[],
  currentManager: string | null | undefined,
): IntegrationItem | null {
  const { view } = route;
  if (view.kind !== "source") return null;
  const manager = integrationManager(route.scope) ?? currentManager ?? undefined;
  return items.find((it) => matchesSourceState(it, view.state) && sameManager(it.manager, manager)) ?? null;
}

/** Whether this view names the row, including legacy channel and connector links. */
export function isIntegrationRowSelected(
  route: IntegrationsRoute,
  item: IntegrationItem,
  currentManager: string | null | undefined,
): boolean {
  const { view } = route;
  const manager = integrationManager(route.scope) ?? currentManager ?? undefined;
  if (!sameManager(manager, item.manager)) return false;
  switch (view.kind) {
    case "builtin_module":
      return item.ref?.kind === "builtin_module" && item.id === view.id;
    case "builtin":
    case "extension":
      return item.kind === view.kind && item.id === view.id;
    case "channel":
      return includesChannel(item, view.id);
    case "connector":
      return view.id !== "larkcli" &&
        (item.connector?.id === view.id || !!item.extension?.contributes?.connectors?.includes(view.id));
    case "source":
      return matchesSourceState(item, view.state);
    default:
      return false;
  }
}
