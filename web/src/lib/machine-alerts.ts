// What is wrong with a computer, as the Machines page's chips and alert sheet say it (#8037, docs/web/web.md
// "Machines"): one alert per problem, worst first, from what the page already has (the machine list, its latest metric
// sample, the launcher health records). Thresholds are docs/server/machines.md "Alerts" (lib/machine-detail.ts
// `level`). A computer waiting to be confirmed, never connected, or whose assistant is offline keeps its own notice on
// the card and gets no alerts. Also the cards' order, the native MachineConcern's: pending, offline, critical,
// warning, needs you, version mismatch, then the rest in the hub's order. Pure: no requests, no React.
import { formatNumber, t } from "../i18n";
import { isPending, neverConnected } from "./add-computer";
import { stripAnsi } from "./ansi";
import { disconnectExpected } from "./machine-deploy";
import { bytesBin, level, memPercent, percent, type Level } from "./machine-detail";
import { classifyConnection } from "./node-health";
import type { Machine, MachineMetrics, MachineProblem } from "./types";

export type AlertKind = "offline" | "deploy_failed" | "processes" | "open_files" | "memory" | "disk" | "cpu" | "load" | "launcher" | "mismatch";
export type Severity = "critical" | "warning" | "info";

/** Why a computer is offline, in the words the sheet has a checklist for. */
export type OfflineReason = "auth" | "unreachable" | "timeout" | "version" | "node_service_down" | "link_offline" | "node_outdated" | "never_connected" | "unknown";

export interface MachineAlert {
  kind: AlertKind;
  severity: Severity;
  /** memory / disk / cpu: percent; load: load per core. */
  value?: number;
  /** offline: why. */
  reason?: OfflineReason;
  /** launcher: how many launchers fail on it. */
  count?: number;
  /** mismatch: a redeploy is under way. */
  busy?: boolean;
  /** mismatch: the new build is installed and waiting for active work to drain before restarting. */
  draining?: boolean;
  /** From the node's machine problems (#20496): processes / open files in use and their limit; for a disk, its bytes
   *  used and its size (free is limit − used) and its mount point. */
  used?: number;
  limit?: number;
  mount?: string;
  /** processes: the program holding the most ended processes it never cleaned up, and how many (50 or more). */
  culprit?: string;
  culpritCount?: number;
}

/** Per-protocol endpoint health on a multi-protocol managed channel. */
export interface EndpointHealthRecord {
  protocol: string;
  runtime?: string;
  launcher?: string;
  state: string;
  kind?: string;
  error?: string;
  model?: string;
  millis?: number;
  checked_at?: string;
}

/** A channel × computer health record (GET /api/v1/execution/health or GET /api/v1/launchers/health). */
export interface LauncherHealthRecord {
  machine: string;
  launcher: string;
  channel?: string;
  channel_kind?: "native" | "managed" | "external_shell" | string;
  agent?: string;
  /** ok | not_logged_in | failing | repairing | blocked */
  state: string;
  kind?: string;
  error?: string;
  checked_at?: string;
  fails?: number;
  resets_at?: string;
  limit_models?: string[];
  limit_resets?: Record<string, string>;
  blocked_reason?: string;
  source?: string;
  endpoints?: EndpointHealthRecord[];
}

/** Failure validity window matching hub HealthStale (server/internal/assistant/models/launcher_health.go). */
export const LAUNCHER_HEALTH_STALE_MS = 6 * 60 * 60 * 1000;
const LAUNCHER_HEALTH_LIMIT_MAX_MS = 8 * 24 * 60 * 60 * 1000;

type HealthExpiryFields = Pick<
  LauncherHealthRecord,
  "state" | "kind" | "agent" | "launcher" | "checked_at" | "resets_at" | "limit_resets"
>;

const isAgyQuotaRecord = (r: Partial<HealthExpiryFields>): boolean =>
  r.kind === "usage_limit" && (r.agent === "agy" || r.launcher === "agy");

