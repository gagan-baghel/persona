// The Tokens section's 7-day stacked chart (PR-D1): the last seven local days ending yesterday, each day's four token
// kinds from GET /usage/days (fetchUsageDays), turned into a validated chart spec for the lazy ExtensionChart engine.
// The bucket alignment (local YYYY-MM-DD keys matched to the hub's user-zone day strings) and the headline's
// yesterday / week-average numbers stay in one pure helper so the chart and the sentence above it cannot disagree.
import { t } from "../../../i18n";
import type { UIItem } from "../../../lib/extension-ui";
import { dayTotal, type UsageDay } from "../../../lib/usage-history";

const DAY_MS = 86_400_000;

/** The four token kinds in stack order, bottom to top (lib/tokens USAGE_KINDS' order). */
const TOKEN_KINDS = [
  { key: "in", labelKey: "machines-usage.kind_in" },
  { key: "out", labelKey: "machines-usage.kind_out" },
  { key: "cache_write", labelKey: "machines-usage.kind_cache_write" },
  { key: "cache_read", labelKey: "machines-usage.kind_cache_read" },
] as const;

export type TokenKindKey = (typeof TOKEN_KINDS)[number]["key"];

export interface TokenWeekParts {
  in: number;
  out: number;
  cache_write: number;
  cache_read: number;
}

/** One of the seven day buckets the Tokens section draws. */
export interface TokenWeekBucket {
  /** The bucket's day as a local `YYYY-MM-DD` (the browser zone, `toLocaleDateString("sv")`). */
  date: string;
  /** The bucket's moment (noon-free midnight local), for weekday formatting. */
  at: Date;
  /** The chart's axis/tooltip label: compact `MM/DD`, timezone-neutral from the day key. */
  label: string;
  /** Every token of the day, cache reads included (dayTotal). */
  total: number;
  parts: TokenWeekParts;
}

/** `YYYY-MM-DD` in the browser's zone (the same key the old seven bars used). */
export function localDayKey(d: Date): string {
  return d.toLocaleDateString("sv");
}

const emptyParts = (): TokenWeekParts => ({ in: 0, out: 0, cache_write: 0, cache_read: 0 });

/**
 * The seven days ending yesterday (oldest first), zero-filled where the hub has no day row yet. `days` is the
 * fetchUsageDays(8) answer (its last row is today); the window deliberately stops at yesterday, matching the
 * "Yesterday {amount}" headline and the vs-week comparison.
 */
export function tokenWeekBuckets(days: readonly UsageDay[] | null, now: Date = new Date()): TokenWeekBucket[] {
  const byDate = new Map((days ?? []).map((d) => [d.date, d]));
  return Array.from({ length: 7 }, (_, i) => {
    const at = new Date(now.getTime() - (7 - i) * DAY_MS);
    const date = localDayKey(at);
    const row = byDate.get(date);
    const parts: TokenWeekParts = row
      ? { in: row.in ?? 0, out: row.out ?? 0, cache_write: row.cache_write ?? 0, cache_read: row.cache_read ?? 0 }
      : emptyParts();
    return { date, at, label: date.slice(5).replace("-", "/"), total: row ? dayTotal(row) : 0, parts };
  });
}

/** The stacked-bar chart spec for the seven buckets: one series per token kind, shared MM/DD labels. */
export function tokenWeekChart(buckets: readonly TokenWeekBucket[]): UIItem {
  return {
    type: "chart",
    kind: "bar",
    stacked: true,
    unit: t("overview-morning.chart_unit_tokens"),
    series: TOKEN_KINDS.map((kind) => ({
      name: t(kind.labelKey),
      points: buckets.map((b) => ({ label: b.label, value: b.parts[kind.key] })),
    })),
  };
}
