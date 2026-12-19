/**
 * Pure TypeScript domain types, parsers, and tile aggregators for Unified Resources
 * (`Usage | Computers | Quotas`), aligned with iOS (`ResourcesSummary.swift`,
 * `UsageWindows.swift`) and Web (`lib/usage-windows.ts`).
 *
 * Zero ArkUI / `@kit.*` dependencies so every rule is unit-tested directly under Node.
 */

import { quotaAccountLabel, quotaAccountTitle } from './SubscriptionQuota';
import {
  buildResourcesTodayCurve,
  evaluateResourcesTodaySummary,
  parseUsageDaysResponse,
  parseUsageHoursResponse,
  parseUsageProjectsResponse
} from './TokenUsage';
import type {
  ResourcesTodayCurve,
  ResourcesTodaySummary,
  UsageDaysResponse,
  UsageHoursResponse,
  UsageProjectsResponse
} from './TokenUsage';

export type ResourcesSection = 'usage' | 'computers' | 'quotas';

export const FLEET_CPU_WARNING_PERCENT: number = 75;
export const FLEET_MEMORY_WARNING_PERCENT: number = 80;
export const FLEET_CRITICAL_PERCENT: number = 90;

const USAGE_WINDOW_SAMPLE_MAX_AGE_MS: number = 3 * 24 * 3600 * 1000;
const USAGE_WINDOW_WARN_PERCENT: number = 80;
const USAGE_WINDOW_OK_HEADROOM: number = 20;
const USAGE_WINDOW_DANGER_HEADROOM: number = 5;

function asObj(value: Object | null | undefined): Record<string, Object> | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  return value as Record<string, Object>;
}

function asText(value: Object | null | undefined, fallback: string = ''): string {
  if (typeof value === 'string') return value;
  if (typeof value === 'number' && Number.isFinite(value)) return String(value);
  return fallback;
}

function asNum(value: Object | null | undefined, fallback: number = 0): number {
  if (typeof value === 'number' && Number.isFinite(value)) return value;
  if (typeof value === 'string' && value.trim()) {
    const parsed = Number(value.trim());
    if (Number.isFinite(parsed)) return parsed;
  }
  return fallback;
}

function asBool(value: Object | null | undefined): boolean {
  return value === true;
}

export function parseResourcesSection(raw: string | null | undefined): ResourcesSection {
  const key = (raw || '').trim().toLowerCase();
  if (key === 'computers' || key === 'devices' || key === 'machines') return 'computers';
  if (key === 'quotas' || key === 'windows' || key === 'subscription' || key === 'subscriptions') return 'quotas';
  return 'usage';
}

export interface ResourcesFleetMachineInput {
  readonly id: string;
  readonly name: string;
  readonly online: boolean;
  readonly cpuPercent: number;
  readonly cores: number;
  readonly memoryUsedBytes: number;
  readonly memoryTotalBytes: number;
  readonly memoryPercent: number;
  readonly todayTokens: number;
  readonly platform?: string;
}

export type FleetMachineIssueKind = 'critical' | 'warning' | 'offline';

export interface ResourcesFleetException {
  readonly id: string;
  readonly name: string;
  readonly kind: FleetMachineIssueKind;
  readonly cpuPercent: number;
  readonly memoryPercent: number;
}

export interface ResourcesFleetSummary {
  readonly totalCount: number;
  readonly onlineCount: number;
  readonly offlineCount: number;
  readonly busyCount: number;
  readonly criticalCount: number;
  readonly anyCritical: boolean;
  readonly cpuPercent: number | null;
  readonly memoryPercent: number | null;
  readonly memoryUsedBytes: number;
  readonly memoryTotalBytes: number;
  readonly todayTokensTotal: number;
  readonly exceptions: ResourcesFleetException[];
}

