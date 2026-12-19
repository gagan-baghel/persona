import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { hubServes, moduleFeature } from "../../../../core/module-host";
import type { MailAccount } from "../../../../lib/agent-settings";
import { errorText } from "../../../../lib/api";
import type { Channel } from "../../../../lib/channels";
import { listConnectors, type HubConnector } from "../../../../lib/connectors";
import { hubHasExt } from "../../../../lib/extension-api";
import { onAuthChange, withAuth } from "../../../../lib/extension-auth";
import { listExtensionsInfo, type HubExtension } from "../../../../lib/extensions";
import { botStatus, type FeishuBotStatus } from "../../../../lib/feishu-bot";
import { INTEGRATION_CONFIGURATION_GROUPS } from "../../../../lib/integrations-projection-wire";
import { useMailboxEnabled } from "../../../../lib/mail";
import type { ScopedAssistantClient } from "../../../../lib/scoped-assistant-api";
import { useLarkOn, useStore } from "../../../../lib/store";
import { listSubscriptions, useInboxSourcesShown, useSubscriptionsShown, type HubSubscription } from "../../../../lib/subscriptions";
import { buildIntegrationCatalog, type LarkGatewaySummary } from "../catalog";
import type { IntegrationDetailModel } from "../detailModel";
import type { IntegrationTarget } from "../model";

const readLegacyConnectors: IntegrationDetailModel["readConnectors"] = async (client, fresh) =>
  (await client.read<{ connectors?: HubConnector[] }>("/connectors", { fresh })).connectors ?? [];

/** Legacy directory rows carry no edit grant. Confirm the device role separately when opening settings. */
export async function readLegacySettingsAccess(client: ScopedAssistantClient, fresh: boolean): Promise<boolean> {
  const { current, tokens } = await client.read<{ current?: string; tokens?: { id: string; role?: string }[] }>("/auth/tokens", { fresh });
  return Array.isArray(tokens) && (current === "" || tokens.some((token) => token.id === current && token.role === "full"));
}

export function legacyDetailModel(ref: IntegrationDetailModel["ref"], canEdit: boolean, refresh: () => void, loading: boolean): IntegrationDetailModel {
  return {
    ref, refresh, loading,
    // Detail panels combine this verified role with their domain records and read-only flags.
    canShow: () => true,
    canEdit: () => canEdit,
    relatedIds: (_, __, ids) => ids,
    externalSources: (ids) => canEdit ? ids : [],
    configurationGroups: canEdit ? INTEGRATION_CONFIGURATION_GROUPS : [],
    editableConfigurationGroups: canEdit ? INTEGRATION_CONFIGURATION_GROUPS : [],
    readConnectors: readLegacyConnectors,
  };
}

export function legacyDetailTarget(target: IntegrationTarget, manager: string) {
  const { id } = target;
  if (target.kind === "extension") return { target: { ...target, manager }, ref: { manager, kind: target.kind, id } };
  const service = id === "mail" || id === "lark" || id === "feishu-bot";
  const kind: IntegrationDetailModel["ref"]["kind"] = target.connectorId === null && target.channelId ? "channel"
    : service || target.connectorId === null ? "service" : "connector";
  const defaultConnector = id === "feishu-bot" ? "larkcli" : service ? null : id;
  return {
    target: {
      ...target, manager,
      channelId: target.channelId ?? (kind === "service" && id === "feishu-bot" ? "feishu" : undefined),
      connectorId: target.connectorId === undefined ? defaultConnector : target.connectorId,
    },
    ref: { manager, kind, id },
  };
}

export function legacyDetailModuleOff(target: IntegrationTarget, mail: boolean, lark: boolean): boolean {
  return target.kind === "builtin" && (target.id === "mail" && !mail ||
    !lark && (["feishu-bot", "feishu", "larkcli"].includes(target.id) ||
      target.channelId === "feishu" || target.connectorId === "larkcli"));
}