/** True when a failing/repairing/blocked record has passed its validity window (6h HealthStale, or its usage-limit reset).
 *  Always false for ok, not_logged_in, active AGY quota limits, future usage-limit resets, or records without checked_at. */
export function launcherHealthStale(r: Partial<HealthExpiryFields>, now = Date.now()): boolean {
  if (!r.state || r.state === "ok" || r.state === "not_logged_in") return false;
  if (isAgyQuotaRecord(r)) return false;
  const checkedMs = r.checked_at ? Date.parse(r.checked_at) : Number.NaN;
  if (r.kind === "usage_limit" && r.resets_at) {
    const resetMs = Date.parse(r.resets_at);
    if (Number.isFinite(resetMs) && (!Number.isFinite(checkedMs) || resetMs - checkedMs <= LAUNCHER_HEALTH_LIMIT_MAX_MS)) {
      return now >= resetMs;
    }
  }
  if (r.kind === "usage_limit" && r.limit_resets) {
    for (const ts of Object.values(r.limit_resets)) {
      const resetMs = Date.parse(ts);
      if (Number.isFinite(resetMs) && now < resetMs && (!Number.isFinite(checkedMs) || resetMs - checkedMs <= LAUNCHER_HEALTH_LIMIT_MAX_MS)) {
        return false;
      }
    }
  }
  if (!Number.isFinite(checkedMs)) return false;
  return now - checkedMs >= LAUNCHER_HEALTH_STALE_MS;
}

/** A record that says the launcher/channel has an active fault on its computer now (strictly excludes not_logged_in and expired faults past HealthStale). */
export const launcherFailing = (
  r: Pick<LauncherHealthRecord, "state"> & Partial<Omit<HealthExpiryFields, "state">>,
): boolean => (r.state === "failing" || r.state === "blocked") && !launcherHealthStale(r);

/** A record for a native sign-in channel that is simply not signed in on this computer (neutral state, never an alert). */
export const launcherNotLoggedIn = (r: Pick<LauncherHealthRecord, "state">): boolean => r.state === "not_logged_in";

/** Stable key for deduplicating channel × computer health records. */
export const healthRecordKey = (r: Pick<LauncherHealthRecord, "machine" | "channel" | "launcher">): string =>
  `${r.machine}\u0000${r.channel || r.launcher}`;

/** A record's error text without terminal escapes or shell startup noise around it (an older hub keeps them). */
export const launcherErrorText = (r: Pick<LauncherHealthRecord, "error">): string => stripAnsi(r.error ?? "").trim();

/** A record's blocked reason without terminal escapes (an older hub keeps them). */
export const launcherBlockedReason = (r: Pick<LauncherHealthRecord, "blocked_reason">): string => stripAnsi(r.blocked_reason ?? "").trim();

export interface AlertInput {
  machine: Machine;
  metrics?: MachineMetrics;
  /** Launchers failing or blocked on it (launcherFailing). */
  launchers?: number;
  /** Its assistant is offline (several assistants): the card says that instead. */
  managerOffline?: boolean;
}

const SEVERITY_RANK: Record<Severity, number> = { critical: 0, warning: 1, info: 2 };
const KIND_RANK: Record<AlertKind, number> = { offline: 0, deploy_failed: 1, processes: 2, open_files: 3, memory: 4, disk: 5, cpu: 6, load: 7, launcher: 8, mismatch: 9 };
const CODES: OfflineReason[] = ["node_service_down", "link_offline", "never_connected", "node_outdated"];

const finite = (v: number | undefined): number | undefined => (typeof v === "number" && Number.isFinite(v) ? v : undefined);
const positive = (v: number | undefined): number | undefined => (finite(v) !== undefined && v! > 0 ? v : undefined);
const severity = (l: Level): Severity | null => (l === "critical" ? "critical" : l === "warning" ? "warning" : null);

/** The hub's error_code when it has one of ours, else what the error text says (lib/node-health.ts). */
export function offlineReason(m: Machine): OfflineReason {
  const code = CODES.find((c) => c === m.error_code);
  if (code) return code;
  return classifyConnection({ ...m, online: false })?.kind ?? "unknown";
}