export function parseMetricsMachines(raw: Object | null | undefined): ResourcesFleetMachineInput[] {
  const root = asObj(raw);
  if (!root) return [];
  const rawList = Array.isArray(root['cards'])
    ? (root['cards'] as Object[])
    : Array.isArray(root['machines'])
      ? (root['machines'] as Object[])
      : [];
  const out: ResourcesFleetMachineInput[] = [];
  for (const item of rawList) {
    const obj = asObj(item);
    if (!obj) continue;
    const id = asText(obj['id'] ?? obj['machine_id']).trim();
    if (!id) continue;
    const cpuObj = asObj(obj['cpu']);
    const memObj = asObj(obj['memory']);
    const usageObj = asObj(obj['usage']);
    const online = obj['online'] === false ? false : true;
    const cpuPercent = Math.max(0, Math.min(100, asNum(cpuObj?.['percent'] ?? obj['cpu_percent'], 0)));
    const cores = Math.max(1, Math.round(asNum(cpuObj?.['cores'] ?? obj['cores'], 1)));
    const memoryUsedBytes = Math.max(0, asNum(memObj?.['used'] ?? obj['memory_used'], 0));
    const memoryTotalBytes = Math.max(0, asNum(memObj?.['total'] ?? obj['memory_total'], 0));
    const rawMemPct = memObj?.['percent'] !== undefined
      ? asNum(memObj['percent'], 0)
      : (memoryTotalBytes > 0 ? (memoryUsedBytes / memoryTotalBytes) * 100 : asNum(obj['memory_percent'], 0));
    const memoryPercent = Math.max(0, Math.min(100, rawMemPct));
    const todayTokens = Math.max(0, asNum(usageObj?.['today'] ?? usageObj?.['tokens'] ?? obj['today_tokens'], 0));
    out.push({
      id,
      name: asText(obj['name'] ?? obj['title'], id).trim() || id,
      online,
      cpuPercent,
      cores,
      memoryUsedBytes,
      memoryTotalBytes,
      memoryPercent,
      todayTokens,
      platform: asText(obj['os'] ?? obj['platform'])
    });
  }
  return out;
}

function machineIssueRank(kind: FleetMachineIssueKind): number {
  if (kind === 'critical') return 0;
  if (kind === 'warning') return 1;
  return 2;
}

export function computeResourcesFleetSummary(machines: readonly ResourcesFleetMachineInput[]): ResourcesFleetSummary {
  const totalCount = machines.length;
  let onlineCount = 0;
  let offlineCount = 0;
  let busyCount = 0;
  let criticalCount = 0;
  let cpuWeightedSum = 0;
  let totalCores = 0;
  let memoryUsedBytes = 0;
  let memoryTotalBytes = 0;
  let memoryPercentSum = 0;
  let todayTokensTotal = 0;
  const exceptions: ResourcesFleetException[] = [];

  for (const m of machines) {
    todayTokensTotal += Math.max(0, m.todayTokens);
    if (!m.online) {
      offlineCount++;
      exceptions.push({
        id: m.id,
        name: m.name || m.id,
        kind: 'offline',
        cpuPercent: m.cpuPercent,
        memoryPercent: m.memoryPercent
      });
      continue;
    }
    onlineCount++;
    const cores = Math.max(1, m.cores);
    cpuWeightedSum += m.cpuPercent * cores;
    totalCores += cores;
    if (m.memoryTotalBytes > 0) {
      memoryUsedBytes += Math.max(0, m.memoryUsedBytes);
      memoryTotalBytes += m.memoryTotalBytes;
    }
    memoryPercentSum += Math.max(0, Math.min(100, m.memoryPercent));

    const isCritical = m.cpuPercent >= FLEET_CRITICAL_PERCENT || m.memoryPercent >= FLEET_CRITICAL_PERCENT;
    const isWarning = !isCritical && (m.cpuPercent >= FLEET_CPU_WARNING_PERCENT || m.memoryPercent >= FLEET_MEMORY_WARNING_PERCENT);
    if (isCritical) {
      criticalCount++;
      busyCount++;
      exceptions.push({
        id: m.id,
        name: m.name || m.id,
        kind: 'critical',
        cpuPercent: m.cpuPercent,
        memoryPercent: m.memoryPercent
      });
    } else if (isWarning) {
      busyCount++;
      exceptions.push({
        id: m.id,
        name: m.name || m.id,
        kind: 'warning',
        cpuPercent: m.cpuPercent,
        memoryPercent: m.memoryPercent
      });
    }
  }

  exceptions.sort((a: ResourcesFleetException, b: ResourcesFleetException) => {
    const rankDiff = machineIssueRank(a.kind) - machineIssueRank(b.kind);
    if (rankDiff !== 0) return rankDiff;
    const loadA = Math.max(a.cpuPercent, a.memoryPercent);
    const loadB = Math.max(b.cpuPercent, b.memoryPercent);
    if (loadB !== loadA) return loadB - loadA;
    return a.name.localeCompare(b.name);
  });

  const cpuPercent = onlineCount > 0 && totalCores > 0
    ? Math.max(0, Math.min(100, cpuWeightedSum / totalCores))
    : null;
  const memoryPercent = onlineCount > 0
    ? (memoryTotalBytes > 0
      ? Math.max(0, Math.min(100, (memoryUsedBytes / memoryTotalBytes) * 100))
      : Math.max(0, Math.min(100, memoryPercentSum / onlineCount)))
    : null;

  return {
    totalCount,
    onlineCount,
    offlineCount,
    busyCount,
    criticalCount,
    anyCritical: criticalCount > 0,
    cpuPercent,
    memoryPercent,
    memoryUsedBytes,
    memoryTotalBytes,
    todayTokensTotal,
    exceptions
  };
}

