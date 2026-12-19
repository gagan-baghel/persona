/**
 * Pure TypeScript domain models, tolerant parsers, alert priority ordering, concern elevation,
 * and 3-part Limit Sheet projection for node-reported machine problems (#22619, #20496).
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export type MachineProblemKind = 'processes' | 'open_files' | 'disk' | 'unknown';
export type MachineProblemSeverity = 'critical' | 'warning' | 'unknown';
export type MachineAlertKind = 'processes' | 'open_files' | 'cpu' | 'memory' | 'disk' | 'load' | 'other';

export interface MachineProblem {
  readonly kind: MachineProblemKind;
  readonly severity: MachineProblemSeverity;
  readonly used: number;
  readonly limit: number;
  readonly mount: string;
  readonly holds: string[];
  readonly culprit: string;
  readonly culpritCount: number;
}

export interface MachineAlertDescriptor {
  readonly key: string;
  readonly severity: number;
  readonly kind: MachineAlertKind;
  readonly problem?: MachineProblem;
  readonly freeBytes?: number;
}

export interface MachineLimitSheetModel {
  readonly kind: 'processes' | 'open_files';
  readonly severity: 'critical' | 'warning';
  readonly isCritical: boolean;
  readonly titleKey: string;
  readonly figureLabelKey: string;
  readonly used: number;
  readonly limit: number;
  readonly share: number;
  readonly culprit: string;
  readonly culpritCount: number;
  readonly hasCulprit: boolean;
  readonly whyKey: string;
  readonly blocksNewAgents: boolean;
  readonly refusedKey: string;
  readonly whatToDoKey: string;
}

export interface MachineAlertLabelTemplates {
  readonly processesTitle: string;
  readonly openFilesTitle: string;
  readonly cpuTitle: string;
  readonly memoryTitle: string;
  readonly diskTitle: string;
  readonly loadTitle: string;
  readonly ofLimitTemplate: string;
  readonly alertWithValueTemplate: string;
  readonly diskFreeTemplate: string;
  readonly formatBytes: (bytes: number) => string;
}

function asRecord(value: Object | null | undefined): Record<string, Object> | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  return value as Record<string, Object>;
}

function asText(rec: Record<string, Object>, key: string): string {
  const v = rec[key];
  return typeof v === 'string' ? v : '';
}

function asCount(rec: Record<string, Object>, key: string): number {
  const v = rec[key];
  if (typeof v !== 'number' || !Number.isFinite(v) || v < 0) return 0;
  return Math.trunc(v);
}

function asStringList(rec: Record<string, Object>, key: string): string[] {
  const raw = rec[key];
  if (!Array.isArray(raw)) return [];
  const out: string[] = [];
  for (const item of raw as Object[]) {
    if (typeof item === 'string') out.push(item);
  }
  return out;
}

export function normalizeMachineProblemKind(raw: Object | null | undefined): MachineProblemKind {
  if (typeof raw !== 'string') return 'unknown';
  if (raw === 'processes') return 'processes';
  if (raw === 'open_files') return 'open_files';
  if (raw === 'disk') return 'disk';
  return 'unknown';
}

export function normalizeMachineProblemSeverity(raw: Object | null | undefined): MachineProblemSeverity {
  if (typeof raw !== 'string') return 'unknown';
  if (raw === 'critical') return 'critical';
  if (raw === 'warning') return 'warning';
  return 'unknown';
}

export function problemSeverityLevel(severity: MachineProblemSeverity): number {
  if (severity === 'critical') return 2;
  if (severity === 'warning') return 1;
  return 0;
}

export function problemFreeBytes(problem: MachineProblem): number {
  return Math.max(0, problem.limit - problem.used);
}

export function problemShare(problem: MachineProblem): number {
  if (!Number.isFinite(problem.limit) || problem.limit <= 0) return 0;
  if (!Number.isFinite(problem.used) || problem.used <= 0) return 0;
  return Math.min(1, Math.max(0, problem.used / problem.limit));
}

export function isActionableMachineProblem(problem: MachineProblem): boolean {
  return (
    problem.kind !== 'unknown' &&
    problem.severity !== 'unknown' &&
    Number.isFinite(problem.limit) &&
    problem.limit > 0
  );
}

export function isWorseMachineProblem(candidate: MachineProblem, current: MachineProblem): boolean {
  const candLevel = problemSeverityLevel(candidate.severity);
  const currLevel = problemSeverityLevel(current.severity);
  if (candLevel !== currLevel) return candLevel > currLevel;
  return (candidate.limit - candidate.used) < (current.limit - current.used);
}

function parseSingleProblem(rawItem: Object | null | undefined): MachineProblem {
  const rec = asRecord(rawItem);
  if (!rec) {
    return {
      kind: 'unknown',
      severity: 'unknown',
      used: 0,
      limit: 0,
      mount: '',
      holds: [],
      culprit: '',
      culpritCount: 0
    };
  }
  return {
    kind: normalizeMachineProblemKind(rec['kind']),
    severity: normalizeMachineProblemSeverity(rec['severity']),
    used: asCount(rec, 'used'),
    limit: asCount(rec, 'limit'),
    mount: asText(rec, 'mount'),
    holds: asStringList(rec, 'holds'),
    culprit: asText(rec, 'culprit'),
    culpritCount: asCount(rec, 'culprit_count')
  };
}

/**
 * Tolerantly decodes `sample.problems` (or `reading.latest.problems`).
 * Older hubs/nodes that omit `problems` or send `null` return `[]`.
 * Malformed entries or unrecognized kinds/severities map safely to `'unknown'` without throwing.
 */
