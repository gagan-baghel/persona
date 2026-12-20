// Controlled Hub upgrade checks and attempt progress (tracking issue #19841).
// Consumes the optional `status.upgrade` snapshot from the frozen `lib/hub-update.ts` contract.
// Renders nothing when absent or empty so older Hubs and normal updates keep zero extra chrome.
import { useState } from "react";
import { formatNumber, t } from "../../i18n";
import { ago } from "../../lib/format";
import {
  isClientCompatWarning,
  isHardBlockedUpgrade,
  sortAffectedClients,
  type HubUpgradeAffected,
  type HubUpgradeAttempt,
  type HubUpgradeCategory,
  type HubUpgradeCheck,
  type HubUpgradeClient,
  type HubUpgradeCode,
  type HubUpgradeNextStep,
  type HubUpgradePhase,
  type HubUpgradeSeverity,
  type HubUpgradeStatus,
} from "../../lib/hub-update";
import { Button, cx, Dialog, Spinner } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";
import { Pill } from "./SettingsParts";

type ActivePhase = Exclude<HubUpgradePhase, "recovery_blocked">;
type StageState = "done" | "active" | "pending";

const SEVERITY_ORDER: readonly HubUpgradeSeverity[] = ["blocking", "warning", "info"];
const CATEGORY_ORDER: readonly HubUpgradeCategory[] = ["db", "extension", "client", "api_mcp", "config"];
const ACTIVE_PHASES: readonly ActivePhase[] = ["backing_up", "switching", "may_commit", "confirming"];

const SEVERITY_LABEL_KEYS: Record<HubUpgradeSeverity, string> = {
  blocking: "settings-hubsettings.upgrade_severity_blocking",
  warning: "settings-hubsettings.upgrade_severity_warning",
  info: "settings-hubsettings.upgrade_severity_info",
};

const SEVERITY_HEADING_KEYS: Record<HubUpgradeSeverity, string> = {
  blocking: "settings-hubsettings.upgrade_severity_heading_blocking",
  warning: "settings-hubsettings.upgrade_severity_heading_warning",
  info: "settings-hubsettings.upgrade_severity_heading_info",
};

const SEVERITY_COUNT_KEYS: Record<HubUpgradeSeverity, string> = {
  blocking: "settings-hubsettings.upgrade_count_blocking",
  warning: "settings-hubsettings.upgrade_count_warning",
  info: "settings-hubsettings.upgrade_count_info",
};

const CATEGORY_LABEL_KEYS: Record<HubUpgradeCategory, string> = {
  db: "settings-hubsettings.upgrade_category_db",
  extension: "settings-hubsettings.upgrade_category_extension",
  client: "settings-hubsettings.upgrade_category_client",
  api_mcp: "settings-hubsettings.upgrade_category_api_mcp",
  config: "settings-hubsettings.upgrade_category_config",
};

const CODE_SUMMARY_KEYS: Record<HubUpgradeCode, string> = {
  check_required: "settings-hubsettings.upgrade_code_check_required",
  database_incompatible: "settings-hubsettings.upgrade_code_database_incompatible",
  extension_incompatible: "settings-hubsettings.upgrade_code_extension_incompatible",
  client_incompatible: "settings-hubsettings.upgrade_code_client_incompatible",
  api_mcp_change: "settings-hubsettings.upgrade_code_api_mcp_change",
  configuration_incompatible: "settings-hubsettings.upgrade_code_configuration_incompatible",
  topology_unsupported: "settings-hubsettings.upgrade_code_topology_unsupported",
  backup_unavailable: "settings-hubsettings.upgrade_code_backup_unavailable",
};

const AFFECTED_LABEL_KEYS: Record<HubUpgradeAffected, string> = {
  hub_database: "settings-hubsettings.upgrade_affected_hub_database",
  manager_database: "settings-hubsettings.upgrade_affected_manager_database",
  extensions: "settings-hubsettings.upgrade_affected_extensions",
  initiating_client: "settings-hubsettings.upgrade_affected_initiating_client",
  active_clients: "settings-hubsettings.upgrade_affected_active_clients",
  offline_clients: "settings-hubsettings.upgrade_affected_offline_clients",
  hub_api: "settings-hubsettings.upgrade_affected_hub_api",
  mcp_tools: "settings-hubsettings.upgrade_affected_mcp_tools",
  configuration: "settings-hubsettings.upgrade_affected_configuration",
};