export interface ResourcesQuotaWindowInput {
  readonly label: string;
  readonly windowMinutes: number;
  readonly usedPercent: number;
  readonly resetsAtMs: number | null;
  readonly model: string;
  readonly protectPercent: number | null;
}

export interface ResourcesQuotaAccountInput {
  readonly id: string;
  readonly provider: string;
  readonly name: string;
  readonly plan: string;
  readonly accountLabel?: string;
  readonly windows: ResourcesQuotaWindowInput[];
  readonly sampledAtMs: number | null;
  readonly stale: boolean;
  readonly staleAtMs: number | null;
  readonly problem: string;
}

export type QuotaTileTone = 'calm' | 'caution' | 'danger';
export type QuotaResetKind = 'none' | 'soon' | 'mins' | 'clock' | 'hours' | 'days';

export interface ResourcesQuotaTileSummary {
  readonly accountId: string;
  readonly provider: string;
  readonly accountName: string;
  readonly accountLabel: string;
  readonly windowLabel: string;
  readonly model: string;
  readonly usedPercent: number;
  readonly remainingPercent: number;
  readonly headroomPercent: number;
  readonly protectPercent: number | null;
  readonly stale: boolean;
  readonly problem: string;
  readonly tone: QuotaTileTone;
  readonly resetsAtMs: number | null;
  readonly resetKind: QuotaResetKind;
  readonly resetPrimaryArg: number;
  readonly resetSecondaryArg: number;
  readonly resetClockText: string;
  readonly accountCount: number;
}

function parseWindowMinutesFromLabel(label: string, fallbackMinutes: number): number {
  const m = /^([\d.]+)\s*([mhdw])$/.exec(label.trim().toLowerCase());
  if (m) {
    const n = Number(m[1]);
    if (Number.isFinite(n) && n > 0) {
      const mult = m[2] === 'm' ? 1 : m[2] === 'h' ? 60 : m[2] === 'd' ? 1440 : 10080;
      return Math.round(n * mult);
    }
  }
  return Math.max(0, Math.round(fallbackMinutes));
}

function parseIsoTimeMs(raw: Object | null | undefined): number | null {
  const text = asText(raw).trim();
  if (!text) return null;
  const ms = Date.parse(text);
  return Number.isFinite(ms) ? ms : null;
}

export function parseResourcesQuotaAccounts(raw: Object | null | undefined): ResourcesQuotaAccountInput[] {
  const root = asObj(raw);
  if (!root || !Array.isArray(root['accounts'])) return [];
  const out: ResourcesQuotaAccountInput[] = [];
  for (const item of root['accounts'] as Object[]) {
    const obj = asObj(item);
    if (!obj) continue;
    const rawWindows = Array.isArray(obj['windows']) ? (obj['windows'] as Object[]) : [];
    const windows: ResourcesQuotaWindowInput[] = [];
    for (const rw of rawWindows) {
      const w = asObj(rw);
      if (!w) continue;
      const label = asText(w['label']).trim();
      const rawProtect = w['protect_percent'];
      let protectPercent: number | null = null;
      if (typeof rawProtect === 'number' && Number.isFinite(rawProtect) && rawProtect >= 0 && rawProtect <= 100) {
        protectPercent = rawProtect;
      }
      windows.push({
        label,
        windowMinutes: parseWindowMinutesFromLabel(label, asNum(w['window_minutes'], 0)),
        usedPercent: Math.max(0, Math.min(100, asNum(w['used_percent'], 0))),
        resetsAtMs: parseIsoTimeMs(w['resets_at']),
        model: asText(w['model']).trim(),
        protectPercent
      });
    }
    out.push({
      id: asText(obj['id']).trim(),
      provider: asText(obj['provider']).trim().toLowerCase(),
      name: asText(obj['name']).trim(),
      plan: asText(obj['plan']).trim(),
      accountLabel: quotaAccountLabel(obj['account_label']),
      windows,
      sampledAtMs: parseIsoTimeMs(obj['sampled_at']),
      stale: asBool(obj['stale']),
      staleAtMs: parseIsoTimeMs(obj['stale_at']),
      problem: asText(obj['problem']).trim()
    });
  }
  return out;
}

