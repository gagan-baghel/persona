import { useEffect, useMemo, useState, useSyncExternalStore, type ComponentProps, type ComponentType } from "react";
import { t } from "../../i18n";
import { isPending } from "../../lib/add-computer";
import { api } from "../../lib/api";
import { listChannels } from "../../lib/channel-source";
import type { Channel } from "../../lib/channels";
import { connectorOf, type HubConnector } from "../../lib/connectors";
import { scoped, useScope, useScopedMachines } from "../../lib/current-assistant";
import { splitDevices, type DeviceEntry } from "../../lib/devices";
import { loadMailAccounts, useMailboxEnabled } from "../../lib/mail";
import { itemHeaders, useChosenManager, useShownManager } from "../../lib/manager-choice";
import type { Route } from "../../lib/router";
import { runtimeAgents, supportsPagedAgents } from "../../lib/runtime-list";
import { boundedCounts, stateCounts, useFullAgentSessions } from "../../lib/sessions";
import { integrationHref, settingsHref } from "../../lib/settings-href";
import { stateCount } from "../../lib/state-labels";
import { useLarkOn, useStore } from "../../lib/store";
import type { Machine } from "../../lib/types";
import { Pill, type PillTone } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";
import { Group } from "../settings/SettingsParts";

export type ProfileLinkProps = Omit<ComponentProps<"a">, "href" | "onClick"> & { to: Route | string };

interface Gateway {
  configured: boolean;
  connected: boolean;
  error?: string;
}

interface MobileDevices {
  paired: number;
  online?: number;
}

interface AccessReads {
  machines?: Machine[] | null;
  channels?: Channel[] | null;
  connectors?: HubConnector[] | null;
  gateway?: Gateway | null;
  mobile?: MobileDevices | null;
  mail?: (string | undefined)[] | null;
  calls?: boolean | null;
}

async function readMobileDevices(signal: AbortSignal): Promise<MobileDevices | null> {
  const result = await api<{ tokens?: (DeviceEntry & { expires_at?: string })[]; online?: string[] }>("/auth/tokens", { signal });
  if (!Array.isArray(result.tokens)) return null;
  const now = Date.now();
  const phones = splitDevices(result.tokens).active.filter((device) =>
    device.kind === "phone" && (!device.expires_at || Date.parse(device.expires_at) > now),
  );
  const onlineIds = Array.isArray(result.online) ? new Set(result.online) : undefined;
  return {
    paired: phones.length,
    online: onlineIds && phones.filter((device) => onlineIds.has(device.id)).length,
  };
}

/** Only the overview reads these snapshots. Stores already keep computers and Agents up to date. */
function useAccessReads(online: boolean, managerOnline: boolean, manager: string, readMachines: boolean) {
  const { hasChannels, hasConnectors, canReadDevices } = useStore((s) => ({
    hasChannels: s.features.includes("channels"),
    hasConnectors: s.features.includes("connectors"),
    canReadDevices: !s.readOnlySession,
  }));
  const hasGateway = useLarkOn();
  const hasMail = useMailboxEnabled();
  const [reads, setReads] = useState<AccessReads>({});

  useEffect(() => {
    if (!online) return;
    let active: AbortController | undefined;
    const refresh = () => {
      active?.abort();
      active = new AbortController();
      const { signal } = active;
      const scoped = { signal, headers: itemHeaders(manager) };
      function receive<K extends keyof AccessReads>(key: K, request: Promise<AccessReads[K]>) {
        const publish = (value: AccessReads[K]) => {
          if (!signal.aborted) setReads((previous) => ({ ...previous, [key]: value }));
        };
        void request.then(publish, () => publish(null));
      }
      if (canReadDevices) receive("mobile", readMobileDevices(signal));
      if (managerOnline) {
        // The store's initial refresh can finish even when the machine list failed to load.
        if (readMachines) receive("machines", api<{ machines?: Machine[] | null }>("/machines", { signal })
          .then(({ machines }) => machines === null ? [] : Array.isArray(machines) ? machines : null));
        if (hasChannels) receive("channels", listChannels(manager));
        if (hasConnectors) receive("connectors", api<{ connectors?: HubConnector[] }>("/connectors", scoped)
          .then(({ connectors }) => connectors ?? []));
        if (hasGateway) receive("gateway", api<Gateway>("/lark/status", scoped));
        if (hasMail) receive("mail", loadMailAccounts(manager).then((accounts) => accounts.map((account) => account.status)));
        receive("calls", api<{ settings?: { enabled?: boolean } }>("/assistant/urgent-call", scoped)
          .then(({ settings }) => typeof settings?.enabled === "boolean" ? settings.enabled : null));
      }
    };
    const refreshVisible = () => { if (!document.hidden) refresh(); };
    refresh();
    const poll = window.setInterval(refreshVisible, 30_000);
    document.addEventListener("visibilitychange", refreshVisible);
    return () => {
      active?.abort();
      window.clearInterval(poll);
      document.removeEventListener("visibilitychange", refreshVisible);
    };
  }, [online, managerOnline, manager, readMachines, hasChannels, hasConnectors, hasGateway, hasMail, canReadDevices]);

  return { reads, hasChannels, hasConnectors, canReadDevices, hasGateway, hasMail };
}