const NEXT_STEP_KEYS: Record<HubUpgradeNextStep, string> = {
  review_update: "settings-hubsettings.upgrade_next_step_review_update",
  update_extension: "settings-hubsettings.upgrade_next_step_update_extension",
  update_client: "settings-hubsettings.upgrade_next_step_update_client",
  review_api_mcp: "settings-hubsettings.upgrade_next_step_review_api_mcp",
  review_configuration: "settings-hubsettings.upgrade_next_step_review_configuration",
  check_backup: "settings-hubsettings.upgrade_next_step_check_backup",
  inspect_local_recovery: "settings-hubsettings.upgrade_next_step_inspect_local_recovery",
};

const PHASE_LABEL_KEYS: Record<HubUpgradePhase, string> = {
  backing_up: "settings-hubsettings.upgrade_phase_backing_up",
  switching: "settings-hubsettings.upgrade_phase_switching",
  may_commit: "settings-hubsettings.upgrade_phase_may_commit",
  confirming: "settings-hubsettings.upgrade_phase_confirming",
  recovery_blocked: "settings-hubsettings.upgrade_phase_recovery_blocked",
};

const STAGE_LABEL_KEYS: Record<ActivePhase, string> = {
  backing_up: "settings-hubsettings.upgrade_stage_backing_up",
  switching: "settings-hubsettings.upgrade_stage_switching",
  may_commit: "settings-hubsettings.upgrade_stage_may_commit",
  confirming: "settings-hubsettings.upgrade_stage_confirming",
};

const PHASE_DESC_KEYS: Record<ActivePhase, string> = {
  backing_up: "settings-hubsettings.upgrade_phase_desc_backing_up",
  switching: "settings-hubsettings.upgrade_phase_desc_switching",
  may_commit: "settings-hubsettings.upgrade_phase_desc_may_commit",
  confirming: "settings-hubsettings.upgrade_phase_desc_confirming",
};

function knownKey<K extends string>(table: Record<K, string>, value: string): string | undefined {
  return Object.hasOwn(table, value) ? table[value as K] : undefined;
}

function humanizeToken(raw: string): string {
  return raw.replaceAll("_", " ").trim();
}

function categoryLabel(category: string): string {
  const key = knownKey(CATEGORY_LABEL_KEYS, category);
  return key ? t(key) : t("settings-hubsettings.upgrade_category_other");
}

function checkSummary(code: string): string {
  const key = knownKey(CODE_SUMMARY_KEYS, code);
  return key ? t(key) : t("settings-hubsettings.upgrade_code_unknown");
}

function affectedText(affected?: readonly string[]): string | undefined {
  if (!affected?.length) return undefined;
  const seen = new Set<string>();
  const labels: string[] = [];
  for (const item of affected) {
    if (!item || seen.has(item)) continue;
    seen.add(item);
    const key = knownKey(AFFECTED_LABEL_KEYS, item);
    const label = key ? t(key) : humanizeToken(item);
    if (label) labels.push(label);
  }
  if (labels.length === 0) return undefined;
  return t("settings-hubsettings.upgrade_affected_label", {
    items: labels.join(t("settings-hubsettings.upgrade_list_separator")),
  });
}

function nextStepText(step?: string): string | undefined {
  if (!step) return undefined;
  const key = knownKey(NEXT_STEP_KEYS, step);
  return key ? t(key) : undefined;
}

function severityIcon(severity: HubUpgradeSeverity): { name: IconName; className: string } {
  switch (severity) {
    case "blocking":
      return { name: "alertCircle", className: "text-red" };
    case "warning":
      return { name: "warning", className: "text-orange" };
    default:
      return { name: "info", className: "text-ink-3" };
  }
}

function severityPillTone(severity: HubUpgradeSeverity): "red" | "orange" | undefined {
  if (severity === "blocking") return "red";
  if (severity === "warning") return "orange";
  return undefined;
}