interface EvaluatedWindowTightness {
  readonly window: ResourcesQuotaWindowInput;
  readonly pool: string;
  readonly headroom: number;
  readonly remaining: number;
  readonly paused: boolean;
  readonly index: number;
}

function evaluateTightness(w: ResourcesQuotaWindowInput, index: number): EvaluatedWindowTightness {
  const roundPct = (v: number): number => Math.round(v * 1_000_000) / 1_000_000;
  const remaining = roundPct(Math.max(0, Math.min(100, 100 - w.usedPercent)));
  const reserve = w.protectPercent !== null ? roundPct(100 - w.protectPercent) : 0;
  const headroom = roundPct(remaining - reserve);
  return {
    window: w,
    pool: w.model.trim().toLowerCase(),
    headroom,
    remaining,
    paused: w.protectPercent !== null && headroom <= 0,
    index
  };
}

function isTighterWindow(candidate: EvaluatedWindowTightness, current: EvaluatedWindowTightness): boolean {
  if (candidate.headroom !== current.headroom) return candidate.headroom < current.headroom;
  if (candidate.remaining !== current.remaining) return candidate.remaining < current.remaining;
  return candidate.paused && !current.paused;
}

function isLooserWindow(candidate: EvaluatedWindowTightness, current: EvaluatedWindowTightness): boolean {
  if (candidate.headroom !== current.headroom) return candidate.headroom > current.headroom;
  if (candidate.remaining !== current.remaining) return candidate.remaining > current.remaining;
  return !candidate.paused && current.paused;
}

function pickTightestWindowForAccount(windows: readonly ResourcesQuotaWindowInput[]): EvaluatedWindowTightness | null {
  if (!windows.length) return null;
  const pools = new Map<string, EvaluatedWindowTightness>();
  for (let i = 0; i < windows.length; i++) {
    const candidate = evaluateTightness(windows[i], i);
    const existing = pools.get(candidate.pool);
    if (!existing || isTighterWindow(candidate, existing)) {
      pools.set(candidate.pool, candidate);
    }
  }
  const plan = pools.get('');
  if (plan) return plan;
  let best: EvaluatedWindowTightness | null = null;
  pools.forEach((entry: EvaluatedWindowTightness) => {
    if (!best || isLooserWindow(entry, best) || (!isLooserWindow(best, entry) && entry.index < best.index)) {
      best = entry;
    }
  });
  return best;
}

function computeResetBreakdown(
  resetsAtMs: number | null,
  nowMs: number
): { kind: QuotaResetKind; primary: number; secondary: number; clockText: string } {
  if (resetsAtMs === null || !Number.isFinite(resetsAtMs)) {
    return { kind: 'none', primary: 0, secondary: 0, clockText: '' };
  }
  const diffSecs = (resetsAtMs - nowMs) / 1000;
  if (diffSecs <= 0) {
    return { kind: 'soon', primary: 0, secondary: 0, clockText: '' };
  }
  const mins = Math.ceil(diffSecs / 60);
  if (mins < 60) {
    return { kind: 'mins', primary: mins, secondary: 0, clockText: '' };
  }
  const resetDate = new Date(resetsAtMs);
  const nowDate = new Date(nowMs);
  const sameDay =
    resetDate.getFullYear() === nowDate.getFullYear() &&
    resetDate.getMonth() === nowDate.getMonth() &&
    resetDate.getDate() === nowDate.getDate();
  if (sameDay) {
    const hh = String(resetDate.getHours()).padStart(2, '0');
    const mm = String(resetDate.getMinutes()).padStart(2, '0');
    return { kind: 'clock', primary: 0, secondary: 0, clockText: hh + ':' + mm };
  }
  const hours = Math.floor(mins / 60);
  const days = Math.floor(hours / 24);
  if (days > 0) {
    return { kind: 'days', primary: days, secondary: hours % 24, clockText: '' };
  }
  return { kind: 'hours', primary: hours, secondary: 0, clockText: '' };
}