export function parseMachineProblems(sample: Object | null | undefined): MachineProblem[] {
  const rec = asRecord(sample);
  if (!rec) return [];
  let rawList: Object | undefined = rec['problems'];
  if (rawList === undefined && rec['latest'] !== undefined) {
    const latestRec = asRecord(rec['latest']);
    if (latestRec) rawList = latestRec['problems'];
  }
  if (!Array.isArray(rawList)) return [];
  const out: MachineProblem[] = [];
  for (const item of rawList as Object[]) {
    out.push(parseSingleProblem(item));
  }
  return out;
}

/**
 * Keeps the single worst actionable problem per known kind (`critical` > `warning`, then less headroom).
 * Problems with unknown kind/severity or non-positive limit are ignored.
 */
export function deduplicateMachineProblems(problems: readonly MachineProblem[]): Map<MachineProblemKind, MachineProblem> {
  const bestByKind = new Map<MachineProblemKind, MachineProblem>();
  for (const problem of problems) {
    if (!isActionableMachineProblem(problem)) continue;
    const existing = bestByKind.get(problem.kind);
    if (!existing || isWorseMachineProblem(problem, existing)) {
      bestByKind.set(problem.kind, problem);
    }
  }
  return bestByKind;
}

function alertKindRank(kind: MachineAlertKind): number {
  switch (kind) {
    case 'processes': return 0;
    case 'open_files': return 1;
    case 'cpu': return 2;
    case 'memory': return 3;
    case 'disk': return 4;
    case 'load': return 5;
    default: return 6;
  }
}

export interface ThresholdMetricsInput {
  readonly cpu: number;
  readonly memoryPercent: number;
  readonly diskPercent: number;
  readonly load: number;
  readonly cores: number;
}

/**
 * Computes sorted machine alerts combining node-reported problems and percentage thresholds.
 * Priority: critical before warning; within equal severity:
 * `processes`, `open_files`, `cpu`, `memory`, `disk`, `load`.
 * A valid node-reported `disk` problem replaces the raw disk percentage alert.
 */
export function deriveMachineAlerts(
  sample: Object | null | undefined,
  thresholds: ThresholdMetricsInput
): MachineAlertDescriptor[] {
  const problemsByKind = deduplicateMachineProblems(parseMachineProblems(sample));
  const alerts: MachineAlertDescriptor[] = [];

  const proc = problemsByKind.get('processes');
  if (proc) {
    alerts.push({
      key: 'machine_problem_processes',
      severity: problemSeverityLevel(proc.severity),
      kind: 'processes',
      problem: proc
    });
  }

  const openFiles = problemsByKind.get('open_files');
  if (openFiles) {
    alerts.push({
      key: 'machine_problem_open_files',
      severity: problemSeverityLevel(openFiles.severity),
      kind: 'open_files',
      problem: openFiles
    });
  }

  if (Number.isFinite(thresholds.cpu) && thresholds.cpu >= 75) {
    alerts.push({
      key: 'machine_high_cpu',
      severity: thresholds.cpu >= 90 ? 2 : 1,
      kind: 'cpu'
    });
  }

  if (Number.isFinite(thresholds.memoryPercent) && thresholds.memoryPercent >= 80) {
    alerts.push({
      key: 'machine_low_memory',
      severity: thresholds.memoryPercent >= 90 ? 2 : 1,
      kind: 'memory'
    });
  }

  const diskProblem = problemsByKind.get('disk');
  if (diskProblem) {
    alerts.push({
      key: 'machine_full_disk',
      severity: problemSeverityLevel(diskProblem.severity),
      kind: 'disk',
      problem: diskProblem,
      freeBytes: problemFreeBytes(diskProblem)
    });
  } else if (Number.isFinite(thresholds.diskPercent) && thresholds.diskPercent >= 80) {
    alerts.push({
      key: 'machine_full_disk',
      severity: thresholds.diskPercent >= 90 ? 2 : 1,
      kind: 'disk'
    });
  }

  if (Number.isFinite(thresholds.cores) && thresholds.cores > 0 && Number.isFinite(thresholds.load) && thresholds.load >= 0) {
    const perCore = thresholds.load / thresholds.cores;
    if (perCore >= 1) {
      alerts.push({
        key: 'machine_high_load',
        severity: perCore >= 2 ? 2 : 1,
        kind: 'load'
      });
    }
  }

  return alerts.sort((a: MachineAlertDescriptor, b: MachineAlertDescriptor): number => {
    if (a.severity !== b.severity) return b.severity - a.severity;
    return alertKindRank(a.kind) - alertKindRank(b.kind);
  });
}