function normalizeSeverity(raw: string): HubUpgradeSeverity {
  return Object.hasOwn(SEVERITY_LABEL_KEYS, raw) ? (raw as HubUpgradeSeverity) : "info";
}

function categoryRank(category: string): number {
  const index = CATEGORY_ORDER.indexOf(category as HubUpgradeCategory);
  return index >= 0 ? index : CATEGORY_ORDER.length;
}

/** Whether the optional controlled upgrade snapshot has any finding, risk, device detail or attempt to display. */
export function hasHubUpgradeDisplay(upgrade?: HubUpgradeStatus): boolean {
  return Boolean(
    upgrade && (
      upgrade.attempt
      || upgrade.risk
      || (upgrade.checks && upgrade.checks.length > 0)
      || (upgrade.affected_clients && upgrade.affected_clients.length > 0)
    ),
  );
}

/** Whether the Hub is fenced in recovery_blocked and cannot automatically roll back or apply updates. */
export function isRecoveryBlocked(upgrade?: HubUpgradeStatus): boolean {
  return upgrade?.attempt?.phase === "recovery_blocked";
}

/** Whether upgrade checks report that the initiating client itself will become incompatible after upgrading. */
export function hasInitiatingClientIncompatibility(upgrade?: HubUpgradeStatus): boolean {
  return (upgrade?.checks ?? []).some((check) => check.affected?.includes("initiating_client"));
}

/** Checks that block installing the selected candidate. */
export function blockingUpgradeChecks(upgrade?: HubUpgradeStatus): HubUpgradeCheck[] {
  return (upgrade?.checks ?? []).filter((check) => check.severity === "blocking");
}

/** Localized explanation when the Update / Apply backup action is gated by the controlled upgrade state.
 *  A client_compat_warning never disables manual updates; it triggers explicit confirmation instead. */
export function hubUpgradeGateReason(
  upgrade?: HubUpgradeStatus,
  options?: { backupRestore?: boolean },
): string | undefined {
  if (!upgrade) return undefined;
  if (isRecoveryBlocked(upgrade)) {
    return t("settings-hubsettings.upgrade_gate_recovery_blocked");
  }
  if (upgrade.attempt) {
    return t("settings-hubsettings.upgrade_gate_in_progress");
  }
  if (!options?.backupRestore) {
    if (isClientCompatWarning(upgrade)) return undefined;
    const blocking = blockingUpgradeChecks(upgrade).length;
    if (blocking > 0) {
      return t("settings-hubsettings.upgrade_gate_blocking", { count: blocking });
    }
    if (isHardBlockedUpgrade(upgrade)) {
      return t("settings-hubsettings.upgrade_gate_hard_block");
    }
  }
  return undefined;
}

export interface UpgradeCheckGroup {
  severity: HubUpgradeSeverity;
  checks: HubUpgradeCheck[];
}

/** Groups findings by severity (blocking -> warning -> info) and orders each tier by canonical category. */
export function groupUpgradeChecks(checks?: readonly HubUpgradeCheck[]): UpgradeCheckGroup[] {
  if (!checks?.length) return [];
  const buckets: Record<HubUpgradeSeverity, { check: HubUpgradeCheck; index: number }[]> = {
    blocking: [],
    warning: [],
    info: [],
  };
  checks.forEach((check, index) => {
    buckets[normalizeSeverity(check.severity)].push({ check, index });
  });
  return SEVERITY_ORDER
    .map((severity) => ({
      severity,
      checks: buckets[severity]
        .sort((a, b) => categoryRank(a.check.category) - categoryRank(b.check.category) || a.index - b.index)
        .map((entry) => entry.check),
    }))
    .filter((group) => group.checks.length > 0);
}

function StageMarker({ state }: { state: StageState }) {
  return (
    <span
      aria-hidden="true"
      className={cx(
        "relative grid size-5 shrink-0 place-items-center rounded-full",
        state === "done" && "bg-green-tint text-green",
        state === "active" && "bg-accent-tint",
      )}
    >
      {state === "done" ? (
        <Icon name="check" size={12} stroke={2.5} />
      ) : state === "active" ? (
        <Spinner />
      ) : (
        <span className="size-2.5 rounded-full border border-line-strong bg-inset" />
      )}
    </span>
  );
}

