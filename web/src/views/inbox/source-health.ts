import { useEffect, useMemo, useState } from "react";
import { t } from "../../i18n";
import type { MailAccount } from "../../lib/agent-settings";
import { getToken } from "../../lib/api";
import { isEnabled, listConnectors, storesData } from "../../lib/connectors";
import { readIntegrationsCatalog, supportsIntegrationsProjection } from "../../lib/integrations-projection";
import { INTEGRATION_SUBSCRIPTION_ALERT_STATES, type IntegrationAvailability, type IntegrationCatalog } from "../../lib/integrations-projection-wire";
import { useMailboxEnabled } from "../../lib/mail";
import { useShownManager } from "../../lib/manager-choice";
import { ownedAssistant, type ScopedAssistantClient } from "../../lib/scoped-assistant-api";
import type { SourcesGraph } from "../../lib/sources-graph";
import { onHubEvent, useLarkOn, useStore } from "../../lib/store";
import { isSubscriptionAlertState, listSubscriptions, subscriptionSourceState, useInboxSourcesGraphShown, useInboxSourcesShown, useSubscriptionsShown } from "../../lib/subscriptions";
import { documentPage, latestRequest, visiblePoll } from "../../lib/visible-poll";
import { integrationHref, type IntegrationView } from "../../lib/settings-href";
import type { LarkGatewaySummary } from "../settings/integrations/catalog";
import { projectedIntegrationView } from "../settings/integrations/projectedCatalog";
import { useScopedAssistant } from "../../lib/useScopedAssistant";

interface SourceProblem {
  name: string;
  view: IntegrationView;
}

function connectorView(id: string, extension?: string): IntegrationView {
  if (extension) return { kind: "extension", id: extension };
  if (id === "mail" || id === "lark") return { kind: "builtin", id };
  return { kind: "connector", id };
}

/** Only the server-marked "never configured" state is the neutral connect entry; any other needs_setup reason
 *  (signed out after setup, missing permission) or unavailable state is a real problem the banner must report. */
function isNeverConfigured(a?: IntegrationAvailability | null): boolean {
  return Boolean(a && a.state === "needs_setup" && a.reason === "not_configured");
}

/** The owning extension id for a graph source ("" for a hub/Persona built-in). */
function sourceOwnerExt(source: SourcesGraph["sources"][number], graph: SourcesGraph): string {
  const read = graph.reads.find((r) => r.id === source.read);
  const extRecord = graph.extensions.find((e) => e.id === read?.extension);
  // The catalog names the owning extension by its real id (GraphExtension.extension); the graph key can differ.
  return extRecord?.extension || (read?.extension && read.extension !== "persona" ? read.extension : "");
}

/** A top-level connector/service row carrying the same concrete id (the legacy mail/lark service alias). */
function sameIdAvailability(id: string, catalog: IntegrationCatalog): IntegrationAvailability | undefined {
  const sameId = catalog.items.filter((i) => (i.ref.kind === "connector" || i.ref.kind === "service") && i.ref.id === id);
  return sameId.find((i) => i.ref.kind === "connector")?.availability
    ?? sameId.find((i) => i.ref.kind === "service")?.availability
    ?? sameId[0]?.availability;
}

/**
 * Resolve the catalog availability that owns one graph builtin source, matched by resource kind and ownership —
 * never by a global id set across kinds.
 *
 * - Hub built-ins resolve to a canonical connector or host service alias (mail/lark).
 * - Extension-owned connectors are folded into the parent extension's aggregate `capability_availability.data`.
 *   That aggregate is unambiguous only when the extension has a single relevant data source; with several, a
 *   never-configured sibling can make the aggregate setup-only while this source is failing, so we use a
 *   source-specific same-id row when present and otherwise fail safe (undefined -> banner).
 * - When the parent exposes no data capability (for example gateway-owned Lark that is canonically the service
 *   alias), a same-id connector/service row is consulted before the parent's own availability.
 */