/** Load per core as every screen writes it, one decimal (the apps' MetricFormat.perCore): 1.43 is "1.4". */
export const perCoreText = (perCore: number): string => perCore.toFixed(1);

/** Load per core in words: "1.4 per core" (the chip, the machine page's Load tile, the alert sheet). */
export const perCoreLabel = (perCore: number): string => t("lib-machine-alerts.per_core", { value: perCoreText(perCore) });

/** What load counts, in one sentence wherever load is shown (#12519; the apps' MachineCard.loadDefinition,
 *  docs/server/machines.md "What load counts"): the raw number alone read as a wrong one. */
export const loadDefinition = (): string => t("lib-machine-alerts.load_definition");

/** The latest memory, disk and CPU percents and the load per core; undefined for what was not measured. */
export function readings(machine: Machine, metrics: MachineMetrics | undefined): { memory?: number; disk?: number; cpu?: number; load?: number; cores?: number } {
  const latest = metrics?.latest;
  const memTotal = positive(latest?.mem_total) ?? positive(metrics?.system?.memory) ?? positive(machine.system?.memory);
  const cores = positive(metrics?.system?.cores) ?? positive(machine.system?.cores);
  const disk = positive(latest?.disk_total) && finite(latest?.disk_used) !== undefined ? (100 * latest!.disk_used!) / latest!.disk_total! : undefined;
  const load = cores && finite(latest?.load) !== undefined ? latest!.load! / cores : undefined;
  return { memory: memPercent(finite(latest?.mem_used), memTotal), disk, cpu: finite(latest?.cpu), load, cores };
}

/** The node's own word on how bad a machine problem is; null for a severity this page does not know. */
const problemSeverity = (p: MachineProblem): Severity | null => (p.severity === "critical" ? "critical" : p.severity === "warning" ? "warning" : null);

/** The alert for a machine problem the node reported (#20496); null for a kind or severity this page does not know. */
function problemAlert(p: MachineProblem): MachineAlert | null {
  const severity = problemSeverity(p);
  if (!severity || !(p.limit > 0) || !Number.isFinite(p.used)) return null;
  if (p.kind === "disk") return { kind: "disk", severity, used: p.used, limit: p.limit, ...(p.mount ? { mount: p.mount } : {}) };
  if (p.kind === "processes") return { kind: "processes", severity, used: p.used, limit: p.limit, ...(p.culprit ? { culprit: p.culprit, culpritCount: p.culprit_count } : {}) };
  if (p.kind === "open_files") return { kind: "open_files", severity, used: p.used, limit: p.limit };
  return null;
}

/** The worse of two alerts of a kind: the higher severity, then (a disk) the one with less free. */
function worse(a: MachineAlert, b: MachineAlert): MachineAlert {
  const r = SEVERITY_RANK[a.severity] - SEVERITY_RANK[b.severity];
  if (r !== 0) return r < 0 ? a : b;
  return (b.limit ?? 0) - (b.used ?? 0) < (a.limit ?? 0) - (a.used ?? 0) ? b : a;
}

/** Everything wrong with the computer, worst first (critical, warning, info; then offline, a failed deploy, processes
 *  and open files at their limit, memory, disk, CPU, load, launchers, the version). A disk the node reports nearly full
 *  (its own floor, per disk) takes the place of the percentage of all disks, which hides one full disk among large
 *  empty ones. */