interface Badge {
  text: string;
  tone?: PillTone;
}

function deviceCount(paired: number, online?: number): Badge {
  if (!paired) return { text: t("assistant-profile.not_paired") };
  if (online === undefined) return { text: t("assistant-profile.paired_devices", { count: paired }) };
  return { text: t("assistant-profile.devices_online", { online, total: paired }), tone: online ? "green" : undefined };
}

function mailCount(accounts: (string | undefined)[]): Badge {
  if (!accounts.length) return { text: t("assistant-profile.not_connected") };
  const healthy = accounts.filter((status) => status === "ok").length;
  const hasErrors = accounts.includes("error");
  if (hasErrors || healthy === accounts.length) {
    return { text: t("assistant-profile.mail_health", { healthy, total: accounts.length }), tone: hasErrors ? "orange" : "green" };
  }
  return { text: t("lib-agent-settings.mail_accounts", { count: accounts.length }) };
}

export function ProfileAccess({ online, managerOnline, Link }: { online: boolean; managerOnline: boolean; Link: ComponentType<ProfileLinkProps> }) {
  const storedMachines = useScopedMachines();
  const scope = useScope();
  const pagedAgents = useSyncExternalStore(runtimeAgents.subscribe, runtimeAgents.getSnapshot, runtimeAgents.getSnapshot);
  const interactions = useStore((s) => s.interactions);
  const hasTotals = useStore((s) => supportsPagedAgents(s.features)) && !scope.several;
  const complete = useFullAgentSessions(managerOnline && !hasTotals, true);
  const manager = useShownManager();
  const chosen = useChosenManager();
  const { reads, hasChannels, hasConnectors, canReadDevices, hasGateway, hasMail } = useAccessReads(online, managerOnline, manager, !storedMachines.length);
  const machines = storedMachines.length ? storedMachines : reads.machines && scoped(reads.machines, scope);
  const pairedMachines = machines?.filter((machine) => !isPending(machine));

  const waiting = (pending: boolean): Badge => ({
    text: t(online && pending ? "common.loading" : "assistant-profile.unavailable"),
  });
  // Paged totals come from the hub. A visible first page alone is insufficient to give a scoped total.
  const working = useMemo(() => {
    if (hasTotals) return pagedAgents.counts ? boundedCounts(pagedAgents.counts, false).working : null;
    return complete.loaded ? stateCounts(scoped(complete.sessions, scope), interactions).working : null;
  }, [hasTotals, pagedAgents.counts, complete, scope, interactions]);
  const agentRead = hasTotals ? pagedAgents : complete;
  const agentsBadge: Badge = !managerOnline || working === null
    ? waiting(managerOnline && !agentRead.loaded && !agentRead.error)
    : { text: working ? stateCount("working", working) : t("assistant-profile.no_working_agents"), tone: working ? "accent" : undefined };

  const gateway = hasGateway ? reads.gateway : undefined;
  const channel = hasChannels ? reads.channels?.find((item) => item.id === "feishu") : undefined;
  const connector = hasConnectors && reads.connectors ? connectorOf(reads.connectors, "larkcli", manager) : undefined;
  const channelConnected = channel?.enabled !== false && channel?.state === "connected";
  const connectorConnected = connector?.enabled !== false && connector?.status === "ok";
  const larkDestination = gateway?.connected ? "lark" :
    channelConnected || connectorConnected || channel?.installed || connector ? "feishu-bot" : hasGateway ? "lark" : null;
  const larkTarget = integrationHref(larkDestination ? { kind: "builtin", id: larkDestination } : { kind: "list" }, chosen);
  const awaitingLark = (hasChannels && reads.channels === undefined) ||
    (hasGateway && gateway === undefined) || (hasConnectors && reads.connectors === undefined);
  let lark = waiting(managerOnline && awaitingLark);
  if (managerOnline) {
    if (gateway?.connected || channelConnected || connectorConnected) lark = { text: t("assistant-profile.connected"), tone: "green" };
    else if (gateway?.error || channel?.state === "error" || connector?.status === "error") {
      lark = { text: t("assistant-profile.connection_issue"), tone: "orange" };
    } else if (gateway?.configured) lark = { text: t("assistant-profile.configured") };
    else if ((hasChannels || hasGateway || hasConnectors) && (!hasChannels || reads.channels) &&
      (!hasGateway || gateway) && (!hasConnectors || reads.connectors)) {
      lark = { text: t(channel?.state === "disabled" ? "assistant-profile.disabled" : "assistant-profile.not_connected") };
    }
  }

  return (
    <Group title={t("assistant-profile.access")}>
      <AccessRow Link={Link} icon="machine" label={t("assistant-profile.reach_machines")} to={{ name: "machines" }}
        badge={managerOnline && pairedMachines
          ? deviceCount(pairedMachines.length, pairedMachines.filter((machine) => machine.online).length)
          : waiting(managerOnline && reads.machines === undefined)} />
      <AccessRow Link={Link} icon="layers" label={t("assistant-profile.reach_agents")} to={{ name: "agent-list" }} badge={agentsBadge} />
      <AccessRow Link={Link} icon="chat" label={t("assistant-profile.reach_lark")} to={larkTarget} badge={lark} />
      <AccessRow Link={Link} icon="phone" label={t("assistant-profile.reach_iphone")} to={settingsHref("devices", null, false)}
        badge={online && canReadDevices && reads.mobile ? deviceCount(reads.mobile.paired, reads.mobile.online) : waiting(canReadDevices && reads.mobile === undefined)} />
      <AccessRow Link={Link} icon="mail" label={t("assistant-profile.reach_mail")}
        to={integrationHref(hasMail ? { kind: "builtin", id: "mail" } : { kind: "list" }, chosen)}
        badge={managerOnline && hasMail && reads.mail ? mailCount(reads.mail) : waiting(managerOnline && hasMail && reads.mail === undefined)} />
      <AccessRow Link={Link} icon="call" label={t("assistant-profile.reach_phone")} to={settingsHref("notifications", null, false)}
        badge={managerOnline && reads.calls != null
          ? { text: t(reads.calls ? "assistant-profile.enabled" : "assistant-profile.disabled"), tone: reads.calls ? "green" : undefined }
          : waiting(managerOnline && reads.calls === undefined)} />
    </Group>
  );
}

function AccessRow({ Link, icon, label, badge, to }: { Link: ComponentType<ProfileLinkProps>; icon: IconName; label: string; badge: Badge; to: Route | string }) {
  return (
    <Link to={to} className="flex min-h-11 items-center gap-3 px-4 py-2 text-left focus-visible:-outline-offset-2 hover:bg-hover">
      <span className="flex size-7 shrink-0 items-center justify-center rounded-control bg-field text-ink-3">
        <Icon name={icon} size={14} />
      </span>
      <span className="min-w-0 flex-1 text-meta font-medium text-ink">{label}</span>
      <Pill tone={badge.tone} wrap>{badge.text}</Pill>
      <Icon name="chevronRight" size={14} className="shrink-0 text-ink-3" />
    </Link>
  );
}
