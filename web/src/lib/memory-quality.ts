// Memory quality controls and privacy-preserving replay report wire types
// matching schema/wire/memory-quality.schema.json and schema/wire/memory-dream-proposals.schema.json.
import { formatNumber } from "../i18n";
import type {
  MemoryDreamPreferenceEvidenceSummary,
  MemoryDreamRegressionSummary,
} from "./memory-dream-proposals-wire";

export const MEMORY_QUALITY_SETTINGS_PATH = "/assistant/memory/settings";
export const MEMORY_QUALITY_REPORT_PATH = "/assistant/memory/quality-report";

export interface MemoryQualitySettings {
  quality_report: boolean;
  task_outcome_evidence: boolean;
  preference_source_evidence: boolean;
  weighted_lexical_ranking: boolean;
  unique_project_alias: boolean;
  repeat_memory_cooldown: boolean;
  style_regression_gate: boolean;
  budget_fairness: boolean;
}

export type MemoryQualitySettingKey = keyof MemoryQualitySettings;

export const PRIMARY_MEMORY_QUALITY_KEYS: readonly MemoryQualitySettingKey[] = [
  "repeat_memory_cooldown",
  "preference_source_evidence",
  "task_outcome_evidence",
  "style_regression_gate",
];

export const SECONDARY_MEMORY_QUALITY_KEYS: readonly MemoryQualitySettingKey[] = [
  "weighted_lexical_ranking",
  "unique_project_alias",
  "budget_fairness",
  "quality_report",
];

export const MEMORY_QUALITY_KEYS: readonly MemoryQualitySettingKey[] = [
  ...PRIMARY_MEMORY_QUALITY_KEYS,
  ...SECONDARY_MEMORY_QUALITY_KEYS,
];

export const DEFAULT_MEMORY_QUALITY_SETTINGS: Readonly<MemoryQualitySettings> = {
  quality_report: false,
  task_outcome_evidence: false,
  preference_source_evidence: false,
  weighted_lexical_ranking: false,
  unique_project_alias: false,
  repeat_memory_cooldown: false,
  style_regression_gate: false,
  budget_fairness: false,
};

export interface MemoryQualityReport {
  schema_version: number;
  total_injections: number;
  labeled_injections: number;
  unlabeled_injections: number;
  useful: number;
  unused: number;
  wrong: number;
  contradictory: number;
  total_injection_bytes: number;
  label_coverage: number;
  hit_rate: number;
  unused_rate: number;
  pollution_rate: number;
  bytes_per_useful: number;
  outcome_tasks: number;
  outcome_successful: number;
  outcome_proxy: number;
}

export interface MemoryQualityReportResponse {
  enabled: boolean;
  report?: MemoryQualityReport;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function isNonNegativeNumber(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value) && value >= 0;
}

export function isMemoryQualitySettings(value: unknown): value is MemoryQualitySettings {
  if (!isRecord(value)) return false;
  return MEMORY_QUALITY_KEYS.every((key) => typeof value[key] === "boolean");
}

export function sameMemoryQualitySettings(a: MemoryQualitySettings, b: MemoryQualitySettings): boolean {
  return MEMORY_QUALITY_KEYS.every((key) => a[key] === b[key]);
}

export function countEnabledMemoryQualityControls(
  settings: MemoryQualitySettings,
  keys: readonly MemoryQualitySettingKey[] = MEMORY_QUALITY_KEYS,
): number {
  let count = 0;
  for (const key of keys) {
    if (settings[key]) count += 1;
  }
  return count;
}

const REPORT_NUMERIC_FIELDS: readonly (keyof MemoryQualityReport)[] = [
  "schema_version",
  "total_injections",
  "labeled_injections",
  "unlabeled_injections",
  "useful",
  "unused",
  "wrong",
  "contradictory",
  "total_injection_bytes",
  "label_coverage",
  "hit_rate",
  "unused_rate",
  "pollution_rate",
  "bytes_per_useful",
  "outcome_tasks",
  "outcome_successful",
  "outcome_proxy",
];

export function isMemoryQualityReport(value: unknown): value is MemoryQualityReport {
  if (!isRecord(value)) return false;
  return REPORT_NUMERIC_FIELDS.every((field) => isNonNegativeNumber(value[field]));
}

export function isMemoryQualityReportResponse(value: unknown): value is MemoryQualityReportResponse {
  if (!isRecord(value) || typeof value.enabled !== "boolean") return false;
  if (value.report === undefined) return true;
  return isMemoryQualityReport(value.report);
}

export function isMemoryDreamPreferenceEvidenceSummary(
  value: unknown,
): value is MemoryDreamPreferenceEvidenceSummary {
  if (!isRecord(value)) return false;
  if (typeof value.status !== "string" || !isNonNegativeNumber(value.source_message_count)) return false;
  if (value.run_id !== undefined && typeof value.run_id !== "string") return false;
  return true;
}

export function isMemoryDreamRegressionSummary(value: unknown): value is MemoryDreamRegressionSummary {
  if (!isRecord(value)) return false;
  return (
    typeof value.status === "string" &&
    isNonNegativeNumber(value.pass) &&
    isNonNegativeNumber(value.fail) &&
    isNonNegativeNumber(value.unverified) &&
    isNonNegativeNumber(value.executable) &&
    isNonNegativeNumber(value.hard_block) &&
    isNonNegativeNumber(value.required_executable)
  );
}

/** Formats a 0..1 ratio as a clean localized percentage. */
export function formatMemoryRate(ratio: number): string {
  const safe = Number.isFinite(ratio) ? Math.max(0, Math.min(1, ratio)) : 0;
  return formatNumber(safe, { style: "percent", maximumFractionDigits: 1 });
}

/** Formats byte counts into compact human-readable B / KB / MB labels. */
export function formatMemoryBytes(bytes: number): string {
  const safe = Number.isFinite(bytes) && bytes > 0 ? bytes : 0;
  if (safe < 1024) return `${formatNumber(Math.round(safe))} B`;
  const kb = safe / 1024;
  if (kb < 1024) return `${formatNumber(kb, { maximumFractionDigits: 1 })} KB`;
  return `${formatNumber(kb / 1024, { maximumFractionDigits: 1 })} MB`;
}