/**
 * Selects the single tightest live subscription quota across accounts (`ResourcesQuotaTile.tightest` in iOS).
 */
export function selectTightestQuotaSummary(
  accounts: readonly ResourcesQuotaAccountInput[],
  nowMs: number = Date.now()
): ResourcesQuotaTileSummary | null {
  interface Candidate {
    account: ResourcesQuotaAccountInput;
    stale: boolean;
    tightness: EvaluatedWindowTightness;
    order: number;
  }
  const liveCandidates: Candidate[] = [];
  for (let i = 0; i < accounts.length; i++) {
    const a = accounts[i];
    if (a.sampledAtMs !== null && a.sampledAtMs > 946684800000 && nowMs - a.sampledAtMs > USAGE_WINDOW_SAMPLE_MAX_AGE_MS) {
      continue;
    }
    const activeWindows = a.windows.filter((w: ResourcesQuotaWindowInput) => w.resetsAtMs === null || w.resetsAtMs > nowMs);
    if (!activeWindows.length) continue;
    const tightest = pickTightestWindowForAccount(activeWindows);
    if (!tightest) continue;
    const isStale = a.stale || (a.staleAtMs !== null && nowMs >= a.staleAtMs);
    liveCandidates.push({ account: a, stale: isStale, tightness: tightest, order: i });
  }
  if (!liveCandidates.length) return null;

  liveCandidates.sort((l: Candidate, r: Candidate) => {
    if (l.stale !== r.stale) return l.stale ? 1 : -1;
    if (isTighterWindow(l.tightness, r.tightness)) return -1;
    if (isTighterWindow(r.tightness, l.tightness)) return 1;
    return l.order - r.order;
  });

  const best = liveCandidates[0];
  const headroom = best.tightness.headroom;
  let tone: QuotaTileTone = 'calm';
  if (headroom < USAGE_WINDOW_DANGER_HEADROOM) tone = 'danger';
  else if (headroom < USAGE_WINDOW_OK_HEADROOM || best.tightness.window.usedPercent >= USAGE_WINDOW_WARN_PERCENT) tone = 'caution';

  const resetInfo = computeResetBreakdown(best.tightness.window.resetsAtMs, nowMs);
  return {
    accountId: best.account.id,
    provider: best.account.provider,
    accountName: quotaAccountTitle(best.account.name || best.account.provider || 'Account', best.account.plan, best.account.accountLabel || ''),
    accountLabel: best.account.accountLabel || '',
    windowLabel: best.tightness.window.label,
    model: best.tightness.window.model,
    usedPercent: best.tightness.window.usedPercent,
    remainingPercent: Math.round(best.tightness.remaining),
    headroomPercent: Math.round(headroom),
    protectPercent: best.tightness.window.protectPercent,
    stale: best.stale,
    problem: best.account.problem,
    tone,
    resetsAtMs: best.tightness.window.resetsAtMs,
    resetKind: resetInfo.kind,
    resetPrimaryArg: resetInfo.primary,
    resetSecondaryArg: resetInfo.secondary,
    resetClockText: resetInfo.clockText,
    accountCount: liveCandidates.length
  };
}

export interface DemoResourcesSnapshot {
  readonly daysData: UsageDaysResponse;
  readonly hoursData: UsageHoursResponse;
  readonly projectsData: UsageProjectsResponse;
  readonly fleetMachines: ResourcesFleetMachineInput[];
  readonly quotaAccounts: ResourcesQuotaAccountInput[];
  readonly todaySummary: ResourcesTodaySummary;
  readonly todayCurve: ResourcesTodayCurve | null;
  readonly fleetSummary: ResourcesFleetSummary;
  readonly tightestQuota: ResourcesQuotaTileSummary | null;
}

/**
 * Deterministic Demo Mode snapshot for Unified Resources & Usage (`By model` included).
 */