function graphSourceAvailability(
  source: SourcesGraph["sources"][number],
  graph: SourcesGraph,
  catalog: IntegrationCatalog | null | undefined,
): IntegrationAvailability | undefined {
  if (!catalog) return undefined;
  const id = source.id.startsWith("b.") ? source.id.slice(2) : source.id;
  const ownerExt = sourceOwnerExt(source, graph);
  if (!ownerExt) return sameIdAvailability(id, catalog);

  const parent = catalog.items.find((i) => i.ref.kind === "extension" && i.ref.id === ownerExt);
  const dataCapability = parent?.capability_availability?.find((c) => c.capability === "data")?.availability;
  const alias = sameIdAvailability(id, catalog);

  if (dataCapability) {
    const siblingDataSources = graph.sources.filter(
      (s) => s.kind === "builtin" && s.id.startsWith("b.") && s.to.length > 0 && sourceOwnerExt(s, graph) === ownerExt,
    ).length;
    if (siblingDataSources <= 1) return dataCapability;
    // Aggregate is shared by several connectors: only a source-specific row can decide this one; otherwise warn.
    return alias;
  }
  // No source-specific data capability: prefer the concrete service/connector alias, then the parent state.
  return alias ?? parent?.availability;
}

/**
 * Inbox Sources already decides which built-ins are active and whether their last pull worked. The graph and catalog
 * requests start together; the catalog is only awaited once the graph answer is in. A graph source is suppressed
 * solely when its owning catalog availability is the server's precise `not_configured` state.
 */
async function sourceGraphProblems(
  client: ScopedAssistantClient,
  catalogTask?: Promise<IntegrationCatalog | null>,
): Promise<SourceProblem[]> {
  const graphPromise = client.request<SourcesGraph>("/subscriptions/-/graph");
  const graph = await graphPromise;
  const catalog = catalogTask ? await catalogTask : null;
  return graph.sources.flatMap((source) => {
    if (source.kind !== "builtin" || source.reading !== false || !source.to.length || !source.id.startsWith("b.")) return [];
    if (isNeverConfigured(graphSourceAvailability(source, graph, catalog))) return [];
    const id = source.id.slice(2);
    const read = graph.reads.find((read) => read.id === source.read);
    const extension = graph.extensions.find((ext) => ext.id === read?.extension)?.extension;
    return [{ name: source.name, view: connectorView(id, extension) }];
  });
}

async function legacyConnectorProblems(client: ScopedAssistantClient): Promise<SourceProblem[]> {
  const list = await listConnectors(true, client);
  return list.filter((c) => storesData(c) && isEnabled(c) && (c.inbox !== false || c.archive === true) &&
    ["not_signed_in", "no_permission", "error"].includes(c.status)).map((c) => ({ name: c.name, view: connectorView(c.id) }));
}

async function subscriptionAndServiceProblems(
  client: ScopedAssistantClient,
  projection: boolean,
  catalogTask?: Promise<IntegrationCatalog | null>,
): Promise<SourceProblem[]> {
  if (!projection) {
    const subscriptions = await listSubscriptions(undefined, client);
    return subscriptions.filter((sub) => (sub.to_inbox || sub.to_kb) && isSubscriptionAlertState(sub.state)).map((sub) => ({
      name: sub.label || sub.source_name,
      view: sub.state === "not_connected" && sub.connector
        ? connectorView(sub.connector, sub.extension)
        : { kind: "source", state: subscriptionSourceState(sub.id) },
    }));
  }
  const catalog = catalogTask ? await catalogTask : await readIntegrationsCatalog(client);
  if (!catalog) throw new Error("Subscription health unavailable");
  if (catalog.availability.some(({ source, availability }) => source === "subscriptions" && availability.reason === "read_failed")) {
    throw new Error("Subscription health unavailable");
  }
  const { items } = catalog;
  const services = items.filter(({ ref, availability }) =>
    ref.kind === "service" && availability.state === "unavailable" &&
    (availability.reason === "not_connected" || availability.reason === "runtime_error"));
  // The catalog owns grouping and severity. Link to the same owning integration that carries its alert in Settings.
  const alerts = INTEGRATION_SUBSCRIPTION_ALERT_STATES.flatMap((state) =>
    items.filter(({ subscription_alert }) => subscription_alert?.state === state));
  return [...services, ...alerts].map(({ ref, name, subscription_alert }) => ({
    name: name || subscription_alert?.label || "", view: projectedIntegrationView(ref),
  }));
}

