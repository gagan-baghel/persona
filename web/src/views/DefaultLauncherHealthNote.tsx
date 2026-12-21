// Fleet-wide default coding launcher health alert and one-click switch to a healthy channel.
// Reuses ui/atoms (Button, Pill, cx) and semantic design tokens only; returns null when healthy (0 visual noise).
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { formatNumber, t } from "../i18n";
import { api, credentialOwner, invalidateInFlightGets, subscribeCredentialOwner } from "../lib/api";
import { blockReason } from "../lib/launcher-health";
import {
  aggregateLauncherFleetHealth,
  launcherToProviderId,
  launcherUnavailableMachines,
  type DefaultLauncherFleetReport,
  type K1LauncherHealthSummary,
  type LauncherFleetSummary,
} from "../lib/launcher-fleet-health";
import { healthRecordKey, type LauncherHealthRecord } from "../lib/machine-alerts";
import { MANAGER_HEADER } from "../lib/manager-choice";
import { providerName, type ModelProvider } from "../lib/model-config";
import { onHubEvent } from "../lib/store";
import type { Machine } from "../lib/types";
import { Button, cx, Pill } from "../ui/atoms";
import { Icon } from "../ui/icons";

type HealthResponse = K1LauncherHealthSummary & { records?: LauncherHealthRecord[] };

const switchListeners = new Set<(manager: string) => void>();

export function onDefaultLauncherSwitched(listener: (manager: string) => void): () => void {
  switchListeners.add(listener);
  return () => {
    switchListeners.delete(listener);
  };
}

export function notifyDefaultLauncherSwitched(manager: string): void {
  invalidateInFlightGets("/model-config");
  for (const listener of switchListeners) listener(manager);
}

function extractK1Summary(source?: Partial<K1LauncherHealthSummary> | null): K1LauncherHealthSummary | null {
  if (!source) return null;
  const hasAny = source.default_agent_launcher_healthy !== undefined
    || source.blocked_launchers !== undefined
    || source.recommended_fallback !== undefined;
  if (!hasAny) return null;
  return {
    ...(source.default_agent_launcher_healthy !== undefined ? { default_agent_launcher_healthy: source.default_agent_launcher_healthy } : {}),
    ...(source.blocked_launchers !== undefined ? { blocked_launchers: source.blocked_launchers } : {}),
    ...(source.recommended_fallback !== undefined ? { recommended_fallback: source.recommended_fallback } : {}),
  };
}

function mergeK1Summaries(
  primary: K1LauncherHealthSummary | null,
  secondary: K1LauncherHealthSummary | null,
): K1LauncherHealthSummary | null {
  if (!primary) return secondary;
  if (!secondary) return primary;
  return {
    default_agent_launcher_healthy: primary.default_agent_launcher_healthy ?? secondary.default_agent_launcher_healthy,
    blocked_launchers: primary.blocked_launchers ?? secondary.blocked_launchers,
    recommended_fallback: primary.recommended_fallback ?? secondary.recommended_fallback,
  };
}

export function dominantKindText(kind: string): string {
  switch (kind) {
    case "timeout":
      return t("settings-modelconfiguration.fleet_kind_timeout");
    case "auth":
      return t("settings-modelconfiguration.fleet_kind_auth");
    case "model_route":
      return t("settings-modelconfiguration.fleet_kind_model_route");
    case "not_in_terminal":
      return t("settings-modelconfiguration.fleet_kind_not_in_terminal");
    case "cli_outdated":
      return t("settings-modelconfiguration.fleet_kind_cli_outdated");
    default:
      return t("settings-modelconfiguration.fleet_kind_other");
  }
}

export function launcherHealthBadgeText(report: DefaultLauncherFleetReport, compact = false): string {
  const summary = report.summary;
  const reason = dominantKindText(summary?.dominantKind || "other");
  if (summary && summary.totalMachines > 0) {
    const unavailable = formatNumber(launcherUnavailableMachines(summary));
    const total = formatNumber(summary.totalMachines);
    return compact
      ? t("settings-modelconfiguration.fleet_blocked_badge_count", { unavailable, total })
      : t("settings-modelconfiguration.fleet_blocked_badge", { unavailable, total, reason });
  }
  return t("settings-modelconfiguration.fleet_blocked_badge_all", { reason });
}