export function createDemoResourcesSnapshot(nowMs: number = Date.now()): DemoResourcesSnapshot {
  const todayDate = new Date(nowMs);
  const pad2 = (n: number): string => String(n).padStart(2, '0');
  const formatDay = (d: Date): string =>
    d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate());

  const daysRaw: Object[] = [];
  for (let offset = 139; offset >= 0; offset--) {
    const d = new Date(todayDate.getTime() - offset * 86400_000);
    const wave = (offset * 17 + 11) % 29;
    const base = offset === 0 ? 1_420_000 : 620_000 + wave * 38_000;
    const cacheRead = Math.round(base * 0.72);
    const input = Math.round(base * 0.14);
    const cacheWrite = Math.round(base * 0.08);
    const output = Math.max(1000, base - cacheRead - input - cacheWrite);
    daysRaw.push({
      date: formatDay(d),
      in: input,
      cache_write: cacheWrite,
      cache_read: cacheRead,
      out: output,
      req: 18 + (offset % 24)
    });
  }

  const todayStr = formatDay(todayDate);
  const currentHour = Math.max(8, Math.min(23, todayDate.getHours()));
  const hourlyRows: Object[] = [];
  const usualHours: number[] = [];
  let sumToday = 0;
  let sumUsualByNow = 0;
  let sumUsualDay = 0;

  for (let h = 0; h < 24; h++) {
    const usualVal = h < 7 ? 12_000 : h < 19 ? 88_000 : 44_000;
    usualHours.push(usualVal);
    sumUsualDay += usualVal;
    if (h <= currentHour) {
      sumUsualByNow += usualVal;
      const factor = h === currentHour ? 0.65 : (h % 3 === 0 ? 1.28 : 1.06);
      const val = Math.round(usualVal * factor);
      sumToday += val;
      hourlyRows.push({
        t: Math.floor((todayDate.getTime() - (currentHour - h) * 3600_000) / 1000),
        date: todayStr,
        hour: h,
        in: Math.round(val * 0.14),
        cache_write: Math.round(val * 0.08),
        cache_read: Math.round(val * 0.72),
        out: Math.round(val * 0.06),
        req: Math.max(2, Math.round(val / 18_000))
      });
    }
  }

  const projected = sumUsualByNow > 0 ? Math.round((sumToday / sumUsualByNow) * sumUsualDay) : sumToday;

  const daysData = parseUsageDaysResponse({ zone: 'Local', stored: true, days: daysRaw });
  const hoursData = parseUsageHoursResponse({
    zone: 'Local',
    stored: true,
    hours: hourlyRows,
    machines: [
      { id: 'demo-mac', name: 'Mac Studio', in: 180_000, cache_write: 95_000, cache_read: 940_000, out: 85_000, req: 64 },
      { id: 'demo-linux', name: 'Dev Linux', in: 48_000, cache_write: 22_000, cache_read: 210_000, out: 28_000, req: 21 }
    ],
    agents: [
      { agent: 'claude', in: 170_000, cache_write: 92_000, cache_read: 910_000, out: 82_000, req: 58 },
      { agent: 'codex', in: 58_000, cache_write: 25_000, cache_read: 240_000, out: 31_000, req: 27 }
    ],
    pace: {
      today: sumToday,
      usual_by_now: sumUsualByNow,
      usual_day: sumUsualDay,
      projected,
      days: 14,
      usual_hours: usualHours
    }
  });

  const makeTokens = (total: number, req: number): Record<string, Object> => ({
    in: Math.round(total * 0.14),
    cache_write: Math.round(total * 0.08),
    cache_read: Math.round(total * 0.72),
    out: Math.max(100, total - Math.round(total * 0.94)),
    req
  });

  const makeModelDays = (): Object[] => {
    const out: Object[] = [];
    for (let i = 6; i >= 0; i--) {
      const d = new Date(todayDate.getTime() - i * 86400_000);
      const dayScale = i === 0 ? Math.max(800_000, sumToday) : 1_100_000 + ((i * 13) % 7) * 90_000;
      out.push({
        date: formatDay(d),
        slots: [
          Math.round(dayScale * 0.04),
          Math.round(dayScale * 0.44),
          Math.round(dayScale * 0.25),
          Math.round(dayScale * 0.13),
          Math.round(dayScale * 0.09),
          Math.round(dayScale * 0.05)
        ]
      });
    }
    return out;
  };

  const makeModelHours = (): Object[] => hourlyRows.map((row: Object) => {
    const r = row as Record<string, Object>;
    const hTotal = asNum(r['in'], 0) + asNum(r['cache_write'], 0) + asNum(r['cache_read'], 0) + asNum(r['out'], 0);
    return {
      t: r['t'],
      hour: r['hour'],
      slots: [
        Math.round(hTotal * 0.04),
        Math.round(hTotal * 0.45),
        Math.round(hTotal * 0.25),
        Math.round(hTotal * 0.12),
        Math.round(hTotal * 0.09),
        Math.round(hTotal * 0.05)
      ]
    };
  });

  const projectsData = parseUsageProjectsResponse({
    zone: 'Local',
    stored: true,
    ranges: [
      {
        days: 1,
        total: makeTokens(sumToday, 85),
        not_split: makeTokens(0, 0),
        projects: [
          { key: 'repo:persona', kind: 'repo', group: 'development', name: 'persona', host: 'Mac Studio', machines: 2, share: 0.56, tokens: makeTokens(Math.round(sumToday * 0.56), 46) },
          { key: 'assistant', kind: 'assistant', group: 'other', name: '', host: 'Hub', machines: 1, share: 0.28, tokens: makeTokens(Math.round(sumToday * 0.28), 25) },
          { key: 'repo:deploy-kit', kind: 'repo', group: 'development', name: 'deploy-kit', host: 'Dev Linux', machines: 1, share: 0.16, tokens: makeTokens(Math.round(sumToday * 0.16), 14) }
        ],
        models: [
          { key: 'claude-sonnet-4-6', slot: 1, share: 0.45, tokens: makeTokens(Math.round(sumToday * 0.45), 39) },
          { key: 'gpt-5-codex', slot: 2, share: 0.25, tokens: makeTokens(Math.round(sumToday * 0.25), 22) },
          { key: 'claude-opus-4-6', slot: 3, share: 0.12, tokens: makeTokens(Math.round(sumToday * 0.12), 11) },
          { key: 'claude-haiku-4-5', slot: 4, share: 0.09, tokens: makeTokens(Math.round(sumToday * 0.09), 7) },
          { key: 'gpt-5-mini', slot: 5, share: 0.05, tokens: makeTokens(Math.round(sumToday * 0.05), 3) },
          { key: 'deepseek-r1', slot: 0, share: 0.03, tokens: makeTokens(Math.round(sumToday * 0.03), 2) },
          { key: '', slot: 0, share: 0.01, tokens: makeTokens(Math.round(sumToday * 0.01), 1) }
        ]
      },
      {
        days: 3,
        total: makeTokens(sumToday * 3, 240),
        not_split: makeTokens(0, 0),
        projects: [
          { key: 'repo:persona', kind: 'repo', group: 'development', name: 'persona', host: 'Mac Studio', machines: 2, share: 0.54, tokens: makeTokens(Math.round(sumToday * 3 * 0.54), 130) },
          { key: 'assistant', kind: 'assistant', group: 'other', name: '', host: 'Hub', machines: 1, share: 0.30, tokens: makeTokens(Math.round(sumToday * 3 * 0.30), 72) },
          { key: 'repo:deploy-kit', kind: 'repo', group: 'development', name: 'deploy-kit', host: 'Dev Linux', machines: 1, share: 0.16, tokens: makeTokens(Math.round(sumToday * 3 * 0.16), 38) }
        ],
        models: [
          { key: 'claude-sonnet-4-6', slot: 1, share: 0.44, tokens: makeTokens(Math.round(sumToday * 3 * 0.44), 110) },
          { key: 'gpt-5-codex', slot: 2, share: 0.26, tokens: makeTokens(Math.round(sumToday * 3 * 0.26), 60) },
          { key: 'claude-opus-4-6', slot: 3, share: 0.13, tokens: makeTokens(Math.round(sumToday * 3 * 0.13), 30) },
          { key: 'claude-haiku-4-5', slot: 4, share: 0.09, tokens: makeTokens(Math.round(sumToday * 3 * 0.09), 20) },
          { key: 'gpt-5-mini', slot: 5, share: 0.04, tokens: makeTokens(Math.round(sumToday * 3 * 0.04), 10) },
          { key: 'deepseek-r1', slot: 0, share: 0.03, tokens: makeTokens(Math.round(sumToday * 3 * 0.03), 7) },
          { key: '', slot: 0, share: 0.01, tokens: makeTokens(Math.round(sumToday * 3 * 0.01), 3) }
        ]
      },
      {
        days: 7,
        total: makeTokens(sumToday * 7, 560),
        not_split: makeTokens(0, 0),
        projects: [
          { key: 'repo:persona', kind: 'repo', group: 'development', name: 'persona', host: 'Mac Studio', machines: 2, share: 0.58, tokens: makeTokens(Math.round(sumToday * 7 * 0.58), 320) },
          { key: 'assistant', kind: 'assistant', group: 'other', name: '', host: 'Hub', machines: 1, share: 0.26, tokens: makeTokens(Math.round(sumToday * 7 * 0.26), 150) },
          { key: 'repo:deploy-kit', kind: 'repo', group: 'development', name: 'deploy-kit', host: 'Dev Linux', machines: 1, share: 0.16, tokens: makeTokens(Math.round(sumToday * 7 * 0.16), 90) }
        ],
        models: [
          { key: 'claude-sonnet-4-6', slot: 1, share: 0.44, tokens: makeTokens(Math.round(sumToday * 7 * 0.44), 245) },
          { key: 'gpt-5-codex', slot: 2, share: 0.25, tokens: makeTokens(Math.round(sumToday * 7 * 0.25), 140) },
          { key: 'claude-opus-4-6', slot: 3, share: 0.13, tokens: makeTokens(Math.round(sumToday * 7 * 0.13), 75) },
          { key: 'claude-haiku-4-5', slot: 4, share: 0.09, tokens: makeTokens(Math.round(sumToday * 7 * 0.09), 50) },
          { key: 'gpt-5-mini', slot: 5, share: 0.05, tokens: makeTokens(Math.round(sumToday * 7 * 0.05), 25) },
          { key: 'deepseek-r1', slot: 0, share: 0.03, tokens: makeTokens(Math.round(sumToday * 7 * 0.03), 17) },
          { key: '', slot: 0, share: 0.01, tokens: makeTokens(Math.round(sumToday * 7 * 0.01), 8) }
        ]
      }
    ],
    model_days: makeModelDays(),
    model_hours: makeModelHours()
  });

  const fleetMachines: ResourcesFleetMachineInput[] = [
    {
      id: 'demo-mac',
      name: 'Mac Studio',
      online: true,
      cpuPercent: 34,
      cores: 16,
      memoryUsedBytes: 42 * 1024 * 1024 * 1024,
      memoryTotalBytes: 96 * 1024 * 1024 * 1024,
      memoryPercent: 43.8,
      todayTokens: Math.round(sumToday * 0.78),
      platform: 'darwin'
    },
    {
      id: 'demo-linux',
      name: 'Dev Linux',
      online: true,
      cpuPercent: 78,
      cores: 8,
      memoryUsedBytes: 22 * 1024 * 1024 * 1024,
      memoryTotalBytes: 32 * 1024 * 1024 * 1024,
      memoryPercent: 68.8,
      todayTokens: Math.round(sumToday * 0.22),
      platform: 'linux'
    }
  ];

  const quotaAccounts: ResourcesQuotaAccountInput[] = [
    {
      id: 'demo-claude',
      provider: 'anthropic',
      name: 'Claude Max',
      plan: 'max',
      sampledAtMs: nowMs - 45_000,
      stale: false,
      staleAtMs: nowMs + 120_000,
      problem: '',
      windows: [
        {
          label: '5h',
          windowMinutes: 300,
          usedPercent: 76,
          resetsAtMs: nowMs + 95 * 60_000,
          model: '',
          protectPercent: 95
        },
        {
          label: '7d',
          windowMinutes: 10080,
          usedPercent: 41,
          resetsAtMs: nowMs + 52 * 3600_000,
          model: '',
          protectPercent: null
        }
      ]
    },
    {
      id: 'demo-codex',
      provider: 'openai',
      name: 'Codex Pro',
      plan: 'pro',
      sampledAtMs: nowMs - 30_000,
      stale: false,
      staleAtMs: nowMs + 120_000,
      problem: '',
      windows: [
        {
          label: '5h',
          windowMinutes: 300,
          usedPercent: 32,
          resetsAtMs: nowMs + 210 * 60_000,
          model: '',
          protectPercent: null
        }
      ]
    }
  ];

  const todaySummary = evaluateResourcesTodaySummary(hoursData, fleetMachines[0].todayTokens + fleetMachines[1].todayTokens);
  const todayCurve = buildResourcesTodayCurve(hoursData);
  const fleetSummary = computeResourcesFleetSummary(fleetMachines);
  const tightestQuota = selectTightestQuotaSummary(quotaAccounts, nowMs);

  return {
    daysData,
    hoursData,
    projectsData,
    fleetMachines,
    quotaAccounts,
    todaySummary,
    todayCurve,
    fleetSummary,
    tightestQuota
  };
}