function AttemptStageStrip({ phase }: { phase: HubUpgradePhase }) {
  const activeIndex = ACTIVE_PHASES.indexOf(phase as ActivePhase);
  if (activeIndex < 0) return null;
  return (
    <ol role="list" aria-label={t("settings-hubsettings.upgrade_stages")} className="mt-2.5 flex">
      {ACTIVE_PHASES.map((stage, i) => {
        const state: StageState = i < activeIndex ? "done" : i === activeIndex ? "active" : "pending";
        return (
          <li
            key={stage}
            data-upgrade-stage={stage}
            data-state={state}
            aria-current={state === "active" ? "step" : undefined}
            className="flex min-w-0 flex-1 flex-col items-center gap-1 text-center"
          >
            <div aria-hidden="true" className="flex w-full items-center">
              <span className={cx("h-px flex-1", i > 0 && (i <= activeIndex ? "bg-green/60" : "bg-line-strong"))} />
              <StageMarker state={state} />
              <span className={cx("h-px flex-1", i < ACTIVE_PHASES.length - 1 && (i < activeIndex ? "bg-green/60" : "bg-line-strong"))} />
            </div>
            <span
              className={cx(
                "max-w-full px-0.5 text-submeta leading-tight break-words",
                state === "active" ? "font-semibold text-accent-ink" : state === "done" ? "text-ink-2" : "text-ink-3",
              )}
            >
              {t(STAGE_LABEL_KEYS[stage])}
              {state !== "active" && (
                <span className="sr-only">
                  {" · "}
                  {t(state === "done" ? "settings-hubsettings.pipeline_done" : "settings-hubsettings.pipeline_pending")}
                </span>
              )}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

function UpgradeAttemptCard({ attempt }: { attempt: HubUpgradeAttempt }) {
  const phase = attempt.phase;
  if (phase === "recovery_blocked") {
    const recoveryStep = nextStepText(attempt.next_step ?? "inspect_local_recovery")
      ?? t("settings-hubsettings.upgrade_next_step_inspect_local_recovery");
    return (
      <div
        role="alert"
        data-upgrade-attempt="recovery_blocked"
        className="flex items-start gap-2.5 rounded-control bg-danger-wash px-3 py-2.5 text-ink"
      >
        <Icon name="shieldAlert" size={15} className="mt-0.5 shrink-0 text-red" />
        <div className="min-w-0 flex-1 space-y-1.5">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="min-w-0 text-meta font-semibold leading-snug break-words text-ink">
              {t("settings-hubsettings.upgrade_recovery_blocked_title")}
            </span>
            <Pill tone="red" size="sm">{t("settings-hubsettings.upgrade_phase_recovery_blocked")}</Pill>
          </div>
          <p className="text-label leading-relaxed break-words text-ink-2">
            {t("settings-hubsettings.upgrade_recovery_blocked_body")}
          </p>
          <p className="text-label font-medium leading-relaxed break-words text-ink">
            {t("settings-hubsettings.upgrade_next_step_label", { step: recoveryStep })}
          </p>
        </div>
      </div>
    );
  }

  const phaseKey = knownKey(PHASE_LABEL_KEYS, phase);
  const phaseLabel = phaseKey ? t(phaseKey) : humanizeToken(phase) || t("settings-hubsettings.upgrade_controlled_title");
  const descKey = knownKey(PHASE_DESC_KEYS, phase);
  const percent = attempt.percent !== undefined && Number.isFinite(attempt.percent)
    ? Math.min(100, Math.max(0, Math.round(attempt.percent)))
    : undefined;
  const step = nextStepText(attempt.next_step);

  return (
    <div
      role="status"
      data-upgrade-attempt={phase}
      className="rounded-control bg-inset p-3 text-ink shadow-hairline"
    >
      <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
        <span className="text-meta font-semibold text-ink">
          {t("settings-hubsettings.upgrade_controlled_title")}
        </span>
        <Pill tone={phase === "may_commit" ? "orange" : "accent"} size="sm">{phaseLabel}</Pill>
      </div>
      <AttemptStageStrip phase={phase} />
      {descKey && (
        <p className="mt-2.5 text-label leading-relaxed break-words text-ink-2">
          {t(descKey)}
        </p>
      )}
      {percent !== undefined && (
        <div className="mt-2 space-y-1">
          <div className="flex items-baseline justify-between gap-2 text-submeta text-ink-2">
            <span>{phaseLabel}</span>
            <span className="shrink-0 tabular-nums">{formatNumber(percent / 100, { style: "percent" })}</span>
          </div>
          <div
            role="progressbar"
            aria-label={phaseLabel}
            aria-valuenow={percent}
            aria-valuemin={0}
            aria-valuemax={100}
            className="h-1 overflow-hidden rounded-full bg-line-strong"
          >
            <div className="h-full rounded-full bg-accent transition-[width] duration-200" style={{ width: `${percent}%` }} />
          </div>
        </div>
      )}
      {phase === "may_commit" && (
        <p className="mt-2 flex items-start gap-1.5 text-submeta leading-snug text-orange">
          <Icon name="info" size={13} className="mt-0.5 shrink-0" />
          <span className="min-w-0 break-words">{t("settings-hubsettings.upgrade_may_commit_caution")}</span>
        </p>
      )}
      {step && (
        <p className="mt-2 text-submeta leading-snug break-words text-ink-2">
          {t("settings-hubsettings.upgrade_next_step_label", { step })}
        </p>
      )}
    </div>
  );
}

function UpgradeChecksList({ groups }: { groups: readonly UpgradeCheckGroup[] }) {
  return (
    <div className="space-y-3" data-upgrade-checks="">
      <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
        <h3 className="text-meta font-semibold text-ink">{t("settings-hubsettings.upgrade_checks_title")}</h3>
        <div className="flex flex-wrap items-center gap-1">
          {groups.map((group) => (
            <Pill key={group.severity} tone={severityPillTone(group.severity)} size="sm">
              {t(SEVERITY_COUNT_KEYS[group.severity], { count: group.checks.length })}
            </Pill>
          ))}
        </div>
      </div>
      <div className="space-y-2.5">
        {groups.map((group) => {
          const icon = severityIcon(group.severity);
          const surface = group.severity === "blocking"
            ? "bg-danger-wash text-ink"
            : group.severity === "warning"
              ? "bg-orange-tint text-ink"
              : "bg-inset text-ink shadow-hairline";
          return (
            <div key={group.severity} data-upgrade-severity-group={group.severity} className="space-y-1.5">
              <div className="flex items-center gap-1.5 text-submeta font-medium text-ink-2">
                <Icon name={icon.name} size={13} className={cx("shrink-0", icon.className)} />
                <span>{t(SEVERITY_HEADING_KEYS[group.severity])}</span>
              </div>
              <ul role="list" className="space-y-1.5">
                {group.checks.map((check, index) => {
                  const affected = affectedText(check.affected);
                  const step = nextStepText(check.next_step);
                  return (
                    <li
                      key={`${group.severity}:${check.category}:${check.code}:${index}`}
                      data-upgrade-severity={group.severity}
                      data-upgrade-category={check.category}
                      className={cx("rounded-control px-3 py-2.5", surface)}
                    >
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Pill size="sm">{categoryLabel(check.category)}</Pill>
                        <Pill tone={severityPillTone(group.severity)} size="sm">
                          {t(SEVERITY_LABEL_KEYS[group.severity])}
                        </Pill>
                      </div>
                      <p className="mt-1.5 text-label font-medium leading-snug break-words text-ink">
                        {checkSummary(check.code)}
                      </p>
                      {affected && (
                        <p className="mt-1 text-submeta leading-snug break-words text-ink-2">
                          {affected}
                        </p>
                      )}
                      {step && (
                        <p className="mt-1 text-submeta leading-snug break-words text-ink-2">
                          {t("settings-hubsettings.upgrade_next_step_label", { step })}
                        </p>
                      )}
                    </li>
                  );
                })}
              </ul>
            </div>
          );
        })}
      </div>
    </div>
  );
}

function platformDisplay(raw?: string): { label: string; icon: IconName } {
  const key = (raw ?? "").trim().toLowerCase();
  switch (key) {
    case "ios":
    case "ios-app":
    case "ipados":
      return { label: key === "ipados" ? "iPadOS" : "iOS", icon: "phone" };
    case "macos":
    case "mac":
      return { label: "macOS", icon: "monitor" };
    case "android":
      return { label: "Android", icon: "phone" };
    case "harmony":
    case "harmonyos":
      return { label: "HarmonyOS", icon: "phone" };
    case "watchos":
    case "watch":
      return { label: "watchOS", icon: "watch" };
    case "visionos":
      return { label: "visionOS", icon: "monitor" };
    case "web":
      return { label: "Web", icon: "web" };
    default:
      return { label: raw?.trim() || t("settings-hubsettings.upgrade_client_unknown_platform"), icon: "phone" };
  }
}

function clientVersionText(client: HubUpgradeClient): string {
  const version = client.version?.trim();
  const build = client.build?.trim();
  if (version && build && !version.includes(build)) return `${version} (${build})`;
  return version || (build ? `#${build}` : t("settings-hubsettings.unknown"));
}

function clientStatusText(client: HubUpgradeClient): string {
  if (client.online) return t("settings-hubsettings.upgrade_client_online");
  const seen = client.last_seen?.trim();
  if (seen && !Number.isNaN(Date.parse(seen))) {
    return t("settings-hubsettings.upgrade_client_offline_seen", { ago: ago(seen) });
  }
  return t("settings-hubsettings.upgrade_client_offline");
}

function AffectedClientRow({ client }: { client: HubUpgradeClient }) {
  const platform = platformDisplay(client.platform);
  const name = client.name?.trim() || platform.label;
  const showPlatform = Boolean(client.name?.trim() && platform.label);
  const version = clientVersionText(client);
  const statusText = clientStatusText(client);
  return (
    <li
      data-affected-client=""
      data-client-online={client.online ? "true" : "false"}
      data-client-collapsed={client.collapsed ? "true" : "false"}
      className="flex flex-col gap-1.5 px-3 py-2.5 sm:flex-row sm:items-center sm:justify-between sm:gap-3"
    >
      <div className="flex min-w-0 items-center gap-2.5">
        <span
          aria-hidden="true"
          className={cx(
            "grid size-7 shrink-0 place-items-center rounded-control",
            client.online ? "bg-green-tint text-green" : "bg-surface text-ink-3 shadow-hairline",
          )}
        >
          <Icon name={platform.icon} size={14} />
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
            <span className="min-w-0 truncate text-label font-medium text-ink">{name}</span>
            {showPlatform && <span className="shrink-0 text-submeta text-ink-3">· {platform.label}</span>}
            {client.previously_incompatible && (
              <Pill size="sm">{t("settings-hubsettings.upgrade_client_previously_incompatible")}</Pill>
            )}
          </div>
          <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-submeta text-ink-2">
            <span className="font-mono tabular-nums">{version}</span>
          </div>
        </div>
      </div>
      <div className="flex shrink-0 items-center gap-1.5 pl-9 sm:pl-0">
        <span
          aria-hidden="true"
          className={cx("size-1.5 shrink-0 rounded-full", client.online ? "bg-green" : "bg-ink-3/60")}
        />
        <span className={cx("text-submeta whitespace-nowrap", client.online ? "font-medium text-green" : "text-ink-3")}>
          {statusText}
        </span>
      </div>
    </li>
  );
}

/** Displays affected apps with online devices first and long-offline entries collapsed by default. */
export function AffectedClientsList({
  clients,
  newlyCount,
  previouslyCount,
}: {
  clients?: readonly HubUpgradeClient[];
  newlyCount?: number;
  previouslyCount?: number;
}) {
  const [showCollapsed, setShowCollapsed] = useState(false);
  const { primary, collapsed } = sortAffectedClients(clients);
  if (primary.length === 0 && collapsed.length === 0) {
    const total = (newlyCount ?? 0) + (previouslyCount ?? 0);
    if (total <= 0) return null;
    return (
      <p data-affected-clients-summary="" className="rounded-control bg-inset px-3 py-2 text-label leading-relaxed text-ink-2 shadow-hairline">
        {t("settings-hubsettings.upgrade_clients_summary_count", { count: total })}
      </p>
    );
  }
  return (
    <div data-affected-clients="" className="space-y-2">
      {primary.length > 0 && (
        <ul role="list" className="divide-y divide-line overflow-hidden rounded-control bg-inset shadow-hairline">
          {primary.map((client, index) => (
            <AffectedClientRow key={`${client.name ?? ""}:${client.platform ?? ""}:${client.version ?? ""}:${index}`} client={client} />
          ))}
        </ul>
      )}
      {collapsed.length > 0 && (
        <div data-affected-clients-collapsed="" className="space-y-1.5">
          <button
            type="button"
            aria-expanded={showCollapsed}
            onClick={() => setShowCollapsed((open) => !open)}
            className="flex min-h-8 w-full items-center justify-between gap-2 rounded-control bg-inset px-3 py-1.5 text-left text-submeta font-medium text-ink-2 shadow-hairline transition-colors hover:bg-hover focus-visible:outline-2 focus-visible:outline-accent motion-reduce:transition-none pointer-coarse:min-h-11"
          >
            <span className="min-w-0 break-words">
              {t(showCollapsed ? "settings-hubsettings.upgrade_clients_hide_older" : "settings-hubsettings.upgrade_clients_show_older", {
                count: collapsed.length,
              })}
            </span>
            <Icon
              name="chevron"
              size={12}
              className={cx("shrink-0 text-ink-3 transition-transform duration-150 motion-reduce:transition-none", showCollapsed && "rotate-180")}
            />
          </button>
          {showCollapsed && (
            <ul role="list" className="divide-y divide-line overflow-hidden rounded-control bg-inset shadow-hairline">
              {collapsed.map((client, index) => (
                <AffectedClientRow key={`collapsed:${client.name ?? ""}:${client.platform ?? ""}:${client.version ?? ""}:${index}`} client={client} />
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  );
}

function ClientCompatWarningCard({ upgrade, autoPaused }: { upgrade: HubUpgradeStatus; autoPaused?: boolean }) {
  const hasClients = Boolean(upgrade.affected_clients?.length);
  const totalCount = (upgrade.newly_incompatible_count ?? 0) + (upgrade.previously_incompatible_count ?? 0);
  return (
    <div
      role="status"
      data-upgrade-client-warning=""
      className="space-y-2.5 rounded-control bg-orange-tint px-3 py-2.5 text-ink"
    >
      <div className="flex items-start gap-2.5">
        <Icon name="warning" size={15} className="mt-0.5 shrink-0 text-orange" />
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="min-w-0 text-meta font-semibold leading-snug break-words text-ink">
              {t(autoPaused ? "settings-hubsettings.upgrade_auto_paused_title" : "settings-hubsettings.upgrade_client_warning_title")}
            </span>
            <Pill tone="orange" size="sm">
              {t(autoPaused ? "settings-hubsettings.upgrade_auto_paused_badge" : "settings-hubsettings.upgrade_severity_warning")}
            </Pill>
          </div>
          <p className="text-label leading-relaxed break-words text-ink-2">
            {t(autoPaused ? "settings-hubsettings.upgrade_auto_paused_body" : "settings-hubsettings.upgrade_client_warning_body")}
          </p>
        </div>
      </div>
      {(hasClients || totalCount > 0) && (
        <AffectedClientsList
          clients={upgrade.affected_clients}
          newlyCount={upgrade.newly_incompatible_count}
          previouslyCount={upgrade.previously_incompatible_count}
        />
      )}
    </div>
  );
}

/** Explicit confirmation dialog for client_compat_warning upgrades (never used for hard_block). */
export function ClientCompatConfirmDialog({
  open,
  upgrade,
  canConfirm,
  loadingDetails,
  starting,
  notice,
  onClose,
  onRefresh,
  onConfirm,
}: {
  open: boolean;
  upgrade?: HubUpgradeStatus;
  canConfirm: boolean;
  loadingDetails?: boolean;
  starting?: boolean;
  notice?: string;
  onClose: () => void;
  onRefresh: () => void;
  onConfirm: () => void;
}) {
  const selfLockout = hasInitiatingClientIncompatibility(upgrade);
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t("settings-hubsettings.upgrade_confirm_clients_title")}
      width={480}
      footer={
        <>
          <Button tone="secondary" className="whitespace-nowrap pointer-coarse:min-h-11" disabled={starting} onClick={onClose}>
            {t("settings-hubsettings.upgrade_confirm_update_apps_first")}
          </Button>
          <Button
            tone="danger"
            className="whitespace-nowrap pointer-coarse:min-h-11"
            busy={starting}
            disabled={starting || loadingDetails || !canConfirm}
            onClick={onConfirm}
          >
            {t("settings-hubsettings.upgrade_confirm_proceed")}
          </Button>
        </>
      }
    >
      <div data-upgrade-client-confirm="" className="space-y-3">
        {selfLockout && (
          <div
            role="alert"
            data-upgrade-self-lockout=""
            className="flex items-start gap-2.5 rounded-control bg-danger-wash px-3 py-2.5 text-ink"
          >
            <Icon name="shieldAlert" size={15} className="mt-0.5 shrink-0 text-red" />
            <div className="min-w-0 flex-1 space-y-1">
              <p className="text-meta font-semibold leading-snug break-words text-red">
                {t("settings-hubsettings.upgrade_confirm_self_lockout_title")}
              </p>
              <p className="text-label leading-relaxed break-words text-ink">
                {t("settings-hubsettings.upgrade_confirm_self_lockout_body")}
              </p>
            </div>
          </div>
        )}
        <div className="flex items-start gap-2.5 rounded-control bg-orange-tint px-3 py-2.5">
          <Icon name="warning" size={15} className="mt-0.5 shrink-0 text-orange" />
          <p className="min-w-0 flex-1 text-label leading-relaxed break-words text-ink-2">
            {t("settings-hubsettings.upgrade_confirm_clients_lead")}
          </p>
        </div>
        {notice && (
          <p role="alert" data-upgrade-confirm-notice="" className="rounded-control bg-danger-wash px-3 py-2 text-label leading-snug break-words text-ink">
            {notice}
          </p>
        )}
        {loadingDetails ? (
          <div role="status" className="flex items-center gap-2 rounded-control bg-inset px-3 py-3 text-label text-ink-2 shadow-hairline">
            <Spinner />
            <span>{t("settings-hubsettings.upgrade_confirm_loading_details")}</span>
          </div>
        ) : (
          <AffectedClientsList
            clients={upgrade?.affected_clients}
            newlyCount={upgrade?.newly_incompatible_count}
            previouslyCount={upgrade?.previously_incompatible_count}
          />
        )}
        {!loadingDetails && !canConfirm && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-control bg-inset px-3 py-2 shadow-hairline">
            <span className="min-w-0 flex-1 text-submeta leading-snug text-ink-2">
              {t("settings-hubsettings.upgrade_confirm_token_missing")}
            </span>
            <Button tone="quiet" size="sm" icon="retry" className="whitespace-nowrap pointer-coarse:min-h-11" onClick={onRefresh}>
              {t("settings-hubsettings.retry")}
            </Button>
          </div>
        )}
        <p className="text-label leading-relaxed break-words text-ink-3">
          {t("settings-hubsettings.upgrade_confirm_clients_consequence")}
        </p>
      </div>
    </Dialog>
  );
}

/** Controlled upgrade status section inside Settings › Hub › Update. Returns null when there is nothing to show. */
export function HubUpgradeStatusPanel({ upgrade, autoPaused }: { upgrade?: HubUpgradeStatus; autoPaused?: boolean }) {
  if (!hasHubUpgradeDisplay(upgrade)) return null;
  const groups = groupUpgradeChecks(upgrade?.checks);
  const showClientWarning = !upgrade?.attempt && isClientCompatWarning(upgrade);
  return (
    <section
      aria-label={t("settings-hubsettings.upgrade_status_region")}
      data-upgrade-status=""
      className="space-y-3 px-4 py-3"
    >
      {upgrade?.attempt && <UpgradeAttemptCard attempt={upgrade.attempt} />}
      {showClientWarning && upgrade && <ClientCompatWarningCard upgrade={upgrade} autoPaused={autoPaused} />}
      {groups.length > 0 && <UpgradeChecksList groups={groups} />}
    </section>
  );
}