export function launcherDisplayName(launcher: string, providers?: readonly ModelProvider[]): string {
  if (!launcher) return "";
  return providerName(launcherToProviderId(launcher), providers ? [...providers] : []) ?? launcher;
}

/**
 * Fetches fleet-wide launcher health records (GET /launchers/health) when online machines exist,
 * keeps them live via `launcher_health` WebSocket events, and merges optional K1 summaries.
 * Strictly guarded against unmount, manager switch, and credential owner ABA races.
 */
export function useLauncherFleetHealth({
  machines,
  manager,
  providers,
  k1,
  enabled = true,
}: {
  machines: readonly Pick<Machine, "id" | "online" | "manager">[];
  manager?: string;
  providers?: readonly ModelProvider[];
  k1?: Partial<K1LauncherHealthSummary> | null;
  enabled?: boolean;
}): {
  fleet: Map<string, LauncherFleetSummary>;
  k1: K1LauncherHealthSummary | null;
  reload: () => void;
} {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const [records, setRecords] = useState<LauncherHealthRecord[]>([]);
  const [healthK1, setHealthK1] = useState<K1LauncherHealthSummary | null>(null);
  const [round, setRound] = useState(0);
  const mountedRef = useRef(true);
  const genRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);

  const onlineKey = useMemo(
    () => machines.filter((m) => m.online).map((m) => m.id).sort().join(","),
    [machines],
  );
  const hasOnline = onlineKey.length > 0;
  const reload = useCallback(() => setRound((n) => n + 1), []);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      abortRef.current?.abort();
      abortRef.current = null;
    };
  }, []);

  useEffect(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    genRef.current += 1;
    setRecords([]);
    setHealthK1(null);
  }, [manager, owner]);

  useEffect(() => {
    if (!enabled || !hasOnline) return;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    const gen = ++genRef.current;
    const snapOwner = owner;
    const isAlive = () => mountedRef.current && genRef.current === gen && credentialOwner() === snapOwner && !controller.signal.aborted;

    void api<HealthResponse>("/launchers/health", {
      signal: controller.signal,
      dedupe: false,
      headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
    }).then(
      (res) => {
        if (!isAlive()) return;
        setRecords(Array.isArray(res?.records) ? res.records : []);
        setHealthK1(extractK1Summary(res));
      },
      () => {
        // Older hubs or tests without /launchers/health stay silent (no error noise).
      },
    );

    const off = onHubEvent("launcher_health", (msg) => {
      if (!mountedRef.current || credentialOwner() !== snapOwner) return;
      const rec = (msg as { record?: LauncherHealthRecord }).record;
      if (!rec?.machine || !(rec.channel || rec.launcher)) return;
      setRecords((cur) => {
        const next = new Map(cur.map((item) => [healthRecordKey(item), item]));
        next.set(healthRecordKey(rec), rec);
        return [...next.values()];
      });
    });

    return () => {
      controller.abort();
      off();
    };
  }, [enabled, hasOnline, onlineKey, manager, owner, round]);

  const mergedK1 = useMemo(
    () => mergeK1Summaries(extractK1Summary(k1), healthK1),
    [k1, healthK1],
  );

  const fleet = useMemo(
    () => aggregateLauncherFleetHealth({ machines, records, providers, k1: mergedK1 }),
    [machines, records, providers, mergedK1],
  );

  return { fleet, k1: mergedK1, reload };
}

/**
 * Pure presentation note for a blocked or degraded default coding launcher.
 * Returns null when healthy so healthy setups stay completely noise-free.
 */