export function machineAlerts({ machine: m, metrics, launchers = 0, managerOffline }: AlertInput): MachineAlert[] {
  if (isPending(m) || neverConnected(m) || managerOffline) return [];
  // lib/machine-deploy.ts's busy and expectedDisconnect, read here without machineDeployment: the page orders its cards by
  // these alerts on every push, and a card counts its deployment reads (MachinesCardMemo.test.tsx)
  const busy = !!(m.deploying || m.deploy_phase);
  const expectedDisconnect = disconnectExpected(m);
  const out: MachineAlert[] = [];
  const online = m.online && metrics?.online !== false;
  if (!m.online && !expectedDisconnect) out.push({ kind: "offline", severity: "critical", reason: offlineReason(m) });
  if (m.deploy_error && !busy) out.push({ kind: "deploy_failed", severity: "warning" });
  if (online) {
    const r = readings(m, metrics);
    const push = (kind: AlertKind, value: number | undefined, warn: number, crit: number) => {
      const s = severity(level(value, warn, crit));
      if (s) out.push({ kind, severity: s, value });
    };
    const problems = new Map<AlertKind, MachineAlert>();
    for (const p of metrics?.latest?.problems ?? []) {
      const a = problemAlert(p);
      if (a) problems.set(a.kind, problems.has(a.kind) ? worse(problems.get(a.kind)!, a) : a);
    }
    for (const kind of ["processes", "open_files"] as const) if (problems.has(kind)) out.push(problems.get(kind)!);
    push("memory", r.memory, 80, 90);
    if (problems.has("disk")) out.push(problems.get("disk")!);
    else push("disk", r.disk, 80, 90);
    push("cpu", r.cpu, 75, 90);
    push("load", r.load, 1, 2);
  }
  if (launchers > 0) out.push({ kind: "launcher", severity: "warning", count: launchers });
  if ((m.node_mismatch || busy) && !m.deploy_error) out.push({ kind: "mismatch", severity: "info", ...(busy ? { busy: true } : {}), ...(m.deploy_phase === "draining" ? { draining: true } : {}) });
  return out.sort((a, b) => SEVERITY_RANK[a.severity] - SEVERITY_RANK[b.severity] || KIND_RANK[a.kind] - KIND_RANK[b.kind]);
}

/** The chip's words: "Memory used · 95%", "High load · 1.4 per core", "Offline", "Launcher failing · 2". On a card
 *  (`card`), whose own notice already says why it is offline, the offline chip says what it opens: "Offline · What to
 *  check". */
export function alertLabel(a: MachineAlert, card = false): string {
  if (card && a.kind === "offline") return t("lib-machine-alerts.offline_check");
  const name = alertTitle(a);
  if (a.kind === "load" && a.value !== undefined) return t("lib-machine-alerts.with_value", { name, value: perCoreLabel(a.value) });
  if (a.kind === "disk" && a.limit !== undefined && a.used !== undefined) return t("lib-machine-alerts.with_value", { name, value: freeLabel(a.used, a.limit) });
  if ((a.kind === "processes" || a.kind === "open_files") && a.limit !== undefined) return t("lib-machine-alerts.with_value", { name, value: ofLimitLabel(a.used ?? 0, a.limit) });
  if (a.value !== undefined) return t("lib-machine-alerts.with_value", { name, value: percent(a.value) });
  if (a.kind === "launcher" && (a.count ?? 0) > 1) return t("lib-machine-alerts.with_value", { name, value: String(a.count) });
  return name;
}

/** A disk's free space in words: "1.2 GB free". */
export const freeLabel = (used: number, limit: number): string => t("lib-machine-alerts.free", { free: bytesBin(Math.max(0, limit - used)) });

/** A count against its limit: "2,666 of 2,666". */
export const ofLimitLabel = (used: number, limit: number): string => t("lib-machine-alerts.of_limit", { used: formatNumber(used), limit: formatNumber(limit) });

/** The alert's name alone ("Memory used"). */
export function alertTitle(a: Pick<MachineAlert, "kind" | "busy" | "draining">): string {
  switch (a.kind) {
    case "offline":
      return t("lib-machine-alerts.offline");
    case "deploy_failed":
      return t("lib-machine-alerts.deploy_failed");
    case "processes":
      return t("lib-machine-alerts.processes");
    case "open_files":
      return t("lib-machine-alerts.open_files");
    case "memory":
      return t("lib-machine-alerts.memory");
    case "disk":
      return t("lib-machine-alerts.disk");
    case "cpu":
      return t("lib-machine-alerts.cpu");
    case "load":
      return t("lib-machine-alerts.load");
    case "launcher":
      return t("lib-machine-alerts.launcher");
    case "mismatch":
      return a.draining ? t("lib-machine-alerts.waiting_restart") : a.busy ? t("lib-machine-alerts.updating") : t("lib-machine-alerts.mismatch");
  }
}