const HEALTH_READS = ["sources", "mail", "lark", "connectors", "subscriptions"] as const;
type HealthRead = typeof HEALTH_READS[number];
type Health = Partial<Record<HealthRead, SourceProblem[]>>;
const HEALTH_REFRESH_MS = 30_000;
const HEALTH_PUSH_DELAY_MS = 1_000;

export function useInboxSourceIssues(): { href: string; name: string }[] {
  const manager = useShownManager();
  const { client, routing, roster } = useScopedAssistant(ownedAssistant(manager), "integrations", "");
  const graph = useInboxSourcesGraphShown();
  const projection = supportsIntegrationsProjection(roster, manager);
  const sources = useInboxSourcesShown();
  const subscriptions = useSubscriptionsShown();
  const connectors = useStore((s) => s.features.includes("connectors"));
  const mail = useMailboxEnabled();
  const lark = useLarkOn();
  const scope = JSON.stringify([client.key, graph, projection, sources, subscriptions, connectors, mail, lark]);
  const [snapshot, setSnapshot] = useState<{ scope: string; health: Health }>();

  useEffect(() => {
    if (!getToken()) return;
    const reader = (kind: HealthRead, read: () => Promise<SourceProblem[]>) => {
      const request = latestRequest((problems: SourceProblem[]) => {
        setSnapshot((previous) => ({
          scope, health: { ...(previous?.scope === scope ? previous.health : {}), [kind]: problems },
        }));
      }, () => {});
      return { refresh: () => void request.run(read), dispose: request.dispose };
    };
    const reads: ReturnType<typeof reader>[] = [];
    // One catalog read per refresh, shared by the graph and subscription readers so the setup/outage split is consistent.
    let catalogTask: Promise<IntegrationCatalog | null> | null = null;
    const catalogForRefresh = () => {
      if (!projection) return Promise.resolve(null);
      catalogTask ??= readIntegrationsCatalog(client).catch(() => null);
      return catalogTask;
    };
    if (graph) reads.push(reader("sources", () => sourceGraphProblems(client, catalogForRefresh())));
    else {
      if (connectors) reads.push(reader("connectors", () => legacyConnectorProblems(client)));
      if (mail) reads.push(reader("mail", async () => {
        const { accounts } = await client.request<{ accounts?: MailAccount[] }>("/mail/accounts");
        return accounts?.some((a) => a.status === "error") ? [{ name: t("settings-connectors.mail"), view: connectorView("mail") }] : [];
      }));
      if (lark) reads.push(reader("lark", async () => {
        const { configured, connected } = await client.request<LarkGatewaySummary>("/lark/status");
        return configured && !connected ? [{ name: t("settings-connectors.lark"), view: connectorView("lark") }] : [];
      }));
    }
    if (projection || subscriptions || sources) reads.push(reader("subscriptions", () => subscriptionAndServiceProblems(client, projection, catalogForRefresh())));
    if (!reads.length) return;
    const refresh = () => {
      catalogTask = null;
      reads.forEach((read) => read.refresh());
    };
    const stopPoll = visiblePoll(refresh, HEALTH_REFRESH_MS, documentPage);
    let timer: ReturnType<typeof setTimeout> | undefined;
    const refreshSoon = () => {
      if (timer !== undefined || !documentPage.visible()) return;
      timer = setTimeout(() => {
        timer = undefined;
        if (documentPage.visible()) refresh();
      }, HEALTH_PUSH_DELAY_MS);
    };
    const stops = ["hello", "inbox", "subscription", "extension_auth"].map((event) => onHubEvent(event, refreshSoon));
    return () => {
      stopPoll();
      stops.forEach((stop) => stop());
      clearTimeout(timer);
      reads.forEach((read) => read.dispose());
    };
  }, [client, routing, scope, graph, projection, sources, subscriptions, connectors, mail, lark]);

  return useMemo(() => {
    if (snapshot?.scope !== scope) return [];
    const { health } = snapshot;
    const problems = new Map<string, string>();
    for (const { name, view } of HEALTH_READS.flatMap((kind) => health[kind] ?? [])) {
      const href = integrationHref(view, manager);
      if (!problems.has(href)) problems.set(href, name);
    }
    return [...problems].map(([href, name]) => ({ href, name }));
  }, [snapshot, manager, scope]);
}