/** The old directory reads each available source through the already negotiated assistant binding. */
export function useLegacyCatalogAdapter(enabled: boolean, client: ScopedAssistantClient) {
  const hasExtensions = useStore((s) => hubHasExt(s.features, "manager"));
  const hasChannels = useStore((s) => s.features.includes("channels"));
  const hasConnectors = useStore((s) => s.features.includes("connectors"));
  const hasMail = useMailboxEnabled();
  const hasLark = useLarkOn();
  const larkModule = useStore((s) => hubServes(moduleFeature("lark"), s));
  const announcesLarkModule = useStore((s) => s.features.includes(moduleFeature("lark")));
  const hasSubscriptions = useSubscriptionsShown();
  const hasInboxSources = useInboxSourcesShown();
  const [extensions, setExtensions] = useState<HubExtension[]>([]);
  const [legacyMarkets, setMarkets] = useState(false);
  const [channels, setChannels] = useState<Channel[]>([]);
  const [connectors, setConnectors] = useState<HubConnector[]>([]);
  const [subscriptions, setSubscriptions] = useState<HubSubscription[]>([]);
  const [mailAccounts, setMailAccounts] = useState<MailAccount[] | null>();
  const [larkStatus, setLarkStatus] = useState<LarkGatewaySummary | null>();
  const [feishuBotStatus, setFeishuBotStatus] = useState<FeishuBotStatus | null>(null);
  const [legacyLoaded, setLoaded] = useState(false);
  const [legacyLoading, setLoading] = useState(false);
  const [partialErrors, setPartialErrors] = useState<string[]>([]);
  const [subscriptionError, setSubscriptionError] = useState("");

  const seq = useRef(0);
  const subscriptionSeq = useRef(0);
  const loadSubscriptionsOnly = useCallback(async () => {
    const mine = ++subscriptionSeq.current;
    if (!hasSubscriptions && !hasInboxSources) {
      setSubscriptions([]);
      setSubscriptionError("");
      return;
    }
    try {
      const list = await listSubscriptions(undefined, client);
      if (mine !== subscriptionSeq.current) return;
      setSubscriptions(list);
      setSubscriptionError("");
    } catch (error) {
      if (mine === subscriptionSeq.current) setSubscriptionError(errorText(error));
    }
  }, [client, hasSubscriptions, hasInboxSources]);

  const loadAll = useCallback(async () => {
    const mine = ++seq.current;
    setLoading(true);
    setPartialErrors([]);
    // Publish each result on arrival. Only the empty state and final counts need every answer.
    const publish = <T,>(apply: (result: T) => void) => (result: T) => {
      if (mine === seq.current) apply(result);
    };
    const report = publish((error: unknown) => setPartialErrors((errors) => [...errors, errorText(error)]));

    const applyExtensions = (extensions: HubExtension[], markets: boolean) => {
      setExtensions(extensions);
      setMarkets(markets);
    };
    await Promise.all([
      hasExtensions
        ? listExtensionsInfo(undefined, client).then(publish((result) => applyExtensions(result.extensions, result.markets)), report)
        : applyExtensions([], false),
      hasChannels ? client.read<{ channels?: Channel[] }>("/channels").then(publish((result) => setChannels(result.channels ?? [])), report) : setChannels([]),
      hasConnectors ? listConnectors(false, client).then(publish(setConnectors), report) : setConnectors([]),
      hasMail ? client.request<{ accounts?: MailAccount[] }>("/mail/accounts").then(publish((result) => setMailAccounts(result.accounts ?? [])), (error) => {
        report(error);
        publish(setMailAccounts)(null);
      }) : setMailAccounts(undefined),
      hasLark ? client.request<LarkGatewaySummary>("/lark/status").then(publish(setLarkStatus), (error) => {
        report(error);
        publish(setLarkStatus)(null);
      }) : setLarkStatus(undefined),
      larkModule ? botStatus(client).then(publish(setFeishuBotStatus), report) : setFeishuBotStatus(null),
      loadSubscriptionsOnly(),
    ]);

    if (mine !== seq.current) return;
    setLoaded(true);
    setLoading(false);
  }, [client, hasExtensions, hasChannels, hasConnectors, hasMail, hasLark, larkModule, loadSubscriptionsOnly]);

  useEffect(() => {
    if (!enabled) return;
    void loadAll();
    return () => {
      seq.current++;
      subscriptionSeq.current++;
    };
  }, [enabled, loadAll]);

  useEffect(() => {
    if (!enabled) return;
    return onAuthChange((id, auth, from) => {
      if (from === client.managerId) setExtensions((rows) => rows.map((row) => withAuth(row, id, auth)));
    });
  }, [enabled, client]);

  const items = useMemo(() => {
    const owns = (row: { manager?: string }) => (row.manager ?? client.managerId) === client.managerId;
    return buildIntegrationCatalog({
      extensions: extensions.filter(owns),
      channels: larkModule ? channels : channels.filter((c) => c.id !== "feishu"),
      connectors: connectors.filter((c) => owns(c) && (larkModule || c.id !== "larkcli")),
      subscriptions,
      hasMail: hasMail && mailAccounts !== undefined,
      hasLark: hasLark && larkStatus !== undefined,
      hasFeishuBot: larkModule && (announcesLarkModule || feishuBotStatus !== null),
      mailAccounts, larkStatus, feishuBotStatus,
      ownerManager: client.managerId,
    });
  }, [client, extensions, channels, connectors, subscriptions, hasMail, hasLark, larkModule,
    announcesLarkModule, mailAccounts, larkStatus, feishuBotStatus]);
  return {
    items, markets: legacyMarkets, loaded: legacyLoaded, loading: legacyLoading,
    errors: subscriptionError ? [...partialErrors, subscriptionError] : partialErrors,
    refresh: loadAll, refreshSubscriptions: loadSubscriptionsOnly, hasMail, larkModule,
  };
}