/** What a screen reader says before the chip's words. */
export function severityText(s: Severity): string {
  return s === "critical" ? t("lib-machine-alerts.severity_critical") : s === "warning" ? t("lib-machine-alerts.severity_warning") : t("lib-machine-alerts.severity_info");
}

/** The chip's words with the severity first, for a screen reader and the tooltip: "Critical: Memory used · 95%". */
export function alertSpoken(a: MachineAlert, card = false): string {
  return t("lib-machine-alerts.spoken", { severity: severityText(a.severity), label: alertLabel(a, card) });
}

/** The worst severity among the alerts, null for none. */
export function worst(alerts: readonly MachineAlert[]): Severity | null {
  return alerts.reduce<Severity | null>((w, a) => (w === null || SEVERITY_RANK[a.severity] < SEVERITY_RANK[w] ? a.severity : w), null);
}

// ── the cards' order ──

export type Concern = "pending" | "offline" | "critical" | "warning" | "needs_you" | "mismatch";
const CONCERN_RANK: Record<Concern, number> = { pending: 0, offline: 1, critical: 2, warning: 3, needs_you: 4, mismatch: 5 };

/** The native MachineConcern of a computer: what puts its card first; null for none. */
export function concernOf(m: Machine, alerts: readonly MachineAlert[], needsYou: number): Concern | null {
  if (isPending(m)) return "pending";
  if (!m.online) return "offline";
  const metric = worst(alerts.filter((a) => a.kind !== "offline" && a.kind !== "mismatch"));
  if (metric === "critical") return "critical";
  if (metric === "warning") return "warning";
  if (needsYou > 0) return "needs_you";
  if (m.node_mismatch || m.deploying || m.deploy_phase) return "mismatch";
  return null;
}

/** The computers with a concern first, the most pressing first; the same concern, and the rest, in the order given
 *  (the hub's), so a card moves only when what it shows changes. Returns `machines` itself when nothing moves. */
export function orderMachines<M extends Machine>(machines: readonly M[], concern: (m: M) => Concern | null): readonly M[] {
  const ranked = machines.map((m, i) => ({ m, i, r: (() => { const c = concern(m); return c ? CONCERN_RANK[c] : 99; })() }));
  ranked.sort((a, b) => a.r - b.r || a.i - b.i);
  return ranked.every((x, i) => x.i === i) ? machines : ranked.map((x) => x.m);
}

// ── builds ──

/** When a build was made, from its name's trailing `-YYYYMMDDHHMM` (UTC, scripts/deploy/deploy.sh); undefined for a
 *  name without one ("dev", "mock"). */
export function buildTime(version: string | undefined): number | undefined {
  const m = /-(\d{4})(\d{2})(\d{2})(\d{2})(\d{2})$/.exec(version ?? "");
  if (!m) return undefined;
  const at = Date.UTC(+m[1], +m[2] - 1, +m[3], +m[4], +m[5]);
  return Number.isFinite(at) ? at : undefined;
}

/** How much older (negative: newer) the node's build is than the hub's, in ms; undefined when either time is unknown. */
export function buildGap(hub: string | undefined, node: string | undefined): number | undefined {
  const h = buildTime(hub), n = buildTime(node);
  return h === undefined || n === undefined ? undefined : h - n;
}

/** "3 days", "5 hours", "12 minutes": a gap between builds, in its largest whole unit. */
export function gapText(ms: number): string {
  const min = Math.round(Math.abs(ms) / 60_000);
  if (min >= 1440) return t("lib-machine-alerts.gap_days", { count: Math.floor(min / 1440) });
  if (min >= 60) return t("lib-machine-alerts.gap_hours", { count: Math.floor(min / 60) });
  return t("lib-machine-alerts.gap_minutes", { count: Math.max(1, min) });
}