/**
 * Computes machine concern priority rank (0 = pending, 1 = offline, 2 = critical alert/problem,
 * 3 = warning alert/problem, 4 = agent waiting, 5 = mismatch/deploying, 6 = normal).
 */
export function machineConcernWithProblems(
  pending: boolean,
  online: boolean,
  alerts: readonly { readonly severity: number }[],
  waiting: number,
  mismatchOrDeploying: boolean,
  sample?: Object | null
): number {
  if (pending) return 0;
  if (!online) return 1;
  let worstSeverity = 0;
  for (const a of alerts) {
    if (a.severity > worstSeverity) worstSeverity = a.severity;
  }
  if (sample !== undefined && sample !== null) {
    const problems = deduplicateMachineProblems(parseMachineProblems(sample));
    problems.forEach((p: MachineProblem) => {
      const level = problemSeverityLevel(p.severity);
      if (level > worstSeverity) worstSeverity = level;
    });
  }
  if (worstSeverity >= 2) return 2;
  if (worstSeverity >= 1) return 3;
  if (waiting > 0) return 4;
  return mismatchOrDeploying ? 5 : 6;
}

export function opensLimitSheetKind(kind: MachineAlertKind): boolean {
  return kind === 'processes' || kind === 'open_files';
}

export function formatProblemCount(value: number): string {
  const safe = Number.isFinite(value) && value >= 0 ? Math.trunc(value) : 0;
  return safe.toLocaleString('en-US');
}

export function formatOfLimit(used: number, limit: number, template: string): string {
  return template
    .split('{used}').join(formatProblemCount(used))
    .split('{limit}').join(formatProblemCount(limit));
}

export function formatMachineAlertLabel(alert: MachineAlertDescriptor, templates: MachineAlertLabelTemplates): string {
  if (alert.kind === 'processes' && alert.problem) {
    const ratio = formatOfLimit(alert.problem.used, alert.problem.limit, templates.ofLimitTemplate);
    return templates.alertWithValueTemplate
      .split('{title}').join(templates.processesTitle)
      .split('{value}').join(ratio);
  }
  if (alert.kind === 'open_files' && alert.problem) {
    const ratio = formatOfLimit(alert.problem.used, alert.problem.limit, templates.ofLimitTemplate);
    return templates.alertWithValueTemplate
      .split('{title}').join(templates.openFilesTitle)
      .split('{value}').join(ratio);
  }
  if (alert.kind === 'disk' && alert.problem) {
    const freeText = templates.formatBytes(problemFreeBytes(alert.problem));
    return templates.diskFreeTemplate.split('{size}').join(freeText);
  }
  if (alert.kind === 'cpu') return templates.cpuTitle;
  if (alert.kind === 'memory') return templates.memoryTitle;
  if (alert.kind === 'disk') return templates.diskTitle;
  if (alert.kind === 'load') return templates.loadTitle;
  return alert.key;
}

/**
 * Resolves the live problem for an open Limit Sheet from the latest metric sample,
 * falling back to the tapped problem if the latest sample is unavailable or no longer lists it.
 */
export function resolveLiveMachineProblem(
  liveSample: Object | null | undefined,
  kind: 'processes' | 'open_files',
  fallback: MachineProblem
): MachineProblem {
  if (!liveSample) return fallback;
  const byKind = deduplicateMachineProblems(parseMachineProblems(liveSample));
  return byKind.get(kind) || fallback;
}

/**
 * Projects a `MachineProblem` (`processes` or `open_files`) into the 3-part Limit Sheet view model.
 */
export function buildMachineLimitSheetModel(problem: MachineProblem): MachineLimitSheetModel {
  const kind: 'processes' | 'open_files' = problem.kind === 'open_files' ? 'open_files' : 'processes';
  const severity: 'critical' | 'warning' = problem.severity === 'critical' ? 'critical' : 'warning';
  const isCritical = severity === 'critical';
  const culprit = kind === 'processes' ? problem.culprit.trim() : '';
  const hasCulprit = culprit.length > 0;
  const whatToDoKey = kind === 'open_files'
    ? 'machine_limit_open_files_do'
    : (hasCulprit ? 'machine_limit_processes_do_culprit' : 'machine_limit_processes_do');

  return {
    kind,
    severity,
    isCritical,
    titleKey: kind === 'open_files' ? 'machine_problem_open_files' : 'machine_problem_processes',
    figureLabelKey: kind === 'open_files' ? 'machine_limit_open_files_figure' : 'machine_limit_processes_figure',
    used: Math.max(0, Math.trunc(problem.used)),
    limit: Math.max(0, Math.trunc(problem.limit)),
    share: problemShare(problem),
    culprit,
    culpritCount: Math.max(0, Math.trunc(problem.culpritCount)),
    hasCulprit,
    whyKey: kind === 'open_files' ? 'machine_limit_open_files_why' : 'machine_limit_processes_why',
    blocksNewAgents: isCritical,
    refusedKey: 'machine_limit_refused',
    whatToDoKey
  };
}