export function DefaultLauncherHealthNote({
  report,
  providers,
  switching = false,
  error = "",
  onRecover,
  className,
}: {
  report: DefaultLauncherFleetReport | null;
  providers?: readonly ModelProvider[];
  switching?: boolean;
  error?: string;
  onRecover?: (fallbackLauncher: string) => void;
  className?: string;
}) {
  if (!report || report.state === "healthy") return null;

  const isAllBlocked = report.state === "all_blocked";
  const currentName = launcherDisplayName(report.launcher, providers);
  const dominantKind = report.summary?.dominantKind || "other";
  const reasonSentence = blockReason(dominantKind);
  const badgeText = launcherHealthBadgeText(report, false);
  const sampleError = report.summary?.sampleError?.trim() ?? "";

  const fallback = report.recommendedFallback;
  const fallbackName = fallback ? launcherDisplayName(fallback, providers) : "";
  const fallbackSummary = report.recommendedFallbackSummary;
  const currentHealthy = report.summary?.healthyMachines ?? 0;
  const showSwitchButton = Boolean(
    fallback
    && onRecover
    && (isAllBlocked || (launcherUnavailableMachines(fallbackSummary ?? undefined) === 0 && (fallbackSummary?.healthyMachines ?? 0) > currentHealthy)),
  );

  return (
    <div
      role={isAllBlocked ? "alert" : "status"}
      data-testid="default-launcher-health-note"
      data-launcher-health-state={report.state}
      className={cx(
        "mb-4 flex items-start gap-2.5 rounded-card border px-3.5 py-3 shadow-hairline",
        isAllBlocked ? "border-red/30 bg-red-tint" : "border-orange/35 bg-orange-tint",
        className,
      )}
    >
      <Icon
        name="warning"
        size={16}
        className={cx("mt-0.5 shrink-0", isAllBlocked ? "text-red" : "text-orange")}
      />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="min-w-0 break-words text-label font-semibold text-ink">
            {isAllBlocked
              ? t("settings-modelconfiguration.fleet_all_blocked_title", { name: currentName })
              : t("settings-modelconfiguration.fleet_partial_blocked_title", { name: currentName })}
          </span>
          <Pill
            tone="outline"
            size="sm"
            wrap
            className={isAllBlocked ? "border-red/30 bg-surface text-red" : "border-orange/35 bg-surface text-orange"}
          >
            {badgeText}
          </Pill>
        </div>
        <p className="mt-1 break-words text-submeta leading-relaxed text-ink-2">
          {isAllBlocked
            ? t("settings-modelconfiguration.fleet_all_blocked_desc", { reason: reasonSentence })
            : t("settings-modelconfiguration.fleet_partial_blocked_desc", { reason: reasonSentence })}
        </p>
        {isAllBlocked && sampleError && (
          <p
            data-testid="default-launcher-sample-error"
            className="mt-1 line-clamp-2 break-words font-mono text-submeta text-ink-3"
            title={sampleError}
          >
            {sampleError}
          </p>
        )}
        {showSwitchButton && fallback && (
          <div className="mt-2.5 flex flex-wrap items-center gap-2">
            <Button
              tone={isAllBlocked ? "primary" : "secondary"}
              size="sm"
              testId="switch-default-launcher-btn"
              busy={switching}
              disabled={switching}
              onClick={() => onRecover!(fallback)}
            >
              {t("settings-modelconfiguration.fleet_switch_action", { name: fallbackName })}
            </Button>
            {fallbackSummary && fallbackSummary.totalMachines > 0 && fallbackSummary.healthyMachines > 0 && (
              <span className="text-submeta text-ink-2">
                {t("settings-modelconfiguration.fleet_fallback_healthy", {
                  healthy: formatNumber(fallbackSummary.healthyMachines),
                  total: formatNumber(fallbackSummary.totalMachines),
                })}
              </span>
            )}
          </div>
        )}
        {error && (
          <p role="alert" data-testid="default-launcher-switch-error" className="mt-1.5 text-submeta text-red">
            {error}
          </p>
        )}
      </div>
    </div>
  );
}
